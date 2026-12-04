package relay

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// Controlled asynchronous MiniMax upstream (explicitly a test fixture, not a
// real supplier integration). It implements the three documented calls so the
// product's persistence, classification and retrieval rules can be asserted
// deterministically without paid traffic.

type asyncQueryStep struct {
	status int
	body   string
}

type speechAsyncUpstream struct {
	mu sync.Mutex

	submitHits, queryHits, retrieveHits, downloadHits int
	lastSubmit                                        map[string]any

	submitStatus int
	submitBody   string
	submitErr    error

	querySteps []asyncQueryStep
	queryIndex int

	retrieveStatus int
	retrieveBody   string
	retrieveErr    error

	downloadStatus int
	downloadBody   []byte
	downloadErr    error
}

func newSpeechAsyncUpstream() *speechAsyncUpstream {
	return &speechAsyncUpstream{
		submitStatus:   200,
		submitBody:     `{"base_resp":{"status_code":0,"status_msg":"success"},"task_id":"remote-task-1","trace_id":"async-trace"}`,
		retrieveStatus: 200,
		retrieveBody:   `{"base_resp":{"status_code":0,"status_msg":"success"},"file":{"download_url":"https://cdn.example/audio.mp3"}}`,
		downloadStatus: 200,
		downloadBody:   []byte("ID3\x04\x00\x00\x00\x00\x00\x00controlled-async-speech-mp3"),
	}
}

func (upstream *speechAsyncUpstream) pushQuery(status int, body string) {
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	upstream.querySteps = append(upstream.querySteps, asyncQueryStep{status: status, body: body})
}

func (upstream *speechAsyncUpstream) counts() (submit, query, retrieve, download int) {
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	return upstream.submitHits, upstream.queryHits, upstream.retrieveHits, upstream.downloadHits
}

func speechAsyncResponse(status int, body string, contentType string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(strings.NewReader(body))}
}

func (upstream *speechAsyncUpstream) RoundTrip(request *http.Request) (*http.Response, error) {
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	switch {
	case request.URL.Path == "/v1/get_voice":
		return speechResponse(200, `{"base_resp":{"status_code":0},"system_voice":[{"voice_id":"male-qn-qingse","voice_name":"青涩青年音色"}]}`), nil
	case request.URL.Path == "/v1/t2a_async_v2" && request.Method == http.MethodPost:
		upstream.submitHits++
		data, _ := io.ReadAll(io.LimitReader(request.Body, 1<<20))
		payload := map[string]any{}
		_ = json.Unmarshal(data, &payload)
		upstream.lastSubmit = payload
		if upstream.submitErr != nil {
			return nil, upstream.submitErr
		}
		return speechAsyncResponse(upstream.submitStatus, upstream.submitBody, "application/json"), nil
	case request.URL.Path == "/v1/query/t2a_async_query_v2":
		upstream.queryHits++
		body := `{"base_resp":{"status_code":0,"status_msg":"success"},"status":"Processing"}`
		status := 200
		if len(upstream.querySteps) > 0 {
			index := upstream.queryIndex
			if index >= len(upstream.querySteps) {
				index = len(upstream.querySteps) - 1
			}
			step := upstream.querySteps[index]
			body, status = step.body, step.status
			upstream.queryIndex++
		}
		return speechAsyncResponse(status, body, "application/json"), nil
	case request.URL.Path == "/v1/files/retrieve_content":
		upstream.retrieveHits++
		if upstream.retrieveErr != nil {
			return nil, upstream.retrieveErr
		}
		return speechAsyncResponse(upstream.retrieveStatus, upstream.retrieveBody, "application/json"), nil
	case request.URL.Host == "cdn.example" && request.URL.Path == "/audio.mp3":
		upstream.downloadHits++
		if upstream.downloadErr != nil {
			return nil, upstream.downloadErr
		}
		return &http.Response{StatusCode: upstream.downloadStatus, Header: http.Header{"Content-Type": {"audio/mpeg"}}, Body: io.NopCloser(bytes.NewReader(upstream.downloadBody))}, nil
	}
	return speechAsyncResponse(404, `{"base_resp":{"status_code":404,"status_msg":"not found"}}`, "application/json"), nil
}

type speechAsyncFixture struct {
	*speechFixture
	upstream *speechAsyncUpstream
}

func newSpeechAsyncFixture(t *testing.T) *speechAsyncFixture {
	t.Helper()
	fixture := &speechAsyncFixture{speechFixture: newSpeechFixture(t), upstream: newSpeechAsyncUpstream()}
	fixture.speechFixture.server.client.Transport = fixture.upstream
	if status, body := fixture.admin.call("PUT", "models/voice/speech-async", map[string]any{"enabled": true, "character_limit": 1000, "expected_revision": 0}, "async-profile"); status != 200 {
		t.Fatalf("async profile: %d %v", status, body)
	}
	return fixture
}

func (fixture *speechAsyncFixture) submit(operation, text string) (int, map[string]any) {
	return fixture.submitAs(fixture.tenant, fixture.keyID, fixture.admin.cookie, operation, text)
}

func (fixture *speechAsyncFixture) submitAs(tenant, keyID string, cookie *http.Cookie, operation, text string) (int, map[string]any) {
	fixture.test.Helper()
	return fixture.postAsync(fixture.admin.cookie, tenant, keyID, operation, map[string]any{
		"alias": "voice", "voice_id": "male-qn-qingse", "input_mode": "text", "text": text,
	})
}

