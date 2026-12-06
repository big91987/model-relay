package routingpolicy

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
	"time"
)

func testInput(candidates ...Candidate) Input {
	return Input{
		Round:        1,
		Now:          time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC),
		ModelEnabled: true,
		Strategy:     "weighted",
		Epoch:        7,
		Candidates:   candidates,
		Pools:        map[int64]*LatencyPool{},
		Runtime:      &Runtime{Current: map[int64]int{}},
	}
}

func candidate(id int64) Candidate {
	return Candidate{UpstreamID: id, RemoteModel: "remote", Enabled: true, Present: true, UpstreamEnabled: true, CredentialConfigured: true, Priority: 0, Weight: 1}
}

func TestSelectKeepsFrozenRejectionOrder(t *testing.T) {
	now := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	cooling := now.Add(time.Minute)
	disabledModel := testInput(candidate(1))
	disabledModel.ModelEnabled = false
	if plan := Select(disabledModel); plan.Decisions[0].Reason != "disabled_model" {
		t.Fatalf("disabled_model: %+v", plan.Decisions[0])
	}
	changed := candidate(1)
	changed.ConfigurationChanged = true
	if plan := Select(testInput(changed)); plan.Decisions[0].Reason != "configuration_changed" {
		t.Fatalf("configuration_changed: %+v", plan.Decisions[0])
	}
	upstreamOff := candidate(1)
	upstreamOff.UpstreamEnabled = false
	if plan := Select(testInput(upstreamOff)); plan.Decisions[0].Reason != "disabled_upstream" {
		t.Fatalf("disabled_upstream: %+v", plan.Decisions[0])
	}
	candidateOff := candidate(1)
	candidateOff.Enabled = false
	if plan := Select(testInput(candidateOff)); plan.Decisions[0].Reason != "disabled_candidate" {
		t.Fatalf("disabled_candidate: %+v", plan.Decisions[0])
	}
	noCredential := candidate(1)
	noCredential.CredentialConfigured = false
	if plan := Select(testInput(noCredential)); plan.Decisions[0].Reason != "credential_missing" {
		t.Fatalf("credential_missing: %+v", plan.Decisions[0])
	}
	cooled := candidate(1)
	cooled.Cooldown = &cooling
	plan := Select(testInput(cooled))
	if plan.Decisions[0].Reason != "cooling" || plan.Selected != nil || plan.CoolingUntil == nil || !plan.CoolingUntil.Equal(cooling) {
		t.Fatalf("cooling: %+v selected=%v", plan.Decisions[0], plan.Selected)
	}
	tried := candidate(1)
	tried.Tried = true
	if plan := Select(testInput(tried)); plan.Decisions[0].Reason != "already_attempted" {
		t.Fatalf("already_attempted: %+v", plan.Decisions[0])
	}
}

func TestSelectHighestPriorityAndWeightedRotation(t *testing.T) {
	high := candidate(1)
	high.Weight = 3
	low := candidate(2)
	low.Weight = 1
	input := testInput(high, low)
	first := Select(input)
	if first.Selected == nil || first.Selected.UpstreamID != 1 {
		t.Fatalf("highest priority group not selected: %+v", first.Selected)
	}
	counts := map[int64]int{}
	for round := 0; round < 4; round++ {
		input.Round = round + 1
		plan := Select(input)
		if plan.Selected == nil {
			t.Fatal("no selection")
		}
		counts[plan.Selected.UpstreamID]++
	}
	if counts[1] != 3 || counts[2] != 1 {
		t.Fatalf("weight 3:1 rotation: %+v", counts)
	}
}

func TestSelectLowLatencyAndExploration(t *testing.T) {
	first, second := candidate(1), candidate(2)
	input := testInput(first, second)
	input.Strategy = "low_latency"
	now := input.Now
	input.Pools[1] = &LatencyPool{Samples: []LatencySample{{Measured: now.Add(-time.Second), Milliseconds: 90}, {Measured: now.Add(-2 * time.Second), Milliseconds: 90}, {Measured: now.Add(-3 * time.Second), Milliseconds: 90}}}
	input.Pools[2] = &LatencyPool{Samples: []LatencySample{{Measured: now.Add(-time.Second), Milliseconds: 10}, {Measured: now.Add(-2 * time.Second), Milliseconds: 10}, {Measured: now.Add(-3 * time.Second), Milliseconds: 10}}}
	input.Round = 1
	if plan := Select(input); plan.Selected == nil || plan.Selected.UpstreamID != 2 {
		t.Fatalf("lowest latency not selected: %+v", plan.Selected)
	}
	// The fifth call is the bounded exploration slot; it must visit the other
	// candidate even though its measured latency is worse.
	for round := 2; round <= 4; round++ {
		input.Round = round
		Select(input)
	}
	input.Round = 5
	plan := Select(input)
	if plan.Selected == nil || plan.Selected.UpstreamID != 1 {
		t.Fatalf("exploration slot not honoured: %+v", plan.Selected)
	}
	for _, observation := range plan.Observations {
		if observation.UpstreamID == 1 && observation.Reason != "explore" {
			t.Fatalf("exploration reason: %+v", observation)
		}
	}
}

func TestSelectFingerprintResetsRotationAndState(t *testing.T) {
	first, second := candidate(1), candidate(2)
	input := testInput(first, second)
	Select(input)
	if input.Runtime.Fingerprint == "" {
		t.Fatal("fingerprint not recorded")
	}
	input.Candidates[1].Weight = 5
	plan := Select(input)
	if plan.Selected == nil || plan.Selected.UpstreamID != 2 {
		t.Fatalf("changed fingerprint did not reset rotation: %+v", plan.Selected)
	}
	if state := input.Runtime.Exploration[false]; state == nil || state.Counter != 1 {
		t.Fatalf("fingerprint change kept exploration counter: %+v", state)
	}
}

func TestSelectNoCandidate(t *testing.T) {
	plan := Select(testInput())
	if plan.Selected != nil || len(plan.Decisions) != 0 || plan.CoolingUntil != nil {
		t.Fatalf("empty candidate set: %+v", plan)
	}
}

func TestPolicyImportsNoStorageOrTransport(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "policy.go", nil, parser.ImportsOnly)
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range file.Imports {
		path := strings.Trim(spec.Path.Value, `"`)
		for _, forbidden := range []string{"database/sql", "net/http", "model-relay/internal/relay"} {
			if path == forbidden || strings.HasPrefix(path, forbidden+"/") {
				t.Fatalf("routing policy must not import %s", path)
			}
		}
	}
}
