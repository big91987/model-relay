package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"model-relay/internal/relay"
)

// fixtureMessage mirrors one chat message role/content pair as forwarded by
// the gateway, so the journey can assert multi-turn context assembly upstream.
type fixtureMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// videoArtifactPayload is the fixed controlled artifact served for every
// succeeded video task; the journey asserts byte identity against it.
const videoArtifactPayload = "controlled-video-artifact-mp4-bytes-for-journey"

// videoTask mirrors one controlled MiniMax v2 task: the ordered query answers
// advance deterministically (queued → running → succeeded) on each poll.
type videoTask struct {
	states    []string
	queryHits int
}

// turnLog keeps the most recent dispatched message arrays under a mutex; the
// /test/facts endpoint exposes them as a superset next to the dispatch count.
var (
	turnMutex    sync.Mutex
	turnLog      [][]fixtureMessage
	videoTasks   = map[string]*videoTask{}
	videoCreates atomic.Int64
	videoOrder   atomic.Int64
)

const maxLoggedTurns = 20

// resetVideoFixture zeroes the shared fixture state between viewport
// journeys. One test process serves every width over one upstream, and the
// journey asserts absolute provider-create counts (AC-4.1), so each width
// must start from zero instead of inheriting the previous viewport's calls
// (the 1440 run read 4+1 creates and failed video_creates==1 in the fixed
// regression of 2026-12-01).
func resetVideoFixture() {
	turnMutex.Lock()
	videoTasks = map[string]*videoTask{}
	turnMutex.Unlock()
	videoCreates.Store(0)
	videoOrder.Store(0)
}

func recordTurn(messages []fixtureMessage) {
	turnMutex.Lock()
	defer turnMutex.Unlock()
	copyMessages := append([]fixtureMessage(nil), messages...)
	turnLog = append(turnLog, copyMessages)
	if len(turnLog) > maxLoggedTurns {
		turnLog = turnLog[len(turnLog)-maxLoggedTurns:]
	}
}

func loggedTurns() [][]fixtureMessage {
	turnMutex.Lock()
	defer turnMutex.Unlock()
	return append([][]fixtureMessage(nil), turnLog...)
}

