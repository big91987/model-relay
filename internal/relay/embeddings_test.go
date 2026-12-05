package relay

import (
	"bytes"
	"context"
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
			// Chat calls share this controlled source; honour stream:true so the
			// mixed budget competition can include an SSE contender.
			var input struct {
				Stream bool `json:"stream"`
			}
			_ = json.NewDecoder(request.Body).Decode(&input)
			if input.Stream {
				writer.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(writer, terminalChunk)
				fmt.Fprint(writer, `data: {"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`+"\n\n")
				fmt.Fprint(writer, "data: [DONE]\n\n")
				return
			}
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
		case 9: // HTTP 500 that still reports usage: known failure settlement
			writer.WriteHeader(500)
			fmt.Fprint(writer, `{"error":{"message":"controlled provider failure"},"usage":{"prompt_tokens":7,"total_tokens":7}}`)
			return
		case 10: // HTTP 500 without usage: every attempt settles unknown
			writer.WriteHeader(500)
			fmt.Fprint(writer, `{"error":{"code":"controlled_unknown"}}`)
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
	status, payload, _, id := fixture.gatewayHeaders(method, path, body, operation, key)
	return status, payload, id
}

// gatewayHeaders is gateway plus the response header, so vector cases can
// assert Retry-After (and its absence) in both the in-process and real HTTP
// modes.
func (fixture *embeddingsFixture) gatewayHeaders(method, path string, body any, operation, key string) (int, []byte, http.Header, string) {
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
	return response.StatusCode, payload, response.Header, response.Header.Get("X-Request-ID")
}

func (fixture *embeddingsFixture) embed(body any, operation string) (int, []byte, string) {
	fixture.test.Helper()
	return fixture.gateway("POST", "/v1/embeddings", body, operation, fixture.embeddingsKey)
}

