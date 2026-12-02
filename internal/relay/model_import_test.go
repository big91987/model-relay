package relay

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// modelImportConsole starts a schema-4 console installation served in process
// (no listener) and returns its server, store and logged-in platform admin.
func modelImportConsole(t *testing.T) (*Server, *Store, *consoleClient) {
	t.Helper()
	store, password := consoleInstallation(t)
	server := New(store, Config{Authority: "127.0.0.1:5544"})
	admin := consoleClient{test: t, server: server}
	if status, _ := admin.call("POST", "login", map[string]string{"account": "admin", "password": password}, ""); status != 200 {
		t.Fatal("admin login", status)
	}
	return server, store, &admin
}

// modelImportConsoleAtSchema starts an explicit schema level. Schema 4 is the
// last level without models.kind; it proves the import kind gate rejects
// unsupported capabilities before any write and keeps the legacy INSERT for
// chat.
func modelImportConsoleAtSchema(t *testing.T, version int) (*Server, *Store, *consoleClient) {
	t.Helper()
	root := t.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		t.Fatal("schema fixture location", err)
	}
	password, err := initSchemaAt(location, version)
	if err != nil {
		t.Fatal("schema fixture init", err)
	}
	store, err := Open(directory, keyFile)
	if err != nil {
		t.Fatal("schema fixture open", err)
	}
	t.Cleanup(func() { store.Close() })
	server := New(store, Config{Authority: "127.0.0.1:5544"})
	admin := consoleClient{test: t, server: server}
	if status, _ := admin.call("POST", "login", map[string]string{"account": "admin", "password": password}, ""); status != 200 {
		t.Fatal("schema fixture login", status)
	}
	return server, store, &admin
}

func modelImportService(t *testing.T, admin *consoleClient, name string) int64 {
	t.Helper()
	status, created := admin.call("POST", "upstreams", map[string]any{"name": name, "url": "https://8.8.8.8/v1", "token": "controlled-import-credential", "enabled": true, "source_kind": "provider"}, "")
	if status != 201 {
		t.Fatal("create import service", status)
	}
	return int64(created["id"].(float64))
}

func modelListingResponse(body string) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

func configurationCounts(t *testing.T, store *Store) (checks, models, candidates, grants, keyGrants int) {
	t.Helper()
	counts := []*int{&checks, &models, &candidates, &grants, &keyGrants}
	queries := []string{
		"SELECT count(*) FROM upstream_checks",
		"SELECT count(*) FROM models",
		"SELECT count(*) FROM route_candidates",
		"SELECT count(*) FROM tenant_model_grants",
		"SELECT count(*) FROM key_model_grants",
	}
	for index, query := range queries {
		if err := store.DB.QueryRow(query).Scan(counts[index]); err != nil {
			t.Fatal("count query", query, err)
		}
	}
	return checks, models, candidates, grants, keyGrants
}

// configurationRevision reads the shared config counter that a successful
// write bumps; a rejected batch must leave it untouched.
func configurationRevision(t *testing.T, store *Store) int64 {
	t.Helper()
	var revision int64
	if err := store.DB.QueryRow("SELECT config_revision FROM meta").Scan(&revision); err != nil {
		t.Fatal("config revision", err)
	}
	return revision
}

func auditCount(t *testing.T, store *Store) int {
	t.Helper()
	var audits int
	if err := store.DB.QueryRow("SELECT count(*) FROM console_audit WHERE action='model.write'").Scan(&audits); err != nil {
		t.Fatal("audit count", err)
	}
	return audits
}

// grantRows returns every tenant and key model grant row so imports can be
// compared row by row, not just by count.
func grantRows(t *testing.T, store *Store) []string {
	t.Helper()
	rows := []string{}
	for _, query := range []string{
		"SELECT 'tenant',tenant_id,alias FROM tenant_model_grants ORDER BY tenant_id,alias",
		"SELECT 'key',key_id,alias FROM key_model_grants ORDER BY key_id,alias",
	} {
		result, err := store.DB.Query(query)
		if err != nil {
			t.Fatal("grant rows", err)
		}
		for result.Next() {
			var owner, id, alias string
			if result.Scan(&owner, &id, &alias) != nil {
				t.Fatal("grant scan")
			}
			rows = append(rows, owner+":"+id+":"+alias)
		}
		result.Close()
	}
	return rows
}

func marshalError(result map[string]any) string {
	data, _ := json.Marshal(result)
	return string(data)
}

// expectConsoleFailure asserts a management call lands on the expected status
// and error code (the read/import failure contract lives in the response body).
func expectConsoleFailure(t *testing.T, admin *consoleClient, method, path string, body any, status int, code string) {
	t.Helper()
	got, result := admin.call(method, path, body, "")
	if got != status {
		t.Fatalf("%s %s status %d wanted %d: %v", method, path, got, status, result)
	}
	var decoded struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal([]byte(marshalError(result)), &decoded) != nil || decoded.Error.Code != code {
		t.Fatalf("%s %s failure code %q wanted %q: %s", method, path, decoded.Error.Code, code, marshalError(result))
	}
}

