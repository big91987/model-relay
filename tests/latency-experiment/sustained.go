package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"model-relay/internal/relay"
	"model-relay/tests/latencyfixture"
)

// sustainedOptions are the fixed AC-2 load parameters. Defaults match the
// acceptance criteria; flags exist only to re-run a smaller diagnostic window.
type sustainedOptions struct {
	Seed          int
	Rounds        int
	Concurrency   int
	RoundSeconds  int
	WarmupSeconds int
	Expect        string
	Label         string
	Evidence      string
	CPUProfile    bool
}

type loadSample struct {
	Arm        string  `json:"arm"`
	Round      int     `json:"round"`
	ID         string  `json:"request_id"`
	Started    string  `json:"started_utc"`
	Finished   string  `json:"finished_utc"`
	DurationMS float64 `json:"duration_ms"`
	Status     int     `json:"status"`
	Success    bool    `json:"success"`
}

type armRound struct {
	Arm         string       `json:"arm"`
	Round       int          `json:"round"`
	StartedUTC  string       `json:"started_utc"`
	FinishedUTC string       `json:"finished_utc"`
	Requests    int          `json:"requests"`
	Successful  int          `json:"successful"`
	Failed      int          `json:"failed"`
	SuccessRate float64      `json:"success_rate"`
	Throughput  float64      `json:"throughput_per_second"`
	DurationMS  distribution `json:"duration_ms"`
	UpstreamMS  distribution `json:"upstream_complete_ms"`
	RowsBefore  rowCounts    `json:"rows_before"`
	RowsAfter   rowCounts    `json:"rows_after"`
	Accounting  []string     `json:"accounting_issues,omitempty"`
}

type rowCounts struct {
	Requests      int64 `json:"requests"`
	Admissions    int64 `json:"admissions"`
	ChargeEntries int64 `json:"charge_entries"`
	LegacyPending int64 `json:"legacy_pending"`
}

type sustainedSummary struct {
	Experiment     string     `json:"experiment"`
	Label          string     `json:"label"`
	Provider       string     `json:"provider"`
	Transport      string     `json:"transport"`
	StartedUTC     string     `json:"started_utc"`
	FinishedUTC    string     `json:"finished_utc"`
	GoVersion      string     `json:"go_version"`
	GOOS           string     `json:"goos"`
	GOARCH         string     `json:"goarch"`
	CPUCount       int        `json:"cpu_count"`
	Seed           int        `json:"seed_requests"`
	SeedDetail     any        `json:"seed_detail"`
	FixedUpstream  string     `json:"fixed_upstream_latency"`
	Concurrency    int        `json:"concurrency"`
	RoundSeconds   int        `json:"round_seconds"`
	WarmupSeconds  int        `json:"warmup_seconds"`
	Rounds         []armRound `json:"rounds"`
	DirectMedian   float64    `json:"direct_median_throughput"`
	GatewayMedian  float64    `json:"gateway_median_throughput"`
	ThroughputRate float64    `json:"gateway_to_direct_median"`
	P95DeltaMedian float64    `json:"gateway_p95_delta_median_ms"`
	Expect         string     `json:"expect"`
	Thresholds     any        `json:"thresholds"`
	Failures       []string   `json:"failures"`
	Degraded       bool       `json:"degraded_observed"`
	Supplier       string     `json:"supplier"`
}

func rowSnapshot(database *sql.DB) (rowCounts, error) {
	var counts rowCounts
	queries := []struct {
		target *int64
		sql    string
	}{
		{&counts.Requests, "SELECT count(*) FROM requests"},
		{&counts.Admissions, "SELECT count(*) FROM admissions"},
		{&counts.ChargeEntries, "SELECT count(*) FROM charge_entries"},
		{&counts.LegacyPending, "SELECT count(*) FROM legacy_pending"},
	}
	for _, query := range queries {
		if err := database.QueryRow(query.sql).Scan(query.target); err != nil {
			return counts, err
		}
	}
	return counts, nil
}

