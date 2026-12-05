package relay

import (
	"database/sql"
	"path/filepath"
	"testing"
)

// referenceUsageFor is the exact pre-schema-13 aggregate. The differential
// test pins readUsage to it field by field, so the on-demand reader cannot
// change an admission decision while dropping the scans.
func referenceUsageFor(test *testing.T, transaction *sql.Tx, ownerType, ownerID, period, minute string) ResourceUsage {
	test.Helper()
	column := "tenant_id"
	if ownerType == "key" {
		column = "key_id"
	}
	var value ResourceUsage
	if err := transaction.QueryRow("SELECT coalesce(sum(CASE WHEN period=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN minute=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN running=1 THEN 1 ELSE 0 END),0),coalesce(sum(tokens_reserved),0),coalesce(sum(fee_reserved),0),coalesce(sum(pending),0) FROM admissions WHERE "+column+"=?", period, minute, ownerID).Scan(&value.Calls, &value.RPM, &value.Concurrency, &value.TPM, &value.Reserved, &value.Pending); err != nil {
		test.Fatal("reference usage aggregate", err)
	}
	var knownTokens int64
	if err := transaction.QueryRow("SELECT coalesce(sum(CASE WHEN a.minute=? THEN c.input_tokens+c.output_tokens ELSE 0 END),0),coalesce(sum(CASE WHEN c.period=? THEN c.fee ELSE 0 END),0) FROM charge_entries c JOIN admissions a ON a.request_id=c.request_id WHERE a."+column+"=?", minute, period, ownerID).Scan(&knownTokens, &value.Fee); err != nil {
		test.Fatal("reference known usage", err)
	}
	value.TPM += knownTokens
	var legacyCalls, legacyRPM int64
	if err := transaction.QueryRow("SELECT coalesce(sum(CASE WHEN l.period=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN substr(r.time,1,16)=? THEN 1 ELSE 0 END),0) FROM legacy_pending l JOIN requests r ON r.id=l.request_id JOIN key_controls c ON c.key_id=r.key_id WHERE l.resolved=0 AND c."+column+"=?", period, minute, ownerID).Scan(&legacyCalls, &legacyRPM); err != nil {
		test.Fatal("reference legacy usage", err)
	}
	value.Calls += legacyCalls
	value.RPM += legacyRPM
	if ownerType == "tenant" {
		var adjustment int64
		if err := transaction.QueryRow("SELECT coalesce(sum(c.amount),0) FROM bill_corrections c JOIN bills b ON b.id=c.bill_id WHERE b.tenant_id=? AND c.period=?", ownerID, period).Scan(&adjustment); err != nil {
			test.Fatal("reference corrections", err)
		}
		value.Fee += adjustment
	}
	return value
}

// assertUsageProjection checks every dimension the needs set asked for against
// the full reference. A dimension not asked for is allowed to be zero; the one
// shared read (legacy calls/RPM) may additionally fill both legacy components
// because it is a single indexed scan, which cannot influence an admission
// decision whose limit is nil.
func assertUsageProjection(test *testing.T, owner string, needs usageNeeds, actual, reference ResourceUsage) {
	test.Helper()
	if needs.calls && actual.Calls != reference.Calls {
		test.Fatalf("%s calls drift: actual=%d reference=%d", owner, actual.Calls, reference.Calls)
	}
	if needs.rpm && actual.RPM != reference.RPM {
		test.Fatalf("%s rpm drift: actual=%d reference=%d", owner, actual.RPM, reference.RPM)
	}
	if needs.tokens && actual.TPM != reference.TPM {
		test.Fatalf("%s tokens drift: actual=%d reference=%d", owner, actual.TPM, reference.TPM)
	}
	if needs.concurrency && actual.Concurrency != reference.Concurrency {
		test.Fatalf("%s concurrency drift: actual=%d reference=%d", owner, actual.Concurrency, reference.Concurrency)
	}
	if needs.fee && (actual.Fee != reference.Fee || actual.Reserved != reference.Reserved) {
		test.Fatalf("%s fee drift: actual=%+v reference=%+v", owner, actual, reference)
	}
	if needs.pending && actual.Pending != reference.Pending {
		test.Fatalf("%s pending drift: actual=%d reference=%d", owner, actual.Pending, reference.Pending)
	}
	if !needs.concurrency && actual.Concurrency != 0 {
		test.Fatalf("%s concurrency read without a limit", owner)
	}
	if !needs.pending && actual.Pending != 0 {
		test.Fatalf("%s pending read without a consumer", owner)
	}
}

