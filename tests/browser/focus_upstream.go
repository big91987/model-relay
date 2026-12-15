package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// focusUpstreamToken is the credential the focus journey configures on its
// isolated upstream and the only bearer this test fixture accepts. The
// fixture is explicitly a controlled loopback test upstream, never a supplier
// integration or product default.
const focusUpstreamToken = "controlled-focus-upstream"

type focusUpstreamRecord struct {
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
}

// focusUpstreamFixture is an isolated controlled chat upstream started per
// focused journey viewport. It records every dispatched request body and
// headers so the journey can assert the real request content, and scripts
// deterministic failure, interruption, hang and delay cases from markers in
// the latest user message.
type focusUpstreamFixture struct {
	address string
	url     string
	server  *http.Server

	mu         sync.Mutex
	dispatches int
	counts     map[string]int
	requests   []focusUpstreamRecord
}

func startFocusUpstream() (*focusUpstreamFixture, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("focus controlled upstream listener unavailable: %w", err)
	}
	fixture := &focusUpstreamFixture{counts: map[string]int{}}
	fixture.address = listener.Addr().String()
	fixture.url = "http://" + fixture.address + "/v1"
	fixture.server = &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler:           http.HandlerFunc(fixture.serveHTTP),
	}
	go func() {
		_ = fixture.server.Serve(listener)
	}()
	return fixture, nil
}

func (fixture *focusUpstreamFixture) close() error {
	if err := fixture.server.Close(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func (fixture *focusUpstreamFixture) facts() map[string]any {
	fixture.mu.Lock()
	defer fixture.mu.Unlock()
	requests := make([]focusUpstreamRecord, len(fixture.requests))
	copy(requests, fixture.requests)
	return map[string]any{"dispatches": fixture.dispatches, "requests": requests}
}

func focusFailure(writer http.ResponseWriter, status int) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	fmt.Fprint(writer, `{"error":{"type":"controlled_test_upstream","code":"upstream_error","message":"controlled focus upstream failure"}}`)
}

func focusWait(request *http.Request, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-request.Context().Done():
		return false
	}
}

func (fixture *focusUpstreamFixture) serveHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.URL.Path == "/test/facts" {
		if request.Method != http.MethodGet || request.Header.Get("Authorization") != "Bearer "+focusUpstreamToken {
			http.NotFound(writer, request)
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(fixture.facts())
		return
	}
	if request.URL.Path != "/v1/chat/completions" || request.Method != http.MethodPost {
		http.NotFound(writer, request)
		return
	}
	if request.Header.Get("Authorization") != "Bearer "+focusUpstreamToken {
		writer.WriteHeader(http.StatusUnauthorized)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(request.Body, 1<<20))
	if err != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	var input struct {
		Model    string `json:"model"`
		Stream   bool   `json:"stream"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &input); err != nil {
		writer.WriteHeader(http.StatusBadRequest)
		return
	}
	lastUser := ""
	for _, message := range input.Messages {
		if message.Role == "user" {
			lastUser = message.Content
		}
	}
	headers := map[string]string{}
	for _, name := range []string{"Authorization", "Content-Type", "Accept", "X-Request-ID"} {
		headers[name] = request.Header.Get(name)
	}
	fixture.mu.Lock()
	fixture.dispatches++
	fixture.counts[lastUser]++
	count := fixture.counts[lastUser]
	fixture.requests = append(fixture.requests, focusUpstreamRecord{
		Headers: headers,
		Body:    json.RawMessage(append([]byte(nil), raw...)),
	})
	fixture.mu.Unlock()

	has := func(marker string) bool { return strings.Contains(lastUser, marker) }
	answerName := "answer"
	if start := strings.Index(lastUser, "[a="); start >= 0 {
		rest := lastUser[start+3:]
		if end := strings.Index(rest, "]"); end > 0 && end <= 32 {
			candidate := rest[:end]
			valid := true
			for _, character := range candidate {
				if !(character >= 'a' && character <= 'z' || character >= '0' && character <= '9' || character == '-') {
					valid = false
					break
				}
			}
			if valid && candidate != "" {
				answerName = candidate
			}
		}
	}
	answer := fmt.Sprintf("controlled %s reply %d", answerName, count)

	switch {
	case has("[focus http-error]"):
		focusFailure(writer, http.StatusBadRequest)
		return
	case has("[focus error-second]") && count == 2:
		focusFailure(writer, http.StatusBadRequest)
		return
	case has("[focus delay]") && !focusWait(request, 350*time.Millisecond):
		return
	}
	if input.Stream && has("[focus interrupt-second]") && count == 2 {
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"controlled interrupted fragment\"}}]}\n\n")
		writer.(http.Flusher).Flush()
		return
	}
	if input.Stream && has("[focus hang-second]") && count == 2 {
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(writer, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"controlled hanging fragment\"}}]}\n\n")
		writer.(http.Flusher).Flush()
		select {
		case <-request.Context().Done():
		case <-time.After(15 * time.Second):
		}
		return
	}
	if input.Stream {
		writer.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(writer, "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", answer)
		writer.(http.Flusher).Flush()
		fmt.Fprint(writer, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":3,\"completion_tokens\":4,\"total_tokens\":7}}\n\ndata: [DONE]\n\n")
		return
	}
	writer.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(writer, `{"id":"controlled-focus-response","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`, answer)
}
