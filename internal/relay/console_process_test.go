package relay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConsoleRecoveryWorker(test *testing.T) {
	if os.Getenv("MODEL_RELAY_ISOLATED_RECOVERY_WORKER") != "1" {
		return
	}
	store, err := Open(os.Getenv("MODEL_RELAY_TEST_DIRECTORY"), os.Getenv("MODEL_RELAY_TEST_KEY"))
	if err != nil {
		test.Fatal("worker open failed")
	}
	defer store.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		test.Fatal("worker listener unavailable")
	}
	server := New(store, Config{Authority: listener.Addr().String(), Policy: Policy{TestAuthority: os.Getenv("MODEL_RELAY_TEST_AUTHORITY")}, Version: "isolated-recovery-test"})
	fmt.Println("RECOVERY_READY http://" + listener.Addr().String())
	if err := http.Serve(listener, server); err != nil {
		test.Fatal("worker serve failed")
	}
}

// startRecoveryWorker launches the isolated real Go server against a prepared
// data directory and returns once it advertises its listener.
func startRecoveryWorker(test *testing.T, directory, keyFile, authority string) (*exec.Cmd, string) {
	test.Helper()
	binary, err := os.Executable()
	if err != nil {
		test.Fatal(err)
	}
	command := exec.Command(binary, "-test.run=^TestConsoleRecoveryWorker$")
	command.Env = append(os.Environ(), "MODEL_RELAY_ISOLATED_RECOVERY_WORKER=1", "MODEL_RELAY_TEST_DIRECTORY="+directory, "MODEL_RELAY_TEST_KEY="+keyFile, "MODEL_RELAY_TEST_AUTHORITY="+authority)
	stdout, err := command.StdoutPipe()
	if err != nil {
		test.Fatal(err)
	}
	command.Stderr = io.Discard
	if command.Start() != nil {
		test.Fatal("worker process start")
	}
	test.Cleanup(func() {
		command.Process.Kill()
		command.Wait()
	})
	ready := make(chan string, 1)
	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "RECOVERY_READY ") {
				ready <- strings.TrimPrefix(scanner.Text(), "RECOVERY_READY ")
				return
			}
		}
		ready <- ""
	}()
	select {
	case address := <-ready:
		if address == "" {
			test.Fatal("recovery worker not ready")
		}
		return command, address
	case <-time.After(10 * time.Second):
		test.Fatal("recovery worker startup timeout")
	}
	return nil, ""
}

// processCall issues one gateway request to a real server process without any
// testing.T dependency so it can run in the goroutine killed by the test.
func processCall(address, path string, body any, secret string) (int, string, []byte, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return 0, "", nil, err
	}
	request, err := http.NewRequest("POST", address+path, bytes.NewReader(data))
	if err != nil {
		return 0, "", nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+secret)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return 0, "", nil, err
	}
	defer response.Body.Close()
	payload, readErr := io.ReadAll(response.Body)
	return response.StatusCode, response.Header.Get("X-Request-ID"), payload, readErr
}

func recoveryChatBody() map[string]any {
	return map[string]any{"model": "recover", "messages": []map[string]string{{"role": "user", "content": "controlled interrupted request"}}}
}

func recoveryEmbeddingsBody() map[string]any {
	return map[string]any{"model": "vector", "input": "controlled interrupted embedding"}
}

func recoveryRequests(test *testing.T, client *consoleClient, tenantID string) []map[string]any {
	test.Helper()
	status, records := client.call("GET", "workspace/requests?tenant="+tenantID, nil, "")
	items, ok := records["items"].([]any)
	if status != 200 || !ok {
		test.Fatalf("workspace requests unavailable status=%d", status)
	}
	values := make([]map[string]any, 0, len(items))
	for _, raw := range items {
		values = append(values, raw.(map[string]any))
	}
	return values
}

func recoveryRequestDetail(test *testing.T, client *consoleClient, tenantID, id string) map[string]any {
	test.Helper()
	status, detail := client.call("GET", "workspace/requests/"+id+"?tenant="+tenantID, nil, "")
	if status != 200 {
		test.Fatalf("request detail unavailable status=%d", status)
	}
	return detail
}

func recoveryReconcile(test *testing.T, client *consoleClient, id string, input, output int64, operation string) {
	test.Helper()
	receipt := map[string]any{"expected_revision": 1, "input_tokens": input, "output_tokens": output, "reason": "controlled post-restart receipt", "evidence": "isolated-test-upstream"}
	path := "workspace/requests/" + id + "/reconciliations/1"
	for range 2 {
		if status, _ := client.call("POST", path, receipt, operation); status != 200 {
			test.Fatalf("reconciliation %s status=%d", operation, status)
		}
	}
}

