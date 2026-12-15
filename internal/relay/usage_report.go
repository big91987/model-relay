package relay

// This file is the single owning module of the usage report: grouping the
// same-scope ledger settlement by stable model identity or stable application
// Key ID, folding each request into exactly one group and into the scope totals,
// reconciling the groups against those totals, ordering the published rows and
// finalizing the unknown/missing groups. The ledger module (ledger_export.go)
// owns the settlement projection and fee finality rule this file consumes; the
// identity module (model_identity.go) owns how a model snapshot is resolved,
// classified and labelled; key_identity.go owns the current safe Key name and
// lifecycle status. This file joins neither the models table nor the
// app_keys/key_controls tables, and restates no fee rule: the per-request scan
// is required precisely so one feeStatus call classifies every request once
// before it is folded, and it produces group status exactly once per identity
// rather than per row.
//
// console_reports.go only serializes this result. No other file may grow a
// second grouping, ordering or reconciliation rule;
// TestConsoleSummariesExportOwnershipContract pins that ownership.

import (
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
)

// Published grouping dimensions of the usage report.
const (
	usageGroupModel = "model"
	usageGroupKey   = "key"
)

// requestLedgerUsageGroup accumulates one stable identity group from the single
// per-request scan. Names and Aliases are the deduplicated request-time model
// history; the current model labels and status are filled from the identity
// module after the scan, from one configuration read per identity. Key groups
// accumulate the same totals keyed by the stable request Key ID and resolve
// their current name/status from key_identity.go after the scan.
type requestLedgerUsageGroup struct {
	ModelID               string
	KeyID                 string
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
// identity groups, the scope-wide totals and the explicit unknown identity
// summary, all derived from one predicate and one transaction snapshot by the
// owning modules.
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

// requestLedgerUsage reads the stable identity groups and the scope totals from
// one per-request scan inside one transaction snapshot. Every request is
// classified exactly once by the shared settlement projection and feeStatus
// rule and folded into exactly one group keyed by its requested model_id
// snapshot (group_by=model) or its stable requests.key_id (group_by=key), so
// renaming, aliasing, rotation, disabling or deleting configuration cannot
// split or duplicate history. Current labels and status come from the owning
// identity module after the scan, once per distinct identity. Group and totals
// are then reconciled field by field; a mismatch is an error and the adapter
// publishes no partial groups.
func requestLedgerUsage(transaction *sql.Tx, scope requestLedgerExportScope, groupBy string, now time.Time) (requestLedgerUsageResult, error) {
	if groupBy != usageGroupModel && groupBy != usageGroupKey {
		return requestLedgerUsageResult{}, errors.New("invalid usage grouping")
	}
	groups := map[string]*requestLedgerUsageGroup{}
	order := []string{}
	totals := requestLedgerTotalsResult{}
	err := scanRequestLedger(transaction, scope, func(row requestLedgerRow) error {
		key := row.ModelID
		if groupBy == usageGroupKey {
			key = row.KeyID
		}
		group := groups[key]
		if group == nil {
			group = &requestLedgerUsageGroup{Names: []string{}, Aliases: []string{}}
			if groupBy == usageGroupKey {
				group.KeyID = key
			} else {
				group.ModelID = key
			}
			groups[key] = group
			order = append(order, key)
		}
		group.Totals.accumulate(row.Settlement)
		totals.accumulate(row.Settlement)
		if groupBy == usageGroupKey {
			return nil
		}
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
		return nil
	})
	if err != nil {
		return requestLedgerUsageResult{}, err
	}
	if groupBy == usageGroupKey {
		return requestLedgerUsageKeys(transaction, groups, order, totals, now)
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

// requestLedgerUsageKeys finalizes the stable Key ID groups with the same
// reconciliation and ordering contract as the model report: current names and
// lifecycle statuses come from key_identity.go once per distinct Key ID, the
// unknown row (empty Key ID) has no name or Key ID and sorts last, known rows
// sort by lower-cased name then stable Key ID, and every group field must sum
// to the scope totals or the read fails without publishing partial groups.
func requestLedgerUsageKeys(transaction *sql.Tx, groups map[string]*requestLedgerUsageGroup, order []string, totals requestLedgerTotalsResult, now time.Time) (requestLedgerUsageResult, error) {
	ids := make([]string, 0, len(groups))
	seen := map[string]bool{}
	for _, key := range order {
		if key != "" && !seen[key] {
			seen[key] = true
			ids = append(ids, key)
		}
	}
	states, err := keyIdentityStates(transaction, ids, now)
	if err != nil {
		return requestLedgerUsageResult{}, err
	}
	items := make([]map[string]any, 0, len(groups))
	reconciled := requestLedgerTotalsResult{}
	for _, key := range order {
		group := groups[key]
		state := keyIdentityState{Status: keyStatusUnknown}
		if key != "" {
			if resolved, found := states[key]; found {
				state = resolved
			} else {
				state = keyIdentityState{Status: keyStatusMissing}
			}
		}
		item := group.Totals.response()
		item["key_id"] = key
		item["name"] = state.Name
		item["key_status"] = state.Status
		items = append(items, item)
		reconciled.add(group.Totals)
	}
	sort.SliceStable(items, func(left, right int) bool {
		leftUnknown := items[left]["key_status"] == keyStatusUnknown
		rightUnknown := items[right]["key_status"] == keyStatusUnknown
		if leftUnknown != rightUnknown {
			return !leftUnknown
		}
		leftName := strings.ToLower(items[left]["name"].(string))
		rightName := strings.ToLower(items[right]["name"].(string))
		if leftName != rightName {
			return leftName < rightName
		}
		return items[left]["key_id"].(string) < items[right]["key_id"].(string)
	})
	if reconciled != totals {
		return requestLedgerUsageResult{}, errors.New("usage key groups do not reconcile with scope totals")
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
