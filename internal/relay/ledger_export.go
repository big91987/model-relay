package relay

// This file is the single owning module of the call-ledger reconciliation
// export: the typed filter contract, its SQL predicate and projection, and the
// fee finality rule that decides whether published amounts are final.
// console_reports.go is only the HTTP adapter: it maps query parameters and the
// resolved report visibility into requestLedgerExportScope, then serializes the
// returned projection. No other file may grow a second export predicate,
// projection or fee classification; TestConsoleSummariesExportOwnershipContract
// pins that ownership.
//
// The export embeds reportVisibility instead of repeating its field set, and
// derives the visibility predicate from the same reportVisibility.predicate
// used by the list, detail and aggregate queries, so export and page scopes
// cannot drift.

import (
	"database/sql"
	"strconv"
)

// requestLedgerExportLimit is the hard export bound. The caller rejects a
// larger match instead of truncating it; this file never silently drops rows.
const requestLedgerExportLimit = 10000

// Fee settlement states published by the reconciliation export. The strings are
// a stable external contract: finance treats the amount columns as final only
// when the row is not pending.
const (
	feeStatusConfirmed  = "confirmed"
	feeStatusPending    = "pending"
	feeStatusNotCharged = "not_charged"
)

// feeStatus classifies whether the ledger amounts for one request are final.
// Unresolved historical usage wins over everything: a legacy migration may have
// marked a rejected request as still needing reconciliation, and that must not
// be reported as "never charged". Amounts on pending rows are only the
// confirmed part; the reserved fee is a conservative hold, not an actual
// charge.
func feeStatus(state string, admission bool, running, pending, legacyPending, feeReserved int64) string {
	if legacyPending > 0 {
		return feeStatusPending
	}
	if !admission {
		if state == "rejected" {
			return feeStatusNotCharged
		}
		return feeStatusPending
	}
	if state == "started" || running != 0 {
		return feeStatusPending
	}
	if pending > 0 || feeReserved > 0 {
		return feeStatusPending
	}
	return feeStatusConfirmed
}

// requestFeeStatus adapts one query row. queryMaps renders fee_reserved as a
// decimal string (its micro-USD convention) while counts stay int64, so every
// input is normalized explicitly rather than compared as an untyped value.
func requestFeeStatus(value map[string]any) string {
	state, _ := value["state"].(string)
	admissionID, _ := value["admission_id"].(string)
	return feeStatus(state, admissionID != "", int64Value(value["admission_running"]), int64Value(value["pending"]), int64Value(value["legacy_pending"]), int64Value(value["fee_reserved"]))
}

func int64Value(value any) int64 {
	switch item := value.(type) {
	case int64:
		return item
	case string:
		parsed, err := strconv.ParseInt(item, 10, 64)
		if err != nil {
			return 0
		}
		return parsed
	}
	return 0
}

// requestLedgerExportScope is the explicit filter contract of the
// reconciliation export. The console adapter maps HTTP query parameters and the
// resolved report visibility into these typed fields; this capability owns how
// the scope becomes SQL, so no adapter-supplied predicate text crosses the
// boundary. Visibility is embedded so the export cannot drift from the report
// scope it was resolved from.
type requestLedgerExportScope struct {
	reportVisibility
	Model     string
	KeyID     string
	State     string
	RequestID string
	From      string
	To        string
}

func (scope requestLedgerExportScope) predicate() (string, []any) {
	where, args := scope.reportVisibility.predicate()
	for _, filter := range []struct{ value, column string }{
		{scope.Model, "r.alias"},
		{scope.KeyID, "r.key_id"},
		{scope.State, "r.state"},
		{scope.RequestID, "r.id"},
	} {
		if filter.value != "" {
			where += " AND " + filter.column + "=?"
			args = append(args, filter.value)
		}
	}
	for _, filter := range []struct{ value, operator string }{
		{scope.From, ">="},
		{scope.To, "<="},
	} {
		if filter.value != "" {
			where += " AND julianday(r.time)" + filter.operator + "julianday(?)"
			args = append(args, filter.value)
		}
	}
	return where, args
}

// requestLedgerExportColumns is the ordered projection this capability
// publishes. The adapter serializes exactly these columns, so a projection
// change cannot silently diverge from the read model.
var requestLedgerExportColumns = []string{"id", "time", "tenant_id", "key_id", "alias", "state", "error_code", "duration_ms", "prompt_tokens", "completion_tokens", "total_tokens", "confirmed_input_tokens", "confirmed_output_tokens", "period", "pending", "fee_reserved", "cost_micro_usd", "fee_micro_usd", "legacy_pending", "fee_status"}

// requestLedgerExportResult is the capability's result contract: the matching
// total and the capped rows from the same transaction snapshot.
type requestLedgerExportResult struct {
	Rows  []map[string]any
	Total int64
}

// requestLedgerExport reads the reconciliation export projection for one
// explicit scope: the confirmed charge_entries aggregates and the settlement
// inputs feeStatus needs. The capability owns this read model so the console
// adapter cannot publish an amount without its finality classification. The
// caller rejects a result above requestLedgerExportLimit instead of truncating
// it. Aggregates run inside the single query so a full export never issues
// per-row lookups.
func requestLedgerExport(transaction *sql.Tx, scope requestLedgerExportScope) (requestLedgerExportResult, error) {
	where, args := scope.predicate()
	base := " FROM requests r LEFT JOIN key_controls c ON c.key_id=r.key_id LEFT JOIN admissions a ON a.request_id=r.id WHERE " + where
	var total int64
	if err := transaction.QueryRow("SELECT count(*)"+base, args...).Scan(&total); err != nil {
		return requestLedgerExportResult{}, err
	}
	query := "SELECT r.id,r.time,c.tenant_id,r.key_id,r.alias,r.state,r.error_code,r.duration_ms,r.prompt_tokens,r.completion_tokens,r.total_tokens,(SELECT coalesce(sum(e.input_tokens),0) FROM charge_entries e WHERE e.request_id=r.id) AS confirmed_input_tokens,(SELECT coalesce(sum(e.output_tokens),0) FROM charge_entries e WHERE e.request_id=r.id) AS confirmed_output_tokens,a.period,coalesce(a.pending,0) AS pending,coalesce(a.fee_reserved,0) AS fee_reserved,(SELECT coalesce(sum(e.cost),0) FROM charge_entries e WHERE e.request_id=r.id) AS cost_micro_usd,(SELECT coalesce(sum(e.fee),0) FROM charge_entries e WHERE e.request_id=r.id) AS fee_micro_usd,(SELECT count(*) FROM legacy_pending l WHERE l.request_id=r.id AND l.resolved=0) AS legacy_pending,a.request_id AS admission_id,coalesce(a.running,0) AS admission_running" + base + " ORDER BY r.time DESC,r.id DESC LIMIT ? OFFSET ?"
	arguments := append(append([]any{}, args...), requestLedgerExportLimit, 0)
	values, err := queryMaps(transaction, query, arguments...)
	if err != nil {
		return requestLedgerExportResult{}, err
	}
	for _, value := range values {
		value["fee_status"] = requestFeeStatus(value)
	}
	return requestLedgerExportResult{Rows: values, Total: total}, nil
}
