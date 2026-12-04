package relay

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func favoriteAliases(test *testing.T, result map[string]any) []string {
	test.Helper()
	items, ok := result["items"].([]any)
	if !ok {
		test.Fatal("favorites response is not a collection")
	}
	aliases := []string{}
	for _, item := range items {
		aliases = append(aliases, item.(string))
	}
	return aliases
}

func TestModelFavoritesContractAndIdempotency(t *testing.T) {
	t.Parallel()
	fixture := governedInstallation(t, false)
	admin := &fixture.admin
	if status, result := admin.call("GET", "model-favorites", nil, ""); status != 200 || len(favoriteAliases(t, result)) != 0 {
		t.Fatal("fresh favorites must be an empty collection", status)
	}
	for _, path := range []string{"model-favorites", "model-favorites/governed", "model-favorites/unknown-model"} {
		request := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:5544/admin/api/"+path, nil)
		writer := httptest.NewRecorder()
		fixture.server.ServeHTTP(writer, request)
		if writer.Code != 401 {
			t.Fatal("favorites without session must be unauthorized", path, writer.Code)
		}
	}
	anonymous := consoleClient{test: t, server: fixture.server}
	if status, _ := anonymous.call("GET", "model-favorites", nil, ""); status != 401 {
		t.Fatal("favorites read without session", status)
	}
	data, _ := json.Marshal(map[string]any{})
	write := func(origin, csrf string) int {
		request := httptest.NewRequest(http.MethodPut, "http://127.0.0.1:5544/admin/api/model-favorites/governed", bytes.NewReader(data))
		request.Header.Set("Content-Type", "application/json")
		if origin != "" {
			request.Header.Set("Origin", origin)
		}
		if csrf != "" {
			request.Header.Set("X-CSRF-Token", csrf)
		}
		if admin.cookie != nil {
			request.AddCookie(admin.cookie)
		}
		writer := httptest.NewRecorder()
		fixture.server.ServeHTTP(writer, request)
		return writer.Code
	}
	if status := write("", admin.csrf); status != 403 {
		t.Fatal("favorite write without Origin", status)
	}
	if status := write("http://127.0.0.1:5544", "wrong-token"); status != 403 {
		t.Fatal("favorite write with wrong CSRF", status)
	}
	if status, result := admin.call("PUT", "model-favorites/governed", nil, ""); status != 200 || result["favorite"] != true || result["already_present"] != false {
		t.Fatal("favorite create", status, result)
	}
	if status, result := admin.call("PUT", "model-favorites/governed", nil, ""); status != 200 || result["favorite"] != true || result["already_present"] != true {
		t.Fatal("favorite replay must be idempotent", status, result)
	}
	var rows int
	if fixture.store.DB.QueryRow("SELECT count(*) FROM model_favorites WHERE user_id='platform-admin' AND alias='governed'").Scan(&rows) != nil || rows != 1 {
		t.Fatal("repeated favorite created duplicate rows", rows)
	}
	if status, result := admin.call("GET", "model-favorites", nil, ""); status != 200 || len(favoriteAliases(t, result)) != 1 || favoriteAliases(t, result)[0] != "governed" {
		t.Fatal("favorites read after create", status)
	}
	if status, result := admin.call("GET", "model-favorites?include_ungranted=true", nil, ""); status != 200 || len(favoriteAliases(t, result)) != 1 {
		t.Fatal("platform include_ungranted favorites read", status)
	}
	if status, _ := admin.call("PUT", "model-favorites/unknown-model", nil, ""); status != 404 {
		t.Fatal("favorite of invisible model", status)
	}
	if status, _ := admin.call("POST", "model-favorites", nil, ""); status != 405 {
		t.Fatal("favorites collection write", status)
	}
	if status, _ := admin.call("GET", "model-favorites/governed", nil, ""); status != 404 {
		t.Fatal("favorite member read", status)
	}
	if status, result := admin.call("DELETE", "model-favorites/governed", nil, ""); status != 200 || result["favorite"] != false {
		t.Fatal("favorite delete", status, result)
	}
	if status, _ := admin.call("DELETE", "model-favorites/governed", nil, ""); status != 200 {
		t.Fatal("favorite delete must be idempotent", status)
	}
	if fixture.store.DB.QueryRow("SELECT count(*) FROM model_favorites").Scan(&rows) != nil || rows != 0 {
		t.Fatal("favorite rows after delete", rows)
	}
}

