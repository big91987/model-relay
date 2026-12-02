package relay

// This file is the single owning module of stable model identity. It holds the
// one definition of "which stable identity does this public alias resolve to"
// (modelIdentityForAlias), the request-start decision that resolves and
// snapshots that identity (startRequest), the one-time historical backfill that
// reuses the same rule (backfillModelIdentity), and the reporting
// classification that explains a request-time identity snapshot against the
// current configuration (modelIdentityStates, modelIdentityViewFor). The usage
// report and the ledger read models consume this module instead of joining the
// models table or restating the alias-matching rule in their own SQL.
//
// The alias rule is Go code, not a SQL fragment: both the request-start path and
// the migration call modelIdentityForAlias and receive typed values. The pure
// request INSERT lives in store.go and receives the resolved snapshot as
// parameters, so persistence never embeds configuration lookups and the resolver
// contract cannot drift between two statement texts.
//
// The models table is configuration state, not ledger state: history belongs to
// the request-time snapshot written here. That is why a later rename, alias
// change or deletion can never rewrite or split accepted history.

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// Model identity states published by the usage report. They are a stable
// external contract: finance relies on missing and unknown staying distinct.
// An empty identity snapshot means unknown (the identity could never be
// determined); a non-empty snapshot with no current models row means missing
// (the model was deleted or revoke-removed after the request).
const (
	modelStatusActive   = "active"
	modelStatusDisabled = "disabled"
	modelStatusMissing  = "missing"
	modelStatusUnknown  = "unknown"
)

// modelIdentityQuerier is the read seam shared by the live database and the
// migration transaction. modelIdentityForAlias only needs one exact-alias
// lookup, so both the request-start path and the backfill call the same Go
// function with their own executor.
type modelIdentityQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// modelIdentityForAlias resolves one public alias to the current model's stable
// identity and display name. It is the single definition of the exact-alias
// attribution rule shared by the request-start snapshot and the historical
// backfill: an alias that does not match exactly one current row (the alias is
// the models primary key, so at most one row can match) yields no identity
// instead of a guess. The display name follows the configuration convention
// that an empty display name means the current public alias.
func modelIdentityForAlias(ctx context.Context, queryer modelIdentityQuerier, alias string) (modelID, displayName string, err error) {
	err = queryer.QueryRowContext(ctx, "SELECT model_id,display_name FROM models WHERE alias=?", alias).Scan(&modelID, &displayName)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	if displayName == "" {
		displayName = alias
	}
	return modelID, displayName, nil
}

// startRequest is the request-start seam: it resolves the identity snapshot and
// delegates the pure request INSERT to the persistence owner. Schema 7 runs both
// reads/writes in one transaction so the snapshot and the request row come from
// the same database snapshot. Schemas before 7 predate stable identity and have
// no snapshot columns; their history is explained by the explicit unknown group.
func (store *Store) startRequest(ctx context.Context, record Record) error {
	if store.Schema < 7 {
		return store.insertRequestStart(ctx, store.DB, record, "", "")
	}
	transaction, err := store.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	modelID, displayName, err := modelIdentityForAlias(ctx, transaction, record.Alias)
	if err != nil {
		return err
	}
	if err := store.insertRequestStart(ctx, transaction, record, modelID, displayName); err != nil {
		return err
	}
	return transaction.Commit()
}

// backfillModelIdentity assigns stable identity to historical requests only
// where the request-time public alias still identifies exactly one current
// model row. It is a one-time, idempotent, provably unique migration: aliases
// that no longer exist or were empty stay without an id and surface as the
// explicit unknown group. The snapshot display name is the request-time alias,
// the only name that row provably carried; today's display name is not applied
// retroactively. Resolution reuses the same Go rule as the live path.
func backfillModelIdentity(transaction *sql.Tx) error {
	rows, err := transaction.Query("SELECT DISTINCT alias FROM requests WHERE (model_id IS NULL OR model_id='') AND alias IS NOT NULL AND alias<>''")
	if err != nil {
		return err
	}
	aliases := []string{}
	for rows.Next() {
		var alias string
		if err := rows.Scan(&alias); err != nil {
			rows.Close()
			return err
		}
		aliases = append(aliases, alias)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, alias := range aliases {
		modelID, _, err := modelIdentityForAlias(context.Background(), transaction, alias)
		if err != nil {
			return err
		}
		if modelID == "" {
			continue
		}
		if _, err := transaction.Exec("UPDATE requests SET model_id=?,model_display_name=? WHERE alias=? AND (model_id IS NULL OR model_id='')", modelID, alias, alias); err != nil {
			return err
		}
	}
	return nil
}

// modelIdentityState is the published view of one stable identity: its current
// configuration status and current labels. Unknown is never represented here;
// it is the absence of a snapshot, classified by modelIdentityViewFor.
type modelIdentityState struct {
	Status             string
	CurrentAlias       string
	CurrentDisplayName string
}

// modelIdentityStates resolves the current configuration state for the
// distinct stable identities of one usage report. It is the only reporting read
// of the models table; ledger and usage read models never join configuration,
// so they cannot acquire a dependency on its columns or ordering. A status is
// derived once per identity instead of being trusted per request row.
func modelIdentityStates(transaction *sql.Tx, ids []string) (map[string]modelIdentityState, error) {
	states := make(map[string]modelIdentityState, len(ids))
	if len(ids) == 0 {
		return states, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	arguments := make([]any, len(ids))
	for index, id := range ids {
		arguments[index] = id
	}
	rows, err := transaction.Query("SELECT model_id,alias,display_name,enabled FROM models WHERE model_id IN ("+placeholders+")", arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, alias, display string
		var enabled int64
		if err := rows.Scan(&id, &alias, &display, &enabled); err != nil {
			return nil, err
		}
		state := modelIdentityState{Status: modelStatusActive, CurrentAlias: alias, CurrentDisplayName: display}
		if state.CurrentDisplayName == "" {
			state.CurrentDisplayName = alias
		}
		if enabled == 0 {
			state.Status = modelStatusDisabled
		}
		states[id] = state
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return states, nil
}

// modelIdentityViewFor classifies one request-time identity snapshot against
// the resolved current states. An empty snapshot is unknown; a snapshot whose
// models row no longer exists is missing and is explained by the most recent
// request-time labels the caller supplies. This is the single place the four
// published identity states are decided.
func modelIdentityViewFor(modelID string, states map[string]modelIdentityState, latestAlias, latestDisplay string) modelIdentityState {
	if modelID == "" {
		return modelIdentityState{Status: modelStatusUnknown, CurrentAlias: latestAlias, CurrentDisplayName: "模型身份未知"}
	}
	if state, found := states[modelID]; found {
		return state
	}
	display := latestDisplay
	if display == "" {
		display = modelID
	}
	return modelIdentityState{Status: modelStatusMissing, CurrentAlias: latestAlias, CurrentDisplayName: display}
}