// videoCreate handles POST /v1/video_generation on the controlled fixture:
// a fixed task id per create, deterministic query progression, and rejection
// paths for the failure-mapping assertions.
func videoCreate(writer http.ResponseWriter, request *http.Request) {
	var input struct {
		Model   string `json:"model"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.NewDecoder(request.Body).Decode(&input); err != nil || input.Model == "" {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(400)
		fmt.Fprint(writer, `{"error":{"type":"bad_request_error","message":"invalid body (2013)","http_code":"400"}}`)
		return
	}
	prompt := ""
	for _, item := range input.Content {
		if item.Type == "text" && item.Text != "" {
			prompt = item.Text
		}
	}
	if prompt == "" {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(422)
		fmt.Fprint(writer, `{"error":{"type":"unprocessable_entity_error","message":"video description contains sensitive content (1026)","http_code":"422"}}`)
		return
	}
	if strings.HasPrefix(prompt, "controlled rejected") {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(422)
		fmt.Fprint(writer, `{"error":{"type":"unprocessable_entity_error","message":"video description contains sensitive content (1026)","http_code":"422"}}`)
		return
	}
	id := fmt.Sprintf("fixture-task-%d", videoOrder.Add(1))
	videoTasks[id] = &videoTask{states: []string{"queued", "running", "succeeded"}}
	writer.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(writer, `{"task_id":%q}`, id)
}

// videoQuery handles GET /v1/query/video_generation/{task_id}: each hit pops
// one deterministic answer; exhausted tasks keep answering their terminal
// state, and window-expired tasks answer the documented invalid task_id shell.
func videoQuery(writer http.ResponseWriter, request *http.Request, taskID string) {
	turnMutex.Lock()
	defer turnMutex.Unlock()
	task, ok := videoTasks[taskID]
	if !ok || strings.HasPrefix(taskID, "window-") {
		writer.Header().Set("Content-Type", "application/json")
		writer.WriteHeader(400)
		fmt.Fprint(writer, `{"type":"error","error":{"type":"bad_request_error","message":"invalid task_id: outside the 7 day window","http_code":"400"}}`)
		return
	}
	task.queryHits++
	state := "queued"
	if len(task.states) > 0 {
		state = task.states[0]
		task.states = task.states[1:]
	}
	writer.Header().Set("Content-Type", "application/json")
	payload := map[string]any{"status": state}
	if state == "succeeded" {
		payload["content"] = map[string]any{"url": "http://" + request.Host + "/v1/artifact/" + taskID}
		payload["usage"] = map[string]any{"total_seconds": 6}
	}
	json.NewEncoder(writer).Encode(payload)
}

// consoleJourney runs one isolated installation per viewport. The database is
// created and reopened by the shipped binary with an explicit SQLITE_PATH; the
// UI is served by the same production handler and SQLite store in-process so
// the controlled loopback upstream stays inside a test Policy, exactly as the
// product contract states ("受控 loopback 只存在于测试 Policy"). The controlled
// upstream is an isolated test fixture, not evidence of a real supplier
// integration.
func consoleJourney() error {
	return consoleJourneyAtWidth(0)
}

// consoleJourneyAtWidth runs the same isolated installation journey. A zero
// width covers all supported viewports; a specific width reruns only that
// viewport for the host browser recheck gate.
func consoleJourneyAtWidth(width int) error {
	binary := filepath.Join("bin", "model-relay")
	if _, err := os.Stat(binary); err != nil {
		return fmt.Errorf("console journey requires make build: %w", err)
	}
	upstreamListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return fmt.Errorf("console controlled upstream listener unavailable: %w", err)
	}
	var dispatched atomic.Int64
	// interruptSeen alternates the controlled interruption in pairs: within
	// each viewport journey the first dispatch whose first message is the
	// interrupt input ends the connection without usage or [DONE] (the gateway
	// treats that as stream_interrupted) and its resend succeeds, so the same
	// fixture process serves every width deterministically.
	var interruptSeen atomic.Int64
	upstream := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		// The artifact link is pre-signed (no Authorization header by v2
		// contract); every other fixture route requires the controlled bearer.
		if !strings.HasPrefix(request.URL.Path, "/v1/artifact/") && request.Header.Get("Authorization") != "Bearer controlled-console-upstream" {
			writer.WriteHeader(401)
			return
		}
		if request.Method == "GET" && request.URL.Path == "/test/facts" {
			writer.Header().Set("Content-Type", "application/json")
			json.NewEncoder(writer).Encode(map[string]any{"dispatches": dispatched.Load(), "turns": loggedTurns(), "video_creates": videoCreates.Load()})
			return
		}
		if request.Method == "GET" && request.URL.Path == "/v1/models" {
			writer.Header().Set("Content-Type", "application/json")
			// A controlled listing for the import journey: an already-routed
			// model (dedupe), a long but legal alias, legal `._-` characters,
			// and a remote ID whose default alias needs editing. This fixture is
			// an isolated test upstream, not a real supplier.
			fmt.Fprint(writer, `{"object":"list","data":[
				{"id":"controlled-model","object":"model"},
				{"id":"controlled-embedding-very-long-name-abcdefghijklmnopqrstuvwxyz-0123456789-ABCDEFGHIJKLMNOPQRSTUVWXYZ","object":"model"},
				{"id":"controlled.embedding_v2-alpha","object":"model"},
				{"id":"vendor/model:beta-1","object":"model"}
			]}`)
			return
		}
		// Controlled MiniMax v2 video surface. The artifact link is signed and
		// time-limited by contract, so it carries no Authorization header.
		if request.Method == "GET" && strings.HasPrefix(request.URL.Path, "/v1/artifact/") {
			if request.Header.Get("Authorization") != "" {
				writer.WriteHeader(401)
				return
			}
			writer.Header().Set("Content-Type", "video/mp4")
			fmt.Fprint(writer, videoArtifactPayload)
			return
		}
		if strings.HasPrefix(request.URL.Path, "/v1/query/video_generation/") {
			videoQuery(writer, request, strings.TrimPrefix(request.URL.Path, "/v1/query/video_generation/"))
			return
		}
		if request.Method == "POST" && request.URL.Path == "/v1/video_generation" {
			videoCreates.Add(1)
			videoCreate(writer, request)
			return
		}
		if request.Method != "POST" || request.URL.Path != "/v1/chat/completions" {
			writer.WriteHeader(404)
			return
		}
		var input struct {
			Stream   bool             `json:"stream"`
			Messages []fixtureMessage `json:"messages"`
		}
		if json.NewDecoder(request.Body).Decode(&input) != nil {
			writer.WriteHeader(400)
			return
		}
		dispatched.Add(1)
		recordTurn(input.Messages)
		if len(input.Messages) > 0 && (input.Messages[0].Content == "controlled double normal" || input.Messages[0].Content == "controlled double SSE") {
			select {
			case <-time.After(350 * time.Millisecond):
			case <-request.Context().Done():
				return
			}
		}
		if input.Stream {
			writer.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(writer, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"controlled SSE response\"}}]}\r\n\r\n")
			writer.(http.Flusher).Flush()
			if len(input.Messages) > 0 && input.Messages[0].Content == "controlled interrupt input" && interruptSeen.Add(1)%2 == 1 {
				return
			}
			if len(input.Messages) > 0 && input.Messages[0].Content == "controlled cancel input" {
				select {
				case <-request.Context().Done():
					return
				case <-time.After(5 * time.Second):
					return
				}
			}
			fmt.Fprint(writer, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":4,\"total_tokens\":7}}\r\n\r\ndata: [DONE]\r\n\r\n")
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		fmt.Fprint(writer, `{"id":"controlled-response","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"controlled upstream response"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`)
	})}
	go upstream.Serve(upstreamListener)
	defer upstream.Close()
	upstreamAddress := "http://" + upstreamListener.Addr().String() + "/v1"

	widths := []int{1280, 1440, 390}
	if width != 0 {
		widths = []int{width}
	}
	for _, width := range widths {
		resetVideoFixture()
		root, err := os.MkdirTemp("", fmt.Sprintf("relay-console-%d-", width))
		if err != nil {
			return err
		}
		installErr := func() error {
			defer os.RemoveAll(root)
			database := filepath.Join(root, "relay.db")
			keyFile := filepath.Join(root, "relay.key")
			environment := append(os.Environ(), "SQLITE_PATH="+database)
			initCommand := exec.Command(binary, "init", "--key-file", keyFile)
			initCommand.Env = environment
			output, err := initCommand.CombinedOutput()
			if err != nil {
				return fmt.Errorf("console init %d: %w %s", width, err, output)
			}
			password := strings.TrimSpace(strings.TrimPrefix(string(output), "Administrator password (shown once): "))
			if password == "" || strings.HasPrefix(password, "Administrator") {
				return fmt.Errorf("console init %d did not print a one-time password", width)
			}
			start := func() (*exec.Cmd, string, error) {
				command := exec.Command(binary, "serve", "--key-file", keyFile, "--listen", "127.0.0.1:0")
				command.Env = environment
				stdout, err := command.StdoutPipe()
				if err != nil {
					return nil, "", err
				}
				command.Stderr = os.Stderr
				if err = command.Start(); err != nil {
					return nil, "", err
				}
				ready := make(chan string, 1)
				go func() {
					scanner := bufio.NewScanner(stdout)
					for scanner.Scan() {
						line := scanner.Text()
						if strings.HasPrefix(line, "Model Relay listening on ") {
							ready <- strings.TrimSuffix(strings.TrimPrefix(line, "Model Relay listening on "), "/admin/")
							return
						}
					}
					ready <- ""
				}()
				select {
				case address := <-ready:
					if address == "" {
						return nil, "", fmt.Errorf("console serve %d did not become ready", width)
					}
					return command, address, nil
				case <-time.After(20 * time.Second):
					return nil, "", fmt.Errorf("console serve %d startup deadline exceeded", width)
				}
			}
			stop := func(command *exec.Cmd) error {
				if err := command.Process.Signal(syscall.SIGTERM); err != nil {
					return err
				}
				finished := make(chan error, 1)
				go func() { finished <- command.Wait() }()
				select {
				case err := <-finished:
					return err
				case <-time.After(15 * time.Second):
					command.Process.Kill()
					return fmt.Errorf("console serve %d stop deadline exceeded", width)
				}
			}
			location, err := relay.ResolveLocation("data", keyFile, database, false)
			if err != nil {
				return fmt.Errorf("console location %d: %w", width, err)
			}
			ui, err := startConsoleUI(location, upstreamListener.Addr().String())
			if err != nil {
				return fmt.Errorf("console UI %d: %w", width, err)
			}
			fmt.Fprintf(os.Stdout, "BROWSER_CONSOLE_SETUP width=%d schema=6 sqlite=custom serve=in-process-production-handler policy=controlled-loopback video_poll=1s\n", width)
			journey := exec.Command("node", "tests/browser/console.mjs")
			journey.Env = append(os.Environ(),
				"RELAY_CONSOLE_ORIGIN="+ui.origin,
				"RELAY_CONSOLE_PASSWORD="+password,
				"RELAY_CONSOLE_UPSTREAM="+upstreamAddress,
				"RELAY_CONSOLE_WIDTH="+fmt.Sprint(width),
			)
			journey.Stdout = os.Stdout
			journey.Stderr = os.Stderr
			runErr := journey.Run()
			closeErr := ui.stop()
			if runErr != nil {
				return fmt.Errorf("console journey %d: %w", width, runErr)
			}
			if closeErr != nil {
				return fmt.Errorf("console close %d: %w", width, closeErr)
			}
			// Restart the same installation and prove persisted facts survive.
			restarted, restartedOrigin, err := start()
			if err != nil {
				return err
			}
			if err = verifyConsolePersistence(restartedOrigin, password); err != nil {
				return fmt.Errorf("console restart %d: %w", width, err)
			}
			if err = stop(restarted); err != nil {
				return fmt.Errorf("console restart stop %d: %w", width, err)
			}
			return nil
		}()
		if installErr != nil {
			return installErr
		}
		fmt.Fprintf(os.Stdout, "BROWSER_CONSOLE width=%d result=passed provider=controlled_http_not_supplier\n", width)
	}
	return nil
}

