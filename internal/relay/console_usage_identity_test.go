package relay

import (
	"testing"
)

// addIdentityRequest writes one controlled request with the schema 7 model
// identity snapshot. Empty values are stored as NULL, which is exactly the
// "identity could not be determined" history the explicit unknown group must
// explain.
func addIdentityRequest(test *testing.T, fixture *governedFixture, id, alias, modelID, displayName, state, at string, admission *exportAdmission, charges []exportCharge) {
	test.Helper()
	nullable := func(value string) any {
		if value == "" {
			return nil
		}
		return value
	}
	transaction, err := fixture.store.DB.Begin()
	if err != nil {
		test.Fatal("identity fixture transaction", err)
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("INSERT INTO requests(id,time,key_id,alias,model,stream,revision,state,error_code,upstream_status,duration_ms,prompt_tokens,completion_tokens,total_tokens,model_id,model_display_name) VALUES(?,?,?,?,'controlled',0,1,?,'',200,10,1,1,2,?,?)", id, at, fixture.keyID, alias, state, nullable(modelID), nullable(displayName)); err != nil {
		test.Fatal("identity fixture request", err)
	}
	if admission != nil {
		if _, err := transaction.Exec("INSERT INTO admissions(request_id,tenant_id,key_id,period,minute,accepted,running,tokens_reserved,fee_reserved,pending) VALUES(?,?,?,?,?,?,?,0,?,?)", id, fixture.tenant, fixture.keyID, admission.period, "2026-09-30T2359", at, admission.running, admission.feeReserved, admission.pending); err != nil {
			test.Fatal("identity fixture admission", err)
		}
		for position, charge := range charges {
			if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence) VALUES(?,?,?,?,?,?,?,?,?,?,?)", id+"-charge-"+string(rune('a'+position)), id, charge.ordinal, charge.revision, admission.period, charge.input, charge.output, charge.cost, charge.fee, "controlled", "controlled"); err != nil {
				test.Fatal("identity fixture charge", err)
			}
		}
	}
	if err := transaction.Commit(); err != nil {
		test.Fatal("identity fixture commit", err)
	}
}

func addIdentityModel(test *testing.T, fixture *governedFixture, alias, modelID, displayName string, enabled bool) {
	test.Helper()
	if _, err := fixture.store.DB.Exec("INSERT INTO models(alias,enabled,revision,model_id,display_name) VALUES(?,?,1,?,?)", alias, enabled, modelID, displayName); err != nil {
		test.Fatal("identity fixture model", err)
	}
}

func usageItemByIdentity(items []any, modelID string) map[string]any {
	for _, item := range items {
		row := item.(map[string]any)
		if row["model_id"] == modelID {
			return row
		}
	}
	return nil
}

