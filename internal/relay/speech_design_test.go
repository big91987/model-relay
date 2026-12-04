package relay

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Controlled voice-design journey (issue #184). The fixture upstream is an
// explicit test double for the public provider contract; it is never evidence
// of a real supplier. Real account behaviour belongs to the private group.

func (fixture *speechFixture) enableDesign(voicePrice any) {
	fixture.test.Helper()
	status, view := fixture.admin.call("GET", "models/voice/speech-design", nil, "")
	if status != 200 {
		fixture.test.Fatal("design config read", status, view)
	}
	body := map[string]any{"enabled": true, "candidates": []int64{1}, "expected_revision": view["revision"].(float64)}
	if voicePrice != nil {
		body["voice_price_micro_usd"] = voicePrice
	}
	if status, result := fixture.admin.call("PUT", "models/voice/speech-design", body, "design-config"); status != 200 {
		fixture.test.Fatal("design config write", status, result)
	}
}

func designInput() map[string]any {
	return map[string]any{"alias": "voice", "prompt": "低沉温柔的成年男声，语速平缓", "preview_text": "这是一段试听文本", "display_name": "我的设计音色"}
}

func (fixture *speechFixture) createDesignAs(client *consoleClient, keyID, operation string, input map[string]any) (int, map[string]any) {
	fixture.test.Helper()
	data, _ := json.Marshal(input)
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/speech/designs?tenant="+fixture.tenant, bytes.NewReader(data))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.Header.Set("X-CSRF-Token", client.csrf)
	if keyID != "" {
		request.Header.Set("X-Console-Key-ID", keyID)
	}
	if operation != "" {
		request.Header.Set("Idempotency-Key", operation)
	}
	if client.cookie != nil {
		request.AddCookie(client.cookie)
	}
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	var result map[string]any
	_ = json.Unmarshal(writer.Body.Bytes(), &result)
	return writer.Code, result
}

func (fixture *speechFixture) createDesign(operation string, input map[string]any) (int, map[string]any) {
	fixture.test.Helper()
	return fixture.createDesignAs(fixture.admin, fixture.keyID, operation, input)
}

// createDesignRaw returns the undecoded response so privacy assertions can scan
// the exact bytes the console receives.
func (fixture *speechFixture) createDesignRaw(operation string, input map[string]any) (int, string) {
	fixture.test.Helper()
	data, _ := json.Marshal(input)
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/speech/designs?tenant="+fixture.tenant, bytes.NewReader(data))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.Header.Set("X-CSRF-Token", fixture.admin.csrf)
	request.Header.Set("X-Console-Key-ID", fixture.keyID)
	request.Header.Set("Idempotency-Key", operation)
	request.AddCookie(fixture.admin.cookie)
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	return writer.Code, writer.Body.String()
}

func (fixture *speechFixture) designActionAs(client *consoleClient, keyID, method, path, operation string) (int, map[string]any) {
	fixture.test.Helper()
	request := httptest.NewRequest(method, "http://127.0.0.1:5544/admin/api/"+path+"?tenant="+fixture.tenant, strings.NewReader("{}"))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.Header.Set("X-CSRF-Token", client.csrf)
	if keyID != "" {
		request.Header.Set("X-Console-Key-ID", keyID)
	}
	if operation != "" {
		request.Header.Set("Idempotency-Key", operation)
	}
	if client.cookie != nil {
		request.AddCookie(client.cookie)
	}
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	var result map[string]any
	_ = json.Unmarshal(writer.Body.Bytes(), &result)
	return writer.Code, result
}

func (fixture *speechFixture) designAction(method, path, operation string) (int, map[string]any) {
	fixture.test.Helper()
	return fixture.designActionAs(fixture.admin, fixture.keyID, method, path, operation)
}

func (fixture *speechFixture) designDetail(requestID string) (int, map[string]any) {
	fixture.test.Helper()
	return fixture.admin.call("GET", "speech/designs/"+requestID+"?tenant="+fixture.tenant, nil, "")
}

func (fixture *speechFixture) designAvailable() (int, map[string]any) {
	fixture.test.Helper()
	return fixture.admin.call("GET", "speech/designs/available?tenant="+fixture.tenant+"&alias=voice&key="+fixture.keyID, nil, "")
}

func (fixture *speechFixture) designList() (int, map[string]any) {
	fixture.test.Helper()
	return fixture.admin.call("GET", "speech/designs?tenant="+fixture.tenant+"&alias=voice&limit=50", nil, "")
}

func (fixture *speechFixture) designTrial(requestID string, download bool) *httptest.ResponseRecorder {
	fixture.test.Helper()
	path := "http://127.0.0.1:5544/admin/api/speech/designs/" + requestID + "/trial"
	if download {
		path += "?download=1"
	}
	request := httptest.NewRequest("GET", path, nil)
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.AddCookie(fixture.admin.cookie)
	writer := httptest.NewRecorder()
	fixture.server.ServeHTTP(writer, request)
	return writer
}

func (fixture *speechFixture) processDesigns() {
	fixture.test.Helper()
	fixture.server.processSpeechDesignJobs(context.Background())
}

func TestSpeechDesignJourneySelectSynthesizeDelete(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableDesign(nil)

	status, available := fixture.designAvailable()
	if status != 200 || available["can_design"] != true || len(available["voices"].([]any)) != 0 {
		t.Fatalf("initial available: %d %v", status, available)
	}
	status, created := fixture.createDesign("design-op-1", designInput())
	if status != 202 || created["state"] != "accepted" || created["voice_id"] != nil {
		t.Fatalf("create design: %d %v", status, created)
	}
	requestID := created["request_id"].(string)
	if created["display_name"] != "我的设计音色" || created["prompt_characters"] != float64(14) {
		t.Fatalf("create projection: %v", created)
	}
	if fixture.upstream.designHits != 0 {
		t.Fatal("admission must not call the provider")
	}

	fixture.processDesigns()
	status, detail := fixture.designDetail(requestID)
	if status != 200 || detail["state"] != "ready" || detail["voice_id"] != "design-voice-1" {
		t.Fatalf("designed detail: %d %v", status, detail)
	}
	if detail["demo_state"] != "ready" || detail["demo_audio_path"] != "speech/designs/"+requestID+"/trial" {
		t.Fatalf("trial projection: %v", detail)
	}
	if detail["usage_characters"] != float64(5) || detail["preview_characters"] != float64(8) {
		t.Fatalf("character projection: %v", detail)
	}
	if detail["preview_fee_status"] != "confirmed" || detail["preview_fee_micro_usd"] != "5" || detail["voice_fee_micro_usd"] != nil || detail["fee_source"] != "provider_receipt" || detail["fee_micro_usd"] != "5" {
		t.Fatalf("fee projection: %v", detail)
	}
	if detail["selected"] != false || detail["selected_at"] != nil {
		t.Fatalf("design must not be auto selected: %v", detail)
	}
	if fixture.upstream.designHits != 1 || fixture.upstream.designLastPrompt != "低沉温柔的成年男声，语速平缓" || fixture.upstream.designLastPreview != "这是一段试听文本" {
		t.Fatalf("provider design call: hits=%d %q %q", fixture.upstream.designHits, fixture.upstream.designLastPrompt, fixture.upstream.designLastPreview)
	}

	trial := fixture.designTrial(requestID, false)
	if trial.Code != 200 || trial.Header().Get("Content-Type") != "audio/wav" || !bytes.Equal(trial.Body.Bytes(), wavSample(1000)) {
		t.Fatalf("trial audio: %d %s %d", trial.Code, trial.Header().Get("Content-Type"), trial.Body.Len())
	}
	if fixture.upstream.designHits != 1 {
		t.Fatal("trial playback must not reach the provider")
	}
	download := fixture.designTrial(requestID, true)
	if !strings.Contains(download.Header().Get("Content-Disposition"), ".wav") {
		t.Fatalf("trial download disposition: %s", download.Header().Get("Content-Disposition"))
	}

	// Selection is free and never calls either provider endpoint.
	if status, selected := fixture.designAction("POST", "speech/designs/"+requestID+"/selection", ""); status != 200 || selected["selected"] != true {
		t.Fatalf("selection: %d %v", status, selected)
	}
	if fixture.upstream.designHits != 1 || fixture.upstream.synthHits != 0 {
		t.Fatal("selection must not call a provider")
	}
	if status, again := fixture.designAction("POST", "speech/designs/"+requestID+"/selection", ""); status != 200 || again["selected"] != true {
		t.Fatalf("idempotent selection: %d %v", status, again)
	}
	if fixture.upstream.designHits != 1 {
		t.Fatal("repeated selection must not call the provider")
	}
	if status, withSelection := fixture.designAvailable(); status != 200 || withSelection["selection"].(map[string]any)["valid"] != true {
		t.Fatalf("available with selection: %d %v", status, withSelection)
	}

	// A different text is synthesized through the bound upstream only.
	status, synthesized := fixture.synthesize("design-synth-1", map[string]any{"alias": "voice", "voice_id": "design-voice-1", "text": "用设计音色朗读另一段文字"})
	if status != 200 || synthesized["state"] != "success" {
		t.Fatalf("synthesis with designed voice: %d %v", status, synthesized)
	}
	if fixture.upstream.synthHits != 1 {
		t.Fatalf("synthesis provider calls: %d", fixture.upstream.synthHits)
	}
	// The ledger distinguishes the design row from the synthesis row and marks
	// the synthesis source.
	status, designLedger := fixture.admin.call("GET", "workspace/requests/"+requestID+"?tenant="+fixture.tenant, nil, "")
	if status != 200 || designLedger["operation_type"] != "speech_design_create" || designLedger["voice_source"] != "designed" || designLedger["preview_characters"] != float64(8) {
		t.Fatalf("design ledger: %d %v", status, designLedger)
	}
	synthID := synthesized["request_id"].(string)
	status, synthLedger := fixture.admin.call("GET", "workspace/requests/"+synthID+"?tenant="+fixture.tenant, nil, "")
	if status != 200 || synthLedger["operation_type"] != "speech_synthesis" || synthLedger["voice_source"] != "designed" || synthLedger["voice_id"] != "design-voice-1" {
		t.Fatalf("synthesis ledger: %d %v", status, synthLedger)
	}
	if status, _ := fixture.admin.call("GET", "workspace/requests?tenant="+fixture.tenant+"&limit=100", nil, ""); status != 200 {
		t.Fatalf("ledger list: %d", status)
	}

	// Deletion uses the bound upstream, the exact id and voice_generation.
	if status, deleted := fixture.designAction("POST", "speech/designs/"+requestID+"/deletion", "delete-op-1"); status != 200 || deleted["state"] != "deleted" {
		t.Fatalf("deletion: %d %v", status, deleted)
	}
	if fixture.upstream.designDeleteHits != 1 || fixture.upstream.designLastDelete["voice_type"] != "voice_generation" || fixture.upstream.designLastDelete["voice_id"] != "design-voice-1" {
		t.Fatalf("delete contract: %d %v", fixture.upstream.designDeleteHits, fixture.upstream.designLastDelete)
	}
	status, afterDelete := fixture.designDetail(requestID)
	if status != 200 || afterDelete["selected"] != false || afterDelete["selection_invalidated_reason"] != "deleted" {
		t.Fatalf("selection invalidation: %d %v", status, afterDelete)
	}
	status, synthesized = fixture.synthesize("design-synth-2", map[string]any{"alias": "voice", "voice_id": "design-voice-1", "text": "删除后不可用"})
	if status == 200 || fixture.upstream.synthHits != 1 {
		t.Fatalf("deleted voice must not synthesize: %d %v hits=%d", status, synthesized, fixture.upstream.synthHits)
	}
	if status, empty := fixture.designAvailable(); status != 200 || len(empty["voices"].([]any)) != 0 {
		t.Fatalf("available after delete: %d %v", status, empty)
	}
}

func TestSpeechDesignInputValidationNeverCallsProvider(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableDesign(nil)
	longPrompt := strings.Repeat("字", speechDesignPromptMaxRunes+1)
	longPreview := strings.Repeat("字", speechDesignPreviewMaxRunes+1)
	longName := strings.Repeat("名", 65)
	cases := []struct {
		name  string
		input map[string]any
		code  string
	}{
		{"missing prompt", map[string]any{"alias": "voice", "prompt": "   ", "preview_text": "试听"}, "speech_design_prompt_required"},
		{"long prompt", map[string]any{"alias": "voice", "prompt": longPrompt, "preview_text": "试听"}, "speech_design_prompt_too_long"},
		{"missing preview", map[string]any{"alias": "voice", "prompt": "描述", "preview_text": ""}, "speech_design_preview_required"},
		{"long preview", map[string]any{"alias": "voice", "prompt": "描述", "preview_text": longPreview}, "speech_design_preview_too_long"},
		{"long name", map[string]any{"alias": "voice", "prompt": "描述", "preview_text": "试听", "display_name": longName}, "speech_design_display_name_invalid"},
		{"control name", map[string]any{"alias": "voice", "prompt": "描述", "preview_text": "试听", "display_name": "a\nb"}, "speech_design_display_name_invalid"},
	}
	for index, test := range cases {
		status, result := fixture.createDesign("invalid-"+string(rune('a'+index)), test.input)
		if status != 409 || speechErrorCode(result) != test.code {
			t.Fatalf("%s: %d %v", test.name, status, result)
		}
	}
	if fixture.upstream.designHits != 0 {
		t.Fatalf("invalid input reached the provider: %d", fixture.upstream.designHits)
	}
}

func TestSpeechDesignIdempotencyAndInFlightConvergence(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableDesign(nil)
	status, first := fixture.createDesign("design-idem-1", designInput())
	if status != 202 {
		t.Fatalf("first create: %d %v", status, first)
	}
	requestID := first["request_id"].(string)
	status, replay := fixture.createDesign("design-idem-1", designInput())
	if status != 200 || replay["request_id"] != requestID {
		t.Fatalf("same operation replay: %d %v", status, replay)
	}
	// Another operation with the identical in-flight form converges on the row.
	status, converged := fixture.createDesign("design-idem-2", designInput())
	if status != 200 || converged["request_id"] != requestID || fixture.upstream.designHits != 0 {
		t.Fatalf("in-flight convergence: %d %v hits=%d", status, converged, fixture.upstream.designHits)
	}
	// Same operation id with different input is a conflict and no provider call.
	changed := designInput()
	changed["prompt"] = "完全不同的描述"
	status, conflict := fixture.createDesign("design-idem-1", changed)
	if status != 409 || speechErrorCode(conflict) != "idempotency_conflict" || fixture.upstream.designHits != 0 {
		t.Fatalf("idempotency conflict: %d %v hits=%d", status, conflict, fixture.upstream.designHits)
	}
	// At most one provider call for the converged attempt.
	fixture.processDesigns()
	if fixture.upstream.designHits != 1 {
		t.Fatalf("converged attempt provider calls: %d", fixture.upstream.designHits)
	}
	// After the terminal state, the same content with a new operation id is an
	// explicit new attempt and produces a second provider call.
	status, second := fixture.createDesign("design-idem-3", designInput())
	if status != 202 || second["request_id"] == requestID {
		t.Fatalf("explicit new attempt: %d %v", status, second)
	}
	fixture.processDesigns()
	if fixture.upstream.designHits != 2 {
		t.Fatalf("explicit second attempt provider calls: %d", fixture.upstream.designHits)
	}
}

func TestSpeechDesignUnknownCheckAndRecovery(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableDesign(nil)
	// A 2xx answer without base_resp is unknown, but a readable voice id is
	// recorded for the explicit read-only check.
	fixture.upstream.designBody = `{"voice_id":"design-voice-1","trial_audio":""}`
	status, created := fixture.createDesign("design-unknown-1", designInput())
	if status != 202 {
		t.Fatalf("create: %d %v", status, created)
	}
	requestID := created["request_id"].(string)
	fixture.processDesigns()
	status, detail := fixture.designDetail(requestID)
	if status != 200 || detail["state"] != "creation_unknown" || detail["fee_status"] != "pending" || detail["voice_id"] != "design-voice-1" {
		t.Fatalf("unknown detail: %d %v", status, detail)
	}
	fixture.processDesigns()
	if fixture.upstream.designHits != 1 {
		t.Fatalf("unknown design retried: %d", fixture.upstream.designHits)
	}
	// An absent voice does not prove failure and does not change the state.
	fixture.upstream.designCheckHide = true
	status, absent := fixture.designAction("POST", "speech/designs/"+requestID+"/check", "")
	if status != 200 || absent["state"] != "creation_unknown" || absent["reconcile_state"] != "absent" {
		t.Fatalf("absent check: %d %v", status, absent)
	}
	// A listed voice confirms the existence, leaves the trial unavailable and
	// allows an explicit selection and synthesis.
	fixture.upstream.designCheckHide = false
	if status, listed := fixture.designAction("POST", "speech/designs/"+requestID+"/check", ""); status != 200 || listed["state"] != "ready" || listed["reconcile_state"] != "listed" || listed["demo_state"] != "unavailable" {
		t.Fatalf("listed check: %d %v", status, listed)
	}
	if status, selected := fixture.designAction("POST", "speech/designs/"+requestID+"/selection", ""); status != 200 || selected["selected"] != true {
		t.Fatalf("select after check: %d %v", status, selected)
	}
	if status, synthesized := fixture.synthesize("design-unknown-synth", map[string]any{"alias": "voice", "voice_id": "design-voice-1", "text": "核对后朗读"}); status != 200 {
		t.Fatalf("synthesis after check: %d %v", status, synthesized)
	}
}

func TestSpeechDesignTrialUnavailableKeepsCandidate(t *testing.T) {
	for _, test := range []struct {
		name  string
		setup func(*speechUpstream)
		code  string
	}{
		{"corrupt", func(upstream *speechUpstream) { upstream.designTrial = "zzzz" }, "speech_design_trial_invalid"},
		{"missing", func(upstream *speechUpstream) { upstream.designNoTrial = true }, "speech_design_demo_unavailable"},
		// Above the 20 MiB decoded bound the candidate is still ready; only the
		// trial is refused. This pins the durable overflow branch the QA report
		// found missing from the persistent suite.
		{"oversized", func(upstream *speechUpstream) { upstream.designTrial = strings.Repeat("ab", speechAudioMaxBytes+2) }, "speech_design_trial_too_large"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newSpeechFixture(t)
			fixture.enableDesign(nil)
			test.setup(fixture.upstream)
			status, created := fixture.createDesign("trial-op", designInput())
			if status != 202 {
				t.Fatalf("create: %d %v", status, created)
			}
			requestID := created["request_id"].(string)
			fixture.processDesigns()
			status, detail := fixture.designDetail(requestID)
			if status != 200 || detail["state"] != "ready" || detail["demo_state"] != "unavailable" || detail["demo_audio_path"] != nil {
				t.Fatalf("trial unavailable detail: %d %v", status, detail)
			}
			if detail["demo_error"] != test.code {
				t.Fatalf("demo error: %v want %s", detail["demo_error"], test.code)
			}
			if status, selected := fixture.designAction("POST", "speech/designs/"+requestID+"/selection", ""); status != 200 || selected["selected"] != true {
				t.Fatalf("select unavailable-trial candidate: %d %v", status, selected)
			}
			if status, synthesized := fixture.synthesize("trial-synth", map[string]any{"alias": "voice", "voice_id": "design-voice-1", "text": "试听不可用时仍可朗读"}); status != 200 {
				t.Fatalf("synthesis with unavailable trial: %d %v", status, synthesized)
			}
			if fixture.upstream.designHits != 1 {
				t.Fatalf("trial failure must not redesign: %d", fixture.upstream.designHits)
			}
		})
	}
}