// consoleUI is an in-process production handler over an isolated SQLite
// installation. Only the policy differs from `serve`: the controlled loopback
// fixture is admitted through TestAuthority, which the product deliberately
// keeps out of operator configuration. The binary still creates and reopens the
// database, and the restart readback below runs the real `serve` subcommand.
type consoleUI struct {
	origin string
	stop   func() error
}

func openConsoleHandler(location relay.Location, authority, testAuthority string) (http.Handler, func() error, error) {
	store, err := relay.OpenAt(location)
	if err != nil {
		return nil, nil, fmt.Errorf("open SQLITE_PATH installation: %w", err)
	}
	if store.Schema != 6 {
		store.Close()
		return nil, nil, fmt.Errorf("installation schema %d is not 6", store.Schema)
	}
	var handler http.Handler = relay.New(store, relay.Config{
		Authority: authority,
		Version:   "console-controlled-verification",
		Policy:    relay.Policy{TestAuthority: testAuthority},
		// The journey still exercises the real poll worker; only the cadence
		// is accelerated so three deterministic transitions complete in
		// seconds instead of the production 10-second ticks.
		VideoPollInterval: time.Second,
	})
	// The worker owns a dedicated cancelable context: ui.stop cancels it
	// before waiting, so the poll loop and any in-flight provider call release
	// deterministically and the SQLite store closes uncontended. A
	// context.Background start here is exactly the shutdown defect this
	// harness must not reintroduce — serve itself cancels the root context.
	workerContext, cancelWorker := context.WithCancel(context.Background())
	handler.(*relay.Server).StartVideoWorker(workerContext)
	return handler, func() error {
		cancelWorker()
		handler.(*relay.Server).StopVideoWorker()
		return store.Close()
	}, nil
}