func TestUpstreamModelsReadReturnsSortedListTransiently(t *testing.T) {
	t.Parallel()
	server, store, admin := modelImportConsole(t)
	id := modelImportService(t, admin, "import listing source")
	upstream, err := store.upstreamByID(id)
	if err != nil {
		t.Fatal(err)
	}
	entries, models, candidates, grants, keyGrants := configurationCounts(t, store)
	server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		if request.Method != "GET" || request.URL.Path != "/v1/models" || request.Header.Get("Authorization") != "Bearer controlled-import-credential" {
			t.Error("read probe generated or used another credential")
		}
		// Duplicated and unordered IDs on purpose: the read must sort and
		// deduplicate for stable display while preserving a verbatim padded ID.
		return modelListingResponse(`{"object":"list","data":[{"id":"beta"},{"id":"alpha"},{"id":"beta"},{"id":"padded "},{"id":"alpha"}]}`), nil
	})
	status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": upstream.ExecutionRevision}, "")
	if status != 200 {
		t.Fatal("model read", status, result)
	}
	body := marshalError(result)
	if strings.Contains(body, "controlled-import-credential") || strings.Contains(body, "token") {
		t.Fatal("read response leaked credential fields", body)
	}
	listing := result["data"].([]any)
	if len(listing) != 3 || listing[0] != "alpha" || listing[1] != "beta" || listing[2] != "padded " {
		t.Fatal("listing must be sorted, deduplicated and verbatim", listing)
	}
	if result["upstream_id"].(float64) != float64(id) || result["execution_revision"].(float64) != float64(upstream.ExecutionRevision) {
		t.Fatal("read scope mismatch", result)
	}
	if _, ok := result["fetched_at"].(string); !ok {
		t.Fatal("read response missing fetched_at", result)
	}
	afterChecks, afterModels, afterCandidates, afterGrants, afterKeyGrants := configurationCounts(t, store)
	if afterChecks != entries || afterModels != models || afterCandidates != candidates || afterGrants != grants || afterKeyGrants != keyGrants {
		t.Fatal("transient read wrote rows", entries, models, candidates, afterChecks, afterModels, afterCandidates)
	}
	// A wrong method on the new suffix stays 405 like the check endpoint.
	expectConsoleFailure(t, admin, "GET", "upstreams/"+fmt.Sprint(id)+"/models", nil, 405, "method_not_allowed")
}

func TestUpstreamModelsReadGuardsAndSuffixRouting(t *testing.T) {
	t.Parallel()
	server, store, admin := modelImportConsole(t)
	id := modelImportService(t, admin, "guarded source")
	upstream, err := store.upstreamByID(id)
	if err != nil {
		t.Fatal(err)
	}
	expectConsoleFailure(t, admin, "POST", "upstreams/9999/models", map[string]any{"expected_execution_revision": upstream.ExecutionRevision}, 404, "not_found")
	expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": upstream.ExecutionRevision + 1}, 409, "configuration_conflict")
	// Unknown suffixes never reach the numeric branch and stay 404.
	expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/unknown-action", map[string]any{}, 404, "not_found")
	expectConsoleFailure(t, admin, "POST", "upstreams/check", map[string]any{}, 404, "not_found")
	// A disabled service is unavailable before any outbound probe.
	if status, _ := admin.call("PATCH", "upstreams/"+fmt.Sprint(id), map[string]any{"expected_revision": upstream.Revision, "name": "guarded source", "url": upstream.URL, "enabled": false, "token": ""}, ""); status != 200 {
		t.Fatal("disable service", status)
	}
	visits := 0
	server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		visits++
		return modelListingResponse(`{"object":"list","data":[]}`), nil
	})
	expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": upstream.ExecutionRevision}, 400, "upstream_unavailable")
	if visits != 0 {
		t.Fatal("guarded reads dispatched", visits)
	}
	// Re-enabling keeps the execution revision (same URL, token kept), so the
	// subsequent reads stay scoped to the same revision.
	if status, _ := admin.call("PATCH", "upstreams/"+fmt.Sprint(id), map[string]any{"expected_revision": upstream.Revision + 1, "name": "guarded source", "url": upstream.URL, "enabled": true, "token": ""}, ""); status != 200 {
		t.Fatal("re-enable service", status)
	}
	release := make(chan struct{})
	entered := make(chan struct{})
	var once sync.Once
	server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		once.Do(func() { close(entered) })
		<-release
		return modelListingResponse(`{"object":"list","data":[{"id":"late"}]}`), nil
	})
	done := make(chan int, 1)
	go func() {
		status, _ := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": upstream.ExecutionRevision}, "")
		done <- status
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("read did not dispatch")
	}
	expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": upstream.ExecutionRevision}, 409, "check_in_progress")
	expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/check", map[string]any{"expected_execution_revision": upstream.ExecutionRevision}, 409, "check_in_progress")
	close(release)
	if status := <-done; status != 200 {
		t.Fatal("held read failed", status)
	}
	// The two new suffixes dispatch independently: an import body never
	// reaches the read handler and the other way around.
	expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{}, 400, "invalid_request")
	server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		return modelListingResponse(`{"object":"list","data":[{"id":"after-guard"}]}`), nil
	})
	if status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": upstream.ExecutionRevision}, ""); status != 200 || len(result["data"].([]any)) != 1 {
		t.Fatal("read after guard release", status, result)
	}
}

