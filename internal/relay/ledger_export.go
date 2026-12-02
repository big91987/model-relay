package relay

// This file is the single owning module of the call-ledger reconciliation
// export and the same-scope usage report: the typed filter contract, its SQL
// predicate and projection, the fee finality rule that decides whether
// published amounts are final, and the scope-wide total read model built from
// that one rule. The export and the totals select the same settlement
// projection and classify it with the same feeStatus call, so a second
// read-model copy cannot drift from the published CSV. The usage grouping and
// its totals are exposed through one capability call that reads a single
// transaction snapshot. console_reports.go is only the HTTP adapter: it maps
// query parameters and the resolved report visibility into
// requestLedgerExportScope, then serializes the returned items and totals. No
// other file may grow a second export predicate, projection or fee
// classification; TestConsoleSummariesExportOwnershipContract pins that
// ownership.
//
// The export embeds reportVisibility instead of repeating its field set, and
// derives the visibility predicate from the same reportVisibility.predicate
// used by the list, detail and aggregate queries, so export and page scopes
// cannot drift.

import (
	"database/sql"
	"strconv"
	"strings"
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

// requestLedgerSettlement is the typed form of the settlement projection
// below: the charge_entries amounts that appear in the export and every input
// feeStatus needs. The export fills it from a queryMaps row and the totals
// stream fills it by scanning; both call feeStatus exactly once, so the
// published columns and the scope totals cannot classify a request
// differently.
type requestLedgerSettlement struct {
	State            string
	AdmissionID      string
	AdmissionRunning int64
	Pending          int64
	FeeReserved      int64
	LegacyPending    int64
	CostMicroUSD     int64
	FeeMicroUSD      int64
}

func (settlement requestLedgerSettlement) feeStatus() string {
	return feeStatus(settlement.State, settlement.AdmissionID != "", settlement.AdmissionRunning, settlement.Pending, settlement.LegacyPending, settlement.FeeReserved)
}

// requestFeeStatus adapts one query row. queryMaps renders fee_reserved as a
// decimal string (its micro-USD convention) while counts stay int64, so every
// input is normalized explicitly rather than compared as an untyped value.
func requestFeeStatus(value map[string]any) string {
	state, _ := value["state"].(string)
	admissionID, _ := value["admission_id"].(string)
	return requestLedgerSettlement{
		State:            state,
		AdmissionID:      admissionID,
		AdmissionRunning: int64Value(value["admission_running"]),
		Pending:          int64Value(value["pending"]),
		FeeReserved:      int64Value(value["fee_reserved"]),
		LegacyPending:    int64Value(value["legacy_pending"]),
	}.feeStatus()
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

// requestLedgerSettlementProjection is the single projection of the ledger
// settlement read model: the confirmed charge_entries aggregates and every
// admission column feeStatus classifies. The export and the scope totals both
// select exactly this text, so their amounts and finality inputs cannot
// diverge into two independently maintained SQL expressions.
const requestLedgerSettlementProjection = "r.state,coalesce(a.pending,0) AS pending,coalesce(a.fee_reserved,0) AS fee_reserved,(SELECT count(*) FROM legacy_pending l WHERE l.request_id=r.id AND l.resolved=0) AS legacy_pending,a.request_id AS admission_id,coalesce(a.running,0) AS admission_running,(SELECT coalesce(sum(e.cost),0) FROM charge_entries e WHERE e.request_id=r.id) AS cost_micro_usd,(SELECT coalesce(sum(e.fee),0) FROM charge_entries e WHERE e.request_id=r.id) AS fee_micro_usd"

// requestLedgerExportProjection adds the CSV display fields to the shared
// settlement projection. Column order differs from requestLedgerExportColumns
// by design: the CSV writer selects by name, so the owning projection stays in
// one place instead of being repeated in the adapter.
const requestLedgerExportProjection = "r.id,r.time,c.tenant_id,r.key_id,r.alias,r.error_code,r.duration_ms,r.prompt_tokens,r.completion_tokens,r.total_tokens,a.period,(SELECT coalesce(sum(e.input_tokens),0) FROM charge_entries e WHERE e.request_id=r.id) AS confirmed_input_tokens,(SELECT coalesce(sum(e.output_tokens),0) FROM charge_entries e WHERE e.request_id=r.id) AS confirmed_output_tokens," + requestLedgerSettlementProjection

// requestLedgerFrom is the single join and predicate boundary all ledger reads
// share. Callers append the scope predicate produced by requestLedgerExportScope.
const requestLedgerFrom = " FROM requests r LEFT JOIN key_controls c ON c.key_id=r.key_id LEFT JOIN admissions a ON a.request_id=r.id WHERE "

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

// requestLedgerTotalsResult is the scope-wide aggregate of the same read model
// the reconciliation export publishes. Every matching request contributes to
// exactly one fee status; the amount columns are the same confirmed
// charge_entries projections, summed without rounding.
type requestLedgerTotalsResult struct {
	Requests           int64
	FeeMicroUSD        int64
	CostMicroUSD       int64
	ReservedMicroUSD   int64
	Pending            int64
	ConfirmedRequests  int64
	PendingRequests    int64
	NotChargedRequests int64
	ZeroFeeRequests    int64
}

// response renders the published totals contract. Amounts keep the existing
// micro-USD decimal-string convention so a value above 2^53 survives JSON
// without floating-point loss; counts stay integers.
func (totals requestLedgerTotalsResult) response() map[string]any {
	return map[string]any{
		"requests":             totals.Requests,
		"fee_micro_usd":        strconv.FormatInt(totals.FeeMicroUSD, 10),
		"cost_micro_usd":       strconv.FormatInt(totals.CostMicroUSD, 10),
		"reserved_micro_usd":   strconv.FormatInt(totals.ReservedMicroUSD, 10),
		"pending":              totals.Pending,
		"confirmed_requests":   totals.ConfirmedRequests,
		"pending_requests":     totals.PendingRequests,
		"not_charged_requests": totals.NotChargedRequests,
		"zero_fee_requests":    totals.ZeroFeeRequests,
	}
}

// accumulate folds one classified request into the scope totals. Every request
// contributes to exactly one fee status; zero_fee_requests counts not-charged
// rows plus confirmed rows whose confirmed fees sum to zero, and a pending
// request is unknown rather than a real zero.
func (totals *requestLedgerTotalsResult) accumulate(settlement requestLedgerSettlement) {
	totals.Requests++
	totals.FeeMicroUSD += settlement.FeeMicroUSD
	totals.CostMicroUSD += settlement.CostMicroUSD
	totals.ReservedMicroUSD += settlement.FeeReserved
	totals.Pending += settlement.Pending
	switch settlement.feeStatus() {
	case feeStatusConfirmed:
		totals.ConfirmedRequests++
		if settlement.FeeMicroUSD == 0 {
			totals.ZeroFeeRequests++
		}
	case feeStatusPending:
		totals.PendingRequests++
	case feeStatusNotCharged:
		totals.NotChargedRequests++
		totals.ZeroFeeRequests++
	}
}

// requestLedgerTotals aggregates every request in the explicit scope, ignoring
// pagination and grouping. It selects the same settlement projection and calls
// the same feeStatus rule as the export, so the totals can never disagree with
// the CSV rows or invent a second fee rule. Rows are scanned one at a time, so
// memory stays constant regardless of how much history the scope matches; a
// scalar SQL aggregate could sum the amounts but would have to restate the
// fee-status rule in SQL, which is exactly the second classification this
// capability forbids.
func requestLedgerTotals(transaction *sql.Tx, scope requestLedgerExportScope) (requestLedgerTotalsResult, error) {
	where, args := scope.predicate()
	rows, err := transaction.Query("SELECT "+requestLedgerSettlementProjection+requestLedgerFrom+where, args...)
	if err != nil {
		return requestLedgerTotalsResult{}, err
	}
	defer rows.Close()
	totals := requestLedgerTotalsResult{}
	for rows.Next() {
		var settlement requestLedgerSettlement
		var admissionID sql.NullString
		if err := rows.Scan(&settlement.State, &settlement.Pending, &settlement.FeeReserved, &settlement.LegacyPending, &admissionID, &settlement.AdmissionRunning, &settlement.CostMicroUSD, &settlement.FeeMicroUSD); err != nil {
			return requestLedgerTotalsResult{}, err
		}
		settlement.AdmissionID = admissionID.String
		totals.accumulate(settlement)
	}
	if err := rows.Err(); err != nil {
		return requestLedgerTotalsResult{}, err
	}
	return totals, nil
}

// requestLedgerUsageResult is the usage page's scope read model: the alias
// groups and the scope-wide totals, both derived from one predicate and one
// transaction snapshot by the owning module.
type requestLedgerUsageResult struct {
	Items  []map[string]any
	Totals requestLedgerTotalsResult
}

// requestLedgerUsage reads the usage groups and the scope totals through the
// same capability and transaction, so the adapter cannot sequence the two
// reads against different snapshots or apply different scope rules. The alias
// subqueries keep the original ledger semantics: each group's ledger amounts
// are joined by alias under the same predicate with the alias-local table
// prefixes.
func requestLedgerUsage(transaction *sql.Tx, scope requestLedgerExportScope) (requestLedgerUsageResult, error) {
	where, args := scope.predicate()
	ledgerSum := func(field string) string {
		return "(SELECT coalesce(sum(e." + field + "),0) FROM charge_entries e JOIN requests er ON er.id=e.request_id LEFT JOIN key_controls ec ON ec.key_id=er.key_id WHERE er.alias=r.alias AND " + strings.ReplaceAll(strings.ReplaceAll(where, "c.", "ec."), "r.", "er.") + ")"
	}
	arguments := []any{}
	for index := 0; index < 5; index++ {
		arguments = append(arguments, args...)
	}
	items, err := queryMaps(transaction, "SELECT r.alias,count(*) AS requests,coalesce(sum(a.pending),0) AS pending,coalesce(sum(a.fee_reserved),0) AS reserved_micro_usd,"+ledgerSum("fee")+" AS fee_micro_usd,"+ledgerSum("cost")+" AS cost_micro_usd,"+ledgerSum("input_tokens")+" AS confirmed_input_tokens,"+ledgerSum("output_tokens")+" AS confirmed_output_tokens"+requestLedgerFrom+where+" GROUP BY r.alias ORDER BY r.alias", arguments...)
	if err != nil {
		return requestLedgerUsageResult{}, err
	}
	totals, err := requestLedgerTotals(transaction, scope)
	if err != nil {
		return requestLedgerUsageResult{}, err
	}
	return requestLedgerUsageResult{Items: items, Totals: totals}, nil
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
	base := requestLedgerFrom + where
	var total int64
	if err := transaction.QueryRow("SELECT count(*)"+base, args...).Scan(&total); err != nil {
		return requestLedgerExportResult{}, err
	}
	query := "SELECT " + requestLedgerExportProjection + base + " ORDER BY r.time DESC,r.id DESC LIMIT ? OFFSET ?"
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
