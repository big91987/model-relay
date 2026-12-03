package relay

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Console video task management API (issue #153). The five routes live under
// /admin/api/ beside consoleAPI but deliberately do NOT use its transaction +
// global lock wrapper (design D-3): the write path contains second-scale
// provider calls and megabyte-scale artifact transfers that must never hold
// server.mu, which also guards the gateway. Authorization reuses the same
// helpers (session → principal → scopedRole); consistency comes from short
// transactions over the single SQLite connection. This file is transport
// adaptation only: request decoding, routing, transaction sequencing and
// response projection — every statement against the video tables lives in
// video_store.go, the frozen business contract (validation, authorized
// model, candidate binding, mode derivation, image sniffing) in
// video_policy.go, and the provider protocol behind the videoProvider seam
// in video_provider.go (architecture review: business_rule_ownership,
// gateway_upstream_separation, module_responsibilities).

// VideoTask is the API projection of one video_tasks row. It never carries
// the video BLOB or the provider download link.
type VideoTask struct {
	ID              string  `json:"id"`
	TenantID        string  `json:"tenant_id"`
	CreatedBy       string  `json:"created_by"`
	Alias           string  `json:"alias"`
	UpstreamID      int64   `json:"upstream_id"`
	Provider        string  `json:"provider"`
	ProviderModel   string  `json:"provider_model"`
	Mode            string  `json:"mode"`
	Prompt          string  `json:"prompt,omitempty"`
	Params          string  `json:"params,omitempty"`
	ImageID         *string `json:"image_id"`
	Operation       string  `json:"operation"`
	ProviderTaskID  string  `json:"provider_task_id"`
	State           string  `json:"state"`
	ErrorCode       string  `json:"error_code"`
	ProviderState   string  `json:"provider_state"`
	ProviderMessage string  `json:"provider_message"`
	ArtifactState   string  `json:"artifact_state"`
	ArtifactSHA256  string  `json:"artifact_sha256"`
	UsageSeconds    *int64  `json:"usage_seconds"`
	UsageTokens     *int64  `json:"usage_tokens"`
	QueryExpired    bool    `json:"query_expired"`
	LastPollError   string  `json:"last_poll_error"`
	CreatedAt       string  `json:"created_at"`
	StateChangedAt  string  `json:"state_changed_at"`
	UpdatedAt       string  `json:"updated_at"`
	PolledAt        *string `json:"polled_at"`
}

func (server *Server) videoRequired(writer http.ResponseWriter) bool {
	if server.Store.Schema >= videoProviderSchemaLevel {
		return true
	}
	failure(writer, 410, "storage_schema_required", "")
	return false
}

// videoTenant resolves the ?tenant= scope: members must name their tenant,
// another tenant is not_found, and the platform administrator may name any
// tenant or omit the parameter for a cross-tenant list.
func (server *Server) videoTenant(transaction *sql.Tx, writer http.ResponseWriter, request *http.Request, principal Principal, required bool) (string, bool) {
	tenantID := request.URL.Query().Get("tenant")
	if tenantID == "" {
		if required || !principal.Platform {
			failure(writer, 400, "tenant_required", "")
			return "", false
		}
		return "", true
	}
	if _, err := scopedRole(transaction, principal, tenantID); err != nil {
		failure(writer, 404, "not_found", "")
		return "", false
	}
	return tenantID, true
}

func (server *Server) videoAPI(writer http.ResponseWriter, request *http.Request, current session) bool {
	path := request.URL.Path
	if !strings.HasPrefix(path, "/admin/api/video-tasks") && path != "/admin/api/video-images" {
		return false
	}
	if !server.videoRequired(writer) {
		return true
	}
	switch {
	case path == "/admin/api/video-tasks" && request.Method == http.MethodPost:
		server.videoCreate(writer, request, current)
	case path == "/admin/api/video-tasks" && request.Method == http.MethodGet:
		server.videoList(writer, request, current)
	case strings.HasPrefix(path, "/admin/api/video-tasks/") && request.Method == http.MethodGet:
		remainder := strings.TrimPrefix(path, "/admin/api/video-tasks/")
		if remainder == "" {
			failure(writer, 404, "not_found", "")
		} else if taskID := strings.TrimSuffix(remainder, "/artifact"); taskID != remainder {
			server.videoArtifact(writer, request, current, taskID)
		} else {
			server.videoDetail(writer, request, current, remainder)
		}
	case path == "/admin/api/video-images" && request.Method == http.MethodPost:
		server.videoImageUpload(writer, request, current)
	default:
		return false
	}
	return true
}

func (server *Server) videoCreate(writer http.ResponseWriter, request *http.Request, current session) {
	if !server.videoRequired(writer) {
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	var input VideoTaskInput
	if jsonInput(writer, request, &input) != nil {
		failure(writer, 400, "invalid_request", "")
		return
	}
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	defer transaction.Rollback()
	tenantID, ok := server.videoTenant(transaction, writer, request, principal, true)
	if !ok {
		return
	}
	// The referenced first frame comes from the storage owner so the frozen
	// validation rule stays a pure function of input plus stored record.
	var referenced *videoImageRecord
	if input.ImageID != "" {
		record, recordErr := videoImageByID(transaction, input.ImageID)
		// A first frame from another tenant is indistinguishable from a missing
		// one: the reference never crosses the tenant boundary (R4/AC-6.1).
		if recordErr != nil || record.tenantID != tenantID {
			failure(writer, 400, "invalid_image_reference", "")
			return
		}
		referenced = &record
	}
	facts, factsCode := videoAuthorizationFactsFor(transaction, tenantID, input.Alias)
	if factsCode != "" {
		if factsCode == "storage_unavailable" {
			failure(writer, 503, factsCode, "")
		} else {
			failure(writer, 400, factsCode, "")
		}
		return
	}
	authorized, code := videoAuthorizedModel(facts)
	if !authorized {
		if code == "storage_unavailable" {
			failure(writer, 503, code, "")
		} else if code == "tenant_paused" {
			failure(writer, 409, code, "")
		} else {
			failure(writer, 400, code, "")
		}
		return
	}
	// Resolve the route (and therefore the provider) before input validation:
	// the same alias must never accept MiniMax values while configured for
	// Seedance or the other way round (R4, AC-7.1). A mixed/misconfigured
	// model is refused here even if the configuration write gate was bypassed.
	candidates, candidatesErr := videoUsableCandidates(transaction, input.Alias)
	if candidatesErr != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	route, routeCode := videoRouteFor(candidates)
	if routeCode != "" {
		// The read already failed above with storage_unavailable; every route
		// code from the pure rule is a client-correctable input problem.
		failure(writer, 400, routeCode, "")
		return
	}
	if code := validateVideoInput(input, referenced, route.provider); code != "" {
		failure(writer, 400, code, "")
		return
	}
	upstreamID, remoteModel := route.upstreamID, route.remoteModel
	mode := videoTaskMode(input)
	params, err := canonicalVideoParams(input)
	if err != nil {
		failure(writer, 400, "invalid_request", "")
		return
	}
	operation, prior, fingerprint, err := operationStart(transaction, principal.ID, request, "video_task.create", input)
	if err != nil {
		failure(writer, 409, err.Error(), "")
		return
	}
	if prior != "" {
		// Safe readback: the same operation id replays the existing task
		// without a second provider call (AC-4.1).
		existing, err := videoTaskByID(transaction, prior)
		if err != nil {
			failure(writer, 404, "video_task_not_found", "")
			return
		}
		reply(writer, 200, existing)
		return
	}
	now := server.Store.now().UTC().Format(time.RFC3339Nano)
	taskID := randomSecret(16)
	imageID := sql.NullString{}
	if input.ImageID != "" {
		imageID = sql.NullString{String: input.ImageID, Valid: true}
	}
	if err := insertVideoTask(transaction, videoTaskInsert{
		id:            taskID,
		tenantID:      tenantID,
		createdBy:     principal.ID,
		alias:         input.Alias,
		upstreamID:    upstreamID,
		provider:      route.provider,
		providerModel: remoteModel,
		mode:          mode,
		prompt:        input.Prompt,
		params:        params,
		imageID:       imageID,
		operation:     operation,
		now:           now,
	}); err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	if operationFinish(transaction, principal.ID, operation, fingerprint, "video_task.create", taskID, tenantID) != nil || transaction.Commit() != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	// Provider call strictly outside any transaction and outside server.mu,
	// detached from the request context (videoCreateContext): a client
	// disconnect must not decide the create outcome.
	imageBytes, imageFormat := videoImageData(server.Store.DB, input.ImageID)
	outcome := server.dispatchVideoCreate(videoCreateContext(request.Context()), videoCreateInput{
		ProviderModel: remoteModel,
		Prompt:        input.Prompt,
		Image:         imageBytes,
		ImageFormat:   imageFormat,
		Duration:      input.Duration,
		Resolution:    input.Resolution,
		Ratio:         input.Ratio,
		GenerateAudio: input.GenerateAudio,
	}, upstreamID, route.provider)
	if !server.settleVideoCreate(taskID, outcome) {
		server.storageFailure()
	}
	result, err := videoTaskByID(server.Store.DB, taskID)
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	reply(writer, 200, result)
}

// dispatchVideoCreate performs the provider create call and classifies the
// outcome: accepted, definitely-rejected, or unknown (timeout/network). It
// holds only the videoProvider seam — no adapter construction here.
func (server *Server) dispatchVideoCreate(ctx context.Context, input videoCreateInput, upstreamID int64, providerName string) videoCreateOutcome {
	var outcome videoCreateOutcome
	provider, err := server.videoProviderFor(upstreamID, providerName)
	if err != nil {
		outcome.unknown = err.Error()
		return outcome
	}
	result, err := provider.Create(ctx, input)
	var rejected *videoProviderFailure
	var temporary *videoProviderTemporary
	switch {
	case err == nil:
		outcome.providerTaskID = result.ProviderTaskID
		outcome.accepted = true
	case errors.As(err, &rejected):
		outcome.code = rejected.Code
		outcome.message = rejected.Message
	case errors.As(err, &temporary):
		outcome.unknown = temporary.Message
	default:
		outcome.unknown = err.Error()
	}
	return outcome
}

type videoCreateOutcome struct {
	accepted       bool
	providerTaskID string
	code           string
	message        string
	unknown        string
}

// settleVideoCreate records the create outcome in one short transaction.
// False means a storage write failed and the process is degraded.
func (server *Server) settleVideoCreate(taskID string, outcome videoCreateOutcome) bool {
	return server.Store.settleVideoCreateOutcome(taskID, outcome) == nil
}

func (server *Server) videoList(writer http.ResponseWriter, request *http.Request, current session) {
	if !server.videoRequired(writer) {
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	limit := 50
	if raw := request.URL.Query().Get("limit"); raw != "" {
		value, parseErr := strconv.Atoi(raw)
		if parseErr != nil || value < 1 || value > 100 {
			failure(writer, 400, "invalid_cursor", "")
			return
		}
		limit = value
	}
	cursor := int64(1 << 62)
	if raw := request.URL.Query().Get("cursor"); raw != "" {
		value, parseErr := strconv.ParseInt(raw, 10, 64)
		if parseErr != nil || value < 1 {
			failure(writer, 400, "invalid_cursor", "")
			return
		}
		cursor = value
	}
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	defer transaction.Rollback()
	tenantID, ok := server.videoTenant(transaction, writer, request, principal, false)
	if !ok {
		return
	}
	rows, err := listVideoTasks(transaction, tenantID, cursor, int64(limit))
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	values := []VideoTask{}
	var next any
	var lastRow int64
	for _, row := range rows {
		if len(values) == limit {
			next = strconv.FormatInt(lastRow, 10)
			break
		}
		// List rows stay compact: prompt/params are task metadata served by
		// the detail endpoint only (R9).
		row.task.Prompt = ""
		row.task.Params = ""
		values = append(values, row.task)
		lastRow = row.rowid
	}
	reply(writer, 200, map[string]any{"data": values, "next_cursor": next})
}

// videoScopedTask loads one task and re-checks tenant scope before anything
// else; a foreign tenant is indistinguishable from a missing one (AC-9.1).
func (server *Server) videoScopedTask(writer http.ResponseWriter, request *http.Request, principal Principal, taskID string) (VideoTask, bool) {
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return VideoTask{}, false
	}
	defer transaction.Rollback()
	value, err := videoTaskByID(transaction, taskID)
	if err != nil {
		failure(writer, 404, "video_task_not_found", "")
		return VideoTask{}, false
	}
	if _, err := scopedRole(transaction, principal, value.TenantID); err != nil {
		failure(writer, 404, "video_task_not_found", "")
		return VideoTask{}, false
	}
	return value, true
}

func (server *Server) videoDetail(writer http.ResponseWriter, request *http.Request, current session, taskID string) {
	if !server.videoRequired(writer) {
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	value, ok := server.videoScopedTask(writer, request, principal, taskID)
	if !ok {
		return
	}
	reply(writer, 200, value)
}

func (server *Server) videoArtifact(writer http.ResponseWriter, request *http.Request, current session, taskID string) {
	if !server.videoRequired(writer) {
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	value, ok := server.videoScopedTask(writer, request, principal, taskID)
	if !ok {
		return
	}
	if value.ArtifactState != "ready" {
		failure(writer, 409, "video_artifact_unavailable", "")
		return
	}
	data, err := videoArtifactBytes(server.Store.DB, taskID)
	if err != nil || len(data) == 0 {
		failure(writer, 409, "video_artifact_unavailable", "")
		return
	}
	writer.Header().Set("Content-Type", "video/mp4")
	writer.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if request.URL.Query().Get("download") == "1" {
		writer.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s-%s.mp4\"", sanitizeVideoFilename(value.Alias), value.ID[:8]))
	} else {
		writer.Header().Set("Content-Disposition", "inline")
	}
	_, _ = writer.Write(data)
}

// sanitizeVideoFilename keeps the Content-Disposition filename inside the
// alias character set (validAlias already guarantees these characters).
func sanitizeVideoFilename(alias string) string {
	cleaned := strings.Map(func(character rune) rune {
		if character >= 'a' && character <= 'z' || character >= 'A' && character <= 'Z' || character >= '0' && character <= '9' || strings.ContainsRune("._-", character) {
			return character
		}
		return '_'
	}, alias)
	if cleaned == "" {
		return "video"
	}
	return cleaned
}

func (server *Server) videoImageUpload(writer http.ResponseWriter, request *http.Request, current session) {
	if !server.videoRequired(writer) {
		return
	}
	// The upload is validated against the provider the user has selected. The
	// stored image is re-checked against the final model's provider at submit
	// time, because an upload that is legal for Seedance may exceed MiniMax's
	// bounds (R4, AC-3.1).
	provider := request.URL.Query().Get("provider")
	if provider == "" {
		provider = videoProviderMinimax
	}
	if !validVideoProvider(provider) {
		failure(writer, 400, "invalid_video_provider", "")
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	tenantID, ok := server.videoTenant(transaction, writer, request, principal, true)
	if !ok {
		transaction.Rollback()
		return
	}
	transaction.Rollback()
	// Multipart is a separate input plane from jsonInput: its own envelope,
	// read deadline and field whitelist (design §8.4).
	_ = http.NewResponseController(writer).SetReadDeadline(time.Now().Add(60 * time.Second))
	defer http.NewResponseController(writer).SetReadDeadline(time.Time{})
	request.Body = http.MaxBytesReader(writer, request.Body, videoUploadEnvelope)
	kind, _, err := mime.ParseMediaType(request.Header.Get("Content-Type"))
	if err != nil || kind != "multipart/form-data" {
		failure(writer, 400, "upload_invalid", "")
		return
	}
	if err := request.ParseMultipartForm(8 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			failure(writer, 413, "upload_too_large", "")
			return
		}
		failure(writer, 400, "upload_invalid", "")
		return
	}
	defer request.MultipartForm.RemoveAll()
	file, header, err := request.FormFile("image")
	if err != nil {
		failure(writer, 400, "upload_invalid", "")
		return
	}
	defer file.Close()
	if header.Size > videoImageMaxBytes {
		failure(writer, 400, "image_too_large", "")
		return
	}
	data, err := io.ReadAll(io.LimitReader(file, videoImageMaxBytes+1))
	if err != nil {
		failure(writer, 400, "upload_invalid", "")
		return
	}
	if len(data) > videoImageMaxBytes {
		failure(writer, 400, "image_too_large", "")
		return
	}
	format, width, height, err := sniffVideoImage(data)
	if err != nil {
		failure(writer, 400, "image_format_invalid", "")
		return
	}
	sideMin, sideMax := videoSideBounds(provider)
	if width < sideMin || width > sideMax || height < sideMin || height > sideMax {
		failure(writer, 400, "image_dimensions_invalid", "")
		return
	}
	ratio := float64(width) / float64(height)
	if ratio < videoRatioMin || ratio > videoRatioMax {
		failure(writer, 400, "image_ratio_invalid", "")
		return
	}
	digestBytes := videoDigest(data)
	now := server.Store.now().UTC().Format(time.RFC3339Nano)
	// Same-tenant byte dedup: a retry or duplicate upload reuses the row and
	// never grows the store (design §3.3).
	imageID, stored := storeVideoImage(server.Store.DB, videoImageInsert{
		id:        randomSecret(16),
		tenantID:  tenantID,
		createdBy: principal.ID,
		digest:    digestBytes,
		bytes:     len(data),
		format:    format,
		width:     width,
		height:    height,
		now:       now,
		data:      data,
	})
	if !stored {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	reply(writer, 201, map[string]any{"id": imageID, "sha256": digestBytes, "bytes": len(data), "format": format, "width": width, "height": height})
}
