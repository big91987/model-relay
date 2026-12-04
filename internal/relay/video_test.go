package relay

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Controlled MiniMax v2 protocol fixtures (R10): the fixture is an isolated
// roundTrip transport, never a product default, and never substitutes for a
// real provider run (tests/realprovider reports that separately).

const (
	videoFixtureToken   = "Bearer controlled-video-upstream"
	videoArtifactBody   = "controlled-video-artifact-bytes-0123456789abcdef"
	videoArtifactPrompt = "controlled video prompt"
)

type videoFixture struct {
	creates  int
	queries  int
	lastBody map[string]any
	// stateByTask drives the deterministic query progression: each entry is
	// the ordered list of query answers for that provider task.
	stateByTask map[string][]videoQueryResult
	// createFailure, when set, is returned as an HTTP error shell.
	createFailure *videoShellResponse
	// queryFailure, when set, replaces every query response.
	queryFailure *videoShellResponse
	// queryUnqueryable marks task ids that answer with the out-of-window shell.
	queryUnqueryable map[string]bool
	// finished keeps the last (terminal) answer for tasks whose progression is
	// exhausted, mirroring a provider that keeps reporting the same outcome.
	finished map[string]string
	// downloadBroken makes the artifact URL answer 500.
	downloadBroken bool
}

type videoShellResponse struct {
	status  int
	payload string
}

func newVideoFixture() *videoFixture {
	return &videoFixture{stateByTask: map[string][]videoQueryResult{}, queryUnqueryable: map[string]bool{}, finished: map[string]string{}}
}

func videoShell(response *videoShellResponse) *http.Response {
	return &http.Response{StatusCode: response.status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(response.payload))}
}

func videoQueryPayloadJSON(answer videoQueryResult) string {
	payload := map[string]any{"status": answer.State}
	if answer.URL != "" {
		payload["content"] = map[string]any{"url": answer.URL}
	}
	if answer.UsageSeconds != nil {
		payload["usage"] = map[string]any{"total_seconds": *answer.UsageSeconds}
	}
	if answer.ProviderCode != "" {
		payload["error"] = map[string]any{"code": answer.ProviderCode, "message": answer.ProviderMessage}
	}
	encoded, _ := json.Marshal(payload)
	return string(encoded)
}

// install answers the v2 create/query/download contract with fixed facts.
func (fixture *videoFixture) install(test *testing.T, server *Server) {
	test.Helper()
	server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		// The content.url artifact link is a pre-signed, time-limited URL: it
		// carries no Authorization header (official v2 query contract), so the
		// credential check below applies only to the API routes.
		if !strings.Contains(request.URL.Path, "/artifact/") && request.Header.Get("Authorization") != videoFixtureToken {
			return videoShell(&videoShellResponse{status: 401, payload: `{"type":"error","error":{"type":"authorized_error","message":"missing key (1004)","http_code":"401"}}`}), nil
		}
		switch {
		case request.Method == "POST" && strings.HasSuffix(request.URL.Path, "/video_generation"):
			fixture.creates++
			var body map[string]any
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				return videoShell(&videoShellResponse{status: 400, payload: `{"error":{"type":"bad_request_error","message":"bad body (2013)"}}`}), nil
			}
			fixture.lastBody = body
			if fixture.createFailure != nil {
				return videoShell(fixture.createFailure), nil
			}
			providerID := fmt.Sprintf("provider-task-%d", fixture.creates)
			if _, ok := fixture.stateByTask[providerID]; !ok {
				fixture.stateByTask[providerID] = []videoQueryResult{
					{State: "queued"},
					{State: "running"},
					{State: "succeeded", URL: "https://8.8.8.8/v1/artifact/" + providerID, UsageSeconds: int64Ptr(6)},
				}
			}
			if content, ok := body["content"].([]any); ok && len(content) > 0 {
				if first, _ := content[0].(map[string]any); first != nil {
					if label, _ := first["text"].(string); strings.HasPrefix(label, "query-window:") {
						fixture.queryUnqueryable[providerID] = true
					}
				}
			}
			return videoShell(&videoShellResponse{status: 200, payload: `{"task_id":"` + providerID + `"}`}), nil
		case request.Method == "GET" && strings.Contains(request.URL.Path, "/query/video_generation/"):
			fixture.queries++
			providerID := request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:]
			if fixture.queryUnqueryable[providerID] {
				return videoShell(&videoShellResponse{status: 400, payload: `{"type":"error","error":{"type":"bad_request_error","message":"invalid task_id: outside the 7 day window","http_code":"400"}}`}), nil
			}
			if fixture.queryFailure != nil {
				return videoShell(fixture.queryFailure), nil
			}
			states := fixture.stateByTask[providerID]
			if len(states) == 0 {
				if done, ok := fixture.finished[providerID]; ok {
					return videoShell(&videoShellResponse{status: 200, payload: done}), nil
				}
				return videoShell(&videoShellResponse{status: 200, payload: `{"status":"queued"}`}), nil
			}
			answer := states[0]
			fixture.stateByTask[providerID] = states[1:]
			encoded := videoQueryPayloadJSON(answer)
			if answer.State == "succeeded" {
				fixture.finished[providerID] = encoded
			}
			return videoShell(&videoShellResponse{status: 200, payload: encoded}), nil
		case request.Method == "GET" && strings.Contains(request.URL.Path, "/artifact/"):
			if fixture.downloadBroken {
				return &http.Response{StatusCode: 500, Header: http.Header{"Content-Type": {"text/plain"}}, Body: io.NopCloser(strings.NewReader("broken"))}, nil
			}
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"video/mp4"}}, Body: io.NopCloser(strings.NewReader(videoArtifactBody))}, nil
		}
		return videoShell(&videoShellResponse{status: 404, payload: `{"error":{"type":"bad_request_error","message":"unknown route (2013)"}}`}), nil
	})
}

func int64Ptr(value int64) *int64 {
	return &value
}

// videoConsole prepares one isolated current-schema installation with a granted
// video model bound to the fixture upstream and a logged-in administrator.
type videoConsole struct {
	store     *Store
	server    *Server
	admin     *consoleClient
	fixture   *videoFixture
	tenant    string
	alias     string
	clock     time.Time
	directory string
	keyFile   string
	password  string
}

func newVideoConsole(test *testing.T) *videoConsole {
	test.Helper()
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	password, err := InitConsole(directory, keyFile)
	if err != nil {
		test.Fatal("init", err)
	}
	store, err := Open(directory, keyFile)
	if err != nil {
		test.Fatal("open", err)
	}
	test.Cleanup(func() { store.Close() })
	value := &videoConsole{store: store, alias: "video-model", clock: time.Now().UTC(), directory: directory, keyFile: keyFile, password: password}
	server := New(store, Config{Authority: "127.0.0.1:5544", Clock: func() time.Time { return value.clock }})
	fixture := newVideoFixture()
	fixture.install(test, server)
	admin := &consoleClient{test: test, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("admin login", status)
	}
	value.server = server
	value.admin = admin
	value.fixture = fixture
	if status, _ := admin.call("POST", "upstreams", map[string]any{"name": "controlled video upstream", "url": "https://8.8.8.8/v1", "token": strings.TrimPrefix(videoFixtureToken, "Bearer "), "enabled": true}, ""); status != 201 {
		test.Fatal("video upstream", status)
	}
	if status, _ := admin.call("POST", "tenants", map[string]any{"name": "Video tenant"}, ""); status != 201 {
		test.Fatal("tenant", status)
	}
	if status, listed := admin.call("GET", "tenants", nil, ""); status != 200 {
		test.Fatal("tenant list", status)
	} else {
		if items, ok := listed["items"].([]any); ok && len(items) > 0 {
			value.tenant = items[0].(map[string]any)["id"].(string)
		}
	}
	value.createVideoModel(test, value.alias)
	return value
}

