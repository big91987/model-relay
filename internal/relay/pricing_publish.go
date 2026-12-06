package relay

import (
	"database/sql"
	"time"
)

// pricePublishInput is the decoded body of a price publication.
type pricePublishInput struct {
	Effective string          `json:"effective_at"`
	Prices    []PriceSnapshot `json:"prices"`
}

// pricePublishResult is the operation's decided transport-independent outcome.
type pricePublishResult struct {
	Status int
	Code   string
	Body   map[string]any
}

func pricePublishFailure(status int, code string) pricePublishResult {
	return pricePublishResult{Status: status, Code: code}
}

// publishPrices owns the complete price-publication rule: quote completeness,
// tenant-rate consistency, candidate correspondence, effective time, idempotency
// and the atomic write. The console transport only decodes the body, passes the
// parsed idempotency key and path, and maps the result to an HTTP response.
// Rejections return before commit; the caller's deferred rollback discards any
// rows already written in this transaction.
func publishPrices(transaction *sql.Tx, principal Principal, requestPath, operationKey, alias string, input pricePublishInput, now time.Time) pricePublishResult {
	if len(input.Prices) == 0 || len(input.Prices) > 100 {
		return pricePublishFailure(400, "invalid_prices")
	}
	effectiveText := input.Effective
	if effectiveText == "" {
		effectiveText = now.Format(time.RFC3339Nano)
	}
	effective, err := time.Parse(time.RFC3339Nano, effectiveText)
	if err != nil {
		return pricePublishFailure(400, "invalid_effective_at")
	}
	operation, prior, fingerprint, err := operationStartFor(transaction, principal.ID, operationKey, requestPath, "price.publish", input)
	if err != nil {
		return pricePublishFailure(409, err.Error())
	}
	if prior != "" {
		return pricePublishResult{Status: 200, Body: map[string]any{"id": prior, "already_applied": true}}
	}
	if effective.Before(now.Add(-time.Minute)) {
		return pricePublishFailure(400, "invalid_effective_at")
	}
	seen := map[int64]bool{}
	var candidates int
	if transaction.QueryRow("SELECT count(*) FROM route_candidates WHERE alias=?", alias).Scan(&candidates) != nil {
		return pricePublishFailure(503, "storage_unavailable")
	}
	if candidates != len(input.Prices) {
		return pricePublishFailure(400, "all_candidate_prices_required")
	}
	var kind string
	if transaction.QueryRow("SELECT kind FROM models WHERE alias=?", alias).Scan(&kind) != nil {
		return pricePublishFailure(404, "not_found")
	}
	for _, price := range input.Prices {
		if seen[price.Upstream] {
			return pricePublishFailure(400, "duplicate_price")
		}
		seen[price.Upstream] = true
		if kind == endpointSpeech {
			// The speech row-shape/rate rule stays in speech_policy.go; the
			// publish operation only maps its public code.
			if code := speechPricePublishError(price, input.Prices[0]); code != "" {
				return pricePublishFailure(400, code)
			}
		} else {
			if price.CostCharacters != nil || price.FeeCharacters != nil {
				return pricePublishFailure(400, "invalid_prices")
			}
			if price.FeeIn != input.Prices[0].FeeIn || price.FeeOut != input.Prices[0].FeeOut {
				return pricePublishFailure(400, "tenant_rates_must_match")
			}
			for _, rate := range []int64{price.CostIn, price.CostOut, price.FeeIn, price.FeeOut} {
				if rate < 0 || rate > 1000000000000 {
					return pricePublishFailure(400, "invalid_rate")
				}
			}
		}
		price.ID = randomSecret(16)
		var sourceExecution, candidateExecution int64
		if transaction.QueryRow("SELECT u.execution_revision,c.execution_revision FROM route_candidates c JOIN upstream u ON u.id=c.upstream_id WHERE c.alias=? AND c.upstream_id=?", alias, price.Upstream).Scan(&sourceExecution, &candidateExecution) != nil {
			return pricePublishFailure(400, "route_candidate_required")
		}
		var costCharacters, feeCharacters any
		if price.CostCharacters != nil {
			costCharacters = *price.CostCharacters
		}
		if price.FeeCharacters != nil {
			feeCharacters = *price.FeeCharacters
		}
		if _, err := transaction.Exec("INSERT INTO prices(id,alias,upstream_id,effective,cost_input,cost_output,tenant_input,tenant_output,upstream_execution,candidate_execution,cost_characters,tenant_characters) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)", price.ID, alias, price.Upstream, effective.UTC().Format(time.RFC3339Nano), price.CostIn, price.CostOut, price.FeeIn, price.FeeOut, sourceExecution, candidateExecution, costCharacters, feeCharacters); err != nil {
			return pricePublishFailure(503, "storage_unavailable")
		}
	}
	unit := kindRateUnit(kind)
	if operationFinish(transaction, principal.ID, operation, fingerprint, "price.publish", alias, "") != nil || transaction.Commit() != nil {
		return pricePublishFailure(503, "storage_unavailable")
	}
	return pricePublishResult{Status: 201, Body: map[string]any{"id": alias, "currency": "USD", "unit": unit}}
}
