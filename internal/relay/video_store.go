package relay

import (
	"database/sql"
	"time"
)

// The single owning storage module for the video capability
// (architecture review: module_responsibilities, dependency_direction). Every
// SQL statement that reads or writes video_tasks or video_images lives in this
// file, as does the usable-candidate read the video capability resolves its
// route from; the worker owns scheduling and the provider seam
// (video_worker.go), the API owns transport and transaction sequencing
// (video_api.go), and the policy owns the frozen business rules
// (video_policy.go) — none of them embed storage statements or reinterpret a
// provider rule. Self-contained helpers open their own short transaction over
// the single SQLite connection; the create-path insert joins the caller's
// transaction so task row, idempotency record and commit stay atomic.

// videoQueryer is the statement surface the storage module needs; *sql.DB and
// *sql.Tx both satisfy it.
type videoQueryer interface {
	QueryRow(query string, args ...any) *sql.Row
	Query(query string, args ...any) (*sql.Rows, error)
}

// videoTaskInsert is one creating task row.
type videoTaskInsert struct {
	id            string
	tenantID      string
	createdBy     string
	alias         string
	upstreamID    int64
	provider      string
	providerModel string
	mode          string
	prompt        string
	params        string
	imageID       sql.NullString
	operation     string
	now           string
}

// insertVideoTask writes the creating row inside the caller's transaction.
func insertVideoTask(transaction *sql.Tx, row videoTaskInsert) error {
	_, err := transaction.Exec("INSERT INTO video_tasks(id,tenant_id,created_by,alias,upstream_id,provider,provider_model,mode,prompt,params,image_id,operation,state,created_at,state_changed_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,'creating',?,?,?)", row.id, row.tenantID, row.createdBy, row.alias, row.upstreamID, row.provider, row.providerModel, row.mode, row.prompt, row.params, row.imageID, row.operation, row.now, row.now, row.now)
	return err
}

// videoTaskFromRow scans the shared projection; list callers leave prompt and
// params empty at the SQL level.
func videoTaskFromRow(scanner rowScanner) (VideoTask, error) {
	return scanVideoTask(scanner)
}

// scanVideoTask scans the 27-column projection with optional leading
// destinations (for example the rowid cursor in list queries).
func scanVideoTask(scanner rowScanner, leading ...any) (VideoTask, error) {
	var value VideoTask
	var imageID sql.NullString
	var usage sql.NullInt64
	var tokens sql.NullInt64
	var polled sql.NullString
	destinations := append([]any{}, leading...)
	destinations = append(destinations, &value.ID, &value.TenantID, &value.CreatedBy, &value.Alias, &value.UpstreamID, &value.Provider, &value.ProviderModel, &value.Mode, &value.Prompt, &value.Params, &imageID, &value.Operation, &value.ProviderTaskID, &value.State, &value.ErrorCode, &value.ProviderState, &value.ProviderMessage, &value.ArtifactState, &value.ArtifactSHA256, &usage, &tokens, &value.QueryExpired, &value.LastPollError, &value.CreatedAt, &value.StateChangedAt, &value.UpdatedAt, &polled)
	err := scanner.Scan(destinations...)
	if imageID.Valid {
		value.ImageID = &imageID.String
	}
	if usage.Valid {
		value.UsageSeconds = &usage.Int64
	}
	if tokens.Valid {
		value.UsageTokens = &tokens.Int64
	}
	if polled.Valid {
		value.PolledAt = &polled.String
	}
	return value, err
}

// videoTaskByID loads one task row without the video BLOB.
func videoTaskByID(source videoQueryer, taskID string) (VideoTask, error) {
	return videoTaskFromRow(source.QueryRow("SELECT "+videoProviderTaskColumns+" FROM video_tasks WHERE id=?", taskID))
}

// videoTaskListRow is one paginated task with its rowid ordering cursor.
type videoTaskListRow struct {
	rowid int64
	task  VideoTask
}