// TestConsoleSummariesUsageModelIdentityReconciliation pins AC-1/AC-2/AC-3:
// one group per stable model identity regardless of renamed display names or
// changed aliases, distinguishable same-name models, the four identity
// states, and group fields that reconcile exactly with the scope totals.
func TestConsoleSummariesUsageModelIdentityReconciliation(test *testing.T) {
	test.Parallel()
	fixture := governedInstallation(test, false)
	const (
		alphaID   = "mdl_00000000000000000000000a"
		betaID    = "mdl_00000000000000000000000b"
		gammaID   = "mdl_00000000000000000000000c"
		stoppedID = "mdl_00000000000000000000000d"
		missingID = "mdl_00000000000000000000000e"
	)
	addIdentityModel(test, fixture, "id-alpha", alphaID, "Alpha", true)
	addIdentityModel(test, fixture, "id-beta", betaID, "Alpha", true)
	addIdentityModel(test, fixture, "id-gamma", gammaID, "Gamma", true)
	addIdentityModel(test, fixture, "id-stopped", stoppedID, "Stopped", false)
	at := "2026-09-01T00:00:00Z"
	// Model alpha keeps one identity across two request-time names and
	// aliases, including an amount above 2^53.
	addIdentityRequest(test, fixture, "id-a1", "id-alpha", alphaID, "Alpha Legacy", "success", at,
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 2, output: 3, cost: 4, fee: 12}})
	addIdentityRequest(test, fixture, "id-a2", "id-alias-2", alphaID, "Alpha", "success", at,
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 5, output: 7, cost: 4, fee: 12}})
	addIdentityRequest(test, fixture, "id-a3", "id-alpha", alphaID, "Alpha", "success", at,
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 9007199254740993}})
	// Beta shares alpha's current display name but is a different identity and
	// is a confirmed real zero.
	addIdentityRequest(test, fixture, "id-b1", "id-beta", betaID, "Alpha", "success", at, &exportAdmission{period: "2026-09"}, nil)
	// Gamma is pending with a conservative reservation.
	addIdentityRequest(test, fixture, "id-g1", "id-gamma", gammaID, "Gamma", "success", at,
		&exportAdmission{period: "2026-09", pending: 1, feeReserved: 5}, nil)
	addIdentityRequest(test, fixture, "id-d1", "id-stopped", stoppedID, "Stopped", "success", at,
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 3}})
	// A snapshot whose model row no longer exists stays explainable.
	addIdentityRequest(test, fixture, "id-m1", "id-removed", missingID, "Removed", "success", at,
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 4}})
	// Unknown identity: confirmed, pending and a rejected uncharged request.
	addIdentityRequest(test, fixture, "id-u1", "", "", "", "success", at,
		&exportAdmission{period: "2026-09"}, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 2, fee: 7}})
	addIdentityRequest(test, fixture, "id-u2", "", "", "", "success", at,
		&exportAdmission{period: "2026-09", pending: 1, feeReserved: 0}, nil)
	addIdentityRequest(test, fixture, "id-u3", "", "", "", "rejected", at, nil, nil)

	status, response := fixture.admin.call("GET", "usage?tenant="+fixture.tenant, nil, "")
	if status != 200 {
		test.Fatal("identity usage", status)
	}
	items := response["items"].([]any)
	// One row per identity: alpha + beta + gamma + stopped + missing + unknown.
	if len(items) != 6 {
		test.Fatalf("expected one group per stable identity, got %d: %v", len(items), items)
	}
	alpha := usageItemByIdentity(items, alphaID)
	if alpha == nil || alpha["model_status"] != "active" || alpha["display_name"] != "Alpha" || alpha["alias"] != "id-alpha" {
		test.Fatalf("alpha identity row: %v", alpha)
	}
	names := alpha["names"].([]any)
	if len(names) != 2 || names[0] != "Alpha" || names[1] != "Alpha Legacy" {
		test.Fatalf("alpha request-time name history: %v", names)
	}
	aliases := alpha["aliases"].([]any)
	if len(aliases) != 2 || aliases[0] != "id-alias-2" || aliases[1] != "id-alpha" {
		test.Fatalf("alpha request-time alias history: %v", aliases)
	}
	if totalsNumber(alpha["requests"]) != 3 || totalsNumber(alpha["confirmed_input_tokens"]) != 8 || totalsNumber(alpha["confirmed_output_tokens"]) != 11 || alpha["fee_micro_usd"] != "9007199254741017" {
		test.Fatalf("alpha amounts must stay exact above 2^53: %v", alpha)
	}
	beta := usageItemByIdentity(items, betaID)
	if beta == nil || beta["display_name"] != "Alpha" || beta["model_status"] != "active" || totalsNumber(beta["zero_fee_requests"]) != 1 {
		test.Fatalf("same display name must remain a distinct identity: %v", beta)
	}
	if stopped := usageItemByIdentity(items, stoppedID); stopped == nil || stopped["model_status"] != "disabled" {
		test.Fatalf("disabled identity row: %v", stopped)
	}
	missing := usageItemByIdentity(items, missingID)
	if missing == nil || missing["model_status"] != "missing" || missing["display_name"] != "Removed" || missing["alias"] != "id-removed" {
		test.Fatalf("missing identity row: %v", missing)
	}
	unknown := usageItemByIdentity(items, "")
	if unknown == nil || unknown["model_status"] != "unknown" || unknown["display_name"] != "模型身份未知" {
		test.Fatalf("explicit unknown group: %v", unknown)
	}
	// The unknown group is always last.
	if items[len(items)-1].(map[string]any)["model_id"] != "" {
		test.Fatal("unknown identity group must sort last")
	}
	totals := response["totals"].(map[string]any)
	want := map[string]int64{
		"requests":             10,
		"fee_micro_usd":        9007199254741031,
		"cost_micro_usd":       13,
		"reserved_micro_usd":   5,
		"pending":              2,
		"confirmed_requests":   7,
		"pending_requests":     2,
		"not_charged_requests": 1,
		"zero_fee_requests":    2,
	}
	for name, value := range want {
		if got := totalsNumber(totals[name]); got != value {
			test.Fatalf("scope totals %s: got %d want %d (%v)", name, got, value, totals)
		}
	}
	if totals["fee_micro_usd"] != "9007199254741031" {
		test.Fatalf("scope fee must stay an exact decimal string: %#v", totals["fee_micro_usd"])
	}
	// Every group field reconciles field by field with the scope totals.
	sum := map[string]int64{}
	for _, item := range items {
		row := item.(map[string]any)
		for name := range want {
			sum[name] += totalsNumber(row[name])
		}
	}
	for name, value := range want {
		if sum[name] != value {
			test.Fatalf("groups do not explain total %s: groups=%d totals=%d", name, sum[name], value)
		}
	}
	unknownTotals := response["unknown_identity"].(map[string]any)
	for name, value := range map[string]int64{"requests": 3, "fee_micro_usd": 7, "cost_micro_usd": 2, "pending": 1, "confirmed_requests": 1, "pending_requests": 1, "not_charged_requests": 1, "zero_fee_requests": 1} {
		if got := totalsNumber(unknownTotals[name]); got != value {
			test.Fatalf("unknown identity %s: got %d want %d (%v)", name, got, value, unknownTotals)
		}
	}
	// The public model filter is still the exact request-time alias, and it
	// narrows both groups and totals to the same subset.
	status, filtered := fixture.admin.call("GET", "usage?tenant="+fixture.tenant+"&model=id-alias-2", nil, "")
	if status != 200 {
		test.Fatal("identity model filter", status)
	}
	filteredItems := filtered["items"].([]any)
	filteredTotals := filtered["totals"].(map[string]any)
	if len(filteredItems) != 1 || filteredItems[0].(map[string]any)["model_id"] != alphaID || totalsNumber(filteredTotals["requests"]) != 1 || filteredTotals["fee_micro_usd"] != "12" {
		test.Fatalf("alias filter must remain an exact subset: items=%v totals=%v", filteredItems, filteredTotals)
	}
}

