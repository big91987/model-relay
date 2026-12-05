package relay

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type meteringObservation struct {
	MaxTokens           *int64 `json:"max_tokens"`
	MaxCompletionTokens *int64 `json:"max_completion_tokens"`
	Model               string `json:"model"`
	Stream              bool   `json:"stream"`
}

type meteringFixture struct {
	*governedFixture
	mode     atomic.Int64
	observed chan meteringObservation
	canceled chan struct{}
	prefix   chan struct{}
}

func meteringInstallation(test *testing.T, actual bool) *meteringFixture {
	test.Helper()
	value := &meteringFixture{observed: make(chan meteringObservation, 16), canceled: make(chan struct{}, 1), prefix: make(chan struct{}, 1)}
	value.governedFixture = governedInstallationWithHandler(test, actual, func(fixture *governedFixture) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			fixture.hits.Add(1)
			var input meteringObservation
			if json.NewDecoder(request.Body).Decode(&input) != nil {
				test.Error("controlled metering payload decoding")
				writer.WriteHeader(400)
				return
			}
			value.observed <- input
			if value.mode.Load() == 7 {
				<-request.Context().Done()
				value.canceled <- struct{}{}
				return
			}
			if value.mode.Load() == 5 {
				writer.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(writer, terminalChunk)
				writer.(http.Flusher).Flush()
				value.prefix <- struct{}{}
				<-request.Context().Done()
				value.canceled <- struct{}{}
				return
			}
			if fixture.block != nil {
				select {
				case fixture.entered <- struct{}{}:
				default:
				}
				select {
				case <-fixture.block:
				case <-request.Context().Done():
					return
				}
			}
			mode := value.mode.Load()
			// Mode 10 makes the first-priority candidate fail before any
			// response is committed so the failover budget case can observe a
			// pre-commit switch; the remaining candidates answer normally.
			if mode == 10 && strings.Contains(request.URL.Path, "/first/") {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(503)
				fmt.Fprint(writer, `{"error":{"code":"controlled_unavailable"}}`)
				return
			}
			// Modes 8 and 9 commit one valid SSE chunk and then terminate the
			// stream without [DONE]: mode 8 closes the body (EOF), mode 9 sends
			// a further malformed data event. Both must stop as interrupted.
			if mode == 8 || mode == 9 {
				writer.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(writer, terminalChunk)
				writer.(http.Flusher).Flush()
				if mode == 9 {
					fmt.Fprint(writer, "data: {\"error\":{\"code\":\"controlled_interruption\"}}\n\n")
				}
				return
			}
			usage := `"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}`
			if mode == 1 || mode == 3 {
				usage = ""
			} else if mode == 4 {
				usage = `"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":8}`
			} else if mode == 6 {
				usage = `"usage":{"prompt_tokens":3,"completion_tokens":101,"total_tokens":104}`
			}
			if mode == 2 || mode == 3 {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(500)
				fmt.Fprint(writer, `{"error":{"code":"controlled_failure"}`)
				if usage != "" {
					fmt.Fprint(writer, ","+usage)
				}
				fmt.Fprint(writer, "}")
				return
			}
			if input.Stream {
				writer.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(writer, terminalChunk)
				writer.(http.Flusher).Flush()
				if usage != "" {
					fmt.Fprint(writer, `data: {"choices":[],`+usage+"}\n\n")
				}
				fmt.Fprint(writer, "data: [DONE]\n\n")
				return
			}
			writer.Header().Set("Content-Type", "application/json")
			fmt.Fprint(writer, `{"choices":[{"message":{"role":"assistant","content":"controlled"}}]`)
			if usage != "" {
				fmt.Fprint(writer, ","+usage)
			}
			fmt.Fprint(writer, "}")
		})
	})
	if status, _ := value.admin.call("PATCH", "models/governed", map[string]any{"expected_revision": 1, "enabled": true, "candidates": []map[string]any{{"upstream_id": 3, "remote_model": "controlled", "enabled": true, "priority": 1, "weight": 1}}}, ""); status != 200 {
		test.Fatal("metering single candidate", status)
	}
	value.clock.Add(int64(2 * time.Minute))
	return value
}

func meteringBody(stream bool) map[string]any {
	return map[string]any{"model": "governed", "messages": []map[string]string{{"role": "user", "content": "controlled metering input"}}, "stream": stream}
}

func meteringPaths(fixture *governedFixture) (string, string) {
	tenant := "tenants/" + fixture.tenant
	return tenant, tenant + "/keys/" + fixture.keyID
}

func meteringSnapshot(test *testing.T, fixture *governedFixture, path, phase string) ResourceUsage {
	test.Helper()
	status, report := fixture.admin.call("GET", path+"/limits", nil, "")
	var usage ResourceUsage
	encoded, err := json.Marshal(report["usage"])
	if status != 200 || err != nil || json.Unmarshal(encoded, &usage) != nil {
		test.Fatal("metering snapshot", status)
	}
	whitelist, err := json.Marshal(map[string]any{"phase": phase, "scope": path, "limits": report["limits"], "usage": usage, "period": report["period"], "window_utc": fixture.store.now().Format("2006-01-02T15:04"), "window_source": "committed Store.now test seam; not an API minute field", "budget_remaining_micro_usd": report["budget_remaining_micro_usd"], "effective_utc": fixture.store.now().Format(time.RFC3339Nano), "dispatches": fixture.hits.Load()})
	if err != nil {
		test.Fatal("metering evidence encoding", err)
	}
	test.Log("METERING_SNAPSHOT " + string(whitelist))
	return usage
}

func meteringAssert(test *testing.T, fixture *governedFixture, phase string, want ResourceUsage) {
	test.Helper()
	tenant, key := meteringPaths(fixture)
	for _, path := range []string{tenant, key} {
		if got := meteringSnapshot(test, fixture, path, phase); got != want {
			test.Fatalf("%s usage got=%+v want=%+v", phase, got, want)
		}
	}
}

func meteringReject(test *testing.T, fixture *governedFixture, body map[string]any, wantStatus int, wantCode string) {
	test.Helper()
	tenant, key := meteringPaths(fixture)
	beforeTenant, beforeKey := resourceUsage(test, fixture, tenant), resourceUsage(test, fixture, key)
	beforeHits := fixture.hits.Load()
	status, payload, header, id := fixture.generateHeaders(body, "")
	if status != wantStatus || id == "" || fixture.hits.Load() != beforeHits {
		test.Fatal("rejection dispatched or wrong status", status, wantStatus, string(payload))
	}
	rejectWaitAssert(test, fixture, payload, header, wantCode)
	status, detail := fixture.admin.call("GET", "workspace/requests/"+id, nil, "")
	if status != 200 || detail["error_code"] != wantCode || len(detail["attempts"].([]any)) != 0 {
		test.Fatal("same-id rejection evidence", status, detail["error_code"])
	}
	if resourceUsage(test, fixture, tenant) != beforeTenant || resourceUsage(test, fixture, key) != beforeKey {
		test.Fatal("rejection partially debited another dimension or scope")
	}
	test.Logf("METERING_REJECT request_id=%s status=%d code=%s dispatch_delta=0", id, wantStatus, wantCode)
}

func TestMeteringSafetyInProcess(test *testing.T) {
	test.Parallel()
	meteringSafety(test, false)
}
func TestMeteringSafetyActualHTTP(test *testing.T) {
	test.Parallel()
	meteringSafety(test, true)
}

func meteringSafety(test *testing.T, actual bool) {
	for _, trigger := range []string{"tenant_tpm", "key_tpm", "hard_budget"} {
		test.Run(trigger, func(test *testing.T) {
			fixture := meteringInstallation(test, actual)
			tenant, key := meteringPaths(fixture.governedFixture)
			if status, _ := fixture.admin.call("PUT", tenant+"/limits", ResourceLimits{Revision: 1, Hard: true}, ""); status != 200 {
				test.Fatal("clear initial tenant limits", status)
			}
			path, revision := tenant, int64(2)
			limits := ResourceLimits{Revision: revision, Hard: true, TPM: ptrInt64(10000)}
			if trigger == "key_tpm" {
				path, limits.Revision = key, 1
			} else if trigger == "hard_budget" {
				limits.TPM, limits.Budget = nil, ptrInt64(10000)
			}
			if status, _ := fixture.admin.call("PUT", path+"/limits", limits, ""); status != 200 {
				test.Fatal("bounded trigger", status)
			}
			if status, _ := fixture.admin.call("PUT", "models/governed/bounds", map[string]any{"upstream_id": 3, "max_input": 100, "max_output": 64, "evidence": "controlled protocol cap only; not supplier billing proof"}, ""); status != 200 {
				test.Fatal("formal bounds configuration", status)
			}
			for _, stream := range []bool{false, true} {
				for _, field := range []string{"default", "max_tokens", "max_completion_tokens"} {
					body := meteringBody(stream)
					if field != "default" {
						body[field] = 32
					}
					status, id := fixture.generate(body, "")
					if status != 200 {
						test.Fatal("safe generation", field, status)
					}
					observed := <-fixture.observed
					cap := observed.MaxTokens
					if field == "max_completion_tokens" {
						cap = observed.MaxCompletionTokens
						if observed.MaxTokens != nil {
							test.Fatal("conflicting outgoing caps")
						}
					}
					want := int64(32)
					if field == "default" {
						want = 64
					}
					if cap == nil || *cap != want || observed.Stream != stream || observed.Model != "controlled" {
						test.Fatal("actual controlled upstream output limit/mapping", observed)
					}
					status, detail := fixture.admin.call("GET", "workspace/requests/"+id, nil, "")
					if status != 200 || len(detail["attempts"].([]any)) != 1 {
						test.Fatal("same-id bounded dispatch diagnostic", status)
					}
					test.Logf("METERING_CAP request_id=%s trigger=%s stream=%t field=%s effective_cap=%d real_http=%t", id, trigger, stream, field, *cap, actual)
				}
			}
			for _, invalid := range []struct {
				fields map[string]any
				code   string
			}{{map[string]any{"max_tokens": 65}, "unsupported_bounded_request"}, {map[string]any{"max_tokens": 0}, "invalid_request"}, {map[string]any{"max_tokens": 64, "max_completion_tokens": 64}, "unsupported_bounded_request"}, {map[string]any{"n": 2}, "unsupported_bounded_request"}, {map[string]any{"thinking": map[string]any{"type": "disabled"}}, "unsupported_field"}, {map[string]any{"tools": []any{}}, "unsupported_bounded_request"}} {
				body := meteringBody(false)
				for field, value := range invalid.fields {
					body[field] = value
				}
				meteringReject(test, fixture.governedFixture, body, 400, invalid.code)
			}
			meteringAssert(test, fixture.governedFixture, "bounded_complete", ResourceUsage{Calls: 6, RPM: 6, TPM: 42, Fee: 42})
		})
	}
}

func TestMeteringTerminalInProcess(test *testing.T) {
	test.Parallel()
	meteringTerminal(test, false)
}
func TestMeteringTerminalActualHTTP(test *testing.T) {
	test.Parallel()
	meteringTerminal(test, true)
}