func (fixture *speechAsyncFixture) postAsync(cookie *http.Cookie, tenant, keyID, operation string, input map[string]any) (int, map[string]any) {
	fixture.test.Helper()
	return fixture.postAsyncAs(&consoleClient{test: fixture.test, server: fixture.server, cookie: cookie, csrf: fixture.admin.csrf}, tenant, keyID, operation, input)
}

// postAsyncAs submits with an explicit console session, so permission cases can
// act as a second member whose CSRF token is bound to that session.
func (fixture *speechAsyncFixture) postAsyncAs(client *consoleClient, tenant, keyID, operation string, input map[string]any) (int, map[string]any) {
	fixture.test.Helper()
	data, _ := json.Marshal(input)
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/speech/async-syntheses?tenant="+tenant, bytes.NewReader(data))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.Header.Set("X-CSRF-Token", client.csrf)
	if keyID != "" {
		request.Header.Set("X-Console-Key-ID", keyID)
	}
	if operation != "" {
		request.Header.Set("Idempotency-Key", operation)
	}
	if client.cookie != nil {
		request.AddCookie(client.cookie)
	}
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	result := map[string]any{}
	_ = json.Unmarshal(writer.Body.Bytes(), &result)
	return writer.Code, result
}

func (fixture *speechAsyncFixture) detail(requestID string) (int, map[string]any) {
	return fixture.admin.call("GET", "speech/async-syntheses/"+requestID, nil, "")
}

func (fixture *speechAsyncFixture) taskList(query string) (int, map[string]any) {
	return fixture.admin.call("GET", "speech/async-syntheses?tenant="+fixture.tenant+query, nil, "")
}

func (fixture *speechAsyncFixture) audioRequest(cookie *http.Cookie, requestID, query string) *httptest.ResponseRecorder {
	fixture.test.Helper()
	request := httptest.NewRequest("GET", "http://127.0.0.1:5544/admin/api/speech/async-syntheses/"+requestID+"/audio"+query, nil)
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	if cookie != nil {
		request.AddCookie(cookie)
	}
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	return writer
}

// tick advances the injected clock by one cadence and runs exactly one worker
// round, the same path production serve uses.
func (fixture *speechAsyncFixture) tick() {
	fixture.test.Helper()
	fixture.advance(speechAsyncPollDefault)
	fixture.server.pollSpeechAsyncTasks(context.Background())
}

func asyncResult(result map[string]any) map[string]any {
	if nested, ok := result["data"].(map[string]any); ok {
		return nested
	}
	return result
}

func TestSpeechAsyncCharacterCountBoundaries(t *testing.T) {
	cases := []struct {
		text string
		want int64
	}{
		{"", 0},
		{"   ", 0},
		{"abc", 3},
		{"你好", 4},
		{"你好 world", 4 + 6},
		{strings.Repeat("汉", 50000), 100000},
		{strings.Repeat("汉", 50001), 100002},
		{"😀", 1},
		{"é", 2},
		{"​", 1},
	}
	for _, value := range cases {
		if got := speechAsyncCharacterCount(value.text); got != value.want {
			t.Fatalf("counted characters for %q: %d want %d", value.text, got, value.want)
		}
	}
	// The frozen limit accepts exactly the boundary and rejects one counted
	// character more; the text itself is never truncated.
	limit := int64(1000)
	if code, _ := validateSpeechAsyncInput(SpeechAsyncInput{VoiceID: "voice-1", InputMode: "text", Text: strings.Repeat("汉", 500)}, limit); code != "" {
		t.Fatalf("exact limit must be accepted: %s", code)
	}
	if code, _ := validateSpeechAsyncInput(SpeechAsyncInput{VoiceID: "voice-1", InputMode: "text", Text: strings.Repeat("汉", 500) + "a"}, limit); code != "speech_async_too_long" {
		t.Fatalf("one counted character over must be rejected: %s", code)
	}
	if code, _ := validateSpeechAsyncInput(SpeechAsyncInput{VoiceID: "voice-1", InputMode: "text", Text: "你好"}, limit); code != "" {
		t.Fatalf("Han counts two per code point: %s", code)
	}
}

