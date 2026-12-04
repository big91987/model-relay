package relay

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

// The single owning storage module for the asynchronous long-text speech
// capability (issue #180, design §5/§6). Every statement against
// speech_async_profiles and speech_async_tasks lives here, together with the
// operation-level atomic sequences: admission, guarded submission settlement,
// poll progression, success/failure/unavailable settlement, restart recovery,
// retention expiry and the list/detail/audio reads. The lifecycle orders
// authorization, one provider call and classification; the worker only
// schedules; the API only decodes and maps statuses.

type speechAsyncProfile struct {
	Alias          string
	Enabled        bool
	CharacterLimit int64
	Revision       int64
}

// speechAsyncProfileFor reads one model's capability row. A missing row means
// the model is not offered for background synthesis.
func speechAsyncProfileFor(source videoQueryer, alias string) (speechAsyncProfile, bool, error) {
	var profile speechAsyncProfile
	err := source.QueryRow("SELECT alias,enabled,character_limit,revision FROM speech_async_profiles WHERE alias=?", alias).Scan(&profile.Alias, &profile.Enabled, &profile.CharacterLimit, &profile.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return profile, false, nil
	}
	if err != nil {
		return profile, false, err
	}
	return profile, true, nil
}

// speechAsyncCatalogProjection is the capability-owned catalog projection. The
// async module owns both the profile read and the "offered only when enabled"
// rule (speechAsyncCatalogOffer), so the catalog assembly only transports the
// result (architecture review: state_ownership).
func speechAsyncCatalogProjection(source videoQueryer, alias string) (bool, any, error) {
	profile, found, err := speechAsyncProfileFor(source, alias)
	if err != nil {
		return false, nil, err
	}
	enabled, limit := speechAsyncCatalogOffer(profile, found)
	return enabled, limit, nil
}

// speechAsyncConfigView is the capability endpoint projection.
type speechAsyncConfigView struct {
	Alias          string `json:"alias"`
	Kind           string `json:"kind"`
	Enabled        bool   `json:"enabled"`
	CharacterLimit *int64 `json:"character_limit"`
	Revision       int64  `json:"revision"`
}

// speechAsyncConfigRead reads the model kind and the stored profile. It
// returns the public code: not_found for an unknown alias, model_not_speech for
// a non-speech model, storage_unavailable for a failed read.
func speechAsyncConfigRead(transaction *sql.Tx, alias string) (speechAsyncConfigView, string) {
	view := speechAsyncConfigView{Alias: alias}
	if err := transaction.QueryRow("SELECT kind FROM models WHERE alias=?", alias).Scan(&view.Kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return view, "not_found"
		}
		return view, "storage_unavailable"
	}
	if view.Kind != endpointSpeech {
		return view, "model_not_speech"
	}
	profile, found, err := speechAsyncProfileFor(transaction, alias)
	if err != nil {
		return view, "storage_unavailable"
	}
	if found {
		view.Enabled = profile.Enabled
		limit := profile.CharacterLimit
		view.CharacterLimit = &limit
		view.Revision = profile.Revision
	}
	return view, ""
}

