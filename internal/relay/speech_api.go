package relay

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// Console speech synthesis API (design §3). Four routes under
// /admin/api/speech/ dispatch beside consoleAPI and videoAPI: they never take
// server.mu, because the synthesis call is a second-scale provider round trip.
// This file is transport adaptation only: route, decode, map the use case's
// outcome to a status and write the response. The application use case lives in
// speech_lifecycle.go, operation-level atomic storage and transaction sequencing
// in speech_store.go, rules in speech_policy.go, character accounting in
// speech_accounting.go.

func (server *Server) speechRequired(writer http.ResponseWriter) bool {
	if speechSchemaReady(server.Store.Schema) {
		return true
	}
	failure(writer, 410, "storage_schema_required", "")
	return false
}

// speechAPI reports whether it handled the request.
func (server *Server) speechAPI(writer http.ResponseWriter, request *http.Request, current session) bool {
	path := request.URL.Path
	if !strings.HasPrefix(path, "/admin/api/speech/") {
		return false
	}
	if !server.speechRequired(writer) {
		return true
	}
	remainder := strings.TrimPrefix(path, "/admin/api/speech/")
	switch {
	case remainder == "voices" && request.Method == http.MethodGet:
		server.speechVoices(writer, request, current)
	case remainder == "syntheses" && request.Method == http.MethodPost:
		server.speechSynthesize(writer, request, current)
	case strings.HasPrefix(remainder, "syntheses/") && request.Method == http.MethodGet:
		tail := strings.TrimPrefix(remainder, "syntheses/")
		if id, found := strings.CutSuffix(tail, "/audio"); found && id != "" {
			server.speechAudio(writer, request, current, id)
		} else {
			failure(writer, 404, "not_found", "")
		}
	case strings.HasPrefix(remainder, "syntheses/") && request.Method == http.MethodPost:
		tail := strings.TrimPrefix(remainder, "syntheses/")
		if id, found := strings.CutSuffix(tail, "/reconciliation"); found && id != "" {
			server.speechReconcile(writer, request, current, id)
		} else {
			failure(writer, 404, "not_found", "")
		}
	default:
		failure(writer, 404, "not_found", "")
	}
	return true
}

// speechKeyID reads the non-secret key identifier header.
func speechKeyID(request *http.Request) string {
	return request.Header.Get("X-Console-Key-ID")
}

func (server *Server) speechVoices(writer http.ResponseWriter, request *http.Request, current session) {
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
	refresh := request.URL.Query().Get("refresh") == "1"
	result, code, status := server.listSpeechVoices(request.Context(), principal, tenantID, keyID, alias, refresh)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	reply(writer, 200, result)
}

func (server *Server) speechSynthesize(writer http.ResponseWriter, request *http.Request, current session) {
	tenantID := request.URL.Query().Get("tenant")
	keyID := speechKeyID(request)
	if tenantID == "" {
		failure(writer, 400, "tenant_required", "")
		return
	}
	if keyID == "" {
		failure(writer, 401, "unauthorized", "")
		return
	}
	var input SpeechSynthesisInput
	if jsonInput(writer, request, &input) != nil {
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
	outcome := server.synthesizeSpeech(request.Context(), tenantID, keyID, principal, operation, input)
	if outcome.Code != "" {
		failure(writer, outcome.Status, outcome.Code, outcome.RequestID)
		return
	}
	reply(writer, 200, outcome.Projection)
}

func (server *Server) speechAudio(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	row, data, code, status := server.loadSpeechAudio(principal, requestID)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	writer.Header().Set("Content-Type", "audio/mpeg")
	writer.Header().Set("Content-Length", strconv.Itoa(len(data)))
	writer.Header().Set("Cache-Control", "no-store")
	if request.URL.Query().Get("download") == "1" {
		writer.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s-%s.mp3\"", sanitizeVideoFilename(row.Alias), row.RequestID[:8]))
	} else {
		writer.Header().Set("Content-Disposition", "inline")
	}
	_, _ = writer.Write(data)
}

func (server *Server) speechReconcile(writer http.ResponseWriter, request *http.Request, current session, requestID string) {
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return
	}
	if !principal.Platform {
		failure(writer, 403, "forbidden", "")
		return
	}
	var input speechReconciliationInput
	if jsonInput(writer, request, &input) != nil || !validSpeechReconciliationInput(input) {
		failure(writer, 400, "invalid_request", "")
		return
	}
	result, code, status := server.reconcileSpeechSynthesis(requestID, input)
	if code != "" {
		failure(writer, status, code, "")
		return
	}
	reply(writer, 200, result)
}
