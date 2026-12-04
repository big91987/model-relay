package relay

import (
	"strings"
	"time"
	"unicode"
)

// Long-text background speech policy (issue #180, design §6/§7): the frozen
// local rules of the recoverable asynchronous entry. The counted-character
// measure, the counted limit, the provider status vocabulary, the fetch window
// and the poll cadence live here so admission, the worker and the projection
// cannot drift. This file does not touch HTTP, SQL or the provider wire.

const (
	// speechAsyncCharacterLimitMax is the largest stored counted limit; the
	// public default of 100,000 is only an editor initial value, never a
	// runtime fallback.
	speechAsyncCharacterLimitMax     = 1000000
	speechAsyncCharacterLimitDefault = 100000

	// The provider's download link is documented as valid for nine hours from
	// its generation. The product uses that as the conservative fetch window
	// from the first observed upstream success; the product retention period is
	// counted separately from its own stored copy.
	speechAsyncFetchWindow = 9 * time.Hour

	speechAsyncPollDefault   = 10 * time.Second
	speechAsyncPollBatch     = 20
	speechAsyncPollParallel  = 3
	speechAsyncBackoffMax    = 5 * time.Minute
	speechAsyncQueryTimeout  = 20 * time.Second
	speechAsyncRetrieveTime  = 20 * time.Second
	speechAsyncDownloadTime  = 60 * time.Second
	speechAsyncSubmitTimeout = 30 * time.Second
)

// speechAsyncInputModeText is the only input mode this release promises.
const speechAsyncInputModeText = "text"

// SpeechAsyncInput is the decoded background submission. It intentionally has
// no upload/file field: this release only accepts directly typed text.
type SpeechAsyncInput struct {
	Alias     string   `json:"alias"`
	VoiceID   string   `json:"voice_id"`
	InputMode string   `json:"input_mode"`
	Text      string   `json:"text"`
	Speed     *float64 `json:"speed"`
	Vol       *float64 `json:"vol"`
	Pitch     *float64 `json:"pitch"`
}

// speechAsyncCharacterCount is the single server-side definition of the
// counted-character measure: each Unicode code point after trimming counts 2
// for a Han character and 1 otherwise. The browser mirror is presentation only
// and the server stays authoritative.
func speechAsyncCharacterCount(text string) int64 {
	trimmed := strings.TrimSpace(text)
	var count int64
	for _, character := range trimmed {
		if unicode.Is(unicode.Han, character) {
			count += 2
		} else {
			count++
		}
	}
	return count
}

// speechAsyncText presents the exact trimmed text the submission may hand to
// the provider and the counted value admission records. The plaintext is never
// stored, logged or projected.
func speechAsyncText(text string) string {
	return strings.TrimSpace(text)
}

