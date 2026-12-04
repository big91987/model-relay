package relay

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"
	"unicode/utf8"
)

// Voice-clone policy (issue #182, design §4/§5): the frozen local rules for the
// creation entry, the model capability declaration, the generated voice id, the
// state/cleanup vocabulary and error mapping. It never touches http.Request, a
// provider wire or SQL; storage, lifecycle, worker and transport adapt to it.

const (
	// speechCloneIntervalDefault is the production worker cadence; tests inject
	// a shorter interval or drive the processing entry point directly.
	speechCloneIntervalDefault = 2 * time.Second
	speechCloneBatch           = 2
	speechCloneConsent         = "voice_clone_v1"
	speechCloneRequestBodyMax  = speechCloneSampleMaxBytes + 256*1024
	speechCloneUploadTimeout   = 120 * time.Second
	speechCloneCloneTimeout    = 120 * time.Second
	speechCloneDeleteTimeout   = 30 * time.Second
	speechCloneDemoTimeout     = 30 * time.Second
	speechCloneVoicePriceMax   = 1000000000000
	speechCloneDisplayMaxRunes = 64
)

// speechCloneInput is the validated multipart creation request. The sample is
// on a private temporary file; only its metadata is carried here.
type speechCloneInput struct {
	Alias        string
	DisplayName  string
	DemoText     string
	Consent      string
	SamplePath   string
	SampleFormat string
	SampleMS     int64
	SampleBytes  int64
	SampleSHA256 string
	KeyID        string
}

// speechCloneCreationRole maps the tenant role to the creation permission. Only
// administrators and developers may create; finance is read-only for every
// clone mutation (design §4.1).
func speechCloneCreationRole(role string) bool {
	return role == "administrator" || role == "developer"
}

// validSpeechCloneDisplayName trims the name, requires 1-64 Unicode code points
// and rejects NUL/CR/LF and other control characters. The name is private to the
// creator; it never enters the shared ledger.
func validSpeechCloneDisplayName(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" || utf8.RuneCountInString(value) > speechCloneDisplayMaxRunes || !utf8.ValidString(value) {
		return "", false
	}
	for _, character := range value {
		if character < 0x20 || character == 0x7f {
			return "", false
		}
	}
	return value, true
}

// speechCloneDemoText trims the preview text and applies the 1-10000 code point
// bound.
func speechCloneDemoText(value string) (string, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", "speech_clone_demo_text_required"
	}
	if speechCharacterCount(value) > speechCloneDemoTextMax {
		return "", "speech_clone_demo_text_too_long"
	}
	return value, ""
}

// newSpeechCloneVoiceID returns "mrvc" + 24 lowercase hex characters (28
// letters/digits total). It satisfies the public 8-256 character, letters-first,
// no-trailing-separator contract and is generated server-side only.
func newSpeechCloneVoiceID() string {
	buffer := make([]byte, 12)
	if _, err := rand.Read(buffer); err != nil {
		panic(err)
	}
	return "mrvc" + hex.EncodeToString(buffer)
}

// speechCloneVoiceIDFormat defends the same public contract for any id read
// back from storage before it is sent to the provider.
func speechCloneVoiceIDFormat(value string) bool {
	if len(value) < 8 || len(value) > 256 {
		return false
	}
	first := value[0]
	if !(first >= 'a' && first <= 'z' || first >= 'A' && first <= 'Z') {
		return false
	}
	last := value[len(value)-1]
	if last == '-' || last == '_' {
		return false
	}
	for index := 0; index < len(value); index++ {
		character := value[index]
		if !(character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || character == '-' || character == '_') {
			return false
		}
	}
	return true
}

