package relay

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"strings"
	"time"
)

// Voice-design storage (issue #184, design §4.4/§5). Every statement against
// speech_design_profiles, speech_design_candidates, speech_designs and
// speech_design_selections lives here, together with the operation-level atomic
// sequences: admission, guarded state transitions, success/unknown/failure
// settlement, restart recovery, selection, deletion, read-only check, cleanup
// and the projections. The lifecycle orders provider calls; this module owns
// transaction boundaries and money writes.

type speechDesignProfile struct {
	Alias      string
	Enabled    bool
	VoicePrice *int64
	Revision   int64
}

func speechDesignProfileFor(source videoQueryer, alias string) (speechDesignProfile, bool, error) {
	var profile speechDesignProfile
	var price sql.NullInt64
	err := source.QueryRow("SELECT alias,enabled,voice_price_micro_usd,revision FROM speech_design_profiles WHERE alias=?", alias).Scan(&profile.Alias, &profile.Enabled, &price, &profile.Revision)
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

// speechDesignCandidate returns the deterministic design-capable upstream for
// an alias: enabled speech model, enabled profile, a registered candidate, an
// enabled route candidate/upstream and a credential. No fallback exists.
func speechDesignCandidate(transaction *sql.Tx, alias string) (int64, string, bool, error) {
	var upstreamID int64
	var remoteModel string
	err := transaction.QueryRow(`SELECT c.upstream_id,c.remote_model FROM speech_design_candidates cc JOIN speech_design_profiles p ON p.alias=cc.alias JOIN route_candidates c ON c.alias=cc.alias AND c.upstream_id=cc.upstream_id JOIN models m ON m.alias=c.alias JOIN upstream u ON u.id=c.upstream_id WHERE c.alias=? AND p.enabled=1 AND cc.enabled=1 AND m.enabled=1 AND m.kind='speech' AND c.enabled=1 AND u.enabled=1 AND length(u.token)>0 ORDER BY c.priority DESC,c.weight DESC,c.upstream_id ASC LIMIT 1`, alias).Scan(&upstreamID, &remoteModel)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	return upstreamID, remoteModel, true, nil
}

// speechDesignConfigInput is the model editor payload. VoicePrice nil means
// "not configured"; a pointer to 0 is an explicit free voice design.
type speechDesignConfigInput struct {
	Enabled          *bool   `json:"enabled"`
	VoicePriceMicro  *int64  `json:"voice_price_micro_usd"`
	Candidates       []int64 `json:"candidates"`
	ExpectedRevision *int64  `json:"expected_revision"`
}

type speechDesignConfigView struct {
	Alias      string                      `json:"alias"`
	Kind       string                      `json:"kind"`
	Enabled    bool                        `json:"enabled"`
	VoicePrice *int64                      `json:"voice_price_micro_usd"`
	Revision   int64                       `json:"revision"`
	Candidates []speechDesignCandidateView `json:"candidates"`
}

type speechDesignCandidateView struct {
	UpstreamID   int64  `json:"upstream_id"`
	Name         string `json:"name"`
	RemoteModel  string `json:"remote_model"`
	RouteEnabled bool   `json:"route_enabled"`
	Enabled      bool   `json:"enabled"`
}

// speechDesignConfigRead returns the capability view and every route candidate
// of the model with its design declaration.
func speechDesignConfigRead(transaction *sql.Tx, alias string) (speechDesignConfigView, string) {
	view := speechDesignConfigView{Alias: alias, Candidates: []speechDesignCandidateView{}}
	if err := transaction.QueryRow("SELECT kind FROM models WHERE alias=?", alias).Scan(&view.Kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return view, "not_found"
		}
		return view, "storage_unavailable"
	}
	if view.Kind != endpointSpeech {
		return view, "model_not_speech"
	}
	profile, found, err := speechDesignProfileFor(transaction, alias)
	if err != nil {
		return view, "storage_unavailable"
	}
	if found {
		view.Enabled = profile.Enabled
		view.VoicePrice = profile.VoicePrice
		view.Revision = profile.Revision
	}
	rows, err := transaction.Query("SELECT c.upstream_id,coalesce(u.name,''),c.remote_model,c.enabled,coalesce(cc.enabled,0) FROM route_candidates c LEFT JOIN upstream u ON u.id=c.upstream_id LEFT JOIN speech_design_candidates cc ON cc.alias=c.alias AND cc.upstream_id=c.upstream_id WHERE c.alias=? ORDER BY c.priority DESC,c.weight DESC,c.upstream_id ASC", alias)
	if err != nil {
		return view, "storage_unavailable"
	}
	defer rows.Close()
	for rows.Next() {
		var candidate speechDesignCandidateView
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

// speechDesignCatalogOffer reports whether the model offers voice design in the
// catalog. The projection requires an enabled profile with at least one enabled
// candidate that is still a usable route.
func speechDesignCatalogOffer(transaction *sql.Tx, alias string) (bool, error) {
	var count int
	err := transaction.QueryRow(`SELECT count(*) FROM speech_design_profiles p JOIN speech_design_candidates cc ON cc.alias=p.alias AND cc.enabled=1 JOIN route_candidates c ON c.alias=cc.alias AND c.upstream_id=cc.upstream_id AND c.enabled=1 JOIN upstream u ON u.id=c.upstream_id AND u.enabled=1 AND length(u.token)>0 JOIN models m ON m.alias=p.alias AND m.enabled=1 AND m.kind='speech' WHERE p.alias=? AND p.enabled=1`, alias).Scan(&count)
	return count > 0, err
}

// speechDesignConfigApply writes the capability switch, candidate set and
// optional per-voice price inside the console transaction. Only the platform
// role reaches here.
func speechDesignConfigApply(transaction *sql.Tx, principal Principal, alias string, input speechDesignConfigInput, now time.Time) (speechDesignConfigView, string, int) {
	view, code := speechDesignConfigRead(transaction, alias)
	if code != "" {
		return view, code, speechDesignStatusForCode(code)
	}
	if input.Enabled == nil || input.ExpectedRevision == nil {
		return view, "invalid_request", 400
	}
	if input.VoicePriceMicro != nil && (*input.VoicePriceMicro < 0 || *input.VoicePriceMicro > speechDesignVoicePriceMax) {
		return view, "invalid_rate", 400
	}
	if *input.ExpectedRevision != view.Revision {
		return view, "configuration_conflict", 409
	}
	route := map[int64]speechDesignCandidateView{}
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
		return view, "speech_design_candidate_required", 409
	}
	revision := view.Revision + 1
	nowText := now.UTC().Format(time.RFC3339Nano)
	var price any
	if input.VoicePriceMicro != nil {
		price = *input.VoicePriceMicro
	}
	if _, err := transaction.Exec("INSERT INTO speech_design_profiles(alias,enabled,voice_price_micro_usd,revision,updated_at,updated_by) VALUES(?,?,?,?,?,?) ON CONFLICT(alias) DO UPDATE SET enabled=excluded.enabled,voice_price_micro_usd=excluded.voice_price_micro_usd,revision=excluded.revision,updated_at=excluded.updated_at,updated_by=excluded.updated_by", alias, boolInt(*input.Enabled), price, revision, nowText, principal.ID); err != nil {
		return view, "storage_unavailable", 503
	}
	if _, err := transaction.Exec("DELETE FROM speech_design_candidates WHERE alias=?", alias); err != nil {
		return view, "storage_unavailable", 503
	}
	for _, upstreamID := range input.Candidates {
		if _, err := transaction.Exec("INSERT INTO speech_design_candidates(alias,upstream_id,enabled,updated_at,updated_by) VALUES(?,?,1,?,?)", alias, upstreamID, nowText, principal.ID); err != nil {
			return view, "storage_unavailable", 503
		}
	}
	if auditIdentity(transaction, principal.ID, "", "model.speech_design", alias) != nil {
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

// speechDesignRow is one attempt without the encrypted texts or the BLOB.
type speechDesignRow struct {
	RequestID         string
	TenantID          string
	CreatedBy         string
	KeyID             string
	Alias             string
	UpstreamID        int64
	ProviderModel     string
	VoiceID           string
	DisplayName       string
	State             string
	ErrorCode         string
	ProviderMessage   string
	Operation         string
	PromptCharacters  int64
	PromptSHA256      string
	PreviewCharacters int64
	PreviewSHA256     string
	ProviderTraceID   string
	UsageCharacters   *int64
	VoicePrice        *int64
	DemoState         string
	DemoError         string
	DemoFormat        string
	DemoBytes         int64
	DemoSHA256        string
	DemoRetainedUntil *string
	ReconcileState    string
	ReconciledAt      *string
	ReconcileError    string
	DeleteOperation   string
	DeleteErrorCode   string
	DeleteAttempts    int64
	DeletedAt         *string
	CreatedAt         string
	GeneratingAt      *string
	GeneratedAt       *string
	StateChangedAt    string
	UpdatedAt         string
}

const speechDesignColumns = "request_id,tenant_id,created_by,key_id,alias,upstream_id,provider_model,voice_id,display_name,state,error_code,provider_message,operation,prompt_characters,prompt_sha256,preview_characters,preview_sha256,provider_trace_id,usage_characters,voice_price_micro_usd,demo_state,demo_error,demo_format,demo_bytes,demo_sha256,demo_retained_until,reconcile_state,reconciled_at,reconcile_error,delete_operation,delete_error_code,delete_attempts,deleted_at,created_at,generating_at,generated_at,state_changed_at,updated_at"

func scanSpeechDesignRow(scanner rowScanner, leading ...any) (speechDesignRow, error) {
	var row speechDesignRow
	var usage, price, attempts sql.NullInt64
	var voiceID, retained, reconciled, deleted, generating, generated sql.NullString
	destinations := append([]any{}, leading...)
	destinations = append(destinations,
		&row.RequestID, &row.TenantID, &row.CreatedBy, &row.KeyID, &row.Alias, &row.UpstreamID,
		&row.ProviderModel, &voiceID, &row.DisplayName, &row.State, &row.ErrorCode, &row.ProviderMessage,
		&row.Operation, &row.PromptCharacters, &row.PromptSHA256, &row.PreviewCharacters, &row.PreviewSHA256,
		&row.ProviderTraceID, &usage, &price, &row.DemoState, &row.DemoError, &row.DemoFormat, &row.DemoBytes,
		&row.DemoSHA256, &retained, &row.ReconcileState, &reconciled, &row.ReconcileError, &row.DeleteOperation,
		&row.DeleteErrorCode, &attempts, &deleted, &row.CreatedAt, &generating, &generated, &row.StateChangedAt, &row.UpdatedAt,
	)
	err := scanner.Scan(destinations...)
	row.VoiceID = voiceID.String
	if usage.Valid {
		row.UsageCharacters = &usage.Int64
	}
	if price.Valid {
		value := price.Int64
		row.VoicePrice = &value
	}
	if attempts.Valid {
		row.DeleteAttempts = attempts.Int64
	}
	row.DemoRetainedUntil = nullableString(retained)
	row.ReconciledAt = nullableString(reconciled)
	row.DeletedAt = nullableString(deleted)
	row.GeneratingAt = nullableString(generating)
	row.GeneratedAt = nullableString(generated)
	return row, err
}

func speechDesignByID(source videoQueryer, requestID string) (speechDesignRow, error) {
	return scanSpeechDesignRow(source.QueryRow("SELECT "+speechDesignColumns+" FROM speech_designs WHERE request_id=?", requestID))
}

func speechDesignByVoice(source videoQueryer, voiceID string) (speechDesignRow, bool, error) {
	row, err := scanSpeechDesignRow(source.QueryRow("SELECT "+speechDesignColumns+" FROM speech_designs WHERE voice_id=?", voiceID))
	if errors.Is(err, sql.ErrNoRows) {
		return row, false, nil
	}
	if err != nil {
		return row, false, err
	}
	return row, true, nil
}

// speechDesignVoiceOwnership is the read-only seam between the speech synthesis
// entries and this capability: which design voice ids exist and whether the
// caller owns them. The implementation lives here because the design lookup and
// its ownership rule belong to this capability's storage contract
// (architecture review: saas_responsibilities). Callers never consult the design
// schema level themselves.
type speechDesignVoiceOwnership interface {
	VoiceAccess(source videoQueryer, tenantID, creatorID, voiceID string) (speechDesignRow, speechVoiceAccess, error)
}

// speechDesignVoiceOwnershipFor builds the design seam for the current
// installation and is the design capability's single construction point.
func speechDesignVoiceOwnershipFor(level int) speechDesignVoiceOwnership {
	return designVoiceOwnership{installed: level >= speechDesignSchemaLevel}
}

type designVoiceOwnership struct {
	installed bool
}

var _ speechDesignVoiceOwnership = designVoiceOwnership{}

func (ownership designVoiceOwnership) VoiceAccess(source videoQueryer, tenantID, creatorID, voiceID string) (speechDesignRow, speechVoiceAccess, error) {
	var row speechDesignRow
	if !ownership.installed {
		return row, speechVoiceSystem, nil
	}
	row, found, err := speechDesignByVoice(source, voiceID)
	if err != nil {
		return row, speechVoiceSystem, err
	}
	if !found {
		return row, speechVoiceSystem, nil
	}
	if row.TenantID != tenantID || row.CreatedBy != creatorID {
		return row, speechVoiceForeign, nil
	}
	return row, speechVoiceOwned, nil
}

// speechDesignVoiceAvailable re-checks every precondition for using an existing
// design candidate at synthesis time, against its bound upstream and model. The
// explicit current selection is part of the rule: a candidate that is not the
// creator's current selection cannot be used even if its id is known.
func speechDesignVoiceAvailable(transaction *sql.Tx, row speechDesignRow, tenantID, creatorID, alias, keyID string) (string, error) {
	if row.Alias != alias {
		return "voice_model_mismatch", nil
	}
	if !speechDesignUsable(row.State) {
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
	if err := transaction.QueryRow("SELECT enabled FROM speech_design_profiles WHERE alias=?", alias).Scan(&profileEnabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "speech_design_disabled", nil
		}
		return "", err
	}
	if profileEnabled != 1 {
		return "speech_design_disabled", nil
	}
	var candidate int
	if err := transaction.QueryRow("SELECT count(*) FROM speech_design_candidates WHERE alias=? AND upstream_id=? AND enabled=1", alias, row.UpstreamID).Scan(&candidate); err != nil {
		return "", err
	}
	if candidate == 0 {
		return "voice_upstream_unavailable", nil
	}
	var route int
	if err := transaction.QueryRow("SELECT count(*) FROM route_candidates WHERE alias=? AND upstream_id=? AND enabled=1", alias, row.UpstreamID).Scan(&route); err != nil {
		return "", err
	}
	if route == 0 {
		return "voice_upstream_unavailable", nil
	}
	var upstreamEnabled int
	var tokenLength int
	if err := transaction.QueryRow("SELECT enabled,length(token) FROM upstream WHERE id=?", row.UpstreamID).Scan(&upstreamEnabled, &tokenLength); err != nil {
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
	selected, found, err := speechDesignSelectedRequest(transaction, tenantID, creatorID, alias)
	if err != nil {
		return "", err
	}
	if !found || selected != row.RequestID {
		return "speech_design_not_selected", nil
	}
	return "", nil
}

// speechDesignPrivateVoiceSource is the design capability's own resolver for a
// synthesis voice id: the candidate lookup and its ownership rule come from the
// design seam, and the usability rule plus the creation-time provider binding
// come from speechDesignVoiceAvailable. No other capability reads these rows.
func speechDesignPrivateVoiceSource(schema int) speechPrivateVoiceSource {
	return designPrivateVoiceSource{schema: schema}
}

type designPrivateVoiceSource struct {
	schema int
}

var _ speechPrivateVoiceSource = designPrivateVoiceSource{}

func (source designPrivateVoiceSource) Resolve(transaction *sql.Tx, tenantID, creatorID, voiceID, alias, keyID string, bind bool) (speechPrivateVoiceResolution, bool, error) {
	row, access, err := speechDesignVoiceOwnershipFor(source.schema).VoiceAccess(transaction, tenantID, creatorID, voiceID)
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
	code, err := speechDesignVoiceAvailable(transaction, row, tenantID, creatorID, alias, keyID)
	if err != nil {
		return speechPrivateVoiceResolution{}, true, err
	}
	resolution.Code = code
	resolution.UpstreamID, resolution.ProviderModel = row.UpstreamID, row.ProviderModel
	return resolution, true, nil
}

// VoiceIDTaken answers the identifier-collision question from this capability's
// own row: a design candidate already binds the provider voice id.
func (source designPrivateVoiceSource) VoiceIDTaken(transaction *sql.Tx, requestID, voiceID string) (bool, error) {
	var count int
	if err := transaction.QueryRow("SELECT count(*) FROM speech_designs WHERE voice_id=? AND request_id<>?", voiceID, requestID).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// speechDesignSelectedRequest returns the creator's current selection for one
// model, if any.
func speechDesignSelectedRequest(source videoQueryer, tenantID, creatorID, alias string) (string, bool, error) {
	var requestID string
	err := source.QueryRow("SELECT request_id FROM speech_design_selections WHERE tenant_id=? AND created_by=? AND alias=?", tenantID, creatorID, alias).Scan(&requestID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return requestID, true, nil
}

// speechDesignEntryReason computes the first unmet entry condition for the
// current key/model/capability/price chain. An empty result means design may be
// submitted. It is shared by the create admission and the read-only catalogue
// so the console shows the same reason the server would enforce.
func speechDesignEntryReason(transaction *sql.Tx, principal Principal, tenantID, keyID, alias string, now time.Time) (string, error) {
	if keyID == "" {
		return "unauthorized", nil
	}
	exists, usable := consoleKeyAccess(transaction, principal, tenantID, keyID, now)
	if !exists || !usable {
		return "unauthorized", nil
	}
	var enabled int
	var kind string
	if err := transaction.QueryRow("SELECT enabled,kind FROM models WHERE alias=?", alias).Scan(&enabled, &kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "model_unavailable", nil
		}
		return "", err
	}
	if kind != endpointSpeech {
		return "model_not_speech", nil
	}
	if enabled != 1 {
		return "model_unavailable", nil
	}
	var granted int
	if err := transaction.QueryRow("SELECT count(*) FROM "+modelGrantJoin+" WHERE k.key_id=? AND k.alias=?", keyID, alias).Scan(&granted); err != nil {
		return "", err
	}
	if granted == 0 {
		return "model_forbidden", nil
	}
	profile, found, err := speechDesignProfileFor(transaction, alias)
	if err != nil {
		return "", err
	}
	if !found || !profile.Enabled {
		return "speech_design_disabled", nil
	}
	upstreamID, _, candidateOK, err := speechDesignCandidate(transaction, alias)
	if err != nil {
		return "", err
	}
	if !candidateOK {
		return "speech_design_candidate_required", nil
	}
	_, priced, err := speechPriceFor(transaction, alias, upstreamID, now)
	if err != nil {
		return "", err
	}
	if !priced {
		return "speech_price_required", nil
	}
	return "", nil
}

// speechDesignAdmission is the committed attempt. Replay is non-nil when the
// key-scoped operation or an identical in-flight form already exists.
type speechDesignAdmission struct {
	Row     speechDesignRow
	Replay  map[string]any
	Created bool
}

// admitSpeechDesign is the single atomic admission for one design. It composes
// authorization, local input validation, the model capability and
// deterministic design candidate, the character price, the request/design rows,
// the reservation (preview characters plus an optional configured per-voice
// price), the rate snapshot and the key-scoped idempotency claim. No provider is
// reached before it commits.
func (server *Server) admitSpeechDesign(principal Principal, tenantID, keyID, operation, requestID string, input speechDesignInput, now time.Time) (speechDesignAdmission, string, int) {
	admission := speechDesignAdmission{}
	display, prompt, preview, validationCode := speechDesignValidation(input)
	if validationCode != "" {
		return admission, validationCode, speechDesignStatusForCode(validationCode)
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
	if !speechDesignCreationRole(role) {
		return admission, "forbidden", 403
	}
	exists, usable := consoleKeyAccess(transaction, principal, tenantID, keyID, now)
	if !exists || !usable {
		return admission, "unauthorized", 401
	}
	reason, err := speechDesignEntryReason(transaction, principal, tenantID, keyID, input.Alias, now)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	if reason != "" {
		return admission, reason, speechDesignStatusForCode(reason)
	}
	upstreamID, remoteModel, candidateOK, err := speechDesignCandidate(transaction, input.Alias)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	if !candidateOK {
		return admission, "speech_design_candidate_required", 409
	}
	price, priced, err := speechPriceFor(transaction, input.Alias, upstreamID, now)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	if !priced {
		return admission, "speech_price_required", 409
	}
	// speechDesignEntryReason above already refused a missing or disabled
	// profile in this same transaction; only the configured voice price is read
	// again for the row snapshot.
	profile, _, err := speechDesignProfileFor(transaction, input.Alias)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	promptSHA := string(digestHex(prompt))
	previewSHA := string(digestHex(preview))
	fingerprint := speechDesignFingerprint(tenantID, principal.ID, input.Alias, display, prompt, preview)
	prior, err := generationOperation(transaction, keyID, operation, fingerprint)
	if err != nil {
		if err.Error() == "idempotency_conflict" {
			return admission, "idempotency_conflict", 409
		}
		return admission, "storage_unavailable", 503
	}
	if prior != "" {
		projection, replayed := speechDesignExistingProjection(transaction, prior, now)
		transaction.Rollback()
		if !replayed {
			return admission, "idempotency_conflict", 409
		}
		admission.Replay = projection
		return admission, "", 200
	}
	if existing, found, err := speechDesignFindInFlight(transaction, tenantID, principal.ID, keyID, input.Alias, display, promptSHA, previewSHA); err != nil {
		return admission, "storage_unavailable", 503
	} else if found {
		projection, replayed := speechDesignExistingProjection(transaction, existing, now)
		transaction.Rollback()
		if !replayed {
			return admission, "storage_unavailable", 503
		}
		admission.Replay = projection
		return admission, "", 200
	}
	sealedPrompt, err := seal(server.Store.Key, prompt, "speech-design-prompt:"+requestID)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	sealedPreview, err := seal(server.Store.Key, preview, "speech-design-preview:"+requestID)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	record := Record{ID: requestID, Time: now.UTC().Format(time.RFC3339Nano), KeyID: keyID, Alias: input.Alias, Model: remoteModel}
	if err := startCharacterRequest(transaction, server.Store, record, false); err != nil {
		return admission, "storage_unavailable", 503
	}
	row := speechDesignRow{
		RequestID: requestID, TenantID: tenantID, CreatedBy: principal.ID, KeyID: keyID, Alias: input.Alias,
		UpstreamID: upstreamID, ProviderModel: remoteModel, DisplayName: display,
		Operation: operation, PromptCharacters: speechCharacterCount(prompt), PromptSHA256: promptSHA,
		PreviewCharacters: speechCharacterCount(preview), PreviewSHA256: previewSHA,
		VoicePrice: profile.VoicePrice, CreatedAt: record.Time,
	}
	if err := insertSpeechDesignRow(transaction, row, sealedPrompt, sealedPreview); err != nil {
		transaction.Rollback()
		return server.readBackSpeechDesign(admission, tenantID, principal.ID, keyID, input.Alias, display, promptSHA, previewSHA, now)
	}
	charFee, err := reservationFee(row.PreviewCharacters, 0, price.TenantRate, 0)
	if err != nil {
		return admission, "amount_overflow", 503
	}
	totalFee := charFee
	if row.VoicePrice != nil {
		totalFee += *row.VoicePrice
	}
	if code, status := admitReservation(transaction, admissionRequest{RequestID: requestID, TenantID: tenantID, KeyID: keyID, Tokens: nil, Fee: totalFee, Accepted: now}); code != "" {
		return admission, code, status
	}
	if err := insertSpeechPrice(transaction, requestID, price); err != nil {
		return admission, "storage_unavailable", 503
	}
	if claimErr := claimGenerationOperation(transaction, keyID, operation, fingerprint, requestID); claimErr != nil {
		transaction.Rollback()
		return server.readBackSpeechDesign(admission, tenantID, principal.ID, keyID, input.Alias, display, promptSHA, previewSHA, now)
	}
	if commitErr := transaction.Commit(); commitErr != nil {
		return admission, "storage_unavailable", 503
	}
	stored, err := speechDesignByID(server.Store.DB, requestID)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	admission.Row = stored
	admission.Created = true
	return admission, "", 202
}

// readBackSpeechDesign resolves a lost unique/claim race by replaying the
// concurrent winner inside its own short read.
func (server *Server) readBackSpeechDesign(admission speechDesignAdmission, tenantID, creatorID, keyID, alias, display, promptSHA, previewSHA string, now time.Time) (speechDesignAdmission, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	existing, found, err := speechDesignFindInFlight(transaction, tenantID, creatorID, keyID, alias, display, promptSHA, previewSHA)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	if !found {
		return admission, "storage_unavailable", 503
	}
	projection, replayed := speechDesignExistingProjection(transaction, existing, now)
	if !replayed {
		return admission, "storage_unavailable", 503
	}
	admission.Replay = projection
	return admission, "", 200
}

func speechDesignFindInFlight(transaction *sql.Tx, tenantID, creatorID, keyID, alias, display, promptSHA, previewSHA string) (string, bool, error) {
	var requestID string
	err := transaction.QueryRow("SELECT request_id FROM speech_designs WHERE tenant_id=? AND created_by=? AND key_id=? AND alias=? AND display_name=? AND prompt_sha256=? AND preview_sha256=? AND state IN('accepted','generating','previewing') LIMIT 1", tenantID, creatorID, keyID, alias, display, promptSHA, previewSHA).Scan(&requestID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return requestID, true, nil
}

func insertSpeechDesignRow(transaction *sql.Tx, row speechDesignRow, sealedPrompt, sealedPreview []byte) error {
	voicePrice := any(nil)
	if row.VoicePrice != nil {
		voicePrice = *row.VoicePrice
	}
	_, err := transaction.Exec("INSERT INTO speech_designs(request_id,tenant_id,created_by,key_id,alias,upstream_id,provider_model,voice_id,display_name,state,operation,prompt_characters,prompt_sha256,prompt_encrypted,preview_characters,preview_sha256,preview_encrypted,voice_price_micro_usd,created_at,state_changed_at,updated_at) VALUES(?,?,?,?,?,?,?,NULL,?,'accepted',?,?,?,?,?,?,?,?,?,?,?)", row.RequestID, row.TenantID, row.CreatedBy, row.KeyID, row.Alias, row.UpstreamID, row.ProviderModel, row.DisplayName, row.Operation, row.PromptCharacters, row.PromptSHA256, sealedPrompt, row.PreviewCharacters, row.PreviewSHA256, sealedPreview, voicePrice, row.CreatedAt, row.CreatedAt, row.CreatedAt)
	return err
}

type speechDesignListRow struct {
	rowid int64
	row   speechDesignRow
}

func listSpeechDesigns(source videoQueryer, tenantID, creatorID, alias string, cursor, limit int64) ([]speechDesignListRow, error) {
	rows, err := source.Query("SELECT rowid,"+speechDesignColumns+" FROM speech_designs WHERE tenant_id=? AND created_by=? AND (?='' OR alias=?) AND rowid<? ORDER BY rowid DESC LIMIT ?", tenantID, creatorID, alias, alias, cursor, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []speechDesignListRow{}
	for rows.Next() {
		var rowID int64
		row, scanErr := scanSpeechDesignRow(rows, &rowID)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, speechDesignListRow{rowid: rowID, row: row})
	}
	return values, rows.Err()
}

// speechDesignUsableRows lists the creator's usable design candidates for the
// selected model, newest first.
func speechDesignUsableRows(source videoQueryer, tenantID, creatorID, alias string) ([]speechDesignRow, error) {
	rows, err := source.Query("SELECT "+speechDesignColumns+" FROM speech_designs WHERE tenant_id=? AND created_by=? AND alias=? AND state IN('ready','delete_failed') ORDER BY created_at DESC", tenantID, creatorID, alias)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []speechDesignRow{}
	for rows.Next() {
		row, scanErr := scanSpeechDesignRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, row)
	}
	return values, rows.Err()
}

func guardSpeechDesignState(db *sql.DB, requestID, from, to, errorCode string, now time.Time) (bool, error) {
	nowText := now.UTC().Format(time.RFC3339Nano)
	result, err := db.Exec("UPDATE speech_designs SET state=?,error_code=?,state_changed_at=?,updated_at=? WHERE request_id=? AND state=?", to, errorCode, nowText, nowText, requestID, from)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

// markSpeechDesignGenerating stamps the dispatch time on the won generating
// guard.
func markSpeechDesignGenerating(db *sql.DB, requestID string, now time.Time) error {
	nowText := now.UTC().Format(time.RFC3339Nano)
	_, err := db.Exec("UPDATE speech_designs SET generating_at=?,state_changed_at=?,updated_at=? WHERE request_id=? AND state='generating'", nowText, nowText, nowText, requestID)
	return err
}

// clearSpeechDesignTexts consumes the single-use description and preview text
// for every provider verdict. A failed clear is not fatal: recovery clears it
// again.
func clearSpeechDesignTexts(db *sql.DB, requestID string) {
	_, _ = db.Exec("UPDATE speech_designs SET prompt_encrypted=NULL,preview_encrypted=NULL WHERE request_id=?", requestID)
}

// speechDesignTexts unseals the single-use description and preview text inside
// its own short read; the plaintext never leaves this call.
func (server *Server) speechDesignTexts(requestID string) (string, string, error) {
	var promptEncrypted, previewEncrypted []byte
	if err := server.Store.DB.QueryRow("SELECT prompt_encrypted,preview_encrypted FROM speech_designs WHERE request_id=?", requestID).Scan(&promptEncrypted, &previewEncrypted); err != nil {
		return "", "", err
	}
	if len(promptEncrypted) == 0 || len(previewEncrypted) == 0 {
		return "", "", errors.New("design texts missing")
	}
	prompt, err := unseal(server.Store.Key, promptEncrypted, "speech-design-prompt:"+requestID)
	if err != nil {
		return "", "", err
	}
	preview, err := unseal(server.Store.Key, previewEncrypted, "speech-design-preview:"+requestID)
	if err != nil {
		return "", "", err
	}
	return prompt, preview, nil
}

// speechDesignExists identifies the design capability of a ledger row by the
// presence of its attempt row, mirroring the clone discriminator.
func speechDesignExists(transaction *sql.Tx, requestID string) (bool, error) {
	var count int
	err := transaction.QueryRow("SELECT count(*) FROM speech_designs WHERE request_id=?", requestID).Scan(&count)
	return count > 0, err
}

// speechDesignReconciliationOwner is the design capability's own rule for an
// operator-confirmed reconciliation: it discriminates its ledger row, names its
// charge reason and writes the confirmed usage to speech_designs. The shared
// reconciliation writer only calls this owner.
func speechDesignReconciliationOwner(schema int) speechReconciliationOwner {
	return designReconciliationOwner{installed: schema >= speechDesignSchemaLevel}
}

type designReconciliationOwner struct {
	installed bool
}

var _ speechReconciliationOwner = designReconciliationOwner{}

func (owner designReconciliationOwner) Owns(transaction *sql.Tx, requestID string) (bool, error) {
	if !owner.installed {
		return false, nil
	}
	return speechDesignExists(transaction, requestID)
}

func (designReconciliationOwner) ReasonCode() string {
	return speechDesignReconcileReason
}

func (designReconciliationOwner) RecordUsage(transaction *sql.Tx, requestID string, characters int64) error {
	_, err := transaction.Exec("UPDATE speech_designs SET usage_characters=? WHERE request_id=?", characters, requestID)
	return err
}

// speechDesignInstalled reports whether the schema 12 design tables exist. The
// shared speech ledger projection consults it so older installations keep their
// exact previous behavior instead of failing on a missing table.
func speechDesignInstalled(source videoQueryer) bool {
	var count int
	if err := source.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table' AND name='speech_designs'").Scan(&count); err != nil {
		return false
	}
	return count == 1
}

// speechDesignDue returns the accepted ids the worker may advance.
func speechDesignDue(db *sql.DB, batch int) ([]string, error) {
	rows, err := db.Query("SELECT request_id FROM speech_designs WHERE state='accepted' ORDER BY created_at LIMIT ?", batch)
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

// settleSpeechDesignCreated writes the one terminal success for a created
// design: the request succeeds, the trial is stored (or marked unavailable),
// the accounting owner's charge plan becomes separate entries and the admission
// is released. The request stays pending when the provider reported no
// character count.
func (server *Server) settleSpeechDesignCreated(requestID string, result speechDesignResult, demo []byte, demoFormat, demoState, demoError string, now time.Time) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		server.storageFailure()
		return
	}
	defer transaction.Rollback()
	taken, err := speechDesignVoiceIDTaken(transaction, server.Store.Schema, requestID, result.VoiceID)
	if err != nil {
		server.storageFailure()
		return
	}
	if taken {
		transaction.Rollback()
		// A provider identifier already bound elsewhere in this shared account
		// cannot be attributed safely. Record the unknown result and never retry.
		server.settleSpeechDesignUnknown(requestID, "speech_design_conflict", "provider voice id is already bound", "", now)
		return
	}
	row, err := speechDesignByID(transaction, requestID)
	if err != nil {
		server.storageFailure()
		return
	}
	nowText := now.UTC().Format(time.RFC3339Nano)
	duration := int64(0)
	if created, parseErr := time.Parse(time.RFC3339Nano, row.CreatedAt); parseErr == nil {
		duration = now.Sub(created).Milliseconds()
	}
	settled, err := transaction.Exec("UPDATE requests SET state='success',error_code='',duration_ms=?,usage_unit='characters',usage_characters=?,successful_upstream_id=?,committed_at=?,attempts_complete=1 WHERE id=? AND state IN('started','process_interrupted')", duration, usageValue(result.UsageCharacters), row.UpstreamID, nowText, requestID)
	if err != nil {
		server.storageFailure()
		return
	}
	if rows, rowsErr := settled.RowsAffected(); rowsErr != nil || rows == 0 {
		return
	}
	demoBytes, demoHash := 0, ""
	var blob any
	retained := any(nil)
	if demoState == "ready" {
		demoBytes = len(demo)
		demoHash = speechDesignDemoSHA(demo)
		blob = demo
		retained = now.Add(server.Config.SpeechRetention).UTC().Format(time.RFC3339Nano)
	}
	if _, err := transaction.Exec("UPDATE speech_designs SET state='ready',error_code='',provider_message='',voice_id=?,demo_state=?,demo_error=?,demo_format=?,demo_bytes=?,demo_sha256=?,demo_audio=?,demo_retained_until=?,prompt_encrypted=NULL,preview_encrypted=NULL,state_changed_at=?,updated_at=? WHERE request_id=? AND state='previewing'", result.VoiceID, demoState, demoError, demoFormat, demoBytes, demoHash, blob, retained, nowText, nowText, requestID); err != nil {
		server.storageFailure()
		return
	}
	var costRate, feeRate int64
	if result.UsageCharacters != nil {
		var rateErr error
		costRate, feeRate, rateErr = speechAdmissionRates(transaction, requestID)
		if rateErr != nil {
			server.storageFailure()
			return
		}
	}
	plan, amountErr := speechDesignChargesFor(result.UsageCharacters, row.VoicePrice, costRate, feeRate)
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

// settleSpeechDesignUnknown records an unclassifiable provider outcome: the
// request and design become unknown, the fee stays pending and nothing is
// retried automatically.
func (server *Server) settleSpeechDesignUnknown(requestID, code, message, voiceID string, now time.Time) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		server.storageFailure()
		return
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	// A readable provider identifier is recorded for the explicit read-only
	// check, never to activate the candidate. A collision leaves it NULL, so the
	// local binding stays unambiguous.
	var storedVoice any
	if speechDesignVoiceIDValid(voiceID) {
		taken, takenErr := speechDesignVoiceIDTaken(transaction, server.Store.Schema, requestID, strings.TrimSpace(voiceID))
		if takenErr != nil {
			server.storageFailure()
			return
		}
		if !taken {
			storedVoice = strings.TrimSpace(voiceID)
		}
	}
	if _, err := transaction.Exec("UPDATE speech_designs SET state='creation_unknown',error_code=?,provider_message=?,voice_id=coalesce(?,voice_id),prompt_encrypted=NULL,preview_encrypted=NULL,state_changed_at=?,updated_at=? WHERE request_id=? AND state IN('generating','previewing')", code, sanitizeProviderMessage(message), storedVoice, nowText, nowText, requestID); err != nil {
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

// settleSpeechDesignRejected records a definite rejection: no provider object
// was created, no fee is charged and the admission is released.
func (server *Server) settleSpeechDesignRejected(requestID, code, message string, now time.Time) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		server.storageFailure()
		return
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("UPDATE speech_designs SET state='failed',error_code=?,provider_message=?,prompt_encrypted=NULL,preview_encrypted=NULL,state_changed_at=?,updated_at=? WHERE request_id=? AND state IN('generating','previewing')", code, sanitizeProviderMessage(message), nowText, nowText, requestID); err != nil {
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

// settleSpeechDesignInterrupted fails an accepted or pre-dispatch design whose
// worker could not proceed locally. No provider call was made, so the
// reservation is released and no fee is written.
func (server *Server) settleSpeechDesignInterrupted(requestID, code string, now time.Time) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		server.storageFailure()
		return
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("UPDATE speech_designs SET state='failed',error_code=?,prompt_encrypted=NULL,preview_encrypted=NULL,state_changed_at=?,updated_at=? WHERE request_id=? AND state IN('accepted','generating')", code, nowText, nowText, requestID); err != nil {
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

// speechDesignVoiceTakenForRow is the read-only pre-check for a provider
// identifier collision before the unique write.
func speechDesignVoiceTakenForRow(db *sql.DB, schema int, requestID, voiceID string) (bool, error) {
	transaction, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer transaction.Rollback()
	return speechDesignVoiceIDTaken(transaction, schema, requestID, voiceID)
}

// markSpeechDesignPreviewing records the provider receipt and moves to the
// trial-decoding phase. false means another path already advanced the guard.
func markSpeechDesignPreviewing(db *sql.DB, requestID, voiceID string, usage *int64, traceID string, now time.Time) (bool, error) {
	nowText := now.UTC().Format(time.RFC3339Nano)
	result, err := db.Exec("UPDATE speech_designs SET state='previewing',voice_id=?,generated_at=?,usage_characters=?,provider_trace_id=?,state_changed_at=?,updated_at=? WHERE request_id=? AND state='generating'", voiceID, nowText, usageValue(usage), sanitizeProviderMessage(traceID), nowText, nowText, requestID)
	if err != nil {
		return false, err
	}
	rows, err := result.RowsAffected()
	return rows == 1, err
}

// speechDesignVoiceIDTaken reports whether another local row (of this
// capability or another private-voice capability) already binds this provider
// identifier. The product never guesses across a shared provider namespace; a
// collision becomes unknown, not success. Which capabilities exist and how to
// ask each one stay in the private-voice directory.
func speechDesignVoiceIDTaken(transaction *sql.Tx, schema int, requestID, voiceID string) (bool, error) {
	return speechPrivateVoiceIDTaken(transaction, speechPrivateVoiceSources(schema), speechDesignPrivateVoiceSource(schema), requestID, voiceID)
}

// speechDesignFeeFacts derives the fee source and entry amounts for one design.
// The preview-character receipt and the optional configured voice price are
// distinct entries; a pending admission without a receipt is "unknown", never a
// confirmed zero.
type speechDesignFeeFacts struct {
	Source           string
	Cost             int64
	Fee              int64
	Characters       int64
	Entries          int64
	PreviewFee       *int64
	PreviewConfirmed bool
	Configured       bool
	Pending          int64
}

func speechDesignFeeFactsFor(transaction *sql.Tx, requestID string) (speechDesignFeeFacts, error) {
	facts := speechDesignFeeFacts{}
	var previewEntries, configured, reconciled, previewFee int64
	err := transaction.QueryRow("SELECT coalesce(sum(cost),0),coalesce(sum(fee),0),coalesce(sum(characters),0),count(*),coalesce(sum(CASE WHEN reason=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN reason=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN reason=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN reason=? THEN fee ELSE 0 END),0) FROM charge_entries WHERE request_id=?", speechDesignPreviewReason, speechDesignVoiceFeeReason, speechDesignReconcileReason, speechDesignPreviewReason, requestID).Scan(&facts.Cost, &facts.Fee, &facts.Characters, &facts.Entries, &previewEntries, &configured, &reconciled, &previewFee)
	if err != nil {
		return facts, err
	}
	if previewEntries > 0 {
		value := previewFee
		facts.PreviewFee = &value
		facts.PreviewConfirmed = true
	}
	facts.Configured = configured > 0
	if err := transaction.QueryRow("SELECT coalesce(pending,0) FROM admissions WHERE request_id=?", requestID).Scan(&facts.Pending); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return facts, err
	}
	switch {
	case previewEntries > 0 && configured > 0:
		facts.Source = "provider_receipt+configured_voice_price"
	case previewEntries > 0:
		facts.Source = "provider_receipt"
	case reconciled > 0:
		facts.Source = "reconciliation"
	case configured > 0:
		facts.Source = "configured_voice_price"
	case facts.Pending > 0:
		facts.Source = "unknown"
	default:
		facts.Source = "not_charged"
	}
	return facts, nil
}

// speechDesignProjection renders one attempt. detail adds the internal
// diagnostics; neither variant selects the BLOB or the encrypted texts.
func speechDesignProjection(transaction *sql.Tx, row speechDesignRow, now time.Time, detail bool) (map[string]any, bool) {
	var requestState string
	var running, pending, feeReserved sql.NullInt64
	var admissionID sql.NullString
	if err := transaction.QueryRow("SELECT r.state,a.request_id,a.running,a.pending,a.fee_reserved FROM requests r LEFT JOIN admissions a ON a.request_id=r.id WHERE r.id=?", row.RequestID).Scan(&requestState, &admissionID, &running, &pending, &feeReserved); err != nil {
		return nil, false
	}
	status := feeStatus(requestState, admissionID.Valid, running.Int64, pending.Int64, 0, feeReserved.Int64)
	facts, err := speechDesignFeeFactsFor(transaction, row.RequestID)
	if err != nil {
		return nil, false
	}
	demoState := row.DemoState
	if demoState == "ready" && speechDesignDemoExpired(row, now) {
		demoState = "expired"
	}
	selectedID, selectedFound, err := speechDesignSelectedRequest(transaction, row.TenantID, row.CreatedBy, row.Alias)
	if err != nil {
		return nil, false
	}
	value := map[string]any{
		"request_id":            row.RequestID,
		"alias":                 row.Alias,
		"display_name":          speechDesignDisplayLabel(row.DisplayName, row.RequestID),
		"voice_id":              nullableStringValue(row.VoiceID),
		"voice_source":          "designed",
		"state":                 row.State,
		"error_code":            row.ErrorCode,
		"provider_model":        row.ProviderModel,
		"upstream_id":           row.UpstreamID,
		"prompt_characters":     row.PromptCharacters,
		"preview_characters":    row.PreviewCharacters,
		"usage_characters":      speechUsageConfirmed(row.UsageCharacters),
		"demo_state":            demoState,
		"demo_bytes":            row.DemoBytes,
		"demo_retained_until":   row.DemoRetainedUntil,
		"fee_status":            status,
		"fee_source":            facts.Source,
		"preview_fee_status":    previewFeeStatus(facts),
		"preview_fee_micro_usd": nullableMicro(facts.PreviewFee),
		"voice_fee_micro_usd":   row.VoicePrice,
		"fee_micro_usd":         nullableEntries(facts.Entries, facts.Fee),
		"cost_micro_usd":        nullableEntries(facts.Entries, facts.Cost),
		"selected":              selectedFound && selectedID == row.RequestID,
		"created_at":            row.CreatedAt,
		"generating_at":         row.GeneratingAt,
		"generated_at":          row.GeneratedAt,
		"state_changed_at":      row.StateChangedAt,
	}
	if facts.PreviewConfirmed {
		value["preview_fee_micro_usd"] = nullableMicro(facts.PreviewFee)
	}
	if demoState == "ready" {
		value["demo_audio_path"] = "speech/designs/" + row.RequestID + "/trial"
	}
	if detail {
		value["selected_by"] = selectedByString(transaction, row)
		value["operation"] = row.Operation
		value["provider_trace_id"] = row.ProviderTraceID
		value["demo_error"] = row.DemoError
		value["reconcile_state"] = row.ReconcileState
		value["reconciled_at"] = row.ReconciledAt
		value["reconcile_error"] = row.ReconcileError
		value["delete_operation"] = row.DeleteOperation
		value["delete_error_code"] = row.DeleteErrorCode
		value["demo_format"] = row.DemoFormat
		if !selectedFound {
			switch row.State {
			case "delete_unknown":
				value["selection_invalidated_reason"] = "delete_unknown"
			case "deleted":
				value["selection_invalidated_reason"] = "deleted"
			}
		}
	}
	return value, true
}

func previewFeeStatus(facts speechDesignFeeFacts) string {
	if facts.PreviewConfirmed {
		return "confirmed"
	}
	return "unknown"
}

func nullableStringValue(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableMicro(value *int64) any {
	if value == nil {
		return nil
	}
	return formatMicro(*value)
}

func nullableEntries(entries, value int64) any {
	if entries == 0 {
		return nil
	}
	return formatMicro(value)
}

func selectedByString(transaction *sql.Tx, row speechDesignRow) any {
	var selectedBy string
	if err := transaction.QueryRow("SELECT selected_by FROM speech_design_selections WHERE tenant_id=? AND created_by=? AND alias=? AND request_id=?", row.TenantID, row.CreatedBy, row.Alias, row.RequestID).Scan(&selectedBy); err != nil {
		return nil
	}
	return selectedBy
}

func speechDesignExistingProjection(transaction *sql.Tx, requestID string, now time.Time) (map[string]any, bool) {
	row, err := speechDesignByID(transaction, requestID)
	if err != nil {
		return nil, false
	}
	return speechDesignProjection(transaction, row, now, true)
}

// speechDesignReadProjection renders one attempt in its own short read.
func (server *Server) speechDesignReadProjection(requestID string) (map[string]any, error) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer transaction.Rollback()
	projection, ok := speechDesignExistingProjection(transaction, requestID, server.Store.now())
	if !ok {
		return nil, errors.New("storage_unavailable")
	}
	return projection, nil
}

// speechDesignVisibleJob loads one attempt only when it belongs to the caller's
// tenant and was created by that same user. Every other case is not_found.
func (server *Server) speechDesignVisibleJob(principal Principal, tenantID, requestID string) (speechDesignRow, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return speechDesignRow{}, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	if _, err := scopedRole(transaction, principal, tenantID); err != nil {
		return speechDesignRow{}, "not_found", 404
	}
	row, err := speechDesignByID(transaction, requestID)
	if err != nil {
		return speechDesignRow{}, "not_found", 404
	}
	if row.TenantID != tenantID || row.CreatedBy != principal.ID {
		return speechDesignRow{}, "not_found", 404
	}
	return row, "", 200
}

// speechDesignAvailable returns the creator's usable candidates and current
// selection together with the first unmet entry condition. Authorization
// failures of the current key/model keep the caller's own rows visible; only a
// session/tenant violation is a 404.
func (server *Server) speechDesignAvailableFor(principal Principal, tenantID, keyID, alias string) (map[string]any, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	if _, err := scopedRole(transaction, principal, tenantID); err != nil {
		return nil, "not_found", 404
	}
	now := server.Store.now()
	reason, err := speechDesignEntryReason(transaction, principal, tenantID, keyID, alias, now)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	rows, err := speechDesignUsableRows(transaction, tenantID, principal.ID, alias)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	voices := []map[string]any{}
	for _, row := range rows {
		demoState := row.DemoState
		if demoState == "ready" && speechDesignDemoExpired(row, now) {
			demoState = "expired"
		}
		facts, err := speechDesignFeeFactsFor(transaction, row.RequestID)
		if err != nil {
			return nil, "storage_unavailable", 503
		}
		voices = append(voices, map[string]any{
			"request_id":     row.RequestID,
			"voice_id":       row.VoiceID,
			"display_name":   speechDesignDisplayLabel(row.DisplayName, row.RequestID),
			"alias":          row.Alias,
			"upstream_id":    row.UpstreamID,
			"provider_model": row.ProviderModel,
			"state":          row.State,
			"demo_state":     demoState,
			"fee_status":     feeStatusForRow(transaction, row, now),
			"fee_source":     facts.Source,
			"fee_micro_usd":  nullableEntries(facts.Entries, facts.Fee),
			"created_at":     row.CreatedAt,
			"selected":       false,
		})
	}
	selection := map[string]any{"valid": false}
	if selectedID, found, err := speechDesignSelectedRequest(transaction, tenantID, principal.ID, alias); err != nil {
		return nil, "storage_unavailable", 503
	} else if found {
		selectedRow, err := speechDesignByID(transaction, selectedID)
		if err != nil {
			return nil, "storage_unavailable", 503
		}
		validReason, err := speechDesignVoiceAvailable(transaction, selectedRow, tenantID, principal.ID, alias, keyID)
		if err != nil {
			return nil, "storage_unavailable", 503
		}
		selection = map[string]any{
			"request_id":   selectedRow.RequestID,
			"voice_id":     selectedRow.VoiceID,
			"display_name": speechDesignDisplayLabel(selectedRow.DisplayName, selectedRow.RequestID),
			"state":        selectedRow.State,
			"valid":        validReason == "",
			"reason":       selectionReason(validReason),
		}
		for index := range voices {
			if voices[index]["request_id"] == selectedRow.RequestID {
				voices[index]["selected"] = true
			}
		}
	}
	return map[string]any{
		"can_design": reason == "",
		"reason":     reason,
		"voices":     voices,
		"selection":  selection,
	}, "", 200
}

func selectionReason(reason string) any {
	if reason == "" {
		return nil
	}
	return reason
}

func feeStatusForRow(transaction *sql.Tx, row speechDesignRow, now time.Time) string {
	projection, ok := speechDesignProjection(transaction, row, now, false)
	if !ok {
		return "unknown"
	}
	status, _ := projection["fee_status"].(string)
	return status
}

// speechDesignDemoBytes reads the stored trial; callers decide expiry first.
func speechDesignDemoBytes(source videoQueryer, requestID string) ([]byte, string, error) {
	var data []byte
	var state string
	err := source.QueryRow("SELECT demo_audio,demo_state FROM speech_designs WHERE request_id=?", requestID).Scan(&data, &state)
	return data, state, err
}

func expireSpeechDesignDemos(db *sql.DB, now time.Time) (int64, error) {
	result, err := db.Exec("UPDATE speech_designs SET demo_audio=NULL,demo_state='expired' WHERE demo_state='ready' AND demo_retained_until IS NOT NULL AND julianday(demo_retained_until)<=julianday(?)", now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func expireSpeechDesignDemoAt(db *sql.DB, requestID string) {
	_, _ = db.Exec("UPDATE speech_designs SET demo_audio=NULL,demo_state='expired' WHERE request_id=? AND demo_state='ready'", requestID)
}

func speechDesignDemoExpired(row speechDesignRow, now time.Time) bool {
	if row.DemoState != "ready" || row.DemoRetainedUntil == nil {
		return row.DemoState == "expired"
	}
	retained, err := time.Parse(time.RFC3339Nano, *row.DemoRetainedUntil)
	return err == nil && !now.Before(retained)
}

// loadSpeechDesignDemo applies the request-ledger visibility rule, then the
// retention boundary, then reads the product's own bytes. Denials are not_found
// across tenants.
func (server *Server) loadSpeechDesignDemo(principal Principal, requestID string) (speechDesignRow, []byte, string, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return speechDesignRow{}, nil, "", "storage_unavailable", 503
	}
	defer transaction.Rollback()
	if _, code, status := speechVisibleTenant(transaction, principal, requestID); code != "" {
		return speechDesignRow{}, nil, "", code, status
	}
	row, err := speechDesignByID(transaction, requestID)
	if err != nil {
		return speechDesignRow{}, nil, "not_found", "", 404
	}
	now := server.Store.now()
	if speechDesignDemoExpired(row, now) {
		transaction.Rollback()
		expireSpeechDesignDemoAt(server.Store.DB, requestID)
		return row, nil, "", "speech_audio_expired", 410
	}
	if row.DemoState != "ready" {
		return row, nil, "", "speech_audio_unavailable", 409
	}
	data, state, err := speechDesignDemoBytes(transaction, requestID)
	if err != nil || state != "ready" || len(data) == 0 {
		return row, nil, "", "speech_audio_unavailable", 409
	}
	return row, data, row.DemoFormat, "", 200
}

// beginSpeechDesignDeletion claims the one delete attempt for this operation id.
func beginSpeechDesignDeletion(transaction *sql.Tx, requestID, operation string, now time.Time) (bool, error) {
	nowText := now.UTC().Format(time.RFC3339Nano)
	updated, err := transaction.Exec("UPDATE speech_designs SET state='deleting',delete_operation=?,delete_attempts=delete_attempts+1,delete_error_code='',state_changed_at=?,updated_at=? WHERE request_id=? AND state IN('ready','delete_failed','delete_unknown')", operation, nowText, nowText, requestID)
	if err != nil {
		return false, err
	}
	rows, err := updated.RowsAffected()
	if err != nil {
		return false, err
	}
	return rows == 1, nil
}

// settleSpeechDesignDeletion stores the delete verdict. A definite success or
// an unknown delete invalidates the creator's current selection in the same
// transaction, because neither state may be used for synthesis.
func (server *Server) settleSpeechDesignDeletion(requestID, state, errorCode string, now time.Time) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		server.storageFailure()
		return
	}
	defer transaction.Rollback()
	nowText := now.UTC().Format(time.RFC3339Nano)
	var deleted any
	if state == "deleted" {
		deleted = nowText
	}
	if _, err := transaction.Exec("UPDATE speech_designs SET state=?,delete_error_code=?,deleted_at=?,state_changed_at=?,updated_at=? WHERE request_id=? AND state='deleting'", state, errorCode, deleted, nowText, nowText, requestID); err != nil {
		server.storageFailure()
		return
	}
	if state == "deleted" || state == "delete_unknown" {
		if _, err := transaction.Exec("DELETE FROM speech_design_selections WHERE request_id=?", requestID); err != nil {
			server.storageFailure()
			return
		}
	}
	if transaction.Commit() != nil {
		server.storageFailure()
	}
}

// recordSpeechDesignCheck stores one read-only reconciliation observation.
func (server *Server) recordSpeechDesignCheck(requestID, state, errorCode string) {
	now := server.Store.now().UTC().Format(time.RFC3339Nano)
	_, err := server.Store.DB.Exec("UPDATE speech_designs SET reconcile_state=?,reconciled_at=?,reconcile_error=?,updated_at=? WHERE request_id=?", state, now, errorCode, now, requestID)
	if err != nil {
		server.storageFailure()
	}
}

// settleSpeechDesignCheckListed confirms the voice exists and makes it usable.
// The trial remains unavailable and a configured voice price is written as its
// own entry; the preview-character fee stays pending because the receipt was
// never observed.
func (server *Server) settleSpeechDesignCheckListed(requestID string, now time.Time) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		server.storageFailure()
		return
	}
	defer transaction.Rollback()
	row, err := speechDesignByID(transaction, requestID)
	if err != nil {
		server.storageFailure()
		return
	}
	nowText := now.UTC().Format(time.RFC3339Nano)
	updated, err := transaction.Exec("UPDATE speech_designs SET state='ready',error_code='',demo_state='unavailable',demo_error='speech_design_demo_unavailable',state_changed_at=?,updated_at=? WHERE request_id=? AND state='creation_unknown'", nowText, nowText, requestID)
	if err != nil {
		server.storageFailure()
		return
	}
	if rows, rowsErr := updated.RowsAffected(); rowsErr != nil || rows == 0 {
		return
	}
	if _, err := transaction.Exec("UPDATE requests SET state='success',error_code='',usage_unit='characters',usage_characters=NULL,attempts_complete=1 WHERE id=? AND state='submit_unknown'", requestID); err != nil {
		server.storageFailure()
		return
	}
	if row.VoicePrice != nil {
		var period string
		if transaction.QueryRow("SELECT period FROM admissions WHERE request_id=?", requestID).Scan(&period) != nil {
			server.storageFailure()
			return
		}
		if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters) VALUES(?,?,1,1,?,0,0,0,?,?,?,0)", randomSecret(16), requestID, period, *row.VoicePrice, speechDesignVoiceFeeReason, "configured_voice_price"); err != nil {
			server.storageFailure()
			return
		}
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=1,fee_reserved=0,revision=revision+1 WHERE request_id=?", requestID); err != nil {
		server.storageFailure()
		return
	}
	if transaction.Commit() != nil {
		server.storageFailure()
	}
}

// selectSpeechDesign is the explicit, free selection use case in storage. It
// writes at most one row per creator+model and never touches the provider, a
// request row or a charge entry.
func (server *Server) selectSpeechDesign(principal Principal, tenantID, keyID, requestID string, now time.Time) (map[string]any, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	role, err := scopedRole(transaction, principal, tenantID)
	if err != nil {
		return nil, "not_found", 404
	}
	if !speechDesignCreationRole(role) {
		return nil, "forbidden", 403
	}
	row, err := speechDesignByID(transaction, requestID)
	if err != nil || row.TenantID != tenantID || row.CreatedBy != principal.ID {
		return nil, "not_found", 404
	}
	exists, usable := consoleKeyAccess(transaction, principal, tenantID, keyID, now)
	if !exists || !usable {
		return nil, "unauthorized", 401
	}
	if row.Alias == "" {
		return nil, "not_found", 404
	}
	if !speechDesignUsable(row.State) {
		return nil, "voice_unavailable", 409
	}
	// Reuse the synthesis availability chain without the selection requirement:
	// the operation is exactly "make this candidate the current selection".
	if code := speechDesignCandidateEntry(transaction, row, keyID); code != "" {
		return nil, code, speechDesignStatusForCode(code)
	}
	current, found, err := speechDesignSelectedRequest(transaction, tenantID, principal.ID, row.Alias)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	if found && current == row.RequestID {
		projection, ok := speechDesignProjection(transaction, row, now, true)
		if !ok {
			return nil, "storage_unavailable", 503
		}
		return projection, "", 200
	}
	nowText := now.UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("INSERT INTO speech_design_selections(tenant_id,created_by,alias,request_id,selected_at,selected_by) VALUES(?,?,?,?,?,?) ON CONFLICT(tenant_id,created_by,alias) DO UPDATE SET request_id=excluded.request_id,selected_at=excluded.selected_at,selected_by=excluded.selected_by", tenantID, principal.ID, row.Alias, row.RequestID, nowText, principal.ID); err != nil {
		return nil, "storage_unavailable", 503
	}
	if auditIdentity(transaction, principal.ID, tenantID, "speech_design.selected", row.RequestID) != nil {
		return nil, "storage_unavailable", 503
	}
	if transaction.Commit() != nil {
		return nil, "storage_unavailable", 503
	}
	projection, err := server.speechDesignReadProjection(requestID)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	return projection, "", 200
}

// speechDesignCandidateEntry validates the model/capability/candidate/binding
// chain for one existing design row, excluding the selection requirement. It is
// shared by the selection operation and the available-candidate catalogue.
func speechDesignCandidateEntry(transaction *sql.Tx, row speechDesignRow, keyID string) string {
	var enabled int
	var kind string
	if err := transaction.QueryRow("SELECT enabled,kind FROM models WHERE alias=?", row.Alias).Scan(&enabled, &kind); err != nil {
		return "model_unavailable"
	}
	if kind != endpointSpeech || enabled != 1 {
		return "model_unavailable"
	}
	var profileEnabled int
	if err := transaction.QueryRow("SELECT enabled FROM speech_design_profiles WHERE alias=?", row.Alias).Scan(&profileEnabled); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "speech_design_disabled"
		}
		return "storage_unavailable"
	}
	if profileEnabled != 1 {
		return "speech_design_disabled"
	}
	var candidate int
	if err := transaction.QueryRow("SELECT count(*) FROM speech_design_candidates WHERE alias=? AND upstream_id=? AND enabled=1", row.Alias, row.UpstreamID).Scan(&candidate); err != nil {
		return "storage_unavailable"
	}
	if candidate == 0 {
		return "voice_upstream_unavailable"
	}
	var route int
	if err := transaction.QueryRow("SELECT count(*) FROM route_candidates WHERE alias=? AND upstream_id=? AND enabled=1", row.Alias, row.UpstreamID).Scan(&route); err != nil {
		return "storage_unavailable"
	}
	if route == 0 {
		return "voice_upstream_unavailable"
	}
	var upstreamEnabled, tokenLength int
	if err := transaction.QueryRow("SELECT enabled,length(token) FROM upstream WHERE id=?", row.UpstreamID).Scan(&upstreamEnabled, &tokenLength); err != nil {
		return "voice_upstream_unavailable"
	}
	if upstreamEnabled != 1 || tokenLength == 0 {
		return "voice_upstream_unavailable"
	}
	var granted int
	if err := transaction.QueryRow("SELECT count(*) FROM "+modelGrantJoin+" WHERE k.key_id=? AND k.alias=?", keyID, row.Alias).Scan(&granted); err != nil {
		return "storage_unavailable"
	}
	if granted == 0 {
		return "model_forbidden"
	}
	return ""
}

// recoverSpeechDesigns is the restart step (design §5.3). accepted work becomes
// failed(interrupted) and releases its admission; generating work has an
// unknown provider outcome and becomes creation_unknown; previewing work did
// receive a receipt, so it settles success with an unavailable trial; deleting
// becomes delete_unknown and invalidates the selection. Nothing is retried
// automatically.
func (store *Store) recoverSpeechDesigns() error {
	transaction, err := store.DB.Begin()
	if err != nil {
		return err
	}
	defer transaction.Rollback()
	nowText := store.now().UTC().Format(time.RFC3339Nano)
	if _, err := transaction.Exec("UPDATE speech_designs SET state='failed',error_code='speech_design_interrupted',prompt_encrypted=NULL,preview_encrypted=NULL,state_changed_at=?,updated_at=? WHERE state='accepted'", nowText, nowText); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE requests SET state='canceled',error_code='speech_design_interrupted',attempts_complete=1 WHERE id IN (SELECT request_id FROM speech_designs WHERE state='failed' AND error_code='speech_design_interrupted')"); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=0,fee_reserved=0,revision=revision+1 WHERE request_id IN (SELECT request_id FROM speech_designs WHERE state='failed' AND error_code='speech_design_interrupted')"); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE speech_designs SET state='creation_unknown',error_code='speech_design_creation_unknown',prompt_encrypted=NULL,preview_encrypted=NULL,state_changed_at=?,updated_at=? WHERE state='generating'", nowText, nowText); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE requests SET state='submit_unknown',error_code='speech_design_creation_unknown',attempts_complete=1 WHERE id IN (SELECT request_id FROM speech_designs WHERE state='creation_unknown')"); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=1,fee_reserved=0,revision=revision+1 WHERE request_id IN (SELECT request_id FROM speech_designs WHERE state='creation_unknown')"); err != nil {
		return err
	}
	// A previewing row already has the provider receipt. Read it in one loop so
	// the known character receipt and the configured voice price are charged and
	// the pending marker only survives when the character receipt was absent.
	rows, err := transaction.Query("SELECT request_id FROM speech_designs WHERE state='previewing'")
	if err != nil {
		return err
	}
	previewIDs := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		previewIDs = append(previewIDs, id)
	}
	rows.Close()
	for _, id := range previewIDs {
		record, err := speechDesignByID(transaction, id)
		if err != nil {
			return err
		}
		if _, err := transaction.Exec("UPDATE speech_designs SET state='ready',error_code='',demo_state='unavailable',demo_error='speech_design_interrupted',prompt_encrypted=NULL,preview_encrypted=NULL,state_changed_at=?,updated_at=? WHERE request_id=? AND state='previewing'", nowText, nowText, id); err != nil {
			return err
		}
		if _, err := transaction.Exec("UPDATE requests SET state='success',error_code='',usage_unit='characters',usage_characters=?,attempts_complete=1 WHERE id=? AND state IN('started','process_interrupted')", usageValue(record.UsageCharacters), id); err != nil {
			return err
		}
		costRate, feeRate, err := speechAdmissionRates(transaction, id)
		if err != nil {
			return err
		}
		plan, err := speechDesignChargesFor(record.UsageCharacters, record.VoicePrice, costRate, feeRate)
		if err != nil {
			return err
		}
		if len(plan.Charges) > 0 {
			var period string
			if transaction.QueryRow("SELECT period FROM admissions WHERE request_id=?", id).Scan(&period) != nil {
				return errors.New("admission missing during recovery")
			}
			for _, charge := range plan.Charges {
				if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters) VALUES(?,?,?,1,?,0,0,?,?,?,?,?)", randomSecret(16), id, charge.Ordinal, period, charge.Cost, charge.Fee, charge.Reason, charge.Evidence, charge.Characters); err != nil {
					return err
				}
			}
		}
		if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=?,fee_reserved=0,revision=revision+1 WHERE request_id=?", plan.Pending, id); err != nil {
			return err
		}
	}
	if _, err := transaction.Exec("UPDATE speech_designs SET state='delete_unknown',error_code='speech_design_delete_unknown',prompt_encrypted=NULL,preview_encrypted=NULL,state_changed_at=?,updated_at=? WHERE state='deleting'", nowText, nowText); err != nil {
		return err
	}
	if _, err := transaction.Exec("DELETE FROM speech_design_selections WHERE request_id IN (SELECT request_id FROM speech_designs WHERE state='delete_unknown')"); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE speech_designs SET prompt_encrypted=NULL,preview_encrypted=NULL WHERE state IN('failed','creation_unknown','ready','delete_failed','delete_unknown','deleted')"); err != nil {
		return err
	}
	return transaction.Commit()
}