func startConsoleUI(location relay.Location, testAuthority string) (*consoleUI, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listener unavailable: %w", err)
	}
	authority := listener.Addr().String()
	handler, closeStore, err := openConsoleHandler(location, authority, testAuthority)
	if err != nil {
		listener.Close()
		return nil, err
	}
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    32 * 1024,
		Handler:           handler,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = server.Serve(listener)
	}()
	return &consoleUI{
		origin: "http://" + authority,
		stop: func() error {
			_ = server.Close()
			<-done
			return closeStore()
		},
	}, nil
}

func verifyConsolePersistence(origin, password string) error {
	client := &http.Client{Timeout: 10 * time.Second}
	login, err := http.NewRequest("POST", origin+"/admin/api/login", strings.NewReader(fmt.Sprintf(`{"account":"admin","password":%q}`, password)))
	if err != nil {
		return err
	}
	login.Header.Set("Content-Type", "application/json")
	login.Header.Set("Origin", origin)
	response, err := client.Do(login)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return fmt.Errorf("restart login status %d", response.StatusCode)
	}
	var session struct {
		CSRF string `json:"csrf"`
	}
	if json.NewDecoder(response.Body).Decode(&session) != nil {
		return fmt.Errorf("restart login response invalid")
	}
	var cookie string
	for _, value := range response.Cookies() {
		if value.Name == "mr_session" {
			cookie = value.Value
		}
	}
	request, err := http.NewRequest("GET", origin+"/admin/api/workspace/requests", nil)
	if err != nil {
		return err
	}
	request.AddCookie(&http.Cookie{Name: "mr_session", Value: cookie})
	request.Header.Set("X-CSRF-Token", session.CSRF)
	response, err = client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	var records struct {
		Total int `json:"total"`
	}
	if response.StatusCode != 200 || json.NewDecoder(response.Body).Decode(&records) != nil || records.Total < 1 {
		return fmt.Errorf("restart did not retain request history: status=%d total=%d", response.StatusCode, records.Total)
	}
	return nil
}
