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

// The single owning storage module for the speech capability's state and
// accounting rows. Every runtime SQL statement against them lives here:
// speech_syntheses and speech_reconciliations, the effective character price,
// the request_prices rate snapshot, the charge_entries read and the request
// lifecycle fields settlement needs. The shared admission row and the
// key-scoped generation_operations idempotency record belong to accounting.go
// and are reused, not duplicated. This module also owns the operation-level
// atomic sequences (admitSpeechSynthesis, settleSpeechSynthesis,
// reconcileSpeechSynthesis, loadSpeechAudio): the application use case in
// speech_lifecycle.go only orders authorization, the provider call and the
// returned outcome, so settlement is one storage operation rather than a
// hand-assembled pipeline (architecture review: saas_responsibilities,
// gateway_request_lifecycle). Transport only decodes/maps (speech_api.go), the
// accounting module owns the character reserve/settle rules and projection
// (speech_accounting.go, no SQL), the policy owns the frozen rules
// (speech_policy.go) and speech_schema.go owns the schema 8 step.

// errSettlementLost reports that a guarded settlement found the request
// already outside 'started'. The caller discards its own result: another
// terminal path (stop, success or failure) already won, and a request must have
// exactly one terminal state and at most one charge entry.
var errSettlementLost = errors.New("speech_settlement_lost")

// speechPriceFor resolves the effective character price for the deterministic
// candidate. Both character rates must be non-null and in range, and the price
// must be effective; otherwise the request is rejected before the provider is
// called. The stored-row check reuses the publish rule from speech_policy.go.
// speechStoredCharacterRates adapts the nullable stored columns to the same
// rule speechCharacterRatesValid enforces at publish time.
func speechStoredCharacterRates(cost, tenant sql.NullInt64) bool {
	if !cost.Valid || !tenant.Valid {
		return false
	}
	costValue, tenantValue := cost.Int64, tenant.Int64
	return speechCharacterRatesValid(&costValue, &tenantValue)
}

// speechAdmissionFacts is the fact set one admission transaction reads before
// the pure speech admission rule runs. Stage records which read failed so the
// decision can still report the same public code the sequential reads did.
type speechAdmissionFacts struct {
	RoleOK               bool
	KeyExists            bool
	KeyUsable            bool
	ModelFound           bool
	ModelEnabled         bool
	ModelKind            string
	Granted              int
	CandidateFound       bool
	CandidateUpstreamID  int64
	CandidateRemoteModel string
	Stage                string
}

// readSpeechCandidate returns the deterministic speech upstream for an alias:
// enabled model, enabled candidate, enabled upstream, non-empty credential,
// ordered by priority DESC, weight DESC, upstream_id ASC. There is no
// cross-upstream fallback (decision D-2).
func readSpeechCandidate(transaction *sql.Tx, alias string) (int64, string, bool, error) {
	var upstreamID int64
	var remoteModel string
	err := transaction.QueryRow(`SELECT c.upstream_id,c.remote_model FROM route_candidates c JOIN models m ON m.alias=c.alias JOIN upstream u ON u.id=c.upstream_id WHERE c.alias=? AND m.enabled=1 AND c.enabled=1 AND u.enabled=1 AND length(u.token)>0 ORDER BY c.priority DESC,c.weight DESC,c.upstream_id ASC LIMIT 1`, alias).Scan(&upstreamID, &remoteModel)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	return upstreamID, remoteModel, true, nil
}

// readSpeechAdmissionFacts loads the authorization chain and deterministic
// candidate on the caller's admission transaction. The caller passes these
// facts to speechAdmissionDecision; storage never decides and policy never
// queries.
func readSpeechAdmissionFacts(transaction *sql.Tx, principal Principal, tenantID, keyID, alias string, now time.Time) speechAdmissionFacts {
	facts := speechAdmissionFacts{}
	if _, err := scopedRole(transaction, principal, tenantID); err != nil {
		return facts
	}
	facts.RoleOK = true
	exists, usable := consoleKeyAccess(transaction, principal, tenantID, keyID, now)
	facts.KeyExists, facts.KeyUsable = exists, usable
	var enabled bool
	var kind string
	if err := transaction.QueryRow("SELECT enabled,kind FROM models WHERE alias=?", alias).Scan(&enabled, &kind); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			facts.Stage = "model"
		}
		return facts
	}
	facts.ModelFound, facts.ModelEnabled, facts.ModelKind = true, enabled, kind
	if kind != endpointSpeech || !enabled {
		return facts
	}
	var granted int
	if err := transaction.QueryRow("SELECT count(*) FROM "+modelGrantJoin+" WHERE k.key_id=? AND k.alias=?", keyID, alias).Scan(&granted); err != nil {
		facts.Stage = "grant"
		return facts
	}
	facts.Granted = granted
	if granted == 0 {
		return facts
	}
	upstreamID, remoteModel, ok, err := readSpeechCandidate(transaction, alias)
	if err != nil {
		facts.Stage = "candidate"
		return facts
	}
	facts.CandidateFound, facts.CandidateUpstreamID, facts.CandidateRemoteModel = ok, upstreamID, remoteModel
	return facts
}

// speechAuthorizedModel is the storage adapter used by the sync and async
// admission paths: read the facts on the caller's transaction, then apply the
// pure decision rule.
func speechAuthorizedModel(transaction *sql.Tx, principal Principal, tenantID, keyID, alias string, now time.Time) (int64, string, string, bool) {
	return speechAdmissionDecision(readSpeechAdmissionFacts(transaction, principal, tenantID, keyID, alias, now))
}

// speechCallableModels is the set form of the speech grant predicate
// speechAdmissionDecision confirms: the enabled speech aliases a key may use
// right now. It lives with the speech storage operations (not in the keys
// adapter) so the console projection and admission share one grant join.
func speechCallableModels(transaction *sql.Tx, keyID string) ([]string, error) {
	return stringList(transaction, "SELECT m.alias FROM models m JOIN "+modelGrantJoin+" WHERE k.key_id=? AND m.alias=k.alias AND m.enabled=1 AND m.kind=? ORDER BY m.alias", keyID, endpointSpeech)
}

