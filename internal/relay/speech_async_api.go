package relay

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Console background speech API (issue #180, design §4): submit, list, detail
// and the product-owned audio endpoint under /admin/api/speech/async-syntheses.
// These routes never take server.mu, because the submission is a second-scale
// provider round trip. Transport only: decode, map the use case outcome, write
// the response.

const speechAsyncRequestBodyMax = 8 << 20

func (server *Server) speechAsyncRequired(writer http.ResponseWriter) bool {
	if server.Store.Schema >= speechAsyncSchemaLevel {
		return true
	}
	failure(writer, 410, "storage_schema_required", "")
	return false
}

// speechAsyncAPI handles the async routes; it reports whether it matched.
func (server *Server) speechAsyncAPI(writer http.ResponseWriter, request *http.Request, current session) bool {
	path := request.URL.Path
	if !strings.HasPrefix(path, "/admin/api/speech/async-syntheses") {
		return false
	}
	remainder := strings.TrimPrefix(path, "/admin/api/speech/")
	if !server.speechAsyncRequired(writer) {
		return true
	}
	switch {
	case remainder == "async-syntheses" && request.Method == http.MethodPost:
		server.speechAsyncSubmit(writer, request, current)
	case remainder == "async-syntheses" && request.Method == http.MethodGet:
		server.speechAsyncList(writer, request, current)
	case strings.HasPrefix(remainder, "async-syntheses/") && request.Method == http.MethodGet:
		tail := strings.TrimPrefix(remainder, "async-syntheses/")
		if id, found := strings.CutSuffix(tail, "/audio"); found && id != "" {
			server.speechAsyncAudio(writer, request, current, id)
		} else if tail != "" && !strings.Contains(tail, "/") {
			server.speechAsyncDetail(writer, request, current, tail)
		} else {
			failure(writer, 404, "not_found", "")
		}
	default:
		failure(writer, 404, "not_found", "")
	}
	return true
}

// speechAsyncTenant resolves the ?tenant= scope exactly like the video surface:
// members must name their tenant, a foreign tenant is not_found, and the
// platform administrator may omit it for a cross-tenant list.
func (server *Server) speechAsyncTenant(transaction *sql.Tx, writer http.ResponseWriter, request *http.Request, principal Principal, required bool) (string, bool) {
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

// speechAsyncModelConfig serves the per-model capability switch inside the
// console transaction (the caller already enforced the platform role and the
// model's existence).
func (server *Server) speechAsyncModelConfig(writer http.ResponseWriter, request *http.Request, transaction *sql.Tx, principal Principal, alias string) {
	if server.Store.Schema < speechAsyncSchemaLevel {
		failure(writer, 410, "storage_schema_required", "")
		return
	}
	switch request.Method {
	case http.MethodGet:
		view, code := speechAsyncConfigRead(transaction, alias)
		if code != "" {
			failure(writer, speechAsyncStatusForCode(code), code, "")
			return
		}
		reply(writer, 200, view)
	case http.MethodPut:
		var input speechAsyncConfigInput
		if jsonInput(writer, request, &input) != nil {
			failure(writer, 400, "invalid_request", "")
			return
		}
		view, code, status := speechAsyncConfigApply(transaction, principal, alias, input, server.Store.now())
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

func (server *Server) speechAsyncSubmit(writer http.ResponseWriter, request *http.Request, current session) {
	if !server.speechAsyncRequired(writer) {
		return
	}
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
	var input SpeechAsyncInput
	if err := jsonInputLimit(writer, request, &input, speechAsyncRequestBodyMax, 30*time.Second); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			failure(writer, 413, "invalid_request", "")
			return
		}
		failure(writer, 400, "invalid_request", "")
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
	outcome := server.submitSpeechAsyncSynthesis(request.Context(), tenantID, keyID, principal, operation, input)
	if outcome.Code != "" {
		failure(writer, outcome.Status, outcome.Code, outcome.RequestID)
		return
	}
	reply(writer, 200, outcome.Projection)
}

func (server *Server) speechAsyncList(writer http.ResponseWriter, request *http.Request, current session) {
	if !server.speechAsyncRequired(writer) {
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
	tenantID, ok := server.speechAsyncTenant(transaction, writer, request, principal, false)
	if !ok {
		return
	}
	rows, err := listSpeechAsyncTasks(transaction, tenantID, cursor, int64(limit))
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
		projection, ok := speechAsyncProjection(transaction, row.task, now, false)
		if !ok {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		values = append(values, projection)
		lastRow = row.rowid
	}
	reply(writer, 200, map[string]any{"data": values, "next_cursor": next})
}

func (server *Server) speechAsyncDetail(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
	if !server.speechAsyncRequired(writer) {
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	projection, code, status := server.loadSpeechAsyncProjection(principal, requestID)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	reply(writer, 200, projection)
}

// shortSpeechID bounds the filename fragment for short or unusual request ids.
func shortSpeechID(requestID string) string {
	if len(requestID) > 8 {
		return requestID[:8]
	}
	return requestID
}

func (server *Server) speechAsyncAudio(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
	if !server.speechAsyncRequired(writer) {
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	task, data, code, status := server.loadSpeechAsyncAudio(principal, requestID)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	writer.Header().Set("Content-Type", "audio/mpeg")
	writer.Header().Set("Content-Length", strconv.Itoa(len(data)))
	writer.Header().Set("Cache-Control", "no-store")
	if request.URL.Query().Get("download") == "1" {
		writer.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s-%s.mp3\"", sanitizeVideoFilename(task.Alias), shortSpeechID(task.RequestID)))
	} else {
		writer.Header().Set("Content-Disposition", "inline")
	}
	_, _ = writer.Write(data)
}
