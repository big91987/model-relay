package relay

import (
	"encoding/csv"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestConsoleSummariesInProcess(test *testing.T)  { summariesScenario(test, false) }
func TestConsoleSummariesActualHTTP(test *testing.T) { summariesScenario(test, true) }

func summariesScenario(test *testing.T, actual bool) {
	test.Parallel()
	fixture := governedInstallation(test, actual)
	admin := &fixture.admin
	var developer *consoleClient
	status, catalog := admin.call("GET", "catalog?tenant="+fixture.tenant, nil, "")
	if status != 200 {
		test.Fatal("catalog summary", status)
	}
	model := catalog["items"].([]any)[0].(map[string]any)
	summary := model["summary"].(map[string]any)
	sources := summary["sources"].([]any)
	if summary["average_duration_ms"] != nil || len(sources) != 3 {
		test.Fatal("unmeasured model must not invent latency or omit sources")
	}
	for index, name := range []string{"first", "second", "third"} {
		source := sources[index].(map[string]any)
		if source["name"] != name || source["source_kind"] != "self_hosted" || source["priority"] != float64(3-index) || source["tenant_input_rate"] != float64(1000000) || source["tenant_output_rate"] != float64(1000000) {
			test.Fatal("source or current candidate price summary mismatch", index)
		}
	}
	status, tenants := admin.call("GET", "tenants", nil, "")
	if status != 200 {
		test.Fatal("tenant summary", status)
	}
	first := tenants["items"].([]any)[0].(map[string]any)["summary"].(map[string]any)
	if len(first["owners"].([]any)) != 0 || first["member_count"] != float64(0) || first["key_count"] != float64(1) || !reflect.DeepEqual(first["models"], []any{"governed"}) {
		test.Fatal("caller is not automatically a tenant owner")
	}
	for _, role := range []string{"administrator", "developer", "finance"} {
		account := role + "@summary.example.test"
		status, invitation := admin.call("POST", "tenants/"+fixture.tenant+"/invitations", map[string]any{"account": account, "role": role}, "")
		if status != 201 {
			test.Fatal("summary invitation", status)
		}
		person := consoleClient{test: test, server: fixture.server}
		if status, _ := person.call("POST", "invitations/accept", map[string]any{"token": invitation["acceptance_token"], "password": "controlled-summary-password"}, ""); status != 200 {
			test.Fatal("summary acceptance", status)
		}
		if status, _ := person.call("POST", "login", map[string]any{"account": account, "password": "controlled-summary-password"}, ""); status != 200 {
			test.Fatal("summary login", status)
		}
		status, visible := person.call("GET", "tenants", nil, "")
		if status != 200 || len(visible["items"].([]any)) != 1 {
			test.Fatal("summary tenant isolation", status)
		}
		value := visible["items"].([]any)[0].(map[string]any)
		if role == "administrator" {
			owners := value["summary"].(map[string]any)["owners"]
			if !reflect.DeepEqual(owners, []any{account}) {
				test.Fatal("owner must be an active real administrator")
			}
		} else if _, present := value["summary"]; present {
			test.Fatal("aggregate personnel/key/budget metadata leaked to restricted role")
		}
		if status, _ := person.call("GET", "catalog?tenant="+fixture.tenant+"&include_ungranted=true", nil, ""); status != 403 {
			test.Fatal("nonplatform catalog expansion", status)
		}
		if status, _ := person.call("GET", "catalog?tenant=other", nil, ""); status != 404 {
			test.Fatal("cross tenant summary", status)
		}
		if role == "developer" {
			developer = &person
		}
	}
	status, id := fixture.generate(map[string]any{"model": "governed", "messages": []map[string]string{{"role": "user", "content": "controlled summary accounting"}}}, "summary-call")
	if status != 200 {
		test.Fatal("summary dispatch", status)
	}
	status, before := admin.call("GET", "workspace/requests/"+id, nil, "")
	if status != 200 || before["confirmed_input_tokens"] != "6" || before["confirmed_output_tokens"] != "8" || before["pending"] != float64(1) {
		test.Fatal("all known attempted usage must be counted before reconciliation", status)
	}
	reconciliation := map[string]any{"input_tokens": 3, "output_tokens": 4, "expected_revision": 1, "reason": "controlled summary receipt", "evidence": "test-only authority"}
	for iteration := 0; iteration < 2; iteration++ {
		if status, _ := admin.call("POST", "workspace/requests/"+id+"/reconciliations/2", reconciliation, "summary-reconcile"); status != 200 {
			test.Fatal("summary reconciliation or replay", status)
		}
	}
	status, after := admin.call("GET", "workspace/requests/"+id, nil, "")
	if status != 200 || after["confirmed_input_tokens"] != "9" || after["confirmed_output_tokens"] != "12" || after["pending"] != float64(0) || !reflect.DeepEqual(after["price_snapshots"], before["price_snapshots"]) || !reflect.DeepEqual(after["attempts"], before["attempts"]) || after["total_tokens"] != before["total_tokens"] {
		test.Fatal("confirmed summary must not mutate original attempts/response/prices or double count")
	}
	var fee int64
	for _, entry := range after["charge_entries"].([]any) {
		amount, err := strconv.ParseInt(entry.(map[string]any)["fee"].(string), 10, 64)
		if err != nil {
			test.Fatal("exact charge amount", err)
		}
		fee += amount
	}
	if fee != 21 {
		test.Fatal("reconciliation replay double-charged")
	}
	for _, original := range before["charge_entries"].([]any) {
		found := false
		for _, entry := range after["charge_entries"].([]any) {
			found = found || reflect.DeepEqual(original, entry)
		}
		if !found {
			test.Fatal("original charge entry modified")
		}
	}
	status, records := admin.call("GET", "workspace/requests?tenant="+fixture.tenant+"&request_id="+id, nil, "")
	if status != 200 || len(records["items"].([]any)) != 1 {
		test.Fatal("summary filtered list", status)
	}
	record := records["items"].([]any)[0].(map[string]any)
	if record["confirmed_input_tokens"] != "9" || record["confirmed_output_tokens"] != "12" {
		test.Fatal("confirmed list totals")
	}
	status, usage := admin.call("GET", "usage?tenant="+fixture.tenant+"&request_id="+id, nil, "")
	if status != 200 || usage["items"].([]any)[0].(map[string]any)["confirmed_input_tokens"] != float64(9) {
		test.Fatal("confirmed analysis totals")
	}
	request := httptest.NewRequest("GET", fixture.origin+"/admin/api/workspace/requests/export?tenant="+fixture.tenant+"&request_id="+id, nil)
	request.AddCookie(admin.cookie)
	var response *http.Response
	if actual {
		request.RequestURI = ""
		var err error
		response, err = http.DefaultClient.Do(request)
		if err != nil {
			test.Fatal("summary CSV HTTP", err)
		}
	} else {
		writer := httptest.NewRecorder()
		fixture.server.ServeHTTP(writer, request)
		response = writer.Result()
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	rows, csvErr := csv.NewReader(strings.NewReader(string(data))).ReadAll()
	if response.StatusCode != 200 || err != nil || csvErr != nil || len(rows) != 2 {
		test.Fatal("summary CSV", response.StatusCode)
	}
	columns := 0
	for index, name := range rows[0] {
		if name == "confirmed_input_tokens" || name == "confirmed_output_tokens" {
			columns++
		}
		if (name == "confirmed_input_tokens" && rows[1][index] != "9") || (name == "confirmed_output_tokens" && rows[1][index] != "12") {
			test.Fatal("confirmed CSV mismatch")
		}
	}
	if columns != 2 {
		test.Fatal("confirmed CSV columns absent")
	}
	status, catalog = admin.call("GET", "catalog?tenant="+fixture.tenant, nil, "")
	if status != 200 || catalog["items"].([]any)[0].(map[string]any)["summary"].(map[string]any)["average_duration_ms"] == nil {
		test.Fatal("finished latency evidence missing", status)
	}
	status, restricted := developer.call("GET", "catalog?tenant="+fixture.tenant, nil, "")
	if status != 200 || restricted["items"].([]any)[0].(map[string]any)["summary"].(map[string]any)["average_duration_ms"] != nil {
		test.Fatal("unassigned application latency leaked into developer summary", status)
	}
	status, tenants = admin.call("GET", "tenants", nil, "")
	if status != 200 {
		test.Fatal("final summary", status)
	}
	final := tenants["items"].([]any)[0].(map[string]any)["summary"].(map[string]any)
	status, limits := admin.call("GET", "tenants/"+fixture.tenant+"/limits", nil, "")
	if status != 200 || !reflect.DeepEqual(final["usage"], limits["usage"]) || !reflect.DeepEqual(final["limits"], limits["limits"]) || final["member_count"] != float64(3) {
		test.Fatal("summary must match authoritative live limits and memberships")
	}
	service, err := fixture.store.upstreamByID(3)
	if err != nil {
		test.Fatal("current service for invalidation", err)
	}
	if status, _ := admin.call("PATCH", "upstreams/3", map[string]any{"name": service.Name, "url": service.URL, "enabled": true, "source_kind": "self_hosted", "token": "controlled-new-summary-credential", "expected_revision": service.Revision}, ""); status != 200 {
		test.Fatal("service execution edit", status)
	}
	status, catalog = admin.call("GET", "catalog?tenant="+fixture.tenant, nil, "")
	if status != 200 {
		test.Fatal("invalidated catalog summary", status)
	}
	invalidated := catalog["items"].([]any)[0].(map[string]any)["summary"].(map[string]any)["sources"].([]any)[2].(map[string]any)
	if invalidated["tenant_input_rate"] != nil || invalidated["tenant_output_rate"] != nil {
		test.Fatal("prior execution price must be shown as unknown, not current")
	}
}

// exportCSV fetches the management export route with the client cookie and
// keeps the response headers, which call()/raw() drop. CSV and the 0-row marker
// live in the same response.
func exportCSV(test *testing.T, fixture *governedFixture, client *consoleClient, query string) (int, http.Header, string) {
	test.Helper()
	request := httptest.NewRequest("GET", fixture.origin+"/admin/api/workspace/requests/export?"+query, nil)
	request.Header.Set("Origin", fixture.origin)
	if client.csrf != "" {
		request.Header.Set("X-CSRF-Token", client.csrf)
	}
	if client.cookie != nil {
		request.AddCookie(client.cookie)
	}
	writer := httptest.NewRecorder()
	if fixture.server.Config.Authority == "127.0.0.1:5544" {
		fixture.server.ServeHTTP(writer, request)
	} else {
		request.RequestURI = ""
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			test.Fatal("export HTTP", err)
		}
		defer response.Body.Close()
		data, _ := io.ReadAll(response.Body)
		return response.StatusCode, response.Header, string(data)
	}
	response := writer.Result()
	defer response.Body.Close()
	data, _ := io.ReadAll(response.Body)
	return response.StatusCode, response.Header, string(data)
}

func parseExport(test *testing.T, body string) ([]map[string]string, []string) {
	test.Helper()
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil || len(rows) < 1 {
		test.Fatal("export CSV parse", err, len(rows))
	}
	index := map[string]int{}
	for position, name := range rows[0] {
		index[name] = position
	}
	data := []map[string]string{}
	order := []string{}
	for _, row := range rows[1:] {
		cell := map[string]string{}
		for name, position := range index {
			cell[name] = row[position]
		}
		order = append(order, row[index["id"]])
		data = append(data, cell)
	}
	return data, order
}

type exportAdmission struct {
	period              string
	running             int64
	pending             int64
	feeReserved         int64
	tokensReservedInput int64
}

type exportCharge struct {
	ordinal  int64
	revision int64
	input    int64
	output   int64
	cost     int64
	fee      int64
}

func addExportRequest(test *testing.T, fixture *governedFixture, id, alias, state string, prompt, completion, total any, admission *exportAdmission, legacy bool, charges []exportCharge) {
	test.Helper()
	addExportRequestAt(test, fixture, id, alias, state, "2026-09-30T23:59:00Z", prompt, completion, total, admission, legacy, charges)
}

func addExportRequestAt(test *testing.T, fixture *governedFixture, id, alias, state, at string, prompt, completion, total any, admission *exportAdmission, legacy bool, charges []exportCharge) {
	test.Helper()
	transaction, err := fixture.store.DB.Begin()
	if err != nil {
		test.Fatal("export fixture transaction", err)
	}
	defer transaction.Rollback()
	if _, err := transaction.Exec("INSERT INTO requests(id,time,key_id,alias,model,stream,revision,state,error_code,upstream_status,duration_ms,prompt_tokens,completion_tokens,total_tokens) VALUES(?,?,?,?,?,0,1,?,'',200,10,?,?,?)", id, at, fixture.keyID, alias, "controlled", state, prompt, completion, total); err != nil {
		test.Fatal("export fixture request", err)
	}
	if admission != nil {
		if _, err := transaction.Exec("INSERT INTO admissions(request_id,tenant_id,key_id,period,minute,accepted,running,tokens_reserved,fee_reserved,pending) VALUES(?,?,?,?,?,?,?,0,?,?)", id, fixture.tenant, fixture.keyID, admission.period, "2026-09-30T2359", "2026-09-30T23:59:00Z", admission.running, admission.feeReserved, admission.pending); err != nil {
			test.Fatal("export fixture admission", err)
		}
		for position, charge := range charges {
			if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence) VALUES(?,?,?,?,?,?,?,?,?,?,?)", id+"-charge-"+strconv.Itoa(position), id, charge.ordinal, charge.revision, admission.period, charge.input, charge.output, charge.cost, charge.fee, "controlled", "controlled"); err != nil {
				test.Fatal("export fixture charge", err)
			}
		}
	}
	if legacy {
		if _, err := transaction.Exec("INSERT INTO legacy_pending(request_id,tenant_id,period,resolved) VALUES(?,?,?,0)", id, fixture.tenant, "2026-09"); err != nil {
			test.Fatal("export fixture legacy pending", err)
		}
	}
	if err := transaction.Commit(); err != nil {
		test.Fatal("export fixture commit", err)
	}
}

