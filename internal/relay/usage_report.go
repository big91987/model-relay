package relay

// This file is the single owning module of the model usage report: grouping the
// same-scope ledger settlement by stable model identity, folding each request
// into exactly one group and into the scope totals, reconciling the groups
// against those totals, ordering the published rows and finalizing the
// unknown/missing groups. The ledger module (ledger_export.go) owns the
// settlement projection and fee finality rule this file consumes; the identity
// module (model_identity.go) owns how an identity snapshot is resolved,
// classified and labelled. This file joins neither the models table nor a second
// fee rule: the per-request scan is required precisely so one feeStatus call
// classifies every request once before it is folded, and it produces group status
// exactly once per identity rather than per row.
//
// console_reports.go only serializes this result. No other file may grow a
// second grouping, ordering or reconciliation rule;
// TestConsoleSummariesExportOwnershipContract pins that ownership.

import (
	"database/sql"
	"errors"
	"sort"
	"strings"
)

// requestLedgerUsageGroup accumulates one stable model identity from the single
// per-request scan. Names and Aliases are the deduplicated request-time history;
// the current labels and status are filled from the identity module after the
// scan, from one configuration read per identity.
type requestLedgerUsageGroup struct {
	ModelID               string
	Names                 []string
	Aliases               []string
	ConfirmedInputTokens  int64
	ConfirmedOutputTokens int64
	Totals                requestLedgerTotalsResult
	latestTime            string
	latestID              string
	latestAlias           string
	latestDisplay         string
}

// requestLedgerUsageResult is the usage page's scope read model: the stable
// model identity groups, the scope-wide totals and the explicit unknown
// identity summary, all derived from one predicate and one transaction
// snapshot by the owning modules.
type requestLedgerUsageResult struct {
	Items   []map[string]any
	Totals  requestLedgerTotalsResult
	Unknown requestLedgerTotalsResult
}

// add folds another totals value into the receiver. The usage groups are
// reconciled against the scope totals through this exact field set, so a group
// that loses or duplicates a request fails the read instead of publishing a
// total that cannot be explained.
func (totals *requestLedgerTotalsResult) add(other requestLedgerTotalsResult) {
	totals.Requests += other.Requests
	totals.FeeMicroUSD += other.FeeMicroUSD
	totals.CostMicroUSD += other.CostMicroUSD
	totals.ReservedMicroUSD += other.ReservedMicroUSD
	totals.Pending += other.Pending
	totals.ConfirmedRequests += other.ConfirmedRequests
	totals.PendingRequests += other.PendingRequests
	totals.NotChargedRequests += other.NotChargedRequests
	totals.ZeroFeeRequests += other.ZeroFeeRequests
}

// requestLedgerUsage reads the stable model identity groups and the scope
// totals from one per-request scan inside one transaction snapshot. Every
// request is classified exactly once by the shared settlement projection and
// feeStatus rule and folded into exactly one group keyed by its requested
// model_id snapshot, so renaming, aliasing or deleting a model cannot split or
// duplicate history. Current status and labels come from the identity module
// after the scan, once per distinct identity. Group and totals are then
// reconciled field by field; a mismatch is an error and the adapter publishes
// no partial groups.
func requestLedgerUsage(transaction *sql.Tx, scope requestLedgerExportScope) (requestLedgerUsageResult, error) {
	groups := map[string]*requestLedgerUsageGroup{}
	order := []string{}
	totals := requestLedgerTotalsResult{}
	err := scanRequestLedger(transaction, scope, func(row requestLedgerRow) error {
		key := row.ModelID
		group := groups[key]
		if group == nil {
			group = &requestLedgerUsageGroup{ModelID: key, Names: []string{}, Aliases: []string{}}
			groups[key] = group
			order = append(order, key)
		}
		group.Totals.accumulate(row.Settlement)
		group.ConfirmedInputTokens += row.ConfirmedInputTokens
		group.ConfirmedOutputTokens += row.ConfirmedOutputTokens
		name := row.ModelDisplayName
		if name == "" {
			name = row.Alias
		}
		if name != "" && !containsValue(group.Names, name) {
			group.Names = append(group.Names, name)
		}
		if row.Alias != "" && !containsValue(group.Aliases, row.Alias) {
			group.Aliases = append(group.Aliases, row.Alias)
		}
		if row.Time > group.latestTime || (row.Time == group.latestTime && row.ID > group.latestID) {
			group.latestTime, group.latestID = row.Time, row.ID
			group.latestAlias, group.latestDisplay = row.Alias, name
		}
		totals.accumulate(row.Settlement)
		return nil
	})
	if err != nil {
		return requestLedgerUsageResult{}, err
	}
	identities := make([]string, 0, len(groups))
	seen := map[string]bool{}
	for _, key := range order {
		if key != "" && !seen[key] {
			seen[key] = true
			identities = append(identities, key)
		}
	}
	states, err := modelIdentityStates(transaction, identities)
	if err != nil {
		return requestLedgerUsageResult{}, err
	}
	items := make([]map[string]any, 0, len(groups))
	reconciled := requestLedgerTotalsResult{}
	for _, key := range order {
		group := groups[key]
		view := modelIdentityViewFor(key, states, group.latestAlias, group.latestDisplay)
		if view.Status == modelStatusUnknown {
			// The unknown group has no provable name history; its fixed label
			// explains why the requests cannot be attributed.
			group.Names = []string{}
		}
		sort.Strings(group.Names)
		sort.Strings(group.Aliases)
		item := group.Totals.response()
		item["alias"] = view.CurrentAlias
		item["model_id"] = group.ModelID
		item["display_name"] = view.CurrentDisplayName
		item["model_status"] = view.Status
		item["names"] = group.Names
		item["aliases"] = group.Aliases
		item["confirmed_input_tokens"] = group.ConfirmedInputTokens
		item["confirmed_output_tokens"] = group.ConfirmedOutputTokens
		items = append(items, item)
		reconciled.add(group.Totals)
	}
	sort.SliceStable(items, func(left, right int) bool {
		leftUnknown := items[left]["model_status"] == modelStatusUnknown
		rightUnknown := items[right]["model_status"] == modelStatusUnknown
		if leftUnknown != rightUnknown {
			return !leftUnknown
		}
		leftName := strings.ToLower(items[left]["display_name"].(string))
		rightName := strings.ToLower(items[right]["display_name"].(string))
		if leftName != rightName {
			return leftName < rightName
		}
		return items[left]["model_id"].(string) < items[right]["model_id"].(string)
	})
	if reconciled != totals {
		return requestLedgerUsageResult{}, errors.New("usage groups do not reconcile with scope totals")
	}
	unknown := requestLedgerTotalsResult{}
	if group := groups[""]; group != nil {
		unknown = group.Totals
	}
	return requestLedgerUsageResult{Items: items, Totals: totals, Unknown: unknown}, nil
}

// containsValue reports whether values already holds candidate. The identity
// history lists are tiny (bounded by the model's rename history), so a linear
// scan keeps the read model allocation-free.
func containsValue(values []string, candidate string) bool {
	for _, value := range values {
		if value == candidate {
			return true
		}
	}
	return false
}