func (value *videoConsole) createVideoModel(test *testing.T, alias string) {
	test.Helper()
	if status, _ := value.admin.call("POST", "models", map[string]any{"alias": alias, "kind": "video", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "MiniMax-H3-Controlled", "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 201 {
		test.Fatal("video model", status)
	}
	if status, _ := value.admin.call("PUT", "models/"+alias+"/tenant-grants", map[string]any{"tenants": []string{value.tenant}}, ""); status != 200 {
		test.Fatal("video grant", status)
	}
}

func (value *videoConsole) submit(test *testing.T, operation string, body map[string]any) (int, map[string]any) {
	test.Helper()
	if _, ok := body["alias"]; !ok {
		body["alias"] = value.alias
	}
	if _, ok := body["prompt"]; !ok {
		body["prompt"] = videoArtifactPrompt
	}
	return value.admin.call("POST", "video-tasks?tenant="+value.tenant, body, operation)
}

func (value *videoConsole) taskByID(test *testing.T, id string) map[string]any {
	test.Helper()
	status, detail := value.admin.call("GET", "video-tasks/"+id+"?tenant="+value.tenant, nil, "")
	if status != 200 {
		test.Fatal("video detail", status)
	}
	return detail
}

// upload posts a multipart image through the production handler.
func (value *videoConsole) upload(test *testing.T, format string, width, height int) (int, map[string]any) {
	test.Helper()
	data := videoImageBytes(test, format, width, height)
	body := &bytes.Buffer{}
	form := multipart.NewWriter(body)
	part, err := form.CreateFormFile("image", "first-frame."+format)
	if err != nil {
		test.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		test.Fatal(err)
	}
	form.Close()
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/video-images?tenant="+value.tenant, body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.Header.Set("X-CSRF-Token", value.admin.csrf)
	request.AddCookie(value.admin.cookie)
	writer := httptest.NewRecorder()
	value.server.ServeHTTP(writer, request)
	result := map[string]any{}
	_ = json.Unmarshal(writer.Body.Bytes(), &result)
	return writer.Code, result
}

func videoImageBytes(test *testing.T, format string, width, height int) []byte {
	test.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := 0; x < width; x++ {
		for y := 0; y < height; y++ {
			canvas.Set(x, y, color.RGBA{R: uint8(x % 251), G: uint8(y % 241), B: uint8((x + y) % 253), A: 255})
		}
	}
	buffer := &bytes.Buffer{}
	var err error
	switch format {
	case "jpeg":
		err = jpeg.Encode(buffer, canvas, &jpeg.Options{Quality: 80})
	case "png":
		err = png.Encode(buffer, canvas)
	default:
		test.Fatalf("unsupported test format %q", format)
	}
	if err != nil {
		test.Fatal(err)
	}
	return buffer.Bytes()
}

// advancePolls runs one worker tick per step after moving the effective clock,
// mirroring the real cadence without a goroutine or any database edit.
func (value *videoConsole) advancePolls(test *testing.T, ticks int) {
	test.Helper()
	for tick := 0; tick < ticks; tick++ {
		value.clock = value.clock.Add(11 * time.Second)
		if err := value.store.advanceClock(); err != nil {
			test.Fatal("advance clock", err)
		}
		value.server.pollVideoTasks(test.Context())
	}
}

func (value *videoConsole) waitForState(test *testing.T, taskID, want string) map[string]any {
	test.Helper()
	for tick := 0; tick < 12; tick++ {
		detail := value.taskByID(test, taskID)
		if detail["state"] == want {
			return detail
		}
		value.advancePolls(test, 1)
	}
	detail := value.taskByID(test, taskID)
	test.Fatalf("task %s never reached %s (state %v)", taskID, want, detail["state"])
	return nil
}

func TestVideoFreshInstallAndKindGates(test *testing.T) {
	test.Parallel()
	value := newVideoConsole(test)
	// The catalog reports the video capability with its own protocol facts.
	status, catalog := value.admin.call("GET", "catalog?tenant="+value.tenant, nil, "")
	if status != 200 {
		test.Fatal("catalog", status)
	}
	entries := catalog["items"].([]any)
	var videoEntry map[string]any
	for _, item := range entries {
		entry := item.(map[string]any)
		if entry["kind"] == "video" {
			videoEntry = entry
		}
	}
	if videoEntry == nil || videoEntry["protocol"] != "minimax.video.v2" || videoEntry["stream"] != false || videoEntry["unit"] != nil {
		test.Fatal("video catalog metadata", videoEntry)
	}

	// Kind domain: an unknown capability stays rejected.
	if status, _ := value.admin.call("POST", "models", map[string]any{"alias": "bogus-kind", "kind": "audio", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "m", "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 400 {
		test.Fatal("bogus kind accepted", status)
	}
	// AC-1.2: a video alias through the gateway endpoints is refused locally
	// with an authorized key, leaving no request record and no upstream hit.
	_, issued := value.admin.call("POST", "tenants/"+value.tenant+"/keys", map[string]any{"name": "video key", "application": "video", "enabled": true, "models": []string{value.alias}}, "video-key")
	secret := issued["key"].(string)
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/v1/chat/completions", strings.NewReader(fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"x"}]}`, value.alias)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+secret)
	writer := httptest.NewRecorder()
	value.server.ServeHTTP(writer, request)
	if writer.Code != 400 || !strings.Contains(writer.Body.String(), "model_not_chat") {
		test.Fatal("video alias via chat gateway must be model_not_chat", writer.Code, writer.Body.String())
	}
	if value.fixture.creates != 0 {
		test.Fatal("gateway mismatch reached upstream")
	}
	request = httptest.NewRequest("POST", "http://127.0.0.1:5544/v1/embeddings", strings.NewReader(fmt.Sprintf(`{"model":%q,"input":"x"}`, value.alias)))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+secret)
	writer = httptest.NewRecorder()
	value.server.ServeHTTP(writer, request)
	if writer.Code != 400 || !strings.Contains(writer.Body.String(), "model_not_embeddings") {
		test.Fatal("video alias via embeddings gateway", writer.Code, writer.Body.String())
	}
	var successRows int
	if err := value.store.DB.QueryRow("SELECT count(*) FROM requests WHERE state!='rejected'").Scan(&successRows); err != nil || successRows != 0 {
		test.Fatal("mismatch must leave no non-rejected request records", successRows, err)
	}
	var rejectedRows int
	if err := value.store.DB.QueryRow("SELECT count(*) FROM requests WHERE state='rejected' AND error_code IN('model_not_chat','model_not_embeddings')").Scan(&rejectedRows); err != nil || rejectedRows != 2 {
		test.Fatal("mismatch must leave explicit rejected evidence", rejectedRows, err)
	}
}

func TestVideoSchemaFiveGates(test *testing.T) {
	test.Parallel()
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		test.Fatal(err)
	}
	password, err := initSchemaAt(location, 5)
	if err != nil {
		test.Fatal("schema5 fixture", err)
	}
	store, err := OpenAt(location)
	if err != nil {
		test.Fatal(err)
	}
	defer store.Close()
	server := New(store, Config{Authority: "127.0.0.1:5544"})
	admin := &consoleClient{test: test, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("login flow", status)
	}
	// Kind=video creation stays gated behind the current schema.
	if status, _ := admin.call("POST", "models", map[string]any{"alias": "v", "kind": "video", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "m", "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 400 {
		test.Fatal("schema5 video model accepted", status)
	}
	// The whole video API surface answers 410 storage_schema_required.
	for _, step := range []struct{ method, path string }{
		{"POST", "video-tasks"},
		{"GET", "video-tasks"},
	} {
		status, body := admin.call(step.method, step.path, map[string]any{}, "")
		if status != 410 || body["error"].(map[string]any)["code"] != "storage_schema_required" {
			test.Fatal("schema5 video gate", step.path, status, body)
		}
	}
}

func TestVideoSchemaSixMigrationConservesData(test *testing.T) {
	test.Parallel()
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		test.Fatal(err)
	}
	if _, err = initSchemaAt(location, 5); err != nil {
		test.Fatal("schema5 fixture", err)
	}
	seeded, err := OpenAt(location)
	if err != nil {
		test.Fatal("seeded open", err)
	}
	seed := []string{
		"INSERT INTO upstream(id,name,url,token,enabled,revision,execution_revision) VALUES(1,'seed upstream','https://8.8.8.8/v1',x'',1,1,1)",
		"INSERT INTO models(alias,enabled,revision,legacy_remote_model,kind) VALUES('kept-chat',1,3,NULL,'chat')",
		"INSERT INTO models(alias,enabled,revision,legacy_remote_model,kind) VALUES('kept-vector',0,4,'old-vector','embeddings')",
		"INSERT INTO route_candidates(alias,upstream_id,remote_model,enabled,priority,weight,execution_revision) VALUES('kept-chat',1,'remote-chat',1,0,1,1)",
		"INSERT INTO route_candidates(alias,upstream_id,remote_model,enabled,priority,weight,execution_revision) VALUES('kept-vector',1,'remote-vector',1,0,1,1)",
		"INSERT INTO tenants(id,name,active,created) VALUES('seed-tenant','Seed',1,'2026-01-01T00:00:00Z')",
		"INSERT INTO tenant_model_grants(tenant_id,alias) VALUES('seed-tenant','kept-chat')",
		"INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES('seed-key','Seed key',x'00','seed',1,'2026-01-01T00:00:00Z')",
		"INSERT INTO key_model_grants(key_id,alias) VALUES('seed-key','kept-chat')",
		"INSERT INTO model_bounds(alias,upstream_id,max_input,max_output,evidence,upstream_execution,candidate_execution) VALUES('kept-chat',1,10,20,'seed evidence',1,1)",
		"INSERT INTO prices(id,alias,upstream_id,effective,cost_input,cost_output,tenant_input,tenant_output,upstream_execution,candidate_execution) VALUES('seed-price','kept-chat',1,'2026-01-01T00:00:00Z',1,2,3,4,1,1)",
		"INSERT INTO users(id,account,salt,hash,platform,active) VALUES('seed-user','seed@example.test',x'00',x'00',0,1)",
		"INSERT INTO model_favorites(user_id,alias) VALUES('seed-user','kept-chat')",
		"INSERT INTO model_route_policies(alias,strategy) VALUES('kept-chat','weighted')",
	}
	for _, statement := range seed {
		if _, err := seeded.DB.Exec(statement); err != nil {
			test.Fatalf("seed %q: %v", statement, err)
		}
	}
	seeded.Close()

	// Failure first: a leftover rebuild table makes the migration fail and the
	// source must survive untouched (AC-10.1 失败保留源数据).
	blocked := filepath.Join(root, "blocked")
	if err := os.MkdirAll(blocked, 0700); err != nil {
		test.Fatal(err)
	}
	blockedDatabase := filepath.Join(blocked, "relay.db")
	blockedKey := filepath.Join(blocked, "relay.key")
	for _, pair := range [][2]string{{filepath.Join(directory, "relay.db"), blockedDatabase}, {keyFile, blockedKey}} {
		source, err := os.ReadFile(pair[0])
		if err != nil {
			test.Fatal("copy install read", err)
		}
		if err := os.WriteFile(pair[1], source, 0600); err != nil {
			test.Fatal("copy install write", err)
		}
	}
	blockedLocation, err := ResolveLocation(blocked, blockedKey, blockedDatabase, false)
	if err != nil {
		test.Fatal(err)
	}
	seeder, err := openLocation(blockedLocation, true)
	if err != nil {
		test.Fatal("blocked open", err)
	}
	if _, err := seeder.DB.Exec("CREATE TABLE models_video_upgrade(alias TEXT)"); err != nil {
		seeder.Close()
		test.Fatal("leftover rebuild table seed", err)
	}
	seeder.Close()
	if _, err := UpgradeConsoleAt(blockedLocation, filepath.Join(root, "blocked.tar")); err == nil {
		test.Fatal("upgrade with leftover rebuild table must fail")
	}
	inspect, err := openLocation(blockedLocation, true)
	if err != nil {
		test.Fatal("blocked inspect", err)
	}
	var version int
	if err := inspect.DB.QueryRow("SELECT version FROM meta").Scan(&version); err != nil || version != 5 {
		inspect.Close()
		test.Fatal("failed upgrade must retain schema 5", version, err)
	}
	inspect.Close()

	// Now the real migration with the fresh backup contract.
	if err := BackupAt(location, filepath.Join(root, "before.tar")); err != nil {
		test.Fatal("backup", err)
	}
	result, err := UpgradeConsoleAt(location, filepath.Join(root, "upgrade.tar"))
	if err != nil || result.Result != "migrated" || result.FromSchema != 5 || result.Schema != currentSchema {
		test.Fatal("upgrade 5 to 9", result, err)
	}
	store, err := OpenAt(location)
	if err != nil {
		test.Fatal("migrated open", err)
	}
	defer store.Close()
	if store.Schema != currentSchema {
		test.Fatal("migrated schema", store.Schema)
	}
	conserved := map[string]int{
		"models": 2, "route_candidates": 2, "tenant_model_grants": 1, "key_model_grants": 1,
		"model_bounds": 1, "prices": 1, "model_favorites": 1, "model_route_policies": 1,
	}
	for table, want := range conserved {
		var count int
		if err := store.DB.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil || count != want {
			test.Fatal("conservation", table, count, want, err)
		}
	}
	var kind string
	if err := store.DB.QueryRow("SELECT kind FROM models WHERE alias='kept-vector'").Scan(&kind); err != nil || kind != "embeddings" {
		test.Fatal("kind preserved", kind, err)
	}
	var videoTasks int
	if err := store.DB.QueryRow("SELECT count(*) FROM video_tasks").Scan(&videoTasks); err != nil || videoTasks != 0 {
		test.Fatal("video tables must exist empty", videoTasks, err)
	}
	// Schema 9 gives every pre-existing upstream the MiniMax provider; the
	// legacy video route keeps working without re-authorization (AC-1.1).
	var provider string
	if err := store.DB.QueryRow("SELECT provider FROM upstream WHERE id=1").Scan(&provider); err != nil || provider != "minimax" {
		test.Fatal("legacy upstream provider default", provider, err)
	}
	store.Close()
	repeat, err := UpgradeConsoleAt(location, filepath.Join(root, "repeat.tar"))
	if err != nil || repeat.Result != "already_current" || repeat.Schema != currentSchema {
		test.Fatal("idempotent upgrade", repeat, err)
	}
	store, err = OpenAt(location)
	if err != nil {
		test.Fatal("reopen after repeat", err)
	}
}