func recoveryUsage(test *testing.T, client *consoleClient, path string) ResourceUsage {
	test.Helper()
	status, report := client.call("GET", path, nil, "")
	var usage ResourceUsage
	data, err := json.Marshal(report["usage"])
	if status != 200 || err != nil || json.Unmarshal(data, &usage) != nil {
		test.Fatalf("authoritative usage unavailable status=%d", status)
	}
	return usage
}

func recoveryKeyLimits(test *testing.T, client *consoleClient, tenantID, keyID string) map[string]any {
	test.Helper()
	status, report := client.call("GET", "tenants/"+tenantID+"/keys/"+keyID+"/limits", nil, "")
	if status != 200 {
		test.Fatalf("key limits unavailable status=%d", status)
	}
	return report
}

func TestConsoleRealProcessCrashRecovery(test *testing.T) {
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	password, err := InitConsole(directory, keyFile)
	if err != nil {
		test.Fatal("process installation", err)
	}
	store, err := Open(directory, keyFile)
	if err != nil {
		test.Fatal(err)
	}
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var releaseOnce sync.Once
	releaseUpstream := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseUpstream()
	var hits atomic.Int64
	upstream := localServer(test, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		hits.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-request.Context().Done():
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprint(writer, `{"choices":[{"message":{"role":"assistant","content":"controlled recovery"}}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
	}))
	server := New(store, Config{Authority: "127.0.0.1:5544", Policy: Policy{TestAuthority: strings.TrimPrefix(upstream.URL, "http://")}})
	admin := consoleClient{test: test, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("parent configuration login", status)
	}
	status, tenant := admin.call("POST", "tenants", map[string]any{"name": "Recovery team"}, "")
	if status != 201 {
		test.Fatal("recovery tenant", status)
	}
	tenantID := tenant["id"].(string)
	steps := []struct {
		method, path string
		body         any
		operation    string
		status       int
	}{
		{"POST", "upstreams", map[string]any{"name": "Controlled recovery only", "url": upstream.URL + "/v1", "token": "controlled", "enabled": true}, "", 201},
		{"POST", "models", map[string]any{"alias": "recover", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "controlled", "priority": 0, "weight": 1, "enabled": true}}}, "", 201},
		{"PUT", "models/recover/tenant-grants", map[string]any{"tenants": []string{tenantID}}, "", 200},
		{"PUT", "models/recover/bounds", map[string]any{"upstream_id": 1, "max_input": 100, "max_output": 100, "evidence": "test upstream bounded contract"}, "", 200},
		{"POST", "models/recover/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_input_rate": 1000000, "cost_output_rate": 1000000, "tenant_input_rate": 1000000, "tenant_output_rate": 1000000}}}, "process-prices", 201},
		{"PUT", "tenants/" + tenantID + "/limits", ResourceLimits{Concurrency: ptrInt64(1), TPM: ptrInt64(1000), Budget: ptrInt64(1000), Hard: true}, "", 200},
	}
	for _, step := range steps {
		if status, _ := admin.call(step.method, step.path, step.body, step.operation); status != step.status {
			test.Fatal("process setup", step.path, status)
		}
	}
	status, key := admin.call("POST", "tenants/"+tenantID+"/keys", KeyInput{Name: "crash app", Application: "test-only", Models: []string{"recover"}, Enabled: true}, "process-key")
	if status != 201 {
		test.Fatal("process key", status)
	}
	secret := key["key"].(string)
	keyID := key["id"].(string)
	if status, _ := admin.call("PUT", "tenants/"+tenantID+"/keys/"+keyID+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(207), TPM: ptrInt64(1000)}, ""); status != 200 {
		test.Fatal("key budget setup", status)
	}
	store.Close()
	worker, address := startRecoveryWorker(test, directory, keyFile, strings.TrimPrefix(upstream.URL, "http://"))
	childServer := &Server{Config: Config{Authority: strings.TrimPrefix(address, "http://")}}
	client := consoleClient{test: test, server: childServer}
	if status, _ := client.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("child actual login", status)
	}
	callEnded := make(chan struct{})
	go func() {
		defer close(callEnded)
		_, _, _, _ = processCall(address, "/v1/chat/completions", recoveryChatBody(), secret)
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		test.Fatal("dispatch did not reach actual upstream")
	}
	items := recoveryRequests(test, &client, tenantID)
	if len(items) != 1 {
		test.Fatal("active persisted request", len(items))
	}
	id := items[0]["id"].(string)
	if worker.Process.Kill() != nil {
		test.Fatal("crash failed")
	}
	worker.Wait()
	select {
	case <-callEnded:
	case <-time.After(5 * time.Second):
		test.Fatal("killed HTTP call remained open")
	}
	_, address = startRecoveryWorker(test, directory, keyFile, strings.TrimPrefix(upstream.URL, "http://"))
	childServer.Config.Authority = strings.TrimPrefix(address, "http://")
	client.cookie = nil
	client.csrf = ""
	if status, _ := client.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("restart login", status)
	}
	status, detail := client.call("GET", "workspace/requests/"+id+"?tenant="+tenantID, nil, "")
	if status != 200 || detail["state"] != "process_interrupted" || detail["pending"] != float64(1) || detail["fee_reserved"] != "200" {
		test.Fatal("crash conserves unknown", status)
	}
	status, limits := client.call("GET", "tenants/"+tenantID+"/limits", nil, "")
	usage := limits["usage"].(map[string]any)
	if status != 200 || usage["calls"] != float64(1) || usage["concurrency"] != float64(0) || usage["reserved_micro_usd"] != "200" {
		test.Fatal("restart releases only local concurrency", status)
	}
	// AC-4.1: the interrupted reservation still counts against the key budget,
	// so a new call is refused before dispatch until reconciliation.
	report := recoveryKeyLimits(test, &client, tenantID, keyID)
	keyUsage := report["usage"].(map[string]any)
	if report["budget_remaining_micro_usd"] != "7" || keyUsage["reserved_micro_usd"] != "200" || keyUsage["concurrency"] != float64(0) || keyUsage["pending"] != float64(1) {
		test.Fatal("restart key budget hold", report["budget_remaining_micro_usd"], keyUsage)
	}
	dispatched := hits.Load()
	rejectedStatus, rejectedID, _, rejectedErr := processCall(address, "/v1/chat/completions", recoveryChatBody(), secret)
	if rejectedErr != nil || rejectedStatus != 429 || rejectedID == "" || hits.Load() != dispatched {
		test.Fatal("restart budget rejection", rejectedStatus, rejectedErr, hits.Load(), dispatched)
	}
	rejected := recoveryRequestDetail(test, &client, tenantID, rejectedID)
	if rejected["error_code"] != "key_budget_exceeded" || len(rejected["attempts"].([]any)) != 0 {
		test.Fatal("restart rejection evidence", rejected["error_code"])
	}
	recoveryReconcile(test, &client, id, 3, 4, "post-crash-reconcile")
	status, detail = client.call("GET", "workspace/requests/"+id+"?tenant="+tenantID, nil, "")
	if status != 200 || detail["state"] != "process_interrupted" || detail["pending"] != float64(0) || detail["fee_reserved"] != "0" || detail["charge_entries"].([]any)[1].(map[string]any)["fee"] != "7" {
		test.Fatal("restart reconciliation preserves execution and money", status)
	}
	report = recoveryKeyLimits(test, &client, tenantID, keyID)
	keyUsage = report["usage"].(map[string]any)
	if report["budget_remaining_micro_usd"] != "200" || keyUsage["fee_micro_usd"] != "7" || keyUsage["reserved_micro_usd"] != "0" {
		test.Fatal("restart reconciliation restores budget", report["budget_remaining_micro_usd"], keyUsage)
	}
	releaseUpstream()
	acceptedStatus, acceptedID, _, acceptedErr := processCall(address, "/v1/chat/completions", recoveryChatBody(), secret)
	if acceptedErr != nil || acceptedStatus != 200 || acceptedID == "" || hits.Load() <= dispatched {
		test.Fatal("restart re-admission", acceptedStatus, acceptedErr)
	}
	report = recoveryKeyLimits(test, &client, tenantID, keyID)
	keyUsage = report["usage"].(map[string]any)
	if keyUsage["calls"] != float64(2) || keyUsage["fee_micro_usd"] != "14" || keyUsage["reserved_micro_usd"] != "0" || report["budget_remaining_micro_usd"] != "193" {
		test.Fatal("restart final settlement", report["budget_remaining_micro_usd"], keyUsage)
	}
}

// TestConsoleRealProcessEmbeddingsRecovery is the AC-4.2 journey: a real
// embeddings call is interrupted by a process kill, keeps its input+output
// unknown hold across restart, blocks the next call by budget and is released
// only by the formal reconciliation path.
func TestConsoleRealProcessEmbeddingsRecovery(test *testing.T) {
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	password, err := InitConsole(directory, keyFile)
	if err != nil {
		test.Fatal("embeddings process installation", err)
	}
	store, err := Open(directory, keyFile)
	if err != nil {
		test.Fatal(err)
	}
	entered, release := make(chan struct{}, 1), make(chan struct{})
	var releaseOnce sync.Once
	releaseUpstream := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseUpstream()
	var hits atomic.Int64
	upstream := localServer(test, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		hits.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-request.Context().Done():
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprint(writer, `{"object":"list","model":"vector-remote","data":[{"object":"embedding","index":0,"embedding":[0.25,-1.5,0]}],"usage":{"prompt_tokens":7,"total_tokens":7}}`)
	}))
	server := New(store, Config{Authority: "127.0.0.1:5544", Policy: Policy{TestAuthority: strings.TrimPrefix(upstream.URL, "http://")}})
	admin := consoleClient{test: test, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("embeddings parent login", status)
	}
	status, tenant := admin.call("POST", "tenants", map[string]any{"name": "Embedding recovery team"}, "")
	if status != 201 {
		test.Fatal("embeddings recovery tenant", status)
	}
	tenantID := tenant["id"].(string)
	steps := []struct {
		method, path string
		body         any
		operation    string
		status       int
	}{
		{"POST", "upstreams", map[string]any{"name": "Controlled embeddings recovery only", "url": upstream.URL + "/v1", "token": "controlled", "enabled": true}, "", 201},
		{"POST", "models", map[string]any{"alias": "vector", "kind": "embeddings", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "vector-remote", "priority": 0, "weight": 1, "enabled": true}}}, "", 201},
		{"PUT", "models/vector/tenant-grants", map[string]any{"tenants": []string{tenantID}}, "", 200},
		{"PUT", "models/vector/bounds", map[string]any{"upstream_id": 1, "max_input": 40, "max_output": 8, "evidence": "test upstream embeddings bound"}, "", 200},
		{"POST", "models/vector/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_input_rate": 1000000, "cost_output_rate": 1000000, "tenant_input_rate": 1000000, "tenant_output_rate": 1000000}}}, "embeddings-process-prices", 201},
		{"PUT", "tenants/" + tenantID + "/limits", ResourceLimits{Concurrency: ptrInt64(1), TPM: ptrInt64(1000), Budget: ptrInt64(1000), Hard: true}, "", 200},
	}
	for _, step := range steps {
		if status, _ := admin.call(step.method, step.path, step.body, step.operation); status != step.status {
			test.Fatal("embeddings process setup", step.path, status)
		}
	}
	status, key := admin.call("POST", "tenants/"+tenantID+"/keys", KeyInput{Name: "embeddings crash app", Application: "test-only", Models: []string{"vector"}, Enabled: true}, "embeddings-process-key")
	if status != 201 {
		test.Fatal("embeddings process key", status)
	}
	secret := key["key"].(string)
	keyID := key["id"].(string)
	if status, _ := admin.call("PUT", "tenants/"+tenantID+"/keys/"+keyID+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(47), TPM: ptrInt64(1000)}, ""); status != 200 {
		test.Fatal("embeddings key budget setup", status)
	}
	store.Close()
	worker, address := startRecoveryWorker(test, directory, keyFile, strings.TrimPrefix(upstream.URL, "http://"))
	childServer := &Server{Config: Config{Authority: strings.TrimPrefix(address, "http://")}}
	client := consoleClient{test: test, server: childServer}
	if status, _ := client.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("embeddings child login", status)
	}
	callEnded := make(chan struct{})
	go func() {
		defer close(callEnded)
		_, _, _, _ = processCall(address, "/v1/embeddings", recoveryEmbeddingsBody(), secret)
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		test.Fatal("embeddings dispatch did not reach upstream")
	}
	items := recoveryRequests(test, &client, tenantID)
	if len(items) != 1 {
		test.Fatal("embeddings active request", len(items))
	}
	id := items[0]["id"].(string)
	if worker.Process.Kill() != nil {
		test.Fatal("embeddings crash failed")
	}
	worker.Wait()
	select {
	case <-callEnded:
	case <-time.After(5 * time.Second):
		test.Fatal("killed embeddings call remained open")
	}
	_, address = startRecoveryWorker(test, directory, keyFile, strings.TrimPrefix(upstream.URL, "http://"))
	childServer.Config.Authority = strings.TrimPrefix(address, "http://")
	client.cookie = nil
	client.csrf = ""
	if status, _ := client.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("embeddings restart login", status)
	}
	detail := recoveryRequestDetail(test, &client, tenantID, id)
	if detail["state"] != "process_interrupted" || detail["pending"] != float64(1) || detail["fee_reserved"] != "48" || len(detail["attempts"].([]any)) != 1 {
		test.Fatal("embeddings crash conserves unknown", detail["state"], detail["pending"], detail["fee_reserved"])
	}
	status, limits := client.call("GET", "tenants/"+tenantID+"/limits", nil, "")
	usage := limits["usage"].(map[string]any)
	if status != 200 || usage["concurrency"] != float64(0) || usage["reserved_micro_usd"] != "48" {
		test.Fatal("embeddings restart releases concurrency", status, usage)
	}
	report := recoveryKeyLimits(test, &client, tenantID, keyID)
	if report["budget_remaining_micro_usd"] != "-1" {
		test.Fatal("embeddings restart budget hold", report["budget_remaining_micro_usd"])
	}
	dispatched := hits.Load()
	rejectedStatus, rejectedID, _, rejectedErr := processCall(address, "/v1/embeddings", recoveryEmbeddingsBody(), secret)
	if rejectedErr != nil || rejectedStatus != 429 || rejectedID == "" || hits.Load() != dispatched {
		test.Fatal("embeddings restart budget rejection", rejectedStatus, rejectedErr)
	}
	rejected := recoveryRequestDetail(test, &client, tenantID, rejectedID)
	if rejected["error_code"] != "key_budget_exceeded" || len(rejected["attempts"].([]any)) != 0 {
		test.Fatal("embeddings restart rejection evidence", rejected["error_code"])
	}
	recoveryReconcile(test, &client, id, 7, 0, "embeddings-post-crash-reconcile")
	detail = recoveryRequestDetail(test, &client, tenantID, id)
	if detail["pending"] != float64(0) || detail["fee_reserved"] != "0" {
		test.Fatal("embeddings reconciliation release", detail["pending"], detail["fee_reserved"])
	}
	report = recoveryKeyLimits(test, &client, tenantID, keyID)
	keyUsage := report["usage"].(map[string]any)
	if report["budget_remaining_micro_usd"] != "40" || keyUsage["fee_micro_usd"] != "7" || keyUsage["reserved_micro_usd"] != "0" {
		test.Fatal("embeddings reconciliation restores budget", report["budget_remaining_micro_usd"], keyUsage)
	}
	releaseUpstream()
	acceptedStatus, _, _, acceptedErr := processCall(address, "/v1/embeddings", recoveryEmbeddingsBody(), secret)
	if acceptedErr != nil || acceptedStatus != 200 {
		test.Fatal("embeddings restart re-admission", acceptedStatus, acceptedErr)
	}
	report = recoveryKeyLimits(test, &client, tenantID, keyID)
	keyUsage = report["usage"].(map[string]any)
	if keyUsage["calls"] != float64(2) || keyUsage["fee_micro_usd"] != "14" || keyUsage["reserved_micro_usd"] != "0" {
		test.Fatal("embeddings final settlement", keyUsage)
	}
}

// TestConsoleRealProcessMixedRecovery is the AC-4.3 journey: one chat and one
// embeddings call are interrupted together, each keeps its own reservation,
// reconciling one releases only that request, and the settled fees remain in
// the used budget afterwards.
func TestConsoleRealProcessMixedRecovery(test *testing.T) {
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	password, err := InitConsole(directory, keyFile)
	if err != nil {
		test.Fatal("mixed process installation", err)
	}
	store, err := Open(directory, keyFile)
	if err != nil {
		test.Fatal(err)
	}
	entered, release := make(chan struct{}, 4), make(chan struct{})
	var releaseOnce sync.Once
	releaseUpstream := func() { releaseOnce.Do(func() { close(release) }) }
	defer releaseUpstream()
	var hits atomic.Int64
	upstream := localServer(test, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		hits.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-request.Context().Done():
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(request.URL.Path, "/embeddings") {
			fmt.Fprint(writer, `{"object":"list","model":"vector-remote","data":[{"object":"embedding","index":0,"embedding":[0.25,-1.5,0]}],"usage":{"prompt_tokens":7,"total_tokens":7}}`)
			return
		}
		fmt.Fprint(writer, `{"choices":[{"message":{"role":"assistant","content":"controlled recovery"}}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
	}))
	server := New(store, Config{Authority: "127.0.0.1:5544", Policy: Policy{TestAuthority: strings.TrimPrefix(upstream.URL, "http://")}})
	admin := consoleClient{test: test, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("mixed parent login", status)
	}
	status, tenant := admin.call("POST", "tenants", map[string]any{"name": "Mixed recovery team"}, "")
	if status != 201 {
		test.Fatal("mixed recovery tenant", status)
	}
	tenantID := tenant["id"].(string)
	steps := []struct {
		method, path string
		body         any
		operation    string
		status       int
	}{
		{"POST", "upstreams", map[string]any{"name": "Controlled mixed recovery only", "url": upstream.URL + "/v1", "token": "controlled", "enabled": true}, "", 201},
		{"POST", "models", map[string]any{"alias": "recover", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "controlled", "priority": 0, "weight": 1, "enabled": true}}}, "", 201},
		{"POST", "models", map[string]any{"alias": "vector", "kind": "embeddings", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "vector-remote", "priority": 0, "weight": 1, "enabled": true}}}, "", 201},
		{"PUT", "models/recover/tenant-grants", map[string]any{"tenants": []string{tenantID}}, "", 200},
		{"PUT", "models/vector/tenant-grants", map[string]any{"tenants": []string{tenantID}}, "", 200},
		{"PUT", "models/recover/bounds", map[string]any{"upstream_id": 1, "max_input": 100, "max_output": 100, "evidence": "test upstream bounded contract"}, "", 200},
		{"PUT", "models/vector/bounds", map[string]any{"upstream_id": 1, "max_input": 40, "max_output": 8, "evidence": "test upstream embeddings bound"}, "", 200},
		{"POST", "models/recover/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_input_rate": 1000000, "cost_output_rate": 1000000, "tenant_input_rate": 1000000, "tenant_output_rate": 1000000}}}, "mixed-chat-prices", 201},
		{"POST", "models/vector/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_input_rate": 1000000, "cost_output_rate": 1000000, "tenant_input_rate": 1000000, "tenant_output_rate": 1000000}}}, "mixed-vector-prices", 201},
		{"PUT", "tenants/" + tenantID + "/limits", ResourceLimits{Concurrency: ptrInt64(4), TPM: ptrInt64(10000), Hard: true}, "", 200},
	}
	for _, step := range steps {
		if status, _ := admin.call(step.method, step.path, step.body, step.operation); status != step.status {
			test.Fatal("mixed process setup", step.path, status)
		}
	}
	status, key := admin.call("POST", "tenants/"+tenantID+"/keys", KeyInput{Name: "mixed crash app", Application: "test-only", Models: []string{"recover", "vector"}, Enabled: true}, "mixed-process-key")
	if status != 201 {
		test.Fatal("mixed process key", status)
	}
	secret := key["key"].(string)
	keyID := key["id"].(string)
	if status, _ := admin.call("PUT", "tenants/"+tenantID+"/keys/"+keyID+"/limits", ResourceLimits{Revision: 1, Hard: true, Budget: ptrInt64(240), TPM: ptrInt64(10000)}, ""); status != 200 {
		test.Fatal("mixed key budget setup", status)
	}
	store.Close()
	worker, address := startRecoveryWorker(test, directory, keyFile, strings.TrimPrefix(upstream.URL, "http://"))
	childServer := &Server{Config: Config{Authority: strings.TrimPrefix(address, "http://")}}
	client := consoleClient{test: test, server: childServer}
	if status, _ := client.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("mixed child login", status)
	}
	chatEnded, embeddingsEnded := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(chatEnded)
		_, _, _, _ = processCall(address, "/v1/chat/completions", recoveryChatBody(), secret)
	}()
	go func() {
		defer close(embeddingsEnded)
		_, _, _, _ = processCall(address, "/v1/embeddings", recoveryEmbeddingsBody(), secret)
	}()
	for range 2 {
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			test.Fatal("mixed dispatch did not reach upstream")
		}
	}
	items := recoveryRequests(test, &client, tenantID)
	if len(items) != 2 {
		test.Fatal("mixed active requests", len(items))
	}
	ids := map[string]string{}
	for _, item := range items {
		ids[item["alias"].(string)] = item["id"].(string)
	}
	chatID, embeddingsID := ids["recover"], ids["vector"]
	if chatID == "" || embeddingsID == "" {
		test.Fatal("mixed request aliases", ids)
	}
	if worker.Process.Kill() != nil {
		test.Fatal("mixed crash failed")
	}
	worker.Wait()
	for name, ended := range map[string]chan struct{}{"chat": chatEnded, "embeddings": embeddingsEnded} {
		select {
		case <-ended:
		case <-time.After(5 * time.Second):
			test.Fatalf("killed %s call remained open", name)
		}
	}
	_, address = startRecoveryWorker(test, directory, keyFile, strings.TrimPrefix(upstream.URL, "http://"))
	childServer.Config.Authority = strings.TrimPrefix(address, "http://")
	client.cookie = nil
	client.csrf = ""
	if status, _ := client.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("mixed restart login", status)
	}
	chatDetail := recoveryRequestDetail(test, &client, tenantID, chatID)
	embeddingsDetail := recoveryRequestDetail(test, &client, tenantID, embeddingsID)
	if chatDetail["state"] != "process_interrupted" || chatDetail["pending"] != float64(1) || chatDetail["fee_reserved"] != "200" {
		test.Fatal("mixed chat recovery", chatDetail["state"], chatDetail["pending"], chatDetail["fee_reserved"])
	}
	if embeddingsDetail["state"] != "process_interrupted" || embeddingsDetail["pending"] != float64(1) || embeddingsDetail["fee_reserved"] != "48" {
		test.Fatal("mixed embeddings recovery", embeddingsDetail["state"], embeddingsDetail["pending"], embeddingsDetail["fee_reserved"])
	}
	status, limits := client.call("GET", "tenants/"+tenantID+"/limits", nil, "")
	usage := limits["usage"].(map[string]any)
	if status != 200 || usage["calls"] != float64(2) || usage["concurrency"] != float64(0) || usage["reserved_micro_usd"] != "248" || usage["pending"] != float64(2) {
		test.Fatal("mixed restart conservation", status, usage)
	}
	report := recoveryKeyLimits(test, &client, tenantID, keyID)
	if report["budget_remaining_micro_usd"] != "-8" {
		test.Fatal("mixed restart budget hold", report["budget_remaining_micro_usd"])
	}
	// Reconciling the chat request must release only the chat reservation;
	// the settled fee stays in the used budget and the embeddings hold remains.
	recoveryReconcile(test, &client, chatID, 3, 4, "mixed-chat-reconcile")
	chatDetail = recoveryRequestDetail(test, &client, tenantID, chatID)
	embeddingsDetail = recoveryRequestDetail(test, &client, tenantID, embeddingsID)
	if chatDetail["pending"] != float64(0) || chatDetail["fee_reserved"] != "0" {
		test.Fatal("mixed chat release", chatDetail["pending"], chatDetail["fee_reserved"])
	}
	if embeddingsDetail["pending"] != float64(1) || embeddingsDetail["fee_reserved"] != "48" {
		test.Fatal("mixed chat reconciliation touched embeddings", embeddingsDetail["pending"], embeddingsDetail["fee_reserved"])
	}
	status, limits = client.call("GET", "tenants/"+tenantID+"/limits", nil, "")
	usage = limits["usage"].(map[string]any)
	if status != 200 || usage["fee_micro_usd"] != "7" || usage["reserved_micro_usd"] != "48" || usage["pending"] != float64(1) {
		test.Fatal("mixed chat partial reconciliation", status, usage)
	}
	report = recoveryKeyLimits(test, &client, tenantID, keyID)
	if report["budget_remaining_micro_usd"] != "185" {
		test.Fatal("mixed chat partial remaining", report["budget_remaining_micro_usd"])
	}
	recoveryReconcile(test, &client, embeddingsID, 7, 0, "mixed-embeddings-reconcile")
	embeddingsDetail = recoveryRequestDetail(test, &client, tenantID, embeddingsID)
	if embeddingsDetail["pending"] != float64(0) || embeddingsDetail["fee_reserved"] != "0" {
		test.Fatal("mixed embeddings release", embeddingsDetail["pending"], embeddingsDetail["fee_reserved"])
	}
	status, limits = client.call("GET", "tenants/"+tenantID+"/limits", nil, "")
	usage = limits["usage"].(map[string]any)
	if status != 200 || usage["fee_micro_usd"] != "14" || usage["reserved_micro_usd"] != "0" || usage["pending"] != float64(0) {
		test.Fatal("mixed settled fees retained", status, usage)
	}
	report = recoveryKeyLimits(test, &client, tenantID, keyID)
	if report["budget_remaining_micro_usd"] != "226" {
		test.Fatal("mixed reconciled remaining", report["budget_remaining_micro_usd"])
	}
	releaseUpstream()
	acceptedStatus, _, _, acceptedErr := processCall(address, "/v1/chat/completions", recoveryChatBody(), secret)
	if acceptedErr != nil || acceptedStatus != 200 {
		test.Fatal("mixed post-reconciliation re-admission", acceptedStatus, acceptedErr)
	}
	report = recoveryKeyLimits(test, &client, tenantID, keyID)
	keyUsage := report["usage"].(map[string]any)
	if keyUsage["calls"] != float64(3) || keyUsage["fee_micro_usd"] != "21" || keyUsage["reserved_micro_usd"] != "0" || report["budget_remaining_micro_usd"] != "219" {
		test.Fatal("mixed final settlement", report["budget_remaining_micro_usd"], keyUsage)
	}
}

