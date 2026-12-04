package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// MiniMax voice-design adapter (issue #184, design §7). Contract facts come
// from the public documentation the requirements cite: POST /v1/voice_design
// with prompt and preview_text (preview_text at most 500 characters) returning
// one vendor-generated voice_id and a hexadecimal trial_audio; POST /v1/get_voice
// with voice_type=voice_generation listing the account's visible generated
// voices; POST /v1/delete_voice with voice_type=voice_generation and the exact
// voice_id. The adapter owns every wire detail and classifies each answer as
// definite success, definite rejection or unknown. For this capability a
// missing base_resp is unknown, never implicit success (design R5).

// designProvider returns the narrow design adapter bound to the row's upstream.
func (server *Server) designProvider(upstreamID int64) (speechDesignProvider, error) {
	return server.speechAdapterFor(upstreamID)
}

var _ speechDesignProvider = (*minimaxSpeech)(nil)

// speechDesignResult is one positive design receipt. Trial is kept only in
// memory by the lifecycle and decoded there; it is never stored or projected.
type speechDesignResult struct {
	VoiceID         string
	Trial           string
	UsageCharacters *int64
	TraceID         string
}

func designRejected(code, message string, status int) speechDesignOutcome {
	return speechDesignOutcome{Code: code, Message: sanitizeProviderMessage(message), Status: status, Auth: code == "provider_auth_failed"}
}

func designUnknown(message string) speechDesignOutcome {
	return speechDesignOutcome{Unknown: true, Code: "speech_design_provider_unknown", Message: sanitizeProviderMessage(message)}
}

// designOutcomeFromVerdict adapts the shared verdict rules. Any unclassifiable
// answer is unknown for this capability, including a missing base_resp.
func designOutcomeFromVerdict(verdict speechProviderVerdict, requiredBaseResp bool, baseRespPresent bool) speechDesignOutcome {
	if verdict.Unknown {
		return designUnknown(verdict.Message)
	}
	if verdict.Code != "" {
		return designRejected(verdict.Code, verdict.Message, verdict.Status)
	}
	if requiredBaseResp && !baseRespPresent {
		return designUnknown("provider response is missing base_resp")
	}
	return speechDesignOutcome{OK: true, Status: verdict.Status}
}

// designPost posts one JSON action and returns the raw 2xx body. Non-2xx and
// transport failures come back as a terminal outcome.
func (provider *minimaxSpeech) designPost(ctx context.Context, path string, payload map[string]any, timeout time.Duration) ([]byte, int, speechDesignOutcome) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	encoded, _ := json.Marshal(payload)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.baseURL+path, bytes.NewReader(encoded))
	if err != nil {
		return nil, 0, designRejected("provider_invalid_params", "request creation failed", 0)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+provider.token)
	request.Header.Set("User-Agent", speechProviderUserAgent)
	response, err := provider.client.Do(request)
	if err != nil {
		verdict := speechVerdictForTransport(err)
		return nil, 0, designUnknown(verdict.Message)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, speechDesignResponseMaxBytes+1))
	if err != nil {
		return nil, response.StatusCode, designUnknown("provider response could not be read")
	}
	if len(body) > speechDesignResponseMaxBytes {
		return nil, response.StatusCode, designUnknown("provider response exceeds the product bound")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		verdict := speechVerdictForHTTP(response.StatusCode)
		if verdict.Unknown {
			return nil, response.StatusCode, designUnknown(verdict.Message)
		}
		return nil, response.StatusCode, designRejected(verdict.Code, verdict.Message, response.StatusCode)
	}
	return body, response.StatusCode, speechDesignOutcome{}
}

