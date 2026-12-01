package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// embeddingsFixture reuses the governed installation (tenant, limits, prices,
// bounds, chat alias) and adds a kind=embeddings alias on the same three
// controlled upstreams plus a key granted for both capabilities.
type embeddingsFixture struct {
	*governedFixture
	embeddingsKey   string
	embeddingsKeyID string
}

func embeddingsInstallation(test *testing.T, actual bool, upstream func(fixture *embeddingsFixture) http.Handler) *embeddingsFixture {
	test.Helper()
	value := &embeddingsFixture{}
	governedInstallationWithHandler(test, actual, func(base *governedFixture) http.Handler {
		value.governedFixture = base
		inner := upstream(value)
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			base.hits.Add(1)
			if base.block != nil {
				select {
				case base.entered <- struct{}{}:
				default:
				}
				select {
				case <-base.block:
				case <-request.Context().Done():
					return
				}
			}
			inner.ServeHTTP(writer, request)
		})
	})
	candidates := []map[string]any{}
	prices := []map[string]any{}
	for index := 1; index <= 3; index++ {
		candidates = append(candidates, map[string]any{"upstream_id": index, "remote_model": "vector-remote", "enabled": true, "priority": 3 - index, "weight": 1})
		prices = append(prices, map[string]any{"upstream_id": index, "cost_input_rate": (index + 1) * 1000000, "cost_output_rate": (index + 1) * 1000000, "tenant_input_rate": 1000000, "tenant_output_rate": 1000000})
	}
	if status, _ := value.admin.call("POST", "models", map[string]any{"alias": "vector", "kind": "embeddings", "enabled": true, "candidates": candidates}, ""); status != 201 {
		test.Fatal("embeddings model", status)
	}
	if status, _ := value.admin.call("PUT", "models/vector/tenant-grants", map[string]any{"tenants": []string{value.tenant}}, ""); status != 200 {
		test.Fatal("embeddings tenant grant", status)
	}
	for index := 1; index <= 3; index++ {
		if status, _ := value.admin.call("PUT", "models/vector/bounds", map[string]any{"upstream_id": index, "max_input": 40, "max_output": 8, "evidence": "controlled embeddings cap only; not supplier billing proof"}, ""); status != 200 {
			test.Fatal("embeddings bound", status)
		}
	}
	if status, _ := value.admin.call("POST", "models/vector/prices", map[string]any{"prices": prices}, "embeddings-prices"); status != 201 {
		test.Fatal("embeddings price", status)
	}
	status, issued := value.admin.call("POST", "tenants/"+value.tenant+"/keys", KeyInput{Name: "vector app", Application: "embeddings tests", Enabled: true, Models: []string{"governed", "vector"}}, "embeddings-key")
	if status != 201 {
		test.Fatal("embeddings key", status)
	}
	value.embeddingsKey = issued["key"].(string)
	value.embeddingsKeyID = issued["id"].(string)
	return value
}