func TestUpstreamModelsReadFailureTaxonomyPreservesState(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		status int
		code   string
		probe  func(*http.Request) (*http.Response, error)
	}{
		{"connection", 502, "upstream_connection_failed", func(*http.Request) (*http.Response, error) { return nil, fmt.Errorf("controlled dial failure") }},
		{"rejected401", 502, "upstream_rejected", func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 401, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":"no"}`))}, nil
		}},
		{"rejected403", 502, "upstream_rejected", func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 403, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":"no"}`))}, nil
		}},
		{"http500", 502, "upstream_http_error", func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 500, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(`boom`))}, nil
		}},
		{"protocol-shape", 502, "upstream_protocol_error", func(*http.Request) (*http.Response, error) {
			return modelListingResponse(`{"object":"collection","data":[]}`), nil
		}},
		{"protocol-json", 502, "upstream_protocol_error", func(*http.Request) (*http.Response, error) { return modelListingResponse(`not-json`), nil }},
		{"protocol-type", 502, "upstream_protocol_error", func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/plain"}}, Body: io.NopCloser(strings.NewReader(`{"object":"list","data":[]}`))}, nil
		}},
		{"protocol-empty-id", 502, "upstream_protocol_error", func(*http.Request) (*http.Response, error) {
			return modelListingResponse(`{"object":"list","data":[{"id":"  "},{"id":"kept"}]}`), nil
		}},
		{"protocol-oversize", 502, "upstream_protocol_error", func(*http.Request) (*http.Response, error) {
			filler := strings.Repeat(`{"id":"`+strings.Repeat("x", 512)+`"}`, 2100)
			return modelListingResponse(`{"object":"list","data":[` + filler + `]}`), nil
		}},
	}
	for _, testCase := range cases {
		testCase := testCase
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			server, store, admin := modelImportConsole(t)
			id := modelImportService(t, admin, "failing source "+testCase.name)
			upstream, err := store.upstreamByID(id)
			if err != nil {
				t.Fatal(err)
			}
			entries, models, candidates, grants, keyGrants := configurationCounts(t, store)
			server.client.Transport = roundTrip(testCase.probe)
			expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": upstream.ExecutionRevision}, testCase.status, testCase.code)
			afterChecks, afterModels, afterCandidates, afterGrants, afterKeyGrants := configurationCounts(t, store)
			if afterChecks != entries || afterModels != models || afterCandidates != candidates || afterGrants != grants || afterKeyGrants != keyGrants {
				t.Fatal("failed read wrote rows", testCase.name)
			}
			current, err := store.upstreamByID(id)
			if err != nil || current.Revision != upstream.Revision || current.ExecutionRevision != upstream.ExecutionRevision || current.Check != nil {
				t.Fatal("failed read changed the service row", testCase.name, err)
			}
			// The read stays directly retryable: the next probe with a valid
			// listing succeeds with no repair step in between.
			server.client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
				return modelListingResponse(`{"object":"list","data":[{"id":"recovered"}]}`), nil
			})
			if status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": upstream.ExecutionRevision}, ""); status != 200 || len(result["data"].([]any)) != 1 {
				t.Fatal("retry after failure", testCase.name, status, result)
			}
		})
	}
	t.Run("timeout", func(t *testing.T) {
		t.Parallel()
		server, store, admin := modelImportConsole(t)
		id := modelImportService(t, admin, "slow source")
		upstream, err := store.upstreamByID(id)
		if err != nil {
			t.Fatal(err)
		}
		entries, models, candidates, _, _ := configurationCounts(t, store)
		server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
			<-request.Context().Done()
			return nil, request.Context().Err()
		})
		started := time.Now()
		expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": upstream.ExecutionRevision}, 504, "upstream_timeout")
		if elapsed := time.Since(started); elapsed < 9*time.Second || elapsed > 13*time.Second {
			t.Fatalf("read timeout budget elapsed=%s", elapsed)
		}
		afterChecks, afterModels, afterCandidates, _, _ := configurationCounts(t, store)
		if afterChecks != entries || afterModels != models || afterCandidates != candidates {
			t.Fatal("timed-out read wrote rows")
		}
	})
}

