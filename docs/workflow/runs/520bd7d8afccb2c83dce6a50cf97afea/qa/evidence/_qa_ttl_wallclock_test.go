package relay

// QA-owned acceptance probe (Issue #178, QA execution 16). It is added to the
// package through `go test -overlay` and is not part of the candidate source.
// It repeats the wall-clock rollback scenario at the *production* default TTL
// (fifteen seconds) with real elapsed time, so acceptance does not rely only
// on a shortened test-only lifetime.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestQASpeechStreamDefaultTTLWallClockRollback(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixtureTTL(t, upstream, 0) // zero resolves to the product default (15s)
	if got := fixture.server.speech.streams.lifetime(); got != 15*time.Second {
		t.Fatalf("product default TTL must be 15s, got %s", got)
	}
	status, accepted := fixture.startStream("qa-ttl-default-rollback")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)

	// Simulate the host wall clock rolling back one hour after acceptance. The
	// store's authoritative wall clock (used by billing) moves; the accepted
	// input TTL must keep following real elapsed time.
	fixture.advance(-time.Hour)
	time.Sleep(15500 * time.Millisecond)

	fixture.server.cleanupSpeechStreams(context.Background())
	state, errorCode, audioState, pending, running, charges := fixture.requestState(requestID)
	if state != "canceled" || errorCode != "stream_not_opened" || audioState != "none" || pending != 0 || running != 0 || charges != 0 {
		t.Fatalf("ttl settlement after wall-clock rollback: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, errorCode, audioState, pending, running, charges)
	}
	if hits := upstream.synthHits; hits != 0 {
		t.Fatalf("unfetched input must never reach the provider: %d", hits)
	}

	// A late fetch after the real TTL must not open an upstream call or charge.
	capture := newStreamCapture()
	fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), requestID))
	if hits := upstream.synthHits; hits != 0 {
		t.Fatalf("late fetch after rollback must not call the provider: %d", hits)
	}
	if _, _, _, _, _, lateCharges := fixture.requestState(requestID); lateCharges != 0 {
		t.Fatalf("late fetch after elapsed TTL must not charge: %d", lateCharges)
	}

	// The admission slot is free: the next generation is accepted.
	close(upstream.release)
	if next, projection := fixture.startStream("qa-after-ttl"); next != 200 {
		t.Fatalf("generation after ttl: %d %v", next, projection)
	}
}

// TestQASpeechStreamStoppedUnknownUsageIsReconcilable verifies the AC-6
// operator path for a stopped stream with no provider receipt: the unknown fee
// stays pending (never zero), and the platform can record the authoritative
// characters, which writes one charge entry and releases the pending marker.
func TestQASpeechStreamStoppedUnknownUsageIsReconcilable(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("qa-stopped-reconcile")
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
	if stopStatus, stopped := fixture.stopStream(requestID); stopStatus != 200 || stopped["state"] != "stopped" {
		t.Fatalf("stop: %d %v", stopStatus, stopped)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("stream handler did not end after stop")
	}
	state, _, _, pending, running, charges := fixture.requestState(requestID)
	if state != "stopped" || pending != 1 || running != 0 || charges != 0 {
		t.Fatalf("stopped unknown fee: state=%s pending=%d running=%d charges=%d", state, pending, running, charges)
	}
	reconcileStatus, reconciled := fixture.admin.call("POST", "speech/syntheses/"+requestID+"/reconciliation", map[string]any{"characters": 7, "reason": "QA operator receipt", "evidence": "qa-controlled-not-supplier", "expected_revision": 0}, "qa-reconcile-stopped")
	if reconcileStatus != 200 || reconciled["revision"] != float64(1) {
		t.Fatalf("reconcile stopped: %d %v", reconcileStatus, reconciled)
	}
	state, _, _, pending, running, charges = fixture.requestState(requestID)
	if state != "stopped" || pending != 0 || running != 0 || charges != 1 {
		t.Fatalf("reconciled stopped: state=%s pending=%d running=%d charges=%d", state, pending, running, charges)
	}
	var fee, characters int64
	if err := fixture.server.Store.DB.QueryRow("SELECT coalesce(sum(fee),0), coalesce(sum(characters),0) FROM charge_entries WHERE request_id=?", requestID).Scan(&fee, &characters); err != nil || fee != 7 || characters != 7 {
		t.Fatalf("reconciled charge: fee=%d characters=%d err=%v", fee, characters, err)
	}
}