func speechPriceFor(transaction *sql.Tx, alias string, upstreamID int64, now time.Time) (speechPrice, bool, error) {
	var price speechPrice
	var cost, tenant sql.NullInt64
	err := transaction.QueryRow(`SELECT p.id,p.upstream_id,p.cost_characters,p.tenant_characters FROM prices p JOIN upstream u ON u.id=p.upstream_id JOIN route_candidates c ON c.alias=p.alias AND c.upstream_id=p.upstream_id WHERE p.alias=? AND p.upstream_id=? AND p.upstream_execution=u.execution_revision AND p.candidate_execution=c.execution_revision AND julianday(p.effective)<=julianday(?) ORDER BY julianday(p.effective) DESC,p.id DESC LIMIT 1`, alias, upstreamID, now.UTC().Format(time.RFC3339Nano)).Scan(&price.ID, &price.Upstream, &cost, &tenant)
	if errors.Is(err, sql.ErrNoRows) {
		return price, false, nil
	}
	if err != nil {
		return price, false, err
	}
	if !speechStoredCharacterRates(cost, tenant) {
		return price, false, nil
	}
	price.CostRate, price.TenantRate = cost.Int64, tenant.Int64
	return price, true, nil
}

// insertSpeechPrice snapshots the admitted request's character rates. The
// admission row itself is written by the shared admission gate in accounting.go
// (admitReservation); this function owns only the speech-specific rate row.
func insertSpeechPrice(transaction *sql.Tx, requestID string, price speechPrice) error {
	_, err := transaction.Exec("INSERT INTO request_prices(request_id,upstream_id,price_id,cost_input,cost_output,tenant_input,tenant_output,max_input,max_output,cost_characters,tenant_characters) VALUES(?,?,?,0,0,0,0,0,0,?,?)", requestID, price.Upstream, price.ID, price.CostRate, price.TenantRate)
	return err
}

// speechAdmissionRates reads the character rates snapshotted for one request.
// The accounting owner turns them into confirmed amounts.
func speechAdmissionRates(transaction *sql.Tx, requestID string) (int64, int64, error) {
	var costRate, feeRate int64
	err := transaction.QueryRow("SELECT coalesce(cost_characters,0),coalesce(tenant_characters,0) FROM request_prices WHERE request_id=? ORDER BY upstream_id LIMIT 1", requestID).Scan(&costRate, &feeRate)
	return costRate, feeRate, err
}

// speechReconciliationRevision reads the current operator-reconciliation
// revision for a request; the API compares it to expected_revision.
func speechReconciliationRevision(transaction *sql.Tx, requestID string) (int64, error) {
	var revision int64
	err := transaction.QueryRow("SELECT coalesce(max(revision),0) FROM speech_reconciliations WHERE request_id=?", requestID).Scan(&revision)
	return revision, err
}

// speechChargeAmounts returns the confirmed charge entry amounts for one
// request, or nils when no entry exists (unknown usage).
func speechChargeAmounts(transaction *sql.Tx, requestID string) (*int64, *int64, error) {
	var cost, fee, count int64
	if err := transaction.QueryRow("SELECT coalesce(sum(cost),0),coalesce(sum(fee),0),count(*) FROM charge_entries WHERE request_id=?", requestID).Scan(&cost, &fee, &count); err != nil {
		return nil, nil, err
	}
	if count == 0 {
		return nil, nil, nil
	}
	return &cost, &fee, nil
}

// speechSynthesisRow is one generation's stored facts. The audio BLOB is only
// loaded by speechAudioBytes.
type speechSynthesisRow struct {
	RequestID        string
	TenantID         string
	CreatedBy        string
	Alias            string
	UpstreamID       int64
	VoiceID          string
	VoiceName        string
	Params           string
	TextCharacters   int64
	AudioFormat      string
	AudioBytes       int64
	AudioSHA256      string
	AudioState       string
	UsageCharacters  *int64
	ProviderTraceID  string
	ProviderCode     string
	ProviderMessage  string
	CreatedAt        string
	CompletedAt      *string
	RetainedUntil    *string
	ConfirmedChars   int64
	RequestUsageUnit string
}

const speechSynthesisColumns = "request_id,tenant_id,created_by,alias,upstream_id,voice_id,voice_name,params,text_characters,audio_format,audio_bytes,audio_sha256,audio_state,usage_characters,provider_trace_id,provider_code,provider_message,created_at,completed_at,retained_until"

// startCharacterRequest writes the shared character-metred requests row
// (usage_unit=characters, stable model identity snapshot) inside the caller's
// admission transaction. Both the synchronous and the background speech entries
// call it, so the request lifecycle fields are defined once.
func startCharacterRequest(transaction *sql.Tx, store *Store, record Record, stream bool) error {
	modelID, displayName, err := modelIdentityForAlias(contextWithoutCancel(), transaction, record.Alias)
	if err != nil {
		return err
	}
	var configRevision, modelRevision int64
	if transaction.QueryRow("SELECT config_revision FROM meta").Scan(&configRevision) != nil {
		return errors.New("storage_unavailable")
	}
	if transaction.QueryRow("SELECT revision FROM models WHERE alias=?", record.Alias).Scan(&modelRevision) != nil {
		return errors.New("storage_unavailable")
	}
	streamValue := 0
	if stream {
		streamValue = 1
	}
	_, err = transaction.Exec("INSERT INTO requests(id,time,key_id,alias,model,stream,revision,state,error_code,evidence_version,config_revision,model_revision,model_id,model_display_name,usage_unit) VALUES(?,?,?,?,?,?,?,'started','',2,?,?,?,?,'characters')", record.ID, record.Time, record.KeyID, record.Alias, record.Model, streamValue, modelRevision, configRevision, modelRevision, nullableText(modelID), nullableText(displayName))
	return err
}

// startSpeechRequest writes the characteristic speech row after the shared
// character request row.
func startSpeechRequest(transaction *sql.Tx, store *Store, record Record, row speechSynthesisRow, stream bool) error {
	if err := startCharacterRequest(transaction, store, record, stream); err != nil {
		return err
	}
	_, err := transaction.Exec("INSERT INTO speech_syntheses("+speechSynthesisColumns+") VALUES(?,?,?,?,?,?,?,?,?,?,0,'','none',NULL,'','','',?,NULL,NULL)", row.RequestID, row.TenantID, row.CreatedBy, row.Alias, row.UpstreamID, row.VoiceID, row.VoiceName, row.Params, row.TextCharacters, row.AudioFormat, row.CreatedAt)
	return err
}