func TestUpstreamModelImportCreatesModelCandidatePolicyAudit(t *testing.T) {
	t.Parallel()
	_, store, admin := modelImportConsole(t)
	id := modelImportService(t, admin, "import writer")
	status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": []map[string]any{
		{"remote_model": "import-alpha", "alias": "import-alpha"},
		{"remote_model": "remote-aliased", "alias": "aliased-import"},
	}}, "")
	if status != 200 || result["imported"].(float64) != 2 || result["skipped"].(float64) != 0 || result["failed"].(float64) != 0 {
		t.Fatal("import batch", status, result)
	}
	for alias, expectedRemote := range map[string]string{"import-alpha": "import-alpha", "aliased-import": "remote-aliased"} {
		model, err := store.routeModel(alias)
		if err != nil {
			t.Fatal("imported model missing", alias, err)
		}
		if !model.Enabled || model.Revision != 1 || model.Strategy != "weighted" {
			t.Fatal("imported model defaults", alias, model)
		}
		if len(model.Candidates) != 1 {
			t.Fatal("import must create a single candidate", alias, model.Candidates)
		}
		candidate := model.Candidates[0]
		if candidate.UpstreamID != id || candidate.RemoteModel != expectedRemote || !candidate.Enabled || candidate.Priority != 0 || candidate.Weight != 1 || candidate.ExecutionRevision != 1 {
			t.Fatal("imported candidate defaults", alias, candidate)
		}
	}
	var audits int
	if err := store.DB.QueryRow("SELECT count(*) FROM console_audit WHERE action='model.write' AND object_id IN('import-alpha','aliased-import')").Scan(&audits); err != nil || audits != 2 {
		t.Fatal("model.write audit rows", audits, err)
	}
	// The service only needs to exist: a disabled service still accepts the
	// same import path the manual editor keeps for its candidates.
	upstream, err := store.upstreamByID(id)
	if err != nil {
		t.Fatal(err)
	}
	if status, _ := admin.call("PATCH", "upstreams/"+fmt.Sprint(id), map[string]any{"expected_revision": upstream.Revision, "name": "import writer", "url": upstream.URL, "enabled": false, "token": ""}, ""); status != 200 {
		t.Fatal("disable writer service", status)
	}
	if status, result = admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": []map[string]any{{"remote_model": "import-disabled", "alias": "import-disabled"}}}, ""); status != 200 || result["imported"].(float64) != 1 {
		t.Fatal("import into disabled service", status, result)
	}
}

func TestUpstreamModelImportDedupAliasConflictAndPartialFailure(t *testing.T) {
	t.Parallel()
	_, store, admin := modelImportConsole(t)
	id := modelImportService(t, admin, "dedup source")
	if status, _ := admin.call("POST", "models", map[string]any{"alias": "existing", "enabled": true, "candidates": []map[string]any{{"upstream_id": id, "remote_model": "remote-a", "enabled": true, "priority": 5, "weight": 9}}}, ""); status != 201 {
		t.Fatal("manual model", status)
	}
	beforeModel, err := store.routeModel("existing")
	if err != nil {
		t.Fatal(err)
	}
	_, _, _, grantsBefore, keyGrantsBefore := configurationCounts(t, store)
	status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": []map[string]any{
		{"remote_model": "remote-a", "alias": "anything"},     // existing candidate on this service → skipped with its alias
		{"remote_model": "brand-new", "alias": "existing"},    // alias conflict → failed, manual model untouched
		{"remote_model": "brand-new2", "alias": "bad alias!"}, // invalid alias → failed, zero write
		{"remote_model": "", "alias": "ok-alias"},             // invalid remote → failed, zero write
		{"remote_model": "fresh-one", "alias": "fresh-one"},   // imports
		{"remote_model": "fresh-two", "alias": "fresh-two"},   // imports
	}}, "")
	if status != 200 {
		t.Fatal("mixed batch", status, result)
	}
	results := result["results"].([]any)
	if len(results) != 6 || result["imported"].(float64) != 2 || result["skipped"].(float64) != 1 || result["failed"].(float64) != 3 {
		t.Fatal("mixed batch counts", result)
	}
	first := results[0].(map[string]any)
	if first["status"] != "skipped" || first["code"] != "already_imported" || first["existing_alias"] != "existing" {
		t.Fatal("dedup result", first)
	}
	second := results[1].(map[string]any)
	if second["status"] != "failed" || second["code"] != "alias_conflict" {
		t.Fatal("alias conflict result", second)
	}
	third := results[2].(map[string]any)
	if third["status"] != "failed" || third["code"] != "invalid_model" {
		t.Fatal("invalid alias result", third)
	}
	fourth := results[3].(map[string]any)
	if fourth["status"] != "failed" || fourth["code"] != "invalid_route_candidate" {
		t.Fatal("invalid remote result", fourth)
	}
	afterModel, err := store.routeModel("existing")
	if err != nil || afterModel.Revision != beforeModel.Revision || len(afterModel.Candidates) != 1 || afterModel.Candidates[0].Priority != 5 || afterModel.Candidates[0].Weight != 9 {
		t.Fatal("alias conflict mutated the manual model", afterModel, err)
	}
	_, _, _, grantsAfter, keyGrantsAfter := configurationCounts(t, store)
	if grantsAfter != grantsBefore || keyGrantsAfter != keyGrantsBefore {
		t.Fatal("import changed authorization rows", grantsBefore, keyGrantsBefore, grantsAfter, keyGrantsAfter)
	}
	// Batch-internal ordering: a later item colliding with an earlier alias
	// fails while an identical later remote becomes a skip.
	status, result = admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": []map[string]any{
		{"remote_model": "collide-a", "alias": "shared-alias"},
		{"remote_model": "collide-b", "alias": "shared-alias"},
		{"remote_model": "fresh-one", "alias": "irrelevant"},
	}}, "")
	if status != 200 || result["imported"].(float64) != 1 || result["failed"].(float64) != 1 || result["skipped"].(float64) != 1 {
		t.Fatal("batch internal collisions", status, result)
	}
	results = result["results"].([]any)
	if results[1].(map[string]any)["code"] != "alias_conflict" || results[2].(map[string]any)["existing_alias"] != "fresh-one" {
		t.Fatal("batch internal result details", results)
	}
}