// vectorUpstream is a switchable controlled embeddings upstream. The success
// modes answer with one entry per input; the violation modes intentionally
// break the endpoint contract so the gateway must diagnose them. Non-embeddings
// paths get a valid chat answer so shared-fixture chat calls keep working.
func vectorUpstream(test *testing.T, mode func() int64, fragment func(count int) string) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if !strings.HasSuffix(request.URL.Path, "/embeddings") {
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprint(writer, `{"choices":[{"message":{"role":"assistant","content":"controlled chat answer"}}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
			return
		}
		var input struct {
			Model string          `json:"model"`
			Input json.RawMessage `json:"input"`
		}
		if err := json.NewDecoder(request.Body).Decode(&input); err != nil {
			test.Error("controlled embeddings payload decoding")
			writer.WriteHeader(400)
			return
		}
		texts := []string{}
		if err := json.Unmarshal(input.Input, &texts); err != nil {
			var single string
			if err = json.Unmarshal(input.Input, &single); err != nil {
				test.Error("controlled embeddings input shape")
				writer.WriteHeader(400)
				return
			}
			texts = []string{single}
		}
		if input.Model != "vector-remote" {
			test.Error("embeddings remote mapping missing", input.Model)
		}
		writer.Header().Set("Content-Type", "application/json")
		switch mode() {
		case 3: // count violation
			fmt.Fprint(writer, `{"data":[{"index":0,"embedding":[0.5]}],"usage":{"prompt_tokens":1,"total_tokens":1}}`)
			return
		case 4: // index order violation
			fmt.Fprint(writer, `{"data":[{"index":1,"embedding":[0.5]},{"index":0,"embedding":[0.5]}],"usage":{"prompt_tokens":2,"total_tokens":2}}`)
			return
		case 5: // non-number embedding element
			fmt.Fprint(writer, `{"data":[{"index":0,"embedding":["0.5"]}],"usage":{"prompt_tokens":1,"total_tokens":1}}`)
			return
		case 6: // 200 with an error object
			fmt.Fprint(writer, `{"error":{"message":"controlled provider failure"}}`)
			return
		case 7: // wrong response media type
			writer.Header().Set("Content-Type", "text/html")
			fmt.Fprint(writer, `{"data":[{"index":0,"embedding":[0.5]}]}`)
			return
		case 8: // fractional index
			fmt.Fprint(writer, `{"data":[{"index":0.5,"embedding":[0.5]}],"usage":{"prompt_tokens":1,"total_tokens":1}}`)
			return
		}
		entries := strings.Builder{}
		for index := range texts {
			if index > 0 {
				entries.WriteString(",")
			}
			fmt.Fprintf(&entries, `{"object":"embedding","index":%d,"embedding":[0.25,-1.5,0]}`, index)
		}
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(writer, `{"object":"list","model":"vector-remote","data":[%s]%s}`, entries.String(), fragment(len(texts)))
	}
}

func staticMode(value int64) func() int64 {
	return func() int64 { return value }
}

func knownUsage(count int) string {
	return fmt.Sprintf(`,"usage":{"prompt_tokens":%d,"total_tokens":%d}`, count*7, count*7)
}

func embeddingsBody(input any) map[string]any {
	return map[string]any{"model": "vector", "input": input}
}

func (fixture *embeddingsFixture) gateway(method, path string, body any, operation, key string) (int, []byte, string) {
	fixture.test.Helper()
	var data []byte
	if raw, ok := body.(json.RawMessage); ok {
		data = raw
	} else {
		data, _ = json.Marshal(body)
	}
	request, _ := http.NewRequest(method, fixture.origin+path, bytes.NewReader(data))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Idempotency-Key", operation)
	var response *http.Response
	if fixture.server.Config.Authority == "127.0.0.1:5544" {
		writer := httptest.NewRecorder()
		fixture.server.ServeHTTP(writer, request)
		response = writer.Result()
	} else {
		var err error
		response, err = http.DefaultClient.Do(request)
		if err != nil {
			fixture.test.Fatal("controlled gateway HTTP", err)
		}
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(response.Body)
	if err != nil {
		fixture.test.Fatal("gateway response body", err)
	}
	return response.StatusCode, payload, response.Header.Get("X-Request-ID")
}

func (fixture *embeddingsFixture) embed(body any, operation string) (int, []byte, string) {
	fixture.test.Helper()
	return fixture.gateway("POST", "/v1/embeddings", body, operation, fixture.embeddingsKey)
}

func (fixture *embeddingsFixture) chatCall(body map[string]any, operation, key string) (int, []byte, string) {
	fixture.test.Helper()
	return fixture.gateway("POST", "/v1/chat/completions", body, operation, key)
}

func vectorUpstreamSuccess(count, prompt int) string {
	entries := strings.Builder{}
	for index := 0; index < count; index++ {
		if index > 0 {
			entries.WriteString(",")
		}
		fmt.Fprintf(&entries, `{"object":"embedding","index":%d,"embedding":[0.25,-1.5,0]}`, index)
	}
	return fmt.Sprintf(`{"object":"list","model":"vector-remote","data":[%s],"usage":{"prompt_tokens":%d,"total_tokens":%d}}`, entries.String(), prompt, prompt)
}

func requestDetail(test *testing.T, fixture *governedFixture, id string) map[string]any {
	test.Helper()
	status, detail := fixture.admin.call("GET", "workspace/requests/"+id, nil, "")
	if status != 200 {
		test.Fatal("request detail", status)
	}
	return detail
}

func lastGovernedRecord(test *testing.T, fixture *governedFixture) Record {
	test.Helper()
	status, result := fixture.admin.call("GET", "requests", nil, "")
	var records struct {
		Data []Record
	}
	encoded, _ := json.Marshal(result)
	if status != 200 || json.Unmarshal(encoded, &records) != nil || len(records.Data) == 0 {
		test.Fatal("record missing", status)
	}
	return records.Data[0]
}

func rejectEvidence(test *testing.T, fixture *governedFixture, id, code string) {
	test.Helper()
	detail := requestDetail(test, fixture, id)
	if detail["error_code"] != code || detail["state"] != "rejected" || len(detail["attempts"].([]any)) != 0 {
		test.Fatal("rejected evidence", detail["error_code"], detail["state"], len(detail["attempts"].([]any)))
	}
}

func skipWithoutListener(test *testing.T) bool {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		test.Skipf("local listener unavailable in this sandbox (%v); the fixed connector runs this case on the host", err)
		return true
	}
	listener.Close()
	return false
}

func TestEmbeddingsContractInProcess(test *testing.T) { embeddingsContract(test, false) }
func TestEmbeddingsContractActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsContract(test, true)
}

func embeddingsContract(test *testing.T, actual bool) {
	test.Parallel()
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	status, payload, id := value.embed(embeddingsBody("inspect-sentinel"), "")
	if status != 200 || id == "" || string(payload) != vectorUpstreamSuccess(1, 7) {
		test.Fatal("single embeddings passthrough", status, id == "", string(payload))
	}
	record := lastGovernedRecord(test, value.governedFixture)
	if record.State != "success" || record.Alias != "vector" || record.Model != "vector-remote" || record.Prompt == nil || *record.Prompt != 7 || record.Completion == nil || *record.Completion != 0 || record.Total == nil || *record.Total != 7 {
		test.Fatal("single embeddings record", record.State, record.Alias, record.Model, record.Prompt, record.Completion, record.Total)
	}
	status, payload, batchID := value.embed(embeddingsBody([]string{"first", "second", "third"}), "")
	if status != 200 || batchID == "" || batchID == id || string(payload) != vectorUpstreamSuccess(3, 21) {
		test.Fatal("batch embeddings passthrough", status, batchID, string(payload))
	}
	var listing struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float64 `json:"embedding"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &listing); err != nil || len(listing.Data) != 3 {
		test.Fatal("batch shape", err, len(listing.Data))
	}
	for index, entry := range listing.Data {
		if entry.Index != index || len(entry.Embedding) != 3 {
			test.Fatal("batch order", index, entry.Index, entry.Embedding)
		}
	}
	if record := lastGovernedRecord(test, value.governedFixture); record.Prompt == nil || *record.Prompt != 21 || record.Completion == nil || *record.Completion != 0 || record.Total == nil || *record.Total != 21 {
		test.Fatal("batch usage known zero output", record.Prompt, record.Completion, record.Total)
	}
}