func (fixture *embeddingsFixture) embedHeaders(body any, operation string) (int, []byte, http.Header, string) {
	fixture.test.Helper()
	return fixture.gatewayHeaders("POST", "/v1/embeddings", body, operation, fixture.embeddingsKey)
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

// vectorReject mirrors meteringReject for the embeddings entry: one 429 with
// the expected code, a same-ID rejected record with zero attempts, zero
// dispatch, and field-for-field unchanged usage in both scopes (AC-1.4).
func vectorReject(test *testing.T, fixture *embeddingsFixture, body map[string]any, wantCode string) {
	test.Helper()
	tenant, key := "tenants/"+fixture.tenant, "tenants/"+fixture.tenant+"/keys/"+fixture.embeddingsKeyID
	beforeTenant, beforeKey := resourceUsage(test, fixture.governedFixture, tenant), resourceUsage(test, fixture.governedFixture, key)
	beforeHits := fixture.hits.Load()
	status, payload, header, id := fixture.embedHeaders(body, "")
	if status != 429 || id == "" || fixture.hits.Load() != beforeHits {
		test.Fatal("vector rejection dispatched or wrong status", status, string(payload))
	}
	rejectWaitAssert(test, fixture.governedFixture, payload, header, wantCode)
	var envelope struct {
		Error struct{ Code string } `json:"error"`
		ID    string                `json:"request_id"`
	}
	if json.Unmarshal(payload, &envelope) != nil || envelope.Error.Code != wantCode || envelope.ID == "" || envelope.ID != id {
		test.Fatal("vector rejection envelope", envelope.Error.Code, envelope.ID, id, string(payload))
	}
	rejectEvidence(test, fixture.governedFixture, id, wantCode)
	if resourceUsage(test, fixture.governedFixture, tenant) != beforeTenant || resourceUsage(test, fixture.governedFixture, key) != beforeKey {
		test.Fatal("vector rejection mutated another dimension or scope")
	}
	test.Logf("VECTOR_REJECT request_id=%s status=429 code=%s dispatch_delta=0", id, wantCode)
}

// vectorContend is the embeddings counterpart of resourceGenerate: one
// gateway POST /v1/embeddings that is safe to call from a goroutine.
func vectorContend(fixture *embeddingsFixture, secret string) resourceReceipt {
	body, _ := json.Marshal(embeddingsBody("controlled vector contention"))
	request, _ := http.NewRequest("POST", fixture.origin+"/v1/embeddings", bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+secret)
	var response *http.Response
	if fixture.server.Config.Authority == "127.0.0.1:5544" {
		writer := httptest.NewRecorder()
		fixture.server.ServeHTTP(writer, request)
		response = writer.Result()
	} else {
		var err error
		response, err = http.DefaultClient.Do(request)
		if err != nil {
			return resourceReceipt{err: err}
		}
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	return resourceReceipt{status: response.StatusCode, id: response.Header.Get("X-Request-ID")}
}

// embedContext issues a cancellable embeddings request; the context comes from
// the caller so a client cancel can race the in-flight dispatch (mirrors the
// request construction in meteringCancellation).
func embedContext(ctx context.Context, fixture *embeddingsFixture, body any, operation string) resourceReceipt {
	var data []byte
	if raw, ok := body.(json.RawMessage); ok {
		data = raw
	} else {
		data, _ = json.Marshal(body)
	}
	request, err := http.NewRequestWithContext(ctx, "POST", fixture.origin+"/v1/embeddings", bytes.NewReader(data))
	if err != nil {
		return resourceReceipt{err: err}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+fixture.embeddingsKey)
	request.Header.Set("Idempotency-Key", operation)
	if fixture.server.Config.Authority == "127.0.0.1:5544" {
		writer := httptest.NewRecorder()
		fixture.server.ServeHTTP(writer, request)
		return resourceReceipt{status: writer.Code, id: writer.Header().Get("X-Request-ID")}
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return resourceReceipt{err: err}
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	return resourceReceipt{status: response.StatusCode, id: response.Header.Get("X-Request-ID")}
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
	status, payload, header, id := value.embedHeaders(embeddingsBody("inspect-sentinel"), "")
	if status != 200 || id == "" || string(payload) != vectorUpstreamSuccess(1, 7) {
		test.Fatal("single embeddings passthrough", status, id == "", string(payload))
	}
	// AC-2: a successful call carries neither of the incremental fields.
	if header.Get("Retry-After") != "" || bytes.Contains(payload, []byte("retry_after_seconds")) || bytes.Contains(payload, []byte(`"param"`)) {
		test.Fatal("success carried rejection fields", header.Get("Retry-After"), string(payload))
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
		param string
	}{
		{"bad_json", `{`, "invalid_request", "", ""},
		{"missing_model", `{"input":"text"}`, "invalid_request", "", ""},
		{"missing_input", `{"model":"vector"}`, "invalid_request", "vector", "input"},
		{"empty_string_input", `{"model":"vector","input":""}`, "invalid_request", "vector", "input"},
		{"empty_array_input", `{"model":"vector","input":[]}`, "invalid_request", "vector", "input"},
		{"non_string_element", `{"model":"vector","input":["a",5]}`, "invalid_request", "vector", "input"},
		{"token_array", `{"model":"vector","input":[[1,2]]}`, "invalid_request", "vector", "input"},
		{"null_input", `{"model":"vector","input":null}`, "invalid_request", "vector", "input"},
		{"number_input", `{"model":"vector","input":5}`, "invalid_request", "vector", "input"},
		{"object_input", `{"model":"vector","input":{}}`, "invalid_request", "vector", "input"},
		{"dimensions_zero", `{"model":"vector","input":"text","dimensions":0}`, "invalid_request", "vector", ""},
		{"encoding_base64", `{"model":"vector","input":"text","encoding_format":"base64"}`, "invalid_request", "vector", ""},
		{"user_number", `{"model":"vector","input":"text","user":7}`, "invalid_request", "vector", ""},
		{"chat_only_field", `{"model":"vector","input":"text","temperature":0.5}`, "unsupported_field", "", ""},
		{"stream_field", `{"model":"vector","input":"text","stream":true}`, "unsupported_field", "", ""},
	}
	tenantPath, keyPath := "tenants/"+value.tenant, "tenants/"+value.tenant+"/keys/"+value.embeddingsKeyID
	before := value.hits.Load()
	for _, item := range cases {
		test.Run(item.name, func(test *testing.T) {
			status, body, id := value.embed(json.RawMessage(item.body), "")
			if status != 400 {
				test.Fatal("rejection status", status, string(body))
			}
			var envelope struct {
				Error map[string]json.RawMessage `json:"error"`
				ID    string                     `json:"request_id"`
			}
			if json.Unmarshal(body, &envelope) != nil || envelope.ID == "" || envelope.ID != id {
				test.Fatal("rejection envelope", envelope.ID, id, string(body))
			}
			var code, kind string
			if json.Unmarshal(envelope.Error["code"], &code) != nil || code != item.code || json.Unmarshal(envelope.Error["type"], &kind) != nil || kind != "relay_error" {
				test.Fatal("rejection code/type", code, kind, item.code, string(body))
			}
			// AC-5: a client structure that knows only the historical keys
			// still parses the 400 with the input.param addition.
			assertLegacyEnvelope(test, body, id, item.code)
			// AC-1: only rejections caused by input carry error.param; every
			// other field and every non-input rejection omits the key.
			rawParam, hasParam := envelope.Error["param"]
			if item.param == "" {
				if hasParam {
					test.Fatal("unexpected param", string(rawParam), string(body))
				}
			} else {
				var param string
				if !hasParam || json.Unmarshal(rawParam, &param) != nil || param != item.param {
					test.Fatal("input rejection param", string(rawParam), hasParam, string(body))
				}
			}
			detail := requestDetail(test, value.governedFixture, id)
			if item.alias != "" && detail["alias"] != item.alias {
				test.Fatal("rejected alias evidence", detail["alias"], item.alias)
			}
			rejectEvidence(test, value.governedFixture, id, item.code)
			if value.hits.Load() != before {
				test.Fatal("rejected request dispatched")
			}
			// A local rejection never consumes RPM/TPM or fee in either scope.
			if usage := resourceUsage(test, value.governedFixture, tenantPath); usage != (ResourceUsage{}) {
				test.Fatal("tenant rejection usage", usage)
			}
			if usage := resourceUsage(test, value.governedFixture, keyPath); usage != (ResourceUsage{}) {
				test.Fatal("key rejection usage", usage)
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
	dispatched := value.hits.Load()
	status, body, header, id := value.embedHeaders(embeddingsBody("over the window"), "")
	if status != 429 || !bytes.Contains(body, []byte(`"tenant_rpm_exceeded"`)) {
		test.Fatal("shared rpm window", status, string(body))
	}
	rejectWaitAssert(test, value.governedFixture, body, header, "tenant_rpm_exceeded")
	rejectEvidence(test, value.governedFixture, id, "tenant_rpm_exceeded")
	if value.hits.Load() != dispatched {
		test.Fatal("mixed rejection dispatched", value.hits.Load(), dispatched)
	}
	if usage := resourceUsage(test, value.governedFixture, tenant); usage.Calls != 2 || usage.RPM != 2 {
		test.Fatal("mixed usage", usage)
	}
	if usage := resourceUsage(test, value.governedFixture, key); usage.Calls != 2 {
		test.Fatal("mixed key usage", usage)
	}
	// AC-1.1: the key scope shares the tenant minute window and fee pool
	// exactly; the mixed count is observable at both levels.
	if keyUsage := resourceUsage(test, value.governedFixture, key); keyUsage != (ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14}) {
		test.Fatal("mixed key window observation", keyUsage)
	}
	test.Logf("VECTOR_MIXED chat+vector debit tenant/key windows identically dispatch_delta=0 real_http=%t", actual)
}

func TestEmbeddingsRateDimensionsInProcess(test *testing.T) { embeddingsRateDimensions(test, false) }
func TestEmbeddingsRateDimensionsActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsRateDimensions(test, true)
}

// embeddingsRateDimensions closes D1–D3: the vector path takes part in all
// three independent dimensions on both scopes, and the TPM equality boundary
// is only reachable because the vector reserve is input-only (a chat-shaped
// reserve of 144 would reject where 120 passes at limit 127).
func embeddingsRateDimensions(test *testing.T, actual bool) {
	test.Parallel()
	for _, item := range []struct {
		name      string
		scope     string
		dimension string
		code      string
	}{
		{"tenant_tpm", "tenant", "tpm", "tenant_tpm_exceeded"},
		{"key_tpm", "key", "tpm", "key_tpm_exceeded"},
		{"key_rpm", "key", "rpm", "key_rpm_exceeded"},
		{"tenant_calls", "tenant", "calls", "tenant_calls_exceeded"},
		{"key_calls", "key", "calls", "key_calls_exceeded"},
	} {
		test.Run(item.name, func(test *testing.T) {
			value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
				return vectorUpstream(test, staticMode(0), knownUsage)
			})
			tenantPath := "tenants/" + value.tenant
			keyPath := tenantPath + "/keys/" + value.embeddingsKeyID
			path := tenantPath
			// Non-target constraints stay exactly as the fixture bounded them
			// (limits PUT replaces the whole row, design risk 3).
			limits := ResourceLimits{Revision: 1, Hard: true, TPM: ptrInt64(10000), Budget: ptrInt64(10000)}
			if item.scope == "key" {
				path, limits.Budget = keyPath, nil
			}
			switch item.dimension {
			case "tpm":
				limits.TPM = ptrInt64(127)
			case "rpm":
				limits.RPM = ptrInt64(1)
			case "calls":
				limits.Calls = ptrInt64(2)
			}
			// The TPM equality boundary needs one settled warmup first, so
			// used=7 and the 120-token input-only reserve fits 127 exactly.
			if item.dimension == "tpm" {
				if status, _, _ := value.embed(embeddingsBody("dimension warmup"), ""); status != 200 {
					test.Fatal("dimension warmup", status)
				}
				if usage := resourceUsage(test, value.governedFixture, tenantPath); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
					test.Fatal("warmup usage", usage)
				}
			}
			if status, _ := value.admin.call("PUT", path+"/limits", limits, ""); status != 200 {
				test.Fatal("dimension limits", status)
			}
			accepted := 1
			if item.dimension == "calls" {
				accepted = 2
			}
			for index := 1; index <= accepted; index++ {
				if status, _, _ := value.embed(embeddingsBody(fmt.Sprintf("within %s %s #%d", item.scope, item.dimension, index)), ""); status != 200 {
					test.Fatal("equality admission", index, status)
				}
			}
			// The TPM dimension counts its warmup as the first admitted call.
			admitted := int64(accepted)
			if item.dimension == "tpm" {
				admitted++
			}
			if usage := resourceUsage(test, value.governedFixture, tenantPath); usage.Calls != admitted || usage.RPM != admitted || usage.TPM != int64(7*admitted) {
				test.Fatal("pre-rejection usage must pin the target dimension", usage)
			}
			vectorReject(test, value, embeddingsBody("beyond "+item.dimension), item.code)
			if item.dimension == "tpm" {
				test.Logf("VECTOR_TPM_EQUALITY scope=%s reserve=120 used_before=7 limit=127 admitted_at_equality=true output_bound_excluded=true real_http=%t", item.scope, actual)
			}
		})
	}
}

func TestEmbeddingsWindowRecoveryInProcess(test *testing.T) { embeddingsWindowRecovery(test, false) }
func TestEmbeddingsWindowRecoveryActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsWindowRecovery(test, true)
}

// embeddingsWindowRecovery closes D4: after an RPM rejection the next natural
// minute admits again; the month-scoped calls and fee counters carry over,
// which also proves the two windows are distinct (AC-3.1).
func embeddingsWindowRecovery(test *testing.T, actual bool) {
	test.Parallel()
	for _, scope := range []string{"tenant", "key"} {
		test.Run(scope, func(test *testing.T) {
			value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
				return vectorUpstream(test, staticMode(0), knownUsage)
			})
			// The fixture starts one minute before the month boundary; move
			// into the month first so the +1 minute recovery step cannot roll
			// the period by accident (design risk 1).
			value.clock.Store(time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC).UnixNano())
			tenantPath := "tenants/" + value.tenant
			keyPath := tenantPath + "/keys/" + value.embeddingsKeyID
			path := tenantPath
			limits := ResourceLimits{Revision: 1, Hard: true, RPM: ptrInt64(2), TPM: ptrInt64(10000), Budget: ptrInt64(10000)}
			if scope == "key" {
				path, limits.Budget = keyPath, nil
			}
			if status, _ := value.admin.call("PUT", path+"/limits", limits, ""); status != 200 {
				test.Fatal("recovery limits", status)
			}
			for range 2 {
				if status, _, _ := value.embed(embeddingsBody("minute window fill"), ""); status != 200 {
					test.Fatal("window fill", status)
				}
			}
			vectorReject(test, value, embeddingsBody("minute boundary"), scope+"_rpm_exceeded")
			value.clock.Add(int64(time.Minute))
			if status, _, id := value.embed(embeddingsBody("recovered minute"), ""); status != 200 || id == "" {
				test.Fatal("minute recovery", status)
			}
			// Three admissions exist (two fill + one recovered; the rejected
			// request never admits), so month-scoped calls and fees carry over
			// as 3/21 while RPM drops to the new minute's single admission.
			want := ResourceUsage{Calls: 3, RPM: 1, TPM: 7, Fee: 21}
			if usage := resourceUsage(test, value.governedFixture, tenantPath); usage != want {
				test.Fatal("tenant minute recovery", usage)
			}
			if usage := resourceUsage(test, value.governedFixture, keyPath); usage != want {
				test.Fatal("key minute recovery", usage)
			}
			test.Logf("VECTOR_WINDOW_RECOVERY scope=%s recovered_rpm=1 carried_calls=3 carried_fee=21 real_http=%t", scope, actual)
		})
	}
}