func TestUpstreamModelImportBatchLimitIdempotentReplayAndGrants(t *testing.T) {
	t.Parallel()
	server, store, admin := modelImportConsole(t)
	id := modelImportService(t, admin, "batch source")
	expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": []map[string]any{}}, 400, "invalid_request")
	expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{}, 400, "invalid_request")
	oversize := []map[string]any{}
	for index := 0; index < 101; index++ {
		oversize = append(oversize, map[string]any{"remote_model": fmt.Sprintf("over-%03d", index), "alias": fmt.Sprintf("over-%03d", index)})
	}
	expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": oversize}, 400, "invalid_request")
	batch := []map[string]any{}
	for index := 0; index < 100; index++ {
		batch = append(batch, map[string]any{"remote_model": fmt.Sprintf("bulk-%03d", index), "alias": fmt.Sprintf("bulk-%03d", index)})
	}
	_, modelsBefore, candidatesBefore, grantsBefore, keyGrantsBefore := configurationCounts(t, store)
	started := time.Now()
	if status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": batch}, ""); status != 200 || result["imported"].(float64) != 100 {
		t.Fatal("hundred item batch", status, result)
	}
	if elapsed := time.Since(started); elapsed > 30*time.Second {
		t.Fatal("hundred item batch exceeded its budget", elapsed)
	}
	_, modelsAfter, candidatesAfter, _, _ := configurationCounts(t, store)
	if modelsAfter-modelsBefore != 100 || candidatesAfter-candidatesBefore != 100 {
		t.Fatal("batch rows", modelsBefore, candidatesBefore, modelsAfter, candidatesAfter)
	}
	// An identical replay converges to skips: no duplicate models or routes.
	if status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": batch}, ""); status != 200 || result["skipped"].(float64) != 100 || result["imported"].(float64) != 0 || result["failed"].(float64) != 0 {
		t.Fatal("replayed batch", status, result)
	}
	_, modelsReplay, candidatesReplay, grantsReplay, keyGrantsReplay := configurationCounts(t, store)
	if modelsReplay != modelsAfter || candidatesReplay != candidatesAfter || grantsReplay != grantsBefore || keyGrantsReplay != keyGrantsBefore {
		t.Fatal("replay changed rows", modelsAfter, candidatesAfter, modelsReplay, candidatesReplay)
	}
	// AC-6: imported models stay outside the tenant catalog and the proxy
	// model list until explicitly granted through the existing entries.
	status, tenant := admin.call("POST", "tenants", map[string]string{"name": "Import tenant"}, "")
	if status != 201 {
		t.Fatal("create tenant", status)
	}
	tenantID := tenant["id"].(string)
	status, catalog := admin.call("GET", "catalog?tenant="+tenantID, nil, "")
	if status != 200 {
		t.Fatal("tenant catalog", status)
	}
	if values, _ := catalog["data"].([]any); len(values) != 0 {
		t.Fatal("imported models leaked into the tenant catalog", values)
	}
	status, issued := admin.call("POST", "tenants/"+tenantID+"/keys", map[string]any{"name": "Import key", "application": "controlled", "models": []string{}, "diagnostic_members": []string{}, "expires_at": nil, "enabled": true, "expected_revision": 0}, "controlled-import-key")
	if status != 201 {
		t.Fatal("tenant key", status, issued)
	}
	key := issued["key"].(string)
	proxyList := func() []map[string]any {
		request := httptest.NewRequest("GET", "http://127.0.0.1:5544/v1/models", nil)
		request.Header.Set("Authorization", "Bearer "+key)
		writer := httptest.NewRecorder()
		server.ServeHTTP(writer, request)
		if writer.Code != 200 {
			t.Fatal("proxy model list", writer.Code, writer.Body.String())
		}
		var decoded struct {
			Data []map[string]any `json:"data"`
		}
		if json.Unmarshal(writer.Body.Bytes(), &decoded) != nil {
			t.Fatal("proxy model list body", writer.Body.String())
		}
		return decoded.Data
	}
	if models := proxyList(); len(models) != 0 {
		t.Fatal("imported models leaked into /v1/models", models)
	}
	if status, _ = admin.call("PUT", "models/bulk-000/tenant-grants", map[string]any{"tenants": []string{tenantID}}, ""); status != 200 {
		t.Fatal("explicit grant", status)
	}
	// Tenant authorization alone is not enough: the app key also needs the
	// existing explicit model grant, exactly like any manually created model.
	keyID := issued["id"].(string)
	status, keyFacts := admin.call("GET", "tenants/"+tenantID+"/keys/"+keyID, nil, "")
	if status != 200 {
		t.Fatal("key facts", status)
	}
	if status, _ = admin.call("PATCH", "tenants/"+tenantID+"/keys/"+keyID, map[string]any{"name": "Import key", "application": "controlled", "models": []string{"bulk-000"}, "diagnostic_members": []string{}, "expires_at": nil, "enabled": true, "expected_revision": keyFacts["revision"]}, "controlled-import-key-grant"); status != 200 {
		t.Fatal("explicit key grant", status)
	}
	if models := proxyList(); len(models) != 1 || models[0]["id"] != "bulk-000" {
		t.Fatal("explicit grant did not take effect", models)
	}
}

