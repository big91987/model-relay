package relay

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// These tests pin the single-candidate cooldown recovery contract: a stream
// interrupted after it started cools its candidate, the next request is
// rejected before touching any upstream with an executable Retry-After, and
// the candidate becomes routable again purely by the clock. They also pin the
// adjacent cases that must not be mistaken for cooling (protocol error,
// client cancel, permanent unavailability, healthy secondary candidate).

const coolingRecoveredFrame = "data: {\"choices\":[{\"delta\":{\"content\":\"recovered\"}}]}\n\n"

// interruptReader delivers one buffered chunk and then fails the read, which
// is how a transport interruption reaches the relay after the response was
// already committed downstream.
type interruptReader struct {
	data []byte
}

func (reader *interruptReader) Read(target []byte) (int, error) {
	if len(reader.data) > 0 {
		copied := copy(target, reader.data)
		reader.data = reader.data[copied:]
		return copied, nil
	}
	return 0, errors.New("controlled upstream stream interruption")
}

func (reader *interruptReader) Close() error { return nil }

func sseResponse(body io.ReadCloser) *http.Response {
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: body}
}

func requestErrorCode(t *testing.T, body []byte) string {
	t.Helper()
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		t.Fatalf("error envelope: %v (%s)", err, body)
	}
	return envelope.Error.Code
}

func fixtureRecord(t *testing.T, value *fixture, id string) Record {
	t.Helper()
	var record Record
	decode(t, value.admin(t, "GET", "requests/"+id, nil), &record)
	return record
}

func cooledDecision(record Record) bool {
	for _, decision := range record.Decisions {
		if decision.Reason == "cooling" && decision.Cooldown != nil {
			return true
		}
	}
	return false
}

