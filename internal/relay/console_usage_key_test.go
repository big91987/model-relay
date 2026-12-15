package relay

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// addUsageKey inserts one controlled application key with its lifecycle rows.
// The key is created directly for deterministic reports; no product write path
// is bypassed for tests that exercise the HTTP issue route.
func addUsageKey(test *testing.T, fixture *governedFixture, id, name, tenant string, enabled, revoked int, expires any, generations []map[string]any) {
	test.Helper()
	if _, err := fixture.store.DB.Exec("INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES(?,?,?,?,?,?)",
		id, name, []byte("digest-"+id), "usage-hint-"+id, enabled, "2026-09-01T00:00:00Z"); err != nil {
		test.Fatalf("usage key %s: %v", id, err)
	}
	if _, err := fixture.store.DB.Exec("INSERT INTO key_controls(key_id,tenant_id,application,expires,revoked,revision,legacy) VALUES(?,?,'tests',?,?,1,0)",
		id, tenant, expires, revoked); err != nil {
		test.Fatalf("usage key control %s: %v", id, err)
	}
	for index, generation := range generations {
		retired := 0
		if value, ok := generation["retired"].(int); ok {
			retired = value
		}
		if _, err := fixture.store.DB.Exec("INSERT INTO key_generations(id,key_id,digest,hint,created,expires,retired) VALUES(?,?,?,?,?,?,?)",
			fmt.Sprintf("%s-gen-%d", id, index+1), id, []byte(fmt.Sprintf("digest-%s-gen-%d", id, index+1)), "gen-hint", fmt.Sprintf("2026-08-0%dT00:00:00Z", index+1), generation["expires"], retired); err != nil {
			test.Fatalf("usage key generation %s: %v", id, err)
		}
	}
}

// addUsageRequest inserts one ledger request for an explicit tenant and Key ID.
// An empty keyID stores NULL so the explicit unknown attribution group is
// exercised. When the Key ID has no configuration row, the caller passes no
// admission because admissions carry a foreign key to app_keys.
func addUsageRequest(test *testing.T, fixture *governedFixture, tenant, keyID, id, state, at string, admission *exportAdmission, charges []exportCharge) {
	test.Helper()
	var storedKey any = keyID
	if keyID == "" {
		storedKey = nil
	}
	transaction, err := fixture.store.DB.Begin()
	if err != nil {
		test.Fatal("usage key request transaction", err)
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("INSERT INTO requests(id,time,key_id,alias,model,stream,revision,state,error_code,upstream_status,duration_ms,prompt_tokens,completion_tokens,total_tokens) VALUES(?,?,?,'governed','controlled',0,1,?,'',200,10,1,1,2)", id, at, storedKey, state); err != nil {
		test.Fatal("usage key request", id, err)
	}
	period := "2026-09"
	if admission != nil {
		period = admission.period
		if _, err := transaction.Exec("INSERT INTO admissions(request_id,tenant_id,key_id,period,minute,accepted,running,tokens_reserved,fee_reserved,pending) VALUES(?,?,?,?,?,?,?,0,?,?)",
			id, tenant, keyID, admission.period, "2026-0901T0000", at, admission.running, admission.feeReserved, admission.pending); err != nil {
			test.Fatal("usage key admission", id, err)
		}
	}
	for position, charge := range charges {
		if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence) VALUES(?,?,?,?,?,?,?,?,?,?,?)",
			fmt.Sprintf("%s-charge-%d", id, position), id, charge.ordinal, charge.revision, period, charge.input, charge.output, charge.cost, charge.fee, "controlled", "controlled"); err != nil {
			test.Fatal("usage key charge", id, err)
		}
	}
	if err := transaction.Commit(); err != nil {
		test.Fatal("usage key commit", err)
	}
}

func usageKeyItem(items []any, keyID string) map[string]any {
	for _, item := range items {
		row := item.(map[string]any)
		if row["key_id"] == keyID {
			return row
		}
	}
	return nil
}

func usageKeyItemByStatus(items []any, status string) map[string]any {
	for _, item := range items {
		row := item.(map[string]any)
		if row["key_status"] == status {
			return row
		}
	}
	return nil
}