func TestEmbeddingsRejectsInProcess(test *testing.T) { embeddingsRejects(test, false) }
func TestEmbeddingsRejectsActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsRejects(test, true)
}

func embeddingsRejects(test *testing.T, actual bool) {
	test.Parallel()
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	cases := []struct {
		name  string
		body  string
		code  string
		alias string
	}{
		{"bad_json", `{`, "invalid_request", ""},
		{"missing_model", `{"input":"text"}`, "invalid_request", ""},
		{"missing_input", `{"model":"vector"}`, "invalid_request", "vector"},
		{"empty_string_input", `{"model":"vector","input":""}`, "invalid_request", "vector"},
		{"empty_array_input", `{"model":"vector","input":[]}`, "invalid_request", "vector"},
		{"non_string_element", `{"model":"vector","input":["a",5]}`, "invalid_request", "vector"},
		{"token_array", `{"model":"vector","input":[[1,2]]}`, "invalid_request", "vector"},
		{"null_input", `{"model":"vector","input":null}`, "invalid_request", "vector"},
		{"dimensions_zero", `{"model":"vector","input":"text","dimensions":0}`, "invalid_request", "vector"},
		{"encoding_base64", `{"model":"vector","input":"text","encoding_format":"base64"}`, "invalid_request", "vector"},
		{"user_number", `{"model":"vector","input":"text","user":7}`, "invalid_request", "vector"},
		{"chat_only_field", `{"model":"vector","input":"text","temperature":0.5}`, "unsupported_field", ""},
		{"stream_field", `{"model":"vector","input":"text","stream":true}`, "unsupported_field", ""},
	}
	before := value.hits.Load()
	for _, item := range cases {
		test.Run(item.name, func(test *testing.T) {
			status, body, id := value.embed(json.RawMessage(item.body), "")
			if status != 400 {
				test.Fatal("rejection status", status, string(body))
			}
			var envelope struct {
				Error struct{ Code string } `json:"error"`
				ID    string                `json:"request_id"`
			}
			if json.Unmarshal(body, &envelope) != nil || envelope.Error.Code != item.code || envelope.ID == "" || envelope.ID != id {
				test.Fatal("rejection envelope", envelope.Error.Code, envelope.ID, id, string(body))
			}
			detail := requestDetail(test, value.governedFixture, id)
			if item.alias != "" && detail["alias"] != item.alias {
				test.Fatal("rejected alias evidence", detail["alias"], item.alias)
			}
			rejectEvidence(test, value.governedFixture, id, item.code)
			if value.hits.Load() != before {
				test.Fatal("rejected request dispatched")
			}
		})
	}
}

