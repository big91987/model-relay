package relay

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"testing"
	"time"
)

// rpmRetryScenario is one token-generation entry with the two usage scopes and
// a call that returns the response header and body as well as the status/id.
type rpmRetryScenario struct {
	fixture    *governedFixture
	tenantPath string
	keyPath    string
	call       func(operation string) (int, []byte, http.Header, string)
}

func rpmRetryScenarioFor(test *testing.T, actual bool, endpoint string) *rpmRetryScenario {
	test.Helper()
	if endpoint == "chat" {
		value := meteringInstallation(test, actual)
		tenantPath, keyPath := meteringPaths(value.governedFixture)
		return &rpmRetryScenario{
			fixture:    value.governedFixture,
			tenantPath: tenantPath,
			keyPath:    keyPath,
			call: func(operation string) (int, []byte, http.Header, string) {
				return value.generateHeaders(meteringBody(false), operation)
			},
		}
	}
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	tenantPath, keyPath := "tenants/"+value.tenant, "tenants/"+value.tenant+"/keys/"+value.embeddingsKeyID
	return &rpmRetryScenario{
		fixture:    value.governedFixture,
		tenantPath: tenantPath,
		keyPath:    keyPath,
		call: func(operation string) (int, []byte, http.Header, string) {
			return value.embedHeaders(embeddingsBody("rpm retry window"), operation)
		},
	}
}

// waitFrom reads the RPM recovery contract from one 429: a positive integer
// Retry-After header and the same integer in error.retry_after_seconds.
func waitFrom(test *testing.T, payload []byte, header http.Header, code string) int {
	test.Helper()
	var envelope struct {
		Error map[string]json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		test.Fatalf("wait envelope: %v %s", err, payload)
	}
	var bodyCode string
	if json.Unmarshal(envelope.Error["code"], &bodyCode) != nil || bodyCode != code {
		test.Fatalf("wait envelope code %q want %q: %s", bodyCode, code, payload)
	}
	rawHeader := header.Get("Retry-After")
	seconds, err := strconv.Atoi(rawHeader)
	if err != nil || seconds < 1 {
		test.Fatalf("Retry-After header %q is not a positive integer: %s", rawHeader, payload)
	}
	rawBody, exists := envelope.Error["retry_after_seconds"]
	if !exists {
		test.Fatalf("missing error.retry_after_seconds: %s", payload)
	}
	var bodySeconds int
	if json.Unmarshal(rawBody, &bodySeconds) != nil || bodySeconds != seconds {
		test.Fatalf("body wait %s differs from header %d: %s", rawBody, seconds, payload)
	}
	return seconds
}