func TestStreamCooldownRealHTTPRetryContract(t *testing.T) {
	var calls atomic.Int64
	value := newFixture(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) == 1 {
			io.WriteString(writer, terminalChunk)
			writer.(http.Flusher).Flush()
			// Let the relay commit the frame to the client before the
			// connection is destroyed, so this is an interrupted started
			// stream rather than a pre-response transport failure.
			time.Sleep(50 * time.Millisecond)
			connection, _, err := writer.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("controlled hijack: %v", err)
				return
			}
			if tcp, ok := connection.(*net.TCPConn); ok {
				_ = tcp.SetLinger(0)
			}
			_ = connection.Close()
			return
		}
		io.WriteString(writer, coolingRecoveredFrame+"data: [DONE]\n\n")
	})
	value.server.Config.Cooldown = 10 * time.Second
	var clock atomic.Int64
	base := time.Now()
	clock.Store(base.UnixNano())
	value.server.latencyClock = func() time.Time { return time.Unix(0, clock.Load()) }

	first := value.call(t, streaming)
	firstBody, err := io.ReadAll(first.Body)
	first.Body.Close()
	if err != nil || first.StatusCode != 200 || !strings.Contains(string(firstBody), "controlled") {
		t.Fatalf("started stream not interrupted downstream: status=%d err=%v body=%s", first.StatusCode, err, firstBody)
	}
	firstID := first.Header.Get("X-Request-ID")
	firstRecord := fixtureRecord(t, value, firstID)
	if firstRecord.State != "stream_interrupted" || firstRecord.Code != "stream_interrupted" || len(firstRecord.Attempts) != 1 || firstRecord.SuccessfulUpstream != nil {
		t.Fatalf("interrupted stream terminal: state=%s code=%s attempts=%d success=%v", firstRecord.State, firstRecord.Code, len(firstRecord.Attempts), firstRecord.SuccessfulUpstream)
	}

	// AC-1: inside the window the new request is rejected before any upstream
	// call, with an executable retry delay and its own rejected record.
	second := value.call(t, streaming)
	secondBody, _ := io.ReadAll(second.Body)
	second.Body.Close()
	if second.StatusCode != 503 || requestErrorCode(t, secondBody) != "upstream_cooling" {
		t.Fatalf("window rejection: status=%d body=%s", second.StatusCode, secondBody)
	}
	if second.Header.Get("Retry-After") != "10" {
		t.Fatalf("retry-after: %q", second.Header.Get("Retry-After"))
	}
	secondID := second.Header.Get("X-Request-ID")
	if secondID == "" || secondID == firstID || calls.Load() != 1 {
		t.Fatalf("new request identity or upstream call count: id=%q first=%q calls=%d", secondID, firstID, calls.Load())
	}
	secondRecord := fixtureRecord(t, value, secondID)
	if secondRecord.State != "rejected" || secondRecord.Code != "upstream_cooling" || len(secondRecord.Attempts) != 0 || secondRecord.Total != nil || secondRecord.SuccessfulUpstream != nil || !cooledDecision(secondRecord) {
		t.Fatalf("cooling rejection record: state=%s code=%s attempts=%d total=%v decisions=%+v", secondRecord.State, secondRecord.Code, len(secondRecord.Attempts), secondRecord.Total, secondRecord.Decisions)
	}

	// AC-2: repeating inside the window neither advances the deadline nor
	// replays the interrupted stream.
	time.Sleep(20 * time.Millisecond)
	if calls.Load() != 1 {
		t.Fatalf("gateway retried without a client request: calls=%d", calls.Load())
	}
	third := value.call(t, streaming)
	thirdBody, _ := io.ReadAll(third.Body)
	third.Body.Close()
	if third.StatusCode != 503 || requestErrorCode(t, thirdBody) != "upstream_cooling" || third.Header.Get("Retry-After") != "10" || calls.Load() != 1 {
		t.Fatalf("repeated window rejection: status=%d retry=%q calls=%d body=%s", third.StatusCode, third.Header.Get("Retry-After"), calls.Load(), thirdBody)
	}
	firstAgain := fixtureRecord(t, value, firstID)
	if firstAgain.State != "stream_interrupted" || firstAgain.Code != "stream_interrupted" || len(firstAgain.Attempts) != 1 || firstAgain.Total != nil || firstAgain.SuccessfulUpstream != nil {
		t.Fatalf("interrupted record rewritten by rejection: %+v", firstAgain)
	}

	// AC-3: one second before the deadline the request is still rejected; at
	// the deadline the same candidate serves a fresh successful stream.
	clock.Store(base.Add(9 * time.Second).UnixNano())
	before := value.call(t, streaming)
	beforeBody, _ := io.ReadAll(before.Body)
	before.Body.Close()
	if before.StatusCode != 503 || requestErrorCode(t, beforeBody) != "upstream_cooling" || before.Header.Get("Retry-After") != "1" {
		t.Fatalf("just before recovery: status=%d retry=%q body=%s", before.StatusCode, before.Header.Get("Retry-After"), beforeBody)
	}
	clock.Store(base.Add(10 * time.Second).UnixNano())
	recovered := value.call(t, streaming)
	recoveredBody, _ := io.ReadAll(recovered.Body)
	recovered.Body.Close()
	if recovered.StatusCode != 200 || recovered.Header.Get("Retry-After") != "" {
		t.Fatalf("passive recovery failed: status=%d retry=%q body=%s", recovered.StatusCode, recovered.Header.Get("Retry-After"), recoveredBody)
	}
	if !strings.Contains(string(recoveredBody), "recovered") || !strings.Contains(string(recoveredBody), "[DONE]") || strings.Contains(string(recoveredBody), "controlled") {
		t.Fatalf("recovered stream content: %s", recoveredBody)
	}
	recoveredID := recovered.Header.Get("X-Request-ID")
	if recoveredID == "" || recoveredID == firstID || recoveredID == secondID || calls.Load() != 2 {
		t.Fatalf("recovery identity or upstream calls: id=%q calls=%d", recoveredID, calls.Load())
	}
	recoveredRecord := fixtureRecord(t, value, recoveredID)
	if recoveredRecord.State != "success" || recoveredRecord.Code != "" || len(recoveredRecord.Attempts) != 1 || recoveredRecord.SuccessfulUpstream == nil || *recoveredRecord.SuccessfulUpstream != 1 {
		t.Fatalf("recovered record: state=%s code=%s attempts=%d success=%v", recoveredRecord.State, recoveredRecord.Code, len(recoveredRecord.Attempts), recoveredRecord.SuccessfulUpstream)
	}
}

