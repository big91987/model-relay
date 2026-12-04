package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// MiniMax voice-clone adapter (design §7). Contract facts come from the public
// documentation cited by the requirements: POST /files/upload with
// purpose=voice_clone, POST /voice_clone with an integer file_id and a
// server-generated voice_id, POST /delete_voice with voice_type=voice_cloning,
// POST /files/delete with an integer file_id and purpose=voice_clone, and
// POST /get_voice with voice_type=voice_cloning for a read-only existence check.
// The adapter owns every wire detail and classifies each answer as definite
// success, definite rejection or unknown; the lifecycle only maps that verdict.

// cloneProvider returns the narrow clone adapter bound to the job's upstream.
// Construction stays here, so the lifecycle never names a concrete adapter type.
func (server *Server) cloneProvider(upstreamID int64) (speechCloneProvider, error) {
	return server.speechAdapterFor(upstreamID)
}

var _ speechCloneProvider = (*minimaxSpeech)(nil)

// speechCloneOutcome is one classified provider answer. Unknown means the
// provider may have acted: the product must never retry automatically and must
// record the unknown result instead of claiming success or failure.
type speechCloneOutcome struct {
	OK      bool
	Unknown bool
	Code    string
	Message string
	Status  int
	Auth    bool
}

func cloneRejected(code, message string, status int) speechCloneOutcome {
	return speechCloneOutcome{Code: code, Message: sanitizeProviderMessage(message), Status: status, Auth: code == "provider_auth_failed"}
}

func cloneUnknown(message string) speechCloneOutcome {
	return speechCloneOutcome{Unknown: true, Code: "speech_clone_provider_unknown", Message: sanitizeProviderMessage(message)}
}

// cloneHTTPVerdict classifies a non-2xx HTTP status for the clone endpoints.
// The stored diagnostic is a fixed product classification: the provider's
// status_msg is deliberately not read, because it is free text that can echo
// request content (design §7.2).
func cloneHTTPVerdict(status int, body []byte) speechCloneOutcome {
	_ = body
	if status >= 500 {
		return cloneUnknown("provider returned a server error")
	}
	return cloneRejected(speechHTTPCode(status), "provider rejected the request", status)
}

// cloneBusinessVerdict maps a 2xx answer with base_resp.status_code != 0 to a
// definite rejection, or "" for business success. Only the numeric business
// code is stored; status_msg never reaches storage or a projection.
func cloneBusinessVerdict(base speechBaseResp) speechCloneOutcome {
	if base.StatusCode == 0 {
		return speechCloneOutcome{}
	}
	code := speechProviderCode(base.StatusCode)
	if code == "" {
		code = "provider_error"
	}
	return cloneRejected(code, "provider rejected the request", 200)
}

// uploadSample sends the private sample file as multipart/form-data with
// purpose=voice_clone. The generic fixed filename never uses the user's name.
func (provider *minimaxSpeech) uploadSample(ctx context.Context, path, format string) (string, speechCloneOutcome) {
	ctx, cancel := context.WithTimeout(ctx, speechCloneUploadTimeout)
	defer cancel()
	file, err := os.Open(path)
	if err != nil {
		return "", cloneRejected("speech_clone_sample_required", "sample file unavailable", 0)
	}
	defer file.Close()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("purpose", "voice_clone")
	filename := "sample." + format
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return "", cloneRejected("provider_invalid_params", "upload encoding failed", 0)
	}
	if _, err := io.Copy(part, io.LimitReader(file, speechCloneSampleMaxBytes+1)); err != nil {
		return "", cloneUnknown("sample upload read failed")
	}
	if err := writer.Close(); err != nil {
		return "", cloneRejected("provider_invalid_params", "upload encoding failed", 0)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.baseURL+"/files/upload", &body)
	if err != nil {
		return "", cloneRejected("provider_invalid_params", "upload request creation failed", 0)
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+provider.token)
	request.Header.Set("User-Agent", speechProviderUserAgent)
	response, err := provider.client.Do(request)
	if err != nil {
		return "", cloneTransportVerdict(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, speechResponseMaxBytes+1))
	if err != nil {
		return "", cloneUnknown("upload response could not be read")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", cloneHTTPVerdict(response.StatusCode, data)
	}
	var answer struct {
		BaseResp speechBaseResp `json:"base_resp"`
		File     struct {
			FileID json.Number `json:"file_id"`
		} `json:"file"`
	}
	if json.Unmarshal(data, &answer) != nil {
		return "", cloneUnknown("upload response was not readable")
	}
	if verdict := cloneBusinessVerdict(answer.BaseResp); verdict.Code != "" {
		return "", verdict
	}
	fileID := strings.TrimSpace(answer.File.FileID.String())
	parsed, parseErr := strconv.ParseInt(fileID, 10, 64)
	if fileID == "" || parseErr != nil || parsed <= 0 {
		return "", cloneUnknown("upload response is missing an integer file id")
	}
	return strconv.FormatInt(parsed, 10), speechCloneOutcome{OK: true, Status: response.StatusCode}
}

