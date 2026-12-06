package relay

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// Controlled MiniMax speech upstream (explicitly a test fixture, not a real
// supplier integration). It implements the documented /get_voice and /t2a_v2
// shapes so the product protocol handling can be asserted deterministically.
type speechUpstream struct {
	mu         sync.Mutex
	voiceHits  int
	synthHits  int
	voiceBody  string
	voiceCode  int
	synthBody  string
	synthCode  int
	synthErr   error
	lastSynth  map[string]any
	lastVoice  map[string]any
	audioBytes []byte
	usageChars int64

	// Voice-clone fixture state (explicitly a controlled test upstream).
	cloneUploadHits    int
	cloneCreateHits    int
	cloneDeleteHits    int
	cloneFileDeletes   int
	cloneListHits      int
	cloneCode          int
	cloneBody          string
	cloneUnknown       bool
	uploadUnknown      bool
	cloneListHide      bool
	deleteVoiceUnknown bool
	deleteVoiceCode    int
	fileDeleteFail     bool
	noCloneUsage       bool
	cloneDemoURL       string
	cloneVoiceIDs      []string
	// Controlled preview-download response: status 0 means 200, a nil body
	// means the normal playable MP3 bytes and a positive length overrides the
	// declared Content-Length.
	demoStatus      int
	demoBody        []byte
	demoLength      int64
	lastClone       map[string]any
	lastFileDelete  map[string]any
	lastVoiceDelete map[string]any
	// Voice-design fixture (issue #184): an explicit controlled test upstream.
	designHits          int
	designCheckHits     int
	designDeleteHits    int
	designCode          int
	designBody          string
	designUnknown       bool
	designErr           error
	designNoTrial       bool
	designTrial         string
	designVoiceID       string
	designNoUsage       bool
	designCheckHide     bool
	designCheckCode     int
	designDeleteUnknown bool
	designDeleteCode    int
	designCheckIDs      []string
	designLastPrompt    string
	designLastPreview   string
	designLastDelete    map[string]any
}

func newSpeechUpstream() *speechUpstream {
	return &speechUpstream{
		voiceCode:  200,
		voiceBody:  `{"base_resp":{"status_code":0,"status_msg":"success"},"system_voice":[{"voice_id":"male-qn-qingse","voice_name":"青涩青年音色"},{"voice_id":"female-shaonv","voice_name":"少女音色"}]}`,
		synthCode:  200,
		audioBytes: []byte{0xff, 0xfb, 0x90, 0x64, 0x00, 0x00, 0x00, 0x00},
		usageChars: 5,
	}
}

func (upstream *speechUpstream) RoundTrip(request *http.Request) (*http.Response, error) {
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	var data []byte
	if request.Body != nil {
		data, _ = io.ReadAll(io.LimitReader(request.Body, 1<<20))
	}
	var payload map[string]any
	_ = json.Unmarshal(data, &payload)
	switch request.URL.Path {
	case "/v1/get_voice":
		if payload["voice_type"] == "voice_generation" {
			upstream.designCheckHits++
			if upstream.designCheckCode != 0 {
				return speechResponse(upstream.designCheckCode, `{"base_resp":{"status_code":1004,"status_msg":"invalid api key"}}`), nil
			}
			if upstream.designCheckHide {
				return speechResponse(200, `{"base_resp":{"status_code":0,"status_msg":"success"},"voice_generation":[]}`), nil
			}
			ids := upstream.designCheckIDs
			if len(ids) == 0 {
				ids = []string{"design-voice-1"}
			}
			voices := make([]map[string]any, 0, len(ids))
			for _, id := range ids {
				voices = append(voices, map[string]any{"voice_id": id})
			}
			body, _ := json.Marshal(map[string]any{"base_resp": map[string]any{"status_code": 0, "status_msg": "success"}, "voice_generation": voices})
			return speechResponse(200, string(body)), nil
		}
		if payload["voice_type"] == "voice_cloning" {
			upstream.cloneListHits++
			if upstream.cloneListHide {
				return speechResponse(200, `{"base_resp":{"status_code":0,"status_msg":"success"},"voice_cloning":[]}`), nil
			}
			voices := make([]map[string]any, 0, len(upstream.cloneVoiceIDs))
			for _, id := range upstream.cloneVoiceIDs {
				voices = append(voices, map[string]any{"voice_id": id, "voice_name": "cloned"})
			}
			body, _ := json.Marshal(map[string]any{"base_resp": map[string]any{"status_code": 0, "status_msg": "success"}, "voice_cloning": voices})
			return speechResponse(200, string(body)), nil
		}
		upstream.voiceHits++
		upstream.lastVoice = payload
		return speechResponse(upstream.voiceCode, upstream.voiceBody), nil
	case "/v1/files/upload":
		upstream.cloneUploadHits++
		if upstream.uploadUnknown {
			return nil, errors.New("controlled upload transport failure")
		}
		if !bytes.Contains(data, []byte("voice_clone")) {
			return speechResponse(400, `{"base_resp":{"status_code":2013,"status_msg":"purpose required"}}`), nil
		}
		return speechResponse(200, `{"base_resp":{"status_code":0,"status_msg":"success"},"file":{"file_id":9001,"bytes":16,"purpose":"voice_clone"}}`), nil
	case "/v1/voice_clone":
		upstream.cloneCreateHits++
		upstream.lastClone = payload
		if upstream.cloneUnknown {
			return nil, errors.New("controlled clone transport interrupted")
		}
		if upstream.cloneCode != 0 {
			return speechResponse(upstream.cloneCode, `{"base_resp":{"status_code":1004,"status_msg":"invalid api key"}}`), nil
		}
		if upstream.cloneBody != "" {
			return speechResponse(200, upstream.cloneBody), nil
		}
		if id, ok := payload["voice_id"].(string); ok {
			upstream.cloneVoiceIDs = append(upstream.cloneVoiceIDs, id)
		}
		demoURL := upstream.cloneDemoURL
		if demoURL == "" {
			demoURL = "https://speech.example/demo.mp3"
		}
		extra := map[string]any{}
		if !upstream.noCloneUsage {
			extra["usage_characters"] = upstream.usageChars
		}
		body, _ := json.Marshal(map[string]any{
			"base_resp":  map[string]any{"status_code": 0, "status_msg": "success"},
			"demo_audio": demoURL,
			"trace_id":   "clone-trace",
			"extra_info": extra,
		})
		return speechResponse(200, string(body)), nil
	case "/v1/delete_voice":
		if payload["voice_type"] == "voice_generation" {
			upstream.designDeleteHits++
			upstream.designLastDelete = payload
			if upstream.designDeleteUnknown {
				return nil, errors.New("controlled design delete transport interrupted")
			}
			if upstream.designDeleteCode != 0 {
				return speechResponse(upstream.designDeleteCode, `{"base_resp":{"status_code":1004,"status_msg":"invalid api key"}}`), nil
			}
			return speechResponse(200, `{"base_resp":{"status_code":0,"status_msg":"success"}}`), nil
		}
		upstream.cloneDeleteHits++
		upstream.lastVoiceDelete = payload
		if upstream.deleteVoiceUnknown {
			return nil, errors.New("controlled delete transport interrupted")
		}
		if upstream.deleteVoiceCode != 0 {
			return speechResponse(upstream.deleteVoiceCode, `{"base_resp":{"status_code":1004,"status_msg":"invalid api key"}}`), nil
		}
		return speechResponse(200, `{"base_resp":{"status_code":0,"status_msg":"success"}}`), nil
	case "/v1/files/delete":
		upstream.cloneFileDeletes++
		upstream.lastFileDelete = payload
		if _, ok := payload["file_id"].(float64); !ok {
			return speechResponse(400, `{"base_resp":{"status_code":2013,"status_msg":"file_id must be integer"}}`), nil
		}
		if upstream.fileDeleteFail {
			return speechResponse(401, `{"base_resp":{"status_code":1004,"status_msg":"invalid api key"}}`), nil
		}
		return speechResponse(200, `{"base_resp":{"status_code":0,"status_msg":"success"},"file_id":9001}`), nil
	case "/demo.mp3":
		status := upstream.demoStatus
		if status == 0 {
			status = 200
		}
		body := upstream.demoBody
		if body == nil {
			body = upstream.audioBytes
		}
		response := &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"audio/mpeg"}}, Body: io.NopCloser(bytes.NewReader(body))}
		if upstream.demoLength > 0 {
			response.ContentLength = upstream.demoLength
		}
		return response, nil
	case "/v1/voice_design":
		upstream.designHits++
		upstream.designLastPrompt, _ = payload["prompt"].(string)
		upstream.designLastPreview, _ = payload["preview_text"].(string)
		if upstream.designErr != nil {
			return nil, upstream.designErr
		}
		if upstream.designUnknown {
			return nil, errors.New("controlled design transport interrupted")
		}
		if upstream.designBody != "" {
			status := upstream.designCode
			if status == 0 {
				status = 200
			}
			return speechResponse(status, upstream.designBody), nil
		}
		if upstream.designCode != 0 {
			return speechResponse(upstream.designCode, `{"base_resp":{"status_code":1004,"status_msg":"invalid api key"}}`), nil
		}
		voiceID := upstream.designVoiceID
		if voiceID == "" {
			voiceID = "design-voice-1"
		}
		trial := upstream.designTrial
		if trial == "" && !upstream.designNoTrial {
			trial = hex.EncodeToString(wavSample(1000))
		}
		extra := map[string]any{}
		if !upstream.designNoUsage {
			extra["usage_characters"] = upstream.usageChars
		}
		body, _ := json.Marshal(map[string]any{
			"base_resp":   map[string]any{"status_code": 0, "status_msg": "success"},
			"voice_id":    voiceID,
			"trial_audio": trial,
			"trace_id":    "design-trace",
			"extra_info":  extra,
		})
		return speechResponse(200, string(body)), nil
	case "/v1/t2a_v2":
		upstream.synthHits++
		upstream.lastSynth = payload
		if upstream.synthErr != nil {
			return nil, upstream.synthErr
		}
		body := upstream.synthBody
		if body == "" {
			body = `{"base_resp":{"status_code":0,"status_msg":"success"},"data":{"audio":"` + hex.EncodeToString(upstream.audioBytes) + `","status":2},"trace_id":"controlled-trace","extra_info":{"audio_format":"mp3","usage_characters":` + formatMicro(upstream.usageChars) + `}}`
		}
		return speechResponse(upstream.synthCode, body), nil
	}
	return speechResponse(404, `{"base_resp":{"status_code":404,"status_msg":"not found"}}`), nil
}

func speechResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
}

type speechFixture struct {
	test      *testing.T
	server    *Server
	admin     *consoleClient
	tenant    string
	key       string
	keyID     string
	upstream  *speechUpstream
	clock     time.Time
	clockMu   sync.Mutex
	password  string
	directory string
	keyFile   string
}

func (fixture *speechFixture) now() time.Time {
	fixture.clockMu.Lock()
	defer fixture.clockMu.Unlock()
	return fixture.clock
}

func (fixture *speechFixture) advance(duration time.Duration) {
	fixture.clockMu.Lock()
	fixture.clock = fixture.clock.Add(duration)
	fixture.clockMu.Unlock()
}

func newSpeechFixture(t *testing.T) *speechFixture {
	t.Helper()
	store, password := consoleInstallation(t)
	return newSpeechFixtureFor(t, store, password)
}

// newSpeechFixtureIn installs and opens its own data directory so a test can
// close the store and reopen the same installation to exercise restart
// behavior (retention worker startup cleanup and database file permissions).
func newSpeechFixtureIn(t *testing.T) *speechFixture {
	t.Helper()
	root := t.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	password, err := InitConsole(directory, keyFile)
	if err != nil {
		t.Fatal("speech init", err)
	}
	store, err := Open(directory, keyFile)
	if err != nil {
		t.Fatal("speech open", err)
	}
	t.Cleanup(func() { store.Close() })
	fixture := newSpeechFixtureFor(t, store, password)
	fixture.directory, fixture.keyFile = directory, keyFile
	return fixture
}

func newSpeechFixtureFor(t *testing.T, store *Store, password string) *speechFixture {
	t.Helper()
	fixture := &speechFixture{test: t, upstream: newSpeechUpstream(), clock: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC), password: password}
	fixture.server = New(store, Config{Authority: "127.0.0.1:5544", Clock: fixture.now, Policy: Policy{Resolver: fixedResolver{[]netip.Addr{netip.MustParseAddr("8.8.8.8")}}}, SpeechCloneTempDir: t.TempDir()})
	fixture.server.client.Transport = fixture.upstream
	fixture.admin = &consoleClient{test: t, server: fixture.server}
	fixture.seed("https://speech.example/v1", "controlled-speech-token")
	return fixture
}

// seed configures the single controlled speech upstream, its speech model,
// tenant grant, key and character price through the shipped admin API.
func (fixture *speechFixture) seed(upstreamURL, token string) {
	t := fixture.test
	if status, _ := fixture.admin.call("POST", "login", map[string]any{"account": "admin", "password": fixture.password}, ""); status != 200 {
		t.Fatal("speech admin login", status)
	}
	if status, _ := fixture.admin.call("POST", "upstreams", map[string]any{"name": "Controlled MiniMax speech", "url": upstreamURL, "token": token, "enabled": true}, "speech-upstream"); status != 201 {
		t.Fatal("speech upstream", status)
	}
	model := map[string]any{"alias": "voice", "kind": "speech", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "speech-2.8-hd", "enabled": true, "priority": 0, "weight": 1}}}
	if status, _ := fixture.admin.call("POST", "models", model, "speech-model"); status != 201 {
		t.Fatal("speech model", status)
	}
	status, tenant := fixture.admin.call("POST", "tenants", map[string]any{"name": "Speech tenant"}, "")
	if status != 201 {
		t.Fatal("speech tenant", status)
	}
	fixture.tenant = tenant["id"].(string)
	if status, _ := fixture.admin.call("PUT", "models/voice/tenant-grants", map[string]any{"tenants": []string{fixture.tenant}}, "speech-grant"); status != 200 {
		t.Fatal("speech grant", status)
	}
	status, key := fixture.admin.call("POST", "tenants/"+fixture.tenant+"/keys", KeyInput{Name: "speech app", Application: "tests", Enabled: true, Models: []string{"voice"}, Revision: 1}, "speech-key")
	if status != 201 {
		t.Fatal("speech key", status)
	}
	fixture.key = key["key"].(string)
	fixture.keyID = key["id"].(string)
	prices := map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_character_rate": 500000, "tenant_character_rate": 1000000}}}
	if status, _ := fixture.admin.call("POST", "models/voice/prices", prices, "speech-price"); status != 201 {
		t.Fatal("speech price", status)
	}
}

func (fixture *speechFixture) voices(refresh bool) (int, map[string]any) {
	path := "speech/voices?tenant=" + fixture.tenant + "&alias=voice&key=" + fixture.keyID
	if refresh {
		path += "&refresh=1"
	}
	return fixture.admin.call("GET", path, nil, "")
}

func (fixture *speechFixture) synthesize(operation string, input map[string]any) (int, map[string]any) {
	fixture.test.Helper()
	return fixture.postSynthesis(fixture.tenant, fixture.keyID, fixture.admin.cookie, operation, input)
}

// postSynthesis submits as an explicit tenant/key/session so permission-denial
// cases can omit the session, use an unknown key, or act in another tenant.
func (fixture *speechFixture) postSynthesis(tenant, keyID string, cookie *http.Cookie, operation string, input map[string]any) (int, map[string]any) {
	fixture.test.Helper()
	data, _ := json.Marshal(input)
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/speech/syntheses?tenant="+tenant, bytes.NewReader(data))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.Header.Set("X-CSRF-Token", fixture.admin.csrf)
	if keyID != "" {
		request.Header.Set("X-Console-Key-ID", keyID)
	}
	if operation != "" {
		request.Header.Set("Idempotency-Key", operation)
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	var result map[string]any
	_ = json.Unmarshal(writer.Body.Bytes(), &result)
	return writer.Code, result
}

func speechErrorCode(result map[string]any) string {
	failure, ok := result["error"].(map[string]any)
	if !ok {
		return ""
	}
	code, _ := failure["code"].(string)
	return code
}

func (fixture *speechFixture) audio(requestID string, fields map[string]string) *httptest.ResponseRecorder {
	fixture.test.Helper()
	path := "http://127.0.0.1:5544/admin/api/speech/syntheses/" + requestID + "/audio?tenant=" + fixture.tenant
	for key, value := range fields {
		path += "&" + key + "=" + value
	}
	request := httptest.NewRequest("GET", path, nil)
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.AddCookie(fixture.admin.cookie)
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	return writer
}

func TestSpeechVoicesCacheAndSynthesisJourney(t *testing.T) {
	fixture := newSpeechFixture(t)
	status, voices := fixture.voices(false)
	if status != 200 || len(voices["voices"].([]any)) != 2 || voices["cached"] != false {
		t.Fatalf("voice listing: %d %v", status, voices)
	}
	if fixture.upstream.voiceHits != 1 || fixture.upstream.lastVoice["voice_type"] != "system" {
		t.Fatal("voice query contract", fixture.upstream.voiceHits, fixture.upstream.lastVoice)
	}
	status, cached := fixture.voices(false)
	if status != 200 || cached["cached"] != true || fixture.upstream.voiceHits != 1 {
		t.Fatal("voice cache not reused", status, cached, fixture.upstream.voiceHits)
	}
	status, refreshed := fixture.voices(true)
	if status != 200 || refreshed["cached"] != false || fixture.upstream.voiceHits != 2 {
		t.Fatal("refresh must bypass cache", refreshed, fixture.upstream.voiceHits)
	}

	status, result := fixture.synthesize("speech-op-1", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "你好世界", "speed": 1.2, "vol": 1, "pitch": 0})
	if status != 200 || result["state"] != "success" || result["usage_characters"] != float64(5) || result["fee_micro_usd"] != "5" || result["cost_micro_usd"] != "3" || result["audio_state"] != "ready" {
		t.Fatalf("synthesis response: %d %v", status, result)
	}
	if fixture.upstream.synthHits != 1 {
		t.Fatal("one synthesis call expected", fixture.upstream.synthHits)
	}
	payload := fixture.upstream.lastSynth
	voiceSetting := payload["voice_setting"].(map[string]any)
	audioSetting := payload["audio_setting"].(map[string]any)
	if payload["stream"] != false || payload["output_format"] != "hex" || voiceSetting["voice_id"] != "male-qn-qingse" || voiceSetting["speed"] != 1.2 || audioSetting["format"] != "mp3" || payload["model"] != "speech-2.8-hd" {
		t.Fatalf("provider payload: %v", payload)
	}
	requestID := result["request_id"].(string)
	audio := fixture.audio(requestID, nil)
	if audio.Code != 200 || audio.Header().Get("Content-Type") != "audio/mpeg" || !bytes.Equal(audio.Body.Bytes(), fixture.upstream.audioBytes) {
		t.Fatalf("audio read: %d %s %d", audio.Code, audio.Header().Get("Content-Type"), audio.Body.Len())
	}
	download := fixture.audio(requestID, map[string]string{"download": "1"})
	if !strings.Contains(download.Header().Get("Content-Disposition"), "attachment") || !strings.Contains(download.Header().Get("Content-Disposition"), ".mp3") {
		t.Fatal("download disposition", download.Header().Get("Content-Disposition"))
	}
	// Idempotent replay returns the same request and never calls the provider.
	status, replay := fixture.synthesize("speech-op-1", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "你好世界", "speed": 1.2, "vol": 1, "pitch": 0})
	if status != 200 || replay["request_id"] != requestID || fixture.upstream.synthHits != 1 {
		t.Fatal("idempotent replay", status, replay["request_id"], fixture.upstream.synthHits)
	}
	// Same operation with a different input is a conflict.
	status, _ = fixture.synthesize("speech-op-1", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "不同文本"})
	if status != 409 {
		t.Fatal("idempotency conflict", status)
	}

	// The ledger row carries the speech projection and null token columns.
	status, detail := fixture.admin.call("GET", "workspace/requests/"+requestID+"?tenant="+fixture.tenant, nil, "")
	if status != 200 || detail["usage_unit"] != "characters" || detail["voice_id"] != "male-qn-qingse" || detail["prompt_tokens"] != nil || detail["total_tokens"] != nil || detail["confirmed_characters"] != float64(5) || detail["audio_state"] != "ready" {
		t.Fatalf("ledger detail: %d %v", status, detail)
	}
	charge, _ := detail["charge_entries"].([]any)
	if len(charge) != 1 || charge[0].(map[string]any)["characters"] != float64(5) {
		t.Fatal("charge entry characters", charge)
	}
}

