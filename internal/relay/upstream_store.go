package relay

import (
	"database/sql"
)

// The single owning storage module for the upstream row (architecture review
// round 3: saas_responsibilities). The configuration handler owns transport,
// validation and transaction sequencing; every SQL statement that reads or
// writes `upstream` lives here, including the schema-level split between a
// pre-provider row (schema < 7, MiniMax semantics only) and a provider-aware
// row. Callers never embed the alternate statement themselves, so the row
// write cannot grow a second, drifting copy.

// upstreamByID loads one upstream row with its video protocol, latest check and
// console service kind. The provider column exists from the provider milestone
// on; older schemas have no column and every legacy row is MiniMax by the
// upgrade contract (AC-1.1).
func (store *Store) upstreamByID(id int64) (Upstream, error) {
	var value Upstream
	query := "SELECT id,name,url,enabled,revision,execution_revision,token FROM upstream WHERE id=?"
	destinations := []any{&value.ID, &value.Name, &value.URL, &value.Enabled, &value.Revision, &value.ExecutionRevision, &value.Encrypted}
	value.Provider = videoProviderMinimax
	if store.Schema >= videoProviderSchemaLevel {
		query = "SELECT id,name,url,enabled,revision,execution_revision,token,provider FROM upstream WHERE id=?"
		destinations = append(destinations, &value.Provider)
	}
	err := store.DB.QueryRow(query, id).Scan(destinations...)
	value.CredentialConfigured = len(value.Encrypted) > 0
	if err != nil {
		return value, err
	}
	if store.Schema >= 3 {
		if err := store.DB.QueryRow("SELECT source_kind FROM service_profiles WHERE upstream_id=?", id).Scan(&value.SourceKind); err != nil {
			return value, err
		}
	}
	var check CheckResult
	err = store.DB.QueryRow("SELECT id,execution_revision,state,started_at,finished_at,duration_ms,error_code,upstream_status FROM upstream_checks WHERE upstream_id=? ORDER BY id DESC LIMIT 1", id).Scan(&check.ID, &check.ExecutionRevision, &check.State, &check.Started, &check.Finished, &check.Duration, &check.Code, &check.Status)
	if err == nil {
		check.Applicable = check.ExecutionRevision == value.ExecutionRevision
		value.Check = &check
	}
	if err == sql.ErrNoRows {
		err = nil
	}
	return value, err
}

// upstreamProvider reads only the video protocol declaration of one upstream.
// The configuration and import write paths use it instead of running their own
// provider query, so the schema-level read rule stays in the storage owner.
func (store *Store) upstreamProvider(id int64) (string, error) {
	if store.Schema < videoProviderSchemaLevel {
		return videoProviderMinimax, nil
	}
	var provider string
	err := store.DB.QueryRow("SELECT provider FROM upstream WHERE id=?", id).Scan(&provider)
	return provider, err
}

// upstreamInsert is the creating-row input of one upstream.
type upstreamInsert struct {
	name     string
	url      string
	enabled  bool
	provider string
}

// insertUpstream creates the placeholder row with an empty credential; the
// caller then seals the token against the new id and finishes with
// updateUpstream in the same transaction.
func (store *Store) insertUpstream(transaction *sql.Tx, row upstreamInsert) (int64, error) {
	var result sql.Result
	var err error
	if store.Schema >= videoProviderSchemaLevel {
		result, err = transaction.Exec("INSERT INTO upstream(name,url,token,enabled,revision,execution_revision,provider) VALUES(?,?,?, ?,1,1,?)", row.name, row.url, []byte{}, row.enabled, row.provider)
	} else {
		result, err = transaction.Exec("INSERT INTO upstream(name,url,token,enabled,revision,execution_revision) VALUES(?,?,?, ?,1,1)", row.name, row.url, []byte{}, row.enabled)
	}
	if err != nil {
		return 0, err
	}
	return result.LastInsertId()
}

// upstreamUpdate is the complete-row write of one upstream.
type upstreamUpdate struct {
	id        int64
	name      string
	url       string
	token     []byte
	enabled   bool
	revision  int64
	execution int64
	provider  string
}

// updateUpstream writes the full row, including the provider column only where
// the storage level has it.
func (store *Store) updateUpstream(transaction *sql.Tx, row upstreamUpdate) error {
	if store.Schema >= videoProviderSchemaLevel {
		_, err := transaction.Exec("UPDATE upstream SET name=?,url=?,token=?,enabled=?,revision=?,execution_revision=?,provider=? WHERE id=?", row.name, row.url, row.token, row.enabled, row.revision, row.execution, row.provider, row.id)
		return err
	}
	_, err := transaction.Exec("UPDATE upstream SET name=?,url=?,token=?,enabled=?,revision=?,execution_revision=? WHERE id=?", row.name, row.url, row.token, row.enabled, row.revision, row.execution, row.id)
	return err
}
