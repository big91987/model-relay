package relay

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

// ledgerMixedTransport is an explicit controlled test upstream for this
// scenario, not a supplier integration. It answers one chat path, routes the
// background-speech paths to the async fixture and delegates everything else to
// the synchronous speech fixture.
type ledgerMixedTransport struct {
	speech *speechUpstream
	async  *speechAsyncUpstream
}

func (transport ledgerMixedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	switch request.URL.Path {
	case "/v1/chat/completions":
		var input struct {
			Stream bool `json:"stream"`
		}
		_ = json.NewDecoder(request.Body).Decode(&input)
		if input.Stream {
			body := "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"controlled\"}}]}\n\n" +
				"data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":4,\"total_tokens\":7}}\n\n" +
				"data: [DONE]\n\n"
			return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body))}, nil
		}
		return speechResponse(200, `{"choices":[{"message":{"role":"assistant","content":"controlled"}}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`), nil
	case "/v1/t2a_async_v2", "/v1/query/t2a_async_query_v2", "/v1/files/retrieve_content":
		return transport.async.RoundTrip(request)
	}
	if request.URL.Host == "cdn.example" {
		return transport.async.RoundTrip(request)
	}
	return transport.speech.RoundTrip(request)
}

// enableLedgerChat configures a second, chat-kind model on the same controlled
// upstream through the shipped admin API and returns its key.
func enableLedgerChat(fixture *speechFixture) string {
	t := fixture.test
	t.Helper()
	model := map[string]any{"alias": "chat", "kind": "chat", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "controlled-chat", "enabled": true, "priority": 0, "weight": 1}}}
	if status, body := fixture.admin.call("POST", "models", model, "ledger-chat-model"); status != 201 {
		t.Fatalf("chat model: %d %v", status, body)
	}
	if status, body := fixture.admin.call("PUT", "models/chat/tenant-grants", map[string]any{"tenants": []string{fixture.tenant}}, "ledger-chat-grant"); status != 200 {
		t.Fatalf("chat grant: %d %v", status, body)
	}
	if status, body := fixture.admin.call("PUT", "models/chat/bounds", map[string]any{"upstream_id": 1, "max_input": 100, "max_output": 100, "evidence": "controlled fixture bound, not supplier validation"}, ""); status != 200 {
		t.Fatalf("chat bounds: %d %v", status, body)
	}
	price := map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_input_rate": 1000000, "cost_output_rate": 2000000, "tenant_input_rate": 1000000, "tenant_output_rate": 1000000}}}
	if status, body := fixture.admin.call("POST", "models/chat/prices", price, "ledger-chat-prices"); status != 201 {
		t.Fatalf("chat prices: %d %v", status, body)
	}
	if status, body := fixture.admin.call("PUT", "tenants/"+fixture.tenant+"/limits", ResourceLimits{TPM: ptrInt64(10000), Budget: ptrInt64(10000), Hard: true}, ""); status != 200 {
		t.Fatalf("chat tenant limits: %d %v", status, body)
	}
	status, key := fixture.admin.call("POST", "tenants/"+fixture.tenant+"/keys", KeyInput{Name: "ledger chat app", Application: "tests", Enabled: true, Models: []string{"chat"}}, "ledger-chat-key")
	if status != 201 {
		t.Fatalf("chat key: %d %v", status, key)
	}
	return key["key"].(string)
}

func chatRequestRecord(fixture *speechFixture, key, content string, stream bool) (int, string) {
	fixture.test.Helper()
	data, _ := json.Marshal(map[string]any{"model": "chat", "messages": []map[string]string{{"role": "user", "content": content}}, "stream": stream})
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/v1/chat/completions", bytes.NewReader(data))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+key)
	recorder := httptest.NewRecorder()
	fixture.server.ServeHTTP(recorder, request)
	return recorder.Code, recorder.Header().Get("X-Request-ID")
}

// ledgerRowsBefore snapshots the request/charge ledger so the scenario can
// prove the read projection never writes or backfills.
func ledgerRowsBefore(test *testing.T, fixture *speechFixture) string {
	test.Helper()
	var requests, admissions, charges, cost, fee int64
	err := fixture.server.Store.DB.QueryRow("SELECT (SELECT count(*) FROM requests),(SELECT count(*) FROM admissions),(SELECT count(*) FROM charge_entries),(SELECT coalesce(sum(cost),0) FROM charge_entries),(SELECT coalesce(sum(fee),0) FROM charge_entries)").Scan(&requests, &admissions, &charges, &cost, &fee)
	if err != nil {
		test.Fatal("ledger snapshot", err)
	}
	return fmt.Sprintf("requests=%d admissions=%d charges=%d cost=%d fee=%d", requests, admissions, charges, cost, fee)
}

func operationString(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
}

// detailChargeAmount sums the detail's charge_entries for one amount column so
// the detail view reconciles with the list aggregate and the CSV column.
func detailChargeAmount(detail map[string]any, field string) string {
	var total int64
	if entries, ok := detail["charge_entries"].([]any); ok {
		for _, raw := range entries {
			entry, _ := raw.(map[string]any)
			total += int64Value(entry[field])
		}
	}
	return strconv.FormatInt(total, 10)
}