func TestSpeechInputValidationNeverCallsProvider(t *testing.T) {
	fixture := newSpeechFixture(t)
	long := strings.Repeat("字", speechTextLimit+1)
	for _, test := range []struct {
		name  string
		input map[string]any
		code  string
	}{
		{"blank", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "   "}, "text_required"},
		{"too long", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": long}, "text_too_long"},
		{"speed", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "hi", "speed": 3}, "invalid_speech_parameter"},
		{"volume", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "hi", "vol": 0.01}, "invalid_speech_parameter"},
		{"pitch", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "hi", "pitch": 13}, "invalid_speech_parameter"},
		{"voice", map[string]any{"alias": "voice", "voice_id": "", "text": "hi"}, "invalid_voice"},
	} {
		t.Run(test.name, func(t *testing.T) {
			status, result := fixture.synthesize("invalid-"+test.name, test.input)
			if status != 400 || result["error"].(map[string]any)["code"] != test.code {
				t.Fatalf("validation %s: %d %v", test.name, status, result)
			}
		})
	}
	if fixture.upstream.synthHits != 0 {
		t.Fatal("invalid input reached the provider", fixture.upstream.synthHits)
	}
	// The exact limit is accepted; emoji count as one code point each.
	exact := strings.Repeat("😀", speechTextLimit)
	status, result := fixture.synthesize("exact-limit", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": exact})
	if status != 200 || result["text_characters"] != float64(speechTextLimit) {
		t.Fatalf("exact limit: %d %v", status, result["text_characters"])
	}
	if fixture.upstream.synthHits != 1 {
		t.Fatal("exact limit must call once", fixture.upstream.synthHits)
	}
}

func TestSpeechFailureMatrix(t *testing.T) {
	cases := []struct {
		name   string
		setup  func(*speechUpstream)
		status int
		code   string
	}{
		{"http auth", func(upstream *speechUpstream) {
			upstream.synthCode = 401
			upstream.synthBody = `{"base_resp":{"status_code":1004,"status_msg":"invalid api key"}}`
		}, 502, "provider_auth_failed"},
		{"balance", func(upstream *speechUpstream) {
			upstream.synthBody = `{"base_resp":{"status_code":1008,"status_msg":"insufficient balance"}}`
		}, 502, "provider_balance_insufficient"},
		{"rate", func(upstream *speechUpstream) { upstream.synthCode = 429 }, 502, "provider_rate_limited"},
		{"server", func(upstream *speechUpstream) { upstream.synthCode = 503 }, 502, "provider_unavailable"},
		{"content", func(upstream *speechUpstream) {
			upstream.synthBody = `{"base_resp":{"status_code":1026,"status_msg":"sensitive"}}`
		}, 502, "provider_content_rejected"},
		{"status", func(upstream *speechUpstream) {
			upstream.synthBody = `{"base_resp":{"status_code":0},"data":{"audio":"","status":1}}`
		}, 502, "provider_audio_invalid"},
		{"bad hex", func(upstream *speechUpstream) {
			upstream.synthBody = `{"base_resp":{"status_code":0},"data":{"audio":"zzzz","status":2}}`
		}, 502, "provider_audio_invalid"},
		{"not mp3", func(upstream *speechUpstream) {
			upstream.synthBody = `{"base_resp":{"status_code":0},"data":{"audio":"00010203","status":2}}`
		}, 502, "provider_audio_invalid"},
		{"timeout", func(upstream *speechUpstream) { upstream.synthErr = context.DeadlineExceeded }, 504, "provider_timeout"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			fixture := newSpeechFixture(t)
			test.setup(fixture.upstream)
			status, result := fixture.synthesize("failure-"+test.name, map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "失败文本"})
			if status != test.status || result["error"].(map[string]any)["code"] != test.code {
				t.Fatalf("failure %s: %d %v", test.name, status, result)
			}
			requestID, _ := result["request_id"].(string)
			if requestID == "" {
				t.Fatal("failure response must carry request_id")
			}
			audio := fixture.audio(requestID, nil)
			if audio.Code == 200 || audio.Header().Get("Content-Type") == "audio/mpeg" || audio.Body.Len() == 0 {
				t.Fatal("failure must not serve audio", audio.Code, audio.Header().Get("Content-Type"))
			}
			var state, code string
			var cost int64
			if err := fixture.server.Store.DB.QueryRow("SELECT state,error_code FROM requests WHERE id=?", requestID).Scan(&state, &code); err != nil {
				t.Fatal(err)
			}
			if err := fixture.server.Store.DB.QueryRow("SELECT coalesce(sum(cost)+sum(fee),0) FROM charge_entries WHERE request_id=?", requestID).Scan(&cost); err != nil {
				t.Fatal(err)
			}
			if state == "success" || code != test.code || cost != 0 {
				t.Fatalf("failure ledger: state=%s code=%s cost=%d", state, code, cost)
			}
		})
	}
}

func TestSpeechUnknownUsageStaysPendingUntilReconciliation(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.upstream.synthBody = `{"base_resp":{"status_code":0},"data":{"audio":"` + hex.EncodeToString(fixture.upstream.audioBytes) + `","status":2},"trace_id":"controlled-trace","extra_info":{"audio_format":"mp3"}}`
	status, result := fixture.synthesize("unknown-usage", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "未知用量"})
	if status != 200 || result["usage_characters"] != nil || result["fee_micro_usd"] != nil || result["fee_status"] != "pending" {
		t.Fatalf("unknown usage: %d %v", status, result)
	}
	requestID := result["request_id"].(string)
	var pending int
	if err := fixture.server.Store.DB.QueryRow("SELECT pending FROM admissions WHERE request_id=?", requestID).Scan(&pending); err != nil || pending != 1 {
		t.Fatal("admission must stay pending", pending, err)
	}
	status, reconciled := fixture.admin.call("POST", "speech/syntheses/"+requestID+"/reconciliation", map[string]any{"characters": 4, "reason": "provider receipt", "evidence": "controlled-not-supplier", "expected_revision": 0}, "")
	if status != 200 || reconciled["revision"] != float64(1) {
		t.Fatalf("reconcile: %d %v", status, reconciled)
	}
	var fee int64
	if err := fixture.server.Store.DB.QueryRow("SELECT coalesce(sum(fee),0) FROM charge_entries WHERE request_id=?", requestID).Scan(&fee); err != nil || fee != 4 {
		t.Fatal("reconciled fee", fee, err)
	}
	var after int
	if err := fixture.server.Store.DB.QueryRow("SELECT pending FROM admissions WHERE request_id=?", requestID).Scan(&after); err != nil || after != 0 {
		t.Fatal("admission still pending", after, err)
	}
}

func TestSpeechRetentionExpiryAndTenantIsolation(t *testing.T) {
	fixture := newSpeechFixture(t)
	status, result := fixture.synthesize("retention", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "保留测试"})
	if status != 200 {
		t.Fatal("synthesis", status)
	}
	requestID := result["request_id"].(string)
	if result["retained_until"] != "2026-12-04T12:00:00Z" {
		t.Fatalf("retained_until: %v", result["retained_until"])
	}
	// A second tenant's administrator cannot read the request or its audio.
	status, other := fixture.admin.call("POST", "tenants", map[string]any{"name": "Other speech tenant"}, "")
	if status != 201 {
		t.Fatal("other tenant", status)
	}
	otherTenant := other["id"].(string)
	status, invitation := fixture.admin.call("POST", "tenants/"+otherTenant+"/invitations", map[string]any{"account": "other-speech@controlled.example", "role": "administrator"}, "")
	if status != 201 {
		t.Fatal("other invitation", status)
	}
	person := &consoleClient{test: t, server: fixture.server}
	if status, _ := person.call("POST", "invitations/accept", map[string]any{"token": invitation["acceptance_token"], "password": "controlled-password-long"}, ""); status != 200 {
		t.Fatal("accept other", status)
	}
	if status, _ := person.call("POST", "login", map[string]any{"account": "other-speech@controlled.example", "password": "controlled-password-long"}, ""); status != 200 {
		t.Fatal("other login", status)
	}
	request := httptest.NewRequest("GET", "http://127.0.0.1:5544/admin/api/speech/syntheses/"+requestID+"/audio?tenant="+otherTenant, nil)
	request.AddCookie(person.cookie)
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	if writer.Code != 404 || writer.Header().Get("Content-Type") == "audio/mpeg" {
		t.Fatal("cross-tenant audio leak", writer.Code, writer.Header().Get("Content-Type"))
	}
	// Advance the injected clock past the boundary: audio expires without the
	// worker running, while ledger facts survive.
	fixture.advance(24*time.Hour + time.Second)
	expired := fixture.audio(requestID, nil)
	if expired.Code != 410 || expired.Header().Get("Content-Type") == "audio/mpeg" {
		t.Fatalf("expired audio: %d %s", expired.Code, expired.Header().Get("Content-Type"))
	}
	var state string
	var audio []byte
	if err := fixture.server.Store.DB.QueryRow("SELECT audio_state,audio FROM speech_syntheses WHERE request_id=?", requestID).Scan(&state, &audio); err != nil || state != "expired" || audio != nil {
		t.Fatal("read-time expiry must clear bytes", state, audio, err)
	}
	var fee int64
	var requests int
	if err := fixture.server.Store.DB.QueryRow("SELECT coalesce(sum(fee),0) FROM charge_entries WHERE request_id=?", requestID).Scan(&fee); err != nil || fee != 5 {
		t.Fatal("expiry must keep the fee", fee, err)
	}
	if err := fixture.server.Store.DB.QueryRow("SELECT count(*) FROM requests WHERE id=? AND state='success'", requestID).Scan(&requests); err != nil || requests != 1 {
		t.Fatal("expiry must keep the request", requests, err)
	}
	// Cleanup is idempotent: a second pass changes no rows.
	if removed, err := expireSpeechAudio(fixture.server.Store.DB, fixture.now()); err != nil || removed != 0 {
		t.Fatal("cleanup idempotency", removed, err)
	}
}

