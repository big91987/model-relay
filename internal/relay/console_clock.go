package relay

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"time"
)

const consoleClockTable = "CREATE TABLE IF NOT EXISTS console_clock(id INTEGER PRIMARY KEY CHECK(id=1), effective TEXT NOT NULL);"

func (server *Server) advanceClock(writer http.ResponseWriter) bool {
	if err := server.Store.advanceClock(); err != nil {
		server.storageFailureCause("advance_clock", err)
	} else {
		return true
	}
	failure(writer, 503, "storage_unavailable", "")
	return false
}

func initializeConsoleClock(transaction *sql.Tx) error {
	if _, err := transaction.Exec(consoleClockTable); err != nil {
		return err
	}
	var count int
	if err := transaction.QueryRow("SELECT count(*) FROM console_clock").Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return nil
	}
	latest := time.Time{}
	rows, err := transaction.Query("SELECT accepted FROM admissions")
	if err != nil {
		return err
	}
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			rows.Close()
			return err
		}
		observed, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			rows.Close()
			return errors.New("invalid persisted admission time")
		}
		if observed.After(latest) {
			latest = observed
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	_, err = transaction.Exec("INSERT INTO console_clock VALUES(1,?)", latest.UTC().Format(time.RFC3339Nano))
	return err
}

// advanceClock persists the exact observed UTC high water on every call, so a
// restart can never move any later decision (key expiry, revocation, a limit
// window) back to a time before it was observed. The write is exact at
// nanosecond precision: it is never rounded, truncated to a second, or moved
// into the future, and the minute/period attribution is unchanged.
//
// Each request advances the clock at its entry, in the admission transaction
// and in the routing selection; every one of those observations is a decision
// point for expiry or revocation, so each one still commits its own exact
// value. The only change here is that a wait which timed out on the single WAL
// writer (the transaction rolled back) is retried with a fresh deadline before
// the request is failed.
//
// The in-process clock state is owned by the committed write, not by an
// attempt: the observation, the drift and the sticky warning are only published
// after Commit succeeds, so a rolled-back and retried attempt can never latch
// the warning or raise the effective high water on the strength of a value the
// database did not accept.
func (store *Store) advanceClock() error {
	if store.Schema < 3 {
		return nil
	}
	var committed time.Time
	var drift time.Duration
	persist := func() error {
		transaction, err := store.DB.Begin()
		if err != nil {
			return err
		}
		defer transaction.Rollback()
		var text string
		if err := transaction.QueryRow("SELECT effective FROM console_clock WHERE id=1").Scan(&text); err != nil {
			return err
		}
		previous, err := time.Parse(time.RFC3339Nano, text)
		if err != nil {
			return errors.New("invalid effective clock")
		}
		observed := store.wallTime()
		drift = previous.Sub(observed)
		if previous.After(observed) {
			observed = previous
		}
		if _, err := transaction.Exec("UPDATE console_clock SET effective=? WHERE id=1", observed.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
		if err := transaction.Commit(); err != nil {
			return err
		}
		committed = observed
		return nil
	}
	if err := retryStorageWait("advance_clock", storageAttempts, persist); err != nil {
		return err
	}
	store.clockMu.Lock()
	warn := drift > time.Minute && !store.clockWarned
	if warn {
		store.clockWarned = true
	}
	if committed.After(store.effectiveTime) {
		store.effectiveTime = committed
	}
	store.clockMu.Unlock()
	if warn {
		log.Print("effective_clock_rollback: UTC high water retained; verify host time synchronization; do not reset database windows")
	}
	return nil
}