func meteringTerminal(test *testing.T, actual bool) {
	for _, scenario := range []struct {
		name   string
		mode   int64
		stream bool
		known  bool
		status int
	}{{"ordinary_known", 0, false, true, 200}, {"sse_known", 0, true, true, 200}, {"ordinary_unknown", 1, false, false, 200}, {"sse_unknown", 1, true, false, 200}, {"failure_known", 2, false, true, 502}, {"failure_unknown", 3, false, false, 502}, {"ordinary_inconsistent", 4, false, false, 200}, {"sse_inconsistent", 4, true, false, 200}} {
		test.Run(scenario.name, func(test *testing.T) {
			fixture := meteringInstallation(test, actual)
			fixture.mode.Store(scenario.mode)
			status, id := fixture.generate(meteringBody(scenario.stream), "terminal-once")
			if status != scenario.status || fixture.hits.Load() != 1 {
				test.Fatal("controlled terminal", status, scenario.status, fixture.hits.Load())
			}
			want := ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Reserved: 200, Pending: 1}
			if scenario.known {
				want.TPM, want.Fee, want.Reserved, want.Pending = 7, 7, 0, 0
			}
			meteringAssert(test, fixture.governedFixture, scenario.name, want)
			status, detail := fixture.admin.call("GET", "workspace/requests/"+id, nil, "")
			if status != 200 || len(detail["attempts"].([]any)) != 1 || len(detail["charge_entries"].([]any)) != 1 {
				test.Fatal("terminal same-id ledger", status)
			}
			entry := detail["charge_entries"].([]any)[0].(map[string]any)
			fee, cost := "0", "0"
			if scenario.known {
				fee, cost = "7", "33"
			}
			if entry["fee"] != fee || entry["cost"] != cost {
				test.Fatal("independent controlled cost/tenant fee", entry["fee"], entry["cost"])
			}
			if status, prior := fixture.generate(meteringBody(scenario.stream), "terminal-once"); status != 409 || prior != id || fixture.hits.Load() != 1 {
				test.Fatal("terminal replay dispatch", status)
			}
			meteringAssert(test, fixture.governedFixture, "duplicate_terminal", want)
		})
	}
}

func TestMeteringWindowsInProcess(test *testing.T) {
	test.Parallel()
	meteringWindows(test, false)
}
func TestMeteringWindowsActualHTTP(test *testing.T) {
	test.Parallel()
	meteringWindows(test, true)
}

func meteringWindows(test *testing.T, actual bool) {
	for _, scope := range []string{"tenant", "key"} {
		for _, dimension := range []string{"rpm", "tpm"} {
			test.Run(scope+"/"+dimension, func(test *testing.T) {
				fixture := meteringInstallation(test, actual)
				tenant, key := meteringPaths(fixture.governedFixture)
				path, revision := tenant, int64(1)
				if scope == "key" {
					path, revision = key, 1
				}
				update := func(value int64) {
					limits := ResourceLimits{Revision: revision, Hard: true, TPM: ptrInt64(10000)}
					if dimension == "rpm" {
						limits.RPM = &value
					} else {
						limits.TPM = &value
					}
					if status, _ := fixture.admin.call("PUT", path+"/limits", limits, ""); status != 200 {
						test.Fatal("window limits", status)
					}
					revision++
				}
				if status, _ := fixture.generate(meteringBody(false), ""); status != 200 {
					test.Fatal("known warmup", status)
				}
				meteringAssert(test, fixture.governedFixture, "warmup", ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7})
				if dimension == "rpm" {
					update(2)
					if status, _ := fixture.generate(meteringBody(false), ""); status != 200 {
						test.Fatal("RPM exact N", status)
					}
					meteringAssert(test, fixture.governedFixture, "rpm_exact", ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14})
					meteringReject(test, fixture.governedFixture, meteringBody(false), 429, scope+"_rpm_exceeded")
					start := time.Unix(0, fixture.clock.Load()).Truncate(time.Minute)
					fixture.clock.Store(start.Add(time.Minute - time.Nanosecond).UnixNano())
					meteringReject(test, fixture.governedFixture, meteringBody(false), 429, scope+"_rpm_exceeded")
					fixture.clock.Store(start.Add(time.Minute).UnixNano())
					meteringAssert(test, fixture.governedFixture, "new_fixed_minute", ResourceUsage{Calls: 2, Fee: 14})
					if status, _ := fixture.generate(meteringBody(true), ""); status != 200 {
						test.Fatal("explicit next-minute request", status)
					}
					meteringAssert(test, fixture.governedFixture, "rpm_recovered", ResourceUsage{Calls: 3, RPM: 1, TPM: 7, Fee: 21})
					return
				}
				update(206)
				meteringReject(test, fixture.governedFixture, meteringBody(false), 429, scope+"_tpm_exceeded")
				update(207)
				fixture.mode.Store(1)
				status, unknownID := fixture.generate(meteringBody(true), "unknown-once")
				if status != 200 {
					test.Fatal("TPM U+B equality", status)
				}
				meteringAssert(test, fixture.governedFixture, "unknown_carry", ResourceUsage{Calls: 2, RPM: 2, TPM: 207, Fee: 7, Reserved: 200, Pending: 1})
				update(406)
				meteringReject(test, fixture.governedFixture, meteringBody(false), 429, scope+"_tpm_exceeded")
				update(407)
				fixture.mode.Store(0)
				if status, _ := fixture.generate(meteringBody(false), ""); status != 200 {
					test.Fatal("TPM U+P+B equality", status)
				}
				meteringAssert(test, fixture.governedFixture, "known_with_pending", ResourceUsage{Calls: 3, RPM: 3, TPM: 214, Fee: 14, Reserved: 200, Pending: 1})
				fixture.clock.Add(int64(time.Minute))
				meteringAssert(test, fixture.governedFixture, "pending_across_minute", ResourceUsage{Calls: 3, TPM: 200, Fee: 14, Reserved: 200, Pending: 1})
				update(399)
				meteringReject(test, fixture.governedFixture, meteringBody(false), 429, scope+"_tpm_exceeded")
				update(400)
				if status, _ := fixture.generate(meteringBody(false), ""); status != 200 {
					test.Fatal("TPM P+B next-minute equality", status)
				}
				reconciliation := map[string]any{"input_tokens": 3, "output_tokens": 4, "reason": "controlled receipt", "evidence": "controlled test only, not supplier evidence", "expected_revision": 1}
				reconcilePath := "workspace/requests/" + unknownID + "/reconciliations/1"
				for range 2 {
					if status, _ := fixture.admin.call("POST", reconcilePath, reconciliation, "resolve-unknown"); status != 200 {
						test.Fatal("append-only reconciliation/replay", status)
					}
					meteringAssert(test, fixture.governedFixture, "reconciled_old_minute", ResourceUsage{Calls: 4, RPM: 1, TPM: 7, Fee: 28})
				}
			})
		}
	}
}

func TestMeteringCompetitionInProcess(test *testing.T) {
	test.Parallel()
	meteringCompetition(test, false)
}
func TestMeteringCompetitionActualHTTP(test *testing.T) {
	test.Parallel()
	meteringCompetition(test, true)
}

func meteringCompetition(test *testing.T, actual bool) {
	for _, pool := range []string{"multi_key", "old_new_generation"} {
		for _, dimension := range []string{"rpm", "tpm"} {
			test.Run(pool+"/"+dimension, func(test *testing.T) {
				fixture := meteringInstallation(test, actual)
				tenant, key := meteringPaths(fixture.governedFixture)
				if status, _ := fixture.generate(meteringBody(false), ""); status != 200 {
					test.Fatal("competition warmup", status)
				}
				secrets := []string{fixture.key}
				otherKeyID := ""
				if pool == "multi_key" {
					status, other := fixture.admin.call("POST", tenant+"/keys", KeyInput{Name: "second metering key", Application: "controlled tests", Enabled: true, Models: []string{"governed"}}, "metering-other-key")
					if status != 201 {
						test.Fatal("second metering key", status)
					}
					secrets = append(secrets, other["key"].(string))
					otherKeyID = other["id"].(string)
				} else {
					status, rotated := fixture.admin.call("POST", key+"/rotations", map[string]any{"expected_revision": 1, "transition_hours": 1}, "metering-rotate")
					if status != 200 {
						test.Fatal("metering rotation", status)
					}
					secrets = append(secrets, rotated["key"].(string))
				}
				path := tenant
				if pool == "old_new_generation" {
					path = key
				}
				limits := ResourceLimits{Revision: 1, Hard: true, TPM: ptrInt64(207)}
				if dimension == "rpm" {
					limits.RPM, limits.TPM = ptrInt64(2), ptrInt64(10000)
				}
				if status, _ := fixture.admin.call("PUT", path+"/limits", limits, ""); status != 200 {
					test.Fatal("shared remaining one admission", status)
				}
				meteringAssert(test, fixture.governedFixture, "rotation_limit_conservation", ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7})
				fixture.block, fixture.entered = make(chan struct{}), make(chan struct{}, 1)
				defer releaseResources(fixture.governedFixture)
				gate, finished := make(chan struct{}), make(chan resourceReceipt, 8)
				remaining := 8
				defer func() {
					releaseResources(fixture.governedFixture)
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
				for index := 0; index < 8; index++ {
					secret := secrets[index%2]
					go func() { <-gate; finished <- resourceGenerate(fixture.governedFixture, secret) }()
				}
				close(gate)
				resourceWait(test, fixture.entered)
				seen := map[string]bool{}
				for range 7 {
					receipt := resourceFinish(test, finished, 429)
					remaining--
					if receipt.id == "" || seen[receipt.id] {
						test.Fatal("distinct concurrent rejection IDs")
					}
					seen[receipt.id] = true
					status, detail := fixture.admin.call("GET", "workspace/requests/"+receipt.id, nil, "")
					scope := "tenant"
					if pool == "old_new_generation" {
						scope = "key"
					}
					if status != 200 || detail["error_code"] != scope+"_"+dimension+"_exceeded" || len(detail["attempts"].([]any)) != 0 {
						test.Fatal("concurrent rejection zero dispatch", status, detail["error_code"])
					}
				}
				occupied := meteringSnapshot(test, fixture.governedFixture, tenant, "contenders_blocked")
				if occupied != (ResourceUsage{Calls: 2, RPM: 2, TPM: 207, Concurrency: 1, Fee: 7, Reserved: 200}) || fixture.hits.Load() != 2 {
					test.Fatal("atomic shared pool overadmitted", occupied, fixture.hits.Load())
				}
				if pool == "old_new_generation" && resourceUsage(test, fixture.governedFixture, key) != occupied {
					test.Fatal("rotated generations did not share stable key")
				}
				if pool == "multi_key" {
					primary := meteringSnapshot(test, fixture.governedFixture, key, "primary_key_blocked")
					secondary := meteringSnapshot(test, fixture.governedFixture, tenant+"/keys/"+otherKeyID, "secondary_key_blocked")
					if primary.Calls+secondary.Calls != 2 || primary.RPM+secondary.RPM != 2 || primary.TPM+secondary.TPM != 207 || primary.Concurrency+secondary.Concurrency != 1 || primary.Fee+secondary.Fee != 7 || primary.Reserved+secondary.Reserved != 200 || primary.Pending+secondary.Pending != 0 {
						test.Fatal("separate keys did not sum to shared tenant pool")
					}
				}
				status, otherTenant := fixture.admin.call("POST", "tenants", map[string]any{"name": "independent metering tenant"}, "metering-other-tenant")
				if status != 201 {
					test.Fatal("independent tenant", status)
				}
				otherID := otherTenant["id"].(string)
				if status, _ := fixture.admin.call("PUT", "models/governed/tenant-grants", map[string]any{"tenants": []string{fixture.tenant, otherID}}, ""); status != 200 {
					test.Fatal("independent tenant model grant", status)
				}
				status, other := fixture.admin.call("POST", "tenants/"+otherID+"/keys", KeyInput{Name: "independent metering", Application: "controlled tests", Enabled: true, Models: []string{"governed"}}, "metering-independent")
				if status != 201 {
					test.Fatal("independent tenant key", status)
				}
				otherFinished := make(chan resourceReceipt, 1)
				go func() { otherFinished <- resourceGenerate(fixture.governedFixture, other["key"].(string)) }()
				resourceWait(test, fixture.entered)
				if resourceUsage(test, fixture.governedFixture, tenant) != occupied {
					test.Fatal("independent tenant consumed original pool")
				}
				releaseResources(fixture.governedFixture)
				accepted := resourceFinish(test, finished, 200)
				remaining--
				if accepted.id == "" || seen[accepted.id] {
					test.Fatal("accepted contender identity")
				}
				resourceFinish(test, otherFinished, 200)
				final := resourceUsage(test, fixture.governedFixture, tenant)
				if final != (ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14}) {
					test.Fatal("competition settlement", final)
				}
				if got := resourceUsage(test, fixture.governedFixture, "tenants/"+otherID); got != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
					test.Fatal("independent metering settlement", got)
				}
				test.Logf("METERING_COMPETITION pool=%s dimension=%s contenders=8 accepted=1 denied=7 independent_tenant=1 real_http=%t", pool, dimension, actual)
			})
		}
	}
}

