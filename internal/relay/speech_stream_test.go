package relay

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Controlled MiniMax streamed surface (explicitly a test fixture, not a real
// supplier integration). It implements the documented SSE shape over the same
// injected transport seam the synchronous fixture uses: each event is written
// into an io.Pipe only when the product reads it, so "first audio before the
// terminal event" is an ordering assertion, not a timing guess. The real
// loopback service and browser journey are exercised by the fixed regression.
type streamUpstream struct {
	mu            sync.Mutex
	voiceHits     int
	synthHits     int
	lastPayload   map[string]any
	terminal      atomic.Bool
	cancels       atomic.Int64
	terminalAt    atomic.Int64
	mode          string
	release       chan struct{}
	terminalDelay time.Duration
	usage         int64
	noUsage       bool
}

func newStreamUpstream() *streamUpstream {
	return &streamUpstream{release: make(chan struct{}), usage: 5}
}

func event(status int, audio []byte, tail string) string {
	return fmt.Sprintf("data: {\"base_resp\":{\"status_code\":0},\"data\":{\"audio\":%q,\"status\":%d},\"trace_id\":\"controlled-trace\"%s}\n\n", hex.EncodeToString(audio), status, tail)
}

func (upstream *streamUpstream) RoundTrip(request *http.Request) (*http.Response, error) {
	data, _ := io.ReadAll(io.LimitReader(request.Body, 1<<20))
	var payload map[string]any
	_ = json.Unmarshal(data, &payload)
	if request.URL.Path == "/v1/get_voice" {
		upstream.mu.Lock()
		upstream.voiceHits++
		upstream.mu.Unlock()
		return response(200, "application/json", []byte(`{"base_resp":{"status_code":0},"system_voice":[{"voice_id":"male-qn-qingse","voice_name":"青涩青年音色"}]}`)), nil
	}
	if request.URL.Path != "/v1/t2a_v2" {
		return response(404, "application/json", []byte(`{"base_resp":{"status_code":404}}`)), nil
	}
	upstream.mu.Lock()
	upstream.synthHits++
	upstream.lastPayload = payload
	mode := upstream.mode
	release := upstream.release
	delay := upstream.terminalDelay
	usage := upstream.usage
	noUsage := upstream.noUsage
	upstream.mu.Unlock()
	if mode == "reject" {
		return response(200, "application/json", []byte(`{"base_resp":{"status_code":1026,"status_msg":"sensitive content"},"trace_id":"controlled-trace"}`)), nil
	}
	if mode == "http" {
		return response(500, "application/json", []byte(`{"base_resp":{"status_code":1000,"status_msg":"unavailable"}}`)), nil
	}
	reader, writer := io.Pipe()
	go func() {
		defer writer.Close()
		write := func(value string) bool {
			if _, err := io.WriteString(writer, value); err != nil {
				return false
			}
			return true
		}
		segment := []byte{0xff, 0xfb, 0x90, 0x64, 0x00, 0x00, 0x00, 0x00}
		segment2 := []byte{0xff, 0xfb, 0x91, 0x64, 0x01, 0x02, 0x03, 0x04}
		switch mode {
		case "bad_hex":
			write("data: {\"base_resp\":{\"status_code\":0},\"data\":{\"audio\":\"zz\",\"status\":1}}\n\n")
			return
		case "not_mp3":
			write(event(1, []byte{0x00, 0x01, 0x02, 0x03}, ""))
			return
		case "incomplete":
			write(event(1, segment, ""))
			return
		case "bad_status":
			write("data: {\"base_resp\":{\"status_code\":0},\"data\":{\"audio\":\"\",\"status\":7}}\n\n")
			return
		}
		if !write(event(1, segment, "")) {
			return
		}
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-request.Context().Done():
				upstream.cancels.Add(1)
				return
			}
		}
		select {
		case <-release:
		case <-request.Context().Done():
			upstream.cancels.Add(1)
			return
		}
		if !write(event(1, segment2, "")) {
			return
		}
		// The terminal event repeats the aggregated audio on purpose: the
		// product must ignore it once segments were emitted (double-audio guard).
		aggregated := append(append([]byte{}, segment...), segment2...)
		tail := fmt.Sprintf(",\"extra_info\":{\"audio_format\":\"mp3\",\"usage_characters\":%d}", usage)
		if noUsage {
			tail = ",\"extra_info\":{\"audio_format\":\"mp3\"}"
		}
		_ = write(event(2, aggregated, tail))
		upstream.terminal.Store(true)
		upstream.terminalAt.Store(time.Now().UnixMilli())
	}()
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader}, nil
}

func response(status int, contentType string, body []byte) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {contentType}}, Body: io.NopCloser(bytes.NewReader(body))}
}

// newSpeechStreamFixture builds an isolated installation whose single speech
// upstream is the controlled stream above.
func newSpeechStreamFixture(t *testing.T, upstream *streamUpstream) *speechFixture {
	t.Helper()
	return newSpeechStreamFixtureTTL(t, upstream, 0)
}

// newSpeechStreamFixtureTTL is the same controlled fixture with a test-only
// accepted-input TTL. A shorter lifetime lets the elapsed-time rule be exercised
// without a real fifteen-second wait; the wall clock stays independently
// injectable through fixture.advance.
func newSpeechStreamFixtureTTL(t *testing.T, upstream *streamUpstream, ttl time.Duration) *speechFixture {
	t.Helper()
	store, password := consoleInstallation(t)
	fixture := &speechFixture{test: t, clock: time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC), password: password}
	fixture.server = New(store, Config{Authority: "127.0.0.1:5544", Clock: fixture.now, Policy: Policy{Resolver: fixedResolver{[]netip.Addr{netip.MustParseAddr("8.8.8.8")}}}, SpeechStreamInterval: 5 * time.Millisecond, SpeechStreamTTL: ttl})
	fixture.server.client.Transport = upstream
	fixture.admin = &consoleClient{test: t, server: fixture.server}
	fixture.seed("https://speech.example/v1", "controlled-speech-token")
	return fixture
}

// streamCapture is a ResponseWriter that records the streamed body and signals
// the first audio write, so a test can assert forwarding before the upstream
// terminal event.
type streamCapture struct {
	mu     sync.Mutex
	header http.Header
	status int
	body   bytes.Buffer
	first  chan struct{}
	once   sync.Once
}

func newStreamCapture() *streamCapture {
	return &streamCapture{header: http.Header{}, status: 200, first: make(chan struct{})}
}

func (capture *streamCapture) Header() http.Header { return capture.header }
func (capture *streamCapture) WriteHeader(status int) {
	capture.mu.Lock()
	capture.status = status
	capture.mu.Unlock()
}
func (capture *streamCapture) Write(data []byte) (int, error) {
	capture.mu.Lock()
	written, err := capture.body.Write(data)
	capture.mu.Unlock()
	capture.once.Do(func() { close(capture.first) })
	return written, err
}
func (capture *streamCapture) Flush() {}

