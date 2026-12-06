package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"model-relay/internal/routingpolicy"
)

// The latency pool, exploration counter and evidence shape live with the
// selection algorithm in internal/routingpolicy.
const latencyTTL = routingpolicy.LatencyTTL

type latencySample = routingpolicy.LatencySample
type latencyPool = routingpolicy.LatencyPool
type explorationState = routingpolicy.ExplorationState
type SelectionObservation = routingpolicy.Observation
type LatencyResult struct {
	Ordinal    int      `json:"ordinal"`
	UpstreamID int64    `json:"upstream_id"`
	Metric     string   `json:"metric_name"`
	Value      *float64 `json:"latency_ms"`
	Measured   *string  `json:"measured_at"`
	Finished   string   `json:"finished_at"`
	AcceptedAt string   `json:"evaluated_at"`
	Acceptance string   `json:"sample_acceptance"`
	Generation uint64   `json:"generation"`
}
type latencyMeasurement struct {
	Started  time.Time
	Measured time.Time
	Value    float64
}
type latencyReader struct {
	io.ReadCloser
	Measurement *latencyMeasurement
	Now         func() time.Time
}

func (reader *latencyReader) Read(data []byte) (int, error) {
	count, err := reader.ReadCloser.Read(data)
	if count > 0 && reader.Measurement.Measured.IsZero() {
		reader.Measurement.mark(reader.Now())
	}
	return count, err
}
func (measurement *latencyMeasurement) mark(now time.Time) {
	if measurement.Measured.IsZero() {
		measurement.Measured = now
		measurement.Value = float64(now.Sub(measurement.Started)) / float64(time.Millisecond)
	}
}
func latencyMetric(stream bool) string { return routingpolicy.Metric(stream) }
func (server *Server) routingNow() time.Time {
	if server.latencyClock != nil {
		return server.latencyClock()
	}
	return time.Now()
}
func latencyKey(snapshot routeSnapshot, candidate Candidate, stream bool) string {
	return fmt.Sprintf("%s/%d/%d/%d/%t/%d", snapshot.Model.Alias, snapshot.Model.Revision, candidate.UpstreamID, snapshot.Upstreams[candidate.UpstreamID].ExecutionRevision, stream, candidate.ExecutionRevision)
}
func (server *Server) chooseLatency(snapshot routeSnapshot, group []Candidate, stream bool, round int, weighted *Candidate, reasons []RouteDecision) (*Candidate, []SelectionObservation) {
	policyGroup := make([]routingpolicy.Candidate, len(group))
	for index, candidate := range group {
		policyGroup[index] = routingpolicy.Candidate{UpstreamID: candidate.UpstreamID, RemoteModel: candidate.RemoteModel, ExecutionRevision: candidate.ExecutionRevision, Enabled: candidate.Enabled, Priority: candidate.Priority, Weight: candidate.Weight}
	}
	var policyWeighted *routingpolicy.Candidate
	if weighted != nil {
		for index := range policyGroup {
			if policyGroup[index].UpstreamID == weighted.UpstreamID {
				policyWeighted = &policyGroup[index]
				break
			}
		}
	}
	pools := map[int64]*latencyPool{}
	for _, candidate := range snapshot.Model.Candidates {
		pools[candidate.UpstreamID] = server.latency[latencyKey(snapshot, candidate, stream)]
	}
	selected, observations := routingpolicy.ChooseLatency(snapshot.Runtime, policyGroup, stream, round, policyWeighted, reasons, snapshot.Model.Strategy, snapshot.Epoch, pools, server.routingNow())
	if selected == nil {
		return nil, observations
	}
	for index := range group {
		if group[index].UpstreamID == selected.UpstreamID {
			copy := group[index]
			return &copy, observations
		}
	}
	return nil, observations
}