func TestMeteringBoundViolationInProcess(test *testing.T) {
	test.Parallel()
	meteringBoundViolation(test, false)
}
func TestMeteringBoundViolationActualHTTP(test *testing.T) {
	test.Parallel()
	meteringBoundViolation(test, true)
}

func meteringBoundViolation(test *testing.T, actual bool) {
	fixture := meteringInstallation(test, actual)
	fixture.mode.Store(6)
	if status, _ := fixture.generate(meteringBody(false), ""); status != 200 {
		test.Fatal("controlled provider violation receipt", status)
	}
	meteringAssert(test, fixture.governedFixture, "reported_bound_violation", ResourceUsage{Calls: 1, RPM: 1, TPM: 104, Fee: 104})
	// The violation removed the execution-scoped bound. A request carrying its
	// own max_tokens must still be refused before dispatch: client parameters
	// are not a trusted bound (AC-1.3, retained behavior).
	meteringReject(test, fixture.governedFixture, meteringBody(false), 503, "trusted_bound_required")
	untrusted := meteringBody(false)
	untrusted["max_tokens"] = 100
	meteringReject(test, fixture.governedFixture, untrusted, 503, "trusted_bound_required")
	test.Logf("METERING_BOUND violated_output=101 configured_output=100 next_request_dispatch_delta=0 client_max_tokens_not_trusted=true real_http=%t", actual)
}

func TestMeteringUndispatchedInProcess(test *testing.T) {
	test.Parallel()
	fixture := meteringInstallation(test, false)
	record := Record{ID: randomSecret(16), Time: fixture.store.now().Format(time.RFC3339Nano), KeyID: fixture.keyID, Alias: "governed"}
	encoded, err := json.Marshal(meteringBody(false))
	if err != nil {
		test.Fatal(err)
	}
	payload, _, _, code := validateRequest(encoded)
	if code != "" {
		test.Fatal("undispatched input", code)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := httptest.NewRequest("POST", fixture.origin+"/v1/chat/completions", bytes.NewReader(encoded)).WithContext(ctx)
	request.Header.Set("Authorization", "Bearer "+fixture.key)
	fixture.server.mu.Lock()
	snapshot, err := fixture.server.snapshot("governed")
	fixture.server.mu.Unlock()
	if err != nil || fixture.store.Start(record) != nil {
		test.Fatal("undispatched snapshot/start", err)
	}
	if code, status, _, _ := fixture.store.admit(record, snapshot, contractFor(endpointChat), payload, request); status != 200 || code != "" {
		test.Fatal("undispatched admission", status, code)
	}
	meteringAssert(test, fixture.governedFixture, "admitted_before_dispatch", ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Concurrency: 1, Reserved: 200})
	cancel()
	request = request.WithContext(context.WithValue(request.Context(), gatewayIdentityContextKey{}, gatewayIdentity{
		KeyID: fixture.keyID, OK: true,
		Refresh: func() (string, bool) { return fixture.server.appID(request) },
	}))
	fixture.server.routedGenerate(httptest.NewRecorder(), request, ctx, &record, payload, snapshot, contractFor(endpointChat), func(state, code string) bool {
		record.State, record.Code = state, code
		return fixture.store.Finish(record) == nil
	})
	if record.State != "canceled" || record.Code != "client_canceled" || fixture.hits.Load() != 0 {
		test.Fatal("undispatched cancel must not call upstream", record.State, record.Code)
	}
	meteringAssert(test, fixture.governedFixture, "undispatched_settled", ResourceUsage{Calls: 1, RPM: 1})
	record.State, record.Code = "success", ""
	if fixture.store.Finish(record) != nil {
		test.Fatal("duplicate/late undispatched finish")
	}
	meteringAssert(test, fixture.governedFixture, "late_finish_no_second_release", ResourceUsage{Calls: 1, RPM: 1})
	status, detail := fixture.admin.call("GET", "workspace/requests/"+record.ID, nil, "")
	if status != 200 || detail["state"] != "canceled" || len(detail["attempts"].([]any)) != 0 {
		test.Fatal("late result replaced canceled terminal")
	}
	test.Logf("METERING_UNDISPATCHED request_id=%s calls=1 rpm=1 tpm=0 concurrency=0 fee=0 pending=0 attempts=0 layer=admission_dispatch_contract_not_http", record.ID)
}

func TestMeteringTimeoutInProcess(test *testing.T) {
	test.Parallel()
	meteringTimeout(test, false)
}
func TestMeteringTimeoutActualHTTP(test *testing.T) {
	test.Parallel()
	meteringTimeout(test, true)
}

func meteringTimeout(test *testing.T, actual bool) {
	fixture := meteringInstallation(test, actual)
	fixture.mode.Store(7)
	fixture.server.Config.TotalTimeout = 2 * time.Second
	status, id := fixture.generate(meteringBody(false), "")
	if status != 504 || fixture.hits.Load() != 1 {
		test.Fatal("controlled post-dispatch timeout", status, fixture.hits.Load())
	}
	resourceWait(test, fixture.canceled)
	meteringAssert(test, fixture.governedFixture, "post_dispatch_timeout", ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Reserved: 200, Pending: 1})
	status, detail := fixture.admin.call("GET", "workspace/requests/"+id, nil, "")
	if status != 200 || detail["state"] != "timeout" || detail["error_code"] != "request_timeout" || len(detail["attempts"].([]any)) != 1 {
		test.Fatal("timeout diagnostic", status, detail["state"], detail["error_code"])
	}
	test.Logf("METERING_TIMEOUT request_id=%s status=504 attempts=1 rpm_retained=1 unknown_tokens=200 real_http=%t", id, actual)
}

type meteringCancelWriter struct {
	*httptest.ResponseRecorder
	first chan struct{}
}

func (writer *meteringCancelWriter) Write(data []byte) (int, error) {
	count, err := writer.ResponseRecorder.Write(data)
	if bytes.Contains(data, []byte("controlled")) {
		select {
		case writer.first <- struct{}{}:
		default:
		}
	}
	return count, err
}

func TestMeteringCancellationInProcess(test *testing.T) {
	test.Parallel()
	meteringCancellation(test, false)
}
func TestMeteringCancellationActualHTTP(test *testing.T) {
	test.Parallel()
	meteringCancellation(test, true)
}

func meteringCancellation(test *testing.T, actual bool) {
	fixture := meteringInstallation(test, actual)
	fixture.mode.Store(5)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	body, err := json.Marshal(meteringBody(true))
	if err != nil {
		test.Fatal(err)
	}
	request, err := http.NewRequestWithContext(ctx, "POST", fixture.origin+"/v1/chat/completions", bytes.NewReader(body))
	if err != nil {
		test.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+fixture.key)
	first, finished := make(chan struct{}, 1), make(chan resourceReceipt, 1)
	go func() {
		if !actual {
			writer := &meteringCancelWriter{ResponseRecorder: httptest.NewRecorder(), first: first}
			fixture.server.ServeHTTP(writer, request)
			finished <- resourceReceipt{status: writer.Code, id: writer.Header().Get("X-Request-ID")}
			return
		}
		response, callErr := http.DefaultClient.Do(request)
		if callErr != nil {
			finished <- resourceReceipt{err: callErr}
			return
		}
		defer response.Body.Close()
		reader := bufio.NewReader(response.Body)
		line, readErr := reader.ReadString('\n')
		if readErr != nil || !strings.HasPrefix(line, "data: ") {
			finished <- resourceReceipt{err: fmt.Errorf("SSE first line not observed: %w", readErr)}
			return
		}
		first <- struct{}{}
		io.Copy(io.Discard, reader)
		finished <- resourceReceipt{status: response.StatusCode, id: response.Header.Get("X-Request-ID")}
	}()
	if actual {
		resourceWait(test, first)
	} else {
		resourceWait(test, fixture.prefix)
	}
	meteringAssert(test, fixture.governedFixture, "sse_before_cancel", ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Concurrency: 1, Reserved: 200})
	cancel()
	var receipt resourceReceipt
	select {
	case receipt = <-finished:
		if receipt.err != nil || actual && receipt.status != 200 || receipt.id == "" {
			test.Fatal("cancel client receipt", receipt.status, receipt.err)
		}
	case <-time.After(5 * time.Second):
		test.Fatal("cancel client worker did not finish")
	}
	resourceWait(test, fixture.canceled)
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, detail := fixture.admin.call("GET", "workspace/requests/"+receipt.id, nil, "")
		if status == 200 && detail["state"] == "canceled" && detail["pending"] == float64(1) {
			if detail["error_code"] != "client_canceled" || len(detail["attempts"].([]any)) != 1 {
				test.Fatal("cancel diagnostic", detail["error_code"])
			}
			break
		}
		if time.Now().After(deadline) {
			test.Fatal("canceled settlement not observable", status, detail["state"])
		}
		time.Sleep(10 * time.Millisecond)
	}
	meteringAssert(test, fixture.governedFixture, "sse_cancel_unknown", ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Reserved: 200, Pending: 1})
	if fixture.hits.Load() != 1 {
		test.Fatal("cancel replayed upstream")
	}
	fixture.clock.Add(int64(time.Minute))
	meteringAssert(test, fixture.governedFixture, "cancel_next_minute", ResourceUsage{Calls: 1, TPM: 200, Reserved: 200, Pending: 1})
	test.Logf("METERING_CANCEL request_id=%s first_output_observed=%t upstream_prefix_written=true upstream_context_canceled=true attempts=1 real_http=%t", receipt.id, actual, actual)
}

func TestMeteringMonthWindowInProcess(test *testing.T) {
	test.Parallel()
	meteringMonthWindow(test, false)
}
func TestMeteringMonthWindowActualHTTP(test *testing.T) {
	test.Parallel()
	meteringMonthWindow(test, true)
}

// meteringMonthWindow closes D8 for the calls dimension on both scopes: the
// count window is the natural month, admits up to the equality boundary,
// re-arms from zero after the month rolls over and the fee window follows the
// same period (AC-3.2).
func meteringMonthWindow(test *testing.T, actual bool) {
	for _, scope := range []string{"tenant", "key"} {
		test.Run(scope, func(test *testing.T) {
			fixture := meteringInstallation(test, actual)
			tenant, key := meteringPaths(fixture.governedFixture)
			path := tenant
			if scope == "key" {
				path = key
			}
			calls := int64(2)
			limits := ResourceLimits{Revision: 1, Hard: true, TPM: ptrInt64(10000), Calls: &calls}
			if scope == "tenant" {
				limits.Budget = ptrInt64(10000)
			}
			if status, _ := fixture.admin.call("PUT", path+"/limits", limits, ""); status != 200 {
				test.Fatal("month window limits", status)
			}
			for range 2 {
				if status, _ := fixture.generate(meteringBody(false), ""); status != 200 {
					test.Fatal("month fill", status)
				}
			}
			meteringAssert(test, fixture.governedFixture, "month_exact", ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14})
			meteringReject(test, fixture.governedFixture, meteringBody(false), 429, scope+"_calls_exceeded")
			// Cross the natural month boundary; the same body must be admitted
			// into the fresh period while the minute windows reset with it.
			fixture.clock.Store(time.Date(2026, 11, 1, 0, 2, 0, 0, time.UTC).UnixNano())
			if status, _ := fixture.generate(meteringBody(false), ""); status != 200 {
				test.Fatal("new month admission", status)
			}
			meteringAssert(test, fixture.governedFixture, "new_month_reset", ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7})
			if status, _ := fixture.generate(meteringBody(false), ""); status != 200 {
				test.Fatal("new month equality", status)
			}
			meteringAssert(test, fixture.governedFixture, "new_month_exact", ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14})
			// The limit re-arms in the new month window; it is not a lifetime cap.
			meteringReject(test, fixture.governedFixture, meteringBody(false), 429, scope+"_calls_exceeded")
			test.Logf("METERING_MONTH scope=%s re-armed_after_month_rollover real_http=%t", scope, actual)
		})
	}
}