// speechRequestState reads the request lifecycle fields the speech flow needs
// (settlement revision and current state) so the API never queries them
// directly.
func speechRequestState(transaction *sql.Tx, requestID string) (string, int64, error) {
	var state string
	var revision int64
	err := transaction.QueryRow("SELECT state,model_revision FROM requests WHERE id=?", requestID).Scan(&state, &revision)
	return state, revision, err
}

// speechSynthesisByID loads one generation without its BLOB.
func speechSynthesisByID(queryer videoQueryer, requestID string) (speechSynthesisRow, error) {
	var row speechSynthesisRow
	var usage, confirmed sql.NullInt64
	var completed, retained sql.NullString
	err := queryer.QueryRow("SELECT s.request_id,s.tenant_id,s.created_by,s.alias,s.upstream_id,s.voice_id,s.voice_name,s.params,s.text_characters,s.audio_format,s.audio_bytes,s.audio_sha256,s.audio_state,s.usage_characters,s.provider_trace_id,s.provider_code,s.provider_message,s.created_at,s.completed_at,s.retained_until,coalesce((SELECT sum(e.characters) FROM charge_entries e WHERE e.request_id=s.request_id),0),r.usage_unit FROM speech_syntheses s JOIN requests r ON r.id=s.request_id WHERE s.request_id=?", requestID).Scan(&row.RequestID, &row.TenantID, &row.CreatedBy, &row.Alias, &row.UpstreamID, &row.VoiceID, &row.VoiceName, &row.Params, &row.TextCharacters, &row.AudioFormat, &row.AudioBytes, &row.AudioSHA256, &row.AudioState, &usage, &row.ProviderTraceID, &row.ProviderCode, &row.ProviderMessage, &row.CreatedAt, &completed, &retained, &confirmed, &row.RequestUsageUnit)
	if usage.Valid {
		row.UsageCharacters = &usage.Int64
	}
	row.ConfirmedChars = confirmed.Int64
	if completed.Valid {
		row.CompletedAt = &completed.String
	}
	if retained.Valid {
		row.RetainedUntil = &retained.String
	}
	return row, err
}

// writeSpeechSuccess records a successful generation: request success, audio
// BLOB, character usage, the charge entry and the released admission, all in
// the caller's settlement transaction. A nil usage means the provider did not
// report characters; the request stays success with pending=1 and no charge
// entry (design §5). The settlement operation reads the snapshotted rates and
// applies the one character-amount rule from speech_accounting.go here, so the
// money-affecting write is not split across lifecycle and storage.
func writeSpeechSuccess(transaction *sql.Tx, requestID, providerModel string, revision, upstreamStatus, durationMS int64, result speechSynthesisResult, now time.Time, retention time.Duration) error {
	nowText := now.UTC().Format(time.RFC3339Nano)
	retained := now.Add(retention).UTC().Format(time.RFC3339Nano)
	var characters any
	if result.UsageCharacters != nil {
		characters = *result.UsageCharacters
	}
	// The settlement guard makes the terminal state unique: a concurrent stop
	// or a repeated settlement that already left 'started' wins, and this path
	// writes no BLOB, no charge entry and no admission release.
	settled, err := transaction.Exec("UPDATE requests SET state='success',error_code='',model=?,revision=?,upstream_status=?,duration_ms=?,usage_unit='characters',usage_characters=?,successful_upstream_id=(SELECT upstream_id FROM speech_syntheses WHERE request_id=?),committed_at=?,attempts_complete=1 WHERE id=? AND state='started'", providerModel, revision, upstreamStatus, durationMS, characters, requestID, nowText, requestID)
	if err != nil {
		return err
	}
	if rows, err := settled.RowsAffected(); err != nil || rows == 0 {
		return errSettlementLost
	}
	sum := sha256.Sum256(result.Audio)
	hash := hex.EncodeToString(sum[:])
	audioFormat := result.AudioFormat
	if audioFormat == "" {
		audioFormat = "mp3"
	}
	if result.UsageCharacters == nil {
		if _, err := transaction.Exec("UPDATE speech_syntheses SET audio=?,audio_format=?,audio_bytes=?,audio_sha256=?,audio_state='ready',usage_characters=NULL,provider_trace_id=?,provider_code='',provider_message='',completed_at=?,retained_until=? WHERE request_id=?", result.Audio, audioFormat, len(result.Audio), hash, sanitizeProviderMessage(result.TraceID), nowText, retained, requestID); err != nil {
			return err
		}
		_, err := transaction.Exec("UPDATE admissions SET running=0,pending=1,revision=revision+1 WHERE request_id=?", requestID)
		return err
	}
	costRate, feeRate, err := speechAdmissionRates(transaction, requestID)
	if err != nil {
		return errors.New("storage_unavailable")
	}
	cost, fee, err := speechChargeAmountsFor(*result.UsageCharacters, costRate, feeRate)
	if err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE speech_syntheses SET audio=?,audio_format=?,audio_bytes=?,audio_sha256=?,audio_state='ready',usage_characters=?,provider_trace_id=?,provider_code='',provider_message='',completed_at=?,retained_until=? WHERE request_id=?", result.Audio, audioFormat, len(result.Audio), hash, *result.UsageCharacters, sanitizeProviderMessage(result.TraceID), nowText, retained, requestID); err != nil {
		return err
	}
	var period string
	if transaction.QueryRow("SELECT period FROM admissions WHERE request_id=?", requestID).Scan(&period) != nil {
		return errors.New("storage_unavailable")
	}
	if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters) VALUES(?,?,1,1,?,0,0,?,?,?,?,?)", randomSecret(16), requestID, period, cost, fee, "speech", "provider_usage_characters", *result.UsageCharacters); err != nil {
		return err
	}
	_, err = transaction.Exec("UPDATE admissions SET running=0,pending=0,fee_reserved=0,revision=revision+1 WHERE request_id=?", requestID)
	return err
}