// keyUsageFixture writes a two-tenant, multi-Key ledger covering same-name
// distinct keys, rotation history under one stable Key ID, disabled/revoked/
// expired history, a non-empty Key ID with missing configuration, unknown
// attribution, pending/not-charged/real-zero/confirmed states and an amount
// above 2^53.
func keyUsageFixture(test *testing.T) (*governedFixture, string) {
	test.Helper()
	fixture := governedInstallation(test, false)
	tenant := fixture.tenant
	addUsageKey(test, fixture, "key-shared-a", "Shared Name", tenant, 1, 0, nil, []map[string]any{{"retired": 0}})
	addUsageKey(test, fixture, "key-shared-b", "Shared Name", tenant, 1, 0, nil, []map[string]any{{"retired": 0}})
	addUsageKey(test, fixture, "key-rotated", "Rotating", tenant, 1, 0, nil, []map[string]any{
		{"retired": 1},
		{"retired": 0, "expires": "2026-12-31T00:00:00Z"},
	})
	addUsageKey(test, fixture, "key-disabled", "Stopped Key", tenant, 0, 0, nil, []map[string]any{{"retired": 0}})
	addUsageKey(test, fixture, "key-revoked", "Revoked Key", tenant, 1, 1, nil, []map[string]any{{"retired": 0}})
	addUsageKey(test, fixture, "key-expired", "Expired Key", tenant, 1, 0, "2026-01-01T00:00:00Z", []map[string]any{{"retired": 0}})
	at := "2026-09-01T00:00:00Z"
	// Same-name distinct keys stay separate; shared-a carries pending and an
	// amount above 2^53, shared-b carries confirmed zero and not-charged rows.
	addUsageRequest(test, fixture, tenant, "key-shared-a", "key-a1", "success", at,
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 4, fee: 12}})
	addUsageRequest(test, fixture, tenant, "key-shared-a", "key-a2", "success", at,
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 9007199254740993}})
	addUsageRequest(test, fixture, tenant, "key-shared-a", "key-a3", "success", at,
		&exportAdmission{period: "2026-09", pending: 1, feeReserved: 777}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 2, fee: 13}})
	addUsageRequest(test, fixture, tenant, "key-shared-b", "key-b1", "success", at, &exportAdmission{period: "2026-09"}, nil)
	addUsageRequest(test, fixture, tenant, "key-shared-b", "key-b2", "rejected", at, nil, nil)
	// Rotation: both requests carry the same stable Key ID; old and new
	// generations differ, so they fold into one row with rotation_grace.
	addUsageRequest(test, fixture, tenant, "key-rotated", "key-rot-before", "success", "2026-09-01T01:00:00Z",
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 5}})
	addUsageRequest(test, fixture, tenant, "key-rotated", "key-rot-after", "success", "2026-09-01T02:00:00Z",
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 6}})
	addUsageRequest(test, fixture, tenant, "key-disabled", "key-dis", "success", at,
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 3}})
	addUsageRequest(test, fixture, tenant, "key-revoked", "key-rev", "success", at,
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 2}})
	addUsageRequest(test, fixture, tenant, "key-expired", "key-exp", "success", at,
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 4}})
	// Non-empty Key ID whose current configuration rows are gone: visible only
	// to the platform all-tenant view through the existing visibility join.
	addUsageRequest(test, fixture, tenant, "key-missing", "key-miss", "success", at, nil, nil)
	// Unknown attribution: NULL Key ID, never guessed; pending and rejected
	// rows are distinguishable.
	addUsageRequest(test, fixture, tenant, "", "key-unk1", "success", at, nil, nil)
	addUsageRequest(test, fixture, tenant, "", "key-unk2", "rejected", at, nil, nil)
	// Second isolated tenant for platform all/selected and cross-tenant scope.
	status, other := fixture.admin.call("POST", "tenants", map[string]any{"name": "Other key team"}, "")
	if status != 201 {
		test.Fatal("other key tenant", status)
	}
	otherTenant := other["id"].(string)
	addUsageKey(test, fixture, "key-other", "Other Key", otherTenant, 1, 0, nil, []map[string]any{{"retired": 0}})
	addUsageRequest(test, fixture, otherTenant, "key-other", "key-other-req", "success", at,
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 10, fee: 100}})
	return fixture, otherTenant
}

