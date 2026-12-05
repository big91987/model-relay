package relay

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// schemaTwelveInstallation creates a real schema 12 installation and returns
// its location. Tests seed it through the same tables the product uses and
// then run the published 12→13 upgrade, so conservation is checked against the
// actual migration instead of a hand-built database.
func schemaTwelveInstallation(test *testing.T) (Location, string) {
	test.Helper()
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		test.Fatal("schema twelve location", err)
	}
	if _, err := initSchemaAt(location, 12); err != nil {
		test.Fatal("schema twelve init", err)
	}
	store, err := openLocation(location, true)
	if err != nil {
		test.Fatal("schema twelve open", err)
	}
	defer store.Close()
	seedPerformanceHistory(test, store, 600)
	return location, root
}

// performanceCounts is the conservation snapshot of every table schema 13 can
// touch plus the monetary sums that must survive an index-only migration.
type performanceCounts struct {
	Requests, Admissions, Charges, Prices, Legacy, Bills, Corrections int64
	Cost, Fee, BillCost, BillFee                                      int64
}

func performanceSnapshot(test *testing.T, store *Store) performanceCounts {
	test.Helper()
	var value performanceCounts
	queries := []struct {
		target *int64
		sql    string
	}{
		{&value.Requests, "SELECT count(*) FROM requests"},
		{&value.Admissions, "SELECT count(*) FROM admissions"},
		{&value.Charges, "SELECT count(*) FROM charge_entries"},
		{&value.Prices, "SELECT count(*) FROM request_prices"},
		{&value.Legacy, "SELECT count(*) FROM legacy_pending"},
		{&value.Bills, "SELECT count(*) FROM bills"},
		{&value.Corrections, "SELECT count(*) FROM bill_corrections"},
		{&value.Cost, "SELECT coalesce(sum(cost),0) FROM charge_entries"},
		{&value.Fee, "SELECT coalesce(sum(fee),0) FROM charge_entries"},
		{&value.BillCost, "SELECT coalesce(sum(original_cost),0) FROM bills"},
		{&value.BillFee, "SELECT coalesce(sum(original_fee),0) FROM bills"},
	}
	for _, query := range queries {
		if err := store.DB.QueryRow(query.sql).Scan(query.target); err != nil {
			test.Fatalf("snapshot %q: %v", query.sql, err)
		}
	}
	return value
}

func TestPerformanceIndexUpgradeConservation(test *testing.T) {
	test.Parallel()
	location, root := schemaTwelveInstallation(test)
	source, err := openLocation(location, true)
	if err != nil {
		test.Fatal("source open", err)
	}
	before := performanceSnapshot(test, source)
	source.Close()
	if before.Requests == 0 || before.Admissions == 0 || before.Charges == 0 || before.Legacy == 0 || before.Corrections == 0 {
		test.Fatal("schema twelve fixture incomplete", before)
	}
	result, err := UpgradeConsoleAt(location, filepath.Join(root, "upgrade.tar"))
	if err != nil || result.Result != "migrated" || result.FromSchema != 12 || result.Schema != performanceSchemaLevel {
		test.Fatal("schema 12 to 13 upgrade", result, err)
	}
	upgraded, err := OpenAt(location)
	if err != nil {
		test.Fatal("upgraded open", err)
	}
	defer upgraded.Close()
	after := performanceSnapshot(test, upgraded)
	if before != after {
		test.Fatalf("index migration changed data: before=%+v after=%+v", before, after)
	}
	// The migrated installation carries exactly the fresh-install index set.
	transaction, err := upgraded.DB.Begin()
	if err != nil {
		test.Fatal("index transaction", err)
	}
	defer transaction.Rollback()
	if err := validatePerformanceIndexes(transaction); err != nil {
		test.Fatal("migrated index set", err)
	}
	if err := integrity(transaction); err != nil {
		test.Fatal("migrated integrity", err)
	}
}