// writeSpeechFailure records a failed generation: request failed, no audio,
// no charge entry and a released admission. A failure after the streamed body
// was established keeps the unknown fee pending (pending=1) because the
// provider may already have produced billable characters; a failure before any
// stream body (business rejection) releases it completely (design §4.3).
func writeSpeechFailure(transaction *sql.Tx, requestID, providerModel string, revision, upstreamStatus, durationMS int64, code string, billed bool, result speechSynthesisResult, now time.Time) error {
	state := "upstream_failed"
	if code == "provider_timeout" {
		state = "timeout"
	}
	nowText := now.UTC().Format(time.RFC3339Nano)
	settled, err := transaction.Exec("UPDATE requests SET state=?,error_code=?,model=?,revision=?,upstream_status=?,duration_ms=?,usage_unit='characters',usage_characters=NULL,attempts_complete=1 WHERE id=? AND state='started'", state, code, providerModel, revision, upstreamStatus, durationMS, requestID)
	if err != nil {
		return err
	}
	if rows, err := settled.RowsAffected(); err != nil || rows == 0 {
		return errSettlementLost
	}
	if _, err := transaction.Exec("UPDATE speech_syntheses SET audio=NULL,audio_state='none',provider_trace_id=?,provider_code=?,provider_message=?,completed_at=? WHERE request_id=?", sanitizeProviderMessage(result.TraceID), code, sanitizeProviderMessage(result.AudioFormat), nowText, requestID); err != nil {
		return err
	}
	pending := 0
	if billed {
		pending = 1
	}
	_, err = transaction.Exec("UPDATE admissions SET running=0,pending=?,fee_reserved=0,revision=revision+1 WHERE request_id=?", pending, requestID)
	return err
}

// speechAudioBytes reads the stored audio; callers decide expiry first.
func speechAudioBytes(queryer videoQueryer, requestID string) ([]byte, string, int64, error) {
	var data []byte
	var state string
	var size int64
	err := queryer.QueryRow("SELECT audio,audio_state,audio_bytes FROM speech_syntheses WHERE request_id=?", requestID).Scan(&data, &state, &size)
	return data, state, size, err
}

