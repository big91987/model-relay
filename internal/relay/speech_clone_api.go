package relay

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Voice-clone console API (issue #182, design §5). Transport only: multipart
// boundaries, route matching, tenant scope and status mapping. The admission,
// lifecycle, storage and wire owners do the rest. These routes never take
// server.mu because creation and deletion reach a provider.

func (server *Server) speechCloneRequired(writer http.ResponseWriter) bool {
	if server.Store.Schema >= speechCloneSchemaLevel {
		return true
	}
	failure(writer, 410, "storage_schema_required", "")
	return false
}

// speechCloneAPI reports whether it handled the request.
func (server *Server) speechCloneAPI(writer http.ResponseWriter, request *http.Request, current session) bool {
	path := request.URL.Path
	if !strings.HasPrefix(path, "/admin/api/speech/clones") {
		return false
	}
	if !server.speechCloneRequired(writer) {
		return true
	}
	remainder := strings.TrimPrefix(path, "/admin/api/speech/")
	switch {
	case remainder == "clones" && request.Method == http.MethodPost:
		server.speechCloneCreate(writer, request, current)
	case remainder == "clones" && request.Method == http.MethodGet:
		server.speechCloneList(writer, request, current)
	case remainder == "clones/voices" && request.Method == http.MethodGet:
		server.speechCloneVoices(writer, request, current)
	case strings.HasPrefix(remainder, "clones/") && request.Method == http.MethodGet:
		tail := strings.TrimPrefix(remainder, "clones/")
		switch {
		case strings.HasSuffix(tail, "/demo"):
			if id, found := strings.CutSuffix(tail, "/demo"); found && id != "" {
				server.speechCloneDemo(writer, request, current, id)
			} else {
				failure(writer, 404, "not_found", "")
			}
		case tail != "" && !strings.Contains(tail, "/"):
			server.speechCloneDetail(writer, request, current, tail)
		default:
			failure(writer, 404, "not_found", "")
		}
	case strings.HasPrefix(remainder, "clones/") && request.Method == http.MethodPost:
		tail := strings.TrimPrefix(remainder, "clones/")
		switch {
		case strings.HasSuffix(tail, "/deletion"):
			if id, found := strings.CutSuffix(tail, "/deletion"); found && id != "" {
				server.speechCloneDelete(writer, request, current, id)
			} else {
				failure(writer, 404, "not_found", "")
			}
		case strings.HasSuffix(tail, "/check"):
			if id, found := strings.CutSuffix(tail, "/check"); found && id != "" {
				server.speechCloneCheck(writer, request, current, id)
			} else {
				failure(writer, 404, "not_found", "")
			}
		case strings.HasSuffix(tail, "/abandon"):
			if id, found := strings.CutSuffix(tail, "/abandon"); found && id != "" {
				server.speechCloneAbandon(writer, request, current, id)
			} else {
				failure(writer, 404, "not_found", "")
			}
		default:
			failure(writer, 404, "not_found", "")
		}
	default:
		failure(writer, 404, "not_found", "")
	}
	return true
}

// speechCloneModelConfig serves the per-model capability/candidate editor inside
// the console transaction (the platform role was already enforced).
func (server *Server) speechCloneModelConfig(writer http.ResponseWriter, request *http.Request, transaction *sql.Tx, principal Principal, alias string) {
	if server.Store.Schema < speechCloneSchemaLevel {
		failure(writer, 410, "storage_schema_required", "")
		return
	}
	switch request.Method {
	case http.MethodGet:
		view, code := speechCloneConfigRead(transaction, alias)
		if code != "" {
			failure(writer, speechCloneStatusForCode(code), code, "")
			return
		}
		reply(writer, 200, view)
	case http.MethodPut:
		var input speechCloneConfigInput
		if jsonInput(writer, request, &input) != nil {
			failure(writer, 400, "invalid_request", "")
			return
		}
		view, code, status := speechCloneConfigApply(transaction, principal, alias, input, server.Store.now())
		if code != "" {
			failure(writer, status, code, "")
			return
		}
		if transaction.Commit() != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		reply(writer, 200, view)
	default:
		failure(writer, 405, "method_not_allowed", "")
	}
}

// speechCloneCreate accepts one multipart creation. The sample is streamed to a
// 0600 file in the private directory, probed for real format/duration/size, then
// the admission transaction commits a 202 record; the worker performs the
// provider calls afterwards.
func (server *Server) speechCloneCreate(writer http.ResponseWriter, request *http.Request, current session) {
	tenantID := request.URL.Query().Get("tenant")
	if tenantID == "" {
		failure(writer, 400, "tenant_required", "")
		return
	}
	keyID := speechKeyID(request)
	if keyID == "" {
		failure(writer, 401, "unauthorized", "")
		return
	}
	operation := request.Header.Get("Idempotency-Key")
	if !validName(operation) || len(operation) > 128 {
		failure(writer, 400, "invalid_idempotency_key", "")
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	input, samplePath, code, status := server.speechCloneReadMultipart(writer, request)
	if code != "" {
		if samplePath != "" {
			_ = os.Remove(samplePath)
		}
		failure(writer, status, code, "")
		return
	}
	input.KeyID = keyID
	// Place the bytes at the job's deterministic private path before the
	// accepted row can become visible. The worker may pick the row up on its
	// very next tick, so a missing file after admission means the sample was
	// genuinely lost, never an intake rename that has not happened yet.
	requestID := randomSecret(16)
	stagedPath, err := server.speechCloneSamplePath(requestID)
	if err != nil {
		_ = os.Remove(samplePath)
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	if err := os.Rename(samplePath, stagedPath); err != nil {
		_ = os.Remove(samplePath)
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	admission, code, status := server.admitSpeechClone(principal, tenantID, keyID, operation, requestID, input, server.Store.now())
	if code != "" {
		_ = os.Remove(stagedPath)
		failure(writer, status, code, "")
		return
	}
	if admission.Replay != nil {
		_ = os.Remove(stagedPath)
		reply(writer, 200, admission.Replay)
		return
	}
	reply(writer, 202, mustSpeechCloneProjection(server, admission.Job.RequestID))
}

// speechCloneReadMultipart parses the bounded multipart body. Unknown fields and
// a second file part are rejected; the sample metadata comes from the probe.
func (server *Server) speechCloneReadMultipart(writer http.ResponseWriter, request *http.Request) (speechCloneInput, string, string, int) {
	input := speechCloneInput{}
	if media, _, err := mime.ParseMediaType(request.Header.Get("Content-Type")); err != nil || media != "multipart/form-data" {
		return input, "", "invalid_request", 400
	}
	_ = http.NewResponseController(writer).SetReadDeadline(time.Now().Add(speechCloneUploadTimeout + 10*time.Second))
	defer http.NewResponseController(writer).SetReadDeadline(time.Time{})
	request.Body = http.MaxBytesReader(writer, request.Body, speechCloneRequestBodyMax)
	reader, err := request.MultipartReader()
	if err != nil {
		return input, "", "invalid_request", 400
	}
	// The startup component owns the private directory: serve prepares it 0700
	// before the server is built, so the transport only consumes the configured
	// location.
	directory := strings.TrimSpace(server.Config.SpeechCloneTempDir)
	if directory == "" {
		return input, "", "storage_unavailable", 503
	}
	samplePath := ""
	cleanup := func() {
		if samplePath != "" {
			_ = os.Remove(samplePath)
		}
	}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			cleanup()
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				return input, "", "speech_clone_sample_too_large", 413
			}
			return input, "", "invalid_request", 400
		}
		name := part.FormName()
		if name == "" {
			part.Close()
			cleanup()
			return input, "", "invalid_request", 400
		}
		switch name {
		case "alias", "display_name", "demo_text", "consent":
			value, readErr := io.ReadAll(io.LimitReader(part, 64*1024))
			part.Close()
			if readErr != nil || len(value) >= 64*1024 {
				cleanup()
				return input, "", "invalid_request", 400
			}
			switch name {
			case "alias":
				input.Alias = strings.TrimSpace(string(value))
			case "display_name":
				input.DisplayName = string(value)
			case "demo_text":
				input.DemoText = string(value)
			case "consent":
				input.Consent = strings.TrimSpace(string(value))
			}
		case "sample":
			if samplePath != "" || part.FileName() == "" {
				part.Close()
				cleanup()
				return input, "", "speech_clone_sample_required", 400
			}
			path := filepath.Join(directory, "sample-"+randomSecret(12))
			file, openErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
			if openErr != nil {
				part.Close()
				cleanup()
				return input, "", "storage_unavailable", 503
			}
			samplePath = path
			hash := sha256.New()
			written, copyErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(part, speechCloneSampleMaxBytes+1))
			part.Close()
			closeErr := file.Close()
			if copyErr != nil || closeErr != nil {
				cleanup()
				return input, "", "invalid_request", 400
			}
			if written > speechCloneSampleMaxBytes {
				cleanup()
				return input, "", "speech_clone_sample_too_large", 413
			}
			input.SamplePath = path
			input.SampleBytes = written
			input.SampleSHA256 = hex.EncodeToString(hash.Sum(nil))
		default:
			part.Close()
			cleanup()
			return input, "", "invalid_request", 400
		}
	}
	if samplePath == "" {
		return input, "", "speech_clone_sample_required", 400
	}
	if input.Alias == "" {
		cleanup()
		return input, "", "model_unavailable", 400
	}
	data, err := os.ReadFile(samplePath)
	if err != nil {
		cleanup()
		return input, "", "storage_unavailable", 503
	}
	sample, code := speechCloneSampleError(data)
	if code != "" {
		cleanup()
		return input, "", code, speechCloneStatusForCode(code)
	}
	input.SampleFormat = sample.Format
	input.SampleMS = sample.DurationMS
	input.SampleBytes = sample.Bytes
	return input, samplePath, "", 200
}