func lastRowID(store *relay.Store) (int64, error) {
	var id sql.NullInt64
	if err := store.DB.QueryRow("SELECT max(rowid) FROM requests").Scan(&id); err != nil {
		return 0, err
	}
	return id.Int64, nil
}

func driveLoad(client *http.Client, target, authorization, marker string, body []byte, concurrency int, duration time.Duration, maxSuccess int, sample func(loadSample)) (int, int) {
	deadline := time.Now().Add(duration)
	var total, successful atomic.Int64
	var counter atomic.Int64
	stop := make(chan struct{})
	var once sync.Once
	finish := func() { once.Do(func() { close(stop) }) }
	var workers sync.WaitGroup
	for worker := 0; worker < concurrency; worker++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				if !time.Now().Before(deadline) {
					return
				}
				if maxSuccess > 0 && successful.Load() >= int64(maxSuccess) {
					finish()
					return
				}
				index := counter.Add(1)
				started := time.Now()
				request, err := http.NewRequest("POST", target, bytes.NewReader(body))
				if err != nil {
					return
				}
				request.Header.Set("Content-Type", "application/json")
				request.Header.Set("Authorization", "Bearer "+authorization)
				markerID := fmt.Sprintf("%s-%d", marker, index)
				request.Header.Set("X-Request-ID", markerID)
				response, requestErr := client.Do(request)
				var readErr error
				if requestErr == nil {
					_, readErr = io.Copy(io.Discard, response.Body)
					response.Body.Close()
				}
				finished := time.Now()
				if !finished.Before(deadline) {
					// A request that completes after the window belongs to neither
					// side of the ratio; it is dropped from both arms.
					continue
				}
				status := 0
				id := markerID
				if response != nil {
					status = response.StatusCode
					if header := response.Header.Get("X-Request-ID"); header != "" {
						id = header
					}
				}
				current := loadSample{Arm: marker, ID: id, Started: started.UTC().Format(time.RFC3339Nano), Finished: finished.UTC().Format(time.RFC3339Nano), DurationMS: float64(finished.Sub(started)) / float64(time.Millisecond), Status: status, Success: requestErr == nil && readErr == nil && status == 200}
				total.Add(1)
				if current.Success {
					successful.Add(1)
				}
				if sample != nil {
					sample(current)
				}
			}
		}()
	}
	workers.Wait()
	finish()
	return int(total.Load()), int(successful.Load())
}

func measureUpstream(fixture *latencyfixture.Fixture, samples []loadSample) distribution {
	time.Sleep(100 * time.Millisecond)
	values := []float64{}
	for _, sample := range samples {
		timing := fixture.Timing(sample.ID)
		if timing.CompleteMS > 0 {
			values = append(values, timing.CompleteMS)
		}
	}
	return statistics(values)
}

func runArmRound(fixture *latencyfixture.Fixture, client *http.Client, target, authorization, arm string, round, concurrency, warmupSeconds, roundSeconds int, body []byte, raw io.Writer) (armRound, error) {
	before, err := rowSnapshot(fixture.Store.DB)
	if err != nil {
		return armRound{}, err
	}
	rowID, err := lastRowID(fixture.Store)
	if err != nil {
		return armRound{}, err
	}
	started := time.Now()
	fmt.Fprintf(os.Stderr, "SUSTAINED round=%d arm=%s warmup=%ds window=%ds\n", round, arm, warmupSeconds, roundSeconds)
	driveLoad(client, target, authorization, arm+"-warmup", body, concurrency, time.Duration(warmupSeconds)*time.Second, 600, nil)
	samples := []loadSample{}
	var mutex sync.Mutex
	count, successful := driveLoad(client, target, authorization, arm, body, concurrency, time.Duration(roundSeconds)*time.Second, 0, func(value loadSample) {
		value.Round = round
		mutex.Lock()
		samples = append(samples, value)
		mutex.Unlock()
	})
	finished := time.Now()
	after, err := rowSnapshot(fixture.Store.DB)
	if err != nil {
		return armRound{}, err
	}
	encoder := json.NewEncoder(raw)
	for _, sample := range samples {
		if err := encoder.Encode(sample); err != nil {
			return armRound{}, err
		}
	}
	durations := []float64{}
	for _, value := range samples {
		durations = append(durations, value.DurationMS)
	}
	result := armRound{Arm: arm, Round: round, StartedUTC: started.UTC().Format(time.RFC3339Nano), FinishedUTC: finished.UTC().Format(time.RFC3339Nano), Requests: count, Successful: successful, Failed: count - successful, Throughput: float64(successful) / float64(roundSeconds), DurationMS: statistics(durations), UpstreamMS: measureUpstream(fixture, samples), RowsBefore: before, RowsAfter: after}
	if count > 0 {
		result.SuccessRate = float64(successful) / float64(count)
	}
	if arm == "gateway" {
		// Let any settlement that was still committing when the last body was
		// read finish before the round's incremental ledger check.
		time.Sleep(250 * time.Millisecond)
		result.Accounting = accountingIssues(fixture.Store.DB, rowID)
	}
	return result, nil
}