func TestSpeechAsyncSubmissionLimitAndConfiguration(t *testing.T) {
	fixture := newSpeechAsyncFixture(t)

	// One counted character over the stored limit is rejected before any
	// provider contact, and the submitted text is not truncated.
	status, result := fixture.submit("limit-op", strings.Repeat("汉", 500)+"a")
	if status != 400 || speechErrorCode(result) != "speech_async_too_long" {
		t.Fatalf("over-limit submission: %d %v", status, result)
	}
	if submit, _, _, _ := fixture.upstream.counts(); submit != 0 {
		t.Fatalf("over-limit submission reached the provider: %d", submit)
	}
	// Exactly at the limit is accepted.
	status, result = fixture.submit("limit-op-2", strings.Repeat("汉", 500))
	if status != 200 || result["state"] != "queued" || result["text_characters"] != float64(1000) || result["character_limit"] != float64(1000) {
		t.Fatalf("boundary submission: %d %v", status, result)
	}
	if submit, _, _, _ := fixture.upstream.counts(); submit != 1 {
		t.Fatalf("boundary submission provider hits: %d", submit)
	}

	// Input mode is explicit this release.
	status, result = fixture.postAsync(fixture.admin.cookie, fixture.tenant, fixture.keyID, "mode-op", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "input_mode": "file", "text": "x"})
	if status != 400 || speechErrorCode(result) != "speech_async_input_mode_unsupported" {
		t.Fatalf("unsupported mode: %d %v", status, result)
	}

	// Disabling the profile removes the model from the background set and the
	// server refuses before reaching the provider.
	current := map[string]any{"enabled": false, "expected_revision": 1}
	if status, body := fixture.admin.call("PUT", "models/voice/speech-async", current, "async-disable"); status != 200 {
		t.Fatalf("disable profile: %d %v", status, body)
	}
	status, result = fixture.submit("disabled-op", "hello")
	if status != 409 || speechErrorCode(result) != "speech_async_disabled" {
		t.Fatalf("disabled profile: %d %v", status, result)
	}
	if submit, _, _, _ := fixture.upstream.counts(); submit != 1 {
		t.Fatalf("disabled profile reached the provider: %d", submit)
	}
	// Re-enable with a revision guard; a stale revision conflicts.
	if status, body := fixture.admin.call("PUT", "models/voice/speech-async", map[string]any{"enabled": true, "character_limit": 1000, "expected_revision": 2}, "async-enable"); status != 200 {
		t.Fatalf("re-enable profile: %d %v", status, body)
	}
	if status, body := fixture.admin.call("PUT", "models/voice/speech-async", map[string]any{"enabled": true, "character_limit": 1000, "expected_revision": 2}, "async-stale"); status != 409 || speechErrorCode(body) != "configuration_conflict" {
		t.Fatalf("stale profile revision: %d %v", status, body)
	}

	// The catalog carries the background capability flags for speech models.
	catalogStatus, catalog := fixture.admin.call("GET", "catalog?tenant="+fixture.tenant, nil, "")
	if catalogStatus != 200 {
		t.Fatalf("catalog: %d", catalogStatus)
	}
	items, _ := catalog["items"].([]any)
	found := false
	for _, item := range items {
		entry := item.(map[string]any)
		if entry["alias"] == "voice" {
			found = true
			if entry["async_speech_enabled"] != true || entry["async_speech_character_limit"] != float64(1000) {
				t.Fatalf("catalog async projection: %v", entry)
			}
		}
	}
	if !found {
		t.Fatal("speech model missing from catalog")
	}

	// Non-speech models cannot carry the capability rows.
	chatModel := map[string]any{"alias": "chat-model", "kind": "chat", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "chat-remote", "enabled": true, "priority": 0, "weight": 1}}}
	if createStatus, body := fixture.admin.call("POST", "models", chatModel, "chat-model"); createStatus != 201 {
		t.Fatalf("chat model: %d %v", createStatus, body)
	}
	if writeStatus, _ := fixture.admin.call("PUT", "models/chat-model/speech-async", map[string]any{"enabled": true, "character_limit": 1000, "expected_revision": 0}, "non-speech"); writeStatus != 400 {
		t.Fatalf("non-speech capability write: %d", writeStatus)
	}
}

