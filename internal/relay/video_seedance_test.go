package relay

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Controlled Ark Seedance 2.0 protocol fixture (AC-10.1). It is an isolated
// round-trip transport, never a product default, and never evidence of a real
// supplier integration: the real account check lives in tests/realprovider.

const (
	seedanceFixtureToken = "Bearer controlled-seedance-upstream"
	seedanceArtifactBody = "controlled-seedance-artifact-bytes-0123456789"
)

type seedanceFixture struct {
	creates       int
	queries       int
	lastBody      map[string]any
	lastQueryPath string
	states        map[string][]videoQueryResult
	expiredTasks  map[string]bool
	createFailure *videoShellResponse
	// createMissingID returns a 200 shell without an id: the create outcome is
	// unknown, never a fabricated failure.
	createMissingID bool
	// completionOnly exercises the documented completion_tokens fallback.
	completionOnly bool
}

func newSeedanceFixture() *seedanceFixture {
	return &seedanceFixture{states: map[string][]videoQueryResult{}, expiredTasks: map[string]bool{}}
}

func seedanceQueryJSON(answer videoQueryResult, completionOnly bool) string {
	payload := map[string]any{"status": answer.State}
	if answer.URL != "" {
		payload["content"] = map[string]any{"video_url": answer.URL}
	}
	if answer.UsageTokens != nil {
		if completionOnly {
			payload["usage"] = map[string]any{"completion_tokens": *answer.UsageTokens}
		} else {
			payload["usage"] = map[string]any{"total_tokens": *answer.UsageTokens}
		}
	}
	if answer.ProviderCode != "" {
		payload["error"] = map[string]any{"code": answer.ProviderCode, "message": answer.ProviderMessage}
	}
	encoded, _ := json.Marshal(payload)
	return string(encoded)
}

func (fixture *seedanceFixture) install(test *testing.T, server *Server) {
	test.Helper()
	server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		if !strings.Contains(request.URL.Path, "/artifact/") && request.Header.Get("Authorization") != seedanceFixtureToken {
			return videoShell(&videoShellResponse{status: 401, payload: `{"error":{"code":"AuthenticationError","message":"missing api key"}}`}), nil
		}
		switch {
		case request.Method == "POST" && strings.HasSuffix(request.URL.Path, "/contents/generations/tasks"):
			fixture.creates++
			var body map[string]any
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				return videoShell(&videoShellResponse{status: 400, payload: `{"error":{"code":"InvalidParameter","message":"bad body"}}`}), nil
			}
			fixture.lastBody = body
			if fixture.createFailure != nil {
				return videoShell(fixture.createFailure), nil
			}
			if fixture.createMissingID {
				return videoShell(&videoShellResponse{status: 200, payload: `{}`}), nil
			}
			id := fmt.Sprintf("ark-task-%d", fixture.creates)
			if _, ok := fixture.states[id]; !ok {
				fixture.states[id] = []videoQueryResult{
					{State: "queued"},
					{State: "running"},
					{State: "succeeded", URL: "https://8.8.8.8/ark/artifact/" + id, UsageTokens: int64Ptr(4321)},
				}
			}
			return videoShell(&videoShellResponse{status: 200, payload: `{"id":"` + id + `"}`}), nil
		case request.Method == "GET" && strings.Contains(request.URL.Path, "/contents/generations/tasks/"):
			fixture.queries++
			fixture.lastQueryPath = request.URL.Path
			id := request.URL.Path[strings.LastIndex(request.URL.Path, "/")+1:]
			if fixture.expiredTasks[id] {
				return videoShell(&videoShellResponse{status: 200, payload: `{"status":"expired"}`}), nil
			}
			states := fixture.states[id]
			if len(states) == 0 {
				return videoShell(&videoShellResponse{status: 200, payload: `{"status":"queued"}`}), nil
			}
			answer := states[0]
			fixture.states[id] = states[1:]
			return videoShell(&videoShellResponse{status: 200, payload: seedanceQueryJSON(answer, fixture.completionOnly)}), nil
		case request.Method == "GET" && strings.Contains(request.URL.Path, "/artifact/"):
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"video/mp4"}}, Body: io.NopCloser(strings.NewReader(seedanceArtifactBody))}, nil
		}
		return videoShell(&videoShellResponse{status: 404, payload: `{"error":{"code":"NotFound","message":"unknown route"}}`}), nil
	})
}