// accountingIssues checks the incremental settlement contract for every
// request written during one gateway round. It reads only rows created after
// the round-start rowid and never repairs anything.
func accountingIssues(database *sql.DB, afterRowID int64) []string {
	issues := []string{}
	checks := []struct {
		name string
		sql  string
	}{
		{"finished admissions still running", "SELECT count(*) FROM admissions a JOIN requests r ON r.id=a.request_id WHERE r.rowid>? AND a.running=1"},
		{"successful requests with pending usage", "SELECT count(*) FROM admissions a JOIN requests r ON r.id=a.request_id WHERE r.rowid>? AND r.state='success' AND a.pending>0"},
		{"successful requests with reserved tokens", "SELECT count(*) FROM admissions a JOIN requests r ON r.id=a.request_id WHERE r.rowid>? AND r.state='success' AND a.tokens_reserved<>0"},
		{"successful requests with reserved fee", "SELECT count(*) FROM admissions a JOIN requests r ON r.id=a.request_id WHERE r.rowid>? AND r.state='success' AND a.fee_reserved<>0"},
		{"successful requests without one confirmed charge", "SELECT count(*) FROM requests r WHERE r.rowid>? AND r.state='success' AND (SELECT count(*) FROM charge_entries c WHERE c.request_id=r.id)<>1"},
		{"failed requests with a confirmed charge", "SELECT count(*) FROM requests r WHERE r.rowid>? AND r.state<>'success' AND EXISTS(SELECT 1 FROM charge_entries c WHERE c.request_id=r.id)"},
		{"requests without exactly one admission", "SELECT count(*) FROM requests r WHERE r.rowid>? AND (SELECT count(*) FROM admissions a WHERE a.request_id=r.id)<>1"},
		{"unfinished request states", "SELECT count(*) FROM requests r WHERE r.rowid>? AND r.state IN('started','rejected')"},
	}
	for _, check := range checks {
		var count int64
		if err := database.QueryRow(check.sql, afterRowID).Scan(&count); err != nil {
			issues = append(issues, check.name+": query failed")
			continue
		}
		if count != 0 {
			issues = append(issues, fmt.Sprintf("%s: %d", check.name, count))
		}
	}
	return issues
}

func median(values []float64) float64 {
	if len(values) == 0 {
		return 0
	}
	ordered := append([]float64{}, values...)
	sort.Float64s(ordered)
	middle := len(ordered) / 2
	if len(ordered)%2 == 1 {
		return ordered[middle]
	}
	return (ordered[middle-1] + ordered[middle]) / 2
}

// measureStatements times each SQL shape for the phase receipt. Every shape is
// run against the seeded evaluation database after the load window, so the
// measurement itself never contaminates throughput or P95.
func measureStatements(database *sql.DB, queries []planQuery, iterations int) map[string]distribution {
	results := map[string]distribution{}
	for _, query := range queries {
		durations := []float64{}
		for iteration := 0; iteration < iterations; iteration++ {
			started := time.Now()
			rows, err := database.Query(query.SQL, query.Args...)
			if err != nil {
				durations = append(durations, -1)
				continue
			}
			columns, err := rows.Columns()
			if err == nil {
				values := make([]any, len(columns))
				pointers := make([]any, len(columns))
				for index := range values {
					pointers[index] = &values[index]
				}
				for rows.Next() {
					if rows.Scan(pointers...) != nil {
						break
					}
				}
			}
			rows.Close()
			durations = append(durations, float64(time.Since(started))/float64(time.Millisecond))
		}
		results[query.Name] = statistics(durations)
	}
	return results
}

