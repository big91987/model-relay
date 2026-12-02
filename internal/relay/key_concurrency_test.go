package relay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// keyConcurrencyInstallation serves every generation request through a
// explicitly labelled controlled HTTP upstream (never a supplier). The
// first message content selects the controlled behaviour so each lifecycle
// path can be observed from the real relay listener.
type keyConcurrencyFixture struct {
	*governedFixture
	release chan struct{}
	entered chan string
}

const (
	keyConcurrencyHold    = "kc hold"
	keyConcurrencySSEHold = "kc sse hold"
	keyConcurrencyFail    = "kc fail before response"
	keyConcurrencySlow    = "kc slow"
	keyConcurrencyPlain   = "kc plain"
)

func keyConcurrencyInstallation(test *testing.T) *keyConcurrencyFixture {
	test.Helper()
	fixture := &keyConcurrencyFixture{release: make(chan struct{}, 16), entered: make(chan string, 16)}
	fixture.governedFixture = governedInstallationWithHandler(test, true, func(*governedFixture) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			fixture.hits.Add(1)
			var input struct {
				Messages []struct {
					Content string `json:"content"`
				} `json:"messages"`
			}
			if json.NewDecoder(request.Body).Decode(&input) != nil || len(input.Messages) == 0 {
				test.Error("controlled key concurrency payload")
				writer.WriteHeader(http.StatusBadRequest)
				return
			}
			mode := input.Messages[0].Content
			switch mode {
			case keyConcurrencySSEHold:
				writer.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(writer, "data: {\"choices\":[{\"delta\":{\"content\":\"controlled\"}}]}\n\n")
				writer.(http.Flusher).Flush()
				select {
				case fixture.entered <- mode:
				default:
				}
				select {
				case <-fixture.release:
				case <-request.Context().Done():
					return
				}
				fmt.Fprint(writer, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":4,\"total_tokens\":7}}\n\n")
				fmt.Fprint(writer, "data: [DONE]\n\n")
			case keyConcurrencyFail:
				select {
				case fixture.entered <- mode:
				default:
				}
				connection, _, err := writer.(http.Hijacker).Hijack()
				if err != nil {
					test.Error("controlled hijack", err)
					return
				}
				if tcp, ok := connection.(*net.TCPConn); ok {
					_ = tcp.SetLinger(0)
				}
				_ = connection.Close()
			case keyConcurrencySlow:
				select {
				case fixture.entered <- mode:
				default:
				}
				// fixture.release is the cleanup safety valve: a failed
				// bounded probe must never leave this handler blocked until
				// request.Context().Done().
				select {
				case <-fixture.release:
				case <-request.Context().Done():
				}
			case keyConcurrencyHold:
				select {
				case fixture.entered <- mode:
				default:
				}
				select {
				case <-fixture.release:
				case <-request.Context().Done():
					return
				}
				writer.Header().Set("Content-Type", "application/json")
				fmt.Fprint(writer, `{"choices":[{"message":{"role":"assistant","content":"controlled key concurrency"}}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
			default:
				writer.Header().Set("Content-Type", "application/json")
				fmt.Fprint(writer, `{"choices":[{"message":{"role":"assistant","content":"controlled key concurrency"}}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
			}
		})
	})
	if status, _ := fixture.admin.call("PATCH", "models/governed", map[string]any{"expected_revision": 1, "enabled": true, "candidates": []map[string]any{{"upstream_id": 3, "remote_model": "controlled", "enabled": true, "priority": 1, "weight": 1}}}, ""); status != 200 {
		test.Fatal("key concurrency single controlled candidate", status)
	}
	// Never leave a held upstream handler blocked: httptest.Server.Close
	// (registered by localServer) waits for outstanding requests, so a failed
	// assertion would otherwise turn into a multi-minute hang instead of a
	// clean failure. Registered after the fixture servers so the unblock runs
	// before their Close (cleanups run LIFO).
	test.Cleanup(func() { close(fixture.release) })
	return fixture
}

