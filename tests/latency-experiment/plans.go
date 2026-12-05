package main

import (
	"database/sql"
	"fmt"
	"io"
	"strings"
	"time"

	"model-relay/tests/latencyfixture"
)

// planQuery is one SQL shape whose EXPLAIN QUERY PLAN is retained as evidence.
// Both the pre-fix shape (the exact text f9c1860 issued) and the post-fix shape
// live here as plain strings so the same file compiles against the baseline
// tree and the candidate.
type planQuery struct {
	Name string
	SQL  string
	Args []any
}

// oldPlanQueries is the pre-fix hot-path text, copied from f9c1860
// internal/relay/accounting.go and console_reports.go. It drives no index by
// name, so it explains on both schema 12 and schema 13.
func oldPlanQueries(tenant, key, period, minute string) []planQuery {
	return []planQuery{
		{"old admission clock", "SELECT accepted FROM admissions ORDER BY julianday(accepted) DESC LIMIT 1", nil},
		{"old tenant usage aggregate", "SELECT coalesce(sum(CASE WHEN period=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN minute=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN running=1 THEN 1 ELSE 0 END),0),coalesce(sum(tokens_reserved),0),coalesce(sum(fee_reserved),0),coalesce(sum(pending),0) FROM admissions WHERE tenant_id=?", []any{period, minute, tenant}},
		{"old tenant known usage", "SELECT coalesce(sum(CASE WHEN a.minute=? THEN c.input_tokens+c.output_tokens ELSE 0 END),0),coalesce(sum(CASE WHEN c.period=? THEN c.fee ELSE 0 END),0) FROM charge_entries c JOIN admissions a ON a.request_id=c.request_id WHERE a.tenant_id=?", []any{minute, period, tenant}},
		{"old tenant legacy usage", "SELECT coalesce(sum(CASE WHEN l.period=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN substr(r.time,1,16)=? THEN 1 ELSE 0 END),0) FROM legacy_pending l JOIN requests r ON r.id=l.request_id JOIN key_controls c ON c.key_id=r.key_id WHERE l.resolved=0 AND c.tenant_id=?", []any{period, minute, tenant}},
		{"old tenant corrections", "SELECT coalesce(sum(c.amount),0) FROM bill_corrections c JOIN bills b ON b.id=c.bill_id WHERE b.tenant_id=? AND c.period=?", []any{tenant, period}},
		{"old key usage aggregate", "SELECT coalesce(sum(CASE WHEN period=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN minute=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN running=1 THEN 1 ELSE 0 END),0),coalesce(sum(tokens_reserved),0),coalesce(sum(fee_reserved),0),coalesce(sum(pending),0) FROM admissions WHERE key_id=?", []any{period, minute, key}},
		{"old pending legacy", "SELECT count(*) FROM legacy_pending l JOIN requests r ON r.id=l.request_id JOIN key_controls c ON c.key_id=r.key_id WHERE l.resolved=0 AND c.tenant_id=?", []any{tenant}},
		{"old pending unbounded", "SELECT count(*) FROM admissions a JOIN request_prices p ON p.request_id=a.request_id WHERE a.tenant_id=? AND a.pending>0 AND (p.max_input=0 OR p.max_output=0)", []any{tenant}},
		{"old request list page", "SELECT r.id,r.time,c.tenant_id,r.key_id,r.alias,r.state,r.error_code,r.duration_ms,r.prompt_tokens,r.completion_tokens,r.total_tokens,a.period,a.pending,a.fee_reserved,(SELECT coalesce(sum(e.cost),0) FROM charge_entries e WHERE e.request_id=r.id) AS cost_micro_usd,(SELECT coalesce(sum(e.fee),0) FROM charge_entries e WHERE e.request_id=r.id) AS fee_micro_usd,(SELECT count(*) FROM legacy_pending l WHERE l.request_id=r.id AND l.resolved=0) AS legacy_pending FROM requests r LEFT JOIN key_controls c ON c.key_id=r.key_id LEFT JOIN admissions a ON a.request_id=r.id WHERE c.tenant_id=? ORDER BY r.time DESC,r.id DESC LIMIT ? OFFSET ?", []any{tenant, 25, 0}},
	}
}