// meteringReceipt is the chat/embeddings contender result used by the budget
// competition cases. It carries the body so SSE settlement can be checked from
// the same call.
type meteringReceipt struct {
	status  int
	id      string
	payload []byte
	header  http.Header
	err     error
}

// meteringContend issues one gateway request with the given path, body and
// secret. It is safe to call from a goroutine and mirrors resourceGenerate but
// keeps the response body for the stream cases.
func meteringContend(fixture *governedFixture, path string, body any, secret string) meteringReceipt {
	var data []byte
	if raw, ok := body.(json.RawMessage); ok {
		data = raw
	} else {
		data, _ = json.Marshal(body)
	}
	request, err := http.NewRequest("POST", fixture.origin+path, bytes.NewReader(data))
	if err != nil {
		return meteringReceipt{err: err}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+secret)
	var response *http.Response
	if fixture.server.Config.Authority == "127.0.0.1:5544" {
		writer := httptest.NewRecorder()
		fixture.server.ServeHTTP(writer, request)
		response = writer.Result()
	} else {
		response, err = http.DefaultClient.Do(request)
		if err != nil {
			return meteringReceipt{err: err}
		}
	}
	defer response.Body.Close()
	payload, readErr := io.ReadAll(response.Body)
	return meteringReceipt{status: response.StatusCode, id: response.Header.Get("X-Request-ID"), payload: payload, header: response.Header.Clone(), err: readErr}
}

func meteringFinish(test *testing.T, finished <-chan meteringReceipt, status int) meteringReceipt {
	test.Helper()
	select {
	case receipt := <-finished:
		if receipt.err != nil || receipt.status != status {
			test.Fatal("metering contender receipt mismatch", receipt.status, status, receipt.err)
		}
		return receipt
	case <-time.After(5 * time.Second):
		test.Fatal("metering contender did not finish")
		return meteringReceipt{}
	}
}

// meteringRemaining reads the authoritative remaining budget of one scope.
func meteringRemaining(test *testing.T, fixture *governedFixture, path string) string {
	test.Helper()
	status, report := fixture.admin.call("GET", path+"/limits", nil, "")
	remaining, ok := report["budget_remaining_micro_usd"].(string)
	if status != 200 || !ok {
		test.Fatalf("budget remaining unavailable status=%d value=%v", status, report["budget_remaining_micro_usd"])
	}
	return remaining
}

// meteringContextChat issues a cancellable ordinary chat request. The caller
// owns the context so a client cancel races the in-flight dispatch.
func meteringContextChat(ctx context.Context, fixture *governedFixture, body map[string]any) meteringReceipt {
	data, _ := json.Marshal(body)
	request, err := http.NewRequestWithContext(ctx, "POST", fixture.origin+"/v1/chat/completions", bytes.NewReader(data))
	if err != nil {
		return meteringReceipt{err: err}
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+fixture.key)
	if fixture.server.Config.Authority == "127.0.0.1:5544" {
		writer := httptest.NewRecorder()
		fixture.server.ServeHTTP(writer, request)
		return meteringReceipt{status: writer.Code, id: writer.Header().Get("X-Request-ID"), header: writer.Header().Clone()}
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return meteringReceipt{err: err}
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, response.Body)
	return meteringReceipt{status: response.StatusCode, id: response.Header.Get("X-Request-ID"), header: response.Header.Clone()}
}

func meteringAwaitDetail(test *testing.T, fixture *governedFixture, id, state string, pending float64) map[string]any {
	test.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, detail := fixture.admin.call("GET", "workspace/requests/"+id, nil, "")
		if status == 200 && detail["state"] == state && detail["pending"] == pending {
			return detail
		}
		if time.Now().After(deadline) {
			test.Fatalf("request %s did not reach state=%s pending=%v (status=%d state=%v pending=%v)", id, state, pending, status, detail["state"], detail["pending"])
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func meteringGiveKeyBudget(test *testing.T, fixture *governedFixture, budget int64) {
	test.Helper()
	_, key := meteringPaths(fixture)
	// A key created through the console starts with a default limits row at
	// revision 1 (unlike a tenant, whose row is created lazily).
	if status, _ := fixture.admin.call("PUT", key+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(budget), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("key budget configuration", status)
	}
}

func TestMeteringBudgetInFlightInProcess(test *testing.T) {
	test.Parallel()
	meteringBudgetInFlight(test, false)
}
func TestMeteringBudgetInFlightActualHTTP(test *testing.T) {
	test.Parallel()
	meteringBudgetInFlight(test, true)
}

// meteringBudgetInFlight closes D2: a finite hard budget counts both settled
// fees and in-flight reservation, so a second call is refused before dispatch
// and a later call is admitted again after settlement (AC-1.1, AC-1.2).
func meteringBudgetInFlight(test *testing.T, actual bool) {
	test.Run("key_scope", func(test *testing.T) {
		fixture := meteringInstallation(test, actual)
		_, key := meteringPaths(fixture.governedFixture)
		meteringGiveKeyBudget(test, fixture.governedFixture, 207)
		fixture.block, fixture.entered = make(chan struct{}), make(chan struct{}, 1)
		defer releaseResources(fixture.governedFixture)
		finished := make(chan meteringReceipt, 1)
		go func() {
			finished <- meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), fixture.key)
		}()
		resourceWait(test, fixture.entered)
		if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Concurrency: 1, Reserved: 200}) {
			test.Fatal("in-flight key reservation", usage)
		}
		if remaining := meteringRemaining(test, fixture.governedFixture, key); remaining != "7" {
			test.Fatal("in-flight key budget remaining", remaining)
		}
		beforeHits := fixture.hits.Load()
		rejected := meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), fixture.key)
		if rejected.status != 429 || rejected.id == "" || fixture.hits.Load() != beforeHits {
			test.Fatal("budget competitor dispatched or wrong status", rejected.status)
		}
		assertNoWait(test, rejected.payload, rejected.header)
		rejectEvidence(test, fixture.governedFixture, rejected.id, "key_budget_exceeded")
		releaseResources(fixture.governedFixture)
		winner := meteringFinish(test, finished, 200)
		if winner.id == "" {
			test.Fatal("winner identity")
		}
		detail := requestDetail(test, fixture.governedFixture, winner.id)
		if len(detail["attempts"].([]any)) != 1 || len(detail["charge_entries"].([]any)) != 1 {
			test.Fatal("winner ledger", len(detail["attempts"].([]any)), len(detail["charge_entries"].([]any)))
		}
		if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
			test.Fatal("settled key reservation", usage)
		}
		if remaining := meteringRemaining(test, fixture.governedFixture, key); remaining != "200" {
			test.Fatal("settled key budget remaining", remaining)
		}
		if status, _ := fixture.generate(meteringBody(false), ""); status != 200 {
			test.Fatal("budget boundary re-admission", status)
		}
		if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14}) {
			test.Fatal("post-settlement usage", usage)
		}
		if remaining := meteringRemaining(test, fixture.governedFixture, key); remaining != "193" {
			test.Fatal("post-settlement budget remaining", remaining)
		}
		test.Logf("METERING_BUDGET_INFLIGHT scope=key reserved=200 remaining_in_flight=7 denied=key_budget_exceeded reanimated=true real_http=%t", actual)
	})
	test.Run("tenant_scope", func(test *testing.T) {
		fixture := meteringInstallation(test, actual)
		tenant, _ := meteringPaths(fixture.governedFixture)
		if status, _ := fixture.admin.call("PUT", tenant+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(207), TPM: ptrInt64(10000)}, ""); status != 200 {
			test.Fatal("tenant budget configuration", status)
		}
		status, second := fixture.admin.call("POST", tenant+"/keys", KeyInput{Name: "in-flight sibling", Application: "controlled tests", Enabled: true, Models: []string{"governed"}}, "in-flight-sibling")
		if status != 201 {
			test.Fatal("sibling key", status)
		}
		sibling := second["key"].(string)
		fixture.block, fixture.entered = make(chan struct{}), make(chan struct{}, 1)
		defer releaseResources(fixture.governedFixture)
		finished := make(chan meteringReceipt, 1)
		go func() {
			finished <- meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), fixture.key)
		}()
		resourceWait(test, fixture.entered)
		if usage := resourceUsage(test, fixture.governedFixture, tenant); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Concurrency: 1, Reserved: 200}) {
			test.Fatal("in-flight tenant reservation", usage)
		}
		if remaining := meteringRemaining(test, fixture.governedFixture, tenant); remaining != "7" {
			test.Fatal("in-flight tenant budget remaining", remaining)
		}
		beforeHits := fixture.hits.Load()
		rejected := meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), sibling)
		if rejected.status != 429 || rejected.id == "" || fixture.hits.Load() != beforeHits {
			test.Fatal("tenant budget competitor dispatched or wrong status", rejected.status)
		}
		assertNoWait(test, rejected.payload, rejected.header)
		rejectEvidence(test, fixture.governedFixture, rejected.id, "tenant_budget_exceeded")
		releaseResources(fixture.governedFixture)
		meteringFinish(test, finished, 200)
		if usage := resourceUsage(test, fixture.governedFixture, tenant); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
			test.Fatal("tenant settled reservation", usage)
		}
		if remaining := meteringRemaining(test, fixture.governedFixture, tenant); remaining != "200" {
			test.Fatal("tenant settled budget remaining", remaining)
		}
		if admitted := meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), sibling); admitted.status != 200 {
			test.Fatal("tenant budget boundary re-admission", admitted.status)
		}
		if usage := resourceUsage(test, fixture.governedFixture, tenant); usage != (ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14}) {
			test.Fatal("tenant post-settlement usage", usage)
		}
		test.Logf("METERING_BUDGET_INFLIGHT scope=tenant key_unbounded=true reserved=200 remaining_in_flight=7 denied=tenant_budget_exceeded real_http=%t", actual)
	})
}

func TestMeteringBudgetChatCompetitionInProcess(test *testing.T) {
	test.Parallel()
	meteringBudgetChatCompetition(test, false)
}
func TestMeteringBudgetChatCompetitionActualHTTP(test *testing.T) {
	test.Parallel()
	meteringBudgetChatCompetition(test, true)
}

// meteringBudgetChatCompetition closes D1 for chat: five simultaneous calls
// share a budget that fits exactly one reservation, so one enters the upstream
// and four are refused before dispatch (AC-2.1, AC-2.2).
func meteringBudgetChatCompetition(test *testing.T, actual bool) {
	for _, stream := range []bool{false, true} {
		name := "ordinary"
		if stream {
			name = "stream"
		}
		test.Run(name, func(test *testing.T) {
			fixture := meteringInstallation(test, actual)
			_, key := meteringPaths(fixture.governedFixture)
			meteringGiveKeyBudget(test, fixture.governedFixture, 200)
			fixture.block, fixture.entered = make(chan struct{}), make(chan struct{}, 1)
			defer releaseResources(fixture.governedFixture)
			gate, finished := make(chan struct{}), make(chan meteringReceipt, 5)
			for range 5 {
				go func() {
					<-gate
					finished <- meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(stream), fixture.key)
				}()
			}
			close(gate)
			resourceWait(test, fixture.entered)
			rejected := map[string]bool{}
			for range 4 {
				receipt := meteringFinish(test, finished, 429)
				if receipt.id == "" || rejected[receipt.id] {
					test.Fatal("distinct budget rejection IDs")
				}
				rejected[receipt.id] = true
				assertNoWait(test, receipt.payload, receipt.header)
				rejectEvidence(test, fixture.governedFixture, receipt.id, "key_budget_exceeded")
			}
			if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Concurrency: 1, Reserved: 200}) {
				test.Fatal("atomic budget reservation", usage)
			}
			if fixture.hits.Load() != 1 {
				test.Fatal("rejections reached upstream", fixture.hits.Load())
			}
			releaseResources(fixture.governedFixture)
			winner := meteringFinish(test, finished, 200)
			if winner.id == "" || rejected[winner.id] {
				test.Fatal("winner identity")
			}
			if fixture.hits.Load() != 1 {
				test.Fatal("winner replayed upstream", fixture.hits.Load())
			}
			detail := requestDetail(test, fixture.governedFixture, winner.id)
			if detail["state"] != "success" || len(detail["attempts"].([]any)) != 1 || len(detail["charge_entries"].([]any)) != 1 {
				test.Fatal("winner terminal ledger", detail["state"], len(detail["attempts"].([]any)), len(detail["charge_entries"].([]any)))
			}
			if stream {
				if !bytes.Contains(winner.payload, []byte("data: ")) || !bytes.Contains(winner.payload, []byte("[DONE]")) {
					test.Fatal("stream winner body", string(winner.payload))
				}
			}
			if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
				test.Fatal("competition settlement", usage)
			}
			if remaining := meteringRemaining(test, fixture.governedFixture, key); remaining != "193" {
				test.Fatal("competition remaining", remaining)
			}
			test.Logf("METERING_BUDGET_COMPETITION kind=%s contenders=5 accepted=1 denied=4 dispatch=1 settled_fee=7 real_http=%t", name, actual)
		})
	}
}