func TestSpeechAuthorizationAndPricingGates(t *testing.T) {
	fixture := newSpeechFixture(t)
	// A chat model is rejected by the speech entry before any provider call.
	if status, _ := fixture.admin.call("POST", "models", map[string]any{"alias": "chatty", "kind": "chat", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "chat-model", "enabled": true, "priority": 0, "weight": 1}}}, "speech-chat-model"); status != 201 {
		t.Fatal("chat model", status)
	}
	if status, _ := fixture.admin.call("PUT", "models/chatty/tenant-grants", map[string]any{"tenants": []string{fixture.tenant}}, "speech-chat-grant"); status != 200 {
		t.Fatal("chat grant", status)
	}
	if status, _ := fixture.admin.call("PATCH", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID, KeyInput{Name: "speech app", Application: "tests", Enabled: true, Models: []string{"voice", "chatty"}, Revision: 1}, "speech-key-chat"); status != 200 {
		t.Fatal("key chat grant", status)
	}
	status, result := fixture.synthesize("wrong-kind", map[string]any{"alias": "chatty", "voice_id": "male-qn-qingse", "text": "hi"})
	if status != 400 || result["error"].(map[string]any)["code"] != "model_not_speech" || fixture.upstream.synthHits != 0 {
		t.Fatal("kind mismatch", status, result, fixture.upstream.synthHits)
	}
	// A speech model at the chat endpoint is still a capability mismatch.
	response := fixture.chat(fixture.key, `{"model":"voice","messages":[{"role":"user","content":"hi"}]}`)
	if response.Code != 400 || !strings.Contains(response.Body.String(), "model_not_chat") || fixture.upstream.synthHits != 0 {
		t.Fatal("speech at chat endpoint", response.Code, response.Body.String())
	}
	// Missing character price rejects before the provider.
	if status, _ := fixture.admin.call("POST", "models", map[string]any{"alias": "unpriced", "kind": "speech", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "speech-2.8-hd", "enabled": true, "priority": 0, "weight": 1}}}, "unpriced-model"); status != 201 {
		t.Fatal("unpriced model", status)
	}
	if status, _ := fixture.admin.call("PUT", "models/unpriced/tenant-grants", map[string]any{"tenants": []string{fixture.tenant}}, "unpriced-grant"); status != 200 {
		t.Fatal("unpriced grant", status)
	}
	if status, _ := fixture.admin.call("PATCH", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID, KeyInput{Name: "speech app", Application: "tests", Enabled: true, Models: []string{"voice", "chatty", "unpriced"}, Revision: 2}, "speech-key-unpriced"); status != 200 {
		t.Fatal("key unpriced grant", status)
	}
	status, result = fixture.synthesize("unpriced", map[string]any{"alias": "unpriced", "voice_id": "male-qn-qingse", "text": "hi"})
	if status != 409 || result["error"].(map[string]any)["code"] != "speech_price_required" || fixture.upstream.synthHits != 0 {
		t.Fatal("unpriced gate", status, result, fixture.upstream.synthHits)
	}
	// Token rates cannot be published for a speech model.
	if status, _ := fixture.admin.call("POST", "models/unpriced/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_input_rate": 1, "cost_output_rate": 1, "tenant_input_rate": 1, "tenant_output_rate": 1}}}, "unpriced-token-price"); status != 400 {
		t.Fatal("speech token price must be rejected", status)
	}
	// Character rates cannot be published for a token model.
	if status, _ := fixture.admin.call("POST", "models/chatty/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_character_rate": 1, "tenant_character_rate": 1}}}, "chat-char-price"); status != 400 {
		t.Fatal("token character price must be rejected", status)
	}
}

// TestSpeechPricePublishRuleIsOneOwner protects the rule the architecture
// review moved out of the console handler into speech_policy.go: publishing a
// speech price and reading a stored one share the same rate-validity check.
func TestSpeechPricePublishRuleIsOneOwner(t *testing.T) {
	rate := func(value int64) *int64 { return &value }
	first := PriceSnapshot{FeeCharacters: rate(7)}
	cases := []struct {
		name  string
		price PriceSnapshot
		code  string
	}{
		{"valid", PriceSnapshot{CostCharacters: rate(3), FeeCharacters: rate(7)}, ""},
		{"missing character rate", PriceSnapshot{FeeCharacters: rate(7)}, "invalid_prices"},
		{"token rate on speech row", PriceSnapshot{CostCharacters: rate(3), FeeCharacters: rate(7), CostIn: 1}, "invalid_prices"},
		{"tenant rate mismatch", PriceSnapshot{CostCharacters: rate(3), FeeCharacters: rate(8)}, "tenant_rates_must_match"},
		{"negative rate", PriceSnapshot{CostCharacters: rate(-1), FeeCharacters: rate(7)}, "invalid_rate"},
		{"over maximum", PriceSnapshot{CostCharacters: rate(speechCharacterRateMax + 1), FeeCharacters: rate(7)}, "invalid_rate"},
	}
	for _, test := range cases {
		if code := speechPricePublishError(test.price, first); code != test.code {
			t.Fatalf("%s: got %q want %q", test.name, code, test.code)
		}
	}
	valid := func(value int64) sql.NullInt64 { return sql.NullInt64{Int64: value, Valid: true} }
	if !speechStoredCharacterRates(valid(3), valid(7)) {
		t.Fatal("stored in-range rates must be usable")
	}
	if speechStoredCharacterRates(valid(3), sql.NullInt64{}) {
		t.Fatal("stored null rate must not be usable")
	}
	if speechStoredCharacterRates(valid(speechCharacterRateMax+1), valid(7)) {
		t.Fatal("stored out-of-range rate must not be usable")
	}
}

// TestSpeechStorageOwnershipContract pins the single owning storage module the
// architecture review required: statements against the speech tables may
// appear only in speech_store.go (runtime persistence) and speech_schema.go
// (DDL plus schema-8 contract probes); speech_accounting.go holds no SQL.
func TestSpeechStorageOwnershipContract(t *testing.T) {
	owners := map[string]bool{"speech_store.go": true, "speech_schema.go": true}
	markers := []string{"FROM speech_syntheses", "INTO speech_syntheses", "UPDATE speech_syntheses", "FROM speech_reconciliations", "INTO speech_reconciliations", "UPDATE speech_reconciliations"}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal("package directory", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || owners[name] {
			continue
		}
		source, err := os.ReadFile(name)
		if err != nil {
			t.Fatal("read", name, err)
		}
		for _, marker := range markers {
			if strings.Contains(string(source), marker) {
				t.Fatalf("speech storage statement outside the owning module: %s mentions %s", name, marker)
			}
		}
	}
	source, err := os.ReadFile("speech_accounting.go")
	if err != nil {
		t.Fatal("read speech_accounting.go", err)
	}
	for _, marker := range []string{"transaction.Exec(", "transaction.QueryRow(", "transaction.Query("} {
		if strings.Contains(string(source), marker) {
			t.Fatalf("speech accounting must not hold SQL: found %s", marker)
		}
	}
}

func (fixture *speechFixture) chat(key, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/v1/chat/completions", strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	fixture.server.ServeHTTP(response, request)
	return response
}

