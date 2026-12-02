package relay

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// TestKeyConcurrencyRealProcessCrashRecovery runs a real child process against
// its own isolated installation and controlled HTTP upstream. It proves that a
// Key-level in-flight limit survives restart while the interrupted admission is
// released and the interrupted request is not reported as a success.
func TestKeyConcurrencyRealProcessCrashRecovery(test *testing.T) {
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
	entered, release := make(chan struct{}, 8), make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	defer unblock()
	upstream := localServer(test, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		data, _ := io.ReadAll(request.Body)
		var input struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(data, &input)
		if len(input.Messages) > 0 && input.Messages[0].Content == "process hold" {
			select {
			case entered <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-request.Context().Done():
				return
			}
		}
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprint(writer, `{"choices":[{"message":{"role":"assistant","content":"controlled process"}}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
	}))
	server := New(store, Config{Authority: "127.0.0.1:5544", Policy: Policy{TestAuthority: strings.TrimPrefix(upstream.URL, "http://")}})
	admin := consoleClient{test: test, server: server}
	if status, _ := admin.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("parent configuration login", status)
	}
	status, tenant := admin.call("POST", "tenants", map[string]any{"name": "Key concurrency process team"}, "")
	if status != 201 {
		test.Fatal("process tenant", status)
	}
	tenantID := tenant["id"].(string)
	for _, step := range []struct {
		method, path string
		body         any
		operation    string
		status       int
	}{
		{"POST", "upstreams", map[string]any{"name": "Controlled key concurrency only", "url": upstream.URL + "/v1", "token": "controlled", "enabled": true}, "", 201},
		{"POST", "models", map[string]any{"alias": "recover", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": "controlled", "priority": 0, "weight": 1, "enabled": true}}}, "", 201},
		{"PUT", "models/recover/tenant-grants", map[string]any{"tenants": []string{tenantID}}, "", 200},
		{"POST", "models/recover/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_input_rate": 1000000, "cost_output_rate": 1000000, "tenant_input_rate": 1000000, "tenant_output_rate": 1000000}}}, "process-concurrency-prices", 201},
	} {
		if status, _ := admin.call(step.method, step.path, step.body, step.operation); status != step.status {
			test.Fatal("process setup", step.path, status)
		}
	}
	status, key := admin.call("POST", "tenants/"+tenantID+"/keys", KeyInput{Name: "crash app", Application: "test-only", Models: []string{"recover"}, Enabled: true}, "process-concurrency-key")
	if status != 201 {
		test.Fatal("process key", status)
	}
	secret, keyID := key["key"].(string), key["id"].(string)
	if status, _ := admin.call("PUT", "tenants/"+tenantID+"/keys/"+keyID+"/limits", ResourceLimits{Concurrency: ptrInt64(1), Revision: 1}, ""); status != 200 {
		test.Fatal("process key concurrency limit", status)
	}
	// The child reopens this same directory: a failed close (WAL flush or lock
	// release) must be reported here, not masked by the worker-ready timeout.
	if err := store.Close(); err != nil {
		test.Fatalf("parent store close before child start: %v", err)
	}
	binary, err := os.Executable()
	if err != nil {
		test.Fatal(err)
	}
	start := func() (func(bool) error, string) {
		command := exec.Command(binary, "-test.run=^TestConsoleRecoveryWorker$")
		command.Env = append(os.Environ(), "MODEL_RELAY_ISOLATED_RECOVERY_WORKER=1", "MODEL_RELAY_TEST_DIRECTORY="+directory, "MODEL_RELAY_TEST_KEY="+keyFile, "MODEL_RELAY_TEST_AUTHORITY="+strings.TrimPrefix(upstream.URL, "http://"))
		stdout, err := command.StdoutPipe()
		if err != nil {
			test.Fatal(err)
		}
		// Merge stderr (testing output, panics, race reports) into the drained
		// pipe so a worker that dies after readiness leaves visible evidence
		// instead of an opaque connection error or startup timeout.
		command.Stderr = command.Stdout
		if err := command.Start(); err != nil {
			// Close the pipe read end StdoutPipe left with us; without a
			// running process nothing else will.
			_ = stdout.Close()
			test.Fatalf("worker process start: %v", err)
		}
		// Closed when the scanner loop below exits at pipe EOF (which happens
		// once the worker process exits and closes its write ends), so the
		// evidence dump reads the fully drained buffer instead of racing the
		// reader and losing panic/race tails.
		drained := make(chan struct{})
		// wait reaps the worker exactly once, so a worker already reaped by the
		// test body is never waited on twice (invalid per os/exec, and the
		// second errors would be silently discarded). os/exec documents that
		// Wait closes the StdoutPipe read end, so it must run only after the
		// scanner has reached EOF; kill requests termination first, and the
		// bounded drain keeps a wedged child from hanging the suite.
		waited := false
		wait := func(kill bool) error {
			if waited {
				return nil
			}
			waited = true
			if kill {
				_ = command.Process.Kill()
			}
			select {
			case <-drained:
			case <-time.After(5 * time.Second):
			}
			return command.Wait()
		}
		var outputMu sync.Mutex
		var outputLines []string
		// A single cleanup owns the shutdown order: kill, wait for the scanner
		// to reach EOF, then reap and dump. Reaping first would close the pipe
		// read end and discard buffered panic/race output.
		test.Cleanup(func() {
			if err := wait(true); err != nil {
				test.Logf("worker cleanup exit: %v", err)
			}
			outputMu.Lock()
			defer outputMu.Unlock()
			for _, line := range outputLines {
				test.Logf("worker output: %s", line)
			}
		})
		ready := make(chan string, 1)
		go func() {
			defer close(drained)
			scanner := bufio.NewScanner(stdout)
			scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
			for scanner.Scan() {
				line := scanner.Text()
				if address, found := strings.CutPrefix(line, "RECOVERY_READY "); found {
					select {
					case ready <- address:
					default:
					}
					continue
				}
				outputMu.Lock()
				outputLines = append(outputLines, line)
				outputMu.Unlock()
			}
			// EOF before the marker means the worker died during startup.
			select {
			case ready <- "":
			default:
			}
		}()
		select {
		case address := <-ready:
			if address == "" {
				test.Fatal("worker not ready")
			}
			return wait, address
		case <-time.After(10 * time.Second):
			test.Fatal("worker startup timeout")
		}
		return nil, ""
	}
	processLimits := func(client *consoleClient) (ResourceLimits, ResourceUsage) {
		status, report := client.call("GET", "tenants/"+tenantID+"/keys/"+keyID+"/limits", nil, "")
		var limits ResourceLimits
		var usage ResourceUsage
		encoded, encodeErr := json.Marshal(report["limits"])
		if status != 200 || encodeErr != nil || json.Unmarshal(encoded, &limits) != nil {
			test.Fatal("process key limits", status)
		}
		encoded, encodeErr = json.Marshal(report["usage"])
		if encodeErr != nil || json.Unmarshal(encoded, &usage) != nil {
			test.Fatal("process key usage")
		}
		return limits, usage
	}
	generate := func(address, content string) (int, string, string, error) {
		data, _ := json.Marshal(map[string]any{"model": "recover", "messages": []map[string]string{{"role": "user", "content": content}}})
		request, _ := http.NewRequest("POST", address+"/v1/chat/completions", bytes.NewReader(data))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+secret)
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			return 0, "", "", err
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		return response.StatusCode, response.Header.Get("X-Request-ID"), string(body), err
	}

	workerWait, address := start()
	client := consoleClient{test: test, server: &Server{Config: Config{Authority: strings.TrimPrefix(address, "http://")}}}
	if status, _ := client.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("child login", status)
	}
	firstAddress := address
	// The outcome travels over a buffered channel instead of testing.T so the
	// goroutine never blocks and never logs after the test could have ended;
	// the main goroutine logs it below once the call has ended. Without this,
	// a pre-dispatch failure (401, setup mistake) would only surface later as
	// the opaque "dispatch did not reach the controlled upstream" timeout.
	type callOutcome struct {
		code            int
		requestID, body string
		err             error
	}
	callEnded := make(chan struct{})
	outcome := make(chan callOutcome, 1)
	go func() {
		defer close(callEnded)
		code, requestID, body, err := generate(firstAddress, "process hold")
		outcome <- callOutcome{code, requestID, body, err}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		test.Fatal("dispatch did not reach the controlled upstream")
	}
	if limits, usage := processLimits(&client); limits.Concurrency == nil || *limits.Concurrency != 1 || usage.Concurrency != 1 {
		test.Fatalf("interrupted key limit before crash: limits=%+v usage=%+v", limits, usage)
	}
	status, records := client.call("GET", "workspace/requests?tenant="+tenantID, nil, "")
	if status != 200 || len(records["items"].([]any)) != 1 {
		test.Fatal("active persisted request", status)
	}
	id := records["items"].([]any)[0].(map[string]any)["id"].(string)
	// The kill is deliberate; the signal exit is expected, so log it as
	// evidence rather than failing on it.
	if err := workerWait(true); err != nil {
		test.Logf("crashed worker exit: %v", err)
	}
	select {
	case <-callEnded:
	case <-time.After(5 * time.Second):
		test.Fatal("killed HTTP call remained open")
	}
	preCrash := <-outcome
	test.Logf("pre-crash request outcome: status=%d request_id=%s err=%v body=%s", preCrash.code, preCrash.requestID, preCrash.err, preCrash.body)
	// The persisted record already says process_interrupted; the client must
	// also see a non-success. A synthetic 2xx after the crash would otherwise
	// pass unnoticed.
	if preCrash.err == nil && preCrash.code >= 200 && preCrash.code < 300 {
		test.Fatalf("interrupted request must not look successful to the client: status=%d body=%s", preCrash.code, preCrash.body)
	}
	_, address = start()
	client.server.Config.Authority = strings.TrimPrefix(address, "http://")
	client.cookie, client.csrf = nil, ""
	if status, _ := client.call("POST", "login", map[string]any{"password": password}, ""); status != 200 {
		test.Fatal("restart login", status)
	}
	if limits, usage := processLimits(&client); limits.Concurrency == nil || *limits.Concurrency != 1 || usage.Concurrency != 0 {
		test.Fatalf("restart must keep the limit and release the slot: limits=%+v usage=%+v", limits, usage)
	}
	status, detail := client.call("GET", "workspace/requests/"+id+"?tenant="+tenantID, nil, "")
	if status != 200 || detail["state"] != "process_interrupted" {
		test.Fatalf("interrupted request must stay non-success: status=%d %v", status, detail)
	}
	if code, _, _, err := generate(address, keyConcurrencyPlain); err != nil || code != 200 {
		test.Fatalf("restart must admit a new request: status=%d err=%v", code, err)
	}
	// The held request's outcome travels over a buffered channel, not testing.T:
	// a later Fatalf unwinds through defer unblock() and cleanup may kill the
	// worker while this call is in flight, so logging from the goroutine could
	// land after the test completed and mask the real failure.
	type heldOutcome struct {
		code int
		err  error
	}
	held := make(chan heldOutcome, 1)
	go func() {
		code, _, _, err := generate(address, "process hold")
		held <- heldOutcome{code, err}
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		test.Fatal("post-restart dispatch did not reach the controlled upstream")
	}
	if code, _, body, err := generate(address, keyConcurrencyPlain); err != nil || code != 429 || !strings.Contains(body, "key_concurrency_exceeded") {
		test.Fatalf("post-restart competing request must be rejected: status=%d err=%v body=%s", code, err, body)
	}
	unblock()
	select {
	case result := <-held:
		if result.err != nil || result.code != 200 {
			test.Errorf("held request after restart: status=%d err=%v", result.code, result.err)
		}
	case <-time.After(10 * time.Second):
		test.Fatal("released post-restart request did not finish")
	}
	if _, usage := processLimits(&client); usage.Concurrency != 0 {
		test.Fatalf("released post-restart slot: %+v", usage)
	}
}