func TestMeteringBudgetKeyIsolationInProcess(test *testing.T) {
	test.Parallel()
	meteringBudgetKeyIsolation(test, false)
}
func TestMeteringBudgetKeyIsolationActualHTTP(test *testing.T) {
	test.Parallel()
	meteringBudgetKeyIsolation(test, true)
}

// meteringBudgetKeyIsolation closes D3: a rejected sibling does not consume
// another key's quota, and an unbounded key keeps dispatching concurrently
// with the blocked bounded key (AC-2.5).
func meteringBudgetKeyIsolation(test *testing.T, actual bool) {
	fixture := meteringInstallation(test, actual)
	tenant, key := meteringPaths(fixture.governedFixture)
	if status, _ := fixture.admin.call("PUT", tenant+"/limits", ResourceLimits{Revision: 1, Hard: true, Concurrency: ptrInt64(3), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("tenant concurrency ceiling", status)
	}
	meteringGiveKeyBudget(test, fixture.governedFixture, 207)
	status, second := fixture.admin.call("POST", tenant+"/keys", KeyInput{Name: "unbounded sibling", Application: "controlled tests", Enabled: true, Models: []string{"governed"}}, "unbounded-sibling")
	if status != 201 {
		test.Fatal("unbounded sibling key", status)
	}
	sibling, siblingID := second["key"].(string), second["id"].(string)
	fixture.block, fixture.entered = make(chan struct{}), make(chan struct{}, 8)
	defer releaseResources(fixture.governedFixture)
	finished := make(chan meteringReceipt, 8)
	remaining := 3
	defer func() {
		releaseResources(fixture.governedFixture)
		deadline := time.NewTimer(5 * time.Second)
		defer deadline.Stop()
		for remaining > 0 {
			select {
			case <-finished:
				remaining--
			case <-deadline.C:
				test.Error("isolation workers did not drain")
				return
			}
		}
	}()
	go func() {
		finished <- meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), fixture.key)
	}()
	resourceWait(test, fixture.entered)
	denied := meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), fixture.key)
	if denied.status != 429 || denied.id == "" {
		test.Fatal("bounded key second call", denied.status)
	}
	assertNoWait(test, denied.payload, denied.header)
	rejectEvidence(test, fixture.governedFixture, denied.id, "key_budget_exceeded")
	go func() {
		finished <- meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), sibling)
	}()
	resourceWait(test, fixture.entered)
	go func() {
		finished <- meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), sibling)
	}()
	resourceWait(test, fixture.entered)
	pool := resourceUsage(test, fixture.governedFixture, tenant)
	if pool != (ResourceUsage{Calls: 3, RPM: 3, TPM: 600, Concurrency: 3, Reserved: 600}) || fixture.hits.Load() != 3 {
		test.Fatal("cross key in-flight pool", pool, fixture.hits.Load())
	}
	if bounded := resourceUsage(test, fixture.governedFixture, key); bounded != (ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Concurrency: 1, Reserved: 200}) {
		test.Fatal("bounded key usage", bounded)
	}
	if unbounded := resourceUsage(test, fixture.governedFixture, tenant+"/keys/"+siblingID); unbounded != (ResourceUsage{Calls: 2, RPM: 2, TPM: 400, Concurrency: 2, Reserved: 400}) {
		test.Fatal("unbounded sibling usage", unbounded)
	}
	releaseResources(fixture.governedFixture)
	for range 3 {
		receipt := meteringFinish(test, finished, 200)
		remaining--
		if receipt.id == "" {
			test.Fatal("isolation admitted identity")
		}
	}
	if usage := resourceUsage(test, fixture.governedFixture, tenant); usage != (ResourceUsage{Calls: 3, RPM: 3, TPM: 21, Fee: 21}) {
		test.Fatal("isolation settlement", usage)
	}
	if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
		test.Fatal("bounded key settlement", usage)
	}
	if usage := resourceUsage(test, fixture.governedFixture, tenant+"/keys/"+siblingID); usage != (ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14}) {
		test.Fatal("unbounded sibling settlement", usage)
	}
	test.Logf("METERING_BUDGET_KEY_ISOLATION bounded_in_flight=1 sibling_in_flight=2 rejected_consumed=0 real_http=%t", actual)
}

func TestMeteringBudgetTerminalInProcess(test *testing.T) {
	test.Parallel()
	meteringBudgetTerminal(test, false)
}
func TestMeteringBudgetTerminalActualHTTP(test *testing.T) {
	test.Parallel()
	meteringBudgetTerminal(test, true)
}

// meteringBudgetTerminal closes D6 for chat: known cancellation and every
// unknown stream terminal keep the reservation until reconciliation, release
// the concurrency slot, never replay the upstream and are charged once
// (AC-3.1, AC-3.2, AC-3.5).
func meteringBudgetTerminal(test *testing.T, actual bool) {
	test.Run("ordinary_cancel", func(test *testing.T) {
		fixture := meteringInstallation(test, actual)
		_, key := meteringPaths(fixture.governedFixture)
		meteringGiveKeyBudget(test, fixture.governedFixture, 207)
		fixture.mode.Store(7)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		finished := make(chan meteringReceipt, 1)
		go func() {
			finished <- meteringContextChat(ctx, fixture.governedFixture, meteringBody(false))
		}()
		select {
		case <-fixture.observed:
		case <-time.After(5 * time.Second):
			test.Fatal("ordinary cancel dispatch missing")
		}
		if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Concurrency: 1, Reserved: 200}) {
			test.Fatal("in-flight cancel reservation", usage)
		}
		cancel()
		resourceWait(test, fixture.canceled)
		var receipt meteringReceipt
		select {
		case receipt = <-finished:
		case <-time.After(5 * time.Second):
			test.Fatal("cancel worker did not finish")
		}
		id := receipt.id
		if id == "" {
			id = lastGovernedRecord(test, fixture.governedFixture).ID
		}
		detail := meteringAwaitDetail(test, fixture.governedFixture, id, "canceled", 1)
		if detail["error_code"] != "client_canceled" || len(detail["attempts"].([]any)) != 1 {
			test.Fatal("cancel diagnostic", detail["error_code"], len(detail["attempts"].([]any)))
		}
		if fixture.hits.Load() != 1 {
			test.Fatal("cancel replayed upstream", fixture.hits.Load())
		}
		if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Reserved: 200, Pending: 1}) {
			test.Fatal("canceled reservation hold", usage)
		}
		if remaining := meteringRemaining(test, fixture.governedFixture, key); remaining != "7" {
			test.Fatal("canceled budget remaining", remaining)
		}
		beforeHits := fixture.hits.Load()
		if rejected := meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), fixture.key); rejected.status != 429 || fixture.hits.Load() != beforeHits {
			test.Fatal("canceled hold must reject competitor", rejected.status)
		} else {
			assertNoWait(test, rejected.payload, rejected.header)
			rejectEvidence(test, fixture.governedFixture, rejected.id, "key_budget_exceeded")
		}
		reconciliation := map[string]any{"input_tokens": 3, "output_tokens": 4, "reason": "controlled receipt", "evidence": "controlled test only, not supplier evidence", "expected_revision": 1}
		path := "workspace/requests/" + id + "/reconciliations/1"
		for range 2 {
			if status, _ := fixture.admin.call("POST", path, reconciliation, "cancel-reconcile"); status != 200 {
				test.Fatal("cancel reconciliation/replay", status)
			}
		}
		if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
			test.Fatal("cancel reconciliation settlement", usage)
		}
		if remaining := meteringRemaining(test, fixture.governedFixture, key); remaining != "200" {
			test.Fatal("cancel reconciliation remaining", remaining)
		}
		fixture.mode.Store(0)
		if status, _ := fixture.generate(meteringBody(false), ""); status != 200 {
			test.Fatal("post-cancel re-admission", status)
		}
		if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14}) {
			test.Fatal("post-cancel settled usage", usage)
		}
		test.Logf("METERING_BUDGET_TERMINAL kind=ordinary_cancel state=canceled reserved_until_reconcile=200 replays=1 real_http=%t", actual)
	})
	for _, scenario := range []struct {
		name   string
		mode   int64
		stream bool
		status int
		state  string
		code   string
	}{
		{"stream_timeout", 7, true, 504, "timeout", "request_timeout"},
		{"stream_eof_after_first_byte", 8, true, 200, "stream_interrupted", "upstream_protocol_error"},
		{"stream_error_after_first_byte", 9, true, 200, "stream_interrupted", "upstream_protocol_error"},
	} {
		test.Run(scenario.name, func(test *testing.T) {
			fixture := meteringInstallation(test, actual)
			_, key := meteringPaths(fixture.governedFixture)
			meteringGiveKeyBudget(test, fixture.governedFixture, 207)
			fixture.mode.Store(scenario.mode)
			if scenario.mode == 7 {
				fixture.server.Config.TotalTimeout = 2 * time.Second
			}
			status, id := fixture.generate(meteringBody(scenario.stream), "")
			if status != scenario.status || id == "" || fixture.hits.Load() != 1 {
				test.Fatal("stream terminal receipt", status, scenario.status, fixture.hits.Load())
			}
			if scenario.mode == 7 {
				resourceWait(test, fixture.canceled)
			}
			detail := requestDetail(test, fixture.governedFixture, id)
			if detail["state"] != scenario.state || detail["error_code"] != scenario.code || len(detail["attempts"].([]any)) != 1 {
				test.Fatal("stream terminal evidence", detail["state"], detail["error_code"], len(detail["attempts"].([]any)))
			}
			if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Reserved: 200, Pending: 1}) {
				test.Fatal("stream unknown reservation", usage)
			}
			if remaining := meteringRemaining(test, fixture.governedFixture, key); remaining != "7" {
				test.Fatal("stream terminal budget remaining", remaining)
			}
			beforeHits := fixture.hits.Load()
			if rejected := meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), fixture.key); rejected.status != 429 || fixture.hits.Load() != beforeHits {
				test.Fatal("stream terminal hold must reject competitor", rejected.status)
			} else {
				assertNoWait(test, rejected.payload, rejected.header)
				rejectEvidence(test, fixture.governedFixture, rejected.id, "key_budget_exceeded")
			}
			reconciliation := map[string]any{"input_tokens": 3, "output_tokens": 4, "reason": "controlled receipt", "evidence": "controlled test only, not supplier evidence", "expected_revision": 1}
			path := "workspace/requests/" + id + "/reconciliations/1"
			for range 2 {
				if status, _ := fixture.admin.call("POST", path, reconciliation, "stream-terminal-reconcile"); status != 200 {
					test.Fatal("stream terminal reconciliation/replay", status)
				}
			}
			if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
				test.Fatal("stream terminal reconciliation settlement", usage)
			}
			if remaining := meteringRemaining(test, fixture.governedFixture, key); remaining != "200" {
				test.Fatal("stream terminal reconciliation remaining", remaining)
			}
			fixture.mode.Store(0)
			if status, _ := fixture.generate(meteringBody(scenario.stream), ""); status != 200 {
				test.Fatal("stream terminal re-admission", status)
			}
			if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14}) {
				test.Fatal("stream terminal settled usage", usage)
			}
			test.Logf("METERING_BUDGET_TERMINAL kind=%s status=%d state=%s code=%s attempts=1 concurrency_released=true real_http=%t", scenario.name, scenario.status, scenario.state, scenario.code, actual)
		})
	}
}