func TestEmbeddingsCompetitionInProcess(test *testing.T) { embeddingsCompetition(test, false) }
func TestEmbeddingsCompetitionActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsCompetition(test, true)
}

// embeddingsCompetition closes D5: eight concurrent vector calls race for the
// one remaining tenant admission; exactly one is accepted atomically, the
// rest are rejected with distinct IDs and zero dispatch (AC-2.2).
func embeddingsCompetition(test *testing.T, actual bool) {
	test.Parallel()
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	tenantPath := "tenants/" + value.tenant
	keyPath := tenantPath + "/keys/" + value.embeddingsKeyID
	if status, _, _ := value.embed(embeddingsBody("competition warmup"), ""); status != 200 {
		test.Fatal("competition warmup", status)
	}
	if usage := resourceUsage(test, value.governedFixture, tenantPath); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
		test.Fatal("warmup usage", usage)
	}
	// Three slots: warmup + the pinned in-flight call fill two, so the race is
	// for exactly one remaining admission.
	if status, _ := value.admin.call("PUT", tenantPath+"/limits", ResourceLimits{Revision: 1, Hard: true, RPM: ptrInt64(3), TPM: ptrInt64(10000), Budget: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("competition limit", status)
	}
	value.block, value.entered = make(chan struct{}), make(chan struct{}, 8)
	defer releaseResources(value.governedFixture)
	finished := make(chan resourceReceipt, 16)
	remaining := 9
	defer func() {
		releaseResources(value.governedFixture)
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for remaining > 0 {
			select {
			case <-finished:
				remaining--
			case <-deadline.C:
				test.Error("competition workers did not drain")
				return
			}
		}
	}()
	go func() { finished <- vectorContend(value, value.embeddingsKey) }()
	resourceWait(test, value.entered)
	if usage := resourceUsage(test, value.governedFixture, tenantPath); usage != (ResourceUsage{Calls: 2, RPM: 2, TPM: 127, Concurrency: 1, Fee: 7, Reserved: 120}) {
		test.Fatal("pinned in-flight vector hold", usage)
	}
	gate := make(chan struct{})
	for index := 0; index < 8; index++ {
		go func() { <-gate; finished <- vectorContend(value, value.embeddingsKey) }()
	}
	close(gate)
	resourceWait(test, value.entered)
	rejected := map[string]bool{}
	for range 7 {
		receipt := resourceFinish(test, finished, 429)
		remaining--
		if receipt.id == "" || rejected[receipt.id] {
			test.Fatal("distinct concurrent rejection IDs", receipt.id)
		}
		rejected[receipt.id] = true
		rejectEvidence(test, value.governedFixture, receipt.id, "tenant_rpm_exceeded")
	}
	occupied := resourceUsage(test, value.governedFixture, tenantPath)
	if occupied != (ResourceUsage{Calls: 3, RPM: 3, TPM: 247, Concurrency: 2, Fee: 7, Reserved: 120 + 120}) || value.hits.Load() != 3 {
		test.Fatal("atomic shared pool overadmitted", occupied, value.hits.Load())
	}
	if keyUsage := resourceUsage(test, value.governedFixture, keyPath); keyUsage != occupied {
		test.Fatal("single key must mirror the tenant pool", keyUsage, occupied)
	}
	releaseResources(value.governedFixture)
	first := resourceFinish(test, finished, 200)
	remaining--
	second := resourceFinish(test, finished, 200)
	remaining--
	if first.id == "" || second.id == "" || first.id == second.id || rejected[first.id] || rejected[second.id] {
		test.Fatal("accepted contender identity", first.id, second.id)
	}
	final := resourceUsage(test, value.governedFixture, tenantPath)
	if final != (ResourceUsage{Calls: 3, RPM: 3, TPM: 21, Fee: 21}) {
		test.Fatal("competition settlement", final)
	}
	test.Logf("VECTOR_COMPETITION contenders=8 accepted=1 denied=7 settled=3 real_http=%t", actual)
}

