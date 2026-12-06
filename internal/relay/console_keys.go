package relay

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

type ControlledKey struct {
	AppKey
	Tenant      string           `json:"tenant_id"`
	Application string           `json:"application"`
	Expires     *string          `json:"expires_at"`
	Revoked     bool             `json:"revoked"`
	Revision    int64            `json:"revision"`
	Models      []string         `json:"models"`
	Diagnostics []string         `json:"diagnostic_members"`
	Generations []map[string]any `json:"generations"`
	// Usable and ChatModels are derived, call-time facts computed by the
	// server so the console never re-derives key lifecycle or model
	// authorization policy in the browser. Usable comes from the same
	// keyAccess predicate the gateway confirms before dispatch; ChatModels is
	// the set form of the same key∧tenant grant predicate the admission
	// transaction enforces. Both are safe to expose: neither reveals a
	// credential or digest.
	Usable bool `json:"usable"`
	// Availability is the human/machine reason behind Usable, produced by the
	// same predicate. The console renders this value instead of re-deriving
	// key lifecycle state in the browser.
	Availability string   `json:"availability"`
	ChatModels   []string `json:"chat_models"`
	SpeechModels []string `json:"speech_models"`
}

// modelGrantJoin is the one definition of "this key may call this model": the
// key must hold the grant and the key's tenant must hold the same grant. The
// admission transaction, authorizeModel and the console's chat-model
// projection all read this predicate instead of re-deriving it.
const modelGrantJoin = `key_model_grants k JOIN key_controls kc ON kc.key_id=k.key_id JOIN tenant_model_grants g ON g.alias=k.alias AND g.tenant_id=kc.tenant_id`

type KeyInput struct {
	Name        string   `json:"name"`
	Application string   `json:"application"`
	Expires     *string  `json:"expires_at"`
	Enabled     bool     `json:"enabled"`
	Models      []string `json:"models"`
	Diagnostics []string `json:"diagnostic_members"`
	Revision    int64    `json:"expected_revision"`
}

func operationStart(transaction *sql.Tx, actor string, request *http.Request, action string, input any) (string, string, []byte, error) {
	return operationStartFor(transaction, actor, request.Header.Get("Idempotency-Key"), request.URL.Path, action, input)
}

// operationStartFor is the transport-neutral form of operationStart: the
// caller passes the already parsed idempotency key and request path so a
// publish operation never needs an *http.Request.
func operationStartFor(transaction *sql.Tx, actor, operation, path, action string, input any) (string, string, []byte, error) {
	if !validName(operation) || len(operation) > 128 {
		return "", "", nil, errors.New("idempotency_key_required")
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return "", "", nil, errors.New("invalid_request")
	}
	fingerprint := digest(action + ":" + path + ":" + string(encoded))
	var saved []byte
	var objectID, savedAction string
	err = transaction.QueryRow("SELECT fingerprint,object_id,action FROM console_operations WHERE actor=? AND operation=?", actor, operation).Scan(&saved, &objectID, &savedAction)
	if err == nil {
		if !bytes.Equal(saved, fingerprint) || savedAction != action {
			return "", "", nil, errors.New("idempotency_conflict")
		}
		return operation, objectID, fingerprint, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", "", nil, errors.New("storage_unavailable")
	}
	return operation, "", fingerprint, nil
}

func operationFinish(transaction *sql.Tx, actor, operation string, fingerprint []byte, action, objectID, tenant string) error {
	if _, err := transaction.Exec("INSERT INTO console_operations VALUES(?,?,?,?,?,?)", actor, operation, fingerprint, objectID, action, tenant); err != nil {
		return err
	}
	return auditIdentity(transaction, actor, tenant, action, objectID)
}