// TestConsoleSummariesUsageKeyGroups pins AC-1/AC-2: stable Key ID grouping,
// current safe labels and lifecycle statuses, rotation/disabled/revoked/expired
// history, missing configuration, explicit unknown attribution, exact micro-USD
// reconciliation, pagination independence and no credential-derived fields.
func TestConsoleSummariesUsageKeyGroups(test *testing.T) {
	test.Parallel()
	fixture, otherTenant := keyUsageFixture(test)

	status, response := fixture.admin.call("GET", "usage?group_by=key", nil, "")
	if status != 200 {
		test.Fatalf("key usage: status=%d body=%v", status, response)
	}
	if response["group_by"] != "key" || response["currency"] != "USD" || response["unknown_is_not_zero"] != true {
		test.Fatalf("key usage envelope: %v", response)
	}
	if _, present := response["unknown_key"]; !present {
		test.Fatal("key usage must report unknown_key")
	}
	if _, present := response["unknown_identity"]; present {
		test.Fatal("key usage must not report the model unknown summary")
	}
	items := response["items"].([]any)
	// 9 key rows (including missing and unknown) in the platform all-tenant view.
	if len(items) != 9 {
		test.Fatalf("expected 9 key rows, got %d: %v", len(items), items)
	}
	a := usageKeyItem(items, "key-shared-a")
	b := usageKeyItem(items, "key-shared-b")
	if a == nil || b == nil || a["name"] != "Shared Name" || b["name"] != "Shared Name" || a["key_status"] != "active" || b["key_status"] != "active" {
		test.Fatalf("same-name distinct keys must stay distinct: a=%v b=%v", a, b)
	}
	if totalsNumber(a["requests"]) != 3 || a["fee_micro_usd"] != "9007199254741018" || totalsNumber(a["cost_micro_usd"]) != 7 || totalsNumber(a["reserved_micro_usd"]) != 777 || totalsNumber(a["pending"]) != 1 || totalsNumber(a["confirmed_requests"]) != 2 || totalsNumber(a["pending_requests"]) != 1 || totalsNumber(a["not_charged_requests"]) != 0 || totalsNumber(a["zero_fee_requests"]) != 0 {
		test.Fatalf("shared-a totals: %v", a)
	}
	if totalsNumber(b["requests"]) != 2 || b["fee_micro_usd"] != "0" || totalsNumber(b["confirmed_requests"]) != 1 || totalsNumber(b["not_charged_requests"]) != 1 || totalsNumber(b["zero_fee_requests"]) != 2 || totalsNumber(b["pending_requests"]) != 0 {
		test.Fatalf("shared-b true-zero/not-charged distinction: %v", b)
	}
	rotated := usageKeyItem(items, "key-rotated")
	if rotated == nil || rotated["name"] != "Rotating" || rotated["key_status"] != "rotation_grace" || totalsNumber(rotated["requests"]) != 2 || rotated["fee_micro_usd"] != "11" {
		test.Fatalf("rotation history must fold into one Key ID row: %v", rotated)
	}
	for _, expectation := range []struct {
		id     string
		name   string
		status string
		fee    string
	}{{"key-disabled", "Stopped Key", "disabled", "3"}, {"key-revoked", "Revoked Key", "revoked", "2"}, {"key-expired", "Expired Key", "expired", "4"}} {
		row := usageKeyItem(items, expectation.id)
		if row == nil || row["name"] != expectation.name || row["key_status"] != expectation.status || row["fee_micro_usd"] != expectation.fee || totalsNumber(row["requests"]) != 1 {
			test.Fatalf("inactive key history %s: %v", expectation.id, row)
		}
	}
	missing := usageKeyItem(items, "key-missing")
	if missing == nil || missing["name"] != "" || missing["key_status"] != "missing" || totalsNumber(missing["requests"]) != 1 || missing["fee_micro_usd"] != "0" || totalsNumber(missing["pending_requests"]) != 1 {
		test.Fatalf("missing configuration key row: %v", missing)
	}
	unknown := usageKeyItem(items, "")
	if unknown == nil || unknown["name"] != "" || unknown["key_status"] != "unknown" || totalsNumber(unknown["requests"]) != 2 || unknown["fee_micro_usd"] != "0" || totalsNumber(unknown["pending_requests"]) != 1 || totalsNumber(unknown["not_charged_requests"]) != 1 || totalsNumber(unknown["zero_fee_requests"]) != 1 {
		test.Fatalf("unknown attribution row: %v", unknown)
	}
	if items[len(items)-1].(map[string]any)["key_status"] != "unknown" || items[len(items)-1].(map[string]any)["key_id"] != "" {
		test.Fatal("unknown key row must sort last")
	}
	// Known rows sort by lower-cased name, then stable Key ID; same-name rows
	// therefore appear adjacent in stable order.
	expectedOrder := []string{"key-missing", "key-expired", "key-other", "key-revoked", "key-rotated", "key-shared-a", "key-shared-b", "key-disabled", ""}
	for index, id := range expectedOrder {
		if items[index].(map[string]any)["key_id"] != id {
			test.Fatalf("row order at %d: got %v want %q (%v)", index, items[index].(map[string]any)["key_id"], id, items)
		}
	}
	// Every published row has only the safe identity fields plus the totals
	// contract; credential material is never present in the serialized body.
	allowed := map[string]bool{"key_id": true, "name": true, "key_status": true}
	for _, field := range []string{"requests", "fee_micro_usd", "cost_micro_usd", "reserved_micro_usd", "pending", "confirmed_requests", "pending_requests", "not_charged_requests", "zero_fee_requests"} {
		allowed[field] = true
	}
	for _, item := range items {
		row := item.(map[string]any)
		if len(row) != len(allowed) {
			test.Fatalf("key row field count: %v", row)
		}
		for field := range row {
			if !allowed[field] {
				test.Fatalf("unexpected key row field %q: %v", field, row)
			}
		}
	}
	// Totals equal the field-by-field sum of all rows (including unknown).
	totals := response["totals"].(map[string]any)
	wantTotals := map[string]int64{
		"requests":             14,
		"fee_micro_usd":        9007199254741138,
		"cost_micro_usd":       22,
		"reserved_micro_usd":   777,
		"pending":              1,
		"confirmed_requests":   9,
		"pending_requests":     3,
		"not_charged_requests": 2,
		"zero_fee_requests":    3,
	}
	sum := map[string]int64{}
	for _, item := range items {
		row := item.(map[string]any)
		for name := range wantTotals {
			sum[name] += totalsNumber(row[name])
		}
	}
	for name, want := range wantTotals {
		if got := totalsNumber(totals[name]); got != want {
			test.Fatalf("scope total %s: got %d want %d (%v)", name, got, want, totals)
		}
		if sum[name] != want {
			test.Fatalf("rows must sum to total %s: rows=%d total=%d", name, sum[name], want)
		}
	}
	if totals["fee_micro_usd"] != "9007199254741138" {
		test.Fatalf("micro-USD must stay an exact decimal string: %#v", totals["fee_micro_usd"])
	}
	unknownTotals := response["unknown_key"].(map[string]any)
	if totalsNumber(unknownTotals["requests"]) != 2 || unknownTotals["fee_micro_usd"] != "0" || totalsNumber(unknownTotals["pending_requests"]) != 1 || totalsNumber(unknownTotals["zero_fee_requests"]) != 1 {
		test.Fatalf("unknown_key summary: %v", unknownTotals)
	}
	// Pagination parameters never narrow the key report or its totals.
	status, paged := fixture.admin.call("GET", "usage?group_by=key&page=2&page_size=1", nil, "")
	if status != 200 || !jsonEqual(test, response, paged) {
		test.Fatal("pagination must not change key usage items or totals")
	}
	// Raw body never contains credentials, digests or hints.
	status, raw := fixture.admin.raw("GET", "usage?group_by=key")
	if status != 200 {
		test.Fatal("raw key usage", status)
	}
	for _, secret := range []string{fixture.key, "digest-key-", "usage-hint-", "gen-hint"} {
		if strings.Contains(raw, secret) {
			test.Fatalf("key usage response leaked %q", secret)
		}
	}
	// The default dimension keeps the model response contract.
	status, model := fixture.admin.call("GET", "usage", nil, "")
	if status != 200 || model["group_by"] != "model" {
		test.Fatalf("default model grouping: status=%d body=%v", status, model)
	}
	if _, present := model["unknown_identity"]; !present {
		test.Fatal("default model response must keep unknown_identity")
	}
	if _, present := model["unknown_key"]; present {
		test.Fatal("default model response must not add unknown_key")
	}
	// An unknown grouping value is an explicit 400, not a silent fallback.
	status, invalid := fixture.admin.call("GET", "usage?group_by=tenant", nil, "")
	if status != 400 || invalid["error"].(map[string]any)["code"] != "invalid_group_by" {
		test.Fatalf("invalid group_by: status=%d body=%v", status, invalid)
	}

	// AC-3: export ignores group_by; filtering by a key narrows both the key
	// report and the request-level export with the same applied conditions.
	status, plain := fixture.admin.raw("GET", "usage/export?tenant="+fixture.tenant)
	if status != 200 {
		test.Fatal("plain export", status)
	}
	status, withKey := fixture.admin.raw("GET", "usage/export?tenant="+fixture.tenant+"&group_by=key")
	if status != 200 || withKey != plain {
		test.Fatal("group_by=key must not change the export row set")
	}
	status, withBogus := fixture.admin.raw("GET", "usage/export?tenant="+fixture.tenant+"&group_by=bogus")
	if status != 200 || withBogus != plain {
		test.Fatal("export must not read group_by")
	}
	rows, order := parseExport(test, plain)
	if len(order) != 10 {
		test.Fatalf("tenant export row count: %d", len(order))
	}
	var exportedFee int64
	for _, row := range rows {
		exportedFee += totalsNumber(row["fee_micro_usd"])
	}
	_, tenantReport := fixture.admin.call("GET", "usage?group_by=key&tenant="+fixture.tenant, nil, "")
	if tenantTotals := tenantReport["totals"].(map[string]any); totalsNumber(tenantTotals["fee_micro_usd"]) != exportedFee {
		test.Fatalf("tenant key totals must reconcile with the request export: totals=%v exported=%d", tenantTotals, exportedFee)
	}
	_, filtered := fixture.admin.call("GET", "usage?group_by=key&tenant="+fixture.tenant+"&key=key-shared-a", nil, "")
	filteredItems := filtered["items"].([]any)
	if len(filteredItems) != 1 || filteredItems[0].(map[string]any)["key_id"] != "key-shared-a" || totalsNumber(filtered["totals"].(map[string]any)["requests"]) != 3 {
		test.Fatalf("key filter must narrow groups and totals: %v", filtered)
	}
	status, filteredExport := fixture.admin.raw("GET", "usage/export?tenant="+fixture.tenant+"&key=key-shared-a&group_by=key")
	if status != 200 {
		test.Fatal("filtered export", status)
	}
	_, filteredOrder := parseExport(test, filteredExport)
	if len(filteredOrder) != 3 {
		test.Fatalf("filtered export row count: %d", len(filteredOrder))
	}
	// Other tenant is invisible in the selected-tenant export.
	if strings.Contains(plain, otherTenant) {
		test.Fatal("selected-tenant export leaked another tenant")
	}
	// Selected tenant key report excludes missing-config and unknown rows,
	// which are outside the tenant visibility scope by the existing join rule.
	if len(tenantReport["items"].([]any)) != 6 {
		test.Fatalf("selected tenant should report 6 configured key rows: %v", tenantReport["items"])
	}
}

