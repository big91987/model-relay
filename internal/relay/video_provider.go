package relay

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// The MiniMax v2 video adapter (decision D-1: only the v2 generation this
// milestone). Contract facts come from the official public documentation the
// requirements cite (platform.minimax.io video-generation v2 create/query,
// retrieved 2026-12): create posts to {base}/video_generation, query reads
// {base}/query/video_generation/{task_id}, success carries content.url (a
// time-limited link) and usage.total_seconds, failures carry an error object
// with a numeric code. The adapter owns all provider wire detail; task and
// worker layers only see the typed results below.

const (
	videoCreateTimeout   = 30 * time.Second
	videoQueryTimeout    = 30 * time.Second
	videoDownloadTimeout = 120 * time.Second
	// providerMessageLimit truncates provider failure text stored for
	// diagnosis (design §3.2).
	providerMessageLimit = 512
)

type videoCreateInput struct {
	ProviderModel string
	Prompt        string
	Image         []byte // nil for pure text-to-video
	ImageFormat   string // jpeg|png|webp when Image is set
	Duration      *int
	Resolution    string
	Ratio         string
	GenerateAudio *bool
}

type videoCreateResult struct {
	ProviderTaskID string
}

type videoQueryResult struct {
	State           string // queued|running|succeeded|failed|cancelled
	URL             string // content.url when succeeded
	UsageSeconds    *int64
	ProviderCode    string
	ProviderMessage string
}

// videoProvider is the generation seam. Adapters own the network/protocol
// implementation (architecture review contract); only this interface touches
// task state, so a future v1 adapter is a local addition.
type videoProvider interface {
	Create(ctx context.Context, input videoCreateInput) (videoCreateResult, error)
	Query(ctx context.Context, providerTaskID string) (videoQueryResult, error)
}

// videoProviderFailure reports a definite provider decision on create: the
// task was rejected, the product maps Code to a dictionary reason plus a
// correction path, and no automatic retry exists (decision D-5).
type videoProviderFailure struct {
	Code    string
	Message string
}

func (e *videoProviderFailure) Error() string {
	return "video provider rejected the task: " + e.Message
}

// videoProviderTemporary reports transport-level ambiguity on create: the
// provider may or may not have created the task, so the row must become
// create_unknown, not failed (AC-4.2).
type videoProviderTemporary struct {
	Message string
}

func (e *videoProviderTemporary) Error() string {
	return e.Message
}

// errVideoTaskUnqueryable is the typed sentinel for a task the provider no
// longer serves (outside the 7-day query window): the worker flags
// query_expired without inventing a terminal state (AC-5.3, decision D-7).
var errVideoTaskUnqueryable = errors.New("video task is no longer queryable")

// minimaxVideo implements videoProvider over one MiniMax-compatible v2 base
// URL with a bearer credential. Requests go through the server's shared
// client so the egress policy (loopback test authority, private allowlist)
// applies unchanged. It is constructed only by videoAdapterFor below; task
// and worker code hold the seam interfaces (videoProvider,
// videoArtifactFetcher), never this concrete type.
type minimaxVideo struct {
	client  *http.Client
	baseURL string
	token   string
}

// videoAdapterFor is the single construction site for a provider adapter: it
// resolves the configured upstream, unseals its credential and binds the base
// URL. Every caller of a provider capability goes through one of the two
// interface factories under it, so wiring detail (credential unseal, URL
// normalization) lives in exactly one place (architecture review:
// gateway_upstream_separation).
func (server *Server) videoAdapterFor(upstreamID int64) (*minimaxVideo, error) {
	upstream, err := server.Store.upstreamByID(upstreamID)
	if err != nil {
		return nil, errors.New("upstream configuration could not be read")
	}
	token, err := unseal(server.Store.Key, upstream.Encrypted, upstreamAAD(upstream.ID, upstream.URL))
	if err != nil {
		return nil, errors.New("upstream credential could not be read")
	}
	return &minimaxVideo{client: server.client, baseURL: strings.TrimSuffix(upstream.URL, "/"), token: token}, nil
}

// videoProviderFor returns the generation seam for one bound upstream.
func (server *Server) videoProviderFor(upstreamID int64) (videoProvider, error) {
	return server.videoAdapterFor(upstreamID)
}

