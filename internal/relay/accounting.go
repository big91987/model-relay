package relay

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type ResourceLimits struct {
	Calls       *int64 `json:"calls"`
	RPM         *int64 `json:"rpm"`
	TPM         *int64 `json:"tpm"`
	Concurrency *int64 `json:"concurrency"`
	Budget      *int64 `json:"budget_micro_usd"`
	Hard        bool   `json:"hard"`
	Revision    int64  `json:"revision"`
}

type ResourceUsage struct {
	Calls       int64 `json:"calls"`
	RPM         int64 `json:"rpm"`
	TPM         int64 `json:"tpm"`
	Concurrency int64 `json:"concurrency"`
	Fee         int64 `json:"fee_micro_usd,string"`
	Reserved    int64 `json:"reserved_micro_usd,string"`
	Pending     int64 `json:"pending"`
}

type PriceSnapshot struct {
	Upstream int64  `json:"upstream_id"`
	ID       string `json:"price_id"`
	CostIn   int64  `json:"cost_input_rate"`
	CostOut  int64  `json:"cost_output_rate"`
	FeeIn    int64  `json:"tenant_input_rate"`
	FeeOut   int64  `json:"tenant_output_rate"`
	Input    int64  `json:"max_input"`
	Output   int64  `json:"max_output"`
	// Character rates exist only on speech price rows; token rows keep them
	// nil so the published JSON shape and the token read models are unchanged.
	CostCharacters *int64 `json:"cost_character_rate,omitempty"`
	FeeCharacters  *int64 `json:"tenant_character_rate,omitempty"`
}

func (price PriceSnapshot) MarshalJSON() ([]byte, error) {
	value := map[string]any{"upstream_id": price.Upstream, "price_id": price.ID, "cost_input_rate": strconv.FormatInt(price.CostIn, 10), "cost_output_rate": strconv.FormatInt(price.CostOut, 10), "tenant_input_rate": strconv.FormatInt(price.FeeIn, 10), "tenant_output_rate": strconv.FormatInt(price.FeeOut, 10), "max_input": price.Input, "max_output": price.Output}
	if price.CostCharacters != nil {
		value["cost_character_rate"] = strconv.FormatInt(*price.CostCharacters, 10)
	}
	if price.FeeCharacters != nil {
		value["tenant_character_rate"] = strconv.FormatInt(*price.FeeCharacters, 10)
	}
	return json.Marshal(value)
}

func microCharge(input, output, inputRate, outputRate int64) (int64, error) {
	return microAmount(input, output, inputRate, outputRate, 500000)
}

func microReserve(input, output, inputRate, outputRate int64) (int64, error) {
	return microAmount(input, output, inputRate, outputRate, 999999)
}

func microAmount(input, output, inputRate, outputRate, rounding int64) (int64, error) {
	if input < 0 || output < 0 || inputRate < 0 || outputRate < 0 {
		return 0, errors.New("invalid_amount")
	}
	amount := new(big.Int).Mul(big.NewInt(input), big.NewInt(inputRate))
	amount.Add(amount, new(big.Int).Mul(big.NewInt(output), big.NewInt(outputRate)))
	amount.Add(amount, big.NewInt(rounding))
	amount.Div(amount, big.NewInt(1000000))
	if !amount.IsInt64() {
		return 0, errors.New("amount_overflow")
	}
	return amount.Int64(), nil
}

func limitsFor(transaction *sql.Tx, ownerType, ownerID string) (ResourceLimits, error) {
	var value ResourceLimits
	err := transaction.QueryRow("SELECT calls,rpm,tpm,concurrency,budget,hard,revision FROM resource_limits WHERE owner_type=? AND owner_id=?", ownerType, ownerID).Scan(&value.Calls, &value.RPM, &value.TPM, &value.Concurrency, &value.Budget, &value.Hard, &value.Revision)
	if errors.Is(err, sql.ErrNoRows) {
		return ResourceLimits{Hard: true}, nil
	}
	return value, err
}

// usageNeeds is the set of usage dimensions one caller actually decides on.
// Admission only reads a dimension whose limit or budget is configured and,
// for token/fee dimensions, only when the request carries the matching unit.
// The management read keeps the full set so its published usage is unchanged.
type usageNeeds struct {
	calls       bool
	rpm         bool
	tokens      bool
	concurrency bool
	fee         bool
	pending     bool
}

// fullUsageNeeds is the original usageFor contract: every dimension the
// management read model publishes.
var fullUsageNeeds = usageNeeds{calls: true, rpm: true, tokens: true, concurrency: true, fee: true, pending: true}