// newPlanQueries is the post-fix shape. It is what accounting.go and the
// request list issue after schema 13 pins each growth-table read to an index.
func newPlanQueries(tenant, key, period, minute string) []planQuery {
	return []planQuery{
		{"new admission clock", "SELECT accepted FROM admissions INDEXED BY admissions_clock ORDER BY julianday(accepted) DESC LIMIT 1", nil},
		{"new tenant calls", "SELECT count(*) FROM admissions INDEXED BY admissions_tenant_period WHERE tenant_id=? AND period=?", []any{tenant, period}},
		{"new tenant rpm", "SELECT count(*) FROM admissions INDEXED BY admissions_tenant_minute WHERE tenant_id=? AND minute=?", []any{tenant, minute}},
		{"new tenant held", "SELECT coalesce(sum(CASE WHEN running=1 THEN 1 ELSE 0 END),0),coalesce(sum(tokens_reserved),0),coalesce(sum(fee_reserved),0),coalesce(sum(pending),0) FROM admissions INDEXED BY admissions_tenant_held WHERE tenant_id=? AND (running=1 OR pending>0 OR tokens_reserved>0 OR fee_reserved>0)", []any{tenant}},
		{"new tenant known usage", "SELECT coalesce(sum(c.input_tokens+c.output_tokens),0) FROM admissions a INDEXED BY admissions_tenant_minute CROSS JOIN charge_entries c ON c.request_id=a.request_id WHERE a.tenant_id=? AND a.minute=?", []any{tenant, minute}},
		{"new tenant period fee", "SELECT coalesce(sum(c.fee),0) FROM admissions a INDEXED BY admissions_tenant_period CROSS JOIN charge_entries c ON c.request_id=a.request_id WHERE a.tenant_id=? AND c.period=?", []any{tenant, period}},
		{"new tenant corrections", "SELECT coalesce(sum(c.amount),0) FROM bills b CROSS JOIN bill_corrections c INDEXED BY bill_corrections_bill ON c.bill_id=b.id WHERE b.tenant_id=? AND c.period=?", []any{tenant, period}},
		{"new tenant legacy usage", "SELECT coalesce(sum(CASE WHEN l.period=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN substr(r.time,1,16)=? THEN 1 ELSE 0 END),0) FROM legacy_pending l INDEXED BY legacy_pending_unresolved JOIN requests r ON r.id=l.request_id JOIN key_controls c ON c.key_id=r.key_id WHERE l.resolved=0 AND c.tenant_id=?", []any{period, minute, tenant}},
		{"new key calls", "SELECT count(*) FROM admissions INDEXED BY admissions_key_period WHERE key_id=? AND period=?", []any{key, period}},
		{"new key held", "SELECT coalesce(sum(CASE WHEN running=1 THEN 1 ELSE 0 END),0),coalesce(sum(tokens_reserved),0),coalesce(sum(fee_reserved),0),coalesce(sum(pending),0) FROM admissions INDEXED BY admissions_key_held WHERE key_id=? AND (running=1 OR pending>0 OR tokens_reserved>0 OR fee_reserved>0)", []any{key}},
		{"new pending legacy", "SELECT count(*) FROM legacy_pending l JOIN requests r ON r.id=l.request_id JOIN key_controls c ON c.key_id=r.key_id WHERE l.resolved=0 AND c.tenant_id=?", []any{tenant}},
		{"new pending unbounded", "SELECT count(*) FROM admissions a JOIN request_prices p ON p.request_id=a.request_id WHERE a.tenant_id=? AND a.pending>0 AND (p.max_input=0 OR p.max_output=0)", []any{tenant}},
		{"new request list page", "SELECT r.id,r.time,c.tenant_id,r.key_id,r.alias,r.state,r.error_code,r.duration_ms,r.prompt_tokens,r.completion_tokens,r.total_tokens,a.period,a.pending,a.fee_reserved,(SELECT coalesce(sum(e.cost),0) FROM charge_entries e WHERE e.request_id=r.id) AS cost_micro_usd,(SELECT coalesce(sum(e.fee),0) FROM charge_entries e WHERE e.request_id=r.id) AS fee_micro_usd,(SELECT count(*) FROM legacy_pending l WHERE l.request_id=r.id AND l.resolved=0) AS legacy_pending FROM requests r LEFT JOIN key_controls c ON c.key_id=r.key_id LEFT JOIN admissions a ON a.request_id=r.id WHERE c.tenant_id=? ORDER BY r.time DESC,r.id DESC LIMIT ? OFFSET ?", []any{tenant, 25, 0}},
	}
}

