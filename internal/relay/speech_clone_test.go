package relay

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// Controlled voice-clone journey (issue #182). The fixture upstream is an
// explicit test double for the public provider contract; it is never evidence
// of a real supplier. Real account behaviour belongs to the private group.

// clearSpeechCloneTempDirForTest reproduces the startup component clearing the
// private sample directory before the store reopens.
func clearSpeechCloneTempDirForTest(t *testing.T, directory string) {
	t.Helper()
	if err := os.RemoveAll(directory); err != nil {
		t.Fatalf("clear temp dir: %v", err)
	}
	if err := os.MkdirAll(directory, 0700); err != nil {
		t.Fatalf("recreate temp dir: %v", err)
	}
}

func wavSample(milliseconds int) []byte {
	sampleRate := 8000
	dataBytes := sampleRate * milliseconds / 1000
	header := make([]byte, 12)
	copy(header[0:4], "RIFF")
	binary.LittleEndian.PutUint32(header[4:8], uint32(36+dataBytes))
	copy(header[8:12], "WAVE")
	fmtChunk := make([]byte, 24)
	copy(fmtChunk[0:4], "fmt ")
	binary.LittleEndian.PutUint32(fmtChunk[4:8], 16)
	binary.LittleEndian.PutUint16(fmtChunk[8:10], 1)
	binary.LittleEndian.PutUint16(fmtChunk[10:12], 1)
	binary.LittleEndian.PutUint32(fmtChunk[12:16], uint32(sampleRate))
	binary.LittleEndian.PutUint32(fmtChunk[16:20], uint32(sampleRate))
	binary.LittleEndian.PutUint16(fmtChunk[20:22], 1)
	binary.LittleEndian.PutUint16(fmtChunk[22:24], 8)
	dataChunk := make([]byte, 8+dataBytes)
	copy(dataChunk[0:4], "data")
	binary.LittleEndian.PutUint32(dataChunk[4:8], uint32(dataBytes))
	for index := 8; index < len(dataChunk); index++ {
		dataChunk[index] = 0x80
	}
	return append(append(header, fmtChunk...), dataChunk...)
}

func mp3Sample(milliseconds int) []byte {
	// MPEG-1 Layer III, 128 kbps, 44.1 kHz, no padding: 417 bytes and 1152
	// samples per frame.
	const frameBytes = 417
	frames := (44100*milliseconds/1000 + 1151) / 1152
	frame := make([]byte, frameBytes)
	frame[0] = 0xff
	frame[1] = 0xfb
	frame[2] = 0x90
	frame[3] = 0x64
	buffer := make([]byte, 0, frames*frameBytes)
	for index := 0; index < frames; index++ {
		buffer = append(buffer, frame...)
	}
	return buffer
}

func m4aBox(kind string, body []byte) []byte {
	box := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(box[0:4], uint32(8+len(body)))
	copy(box[4:8], kind)
	copy(box[8:], body)
	return box
}

func m4aSample(milliseconds int) []byte {
	ftyp := make([]byte, 16)
	copy(ftyp[0:4], "M4A ")
	copy(ftyp[8:12], "M4A ")
	mdhd := make([]byte, 24)
	binary.BigEndian.PutUint32(mdhd[12:16], 1000)
	binary.BigEndian.PutUint32(mdhd[16:20], uint32(milliseconds))
	hdlr := make([]byte, 24)
	copy(hdlr[8:12], "soun")
	mdia := m4aBox("mdia", append(m4aBox("mdhd", mdhd), m4aBox("hdlr", hdlr)...))
	trak := m4aBox("trak", mdia)
	moov := m4aBox("moov", trak)
	return append(m4aBox("ftyp", ftyp), moov...)
}

// enableClone turns on the model's clone profile with the single controlled
// candidate through the shipped admin API.
func (fixture *speechFixture) enableClone() {
	fixture.test.Helper()
	status, view := fixture.admin.call("GET", "models/voice/speech-clone", nil, "")
	if status != 200 {
		fixture.test.Fatal("clone config read", status, view)
	}
	revision := view["revision"].(float64)
	body := map[string]any{"enabled": true, "candidates": []int64{1}, "expected_revision": revision}
	if status, result := fixture.admin.call("PUT", "models/voice/speech-clone", body, "clone-config"); status != 200 {
		fixture.test.Fatal("clone config write", status, result)
	}
}

type cloneForm struct {
	alias       string
	displayName string
	demoText    string
	consent     string
	sample      []byte
	keyID       string
	tenant      string
	cookie      *http.Cookie
	csrf        string
	omitSample  bool
}

func (fixture *speechFixture) defaultCloneForm() cloneForm {
	return cloneForm{alias: "voice", displayName: "我的音色", demoText: "这是试听文本", consent: speechCloneConsent, sample: wavSample(10000), keyID: fixture.keyID, tenant: fixture.tenant, cookie: fixture.admin.cookie}
}

func (fixture *speechFixture) createClone(operation string, form cloneForm) (int, map[string]any) {
	fixture.test.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	_ = writer.WriteField("alias", form.alias)
	_ = writer.WriteField("display_name", form.displayName)
	_ = writer.WriteField("demo_text", form.demoText)
	_ = writer.WriteField("consent", form.consent)
	if !form.omitSample {
		part, _ := writer.CreateFormFile("sample", "private.wav")
		_, _ = part.Write(form.sample)
	}
	_ = writer.Close()
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/speech/clones?tenant="+form.tenant, &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	csrf := fixture.admin.csrf
	if form.csrf != "" {
		csrf = form.csrf
	}
	request.Header.Set("X-CSRF-Token", csrf)
	if form.keyID != "" {
		request.Header.Set("X-Console-Key-ID", form.keyID)
	}
	if operation != "" {
		request.Header.Set("Idempotency-Key", operation)
	}
	if form.cookie != nil {
		request.AddCookie(form.cookie)
	}
	recorder := httptest.NewRecorder()
	fixture.server.ServeHTTP(recorder, request)
	var result map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &result)
	return recorder.Code, result
}

func (fixture *speechFixture) cloneAction(method, path, operation string, form cloneForm) (int, map[string]any) {
	fixture.test.Helper()
	request := httptest.NewRequest(method, "http://127.0.0.1:5544/admin/api/"+path+"?tenant="+form.tenant, strings.NewReader("{}"))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	csrf := fixture.admin.csrf
	if form.csrf != "" {
		csrf = form.csrf
	}
	request.Header.Set("X-CSRF-Token", csrf)
	request.Header.Set("X-Console-Key-ID", form.keyID)
	if operation != "" {
		request.Header.Set("Idempotency-Key", operation)
	}
	if form.cookie != nil {
		request.AddCookie(form.cookie)
	}
	recorder := httptest.NewRecorder()
	fixture.server.ServeHTTP(recorder, request)
	var result map[string]any
	_ = json.Unmarshal(recorder.Body.Bytes(), &result)
	return recorder.Code, result
}