func TestEmbeddingsCapabilityInProcess(test *testing.T) { embeddingsCapability(test, false) }
func TestEmbeddingsCapabilityActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsCapability(test, true)
}

func embeddingsCapability(test *testing.T, actual bool) {
	test.Parallel()
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	before := value.hits.Load()
	status, body, id := value.embed(map[string]any{"model": "governed", "input": "wrong endpoint"}, "")
	if status != 400 || id == "" || !bytes.Contains(body, []byte(`"model_not_embeddings"`)) {
		test.Fatal("chat alias on embeddings entry", status, string(body))
	}
	rejectEvidence(test, value.governedFixture, id, "model_not_embeddings")
	status, body, id = value.chatCall(map[string]any{"model": "vector", "messages": []map[string]string{{"role": "user", "content": "wrong endpoint"}}}, "", value.embeddingsKey)
	if status != 400 || id == "" || !bytes.Contains(body, []byte(`"model_not_chat"`)) {
		test.Fatal("embeddings alias on chat entry", status, string(body))
	}
	rejectEvidence(test, value.governedFixture, id, "model_not_chat")
	status, body, id = value.embed(map[string]any{"model": "vector", "input": "text", "unknown_parameter": true}, "")
	if status != 400 || !bytes.Contains(body, []byte(`"unsupported_field"`)) {
		test.Fatal("unknown parameter", status, string(body))
	}
	rejectEvidence(test, value.governedFixture, id, "unsupported_field")
	if value.hits.Load() != before {
		test.Fatal("capability rejection dispatched")
	}
	// Chat and /v1/models keep their contract on the shared fixture (AC-1.5).
	status, body, _ = value.chatCall(map[string]any{"model": "governed", "messages": []map[string]string{{"role": "user", "content": "still chat"}}}, "chat-regression", value.embeddingsKey)
	if status != 200 || !bytes.Contains(body, []byte("controlled chat answer")) {
		test.Fatal("chat regression", status, string(body))
	}
	status, listing, _ := value.gateway("GET", "/v1/models", nil, "", value.embeddingsKey)
	var models struct {
		Data []map[string]string `json:"data"`
	}
	if status != 200 || json.Unmarshal(listing, &models) != nil || len(models.Data) != 2 {
		test.Fatal("models listing", status, string(listing))
	}
	seen := map[string]bool{}
	for _, model := range models.Data {
		seen[model["id"]] = true
	}
	if !seen["governed"] || !seen["vector"] {
		test.Fatal("models listing entries", models.Data)
	}
}

func TestEmbeddingsLedgerInProcess(test *testing.T) { embeddingsLedger(test, false) }
func TestEmbeddingsLedgerActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsLedger(test, true)
}