func TestEmbeddingsKeyIsolationInProcess(test *testing.T) { embeddingsKeyIsolation(test, false) }
func TestEmbeddingsKeyIsolationActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsKeyIsolation(test, true)
}

// embeddingsKeyIsolation closes D6a: sibling keys keep separate key-level
// windows that sum to the tenant pool, and a third key in an independent
// tenant never consumes the original pool (AC-2.3).
func embeddingsKeyIsolation(test *testing.T, actual bool) {
	test.Parallel()
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	tenantPath := "tenants/" + value.tenant
	key1Path := tenantPath + "/keys/" + value.embeddingsKeyID
	status, second := value.admin.call("POST", tenantPath+"/keys", KeyInput{Name: "second vector app", Application: "controlled isolation", Enabled: true, Models: []string{"governed", "vector"}}, "vector-second-key")
	if status != 201 {
		test.Fatal("second vector key", status)
	}
	key2Path := tenantPath + "/keys/" + second["id"].(string)
	if status, _ := value.admin.call("PUT", key1Path+"/limits", ResourceLimits{Revision: 1, Hard: true, RPM: ptrInt64(1), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("key isolation limit", status)
	}
	if status, _, _ := value.embed(embeddingsBody("key1 within window"), ""); status != 200 {
		test.Fatal("key1 admission", status)
	}
	vectorReject(test, value, embeddingsBody("key1 exhausted"), "key_rpm_exceeded")
	// The sibling key must not observe key1's exhausted key-level window.
	if status, _, id := value.gateway("POST", "/v1/embeddings", embeddingsBody("key2 unaffected"), "", second["key"].(string)); status != 200 || id == "" {
		test.Fatal("key2 isolation", status)
	}
	key1, key2, pool := resourceUsage(test, value.governedFixture, key1Path), resourceUsage(test, value.governedFixture, key2Path), resourceUsage(test, value.governedFixture, tenantPath)
	if key1 != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) || key2 != key1 {
		test.Fatal("isolated key usage", key1, key2)
	}
	if pool != (ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14}) || key1.Calls+key2.Calls != pool.Calls || key1.RPM+key2.RPM != pool.RPM || key1.TPM+key2.TPM != pool.TPM || key1.Fee+key2.Fee != pool.Fee || key1.Concurrency+key2.Concurrency != pool.Concurrency || key1.Reserved+key2.Reserved != pool.Reserved || key1.Pending+key2.Pending != pool.Pending {
		test.Fatal("key scopes must sum to the tenant pool", key1, key2, pool)
	}
	// A third key under an independent tenant must not consume the pool.
	status, other := value.admin.call("POST", "tenants", map[string]any{"name": "independent vector tenant"}, "vector-other-tenant")
	if status != 201 {
		test.Fatal("independent tenant", status)
	}
	otherID := other["id"].(string)
	if status, _ := value.admin.call("PUT", "models/vector/tenant-grants", map[string]any{"tenants": []string{value.tenant, otherID}}, ""); status != 200 {
		test.Fatal("independent tenant grant", status)
	}
	status, otherKey := value.admin.call("POST", "tenants/"+otherID+"/keys", KeyInput{Name: "independent vector", Application: "controlled isolation", Enabled: true, Models: []string{"vector"}}, "vector-independent")
	if status != 201 {
		test.Fatal("independent vector key", status)
	}
	if status, _, id := value.gateway("POST", "/v1/embeddings", embeddingsBody("independent tenant"), "", otherKey["key"].(string)); status != 200 || id == "" {
		test.Fatal("independent tenant admission", status)
	}
	if resourceUsage(test, value.governedFixture, tenantPath) != pool {
		test.Fatal("independent tenant consumed original pool", pool)
	}
	if got := resourceUsage(test, value.governedFixture, "tenants/"+otherID); got != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
		test.Fatal("independent tenant settlement", got)
	}
	test.Logf("VECTOR_KEY_ISOLATION keys=2 pool=2 independent_tenant=1 real_http=%t", actual)
}

func TestEmbeddingsRotationNonResetInProcess(test *testing.T) {
	embeddingsRotationNonReset(test, false)
}
func TestEmbeddingsRotationNonResetActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsRotationNonReset(test, true)
}

