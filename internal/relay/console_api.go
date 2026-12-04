package relay

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (server *Server) consoleAPI(writer http.ResponseWriter, request *http.Request, current session) bool {
	path := strings.TrimPrefix(request.URL.Path, "/admin/api/")
	workspace := strings.HasPrefix(path, "workspace/")
	path = strings.TrimPrefix(path, "workspace/")
	parts := strings.Split(path, "/")
	if parts[0] == "requests" && !workspace && request.URL.Query().Get("tenant") == "" {
		return false
	}
	known := (workspace && parts[0] == "overview") || parts[0] == "catalog" || parts[0] == "usage" || parts[0] == "audit" || parts[0] == "requests" || parts[0] == "bills" || parts[0] == "operations" || (parts[0] == "model-favorites" && len(parts) <= 2) || (parts[0] == "models" && len(parts) == 3 && (parts[2] == "prices" || parts[2] == "bounds" || parts[2] == "tenant-grants" || parts[2] == "speech-async" || parts[2] == "speech-clone" || parts[2] == "speech-design")) || (parts[0] == "tenants" && len(parts) >= 3 && (parts[2] == "keys" || parts[2] == "limits" || parts[2] == "bills"))
	if !known {
		return false
	}
	principal, err := server.Store.principal(current.UserID)
	if err != nil {
		failure(writer, 401, "unauthorized", "")
		return true
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if !server.advanceClock(writer) {
		return true
	}
	transaction, err := server.Store.DB.BeginTx(request.Context(), nil)
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return true
	}
	defer transaction.Rollback()
	switch parts[0] {
	case "overview":
		server.consoleOverview(writer, request, transaction, principal)
	case "operations":
		if len(parts) != 2 || request.Method != http.MethodGet {
			failure(writer, 404, "not_found", "")
			return true
		}
		var objectID, action, tenantID string
		if transaction.QueryRow("SELECT object_id,action,tenant_id FROM console_operations WHERE actor=? AND operation=?", principal.ID, parts[1]).Scan(&objectID, &action, &tenantID) != nil {
			failure(writer, 404, "not_found", "")
			return true
		}
		if tenantID != "" {
			if _, err := scopedRole(transaction, principal, tenantID); err != nil {
				failure(writer, 404, "not_found", "")
				return true
			}
		} else if !principal.Platform {
			failure(writer, 403, "forbidden", "")
			return true
		}
		reply(writer, 200, map[string]any{"object_id": objectID, "action": action, "secret_recoverable": false})
	case "tenants":
		tenantID := parts[1]
		role, err := scopedRole(transaction, principal, tenantID)
		if err != nil {
			failure(writer, 404, "not_found", "")
			return true
		}
		switch parts[2] {
		case "keys":
			server.controlledKeys(writer, request, transaction, principal, tenantID, parts[3:])
		case "limits":
			server.manageLimits(writer, request, transaction, principal, tenantID, role, "tenant", tenantID)
		case "bills":
			server.tenantBills(writer, request, transaction, principal, tenantID, role)
		}
	case "models":
		server.manageModelFinance(writer, request, transaction, principal, parts[1], parts[2])
	case "catalog":
		server.catalog(writer, request, transaction, principal)
	case "model-favorites":
		server.modelFavorites(writer, request, transaction, principal, parts)
	case "bills":
		server.manageBill(writer, request, transaction, principal, parts[1:])
	case "requests", "usage", "audit":
		server.consoleReports(writer, request, transaction, principal, parts)
	}
	return true
}