func (capture *streamCapture) result() (int, http.Header, []byte) {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	return capture.status, capture.header.Clone(), append([]byte(nil), capture.body.Bytes()...)
}

func (fixture *speechFixture) startStream(operation string) (int, map[string]any) {
	fixture.test.Helper()
	return fixture.synthesize(operation, map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "你好世界", "stream": true})
}

func (fixture *speechFixture) streamRequest(ctx context.Context, requestID string) *http.Request {
	fixture.test.Helper()
	request := httptest.NewRequest("GET", "http://127.0.0.1:5544/admin/api/speech/syntheses/"+requestID+"/stream?tenant="+fixture.tenant, nil).WithContext(ctx)
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.AddCookie(fixture.admin.cookie)
	return request
}

func (fixture *speechFixture) stopStream(requestID string) (int, map[string]any) {
	fixture.test.Helper()
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/speech/syntheses/"+requestID+"/stop?tenant="+fixture.tenant, bytes.NewReader([]byte("{}")))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.Header.Set("X-CSRF-Token", fixture.admin.csrf)
	request.AddCookie(fixture.admin.cookie)
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	var result map[string]any
	_ = json.Unmarshal(writer.Body.Bytes(), &result)
	return writer.Code, result
}

func (fixture *speechFixture) requestState(requestID string) (state, errorCode, audioState string, pending, running, charges int64) {
	fixture.test.Helper()
	err := fixture.server.Store.DB.QueryRow("SELECT coalesce(r.state,''),coalesce(r.error_code,''),coalesce(s.audio_state,''),coalesce(a.pending,0),coalesce(a.running,0),(SELECT count(*) FROM charge_entries e WHERE e.request_id=r.id) FROM requests r LEFT JOIN speech_syntheses s ON s.request_id=r.id LEFT JOIN admissions a ON a.request_id=r.id WHERE r.id=?", requestID).Scan(&state, &errorCode, &audioState, &pending, &running, &charges)
	if err != nil {
		fixture.test.Fatal(err)
	}
	return
}

func (fixture *speechFixture) upstreamLastSynthesis(upstream *streamUpstream) map[string]any {
	fixture.test.Helper()
	upstream.mu.Lock()
	defer upstream.mu.Unlock()
	copy := map[string]any{}
	for key, value := range upstream.lastPayload {
		copy[key] = value
	}
	return copy
}

func (fixture *speechFixture) principal() Principal {
	fixture.test.Helper()
	principal, err := fixture.server.Store.principal("platform-admin")
	if err != nil {
		fixture.test.Fatal(err)
	}
	return principal
}

func TestSpeechStreamForwardsFirstAudioBeforeTerminal(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("stream-first")
	if status != 200 || accepted["state"] != "started" || accepted["fee_status"] != "pending" || accepted["stream_url"] != "speech/syntheses/"+accepted["request_id"].(string)+"/stream" {
		t.Fatalf("stream acceptance: %d %v", status, accepted)
	}
	if accepted["usage_characters"] != nil || accepted["audio_state"] != "none" {
		t.Fatalf("acceptance must not claim usage or audio: %v", accepted)
	}
	if hits := upstream.synthHits; hits != 0 {
		t.Fatalf("acceptance must not call the provider, hits=%d", hits)
	}
	requestID := accepted["request_id"].(string)

	capture := newStreamCapture()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fixture.server.ServeHTTP(capture, fixture.streamRequest(ctx, requestID))
	}()
	select {
	case <-capture.first:
	case <-time.After(3 * time.Second):
		t.Fatal("first audio chunk was not forwarded")
	}
	if upstream.terminal.Load() {
		t.Fatal("first chunk arrived only after the upstream terminal event")
	}
	payload := fixture.upstreamLastSynthesis(upstream)
	if payload["stream"] != true || payload["output_format"] != "hex" {
		t.Fatalf("provider request must be streamed hex: %v", payload)
	}
	options, _ := payload["stream_options"].(map[string]any)
	if options["exclude_aggregated_audio"] != true {
		t.Fatalf("provider request must exclude aggregated audio: %v", payload)
	}
	firstPlay := time.Now().UnixMilli()
	close(upstream.release)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not terminate")
	}
	terminalAt := upstream.terminalAt.Load()
	if terminalAt == 0 || firstPlay > terminalAt {
		t.Fatalf("first audio (%d) must precede the upstream terminal (%d)", firstPlay, terminalAt)
	}
	code, header, body := capture.result()
	if code != 200 || header.Get("Content-Type") != "audio/mpeg" || header.Get("Content-Length") != "" {
		t.Fatalf("stream response: %d %q length=%q", code, header.Get("Content-Type"), header.Get("Content-Length"))
	}
	// The terminal aggregated audio is ignored: exactly the two segments are
	// stored and served, never doubled.
	expected := []byte{0xff, 0xfb, 0x90, 0x64, 0, 0, 0, 0, 0xff, 0xfb, 0x91, 0x64, 1, 2, 3, 4}
	if !bytes.Equal(body, expected) {
		t.Fatalf("streamed bytes must equal the emitted segments, got %d bytes", len(body))
	}
	state, errorCode, audioState, pending, running, charges := fixture.requestState(requestID)
	if state != "success" || errorCode != "" || audioState != "ready" || pending != 0 || running != 0 || charges != 1 {
		t.Fatalf("terminal ledger: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, errorCode, audioState, pending, running, charges)
	}
	var stored []byte
	if err := fixture.server.Store.DB.QueryRow("SELECT audio FROM speech_syntheses WHERE request_id=?", requestID).Scan(&stored); err != nil || !bytes.Equal(stored, expected) {
		t.Fatalf("stored audio must be the streamed segments: %v", err)
	}
	readback, readErr, readStatus := fixture.server.loadSpeechSynthesis(fixture.principal(), requestID)
	if readErr != "" || readStatus != 200 || readback["state"] != "success" || int64Value(readback["usage_characters"]) != 5 {
		t.Fatalf("terminal read-back: %d %s %v", readStatus, readErr, readback)
	}
}

