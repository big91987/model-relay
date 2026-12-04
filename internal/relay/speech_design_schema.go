package relay

import (
	"database/sql"
	"errors"
)

// Voice-design schema (issue #184, design §5). Level 12 introduces the design
// domain: the per-model capability switch with an optional per-voice price, the
// operator's verified upstream candidates, one immutable design attempt with
// the encrypted single-use description/preview and the trial-audio BLOB, and the
// creator's current explicit selection. It is one pure CREATE TABLE/INDEX step:
// no shared table changes, so a 11->12 upgrade never rebuilds models. The
// encrypted texts and the BLOB are excluded from every list/detail projection by
// convention; only the trial endpoint selects the BLOB.
const speechDesignSchemaLevel = 12

const speechDesignSchema = `CREATE TABLE speech_design_profiles(alias TEXT PRIMARY KEY REFERENCES models(alias),enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),voice_price_micro_usd INTEGER CHECK(voice_price_micro_usd IS NULL OR voice_price_micro_usd BETWEEN 0 AND 1000000000000),revision INTEGER NOT NULL DEFAULT 1,updated_at TEXT NOT NULL,updated_by TEXT NOT NULL REFERENCES users(id));
CREATE TABLE speech_design_candidates(alias TEXT NOT NULL REFERENCES models(alias),upstream_id INTEGER NOT NULL REFERENCES upstream(id),enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),updated_at TEXT NOT NULL,updated_by TEXT NOT NULL REFERENCES users(id),PRIMARY KEY(alias,upstream_id));
CREATE TABLE speech_designs(request_id TEXT PRIMARY KEY REFERENCES requests(id),tenant_id TEXT NOT NULL REFERENCES tenants(id),created_by TEXT NOT NULL REFERENCES users(id),key_id TEXT NOT NULL,alias TEXT NOT NULL,upstream_id INTEGER NOT NULL REFERENCES upstream(id),provider_model TEXT NOT NULL DEFAULT '',voice_id TEXT UNIQUE CHECK(voice_id IS NULL OR (length(voice_id) BETWEEN 1 AND 256)),display_name TEXT NOT NULL DEFAULT '' CHECK(length(display_name) BETWEEN 0 AND 64),state TEXT NOT NULL CHECK(state IN('accepted','generating','previewing','ready','failed','creation_unknown','deleting','delete_failed','delete_unknown','deleted')),error_code TEXT NOT NULL DEFAULT '',provider_message TEXT NOT NULL DEFAULT '',operation TEXT NOT NULL,prompt_characters INTEGER NOT NULL CHECK(prompt_characters BETWEEN 1 AND 2000),prompt_sha256 TEXT NOT NULL,prompt_encrypted BLOB,preview_characters INTEGER NOT NULL CHECK(preview_characters BETWEEN 1 AND 500),preview_sha256 TEXT NOT NULL,preview_encrypted BLOB,provider_trace_id TEXT NOT NULL DEFAULT '',usage_characters INTEGER CHECK(usage_characters IS NULL OR usage_characters>=0),voice_price_micro_usd INTEGER CHECK(voice_price_micro_usd IS NULL OR voice_price_micro_usd BETWEEN 0 AND 1000000000000),demo_state TEXT NOT NULL DEFAULT 'pending' CHECK(demo_state IN('pending','ready','unavailable','expired')),demo_error TEXT NOT NULL DEFAULT '',demo_format TEXT NOT NULL DEFAULT '' CHECK(demo_format IN('','mp3','wav','m4a')),demo_bytes INTEGER NOT NULL DEFAULT 0 CHECK(demo_bytes BETWEEN 0 AND 20971520),demo_sha256 TEXT NOT NULL DEFAULT '',demo_audio BLOB,demo_retained_until TEXT,reconcile_state TEXT NOT NULL DEFAULT 'none' CHECK(reconcile_state IN('none','listed','absent','failed')),reconciled_at TEXT,reconcile_error TEXT NOT NULL DEFAULT '',delete_operation TEXT NOT NULL DEFAULT '',delete_error_code TEXT NOT NULL DEFAULT '',delete_attempts INTEGER NOT NULL DEFAULT 0,deleted_at TEXT,created_at TEXT NOT NULL,generating_at TEXT,generated_at TEXT,state_changed_at TEXT NOT NULL,updated_at TEXT NOT NULL);
CREATE INDEX speech_designs_owner ON speech_designs(tenant_id,created_by,alias,created_at);
CREATE INDEX speech_designs_due ON speech_designs(state) WHERE state='accepted';
CREATE INDEX speech_designs_demo_retention ON speech_designs(demo_retained_until) WHERE demo_state='ready';
CREATE UNIQUE INDEX speech_designs_inflight ON speech_designs(tenant_id,created_by,key_id,alias,display_name,prompt_sha256,preview_sha256) WHERE state IN('accepted','generating','previewing');
CREATE TABLE speech_design_selections(tenant_id TEXT NOT NULL REFERENCES tenants(id),created_by TEXT NOT NULL REFERENCES users(id),alias TEXT NOT NULL REFERENCES models(alias),request_id TEXT NOT NULL REFERENCES speech_designs(request_id),selected_at TEXT NOT NULL,selected_by TEXT NOT NULL REFERENCES users(id),PRIMARY KEY(tenant_id,created_by,alias));
CREATE INDEX speech_design_selections_request ON speech_design_selections(request_id);`