// speechAsyncConfigApply writes the capability switch inside the console
// transaction. The caller has already checked the platform role. Revision
// conflicts and the explicit-limit rule are decided here once.
func speechAsyncConfigApply(transaction *sql.Tx, principal Principal, alias string, input speechAsyncConfigInput, now time.Time) (speechAsyncConfigView, string, int) {
	view, code := speechAsyncConfigRead(transaction, alias)
	if code != "" {
		return view, code, speechAsyncStatusForCode(code)
	}
	profile, found, err := speechAsyncProfileFor(transaction, alias)
	if err != nil {
		return view, "storage_unavailable", 503
	}
	if !validSpeechAsyncConfig(input) {
		return view, "invalid_request", 400
	}
	if found {
		if input.ExpectedRevision == nil {
			return view, "invalid_request", 400
		}
		if *input.ExpectedRevision != profile.Revision {
			return view, "configuration_conflict", 409
		}
	} else if input.ExpectedRevision != nil && *input.ExpectedRevision != 0 {
		return view, "configuration_conflict", 409
	}
	limit := int64(speechAsyncCharacterLimitDefault)
	if found {
		limit = profile.CharacterLimit
	}
	if input.CharacterLimit != nil {
		limit = *input.CharacterLimit
	}
	revision := profile.Revision + 1
	if !found {
		revision = 1
	}
	nowText := now.UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("INSERT INTO speech_async_profiles(alias,enabled,character_limit,revision,updated_at,updated_by) VALUES(?,?,?,?,?,?) ON CONFLICT(alias) DO UPDATE SET enabled=excluded.enabled,character_limit=excluded.character_limit,revision=excluded.revision,updated_at=excluded.updated_at,updated_by=excluded.updated_by", alias, boolInt(*input.Enabled), limit, revision, nowText, principal.ID); err != nil {
		return view, "storage_unavailable", 503
	}
	if auditIdentity(transaction, principal.ID, "", "model.speech_async", alias) != nil {
		return view, "storage_unavailable", 503
	}
	view.Enabled = *input.Enabled
	view.CharacterLimit = &limit
	view.Revision = revision
	return view, "", 200
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

// speechAsyncTask is one stored background task without the audio BLOB.
type speechAsyncTask struct {
	RequestID           string
	TenantID            string
	CreatedBy           string
	Alias               string
	UpstreamID          int64
	ProviderModel       string
	VoiceID             string
	VoiceName           string
	Params              string
	InputMode           string
	TextCharacters      int64
	CharacterLimit      int64
	Operation           string
	ProviderTaskID      string
	State               string
	ErrorCode           string
	ProviderState       string
	ProviderMessage     string
	ProviderTraceID     string
	FileID              string
	UsageCharacters     *int64
	PollFailures        int64
	AudioState          string
	AudioFormat         string
	AudioBytes          int64
	AudioSHA256         string
	LastPollError       string
	CreatedAt           string
	SubmittedAt         *string
	ProviderStartedAt   *string
	ProviderCompletedAt *string
	FetchDeadline       *string
	ResultsFetchedAt    *string
	StateChangedAt      string
	UpdatedAt           string
	PolledAt            *string
	RetainedUntil       *string
}

const speechAsyncTaskColumns = "request_id,tenant_id,created_by,alias,upstream_id,provider_model,voice_id,voice_name,params,input_mode,text_characters,character_limit,operation,provider_task_id,state,error_code,provider_state,provider_message,provider_trace_id,file_id,usage_characters,poll_failures,audio_state,audio_format,audio_bytes,audio_sha256,last_poll_error,created_at,submitted_at,provider_started_at,provider_completed_at,fetch_deadline,results_fetched_at,state_changed_at,updated_at,polled_at,retained_until"

func scanSpeechAsyncTask(scanner rowScanner, leading ...any) (speechAsyncTask, error) {
	var task speechAsyncTask
	var usage sql.NullInt64
	var submitted, started, completed, deadline, fetched, polled, retained sql.NullString
	destinations := append([]any{}, leading...)
	destinations = append(destinations,
		&task.RequestID, &task.TenantID, &task.CreatedBy, &task.Alias, &task.UpstreamID,
		&task.ProviderModel, &task.VoiceID, &task.VoiceName, &task.Params, &task.InputMode,
		&task.TextCharacters, &task.CharacterLimit, &task.Operation, &task.ProviderTaskID,
		&task.State, &task.ErrorCode, &task.ProviderState, &task.ProviderMessage,
		&task.ProviderTraceID, &task.FileID, &usage, &task.PollFailures, &task.AudioState,
		&task.AudioFormat, &task.AudioBytes, &task.AudioSHA256, &task.LastPollError,
		&task.CreatedAt, &submitted, &started, &completed, &deadline, &fetched,
		&task.StateChangedAt, &task.UpdatedAt, &polled, &retained,
	)
	err := scanner.Scan(destinations...)
	if usage.Valid {
		task.UsageCharacters = &usage.Int64
	}
	task.SubmittedAt = nullableString(submitted)
	task.ProviderStartedAt = nullableString(started)
	task.ProviderCompletedAt = nullableString(completed)
	task.FetchDeadline = nullableString(deadline)
	task.ResultsFetchedAt = nullableString(fetched)
	task.PolledAt = nullableString(polled)
	task.RetainedUntil = nullableString(retained)
	return task, err
}

func nullableString(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	text := value.String
	return &text
}

func speechAsyncTaskByID(source videoQueryer, requestID string) (speechAsyncTask, error) {
	return scanSpeechAsyncTask(source.QueryRow("SELECT "+speechAsyncTaskColumns+" FROM speech_async_tasks WHERE request_id=?", requestID))
}

// speechAsyncTaskExists is how the reconciliation handler identifies the
// capability of one request: the presence of the async task row is the durable
// discriminator.
func speechAsyncTaskExists(transaction *sql.Tx, requestID string) (bool, error) {
	var count int
	err := transaction.QueryRow("SELECT count(*) FROM speech_async_tasks WHERE request_id=?", requestID).Scan(&count)
	return count > 0, err
}

// speechAsyncReconcilable resolves the async capability's reconciliation
// verdict for one request: whether it is a background task at all, and if so
// whether the capability allows an operator reconciliation in that state. The
// shared reconciliation operation consumes the verdict; the async state
// vocabulary and its eligibility rule stay in this module
// (architecture review: business_rule_ownership).
func speechAsyncReconcilable(transaction *sql.Tx, requestID, state string) (bool, bool, error) {
	async, err := speechAsyncTaskExists(transaction, requestID)
	if err != nil || !async {
		return async, false, err
	}
	return true, speechAsyncReconciliationAllowed(state), nil
}

// speechAsyncTaskListRow is one paginated task plus its rowid ordering cursor.
type speechAsyncTaskListRow struct {
	rowid int64
	task  speechAsyncTask
}

func listSpeechAsyncTasks(source videoQueryer, tenantID string, cursor, limit int64) ([]speechAsyncTaskListRow, error) {
	query := "SELECT rowid," + speechAsyncTaskColumns + " FROM speech_async_tasks"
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
	values := []speechAsyncTaskListRow{}
	for rows.Next() {
		var rowID int64
		task, scanErr := scanSpeechAsyncTask(rows, &rowID)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, speechAsyncTaskListRow{rowid: rowID, task: task})
	}
	return values, rows.Err()
}