func keyConcurrencyBody(content string) []byte {
	data, _ := json.Marshal(map[string]any{"model": "governed", "messages": []map[string]string{{"role": "user", "content": content}}})
	return data
}

func keyConcurrencyStreamBody(content string) []byte {
	data, _ := json.Marshal(map[string]any{"model": "governed", "stream": true, "messages": []map[string]string{{"role": "user", "content": content}}})
	return data
}

func keyConcurrencyIssueKey(test *testing.T, fixture *keyConcurrencyFixture, name string) (string, string) {
	test.Helper()
	status, key := fixture.admin.call("POST", "tenants/"+fixture.tenant+"/keys", KeyInput{Name: name, Application: "tests", Enabled: true, Models: []string{"governed"}}, "key-concurrency-"+name)
	if status != 201 {
		test.Fatal("key concurrency issue", status)
	}
	return key["key"].(string), key["id"].(string)
}

func keyConcurrencyReport(test *testing.T, fixture *governedFixture, keyID string) (ResourceLimits, ResourceUsage) {
	test.Helper()
	status, report := fixture.admin.call("GET", "tenants/"+fixture.tenant+"/keys/"+keyID+"/limits", nil, "")
	if status != 200 {
		test.Fatal("key limits read", status)
	}
	var limits ResourceLimits
	var usage ResourceUsage
	encoded, err := json.Marshal(report["limits"])
	if err != nil || json.Unmarshal(encoded, &limits) != nil {
		test.Fatal("key limits decode")
	}
	encoded, err = json.Marshal(report["usage"])
	if err != nil || json.Unmarshal(encoded, &usage) != nil {
		test.Fatal("key usage decode")
	}
	return limits, usage
}

func keyConcurrencySet(test *testing.T, fixture *governedFixture, keyID string, concurrency *int64) {
	test.Helper()
	limits, _ := keyConcurrencyReport(test, fixture, keyID)
	status, _ := fixture.admin.call("PUT", "tenants/"+fixture.tenant+"/keys/"+keyID+"/limits", ResourceLimits{Calls: limits.Calls, RPM: limits.RPM, TPM: limits.TPM, Concurrency: concurrency, Budget: limits.Budget, Hard: limits.Hard, Revision: limits.Revision}, "")
	if status != 200 {
		test.Fatal("key limits update", status)
	}
}

func tenantConcurrencySet(test *testing.T, fixture *governedFixture, concurrency *int64) {
	test.Helper()
	status, report := fixture.admin.call("GET", "tenants/"+fixture.tenant+"/limits", nil, "")
	if status != 200 {
		test.Fatal("tenant limits read", status)
	}
	var limits ResourceLimits
	encoded, err := json.Marshal(report["limits"])
	if err != nil || json.Unmarshal(encoded, &limits) != nil {
		test.Fatal("tenant limits decode")
	}
	limits.Concurrency = concurrency
	if status, _ := fixture.admin.call("PUT", "tenants/"+fixture.tenant+"/limits", limits, ""); status != 200 {
		test.Fatal("tenant limits update", status)
	}
}

func tenantConcurrencyUsage(test *testing.T, fixture *governedFixture) ResourceUsage {
	test.Helper()
	status, report := fixture.admin.call("GET", "tenants/"+fixture.tenant+"/limits", nil, "")
	var usage ResourceUsage
	encoded, err := json.Marshal(report["usage"])
	if status != 200 || err != nil || json.Unmarshal(encoded, &usage) != nil {
		test.Fatal("tenant usage", status)
	}
	return usage
}