func TestSpeechStreamStopCancelsUpstreamAndAllowsNextGeneration(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("stream-stop")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)
	capture := newStreamCapture()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fixture.server.ServeHTTP(capture, fixture.streamRequest(ctx, requestID))
	}()
	<-capture.first
	stopStatus, stopped := fixture.stopStream(requestID)
	if stopStatus != 200 || stopped["state"] != "stopped" || stopped["error_code"] != "stream_stopped" || stopped["audio_state"] != "none" {
		t.Fatalf("stop response: %d %v", stopStatus, stopped)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream handler did not end after stop")
	}
	if upstream.cancels.Load() == 0 {
		t.Fatal("stop must cancel the upstream request")
	}
	state, errorCode, audioState, pending, running, charges := fixture.requestState(requestID)
	if state != "stopped" || errorCode != "stream_stopped" || audioState != "none" || running != 0 || charges != 0 || pending != 1 {
		t.Fatalf("stopped ledger: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, errorCode, audioState, pending, running, charges)
	}
	// Repeated stop is idempotent and never charges twice.
	againStatus, again := fixture.stopStream(requestID)
	if againStatus != 200 || again["state"] != "stopped" {
		t.Fatalf("repeated stop: %d %v", againStatus, again)
	}
	if _, _, _, _, _, charges := fixture.requestState(requestID); charges != 0 {
		t.Fatal("repeated stop must not create a charge entry")
	}
	if noAudio := fixture.audio(requestID, nil); noAudio.Code == 200 || noAudio.Header().Get("Content-Type") == "audio/mpeg" {
		t.Fatal("stopped request must not serve partial audio")
	}
	// A new accepted generation completes normally right after the stop.
	upstream.mu.Lock()
	upstream.release = make(chan struct{})
	nextRelease := upstream.release
	upstream.mu.Unlock()
	close(nextRelease)
	secondStatus, second := fixture.startStream("stream-after-stop")
	if secondStatus != 200 {
		t.Fatalf("second accept: %d %v", secondStatus, second)
	}
	secondID := second["request_id"].(string)
	capture2 := newStreamCapture()
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		fixture.server.ServeHTTP(capture2, fixture.streamRequest(context.Background(), secondID))
	}()
	select {
	case <-secondDone:
	case <-time.After(5 * time.Second):
		t.Fatal("second stream did not finish")
	}
	if state, _, _, _, _, _ := fixture.requestState(secondID); state != "success" {
		t.Fatalf("second generation state=%s", state)
	}
}

// TestSpeechStreamStopSettlementOwnsBillingDecision exercises the stop
// settlement plan directly: a stop that already holds a provider receipt
// charges exactly once under speech_stopped and releases the pending marker, a
// stop without one keeps the lifecycle-decided unknown-fee marker, and a second
// settlement is a no-op. The complete decision is produced by the use case
// (charge via the accounting owner, pending via the policy owner), so storage
// only writes it (architecture review: saas_responsibilities).
func TestSpeechStreamStopSettlementOwnsBillingDecision(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("stream-stop-receipt")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)

	// No receipt: the policy owner keeps the unknown fee pending and the plan
	// carries no charge entry, so the page can never read a fabricated 0.
	unknown, err := fixture.server.speechStopSettlementFor(requestID, nil, true, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if unknown.Charge != nil || unknown.Pending != 1 {
		t.Fatalf("unknown receipt plan must keep pending and write no charge: %+v", unknown)
	}
	unbilled, err := fixture.server.speechStopSettlementFor(requestID, nil, false, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if unbilled.Charge != nil || unbilled.Pending != 0 {
		t.Fatalf("undispatched stop plan must release the admission: %+v", unbilled)
	}

	// Receipt received (stop racing a terminal event): the accounting owner
	// decides the exact character amounts from the snapshotted rates.
	characters := int64(7)
	plan, err := fixture.server.speechStopSettlementFor(requestID, &characters, true, "controlled-trace", 42)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Charge == nil || plan.Pending != 0 || plan.Charge.Characters != characters || plan.Charge.Reason != "speech_stopped" || plan.Charge.Evidence != "provider_usage_characters" {
		t.Fatalf("receipt plan: %+v charge=%+v", plan, plan.Charge)
	}
	wantCost, _ := microCharge(characters, 0, 500000, 0)
	wantFee, _ := microCharge(characters, 0, 1000000, 0)
	if plan.Charge.Cost != wantCost || plan.Charge.Fee != wantFee {
		t.Fatalf("charge amounts: got %d/%d want %d/%d", plan.Charge.Cost, plan.Charge.Fee, wantCost, wantFee)
	}
	projection, settled, err := fixture.server.settleSpeechStop(requestID, plan, fixture.now())
	if err != nil || !settled {
		t.Fatalf("settle: settled=%v err=%v", settled, err)
	}
	if projection["state"] != "stopped" || projection["fee_status"] != "confirmed" || projection["usage_characters"] != characters {
		t.Fatalf("stopped projection: %v", projection)
	}
	if projection["cost_micro_usd"] != formatMicro(wantCost) || projection["fee_micro_usd"] != formatMicro(wantFee) {
		t.Fatalf("stopped projection amounts: %v", projection)
	}
	state, errorCode, audioState, pending, running, charges := fixture.requestState(requestID)
	if state != "stopped" || errorCode != "stream_stopped" || audioState != "none" || pending != 0 || running != 0 || charges != 1 {
		t.Fatalf("stopped ledger: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, errorCode, audioState, pending, running, charges)
	}
	var reason, evidence string
	var charged int64
	if err := fixture.server.Store.DB.QueryRow("SELECT reason,evidence,characters FROM charge_entries WHERE request_id=?", requestID).Scan(&reason, &evidence, &charged); err != nil {
		t.Fatal(err)
	}
	if reason != "speech_stopped" || evidence != "provider_usage_characters" || charged != characters {
		t.Fatalf("charge entry: reason=%s evidence=%s characters=%d", reason, evidence, charged)
	}

	// A concurrent completion or repeated stop loses the guarded settlement and
	// must not write a second charge entry or reopen the request.
	replay, replayed, err := fixture.server.settleSpeechStop(requestID, plan, fixture.now())
	if err != nil || replayed || replay["state"] != "stopped" {
		t.Fatalf("repeated settlement: replayed=%v err=%v projection=%v", replayed, err, replay)
	}
	if _, _, _, _, _, charges := fixture.requestState(requestID); charges != 1 {
		t.Fatalf("repeated settlement must not charge twice: charges=%d", charges)
	}
}

func TestSpeechStreamClientDisconnectSettlesStopped(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("stream-disconnect")
	if status != 200 {
		t.Fatalf("accept: %d", status)
	}
	requestID := accepted["request_id"].(string)
	capture := newStreamCapture()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		fixture.server.ServeHTTP(capture, fixture.streamRequest(ctx, requestID))
	}()
	<-capture.first
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream handler did not end after the client disconnected")
	}
	if upstream.cancels.Load() == 0 {
		t.Fatal("client disconnect must cancel the upstream request")
	}
	state, errorCode, _, pending, running, charges := fixture.requestState(requestID)
	if state != "stopped" || errorCode != "stream_stopped" || running != 0 || charges != 0 || pending != 1 {
		t.Fatalf("disconnect ledger: state=%s code=%s pending=%d running=%d charges=%d", state, errorCode, pending, running, charges)
	}
}