// expireSpeechAudio clears the BLOB while preserving every ledger fact. It is
// idempotent and touches only speech rows.
func expireSpeechAudio(db *sql.DB, now time.Time) (int64, error) {
	result, err := db.Exec("UPDATE speech_syntheses SET audio=NULL,audio_state='expired' WHERE audio_state='ready' AND retained_until IS NOT NULL AND julianday(retained_until)<=julianday(?)", now.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// expireSpeechAudioAt flips one read-time-expired row so the stored state
// matches the read-time decision; ledger facts are untouched.
func expireSpeechAudioAt(db *sql.DB, requestID string) {
	_, _ = db.Exec("UPDATE speech_syntheses SET audio=NULL,audio_state='expired' WHERE request_id=? AND audio_state='ready'", requestID)
}

// speechAudioExpired reports whether the retained_until boundary has passed.
func speechAudioExpired(row speechSynthesisRow, now time.Time) bool {
	if row.AudioState != "ready" || row.RetainedUntil == nil {
		return row.AudioState == "expired"
	}
	retained, err := time.Parse(time.RFC3339Nano, *row.RetainedUntil)
	return err == nil && !now.Before(retained)
}

// speechReconciliationFacts reads the admission/request facts the platform
// reconciliation gate needs: pending flag, period, tenant and request state.
func speechReconciliationFacts(transaction *sql.Tx, requestID string) (pending int64, period, tenantID, state string, err error) {
	err = transaction.QueryRow("SELECT a.pending,a.period,a.tenant_id,r.state FROM admissions a JOIN requests r ON r.id=a.request_id WHERE a.request_id=?", requestID).Scan(&pending, &period, &tenantID, &state)
	return
}

// writeSpeechReconciliation records the operator-confirmed character count for
// a success whose provider usage was unknown, then writes the caller-computed
// charge entry and releases the pending admission. The decision rules and
// amount computation live in the lifecycle and accounting owners; a
// private-voice capability's own reason code and row update come from its
// speechReconciliationOwner, never from this shared writer.
func writeSpeechReconciliation(transaction *sql.Tx, requestID string, revision, characters int64, reason, evidence, period string, cost, fee int64, async bool, owner speechReconciliationOwner, now time.Time) error {
	if _, err := transaction.Exec("INSERT INTO speech_reconciliations(request_id,revision,characters,reason,evidence,created) VALUES(?,?,?,?,?,?)", requestID, revision, characters, reason, evidence, now.UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	reasonCode := "speech_reconciliation"
	switch {
	case async:
		reasonCode = "speech_async_reconciliation"
	case owner != nil:
		reasonCode = owner.ReasonCode()
	}
	if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters) VALUES(?,?,1,?,?,0,0,?,?,?,?,?)", randomSecret(16), requestID, revision, period, cost, fee, reasonCode, evidence, characters); err != nil {
		return err
	}
	if _, err := transaction.Exec("UPDATE requests SET usage_characters=? WHERE id=?", characters, requestID); err != nil {
		return err
	}
	switch {
	case async:
		if _, err := transaction.Exec("UPDATE speech_async_tasks SET usage_characters=? WHERE request_id=?", characters, requestID); err != nil {
			return err
		}
	case owner != nil:
		if err := owner.RecordUsage(transaction, requestID, characters); err != nil {
			return err
		}
	default:
		if _, err := transaction.Exec("UPDATE speech_syntheses SET usage_characters=? WHERE request_id=?", characters, requestID); err != nil {
			return err
		}
	}
	_, err := transaction.Exec("UPDATE admissions SET pending=0,fee_reserved=0,revision=revision+1 WHERE request_id=?", requestID)
	return err
}

// enrichSpeechRows composes the request operation projection over ledger
// list/detail rows: the persisted usage unit, the non-speech default type, and
// then each speech capability's own projection. It is the single owner of that
// composition; the reports adapter only serializes the maps.
//
// Classification is derived from durable request facts, never from the current
// model configuration. A request with no speech capability row (speech,
// background, clone or design) is a token request, not a synthesis. A
// characters row that matches no capability table keeps no operation_type at
// all rather than claiming Token usage or guessing a speech type.
func enrichSpeechRows(transaction *sql.Tx, values []map[string]any, now time.Time) error {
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
	rows, err := transaction.Query("SELECT id,usage_unit,usage_characters FROM requests WHERE id IN ("+placeholders+")", arguments...)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, unit string
		var characters sql.NullInt64
		if err := rows.Scan(&id, &unit, &characters); err != nil {
			rows.Close()
			return err
		}
		value := index[id]
		if value == nil {
			continue
		}
		value["usage_unit"] = unit
		if characters.Valid {
			value["usage_characters"] = characters.Int64
		} else {
			value["usage_characters"] = nil
		}
		if unit == "characters" {
			// The confirmed count is the sum of charge entries; the capability
			// enrichers overwrite this default with the authoritative total.
			value["confirmed_characters"] = int64(0)
			for _, field := range []string{"prompt_tokens", "completion_tokens", "total_tokens", "confirmed_input_tokens", "confirmed_output_tokens"} {
				value[field] = nil
			}
			value["token_usage_applies"] = false
		} else {
			// No speech capability row is known yet: a durable non-speech
			// default. Capability enrichers below overwrite it only for their
			// own rows.
			value["operation_type"] = "token_request"
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	rows, err = transaction.Query("SELECT s.request_id,s.voice_id,s.voice_name,s.audio_state,s.retained_until,coalesce((SELECT sum(e.characters) FROM charge_entries e WHERE e.request_id=s.request_id),0),s.audio_bytes,s.params,s.text_characters,s.provider_trace_id,s.provider_code FROM speech_syntheses s WHERE s.request_id IN ("+placeholders+")", arguments...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, voiceID, voiceName, state string
		var retained sql.NullString
		var confirmed, audioBytes, textCharacters int64
		var params, trace, providerCode string
		if err := rows.Scan(&id, &voiceID, &voiceName, &state, &retained, &confirmed, &audioBytes, &params, &textCharacters, &trace, &providerCode); err != nil {
			return err
		}
		value := index[id]
		if value == nil {
			continue
		}
		if state == "ready" && retained.Valid {
			if parsed, parseErr := time.Parse(time.RFC3339Nano, retained.String); parseErr == nil && !now.Before(parsed) {
				state = "expired"
			}
		}
		value["operation_type"] = "speech_synthesis"
		value["confirmed_characters"] = confirmed
		value["voice_id"] = voiceID
		value["voice_name"] = voiceName
		value["audio_state"] = state
		if retained.Valid {
			value["retained_until"] = retained.String
		} else {
			value["retained_until"] = nil
		}
		value["audio_bytes"] = audioBytes
		value["speech_params"] = params
		value["text_characters"] = textCharacters
		value["provider_trace_id"] = trace
		value["provider_code"] = providerCode
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	// A synthesis that used a private cloned voice is marked with its source;
	// the voice id lookup is the durable discriminator (the create row's own
	// projection comes from the clone owner). The shared log composes that
	// answer through the clone capability's read instead of querying its table.
	voiceIDs := []string{}
	for _, value := range values {
		if voiceID, ok := value["voice_id"].(string); ok {
			voiceIDs = append(voiceIDs, voiceID)
		}
	}
	cloned, err := speechCloneVoiceIDs(transaction, voiceIDs)
	if err != nil {
		return err
	}
	for _, value := range values {
		if voiceID, _ := value["voice_id"].(string); cloned[voiceID] {
			value["voice_source"] = "cloned"
		}
	}
	// Background speech rows carry their facts in speech_async_tasks; the sync
	// projection above leaves them untouched.
	if err := enrichSpeechAsyncRows(transaction, values, now); err != nil {
		return err
	}
	if err := enrichSpeechCloneRows(transaction, values, now); err != nil {
		return err
	}
	if speechDesignInstalled(transaction) {
		return enrichSpeechDesignRows(transaction, values, now)
	}
	return nil
}

// speechUsageConfirmed formats the optional confirmed count for responses.
func speechUsageConfirmed(value *int64) any {
	if value == nil {
		return nil
	}
	return *value
}

// speechAdmission is the result of the one atomic admission operation. A
// non-nil Replay projection means the key-scoped operation was already claimed
// by an identical earlier request: the application use case returns it without
// a provider call.
type speechAdmission struct {
	RequestID   string
	UpstreamID  int64
	RemoteModel string
	Text        string
	VoiceID     string
	Params      speechParams
	Stream      bool
	Replay      map[string]any
}

// admitSpeechSynthesis is the operation-level atomic admission for one
// generation. It owns the transaction and composes, in order, the authorization
// chain and deterministic candidate (policy), local validation, the effective
// character price, the requests/speech row, the shared admission reservation,
// the rate snapshot and the key-scoped idempotency claim. The application use
// case only maps the returned code, so no second settlement pipeline is
// assembled outside storage (architecture review: saas_responsibilities,
// gateway_request_lifecycle). A concurrent first submit loses the claim race and
// is answered from a fresh read-only transaction inside this same operation.
func (server *Server) admitSpeechSynthesis(principal Principal, tenantID, keyID, operation string, input SpeechSynthesisInput, now time.Time) (speechAdmission, string, int) {
	admission := speechAdmission{Text: strings.TrimSpace(input.Text)}
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	upstreamID, remoteModel, code, ok := speechAuthorizedModel(transaction, principal, tenantID, keyID, input.Alias, now)
	if !ok {
		return admission, code, speechStatusForCode(code)
	}
	validationCode, text := validateSpeechInput(input)
	if validationCode != "" {
		return admission, validationCode, speechStatusForCode(validationCode)
	}
	admission.Text = text
	admission.UpstreamID, admission.RemoteModel = upstreamID, remoteModel
	// A private voice created through this product is resolved before the
	// generic candidate: it must belong to this tenant and creator, must be
	// usable, and keeps its creation-time upstream/model binding. The streamed
	// entry is not enabled for private voices in this change (design D-1). The
	// private-voice directory asks each capability's own resolver; the entry
	// consumes the generic resolution and never reads a capability's row.
	voice, err := resolveSpeechPrivateVoice(transaction, server.Store.Schema, tenantID, principal.ID, input.VoiceID, input.Alias, keyID, !input.Stream)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	if code := speechVoiceEntryRefusal(voice.Access, input.Stream, false); code != "" {
		return admission, code, speechStatusForCode(code)
	}
	if voice.Access == speechVoiceOwned {
		if voice.Code != "" {
			return admission, voice.Code, speechStatusForCode(voice.Code)
		}
		admission.UpstreamID, admission.RemoteModel = voice.UpstreamID, voice.ProviderModel
	}
	characters := speechCharacterCount(admission.Text)
	price, priced, err := speechPriceFor(transaction, input.Alias, admission.UpstreamID, now)
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	if !priced {
		return admission, "speech_price_required", speechStatusForCode("speech_price_required")
	}
	admission.Params = speechParamsFor(input)
	admission.Stream = input.Stream
	admission.VoiceID = input.VoiceID
	fingerprint := speechOperationFingerprintFor(input.Stream, input.Alias, input.VoiceID, admission.Text, admission.Params)
	prior, err := generationOperation(transaction, keyID, operation, fingerprint)
	if err != nil {
		if err.Error() == "idempotency_conflict" {
			return admission, "idempotency_conflict", 409
		}
		return admission, "storage_unavailable", 503
	}
	if prior != "" {
		outcome, replayed := speechReplay(transaction, prior, now)
		transaction.Rollback()
		if !replayed {
			return admission, "idempotency_conflict", 409
		}
		admission.RequestID, admission.Replay = prior, outcome.Projection
		return admission, "", 200
	}
	requestID := randomSecret(16)
	admission.RequestID = requestID
	record := Record{ID: requestID, Time: now.UTC().Format(time.RFC3339Nano), KeyID: keyID, Alias: input.Alias, Model: remoteModel}
	canonical, _ := canonicalSpeechParams(admission.Params)
	row := speechSynthesisRow{RequestID: requestID, TenantID: tenantID, CreatedBy: principal.ID, Alias: input.Alias, UpstreamID: admission.UpstreamID, VoiceID: input.VoiceID, Params: canonical, TextCharacters: characters, AudioFormat: "mp3", CreatedAt: record.Time}
	if err := startSpeechRequest(transaction, server.Store, record, row, input.Stream); err != nil {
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
		return readBackSpeechClaim(server.Store, admission, keyID, operation, fingerprint, now)
	}
	if transaction.Commit() != nil {
		return admission, "storage_unavailable", 503
	}
	return admission, "", 200
}

// readBackSpeechClaim resolves a lost key-scoped claim race: a concurrent first
// submit won, so the existing request is replayed instead of calling the
// provider twice. It owns its own short read-only transaction.
func readBackSpeechClaim(store *Store, admission speechAdmission, keyID, operation string, fingerprint []byte, now time.Time) (speechAdmission, string, int) {
	readback, err := store.DB.Begin()
	if err != nil {
		return admission, "storage_unavailable", 503
	}
	defer readback.Rollback()
	prior, priorErr := generationOperation(readback, keyID, operation, fingerprint)
	if priorErr != nil || prior == "" {
		return admission, "storage_unavailable", 503
	}
	outcome, ok := speechReplay(readback, prior, now)
	if !ok {
		return admission, "storage_unavailable", 503
	}
	admission.RequestID, admission.Replay = prior, outcome.Projection
	return admission, "", 200
}

// speechVoiceUpstream authorizes the key/model chain in one short transaction
// inside the storage owner and returns the deterministic candidate upstream.
func speechVoiceUpstream(store *Store, principal Principal, tenantID, keyID, alias string) (int64, string, int, bool) {
	transaction, err := store.DB.Begin()
	if err != nil {
		return 0, "storage_unavailable", 503, false
	}
	defer transaction.Rollback()
	upstreamID, _, code, ok := speechAuthorizedModel(transaction, principal, tenantID, keyID, alias, store.now())
	if !ok {
		return 0, code, speechStatusForCode(code), false
	}
	return upstreamID, "", 200, true
}

// settleSpeechSynthesis records the provider outcome and renders the response
// projection in one operation-level transaction, so a successful generation
// never needs a second read-back transaction. The accounting owner computes the
// character amounts; storage writes them.
func (server *Server) settleSpeechSynthesis(requestID, providerModel string, durationMS int64, result speechSynthesisResult, providerFailure *speechProviderFailure, now time.Time) (map[string]any, error) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer transaction.Rollback()
	_, revision, err := speechRequestState(transaction, requestID)
	if err != nil {
		return nil, errors.New("storage_unavailable")
	}
	if providerFailure != nil {
		if err := writeSpeechFailure(transaction, requestID, providerModel, revision, int64(providerFailure.Status), durationMS, providerFailure.Code, providerFailure.Billed, result, now); err != nil {
			return nil, err
		}
		return nil, transaction.Commit()
	}
	if err := writeSpeechSuccess(transaction, requestID, providerModel, revision, 200, durationMS, result, now, server.Config.SpeechRetention); err != nil {
		return nil, err
	}
	projection, ok := speechExistingProjection(transaction, requestID, now)
	if !ok {
		return nil, errors.New("storage_unavailable")
	}
	if err := transaction.Commit(); err != nil {
		return nil, err
	}
	return projection, nil
}

// speechVisibleTenant is the single tenant-isolation read primitive for every
// speech read path (stored audio, terminal read-back, streamed fetch/stop). It
// resolves the request tenant through the ledger owner and applies the same
// report-visibility scope, so no second visibility rule can be assembled in a
// use case or transport (architecture review: module_responsibilities). Every
// denial is the same not_found so existence never leaks across tenants.
func speechVisibleTenant(transaction *sql.Tx, principal Principal, requestID string) (string, string, int) {
	tenantID, err := requestLedgerTenant(transaction, requestID)
	if err != nil {
		return "", "not_found", 404
	}
	visibility, status := resolveReportVisibility(transaction, principal, tenantID)
	if status != 200 {
		return "", "not_found", 404
	}
	visible, err := requestLedgerVisible(transaction, visibility, requestID)
	if err != nil {
		return "", "storage_unavailable", 503
	}
	if !visible {
		return "", "not_found", 404
	}
	return tenantID, "", 200
}

// readSpeechSynthesisProjection renders one request in its own short
// read-only transaction (POST acceptance, stop replay and terminal read-back).
func (server *Server) readSpeechSynthesisProjection(requestID string, now time.Time) (map[string]any, error) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer transaction.Rollback()
	projection, ok := speechExistingProjection(transaction, requestID, now)
	if !ok {
		return nil, errors.New("storage_unavailable")
	}
	return projection, nil
}

// speechStreamRequest reads the lifecycle facts the streamed endpoints need
// (state, streamed flag) after re-checking the caller's ledger visibility
// through the single tenant-isolation primitive. Every rejection is "not
// found" so existence never leaks across tenants.
func (server *Server) speechStreamRequest(principal Principal, requestID string) (string, bool, string, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return "", false, "", "storage_unavailable", 503
	}
	defer transaction.Rollback()
	tenantID, code, status := speechVisibleTenant(transaction, principal, requestID)
	if code != "" {
		return "", false, "", code, status
	}
	var state string
	var stream int
	if err := transaction.QueryRow("SELECT state,stream FROM requests WHERE id=?", requestID).Scan(&state, &stream); err != nil {
		return "", false, "", "not_found", 404
	}
	return state, stream == 1, tenantID, "", 200
}