func exportCell(test *testing.T, body, id, column string) string {
	test.Helper()
	data, _ := parseExport(test, body)
	for _, cell := range data {
		if cell["id"] == id {
			return cell[column]
		}
	}
	test.Fatalf("export row %s missing", id)
	return ""
}

func TestConsoleSummariesExportFullRange(test *testing.T) {
	test.Parallel()
	fixture := governedInstallation(test, false)
	const records = 26
	for index := 0; index < records; index++ {
		status, id := fixture.generate(map[string]any{"model": "governed", "messages": []map[string]string{{"role": "user", "content": "controlled export range"}}}, "export-range-"+strconv.Itoa(index))
		if status != 200 || id == "" {
			test.Fatal("export range dispatch", index, status)
		}
	}
	scope := "tenant=" + fixture.tenant
	status, listing := fixture.admin.call("GET", "workspace/requests?"+scope+"&page=1&page_size=10", nil, "")
	if status != 200 || listing["total"] != float64(records) {
		test.Fatal("export range list total", status, listing["total"])
	}
	// Read the list page by page: the export must be exactly that union in the
	// same order, regardless of the page/page_size sent to the export route.
	union := []string{}
	for page := 1; len(union) < records; page++ {
		status, values := fixture.admin.call("GET", "workspace/requests?"+scope+"&page="+strconv.Itoa(page)+"&page_size=10", nil, "")
		if status != 200 {
			test.Fatal("export range page", page, status)
		}
		for _, item := range values["items"].([]any) {
			union = append(union, item.(map[string]any)["id"].(string))
		}
	}
	status, header, body := exportCSV(test, fixture, &fixture.admin, scope+"&page=2&page_size=5")
	if status != 200 || header.Get("X-Export-Rows") != strconv.Itoa(records) {
		test.Fatal("export range response", status, header.Get("X-Export-Rows"))
	}
	if !strings.HasPrefix(header.Get("Content-Type"), "text/csv") || !strings.Contains(header.Get("Content-Disposition"), "relay-export.csv") {
		test.Fatal("export range headers", header.Get("Content-Type"), header.Get("Content-Disposition"))
	}
	_, order := parseExport(test, body)
	if len(order) != records || !reflect.DeepEqual(order, union) {
		limit := len(order)
		if len(union) < limit {
			limit = len(union)
		}
		firstDifference := -1
		for index := 0; index < limit; index++ {
			if order[index] != union[index] {
				firstDifference = index
				break
			}
		}
		test.Fatalf("export must contain every filtered row in list order: len=%d union=%d first-diff=%d export-head=%v list-head=%v export-tail=%v list-tail=%v", len(order), len(union), firstDifference, order[:min(3, len(order))], union[:min(3, len(union))], order[max(0, len(order)-3):], union[max(0, len(union)-3):])
	}
	first := order[0]
	status, detail := fixture.admin.call("GET", "workspace/requests/"+first, nil, "")
	if status != 200 {
		test.Fatal("export detail", status)
	}
	for _, column := range []string{"time", "key_id", "alias", "state", "error_code"} {
		if exportCell(test, body, first, column) != detail[column].(string) {
			test.Fatal("export field mismatch", column)
		}
	}
	if exportCell(test, body, first, "tenant_id") != fixture.tenant {
		test.Fatal("export tenant column")
	}
	if duration, ok := detail["duration_ms"].(float64); !ok || exportCell(test, body, first, "duration_ms") != strconv.FormatInt(int64(duration), 10) {
		test.Fatalf("export duration detail=%#v/%T export=%q", detail["duration_ms"], detail["duration_ms"], exportCell(test, body, first, "duration_ms"))
	}
	status, _, invalid := exportCSV(test, fixture, &fixture.admin, scope+"&from=not-a-time")
	if status != 400 || !strings.Contains(invalid, "invalid_time_filter") || strings.Contains(invalid, "id,time,tenant_id") {
		test.Fatal("invalid time filter must be a readable JSON failure", status, invalid)
	}
}