func TestVideoTextJourneyIdempotencyArtifactAndFees(test *testing.T) {
	test.Parallel()
	value := newVideoConsole(test)
	// 提交防重复：同操作重放返回同一任务，厂商创建恰好一次（AC-4.1/4.3）。
	status, first := value.submit(test, "video-op-1", map[string]any{})
	if status != 200 {
		test.Fatal("video submit", status, first)
	}
	taskID := first["id"].(string)
	if first["state"] != "queued" || first["provider_task_id"] == "" || first["mode"] != "text_to_video" {
		test.Fatal("accepted task facts", first)
	}
	if value.fixture.creates != 1 {
		test.Fatal("provider create count", value.fixture.creates)
	}
	status, replay := value.submit(test, "video-op-1", map[string]any{})
	if status != 200 || replay["id"] != taskID {
		test.Fatal("operation replay must return the same task", status, replay)
	}
	if value.fixture.creates != 1 {
		test.Fatal("replay created a second provider task", value.fixture.creates)
	}
	// 同一操作标识携带不同输入 → 幂等冲突。
	status, conflict := value.submit(test, "video-op-1", map[string]any{"prompt": "different input"})
	if status != 409 || conflict["error"].(map[string]any)["code"] != "idempotency_conflict" {
		test.Fatal("fingerprint conflict", status, conflict)
	}
	// 网关计量管道零改动：视频任务不产生 requests/charge_entries（AC-8.2）。
	var requestRows, chargeRows int
	if err := value.store.DB.QueryRow("SELECT count(*) FROM requests").Scan(&requestRows); err != nil || requestRows != 0 {
		test.Fatal("video must not create gateway requests", requestRows, err)
	}
	if err := value.store.DB.QueryRow("SELECT count(*) FROM charge_entries").Scan(&chargeRows); err != nil || chargeRows != 0 {
		test.Fatal("video must not create charge entries", chargeRows, err)
	}

	detail := value.waitForState(test, taskID, "succeeded")
	if detail["usage_seconds"] != float64(6) {
		test.Fatal("provider usage seconds", detail["usage_seconds"])
	}
	if detail["artifact_state"] != "ready" {
		test.Fatal("artifact must be ready after download", detail["artifact_state"])
	}
	if detail["fee"] != nil {
		test.Fatal("video tasks carry no fee field", detail["fee"])
	}
	sum := sha256.Sum256([]byte(videoArtifactBody))
	if detail["artifact_sha256"] != hex.EncodeToString(sum[:]) {
		test.Fatal("artifact sha256", detail["artifact_sha256"])
	}
	var stored []byte
	if err := value.store.DB.QueryRow("SELECT video FROM video_tasks WHERE id=?", taskID).Scan(&stored); err != nil || string(stored) != videoArtifactBody {
		test.Fatal("artifact blob bytes", err)
	}
	// AC-7.3：产物端点按权限返回原字节；下载形态带附件文件名。
	fetch := func(download bool) *httptest.ResponseRecorder {
		suffix := ""
		if download {
			suffix = "&download=1"
		}
		request := httptest.NewRequest("GET", "http://127.0.0.1:5544/admin/api/video-tasks/"+taskID+"/artifact?tenant="+value.tenant+suffix, nil)
		request.Header.Set("Origin", "http://127.0.0.1:5544")
		request.Header.Set("X-CSRF-Token", value.admin.csrf)
		request.AddCookie(value.admin.cookie)
		writer := httptest.NewRecorder()
		value.server.ServeHTTP(writer, request)
		return writer
	}
	inline := fetch(false)
	if inline.Code != 200 || inline.Body.String() != videoArtifactBody || inline.Header().Get("Content-Disposition") != "inline" {
		test.Fatal("inline artifact", inline.Code, inline.Header().Get("Content-Disposition"))
	}
	attachment := fetch(true)
	if attachment.Code != 200 || !strings.HasPrefix(attachment.Header().Get("Content-Disposition"), "attachment; filename=\"video-model-") {
		test.Fatal("download artifact", attachment.Code, attachment.Header().Get("Content-Disposition"))
	}
	// 列表不泄漏提示词，且包含任务行。
	status, listed := value.admin.call("GET", "video-tasks?tenant="+value.tenant, nil, "")
	if status != 200 {
		test.Fatal("video list", status)
	}
	rows := listed["data"].([]any)
	if len(rows) != 1 {
		test.Fatal("list rows", len(rows))
	}
	row := rows[0].(map[string]any)
	if _, has := row["prompt"]; has {
		test.Fatal("list must not carry the prompt")
	}
	if row["id"] != taskID {
		test.Fatal("list row id", row["id"])
	}
}

