package relay

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sqlite3 "github.com/mattn/go-sqlite3"
)

// TestRequestStartRetriesWhileWriterIsBusy holds the single SQLite connection
// longer than one request-path transaction deadline. The first attempt must
// exhaust its deadline, and the bounded retry must commit once the writer is
// free instead of failing the request.
func TestRequestStartRetriesWhileWriterIsBusy(t *testing.T) {
	store, _ := consoleInstallation(t)
	ready := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		connection, err := store.DB.Conn(context.Background())
		if err != nil {
			t.Errorf("occupy writer: %v", err)
			close(ready)
			return
		}
		defer connection.Close()
		close(ready)
		ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
		defer cancel()
		// An unbounded recursive CTE keeps the one connection busy until the
		// context interrupts it, modelling a checkpoint or fsync stall.
		connection.ExecContext(ctx, "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c) SELECT sum(x) FROM c")
	}()
	<-ready
	started := time.Now()
	record := Record{ID: "retry-start-request", Time: time.Now().UTC().Format(time.RFC3339Nano), Alias: "unrouted"}
	err := store.Start(record)
	elapsed := time.Since(started)
	<-done
	if err != nil {
		t.Fatalf("request start across a busy writer: %v", err)
	}
	if elapsed < storageAttemptTimeout {
		t.Fatalf("the first attempt did not reach the deadline; elapsed=%s", elapsed)
	}
	var state string
	if err := store.DB.QueryRow("SELECT state FROM requests WHERE id=?", record.ID).Scan(&state); err != nil || state != "started" {
		t.Fatalf("retried start row: state=%q err=%v", state, err)
	}
}

// TestTransientStorageWaitClassification pins the error classes the bounded
// retry treats as a rolled-back wait: only deadline/cancellation and SQLite
// busy/locked. Every other error is a hard storage fault and is not retried.
func TestTransientStorageWaitClassification(t *testing.T) {
	if !transientStorageWait(context.DeadlineExceeded) || !transientStorageWait(context.Canceled) {
		t.Fatal("deadline and cancellation must classify as transient waits")
	}
	if !transientStorageWait(sqlite3.Error{Code: sqlite3.ErrBusy}) || !transientStorageWait(sqlite3.Error{Code: sqlite3.ErrLocked}) {
		t.Fatal("SQLite busy/locked must classify as a transient wait")
	}
	if transientStorageWait(errors.New("no such index: admissions_clock")) || transientStorageWait(sqlite3.Error{Code: sqlite3.ErrIoErr}) {
		t.Fatal("hard storage errors must not classify as transient")
	}
	if transientStorageWait(nil) {
		t.Fatal("nil must not classify as a wait")
	}
}