// videoArtifactFetcher is the artifact transfer seam: adapters own fetching
// produced bytes from a time-limited provider link, and artifact policy code
// holds only this interface.
type videoArtifactFetcher interface {
	download(ctx context.Context, url string) ([]byte, error)
}

// videoFetcherFor resolves the upstream a task is bound to and returns the
// artifact transfer seam for it.
func (server *Server) videoFetcherFor(taskID string) (videoArtifactFetcher, error) {
	upstreamID, err := videoTaskUpstream(server.Store.DB, taskID)
	if err != nil {
		return nil, errors.New("artifact upstream could not be prepared")
	}
	return server.videoAdapterFor(upstreamID)
}

func (provider *minimaxVideo) newRequest(ctx context.Context, method, url string, body io.Reader) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+provider.token)
	request.Header.Set("Accept", "application/json")
	return request, nil
}

// videoImageMime maps a stored image format to the MIME of its base64 data URL.
func videoImageMime(format string) string {
	switch format {
	case "png":
		return "image/png"
	case "webp":
		return "image/webp"
	default:
		return "image/jpeg"
	}
}

// providerCodeFor maps raw provider codes to product dictionary codes. The
// same table serves create and query paths (design §4.8).
func providerCodeFor(raw string) string {
	switch raw {
	case "1026", "1027":
		return "video_content_rejected"
	case "1008":
		return "provider_balance_insufficient"
	case "1004":
		return "provider_auth_failed"
	case "1002", "429":
		return "provider_rate_limited"
	case "2013":
		return "provider_invalid_params"
	default:
		return "provider_error"
	}
}

// providerStatusCode maps an HTTP status without a parsable internal code to
// the documented provider code family, so unknown shells still land in the
// right correction path.
func providerStatusCode(status int) string {
	switch status {
	case 401:
		return "1004"
	case 402:
		return "1008"
	case 422:
		return "1026"
	case 429:
		return "1002"
	default:
		return ""
	}
}

// oaiError mirrors the documented v2 error shell; the internal numeric code
// travels in the message suffix, for example "invalid (2013)".
type oaiError struct {
	Error struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error"`
}

// parseInternalCode extracts the trailing "(code)" from a provider message.
func parseInternalCode(message string) string {
	open := strings.LastIndex(message, "(")
	if open < 0 || !strings.HasSuffix(message, ")") {
		return ""
	}
	code := message[open+1 : len(message)-1]
	for _, character := range code {
		if character < '0' || character > '9' {
			return ""
		}
	}
	return code
}

func errorTypeCode(kind string) string {
	switch kind {
	case "authorized_error":
		return "1004"
	case "insufficient_balance_error":
		return "1008"
	case "rate_limit_error":
		return "1002"
	case "unprocessable_entity_error":
		return "1026"
	case "bad_request_error":
		return "2013"
	default:
		return ""
	}
}

// readProviderError parses an HTTP error body; unknown shells degrade to a
// provider_error mapping with the status-derived family.
func readProviderError(data []byte, status int) *videoProviderFailure {
	var shell oaiError
	if err := json.Unmarshal(data, &shell); err == nil && shell.Error.Message != "" {
		code := parseInternalCode(shell.Error.Message)
		if code == "" {
			code = errorTypeCode(shell.Error.Type)
		}
		if code == "" {
			code = providerStatusCode(status)
		}
		if code == "" {
			code = "5000"
		}
		return &videoProviderFailure{Code: providerCodeFor(code), Message: truncateProviderMessage(shell.Error.Message)}
	}
	code := providerStatusCode(status)
	if code == "" {
		code = "5000"
	}
	return &videoProviderFailure{Code: providerCodeFor(code), Message: fmt.Sprintf("HTTP %d", status)}
}

func truncateProviderMessage(message string) string {
	messages := []rune(strings.TrimSpace(message))
	if len(messages) > providerMessageLimit {
		return string(messages[:providerMessageLimit])
	}
	return string(messages)
}