func TestVideoFirstFrameJourneyAndInputValidation(test *testing.T) {
	test.Parallel()
	value := newVideoConsole(test)
	// 合法首帧上传 + 去重：同租户同字节复用同一行。
	status, uploaded := value.upload(test, "png", 320, 300)
	if status != 201 {
		test.Fatal("png upload", status, uploaded)
	}
	imageID := uploaded["id"].(string)
	if uploaded["width"] != float64(320) || uploaded["height"] != float64(300) || uploaded["format"] != "png" {
		test.Fatal("upload facts", uploaded)
	}
	status, duplicate := value.upload(test, "png", 320, 300)
	if status != 201 || duplicate["id"] != imageID {
		test.Fatal("upload dedup", status, duplicate)
	}
	var imageRows int
	if err := value.store.DB.QueryRow("SELECT count(*) FROM video_images").Scan(&imageRows); err != nil || imageRows != 1 {
		test.Fatal("dedup must not grow the store", imageRows, err)
	}
	// jpeg 与 webp 格式可识别；1x1 webp 尺寸违规。
	status, jpegUpload := value.upload(test, "jpeg", 640, 480)
	if status != 201 || jpegUpload["format"] != "jpeg" {
		test.Fatal("jpeg upload", status, jpegUpload)
	}
	webpData, _ := base64.StdEncoding.DecodeString("UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA==")
	format, width, height, err := sniffVideoImage(webpData)
	if err != nil || format != "webp" || width != 1 || height != 1 {
		test.Fatal("webp sniff", format, width, height, err)
	}

	// 校验矩阵：违规输入一律 400 字段级码，且不触达供应商。
	cases := []struct {
		name string
		body map[string]any
		code string
	}{
		{"empty prompt", map[string]any{"prompt": ""}, "invalid_prompt"},
		{"overlong prompt", map[string]any{"prompt": strings.Repeat("长", 7001)}, "invalid_prompt"},
		{"duration low", map[string]any{"duration": 3}, "invalid_duration"},
		{"duration high", map[string]any{"duration": 16}, "invalid_duration"},
		{"resolution", map[string]any{"resolution": "1080P"}, "invalid_resolution"},
		{"ratio", map[string]any{"ratio": "16/9"}, "invalid_ratio"},
		{"unknown image", map[string]any{"image_id": "missing-image"}, "invalid_image_reference"},
		{"chat alias", map[string]any{"alias": "chat-model", "prompt": "x"}, "model_not_video"},
		{"unknown alias", map[string]any{"alias": "ghost", "prompt": "x"}, "invalid_model"},
		{"ungranted alias", map[string]any{"alias": "video-ungranted", "prompt": "x"}, "model_forbidden"},
	}
	if status, _ := value.admin.call("POST", "models", map[string]any{"alias": "video-ungranted", "kind": "video", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "MiniMax-H3-Controlled", "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 201 {
		test.Fatal("ungranted model", status)
	}
	value.admin.call("POST", "models", map[string]any{"alias": "chat-model", "kind": "chat", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "chat-remote", "enabled": true, "priority": 0, "weight": 1}}}, "chat-model-op")
	createsBefore := value.fixture.creates
	for _, item := range cases {
		status, body := value.submit(test, "invalid-"+item.name, item.body)
		if status != 400 || body["error"].(map[string]any)["code"] != item.code {
			test.Fatalf("%s: status %d body %v want %d %s", item.name, status, body, 400, item.code)
		}
	}
	if value.fixture.creates != createsBefore {
		test.Fatal("invalid input reached the provider")
	}
	var taskRows int
	if err := value.store.DB.QueryRow("SELECT count(*) FROM video_tasks").Scan(&taskRows); err != nil || taskRows != 0 {
		test.Fatal("rejected input must not leave task rows", taskRows, err)
	}

	// 首帧旅程：上传图 + 提示词 → 厂商请求携带 first_frame Data URL。
	status, task := value.submit(test, "first-frame-op", map[string]any{"image_id": imageID, "duration": 6, "resolution": "768P", "ratio": "16:9", "generate_audio": false})
	if status != 200 || task["mode"] != "first_frame" {
		test.Fatal("first frame submit", status, task)
	}
	sent := value.fixture.lastBody
	content, _ := sent["content"].([]any)
	if len(content) != 2 {
		test.Fatal("provider content items", content)
	}
	textItem := content[0].(map[string]any)
	imageItem := content[1].(map[string]any)
	if textItem["type"] != "text" || textItem["text"] != videoArtifactPrompt {
		test.Fatal("text item", textItem)
	}
	if imageItem["type"] != "image_url" || imageItem["role"] != "first_frame" {
		test.Fatal("image item", imageItem)
	}
	imageURL := imageItem["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(imageURL, "data:image/png;base64,") {
		test.Fatal("data url prefix", imageURL[:40])
	}
	if sent["duration"] != float64(6) || sent["resolution"] != "768P" || sent["ratio"] != "16:9" || sent["generate_audio"] != false {
		test.Fatal("provider params", sent)
	}
	firstTaskID := task["id"].(string)
	value.waitForState(test, firstTaskID, "succeeded")

	// 输入类型在列表可区分（AC-3.3）。
	_, listed := value.admin.call("GET", "video-tasks?tenant="+value.tenant, nil, "")
	row := listed["data"].([]any)[0].(map[string]any)
	if row["mode"] != "first_frame" {
		test.Fatal("list mode", row["mode"])
	}
}

