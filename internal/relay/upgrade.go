package relay

import (
	"database/sql"
	"errors"
	"fmt"
)

type materialQuery interface {
	Query(string, ...any) (*sql.Rows, error)
}

func upstreamAAD(id int64, address string) string {
	return fmt.Sprintf("upstream:v2:%d:%s", id, address)
}

func validateMaterial(query materialQuery, key []byte, version int) error {
	rows, err := query.Query("SELECT id,url,token FROM upstream")
	if err != nil {
		return errors.New("invalid upstream storage")
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var address string
		var encrypted []byte
		if rows.Scan(&id, &address, &encrypted) != nil {
			return errors.New("invalid upstream material")
		}
		associated := upstreamAAD(id, address)
		if version == 1 {
			associated = "upstream:" + address
		}
		if len(encrypted) > 0 {
			if _, err := unseal(key, encrypted, associated); err != nil {
				return errors.New("invalid upstream material")
			}
		}
	}
	return rows.Err()
}

type UpgradeResult struct {
	Result     string `json:"result"`
	FromSchema int    `json:"from_schema"`
	Schema     int    `json:"schema"`
}

func integrity(transaction *sql.Tx) error {
	var result string
	if err := transaction.QueryRow("PRAGMA integrity_check").Scan(&result); err != nil || result != "ok" {
		return errors.New("database integrity check failed")
	}
	rows, err := transaction.Query("PRAGMA foreign_key_check")
	if err != nil {
		return errors.New("database foreign key check failed")
	}
	defer rows.Close()
	if rows.Next() || rows.Err() != nil {
		return errors.New("database foreign key check failed")
	}
	return nil
}

func validateStorage(db *sql.DB, version int) error {
	transaction, err := db.Begin()
	if err != nil {
		return errors.New("storage validation failed")
	}
	defer transaction.Rollback()
	var count int
	if transaction.QueryRow("SELECT count(*) FROM meta").Scan(&count) != nil || count != 1 {
		return errors.New("installation metadata invalid")
	}
	if transaction.QueryRow("SELECT count(*) FROM admin").Scan(&count) != nil || count != 1 {
		return errors.New("administrator metadata invalid")
	}
	queries := []string{"SELECT id,name,digest,hint,enabled,created FROM app_keys LIMIT 0", "SELECT " + recordColumns + " FROM requests LIMIT 0"}
	if version >= 2 {
		queries = append(queries, "SELECT config_revision FROM meta LIMIT 0", "SELECT name,execution_revision FROM upstream LIMIT 0", "SELECT alias,enabled,revision,legacy_remote_model FROM models LIMIT 0", "SELECT alias,upstream_id,remote_model,enabled,priority,weight,execution_revision FROM route_candidates LIMIT 0", "SELECT evidence_version,config_revision,model_revision,committed_at,successful_upstream_id,attempts_complete FROM requests LIMIT 0", "SELECT request_id,ordinal,upstream_id,upstream_name,remote_model,upstream_revision,upstream_execution_revision,candidate_execution_revision,started_at,finished_at,duration_ms,state,error_code,upstream_status,prompt_tokens,completion_tokens,total_tokens FROM request_attempts LIMIT 0", "SELECT request_id,selection_round,upstream_id,snapshot_enabled,snapshot_priority,snapshot_weight,reason,observed_at,cooldown_until FROM request_route_decisions LIMIT 0", "SELECT upstream_id,execution_revision,state,started_at,finished_at,duration_ms,error_code,upstream_status FROM upstream_checks LIMIT 0")
	}
	for _, query := range queries {
		rows, err := transaction.Query(query)
		if err != nil {
			return errors.New("storage schema contract invalid")
		}
		rows.Close()
	}
	if version >= 3 {
		if err := validateConsole(transaction); err != nil {
			return err
		}
	}
	if version >= 4 {
		if err := validateFavorites(transaction); err != nil {
			return err
		}
	}
	if version >= 5 {
		if err := validateModelKinds(transaction); err != nil {
			return err
		}
	}
	if version >= videoKindSchemaLevel {
		if err := validateVideoSchema(transaction); err != nil {
			return err
		}
	}
	if version >= 7 {
		if err := validateModelIdentity(transaction); err != nil {
			return err
		}
	}
	if version >= 8 {
		if err := validateSpeechSchema(transaction); err != nil {
			return err
		}
	}
	if version >= videoProviderSchemaLevel {
		if err := validateVideoProviderSchema(transaction); err != nil {
			return err
		}
	}
	if version >= speechAsyncSchemaLevel {
		if err := validateSpeechAsyncSchema(transaction); err != nil {
			return err
		}
	}
	if version >= speechCloneSchemaLevel {
		if err := validateSpeechCloneSchema(transaction); err != nil {
			return err
		}
	}
	if version >= speechDesignSchemaLevel {
		if err := validateSpeechDesignSchema(transaction); err != nil {
			return err
		}
	}
	if version >= performanceSchemaLevel {
		if err := validatePerformanceIndexes(transaction); err != nil {
			return err
		}
	}
	if version >= 2 {
		if err := routingExtension(transaction, false); err != nil {
			return err
		}
	}
	return integrity(transaction)
}