func TestUpstreamModelImportRequiresPlatformSession(t *testing.T) {
	t.Parallel()
	_, _, admin := modelImportConsole(t)
	id := modelImportService(t, admin, "permission source")
	server := admin.server
	// Missing session.
	anonymous := &consoleClient{test: t, server: server}
	expectConsoleFailure(t, anonymous, "POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": 1}, 401, "unauthorized")
	expectConsoleFailure(t, anonymous, "POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": []map[string]any{{"remote_model": "x", "alias": "x"}}}, 401, "unauthorized")
	// Bad CSRF on a write.
	badCSRF := &consoleClient{test: t, server: server, cookie: admin.cookie, csrf: "wrong-token"}
	expectConsoleFailure(t, badCSRF, "POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": 1}, 403, "invalid_csrf")
	expectConsoleFailure(t, badCSRF, "POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": []map[string]any{{"remote_model": "x", "alias": "x"}}}, 403, "invalid_csrf")
	// A tenant member is never a platform administrator.
	if status, tenant := admin.call("POST", "tenants", map[string]string{"name": "Member tenant"}, ""); status != 201 {
		t.Fatal("create member tenant", status)
	} else {
		tenantID := tenant["id"].(string)
		status, invitation := admin.call("POST", "tenants/"+tenantID+"/invitations", map[string]any{"account": "member@controlled.example", "role": "developer"}, "")
		if status != 201 {
			t.Fatal("invite member", status)
		}
		member := &consoleClient{test: t, server: server}
		if status, _ := member.call("POST", "invitations/accept", map[string]any{"token": invitation["acceptance_token"], "password": "controlled-password-long"}, ""); status != 200 {
			t.Fatal("accept member", status)
		}
		if status, _ := member.call("POST", "login", map[string]any{"account": "member@controlled.example", "password": "controlled-password-long"}, ""); status != 200 {
			t.Fatal("member login", status)
		}
		expectConsoleFailure(t, member, "POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": 1}, 403, "forbidden")
		expectConsoleFailure(t, member, "POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": []map[string]any{{"remote_model": "x", "alias": "x"}}}, 403, "forbidden")
	}
}

func TestUpstreamModelImportUnknownServiceAndJSONShape(t *testing.T) {
	t.Parallel()
	_, _, admin := modelImportConsole(t)
	expectConsoleFailure(t, admin, "POST", "upstreams/4242/import-models", map[string]any{"items": []map[string]any{{"remote_model": "x", "alias": "x"}}}, 404, "not_found")
	id := modelImportService(t, admin, "shape source")
	expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": []map[string]any{{"remote_model": "x", "alias": "x", "extra": true}}}, 400, "invalid_request")
	expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"batches": []map[string]any{}}, 400, "invalid_request")
}