// TestClockPersistsExactSubSecondHighWater pins the durable clock contract that
// the sustained-load fix must not weaken: every observation persists its exact
// nanosecond value (never truncated to a second and never rounded forward), so
// a restart under a rolled-back host clock cannot move time back before an
// expiry, revocation or limit-window observation. Two observations inside the
// same UTC second are the case a per-second coalescing would lose.
func TestClockPersistsExactSubSecondHighWater(t *testing.T) {
	root := t.TempDir()
	directory := filepath.Join(root, "data")
	keyFile := filepath.Join(root, "key")
	if _, err := InitConsole(directory, keyFile); err != nil {
		t.Fatal(err)
	}
	store, err := Open(directory, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 12, 5, 12, 0, 0, 100_000_000, time.UTC)
	second := time.Date(2026, 12, 5, 12, 0, 0, 900_000_000, time.UTC)
	store.clock = func() time.Time { return first }
	if err := store.advanceClock(); err != nil {
		t.Fatal(err)
	}
	store.clock = func() time.Time { return second }
	if err := store.advanceClock(); err != nil {
		t.Fatal(err)
	}
	var text string
	if err := store.DB.QueryRow("SELECT effective FROM console_clock WHERE id=1").Scan(&text); err != nil {
		t.Fatal(err)
	}
	parsed, err := time.Parse(time.RFC3339Nano, text)
	if err != nil {
		t.Fatal(err)
	}
	if !parsed.Equal(second) {
		t.Fatalf("durable clock is %s, want the exact later observation %s", parsed, second)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(directory, keyFile)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	// The host clock is now behind the last observation, inside the same
	// second. The recovered floor must still be the exact later value.
	reopened.clock = func() time.Time { return first }
	if !reopened.now().Equal(second) {
		t.Fatalf("recovered clock %s, want %s", reopened.now(), second)
	}
	if err := reopened.advanceClock(); err != nil {
		t.Fatal(err)
	}
	if err := reopened.DB.QueryRow("SELECT effective FROM console_clock WHERE id=1").Scan(&text); err != nil {
		t.Fatal(err)
	}
	parsed, err = time.Parse(time.RFC3339Nano, text)
	if err != nil {
		t.Fatal(err)
	}
	if !parsed.Equal(second) || !reopened.now().Equal(second) {
		t.Fatalf("a within-second rollback lowered the durable floor: row=%s now=%s", parsed, reopened.now())
	}
}

// TestAdvanceClockLatchRequiresCommittedWrite pins the ownership rule for the
// in-process clock state: the sticky drift warning and the effective high water
// may only be published from a clock write the database committed. A
// controlled trigger fails the UPDATE after the drift was observed; the failed
// attempt must leave both the process state and the durable row untouched. Once
// the trigger is gone, the same rolled-back host clock must latch the warning
// exactly once on the committed attempt.
func TestAdvanceClockLatchRequiresCommittedWrite(test *testing.T) {
	store, _ := consoleInstallation(test)
	effective := time.Date(2026, 12, 5, 12, 0, 0, 500_000_000, time.UTC)
	store.clock = func() time.Time { return effective }
	if err := store.advanceClock(); err != nil {
		test.Fatalf("establish the high water: %v", err)
	}
	if _, err := store.DB.Exec("CREATE TRIGGER clock_write_blocked BEFORE UPDATE ON console_clock BEGIN SELECT RAISE(ABORT, 'controlled clock write failure'); END"); err != nil {
		test.Fatalf("install the controlled clock write failure: %v", err)
	}
	rolledBack := func() time.Time { return effective.Add(-10 * time.Minute) }
	store.clock = rolledBack
	if err := store.advanceClock(); err == nil {
		test.Fatal("the controlled clock write failure was not reported")
	}
	store.clockMu.RLock()
	warned, current := store.clockWarned, store.effectiveTime
	store.clockMu.RUnlock()
	if warned {
		test.Fatal("a rolled-back clock write latched the sticky drift warning")
	}
	if !current.Equal(effective) {
		test.Fatalf("a rolled-back clock write raised the effective high water: got %s want %s", current, effective)
	}
	var text string
	if err := store.DB.QueryRow("SELECT effective FROM console_clock WHERE id=1").Scan(&text); err != nil {
		test.Fatalf("read durable clock: %v", err)
	}
	durable, err := time.Parse(time.RFC3339Nano, text)
	if err != nil || !durable.Equal(effective) {
		test.Fatalf("a rolled-back clock write changed the durable row: %q err=%v", text, err)
	}

	if _, err := store.DB.Exec("DROP TRIGGER clock_write_blocked"); err != nil {
		test.Fatalf("remove the controlled clock write failure: %v", err)
	}
	if err := store.advanceClock(); err != nil {
		test.Fatalf("committed rollback observation: %v", err)
	}
	store.clockMu.RLock()
	warned, current = store.clockWarned, store.effectiveTime
	store.clockMu.RUnlock()
	if !warned {
		test.Fatal("a committed drift beyond one minute did not latch the warning")
	}
	if !current.Equal(effective) {
		test.Fatalf("the high water moved backwards on commit: got %s want %s", current, effective)
	}
	if err := store.DB.QueryRow("SELECT effective FROM console_clock WHERE id=1").Scan(&text); err != nil {
		test.Fatalf("re-read durable clock: %v", err)
	}
	if durable, err = time.Parse(time.RFC3339Nano, text); err != nil || !durable.Equal(effective) {
		test.Fatalf("the durable high water was lowered by the rollback observation: %q err=%v", text, err)
	}
}

// TestBeginAttemptRetriesWhileWriterIsBusy holds the single writer from the
// second routing-observation read of one request: the first is the routing
// clock before the candidate reads, the second is the latency selection after
// every read and immediately before the decision/attempt transaction — the
// exact write the merge wrapped in retryStorageWait("begin_attempt"). The
// bounded retry must commit the routing write once, leaving no duplicate attempt
// rows, and the request must still be settled; the pre-merge shape failed the
// request and latched degraded.
func TestBeginAttemptRetriesWhileWriterIsBusy(test *testing.T) {
	fixture := singleResourceInstallation(test, false)
	var once sync.Once
	var observations atomic.Int32
	ready := make(chan struct{})
	release := make(chan struct{})
	var holdErr error
	fixture.server.latencyClock = func() time.Time {
		if observations.Add(1) == 2 {
			once.Do(func() {
				go func() {
					connection, err := fixture.store.DB.Conn(context.Background())
					if err != nil {
						holdErr = err
						close(ready)
						close(release)
						return
					}
					defer connection.Close()
					close(ready)
					ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
					defer cancel()
					// An unbounded recursive CTE keeps the one connection busy
					// until the context interrupts it, modelling a stall.
					connection.ExecContext(ctx, "WITH RECURSIVE c(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM c) SELECT sum(x) FROM c")
					close(release)
				}()
				<-ready
			})
		}
		return time.Unix(0, fixture.clock.Load())
	}
	capture := captureLogs(test)
	began := time.Now()
	receipt := gatewayCall(fixture, fixture.key)
	elapsed := time.Since(began)
	<-release
	if holdErr != nil {
		test.Fatalf("occupy writer: %v", holdErr)
	}
	if receipt.Status != 200 {
		test.Fatalf("routing write across a writer wait: status=%d code=%q body=%s", receipt.Status, receipt.Code, receipt.Body)
	}
	if elapsed < storageAttemptTimeout {
		test.Fatalf("the routing write did not reach its deadline; elapsed=%s", elapsed)
	}
	logs := capture.String()
	if diagnosticLine(logs, "storage_wait_retry operation=begin_attempt attempt=1 error=") == "" {
		test.Fatalf("the routing wait left no attributed retry line: %s", logs)
	}
	if strings.Contains(logs, "storage_write_failed") {
		test.Fatalf("a retried routing write reported a terminal failure: %s", logs)
	}
	if fixture.server.degraded.Load() {
		test.Fatal("a routing write wait marked the process degraded")
	}
	var attempts, decisions int
	if err := fixture.store.DB.QueryRow("SELECT count(*) FROM request_attempts WHERE request_id=?", receipt.ID).Scan(&attempts); err != nil {
		test.Fatalf("attempt rows: %v", err)
	}
	if err := fixture.store.DB.QueryRow("SELECT count(*) FROM request_route_decisions WHERE request_id=?", receipt.ID).Scan(&decisions); err != nil {
		test.Fatalf("decision rows: %v", err)
	}
	var state string
	var running, charges int
	if err := fixture.store.DB.QueryRow("SELECT state FROM requests WHERE id=?", receipt.ID).Scan(&state); err != nil {
		test.Fatalf("request row: %v", err)
	}
	if err := fixture.store.DB.QueryRow("SELECT running FROM admissions WHERE request_id=?", receipt.ID).Scan(&running); err != nil {
		test.Fatalf("admission row: %v", err)
	}
	if err := fixture.store.DB.QueryRow("SELECT count(*) FROM charge_entries WHERE request_id=?", receipt.ID).Scan(&charges); err != nil {
		test.Fatalf("charge row: %v", err)
	}
	if attempts != 1 || decisions != 1 {
		test.Fatalf("retry duplicated routing rows: attempts=%d decisions=%d", attempts, decisions)
	}
	if state != "success" || running != 0 || charges != 1 {
		test.Fatalf("settlement incomplete after the routing wait: state=%q running=%d charges=%d", state, running, charges)
	}
	next := gatewayCall(fixture, fixture.key)
	if next.Status != 200 {
		test.Fatalf("call after the routing wait: status=%d code=%q", next.Status, next.Code)
	}
}