func TestVideoFailureMappingRestartAndPollSemantics(test *testing.T) {
	test.Parallel()
	value := newVideoConsole(test)

	// 厂商明确失败：422 + (1026) → video_content_rejected + 纠正语义字段。
	value.fixture.createFailure = &videoShellResponse{status: 422, payload: `{"type":"error","error":{"type":"unprocessable_entity_error","message":"video description contains sensitive content (1026)","http_code":"422"}}`}
	status, rejected := value.submit(test, "rejected-op", map[string]any{"prompt": "sensitive controlled"})
	if status != 200 {
		test.Fatal("rejected submit must still return the task", status, rejected)
	}
	if rejected["state"] != "failed" || rejected["error_code"] != "video_content_rejected" {
		test.Fatal("mapped failure", rejected)
	}
	if rejected["provider_message"] != "video description contains sensitive content (1026)" {
		test.Fatal("provider message", rejected["provider_message"])
	}
	value.fixture.createFailure = nil

	// 余额码映射：1008 → provider_balance_insufficient。
	value.fixture.createFailure = &videoShellResponse{status: 402, payload: `{"type":"error","error":{"type":"insufficient_balance_error","message":"balance exhausted (1008)","http_code":"402"}}`}
	_, mapped := value.submit(test, "balance-op", map[string]any{})
	if mapped["error_code"] != "provider_balance_insufficient" {
		test.Fatal("balance mapping", mapped["error_code"])
	}
	value.fixture.createFailure = nil

	// 创建结果未知：传输层中断 → create_unknown，不可自动重试。
	value.server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		return nil, fmt.Errorf("connection reset by controlled fixture")
	})
	status, unknown := value.submit(test, "unknown-op", map[string]any{})
	if status != 200 || unknown["state"] != "create_unknown" {
		test.Fatal("unknown outcome", status, unknown)
	}
	unknownID := unknown["id"].(string)
	// 恢复受控传输后轮询不推进 create_unknown。
	value.fixture.install(test, value.server)
	value.advancePolls(test, 3)
	if detail := value.taskByID(test, unknownID); detail["state"] != "create_unknown" {
		test.Fatal("create_unknown must not be polled", detail["state"])
	}

	// 崩溃恢复语义：进程在「任务行已落库、厂商结算未写回」时退出是
	// create_unknown 的产生途径之一。重启后 creating 必须映射为
	// create_unknown，绝不能自动重试创建（AC-4.2/AC-5.2）。这里以受控
	// 夹具构造该中间态，再走真实 openLocation 恢复路径。
	if _, err := value.store.DB.Exec("UPDATE video_tasks SET state='creating',provider_task_id='' WHERE id=?", unknownID); err != nil {
		test.Fatal("crash simulation seeding", err)
	}
	value.store.Close()
	reopened, err := Open(value.directory, value.keyFile)
	if err != nil {
		test.Fatal("reopen after crash", err)
	}
	test.Cleanup(func() { reopened.Close() })
	reopenedServer := New(reopened, Config{Authority: "127.0.0.1:5544", Clock: func() time.Time { return value.clock }})
	value.fixture.install(test, reopenedServer)
	reopenedAdmin := &consoleClient{test: test, server: reopenedServer}
	if status, _ := reopenedAdmin.call("POST", "login", map[string]any{"password": value.password}, ""); status != 200 {
		test.Fatal("relogin", status)
	}
	recovered := &videoConsole{store: reopened, server: reopenedServer, admin: reopenedAdmin, fixture: value.fixture, tenant: value.tenant, alias: value.alias, clock: value.clock, directory: value.directory, keyFile: value.keyFile, password: value.password}
	if detail := recovered.taskByID(test, unknownID); detail["state"] != "create_unknown" {
		test.Fatal("restart must map creating to create_unknown", detail["state"])
	}
	// Continue the same journey on the reopened installation.
	value.store = reopened
	value.server = reopenedServer
	value.admin = reopenedAdmin

	// 查询窗口过期：厂商判定不可查 → query_expired=1，状态保持（AC-5.3）。
	status, windowTask := value.submit(test, "window-op", map[string]any{"prompt": "query-window:controlled"})
	if status != 200 {
		test.Fatal("window submit", status)
	}
	windowID := windowTask["id"].(string)
	detail := value.waitForState(test, windowID, "queued")
	if detail["query_expired"] != false {
		test.Fatal("not yet expired", detail["query_expired"])
	}
	value.advancePolls(test, 1)
	detail = value.taskByID(test, windowID)
	if detail["query_expired"] != true || detail["state"] != "queued" {
		test.Fatal("query window expiry must keep the last known state", detail)
	}
	value.advancePolls(test, 2)
	queriesAfterExpiry := value.fixture.queries
	value.advancePolls(test, 2)
	if value.fixture.queries != queriesAfterExpiry {
		test.Fatal("expired task must stop polling")
	}

	// 轮询失败：5xx 保持状态 + last_poll_error 标注（AC-6.3）。
	status, pollTask := value.submit(test, "poll-error-op", map[string]any{})
	if status != 200 {
		test.Fatal("poll submit", status)
	}
	pollID := pollTask["id"].(string)
	value.fixture.queryFailure = &videoShellResponse{status: 500, payload: `{"type":"error","error":{"type":"server_error","message":"upstream unavailable (5000)","http_code":"500"}}`}
	value.advancePolls(test, 2)
	detail = value.taskByID(test, pollID)
	if detail["state"] != "queued" || detail["last_poll_error"] == "" {
		test.Fatal("failed poll keeps state and annotates the reason", detail)
	}
	if strings.Contains(detail["last_poll_error"].(string), videoArtifactPrompt) {
		test.Fatal("poll annotation must not echo the prompt")
	}
	value.fixture.queryFailure = nil
	value.waitForState(test, pollID, "succeeded")

	// 下载失败保持 succeeded+pending，恢复后下一拍重取（不依赖厂商链接时效）。
	status, retryTask := value.submit(test, "download-retry-op", map[string]any{})
	if status != 200 {
		test.Fatal("retry submit", status)
	}
	retryID := retryTask["id"].(string)
	value.fixture.downloadBroken = true
	value.waitForState(test, retryID, "succeeded")
	if detail := value.taskByID(test, retryID); detail["artifact_state"] != "pending" {
		test.Fatal("broken download keeps pending", detail["artifact_state"])
	}
	value.fixture.downloadBroken = false
	value.advancePolls(test, 1)
	if detail := value.taskByID(test, retryID); detail["artifact_state"] != "ready" {
		test.Fatal("artifact retry must succeed on a fresh poll", detail["artifact_state"])
	}
}

