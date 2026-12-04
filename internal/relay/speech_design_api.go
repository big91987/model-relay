package relay

import (
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// Voice-design console API (issue #184, design §4). Transport only: route
// matching, JSON decode, tenant scope and status mapping. The admission,
// lifecycle, storage and wire owners do the rest. These routes never take
// server.mu because a design/deletion reaches a provider.

func (server *Server) speechDesignRequired(writer http.ResponseWriter) bool {
	if server.Store.Schema >= speechDesignSchemaLevel {
		return true
	}
	failure(writer, 410, "storage_schema_required", "")
	return false
}

// speechDesignAPI reports whether it handled the request.
func (server *Server) speechDesignAPI(writer http.ResponseWriter, request *http.Request, current session) bool {
	path := request.URL.Path
	if !strings.HasPrefix(path, "/admin/api/speech/designs") {
		return false
	}
	if !server.speechDesignRequired(writer) {
		return true
	}
	remainder := strings.TrimPrefix(path, "/admin/api/speech/")
	switch {
	case remainder == "designs" && request.Method == http.MethodPost:
		server.speechDesignCreate(writer, request, current)
	case remainder == "designs" && request.Method == http.MethodGet:
		server.speechDesignList(writer, request, current)
	case remainder == "designs/available" && request.Method == http.MethodGet:
		server.speechDesignAvailable(writer, request, current)
	case strings.HasPrefix(remainder, "designs/") && request.Method == http.MethodGet:
		tail := strings.TrimPrefix(remainder, "designs/")
		switch {
		case strings.HasSuffix(tail, "/trial"):
			if id, found := strings.CutSuffix(tail, "/trial"); found && id != "" {
				server.speechDesignTrial(writer, request, current, id)
			} else {
				failure(writer, 404, "not_found", "")
			}
		case tail != "" && !strings.Contains(tail, "/"):
			server.speechDesignDetail(writer, request, current, tail)
		default:
			failure(writer, 404, "not_found", "")
		}
	case strings.HasPrefix(remainder, "designs/") && request.Method == http.MethodPost:
		tail := strings.TrimPrefix(remainder, "designs/")
		switch {
		case strings.HasSuffix(tail, "/selection"):
			if id, found := strings.CutSuffix(tail, "/selection"); found && id != "" {
				server.speechDesignSelect(writer, request, current, id)
			} else {
				failure(writer, 404, "not_found", "")
			}
		case strings.HasSuffix(tail, "/deletion"):
			if id, found := strings.CutSuffix(tail, "/deletion"); found && id != "" {
				server.speechDesignDelete(writer, request, current, id)
			} else {
				failure(writer, 404, "not_found", "")
			}
		case strings.HasSuffix(tail, "/check"):
			if id, found := strings.CutSuffix(tail, "/check"); found && id != "" {
				server.speechDesignCheck(writer, request, current, id)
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

// speechDesignModelConfig serves the per-model capability/candidate/price
// editor inside the console transaction (the platform role was already
// enforced).
func (server *Server) speechDesignModelConfig(writer http.ResponseWriter, request *http.Request, transaction *sql.Tx, principal Principal, alias string) {
	if server.Store.Schema < speechDesignSchemaLevel {
		failure(writer, 410, "storage_schema_required", "")
		return
	}
	switch request.Method {
	case http.MethodGet:
		view, code := speechDesignConfigRead(transaction, alias)
		if code != "" {
			failure(writer, speechDesignStatusForCode(code), code, "")
			return
		}
		reply(writer, 200, view)
	case http.MethodPut:
		var input speechDesignConfigInput
		if jsonInput(writer, request, &input) != nil {
			failure(writer, 400, "invalid_request", "")
			return
		}
		view, code, status := speechDesignConfigApply(transaction, principal, alias, input, server.Store.now())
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

func (server *Server) speechDesignCreate(writer http.ResponseWriter, request *http.Request, current session) {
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
	var input speechDesignInput
	if jsonInput(writer, request, &input) != nil {
		failure(writer, 400, "invalid_request", "")
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	requestID := randomSecret(16)
	admission, code, status := server.admitSpeechDesign(principal, tenantID, keyID, operation, requestID, input, server.Store.now())
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	if admission.Replay != nil {
		reply(writer, 200, admission.Replay)
		return
	}
	reply(writer, 202, mustSpeechDesignProjection(server, admission.Row.RequestID))
}

func mustSpeechDesignProjection(server *Server, requestID string) map[string]any {
	projection, err := server.speechDesignReadProjection(requestID)
	if err != nil {
		return map[string]any{"request_id": requestID}
	}
	return projection
}

func (server *Server) speechDesignList(writer http.ResponseWriter, request *http.Request, current session) {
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
	alias := strings.TrimSpace(request.URL.Query().Get("alias"))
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
	rows, err := listSpeechDesigns(transaction, tenantID, principal.ID, alias, cursor, int64(limit))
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
		projection, ok := speechDesignProjection(transaction, row.row, now, false)
		if !ok {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		values = append(values, projection)
		lastRow = row.rowid
	}
	reply(writer, 200, map[string]any{"data": values, "next_cursor": next})
}

func (server *Server) speechDesignAvailable(writer http.ResponseWriter, request *http.Request, current session) {
	tenantID := request.URL.Query().Get("tenant")
	alias := request.URL.Query().Get("alias")
	keyID := request.URL.Query().Get("key")
	if tenantID == "" || alias == "" {
		failure(writer, 400, "tenant_required", "")
		return
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	value, code, status := server.speechDesignAvailableFor(principal, tenantID, keyID, alias)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	reply(writer, 200, value)
}

func (server *Server) speechDesignDetail(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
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
	if _, code, status := server.speechDesignVisibleJob(principal, tenantID, requestID); code != "" {
		failure(writer, status, code, "")
		return
	}
	projection, err := server.speechDesignReadProjection(requestID)
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	reply(writer, 200, projection)
}

func (server *Server) speechDesignTrial(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	row, data, format, code, status := server.loadSpeechDesignDemo(principal, requestID)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	contentType, extension := speechDesignAudioType(format)
	writer.Header().Set("Content-Type", contentType)
	writer.Header().Set("Content-Length", strconv.Itoa(len(data)))
	writer.Header().Set("Cache-Control", "no-store")
	if request.URL.Query().Get("download") == "1" {
		writer.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s-%s.%s\"", sanitizeVideoFilename(row.Alias), shortSpeechID(row.RequestID), extension))
	} else {
		writer.Header().Set("Content-Disposition", "inline")
	}
	_, _ = writer.Write(data)
}

func speechDesignAudioType(format string) (string, string) {
	switch format {
	case "wav":
		return "audio/wav", "wav"
	case "m4a":
		return "audio/mp4", "m4a"
	default:
		return "audio/mpeg", "mp3"
	}
}

func (server *Server) speechDesignSelect(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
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
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	projection, code, status := server.selectSpeechDesign(principal, tenantID, keyID, requestID, server.Store.now())
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	reply(writer, 200, projection)
}

func (server *Server) speechDesignDelete(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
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
	projection, code, status := server.deleteSpeechDesign(principal, tenantID, keyID, operation, requestID)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	reply(writer, 200, projection)
}

func (server *Server) speechDesignCheck(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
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
	projection, code, status := server.checkSpeechDesign(principal, tenantID, requestID)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	reply(writer, 200, projection)
}