// TestConsoleSummariesExportFilters pins that model, key, state and closed
// time filters reach the ledger export through its explicit scope, that pasted
// values are trimmed exactly like the list path, and that the exported row set
// equals the list total for the same filter.
func TestConsoleSummariesExportFilters(test *testing.T) {
	test.Parallel()
	fixture := governedInstallation(test, false)
	addExportRequest(test, fixture, "filter-alpha", "alpha-model", "success", 1, 1, 2, &exportAdmission{period: "2026-09"}, false, nil)
	addExportRequest(test, fixture, "filter-alpha-rejected", "alpha-model", "rejected", 1, 1, 2, nil, false, nil)
	addExportRequest(test, fixture, "filter-beta", "beta-model", "success", 1, 1, 2, &exportAdmission{period: "2026-09"}, false, nil)
	if _, err := fixture.store.DB.Exec("INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES('filter-key-2','controlled second key',x'01','hint',1,'2026-09-01T00:00:00Z')"); err != nil {
		test.Fatal("filter second key fixture", err)
	}
	if _, err := fixture.store.DB.Exec("INSERT INTO key_controls(key_id,tenant_id,application,expires,revoked,revision,legacy) VALUES('filter-key-2',?,'tests',NULL,0,1,0)", fixture.tenant); err != nil {
		test.Fatal("filter second key control fixture", err)
	}
	for id, at := range map[string]string{
		"filter-alpha":          "2026-09-01T00:00:00Z",
		"filter-alpha-rejected": "2026-09-02T23:59:59Z",
		"filter-beta":           "2026-09-03T00:00:00Z",
	} {
		if _, err := fixture.store.DB.Exec("UPDATE requests SET time=? WHERE id=?", at, id); err != nil {
			test.Fatal("filter time fixture", id, err)
		}
	}
	if _, err := fixture.store.DB.Exec("UPDATE requests SET key_id='filter-key-2' WHERE id='filter-beta'"); err != nil {
		test.Fatal("filter key assignment fixture", err)
	}
	scope := "tenant=" + fixture.tenant
	cases := []struct {
		name, query string
		want        []string
	}{
		{"model with pasted whitespace", "model=" + url.QueryEscape("  alpha-model  "), []string{"filter-alpha", "filter-alpha-rejected"}},
		{"state", "state=rejected", []string{"filter-alpha-rejected"}},
		{"key", "key=filter-key-2", []string{"filter-beta"}},
		{"closed time window", "from=" + url.QueryEscape("2026-09-01T00:00:00Z") + "&to=" + url.QueryEscape("2026-09-02T23:59:59Z"), []string{"filter-alpha", "filter-alpha-rejected"}},
		{"combined model and state", "model=alpha-model&state=success", []string{"filter-alpha"}},
	}
	for _, item := range cases {
		status, _, body := exportCSV(test, fixture, &fixture.admin, scope+"&"+item.query)
		if status != 200 {
			test.Fatal("filtered export", item.name, status)
		}
		_, order := parseExport(test, body)
		got := map[string]bool{}
		for _, id := range order {
			got[id] = true
		}
		want := map[string]bool{}
		for _, id := range item.want {
			want[id] = true
		}
		if !reflect.DeepEqual(got, want) {
			test.Fatalf("filtered export rows %s: got %v want %v", item.name, order, item.want)
		}
		status, listing := fixture.admin.call("GET", "workspace/requests?"+scope+"&page_size=100&"+item.query, nil, "")
		if status != 200 || listing["total"] != float64(len(item.want)) {
			test.Fatalf("filtered export must match list scope %s: status=%d total=%v want=%d", item.name, status, listing["total"], len(item.want))
		}
	}
}