func embeddingsLedger(test *testing.T, actual bool) {
	test.Parallel()
	mode := atomic.Int64{}
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, mode.Load, func(count int) string {
			switch mode.Load() {
			case 1:
				return ""
			case 2:
				return fmt.Sprintf(`,"usage":{"total_tokens":%d}`, count*5)
			default:
				return knownUsage(count)
			}
		})
	})
	// AC-3.1/3.2: a known embeddings call associates attempts, price snapshots,
	// charge entries and admission state under one request ID; output is known
	// zero and fully settled, not pending.
	status, _, id := value.embed(embeddingsBody("ledger-known"), "")
	if status != 200 {
		test.Fatal("known embeddings call", status)
	}
	detail := requestDetail(test, value.governedFixture, id)
	if detail["pending"] != float64(0) || detail["fee_reserved"] != "0" || detail["tokens_reserved"] != float64(0) {
		test.Fatal("known call must fully settle", detail["pending"], detail["fee_reserved"], detail["tokens_reserved"])
	}
	if detail["prompt_tokens"] != float64(7) || detail["completion_tokens"] != float64(0) || detail["total_tokens"] != float64(7) {
		test.Fatal("known usage with contract zero output", detail["prompt_tokens"], detail["completion_tokens"], detail["total_tokens"])
	}
	if len(detail["price_snapshots"].([]any)) != 3 || len(detail["attempts"].([]any)) != 1 || len(detail["charge_entries"].([]any)) != 1 {
		test.Fatal("request association incomplete", len(detail["price_snapshots"].([]any)), len(detail["attempts"].([]any)), len(detail["charge_entries"].([]any)))
	}
	entry := detail["charge_entries"].([]any)[0].(map[string]any)
	if entry["input_tokens"] != float64(7) || entry["output_tokens"] != float64(0) || entry["fee"] != "7" || entry["cost"] != "14" {
		test.Fatal("known charge entry", entry)
	}
	attempt := detail["attempts"].([]any)[0].(map[string]any)
	if attempt["completion_tokens"] != float64(0) || attempt["state"] != "success" {
		test.Fatal("attempt records contract zero", attempt["completion_tokens"], attempt["state"])
	}
	// AC-3.3: with no upstream usage the call stays pending and keeps its
	// reserve; it is never settled as known zero.
	mode.Store(1)
	status, _, unknownID := value.embed(embeddingsBody("ledger-unknown"), "")
	if status != 200 {
		test.Fatal("unknown embeddings call", status)
	}
	detail = requestDetail(test, value.governedFixture, unknownID)
	if detail["pending"] != float64(1) || detail["fee_reserved"] != "48" || detail["tokens_reserved"] != float64(48) {
		test.Fatal("unknown usage must stay pending", detail["pending"], detail["fee_reserved"], detail["tokens_reserved"])
	}
	entries := detail["charge_entries"].([]any)
	if len(entries) != 1 || entries[0].(map[string]any)["fee"] != "0" || entries[0].(map[string]any)["revision"] != float64(0) {
		test.Fatal("unknown placeholder entry", entries)
	}
	status, usage := value.admin.call("GET", "usage", nil, "")
	if status != 200 || usage["unknown_is_not_zero"] != true {
		test.Fatal("unknown semantics flag lost", status)
	}
	reconciliation := map[string]any{"input_tokens": 9, "output_tokens": 0, "reason": "controlled receipt", "evidence": "controlled test only, not supplier evidence", "expected_revision": 1}
	for range 2 {
		if status, _ := value.admin.call("POST", "workspace/requests/"+unknownID+"/reconciliations/1", reconciliation, "resolve-embeddings"); status != 200 {
			test.Fatal("embeddings reconciliation", status)
		}
	}
	detail = requestDetail(test, value.governedFixture, unknownID)
	if detail["pending"] != float64(0) || detail["fee_reserved"] != "0" {
		test.Fatal("reconciliation resolves pending", detail["pending"], detail["fee_reserved"])
	}
	// Design seam: prompt unknown while completion is contract zero keeps only
	// the input bound held; the output bound must not join the reservation.
	mode.Store(2)
	status, _, partialID := value.embed(embeddingsBody("ledger-partial"), "")
	if status != 200 {
		test.Fatal("partial embeddings call", status)
	}
	detail = requestDetail(test, value.governedFixture, partialID)
	if detail["pending"] != float64(1) || detail["tokens_reserved"] != float64(40) || detail["fee_reserved"] != "40" {
		test.Fatal("input-only hold for prompt-unknown", detail["pending"], detail["tokens_reserved"], detail["fee_reserved"])
	}
}

func TestEmbeddingsBoundedInProcess(test *testing.T) { embeddingsBounded(test, false) }
func TestEmbeddingsBoundedActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsBounded(test, true)
}