func TestSpeechDesignDeleteThreeStates(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableDesign(nil)
	status, created := fixture.createDesign("delete-three", designInput())
	if status != 202 {
		t.Fatalf("create: %d %v", status, created)
	}
	requestID := created["request_id"].(string)
	fixture.processDesigns()
	if status, _ := fixture.designAction("POST", "speech/designs/"+requestID+"/selection", ""); status != 200 {
		t.Fatalf("select: %d", status)
	}
	// Definite failure keeps the candidate and the selection usable.
	fixture.upstream.designDeleteCode = 401
	status, failed := fixture.designAction("POST", "speech/designs/"+requestID+"/deletion", "delete-op-fail")
	if status != 200 || failed["state"] != "delete_failed" || failed["selected"] != true || failed["delete_error_code"] != "provider_auth_failed" {
		t.Fatalf("delete failure: %d %v", status, failed)
	}
	if status, synthesized := fixture.synthesize("delete-failed-synth", map[string]any{"alias": "voice", "voice_id": "design-voice-1", "text": "删除失败仍可用"}); status != 200 {
		t.Fatalf("delete_failed synthesis: %d %v", status, synthesized)
	}
	// Unknown delete revokes the selection and blocks synthesis until a new
	// explicit delete operation resolves it.
	fixture.upstream.designDeleteCode = 0
	fixture.upstream.designDeleteUnknown = true
	status, unknown := fixture.designAction("POST", "speech/designs/"+requestID+"/deletion", "delete-op-unknown")
	if status != 200 || unknown["state"] != "delete_unknown" || unknown["selected"] != false {
		t.Fatalf("delete unknown: %d %v", status, unknown)
	}
	before := fixture.upstream.synthHits
	if status, denied := fixture.synthesize("delete-unknown-synth", map[string]any{"alias": "voice", "voice_id": "design-voice-1", "text": "删除未知不可用"}); status == 200 || fixture.upstream.synthHits != before {
		t.Fatalf("delete_unknown must refuse synthesis: %d %v", status, denied)
	}
	// Retrying the same operation id replays and does not call the provider.
	if status, replayed := fixture.designAction("POST", "speech/designs/"+requestID+"/deletion", "delete-op-unknown"); status != 200 || replayed["state"] != "delete_unknown" || fixture.upstream.designDeleteHits != 2 {
		t.Fatalf("delete replay: %d %v hits=%d", status, replayed, fixture.upstream.designDeleteHits)
	}
	fixture.upstream.designDeleteUnknown = false
	status, deleted := fixture.designAction("POST", "speech/designs/"+requestID+"/deletion", "delete-op-retry")
	if status != 200 || deleted["state"] != "deleted" || deleted["delete_error_code"] != "" {
		t.Fatalf("delete retry: %d %v", status, deleted)
	}
	if fixture.upstream.designDeleteHits != 3 {
		t.Fatalf("delete attempts: %d", fixture.upstream.designDeleteHits)
	}
}