func (fixture *speechFixture) cloneDetail(requestID string) (int, map[string]any) {
	fixture.test.Helper()
	return fixture.admin.call("GET", "speech/clones/"+requestID+"?tenant="+fixture.tenant, nil, "")
}

func (fixture *speechFixture) cloneDemo(requestID string) *httptest.ResponseRecorder {
	fixture.test.Helper()
	request := httptest.NewRequest("GET", "http://127.0.0.1:5544/admin/api/speech/clones/"+requestID+"/demo", nil)
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.AddCookie(fixture.admin.cookie)
	recorder := httptest.NewRecorder()
	fixture.server.ServeHTTP(recorder, request)
	return recorder
}

func TestSpeechCloneCreateDemoSynthesizeDeleteJourney(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	form := fixture.defaultCloneForm()
	status, created := fixture.createClone("clone-op-1", form)
	if status != 202 || created["state"] != "accepted" {
		t.Fatalf("clone create: %d %v", status, created)
	}
	voiceID, _ := created["voice_id"].(string)
	if !strings.HasPrefix(voiceID, "mrvc") || len(voiceID) != 28 || !speechCloneVoiceIDFormat(voiceID) {
		t.Fatal("generated voice id", voiceID)
	}
	requestID := created["request_id"].(string)
	if created["voice_source"] != "cloned" || created["sample_format"] != "wav" || created["sample_duration_ms"] != float64(10000) {
		t.Fatalf("creation projection: %v", created)
	}
	if fixture.upstream.cloneUploadHits != 0 {
		t.Fatal("provider called before the worker")
	}

	fixture.server.processSpeechCloneJobs(context.Background())
	status, detail := fixture.cloneDetail(requestID)
	if status != 200 || detail["state"] != "ready" || detail["demo_state"] != "ready" {
		t.Fatalf("clone progress: %d %v", status, detail)
	}
	if fixture.upstream.cloneUploadHits != 1 || fixture.upstream.cloneCreateHits != 1 {
		t.Fatalf("provider call counts %d %d", fixture.upstream.cloneUploadHits, fixture.upstream.cloneCreateHits)
	}
	if detail["confirmed_characters"] != float64(5) || detail["fee_source"] != "provider_receipt" || detail["fee_micro_usd"] != "5" {
		t.Fatalf("creation fee: %v", detail)
	}
	if fixture.upstream.lastClone["file_id"] != float64(9001) {
		t.Fatalf("clone file id must be a JSON number: %T %v", fixture.upstream.lastClone["file_id"], fixture.upstream.lastClone["file_id"])
	}
	demo := fixture.cloneDemo(requestID)
	if demo.Code != 200 || demo.Header().Get("Content-Type") != "audio/mpeg" || !bytes.Equal(demo.Body.Bytes(), fixture.upstream.audioBytes) {
		t.Fatalf("demo read: %d %s", demo.Code, demo.Header().Get("Content-Type"))
	}

	// The private voice is now the only source for a different text; the demo
	// call and the synthesis call are distinct requests and provider hits.
	status, list := fixture.admin.call("GET", "speech/clones/voices?tenant="+fixture.tenant+"&alias=voice&key="+fixture.keyID, nil, "")
	voices, _ := list["voices"].([]any)
	if status != 200 || len(voices) != 1 || voices[0].(map[string]any)["voice_id"] != voiceID {
		t.Fatalf("clone voice list: %d %v", status, list)
	}
	status, synthesized := fixture.synthesize("clone-synth-1", map[string]any{"alias": "voice", "voice_id": voiceID, "text": "另一段完全不同的文本"})
	if status != 200 || synthesized["state"] != "success" || synthesized["request_id"] == requestID {
		t.Fatalf("cloned synthesis: %d %v", status, synthesized)
	}
	if fixture.upstream.synthHits != 1 || fixture.upstream.lastSynth["voice_setting"].(map[string]any)["voice_id"] != voiceID {
		t.Fatalf("synthesis must use the same voice id: %v", fixture.upstream.lastSynth)
	}
	// The streamed entry refuses a private voice before the provider.
	status, streamed := fixture.synthesize("clone-stream-1", map[string]any{"alias": "voice", "voice_id": voiceID, "text": "第三段", "stream": true})
	if status != 409 || speechErrorCode(streamed) != "voice_mode_unsupported" || fixture.upstream.synthHits != 1 {
		t.Fatalf("streamed clone rejection: %d %v hits=%d", status, streamed, fixture.upstream.synthHits)
	}

	// Ledger distinguishes the creation request from the synthesis request.
	status, createRow := fixture.admin.call("GET", "workspace/requests/"+requestID+"?tenant="+fixture.tenant, nil, "")
	if status != 200 || createRow["operation_type"] != "speech_clone_create" || createRow["voice_id"] != voiceID || createRow["display_name"] != nil {
		t.Fatalf("creation ledger: %d %v", status, createRow)
	}
	status, synthRow := fixture.admin.call("GET", "workspace/requests/"+synthesized["request_id"].(string)+"?tenant="+fixture.tenant, nil, "")
	if status != 200 || synthRow["operation_type"] != "speech_synthesis" || synthRow["voice_source"] != "cloned" {
		t.Fatalf("synthesis ledger: %d %v", status, synthRow)
	}

	// Cleanup deletes the provider sample with an integer file id.
	fixture.server.processSpeechCloneCleanup(context.Background())
	if fixture.upstream.cloneFileDeletes != 1 || fixture.upstream.lastFileDelete["purpose"] != "voice_clone" {
		t.Fatalf("file cleanup call: %d %v", fixture.upstream.cloneFileDeletes, fixture.upstream.lastFileDelete)
	}
	if _, ok := fixture.upstream.lastFileDelete["file_id"].(float64); !ok {
		t.Fatalf("file cleanup must send an integer: %T", fixture.upstream.lastFileDelete["file_id"])
	}

	// The creator deletes the voice; the identifier is not reusable.
	status, deleted := fixture.cloneAction("POST", "speech/clones/"+requestID+"/deletion", "delete-op-1", form)
	if status != 200 || deleted["state"] != "deleted" || fixture.upstream.cloneDeleteHits != 1 {
		t.Fatalf("delete: %d %v hits=%d", status, deleted, fixture.upstream.cloneDeleteHits)
	}
	if fixture.upstream.lastVoiceDelete["voice_type"] != "voice_cloning" || fixture.upstream.lastVoiceDelete["voice_id"] != voiceID {
		t.Fatalf("delete payload: %v", fixture.upstream.lastVoiceDelete)
	}
	status, after := fixture.synthesize("clone-synth-2", map[string]any{"alias": "voice", "voice_id": voiceID, "text": "删除之后"})
	if status != 409 || speechErrorCode(after) != "voice_unavailable" || fixture.upstream.synthHits != 1 {
		t.Fatalf("deleted voice must be unusable: %d %v", status, after)
	}
}