func TestConsoleSummariesExportFeeStatus(test *testing.T) {
	test.Parallel()
	cases := []struct {
		name                           string
		state                          string
		admission                      bool
		running, pending, legacy, held int64
		want                           string
	}{
		{"legacy wins over rejected", "rejected", false, 0, 0, 1, 0, feeStatusPending},
		{"rejected without admission", "rejected", false, 0, 0, 0, 0, feeStatusNotCharged},
		{"terminal without admission", "success", false, 0, 0, 0, 0, feeStatusPending},
		{"started request", "started", true, 0, 0, 0, 0, feeStatusPending},
		{"running admission", "success", true, 1, 0, 0, 0, feeStatusPending},
		{"pending usage", "success", true, 0, 1, 0, 0, feeStatusPending},
		{"reserved fee", "success", true, 0, 0, 0, 5, feeStatusPending},
		{"settled", "success", true, 0, 0, 0, 0, feeStatusConfirmed},
		{"settled rejection", "rejected", true, 0, 0, 0, 0, feeStatusConfirmed},
	}
	for _, item := range cases {
		if got := feeStatus(item.state, item.admission, item.running, item.pending, item.legacy, item.held); got != item.want {
			test.Fatal("fee status", item.name, got, item.want)
		}
	}
	fixture := governedInstallation(test, false)
	// A real partial-unknown request starts as pending and becomes confirmed
	// after the unknown attempt is reconciled, with exact ledger amounts. It is
	// generated before the historical fixture below: an unresolved
	// legacy_pending row intentionally blocks new bounded admissions.
	status, id := fixture.generate(map[string]any{"model": "governed", "messages": []map[string]string{{"role": "user", "content": "controlled export pending"}}}, "export-pending")
	if status != 200 {
		test.Fatal("pending dispatch", status)
	}
	status, _, before := exportCSV(test, fixture, &fixture.admin, "tenant="+fixture.tenant+"&request_id="+id)
	if status != 200 || exportCell(test, before, id, "fee_status") != feeStatusPending || exportCell(test, before, id, "pending") != "1" {
		test.Fatal("partial attempt must export as pending", status)
	}
	reconciliation := map[string]any{"input_tokens": 3, "output_tokens": 4, "expected_revision": 1, "reason": "controlled export receipt", "evidence": "test-only authority"}
	if status, _ := fixture.admin.call("POST", "workspace/requests/"+id+"/reconciliations/2", reconciliation, "export-reconcile"); status != 200 {
		test.Fatal("export reconciliation", status)
	}
	status, _, after := exportCSV(test, fixture, &fixture.admin, "tenant="+fixture.tenant+"&request_id="+id)
	if status != 200 || exportCell(test, after, id, "fee_status") != feeStatusConfirmed || exportCell(test, after, id, "pending") != "0" {
		test.Fatal("reconciled request must export as confirmed", status)
	}
	for _, column := range []string{"cost_micro_usd", "fee_micro_usd"} {
		if _, err := strconv.ParseInt(exportCell(test, after, id, column), 10, 64); err != nil {
			test.Fatal("exported amount precision", column, err)
		}
	}
	addExportRequest(test, fixture, "export-zero", "governed", "success", 0, 0, 0, &exportAdmission{period: "2026-09"}, false, nil)
	addExportRequest(test, fixture, "export-legacy", "governed", "success", 1, 1, 2, &exportAdmission{period: "2026-09"}, true, nil)
	addExportRequest(test, fixture, "export-not-charged", "governed", "rejected", nil, nil, nil, nil, false, nil)
	addExportRequest(test, fixture, "export-no-admission", "governed", "success", 1, 2, 3, nil, false, nil)
	addExportRequest(test, fixture, "export-started", "governed", "started", 1, 2, 3, &exportAdmission{period: "2026-09", running: 1}, false, nil)
	addExportRequest(test, fixture, "export-partial", "governed", "success", 1, 2, 3, &exportAdmission{period: "2026-09", pending: 1, feeReserved: 5}, false, nil)
	addExportRequest(test, fixture, "export-settled", "governed", "success", 1, 2, 3, &exportAdmission{period: "2026-09"}, false, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 2, cost: -5, fee: -5}})
	status, _, body := exportCSV(test, fixture, &fixture.admin, "tenant="+fixture.tenant)
	if status != 200 {
		test.Fatal("fee status export", status)
	}
	expectations := map[string]string{
		"export-zero":         feeStatusConfirmed,
		"export-legacy":       feeStatusPending,
		"export-not-charged":  feeStatusNotCharged,
		"export-no-admission": feeStatusPending,
		"export-started":      feeStatusPending,
		"export-partial":      feeStatusPending,
		"export-settled":      feeStatusConfirmed,
	}
	for rowID, want := range expectations {
		if got := exportCell(test, body, rowID, "fee_status"); got != want {
			test.Fatal("exported fee status", rowID, got, want)
		}
	}
	if exportCell(test, body, "export-zero", "prompt_tokens") != "0" || exportCell(test, body, "export-not-charged", "prompt_tokens") != "" {
		test.Fatal("unknown usage must stay blank while a real zero is 0")
	}
	if exportCell(test, body, "export-settled", "cost_micro_usd") != "-5" || exportCell(test, body, "export-settled", "fee_micro_usd") != "-5" {
		test.Fatal("negative ledger amounts must keep their literal value")
	}
	if exportCell(test, body, "export-partial", "pending") != "1" || exportCell(test, body, "export-partial", "fee_reserved") != "5" {
		test.Fatal("pending counters must stay machine readable")
	}
}

func TestConsoleSummariesExportSafetyAndScope(test *testing.T) {
	test.Parallel()
	fixture := governedInstallation(test, false)
	addExportRequest(test, fixture, "export-inject", "-A1", "success", 1, 1, 2, &exportAdmission{period: "2026-09"}, false, nil)
	addExportRequest(test, fixture, "export-formula", "=1+1", "success", 1, 1, 2, &exportAdmission{period: "2026-09"}, false, nil)
	scope := "tenant=" + fixture.tenant
	status, header, body := exportCSV(test, fixture, &fixture.admin, scope)
	if status != 200 || !strings.HasPrefix(header.Get("Content-Type"), "text/csv; charset=utf-8") {
		test.Fatal("safety export", status, header.Get("Content-Type"))
	}
	if exportCell(test, body, "export-inject", "alias") != "'-A1" {
		test.Fatal("dangerous alias must be neutralized but readable", exportCell(test, body, "export-inject", "alias"))
	}
	if exportCell(test, body, "export-formula", "alias") != "'=1+1" {
		test.Fatal("formula alias must be neutralized", exportCell(test, body, "export-formula", "alias"))
	}
	for _, secret := range []string{fixture.key, "controlled-only", fixture.keyID + "-hint"} {
		if strings.Contains(body, secret) {
			test.Fatal("export leaked a secret")
		}
	}
	status, other := fixture.admin.call("POST", "tenants", map[string]any{"name": "Other export team"}, "")
	if status != 201 {
		test.Fatal("other tenant", status)
	}
	otherTenant := other["id"].(string)
	people := map[string]*consoleClient{}
	for _, role := range []string{"administrator", "finance", "developer"} {
		account := role + "@export.example.test"
		status, invitation := fixture.admin.call("POST", "tenants/"+fixture.tenant+"/invitations", map[string]any{"account": account, "role": role}, "")
		if status != 201 {
			test.Fatal("export invitation", role, status)
		}
		person := &consoleClient{test: test, server: fixture.server}
		if status, _ := person.call("POST", "invitations/accept", map[string]any{"token": invitation["acceptance_token"], "password": "controlled-export-password"}, ""); status != 200 {
			test.Fatal("export acceptance", role, status)
		}
		if status, _ := person.call("POST", "login", map[string]any{"account": account, "password": "controlled-export-password"}, ""); status != 200 {
			test.Fatal("export login", role, status)
		}
		people[role] = person
	}
	for _, role := range []string{"administrator", "finance"} {
		status, _, body := exportCSV(test, fixture, people[role], scope)
		if status != 200 {
			test.Fatal("tenant role export", role, status)
		}
		_, order := parseExport(test, body)
		if len(order) != 2 {
			test.Fatal("tenant role row count", role, len(order))
		}
	}
	status, emptyHeader, emptyForDeveloper := exportCSV(test, fixture, people["developer"], scope)
	if status != 200 || emptyHeader.Get("X-Export-Rows") != "0" || strings.Contains(emptyForDeveloper, "export-inject") {
		test.Fatal("developer must not export unassigned keys", status)
	}
	status, _, crossTenant := exportCSV(test, fixture, people["administrator"], "tenant="+otherTenant)
	if status != 404 || strings.Contains(crossTenant, "id,time,tenant_id") {
		test.Fatal("tenant administrator cross-tenant export", status)
	}
	status, _, missingTenant := exportCSV(test, fixture, people["finance"], "")
	if status != 400 || !strings.Contains(missingTenant, "scope_unavailable") {
		test.Fatal("non-platform export without tenant", status, missingTenant)
	}
	anonymous := &consoleClient{test: test, server: fixture.server}
	status, _, unauthenticated := exportCSV(test, fixture, anonymous, scope)
	if status != 401 || !strings.Contains(unauthenticated, "unauthorized") {
		test.Fatal("unauthenticated export", status, unauthenticated)
	}
	// Platform scope: no tenant means every tenant, selecting one narrows it.
	status, _, all := exportCSV(test, fixture, &fixture.admin, "")
	if status != 200 {
		test.Fatal("platform export", status)
	}
	if exportCell(test, all, "export-inject", "tenant_id") != fixture.tenant {
		test.Fatal("platform export row tenant")
	}
}

