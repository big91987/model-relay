package relay

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Voice-clone storage (issue #182, design §4.4/§6.3). Every statement against
// speech_clone_profiles, speech_clone_candidates and speech_clone_jobs lives
// here, together with the operation-level atomic sequences: admission, guarded
// state transitions, success/unknown/failure settlement, restart recovery,
// deletion, read-only check, cleanup and the projections. The lifecycle orders
// provider calls; this module owns transaction boundaries and money writes.

type speechCloneProfile struct {
	Alias      string
	Enabled    bool
	VoicePrice *int64
	Revision   int64
}

// speechCloneVoiceIDs reports which of the given voice ids were created by the
// clone capability. The shared request log composes voice_source through this
// capability-owned read instead of querying speech_clone_jobs itself.
func speechCloneVoiceIDs(transaction *sql.Tx, voiceIDs []string) (map[string]bool, error) {
	values := map[string]bool{}
	if len(voiceIDs) == 0 {
		return values, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(voiceIDs)), ",")
	arguments := make([]any, len(voiceIDs))
	for position, voiceID := range voiceIDs {
		arguments[position] = voiceID
	}
	rows, err := transaction.Query("SELECT voice_id FROM speech_clone_jobs WHERE voice_id IN ("+placeholders+")", arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var voiceID string
		if err := rows.Scan(&voiceID); err != nil {
			return nil, err
		}
		values[voiceID] = true
	}
	return values, rows.Err()
}

func speechCloneProfileFor(source videoQueryer, alias string) (speechCloneProfile, bool, error) {
	var profile speechCloneProfile
	var price sql.NullInt64
	err := source.QueryRow("SELECT alias,enabled,voice_price_micro_usd,revision FROM speech_clone_profiles WHERE alias=?", alias).Scan(&profile.Alias, &profile.Enabled, &price, &profile.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return profile, false, nil
	}
	if err != nil {
		return profile, false, err
	}
	if price.Valid {
		value := price.Int64
		profile.VoicePrice = &value
	}
	return profile, true, nil
}

// speechCloneCandidate returns the deterministic clone-capable upstream for an
// alias: the model is an enabled speech model, the profile is enabled, the
// operator marked this upstream as capable, the route candidate and upstream are
// enabled and the credential is present. Ordering matches the general speech
// candidate rule. No fallback exists. The availability facts are read here so
// the policy file stays SQL-free (architecture review: saas_responsibilities).
func speechCloneCandidate(transaction *sql.Tx, alias string) (int64, string, bool, error) {
	var upstreamID int64
	var remoteModel string
	err := transaction.QueryRow(`SELECT c.upstream_id,c.remote_model FROM speech_clone_candidates cc JOIN speech_clone_profiles p ON p.alias=cc.alias JOIN route_candidates c ON c.alias=cc.alias AND c.upstream_id=cc.upstream_id JOIN models m ON m.alias=c.alias JOIN upstream u ON u.id=c.upstream_id WHERE c.alias=? AND p.enabled=1 AND cc.enabled=1 AND m.enabled=1 AND m.kind='speech' AND c.enabled=1 AND u.enabled=1 AND length(u.token)>0 ORDER BY c.priority DESC,c.weight DESC,c.upstream_id ASC LIMIT 1`, alias).Scan(&upstreamID, &remoteModel)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	return upstreamID, remoteModel, true, nil
}

// speechCloneVoiceAvailable re-checks every precondition for using an existing
// private voice at synthesis time, against the voice's bound upstream and model.
// It returns the product error code, or "" when the voice may be used. The
// vocabulary decisions stay in the policy file; this function only reads the
// facts they need.
func speechCloneVoiceAvailable(transaction *sql.Tx, job speechCloneJob, alias, keyID string) (string, error) {
	if job.Alias != alias {
		return "voice_model_mismatch", nil
	}
	if !speechCloneUsable(job.State) {
		return "voice_unavailable", nil
	}
	var enabled int
	var kind string
	if err := transaction.QueryRow("SELECT enabled,kind FROM models WHERE alias=?", alias).Scan(&enabled, &kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "model_unavailable", nil
		}
		return "", err
	}
	if kind != endpointSpeech || enabled != 1 {
		return "model_unavailable", nil
	}
	var profileEnabled int
	if err := transaction.QueryRow("SELECT enabled FROM speech_clone_profiles WHERE alias=?", alias).Scan(&profileEnabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "speech_clone_disabled", nil
		}
		return "", err
	}
	if profileEnabled != 1 {
		return "speech_clone_disabled", nil
	}
	var candidate int
	if err := transaction.QueryRow("SELECT count(*) FROM speech_clone_candidates WHERE alias=? AND upstream_id=? AND enabled=1", alias, job.UpstreamID).Scan(&candidate); err != nil {
		return "", err
	}
	if candidate == 0 {
		return "voice_upstream_unavailable", nil
	}
	var route int
	if err := transaction.QueryRow("SELECT count(*) FROM route_candidates WHERE alias=? AND upstream_id=? AND enabled=1", alias, job.UpstreamID).Scan(&route); err != nil {
		return "", err
	}
	if route == 0 {
		return "voice_upstream_unavailable", nil
	}
	var upstreamEnabled int
	var tokenLength int
	if err := transaction.QueryRow("SELECT enabled,length(token) FROM upstream WHERE id=?", job.UpstreamID).Scan(&upstreamEnabled, &tokenLength); err != nil {
		return "voice_upstream_unavailable", nil
	}
	if upstreamEnabled != 1 || tokenLength == 0 {
		return "voice_upstream_unavailable", nil
	}
	var granted int
	if err := transaction.QueryRow("SELECT count(*) FROM "+modelGrantJoin+" WHERE k.key_id=? AND k.alias=?", keyID, alias).Scan(&granted); err != nil {
		return "", err
	}
	if granted == 0 {
		return "model_forbidden", nil
	}
	return "", nil
}

// speechCloneConfigInput is the model editor payload. VoicePrice nil means "not
// configured"; a pointer to 0 is an explicit free voice.
type speechCloneConfigInput struct {
	Enabled          *bool   `json:"enabled"`
	VoicePriceMicro  *int64  `json:"voice_price_micro_usd"`
	Candidates       []int64 `json:"candidates"`
	ExpectedRevision *int64  `json:"expected_revision"`
}

type speechCloneConfigView struct {
	Alias      string                     `json:"alias"`
	Kind       string                     `json:"kind"`
	Enabled    bool                       `json:"enabled"`
	VoicePrice *int64                     `json:"voice_price_micro_usd"`
	Revision   int64                      `json:"revision"`
	Candidates []speechCloneCandidateView `json:"candidates"`
}

type speechCloneCandidateView struct {
	UpstreamID   int64  `json:"upstream_id"`
	Name         string `json:"name"`
	RemoteModel  string `json:"remote_model"`
	RouteEnabled bool   `json:"route_enabled"`
	Enabled      bool   `json:"enabled"`
}

// speechCloneConfigRead returns the capability view and every route candidate of
// the model with its clone declaration. It is the only reader the catalog,
// editor and create admission share.
func speechCloneConfigRead(transaction *sql.Tx, alias string) (speechCloneConfigView, string) {
	view := speechCloneConfigView{Alias: alias, Candidates: []speechCloneCandidateView{}}
	if err := transaction.QueryRow("SELECT kind FROM models WHERE alias=?", alias).Scan(&view.Kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return view, "not_found"
		}
		return view, "storage_unavailable"
	}
	if view.Kind != endpointSpeech {
		return view, "model_not_speech"
	}
	profile, found, err := speechCloneProfileFor(transaction, alias)
	if err != nil {
		return view, "storage_unavailable"
	}
	if found {
		view.Enabled = profile.Enabled
		view.VoicePrice = profile.VoicePrice
		view.Revision = profile.Revision
	}
	rows, err := transaction.Query("SELECT c.upstream_id,coalesce(u.name,''),c.remote_model,c.enabled,coalesce(cc.enabled,0) FROM route_candidates c LEFT JOIN upstream u ON u.id=c.upstream_id LEFT JOIN speech_clone_candidates cc ON cc.alias=c.alias AND cc.upstream_id=c.upstream_id WHERE c.alias=? ORDER BY c.priority DESC,c.weight DESC,c.upstream_id ASC", alias)
	if err != nil {
		return view, "storage_unavailable"
	}
	defer rows.Close()
	for rows.Next() {
		var candidate speechCloneCandidateView
		if err := rows.Scan(&candidate.UpstreamID, &candidate.Name, &candidate.RemoteModel, &candidate.RouteEnabled, &candidate.Enabled); err != nil {
			return view, "storage_unavailable"
		}
		view.Candidates = append(view.Candidates, candidate)
	}
	if err := rows.Err(); err != nil {
		return view, "storage_unavailable"
	}
	return view, ""
}