// validateSpeechAsyncInput applies the frozen input rule for the background
// entry. It returns the public code and the trimmed text; the caller passes the
// text to exactly one provider submission.
func validateSpeechAsyncInput(input SpeechAsyncInput, characterLimit int64) (string, string) {
	if input.InputMode != speechAsyncInputModeText {
		return "speech_async_input_mode_unsupported", ""
	}
	text := speechAsyncText(input.Text)
	if text == "" {
		return "text_required", ""
	}
	if speechAsyncCharacterCount(text) > characterLimit {
		// The submission is rejected whole: the product never truncates,
		// auto-splits or silently rewrites the text.
		return "speech_async_too_long", ""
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

// speechAsyncCatalogOffer is the capability-owned catalog rule: a speech model
// is offered for background synthesis only when its explicit capability row is
// enabled. The stored counted limit is then authoritative and projected as-is;
// a missing or disabled row projects false/null. The catalog transports this
// verdict instead of re-encoding the rule (architecture review:
// state_ownership).
func speechAsyncCatalogOffer(profile speechAsyncProfile, found bool) (bool, any) {
	if !found || !profile.Enabled {
		return false, nil
	}
	return true, profile.CharacterLimit
}

// speechAsyncReconciliationAllowed is the async capability's own set of request
// states an operator may reconcile. The synchronous speech set (success,
// stopped, upstream failure) stays with the sync path; this set adds the
// background entry's unknown submission and unavailable result. Keeping it here
// means the shared reconciliation operation consumes a verdict instead of
// re-encoding the async terminal-state vocabulary (architecture review:
// business_rule_ownership).
func speechAsyncReconciliationAllowed(state string) bool {
	switch state {
	case "success", "upstream_failed", "submit_unknown", "result_unavailable":
		return true
	}
	return false
}

// speechAsyncStatusForCode maps a locally produced async code to its HTTP
// status. Provider failures keep the existing speech mapping.
func speechAsyncStatusForCode(code string) int {
	switch code {
	case "not_found", "model_unavailable":
		return 404
	case "unauthorized":
		return 401
	case "model_forbidden", "tenant_paused":
		return 403
	case "speech_async_disabled", "idempotency_conflict", "revision_conflict",
		"speech_reconciliation_not_pending", "closed_bill_requires_correction",
		"amount_overflow", "speech_audio_unavailable", "speech_price_required",
		"route_candidate_required", "configuration_conflict", "voice_mode_unsupported":
		return 409
	case "speech_audio_expired":
		return 410
	case "storage_unavailable":
		return 503
	}
	return 400
}

// speechAsyncQueryStates is the frozen provider-status vocabulary translated
// into the product's poll progression. Unknown values are a temporary failure,
// never a guessed terminal state.
const (
	speechAsyncProviderQueued    = "queued"
	speechAsyncProviderRunning   = "running"
	speechAsyncProviderSucceeded = "succeeded"
	speechAsyncProviderFailed    = "failed"
	speechAsyncProviderExpired   = "expired"
)

func speechAsyncProviderState(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "processing":
		return speechAsyncProviderRunning, true
	case "success":
		return speechAsyncProviderSucceeded, true
	case "failed":
		return speechAsyncProviderFailed, true
	case "expired":
		return speechAsyncProviderExpired, true
	}
	return "", false
}

// speechAsyncNextPoll is the backoff rule after a temporary query/fetch
// failure: the cadence doubles per consecutive failure up to five minutes.
func speechAsyncNextPoll(now time.Time, cadence time.Duration, failures int64) time.Time {
	if failures < 0 {
		failures = 0
	}
	if failures > 20 {
		failures = 20
	}
	delay := cadence
	for index := int64(0); index < failures; index++ {
		delay *= 2
		if delay >= speechAsyncBackoffMax {
			return now.Add(speechAsyncBackoffMax)
		}
	}
	return now.Add(delay)
}

// speechAsyncTaskTerminal reports whether a state is terminal for polling.
func speechAsyncTaskTerminal(state string) bool {
	switch state {
	case "succeeded", "failed", "submit_unknown", "unavailable":
		return true
	}
	return false
}

// speechAsyncConfigInput is the platform administrator's capability write.
type speechAsyncConfigInput struct {
	Enabled          *bool  `json:"enabled"`
	CharacterLimit   *int64 `json:"character_limit"`
	ExpectedRevision *int64 `json:"expected_revision"`
}

// validSpeechAsyncConfig is the frozen shape rule for the model capability
// endpoint. Enabling always requires an explicit counted limit; disabling
// keeps the stored value.
func validSpeechAsyncConfig(input speechAsyncConfigInput) bool {
	if input.Enabled == nil {
		return false
	}
	if *input.Enabled {
		if input.CharacterLimit == nil || *input.CharacterLimit < 1 || *input.CharacterLimit > speechAsyncCharacterLimitMax {
			return false
		}
	}
	if input.CharacterLimit != nil && (*input.CharacterLimit < 1 || *input.CharacterLimit > speechAsyncCharacterLimitMax) {
		return false
	}
	return true
}