// cloneVoice performs the single voice-clone call. The returned result carries
// the provider receipt fields; demo_audio is kept only in memory by the caller.
type speechCloneResult struct {
	DemoURL         string
	UsageCharacters *int64
	TraceID         string
	Extra           string
}

func (provider *minimaxSpeech) cloneVoice(ctx context.Context, fileID, voiceID, text, model string) (speechCloneResult, speechCloneOutcome) {
	ctx, cancel := context.WithTimeout(ctx, speechCloneCloneTimeout)
	defer cancel()
	numeric, err := strconv.ParseInt(fileID, 10, 64)
	if err != nil || numeric <= 0 {
		return speechCloneResult{}, cloneRejected("speech_clone_creation_unknown", "stored file id is not an integer", 0)
	}
	payload := map[string]any{"file_id": numeric, "voice_id": voiceID, "text": text, "model": model}
	encoded, _ := json.Marshal(payload)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.baseURL+"/voice_clone", bytes.NewReader(encoded))
	if err != nil {
		return speechCloneResult{}, cloneRejected("provider_invalid_params", "clone request creation failed", 0)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+provider.token)
	request.Header.Set("User-Agent", speechProviderUserAgent)
	response, err := provider.client.Do(request)
	if err != nil {
		return speechCloneResult{}, cloneTransportVerdict(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, speechResponseMaxBytes+1))
	if err != nil {
		return speechCloneResult{}, cloneUnknown("clone response could not be read")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return speechCloneResult{}, cloneHTTPVerdict(response.StatusCode, data)
	}
	var answer struct {
		BaseResp speechBaseResp `json:"base_resp"`
		DemoURL  string         `json:"demo_audio"`
		TraceID  string         `json:"trace_id"`
		Extra    struct {
			UsageCharacters json.RawMessage `json:"usage_characters"`
		} `json:"extra_info"`
	}
	if json.Unmarshal(data, &answer) != nil {
		return speechCloneResult{}, cloneUnknown("clone response was not readable")
	}
	if verdict := cloneBusinessVerdict(answer.BaseResp); verdict.Code != "" {
		return speechCloneResult{}, verdict
	}
	result := speechCloneResult{DemoURL: strings.TrimSpace(answer.DemoURL), TraceID: answer.TraceID}
	if len(answer.Extra.UsageCharacters) > 0 {
		var usage int64
		if json.Unmarshal(answer.Extra.UsageCharacters, &usage) == nil && usage >= 0 {
			result.UsageCharacters = &usage
		}
	}
	return result, speechCloneOutcome{OK: true, Status: response.StatusCode}
}

// deleteVoice removes a cloned voice. Success requires HTTP 2xx and
// base_resp.status_code=0; the identifier is not reusable afterwards.
func (provider *minimaxSpeech) deleteVoice(ctx context.Context, voiceID string) speechCloneOutcome {
	ctx, cancel := context.WithTimeout(ctx, speechCloneDeleteTimeout)
	defer cancel()
	payload := map[string]any{"voice_id": voiceID, "voice_type": "voice_cloning"}
	return provider.cloneAction(ctx, "/delete_voice", payload)
}

// deleteFile removes the uploaded sample file. The request must carry the
// integer file_id and purpose=voice_clone; a response file_id, when present,
// must match. Only HTTP 2xx plus base_resp.status_code=0 is success.
func (provider *minimaxSpeech) deleteFile(ctx context.Context, fileID string) speechCloneOutcome {
	ctx, cancel := context.WithTimeout(ctx, speechCloneDeleteTimeout)
	defer cancel()
	numeric, err := strconv.ParseInt(fileID, 10, 64)
	if err != nil || numeric <= 0 {
		return cloneRejected("provider_invalid_params", "stored file id is not an integer", 0)
	}
	body, status, outcome := provider.clonePost(ctx, "/files/delete", map[string]any{"file_id": numeric, "purpose": "voice_clone"})
	if outcome.Code != "" || outcome.OK {
		return outcome
	}
	var answer struct {
		BaseResp speechBaseResp `json:"base_resp"`
		FileID   json.Number    `json:"file_id"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return cloneUnknown("file deletion response was not readable")
	}
	if verdict := cloneBusinessVerdict(answer.BaseResp); verdict.Code != "" {
		return verdict
	}
	if value := strings.TrimSpace(answer.FileID.String()); value != "" {
		parsed, parseErr := strconv.ParseInt(value, 10, 64)
		if parseErr != nil || parsed != numeric {
			return cloneRejected("provider_error", "file deletion response id mismatch", status)
		}
	}
	return speechCloneOutcome{OK: true, Status: status}
}

// cloneAction posts one JSON action and requires business success.
func (provider *minimaxSpeech) cloneAction(ctx context.Context, path string, payload map[string]any) speechCloneOutcome {
	body, status, outcome := provider.clonePost(ctx, path, payload)
	if outcome.Code != "" || outcome.OK {
		return outcome
	}
	var answer struct {
		BaseResp speechBaseResp `json:"base_resp"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return cloneUnknown("provider action response was not readable")
	}
	if verdict := cloneBusinessVerdict(answer.BaseResp); verdict.Code != "" {
		return verdict
	}
	return speechCloneOutcome{OK: true, Status: status}
}