// speechCloneCatalogOffer reports whether the model offers voice cloning in the
// catalog. The projection requires an enabled profile with at least one enabled
// candidate that is still a usable route; the configuration endpoint stays
// authoritative.
func speechCloneCatalogOffer(transaction *sql.Tx, alias string) (bool, error) {
	var count int
	err := transaction.QueryRow(`SELECT count(*) FROM speech_clone_profiles p JOIN speech_clone_candidates cc ON cc.alias=p.alias AND cc.enabled=1 JOIN route_candidates c ON c.alias=cc.alias AND c.upstream_id=cc.upstream_id AND c.enabled=1 JOIN upstream u ON u.id=c.upstream_id AND u.enabled=1 AND length(u.token)>0 JOIN models m ON m.alias=p.alias AND m.enabled=1 AND m.kind='speech' WHERE p.alias=? AND p.enabled=1`, alias).Scan(&count)
	return count > 0, err
}

// speechCloneConfigApply writes the capability switch and candidate set inside
// the console transaction. Only the platform role reaches here.
func speechCloneConfigApply(transaction *sql.Tx, principal Principal, alias string, input speechCloneConfigInput, now time.Time) (speechCloneConfigView, string, int) {
	view, code := speechCloneConfigRead(transaction, alias)
	if code != "" {
		return view, code, speechCloneStatusForCode(code)
	}
	if input.Enabled == nil || input.ExpectedRevision == nil {
		return view, "invalid_request", 400
	}
	if input.VoicePriceMicro != nil && (*input.VoicePriceMicro < 0 || *input.VoicePriceMicro > speechCloneVoicePriceMax) {
		return view, "invalid_rate", 400
	}
	if *input.ExpectedRevision != view.Revision {
		return view, "configuration_conflict", 409
	}
	route := map[int64]speechCloneCandidateView{}
	for _, candidate := range view.Candidates {
		route[candidate.UpstreamID] = candidate
	}
	seen := map[int64]bool{}
	for _, upstreamID := range input.Candidates {
		if seen[upstreamID] || route[upstreamID].UpstreamID == 0 {
			return view, "invalid_request", 400
		}
		seen[upstreamID] = true
	}
	if *input.Enabled && len(input.Candidates) == 0 {
		return view, "speech_clone_candidate_required", 409
	}
	revision := view.Revision + 1
	nowText := now.UTC().Format(time.RFC3339Nano)
	var price any
	if input.VoicePriceMicro != nil {
		price = *input.VoicePriceMicro
	}
	if _, err := transaction.Exec("INSERT INTO speech_clone_profiles(alias,enabled,voice_price_micro_usd,revision,updated_at,updated_by) VALUES(?,?,?,?,?,?) ON CONFLICT(alias) DO UPDATE SET enabled=excluded.enabled,voice_price_micro_usd=excluded.voice_price_micro_usd,revision=excluded.revision,updated_at=excluded.updated_at,updated_by=excluded.updated_by", alias, boolInt(*input.Enabled), price, revision, nowText, principal.ID); err != nil {
		return view, "storage_unavailable", 503
	}
	if _, err := transaction.Exec("DELETE FROM speech_clone_candidates WHERE alias=?", alias); err != nil {
		return view, "storage_unavailable", 503
	}
	for _, upstreamID := range input.Candidates {
		if _, err := transaction.Exec("INSERT INTO speech_clone_candidates(alias,upstream_id,enabled,updated_at,updated_by) VALUES(?,?,1,?,?)", alias, upstreamID, nowText, principal.ID); err != nil {
			return view, "storage_unavailable", 503
		}
	}
	if auditIdentity(transaction, principal.ID, "", "model.speech_clone", alias) != nil {
		return view, "storage_unavailable", 503
	}
	view.Enabled = *input.Enabled
	view.VoicePrice = input.VoicePriceMicro
	view.Revision = revision
	for index := range view.Candidates {
		view.Candidates[index].Enabled = seen[view.Candidates[index].UpstreamID]
	}
	return view, "", 200
}

// speechCloneJob is one creation attempt without the encrypted demo text or the
// demo BLOB.
type speechCloneJob struct {
	RequestID          string
	TenantID           string
	CreatedBy          string
	KeyID              string
	Alias              string
	UpstreamID         int64
	ProviderModel      string
	VoiceID            string
	DisplayName        string
	State              string
	ErrorCode          string
	ProviderMessage    string
	Operation          string
	ConsentVersion     string
	ConsentAt          string
	DemoTextCharacters int64
	DemoTextSHA256     string
	SampleFormat       string
	SampleDurationMS   int64
	SampleBytes        int64
	SampleSHA256       string
	ProviderFileID     string
	SampleFileState    string
	SampleFileAttempts int64
	SampleFileError    string
	SampleFileRetryAt  *string
	ProviderTraceID    string
	UsageCharacters    *int64
	VoicePrice         *int64
	DemoState          string
	DemoError          string
	DemoFormat         string
	DemoBytes          int64
	DemoSHA256         string
	DemoFetchedAt      *string
	DemoRetainedUntil  *string
	ReconcileState     string
	ReconciledAt       *string
	ReconcileError     string
	DeleteOperation    string
	DeleteErrorCode    string
	DeleteAttempts     int64
	DeletedAt          *string
	CreatedAt          string
	UploadedAt         *string
	CloneStartedAt     *string
	ClonedAt           *string
	StateChangedAt     string
	UpdatedAt          string
}

const speechCloneJobColumns = "request_id,tenant_id,created_by,key_id,alias,upstream_id,provider_model,voice_id,display_name,state,error_code,provider_message,operation,consent_version,consent_at,demo_text_characters,demo_text_sha256,sample_format,sample_duration_ms,sample_bytes,sample_sha256,provider_file_id,sample_file_state,sample_file_attempts,sample_file_error,sample_file_retry_at,provider_trace_id,usage_characters,voice_price_micro_usd,demo_state,demo_error,demo_format,demo_bytes,demo_sha256,demo_fetched_at,demo_retained_until,reconcile_state,reconciled_at,reconcile_error,delete_operation,delete_error_code,delete_attempts,deleted_at,created_at,uploaded_at,clone_started_at,cloned_at,state_changed_at,updated_at"

func scanSpeechCloneJob(scanner rowScanner, leading ...any) (speechCloneJob, error) {
	var job speechCloneJob
	var retryAt, demoFetched, demoRetained, reconciled, deleted, uploaded, cloneStarted, cloned sql.NullString
	var usage, price sql.NullInt64
	destinations := append([]any{}, leading...)
	destinations = append(destinations,
		&job.RequestID, &job.TenantID, &job.CreatedBy, &job.KeyID, &job.Alias, &job.UpstreamID,
		&job.ProviderModel, &job.VoiceID, &job.DisplayName, &job.State, &job.ErrorCode, &job.ProviderMessage,
		&job.Operation, &job.ConsentVersion, &job.ConsentAt, &job.DemoTextCharacters, &job.DemoTextSHA256,
		&job.SampleFormat, &job.SampleDurationMS, &job.SampleBytes, &job.SampleSHA256, &job.ProviderFileID,
		&job.SampleFileState, &job.SampleFileAttempts, &job.SampleFileError, &retryAt, &job.ProviderTraceID,
		&usage, &price, &job.DemoState, &job.DemoError, &job.DemoFormat, &job.DemoBytes, &job.DemoSHA256,
		&demoFetched, &demoRetained, &job.ReconcileState, &reconciled, &job.ReconcileError, &job.DeleteOperation,
		&job.DeleteErrorCode, &job.DeleteAttempts, &deleted, &job.CreatedAt, &uploaded, &cloneStarted, &cloned,
		&job.StateChangedAt, &job.UpdatedAt,
	)
	err := scanner.Scan(destinations...)
	if usage.Valid {
		job.UsageCharacters = &usage.Int64
	}
	if price.Valid {
		value := price.Int64
		job.VoicePrice = &value
	}
	job.SampleFileRetryAt = nullableString(retryAt)
	job.DemoFetchedAt = nullableString(demoFetched)
	job.DemoRetainedUntil = nullableString(demoRetained)
	job.ReconciledAt = nullableString(reconciled)
	job.DeletedAt = nullableString(deleted)
	job.UploadedAt = nullableString(uploaded)
	job.CloneStartedAt = nullableString(cloneStarted)
	job.ClonedAt = nullableString(cloned)
	return job, err
}

