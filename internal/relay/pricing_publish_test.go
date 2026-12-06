package relay

import "testing"

// priceFixture seeds two speech candidates so the count, duplicate and tenant
// rate rules can be exercised over the real management HTTP path.
func priceFixture(t *testing.T) (*speechFixture, []map[string]any) {
	t.Helper()
	fixture := newSpeechFixture(t)
	if status, _ := fixture.admin.call("POST", "upstreams", map[string]any{"name": "Second controlled speech", "url": "https://speech2.example/v1", "token": "controlled-speech-token-2", "enabled": true}, "price-upstream-2"); status != 201 {
		t.Fatalf("second upstream: %d", status)
	}
	status, model := fixture.admin.call("GET", "models/voice", nil, "")
	if status != 200 {
		t.Fatalf("read model: %d", status)
	}
	revision := int64(model["revision"].(float64))
	candidates := []map[string]any{
		{"upstream_id": 1, "remote_model": "speech-2.8-hd", "enabled": true, "priority": 0, "weight": 1},
		{"upstream_id": 2, "remote_model": "speech-2.8-hd", "enabled": true, "priority": 0, "weight": 1},
	}
	if status, _ := fixture.admin.call("PATCH", "models/voice", map[string]any{"expected_revision": revision, "enabled": true, "candidates": candidates}, "price-model-2"); status != 200 {
		t.Fatalf("model with two candidates: %d", status)
	}
	return fixture, candidates
}

func priceRow(upstream int64, cost, tenant int) map[string]any {
	return map[string]any{"upstream_id": upstream, "cost_character_rate": cost, "tenant_character_rate": tenant}
}

func countTable(t *testing.T, fixture *speechFixture, table string) int {
	t.Helper()
	var count int
	if err := fixture.server.Store.DB.QueryRow("SELECT count(*) FROM " + table).Scan(&count); err != nil {
		t.Fatal(table, err)
	}
	return count
}

// TestPricePublishRejectionMatrixIsAtomic drives every rejection through the
// console API and asserts that neither prices nor operation records move.
func TestPricePublishRejectionMatrixIsAtomic(t *testing.T) {
	fixture, _ := priceFixture(t)
	cases := []struct {
		name      string
		operation string
		body      map[string]any
		status    int
		code      string
	}{
		{"missing_quotes", "case-missing", map[string]any{"prices": []map[string]any{}}, 400, "invalid_prices"},
		{"bad_effective", "case-effective", map[string]any{"effective_at": "not-a-time", "prices": []map[string]any{priceRow(1, 100, 1000), priceRow(2, 100, 1000)}}, 400, "invalid_effective_at"},
		{"candidate_count", "case-count", map[string]any{"prices": []map[string]any{priceRow(1, 100, 1000)}}, 400, "all_candidate_prices_required"},
		{"duplicate", "case-duplicate", map[string]any{"prices": []map[string]any{priceRow(1, 100, 1000), priceRow(1, 100, 1000)}}, 400, "duplicate_price"},
		{"tenant_rate", "case-tenant", map[string]any{"prices": []map[string]any{priceRow(1, 100, 1000), priceRow(2, 100, 2000)}}, 400, "tenant_rates_must_match"},
		{"invalid_rate", "case-rate", map[string]any{"prices": []map[string]any{priceRow(1, -1, 1000), priceRow(2, -1, 1000)}}, 400, "invalid_rate"},
		{"invalid_quote", "case-quote", map[string]any{"prices": []map[string]any{map[string]any{"upstream_id": 1, "cost_character_rate": 100, "tenant_character_rate": 1000, "cost_input_rate": 1}, priceRow(2, 100, 1000)}}, 400, "invalid_prices"},
		{"missing_candidate", "case-candidate", map[string]any{"prices": []map[string]any{priceRow(1, 100, 1000), priceRow(9, 100, 1000)}}, 400, "route_candidate_required"},
		{"missing_idempotency", "", map[string]any{"prices": []map[string]any{priceRow(1, 100, 1000), priceRow(2, 100, 1000)}}, 409, "idempotency_key_required"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			prices, operations := countTable(t, fixture, "prices"), countTable(t, fixture, "console_operations")
			status, body := fixture.admin.call("POST", "models/voice/prices", test.body, test.operation)
			if status != test.status {
				t.Fatalf("status %d, wanted %d: %+v", status, test.status, body)
			}
			code, _ := body["error"].(map[string]any)["code"].(string)
			if code != test.code {
				t.Fatalf("code %q, wanted %q: %+v", code, test.code, body)
			}
			if afterPrices, afterOperations := countTable(t, fixture, "prices"), countTable(t, fixture, "console_operations"); afterPrices != prices || afterOperations != operations {
				t.Fatalf("partial write: prices %d->%d operations %d->%d", prices, afterPrices, operations, afterOperations)
			}
		})
	}
}

// TestPricePublishWriteFailureLeavesNoPartialRows injects a hard insert failure
// after the operation has written nothing, covering the commit path.
func TestPricePublishWriteFailureLeavesNoPartialRows(t *testing.T) {
	fixture, _ := priceFixture(t)
	if _, err := fixture.server.Store.DB.Exec("CREATE TRIGGER price_write_abort BEFORE INSERT ON prices BEGIN SELECT RAISE(ABORT,'controlled price write failure'); END"); err != nil {
		t.Fatal(err)
	}
	prices, operations := countTable(t, fixture, "prices"), countTable(t, fixture, "console_operations")
	status, body := fixture.admin.call("POST", "models/voice/prices", map[string]any{"prices": []map[string]any{priceRow(1, 100, 1000), priceRow(2, 100, 1000)}}, "write-failure")
	if status != 503 {
		t.Fatalf("status %d, wanted 503: %+v", status, body)
	}
	if afterPrices, afterOperations := countTable(t, fixture, "prices"), countTable(t, fixture, "console_operations"); afterPrices != prices || afterOperations != operations {
		t.Fatalf("partial write after failure: prices %d->%d operations %d->%d", prices, afterPrices, operations, afterOperations)
	}
}

// TestPricePublishAppliesAndReplaysIdempotently covers a valid publication and
// a repeated operation id: the second call reports already_applied and writes
// no new price row.
func TestPricePublishAppliesAndReplaysIdempotently(t *testing.T) {
	fixture, _ := priceFixture(t)
	prices := countTable(t, fixture, "prices")
	body := map[string]any{"prices": []map[string]any{priceRow(1, 100, 1000), priceRow(2, 100, 1000)}}
	status, first := fixture.admin.call("POST", "models/voice/prices", body, "valid-publish")
	if status != 201 || first["unit"] != "micro_usd_per_million_characters" {
		t.Fatalf("valid publish: %d %+v", status, first)
	}
	status, second := fixture.admin.call("POST", "models/voice/prices", body, "valid-publish")
	if status != 200 || second["already_applied"] != true {
		t.Fatalf("idempotent replay: %d %+v", status, second)
	}
	if after := countTable(t, fixture, "prices"); after != prices+2 {
		t.Fatalf("price rows after publish/replay: %d -> %d", prices, after)
	}
}