func scanControlledKey(transaction *sql.Tx, keyID string) (ControlledKey, error) {
	var value ControlledKey
	err := transaction.QueryRow("SELECT k.id,k.name,k.hint,k.enabled,k.created,c.tenant_id,c.application,c.expires,c.revoked,c.revision FROM app_keys k JOIN key_controls c ON c.key_id=k.id WHERE k.id=?", keyID).Scan(&value.ID, &value.Name, &value.Hint, &value.Enabled, &value.Created, &value.Tenant, &value.Application, &value.Expires, &value.Revoked, &value.Revision)
	if err != nil {
		return value, err
	}
	value.Models, err = stringList(transaction, "SELECT alias FROM key_model_grants WHERE key_id=? ORDER BY alias", keyID)
	if err != nil {
		return value, err
	}
	value.Diagnostics, err = stringList(transaction, "SELECT user_id FROM key_diagnostic_members WHERE key_id=? ORDER BY user_id", keyID)
	if err == nil {
		value.Generations, err = queryMaps(transaction, "SELECT id,hint,created,expires,retired FROM key_generations WHERE key_id=? ORDER BY created,id", keyID)
	}
	return value, err
}

func stringList(transaction *sql.Tx, query string, arguments ...any) ([]string, error) {
	rows, err := transaction.Query(query, arguments...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	values := []string{}
	for rows.Next() {
		var value string
		if rows.Scan(&value) != nil {
			return nil, errors.New("storage scan failed")
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// callableChatModels returns the chat aliases a key may call right now: the
// enabled chat models that are both tenant-granted and key-granted. It is the
// set form of the same grant predicate the gateway authorizes with, so the
// console dropdown and the admission decision come from one rule. The speech
// equivalent lives beside the speech authorization rule in speech_policy.go
// (speechCallableModels); each capability owns its own grant projection.
func callableChatModels(transaction *sql.Tx, keyID string) ([]string, error) {
	return stringList(transaction, "SELECT m.alias FROM models m JOIN "+modelGrantJoin+" WHERE k.key_id=? AND m.alias=k.alias AND m.enabled=1 AND m.kind=? ORDER BY m.alias", keyID, endpointChat)
}

// keyAvailabilityState is the single source of a key's usable flag and its
// reason. The order mirrors the gateway's real refusal path: disabled, revoked,
// no live generation, expiry, tenant pause, rotation grace (a not-yet-retired
// previous generation with a future expiry), then active. usable is exactly the
// two statuses the gateway accepts.
func keyAvailabilityState(access keyAccess, generations []map[string]any, tenantActive bool, now time.Time) (bool, string) {
	// Revocation deliberately wins over the disabled flag: revoke clears
	// enabled, but the operator-facing reason must stay "revoked" as before.
	if access.Revoked {
		return false, "revoked"
	}
	if !access.Enabled {
		return false, "disabled"
	}
	if access.LiveGenerations == 0 {
		return false, "no_live_generation"
	}
	if access.Expires != nil {
		if parsed, err := time.Parse(time.RFC3339Nano, *access.Expires); err != nil || !now.Before(parsed) {
			return false, "expired"
		}
	}
	if !tenantActive {
		return false, "tenant_paused"
	}
	for _, generation := range generations {
		if retired, _ := generation["retired"].(int64); retired != 0 {
			continue
		}
		expires, _ := generation["expires"].(string)
		if expires == "" {
			continue
		}
		if parsed, err := time.Parse(time.RFC3339Nano, expires); err == nil && now.Before(parsed) {
			return true, "rotation_grace"
		}
	}
	return true, "active"
}

// fillKeyAvailability sets the derived facts the console renders for a key.
// Usable applies the shared keyAccess lifecycle predicate plus the tenant
// active rule the gateway reports as tenant_paused; ChatModels applies the
// key∧tenant grant rule. Keeping both here means a page cannot drift from the
// gateway's confirmation.
func fillKeyAvailability(transaction *sql.Tx, value *ControlledKey, tenantActive bool, now time.Time) error {
	access, found := loadKeyAccess(transaction, value.ID, now)
	if !found {
		value.Usable, value.Availability = false, "disabled"
	} else {
		value.Usable, value.Availability = keyAvailabilityState(access, value.Generations, tenantActive, now)
	}
	models, err := callableChatModels(transaction, value.ID)
	if err != nil {
		return err
	}
	value.ChatModels = models
	speech, err := speechCallableModels(transaction, value.ID)
	if err != nil {
		return err
	}
	value.SpeechModels = speech
	return nil
}

func keyScope(transaction *sql.Tx, principal Principal, keyID string, write bool) (ControlledKey, string, int) {
	value, err := scanControlledKey(transaction, keyID)
	if err != nil {
		return value, "", 404
	}
	role, err := scopedRole(transaction, principal, value.Tenant)
	if err != nil {
		return value, "", 404
	}
	if write && role != "administrator" {
		return value, role, 403
	}
	if role == "developer" {
		assigned, err := developerAssigned(transaction, keyID, value.Tenant, principal.ID)
		if err != nil || !assigned {
			return value, role, 404
		}
	}
	return value, role, 200
}

// developerAssigned is the single owner of the diagnostic-assignment rule: a
// developer may use a key only when explicitly assigned to it in the tenant.
// Management key scope and the playground gateway entry share this predicate.
func developerAssigned(query identityQuery, keyID, tenantID, userID string) (bool, error) {
	var assigned int
	err := query.QueryRow("SELECT count(*) FROM key_diagnostic_members WHERE key_id=? AND tenant_id=? AND user_id=?", keyID, tenantID, userID).Scan(&assigned)
	return assigned == 1, err
}

func validateKeyInput(transaction *sql.Tx, tenantID string, input KeyInput, now time.Time) bool {
	if !validName(input.Name) || !validName(input.Application) || len(input.Models) > 1000 || len(input.Diagnostics) > 1000 {
		return false
	}
	if input.Expires != nil {
		expires, err := time.Parse(time.RFC3339Nano, *input.Expires)
		if err != nil || input.Enabled && !now.Before(expires) {
			return false
		}
	}
	seen := map[string]bool{}
	for _, alias := range input.Models {
		var count int
		if seen[alias] || transaction.QueryRow("SELECT count(*) FROM tenant_model_grants WHERE tenant_id=? AND alias=?", tenantID, alias).Scan(&count) != nil || count != 1 {
			return false
		}
		seen[alias] = true
	}
	seen = map[string]bool{}
	for _, userID := range input.Diagnostics {
		var count int
		if seen[userID] || transaction.QueryRow("SELECT count(*) FROM memberships m JOIN users u ON u.id=m.user_id WHERE tenant_id=? AND user_id=? AND role='developer' AND u.active=1", tenantID, userID).Scan(&count) != nil || count != 1 {
			return false
		}
		seen[userID] = true
	}
	return true
}

func setKeyGrants(transaction *sql.Tx, keyID, tenantID string, input KeyInput) error {
	if _, err := transaction.Exec("DELETE FROM key_model_grants WHERE key_id=?; DELETE FROM key_diagnostic_members WHERE key_id=?", keyID, keyID); err != nil {
		return err
	}
	for _, alias := range input.Models {
		if _, err := transaction.Exec("INSERT INTO key_model_grants VALUES(?,?)", keyID, alias); err != nil {
			return err
		}
	}
	for _, userID := range input.Diagnostics {
		if _, err := transaction.Exec("INSERT INTO key_diagnostic_members VALUES(?,?,?)", keyID, tenantID, userID); err != nil {
			return err
		}
	}
	return nil
}

func (server *Server) controlledKeys(writer http.ResponseWriter, request *http.Request, transaction *sql.Tx, principal Principal, tenantID string, parts []string) {
	role, err := scopedRole(transaction, principal, tenantID)
	if err != nil {
		failure(writer, 404, "not_found", "")
		return
	}
	if len(parts) == 2 && parts[1] == "limits" {
		key, _, status := keyScope(transaction, principal, parts[0], request.Method != http.MethodGet)
		if status != 200 || key.Tenant != tenantID {
			failure(writer, 404, "not_found", "")
			return
		}
		server.manageLimits(writer, request, transaction, principal, tenantID, role, "key", parts[0])
		return
	}
	if len(parts) == 0 && request.Method == http.MethodGet {
		query := "SELECT key_id FROM key_controls WHERE tenant_id=? ORDER BY key_id"
		arguments := []any{tenantID}
		if role == "developer" {
			query = "SELECT c.key_id FROM key_controls c JOIN key_diagnostic_members d ON d.key_id=c.key_id WHERE c.tenant_id=? AND d.user_id=? ORDER BY c.key_id"
			arguments = append(arguments, principal.ID)
		}
		ids, err := stringList(transaction, query, arguments...)
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		values := []ControlledKey{}
		var tenantActive bool
		if transaction.QueryRow("SELECT active FROM tenants WHERE id=?", tenantID).Scan(&tenantActive) != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		now := server.Store.now()
		for _, id := range ids {
			value, err := scanControlledKey(transaction, id)
			if err != nil {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
			if err = fillKeyAvailability(transaction, &value, tenantActive, now); err != nil {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
			values = append(values, value)
		}
		replyCollection(writer, request, values)
		return
	}
	if role != "administrator" && request.Method != http.MethodGet {
		failure(writer, 403, "forbidden", "")
		return
	}
	if len(parts) == 0 && request.Method == http.MethodPost {
		var input KeyInput
		if jsonInput(writer, request, &input) != nil {
			failure(writer, 400, "invalid_key", "")
			return
		}
		operation, prior, fingerprint, err := operationStart(transaction, principal.ID, request, "key.create", input)
		if err != nil {
			failure(writer, 409, err.Error(), "")
			return
		}
		if prior != "" {
			reply(writer, 200, map[string]any{"id": prior, "already_applied": true, "secret_recoverable": false})
			return
		}
		if !validateKeyInput(transaction, tenantID, input, server.Store.now()) {
			failure(writer, 400, "invalid_key", "")
			return
		}
		var active bool
		if transaction.QueryRow("SELECT active FROM tenants WHERE id=?", tenantID).Scan(&active) != nil || !active {
			failure(writer, 409, "tenant_paused", "")
			return
		}
		keyID, secret := randomSecret(16), "mr_"+randomSecret(32)
		created := server.Store.now().Format(time.RFC3339Nano)
		if _, err := transaction.Exec("INSERT INTO app_keys VALUES(?,?,?,?,?,?); INSERT INTO key_controls VALUES(?,?,?,?,0,1,0); INSERT INTO key_generations VALUES(?,?,?,?,?,NULL,0); INSERT INTO resource_limits VALUES('key',?,NULL,NULL,NULL,NULL,NULL,1,1)", keyID, input.Name, digest(secret), secret[:11], input.Enabled, created, keyID, tenantID, input.Application, input.Expires, randomSecret(16), keyID, digest(secret), secret[:11], created, keyID); err != nil || setKeyGrants(transaction, keyID, tenantID, input) != nil || operationFinish(transaction, principal.ID, operation, fingerprint, "key.create", keyID, tenantID) != nil || transaction.Commit() != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		reply(writer, 201, map[string]any{"id": keyID, "key": secret, "secret_recoverable": false})
		return
	}
	if len(parts) == 0 {
		failure(writer, 405, "method_not_allowed", "")
		return
	}
	keyID := parts[0]
	key, _, status := keyScope(transaction, principal, keyID, request.Method != http.MethodGet)
	if status != 200 || key.Tenant != tenantID {
		failure(writer, 404, "not_found", "")
		return
	}
	if len(parts) == 1 && request.Method == http.MethodGet {
		var tenantActive bool
		if transaction.QueryRow("SELECT active FROM tenants WHERE id=?", tenantID).Scan(&tenantActive) != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		if err := fillKeyAvailability(transaction, &key, tenantActive, server.Store.now()); err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		reply(writer, 200, key)
		return
	}
	if len(parts) == 1 && request.Method == http.MethodPatch {
		var input KeyInput
		if jsonInput(writer, request, &input) != nil {
			failure(writer, 400, "invalid_key", "")
			return
		}
		operation, prior, fingerprint, err := operationStart(transaction, principal.ID, request, "key.update", input)
		if err != nil {
			failure(writer, 409, err.Error(), "")
			return
		}
		if prior != "" {
			reply(writer, 200, map[string]any{"id": prior, "already_applied": true})
			return
		}
		if !validateKeyInput(transaction, tenantID, input, server.Store.now()) {
			failure(writer, 400, "invalid_key", "")
			return
		}
		if input.Revision != key.Revision || key.Revoked {
			failure(writer, 409, "revision_conflict_or_revoked", "")
			return
		}
		var active bool
		if transaction.QueryRow("SELECT active FROM tenants WHERE id=?", tenantID).Scan(&active) != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		if !active && (input.Enabled && !key.Enabled || !subsetStrings(input.Models, key.Models) || expiryExpands(input.Expires, key.Expires)) {
			failure(writer, 409, "tenant_paused", "")
			return
		}
		if _, err := transaction.Exec("UPDATE app_keys SET name=?,enabled=? WHERE id=?; UPDATE key_controls SET application=?,expires=?,revision=revision+1,legacy=0 WHERE key_id=?", input.Name, input.Enabled, keyID, input.Application, input.Expires, keyID); err != nil || setKeyGrants(transaction, keyID, tenantID, input) != nil || operationFinish(transaction, principal.ID, operation, fingerprint, "key.update", keyID, tenantID) != nil || transaction.Commit() != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		reply(writer, 200, map[string]bool{"ok": true})
		return
	}
	if len(parts) != 2 || request.Method != http.MethodPost {
		failure(writer, 404, "not_found", "")
		return
	}
	action := parts[1]
	var input struct {
		Hours    int   `json:"transition_hours"`
		Revision int64 `json:"expected_revision"`
	}
	if jsonInput(writer, request, &input) != nil || input.Hours < 0 || input.Hours > 24 {
		failure(writer, 400, "invalid_request", "")
		return
	}
	operation, prior, fingerprint, err := operationStart(transaction, principal.ID, request, "key."+action, input)
	if err != nil {
		failure(writer, 409, err.Error(), "")
		return
	}
	if prior != "" {
		reply(writer, 200, map[string]any{"id": prior, "already_applied": true, "secret_recoverable": false})
		return
	}
	if input.Revision != key.Revision || key.Revoked {
		failure(writer, 409, "revision_conflict_or_revoked", "")
		return
	}
	secret := ""
	switch action {
	case "revoke":
		_, err = transaction.Exec("UPDATE key_controls SET revoked=1,revision=revision+1 WHERE key_id=?; UPDATE app_keys SET enabled=0 WHERE id=?; UPDATE key_generations SET retired=1 WHERE key_id=?", keyID, keyID, keyID)
	case "retire-previous":
		_, err = transaction.Exec("UPDATE key_generations SET retired=1 WHERE key_id=? AND expires IS NOT NULL; UPDATE key_controls SET revision=revision+1 WHERE key_id=?", keyID, keyID)
	case "rotations":
		var active bool
		if transaction.QueryRow("SELECT active FROM tenants WHERE id=?", tenantID).Scan(&active) != nil || !active {
			failure(writer, 409, "tenant_paused", "")
			return
		}
		now := server.Store.now()
		previous, err := queryMaps(transaction, "SELECT id,expires FROM key_generations WHERE key_id=? AND retired=0 AND expires IS NOT NULL", keyID)
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		for _, generation := range previous {
			expiry, err := time.Parse(time.RFC3339Nano, generation["expires"].(string))
			if err != nil || now.Before(expiry) {
				failure(writer, 409, "transition_already_active", "")
				return
			}
			if _, err := transaction.Exec("UPDATE key_generations SET retired=1 WHERE id=?", generation["id"]); err != nil {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
		}
		secret = "mr_" + randomSecret(32)
		_, err = transaction.Exec("UPDATE key_generations SET expires=?,retired=? WHERE key_id=? AND retired=0 AND expires IS NULL; INSERT INTO key_generations VALUES(?,?,?,?,?,NULL,0); UPDATE app_keys SET digest=?,hint=? WHERE id=?; UPDATE key_controls SET revision=revision+1 WHERE key_id=?", now.Add(time.Duration(input.Hours)*time.Hour).Format(time.RFC3339Nano), input.Hours == 0, keyID, randomSecret(16), keyID, digest(secret), secret[:11], now.Format(time.RFC3339Nano), digest(secret), secret[:11], keyID, keyID)
	default:
		failure(writer, 404, "not_found", "")
		return
	}
	if err != nil || operationFinish(transaction, principal.ID, operation, fingerprint, "key."+action, keyID, tenantID) != nil || transaction.Commit() != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	reply(writer, 200, map[string]any{"id": keyID, "key": secret, "secret_recoverable": false})
}

func subsetStrings(values, existing []string) bool {
	set := map[string]bool{}
	for _, value := range existing {
		set[value] = true
	}
	for _, value := range values {
		if !set[value] {
			return false
		}
	}
	return true
}

func expiryExpands(next, previous *string) bool {
	if previous == nil {
		return false
	}
	if next == nil {
		return true
	}
	nextTime, nextErr := time.Parse(time.RFC3339Nano, *next)
	previousTime, previousErr := time.Parse(time.RFC3339Nano, *previous)
	return nextErr != nil || previousErr != nil || nextTime.After(previousTime)
}

func (server *Server) controlledAppID(request *http.Request) (string, bool) {
	credential := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
	if !strings.HasPrefix(credential, "mr_") || len(credential) != 46 {
		return "", false
	}
	return generationIdentity(server.Store.DB, credential, server.Store.now())
}

type identityQuery interface{ QueryRow(string, ...any) *sql.Row }

// keyAccess is the single snapshot of the key-lifecycle facts that decide
// whether a key may be used right now. Both the public Bearer credential path
// and the console selected-key path read it through loadKeyAccess, so the
// enabled/revoked, app-key expiry and live-generation rules have one owner
// instead of one implementation per gateway entry.
type keyAccess struct {
	Tenant          string
	Enabled         bool
	Revoked         bool
	Expires         *string
	LiveGenerations int
}

func loadKeyAccess(query identityQuery, keyID string, now time.Time) (keyAccess, bool) {
	var access keyAccess
	err := query.QueryRow(
		"SELECT c.tenant_id,k.enabled,c.revoked,c.expires,(SELECT count(*) FROM key_generations g WHERE g.key_id=c.key_id AND g.retired=0 AND (g.expires IS NULL OR julianday(g.expires)>julianday(?))) FROM key_controls c JOIN app_keys k ON k.id=c.key_id WHERE c.key_id=?",
		now.Format(time.RFC3339Nano), keyID,
	).Scan(&access.Tenant, &access.Enabled, &access.Revoked, &access.Expires, &access.LiveGenerations)
	if err != nil {
		return access, false
	}
	return access, true
}

// usable applies the shared key-lifecycle predicate. generationExpiry is the
// matched generation's own expiry for a credential-derived identity, or nil
// when the caller only knows the key ID. A key with no live generation is never
// usable, which keeps rotation and retirement semantics in this one place.
func (access keyAccess) usable(now time.Time, generationExpiry *string) bool {
	if !access.Enabled || access.Revoked || access.LiveGenerations == 0 {
		return false
	}
	for _, expiry := range []*string{generationExpiry, access.Expires} {
		if expiry == nil {
			continue
		}
		parsed, err := time.Parse(time.RFC3339Nano, *expiry)
		if err != nil || !now.Before(parsed) {
			return false
		}
	}
	return true
}

func generationIdentity(query identityQuery, credential string, now time.Time) (string, bool) {
	var keyID string
	var generationExpiry *string
	// Resolve the credential to its live generation; every usability decision
	// (enabled, revoked, key/generation expiry, remaining generations) belongs
	// to keyAccess so the credential and selected-key paths cannot drift.
	err := query.QueryRow("SELECT k.id,g.expires FROM key_generations g JOIN app_keys k ON k.id=g.key_id WHERE g.digest=? AND g.retired=0", digest(credential)).Scan(&keyID, &generationExpiry)
	if err != nil {
		return "", false
	}
	access, found := loadKeyAccess(query, keyID, now)
	if !found {
		return keyID, false
	}
	return keyID, access.usable(now, generationExpiry)
}

func (store *Store) authorizeModel(keyID, alias string) (bool, string) {
	var active bool
	var allowed int
	err := store.DB.QueryRow("SELECT t.active,(SELECT count(*) FROM "+modelGrantJoin+" WHERE k.key_id=c.key_id AND k.alias=?) FROM key_controls c JOIN tenants t ON t.id=c.tenant_id WHERE c.key_id=?", alias, keyID).Scan(&active, &allowed)
	if err != nil {
		return false, "storage_unavailable"
	}
	if !active {
		return false, "tenant_paused"
	}
	if allowed != 1 {
		return false, "model_forbidden"
	}
	return true, ""
}
