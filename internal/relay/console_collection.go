package relay

import (
	"bytes"
	"database/sql"
	"encoding/csv"
	"net/http"
	"strconv"
	"strings"
)

func replyCollection[Value any](writer http.ResponseWriter, request *http.Request, values []Value, fields ...map[string]any) {
	page, size := 1, 25
	for _, parameter := range []struct {
		name    string
		target  *int
		maximum int
	}{{"page", &page, 100000}, {"page_size", &size, 100}} {
		if raw := request.URL.Query().Get(parameter.name); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 1 || value > parameter.maximum {
				failure(writer, 400, "invalid_pagination", "")
				return
			}
			*parameter.target = value
		}
	}
	start := min((page-1)*size, len(values))
	end := min(start+size, len(values))
	result := map[string]any{"items": values[start:end], "total": len(values), "page": page, "page_size": size}
	for _, extra := range fields {
		for name, value := range extra {
			result[name] = value
		}
	}
	reply(writer, 200, result)
}

// reportVisibility is the resolved visibility scope for report queries. It
// carries typed scope facts rather than SQL text so a capability can consume it
// without depending on an adapter's predicate format. The call-ledger export
// embeds it and reuses predicate() below, so export and page scopes share one
// tenant/developer definition.
type reportVisibility struct {
	AllTenants       bool
	TenantID         string
	DiagnosticUserID string
}

// resolveReportVisibility resolves the principal's visibility for the selected
// tenant. Platform principals without a tenant see every tenant; tenant roles
// see their own; a developer is additionally limited to assigned diagnostic
// keys. The status is the HTTP failure status for an unusable scope.
func resolveReportVisibility(transaction *sql.Tx, principal Principal, tenantID string) (reportVisibility, int) {
	if tenantID == "" && principal.Platform {
		return reportVisibility{AllTenants: true}, 200
	}
	if tenantID == "" {
		return reportVisibility{}, 400
	}
	role, err := scopedRole(transaction, principal, tenantID)
	if err != nil {
		return reportVisibility{}, 404
	}
	visibility := reportVisibility{TenantID: tenantID}
	if role == "developer" {
		visibility.DiagnosticUserID = principal.ID
	}
	return visibility, 200
}

// predicate renders the visibility for the adapter's own list, detail and
// aggregate queries. The call-ledger export reuses the same definition for its
// typed scope instead of receiving this text, so the two cannot drift.
func (visibility reportVisibility) predicate() (string, []any) {
	if visibility.AllTenants {
		return "1=1", nil
	}
	where := "c.tenant_id=?"
	args := []any{visibility.TenantID}
	if visibility.DiagnosticUserID != "" {
		where += " AND EXISTS(SELECT 1 FROM key_diagnostic_members d WHERE d.key_id=r.key_id AND d.tenant_id=c.tenant_id AND d.user_id=?)"
		args = append(args, visibility.DiagnosticUserID)
	}
	return where, args
}

func reportScope(transaction *sql.Tx, principal Principal, tenantID string) (string, []any, int) {
	visibility, status := resolveReportVisibility(transaction, principal, tenantID)
	if status != 200 {
		return "", nil, status
	}
	where, args := visibility.predicate()
	return where, args, 200
}

func queryMaps(transaction *sql.Tx, query string, args ...any) ([]map[string]any, error) {
	rows, err := transaction.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	values := []map[string]any{}
	for rows.Next() {
		fields := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for index := range fields {
			pointers[index] = &fields[index]
		}
		if err := rows.Scan(pointers...); err != nil {
			return nil, err
		}
		value := map[string]any{}
		for index, name := range columns {
			if amount, ok := fields[index].(int64); ok && (name == "cost" || name == "fee" || name == "amount" || name == "original_cost" || name == "original_fee" || name == "fee_reserved" || name == "cost_input" || name == "cost_output" || name == "tenant_input" || name == "tenant_output" || strings.HasSuffix(name, "_micro_usd")) {
				value[name] = strconv.FormatInt(amount, 10)
				continue
			}
			if data, ok := fields[index].([]byte); ok {
				value[name] = string(data)
			} else {
				value[name] = fields[index]
			}
		}
		values = append(values, value)
	}
	return values, rows.Err()
}

// writeCSV renders one complete CSV (header plus rows) before touching the
// response. Exports must never publish a header followed by a JSON error or a
// truncated file, so encoding problems surface as a JSON 503 instead.
func writeCSV(writer http.ResponseWriter, columns []string, values []map[string]any) {
	writeCSVWithIdentifiers(writer, columns, values, nil)
}

// writeCSVWithIdentifiers renders a CSV response. identifierColumns names
// columns whose values are server-issued identifiers and must be emitted
// byte-for-byte instead of gaining the CSV formula-neutralizing apostrophe.
// Only the call detail export opts in; every other export (notably billing)
// keeps the full baseline neutralization, because a leading '-' in a bill's id
// column would otherwise change the existing billing CSV contract. Response
// headers remain the caller's concern.
func writeCSVWithIdentifiers(writer http.ResponseWriter, columns []string, values []map[string]any, identifierColumns map[string]bool) {
	var buffer bytes.Buffer
	output := csv.NewWriter(&buffer)
	if err := output.Write(columns); err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	for _, value := range values {
		row := []string{}
		for _, column := range columns {
			text := ""
			switch item := value[column].(type) {
			case string:
				text = item
			case int64:
				text = strconv.FormatInt(item, 10)
			case bool:
				text = strconv.FormatBool(item)
			}
			_, numericError := strconv.ParseInt(text, 10, 64)
			amountColumn := column == "amount" || column == "cost" || column == "fee" || column == "original_fee" || column == "original_cost" || strings.HasSuffix(column, "_micro_usd")
			if len(text) > 0 && strings.ContainsRune("=+-@\t\r", rune(text[0])) && !(amountColumn && numericError == nil) && !identifierColumns[column] {
				text = "'" + text
			}
			row = append(row, text)
		}
		if err := output.Write(row); err != nil {
			failure(writer, 503, "storage_unavailable", "")
			return
		}
	}
	output.Flush()
	if err := output.Error(); err != nil {
		failure(writer, 503, "storage_unavailable", "")
		return
	}
	writer.Header().Set("Content-Type", "text/csv; charset=utf-8")
	writer.Header().Set("Content-Disposition", "attachment; filename=relay-export.csv")
	_, _ = writer.Write(buffer.Bytes())
}
