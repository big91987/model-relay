package relay

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"
)

// Speech synthesis policy (design §2, §6): the frozen local contract of the
// management-plane speech capability. This file owns the schema threshold,
// input limits, deterministic candidate binding, the speech row shape a
// published character price must have, provider-status classification,
// hex/MP3 validation and the canonical fingerprint. It never touches
// http.Request/ResponseWriter; the stubs in speech_api.go, speech_store.go and
// speech_provider.go adapt transport, persistence and the MiniMax wire
// protocol to these rules.

const (
	// speechKindSchema is the schema level that introduces the speech kind
	// domain; configuration writes, the API gate and the retention worker read
	// this one owner.
	speechKindSchema = 8

	speechTextLimit = 10000 // Unicode code points
	speechVoiceMax  = 128

	speechSpeedMin = 0.5
	speechSpeedMax = 2.0
	speechVolMin   = 0.1
	speechVolMax   = 10.0
	speechPitchMin = -12.0
	speechPitchMax = 12.0

	speechAudioMaxBytes     = 20 << 20 // decoded MP3 bytes
	speechResponseMaxBytes  = 32 << 20 // provider envelope
	speechRetentionDefault  = 24 * time.Hour
	speechCleanupDefault    = 10 * time.Minute
	speechVoiceCacheTTL     = 5 * time.Minute
	speechVoiceCacheMaximum = 64

	// Streamed synthesis (design §4): the provider call has a five-minute
	// overall bound and a thirty-second inter-event idle bound; an accepted but
	// unfetched input stays in memory for fifteen seconds and is swept by a
	// five-second cleanup loop. At most 256 inputs are held at once.
	speechStreamTimeout       = 5 * time.Minute
	speechStreamIdleTimeout   = 30 * time.Second
	speechStreamInputTTL      = 15 * time.Second
	speechStreamCleanup       = 5 * time.Second
	speechStreamInputMaximum  = 256
	speechStreamEventMaxBytes = 4 << 20
	// A finished stream whose terminal settlement did not commit is retried by
	// the cleanup sweep so the dispatched fact is not lost; after this bound the
	// tombstone is dropped so a permanently failing storage cannot grow the
	// in-memory table without limit (the request is already stuck in 'started').
	speechStreamSettlementRetention = time.Hour
)

// errSpeechAudioTooLarge reports that a streamed generation exceeded the
// decoded audio bound; the lifecycle maps it to speech_audio_too_large.
var errSpeechAudioTooLarge = errors.New("speech_audio_too_large")

// SpeechSynthesisInput is the decoded generation request. Stream selects the
// two-phase streamed entry; the synchronous entry keeps its existing semantics.
type SpeechSynthesisInput struct {
	Alias   string   `json:"alias"`
	VoiceID string   `json:"voice_id"`
	Text    string   `json:"text"`
	Speed   *float64 `json:"speed"`
	Vol     *float64 `json:"vol"`
	Pitch   *float64 `json:"pitch"`
	Stream  bool     `json:"stream"`
}

// speechParams is the normalized parameter triple stored with the synthesis
// and fingerprinted for idempotency.
type speechParams struct {
	Speed float64 `json:"speed"`
	Vol   float64 `json:"vol"`
	Pitch float64 `json:"pitch"`
}

func speechParamsFor(input SpeechSynthesisInput) speechParams {
	params := speechParams{Speed: 1, Vol: 1, Pitch: 0}
	if input.Speed != nil {
		params.Speed = *input.Speed
	}
	if input.Vol != nil {
		params.Vol = *input.Vol
	}
	if input.Pitch != nil {
		params.Pitch = *input.Pitch
	}
	return params
}

// validateSpeechInput returns the public error code for a locally invalid
// request, or "" when the request may reach admission. The trimmed text is the
// value the caller must use: storage never keeps the text itself, only its
// code-point count.
// speechCharacterCount is the one definition of the speech text length rule:
// Unicode code points of the trimmed text. Validation, admission and the
// response contract read this function instead of each recomputing a count
// (architecture review: business_rule_ownership). The browser counter mirrors
// this rule for presentation only; the server stays authoritative.
func speechCharacterCount(text string) int64 {
	return int64(utf8.RuneCountInString(text))
}