// admissionUsageNeeds derives the dimensions admitReservation must read for one
// owner. A nil limit never rejects, so its dimension is never queried. A zero
// budget rejects unconditionally before any usage matters, matching the
// original check order. Tokens is nil for character-metred capabilities, so
// TPM is never read for them.
func admissionUsageNeeds(limits ResourceLimits, tokens *int64) usageNeeds {
	return usageNeeds{
		calls:       limits.Calls != nil,
		rpm:         limits.RPM != nil,
		tokens:      tokens != nil && limits.TPM != nil,
		concurrency: limits.Concurrency != nil,
		fee:         limits.Budget != nil && *limits.Budget != 0,
	}
}

// usageFor keeps its published semantics: the management read model asks for
// every dimension and receives exactly the values the original aggregate
// produced.
func usageFor(transaction *sql.Tx, ownerType, ownerID, period, minute string) (ResourceUsage, error) {
	return readUsage(transaction, ownerType, ownerID, period, minute, fullUsageNeeds)
}

// usageSQLSet holds the single source of each usage-read statement for one
// owner type. readUsage consumes it and the plan regression test explains the
// same strings, so a shape change cannot leave the evidence behind.
type usageSQLSet struct {
	calls, rpm, held, tokens, fee, corrections, legacy string
}

func usageSQL(ownerType string) usageSQLSet {
	column, suffix := "tenant_id", "tenant"
	if ownerType == "key" {
		column, suffix = "key_id", "key"
	}
	return usageSQLSet{
		calls:       "SELECT count(*) FROM admissions INDEXED BY admissions_" + suffix + "_period WHERE " + column + "=? AND period=?",
		rpm:         "SELECT count(*) FROM admissions INDEXED BY admissions_" + suffix + "_minute WHERE " + column + "=? AND minute=?",
		held:        "SELECT coalesce(sum(CASE WHEN running=1 THEN 1 ELSE 0 END),0),coalesce(sum(tokens_reserved),0),coalesce(sum(fee_reserved),0),coalesce(sum(pending),0) FROM admissions INDEXED BY admissions_" + suffix + "_held WHERE " + column + "=? AND (running=1 OR pending>0 OR tokens_reserved>0 OR fee_reserved>0)",
		tokens:      "SELECT coalesce(sum(c.input_tokens+c.output_tokens),0) FROM admissions a INDEXED BY admissions_" + suffix + "_minute CROSS JOIN charge_entries c ON c.request_id=a.request_id WHERE a." + column + "=? AND a.minute=?",
		fee:         "SELECT coalesce(sum(c.fee),0) FROM admissions a INDEXED BY admissions_" + suffix + "_period CROSS JOIN charge_entries c ON c.request_id=a.request_id WHERE a." + column + "=? AND c.period=?",
		corrections: "SELECT coalesce(sum(c.amount),0) FROM bills b CROSS JOIN bill_corrections c INDEXED BY bill_corrections_bill ON c.bill_id=b.id WHERE b.tenant_id=? AND c.period=?",
		legacy:      "SELECT coalesce(sum(CASE WHEN l.period=? THEN 1 ELSE 0 END),0),coalesce(sum(CASE WHEN substr(r.time,1,16)=? THEN 1 ELSE 0 END),0) FROM legacy_pending l INDEXED BY legacy_pending_unresolved JOIN requests r ON r.id=l.request_id JOIN key_controls c ON c.key_id=r.key_id WHERE l.resolved=0 AND c." + column + "=?",
	}
}

// admissionClockSQL is the single admission-clock read. The sort key
// julianday(accepted) is unchanged from the pre-index implementation; the
// expression index lets SQLite return the maximum without a table scan whose
// cost grows with every accepted request.
const admissionClockSQL = "SELECT accepted FROM admissions INDEXED BY admissions_clock ORDER BY julianday(accepted) DESC LIMIT 1"

// pendingFeeBlock statements keep the post-#186 ownership rules and read the
// same rows as before; schema 13 only supplies partial indexes for them.
const (
	pendingLegacyTenantSQL    = "SELECT count(*) FROM legacy_pending l JOIN requests r ON r.id=l.request_id JOIN key_controls c ON c.key_id=r.key_id WHERE l.resolved=0 AND c.tenant_id=?"
	pendingLegacyKeySQL       = "SELECT count(*) FROM legacy_pending l JOIN requests r ON r.id=l.request_id JOIN key_controls c ON c.key_id=r.key_id WHERE l.resolved=0 AND c.key_id=?"
	pendingUnboundedTenantSQL = "SELECT count(*) FROM admissions a JOIN request_prices p ON p.request_id=a.request_id WHERE a.tenant_id=? AND a.pending>0 AND (p.max_input=0 OR p.max_output=0)"
	pendingUnboundedKeySQL    = "SELECT count(*) FROM admissions a JOIN request_prices p ON p.request_id=a.request_id WHERE a.key_id=? AND a.pending>0 AND (p.max_input=0 OR p.max_output=0)"
)