// validateModelKinds verifies the schema 5 capability column: every alias
// carries a kind inside the endpoint contract domain. Schema 6 widens the
// domain with the video capability.
func validateModelKinds(transaction *sql.Tx) error {
	rows, err := transaction.Query("SELECT alias,enabled,revision,legacy_remote_model,kind FROM models LIMIT 0")
	if err != nil {
		return errors.New("model kind schema contract invalid")
	}
	rows.Close()
	var foreign int
	if err := transaction.QueryRow("SELECT count(*) FROM models WHERE kind NOT IN('chat','embeddings','video','speech')").Scan(&foreign); err != nil || foreign != 0 {
		return errors.New("model kind domain invalid")
	}
	return nil
}

func Upgrade(directory, keyFile, output string) (UpgradeResult, error) {
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		return UpgradeResult{}, err
	}
	return upgradeToAt(location, output, 2)
}

func UpgradeConsole(directory, keyFile, output string) (UpgradeResult, error) {
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		return UpgradeResult{}, err
	}
	return upgradeToAt(location, output, currentSchema)
}

// UpgradeConsoleAt upgrades an installation at an already resolved location.
func UpgradeConsoleAt(location Location, output string) (UpgradeResult, error) {
	return upgradeToAt(location, output, currentSchema)
}

