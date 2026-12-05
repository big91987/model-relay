package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// gatewayReceipt is one in-process gateway call with the public body retained so
// a test can distinguish the failure code from a bare status.
type gatewayReceipt struct {
	Status int
	ID     string
	Code   string
	Body   string
	Err    error
}

func gatewayCall(fixture *governedFixture, secret string) gatewayReceipt {
	body := []byte(`{"model":"governed","messages":[{"role":"user","content":"terminal write wait"}]}`)
	request, _ := http.NewRequest("POST", fixture.origin+"/v1/chat/completions", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+secret)
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	io.Copy(io.Discard, writer.Result().Body)
	result := gatewayReceipt{Status: writer.Code, ID: writer.Header().Get("X-Request-ID"), Body: writer.Body.String()}
	var parsed struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(writer.Body.Bytes(), &parsed) == nil {
		result.Code = parsed.Error.Code
	}
	return result
}

// holdWriterBetweenAdmissionAndTerminal occupies the single SQLite connection
// from the upstream seam until well past the terminal-state write deadline. The
// admission and attempt rows are already committed at that point, so the hold
// lands exactly on finishAttempt/Finish, the operations that left 18 requests
// unfinished and 12 admissions running in the host receipt. It never touches
// product data; the CTE only burns the one connection.
func holdWriterBetweenAdmissionAndTerminal(test *testing.T, fixture *governedFixture, hold time.Duration) func() {
	test.Helper()
	original := fixture.server.client.Transport
	var once sync.Once
	release := make(chan struct{})
	fixture.server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
		once.Do(func() {
			ready := make(chan struct{})
			go func() {
				connection, err := fixture.store.DB.Conn(context.Background())
				if err != nil {
					test.Errorf("occupy writer: %v", err)
					close(ready)
					close(release)
					return
				}
				defer connection.Close()
				close(ready)
				ctx, cancel := context.WithTimeout(context.Background(), hold)
				defer cancel()
				// Unbounded recursive CTE keeps the one connection busy until the
				// context interrupts it.
				connection.ExecContext(ctx, "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c) SELECT sum(x) FROM c")
				close(release)
			}()
			<-ready
		})
		return original.RoundTrip(request)
	})
	return func() {
		fixture.server.client.Transport = original
		<-release
	}
}

// TestTerminalWriteWaitRetriesAndSettles holds the single writer across the
// terminal state write of one gateway call. Before the fix the request was
// answered 503 storage_unavailable, the process became permanently degraded and
// the request stayed 'started' with a running admission. The bounded retry must
// commit the settlement instead, and a following call must still be served,
// with or without a UTC minute boundary crossing during the wait.
func TestTerminalWriteWaitRetriesAndSettles(test *testing.T) {
	for _, crossing := range []bool{false, true} {
		name := "same_minute"
		if crossing {
			name = "crosses_minute"
		}
		test.Run(name, func(test *testing.T) {
			fixture := singleResourceInstallation(test, false)
			start := time.Date(2026, 12, 5, 12, 59, 59, 500_000_000, time.UTC)
			fixture.clock.Store(start.UnixNano())
			restore := holdWriterBetweenAdmissionAndTerminal(test, fixture, 2600*time.Millisecond)
			defer restore()
			if crossing {
				go func() {
					time.Sleep(1200 * time.Millisecond)
					fixture.clock.Store(start.Add(2 * time.Second).UnixNano())
				}()
			}
			began := time.Now()
			receipt := gatewayCall(fixture, fixture.key)
			elapsed := time.Since(began)
			if receipt.Err != nil || receipt.Status != 200 {
				test.Fatalf("terminal write across a writer wait: status=%d code=%q body=%s", receipt.Status, receipt.Code, receipt.Body)
			}
			if elapsed < storageAttemptTimeout {
				test.Fatalf("the terminal write did not reach its deadline; elapsed=%s", elapsed)
			}
			if fixture.server.degraded.Load() {
				test.Fatal("a terminal write wait marked the process degraded")
			}
			var state, minute string
			var running, charges int
			if err := fixture.store.DB.QueryRow("SELECT state FROM requests WHERE id=?", receipt.ID).Scan(&state); err != nil {
				test.Fatalf("request row: %v", err)
			}
			if err := fixture.store.DB.QueryRow("SELECT running,minute FROM admissions WHERE request_id=?", receipt.ID).Scan(&running, &minute); err != nil {
				test.Fatalf("admission row: %v", err)
			}
			if err := fixture.store.DB.QueryRow("SELECT count(*) FROM charge_entries WHERE request_id=?", receipt.ID).Scan(&charges); err != nil {
				test.Fatalf("charge row: %v", err)
			}
			if state != "success" || running != 0 || charges != 1 {
				test.Fatalf("settlement incomplete after the wait: state=%q running=%d charges=%d", state, running, charges)
			}
			// The request-time minute is the attribution; a wall-clock crossing
			// during the terminal wait must not move it.
			if minute != start.Format("2006-01-02T15:04") {
				test.Fatalf("minute attribution changed across the wait: %q", minute)
			}
			next := gatewayCall(fixture, fixture.key)
			if next.Status != 200 {
				test.Fatalf("call after the wait: status=%d code=%q", next.Status, next.Code)
			}
			if fixture.server.degraded.Load() {
				test.Fatal("the gateway stayed degraded after the writer recovered")
			}
		})
	}
}

