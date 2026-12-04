package relay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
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
	// Billed records whether the provider call reached an established
	// streaming response body. Settlement uses it to decide whether an unknown
	// fee must stay pending (design §4.3).
	Billed bool
}

// speechProvider is the provider seam. Adapters own the network/protocol
// implementation; the API only holds this interface.
type speechProvider interface {
	Voices(ctx context.Context) ([]speechVoice, error)
	Synthesize(ctx context.Context, input speechSynthesisInput) (speechSynthesisResult, error)
	// SynthesizeStream performs the one streamed call, forwarding decoded MP3
	// deltas to emit. The established callback fires exactly once when the
	// provider's streaming body is confirmed, so the runtime can mark the
	// request as possibly billable before any audio arrives.
	SynthesizeStream(ctx context.Context, input speechSynthesisInput, emit func([]byte) error, established func()) (speechSynthesisResult, error)
}

// speechProviderFailure reports a typed provider verdict. Code is a product
// error-dictionary code; Auth marks failures that invalidate the voice cache.
// Billed marks a failure after the streamed response body was established, so
// the lifecycle keeps an unknown fee pending instead of claiming no charge.
type speechProviderFailure struct {
	Code    string
	Message string
	Auth    bool
	Status  int
	Billed  bool
}

func (failure *speechProviderFailure) Error() string {
	return "speech provider rejected the request: " + failure.Message
}

// minimaxSpeech implements speechProvider over one configured upstream. The
// outbound policy is carried so link admissibility (SupplierLink) is decided by
// the operator's policy module, never by the wire adapter itself.
type minimaxSpeech struct {
	client  *http.Client
	baseURL string
	token   string
	policy  Policy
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
	return &minimaxSpeech{client: server.client, baseURL: strings.TrimSuffix(upstream.URL, "/"), token: token, policy: server.Config.Policy}, nil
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

// SynthesizeStream performs the single streamed provider call (design §4). The
// upstream answers text/event-stream whose data events carry hex audio with
// data.status 1 (segment) or 2 (terminal). Segments are forwarded as decoded;
// the terminal event's aggregated audio is ignored once any segment was
// emitted, so the same bytes are never played twice. Only a terminal event with
// business success is a complete success. Every other outcome is a typed
// failure; no automatic retry exists.
func (provider *minimaxSpeech) SynthesizeStream(ctx context.Context, input speechSynthesisInput, emit func([]byte) error, established func()) (speechSynthesisResult, error) {
	ctx, cancel := context.WithTimeout(ctx, speechStreamTimeout)
	defer cancel()
	payload := map[string]any{
		"model":         input.ProviderModel,
		"text":          input.Text,
		"stream":        true,
		"output_format": "hex",
		"stream_options": map[string]any{
			"exclude_aggregated_audio": true,
		},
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
	encoded, err := json.Marshal(payload)
	if err != nil {
		return speechSynthesisResult{}, &speechProviderFailure{Code: "provider_invalid_params", Message: "request encoding failed"}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, provider.baseURL+"/t2a_v2", bytes.NewReader(encoded))
	if err != nil {
		return speechSynthesisResult{}, &speechProviderFailure{Code: "provider_invalid_params", Message: "request creation failed"}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "text/event-stream")
	request.Header.Set("Accept-Encoding", "identity")
	request.Header.Set("Authorization", "Bearer "+provider.token)
	request.Header.Set("User-Agent", speechProviderUserAgent)
	response, err := provider.client.Do(request)
	if err != nil {
		return speechSynthesisResult{}, speechStreamTransportFailure(ctx, err, false)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, speechResponseMaxBytes))
		return speechSynthesisResult{}, speechFailureFromHTTP(response.StatusCode, body)
	}
	// The stream body is only established with the documented content type; a
	// 200 JSON answer is a business rejection with no stream body, so it never
	// counts as possibly billed.
	if contentType := response.Header.Get("Content-Type"); !strings.HasPrefix(contentType, "text/event-stream") {
		body, _ := io.ReadAll(io.LimitReader(response.Body, speechResponseMaxBytes))
		// A 200 JSON answer is a business rejection, not playable audio: map
		// its base_resp through the same provider dictionary. Only a body with
		// no business verdict is a malformed stream.
		var envelope struct {
			BaseResp speechBaseResp `json:"base_resp"`
		}
		if json.Unmarshal(body, &envelope) == nil && envelope.BaseResp.StatusCode != 0 {
			code := speechProviderCode(envelope.BaseResp.StatusCode)
			if code == "" {
				code = "provider_error"
			}
			return speechSynthesisResult{}, &speechProviderFailure{Code: code, Message: sanitizeProviderMessage(envelope.BaseResp.StatusMsg), Auth: code == "provider_auth_failed"}
		}
		return speechSynthesisResult{}, &speechProviderFailure{Code: "provider_stream_invalid", Message: "provider did not answer an event stream"}
	}
	result := speechSynthesisResult{AudioFormat: "mp3", Billed: true}
	if established != nil {
		established()
	}

	var idleFired atomic.Bool
	idle := time.AfterFunc(speechStreamIdleTimeout, func() {
		idleFired.Store(true)
		cancel()
	})
	defer idle.Stop()

	reader := bufio.NewReaderSize(response.Body, 64<<10)
	var data strings.Builder
	eventBytes := 0
	emitted := false
	for {
		line, readErr := reader.ReadString('\n')
		if len(line) > 0 {
			idle.Reset(speechStreamIdleTimeout)
			eventBytes += len(line)
			if eventBytes > speechStreamEventMaxBytes {
				return result, &speechProviderFailure{Code: "provider_stream_invalid", Message: "event exceeds the size bound", Billed: true}
			}
			trimmed := strings.TrimRight(line, "\r\n")
			switch {
			case trimmed == "":
				if data.Len() > 0 {
					segment, usage, trace, format, terminal, failure := speechStreamEvent(data.String())
					data.Reset()
					eventBytes = 0
					if trace != "" {
						result.TraceID = trace
					}
					if format != "" {
						result.AudioFormat = format
					}
					if usage != nil {
						result.UsageCharacters = usage
					}
					if failure != nil {
						failure.Billed = true
						return result, failure
					}
					if segment != nil {
						// Only the first emitted segment is structurally
						// checked; later MP3 frames are forwarded untouched.
						if !emitted && !speechMP3(segment) {
							return result, &speechProviderFailure{Code: "provider_audio_invalid", Message: "stream does not start with MP3", Billed: true}
						}
						// A terminal aggregated segment is only kept when no
						// segment was ever emitted, so audio never repeats.
						if !terminal || !emitted {
							emitted = true
							if err := emit(segment); err != nil {
								return result, err
							}
							result.Audio = append(result.Audio, segment...)
						}
					}
					if terminal {
						if len(result.Audio) == 0 {
							return result, &speechProviderFailure{Code: "provider_stream_incomplete", Message: "provider stream ended without audio", Billed: true}
						}
						return result, nil
					}
				}
			case strings.HasPrefix(trimmed, "data:"):
				value := strings.TrimPrefix(trimmed, "data:")
				value = strings.TrimPrefix(value, " ")
				if data.Len() > 0 {
					data.WriteByte('\n')
				}
				data.WriteString(value)
			}
		}
		if readErr != nil {
			if idleFired.Load() || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return result, &speechProviderFailure{Code: "provider_timeout", Message: "provider stream went idle", Billed: true}
			}
			if errors.Is(readErr, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				return result, readErr
			}
			if errors.Is(readErr, io.EOF) {
				return result, &speechProviderFailure{Code: "provider_stream_incomplete", Message: "provider stream ended before the terminal event", Billed: true}
			}
			return result, speechStreamTransportFailure(ctx, readErr, true)
		}
	}
}