// speechCloneFingerprint is the key-scoped idempotency fingerprint. It includes
// the creator so a shared key cannot replay another user's private record.
func speechCloneFingerprint(tenantID, creatorID, alias, displayName, demoText, sampleSHA256 string, sampleBytes int64) []byte {
	return digest("speech.clone:" + tenantID + ":" + creatorID + ":" + alias + ":" + displayName + ":" + string(digest(demoText)) + ":" + speechCloneConsent + ":" + sampleSHA256 + ":" + formatMicro(sampleBytes))
}

// speechCloneInFlightStates are the states the partial unique index treats as an
// in-flight creation; a repeated identical form converges on the existing row.
func speechCloneInFlight(state string) bool {
	switch state {
	case "accepted", "uploading", "uploaded", "cloning", "fetching_demo":
		return true
	}
	return false
}

// speechCloneUsable reports whether a stored voice may be used for a new
// synthesis. delete_unknown is deliberately excluded: the provider outcome is
// unknown, so the product refuses to spend against it (design §4.4).
func speechCloneUsable(state string) bool {
	return state == "ready" || state == "delete_failed"
}

// speechVoiceEntryRefusal is the one ownership-and-entry rule for a private
// voice supplied to a synthesis request. The synchronous entry accepts the
// caller's own voice (availability is re-checked separately); the streamed and
// background entries refuse it before any provider call (design D-1). Another
// owner's voice is uniformly not_found so its existence never leaks. Both
// speech admissions share this decision rather than re-deriving it.
func speechVoiceEntryRefusal(access speechVoiceAccess, streamed, background bool) string {
	switch access {
	case speechVoiceForeign:
		return "not_found"
	case speechVoiceOwned:
		if streamed || background {
			return "voice_mode_unsupported"
		}
	}
	return ""
}

// speechCloneDeletable reports the states from which a deletion may start.
// delete_unknown is retried with a new operation id: the previous provider
// outcome is unknown, not proof that the voice was removed.
func speechCloneDeletable(state string) bool {
	return state == "ready" || state == "delete_failed" || state == "delete_unknown"
}

// speechCloneRetryDelay is the exponential cleanup backoff: 30s, 2m, 10m, then
// one hour, capped at one hour.
func speechCloneRetryDelay(attempts int64) time.Duration {
	switch {
	case attempts <= 1:
		return 30 * time.Second
	case attempts == 2:
		return 2 * time.Minute
	case attempts == 3:
		return 10 * time.Minute
	default:
		return time.Hour
	}
}

// speechCloneStatusForCode maps a locally produced clone code to an HTTP status.
func speechCloneStatusForCode(code string) int {
	switch code {
	case "not_found", "model_unavailable":
		return 404
	case "unauthorized":
		return 401
	case "forbidden", "model_forbidden", "tenant_paused":
		return 403
	case "speech_clone_disabled", "speech_clone_candidate_required", "speech_clone_consent_required",
		"speech_clone_sample_required", "speech_clone_sample_format_invalid", "speech_clone_sample_too_large",
		"speech_clone_sample_too_short", "speech_clone_sample_too_long", "speech_clone_sample_corrupt",
		"speech_clone_display_name_invalid", "speech_clone_demo_text_required", "speech_clone_demo_text_too_long",
		"voice_unavailable", "voice_model_mismatch", "voice_upstream_unavailable", "voice_mode_unsupported",
		"delete_in_progress", "speech_clone_abandon_unavailable", "speech_clone_check_unavailable",
		"speech_price_required", "idempotency_conflict", "speech_clone_conflict":
		return 409
	case "storage_unavailable":
		return 503
	}
	return 400
}

// speechCloneCleanupDue decides whether one stored sample-file retry time is
// due. The lifecycle owns this wall-clock comparison; the store only returns
// the state selector rows, so the retry cadence lives in one place
// (architecture review: gateway_request_lifecycle).
func speechCloneCleanupDue(retryAt *string, now time.Time) bool {
	if retryAt == nil {
		return true
	}
	retained, err := time.Parse(time.RFC3339Nano, *retryAt)
	return err == nil && !now.Before(retained)
}