func TestSpeechCloneSampleValidationNeverCallsProvider(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	cases := []struct {
		name   string
		mutate func(*cloneForm)
		code   string
	}{
		{"no consent", func(form *cloneForm) { form.consent = "" }, "speech_clone_consent_required"},
		{"missing sample", func(form *cloneForm) { form.omitSample = true }, "speech_clone_sample_required"},
		{"not audio", func(form *cloneForm) { form.sample = []byte("this is not an audio container at all") }, "speech_clone_sample_format_invalid"},
		{"short", func(form *cloneForm) { form.sample = wavSample(9999) }, "speech_clone_sample_too_short"},
		{"long", func(form *cloneForm) { form.sample = wavSample(300001) }, "speech_clone_sample_too_long"},
		{"empty", func(form *cloneForm) { form.sample = []byte{} }, "speech_clone_sample_required"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			form := fixture.defaultCloneForm()
			test.mutate(&form)
			status, result := fixture.createClone("invalid-"+test.name, form)
			if status == 0 || speechErrorCode(result) != test.code {
				t.Fatalf("validation %s: %d %v", test.name, status, result)
			}
		})
	}
	if fixture.upstream.cloneUploadHits != 0 || fixture.upstream.cloneCreateHits != 0 {
		t.Fatal("invalid samples reached the provider")
	}
	// Exact boundaries are accepted: 10.000 s, 300.000 s and a valid MP3/M4A.
	for index, sample := range [][]byte{wavSample(10000), wavSample(300000), mp3Sample(10000), m4aSample(10000)} {
		form := fixture.defaultCloneForm()
		form.sample = sample
		status, result := fixture.createClone("boundary-"+formatMicro(int64(index)), form)
		if status != 202 {
			t.Fatalf("boundary %d rejected: %d %v", index, status, result)
		}
	}
}

// wavSampleOfSize returns a structurally valid 10 s WAV whose total byte
// length is exactly totalBytes. The padding rides in a JUNK chunk after the
// audio data so the parsed duration stays real.
func wavSampleOfSize(milliseconds, totalBytes int) []byte {
	base := wavSample(milliseconds)
	if totalBytes < len(base)+8 {
		return nil
	}
	body := totalBytes - len(base) - 8
	chunk := make([]byte, 8+body)
	copy(chunk[0:4], "JUNK")
	binary.LittleEndian.PutUint32(chunk[4:8], uint32(body))
	return append(base, chunk...)
}

// TestSpeechCloneSampleByteBoundary pins the server-side byte limit exactly:
// 20,000,000 bytes is accepted, 20,000,001 bytes is rejected with 413 before
// any provider call. The Q&A report found this boundary only in a temporary
// probe, so it belongs in the durable controlled suite.
func TestSpeechCloneSampleByteBoundary(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	form := fixture.defaultCloneForm()
	form.sample = wavSampleOfSize(10000, speechCloneSampleMaxBytes)
	if len(form.sample) != speechCloneSampleMaxBytes {
		t.Fatalf("accepted sample length: %d", len(form.sample))
	}
	if status, created := fixture.createClone("byte-limit-accepted", form); status != 202 {
		t.Fatalf("exactly 20,000,000 bytes must be accepted: %d %v", status, created)
	}
	form = fixture.defaultCloneForm()
	form.sample = wavSampleOfSize(10000, speechCloneSampleMaxBytes+1)
	if len(form.sample) != speechCloneSampleMaxBytes+1 {
		t.Fatalf("rejected sample length: %d", len(form.sample))
	}
	status, result := fixture.createClone("byte-limit-rejected", form)
	if status != 413 || speechErrorCode(result) != "speech_clone_sample_too_large" {
		t.Fatalf("20,000,001 bytes must be rejected: %d %v", status, result)
	}
	if fixture.upstream.cloneUploadHits != 0 || fixture.upstream.cloneCreateHits != 0 {
		t.Fatal("a byte-boundary rejection reached the provider")
	}
}

// TestSpeechCloneTextAndNameBoundaries pins the server-side display-name and
// preview-text bounds that the Q&A report previously proved only with a
// temporary probe.
func TestSpeechCloneTextAndNameBoundaries(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	cases := []struct {
		name   string
		mutate func(*cloneForm)
		code   string
	}{
		{"blank display name", func(form *cloneForm) { form.displayName = "   " }, "speech_clone_display_name_invalid"},
		{"display name too long", func(form *cloneForm) { form.displayName = strings.Repeat("名", speechCloneDisplayMaxRunes+1) }, "speech_clone_display_name_invalid"},
		{"blank demo text", func(form *cloneForm) { form.demoText = "   " }, "speech_clone_demo_text_required"},
		{"demo text too long", func(form *cloneForm) { form.demoText = strings.Repeat("字", speechCloneDemoTextMax+1) }, "speech_clone_demo_text_too_long"},
	}
	for index, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			form := fixture.defaultCloneForm()
			test.mutate(&form)
			status, result := fixture.createClone("text-boundary-"+formatMicro(int64(index)), form)
			if status != 400 || speechErrorCode(result) != test.code {
				t.Fatalf("%s: %d %v", test.name, status, result)
			}
		})
	}
	// The exact upper bounds are still accepted; the limits are inclusive.
	form := fixture.defaultCloneForm()
	form.displayName = strings.Repeat("名", speechCloneDisplayMaxRunes)
	form.demoText = strings.Repeat("字", speechCloneDemoTextMax)
	if status, result := fixture.createClone("text-boundary-accepted", form); status != 202 {
		t.Fatalf("exact upper bounds must be accepted: %d %v", status, result)
	}
	if fixture.upstream.cloneUploadHits != 0 || fixture.upstream.cloneCreateHits != 0 {
		t.Fatal("a text/name rejection reached the provider")
	}
}

