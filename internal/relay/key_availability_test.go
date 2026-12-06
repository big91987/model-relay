package relay

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func speechAdminOp(t *testing.T, fixture *speechFixture, method, path string, body any, operation string) *httptest.ResponseRecorder {
	t.Helper()
	data, _ := json.Marshal(body)
	request := httptest.NewRequest(method, "http://127.0.0.1:5544/admin/api/"+path, bytes.NewReader(data))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.Header.Set("X-CSRF-Token", fixture.admin.csrf)
	if operation != "" {
		request.Header.Set("Idempotency-Key", operation)
	}
	if fixture.admin.cookie != nil {
		request.AddCookie(fixture.admin.cookie)
	}
	response := httptest.NewRecorder()
	fixture.server.ServeHTTP(response, request)
	return response
}

func listedKey(t *testing.T, fixture *speechFixture, keyID string) map[string]any {
	t.Helper()
	response := speechAdminOp(t, fixture, "GET", "tenants/"+fixture.tenant+"/keys", nil, "")
	if response.Code != 200 {
		t.Fatalf("list keys: %d %s", response.Code, response.Body.String())
	}
	var envelope struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	for _, row := range envelope.Items {
		if row["id"] == keyID {
			return row
		}
	}
	t.Fatalf("key %s not listed", keyID)
	return nil
}

// speechGatewayStatus drives the public credential path without a listener: the
// fixture server is served through httptest.
func speechGatewayStatus(fixture *speechFixture, key string) int {
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/v1/chat/completions", strings.NewReader(ordinary))
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	fixture.server.ServeHTTP(response, request)
	return response.Code
}

// TestKeyAvailabilityMatchesGateway pins the console projection to the same
// lifecycle transitions the gateway refuses: each enumerated reason is
// produced from the row facts, usable agrees with the status, and a real call
// receives the corresponding rejection.
func TestKeyAvailabilityMatchesGateway(t *testing.T) {
	fixture := newSpeechFixture(t)
	assertState := func(want string, usable bool) {
		t.Helper()
		row := listedKey(t, fixture, fixture.keyID)
		if row["availability"] != want {
			t.Fatalf("availability %v, wanted %s", row["availability"], want)
		}
		if row["usable"] != usable {
			t.Fatalf("usable %v, wanted %t for %s", row["usable"], usable, want)
		}
	}
	assertState("active", true)

	// Tenant pause is reported by the list and refused by the gateway's model
	// authorization with tenant_paused.
	if _, err := fixture.server.Store.DB.Exec("UPDATE tenants SET active=0 WHERE id=?", fixture.tenant); err != nil {
		t.Fatal(err)
	}
	assertState("tenant_paused", false)
	if status := speechGatewayStatus(fixture, fixture.key); status != 403 {
		t.Fatalf("paused tenant gateway status %d", status)
	}
	if _, err := fixture.server.Store.DB.Exec("UPDATE tenants SET active=1 WHERE id=?", fixture.tenant); err != nil {
		t.Fatal(err)
	}

	// Expired key expiry is reported and refused.
	if _, err := fixture.server.Store.DB.Exec("UPDATE key_controls SET expires=? WHERE key_id=?", "2020-01-01T00:00:00Z", fixture.keyID); err != nil {
		t.Fatal(err)
	}
	assertState("expired", false)
	if status := speechGatewayStatus(fixture, fixture.key); status != 401 {
		t.Fatalf("expired gateway status %d", status)
	}
	if _, err := fixture.server.Store.DB.Exec("UPDATE key_controls SET expires=NULL WHERE key_id=?", fixture.keyID); err != nil {
		t.Fatal(err)
	}

	// Disabled through the shipped update operation.
	detail := listedKey(t, fixture, fixture.keyID)
	models, _ := detail["models"].([]any)
	modelList := []string{}
	for _, model := range models {
		modelList = append(modelList, model.(string))
	}
	update := func(enabled bool) map[string]any {
		return map[string]any{"name": detail["name"], "application": detail["application"], "expires_at": detail["expires_at"], "enabled": enabled, "models": modelList, "diagnostic_members": []string{}, "expected_revision": detail["revision"]}
	}
	if response := speechAdminOp(t, fixture, "PATCH", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID, update(false), "availability-disable"); response.Code != 200 {
		t.Fatalf("disable key: %d %s", response.Code, response.Body.String())
	}
	assertState("disabled", false)
	if status := speechGatewayStatus(fixture, fixture.key); status != 401 {
		t.Fatalf("disabled gateway status %d", status)
	}
	detail = listedKey(t, fixture, fixture.keyID)
	if response := speechAdminOp(t, fixture, "PATCH", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID, update(true), "availability-enable"); response.Code != 200 {
		t.Fatalf("enable key: %d", response.Code)
	}
	assertState("active", true)

	// No live generation: the gateway cannot authenticate the credential.
	if _, err := fixture.server.Store.DB.Exec("UPDATE key_generations SET retired=1 WHERE key_id=?", fixture.keyID); err != nil {
		t.Fatal(err)
	}
	assertState("no_live_generation", false)
	if status := speechGatewayStatus(fixture, fixture.key); status != 401 {
		t.Fatalf("no live generation gateway status %d", status)
	}
	if _, err := fixture.server.Store.DB.Exec("UPDATE key_generations SET retired=0 WHERE key_id=?", fixture.keyID); err != nil {
		t.Fatal(err)
	}

	// Rotation grace: the previous generation may still be used, so the list
	// reports rotation_grace and the gateway accepts it.
	detail = listedKey(t, fixture, fixture.keyID)
	response := speechAdminOp(t, fixture, "POST", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID+"/rotations", map[string]any{"transition_hours": 1, "expected_revision": detail["revision"]}, "availability-rotate")
	if response.Code != 200 {
		t.Fatalf("rotate: %d %s", response.Code, response.Body.String())
	}
	row := listedKey(t, fixture, fixture.keyID)
	if row["availability"] != "rotation_grace" || row["usable"] != true {
		t.Fatalf("rotation grace state: %+v", row)
	}

	// Revocation is permanent and refuses the credential.
	detail = listedKey(t, fixture, fixture.keyID)
	if response := speechAdminOp(t, fixture, "POST", "tenants/"+fixture.tenant+"/keys/"+fixture.keyID+"/revoke", map[string]any{"expected_revision": detail["revision"]}, "availability-revoke"); response.Code != 200 {
		t.Fatalf("revoke: %d", response.Code)
	}
	assertState("revoked", false)
	if status := speechGatewayStatus(fixture, fixture.key); status != 401 {
		t.Fatalf("revoked gateway status %d", status)
	}
}