func TestSpeechDesignIsolationAndRoles(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableDesign(nil)
	status, created := fixture.createDesign("isolation-op", designInput())
	if status != 202 {
		t.Fatalf("create: %d %v", status, created)
	}
	requestID := created["request_id"].(string)
	fixture.processDesigns()

	status, invite := fixture.admin.call("POST", "tenants/"+fixture.tenant+"/invitations", map[string]any{"account": "finance@example.com", "role": "finance"}, "")
	if status != 201 {
		t.Fatal("finance invite", status)
	}
	finance := &consoleClient{test: t, server: fixture.server}
	if status, _ := finance.call("POST", "invitations/accept", map[string]any{"token": invite["acceptance_token"], "password": "controlled-password-123"}, ""); status != 200 {
		t.Fatal("finance accept", status)
	}
	if status, _ := finance.call("POST", "login", map[string]any{"account": "finance@example.com", "password": "controlled-password-123"}, ""); status != 200 {
		t.Fatal("finance login", status)
	}
	if status, body := fixture.createDesignAs(finance, fixture.keyID, "finance-design", designInput()); status != 403 || speechErrorCode(body) != "forbidden" {
		t.Fatalf("finance creation: %d %v", status, body)
	}
	if status, _ := fixture.designActionAs(finance, fixture.keyID, "POST", "speech/designs/"+requestID+"/selection", ""); status != 403 {
		t.Fatalf("finance selection: %d", status)
	}
	if status, _ := fixture.designActionAs(finance, fixture.keyID, "POST", "speech/designs/"+requestID+"/deletion", "finance-delete"); status != 404 {
		t.Fatalf("finance deletion: %d", status)
	}

	// A different tenant administrator is not the creator: uniform not_found.
	status, secondTenant := fixture.admin.call("POST", "tenants", map[string]any{"name": "Other tenant"}, "")
	if status != 201 {
		t.Fatal("second tenant", status)
	}
	if status, _ := fixture.admin.call("PUT", "models/voice/tenant-grants", map[string]any{"tenants": []string{fixture.tenant, secondTenant["id"].(string)}}, "two-tenant-grant"); status != 200 {
		t.Fatal("second grant", status)
	}
	status, invite = fixture.admin.call("POST", "tenants/"+secondTenant["id"].(string)+"/invitations", map[string]any{"account": "other@example.com", "role": "administrator"}, "")
	if status != 201 {
		t.Fatal("other invite", status)
	}
	other := &consoleClient{test: t, server: fixture.server}
	if status, _ := other.call("POST", "invitations/accept", map[string]any{"token": invite["acceptance_token"], "password": "controlled-password-123"}, ""); status != 200 {
		t.Fatal("other accept", status)
	}
	if status, _ := other.call("POST", "login", map[string]any{"account": "other@example.com", "password": "controlled-password-123"}, ""); status != 200 {
		t.Fatal("other login", status)
	}
	if status, _ := other.call("GET", "speech/designs/"+requestID+"?tenant="+fixture.tenant, nil, ""); status != 404 {
		t.Fatalf("other tenant detail: %d", status)
	}
	// The creator's own row is readable, but neither finance nor the platform
	// administrator becomes the creator.
	if status, _ := fixture.admin.call("GET", "speech/designs/"+requestID+"?tenant="+fixture.tenant, nil, ""); status != 200 {
		t.Fatalf("creator detail: %d", status)
	}
}