// clonePost posts JSON and returns the raw body/status or a terminal outcome.
// OK is false and Code is empty only for a 2xx body the caller must parse.
func (provider *minimaxSpeech) clonePost(ctx context.Context, path string, payload map[string]any) ([]byte, int, speechCloneOutcome) {
	encoded, _ := json.Marshal(payload)
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.baseURL+path, bytes.NewReader(encoded))
	if err != nil {
		return nil, 0, cloneRejected("provider_invalid_params", "request creation failed", 0)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+provider.token)
	request.Header.Set("User-Agent", speechProviderUserAgent)
	response, err := provider.client.Do(request)
	if err != nil {
		return nil, 0, cloneTransportVerdict(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, speechResponseMaxBytes+1))
	if err != nil {
		return nil, response.StatusCode, cloneUnknown("provider response could not be read")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, response.StatusCode, cloneHTTPVerdict(response.StatusCode, body)
	}
	return body, response.StatusCode, speechCloneOutcome{}
}

// listCloneVoices returns the voice ids the provider lists for voice_cloning.
// The response structure is not asserted by the public contract reviewed for
// this change, so any object carrying a matching voice_id string is accepted;
// a shape that cannot be read is a typed failure, never an empty success.
func (provider *minimaxSpeech) listCloneVoices(ctx context.Context) ([]string, speechCloneOutcome) {
	ctx, cancel := context.WithTimeout(ctx, speechCloneDeleteTimeout)
	defer cancel()
	body, status, outcome := provider.clonePost(ctx, "/get_voice", map[string]any{"voice_type": "voice_cloning"})
	if outcome.Code != "" || outcome.OK {
		return nil, outcome
	}
	var envelope struct {
		BaseResp speechBaseResp `json:"base_resp"`
	}
	if json.Unmarshal(body, &envelope) != nil {
		return nil, cloneUnknown("voice listing response was not readable")
	}
	if verdict := cloneBusinessVerdict(envelope.BaseResp); verdict.Code != "" {
		return nil, verdict
	}
	var document any
	if json.Unmarshal(body, &document) != nil {
		return nil, cloneUnknown("voice listing was not readable")
	}
	ids := []string{}
	collectVoiceIDs(document, &ids)
	_ = status
	return ids, speechCloneOutcome{OK: true, Status: status}
}

// collectVoiceIDs walks a decoded provider document and collects voice_id
// strings. It is bounded by the already-limited response size.
func collectVoiceIDs(value any, ids *[]string) {
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			if key == "voice_id" {
				if text, ok := child.(string); ok && text != "" {
					*ids = append(*ids, text)
				}
				continue
			}
			collectVoiceIDs(child, ids)
		}
	case []any:
		for _, child := range typed {
			collectVoiceIDs(child, ids)
		}
	}
}

// fetchDemo downloads the provider's preview URL. The URL is admitted by the
// operator's outbound policy and used once; it is never stored, logged or
// projected, and the request carries no provider credential.
func (provider *minimaxSpeech) fetchDemo(ctx context.Context, rawURL string) ([]byte, speechCloneOutcome) {
	link, err := provider.policy.SupplierLink(rawURL, provider.baseURL)
	if err != nil {
		return nil, cloneRejected("speech_clone_demo_unavailable", "demo link is not admissible", 0)
	}
	ctx, cancel := context.WithTimeout(ctx, speechCloneDemoTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, cloneRejected("speech_clone_demo_unavailable", "demo request creation failed", 0)
	}
	request.Header.Set("User-Agent", speechProviderUserAgent)
	response, err := provider.client.Do(request)
	if err != nil {
		return nil, cloneRejected("speech_clone_demo_unavailable", "demo download failed", 0)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, cloneRejected("speech_clone_demo_unavailable", "demo download was rejected", response.StatusCode)
	}
	if response.ContentLength > speechAudioMaxBytes {
		return nil, cloneRejected("speech_clone_demo_unavailable", "demo exceeds the product bound", response.StatusCode)
	}
	data, readErr := io.ReadAll(io.LimitReader(response.Body, speechAudioMaxBytes+1))
	if readErr != nil || len(data) > speechAudioMaxBytes {
		return nil, cloneRejected("speech_clone_demo_unavailable", "demo download was interrupted or too large", response.StatusCode)
	}
	if !speechMP3(data) {
		return nil, cloneRejected("speech_clone_demo_unavailable", "demo is not a playable MP3", response.StatusCode)
	}
	return data, speechCloneOutcome{OK: true, Status: response.StatusCode}
}

// cloneTransportVerdict classifies a transport error. A timeout or connection
// failure is unknown for a mutation: the provider may have processed it.
func cloneTransportVerdict(err error) speechCloneOutcome {
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "timeout") || strings.Contains(err.Error(), "deadline") {
		return cloneUnknown("provider request timed out")
	}
	return cloneUnknown("provider connection failed")
}

var _ = time.Second