// TestStreamCooldownWindowAndPassiveRecovery pins the same contract at the
// relay seam without a real listener, so the retry metadata and record shape
// are checked deterministically in hosts where only the fixed entry may bind.
// TestStreamCooldownRealHTTPRetryContract adds the started-stream evidence
// over an actual TCP interruption.
func TestStreamCooldownWindowAndPassiveRecovery(t *testing.T) {
	value := newConsoleFixture(t)
	multiConfiguration(t, value, 1, nil)
	value.server.Config.Cooldown = 10 * time.Second
	var clock atomic.Int64
	base := time.Now()
	clock.Store(base.UnixNano())
	value.server.latencyClock = func() time.Time { return time.Unix(0, clock.Load()) }
	var calls atomic.Int64
	value.server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return sseResponse(&interruptReader{data: []byte(terminalChunk)}), nil
		}
		return sseResponse(io.NopCloser(strings.NewReader(coolingRecoveredFrame + "data: [DONE]\n\n"))), nil
	})
	first := value.call(value.key, terminalRequest)
	firstID := first.Header().Get("X-Request-ID")
	firstRecord := terminalDetails(t, value, firstID)
	if firstRecord.State != "stream_interrupted" || firstRecord.Code != "stream_interrupted" || len(firstRecord.Attempts) != 1 || firstRecord.SuccessfulUpstream != nil {
		t.Fatalf("interrupted stream terminal: %s/%s attempts=%d", firstRecord.State, firstRecord.Code, len(firstRecord.Attempts))
	}
	second := value.call(value.key, terminalRequest)
	body := second.Body.Bytes()
	if second.Code != 503 || requestErrorCode(t, body) != "upstream_cooling" || second.Header().Get("Retry-After") != "10" {
		t.Fatalf("window rejection: status=%d retry=%q body=%s", second.Code, second.Header().Get("Retry-After"), body)
	}
	secondRecord := terminalDetails(t, value, second.Header().Get("X-Request-ID"))
	if secondRecord.State != "rejected" || secondRecord.Code != "upstream_cooling" || len(secondRecord.Attempts) != 0 || secondRecord.Total != nil || !cooledDecision(secondRecord) {
		t.Fatalf("cooling rejection record: %+v", secondRecord)
	}
	third := value.call(value.key, terminalRequest)
	if third.Code != 503 || third.Header().Get("Retry-After") != "10" || calls.Load() != 1 {
		t.Fatalf("repeated window rejection: status=%d retry=%q calls=%d", third.Code, third.Header().Get("Retry-After"), calls.Load())
	}
	clock.Store(base.Add(9 * time.Second).UnixNano())
	before := value.call(value.key, terminalRequest)
	if before.Code != 503 || before.Header().Get("Retry-After") != "1" {
		t.Fatalf("just before recovery: status=%d retry=%q", before.Code, before.Header().Get("Retry-After"))
	}
	clock.Store(base.Add(10 * time.Second).UnixNano())
	recovered := value.call(value.key, terminalRequest)
	recoveredBody := recovered.Body.String()
	if recovered.Code != 200 || recovered.Header().Get("Retry-After") != "" || !strings.Contains(recoveredBody, "recovered") || strings.Contains(recoveredBody, "controlled") {
		t.Fatalf("passive recovery: status=%d retry=%q body=%s", recovered.Code, recovered.Header().Get("Retry-After"), recoveredBody)
	}
	recoveredRecord := terminalDetails(t, value, recovered.Header().Get("X-Request-ID"))
	if recoveredRecord.State != "success" || calls.Load() != 2 || recoveredRecord.SuccessfulUpstream == nil {
		t.Fatalf("recovered record: state=%s calls=%d", recoveredRecord.State, calls.Load())
	}
}