func validateSpeechInput(input SpeechSynthesisInput) (string, string) {
	text := strings.TrimSpace(input.Text)
	if text == "" {
		return "text_required", ""
	}
	if speechCharacterCount(text) > speechTextLimit {
		return "text_too_long", ""
	}
	if !validSpeechVoiceID(input.VoiceID) {
		return "invalid_voice", ""
	}
	if code := validSpeechNumber(input.Speed, speechSpeedMin, speechSpeedMax); code != "" {
		return code, ""
	}
	if code := validSpeechNumber(input.Vol, speechVolMin, speechVolMax); code != "" {
		return code, ""
	}
	if code := validSpeechNumber(input.Pitch, speechPitchMin, speechPitchMax); code != "" {
		return code, ""
	}
	return "", text
}

func validSpeechNumber(value *float64, minimum, maximum float64) string {
	if value == nil {
		return ""
	}
	if math.IsNaN(*value) || math.IsInf(*value, 0) || *value < minimum || *value > maximum {
		return "invalid_speech_parameter"
	}
	return ""
}

func validSpeechVoiceID(value string) bool {
	if value == "" || len(value) > speechVoiceMax || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if character < 0x20 || character == 0x7f {
			return false
		}
	}
	return true
}

// speechCharacterRateMax is the largest character rate a speech price may
// publish; the admission read applies the same bound to the stored row.
const speechCharacterRateMax = 1000000000000

// speechCharacterRateValid reports whether one character rate is in range.
func speechCharacterRateValid(rate int64) bool {
	return rate >= 0 && rate <= speechCharacterRateMax
}

// speechCharacterRatesValid is the single definition of "both character rates
// exist and are in range". Price publishing and the stored-price read both
// call it so the shape rule cannot drift between the write and admission.
func speechCharacterRatesValid(cost, tenant *int64) bool {
	return cost != nil && tenant != nil && speechCharacterRateValid(*cost) && speechCharacterRateValid(*tenant)
}

// speechStoredCharacterRates adapts the nullable stored columns to the same
// rule speechCharacterRatesValid enforces at publish time.
func speechStoredCharacterRates(cost, tenant sql.NullInt64) bool {
	if !cost.Valid || !tenant.Valid {
		return false
	}
	costValue, tenantValue := cost.Int64, tenant.Int64
	return speechCharacterRatesValid(&costValue, &tenantValue)
}

// speechPricePublishError validates one candidate's speech price row against
// the first candidate's row: speech rows carry character rates only (token
// rates stay zero), every candidate shares the tenant character rate, and
// both rates are in range. It returns the public error code, or "" when the
// row may be published. This is the speech pricing rule the console transport
// adapts; it does not live in the HTTP handler.
func speechPricePublishError(price, first PriceSnapshot) string {
	if price.CostIn != 0 || price.CostOut != 0 || price.FeeIn != 0 || price.FeeOut != 0 {
		return "invalid_prices"
	}
	if price.CostCharacters == nil || price.FeeCharacters == nil || first.FeeCharacters == nil {
		return "invalid_prices"
	}
	if *price.FeeCharacters != *first.FeeCharacters {
		return "tenant_rates_must_match"
	}
	if !speechCharacterRateValid(*price.CostCharacters) || !speechCharacterRateValid(*price.FeeCharacters) {
		return "invalid_rate"
	}
	return ""
}

// speechPriceRowView projects a stored price row to the shape its kind
// publishes: speech rows expose only the character rates (token rates are
// zero), other kinds expose only the token rates. It is the read-side
// counterpart of speechPricePublishError, so the transport never decides the
// price shape itself.
func speechPriceRowView(kind string, price PriceSnapshot, costCharacters, feeCharacters *int64) PriceSnapshot {
	if kind == endpointSpeech {
		price.CostIn, price.CostOut, price.FeeIn, price.FeeOut = 0, 0, 0, 0
		price.CostCharacters, price.FeeCharacters = costCharacters, feeCharacters
		return price
	}
	price.CostCharacters, price.FeeCharacters = nil, nil
	return price
}

// canonicalSpeechParams is the stored/fingerprinted params JSON. Go's encoder
// sorts map keys, so equal inputs always produce equal bytes.
func canonicalSpeechParams(params speechParams) (string, error) {
	encoded, err := json.Marshal(map[string]any{"speed": params.Speed, "vol": params.Vol, "pitch": params.Pitch})
	return string(encoded), err
}

// speechTextDigest hashes the trimmed text for the idempotency fingerprint.
// The plaintext never leaves this function.
func speechTextDigest(text string) []byte {
	return digest(text)
}

