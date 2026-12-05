package relay

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// performanceSchemaLevel is the storage version that adds only indexes over
// tables introduced by earlier schema steps. It never rewrites a historical
// row: every statement below is a plain CREATE INDEX, so the upgrade is a pure
// build over existing data behind the migration backup.
//
// The indexes exist to keep admission, usage, pending and log reads bounded by
// the active owner instead of the whole installation as history grows. The
// SQL that consumes them names the index with INDEXED BY (accounting.go), so a
// missing index fails the query instead of silently degrading to a scan.
const performanceSchemaLevel = 13

// performanceIndex is one index required by the growth-independent read paths.
// expression marks the index whose single key is an expression, so validation
// cannot compare PRAGMA index_info column names.
type performanceIndex struct {
	name       string
	table      string
	statement  string
	columns    []string
	expression bool
	partial    bool
}

var performanceIndexes = []performanceIndex{
	{
		name:       "admissions_clock",
		table:      "admissions",
		statement:  "CREATE INDEX admissions_clock ON admissions(julianday(accepted))",
		expression: true,
	},
	{
		name:      "admissions_tenant_period",
		table:     "admissions",
		statement: "CREATE INDEX admissions_tenant_period ON admissions(tenant_id,period)",
		columns:   []string{"tenant_id", "period"},
	},
	{
		name:      "admissions_key_period",
		table:     "admissions",
		statement: "CREATE INDEX admissions_key_period ON admissions(key_id,period)",
		columns:   []string{"key_id", "period"},
	},
	{
		name:      "admissions_tenant_minute",
		table:     "admissions",
		statement: "CREATE INDEX admissions_tenant_minute ON admissions(tenant_id,minute)",
		columns:   []string{"tenant_id", "minute"},
	},
	{
		name:      "admissions_key_minute",
		table:     "admissions",
		statement: "CREATE INDEX admissions_key_minute ON admissions(key_id,minute)",
		columns:   []string{"key_id", "minute"},
	},
	{
		name:      "admissions_tenant_held",
		table:     "admissions",
		statement: "CREATE INDEX admissions_tenant_held ON admissions(tenant_id) WHERE running=1 OR pending>0 OR tokens_reserved>0 OR fee_reserved>0",
		columns:   []string{"tenant_id"},
		partial:   true,
	},
	{
		name:      "admissions_key_held",
		table:     "admissions",
		statement: "CREATE INDEX admissions_key_held ON admissions(key_id) WHERE running=1 OR pending>0 OR tokens_reserved>0 OR fee_reserved>0",
		columns:   []string{"key_id"},
		partial:   true,
	},
	{
		name:      "admissions_tenant_pending",
		table:     "admissions",
		statement: "CREATE INDEX admissions_tenant_pending ON admissions(tenant_id) WHERE pending>0",
		columns:   []string{"tenant_id"},
		partial:   true,
	},
	{
		name:      "admissions_key_pending",
		table:     "admissions",
		statement: "CREATE INDEX admissions_key_pending ON admissions(key_id) WHERE pending>0",
		columns:   []string{"key_id"},
		partial:   true,
	},
	{
		name:      "legacy_pending_unresolved",
		table:     "legacy_pending",
		statement: "CREATE INDEX legacy_pending_unresolved ON legacy_pending(period,request_id) WHERE resolved=0",
		columns:   []string{"period", "request_id"},
		partial:   true,
	},
	{
		name:      "requests_time",
		table:     "requests",
		statement: "CREATE INDEX requests_time ON requests(time,id)",
		columns:   []string{"time", "id"},
	},
	{
		name:      "bill_corrections_bill",
		table:     "bill_corrections",
		statement: "CREATE INDEX bill_corrections_bill ON bill_corrections(bill_id,period)",
		columns:   []string{"bill_id", "period"},
	},
}