func TestUpstreamModelImportWritesSelectedKind(t *testing.T) {
	t.Parallel()
	_, store, admin := modelImportConsole(t)
	id := modelImportService(t, admin, "kind source")
	cases := []struct {
		request any
		kind    string
		remote  string
		alias   string
	}{
		{map[string]any{"items": []map[string]any{{"remote_model": "default-kind", "alias": "default-kind"}}}, "chat", "default-kind", "default-kind"},
		{map[string]any{"kind": "embeddings", "items": []map[string]any{{"remote_model": "embed-one", "alias": "embed-one"}, {"remote_model": "embed-two", "alias": "renamed-embed"}}}, "embeddings", "embed-one", "embed-one"},
		{map[string]any{"kind": "video", "items": []map[string]any{{"remote_model": "video-one", "alias": "video-one"}}}, "video", "video-one", "video-one"},
	}
	for _, testCase := range cases {
		status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", testCase.request, "")
		if status != 200 || result["kind"] != testCase.kind || result["imported"].(float64) < 1 {
			t.Fatalf("import kind %q: %d %v", testCase.kind, status, result)
		}
		for _, raw := range result["results"].([]any) {
			entry := raw.(map[string]any)
			if entry["kind"] != testCase.kind {
				t.Fatalf("per-item kind %q: %v", testCase.kind, entry)
			}
		}
		model, err := store.routeModel(testCase.alias)
		if err != nil || model.Kind != testCase.kind {
			t.Fatalf("stored kind %q: %v %v", testCase.kind, model, err)
		}
		var stored string
		if err := store.DB.QueryRow("SELECT kind FROM models WHERE alias=?", testCase.alias).Scan(&stored); err != nil || stored != testCase.kind {
			t.Fatalf("models.kind %q: %q %v", testCase.kind, stored, err)
		}
		// The public model API exposes the imported capability and the manual
		// editor can adjust it afterwards through the existing PATCH path.
		status, fetched := admin.call("GET", "models/"+testCase.alias, nil, "")
		if status != 200 || fetched["kind"] != testCase.kind {
			t.Fatalf("model API kind %q: %v", testCase.kind, fetched)
		}
	}
	// A replayed remote stays skipped and keeps the original model's kind: the
	// requested kind is echoed only as context, never as a silent re-typing.
	status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"kind": "embeddings", "items": []map[string]any{{"remote_model": "default-kind", "alias": "retry-alias"}}}, "")
	if status != 200 || result["skipped"].(float64) != 1 || result["kind"] != "embeddings" {
		t.Fatal("kind replay", status, result)
	}
	entry := result["results"].([]any)[0].(map[string]any)
	if entry["code"] != "already_imported" || entry["existing_alias"] != "default-kind" || entry["kind"] != "embeddings" {
		t.Fatal("kind replay entry", entry)
	}
	original, err := store.routeModel("default-kind")
	if err != nil || original.Kind != "chat" {
		t.Fatal("skipped replay must not retype the existing model", original, err)
	}
}

func TestUpstreamModelImportRejectsUnsupportedKindWithoutWrites(t *testing.T) {
	t.Parallel()
	t.Run("invalid-and-unsupported-values", func(t *testing.T) {
		t.Parallel()
		_, store, admin := modelImportConsole(t)
		id := modelImportService(t, admin, "kind gate source")
		revision := configurationRevision(t, store)
		audits := auditCount(t, store)
		_, models, candidates, _, _ := configurationCounts(t, store)
		items := []map[string]any{{"remote_model": "gated", "alias": "gated"}}
		for _, kind := range []any{"audio", "", nil} {
			body := map[string]any{"items": items}
			if kind != nil {
				body["kind"] = kind
			} else {
				// Explicit null is decoded as an absent pointer, i.e. the chat
				// default; it must not be treated as an invalid capability.
				body["kind"] = nil
			}
			status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", body, "")
			if kind == nil {
				if status != 200 || result["kind"] != "chat" || result["imported"].(float64) != 1 {
					t.Fatalf("null kind must default to chat: %d %v", status, result)
				}
				continue
			}
			if status != 400 || result["error"].(map[string]any)["code"] != "invalid_model_kind" {
				t.Fatalf("kind %v accepted: %d %v", kind, status, result)
			}
		}
		_, afterModels, afterCandidates, _, _ := configurationCounts(t, store)
		if afterModels-models != 1 || afterCandidates-candidates != 1 || auditCount(t, store)-audits != 1 || configurationRevision(t, store) <= revision {
			t.Fatal("chat-default write accounting", models, afterModels, candidates, afterCandidates)
		}
	})
	t.Run("schema-without-kind-column", func(t *testing.T) {
		t.Parallel()
		_, store, admin := modelImportConsoleAtSchema(t, 4)
		if store.Schema != 4 {
			t.Fatal("schema fixture", store.Schema)
		}
		id := modelImportService(t, admin, "legacy kind source")
		revision := configurationRevision(t, store)
		audits := auditCount(t, store)
		_, models, candidates, _, _ := configurationCounts(t, store)
		grants := grantRows(t, store)
		items := []map[string]any{{"remote_model": "legacy-kind", "alias": "legacy-kind"}}
		for _, kind := range []string{"embeddings", "video"} {
			expectConsoleFailure(t, admin, "POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"kind": kind, "items": items}, 400, "invalid_model_kind")
		}
		_, afterModels, afterCandidates, _, _ := configurationCounts(t, store)
		if afterModels != models || afterCandidates != candidates || auditCount(t, store) != audits || configurationRevision(t, store) != revision {
			t.Fatal("unsupported kind wrote rows on a legacy schema")
		}
		if next := grantRows(t, store); fmt.Sprint(next) != fmt.Sprint(grants) {
			t.Fatal("unsupported kind changed grant rows", grants, next)
		}
		// chat still uses the legacy INSERT and reads back as the chat default.
		status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"kind": "chat", "items": items}, "")
		if status != 200 || result["kind"] != "chat" || result["imported"].(float64) != 1 {
			t.Fatal("legacy chat import", status, result)
		}
		model, err := store.routeModel("legacy-kind")
		if err != nil || model.Kind != "chat" {
			t.Fatal("legacy chat model", model, err)
		}
		var columns int
		if err := store.DB.QueryRow("SELECT count(*) FROM pragma_table_info('models') WHERE name='kind'").Scan(&columns); err != nil || columns != 0 {
			t.Fatal("schema 4 unexpectedly gained a kind column", columns, err)
		}
	})
}

