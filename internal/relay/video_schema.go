package relay

import (
	"database/sql"
	"errors"
)

// videoSchema introduces the schema 6 video domain: one row per console video
// task, its provider linkage and its artifact bytes (SQLite BLOB, decision
// D-2), plus the deduplicated first-frame image store. The video BLOB column is
// excluded from every list/detail query by convention; only the artifact
// endpoint reads it.
const videoSchema = `CREATE TABLE video_images(id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL REFERENCES tenants(id), created_by TEXT NOT NULL REFERENCES users(id), sha256 TEXT NOT NULL, bytes INTEGER NOT NULL, format TEXT NOT NULL CHECK(format IN('jpeg','png','webp')), width INTEGER NOT NULL, height INTEGER NOT NULL, created_at TEXT NOT NULL, data BLOB NOT NULL, UNIQUE(tenant_id,sha256));
CREATE TABLE video_tasks(id TEXT PRIMARY KEY, tenant_id TEXT NOT NULL REFERENCES tenants(id), created_by TEXT NOT NULL REFERENCES users(id), alias TEXT NOT NULL REFERENCES models(alias), upstream_id INTEGER NOT NULL REFERENCES upstream(id), provider_model TEXT NOT NULL DEFAULT '', mode TEXT NOT NULL CHECK(mode IN('text_to_video','first_frame')), prompt TEXT NOT NULL, params TEXT NOT NULL, image_id TEXT REFERENCES video_images(id), operation TEXT NOT NULL DEFAULT '', provider_task_id TEXT NOT NULL DEFAULT '', state TEXT NOT NULL CHECK(state IN('creating','create_unknown','queued','running','succeeded','failed','cancelled')), error_code TEXT NOT NULL DEFAULT '', provider_state TEXT NOT NULL DEFAULT '', provider_message TEXT NOT NULL DEFAULT '', artifact_state TEXT NOT NULL DEFAULT 'none' CHECK(artifact_state IN('none','pending','ready','unavailable')), artifact_sha256 TEXT NOT NULL DEFAULT '', usage_seconds INTEGER, query_expired INTEGER NOT NULL DEFAULT 0, last_poll_error TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL, state_changed_at TEXT NOT NULL, updated_at TEXT NOT NULL, polled_at TEXT, video BLOB);
CREATE INDEX video_tasks_tenant ON video_tasks(tenant_id,id);
CREATE INDEX video_tasks_due ON video_tasks(polled_at) WHERE state IN('queued','running');`

// createVideoSchema installs the video tables. It must run after the console
// schema (tenants/users) and inside the schema-6 step; video_tasks references
// video_images, so the image table is created first by the statement order.
func createVideoSchema(transaction *sql.Tx) error {
	_, err := transaction.Exec(videoSchema)
	return err
}

// videoKindUpgrade widens the models kind domain from ('chat','embeddings') to
// ('chat','embeddings','video'). SQLite cannot ALTER a CHECK constraint, so
// schema 6 rebuilds the table following the official twelve-step procedure:
// build the new shape beside the old, copy rows, drop the old, rename the
// new. The direct "rename old away, create new" order is not usable here —
// modern SQLite rewrites child REFERENCES clauses to follow a renamed table
// regardless of the foreign-keys pragma, which would repoint every child at
// the discard name. Foreign keys stay off for the whole rebuild so dropping
// the referenced table and copying rows are legal; configurationSchema
// itself stays untouched because the schema 1→2 conversion inserts into
// models positionally before this column exists.
const videoKindUpgrade = `CREATE TABLE models_video_upgrade(alias TEXT PRIMARY KEY, enabled INTEGER NOT NULL CHECK(enabled IN(0,1)), revision INTEGER NOT NULL, legacy_remote_model TEXT, kind TEXT NOT NULL DEFAULT 'chat' CHECK(kind IN('chat','embeddings','video')));
INSERT INTO models_video_upgrade SELECT alias,enabled,revision,legacy_remote_model,kind FROM models;
DROP TABLE models;
ALTER TABLE models_video_upgrade RENAME TO models;`

// videoRebuildChildren lists the tables that reference models(alias); their
// row counts must be identical before and after the rebuild so a broken
// foreign-key graph can never be committed.
var videoRebuildChildren = []string{"route_candidates", "tenant_model_grants", "key_model_grants", "model_bounds", "prices", "model_favorites", "model_route_policies"}

func rebuildModelsForVideo(transaction *sql.Tx) error {
	// Children may not exist yet on older upgrade paths (the routing
	// extension lands after this step on a 1→6 climb); conservation applies
	// to whichever child tables exist at this point.
	counts := func() (map[string]int, error) {
		values := map[string]int{}
		for _, table := range append([]string{"models"}, videoRebuildChildren...) {
			var present int
			if err := transaction.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&present); err != nil {
				return nil, err
			}
			if present == 0 {
				continue
			}
			var count int
			if err := transaction.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil {
				return nil, err
			}
			values[table] = count
		}
		return values, nil
	}
	before, err := counts()
	if err != nil {
		return err
	}
	if _, err := transaction.Exec(videoKindUpgrade); err != nil {
		return err
	}
	after, err := counts()
	if err != nil {
		return err
	}
	for table, count := range before {
		if after[table] != count {
			return errors.New("video kind migration lost rows in " + table)
		}
	}
	return validateModelKinds(transaction)
}

// validateVideoSchema verifies the schema 6 video contract: table shape via
// LIMIT 0 probes and the state domain via a data check.
func validateVideoSchema(transaction *sql.Tx) error {
	queries := []string{
		"SELECT id,tenant_id,created_by,alias,upstream_id,provider_model,mode,prompt,params,image_id,operation,provider_task_id,state,error_code,provider_state,provider_message,artifact_state,artifact_sha256,usage_seconds,query_expired,last_poll_error,created_at,state_changed_at,updated_at,polled_at FROM video_tasks LIMIT 0",
		"SELECT id,tenant_id,created_by,sha256,bytes,format,width,height,created_at,data FROM video_images LIMIT 0",
		"SELECT id FROM video_tasks WHERE state NOT IN('creating','create_unknown','queued','running','succeeded','failed','cancelled') LIMIT 1",
		"SELECT id FROM video_tasks WHERE artifact_state NOT IN('none','pending','ready','unavailable') LIMIT 1",
		"SELECT id FROM video_images WHERE format NOT IN('jpeg','png','webp') LIMIT 1",
	}
	for _, query := range queries {
		rows, err := transaction.Query(query)
		if err != nil {
			return errors.New("video schema contract invalid")
		}
		rows.Close()
	}
	for _, query := range queries[2:] {
		rows, err := transaction.Query(query)
		if err != nil {
			return errors.New("video schema contract invalid")
		}
		if rows.Next() {
			rows.Close()
			return errors.New("video state domain invalid")
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return errors.New("video schema contract invalid")
		}
		rows.Close()
	}
	return nil
}

// videoProviderTaskColumns is the shared projection for task reads that must
// never touch the video BLOB.
const videoProviderTaskColumns = "id,tenant_id,created_by,alias,upstream_id,provider_model,mode,prompt,params,image_id,operation,provider_task_id,state,error_code,provider_state,provider_message,artifact_state,artifact_sha256,usage_seconds,query_expired,last_poll_error,created_at,state_changed_at,updated_at,polled_at"