// speechAdmissionRatesFor reads the immutable character rates snapshotted at
// admission in its own short read so the use case can decide the stop
// settlement before the guarded write. request_prices never changes after
// admission, so the read is stable across the settlement transaction.
func (server *Server) speechAdmissionRatesFor(requestID string) (int64, int64, error) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer transaction.Rollback()
	return speechAdmissionRates(transaction, requestID)
}

// settleSpeechStop records the user stop (or client disconnect) as the single
// terminal state. The guarded update makes a concurrent completion win cleanly:
// the loser returns the existing projection and writes nothing. The lifecycle
// owner hands in the fully-decided settlement (charge entry or pending marker),
// so this operation only sequences and writes the plan; it never reads rates or
// derives amounts (design §3.2, §5.2).
func (server *Server) settleSpeechStop(requestID string, settlement speechStopSettlement, now time.Time) (map[string]any, bool, error) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, false, err
	}
	defer transaction.Rollback()
	var characters any
	if settlement.Charge != nil {
		characters = settlement.Charge.Characters
	}
	nowText := now.UTC().Format(time.RFC3339Nano)
	settled, err := transaction.Exec("UPDATE requests SET state='stopped',error_code='stream_stopped',duration_ms=?,usage_unit='characters',usage_characters=?,attempts_complete=1 WHERE id=? AND state='started'", settlement.DurationMS, characters, requestID)
	if err != nil {
		return nil, false, err
	}
	if rows, err := settled.RowsAffected(); err != nil || rows == 0 {
		transaction.Rollback()
		projection, readErr := server.readSpeechSynthesisProjection(requestID, now)
		return projection, false, readErr
	}
	if _, err := transaction.Exec("UPDATE speech_syntheses SET audio=NULL,audio_state='none',usage_characters=?,provider_trace_id=?,provider_code='stream_stopped',provider_message='',completed_at=?,retained_until=NULL WHERE request_id=?", characters, sanitizeProviderMessage(settlement.Trace), nowText, requestID); err != nil {
		return nil, false, err
	}
	if settlement.Charge == nil {
		if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=?,fee_reserved=0,revision=revision+1 WHERE request_id=?", settlement.Pending, requestID); err != nil {
			return nil, false, err
		}
	} else {
		charge := settlement.Charge
		var period string
		if transaction.QueryRow("SELECT period FROM admissions WHERE request_id=?", requestID).Scan(&period) != nil {
			return nil, false, errors.New("storage_unavailable")
		}
		if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters) VALUES(?,?,1,1,?,0,0,?,?,?,?,?)", randomSecret(16), requestID, period, charge.Cost, charge.Fee, charge.Reason, charge.Evidence, charge.Characters); err != nil {
			return nil, false, err
		}
		if _, err := transaction.Exec("UPDATE admissions SET running=0,pending=0,fee_reserved=0,revision=revision+1 WHERE request_id=?", requestID); err != nil {
			return nil, false, err
		}
	}
	projection, ok := speechExistingProjection(transaction, requestID, now)
	if !ok {
		return nil, false, errors.New("storage_unavailable")
	}
	if err := transaction.Commit(); err != nil {
		return nil, false, err
	}
	return projection, true, nil
}