func embeddingsBounded(test *testing.T, actual bool) {
	test.Parallel()
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	// The governed installation already bounds the tenant (TPM + hard budget);
	// add a one-call concurrency ceiling so the in-flight hold is observable.
	if status, _ := value.admin.call("PUT", "tenants/"+value.tenant+"/limits", ResourceLimits{Revision: 1, Hard: true, TPM: ptrInt64(10000), Budget: ptrInt64(10000), Concurrency: ptrInt64(1)}, ""); status != 200 {
		test.Fatal("bounded concurrency limit", status)
	}
	value.block = make(chan struct{})
	value.entered = make(chan struct{}, 1)
	defer func() {
		select {
		case <-value.block:
		default:
			close(value.block)
		}
	}()
	finished := make(chan int, 1)
	go func() {
		status, _, _ := value.embed(embeddingsBody("bounded embedding"), "bounded-once")
		finished <- status
	}()
	select {
	case <-value.entered:
	case <-time.After(5 * time.Second):
		test.Fatal("bounded embeddings dispatch missing")
	}
	usage := resourceUsage(test, value.governedFixture, "tenants/"+value.tenant)
	// Input-only reservation across the three candidates: 3 x max_input(40)
	// tokens and 120 micro held; the chat reservation on the same bounds shape
	// would additionally hold every candidate's output bound.
	if usage.TPM != 120 || usage.Reserved != 120 || usage.Concurrency != 1 || usage.Calls != 1 {
		test.Fatal("input-only reservation", usage)
	}
	status, body, _ := value.embed(embeddingsBody("while in flight"), "")
	if status != 429 || !bytes.Contains(body, []byte(`"tenant_concurrency_exceeded"`)) {
		test.Fatal("in-flight ceiling", status, string(body))
	}
	if value.hits.Load() != 1 {
		test.Fatal("rejected in-flight dispatch reached upstream")
	}
	close(value.block)
	select {
	case status := <-finished:
		if status != 200 {
			test.Fatal("bounded completion", status)
		}
	case <-time.After(5 * time.Second):
		test.Fatal("bounded completion missing")
	}
	usage = resourceUsage(test, value.governedFixture, "tenants/"+value.tenant)
	if usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
		test.Fatal("bounded embeddings settlement", usage)
	}
}

func TestEmbeddingsLimitsMixedInProcess(test *testing.T) { embeddingsLimitsMixed(test, false) }
func TestEmbeddingsLimitsMixedActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsLimitsMixed(test, true)
}

func embeddingsLimitsMixed(test *testing.T, actual bool) {
	test.Parallel()
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	tenant, key := "tenants/"+value.tenant, "tenants/"+value.tenant+"/keys/"+value.embeddingsKeyID
	if status, _ := value.admin.call("PUT", tenant+"/limits", ResourceLimits{Revision: 1, Hard: true, RPM: ptrInt64(2), TPM: ptrInt64(10000), Budget: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("mixed rpm limit", status)
	}
	chatBody := map[string]any{"model": "governed", "messages": []map[string]string{{"role": "user", "content": "mixed"}}}
	if status, _, _ := value.chatCall(chatBody, "", value.embeddingsKey); status != 200 {
		test.Fatal("mixed chat warmup")
	}
	if status, _, _ := value.embed(embeddingsBody("mixed"), ""); status != 200 {
		test.Fatal("mixed embeddings call")
	}
	// AC-2.2: both endpoint kinds debit the same tenant RPM window.
	status, body, id := value.embed(embeddingsBody("over the window"), "")
	if status != 429 || !bytes.Contains(body, []byte(`"tenant_rpm_exceeded"`)) {
		test.Fatal("shared rpm window", status, string(body))
	}
	rejectEvidence(test, value.governedFixture, id, "tenant_rpm_exceeded")
	if usage := resourceUsage(test, value.governedFixture, tenant); usage.Calls != 2 || usage.RPM != 2 {
		test.Fatal("mixed usage", usage)
	}
	if usage := resourceUsage(test, value.governedFixture, key); usage.Calls != 2 {
		test.Fatal("mixed key usage", usage)
	}
}

func TestEmbeddingsAuthorizationInProcess(test *testing.T) { embeddingsAuthorization(test, false) }
func TestEmbeddingsAuthorizationActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsAuthorization(test, true)
}

func embeddingsAuthorization(test *testing.T, actual bool) {
	test.Parallel()
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	before := value.hits.Load()
	// Unknown key: 401 with a rejected record, upstream untouched.
	status, body, id := value.gateway("POST", "/v1/embeddings", embeddingsBody("gate"), "", "mr_not-a-key")
	if status != 401 || id == "" || !bytes.Contains(body, []byte(`"unauthorized"`)) {
		test.Fatal("unknown key", status, string(body))
	}
	// The governed-only key lacks the vector grant.
	status, body, id = value.gateway("POST", "/v1/embeddings", embeddingsBody("gate"), "", value.key)
	if status != 403 || !bytes.Contains(body, []byte(`"model_forbidden"`)) {
		test.Fatal("missing grant", status, string(body))
	}
	rejectEvidence(test, value.governedFixture, id, "model_forbidden")
	// Paused tenant: 403 on the embeddings entry as well.
	if status, _ := value.admin.call("PATCH", "tenants/"+value.tenant, map[string]any{"active": false}, ""); status != 200 {
		test.Fatal("pause", status)
	}
	status, body, id = value.embed(embeddingsBody("gate"), "")
	if status != 403 || !bytes.Contains(body, []byte(`"tenant_paused"`)) {
		test.Fatal("paused tenant", status, string(body))
	}
	rejectEvidence(test, value.governedFixture, id, "tenant_paused")
	if value.hits.Load() != before {
		test.Fatal("authorization rejection dispatched")
	}
}