// TestSpeechCloneDemoFetchFailureKeepsCreatedVoice (AC-3/R12) locks the
// preview-retrieval failure branch: the clone still succeeds, playback is
// unavailable, the voice remains usable for a different text, no second clone
// call happens and no provider URL or free text leaks into the projection.
func TestSpeechCloneDemoFetchFailureKeepsCreatedVoice(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*speechUpstream)
	}{
		{"http failure", func(upstream *speechUpstream) { upstream.demoStatus = 404 }},
		{"non mp3", func(upstream *speechUpstream) { upstream.demoBody = []byte("controlled preview is not an MP3") }},
		{"over product bound", func(upstream *speechUpstream) { upstream.demoLength = speechAudioMaxBytes + 1 }},
	}
	for index, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			fixture := newSpeechFixture(t)
			fixture.enableClone()
			test.mutate(fixture.upstream)
			form := fixture.defaultCloneForm()
			status, created := fixture.createClone("demo-failure-"+formatMicro(int64(index)), form)
			if status != 202 {
				t.Fatalf("create: %d %v", status, created)
			}
			requestID := created["request_id"].(string)
			voiceID := created["voice_id"].(string)
			fixture.server.processSpeechCloneJobs(context.Background())
			status, detail := fixture.cloneDetail(requestID)
			if status != 200 || detail["state"] != "ready" || detail["demo_state"] != "unavailable" || detail["demo_error"] != "speech_clone_demo_unavailable" {
				t.Fatalf("preview failure must keep the created voice: %d %v", status, detail)
			}
			if fixture.upstream.cloneUploadHits != 1 || fixture.upstream.cloneCreateHits != 1 {
				t.Fatalf("preview failure must not repeat the create: upload=%d clone=%d", fixture.upstream.cloneUploadHits, fixture.upstream.cloneCreateHits)
			}
			// A later worker round never re-clones to obtain a fresh preview URL.
			fixture.server.processSpeechCloneJobs(context.Background())
			if fixture.upstream.cloneUploadHits != 1 || fixture.upstream.cloneCreateHits != 1 {
				t.Fatalf("worker repeated a failed preview: upload=%d clone=%d", fixture.upstream.cloneUploadHits, fixture.upstream.cloneCreateHits)
			}
			demo := fixture.cloneDemo(requestID)
			var failure map[string]any
			_ = json.Unmarshal(demo.Body.Bytes(), &failure)
			if demo.Code != 409 || speechErrorCode(failure) != "speech_audio_unavailable" {
				t.Fatalf("preview endpoint must be unavailable: %d %s", demo.Code, demo.Body.String())
			}
			encoded, _ := json.Marshal(detail)
			for _, forbidden := range []string{"speech.example", "demo.mp3", "invalid api key", "controlled preview"} {
				if strings.Contains(string(encoded), forbidden) || strings.Contains(demo.Body.String(), forbidden) {
					t.Fatalf("projection or error body leaked provider material %q: %s / %s", forbidden, encoded, demo.Body.String())
				}
			}
			// The same voice still reads a different text synchronously.
			status, synthesized := fixture.synthesize("demo-failure-synth-"+formatMicro(int64(index)), map[string]any{"alias": "voice", "voice_id": voiceID, "text": "试听不可用时仍可朗读"})
			if status != 200 || synthesized["state"] != "success" || synthesized["voice_id"] != voiceID {
				t.Fatalf("voice must stay usable without a preview: %d %v", status, synthesized)
			}
			if fixture.upstream.synthHits != 1 {
				t.Fatalf("expected one synthesis call, got %d", fixture.upstream.synthHits)
			}
		})
	}
}

// TestSpeechCloneVoiceCatalogSurvivesSystemVoiceFailure (AC-4/QA-3) locks the
// independence of the private voice catalogue: a failed system-voice query
// must not hide or disable a successfully created private voice.
func TestSpeechCloneVoiceCatalogSurvivesSystemVoiceFailure(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	_, voiceID := fixture.readyClone("system-voice-failure-create")
	fixture.upstream.voiceCode = 401
	if status, system := fixture.voices(true); status == 0 || speechErrorCode(system) == "" {
		t.Fatalf("controlled system voice query should fail: %d %v", status, system)
	}
	status, list := fixture.admin.call("GET", "speech/clones/voices?tenant="+fixture.tenant+"&alias=voice&key="+fixture.keyID, nil, "")
	voices, _ := list["voices"].([]any)
	if status != 200 || len(voices) != 1 || voices[0].(map[string]any)["voice_id"] != voiceID {
		t.Fatalf("private voice catalogue must ignore the system failure: %d %v", status, list)
	}
	status, synthesized := fixture.synthesize("system-voice-failure-synth", map[string]any{"alias": "voice", "voice_id": voiceID, "text": "系统音色查询失败时仍可朗读"})
	if status != 200 || synthesized["state"] != "success" || fixture.upstream.synthHits != 1 {
		t.Fatalf("private voice must synthesize while the system catalogue fails: %d %v", status, synthesized)
	}
}

// TestSpeechCloneProviderDiagnosticsAreFixedClassifications (QA-4) pins the
// storage diagnostic to a product classification: the provider's status_msg is
// free text and must never reach the job row or a projection.
func TestSpeechCloneProviderDiagnosticsAreFixedClassifications(t *testing.T) {
	body := []byte(`{"base_resp":{"status_code":1004,"status_msg":"invalid api key: internal detail"}}`)
	if outcome := cloneHTTPVerdict(401, body); outcome.Message != "provider rejected the request" || strings.Contains(outcome.Message, "invalid api key") {
		t.Fatalf("http rejection diagnostic: %q", outcome.Message)
	}
	business := cloneBusinessVerdict(speechBaseResp{StatusCode: 1004, StatusMsg: "invalid api key: internal detail"})
	if business.Message != "provider rejected the request" || strings.Contains(business.Message, "invalid api key") {
		t.Fatalf("business rejection diagnostic: %q", business.Message)
	}
}