// applyPerformanceIndexes is the single owner of the schema 13 DDL. The fresh
// install path and the 12→13 upgrade step both call it, so a new installation
// and a migrated one always carry the identical index set.
func applyPerformanceIndexes(transaction *sql.Tx) error {
	for _, index := range performanceIndexes {
		if _, err := transaction.Exec(index.statement); err != nil {
			return fmt.Errorf("performance index %s: %w", index.name, err)
		}
	}
	return validatePerformanceIndexes(transaction)
}

// validatePerformanceIndexes proves every required index exists on the expected
// table with the expected keys and partial predicate. It is called at the end of
// the migration and again on every open (validateStorage), so a hand-edited or
// partially applied database fails clearly instead of running queries whose
// INDEXED BY clauses cannot be satisfied.
func validatePerformanceIndexes(transaction *sql.Tx) error {
	for _, index := range performanceIndexes {
		var table string
		var statement sql.NullString
		err := transaction.QueryRow("SELECT tbl_name,sql FROM sqlite_master WHERE type='index' AND name=?", index.name).Scan(&table, &statement)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("performance index %s missing", index.name)
		}
		if err != nil {
			return fmt.Errorf("performance index %s unreadable", index.name)
		}
		if table != index.table || !statement.Valid || normalizeIndexSQL(statement.String) != normalizeIndexSQL(index.statement) {
			return fmt.Errorf("performance index %s definition invalid", index.name)
		}
		if index.partial {
			rows, err := transaction.Query("PRAGMA index_list(" + index.table + ")")
			if err != nil {
				return fmt.Errorf("performance index %s list unreadable", index.name)
			}
			foundPartial := false
			for rows.Next() {
				var sequence, unique, partial int
				var name, origin string
				if rows.Scan(&sequence, &name, &unique, &origin, &partial) != nil {
					rows.Close()
					return fmt.Errorf("performance index %s list invalid", index.name)
				}
				if name == index.name && partial == 1 {
					foundPartial = true
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil || !foundPartial {
				return fmt.Errorf("performance index %s partial definition invalid", index.name)
			}
		}
		if index.expression {
			if !expressionIndexKey(transaction, index.name) {
				return fmt.Errorf("performance index %s expression invalid", index.name)
			}
			continue
		}
		rows, err := transaction.Query("PRAGMA index_info(" + index.name + ")")
		if err != nil {
			return fmt.Errorf("performance index %s keys unreadable", index.name)
		}
		columns := []string{}
		for rows.Next() {
			var sequence, cid int
			var name string
			if rows.Scan(&sequence, &cid, &name) != nil {
				rows.Close()
				return fmt.Errorf("performance index %s keys invalid", index.name)
			}
			columns = append(columns, name)
		}
		err = rows.Err()
		rows.Close()
		if err != nil || len(columns) != len(index.columns) {
			return fmt.Errorf("performance index %s keys invalid", index.name)
		}
		for position := range columns {
			if columns[position] != index.columns[position] {
				return fmt.Errorf("performance index %s keys invalid", index.name)
			}
		}
	}
	return nil
}

// expressionIndexKey reports whether the index has at least one expression key.
// PRAGMA index_xinfo represents an expression key with cid=-2; a plain column
// key has a non-negative cid and the column name.
func expressionIndexKey(transaction *sql.Tx, name string) bool {
	rows, err := transaction.Query("PRAGMA index_xinfo(" + name + ")")
	if err != nil {
		return false
	}
	defer rows.Close()
	found := false
	for rows.Next() {
		var sequence, cid, key, descending int
		var column, collation sql.NullString
		if rows.Scan(&sequence, &cid, &column, &descending, &collation, &key) != nil {
			return false
		}
		if cid == -2 && key == 1 {
			found = true
		}
	}
	return rows.Err() == nil && found
}

// normalizeIndexSQL compares index definitions by their SQLite-stored text with
// equivalent whitespace and punctuation ignored. sqlite_master keeps the
// CREATE statement exactly as submitted, so the only expected differences are
// surrounding whitespace.
func normalizeIndexSQL(statement string) string {
	return strings.Join(strings.Fields(statement), " ")
}