// qaIdleUpstream stalls the SSE body until the product cancels its request
// context, mimicking a real transport whose stalled read is released by the
// client context. It is a controlled fixture, not a supplier.
type qaIdleUpstream struct {
	mu   sync.Mutex
	hits int
}

func (upstream *qaIdleUpstream) RoundTrip(request *http.Request) (*http.Response, error) {
	upstream.mu.Lock()
	upstream.hits++
	upstream.mu.Unlock()
	reader, writer := io.Pipe()
	go func() {
		<-request.Context().Done()
		writer.CloseWithError(context.Canceled)
	}()
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: reader}, nil
}

// TestQASpeechStreamIdleTimeoutStaysUnknown verifies AC-5's timeout branch on
// the streamed entry: a provider that never sends an event is classified as
// provider_timeout, no audio or success is recorded, and the possibly billed
// fee stays pending instead of being reported as zero.
func TestQASpeechStreamIdleTimeoutStaysUnknown(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	idle := &qaIdleUpstream{}
	fixture.server.client.Transport = idle
	status, accepted := fixture.startStream("qa-stream-idle-timeout")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)
	writer := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fixture.server.ServeHTTP(writer, fixture.streamRequest(context.Background(), requestID))
	}()
	select {
	case <-done:
	case <-time.After(40 * time.Second):
		t.Fatal("stream handler did not end after the idle timeout")
	}
	if writer.Code != 504 || writer.Header().Get("Content-Type") == "audio/mpeg" {
		t.Fatalf("timeout answer: %d %q", writer.Code, writer.Header().Get("Content-Type"))
	}
	state, errorCode, audioState, pending, running, charges := fixture.requestState(requestID)
	if state != "timeout" || errorCode != "provider_timeout" || audioState != "none" || pending != 1 || running != 0 || charges != 0 {
		t.Fatalf("timeout ledger: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, errorCode, audioState, pending, running, charges)
	}
	upstream.mu.Lock()
	hits := idle.hits
	upstream.mu.Unlock()
	if hits != 1 {
		t.Fatalf("one streamed submission reaches the provider once: %d", hits)
	}
}

// TestQASpeechStreamStopAfterProviderReturnKeepsReceiptUnknown models the
// concurrency window inside streamSpeechSynthesis: the provider call has
// returned (the SSE body was established and billed) and the live session is
// unregistered, but the guarded success settlement has not committed yet. A
// stop POST that reaches requestStop in this window currently sees no session
// (billed=false) and settles 'stopped' with pending=0, discarding the receipt
// that the stream goroutine already holds. Per AC-6/R7 an unknown fee after a
// dispatched call must stay pending, never become a confirmed zero.
func TestQASpeechStreamStopAfterProviderReturnKeepsReceiptUnknown(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("qa-stop-after-provider-return")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)

	// Reproduce the handler's exact state after SynthesizeStream returned a
	// receipt and before settleSpeechSynthesis commits.
	_, cancel := context.WithCancel(context.Background())
	fixture.server.speech.streams.begin(requestID, cancel, time.Now())
	fixture.server.speech.streams.markBilled(requestID)
	if billed, _ := fixture.server.speech.streams.end(requestID); !billed {
		t.Fatal("the established provider stream must be marked billed")
	}
	stopStatus, stopped := fixture.stopStream(requestID)
	if stopStatus != 200 || stopped["state"] != "stopped" {
		t.Fatalf("stop in the settlement window: %d %v", stopStatus, stopped)
	}
	state, errorCode, _, pending, running, charges := fixture.requestState(requestID)
	t.Logf("QA_RACE_RESULT state=%s code=%s pending=%d running=%d charges=%d projection_fee_status=%v", state, errorCode, pending, running, charges, stopped["fee_status"])
	if pending != 1 {
		t.Fatalf("a dispatched stop without a recorded receipt must stay pending (AC-6/R7), got pending=%d charges=%d", pending, charges)
	}
}
