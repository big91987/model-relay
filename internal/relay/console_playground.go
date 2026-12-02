package relay

import (
	"net/http"
	"time"
)

const playgroundChatPath = "/admin/api/workspace/playground/chat/completions"

// playgroundAPI serves the console-authenticated playground gateway entry.
//
// The browser never handles the application key's secret here: it sends only
// the key ID plus the ordinary console session, Origin and CSRF material that
// admin() already verified. The request then enters the same gateway lifecycle
// as the public Bearer route — one contract, one record, one admission
// transaction, one routing/SSE/settlement path — with the selected key as the
// sole identity. Session authentication does not widen that identity: model,
// quota, rate limit and log attribution all follow the key, and the admission
// transaction re-checks the key before dispatch.
func (server *Server) playgroundAPI(writer http.ResponseWriter, request *http.Request, current session) bool {
	if request.URL.Path != playgroundChatPath {
		return false
	}
	if request.Method != http.MethodPost {
		failure(writer, 405, "method_not_allowed", "")
		return true
	}
	tenantID := request.URL.Query().Get("tenant")
	if tenantID == "" {
		failure(writer, 400, "tenant_required", "")
		return true
	}
	keyID := request.Header.Get("X-Console-Key-ID")
	if !validName(keyID) {
		failure(writer, 400, "invalid_request", "")
		return true
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return true
	}
	resolver := playgroundIdentity{server: server, principal: principal, tenantID: tenantID, keyID: keyID}
	server.serveGeneration(writer, request, endpointChat, server.gatewayIdentityFor(resolver))
	return true
}

// playgroundIdentity is the console entry's gateway resolver. It owns only the
// session-scoped policy — which key the header names and whether this caller
// may use it in the requested tenant — and leaves attribution and the refresh/
// confirm wiring to gatewayIdentityFor.
type playgroundIdentity struct {
	server    *Server
	principal Principal
	tenantID  string
	keyID     string
}

func (identity playgroundIdentity) initial() (string, bool, bool) {
	exists, usable := consoleKeyAccess(identity.server.Store.DB, identity.principal, identity.tenantID, identity.keyID, identity.server.Store.now())
	return identity.keyID, exists, usable
}

func (identity playgroundIdentity) recheck(query identityQuery) (string, bool, bool) {
	exists, usable := consoleKeyAccess(query, identity.principal, identity.tenantID, identity.keyID, identity.server.Store.now())
	return identity.keyID, exists, usable
}

// consoleKeyAccess reports whether the key exists at all inside the requested
// tenant (exists) and whether this caller may use it right now (usable). The
// key-lifecycle half comes from the shared loadKeyAccess predicate; this
// function adds only the console-scoped tenant/role/diagnostic-assignment rule.
// The second result re-runs inside the admission transaction, so revocation,
// disabling, expiry, rotation retirement, tenant-scope drift, role changes and
// diagnostic-assignment changes take effect on the next call without any
// separate invalidation path.
//
// A paused tenant is deliberately not checked here: admit keeps returning
// tenant_paused for it, with the same 403 semantics as every other gateway
// route.
func consoleKeyAccess(query identityQuery, principal Principal, tenantID, keyID string, now time.Time) (bool, bool) {
	access, exists := loadKeyAccess(query, keyID, now)
	if !exists || access.Tenant != tenantID {
		return false, false
	}
	if !access.usable(now, nil) {
		return true, false
	}
	role, err := roleFor(query, principal, tenantID)
	if err != nil {
		return true, false
	}
	switch role {
	case "administrator":
		return true, true
	case "developer":
		assigned, err := developerAssigned(query, keyID, tenantID, principal.ID)
		if err != nil || !assigned {
			return true, false
		}
		return true, true
	}
	return true, false
}
