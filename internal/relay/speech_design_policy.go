package relay

import (
	"strings"
	"time"
	"unicode/utf8"
)

// Voice-design policy (issue #184, design §4/§6). The frozen local rules for
// the description entry, the model capability declaration, the candidate state
// vocabulary, trial-audio decoding and error mapping. It never touches
// http.Request, a provider wire or SQL; storage, lifecycle, worker and
// transport adapt to it. The public MiniMax contract is POST /v1/voice_design
// (prompt, preview_text; preview_text at most 500 characters), POST
// /v1/get_voice with voice_type=voice_generation and POST /v1/delete_voice with
// voice_type=voice_generation.

const (
	// speechDesignIntervalDefault is the production worker cadence; tests inject
	// a shorter interval or drive the processing entry point directly.
	speechDesignIntervalDefault = 2 * time.Second
	speechDesignBatch           = 2
	speechDesignPromptMaxRunes  = 2000
	speechDesignPreviewMaxRunes = 500
	speechDesignDisplayMaxRunes = 64
	speechDesignVoicePriceMax   = 1000000000000
	speechDesignTimeout         = 120 * time.Second
	speechDesignDeleteTimeout   = 30 * time.Second
	speechDesignCheckTimeout    = 30 * time.Second
	// speechDesignResponseMaxBytes bounds the provider envelope; 20 MiB of trial
	// audio is roughly 40 MiB as lowercase hexadecimal plus the JSON envelope.
	speechDesignResponseMaxBytes = 48 << 20
	// speechDesignTrialMaxBytes is the decoded playable-audio bound, shared with
	// the existing speech audio rule.
	speechDesignVoiceIDMax = 256
)

// speechDesignInput is the decoded creation request. Description and preview
// text stay in memory only; storage seals them once and the worker consumes
// them once.
type speechDesignInput struct {
	Alias       string `json:"alias"`
	Prompt      string `json:"prompt"`
	PreviewText string `json:"preview_text"`
	DisplayName string `json:"display_name"`
}

// speechDesignCreationRole maps the tenant role to the creation permission.
// Finance is read-only for every design mutation.
func speechDesignCreationRole(role string) bool {
	return role == "administrator" || role == "developer"
}

// validSpeechDesignDisplayName trims the name, requires 1-64 Unicode code
// points and rejects control characters. An empty name is valid and stored as
// the empty string; the projection then uses a neutral label that never
// contains user text.
func validSpeechDesignDisplayName(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" || utf8.RuneCountInString(value) > speechDesignDisplayMaxRunes || !utf8.ValidString(value) {
		return "", false
	}
	for _, character := range value {
		if character < 0x20 || character == 0x7f {
			return "", false
		}
	}
	return value, true
}

// speechDesignDisplayLabel is the projection label. A blank display name
// becomes a neutral system identifier derived from the request id; it never
// includes the description or the preview text.
func speechDesignDisplayLabel(displayName, requestID string) string {
	if displayName != "" {
		return displayName
	}
	short := requestID
	if len(short) > 8 {
		short = short[:8]
	}
	return "设计音色 · " + short
}

// speechDesignValidation trims and bounds the three user inputs. It returns the
// stored/used values and the product error code ("" when valid).
func speechDesignValidation(input speechDesignInput) (display, prompt, preview, code string) {
	display = ""
	if raw := strings.TrimSpace(input.DisplayName); raw != "" {
		value, ok := validSpeechDesignDisplayName(raw)
		if !ok {
			return "", "", "", "speech_design_display_name_invalid"
		}
		display = value
	}
	prompt = strings.TrimSpace(input.Prompt)
	if prompt == "" {
		return "", "", "", "speech_design_prompt_required"
	}
	if speechCharacterCount(prompt) > speechDesignPromptMaxRunes {
		return "", "", "", "speech_design_prompt_too_long"
	}
	preview = strings.TrimSpace(input.PreviewText)
	if preview == "" {
		return "", "", "", "speech_design_preview_required"
	}
	if speechCharacterCount(preview) > speechDesignPreviewMaxRunes {
		return "", "", "", "speech_design_preview_too_long"
	}
	return display, prompt, preview, ""
}