// listVideoTasks reads one page newest-first, scoped to a tenant or
// cross-tenant for the platform administrator.
func listVideoTasks(source videoQueryer, tenantID string, cursor, limit int64) ([]videoTaskListRow, error) {
	query := "SELECT rowid," + videoProviderTaskColumns + " FROM video_tasks"
	arguments := []any{}
	if tenantID != "" {
		query += " WHERE tenant_id=?"
		arguments = append(arguments, tenantID)
	} else {
		query += " WHERE rowid>0"
	}
	query += " AND rowid<? ORDER BY rowid DESC LIMIT ?"
	arguments = append(arguments, cursor, limit+1)
	rows, err := source.Query(query, arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []videoTaskListRow{}
	for rows.Next() {
		var rowID int64
		value, scanErr := scanVideoTask(rows, &rowID)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, videoTaskListRow{rowid: rowID, task: value})
	}
	if rows.Err() != nil {
		return nil, rows.Err()
	}
	return values, nil
}

// videoArtifactBytes reads the stored artifact; an empty or missing read is
// the caller's video_artifact_unavailable signal, never a fallback byte.
func videoArtifactBytes(source videoQueryer, taskID string) ([]byte, error) {
	var data []byte
	err := source.QueryRow("SELECT video FROM video_tasks WHERE id=?", taskID).Scan(&data)
	return data, err
}

// videoImageData loads the referenced first frame for the provider payload.
// The image was validated at upload and re-checked by validateVideoInput
// inside the insert transaction, so a miss here means the row was removed
// mid-flight; the provider then rejects the mismatched request rather than
// the product fabricating an input.
func videoImageData(source videoQueryer, imageID string) ([]byte, string) {
	if imageID == "" {
		return nil, ""
	}
	var data []byte
	var format string
	if err := source.QueryRow("SELECT format,data FROM video_images WHERE id=?", imageID).Scan(&format, &data); err != nil {
		return nil, ""
	}
	return data, format
}

// videoImageRecord is the stored first-frame fact set input validation
// re-checks.
type videoImageRecord struct {
	tenantID string
	bytes    int64
	format   string
	width    int64
	height   int64
}

// videoImageByID loads one uploaded first-frame row for validation.
func videoImageByID(source videoQueryer, imageID string) (videoImageRecord, error) {
	var record videoImageRecord
	err := source.QueryRow("SELECT tenant_id,bytes,format,width,height FROM video_images WHERE id=?", imageID).Scan(&record.tenantID, &record.bytes, &record.format, &record.width, &record.height)
	return record, err
}

// videoImageInsert is one deduplicated upload row.
type videoImageInsert struct {
	id        string
	tenantID  string
	createdBy string
	digest    string
	bytes     int
	format    string
	width     int
	height    int
	now       string
	data      []byte
}

// storeVideoImage writes an upload with same-tenant byte dedup and reads the
// surviving row back: a retry or duplicate upload reuses the row and never
// grows the store (design §3.3). False means the write or readback failed and
// the process is degraded.
func storeVideoImage(db *sql.DB, row videoImageInsert) (string, bool) {
	if _, err := db.Exec("INSERT INTO video_images(id,tenant_id,created_by,sha256,bytes,format,width,height,created_at,data) VALUES(?,?,?,?,?,?,?,?,?,?) ON CONFLICT(tenant_id,sha256) DO NOTHING", row.id, row.tenantID, row.createdBy, row.digest, row.bytes, row.format, row.width, row.height, row.now, row.data); err != nil {
		return "", false
	}
	imageID := ""
	if err := db.QueryRow("SELECT id FROM video_images WHERE tenant_id=? AND sha256=?", row.tenantID, row.digest).Scan(&imageID); err != nil || imageID == "" {
		return "", false
	}
	return imageID, true
}

