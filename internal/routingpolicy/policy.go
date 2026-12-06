// Package routingpolicy owns the gateway's selection algorithm and the
// in-process runtime state that feeds it (health cooldowns, weighted rotation,
// bounded latency exploration). It deliberately depends on no database, HTTP or
// relay package: callers load facts, call Select or ChooseLatency, and persist
// the returned decisions themselves.
package routingpolicy

import (
	"fmt"
	"sort"
	"time"
)

// LatencyTTL is the age bound for a latency sample. Selection and acceptance
// share this constant so the read and write rules cannot drift.
const LatencyTTL = 60 * time.Second

// LatencySample is one accepted first-byte/first-delta observation.
type LatencySample struct {
	Measured     time.Time
	Milliseconds float64
	Sequence     int64
}

// LatencyPool holds the samples for one candidate/stream/metric generation.
type LatencyPool struct {
	Samples  []LatencySample
	Sequence int64
	Expired  bool
}

// ExplorationState is the per-stream bounded exploration counter.
type ExplorationState struct {
	Counter uint64
	Last    map[int64]uint64
}

// Runtime is the selection state kept across requests for one model/config
// generation. The owning server protects it with its routing mutex.
type Runtime struct {
	Fingerprint string
	Current     map[int64]int
	Exploration map[bool]*ExplorationState
}

// Health is the last observed outcome for one candidate generation.
type Health struct {
	Sequence           int64
	InvalidatedThrough int64
	Cooldown           time.Time
	State              string
	Observed           time.Time
	CandidateRevision  int64
}

// Decision is the JSON shape persisted in request_route_decisions and returned
// by request detail. It is part of the external evidence contract.
type Decision struct {
	Round      int     `json:"selection_round"`
	UpstreamID int64   `json:"upstream_id"`
	Enabled    bool    `json:"snapshot_enabled"`
	Priority   int     `json:"snapshot_priority"`
	Weight     int     `json:"snapshot_weight"`
	Reason     string  `json:"reason"`
	Observed   string  `json:"observed_at"`
	Cooldown   *string `json:"cooldown_until"`
}

// Observation is the JSON shape persisted in route_selection_evidence.
type Observation struct {
	Round       int      `json:"selection_round"`
	UpstreamID  int64    `json:"upstream_id"`
	Strategy    string   `json:"strategy"`
	Metric      string   `json:"metric_name"`
	Algorithm   string   `json:"algorithm"`
	Generation  uint64   `json:"generation"`
	Reason      string   `json:"selection_reason"`
	State       string   `json:"sample_state"`
	Count       int      `json:"sample_count"`
	EWMA        *float64 `json:"ewma_ms"`
	Measured    *string  `json:"measured_at"`
	Age         *float64 `json:"age_ms"`
	TTL         int      `json:"ttl_seconds"`
	Exploration uint64   `json:"exploration_sequence"`
	Bound       int      `json:"exploration_bound"`
}

// Candidate carries the facts one selection round has already loaded about a
// configured candidate.
type Candidate struct {
	UpstreamID           int64
	RemoteModel          string
	ExecutionRevision    int64
	Enabled              bool
	Present              bool
	UpstreamEnabled      bool
	CredentialConfigured bool
	Priority             int
	Weight               int
	Tried                bool
	ConfigurationChanged bool
	Cooldown             *time.Time
}

// Input is one complete selection round.
type Input struct {
	Round        int
	Now          time.Time
	ModelEnabled bool
	Strategy     string
	Stream       bool
	Epoch        uint64
	Candidates   []Candidate
	Pools        map[int64]*LatencyPool
	Runtime      *Runtime
}

// Selection names the dispatched candidate. Upstream details stay with the
// caller that loaded them.
type Selection struct {
	UpstreamID         int64
	RemoteModel        string
	CandidateExecution int64
}

// Plan is the result of one selection round.
type Plan struct {
	Decisions    []Decision
	Observations []Observation
	Selected     *Selection
	CoolingUntil *time.Time
}