func TestSpeechRestartInterruptsStartedRequest(t *testing.T) {
	root := t.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	if _, err := InitConsole(directory, keyFile); err != nil {
		t.Fatal(err)
	}
	store, err := Open(directory, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	transaction, err := store.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec("INSERT INTO tenants(id,name,active,created) VALUES('t1','Tenant',1,?)", now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	encrypted, err := seal(store.Key, "controlled-token", upstreamAAD(1, "https://speech.example/v1"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec("INSERT INTO upstream(id,name,url,token,enabled,revision,execution_revision) VALUES(1,'upstream','https://speech.example/v1',?,1,1,1)", encrypted); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec("INSERT INTO models(alias,enabled,revision,kind) VALUES('voice',1,1,'speech')"); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec("INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES('k1','key',?, 'hint',1,?)", digest("secret"), now.Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if _, err := transaction.Exec("INSERT INTO key_controls(key_id,tenant_id,application,expires,revoked,revision,legacy) VALUES('k1','t1','tests',NULL,0,1,0)"); err != nil {
		t.Fatal(err)
	}
	requestID := "speech-interrupted"
	row := speechSynthesisRow{RequestID: requestID, TenantID: "t1", CreatedBy: "platform-admin", Alias: "voice", UpstreamID: 1, VoiceID: "male-qn-qingse", Params: "{}", TextCharacters: 4, AudioFormat: "mp3", CreatedAt: now.Format(time.RFC3339Nano)}
	if err := startSpeechRequest(transaction, store, Record{ID: requestID, Time: row.CreatedAt, KeyID: "k1", Alias: "voice", Model: "speech-2.8-hd"}, row, false); err != nil {
		t.Fatal(err)
	}
	price := speechPrice{ID: "p1", Upstream: 1, CostRate: 1, TenantRate: 2}
	if code, status := admitCharacterReservation(transaction, requestID, "t1", "k1", 4, price.TenantRate, now); code != "" {
		t.Fatal("admission", code, status)
	}
	if err := insertSpeechPrice(transaction, requestID, price); err != nil {
		t.Fatal(err)
	}
	if err := transaction.Commit(); err != nil {
		t.Fatal(err)
	}
	store.Close()
	reopened, err := Open(directory, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	var state, code string
	var pending, running, reserved int64
	if err := reopened.DB.QueryRow("SELECT state,error_code FROM requests WHERE id=?", requestID).Scan(&state, &code); err != nil || state != "process_interrupted" || code != "process_interrupted" {
		t.Fatal("started request must recover as interrupted", state, code, err)
	}
	if err := reopened.DB.QueryRow("SELECT pending,running,fee_reserved FROM admissions WHERE request_id=?", requestID).Scan(&pending, &running, &reserved); err != nil || pending != 0 || running != 0 || reserved != 0 {
		t.Fatal("interrupted admission must be released", pending, running, reserved, err)
	}
	var audioState string
	var characters int
	if err := reopened.DB.QueryRow("SELECT audio_state FROM speech_syntheses WHERE request_id=?", requestID).Scan(&audioState); err != nil || audioState != "none" {
		t.Fatal("interrupted request must not gain audio", audioState, err)
	}
	if err := reopened.DB.QueryRow("SELECT count(*) FROM charge_entries WHERE request_id=?", requestID).Scan(&characters); err != nil || characters != 0 {
		t.Fatal("interrupted request must not be charged", characters, err)
	}
}

func readRelaySource(test *testing.T, name string) string {
	test.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		test.Fatal("read", name, err)
	}
	return string(data)
}

// TestSpeechTransportOwnsNoSql pins the architecture review boundary: the HTTP
// adapter decodes and maps outcomes, while transaction sequencing lives in the
// lifecycle owner and request-scoped visibility in the ledger owner.
func TestSpeechTransportOwnsNoSql(t *testing.T) {
	source := readRelaySource(t, "speech_api.go")
	for _, marker := range []string{"transaction.Exec(", "transaction.QueryRow(", "transaction.Query(", "INSERT INTO ", "SELECT "} {
		if strings.Contains(source, marker) {
			t.Fatalf("speech transport must not own SQL: found %q", marker)
		}
	}
	lifecycle := readRelaySource(t, "speech_lifecycle.go")
	for _, marker := range []string{"FROM requests r JOIN key_controls", "SELECT count(*) FROM requests"} {
		if strings.Contains(lifecycle, marker) {
			t.Fatalf("request visibility SQL must stay in the ledger owner: found %q", marker)
		}
	}
	ledger := readRelaySource(t, "ledger_export.go")
	for _, marker := range []string{"func requestLedgerTenant(", "func requestLedgerVisible("} {
		if !strings.Contains(ledger, marker) {
			t.Fatalf("ledger owner must expose %q", marker)
		}
	}
}

// TestSpeechAdmissionReusesGatewayGate pins the single admission, monetary and
// idempotency owner: the admission gate, the reserved-fee rule and the
// character adapter all live in accounting.go, while the character file keeps
// only character rules and never reimplements tenant/limit checks or the
// generation_operations record.
func TestSpeechAdmissionReusesGatewayGate(t *testing.T) {
	accounting := readRelaySource(t, "accounting.go")
	for _, marker := range []string{"func admitReservation(", "func reservationFee(", "func admitCharacterReservation(", "func generationOperation(", "func claimGenerationOperation("} {
		if !strings.Contains(accounting, marker) {
			t.Fatalf("shared accounting owner must expose %q", marker)
		}
	}
	rules := readRelaySource(t, "speech_accounting.go")
	for _, marker := range []string{"limitsFor(", "usageFor(", "overLimit(", "INSERT INTO ", "generation_operations", "admitReservation(", "admitCharacterReservation(", "microReserve(", "reservationFee("} {
		if strings.Contains(rules, marker) {
			t.Fatalf("speech accounting must leave admission and fee derivation to the gateway owner: found %q", marker)
		}
	}
	store := readRelaySource(t, "speech_store.go")
	for _, marker := range []string{"FROM generation_operations", "INTO generation_operations", "UPDATE generation_operations"} {
		if strings.Contains(store, marker) {
			t.Fatalf("speech storage must not own a second idempotency record: found %q", marker)
		}
	}
}

// TestSpeechRetentionDefaultHasOneOwner pins the state-ownership boundary the
// architecture review required: New passes the configured cleanup interval
// through unchanged and the retention worker resolves the product default in
// exactly one place.
func TestSpeechRetentionDefaultHasOneOwner(t *testing.T) {
	server := readRelaySource(t, "server.go")
	if strings.Contains(server, "SpeechCleanupInterval = speechCleanupDefault") || strings.Contains(server, "SpeechCleanupInterval = speechCleanup") {
		t.Fatal("server construction must not normalize the cleanup default")
	}
	if !strings.Contains(server, "speechRetentionWorker{interval: config.SpeechCleanupInterval}") {
		t.Fatal("server construction must pass the configured cleanup interval to the worker")
	}
	worker := readRelaySource(t, "speech_worker.go")
	if !strings.Contains(worker, "return speechCleanupDefault") {
		t.Fatal("the retention worker must resolve the cleanup default")
	}
}

// TestSpeechLifecycleDelegatesAtomicOperations pins the ownership split the
// architecture review required: the application use case only orders
// authorization, the provider call and settlement, while the operation-level
// atomic storage sequence (admission, replay, settlement, reconciliation) and
// its gateway-owner reuse live in speech_store.go. A successful settlement
// still renders its response inside the settlement transaction.
func TestSpeechLifecycleDelegatesAtomicOperations(t *testing.T) {
	lifecycle := readRelaySource(t, "speech_lifecycle.go")
	for _, marker := range []string{"admitSpeechSynthesis(", "settleSpeechSynthesis("} {
		if !strings.Contains(lifecycle, marker) {
			t.Fatalf("speech lifecycle must delegate to the atomic storage operation %q", marker)
		}
	}
	for _, marker := range []string{"Store.DB.Begin()", "transaction.Exec(", "INSERT INTO ", "routedGenerate(", "request_attempts", "defer readback.Rollback()"} {
		if strings.Contains(lifecycle, marker) {
			t.Fatalf("speech lifecycle must not own transaction sequencing or SQL: found %q", marker)
		}
	}
	store := readRelaySource(t, "speech_store.go")
	// The replay projection has one owner and settlement renders its response
	// inside the settlement transaction.
	if !strings.Contains(store, "func speechReplay(") {
		t.Fatal("the replay projection must have one storage owner")
	}
	if !strings.Contains(store, "func (server *Server) settleSpeechSynthesis(") || !strings.Contains(store, "(map[string]any, error)") {
		t.Fatal("settlement must return the rendered projection")
	}
	// The atomic storage operations must reuse the gateway owners instead of
	// defining a second admission, idempotency or visibility rule.
	for _, marker := range []string{"generationOperation(", "claimGenerationOperation(", "admitCharacterReservation(", "requestLedgerVisible("} {
		if !strings.Contains(store, marker) {
			t.Fatalf("speech storage operations must reuse the gateway owner %q", marker)
		}
	}
}

// TestSpeechStreamOwnershipContract pins the streamed entry's ownership split
// the architecture review required: storage keeps one tenant-isolation read
// primitive plus the operation-level atomic settlements, the lifecycle owner
// decides the terminal outcome, the pre-dispatch re-check and the complete stop
// settlement plan, the accounting owner derives the stop charge, the policy
// owner holds the unknown-fee rule, and the memory-only input sweep never
// drives the authoritative store clock.
func TestSpeechStreamOwnershipContract(t *testing.T) {
	store := readRelaySource(t, "speech_store.go")
	for _, marker := range []string{"func speechVisibleTenant(", "func (server *Server) settleSpeechStop(", "func (server *Server) abandonSpeechStream(", "func (server *Server) loadSpeechSynthesis(", "func (server *Server) speechAdmissionRatesFor("} {
		if !strings.Contains(store, marker) {
			t.Fatalf("speech storage must keep the operation-level owner %q", marker)
		}
	}
	if count := strings.Count(store, "requestLedgerVisible(transaction"); count != 1 {
		t.Fatalf("speech storage must apply the ledger visibility rule through exactly one primitive, found %d", count)
	}
	// The stop settlement writes the use-case-decided plan; it must not read
	// rates or re-derive the stop billing rule the plan already fixed.
	stopStart := strings.Index(store, "func (server *Server) settleSpeechStop(")
	if stopStart < 0 {
		t.Fatal("speech storage must keep the stop settlement operation")
	}
	stopBody := store[stopStart:]
	if next := strings.Index(stopBody, "\nfunc "); next >= 0 {
		stopBody = stopBody[:next]
	}
	for _, marker := range []string{"speechChargeAmountsFor(", "speechAdmissionRates(", "settlement.Usage"} {
		if strings.Contains(stopBody, marker) {
			t.Fatalf("storage must not re-own the stop billing decision: found %q", marker)
		}
	}
	lifecycle := readRelaySource(t, "speech_lifecycle.go")
	for _, marker := range []string{"func (server *Server) prepareSpeechStream(", "speechStopFeePending(", "func (server *Server) speechStopSettlementFor(", "speechStopChargeFor(", "type speechStopSettlement struct"} {
		if !strings.Contains(lifecycle, marker) {
			t.Fatalf("the streamed use case must decide %q", marker)
		}
	}
	policy := readRelaySource(t, "speech_policy.go")
	if !strings.Contains(policy, "func speechStopFeePending(") {
		t.Fatal("the unknown-fee rule must live in the policy owner")
	}
	accounting := readRelaySource(t, "speech_accounting.go")
	for _, marker := range []string{"func speechStopChargeFor(", "type speechStopCharge struct"} {
		if !strings.Contains(accounting, marker) {
			t.Fatalf("the stop charge rule must live in the accounting owner: %q", marker)
		}
	}
	worker := readRelaySource(t, "speech_worker.go")
	cleanupStart := strings.Index(worker, "func (server *Server) cleanupSpeechStreams(")
	if cleanupStart < 0 {
		t.Fatal("the streamed input sweep must have one owner")
	}
	cleanupBody := worker[cleanupStart:]
	if next := strings.Index(cleanupBody, "\nfunc "); next >= 0 {
		cleanupBody = cleanupBody[:next]
	}
	// The TTL is real elapsed time: the sweep must not read the adjustable wall
	// clock or the authoritative billing clock, so a host clock change cannot
	// extend or shorten a pending input.
	if strings.Contains(cleanupBody, "advanceClock(") {
		t.Fatal("the memory-only input sweep must not advance the authoritative store clock")
	}
	for _, marker := range []string{"wallTime(", "Store.now("} {
		if strings.Contains(cleanupBody, marker) {
			t.Fatalf("the input sweep must measure the TTL on elapsed time, not %q", marker)
		}
	}
	if !strings.Contains(cleanupBody, "expired()") {
		t.Fatal("the input sweep must delegate the elapsed-time expiry to the runtime owner")
	}
	runtime := readRelaySource(t, "speech_runtime.go")
	for _, marker := range []string{"Registered time.Time", "func (runtime *speechStreamRuntime) expiredAt(", "input.Registered.Add(runtime.lifetime())", "time.Now()"} {
		if !strings.Contains(runtime, marker) {
			t.Fatalf("the input TTL must use the monotonic elapsed-time rule: missing %q", marker)
		}
	}
}

// TestSpeechRuntimeHasOneOwner pins the speech runtime state boundary: the
// retention loop and the voice cache live in one dedicated component on Server,
// not as loose fields beside unrelated capability state.
func TestSpeechRuntimeHasOneOwner(t *testing.T) {
	server := readRelaySource(t, "server.go")
	if !strings.Contains(server, "speech speechRuntime") {
		t.Fatal("server must hold one dedicated speech runtime component")
	}
	for _, marker := range []string{"\tvoiceCache ", "\tspeechRetention ", "\tvoiceCache\t", "\tspeechRetention\t"} {
		if strings.Contains(server, marker) {
			t.Fatalf("server must not expose loose speech state: found %q", marker)
		}
	}
	runtime := readRelaySource(t, "speech_runtime.go")
	// Field alignment changes when a component is added, so the assertion names
	// the owned types rather than an exact whitespace layout.
	for _, marker := range []string{"speechRetentionWorker", "speechVoiceCache", "speechAsyncPollWorker"} {
		if !strings.Contains(runtime, marker) {
			t.Fatalf("speech runtime owner must hold %q", marker)
		}
	}
}

// TestSpeechCharacterCountHasOneOwner pins the character-count rule: admission
// and validation read the policy function, and the page does not keep a private
// counting rule.
func TestSpeechCharacterCountHasOneOwner(t *testing.T) {
	policy := readRelaySource(t, "speech_policy.go")
	if !strings.Contains(policy, "func speechCharacterCount(") {
		t.Fatal("the character-count rule must live in speech_policy.go")
	}
	lifecycle := readRelaySource(t, "speech_lifecycle.go")
	store := readRelaySource(t, "speech_store.go")
	for name, source := range map[string]string{"speech_lifecycle.go": lifecycle, "speech_store.go": store} {
		if strings.Contains(source, "len([]rune(") {
			t.Fatalf("%s must use speechCharacterCount instead of an inline rune count", name)
		}
	}
	page := readRelaySource(t, "../../web/src/features/speech.tsx")
	if !strings.Contains(page, "characterCount(") || strings.Contains(page, "[...text].length") {
		t.Fatal("the speech page must use the shared characterCount helper")
	}
}

// TestSpeechGrantProjectionLivesWithPolicy pins the grant-projection owner: the
// speech set form sits beside speechAuthorizedModel, not in the keys adapter.
func TestSpeechGrantProjectionLivesWithPolicy(t *testing.T) {
	// The projection moved from the policy file to the speech storage owner when
	// admission was split into fact reads and a pure decision. The intent is
	// unchanged: the keys adapter must not own the speech grant projection.
	store := readRelaySource(t, "speech_store.go")
	if !strings.Contains(store, "func speechCallableModels(") {
		t.Fatal("the speech grant projection must live with the speech storage operations")
	}
	policy := readRelaySource(t, "speech_policy.go")
	if strings.Contains(policy, "func speechCallableModels(") || strings.Contains(policy, "database/sql") {
		t.Fatal("the speech policy must stay free of SQL and storage operations")
	}
	keys := readRelaySource(t, "console_keys.go")
	for _, marker := range []string{"callableKindModels(", "func speechCallableModels("} {
		if strings.Contains(keys, marker) {
			t.Fatalf("the keys adapter must not own the speech grant projection: found %q", marker)
		}
	}
}

// TestKindRateUnitDerivesFromCapabilities pins the one kind-capability table:
// the finance rate unit must come from kindCapabilities, not a second switch.
func TestKindRateUnitDerivesFromCapabilities(t *testing.T) {
	source := readRelaySource(t, "video_policy.go")
	start := strings.Index(source, "func kindRateUnit(")
	if start < 0 {
		t.Fatal("kindRateUnit is missing")
	}
	end := strings.Index(source[start:], "\n}")
	if end < 0 {
		t.Fatal("kindRateUnit body is malformed")
	}
	body := source[start : start+end]
	if !strings.Contains(body, `kindCapabilities(kind, "")`) {
		t.Fatal("the finance rate unit must derive from the single kind-capability table")
	}
	if strings.Contains(body, `return "micro_usd_per_million_characters"`) {
		t.Fatal("the finance rate unit must not re-declare the per-kind rule")
	}
}

// TestModelKindRebuildHasOneOwner pins the migration ownership the review
// required: one models-kind rebuild seam, one schema-8 step shared by install
// and upgrade, and a pragma decision derived from the rebuild steps.
func TestModelKindRebuildHasOneOwner(t *testing.T) {
	seam := readRelaySource(t, "model_identity_schema.go")
	for _, marker := range []string{"func rebuildModelsKind(", "func modelsRebuilt("} {
		if !strings.Contains(seam, marker) {
			t.Fatalf("model-kind rebuild owner must expose %q", marker)
		}
	}
	for _, name := range []string{"speech_schema.go", "video_schema.go"} {
		source := readRelaySource(t, name)
		for _, marker := range []string{"countModelIdentityTables(", "validateModelKinds("} {
			if strings.Contains(source, marker) {
				t.Fatalf("%s must use the shared rebuild seam: found %q", name, marker)
			}
		}
	}
	for _, name := range []string{"store.go", "upgrade.go"} {
		if !strings.Contains(readRelaySource(t, name), "applySpeechSchema(") {
			t.Fatalf("%s must call the single schema-8 step", name)
		}
	}
	upgrade := readRelaySource(t, "upgrade.go")
	if strings.Contains(upgrade, "from < target") {
		t.Fatal("foreign-key pragma must derive from the rebuild-step owner")
	}
	if !strings.Contains(upgrade, "modelsRebuilt(from, target)") {
		t.Fatal("upgrade must ask the rebuild-step owner whether foreign keys stay off")
	}
}

// TestSpeechVoiceFailureAndEmptyStates pins the AC-2 evidence the independent
// QA verified with a probe: an empty system-voice catalogue is a successful
// empty list (never a placeholder voice), while business, HTTP and malformed
// answers stay distinguishable typed failures and a failure is not cached.
func TestSpeechVoiceFailureAndEmptyStates(t *testing.T) {
	fixture := newSpeechFixture(t)

	fixture.upstream.voiceBody = `{"base_resp":{"status_code":0},"system_voice":[]}`
	status, body := fixture.voices(true)
	voices, ok := body["voices"].([]any)
	if status != 200 || !ok || len(voices) != 0 || body["fetched_at"] == "" {
		t.Fatalf("empty catalogue must stay empty without a placeholder: %d %v", status, body)
	}

	fixture.upstream.voiceBody = `{"base_resp":{"status_code":1004,"status_msg":"invalid api key"}}`
	status, body = fixture.voices(true)
	if status != 502 || speechErrorCode(body) != "provider_auth_failed" {
		t.Fatalf("voice business rejection: %d %v", status, body)
	}

	fixture.upstream.voiceCode = 500
	fixture.upstream.voiceBody = `{"base_resp":{"status_code":1000,"status_msg":"server"}}`
	status, body = fixture.voices(true)
	if status != 502 || speechErrorCode(body) != "provider_unavailable" {
		t.Fatalf("voice HTTP failure: %d %v", status, body)
	}

	fixture.upstream.voiceCode = 200
	fixture.upstream.voiceBody = `not-json`
	status, body = fixture.voices(true)
	if status != 502 || speechErrorCode(body) != "provider_voice_invalid" {
		t.Fatalf("voice malformed answer: %d %v", status, body)
	}

	// None of the failures were cached: a normal read asks the provider again.
	fixture.upstream.voiceBody = `{"base_resp":{"status_code":0},"system_voice":[{"voice_id":"male-qn-qingse","voice_name":"青涩青年音色"}]}`
	hitsBefore := fixture.upstream.voiceHits
	status, body = fixture.voices(false)
	if status != 200 || body["cached"] == true || fixture.upstream.voiceHits != hitsBefore+1 {
		t.Fatalf("failure must not be cached: %d %v hits=%d", status, body, fixture.upstream.voiceHits)
	}
}

// TestSpeechExpiredIdempotentReplay pins AC-4: replaying the same operation
// after the audio retention window returns the same request with expired audio,
// never calls the provider again and never writes a second charge.
func TestSpeechExpiredIdempotentReplay(t *testing.T) {
	fixture := newSpeechFixture(t)
	input := map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "保留测试"}
	status, result := fixture.synthesize("expired-replay", input)
	if status != 200 || result["audio_state"] != "ready" {
		t.Fatalf("synthesis: %d %v", status, result)
	}
	requestID := result["request_id"].(string)
	hits := fixture.upstream.synthHits
	fixture.advance(24*time.Hour + time.Second)

	status, replay := fixture.synthesize("expired-replay", input)
	if status != 200 || replay["request_id"] != requestID {
		t.Fatalf("expired replay must return the same request: %d %v", status, replay)
	}
	if replay["audio_state"] != "expired" {
		t.Fatalf("expired replay must not claim ready audio: %v", replay["audio_state"])
	}
	if fixture.upstream.synthHits != hits {
		t.Fatalf("expired replay reached the provider: %d -> %d", hits, fixture.upstream.synthHits)
	}
	if audio := fixture.audio(requestID, nil); audio.Code != 410 {
		t.Fatalf("expired audio: %d", audio.Code)
	}
	var charges int
	if err := fixture.server.Store.DB.QueryRow("SELECT count(*) FROM charge_entries WHERE request_id=?", requestID).Scan(&charges); err != nil || charges != 1 {
		t.Fatalf("expiry must not duplicate charges: %d %v", charges, err)
	}
}

// speechDenied asserts a rejected speech request never reached the provider and
// left no successful request or fee behind (AC-6).
func speechDenied(t *testing.T, fixture *speechFixture, status, expected int, body map[string]any, code string) {
	t.Helper()
	if status != expected || speechErrorCode(body) != code {
		t.Fatalf("denial: status=%d code=%q want %d %q body=%v", status, speechErrorCode(body), expected, code, body)
	}
	if fixture.upstream.synthHits != 0 {
		t.Fatalf("denied request reached the provider: %d", fixture.upstream.synthHits)
	}
	var successes, charges int
	if err := fixture.server.Store.DB.QueryRow("SELECT count(*) FROM requests WHERE state='success'").Scan(&successes); err != nil || successes != 0 {
		t.Fatalf("denied request recorded success: %d %v", successes, err)
	}
	if err := fixture.server.Store.DB.QueryRow("SELECT count(*) FROM charge_entries").Scan(&charges); err != nil || charges != 0 {
		t.Fatalf("denied request recorded a charge: %d %v", charges, err)
	}
}

// TestSpeechPermissionDenialMatrix pins the speech-route authorization and
// limit matrix (AC-6): no session, unknown/cross-tenant/disabled keys, a model
// not granted to the key, a paused tenant and each hard limit. Every rejection
// must leave the provider untouched and produce no success or fee.
func TestSpeechPermissionDenialMatrix(t *testing.T) {
	input := map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "权限探测"}

	t.Run("no session", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		status, body := fixture.postSynthesis(fixture.tenant, fixture.keyID, nil, "deny-no-session", input)
		speechDenied(t, fixture, status, 401, body, "unauthorized")
	})

	t.Run("unknown key", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		status, body := fixture.postSynthesis(fixture.tenant, "speech-missing-key", fixture.admin.cookie, "deny-unknown-key", input)
		speechDenied(t, fixture, status, 401, body, "unauthorized")
	})

	t.Run("cross tenant key", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		status, other := fixture.admin.call("POST", "tenants", map[string]any{"name": "Denial tenant"}, "")
		if status != 201 {
			t.Fatalf("other tenant: %d", status)
		}
		otherTenant := other["id"].(string)
		if status, _ := fixture.admin.call("PUT", "models/voice/tenant-grants", map[string]any{"tenants": []string{fixture.tenant, otherTenant}}, "deny-cross-grant"); status != 200 {
			t.Fatalf("cross tenant grant: %d", status)
		}
		status, otherKey := fixture.admin.call("POST", "tenants/"+otherTenant+"/keys", KeyInput{Name: "other key", Application: "tests", Enabled: true, Models: []string{"voice"}, Revision: 1}, "deny-other-key")
		if status != 201 {
			t.Fatalf("other key: %d", status)
		}
		status, body := fixture.postSynthesis(fixture.tenant, otherKey["id"].(string), fixture.admin.cookie, "deny-cross-tenant", input)
		speechDenied(t, fixture, status, 401, body, "unauthorized")
	})

	t.Run("disabled key", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		if status, _ := fixture.admin.call("PATCH", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID, KeyInput{Name: "speech app", Application: "tests", Enabled: false, Models: []string{"voice"}, Revision: 1}, "deny-disable-key"); status != 200 {
			t.Fatalf("disable key: %d", status)
		}
		status, body := fixture.postSynthesis(fixture.tenant, fixture.keyID, fixture.admin.cookie, "deny-disabled-key", input)
		speechDenied(t, fixture, status, 401, body, "unauthorized")
	})

	t.Run("model not granted to key", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		model := map[string]any{"alias": "ungranted", "kind": "speech", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "speech-2.8-hd", "enabled": true, "priority": 0, "weight": 1}}}
		if status, _ := fixture.admin.call("POST", "models", model, "deny-model"); status != 201 {
			t.Fatalf("ungranted model: %d", status)
		}
		if status, _ := fixture.admin.call("PUT", "models/ungranted/tenant-grants", map[string]any{"tenants": []string{fixture.tenant}}, "deny-grant"); status != 200 {
			t.Fatalf("tenant grant: %d", status)
		}
		status, body := fixture.postSynthesis(fixture.tenant, fixture.keyID, fixture.admin.cookie, "deny-model", map[string]any{"alias": "ungranted", "voice_id": "male-qn-qingse", "text": "权限探测"})
		speechDenied(t, fixture, status, 403, body, "model_forbidden")
	})

	t.Run("paused tenant", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		if _, err := fixture.server.Store.DB.Exec("UPDATE tenants SET active=0 WHERE id=?", fixture.tenant); err != nil {
			t.Fatalf("pause tenant: %v", err)
		}
		status, body := fixture.postSynthesis(fixture.tenant, fixture.keyID, fixture.admin.cookie, "deny-paused", input)
		speechDenied(t, fixture, status, 403, body, "tenant_paused")
	})

	t.Run("tenant calls limit", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		zero := int64(0)
		if status, body := fixture.admin.call("PUT", "tenants/"+fixture.tenant+"/limits", ResourceLimits{Calls: &zero, Hard: true, Revision: 0}, "deny-calls"); status != 200 {
			t.Fatalf("tenant calls limit: %d %v", status, body)
		}
		status, body := fixture.postSynthesis(fixture.tenant, fixture.keyID, fixture.admin.cookie, "deny-calls", input)
		speechDenied(t, fixture, status, 429, body, "tenant_calls_exceeded")
	})

	t.Run("tenant rpm limit", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		zero := int64(0)
		if status, body := fixture.admin.call("PUT", "tenants/"+fixture.tenant+"/limits", ResourceLimits{RPM: &zero, Hard: true, Revision: 0}, "deny-rpm"); status != 200 {
			t.Fatalf("tenant rpm limit: %d %v", status, body)
		}
		status, body := fixture.postSynthesis(fixture.tenant, fixture.keyID, fixture.admin.cookie, "deny-rpm", input)
		speechDenied(t, fixture, status, 429, body, "tenant_rpm_exceeded")
	})

	t.Run("tenant concurrency limit", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		zero := int64(0)
		if status, body := fixture.admin.call("PUT", "tenants/"+fixture.tenant+"/limits", ResourceLimits{Concurrency: &zero, Hard: true, Revision: 0}, "deny-concurrency"); status != 200 {
			t.Fatalf("tenant concurrency limit: %d %v", status, body)
		}
		status, body := fixture.postSynthesis(fixture.tenant, fixture.keyID, fixture.admin.cookie, "deny-concurrency", input)
		speechDenied(t, fixture, status, 429, body, "tenant_concurrency_exceeded")
	})

	t.Run("tenant budget limit", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		zero := int64(0)
		if status, body := fixture.admin.call("PUT", "tenants/"+fixture.tenant+"/limits", ResourceLimits{Budget: &zero, Hard: true, Revision: 0}, "deny-budget"); status != 200 {
			t.Fatalf("tenant budget limit: %d %v", status, body)
		}
		status, body := fixture.postSynthesis(fixture.tenant, fixture.keyID, fixture.admin.cookie, "deny-budget", input)
		speechDenied(t, fixture, status, 429, body, "tenant_budget_exceeded")
	})

	t.Run("key calls limit", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		zero := int64(0)
		if status, body := fixture.admin.call("PUT", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID+"/limits", ResourceLimits{Calls: &zero, Hard: true, Revision: 1}, "deny-key-calls"); status != 200 {
			t.Fatalf("key calls limit: %d %v", status, body)
		}
		status, body := fixture.postSynthesis(fixture.tenant, fixture.keyID, fixture.admin.cookie, "deny-key-calls", input)
		speechDenied(t, fixture, status, 429, body, "key_calls_exceeded")
	})
}