func (server *Server) manageLimits(writer http.ResponseWriter, request *http.Request, transaction *sql.Tx, principal Principal, tenantID, role, ownerType, ownerID string) {
	if role == "developer" && ownerType == "tenant" {
		failure(writer, 403, "assigned_key_scope_required", "")
		return
	}
	if request.Method == http.MethodGet {
		limits, err := limitsFor(transaction, ownerType, ownerID)
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		now := admissionClock(transaction, server.Store.now())
		usage, err := usageFor(transaction, ownerType, ownerID, now.Format("2006-01"), now.Format("2006-01-02T15:04"))
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		var budgetRemaining *string
		if limits.Budget != nil {
			remaining := strconv.FormatInt(*limits.Budget-usage.Fee-usage.Reserved, 10)
			budgetRemaining = &remaining
		}
		var platform *ResourceLimits
		if ownerType == "tenant" {
			var cap ResourceLimits
			err := transaction.QueryRow("SELECT calls,rpm,tpm,concurrency,budget,hard,revision FROM platform_limits WHERE tenant_id=?", tenantID).Scan(&cap.Calls, &cap.RPM, &cap.TPM, &cap.Concurrency, &cap.Budget, &cap.Hard, &cap.Revision)
			if err != nil && err != sql.ErrNoRows {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
			if err == nil {
				platform = &cap
			}
		}
		reply(writer, 200, map[string]any{"limits": limits, "usage": usage, "period": now.Format("2006-01"), "currency": "USD", "unknown_carry": true, "budget_remaining_micro_usd": budgetRemaining, "soft_budget_exceeded": limits.Budget != nil && !limits.Hard && usage.Fee+usage.Reserved >= *limits.Budget, "platform_limits": platform})
		return
	}
	if request.Method != http.MethodPut || role != "administrator" {
		failure(writer, 403, "forbidden", "")
		return
	}
	var input ResourceLimits
	if jsonInput(writer, request, &input) != nil {
		failure(writer, 400, "invalid_request", "")
		return
	}
	for _, limit := range []*int64{input.Calls, input.RPM, input.TPM, input.Concurrency, input.Budget} {
		if limit != nil && (*limit < 0 || *limit > 1000000000000) {
			failure(writer, 400, "invalid_limit", "")
			return
		}
	}
	previous, err := limitsFor(transaction, ownerType, ownerID)
	if err != nil || previous.Revision != input.Revision {
		failure(writer, 409, "revision_conflict", "")
		return
	}
	if !principal.Platform && ownerType == "tenant" {
		var cap ResourceLimits
		err := transaction.QueryRow("SELECT calls,rpm,tpm,concurrency,budget,hard,revision FROM platform_limits WHERE tenant_id=?", tenantID).Scan(&cap.Calls, &cap.RPM, &cap.TPM, &cap.Concurrency, &cap.Budget, &cap.Hard, &cap.Revision)
		if err != nil && err != sql.ErrNoRows {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		for index, requested := range []*int64{input.Calls, input.RPM, input.TPM, input.Concurrency, input.Budget} {
			upper := []*int64{cap.Calls, cap.RPM, cap.TPM, cap.Concurrency, cap.Budget}[index]
			if upper != nil && (requested == nil || *requested > *upper) {
				failure(writer, 403, "platform_limit_exceeded", "")
				return
			}
		}
		if cap.Budget != nil && cap.Hard && !input.Hard {
			failure(writer, 403, "platform_limit_exceeded", "")
			return
		}
	}
	if principal.Platform && ownerType == "tenant" {
		if _, err := transaction.Exec("INSERT INTO platform_limits VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(tenant_id) DO UPDATE SET calls=excluded.calls,rpm=excluded.rpm,tpm=excluded.tpm,concurrency=excluded.concurrency,budget=excluded.budget,hard=excluded.hard,revision=excluded.revision", tenantID, input.Calls, input.RPM, input.TPM, input.Concurrency, input.Budget, input.Hard, previous.Revision+1); err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
	}
	if _, err := transaction.Exec("INSERT INTO resource_limits VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(owner_type,owner_id) DO UPDATE SET calls=excluded.calls,rpm=excluded.rpm,tpm=excluded.tpm,concurrency=excluded.concurrency,budget=excluded.budget,hard=excluded.hard,revision=excluded.revision", ownerType, ownerID, input.Calls, input.RPM, input.TPM, input.Concurrency, input.Budget, input.Hard, previous.Revision+1); err != nil || auditIdentity(transaction, principal.ID, tenantID, "limits.update", ownerID) != nil || transaction.Commit() != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	reply(writer, 200, map[string]bool{"ok": true})
}

func (server *Server) manageModelFinance(writer http.ResponseWriter, request *http.Request, transaction *sql.Tx, principal Principal, alias, resource string) {
	if !principal.Platform {
		failure(writer, 403, "forbidden", "")
		return
	}
	var count int
	if transaction.QueryRow("SELECT count(*) FROM models WHERE alias=?", alias).Scan(&count) != nil || count != 1 {
		failure(writer, 404, "not_found", "")
		return
	}
	if resource == "speech-async" {
		server.speechAsyncModelConfig(writer, request, transaction, principal, alias)
		return
	}
	if resource == "speech-clone" {
		server.speechCloneModelConfig(writer, request, transaction, principal, alias)
		return
	}
	if resource == "speech-design" {
		server.speechDesignModelConfig(writer, request, transaction, principal, alias)
		return
	}
	if resource == "tenant-grants" {
		if request.Method == http.MethodGet {
			values, err := stringList(transaction, "SELECT tenant_id FROM tenant_model_grants WHERE alias=? ORDER BY tenant_id", alias)
			if err != nil {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
			replyCollection(writer, request, values)
			return
		}
		var input struct {
			Tenants []string `json:"tenants"`
		}
		if request.Method != http.MethodPut || jsonInput(writer, request, &input) != nil || len(input.Tenants) > 1000 {
			failure(writer, 400, "invalid_grants", "")
			return
		}
		seen := map[string]bool{}
		for _, tenant := range input.Tenants {
			var active bool
			if seen[tenant] || transaction.QueryRow("SELECT active FROM tenants WHERE id=?", tenant).Scan(&active) != nil || !active {
				failure(writer, 400, "invalid_grants", "")
				return
			}
			seen[tenant] = true
		}
		if _, err := transaction.Exec("DELETE FROM tenant_model_grants WHERE alias=?", alias); err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		for _, tenant := range input.Tenants {
			if _, err := transaction.Exec("INSERT INTO tenant_model_grants VALUES(?,?)", tenant, alias); err != nil {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
		}
		if auditIdentity(transaction, principal.ID, "", "model.grants", alias) != nil || transaction.Commit() != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		reply(writer, 200, map[string]bool{"ok": true})
		return
	}
	if resource == "bounds" {
		if request.Method == http.MethodGet {
			values, err := queryMaps(transaction, "SELECT b.upstream_id,b.max_input,b.max_output,b.evidence,b.upstream_execution,b.candidate_execution,(b.upstream_execution=u.execution_revision AND b.candidate_execution=c.execution_revision) AS applicable FROM model_bounds b JOIN upstream u ON u.id=b.upstream_id JOIN route_candidates c ON c.alias=b.alias AND c.upstream_id=b.upstream_id WHERE b.alias=? ORDER BY b.upstream_id", alias)
			if err != nil {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
			replyCollection(writer, request, values, map[string]any{"evidence_kind": "operator_declared_not_supplier_validation"})
			return
		}
		var input struct {
			Upstream int64  `json:"upstream_id"`
			Input    int64  `json:"max_input"`
			Output   int64  `json:"max_output"`
			Evidence string `json:"evidence"`
		}
		if request.Method != http.MethodPut || jsonInput(writer, request, &input) != nil || input.Input <= 0 || input.Output <= 0 || input.Input > 1000000000 || input.Output > 1000000000 || !validName(input.Evidence) {
			failure(writer, 400, "invalid_bound", "")
			return
		}
		var sourceExecution, candidateExecution int64
		if transaction.QueryRow("SELECT u.execution_revision,c.execution_revision FROM route_candidates c JOIN upstream u ON u.id=c.upstream_id WHERE c.alias=? AND c.upstream_id=?", alias, input.Upstream).Scan(&sourceExecution, &candidateExecution) != nil {
			failure(writer, 400, "route_candidate_required", "")
			return
		}
		if _, err := transaction.Exec("INSERT INTO model_bounds VALUES(?,?,?,?,?,?,?) ON CONFLICT(alias,upstream_id) DO UPDATE SET max_input=excluded.max_input,max_output=excluded.max_output,evidence=excluded.evidence,upstream_execution=excluded.upstream_execution,candidate_execution=excluded.candidate_execution", alias, input.Upstream, input.Input, input.Output, input.Evidence, sourceExecution, candidateExecution); err != nil || auditIdentity(transaction, principal.ID, "", "model.bound", alias) != nil || transaction.Commit() != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		reply(writer, 200, map[string]bool{"ok": true})
		return
	}
	if request.Method == http.MethodGet {
		var kind string
		if transaction.QueryRow("SELECT kind FROM models WHERE alias=?", alias).Scan(&kind) != nil {
			failure(writer, 404, "not_found", "")
			return
		}
		rows, err := transaction.Query("SELECT id,upstream_id,effective,cost_input,cost_output,tenant_input,tenant_output,cost_characters,tenant_characters FROM prices WHERE alias=? ORDER BY effective DESC,id DESC", alias)
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		defer rows.Close()
		values := []map[string]any{}
		for rows.Next() {
			var price PriceSnapshot
			var effective string
			var costCharacters, feeCharacters sql.NullInt64
			if rows.Scan(&price.ID, &price.Upstream, &effective, &price.CostIn, &price.CostOut, &price.FeeIn, &price.FeeOut, &costCharacters, &feeCharacters) != nil {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
			unit := kindRateUnit(kind)
			var costRate, feeRate *int64
			if costCharacters.Valid {
				costRate = &costCharacters.Int64
			}
			if feeCharacters.Valid {
				feeRate = &feeCharacters.Int64
			}
			price = speechPriceRowView(kind, price, costRate, feeRate)
			values = append(values, map[string]any{"price": price, "effective_at": effective, "currency": "USD", "unit": unit})
		}
		if rows.Err() != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		replyCollection(writer, request, values)
		return
	}
	var input struct {
		Effective string          `json:"effective_at"`
		Prices    []PriceSnapshot `json:"prices"`
	}
	if request.Method != http.MethodPost || jsonInput(writer, request, &input) != nil || len(input.Prices) == 0 || len(input.Prices) > 100 {
		failure(writer, 400, "invalid_prices", "")
		return
	}
	effectiveText := input.Effective
	if effectiveText == "" {
		effectiveText = server.Store.now().Format(time.RFC3339Nano)
	}
	effective, err := time.Parse(time.RFC3339Nano, effectiveText)
	if err != nil {
		failure(writer, 400, "invalid_effective_at", "")
		return
	}
	operation, prior, fingerprint, err := operationStart(transaction, principal.ID, request, "price.publish", input)
	if err != nil {
		failure(writer, 409, err.Error(), "")
		return
	}
	if prior != "" {
		reply(writer, 200, map[string]any{"id": prior, "already_applied": true})
		return
	}
	if effective.Before(server.Store.now().Add(-time.Minute)) {
		failure(writer, 400, "invalid_effective_at", "")
		return
	}
	seen := map[int64]bool{}
	var candidates int
	if transaction.QueryRow("SELECT count(*) FROM route_candidates WHERE alias=?", alias).Scan(&candidates) != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	if candidates != len(input.Prices) {
		failure(writer, 400, "all_candidate_prices_required", "")
		return
	}
	var kind string
	if transaction.QueryRow("SELECT kind FROM models WHERE alias=?", alias).Scan(&kind) != nil {
		failure(writer, 404, "not_found", "")
		return
	}
	for _, price := range input.Prices {
		if seen[price.Upstream] {
			failure(writer, 400, "duplicate_price", "")
			return
		}
		seen[price.Upstream] = true
		if kind == endpointSpeech {
			// The speech row-shape/rate rule is owned by speech_policy.go; the
			// handler only maps the returned public code to a 400 response.
			if code := speechPricePublishError(price, input.Prices[0]); code != "" {
				failure(writer, 400, code, "")
				return
			}
		} else {
			if price.CostCharacters != nil || price.FeeCharacters != nil {
				failure(writer, 400, "invalid_prices", "")
				return
			}
			if price.FeeIn != input.Prices[0].FeeIn || price.FeeOut != input.Prices[0].FeeOut {
				failure(writer, 400, "tenant_rates_must_match", "")
				return
			}
			for _, rate := range []int64{price.CostIn, price.CostOut, price.FeeIn, price.FeeOut} {
				if rate < 0 || rate > 1000000000000 {
					failure(writer, 400, "invalid_rate", "")
					return
				}
			}
		}
		price.ID = randomSecret(16)
		var sourceExecution, candidateExecution int64
		if transaction.QueryRow("SELECT u.execution_revision,c.execution_revision FROM route_candidates c JOIN upstream u ON u.id=c.upstream_id WHERE c.alias=? AND c.upstream_id=?", alias, price.Upstream).Scan(&sourceExecution, &candidateExecution) != nil {
			failure(writer, 400, "route_candidate_required", "")
			return
		}
		var costCharacters, feeCharacters any
		if price.CostCharacters != nil {
			costCharacters = *price.CostCharacters
		}
		if price.FeeCharacters != nil {
			feeCharacters = *price.FeeCharacters
		}
		if _, err := transaction.Exec("INSERT INTO prices(id,alias,upstream_id,effective,cost_input,cost_output,tenant_input,tenant_output,upstream_execution,candidate_execution,cost_characters,tenant_characters) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)", price.ID, alias, price.Upstream, effective.UTC().Format(time.RFC3339Nano), price.CostIn, price.CostOut, price.FeeIn, price.FeeOut, sourceExecution, candidateExecution, costCharacters, feeCharacters); err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
	}
	unit := kindRateUnit(kind)
	if operationFinish(transaction, principal.ID, operation, fingerprint, "price.publish", alias, "") != nil || transaction.Commit() != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	reply(writer, 201, map[string]any{"id": alias, "currency": "USD", "unit": unit})
}

func (server *Server) catalog(writer http.ResponseWriter, request *http.Request, transaction *sql.Tx, principal Principal) {
	if request.Method != http.MethodGet {
		failure(writer, 405, "method_not_allowed", "")
		return
	}
	ids, ok := catalogAliases(writer, request, transaction, principal)
	if !ok {
		return
	}
	values := []map[string]any{}
	tenantID := request.URL.Query().Get("tenant")
	for _, alias := range ids {
		var enabled bool
		var revision int64
		var strategy string
		var kind string
		if transaction.QueryRow("SELECT m.enabled,m.revision,coalesce(p.strategy,'weighted'),m.kind FROM models m LEFT JOIN model_route_policies p ON p.alias=m.alias WHERE m.alias=?", alias).Scan(&enabled, &revision, &strategy, &kind) != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		var tenantInput, tenantOutput, tenantCharacters *int64
		var effective *string
		err := transaction.QueryRow("SELECT p.tenant_input,p.tenant_output,p.tenant_characters,p.effective FROM prices p JOIN upstream u ON u.id=p.upstream_id JOIN route_candidates c ON c.alias=p.alias AND c.upstream_id=p.upstream_id WHERE p.alias=? AND p.upstream_execution=u.execution_revision AND p.candidate_execution=c.execution_revision AND julianday(p.effective)<=julianday(?) ORDER BY julianday(p.effective) DESC,p.id DESC LIMIT 1", alias, server.Store.now().Format(time.RFC3339Nano)).Scan(&tenantInput, &tenantOutput, &tenantCharacters, &effective)
		if err != nil && err != sql.ErrNoRows {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		summary, err := modelSummary(transaction, principal, tenantID, alias, server.Store.now())
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		// Video models project the provider their usable candidates agree on;
		// a mixed, misconfigured or empty route projects the empty provider so
		// the console cannot offer it (AC-1.3/1.4). Chat/embeddings/speech
		// carry no provider and are unaffected.
		provider := ""
		if kind == endpointVideo && server.Store.Schema >= videoProviderSchemaLevel {
			candidates, candidatesErr := videoUsableCandidates(transaction, alias)
			if candidatesErr == nil {
				provider = videoCatalogProviderOf(candidates)
			}
		}
		// Capability metadata follows the kind and provider; the per-kind table
		// itself is the policy module's contract (video_policy.go), not a
		// projection decision (architecture review round 2:
		// business_rule_ownership).
		protocol, stream, rateUnit := kindCapabilities(kind, provider)
		// The per-kind rate group is a capability rule, not a projection
		// decision: video_policy.go's shared table owns which group applies.
		tenantInput, tenantOutput, tenantCharacters = kindTenantRateProjection(kind, tenantInput, tenantOutput, tenantCharacters)
		// Background long-text speech follows the async capability's own
		// projection: speech_async_store.go owns the read, speech_async_policy.go
		// owns "offered only when enabled and a counted limit is stored", and the
		// catalog only transports the result (architecture review:
		// state_ownership).
		asyncEnabled, asyncLimit := false, any(nil)
		if kind == endpointSpeech && server.Store.Schema >= speechAsyncSchemaLevel {
			var projectionErr error
			asyncEnabled, asyncLimit, projectionErr = speechAsyncCatalogProjection(transaction, alias)
			if projectionErr != nil {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
		}
		cloneEnabled := false
		if kind == endpointSpeech && server.Store.Schema >= speechCloneSchemaLevel {
			var projectionErr error
			cloneEnabled, projectionErr = speechCloneCatalogOffer(transaction, alias)
			if projectionErr != nil {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
		}
		designEnabled := false
		if kind == endpointSpeech && server.Store.Schema >= speechDesignSchemaLevel {
			var projectionErr error
			designEnabled, projectionErr = speechDesignCatalogOffer(transaction, alias)
			if projectionErr != nil {
				failure(writer, 503, "storage_unavailable", "")
				return
			}
		}
		values = append(values, map[string]any{"alias": alias, "kind": kind, "provider": provider, "enabled": enabled, "revision": revision, "routing_strategy": strategy, "tenant_input_rate": tenantInput, "tenant_output_rate": tenantOutput, "tenant_character_rate": tenantCharacters, "effective_at": effective, "currency": "USD", "unit": rateUnit, "protocol": protocol, "stream": stream, "async_speech_enabled": asyncEnabled, "async_speech_character_limit": asyncLimit, "speech_clone_enabled": cloneEnabled, "speech_design_enabled": designEnabled, "summary": summary})
	}
	replyCollection(writer, request, values)
}

// catalogAliases applies the catalog visibility contract exactly once for both
// the catalog and the per-user favorites view: tenant scoping, grant
// intersection and the platform-only include_ungranted switch.
func catalogAliases(writer http.ResponseWriter, request *http.Request, transaction *sql.Tx, principal Principal) ([]string, bool) {
	tenantID := request.URL.Query().Get("tenant")
	if tenantID == "" && !principal.Platform {
		failure(writer, 400, "tenant_required", "")
		return nil, false
	}
	if tenantID != "" {
		if _, err := scopedRole(transaction, principal, tenantID); err != nil {
			failure(writer, 404, "not_found", "")
			return nil, false
		}
	}
	query := "SELECT alias FROM models ORDER BY alias"
	args := []any{}
	includeUngrant := request.URL.Query().Get("include_ungranted") == "true"
	if includeUngrant && !principal.Platform {
		failure(writer, 403, "forbidden", "")
		return nil, false
	}
	if tenantID != "" && !includeUngrant {
		query = "SELECT m.alias FROM models m JOIN tenant_model_grants g ON g.alias=m.alias WHERE g.tenant_id=? ORDER BY m.alias"
		args = append(args, tenantID)
	}
	ids, err := stringList(transaction, query, args...)
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return nil, false
	}
	return ids, true
}

func (server *Server) modelFavorites(writer http.ResponseWriter, request *http.Request, transaction *sql.Tx, principal Principal, parts []string) {
	if len(parts) == 1 || parts[1] == "" {
		if request.Method != http.MethodGet {
			failure(writer, 405, "method_not_allowed", "")
			return
		}
		visible, ok := catalogAliases(writer, request, transaction, principal)
		if !ok {
			return
		}
		allowed := map[string]bool{}
		for _, alias := range visible {
			allowed[alias] = true
		}
		favorites, err := stringList(transaction, "SELECT alias FROM model_favorites WHERE user_id=? ORDER BY alias", principal.ID)
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		values := []string{}
		for _, alias := range favorites {
			if allowed[alias] {
				values = append(values, alias)
			}
		}
		replyCollection(writer, request, values)
		return
	}
	if len(parts) != 2 || !validAlias(parts[1]) || (request.Method != http.MethodPut && request.Method != http.MethodDelete) {
		failure(writer, 404, "not_found", "")
		return
	}
	alias := parts[1]
	if request.Method == http.MethodDelete {
		if _, err := transaction.Exec("DELETE FROM model_favorites WHERE user_id=? AND alias=?", principal.ID, alias); err != nil || transaction.Commit() != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		reply(writer, 200, map[string]any{"alias": alias, "favorite": false})
		return
	}
	visible, ok := catalogAliases(writer, request, transaction, principal)
	if !ok {
		return
	}
	allowed := false
	for _, value := range visible {
		allowed = allowed || value == alias
	}
	if !allowed {
		failure(writer, 404, "not_found", "")
		return
	}
	result, err := transaction.Exec("INSERT OR IGNORE INTO model_favorites VALUES(?,?)", principal.ID, alias)
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	inserted, err := result.RowsAffected()
	if err != nil || transaction.Commit() != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	reply(writer, 200, map[string]any{"alias": alias, "favorite": true, "already_present": inserted == 0})
}

func marshalSafe(value any) json.RawMessage { data, _ := json.Marshal(value); return data }