// speechDesignFingerprint is the key-scoped idempotency fingerprint. It carries
// only digests of the two sensitive texts and the display name.
func speechDesignFingerprint(tenantID, creatorID, alias, displayName, prompt, preview string) []byte {
	displayDigest := digest(displayName)
	return digest("speech.design:" + tenantID + ":" + creatorID + ":" + alias + ":" + string(displayDigest) + ":" + string(digest(prompt)) + ":" + string(digest(preview)))
}

// speechDesignInFlight reports whether a design state refuses a second
// in-flight creation for the same identical form.
func speechDesignInFlight(state string) bool {
	switch state {
	case "accepted", "generating", "previewing":
		return true
	}
	return false
}

// speechDesignUsable reports whether a candidate may be selected or used for a
// new synthesis. delete_unknown is deliberately excluded: the provider outcome
// is unknown, so the product refuses to spend against it.
func speechDesignUsable(state string) bool {
	return state == "ready" || state == "delete_failed"
}

// speechDesignDeletable reports the states from which a deletion may start.
// delete_unknown is retried with a new operation id.
func speechDesignDeletable(state string) bool {
	return state == "ready" || state == "delete_failed" || state == "delete_unknown"
}

// speechDesignVoiceIDValid defends the stored provider-generated identifier
// before it is sent back to the provider.
func speechDesignVoiceIDValid(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > speechDesignVoiceIDMax || !utf8.ValidString(value) {
		return false
	}
	for _, character := range value {
		if character < 0x20 || character == 0x7f {
			return false
		}
	}
	return true
}

// decodeSpeechDesignTrial decodes the provider's hexadecimal trial audio and
// requires a playable MP3/WAV/M4A container with a positive duration. The
// 10-second to 5-minute clone sample bounds do not apply to a short preview.
// A failure never changes the candidate's success; the caller records the demo
// as unavailable.
func decodeSpeechDesignTrial(value string) ([]byte, string, string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, "", "speech_design_demo_unavailable"
	}
	if len(value) > speechAudioMaxBytes*2+2 {
		return nil, "", "speech_design_trial_too_large"
	}
	decoded, ok := decodeSpeechHexChunk(value, speechAudioMaxBytes)
	if !ok {
		return nil, "", "speech_design_trial_invalid"
	}
	format, duration, ok := speechCloneProbe(decoded)
	if !ok || duration <= 0 {
		return nil, "", "speech_design_trial_invalid"
	}
	return decoded, format, ""
}

// speechDesignStatusForCode maps a locally produced design code to an HTTP
// status, mirroring the clone mapping.
func speechDesignStatusForCode(code string) int {
	switch code {
	case "not_found", "model_unavailable":
		return 404
	case "unauthorized":
		return 401
	case "forbidden", "model_forbidden", "tenant_paused":
		return 403
	case "speech_design_disabled", "speech_design_candidate_required",
		"speech_design_prompt_required", "speech_design_prompt_too_long",
		"speech_design_preview_required", "speech_design_preview_too_long",
		"speech_design_display_name_invalid",
		"speech_design_conflict", "speech_design_not_selected", "speech_design_check_unavailable",
		"idempotency_conflict", "speech_design_creation_unknown", "speech_design_interrupted",
		"speech_design_demo_unavailable", "speech_design_trial_invalid", "speech_design_trial_too_large",
		"speech_design_delete_unknown", "speech_design_deleted",
		"voice_unavailable", "voice_model_mismatch", "voice_upstream_unavailable", "voice_mode_unsupported",
		"speech_price_required", "delete_in_progress", "speech_audio_expired", "speech_audio_unavailable",
		"route_candidate_required":
		return 409
	case "storage_unavailable":
		return 503
	}
	return 400
}