func TestStreamCooldownHealthySecondaryCandidateIsNotRejected(t *testing.T) {
	value := newConsoleFixture(t)
	multiConfiguration(t, value, 2, nil)
	value.server.Config.Cooldown = 10 * time.Second
	var clock atomic.Int64
	clock.Store(time.Now().UnixNano())
	value.server.latencyClock = func() time.Time { return time.Unix(0, clock.Load()) }
	var primary, secondary atomic.Int64
	value.server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		if strings.Contains(request.URL.Path, "/a/") {
			primary.Add(1)
			return sseResponse(&interruptReader{data: []byte(terminalChunk)}), nil
		}
		secondary.Add(1)
		return sseResponse(io.NopCloser(strings.NewReader(coolingRecoveredFrame + "data: [DONE]\n\n"))), nil
	})
	first := value.call(value.key, terminalRequest)
	if first.Code != 200 || primary.Load() != 1 {
		t.Fatalf("primary interruption: status=%d primary=%d", first.Code, primary.Load())
	}
	firstRecord := terminalDetails(t, value, first.Header().Get("X-Request-ID"))
	if firstRecord.State != "stream_interrupted" {
		t.Fatalf("primary terminal: %s/%s", firstRecord.State, firstRecord.Code)
	}
	second := value.call(value.key, terminalRequest)
	body := second.Body.Bytes()
	if second.Code != 200 || second.Header().Get("Retry-After") != "" || strings.Contains(string(body), "upstream_cooling") {
		t.Fatalf("healthy secondary rejected: status=%d retry=%q body=%s", second.Code, second.Header().Get("Retry-After"), body)
	}
	secondRecord := terminalDetails(t, value, second.Header().Get("X-Request-ID"))
	if secondRecord.State != "success" || secondRecord.SuccessfulUpstream == nil || *secondRecord.SuccessfulUpstream != 2 || primary.Load() != 1 || secondary.Load() != 1 {
		t.Fatalf("secondary selection: state=%s success=%v primary=%d secondary=%d", secondRecord.State, secondRecord.SuccessfulUpstream, primary.Load(), secondary.Load())
	}
}

func TestStreamCooldownProtocolErrorDoesNotCool(t *testing.T) {
	value := newConsoleFixture(t)
	multiConfiguration(t, value, 1, nil)
	var calls atomic.Int64
	value.server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			return sseResponse(io.NopCloser(strings.NewReader("data: not-json\n\n"))), nil
		}
		return sseResponse(io.NopCloser(strings.NewReader(terminalChunk + "data: [DONE]\n\n"))), nil
	})
	first := value.call(value.key, terminalRequest)
	firstRecord := terminalDetails(t, value, first.Header().Get("X-Request-ID"))
	if firstRecord.State != "stream_interrupted" || firstRecord.Code != "upstream_protocol_error" {
		t.Fatalf("protocol terminal: %s/%s", firstRecord.State, firstRecord.Code)
	}
	second := value.call(value.key, terminalRequest)
	body := second.Body.Bytes()
	if second.Code != 200 || strings.Contains(string(body), "upstream_cooling") {
		t.Fatalf("protocol error cooled candidate: status=%d body=%s", second.Code, body)
	}
	if calls.Load() != 2 {
		t.Fatalf("unexpected upstream calls: %d", calls.Load())
	}
}