// dueSpeechAsyncTasks lists the ids the worker may advance this round. The
// polled_at column carries both the next-try time (backoff) and the normal
// cadence, so one index serves both.
func dueSpeechAsyncTasks(db *sql.DB, cutoff string, batch int) ([]string, error) {
	rows, err := db.Query("SELECT request_id FROM speech_async_tasks WHERE state IN('queued','running','fetching') AND (polled_at IS NULL OR polled_at<=?) ORDER BY polled_at LIMIT ?", cutoff, batch)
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

// speechAsyncAdmission is the committed admission the caller turns into exactly
// one provider submission. Replay is non-nil when the key-scoped operation was
// already claimed by an identical earlier submission.
type speechAsyncAdmission struct {
	RequestID   string
	UpstreamID  int64
	RemoteModel string
	Text        string
	VoiceID     string
	Params      speechParams
	Replay      map[string]any
}

// admitSpeechAsyncSynthesis is the operation-level atomic admission for one
// background task. It composes authorization, the per-model capability switch,
// input validation against the stored counted limit, the character price, the
// request row, the task row, the shared admission reservation and the
// key-scoped idempotency claim in one transaction. The provider is never
// reached before this commits (design D-2).
func (server *Server) admitSpeechAsyncSynthesis(principal Principal, tenantID, keyID, operation string, input SpeechAsyncInput, now time.Time) (speechAsyncAdmission, string, int) {
	admission := speechAsyncAdmission{Text: speechAsyncText(input.Text)}
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	upstreamID, remoteModel, code, ok := speechAuthorizedModel(transaction, principal, tenantID, keyID, input.Alias, now)
	if !ok {
		return admission, code, speechAsyncStatusForCode(code)
	}
	// A private voice is only enabled for the synchronous entry in this change;
	// the background long-text entry refuses it before touching a provider
	// (design D-1). The private-voice directory asks each capability's own
	// resolver; this entry consumes only the ownership classification and never
	// binds or interprets a capability's row.
	if voice, err := resolveSpeechPrivateVoice(transaction, server.Store.Schema, tenantID, principal.ID, input.VoiceID, input.Alias, keyID, false); err != nil {
		return admission, "storage_unavailable", 503
	} else if code := speechVoiceEntryRefusal(voice.Access, false, true); code != "" {
		return admission, code, speechAsyncStatusForCode(code)
	}
	profile, found, err := speechAsyncProfileFor(transaction, input.Alias)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	if !found || !profile.Enabled {
		return admission, "speech_async_disabled", 409
	}
	validationCode, text := validateSpeechAsyncInput(input, profile.CharacterLimit)
	if validationCode != "" {
		return admission, validationCode, speechAsyncStatusForCode(validationCode)
	}
	admission.Text = text
	admission.UpstreamID, admission.RemoteModel = upstreamID, remoteModel
	characters := speechAsyncCharacterCount(text)
	price, priced, err := speechPriceFor(transaction, input.Alias, upstreamID, now)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	if !priced {
		return admission, "speech_price_required", speechAsyncStatusForCode("speech_price_required")
	}
	admission.Params = speechParamsFor(SpeechSynthesisInput{Speed: input.Speed, Vol: input.Vol, Pitch: input.Pitch})
	admission.VoiceID = input.VoiceID
	fingerprint := speechAsyncOperationFingerprint(input.Alias, input.VoiceID, text, admission.Params)
	prior, err := generationOperation(transaction, keyID, operation, fingerprint)
	if err != nil {
		if err.Error() == "idempotency_conflict" {
			return admission, "idempotency_conflict", 409
		}
		return admission, "storage_unavailable", 503
	}
	if prior != "" {
		projection, replayed := speechAsyncExistingProjection(transaction, prior, now)
		transaction.Rollback()
		if !replayed {
			return admission, "idempotency_conflict", 409
		}
		admission.RequestID, admission.Replay = prior, projection
		return admission, "", 200
	}
	requestID := randomSecret(16)
	admission.RequestID = requestID
	record := Record{ID: requestID, Time: now.UTC().Format(time.RFC3339Nano), KeyID: keyID, Alias: input.Alias, Model: remoteModel}
	canonical, _ := canonicalSpeechParams(admission.Params)
	if err := startCharacterRequest(transaction, server.Store, record, false); err != nil {
		return admission, "storage_unavailable", 503
	}
	if err := insertSpeechAsyncTask(transaction, speechAsyncTask{
		RequestID:      requestID,
		TenantID:       tenantID,
		CreatedBy:      principal.ID,
		Alias:          input.Alias,
		UpstreamID:     upstreamID,
		ProviderModel:  remoteModel,
		VoiceID:        input.VoiceID,
		Params:         canonical,
		InputMode:      speechAsyncInputModeText,
		TextCharacters: characters,
		CharacterLimit: profile.CharacterLimit,
		Operation:      operation,
		CreatedAt:      record.Time,
	}); err != nil {
		return admission, "storage_unavailable", 503
	}
	if code, status := admitCharacterReservation(transaction, requestID, tenantID, keyID, characters, price.TenantRate, now); code != "" {
		return admission, code, status
	}
	if err := insertSpeechPrice(transaction, requestID, price); err != nil {
		return admission, "storage_unavailable", 503
	}
	if err := claimGenerationOperation(transaction, keyID, operation, fingerprint, requestID); err != nil {
		transaction.Rollback()
		return readBackSpeechAsyncClaim(server.Store, admission, keyID, operation, fingerprint, now)
	}
	if transaction.Commit() != nil {
		return admission, "storage_unavailable", 503
	}
	return admission, "", 200
}

// readBackSpeechAsyncClaim resolves a lost key-scoped claim race by replaying
// the concurrent winner instead of submitting twice.
func readBackSpeechAsyncClaim(store *Store, admission speechAsyncAdmission, keyID, operation string, fingerprint []byte, now time.Time) (speechAsyncAdmission, string, int) {
	readback, err := store.DB.Begin()
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	defer readback.Rollback()
	prior, priorErr := generationOperation(readback, keyID, operation, fingerprint)
	if priorErr != nil || prior == "" {
		return admission, "storage_unavailable", 503
	}
	projection, ok := speechAsyncExistingProjection(readback, prior, now)
	if !ok {
		return admission, "storage_unavailable", 503
	}
	admission.RequestID, admission.Replay = prior, projection
	return admission, "", 200
}

// insertSpeechAsyncTask writes the submitting row inside the caller's
// transaction.
func insertSpeechAsyncTask(transaction *sql.Tx, task speechAsyncTask) error {
	_, err := transaction.Exec("INSERT INTO speech_async_tasks(request_id,tenant_id,created_by,alias,upstream_id,provider_model,voice_id,voice_name,params,input_mode,text_characters,character_limit,operation,state,created_at,state_changed_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,'submitting',?,?,?)", task.RequestID, task.TenantID, task.CreatedBy, task.Alias, task.UpstreamID, task.ProviderModel, task.VoiceID, task.VoiceName, task.Params, task.InputMode, task.TextCharacters, task.CharacterLimit, task.Operation, task.CreatedAt, task.CreatedAt, task.CreatedAt)
	return err
}

// speechAsyncSubmitOutcome is the lifecycle's fully-classified submit verdict:
// confirmed acceptance, definite rejection, or unknown.
type speechAsyncSubmitOutcome struct {
	Accepted       bool
	ProviderTaskID string
	TraceID        string
	Code           string
	Message        string
	Unknown        bool
}

// settleSpeechAsyncSubmission writes the submit verdict once under a state
// guard. An accepted task keeps the admission reservation and marks the fee
// pending; a definite rejection releases everything; unknown releases the
// reservation but keeps the fee pending. The request lifecycle follows the
// same three-way split (design §6.2).
func (store *Store) settleSpeechAsyncSubmission(requestID string, outcome speechAsyncSubmitOutcome, now time.Time) error {
	transaction, err := store.DB.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	var statement string
	var arguments []any
	switch {
	case outcome.Accepted:
		statement = "UPDATE speech_async_tasks SET state='queued',provider_task_id=?,provider_trace_id=?,submitted_at=?,state_changed_at=?,updated_at=?,polled_at=?,last_poll_error='',error_code='' WHERE request_id=? AND state='submitting'"
		arguments = []any{outcome.ProviderTaskID, sanitizeProviderMessage(outcome.TraceID), nowText, nowText, nowText, nowText, requestID}
	case outcome.Unknown:
		statement = "UPDATE speech_async_tasks SET state='submit_unknown',error_code='speech_async_submit_unknown',provider_message=?,state_changed_at=?,updated_at=? WHERE request_id=? AND state='submitting'"
		arguments = []any{sanitizeProviderMessage(outcome.Message), nowText, nowText, requestID}
	default:
		statement = "UPDATE speech_async_tasks SET state='failed',error_code=?,provider_state='failed',provider_message=?,state_changed_at=?,updated_at=? WHERE request_id=? AND state='submitting'"
		arguments = []any{outcome.Code, sanitizeProviderMessage(outcome.Message), nowText, nowText, requestID}
	}
	result, err := transaction.Exec(statement, arguments...)
	if err != nil {
		return err
	}
	if rows, err := result.RowsAffected(); err != nil {
		return err
	} else if rows == 0 {
		// Another path already settled the submission (for example restart
		// recovery); read back the durable state and write nothing twice.
		return transaction.Commit()
	}
	var duration int64
	_ = transaction.QueryRow("SELECT CAST((julianday(?) - julianday(created_at)) * 86400000 AS INTEGER) FROM speech_async_tasks WHERE request_id=?", nowText, requestID).Scan(&duration)
	switch {
	case outcome.Accepted:
		if _, err := transaction.Exec("UPDATE requests SET state='accepted',error_code='' WHERE id=? AND state='started'", requestID); err != nil {
			return err
		}
		_, err = transaction.Exec("UPDATE admissions SET running=0,pending=1,revision=revision+1 WHERE request_id=?", requestID)
	case outcome.Unknown:
		if _, err := transaction.Exec("UPDATE requests SET state='submit_unknown',error_code='speech_async_submit_unknown',duration_ms=?,attempts_complete=1 WHERE id=? AND state='started'", duration, requestID); err != nil {
			return err
		}
		_, err = transaction.Exec("UPDATE admissions SET running=0,pending=1,fee_reserved=0,revision=revision+1 WHERE request_id=?", requestID)
	default:
		if _, err := transaction.Exec("UPDATE requests SET state='upstream_failed',error_code=?,duration_ms=?,attempts_complete=1 WHERE id=? AND state='started'", outcome.Code, duration, requestID); err != nil {
			return err
		}
		_, err = transaction.Exec("UPDATE admissions SET running=0,pending=0,fee_reserved=0,revision=revision+1 WHERE request_id=?", requestID)
	}
	if err != nil {
		return err
	}
	return transaction.Commit()
}

// advanceSpeechAsyncRunning records a provider "Processing" answer without
// leaving the queued/running band.
func advanceSpeechAsyncRunning(db *sql.DB, taskID string, result speechAsyncQueryResult, now time.Time) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("UPDATE speech_async_tasks SET state='running',provider_state=?,provider_message=?,provider_trace_id=COALESCE(NULLIF(?,''),provider_trace_id),usage_characters=COALESCE(?,usage_characters),provider_started_at=COALESCE(provider_started_at,?),polled_at=?,poll_failures=0,last_poll_error='',state_changed_at=CASE WHEN state!='running' THEN ? ELSE state_changed_at END,updated_at=? WHERE request_id=? AND state IN('queued','running')", result.ProviderState, sanitizeProviderMessage(result.ProviderMessage), sanitizeProviderMessage(result.TraceID), result.UsageCharacters, nowText, nowText, nowText, nowText, taskID); err != nil {
		return err
	}
	return transaction.Commit()
}

