package relay

// This file is the single owning module of the current application-key identity
// labels the usage report publishes. It resolves a display name and a lifecycle
// status once per distinct stable Key ID after the ledger scan; it never joins
// the ledger read model or the fee-status rule (ledger_export.go) and it keeps
// grouping, ordering and reconciliation in usage_report.go. The status is
// derived by keyAvailabilityState, the same predicate the console key page and
// the gateway confirmation use, so the usage view cannot restate key lifecycle
// rules. Only the safe display columns are selected: credential material is
// never read or returned.

import (
	"database/sql"
	"errors"
	"time"
)

// Key identity states published by the key-grouped usage report. A missing
// configuration record keeps its stable Key ID but never invents a name; an
// empty Key ID is the explicit unknown attribution group.
const (
	keyStatusMissing = "missing"
	keyStatusUnknown = "unknown"
)

// keyIdentityState is the published view of one stable Key ID: its current
// configured name and lifecycle status. Unknown is decided by the caller
// because it is the absence of a Key ID, not a configuration state.
type keyIdentityState struct {
	Name   string
	Status string
}

// keyIdentityStates resolves the current safe display state for the distinct
// stable Key IDs of one usage report. Each Key ID is read at most once: the
// lifecycle inputs come through loadKeyAccess and keyAvailabilityState, the
// display name from app_keys.name, the tenant active flag from tenants and the
// generation windows from key_generations. A Key ID whose app_keys or
// key_controls record is gone is reported as missing without guessing a name
// from history or another row.
func keyIdentityStates(transaction *sql.Tx, ids []string, now time.Time) (map[string]keyIdentityState, error) {
	states := make(map[string]keyIdentityState, len(ids))
	for _, id := range ids {
		if id == "" {
			continue
		}
		access, found := loadKeyAccess(transaction, id, now)
		if !found {
			states[id] = keyIdentityState{Status: keyStatusMissing}
			continue
		}
		var name string
		if err := transaction.QueryRow("SELECT name FROM app_keys WHERE id=?", id).Scan(&name); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				states[id] = keyIdentityState{Status: keyStatusMissing}
				continue
			}
			return nil, err
		}
		var tenantActive int64
		if err := transaction.QueryRow("SELECT active FROM tenants WHERE id=?", access.Tenant).Scan(&tenantActive); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
			tenantActive = 0
		}
		generations, err := queryMaps(transaction, "SELECT id,created,expires,retired FROM key_generations WHERE key_id=? ORDER BY created,id", id)
		if err != nil {
			return nil, err
		}
		_, status := keyAvailabilityState(access, generations, tenantActive != 0, now)
		states[id] = keyIdentityState{Name: name, Status: status}
	}
	return states, nil
}