func jsonEqual(t *testing.T, left, right map[string]any) bool {
	t.Helper()
	leftBytes, leftErr := json.Marshal(left)
	rightBytes, rightErr := json.Marshal(right)
	if leftErr != nil || rightErr != nil {
		t.Fatalf("json compare: %v %v", leftErr, rightErr)
	}
	return string(leftBytes) == string(rightBytes)
}

// TestConsoleSummariesUsageKeyScopeAndRoles pins AC-4: the same role and
// tenant visibility rules apply to key-grouped usage, and invalid/cross-tenant
// requests keep their existing status codes.
func TestConsoleSummariesUsageKeyScopeAndRoles(test *testing.T) {
	test.Parallel()
	fixture, otherTenant := keyUsageFixture(test)
	people := map[string]*consoleClient{}
	for _, role := range []string{"administrator", "finance", "developer"} {
		account := role + "@usagekey.example.test"
		status, invitation := fixture.admin.call("POST", "tenants/"+fixture.tenant+"/invitations", map[string]any{"account": account, "role": role}, "")
		if status != 201 {
			test.Fatal("usage key invitation", role, status)
		}
		person := &consoleClient{test: test, server: fixture.server}
		if status, _ := person.call("POST", "invitations/accept", map[string]any{"token": invitation["acceptance_token"], "password": "controlled-usagekey-password"}, ""); status != 200 {
			test.Fatal("usage key acceptance", role, status)
		}
		if status, _ := person.call("POST", "login", map[string]any{"account": account, "password": "controlled-usagekey-password"}, ""); status != 200 {
			test.Fatal("usage key login", role, status)
		}
		people[role] = person
	}
	var developerID string
	if err := fixture.store.DB.QueryRow("SELECT id FROM users WHERE account=?", "developer@usagekey.example.test").Scan(&developerID); err != nil {
		test.Fatal("developer user id", err)
	}
	if _, err := fixture.store.DB.Exec("INSERT INTO key_diagnostic_members(key_id,tenant_id,user_id) VALUES(?,?,?)", "key-shared-a", fixture.tenant, developerID); err != nil {
		test.Fatal("developer assignment", err)
	}
	for _, role := range []string{"administrator", "finance"} {
		status, response := people[role].call("GET", "usage?group_by=key&tenant="+fixture.tenant, nil, "")
		if status != 200 {
			test.Fatalf("tenant %s key usage: status=%d body=%v", role, status, response)
		}
		totals := response["totals"].(map[string]any)
		if totalsNumber(totals["requests"]) != 10 || totals["fee_micro_usd"] != "9007199254741038" {
			test.Fatalf("tenant %s totals: %v", role, totals)
		}
		for _, item := range response["items"].([]any) {
			row := item.(map[string]any)
			if row["key_id"] == "key-missing" || row["key_id"] == "" || row["key_id"] == "key-other" {
				test.Fatalf("tenant %s saw out-of-scope row %v", role, row)
			}
		}
		if status, _ := people[role].call("GET", "usage?group_by=key&tenant="+otherTenant, nil, ""); status != 404 {
			test.Fatalf("tenant %s cross-tenant key usage: %d", role, status)
		}
		if status, _ := people[role].call("GET", "usage?group_by=key", nil, ""); status != 400 {
			test.Fatalf("tenant %s missing tenant: %d", role, status)
		}
	}
	status, developer := people["developer"].call("GET", "usage?group_by=key&tenant="+fixture.tenant, nil, "")
	if status != 200 {
		test.Fatalf("developer key usage: status=%d body=%v", status, developer)
	}
	devItems := developer["items"].([]any)
	if len(devItems) != 1 || devItems[0].(map[string]any)["key_id"] != "key-shared-a" || totalsNumber(developer["totals"].(map[string]any)["requests"]) != 3 {
		test.Fatalf("developer must only see assigned keys: %v", developer)
	}
	if status, _ := people["developer"].call("GET", "usage?group_by=key&tenant="+otherTenant, nil, ""); status != 404 {
		test.Fatal("developer cross-tenant key usage")
	}
	// Platform administrator: all tenants versus one selected tenant.
	status, all := fixture.admin.call("GET", "usage?group_by=key", nil, "")
	if status != 200 || totalsNumber(all["totals"].(map[string]any)["requests"]) != 14 {
		test.Fatalf("platform all-tenant key usage: status=%d body=%v", status, all)
	}
	status, selected := fixture.admin.call("GET", "usage?group_by=key&tenant="+otherTenant, nil, "")
	if status != 200 || len(selected["items"].([]any)) != 1 || selected["items"].([]any)[0].(map[string]any)["key_id"] != "key-other" || totalsNumber(selected["totals"].(map[string]any)["requests"]) != 1 {
		test.Fatalf("platform selected-tenant key usage: status=%d body=%v", status, selected)
	}
	anonymous := &consoleClient{test: test, server: fixture.server}
	if status, _ := anonymous.call("GET", "usage?group_by=key&tenant="+fixture.tenant, nil, ""); status != 401 {
		test.Fatal("unauthenticated key usage")
	}
	if status, response := fixture.admin.call("GET", "usage?group_by=key&to=2026-13-01T00:00:00Z", nil, ""); status != 400 || response["error"].(map[string]any)["code"] != "invalid_time_filter" {
		test.Fatalf("invalid time key usage: status=%d body=%v", status, response)
	}
}