func speechCloneJobByID(source videoQueryer, requestID string) (speechCloneJob, error) {
	return scanSpeechCloneJob(source.QueryRow("SELECT "+speechCloneJobColumns+" FROM speech_clone_jobs WHERE request_id=?", requestID))
}

func speechCloneJobByVoice(source videoQueryer, voiceID string) (speechCloneJob, bool, error) {
	job, err := scanSpeechCloneJob(source.QueryRow("SELECT "+speechCloneJobColumns+" FROM speech_clone_jobs WHERE voice_id=?", voiceID))
	if errors.Is(err, sql.ErrNoRows) {
		return job, false, nil
	}
	if err != nil {
		return job, false, err
	}
	return job, true, nil
}

// speechVoiceAccess classifies a voice_id supplied to a synthesis entry.
type speechVoiceAccess uint8

const (
	// speechVoiceSystem is not a product-created private voice; the entry's
	// ordinary candidate and validation rules apply.
	speechVoiceSystem speechVoiceAccess = iota
	// speechVoiceOwned is the caller's own private voice.
	speechVoiceOwned
	// speechVoiceForeign is a private voice owned by another tenant or creator.
	speechVoiceForeign
)

// speechVoiceOwnership is the read-only seam between the speech synthesis
// entries and this capability: which voice ids exist and whether the caller
// owns them. Both admissions depend on this interface instead of reading clone
// tables or re-deriving the tenant/creator rule (architecture review:
// saas_responsibilities). The implementation lives here because the lookup and
// the ownership decision belong to this capability's storage contract.
type speechVoiceOwnership interface {
	VoiceAccess(source videoQueryer, tenantID, creatorID, voiceID string) (speechCloneJob, speechVoiceAccess, error)
}

// speechCloneVoiceOwnership builds the seam for the current installation and is
// the clone capability's single construction point. The implementation owns the
// schema gate, so callers never consult the clone schema level.
func speechCloneVoiceOwnership(level int) speechVoiceOwnership {
	return cloneVoiceOwnership{installed: level >= speechCloneSchemaLevel}
}

type cloneVoiceOwnership struct {
	installed bool
}

var _ speechVoiceOwnership = cloneVoiceOwnership{}

func (ownership cloneVoiceOwnership) VoiceAccess(source videoQueryer, tenantID, creatorID, voiceID string) (speechCloneJob, speechVoiceAccess, error) {
	var job speechCloneJob
	if !ownership.installed {
		return job, speechVoiceSystem, nil
	}
	job, found, err := speechCloneJobByVoice(source, voiceID)
	if err != nil {
		return job, speechVoiceSystem, err
	}
	if !found {
		return job, speechVoiceSystem, nil
	}
	if job.TenantID != tenantID || job.CreatedBy != creatorID {
		return job, speechVoiceForeign, nil
	}
	return job, speechVoiceOwned, nil
}

// speechClonePrivateVoiceSource is the clone capability's own resolver for a
// synthesis voice id: the job lookup and its ownership rule come from the clone
// seam, and the usability rule plus the creation-time provider binding come
// from speechCloneVoiceAvailable. No other capability reads these rows.
func speechClonePrivateVoiceSource(schema int) speechPrivateVoiceSource {
	return clonePrivateVoiceSource{schema: schema}
}

type clonePrivateVoiceSource struct {
	schema int
}

var _ speechPrivateVoiceSource = clonePrivateVoiceSource{}

func (source clonePrivateVoiceSource) Resolve(transaction *sql.Tx, tenantID, creatorID, voiceID, alias, keyID string, bind bool) (speechPrivateVoiceResolution, bool, error) {
	job, access, err := speechCloneVoiceOwnership(source.schema).VoiceAccess(transaction, tenantID, creatorID, voiceID)
	if err != nil {
		return speechPrivateVoiceResolution{}, false, err
	}
	if access == speechVoiceSystem {
		return speechPrivateVoiceResolution{}, false, nil
	}
	resolution := speechPrivateVoiceResolution{Access: access}
	if access == speechVoiceForeign || !bind {
		return resolution, true, nil
	}
	code, err := speechCloneVoiceAvailable(transaction, job, alias, keyID)
	if err != nil {
		return speechPrivateVoiceResolution{}, true, err
	}
	resolution.Code = code
	resolution.UpstreamID, resolution.ProviderModel = job.UpstreamID, job.ProviderModel
	return resolution, true, nil
}