func TestUpstreamModelImportLeavesGrantRowsUntouched(t *testing.T) {
	t.Parallel()
	_, store, admin := modelImportConsole(t)
	id := modelImportService(t, admin, "grant source")
	if status, _ := admin.call("POST", "models", map[string]any{"alias": "kept-granted", "enabled": true, "candidates": []map[string]any{{"upstream_id": id, "remote_model": "kept-remote", "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 201 {
		t.Fatal("grant fixture model", status)
	}
	status, tenant := admin.call("POST", "tenants", map[string]string{"name": "Grant tenant"}, "")
	if status != 201 {
		t.Fatal("grant fixture tenant", status)
	}
	tenantID := tenant["id"].(string)
	if status, _ := admin.call("PUT", "models/kept-granted/tenant-grants", map[string]any{"tenants": []string{tenantID}}, ""); status != 200 {
		t.Fatal("grant fixture grant", status)
	}
	status, issued := admin.call("POST", "tenants/"+tenantID+"/keys", map[string]any{"name": "Grant key", "application": "controlled", "models": []string{"kept-granted"}, "diagnostic_members": []string{}, "expires_at": nil, "enabled": true, "expected_revision": 0}, "controlled-grant-key")
	if status != 201 {
		t.Fatal("grant fixture key", status, issued)
	}
	before := grantRows(t, store)
	if status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"kind": "embeddings", "items": []map[string]any{{"remote_model": "new-embedding", "alias": "new-embedding"}, {"remote_model": "kept-remote", "alias": "other-alias"}}}, ""); status != 200 || result["imported"].(float64) != 1 || result["skipped"].(float64) != 1 {
		t.Fatal("grant import", status, result)
	}
	after := grantRows(t, store)
	if fmt.Sprint(after) != fmt.Sprint(before) || len(after) != 2 {
		t.Fatal("import must not add or change grant rows", before, after)
	}
}

func TestUpstreamModelImportRunsWhileReadHoldsReentryGuard(t *testing.T) {
	t.Parallel()
	server, store, admin := modelImportConsole(t)
	id := modelImportService(t, admin, "concurrent source")
	upstream, err := store.upstreamByID(id)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	entered := make(chan struct{})
	var once sync.Once
	server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		once.Do(func() { close(entered) })
		<-release
		return modelListingResponse(`{"object":"list","data":[{"id":"concurrent"}]}`), nil
	})
	reading := make(chan int, 1)
	go func() {
		status, _ := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/models", map[string]any{"expected_execution_revision": upstream.ExecutionRevision}, "")
		reading <- status
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("read did not dispatch")
	}
	// The import path has no reentry coupling: while a read holds checking[id]
	// for this service, an import on the same service still commits, and the
	// import of the same remote later converges to a skip instead of a
	// storage failure once the read lands the identical route.
	if status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": []map[string]any{{"remote_model": "concurrent", "alias": "concurrent"}}}, ""); status != 200 || result["imported"].(float64) != 1 {
		t.Fatal("import while reading", status, result)
	}
	close(release)
	if status := <-reading; status != 200 {
		t.Fatal("concurrent read failed", status)
	}
	if status, result := admin.call("POST", "upstreams/"+fmt.Sprint(id)+"/import-models", map[string]any{"items": []map[string]any{{"remote_model": "concurrent", "alias": "concurrent"}}}, ""); status != 200 || result["skipped"].(float64) != 1 || result["failed"].(float64) != 0 {
		t.Fatal("read route must converge to a skip", status, result)
	}
	var duplicates int
	if err := store.DB.QueryRow("SELECT count(*) FROM route_candidates WHERE upstream_id=? AND remote_model='concurrent'", id).Scan(&duplicates); err != nil || duplicates != 1 {
		t.Fatal("duplicate route after concurrent import", duplicates, err)
	}
}