func upgradeToAt(location Location, output string, target int) (UpgradeResult, error) {
	if output == "" {
		return UpgradeResult{}, errors.New("--output required")
	}
	store, err := openLocation(location, true)
	if err != nil {
		return UpgradeResult{}, errors.New("upgrade installation/key/lock validation failed")
	}
	defer store.Close()
	if store.Schema >= target {
		transaction, err := store.DB.Begin()
		if err != nil {
			return UpgradeResult{}, errors.New("upgrade validation failed")
		}
		defer transaction.Rollback()
		if err = integrity(transaction); err != nil {
			return UpgradeResult{}, err
		}
		return UpgradeResult{Result: "already_current", FromSchema: store.Schema, Schema: store.Schema}, nil
	}
	if err = backupLockedAt(location, output); err != nil {
		return UpgradeResult{}, errors.New("upgrade backup failed; no migration performed")
	}
	// The schema 6 and 7 rebuilds rename the models table. SQLite only
	// rewrites child REFERENCES clauses on rename when foreign keys are
	// enabled, and the pragma cannot be switched inside a transaction, so it
	// is toggled on the store's single connection before the migration
	// transaction opens and restored after the commit. Every failure path
	// closes the store, which discards the connection-level pragma with it.
	from := store.Schema
	// Only a climb that crosses a models-table rebuild renames it; SQLite
	// rewrites child REFERENCES on rename unless the pragma is off for the whole
	// migration. The rebuild-step owner decides which climbs qualify.
	foreignKeysOff := modelsRebuilt(from, target)
	if foreignKeysOff {
		if _, err = store.DB.Exec("PRAGMA foreign_keys=OFF"); err != nil {
			return UpgradeResult{}, errors.New("upgrade foreign key preparation failed")
		}
	}
	transaction, err := store.DB.Begin()
	if err != nil {
		return UpgradeResult{}, errors.New("upgrade transaction failed")
	}
	defer transaction.Rollback()
	if from == 1 {
		var address string
		var encrypted []byte
		err = transaction.QueryRow("SELECT url,token FROM upstream WHERE id=1").Scan(&address, &encrypted)
		hasUpstream := err == nil
		if err != nil && err != sql.ErrNoRows {
			return UpgradeResult{}, errors.New("upgrade source invalid")
		}
		if hasUpstream && len(encrypted) > 0 {
			plain, err := unseal(store.Key, encrypted, "upstream:"+address)
			if err != nil {
				return UpgradeResult{}, errors.New("invalid upstream material")
			}
			encrypted, err = seal(store.Key, plain, upstreamAAD(1, address))
			if err != nil {
				return UpgradeResult{}, errors.New("upgrade encryption failed")
			}
		}
		if _, err = transaction.Exec("ALTER TABLE upstream RENAME TO legacy_upstream; ALTER TABLE models RENAME TO legacy_models;" + configurationSchema); err != nil {
			return UpgradeResult{}, errors.New("upgrade configuration failed")
		}
		if hasUpstream {
			if _, err = transaction.Exec("INSERT INTO upstream SELECT id,'原有上游',url,?,enabled,revision,1 FROM legacy_upstream", encrypted); err != nil {
				return UpgradeResult{}, errors.New("upgrade upstream failed")
			}
		}
		if _, err = transaction.Exec("INSERT INTO models SELECT alias,enabled,1,CASE WHEN ? THEN NULL ELSE model END FROM legacy_models", hasUpstream); err != nil {
			return UpgradeResult{}, errors.New("upgrade models failed")
		}
		if hasUpstream {
			if _, err = transaction.Exec("INSERT INTO route_candidates SELECT alias,1,model,1,0,1,1 FROM legacy_models"); err != nil {
				return UpgradeResult{}, errors.New("upgrade candidates failed")
			}
		}
		var beforeModels, afterModels, beforeUpstreams, afterUpstreams int
		if transaction.QueryRow("SELECT count(*) FROM legacy_models").Scan(&beforeModels) != nil || transaction.QueryRow("SELECT count(*) FROM models").Scan(&afterModels) != nil || transaction.QueryRow("SELECT count(*) FROM legacy_upstream").Scan(&beforeUpstreams) != nil || transaction.QueryRow("SELECT count(*) FROM upstream").Scan(&afterUpstreams) != nil || beforeModels != afterModels || beforeUpstreams != afterUpstreams {
			return UpgradeResult{}, errors.New("upgrade object conservation failed")
		}
		if _, err = transaction.Exec(requestUpgrade + evidenceSchema + "ALTER TABLE meta ADD COLUMN config_revision INTEGER NOT NULL DEFAULT 1; DROP TABLE legacy_models; DROP TABLE legacy_upstream; UPDATE meta SET version=2;"); err != nil {
			return UpgradeResult{}, errors.New("upgrade evidence failed")
		}
		if err = validateMaterial(transaction, store.Key, 2); err != nil {
			return UpgradeResult{}, err
		}
	}
	if from <= 2 && target >= 3 {
		if err := createConsole(transaction); err != nil {
			return UpgradeResult{}, errors.New("console migration failed; source retained")
		}
		if _, err := transaction.Exec("UPDATE meta SET version=3"); err != nil {
			return UpgradeResult{}, err
		}
		if err := validateConsole(transaction); err != nil {
			return UpgradeResult{}, err
		}
	}
	if target >= 4 && from < 4 {
		if err := createFavorites(transaction); err != nil {
			return UpgradeResult{}, errors.New("favorites migration failed; source retained")
		}
		if _, err := transaction.Exec("UPDATE meta SET version=4"); err != nil {
			return UpgradeResult{}, err
		}
		if err := validateFavorites(transaction); err != nil {
			return UpgradeResult{}, err
		}
	}
	if target >= 5 && from < 5 {
		if _, err := transaction.Exec(modelsKindUpgrade); err != nil {
			return UpgradeResult{}, errors.New("model kind migration failed; source retained")
		}
		if _, err := transaction.Exec("UPDATE meta SET version=5"); err != nil {
			return UpgradeResult{}, err
		}
		if err := validateModelKinds(transaction); err != nil {
			return UpgradeResult{}, err
		}
	}
	if target >= videoKindSchemaLevel && from < videoKindSchemaLevel {
		if err := rebuildModelsForVideo(transaction); err != nil {
			return UpgradeResult{}, fmt.Errorf("video kind migration failed; source retained: %w", err)
		}
		if err := createVideoSchema(transaction); err != nil {
			return UpgradeResult{}, fmt.Errorf("video schema migration failed; source retained: %w", err)
		}
		if _, err := transaction.Exec("UPDATE meta SET version=6"); err != nil {
			return UpgradeResult{}, err
		}
		if err := validateVideoSchema(transaction); err != nil {
			return UpgradeResult{}, err
		}
	}
	if target >= 7 && from < 7 {
		if err := upgradeModelIdentity(transaction); err != nil {
			return UpgradeResult{}, fmt.Errorf("model identity migration failed; source retained: %w", err)
		}
		if _, err := transaction.Exec("UPDATE meta SET version=7"); err != nil {
			return UpgradeResult{}, err
		}
		if err := validateModelIdentity(transaction); err != nil {
			return UpgradeResult{}, err
		}
	}
	if target >= 8 && from < 8 {
		if err := applySpeechSchema(transaction); err != nil {
			return UpgradeResult{}, fmt.Errorf("speech schema migration failed; source retained: %w", err)
		}
		if _, err := transaction.Exec("UPDATE meta SET version=8"); err != nil {
			return UpgradeResult{}, err
		}
		if err := validateSpeechSchema(transaction); err != nil {
			return UpgradeResult{}, err
		}
	}
	if target >= videoProviderSchemaLevel && from < videoProviderSchemaLevel {
		// Three ALTER TABLE ADD COLUMN steps inside the same transaction that
		// already sits behind the pre-upgrade backup: a failure rolls back and
		// leaves the source database and its backup intact (AC-9.1). Legacy
		// video upstreams and tasks take the MiniMax default.
		if err := applyVideoProviderSchema(transaction); err != nil {
			return UpgradeResult{}, fmt.Errorf("video provider migration failed; source retained: %w", err)
		}
		if _, err := transaction.Exec("UPDATE meta SET version=?", videoProviderSchemaLevel); err != nil {
			return UpgradeResult{}, err
		}
		if err := validateVideoProviderSchema(transaction); err != nil {
			return UpgradeResult{}, err
		}
	}
	if target >= speechAsyncSchemaLevel && from < speechAsyncSchemaLevel {
		// One transactional CREATE TABLE/INDEX step behind the pre-upgrade
		// backup; a failure rolls back and retains the source (AC-9.1).
		if err := applySpeechAsyncSchema(transaction); err != nil {
			return UpgradeResult{}, fmt.Errorf("speech async schema migration failed; source retained: %w", err)
		}
		if _, err := transaction.Exec("UPDATE meta SET version=?", speechAsyncSchemaLevel); err != nil {
			return UpgradeResult{}, err
		}
	}
	if target >= speechCloneSchemaLevel && from < speechCloneSchemaLevel {
		// One transactional CREATE TABLE/INDEX step behind the pre-upgrade
		// backup; a failure rolls back and retains the source (AC-9.1).
		if err := applySpeechCloneSchema(transaction); err != nil {
			return UpgradeResult{}, fmt.Errorf("speech clone schema migration failed; source retained: %w", err)
		}
		if _, err := transaction.Exec("UPDATE meta SET version=?", speechCloneSchemaLevel); err != nil {
			return UpgradeResult{}, err
		}
	}
	if target >= speechDesignSchemaLevel && from < speechDesignSchemaLevel {
		// One transactional CREATE TABLE/INDEX step behind the pre-upgrade
		// backup; a failure rolls back and retains the source (AC-9.1).
		if err := applySpeechDesignSchema(transaction); err != nil {
			return UpgradeResult{}, fmt.Errorf("speech design schema migration failed; source retained: %w", err)
		}
		if _, err := transaction.Exec("UPDATE meta SET version=?", speechDesignSchemaLevel); err != nil {
			return UpgradeResult{}, err
		}
	}
	if target >= performanceSchemaLevel && from < performanceSchemaLevel {
		// Schema 13 adds indexes only; the migration transaction already sits
		// behind the pre-upgrade backup, so a failed CREATE INDEX rolls back and
		// leaves the source and its backup intact (AC-5.1).
		if err := applyPerformanceIndexes(transaction); err != nil {
			return UpgradeResult{}, fmt.Errorf("performance index migration failed; source retained: %w", err)
		}
		if _, err := transaction.Exec("UPDATE meta SET version=?", performanceSchemaLevel); err != nil {
			return UpgradeResult{}, err
		}
		if err := validatePerformanceIndexes(transaction); err != nil {
			return UpgradeResult{}, err
		}
	}
	if from == 1 {
		if err = routingExtension(transaction, true); err != nil {
			return UpgradeResult{}, err
		}
	}
	if err = integrity(transaction); err != nil {
		return UpgradeResult{}, err
	}
	if err = transaction.Commit(); err != nil {
		return UpgradeResult{}, errors.New("upgrade commit failed")
	}
	if foreignKeysOff {
		if _, err := store.DB.Exec("PRAGMA foreign_keys=ON"); err != nil {
			return UpgradeResult{}, errors.New("upgrade foreign key restoration failed")
		}
	}
	return UpgradeResult{Result: "migrated", FromSchema: from, Schema: target}, nil
}