func ledgerListRow(test *testing.T, fixture *speechFixture, id string) map[string]any {
	test.Helper()
	status, records := fixture.admin.call("GET", "workspace/requests?tenant="+fixture.tenant+"&page=1&page_size=100", nil, "")
	if status != 200 {
		test.Fatalf("ledger list: %d %v", status, records)
	}
	for _, raw := range records["items"].([]any) {
		row := raw.(map[string]any)
		if row["id"] == id {
			return row
		}
	}
	test.Fatalf("ledger list is missing the exact request %q", id)
	return nil
}

// TestConsoleOperationTypeProjection proves the single read projection labels a
// chat request as a Token request, keeps every speech capability's own type,
// and shows the same operation type, unit, usage and amounts in the list,
// detail and CSV export for the same exact Request ID.
func TestConsoleOperationTypeProjection(test *testing.T) {
	fixture := newSpeechFixture(test)
	asyncUpstream := newSpeechAsyncUpstream()
	fixture.server.client.Transport = ledgerMixedTransport{speech: fixture.upstream, async: asyncUpstream}
	chatKey := enableLedgerChat(fixture)

	status, chatID := chatRequestRecord(fixture, chatKey, "controlled plain chat", false)
	if status != 200 || chatID == "" {
		test.Fatalf("plain chat request: %d %q", status, chatID)
	}
	status, streamID := chatRequestRecord(fixture, chatKey, "controlled stream chat", true)
	if status != 200 || streamID == "" {
		test.Fatalf("stream chat request: %d %q", status, streamID)
	}

	status, synthesized := fixture.synthesize("mixed-sync", map[string]any{"alias": "voice", "voice_id": "male-qn-qingse", "text": "你好世界"})
	if status != 200 {
		test.Fatalf("sync synthesis: %d %v", status, synthesized)
	}
	syncID := synthesized["request_id"].(string)

	if status, body := fixture.admin.call("PUT", "models/voice/speech-async", map[string]any{"enabled": true, "character_limit": 1000, "expected_revision": 0}, "mixed-async-profile"); status != 200 {
		test.Fatalf("async profile: %d %v", status, body)
	}
	asyncUpstream.pushQuery(200, `{"base_resp":{"status_code":0},"status":"Processing"}`)
	asyncUpstream.pushQuery(200, `{"base_resp":{"status_code":0},"status":"Success","file_id":"file-1","trace_id":"query-trace","extra_info":{"usage_characters":7}}`)
	asyncFixture := &speechAsyncFixture{speechFixture: fixture, upstream: asyncUpstream}
	status, submitted := asyncFixture.submit("mixed-async", "你好世界")
	if status != 200 {
		test.Fatalf("async submit: %d %v", status, submitted)
	}
	asyncID := submitted["request_id"].(string)
	asyncFixture.tick()
	asyncFixture.tick()

	fixture.enableClone()
	cloneID, _ := fixture.readyClone("mixed-clone")

	fixture.enableDesign(nil)
	if status, created := fixture.createDesign("mixed-design", designInput()); status != 202 {
		test.Fatalf("design create: %d %v", status, created)
	} else {
		fixture.processDesigns()
	}
	_, designs := fixture.designList()
	designID := ""
	if raw, ok := designs["data"].([]any); ok && len(raw) > 0 {
		designID = raw[0].(map[string]any)["request_id"].(string)
	}
	if designID == "" {
		test.Fatalf("design list did not expose the created request: %v", designs)
	}

	// Two rows that predate this read projection: one historical chat request
	// with no capability row and one anomalous characters row with no speech
	// capability table. Neither may be rewritten or guessed at read time.
	now := fixture.now().UTC().Format("2006-01-02T15:04:05.000000000Z07:00")
	if _, err := fixture.server.Store.DB.Exec("INSERT INTO requests(id,time,key_id,alias,model,stream,revision,state,error_code,usage_unit,total_tokens) VALUES('hist-chat-ledger',?,?,'voice','controlled',0,1,'success','','tokens',11)", now, fixture.keyID); err != nil {
		test.Fatal("historical chat row", err)
	}
	if _, err := fixture.server.Store.DB.Exec("INSERT INTO requests(id,time,key_id,alias,model,stream,revision,state,error_code,usage_unit,usage_characters) VALUES('hist-char-orphan',?,?,'voice','controlled',0,1,'success','','characters',4)", now, fixture.keyID); err != nil {
		test.Fatal("orphan characters row", err)
	}
	for _, id := range []string{"hist-chat-ledger", "hist-char-orphan"} {
		if _, err := fixture.server.Store.DB.Exec("INSERT INTO admissions(request_id,tenant_id,key_id,period,minute,accepted,running,tokens_reserved,fee_reserved,pending,revision) VALUES(?,?,?,'2026-12','2026-12-03T12:00',?,0,0,0,0,1)", id, fixture.tenant, fixture.keyID, now); err != nil {
			test.Fatalf("historical admission %s: %v", id, err)
		}
	}

	before := ledgerRowsBefore(test, fixture)

	type expectation struct {
		id          string
		operation   string
		unit        string
		voiceSource string
	}
	expectations := []expectation{
		{chatID, "token_request", "tokens", ""},
		{streamID, "token_request", "tokens", ""},
		{syncID, "speech_synthesis", "characters", ""},
		{asyncID, "speech_async_synthesis", "characters", ""},
		{cloneID, "speech_clone_create", "characters", "cloned"},
		{designID, "speech_design_create", "characters", "designed"},
		{"hist-chat-ledger", "token_request", "tokens", ""},
		{"hist-char-orphan", "", "characters", ""},
	}
	for _, expected := range expectations {
		listRow := ledgerListRow(test, fixture, expected.id)
		status, detail := fixture.admin.call("GET", "workspace/requests/"+expected.id+"?tenant="+fixture.tenant, nil, "")
		if status != 200 {
			test.Fatalf("detail %s: %d %v", expected.id, status, detail)
		}
		status, exported := fixture.admin.raw("GET", "workspace/requests/export?tenant="+fixture.tenant+"&request_id="+expected.id)
		if status != 200 {
			test.Fatalf("export %s: %d %s", expected.id, status, exported)
		}
		records, err := csv.NewReader(strings.NewReader(exported)).ReadAll()
		if err != nil || len(records) != 2 {
			test.Fatalf("export rows %s: %v %v", expected.id, err, records)
		}
		header := records[0]
		if header[len(header)-1] != "fee_status" {
			test.Fatalf("fee_status must stay last for %s: %v", expected.id, header)
		}
		cell := map[string]string{}
		for index, name := range header {
			cell[name] = records[1][index]
		}
		// Same operation type in all three views, and empty when the row has no
		// durable non-speech classification.
		for _, view := range []struct {
			name  string
			value string
		}{
			{"list", operationString(listRow["operation_type"])},
			{"detail", operationString(detail["operation_type"])},
			{"export", cell["operation_type"]},
		} {
			if view.value != expected.operation {
				test.Fatalf("%s operation_type %s: %q want %q", view.name, expected.id, view.value, expected.operation)
			}
		}
		if operationString(detail["usage_unit"]) != expected.unit || cell["usage_unit"] != expected.unit {
			test.Fatalf("usage unit %s: detail=%v export=%q", expected.id, detail["usage_unit"], cell["usage_unit"])
		}
		if expected.voiceSource != "" {
			if detail["voice_source"] != expected.voiceSource || listRow["voice_source"] != expected.voiceSource {
				test.Fatalf("voice source %s: detail=%v list=%v", expected.id, detail["voice_source"], listRow["voice_source"])
			}
		}
		// The chat projection never carries speech-only facts.
		if expected.unit == "tokens" {
			for _, field := range []string{"voice_id", "voice_source", "audio_state", "speech_params"} {
				if detail[field] != nil || listRow[field] != nil {
					test.Fatalf("token row %s carries %s", expected.id, field)
				}
			}
			if detail["confirmed_characters"] != nil || listRow["confirmed_characters"] != nil {
				test.Fatalf("token row %s must not report confirmed characters", expected.id)
			}
		}
		// The list and export publish the ledger aggregates directly; the detail
		// exposes the same amounts as its charge entries, so the three views
		// still reconcile to the same cost and fee.
		for _, field := range []string{"cost_micro_usd", "fee_micro_usd"} {
			if operationString(listRow[field]) != cell[field] {
				test.Fatalf("%s mismatch %s: list=%v export=%q", expected.id, field, listRow[field], cell[field])
			}
			if amount := detailChargeAmount(detail, strings.TrimSuffix(field, "_micro_usd")); amount != cell[field] {
				test.Fatalf("%s mismatch %s: detail entries=%q export=%q", expected.id, field, amount, cell[field])
			}
		}
		if operationString(detail["pending"]) != cell["pending"] || operationString(detail["fee_reserved"]) != cell["fee_reserved"] {
			test.Fatalf("%s pending/reserved mismatch: detail=%v/%v export=%q/%q", expected.id, detail["pending"], detail["fee_reserved"], cell["pending"], cell["fee_reserved"])
		}
		if cell["fee_status"] == "" {
			test.Fatalf("%s export must classify fee_status", expected.id)
		}
	}

	// The confirmed character rule stays per capability: chat has no character
	// column, sync and async report the provider-receipt totals.
	if row := ledgerListRow(test, fixture, syncID); row["confirmed_characters"] != float64(5) {
		test.Fatalf("sync confirmed characters: %v", row["confirmed_characters"])
	}
	if row := ledgerListRow(test, fixture, asyncID); row["confirmed_characters"] != float64(7) {
		test.Fatalf("async confirmed characters: %v", row["confirmed_characters"])
	}
	if row := ledgerListRow(test, fixture, "hist-char-orphan"); row["confirmed_characters"] != float64(0) {
		test.Fatalf("characters row keeps the confirmed default: %v", row["confirmed_characters"])
	}

	// Reading the three views must not add, remove or rewrite a ledger row.
	if after := ledgerRowsBefore(test, fixture); after != before {
		test.Fatalf("read projection changed the ledger: before=%s after=%s", before, after)
	}
}