// embeddingsRotationNonReset closes D6b: rotating a key issues a new secret
// generation without resetting the shared key-level account, window or
// rejection boundary (AC-2.4).
func embeddingsRotationNonReset(test *testing.T, actual bool) {
	test.Parallel()
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	tenantPath := "tenants/" + value.tenant
	keyPath := tenantPath + "/keys/" + value.embeddingsKeyID
	if status, _, _ := value.embed(embeddingsBody("pre-rotation warmup"), ""); status != 200 {
		test.Fatal("rotation warmup", status)
	}
	warm := resourceUsage(test, value.governedFixture, keyPath)
	if warm != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
		test.Fatal("warmup usage", warm)
	}
	status, rotated := value.admin.call("POST", keyPath+"/rotations", map[string]any{"expected_revision": 1, "transition_hours": 1}, "vector-rotation")
	if status != 200 {
		test.Fatal("vector rotation", status)
	}
	// Rotation must not reset the shared key-level account.
	if resourceUsage(test, value.governedFixture, keyPath) != warm || resourceUsage(test, value.governedFixture, tenantPath) != warm {
		test.Fatal("rotation reset usage", warm)
	}
	if status, _ := value.admin.call("PUT", keyPath+"/limits", ResourceLimits{Revision: 1, Hard: true, RPM: ptrInt64(2), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("rotation window limit", status)
	}
	if status, _, id := value.gateway("POST", "/v1/embeddings", embeddingsBody("new generation admitted"), "", rotated["key"].(string)); status != 200 || id == "" {
		test.Fatal("new generation admission", status)
	}
	// Both generations share one key_id window: equality at RPM 2 rejects the
	// old and then the new secret alike.
	vectorReject(test, value, embeddingsBody("old generation beyond window"), "key_rpm_exceeded")
	dispatched := value.hits.Load()
	if status, body, _ := value.gateway("POST", "/v1/embeddings", embeddingsBody("new generation beyond window"), "", rotated["key"].(string)); status != 429 || !bytes.Contains(body, []byte(`"key_rpm_exceeded"`)) {
		test.Fatal("new generation shared boundary", status, string(body))
	}
	if value.hits.Load() != dispatched {
		test.Fatal("new generation rejection dispatched", value.hits.Load(), dispatched)
	}
	if usage := resourceUsage(test, value.governedFixture, keyPath); usage != (ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14}) {
		test.Fatal("rotation generation conservation", usage)
	}
	// The shared fixture legitimately holds two applications, so the
	// single-application assertion targets the rotated key's own record.
	status, entry := value.admin.call("GET", keyPath, nil, "")
	if status != 200 || entry["revision"] != float64(2) || len(entry["generations"].([]any)) != 2 {
		test.Fatal("rotation generation conservation", status, entry["revision"], len(entry["generations"].([]any)))
	}
	test.Logf("VECTOR_ROTATION generations=2 shared_window=2 both_generations_rejected=true real_http=%t", actual)
}

func TestEmbeddingsFailureAccountingInProcess(test *testing.T) {
	embeddingsFailureAccounting(test, false)
}
func TestEmbeddingsFailureAccountingActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsFailureAccounting(test, true)
}