func TestSpeechCloneAuthorizationAndIsolation(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	// Finance may not create; the platform administrator cannot read another
	// creator's private record.
	status, invite := fixture.admin.call("POST", "tenants/"+fixture.tenant+"/invitations", map[string]any{"account": "finance@example.com", "role": "finance"}, "")
	if status != 201 {
		t.Fatal("finance invite", status)
	}
	finance := &consoleClient{test: t, server: fixture.server}
	if status, _ := finance.call("POST", "invitations/accept", map[string]any{"token": invite["acceptance_token"], "password": "controlled-password-123"}, ""); status != 200 {
		t.Fatal("finance accept", status)
	}
	if status, _ := finance.call("POST", "login", map[string]any{"account": "finance@example.com", "password": "controlled-password-123"}, ""); status != 200 {
		t.Fatal("finance login", status)
	}
	form := fixture.defaultCloneForm()
	form.cookie = finance.cookie
	form.csrf = finance.csrf
	status, result := fixture.createClone("finance-op", form)
	if status != 403 || speechErrorCode(result) != "forbidden" {
		t.Fatalf("finance creation: %d %v", status, result)
	}
	// A tenant administrator is the creator in this case; the platform
	// administrator (fixture.admin) is a different user and must not read it.
	status, ownerInvite := fixture.admin.call("POST", "tenants/"+fixture.tenant+"/invitations", map[string]any{"account": "owner@example.com", "role": "administrator"}, "")
	if status != 201 {
		t.Fatal("owner invite", status)
	}
	owner := &consoleClient{test: t, server: fixture.server}
	if status, _ := owner.call("POST", "invitations/accept", map[string]any{"token": ownerInvite["acceptance_token"], "password": "controlled-password-123"}, ""); status != 200 {
		t.Fatal("owner accept", status)
	}
	if status, _ := owner.call("POST", "login", map[string]any{"account": "owner@example.com", "password": "controlled-password-123"}, ""); status != 200 {
		t.Fatal("owner login", status)
	}
	form = fixture.defaultCloneForm()
	form.cookie = owner.cookie
	form.csrf = owner.csrf
	status, created := fixture.createClone("owner-op", form)
	if status != 202 {
		t.Fatalf("owner creation: %d %v", status, created)
	}
	requestID := created["request_id"].(string)
	// The platform administrator is not the creator: uniform not_found.
	if status, _ := fixture.admin.call("GET", "speech/clones/"+requestID+"?tenant="+fixture.tenant, nil, ""); status != 404 {
		t.Fatalf("platform administrator must not read a private clone: %d", status)
	}
	// A different creator cannot use the voice either: uniform not_found.
	status, denied := fixture.synthesize("platform-synth", map[string]any{"alias": "voice", "voice_id": created["voice_id"], "text": "他人音色不可用"})
	if status != 404 || fixture.upstream.synthHits != 0 {
		t.Fatalf("another creator must not use the private voice: %d %v hits=%d", status, denied, fixture.upstream.synthHits)
	}
	// A missing tenant scope is rejected, and an unusable key never reaches the
	// provider.
	form = fixture.defaultCloneForm()
	form.tenant = ""
	status, _ = fixture.createClone("no-tenant", form)
	if status != 400 {
		t.Fatalf("missing tenant: %d", status)
	}
	form = fixture.defaultCloneForm()
	form.keyID = "key_unknown"
	status, result = fixture.createClone("bad-key", form)
	if status != 401 {
		t.Fatalf("unknown key: %d %v", status, result)
	}
	if fixture.upstream.cloneUploadHits != 0 {
		t.Fatal("unauthorized creation reached the provider")
	}
}

func TestSpeechCloneUnknownAndReadOnlyCheck(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	fixture.upstream.cloneUnknown = true
	form := fixture.defaultCloneForm()
	status, created := fixture.createClone("unknown-op", form)
	if status != 202 {
		t.Fatalf("create: %d %v", status, created)
	}
	requestID := created["request_id"].(string)
	fixture.server.processSpeechCloneJobs(context.Background())
	status, detail := fixture.cloneDetail(requestID)
	if status != 200 || detail["state"] != "creation_unknown" || detail["fee_status"] != "pending" {
		t.Fatalf("unknown state: %d %v", status, detail)
	}
	// The worker never retries an unknown creation.
	fixture.server.processSpeechCloneJobs(context.Background())
	if fixture.upstream.cloneCreateHits != 1 || fixture.upstream.cloneUploadHits != 1 {
		t.Fatalf("unknown creation retried: upload=%d clone=%d", fixture.upstream.cloneUploadHits, fixture.upstream.cloneCreateHits)
	}
	// An absent voice does not prove failure and does not change the state.
	fixture.upstream.cloneListHide = true
	status, checked := fixture.cloneAction("POST", "speech/clones/"+requestID+"/check", "", form)
	if status != 200 || checked["state"] != "creation_unknown" || checked["reconcile_state"] != "absent" {
		t.Fatalf("absent check: %d %v", status, checked)
	}
	// A listed voice confirms the creation and unblocks synthesis.
	fixture.upstream.cloneListHide = false
	fixture.upstream.cloneVoiceIDs = append(fixture.upstream.cloneVoiceIDs, created["voice_id"].(string))
	status, listed := fixture.cloneAction("POST", "speech/clones/"+requestID+"/check", "", form)
	if status != 200 || listed["state"] != "ready" || listed["reconcile_state"] != "listed" || listed["demo_state"] != "unavailable" {
		t.Fatalf("listed check: %d %v", status, listed)
	}
	status, synthesized := fixture.synthesize("check-synth", map[string]any{"alias": "voice", "voice_id": created["voice_id"], "text": "核对后朗读"})
	if status != 200 || synthesized["state"] != "success" {
		t.Fatalf("synthesis after check: %d %v", status, synthesized)
	}
}

func TestSpeechCloneDefiniteFailureIsRetryable(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	fixture.upstream.cloneCode = 401
	form := fixture.defaultCloneForm()
	status, created := fixture.createClone("failure-op", form)
	if status != 202 {
		t.Fatal("create", status)
	}
	requestID := created["request_id"].(string)
	fixture.server.processSpeechCloneJobs(context.Background())
	status, detail := fixture.cloneDetail(requestID)
	if status != 200 || detail["state"] != "failed" || detail["error_code"] != "provider_auth_failed" {
		t.Fatalf("failure state: %d %v", status, detail)
	}
	if detail["fee_status"] == "charged" {
		t.Fatalf("rejected creation must not charge: %v", detail)
	}
	// The provider answer carried the free text "invalid api key"; only the
	// fixed product classification may be stored or projected (design §7.2).
	if message, _ := detail["provider_message"].(string); message != "provider rejected the request" {
		t.Fatalf("provider_message must be a fixed classification: %q", message)
	}
	if encoded, _ := json.Marshal(detail); strings.Contains(string(encoded), "invalid api key") {
		t.Fatalf("projection leaked provider free text: %s", encoded)
	}
	// A new operation id creates a new record and a new voice id.
	fixture.upstream.cloneCode = 0
	status, retried := fixture.createClone("failure-op-2", form)
	if status != 202 || retried["request_id"] == requestID || retried["voice_id"] == created["voice_id"] {
		t.Fatalf("retry: %d %v", status, retried)
	}
	fixture.server.processSpeechCloneJobs(context.Background())
	if fixture.upstream.cloneUploadHits != 2 {
		t.Fatal("retry must upload with a new record", fixture.upstream.cloneUploadHits)
	}
}