func TestSpeechStreamFailureMatrix(t *testing.T) {
	cases := []struct {
		mode       string
		status     int
		code       string
		streamed   bool
		pendingFee bool
	}{
		{"reject", 502, "provider_content_rejected", false, false},
		{"http", 502, "provider_unavailable", false, false},
		{"incomplete", 200, "provider_stream_incomplete", true, true},
		{"bad_hex", 502, "provider_stream_invalid", false, true},
		{"not_mp3", 502, "provider_audio_invalid", false, true},
		{"bad_status", 502, "provider_stream_invalid", false, true},
	}
	for _, test := range cases {
		t.Run(test.mode, func(t *testing.T) {
			upstream := newStreamUpstream()
			upstream.mode = test.mode
			fixture := newSpeechStreamFixture(t, upstream)
			status, accepted := fixture.startStream("failure-" + test.mode)
			if status != 200 {
				t.Fatalf("accept: %d %v", status, accepted)
			}
			requestID := accepted["request_id"].(string)
			capture := newStreamCapture()
			fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), requestID))
			code, header, body := capture.result()
			if test.streamed {
				if code != 200 || header.Get("Content-Type") != "audio/mpeg" || len(body) == 0 {
					t.Fatalf("post-start failure must end the audio response: %d %q %d", code, header.Get("Content-Type"), len(body))
				}
			} else if code != test.status || header.Get("Content-Type") == "audio/mpeg" || len(body) == 0 {
				t.Fatalf("pre-stream failure must be JSON: %d %q %d", code, header.Get("Content-Type"), len(body))
			}
			state, errorCode, audioState, pending, running, charges := fixture.requestState(requestID)
			if state == "success" || audioState == "ready" || running != 0 || charges != 0 {
				t.Fatalf("failure ledger: state=%s audio=%s pending=%d running=%d charges=%d", state, audioState, pending, running, charges)
			}
			wantPending := int64(0)
			if test.pendingFee {
				wantPending = 1
			}
			if pending != wantPending || errorCode != test.code {
				t.Fatalf("failure classification: code=%s (want %s) pending=%d (want %d)", errorCode, test.code, pending, wantPending)
			}
			// Failure is recoverable: a new generation with a working upstream
			// is accepted again (same fixture switches mode and releases).
			upstream.mu.Lock()
			upstream.mode = ""
			upstream.release = make(chan struct{})
			release := upstream.release
			upstream.mu.Unlock()
			close(release)
			if next, projection := fixture.startStream("failure-retry-" + test.mode); next != 200 {
				t.Fatalf("retry accept: %d %v", next, projection)
			}
		})
	}
}

// TestSpeechStreamTTLFollowsElapsedTimeNotWallClock distinguishes real elapsed
// time from wall-clock changes. The TTL is real elapsed time: a backward wall
// adjustment must not extend a pending input past its lifetime, and a forward
// adjustment alone must not invalidate a still-fresh input. Both cases use the
// controlled upstream so an erroneous expiry/late fetch is observable as a
// provider hit or a missing charge.
func TestSpeechStreamTTLFollowsElapsedTimeNotWallClock(t *testing.T) {
	t.Run("rollback does not extend the TTL", func(t *testing.T) {
		upstream := newStreamUpstream()
		fixture := newSpeechStreamFixtureTTL(t, upstream, 80*time.Millisecond)
		status, accepted := fixture.startStream("stream-ttl-rollback")
		if status != 200 {
			t.Fatalf("accept: %d %v", status, accepted)
		}
		requestID := accepted["request_id"].(string)
		fixture.advance(-time.Hour)        // system wall clock rolls back after acceptance
		time.Sleep(200 * time.Millisecond) // real elapsed time exceeds the TTL
		fixture.server.cleanupSpeechStreams(context.Background())
		state, errorCode, audioState, pending, running, charges := fixture.requestState(requestID)
		if state != "canceled" || errorCode != "stream_not_opened" || audioState != "none" || pending != 0 || running != 0 || charges != 0 {
			t.Fatalf("ttl settlement after wall-clock rollback: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, errorCode, audioState, pending, running, charges)
		}
		if hits := upstream.synthHits; hits != 0 {
			t.Fatalf("unfetched input must never reach the provider: %d", hits)
		}
		// A late fetch after the elapsed TTL must not open an upstream stream.
		capture := newStreamCapture()
		fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), requestID))
		if hits := upstream.synthHits; hits != 0 {
			t.Fatalf("late fetch after rollback must not call the provider: %d", hits)
		}
		if _, _, _, _, _, charges := fixture.requestState(requestID); charges != 0 {
			t.Fatal("late fetch after elapsed TTL must not charge")
		}
	})

	t.Run("forward jump alone does not expire a fresh input", func(t *testing.T) {
		upstream := newStreamUpstream()
		fixture := newSpeechStreamFixtureTTL(t, upstream, 5*time.Second)
		status, accepted := fixture.startStream("stream-ttl-forward")
		if status != 200 {
			t.Fatalf("accept: %d %v", status, accepted)
		}
		requestID := accepted["request_id"].(string)
		fixture.advance(time.Hour) // wall clock jumps forward; no real time passed
		fixture.server.cleanupSpeechStreams(context.Background())
		state, errorCode, _, pending, running, charges := fixture.requestState(requestID)
		if state != "started" || errorCode != "" || pending != 0 || running != 1 || charges != 0 {
			t.Fatalf("wall-clock jump must not expire a fresh input: state=%s code=%s pending=%d running=%d charges=%d", state, errorCode, pending, running, charges)
		}
		// The still-fresh input is fetchable and the normal stream path did not
		// regress: one provider call, complete audio, no interruption.
		upstream.mu.Lock()
		upstream.release = make(chan struct{})
		release := upstream.release
		upstream.mu.Unlock()
		close(release)
		capture := newStreamCapture()
		fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), requestID))
		if state, errorCode, _, _, _, _ := fixture.requestState(requestID); state != "success" || errorCode != "" {
			t.Fatalf("stream after wall-clock jump: state=%s code=%s", state, errorCode)
		}
		if hits := upstream.synthHits; hits != 1 {
			t.Fatalf("normal stream must call the provider once: %d", hits)
		}
	})
}

