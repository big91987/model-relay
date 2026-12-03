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
	State string // queued|running|succeeded|failed|cancelled|expired
	URL   string // content.url / content.video_url when succeeded
	// Usage is provider-native: MiniMax reports seconds, Seedance reports
	// output tokens. Exactly one is set; the product never converts units (R6).
	UsageSeconds    *int64
	UsageTokens     *int64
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

// videoAdapter is the complete per-provider capability: task generation plus
// artifact transfer. The construction site below returns this combined
// interface, so every adapter proves both seams at compile time and callers
// never type-assert a provider into a fetcher (architecture review round 3:
// necessary_abstractions). A new adapter that forgets download fails to build
// instead of failing at runtime on a succeeded task.
type videoAdapter interface {
	videoProvider
	videoArtifactFetcher
}

var (
	_ videoAdapter = (*minimaxVideo)(nil)
	_ videoAdapter = (*seedanceVideo)(nil)
)

// videoAdapterFor is the single construction site for a provider adapter: it
// resolves the configured upstream, unseals its credential and binds the base
// URL, then selects the adapter by the provider that owns the protocol. Every
// caller of a provider capability goes through one of the interface factories
// under it, so wiring detail (credential unseal, URL normalization) lives in
// exactly one place (architecture review: gateway_upstream_separation). The
// provider argument is always the one resolved from the model candidates
// (create) or stored on the task (query/fetch), never an implicit guess from
// the URL.
func (server *Server) videoAdapterFor(upstreamID int64, provider string) (videoAdapter, error) {
	upstream, err := server.Store.upstreamByID(upstreamID)
	if err != nil {
		return nil, errors.New("upstream configuration could not be read")
	}
	token, err := unseal(server.Store.Key, upstream.Encrypted, upstreamAAD(upstream.ID, upstream.URL))
	if err != nil {
		return nil, errors.New("upstream credential could not be read")
	}
	baseURL := strings.TrimSuffix(upstream.URL, "/")
	switch provider {
	case "", videoProviderMinimax:
		return &minimaxVideo{client: server.client, baseURL: baseURL, token: token}, nil
	case videoProviderSeedance:
		return &seedanceVideo{client: server.client, baseURL: baseURL, token: token}, nil
	default:
		return nil, errors.New("task video provider is not supported")
	}
}

// videoProviderFor returns the generation seam for one bound upstream and its
// resolved/stored provider.
func (server *Server) videoProviderFor(upstreamID int64, provider string) (videoProvider, error) {
	return server.videoAdapterFor(upstreamID, provider)
}

// videoArtifactFetcher is the artifact transfer seam: adapters own fetching
// produced bytes from a time-limited provider link, and artifact policy code
// holds only this interface.
type videoArtifactFetcher interface {
	download(ctx context.Context, url string) ([]byte, error)
}