func TestSpeechDesignFeeMatrixAndQuota(t *testing.T) {
	t.Run("explicit free voice price", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		zero := int64(0)
		fixture.enableDesign(zero)
		status, created := fixture.createDesign("fee-zero", designInput())
		if status != 202 {
			t.Fatalf("create: %d %v", status, created)
		}
		fixture.processDesigns()
		_, detail := fixture.designDetail(created["request_id"].(string))
		if detail["voice_fee_micro_usd"] != float64(0) || detail["fee_source"] != "provider_receipt+configured_voice_price" || detail["fee_micro_usd"] != "5" {
			t.Fatalf("explicit free price: %v", detail)
		}
	})
	t.Run("configured price without receipt", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		price := int64(7)
		fixture.enableDesign(price)
		fixture.upstream.designNoUsage = true
		status, created := fixture.createDesign("fee-pending", designInput())
		if status != 202 {
			t.Fatalf("create: %d %v", status, created)
		}
		fixture.processDesigns()
		_, detail := fixture.designDetail(created["request_id"].(string))
		if detail["usage_characters"] != nil || detail["preview_fee_status"] != "unknown" || detail["preview_fee_micro_usd"] != nil {
			t.Fatalf("preview receipt: %v", detail)
		}
		if detail["voice_fee_micro_usd"] != float64(7) || detail["fee_source"] != "configured_voice_price" || detail["fee_micro_usd"] != "7" || detail["fee_status"] != "pending" {
			t.Fatalf("configured price: %v", detail)
		}
	})
	t.Run("unknown without receipt or price", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		fixture.enableDesign(nil)
		fixture.upstream.designNoUsage = true
		status, created := fixture.createDesign("fee-unknown", designInput())
		if status != 202 {
			t.Fatalf("create: %d %v", status, created)
		}
		fixture.processDesigns()
		_, detail := fixture.designDetail(created["request_id"].(string))
		if detail["voice_fee_micro_usd"] != nil || detail["fee_micro_usd"] != nil || detail["fee_source"] != "unknown" || detail["fee_status"] != "pending" {
			t.Fatalf("unknown fee: %v", detail)
		}
	})
	t.Run("hard budget rejects before the provider", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		fixture.enableDesign(nil)
		zero := int64(0)
		if status, body := fixture.admin.call("PUT", "tenants/"+fixture.tenant+"/limits", ResourceLimits{Budget: &zero, Hard: true, Revision: 0}, "design-budget"); status != 200 {
			t.Fatalf("budget limit: %d %v", status, body)
		}
		status, result := fixture.createDesign("budget-denied", designInput())
		if status != 429 || speechErrorCode(result) != "tenant_budget_exceeded" {
			t.Fatalf("budget denial: %d %v", status, result)
		}
		if fixture.upstream.designHits != 0 {
			t.Fatal("budget denial reached the provider")
		}
	})
}

