package relay

import (
	"database/sql"
	"errors"
)

// speechSchema introduces the schema 8 speech domain (design §4): the
// character-rate columns on the shared price/charge tables, the request usage
// unit, and the two speech-owned tables. speech_syntheses holds one row per
// generation with the audio BLOB; only the audio endpoint selects that column.
// Every list/detail/export projection excludes it.
const speechSchema = `ALTER TABLE prices ADD COLUMN cost_characters INTEGER CHECK(cost_characters IS NULL OR cost_characters>=0);
ALTER TABLE prices ADD COLUMN tenant_characters INTEGER CHECK(tenant_characters IS NULL OR tenant_characters>=0);
ALTER TABLE request_prices ADD COLUMN cost_characters INTEGER;
ALTER TABLE request_prices ADD COLUMN tenant_characters INTEGER;
ALTER TABLE charge_entries ADD COLUMN characters INTEGER NOT NULL DEFAULT 0;
ALTER TABLE requests ADD COLUMN usage_unit TEXT NOT NULL DEFAULT 'tokens' CHECK(usage_unit IN('tokens','characters'));
ALTER TABLE requests ADD COLUMN usage_characters INTEGER;
CREATE TABLE speech_syntheses(request_id TEXT PRIMARY KEY REFERENCES requests(id),tenant_id TEXT NOT NULL REFERENCES tenants(id),created_by TEXT NOT NULL REFERENCES users(id),alias TEXT NOT NULL,upstream_id INTEGER NOT NULL REFERENCES upstream(id),voice_id TEXT NOT NULL,voice_name TEXT NOT NULL DEFAULT '',params TEXT NOT NULL,text_characters INTEGER NOT NULL,audio_format TEXT NOT NULL DEFAULT '',audio_bytes INTEGER NOT NULL DEFAULT 0,audio_sha256 TEXT NOT NULL DEFAULT '',audio_state TEXT NOT NULL DEFAULT 'none' CHECK(audio_state IN('none','ready','expired')),audio BLOB,usage_characters INTEGER,provider_trace_id TEXT NOT NULL DEFAULT '',provider_code TEXT NOT NULL DEFAULT '',provider_message TEXT NOT NULL DEFAULT '',created_at TEXT NOT NULL,completed_at TEXT,retained_until TEXT);
CREATE INDEX speech_syntheses_tenant ON speech_syntheses(tenant_id,created_at);
CREATE INDEX speech_syntheses_retention ON speech_syntheses(retained_until) WHERE audio_state='ready';
CREATE TABLE speech_reconciliations(request_id TEXT NOT NULL REFERENCES requests(id),revision INTEGER NOT NULL,characters INTEGER NOT NULL CHECK(characters>=0),reason TEXT NOT NULL,evidence TEXT NOT NULL,created TEXT NOT NULL,PRIMARY KEY(request_id,revision));`

// speechKindUpgrade widens the models kind domain with the speech capability.
// SQLite cannot alter a CHECK constraint, so the same twelve-step rebuild the
// video and identity migrations use applies again. Unlike the schema 6
// rebuild it also carries model_id/display_name, which the schema 7 identity
// migration adds: a 9th schema step silently dropping them would break stable
// identity, so the column list is explicit.
const speechKindUpgrade = `CREATE TABLE models_speech_upgrade(alias TEXT PRIMARY KEY, enabled INTEGER NOT NULL CHECK(enabled IN(0,1)), revision INTEGER NOT NULL, legacy_remote_model TEXT, kind TEXT NOT NULL DEFAULT 'chat' CHECK(kind IN('chat','embeddings','video','speech')), model_id TEXT NOT NULL UNIQUE DEFAULT ('mdl_'||lower(hex(randomblob(12)))), display_name TEXT NOT NULL DEFAULT '');
INSERT INTO models_speech_upgrade(alias,enabled,revision,legacy_remote_model,kind,model_id,display_name) SELECT alias,enabled,revision,legacy_remote_model,kind,model_id,display_name FROM models;
DROP TABLE models;
ALTER TABLE models_speech_upgrade RENAME TO models;`

// applySpeechSchema is the single schema-8 step: widen the kind domain through
// the shared models-kind rebuild seam, install the speech columns/tables and
// validate the resulting contract. The fresh-install and upgrade paths each
// call this one function instead of mirroring the sequence.
func applySpeechSchema(transaction *sql.Tx) error {
	if err := rebuildModelsKind(transaction, speechKindUpgrade); err != nil {
		return err
	}
	if err := createSpeechSchema(transaction); err != nil {
		return err
	}
	return validateSpeechSchema(transaction)
}

// createSpeechSchema installs the schema 8 columns and tables. The ALTERs are
// ordered before the table creation; the new tables reference models,
// upstream, tenants and users, all of which exist by this point on every
// installation path.
func createSpeechSchema(transaction *sql.Tx) error {
	_, err := transaction.Exec(speechSchema)
	return err
}

// validateSpeechSchema proves the schema 8 contract: the shared tables expose
// the new columns, both speech tables exist with the documented shape, and the
// domain checks hold for existing rows.
func validateSpeechSchema(transaction *sql.Tx) error {
	queries := []string{
		"SELECT id,alias,upstream_id,effective,cost_input,cost_output,tenant_input,tenant_output,cost_characters,tenant_characters,upstream_execution,candidate_execution FROM prices LIMIT 0",
		"SELECT request_id,upstream_id,price_id,cost_input,cost_output,tenant_input,tenant_output,max_input,max_output,cost_characters,tenant_characters FROM request_prices LIMIT 0",
		"SELECT id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters FROM charge_entries LIMIT 0",
		"SELECT usage_unit,usage_characters FROM requests LIMIT 0",
		"SELECT request_id,tenant_id,created_by,alias,upstream_id,voice_id,voice_name,params,text_characters,audio_format,audio_bytes,audio_sha256,audio_state,usage_characters,provider_trace_id,provider_code,provider_message,created_at,completed_at,retained_until FROM speech_syntheses LIMIT 0",
		"SELECT request_id,revision,characters,reason,evidence,created FROM speech_reconciliations LIMIT 0",
	}
	for _, query := range queries {
		rows, err := transaction.Query(query)
		if err != nil {
			return errors.New("speech schema contract invalid")
		}
		rows.Close()
	}
	for _, query := range []string{
		"SELECT request_id FROM speech_syntheses WHERE audio_state NOT IN('none','ready','expired') LIMIT 1",
		"SELECT id FROM requests WHERE usage_unit NOT IN('tokens','characters') LIMIT 1",
	} {
		rows, err := transaction.Query(query)
		if err != nil {
			return errors.New("speech schema contract invalid")
		}
		if rows.Next() {
			rows.Close()
			return errors.New("speech state domain invalid")
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return errors.New("speech schema contract invalid")
		}
		rows.Close()
	}
	return nil
}