// applySpeechDesignSchema is the single schema 12 step used by the fresh-install
// path and the explicit 11->12 upgrade, so the two can never diverge.
func applySpeechDesignSchema(transaction *sql.Tx) error {
	if _, err := transaction.Exec(speechDesignSchema); err != nil {
		return err
	}
	return validateSpeechDesignSchema(transaction)
}

// validateSpeechDesignSchema proves the schema 12 contract: all four tables
// expose the documented columns and no row falls outside a frozen domain.
func validateSpeechDesignSchema(transaction *sql.Tx) error {
	queries := []string{
		"SELECT alias,enabled,voice_price_micro_usd,revision,updated_at,updated_by FROM speech_design_profiles LIMIT 0",
		"SELECT alias,upstream_id,enabled,updated_at,updated_by FROM speech_design_candidates LIMIT 0",
		"SELECT request_id,tenant_id,created_by,key_id,alias,upstream_id,provider_model,voice_id,display_name,state,error_code,provider_message,operation,prompt_characters,prompt_sha256,preview_characters,preview_sha256,provider_trace_id,usage_characters,voice_price_micro_usd,demo_state,demo_error,demo_format,demo_bytes,demo_sha256,demo_retained_until,reconcile_state,reconciled_at,reconcile_error,delete_operation,delete_error_code,delete_attempts,deleted_at,created_at,generating_at,generated_at,state_changed_at,updated_at FROM speech_designs LIMIT 0",
		"SELECT tenant_id,created_by,alias,request_id,selected_at,selected_by FROM speech_design_selections LIMIT 0",
	}
	for _, query := range queries {
		rows, err := transaction.Query(query)
		if err != nil {
			return errors.New("speech design schema contract invalid")
		}
		rows.Close()
	}
	domains := []string{
		"SELECT alias FROM speech_design_profiles WHERE enabled NOT IN(0,1) LIMIT 1",
		"SELECT request_id FROM speech_designs WHERE state NOT IN('accepted','generating','previewing','ready','failed','creation_unknown','deleting','delete_failed','delete_unknown','deleted') LIMIT 1",
		"SELECT request_id FROM speech_designs WHERE demo_state NOT IN('pending','ready','unavailable','expired') LIMIT 1",
		"SELECT request_id FROM speech_designs WHERE demo_format NOT IN('','mp3','wav','m4a') LIMIT 1",
		"SELECT request_id FROM speech_designs WHERE reconcile_state NOT IN('none','listed','absent','failed') LIMIT 1",
		"SELECT request_id FROM speech_designs WHERE prompt_characters NOT BETWEEN 1 AND 2000 OR preview_characters NOT BETWEEN 1 AND 500 LIMIT 1",
	}
	for _, query := range domains {
		rows, err := transaction.Query(query)
		if err != nil {
			return errors.New("speech design schema contract invalid")
		}
		if rows.Next() {
			rows.Close()
			return errors.New("speech design state domain invalid")
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return errors.New("speech design schema contract invalid")
		}
		rows.Close()
	}
	return nil
}