func waitSpeechAudioState(t *testing.T, db *sql.DB, requestID, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var state string
		if err := db.QueryRow("SELECT audio_state FROM speech_syntheses WHERE request_id=?", requestID).Scan(&state); err != nil {
			t.Fatalf("audio state read: %v", err)
		}
		if state == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("audio state for %s stayed %q, want %q", requestID, state, want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestSpeechRetentionWorkerRestartAndCleanup pins AC-8: the database file is
// 0600; after a restart the retention worker cleans expired audio at startup,
// leaves unexpired audio readable, and periodically clears audio that crosses
// the retention boundary without a read. Cleanup stays idempotent and never
// rewrites the ledger.
func TestSpeechRetentionWorkerRestartAndCleanup(t *testing.T) {
	fixture := newSpeechFixtureIn(t)
	info, err := os.Stat(filepath.Join(fixture.directory, "relay.db"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("database mode: %v %v", info, err)
	}

	status, first := fixture.synthesize("retention-worker-1", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "第一段"})
	if status != 200 {
		t.Fatalf("first synthesis: %d %v", status, first)
	}
	firstID := first["request_id"].(string)
	// Move past the first request's retention window, then generate a second
	// request before the restart: after reopening, the first is expired and the
	// second is still inside its own window.
	fixture.advance(25 * time.Hour)
	status, second := fixture.synthesize("retention-worker-2", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "第二段"})
	if status != 200 {
		t.Fatalf("second synthesis: %d %v", status, second)
	}
	secondID := second["request_id"].(string)

	// Restart: close the installation, reopen it and serve with a new server.
	if err := fixture.server.Store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	store, err := Open(fixture.directory, fixture.keyFile)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	server := New(store, Config{Authority: "127.0.0.1:5544", Clock: fixture.now, Policy: Policy{Resolver: fixedResolver{[]netip.Addr{netip.MustParseAddr("8.8.8.8")}}}})
	server.client.Transport = fixture.upstream
	admin := &consoleClient{test: t, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"account": "admin", "password": fixture.password}, ""); status != 200 {
		t.Fatalf("restart login: %d", status)
	}
	restarted := &speechFixture{test: t, server: server, admin: admin, tenant: fixture.tenant, key: fixture.key, keyID: fixture.keyID, upstream: fixture.upstream}
	server.speech.retention.interval = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	server.StartSpeechRetention(ctx)
	defer func() {
		server.StopSpeechRetention()
		cancel()
	}()

	// Startup cleanup expires the pre-restart audio outside its window before
	// anyone reads it; the pre-restart request still inside its window stays
	// readable with the same bytes.
	waitSpeechAudioState(t, store.DB, firstID, "expired")
	if expired := restarted.audio(firstID, nil); expired.Code != 410 {
		t.Fatalf("expired audio after restart: %d", expired.Code)
	}
	var cleared []byte
	if err := store.DB.QueryRow("SELECT audio FROM speech_syntheses WHERE request_id=?", firstID).Scan(&cleared); err != nil || cleared != nil {
		t.Fatalf("startup cleanup must clear bytes: %v %v", cleared, err)
	}
	if audio := restarted.audio(secondID, nil); audio.Code != 200 || !bytes.Equal(audio.Body.Bytes(), fixture.upstream.audioBytes) {
		t.Fatalf("unexpired pre-restart audio must survive: %d %d bytes", audio.Code, audio.Body.Len())
	}

	// The periodic tick expires it once the clock crosses the boundary; no read
	// is needed and the ledger stays untouched. Advancing the injected clock
	// alone does not publish a new effective time, so advance it as an incoming
	// request would before waiting for the ticker.
	fixture.advance(24*time.Hour + time.Second)
	if err := store.advanceClock(); err != nil {
		t.Fatalf("advance effective clock: %v", err)
	}
	waitSpeechAudioState(t, store.DB, secondID, "expired")
	if removed, err := expireSpeechAudio(store.DB, fixture.now()); err != nil || removed != 0 {
		t.Fatalf("cleanup idempotency: %d %v", removed, err)
	}
	for _, requestID := range []string{firstID, secondID} {
		var fee int64
		if err := store.DB.QueryRow("SELECT coalesce(sum(fee),0) FROM charge_entries WHERE request_id=?", requestID).Scan(&fee); err != nil || fee != 5 {
			t.Fatalf("cleanup changed ledger fee for %s: %d %v", requestID, fee, err)
		}
		var successes int
		if err := store.DB.QueryRow("SELECT count(*) FROM requests WHERE id=? AND state='success'", requestID).Scan(&successes); err != nil || successes != 1 {
			t.Fatalf("cleanup changed request %s: %d %v", requestID, successes, err)
		}
	}
}