func TestSpeechCloneIdempotentReplayAndCrossTabConvergence(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	form := fixture.defaultCloneForm()
	status, first := fixture.createClone("idem-op", form)
	if status != 202 {
		t.Fatal("first", status)
	}
	status, replay := fixture.createClone("idem-op", form)
	if status != 200 || replay["request_id"] != first["request_id"] {
		t.Fatalf("idempotent replay: %d %v", status, replay)
	}
	// A different operation id with identical content converges on the in-flight
	// record instead of starting a second upload.
	status, converged := fixture.createClone("idem-op-2", form)
	if status != 200 || converged["request_id"] != first["request_id"] {
		t.Fatalf("cross-tab convergence: %d %v", status, converged)
	}
	fixture.server.processSpeechCloneJobs(context.Background())
	if fixture.upstream.cloneUploadHits != 1 || fixture.upstream.cloneCreateHits != 1 {
		t.Fatalf("converged creation called the provider twice: %d %d", fixture.upstream.cloneUploadHits, fixture.upstream.cloneCreateHits)
	}
}

func TestSpeechCloneTempSampleRemovedAndPrivate(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	form := fixture.defaultCloneForm()
	if status, _ := fixture.createClone("temp-op", form); status != 202 {
		t.Fatal("create")
	}
	directory := fixture.server.Config.SpeechCloneTempDir
	entries, _ := os.ReadDir(directory)
	if len(entries) != 1 {
		t.Fatalf("expected one private temp sample, got %d", len(entries))
	}
	info, err := entries[0].Info()
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("sample permissions: %v %v", info, err)
	}
	fixture.server.processSpeechCloneJobs(context.Background())
	entries, _ = os.ReadDir(directory)
	if len(entries) != 0 {
		t.Fatalf("temp sample not removed: %d", len(entries))
	}
}

// readyClone creates and advances one controlled voice to ready.
func (fixture *speechFixture) readyClone(operation string) (string, string) {
	fixture.test.Helper()
	status, created := fixture.createClone(operation, fixture.defaultCloneForm())
	if status != 202 {
		fixture.test.Fatalf("create clone: %d %v", status, created)
	}
	fixture.server.processSpeechCloneJobs(context.Background())
	requestID := created["request_id"].(string)
	status, detail := fixture.cloneDetail(requestID)
	if status != 200 || detail["state"] != "ready" {
		fixture.test.Fatalf("clone ready: %d %v", status, detail)
	}
	return requestID, created["voice_id"].(string)
}

// A restart clears the private sample directory while the row is still
// accepted. The deterministic sample path means the worker and recovery agree on
// the same attempt: the row fails as interrupted and the provider is never
// called, with no in-memory worker state involved.
// TestSpeechCloneAdmissionStagesSampleBeforePickup locks the ordering that keeps
// a valid creation from being misread as interrupted: the private sample is at
// its deterministic path before the accepted row is visible, so the first
// worker tick uploads and clones exactly once instead of failing on a missing
// file.
func TestSpeechCloneAdmissionStagesSampleBeforePickup(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	form := fixture.defaultCloneForm()
	status, created := fixture.createClone("overlap-op", form)
	if status != 202 {
		t.Fatalf("create: %d %v", status, created)
	}
	requestID := created["request_id"].(string)
	// The row is accepted, never prematurely interrupted.
	status, detail := fixture.cloneDetail(requestID)
	if status != 200 || detail["state"] != "accepted" {
		t.Fatalf("accepted state: %d %v", status, detail)
	}
	// The bytes are already staged when the row becomes visible; this is the
	// earliest instant a worker tick can observe the accepted row.
	staged, err := fixture.server.speechCloneSamplePath(requestID)
	if err != nil {
		t.Fatal(err)
	}
	if info, statErr := os.Stat(staged); statErr != nil || !info.Mode().IsRegular() {
		t.Fatalf("sample not staged before pickup: %v", statErr)
	}
	// The first worker round performs exactly one upload and one clone.
	fixture.server.processSpeechCloneJobs(context.Background())
	status, detail = fixture.cloneDetail(requestID)
	if status != 200 || detail["state"] != "ready" || detail["demo_state"] != "ready" {
		t.Fatalf("overlap did not complete: %d %v", status, detail)
	}
	if fixture.upstream.cloneUploadHits != 1 || fixture.upstream.cloneCreateHits != 1 {
		t.Fatalf("provider calls: upload=%d clone=%d", fixture.upstream.cloneUploadHits, fixture.upstream.cloneCreateHits)
	}
	// A later round never repeats the provider work.
	fixture.server.processSpeechCloneJobs(context.Background())
	if fixture.upstream.cloneUploadHits != 1 || fixture.upstream.cloneCreateHits != 1 {
		t.Fatalf("repeat round: upload=%d clone=%d", fixture.upstream.cloneUploadHits, fixture.upstream.cloneCreateHits)
	}
	// The private bytes are gone once the upload has consumed them.
	if entries, _ := os.ReadDir(fixture.server.Config.SpeechCloneTempDir); len(entries) != 0 {
		t.Fatalf("staged sample not cleaned: %d", len(entries))
	}
}

func TestSpeechCloneAcceptedWithoutSampleSettlesInterrupted(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	form := fixture.defaultCloneForm()
	status, created := fixture.createClone("interrupted-op", form)
	if status != 202 {
		t.Fatalf("create: %d %v", status, created)
	}
	requestID := created["request_id"].(string)
	clearSpeechCloneTempDirForTest(t, fixture.server.Config.SpeechCloneTempDir)
	fixture.server.processSpeechCloneJobs(context.Background())
	status, detail := fixture.cloneDetail(requestID)
	if status != 200 || detail["state"] != "failed" || detail["error_code"] != "speech_clone_interrupted" {
		t.Fatalf("accepted without sample: %d %v", status, detail)
	}
	if fixture.upstream.cloneUploadHits != 0 || fixture.upstream.cloneCreateHits != 0 {
		t.Fatalf("interrupted creation reached the provider: upload=%d clone=%d", fixture.upstream.cloneUploadHits, fixture.upstream.cloneCreateHits)
	}
}