func TestAdmissionUsageMatchesFullAggregates(test *testing.T) {
	test.Parallel()
	root := test.TempDir()
	location, err := ResolveLocation(filepath.Join(root, "data"), filepath.Join(root, "key"), "", false)
	if err != nil {
		test.Fatal("usage location", err)
	}
	if _, err := initSchemaAt(location, currentSchema); err != nil {
		test.Fatal("usage init", err)
	}
	store, err := OpenAt(location)
	if err != nil {
		test.Fatal("usage open", err)
	}
	defer store.Close()
	seedPerformanceHistory(test, store, 2000)
	transaction, err := store.DB.Begin()
	if err != nil {
		test.Fatal("usage transaction", err)
	}
	defer transaction.Rollback()
	combined := usageNeeds{calls: true, rpm: true, tokens: true, concurrency: true, fee: true, pending: true}
	combinations := []usageNeeds{
		{},
		{calls: true},
		{rpm: true},
		{tokens: true},
		{concurrency: true},
		{fee: true},
		{pending: true},
		{calls: true, rpm: true, concurrency: true},
		{tokens: true, fee: true, pending: true},
		combined,
	}
	for _, owner := range []struct{ kind, id string }{{"tenant", "performance-tenant"}, {"key", "performance-key"}} {
		full := referenceUsageFor(test, transaction, owner.kind, owner.id, "2026-12", "2026-12-01T00:00")
		actual, err := usageFor(transaction, owner.kind, owner.id, "2026-12", "2026-12-01T00:00")
		if err != nil || actual != full {
			test.Fatalf("%s usageFor drift: actual=%+v reference=%+v err=%v", owner.kind, actual, full, err)
		}
		for _, needs := range combinations {
			value, err := readUsage(transaction, owner.kind, owner.id, "2026-12", "2026-12-01T00:00", needs)
			if err != nil {
				test.Fatalf("%s readUsage %+v: %v", owner.kind, needs, err)
			}
			assertUsageProjection(test, owner.kind, needs, value, full)
		}
	}
	// The synthetic history must exercise every dimension the differential
	// compares; an accidental empty fixture would make the equality trivial.
	full := referenceUsageFor(test, transaction, "tenant", "performance-tenant", "2026-12", "2026-12-01T00:00")
	if full.Calls == 0 || full.RPM == 0 || full.TPM == 0 || full.Concurrency == 0 || full.Fee == 0 || full.Reserved == 0 || full.Pending == 0 {
		test.Fatalf("fixture does not exercise every usage dimension: %+v", full)
	}
}