func outputDelta(value map[string]json.RawMessage) bool {
	choices, ok := array(value["choices"])
	if !ok {
		return false
	}
	for _, raw := range choices {
		choice, _ := object(raw)
		delta, _ := object(choice["delta"])
		for _, field := range []string{"content", "refusal"} {
			if text, ok := stringValue(delta[field]); ok && text != "" {
				return true
			}
		}
		calls, _ := array(delta["tool_calls"])
		for _, callRaw := range calls {
			call, _ := object(callRaw)
			function, _ := object(call["function"])
			for _, field := range []string{"name", "arguments"} {
				if text, ok := stringValue(function[field]); ok && text != "" {
					return true
				}
			}
		}
	}
	return false
}
func (server *Server) acceptLatency(ctx context.Context, id string, snapshot routeSnapshot, candidate Candidate, attempt Attempt, stream bool, measurement latencyMeasurement) {
	server.mu.Lock()
	defer server.mu.Unlock()
	now := server.routingNow()
	result := LatencyResult{Ordinal: attempt.Ordinal, UpstreamID: candidate.UpstreamID, Metric: latencyMetric(stream), Acceptance: "not_success", Generation: snapshot.Epoch, AcceptedAt: now.UTC().Format(time.RFC3339Nano)}
	if attempt.Finished != nil {
		result.Finished = *attempt.Finished
	}
	if !measurement.Measured.IsZero() {
		measured := measurement.Measured.UTC().Format(time.RFC3339Nano)
		result.Measured = &measured
		result.Value = &measurement.Value
	}
	key := latencyKey(snapshot, candidate, stream)
	pool := server.latency[key]
	switch {
	case attempt.State != "success" || ctx.Err() != nil:
	case server.degraded.Load():
		result.Acceptance = "storage_unavailable"
	case measurement.Measured.IsZero():
		result.Acceptance = "no_output_delta"
	case now.Before(measurement.Measured) || measurement.Value < 0:
		result.Acceptance = "clock_invalid"
	case now.Sub(measurement.Measured) > latencyTTL:
		result.Acceptance = "expired"
	case snapshot.Epoch != server.configEpoch:
		result.Acceptance = "configuration_changed"
	default:
		current, err := server.Store.routeModel(snapshot.Model.Alias)
		upstream, upstreamErr := server.Store.upstreamByID(candidate.UpstreamID)
		health := server.health[healthKey(snapshot.Model.Alias, candidate, upstream)]
		valid := err == nil && upstreamErr == nil && current.Enabled && upstream.Enabled && current.Revision == snapshot.Model.Revision && upstream.ExecutionRevision == attempt.UpstreamExecution
		if !valid {
			result.Acceptance = "configuration_changed"
		} else if health != nil && attempt.Sequence <= health.InvalidatedThrough {
			result.Acceptance = "invalidated_by_failure"
		} else if pool != nil && (attempt.Sequence <= pool.Sequence || len(pool.Samples) > 0 && measurement.Measured.Before(pool.Samples[len(pool.Samples)-1].Measured)) {
			result.Acceptance = "out_of_order"
		} else {
			result.Acceptance = "accepted"
		}
	}
	raw, err := json.Marshal(result)
	if err == nil {
		_, err = server.Store.DB.Exec("INSERT INTO route_latency_evidence VALUES(?,?,?) ON CONFLICT(request_id,ordinal) DO UPDATE SET evidence=excluded.evidence", id, attempt.Ordinal, string(raw))
	}
	if err != nil {
		server.storageFailureCause("latency_evidence", err)
		return
	}
	if result.Acceptance != "accepted" {
		return
	}
	if pool == nil {
		pool = &latencyPool{}
		server.latency[key] = pool
	}
	pool.Describe(now)
	pool.Samples = append(pool.Samples, latencySample{Measured: measurement.Measured, Milliseconds: measurement.Value, Sequence: attempt.Sequence})
	if len(pool.Samples) > 32 {
		pool.Samples = pool.Samples[len(pool.Samples)-32:]
	}
	pool.Sequence = attempt.Sequence
}
