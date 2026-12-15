package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"model-relay/internal/relay"
)

// consoleHTTPSession drives the production handler without a listener, so the
// harness contract stays checkable where local binding is unavailable.
type consoleHTTPSession struct {
	test      *testing.T
	handler   http.Handler
	authority string
	cookie    *http.Cookie
	csrf      string
}

func (session *consoleHTTPSession) call(method, path string, body any, want int) map[string]any {
	session.test.Helper()
	var reader io.Reader
	if body != nil {
		encoded, _ := json.Marshal(body)
		reader = bytes.NewReader(encoded)
	}
	request := httptest.NewRequest(method, "http://"+session.authority+path, reader)
	request.Host = session.authority
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Origin", "http://"+session.authority)
	if session.csrf != "" {
		request.Header.Set("X-CSRF-Token", session.csrf)
	}
	if session.cookie != nil {
		request.AddCookie(session.cookie)
	}
	writer := httptest.NewRecorder()
	session.handler.ServeHTTP(writer, request)
	if writer.Code != want {
		session.test.Fatalf("%s %s status %d want %d: %s", method, path, writer.Code, want, writer.Body.String())
	}
	for _, issued := range writer.Result().Cookies() {
		if issued.Name == "mr_session" {
			session.cookie = issued
		}
	}
	value := map[string]any{}
	json.Unmarshal(writer.Body.Bytes(), &value)
	return value
}

func (session *consoleHTTPSession) login(password string) {
	session.test.Helper()
	response := session.call("POST", "/admin/api/login", map[string]any{"account": "admin", "password": password}, 200)
	session.csrf, _ = response["csrf"].(string)
	if session.csrf == "" {
		session.test.Fatal("login did not issue CSRF")
	}
}

func (session *consoleHTTPSession) createUpstream(address string, want int) map[string]any {
	session.test.Helper()
	return session.call("POST", "/admin/api/upstreams", map[string]any{
		"name":        "Controlled harness",
		"source_kind": "self_hosted",
		"url":         "http://" + address + "/v1",
		"token":       "controlled-harness-token",
		"enabled":     true,
	}, want)
}

// TestConsoleUIAdmitsControlledLoopbackUpstream pins the harness contract that
// regressed the host `make browser` console stage: the shipped binary's default
// policy rejects loopback upstreams, so the UI must be served by the production
// handler with TestAuthority while the database still comes from SQLITE_PATH.
// The negative half proves the check is not vacuous: the same destination is
// refused when the handler runs with operator defaults, which is exactly what
// `serve` does.
func TestConsoleUIAdmitsControlledLoopbackUpstream(test *testing.T) {
	root := test.TempDir()
	database := filepath.Join(root, "relay.db")
	keyFile := filepath.Join(root, "relay.key")
	location, err := relay.ResolveLocation("data", keyFile, database, false)
	if err != nil {
		test.Fatal(err)
	}
	password, err := relay.InitConsoleAt(location)
	if err != nil {
		test.Fatal(err)
	}

	const authority = "127.0.0.1:5544"
	const upstreamAddress = "127.0.0.1:5545"
	handler, closeStore, err := openConsoleHandler(location, authority, upstreamAddress)
	if err != nil {
		test.Fatal(err)
	}
	session := &consoleHTTPSession{test: test, handler: handler, authority: authority}
	session.login(password)
	created := session.createUpstream(upstreamAddress, 201)
	if id, _ := created["id"].(float64); id < 1 {
		test.Fatal("controlled upstream was not created")
	}
	if source, _ := created["source_kind"].(string); source != "self_hosted" {
		test.Fatalf("source kind %q not persisted", source)
	}
	if err := closeStore(); err != nil {
		test.Fatal(err)
	}

	// Operator defaults (as used by `serve`) must still refuse the loopback
	// destination, so the test above cannot pass by accident.
	defaultHandler, closeDefault, err := openConsoleHandler(location, authority, "")
	if err != nil {
		test.Fatalf("installation not reopenable after UI stop: %v", err)
	}
	defaultSession := &consoleHTTPSession{test: test, handler: defaultHandler, authority: authority}
	defaultSession.login(password)
	defaultSession.createUpstream(upstreamAddress, 400)
	if err := closeDefault(); err != nil {
		test.Fatal(err)
	}

	// The in-process handler must release the SQLite lock so the shipped
	// `serve` subcommand can reopen the same SQLITE_PATH installation.
	reopened, err := relay.OpenAt(location)
	if err != nil {
		test.Fatalf("installation not reopenable after UI stop: %v", err)
	}
	if reopened.Schema != relay.CurrentSchema {
		reopened.Close()
		test.Fatalf("schema %d after reopen", reopened.Schema)
	}
	if err := reopened.Close(); err != nil {
		test.Fatal(err)
	}
}