func TestSpeechAsyncJourneyPersistsAndDownloads(t *testing.T) {
	fixture := newSpeechAsyncFixture(t)
	fixture.upstream.pushQuery(200, `{"base_resp":{"status_code":0},"status":"Processing"}`)
	fixture.upstream.pushQuery(200, `{"base_resp":{"status_code":0},"status":"Success","file_id":"file-1","trace_id":"query-trace","extra_info":{"usage_characters":7}}`)

	status, submitted := fixture.submit("journey-op", "你好世界")
	if status != 200 || submitted["state"] != "queued" || submitted["provider_task_id"] != "remote-task-1" {
		t.Fatalf("async submit: %d %v", status, submitted)
	}
	requestID := submitted["request_id"].(string)
	body := fixture.upstream.lastSubmit
	voiceSetting, _ := body["voice_setting"].(map[string]any)
	audioSetting, _ := body["audio_setting"].(map[string]any)
	if body["model"] != "speech-2.8-hd" || body["text"] != "你好世界" || voiceSetting["voice_id"] != "male-qn-qingse" || audioSetting["format"] != "mp3" {
		t.Fatalf("async submit payload: %v", body)
	}

	// The task is durable before any poll and visible in the list.
	status, listed := fixture.taskList("")
	if status != 200 || len(listed["data"].([]any)) != 1 {
		t.Fatalf("task list: %d %v", status, listed)
	}
	first := listed["data"].([]any)[0].(map[string]any)
	if first["request_id"] != requestID || first["state"] != "queued" || first["fee_status"] != "pending" || first["fee_source"] != "unknown" {
		t.Fatalf("list projection: %v", first)
	}
	if _, ok := first["provider_task_id"]; ok {
		t.Fatal("compact list must not disclose the provider task id")
	}

	fixture.tick()
	if _, detail := fixture.detail(requestID); detail["state"] != "running" {
		t.Fatalf("processing query must move to running: %v", detail)
	}
	fixture.tick()
	status, detail := fixture.detail(requestID)
	if status != 200 || detail["state"] != "succeeded" || detail["audio_state"] != "ready" || detail["usage_characters"] != float64(7) || detail["fee_source"] != "provider_receipt" || detail["fee_status"] != "confirmed" {
		t.Fatalf("completed task detail: %d %v", status, detail)
	}
	if detail["provider_task_id"] != "remote-task-1" || detail["results_fetched_at"] == nil || detail["retained_until"] == nil {
		t.Fatalf("detail facts: %v", detail)
	}
	if submit, query, retrieve, download := fixture.upstream.counts(); submit != 1 || query != 2 || retrieve != 1 || download != 1 {
		t.Fatalf("provider hits submit=%d query=%d retrieve=%d download=%d", submit, query, retrieve, download)
	}

	// The audio endpoint serves the product's own copy, with a download name.
	article := fixture.audioRequest(fixture.admin.cookie, requestID, "")
	if article.Code != 200 || article.Header().Get("Content-Type") != "audio/mpeg" || !bytes.Equal(article.Body.Bytes(), fixture.upstream.downloadBody) {
		t.Fatalf("audio endpoint: %d %v %q", article.Code, article.Header(), article.Body.String())
	}
	download := fixture.audioRequest(fixture.admin.cookie, requestID, "?download=1")
	if disposition := download.Header().Get("Content-Disposition"); !strings.Contains(disposition, "voice-") || !strings.Contains(disposition, ".mp3") {
		t.Fatalf("download disposition: %q", disposition)
	}

	// Ledger enrichment and the request detail carry the capability-owned path.
	// The confirmed character count follows the same rule as the sync path:
	// the sum of the charge entries, so the call log never shows "7 / 0".
	status, request := fixture.admin.call("GET", "workspace/requests/"+requestID, nil, "")
	if status != 200 || request["audio_path"] != "speech/async-syntheses/"+requestID+"/audio" || request["usage_unit"] != "characters" || request["audio_state"] != "ready" {
		t.Fatalf("ledger detail: %d %v", status, request)
	}
	if request["usage_characters"] != float64(7) || request["confirmed_characters"] != float64(7) {
		t.Fatalf("ledger detail characters: %v", request)
	}
	status, ledgerList := fixture.admin.call("GET", "workspace/requests?tenant="+fixture.tenant+"&page=1&page_size=25", nil, "")
	if status != 200 {
		t.Fatalf("ledger list: %d %v", status, ledgerList)
	}
	listedCharacters := any(nil)
	for _, raw := range ledgerList["items"].([]any) {
		entry := raw.(map[string]any)
		if entry["id"] == requestID {
			listedCharacters = entry["confirmed_characters"]
		}
	}
	if listedCharacters != float64(7) {
		t.Fatalf("ledger list confirmed characters: %v", listedCharacters)
	}
	// The CSV export is the same projection and must not fall back to 0.
	exportStatus, exported := fixture.admin.raw("GET", "workspace/requests/export?tenant="+fixture.tenant+"&request_id="+requestID)
	if exportStatus != 200 {
		t.Fatalf("ledger export: %d", exportStatus)
	}
	exportRows, csvErr := csv.NewReader(strings.NewReader(exported)).ReadAll()
	if csvErr != nil || len(exportRows) != 2 || exportRows[1][0] != requestID {
		t.Fatalf("ledger export rows: %v %v", csvErr, exportRows)
	}
	exportedCharacters := ""
	for index, name := range exportRows[0] {
		if name == "confirmed_characters" {
			exportedCharacters = exportRows[1][index]
		}
	}
	if exportedCharacters != "7" {
		t.Fatalf("ledger export confirmed characters: %q", exportedCharacters)
	}

	// Replaying the same operation never submits twice and returns the same
	// task; a different input under the same operation conflicts.
	replayStatus, replay := fixture.submit("journey-op", "你好世界")
	if replayStatus != 200 || replay["request_id"] != requestID {
		t.Fatalf("idempotent replay: %d %v", replayStatus, replay)
	}
	if submit, _, _, _ := fixture.upstream.counts(); submit != 1 {
		t.Fatalf("replay reached the provider: %d", submit)
	}
	conflictStatus, conflict := fixture.submit("journey-op", "不同文本")
	if conflictStatus != 409 || speechErrorCode(conflict) != "idempotency_conflict" {
		t.Fatalf("idempotency conflict: %d %v", conflictStatus, conflict)
	}

	// Retention runs from the product's own fetch time; expiry keeps the ledger.
	fixture.advance(24*time.Hour + time.Minute)
	expired := fixture.audioRequest(fixture.admin.cookie, requestID, "")
	if expired.Code != 410 || speechErrorCode(decodeBody(t, expired)) != "speech_audio_expired" {
		t.Fatalf("expired audio: %d %s", expired.Code, expired.Body.String())
	}
	if _, detail := fixture.detail(requestID); detail["audio_state"] != "expired" || detail["usage_characters"] != float64(7) || detail["state"] != "succeeded" {
		t.Fatalf("expiry must not rewrite the ledger: %v", detail)
	}
}

func decodeBody(t *testing.T, recorder *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	value := map[string]any{}
	_ = json.Unmarshal(recorder.Body.Bytes(), &value)
	return value
}