func TestModelFavoritesScopeIsolationAndRevocation(t *testing.T) {
	t.Parallel()
	fixture := governedInstallation(t, false)
	admin := &fixture.admin
	if status, _ := admin.call("POST", "models", map[string]any{"alias": "ungoverned", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "controlled", "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 201 {
		t.Fatal("ungranted model", status)
	}
	if status, _ := admin.call("PUT", "model-favorites/ungoverned", nil, ""); status != 200 {
		t.Fatal("platform favorite of ungranted model", status)
	}
	status, invitation := admin.call("POST", "tenants/"+fixture.tenant+"/invitations", map[string]any{"account": "member@controlled.example", "role": "administrator"}, "")
	if status != 201 {
		t.Fatal("invite member", status)
	}
	member := &consoleClient{test: t, server: fixture.server}
	if status, _ := member.call("POST", "invitations/accept", map[string]any{"token": invitation["acceptance_token"], "password": "controlled-password-long"}, ""); status != 200 {
		t.Fatal("accept member", status)
	}
	if status, _ := member.call("POST", "login", map[string]any{"account": "member@controlled.example", "password": "controlled-password-long"}, ""); status != 200 {
		t.Fatal("member login", status)
	}
	if status, _ := member.call("GET", "model-favorites", nil, ""); status != 400 {
		t.Fatal("member favorites without tenant must require tenant", status)
	}
	if status, _ := member.call("GET", "model-favorites?tenant="+fixture.tenant+"&include_ungranted=true", nil, ""); status != 403 {
		t.Fatal("member include_ungranted must stay platform only", status)
	}
	if status, _ := member.call("GET", "model-favorites?tenant=unknown-tenant", nil, ""); status != 404 {
		t.Fatal("member favorites in foreign tenant", status)
	}
	scoped := "model-favorites?tenant=" + fixture.tenant
	if status, result := member.call("GET", scoped, nil, ""); status != 200 || len(favoriteAliases(t, result)) != 0 {
		t.Fatal("admin favorites must not leak into member scope", status)
	}
	if status, _ := member.call("PUT", scoped, nil, ""); status != 405 {
		t.Fatal("favorites collection write", status)
	}
	if status, _ := member.call("PUT", "model-favorites/governed?tenant="+fixture.tenant, nil, ""); status != 200 {
		t.Fatal("member favorite granted model", status)
	}
	if status, result := member.call("GET", scoped, nil, ""); status != 200 || len(favoriteAliases(t, result)) != 1 || favoriteAliases(t, result)[0] != "governed" {
		t.Fatal("member favorites after create", status)
	}
	if status, _ := member.call("PUT", "model-favorites/ungoverned?tenant="+fixture.tenant, nil, ""); status != 404 {
		t.Fatal("member favorite of ungranted model must not expose existence", status)
	}
	if status, result := admin.call("GET", "model-favorites", nil, ""); status != 200 || len(favoriteAliases(t, result)) != 1 || favoriteAliases(t, result)[0] != "ungoverned" {
		t.Fatal("member favorite must not leak into platform scope", status)
	}
	if status, _ := admin.call("PUT", "models/governed/tenant-grants", map[string]any{"tenants": []string{}}, ""); status != 200 {
		t.Fatal("revoke grant", status)
	}
	if status, result := member.call("GET", scoped, nil, ""); status != 200 || len(favoriteAliases(t, result)) != 0 {
		t.Fatal("revoked model must leave the favorites view", status)
	}
	if status, _ := member.call("PUT", "model-favorites/governed?tenant="+fixture.tenant, nil, ""); status != 404 {
		t.Fatal("favorite write after revocation", status)
	}
	var retained int
	if fixture.store.DB.QueryRow("SELECT count(*) FROM model_favorites WHERE alias='governed'").Scan(&retained) != nil || retained != 1 {
		t.Fatal("revocation must retain the stored favorite", retained)
	}
	if status, _ := admin.call("PUT", "models/governed/tenant-grants", map[string]any{"tenants": []string{fixture.tenant}}, ""); status != 200 {
		t.Fatal("restore grant", status)
	}
	if status, result := member.call("GET", scoped, nil, ""); status != 200 || len(favoriteAliases(t, result)) != 1 || favoriteAliases(t, result)[0] != "governed" {
		t.Fatal("restored grant must reveal the retained favorite", status)
	}
	if status, _ := member.call("DELETE", "model-favorites/governed?tenant="+fixture.tenant, nil, ""); status != 200 {
		t.Fatal("member unfavorite", status)
	}
	if status, result := member.call("GET", scoped, nil, ""); status != 200 || len(favoriteAliases(t, result)) != 0 {
		t.Fatal("member favorites after delete", status)
	}
}

func TestModelFavoritesRestart(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	password, err := InitConsole(filepath.Join(root, "data"), filepath.Join(root, "key"))
	if err != nil {
		t.Fatal("init", err)
	}
	store, err := Open(filepath.Join(root, "data"), filepath.Join(root, "key"))
	if err != nil {
		t.Fatal("open", err)
	}
	server := New(store, Config{Authority: "127.0.0.1:5544"})
	admin := consoleClient{test: t, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		t.Fatal("login", status)
	}
	if status, _ := admin.call("POST", "upstreams", map[string]any{"name": "restart source", "url": "https://8.8.8.8/v1", "token": "controlled-only", "enabled": true}, ""); status != 201 {
		t.Fatal("source", status)
	}
	if status, _ := admin.call("POST", "models", map[string]any{"alias": "kept", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "controlled", "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 201 {
		t.Fatal("model", status)
	}
	if status, _ := admin.call("PUT", "model-favorites/kept", nil, ""); status != 200 {
		t.Fatal("favorite", status)
	}
	if err := store.Close(); err != nil {
		t.Fatal("close", err)
	}
	reopened, err := Open(filepath.Join(root, "data"), filepath.Join(root, "key"))
	if err != nil {
		t.Fatal("reopen", err)
	}
	defer reopened.Close()
	server = New(reopened, Config{Authority: "127.0.0.1:5544"})
	admin = consoleClient{test: t, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		t.Fatal("relogin", status)
	}
	if status, result := admin.call("GET", "model-favorites", nil, ""); status != 200 || len(favoriteAliases(t, result)) != 1 || favoriteAliases(t, result)[0] != "kept" {
		t.Fatal("favorites must survive a service restart", status)
	}
	if _, err := reopened.DB.Exec("DELETE FROM route_candidates WHERE alias='kept'; DELETE FROM models WHERE alias='kept'"); err != nil {
		t.Fatal("controlled model removal", err)
	}
	var remaining int
	if reopened.DB.QueryRow("SELECT count(*) FROM model_favorites").Scan(&remaining) != nil || remaining != 0 {
		t.Fatal("model removal must cascade favorite rows", remaining)
	}
	if status, result := admin.call("GET", "model-favorites", nil, ""); status != 200 || len(favoriteAliases(t, result)) != 0 {
		t.Fatal("removed model must leave the favorites view", status)
	}
	if status, _ := admin.call("PUT", "model-favorites/kept", nil, ""); status != 404 {
		t.Fatal("favorite of removed model", status)
	}
}

func TestModelFavoritesMigrationFromConsoleSchemas(t *testing.T) {
	t.Parallel()
	for _, version := range []int{1, 2, 3} {
		t.Run(map[int]string{1: "schema1", 2: "schema2", 3: "schema3"}[version], func(t *testing.T) {
			var directory, keyFile, password string
			if version == 1 {
				directory, keyFile = legacyInstallation(t, true)
			} else {
				root := t.TempDir()
				directory, keyFile = filepath.Join(root, "data"), filepath.Join(root, "key")
				var err error
				if version == 2 {
					password, err = Init(directory, keyFile)
				} else {
					location, err := ResolveLocation(directory, keyFile, "", false)
					if err != nil {
						t.Fatal("fixture location", err)
					}
					password, err = initSchemaAt(location, 3)
				}
				if err != nil {
					t.Fatal("fixture init", err)
				}
			}
			result, err := UpgradeConsole(directory, keyFile, filepath.Join(t.TempDir(), "backup.tar"))
			if err != nil || result.Result != "migrated" || result.Schema != currentSchema || result.FromSchema != version {
				t.Fatal("favorites migration", result, err)
			}
			store, err := Open(directory, keyFile)
			if err != nil {
				t.Fatal("migrated open", err)
			}
			if store.Schema != currentSchema {
				t.Fatal("migrated schema", store.Schema)
			}
			if version == 3 {
				server := New(store, Config{Authority: "127.0.0.1:5544"})
				admin := consoleClient{test: t, server: server}
				if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
					t.Fatal("migrated login", status)
				}
				if status, _ := admin.call("POST", "upstreams", map[string]any{"name": "migrated source", "url": "https://8.8.8.8/v1", "token": "controlled-only", "enabled": true}, ""); status != 201 {
					t.Fatal("migrated source", status)
				}
				if status, _ := admin.call("POST", "models", map[string]any{"alias": "migrated", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "controlled", "enabled": true, "priority": 0, "weight": 1}}}, ""); status != 201 {
					t.Fatal("migrated model", status)
				}
				if status, _ := admin.call("PUT", "model-favorites/migrated", nil, ""); status != 200 {
					t.Fatal("migrated favorite", status)
				}
				if status, listed := admin.call("GET", "model-favorites", nil, ""); status != 200 || len(favoriteAliases(t, listed)) != 1 {
					t.Fatal("migrated favorites read", status)
				}
			}
			var requests int
			if version == 1 && (store.DB.QueryRow("SELECT count(*) FROM requests WHERE id='old-id'").Scan(&requests) != nil || requests != 1) {
				t.Fatal("migration lost historical rows")
			}
			store.Close()
			repeat, err := UpgradeConsole(directory, keyFile, filepath.Join(t.TempDir(), "repeat.tar"))
			if err != nil || repeat.Result != "already_current" || repeat.Schema != currentSchema {
				t.Fatal("repeat migration must be idempotent", repeat, err)
			}
		})
	}
}