// TestSpeechAdmissionDecisionKeepsTheFrozenOrder pins the pure rule that the
// fact reader feeds: the same public code order the sequential SQL checks used.
func TestSpeechAdmissionDecisionKeepsTheFrozenOrder(t *testing.T) {
	cases := []struct {
		facts speechAdmissionFacts
		code  string
		ok    bool
	}{
		{speechAdmissionFacts{}, "not_found", false},
		{speechAdmissionFacts{RoleOK: true}, "unauthorized", false},
		{speechAdmissionFacts{RoleOK: true, KeyExists: true, KeyUsable: false}, "unauthorized", false},
		{speechAdmissionFacts{RoleOK: true, KeyExists: true, KeyUsable: true, Stage: "model"}, "storage_unavailable", false},
		{speechAdmissionFacts{RoleOK: true, KeyExists: true, KeyUsable: true}, "model_unavailable", false},
		{speechAdmissionFacts{RoleOK: true, KeyExists: true, KeyUsable: true, ModelFound: true, ModelKind: "chat", ModelEnabled: true}, "model_not_speech", false},
		{speechAdmissionFacts{RoleOK: true, KeyExists: true, KeyUsable: true, ModelFound: true, ModelKind: "speech", ModelEnabled: false}, "model_unavailable", false},
		{speechAdmissionFacts{RoleOK: true, KeyExists: true, KeyUsable: true, ModelFound: true, ModelKind: "speech", ModelEnabled: true, Stage: "grant"}, "storage_unavailable", false},
		{speechAdmissionFacts{RoleOK: true, KeyExists: true, KeyUsable: true, ModelFound: true, ModelKind: "speech", ModelEnabled: true}, "model_forbidden", false},
		{speechAdmissionFacts{RoleOK: true, KeyExists: true, KeyUsable: true, ModelFound: true, ModelKind: "speech", ModelEnabled: true, Granted: 1, Stage: "candidate"}, "storage_unavailable", false},
		{speechAdmissionFacts{RoleOK: true, KeyExists: true, KeyUsable: true, ModelFound: true, ModelKind: "speech", ModelEnabled: true, Granted: 1}, "route_candidate_required", false},
	}
	for _, test := range cases {
		if _, _, code, ok := speechAdmissionDecision(test.facts); code != test.code || ok != test.ok {
			t.Fatalf("decision %+v = (%q,%t), wanted (%q,%t)", test.facts, code, ok, test.code, test.ok)
		}
	}
	facts := speechAdmissionFacts{RoleOK: true, KeyExists: true, KeyUsable: true, ModelFound: true, ModelKind: "speech", ModelEnabled: true, Granted: 1, CandidateFound: true, CandidateUpstreamID: 9, CandidateRemoteModel: "remote"}
	if upstream, remote, code, ok := speechAdmissionDecision(facts); !ok || code != "" || upstream != 9 || remote != "remote" {
		t.Fatalf("accepted decision: %d %q %q %t", upstream, remote, code, ok)
	}
}

