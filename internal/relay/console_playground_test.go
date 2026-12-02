package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// playgroundUpstream records every dispatch so the tests can prove both the
// upstream credential boundary and that local refusals never reach a provider.
type playgroundUpstream struct {
	mu        sync.Mutex
	auth      []string
	consoleID []string
}

func (value *playgroundUpstream) snapshot() (auth []string, consoleID []string) {
	value.mu.Lock()
	defer value.mu.Unlock()
	return append([]string(nil), value.auth...), append([]string(nil), value.consoleID...)
}

func newPlaygroundUpstream(fixture *governedFixture, recorder *playgroundUpstream) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		fixture.hits.Add(1)
		recorder.mu.Lock()
		recorder.auth = append(recorder.auth, request.Header.Get("Authorization"))
		recorder.consoleID = append(recorder.consoleID, request.Header.Get("X-Console-Key-ID"))
		recorder.mu.Unlock()
		var input struct {
			Stream   bool `json:"stream"`
			MaxToken int  `json:"max_tokens"`
		}
		_ = json.NewDecoder(request.Body).Decode(&input)
		if input.Stream {
			writer.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(writer, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"selected stream\"}}]}\n\n")
			writer.(http.Flusher).Flush()
			fmt.Fprint(writer, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":4,\"total_tokens\":7}}\n\ndata: [DONE]\n\n")
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprint(writer, `{"choices":[{"message":{"role":"assistant","content":"selected reply"}}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
	})
}

type playgroundReceipt struct {
	Status int
	ID     string
	Body   string
}

// playgroundCall sends through the console-authenticated playground entry with
// the caller's session cookie and CSRF token. It never sets Authorization.
func (fixture *governedFixture) playgroundCall(client *consoleClient, tenant, keyID string, body map[string]any, operation string) playgroundReceipt {
	fixture.test.Helper()
	data, _ := json.Marshal(body)
	path := playgroundChatPath
	if tenant != "" {
		path += "?tenant=" + url.QueryEscape(tenant)
	}
	request := httptest.NewRequest(http.MethodPost, "http://"+fixture.server.Config.Authority+path, bytes.NewReader(data))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://"+fixture.server.Config.Authority)
	if client != nil {
		request.Header.Set("X-CSRF-Token", client.csrf)
	}
	if keyID != "" {
		request.Header.Set("X-Console-Key-ID", keyID)
	}
	if operation != "" {
		request.Header.Set("Idempotency-Key", operation)
	}
	if client != nil && client.cookie != nil {
		request.AddCookie(client.cookie)
	}
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	return playgroundReceipt{Status: writer.Code, ID: writer.Header().Get("X-Request-ID"), Body: writer.Body.String()}
}

func addPlaygroundChatModel(test *testing.T, admin *consoleClient, tenant, alias string) {
	test.Helper()
	status, _ := admin.call("POST", "models", map[string]any{"alias": alias, "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "controlled", "enabled": true, "priority": 0, "weight": 1}}}, "")
	if status != 201 {
		test.Fatal("playground model", alias, status)
	}
	if status, _ := admin.call("PUT", "models/"+alias+"/tenant-grants", map[string]any{"tenants": []string{tenant}}, ""); status != 200 {
		test.Fatal("playground model grant", alias, status)
	}
	if status, _ := admin.call("PUT", "models/"+alias+"/bounds", map[string]any{"upstream_id": 1, "max_input": 100, "max_output": 100, "evidence": "controlled contractual cap, not supplier validation"}, ""); status != 200 {
		test.Fatal("playground model bound", alias, status)
	}
	if status, _ := admin.call("POST", "models/"+alias+"/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_input_rate": 1000000, "cost_output_rate": 2000000, "tenant_input_rate": 1000000, "tenant_output_rate": 1000000}}}, "playground-price-"+alias); status != 201 {
		test.Fatal("playground model price", alias, status)
	}
}

func issuePlaygroundKey(test *testing.T, admin *consoleClient, tenant, name string, models []string, expires *string) (string, string) {
	test.Helper()
	status, issued := admin.call("POST", "tenants/"+tenant+"/keys", KeyInput{Name: name, Application: "playground", Enabled: true, Models: models, Expires: expires}, "playground-"+name)
	if status != 201 {
		test.Fatal("playground key", name, status)
	}
	return issued["id"].(string), issued["key"].(string)
}

func playgroundMember(test *testing.T, admin *consoleClient, fixture *governedFixture, tenant, account, role string) *consoleClient {
	test.Helper()
	status, invitation := admin.call("POST", "tenants/"+tenant+"/invitations", map[string]any{"account": account, "role": role}, "")
	if status != 201 {
		test.Fatal("invite member", role, status)
	}
	person := &consoleClient{test: test, server: fixture.server}
	if status, _ := person.call("POST", "invitations/accept", map[string]any{"token": invitation["acceptance_token"], "password": "controlled-playground-password"}, ""); status != 200 {
		test.Fatal("accept member", role, status)
	}
	if status, _ := person.call("POST", "login", map[string]any{"account": account, "password": "controlled-playground-password"}, ""); status != 200 {
		test.Fatal("login member", role, status)
	}
	return person
}

func keyRevision(test *testing.T, admin *consoleClient, tenant, keyID string) int64 {
	test.Helper()
	status, value := admin.call("GET", "tenants/"+tenant+"/keys/"+keyID, nil, "")
	if status != 200 {
		test.Fatal("key read", keyID, status)
	}
	return int64(value["revision"].(float64))
}

func joinPlayground(body map[string]any) map[string]any {
	body["messages"] = []map[string]string{{"role": "user", "content": "controlled selected key"}}
	body["max_tokens"] = 100
	return body
}

func TestPlaygroundSelectedKeyActualHTTP(t *testing.T) {
	t.Parallel()
	playgroundSelectedKeyScenario(t, true)
}

func TestPlaygroundSelectedKeyInProcess(t *testing.T) {
	t.Parallel()
	playgroundSelectedKeyScenario(t, false)
}

func playgroundSelectedKeyScenario(t *testing.T, actualHTTP bool) {
	recorder := &playgroundUpstream{}
	fixture := governedInstallationWithHandler(t, actualHTTP, func(current *governedFixture) http.Handler {
		return newPlaygroundUpstream(current, recorder)
	})
	admin := &fixture.admin
	tenant := fixture.tenant

	addPlaygroundChatModel(t, admin, tenant, "governed-two")
	keyA, secretA := issuePlaygroundKey(t, admin, tenant, "playground-a", []string{"governed"}, nil)
	keyB, secretB := issuePlaygroundKey(t, admin, tenant, "playground-b", []string{"governed", "governed-two"}, nil)

	// Reading the key list is a read-only projection. It must not create a
	// request record, admission, charge or usage row: the Playground loads this
	// list before every send, so a write here would fabricate calls and usage.
	accountingBeforeList := playgroundAccountingRows(t, fixture)
	if requests, admissions, charges, usage := accountingBeforeList[0], accountingBeforeList[1], accountingBeforeList[2], accountingBeforeList[3]; requests != 0 || admissions != 0 || charges != 0 || usage != 0 {
		t.Fatal("fixture must start without accounting rows", accountingBeforeList)
	}

	// The key list carries server-derived usability and callable chat models.
	// It is the set form of the same lifecycle and grant predicates the gateway
	// confirms, so the console UI never re-derives either rule.
	projected := playgroundKeyList(t, admin, tenant)
	if after := playgroundAccountingRows(t, fixture); after != accountingBeforeList {
		t.Fatal("read-only key list must not change accounting rows", accountingBeforeList, after)
	}
	if row := projected[keyA]; row["usable"] != true || strings.Join(playgroundChatModels(row), ",") != "governed" {
		t.Fatal("projection for key A", row["usable"], playgroundChatModels(row))
	}
	if row := projected[keyB]; row["usable"] != true || strings.Join(playgroundChatModels(row), ",") != "governed,governed-two" {
		t.Fatal("projection for key B", row["usable"], playgroundChatModels(row))
	}

	// Success: non-streaming call attributed to the selected key only.
	body := joinPlayground(map[string]any{"model": "governed"})
	hits := fixture.hits.Load()
	success := fixture.playgroundCall(admin, tenant, keyB, body, "")
	if success.Status != 200 || !strings.Contains(success.Body, "selected reply") || success.ID == "" {
		t.Fatalf("selected key success: %d %q %q", success.Status, success.ID, success.Body)
	}
	if fixture.hits.Load() != hits+1 {
		t.Fatal("selected key call did not dispatch exactly once")
	}
	var recordKey, recordState string
	if fixture.store.DB.QueryRow("SELECT key_id,state FROM requests WHERE id=?", success.ID).Scan(&recordKey, &recordState) != nil || recordKey != keyB || recordState != "success" {
		t.Fatal("record attribution", recordKey, recordState)
	}
	var admissionKey string
	if fixture.store.DB.QueryRow("SELECT key_id FROM admissions WHERE request_id=?", success.ID).Scan(&admissionKey) != nil || admissionKey != keyB {
		t.Fatal("admission attribution", admissionKey)
	}
	var chargeKey string
	if fixture.store.DB.QueryRow("SELECT a.key_id FROM charge_entries c JOIN admissions a ON a.request_id=c.request_id WHERE c.request_id=?", success.ID).Scan(&chargeKey) != nil || chargeKey != keyB {
		t.Fatal("charge attribution", chargeKey)
	}
	auths, consoleIDs := recorder.snapshot()
	if auths[len(auths)-1] != "Bearer controlled-only" {
		t.Fatal("upstream must use its own credential", auths[len(auths)-1])
	}
	if consoleIDs[len(consoleIDs)-1] != "" {
		t.Fatal("console key header must not be forwarded upstream")
	}

	// Streaming shares the same path, record and usage settlement.
	streamBody := joinPlayground(map[string]any{"model": "governed", "stream": true})
	streamed := fixture.playgroundCall(admin, tenant, keyB, streamBody, "")
	if streamed.Status != 200 || !strings.Contains(streamed.Body, "selected stream") || !strings.Contains(streamed.Body, "prompt_tokens") || !strings.Contains(streamed.Body, "[DONE]") {
		t.Fatalf("selected key SSE: %d %q", streamed.Status, streamed.Body)
	}

	// Model authorization is the selected key's intersection, not the admin's.
	hits = fixture.hits.Load()
	denied := fixture.playgroundCall(admin, tenant, keyA, joinPlayground(map[string]any{"model": "governed-two"}), "")
	if denied.Status != 403 || !strings.Contains(denied.Body, "model_forbidden") || fixture.hits.Load() != hits {
		t.Fatalf("key A must not use model two: %d %q hits=%d", denied.Status, denied.Body, fixture.hits.Load()-hits)
	}
	var deniedKey, deniedState, deniedCode string
	if fixture.store.DB.QueryRow("SELECT key_id,state,error_code FROM requests WHERE id=?", denied.ID).Scan(&deniedKey, &deniedState, &deniedCode) != nil || deniedKey != keyA || deniedState != "rejected" || deniedCode != "model_forbidden" {
		t.Fatal("denied record attribution", deniedKey, deniedState, deniedCode)
	}
	if allowed := fixture.playgroundCall(admin, tenant, keyB, joinPlayground(map[string]any{"model": "governed-two"}), ""); allowed.Status != 200 {
		t.Fatal("key B must use model two", allowed.Status)
	}

	// Tenant grant removal narrows the intersection even though the key grant
	// still names the alias.
	if status, _ := admin.call("PUT", "models/governed-two/tenant-grants", map[string]any{"tenants": []string{}}, ""); status != 200 {
		t.Fatal("revoke tenant grant", status)
	}
	if status := fixture.playgroundCall(admin, tenant, keyB, joinPlayground(map[string]any{"model": "governed-two"}), "").Status; status != 403 {
		t.Fatal("tenant grant removal must forbid", status)
	}
	// A list read between calls, when rows already exist, must leave them intact.
	accountingBeforeList = playgroundAccountingRows(t, fixture)
	if row := playgroundKeyList(t, admin, tenant)[keyB]; strings.Join(playgroundChatModels(row), ",") != "governed" {
		t.Fatal("tenant grant removal must narrow the projection", playgroundChatModels(row))
	}
	if after := playgroundAccountingRows(t, fixture); after != accountingBeforeList {
		t.Fatal("key list read must not alter existing accounting rows", accountingBeforeList, after)
	}
	if status, _ := admin.call("PUT", "models/governed-two/tenant-grants", map[string]any{"tenants": []string{tenant}}, ""); status != 200 {
		t.Fatal("restore tenant grant", status)
	}

	// A disabled model and a non-chat capability keep the public gateway's
	// existing error semantics; neither reaches admission or the upstream.
	if status, _ := admin.call("POST", "models", map[string]any{"alias": "governed-off", "kind": "chat", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "controlled", "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 201 {
		t.Fatal("disabled model create", status)
	}
	if status, _ := admin.call("PUT", "models/governed-off/tenant-grants", map[string]any{"tenants": []string{tenant}}, ""); status != 200 {
		t.Fatal("disabled model grant", status)
	}
	keyOff, _ := issuePlaygroundKey(t, admin, tenant, "playground-off", []string{"governed-off"}, nil)
	if status, current := admin.call("GET", "models/governed-off", nil, ""); status != 200 {
		t.Fatal("disabled model read", status)
	} else if status, _ := admin.call("PATCH", "models/governed-off", map[string]any{"expected_revision": int64(current["revision"].(float64)), "enabled": false, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "controlled", "enabled": true, "priority": 0, "weight": 1}}}, "disable-playground-model"); status != 200 {
		t.Fatal("disable model", status)
	}
	hits = fixture.hits.Load()
	if disabled := fixture.playgroundCall(admin, tenant, keyOff, joinPlayground(map[string]any{"model": "governed-off"}), ""); disabled.Status != 404 || !strings.Contains(disabled.Body, "model_unavailable") || fixture.hits.Load() != hits {
		t.Fatal("disabled model", disabled.Status, fixture.hits.Load()-hits)
	}
	if status, _ := admin.call("POST", "models", map[string]any{"alias": "governed-embed", "kind": "embeddings", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "controlled-embed", "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 201 {
		t.Fatal("embeddings model create", status)
	}
	if status, _ := admin.call("PUT", "models/governed-embed/tenant-grants", map[string]any{"tenants": []string{tenant}}, ""); status != 200 {
		t.Fatal("embeddings model grant", status)
	}
	keyEmbed, _ := issuePlaygroundKey(t, admin, tenant, "playground-embed", []string{"governed-embed"}, nil)
	projected = playgroundKeyList(t, admin, tenant)
	if row := projected[keyOff]; len(playgroundChatModels(row)) != 0 {
		t.Fatal("disabled model must not appear as callable", playgroundChatModels(row))
	}
	if row := projected[keyEmbed]; len(playgroundChatModels(row)) != 0 {
		t.Fatal("embeddings model must not appear as callable chat", playgroundChatModels(row))
	}
	hits = fixture.hits.Load()
	if capability := fixture.playgroundCall(admin, tenant, keyEmbed, joinPlayground(map[string]any{"model": "governed-embed"}), ""); capability.Status != 400 || !strings.Contains(capability.Body, "model_not_chat") || fixture.hits.Load() != hits {
		t.Fatal("embeddings on chat entry", capability.Status)
	}

	// Unknown and cross-tenant keys are indistinguishable and leave key_id empty.
	otherStatus, other := admin.call("POST", "tenants", map[string]any{"name": "playground other tenant"}, "")
	if otherStatus != 201 {
		t.Fatal("other tenant", otherStatus)
	}
	otherTenant := other["id"].(string)
	addPlaygroundChatModel(t, admin, otherTenant, "governed-other")
	keyC, _ := issuePlaygroundKey(t, admin, otherTenant, "playground-c", []string{"governed-other"}, nil)
	hits = fixture.hits.Load()
	crossTenant := fixture.playgroundCall(admin, tenant, keyC, body, "")
	if crossTenant.Status != 401 || fixture.hits.Load() != hits {
		t.Fatal("cross-tenant key must be rejected without dispatch", crossTenant.Status)
	}
	var emptyKey string
	if fixture.store.DB.QueryRow("SELECT coalesce(key_id,'') FROM requests WHERE id=?", crossTenant.ID).Scan(&emptyKey) != nil || emptyKey != "" {
		t.Fatal("cross-tenant rejection must not attribute the foreign key", emptyKey)
	}
	unknown := fixture.playgroundCall(admin, tenant, "absent-key-id", body, "")
	if unknown.Status != 401 || fixture.hits.Load() != hits {
		t.Fatal("unknown key must be rejected", unknown.Status)
	}
	if fixture.store.DB.QueryRow("SELECT coalesce(key_id,'') FROM requests WHERE id=?", unknown.ID).Scan(&emptyKey) != nil || emptyKey != "" {
		t.Fatal("unknown key rejection must leave key_id empty", emptyKey)
	}

	// Session, CSRF and tenant-scope preconditions fail before the gateway.
	if status := fixture.playgroundCall(nil, tenant, keyB, body, "").Status; status != 401 {
		t.Fatal("missing session must be 401", status)
	}
	noCSRF := fixture.playgroundCall(&consoleClient{test: t, server: fixture.server, cookie: admin.cookie}, tenant, keyB, body, "")
	if noCSRF.Status != 403 || !strings.Contains(noCSRF.Body, "invalid_csrf") {
		t.Fatal("missing CSRF must be 403", noCSRF.Status)
	}
	if status := fixture.playgroundCall(admin, "", keyB, body, "").Status; status != 400 {
		t.Fatal("tenant required", status)
	}

	// Role gating: finance observers and unassigned developers cannot use a key,
	// assigned developers can, and administrators never widen the key itself.
	people := map[string]*consoleClient{}
	personIDs := map[string]string{}
	for _, role := range []string{"developer", "finance"} {
		account := "playground-" + role + "@controlled.example"
		status, invitation := admin.call("POST", "tenants/"+tenant+"/invitations", map[string]any{"account": account, "role": role}, "")
		if status != 201 {
			t.Fatal("invite", role, status)
		}
		person := &consoleClient{test: t, server: fixture.server}
		if status, _ := person.call("POST", "invitations/accept", map[string]any{"token": invitation["acceptance_token"], "password": "controlled-playground-password"}, ""); status != 200 {
			t.Fatal("accept", role, status)
		}
		if status, _ := person.call("POST", "login", map[string]any{"account": account, "password": "controlled-playground-password"}, ""); status != 200 {
			t.Fatal("login", role, status)
		}
		status, identity := person.call("GET", "identity", nil, "")
		if status != 200 {
			t.Fatal("identity", role, status)
		}
		personIDs[role] = identity["id"].(string)
		people[role] = person
	}
	hits = fixture.hits.Load()
	if status := fixture.playgroundCall(people["finance"], tenant, keyB, body, "").Status; status != 401 {
		t.Fatal("finance observer must not use the selected key", status)
	}
	if status := fixture.playgroundCall(people["developer"], tenant, keyB, body, "").Status; status != 401 {
		t.Fatal("unassigned developer must not use the key", status)
	}
	if got := fixture.hits.Load(); got != hits {
		t.Fatal("role refusals must not dispatch", got-hits)
	}
	keyBRevision := keyRevision(t, admin, tenant, keyB)
	if status, _ := admin.call("PATCH", "tenants/"+tenant+"/keys/"+keyB, KeyInput{Name: "playground-b", Application: "playground", Enabled: true, Models: []string{"governed", "governed-two"}, Diagnostics: []string{personIDs["developer"]}, Revision: keyBRevision}, "assign-playground-developer"); status != 200 {
		t.Fatal("assign developer", status)
	}
	if status := fixture.playgroundCall(people["developer"], tenant, keyB, body, "").Status; status != 200 {
		t.Fatal("assigned developer must use the key", status)
	}
	// Revoking the diagnostic assignment stops the very next call.
	keyBRevision = keyRevision(t, admin, tenant, keyB)
	if status, _ := admin.call("PATCH", "tenants/"+tenant+"/keys/"+keyB, KeyInput{Name: "playground-b", Application: "playground", Enabled: true, Models: []string{"governed", "governed-two"}, Diagnostics: []string{}, Revision: keyBRevision}, "unassign-playground-developer"); status != 200 {
		t.Fatal("unassign developer", status)
	}
	if status := fixture.playgroundCall(people["developer"], tenant, keyB, body, "").Status; status != 401 {
		t.Fatal("removed assignment must fail on the next call", status)
	}
	// A tenant administrator may select the tenant's key; a member of another
	// tenant cannot reach it even with its ID.
	tenantAdministrator := playgroundMember(t, admin, fixture, tenant, "playground-tenant-admin@controlled.example", "administrator")
	if status := fixture.playgroundCall(tenantAdministrator, tenant, keyB, body, "").Status; status != 200 {
		t.Fatal("tenant administrator must use the tenant key", status)
	}
	otherAdministrator := playgroundMember(t, admin, fixture, otherTenant, "playground-other-admin@controlled.example", "administrator")
	hits = fixture.hits.Load()
	if status := fixture.playgroundCall(otherAdministrator, tenant, keyC, body, "").Status; status != 401 || fixture.hits.Load() != hits {
		t.Fatal("another tenant's member must not reach the key", status)
	}

	// Paused tenant keeps the existing 403 semantics.
	if status, _ := admin.call("PATCH", "tenants/"+tenant, map[string]any{"active": false}, ""); status != 200 {
		t.Fatal("pause tenant", status)
	}
	paused := fixture.playgroundCall(admin, tenant, keyB, body, "")
	if paused.Status != 403 || !strings.Contains(paused.Body, "tenant_paused") {
		t.Fatal("paused tenant", paused.Status, paused.Body)
	}
	for id, row := range playgroundKeyList(t, admin, tenant) {
		if row["usable"] != false {
			t.Fatal("paused tenant must mark every key unusable", id)
		}
	}
	if status, _ := admin.call("PATCH", "tenants/"+tenant, map[string]any{"active": true}, ""); status != 200 {
		t.Fatal("resume tenant", status)
	}

	// Rotation keeps the same key identity usable; revocation stops the next call.
	keyARevision := keyRevision(t, admin, tenant, keyA)
	rotated := fixture.playgroundCall(admin, tenant, keyA, body, "")
	if rotated.Status != 200 {
		t.Fatal("pre-rotation call", rotated.Status)
	}
	keyARevision = keyRevision(t, admin, tenant, keyA)
	status, rotation := admin.call("POST", "tenants/"+tenant+"/keys/"+keyA+"/rotations", map[string]any{"transition_hours": 0, "expected_revision": keyARevision}, "rotate-playground-a")
	if status != 200 {
		t.Fatal("rotate", status)
	}
	newSecret := rotation["key"].(string)
	if newSecret == secretA {
		t.Fatal("rotation must issue a new secret")
	}
	if status := fixture.playgroundCall(admin, tenant, keyA, body, "").Status; status != 200 {
		t.Fatal("rotation must keep the key identity usable", status)
	}
	status, listed := admin.call("GET", "tenants/"+tenant+"/keys/"+keyA, nil, "")
	if status != 200 || listed["hint"] != newSecret[:11] {
		t.Fatal("list hint must reflect the current generation", status, listed["hint"])
	}
	hits = fixture.hits.Load()
	keyARevision = keyRevision(t, admin, tenant, keyA)
	if status, _ := admin.call("POST", "tenants/"+tenant+"/keys/"+keyA+"/revoke", map[string]any{"transition_hours": 0, "expected_revision": keyARevision}, "revoke-playground-a"); status != 200 {
		t.Fatal("revoke", status)
	}
	revoked := fixture.playgroundCall(admin, tenant, keyA, body, "")
	if revoked.Status != 401 || fixture.hits.Load() != hits {
		t.Fatal("revoked key must fail on the next call", revoked.Status)
	}
	if row := playgroundKeyList(t, admin, tenant)[keyA]; row["usable"] != false {
		t.Fatal("revoked key must be marked unusable", row["usable"])
	}
	if fixture.store.DB.QueryRow("SELECT coalesce(key_id,'') FROM requests WHERE id=?", revoked.ID).Scan(&emptyKey) != nil || emptyKey != keyA {
		t.Fatal("revoked key rejection keeps attribution", emptyKey)
	}
	status, keysList := admin.call("GET", "tenants/"+tenant+"/keys", nil, "")
	if status != 200 {
		t.Fatal("key list", status)
	}
	for _, entry := range keysList["items"].([]any) {
		row := entry.(map[string]any)
		if row["id"] == keyA && row["revoked"] != true {
			t.Fatal("revoked key must be marked revoked in the list")
		}
	}
	if strings.Contains(fmt.Sprint(keysList), "digest") || strings.Contains(fmt.Sprint(keysList), secretB) || strings.Contains(fmt.Sprint(keysList), newSecret) {
		t.Fatal("key list must not expose digests or original secrets")
	}

	// Expired keys stop working without touching stored rows to force a result.
	expiryClock := time.Unix(0, fixture.clock.Load()).Add(30 * time.Minute)
	expiry := expiryClock.UTC().Format(time.RFC3339Nano)
	keyE, _ := issuePlaygroundKey(t, admin, tenant, "playground-expiring", []string{"governed"}, &expiry)
	if status := fixture.playgroundCall(admin, tenant, keyE, body, "").Status; status != 200 {
		t.Fatal("unexpired key call", status)
	}
	fixture.clock.Store(expiryClock.Add(time.Hour).UnixNano())
	if status := fixture.playgroundCall(admin, tenant, keyE, body, "").Status; status != 401 {
		t.Fatal("expired key must fail", status)
	}
	if row := playgroundKeyList(t, admin, tenant)[keyE]; row["usable"] != false {
		t.Fatal("expired key must be marked unusable", row["usable"])
	}

	// Key-level quota uses the same admission transaction and owner.
	keyF, _ := issuePlaygroundKey(t, admin, tenant, "playground-quota", []string{"governed"}, nil)
	if status, _ := admin.call("PUT", "tenants/"+tenant+"/keys/"+keyF+"/limits", ResourceLimits{Calls: ptrInt64(1), Hard: true, Revision: 1}, ""); status != 200 {
		t.Fatal("key call limit", status)
	}
	if status := fixture.playgroundCall(admin, tenant, keyF, body, "").Status; status != 200 {
		t.Fatal("first limited call", status)
	}
	if status := fixture.playgroundCall(admin, tenant, keyF, body, "").Status; status != 429 {
		t.Fatal("second limited call", status)
	}

	// Idempotency is keyed by the selected key, and replay returns the prior ID.
	keyG, _ := issuePlaygroundKey(t, admin, tenant, "playground-idem", []string{"governed"}, nil)
	hits = fixture.hits.Load()
	first := fixture.playgroundCall(admin, tenant, keyG, body, "playground-idempotent-call")
	if first.Status != 200 {
		t.Fatal("idempotent first", first.Status)
	}
	replay := fixture.playgroundCall(admin, tenant, keyG, body, "playground-idempotent-call")
	if replay.Status != 409 || !strings.Contains(replay.Body, "logical_call_already_exists") || replay.ID != first.ID {
		t.Fatal("idempotent replay", replay.Status, replay.ID, first.ID)
	}
	if fixture.hits.Load() != hits+1 {
		t.Fatal("idempotent replay must not dispatch again")
	}
	conflictBody := joinPlayground(map[string]any{"model": "governed"})
	conflictBody["messages"] = []map[string]string{{"role": "user", "content": "different controlled input"}}
	conflict := fixture.playgroundCall(admin, tenant, keyG, conflictBody, "playground-idempotent-call")
	if conflict.Status != 409 || !strings.Contains(conflict.Body, "idempotency_conflict") {
		t.Fatal("idempotency conflict", conflict.Status)
	}

	// The public Bearer route ignores the console header entirely.
	_, secretH := issuePlaygroundKey(t, admin, tenant, "playground-manual", []string{"governed"}, nil)
	if manual := manualGenerationWithHeader(t, fixture, secretH, "governed", ""); manual.Status != 200 {
		t.Fatal("manual bearer regression", manual.Status)
	}
	if manual := manualGenerationWithHeader(t, fixture, secretB, "governed-two", ""); manual.Status != 200 {
		t.Fatal("manual bearer with model two", manual.Status)
	}
	if withHeader := manualGenerationWithHeader(t, fixture, secretH, "governed", keyB); withHeader.Status != 200 {
		t.Fatal("public route must ignore X-Console-Key-ID", withHeader.Status)
	}
	if mismatched := manualGenerationWithHeader(t, fixture, secretH, "governed-two", keyB); mismatched.Status != 403 {
		t.Fatal("console header must not widen the bearer identity", mismatched.Status)
	}
}

// playgroundAccountingRows snapshots the request lifecycle tables so a read-only
// console operation can be proven not to create calls or usage. The order is
// requests, admissions, charge entries, usage reconciliations.
func playgroundAccountingRows(test *testing.T, fixture *governedFixture) [4]int {
	test.Helper()
	var counts [4]int
	for index, table := range []string{"requests", "admissions", "charge_entries", "usage_reconciliations"} {
		if err := fixture.store.DB.QueryRow("SELECT count(*) FROM " + table).Scan(&counts[index]); err != nil {
			test.Fatal("count "+table, err)
		}
	}
	return counts
}

// playgroundKeyList reads the tenant key collection and indexes it by key ID so
// the scenario can assert the server-derived usability/model projection.
func playgroundKeyList(test *testing.T, admin *consoleClient, tenant string) map[string]map[string]any {
	test.Helper()
	status, body := admin.call("GET", "tenants/"+tenant+"/keys", nil, "")
	if status != 200 {
		test.Fatal("key list status", status)
	}
	items, valid := body["items"].([]any)
	if !valid {
		test.Fatal("key list envelope")
	}
	values := map[string]map[string]any{}
	for _, entry := range items {
		row, ok := entry.(map[string]any)
		if !ok {
			test.Fatal("key list item")
		}
		id, ok := row["id"].(string)
		if !ok {
			test.Fatal("key list identity")
		}
		values[id] = row
	}
	return values
}

func playgroundChatModels(row map[string]any) []string {
	values := []string{}
	items, _ := row["chat_models"].([]any)
	for _, entry := range items {
		value, ok := entry.(string)
		if !ok {
			continue
		}
		values = append(values, value)
	}
	return values
}

func manualGenerationWithHeader(t *testing.T, fixture *governedFixture, secret, model, consoleKeyID string) playgroundReceipt {
	t.Helper()
	body, _ := json.Marshal(joinPlayground(map[string]any{"model": model}))
	request := httptest.NewRequest(http.MethodPost, "http://"+fixture.server.Config.Authority+"/v1/chat/completions", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+secret)
	if consoleKeyID != "" {
		request.Header.Set("X-Console-Key-ID", consoleKeyID)
	}
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	response := writer.Result()
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	return playgroundReceipt{Status: response.StatusCode, ID: response.Header.Get("X-Request-ID"), Body: string(data)}
}
