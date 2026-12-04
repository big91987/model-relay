package relay

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// MiniMax asynchronous long-text speech wire (issue #180, design §7). The
// public guide fixes the three calls: POST /t2a_async_v2 returns a task_id,
// GET /query/t2a_async_query_v2?task_id=... reports the task state, and
// GET /files/retrieve_content?file_id=... returns a time-limited download URL.
// The adapter owns every wire detail; classification stays honest — an outcome
// the product cannot confirm is "unknown", never a guessed acceptance or
// rejection.

type speechAsyncSubmitResult struct {
	TaskID  string
	TraceID string
}

// speechAsyncQueryResult is the typed provider answer. State is the product's
// frozen vocabulary derived by speechAsyncProviderState; an unrecognized
// provider string never reaches this struct (it is a temporary failure).
type speechAsyncQueryResult struct {
	State           string
	FileID          string
	UsageCharacters *int64
	TraceID         string
	ProviderState   string
	ProviderMessage string
	ProviderCode    string
}

// speechAsyncProvider is the provider seam used by the submit lifecycle and the
// poll worker. Query and Retrieve receive only the upstream bound to the task
// and the identifiers stored with it.
type speechAsyncProvider interface {
	Submit(ctx context.Context, input speechSynthesisInput) (speechAsyncSubmitResult, error)
	Query(ctx context.Context, taskID string) (speechAsyncQueryResult, error)
	Retrieve(ctx context.Context, fileID string) ([]byte, error)
}

// speechAsyncRejection is a definite business/HTTP refusal from the submit call.
// Only this class settles as failed with a released reservation.
type speechAsyncRejection struct {
	Code    string
	Message string
	Status  int
}

func (rejection *speechAsyncRejection) Error() string {
	return "speech async provider rejected the submission: " + rejection.Message
}

// speechAsyncUnknown is the honest "we cannot tell whether the provider
// accepted" outcome: transport failure, timeout, 5xx, malformed success, or a
// success without a task id. The task becomes submit_unknown and is never
// resubmitted automatically.
type speechAsyncUnknown struct {
	Reason string
}

func (unknown *speechAsyncUnknown) Error() string { return unknown.Reason }

// speechAsyncTemporary marks a temporary query/fetch failure. The worker keeps
// the last known state and retries with backoff until the fetch window ends.
type speechAsyncTemporary struct {
	Message string
}

func (temporary *speechAsyncTemporary) Error() string { return temporary.Message }

// speechAsyncPermanent marks an explicit terminal provider answer observed
// while querying or fetching (task expired/not found, file gone).
type speechAsyncPermanent struct {
	Code    string
	Message string
}

func (permanent *speechAsyncPermanent) Error() string { return permanent.Message }

// speechAsyncGet performs one authenticated JSON GET.
func (provider *minimaxSpeech) speechAsyncGet(ctx context.Context, path string, limit int64) ([]byte, int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, provider.baseURL+path, nil)
	if err != nil {
		return nil, 0, err
	}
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