func TestPerformanceIndexMigrationFailureRetainsSource(test *testing.T) {
	test.Parallel()
	location, root := schemaTwelveInstallation(test)
	source, err := openLocation(location, true)
	if err != nil {
		test.Fatal("source open", err)
	}
	// A same-name index on another table makes the first schema 13 CREATE INDEX
	// fail inside the migration transaction.
	if _, err := source.DB.Exec("CREATE INDEX admissions_clock ON requests(time)"); err != nil {
		test.Fatal("conflict index", err)
	}
	before := performanceSnapshot(test, source)
	source.Close()
	archive := filepath.Join(root, "failed-upgrade.tar")
	result, err := UpgradeConsoleAt(location, archive)
	if err == nil || result.Result == "migrated" {
		test.Fatal("conflicting index must fail the migration", result, err)
	}
	retained, err := openLocation(location, true)
	if err != nil {
		test.Fatal("source retained open", err)
	}
	defer retained.Close()
	var version int
	if err := retained.DB.QueryRow("SELECT version FROM meta").Scan(&version); err != nil || version != 12 {
		test.Fatal("failed migration changed version", version, err)
	}
	after := performanceSnapshot(test, retained)
	if before != after {
		test.Fatalf("failed migration changed data: before=%+v after=%+v", before, after)
	}
	if info, err := filepath.Glob(archive); err != nil || len(info) != 1 {
		test.Fatal("pre-migration backup retained", info, err)
	}
}

// explainPlan returns the flattened EXPLAIN QUERY PLAN detail lines for one
// statement with its bound arguments.
func explainPlan(test *testing.T, transaction *sql.Tx, statement string, arguments ...any) []string {
	test.Helper()
	rows, err := transaction.Query("EXPLAIN QUERY PLAN "+statement, arguments...)
	if err != nil {
		test.Fatalf("explain %q: %v", statement, err)
	}
	defer rows.Close()
	details := []string{}
	for rows.Next() {
		var id, parent, notUsed int
		var detail string
		if rows.Scan(&id, &parent, &notUsed, &detail) != nil {
			test.Fatal("explain scan")
		}
		details = append(details, detail)
	}
	if rows.Err() != nil {
		test.Fatal("explain rows", rows.Err())
	}
	return details
}

func joinedPlan(details []string) string { return strings.Join(details, " | ") }

// assertIndexedGrowthRead asserts a growth table is reached through an index
// (SEARCH with a key, or a covering/index scan when the query itself bounds the
// rows) and never through an unindexed full scan.
func assertIndexedGrowthRead(test *testing.T, name string, details []string, table string) {
	test.Helper()
	used := false
	for _, detail := range details {
		if strings.Contains(detail, "USING") && strings.Contains(detail, "INDEX") && strings.Contains(detail, table) {
			used = true
		}
	}
	if !used {
		test.Fatalf("%s must read %s through an index: %s", name, table, joinedPlan(details))
	}
	for _, detail := range details {
		trimmed := strings.TrimSpace(detail)
		if strings.HasPrefix(trimmed, "SCAN "+table) && !strings.Contains(detail, "USING") {
			test.Fatalf("%s full-scans %s: %s", name, table, joinedPlan(details))
		}
		if strings.Contains(detail, "TEMP B-TREE") {
			test.Fatalf("%s creates a temporary sort: %s", name, joinedPlan(details))
		}
	}
}