// TestConsoleUsageSeededFixture pins the harness-only usage fixture writer: it
// must be unreachable without the per-run capability, write only to the
// isolated installation, and produce the exact scope totals the browser
// journey asserts.
func TestConsoleUsageSeededFixture(test *testing.T) {
	root := test.TempDir()
	database := filepath.Join(root, "relay.db")
	keyFile := filepath.Join(root, "relay.key")
	location, err := relay.ResolveLocation("data", keyFile, database, false)
	if err != nil {
		test.Fatal(err)
	}
	password, err := relay.InitConsoleAt(location)
	if err != nil {
		test.Fatal(err)
	}
	const authority = "127.0.0.1:5544"
	const seedToken = "controlled-seed-capability"
	handler, closeStore, err := openConsoleHandlerWithSeed(location, authority, "", seedToken)
	if err != nil {
		test.Fatal(err)
	}
	defer closeStore()

	seed := func(token string) (int, map[string]any) {
		request := httptest.NewRequest("POST", "http://"+authority+"/test/seed-usage", nil)
		request.Header.Set("X-Test-Seed-Token", token)
		writer := httptest.NewRecorder()
		handler.ServeHTTP(writer, request)
		value := map[string]any{}
		_ = json.Unmarshal(writer.Body.Bytes(), &value)
		return writer.Code, value
	}
	if status, _ := seed("wrong-capability"); status != 404 {
		test.Fatalf("usage seed must require the capability, status %d", status)
	}
	status, seeded := seed(seedToken)
	if status != 200 {
		test.Fatalf("usage seed status %d", status)
	}
	tenant, _ := seeded["tenant"].(string)
	if tenant == "" {
		test.Fatal("usage seed did not return its tenant")
	}

	session := &consoleHTTPSession{test: test, handler: handler, authority: authority}
	session.login(password)
	usage := session.call("GET", "/admin/api/usage?tenant="+tenant, nil, 200)
	totals, _ := usage["totals"].(map[string]any)
	want := map[string]any{
		"requests":             float64(27),
		"fee_micro_usd":        "9007199254762203",
		"cost_micro_usd":       "2311",
		"reserved_micro_usd":   "777",
		"pending":              float64(1),
		"confirmed_requests":   float64(24),
		"pending_requests":     float64(1),
		"not_charged_requests": float64(2),
		"zero_fee_requests":    float64(4),
	}
	for name, value := range want {
		if totals[name] != value {
			test.Fatalf("seeded totals %s: got %#v want %#v (%v)", name, totals[name], value, totals)
		}
	}
	items, _ := usage["items"].([]any)
	if len(items) != 26 {
		test.Fatalf("seeded stable identity groups: got %d", len(items))
	}
	unknown, _ := usage["unknown_identity"].(map[string]any)
	if unknown["requests"] != float64(1) || unknown["not_charged_requests"] != float64(1) || unknown["fee_micro_usd"] != "0" {
		test.Fatalf("seeded unknown identity summary: %v", unknown)
	}
	window := session.call("GET", "/admin/api/usage?tenant="+tenant+"&from=2026-09-01T00%3A00%3A00Z&to=2026-09-01T23%3A59%3A59Z", nil, 200)
	windowTotals, _ := window["totals"].(map[string]any)
	if windowTotals["requests"] != float64(26) || windowTotals["fee_micro_usd"] != "21210" || windowTotals["confirmed_requests"] != float64(23) {
		test.Fatalf("seeded inclusive window totals: %v", windowTotals)
	}
	applied, _ := window["applied_time"].(map[string]any)
	if applied["from"] != "2026-09-01T00:00:00Z" || applied["to"] != "2026-09-01T23:59:59Z" {
		test.Fatalf("seeded window echo: %v", applied)
	}
	// A second seed into the same installation must stay an isolated tenant:
	// aliases and identities cannot collide, and neither scope changes.
	status, second := seed(seedToken)
	if status != 200 {
		test.Fatalf("second usage seed status %d", status)
	}
	secondTenant, _ := second["tenant"].(string)
	if secondTenant == "" || secondTenant == tenant {
		test.Fatalf("second usage seed tenant: %q", secondTenant)
	}
	secondUsage := session.call("GET", "/admin/api/usage?tenant="+secondTenant, nil, 200)
	secondTotals, _ := secondUsage["totals"].(map[string]any)
	if secondTotals["requests"] != float64(27) || secondTotals["fee_micro_usd"] != "9007199254762203" {
		test.Fatalf("second seeded totals: %v", secondTotals)
	}
	secondItems, _ := secondUsage["items"].([]any)
	if len(secondItems) != 26 {
		test.Fatalf("second seeded stable identity groups: got %d", len(secondItems))
	}
	firstAgain := session.call("GET", "/admin/api/usage?tenant="+tenant, nil, 200)
	firstTotals, _ := firstAgain["totals"].(map[string]any)
	if firstTotals["requests"] != float64(27) || firstTotals["fee_micro_usd"] != "9007199254762203" {
		test.Fatalf("first seeded totals after second seed: %v", firstTotals)
	}
}