// dueVideoTasks lists the ids the poll worker must advance: queued/running
// rows past the cadence cutoff and succeeded rows still missing their
// artifact. create_unknown and terminal rows never poll.
func dueVideoTasks(db *sql.DB, cutoff string, batch int) ([]string, error) {
	rows, err := db.Query("SELECT id FROM video_tasks WHERE query_expired=0 AND ((state IN('queued','running') AND (polled_at IS NULL OR polled_at<=?)) OR (state='succeeded' AND artifact_state='pending')) ORDER BY polled_at LIMIT ?", cutoff, batch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// videoTaskUpstream resolves the upstream and the provider a task is bound
// to, for the artifact transfer seam. The task's provider is authoritative:
// a later upstream edit must not change how history is interpreted.
func videoTaskUpstream(source videoQueryer, taskID string) (int64, string, error) {
	var upstreamID int64
	var provider string
	err := source.QueryRow("SELECT upstream_id,provider FROM video_tasks WHERE id=?", taskID).Scan(&upstreamID, &provider)
	return upstreamID, provider, err
}

// videoUsableCandidates reads the candidates that can actually carry a video
// task: the candidate and its upstream are enabled and the upstream holds a
// credential. One read serves both submission route resolution and the
// catalog projection, so the two can never disagree about which rows count.
func videoUsableCandidates(source videoQueryer, alias string) ([]videoCandidateRow, error) {
	rows, err := source.Query("SELECT c.upstream_id,c.remote_model,u.provider FROM route_candidates c JOIN upstream u ON u.id=c.upstream_id WHERE c.alias=? AND c.enabled=1 AND u.enabled=1 AND length(u.token)>0 ORDER BY c.priority DESC,c.upstream_id ASC", alias)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	candidates := []videoCandidateRow{}
	for rows.Next() {
		var candidate videoCandidateRow
		if err := rows.Scan(&candidate.upstreamID, &candidate.remoteModel, &candidate.provider); err != nil {
			return nil, err
		}
		candidates = append(candidates, candidate)
	}
	return candidates, rows.Err()
}

// videoAuthorizationFactsFor reads the authorization facts for one alias and
// tenant. The returned code is the failure classification of the read itself:
// a missing models/grants read is a storage failure, while a missing tenant
// row makes the alias invalid (the pre-split behavior is preserved).
func videoAuthorizationFactsFor(source videoQueryer, tenantID, alias string) (videoAuthorizationFacts, string) {
	var facts videoAuthorizationFacts
	if err := source.QueryRow("SELECT count(*) FROM models WHERE alias=? AND enabled=1 AND kind=?", alias, endpointVideo).Scan(&facts.videoModelCount); err != nil {
		return facts, "storage_unavailable"
	}
	if facts.videoModelCount != 1 {
		_ = source.QueryRow("SELECT kind FROM models WHERE alias=?", alias).Scan(&facts.anyKind)
		return facts, ""
	}
	if err := source.QueryRow("SELECT count(*) FROM tenant_model_grants WHERE tenant_id=? AND alias=?", tenantID, alias).Scan(&facts.granted); err != nil {
		return facts, "storage_unavailable"
	}
	if facts.granted != 1 {
		return facts, ""
	}
	if err := source.QueryRow("SELECT active FROM tenants WHERE id=?", tenantID).Scan(&facts.active); err != nil {
		return facts, "invalid_model"
	}
	return facts, ""
}

// settleVideoCreateOutcome commits the provider create verdict in one short
// transaction: accepted → queued, mapped rejection → failed, everything else
// (timeout, network, interrupted transport) → create_unknown with the reason
// stored for diagnosis. The caller re-reads the row after commit.
func (store *Store) settleVideoCreateOutcome(taskID string, outcome videoCreateOutcome) error {
	now := store.now().UTC().Format(time.RFC3339Nano)
	transaction, err := store.DB.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	var statement string
	var arguments []any
	switch {
	case outcome.accepted:
		statement = "UPDATE video_tasks SET state='queued',provider_task_id=?,provider_state='queued',polled_at=?,state_changed_at=?,updated_at=? WHERE id=? AND state='creating'"
		arguments = []any{outcome.providerTaskID, now, now, now, taskID}
	case outcome.code != "":
		statement = "UPDATE video_tasks SET state='failed',error_code=?,provider_state='failed',provider_message=?,state_changed_at=?,updated_at=? WHERE id=? AND state='creating'"
		arguments = []any{outcome.code, outcome.message, now, now, taskID}
	default:
		statement = "UPDATE video_tasks SET state='create_unknown',provider_message=?,state_changed_at=?,updated_at=? WHERE id=? AND state='creating'"
		arguments = []any{outcome.unknown, now, now, taskID}
	}
	if _, err := transaction.Exec(statement, arguments...); err != nil {
		return err
	}
	return transaction.Commit()
}

// advanceVideoPoll records a provider progress answer for one task.
func advanceVideoPoll(db *sql.DB, taskID, providerState, nowText string) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("UPDATE video_tasks SET provider_state=?,polled_at=?,updated_at=?,last_poll_error='' WHERE id=?", providerState, nowText, nowText, taskID); err != nil {
		return err
	}
	return transaction.Commit()
}

// annotateVideoPollState records a poll failure without touching state or
// polled_at-driven progression; the timestamp still advances so the cadence
// does not spin on a broken upstream.
func annotateVideoPollState(db *sql.DB, taskID, message, nowText string) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("UPDATE video_tasks SET last_poll_error=?,polled_at=?,updated_at=? WHERE id=?", message, nowText, nowText, taskID); err != nil {
		return err
	}
	return transaction.Commit()
}