// VoiceIDTaken answers the identifier-collision question from this capability's
// own row: a clone job already binds the provider voice id.
func (source clonePrivateVoiceSource) VoiceIDTaken(transaction *sql.Tx, requestID, voiceID string) (bool, error) {
	var count int
	if err := transaction.QueryRow("SELECT count(*) FROM speech_clone_jobs WHERE voice_id=?", voiceID).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// speechCloneReconciliationOwner is the clone capability's own rule for an
// operator-confirmed reconciliation: it discriminates its ledger row, names its
// charge reason and writes the confirmed usage to speech_clone_jobs. The shared
// reconciliation writer only calls this owner.
func speechCloneReconciliationOwner(schema int) speechReconciliationOwner {
	return cloneReconciliationOwner{installed: schema >= speechCloneSchemaLevel}
}

type cloneReconciliationOwner struct {
	installed bool
}

var _ speechReconciliationOwner = cloneReconciliationOwner{}

func (owner cloneReconciliationOwner) Owns(transaction *sql.Tx, requestID string) (bool, error) {
	if !owner.installed {
		return false, nil
	}
	return speechCloneJobExists(transaction, requestID)
}

func (cloneReconciliationOwner) ReasonCode() string {
	return speechCloneReconcileReason
}

func (cloneReconciliationOwner) RecordUsage(transaction *sql.Tx, requestID string, characters int64) error {
	_, err := transaction.Exec("UPDATE speech_clone_jobs SET usage_characters=? WHERE request_id=?", characters, requestID)
	return err
}

// speechCloneJobExists identifies the clone capability of a ledger row by the
// presence of its job row, mirroring the async discriminator.
func speechCloneJobExists(transaction *sql.Tx, requestID string) (bool, error) {
	var count int
	err := transaction.QueryRow("SELECT count(*) FROM speech_clone_jobs WHERE request_id=?", requestID).Scan(&count)
	return count > 0, err
}

// speechCloneAdmission is the committed creation attempt. Replay is non-nil when
// the key-scoped operation or an identical in-flight form already exists.
type speechCloneAdmission struct {
	Job     speechCloneJob
	Replay  map[string]any
	Created bool
}

// admitSpeechClone is the single atomic admission for one creation. It composes
// authorization, local input validation, the model capability and deterministic
// clone candidate, the character price, the request/job rows, the reservation
// (demo characters plus an optional configured per-voice price), the rate
// snapshot and the key-scoped idempotency claim. No provider is reached before
// it commits (design D-2).
func (server *Server) admitSpeechClone(principal Principal, tenantID, keyID, operation, requestID string, input speechCloneInput, now time.Time) (speechCloneAdmission, string, int) {
	admission := speechCloneAdmission{}
	display, ok := validSpeechCloneDisplayName(input.DisplayName)
	if !ok {
		return admission, "speech_clone_display_name_invalid", 400
	}
	demoText, code := speechCloneDemoText(input.DemoText)
	if code != "" {
		return admission, code, 400
	}
	if strings.TrimSpace(input.Consent) != speechCloneConsent {
		return admission, "speech_clone_consent_required", 400
	}
	if input.SamplePath == "" || input.SampleFormat == "" {
		return admission, "speech_clone_sample_required", 400
	}
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	role, err := scopedRole(transaction, principal, tenantID)
	if err != nil {
		return admission, "not_found", 404
	}
	if !speechCloneCreationRole(role) {
		return admission, "forbidden", 403
	}
	exists, usable := consoleKeyAccess(transaction, principal, tenantID, keyID, now)
	if !exists {
		return admission, "unauthorized", 401
	}
	if !usable {
		return admission, "unauthorized", 401
	}
	var enabled bool
	var kind string
	if err := transaction.QueryRow("SELECT enabled,kind FROM models WHERE alias=?", input.Alias).Scan(&enabled, &kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return admission, "model_unavailable", 404
		}
		return admission, "storage_unavailable", 503
	}
	if kind != endpointSpeech {
		return admission, "model_not_speech", 403
	}
	if !enabled {
		return admission, "model_unavailable", 404
	}
	var granted int
	if err := transaction.QueryRow("SELECT count(*) FROM "+modelGrantJoin+" WHERE k.key_id=? AND k.alias=?", keyID, input.Alias).Scan(&granted); err != nil {
		return admission, "storage_unavailable", 503
	}
	if granted == 0 {
		return admission, "model_forbidden", 403
	}
	profile, found, err := speechCloneProfileFor(transaction, input.Alias)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	if !found || !profile.Enabled {
		return admission, "speech_clone_disabled", 409
	}
	upstreamID, remoteModel, candidateOK, err := speechCloneCandidate(transaction, input.Alias)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	if !candidateOK {
		return admission, "speech_clone_candidate_required", 409
	}
	price, priced, err := speechPriceFor(transaction, input.Alias, upstreamID, now)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	if !priced {
		return admission, "speech_price_required", 409
	}
	fingerprint := speechCloneFingerprint(tenantID, principal.ID, input.Alias, display, demoText, input.SampleSHA256, input.SampleBytes)
	prior, err := generationOperation(transaction, keyID, operation, fingerprint)
	if err != nil {
		if err.Error() == "idempotency_conflict" {
			return admission, "idempotency_conflict", 409
		}
		return admission, "storage_unavailable", 503
	}
	if prior != "" {
		projection, replayed := speechCloneExistingProjection(transaction, prior, now)
		transaction.Rollback()
		if !replayed {
			return admission, "idempotency_conflict", 409
		}
		admission.Replay = projection
		return admission, "", 200
	}
	// Cross-tab convergence: an identical in-flight form from another operation
	// id returns the existing row and never starts a second upload/clone.
	if existing, found, err := speechCloneFindInFlight(transaction, tenantID, principal.ID, keyID, input.Alias, display, input.SampleSHA256, demoText); err != nil {
		return admission, "storage_unavailable", 503
	} else if found {
		projection, replayed := speechCloneExistingProjection(transaction, existing, now)
		transaction.Rollback()
		if !replayed {
			return admission, "storage_unavailable", 503
		}
		admission.Replay = projection
		return admission, "", 200
	}
	demoSHA := string(digestHex(demoText))
	encrypted, err := seal(server.Store.Key, demoText, "speech-clone-demo:"+requestID)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	record := Record{ID: requestID, Time: now.UTC().Format(time.RFC3339Nano), KeyID: keyID, Alias: input.Alias, Model: remoteModel}
	if err := startCharacterRequest(transaction, server.Store, record, false); err != nil {
		return admission, "storage_unavailable", 503
	}
	job := speechCloneJob{
		RequestID: requestID, TenantID: tenantID, CreatedBy: principal.ID, KeyID: keyID, Alias: input.Alias,
		UpstreamID: upstreamID, ProviderModel: remoteModel, DisplayName: display,
		Operation: operation, ConsentVersion: speechCloneConsent, ConsentAt: record.Time,
		DemoTextCharacters: speechCharacterCount(demoText), DemoTextSHA256: demoSHA,
		SampleFormat: input.SampleFormat, SampleDurationMS: input.SampleMS, SampleBytes: input.SampleBytes,
		SampleSHA256: input.SampleSHA256, VoicePrice: profile.VoicePrice, CreatedAt: record.Time,
	}
	if err := insertSpeechCloneJob(transaction, job, encrypted); err != nil {
		// A concurrent identical form (different operation id) can win the
		// partial unique index; converge on that row instead of failing.
		transaction.Rollback()
		return server.readBackSpeechClone(admission, tenantID, principal.ID, keyID, input.Alias, display, input.SampleSHA256, demoText, now)
	}
	characters := job.DemoTextCharacters
	charFee, err := reservationFee(characters, 0, price.TenantRate, 0)
	if err != nil {
		return admission, "amount_overflow", 503
	}
	totalFee := charFee
	if job.VoicePrice != nil {
		totalFee += *job.VoicePrice
	}
	if code, status := admitReservation(transaction, admissionRequest{RequestID: requestID, TenantID: tenantID, KeyID: keyID, Tokens: nil, Fee: totalFee, Accepted: now}); code != "" {
		return admission, code, status
	}
	if err := insertSpeechPrice(transaction, requestID, price); err != nil {
		return admission, "storage_unavailable", 503
	}
	if err := claimGenerationOperation(transaction, keyID, operation, fingerprint, requestID); err != nil {
		transaction.Rollback()
		return server.readBackSpeechClone(admission, tenantID, principal.ID, keyID, input.Alias, display, input.SampleSHA256, demoText, now)
	}
	if transaction.Commit() != nil {
		return admission, "storage_unavailable", 503
	}
	stored, err := speechCloneJobByID(server.Store.DB, requestID)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	admission.Job = stored
	admission.Created = true
	return admission, "", 202
}

// readBackSpeechClone resolves a lost unique/claim race by replaying the
// concurrent winner inside its own short read.
func (server *Server) readBackSpeechClone(admission speechCloneAdmission, tenantID, creatorID, keyID, alias, display, sampleSHA, demoText string, now time.Time) (speechCloneAdmission, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	existing, found, err := speechCloneFindInFlight(transaction, tenantID, creatorID, keyID, alias, display, sampleSHA, demoText)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	if !found {
		return admission, "storage_unavailable", 503
	}
	projection, replayed := speechCloneExistingProjection(transaction, existing, now)
	if !replayed {
		return admission, "storage_unavailable", 503
	}
	admission.Replay = projection
	return admission, "", 200
}