// Submit performs the single asynchronous submission. HTTP 2xx with business
// success and a non-empty task_id is the only acceptance.
func (provider *minimaxSpeech) Submit(ctx context.Context, input speechSynthesisInput) (speechAsyncSubmitResult, error) {
	ctx, cancel := context.WithTimeout(ctx, speechAsyncSubmitTimeout)
	defer cancel()
	payload := map[string]any{
		"model": input.ProviderModel,
		"text":  input.Text,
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
	body, status, err := provider.post(ctx, "/t2a_async_v2", payload, speechResponseMaxBytes)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "timeout") || strings.Contains(err.Error(), "deadline") {
			return speechAsyncSubmitResult{}, &speechAsyncUnknown{Reason: "provider_timeout"}
		}
		return speechAsyncSubmitResult{}, &speechAsyncUnknown{Reason: "provider_unavailable"}
	}
	if status >= 500 {
		// A 5xx never proves the provider did not accept the submission.
		return speechAsyncSubmitResult{}, &speechAsyncUnknown{Reason: "provider_unavailable"}
	}
	var answer struct {
		TaskID   string         `json:"task_id"`
		TraceID  string         `json:"trace_id"`
		BaseResp speechBaseResp `json:"base_resp"`
	}
	parseErr := json.Unmarshal(body, &answer)
	if status < 200 || status >= 300 {
		message := answer.BaseResp.StatusMsg
		if message == "" {
			message = fmt.Sprintf("HTTP %d", status)
		}
		code := speechHTTPCode(status)
		switch {
		case status == 400:
			code = "provider_invalid_params"
		case status == 413:
			code = "speech_async_too_long"
		}
		return speechAsyncSubmitResult{}, &speechAsyncRejection{Code: code, Message: sanitizeProviderMessage(message), Status: status}
	}
	if parseErr != nil {
		return speechAsyncSubmitResult{}, &speechAsyncUnknown{Reason: "provider_response_invalid"}
	}
	if answer.BaseResp.StatusCode != 0 {
		code := speechProviderCode(answer.BaseResp.StatusCode)
		if code == "" {
			code = "provider_error"
		}
		return speechAsyncSubmitResult{}, &speechAsyncRejection{Code: code, Message: sanitizeProviderMessage(answer.BaseResp.StatusMsg), Status: status}
	}
	if strings.TrimSpace(answer.TaskID) == "" {
		return speechAsyncSubmitResult{}, &speechAsyncUnknown{Reason: "provider_response_invalid"}
	}
	return speechAsyncSubmitResult{TaskID: answer.TaskID, TraceID: answer.TraceID}, nil
}