func (provider *minimaxVideo) Create(ctx context.Context, input videoCreateInput) (videoCreateResult, error) {
	items := []map[string]any{{"type": "text", "text": input.Prompt}}
	if input.Image != nil {
		items = append(items, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": "data:" + videoImageMime(input.ImageFormat) + ";base64," + base64.StdEncoding.EncodeToString(input.Image)},
			"role":      "first_frame",
		})
	}
	body := map[string]any{"model": input.ProviderModel, "content": items, "response_format": "flat"}
	if input.Duration != nil {
		body["duration"] = *input.Duration
	}
	if input.Resolution != "" {
		body["resolution"] = input.Resolution
	}
	if input.Ratio != "" {
		body["ratio"] = input.Ratio
	}
	if input.GenerateAudio != nil {
		body["generate_audio"] = *input.GenerateAudio
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		return videoCreateResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, videoCreateTimeout)
	defer cancel()
	request, err := provider.newRequest(ctx, http.MethodPost, provider.baseURL+"/video_generation", bytes.NewReader(encoded))
	if err != nil {
		return videoCreateResult{}, &videoProviderTemporary{Message: "provider request could not be built"}
	}
	response, err := provider.client.Do(request)
	if err != nil {
		return videoCreateResult{}, &videoProviderTemporary{Message: "provider create did not complete: " + err.Error()}
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return videoCreateResult{}, &videoProviderTemporary{Message: "provider create response could not be read"}
	}
	if response.StatusCode != 200 {
		failure := readProviderError(data, response.StatusCode)
		return videoCreateResult{}, failure
	}
	var payload struct {
		TaskID string `json:"task_id"`
	}
	if json.Unmarshal(data, &payload) != nil || payload.TaskID == "" {
		return videoCreateResult{}, &videoProviderTemporary{Message: "provider create response did not contain a task id"}
	}
	return videoCreateResult{ProviderTaskID: payload.TaskID}, nil
}

type videoQueryPayload struct {
	Status  string `json:"status"`
	Content struct {
		URL string `json:"url"`
	} `json:"content"`
	Usage struct {
		TotalSeconds *int64 `json:"total_seconds"`
	} `json:"usage"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (provider *minimaxVideo) Query(ctx context.Context, providerTaskID string) (videoQueryResult, error) {
	ctx, cancel := context.WithTimeout(ctx, videoQueryTimeout)
	defer cancel()
	request, err := provider.newRequest(ctx, http.MethodGet, provider.baseURL+"/query/video_generation/"+providerTaskID, nil)
	if err != nil {
		return videoQueryResult{}, err
	}
	response, err := provider.client.Do(request)
	if err != nil {
		return videoQueryResult{}, err // transport failure: poll error, state preserved
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return videoQueryResult{}, err
	}
	if response.StatusCode != 200 {
		if response.StatusCode == 400 || response.StatusCode == 404 {
			var shell oaiError
			if json.Unmarshal(data, &shell) == nil && (strings.Contains(strings.ToLower(shell.Error.Message), "invalid task_id") || strings.Contains(strings.ToLower(shell.Error.Message), "not found")) {
				return videoQueryResult{}, errVideoTaskUnqueryable
			}
		}
		return videoQueryResult{}, fmt.Errorf("provider query returned HTTP %d", response.StatusCode)
	}
	var payload videoQueryPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return videoQueryResult{}, fmt.Errorf("provider query response was not parseable")
	}
	switch payload.Status {
	case "queued", "running", "succeeded", "failed", "cancelled":
	default:
		return videoQueryResult{}, fmt.Errorf("provider query returned an unknown status")
	}
	result := videoQueryResult{State: payload.Status, URL: payload.Content.URL, UsageSeconds: payload.Usage.TotalSeconds, ProviderCode: payload.Error.Code, ProviderMessage: truncateProviderMessage(payload.Error.Message)}
	return result, nil
}

// downloadVideoArtifact fetches the produced bytes for a succeeded task. The
// provider link is time-limited, so the worker re-queries for a fresh URL on
// every retry and never persists the link itself (AC-7.2).
func (provider *minimaxVideo) download(ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, videoDownloadTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "video/mp4,video/*")
	response, err := provider.client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, fmt.Errorf("artifact download returned HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 512<<20))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("artifact download was empty")
	}
	return data, nil
}