// advanceSpeechAsyncFetching records the first observed success. The nine-hour
// fetch deadline starts at this observation and never moves.
func advanceSpeechAsyncFetching(db *sql.DB, taskID string, result speechAsyncQueryResult, now time.Time) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	deadline := now.Add(speechAsyncFetchWindow).UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("UPDATE speech_async_tasks SET state='fetching',provider_state=?,provider_message=?,provider_trace_id=COALESCE(NULLIF(?,''),provider_trace_id),file_id=CASE WHEN ?='' THEN file_id ELSE ? END,usage_characters=COALESCE(?,usage_characters),provider_completed_at=COALESCE(provider_completed_at,?),fetch_deadline=COALESCE(fetch_deadline,?),polled_at=?,poll_failures=0,last_poll_error='',error_code='',state_changed_at=CASE WHEN state!='fetching' THEN ? ELSE state_changed_at END,updated_at=? WHERE request_id=? AND state IN('queued','running','fetching')", result.ProviderState, sanitizeProviderMessage(result.ProviderMessage), sanitizeProviderMessage(result.TraceID), result.FileID, result.FileID, result.UsageCharacters, nowText, deadline, nowText, nowText, nowText, taskID); err != nil {
		return err
	}
	return transaction.Commit()
}

// annotateSpeechAsyncPoll keeps the last known state, records the diagnostic
// and schedules the backoff retry.
func annotateSpeechAsyncPoll(db *sql.DB, taskID, message string, next, now time.Time) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("UPDATE speech_async_tasks SET last_poll_error=?,poll_failures=poll_failures+1,polled_at=?,updated_at=? WHERE request_id=? AND state IN('queued','running','fetching')", sanitizeProviderMessage(message), next.UTC().Format(time.RFC3339Nano), now.UTC().Format(time.RFC3339Nano), taskID); err != nil {
		return err
	}
	return transaction.Commit()
}