// Metric names the latency measure for a stream/non-stream call.
func Metric(stream bool) string {
	if stream {
		return "first_output_delta_ms"
	}
	return "response_body_first_byte_ms"
}

// Describe reports the pool state at now. It drops samples older than
// LatencyTTL; only the three most recent in-window samples are averaged, and
// fewer than three yields no score.
func (pool *LatencyPool) Describe(now time.Time) (state string, count int, ewma *float64, measured *string, age *float64) {
	if pool == nil {
		return "unknown", 0, nil, nil, nil
	}
	if len(pool.Samples) == 0 {
		if pool.Expired {
			return "expired", 0, nil, nil, nil
		}
		return "unknown", 0, nil, nil, nil
	}
	recent := pool.Samples[:0]
	for _, sample := range pool.Samples {
		age := now.Sub(sample.Measured)
		if age >= 0 && age <= LatencyTTL {
			recent = append(recent, sample)
		}
	}
	pool.Samples = recent
	pool.Expired = len(recent) == 0
	if pool.Expired {
		return "expired", 0, nil, nil, nil
	}
	average := recent[0].Milliseconds
	for _, sample := range recent[1:] {
		average = .25*sample.Milliseconds + .75*average
	}
	last := recent[len(recent)-1].Measured
	measured = stringPointer(last.UTC().Format(time.RFC3339Nano))
	ageValue := float64(now.Sub(last)) / float64(time.Millisecond)
	if len(recent) < 3 {
		return "insufficient", len(recent), nil, measured, &ageValue
	}
	return "ready", len(recent), &average, measured, &ageValue
}

func stringPointer(value string) *string { return &value }

// Select evaluates every candidate in the frozen order, keeps the highest
// priority eligible group, applies the generation fingerprint and weighted
// rotation, then lets the latency strategy refine the choice. It never reads or
// writes storage.
func Select(input Input) Plan {
	now := input.Now
	decisions := make([]Decision, 0, len(input.Candidates))
	eligible := []Candidate{}
	priority := -1
	var coolingUntil *time.Time
	for _, candidate := range input.Candidates {
		decision := Decision{Round: input.Round, UpstreamID: candidate.UpstreamID, Enabled: candidate.Enabled, Priority: candidate.Priority, Weight: candidate.Weight, Observed: now.UTC().Format(time.RFC3339Nano)}
		switch {
		case !input.ModelEnabled:
			decision.Reason = "disabled_model"
		case candidate.ConfigurationChanged:
			decision.Reason = "configuration_changed"
		case !candidate.UpstreamEnabled:
			decision.Reason = "disabled_upstream"
		case !candidate.Enabled || !candidate.Present:
			decision.Reason = "disabled_candidate"
		case !candidate.CredentialConfigured:
			decision.Reason = "credential_missing"
		case candidate.Cooldown != nil && candidate.Cooldown.After(now):
			decision.Reason = "cooling"
			until := candidate.Cooldown.UTC().Format(time.RFC3339Nano)
			decision.Cooldown = &until
			if coolingUntil == nil || candidate.Cooldown.Before(*coolingUntil) {
				copy := *candidate.Cooldown
				coolingUntil = &copy
			}
		case candidate.Tried:
			decision.Reason = "already_attempted"
		default:
			eligible = append(eligible, candidate)
			if candidate.Priority > priority {
				priority = candidate.Priority
			}
		}
		decisions = append(decisions, decision)
	}
	group := []Candidate{}
	for _, candidate := range eligible {
		if candidate.Priority == priority {
			group = append(group, candidate)
		}
	}
	sort.Slice(group, func(left, right int) bool { return group[left].UpstreamID < group[right].UpstreamID })
	fingerprint := ""
	for _, candidate := range group {
		fingerprint += fmt.Sprintf("%d/%d/%d/%d;", candidate.UpstreamID, candidate.Priority, candidate.Weight, candidate.ExecutionRevision)
	}
	runtime := input.Runtime
	if runtime.Fingerprint != fingerprint {
		runtime.Fingerprint = fingerprint
		runtime.Current = map[int64]int{}
		runtime.Exploration = nil
	}
	var selected *Candidate
	total := 0
	for _, candidate := range group {
		runtime.Current[candidate.UpstreamID] += candidate.Weight
		total += candidate.Weight
		if selected == nil || runtime.Current[candidate.UpstreamID] > runtime.Current[selected.UpstreamID] {
			copy := candidate
			selected = &copy
		}
	}
	if selected != nil {
		runtime.Current[selected.UpstreamID] -= total
	}
	selected, observations := ChooseLatency(runtime, group, input.Stream, input.Round, selected, decisions, input.Strategy, input.Epoch, input.Pools, now)
	for index := range decisions {
		if decisions[index].Reason != "" {
			continue
		}
		switch {
		case selected != nil && decisions[index].UpstreamID == selected.UpstreamID:
			decisions[index].Reason = "selected"
		case decisions[index].Priority < priority:
			decisions[index].Reason = "lower_priority"
		default:
			decisions[index].Reason = "not_selected_same_priority"
		}
	}
	for index := range observations {
		if observations[index].Reason == "not_selected" {
			observations[index].Reason = decisions[index].Reason
		}
	}
	plan := Plan{Decisions: decisions, Observations: observations, CoolingUntil: coolingUntil}
	if selected != nil {
		plan.Selected = &Selection{UpstreamID: selected.UpstreamID, RemoteModel: selected.RemoteModel, CandidateExecution: selected.ExecutionRevision}
	}
	return plan
}