func TestPerformanceQueryPlans(test *testing.T) {
	test.Parallel()
	root := test.TempDir()
	location, err := ResolveLocation(filepath.Join(root, "data"), filepath.Join(root, "key"), "", false)
	if err != nil {
		test.Fatal("plans location", err)
	}
	if _, err := initSchemaAt(location, currentSchema); err != nil {
		test.Fatal("plans init", err)
	}
	store, err := OpenAt(location)
	if err != nil {
		test.Fatal("plans open", err)
	}
	defer store.Close()
	seedPerformanceHistory(test, store, 12000)
	if _, err := store.DB.Exec("ANALYZE"); err != nil {
		test.Fatal("plans analyze", err)
	}
	transaction, err := store.DB.Begin()
	if err != nil {
		test.Fatal("plans transaction", err)
	}
	defer transaction.Rollback()
	period, minute := "2026-12", "2026-12-01T00:00"
	for _, owner := range []struct{ kind, id string }{{"tenant", "performance-tenant"}, {"key", "performance-key"}} {
		query := usageSQL(owner.kind)
		cases := []struct {
			name, table, sql string
			args             []any
		}{
			{"calls", "admissions", query.calls, []any{owner.id, period}},
			{"rpm", "admissions", query.rpm, []any{owner.id, minute}},
			{"held", "admissions", query.held, []any{owner.id}},
			{"known tokens", "admissions", query.tokens, []any{owner.id, minute}},
			{"period fee", "admissions", query.fee, []any{owner.id, period}},
		}
		for _, current := range cases {
			assertIndexedGrowthRead(test, owner.kind+" "+current.name, explainPlan(test, transaction, current.sql, current.args...), current.table)
		}
		assertIndexedGrowthRead(test, owner.kind+" legacy usage", explainPlan(test, transaction, query.legacy, period, minute, owner.id), "legacy_pending")
	}
	assertIndexedGrowthRead(test, "tenant corrections", explainPlan(test, transaction, usageSQL("tenant").corrections, "performance-tenant", period), "bill_corrections")
	clock := explainPlan(test, transaction, admissionClockSQL)
	assertIndexedGrowthRead(test, "admission clock", clock, "admissions")
	if !strings.Contains(joinedPlan(clock), "admissions_clock") {
		test.Fatalf("admission clock must use the expression index: %s", joinedPlan(clock))
	}
	assertIndexedGrowthRead(test, "tenant pending legacy", explainPlan(test, transaction, pendingLegacyTenantSQL, "performance-tenant"), "legacy_pending")
	assertIndexedGrowthRead(test, "key pending legacy", explainPlan(test, transaction, pendingLegacyKeySQL, "performance-key"), "legacy_pending")
	assertIndexedGrowthRead(test, "tenant pending unbounded", explainPlan(test, transaction, pendingUnboundedTenantSQL, "performance-tenant"), "admissions")
	assertIndexedGrowthRead(test, "key pending unbounded", explainPlan(test, transaction, pendingUnboundedKeySQL, "performance-key"), "admissions")
	list := "SELECT r.id,r.time,c.tenant_id,r.key_id,r.alias,r.state,r.error_code,r.duration_ms,r.prompt_tokens,r.completion_tokens,r.total_tokens,a.period,a.pending,a.fee_reserved,(SELECT coalesce(sum(e.cost),0) FROM charge_entries e WHERE e.request_id=r.id) AS cost_micro_usd,(SELECT coalesce(sum(e.fee),0) FROM charge_entries e WHERE e.request_id=r.id) AS fee_micro_usd,(SELECT count(*) FROM legacy_pending l WHERE l.request_id=r.id AND l.resolved=0) AS legacy_pending FROM requests r LEFT JOIN key_controls c ON c.key_id=r.key_id LEFT JOIN admissions a ON a.request_id=r.id WHERE c.tenant_id=? ORDER BY r.time DESC,r.id DESC LIMIT ? OFFSET ?"
	assertIndexedGrowthRead(test, "request list page", explainPlan(test, transaction, list, "performance-tenant", 25, 0), "requests")
}