func speechAsyncDurationMS(task speechAsyncTask, now time.Time) int64 {
	created, err := time.Parse(time.RFC3339Nano, task.CreatedAt)
	if err != nil {
		return 0
	}
	milliseconds := now.Sub(created).Milliseconds()
	if milliseconds < 0 {
		return 0
	}
	return milliseconds
}

// settleSpeechAsyncQueryFailure records an explicit provider task failure or
// expiry. The accepted request keeps its fee pending: the provider may already
// have produced billable characters, so the product never claims a confirmed
// zero.
func settleSpeechAsyncQueryFailure(db *sql.DB, task speechAsyncTask, code, message, providerState string, now time.Time) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	settled, err := transaction.Exec("UPDATE speech_async_tasks SET state='failed',error_code=?,provider_state=?,provider_message=?,state_changed_at=?,updated_at=?,polled_at=? WHERE request_id=? AND state IN('queued','running','fetching')", code, providerState, sanitizeProviderMessage(message), nowText, nowText, nowText, task.RequestID)
	if err != nil {
		return err
	}
	if rows, err := settled.RowsAffected(); err != nil || rows == 0 {
		return err
	}
	if _, err := transaction.Exec("UPDATE requests SET state='upstream_failed',error_code=?,duration_ms=?,usage_unit='characters',usage_characters=NULL,attempts_complete=1 WHERE id=? AND state='accepted'", code, speechAsyncDurationMS(task, now), task.RequestID); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=1,fee_reserved=0,revision=revision+1 WHERE request_id=?", task.RequestID); err != nil {
		return err
	}
	return transaction.Commit()
}

// settleSpeechAsyncSuccess stores the product's own copy of the audio and
// closes the request. usage is the provider receipt when reported; without one
// the request succeeds but its fee stays pending. The guarded request update
// makes exactly one terminal path win.
func settleSpeechAsyncSuccess(db *sql.DB, task speechAsyncTask, data []byte, usage *int64, trace, providerState string, now time.Time, retention time.Duration) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	retained := now.Add(retention).UTC().Format(time.RFC3339Nano)
	duration := speechAsyncDurationMS(task, now)
	var characters any
	if usage != nil {
		characters = *usage
	}
	settled, err := transaction.Exec("UPDATE requests SET state='success',error_code='',duration_ms=?,usage_unit='characters',usage_characters=?,successful_upstream_id=?,committed_at=?,attempts_complete=1 WHERE id=? AND state='accepted'", duration, characters, task.UpstreamID, nowText, task.RequestID)
	if err != nil {
		return err
	}
	if rows, err := settled.RowsAffected(); err != nil || rows == 0 {
		return errSettlementLost
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	if _, err := transaction.Exec("UPDATE speech_async_tasks SET state='succeeded',audio=?,audio_format='mp3',audio_bytes=?,audio_sha256=?,audio_state='ready',usage_characters=?,provider_trace_id=COALESCE(NULLIF(?,''),provider_trace_id),provider_state='Success',provider_message='',error_code='',last_poll_error='',results_fetched_at=?,retained_until=?,state_changed_at=?,updated_at=?,polled_at=? WHERE request_id=? AND state IN('queued','running','fetching')", data, len(data), hash, usage, sanitizeProviderMessage(trace), nowText, retained, nowText, nowText, nowText, task.RequestID); err != nil {
		return err
	}
	if usage == nil {
		if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=1,fee_reserved=0,revision=revision+1 WHERE request_id=?", task.RequestID); err != nil {
			return err
		}
		return transaction.Commit()
	}
	if err := writeSpeechAsyncCharge(transaction, task.RequestID, *usage, "speech_async", "provider_usage_characters"); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=0,fee_reserved=0,revision=revision+1 WHERE request_id=?", task.RequestID); err != nil {
		return err
	}
	return transaction.Commit()
}