// synchronousLog keeps a captured log stream readable while tests that run in
// parallel keep writing: the standard logger serialises its own writes, and this
// buffer serialises reads against them.
type synchronousLog struct {
	mu     sync.Mutex
	buffer bytes.Buffer
}

func (capture *synchronousLog) Write(data []byte) (int, error) {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	return capture.buffer.Write(data)
}

func (capture *synchronousLog) String() string {
	capture.mu.Lock()
	defer capture.mu.Unlock()
	return capture.buffer.String()
}

func captureLogs(test *testing.T) *synchronousLog {
	test.Helper()
	capture := &synchronousLog{}
	previous := log.Writer()
	log.SetOutput(capture)
	test.Cleanup(func() { log.SetOutput(previous) })
	return capture
}

func diagnosticLine(logs, prefix string) string {
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, prefix) {
			return line
		}
	}
	return ""
}

func assertNoSensitiveLog(test *testing.T, logs string, secrets ...string) {
	test.Helper()
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		if strings.Contains(logs, secret) {
			test.Fatalf("diagnostics leaked sensitive text %q: %s", secret, logs)
		}
	}
}

func storedRowCount(test *testing.T, fixture *governedFixture, table string) int {
	test.Helper()
	var count int
	if err := fixture.store.DB.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil {
		test.Fatalf("count %s: %v", table, err)
	}
	return count
}

// TestStorageFailureDiagnostics pins both halves of the request-path write
// diagnostics that the host receipt could not answer: a wait that eventually
// commits must leave an attributed storage_wait_retry line, and an exhausted
// hard failure must leave storage_write_failed with the operation and error
// class while the public 503 envelope stays byte-compatible, the process stays
// degraded, and request rows stop growing.
func TestStorageFailureDiagnostics(test *testing.T) {
	test.Run("retry_succeeds", func(test *testing.T) {
		fixture := singleResourceInstallation(test, false)
		capture := captureLogs(test)
		restore := holdWriterBetweenAdmissionAndTerminal(test, fixture, 2600*time.Millisecond)
		defer restore()
		receipt := gatewayCall(fixture, fixture.key)
		if receipt.Status != 200 {
			test.Fatalf("request across a writer wait: status=%d code=%q body=%s", receipt.Status, receipt.Code, receipt.Body)
		}
		logs := capture.String()
		line := diagnosticLine(logs, "storage_wait_retry operation=finish_attempt attempt=1 error=")
		if line == "" {
			test.Fatalf("a committed wait left no attributed retry line: %s", logs)
		}
		if strings.HasSuffix(strings.TrimSpace(line), "error=") {
			test.Fatalf("retry line carries no error class: %q", line)
		}
		if strings.Contains(logs, "storage_write_failed") {
			test.Fatalf("a retried wait reported a terminal write failure: %s", logs)
		}
		assertNoSensitiveLog(test, logs, fixture.key, "terminal write wait", "Bearer ")
	})

	test.Run("hard_failure_stops_writes", func(test *testing.T) {
		fixture := singleResourceInstallation(test, false)
		// A trigger is a deterministic hard storage fault: it aborts the INSERT
		// without deleting rows or changing any product assertion.
		if _, err := fixture.store.DB.Exec("CREATE TRIGGER injected_start_failure BEFORE INSERT ON requests BEGIN SELECT RAISE(FAIL,'injected start failure'); END"); err != nil {
			test.Fatalf("inject hard storage fault: %v", err)
		}
		before := map[string]int{}
		for _, table := range []string{"requests", "admissions", "charge_entries"} {
			before[table] = storedRowCount(test, fixture, table)
		}
		capture := captureLogs(test)
		first := gatewayCall(fixture, fixture.key)
		if first.Status != 503 {
			test.Fatalf("hard write failure: status=%d body=%s", first.Status, first.Body)
		}
		var envelope struct {
			Error struct {
				Message string `json:"message"`
				Type    string `json:"type"`
				Code    string `json:"code"`
			} `json:"error"`
			RequestID string `json:"request_id"`
		}
		if err := json.Unmarshal([]byte(first.Body), &envelope); err != nil {
			test.Fatalf("public 503 envelope: %v %s", err, first.Body)
		}
		if envelope.Error.Code != "storage_unavailable" || envelope.Error.Type != "relay_error" ||
			envelope.Error.Message != "Request could not be completed: storage_unavailable" {
			test.Fatalf("public 503 contract changed: %s", first.Body)
		}
		if envelope.RequestID == "" || envelope.RequestID != first.ID {
			test.Fatalf("public request id changed: header=%q body=%q", first.ID, envelope.RequestID)
		}
		logs := capture.String()
		line := diagnosticLine(logs, "storage_write_failed operation=start error=injected start failure")
		if line == "" {
			test.Fatalf("the hard failure left no attributed diagnostic: %s", logs)
		}
		if !fixture.server.degraded.Load() {
			test.Fatal("a hard write failure no longer latches degraded")
		}
		second := gatewayCall(fixture, fixture.key)
		if second.Status != 503 || second.Code != "storage_unavailable" {
			test.Fatalf("degraded gateway served after failure: status=%d code=%q", second.Status, second.Code)
		}
		for _, table := range []string{"requests", "admissions", "charge_entries"} {
			if after := storedRowCount(test, fixture, table); after != before[table] {
				test.Fatalf("%s grew after the gateway stopped writing: %d -> %d", table, before[table], after)
			}
		}
		assertNoSensitiveLog(test, logs, fixture.key, "terminal write wait", "Bearer ")
	})
}