func TestStreamCooldownClientCancelDoesNotCool(t *testing.T) {
	var calls atomic.Int64
	value := newFixture(t, func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		if calls.Add(1) == 1 {
			io.WriteString(writer, terminalChunk)
			writer.(http.Flusher).Flush()
			<-request.Context().Done()
			return
		}
		io.WriteString(writer, coolingRecoveredFrame+"data: [DONE]\n\n")
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request, _ := http.NewRequestWithContext(ctx, "POST", value.http.URL+"/v1/chat/completions", strings.NewReader(streaming))
	request.Header.Set("Authorization", "Bearer "+value.key)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal("controlled stream did not start", err)
	}
	reader := bufio.NewReader(response.Body)
	if line, readErr := reader.ReadString('\n'); readErr != nil || !strings.Contains(line, "controlled") {
		t.Fatalf("first frame not delivered: %q %v", line, readErr)
	}
	cancel()
	response.Body.Close()
	firstID := response.Header.Get("X-Request-ID")
	var firstRecord Record
	for poll := 0; poll < 100; poll++ {
		firstRecord = fixtureRecord(t, value, firstID)
		if firstRecord.State != "started" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if firstRecord.State != "canceled" {
		t.Fatalf("cancel terminal: %s/%s", firstRecord.State, firstRecord.Code)
	}
	second := value.call(t, streaming)
	body, _ := io.ReadAll(second.Body)
	second.Body.Close()
	if second.StatusCode != 200 || strings.Contains(string(body), "upstream_cooling") || second.Header.Get("Retry-After") != "" {
		t.Fatalf("cancel cooled candidate: status=%d retry=%q body=%s", second.StatusCode, second.Header.Get("Retry-After"), body)
	}
	secondRecord := fixtureRecord(t, value, second.Header.Get("X-Request-ID"))
	if secondRecord.State != "success" || calls.Load() != 2 {
		t.Fatalf("post-cancel request: state=%s calls=%d", secondRecord.State, calls.Load())
	}
}

func TestStreamCooldownPermanentUnavailabilityHasNoRetryAfter(t *testing.T) {
	value := newConsoleFixture(t)
	multiConfiguration(t, value, 1, nil)
	response := value.admin("PATCH", "models/alpha", map[string]any{"expected_revision": 1, "enabled": true, "candidates": []map[string]any{}})
	if response.Code != 200 {
		t.Fatalf("disable candidate: %d %s", response.Code, response.Body.String())
	}
	rejected := value.call(value.key, terminalRequest)
	body := rejected.Body.Bytes()
	if rejected.Code != 503 || rejected.Header().Get("Retry-After") != "" || requestErrorCode(t, body) != "upstream_unavailable" {
		t.Fatalf("permanent unavailability: status=%d retry=%q body=%s", rejected.Code, rejected.Header().Get("Retry-After"), body)
	}
	record := terminalDetails(t, value, rejected.Header().Get("X-Request-ID"))
	if record.State != "rejected" || record.Code != "upstream_unavailable" || len(record.Attempts) != 0 {
		t.Fatalf("permanent rejection record: %s/%s attempts=%d", record.State, record.Code, len(record.Attempts))
	}
}

func TestStreamCooldownNormalStreamHasNoRetryAfter(t *testing.T) {
	value := newConsoleFixture(t)
	multiConfiguration(t, value, 1, nil)
	value.server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		return sseResponse(io.NopCloser(strings.NewReader(terminalChunk + "data: [DONE]\n\n"))), nil
	})
	response := value.call(value.key, terminalRequest)
	body := response.Body.Bytes()
	if response.Code != 200 || response.Header().Get("Retry-After") != "" || !strings.Contains(string(body), "[DONE]") {
		t.Fatalf("normal stream: status=%d retry=%q body=%s", response.Code, response.Header().Get("Retry-After"), body)
	}
	record := terminalDetails(t, value, response.Header().Get("X-Request-ID"))
	if record.State != "success" || len(record.Attempts) != 1 || record.SuccessfulUpstream == nil {
		t.Fatalf("normal record: %s/%s attempts=%d", record.State, record.Code, len(record.Attempts))
	}
}