// settleSpeechAsyncUnavailable closes a success that could not be retrieved
// before the provider link window ended. It keeps the provider usage and
// charges it when the receipt exists; nothing pretends the audio was retrieved.
func settleSpeechAsyncUnavailable(db *sql.DB, task speechAsyncTask, usage *int64, code, message string, now time.Time) error {
	transaction, err := db.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	var characters any
	if usage != nil {
		characters = *usage
	}
	settled, err := transaction.Exec("UPDATE requests SET state='result_unavailable',error_code=?,duration_ms=?,usage_unit='characters',usage_characters=?,attempts_complete=1 WHERE id=? AND state='accepted'", code, speechAsyncDurationMS(task, now), characters, task.RequestID)
	if err != nil {
		return err
	}
	if rows, err := settled.RowsAffected(); err != nil || rows == 0 {
		return errSettlementLost
	}
	if _, err := transaction.Exec("UPDATE speech_async_tasks SET state='unavailable',error_code=?,provider_message=?,usage_characters=COALESCE(?,usage_characters),audio_state=CASE WHEN audio_state='ready' THEN audio_state ELSE 'none' END,state_changed_at=?,updated_at=?,polled_at=? WHERE request_id=? AND state IN('queued','running','fetching')", code, sanitizeProviderMessage(message), usage, nowText, nowText, nowText, task.RequestID); err != nil {
		return err
	}
	if usage == nil {
		if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=1,fee_reserved=0,revision=revision+1 WHERE request_id=?", task.RequestID); err != nil {
			return err
		}
		return transaction.Commit()
	}
	if err := writeSpeechAsyncCharge(transaction, task.RequestID, *usage, "speech_async", "provider_usage_characters"); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=0,fee_reserved=0,revision=revision+1 WHERE request_id=?", task.RequestID); err != nil {
		return err
	}
	return transaction.Commit()
}

// writeSpeechAsyncCharge writes the single character charge entry from the
// snapshotted rates. The amount rule stays in speech_accounting.go.
func writeSpeechAsyncCharge(transaction *sql.Tx, requestID string, characters int64, reason, evidence string) error {
	costRate, feeRate, err := speechAdmissionRates(transaction, requestID)
	if err != nil {
		return err
	}
	cost, fee, err := speechChargeAmountsFor(characters, costRate, feeRate)
	if err != nil {
		return err
	}
	var period string
	if transaction.QueryRow("SELECT period FROM admissions WHERE request_id=?", requestID).Scan(&period) != nil {
		return errors.New("storage_unavailable")
	}
	_, err = transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters) VALUES(?,?,1,1,?,0,0,?,?,?,?,?)", randomSecret(16), requestID, period, cost, fee, reason, evidence, characters)
	return err
}

// speechAsyncAudioBytes reads the product's stored copy.
func speechAsyncAudioBytes(source videoQueryer, requestID string) ([]byte, string, error) {
	var data []byte
	var state string
	err := source.QueryRow("SELECT audio,audio_state FROM speech_async_tasks WHERE request_id=?", requestID).Scan(&data, &state)
	return data, state, err
}