func TestEmbeddingsUpstreamViolationsInProcess(test *testing.T) {
	embeddingsUpstreamViolations(test, false)
}
func TestEmbeddingsUpstreamViolationsActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsUpstreamViolations(test, true)
}

func embeddingsUpstreamViolations(test *testing.T, actual bool) {
	test.Parallel()
	mode := atomic.Int64{}
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, mode.Load, knownUsage)
	})
	cases := []struct {
		name  string
		mode  int64
		input any
	}{
		{"count_mismatch", 3, []string{"one", "two"}},
		{"index_out_of_order", 4, []string{"one", "two"}},
		{"non_number_embedding", 5, "single"},
		{"error_object_body", 6, "single"},
		{"wrong_media_type", 7, "single"},
		{"fractional_index", 8, "single"},
	}
	for _, item := range cases {
		test.Run(item.name, func(test *testing.T) {
			mode.Store(item.mode)
			status, body, id := value.embed(embeddingsBody(item.input), "")
			if status != 502 || !bytes.Contains(body, []byte("relay_error")) {
				test.Fatal("violation status", status, string(body))
			}
			detail := requestDetail(test, value.governedFixture, id)
			if detail["state"] != "upstream_failed" || detail["error_code"] != "upstream_protocol_error" {
				test.Fatal("violation evidence", detail["state"], detail["error_code"])
			}
			attempts := detail["attempts"].([]any)
			if len(attempts) != 1 || attempts[0].(map[string]any)["error_code"] != "upstream_protocol_error" {
				test.Fatal("attempt evidence", len(attempts))
			}
			mode.Store(0)
		})
	}
}

func TestModelKindSchemaFiveRoundTrip(test *testing.T) {
	test.Parallel()
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		test.Fatal("location", err)
	}
	password, err := InitConsoleAt(location)
	if err != nil {
		test.Fatal("schema5 init", err)
	}
	store, err := OpenAt(location)
	if err != nil {
		test.Fatal("schema5 open", err)
	}
	if store.Schema != 5 {
		test.Fatal("fresh installation schema", store.Schema)
	}
	server := New(store, Config{Authority: "127.0.0.1:5544"})
	admin := consoleClient{test: test, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("login", status)
	}
	if status, _ := admin.call("POST", "upstreams", map[string]any{"name": "kind source", "url": "https://8.8.8.8/v1", "token": "controlled-only", "enabled": true}, ""); status != 201 {
		test.Fatal("upstream", status)
	}
	candidate := []map[string]any{{"upstream_id": 1, "remote_model": "remote-vector", "enabled": true, "priority": 0, "weight": 1}}
	if status, _ := admin.call("POST", "models", map[string]any{"alias": "bad", "kind": "completion", "enabled": true, "candidates": candidate}, ""); status != 400 {
		test.Fatal("invalid kind accepted", status)
	}
	if status, _ := admin.call("GET", "models/bad", nil, ""); status != 404 {
		test.Fatal("invalid kind persisted", status)
	}
	if status, _ := admin.call("POST", "models", map[string]any{"alias": "vector", "kind": "embeddings", "enabled": true, "candidates": candidate}, ""); status != 201 {
		test.Fatal("embeddings model", status)
	}
	if status, _ := admin.call("POST", "models", map[string]any{"alias": "plain", "enabled": true, "candidates": candidate}, ""); status != 201 {
		test.Fatal("default kind model", status)
	}
	status, value := admin.call("GET", "models/vector", nil, "")
	if status != 200 || value["kind"] != "embeddings" {
		test.Fatal("embeddings kind readback", status, value["kind"])
	}
	status, value = admin.call("GET", "models/plain", nil, "")
	if status != 200 || value["kind"] != "chat" {
		test.Fatal("default kind readback", status, value["kind"])
	}
	// PATCH kind is optional and idempotent; switching the capability works.
	patch := func(expected float64, kind string) int {
		body := map[string]any{"enabled": true, "expected_revision": expected, "candidates": candidate}
		if kind != "" {
			body["kind"] = kind
		}
		status, _ := admin.call("PATCH", "models/vector", body, "")
		return status
	}
	revision := value["revision"].(float64)
	if status := patch(revision, "embeddings"); status != 200 {
		test.Fatal("kind-preserving patch", status)
	}
	if _, value = admin.call("GET", "models/vector", nil, ""); value["kind"] != "embeddings" {
		test.Fatal("kind retained without change", value["kind"])
	}
	if status := patch(value["revision"].(float64), "chat"); status != 200 {
		test.Fatal("kind switch", status)
	}
	if _, value = admin.call("GET", "models/vector", nil, ""); value["kind"] != "chat" {
		test.Fatal("kind switched", value["kind"])
	}
	if status := patch(value["revision"].(float64), ""); status != 200 {
		test.Fatal("patch without kind", status)
	}
	store.Close()
	// Backup/restore keep schema 5 and the capability column.
	archive := filepath.Join(root, "schema5.tar")
	if err := Backup(directory, archive); err != nil {
		test.Fatal("schema5 backup", err)
	}
	restored := filepath.Join(root, "restore-target")
	if err := Restore(archive, restored, keyFile); err != nil {
		test.Fatal("schema5 restore", err)
	}
	reopened, err := Open(restored, keyFile)
	if err != nil {
		test.Fatal("restored open", err)
	}
	defer reopened.Close()
	if reopened.Schema != 5 {
		test.Fatal("restored schema", reopened.Schema)
	}
	model, err := reopened.routeModel("vector")
	if err != nil || model.Kind != "chat" {
		test.Fatal("restored kind", err, model.Kind)
	}
}