// speechCloneInFlight finds an identical in-flight creation row. It is the
// second idempotency layer that lets two tabs with different operation ids
// converge on one upload/clone.
func speechCloneFindInFlight(transaction *sql.Tx, tenantID, creatorID, keyID, alias, display, sampleSHA, demoText string) (string, bool, error) {
	var requestID string
	demoSHA := string(digestHex(demoText))
	err := transaction.QueryRow("SELECT request_id FROM speech_clone_jobs WHERE tenant_id=? AND created_by=? AND key_id=? AND alias=? AND display_name=? AND sample_sha256=? AND demo_text_sha256=? AND state IN('accepted','uploading','uploaded','cloning','fetching_demo') LIMIT 1", tenantID, creatorID, keyID, alias, display, sampleSHA, demoSHA).Scan(&requestID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return requestID, true, nil
}

func insertSpeechCloneJob(transaction *sql.Tx, job speechCloneJob, encrypted []byte) error {
	voicePrice := any(nil)
	if job.VoicePrice != nil {
		voicePrice = *job.VoicePrice
	}
	_, err := transaction.Exec("INSERT INTO speech_clone_jobs(request_id,tenant_id,created_by,key_id,alias,upstream_id,provider_model,voice_id,display_name,state,operation,consent_version,consent_at,demo_text_characters,demo_text_sha256,demo_text_encrypted,sample_format,sample_duration_ms,sample_bytes,sample_sha256,voice_price_micro_usd,created_at,state_changed_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,'accepted',?,?,?,?,?,?,?,?,?,?,?,?,?,?)", job.RequestID, job.TenantID, job.CreatedBy, job.KeyID, job.Alias, job.UpstreamID, job.ProviderModel, newSpeechCloneVoiceID(), job.DisplayName, job.Operation, job.ConsentVersion, job.ConsentAt, job.DemoTextCharacters, job.DemoTextSHA256, encrypted, job.SampleFormat, job.SampleDurationMS, job.SampleBytes, job.SampleSHA256, voicePrice, job.CreatedAt, job.CreatedAt, job.CreatedAt)
	return err
}

// digestHex is the lowercase hex form used for the non-secret demo text digest.
func digestHex(value string) []byte {
	return []byte(encodeHex(digest(value)))
}

func encodeHex(value []byte) string {
	const alphabet = "0123456789abcdef"
	buffer := make([]byte, len(value)*2)
	for index, character := range value {
		buffer[index*2] = alphabet[character>>4]
		buffer[index*2+1] = alphabet[character&0x0f]
	}
	return string(buffer)
}

// speechCloneListRow is one paginated job plus its rowid cursor.
type speechCloneListRow struct {
	rowid int64
	job   speechCloneJob
}

func listSpeechCloneJobs(source videoQueryer, tenantID, creatorID string, cursor, limit int64) ([]speechCloneListRow, error) {
	rows, err := source.Query("SELECT rowid,"+speechCloneJobColumns+" FROM speech_clone_jobs WHERE tenant_id=? AND created_by=? AND rowid<? ORDER BY rowid DESC LIMIT ?", tenantID, creatorID, cursor, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []speechCloneListRow{}
	for rows.Next() {
		var rowID int64
		job, scanErr := scanSpeechCloneJob(rows, &rowID)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, speechCloneListRow{rowid: rowID, job: job})
	}
	return values, rows.Err()
}

// speechCloneVoices lists the creator's usable private voices for the selected
// model. Key and alias are the caller's current scope; the voice stays bound to
// its creation tenant and creator.
func speechCloneVoices(source videoQueryer, tenantID, creatorID, alias string) ([]speechCloneJob, error) {
	rows, err := source.Query("SELECT "+speechCloneJobColumns+" FROM speech_clone_jobs WHERE tenant_id=? AND created_by=? AND alias=? AND state IN('ready','delete_failed') ORDER BY created_at DESC", tenantID, creatorID, alias)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []speechCloneJob{}
	for rows.Next() {
		job, scanErr := scanSpeechCloneJob(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, job)
	}
	return values, rows.Err()
}

// guardSpeechCloneState moves one job from a known state to the next and reports
// whether this caller won. A lost guard means another path already advanced it.
func guardSpeechCloneState(db *sql.DB, requestID, from, to, errorCode string, now time.Time) (bool, error) {
	result, err := db.Exec("UPDATE speech_clone_jobs SET state=?,error_code=?,state_changed_at=?,updated_at=? WHERE request_id=? AND state=?", to, errorCode, now.UTC().Format(time.RFC3339Nano), now.UTC().Format(time.RFC3339Nano), requestID, from)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

// markSpeechCloneUploaded records the provider file id and advances the won
// upload guard from 'uploading' to 'uploaded'. false means the row moved on and
// this caller must not continue to the clone call.
func markSpeechCloneUploaded(db *sql.DB, requestID, fileID string, now time.Time) (bool, error) {
	nowText := now.UTC().Format(time.RFC3339Nano)
	result, err := db.Exec("UPDATE speech_clone_jobs SET state='uploaded',provider_file_id=?,uploaded_at=?,state_changed_at=?,updated_at=? WHERE request_id=? AND state='uploading'", fileID, nowText, nowText, nowText, requestID)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

// markSpeechCloneCloningStarted stamps the clone dispatch time on the won
// 'cloning' guard.
func markSpeechCloneCloningStarted(db *sql.DB, requestID string, now time.Time) error {
	nowText := now.UTC().Format(time.RFC3339Nano)
	_, err := db.Exec("UPDATE speech_clone_jobs SET clone_started_at=?,state_changed_at=?,updated_at=? WHERE request_id=? AND state='cloning'", nowText, nowText, nowText, requestID)
	return err
}

// markSpeechCloneCloned records the provider receipt and moves to the preview
// phase. usageValue renders the absent receipt as SQL NULL. false means another
// path already advanced the cloning guard, so no preview or settlement work may
// follow.
func markSpeechCloneCloned(db *sql.DB, requestID string, usage *int64, traceID string, now time.Time) (bool, error) {
	nowText := now.UTC().Format(time.RFC3339Nano)
	result, err := db.Exec("UPDATE speech_clone_jobs SET state='fetching_demo',cloned_at=?,usage_characters=?,provider_trace_id=?,demo_state='fetching',sample_file_state='pending',sample_file_retry_at=?,state_changed_at=?,updated_at=? WHERE request_id=? AND state='cloning'", nowText, usageValue(usage), sanitizeProviderMessage(traceID), nowText, nowText, nowText, requestID)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

// usageValue renders an optional character count for SQL.
func usageValue(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

// clearSpeechCloneDemoText consumes the single-use preview text for every
// provider verdict. A failed clear is not fatal: recovery clears it again.
func clearSpeechCloneDemoText(db *sql.DB, requestID string) {
	_, _ = db.Exec("UPDATE speech_clone_jobs SET demo_text_encrypted=NULL WHERE request_id=? AND demo_text_encrypted IS NOT NULL", requestID)
}

// speechCloneDemoText unseals the single-use preview text inside its own short
// read; the plaintext never leaves this call.
func (server *Server) speechCloneDemoText(requestID string) (string, error) {
	var encrypted []byte
	if err := server.Store.DB.QueryRow("SELECT demo_text_encrypted FROM speech_clone_jobs WHERE request_id=?", requestID).Scan(&encrypted); err != nil {
		return "", err
	}
	if len(encrypted) == 0 {
		return "", errors.New("preview text missing")
	}
	return unseal(server.Store.Key, encrypted, "speech-clone-demo:"+requestID)
}

// settleSpeechCloneCreated writes the one terminal success for a created voice:
// the request succeeds, the preview is stored (or marked unavailable), the
// accounting owner's charge plan becomes separate entries and the admission is
// released. The request stays pending when the provider reported no character
// count.
func (server *Server) settleSpeechCloneCreated(requestID string, usage *int64, demo []byte, demoState, demoError string, now time.Time) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		server.storageFailure()
		return
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	job, err := speechCloneJobByID(transaction, requestID)
	if err != nil {
		server.storageFailure()
		return
	}
	var characters any
	if usage != nil {
		characters = *usage
	}
	duration := int64(0)
	if created, parseErr := time.Parse(time.RFC3339Nano, job.CreatedAt); parseErr == nil {
		duration = now.Sub(created).Milliseconds()
	}
	settled, err := transaction.Exec("UPDATE requests SET state='success',error_code='',duration_ms=?,usage_unit='characters',usage_characters=?,successful_upstream_id=?,committed_at=?,attempts_complete=1 WHERE id=? AND state IN('started','process_interrupted')", duration, characters, job.UpstreamID, nowText, requestID)
	if err != nil {
		server.storageFailure()
		return
	}
	if rows, rowsErr := settled.RowsAffected(); rowsErr != nil || rows == 0 {
		// Another terminal path (or restart recovery) already settled it.
		return
	}
	demoBytes, demoHash := 0, ""
	var blob any
	retained := any(nil)
	if demoState == "ready" {
		sum := sha256.Sum256(demo)
		demoBytes = len(demo)
		demoHash = encodeHex(sum[:])
		blob = demo
		retained = now.Add(server.Config.SpeechRetention).UTC().Format(time.RFC3339Nano)
	}
	if _, err := transaction.Exec("UPDATE speech_clone_jobs SET state='ready',error_code='',demo_state=?,demo_error=?,demo_format='mp3',demo_bytes=?,demo_sha256=?,demo_audio=?,demo_fetched_at=?,demo_retained_until=?,state_changed_at=?,updated_at=? WHERE request_id=? AND state='fetching_demo'", demoState, demoError, demoBytes, demoHash, blob, nowText, retained, nowText, nowText, requestID); err != nil {
		server.storageFailure()
		return
	}
	var costRate, feeRate int64
	if usage != nil {
		var rateErr error
		costRate, feeRate, rateErr = speechAdmissionRates(transaction, requestID)
		if rateErr != nil {
			server.storageFailure()
			return
		}
	}
	plan, amountErr := speechCloneChargesFor(usage, job.VoicePrice, costRate, feeRate)
	if amountErr != nil {
		server.storageFailure()
		return
	}
	if len(plan.Charges) > 0 {
		var period string
		if transaction.QueryRow("SELECT period FROM admissions WHERE request_id=?", requestID).Scan(&period) != nil {
			server.storageFailure()
			return
		}
		for _, charge := range plan.Charges {
			if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters) VALUES(?,?,?,1,?,0,0,?,?,?,?,?)", randomSecret(16), requestID, charge.Ordinal, period, charge.Cost, charge.Fee, charge.Reason, charge.Evidence, charge.Characters); err != nil {
				server.storageFailure()
				return
			}
		}
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=?,fee_reserved=0,revision=revision+1 WHERE request_id=?", plan.Pending, requestID); err != nil {
		server.storageFailure()
		return
	}
	if transaction.Commit() != nil {
		server.storageFailure()
	}
}

// settleSpeechCloneUnknown records an unclassifiable provider outcome: the
// request and voice become unknown, the fee stays pending and nothing is
// retried automatically.
func (server *Server) settleSpeechCloneUnknown(requestID, code, message, fileState string, now time.Time) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		server.storageFailure()
		return
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("UPDATE speech_clone_jobs SET state='creation_unknown',error_code=?,provider_message=?,sample_file_state=?,demo_text_encrypted=NULL,state_changed_at=?,updated_at=? WHERE request_id=? AND state IN('uploading','cloning')", code, sanitizeProviderMessage(message), fileState, nowText, nowText, requestID); err != nil {
		server.storageFailure()
		return
	}
	if _, err := transaction.Exec("UPDATE requests SET state='submit_unknown',error_code=?,attempts_complete=1 WHERE id=? AND state IN('started','process_interrupted')", code, requestID); err != nil {
		server.storageFailure()
		return
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=1,fee_reserved=0,revision=revision+1 WHERE request_id=?", requestID); err != nil {
		server.storageFailure()
		return
	}
	if transaction.Commit() != nil {
		server.storageFailure()
	}
}

// settleSpeechCloneRejected records a definite rejection: no provider object was
// created, no fee is charged and any uploaded sample is scheduled for cleanup.
func (server *Server) settleSpeechCloneRejected(requestID, code, message string, now time.Time) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		server.storageFailure()
		return
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("UPDATE speech_clone_jobs SET state='failed',error_code=?,provider_message=?,demo_text_encrypted=NULL,sample_file_state=CASE WHEN provider_file_id!='' AND sample_file_state NOT IN('deleted','unknown') THEN 'pending' ELSE sample_file_state END,sample_file_retry_at=CASE WHEN provider_file_id!='' THEN ? ELSE sample_file_retry_at END,state_changed_at=?,updated_at=? WHERE request_id=? AND state IN('uploading','uploaded','cloning','fetching_demo')", code, sanitizeProviderMessage(message), nowText, nowText, nowText, requestID); err != nil {
		server.storageFailure()
		return
	}
	if _, err := transaction.Exec("UPDATE requests SET state='upstream_failed',error_code=?,attempts_complete=1 WHERE id=? AND state IN('started','process_interrupted')", code, requestID); err != nil {
		server.storageFailure()
		return
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=0,fee_reserved=0,revision=revision+1 WHERE request_id=?", requestID); err != nil {
		server.storageFailure()
		return
	}
	if transaction.Commit() != nil {
		server.storageFailure()
	}
}

