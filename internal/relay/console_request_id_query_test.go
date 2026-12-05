package relay

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestConsoleRequestIDQueryInProcess(test *testing.T)  { requestIDQueryScenario(test, false) }
func TestConsoleRequestIDQueryActualHTTP(test *testing.T) { requestIDQueryScenario(test, true) }

// controlledRequestUpstream is an isolated controlled test upstream (not a real
// supplier) that programmatically produces every record shape the exact Request
// ID query contract must cover: plain success, SSE success, temporary upstream
// failures with failover (multi attempt) and a persistent rejection that ends
// the request as a final failure.
func controlledRequestUpstream(fixture *governedFixture) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var input struct {
			Stream   bool `json:"stream"`
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if json.NewDecoder(request.Body).Decode(&input) != nil {
			writer.WriteHeader(400)
			return
		}
		content := ""
		if len(input.Messages) > 0 {
			content = input.Messages[0].Content
		}
		writer.Header().Set("Content-Type", "application/json")
		if strings.Contains(content, "controlled final failure") {
			writer.WriteHeader(500)
			fmt.Fprint(writer, `{"error":{"code":"controlled_final_rejection"}}`)
			return
		}
		if strings.Contains(content, "controlled failover") && !strings.Contains(request.URL.Path, "/third/") {
			writer.WriteHeader(500)
			fmt.Fprint(writer, `{"error":{"code":"controlled_temporary"},"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
			return
		}
		if input.Stream {
			writer.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(writer, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"controlled\"}}]}\n\n")
			writer.(http.Flusher).Flush()
			fmt.Fprint(writer, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":4,\"total_tokens\":7}}\n\ndata: [DONE]\n\n")
			return
		}
		fmt.Fprint(writer, `{"choices":[{"message":{"role":"assistant","content":"controlled"}}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
	})
}

func requestQueryMember(test *testing.T, fixture *governedFixture, admin *consoleClient, role, suffix string) (*consoleClient, string) {
	test.Helper()
	account := role + "-" + suffix + "-query@controlled.example"
	status, invitation := admin.call("POST", "tenants/"+fixture.tenant+"/invitations", map[string]any{"account": account, "role": role}, "")
	if status != 201 {
		test.Fatal("query invitation", role, status)
	}
	person := &consoleClient{test: test, server: fixture.server}
	if status, _ = person.call("POST", "invitations/accept", map[string]any{"token": invitation["acceptance_token"], "password": "controlled-query-password"}, ""); status != 200 {
		test.Fatal("query acceptance", role, status)
	}
	if status, _ = person.call("POST", "login", map[string]any{"account": account, "password": "controlled-query-password"}, ""); status != 200 {
		test.Fatal("query login", role, status)
	}
	status, identity := person.call("GET", "identity", nil, "")
	if status != 200 {
		test.Fatal("query identity", status)
	}
	return person, identity["id"].(string)
}

// requestIDQueryScenario re-proves on the current tree that the log list is an
// exact equality query on the full request ID, that detail is the same record
// under the same permission scope, and that pasted whitespace never turns a
// valid query into a silent zero-row result.
func requestIDQueryScenario(test *testing.T, actual bool) {
	test.Parallel()
	fixture := governedInstallationWithHandler(test, actual, controlledRequestUpstream)
	admin := &fixture.admin
	// The controlled clock pins every generated request to known instants,
	// giving the time-window assertions an exact boundary on both sides. The
	// routing cooldown reads the same clock so temporary failures cool for a
	// known interval that the scenario can explicitly let lapse.
	fixture.server.latencyClock = func() time.Time { return time.Unix(0, fixture.clock.Load()) }
	started := time.Unix(0, fixture.clock.Load())
	scope := "tenant=" + fixture.tenant
	advance := func(seconds int) {
		fixture.clock.Store(time.Unix(0, fixture.clock.Load()).Add(time.Duration(seconds) * time.Second).UnixNano())
		if err := fixture.store.advanceClock(); err != nil {
			test.Fatal("controlled clock advance", err)
		}
	}
	generate := func(content string, stream bool, operation string) (int, string) {
		return fixture.generate(map[string]any{"model": "governed", "messages": []map[string]string{{"role": "user", "content": content}}, "stream": stream}, operation)
	}
	status, plainID := generate("controlled plain input", false, "query-plain")
	if status != 200 {
		test.Fatal("plain generation", status)
	}
	status, streamID := generate("controlled stream input", true, "query-stream")
	if status != 200 {
		test.Fatal("stream generation", status)
	}
	status, failoverID := generate("controlled failover input", false, "query-failover")
	if status != 200 {
		test.Fatal("failover generation", status)
	}
	// The failover temporarily cooled its first two upstreams; let the cooldown
	// lapse so the total-failure record starts from fresh deterministic routing.
	advance(31)
	status, failedID := generate("controlled final failure input", false, "query-failed")
	if status != 502 {
		test.Fatal("final failure generation", status)
	}
	ids := map[string]bool{plainID: true, streamID: true, failoverID: true, failedID: true}
	if len(ids) != 4 || plainID == "" || streamID == "" || failoverID == "" || failedID == "" {
		test.Fatal("controlled records must have distinct request ids", len(ids))
	}

	// AC-1 + G1: the full ID hits exactly one row and its detail; a prefix, a
	// middle substring and a padded-but-unknown ID must return nothing at all.
	list := func(query string) (int, map[string]any) {
		return admin.call("GET", "workspace/requests?"+query, nil, "")
	}
	status, records := list(scope + "&request_id=" + plainID)
	if status != 200 || records["total"] != float64(1) || len(records["items"].([]any)) != 1 || records["items"].([]any)[0].(map[string]any)["id"] != plainID {
		test.Fatal("exact full ID list", status, records["total"])
	}
	status, detail := admin.call("GET", "workspace/requests/"+plainID+"?"+scope, nil, "")
	if status != 200 || detail["id"] != plainID {
		test.Fatal("exact full ID detail", status)
	}
	prefix := plainID[:11]
	if status, records = list(scope + "&request_id=" + prefix); status != 200 || records["total"] != float64(0) || len(records["items"].([]any)) != 0 {
		test.Fatal("prefix must not fuzz-match", status, records["total"])
	}
	if status, _ = admin.call("GET", "workspace/requests/"+prefix+"?"+scope, nil, ""); status != 404 {
		test.Fatal("prefix detail must be a plain miss", status)
	}
	if status, records = list(scope + "&request_id=" + plainID[4:15]); status != 200 || records["total"] != float64(0) {
		test.Fatal("substring must not fuzz-match", status, records["total"])
	}

	// AC-4 + G5: success, SSE, multi attempt and final failure each answer
	// their own full ID only, with attempts, stream flag and final state
	// reported faithfully and never mixed across requests.
	for _, expected := range []struct {
		id        string
		state     string
		errorCode string
		attempts  int
		stream    float64
	}{
		{plainID, "success", "", 1, 0},
		{streamID, "success", "", 1, 1},
		{failoverID, "success", "", 3, 0},
		{failedID, "upstream_failed", "upstream_attempts_exhausted", 3, 0},
	} {
		status, records = list(scope + "&request_id=" + expected.id)
		if status != 200 || records["total"] != float64(1) || records["items"].([]any)[0].(map[string]any)["id"] != expected.id {
			test.Fatal("per-ID list boundary", expected.id, status, records["total"])
		}
		status, detail = admin.call("GET", "workspace/requests/"+expected.id+"?"+scope, nil, "")
		if status != 200 || detail["id"] != expected.id || detail["state"] != expected.state || detail["error_code"] != expected.errorCode || detail["stream"] != expected.stream {
			test.Fatal("per-ID detail shape", expected.id, status, detail["state"], detail["error_code"], detail["stream"])
		}
		// A gateway chat request is a Token request in the shared projection: it
		// must never claim a speech operation and must not carry speech fields.
		if detail["operation_type"] != "token_request" || detail["usage_unit"] != "tokens" {
			test.Fatal("chat operation type", expected.id, detail["operation_type"], detail["usage_unit"])
		}
		listed := records["items"].([]any)[0].(map[string]any)
		if listed["operation_type"] != "token_request" || listed["usage_unit"] != "tokens" || listed["confirmed_characters"] != nil {
			test.Fatal("chat list operation projection", expected.id, listed["operation_type"], listed["usage_unit"], listed["confirmed_characters"])
		}
		for _, field := range []string{"voice_id", "voice_source", "audio_state", "speech_params"} {
			if detail[field] != nil {
				test.Fatal("chat detail must not carry a speech field", expected.id, field, detail[field])
			}
		}
		attempts := detail["attempts"].([]any)
		if len(attempts) != expected.attempts {
			test.Fatal("attempt count", expected.id, len(attempts), expected.attempts)
		}
		for index, item := range attempts {
			attempt := item.(map[string]any)
			if attempt["ordinal"] != float64(index+1) || attempt["upstream_id"] != float64(index+1) {
				test.Fatal("attempts stay contiguous on routed order", expected.id, index, attempt["ordinal"], attempt["upstream_id"])
			}
			expectedAttemptState := "upstream_failed"
			if index == expected.attempts-1 && expected.state == "success" {
				expectedAttemptState = "success"
			}
			if attempt["state"] != expectedAttemptState {
				test.Fatal("attempt state", expected.id, index, attempt["state"])
			}
		}
	}

	// AC-3 + G4: one scope, one verdict — the neighbor tenant's request is
	// invisible both as a filtered list row and as a detail for every principal
	// scoped to the first tenant.
	status, neighbor := admin.call("POST", "tenants", map[string]any{"name": "Query neighbor tenant"}, "")
	if status != 201 {
		test.Fatal("neighbor tenant", status)
	}
	neighborTenant := neighbor["id"].(string)
	if status, _ = admin.call("PUT", "models/governed/tenant-grants", map[string]any{"tenants": []string{fixture.tenant, neighborTenant}}, ""); status != 200 {
		test.Fatal("neighbor grant", status)
	}
	if status, _ = admin.call("PUT", "tenants/"+neighborTenant+"/limits", ResourceLimits{TPM: ptrInt64(100000), Budget: ptrInt64(1000000), Hard: true}, ""); status != 200 {
		test.Fatal("neighbor limits", status)
	}
	status, neighborKey := admin.call("POST", "tenants/"+neighborTenant+"/keys", KeyInput{Name: "neighbor app", Application: "query-isolation", Enabled: true, Models: []string{"governed"}}, "query-neighbor-key")
	if status != 201 {
		test.Fatal("neighbor key", status)
	}
	operatorKey := fixture.key
	fixture.key = neighborKey["key"].(string)
	// The total failure cooled every upstream again; let it lapse so the
	// neighbor tenant's request dispatches normally in its own scope.
	advance(31)
	status, neighborID := generate("controlled neighbor input", false, "query-neighbor")
	if status != 200 {
		test.Fatal("neighbor generation", status)
	}
	fixture.key = operatorKey
	if status, records = list(scope + "&request_id=" + neighborID); status != 200 || records["total"] != float64(0) {
		test.Fatal("cross tenant list miss", status, records["total"])
	}
	if status, _ = admin.call("GET", "workspace/requests/"+neighborID+"?"+scope, nil, ""); status != 404 {
		test.Fatal("cross tenant detail miss", status)
	}
	tenantAdmin, _ := requestQueryMember(test, fixture, admin, "administrator", "tenant")
	assignedDeveloper, assignedID := requestQueryMember(test, fixture, admin, "developer", "assigned")
	unassignedDeveloper, _ := requestQueryMember(test, fixture, admin, "developer", "unassigned")
	keyInput := KeyInput{Name: "governed app", Application: "tests", Models: []string{"governed"}, Enabled: true, Diagnostics: []string{assignedID}, Revision: 1}
	if status, _ = admin.call("PATCH", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID, keyInput, "query-assign"); status != 200 {
		test.Fatal("diagnostic assignment", status)
	}
	for _, person := range []struct {
		name   string
		client *consoleClient
		id     string
		want   int
	}{
		{"tenant admin own", tenantAdmin, plainID, 1},
		{"tenant admin foreign", tenantAdmin, neighborID, 0},
		{"assigned developer own", assignedDeveloper, plainID, 1},
		{"assigned developer foreign", assignedDeveloper, neighborID, 0},
		{"unassigned developer", unassignedDeveloper, plainID, 0},
	} {
		// Every scoped case must go through that person's own session; reusing
		// the platform-admin helper here would prove nothing about scoping.
		status, records = person.client.call("GET", "workspace/requests?"+scope+"&request_id="+person.id, nil, "")
		if status != 200 || records["total"] != float64(person.want) {
			test.Fatal("scoped exact list", person.name, status, records["total"])
		}
		wantDetail := 404
		if person.want == 1 {
			wantDetail = 200
		}
		if status, detail = person.client.call("GET", "workspace/requests/"+person.id+"?"+scope, nil, ""); status != wantDetail {
			test.Fatal("scoped exact detail", person.name, status, wantDetail)
		}
	}

	// AC-5 + G6: the ID filter ANDs with the time window and the other filters.
	inside := started.Format(time.RFC3339)
	after := started.Add(time.Second).Format(time.RFC3339)
	around := started.Add(-time.Second).Format(time.RFC3339)
	for _, window := range []struct {
		query string
		total float64
	}{
		{"&request_id=" + plainID + "&from=" + url.QueryEscape(after), 0},
		{"&request_id=" + plainID + "&from=" + url.QueryEscape(inside), 1},
		{"&request_id=" + plainID + "&to=" + url.QueryEscape(around), 0},
		{"&request_id=" + plainID + "&to=" + url.QueryEscape(inside), 1},
		{"&request_id=" + plainID + "&state=success", 1},
		{"&request_id=" + plainID + "&state=upstream_failed", 0},
		{"&request_id=" + plainID + "&model=governed", 1},
		{"&request_id=" + plainID + "&model=unrelated-alias", 0},
	} {
		status, records = list(scope + window.query)
		if status != 200 || records["total"] != window.total {
			test.Fatal("ID AND time/state/model window", window.query, status, records["total"])
		}
	}

	// AC-2 + G2 (server side): pasted whitespace around a valid ID or an RFC3339
	// time must not change the verdict; whitespace-only filters mean "not
	// filled in"; an invalid time stays a readable 400.
	status, unfiltered := list(scope)
	if status != 200 || unfiltered["total"] != float64(4) {
		test.Fatal("unfiltered tenant scope", status, unfiltered["total"])
	}
	status, records = list(scope + "&request_id=" + url.QueryEscape("   "))
	if status != 200 || records["total"] != unfiltered["total"] {
		test.Fatal("whitespace-only filter must mean not filled in", status, records["total"])
	}
	status, records = list(scope + "&request_id=" + url.QueryEscape(" "+plainID+" "))
	if status != 200 || records["total"] != float64(1) || records["items"].([]any)[0].(map[string]any)["id"] != plainID {
		test.Fatal("padded full ID hits after trim", status, records["total"])
	}
	status, records = list(scope + "&request_id=" + url.QueryEscape(" missing-request-id "))
	if status != 200 || records["total"] != float64(0) {
		test.Fatal("padded unknown ID stays a miss", status, records["total"])
	}
	status, invalid := admin.call("GET", "workspace/requests?"+scope+"&request_id="+plainID+"&from=not-a-time", nil, "")
	if status != 400 || invalid["error"].(map[string]any)["code"] != "invalid_time_filter" {
		test.Fatal("invalid time filter stays readable", status, invalid["error"])
	}
	status, records = list(scope + "&request_id=" + plainID + "&from=" + url.QueryEscape(" "+inside+" "))
	if status != 200 || records["total"] != float64(1) {
		test.Fatal("padded valid time window", status, records["total"])
	}

	// AC-6: the usage analysis and the CSV export share this exact-match
	// semantic, padded input included.
	for _, query := range []string{"&request_id=" + plainID, "&request_id=" + url.QueryEscape(" "+plainID+" ")} {
		status, usage := admin.call("GET", "workspace/usage?"+scope+query, nil, "")
		if status != 200 || len(usage["items"].([]any)) != 1 {
			test.Fatal("usage analysis by exact ID", status, len(usage["items"].([]any)))
		}
		row := usage["items"].([]any)[0].(map[string]any)
		if row["alias"] != "governed" || row["requests"] != float64(1) || row["confirmed_input_tokens"] != float64(3) || row["confirmed_output_tokens"] != float64(4) {
			test.Fatal("usage analysis row", row)
		}
	}
	for _, query := range []string{"&request_id=" + plainID, "&request_id=" + url.QueryEscape(" "+plainID+" ")} {
		status, body := admin.raw("GET", "workspace/requests/export?"+scope+query)
		rows, csvErr := csv.NewReader(strings.NewReader(body)).ReadAll()
		if status != 200 || csvErr != nil || len(rows) != 2 || rows[1][0] != plainID {
			test.Fatal("export by exact ID", status, csvErr, len(rows))
		}
		header := rows[0]
		if header[len(header)-1] != "fee_status" {
			test.Fatal("fee_status must stay the final export column", header[len(header)-1])
		}
		operationColumn := -1
		for index, name := range header {
			if name == "operation_type" {
				operationColumn = index
			}
		}
		if operationColumn < 0 || rows[1][operationColumn] != "token_request" {
			test.Fatal("export chat operation type", operationColumn, rows[1][operationColumn])
		}
	}
}

// TestConsoleRequestIDQueryAtScale re-proves the exact Request ID contract on
// an install whose request history is at the ten-thousand-row size the growth
// issue describes. The rows are synthetic evaluation data written straight into
// the isolated fixture database; every assertion still runs through the formal
// management API (in-process and real HTTP), not a direct table read.
func TestConsoleRequestIDQueryAtScale(test *testing.T) {
	test.Parallel()
	for _, mode := range []struct {
		name   string
		actual bool
	}{{"inprocess", false}, {"actual_http", true}} {
		test.Run(mode.name, func(test *testing.T) {
			requestIDScaleScenario(test, mode.actual)
		})
	}
}

func requestIDScaleScenario(test *testing.T, actual bool) {
	fixture := governedInstallationWithHandler(test, actual, controlledRequestUpstream)
	admin := &fixture.admin
	scope := "tenant=" + fixture.tenant
	const neighborRequests = 4000
	const ownRequests = 6000
	status, neighbor := admin.call("POST", "tenants", map[string]any{"name": "Scale neighbor tenant"}, "")
	if status != 201 {
		test.Fatal("scale neighbor tenant", status)
	}
	neighborTenant := neighbor["id"].(string)
	if status, _ = admin.call("PUT", "models/governed/tenant-grants", map[string]any{"tenants": []string{fixture.tenant, neighborTenant}}, ""); status != 200 {
		test.Fatal("scale neighbor grant", status)
	}
	status, neighborKey := admin.call("POST", "tenants/"+neighborTenant+"/keys", KeyInput{Name: "scale neighbor", Application: "scale-isolation", Enabled: true, Models: []string{"governed"}}, "scale-neighbor-key")
	if status != 201 {
		test.Fatal("scale neighbor key", status)
	}
	neighborKeyID := neighborKey["id"].(string)
	base := time.Unix(0, fixture.clock.Load()).Add(-time.Duration(ownRequests+neighborRequests) * time.Second)
	transaction, err := fixture.store.DB.Begin()
	if err != nil {
		test.Fatal("scale seed transaction", err)
	}
	defer transaction.Rollback()
	request, err := transaction.Prepare("INSERT INTO requests(id,time,key_id,alias,model,stream,state,error_code,evidence_version,config_revision,model_revision,attempts_complete) VALUES(?,?,?,?,?,0,?, '',1,1,1,1)")
	if err != nil {
		test.Fatal("scale request prepare", err)
	}
	defer request.Close()
	admission, err := transaction.Prepare("INSERT INTO admissions(request_id,tenant_id,key_id,period,minute,accepted,running,tokens_reserved,fee_reserved,pending,revision) VALUES(?,?,?,?,?,?,0,0,0,0,1)")
	if err != nil {
		test.Fatal("scale admission prepare", err)
	}
	defer admission.Close()
	price, err := transaction.Prepare("INSERT INTO request_prices(request_id,upstream_id,price_id,cost_input,cost_output,tenant_input,tenant_output,max_input,max_output) VALUES(?,1,'scale-price',1000000,1000000,2000000,2000000,100,100)")
	if err != nil {
		test.Fatal("scale price prepare", err)
	}
	defer price.Close()
	charge, err := transaction.Prepare("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters) VALUES(?,?,1,0,?,3,4,7,14,'controlled','controlled synthetic scale history',0)")
	if err != nil {
		test.Fatal("scale charge prepare", err)
	}
	defer charge.Close()
	firstOwn, firstNeighbor := "", ""
	total := ownRequests + neighborRequests
	for index := 0; index < total; index++ {
		tenantID, keyID, prefix := fixture.tenant, fixture.keyID, "scale-own"
		if index%5 < 2 {
			tenantID, keyID, prefix = neighborTenant, neighborKeyID, "scale-neighbor"
		}
		id := fmt.Sprintf("%s-%06d", prefix, index)
		if firstOwn == "" && prefix == "scale-own" {
			firstOwn = id
		}
		if firstNeighbor == "" && prefix == "scale-neighbor" {
			firstNeighbor = id
		}
		at := base.Add(time.Duration(index) * time.Second)
		stamp := at.Format(time.RFC3339Nano)
		period, minute := at.Format("2006-01"), at.Format("2006-01-02T15:04")
		state := "success"
		if index%13 == 0 {
			state = "upstream_failed"
		}
		if _, err := request.Exec(id, stamp, keyID, "governed", "governed", state); err != nil {
			test.Fatalf("scale request seed: %v", err)
		}
		if _, err := admission.Exec(id, tenantID, keyID, period, minute, stamp); err != nil {
			test.Fatalf("scale admission seed: %v", err)
		}
		if _, err := price.Exec(id); err != nil {
			test.Fatalf("scale price seed: %v", err)
		}
		if state == "success" {
			if _, err := charge.Exec("scale-charge-"+id, id, period); err != nil {
				test.Fatalf("scale charge seed: %v", err)
			}
		}
	}
	if err := transaction.Commit(); err != nil {
		test.Fatal("scale seed commit", err)
	}
	list := func(query string) (int, map[string]any) {
		return admin.call("GET", "workspace/requests?"+query, nil, "")
	}
	status, records := list(scope + "&request_id=" + firstOwn)
	if status != 200 || records["total"] != float64(1) || len(records["items"].([]any)) != 1 || records["items"].([]any)[0].(map[string]any)["id"] != firstOwn {
		test.Fatal("scale exact full ID", status, records["total"])
	}
	status, detail := admin.call("GET", "workspace/requests/"+firstOwn+"?"+scope, nil, "")
	if status != 200 || detail["id"] != firstOwn || detail["state"] != "success" {
		test.Fatal("scale exact detail", status)
	}
	status, records = list(scope + "&request_id=" + firstOwn[:12])
	if status != 200 || records["total"] != float64(0) {
		test.Fatal("scale prefix must not fuzz-match", status, records["total"])
	}
	status, records = list(scope + "&request_id=" + firstOwn[4:16])
	if status != 200 || records["total"] != float64(0) {
		test.Fatal("scale substring must not fuzz-match", status, records["total"])
	}
	status, records = list(scope + "&request_id=" + url.QueryEscape("  "+firstOwn+"  "))
	if status != 200 || records["total"] != float64(1) {
		test.Fatal("scale padded full ID", status, records["total"])
	}
	status, records = list(scope + "&request_id=" + url.QueryEscape(" unknown-scale-id "))
	if status != 200 || records["total"] != float64(0) {
		test.Fatal("scale padded unknown ID", status, records["total"])
	}
	status, records = list(scope + "&request_id=" + firstNeighbor)
	if status != 200 || records["total"] != float64(0) {
		test.Fatal("scale cross-tenant list miss", status, records["total"])
	}
	if status, _ = admin.call("GET", "workspace/requests/"+firstNeighbor+"?"+scope, nil, ""); status != 404 {
		test.Fatal("scale cross-tenant detail miss", status)
	}
	// The tenant's own administrator sees the same one record only inside their
	// tenant scope and nothing from the neighbor.
	tenantAdmin, _ := requestQueryMember(test, fixture, admin, "administrator", "scale")
	status, records = tenantAdmin.call("GET", "workspace/requests?"+scope+"&request_id="+firstOwn, nil, "")
	if status != 200 || records["total"] != float64(1) {
		test.Fatal("scale scoped own list", status, records["total"])
	}
	status, records = tenantAdmin.call("GET", "workspace/requests?"+scope+"&request_id="+firstNeighbor, nil, "")
	if status != 200 || records["total"] != float64(0) {
		test.Fatal("scale scoped foreign list", status, records["total"])
	}
	for _, window := range []struct {
		query string
		total float64
	}{
		{"&request_id=" + firstOwn + "&state=success", 1},
		{"&request_id=" + firstOwn + "&state=upstream_failed", 0},
		{"&request_id=" + firstOwn + "&model=governed", 1},
		{"&request_id=" + firstOwn + "&model=unrelated-scale-alias", 0},
	} {
		status, records = list(scope + window.query)
		if status != 200 || records["total"] != window.total {
			test.Fatal("scale AND filters", window.query, status, records["total"])
		}
	}
}
