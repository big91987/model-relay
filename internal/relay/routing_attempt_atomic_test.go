package relay

import (
	"encoding/json"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
)

// TestRouteDecisionWriteFailureIsAtomic injects a hard failure into the first
// decision insert. The request must fail with storage_unavailable, must not
// touch the upstream, and must leave no decision, evidence or attempt row: the
// three records share one transaction.
func TestRouteDecisionWriteFailureIsAtomic(t *testing.T) {
	var upstreamCalls atomic.Int64
	value := newFixture(t, func(writer http.ResponseWriter, request *http.Request) {
		upstreamCalls.Add(1)
		writer.Header().Set("Content-Type", "application/json")
		io.WriteString(writer, `{"choices":[{"message":{"role":"assistant","content":"unexpected"}}]}`)
	})
	if _, err := value.store.DB.Exec("CREATE TRIGGER decision_write_abort BEFORE INSERT ON request_route_decisions BEGIN SELECT RAISE(ABORT,'controlled decision write failure'); END"); err != nil {
		t.Fatal(err)
	}
	response := value.call(t, ordinary)
	data, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 503 {
		t.Fatalf("status %d, wanted 503; %s", response.StatusCode, data)
	}
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &body); err != nil || body.Error.Code != "storage_unavailable" {
		t.Fatalf("error code: %s (%v)", data, err)
	}
	id := response.Header.Get("X-Request-ID")
	if id == "" {
		t.Fatal("request id missing")
	}
	for _, table := range []string{"request_route_decisions", "route_selection_evidence", "request_attempts"} {
		var count int
		if err := value.store.DB.QueryRow("SELECT count(*) FROM "+table+" WHERE request_id=?", id).Scan(&count); err != nil {
			t.Fatal(table, err)
		}
		if count != 0 {
			t.Fatalf("partial %s rows after rejected write: %d", table, count)
		}
	}
	if upstreamCalls.Load() != 0 {
		t.Fatalf("upstream called %d times after rejected decision write", upstreamCalls.Load())
	}
}