// TestConsoleSummariesUsageModelIdentitySnapshot pins the write side: Store
// resolves the identity snapshot atomically at request start and a later
// display-name change never rewrites accepted history.
func TestConsoleSummariesUsageModelIdentitySnapshot(test *testing.T) {
	test.Parallel()
	fixture := governedInstallation(test, false)
	const modelID = "mdl_0000000000000000000000aa"
	addIdentityModel(test, fixture, "snapshot-model", modelID, "Original Name", true)
	record := Record{ID: "snapshot-request", Time: "2026-09-01T00:00:00Z", KeyID: fixture.keyID, Alias: "snapshot-model", Model: "controlled", Revision: 1}
	if err := fixture.store.Start(record); err != nil {
		test.Fatal("snapshot start", err)
	}
	var storedModel, storedDisplay string
	if err := fixture.store.DB.QueryRow("SELECT coalesce(model_id,''),coalesce(model_display_name,'') FROM requests WHERE id='snapshot-request'").Scan(&storedModel, &storedDisplay); err != nil {
		test.Fatal("snapshot readback", err)
	}
	if storedModel != modelID || storedDisplay != "Original Name" {
		test.Fatalf("request must snapshot identity and display name: %q %q", storedModel, storedDisplay)
	}
	if _, err := fixture.store.DB.Exec("UPDATE models SET display_name='Renamed' WHERE alias='snapshot-model'"); err != nil {
		test.Fatal("snapshot rename", err)
	}
	if err := fixture.store.DB.QueryRow("SELECT coalesce(model_display_name,'') FROM requests WHERE id='snapshot-request'").Scan(&storedDisplay); err != nil || storedDisplay != "Original Name" {
		test.Fatalf("history snapshot must not follow a live rename: %q %v", storedDisplay, err)
	}
	// An unknown alias writes no fabricated identity.
	unknown := Record{ID: "snapshot-unknown", Time: "2026-09-01T00:00:00Z", KeyID: fixture.keyID, Alias: "missing-model", Model: "controlled", Revision: 1}
	if err := fixture.store.Start(unknown); err != nil {
		test.Fatal("unknown snapshot start", err)
	}
	var count int
	if err := fixture.store.DB.QueryRow("SELECT count(*) FROM requests WHERE id='snapshot-unknown' AND model_id IS NULL AND model_display_name IS NULL").Scan(&count); err != nil || count != 1 {
		test.Fatalf("unknown alias must not invent an identity: %d %v", count, err)
	}
}