// TestSpeechCloneRestartWithoutSampleSettlesInterrupted keeps the restart
// conclusion separate from the admission race: the private directory is cleared
// before the store reopens, so an accepted row cannot resume and the recovery
// step fails it without any provider call.
func TestSpeechCloneRestartWithoutSampleSettlesInterrupted(t *testing.T) {
	fixture := newSpeechFixtureIn(t)
	fixture.enableClone()
	form := fixture.defaultCloneForm()
	status, created := fixture.createClone("restart-interrupted-op", form)
	if status != 202 {
		t.Fatalf("create: %d %v", status, created)
	}
	requestID := created["request_id"].(string)
	clearSpeechCloneTempDirForTest(t, fixture.server.Config.SpeechCloneTempDir)
	fixture.server.Store.Close()
	store, err := Open(fixture.directory, fixture.keyFile)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer store.Close()
	var state, errorCode string
	if store.DB.QueryRow("SELECT state,error_code FROM speech_clone_jobs WHERE request_id=?", requestID).Scan(&state, &errorCode) != nil {
		t.Fatal("job read")
	}
	if state != "failed" || errorCode != "speech_clone_interrupted" {
		t.Fatalf("restart without sample: state=%s code=%s", state, errorCode)
	}
	var pending, reserved int
	if store.DB.QueryRow("SELECT pending,fee_reserved FROM admissions WHERE request_id=?", requestID).Scan(&pending, &reserved) != nil {
		t.Fatal("admission read")
	}
	if pending != 0 || reserved != 0 {
		t.Fatalf("admission not released: pending=%d reserved=%d", pending, reserved)
	}
	if fixture.upstream.cloneUploadHits != 0 || fixture.upstream.cloneCreateHits != 0 {
		t.Fatalf("restart recovery reached the provider: upload=%d clone=%d", fixture.upstream.cloneUploadHits, fixture.upstream.cloneCreateHits)
	}
}

// Abandoning an accepted creation removes its deterministic private sample, so
// no retry or later worker round can discover it.
func TestSpeechCloneAbandonRemovesPrivateSample(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	form := fixture.defaultCloneForm()
	status, created := fixture.createClone("abandon-op", form)
	if status != 202 {
		t.Fatalf("create: %d %v", status, created)
	}
	requestID := created["request_id"].(string)
	directory := fixture.server.Config.SpeechCloneTempDir
	if entries, _ := os.ReadDir(directory); len(entries) != 1 {
		t.Fatalf("expected one staged sample, got %d", len(entries))
	}
	status, abandoned := fixture.cloneAction("POST", "speech/clones/"+requestID+"/abandon", "", form)
	if status != 200 || abandoned["state"] != "failed" || abandoned["error_code"] != "speech_clone_abandoned" {
		t.Fatalf("abandon: %d %v", status, abandoned)
	}
	if entries, _ := os.ReadDir(directory); len(entries) != 0 {
		t.Fatalf("abandoned sample not removed: %d", len(entries))
	}
	fixture.server.processSpeechCloneJobs(context.Background())
	if fixture.upstream.cloneUploadHits != 0 {
		t.Fatal("abandoned creation reached the provider")
	}
}

func TestSpeechCloneDeletionFailureKeepsVoiceUsable(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	requestID, voiceID := fixture.readyClone("del-fail-create")
	form := fixture.defaultCloneForm()
	fixture.upstream.deleteVoiceCode = 401
	status, failed := fixture.cloneAction("POST", "speech/clones/"+requestID+"/deletion", "del-op-1", form)
	if status != 200 || failed["state"] != "delete_failed" || failed["delete_error_code"] != "provider_auth_failed" {
		t.Fatalf("delete failure: %d %v", status, failed)
	}
	// A failed delete leaves the voice usable.
	status, synthesized := fixture.synthesize("del-fail-synth", map[string]any{"alias": "voice", "voice_id": voiceID, "text": "删除失败后仍可朗读"})
	if status != 200 || synthesized["state"] != "success" {
		t.Fatalf("voice must stay usable: %d %v", status, synthesized)
	}
	// A new operation id retries and succeeds.
	fixture.upstream.deleteVoiceCode = 0
	status, deleted := fixture.cloneAction("POST", "speech/clones/"+requestID+"/deletion", "del-op-2", form)
	if status != 200 || deleted["state"] != "deleted" {
		t.Fatalf("delete retry: %d %v", status, deleted)
	}
}

func TestSpeechCloneDeleteUnknownBlocksSynthesisAndRetries(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	requestID, voiceID := fixture.readyClone("del-unknown-create")
	form := fixture.defaultCloneForm()
	fixture.upstream.deleteVoiceUnknown = true
	status, unknown := fixture.cloneAction("POST", "speech/clones/"+requestID+"/deletion", "del-unknown-1", form)
	if status != 200 || unknown["state"] != "delete_unknown" {
		t.Fatalf("delete unknown: %d %v", status, unknown)
	}
	status, blocked := fixture.synthesize("del-unknown-synth", map[string]any{"alias": "voice", "voice_id": voiceID, "text": "删除未知时禁止合成"})
	if status != 409 || speechErrorCode(blocked) != "voice_unavailable" || fixture.upstream.synthHits != 0 {
		t.Fatalf("delete_unknown must block synthesis before the provider: %d %v", status, blocked)
	}
	// Retrying delete is allowed with a new operation id.
	fixture.upstream.deleteVoiceUnknown = false
	status, deleted := fixture.cloneAction("POST", "speech/clones/"+requestID+"/deletion", "del-unknown-2", form)
	if status != 200 || deleted["state"] != "deleted" {
		t.Fatalf("delete retry after unknown: %d %v", status, deleted)
	}
}

func TestSpeechCloneSampleFileCleanupFailureIsVisibleAndRetried(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	requestID, _ := fixture.readyClone("cleanup-create")
	fixture.upstream.fileDeleteFail = true
	fixture.server.processSpeechCloneCleanup(context.Background())
	status, detail := fixture.cloneDetail(requestID)
	if status != 200 || detail["sample_file_state"] != "delete_failed" || detail["sample_file_error"] != "provider_auth_failed" {
		t.Fatalf("cleanup failure must stay visible: %d %v", status, detail)
	}
	// The next attempt is scheduled after the backoff, not in the same instant.
	fixture.server.processSpeechCloneCleanup(context.Background())
	if fixture.upstream.cloneFileDeletes != 1 {
		t.Fatal("cleanup retried before its backoff", fixture.upstream.cloneFileDeletes)
	}
	fixture.upstream.fileDeleteFail = false
	fixture.advance(31 * time.Second)
	if err := fixture.server.Store.advanceClock(); err != nil {
		t.Fatal("advance clock", err)
	}
	fixture.server.processSpeechCloneCleanup(context.Background())
	status, detail = fixture.cloneDetail(requestID)
	if status != 200 || detail["sample_file_state"] != "deleted" {
		t.Fatalf("cleanup retry: %d %v", status, detail)
	}
}