// flagVideoQueryWindow stops polling a task the provider no longer serves
// while keeping the last known state (AC-5.3).
func flagVideoQueryWindow(db *sql.DB, taskID, nowText string) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("UPDATE video_tasks SET query_expired=1,polled_at=?,updated_at=? WHERE id=?", nowText, nowText, taskID); err != nil {
		return err
	}
	return transaction.Commit()
}

// settleVideoFailureState maps a provider terminal verdict onto the row; the
// product state and the raw provider state are recorded separately so an
// expired Seedance task reads as failed + expired instead of losing which
// side ended it. The CASE keeps a previously stored error code when the
// verdict carries none.
func settleVideoFailureState(db *sql.DB, taskID, state, providerState, code, message, nowText string) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("UPDATE video_tasks SET state=?,provider_state=?,provider_message=?,error_code=CASE WHEN ?='' THEN error_code ELSE ? END,polled_at=?,state_changed_at=?,updated_at=?,last_poll_error='' WHERE id=? AND state IN('queued','running','succeeded','creating')", state, providerState, message, code, code, nowText, nowText, nowText, taskID); err != nil {
		return err
	}
	return transaction.Commit()
}

// settleVideoSuccessState records the terminal success and pushes the
// artifact pipeline: none→pending for the worker's download attempt (AC-7.2).
// Usage is stored in the adapter's own unit: usage_seconds for MiniMax and
// usage_tokens for Seedance, never converted across units (R6).
func settleVideoSuccessState(db *sql.DB, taskID string, usageSeconds, usageTokens *int64, nowText string) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("UPDATE video_tasks SET state='succeeded',provider_state='succeeded',usage_seconds=COALESCE(?,usage_seconds),usage_tokens=COALESCE(?,usage_tokens),artifact_state=CASE WHEN artifact_state='none' THEN 'pending' ELSE artifact_state END,polled_at=?,state_changed_at=CASE WHEN state!='succeeded' THEN ? ELSE state_changed_at END,updated_at=?,last_poll_error='' WHERE id=?", usageSeconds, usageTokens, nowText, nowText, nowText, taskID); err != nil {
		return err
	}
	return transaction.Commit()
}

// storeVideoArtifact commits the fetched bytes with their sha256 in one
// transaction (AC-7.3).
func storeVideoArtifact(db *sql.DB, taskID string, data []byte, digest, nowText string) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("UPDATE video_tasks SET video=?,artifact_state='ready',artifact_sha256=?,updated_at=? WHERE id=?", data, digest, nowText, taskID); err != nil {
		return err
	}
	return transaction.Commit()
}

// annotateVideoArtifactState records an artifact download failure; the task
// stays succeeded with artifact_state=pending for the next tick.
func annotateVideoArtifactState(db *sql.DB, taskID, message, nowText string) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("UPDATE video_tasks SET last_poll_error=?,updated_at=? WHERE id=?", message, nowText, taskID); err != nil {
		return err
	}
	return transaction.Commit()
}

// recoverVideoTasks runs at every open of a schema 6 installation: an
// in-flight creation may or may not have reached the provider, so it becomes
// create_unknown (never retried automatically, no provider task id). queued
// and running rows keep their state — the worker resumes polling them — and
// pending artifacts keep their state for the worker's download retry.
func (store *Store) recoverVideoTasks() error {
	transaction, err := store.DB.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	now := store.now().UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("UPDATE video_tasks SET state='create_unknown',state_changed_at=?,updated_at=? WHERE state='creating'", now, now); err != nil {
		return err
	}
	return transaction.Commit()
}