func TestSpeechAsyncSubmitUnknownNeverResubmits(t *testing.T) {
	fixture := newSpeechAsyncFixture(t)
	// Both a success without a task id and a 5xx are unknown submissions.
	fixture.upstream.submitBody = `{"base_resp":{"status_code":0,"status_msg":"success"}}`
	status, result := fixture.submit("unknown-op", "hello")
	if status != 200 || result["state"] != "submit_unknown" || result["error_code"] != "speech_async_submit_unknown" {
		t.Fatalf("unknown submission: %d %v", status, result)
	}
	requestID := result["request_id"].(string)
	// Unknown is terminal for the worker: no query and no second submit.
	fixture.tick()
	fixture.tick()
	if submit, query, _, _ := fixture.upstream.counts(); submit != 1 || query != 0 {
		t.Fatalf("unknown must not be resubmitted or queried: submit=%d query=%d", submit, query)
	}
	if _, detail := fixture.detail(requestID); detail["state"] != "submit_unknown" || detail["provider_task_id"] != "" || detail["fee_status"] != "pending" || detail["fee_source"] != "unknown" {
		t.Fatalf("unknown detail: %v", detail)
	}
	var pending, reserved int
	var requestState string
	if fixture.server.Store.DB.QueryRow("SELECT pending,fee_reserved FROM admissions WHERE request_id=?", requestID).Scan(&pending, &reserved) != nil || fixture.server.Store.DB.QueryRow("SELECT state FROM requests WHERE id=?", requestID).Scan(&requestState) != nil {
		t.Fatal("unknown settlement rows missing")
	}
	if pending != 1 || reserved != 0 || requestState != "submit_unknown" {
		t.Fatalf("unknown admission: pending=%d reserved=%d state=%q", pending, reserved, requestState)
	}
	if status, conflict := fixture.submit("unknown-op", "hello"); status != 200 || conflict["request_id"] != requestID {
		t.Fatalf("unknown replay: %d %v", status, conflict)
	}
}

func TestSpeechAsyncSubmitRejectionAndTransportFailures(t *testing.T) {
	fixture := newSpeechAsyncFixture(t)
	fixture.upstream.submitBody = `{"base_resp":{"status_code":1008,"status_msg":"insufficient balance"}}`
	status, result := fixture.submit("rejected-op", "hello")
	if status != 200 || result["state"] != "failed" || result["error_code"] != "provider_balance_insufficient" {
		t.Fatalf("business rejection: %d %v", status, result)
	}
	requestID := result["request_id"].(string)
	var pending, reserved int
	var requestState string
	if fixture.server.Store.DB.QueryRow("SELECT pending,fee_reserved FROM admissions WHERE request_id=?", requestID).Scan(&pending, &reserved) != nil || fixture.server.Store.DB.QueryRow("SELECT state FROM requests WHERE id=?", requestID).Scan(&requestState) != nil {
		t.Fatal("rejection rows missing")
	}
	if pending != 0 || reserved != 0 || requestState != "upstream_failed" {
		t.Fatalf("definite rejection must release the reservation: pending=%d reserved=%d state=%q", pending, reserved, requestState)
	}

	// A 5xx never proves the provider did not accept: unknown, fee pending.
	fixture.upstream.submitStatus = 500
	fixture.upstream.submitBody = `{"base_resp":{"status_code":500,"status_msg":"upstream failed"}}`
	status, result = fixture.submit("server-error-op", "hello")
	if status != 200 || result["state"] != "submit_unknown" {
		t.Fatalf("5xx submission: %d %v", status, result)
	}
	requestID = result["request_id"].(string)
	if fixture.server.Store.DB.QueryRow("SELECT pending,fee_reserved FROM admissions WHERE request_id=?", requestID).Scan(&pending, &reserved) != nil || pending != 1 || reserved != 0 {
		t.Fatalf("5xx admission: pending=%d reserved=%d", pending, reserved)
	}

	// A transport failure has the same honest classification.
	fixture.upstream.submitStatus = 200
	fixture.upstream.submitErr = errors.New("connection reset")
	status, result = fixture.submit("transport-op", "hello")
	if status != 200 || result["state"] != "submit_unknown" {
		t.Fatalf("transport failure: %d %v", status, result)
	}
}