// designVoice performs the single voice-design call. It never sends a custom
// voice_id: the vendor generates one.
func (provider *minimaxSpeech) designVoice(ctx context.Context, prompt, previewText string) (speechDesignResult, speechDesignOutcome) {
	body, status, outcome := provider.designPost(ctx, "/voice_design", map[string]any{"prompt": prompt, "preview_text": previewText}, speechDesignTimeout)
	if outcome.Code != "" || outcome.Unknown || outcome.OK {
		return speechDesignResult{}, outcome
	}
	var document map[string]json.RawMessage
	if json.Unmarshal(body, &document) != nil {
		return speechDesignResult{}, designUnknown("design response was not readable")
	}
	result := speechDesignResult{}
	if raw, ok := document["voice_id"]; ok {
		var voiceID string
		_ = json.Unmarshal(raw, &voiceID)
		if speechDesignVoiceIDValid(voiceID) {
			result.VoiceID = strings.TrimSpace(voiceID)
		}
	}
	baseRaw, basePresent := document["base_resp"]
	if basePresent {
		var base speechBaseResp
		if json.Unmarshal(baseRaw, &base) != nil {
			return speechDesignResult{}, designUnknown("design business status was not readable")
		}
		if verdict := speechVerdictForBusiness(base.StatusCode); verdict.Code != "" {
			return speechDesignResult{}, designRejected(verdict.Code, verdict.Message, status)
		}
	}
	// A missing base_resp cannot be distinguished from a zero-value success, so
	// the design capability requires its presence (design R5, D-4). The parsed
	// voice id (when readable) is still returned so the row can be reconciled by
	// the explicit read-only check; it never activates the candidate by itself.
	if !basePresent {
		return result, designUnknown("design response is missing base_resp")
	}
	if result.VoiceID == "" {
		return speechDesignResult{}, designUnknown("design response is missing a usable voice id")
	}
	if raw, ok := document["trial_audio"]; ok {
		var trial string
		if json.Unmarshal(raw, &trial) == nil {
			result.Trial = strings.TrimSpace(trial)
		}
	}
	if raw, ok := document["trace_id"]; ok {
		var trace string
		if json.Unmarshal(raw, &trace) == nil {
			result.TraceID = trace
		}
	}
	if raw, ok := document["extra_info"]; ok {
		var extra struct {
			UsageCharacters json.RawMessage `json:"usage_characters"`
		}
		if json.Unmarshal(raw, &extra) == nil && len(extra.UsageCharacters) > 0 {
			var usage int64
			if json.Unmarshal(extra.UsageCharacters, &usage) == nil && usage >= 0 {
				result.UsageCharacters = &usage
			}
		}
	}
	return result, speechDesignOutcome{OK: true, Status: status}
}

// deleteDesignVoice removes one generated voice. Success requires HTTP 2xx and
// base_resp.status_code=0; a missing base_resp is unknown.
func (provider *minimaxSpeech) deleteDesignVoice(ctx context.Context, voiceID string) speechDesignOutcome {
	body, status, outcome := provider.designPost(ctx, "/delete_voice", map[string]any{"voice_id": voiceID, "voice_type": "voice_generation"}, speechDesignDeleteTimeout)
	if outcome.Code != "" || outcome.Unknown || outcome.OK {
		return outcome
	}
	var document map[string]json.RawMessage
	if json.Unmarshal(body, &document) != nil {
		return designUnknown("delete response was not readable")
	}
	baseRaw, present := document["base_resp"]
	if !present {
		return designUnknown("delete response is missing base_resp")
	}
	var base speechBaseResp
	if json.Unmarshal(baseRaw, &base) != nil {
		return designUnknown("delete business status was not readable")
	}
	if verdict := speechVerdictForBusiness(base.StatusCode); verdict.Code != "" {
		return designRejected(verdict.Code, verdict.Message, status)
	}
	return speechDesignOutcome{OK: true, Status: status}
}

// listDesignVoices lists the account's generated voices. Only the
// voice_generation array is read; a missing or unreadable array is a typed
// failure, never an empty success (the account may simply not have activated a
// candidate yet, which is normal per the public contract).
func (provider *minimaxSpeech) listDesignVoices(ctx context.Context) ([]string, speechDesignOutcome) {
	body, status, outcome := provider.designPost(ctx, "/get_voice", map[string]any{"voice_type": "voice_generation"}, speechDesignCheckTimeout)
	if outcome.Code != "" || outcome.Unknown || outcome.OK {
		return nil, outcome
	}
	var document map[string]json.RawMessage
	if json.Unmarshal(body, &document) != nil {
		return nil, designUnknown("voice listing response was not readable")
	}
	baseRaw, present := document["base_resp"]
	if !present {
		return nil, designUnknown("voice listing response is missing base_resp")
	}
	var base speechBaseResp
	if json.Unmarshal(baseRaw, &base) != nil {
		return nil, designUnknown("voice listing business status was not readable")
	}
	if verdict := speechVerdictForBusiness(base.StatusCode); verdict.Code != "" {
		return nil, designRejected(verdict.Code, verdict.Message, status)
	}
	raw, ok := document["voice_generation"]
	if !ok {
		return nil, designUnknown("voice listing is missing the voice_generation array")
	}
	var entries []struct {
		VoiceID string `json:"voice_id"`
	}
	if json.Unmarshal(raw, &entries) != nil {
		return nil, designUnknown("voice_generation array was not readable")
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		if value := strings.TrimSpace(entry.VoiceID); value != "" {
			ids = append(ids, value)
		}
	}
	return ids, speechDesignOutcome{OK: true, Status: status}
}
