package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// The MiniMax v2 speech adapter (design §2.1/§2.4). Contract facts come from
// the official public documentation the requirements cite: T2A v2 posts to
// {base}/t2a_v2 with a Bearer identity and returns data.audio hex,
// data.status=2, base_resp.status_code=0 and extra_info.usage_characters; the
// system voice catalogue posts {voice_type:"system"} to {base}/get_voice and
// answers system_voice[] with voice_id/voice_name. The adapter owns every wire
// detail; the API and accounting layers only see the typed results below.

const (
	speechVoiceTimeout      = 30 * time.Second
	speechSynthesisTimeout  = 120 * time.Second
	speechProviderUserAgent = "model-relay-controller"
)

type speechVoice struct {
	ID   string `json:"voice_id"`
	Name string `json:"voice_name"`
}

type speechSynthesisInput struct {
	ProviderModel string
	Text          string
	VoiceID       string
	Params        speechParams
}

type speechSynthesisResult struct {
	Audio           []byte
	AudioFormat     string
	UsageCharacters *int64
	TraceID         string
}

// speechProvider is the provider seam. Adapters own the network/protocol
// implementation; the API only holds this interface.
type speechProvider interface {
	Voices(ctx context.Context) ([]speechVoice, error)
	Synthesize(ctx context.Context, input speechSynthesisInput) (speechSynthesisResult, error)
}

// speechProviderFailure reports a typed provider verdict. Code is a product
// error-dictionary code; Auth marks failures that invalidate the voice cache.
type speechProviderFailure struct {
	Code    string
	Message string
	Auth    bool
	Status  int
}

func (failure *speechProviderFailure) Error() string {
	return "speech provider rejected the request: " + failure.Message
}

// minimaxSpeech implements speechProvider over one configured upstream.
type minimaxSpeech struct {
	client  *http.Client
	baseURL string
	token   string
}

// speechAdapterFor is the single construction site: it resolves the upstream,
// unseals the credential and binds the base URL, mirroring videoAdapterFor.
func (server *Server) speechAdapterFor(upstreamID int64) (*minimaxSpeech, error) {
	upstream, err := server.Store.upstreamByID(upstreamID)
	if err != nil {
		return nil, errors.New("upstream configuration could not be read")
	}
	token, err := unseal(server.Store.Key, upstream.Encrypted, upstreamAAD(upstream.ID, upstream.URL))
	if err != nil {
		return nil, errors.New("upstream credential could not be read")
	}
	return &minimaxSpeech{client: server.client, baseURL: strings.TrimSuffix(upstream.URL, "/"), token: token}, nil
}

func (server *Server) speechProviderFor(upstreamID int64) (speechProvider, error) {
	return server.speechAdapterFor(upstreamID)
}

func (provider *minimaxSpeech) post(ctx context.Context, path string, body any, limit int64) ([]byte, int, error) {
	encoded, err := json.Marshal(body)
	if err != nil {
		return nil, 0, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.baseURL+path, strings.NewReader(string(encoded)))
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+provider.token)
	request.Header.Set("User-Agent", speechProviderUserAgent)
	response, err := provider.client.Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, response.StatusCode, err
	}
	if int64(len(data)) > limit {
		return nil, response.StatusCode, errors.New("provider response too large")
	}
	return data, response.StatusCode, nil
}

// speechBaseResp is the shared MiniMax business-status shell.
type speechBaseResp struct {
	StatusCode int    `json:"status_code"`
	StatusMsg  string `json:"status_msg"`
}

func speechFailureFromHTTP(status int, body []byte) *speechProviderFailure {
	var envelope struct {
		BaseResp speechBaseResp `json:"base_resp"`
	}
	_ = json.Unmarshal(body, &envelope)
	message := envelope.BaseResp.StatusMsg
	if message == "" {
		message = fmt.Sprintf("HTTP %d", status)
	}
	code := speechHTTPCode(status)
	return &speechProviderFailure{Code: code, Message: sanitizeProviderMessage(message), Auth: code == "provider_auth_failed", Status: status}
}

