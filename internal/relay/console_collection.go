package relay

import (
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

func reportScope(transaction *sql.Tx, principal Principal, tenantID string) (string, []any, int) {
	if tenantID == "" && principal.Platform {
		return "1=1", nil, 200
	}
	if tenantID == "" {
		return "", nil, 400
	}
	role, err := scopedRole(transaction, principal, tenantID)
	if err != nil {
		return "", nil, 404
	}
	where := "c.tenant_id=?"
	args := []any{tenantID}
	if role == "developer" {
		where += " AND EXISTS(SELECT 1 FROM key_diagnostic_members d WHERE d.key_id=r.key_id AND d.tenant_id=c.tenant_id AND d.user_id=?)"
		args = append(args, principal.ID)
	}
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

func writeCSV(writer http.ResponseWriter, columns []string, values []map[string]any) {
	writer.Header().Set("Content-Type", "text/csv; charset=utf-8")
	writer.Header().Set("Content-Disposition", "attachment; filename=relay-export.csv")
	output := csv.NewWriter(writer)
	_ = output.Write(columns)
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
			if len(text) > 0 && strings.ContainsRune("=+-@\t\r", rune(text[0])) && !(amountColumn && numericError == nil) {
				text = "'" + text
			}
			row = append(row, text)
		}
		_ = output.Write(row)
	}
	output.Flush()
}