func TestSpeechStreamTTLReleasesAdmissionWithoutFetch(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixtureTTL(t, upstream, 80*time.Millisecond)
	status, accepted := fixture.startStream("stream-ttl")
	if status != 200 {
		t.Fatalf("accept: %d", status)
	}
	requestID := accepted["request_id"].(string)
	time.Sleep(200 * time.Millisecond)
	fixture.server.cleanupSpeechStreams(context.Background())
	state, errorCode, audioState, pending, running, charges := fixture.requestState(requestID)
	if state != "canceled" || errorCode != "stream_not_opened" || audioState != "none" || pending != 0 || running != 0 || charges != 0 {
		t.Fatalf("ttl settlement: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, errorCode, audioState, pending, running, charges)
	}
	if hits := upstream.synthHits; hits != 0 {
		t.Fatalf("unfetched input must never reach the provider: %d", hits)
	}
	// The admitted slot is free again.
	close(upstream.release)
	if next, projection := fixture.startStream("stream-after-ttl"); next != 200 {
		t.Fatalf("generation after ttl: %d %v", next, projection)
	}
}

func TestSpeechStreamIdempotentReplayDoesNotOpenSecondStream(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("stream-replay")
	if status != 200 {
		t.Fatalf("accept: %d", status)
	}
	status, replay := fixture.startStream("stream-replay")
	if status != 200 || replay["request_id"] != accepted["request_id"] {
		t.Fatalf("replay: %d %v", status, replay)
	}
	if replay["stream_url"] != nil {
		t.Fatal("an idempotent replay must not hand out a second stream url")
	}
	close(upstream.release)
	capture := newStreamCapture()
	fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), accepted["request_id"].(string)))
	// The one-shot input was consumed by the first fetch, so a repeated fetch
	// is answered as unavailable rather than opening a second upstream stream.
	second := newStreamCapture()
	fixture.server.ServeHTTP(second, fixture.streamRequest(context.Background(), accepted["request_id"].(string)))
	if code, header, _ := second.result(); code == 200 && header.Get("Content-Type") == "audio/mpeg" {
		t.Fatal("repeated fetch must not open a second audio stream")
	}
}

func TestSpeechStreamTenantIsolationAndStopBeforeFetch(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("stream-isolation")
	if status != 200 {
		t.Fatalf("accept: %d", status)
	}
	requestID := accepted["request_id"].(string)
	// Stop before the fetch: no upstream call, no fee claim.
	stopStatus, stopped := fixture.stopStream(requestID)
	if stopStatus != 200 || stopped["state"] != "stopped" {
		t.Fatalf("stop before fetch: %d %v", stopStatus, stopped)
	}
	if state, _, _, pending, _, _ := fixture.requestState(requestID); state != "stopped" || pending != 0 {
		t.Fatalf("stop before fetch must release the admission: state=%s pending=%d", state, pending)
	}
	if hits := upstream.synthHits; hits != 0 {
		t.Fatalf("stop before fetch must not call the provider: %d", hits)
	}
	// The consumed input cannot be fetched afterwards.
	capture := newStreamCapture()
	fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), requestID))
	if code, header, _ := capture.result(); code == 200 && header.Get("Content-Type") == "audio/mpeg" {
		t.Fatal("stopped request must not stream")
	}

	// Cross-tenant callers cannot see the request through stream, stop or
	// read-back: every path answers 404 without disclosing existence.
	status, other := fixture.admin.call("POST", "tenants", map[string]any{"name": "Other stream tenant"}, "")
	if status != 201 {
		t.Fatal("other tenant", status)
	}
	otherTenant := other["id"].(string)
	status, invitation := fixture.admin.call("POST", "tenants/"+otherTenant+"/invitations", map[string]any{"account": "other-stream@controlled.example", "role": "administrator"}, "")
	if status != 201 {
		t.Fatal("other invitation", status)
	}
	person := &consoleClient{test: t, server: fixture.server}
	if status, _ := person.call("POST", "invitations/accept", map[string]any{"token": invitation["acceptance_token"], "password": "controlled-password-long"}, ""); status != 200 {
		t.Fatal("accept other", status)
	}
	if status, _ := person.call("POST", "login", map[string]any{"account": "other-stream@controlled.example", "password": "controlled-password-long"}, ""); status != 200 {
		t.Fatal("other login", status)
	}
	for _, path := range []string{
		"speech/syntheses/" + requestID + "?tenant=" + otherTenant,
		"speech/syntheses/" + requestID + "/stream?tenant=" + otherTenant,
	} {
		request := httptest.NewRequest("GET", "http://127.0.0.1:5544/admin/api/"+path, nil)
		request.Header.Set("Origin", "http://127.0.0.1:5544")
		request.AddCookie(person.cookie)
		writer := httptest.NewRecorder()
		fixture.server.ServeHTTP(writer, request)
		if writer.Code != 404 {
			t.Fatalf("cross-tenant %s: %d", path, writer.Code)
		}
	}
	stopRequest := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/speech/syntheses/"+requestID+"/stop?tenant="+otherTenant, bytes.NewReader([]byte("{}")))
	stopRequest.Header.Set("Content-Type", "application/json")
	stopRequest.Header.Set("Origin", "http://127.0.0.1:5544")
	stopRequest.Header.Set("X-CSRF-Token", person.csrf)
	stopRequest.AddCookie(person.cookie)
	stopWriter := httptest.NewRecorder()
	fixture.server.ServeHTTP(stopWriter, stopRequest)
	if stopWriter.Code != 404 {
		t.Fatalf("cross-tenant stop: %d", stopWriter.Code)
	}
}

// settleWindow is the state the stream goroutine owns between the provider
// call returning and its guarded settlement committing: the SSE body was
// established (billed) and the live session observed the receipt. It is the
// window QA-178-16-01 reported.
func settleWindow(t *testing.T, fixture *speechFixture, requestID string) {
	t.Helper()
	_, cancel := context.WithCancel(context.Background())
	fixture.server.speech.streams.begin(requestID, cancel, time.Now())
	fixture.server.speech.streams.markBilled(requestID)
	if billed, stopped := fixture.server.speech.streams.end(requestID); !billed || stopped {
		t.Fatalf("the established provider stream must be observed as billed: billed=%v stopped=%v", billed, stopped)
	}
}

// trackedSessions reports how many in-memory stream sessions the runtime still
// holds, so tests can pin tombstone cleanup.
func trackedSessions(fixture *speechFixture) int {
	fixture.server.speech.streams.mu.Lock()
	defer fixture.server.speech.streams.mu.Unlock()
	return len(fixture.server.speech.streams.sessions)
}

// injectSettlementFault fails every write to the requests table through the
// project's existing SQLite trigger fault-injection style.
func injectSettlementFault(t *testing.T, fixture *speechFixture) {
	t.Helper()
	if _, err := fixture.server.Store.DB.Exec(`CREATE TRIGGER settlement_fault BEFORE UPDATE ON requests BEGIN SELECT RAISE(FAIL,'controlled settlement fault'); END`); err != nil {
		t.Fatalf("inject settlement fault: %v", err)
	}
}

func clearSettlementFault(t *testing.T, fixture *speechFixture) {
	t.Helper()
	if _, err := fixture.server.Store.DB.Exec(`DROP TRIGGER settlement_fault`); err != nil {
		t.Fatalf("clear settlement fault: %v", err)
	}
}