// readUsage reads only the requested dimensions with the schema 13 indexes.
// Each statement is scoped to one owner, so its cost follows that owner's
// current period/minute rows instead of the whole history. INDEXED BY pins the
// plan; the index set is validated on open, so a missing index is an open-time
// failure rather than a silent regression to a table scan.
func readUsage(transaction *sql.Tx, ownerType, ownerID, period, minute string, needs usageNeeds) (ResourceUsage, error) {
	query := usageSQL(ownerType)
	var value ResourceUsage
	if needs.calls {
		if err := transaction.QueryRow(query.calls, ownerID, period).Scan(&value.Calls); err != nil {
			return value, err
		}
	}
	if needs.rpm {
		if err := transaction.QueryRow(query.rpm, ownerID, minute).Scan(&value.RPM); err != nil {
			return value, err
		}
	}
	if needs.concurrency || needs.tokens || needs.fee || needs.pending {
		var running, reservedTokens, reservedFee, pending int64
		if err := transaction.QueryRow(query.held, ownerID).Scan(&running, &reservedTokens, &reservedFee, &pending); err != nil {
			return value, err
		}
		// Rows excluded by the partial index carry zero in all four columns, so
		// these sums equal the whole-owner sums the original aggregate produced.
		if needs.concurrency {
			value.Concurrency = running
		}
		if needs.tokens {
			value.TPM += reservedTokens
		}
		if needs.fee {
			value.Reserved = reservedFee
		}
		if needs.pending {
			value.Pending = pending
		}
	}
	if needs.tokens {
		var knownTokens int64
		if err := transaction.QueryRow(query.tokens, ownerID, minute).Scan(&knownTokens); err != nil {
			return value, err
		}
		value.TPM += knownTokens
	}
	if needs.fee {
		var fee int64
		if err := transaction.QueryRow(query.fee, ownerID, period).Scan(&fee); err != nil {
			return value, err
		}
		value.Fee = fee
		if ownerType == "tenant" {
			var adjustment int64
			if err := transaction.QueryRow(query.corrections, ownerID, period).Scan(&adjustment); err != nil {
				return value, err
			}
			value.Fee += adjustment
		}
	}
	if needs.calls || needs.rpm {
		var legacyCalls, legacyRPM int64
		if transaction.QueryRow(query.legacy, period, minute, ownerID).Scan(&legacyCalls, &legacyRPM) != nil {
			return value, errors.New("historical usage scan failed")
		}
		value.Calls += legacyCalls
		value.RPM += legacyRPM
	}
	return value, nil
}

// feeBudgetScope reports the one scope whose hard fee budget the unresolved
// unknown fees can actually exhaust: the shared tenant budget first, then this
// key's own budget. Soft budgets and TPM never own the pending block.
func feeBudgetScope(tenant, key ResourceLimits) string {
	switch {
	case tenant.Hard && tenant.Budget != nil:
		return "tenant"
	case key.Hard && key.Budget != nil:
		return "key"
	default:
		return ""
	}
}

// pendingFeeBlock reports the scope-qualified rejection code when an
// unresolved unknown fee exists inside the scope that would have to pay for
// it. It reads the same ownership `usageFor` exposes: admissions rows carry
// their own tenant_id/key_id, and historical pending rows are attributed by
// the request key's current key_controls ownership, never by the migration
// placeholder in legacy_pending.tenant_id.
func pendingFeeBlock(transaction *sql.Tx, scope, tenantID, keyID string) (string, error) {
	if scope == "" {
		return "", nil
	}
	legacyQuery, admissionQuery, id := pendingLegacyKeySQL, pendingUnboundedKeySQL, keyID
	if scope == "tenant" {
		legacyQuery, admissionQuery, id = pendingLegacyTenantSQL, pendingUnboundedTenantSQL, tenantID
	}
	var pending int
	if err := transaction.QueryRow(legacyQuery, id).Scan(&pending); err != nil {
		return "", err
	}
	if pending > 0 {
		return scope + "_historical_usage_pending", nil
	}
	if err := transaction.QueryRow(admissionQuery, id).Scan(&pending); err != nil {
		return "", err
	}
	if pending > 0 {
		return scope + "_unbounded_usage_pending", nil
	}
	return "", nil
}