func TestModelKindUpgradeFromSchemaFour(test *testing.T) {
	test.Parallel()
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	location, err := ResolveLocation(directory, keyFile, "", false)
	if err != nil {
		test.Fatal("location", err)
	}
	if _, err = initSchemaAt(location, 4); err != nil {
		test.Fatal("schema4 fixture", err)
	}
	seeded, err := OpenAt(location)
	if err != nil {
		test.Fatal("schema4 open", err)
	}
	if seeded.Schema != 4 {
		test.Fatal("fixture schema", seeded.Schema)
	}
	if _, err = seeded.DB.Exec("INSERT INTO models(alias,enabled,revision) VALUES('kept',1,1)"); err != nil {
		test.Fatal("schema4 model", err)
	}
	seeded.Close()
	result, err := UpgradeConsoleAt(location, filepath.Join(root, "before.tar"))
	if err != nil || result.Result != "migrated" || result.FromSchema != 4 || result.Schema != 5 {
		test.Fatal("upgrade 4 to 5", result, err)
	}
	store, err := OpenAt(location)
	if err != nil {
		test.Fatal("upgraded open", err)
	}
	var kind string
	if err = store.DB.QueryRow("SELECT kind FROM models WHERE alias='kept'").Scan(&kind); err != nil || kind != "chat" {
		test.Fatal("upgraded default kind", err, kind)
	}
	model, err := store.routeModel("kept")
	if err != nil || model.Kind != "chat" {
		test.Fatal("route model kind", err, model.Kind)
	}
	if _, err = store.DB.Exec("UPDATE models SET kind='embeddings' WHERE alias='kept'"); err != nil {
		test.Fatal("kind write", err)
	}
	if model, err = store.routeModel("kept"); err != nil || model.Kind != "embeddings" {
		test.Fatal("kind write readback", err, model.Kind)
	}
	// The CHECK constraint refuses values outside the endpoint contract.
	if _, err = store.DB.Exec("UPDATE models SET kind='bogus' WHERE alias='kept'"); err == nil {
		store.Close()
		test.Fatal("kind domain unenforced")
	}
	store.Close()
	reopened, err := OpenAt(location)
	if err != nil {
		test.Fatal("reopen after domain attempt", err)
	}
	if model, err = reopened.routeModel("kept"); err != nil || model.Kind != "embeddings" {
		reopened.Close()
		test.Fatal("reopen kind", err, model.Kind)
	}
	reopened.Close()
	repeat, err := UpgradeConsoleAt(location, filepath.Join(root, "repeat.tar"))
	if err != nil || repeat.Result != "already_current" || repeat.Schema != 5 {
		test.Fatal("idempotent upgrade", repeat, err)
	}
}