func TestMeteringBudgetFailoverInProcess(test *testing.T) {
	test.Parallel()
	meteringBudgetFailover(test, false)
}
func TestMeteringBudgetFailoverActualHTTP(test *testing.T) {
	test.Parallel()
	meteringBudgetFailover(test, true)
}

// meteringBudgetFailover closes D5: a pre-commit candidate failure keeps its
// own unknown reservation while the next candidate succeeds, every attempt is
// charged at most once and reconciliation restores the admission boundary
// (AC-3.4).
func meteringBudgetFailover(test *testing.T, actual bool) {
	fixture := meteringInstallation(test, actual)
	_, key := meteringPaths(fixture.governedFixture)
	status, model := fixture.admin.call("GET", "models/governed", nil, "")
	if status != 200 {
		test.Fatal("model readback", status)
	}
	candidates := []map[string]any{
		{"upstream_id": 1, "remote_model": "controlled", "enabled": true, "priority": 3, "weight": 1},
		{"upstream_id": 2, "remote_model": "controlled", "enabled": true, "priority": 2, "weight": 1},
	}
	if status, _ := fixture.admin.call("PATCH", "models/governed", map[string]any{"expected_revision": model["revision"], "enabled": true, "candidates": candidates}, ""); status != 200 {
		test.Fatal("two candidate configuration", status)
	}
	meteringGiveKeyBudget(test, fixture.governedFixture, 414)
	fixture.mode.Store(10)
	status, id := fixture.generate(meteringBody(false), "")
	if status != 200 || id == "" || fixture.hits.Load() != 2 {
		test.Fatal("failover receipt", status, fixture.hits.Load())
	}
	detail := requestDetail(test, fixture.governedFixture, id)
	if detail["state"] != "success" || len(detail["attempts"].([]any)) != 2 {
		test.Fatal("failover attempts", detail["state"], len(detail["attempts"].([]any)))
	}
	attempts := detail["attempts"].([]any)
	if attempts[0].(map[string]any)["state"] != "upstream_failed" || attempts[0].(map[string]any)["error_code"] != "upstream_http_error" {
		test.Fatal("first attempt terminal", attempts[0])
	}
	entries := detail["charge_entries"].([]any)
	if len(entries) != 2 || entries[0].(map[string]any)["fee"] != "0" || entries[1].(map[string]any)["fee"] != "7" {
		test.Fatal("per attempt ledger once", entries)
	}
	if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 207, Reserved: 200, Pending: 1, Fee: 7}) {
		test.Fatal("failover unknown carry", usage)
	}
	if remaining := meteringRemaining(test, fixture.governedFixture, key); remaining != "207" {
		test.Fatal("failover budget remaining", remaining)
	}
	reconciliation := map[string]any{"input_tokens": 3, "output_tokens": 4, "reason": "controlled receipt", "evidence": "controlled test only, not supplier evidence", "expected_revision": 1}
	path := "workspace/requests/" + id + "/reconciliations/1"
	for range 2 {
		if status, _ := fixture.admin.call("POST", path, reconciliation, "failover-reconcile"); status != 200 {
			test.Fatal("failover reconciliation/replay", status)
		}
	}
	detail = requestDetail(test, fixture.governedFixture, id)
	if detail["pending"] != float64(0) || detail["fee_reserved"] != "0" {
		test.Fatal("failover reconciliation release", detail["pending"], detail["fee_reserved"])
	}
	if len(detail["charge_entries"].([]any)) != 3 {
		test.Fatal("failover reconciliation append", len(detail["charge_entries"].([]any)))
	}
	if usage := resourceUsage(test, fixture.governedFixture, key); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 14, Fee: 14}) {
		test.Fatal("failover reconciled usage", usage)
	}
	if remaining := meteringRemaining(test, fixture.governedFixture, key); remaining != "400" {
		test.Fatal("failover reconciled remaining", remaining)
	}
	// The first candidate may still be cooling down after its 503, so the
	// re-admission only needs to prove it actually dispatched again.
	beforeHits := fixture.hits.Load()
	if status, _ := fixture.generate(meteringBody(false), ""); status != 200 {
		test.Fatal("failover boundary re-admission", status)
	}
	if fixture.hits.Load() <= beforeHits {
		test.Fatal("failover re-admission did not dispatch", fixture.hits.Load(), beforeHits)
	}
	test.Logf("METERING_BUDGET_FAILOVER attempts=2 first_unknown_hold=200 second_fee=7 reconciled_fee=14 remaining=400 real_http=%t", actual)
}

// feeBudgetScope is the single rule that decides which hard fee budget can be
// exhausted by unresolved unknown fees. The table fixes the tenant-first
// precedence, the key-only fallback, the soft-budget and TPM exclusions and the
// nil-budget exclusion without touching the database.
func TestPendingBudgetScope(test *testing.T) {
	cases := []struct {
		name   string
		tenant ResourceLimits
		key    ResourceLimits
		want   string
	}{
		{"tenant_hard_wins_over_key_hard", ResourceLimits{Hard: true, Budget: ptrInt64(1000)}, ResourceLimits{Hard: true, Budget: ptrInt64(2000)}, "tenant"},
		{"key_hard_only", ResourceLimits{Hard: true}, ResourceLimits{Hard: true, Budget: ptrInt64(2000)}, "key"},
		{"tenant_soft_budget_is_not_a_hard_commitment", ResourceLimits{Hard: false, Budget: ptrInt64(1000)}, ResourceLimits{Hard: true}, ""},
		{"key_soft_budget_is_not_a_hard_commitment", ResourceLimits{Hard: true}, ResourceLimits{Hard: false, Budget: ptrInt64(2000)}, ""},
		{"tpm_only_never_owns_the_pending_block", ResourceLimits{Hard: true, TPM: ptrInt64(100)}, ResourceLimits{Hard: true, TPM: ptrInt64(100)}, ""},
		{"hard_without_budget_is_not_a_fee_commitment", ResourceLimits{Hard: true}, ResourceLimits{Hard: true}, ""},
		{"tenant_nil_budget_falls_back_to_key", ResourceLimits{Hard: true}, ResourceLimits{Hard: true, Budget: ptrInt64(2000)}, "key"},
	}
	for _, item := range cases {
		test.Run(item.name, func(test *testing.T) {
			if got := feeBudgetScope(item.tenant, item.key); got != item.want {
				test.Fatalf("feeBudgetScope(%+v,%+v)=%q want=%q", item.tenant, item.key, got, item.want)
			}
		})
	}
}

func TestMeteringPendingScopeInProcess(test *testing.T) {
	test.Parallel()
	meteringPendingScope(test, false)
}
func TestMeteringPendingScopeActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	test.Parallel()
	meteringPendingScope(test, true)
}

// pendingScopeFixture builds the #186 reproduction with the formal product
// entry points only: the tenant has no hard fee budget, the "unbounded" alias
// has a published price but no model_bounds row, and the controlled upstream
// answers 200 without a usage object. The successful call therefore settles
// with pending=1 and a price snapshot of max_input=0/max_output=0, which is
// exactly the unresolved unknown fee the baseline treated as tenant-wide.
type pendingScopeFixture struct {
	*meteringFixture
	aKey, aID string
	bKey, bID string
	pendingID string
}

func pendingChatBody(alias string) map[string]any {
	return map[string]any{"model": alias, "messages": []map[string]string{{"role": "user", "content": "controlled pending scope input"}}}
}

func meteringErrorCode(payload []byte) string {
	var envelope struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(payload, &envelope) != nil {
		return ""
	}
	return envelope.Error.Code
}

func pendingScopeInstallation(test *testing.T, actual bool) *pendingScopeFixture {
	test.Helper()
	fixture := &pendingScopeFixture{meteringFixture: meteringInstallation(test, actual)}
	tenant := "tenants/" + fixture.tenant
	// No tenant hard fee budget, no tenant TPM: the baseline pending block is
	// then driven only by the requesting key's own hard budget.
	if status, _ := fixture.admin.call("PUT", tenant+"/limits", ResourceLimits{Revision: 1, Hard: true}, ""); status != 200 {
		test.Fatal("clear tenant limits", status)
	}
	if status, _ := fixture.admin.call("POST", "models", map[string]any{"alias": "unbounded", "enabled": true, "candidates": []map[string]any{{"upstream_id": 3, "remote_model": "controlled", "enabled": true, "priority": 1, "weight": 1}}}, ""); status != 201 {
		test.Fatal("unbounded alias", status)
	}
	if status, _ := fixture.admin.call("PUT", "models/unbounded/tenant-grants", map[string]any{"tenants": []string{fixture.tenant}}, ""); status != 200 {
		test.Fatal("unbounded tenant grant", status)
	}
	if status, _ := fixture.admin.call("POST", "models/unbounded/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 3, "cost_input_rate": 1000000, "cost_output_rate": 1000000, "tenant_input_rate": 1000000, "tenant_output_rate": 1000000}}}, "pending-unbounded-prices"); status != 201 {
		test.Fatal("unbounded price", status)
	}
	status, issued := fixture.admin.call("POST", tenant+"/keys", KeyInput{Name: "pending A", Application: "controlled tests", Enabled: true, Models: []string{"unbounded"}}, "pending-key-a")
	if status != 201 {
		test.Fatal("pending key A", status)
	}
	fixture.aKey, fixture.aID = issued["key"].(string), issued["id"].(string)
	status, issued = fixture.admin.call("POST", tenant+"/keys", KeyInput{Name: "pending B", Application: "controlled tests", Enabled: true, Models: []string{"governed", "unbounded"}}, "pending-key-b")
	if status != 201 {
		test.Fatal("pending key B", status)
	}
	fixture.bKey, fixture.bID = issued["key"].(string), issued["id"].(string)
	// B owns an independent hard budget with ample balance.
	if status, _ := fixture.admin.call("PUT", tenant+"/keys/"+fixture.bID+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(207), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("key B budget", status)
	}
	// A's unknown call: 200 without usage while admission had no trusted bound,
	// so the snapshot has max_input=0/max_output=0 and the fee stays pending.
	fixture.mode.Store(1)
	receipt := meteringContend(fixture.governedFixture, "/v1/chat/completions", pendingChatBody("unbounded"), fixture.aKey)
	fixture.mode.Store(0)
	if receipt.err != nil || receipt.status != 200 || receipt.id == "" {
		test.Fatalf("unknown-fee admission status=%d request_id=%q err=%v body=%s", receipt.status, receipt.id, receipt.err, strings.TrimSpace(string(receipt.payload)))
	}
	fixture.pendingID = receipt.id
	detail := requestDetail(test, fixture.governedFixture, fixture.pendingID)
	if detail["pending"] != float64(1) || detail["fee_reserved"] != "0" || len(detail["attempts"].([]any)) != 1 || len(detail["charge_entries"].([]any)) != 1 {
		test.Fatal("unknown fee was not preserved as pending", detail["pending"], detail["fee_reserved"], len(detail["attempts"].([]any)), len(detail["charge_entries"].([]any)))
	}
	if entry := detail["charge_entries"].([]any)[0].(map[string]any); entry["fee"] != "0" {
		test.Fatal("unknown fee must not be booked as known zero", entry["fee"])
	}
	if snapshot := detail["price_snapshots"].([]any)[0].(map[string]any); snapshot["max_input"] != float64(0) || snapshot["max_output"] != float64(0) {
		test.Fatal("unknown fee snapshot must lack a trusted bound", snapshot)
	}
	if got := resourceUsage(test, fixture.governedFixture, tenant+"/keys/"+fixture.aID); got != (ResourceUsage{Calls: 1, RPM: 1, Pending: 1}) {
		test.Fatal("pending key usage", got)
	}
	test.Logf("PENDING_SCOPE_FIXTURE request_id=%s key_a=%s key_b=%s pending=1 max_input=0 max_output=0 real_http=%t", fixture.pendingID, fixture.aID, fixture.bID, actual)
	return fixture
}