// TestRejectedStartFailureKeepsPublicContract pins the rejection seam that the
// merge routed through rejectWith + storageFailureCause("start_rejected"): a
// hard write failure while recording a rejected request must keep the historical
// 503 envelope (not surface the band's own 401/400), log the operation and error
// class, latch degraded, and stop writing rows. Taking either side of the merge
// wholesale would lose the wrapper or the attribution.
func TestRejectedStartFailureKeepsPublicContract(test *testing.T) {
	fixture := singleResourceInstallation(test, false)
	if _, err := fixture.store.DB.Exec("CREATE TRIGGER injected_start_failure BEFORE INSERT ON requests BEGIN SELECT RAISE(FAIL,'injected start failure'); END"); err != nil {
		test.Fatalf("inject hard storage fault: %v", err)
	}
	before := map[string]int{}
	for _, table := range []string{"requests", "admissions", "charge_entries"} {
		before[table] = storedRowCount(test, fixture, table)
	}
	capture := captureLogs(test)
	// An unusable credential takes the rejection path, which records the request
	// row before answering 401.
	receipt := gatewayCall(fixture, "")
	if receipt.Status != 503 {
		test.Fatalf("rejected start with a hard fault: status=%d body=%s", receipt.Status, receipt.Body)
	}
	var envelope struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal([]byte(receipt.Body), &envelope); err != nil {
		test.Fatalf("public 503 envelope: %v %s", err, receipt.Body)
	}
	if envelope.Error.Code != "storage_unavailable" || envelope.Error.Type != "relay_error" ||
		envelope.Error.Message != "Request could not be completed: storage_unavailable" {
		test.Fatalf("public rejection contract changed: %s", receipt.Body)
	}
	if envelope.RequestID == "" || envelope.RequestID != receipt.ID {
		test.Fatalf("public request id changed: header=%q body=%q", receipt.ID, envelope.RequestID)
	}
	logs := capture.String()
	if diagnosticLine(logs, "storage_write_failed operation=start_rejected error=injected start failure") == "" {
		test.Fatalf("the rejected write left no attributed diagnostic: %s", logs)
	}
	if !fixture.server.degraded.Load() {
		test.Fatal("a rejected request's hard write failure no longer latches degraded")
	}
	next := gatewayCall(fixture, fixture.key)
	if next.Status != 503 || next.Code != "storage_unavailable" {
		test.Fatalf("degraded gateway served after the rejection failure: status=%d code=%q", next.Status, next.Code)
	}
	for _, table := range []string{"requests", "admissions", "charge_entries"} {
		if after := storedRowCount(test, fixture, table); after != before[table] {
			test.Fatalf("%s grew after the gateway stopped writing: %d -> %d", table, before[table], after)
		}
	}
	assertNoSensitiveLog(test, logs, fixture.key, "Bearer ")
}