// Query reads the task state. An unknown status string or a malformed answer is
// a temporary failure (the last known state stays); a definite Failed/Expired
// status is returned to the worker for the terminal mapping.
func (provider *minimaxSpeech) Query(ctx context.Context, taskID string) (speechAsyncQueryResult, error) {
	ctx, cancel := context.WithTimeout(ctx, speechAsyncQueryTimeout)
	defer cancel()
	body, status, err := provider.speechAsyncGet(ctx, "/query/t2a_async_query_v2?task_id="+url.QueryEscape(taskID), speechResponseMaxBytes)
	if err != nil {
		return speechAsyncQueryResult{}, &speechAsyncTemporary{Message: "provider query transport failed"}
	}
	if status == http.StatusNotFound || status == http.StatusGone {
		return speechAsyncQueryResult{}, &speechAsyncPermanent{Code: "provider_task_expired", Message: "provider does not serve this task"}
	}
	if status < 200 || status >= 300 {
		return speechAsyncQueryResult{}, &speechAsyncTemporary{Message: speechHTTPCode(status)}
	}
	var answer struct {
		Status    string         `json:"status"`
		FileID    string         `json:"file_id"`
		TraceID   string         `json:"trace_id"`
		BaseResp  speechBaseResp `json:"base_resp"`
		ExtraInfo struct {
			UsageCharacters json.RawMessage `json:"usage_characters"`
		} `json:"extra_info"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return speechAsyncQueryResult{}, &speechAsyncTemporary{Message: "provider_response_invalid"}
	}
	if answer.BaseResp.StatusCode != 0 {
		return speechAsyncQueryResult{}, &speechAsyncTemporary{Message: sanitizeProviderMessage(answer.BaseResp.StatusMsg)}
	}
	state, ok := speechAsyncProviderState(answer.Status)
	if !ok {
		// Never guess a mapping for a status the product has not frozen.
		return speechAsyncQueryResult{}, &speechAsyncTemporary{Message: "provider_response_invalid"}
	}
	result := speechAsyncQueryResult{State: state, FileID: strings.TrimSpace(answer.FileID), TraceID: answer.TraceID, ProviderState: sanitizeProviderMessage(answer.Status)}
	if len(answer.ExtraInfo.UsageCharacters) > 0 {
		var characters int64
		if json.Unmarshal(answer.ExtraInfo.UsageCharacters, &characters) == nil && characters >= 0 {
			result.UsageCharacters = &characters
		}
	}
	if state == speechAsyncProviderFailed {
		result.ProviderCode = "provider_error"
		result.ProviderMessage = sanitizeProviderMessage(answer.BaseResp.StatusMsg)
	}
	if state == speechAsyncProviderExpired {
		result.ProviderCode = "provider_task_expired"
		result.ProviderMessage = "provider task expired"
	}
	return result, nil
}

// Retrieve resolves the provider download link and pulls the bytes into memory.
// The link is used once and never stored, logged or projected. Only HTTPS is
// accepted; the download request carries no provider credential.
func (provider *minimaxSpeech) Retrieve(ctx context.Context, fileID string) ([]byte, error) {
	metaCtx, cancel := context.WithTimeout(ctx, speechAsyncRetrieveTime)
	defer cancel()
	body, status, err := provider.speechAsyncGet(metaCtx, "/files/retrieve_content?file_id="+url.QueryEscape(fileID), speechResponseMaxBytes)
	if err != nil {
		return nil, &speechAsyncTemporary{Message: "provider file lookup transport failed"}
	}
	if status == http.StatusNotFound || status == http.StatusGone {
		return nil, &speechAsyncPermanent{Code: "provider_result_unavailable", Message: "provider file is no longer available"}
	}
	if status < 200 || status >= 300 {
		return nil, &speechAsyncTemporary{Message: speechHTTPCode(status)}
	}
	var answer struct {
		File struct {
			DownloadURL string `json:"download_url"`
		} `json:"file"`
		DownloadURL string         `json:"download_url"`
		BaseResp    speechBaseResp `json:"base_resp"`
	}
	if json.Unmarshal(body, &answer) != nil {
		return nil, &speechAsyncTemporary{Message: "provider_response_invalid"}
	}
	if answer.BaseResp.StatusCode != 0 {
		return nil, &speechAsyncTemporary{Message: sanitizeProviderMessage(answer.BaseResp.StatusMsg)}
	}
	downloadURL := strings.TrimSpace(answer.File.DownloadURL)
	if downloadURL == "" {
		downloadURL = strings.TrimSpace(answer.DownloadURL)
	}
	// Link admissibility belongs to the operator's outbound policy, not to this
	// wire adapter. The policy admits HTTPS everywhere and HTTP only for this
	// task's own bound upstream when it is itself HTTP (controlled/test or
	// self-hosted); it never widens cleartext to another private target. Dial
	// still enforces reachability when the download connects (architecture
	// review: gateway_upstream_separation; design §7.2).
	link, linkErr := provider.policy.SupplierLink(downloadURL, provider.baseURL)
	if linkErr != nil {
		return nil, &speechAsyncPermanent{Code: "provider_result_unavailable", Message: "provider download link is invalid"}
	}
	downloadCtx, cancelDownload := context.WithTimeout(ctx, speechAsyncDownloadTime)
	defer cancelDownload()
	request, requestErr := http.NewRequestWithContext(downloadCtx, http.MethodGet, link, nil)
	if requestErr != nil {
		return nil, &speechAsyncTemporary{Message: "provider download request failed"}
	}
	request.Header.Set("User-Agent", speechProviderUserAgent)
	response, responseErr := provider.client.Do(request)
	if responseErr != nil {
		return nil, &speechAsyncTemporary{Message: "provider download transport failed"}
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound || response.StatusCode == http.StatusGone {
		return nil, &speechAsyncPermanent{Code: "provider_result_unavailable", Message: "provider download link expired"}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, &speechAsyncTemporary{Message: speechHTTPCode(response.StatusCode)}
	}
	if response.ContentLength > speechAudioMaxBytes {
		return nil, &speechAsyncPermanent{Code: "provider_result_unavailable", Message: "provider audio exceeds the product bound"}
	}
	data, readErr := io.ReadAll(io.LimitReader(response.Body, speechAudioMaxBytes+1))
	if readErr != nil {
		return nil, &speechAsyncTemporary{Message: "provider download interrupted"}
	}
	if len(data) > speechAudioMaxBytes {
		return nil, &speechAsyncPermanent{Code: "provider_result_unavailable", Message: "provider audio exceeds the product bound"}
	}
	if !speechMP3(data) {
		return nil, &speechAsyncTemporary{Message: "provider audio is not a playable MP3"}
	}
	return data, nil
}

// speechAsyncProviderFor binds the async seam to one task-owned upstream.
func (server *Server) speechAsyncProviderFor(upstreamID int64) (speechAsyncProvider, error) {
	adapter, err := server.speechAdapterFor(upstreamID)
	if err != nil {
		return nil, err
	}
	return adapter, nil
}