// Voices queries the system voice catalogue. A valid empty list is a success;
// malformed or business-rejected answers are typed failures.
func (provider *minimaxSpeech) Voices(ctx context.Context) ([]speechVoice, error) {
	ctx, cancel := context.WithTimeout(ctx, speechVoiceTimeout)
	defer cancel()
	body, status, err := provider.post(ctx, "/get_voice", map[string]any{"voice_type": "system"}, speechResponseMaxBytes)
	if err != nil {
		return nil, speechTransportFailure(err)
	}
	if status < 200 || status >= 300 {
		return nil, speechFailureFromHTTP(status, body)
	}
	var answer struct {
		BaseResp    speechBaseResp `json:"base_resp"`
		SystemVoice []speechVoice  `json:"system_voice"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return nil, &speechProviderFailure{Code: "provider_voice_invalid", Message: "invalid voice listing"}
	}
	if answer.BaseResp.StatusCode != 0 {
		code := speechProviderCode(answer.BaseResp.StatusCode)
		if code == "" || code == "provider_error" {
			code = "provider_voice_invalid"
		}
		return nil, &speechProviderFailure{Code: code, Message: sanitizeProviderMessage(answer.BaseResp.StatusMsg), Auth: code == "provider_auth_failed"}
	}
	voices := []speechVoice{}
	for _, voice := range answer.SystemVoice {
		if voice.ID == "" || !validSpeechVoiceID(voice.ID) {
			continue
		}
		voices = append(voices, speechVoice{ID: voice.ID, Name: sanitizeVoiceName(voice.Name)})
	}
	return voices, nil
}

func sanitizeVoiceName(name string) string {
	name = strings.TrimSpace(name)
	if len(name) > 128 {
		name = name[:128]
	}
	return name
}

// Synthesize performs the single allowed provider call. Every non-success
// answer is a typed failure; no automatic retry exists.
func (provider *minimaxSpeech) Synthesize(ctx context.Context, input speechSynthesisInput) (speechSynthesisResult, error) {
	ctx, cancel := context.WithTimeout(ctx, speechSynthesisTimeout)
	defer cancel()
	payload := map[string]any{
		"model":         input.ProviderModel,
		"text":          input.Text,
		"stream":        false,
		"output_format": "hex",
		"voice_setting": map[string]any{
			"voice_id": input.VoiceID,
			"speed":    input.Params.Speed,
			"vol":      input.Params.Vol,
			"pitch":    input.Params.Pitch,
		},
		"audio_setting": map[string]any{
			"format":      "mp3",
			"sample_rate": 32000,
			"bitrate":     128000,
			"channel":     1,
		},
	}
	body, status, err := provider.post(ctx, "/t2a_v2", payload, speechResponseMaxBytes)
	if err != nil {
		return speechSynthesisResult{}, speechTransportFailure(err)
	}
	if status < 200 || status >= 300 {
		return speechSynthesisResult{}, speechFailureFromHTTP(status, body)
	}
	var answer struct {
		BaseResp speechBaseResp `json:"base_resp"`
		Data     struct {
			Audio  string `json:"audio"`
			Status int    `json:"status"`
		} `json:"data"`
		TraceID   string `json:"trace_id"`
		ExtraInfo struct {
			AudioFormat     string          `json:"audio_format"`
			UsageCharacters json.RawMessage `json:"usage_characters"`
		} `json:"extra_info"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return speechSynthesisResult{}, &speechProviderFailure{Code: "provider_error", Message: "invalid synthesis response"}
	}
	if answer.BaseResp.StatusCode != 0 {
		code := speechProviderCode(answer.BaseResp.StatusCode)
		if code == "" {
			code = "provider_error"
		}
		return speechSynthesisResult{}, &speechProviderFailure{Code: code, Message: sanitizeProviderMessage(answer.BaseResp.StatusMsg), Auth: code == "provider_auth_failed"}
	}
	if answer.Data.Status != 2 {
		return speechSynthesisResult{}, &speechProviderFailure{Code: "provider_audio_invalid", Message: fmt.Sprintf("data.status=%d", answer.Data.Status)}
	}
	audio, ok := decodeSpeechHex(answer.Data.Audio)
	if !ok {
		return speechSynthesisResult{}, &speechProviderFailure{Code: "provider_audio_invalid", Message: "audio hex or MP3 invalid"}
	}
	result := speechSynthesisResult{Audio: audio, AudioFormat: answer.ExtraInfo.AudioFormat, TraceID: answer.TraceID}
	if len(answer.ExtraInfo.UsageCharacters) > 0 {
		var characters int64
		if json.Unmarshal(answer.ExtraInfo.UsageCharacters, &characters) == nil && characters >= 0 {
			result.UsageCharacters = &characters
		}
	}
	return result, nil
}

// speechTransportFailure classifies a transport error: a deadline is a
// provider timeout, everything else an unavailable provider.
func speechTransportFailure(err error) *speechProviderFailure {
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "timeout") || strings.Contains(err.Error(), "deadline") {
		return &speechProviderFailure{Code: "provider_timeout", Message: "provider request timed out"}
	}
	return &speechProviderFailure{Code: "provider_unavailable", Message: "provider connection failed"}
}

// speechFailureStatus maps a provider failure code to the product HTTP status.
func speechFailureStatus(code string) int {
	if code == "provider_timeout" {
		return http.StatusGatewayTimeout
	}
	return http.StatusBadGateway
}

// speechUsageCharacters is the JSON projection helper for an optional count.
func speechUsageCharacters(value *int64) any {
	if value == nil {
		return nil
	}
	return strconv.FormatInt(*value, 10)
}