func overLimit(limit *int64, used, additional int64) bool {
	return limit != nil && (used > *limit || additional > *limit-used)
}

// reservationFee is the single monetary rule that converts a capability's
// metered units into the micro-USD an admission reserves. Token metering passes
// its input and output bounds with both tenant rates; character metering passes
// the character count in the input position with a zero output rate. Both
// capabilities therefore feed admitReservation through the same computation
// instead of each owning its own fee derivation.
func reservationFee(input, output, inputRate, outputRate int64) (int64, error) {
	return microReserve(input, output, inputRate, outputRate)
}

// admitCharacterReservation adapts a character-metred request to the single
// admission gate. The character count and the published tenant character rate
// are stated here once, the reserved fee comes from the shared reservationFee
// rule, and no token reservation is passed so TPM never constrains speech. The
// tenant/key limit decision and the admissions row remain admitReservation's.
func admitCharacterReservation(transaction *sql.Tx, requestID, tenantID, keyID string, characters, feeRate int64, now time.Time) (string, int) {
	fee, err := reservationFee(characters, 0, feeRate, 0)
	if err != nil {
		return "amount_overflow", 503
	}
	return admitReservation(transaction, admissionRequest{
		RequestID: requestID,
		TenantID:  tenantID,
		KeyID:     keyID,
		Tokens:    nil,
		Fee:       fee,
		Accepted:  now,
	})
}

// admissionTenant resolves the tenant a key belongs to and whether that tenant
// is currently active. The token gateway reads it before price resolution and
// the shared admission gate re-uses the same active rule for every capability.
func admissionTenant(transaction *sql.Tx, keyID string) (string, bool, error) {
	var tenantID string
	var active bool
	err := transaction.QueryRow("SELECT c.tenant_id,t.active FROM key_controls c JOIN tenants t ON t.id=c.tenant_id WHERE c.key_id=?", keyID).Scan(&tenantID, &active)
	return tenantID, active, err
}

func admissionTenantActive(transaction *sql.Tx, tenantID string) (bool, error) {
	var active bool
	err := transaction.QueryRow("SELECT active FROM tenants WHERE id=?", tenantID).Scan(&active)
	return active, err
}

// admissionRequest is one reservation request: the request/key it belongs to,
// the reserved amounts and the admission timestamp. Tokens is nil for a
// capability metered in a non-token unit (speech characters), so TPM never
// constrains it.
type admissionRequest struct {
	RequestID string
	TenantID  string
	KeyID     string
	Tokens    *int64
	Fee       int64
	Accepted  time.Time
}

// admitReservation is the single owner of the tenant/key admission gate and
// the admission row write. The token gateway and the character-metered speech
// capability both call it, so tenant activation, calls, RPM, TPM, concurrency,
// hard budget and the admission insert are defined exactly once.
func admitReservation(transaction *sql.Tx, request admissionRequest) (string, int) {
	active, err := admissionTenantActive(transaction, request.TenantID)
	if err != nil {
		return "storage_unavailable", 503
	}
	if !active {
		return "tenant_paused", 403
	}
	period, minute := request.Accepted.Format("2006-01"), request.Accepted.Format("2006-01-02T15:04")
	for _, owner := range []struct {
		kind, id string
	}{{"tenant", request.TenantID}, {"key", request.KeyID}} {
		limits, err := limitsFor(transaction, owner.kind, owner.id)
		if err != nil {
			return "storage_unavailable", 503
		}
		used, err := readUsage(transaction, owner.kind, owner.id, period, minute, admissionUsageNeeds(limits, request.Tokens))
		if err != nil {
			return "storage_unavailable", 503
		}
		if overLimit(limits.Calls, used.Calls, 1) {
			return owner.kind + "_calls_exceeded", 429
		}
		if overLimit(limits.RPM, used.RPM, 1) {
			return owner.kind + "_rpm_exceeded", 429
		}
		if request.Tokens != nil && overLimit(limits.TPM, used.TPM, *request.Tokens) {
			return owner.kind + "_tpm_exceeded", 429
		}
		if overLimit(limits.Concurrency, used.Concurrency, 1) {
			return owner.kind + "_concurrency_exceeded", 429
		}
		if limits.Budget != nil && (*limits.Budget == 0 || limits.Hard && overLimit(limits.Budget, used.Fee+used.Reserved, request.Fee)) {
			return owner.kind + "_budget_exceeded", 429
		}
	}
	var tokensReserved int64
	if request.Tokens != nil {
		tokensReserved = *request.Tokens
	}
	if _, err := transaction.Exec("INSERT INTO admissions(request_id,tenant_id,key_id,period,minute,accepted,running,tokens_reserved,fee_reserved,pending) VALUES(?,?,?,?,?,?,1,?,?,0)", request.RequestID, request.TenantID, request.KeyID, period, minute, request.Accepted.Format(time.RFC3339Nano), tokensReserved, request.Fee); err != nil {
		return "storage_unavailable", 503
	}
	return "", 0
}