// TestSpeechAdmissionFactsAreReadOnTheAdmissionTransaction removes the grant
// table after seeding. The admission read fails inside its transaction, the
// public code is storage_unavailable, and no request, synthesis or reservation
// row is written.
func TestSpeechAdmissionFactsAreReadOnTheAdmissionTransaction(t *testing.T) {
	fixture := newSpeechFixture(t)
	if _, err := fixture.server.Store.DB.Exec("DROP TABLE tenant_model_grants"); err != nil {
		t.Fatal(err)
	}
	var requests, syntheses, admissions int
	fixture.server.Store.DB.QueryRow("SELECT count(*) FROM requests").Scan(&requests)
	fixture.server.Store.DB.QueryRow("SELECT count(*) FROM speech_syntheses").Scan(&syntheses)
	fixture.server.Store.DB.QueryRow("SELECT count(*) FROM admissions").Scan(&admissions)
	status, body := fixture.synthesize("facts-read-failure", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "hello"})
	if status != 503 {
		t.Fatalf("status %d, wanted 503: %+v", status, body)
	}
	if code, _ := body["error"].(map[string]any); code["code"] != "storage_unavailable" {
		t.Fatalf("error code: %+v", body)
	}
	var afterRequests, afterSyntheses, afterAdmissions int
	fixture.server.Store.DB.QueryRow("SELECT count(*) FROM requests").Scan(&afterRequests)
	fixture.server.Store.DB.QueryRow("SELECT count(*) FROM speech_syntheses").Scan(&afterSyntheses)
	fixture.server.Store.DB.QueryRow("SELECT count(*) FROM admissions").Scan(&afterAdmissions)
	if afterRequests != requests || afterSyntheses != syntheses || afterAdmissions != admissions {
		t.Fatalf("partial rows after rejected admission: requests %d->%d syntheses %d->%d admissions %d->%d", requests, afterRequests, syntheses, afterSyntheses, admissions, afterAdmissions)
	}
}