// TestConsoleUsageKeysSeededFixture pins the harness-only multi-Key fixture:
// capability protected, writes one isolated tenant with more than one table
// page of Key rows, and publishes totals that match the real usage report.
func TestConsoleUsageKeysSeededFixture(test *testing.T) {
	root := test.TempDir()
	database := filepath.Join(root, "relay.db")
	keyFile := filepath.Join(root, "relay.key")
	location, err := relay.ResolveLocation("data", keyFile, database, false)
	if err != nil {
		test.Fatal(err)
	}
	password, err := relay.InitConsoleAt(location)
	if err != nil {
		test.Fatal(err)
	}
	const authority = "127.0.0.1:5544"
	const seedToken = "controlled-keys-seed-capability"
	handler, closeStore, err := openConsoleHandlerWithSeed(location, authority, "", seedToken)
	if err != nil {
		test.Fatal(err)
	}
	defer closeStore()
	seed := func(path, token string) (int, map[string]any) {
		request := httptest.NewRequest("POST", "http://"+authority+path, nil)
		request.Header.Set("X-Test-Seed-Token", token)
		writer := httptest.NewRecorder()
		handler.ServeHTTP(writer, request)
		value := map[string]any{}
		_ = json.Unmarshal(writer.Body.Bytes(), &value)
		return writer.Code, value
	}
	if status, _ := seed("/test/seed-usage-keys", "wrong-capability"); status != 404 {
		test.Fatalf("key usage seed must require the capability, status %d", status)
	}
	status, seeded := seed("/test/seed-usage-keys", seedToken)
	if status != 200 {
		test.Fatalf("key usage seed status %d", status)
	}
	tenant, _ := seeded["tenant"].(string)
	if tenant == "" {
		test.Fatal("key usage seed did not return its tenant")
	}
	rows, _ := seeded["rows"].([]any)
	if len(rows) != 33 {
		test.Fatalf("key usage seed rows = %d, want 33", len(rows))
	}
	session := &consoleHTTPSession{test: test, handler: handler, authority: authority}
	session.login(password)
	usage := session.call("GET", "/admin/api/usage?tenant="+tenant+"&group_by=key", nil, 200)
	items, _ := usage["items"].([]any)
	if len(items) != 33 {
		test.Fatalf("seeded key usage items = %d, want 33", len(items))
	}
	totals, _ := usage["totals"].(map[string]any)
	expected, _ := seeded["totals"].(map[string]any)
	for _, key := range []string{"requests", "fee_micro_usd", "cost_micro_usd", "reserved_micro_usd", "pending", "confirmed_requests", "pending_requests", "not_charged_requests", "zero_fee_requests"} {
		if totals[key] != expected[key] {
			test.Fatalf("seeded key totals %s: got %#v want %#v", key, totals[key], expected[key])
		}
	}
	if totals["fee_micro_usd"] != "9007199254766486" || totalsNumberForBrowserTest(totals["requests"]) != 35 {
		test.Fatalf("seeded key totals contract changed: %v", totals)
	}
}

func totalsNumberForBrowserTest(value any) int64 {
	switch item := value.(type) {
	case float64:
		return int64(item)
	case int64:
		return item
	}
	return 0
}