// pendingReject issues one admission through the gateway with an explicit key
// secret and checks the scope-qualified 503, zero dispatch, the same-id
// rejected record and unchanged tenant usage.
func pendingReject(test *testing.T, fixture *governedFixture, body map[string]any, secret, wantCode, wantKeyID string) meteringReceipt {
	test.Helper()
	tenant, _ := meteringPaths(fixture)
	beforeTenant := resourceUsage(test, fixture, tenant)
	beforeHits := fixture.hits.Load()
	receipt := meteringContend(fixture, "/v1/chat/completions", body, secret)
	code := meteringErrorCode(receipt.payload)
	if receipt.status != 503 || receipt.id == "" || code != wantCode {
		test.Fatalf("pending rejection status=%d code=%q request_id=%q want_code=%s body=%s", receipt.status, code, receipt.id, wantCode, strings.TrimSpace(string(receipt.payload)))
	}
	if delta := fixture.hits.Load() - beforeHits; delta != 0 {
		test.Fatalf("pending rejection dispatched upstream delta=%d", delta)
	}
	detail := requestDetail(test, fixture, receipt.id)
	if detail["error_code"] != wantCode || detail["state"] != "rejected" || len(detail["attempts"].([]any)) != 0 || detail["key_id"] != wantKeyID {
		test.Fatal("pending rejection evidence", detail["error_code"], detail["state"], len(detail["attempts"].([]any)), detail["key_id"])
	}
	if got := resourceUsage(test, fixture, tenant); got != beforeTenant {
		test.Fatal("pending rejection mutated tenant usage", got, beforeTenant)
	}
	assertNoWait(test, receipt.payload, receipt.header)
	test.Logf("PENDING_REJECT request_id=%s key_id=%s status=503 code=%s dispatch_delta=0", receipt.id, wantKeyID, wantCode)
	return receipt
}

func meteringPendingScope(test *testing.T, actual bool) {
	test.Run("key_isolation", func(test *testing.T) {
		fixture := pendingScopeInstallation(test, actual)
		beforeHits := fixture.hits.Load()
		receipt := meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), fixture.bKey)
		if receipt.err != nil || receipt.status != 200 || receipt.id == "" {
			test.Fatalf("key B admission status=%d request_id=%q code=%q err=%v (want 200, baseline returns 503 unbounded_usage_pending)", receipt.status, receipt.id, meteringErrorCode(receipt.payload), receipt.err)
		}
		if delta := fixture.hits.Load() - beforeHits; delta != 1 {
			test.Fatalf("key B dispatch delta=%d want=1", delta)
		}
		if got := resourceUsage(test, fixture.governedFixture, "tenants/"+fixture.tenant+"/keys/"+fixture.bID); got != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
			test.Fatal("key B known settlement", got)
		}
		if got := resourceUsage(test, fixture.governedFixture, "tenants/"+fixture.tenant+"/keys/"+fixture.aID); got != (ResourceUsage{Calls: 1, RPM: 1, Pending: 1}) {
			test.Fatal("key A pending changed by B success", got)
		}
		if got := resourceUsage(test, fixture.governedFixture, "tenants/"+fixture.tenant); got != (ResourceUsage{Calls: 2, RPM: 2, TPM: 7, Fee: 7, Pending: 1}) {
			test.Fatal("tenant usage after isolated success", got)
		}
		detail := requestDetail(test, fixture.governedFixture, fixture.pendingID)
		if detail["pending"] != float64(1) || detail["fee_reserved"] != "0" {
			test.Fatal("key A unknown fee was mutated", detail["pending"], detail["fee_reserved"])
		}
		test.Logf("PENDING_SCOPE key_isolation key_b_status=200 key_b_dispatch=1 key_a_pending=1 key_a_unchanged=true real_http=%t", actual)
	})
	test.Run("key_self_block", func(test *testing.T) {
		fixture := pendingScopeInstallation(test, actual)
		keyA := "tenants/" + fixture.tenant + "/keys/" + fixture.aID
		if status, _ := fixture.admin.call("PUT", keyA+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(207), TPM: ptrInt64(10000)}, ""); status != 200 {
			test.Fatal("key A budget", status)
		}
		pendingReject(test, fixture.governedFixture, pendingChatBody("unbounded"), fixture.aKey, "key_unbounded_usage_pending", fixture.aID)
		receipt := meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), fixture.bKey)
		if receipt.status != 200 {
			test.Fatal("key B must stay usable while A is self-blocked", receipt.status, meteringErrorCode(receipt.payload))
		}
		if got := resourceUsage(test, fixture.governedFixture, keyA); got != (ResourceUsage{Calls: 1, RPM: 1, Pending: 1}) {
			test.Fatal("key A usage after self block", got)
		}
		test.Logf("PENDING_SCOPE key_self_block code=key_unbounded_usage_pending dispatch_delta=0 key_b_status=200 real_http=%t", actual)
	})
	test.Run("tenant_shared_and_reconcile", func(test *testing.T) {
		fixture := pendingScopeInstallation(test, actual)
		tenant := "tenants/" + fixture.tenant
		if status, _ := fixture.admin.call("PUT", tenant+"/limits", ResourceLimits{Revision: 2, Hard: true, Budget: ptrInt64(1000000), TPM: ptrInt64(10000)}, ""); status != 200 {
			test.Fatal("tenant shared budget", status)
		}
		pendingReject(test, fixture.governedFixture, meteringBody(false), fixture.bKey, "tenant_unbounded_usage_pending", fixture.bID)
		// The tenant-scoped block must not leak into another tenant's hard
		// budget: that tenant owns no unknown fee.
		status, other := fixture.admin.call("POST", "tenants", map[string]any{"name": "independent pending tenant"}, "pending-other-tenant")
		if status != 201 {
			test.Fatal("independent pending tenant", status)
		}
		otherID := other["id"].(string)
		if status, _ := fixture.admin.call("PUT", "models/governed/tenant-grants", map[string]any{"tenants": []string{fixture.tenant, otherID}}, ""); status != 200 {
			test.Fatal("independent pending grant", status)
		}
		status, otherKey := fixture.admin.call("POST", "tenants/"+otherID+"/keys", KeyInput{Name: "independent pending key", Application: "controlled tests", Enabled: true, Models: []string{"governed"}}, "pending-other-key")
		if status != 201 {
			test.Fatal("independent pending key", status)
		}
		if status, _ := fixture.admin.call("PUT", "tenants/"+otherID+"/limits", ResourceLimits{Hard: true, Budget: ptrInt64(1000000), TPM: ptrInt64(10000)}, ""); status != 200 {
			test.Fatal("independent pending budget", status)
		}
		otherHits := fixture.hits.Load()
		otherReceipt := meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), otherKey["key"].(string))
		if otherReceipt.status != 200 || fixture.hits.Load()-otherHits != 1 {
			test.Fatal("tenant-level pending block leaked into another tenant", otherReceipt.status, meteringErrorCode(otherReceipt.payload))
		}
		reconciliation := map[string]any{"input_tokens": 3, "output_tokens": 4, "reason": "controlled receipt", "evidence": "controlled test only, not supplier evidence", "expected_revision": 1}
		path := "workspace/requests/" + fixture.pendingID + "/reconciliations/1"
		for range 2 {
			if status, _ := fixture.admin.call("POST", path, reconciliation, "pending-scope-reconcile"); status != 200 {
				test.Fatal("pending reconciliation/replay", status)
			}
		}
		detail := requestDetail(test, fixture.governedFixture, fixture.pendingID)
		if detail["pending"] != float64(0) || detail["fee_reserved"] != "0" {
			test.Fatal("reconciliation did not release the unknown fee", detail["pending"], detail["fee_reserved"])
		}
		if len(detail["charge_entries"].([]any)) != 2 {
			test.Fatal("reconciliation ledger append count", len(detail["charge_entries"].([]any)))
		}
		if got := resourceUsage(test, fixture.governedFixture, tenant+"/keys/"+fixture.aID); got != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
			test.Fatal("reconciled key A usage", got)
		}
		// A stale revision must conflict without touching the ledger.
		stale := map[string]any{"input_tokens": 9, "output_tokens": 9, "reason": "controlled stale", "evidence": "controlled test only, not supplier evidence", "expected_revision": 1}
		if status, _ := fixture.admin.call("POST", path, stale, "pending-scope-stale"); status != 409 {
			test.Fatal("stale reconciliation revision", status)
		}
		if got := resourceUsage(test, fixture.governedFixture, tenant+"/keys/"+fixture.aID); got != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
			test.Fatal("stale reconciliation changed the ledger", got)
		}
		receipt := meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), fixture.bKey)
		if receipt.status != 200 {
			test.Fatal("key B not re-admitted after reconciliation", receipt.status, meteringErrorCode(receipt.payload))
		}
		test.Logf("PENDING_SCOPE tenant_shared_and_reconcile code=tenant_unbounded_usage_pending dispatch_delta=0 overseas_tenant_status=200 reconciled_fee=7 replay_no_double_fee=true stale_conflict=true key_b_recovered=true real_http=%t", actual)
	})
	test.Run("soft_budget_no_block", func(test *testing.T) {
		fixture := pendingScopeInstallation(test, actual)
		tenant := "tenants/" + fixture.tenant
		if status, _ := fixture.admin.call("PUT", tenant+"/keys/"+fixture.bID+"/limits", ResourceLimits{Revision: 2, Hard: true}, ""); status != 200 {
			test.Fatal("clear key B hard budget", status)
		}
		if status, _ := fixture.admin.call("PUT", tenant+"/limits", ResourceLimits{Revision: 2, Hard: false, Budget: ptrInt64(1000000)}, ""); status != 200 {
			test.Fatal("soft tenant budget", status)
		}
		for _, item := range []struct {
			name   string
			body   map[string]any
			secret string
		}{{"key_a", pendingChatBody("unbounded"), fixture.aKey}, {"key_b_governed", meteringBody(false), fixture.bKey}, {"key_b_unbounded", pendingChatBody("unbounded"), fixture.bKey}} {
			receipt := meteringContend(fixture.governedFixture, "/v1/chat/completions", item.body, item.secret)
			if receipt.status != 200 {
				test.Fatalf("soft budget must not block %s status=%d code=%q", item.name, receipt.status, meteringErrorCode(receipt.payload))
			}
		}
		status, report := fixture.admin.call("GET", tenant+"/limits", nil, "")
		limits, _ := report["limits"].(map[string]any)
		if status != 200 || limits["hard"] != false {
			test.Fatal("soft budget read model", status, limits["hard"])
		}
		if got := resourceUsage(test, fixture.governedFixture, tenant+"/keys/"+fixture.aID); got.Pending != 1 {
			test.Fatal("soft budget must preserve the unknown fee", got)
		}
		test.Logf("PENDING_SCOPE soft_budget_no_block hard=false key_a_status=200 key_b_status=200 pending_preserved=true real_http=%t", actual)
	})
	test.Run("tpm_only_no_pending_block", func(test *testing.T) {
		fixture := pendingScopeInstallation(test, actual)
		tenant := "tenants/" + fixture.tenant
		if status, _ := fixture.admin.call("PUT", tenant+"/keys/"+fixture.bID+"/limits", ResourceLimits{Revision: 2, Hard: true}, ""); status != 200 {
			test.Fatal("clear key B hard budget", status)
		}
		if status, _ := fixture.admin.call("PUT", tenant+"/limits", ResourceLimits{Revision: 2, Hard: true, TPM: ptrInt64(10000)}, ""); status != 200 {
			test.Fatal("tenant TPM only", status)
		}
		receipt := meteringContend(fixture.governedFixture, "/v1/chat/completions", meteringBody(false), fixture.bKey)
		if receipt.status != 200 {
			test.Fatalf("TPM-only must not upgrade a sibling unknown fee to a block: status=%d code=%q", receipt.status, meteringErrorCode(receipt.payload))
		}
		pendingReject(test, fixture.governedFixture, pendingChatBody("unbounded"), fixture.bKey, "trusted_bound_required", fixture.bID)
		if got := resourceUsage(test, fixture.governedFixture, tenant+"/keys/"+fixture.aID); got.Pending != 1 {
			test.Fatal("TPM-only must preserve the unknown fee", got)
		}
		test.Logf("PENDING_SCOPE tpm_only_no_pending_block key_b_status=200 unbounded_code=trusted_bound_required pending_block_removed=true real_http=%t", actual)
	})
}