func measureAdminLog(fixture *latencyfixture.Fixture, requestID string, iterations int) (distribution, distribution) {
	listValues, detailValues := []float64{}, []float64{}
	for iteration := 0; iteration < iterations; iteration++ {
		started := time.Now()
		if _, err := fixture.Admin("GET", "workspace/requests?tenant="+fixture.Tenant+"&page_size=25", nil, 200); err == nil {
			listValues = append(listValues, float64(time.Since(started))/float64(time.Millisecond))
		}
		started = time.Now()
		if _, err := fixture.Admin("GET", "workspace/requests/"+requestID+"?tenant="+fixture.Tenant, nil, 200); err == nil {
			detailValues = append(detailValues, float64(time.Since(started))/float64(time.Millisecond))
		}
	}
	return statistics(listValues), statistics(detailValues)
}

// writeCPUProfile samples the gateway process for 30 seconds and retains the
// textual top. The workspace prefix is replaced so no absolute host path is
// published as evidence.
func writeCPUProfile(path, topPath string) error {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := pprof.StartCPUProfile(file); err != nil {
		file.Close()
		return err
	}
	time.Sleep(30 * time.Second)
	pprof.StopCPUProfile()
	file.Close()
	command := exec.Command("go", "tool", "pprof", "-top", "-nodecount=80", path)
	output, err := command.CombinedOutput()
	if err != nil {
		command = exec.Command("go", "tool", "pprof", "-top", "-nodecount=80", "-symbolize=none", path)
		output, _ = command.CombinedOutput()
	}
	working, _ := os.Getwd()
	text := strings.ReplaceAll(string(output), working, ".")
	return os.WriteFile(topPath, []byte(text), 0600)
}