func TestSpeechAsyncQueryRetriesBackoffAndFetchDeadline(t *testing.T) {
	fixture := newSpeechAsyncFixture(t)
	fixture.upstream.pushQuery(200, `{"base_resp":{"status_code":0},"status":"Processing"}`)
	fixture.upstream.pushQuery(500, `{"base_resp":{"status_code":500,"status_msg":"temporary"}}`)
	fixture.upstream.pushQuery(200, `{"base_resp":{"status_code":0},"status":"Success","file_id":"file-42","extra_info":{"usage_characters":3}}`)

	status, submitted := fixture.submit("retry-op", "hello")
	if status != 200 {
		t.Fatalf("submit: %d %v", status, submitted)
	}
	requestID := submitted["request_id"].(string)
	fixture.tick()
	if _, detail := fixture.detail(requestID); detail["state"] != "running" {
		t.Fatalf("first query: %v", detail)
	}
	fixture.tick()
	status, detail := fixture.detail(requestID)
	if status != 200 || detail["state"] != "running" || detail["last_poll_error"] == "" {
		t.Fatalf("temporary query failure must keep the last state: %v", detail)
	}
	// The backoff schedules the next attempt two cadences in the future; after
	// that window the task is due again and the success is observed and fetched.
	fixture.advance(2 * speechAsyncPollDefault)
	fixture.tick()
	status, detail = fixture.detail(requestID)
	if status != 200 || detail["state"] != "succeeded" || detail["usage_characters"] != float64(3) {
		t.Fatalf("recovery after temporary failure: %v", detail)
	}

	// A success without a file id stays fetching until the nine-hour window.
	fixture.upstream.queryIndex = 0
	fixture.upstream.querySteps = nil
	fixture.upstream.pushQuery(200, `{"base_resp":{"status_code":0},"status":"Success","extra_info":{"usage_characters":4}}`)
	status, submitted = fixture.submit("deadline-op", "hello")
	if status != 200 {
		t.Fatalf("deadline submit: %d %v", status, submitted)
	}
	deadlineID := submitted["request_id"].(string)
	fixture.tick()
	status, detail = fixture.detail(deadlineID)
	if status != 200 || detail["state"] != "fetching" || detail["fetch_deadline"] == nil {
		t.Fatalf("fetching without file id: %v", detail)
	}
	fixture.advance(speechAsyncFetchWindow + time.Minute)
	fixture.advance(speechAsyncFetchWindow + time.Minute)
	fixture.tick()
	status, detail = fixture.detail(deadlineID)
	if status != 200 || detail["state"] != "unavailable" || detail["error_code"] != "provider_result_missing" || detail["usage_characters"] != float64(4) || detail["fee_source"] != "provider_receipt" {
		t.Fatalf("deadline unavailable: %v", detail)
	}
}

func TestSpeechAsyncRetrieveRetriesThenSucceeds(t *testing.T) {
	fixture := newSpeechAsyncFixture(t)
	fixture.upstream.pushQuery(200, `{"base_resp":{"status_code":0},"status":"Success","file_id":"file-9","extra_info":{"usage_characters":2}}`)
	fixture.upstream.retrieveStatus = 500
	fixture.upstream.retrieveBody = `{"base_resp":{"status_code":500,"status_msg":"temporary"}}`
	status, submitted := fixture.submit("fetch-retry-op", "hello")
	if status != 200 {
		t.Fatalf("submit: %d %v", status, submitted)
	}
	requestID := submitted["request_id"].(string)
	fixture.tick()
	status, detail := fixture.detail(requestID)
	if status != 200 || detail["state"] != "fetching" || detail["last_poll_error"] == "" {
		t.Fatalf("failed fetch must stay fetching: %v", detail)
	}
	fixture.upstream.retrieveStatus = 200
	fixture.upstream.retrieveBody = `{"base_resp":{"status_code":0},"file":{"download_url":"https://cdn.example/audio.mp3"}}`
	fixture.advance(2 * speechAsyncPollDefault)
	fixture.tick()
	status, detail = fixture.detail(requestID)
	if status != 200 || detail["state"] != "succeeded" || detail["audio_state"] != "ready" {
		t.Fatalf("fetch retry: %v", detail)
	}
}

func TestSpeechAsyncConcurrentDuplicateSubmits(t *testing.T) {
	fixture := newSpeechAsyncFixture(t)
	type response struct {
		status int
		value  map[string]any
	}
	results := make(chan response, 2)
	var wait sync.WaitGroup
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			status, value := fixture.submit("concurrent-op", "hello")
			results <- response{status: status, value: value}
		}()
	}
	wait.Wait()
	close(results)
	ids := map[string]bool{}
	for result := range results {
		if result.status != 200 {
			t.Fatalf("concurrent submission: %d %v", result.status, result.value)
		}
		ids[result.value["request_id"].(string)] = true
	}
	if len(ids) != 1 {
		t.Fatalf("concurrent duplicate must converge on one task: %v", ids)
	}
	if submit, _, _, _ := fixture.upstream.counts(); submit != 1 {
		t.Fatalf("concurrent duplicate submitted %d times", submit)
	}
}

func TestSpeechAsyncCrossTenantAndSchemaGates(t *testing.T) {
	fixture := newSpeechAsyncFixture(t)
	fixture.upstream.pushQuery(200, `{"base_resp":{"status_code":0},"status":"Success","file_id":"file-1","extra_info":{"usage_characters":2}}`)
	status, submitted := fixture.submit("isolation-op", "hello")
	if status != 200 {
		t.Fatalf("submit: %d %v", status, submitted)
	}
	requestID := submitted["request_id"].(string)
	fixture.tick()

	status, other := fixture.admin.call("POST", "tenants", map[string]any{"name": "Other async tenant"}, "")
	if status != 201 {
		t.Fatal("other tenant", status)
	}
	otherTenant := other["id"].(string)
	status, invitation := fixture.admin.call("POST", "tenants/"+otherTenant+"/invitations", map[string]any{"account": "other-async@controlled.example", "role": "administrator"}, "")
	if status != 201 {
		t.Fatal("other invitation", status)
	}
	person := &consoleClient{test: t, server: fixture.server}
	if status, _ := person.call("POST", "invitations/accept", map[string]any{"token": invitation["acceptance_token"], "password": "controlled-password-long"}, ""); status != 200 {
		t.Fatal("accept other")
	}
	if status, _ := person.call("POST", "login", map[string]any{"account": "other-async@controlled.example", "password": "controlled-password-long"}, ""); status != 200 {
		t.Fatal("other login")
	}
	for _, path := range []string{
		"speech/async-syntheses/" + requestID + "?tenant=" + otherTenant,
		"speech/async-syntheses/" + requestID + "/audio?tenant=" + otherTenant,
	} {
		status, _ := person.call("GET", path, nil, "")
		if status != 404 {
			t.Fatalf("cross-tenant %s: %d", path, status)
		}
	}
	// A scoped list is empty rather than disclosing another tenant's task.
	if listStatus, body := person.call("GET", "speech/async-syntheses?tenant="+otherTenant, nil, ""); listStatus != 200 || len(body["data"].([]any)) != 0 {
		t.Fatalf("cross-tenant list: %d %v", listStatus, body)
	}
	if article := fixture.audioRequest(person.cookie, requestID, ""); article.Code != 404 {
		t.Fatalf("cross-tenant audio: %d", article.Code)
	}
}