// TestSpeechDesignProviderFailureMatrix pins the design classification branches
// the QA report found only in a temporary probe: a definite rejection is a
// failed design with no charge and a released reservation, while a timeout, a
// disconnect, a 5xx, an unreadable 2xx, a missing voice id or a missing
// base_resp are creation_unknown and are never retried automatically.
func TestSpeechDesignProviderFailureMatrix(t *testing.T) {
	cases := []struct {
		name      string
		setup     func(*speechUpstream)
		state     string
		code      string
		feeStatus string
		feeSource string
	}{
		{"http rejection", func(upstream *speechUpstream) { upstream.designCode = 401 }, "failed", "provider_auth_failed", "confirmed", "not_charged"},
		{"business rejection", func(upstream *speechUpstream) {
			upstream.designBody = `{"base_resp":{"status_code":1004,"status_msg":"invalid api key"}}`
		}, "failed", "provider_auth_failed", "confirmed", "not_charged"},
		{"provider server error", func(upstream *speechUpstream) { upstream.designCode = 503 }, "creation_unknown", "speech_design_creation_unknown", "pending", "unknown"},
		{"transport timeout", func(upstream *speechUpstream) { upstream.designErr = context.DeadlineExceeded }, "creation_unknown", "speech_design_creation_unknown", "pending", "unknown"},
		{"transport disconnect", func(upstream *speechUpstream) { upstream.designUnknown = true }, "creation_unknown", "speech_design_creation_unknown", "pending", "unknown"},
		{"missing voice id", func(upstream *speechUpstream) {
			upstream.designBody = `{"base_resp":{"status_code":0,"status_msg":"success"},"trial_audio":""}`
		}, "creation_unknown", "speech_design_creation_unknown", "pending", "unknown"},
		{"unreadable success", func(upstream *speechUpstream) { upstream.designBody = `{"base_resp":` }, "creation_unknown", "speech_design_creation_unknown", "pending", "unknown"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			fixture := newSpeechFixture(t)
			fixture.enableDesign(nil)
			test.setup(fixture.upstream)
			operation := "failure-" + strings.ReplaceAll(test.name, " ", "-")
			status, created := fixture.createDesign(operation, designInput())
			if status != 202 {
				t.Fatalf("create: %d %v", status, created)
			}
			requestID := created["request_id"].(string)
			fixture.processDesigns()
			status, detail := fixture.designDetail(requestID)
			if status != 200 || detail["state"] != test.state || detail["error_code"] != test.code {
				t.Fatalf("settled design: %d %v", status, detail)
			}
			if detail["fee_micro_usd"] != nil || detail["fee_source"] != test.feeSource || detail["fee_status"] != test.feeStatus {
				t.Fatalf("fee projection: %v", detail)
			}
			if detail["voice_id"] != nil {
				t.Fatalf("failed or unknown design must not bind a voice: %v", detail)
			}
			var charges int
			if err := fixture.server.Store.DB.QueryRow("SELECT count(*) FROM charge_entries WHERE request_id=?", requestID).Scan(&charges); err != nil || charges != 0 {
				t.Fatalf("failure recorded a charge: %d %v", charges, err)
			}
			var running, pending, feeReserved int64
			if err := fixture.server.Store.DB.QueryRow("SELECT running,pending,fee_reserved FROM admissions WHERE request_id=?", requestID).Scan(&running, &pending, &feeReserved); err != nil {
				t.Fatalf("admission state: %v", err)
			}
			if test.state == "failed" {
				if running != 0 || pending != 0 || feeReserved != 0 {
					t.Fatalf("definite rejection must release its admission: running=%d pending=%d reserved=%d", running, pending, feeReserved)
				}
			} else if pending != 1 || feeReserved != 0 {
				t.Fatalf("unknown outcome must stay pending without a reservation: pending=%d reserved=%d", pending, feeReserved)
			}
			fixture.processDesigns()
			if fixture.upstream.designHits != 1 {
				t.Fatalf("design was retried automatically: %d hits", fixture.upstream.designHits)
			}
		})
	}
}

// TestSpeechDesignFailureReleasesFeeAndQuota proves the user-visible recovery
// path: a definite failure writes no fee, releases the reserved amount, and the
// same input can be submitted again with a new operation id under a budget sized
// for exactly one design.
func TestSpeechDesignFailureReleasesFeeAndQuota(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableDesign(nil)
	fixture.upstream.designCode = 401
	status, created := fixture.createDesign("release-op-1", designInput())
	if status != 202 {
		t.Fatalf("create: %d %v", status, created)
	}
	requestID := created["request_id"].(string)
	var reserved int64
	var running int64
	if err := fixture.server.Store.DB.QueryRow("SELECT fee_reserved,running FROM admissions WHERE request_id=?", requestID).Scan(&reserved, &running); err != nil {
		t.Fatalf("reservation: %v", err)
	}
	if reserved <= 0 || running != 1 {
		t.Fatalf("admission must reserve a positive fee while in flight: reserved=%d running=%d", reserved, running)
	}
	reservedFee := reserved
	fixture.processDesigns()
	if status, detail := fixture.designDetail(requestID); status != 200 || detail["state"] != "failed" || detail["fee_source"] != "not_charged" || detail["fee_micro_usd"] != nil {
		t.Fatalf("failed design: %d %v", status, detail)
	}
	var pending int64
	if err := fixture.server.Store.DB.QueryRow("SELECT running,pending,fee_reserved FROM admissions WHERE request_id=?", requestID).Scan(&running, &pending, &reserved); err != nil || running != 0 || pending != 0 || reserved != 0 {
		t.Fatalf("failure must release the reservation: running=%d pending=%d reserved=%d %v", running, pending, reserved, err)
	}
	// A hard budget of exactly one reservation only admits the retry if the
	// failed attempt truly released its hold.
	budget := reservedFee
	if status, body := fixture.admin.call("PUT", "tenants/"+fixture.tenant+"/limits", ResourceLimits{Budget: &budget, Hard: true, Revision: 0}, "release-budget"); status != 200 {
		t.Fatalf("budget limit: %d %v", status, body)
	}
	fixture.upstream.designCode = 0
	status, retried := fixture.createDesign("release-op-2", designInput())
	if status != 202 {
		t.Fatalf("retry after a definite failure must be admitted: %d %v", status, retried)
	}
	fixture.processDesigns()
	if status, done := fixture.designDetail(retried["request_id"].(string)); status != 200 || done["state"] != "ready" || done["voice_id"] != "design-voice-1" {
		t.Fatalf("retry design: %d %v", status, done)
	}
	if fixture.upstream.designHits != 2 {
		t.Fatalf("retry provider hits: %d", fixture.upstream.designHits)
	}
	// The successful retry consumed the one-design budget; a further explicit
	// submission is a clear over-limit rejection before any provider call.
	status, denied := fixture.createDesign("release-op-3", designInput())
	if status != 429 || speechErrorCode(denied) != "tenant_budget_exceeded" {
		t.Fatalf("over budget: %d %v", status, denied)
	}
	if fixture.upstream.designHits != 2 {
		t.Fatalf("over-budget attempt reached the provider: %d", fixture.upstream.designHits)
	}
}