// TestConsoleSummariesExportBillingNeutralization pins the boundary between the two
// CSV contracts sharing one writer. The call-detail export emits server-issued
// ids byte-for-byte (finance matches them against the page), while the existing
// billing export keeps the baseline apostrophe so a bill id beginning with '-'
// is not reinterpreted by a spreadsheet. A leading '-' is legal in production
// ids because randomSecret uses base64url, so this is a reachable state, not a
// synthetic impossibility.
func TestConsoleSummariesExportBillingNeutralization(test *testing.T) {
	test.Parallel()
	fixture := governedInstallation(test, false)
	addExportRequest(test, fixture, "-bill-request", "governed", "success", 1, 1, 2,
		&exportAdmission{period: "2026-09"}, false,
		[]exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 5, fee: 5}})
	addExportRequest(test, fixture, "-detail-request", "governed", "success", 1, 1, 2, &exportAdmission{period: "2026-09"}, false, nil)
	if _, err := fixture.store.DB.Exec("INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES('-controlled-key','controlled key',x'00','hint',1,'2026-09-01T00:00:00Z')"); err != nil {
		test.Fatal("controlled key id fixture", err)
	}
	if _, err := fixture.store.DB.Exec("INSERT INTO key_controls(key_id,tenant_id,application,expires,revoked,revision,legacy) VALUES('-controlled-key',?,'tests',NULL,0,1,0)", fixture.tenant); err != nil {
		test.Fatal("controlled key control fixture", err)
	}
	if _, err := fixture.store.DB.Exec("UPDATE requests SET key_id='-controlled-key' WHERE id='-detail-request'"); err != nil {
		test.Fatal("controlled key assignment fixture", err)
	}
	fixture.clock.Store(time.Date(2026, 10, 2, 12, 0, 0, 0, time.UTC).UnixNano())
	status, closed := fixture.admin.call("POST", "tenants/"+fixture.tenant+"/bills", map[string]any{"period": "2026-09"}, "billing-export-neutralization")
	if status != 201 {
		test.Fatal("billing export close", status)
	}
	billID := closed["id"].(string)
	if _, err := fixture.store.DB.Exec("INSERT INTO bill_corrections(id,bill_id,period,amount,reason,actor,created) VALUES(?,?,?,?,?,?,?)",
		"-bill-correction", billID, "2026-09", -10, "controlled credit", "controlled-actor", "2026-10-02T00:00:00Z"); err != nil {
		test.Fatal("billing export correction", err)
	}
	status, body := fixture.admin.raw("GET", "bills/"+billID+"/export?tenant="+fixture.tenant)
	if status != 200 {
		test.Fatal("billing export", status)
	}
	records, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil || len(records) != 3 {
		test.Fatalf("billing export CSV: err=%v rows=%d", err, len(records))
	}
	wantHeader := []string{"kind", "id", "period", "request_id", "ordinal", "cost_micro_usd", "fee_micro_usd", "reason", "evidence"}
	if !reflect.DeepEqual(records[0], wantHeader) {
		test.Fatalf("billing export columns changed: %v", records[0])
	}
	index := map[string]int{}
	for position, name := range records[0] {
		index[name] = position
	}
	rows := map[string]map[string]string{}
	for _, record := range records[1:] {
		cell := map[string]string{}
		for name, position := range index {
			cell[name] = record[position]
		}
		rows[cell["kind"]+"/"+cell["id"]] = cell
	}
	// Billing ids stay neutralized exactly like the baseline export: both the
	// charge entry and the correction id carry the leading apostrophe, and the
	// request id follows the same rule.
	usage, ok := rows["usage/'-bill-request-charge-0"]
	if !ok {
		test.Fatalf("billing export must neutralize the charge id, got rows %v", records[1:])
	}
	if usage["request_id"] != "'-bill-request" || usage["cost_micro_usd"] != "5" || usage["fee_micro_usd"] != "5" {
		test.Fatalf("billing usage row: %v", usage)
	}
	adjustment, ok := rows["adjustment/'-bill-correction"]
	if !ok {
		test.Fatalf("billing export must neutralize the correction id, got rows %v", records[1:])
	}
	if adjustment["fee_micro_usd"] != "-10" {
		test.Fatalf("billing adjustment row: %v", adjustment)
	}
	// The call-detail export is the explicit exception: server-issued id and
	// key id stay byte-for-byte so a finance row can be matched to the ledger.
	status, _, detail := exportCSV(test, fixture, &fixture.admin, "tenant="+fixture.tenant+"&request_id=-detail-request")
	if status != 200 {
		test.Fatal("detail export", status)
	}
	if got := exportCell(test, detail, "-detail-request", "id"); got != "-detail-request" {
		test.Fatalf("detail export id must stay literal, got %q", got)
	}
	if got := exportCell(test, detail, "-detail-request", "key_id"); got != "-controlled-key" {
		test.Fatalf("detail export key id must stay literal, got %q", got)
	}
}

func TestConsoleSummariesExportFeedback(test *testing.T) {
	test.Parallel()
	fixture := governedInstallation(test, false)
	status, header, body := exportCSV(test, fixture, &fixture.admin, "tenant="+fixture.tenant+"&request_id=missing-export-id")
	if status != 200 || header.Get("X-Export-Rows") != "0" {
		test.Fatal("empty export marker", status, header.Get("X-Export-Rows"))
	}
	rows, err := csv.NewReader(strings.NewReader(body)).ReadAll()
	if err != nil || len(rows) != 1 || rows[0][len(rows[0])-1] != "fee_status" {
		test.Fatal("empty export is header only", err, len(rows))
	}
	if _, err := fixture.store.DB.Exec(`INSERT INTO requests(id,time,key_id,alias,model,stream,revision,state,error_code,upstream_status,duration_ms,prompt_tokens,completion_tokens,total_tokens)
SELECT 'bulk-'||printf('%05d',n),'2026-09-01T00:00:00Z',?,'governed','controlled',0,1,'success','',200,10,0,0,0 FROM (WITH RECURSIVE counter(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM counter WHERE n<10001) SELECT n FROM counter)`, fixture.keyID); err != nil {
		test.Fatal("bulk export fixture", err)
	}
	status, header, body = exportCSV(test, fixture, &fixture.admin, "tenant="+fixture.tenant)
	if status != 413 || !strings.Contains(body, "export_requires_narrower_filter") || header.Get("X-Export-Rows") != "" || strings.Contains(body, "id,time,tenant_id") {
		test.Fatal("oversized export must reject without a file", status, header.Get("X-Export-Rows"))
	}

	broken := governedInstallation(test, false)
	if _, err := broken.store.DB.Exec("DROP TABLE charge_entries"); err != nil {
		test.Fatal("storage failure fixture", err)
	}
	status, header, body = exportCSV(test, broken, &broken.admin, "tenant="+broken.tenant)
	if status != 503 || !strings.Contains(body, "storage_unavailable") || header.Get("X-Export-Rows") != "" || strings.Contains(body, "id,time,tenant_id") {
		test.Fatal("storage failure must stay a JSON error", status, body)
	}
}

func totalsNumber(value any) int64 {
	switch item := value.(type) {
	case float64:
		return int64(item)
	case int64:
		return item
	case string:
		parsed, _ := strconv.ParseInt(item, 10, 64)
		return parsed
	}
	return 0
}

// usageTotals reads the usage response and returns the decoded totals map so
// each case asserts the published contract, not internal counters.
func usageTotals(test *testing.T, client *consoleClient, path string) (int, map[string]any) {
	test.Helper()
	status, response := client.call("GET", path, nil, "")
	if status != 200 {
		return status, nil
	}
	totals, _ := response["totals"].(map[string]any)
	return status, totals
}