// TestConsoleUnsettledAdmissionRecovery covers the undistpatched arm of
// AC-4.3: an admitted request that never dispatched is settled by the formal
// recovery path, releasing the whole reservation while keeping the call and
// RPM counters.
func TestConsoleUnsettledAdmissionRecovery(test *testing.T) {
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	password, err := InitConsole(directory, keyFile)
	if err != nil {
		test.Fatal("undispatched installation", err)
	}
	store, err := Open(directory, keyFile)
	if err != nil {
		test.Fatal(err)
	}
	fixed := time.Date(2026, 10, 15, 8, 0, 0, 0, time.UTC)
	store.clock = func() time.Time { return fixed }
	server := New(store, Config{Authority: "127.0.0.1:5544"})
	admin := consoleClient{test: test, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("undispatched login", status)
	}
	status, tenant := admin.call("POST", "tenants", map[string]any{"name": "Undispatched team"}, "")
	if status != 201 {
		test.Fatal("undispatched tenant", status)
	}
	tenantID := tenant["id"].(string)
	steps := []struct {
		method, path string
		body         any
		operation    string
		status       int
	}{
		{"POST", "upstreams", map[string]any{"name": "Undispatched controlled only", "url": "https://8.8.8.8/v1", "token": "controlled", "enabled": true}, "", 201},
		{"POST", "models", map[string]any{"alias": "recover", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "controlled", "priority": 0, "weight": 1, "enabled": true}}}, "", 201},
		{"PUT", "models/recover/tenant-grants", map[string]any{"tenants": []string{tenantID}}, "", 200},
		{"PUT", "models/recover/bounds", map[string]any{"upstream_id": 1, "max_input": 100, "max_output": 100, "evidence": "test upstream bounded contract"}, "", 200},
		{"POST", "models/recover/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_input_rate": 1000000, "cost_output_rate": 1000000, "tenant_input_rate": 1000000, "tenant_output_rate": 1000000}}}, "undispatched-prices", 201},
		{"PUT", "tenants/" + tenantID + "/limits", ResourceLimits{Concurrency: ptrInt64(4), TPM: ptrInt64(10000), Budget: ptrInt64(10000), Hard: true}, "", 200},
	}
	for _, step := range steps {
		if status, _ := admin.call(step.method, step.path, step.body, step.operation); status != step.status {
			test.Fatal("undispatched setup", step.path, status)
		}
	}
	status, key := admin.call("POST", "tenants/"+tenantID+"/keys", KeyInput{Name: "undispatched app", Application: "test-only", Models: []string{"recover"}, Enabled: true}, "undispatched-key")
	if status != 201 {
		test.Fatal("undispatched key", status)
	}
	secret, keyID := key["key"].(string), key["id"].(string)
	if err := store.advanceClock(); err != nil {
		test.Fatal("undispatched clock", err)
	}
	record := Record{ID: randomSecret(16), Time: store.now().Format(time.RFC3339Nano), KeyID: keyID, Alias: "recover"}
	encoded, err := json.Marshal(recoveryChatBody())
	if err != nil {
		test.Fatal(err)
	}
	payload, _, _, code := validateRequest(encoded)
	if code != "" {
		test.Fatal("undispatched input", code)
	}
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/v1/chat/completions", bytes.NewReader(encoded))
	request.Header.Set("Authorization", "Bearer "+secret)
	server.mu.Lock()
	snapshot, err := server.snapshot("recover")
	server.mu.Unlock()
	if err != nil || store.Start(record) != nil {
		test.Fatal("undispatched start", err)
	}
	if code, status, _, _ := store.admit(record, snapshot, contractFor(endpointChat), payload, request); status != 200 || code != "" {
		test.Fatal("undispatched admission", status, code)
	}
	if usage := recoveryUsage(test, &admin, "tenants/"+tenantID+"/limits"); usage != (ResourceUsage{Calls: 1, RPM: 1, TPM: 200, Concurrency: 1, Reserved: 200}) {
		test.Fatal("undispatched reservation", usage)
	}
	store.Close()
	reopened, err := Open(directory, keyFile)
	if err != nil {
		test.Fatal("undispatched reopen", err)
	}
	reopened.clock = func() time.Time { return fixed }
	defer reopened.Close()
	restarted := New(reopened, Config{Authority: "127.0.0.1:5544"})
	client := consoleClient{test: test, server: restarted}
	if status, _ := client.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("undispatched restart login", status)
	}
	detail := recoveryRequestDetail(test, &client, tenantID, record.ID)
	if detail["state"] != "process_interrupted" || detail["pending"] != float64(0) || detail["fee_reserved"] != "0" || len(detail["attempts"].([]any)) != 0 {
		test.Fatal("undispatched recovery evidence", detail["state"], detail["pending"], detail["fee_reserved"])
	}
	status, limits := client.call("GET", "tenants/"+tenantID+"/limits", nil, "")
	usage := limits["usage"].(map[string]any)
	if status != 200 || usage["calls"] != float64(1) || usage["rpm"] != float64(1) || usage["reserved_micro_usd"] != "0" || usage["pending"] != float64(0) || usage["concurrency"] != float64(0) {
		test.Fatal("undispatched recovery release", status, usage)
	}
}