// generationOperation reads the key-scoped idempotency claim shared by the
// gateway and the speech capability. A hit with the same fingerprint returns
// the prior request id; a differing fingerprint is an explicit conflict; a miss
// returns "".
func generationOperation(transaction *sql.Tx, keyID, operation string, fingerprint []byte) (string, error) {
	var saved []byte
	var requestID string
	err := transaction.QueryRow("SELECT fingerprint,request_id FROM generation_operations WHERE key_id=? AND operation=?", keyID, operation).Scan(&saved, &requestID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !bytes.Equal(saved, fingerprint) {
		return "", errors.New("idempotency_conflict")
	}
	return requestID, nil
}

// claimGenerationOperation writes the key-scoped claim in the caller's
// transaction. A concurrent first submit loses the primary-key race and re-reads
// the winner instead of calling the provider twice.
func claimGenerationOperation(transaction *sql.Tx, keyID, operation string, fingerprint []byte, requestID string) error {
	_, err := transaction.Exec("INSERT INTO generation_operations VALUES(?,?,?,?)", keyID, operation, fingerprint, requestID)
	return err
}

// rpmRetryAfter converts the acceptance clock's minute window into a client
// wait measured on the server's actual wall clock. The window end comes from
// the effective clock used by admission (which the clock hold-forward rule can
// push ahead of wall time); the remaining duration is measured against wall
// time so that a client waiting this many seconds never lands before the
// window actually ends. It rounds up and never returns less than one second.
func rpmRetryAfter(accepted, wall time.Time) int {
	windowEnd := accepted.UTC().Truncate(time.Minute).Add(time.Minute)
	if !wall.Before(windowEnd) {
		return 1
	}
	seconds := int((windowEnd.Sub(wall) + time.Second - 1) / time.Second)
	if seconds < 1 {
		return 1
	}
	return seconds
}

func admissionClock(transaction *sql.Tx, now time.Time) time.Time {
	var latest sql.NullString
	// The sort key is unchanged (julianday(accepted)); the expression index
	// answers the descending order without scanning and sorting every
	// admission the installation has ever accepted.
	if transaction.QueryRow(admissionClockSQL).Scan(&latest) == nil && latest.Valid {
		parsed, err := time.Parse(time.RFC3339Nano, latest.String)
		if err == nil && parsed.After(now) {
			return parsed
		}
	}
	return now
}

// admit keeps the public Bearer contract: the original credential is
// re-derived inside the admission transaction and must still resolve to the
// same key. The console playground path supplies its own transaction-scoped
// confirmation through admitWith instead.
func (store *Store) admit(record Record, snapshot routeSnapshot, contract endpointContract, payload map[string]json.RawMessage, request *http.Request) (string, int, string, int) {
	credential := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
	return store.admitWith(record, snapshot, contract, payload, request, func(transaction *sql.Tx) bool {
		keyID, valid := generationIdentity(transaction, credential, store.now())
		return valid && keyID == record.KeyID
	})
}

func (store *Store) admitWith(record Record, snapshot routeSnapshot, contract endpointContract, payload map[string]json.RawMessage, request *http.Request, confirm func(*sql.Tx) bool) (string, int, string, int) {
	if store.advanceClock() != nil {
		return "storage_unavailable", 503, "", 0
	}
	transaction, err := store.DB.Begin()
	if err != nil {
		return "storage_unavailable", 503, "", 0
	}
	defer transaction.Rollback()
	var currentlyAuthorized int
	if confirm == nil || !confirm(transaction) {
		return "unauthorized", 401, "", 0
	}
	if transaction.QueryRow("SELECT count(*) FROM "+modelGrantJoin+" WHERE k.key_id=? AND k.alias=?", record.KeyID, record.Alias).Scan(&currentlyAuthorized) != nil {
		return "storage_unavailable", 503, "", 0
	}
	if currentlyAuthorized != 1 {
		return "model_forbidden", 403, "", 0
	}
	operation := request.Header.Get("Idempotency-Key")
	var fingerprint []byte
	if operation != "" {
		if !validName(operation) {
			return "invalid_idempotency_key", 400, "", 0
		}
		encoded, err := json.Marshal(payload)
		if err != nil {
			return "invalid_request", 400, "", 0
		}
		fingerprint = digest(string(encoded))
		prior, err := generationOperation(transaction, record.KeyID, operation, fingerprint)
		if err != nil {
			if err.Error() == "idempotency_conflict" {
				return "idempotency_conflict", 409, "", 0
			}
			return "storage_unavailable", 503, "", 0
		}
		if prior != "" {
			return "logical_call_already_exists", 409, prior, 0
		}
	}
	var tenantID string
	tenantID, active, err := admissionTenant(transaction, record.KeyID)
	if err != nil {
		return "storage_unavailable", 503, "", 0
	}
	if !active {
		return "tenant_paused", 403, "", 0
	}
	tenantLimit, err := limitsFor(transaction, "tenant", tenantID)
	if err != nil {
		return "storage_unavailable", 503, "", 0
	}
	keyLimit, err := limitsFor(transaction, "key", record.KeyID)
	if err != nil {
		return "storage_unavailable", 503, "", 0
	}
	bounded := tenantLimit.TPM != nil || keyLimit.TPM != nil || tenantLimit.Hard && tenantLimit.Budget != nil || keyLimit.Hard && keyLimit.Budget != nil
	// Unresolved unknown fees only block the hard fee budget they could
	// actually exhaust: the shared tenant budget first, otherwise this key's
	// own budget. TPM and soft budgets never own the pending block.
	if scope := feeBudgetScope(tenantLimit, keyLimit); scope != "" {
		code, err := pendingFeeBlock(transaction, scope, tenantID, record.KeyID)
		if err != nil {
			return "storage_unavailable", 503, "", 0
		}
		if code != "" {
			return code, 503, "", 0
		}
	}
	now := admissionClock(transaction, store.now())
	prices := []PriceSnapshot{}
	for _, candidate := range snapshot.Model.Candidates {
		upstream := snapshot.Upstreams[candidate.UpstreamID]
		if !candidate.Enabled || !upstream.Enabled {
			continue
		}
		value := PriceSnapshot{Upstream: candidate.UpstreamID}
		err := transaction.QueryRow("SELECT id,cost_input,cost_output,tenant_input,tenant_output FROM prices WHERE alias=? AND upstream_id=? AND upstream_execution=? AND candidate_execution=? AND julianday(effective)<=julianday(?) ORDER BY julianday(effective) DESC,id DESC LIMIT 1", record.Alias, candidate.UpstreamID, upstream.ExecutionRevision, candidate.ExecutionRevision, now.Format(time.RFC3339Nano)).Scan(&value.ID, &value.CostIn, &value.CostOut, &value.FeeIn, &value.FeeOut)
		var legacy bool
		if transaction.QueryRow("SELECT legacy FROM key_controls WHERE key_id=?", record.KeyID).Scan(&legacy) != nil {
			return "storage_unavailable", 503, "", 0
		}
		if errors.Is(err, sql.ErrNoRows) && legacy && !bounded {
			value.ID = "legacy_unpriced"
		} else if err != nil {
			return "price_not_ready", 503, "", 0
		}
		var evidence string
		err = transaction.QueryRow("SELECT max_input,max_output,evidence FROM model_bounds WHERE alias=? AND upstream_id=? AND upstream_execution=? AND candidate_execution=?", record.Alias, candidate.UpstreamID, upstream.ExecutionRevision, candidate.ExecutionRevision).Scan(&value.Input, &value.Output, &evidence)
		if err != nil && (!errors.Is(err, sql.ErrNoRows) || bounded) {
			return "trusted_bound_required", 503, "", 0
		}
		if bounded {
			if evidence == "" || value.Input <= 0 || value.Output <= 0 {
				return "trusted_bound_required", 503, "", 0
			}
			var alternatives int64 = 1
			if raw := payload["n"]; raw != nil {
				if json.Unmarshal(raw, &alternatives) != nil || alternatives != 1 {
					return "unsupported_bounded_request", 400, "", 0
				}
			}
		}
		prices = append(prices, value)
	}
	if len(prices) == 0 {
		return "upstream_unavailable", 503, "", 0
	}
	if bounded {
		// The endpoint contract owns the bounded request rule: chat enforces a
		// trusted output cap, embeddings only its field whitelist.
		maximumOutput := prices[0].Output
		for _, price := range prices {
			maximumOutput = min(maximumOutput, price.Output)
		}
		if !contract.boundedInput(payload, maximumOutput) {
			return "unsupported_bounded_request", 400, "", 0
		}
	}
	tokenBounds, feeBounds := []int64{}, []int64{}
	for _, price := range prices {
		// The contract's output reserve is zero for embeddings, so the
		// reservation holds the input bound only; settlement refines it
		// against reported usage.
		reservedOutput := contract.reserveOutput(price.Output)
		fee, err := reservationFee(price.Input, reservedOutput, price.FeeIn, price.FeeOut)
		if err != nil || price.Input > 1000000000 || price.Output > 1000000000 {
			return "amount_overflow", 503, "", 0
		}
		tokenBounds = append(tokenBounds, price.Input+reservedOutput)
		feeBounds = append(feeBounds, fee)
	}
	if operation != "" {
		if claimGenerationOperation(transaction, record.KeyID, operation, fingerprint, record.ID) != nil {
			return "storage_unavailable", 503, "", 0
		}
	}
	sort.Slice(tokenBounds, func(left, right int) bool { return tokenBounds[left] > tokenBounds[right] })
	sort.Slice(feeBounds, func(left, right int) bool { return feeBounds[left] > feeBounds[right] })
	var tokensReserved, feeReserved int64
	for index := 0; index < len(tokenBounds) && index < 3; index++ {
		tokensReserved += tokenBounds[index]
		feeReserved += feeBounds[index]
	}
	if code, status := admitReservation(transaction, admissionRequest{
		RequestID: record.ID,
		TenantID:  tenantID,
		KeyID:     record.KeyID,
		Tokens:    &tokensReserved,
		Fee:       feeReserved,
		Accepted:  now,
	}); code != "" {
		retryAfter := 0
		switch code {
		case "tenant_rpm_exceeded", "key_rpm_exceeded":
			retryAfter = rpmRetryAfter(now, store.wallTime())
		}
		return code, status, "", retryAfter
	}
	for _, price := range prices {
		if _, err := transaction.Exec("INSERT INTO request_prices(request_id,upstream_id,price_id,cost_input,cost_output,tenant_input,tenant_output,max_input,max_output,cost_characters,tenant_characters) VALUES(?,?,?,?,?,?,?,?,?,NULL,NULL)", record.ID, price.Upstream, price.ID, price.CostIn, price.CostOut, price.FeeIn, price.FeeOut, price.Input, price.Output); err != nil {
			return "storage_unavailable", 503, "", 0
		}
	}
	if transaction.Commit() != nil {
		return "storage_unavailable", 503, "", 0
	}
	return "", 200, "", 0
}

func boundedPayload(payload map[string]json.RawMessage, maximumOutput int64) bool {
	allowed := map[string]bool{"model": true, "messages": true, "stream": true, "stream_options": true, "max_tokens": true, "max_completion_tokens": true, "n": true, "temperature": true, "top_p": true, "seed": true, "stop": true}
	for field := range payload {
		if !allowed[field] {
			return false
		}
	}
	var messages []map[string]json.RawMessage
	if json.Unmarshal(payload["messages"], &messages) != nil || len(messages) == 0 {
		return false
	}
	for _, message := range messages {
		var role, content string
		if len(message) != 2 || json.Unmarshal(message["role"], &role) != nil || json.Unmarshal(message["content"], &content) != nil || (role != "system" && role != "user" && role != "assistant") {
			return false
		}
	}
	if payload["max_tokens"] != nil && payload["max_completion_tokens"] != nil {
		return false
	}
	field := "max_tokens"
	if payload["max_completion_tokens"] != nil {
		field = "max_completion_tokens"
	}
	if raw := payload[field]; raw != nil {
		var requested int64
		return json.Unmarshal(raw, &requested) == nil && requested > 0 && requested <= maximumOutput
	}
	payload[field], _ = json.Marshal(maximumOutput)
	return true
}

func settleAdmission(transaction *sql.Tx, requestID string) error {
	var period string
	err := transaction.QueryRow("SELECT period FROM admissions WHERE request_id=?", requestID).Scan(&period)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := transaction.Query("SELECT a.ordinal,a.prompt_tokens,a.completion_tokens,a.total_tokens,coalesce(h.price_reference,p.price_id),coalesce(h.cost_input,p.cost_input),coalesce(h.cost_output,p.cost_output),coalesce(h.tenant_input,p.tenant_input),coalesce(h.tenant_output,p.tenant_output),p.max_input,p.max_output FROM request_attempts a JOIN request_prices p ON p.request_id=a.request_id AND p.upstream_id=a.upstream_id JOIN attempt_dispatches d ON d.request_id=a.request_id AND d.ordinal=a.ordinal LEFT JOIN historical_price_evidence h ON h.request_id=p.request_id AND h.upstream_id=p.upstream_id WHERE a.request_id=? AND d.possible=1 ORDER BY a.ordinal", requestID)
	if err != nil {
		return err
	}
	type attempted struct {
		ordinal              int
		input, output, total sql.NullInt64
		price                PriceSnapshot
	}
	values := []attempted{}
	for rows.Next() {
		var value attempted
		if rows.Scan(&value.ordinal, &value.input, &value.output, &value.total, &value.price.ID, &value.price.CostIn, &value.price.CostOut, &value.price.FeeIn, &value.price.FeeOut, &value.price.Input, &value.price.Output) != nil {
			rows.Close()
			return errors.New("attempt settlement scan failed")
		}
		values = append(values, value)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	var tokensHeld, feesHeld, pending int64
	for _, value := range values {
		var revision int64
		var evidence, reason string
		input, output := value.input.Int64, value.output.Int64
		reconciled := transaction.QueryRow("SELECT revision,input_tokens,output_tokens,reason,evidence FROM usage_reconciliations WHERE request_id=? AND ordinal=? ORDER BY revision DESC LIMIT 1", requestID, value.ordinal).Scan(&revision, &input, &output, &reason, &evidence)
		if reconciled != nil && !errors.Is(reconciled, sql.ErrNoRows) {
			return reconciled
		}
		knownInput := value.input.Valid || reconciled == nil
		knownOutput := value.output.Valid || reconciled == nil
		complete := reconciled == nil || value.total.Valid && knownInput && knownOutput && input <= 9223372036854775807-output && input+output == value.total.Int64
		if reconciled != nil && value.total.Valid && knownInput && knownOutput && !complete {
			knownInput = false
			knownOutput = false
		}
		if !knownInput {
			input = 0
			tokensHeld += value.price.Input
		}
		if !knownOutput {
			output = 0
			tokensHeld += value.price.Output
		}
		cost, err := microCharge(input, output, value.price.CostIn, value.price.CostOut)
		if err != nil {
			return err
		}
		fee, err := microCharge(input, output, value.price.FeeIn, value.price.FeeOut)
		if err != nil {
			return err
		}
		if value.price.ID == "legacy_unpriced" || !complete || !knownInput || !knownOutput {
			pending++
			unknownInput, unknownOutput := int64(0), int64(0)
			if !knownInput {
				unknownInput = value.price.Input
			}
			if !knownOutput {
				unknownOutput = value.price.Output
			}
			if !complete && knownInput && knownOutput {
				unknownInput = max(value.price.Input-input, 0)
				unknownOutput = max(value.price.Output-output, 0)
				tokensHeld += unknownInput + unknownOutput
			}
			heldTotal, err := microReserve(input+unknownInput, output+unknownOutput, value.price.FeeIn, value.price.FeeOut)
			if err != nil {
				return err
			}
			if heldTotal > fee {
				feesHeld += heldTotal - fee
			}
		}
		var priorCost, priorFee, priorInput, priorOutput int64
		if transaction.QueryRow("SELECT coalesce(sum(cost),0),coalesce(sum(fee),0),coalesce(sum(input_tokens),0),coalesce(sum(output_tokens),0) FROM charge_entries WHERE request_id=? AND ordinal=?", requestID, value.ordinal).Scan(&priorCost, &priorFee, &priorInput, &priorOutput) != nil {
			return errors.New("ledger scan failed")
		}
		var existing int
		if transaction.QueryRow("SELECT count(*) FROM charge_entries WHERE request_id=? AND ordinal=? AND revision=?", requestID, value.ordinal, revision).Scan(&existing) != nil {
			return errors.New("ledger source scan failed")
		}
		if existing == 0 {
			if _, err := transaction.Exec("INSERT INTO charge_entries(id,request_id,ordinal,revision,period,input_tokens,output_tokens,cost,fee,reason,evidence,characters) VALUES(?,?,?,?,?,?,?,?,?,?,?,0)", randomSecret(16), requestID, value.ordinal, revision, period, input-priorInput, output-priorOutput, cost-priorCost, fee-priorFee, reason, evidence); err != nil {
				return err
			}
		}
		if value.price.Input > 0 && (input > value.price.Input || output > value.price.Output) {
			if _, err := transaction.Exec("DELETE FROM model_bounds WHERE (alias,upstream_id) IN(SELECT r.alias,a.upstream_id FROM requests r JOIN request_attempts a ON a.request_id=r.id WHERE r.id=? AND a.ordinal=?)", requestID, value.ordinal); err != nil {
				return err
			}
		}
	}
	_, err = transaction.Exec("UPDATE admissions SET running=0,tokens_reserved=?,fee_reserved=?,pending=? WHERE request_id=?", tokensHeld, feesHeld, pending, requestID)
	return err
}