// TestSpeechCloneCleanupObservationIsGuarded locks the single-writer invariant
// for sample-file cleanup: an observation built from a stale job snapshot cannot
// advance the same row a second time. The guard covers both the cleanup state
// and the attempt counter, so a concurrent worker round or retry observation
// loses cleanly instead of double-counting attempts.
func TestSpeechCloneCleanupObservationIsGuarded(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	requestID, _ := fixture.readyClone("cleanup-guard")
	stale, err := speechCloneJobByID(fixture.server.Store.DB, requestID)
	if err != nil {
		t.Fatal(err)
	}
	if !fixture.server.recordSpeechCloneFileCleanup(stale, true, "", time.Time{}) {
		t.Fatal("first cleanup observation must win")
	}
	if fixture.server.recordSpeechCloneFileCleanup(stale, true, "", time.Time{}) {
		t.Fatal("a stale duplicate observation must lose its guard")
	}
	job, err := speechCloneJobByID(fixture.server.Store.DB, requestID)
	if err != nil {
		t.Fatal(err)
	}
	if job.SampleFileState != "deleted" || job.SampleFileAttempts != stale.SampleFileAttempts+1 {
		t.Fatalf("cleanup state: %s attempts=%d", job.SampleFileState, job.SampleFileAttempts)
	}
}

func TestSpeechCloneUnknownFeeStaysPendingAndReconciles(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	fixture.upstream.noCloneUsage = true
	requestID, _ := fixture.readyClone("unknown-fee-create")
	status, detail := fixture.cloneDetail(requestID)
	if status != 200 || detail["usage_characters"] != nil || detail["fee_source"] != "unknown" || detail["fee_status"] != "pending" {
		t.Fatalf("unknown fee must never be a confirmed zero: %d %v", status, detail)
	}
	if detail["fee_micro_usd"] != nil {
		t.Fatalf("unknown fee must not project an amount: %v", detail["fee_micro_usd"])
	}
	// The platform operator can reconcile a confirmed count with evidence; the
	// create row then shows the receipt-based amount and the clone fee source.
	status, reconciled := fixture.admin.call("POST", "speech/syntheses/"+requestID+"/reconciliation", map[string]any{"characters": 5, "reason": "provider receipt confirmed", "evidence": "operator ticket 182", "expected_revision": 0}, "clone-reconcile-1")
	if status != 200 {
		t.Fatalf("reconciliation: %d %v", status, reconciled)
	}
	status, detail = fixture.cloneDetail(requestID)
	if status != 200 || detail["confirmed_characters"] != float64(5) || detail["fee_source"] != "reconciliation" {
		t.Fatalf("reconciled fee: %d %v", status, detail)
	}
}

func TestSpeechCloneConfiguredVoicePriceIsASeparateEntry(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	// Configure an explicit per-voice price; 0 would be an explicit free voice,
	// while nil means configured-nothing.
	status, view := fixture.admin.call("GET", "models/voice/speech-clone", nil, "")
	if status != 200 {
		t.Fatal("config read", status)
	}
	status, _ = fixture.admin.call("PUT", "models/voice/speech-clone", map[string]any{"enabled": true, "candidates": []int64{1}, "voice_price_micro_usd": 7, "expected_revision": view["revision"]}, "clone-price")
	if status != 200 {
		t.Fatal("config price", status)
	}
	requestID, _ := fixture.readyClone("priced-create")
	status, detail := fixture.cloneDetail(requestID)
	if status != 200 || detail["fee_source"] != "provider_receipt+configured_voice_price" || detail["fee_micro_usd"] != "12" {
		t.Fatalf("combined fee source: %d %v", status, detail)
	}
	status, ledger := fixture.admin.call("GET", "workspace/requests/"+requestID+"?tenant="+fixture.tenant, nil, "")
	entries, _ := ledger["charge_entries"].([]any)
	if status != 200 || len(entries) != 2 {
		t.Fatalf("two distinguishable entries expected: %d %v", status, ledger["charge_entries"])
	}
	reasons := map[string]bool{}
	for _, entry := range entries {
		reasons[entry.(map[string]any)["reason"].(string)] = true
	}
	if !reasons["speech_clone_demo"] || !reasons["speech_clone_voice_fee"] {
		t.Fatalf("charge reasons: %v", reasons)
	}
}

// TestSpeechClonePrivateVoiceRefusedOnBackgroundEntry locks the shared
// voice-ownership seam between the clone capability and the two synthesis
// entries: the background long-text entry refuses a private voice before any
// provider call, and another member's voice is uniformly not_found.
func TestSpeechClonePrivateVoiceRefusedOnBackgroundEntry(t *testing.T) {
	fixture := newSpeechAsyncFixture(t)
	fixture.enableClone()
	form := fixture.defaultCloneForm()
	status, created := fixture.createClone("background-clone-op", form)
	if status != 202 {
		t.Fatalf("clone create: %d %v", status, created)
	}
	voiceID, _ := created["voice_id"].(string)
	input := map[string]any{"alias": "voice", "voice_id": voiceID, "input_mode": "text", "text": "后台不应使用专属音色"}

	status, refused := fixture.postAsyncAs(fixture.admin, fixture.tenant, fixture.keyID, "background-clone-1", input)
	if status != 409 || speechErrorCode(refused) != "voice_mode_unsupported" {
		t.Fatalf("background entry must refuse the private voice: %d %v", status, refused)
	}
	if submit, _, _, _ := fixture.upstream.counts(); submit != 0 {
		t.Fatalf("refused background submission reached the provider: %d", submit)
	}

	// A second member is a different creator: not_found, without the
	// voice-mode hint, and still no provider call.
	status, invite := fixture.admin.call("POST", "tenants/"+fixture.tenant+"/invitations", map[string]any{"account": "member@example.com", "role": "administrator"}, "")
	if status != 201 {
		t.Fatalf("member invite: %d %v", status, invite)
	}
	member := &consoleClient{test: t, server: fixture.server}
	if status, _ := member.call("POST", "invitations/accept", map[string]any{"token": invite["acceptance_token"], "password": "controlled-password-123"}, ""); status != 200 {
		t.Fatal("member accept")
	}
	if status, _ := member.call("POST", "login", map[string]any{"account": "member@example.com", "password": "controlled-password-123"}, ""); status != 200 {
		t.Fatal("member login")
	}
	status, denied := fixture.postAsyncAs(member, fixture.tenant, fixture.keyID, "background-clone-2", input)
	if status != 404 || speechErrorCode(denied) != "not_found" {
		t.Fatalf("another member must not use the private voice: %d %v", status, denied)
	}
	if submit, _, _, _ := fixture.upstream.counts(); submit != 0 {
		t.Fatalf("foreign background submission reached the provider: %d", submit)
	}
}