// speechDesignCharge is one planned charge entry for a design success. Storage
// writes it verbatim; the accounting owner alone decides ordinal/amounts/理由.
type speechDesignChargePlan struct {
	Charges []speechDesignChargeEntry
	Pending int
}

type speechDesignChargeEntry struct {
	Ordinal    int
	Cost       int64
	Fee        int64
	Characters int64
	Reason     string
	Evidence   string
}

// enrichSpeechDesignRows adds the design projection and operation-type
// discriminator to ledger rows, and marks synthesis rows that used a design
// voice. It runs after the clone enricher; display name, description, preview
// text and the BLOB are deliberately not projected. Both the create-row
// projection and the synthesis identifier mapping belong to this capability's
// storage, so the shared ledger projection composes this enricher without
// interpreting design rows (architecture review: saas_responsibilities).
func enrichSpeechDesignRows(transaction *sql.Tx, values []map[string]any, now time.Time) error {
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
	rows, err := transaction.Query("SELECT request_id,voice_id,demo_state,demo_retained_until,demo_format,provider_model,state,preview_characters FROM speech_designs WHERE request_id IN ("+placeholders+")", arguments...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, voiceID, demoState, format, providerModel, state string
		var previewCharacters int64
		var retained sql.NullString
		if err := rows.Scan(&id, &voiceID, &demoState, &retained, &format, &providerModel, &state, &previewCharacters); err != nil {
			rows.Close()
			return err
		}
		value := index[id]
		if value == nil {
			continue
		}
		if demoState == "ready" && retained.Valid {
			if parsed, parseErr := time.Parse(time.RFC3339Nano, retained.String); parseErr == nil && !now.Before(parsed) {
				demoState = "expired"
			}
		}
		value["operation_type"] = "speech_design_create"
		value["voice_source"] = "designed"
		value["voice_id"] = nullableStringValue(voiceID)
		value["design_state"] = state
		value["preview_characters"] = previewCharacters
		value["demo_state"] = demoState
		value["demo_format"] = format
		value["provider_model"] = providerModel
		if demoState == "ready" {
			value["audio_path"] = "speech/designs/" + id + "/trial"
			value["audio_state"] = "ready"
			value["audio_bytes"] = 0
		}
		if retained.Valid {
			value["demo_retained_until"] = retained.String
		} else {
			value["demo_retained_until"] = nil
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	// Synthesis rows whose voice id matches a design candidate are classified
	// here, next to the identifier mapping this capability owns. The shared
	// projection has already supplied each synthesis row's voice id; this
	// enricher only maps it against its own candidates. The clone enricher runs
	// first; a design id can never also be a clone id because the collision rule
	// refuses to bind a duplicate.
	voiceIDs := make([]string, 0, len(values))
	for _, value := range values {
		if value["operation_type"] != "speech_synthesis" {
			continue
		}
		if voiceID, _ := value["voice_id"].(string); voiceID != "" {
			voiceIDs = append(voiceIDs, voiceID)
		}
	}
	if len(voiceIDs) == 0 {
		return nil
	}
	voicePlaceholders := strings.TrimSuffix(strings.Repeat("?,", len(voiceIDs)), ",")
	voiceArguments := make([]any, len(voiceIDs))
	for position, voiceID := range voiceIDs {
		voiceArguments[position] = voiceID
	}
	rows, err = transaction.Query("SELECT voice_id FROM speech_designs WHERE voice_id IN ("+voicePlaceholders+")", voiceArguments...)
	if err != nil {
		return err
	}
	designed := map[string]bool{}
	for rows.Next() {
		var voiceID string
		if err := rows.Scan(&voiceID); err != nil {
			rows.Close()
			return err
		}
		designed[voiceID] = true
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, value := range values {
		if value["operation_type"] != "speech_synthesis" {
			continue
		}
		if voiceID, _ := value["voice_id"].(string); designed[voiceID] {
			value["voice_source"] = "designed"
		}
	}
	return nil
}

// speechDesignDemoSHA is the lowercase digest of the stored trial bytes.
func speechDesignDemoSHA(data []byte) string {
	sum := sha256.Sum256(data)
	return encodeHex(sum[:])
}