func TestSpeechAsyncReconciliationAndRequestLogProjection(t *testing.T) {
	fixture := newSpeechAsyncFixture(t)
	fixture.upstream.submitBody = `{"base_resp":{"status_code":0}}`
	status, submitted := fixture.submit("reconcile-op", "hello")
	if status != 200 || submitted["state"] != "submit_unknown" {
		t.Fatalf("unknown submit: %d %v", status, submitted)
	}
	requestID := submitted["request_id"].(string)
	status, result := fixture.admin.call("POST", "speech/syntheses/"+requestID+"/reconciliation", map[string]any{"characters": 42, "reason": "provider receipt", "evidence": "controlled-invoice-1", "expected_revision": 0}, "reconcile")
	if status != 200 {
		t.Fatalf("reconciliation: %d %v", status, result)
	}
	if _, detail := fixture.detail(requestID); detail["usage_characters"] != float64(42) || detail["fee_source"] != "reconciliation" || detail["fee_status"] != "confirmed" {
		t.Fatalf("reconciled detail: %v", detail)
	}
	var reason string
	var characters int64
	if fixture.server.Store.DB.QueryRow("SELECT reason,characters FROM charge_entries WHERE request_id=?", requestID).Scan(&reason, &characters) != nil || reason != "speech_async_reconciliation" || characters != 42 {
		t.Fatalf("reconciliation charge entry: %s %d", reason, characters)
	}
	// The request log row carries the async capability projection after
	// enrichment; the same request id links the log and the task.
	status, request := fixture.admin.call("GET", "workspace/requests/"+requestID, nil, "")
	if status != 200 || request["voice_id"] != "male-qn-qingse" || request["text_characters"] != float64(5) || request["audio_path"] != "speech/async-syntheses/"+requestID+"/audio" {
		t.Fatalf("log projection: %d %v", status, request)
	}
}

func TestSpeechAsyncRestartRecoveryAndPersistence(t *testing.T) {
	fixture := newSpeechFixtureIn(t)
	fixture.server.client.Transport = newSpeechAsyncUpstream()
	if status, body := fixture.admin.call("PUT", "models/voice/speech-async", map[string]any{"enabled": true, "character_limit": 1000, "expected_revision": 0}, "restart-profile"); status != 200 {
		t.Fatalf("profile: %d %v", status, body)
	}
	var adminID string
	if fixture.server.Store.DB.QueryRow("SELECT id FROM users WHERE platform=1 LIMIT 1").Scan(&adminID) != nil {
		t.Fatal("admin identity")
	}
	principal, err := fixture.server.Store.principal(adminID)
	if err != nil {
		t.Fatal("admin principal", err)
	}
	// Commit the admission but never settle the submission: this is exactly the
	// crash window the restart rule covers.
	admission, code, status := fixture.server.admitSpeechAsyncSynthesis(principal, fixture.tenant, fixture.keyID, "restart-op", SpeechAsyncInput{Alias: "voice", VoiceID: "male-qn-qingse", InputMode: "text", Text: "hello"}, fixture.now())
	if code != "" || admission.RequestID == "" {
		t.Fatalf("admission: %d %s", status, code)
	}
	requestID := admission.RequestID
	fixture.server.Store.Close()

	store, err := Open(fixture.directory, fixture.keyFile)
	if err != nil {
		t.Fatal("reopen", err)
	}
	defer store.Close()
	var taskState, requestState, chartState string
	var pending, reserved int
	if store.DB.QueryRow("SELECT state FROM speech_async_tasks WHERE request_id=?", requestID).Scan(&taskState) != nil ||
		store.DB.QueryRow("SELECT state FROM requests WHERE id=?", requestID).Scan(&requestState) != nil ||
		store.DB.QueryRow("SELECT pending,fee_reserved FROM admissions WHERE request_id=?", requestID).Scan(&pending, &reserved) != nil {
		t.Fatal("recovered rows missing")
	}
	if taskState != "submit_unknown" || requestState != "submit_unknown" || pending != 1 || reserved != 0 {
		t.Fatalf("restart recovery: task=%q request=%q pending=%d reserved=%d", taskState, requestState, pending, reserved)
	}
	_ = chartState
}