// settleSpeechCloneInterrupted fails a creation returned to service without its
// local sample (accepted rows cannot resume safely).
func (server *Server) settleSpeechCloneInterrupted(requestID, code string, now time.Time) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		server.storageFailure()
		return
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("UPDATE speech_clone_jobs SET state='failed',error_code=?,demo_text_encrypted=NULL,state_changed_at=?,updated_at=? WHERE request_id=? AND state='accepted'", code, nowText, nowText, requestID); err != nil {
		server.storageFailure()
		return
	}
	if _, err := transaction.Exec("UPDATE requests SET state='canceled',error_code=?,attempts_complete=1 WHERE id=? AND state IN('started','process_interrupted')", code, requestID); err != nil {
		server.storageFailure()
		return
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=0,fee_reserved=0,revision=revision+1 WHERE request_id=?", requestID); err != nil {
		server.storageFailure()
		return
	}
	if transaction.Commit() != nil {
		server.storageFailure()
	}
}

// recordSpeechCloneFileCleanup stores one sample-file cleanup observation: a
// success becomes 'deleted', a failure keeps a visible error and the retry time
// supplied by the lifecycle. The update is guarded by the observed cleanup state
// and attempt counter, so a second observation built from a stale job can never
// advance the same row twice (architecture review: state_ownership). false
// means this observation lost its guard.
func (server *Server) recordSpeechCloneFileCleanup(job speechCloneJob, success bool, errorCode string, next time.Time) bool {
	nowText := server.Store.now().UTC().Format(time.RFC3339Nano)
	const guard = " WHERE request_id=? AND sample_file_state IN('pending','delete_failed') AND sample_file_attempts=?"
	var (
		result sql.Result
		err    error
	)
	if success {
		result, err = server.Store.DB.Exec("UPDATE speech_clone_jobs SET sample_file_state='deleted',sample_file_error='',sample_file_attempts=sample_file_attempts+1,sample_file_retry_at=NULL,updated_at=?"+guard, nowText, job.RequestID, job.SampleFileAttempts)
	} else {
		result, err = server.Store.DB.Exec("UPDATE speech_clone_jobs SET sample_file_state='delete_failed',sample_file_error=?,sample_file_attempts=sample_file_attempts+1,sample_file_retry_at=?,updated_at=?"+guard, errorCode, next.UTC().Format(time.RFC3339Nano), nowText, job.RequestID, job.SampleFileAttempts)
	}
	if err != nil {
		server.storageFailure()
		return false
	}
	rows, err := result.RowsAffected()
	if err != nil {
		server.storageFailure()
		return false
	}
	return rows == 1
}

// beginSpeechCloneDeletion claims the one delete attempt for this operation id.
// false means another path already advanced the row, and the caller replays the
// current projection instead of calling the provider.
func beginSpeechCloneDeletion(transaction *sql.Tx, requestID, operation string, now time.Time) (bool, error) {
	nowText := now.UTC().Format(time.RFC3339Nano)
	updated, err := transaction.Exec("UPDATE speech_clone_jobs SET state='deleting',delete_operation=?,delete_attempts=delete_attempts+1,delete_error_code='',state_changed_at=?,updated_at=? WHERE request_id=? AND state IN('ready','delete_failed','delete_unknown')", operation, nowText, nowText, requestID)
	if err != nil {
		return false, err
	}
	rows, err := updated.RowsAffected()
	if err != nil {
		return false, err
	}
	return rows == 1, nil
}

// settleSpeechCloneDeletion stores the delete verdict; a definite success also
// records the timestamp that makes the identifier permanently unusable.
func (server *Server) settleSpeechCloneDeletion(requestID, state, errorCode string, now time.Time) {
	nowText := now.UTC().Format(time.RFC3339Nano)
	var deleted any
	if state == "deleted" {
		deleted = nowText
	}
	_, err := server.Store.DB.Exec("UPDATE speech_clone_jobs SET state=?,delete_error_code=?,deleted_at=?,state_changed_at=?,updated_at=? WHERE request_id=? AND state='deleting'", state, errorCode, deleted, nowText, nowText, requestID)
	if err != nil {
		server.storageFailure()
	}
}

// recordSpeechCloneCheck stores one read-only reconciliation observation. It
// only writes the reconcile_* diagnostic columns; the state transition itself is
// owned by settleSpeechCloneCheckListed's guarded update, so this observation
// deliberately follows that transition.
func (server *Server) recordSpeechCloneCheck(requestID, state, errorCode string) {
	now := server.Store.now().UTC().Format(time.RFC3339Nano)
	_, err := server.Store.DB.Exec("UPDATE speech_clone_jobs SET reconcile_state=?,reconciled_at=?,reconcile_error=?,updated_at=? WHERE request_id=?", state, now, errorCode, now, requestID)
	if err != nil {
		server.storageFailure()
	}
}