// abandonSpeechStream settles an accepted input that was never fetched within
// its TTL: the request is canceled without audio or charge and the admission
// slot is released so the next generation is not blocked (design §3.2).
func (server *Server) abandonSpeechStream(requestID string) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		server.storageFailure()
		return
	}
	defer transaction.Rollback()
	nowText := server.Store.now().UTC().Format(time.RFC3339Nano)
	settled, err := transaction.Exec("UPDATE requests SET state='canceled',error_code='stream_not_opened',usage_characters=NULL,attempts_complete=1 WHERE id=? AND state='started' AND stream=1", requestID)
	if err != nil {
		server.storageFailure()
		return
	}
	if rows, err := settled.RowsAffected(); err != nil || rows == 0 {
		return
	}
	if _, err := transaction.Exec("UPDATE speech_syntheses SET audio=NULL,audio_state='none',provider_code='stream_not_opened',provider_message='',completed_at=? WHERE request_id=?", nowText, requestID); err != nil {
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

// loadSpeechSynthesis resolves tenant visibility through the shared primitive
// and renders the terminal read-back projection (the stream page's authority
// after the audio response ends). It never mutates the ledger.
func (server *Server) loadSpeechSynthesis(principal Principal, requestID string) (map[string]any, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	if _, code, status := speechVisibleTenant(transaction, principal, requestID); code != "" {
		return nil, code, status
	}
	projection, ok := speechExistingProjection(transaction, requestID, server.Store.now())
	if !ok {
		return nil, "not_found", 404
	}
	return projection, "", 200
}

// speechReplay renders the request an already-claimed key-scoped operation
// points at. It is the one owner of the replay projection (the row, its
// confirmed amounts and its fee status); callers only map a miss to their own
// conflict code.
func speechReplay(transaction *sql.Tx, requestID string, now time.Time) (speechSynthesisOutcome, bool) {
	projection, ok := speechExistingProjection(transaction, requestID, now)
	if !ok {
		return speechSynthesisOutcome{}, false
	}
	return speechSynthesisOutcome{Projection: projection, RequestID: requestID}, true
}

// speechExistingProjection renders an existing request for idempotent replay
// and terminal read-back. The fee finality comes from the ledger export's
// single feeStatus rule so the page, the CSV export and the usage totals cannot
// classify the same request differently (design §5.3).
func speechExistingProjection(transaction *sql.Tx, requestID string, now time.Time) (map[string]any, bool) {
	state, _, err := speechRequestState(transaction, requestID)
	if err != nil {
		return nil, false
	}
	row, err := speechSynthesisByID(transaction, requestID)
	if err != nil {
		return nil, false
	}
	status, ok := speechFeeStatus(transaction, requestID, state)
	if !ok {
		return nil, false
	}
	cost, fee, err := speechChargeAmounts(transaction, requestID)
	if err != nil {
		return nil, false
	}
	return speechProjection(row, state, now, status, cost, fee), true
}

// speechFeeStatus reads the admission facts and applies the exported
// feeStatus rule exactly once.
func speechFeeStatus(transaction *sql.Tx, requestID, state string) (string, bool) {
	var running, pending, feeReserved int64
	err := transaction.QueryRow("SELECT running,pending,fee_reserved FROM admissions WHERE request_id=?", requestID).Scan(&running, &pending, &feeReserved)
	if errors.Is(err, sql.ErrNoRows) {
		return feeStatus(state, false, 0, 0, 0, 0), true
	}
	if err != nil {
		return "", false
	}
	return feeStatus(state, true, running, pending, 0, feeReserved), true
}

// loadSpeechAudio resolves the request's tenant, applies the call-ledger
// visibility scope and returns the audio bytes. Expired audio is flipped at
// read time; the ledger facts are never touched. Transaction ownership stays
// with storage so the application use case holds no read sequencing.
func (server *Server) loadSpeechAudio(principal Principal, requestID string) (speechSynthesisRow, []byte, string, int) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return speechSynthesisRow{}, nil, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	if _, code, status := speechVisibleTenant(transaction, principal, requestID); code != "" {
		return speechSynthesisRow{}, nil, code, status
	}
	row, err := speechSynthesisByID(transaction, requestID)
	if err != nil {
		return speechSynthesisRow{}, nil, "not_found", 404
	}
	now := server.Store.now()
	if speechAudioExpired(row, now) {
		transaction.Rollback()
		expireSpeechAudioAt(server.Store.DB, requestID)
		return row, nil, "speech_audio_expired", 410
	}
	if row.AudioState != "ready" {
		return row, nil, "speech_audio_unavailable", 409
	}
	data, state, _, err := speechAudioBytes(transaction, requestID)
	if err != nil || state != "ready" || len(data) == 0 {
		return row, nil, "speech_audio_unavailable", 409
	}
	return row, data, "", 200
}