// TestSpeechDesignPermissionDenialMatrix pins the design-entry authorization
// chain (AC-1): capability off, unregistered candidate, missing character price,
// a non-speech model, an unauthorized or disabled key and every hard limit are
// rejected before the provider and leave no success or fee.
func TestSpeechDesignPermissionDenialMatrix(t *testing.T) {
	zero := int64(0)

	t.Run("no session", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		status, body := fixture.createDesignAs(&consoleClient{test: t, server: fixture.server}, fixture.keyID, "deny-design-session", designInput())
		speechDesignDenied(t, fixture, status, 401, body, "unauthorized")
	})

	t.Run("unknown key", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		status, body := fixture.createDesignAs(fixture.admin, "design-missing-key", "deny-design-unknown", designInput())
		speechDesignDenied(t, fixture, status, 401, body, "unauthorized")
	})

	t.Run("cross tenant key", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		status, other := fixture.admin.call("POST", "tenants", map[string]any{"name": "Design denial tenant"}, "")
		if status != 201 {
			t.Fatalf("other tenant: %d", status)
		}
		otherTenant := other["id"].(string)
		if status, _ := fixture.admin.call("PUT", "models/voice/tenant-grants", map[string]any{"tenants": []string{fixture.tenant, otherTenant}}, "deny-design-grant"); status != 200 {
			t.Fatalf("cross tenant grant: %d", status)
		}
		status, otherKey := fixture.admin.call("POST", "tenants/"+otherTenant+"/keys", KeyInput{Name: "other design key", Application: "tests", Enabled: true, Models: []string{"voice"}, Revision: 1}, "deny-design-other-key")
		if status != 201 {
			t.Fatalf("other key: %d", status)
		}
		status, body := fixture.createDesignAs(fixture.admin, otherKey["id"].(string), "deny-design-cross", designInput())
		speechDesignDenied(t, fixture, status, 401, body, "unauthorized")
	})

	t.Run("disabled key", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		if status, _ := fixture.admin.call("PATCH", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID, KeyInput{Name: "speech app", Application: "tests", Enabled: false, Models: []string{"voice"}, Revision: 1}, "deny-design-disable-key"); status != 200 {
			t.Fatalf("disable key: %d", status)
		}
		status, body := fixture.createDesign("deny-design-disabled", designInput())
		speechDesignDenied(t, fixture, status, 401, body, "unauthorized")
	})

	t.Run("model not granted to key", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		model := map[string]any{"alias": "design-ungranted", "kind": "speech", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "speech-2.8-hd", "enabled": true, "priority": 0, "weight": 1}}}
		if status, _ := fixture.admin.call("POST", "models", model, "deny-design-model"); status != 201 {
			t.Fatalf("ungranted model: %d", status)
		}
		if status, _ := fixture.admin.call("PUT", "models/design-ungranted/tenant-grants", map[string]any{"tenants": []string{fixture.tenant}}, "deny-design-model-grant"); status != 200 {
			t.Fatalf("tenant grant: %d", status)
		}
		input := designInput()
		input["alias"] = "design-ungranted"
		status, body := fixture.createDesign("deny-design-forbidden", input)
		speechDesignDenied(t, fixture, status, 403, body, "model_forbidden")
	})

	t.Run("non-speech model", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		model := map[string]any{"alias": "design-chat", "kind": "chat", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "chat-model", "enabled": true, "priority": 0, "weight": 1}}}
		if status, _ := fixture.admin.call("POST", "models", model, "deny-design-chat"); status != 201 {
			t.Fatalf("chat model: %d", status)
		}
		if status, _ := fixture.admin.call("PUT", "models/design-chat/tenant-grants", map[string]any{"tenants": []string{fixture.tenant}}, "deny-design-chat-grant"); status != 200 {
			t.Fatalf("chat grant: %d", status)
		}
		if status, _ := fixture.admin.call("PATCH", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID, KeyInput{Name: "speech app", Application: "tests", Enabled: true, Models: []string{"voice", "design-chat"}, Revision: 1}, "deny-design-chat-key"); status != 200 {
			t.Fatalf("chat key grant: %d", status)
		}
		input := designInput()
		input["alias"] = "design-chat"
		status, body := fixture.createDesign("deny-design-kind", input)
		speechDesignDenied(t, fixture, status, 400, body, "model_not_speech")
	})

	t.Run("capability not enabled", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		status, body := fixture.createDesign("deny-design-disabled-capability", designInput())
		speechDesignDenied(t, fixture, status, 409, body, "speech_design_disabled")
	})

	t.Run("candidate not registered", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		fixture.enableDesign(nil)
		status, upstream := fixture.admin.call("GET", "upstreams/1", nil, "")
		if status != 200 {
			t.Fatalf("upstream read: %d", status)
		}
		if status, _ := fixture.admin.call("PATCH", "upstreams/1", map[string]any{"expected_revision": upstream["revision"], "name": upstream["name"], "url": upstream["url"], "enabled": false, "token": ""}, "deny-design-upstream"); status != 200 {
			t.Fatalf("disable upstream: %d", status)
		}
		status, body := fixture.createDesign("deny-design-candidate", designInput())
		speechDesignDenied(t, fixture, status, 409, body, "speech_design_candidate_required")
	})

	t.Run("character price missing", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		model := map[string]any{"alias": "design-unpriced", "kind": "speech", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "speech-2.8-hd", "enabled": true, "priority": 0, "weight": 1}}}
		if status, _ := fixture.admin.call("POST", "models", model, "deny-design-unpriced"); status != 201 {
			t.Fatalf("unpriced model: %d", status)
		}
		if status, _ := fixture.admin.call("PUT", "models/design-unpriced/tenant-grants", map[string]any{"tenants": []string{fixture.tenant}}, "deny-design-unpriced-grant"); status != 200 {
			t.Fatalf("unpriced grant: %d", status)
		}
		if status, _ := fixture.admin.call("PATCH", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID, KeyInput{Name: "speech app", Application: "tests", Enabled: true, Models: []string{"voice", "design-unpriced"}, Revision: 1}, "deny-design-unpriced-key"); status != 200 {
			t.Fatalf("unpriced key grant: %d", status)
		}
		if status, _ := fixture.admin.call("PUT", "models/design-unpriced/speech-design", map[string]any{"enabled": true, "candidates": []int64{1}, "expected_revision": 0}, "deny-design-unpriced-config"); status != 200 {
			t.Fatalf("unpriced design config: %d", status)
		}
		input := designInput()
		input["alias"] = "design-unpriced"
		status, body := fixture.createDesign("deny-design-price", input)
		speechDesignDenied(t, fixture, status, 409, body, "speech_price_required")
	})

	t.Run("paused tenant", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		fixture.enableDesign(nil)
		if _, err := fixture.server.Store.DB.Exec("UPDATE tenants SET active=0 WHERE id=?", fixture.tenant); err != nil {
			t.Fatalf("pause tenant: %v", err)
		}
		status, body := fixture.createDesign("deny-design-paused", designInput())
		speechDesignDenied(t, fixture, status, 403, body, "tenant_paused")
	})

	for _, test := range []struct {
		name   string
		limits ResourceLimits
		code   string
	}{
		{"tenant calls", ResourceLimits{Calls: &zero, Hard: true, Revision: 0}, "tenant_calls_exceeded"},
		{"tenant rpm", ResourceLimits{RPM: &zero, Hard: true, Revision: 0}, "tenant_rpm_exceeded"},
		{"tenant concurrency", ResourceLimits{Concurrency: &zero, Hard: true, Revision: 0}, "tenant_concurrency_exceeded"},
		{"tenant budget", ResourceLimits{Budget: &zero, Hard: true, Revision: 0}, "tenant_budget_exceeded"},
	} {
		t.Run(test.name, func(t *testing.T) {
			fixture := newSpeechFixture(t)
			fixture.enableDesign(nil)
			if status, body := fixture.admin.call("PUT", "tenants/"+fixture.tenant+"/limits", test.limits, "deny-design-"+strings.ReplaceAll(test.name, " ", "-")); status != 200 {
				t.Fatalf("limit: %d %v", status, body)
			}
			status, body := fixture.createDesign("deny-design-"+strings.ReplaceAll(test.name, " ", "-"), designInput())
			speechDesignDenied(t, fixture, status, 429, body, test.code)
		})
	}

	t.Run("key calls", func(t *testing.T) {
		fixture := newSpeechFixture(t)
		fixture.enableDesign(nil)
		if status, body := fixture.admin.call("PUT", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID+"/limits", ResourceLimits{Calls: &zero, Hard: true, Revision: 1}, "deny-design-key-calls"); status != 200 {
			t.Fatalf("key limit: %d %v", status, body)
		}
		status, body := fixture.createDesign("deny-design-key-calls", designInput())
		speechDesignDenied(t, fixture, status, 429, body, "key_calls_exceeded")
	})
}

func speechDesignDenied(t *testing.T, fixture *speechFixture, status, expected int, body map[string]any, code string) {
	t.Helper()
	if status != expected || speechErrorCode(body) != code {
		t.Fatalf("denial: status=%d code=%q want %d %q body=%v", status, speechErrorCode(body), expected, code, body)
	}
	if fixture.upstream.designHits != 0 {
		t.Fatalf("denied design reached the provider: %d", fixture.upstream.designHits)
	}
	var successes, charges, rows int
	if err := fixture.server.Store.DB.QueryRow("SELECT count(*) FROM requests WHERE state='success'").Scan(&successes); err != nil || successes != 0 {
		t.Fatalf("denied design recorded success: %d %v", successes, err)
	}
	if err := fixture.server.Store.DB.QueryRow("SELECT count(*) FROM charge_entries").Scan(&charges); err != nil || charges != 0 {
		t.Fatalf("denied design recorded a charge: %d %v", charges, err)
	}
	if err := fixture.server.Store.DB.QueryRow("SELECT count(*) FROM speech_designs").Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("denied design recorded a row: %d %v", rows, err)
	}
}