func usageItemsFee(items []any) (requests, fee int64) {
	for _, item := range items {
		row := item.(map[string]any)
		requests += totalsNumber(row["requests"])
		fee += totalsNumber(row["fee_micro_usd"])
	}
	return requests, fee
}

// TestConsoleSummariesUsageTotalsBoundaries pins the inclusive UTC time window
// and the pagination-independent scope of the usage totals (AC-1, AC-2).
func TestConsoleSummariesUsageTotalsBoundaries(test *testing.T) {
	test.Parallel()
	fixture := governedInstallation(test, false)
	addExportRequestAt(test, fixture, "bound-start", "governed", "success", "2026-09-01T00:00:00Z", 1, 1, 2,
		&exportAdmission{period: "2026-09"}, false, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 2, fee: 3}})
	addExportRequestAt(test, fixture, "bound-middle", "governed", "success", "2026-09-01T12:00:00Z", 1, 1, 2,
		&exportAdmission{period: "2026-09"}, false, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 2, fee: 5}})
	addExportRequestAt(test, fixture, "bound-outside", "governed", "success", "2026-09-02T00:00:00Z", 1, 1, 2,
		&exportAdmission{period: "2026-09"}, false, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 2, fee: 7}})
	scope := "tenant=" + fixture.tenant
	cases := []struct {
		name      string
		from, to  string
		requests  int64
		fee, cost int64
	}{
		{"closed window includes both boundaries", "2026-09-01T00:00:00Z", "2026-09-01T23:59:59Z", 2, 8, 4},
		{"from just inside excludes the start row", "2026-09-01T00:00:01Z", "2026-09-01T23:59:59Z", 1, 5, 2},
		{"to just before the middle excludes it", "2026-09-01T00:00:00Z", "2026-09-01T11:59:59Z", 1, 3, 2},
		{"only from", "2026-09-01T12:00:00Z", "", 2, 12, 4},
		{"only to", "", "2026-09-01T00:00:00Z", 1, 3, 2},
		{"offset equivalent of the same instant", "2026-09-01T08:00:00+08:00", "2026-09-01T23:59:59Z", 2, 8, 4},
	}
	for _, item := range cases {
		query := scope
		if item.from != "" {
			query += "&from=" + url.QueryEscape(item.from)
		}
		if item.to != "" {
			query += "&to=" + url.QueryEscape(item.to)
		}
		status, totals := usageTotals(test, &fixture.admin, "usage?"+query)
		if status != 200 || totals == nil {
			test.Fatalf("usage totals %s: status=%d", item.name, status)
		}
		if totalsNumber(totals["requests"]) != item.requests || totalsNumber(totals["fee_micro_usd"]) != item.fee || totalsNumber(totals["cost_micro_usd"]) != item.cost || totalsNumber(totals["confirmed_requests"]) != item.requests {
			test.Fatalf("usage totals %s: %v", item.name, totals)
		}
		status, response := fixture.admin.call("GET", "usage?"+query, nil, "")
		if status != 200 {
			test.Fatalf("usage items %s: status=%d", item.name, status)
		}
		requests, fee := usageItemsFee(response["items"].([]any))
		if requests != item.requests || fee != item.fee {
			test.Fatalf("usage groups must sum to totals %s: groups=%d/%d totals=%d/%d", item.name, requests, fee, item.requests, item.fee)
		}
	}
	// Leading/trailing whitespace is trimmed before parsing and echoed in the
	// applied window; pagination parameters never narrow the totals.
	query := scope + "&from=" + url.QueryEscape(" 2026-09-01T00:00:00Z ") + "&to=" + url.QueryEscape(" 2026-09-01T23:59:59Z ") + "&page=2&page_size=5"
	status, response := fixture.admin.call("GET", "usage?"+query, nil, "")
	if status != 200 {
		test.Fatal("trimmed usage totals", status)
	}
	totals := response["totals"].(map[string]any)
	applied := response["applied_time"].(map[string]any)
	if totalsNumber(totals["requests"]) != 2 || applied["from"] != "2026-09-01T00:00:00Z" || applied["to"] != "2026-09-01T23:59:59Z" {
		test.Fatalf("trimmed window must be applied and echoed: totals=%v applied=%v", totals, applied)
	}
	status, _ = fixture.admin.call("GET", "usage?"+scope+"&from=not-a-time", nil, "")
	if status != 400 {
		test.Fatal("invalid time filter must fail the usage read", status)
	}
}

// TestConsoleSummariesUsageTotalsStatusAndReconciliation pins the single fee
// classification shared with the export, the real-zero definition, exact
// amounts above 2^53, and the reconciliation against CSV rows and the ledger
// (AC-3, AC-4).
func TestConsoleSummariesUsageTotalsStatusAndReconciliation(test *testing.T) {
	test.Parallel()
	fixture := governedInstallation(test, false)
	addExportRequestAt(test, fixture, "totals-confirmed", "governed", "success", "2026-09-01T00:00:00Z", 1, 1, 2,
		&exportAdmission{period: "2026-09"}, false, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 4, fee: 12}})
	addExportRequestAt(test, fixture, "totals-zero", "governed", "success", "2026-09-01T00:00:00Z", 0, 0, 0,
		&exportAdmission{period: "2026-09"}, false, nil)
	addExportRequestAt(test, fixture, "totals-not-charged", "governed", "rejected", "2026-09-01T00:00:00Z", nil, nil, nil, nil, false, nil)
	addExportRequestAt(test, fixture, "totals-partial", "governed", "success", "2026-09-01T00:00:00Z", 1, 2, 3,
		&exportAdmission{period: "2026-09", pending: 1, feeReserved: 5}, false, nil)
	addExportRequestAt(test, fixture, "totals-legacy", "governed", "success", "2026-09-01T00:00:00Z", 1, 1, 2,
		&exportAdmission{period: "2026-09"}, true, nil)
	addExportRequestAt(test, fixture, "totals-big", "governed", "success", "2026-09-01T00:00:00Z", 1, 1, 2,
		&exportAdmission{period: "2026-09"}, false, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 9007199254740993}})
	scope := "tenant=" + fixture.tenant
	status, totals := usageTotals(test, &fixture.admin, "usage?"+scope)
	if status != 200 || totals == nil {
		test.Fatal("usage totals", status)
	}
	want := map[string]int64{
		"requests":             6,
		"fee_micro_usd":        9007199254741005,
		"cost_micro_usd":       5,
		"reserved_micro_usd":   5,
		"pending":              1,
		"confirmed_requests":   3,
		"pending_requests":     2,
		"not_charged_requests": 1,
		"zero_fee_requests":    2,
	}
	for name, value := range want {
		if got := totalsNumber(totals[name]); got != value {
			test.Fatalf("usage totals %s: got %d want %d (%v)", name, got, value, totals)
		}
	}
	if totals["fee_micro_usd"] != "9007199254741005" {
		test.Fatalf("amounts above 2^53 must stay exact decimal strings, got %#v", totals["fee_micro_usd"])
	}
	if confirmed, pending, notCharged := totalsNumber(totals["confirmed_requests"]), totalsNumber(totals["pending_requests"]), totalsNumber(totals["not_charged_requests"]); confirmed+pending+notCharged != totalsNumber(totals["requests"]) {
		test.Fatal("every request must fall into exactly one fee status")
	}
	// The same filtered scope reconciles row by row with the export CSV.
	status, _, body := exportCSV(test, fixture, &fixture.admin, scope)
	if status != 200 {
		test.Fatal("usage reconciliation export", status)
	}
	rows, _ := parseExport(test, body)
	var csvFee, csvCost int64
	for _, row := range rows {
		csvFee += totalsNumber(row["fee_micro_usd"])
		csvCost += totalsNumber(row["cost_micro_usd"])
	}
	if int64(len(rows)) != totalsNumber(totals["requests"]) || csvFee != totalsNumber(totals["fee_micro_usd"]) || csvCost != totalsNumber(totals["cost_micro_usd"]) {
		test.Fatalf("CSV rows must reconcile with totals: rows=%d fee=%d cost=%d totals=%v", len(rows), csvFee, csvCost, totals)
	}
	var ledgerFee, ledgerCost int64
	if err := fixture.store.DB.QueryRow("SELECT coalesce(sum(fee),0),coalesce(sum(cost),0) FROM charge_entries").Scan(&ledgerFee, &ledgerCost); err != nil {
		test.Fatal("direct ledger sum", err)
	}
	if ledgerFee != totalsNumber(totals["fee_micro_usd"]) || ledgerCost != totalsNumber(totals["cost_micro_usd"]) {
		test.Fatalf("persistent ledger must reconcile with totals: ledger=%d/%d totals=%v", ledgerFee, ledgerCost, totals)
	}
	// The usage page exports through usage/export; it is the same capability.
	status, exported := fixture.admin.raw("GET", "usage/export?"+scope)
	if status != 200 || !strings.Contains(exported, "fee_status") || strings.Contains(exported, "totals-big") == false {
		test.Fatalf("usage/export must publish the same row set: status=%d", status)
	}
}