// reconcileSpeechSynthesis applies the platform-confirmed character count as
// one operation-level atomic transaction: the pending/revision rules live in
// speech_lifecycle's status mapping and speech_policy's input rule, the
// closed-period check in billing.go and the character amount rule in
// speech_accounting.go; this storage operation only sequences and writes them.
func (server *Server) reconcileSpeechSynthesis(requestID string, input speechReconciliationInput) (map[string]any, string, int) {
	now := server.Store.now()
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	defer transaction.Rollback()
	revision, err := speechReconciliationRevision(transaction, requestID)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	if input.ExpectedRevision != revision {
		return nil, "revision_conflict", 409
	}
	pending, period, tenantID, state, err := speechReconciliationFacts(transaction, requestID)
	if err != nil {
		return nil, "not_found", 404
	}
	async, asyncAllowed, err := speechAsyncReconcilable(transaction, requestID, state)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	// The background entry owns its own reconciliation row and reason; every
	// other row is offered to the private-voice capabilities' own owners. This
	// shared operation never branches on a capability name.
	var owner speechReconciliationOwner
	if !async {
		owner, err = speechReconciliationOwnerFor(transaction, server.Store.Schema, requestID)
		if err != nil {
			return nil, "storage_unavailable", 503
		}
	}
	// Operator reconciliation covers every outcome whose provider receipt is
	// unknown: a complete success, a stopped stream, an upstream failure after
	// the body was established, and the background entry's unknown submission
	// or unavailable result. The async capability owns the latter set
	// (speech_async_policy.go); this operation only consumes its verdict.
	// Token retries never apply.
	allowed := state == "success" || state == "stopped" || state == "upstream_failed"
	if async {
		allowed = asyncAllowed
	}
	if pending == 0 || !allowed {
		return nil, "speech_reconciliation_not_pending", 409
	}
	closed, err := billPeriodClosed(transaction, tenantID, period)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	if closed {
		return nil, "closed_bill_requires_correction", 409
	}
	costRate, feeRate, err := speechAdmissionRates(transaction, requestID)
	if err != nil {
		return nil, "storage_unavailable", 503
	}
	cost, fee, err := speechChargeAmountsFor(*input.Characters, costRate, feeRate)
	if err != nil {
		return nil, "amount_overflow", 409
	}
	written := revision + 1
	if err := writeSpeechReconciliation(transaction, requestID, written, *input.Characters, strings.TrimSpace(input.Reason), strings.TrimSpace(input.Evidence), period, cost, fee, async, owner, now); err != nil {
		return nil, "storage_unavailable", 503
	}
	if err := transaction.Commit(); err != nil {
		return nil, "storage_unavailable", 503
	}
	return map[string]any{"request_id": requestID, "revision": written}, "", 200
}

func contextWithoutCancel() context.Context {
	return context.Background()
}