// TestSpeechDesignSelectionSwitchesBetweenCandidates pins AC-4 for a second
// candidate: changing the explicit selection is free, replaces the previous
// row and determines which designed voice a new synthesis may use.
func TestSpeechDesignSelectionSwitchesBetweenCandidates(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableDesign(nil)
	status, first := fixture.createDesign("switch-op-1", designInput())
	if status != 202 {
		t.Fatalf("first create: %d %v", status, first)
	}
	firstID := first["request_id"].(string)
	fixture.processDesigns()
	secondInput := designInput()
	secondInput["display_name"] = "第二个设计音色"
	fixture.upstream.designVoiceID = "design-voice-2"
	status, second := fixture.createDesign("switch-op-2", secondInput)
	if status != 202 {
		t.Fatalf("second create: %d %v", status, second)
	}
	secondID := second["request_id"].(string)
	fixture.processDesigns()
	if status, selected := fixture.designAction("POST", "speech/designs/"+firstID+"/selection", ""); status != 200 || selected["selected"] != true {
		t.Fatalf("select first: %d %v", status, selected)
	}
	if status, selected := fixture.designAction("POST", "speech/designs/"+secondID+"/selection", ""); status != 200 || selected["selected"] != true {
		t.Fatalf("select second: %d %v", status, selected)
	}
	status, available := fixture.designAvailable()
	selection, _ := available["selection"].(map[string]any)
	if status != 200 || selection["request_id"] != secondID || selection["valid"] != true {
		t.Fatalf("selection switch: %d %v", status, available)
	}
	if status, firstDetail := fixture.designDetail(firstID); status != 200 || firstDetail["selected"] != false {
		t.Fatalf("the previous selection must be replaced: %d %v", status, firstDetail)
	}
	if fixture.upstream.designHits != 2 || fixture.upstream.synthHits != 0 {
		t.Fatalf("switching selection must not call a provider: design=%d synth=%d", fixture.upstream.designHits, fixture.upstream.synthHits)
	}
	// The current selection may read; the replaced candidate must be refused.
	if status, synthesized := fixture.synthesize("switch-synth-second", map[string]any{"alias": "voice", "voice_id": "design-voice-2", "text": "用第二个设计音色朗读"}); status != 200 {
		t.Fatalf("synthesis with the switched selection: %d %v", status, synthesized)
	}
	status, denied := fixture.synthesize("switch-synth-first", map[string]any{"alias": "voice", "voice_id": "design-voice-1", "text": "未选定的旧候选"})
	if status != 400 || speechErrorCode(denied) != "speech_design_not_selected" {
		t.Fatalf("replaced selection must be refused: %d %v", status, denied)
	}
}

// TestSpeechDesignSensitiveTextNeverLeavesAccounting pins AC-5 at the persistent
// boundary: the description, preview text and provider hexadecimal audio never
// appear in a console response, the ledger export or the process log, and the
// sealed texts are cleared once dispatch starts.
func TestSpeechDesignSensitiveTextNeverLeavesAccounting(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableDesign(nil)
	prompt := "唯一可识别描述-7f3a1c"
	preview := "唯一可识别试听-9c2b4d"
	trialHex := hex.EncodeToString(wavSample(1000))
	input := designInput()
	input["prompt"] = prompt
	input["preview_text"] = preview

	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(previous) })

	status, createdRaw := fixture.createDesignRaw("privacy-op", input)
	if status != 202 {
		t.Fatalf("create raw: %d %s", status, createdRaw)
	}
	var created map[string]any
	if json.Unmarshal([]byte(createdRaw), &created) != nil {
		t.Fatalf("create response: %s", createdRaw)
	}
	requestID := created["request_id"].(string)
	assertSpeechDesignSensitiveAbsent(t, "create response", createdRaw, prompt, preview, trialHex)
	fixture.processDesigns()

	status, detail := fixture.admin.raw("GET", "speech/designs/"+requestID+"?tenant="+fixture.tenant)
	if status != 200 {
		t.Fatalf("detail raw: %d", status)
	}
	assertSpeechDesignSensitiveAbsent(t, "design detail", detail, prompt, preview, trialHex)
	status, list := fixture.admin.raw("GET", "speech/designs?tenant="+fixture.tenant+"&alias=voice&limit=50")
	if status != 200 {
		t.Fatalf("list raw: %d", status)
	}
	assertSpeechDesignSensitiveAbsent(t, "design list", list, prompt, preview, trialHex)
	status, available := fixture.admin.raw("GET", "speech/designs/available?tenant="+fixture.tenant+"&alias=voice&key="+fixture.keyID)
	if status != 200 {
		t.Fatalf("available raw: %d", status)
	}
	assertSpeechDesignSensitiveAbsent(t, "available catalogue", available, prompt, preview, trialHex)
	status, ledger := fixture.admin.raw("GET", "workspace/requests/"+requestID+"?tenant="+fixture.tenant)
	if status != 200 {
		t.Fatalf("ledger raw: %d", status)
	}
	assertSpeechDesignSensitiveAbsent(t, "request ledger", ledger, prompt, preview, trialHex)
	status, exported := fixture.admin.raw("GET", "workspace/requests/export?tenant="+fixture.tenant+"&request_id="+requestID)
	if status != 200 || !strings.Contains(exported, requestID) {
		t.Fatalf("ledger export: %d %s", status, exported)
	}
	assertSpeechDesignSensitiveAbsent(t, "ledger export", exported, prompt, preview, trialHex)
	assertSpeechDesignSensitiveAbsent(t, "process log", logs.String(), prompt, preview, trialHex)

	var promptSealed, previewSealed int
	var demoStored int
	if err := fixture.server.Store.DB.QueryRow("SELECT prompt_encrypted IS NOT NULL,preview_encrypted IS NOT NULL,demo_audio IS NOT NULL FROM speech_designs WHERE request_id=?", requestID).Scan(&promptSealed, &previewSealed, &demoStored); err != nil {
		t.Fatalf("sealed text state: %v", err)
	}
	if promptSealed != 0 || previewSealed != 0 {
		t.Fatalf("sealed texts must be cleared at dispatch: prompt=%d preview=%d", promptSealed, previewSealed)
	}
	if demoStored != 1 {
		t.Fatal("the decoded trial audio must be kept as a product artifact")
	}
	// The stored trial is the decoded container, never the provider hexadecimal.
	var stored string
	if err := fixture.server.Store.DB.QueryRow("SELECT cast(demo_audio as text) FROM speech_designs WHERE request_id=?", requestID).Scan(&stored); err != nil {
		t.Fatalf("stored trial: %v", err)
	}
	if strings.Contains(stored, trialHex) {
		t.Fatal("the provider hexadecimal trial must not be stored")
	}
}

func assertSpeechDesignSensitiveAbsent(t *testing.T, surface, body, prompt, preview, trialHex string) {
	t.Helper()
	for name, value := range map[string]string{"description": prompt, "preview text": preview, "trial hex": trialHex} {
		if strings.Contains(body, value) {
			t.Fatalf("%s leaked the %s", surface, name)
		}
	}
}