// TestConsoleSummariesUsageTotalsScope pins that totals never widen the
// resolved tenant/developer visibility used by the rows and the export (AC-5).
func TestConsoleSummariesUsageTotalsScope(test *testing.T) {
	test.Parallel()
	fixture := governedInstallation(test, false)
	addExportRequestAt(test, fixture, "scope-own", "governed", "success", "2026-09-01T00:00:00Z", 1, 1, 2,
		&exportAdmission{period: "2026-09"}, false, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 3}})
	status, other := fixture.admin.call("POST", "tenants", map[string]any{"name": "Other usage team"}, "")
	if status != 201 {
		test.Fatal("other usage tenant", status)
	}
	otherTenant := other["id"].(string)
	if _, err := fixture.store.DB.Exec("INSERT INTO app_keys(id,name,digest,hint,enabled,created) VALUES('usage-other-key','controlled other key',x'02','hint',1,'2026-09-01T00:00:00Z')"); err != nil {
		test.Fatal("usage other key fixture", err)
	}
	if _, err := fixture.store.DB.Exec("INSERT INTO key_controls(key_id,tenant_id,application,expires,revoked,revision,legacy) VALUES('usage-other-key',?,'tests',NULL,0,1,0)", otherTenant); err != nil {
		test.Fatal("usage other key control fixture", err)
	}
	addExportRequestAt(test, fixture, "scope-other", "governed", "success", "2026-09-01T00:00:00Z", 1, 1, 2,
		&exportAdmission{period: "2026-09"}, false, []exportCharge{{ordinal: 1, revision: 1, input: 1, output: 1, cost: 1, fee: 4}})
	if _, err := fixture.store.DB.Exec("UPDATE requests SET key_id='usage-other-key' WHERE id='scope-other'"); err != nil {
		test.Fatal("usage other request key fixture", err)
	}
	if _, err := fixture.store.DB.Exec("UPDATE admissions SET key_id='usage-other-key' WHERE request_id='scope-other'"); err != nil {
		test.Fatal("usage other admission key fixture", err)
	}
	status, all := usageTotals(test, &fixture.admin, "usage")
	if status != 200 || totalsNumber(all["requests"]) != 2 || totalsNumber(all["fee_micro_usd"]) != 7 {
		test.Fatalf("platform all-tenant totals: status=%d totals=%v", status, all)
	}
	status, own := usageTotals(test, &fixture.admin, "usage?tenant="+fixture.tenant)
	if status != 200 || totalsNumber(own["requests"]) != 1 || totalsNumber(own["fee_micro_usd"]) != 3 {
		test.Fatalf("platform selected-tenant totals: status=%d totals=%v", status, own)
	}
	people := map[string]*consoleClient{}
	for _, role := range []string{"administrator", "finance", "developer"} {
		account := role + "@usage.example.test"
		status, invitation := fixture.admin.call("POST", "tenants/"+fixture.tenant+"/invitations", map[string]any{"account": account, "role": role}, "")
		if status != 201 {
			test.Fatal("usage invitation", role, status)
		}
		person := &consoleClient{test: test, server: fixture.server}
		if status, _ := person.call("POST", "invitations/accept", map[string]any{"token": invitation["acceptance_token"], "password": "controlled-usage-password"}, ""); status != 200 {
			test.Fatal("usage acceptance", role, status)
		}
		if status, _ := person.call("POST", "login", map[string]any{"account": account, "password": "controlled-usage-password"}, ""); status != 200 {
			test.Fatal("usage login", role, status)
		}
		people[role] = person
	}
	for _, role := range []string{"administrator", "finance"} {
		status, totals := usageTotals(test, people[role], "usage?tenant="+fixture.tenant)
		if status != 200 || totalsNumber(totals["requests"]) != 1 || totalsNumber(totals["fee_micro_usd"]) != 3 {
			test.Fatalf("tenant %s totals: status=%d totals=%v", role, status, totals)
		}
		if status, _ := people[role].call("GET", "usage?tenant="+otherTenant, nil, ""); status != 404 {
			test.Fatalf("tenant %s cross-tenant totals: status=%d", role, status)
		}
	}
	status, developer := usageTotals(test, people["developer"], "usage?tenant="+fixture.tenant)
	if status != 200 || totalsNumber(developer["requests"]) != 0 || totalsNumber(developer["fee_micro_usd"]) != 0 {
		test.Fatalf("developer must not see totals for unassigned keys: status=%d totals=%v", status, developer)
	}
	if status, _ := people["developer"].call("GET", "usage?tenant="+otherTenant, nil, ""); status != 404 {
		test.Fatal("developer cross-tenant totals", status)
	}
	if status, _ := people["finance"].call("GET", "usage", nil, ""); status != 400 {
		test.Fatal("non-platform totals without a tenant", status)
	}
	anonymous := &consoleClient{test: test, server: fixture.server}
	if status, _ := anonymous.call("GET", "usage?tenant="+fixture.tenant, nil, ""); status != 401 {
		test.Fatal("unauthenticated totals", status)
	}
}

// TestConsoleSummariesUsageTotalsFailures pins the empty scope, invalid time
// and storage failure results (AC-6).
func TestConsoleSummariesUsageTotalsFailures(test *testing.T) {
	test.Parallel()
	fixture := governedInstallation(test, false)
	status, response := fixture.admin.call("GET", "usage?tenant="+fixture.tenant, nil, "")
	if status != 200 {
		test.Fatal("empty usage totals", status)
	}
	totals := response["totals"].(map[string]any)
	if totalsNumber(totals["requests"]) != 0 || totals["fee_micro_usd"] != "0" || totalsNumber(totals["zero_fee_requests"]) != 0 || len(response["items"].([]any)) != 0 {
		test.Fatalf("empty scope must report zero requests without inventing fees: %v", response)
	}
	if status, _ := fixture.admin.call("GET", "usage?tenant="+fixture.tenant+"&to=2026-13-01T00:00:00Z", nil, ""); status != 400 {
		test.Fatal("invalid time must fail before any total", status)
	}
	broken := governedInstallation(test, false)
	if _, err := broken.store.DB.Exec("DROP TABLE charge_entries"); err != nil {
		test.Fatal("usage storage failure fixture", err)
	}
	status, failureBody := broken.admin.call("GET", "usage?tenant="+broken.tenant, nil, "")
	if status != 503 || failureBody["error"].(map[string]any)["code"] != "storage_unavailable" {
		test.Fatalf("storage failure must be a JSON 503: status=%d body=%v", status, failureBody)
	}
}

