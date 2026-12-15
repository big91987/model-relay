package relay

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// exportRowCountHeader carries the number of CSV data rows in the call-detail
// export response. It is part of the documented response contract in
// docs/engineering/console-architecture.md; billing exports do not set it.
const exportRowCountHeader = "X-Export-Rows"

func (server *Server) consoleReports(writer http.ResponseWriter, request *http.Request, transaction *sql.Tx, principal Principal, parts []string) {
	if len(parts) == 3 && parts[0] == "requests" && parts[2] == "legacy-reconciliations" && request.Method == http.MethodPost {
		server.reconcileLegacy(writer, request, transaction, principal, parts[1])
		return
	}
	if len(parts) == 4 && parts[0] == "requests" && parts[2] == "reconciliations" && request.Method == http.MethodPost {
		server.reconcileUsage(writer, request, transaction, principal, parts[1], parts[3])
		return
	}
	if request.Method != http.MethodGet {
		failure(writer, 405, "method_not_allowed", "")
		return
	}
	tenantID := request.URL.Query().Get("tenant")
	visibility, status := resolveReportVisibility(transaction, principal, tenantID)
	if status != 200 {
		failure(writer, status, "scope_unavailable", "")
		return
	}
	if parts[0] == "audit" {
		if tenantID != "" {
			role, _ := scopedRole(transaction, principal, tenantID)
			if role != "administrator" {
				failure(writer, 403, "forbidden", "")
				return
			}
		}
		query := "SELECT id,time,actor,tenant_id,action,object_id FROM console_audit"
		arguments := []any{}
		if tenantID != "" {
			query += " WHERE tenant_id=?"
			arguments = append(arguments, tenantID)
		}
		query += " ORDER BY time DESC,id DESC LIMIT 100"
		values, err := queryMaps(transaction, query, arguments...)
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		reply(writer, 200, map[string]any{"items": values, "page_size": 100, "more_requires_filter": len(values) == 100})
		return
	}
	// Filter values are operator-pasted text: surrounding whitespace must not
	// turn an exact query into a silent zero-row result. A value that trims to
	// empty means "filter not filled in". The detail route below keeps its raw
	// path segment because the UI passes back server-issued identifiers. The
	// same typed values feed both the adapter's list predicate and the ledger
	// export scope, so the two cannot drift.
	modelFilter := strings.TrimSpace(request.URL.Query().Get("model"))
	keyFilter := strings.TrimSpace(request.URL.Query().Get("key"))
	stateFilter := strings.TrimSpace(request.URL.Query().Get("state"))
	requestIDFilter := strings.TrimSpace(request.URL.Query().Get("request_id"))
	fromFilter := strings.TrimSpace(request.URL.Query().Get("from"))
	toFilter := strings.TrimSpace(request.URL.Query().Get("to"))
	for _, value := range []string{fromFilter, toFilter} {
		if value != "" {
			if _, err := time.Parse(time.RFC3339Nano, value); err != nil {
				failure(writer, 400, "invalid_time_filter", "")
				return
			}
		}
	}
	// The adapter maps the request into the ledger capability's explicit scope
	// once; the same predicate then feeds the list/detail routes, the usage
	// groups and the usage totals, so a filter can never apply to one and not
	// the other.
	scope := requestLedgerExportScope{
		reportVisibility: visibility,
		Model:            modelFilter,
		KeyID:            keyFilter,
		State:            stateFilter,
		RequestID:        requestIDFilter,
		From:             fromFilter,
		To:               toFilter,
	}
	where, args := scope.predicate()
	base := " FROM requests r LEFT JOIN key_controls c ON c.key_id=r.key_id LEFT JOIN admissions a ON a.request_id=r.id WHERE " + where
	if len(parts) == 2 && parts[1] != "export" && parts[0] == "requests" {
		base += " AND r.id=?"
		args = append(args, parts[1])
		values, err := queryMaps(transaction, "SELECT r.id,r.time,r.key_id,c.tenant_id,r.alias,r.model,r.state,r.error_code,r.stream,r.upstream_status,r.duration_ms,r.prompt_tokens,r.completion_tokens,r.total_tokens,a.period,a.pending,a.tokens_reserved,a.fee_reserved,a.revision,(SELECT count(*) FROM legacy_pending l WHERE l.request_id=r.id AND l.resolved=0) AS legacy_pending"+base, args...)
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		if len(values) != 1 {
			failure(writer, 404, "not_found", "")
			return
		}
		attempts, err := queryMaps(transaction, "SELECT a.ordinal,a.upstream_id,a.upstream_name,a.remote_model,a.started_at,a.finished_at,a.state,a.error_code,a.upstream_status,a.prompt_tokens,a.completion_tokens,a.total_tokens,d.possible AS dispatch_possible FROM request_attempts a LEFT JOIN attempt_dispatches d ON d.request_id=a.request_id AND d.ordinal=a.ordinal WHERE a.request_id=? ORDER BY a.ordinal", parts[1])
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		prices, err := queryMaps(transaction, "SELECT upstream_id,price_id,cost_input,cost_output,tenant_input,tenant_output,max_input,max_output,cost_characters,tenant_characters FROM request_prices WHERE request_id=? ORDER BY upstream_id", parts[1])
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		entries, err := queryMaps(transaction, "SELECT ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters FROM charge_entries WHERE request_id=? ORDER BY ordinal,revision", parts[1])
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		decisions, observations, routingErr := readRoutingEvidence(transaction, parts[1])
		if routingErr != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		values[0]["routing_decisions"] = decisions
		values[0]["latency_observations"] = observations
		values[0]["attempts"], values[0]["price_snapshots"], values[0]["charge_entries"] = attempts, prices, entries
		if err := addConfirmedTokens(transaction, values); err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		if err := enrichSpeechRows(transaction, values, server.Store.now()); err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		history, err := queryMaps(transaction, "SELECT upstream_id,price_reference,cost_input,cost_output,tenant_input,tenant_output,reason,evidence FROM historical_price_evidence WHERE request_id=? ORDER BY upstream_id", parts[1])
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		values[0]["historical_price_evidence"] = history
		reply(writer, 200, values[0])
		return
	}
	if parts[0] == "usage" && len(parts) == 1 {
		// group_by selects only the presentation dimension of the same applied
		// ledger scope; the default model dimension keeps the existing response
		// shape. An unknown value is rejected before any read so a typo cannot
		// silently fall back to a different dimension.
		groupBy := usageGroupModel
		if raw := strings.TrimSpace(request.URL.Query().Get("group_by")); raw != "" {
			if raw != usageGroupModel && raw != usageGroupKey {
				failure(writer, 400, "invalid_group_by", "")
				return
			}
			groupBy = raw
		}
		// The relay capability owns both reads: the identity groups and the
		// scope-wide totals come from one call, one predicate and one
		// transaction snapshot. The adapter only serializes the result, so page,
		// page_size and the table's client search can never narrow the totals.
		report, err := requestLedgerUsage(transaction, scope, groupBy, server.Store.now())
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		payload := map[string]any{
			"group_by":            groupBy,
			"items":               report.Items,
			"totals":              report.Totals.response(),
			"applied_time":        map[string]any{"from": fromFilter, "to": toFilter},
			"currency":            "USD",
			"unknown_is_not_zero": true,
		}
		if groupBy == usageGroupKey {
			// The unknown Key attribution group is always reported, even at
			// zero, so the page can explain requests without a Key ID
			// independently of the 25-row table paging.
			payload["unknown_key"] = report.Unknown.response()
		} else {
			// The unknown identity group is always reported, even at zero, so
			// the page can explain requests whose model could not be
			// determined independently of the 25-row table paging.
			payload["unknown_identity"] = report.Unknown.response()
		}
		reply(writer, 200, payload)
		return
	}
	page, size := 1, 25
	if value := request.URL.Query().Get("page"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 100000 {
			failure(writer, 400, "invalid_page", "")
			return
		}
		page = parsed
	}
	if value := request.URL.Query().Get("page_size"); value != "" {
		parsed, err := strconv.Atoi(value)
		if err != nil || parsed < 1 || parsed > 100 {
			failure(writer, 400, "invalid_page_size", "")
			return
		}
		size = parsed
	}
	export := len(parts) == 2 && parts[1] == "export"
	if export {
		// "export" always means every row in the current filter, independent of
		// page/page_size. The adapter maps the request into the ledger
		// capability's explicit scope; ledger_export.go owns the projection,
		// predicate and fee status. The handler only serializes.
		result, err := requestLedgerExport(transaction, scope)
		if err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		if result.Total > requestLedgerExportLimit {
			failure(writer, 413, "export_requires_narrower_filter", "")
			return
		}
		if err := enrichSpeechRows(transaction, result.Rows, server.Store.now()); err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
		writer.Header().Set(exportRowCountHeader, strconv.Itoa(len(result.Rows)))
		// Request, key and tenant ids are server-issued base64url values: finance
		// matches them byte-for-byte against the page, so their leading '-' stays
		// literal. Only this detail export opts out of formula neutralization.
		writeCSVWithIdentifiers(writer, requestLedgerExportColumns, result.Rows, map[string]bool{"id": true, "key_id": true, "tenant_id": true})
		return
	}
	var total int64
	if transaction.QueryRow("SELECT count(*)"+base, args...).Scan(&total) != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	arguments := append(append([]any{}, args...), size, (page-1)*size)
	values, err := queryMaps(transaction, "SELECT r.id,r.time,c.tenant_id,r.key_id,r.alias,r.state,r.error_code,r.duration_ms,r.prompt_tokens,r.completion_tokens,r.total_tokens,a.period,a.pending,a.fee_reserved,(SELECT coalesce(sum(e.cost),0) FROM charge_entries e WHERE e.request_id=r.id) AS cost_micro_usd,(SELECT coalesce(sum(e.fee),0) FROM charge_entries e WHERE e.request_id=r.id) AS fee_micro_usd,(SELECT count(*) FROM legacy_pending l WHERE l.request_id=r.id AND l.resolved=0) AS legacy_pending"+base+" ORDER BY r.time DESC,r.id DESC LIMIT ? OFFSET ?", arguments...)
	if err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	if err := addConfirmedTokens(transaction, values); err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	if err := enrichSpeechRows(transaction, values, server.Store.now()); err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	reply(writer, 200, map[string]any{"items": values, "total": total, "page": page, "page_size": size})
}

func addConfirmedTokens(transaction *sql.Tx, values []map[string]any) error {
	for _, value := range values {
		var input, output int64
		if err := transaction.QueryRow("SELECT coalesce(sum(input_tokens),0),coalesce(sum(output_tokens),0) FROM charge_entries WHERE request_id=?", value["id"]).Scan(&input, &output); err != nil {
			return err
		}
		value["confirmed_input_tokens"], value["confirmed_output_tokens"] = strconv.FormatInt(input, 10), strconv.FormatInt(output, 10)
	}
	return nil
}