func mustSpeechCloneProjection(server *Server, requestID string) map[string]any {
	projection, err := server.speechCloneReadProjection(requestID)
	if err != nil {
		return map[string]any{"request_id": requestID}
	}
	return projection
}

func (server *Server) speechCloneList(writer http.ResponseWriter, request *http.Request, current session) {
	tenantID := request.URL.Query().Get("tenant")
	if tenantID == "" {
		failure(writer, 400, "tenant_required", "")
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
	if _, err := scopedRole(transaction, principal, tenantID); err != nil {
		failure(writer, 404, "not_found", "")
		return
	}
	rows, err := listSpeechCloneJobs(transaction, tenantID, principal.ID, cursor, int64(limit))
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	now := server.Store.now()
	values := []map[string]any{}
	var next any
	var lastRow int64
	for _, row := range rows {
		if len(values) == limit {
			next = strconv.FormatInt(lastRow, 10)
			break
		}
		projection, ok := speechCloneProjection(transaction, row.job, now, false)
		if !ok {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		values = append(values, projection)
		lastRow = row.rowid
	}
	reply(writer, 200, map[string]any{"data": values, "next_cursor": next})
}

func (server *Server) speechCloneDetail(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
	tenantID := request.URL.Query().Get("tenant")
	if tenantID == "" {
		failure(writer, 400, "tenant_required", "")
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	if _, code, status := server.speechCloneVisibleJob(principal, tenantID, requestID); code != "" {
		failure(writer, status, code, "")
		return
	}
	projection, err := server.speechCloneReadProjection(requestID)
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	reply(writer, 200, projection)
}

func (server *Server) speechCloneDemo(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	job, data, code, status := server.loadSpeechCloneDemo(principal, requestID)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	writer.Header().Set("Content-Type", "audio/mpeg")
	writer.Header().Set("Content-Length", strconv.Itoa(len(data)))
	writer.Header().Set("Cache-Control", "no-store")
	if request.URL.Query().Get("download") == "1" {
		writer.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s-%s.mp3\"", sanitizeVideoFilename(job.Alias), shortSpeechID(job.RequestID)))
	} else {
		writer.Header().Set("Content-Disposition", "inline")
	}
	_, _ = writer.Write(data)
}

func (server *Server) speechCloneDelete(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
	tenantID := request.URL.Query().Get("tenant")
	if tenantID == "" {
		failure(writer, 400, "tenant_required", "")
		return
	}
	keyID := speechKeyID(request)
	if keyID == "" {
		failure(writer, 401, "unauthorized", "")
		return
	}
	operation := request.Header.Get("Idempotency-Key")
	if !validName(operation) || len(operation) > 128 {
		failure(writer, 400, "invalid_idempotency_key", "")
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	projection, code, status := server.deleteSpeechClone(principal, tenantID, keyID, operation, requestID)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	reply(writer, 200, projection)
}

func (server *Server) speechCloneCheck(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
	tenantID := request.URL.Query().Get("tenant")
	if tenantID == "" {
		failure(writer, 400, "tenant_required", "")
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	projection, code, status := server.checkSpeechClone(principal, tenantID, requestID)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	reply(writer, 200, projection)
}

func (server *Server) speechCloneAbandon(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
	tenantID := request.URL.Query().Get("tenant")
	if tenantID == "" {
		failure(writer, 400, "tenant_required", "")
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	projection, code, status := server.abandonSpeechClone(principal, tenantID, requestID)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	reply(writer, 200, projection)
}

func (server *Server) speechCloneVoices(writer http.ResponseWriter, request *http.Request, current session) {
	tenantID := request.URL.Query().Get("tenant")
	alias := request.URL.Query().Get("alias")
	keyID := request.URL.Query().Get("key")
	if tenantID == "" || alias == "" || keyID == "" {
		failure(writer, 400, "tenant_required", "")
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	if _, code, status, ok := speechVoiceUpstream(server.Store, principal, tenantID, keyID, alias); !ok {
		failure(writer, status, code, "")
		return
	}
	transaction, err := server.Store.DB.Begin()
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	defer transaction.Rollback()
	if _, err := scopedRole(transaction, principal, tenantID); err != nil {
		failure(writer, 404, "not_found", "")
		return
	}
	// Reading the creator's own catalogue is allowed for every tenant role; the
	// finance role normally has no rows, but the list never leaks another
	// user's data.
	jobs, err := speechCloneVoices(transaction, tenantID, principal.ID, alias)
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	now := server.Store.now()
	voices := []map[string]any{}
	for _, job := range jobs {
		demoState := job.DemoState
		if demoState == "ready" && speechCloneDemoExpired(job, now) {
			demoState = "expired"
		}
		voices = append(voices, map[string]any{
			"voice_id":       job.VoiceID,
			"display_name":   job.DisplayName,
			"alias":          job.Alias,
			"upstream_id":    job.UpstreamID,
			"provider_model": job.ProviderModel,
			"state":          job.State,
			"demo_state":     demoState,
			"created_at":     job.CreatedAt,
		})
	}
	reply(writer, 200, map[string]any{"voices": voices})
}