func runSustained(options sustainedOptions) error {
	started := time.Now()
	stamp := started.UTC().Format("20060102T150405Z")
	if options.Label == "" {
		options.Label = "unlabelled"
	}
	evidence := options.Evidence
	if evidence == "" {
		evidence = filepath.Join("test-results", "latency-sustained", stamp+"-"+options.Label)
	}
	rawDirectory := filepath.Join("test-results", "latency-sustained", stamp+"-"+options.Label+"-raw")
	if err := os.MkdirAll(evidence, 0700); err != nil {
		return fmt.Errorf("cannot create sustained evidence directory: %w", err)
	}
	if err := os.MkdirAll(rawDirectory, 0700); err != nil {
		return fmt.Errorf("cannot create raw sample directory: %w", err)
	}
	fixture, err := latencyfixture.New()
	if err != nil {
		return err
	}
	defer fixture.Close()
	if err := fixture.SetupUpstreams(); err != nil {
		return err
	}
	if _, err := fixture.CreateHistoryTenant("Controlled sustained history team"); err != nil {
		return err
	}
	alias := "sustained-fixed"
	fixture.Register(alias, &latencyfixture.Scenario{Fixed: 50 * time.Millisecond})
	if err := fixture.Configure(alias, "weighted"); err != nil {
		return err
	}
	key, keyID, err := fixture.IssueKeyFor(fixture.Tenant, "Sustained experiment key", []string{alias})
	if err != nil {
		return err
	}
	fixture.Key, fixture.KeyID = key, keyID
	_, historyKeyID, err := fixture.IssueKeyFor(fixture.HistoryTenant, "Sustained history key", []string{alias})
	if err != nil {
		return err
	}
	seedStart := time.Now().UTC().Add(-time.Duration(options.Seed) * time.Second)
	seed, err := fixture.SeedHistory([]latencyfixture.SeedOwner{{TenantID: fixture.Tenant, KeyID: fixture.KeyID, Alias: alias}, {TenantID: fixture.HistoryTenant, KeyID: historyKeyID, Alias: alias}}, options.Seed, seedStart)
	if err != nil {
		return err
	}
	if _, err := fixture.Store.DB.Exec("ANALYZE"); err != nil {
		return err
	}
	if err := assertNoLimits(fixture); err != nil {
		return err
	}
	transport := &http.Transport{MaxIdleConns: 256, MaxIdleConnsPerHost: 128, MaxConnsPerHost: 128, DisableCompression: true, IdleConnTimeout: 90 * time.Second}
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	body := []byte(fmt.Sprintf(`{"model":%q,"stream":false,"messages":[{"role":"user","content":"controlled sustained fixed input"}]}`, alias))
	summaries := []armRound{}
	profileDone := make(chan struct{})
	for round := 1; round <= options.Rounds; round++ {
		for _, arm := range []string{"direct", "gateway"} {
			target, authorization := fixture.Upstream.URL+"/1/v1/chat/completions", latencyfixture.Credential
			if arm == "gateway" {
				target, authorization = fixture.Gateway.URL+"/v1/chat/completions", fixture.Key
			}
			file, err := os.OpenFile(filepath.Join(rawDirectory, fmt.Sprintf("round-%d-%s.jsonl", round, arm)), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			if arm == "gateway" && round == 1 && options.CPUProfile {
				profilePath := filepath.Join(rawDirectory, "gateway-cpu.pprof")
				topPath := filepath.Join(evidence, options.Label+"-gateway-cpu-top.txt")
				go func() {
					time.Sleep(100 * time.Millisecond)
					if err := writeCPUProfile(profilePath, topPath); err != nil {
						os.WriteFile(topPath, []byte("CPU_PROFILE unavailable: "+err.Error()+"\n"), 0600)
					}
					close(profileDone)
				}()
			}
			report, err := runArmRound(fixture, client, target, authorization, arm, round, options.Concurrency, options.WarmupSeconds, options.RoundSeconds, body, file)
			file.Close()
			if err != nil {
				return err
			}
			fmt.Fprintf(os.Stderr, "SUSTAINED round=%d arm=%s requests=%d success=%d throughput=%.2f p50=%.2f p95=%.2f upstream_median=%.2f\n", round, arm, report.Requests, report.Successful, report.Throughput, report.DurationMS.P50, report.DurationMS.P95, report.UpstreamMS.P50)
			summaries = append(summaries, report)
		}
	}
	if options.CPUProfile {
		select {
		case <-profileDone:
		case <-time.After(35 * time.Second):
		}
	}
	failures := evaluateSustained(summaries, options.Rounds)
	direct, gateway := []float64{}, []float64{}
	p95Deltas := []float64{}
	for round := 1; round <= options.Rounds; round++ {
		for _, report := range summaries {
			if report.Round != round {
				continue
			}
			if report.Arm == "direct" {
				direct = append(direct, report.Throughput)
			} else {
				gateway = append(gateway, report.Throughput)
			}
		}
		if paired := pairedP95(summaries, round); paired >= 0 {
			p95Deltas = append(p95Deltas, paired)
		}
	}
	summary := sustainedSummary{Experiment: "issue192-sustained-v1", Label: options.Label, Provider: "controlled_http_not_supplier", Transport: "loopback_http", StartedUTC: started.UTC().Format(time.RFC3339Nano), FinishedUTC: time.Now().UTC().Format(time.RFC3339Nano), GoVersion: runtime.Version(), GOOS: runtime.GOOS, GOARCH: runtime.GOARCH, CPUCount: runtime.NumCPU(), Seed: options.Seed, SeedDetail: seed, FixedUpstream: "50ms", Concurrency: options.Concurrency, RoundSeconds: options.RoundSeconds, WarmupSeconds: options.WarmupSeconds, Rounds: summaries, DirectMedian: median(direct), GatewayMedian: median(gateway), P95DeltaMedian: median(p95Deltas), Expect: options.Expect, Thresholds: map[string]any{"success_rate_min": 0.99, "throughput_ratio_min": 0.70, "p95_delta_max_ms": 100, "round3_ratio_drop_max": 0.10, "round3_p95_increase_max_ms": 50}, Failures: failures, Supplier: "Not Run"}
	if summary.DirectMedian > 0 {
		summary.ThroughputRate = summary.GatewayMedian / summary.DirectMedian
	}
	summary.Degraded = summary.ThroughputRate < 0.70 || summary.P95DeltaMedian > 100
	raw, _ := json.MarshalIndent(summary, "", "  ")
	if err := os.WriteFile(filepath.Join(evidence, options.Label+"-sustained-summary.json"), append(raw, '\n'), 0600); err != nil {
		return err
	}
	rounds, _ := json.MarshalIndent(summaries, "", "  ")
	if err := os.WriteFile(filepath.Join(evidence, options.Label+"-rounds.json"), append(rounds, '\n'), 0600); err != nil {
		return err
	}
	if err := writePhaseProfile(fixture, summaries, evidence, options.Label); err != nil {
		fmt.Fprintf(os.Stderr, "phase profile incomplete: %v\n", err)
	}
	if err := writePlans(fixture, evidence, options.Label+"-sustained"); err != nil {
		fmt.Fprintf(os.Stderr, "plan evidence incomplete: %v\n", err)
	}
	fmt.Fprintf(os.Stderr, "SUSTAINED_END direct_median=%.2f gateway_median=%.2f ratio=%.3f p95_delta_median=%.2f failures=%d evidence=%s\n", summary.DirectMedian, summary.GatewayMedian, summary.ThroughputRate, summary.P95DeltaMedian, len(failures), filepath.ToSlash(evidence))
	if options.Expect == "degraded" {
		if !summary.Degraded {
			return fmt.Errorf("baseline did not reproduce the growth slowdown at seed=%d; raise -seed and record the reason", options.Seed)
		}
		return nil
	}
	if len(failures) > 0 {
		return fmt.Errorf("sustained load failed %d thresholds; see retained summary", len(failures))
	}
	return nil
}

func pairedP95(summaries []armRound, round int) float64 {
	direct, gateway := -1.0, -1.0
	for _, report := range summaries {
		if report.Round != round {
			continue
		}
		if report.Arm == "direct" {
			direct = report.DurationMS.P95
		} else {
			gateway = report.DurationMS.P95
		}
	}
	if direct < 0 || gateway < 0 {
		return -1
	}
	return gateway - direct
}

func evaluateSustained(summaries []armRound, rounds int) []string {
	failures := []string{}
	directThroughputs := []float64{}
	byRound := map[int]map[string]armRound{}
	for _, report := range summaries {
		if byRound[report.Round] == nil {
			byRound[report.Round] = map[string]armRound{}
		}
		byRound[report.Round][report.Arm] = report
		if report.Arm == "direct" {
			directThroughputs = append(directThroughputs, report.Throughput)
		}
		if report.SuccessRate < 0.99 {
			failures = append(failures, fmt.Sprintf("round %d %s success rate %.4f below 0.99", report.Round, report.Arm, report.SuccessRate))
		}
		for _, issue := range report.Accounting {
			failures = append(failures, fmt.Sprintf("round %d %s accounting: %s", report.Round, report.Arm, issue))
		}
	}
	directMedian := median(directThroughputs)
	if directMedian <= 0 {
		return append(failures, "direct arm produced no successful throughput")
	}
	p95Deltas := []float64{}
	ratios := map[int]float64{}
	for round := 1; round <= rounds; round++ {
		pair := byRound[round]
		gateway, direct := pair["gateway"], pair["direct"]
		if gateway.Arm == "" || direct.Arm == "" {
			failures = append(failures, fmt.Sprintf("round %d missing paired arm", round))
			continue
		}
		ratio := gateway.Throughput / directMedian
		ratios[round] = ratio
		if ratio < 0.70 {
			failures = append(failures, fmt.Sprintf("round %d gateway throughput %.2f is below 70%% of direct median %.2f", round, gateway.Throughput, directMedian))
		}
		delta := gateway.DurationMS.P95 - direct.DurationMS.P95
		p95Deltas = append(p95Deltas, delta)
		if delta > 100 {
			failures = append(failures, fmt.Sprintf("round %d gateway P95 delta %.2fms above 100ms", round, delta))
		}
	}
	if len(p95Deltas) > 0 && median(p95Deltas) > 100 {
		failures = append(failures, fmt.Sprintf("gateway P95 delta median %.2fms above 100ms", median(p95Deltas)))
	}
	if first, ok := ratios[1]; ok {
		if last, ok := ratios[rounds]; ok && last < first-0.10 {
			failures = append(failures, fmt.Sprintf("round %d throughput ratio %.3f dropped over 10pp below round 1 %.3f", rounds, last, first))
		}
	}
	if len(p95Deltas) >= 2 && p95Deltas[len(p95Deltas)-1] > p95Deltas[0]+50 {
		failures = append(failures, fmt.Sprintf("round %d P95 delta grew over 50ms above round 1", rounds))
	}
	return failures
}

func assertNoLimits(fixture *latencyfixture.Fixture) error {
	var limited int
	if err := fixture.Store.DB.QueryRow("SELECT count(*) FROM resource_limits WHERE calls IS NOT NULL OR rpm IS NOT NULL OR tpm IS NOT NULL OR concurrency IS NOT NULL OR budget IS NOT NULL").Scan(&limited); err != nil {
		return err
	}
	if limited != 0 {
		return fmt.Errorf("sustained load requires the default unlimited assembly; %d owners carry limits", limited)
	}
	return nil
}

func writePhaseProfile(fixture *latencyfixture.Fixture, summaries []armRound, evidence, label string) error {
	var builder strings.Builder
	builder.WriteString("PHASE_PROFILE issue192-sustained-v1\n")
	builder.WriteString("stage_names: admission_and_usage, upstream_wait, settlement_and_ledger, log_exact_and_page\n")
	for _, report := range summaries {
		if report.Arm != "gateway" {
			continue
		}
		builder.WriteString(fmt.Sprintf("ROUND%d_GATEWAY client_ms p50=%.2f p95=%.2f mean=%.2f\n", report.Round, report.DurationMS.P50, report.DurationMS.P95, report.DurationMS.Mean))
		builder.WriteString(fmt.Sprintf("ROUND%d_GATEWAY upstream_complete_ms p50=%.2f p95=%.2f mean=%.2f\n", report.Round, report.UpstreamMS.P50, report.UpstreamMS.P95, report.UpstreamMS.Mean))
	}
	period, minute := planPeriods()
	queries := oldPlanQueries(fixture.Tenant, fixture.KeyID, period, minute)
	if performanceIndexesPresent(fixture.Store.DB) {
		queries = newPlanQueries(fixture.Tenant, fixture.KeyID, period, minute)
	}
	names := []string{}
	measured := measureStatements(fixture.Store.DB, queries, 100)
	for name := range measured {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value := measured[name]
		builder.WriteString(fmt.Sprintf("SQL %s count=100 p50_ms=%.3f p95_ms=%.3f mean_ms=%.3f\n", name, value.P50, value.P95, value.Mean))
	}
	var requestID string
	if err := fixture.Store.DB.QueryRow("SELECT id FROM requests WHERE state='success' ORDER BY time DESC LIMIT 1").Scan(&requestID); err == nil && requestID != "" {
		list, detail := measureAdminLog(fixture, requestID, 50)
		builder.WriteString(fmt.Sprintf("LOG_LIST count=50 p50_ms=%.2f p95_ms=%.2f\n", list.P50, list.P95))
		builder.WriteString(fmt.Sprintf("LOG_DETAIL count=50 p50_ms=%.2f p95_ms=%.2f\n", detail.P50, detail.P95))
	}
	return os.WriteFile(filepath.Join(evidence, label+"-phase-profile.txt"), []byte(builder.String()), 0600)
}

func writePlans(fixture *latencyfixture.Fixture, evidence, label string) error {
	var builder strings.Builder
	period, minute := planPeriods()
	printPlanSet(fixture.Store.DB, &builder, label+" pre-fix SQL shapes", oldPlanQueries(fixture.Tenant, fixture.KeyID, period, minute))
	printPlanSet(fixture.Store.DB, &builder, label+" post-fix SQL shapes", newPlanQueries(fixture.Tenant, fixture.KeyID, period, minute))
	return os.WriteFile(filepath.Join(evidence, "plans-"+label+".txt"), []byte(builder.String()), 0600)
}

// runSQLProfile times the hot-path SQL shapes on the standalone seeded
// database. It is the runnable part of the AC-1.2 stage comparison in
// environments where the gateway cannot bind a listener; the CPU profile and
// client-side stages require the full sustained run.
func runSQLProfile(options sustainedOptions) error {
	started := time.Now()
	stamp := started.UTC().Format("20060102T150405Z")
	if options.Label == "" {
		options.Label = "unlabelled"
	}
	evidence := options.Evidence
	if evidence == "" {
		evidence = filepath.Join("test-results", "latency-sustained", stamp+"-"+options.Label)
	}
	if err := os.MkdirAll(evidence, 0700); err != nil {
		return err
	}
	root, err := os.MkdirTemp("", "relay-sql-profile-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	store, seed, err := latencyfixture.NewSeededStore(root, options.Seed)
	if err != nil {
		return err
	}
	defer store.Close()
	if _, err := store.DB.Exec("ANALYZE"); err != nil {
		return err
	}
	period, minute := planPeriods()
	var builder strings.Builder
	builder.WriteString("SQL_PROFILE issue192-sustained-v1\n")
	builder.WriteString(fmt.Sprintf("SEED requests=%d indexes=%t\n", seed.Requests, performanceIndexesPresent(store.DB)))
	old := measureStatements(store.DB, oldPlanQueries("controlled-plan-tenant", "controlled-plan-key", period, minute), 100)
	newValues := measureStatements(store.DB, newPlanQueries("controlled-plan-tenant", "controlled-plan-key", period, minute), 100)
	names := []string{}
	for name := range old {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value := old[name]
		builder.WriteString(fmt.Sprintf("SQL_OLD %s count=100 p50_ms=%.3f p95_ms=%.3f mean_ms=%.3f\n", name, value.P50, value.P95, value.Mean))
	}
	names = names[:0]
	for name := range newValues {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		value := newValues[name]
		if value.P50 < 0 {
			builder.WriteString(fmt.Sprintf("SQL_NEW %s UNAVAILABLE_INDEX\n", name))
			continue
		}
		builder.WriteString(fmt.Sprintf("SQL_NEW %s count=100 p50_ms=%.3f p95_ms=%.3f mean_ms=%.3f\n", name, value.P50, value.P95, value.Mean))
	}
	path := filepath.Join(evidence, "sql-profile-"+options.Label+".txt")
	if err := os.WriteFile(path, []byte(builder.String()), 0600); err != nil {
		return err
	}
	fmt.Print(builder.String())
	fmt.Fprintf(os.Stderr, "SQL_PROFILE_END evidence=%s\n", filepath.ToSlash(path))
	return nil
}

// runPlanEvidence writes the standalone plan receipt used for AC-1.3/AC-3.x.
// It never opens a listening socket.
func runPlanEvidence(options sustainedOptions) error {
	started := time.Now()
	stamp := started.UTC().Format("20060102T150405Z")
	if options.Label == "" {
		options.Label = "unlabelled"
	}
	evidence := options.Evidence
	if evidence == "" {
		evidence = filepath.Join("test-results", "latency-sustained", stamp+"-"+options.Label)
	}
	if err := os.MkdirAll(evidence, 0700); err != nil {
		return err
	}
	root, err := os.MkdirTemp("", "relay-plan-evidence-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	var builder strings.Builder
	if err := runPlans(root, options.Seed, &builder); err != nil {
		return err
	}
	path := filepath.Join(evidence, "plans-"+options.Label+".txt")
	if err := os.WriteFile(path, []byte(builder.String()), 0600); err != nil {
		return err
	}
	fmt.Print(builder.String())
	fmt.Fprintf(os.Stderr, "PLANS_END evidence=%s\n", filepath.ToSlash(path))
	return nil
}