// ChooseLatency applies the weighted or low-latency strategy over the already
// eligible group and renders one observation per decision.
func ChooseLatency(runtime *Runtime, group []Candidate, stream bool, round int, weighted *Candidate, reasons []Decision, strategy string, epoch uint64, pools map[int64]*LatencyPool, now time.Time) (*Candidate, []Observation) {
	if runtime.Exploration == nil {
		runtime.Exploration = map[bool]*ExplorationState{}
	}
	state := runtime.Exploration[stream]
	if state == nil {
		state = &ExplorationState{Last: map[int64]uint64{}}
		runtime.Exploration[stream] = state
	}
	observations := make([]Observation, 0, len(reasons))
	for _, reason := range reasons {
		status, count, average, measured, age := pools[reason.UpstreamID].Describe(now)
		observations = append(observations, Observation{Round: round, UpstreamID: reason.UpstreamID, Strategy: strategy, Metric: Metric(stream), Algorithm: "ewma-explore-v2", Generation: epoch, Reason: reason.Reason, State: status, Count: count, EWMA: average, Measured: measured, Age: age, TTL: 60, Bound: 5 * len(group)})
	}
	selected := weighted
	selectionReason := "weighted"
	if len(group) > 0 {
		state.Counter++
		if strategy == "low_latency" {
			if state.Counter%5 == 0 {
				selected = &group[0]
				for index := range group {
					candidate := &group[index]
					if state.Last[candidate.UpstreamID] < state.Last[selected.UpstreamID] {
						selected = candidate
					}
				}
				state.Last[selected.UpstreamID] = state.Counter
				selectionReason = "explore"
			} else {
				selectionReason = "weighted_fallback"
				var best *float64
				for index := range group {
					candidate := &group[index]
					_, _, score, _, _ := pools[candidate.UpstreamID].Describe(now)
					if score != nil && (best == nil || *score < *best) {
						selected = candidate
						best = score
						selectionReason = "lowest_latency"
					}
				}
			}
		}
	}
	for index := range observations {
		observation := &observations[index]
		observation.Exploration = state.Counter
		if selected != nil && observation.UpstreamID == selected.UpstreamID {
			observation.Reason = selectionReason
		} else if observation.Reason == "" {
			observation.Reason = "not_selected"
		}
	}
	return selected, observations
}