// speechCandidate returns the deterministic speech upstream for an alias:
// enabled model, enabled candidate, enabled upstream, non-empty credential,
// ordered by priority DESC, weight DESC, upstream_id ASC. There is no
// cross-upstream fallback (decision D-2).
func speechCandidate(transaction *sql.Tx, alias string) (int64, string, bool, error) {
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

// speechSchemaReady reports whether the speech capability's storage domain is
// installed. The API gate, configuration writes and the retention worker read
// this one predicate instead of comparing the threshold themselves.
func speechSchemaReady(schema int) bool {
	return schema >= speechKindSchema
}

// speechAuthorizedModel validates the tenant/key/model authorization chain and
// binds the deterministic candidate. Every rejection happens before any
// provider call; the transport only maps the returned code to an HTTP status.
func speechAuthorizedModel(transaction *sql.Tx, principal Principal, tenantID, keyID, alias string, now time.Time) (int64, string, string, bool) {
	if _, err := scopedRole(transaction, principal, tenantID); err != nil {
		return 0, "", "not_found", false
	}
	exists, usable := consoleKeyAccess(transaction, principal, tenantID, keyID, now)
	if !exists || !usable {
		return 0, "", "unauthorized", false
	}
	var enabled bool
	var kind string
	if err := transaction.QueryRow("SELECT enabled,kind FROM models WHERE alias=?", alias).Scan(&enabled, &kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, "", "model_unavailable", false
		}
		return 0, "", "storage_unavailable", false
	}
	if kind != endpointSpeech {
		return 0, "", "model_not_speech", false
	}
	if !enabled {
		return 0, "", "model_unavailable", false
	}
	var granted int
	if err := transaction.QueryRow("SELECT count(*) FROM "+modelGrantJoin+" WHERE k.key_id=? AND k.alias=?", keyID, alias).Scan(&granted); err != nil {
		return 0, "", "storage_unavailable", false
	}
	if granted == 0 {
		return 0, "", "model_forbidden", false
	}
	upstreamID, remoteModel, ok, err := speechCandidate(transaction, alias)
	if err != nil {
		return 0, "", "storage_unavailable", false
	}
	if !ok {
		return 0, "", "route_candidate_required", false
	}
	return upstreamID, remoteModel, "", true
}

// speechCallableModels is the set form of the speech grant predicate
// speechAuthorizedModel confirms: the enabled speech aliases a key may use
// right now. It lives with the speech authorization rule (not in the keys
// adapter) so the console projection and the admission decision share one
// owner and one grant join (architecture review: business_rule_ownership).
func speechCallableModels(transaction *sql.Tx, keyID string) ([]string, error) {
	return stringList(transaction, "SELECT m.alias FROM models m JOIN "+modelGrantJoin+" WHERE k.key_id=? AND m.alias=k.alias AND m.enabled=1 AND m.kind=? ORDER BY m.alias", keyID, endpointSpeech)
}

// speechReconciliationInput is the platform operator's confirmed character
// count for a success whose provider usage was unknown.
type speechReconciliationInput struct {
	Characters       *int64 `json:"characters"`
	Reason           string `json:"reason"`
	Evidence         string `json:"evidence"`
	ExpectedRevision int64  `json:"expected_revision"`
}

// validSpeechReconciliationInput is the frozen shape rule for an operator
// reconciliation; the transport only maps its result to a status.
func validSpeechReconciliationInput(input speechReconciliationInput) bool {
	return input.Characters != nil && *input.Characters >= 0 && *input.Characters <= 1000000000 &&
		strings.TrimSpace(input.Reason) != "" && len(input.Reason) <= 512 &&
		strings.TrimSpace(input.Evidence) != "" && len(input.Evidence) <= 512
}

// speechMP3 reports whether data starts like an MP3 stream: an ID3 tag or an
// MPEG frame sync. It is a structural check, not a decoder; the product only
// promises browser-playable MP3 and never inspects duration.
func speechMP3(data []byte) bool {
	if len(data) < 4 {
		return false
	}
	if bytes.HasPrefix(data, []byte("ID3")) {
		return true
	}
	return data[0] == 0xff && data[1]&0xe0 == 0xe0
}

// decodeSpeechHex validates the provider's hex audio and returns the bytes.
func decodeSpeechHex(value string) ([]byte, bool) {
	decoded, ok := decodeSpeechHexChunk(value, speechAudioMaxBytes)
	if !ok || !speechMP3(decoded) {
		return nil, false
	}
	return decoded, true
}

