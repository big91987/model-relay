package relay

import (
	"database/sql"
	"errors"
)

// speechAsyncSchemaLevel introduces the recoverable long-text speech domain
// (issue #180, design §5). It is one pure CREATE TABLE/INDEX step: no shared
// table shape changes, so a 9->10 upgrade never rebuilds models. The task table
// holds the provider task identity, the product state, the character usage and
// the downloaded MP3 BLOB; the profile table is the per-model capability switch
// and the counted-character limit. The BLOB is excluded from every list/detail
// projection by convention; only the audio endpoint selects it.
const speechAsyncSchemaLevel = 10

const speechAsyncSchema = `CREATE TABLE speech_async_profiles(alias TEXT PRIMARY KEY REFERENCES models(alias),enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),character_limit INTEGER NOT NULL CHECK(character_limit BETWEEN 1 AND 1000000),revision INTEGER NOT NULL DEFAULT 1,updated_at TEXT NOT NULL,updated_by TEXT NOT NULL REFERENCES users(id));
CREATE TABLE speech_async_tasks(request_id TEXT PRIMARY KEY REFERENCES requests(id),tenant_id TEXT NOT NULL REFERENCES tenants(id),created_by TEXT NOT NULL REFERENCES users(id),alias TEXT NOT NULL,upstream_id INTEGER NOT NULL REFERENCES upstream(id),provider_model TEXT NOT NULL DEFAULT '',voice_id TEXT NOT NULL,voice_name TEXT NOT NULL DEFAULT '',params TEXT NOT NULL,input_mode TEXT NOT NULL DEFAULT 'text' CHECK(input_mode IN('text')),text_characters INTEGER NOT NULL,character_limit INTEGER NOT NULL,operation TEXT NOT NULL DEFAULT '',provider_task_id TEXT NOT NULL DEFAULT '',state TEXT NOT NULL CHECK(state IN('submitting','submit_unknown','queued','running','fetching','succeeded','failed','unavailable')),error_code TEXT NOT NULL DEFAULT '',provider_state TEXT NOT NULL DEFAULT '',provider_message TEXT NOT NULL DEFAULT '',provider_trace_id TEXT NOT NULL DEFAULT '',file_id TEXT NOT NULL DEFAULT '',usage_characters INTEGER,poll_failures INTEGER NOT NULL DEFAULT 0,audio_state TEXT NOT NULL DEFAULT 'none' CHECK(audio_state IN('none','ready','expired')),audio_format TEXT NOT NULL DEFAULT 'mp3',audio_bytes INTEGER NOT NULL DEFAULT 0,audio_sha256 TEXT NOT NULL DEFAULT '',audio BLOB,last_poll_error TEXT NOT NULL DEFAULT '',created_at TEXT NOT NULL,submitted_at TEXT,provider_started_at TEXT,provider_completed_at TEXT,fetch_deadline TEXT,results_fetched_at TEXT,state_changed_at TEXT NOT NULL,updated_at TEXT NOT NULL,polled_at TEXT,retained_until TEXT);
CREATE INDEX speech_async_tasks_tenant ON speech_async_tasks(tenant_id,created_at);
CREATE INDEX speech_async_tasks_due ON speech_async_tasks(polled_at) WHERE state IN('queued','running','fetching');
CREATE INDEX speech_async_tasks_retention ON speech_async_tasks(retained_until) WHERE audio_state='ready';`

// applySpeechAsyncSchema is the single schema 10 step used by the fresh-install
// path and the explicit 9->10 upgrade, so the two can never diverge.
func applySpeechAsyncSchema(transaction *sql.Tx) error {
	if _, err := transaction.Exec(speechAsyncSchema); err != nil {
		return err
	}
	return validateSpeechAsyncSchema(transaction)
}

// validateSpeechAsyncSchema proves the schema 10 contract: both tables expose
// the documented columns and no row falls outside a frozen domain.
func validateSpeechAsyncSchema(transaction *sql.Tx) error {
	queries := []string{
		"SELECT alias,enabled,character_limit,revision,updated_at,updated_by FROM speech_async_profiles LIMIT 0",
		"SELECT request_id,tenant_id,created_by,alias,upstream_id,provider_model,voice_id,voice_name,params,input_mode,text_characters,character_limit,operation,provider_task_id,state,error_code,provider_state,provider_message,provider_trace_id,file_id,usage_characters,poll_failures,audio_state,audio_format,audio_bytes,audio_sha256,last_poll_error,created_at,submitted_at,provider_started_at,provider_completed_at,fetch_deadline,results_fetched_at,state_changed_at,updated_at,polled_at,retained_until FROM speech_async_tasks LIMIT 0",
	}
	for _, query := range queries {
		rows, err := transaction.Query(query)
		if err != nil {
			return errors.New("speech async schema contract invalid")
		}
		rows.Close()
	}
	domains := []string{
		"SELECT alias FROM speech_async_profiles WHERE enabled NOT IN(0,1) OR character_limit<1 OR character_limit>1000000 LIMIT 1",
		"SELECT request_id FROM speech_async_tasks WHERE state NOT IN('submitting','submit_unknown','queued','running','fetching','succeeded','failed','unavailable') LIMIT 1",
		"SELECT request_id FROM speech_async_tasks WHERE audio_state NOT IN('none','ready','expired') LIMIT 1",
		"SELECT request_id FROM speech_async_tasks WHERE input_mode NOT IN('text') LIMIT 1",
	}
	for _, query := range domains {
		rows, err := transaction.Query(query)
		if err != nil {
			return errors.New("speech async schema contract invalid")
		}
		if rows.Next() {
			rows.Close()
			return errors.New("speech async state domain invalid")
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return errors.New("speech async schema contract invalid")
		}
		rows.Close()
	}
	return nil
}