// settleSpeechCloneCheckListed confirms the voice exists and makes it usable.
// The preview remains unavailable and the character fee stays pending because
// the provider receipt was never observed.
func (server *Server) settleSpeechCloneCheckListed(requestID string, now time.Time) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		server.storageFailure()
		return
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("UPDATE speech_clone_jobs SET state='ready',error_code='',demo_state='unavailable',demo_error='speech_clone_demo_unavailable',state_changed_at=?,updated_at=? WHERE request_id=? AND state='creation_unknown'", nowText, nowText, requestID); err != nil {
		server.storageFailure()
		return
	}
	if _, err := transaction.Exec("UPDATE requests SET state='success',error_code='',usage_unit='characters',usage_characters=NULL,attempts_complete=1 WHERE id=? AND state='submit_unknown'", requestID); err != nil {
		server.storageFailure()
		return
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=1,fee_reserved=0,revision=revision+1 WHERE request_id=?", requestID); err != nil {
		server.storageFailure()
		return
	}
	if transaction.Commit() != nil {
		server.storageFailure()
	}
}

// settleSpeechCloneAbandoned releases the admission of an accepted creation that
// no worker will claim.
func (server *Server) settleSpeechCloneAbandoned(requestID string) {
	if _, err := server.Store.DB.Exec("UPDATE requests SET state='canceled',error_code='speech_clone_abandoned',attempts_complete=1 WHERE id=? AND state IN('started','process_interrupted')", requestID); err != nil {
		server.storageFailure()
	}
	if _, err := server.Store.DB.Exec("UPDATE admissions SET running=0,pending=0,fee_reserved=0,revision=revision+1 WHERE request_id=?", requestID); err != nil {
		server.storageFailure()
	}
}

// speechCloneDue returns the accepted/uploaded ids the worker may advance.
func speechCloneDue(db *sql.DB, batch int) ([]string, error) {
	rows, err := db.Query("SELECT request_id FROM speech_clone_jobs WHERE state IN('accepted','uploaded') ORDER BY created_at LIMIT ?", batch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// speechCloneCleanupCandidate is one stored sample-file cleanup state. The
// lifecycle decides whether RetryAt is due; the store only selects the rows.
type speechCloneCleanupCandidate struct {
	RequestID string
	RetryAt   *string
}

// speechCloneCleanupCandidates returns the pending cleanup rows in retry order.
// A NULL retry time sorts first, so taking a bounded prefix never hides a row
// that is already due.
func speechCloneCleanupCandidates(db *sql.DB, batch int) ([]speechCloneCleanupCandidate, error) {
	rows, err := db.Query("SELECT request_id,sample_file_retry_at FROM speech_clone_jobs WHERE sample_file_state IN('pending','delete_failed') ORDER BY sample_file_retry_at LIMIT ?", batch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []speechCloneCleanupCandidate{}
	for rows.Next() {
		var value speechCloneCleanupCandidate
		var retryAt sql.NullString
		if err := rows.Scan(&value.RequestID, &retryAt); err != nil {
			return nil, err
		}
		value.RetryAt = nullableString(retryAt)
		values = append(values, value)
	}
	return values, rows.Err()
}

// speechCloneDemoBytes reads the stored preview; callers decide expiry first.
func speechCloneDemoBytes(source videoQueryer, requestID string) ([]byte, string, error) {
	var data []byte
	var state string
	err := source.QueryRow("SELECT demo_audio,demo_state FROM speech_clone_jobs WHERE request_id=?", requestID).Scan(&data, &state)
	return data, state, err
}

// expireSpeechCloneDemas clears expired previews while preserving ledger facts.
func expireSpeechCloneDemos(db *sql.DB, now time.Time) (int64, error) {
	result, err := db.Exec("UPDATE speech_clone_jobs SET demo_audio=NULL,demo_state='expired' WHERE demo_state='ready' AND demo_retained_until IS NOT NULL AND julianday(demo_retained_until)<=julianday(?)", now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func expireSpeechCloneDemoAt(db *sql.DB, requestID string) {
	_, _ = db.Exec("UPDATE speech_clone_jobs SET demo_audio=NULL,demo_state='expired' WHERE request_id=? AND demo_state='ready'", requestID)
}

func speechCloneDemoExpired(job speechCloneJob, now time.Time) bool {
	if job.DemoState != "ready" || job.DemoRetainedUntil == nil {
		return job.DemoState == "expired"
	}
	retained, err := time.Parse(time.RFC3339Nano, *job.DemoRetainedUntil)
	return err == nil && !now.Before(retained)
}

// speechCloneFeeSource derives the fee source and amounts for one creation. A
// provider character receipt and the optional configured voice price are
// distinct entries; a pending admission without a receipt is "unknown", never a
// confirmed zero.
func speechCloneFeeSource(transaction *sql.Tx, requestID string) (source string, cost, fee, characters, entries int64, err error) {
	var receipt, configured, reconciled, pending int64
	err = transaction.QueryRow("SELECT coalesce(sum(cost),0),coalesce(sum(fee),0),coalesce(sum(characters),0),count(*),coalesce(sum(CASE WHEN reason=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN reason=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN reason=? THEN 1 ELSE 0 END),0) FROM charge_entries WHERE request_id=?", speechCloneDemoReason, speechCloneVoiceFeeReason, speechCloneReconcileReason, requestID).Scan(&cost, &fee, &characters, &entries, &receipt, &configured, &reconciled)
	if err != nil {
		return "", 0, 0, 0, 0, err
	}
	if err := transaction.QueryRow("SELECT coalesce(pending,0) FROM admissions WHERE request_id=?", requestID).Scan(&pending); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", 0, 0, 0, 0, err
	}
	switch {
	case receipt > 0 && configured > 0:
		source = "provider_receipt+configured_voice_price"
	case receipt > 0:
		source = "provider_receipt"
	case reconciled > 0:
		source = "reconciliation"
	case configured > 0:
		source = "configured_voice_price"
	case pending > 0:
		source = "unknown"
	default:
		source = "not_charged"
	}
	return source, cost, fee, characters, entries, nil
}

// speechCloneProjection renders one creation. detail adds the internal
// diagnostics; neither variant selects the BLOB, the encrypted text or the
// sample hash.
func speechCloneProjection(transaction *sql.Tx, job speechCloneJob, now time.Time, detail bool) (map[string]any, bool) {
	var requestState string
	var running, pending, feeReserved sql.NullInt64
	var admissionID sql.NullString
	if err := transaction.QueryRow("SELECT r.state,a.request_id,a.running,a.pending,a.fee_reserved FROM requests r LEFT JOIN admissions a ON a.request_id=r.id WHERE r.id=?", job.RequestID).Scan(&requestState, &admissionID, &running, &pending, &feeReserved); err != nil {
		return nil, false
	}
	status := feeStatus(requestState, admissionID.Valid, running.Int64, pending.Int64, 0, feeReserved.Int64)
	source, cost, fee, characters, entries, err := speechCloneFeeSource(transaction, job.RequestID)
	if err != nil {
		return nil, false
	}
	demoState := job.DemoState
	if demoState == "ready" && speechCloneDemoExpired(job, now) {
		demoState = "expired"
	}
	value := map[string]any{
		"request_id":            job.RequestID,
		"state":                 job.State,
		"alias":                 job.Alias,
		"display_name":          job.DisplayName,
		"voice_id":              job.VoiceID,
		"voice_source":          "cloned",
		"upstream_id":           job.UpstreamID,
		"provider_model":        job.ProviderModel,
		"sample_format":         job.SampleFormat,
		"sample_duration_ms":    job.SampleDurationMS,
		"sample_bytes":          job.SampleBytes,
		"demo_text_characters":  job.DemoTextCharacters,
		"demo_state":            demoState,
		"demo_bytes":            job.DemoBytes,
		"demo_retained_until":   job.DemoRetainedUntil,
		"usage_characters":      speechUsageConfirmed(job.UsageCharacters),
		"confirmed_characters":  characters,
		"fee_status":            status,
		"fee_source":            source,
		"sample_file_state":     job.SampleFileState,
		"sample_file_error":     job.SampleFileError,
		"delete_error_code":     job.DeleteErrorCode,
		"error_code":            job.ErrorCode,
		"provider_message":      job.ProviderMessage,
		"reconcile_state":       job.ReconcileState,
		"created_at":            job.CreatedAt,
		"uploaded_at":           job.UploadedAt,
		"clone_started_at":      job.CloneStartedAt,
		"cloned_at":             job.ClonedAt,
		"demo_fetched_at":       job.DemoFetchedAt,
		"deleted_at":            job.DeletedAt,
		"state_changed_at":      job.StateChangedAt,
		"voice_price_micro_usd": job.VoicePrice,
	}
	if entries == 0 {
		value["cost_micro_usd"] = nil
		value["fee_micro_usd"] = nil
	} else {
		value["cost_micro_usd"] = formatMicro(cost)
		value["fee_micro_usd"] = formatMicro(fee)
	}
	if demoState == "ready" {
		value["demo_audio_path"] = "speech/clones/" + job.RequestID + "/demo"
	}
	if detail {
		value["operation"] = job.Operation
		value["provider_trace_id"] = job.ProviderTraceID
		value["demo_error"] = job.DemoError
		value["delete_operation"] = job.DeleteOperation
		value["consent_version"] = job.ConsentVersion
		value["reconciled_at"] = job.ReconciledAt
		value["reconcile_error"] = job.ReconcileError
	}
	return value, true
}

func speechCloneExistingProjection(transaction *sql.Tx, requestID string, now time.Time) (map[string]any, bool) {
	job, err := speechCloneJobByID(transaction, requestID)
	if err != nil {
		return nil, false
	}
	return speechCloneProjection(transaction, job, now, true)
}

// speechCloneReadProjection renders one job in its own short read.
func (server *Server) speechCloneReadProjection(requestID string) (map[string]any, error) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer transaction.Rollback()
	projection, ok := speechCloneExistingProjection(transaction, requestID, server.Store.now())
	if !ok {
		return nil, errors.New("storage_unavailable")
	}
	return projection, nil
}

// speechCloneVisibleJob loads one job only when it belongs to the caller's
// tenant and was created by that same user. Every other case, including a
// tenant administrator and the platform administrator, is the same not_found.
func (server *Server) speechCloneVisibleJob(principal Principal, tenantID, requestID string) (speechCloneJob, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return speechCloneJob{}, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	if _, err := scopedRole(transaction, principal, tenantID); err != nil {
		return speechCloneJob{}, "not_found", 404
	}
	job, err := speechCloneJobByID(transaction, requestID)
	if err != nil {
		return speechCloneJob{}, "not_found", 404
	}
	if job.TenantID != tenantID || job.CreatedBy != principal.ID {
		return speechCloneJob{}, "not_found", 404
	}
	return job, "", 200
}

// loadSpeechCloneDemo applies the request-ledger visibility rule (the preview is
// the creation request's result audio), then the retention boundary, then reads
// the product's own bytes. Denials are not_found across tenants.
func (server *Server) loadSpeechCloneDemo(principal Principal, requestID string) (speechCloneJob, []byte, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return speechCloneJob{}, nil, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	if _, code, status := speechVisibleTenant(transaction, principal, requestID); code != "" {
		return speechCloneJob{}, nil, code, status
	}
	job, err := speechCloneJobByID(transaction, requestID)
	if err != nil {
		return speechCloneJob{}, nil, "not_found", 404
	}
	now := server.Store.now()
	if speechCloneDemoExpired(job, now) {
		transaction.Rollback()
		expireSpeechCloneDemoAt(server.Store.DB, requestID)
		return job, nil, "speech_audio_expired", 410
	}
	if job.DemoState != "ready" {
		return job, nil, "speech_audio_unavailable", 409
	}
	data, state, err := speechCloneDemoBytes(transaction, requestID)
	if err != nil || state != "ready" || len(data) == 0 {
		return job, nil, "speech_audio_unavailable", 409
	}
	return job, data, "", 200
}

// recoverSpeechClones is the restart step (design §4.4). An accepted or
// in-flight upload/clone has an unknown provider outcome: it becomes
// creation_unknown and is never retried automatically. uploaded rows can safely
// continue because no clone call was dispatched. fetching_demo becomes ready with
// an unavailable preview.
func (store *Store) recoverSpeechClones() error {
	transaction, err := store.DB.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	nowText := store.now().UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("UPDATE speech_clone_jobs SET state='failed',error_code='speech_clone_interrupted',state_changed_at=?,updated_at=? WHERE state='accepted'", nowText, nowText); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE requests SET state='canceled',error_code='speech_clone_interrupted',attempts_complete=1 WHERE id IN (SELECT request_id FROM speech_clone_jobs WHERE state='failed' AND error_code='speech_clone_interrupted')"); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=0,fee_reserved=0,revision=revision+1 WHERE request_id IN (SELECT request_id FROM speech_clone_jobs WHERE state='failed' AND error_code='speech_clone_interrupted')"); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE speech_clone_jobs SET state='creation_unknown',error_code='speech_clone_creation_unknown',state_changed_at=?,updated_at=? WHERE state IN('uploading','cloning')", nowText, nowText); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE requests SET state='submit_unknown',error_code='speech_clone_creation_unknown',attempts_complete=1 WHERE id IN (SELECT request_id FROM speech_clone_jobs WHERE state='creation_unknown')"); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=1,fee_reserved=0,revision=revision+1 WHERE request_id IN (SELECT request_id FROM speech_clone_jobs WHERE state='creation_unknown')"); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE speech_clone_jobs SET state='ready',demo_state='unavailable',demo_error='speech_clone_interrupted',state_changed_at=?,updated_at=? WHERE state='fetching_demo'", nowText, nowText); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE requests SET state='success',usage_unit='characters',usage_characters=?,attempts_complete=1 WHERE id IN (SELECT request_id FROM speech_clone_jobs WHERE state='ready' AND demo_error='speech_clone_interrupted')", sql.NullInt64{}); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=1,fee_reserved=0,revision=revision+1 WHERE request_id IN (SELECT request_id FROM speech_clone_jobs WHERE state='ready' AND demo_error='speech_clone_interrupted')"); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE speech_clone_jobs SET state='delete_unknown',error_code='speech_clone_delete_unknown',state_changed_at=?,updated_at=? WHERE state='deleting'", nowText, nowText); err != nil {
		return err
	}
	// The encrypted demo text is single-use and must not survive a restart for
	// rows whose clone call will not run again.
	if _, err := transaction.Exec("UPDATE speech_clone_jobs SET demo_text_encrypted=NULL WHERE state IN('failed','creation_unknown','ready','delete_failed','delete_unknown','deleted')"); err != nil {
		return err
	}
	return transaction.Commit()
}