func TestMeteringHistoricalPendingScopeInProcess(test *testing.T) {
	test.Parallel()
	meteringHistoricalPendingScope(test, false)
}
func TestMeteringHistoricalPendingScopeActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	test.Parallel()
	meteringHistoricalPendingScope(test, true)
}

// meteringHistoricalPendingScope builds the historical unknown fee through the
// only formal entry that creates legacy_pending: a schema 2 installation, one
// completed call through the old HTTP gateway, then the explicit console
// upgrade (console_storage.go legacyPendingMigration). It never inserts into
// legacy_pending directly. The baseline attributes that row to the whole
// tenant; the fix must attribute it to the request key's current ownership and
// only block when a hard fee budget actually covers it.
func meteringHistoricalPendingScope(test *testing.T, actual bool) {
	test.Helper()
	var hits atomic.Int64
	upstream := http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		hits.Add(1)
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprint(writer, `{"choices":[{"message":{"role":"assistant","content":"controlled historical"}}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`)
	})
	upstreamURL := "https://controlled.example/v1"
	policy := Policy{Resolver: fixedResolver{[]netip.Addr{netip.MustParseAddr("8.8.8.8")}}}
	if actual {
		service := localServer(test, upstream)
		upstreamURL = service.URL + "/v1"
		policy = Policy{TestAuthority: strings.TrimPrefix(service.URL, "http://")}
	}
	attach := func(server *Server) {
		if actual {
			return
		}
		server.client.Transport = roundTrip(func(request *http.Request) (*http.Response, error) {
			writer := httptest.NewRecorder()
			upstream.ServeHTTP(writer, request)
			return writer.Result(), nil
		})
	}
	call := func(target *Server, origin, secret string) (int, string, []byte, http.Header) {
		data := []byte(`{"model":"alpha","messages":[{"role":"user","content":"controlled historical call"}]}`)
		request, err := http.NewRequest("POST", origin+"/v1/chat/completions", bytes.NewReader(data))
		if err != nil {
			test.Fatal("historical gateway request", err)
		}
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+secret)
		if target.Config.Authority == "127.0.0.1:5544" {
			writer := httptest.NewRecorder()
			target.ServeHTTP(writer, request)
			response := writer.Result()
			defer response.Body.Close()
			payload, _ := io.ReadAll(response.Body)
			return response.StatusCode, response.Header.Get("X-Request-ID"), payload, response.Header.Clone()
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			test.Fatal("historical gateway HTTP", err)
		}
		defer response.Body.Close()
		payload, _ := io.ReadAll(response.Body)
		return response.StatusCode, response.Header.Get("X-Request-ID"), payload, response.Header.Clone()
	}

	store, password, directory, keyFile := installation(test)
	oldServer := New(store, Config{Authority: "127.0.0.1:5544", Policy: policy})
	attach(oldServer)
	client := consoleClient{test: test, server: oldServer}
	if status, _ := client.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("schema2 login", status)
	}
	if status, _ := client.call("POST", "upstreams", map[string]any{"name": "historical source", "url": upstreamURL, "token": "controlled-only", "enabled": true, "source_kind": "self_hosted"}, ""); status != 201 {
		test.Fatal("schema2 upstream", status)
	}
	if status, _ := client.call("POST", "models", map[string]any{"alias": "alpha", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "old", "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 201 {
		test.Fatal("schema2 model", status)
	}
	status, issued := client.call("POST", "keys", map[string]any{"name": "historical app"}, "")
	if status != 201 {
		test.Fatal("schema2 key", status)
	}
	secret := issued["key"].(string)
	metadata, _ := issued["metadata"].(map[string]any)
	legacyKeyID, _ := metadata["id"].(string)
	if legacyKeyID == "" {
		test.Fatal("schema2 key metadata", issued)
	}
	status, legacyID, payload, header := call(oldServer, "http://127.0.0.1:5544", secret)
	if status != 200 || legacyID == "" {
		test.Fatalf("schema2 historical call status=%d id=%q body=%s", status, legacyID, strings.TrimSpace(string(payload)))
	}
	if store.Close() != nil {
		test.Fatal("schema2 close")
	}
	archive := filepath.Join(test.TempDir(), "historical-upgrade.tar")
	if result, err := UpgradeConsole(directory, keyFile, archive); err != nil || result.Schema != currentSchema || result.FromSchema != 2 {
		test.Fatal("historical console upgrade", result, err)
	}
	migrated, err := Open(directory, keyFile)
	if err != nil {
		test.Fatal("migrated open", err)
	}
	test.Cleanup(func() { migrated.Close() })
	server := New(migrated, Config{Authority: "127.0.0.1:5544", Policy: policy})
	attach(server)
	origin := "http://127.0.0.1:5544"
	if actual {
		origin = localServer(test, server).URL
	}
	admin := consoleClient{test: test, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("migrated login", status)
	}
	usageOf := func(path string) ResourceUsage {
		status, report := admin.call("GET", path+"/limits", nil, "")
		var usage ResourceUsage
		encoded, _ := json.Marshal(report["usage"])
		if status != 200 || json.Unmarshal(encoded, &usage) != nil {
			test.Fatalf("historical usage %s status=%d", path, status)
		}
		return usage
	}
	detailOf := func(id string) map[string]any {
		status, detail := admin.call("GET", "workspace/requests/"+id, nil, "")
		if status != 200 {
			test.Fatalf("historical request detail %s status=%d", id, status)
		}
		return detail
	}
	status, overview := admin.call("GET", "workspace/overview", nil, "")
	if status != 200 || overview["legacy_pending_requests"] != float64(1) {
		test.Fatal("migrated overview must expose the historical unknown fee", status, overview["legacy_pending_requests"])
	}
	if status, _ := admin.call("PUT", "models/alpha/bounds", map[string]any{"upstream_id": 1, "max_input": 100, "max_output": 100, "evidence": "controlled protocol cap only; not supplier billing proof"}, ""); status != 200 {
		test.Fatal("historical bounds", status)
	}
	if status, _ := admin.call("POST", "models/alpha/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_input_rate": 1000000, "cost_output_rate": 2000000, "tenant_input_rate": 1000000, "tenant_output_rate": 1000000}}}, "historical-alpha-prices"); status != 201 {
		test.Fatal("historical price", status)
	}
	tenant := "tenants/legacy"
	status, issued = admin.call("POST", tenant+"/keys", KeyInput{Name: "historical B", Application: "controlled tests", Enabled: true, Models: []string{"alpha"}}, "historical-key-b")
	if status != 201 {
		test.Fatal("historical key B", status)
	}
	bKey, bID := issued["key"].(string), issued["id"].(string)
	if status, _ := admin.call("PUT", tenant+"/keys/"+bID+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(207), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("historical key B budget", status)
	}
	// B has its own hard budget and the historical unknown fee belongs to A.
	beforeHits := hits.Load()
	status, id, payload, header := call(server, origin, bKey)
	if status != 200 || id == "" || hits.Load()-beforeHits != 1 {
		test.Fatalf("historical key B status=%d code=%q dispatch_delta=%d (want 200; baseline returns 503 historical_usage_pending)", status, meteringErrorCode(payload), hits.Load()-beforeHits)
	}
	if got := usageOf(tenant + "/keys/" + legacyKeyID); got.Calls != 1 || got.Pending != 0 {
		test.Fatal("historical key A ownership", got)
	}
	// The responsible key is blocked when it owns a hard budget.
	if status, _ := admin.call("PUT", tenant+"/keys/"+legacyKeyID+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(207), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("historical key A budget", status)
	}
	beforeHits = hits.Load()
	status, rejectedID, payload, header := call(server, origin, secret)
	if status != 503 || meteringErrorCode(payload) != "key_historical_usage_pending" || rejectedID == "" || hits.Load() != beforeHits {
		test.Fatalf("historical key A status=%d code=%q dispatch_delta=%d", status, meteringErrorCode(payload), hits.Load()-beforeHits)
	}
	assertNoWait(test, payload, header)
	if detail := detailOf(rejectedID); detail["error_code"] != "key_historical_usage_pending" || detail["state"] != "rejected" || len(detail["attempts"].([]any)) != 0 || detail["key_id"] != legacyKeyID {
		test.Fatal("historical key rejection evidence", detail["error_code"], detail["state"], detail["key_id"])
	}
	// A shared tenant hard budget blocks every key again.
	if status, _ := admin.call("PUT", tenant+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(1000000), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("historical tenant budget", status)
	}
	beforeHits = hits.Load()
	status, rejectedID, payload, header = call(server, origin, bKey)
	if status != 503 || meteringErrorCode(payload) != "tenant_historical_usage_pending" || rejectedID == "" || hits.Load() != beforeHits {
		test.Fatalf("historical tenant status=%d code=%q dispatch_delta=%d", status, meteringErrorCode(payload), hits.Load()-beforeHits)
	}
	assertNoWait(test, payload, header)
	if detail := detailOf(rejectedID); detail["error_code"] != "tenant_historical_usage_pending" || detail["state"] != "rejected" || len(detail["attempts"].([]any)) != 0 {
		test.Fatal("historical tenant rejection evidence", detail["error_code"], detail["state"])
	}
	// Formal reconciliation, then an idempotent replay and a stale revision.
	evidence := map[string]any{"expected_revision": 0, "reason": "controlled historical receipt", "evidence": "controlled test only, not supplier evidence", "attempts": []map[string]any{{"ordinal": 1, "upstream_id": 1, "historical_price_reference": "controlled-original-contract", "input_tokens": 1, "output_tokens": 2, "cost_input_rate": 1000000, "cost_output_rate": 2000000, "tenant_input_rate": 3000000, "tenant_output_rate": 4000000}}}
	reconcilePath := "workspace/requests/" + legacyID + "/legacy-reconciliations"
	for range 2 {
		if status, _ := admin.call("POST", reconcilePath, evidence, "historical-reconcile"); status != 200 {
			test.Fatal("historical reconciliation/replay", status)
		}
	}
	detail := detailOf(legacyID)
	if detail["pending"] != float64(0) || detail["legacy_pending"] != float64(0) {
		test.Fatal("historical reconciliation did not resolve the unknown fee", detail["pending"], detail["legacy_pending"])
	}
	if entry := detail["charge_entries"].([]any)[0].(map[string]any); entry["fee"] != "11" {
		test.Fatal("historical reconciliation booked the fee once", entry["fee"])
	}
	if status, _ := admin.call("POST", reconcilePath, evidence, "historical-reconcile-stale"); status != 409 {
		test.Fatal("historical stale revision", status)
	}
	if status, replay := admin.call("GET", "workspace/overview", nil, ""); status != 200 || replay["legacy_pending_requests"] != float64(0) {
		test.Fatal("historical overview retained the resolved liability", status, replay["legacy_pending_requests"])
	}
	if got := usageOf(tenant + "/keys/" + legacyKeyID); got.Fee != 11 || got.Pending != 0 {
		test.Fatal("historical reconciled key usage", got)
	}
	beforeHits = hits.Load()
	status, id, payload, header = call(server, origin, bKey)
	if status != 200 || id == "" || hits.Load()-beforeHits != 1 {
		test.Fatalf("historical key B after reconciliation status=%d code=%q", status, meteringErrorCode(payload))
	}
	test.Logf("PENDING_SCOPE historical key_isolation=true key_self_block=key_historical_usage_pending tenant_shared=tenant_historical_usage_pending reconciled_fee=11 replay_no_double_fee=true stale_conflict=true key_b_recovered=true real_http=%t", actual)
}