// seedPerformanceHistory writes deterministic synthetic history for the
// isolated evaluation database only. It mirrors the product's table shapes so
// plans and differential aggregation read real rows, not a parallel schema.
func seedPerformanceHistory(test *testing.T, store *Store, count int) {
	test.Helper()
	transaction, err := store.DB.Begin()
	if err != nil {
		test.Fatal("seed transaction", err)
	}
	defer transaction.Rollback()
	statements := []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO tenants(id,name,active,created) VALUES(?,?,1,?)", []any{"performance-tenant", "Performance tenant", "2026-11-01T00:00:00Z"}},
		{"INSERT INTO tenants(id,name,active,created) VALUES(?,?,1,?)", []any{"performance-neighbor", "Performance neighbor", "2026-11-01T00:00:00Z"}},
		{"INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES(?,?,?,?,1,?)", []any{"performance-key", "performance", []byte{0x11}, "perf", "2026-11-01T00:00:00Z"}},
		{"INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES(?,?,?,?,1,?)", []any{"performance-neighbor-key", "neighbor", []byte{0x22}, "perf2", "2026-11-01T00:00:00Z"}},
		{"INSERT INTO key_controls(key_id,tenant_id,application,expires,revoked,revision,legacy) VALUES(?,?,'tests',NULL,0,1,0)", []any{"performance-key", "performance-tenant"}},
		{"INSERT INTO key_controls(key_id,tenant_id,application,expires,revoked,revision,legacy) VALUES(?,?,'tests',NULL,0,1,0)", []any{"performance-neighbor-key", "performance-neighbor"}},
		{"INSERT INTO bills(id,tenant_id,period,original_cost,original_fee,closed) VALUES(?,?,?,?,?,?)", []any{"performance-bill", "performance-tenant", "2026-12", 70, 140, "2026-12-02T00:00:00Z"}},
		{"INSERT INTO bill_corrections(id,bill_id,period,amount,reason,actor,created) VALUES(?,?,?,?,?,?,?)", []any{"performance-correction", "performance-bill", "2026-12", 5, "controlled synthetic correction", "controlled", "2026-12-02T00:00:00Z"}},
	}
	for _, statement := range statements {
		if _, err := transaction.Exec(statement.sql, statement.args...); err != nil {
			test.Fatalf("seed %q: %v", statement.sql, err)
		}
	}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	for index := 0; index < count; index++ {
		at := start.Add(time.Duration(index) * time.Second)
		stamp := at.Format(time.RFC3339Nano)
		period, minute := at.Format("2006-01"), at.Format("2006-01-02T15:04")
		requestID := fmt.Sprintf("performance-request-%06d", index)
		status := "success"
		if index%7 == 0 {
			status = "upstream_failed"
		}
		if _, err := transaction.Exec("INSERT INTO requests(id,time,key_id,alias,model,stream,state,error_code,evidence_version,config_revision,model_revision,attempts_complete) VALUES(?,?,?,?,?,0,?,'',0,1,1,1)", requestID, stamp, "performance-key", "performance-alias", "performance-alias", status); err != nil {
			test.Fatalf("seed request: %v", err)
		}
		running, pending := 0, 0
		reservedTokens, reservedFee := int64(0), int64(0)
		if index%97 == 0 {
			running = 1
			reservedTokens, reservedFee = 30, 60
		}
		if index%89 == 0 {
			pending = 1
		}
		if _, err := transaction.Exec("INSERT INTO admissions(request_id,tenant_id,key_id,period,minute,accepted,running,tokens_reserved,fee_reserved,pending,revision) VALUES(?,?,?,?,?,?,?,?,?,?,1)", requestID, "performance-tenant", "performance-key", period, minute, stamp, running, reservedTokens, reservedFee, pending); err != nil {
			test.Fatalf("seed admission: %v", err)
		}
		maxInput, maxOutput := 100, 100
		if index%53 == 0 {
			maxInput, maxOutput = 0, 0
		}
		if _, err := transaction.Exec("INSERT INTO request_prices(request_id,upstream_id,price_id,cost_input,cost_output,tenant_input,tenant_output,max_input,max_output) VALUES(?,1,'performance-price',1000000,1000000,2000000,2000000,?,?)", requestID, maxInput, maxOutput); err != nil {
			test.Fatalf("seed price: %v", err)
		}
		if status == "success" {
			if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters) VALUES(?,?,1,0,?,3,4,7,14,'controlled','controlled synthetic history',0)", fmt.Sprintf("performance-charge-%06d", index), requestID, period); err != nil {
				test.Fatalf("seed charge: %v", err)
			}
		}
		if index%11 == 0 {
			if _, err := transaction.Exec("INSERT INTO legacy_pending(request_id,tenant_id,period,resolved) VALUES(?,?,?,0)", requestID, "performance-tenant", period); err != nil {
				test.Fatalf("seed legacy: %v", err)
			}
		}
	}
	if err := transaction.Commit(); err != nil {
		test.Fatal("seed commit", err)
	}
}