// embeddingsFailureAccounting closes D7: a failing vector upstream settles
// known when it reported usage, stays pending with its full bound when it did
// not, and a client cancel keeps the reservation semantics of the chat entry
// with zero upstream replay (AC-4.2/AC-4.3). Each case owns a fixture so the
// usage numbers below stay exact.
func embeddingsFailureAccounting(test *testing.T, actual bool) {
	test.Parallel()
	test.Run("reported_usage_failure", func(test *testing.T) {
		mode := atomic.Int64{}
		value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
			return vectorUpstream(test, mode.Load, knownUsage)
		})
		mode.Store(9)
		status, body, id := value.embed(embeddingsBody("known failure"), "")
		if status != 502 || !bytes.Contains(body, []byte("upstream_attempts_exhausted")) {
			test.Fatal("known failure status", status, string(body))
		}
		if value.hits.Load() != 3 {
			test.Fatal("temporary failure must cross three candidates", value.hits.Load())
		}
		detail := requestDetail(test, value.governedFixture, id)
		if detail["state"] != "upstream_failed" || detail["error_code"] != "upstream_attempts_exhausted" {
			test.Fatal("known failure evidence", detail["state"], detail["error_code"])
		}
		attempts := detail["attempts"].([]any)
		if len(attempts) != 3 {
			test.Fatal("attempt association", len(attempts))
		}
		for index, raw := range attempts {
			attempt := raw.(map[string]any)
			if attempt["state"] != "upstream_failed" || attempt["error_code"] != "upstream_http_error" || attempt["prompt_tokens"] != float64(7) || attempt["completion_tokens"] != float64(0) || attempt["total_tokens"] != float64(7) {
				test.Fatal("reported attempt usage", index, attempt)
			}
		}
		if detail["pending"] != float64(0) || detail["tokens_reserved"] != float64(0) || detail["fee_reserved"] != "0" {
			test.Fatal("known failure must fully settle", detail["pending"], detail["tokens_reserved"], detail["fee_reserved"])
		}
		entries := detail["charge_entries"].([]any)
		var fee int64
		for _, raw := range entries {
			var amount int64
			fmt.Sscan(raw.(map[string]any)["fee"].(string), &amount)
			fee += amount
		}
		if len(entries) != 3 || fee != 21 {
			test.Fatal("known failure ledger", len(entries), fee)
		}
		if usage := resourceUsage(test, value.governedFixture, "tenants/"+value.tenant); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 21, Fee: 21}) {
			test.Fatal("known failure usage", usage)
		}
		mode.Store(0)
		test.Logf("VECTOR_FAILURE mode=reported_usage attempts=3 settled_tokens=21 pending=0 reserved=0 real_http=%t", actual)
	})
	test.Run("unknown_usage_failure", func(test *testing.T) {
		mode := atomic.Int64{}
		value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
			return vectorUpstream(test, mode.Load, knownUsage)
		})
		mode.Store(10)
		status, body, id := value.embed(embeddingsBody("unknown failure"), "")
		if status != 502 || !bytes.Contains(body, []byte("upstream_attempts_exhausted")) {
			test.Fatal("unknown failure status", status, string(body))
		}
		if value.hits.Load() != 3 {
			test.Fatal("temporary failure must cross three candidates", value.hits.Load())
		}
		detail := requestDetail(test, value.governedFixture, id)
		if detail["state"] != "upstream_failed" || detail["error_code"] != "upstream_attempts_exhausted" {
			test.Fatal("unknown failure evidence", detail["state"], detail["error_code"])
		}
		if len(detail["attempts"].([]any)) != 3 {
			test.Fatal("attempt association", len(detail["attempts"].([]any)))
		}
		// Every attempt settles unknown, so the request keeps one full
		// input+output bound (48) per attempt: 3 x 48 = 144 held, pending.
		if detail["pending"] != float64(3) || detail["tokens_reserved"] != float64(144) || detail["fee_reserved"] != "144" {
			test.Fatal("unknown failure must stay pending", detail["pending"], detail["tokens_reserved"], detail["fee_reserved"])
		}
		if usage := resourceUsage(test, value.governedFixture, "tenants/"+value.tenant); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 144, Reserved: 144, Pending: 3}) {
			test.Fatal("unknown failure usage", usage)
		}
		mode.Store(0)
		test.Logf("VECTOR_FAILURE mode=unknown_usage attempts=3 pending=3 held_tokens=144 real_http=%t", actual)
	})
	test.Run("client_canceled", func(test *testing.T) {
		value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
			return vectorUpstream(test, staticMode(0), knownUsage)
		})
		// Move into the month first: the +1 minute observation below must stay
		// inside the same period so the canceled call's month counters carry
		// over (design risk 1).
		value.clock.Store(time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC).UnixNano())
		value.block, value.entered = make(chan struct{}), make(chan struct{}, 1)
		defer releaseResources(value.governedFixture)
		ctx, cancel := context.WithCancel(context.Background())
		finished := make(chan resourceReceipt, 1)
		go func() { finished <- embedContext(ctx, value, embeddingsBody("canceled embedding"), "") }()
		resourceWait(test, value.entered)
		if usage := resourceUsage(test, value.governedFixture, "tenants/"+value.tenant); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 120, Concurrency: 1, Reserved: 120}) {
			test.Fatal("in-flight vector hold", usage)
		}
		hits := value.hits.Load()
		cancel()
		var receipt resourceReceipt
		select {
		case receipt = <-finished:
			if actual && receipt.err == nil {
				test.Fatal("canceled HTTP call must fail with the canceled context", receipt.status)
			}
		case <-time.After(5 * time.Second):
			test.Fatal("canceled client worker did not finish")
		}
		// The request ID travels with the record; the canceled HTTP response
		// carries no headers, so read it back from the workspace listing.
		recordID := lastGovernedRecord(test, value.governedFixture).ID
		deadline := time.Now().Add(5 * time.Second)
		for {
			status, detail := value.admin.call("GET", "workspace/requests/"+recordID, nil, "")
			if status == 200 && detail["state"] == "canceled" && detail["pending"] == float64(1) {
				if detail["error_code"] != "client_canceled" || len(detail["attempts"].([]any)) != 1 {
					test.Fatal("canceled diagnostic", detail["error_code"], len(detail["attempts"].([]any)))
				}
				break
			}
			if time.Now().After(deadline) {
				test.Fatal("canceled settlement not observable", status, detail["state"])
			}
			time.Sleep(10 * time.Millisecond)
		}
		if value.hits.Load() != hits {
			test.Fatal("cancel replayed upstream", value.hits.Load(), hits)
		}
		// The canceled attempt settles unknown, so the full input+output bound
		// (48) stays held while the concurrency slot is released.
		if usage := resourceUsage(test, value.governedFixture, "tenants/"+value.tenant); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 48, Reserved: 48, Pending: 1}) {
			test.Fatal("canceled reservation hold", usage)
		}
		value.clock.Add(int64(time.Minute))
		if usage := resourceUsage(test, value.governedFixture, "tenants/"+value.tenant); usage != (ResourceUsage{Calls: 1, TPM: 48, Reserved: 48, Pending: 1}) {
			test.Fatal("canceled next-minute conservation", usage)
		}
		test.Logf("VECTOR_CANCEL request_id=%s upstream_hits=1 attempts=1 concurrency_released=true real_http=%t", recordID, actual)
	})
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
	if store.Schema != currentSchema {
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
	if reopened.Schema != currentSchema {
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
	if err != nil || result.Result != "migrated" || result.FromSchema != 4 || result.Schema != currentSchema {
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
	if err != nil || repeat.Result != "already_current" || repeat.Schema != currentSchema {
		test.Fatal("idempotent upgrade", repeat, err)
	}
}

func TestEmbeddingsBudgetCompetitionInProcess(test *testing.T) {
	test.Parallel()
	embeddingsBudgetCompetition(test, false)
}
func TestEmbeddingsBudgetCompetitionActualHTTP(test *testing.T) {
	test.Parallel()
	embeddingsBudgetCompetition(test, true)
}

// embeddingsBudgetCompetition closes D1 for the vector endpoint: five real
// concurrent embeddings calls share a budget that fits exactly one input-bound
// reservation (AC-2.3).
func embeddingsBudgetCompetition(test *testing.T, actual bool) {
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	tenantPath := "tenants/" + value.tenant
	keyPath := tenantPath + "/keys/" + value.embeddingsKeyID
	if status, _ := value.admin.call("PUT", keyPath+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(120), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("embeddings key budget", status)
	}
	value.block, value.entered = make(chan struct{}), make(chan struct{}, 1)
	defer releaseResources(value.governedFixture)
	gate, finished := make(chan struct{}), make(chan resourceReceipt, 5)
	for range 5 {
		go func() {
			<-gate
			finished <- vectorContend(value, value.embeddingsKey)
		}()
	}
	close(gate)
	resourceWait(test, value.entered)
	rejected := map[string]bool{}
	for range 4 {
		receipt := resourceFinish(test, finished, 429)
		if receipt.id == "" || rejected[receipt.id] {
			test.Fatal("distinct embeddings rejection IDs")
		}
		rejected[receipt.id] = true
		rejectEvidence(test, value.governedFixture, receipt.id, "key_budget_exceeded")
	}
	if usage := resourceUsage(test, value.governedFixture, keyPath); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 120, Concurrency: 1, Reserved: 120}) {
		test.Fatal("atomic embeddings reservation", usage)
	}
	if value.hits.Load() != 1 {
		test.Fatal("embeddings rejection dispatched", value.hits.Load())
	}
	releaseResources(value.governedFixture)
	winner := resourceFinish(test, finished, 200)
	if winner.id == "" || rejected[winner.id] || value.hits.Load() != 1 {
		test.Fatal("embeddings winner identity or replay", winner.id, value.hits.Load())
	}
	detail := requestDetail(test, value.governedFixture, winner.id)
	if detail["state"] != "success" || len(detail["attempts"].([]any)) != 1 || len(detail["charge_entries"].([]any)) != 1 {
		test.Fatal("embeddings winner ledger", detail["state"])
	}
	if usage := resourceUsage(test, value.governedFixture, keyPath); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
		test.Fatal("embeddings competition settlement", usage)
	}
	if remaining := meteringRemaining(test, value.governedFixture, keyPath); remaining != "113" {
		test.Fatal("embeddings competition remaining", remaining)
	}
	test.Logf("VECTOR_BUDGET_COMPETITION contenders=5 accepted=1 denied=4 dispatch=1 settled_fee=7 real_http=%t", actual)
}

func TestEmbeddingsBudgetMixedCompetitionInProcess(test *testing.T) {
	test.Parallel()
	embeddingsBudgetMixedCompetition(test, false)
}
func TestEmbeddingsBudgetMixedCompetitionActualHTTP(test *testing.T) {
	test.Parallel()
	embeddingsBudgetMixedCompetition(test, true)
}