func TestVideoRestartConservation(test *testing.T) {
	root := test.TempDir()
	directory := filepath.Join(root, "data")
	keyFile := filepath.Join(root, "key")
	password, err := InitConsole(directory, keyFile)
	if err != nil {
		test.Fatal("init", err)
	}
	store, err := Open(directory, keyFile)
	if err != nil {
		test.Fatal("open", err)
	}
	server := New(store, Config{Authority: "127.0.0.1:5544"})
	fixture := newVideoFixture()
	fixture.install(test, server)
	admin := &consoleClient{test: test, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("login", status)
	}
	admin.call("POST", "upstreams", map[string]any{"name": "u", "url": "https://8.8.8.8/v1", "token": "controlled-video-upstream", "enabled": true}, "")
	admin.call("POST", "models", map[string]any{"alias": "video-model", "kind": "video", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "MiniMax-H3-Controlled", "enabled": true, "priority": 0, "weight": 1}}}, "model-op")
	_, created := admin.call("POST", "tenants", map[string]any{"name": "Restart tenant"}, "")
	restartTenant := created["id"].(string)
	admin.call("PUT", "models/video-model/tenant-grants", map[string]any{"tenants": []string{restartTenant}}, "")
	status, task := admin.call("POST", "video-tasks?tenant="+restartTenant, map[string]any{"alias": "video-model", "prompt": videoArtifactPrompt}, "restart-op")
	if status != 200 {
		test.Fatal("submit", status, task)
	}
	taskID := task["id"].(string)
	// 服务在任务进行中重启（AC-5.2）：任务行、厂商关联与产物字节全部在库。
	if err := store.Close(); err != nil {
		test.Fatal("close", err)
	}
	reopened, err := Open(directory, keyFile)
	if err != nil {
		test.Fatal("reopen", err)
	}
	defer reopened.Close()
	reopenedServer := New(reopened, Config{Authority: "127.0.0.1:5544"})
	fixture.install(test, reopenedServer)
	reopenedAdmin := &consoleClient{test: test, server: reopenedServer}
	if status, _ := reopenedAdmin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("relogin", status)
	}
	// 刷新查回：任务详情完整，状态可由服务端轮询继续推进到终态。
	detail := func() map[string]any {
		taskStatus, value := reopenedAdmin.call("GET", "video-tasks/"+taskID+"?tenant="+restartTenant, nil, "")
		if taskStatus != 200 {
			test.Fatal("task readback", taskStatus)
		}
		return value
	}
	if value := detail(); value["provider_task_id"] == "" || value["prompt"] != videoArtifactPrompt {
		test.Fatal("restart readback lost provider linkage or input summary", value)
	}
	for tick := 0; tick < 12; tick++ {
		if current := detail(); current["state"] == "succeeded" {
			if current["artifact_state"] != "ready" {
				test.Fatal("artifact after restart", current["artifact_state"])
			}
			sum := sha256.Sum256([]byte(videoArtifactBody))
			if current["artifact_sha256"] != hex.EncodeToString(sum[:]) {
				test.Fatal("artifact bytes after restart", current["artifact_sha256"])
			}
			return
		}
		if err := reopened.advanceClock(); err != nil {
			test.Fatal("clock", err)
		}
		future := reopened.now().Add(11 * time.Second)
		if _, err := reopened.DB.Exec("UPDATE console_clock SET effective=? WHERE id=1", future.UTC().Format(time.RFC3339Nano)); err != nil {
			test.Fatal("clock move", err)
		}
		if err := reopened.advanceClock(); err != nil {
			test.Fatal("clock", err)
		}
		reopenedServer.pollVideoTasks(test.Context())
	}
	test.Fatal("task never succeeded after restart")
}

func TestVideoTenantIsolation(test *testing.T) {
	test.Parallel()
	value := newVideoConsole(test)
	// 第二租户与其成员。
	_, second := value.admin.call("POST", "tenants", map[string]any{"name": "Second tenant"}, "")
	secondTenant := second["id"].(string)
	_, invitation := value.admin.call("POST", "tenants/"+secondTenant+"/invitations", map[string]any{"account": "member@second.example", "role": "developer", "hours": 24}, "second-invite")
	token := invitation["acceptance_token"].(string)
	accept := func(server *Server, cookie *http.Cookie) (string, *http.Cookie) {
		request := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/invitations/accept", strings.NewReader(fmt.Sprintf(`{"token":%q,"password":"controlled-member-password"}`, token)))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", "http://127.0.0.1:5544")
		if cookie != nil {
			request.AddCookie(cookie)
		}
		writer := httptest.NewRecorder()
		server.ServeHTTP(writer, request)
		if writer.Code != 200 {
			test.Fatal("invitation accept", writer.Code, writer.Body.String())
		}
		for _, issued := range writer.Result().Cookies() {
			if issued.Name == "mr_session" {
				cookie = issued
			}
		}
		var session struct {
			CSRF string `json:"csrf"`
		}
		json.Unmarshal(writer.Body.Bytes(), &session)
		return session.CSRF, cookie
	}
	csrf, memberCookie := accept(value.server, nil)
	// 接受邀请只建立账户；会话经真实登录建立（与控制台旅程一致）。
	memberClient := &consoleClient{test: test, server: value.server, cookie: memberCookie, csrf: csrf}
	if status, _ := memberClient.call("POST", "login", map[string]any{"account": "member@second.example", "password": "controlled-member-password"}, ""); status != 200 {
		test.Fatal("member login", status)
	}
	if status, _ := memberClient.call("GET", "identity", nil, ""); status != 200 {
		test.Fatal("member session", status)
	}
	// 租户未获准该视频模型：提交拒绝（AC-9.2 反向）。
	if status, body := memberClient.call("POST", "video-tasks?tenant="+secondTenant, map[string]any{"alias": value.alias, "prompt": "x"}, "member-denied"); status != 400 || body["error"].(map[string]any)["code"] != "model_forbidden" {
		test.Fatal("ungranted tenant submit", status, body)
	}
	// 获准后提交成功；平台管理员在第一租户提交的任务对成员不可见（AC-9.1）。
	if status, _ := value.admin.call("PUT", "models/"+value.alias+"/tenant-grants", map[string]any{"tenants": []string{value.tenant, secondTenant}}, "second-grant"); status != 200 {
		test.Fatal("second grant", status)
	}
	// 首帧图片同样受租户边界约束：他租户上传的 image_id 不可复用（AC-6.1）。
	if status, uploaded := value.upload(test, "png", 320, 300); status != 201 {
		test.Fatal("first tenant image upload", status, uploaded)
	} else if status, body := memberClient.call("POST", "video-tasks?tenant="+secondTenant, map[string]any{"alias": value.alias, "prompt": "cross tenant image", "image_id": uploaded["id"]}, "cross-tenant-image"); status != 400 || body["error"].(map[string]any)["code"] != "invalid_image_reference" {
		test.Fatal("cross tenant image reference", status, body)
	}
	if status, task := memberClient.call("POST", "video-tasks?tenant="+secondTenant, map[string]any{"alias": value.alias, "prompt": "member task"}, "member-op"); status != 200 {
		test.Fatal("granted tenant submit", status, task)
	}
	status, firstTask := value.submit(test, "isolation-op", map[string]any{})
	if status != 200 {
		test.Fatal("admin submit", status)
	}
	firstID := firstTask["id"].(string)
	// 他租户成员对第一租户任务的全部访问被拒绝且不返回字节。
	for _, step := range []struct{ path string }{
		{"video-tasks/" + firstID + "?tenant=" + secondTenant},
		{"video-tasks/" + firstID + "/artifact?tenant=" + secondTenant},
	} {
		status, _ := memberClient.call("GET", step.path, nil, "")
		if status != 404 {
			test.Fatal("cross tenant access", step.path, status)
		}
	}
	artifactWriter := httptest.NewRecorder()
	artifactRequest := httptest.NewRequest("GET", "http://127.0.0.1:5544/admin/api/video-tasks/"+firstID+"/artifact?tenant="+secondTenant, nil)
	artifactRequest.Header.Set("Origin", "http://127.0.0.1:5544")
	artifactRequest.Header.Set("X-CSRF-Token", memberClient.csrf)
	artifactRequest.AddCookie(memberClient.cookie)
	value.server.ServeHTTP(artifactWriter, artifactRequest)
	if artifactWriter.Code != 404 || strings.Contains(artifactWriter.Body.String(), videoArtifactBody) {
		test.Fatal("artifact bytes must not leak", artifactWriter.Code)
	}
	// 成员列表只含本租户任务。
	_, memberList := memberClient.call("GET", "video-tasks?tenant="+secondTenant, nil, "")
	for _, row := range memberList["data"].([]any) {
		if row.(map[string]any)["id"] == firstID {
			test.Fatal("cross tenant task in member list")
		}
	}
	// 平台管理员不传 tenant 得全租户列表。
	_, platformList := value.admin.call("GET", "video-tasks", nil, "")
	if len(platformList["data"].([]any)) != 2 {
		test.Fatal("platform cross-tenant list", platformList)
	}
	// 未登录访问被拒绝。
	anonymous := httptest.NewRequest("GET", "http://127.0.0.1:5544/admin/api/video-tasks/"+firstID+"/artifact", nil)
	anonymous.Header.Set("Origin", "http://127.0.0.1:5544")
	anonymousWriter := httptest.NewRecorder()
	value.server.ServeHTTP(anonymousWriter, anonymous)
	if anonymousWriter.Code != 401 {
		test.Fatal("unauthenticated artifact", anonymousWriter.Code)
	}
}

