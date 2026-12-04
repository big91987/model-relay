package relay

import (
	"database/sql"
	"errors"
)

// speechCloneSchemaLevel introduces the voice-clone domain (issue #182, design
// §6). It is one pure CREATE TABLE/INDEX step: no shared table shape changes, so
// a 10->11 upgrade never rebuilds models. speech_clone_profiles is the per-model
// capability switch and optional per-voice price; speech_clone_candidates is the
// operator's explicit "this upstream can clone" declaration; speech_clone_jobs
// is one immutable creation attempt with its product state, provider identity,
// the encrypted demo text and the retrieved demo MP3 BLOB. The BLOB and the
// encrypted text are excluded from every list/detail projection by convention;
// only the demo endpoint selects the BLOB.
const speechCloneSchemaLevel = 11

const speechCloneSchema = `CREATE TABLE speech_clone_profiles(alias TEXT PRIMARY KEY REFERENCES models(alias),enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),voice_price_micro_usd INTEGER CHECK(voice_price_micro_usd IS NULL OR voice_price_micro_usd BETWEEN 0 AND 1000000000000),revision INTEGER NOT NULL DEFAULT 1,updated_at TEXT NOT NULL,updated_by TEXT NOT NULL REFERENCES users(id));
CREATE TABLE speech_clone_candidates(alias TEXT NOT NULL REFERENCES models(alias),upstream_id INTEGER NOT NULL REFERENCES upstream(id),enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),updated_at TEXT NOT NULL,updated_by TEXT NOT NULL REFERENCES users(id),PRIMARY KEY(alias,upstream_id));
CREATE TABLE speech_clone_jobs(request_id TEXT PRIMARY KEY REFERENCES requests(id),tenant_id TEXT NOT NULL REFERENCES tenants(id),created_by TEXT NOT NULL REFERENCES users(id),key_id TEXT NOT NULL,alias TEXT NOT NULL,upstream_id INTEGER NOT NULL REFERENCES upstream(id),provider_model TEXT NOT NULL DEFAULT '',voice_id TEXT NOT NULL UNIQUE,display_name TEXT NOT NULL CHECK(length(display_name) BETWEEN 1 AND 64),state TEXT NOT NULL CHECK(state IN('accepted','uploading','uploaded','cloning','fetching_demo','ready','failed','creation_unknown','deleting','delete_failed','delete_unknown','deleted')),error_code TEXT NOT NULL DEFAULT '',provider_message TEXT NOT NULL DEFAULT '',operation TEXT NOT NULL,consent_version TEXT NOT NULL,consent_at TEXT NOT NULL,demo_text_characters INTEGER NOT NULL CHECK(demo_text_characters BETWEEN 1 AND 10000),demo_text_sha256 TEXT NOT NULL,demo_text_encrypted BLOB,sample_format TEXT NOT NULL CHECK(sample_format IN('mp3','m4a','wav')),sample_duration_ms INTEGER NOT NULL CHECK(sample_duration_ms BETWEEN 10000 AND 300000),sample_bytes INTEGER NOT NULL CHECK(sample_bytes BETWEEN 1 AND 20000000),sample_sha256 TEXT NOT NULL,provider_file_id TEXT NOT NULL DEFAULT '',sample_file_state TEXT NOT NULL DEFAULT 'none' CHECK(sample_file_state IN('none','pending','deleted','delete_failed','unknown','retained_unknown')),sample_file_attempts INTEGER NOT NULL DEFAULT 0,sample_file_error TEXT NOT NULL DEFAULT '',sample_file_retry_at TEXT,provider_trace_id TEXT NOT NULL DEFAULT '',usage_characters INTEGER CHECK(usage_characters IS NULL OR usage_characters>=0),voice_price_micro_usd INTEGER CHECK(voice_price_micro_usd IS NULL OR voice_price_micro_usd BETWEEN 0 AND 1000000000000),demo_state TEXT NOT NULL DEFAULT 'pending' CHECK(demo_state IN('pending','fetching','ready','unavailable','expired')),demo_error TEXT NOT NULL DEFAULT '',demo_format TEXT NOT NULL DEFAULT 'mp3',demo_bytes INTEGER NOT NULL DEFAULT 0,demo_sha256 TEXT NOT NULL DEFAULT '',demo_audio BLOB,demo_fetched_at TEXT,demo_retained_until TEXT,reconcile_state TEXT NOT NULL DEFAULT 'none' CHECK(reconcile_state IN('none','listed','absent','failed')),reconciled_at TEXT,reconcile_error TEXT NOT NULL DEFAULT '',delete_operation TEXT NOT NULL DEFAULT '',delete_error_code TEXT NOT NULL DEFAULT '',delete_attempts INTEGER NOT NULL DEFAULT 0,deleted_at TEXT,created_at TEXT NOT NULL,uploaded_at TEXT,clone_started_at TEXT,cloned_at TEXT,state_changed_at TEXT NOT NULL,updated_at TEXT NOT NULL);
CREATE INDEX speech_clone_jobs_owner ON speech_clone_jobs(tenant_id,created_by,created_at);
CREATE INDEX speech_clone_jobs_due ON speech_clone_jobs(state) WHERE state IN('accepted','uploaded');
CREATE INDEX speech_clone_jobs_file_cleanup ON speech_clone_jobs(sample_file_retry_at) WHERE sample_file_state IN('pending','delete_failed');
CREATE INDEX speech_clone_jobs_demo_retention ON speech_clone_jobs(demo_retained_until) WHERE demo_state='ready';
CREATE UNIQUE INDEX speech_clone_jobs_inflight ON speech_clone_jobs(tenant_id,created_by,key_id,alias,display_name,sample_sha256,demo_text_sha256) WHERE state IN('accepted','uploading','uploaded','cloning','fetching_demo');`