// TestSpeechStreamStopAfterProviderReturnKeepsReceiptPending covers the AC-6/R7
// race QA-178-16-01: the provider stream has returned and the stream goroutine
// holds a receipt, but the guarded settlement has not committed. A stop in that
// window must not mistake the request for an unfetched input: the admission
// keeps the unknown fee pending instead of recording a confirmed zero, the late
// success settlement cannot reopen it, and the operator can still reconcile it.
func TestSpeechStreamStopAfterProviderReturnKeepsReceiptPending(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("stream-stop-window")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)
	settleWindow(t, fixture, requestID)

	stopStatus, stopped := fixture.stopStream(requestID)
	if stopStatus != 200 || stopped["state"] != "stopped" || stopped["fee_status"] != "pending" {
		t.Fatalf("stop in the settlement window: %d %v", stopStatus, stopped)
	}
	state, errorCode, audioState, pending, running, charges := fixture.requestState(requestID)
	if state != "stopped" || errorCode != "stream_stopped" || audioState != "none" || pending != 1 || running != 0 || charges != 0 {
		t.Fatalf("dispatched stop without a recorded receipt must stay pending: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, errorCode, audioState, pending, running, charges)
	}

	// The stream goroutine's late success settlement loses the guard; it must
	// neither charge nor reopen the terminal request.
	usage := int64(5)
	if _, settleErr := fixture.server.settleSpeechSynthesis(requestID, "speech-2.8-hd", 12, speechSynthesisResult{UsageCharacters: &usage, Billed: true, TraceID: "controlled-trace"}, nil, fixture.now()); !errors.Is(settleErr, errSettlementLost) {
		t.Fatalf("late success settlement must lose the guard: %v", settleErr)
	}
	fixture.server.speech.streams.complete(requestID)
	if remaining := trackedSessions(fixture); remaining != 0 {
		t.Fatalf("a settled stop must clear the tombstone: sessions=%d", remaining)
	}
	if state, _, _, pending, _, charges := fixture.requestState(requestID); state != "stopped" || pending != 1 || charges != 0 {
		t.Fatalf("late settlement rewrote the stopped request: state=%s pending=%d charges=%d", state, pending, charges)
	}
	reconcileStatus, reconciled := fixture.admin.call("POST", "speech/syntheses/"+requestID+"/reconciliation", map[string]any{"characters": 5, "reason": "controlled receipt after stop", "evidence": "controlled-not-supplier", "expected_revision": 0}, "stream-stop-window-reconcile")
	if reconcileStatus != 200 || reconciled["revision"] != float64(1) {
		t.Fatalf("reconcile window stop: %d %v", reconcileStatus, reconciled)
	}
}

// TestSpeechStreamStopBeforeCommitChargesKnownReceiptOnce covers the second
// D-7/R7 class, distinct from the unknown-fee case above: the provider already
// returned a valid terminal usage and the stream goroutine recorded it at end,
// then the stop settlement wins before the success transaction commits. The
// stop must write exactly one charge entry for the actual characters at the
// snapshotted rates, keep the request stopped with no audio, and the late
// success settlement must neither charge again nor reopen the request.
func TestSpeechStreamStopBeforeCommitChargesKnownReceiptOnce(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("stream-known-receipt-stop")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)
	// Model the handler after SynthesizeStream returned with a valid receipt:
	// the one-shot input is consumed and the live session observed the usage.
	if _, state := fixture.server.speech.streams.consume(requestID, fixture.principal().ID); state != "ok" {
		t.Fatalf("consume: %s", state)
	}
	_, cancel := context.WithCancel(context.Background())
	fixture.server.speech.streams.begin(requestID, cancel, time.Now())
	fixture.server.speech.streams.markBilled(requestID)
	characters := int64(5)
	receipt := speechStreamReceipt{Usage: &characters, Trace: "controlled-trace", DurationMS: 12}
	if billed, stopped := fixture.server.speech.streams.endWithReceipt(requestID, receipt); !billed || stopped {
		t.Fatalf("the established provider stream must be observed as billed: billed=%v stopped=%v", billed, stopped)
	}

	stopStatus, stopped := fixture.stopStream(requestID)
	if stopStatus != 200 || stopped["state"] != "stopped" || stopped["error_code"] != "stream_stopped" || stopped["fee_status"] != "confirmed" || stopped["audio_state"] != "none" {
		t.Fatalf("known-receipt stop: %d %v", stopStatus, stopped)
	}
	if stopped["usage_characters"] != float64(characters) {
		t.Fatalf("known-receipt stop must report the actual usage: %v", stopped["usage_characters"])
	}
	wantCost, _ := microCharge(characters, 0, 500000, 0)
	wantFee, _ := microCharge(characters, 0, 1000000, 0)
	if stopped["cost_micro_usd"] != formatMicro(wantCost) || stopped["fee_micro_usd"] != formatMicro(wantFee) {
		t.Fatalf("known-receipt stop amounts: %v", stopped)
	}
	state, errorCode, audioState, pending, running, charges := fixture.requestState(requestID)
	if state != "stopped" || errorCode != "stream_stopped" || audioState != "none" || pending != 0 || running != 0 || charges != 1 {
		t.Fatalf("known-receipt stop ledger: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, errorCode, audioState, pending, running, charges)
	}
	var reason, evidence string
	var charged, cost, fee int64
	if err := fixture.server.Store.DB.QueryRow("SELECT reason,evidence,characters,cost,fee FROM charge_entries WHERE request_id=?", requestID).Scan(&reason, &evidence, &charged, &cost, &fee); err != nil {
		t.Fatal(err)
	}
	if reason != "speech_stopped" || evidence != "provider_usage_characters" || charged != characters || cost != wantCost || fee != wantFee {
		t.Fatalf("known-receipt charge: reason=%s evidence=%s characters=%d cost=%d fee=%d", reason, evidence, charged, cost, fee)
	}

	// The late success settlement loses the guard: no second charge, no reopen.
	if _, settleErr := fixture.server.settleSpeechSynthesis(requestID, "speech-2.8-hd", 12, speechSynthesisResult{UsageCharacters: &characters, Billed: true, TraceID: "controlled-trace"}, nil, fixture.now()); !errors.Is(settleErr, errSettlementLost) {
		t.Fatalf("late success settlement must lose the guard: %v", settleErr)
	}
	if state, _, _, pending, _, charges := fixture.requestState(requestID); state != "stopped" || pending != 0 || charges != 1 {
		t.Fatalf("late settlement rewrote the known-receipt stop: state=%s pending=%d charges=%d", state, pending, charges)
	}
	if remaining := trackedSessions(fixture); remaining != 0 {
		t.Fatalf("a settled stop must clear the tombstone: sessions=%d", remaining)
	}

	// The stopped request cannot re-dispatch: a late fetch never reaches the
	// provider (its one-shot input was already consumed).
	capture := newStreamCapture()
	fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), requestID))
	if code, header, _ := capture.result(); code == 200 && header.Get("Content-Type") == "audio/mpeg" {
		t.Fatal("a stopped request must not stream again")
	}
	upstream.mu.Lock()
	hits := upstream.synthHits
	upstream.mu.Unlock()
	if hits != 0 {
		t.Fatalf("a known-receipt stop must not re-dispatch: %d", hits)
	}
}