// assertNoWait pins the negative side of the contract: a rejection outside the
// two RPM codes must not advertise a recovery wait on either channel.
func assertNoWait(test *testing.T, payload []byte, header http.Header) {
	test.Helper()
	if value := header.Get("Retry-After"); value != "" {
		test.Fatalf("unexpected Retry-After %q: %s", value, payload)
	}
	var envelope struct {
		Error map[string]json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(payload, &envelope); err != nil {
		test.Fatalf("rejection envelope: %v %s", err, payload)
	}
	if _, exists := envelope.Error["retry_after_seconds"]; exists {
		test.Fatalf("unexpected error.retry_after_seconds: %s", payload)
	}
	if _, exists := envelope.Error["param"]; exists {
		test.Fatalf("unexpected error.param on a non-field rejection: %s", payload)
	}
}

// rejectWaitAssert checks a rejection response against the recovery contract:
// the two RPM codes must carry the wait computed from the acceptance window and
// the server's actual clock; every other code must carry no wait at all.
func rejectWaitAssert(test *testing.T, fixture *governedFixture, payload []byte, header http.Header, code string) {
	test.Helper()
	if code != "tenant_rpm_exceeded" && code != "key_rpm_exceeded" {
		assertNoWait(test, payload, header)
		return
	}
	seconds := waitFrom(test, payload, header, code)
	expected := rpmRetryAfter(fixture.store.now(), fixture.store.wallTime())
	if seconds != expected {
		test.Fatalf("retry wait got=%d want=%d effective=%s wall=%s: %s", seconds, expected, fixture.store.now().Format(time.RFC3339Nano), fixture.store.wallTime().Format(time.RFC3339Nano), payload)
	}
}

// assertLegacyEnvelope parses a rejection with a client structure that knows
// only the historical keys. Unknown additions must not break that parse.
func assertLegacyEnvelope(test *testing.T, payload []byte, id, code string) {
	test.Helper()
	var legacy struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    string `json:"code"`
		} `json:"error"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(payload, &legacy); err != nil {
		test.Fatalf("legacy envelope parse: %v %s", err, payload)
	}
	if legacy.Error.Code != code || legacy.Error.Type != "relay_error" || legacy.Error.Message == "" || legacy.RequestID != id || id == "" {
		test.Fatalf("legacy envelope fields: %+v request_id=%q want_code=%q body=%s", legacy, id, code, payload)
	}
}

// TestRPMRetryAfterBoundary pins the arithmetic that converts the effective
// acceptance window into a wait measured on the server's actual clock.
func TestRPMRetryAfterBoundary(test *testing.T) {
	base := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC)
	for _, item := range []struct {
		name     string
		accepted time.Time
		wall     time.Time
		want     int
	}{
		{"minute_start", base, base, 60},
		{"mid_minute", base.Add(30 * time.Second), base.Add(30 * time.Second), 30},
		{"last_second", base.Add(59 * time.Second), base.Add(59 * time.Second), 1},
		{"sub_second_ceiling", base.Add(59*time.Second + 500*time.Millisecond), base.Add(59*time.Second + 500*time.Millisecond), 1},
		{"one_nanosecond_before_end", base.Add(time.Minute - time.Nanosecond), base.Add(time.Minute - time.Nanosecond), 1},
		{"window_already_ended", base, base.Add(time.Minute), 1},
		{"wall_ahead", base, base.Add(2 * time.Minute), 1},
		{"hold_forward_rollback", base.Add(30 * time.Second), base.Add(-30 * time.Second), 90},
	} {
		test.Run(item.name, func(test *testing.T) {
			got := rpmRetryAfter(item.accepted, item.wall)
			if got != item.want {
				test.Fatalf("rpmRetryAfter got=%d want=%d", got, item.want)
			}
			// The promised wait must reach the window end from wall time and,
			// while the window is still ahead, must not overshoot by a whole
			// second. Once the wall clock is already past the window the
			// one-second floor is the defensive minimum.
			windowEnd := item.accepted.Truncate(time.Minute).Add(time.Minute)
			landing := item.wall.Add(time.Duration(got) * time.Second)
			if landing.Before(windowEnd) {
				test.Fatalf("wait %d lands %s before window end %s", got, landing, windowEnd)
			}
			if item.wall.Before(windowEnd) && landing.Sub(windowEnd) >= time.Second {
				test.Fatalf("wait %d overshoots window end by %s", got, landing.Sub(windowEnd))
			}
		})
	}
}

func TestRPMRetryWindowInProcess(test *testing.T) { rpmRetryWindow(test, false) }
func TestRPMRetryWindowActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	rpmRetryWindow(test, true)
}

// rpmRetryWindow closes AC-3 on both entries and both scopes: the exceeded
// request is a 429 from the matching RPM code, carries a wait equal to the
// effective window end minus the actual clock, debits nothing, and the same
// request succeeds after exactly that wait while month calls and settled fees
// carry over.
func rpmRetryWindow(test *testing.T, actual bool) {
	for _, endpoint := range []string{"chat", "embeddings"} {
		for _, scope := range []string{"tenant", "key"} {
			test.Run(endpoint+"/"+scope, func(test *testing.T) {
				value := rpmRetryScenarioFor(test, actual, endpoint)
				fixture := value.fixture
				fixture.clock.Store(time.Date(2026, 10, 15, 8, 0, 30, 0, time.UTC).UnixNano())
				path, limits := value.tenantPath, ResourceLimits{Revision: 1, Hard: true, RPM: ptrInt64(1), TPM: ptrInt64(10000), Budget: ptrInt64(10000)}
				if scope == "key" {
					path, limits.Budget = value.keyPath, nil
				}
				if status, _ := fixture.admin.call("PUT", path+"/limits", limits, ""); status != 200 {
					test.Fatal("rpm limits", status)
				}
				if status, _, _, id := value.call(""); status != 200 || id == "" {
					test.Fatal("rpm warmup", status)
				}
				beforeTenant := resourceUsage(test, fixture, value.tenantPath)
				beforeKey := resourceUsage(test, fixture, value.keyPath)
				dispatched := fixture.hits.Load()
				code := scope + "_rpm_exceeded"
				status, payload, header, id := value.call("")
				if status != 429 {
					test.Fatal("rpm rejection status", status, string(payload))
				}
				seconds := waitFrom(test, payload, header, code)
				assertLegacyEnvelope(test, payload, id, code)
				rejectEvidence(test, fixture, id, code)
				if fixture.hits.Load() != dispatched {
					test.Fatal("rpm rejection dispatched")
				}
				if resourceUsage(test, fixture, value.tenantPath) != beforeTenant || resourceUsage(test, fixture, value.keyPath) != beforeKey {
					test.Fatal("rpm rejection debited a scope")
				}
				wall := fixture.store.wallTime()
				effective := fixture.store.now()
				windowEnd := effective.Truncate(time.Minute).Add(time.Minute)
				if seconds != 30 || !wall.Add(time.Duration(seconds)*time.Second).Equal(windowEnd) {
					test.Fatalf("rpm wait got=%d wall=%s window_end=%s", seconds, wall.Format(time.RFC3339Nano), windowEnd.Format(time.RFC3339Nano))
				}
				fixture.clock.Add(int64(seconds) * int64(time.Second))
				status, payload, header, id = value.call("")
				if status != 200 || id == "" {
					test.Fatal("rpm recovery", status, string(payload))
				}
				if header.Get("Retry-After") != "" || bytes.Contains(payload, []byte("retry_after_seconds")) {
					test.Fatal("recovery response carried wait fields", string(payload))
				}
				want := ResourceUsage{Calls: 2, RPM: 1, TPM: 7, Fee: 14}
				if usage := resourceUsage(test, fixture, value.tenantPath); usage != want {
					test.Fatal("tenant recovery usage", usage, want)
				}
				if usage := resourceUsage(test, fixture, value.keyPath); usage != want {
					test.Fatal("key recovery usage", usage, want)
				}
				test.Logf("RPM_RETRY endpoint=%s scope=%s code=%s wall=%s effective=%s window_end=%s seconds=%d retry_succeeded=true real_http=%t",
					endpoint, scope, code, wall.Format(time.RFC3339Nano), effective.Format(time.RFC3339Nano), windowEnd.Format(time.RFC3339Nano), seconds, actual)
			})
		}
	}
}

func TestRPMRetryRollbackInProcess(test *testing.T) { rpmRetryRollback(test, false) }
func TestRPMRetryRollbackActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	rpmRetryRollback(test, true)
}

// rpmRetryRollback closes AC-4: when the hold-forward effective clock leads the
// actual clock, the advertised wait is longer than the wall-clock remainder of
// the effective minute window. Retrying at wait-1 is still rejected; retrying
// at the full wait succeeds. A second key in the same tenant is unaffected by
// the first key's key-level RPM rejection and only debits its own scope.
func rpmRetryRollback(test *testing.T, actual bool) {
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return vectorUpstream(test, staticMode(0), knownUsage)
	})
	fixture := value.governedFixture
	tenantPath, keyPath := "tenants/"+value.tenant, "tenants/"+value.tenant+"/keys/"+value.embeddingsKeyID
	status, issued := fixture.admin.call("POST", tenantPath+"/keys", KeyInput{Name: "isolation app", Application: "rpm isolation", Enabled: true, Models: []string{"governed", "vector"}}, "rpm-isolation-key")
	if status != 201 {
		test.Fatal("isolation key", status)
	}
	secondKey, secondKeyID := issued["key"].(string), issued["id"].(string)
	secondPath := tenantPath + "/keys/" + secondKeyID
	// The first key is limited to one request per minute; the tenant keeps the
	// fixture's bounded TPM/budget but no RPM cap, so the second key is not
	// constrained by the first key's rejection.
	if status, _ := fixture.admin.call("PUT", keyPath+"/limits", ResourceLimits{Revision: 1, Hard: true, RPM: ptrInt64(1), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("key rpm limit", status)
	}
	fixture.clock.Store(time.Date(2026, 10, 15, 8, 0, 30, 0, time.UTC).UnixNano())
	// Warm the first key on the chat entry to show that chat and embeddings
	// share the same tenant/key minute accounts.
	if status, _, id := value.chatCall(map[string]any{"model": "governed", "messages": []map[string]string{{"role": "user", "content": "shared window warmup"}}}, "", value.embeddingsKey); status != 200 || id == "" {
		test.Fatal("shared window warmup", status)
	}
	// Roll the actual clock back by one minute. The effective clock stays at
	// 08:00:30 (hold-forward), so the acceptance window ends at 08:01:00 while
	// the wall clock reads 07:59:30.
	fixture.clock.Store(time.Date(2026, 10, 15, 7, 59, 30, 0, time.UTC).UnixNano())
	status, payload, header, id := value.embedHeaders(embeddingsBody("rollback rejection"), "")
	if status != 429 {
		test.Fatal("rollback rejection status", status, string(payload))
	}
	seconds := waitFrom(test, payload, header, "key_rpm_exceeded")
	assertLegacyEnvelope(test, payload, id, "key_rpm_exceeded")
	if seconds != 90 {
		test.Fatalf("rollback wait got=%d want=90", seconds)
	}
	keyBefore := resourceUsage(test, fixture, keyPath)
	// While the first key is rejected, the second key is admitted and only
	// debits its own key scope.
	if status, _, _, id := value.gatewayHeaders("POST", "/v1/embeddings", embeddingsBody("second key during rejection"), "", secondKey); status != 200 || id == "" {
		test.Fatal("second key during rejection", status)
	}
	if usage := resourceUsage(test, fixture, keyPath); usage != keyBefore {
		test.Fatal("first key debited by its own rejection", usage, keyBefore)
	}
	if usage := resourceUsage(test, fixture, secondPath); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 7, Fee: 7}) {
		test.Fatal("second key usage", usage)
	}
	if usage := resourceUsage(test, fixture, tenantPath); usage != (ResourceUsage{Calls: 2, RPM: 2, TPM: 14, Fee: 14}) {
		test.Fatal("tenant shared usage", usage)
	}
	// Wait one second less than advertised: the effective clock is still in the
	// 08:00 minute, so the same key is still limited.
	fixture.clock.Add(int64(seconds-1) * int64(time.Second))
	status, payload, header, id = value.embedHeaders(embeddingsBody("rollback early retry"), "")
	if status != 429 {
		test.Fatal("early retry admitted", status, string(payload))
	}
	early := waitFrom(test, payload, header, "key_rpm_exceeded")
	if early != 1 {
		test.Fatalf("early retry wait got=%d want=1", early)
	}
	if usage := resourceUsage(test, fixture, keyPath); usage != keyBefore {
		test.Fatal("early retry debited the key", usage, keyBefore)
	}
	// Wait the remaining second: the effective clock now enters 08:01 and the
	// same request is admitted into the fresh minute.
	fixture.clock.Add(int64(time.Second))
	if status, _, _, id := value.embedHeaders(embeddingsBody("rollback full wait"), ""); status != 200 || id == "" {
		test.Fatal("full wait retry", status)
	}
	if usage := resourceUsage(test, fixture, keyPath); usage != (ResourceUsage{Calls: 2, RPM: 1, TPM: 7, Fee: 14}) {
		test.Fatal("recovered key usage", usage)
	}
	// The second key's admission stays in the old 08:00 minute, so its minute
	// RPM/TPM clear while the month-scoped call and fee remain.
	if usage := resourceUsage(test, fixture, secondPath); usage != (ResourceUsage{Calls: 1, Fee: 7}) {
		test.Fatal("isolated key usage", usage)
	}
	if usage := resourceUsage(test, fixture, tenantPath); usage != (ResourceUsage{Calls: 3, RPM: 1, TPM: 7, Fee: 21}) {
		test.Fatal("tenant recovery usage", usage)
	}
	test.Logf("RPM_RETRY_ROLLBACK code=key_rpm_exceeded seconds=%d early_retry=429 full_wait=200 second_key_isolated=true real_http=%t", seconds, actual)
}

func TestRPMUpstreamRateLimitNoWaitInProcess(test *testing.T) {
	rpmUpstreamRateLimitNoWait(test, false)
}
func TestRPMUpstreamRateLimitNoWaitActualHTTP(test *testing.T) {
	if skipWithoutListener(test) {
		return
	}
	rpmUpstreamRateLimitNoWait(test, true)
}

// rpmUpstreamRateLimitNoWait pins that a supplier 429 keeps the existing
// failover/exhaustion mapping and never borrows the local RPM wait fields.
func rpmUpstreamRateLimitNoWait(test *testing.T, actual bool) {
	value := embeddingsInstallation(test, actual, func(fixture *embeddingsFixture) http.Handler {
		return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.Header().Set("Content-Type", "application/json")
			writer.WriteHeader(429)
			fmt.Fprint(writer, `{"error":{"code":"controlled_rate_limit"}}`)
		})
	})
	status, payload, header, id := value.embedHeaders(embeddingsBody("supplier rate limit"), "")
	if status != 502 || id == "" {
		test.Fatal("upstream rate rejected status", status, string(payload))
	}
	assertLegacyEnvelope(test, payload, id, "upstream_attempts_exhausted")
	assertNoWait(test, payload, header)
	test.Logf("RPM_UPSTREAM_429 status=502 code=upstream_attempts_exhausted wait_fields=absent real_http=%t", actual)
}