// embeddingsBudgetMixedCompetition closes D1 across endpoint kinds: chat,
// streaming chat and embeddings all debit the same key budget, so only one of
// five contenders can enter the upstream (AC-2.4).
func embeddingsBudgetMixedCompetition(test *testing.T, actual bool) {
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	tenantPath := "tenants/" + value.tenant
	keyPath := tenantPath + "/keys/" + value.embeddingsKeyID
	status, model := value.admin.call("GET", "models/governed", nil, "")
	if status != 200 {
		test.Fatal("chat model readback", status)
	}
	if status, _ := value.admin.call("PATCH", "models/governed", map[string]any{"expected_revision": model["revision"], "enabled": true, "candidates": []map[string]any{{"upstream_id": 3, "remote_model": "controlled", "enabled": true, "priority": 1, "weight": 1}}}, ""); status != 200 {
		test.Fatal("chat single candidate", status)
	}
	if status, _ := value.admin.call("PUT", keyPath+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(200), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("mixed key budget", status)
	}
	value.block, value.entered = make(chan struct{}), make(chan struct{}, 1)
	defer releaseResources(value.governedFixture)
	type contender struct {
		path string
		body map[string]any
	}
	contenders := []contender{
		{"/v1/chat/completions", meteringBody(false)},
		{"/v1/chat/completions", meteringBody(true)},
		{"/v1/embeddings", embeddingsBody("mixed contention")},
		{"/v1/chat/completions", meteringBody(false)},
		{"/v1/embeddings", embeddingsBody("mixed contention sibling")},
	}
	gate, finished := make(chan struct{}), make(chan meteringReceipt, len(contenders))
	for _, item := range contenders {
		go func(path string, body map[string]any) {
			<-gate
			finished <- meteringContend(value.governedFixture, path, body, value.embeddingsKey)
		}(item.path, item.body)
	}
	close(gate)
	resourceWait(test, value.entered)
	rejected := map[string]bool{}
	for range len(contenders) - 1 {
		receipt := meteringFinish(test, finished, 429)
		if receipt.id == "" || rejected[receipt.id] {
			test.Fatal("distinct mixed rejection IDs")
		}
		rejected[receipt.id] = true
		rejectEvidence(test, value.governedFixture, receipt.id, "key_budget_exceeded")
	}
	occupied := resourceUsage(test, value.governedFixture, keyPath)
	if occupied.Calls != 1 || occupied.Concurrency != 1 || occupied.Fee != 0 || occupied.Pending != 0 || occupied.RPM != 1 {
		test.Fatal("mixed atomic admission", occupied)
	}
	// Chat reserves 200, embeddings 120; whichever won must be the only hold.
	if occupied.Reserved != 200 && occupied.Reserved != 120 {
		test.Fatal("mixed winner reservation", occupied)
	}
	if occupied.TPM != occupied.Reserved {
		test.Fatal("mixed winner token reserve", occupied)
	}
	if value.hits.Load() != 1 {
		test.Fatal("mixed rejection dispatched", value.hits.Load())
	}
	releaseResources(value.governedFixture)
	winner := meteringFinish(test, finished, 200)
	if winner.id == "" || rejected[winner.id] || value.hits.Load() != 1 {
		test.Fatal("mixed winner identity or replay", winner.id, value.hits.Load())
	}
	detail := requestDetail(test, value.governedFixture, winner.id)
	wantReserved := int64(200)
	if detail["alias"] == "vector" {
		wantReserved = 120
	}
	if occupied.Reserved != wantReserved {
		test.Fatal("mixed winner reservation did not match its endpoint", detail["alias"], occupied.Reserved, wantReserved)
	}
	if usage := resourceUsage(test, value.governedFixture, keyPath); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
		test.Fatal("mixed competition settlement", usage)
	}
	if remaining := meteringRemaining(test, value.governedFixture, keyPath); remaining != "193" {
		test.Fatal("mixed competition remaining", remaining)
	}
	test.Logf("VECTOR_BUDGET_MIXED contenders=5 winner_alias=%v reserved=%d accepted=1 denied=4 real_http=%t", detail["alias"], wantReserved, actual)
}

func TestEmbeddingsBudgetTimeoutInProcess(test *testing.T) {
	test.Parallel()
	embeddingsBudgetTimeout(test, false)
}
func TestEmbeddingsBudgetTimeoutActualHTTP(test *testing.T) {
	test.Parallel()
	embeddingsBudgetTimeout(test, true)
}

// embeddingsBudgetTimeout closes D6 for the vector endpoint: a post-admission
// timeout keeps the unknown bound, releases the concurrency slot, refuses the
// next call until reconciliation and then settles exactly once (AC-3.3).
func embeddingsBudgetTimeout(test *testing.T, actual bool) {
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	tenantPath := "tenants/" + value.tenant
	keyPath := tenantPath + "/keys/" + value.embeddingsKeyID
	if status, _ := value.admin.call("PUT", keyPath+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(127), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("timeout key budget", status)
	}
	value.block, value.entered = make(chan struct{}), make(chan struct{}, 1)
	defer releaseResources(value.governedFixture)
	value.server.Config.TotalTimeout = 2 * time.Second
	status, _, id := value.embed(embeddingsBody("vector timeout"), "")
	if status != 504 || id == "" || value.hits.Load() != 1 {
		test.Fatal("vector timeout receipt", status, value.hits.Load())
	}
	detail := requestDetail(test, value.governedFixture, id)
	if detail["state"] != "timeout" || detail["error_code"] != "request_timeout" || len(detail["attempts"].([]any)) != 1 {
		test.Fatal("vector timeout evidence", detail["state"], detail["error_code"])
	}
	if usage := resourceUsage(test, value.governedFixture, keyPath); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 48, Reserved: 48, Pending: 1}) {
		test.Fatal("vector timeout unknown hold", usage)
	}
	if remaining := meteringRemaining(test, value.governedFixture, keyPath); remaining != "79" {
		test.Fatal("vector timeout remaining", remaining)
	}
	vectorReject(test, value, embeddingsBody("vector timeout competitor"), "key_budget_exceeded")
	reconciliation := map[string]any{"input_tokens": 7, "output_tokens": 0, "reason": "controlled receipt", "evidence": "controlled test only, not supplier evidence", "expected_revision": 1}
	path := "workspace/requests/" + id + "/reconciliations/1"
	for range 2 {
		if status, _ := value.admin.call("POST", path, reconciliation, "vector-timeout-reconcile"); status != 200 {
			test.Fatal("vector timeout reconciliation/replay", status)
		}
	}
	if usage := resourceUsage(test, value.governedFixture, keyPath); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
		test.Fatal("vector timeout reconciliation settlement", usage)
	}
	if remaining := meteringRemaining(test, value.governedFixture, keyPath); remaining != "120" {
		test.Fatal("vector timeout reconciliation remaining", remaining)
	}
	releaseResources(value.governedFixture)
	if status, _, _ := value.embed(embeddingsBody("vector timeout recovered"), ""); status != 200 {
		test.Fatal("vector timeout re-admission", status)
	}
	if usage := resourceUsage(test, value.governedFixture, keyPath); usage != (ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14}) {
		test.Fatal("vector timeout settled usage", usage)
	}
	test.Logf("VECTOR_BUDGET_TIMEOUT status=504 state=timeout attempts=1 reserved=48 remaining=79 reconciled_remaining=120 real_http=%t", actual)
}

func TestEmbeddingsPendingScopeInProcess(test *testing.T) { embeddingsPendingScope(test, false) }
func TestEmbeddingsPendingScopeActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	embeddingsPendingScope(test, true)
}