// applySpeechCloneSchema is the single schema 11 step used by the fresh-install
// path and the explicit 10->11 upgrade, so the two can never diverge.
func applySpeechCloneSchema(transaction *sql.Tx) error {
	if _, err := transaction.Exec(speechCloneSchema); err != nil {
		return err
	}
	return validateSpeechCloneSchema(transaction)
}

// validateSpeechCloneSchema proves the schema 11 contract: all three tables
// expose the documented columns and no row falls outside a frozen domain.
func validateSpeechCloneSchema(transaction *sql.Tx) error {
	queries := []string{
		"SELECT alias,enabled,voice_price_micro_usd,revision,updated_at,updated_by FROM speech_clone_profiles LIMIT 0",
		"SELECT alias,upstream_id,enabled,updated_at,updated_by FROM speech_clone_candidates LIMIT 0",
		"SELECT request_id,tenant_id,created_by,key_id,alias,upstream_id,provider_model,voice_id,display_name,state,error_code,provider_message,operation,consent_version,consent_at,demo_text_characters,demo_text_sha256,sample_format,sample_duration_ms,sample_bytes,sample_sha256,provider_file_id,sample_file_state,sample_file_attempts,sample_file_error,sample_file_retry_at,provider_trace_id,usage_characters,voice_price_micro_usd,demo_state,demo_error,demo_format,demo_bytes,demo_sha256,demo_fetched_at,demo_retained_until,reconcile_state,reconciled_at,reconcile_error,delete_operation,delete_error_code,delete_attempts,deleted_at,created_at,uploaded_at,clone_started_at,cloned_at,state_changed_at,updated_at FROM speech_clone_jobs LIMIT 0",
	}
	for _, query := range queries {
		rows, err := transaction.Query(query)
		if err != nil {
			return errors.New("speech clone schema contract invalid")
		}
		rows.Close()
	}
	domains := []string{
		"SELECT alias FROM speech_clone_profiles WHERE enabled NOT IN(0,1) LIMIT 1",
		"SELECT request_id FROM speech_clone_jobs WHERE state NOT IN('accepted','uploading','uploaded','cloning','fetching_demo','ready','failed','creation_unknown','deleting','delete_failed','delete_unknown','deleted') LIMIT 1",
		"SELECT request_id FROM speech_clone_jobs WHERE demo_state NOT IN('pending','fetching','ready','unavailable','expired') LIMIT 1",
		"SELECT request_id FROM speech_clone_jobs WHERE sample_file_state NOT IN('none','pending','deleted','delete_failed','unknown','retained_unknown') LIMIT 1",
		"SELECT request_id FROM speech_clone_jobs WHERE sample_format NOT IN('mp3','m4a','wav') LIMIT 1",
	}
	for _, query := range domains {
		rows, err := transaction.Query(query)
		if err != nil {
			return errors.New("speech clone schema contract invalid")
		}
		if rows.Next() {
			rows.Close()
			return errors.New("speech clone state domain invalid")
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return errors.New("speech clone schema contract invalid")
		}
		rows.Close()
	}
	return nil
}