// newSeedanceConsole prepares one isolated current-schema installation whose first
// upstream speaks the Seedance protocol and whose granted video model uses the
// fixed remote model.
func newSeedanceConsole(test *testing.T) (*videoConsole, *seedanceFixture) {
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
	value := &videoConsole{store: store, alias: "seedance-model", clock: time.Now().UTC(), directory: directory, keyFile: keyFile, password: password}
	server := New(store, Config{Authority: "127.0.0.1:5544", Clock: func() time.Time { return value.clock }})
	fixture := newSeedanceFixture()
	fixture.install(test, server)
	admin := &consoleClient{test: test, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("admin login", status)
	}
	value.server = server
	value.admin = admin
	if status, body := admin.call("POST", "upstreams", map[string]any{"name": "controlled seedance upstream", "url": "https://8.8.8.8/ark", "token": strings.TrimPrefix(seedanceFixtureToken, "Bearer "), "enabled": true, "provider": "seedance"}, ""); status != 201 {
		test.Fatal("seedance upstream", status, body)
	}
	if status, _ := admin.call("POST", "tenants", map[string]any{"name": "Seedance tenant"}, ""); status != 201 {
		test.Fatal("tenant", status)
	}
	status, listed := admin.call("GET", "tenants", nil, "")
	if status != 200 {
		test.Fatal("tenant list", status)
	}
	if items, ok := listed["items"].([]any); ok && len(items) > 0 {
		value.tenant = items[0].(map[string]any)["id"].(string)
	}
	if status, body := admin.call("POST", "models", map[string]any{"alias": value.alias, "kind": "video", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": seedanceModel, "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 201 {
		test.Fatal("seedance model", status, body)
	}
	if status, _ := admin.call("PUT", "models/"+value.alias+"/tenant-grants", map[string]any{"tenants": []string{value.tenant}}, ""); status != 200 {
		test.Fatal("seedance grant", status)
	}
	return value, fixture
}

func TestVideoSeedanceTextAndFirstFrameJourney(test *testing.T) {
	test.Parallel()
	value, fixture := newSeedanceConsole(test)
	// The catalog reports the Seedance protocol and its provider.
	status, catalog := value.admin.call("GET", "catalog?tenant="+value.tenant, nil, "")
	if status != 200 {
		test.Fatal("catalog", status)
	}
	var entry map[string]any
	for _, item := range catalog["items"].([]any) {
		candidate := item.(map[string]any)
		if candidate["alias"] == value.alias {
			entry = candidate
		}
	}
	if entry == nil || entry["provider"] != "seedance" || entry["protocol"] != "seedance.video.v2" {
		test.Fatal("seedance catalog projection", entry)
	}

	duration := 5
	audio := false
	status, created := value.submit(test, "seedance-op-1", map[string]any{"prompt": "controlled seedance prompt", "duration": duration, "resolution": "720p", "ratio": "16:9", "generate_audio": audio})
	if status != 200 {
		test.Fatal("seedance submit", status, created)
	}
	taskID := created["id"].(string)
	if created["provider"] != "seedance" || created["provider_model"] != seedanceModel || created["mode"] != "text_to_video" {
		test.Fatal("seedance task facts", created)
	}
	if fixture.creates != 1 || created["provider_task_id"] == "" {
		test.Fatal("seedance provider task", fixture.creates, created["provider_task_id"])
	}
	if fixture.lastBody["model"] != seedanceModel {
		test.Fatal("seedance create model", fixture.lastBody["model"])
	}
	if _, has := fixture.lastBody["response_format"]; has {
		test.Fatal("seedance create must not send response_format")
	}
	if fixture.lastBody["resolution"] != "720p" || fixture.lastBody["ratio"] != "16:9" || fixture.lastBody["duration"] != float64(5) || fixture.lastBody["generate_audio"] != false {
		test.Fatal("seedance create params", fixture.lastBody)
	}
	content := fixture.lastBody["content"].([]any)
	if len(content) != 1 || content[0].(map[string]any)["type"] != "text" {
		test.Fatal("text-to-video content", content)
	}

	// Duplicate submission replays the operation without a second provider call.
	status, replay := value.submit(test, "seedance-op-1", map[string]any{"prompt": "controlled seedance prompt", "duration": duration, "resolution": "720p", "ratio": "16:9", "generate_audio": audio})
	if status != 200 || replay["id"] != taskID || fixture.creates != 1 {
		test.Fatal("seedance duplicate", status, replay["id"], fixture.creates)
	}

	detail := value.waitForState(test, taskID, "succeeded")
	if detail["usage_tokens"] != float64(4321) || detail["usage_seconds"] != nil {
		test.Fatal("seedance usage tokens", detail["usage_tokens"], detail["usage_seconds"])
	}
	if detail["provider"] != "seedance" || detail["provider_state"] != "succeeded" || detail["provider_model"] != seedanceModel {
		test.Fatal("seedance detail facts", detail)
	}
	if detail["artifact_state"] != "ready" {
		test.Fatal("seedance artifact", detail["artifact_state"])
	}
	sum := sha256.Sum256([]byte(seedanceArtifactBody))
	if detail["artifact_sha256"] != hex.EncodeToString(sum[:]) {
		test.Fatal("seedance artifact digest", detail["artifact_sha256"])
	}

	// First-frame image-to-video: a stored upload validated for Seedance, then
	// submitted with an explicit role=first_frame content item.
	status, uploaded := uploadVideoImageForProvider(test, value, "png", 320, 300, "seedance")
	if status != 201 {
		test.Fatal("seedance image upload", status, uploaded)
	}
	status, firstFrame := value.submit(test, "seedance-op-2", map[string]any{"prompt": "controlled seedance first frame", "image_id": uploaded["id"], "resolution": "1080p"})
	if status != 200 {
		test.Fatal("seedance first frame submit", status, firstFrame)
	}
	if firstFrame["mode"] != "first_frame" || firstFrame["provider"] != "seedance" {
		test.Fatal("first frame task facts", firstFrame)
	}
	items := fixture.lastBody["content"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["type"] != "text" || items[1].(map[string]any)["role"] != "first_frame" {
		test.Fatal("first frame content", items)
	}
	imageItem := items[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(imageItem, "data:image/png;base64,") {
		test.Fatal("first frame data url", imageItem)
	}
	frameDetail := value.waitForState(test, firstFrame["id"].(string), "succeeded")
	if frameDetail["artifact_state"] != "ready" || frameDetail["usage_tokens"] != float64(4321) {
		test.Fatal("first frame completion", frameDetail)
	}
}

func TestVideoSeedanceExpiredAndFailureMapping(test *testing.T) {
	test.Parallel()
	value, fixture := newSeedanceConsole(test)
	status, created := value.submit(test, "seedance-expired-op", map[string]any{"prompt": "controlled expired"})
	if status != 200 {
		test.Fatal("submit", status)
	}
	taskID := created["id"].(string)
	providerID := created["provider_task_id"].(string)
	fixture.expiredTasks[providerID] = true
	detail := value.waitForState(test, taskID, "failed")
	if detail["provider_state"] != "expired" || detail["error_code"] != "provider_task_expired" {
		test.Fatal("expired mapping", detail["provider_state"], detail["error_code"])
	}
	// Terminal: the due set no longer polls it.
	before := fixture.queries
	value.advancePolls(test, 2)
	if fixture.queries != before {
		test.Fatal("expired task must stop polling", before, fixture.queries)
	}

	// A provider rejection maps by code substring before any product retry.
	fixture.createFailure = &videoShellResponse{status: 403, payload: `{"error":{"code":"AccessDenied","message":"model not open for this account"}}`}
	status, rejected := value.submit(test, "seedance-denied-op", map[string]any{"prompt": "controlled denied"})
	if status != 200 {
		test.Fatal("denied submit", status)
	}
	if rejected["state"] != "failed" || rejected["error_code"] != "provider_model_unavailable" {
		test.Fatal("access denied mapping", rejected["state"], rejected["error_code"])
	}

	fixture.createFailure = &videoShellResponse{status: 422, payload: `{"error":{"code":"ContentRiskDetected","message":"sensitive content"}}`}
	status, risk := value.submit(test, "seedance-risk-op", map[string]any{"prompt": "controlled risky"})
	if status != 200 {
		test.Fatal("risk submit", status)
	}
	if risk["state"] != "failed" || risk["error_code"] != "video_content_rejected" {
		test.Fatal("content mapping", risk["state"], risk["error_code"])
	}
}

func TestVideoTaskProviderBindingSurvivesUpstreamEdit(test *testing.T) {
	test.Parallel()
	value, fixture := newSeedanceConsole(test)
	status, created := value.submit(test, "binding-op", map[string]any{"prompt": "controlled binding"})
	if status != 200 {
		test.Fatal("binding submit", status)
	}
	taskID := created["id"].(string)
	status, upstream := value.admin.call("GET", "upstreams/1", nil, "")
	if status != 200 {
		test.Fatal("upstream read", status)
	}
	// The operator switches the upstream protocol after the task was created.
	status, _ = value.admin.call("PATCH", "upstreams/1", map[string]any{
		"name": "controlled seedance upstream", "url": "https://8.8.8.8/ark", "token": "", "enabled": true,
		"provider": "minimax", "expected_revision": upstream["revision"],
	}, "")
	if status != 200 {
		test.Fatal("upstream provider edit", status)
	}
	detail := value.waitForState(test, taskID, "succeeded")
	if detail["provider"] != "seedance" || detail["provider_state"] != "succeeded" {
		test.Fatal("task keeps its submit-time provider", detail["provider"])
	}
	if !strings.Contains(fixture.lastQueryPath, "/contents/generations/tasks/") {
		test.Fatal("polling must use the task-bound protocol", fixture.lastQueryPath)
	}
}

// TestVideoProviderRuleOwner pins the single policy owner of the per-candidate
// provider rule and the route agreement rule (architecture review round 3:
// business_rule_ownership). The model editor, the service import and the
// submit path call these functions instead of restating the comparison.
func TestVideoProviderRuleOwner(test *testing.T) {
	test.Parallel()
	cases := []struct {
		provider string
		model    string
		want     string
	}{
		{videoProviderMinimax, "MiniMax-Hailuo-02", ""},
		{videoProviderSeedance, seedanceModel, ""},
		{videoProviderSeedance, "doubao-seedance-1-0-pro", "invalid_seedance_model"},
		{"runway", seedanceModel, "invalid_video_provider"},
		{"", seedanceModel, "invalid_video_provider"},
	}
	for _, value := range cases {
		if got := videoCandidateCode(value.provider, value.model); got != value.want {
			test.Fatal("candidate rule", value.provider, value.model, got, value.want)
		}
	}
	mixed := []videoCandidateRow{
		{upstreamID: 1, remoteModel: seedanceModel, provider: videoProviderSeedance},
		{upstreamID: 2, remoteModel: "MiniMax-Hailuo-02", provider: videoProviderMinimax},
	}
	if route, code := videoRouteFor(mixed); code != "mixed_video_providers" {
		test.Fatal("mixed route", route, code)
	}
	if route, code := videoRouteFor(nil); code != "route_candidate_required" {
		test.Fatal("empty route", route, code)
	}
	route, code := videoRouteFor([]videoCandidateRow{{upstreamID: 7, remoteModel: seedanceModel, provider: videoProviderSeedance}})
	if code != "" || route.upstreamID != 7 || route.remoteModel != seedanceModel || route.provider != videoProviderSeedance {
		test.Fatal("resolved route", route, code)
	}
	if provider := videoCatalogProviderOf(mixed); provider != "" {
		test.Fatal("mixed catalog projection", provider)
	}
	if provider := videoCatalogProviderOf([]videoCandidateRow{{upstreamID: 3, remoteModel: seedanceModel, provider: videoProviderSeedance}}); provider != videoProviderSeedance {
		test.Fatal("catalog projection", provider)
	}
	// The write-time gate asks the configuration question, not the usable-set
	// question: it applies the same per-candidate and provider-agreement rules
	// without any availability facts, so it cannot accept a configuration whose
	// usable subset submission would refuse as mixed.
	configuredMixed := []videoConfiguredCandidate{
		{remoteModel: seedanceModel, provider: videoProviderSeedance},
		{remoteModel: "MiniMax-Hailuo-02", provider: videoProviderMinimax},
	}
	if code := videoConfiguredRouteCode(configuredMixed); code != "mixed_video_providers" {
		test.Fatal("mixed configured route", code)
	}
	if code := videoConfiguredRouteCode([]videoConfiguredCandidate{{remoteModel: "doubao-seedance-1-0-pro", provider: videoProviderSeedance}}); code != "invalid_seedance_model" {
		test.Fatal("misconfigured seedance route", code)
	}
	if code := videoConfiguredRouteCode(nil); code != "route_candidate_required" {
		test.Fatal("empty configured route", code)
	}
	configuredSingle := []videoConfiguredCandidate{{remoteModel: seedanceModel, provider: videoProviderSeedance}}
	if code := videoConfiguredRouteCode(configuredSingle); code != "" {
		test.Fatal("valid configured route", code)
	}
	if _, code := videoRouteFor([]videoCandidateRow{{upstreamID: 7, remoteModel: seedanceModel, provider: videoProviderSeedance}}); code != "" {
		test.Fatal("usable route disagrees with configured route", code)
	}
}

func TestVideoProviderConfigurationAndFeasibility(test *testing.T) {
	test.Parallel()
	value, _ := newSeedanceConsole(test)
	if status, _ := value.admin.call("POST", "upstreams", map[string]any{"name": "minimax upstream", "url": "https://8.8.8.9/v1", "token": "second-token", "enabled": true, "provider": "minimax"}, ""); status != 201 {
		test.Fatal("second upstream", status)
	}
	// Mixed providers on one alias are refused at write time.
	status, body := value.admin.call("POST", "models", map[string]any{"alias": "mixed-video", "kind": "video", "enabled": true, "candidates": []map[string]any{
		{"upstream_id": 1, "remote_model": seedanceModel, "enabled": true, "priority": 0, "weight": 1},
		{"upstream_id": 2, "remote_model": "MiniMax-H3-Controlled", "enabled": true, "priority": 1, "weight": 1},
	}}, "")
	if status != 400 || body["error"].(map[string]any)["code"] != "mixed_video_providers" {
		test.Fatal("mixed providers", status, body)
	}
	// The write-time gate validates the configuration being stored, so a
	// disabled second-provider candidate is still refused: usable-set facts
	// (enabled flags, upstream state, credentials) never turn a mixed
	// configuration into a unary one at write time.
	status, body = value.admin.call("POST", "models", map[string]any{"alias": "mixed-disabled-video", "kind": "video", "enabled": true, "candidates": []map[string]any{
		{"upstream_id": 1, "remote_model": seedanceModel, "enabled": true, "priority": 0, "weight": 1},
		{"upstream_id": 2, "remote_model": "MiniMax-H3-Controlled", "enabled": false, "priority": 1, "weight": 1},
	}}, "")
	if status != 400 || body["error"].(map[string]any)["code"] != "mixed_video_providers" {
		test.Fatal("mixed disabled provider", status, body)
	}
	// Seedance candidates must use the fixed model and cannot be rewritten.
	status, body = value.admin.call("POST", "models", map[string]any{"alias": "wrong-seedance", "kind": "video", "enabled": true, "candidates": []map[string]any{
		{"upstream_id": 1, "remote_model": "doubao-seedance-1-0-pro", "enabled": true, "priority": 0, "weight": 1},
	}}, "")
	if status != 400 || body["error"].(map[string]any)["code"] != "invalid_seedance_model" {
		test.Fatal("wrong seedance model", status, body)
	}
	// An unsupported provider declaration is rejected rather than guessed.
	if status, body := value.admin.call("POST", "upstreams", map[string]any{"name": "bogus provider", "url": "https://8.8.8.10/v1", "token": "third-token", "enabled": true, "provider": "runway"}, ""); status != 400 || body["error"].(map[string]any)["code"] != "invalid_video_provider" {
		test.Fatal("invalid provider", status, body)
	}
	// Zero-candidate video models stay writable (existing behavior) and the
	// submit path reports the existing route_candidate_required code.
	if status, body := value.admin.call("POST", "models", map[string]any{"alias": "empty-video", "kind": "video", "enabled": true, "candidates": []map[string]any{}}, ""); status != 201 {
		test.Fatal("empty video model", status, body)
	}
	if status, _ := value.admin.call("PUT", "models/empty-video/tenant-grants", map[string]any{"tenants": []string{value.tenant}}, ""); status != 200 {
		test.Fatal("empty video grant", status)
	}
	if status, body := value.admin.call("POST", "video-tasks?tenant="+value.tenant, map[string]any{"alias": "empty-video", "prompt": "x"}, "no-candidate"); status != 400 || body["error"].(map[string]any)["code"] != "route_candidate_required" {
		test.Fatal("no candidate submit", status, body)
	}
}

func TestVideoSeedanceImageBoundsAndProviderScopedUpload(test *testing.T) {
	test.Parallel()
	value, _ := newSeedanceConsole(test)
	// A huge but ratio-legal first frame is valid for Seedance (6000px bound)
	// and rejected for MiniMax (5760px bound): the provider scopes upload.
	status, uploaded := uploadVideoImageForProvider(test, value, "png", 5800, 2400, "seedance")
	if status != 201 {
		test.Fatal("seedance large upload", status, uploaded)
	}
	if uploaded["width"] != float64(5800) || uploaded["height"] != float64(2400) {
		test.Fatal("uploaded dimensions", uploaded)
	}
	status, rejected := uploadVideoImageForProvider(test, value, "png", 5800, 2400, "minimax")
	if status != 400 || rejected["error"].(map[string]any)["code"] != "image_dimensions_invalid" {
		test.Fatal("minimax bound must reject the same image", status, rejected)
	}
	// Pure policy: submission re-checks the stored image against the final
	// provider, not the provider selected at upload time (R4).
	record := &videoImageRecord{tenantID: "t", bytes: 1000, format: "png", width: 5800, height: 2400}
	input := VideoTaskInput{Alias: "video", Prompt: "p", ImageID: "img"}
	if code := validateVideoInput(input, record, "seedance"); code != "" {
		test.Fatal("seedance stored image must stay valid", code)
	}
	if code := validateVideoInput(input, record, "minimax"); code != "image_dimensions_invalid" {
		test.Fatal("minimax submission must reject the large image", code)
	}
	record.width, record.height = 1000, 3000
	if code := validateVideoInput(input, record, "seedance"); code != "image_ratio_invalid" {
		test.Fatal("ratio bound", code)
	}
}

func TestVideoSchemaSixRequiresProviderUpgrade(test *testing.T) {
	test.Parallel()
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		test.Fatal(err)
	}
	password, err := initSchemaAt(location, 6)
	if err != nil {
		test.Fatal("schema6 fixture", err)
	}
	store, err := OpenAt(location)
	if err != nil {
		test.Fatal(err)
	}
	server := New(store, Config{Authority: "127.0.0.1:5544"})
	admin := &consoleClient{test: test, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("login", status)
	}
	// Chat/embeddings keep serving on schema 6; video waits for the explicit
	// upgrade (AC-9.1).
	if status, body := admin.call("POST", "upstreams", map[string]any{"name": "schema6 seedance", "url": "https://8.8.8.8/ark", "token": "x", "enabled": true, "provider": "seedance"}, ""); status != 410 || body["error"].(map[string]any)["code"] != "storage_schema_required" {
		test.Fatal("seedance declaration on schema 6", status, body)
	}
	if status, _ := admin.call("POST", "upstreams", map[string]any{"name": "schema6 minimax", "url": "https://8.8.8.8/v1", "token": "x", "enabled": true}, ""); status != 201 {
		test.Fatal("legacy minimax upstream on schema 6", status)
	}
	if status, _ := admin.call("POST", "models", map[string]any{"alias": "v6", "kind": "video", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "m", "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 400 {
		test.Fatal("schema 6 video model must stay gated", status)
	}
	if status, body := admin.call("GET", "video-tasks", nil, ""); status != 410 || body["error"].(map[string]any)["code"] != "storage_schema_required" {
		test.Fatal("schema 6 video API gate", status, body)
	}
	// The explicit upgrade adds the provider columns and defaults legacy rows
	// to MiniMax.
	if err := store.Close(); err != nil {
		test.Fatal(err)
	}
	result, err := UpgradeConsoleAt(location, filepath.Join(root, "upgrade.tar"))
	if err != nil || result.FromSchema != 6 || result.Schema != currentSchema {
		test.Fatal("schema 6 to 9 upgrade", result, err)
	}
	upgraded, err := OpenAt(location)
	if err != nil {
		test.Fatal("upgraded open", err)
	}
	defer upgraded.Close()
	var provider string
	if err := upgraded.DB.QueryRow("SELECT provider FROM upstream WHERE name='schema6 minimax'").Scan(&provider); err != nil || provider != "minimax" {
		test.Fatal("legacy upstream default after upgrade", provider, err)
	}
}

func TestVideoSeedanceCreateUnknownAndProviderInputContract(test *testing.T) {
	test.Parallel()
	value, fixture := newSeedanceConsole(test)
	fixture.createMissingID = true
	status, created := value.submit(test, "seedance-unknown-op", map[string]any{"prompt": "controlled seedance unknown"})
	if status != 200 || created["state"] != "create_unknown" || created["provider_task_id"] != "" {
		test.Fatal("missing id must be create_unknown, not failed", status, created)
	}
	if created["error_code"] != "" {
		test.Fatal("create_unknown must not carry a fabricated provider error", created["error_code"])
	}

	// Provider-scoped input contract: MiniMax keeps 7000 code points, Seedance
	// accepts the transport-safe 12000 but refuses beyond it.
	long := strings.Repeat("a", 7001)
	if code := validateVideoInput(VideoTaskInput{Alias: "v", Prompt: long}, nil, "seedance"); code != "" {
		test.Fatal("seedance accepts 7001 code points", code)
	}
	if code := validateVideoInput(VideoTaskInput{Alias: "v", Prompt: long}, nil, "minimax"); code != "invalid_prompt" {
		test.Fatal("minimax keeps its 7000 limit", code)
	}
	if code := validateVideoInput(VideoTaskInput{Alias: "v", Prompt: strings.Repeat("a", 12001)}, nil, "seedance"); code != "invalid_prompt" {
		test.Fatal("seedance transport cap", code)
	}
	if code := validateVideoInput(VideoTaskInput{Alias: "v", Prompt: "p", Resolution: "768P"}, nil, "seedance"); code != "invalid_resolution" {
		test.Fatal("seedance must not accept 768P", code)
	}
	if code := validateVideoInput(VideoTaskInput{Alias: "v", Prompt: "p", Resolution: "4k"}, nil, "minimax"); code != "invalid_resolution" {
		test.Fatal("minimax must not accept 4k", code)
	}
	if code := validateVideoInput(VideoTaskInput{Alias: "v", Prompt: "p", Ratio: "adaptive"}, nil, "minimax"); code != "invalid_ratio" {
		test.Fatal("minimax must not accept adaptive", code)
	}
	if code := validateVideoInput(VideoTaskInput{Alias: "v", Prompt: "p", Ratio: "16:9"}, nil, "seedance"); code != "" {
		test.Fatal("seedance accepts its enum ratio", code)
	}
}

func uploadVideoImageForProvider(test *testing.T, value *videoConsole, format string, width, height int, provider string) (int, map[string]any) {
	test.Helper()
	data := solidPNG(test, width, height)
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
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/video-images?tenant="+value.tenant+"&provider="+provider, body)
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

func solidPNG(test *testing.T, width, height int) []byte {
	test.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	for x := 0; x < width; x++ {
		for y := 0; y < height; y++ {
			canvas.Set(x, y, color.RGBA{R: 200, G: 210, B: 220, A: 255})
		}
	}
	buffer := &bytes.Buffer{}
	if err := png.Encode(buffer, canvas); err != nil {
		test.Fatal(err)
	}
	return buffer.Bytes()
}

// TestVideoProviderMigrationFromSchemaEight pins the published schema 8 -> 9
// step: only the provider columns and Seedance token usage are added, legacy
// video upstreams/tasks become MiniMax, and the schema 7 stable model identity
// plus the schema 8 speech records and character usage survive untouched
// (AC-9.1, design §10 risk 1). The source is a real schema 8 installation
// with seeded rows, not a hand-built partial database.
func TestVideoProviderMigrationFromSchemaEight(test *testing.T) {
	test.Parallel()
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		test.Fatal(err)
	}
	if _, err := initSchemaAt(location, 8); err != nil {
		test.Fatal("schema8 fixture", err)
	}
	seeded, err := OpenAt(location)
	if err != nil {
		test.Fatal("schema8 open", err)
	}
	if seeded.Schema != 8 {
		test.Fatal("fixture schema", seeded.Schema)
	}
	seed := []string{
		"INSERT INTO upstream(id,name,url,token,enabled,revision,execution_revision) VALUES(1,'legacy video','https://8.8.8.8/v1',x'',1,1,1)",
		"INSERT INTO models(alias,enabled,revision,legacy_remote_model,kind) VALUES('legacy-video',1,1,NULL,'video')",
		"INSERT INTO route_candidates(alias,upstream_id,remote_model,enabled,priority,weight,execution_revision) VALUES('legacy-video',1,'controlled-video',1,0,1,1)",
		"INSERT INTO tenants(id,name,active,created) VALUES('tenant-1','Legacy',1,'2026-01-01T00:00:00Z')",
		"INSERT INTO users(id,account,salt,hash,platform,active) VALUES('user-1','legacy@example.test',x'00',x'00',0,1)",
		"INSERT INTO video_tasks(id,tenant_id,created_by,alias,upstream_id,provider_model,mode,prompt,params,operation,provider_task_id,state,error_code,provider_state,provider_message,artifact_state,artifact_sha256,usage_seconds,query_expired,last_poll_error,created_at,state_changed_at,updated_at) VALUES('task-legacy','tenant-1','user-1','legacy-video',1,'controlled-video','text_to_video','controlled prompt','{}','op-1','provider-task-1','succeeded','','succeeded','','none','',6,0,'','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z','2026-01-01T00:00:00Z')",
		"INSERT INTO requests(id,time,stream,state,error_code,usage_unit,usage_characters) VALUES('req-speech','2026-01-01T00:00:00Z',0,'succeeded','','characters',16)",
		"INSERT INTO speech_syntheses(request_id,tenant_id,created_by,alias,upstream_id,voice_id,params,text_characters,usage_characters,created_at) VALUES('req-speech','tenant-1','user-1','legacy-video',1,'male-qn-qingse','{}',16,16,'2026-01-01T00:00:00Z')",
		"INSERT INTO prices(id,alias,upstream_id,effective,cost_input,cost_output,tenant_input,tenant_output,cost_characters,tenant_characters,upstream_execution,candidate_execution) VALUES('price-legacy','legacy-video',1,'2026-01-01T00:00:00Z',0,0,0,0,500000,1000000,1,1)",
	}
	for _, statement := range seed {
		if _, err := seeded.DB.Exec(statement); err != nil {
			test.Fatalf("seed %q: %v", statement, err)
		}
	}
	var identity string
	if err := seeded.DB.QueryRow("SELECT model_id FROM models WHERE alias='legacy-video'").Scan(&identity); err != nil || identity == "" {
		test.Fatal("seeded stable identity", identity, err)
	}
	seeded.Close()

	result, err := UpgradeConsoleAt(location, filepath.Join(root, "upgrade.tar"))
	if err != nil || result.Result != "migrated" || result.FromSchema != 8 || result.Schema != currentSchema {
		test.Fatal("schema 8 to 9 upgrade", result, err)
	}
	upgraded, err := OpenAt(location)
	if err != nil {
		test.Fatal("upgraded open", err)
	}
	defer upgraded.Close()
	// Legacy video upstreams and tasks take the MiniMax default; MiniMax usage
	// stays in usage_seconds and the Seedance token column stays NULL.
	var provider, taskProvider string
	var usageSeconds, usageTokens any
	var taskState string
	if err := upgraded.DB.QueryRow("SELECT provider FROM upstream WHERE id=1").Scan(&provider); err != nil || provider != "minimax" {
		test.Fatal("legacy upstream provider", provider, err)
	}
	if err := upgraded.DB.QueryRow("SELECT provider,usage_seconds,usage_tokens,state FROM video_tasks WHERE id='task-legacy'").Scan(&taskProvider, &usageSeconds, &usageTokens, &taskState); err != nil || taskProvider != "minimax" || usageSeconds != int64(6) || usageTokens != nil || taskState != "succeeded" {
		test.Fatal("legacy task binding", taskProvider, usageSeconds, usageTokens, taskState, err)
	}
	// The schema 7 identity and the schema 8 speech ledger are untouched.
	var migratedIdentity, usageUnit string
	var characters int64
	if err := upgraded.DB.QueryRow("SELECT model_id FROM models WHERE alias='legacy-video'").Scan(&migratedIdentity); err != nil || migratedIdentity != identity {
		test.Fatal("model identity changed", migratedIdentity, identity, err)
	}
	if err := upgraded.DB.QueryRow("SELECT usage_unit,usage_characters FROM requests WHERE id='req-speech'").Scan(&usageUnit, &characters); err != nil || usageUnit != "characters" || characters != 16 {
		test.Fatal("speech usage changed", usageUnit, characters, err)
	}
	var syntheses int
	var speechCharacters int64
	if err := upgraded.DB.QueryRow("SELECT count(*),max(usage_characters) FROM speech_syntheses WHERE request_id='req-speech'").Scan(&syntheses, &speechCharacters); err != nil || syntheses != 1 || speechCharacters != 16 {
		test.Fatal("speech record changed", syntheses, speechCharacters, err)
	}
	var priceCharacters int64
	if err := upgraded.DB.QueryRow("SELECT tenant_characters FROM prices WHERE id='price-legacy'").Scan(&priceCharacters); err != nil || priceCharacters != 1000000 {
		test.Fatal("character price changed", priceCharacters, err)
	}
}