// decodeSpeechHexChunk validates one streamed hex audio segment without
// requiring an MP3 frame: only the first segment of a stream is structurally
// checked, later MP3 frames are forwarded as they arrive. The caller bounds the
// total accumulated audio separately.
func decodeSpeechHexChunk(value string, limit int) ([]byte, bool) {
	value = strings.TrimSpace(value)
	if value == "" || len(value)%2 != 0 {
		return nil, false
	}
	decoded := make([]byte, len(value)/2)
	if _, err := hex.Decode(decoded, []byte(value)); err != nil {
		return nil, false
	}
	if len(decoded) == 0 || len(decoded) > limit {
		return nil, false
	}
	return decoded, true
}

// speechProviderCode maps a MiniMax base_resp.status_code to the product's
// dictionary code. Unknown codes stay provider_error so the raw message can be
// stored as a truncated diagnostic.
func speechProviderCode(raw int) string {
	switch raw {
	case 1002:
		return "provider_rate_limited"
	case 1004, 1005:
		return "provider_auth_failed"
	case 1008:
		return "provider_balance_insufficient"
	case 1026, 1027:
		return "provider_content_rejected"
	case 2013:
		return "provider_invalid_params"
	case 0:
		return ""
	default:
		return "provider_error"
	}
}

// speechStopFeePending is the frozen stop rule for an unknown fee: once the
// provider stream body was established (or audio was received) the stop may
// have been billed, so the admission keeps a pending marker for reconciliation;
// a stop that never reached the provider releases it. The lifecycle owner
// decides the value, storage only writes it (design §3.2).
func speechStopFeePending(billed bool) int {
	if billed {
		return 1
	}
	return 0
}

// speechHTTPCode classifies a non-2xx HTTP status.
func speechHTTPCode(status int) string {
	switch {
	case status == 401 || status == 403:
		return "provider_auth_failed"
	case status == 429:
		return "provider_rate_limited"
	case status >= 500:
		return "provider_unavailable"
	default:
		return "provider_error"
	}
}

// speechProviderVerdict is the shared classification of one speech provider
// answer for the capability adapters. It carries no capability-specific state:
// the clone and voice-design adapters both map the same HTTP, transport and
// business-code rules to definite success, definite rejection or unknown
// (design §7.1). Unknown means the provider may have acted; no caller may retry
// automatically or claim success.
type speechProviderVerdict struct {
	OK      bool
	Unknown bool
	Code    string
	Message string
	Status  int
	Auth    bool
}

// speechVerdictForHTTP classifies a non-2xx HTTP status: server errors are
// unknown for a mutation because the provider may have processed it, while a
// 4xx is a definite rejection.
func speechVerdictForHTTP(status int) speechProviderVerdict {
	if status >= 500 {
		return speechProviderVerdict{Unknown: true, Code: "provider_unavailable", Message: "provider returned a server error", Status: status}
	}
	code := speechHTTPCode(status)
	return speechProviderVerdict{Code: code, Message: "provider rejected the request", Status: status, Auth: code == "provider_auth_failed"}
}

// speechVerdictForTransport classifies a transport error. A timeout or
// connection failure is unknown for a mutation: the provider may have acted.
func speechVerdictForTransport(err error) speechProviderVerdict {
	if err == nil {
		return speechProviderVerdict{Unknown: true, Code: "provider_unavailable", Message: "provider call failed"}
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "timeout") || strings.Contains(err.Error(), "deadline") {
		return speechProviderVerdict{Unknown: true, Code: "provider_unavailable", Message: "provider request timed out"}
	}
	return speechProviderVerdict{Unknown: true, Code: "provider_unavailable", Message: "provider connection failed"}
}

// speechVerdictForBusiness maps a provider business status code: zero is
// success (an empty OK verdict for the caller to accept), any non-zero is a
// definite rejection. Provider free text is never carried.
func speechVerdictForBusiness(raw int) speechProviderVerdict {
	if raw == 0 {
		return speechProviderVerdict{}
	}
	code := speechProviderCode(raw)
	if code == "" {
		code = "provider_error"
	}
	return speechProviderVerdict{Code: code, Message: "provider rejected the request", Status: 200}
}

// sanitizeProviderMessage limits stored provider diagnostics and strips
// control characters; provider responses may echo the submitted text, so the
// stored value is a short category rather than the full body.
func sanitizeProviderMessage(message string) string {
	message = strings.Map(func(character rune) rune {
		if character < 0x20 || character == 0x7f {
			return ' '
		}
		return character
	}, strings.TrimSpace(message))
	for len(message) > providerMessageLimit {
		message = message[:len(message)-1]
	}
	for len(message) > 0 && !utf8.ValidString(message) {
		message = message[:len(message)-1]
	}
	return message
}