// expireSpeechAsyncAudio clears expired BLOBs while preserving every ledger
// fact. It is idempotent and touches only async task rows.
func expireSpeechAsyncAudio(db *sql.DB, now time.Time) (int64, error) {
	result, err := db.Exec("UPDATE speech_async_tasks SET audio=NULL,audio_state='expired' WHERE audio_state='ready' AND retained_until IS NOT NULL AND julianday(retained_until)<=julianday(?)", now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func expireSpeechAsyncAudioAt(db *sql.DB, requestID string) {
	_, _ = db.Exec("UPDATE speech_async_tasks SET audio=NULL,audio_state='expired' WHERE request_id=? AND audio_state='ready'", requestID)
}

// speechAsyncAudioExpired applies the retention boundary at read time.
func speechAsyncAudioExpired(task speechAsyncTask, now time.Time) bool {
	if task.AudioState != "ready" || task.RetainedUntil == nil {
		return task.AudioState == "expired"
	}
	retained, err := time.Parse(time.RFC3339Nano, *task.RetainedUntil)
	return err == nil && !now.Before(retained)
}

// recoverSpeechAsyncTasks is the restart step: a task still in submitting has
// an unknown provider outcome, because the single submission may have happened.
// It becomes submit_unknown and is never resubmitted automatically; the
// request follows, and the fee stays pending. queued/running/fetching rows keep
// their provider task id and continue under the worker.
func (store *Store) recoverSpeechAsyncTasks() error {
	transaction, err := store.DB.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	nowText := store.now().UTC().Format(time.RFC3339Nano)
	// Only the rows interrupted inside the submission window are recovered; an
	// old submit_unknown row (possibly already reconciled and settled) must not
	// be reopened on every restart.
	rows, err := transaction.Query("SELECT request_id FROM speech_async_tasks WHERE state='submitting'")
	if err != nil {
		return err
	}
	requestIDs := []string{}
	for rows.Next() {
		var requestID string
		if err := rows.Scan(&requestID); err != nil {
			rows.Close()
			return err
		}
		requestIDs = append(requestIDs, requestID)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, requestID := range requestIDs {
		if _, err := transaction.Exec("UPDATE speech_async_tasks SET state='submit_unknown',error_code='speech_async_submit_unknown',provider_message='submission window interrupted',state_changed_at=?,updated_at=? WHERE request_id=? AND state='submitting'", nowText, nowText, requestID); err != nil {
			return err
		}
		if _, err := transaction.Exec("UPDATE requests SET state='submit_unknown',error_code='speech_async_submit_unknown',attempts_complete=1 WHERE id=? AND state IN('started','process_interrupted')", requestID); err != nil {
			return err
		}
		if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=1,fee_reserved=0,revision=revision+1 WHERE request_id=?", requestID); err != nil {
			return err
		}
	}
	return transaction.Commit()
}

// speechAsyncResultProjection is the fee source rule: a charge entry named for
// the async receipt wins, then an operator reconciliation, otherwise the
// admission's pending flag decides between unknown and not charged.
func speechAsyncFeeSource(transaction *sql.Tx, requestID string) (string, int64, int64, int64, int64, error) {
	var cost, fee, characters, entries, receipt, reconciliation, pending int64
	err := transaction.QueryRow("SELECT coalesce(sum(cost),0),coalesce(sum(fee),0),coalesce(sum(characters),0),count(*),coalesce(sum(CASE WHEN reason='speech_async' THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN reason='speech_async_reconciliation' THEN 1 ELSE 0 END),0) FROM charge_entries WHERE request_id=?", requestID).Scan(&cost, &fee, &characters, &entries, &receipt, &reconciliation)
	if err != nil {
		return "", 0, 0, 0, 0, err
	}
	if err := transaction.QueryRow("SELECT coalesce(pending,0) FROM admissions WHERE request_id=?", requestID).Scan(&pending); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", 0, 0, 0, 0, err
	}
	source := "not_charged"
	switch {
	case receipt > 0:
		source = "provider_receipt"
	case reconciliation > 0:
		source = "reconciliation"
	case pending > 0:
		source = "unknown"
	}
	return source, cost, fee, characters, entries, nil
}

// speechAsyncProjection renders one task. detail adds the diagnostic fields the
// compact list deliberately omits (operation, provider task identity, params,
// provider message and the last poll error).
func speechAsyncProjection(transaction *sql.Tx, task speechAsyncTask, now time.Time, detail bool) (map[string]any, bool) {
	var state string
	var running, pending, feeReserved sql.NullInt64
	var admissionID sql.NullString
	if err := transaction.QueryRow("SELECT r.state,a.request_id,a.running,a.pending,a.fee_reserved FROM requests r LEFT JOIN admissions a ON a.request_id=r.id WHERE r.id=?", task.RequestID).Scan(&state, &admissionID, &running, &pending, &feeReserved); err != nil {
		return nil, false
	}
	status := feeStatus(state, admissionID.Valid, running.Int64, pending.Int64, 0, feeReserved.Int64)
	source, cost, fee, characters, entries, err := speechAsyncFeeSource(transaction, task.RequestID)
	if err != nil {
		return nil, false
	}
	audioState := task.AudioState
	if audioState == "ready" && speechAsyncAudioExpired(task, now) {
		audioState = "expired"
	}
	value := map[string]any{
		"request_id":            task.RequestID,
		"state":                 task.State,
		"error_code":            task.ErrorCode,
		"alias":                 task.Alias,
		"voice_id":              task.VoiceID,
		"voice_name":            task.VoiceName,
		"input_mode":            task.InputMode,
		"text_characters":       task.TextCharacters,
		"character_limit":       task.CharacterLimit,
		"usage_characters":      speechUsageConfirmed(task.UsageCharacters),
		"confirmed_characters":  characters,
		"fee_status":            status,
		"fee_source":            source,
		"audio_state":           audioState,
		"audio_format":          task.AudioFormat,
		"audio_bytes":           task.AudioBytes,
		"retained_until":        task.RetainedUntil,
		"created_at":            task.CreatedAt,
		"submitted_at":          task.SubmittedAt,
		"provider_started_at":   task.ProviderStartedAt,
		"provider_completed_at": task.ProviderCompletedAt,
		"results_fetched_at":    task.ResultsFetchedAt,
		"state_changed_at":      task.StateChangedAt,
	}
	if entries == 0 {
		value["cost_micro_usd"] = nil
		value["fee_micro_usd"] = nil
	} else {
		value["cost_micro_usd"] = formatMicro(cost)
		value["fee_micro_usd"] = formatMicro(fee)
	}
	if detail {
		value["params"] = task.Params
		value["operation"] = task.Operation
		value["provider_task_id"] = task.ProviderTaskID
		value["provider_state"] = task.ProviderState
		value["provider_message"] = task.ProviderMessage
		value["last_poll_error"] = task.LastPollError
		value["fetch_deadline"] = task.FetchDeadline
	}
	return value, true
}

// speechAsyncExistingProjection is the replay/read-back projection inside one
// caller transaction.
func speechAsyncExistingProjection(transaction *sql.Tx, requestID string, now time.Time) (map[string]any, bool) {
	task, err := speechAsyncTaskByID(transaction, requestID)
	if err != nil {
		return nil, false
	}
	return speechAsyncProjection(transaction, task, now, true)
}

// readSpeechAsyncProjection renders one task in its own short read-only
// transaction after the POST settlement.
func (server *Server) readSpeechAsyncProjection(requestID string) (map[string]any, error) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer transaction.Rollback()
	projection, ok := speechAsyncExistingProjection(transaction, requestID, server.Store.now())
	if !ok {
		return nil, errors.New("storage_unavailable")
	}
	return projection, nil
}