// TestSpeechStreamSuccessWinsBeforeStop pins the opposite order: the success
// settlement commits before the stop arrives, so the stop must return the
// completed request unchanged instead of rewriting it as stopped or charging
// twice.
func TestSpeechStreamSuccessWinsBeforeStop(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("stream-success-wins")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)
	settleWindow(t, fixture, requestID)
	usage := int64(5)
	projection, err := fixture.server.settleSpeechSynthesis(requestID, "speech-2.8-hd", 12, speechSynthesisResult{UsageCharacters: &usage, Billed: true, TraceID: "controlled-trace"}, nil, fixture.now())
	if err != nil || projection["state"] != "success" {
		t.Fatalf("success settlement: %v %v", err, projection)
	}
	stopStatus, stopped := fixture.stopStream(requestID)
	if stopStatus != 200 || stopped["state"] != "success" || stopped["fee_status"] != "confirmed" {
		t.Fatalf("stop after success must return the completed request: %d %v", stopStatus, stopped)
	}
	state, _, _, pending, running, charges := fixture.requestState(requestID)
	if state != "success" || pending != 0 || running != 0 || charges != 1 {
		t.Fatalf("stop after success rewrote the ledger: state=%s pending=%d running=%d charges=%d", state, pending, running, charges)
	}
	if remaining := trackedSessions(fixture); remaining != 0 {
		t.Fatalf("a terminal success must clear the session: sessions=%d", remaining)
	}
}

// TestSpeechStreamFailureWinsBeforeStop pins the failure order: a stream body
// that was established keeps the unknown fee pending after the failure commits,
// and a stop arriving afterwards returns that terminal state unchanged.
func TestSpeechStreamFailureWinsBeforeStop(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("stream-failure-wins")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)
	settleWindow(t, fixture, requestID)
	failure := &speechProviderFailure{Code: "provider_stream_incomplete", Message: "stream ended without a terminal event", Billed: true}
	if _, err := fixture.server.settleSpeechSynthesis(requestID, "speech-2.8-hd", 12, speechSynthesisResult{Billed: true, TraceID: "controlled-trace"}, failure, fixture.now()); err != nil {
		t.Fatalf("failure settlement: %v", err)
	}
	stopStatus, stopped := fixture.stopStream(requestID)
	if stopStatus != 200 || stopped["state"] != "upstream_failed" || stopped["fee_status"] != "pending" {
		t.Fatalf("stop after failure must return the failed request: %d %v", stopStatus, stopped)
	}
	state, errorCode, _, pending, running, charges := fixture.requestState(requestID)
	if state != "upstream_failed" || errorCode != "provider_stream_incomplete" || pending != 1 || running != 0 || charges != 0 {
		t.Fatalf("stop after failure rewrote the ledger: state=%s code=%s pending=%d running=%d charges=%d", state, errorCode, pending, running, charges)
	}
	if remaining := trackedSessions(fixture); remaining != 0 {
		t.Fatalf("a terminal failure must clear the session: sessions=%d", remaining)
	}
}

// TestSpeechStreamSettlementFailureRetainsDispatchedReceiptPending injects a
// real write fault (SQLite trigger, the project's existing fault style) into a
// streamed success settlement. The request stays 'started', but the dispatched
// fact must survive the failed transaction: after the fault is cleared a stop
// settles it as stopped with the unknown fee still pending, never a confirmed
// zero; the provider is not called twice and the operator can still reconcile.
func TestSpeechStreamSettlementFailureRetainsDispatchedReceiptPending(t *testing.T) {
	upstream := newStreamUpstream()
	upstream.noUsage = true // no valid terminal usage: the unknown-fee class
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("stream-settlement-failure")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)
	close(upstream.release)
	injectSettlementFault(t, fixture)
	capture := newStreamCapture()
	fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), requestID))
	if code, header, body := capture.result(); code != 200 || header.Get("Content-Type") != "audio/mpeg" || len(body) == 0 {
		t.Fatalf("audio delivery must survive a settlement-only failure: %d %q %d", code, header.Get("Content-Type"), len(body))
	}
	if state, _, _, pending, running, charges := fixture.requestState(requestID); state != "started" || pending != 0 || running != 1 || charges != 0 {
		t.Fatalf("failed settlement must leave the request started: state=%s pending=%d running=%d charges=%d", state, pending, running, charges)
	}
	if remaining := trackedSessions(fixture); remaining != 1 {
		t.Fatalf("the dispatched fact must be retained after the failed settlement: sessions=%d", remaining)
	}

	clearSettlementFault(t, fixture)
	stopStatus, stopped := fixture.stopStream(requestID)
	if stopStatus != 200 || stopped["state"] != "stopped" || stopped["fee_status"] != "pending" {
		t.Fatalf("stop after the fault cleared: %d %v", stopStatus, stopped)
	}
	state, errorCode, audioState, pending, running, charges := fixture.requestState(requestID)
	if state != "stopped" || errorCode != "stream_stopped" || audioState != "none" || pending != 1 || running != 0 || charges != 0 {
		t.Fatalf("retained stop ledger: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, errorCode, audioState, pending, running, charges)
	}
	if remaining := trackedSessions(fixture); remaining != 0 {
		t.Fatalf("a terminal stop must clear the retained session: sessions=%d", remaining)
	}
	upstream.mu.Lock()
	hits := upstream.synthHits
	upstream.mu.Unlock()
	if hits != 1 {
		t.Fatalf("retaining the settlement must not call the provider again: %d", hits)
	}
	reconcileStatus, reconciled := fixture.admin.call("POST", "speech/syntheses/"+requestID+"/reconciliation", map[string]any{"characters": 7, "reason": "controlled receipt after failed settlement", "evidence": "controlled-not-supplier", "expected_revision": 0}, "stream-settlement-failure-reconcile")
	if reconcileStatus != 200 || reconciled["revision"] != float64(1) {
		t.Fatalf("reconcile retained stop: %d %v", reconcileStatus, reconciled)
	}
	if state, _, _, pending, _, charges := fixture.requestState(requestID); state != "stopped" || pending != 0 || charges != 1 {
		t.Fatalf("reconciled retained stop: state=%s pending=%d charges=%d", state, pending, charges)
	}
}