// enrichSpeechCloneRows adds the clone projection and the operation-type
// discriminator to ledger rows. It runs after the sync/async enrichers; a row is
// only touched when a job exists. Display name is deliberately not projected to
// the shared ledger.
func enrichSpeechCloneRows(transaction *sql.Tx, values []map[string]any, now time.Time) error {
	if len(values) == 0 {
		return nil
	}
	ids := make([]string, 0, len(values))
	index := make(map[string]map[string]any, len(values))
	for _, value := range values {
		if id, _ := value["id"].(string); id != "" {
			ids = append(ids, id)
			index[id] = value
		}
	}
	if len(ids) == 0 {
		return nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	arguments := make([]any, len(ids))
	for position, id := range ids {
		arguments[position] = id
	}
	rows, err := transaction.Query("SELECT request_id,voice_id,demo_state,demo_retained_until,sample_format,sample_duration_ms,sample_bytes,provider_model,state FROM speech_clone_jobs WHERE request_id IN ("+placeholders+")", arguments...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, voiceID, demoState, format, providerModel, state string
		var duration, bytes int64
		var retained sql.NullString
		if err := rows.Scan(&id, &voiceID, &demoState, &retained, &format, &duration, &bytes, &providerModel, &state); err != nil {
			return err
		}
		value := index[id]
		if value == nil {
			continue
		}
		value["operation_type"] = "speech_clone_create"
		value["voice_source"] = "cloned"
		value["voice_id"] = voiceID
		value["demo_state"] = demoState
		value["sample_format"] = format
		value["sample_duration_ms"] = duration
		value["sample_bytes"] = bytes
		value["provider_model"] = providerModel
		value["clone_state"] = state
		if demoState == "ready" {
			value["demo_audio_path"] = "speech/clones/" + id + "/demo"
		}
		if retained.Valid {
			value["demo_retained_until"] = retained.String
		} else {
			value["demo_retained_until"] = nil
		}
	}
	return rows.Err()
}