// TestUsageMinuteWindowBoundary is the controlled reproduction of the browser
// gate's window rollover. usage.rpm/usage.tpm count only the requested minute,
// while calls and fee stay period-scoped; a minute with no admission reads zero
// instead of inheriting the previous window. This distinguishes a legitimate
// rollover from mis-accounting that adds metering to the new window.
func TestUsageMinuteWindowBoundary(test *testing.T) {
	test.Parallel()
	root := test.TempDir()
	location, err := ResolveLocation(filepath.Join(root, "data"), filepath.Join(root, "key"), "", false)
	if err != nil {
		test.Fatal("boundary location", err)
	}
	if _, err := initSchemaAt(location, currentSchema); err != nil {
		test.Fatal("boundary init", err)
	}
	store, err := OpenAt(location)
	if err != nil {
		test.Fatal("boundary open", err)
	}
	defer store.Close()
	transaction, err := store.DB.Begin()
	if err != nil {
		test.Fatal("boundary transaction", err)
	}
	defer transaction.Rollback()
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO tenants(id,name,active,created) VALUES(?,?,1,?)", []any{"boundary-tenant", "Boundary tenant", "2026-11-01T00:00:00Z"}},
		{"INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES(?,?,?,?,1,?)", []any{"boundary-key", "boundary", []byte{0x33}, "bnd", "2026-11-01T00:00:00Z"}},
		{"INSERT INTO key_controls(key_id,tenant_id,application,expires,revoked,revision,legacy) VALUES(?,?,'tests',NULL,0,1,0)", []any{"boundary-key", "boundary-tenant"}},
	} {
		if _, err := transaction.Exec(statement.sql, statement.args...); err != nil {
			test.Fatalf("boundary seed: %v", err)
		}
	}
	// Two admissions in the first minute and one in the next, each metered at
	// 3 input + 4 output tokens and 10 micro-USD.
	for index, minute := range []string{"2026-12-01T00:00", "2026-12-01T00:00", "2026-12-01T00:01"} {
		requestID := "boundary-request-" + []string{"a", "b", "c"}[index]
		stamp := minute + ":10Z"
		if _, err := transaction.Exec("INSERT INTO requests(id,time,key_id,alias,model,stream,state,error_code,evidence_version,config_revision,model_revision,attempts_complete) VALUES(?,?,?,?,?,0,'success','',0,1,1,1)", requestID, stamp, "boundary-key", "boundary-alias", "boundary-alias"); err != nil {
			test.Fatalf("boundary request: %v", err)
		}
		if _, err := transaction.Exec("INSERT INTO admissions(request_id,tenant_id,key_id,period,minute,accepted,running,tokens_reserved,fee_reserved,pending,revision) VALUES(?,?,?,?,?,?,0,0,0,0,1)", requestID, "boundary-tenant", "boundary-key", "2026-12", minute, stamp); err != nil {
			test.Fatalf("boundary admission: %v", err)
		}
		if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters) VALUES(?,?,1,0,'2026-12',3,4,7,10,'controlled','controlled boundary history',0)", requestID+"-charge", requestID); err != nil {
			test.Fatalf("boundary charge: %v", err)
		}
	}
	for _, check := range []struct {
		minute               string
		calls, rpm, tpm, fee int64
	}{
		{"2026-12-01T00:00", 3, 2, 14, 30},
		{"2026-12-01T00:01", 3, 1, 7, 30},
		{"2026-12-01T00:02", 3, 0, 0, 30},
	} {
		value, err := usageFor(transaction, "key", "boundary-key", "2026-12", check.minute)
		if err != nil {
			test.Fatalf("boundary usage %s: %v", check.minute, err)
		}
		if value.Calls != check.calls || value.RPM != check.rpm || value.TPM != check.tpm || value.Fee != check.fee {
			test.Fatalf("window %s: %+v, want calls=%d rpm=%d tpm=%d fee=%d", check.minute, value, check.calls, check.rpm, check.tpm, check.fee)
		}
	}
}

func TestAdmissionUsageNeeds(test *testing.T) {
	full := ResourceLimits{Calls: ptrInt64(1), RPM: ptrInt64(1), TPM: ptrInt64(1), Concurrency: ptrInt64(1), Budget: ptrInt64(1), Hard: true}
	tokens := int64(10)
	if got := admissionUsageNeeds(full, &tokens); got != (usageNeeds{calls: true, rpm: true, tokens: true, concurrency: true, fee: true}) {
		test.Fatalf("all limits: %+v", got)
	}
	if got := admissionUsageNeeds(ResourceLimits{}, &tokens); got != (usageNeeds{}) {
		test.Fatalf("unlimited owner must read nothing: %+v", got)
	}
	zeroBudget := ResourceLimits{Budget: ptrInt64(0)}
	if got := admissionUsageNeeds(zeroBudget, &tokens); got != (usageNeeds{}) {
		test.Fatalf("zero budget rejects before usage: %+v", got)
	}
	softBudget := ResourceLimits{Budget: ptrInt64(100)}
	if got := admissionUsageNeeds(softBudget, &tokens); got != (usageNeeds{fee: true}) {
		test.Fatalf("soft budget still reads fee usage: %+v", got)
	}
	tpmWithoutTokens := ResourceLimits{TPM: ptrInt64(100)}
	if got := admissionUsageNeeds(tpmWithoutTokens, nil); got != (usageNeeds{}) {
		test.Fatalf("character metering must not read TPM: %+v", got)
	}
	if got := admissionUsageNeeds(tpmWithoutTokens, &tokens); got != (usageNeeds{tokens: true}) {
		test.Fatalf("token metering reads TPM: %+v", got)
	}
}