// printPlanSet writes one labelled EXPLAIN QUERY PLAN block per statement. A
// statement whose named index is absent (expected on the schema 12 baseline
// tree for the new shapes) is recorded as an explicit error instead of being
// silently skipped.
func printPlanSet(database *sql.DB, writer io.Writer, label string, queries []planQuery) {
	fmt.Fprintf(writer, "\n== %s ==\n", label)
	for _, query := range queries {
		fmt.Fprintf(writer, "\n-- %s\n%s\n", query.Name, query.SQL)
		rows, err := database.Query("EXPLAIN QUERY PLAN "+query.SQL, query.Args...)
		if err != nil {
			fmt.Fprintf(writer, "PLAN_ERROR %v\n", err)
			continue
		}
		seen := false
		for rows.Next() {
			var id, parent, notUsed int
			var detail string
			if rows.Scan(&id, &parent, &notUsed, &detail) != nil {
				fmt.Fprintln(writer, "PLAN_ERROR scan failed")
				break
			}
			seen = true
			fmt.Fprintf(writer, "PLAN %s\n", detail)
		}
		if err := rows.Err(); err != nil {
			fmt.Fprintf(writer, "PLAN_ERROR %v\n", err)
		}
		rows.Close()
		if !seen {
			fmt.Fprintln(writer, "PLAN_EMPTY")
		}
	}
}

// performanceIndexesPresent reports whether the database carries the schema 13
// index that pins the admission clock. It distinguishes the baseline tree from
// the candidate without importing relay constants.
func performanceIndexesPresent(database *sql.DB) bool {
	var count int
	if database.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='index' AND name='admissions_clock'").Scan(&count) != nil {
		return false
	}
	return count == 1
}

func planPeriods() (string, string) {
	now := time.Now().UTC()
	return now.Format("2006-01"), now.Format("2006-01-02T15:04")
}

// runPlans builds a standalone seeded evaluation database and prints both SQL
// shapes. It never opens a listening socket, so it also runs where binding is
// unavailable.
func runPlans(root string, seed int, writer io.Writer) error {
	store, result, err := latencyfixture.NewSeededStore(root, seed)
	if err != nil {
		return err
	}
	defer store.Close()
	if _, err := store.DB.Exec("ANALYZE"); err != nil {
		return err
	}
	period, minute := planPeriods()
	tenant, key := "controlled-plan-tenant", "controlled-plan-key"
	fmt.Fprintf(writer, "PLAN_DATABASE schema_indexes=%t seeded_requests=%d period=%s\n", performanceIndexesPresent(store.DB), result.Requests, result.Period)
	rows, err := store.DB.Query("SELECT name FROM sqlite_master WHERE type='index' AND name LIKE 'admissions_%' OR name IN('requests_time','legacy_pending_unresolved','bill_corrections_bill') ORDER BY name")
	if err == nil {
		names := []string{}
		for rows.Next() {
			var name string
			if rows.Scan(&name) == nil {
				names = append(names, name)
			}
		}
		rows.Close()
		fmt.Fprintf(writer, "PLAN_INDEXES %s\n", strings.Join(names, ","))
	}
	printPlanSet(store.DB, writer, "pre-fix SQL shapes", oldPlanQueries(tenant, key, period, minute))
	printPlanSet(store.DB, writer, "post-fix SQL shapes", newPlanQueries(tenant, key, period, minute))
	return nil
}