// TestSpeechAsyncArchitectureOwnershipContract pins the ownership the
// architecture review required for the background speech capability:
//   - the catalog consumes the capability-owned offer projection and does not
//     re-encode "enabled and limit stored" itself (state_ownership);
//   - the shared reconciliation operation consumes the async capability's
//     verdict instead of embedding its terminal-state vocabulary
//     (business_rule_ownership);
//   - supplier link admissibility delegates to the operator outbound policy
//     rather than comparing against the adapter's own base URL
//     (gateway_upstream_separation).
//
// TestSpeechAsyncSupplierLinkScope pins design §7.2 and the reviewed
// candidate's exception: supplier links are HTTPS by default; cleartext HTTP is
// admitted only for the same upstream bound to the task, and that exception
// never widens to another configured private target. No request is made — this
// is a pure admission-rule boundary.
func TestSpeechAsyncSupplierLinkScope(test *testing.T) {
	policy := Policy{TestAuthority: "127.0.0.1:9000", PrivateAuthorities: []string{"private.example:9000"}}
	const bound = "http://127.0.0.1:9000/v1"
	cases := []struct {
		name     string
		link     string
		upstream string
		allowed  bool
	}{
		{"https is the default anywhere", "https://cdn.example/audio.mp3", bound, true},
		{"same bound controlled upstream over http", "http://127.0.0.1:9000/audio.mp3", bound, true},
		{"another configured private target stays refused", "http://private.example:9000/audio.mp3", bound, false},
		{"another port of the bound host stays refused", "http://127.0.0.1:9001/audio.mp3", bound, false},
		{"https upstream never admits cleartext", "http://127.0.0.1:9000/audio.mp3", "https://127.0.0.1:9000/v1", false},
		{"userinfo is refused", "http://user@127.0.0.1:9000/audio.mp3", bound, false},
		{"non-http scheme is refused", "ftp://127.0.0.1:9000/audio.mp3", bound, false},
		{"header injection is refused", "http://127.0.0.1:9000/audio.mp3\r\nX: y", bound, false},
	}
	for _, item := range cases {
		_, err := policy.SupplierLink(item.link, item.upstream)
		if (err == nil) != item.allowed {
			test.Fatalf("%s: allowed=%v err=%v", item.name, err == nil, err)
		}
	}
	// A same-host HTTP upstream the operator never admitted for cleartext
	// traffic does not become admissible through a supplier link.
	if _, err := (Policy{}).SupplierLink("http://127.0.0.1:7777/audio.mp3", "http://127.0.0.1:7777/v1"); err == nil {
		test.Fatal("unadmitted cleartext authority must be refused")
	}
}

// TestSpeechAsyncRetrieveRefusesCleartextOutsideTheBoundUpstream proves the
// verdict through the provider seam with the controlled fixture: a lookup that
// points the download at another private target is refused before any download
// request, while the lookup itself still runs.
func TestSpeechAsyncRetrieveRefusesCleartextOutsideTheBoundUpstream(test *testing.T) {
	upstream := newSpeechAsyncUpstream()
	upstream.retrieveBody = `{"base_resp":{"status_code":0},"file":{"download_url":"http://private.example:9000/audio.mp3"}}`
	provider := &minimaxSpeech{
		client:  &http.Client{Transport: upstream},
		baseURL: "http://127.0.0.1:9000/v1",
		token:   "controlled",
		policy:  Policy{TestAuthority: "127.0.0.1:9000", PrivateAuthorities: []string{"private.example:9000"}},
	}
	_, err := provider.Retrieve(context.Background(), "file-scope")
	var permanent *speechAsyncPermanent
	if !errors.As(err, &permanent) || permanent.Code != "provider_result_unavailable" {
		test.Fatalf("cleartext link outside the bound upstream must be refused: %v", err)
	}
	_, _, retrieves, downloads := upstream.counts()
	if retrieves != 1 {
		test.Fatalf("the file lookup itself must still run, retrieves=%d", retrieves)
	}
	if downloads != 0 {
		test.Fatalf("refused link must not be fetched, downloads=%d", downloads)
	}
}

func TestSpeechAsyncArchitectureOwnershipContract(test *testing.T) {
	read := func(name string) string {
		source, err := os.ReadFile(name)
		if err != nil {
			test.Fatal("read", name, err)
		}
		return string(source)
	}
	catalog := read("console_api.go")
	if !strings.Contains(catalog, "speechAsyncCatalogProjection(") {
		test.Fatal("catalog must consume the capability-owned async projection")
	}
	if strings.Contains(catalog, "profile.Enabled") {
		test.Fatal("catalog must not re-encode the async enable rule")
	}
	shared := read("speech_store.go")
	for _, state := range []string{`"submit_unknown"`, `"result_unavailable"`} {
		if strings.Contains(shared, state) {
			test.Fatal("shared reconciliation must consume the async verdict, not its state set", state)
		}
	}
	provider := read("speech_async_provider.go")
	if !strings.Contains(provider, "provider.policy.SupplierLink(downloadURL, provider.baseURL)") {
		test.Fatal("supplier link must delegate to the outbound policy with the bound upstream")
	}
	for _, marker := range []string{"loopback", "base.Host"} {
		if strings.Contains(provider, marker) {
			test.Fatal("wire adapter must not decide link reachability itself", marker)
		}
	}
	policy := read("speech_async_policy.go")
	for _, marker := range []string{".QueryRow(", ".Exec(", "database/sql", "net/http"} {
		if strings.Contains(policy, marker) {
			test.Fatal("async policy must stay free of storage and HTTP", marker)
		}
	}
}