func TestVideoMultipartContract(test *testing.T) {
	test.Parallel()
	value := newVideoConsole(test)
	uploadRaw := func(contentType string, body []byte) (int, map[string]any) {
		request := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/video-images?tenant="+value.tenant, bytes.NewReader(body))
		request.Header.Set("Content-Type", contentType)
		request.Header.Set("Origin", "http://127.0.0.1:5544")
		request.Header.Set("X-CSRF-Token", value.admin.csrf)
		request.AddCookie(value.admin.cookie)
		writer := httptest.NewRecorder()
		value.server.ServeHTTP(writer, request)
		result := map[string]any{}
		_ = json.Unmarshal(writer.Body.Bytes(), &result)
		return writer.Code, result
	}
	if status, body := uploadRaw("application/json", []byte(`{}`)); status != 400 || body["error"].(map[string]any)["code"] != "upload_invalid" {
		test.Fatal("json body to upload", status, body)
	}
	form := &bytes.Buffer{}
	writer := multipart.NewWriter(form)
	writer.CreateFormField("wrong")
	writer.WriteField("wrong", "value")
	writer.Close()
	if status, body := uploadRaw(writer.FormDataContentType(), form.Bytes()); status != 400 || body["error"].(map[string]any)["code"] != "upload_invalid" {
		test.Fatal("missing image field", status, body)
	}
	// 伪格式：魔数嗅探不信客户端 MIME。
	fakeForm := &bytes.Buffer{}
	fake := multipart.NewWriter(fakeForm)
	part, _ := fake.CreateFormFile("image", "frame.gif")
	part.Write(append([]byte("GIF89a"), make([]byte, 64)...))
	fake.Close()
	if status, body := uploadRaw(fake.FormDataContentType(), fakeForm.Bytes()); status != 400 || body["error"].(map[string]any)["code"] != "image_format_invalid" {
		test.Fatal("gif sniff", status, body)
	}
	// 超出 30MiB：image_too_large。
	bigForm := &bytes.Buffer{}
	big := multipart.NewWriter(bigForm)
	part, _ = big.CreateFormFile("image", "frame.jpeg")
	part.Write(append([]byte{0xFF, 0xD8, 0xFF}, make([]byte, 30<<20+16)...))
	big.Close()
	if status, body := uploadRaw(big.FormDataContentType(), bigForm.Bytes()); status != 400 || body["error"].(map[string]any)["code"] != "image_too_large" {
		test.Fatal("oversize image", status, body)
	}
	// 小尺寸：image_dimensions_invalid。
	status, body := value.upload(test, "png", 100, 100)
	if status != 400 || body["error"].(map[string]any)["code"] != "image_dimensions_invalid" {
		test.Fatal("small dimensions", status, body)
	}
	// 极端宽高比：image_ratio_invalid（256x1000 → 0.256 < 0.4）。
	status, body = value.upload(test, "png", 256, 1000)
	if status != 400 || body["error"].(map[string]any)["code"] != "image_ratio_invalid" {
		test.Fatal("extreme ratio", status, body)
	}
	// 图片字节不进审计文本（R9/R4）。
	_, audit := value.admin.call("GET", "audit?tenant="+value.tenant, nil, "")
	auditText, _ := json.Marshal(audit)
	uploaded := videoImageBytes(test, "png", 320, 240)
	if bytes.Contains(auditText, uploaded[:64]) {
		test.Fatal("image bytes leaked into audit")
	}
	_ = sql.ErrNoRows
}

// TestVideoWorkerLifecycle pins the shutdown contract: the worker exits on
// context cancellation with an in-flight-capable StopVideoWorker wait, and the
// store closes uncontended afterwards (design §8.2; the controlled harness
// hang came from starting the worker on a non-cancelable context). The stop
// contract is self-contained — StopVideoWorker cancels the worker's derived
// loop context itself, so a caller that never cancels (the exact hang shape)
// still releases, and stopping a never-started zero component returns at
// once. The cadence contract of the dedicated videoPollWorker component is
// asserted at the same level, independent of cmd wiring (architecture review:
// testability, state_ownership; round 2 re-pin).
func TestVideoWorkerLifecycle(test *testing.T) {
	value := newVideoConsole(test)
	var zero videoPollWorker
	if zero.cadence() != 10*time.Second {
		test.Fatal("zero component must resolve the official cadence", zero.cadence())
	}
	zeroDone := make(chan struct{})
	go func() {
		zero.stop()
		close(zeroDone)
	}()
	select {
	case <-zeroDone:
	case <-time.After(time.Second):
		test.Fatal("stopping a never-started worker must return immediately")
	}
	workerContext, cancel := context.WithCancel(context.Background())
	value.server.videoPolls.interval = time.Millisecond
	if value.server.videoPolls.cadence() != time.Millisecond {
		test.Fatal("component override cadence not honored")
	}
	value.server.StartVideoWorker(workerContext)
	time.Sleep(50 * time.Millisecond)
	cancel()
	stopped := make(chan struct{})
	go func() {
		value.server.StopVideoWorker()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		test.Fatal("StopVideoWorker did not return after cancellation")
	}
	// The start context the caller never cancels must not strand the worker:
	// the component cancels its own derived context on stop.
	value.server.StartVideoWorker(context.Background())
	time.Sleep(20 * time.Millisecond)
	released := make(chan struct{})
	go func() {
		value.server.StopVideoWorker()
		close(released)
	}()
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		test.Fatal("StopVideoWorker must cancel the derived loop context itself")
	}
	if err := value.store.Close(); err != nil {
		test.Fatal("store close after worker stop", err)
	}
}

// TestVideoCreateSurvivesClientDisconnect pins the owned create-context
// policy (architecture review round 2: gateway_request_lifecycle): a client
// disconnect must never decide the create outcome. With the request context
// already cancelled when the handler runs — the worst case of the disconnect
// race — the submission still reaches the provider, settles to the real
// verdict, and the same operation id replays the surviving task without a
// second create.
func TestVideoCreateSurvivesClientDisconnect(test *testing.T) {
	test.Parallel()
	value := newVideoConsole(test)
	payload, _ := json.Marshal(map[string]any{"alias": value.alias, "prompt": videoArtifactPrompt})
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/video-tasks?tenant="+value.tenant, bytes.NewReader(payload))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.Header.Set("X-CSRF-Token", value.admin.csrf)
	request.Header.Set("Idempotency-Key", "disconnect-op")
	request.AddCookie(value.admin.cookie)
	requestContext, cancelRequest := context.WithCancel(request.Context())
	cancelRequest()
	request = request.WithContext(requestContext)
	// A real transport honors cancellation; the wrapper delegates to the
	// controlled fixture only for live contexts so the test actually
	// exercises the disconnect race instead of a fixture that ignores it.
	fixture := value.server.client.Transport
	value.server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		if request.Context().Err() != nil {
			return nil, request.Context().Err()
		}
		return fixture.RoundTrip(request)
	})
	writer := httptest.NewRecorder()
	value.server.ServeHTTP(writer, request)
	result := map[string]any{}
	_ = json.Unmarshal(writer.Body.Bytes(), &result)
	if writer.Code != 200 || result["state"] != "queued" || result["provider_task_id"] == "" {
		test.Fatal("disconnected client must not park the task as create_unknown", writer.Code, result)
	}
	taskID := result["id"].(string)
	if value.fixture.creates != 1 {
		test.Fatal("provider create count", value.fixture.creates)
	}
	// The surviving task answers the safe replay path for the same operation.
	status, replay := value.submit(test, "disconnect-op", map[string]any{})
	if status != 200 || replay["id"] != taskID {
		test.Fatal("replay after disconnect must return the same task", status, replay)
	}
	if value.fixture.creates != 1 {
		test.Fatal("replay after disconnect created a second provider task", value.fixture.creates)
	}
}

