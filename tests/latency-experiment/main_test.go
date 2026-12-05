package main

import "testing"

func TestNearestRankStatistics(t *testing.T) {
	got := statistics([]float64{100, 20, 20, 20})
	if got.Mean != 40 || got.P50 != 20 || got.P95 != 100 {
		t.Fatal(got)
	}
}

func sustainedReport(arm string, round int, throughput, p95, success float64) armRound {
	return armRound{Arm: arm, Round: round, Throughput: throughput, DurationMS: distribution{P50: p95 - 5, P95: p95, Mean: p95 - 2}, SuccessRate: success}
}

func TestSustainedThresholdEvaluation(t *testing.T) {
	passing := []armRound{
		sustainedReport("direct", 1, 400, 55, 1),
		sustainedReport("gateway", 1, 340, 95, 1),
		sustainedReport("direct", 2, 400, 56, 1),
		sustainedReport("gateway", 2, 335, 99, 1),
		sustainedReport("direct", 3, 400, 55, 1),
		sustainedReport("gateway", 3, 330, 100, 1),
	}
	if failures := evaluateSustained(passing, 3); len(failures) != 0 {
		t.Fatalf("passing candidate rejected: %v", failures)
	}
	slow := []armRound{
		sustainedReport("direct", 1, 400, 55, 1),
		sustainedReport("gateway", 1, 200, 330, 1),
		sustainedReport("direct", 2, 400, 55, 1),
		sustainedReport("gateway", 2, 120, 360, 1),
		sustainedReport("direct", 3, 400, 55, 1),
		sustainedReport("gateway", 3, 60, 400, 1),
	}
	failures := evaluateSustained(slow, 3)
	if len(failures) < 3 {
		t.Fatalf("degraded baseline accepted: %v", failures)
	}
	flaky := []armRound{
		sustainedReport("direct", 1, 400, 55, 1),
		sustainedReport("gateway", 1, 340, 95, 0.98),
	}
	if failures := evaluateSustained(flaky, 1); len(failures) == 0 {
		t.Fatal("success rate below 99% accepted")
	}
}

func TestMedianPairsRounds(t *testing.T) {
	if median([]float64{3, 1, 2}) != 2 || median([]float64{1, 2, 3, 4}) != 2.5 {
		t.Fatal("median")
	}
	summaries := []armRound{sustainedReport("direct", 1, 400, 55, 1), sustainedReport("gateway", 1, 340, 95, 1)}
	if delta := pairedP95(summaries, 1); delta != 40 {
		t.Fatalf("paired p95 delta %v", delta)
	}
}