// TestSpeechStreamSettlementRetrySettlesRetainedStream pins the bounded retry:
// while the write fault persists the cleanup sweep keeps the tombstone and the
// request started; once it is cleared the next sweep settles the request as
// stopped with the unknown fee pending and removes the session. No provider call
// is repeated.
func TestSpeechStreamSettlementRetrySettlesRetainedStream(t *testing.T) {
	upstream := newStreamUpstream()
	upstream.noUsage = true // no valid terminal usage: the unknown-fee class
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("stream-settlement-retry")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)
	close(upstream.release)
	injectSettlementFault(t, fixture)
	fixture.server.ServeHTTP(newStreamCapture(), fixture.streamRequest(context.Background(), requestID))

	// The retry itself still fails: the tombstone must be kept for the next round.
	fixture.server.cleanupSpeechStreams(context.Background())
	if remaining := trackedSessions(fixture); remaining != 1 {
		t.Fatalf("a failing retry must keep the tombstone: sessions=%d", remaining)
	}
	if state, _, _, _, running, _ := fixture.requestState(requestID); state != "started" || running != 1 {
		t.Fatalf("failing retry must leave the request started: state=%s running=%d", state, running)
	}

	clearSettlementFault(t, fixture)
	fixture.server.cleanupSpeechStreams(context.Background())
	state, errorCode, _, pending, running, charges := fixture.requestState(requestID)
	if state != "stopped" || errorCode != "stream_stopped" || pending != 1 || running != 0 || charges != 0 {
		t.Fatalf("retry settlement: state=%s code=%s pending=%d running=%d charges=%d", state, errorCode, pending, running, charges)
	}
	if remaining := trackedSessions(fixture); remaining != 0 {
		t.Fatalf("a settled retry must clear the session: sessions=%d", remaining)
	}
	upstream.mu.Lock()
	hits := upstream.synthHits
	upstream.mu.Unlock()
	if hits != 1 {
		t.Fatalf("the retry must not call the provider again: %d", hits)
	}
	// A repeated stop returns the already-terminal projection without charging.
	stopStatus, stopped := fixture.stopStream(requestID)
	if stopStatus != 200 || stopped["state"] != "stopped" {
		t.Fatalf("stop after retry settlement: %d %v", stopStatus, stopped)
	}
	if _, _, _, _, _, charges := fixture.requestState(requestID); charges != 0 {
		t.Fatalf("repeated stop after retry must not charge: %d", charges)
	}
}

// TestSpeechStreamStopBetweenCheckAndFetchNeverStartsUpstream repeats the
// pre-registration window: the stop settles after the fetch's last state read
// and before the session is registered, then the paused fetch resumes. The
// stopped request must refuse to register, must not start upstream synthesis
// and must not gain a charge, while the stop keeps its zero-fee terminal state.
func TestSpeechStreamStopBetweenCheckAndFetchNeverStartsUpstream(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	defer func() { fixture.server.Config.SpeechStreamPreDispatch = nil }()
	for round := 0; round < 5; round++ {
		status, accepted := fixture.startStream(fmt.Sprintf("stream-stop-between-check-%d", round))
		if status != 200 {
			t.Fatalf("round %d accept: %d %v", round, status, accepted)
		}
		requestID := accepted["request_id"].(string)
		reached, resume := make(chan struct{}), make(chan struct{})
		fixture.server.Config.SpeechStreamPreDispatch = func() {
			close(reached)
			<-resume
		}
		capture := newStreamCapture()
		done := make(chan struct{})
		go func() {
			defer close(done)
			fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), requestID))
		}()
		select {
		case <-reached:
		case <-time.After(3 * time.Second):
			t.Fatalf("round %d fetch never reached the pre-registration window", round)
		}
		// The stop fully settles while the fetch is paused after its last state
		// read and before it registers a live session.
		stopStatus, stopped := fixture.stopStream(requestID)
		if stopStatus != 200 || stopped["state"] != "stopped" || stopped["fee_status"] != "confirmed" {
			t.Fatalf("round %d stop: %d %v", round, stopStatus, stopped)
		}
		// Release the controlled upstream so a regression becomes an observable
		// provider hit instead of a hanging test.
		upstream.mu.Lock()
		upstream.release = make(chan struct{})
		release := upstream.release
		upstream.mu.Unlock()
		close(release)
		close(resume)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d fetch did not resume", round)
		}
		if code, header, body := capture.result(); code != 409 || header.Get("Content-Type") == "audio/mpeg" || len(body) == 0 {
			t.Fatalf("round %d stopped fetch must answer JSON 409: %d %q %d", round, code, header.Get("Content-Type"), len(body))
		}
		upstream.mu.Lock()
		hits := upstream.synthHits
		upstream.mu.Unlock()
		if hits != 0 {
			t.Fatalf("round %d stopped request must never start upstream synthesis: %d", round, hits)
		}
		state, errorCode, _, pending, running, charges := fixture.requestState(requestID)
		if state != "stopped" || errorCode != "stream_stopped" || pending != 0 || running != 0 || charges != 0 {
			t.Fatalf("round %d stopped ledger: state=%s code=%s pending=%d running=%d charges=%d", round, state, errorCode, pending, running, charges)
		}
		if remaining := trackedSessions(fixture); remaining != 0 {
			t.Fatalf("round %d stop intent must be cleared: sessions=%d", round, remaining)
		}
	}
}

// TestSpeechStreamRetainedSessionRetentionBound pins the runtime bound: a
// finished session whose settlement is still in flight is never swept, a
// retained one is retried, and one past the retention bound is dropped so a
// permanently failing storage cannot grow the in-memory table without limit.
func TestSpeechStreamRetainedSessionRetentionBound(t *testing.T) {
	runtime := &speechStreamRuntime{}
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	runtime.begin("retained", cancel, time.Now())
	runtime.markBilled("retained")
	runtime.end("retained")
	if retry, expired := runtime.unsettled(time.Now().Add(2*speechStreamSettlementRetention), speechStreamSettlementRetention); len(retry) != 0 || len(expired) != 0 {
		t.Fatalf("a session whose settlement is still in flight must not be swept: retry=%d expired=%d", len(retry), len(expired))
	}
	runtime.retain("retained")
	retry, expired := runtime.unsettled(time.Now(), speechStreamSettlementRetention)
	if len(retry) != 1 || retry[0].RequestID != "retained" || !retry[0].Billed || len(expired) != 0 {
		t.Fatalf("retained session retry: %+v expired=%v", retry, expired)
	}
	retry, expired = runtime.unsettled(time.Now().Add(speechStreamSettlementRetention+time.Second), speechStreamSettlementRetention)
	if len(retry) != 0 || len(expired) != 1 || expired[0] != "retained" {
		t.Fatalf("retention bound: retry=%+v expired=%v", retry, expired)
	}
	runtime.mu.Lock()
	remaining := len(runtime.sessions)
	runtime.mu.Unlock()
	if remaining != 0 {
		t.Fatalf("an expired tombstone must be dropped: sessions=%d", remaining)
	}
}

func TestSpeechStreamSyncEntryStillReturnsCompleteAudio(t *testing.T) {
	fixture := newSpeechFixture(t)
	status, result := fixture.synthesize("sync-regression", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "同步回归"})
	if status != 200 || result["state"] != "success" || result["audio_state"] != "ready" || result["stream_url"] != nil {
		t.Fatalf("sync entry regressed: %d %v", status, result)
	}
	if fixture.upstream.lastSynth["stream"] != false {
		t.Fatal("sync entry must keep stream=false")
	}
}