// loadSpeechAsyncTask applies the shared ledger visibility rule and returns the
// task row. Every denial is the same not_found so existence never leaks.
func (server *Server) loadSpeechAsyncTask(principal Principal, requestID string) (speechAsyncTask, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return speechAsyncTask{}, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	if _, code, status := speechVisibleTenant(transaction, principal, requestID); code != "" {
		return speechAsyncTask{}, code, status
	}
	task, err := speechAsyncTaskByID(transaction, requestID)
	if err != nil {
		return speechAsyncTask{}, "not_found", 404
	}
	return task, "", 200
}

// loadSpeechAsyncProjection renders the detail endpoint.
func (server *Server) loadSpeechAsyncProjection(principal Principal, requestID string) (map[string]any, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	if _, code, status := speechVisibleTenant(transaction, principal, requestID); code != "" {
		return nil, code, status
	}
	projection, ok := speechAsyncExistingProjection(transaction, requestID, server.Store.now())
	if !ok {
		return nil, "not_found", 404
	}
	return projection, "", 200
}

// loadSpeechAsyncAudio applies visibility, then the retention boundary, then
// reads the product's own bytes. Expired audio is flipped at read time; the
// ledger facts are never touched.
func (server *Server) loadSpeechAsyncAudio(principal Principal, requestID string) (speechAsyncTask, []byte, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return speechAsyncTask{}, nil, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	if _, code, status := speechVisibleTenant(transaction, principal, requestID); code != "" {
		return speechAsyncTask{}, nil, code, status
	}
	task, err := speechAsyncTaskByID(transaction, requestID)
	if err != nil {
		return speechAsyncTask{}, nil, "not_found", 404
	}
	now := server.Store.now()
	if speechAsyncAudioExpired(task, now) {
		transaction.Rollback()
		expireSpeechAsyncAudioAt(server.Store.DB, requestID)
		return task, nil, "speech_audio_expired", 410
	}
	if task.AudioState != "ready" {
		return task, nil, "speech_audio_unavailable", 409
	}
	data, state, err := speechAsyncAudioBytes(transaction, requestID)
	if err != nil || state != "ready" || len(data) == 0 {
		return task, nil, "speech_audio_unavailable", 409
	}
	return task, data, "", 200
}

// enrichSpeechAsyncRows adds the async task projection and its audio path to
// ledger rows. It mirrors enrichSpeechRows for the sync entry; a row is only
// touched when the task row exists.
func enrichSpeechAsyncRows(transaction *sql.Tx, values []map[string]any, now time.Time) error {
	if len(values) == 0 {
		return nil
	}
	ids := make([]string, 0, len(values))
	index := make(map[string]map[string]any, len(values))
	for _, value := range values {
		id, _ := value["id"].(string)
		if id == "" {
			continue
		}
		ids = append(ids, id)
		index[id] = value
	}
	if len(ids) == 0 {
		return nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	arguments := make([]any, len(ids))
	for position, id := range ids {
		arguments[position] = id
	}
	rows, err := transaction.Query("SELECT request_id,voice_id,voice_name,audio_state,retained_until,text_characters,character_limit,provider_state,provider_message,params,created_at,results_fetched_at,coalesce((SELECT sum(e.characters) FROM charge_entries e WHERE e.request_id=speech_async_tasks.request_id),0) FROM speech_async_tasks WHERE request_id IN ("+placeholders+")", arguments...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, voiceID, voiceName, state, providerState, providerMessage, params, createdAt string
		var textCharacters, characterLimit, confirmed int64
		var retained, fetched sql.NullString
		if err := rows.Scan(&id, &voiceID, &voiceName, &state, &retained, &textCharacters, &characterLimit, &providerState, &providerMessage, &params, &createdAt, &fetched, &confirmed); err != nil {
			return err
		}
		value := index[id]
		if value == nil {
			continue
		}
		audioState := state
		if audioState == "ready" && retained.Valid {
			if parsed, parseErr := time.Parse(time.RFC3339Nano, retained.String); parseErr == nil && !now.Before(parsed) {
				audioState = "expired"
			}
		}
		value["operation_type"] = "speech_async_synthesis"
		value["voice_id"] = voiceID
		value["voice_name"] = voiceName
		value["audio_state"] = audioState
		value["audio_path"] = "speech/async-syntheses/" + id + "/audio"
		value["speech_params"] = params
		value["text_characters"] = textCharacters
		value["character_limit"] = characterLimit
		value["provider_state"] = providerState
		value["provider_code"] = providerMessage
		// Same ledger rule as the sync path (enrichSpeechRows): the confirmed
		// character count is the sum of the charge entries, so a provider
		// receipt and an operator reconciliation both land in this column.
		value["confirmed_characters"] = confirmed
		if retained.Valid {
			value["retained_until"] = retained.String
		} else {
			value["retained_until"] = nil
		}
	}
	return rows.Err()
}

// speechAsyncOperationFingerprint namespaces the async idempotency claim so a
// sync and an async submission can never share one operation identity.
func speechAsyncOperationFingerprint(alias, voiceID, text string, params speechParams) []byte {
	canonical, _ := canonicalSpeechParams(params)
	return digest("speech.async:" + alias + ":" + voiceID + ":" + string(speechTextDigest(text)) + ":" + canonical)
}

// contextWithoutCancelAsync keeps the submission detached from the browser
// request so a disconnect cannot decide an outcome the provider may already
// have accepted.
func contextWithoutCancelAsync(parent context.Context) context.Context {
	return context.WithoutCancel(parent)
}