// TestModelIdentityMigrationBackfill pins the schema 6→7 migration: aliases
// that still match one model are backfilled exactly once, unprovable history
// stays unknown, rows are conserved and the upgrade is idempotent.
func TestModelIdentityMigrationBackfill(test *testing.T) {
	test.Parallel()
	root := test.TempDir()
	location := Location{Database: root + "/relay.db", KeyFile: root + "/relay.key", Custom: true}
	if _, err := initSchemaAt(location, 6); err != nil {
		test.Fatal("schema 6 fixture", err)
	}
	store, err := OpenAt(location)
	if err != nil {
		test.Fatal("schema 6 open", err)
	}
	if _, err := store.DB.Exec("INSERT INTO models(alias,enabled,revision,kind) VALUES('kept',1,1,'chat'),('deleted',1,1,'chat')"); err != nil {
		test.Fatal("schema 6 models", err)
	}
	if _, err := store.DB.Exec("INSERT INTO requests(id,time,key_id,alias,model,stream,revision,state,error_code) VALUES('hist-kept','2026-09-01T00:00:00Z',NULL,'kept','controlled',0,1,'success',''),('hist-deleted','2026-09-01T00:00:00Z',NULL,'deleted','controlled',0,1,'success',''),('hist-empty','2026-09-01T00:00:00Z',NULL,'','controlled',0,1,'success','')"); err != nil {
		test.Fatal("schema 6 requests", err)
	}
	// The source installation predates stable identity, so a deleted model can
	// no longer be proven from history.
	if _, err := store.DB.Exec("DELETE FROM models WHERE alias='deleted'"); err != nil {
		test.Fatal("schema 6 delete", err)
	}
	store.Close()
	result, err := UpgradeConsoleAt(location, root+"/before.tar")
	if err != nil || result.Result != "migrated" || result.FromSchema != 6 || result.Schema != currentSchema {
		test.Fatalf("identity migration: %+v %v", result, err)
	}
	upgraded, err := OpenAt(location)
	if err != nil {
		test.Fatal("identity migration open", err)
	}
	var requests int
	if err := upgraded.DB.QueryRow("SELECT count(*) FROM requests").Scan(&requests); err != nil || requests != 3 {
		test.Fatalf("migration must conserve requests: %d %v", requests, err)
	}
	var keptID string
	if err := upgraded.DB.QueryRow("SELECT model_id FROM models WHERE alias='kept'").Scan(&keptID); err != nil {
		test.Fatal("migrated model id", err)
	}
	var keptSnapshot, keptSnapshotDisplay string
	if err := upgraded.DB.QueryRow("SELECT coalesce(model_id,''),coalesce(model_display_name,'') FROM requests WHERE id='hist-kept'").Scan(&keptSnapshot, &keptSnapshotDisplay); err != nil {
		test.Fatal("migrated kept snapshot", err)
	}
	if keptSnapshot != keptID || keptSnapshotDisplay != "kept" {
		test.Fatalf("matching alias must be backfilled: %q %q want %q", keptSnapshot, keptSnapshotDisplay, keptID)
	}
	var unproven int
	if err := upgraded.DB.QueryRow("SELECT count(*) FROM requests WHERE id IN('hist-deleted','hist-empty') AND model_id IS NULL").Scan(&unproven); err != nil || unproven != 2 {
		test.Fatalf("unprovable history must stay unknown: %d %v", unproven, err)
	}
	upgraded.Close()
	// A second upgrade is a no-op and never reassigns or duplicates identity.
	repeat, err := UpgradeConsoleAt(location, root+"/repeat.tar")
	if err != nil || repeat.Result != "already_current" || repeat.Schema != currentSchema {
		test.Fatalf("identity upgrade must be idempotent: %+v %v", repeat, err)
	}
}