// speechStreamEvent decodes one SSE data payload. It returns the audio segment
// to forward (nil for events without new audio), the receipt fields, whether
// the event terminates the stream and one typed failure. A terminal (status=2)
// event's aggregated audio is only accepted when the stream never delivered a
// segment (the caller enforces that).
func speechStreamEvent(raw string) ([]byte, *int64, string, string, bool, *speechProviderFailure) {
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
	if json.Unmarshal([]byte(raw), &answer) != nil {
		return nil, nil, "", "", false, &speechProviderFailure{Code: "provider_stream_invalid", Message: "invalid event JSON"}
	}
	if answer.BaseResp.StatusCode != 0 {
		code := speechProviderCode(answer.BaseResp.StatusCode)
		if code == "" {
			code = "provider_error"
		}
		return nil, nil, answer.TraceID, answer.ExtraInfo.AudioFormat, false, &speechProviderFailure{Code: code, Message: sanitizeProviderMessage(answer.BaseResp.StatusMsg), Auth: code == "provider_auth_failed"}
	}
	var usage *int64
	if len(answer.ExtraInfo.UsageCharacters) > 0 {
		var characters int64
		if json.Unmarshal(answer.ExtraInfo.UsageCharacters, &characters) == nil && characters >= 0 {
			usage = &characters
		}
	}
	switch answer.Data.Status {
	case 1, 2:
		terminal := answer.Data.Status == 2
		if answer.Data.Audio == "" {
			return nil, usage, answer.TraceID, answer.ExtraInfo.AudioFormat, terminal, nil
		}
		limit := speechStreamEventMaxBytes
		if terminal {
			limit = speechAudioMaxBytes
		}
		segment, ok := decodeSpeechHexChunk(answer.Data.Audio, limit)
		if !ok {
			return nil, usage, answer.TraceID, answer.ExtraInfo.AudioFormat, terminal, &speechProviderFailure{Code: "provider_stream_invalid", Message: "invalid audio hex"}
		}
		return segment, usage, answer.TraceID, answer.ExtraInfo.AudioFormat, terminal, nil
	default:
		return nil, usage, answer.TraceID, answer.ExtraInfo.AudioFormat, false, &speechProviderFailure{Code: "provider_stream_invalid", Message: fmt.Sprintf("data.status=%d", answer.Data.Status)}
	}
}

// speechStreamTransportFailure classifies a streamed transport error. A context
// cancel that reached the provider is returned unchanged so the lifecycle can
// distinguish a user stop from an upstream failure.
func speechStreamTransportFailure(ctx context.Context, err error, billed bool) *speechProviderFailure {
	if errors.Is(ctx.Err(), context.Canceled) {
		return &speechProviderFailure{Code: "stream_stopped", Message: "provider stream cancelled", Billed: billed}
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "timeout") || strings.Contains(err.Error(), "deadline") {
		return &speechProviderFailure{Code: "provider_timeout", Message: "provider request timed out", Billed: billed}
	}
	return &speechProviderFailure{Code: "provider_unavailable", Message: "provider connection failed", Billed: billed}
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