func TestSpeechDesignSchemaInstalledAtCurrentLevel(t *testing.T) {
	fixture := newSpeechFixture(t)
	var version int
	if err := fixture.server.Store.DB.QueryRow("SELECT version FROM meta").Scan(&version); err != nil || version != speechDesignSchemaLevel {
		t.Fatalf("schema version: %d %v", version, err)
	}
	for _, table := range []string{"speech_design_profiles", "speech_design_candidates", "speech_designs", "speech_design_selections"} {
		var name string
		if err := fixture.server.Store.DB.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&name); err != nil || name != table {
			t.Fatalf("missing table %s: %v", table, err)
		}
	}
}

func TestSpeechDesignTrialExpiryAndRestartRecovery(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableDesign(nil)
	status, created := fixture.createDesign("expiry-op", designInput())
	if status != 202 {
		t.Fatalf("create: %d %v", status, created)
	}
	requestID := created["request_id"].(string)
	fixture.processDesigns()
	if status, detail := fixture.designDetail(requestID); status != 200 || detail["demo_state"] != "ready" {
		t.Fatalf("ready before expiry: %d %v", status, detail)
	}
	// Past the 24-hour retention boundary the BLOB is cleared and a read answers
	// the explicit expiry code; the candidate record and ledger stay.
	fixture.advance(25 * time.Hour)
	if _, err := expireSpeechDesignDemos(fixture.server.Store.DB, fixture.server.Store.now()); err != nil {
		t.Fatalf("expire trials: %v", err)
	}
	trial := fixture.designTrial(requestID, false)
	if trial.Code != 410 || !strings.Contains(trial.Body.String(), "speech_audio_expired") {
		t.Fatalf("expired trial: %d %s", trial.Code, trial.Body.String())
	}
	status, expired := fixture.designDetail(requestID)
	if status != 200 || expired["demo_state"] != "expired" || expired["state"] != "ready" || expired["voice_id"] != "design-voice-1" {
		t.Fatalf("expired detail: %d %v", status, expired)
	}

	// An accepted attempt with no dispatch is failed on restart and releases its
	// admission; nothing is sent to the provider.
	status, pending := fixture.createDesign("recovery-op", designInput())
	if status != 202 {
		t.Fatalf("create pending: %d %v", status, pending)
	}
	pendingID := pending["request_id"].(string)
	if err := fixture.server.Store.recoverSpeechDesigns(); err != nil {
		t.Fatalf("recover designs: %v", err)
	}
	status, recovered := fixture.designDetail(pendingID)
	if status != 200 || recovered["state"] != "failed" || recovered["error_code"] != "speech_design_interrupted" || recovered["fee_micro_usd"] != nil {
		t.Fatalf("restart recovery: %d %v", status, recovered)
	}
	if fixture.upstream.designHits != 1 {
		t.Fatalf("restart recovery reached the provider: %d", fixture.upstream.designHits)
	}
}

// TestSpeechPrivateVoiceSeamsStayPerCapability pins the architecture review
// fix for issue #184: each private-voice capability owns the lookup and
// ownership rule for its own rows, so either one can be verified and changed
// without the other. A combined seam regressed this by putting clone
// classification behind the design capability's constructor and storage.
func TestSpeechPrivateVoiceSeamsStayPerCapability(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	status, created := fixture.createClone("clone-seam-1", fixture.defaultCloneForm())
	if status != 202 {
		t.Fatalf("clone create: %d %v", status, created)
	}
	cloneVoice := created["voice_id"].(string)
	fixture.server.processSpeechCloneJobs(context.Background())

	fixture.enableDesign(nil)
	if status, designed := fixture.createDesign("design-seam-1", designInput()); status != 202 {
		t.Fatalf("design create: %d %v", status, designed)
	}
	designVoice := "design-voice-1"
	fixture.processDesigns()

	transaction, err := fixture.server.Store.DB.Begin()
	if err != nil {
		t.Fatal("seam transaction", err)
	}
	defer transaction.Rollback()
	var tenantID, createdBy string
	if err := transaction.QueryRow("SELECT tenant_id,created_by FROM speech_designs WHERE voice_id=?", designVoice).Scan(&tenantID, &createdBy); err != nil {
		t.Fatalf("design row identity: %v", err)
	}
	cloneSeam := speechCloneVoiceOwnership(fixture.server.Store.Schema)
	designSeam := speechDesignVoiceOwnershipFor(fixture.server.Store.Schema)

	if row, access, err := designSeam.VoiceAccess(transaction, tenantID, createdBy, designVoice); err != nil || access != speechVoiceOwned || row.VoiceID != designVoice {
		t.Fatalf("design seam must classify its own row: %q %v %v", row.VoiceID, access, err)
	}
	if _, access, err := designSeam.VoiceAccess(transaction, tenantID, createdBy, cloneVoice); err != nil || access != speechVoiceSystem {
		t.Fatalf("design seam must not read clone rows: %v %v", access, err)
	}
	if job, access, err := cloneSeam.VoiceAccess(transaction, tenantID, createdBy, cloneVoice); err != nil || access != speechVoiceOwned || job.VoiceID != cloneVoice {
		t.Fatalf("clone seam must classify its own row: %q %v %v", job.VoiceID, access, err)
	}
	if _, access, err := cloneSeam.VoiceAccess(transaction, tenantID, createdBy, designVoice); err != nil || access != speechVoiceSystem {
		t.Fatalf("clone seam must not read design rows: %v %v", access, err)
	}
	if _, access, err := speechDesignVoiceOwnershipFor(speechDesignSchemaLevel-1).VoiceAccess(transaction, tenantID, createdBy, designVoice); err != nil || access != speechVoiceSystem {
		t.Fatalf("design seam must gate its own schema level: %v %v", access, err)
	}
	if _, access, err := speechCloneVoiceOwnership(speechCloneSchemaLevel-1).VoiceAccess(transaction, tenantID, createdBy, cloneVoice); err != nil || access != speechVoiceSystem {
		t.Fatalf("clone seam must gate its own schema level: %v %v", access, err)
	}
}

// TestSpeechDesignIdentifierCollisionWithCloneStaysUnknown pins the collision
// rule after the identifier ownership moved behind each capability's seam: a
// design that receives a provider id already bound by a clone job must become
// an unknown result (never bound locally, never retried), and the design store
// must learn that through the private-voice directory rather than by reading
// the clone table itself.
func TestSpeechDesignIdentifierCollisionWithCloneStaysUnknown(t *testing.T) {
	fixture := newSpeechFixture(t)
	fixture.enableClone()
	status, created := fixture.createClone("clone-collision-1", fixture.defaultCloneForm())
	if status != 202 {
		t.Fatalf("clone create: %d %v", status, created)
	}
	cloneVoice := created["voice_id"].(string)
	fixture.server.processSpeechCloneJobs(context.Background())

	fixture.enableDesign(nil)
	fixture.upstream.designVoiceID = cloneVoice
	status, designed := fixture.createDesign("design-collision-1", designInput())
	if status != 202 {
		t.Fatalf("design create: %d %v", status, designed)
	}
	requestID := designed["request_id"].(string)
	fixture.processDesigns()

	status, detail := fixture.designDetail(requestID)
	if status != 200 || detail["state"] != "creation_unknown" || detail["error_code"] != "speech_design_conflict" {
		t.Fatalf("collision must stay unknown: %d %v", status, detail)
	}
	if detail["voice_id"] != nil {
		t.Fatalf("collision must not bind the identifier locally: %v", detail["voice_id"])
	}
	if detail["fee_status"] != "pending" {
		t.Fatalf("collision fee must stay pending: %v", detail["fee_status"])
	}
	if fixture.upstream.designHits != 1 {
		t.Fatalf("collision must be recorded once, not retried: %d", fixture.upstream.designHits)
	}
}