func keyConcurrencyWait(test *testing.T, fixture *governedFixture, keyID string, want int64, within time.Duration) {
	test.Helper()
	deadline := time.Now().Add(within)
	for {
		_, usage := keyConcurrencyReport(test, fixture, keyID)
		if usage.Concurrency == want {
			return
		}
		if time.Now().After(deadline) {
			test.Fatalf("key concurrency never reached %d (last %d)", want, usage.Concurrency)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func keyConcurrencyTenantWait(test *testing.T, fixture *governedFixture, want int64, within time.Duration) {
	test.Helper()
	deadline := time.Now().Add(within)
	for {
		if usage := tenantConcurrencyUsage(test, fixture); usage.Concurrency == want {
			return
		}
		if time.Now().After(deadline) {
			test.Fatalf("tenant concurrency never reached %d", want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func keyConcurrencyEntered(test *testing.T, fixture *keyConcurrencyFixture, mode string, count int) {
	test.Helper()
	for index := 0; index < count; index++ {
		select {
		case value := <-fixture.entered:
			if value != mode {
				test.Fatalf("controlled mode %q, want %q", value, mode)
			}
		case <-time.After(5 * time.Second):
			test.Fatalf("controlled upstream barrier %q not reached", mode)
		}
	}
}

type keyConcurrencyReceipt struct {
	status int
	id     string
	body   string
	err    error
}

func keyConcurrencyPost(ctx context.Context, fixture *governedFixture, secret, content string) keyConcurrencyReceipt {
	request, err := http.NewRequestWithContext(ctx, "POST", fixture.origin+"/v1/chat/completions", bytes.NewReader(keyConcurrencyBody(content)))
	if err != nil {
		return keyConcurrencyReceipt{err: err}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+secret)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return keyConcurrencyReceipt{err: err}
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	return keyConcurrencyReceipt{status: response.StatusCode, id: response.Header.Get("X-Request-ID"), body: string(data), err: err}
}

func keyConcurrencyStream(ctx context.Context, fixture *governedFixture, secret, content string) keyConcurrencyReceipt {
	request, err := http.NewRequestWithContext(ctx, "POST", fixture.origin+"/v1/chat/completions", bytes.NewReader(keyConcurrencyStreamBody(content)))
	if err != nil {
		return keyConcurrencyReceipt{err: err}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+secret)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return keyConcurrencyReceipt{err: err}
	}
	defer response.Body.Close()
	receipt := keyConcurrencyReceipt{status: response.StatusCode, id: response.Header.Get("X-Request-ID")}
	if response.StatusCode != 200 {
		data, readErr := io.ReadAll(response.Body)
		receipt.body, receipt.err = string(data), readErr
		return receipt
	}
	reader := bufio.NewReader(response.Body)
	var builder strings.Builder
	for {
		line, readErr := reader.ReadString('\n')
		builder.WriteString(line)
		if strings.HasPrefix(line, "data:") && strings.TrimSpace(strings.TrimPrefix(line, "data:")) == "[DONE]" {
			break
		}
		if readErr != nil {
			receipt.err = readErr
			break
		}
	}
	receipt.body = builder.String()
	return receipt
}

func keyConcurrencyFinish(test *testing.T, receipts <-chan keyConcurrencyReceipt, status int) keyConcurrencyReceipt {
	test.Helper()
	select {
	case receipt := <-receipts:
		if receipt.err != nil || receipt.status != status {
			test.Fatalf("key concurrency receipt status=%d err=%v, want %d", receipt.status, receipt.err, status)
		}
		return receipt
	case <-time.After(10 * time.Second):
		test.Fatal("key concurrency request did not finish")
		return keyConcurrencyReceipt{}
	}
}

func TestKeyConcurrencyLifecycle(test *testing.T) {
	test.Run("plain requests share the key limit", func(test *testing.T) {
		fixture := keyConcurrencyInstallation(test)
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, ptrInt64(2))
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 0, 5*time.Second)
		results := make(chan keyConcurrencyReceipt, 4)
		for index := 0; index < 2; index++ {
			go func() {
				results <- keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyHold)
			}()
		}
		keyConcurrencyEntered(test, fixture, keyConcurrencyHold, 2)
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 2, 5*time.Second)
		beforeKeyLimits, beforeKey := keyConcurrencyReport(test, fixture.governedFixture, fixture.keyID)
		beforeTenant := tenantConcurrencyUsage(test, fixture.governedFixture)
		// Rejection probes use non-blocking content so a regression that wrongly
		// admits the probe returns promptly instead of hanging this caller.
		rejected := keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyPlain)
		if rejected.err != nil || rejected.status != 429 {
			test.Fatalf("third request must be rejected before dispatch: status=%d err=%v", rejected.status, rejected.err)
		}
		var body struct {
			RequestID string `json:"request_id"`
			Error     struct {
				Code string `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(rejected.body), &body) != nil || body.Error.Code != "key_concurrency_exceeded" {
			test.Fatalf("rejection contract: %s", rejected.body)
		}
		if rejected.id == "" || body.RequestID != rejected.id {
			test.Fatalf("request identifier header=%q body=%q", rejected.id, body.RequestID)
		}
		if fixture.hits.Load() != 2 {
			test.Fatalf("rejection reached upstream: dispatches=%d", fixture.hits.Load())
		}
		status, detail := fixture.admin.call("GET", "workspace/requests/"+rejected.id+"?tenant="+fixture.tenant, nil, "")
		if status != 200 || detail["state"] != "rejected" || detail["error_code"] != "key_concurrency_exceeded" {
			test.Fatalf("rejected record detail: status=%d %v", status, detail)
		}
		if attempts, ok := detail["attempts"].([]any); !ok || len(attempts) != 0 {
			test.Fatalf("rejection must record zero attempts: %v", detail["attempts"])
		}
		afterKeyLimits, afterKey := keyConcurrencyReport(test, fixture.governedFixture, fixture.keyID)
		if afterKeyLimits.Revision != beforeKeyLimits.Revision || afterKey != beforeKey {
			test.Fatalf("rejection mutated key usage: before=%+v after=%+v", beforeKey, afterKey)
		}
		if after := tenantConcurrencyUsage(test, fixture.governedFixture); after != beforeTenant {
			test.Fatalf("rejection mutated tenant usage: before=%+v after=%+v", beforeTenant, after)
		}
		fixture.release <- struct{}{}
		keyConcurrencyFinish(test, results, 200)
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 1, 5*time.Second)
		fixture.release <- struct{}{}
		keyConcurrencyFinish(test, results, 200)
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 0, 5*time.Second)
		after := keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyPlain)
		if after.err != nil || after.status != 200 {
			test.Fatalf("released slot must admit the next call: status=%d err=%v", after.status, after.err)
		}
		if _, usage := keyConcurrencyReport(test, fixture.governedFixture, fixture.keyID); usage.Calls != 3 || usage.Concurrency != 0 {
			test.Fatalf("released calls must conserve usage: %+v", usage)
		}
	})

	test.Run("streaming requests hold their slot until the stream ends", func(test *testing.T) {
		fixture := keyConcurrencyInstallation(test)
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, ptrInt64(2))
		results := make(chan keyConcurrencyReceipt, 4)
		for index := 0; index < 2; index++ {
			go func() {
				results <- keyConcurrencyStream(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencySSEHold)
			}()
		}
		keyConcurrencyEntered(test, fixture, keyConcurrencySSEHold, 2)
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 2, 5*time.Second)
		// Rejection probes use non-blocking content so a regression that wrongly
		// admits the probe returns promptly instead of hanging this caller.
		rejected := keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyPlain)
		if rejected.err != nil || rejected.status != 429 || !strings.Contains(rejected.body, "key_concurrency_exceeded") {
			test.Fatalf("third request while two streams are open: status=%d err=%v body=%s", rejected.status, rejected.err, rejected.body)
		}
		select {
		case receipt := <-results:
			test.Fatalf("stream ended before release: %+v", receipt)
		default:
		}
		fixture.release <- struct{}{}
		first := keyConcurrencyFinish(test, results, 200)
		if !strings.Contains(first.body, "[DONE]") {
			test.Fatalf("released stream must terminalise: %s", first.body)
		}
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 1, 5*time.Second)
		fixture.release <- struct{}{}
		second := keyConcurrencyFinish(test, results, 200)
		if !strings.Contains(second.body, "[DONE]") {
			test.Fatalf("second stream must terminalise: %s", second.body)
		}
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 0, 5*time.Second)
	})

	test.Run("failure before response releases the slot", func(test *testing.T) {
		fixture := keyConcurrencyInstallation(test)
		// A pre-response failure passively cools the only candidate for
		// Config.Cooldown (30s by default); shorten it so the follow-up call
		// can be admitted and routed once the slot is back.
		fixture.server.Config.Cooldown = 100 * time.Millisecond
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, ptrInt64(1))
		failed := keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyFail)
		if failed.err != nil || failed.status != 502 {
			test.Fatalf("upstream failure before response: status=%d err=%v body=%s", failed.status, failed.err, failed.body)
		}
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 0, 5*time.Second)
		time.Sleep(fixture.server.Config.Cooldown + 50*time.Millisecond)
		after := keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyPlain)
		if after.err != nil || after.status != 200 {
			test.Fatalf("slot must be released after a pre-response failure: status=%d err=%v", after.status, after.err)
		}
	})

	test.Run("client cancel releases the slot", func(test *testing.T) {
		fixture := keyConcurrencyInstallation(test)
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, ptrInt64(1))
		ctx, cancel := context.WithCancel(context.Background())
		// Release the stream and its slot even when an earlier step fails.
		defer cancel()
		results := make(chan keyConcurrencyReceipt, 1)
		go func() {
			results <- keyConcurrencyStream(ctx, fixture.governedFixture, fixture.key, keyConcurrencySSEHold)
		}()
		keyConcurrencyEntered(test, fixture, keyConcurrencySSEHold, 1)
		time.Sleep(50 * time.Millisecond)
		cancel()
		select {
		case <-results:
		case <-time.After(5 * time.Second):
			test.Fatal("canceled stream did not stop locally")
		}
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 0, 5*time.Second)
		after := keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyPlain)
		if after.err != nil || after.status != 200 {
			test.Fatalf("slot must be released after cancel: status=%d err=%v", after.status, after.err)
		}
	})

	test.Run("real tcp reset releases the slot", func(test *testing.T) {
		fixture := keyConcurrencyInstallation(test)
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, ptrInt64(1))
		connection, err := net.Dial("tcp", strings.TrimPrefix(fixture.origin, "http://"))
		if err != nil {
			test.Fatal("controlled raw connection", err)
		}
		_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
		body := keyConcurrencyStreamBody(keyConcurrencySSEHold)
		fmt.Fprintf(connection, "POST /v1/chat/completions HTTP/1.1\r\nHost: %s\r\nContent-Type: application/json\r\nAuthorization: Bearer %s\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", strings.TrimPrefix(fixture.origin, "http://"), fixture.key, len(body), body)
		reader := bufio.NewReader(connection)
		sawFrame := false
		for !sawFrame {
			line, readErr := reader.ReadString('\n')
			if readErr != nil {
				_ = connection.Close()
				test.Fatalf("raw stream response: %v", readErr)
			}
			if strings.HasPrefix(line, "data:") {
				sawFrame = true
			}
		}
		keyConcurrencyEntered(test, fixture, keyConcurrencySSEHold, 1)
		if tcp, ok := connection.(*net.TCPConn); ok {
			_ = tcp.SetLinger(0)
		}
		_ = connection.Close()
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 0, 5*time.Second)
		after := keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyPlain)
		if after.err != nil || after.status != 200 {
			test.Fatalf("slot must be released after a real tcp reset: status=%d err=%v", after.status, after.err)
		}
	})

	test.Run("timeout releases the slot", func(test *testing.T) {
		fixture := keyConcurrencyInstallation(test)
		// The attempt timeout must clearly precede the request deadline; with
		// equal values the request timer always wins and the stalled-attempt
		// cancellation branch is never exercised. One candidate means the
		// timed-out dispatch cannot be retried, so the caller sees the
		// exhausted-attempts failure while the attempt itself records a timeout.
		fixture.server.Config.TotalTimeout = 10 * time.Second
		fixture.server.Config.AttemptTimeout = 100 * time.Millisecond
		// A timed-out attempt passively cools the only candidate for
		// Config.Cooldown (30s by default). Shorten it so the follow-up call
		// observes slot release instead of an unrelated cooling 503.
		fixture.server.Config.Cooldown = 100 * time.Millisecond
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, ptrInt64(1))
		// The probe carries its own bound: if timeout enforcement regresses
		// and nothing cancels the attempt context, this call must still fail
		// fast instead of hanging the whole package until -test.timeout.
		probe, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		slow := keyConcurrencyPost(probe, fixture.governedFixture, fixture.key, keyConcurrencySlow)
		if slow.err != nil || slow.status != 502 || !strings.Contains(slow.body, "upstream_attempts_exhausted") {
			test.Fatalf("controlled attempt timeout: status=%d err=%v body=%s", slow.status, slow.err, slow.body)
		}
		status, detail := fixture.admin.call("GET", "workspace/requests/"+slow.id+"?tenant="+fixture.tenant, nil, "")
		attempts, ok := detail["attempts"].([]any)
		if status != 200 || !ok || len(attempts) != 1 {
			test.Fatalf("timed-out attempt record: status=%d %v", status, detail)
		}
		attempt, _ := attempts[0].(map[string]any)
		if attempt["state"] != "timeout" || attempt["error_code"] != "upstream_timeout" {
			test.Fatalf("stalled attempt must record upstream_timeout: %v", attempt)
		}
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 0, 5*time.Second)
		time.Sleep(fixture.server.Config.Cooldown + 50*time.Millisecond)
		fixture.server.Config.TotalTimeout = 300 * time.Second
		fixture.server.Config.AttemptTimeout = 60 * time.Second
		after := keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyPlain)
		if after.err != nil || after.status != 200 {
			test.Fatalf("slot must be released after timeout: status=%d err=%v", after.status, after.err)
		}
	})

	test.Run("limit changes take effect without clearing usage", func(test *testing.T) {
		fixture := keyConcurrencyInstallation(test)
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, ptrInt64(2))
		results := make(chan keyConcurrencyReceipt, 8)
		for index := 0; index < 2; index++ {
			go func() {
				results <- keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyHold)
			}()
		}
		keyConcurrencyEntered(test, fixture, keyConcurrencyHold, 2)
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 2, 5*time.Second)
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, ptrInt64(3))
		go func() {
			results <- keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyHold)
		}()
		keyConcurrencyEntered(test, fixture, keyConcurrencyHold, 1)
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 3, 5*time.Second)
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, ptrInt64(1))
		blocked := keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyPlain)
		if blocked.err != nil || blocked.status != 429 {
			test.Fatalf("lowered limit must reject new work: status=%d err=%v", blocked.status, blocked.err)
		}
		if fixture.hits.Load() != 3 {
			test.Fatalf("lowered limit rejection reached upstream: %d", fixture.hits.Load())
		}
		for released := int64(1); released <= 3; released++ {
			fixture.release <- struct{}{}
			keyConcurrencyFinish(test, results, 200)
			keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 3-released, 5*time.Second)
		}
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, ptrInt64(0))
		zero := keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyPlain)
		if zero.err != nil || zero.status != 429 {
			test.Fatalf("zero limit must reject: status=%d err=%v", zero.status, zero.err)
		}
		if _, usage := keyConcurrencyReport(test, fixture.governedFixture, fixture.keyID); usage.Calls != 3 || usage.Concurrency != 0 {
			test.Fatalf("zero limit must not clear usage: %+v", usage)
		}
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, nil)
		limits, usage := keyConcurrencyReport(test, fixture.governedFixture, fixture.keyID)
		if limits.Concurrency != nil {
			test.Fatalf("cleared limit must read back unlimited: %+v", limits)
		}
		after := keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyPlain)
		if after.err != nil || after.status != 200 {
			test.Fatalf("clearing the limit must restore admission: status=%d err=%v", after.status, after.err)
		}
		if _, usage = keyConcurrencyReport(test, fixture.governedFixture, fixture.keyID); usage.Calls != 4 {
			test.Fatalf("limit changes must conserve calls: %+v", usage)
		}
	})

	test.Run("keys stay independent while the tenant cap still applies", func(test *testing.T) {
		fixture := keyConcurrencyInstallation(test)
		otherSecret, otherID := keyConcurrencyIssueKey(test, fixture, "independent")
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, ptrInt64(1))
		keyConcurrencySet(test, fixture.governedFixture, otherID, ptrInt64(1))
		results := make(chan keyConcurrencyReceipt, 8)
		go func() {
			results <- keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyHold)
		}()
		keyConcurrencyEntered(test, fixture, keyConcurrencyHold, 1)
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 1, 5*time.Second)
		go func() {
			results <- keyConcurrencyPost(context.Background(), fixture.governedFixture, otherSecret, keyConcurrencyHold)
		}()
		keyConcurrencyEntered(test, fixture, keyConcurrencyHold, 1)
		keyConcurrencyWait(test, fixture.governedFixture, otherID, 1, 5*time.Second)
		for _, secret := range []string{fixture.key, otherSecret} {
			rejected := keyConcurrencyPost(context.Background(), fixture.governedFixture, secret, keyConcurrencyPlain)
			if rejected.err != nil || rejected.status != 429 || !strings.Contains(rejected.body, "key_concurrency_exceeded") {
				test.Fatalf("independent key cap: status=%d err=%v body=%s", rejected.status, rejected.err, rejected.body)
			}
		}
		fixture.release <- struct{}{}
		keyConcurrencyFinish(test, results, 200)
		fixture.release <- struct{}{}
		keyConcurrencyFinish(test, results, 200)
		keyConcurrencyWait(test, fixture.governedFixture, fixture.keyID, 0, 5*time.Second)
		keyConcurrencyWait(test, fixture.governedFixture, otherID, 0, 5*time.Second)
		keyConcurrencySet(test, fixture.governedFixture, fixture.keyID, nil)
		keyConcurrencySet(test, fixture.governedFixture, otherID, nil)
		tenantConcurrencySet(test, fixture.governedFixture, ptrInt64(1))
		go func() {
			results <- keyConcurrencyPost(context.Background(), fixture.governedFixture, fixture.key, keyConcurrencyHold)
		}()
		keyConcurrencyEntered(test, fixture, keyConcurrencyHold, 1)
		keyConcurrencyTenantWait(test, fixture.governedFixture, 1, 5*time.Second)
		rejected := keyConcurrencyPost(context.Background(), fixture.governedFixture, otherSecret, keyConcurrencyPlain)
		if rejected.err != nil || rejected.status != 429 || !strings.Contains(rejected.body, "tenant_concurrency_exceeded") {
			test.Fatalf("tenant shared cap must reject a free key: status=%d err=%v body=%s", rejected.status, rejected.err, rejected.body)
		}
		fixture.release <- struct{}{}
		keyConcurrencyFinish(test, results, 200)
		keyConcurrencyTenantWait(test, fixture.governedFixture, 0, 5*time.Second)
		after := keyConcurrencyPost(context.Background(), fixture.governedFixture, otherSecret, keyConcurrencyPlain)
		if after.err != nil || after.status != 200 {
			test.Fatalf("tenant slot must be released: status=%d err=%v", after.status, after.err)
		}
	})
}