// TestConsoleSummariesUsageKeyFailures pins the no-partial-result failure
// boundary and recovery: storage and identity resolution failures return 503
// without rows or totals, reconciliation mismatches fail the read, and a
// corrected request succeeds again.
func TestConsoleSummariesUsageKeyFailures(test *testing.T) {
	test.Parallel()
	fixture := governedInstallation(test, false)
	addUsageKey(test, fixture, "key-fail", "Fail Key", fixture.tenant, 1, 0, nil, []map[string]any{{"retired": 0}})
	addUsageRequest(test, fixture, fixture.tenant, "key-fail", "key-fail-req", "success", "2026-09-01T00:00:00Z",
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 3}})
	status, ok := fixture.admin.call("GET", "usage?group_by=key&tenant="+fixture.tenant, nil, "")
	if status != 200 || totalsNumber(ok["totals"].(map[string]any)["requests"]) != 1 {
		test.Fatalf("baseline key usage: status=%d body=%v", status, ok)
	}
	// Invalid time must fail before rows or totals; a corrected request recovers.
	if status, body := fixture.admin.call("GET", "usage?group_by=key&tenant="+fixture.tenant+"&to=bad", nil, ""); status != 400 {
		test.Fatalf("invalid time: status=%d body=%v", status, body)
	}
	if status, recovered := fixture.admin.call("GET", "usage?group_by=key&tenant="+fixture.tenant+"&from=2026-09-01T00:00:00Z", nil, ""); status != 200 || totalsNumber(recovered["totals"].(map[string]any)["requests"]) != 1 {
		test.Fatalf("corrected key usage must recover: status=%d body=%v", status, recovered)
	}
	// Identity resolution failure: the ledger scan succeeds but the tenants
	// read fails inside keyIdentityStates, so no partial rows are published.
	broken := governedInstallation(test, false)
	addUsageKey(test, broken, "key-broken", "Broken Key", broken.tenant, 1, 0, nil, []map[string]any{{"retired": 0}})
	addUsageRequest(test, broken, broken.tenant, "key-broken", "key-broken-req", "success", "2026-09-01T00:00:00Z",
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 3}})
	if _, err := broken.store.DB.Exec("ALTER TABLE key_generations RENAME COLUMN created TO created_at"); err != nil {
		test.Fatal("break key identity fixture", err)
	}
	status, failure := broken.admin.call("GET", "usage?group_by=key", nil, "")
	if status != 503 || failure["error"].(map[string]any)["code"] != "storage_unavailable" {
		test.Fatalf("identity failure must be a JSON 503: status=%d body=%v", status, failure)
	}
	if _, present := failure["items"]; present {
		test.Fatal("failure must not publish partial rows")
	}
	if _, present := failure["totals"]; present {
		test.Fatal("failure must not publish partial totals")
	}
	// Ledger scan storage failure.
	storageBroken := governedInstallation(test, false)
	if _, err := storageBroken.store.DB.Exec("DROP TABLE charge_entries"); err != nil {
		test.Fatal("break charge_entries fixture", err)
	}
	status, storageFailure := storageBroken.admin.call("GET", "usage?group_by=key&tenant="+storageBroken.tenant, nil, "")
	if status != 503 || storageFailure["error"].(map[string]any)["code"] != "storage_unavailable" {
		test.Fatalf("storage failure must be a JSON 503: status=%d body=%v", status, storageFailure)
	}
	// Reconciling groups that do not add up to the scope totals fails the read.
	transaction, err := fixture.store.DB.Begin()
	if err != nil {
		test.Fatal("reconcile transaction", err)
	}
	defer transaction.Rollback()
	groups := map[string]*requestLedgerUsageGroup{
		"key-one": {KeyID: "key-one", Totals: requestLedgerTotalsResult{Requests: 1, FeeMicroUSD: 1, ConfirmedRequests: 1}},
		"":        {KeyID: "", Totals: requestLedgerTotalsResult{Requests: 1, FeeMicroUSD: 1, ConfirmedRequests: 1}},
	}
	order := []string{"key-one", ""}
	if _, err := requestLedgerUsageKeys(transaction, groups, order, requestLedgerTotalsResult{Requests: 1, FeeMicroUSD: 1, ConfirmedRequests: 1}, time.Unix(0, fixture.clock.Load())); err == nil || !strings.Contains(err.Error(), "reconcile") {
		test.Fatalf("mismatched key groups must fail reconciliation: %v", err)
	}
}