// embeddingsPendingScope applies the same unresolved-unknown-fee ownership
// rule to the /v1/embeddings admission gate (AC-1.4). The unknown fee comes
// from a controlled HTTP 500 without usage on a single-candidate alias that
// has a published price but no model_bounds row, so its price snapshot records
// max_input=0/max_output=0 without any database edit.
func embeddingsPendingScope(test *testing.T, actual bool) {
	test.Parallel()
	mode := atomic.Int64{}
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, mode.Load, knownUsage)
	})
	tenant := "tenants/" + value.tenant
	if status, _ := value.admin.call("PUT", tenant+"/limits", ResourceLimits{Revision: 1, Hard: true}, ""); status != 200 {
		test.Fatal("clear tenant limits", status)
	}
	if status, _ := value.admin.call("POST", "models", map[string]any{"alias": "vector-unbounded", "kind": "embeddings", "enabled": true, "candidates": []map[string]any{{"upstream_id": 3, "remote_model": "vector-remote", "enabled": true, "priority": 1, "weight": 1}}}, ""); status != 201 {
		test.Fatal("unbounded embeddings alias", status)
	}
	if status, _ := value.admin.call("PUT", "models/vector-unbounded/tenant-grants", map[string]any{"tenants": []string{value.tenant}}, ""); status != 200 {
		test.Fatal("unbounded embeddings grant", status)
	}
	if status, _ := value.admin.call("POST", "models/vector-unbounded/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 3, "cost_input_rate": 1000000, "cost_output_rate": 1000000, "tenant_input_rate": 1000000, "tenant_output_rate": 1000000}}}, "pending-vector-prices"); status != 201 {
		test.Fatal("unbounded embeddings price", status)
	}
	status, issued := value.admin.call("POST", tenant+"/keys", KeyInput{Name: "embedding pending A", Application: "controlled tests", Enabled: true, Models: []string{"vector-unbounded"}}, "pending-vector-a")
	if status != 201 {
		test.Fatal("embedding pending key A", status)
	}
	aKey, aID := issued["key"].(string), issued["id"].(string)
	status, issued = value.admin.call("POST", tenant+"/keys", KeyInput{Name: "embedding pending B", Application: "controlled tests", Enabled: true, Models: []string{"vector"}}, "pending-vector-b")
	if status != 201 {
		test.Fatal("embedding pending key B", status)
	}
	bKey, bID := issued["key"].(string), issued["id"].(string)
	if status, _ := value.admin.call("PUT", tenant+"/keys/"+bID+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(207), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("embedding key B budget", status)
	}
	// Unknown embeddings fee: HTTP 500 without usage on the unbounded alias.
	mode.Store(10)
	beforeHits := value.hits.Load()
	status, payload, unknownID := value.gateway("POST", "/v1/embeddings", embeddingsAliasBody("vector-unbounded"), "", aKey)
	if status != 502 || unknownID == "" || value.hits.Load()-beforeHits != 1 {
		test.Fatalf("unknown embeddings terminal status=%d request_id=%q dispatch_delta=%d body=%s", status, unknownID, value.hits.Load()-beforeHits, strings.TrimSpace(string(payload)))
	}
	detail := requestDetail(test, value.governedFixture, unknownID)
	if detail["pending"] != float64(1) || len(detail["attempts"].([]any)) != 1 {
		test.Fatal("embeddings unknown fee not preserved", detail["pending"], len(detail["attempts"].([]any)))
	}
	if snapshot := detail["price_snapshots"].([]any)[0].(map[string]any); snapshot["max_input"] != float64(0) || snapshot["max_output"] != float64(0) {
		test.Fatal("embeddings unknown fee snapshot must lack a trusted bound", snapshot)
	}
	// B with its own hard budget is not blocked by A's unknown embeddings fee.
	mode.Store(0)
	beforeHits = value.hits.Load()
	status, payload, id := value.embeddingsPendingCall("vector", bKey)
	if status != 200 || id == "" || value.hits.Load()-beforeHits != 1 {
		test.Fatalf("embeddings key B status=%d code=%q dispatch_delta=%d body=%s (want 200; baseline returns 503 unbounded_usage_pending)", status, meteringErrorCode(payload), value.hits.Load()-beforeHits, strings.TrimSpace(string(payload)))
	}
	if got := resourceUsage(test, value.governedFixture, tenant+"/keys/"+bID); got != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
		test.Fatal("embeddings key B known settlement", got)
	}
	if got := resourceUsage(test, value.governedFixture, tenant+"/keys/"+aID); got != (ResourceUsage{Calls: 1, RPM: 1, Pending: 1}) {
		test.Fatal("embeddings key A pending changed by B success", got)
	}
	// The responsible key is blocked for itself.
	if status, _ := value.admin.call("PUT", tenant+"/keys/"+aID+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(207), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("embedding key A budget", status)
	}
	beforeHits = value.hits.Load()
	status, payload, rejectedID := value.embeddingsPendingCall("vector-unbounded", aKey)
	if status != 503 || meteringErrorCode(payload) != "key_unbounded_usage_pending" || rejectedID == "" || value.hits.Load() != beforeHits {
		test.Fatalf("embeddings key self block status=%d code=%q dispatch_delta=%d", status, meteringErrorCode(payload), value.hits.Load()-beforeHits)
	}
	rejectEvidence(test, value.governedFixture, rejectedID, "key_unbounded_usage_pending")
	// A shared tenant hard budget blocks the whole tenant again.
	if status, _ := value.admin.call("PUT", tenant+"/limits", ResourceLimits{Revision: 2, Hard: true, Budget: ptrInt64(1000000), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("embedding tenant budget", status)
	}
	beforeHits = value.hits.Load()
	status, payload, rejectedID = value.embeddingsPendingCall("vector", bKey)
	if status != 503 || meteringErrorCode(payload) != "tenant_unbounded_usage_pending" || rejectedID == "" || value.hits.Load() != beforeHits {
		test.Fatalf("embeddings tenant block status=%d code=%q dispatch_delta=%d", status, meteringErrorCode(payload), value.hits.Load()-beforeHits)
	}
	rejectEvidence(test, value.governedFixture, rejectedID, "tenant_unbounded_usage_pending")
	test.Logf("EMBEDDINGS_PENDING_SCOPE key_isolation=true key_self_block=key_unbounded_usage_pending tenant_shared=tenant_unbounded_usage_pending pending_preserved=true real_http=%t", actual)
}

func embeddingsAliasBody(alias string) map[string]any {
	return map[string]any{"model": alias, "input": "controlled pending vector"}
}

func (fixture *embeddingsFixture) embeddingsPendingCall(alias, secret string) (int, []byte, string) {
	fixture.test.Helper()
	return fixture.gateway("POST", "/v1/embeddings", embeddingsAliasBody(alias), "", secret)
}