// videoFetcherFor resolves the upstream and provider a task is bound to and
// returns the artifact transfer seam for it. The adapter already satisfies the
// seam by construction, so there is no runtime type assertion.
func (server *Server) videoFetcherFor(taskID string) (videoArtifactFetcher, error) {
	upstreamID, provider, err := videoTaskUpstream(server.Store.DB, taskID)
	if err != nil {
		return nil, errors.New("artifact upstream could not be prepared")
	}
	return server.videoAdapterFor(upstreamID, provider)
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

// videoProductCodes is the set of dictionary codes an adapter may report
// directly. Seedance maps Ark error shells to product codes inside its own
// adapter (the mapping depends on both code text and HTTP status), so the
// worker's second mapping must pass those values through unchanged instead of
// degrading them to provider_error.
var videoProductCodes = map[string]bool{
	"video_content_rejected":        true,
	"provider_balance_insufficient": true,
	"provider_auth_failed":          true,
	"provider_rate_limited":         true,
	"provider_invalid_params":       true,
	"provider_model_unavailable":    true,
	"provider_task_expired":         true,
	"provider_error":                true,
}

// providerCodeFor maps raw provider codes to product dictionary codes. The
// same table serves create and query paths (design §4.8).
func providerCodeFor(raw string) string {
	if videoProductCodes[raw] {
		return raw
	}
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
// every retry and never persists the link itself (AC-7.2). Both adapters use
// the same transfer helper: the download link belongs to neither create
// protocol, and the timeout/length/non-empty contract must not drift.
func (provider *minimaxVideo) download(ctx context.Context, url string) ([]byte, error) {
	return downloadVideoURL(provider.client, ctx, url)
}

func downloadVideoURL(client *http.Client, ctx context.Context, url string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, videoDownloadTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "video/mp4,video/*")
	response, err := client.Do(request)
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

// seedanceVideo implements videoProvider and videoArtifactFetcher over the
// Ark Seedance 2.0 wire protocol the requirements cite (retrieved 2026-12):
// create posts to {base}/contents/generations/tasks with the fixed model and
// typed content items, query reads {base}/contents/generations/tasks/{id} and
// reports content.video_url plus usage.total_tokens. It never speaks the
// MiniMax paths and never sends response_format.
type seedanceVideo struct {
	client  *http.Client
	baseURL string
	token   string
}

func (provider *seedanceVideo) newRequest(ctx context.Context, method, url string, body io.Reader) (*http.Request, error) {
	request, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+provider.token)
	request.Header.Set("Accept", "application/json")
	return request, nil
}

// arkProviderFailure maps an Ark error shell to a product failure. The order
// mirrors design §7.4: known code substrings first, then HTTP status, then
// provider_error. The raw message is kept only as a truncated, credential-free
// diagnostic summary.
func arkProviderFailure(data []byte, status int) *videoProviderFailure {
	var shell struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	code, message := "", ""
	if json.Unmarshal(data, &shell) == nil {
		code, message = shell.Error.Code, shell.Error.Message
	}
	if message == "" {
		message = fmt.Sprintf("HTTP %d", status)
	}
	return &videoProviderFailure{Code: arkCodeFor(code, message, status), Message: truncateProviderMessage(message)}
}

func arkCodeFor(code, message string, status int) string {
	text := strings.ToLower(code + " " + message)
	has := func(fragments ...string) bool {
		for _, fragment := range fragments {
			if strings.Contains(text, strings.ToLower(fragment)) {
				return true
			}
		}
		return false
	}
	switch {
	case status == 401 || has("authentication", "unauthorized", "invalidapikey"):
		return "provider_auth_failed"
	case status == 403 || status == 404 || has("accessdenied", "modelnotfound", "modelnotopen", "permission", "forbidden"):
		return "provider_model_unavailable"
	case status == 402 || has("balance", "arrears", "overdue", "insufficient"):
		return "provider_balance_insufficient"
	case status == 429 || has("ratelimit", "quota", "throttl"):
		return "provider_rate_limited"
	case status == 422 || has("content", "sensitive", "risk"):
		return "video_content_rejected"
	case status == 400 || has("invalidparameter", "invalid parameter"):
		return "provider_invalid_params"
	default:
		return "provider_error"
	}
}

func (provider *seedanceVideo) Create(ctx context.Context, input videoCreateInput) (videoCreateResult, error) {
	items := []map[string]any{{"type": "text", "text": input.Prompt}}
	if input.Image != nil {
		items = append(items, map[string]any{
			"type":      "image_url",
			"image_url": map[string]any{"url": "data:" + videoImageMime(input.ImageFormat) + ";base64," + base64.StdEncoding.EncodeToString(input.Image)},
			"role":      "first_frame",
		})
	}
	body := map[string]any{"model": input.ProviderModel, "content": items}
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
	request, err := provider.newRequest(ctx, http.MethodPost, provider.baseURL+"/contents/generations/tasks", bytes.NewReader(encoded))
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
		return videoCreateResult{}, arkProviderFailure(data, response.StatusCode)
	}
	// Ark may answer with the full task object; only the id is the product's
	// business. A missing id means the create outcome is unknown, never a
	// fabricated failure (design §10.8).
	var payload struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(data, &payload) != nil || payload.ID == "" {
		return videoCreateResult{}, &videoProviderTemporary{Message: "provider create response did not contain a task id"}
	}
	return videoCreateResult{ProviderTaskID: payload.ID}, nil
}

type seedanceQueryPayload struct {
	Status  string `json:"status"`
	Content struct {
		VideoURL string `json:"video_url"`
	} `json:"content"`
	Usage struct {
		TotalTokens      *int64 `json:"total_tokens"`
		CompletionTokens *int64 `json:"completion_tokens"`
	} `json:"usage"`
	Error struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (provider *seedanceVideo) Query(ctx context.Context, providerTaskID string) (videoQueryResult, error) {
	ctx, cancel := context.WithTimeout(ctx, videoQueryTimeout)
	defer cancel()
	request, err := provider.newRequest(ctx, http.MethodGet, provider.baseURL+"/contents/generations/tasks/"+providerTaskID, nil)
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
	if response.StatusCode == 404 {
		// Outside the provider's task query window: stop polling and keep the
		// last known state rather than inventing a terminal one (R7).
		return videoQueryResult{}, errVideoTaskUnqueryable
	}
	if response.StatusCode != 200 {
		return videoQueryResult{}, fmt.Errorf("provider query returned HTTP %d", response.StatusCode)
	}
	var payload seedanceQueryPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return videoQueryResult{}, fmt.Errorf("provider query response was not parseable")
	}
	switch payload.Status {
	case "queued", "running", "succeeded", "failed", "cancelled", "expired":
	default:
		return videoQueryResult{}, fmt.Errorf("provider query returned an unknown status")
	}
	result := videoQueryResult{
		State:           payload.Status,
		URL:             payload.Content.VideoURL,
		UsageTokens:     payload.Usage.TotalTokens,
		ProviderCode:    payload.Error.Code,
		ProviderMessage: truncateProviderMessage(payload.Error.Message),
	}
	if result.UsageTokens == nil {
		result.UsageTokens = payload.Usage.CompletionTokens
	}
	if payload.Status == "failed" {
		result.ProviderCode = arkCodeFor(payload.Error.Code, payload.Error.Message, response.StatusCode)
	}
	if payload.Status == "expired" {
		result.ProviderCode = "provider_task_expired"
	}
	return result, nil
}

func (provider *seedanceVideo) download(ctx context.Context, url string) ([]byte, error) {
	return downloadVideoURL(provider.client, ctx, url)
}