// TestConsoleSummariesExportOwnershipContract pins the owning modules of the
// call-ledger read models and stable model identity (architecture review:
// module_responsibilities, dependency_direction, business_rule_ownership and
// state_ownership). ledger_export.go owns the fee finality rule, the typed
// export scope, its predicate, the ledger read models and the published
// projection; usage_report.go owns grouping, ordering, reconciliation and
// unknown-group finalization; model_identity.go owns alias resolution, the
// request-start snapshot decision, the historical backfill and identity status
// classification, while store.go owns the pure parameterized request INSERT.
// The HTTP adapter (console_reports.go) only maps filters and
// serializes. A second copy, or a ledger read that joins current model
// configuration, fails here.
func TestConsoleSummariesExportOwnershipContract(test *testing.T) {
	test.Parallel()
	owners := map[string]bool{"ledger_export.go": true, "usage_report.go": true, "model_identity.go": true, "key_identity.go": true}
	markers := []string{
		"func feeStatus(",
		"func requestFeeStatus(",
		"func int64Value(",
		"type requestLedgerExportScope struct",
		"func (scope requestLedgerExportScope) predicate(",
		"func requestLedgerExport(transaction *sql.Tx",
		"func requestLedgerTotals(transaction *sql.Tx",
		"func requestLedgerUsage(transaction *sql.Tx",
		"type requestLedgerUsageGroup struct",
		"func (totals *requestLedgerTotalsResult) add(",
		"modelStatusUnknown",
		"requestLedgerSettlementProjection",
		"var requestLedgerExportColumns =",
		"feeStatusConfirmed",
		"feeStatusPending",
		"feeStatusNotCharged",
		"func modelIdentityForAlias(",
		"func modelIdentityStates(",
		"func modelIdentityViewFor(",
		"func backfillModelIdentity(",
		"func (store *Store) startRequest(",
		"func keyIdentityStates(",
		"keyStatusMissing =",
		"keyStatusUnknown =",
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		test.Fatal("package directory", err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || owners[name] {
			continue
		}
		source, readErr := os.ReadFile(name)
		if readErr != nil {
			test.Fatal("read", name, readErr)
		}
		for _, marker := range markers {
			if strings.Contains(string(source), marker) {
				test.Fatal("call-ledger or model-identity responsibility outside its owning module", name, marker)
			}
		}
	}
	adapter, err := os.ReadFile("console_reports.go")
	if err != nil {
		test.Fatal("read adapter", err)
	}
	text := string(adapter)
	if !strings.Contains(text, "requestLedgerExport(transaction") {
		test.Fatal("the call-detail export adapter must delegate to the owning module")
	}
	if !strings.Contains(text, "requestLedgerUsage(transaction") {
		test.Fatal("the usage adapter must delegate both groups and totals to the owning module")
	}
	if strings.Contains(text, "AS admission_running") || strings.Contains(text, `"confirmed_requests"`) || strings.Contains(text, "GROUP BY r.alias") || strings.Contains(text, "coalesce(sum(a.fee_reserved)") {
		test.Fatal("the adapter must not rebuild the export projection, usage groups or totals classification")
	}
	// The export and the totals must both compose the one settlement
	// projection: a second inline SQL copy would silently diverge. The constant
	// declaration plus one use in each read model is the minimum.
	owner, err := os.ReadFile("ledger_export.go")
	if err != nil {
		test.Fatal("read owner", err)
	}
	ownerText := string(owner)
	for _, function := range []string{"func requestLedgerExport(transaction *sql.Tx", "func requestLedgerTotals(transaction *sql.Tx"} {
		if !strings.Contains(ownerText, function) {
			test.Fatal("the owning module must keep both ledger read models", function)
		}
	}
	if strings.Count(ownerText, "requestLedgerSettlementProjection") < 3 {
		test.Fatal("export and totals must share one settlement projection instead of inline SQL copies")
	}
	// The ledger capability and the usage report must read ledger rows only.
	// Current model configuration is resolved by model_identity.go, once per
	// identity, so a rename or deletion cannot reach scope or amounts.
	for _, name := range []string{"ledger_export.go", "usage_report.go"} {
		source, readErr := os.ReadFile(name)
		if readErr != nil {
			test.Fatal("read ledger owner", name, readErr)
		}
		if strings.Contains(string(source), "FROM models") || strings.Contains(string(source), "JOIN models") {
			test.Fatal("ledger and usage reads must not join current model configuration", name)
		}
		if strings.Contains(string(source), "FROM app_keys") || strings.Contains(string(source), "JOIN app_keys") || strings.Contains(string(source), "key_generations") {
			test.Fatal("ledger and usage grouping must not join current key configuration", name)
		}
	}
	keyIdentitySource, keyReadErr := os.ReadFile("key_identity.go")
	if keyReadErr != nil {
		test.Fatal("read key identity owner", keyReadErr)
	}
	keyIdentityText := string(keyIdentitySource)
	if strings.Contains(keyIdentityText, "digest") || strings.Contains(keyIdentityText, "hint") {
		test.Fatal("key identity resolution must not read credential-derived columns")
	}
	if !strings.Contains(keyIdentityText, "loadKeyAccess(") || !strings.Contains(keyIdentityText, "keyAvailabilityState(") {
		test.Fatal("key_identity.go must reuse the shared key lifecycle predicate")
	}
	for _, name := range []string{"ledger_export.go", "usage_report.go"} {
		source, readErr := os.ReadFile(name)
		if readErr != nil {
			test.Fatal("read ledger owner", name, readErr)
		}
		if strings.Contains(string(source), "keyAvailabilityState") || strings.Contains(string(source), "loadKeyAccess") {
			test.Fatal("usage report must delegate key lifecycle classification to key_identity.go", name)
		}
	}
	// Request start delegates the identity decision to model_identity.go and
	// keeps only the pure INSERT in the persistence owner. The INSERT must carry
	// the resolved snapshot as parameters: embedding a models lookup in the
	// statement would couple request storage to the configuration schema.
	store, err := os.ReadFile("store.go")
	if err != nil {
		test.Fatal("read store", err)
	}
	storeText := string(store)
	if !strings.Contains(storeText, "store.startRequest(ctx, record)") {
		test.Fatal("Store.Start must delegate the identity snapshot decision to model_identity.go")
	}
	if !strings.Contains(storeText, "func (store *Store) insertRequestStart(") || !strings.Contains(storeText, "INSERT INTO requests") {
		test.Fatal("the persistence owner must hold the request-start INSERT")
	}
	insertStart := strings.Index(storeText, "func (store *Store) insertRequestStart(")
	if insertStart < 0 {
		test.Fatal("request-start INSERT seam not found")
	}
	insertEnd := strings.Index(storeText[insertStart:], "\nfunc ")
	if insertEnd < 0 {
		test.Fatal("request-start INSERT seam end not found")
	}
	insertBody := storeText[insertStart : insertStart+insertEnd]
	if strings.Contains(insertBody, "models") {
		test.Fatal("the request-start INSERT must not read configuration state")
	}
	identity, err := os.ReadFile("model_identity.go")
	if err != nil {
		test.Fatal("read identity owner", err)
	}
	identityText := string(identity)
	for _, marker := range []string{"func modelIdentityForAlias(", "func (store *Store) startRequest(", "func backfillModelIdentity(", "func modelIdentityStates(", "func modelIdentityViewFor("} {
		if !strings.Contains(identityText, marker) {
			test.Fatal("model identity must stay in one owning module", marker)
		}
	}
	// The alias rule is Go resolution reused by both call sites, not SQL text
	// concatenated into two different statements.
	if !strings.Contains(identityText, "QueryRowContext") || strings.Contains(identityText, "aliasExpr") || strings.Contains(identityText, "modelIdentityForAlias(\"?\")") {
		test.Fatal("alias resolution must be one typed Go rule, not shared SQL text")
	}
	schema, err := os.ReadFile("model_identity_schema.go")
	if err != nil {
		test.Fatal("read identity migration", err)
	}
	if !strings.Contains(string(schema), "backfillModelIdentity(transaction)") {
		test.Fatal("the migration must reuse the identity module's backfill rule")
	}
}