// TestVideoWorkerShutdownInterruptKeepsState pins the owned cancellation
// interpretation (architecture review round 2: gateway_request_lifecycle):
// shutdown is not a provider verdict. A poll or artifact download racing a
// cancelled loop context annotates the interruption with the owned message
// and keeps the last known task and artifact state for the next tick.
func TestVideoWorkerShutdownInterruptKeepsState(test *testing.T) {
	test.Parallel()
	value := newVideoConsole(test)
	status, task := value.submit(test, "interrupt-op", map[string]any{})
	if status != 200 {
		test.Fatal("submit", status, task)
	}
	taskID := task["id"].(string)
	value.waitForState(test, taskID, "queued")
	// A transport that honors cancellation, as a real one does.
	value.server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		if request.Context().Err() != nil {
			return nil, request.Context().Err()
		}
		return videoShell(&videoShellResponse{status: 200, payload: `{"status":"running"}`}), nil
	})
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if !value.server.pollVideoTask(cancelled, taskID, time.Now().UTC()) {
		test.Fatal("shutdown interruption must not look like storage degradation")
	}
	detail := value.taskByID(test, taskID)
	if detail["state"] != "queued" || detail["provider_state"] != "queued" {
		test.Fatal("shutdown must keep the last known state", detail)
	}
	if detail["last_poll_error"] != "worker shutdown interrupted the provider call; state preserved" {
		test.Fatal("owned interruption annotation", detail["last_poll_error"])
	}

	// The artifact download path interprets cancellation the same way: the
	// succeeded task keeps artifact_state=pending for the next tick.
	value.fixture.install(test, value.server)
	value.fixture.downloadBroken = true
	status, retryTask := value.submit(test, "interrupt-download-op", map[string]any{})
	if status != 200 {
		test.Fatal("retry submit", status, retryTask)
	}
	retryID := retryTask["id"].(string)
	value.waitForState(test, retryID, "succeeded")
	if detail := value.taskByID(test, retryID); detail["artifact_state"] != "pending" {
		test.Fatal("broken download keeps pending", detail["artifact_state"])
	}
	value.server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		if request.Context().Err() != nil {
			return nil, request.Context().Err()
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"video/mp4"}}, Body: io.NopCloser(strings.NewReader(videoArtifactBody))}, nil
	})
	cancelledDownload, cancelDownload := context.WithCancel(context.Background())
	cancelDownload()
	if !value.server.downloadVideoArtifact(cancelledDownload, retryID, "https://8.8.8.8/v1/artifact/controlled", time.Now().UTC().Format(time.RFC3339Nano)) {
		test.Fatal("download interruption must not look like storage degradation")
	}
	detail = value.taskByID(test, retryID)
	if detail["artifact_state"] != "pending" {
		test.Fatal("shutdown must keep the artifact pending", detail["artifact_state"])
	}
	if detail["last_poll_error"] != "worker shutdown interrupted the provider call; state preserved" {
		test.Fatal("owned download interruption annotation", detail["last_poll_error"])
	}
}

// TestVideoStorageOwnershipContract pins the single owning storage module
// (architecture review round 2: module_responsibilities): statements against
// the video tables may appear only in video_store.go (persistence) and
// video_schema.go (DDL plus schema-6 contract probes). The API, worker,
// policy and provider files hold no statements, so the persistence rule
// cannot grow a second caller-local copy.
func TestVideoStorageOwnershipContract(test *testing.T) {
	owners := map[string]bool{"video_store.go": true, "video_schema.go": true}
	entries, err := os.ReadDir(".")
	if err != nil {
		test.Fatal("package directory", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || owners[name] {
			continue
		}
		source, readErr := os.ReadFile(name)
		if readErr != nil {
			test.Fatal("read", name, readErr)
		}
		text := string(source)
		for _, marker := range []string{"FROM video_tasks", "INTO video_tasks", "UPDATE video_tasks", "FROM video_images", "INTO video_images", "UPDATE video_images"} {
			if strings.Contains(text, marker) {
				test.Fatal("video storage statement outside the owning module", name, marker)
			}
		}
	}
}

// TestVideoPolicyHasNoStorageCalls pins the dependency direction of the
// architecture review round 3: the policy file makes no storage call, so the
// frozen business rules cannot silently depend on the SQL schema. Reads
// belong to video_store.go / upstream_store.go; the policy only interprets
// the facts they return.
func TestVideoPolicyHasNoStorageCalls(test *testing.T) {
	source, err := os.ReadFile("video_policy.go")
	if err != nil {
		test.Fatal("read policy", err)
	}
	text := string(source)
	for _, marker := range []string{".QueryRow(", ".Query(", ".Exec(", "database/sql"} {
		if strings.Contains(text, marker) {
			test.Fatal("video policy must not touch storage", marker)
		}
	}
}

// TestVideoRouteGateOwnership pins the architecture review findings for the
// route gates. The model-write gate and the submission gate decide different
// questions over different fact sets, and the write gate's provider read plus
// policy evaluation is one application operation (video_configuration.go), not
// sequencing inside the HTTP handler and not a second copy in the import path.
// Write validation must call the configured-route rule and must not reuse the
// submission resolver with a caller-built candidate subset; both gates must
// share the frozen per-candidate and provider agreement rules rather than
// restating them.
func TestVideoRouteGateOwnership(test *testing.T) {
	configuration, err := os.ReadFile("configuration.go")
	if err != nil {
		test.Fatal("read configuration", err)
	}
	// The handler file owns transport only: it must not read provider facts or
	// evaluate the route rule itself (architecture review: saas_responsibilities).
	if strings.Contains(string(configuration), "upstreamProvider(") || strings.Contains(string(configuration), "videoConfiguredRouteCode(") {
		test.Fatal("configuration handler must delegate the write gate to the owning operation")
	}
	for name, signature := range map[string]string{
		"route editor":   "func (server *Server) routeModels(",
		"service import": "func (server *Server) importOneModel(",
	} {
		if body := goFunctionSource(string(configuration), signature); !strings.Contains(body, "videoModelWriteGate(") {
			test.Fatal(name, "must call the single write-gate operation", body)
		}
	}
	writeOperation, err := os.ReadFile("video_configuration.go")
	if err != nil {
		test.Fatal("read video configuration", err)
	}
	writeGate := goFunctionSource(string(writeOperation), "func videoModelWriteGate(")
	if !strings.Contains(writeGate, "upstreamProvider(") || !strings.Contains(writeGate, "videoConfiguredRouteCode(") {
		test.Fatal("write operation must compose the storage provider read with the configured-route rule", writeGate)
	}
	if strings.Contains(writeGate, "videoRouteFor(") {
		test.Fatal("write gate must not reuse the submission resolver", writeGate)
	}
	api, err := os.ReadFile("video_api.go")
	if err != nil {
		test.Fatal("read video api", err)
	}
	if !strings.Contains(string(api), "videoRouteFor(candidates)") {
		test.Fatal("submission path must resolve the storage-loaded candidate set")
	}
	policy, err := os.ReadFile("video_policy.go")
	if err != nil {
		test.Fatal("read policy", err)
	}
	for name, signature := range map[string]string{
		"submission gate": "func videoRouteFor(",
		"write gate rule": "func videoConfiguredRouteCode(",
	} {
		body := goFunctionSource(string(policy), signature)
		if !strings.Contains(body, "videoCandidateCode(") || !strings.Contains(body, "videoAgreeOnProvider(") {
			test.Fatal(name, "must share the frozen route rules", body)
		}
	}
}

// goFunctionSource returns the source of one top-level function, from its
// signature through its closing brace line, so a contract test can assert
// which rule owner it calls.
func goFunctionSource(source, signature string) string {
	start := strings.Index(source, signature)
	if start < 0 {
		return ""
	}
	end := strings.Index(source[start:], "\n}\n")
	if end < 0 {
		return source[start:]
	}
	return source[start : start+end+3]
}
