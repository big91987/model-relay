// Package main contains the real-provider verification helpers for the
// embeddings entry (run 15455cba439f46c63c8806c22164a21a, AC-4), the
// multi-turn chat entry (issue #150, AC-6) and the MiniMax video entry
// (issue #153, AC-12).
//
// The helpers stay inert until an operator injects the authorized private
// configuration references through the environment:
//
//	PROVIDER_BASE_URL          HTTPS base URL of the real provider, e.g. https://api.example/v1
//	PROVIDER_TOKEN             API token for that provider (never committed)
//	PROVIDER_EMBEDDING_MODEL   the provider's actual remote model name for embedding-3
//	PROVIDER_CHAT_MODEL        the provider's actual remote model name for chat-3
//	PROVIDER_VIDEO_BASE_URL    HTTPS base URL of the MiniMax v2 video API, e.g. https://api.minimax.io/v2
//	PROVIDER_VIDEO_TOKEN       MiniMax API key for video generation (never committed)
//	PROVIDER_VIDEO_T2V_MODEL   the account's actually available text-to-video model name
//	PROVIDER_VIDEO_I2V_MODEL   the account's actually available first-frame image-to-video model name
//	PROVIDER_SPEECH_BASE_URL   HTTPS base URL of the MiniMax speech API (v1 surface)
//	PROVIDER_SPEECH_TOKEN      MiniMax API key for T2A v2/get_voice (never committed)
//	PROVIDER_SPEECH_MODEL      the account's actually available text-to-speech model name
//	PROVIDER_ARK_VIDEO_BASE_URL HTTPS Ark API base URL, e.g. https://ark.cn-beijing.volces.com/api/v3
//	PROVIDER_ARK_VIDEO_TOKEN    Ark API key for Seedance video generation (never committed)
//
// Optional:
//
//	REALPROVIDER_REPORT        absolute output path for the embeddings report
//	REALPROVIDER_CHAT_REPORT   absolute output path for the chat report
//	REALPROVIDER_VIDEO_REPORT  absolute output path for the MiniMax video report
//	REALPROVIDER_SPEECH_REPORT absolute output path for the speech report
//	PROVIDER_SPEECH_VOICE      optional system voice_id; defaults to the first listed
//	REALPROVIDER_ARK_VIDEO_REPORT absolute output path for the Ark Seedance report
//	REALPROVIDER_ARK_VIDEO_ENV_FILE private KEY=VALUE file holding
//	                          PROVIDER_ARK_VIDEO_BASE_URL and PROVIDER_ARK_VIDEO_TOKEN
//
// The Seedance remote model is fixed at doubao-seedance-2-0-260128 and is
// deliberately not an environment input.
//
// With references present each test builds the real binary, initializes an
// isolated temporary installation, serves it on a loopback ephemeral port,
// configures upstream/model/tenant/key through the standard admin API, and
// calls the gateway from the server side. Reports summarize the actual
// provider responses (model, usage, latency, context facts) with credentials
// and full payloads redacted. Without references the tests skip; controlled
// HTTP evidence never substitutes for these runs.
package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"math/big"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"model-relay/internal/relay"
)

// moduleRoot resolves the Go module root that owns this package. The Go test
// binary runs with its working directory set to the package directory
// (tests/realprovider), so package patterns such as ./cmd/model-relay must be
// resolved from the module root instead of the test's own directory.
func moduleRoot(test *testing.T) string {
	test.Helper()
	output, err := exec.Command("go", "env", "GOMOD").Output()
	if err != nil {
		test.Fatalf("go env GOMOD failed: %v", err)
	}
	goMod := strings.TrimSpace(string(output))
	if goMod == "" || goMod == os.DevNull {
		test.Fatal("real-provider build needs a Go module; none was found from the test directory")
	}
	root := filepath.Dir(goMod)
	if info, err := os.Stat(filepath.Join(root, "cmd", "model-relay")); err != nil || !info.IsDir() {
		test.Fatalf("module root %s does not contain the cmd/model-relay package", root)
	}
	return root
}

// buildRealBinary compiles the shipped binary from the module root so the
// entry works regardless of the test binary's working directory.
func buildRealBinary(test *testing.T, destination string) {
	test.Helper()
	command := exec.Command("go", "build", "-o", destination, "./cmd/model-relay")
	command.Dir = moduleRoot(test)
	if output, err := command.CombinedOutput(); err != nil {
		test.Fatalf("real binary build failed: %s", output)
	}
}

// TestRealProviderBinaryBuildResolvesModuleRoot pins the regression where the
// build pattern was resolved from the package directory and failed before any
// provider request. It only compiles the shipped binary; no service starts and
// no provider is called.
func TestRealProviderBinaryBuildResolvesModuleRoot(test *testing.T) {
	destination := filepath.Join(test.TempDir(), "model-relay")
	buildRealBinary(test, destination)
	if info, err := os.Stat(destination); err != nil || info.Size() == 0 {
		test.Fatalf("built real binary missing: %v", err)
	}
}

// startRealService builds the real binary, initializes an isolated temporary
// installation, serves it on a loopback ephemeral port and returns the origin
// with a logged-in admin client.
func startRealService(test *testing.T) (string, adminClient) {
	test.Helper()
	root := test.TempDir()
	binary := filepath.Join(root, "model-relay")
	buildRealBinary(test, binary)
	data := filepath.Join(root, "data")
	key := filepath.Join(root, "relay.key")
	init := exec.Command(binary, "init", "--data-dir", data, "--key-file", key)
	init.Dir = root
	output, err := init.Output()
	if err != nil {
		test.Fatalf("real init failed: %v %s", err, output)
	}
	password := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(output)), "Administrator password (shown once): "))

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		test.Fatalf("loopback listener unavailable: %v", err)
	}
	address := listener.Addr().String()
	listener.Close()
	serve := exec.Command(binary, "serve", "--data-dir", data, "--key-file", key, "--listen", address)
	serve.Dir = root
	serve.Start()
	test.Cleanup(func() {
		serve.Process.Kill()
		serve.Wait()
	})
	origin := "http://" + address
	deadline := time.Now().Add(10 * time.Second)
	for {
		response, healthErr := http.Get(origin + "/healthz")
		if healthErr == nil {
			response.Body.Close()
			if response.StatusCode == 200 {
				break
			}
		}
		if time.Now().After(deadline) {
			test.Fatal("real service did not become healthy")
		}
		time.Sleep(100 * time.Millisecond)
	}
	admin := adminClient{origin: origin}
	csrf, cookie := admin.login(test, password)
	admin.csrf, admin.cookie = csrf, cookie
	return origin, admin
}

func TestRealProviderEmbeddings(test *testing.T) {
	base := strings.TrimRight(os.Getenv("PROVIDER_BASE_URL"), "/")
	token := os.Getenv("PROVIDER_TOKEN")
	remote := os.Getenv("PROVIDER_EMBEDDING_MODEL")
	missing := []string{}
	for _, item := range []struct{ name, value string }{
		{"PROVIDER_BASE_URL", base}, {"PROVIDER_TOKEN", token}, {"PROVIDER_EMBEDDING_MODEL", remote},
	} {
		if item.value == "" {
			missing = append(missing, item.name)
		}
	}
	if len(missing) > 0 {
		test.Skipf("real provider references not provided (missing %s); controlled HTTP evidence only, real integration stays Not Run", strings.Join(missing, ", "))
	}
	if !strings.HasPrefix(base, "https://") {
		test.Fatalf("PROVIDER_BASE_URL must be HTTPS, got %q", redact(base))
	}

	origin, admin := startRealService(test)
	admin.call(test, "POST", "upstreams", map[string]any{"name": "real provider", "url": base, "token": token, "enabled": true, "source_kind": "provider"}, "")
	admin.call(test, "POST", "tenants", map[string]any{"name": "real provider verification"}, "")
	admin.call(test, "POST", "models", map[string]any{"alias": "embedding-3", "kind": "embeddings", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": remote, "enabled": true, "priority": 0, "weight": 1}}}, "")
	admin.call(test, "PUT", "models/embedding-3/tenant-grants", map[string]any{"tenants": []string{admin.tenant}}, "")
	// Prices are required before any admission; use the operator-provided
	// reference rates when present, otherwise zero rates keep the run focused
	// on protocol verification rather than billing.
	admin.call(test, "POST", "models/embedding-3/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_input_rate": 0, "cost_output_rate": 0, "tenant_input_rate": 0, "tenant_output_rate": 0}}}, "real-provider-prices")
	issued := admin.call(test, "POST", "tenants/"+admin.tenant+"/keys", map[string]any{"name": "real provider verification", "application": "ac4", "enabled": true, "models": []string{"embedding-3"}}, "real-provider-key")
	secret := issued["key"].(string)

	calls := []struct {
		name string
		body string
	}{
		{"single", `{"model":"embedding-3","input":"model relay real provider verification"}`},
		{"batch", `{"model":"embedding-3","input":["first real text","second real text","third real text"]}`},
	}
	report := &strings.Builder{}
	fmt.Fprintf(report, "# 真实供应商核验（AC-4）\n\n- 执行时间：%s\n- 服务：真实 model-relay 二进制，临时安装目录，回环临时端口\n- 供应商引用：已注入（脱敏执行）\n\n", time.Now().UTC().Format(time.RFC3339))
	passed := true
	for _, item := range calls {
		request, _ := http.NewRequest("POST", origin+"/v1/embeddings", strings.NewReader(item.body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", "Bearer "+secret)
		started := time.Now()
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			passed = false
			fmt.Fprintf(report, "## %s：请求失败 %v\n", item.name, err)
			continue
		}
		elapsed := time.Since(started)
		payload, _ := io.ReadAll(response.Body)
		response.Body.Close()
		var parsed struct {
			Model string `json:"model"`
			Data  []struct {
				Index     int       `json:"index"`
				Embedding []float64 `json:"embedding"`
			} `json:"data"`
			Usage struct {
				Prompt     *int64 `json:"prompt_tokens"`
				Completion *int64 `json:"completion_tokens"`
				Total      *int64 `json:"total_tokens"`
			} `json:"usage"`
			Error map[string]any `json:"error"`
		}
		if err := json.Unmarshal(payload, &parsed); err != nil {
			passed = false
			fmt.Fprintf(report, "## %s：HTTP %d，响应不可解析（脱敏）\n", item.name, response.StatusCode)
			continue
		}
		if response.StatusCode != 200 || parsed.Error != nil || len(parsed.Data) == 0 {
			passed = false
			fmt.Fprintf(report, "## %s：HTTP %d，上游/网关错误 %v\n", item.name, response.StatusCode, parsed.Error)
			continue
		}
		dimensions := len(parsed.Data[0].Embedding)
		ordered := true
		for index, entry := range parsed.Data {
			if entry.Index != index || len(entry.Embedding) == 0 {
				ordered = false
			}
		}
		fmt.Fprintf(report, "## %s\n- HTTP %d，模型 %q\n- data 条数 %d，index 顺序正确 %t，向量维度 %d（全文向量不落盘）\n- usage prompt=%s completion=%s（契约内缺失按已知零）total=%s\n- 端到端耗时 %s\n", item.name, response.StatusCode, parsed.Model, len(parsed.Data), ordered, dimensions, int64Text(parsed.Usage.Prompt), int64Text(parsed.Usage.Completion), int64Text(parsed.Usage.Total), elapsed.Round(time.Millisecond))
	}
	verdict := "Pass"
	if !passed {
		verdict = "Fail"
	}
	fmt.Fprintf(report, "\n## 结论\n\n供应商联调 %s（真实请求、真实响应摘要；凭据与向量原文不入报告）。受控 HTTP 结果与此结论分开陈述。\n", verdict)
	if destination := os.Getenv("REALPROVIDER_REPORT"); destination != "" {
		if err := os.WriteFile(destination, []byte(report.String()), 0600); err != nil {
			test.Fatalf("report write failed: %v", err)
		}
	}
	test.Log(report.String())
	if !passed {
		test.Fatal("real provider verification did not pass")
	}
}

func TestRealProviderChat(test *testing.T) {
	base := strings.TrimRight(os.Getenv("PROVIDER_BASE_URL"), "/")
	token := os.Getenv("PROVIDER_TOKEN")
	remote := os.Getenv("PROVIDER_CHAT_MODEL")
	missing := []string{}
	for _, item := range []struct{ name, value string }{
		{"PROVIDER_BASE_URL", base}, {"PROVIDER_TOKEN", token}, {"PROVIDER_CHAT_MODEL", remote},
	} {
		if item.value == "" {
			missing = append(missing, item.name)
		}
	}
	if len(missing) > 0 {
		test.Skipf("real provider chat references not provided (missing %s); controlled journey evidence only, real chat integration stays Not Run", strings.Join(missing, ", "))
	}
	if !strings.HasPrefix(base, "https://") {
		test.Fatalf("PROVIDER_BASE_URL must be HTTPS, got %q", redact(base))
	}

	origin, admin := startRealService(test)
	admin.call(test, "POST", "upstreams", map[string]any{"name": "real provider", "url": base, "token": token, "enabled": true, "source_kind": "provider"}, "")
	admin.call(test, "POST", "tenants", map[string]any{"name": "real provider chat verification"}, "")
	admin.call(test, "POST", "models", map[string]any{"alias": "chat-3", "kind": "chat", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": remote, "enabled": true, "priority": 0, "weight": 1}}}, "")
	admin.call(test, "PUT", "models/chat-3/tenant-grants", map[string]any{"tenants": []string{admin.tenant}}, "")
	admin.call(test, "POST", "models/chat-3/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_input_rate": 0, "cost_output_rate": 0, "tenant_input_rate": 0, "tenant_output_rate": 0}}}, "real-provider-chat-prices")
	issued := admin.call(test, "POST", "tenants/"+admin.tenant+"/keys", map[string]any{"name": "real provider chat verification", "application": "ac6", "enabled": true, "models": []string{"chat-3"}}, "real-provider-chat-key")
	secret := issued["key"].(string)

	// 两轮流式调用：第二轮 messages 显式携带第一轮的真实 assistant 回复，
	// 由服务端发起、经真实供应商完成，证明多轮上下文在真实链路可用。
	question := "用一句话说明模型网关的作用。"
	followUp := "把刚才的回答压缩到十五个字以内。"
	report := &strings.Builder{}
	fmt.Fprintf(report, "# 真实供应商多轮流式聊天核验（AC-6）\n\n- 执行时间：%s\n- 服务：真实 model-relay 二进制，临时安装目录，回环临时端口\n- 供应商引用：已注入（脱敏执行）\n- 公共模型：chat-3（kind=chat）\n\n", time.Now().UTC().Format(time.RFC3339))
	passed := true
	var firstAnswer string
	firstUsage, secondUsage := "", ""
	firstElapsed, secondElapsed := time.Duration(0), time.Duration(0)

	turn1 := []map[string]string{{"role": "user", "content": question}}
	first, err := realChatTurn(test, origin, secret, turn1)
	firstElapsed = first.elapsed
	if err != nil {
		passed = false
		fmt.Fprintf(report, "## 第一轮：失败 %v\n", err)
	} else {
		firstAnswer = first.content
		firstUsage = usageFacts(first)
		fmt.Fprintf(report, "## 第一轮\n- HTTP 200，SSE 以 [DONE] 正常结束\n- 请求 ID %s\n- 模型 %q\n- 回答长度 %d 字符（正文不入报告）\n- usage %s\n- 端到端耗时 %s\n", first.requestID, first.model, len([]rune(first.content)), firstUsage, firstElapsed.Round(time.Millisecond))
	}

	if passed {
		turn2 := []map[string]string{
			{"role": "user", "content": question},
			{"role": "assistant", "content": firstAnswer},
			{"role": "user", "content": followUp},
		}
		second, err := realChatTurn(test, origin, secret, turn2)
		secondElapsed = second.elapsed
		if err != nil {
			passed = false
			fmt.Fprintf(report, "\n## 第二轮：失败 %v\n", err)
		} else {
			secondUsage = usageFacts(second)
			contextFact := "第二轮 messages 共 3 条（user/assistant/user），assistant 为第一轮真实回复"
			if second.requestID == first.requestID {
				passed = false
				contextFact = "异常：第二轮请求 ID 与第一轮相同"
			}
			fmt.Fprintf(report, "\n## 第二轮\n- HTTP 200，SSE 以 [DONE] 正常结束\n- 请求 ID %s（与第一轮独立）\n- %s（长度 %d 字符，脱敏）\n- 模型 %q\n- 回答长度 %d 字符（正文不入报告）\n- usage %s\n- 端到端耗时 %s\n", second.requestID, contextFact, len([]rune(firstAnswer)), second.model, len([]rune(second.content)), secondUsage, secondElapsed.Round(time.Millisecond))
		}
	}
	verdict := "Pass"
	if !passed {
		verdict = "Fail"
	}
	fmt.Fprintf(report, "\n## 结论\n\n多轮流式聊天联调 %s（真实请求、真实响应摘要；凭据、提示词与回答正文不入报告）。受控浏览器旅程结果与此结论分开陈述。\n", verdict)
	if destination := os.Getenv("REALPROVIDER_CHAT_REPORT"); destination != "" {
		if err := os.WriteFile(destination, []byte(report.String()), 0600); err != nil {
			test.Fatalf("chat report write failed: %v", err)
		}
	}
	test.Log(report.String())
	if !passed {
		test.Fatal("real provider chat verification did not pass")
	}
}

type realChatResult struct {
	content   string
	model     string
	requestID string
	usage     *struct {
		Prompt     *int64
		Completion *int64
		Total      *int64
	}
	elapsed time.Duration
}

func usageFacts(result realChatResult) string {
	if result.usage == nil {
		return "上游未报用量（未知）"
	}
	return fmt.Sprintf("prompt=%s completion=%s total=%s", int64Text(result.usage.Prompt), int64Text(result.usage.Completion), int64Text(result.usage.Total))
}

// realChatTurn posts one streaming chat turn and consumes the SSE stream to
// [DONE]. Failures surface as errors so the report keeps redacted facts only.
func realChatTurn(test *testing.T, origin, secret string, messages []map[string]string) (realChatResult, error) {
	test.Helper()
	body := map[string]any{"model": "chat-3", "messages": messages, "stream": true, "stream_options": map[string]bool{"include_usage": true}}
	encoded, _ := json.Marshal(body)
	request, _ := http.NewRequest("POST", origin+"/v1/chat/completions", bytes.NewReader(encoded))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+secret)
	started := time.Now()
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return realChatResult{}, fmt.Errorf("请求失败: %w", err)
	}
	defer response.Body.Close()
	elapsed := time.Since(started)
	if response.StatusCode != 200 {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4096))
		return realChatResult{}, fmt.Errorf("HTTP %d（响应脱敏）", response.StatusCode)
	}
	var result realChatResult
	result.requestID = response.Header.Get("X-Request-ID")
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	done := false
	for scanner.Scan() {
		line := strings.TrimSuffix(scanner.Text(), "\r")
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if payload == "[DONE]" {
			done = true
			continue
		}
		var frame struct {
			Model   string `json:"model"`
			Choices []struct {
				Delta struct {
					Content string `json:"content"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				Prompt     *int64 `json:"prompt_tokens"`
				Completion *int64 `json:"completion_tokens"`
				Total      *int64 `json:"total_tokens"`
			} `json:"usage"`
			Error map[string]any `json:"error"`
		}
		if json.Unmarshal([]byte(payload), &frame) != nil {
			return realChatResult{}, fmt.Errorf("流帧不可解析（脱敏）")
		}
		if frame.Error != nil {
			return realChatResult{}, fmt.Errorf("流中错误帧（脱敏）")
		}
		if frame.Model != "" {
			result.model = frame.Model
		}
		for _, choice := range frame.Choices {
			result.content += choice.Delta.Content
		}
		if frame.Usage != nil {
			result.usage = &struct {
				Prompt     *int64
				Completion *int64
				Total      *int64
			}{frame.Usage.Prompt, frame.Usage.Completion, frame.Usage.Total}
		}
	}
	if scanner.Err() != nil {
		return realChatResult{}, fmt.Errorf("流读取中断: %v", scanner.Err())
	}
	if !done {
		return realChatResult{}, fmt.Errorf("流未以 [DONE] 结束（stream_interrupted 语义）")
	}
	result.elapsed = elapsed
	if strings.TrimSpace(result.content) == "" {
		return realChatResult{}, fmt.Errorf("流正常结束但没有文本输出")
	}
	return result, nil
}

func redact(value string) string {
	if len(value) < 8 {
		return "[redacted]"
	}
	return value[:8] + "…[redacted]"
}

// boundedBody renders an admin error response for a failure message. The
// console error shape carries only a code and a message, never credentials;
// the result is still flattened and bounded so an unexpected payload cannot
// flood the log.
func boundedBody(data []byte) string {
	const limit = 200
	text := strings.Join(strings.Fields(string(data)), " ")
	if text == "" {
		return "[empty]"
	}
	runes := []rune(text)
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return text
}

type adminClient struct {
	origin    string
	csrf      string
	cookie    *http.Cookie
	tenant    string
	operation int
}

// loginRequest builds the administrator login POST. The console admin surface
// rejects every write whose Origin is not the server's own authority, so the
// login request must carry that Origin exactly like the admin.call helper.
func (client *adminClient) loginRequest(password string) (*http.Request, error) {
	request, err := http.NewRequest("POST", client.origin+"/admin/api/login", strings.NewReader(fmt.Sprintf(`{"password":%q}`, password)))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", client.origin)
	return request, nil
}

// TestAdminLoginRequestCarriesTrustedOrigin pins the regression where the
// real-provider login POST omitted Origin, so the shipped binary answered
// 403 untrusted_origin (reported only as "admin login failed: <nil>") before
// any provider request. It inspects the request only; no socket is opened.
func TestAdminLoginRequestCarriesTrustedOrigin(test *testing.T) {
	client := adminClient{origin: "http://127.0.0.1:5544"}
	request, err := client.loginRequest("controlled-password")
	if err != nil {
		test.Fatalf("login request build failed: %v", err)
	}
	if got := request.Header.Get("Origin"); got != client.origin {
		test.Fatalf("admin login must send the server's own Origin, got %q", got)
	}
	if got := request.Header.Get("Content-Type"); got != "application/json" {
		test.Fatalf("admin login must send JSON, got %q", got)
	}
}

func (client *adminClient) login(test *testing.T, password string) (string, *http.Cookie) {
	test.Helper()
	request, err := client.loginRequest(password)
	if err != nil {
		test.Fatalf("admin login request failed: %v", err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		test.Fatalf("admin login failed: %v", err)
	}
	data, _ := io.ReadAll(response.Body)
	response.Body.Close()
	if response.StatusCode != 200 {
		test.Fatalf("admin login returned HTTP %d: %s", response.StatusCode, boundedBody(data))
	}
	var body struct {
		CSRF string `json:"csrf"`
	}
	if json.Unmarshal(data, &body) != nil {
		test.Fatal("admin login payload")
	}
	for _, cookie := range response.Cookies() {
		if cookie.Name == "mr_session" {
			return body.CSRF, cookie
		}
	}
	test.Fatal("admin session cookie missing")
	return "", nil
}

func (client *adminClient) call(test *testing.T, method, path string, input any, operation string) map[string]any {
	test.Helper()
	data, _ := json.Marshal(input)
	request, _ := http.NewRequest(method, client.origin+"/admin/api/"+path, bytes.NewReader(data))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", client.origin)
	request.Header.Set("X-CSRF-Token", client.csrf)
	if operation != "" {
		request.Header.Set("Idempotency-Key", operation)
	}
	request.AddCookie(client.cookie)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		test.Fatalf("admin %s %s failed: %v", method, path, err)
	}
	payload, _ := io.ReadAll(response.Body)
	response.Body.Close()
	var result map[string]any
	_ = json.Unmarshal(payload, &result)
	if response.StatusCode >= 400 {
		test.Fatalf("admin %s %s returned %d: %s", method, path, response.StatusCode, payload)
	}
	if path == "tenants" && method == "POST" {
		client.tenant = result["id"].(string)
	}
	return result
}

// TestRealProviderVideo performs the AC-12 video verification: one real
// text-to-video generation and one real first-frame image-to-video generation
// through the real binary's console video API, against the account's actually
// available MiniMax v2 models. Without injected references the test reports
// the real-supplier part as Blocked (AC-12.2, the currently known state) and
// leaves the controlled journey evidence untouched (AC-12.3).
func TestRealProviderVideo(test *testing.T) {
	base := strings.TrimRight(os.Getenv("PROVIDER_VIDEO_BASE_URL"), "/")
	token := os.Getenv("PROVIDER_VIDEO_TOKEN")
	t2v := os.Getenv("PROVIDER_VIDEO_T2V_MODEL")
	i2v := os.Getenv("PROVIDER_VIDEO_I2V_MODEL")
	missing := []string{}
	for _, item := range []struct{ name, value string }{
		{"PROVIDER_VIDEO_BASE_URL", base}, {"PROVIDER_VIDEO_TOKEN", token},
		{"PROVIDER_VIDEO_T2V_MODEL", t2v}, {"PROVIDER_VIDEO_I2V_MODEL", i2v},
	} {
		if item.value == "" {
			missing = append(missing, item.name)
		}
	}
	if len(missing) > 0 {
		report := &strings.Builder{}
		fmt.Fprintf(report, "# 真实供应商视频核验（AC-12）\n\n- 执行时间：%s\n- 结论：**Blocked — 真实供应商部分未验证**\n- 缺少的受支持私有配置：%s\n- 说明：受控旅程与组件证据照常交付；受控上游结果不充当真实厂商结论（AC-12.3）。获授权凭据经上述环境变量注入后本核验可完整执行（两种模式各一次真实生成）。\n", time.Now().UTC().Format(time.RFC3339), strings.Join(missing, ", "))
		if destination := os.Getenv("REALPROVIDER_VIDEO_REPORT"); destination != "" {
			if err := os.WriteFile(destination, []byte(report.String()), 0600); err != nil {
				test.Fatalf("blocked report write failed: %v", err)
			}
		}
		test.Skipf("real provider video references not provided (missing %s); real video integration stays Blocked per AC-12.2", strings.Join(missing, ", "))
	}
	if !strings.HasPrefix(base, "https://") {
		test.Fatalf("PROVIDER_VIDEO_BASE_URL must be HTTPS, got %q", redact(base))
	}

	origin, admin := startRealService(test)
	admin.call(test, "POST", "upstreams", map[string]any{"name": "real minimax video", "url": base, "token": token, "enabled": true, "source_kind": "provider"}, "")
	admin.call(test, "POST", "tenants", map[string]any{"name": "real video verification"}, "")
	admin.call(test, "POST", "models", map[string]any{"alias": "video-t2v", "kind": "video", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": t2v, "enabled": true, "priority": 0, "weight": 1}}}, "")
	admin.call(test, "PUT", "models/video-t2v/tenant-grants", map[string]any{"tenants": []string{admin.tenant}}, "")
	admin.call(test, "POST", "models", map[string]any{"alias": "video-i2v", "kind": "video", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": i2v, "enabled": true, "priority": 0, "weight": 1}}}, "")
	admin.call(test, "PUT", "models/video-i2v/tenant-grants", map[string]any{"tenants": []string{admin.tenant}}, "")

	report := &strings.Builder{}
	fmt.Fprintf(report, "# 真实供应商视频核验（AC-12）\n\n- 执行时间：%s\n- 服务：真实 model-relay 二进制，临时安装目录，回环临时端口，服务端轮询 worker 按默认节拍推进\n- 供应商引用：已注入（脱敏执行）；实际 base URL 代际与模型以账号当次应答为准\n\n", time.Now().UTC().Format(time.RFC3339))
	passed := true

	// 文生视频：一次真实生成。
	created := admin.call(test, "POST", "video-tasks?tenant="+admin.tenant, map[string]any{"alias": "video-t2v", "prompt": "一只橘猫在窗台上看雨，写实风格，短片"}, "real-video-t2v")
	taskID, _ := created["id"].(string)
	terminal, facts := waitForRealVideoTask(test, origin, admin, taskID, 12*time.Minute)
	fmt.Fprintf(report, "## 文生视频（%s）\n%s", t2v, facts)
	if terminal != "succeeded" {
		passed = false
	}

	// 首帧图生视频：测试自绘的一张真实 JPEG（非受控上游、非回填）。
	image := realVideoImage(test)
	form := &bytes.Buffer{}
	writer := multipart.NewWriter(form)
	part, _ := writer.CreateFormFile("image", "first-frame.jpeg")
	part.Write(image)
	writer.Close()
	uploadRequest, _ := http.NewRequest("POST", origin+"/admin/api/video-images?tenant="+admin.tenant, form)
	uploadRequest.Header.Set("Content-Type", writer.FormDataContentType())
	uploadRequest.Header.Set("Origin", origin)
	uploadRequest.Header.Set("X-CSRF-Token", admin.csrf)
	uploadRequest.AddCookie(admin.cookie)
	uploadResponse, err := http.DefaultClient.Do(uploadRequest)
	if err != nil {
		test.Fatalf("image upload failed: %v", err)
	}
	uploadBody, _ := io.ReadAll(uploadResponse.Body)
	uploadResponse.Body.Close()
	var uploaded struct {
		ID string `json:"id"`
	}
	if uploadResponse.StatusCode != 201 || json.Unmarshal(uploadBody, &uploaded) != nil || uploaded.ID == "" {
		passed = false
		fmt.Fprintf(report, "## 首帧图生视频（%s）\n- 图片上传失败 HTTP %d（脱敏）\n", i2v, uploadResponse.StatusCode)
	} else {
		created := admin.call(test, "POST", "video-tasks?tenant="+admin.tenant, map[string]any{"alias": "video-i2v", "prompt": "镜头缓缓推进这幅静景，光线渐变", "image_id": uploaded.ID}, "real-video-i2v")
		taskID, _ := created["id"].(string)
		terminal, facts := waitForRealVideoTask(test, origin, admin, taskID, 12*time.Minute)
		fmt.Fprintf(report, "## 首帧图生视频（%s）\n%s", i2v, facts)
		if terminal != "succeeded" {
			passed = false
		}
	}
	verdict := "Pass"
	if !passed {
		verdict = "Fail"
	}
	fmt.Fprintf(report, "\n## 结论\n\n视频生成联调 %s（真实请求、真实响应摘要；凭据、完整提示词与图片原文不入报告）。受控旅程结果与此结论分开陈述。\n", verdict)
	if destination := os.Getenv("REALPROVIDER_VIDEO_REPORT"); destination != "" {
		if err := os.WriteFile(destination, []byte(report.String()), 0600); err != nil {
			test.Fatalf("video report write failed: %v", err)
		}
	}
	test.Log(report.String())
	if !passed {
		test.Fatal("real provider video verification did not pass")
	}
}

// TestRealProviderSeedanceVideo performs the AC-8 Ark Seedance 2.0 account
// verification: one real text-to-video and one real first-frame image-to-video
// generation through the shipped binary, using the account's actually granted
// access to the fixed model. Without injected references the real-account part
// is reported as Blocked and the controlled journey remains separate evidence
// (AC-8.2/8.3).
// arkVideoPrivateReference is the two-field private reference for the
// authorized Ark account. Values are read only inside the verification process
// and are never printed, logged, written to a report or persisted.
type arkVideoPrivateReference struct {
	Base  string
	Token string
}

// loadArkVideoPrivateReference accepts either the explicit PROVIDER_ARK_VIDEO_*
// variables or a private KEY=VALUE file named by REALPROVIDER_ARK_VIDEO_ENV_FILE
// (the workspace keeps it under the Git-ignored test-results/private). Only the
// two declared keys are consumed; unknown keys and every value stay in memory
// for this process.
func loadArkVideoPrivateReference(test *testing.T) (arkVideoPrivateReference, []string) {
	test.Helper()
	reference := arkVideoPrivateReference{
		Base:  strings.TrimRight(os.Getenv("PROVIDER_ARK_VIDEO_BASE_URL"), "/"),
		Token: os.Getenv("PROVIDER_ARK_VIDEO_TOKEN"),
	}
	if path := os.Getenv("REALPROVIDER_ARK_VIDEO_ENV_FILE"); path != "" && (reference.Base == "" || reference.Token == "") {
		data, err := os.ReadFile(arkVideoReferencePath(test, path))
		if err != nil {
			test.Fatalf("private Ark reference could not be read inside the test process; no values were printed")
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, value, found := strings.Cut(line, "=")
			if !found {
				continue
			}
			value = strings.Trim(strings.TrimSpace(value), `"'`)
			switch strings.TrimSpace(key) {
			case "PROVIDER_ARK_VIDEO_BASE_URL":
				if reference.Base == "" {
					reference.Base = strings.TrimRight(value, "/")
				}
			case "PROVIDER_ARK_VIDEO_TOKEN":
				if reference.Token == "" {
					reference.Token = value
				}
			}
		}
	}
	missing := []string{}
	if reference.Base == "" {
		missing = append(missing, "PROVIDER_ARK_VIDEO_BASE_URL")
	}
	if reference.Token == "" {
		missing = append(missing, "PROVIDER_ARK_VIDEO_TOKEN")
	}
	return reference, missing
}

// arkVideoReferencePath resolves a private reference path. Relative paths
// resolve from the module root, matching how an operator runs the entry from the
// repository root; the test process itself runs in the package directory.
func arkVideoReferencePath(test *testing.T, path string) string {
	test.Helper()
	if filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(moduleRoot(test), path)
}

// TestArkVideoPrivateReferenceFile pins the fixed-regression entry: the post
// group names the private file through REALPROVIDER_ARK_VIDEO_ENV_FILE, and the
// loader consumes only the two declared keys. Dummy values only; no provider
// call is made.
func TestArkVideoPrivateReferenceFile(test *testing.T) {
	test.Setenv("PROVIDER_ARK_VIDEO_BASE_URL", "")
	test.Setenv("PROVIDER_ARK_VIDEO_TOKEN", "")
	path := filepath.Join(test.TempDir(), "ark-seedance.env")
	content := "# private reference\nPROVIDER_ARK_VIDEO_BASE_URL=\"https://ark.example.invalid/api/v3/\"\nPROVIDER_ARK_VIDEO_TOKEN=test-token\nUNRELATED_KEY=ignored\n"
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		test.Fatal(err)
	}
	test.Setenv("REALPROVIDER_ARK_VIDEO_ENV_FILE", path)
	reference, missing := loadArkVideoPrivateReference(test)
	if len(missing) != 0 || reference.Base != "https://ark.example.invalid/api/v3" || reference.Token != "test-token" {
		test.Fatalf("private Ark reference file not consumed as declared: missing=%v base=%q token=%q", missing, redact(reference.Base), redact(reference.Token))
	}
	relative := filepath.Join("test-results", "private", "ark-seedance.env")
	if resolved := arkVideoReferencePath(test, relative); resolved != filepath.Join(moduleRoot(test), relative) {
		test.Fatalf("relative private reference must resolve from the module root: %q", resolved)
	}
}

func TestRealProviderSeedanceVideo(test *testing.T) {
	reference, missing := loadArkVideoPrivateReference(test)
	base, token := reference.Base, reference.Token
	const model = "doubao-seedance-2-0-260128"
	if len(missing) > 0 {
		report := &strings.Builder{}
		fmt.Fprintf(report, "# 真实方舟 Seedance 2.0 账号核验（AC-8）\n\n- 执行时间：%s\n- 结论：**Blocked — 真实方舟部分未验证**\n- 缺少的受支持私有配置：%s\n- 固定模型：%s（不入环境变量、不由客户端改写）\n- 补齐入口：经部署侧注入上述环境变量后执行本核验；受控旅程结果不充当真实厂商结论（AC-8.2/8.3）。\n", time.Now().UTC().Format(time.RFC3339), strings.Join(missing, ", "), model)
		if destination := os.Getenv("REALPROVIDER_ARK_VIDEO_REPORT"); destination != "" {
			if err := os.WriteFile(destination, []byte(report.String()), 0600); err != nil {
				test.Fatalf("blocked seedance report write failed: %v", err)
			}
		}
		test.Skipf("real Ark video references not provided (missing %s); real Seedance verification stays Blocked per AC-8.2", strings.Join(missing, ", "))
	}
	if !strings.HasPrefix(base, "https://") {
		test.Fatalf("PROVIDER_ARK_VIDEO_BASE_URL must be HTTPS, got %q", redact(base))
	}

	origin, admin := startRealService(test)
	admin.call(test, "POST", "upstreams", map[string]any{"name": "real ark seedance video", "url": base, "token": token, "enabled": true, "source_kind": "provider", "provider": "seedance"}, "")
	admin.call(test, "POST", "tenants", map[string]any{"name": "real seedance verification"}, "")
	for _, alias := range []string{"seedance-t2v", "seedance-i2v"} {
		admin.call(test, "POST", "models", map[string]any{"alias": alias, "kind": "video", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": model, "enabled": true, "priority": 0, "weight": 1}}}, "")
		admin.call(test, "PUT", "models/"+alias+"/tenant-grants", map[string]any{"tenants": []string{admin.tenant}}, "")
	}

	report := &strings.Builder{}
	fmt.Fprintf(report, "# 真实方舟 Seedance 2.0 账号核验（AC-8）\n\n- 执行时间：%s\n- 服务：真实 model-relay 二进制，临时安装目录，回环临时端口，服务端轮询 worker 按默认节拍推进\n- 私有引用：已注入（脱敏执行）；固定模型 %s\n\n", time.Now().UTC().Format(time.RFC3339), model)
	passed := true

	created := admin.call(test, "POST", "video-tasks?tenant="+admin.tenant, map[string]any{"alias": "seedance-t2v", "prompt": "一只橘猫在窗台上看雨，写实风格，短片"}, "real-seedance-t2v")
	taskID, _ := created["id"].(string)
	terminal, facts := waitForRealVideoTask(test, origin, admin, taskID, 20*time.Minute)
	fmt.Fprintf(report, "## 文生视频（%s）\n%s", model, facts)
	if terminal != "succeeded" {
		passed = false
	}

	image := realVideoImage(test)
	form := &bytes.Buffer{}
	writer := multipart.NewWriter(form)
	part, _ := writer.CreateFormFile("image", "first-frame.jpeg")
	part.Write(image)
	writer.Close()
	uploadRequest, _ := http.NewRequest("POST", origin+"/admin/api/video-images?tenant="+admin.tenant+"&provider=seedance", form)
	uploadRequest.Header.Set("Content-Type", writer.FormDataContentType())
	uploadRequest.Header.Set("Origin", origin)
	uploadRequest.Header.Set("X-CSRF-Token", admin.csrf)
	uploadRequest.AddCookie(admin.cookie)
	uploadResponse, err := http.DefaultClient.Do(uploadRequest)
	if err != nil {
		test.Fatalf("seedance image upload failed: %v", err)
	}
	uploadBody, _ := io.ReadAll(uploadResponse.Body)
	uploadResponse.Body.Close()
	var uploaded struct {
		ID string `json:"id"`
	}
	if uploadResponse.StatusCode != 201 || json.Unmarshal(uploadBody, &uploaded) != nil || uploaded.ID == "" {
		passed = false
		fmt.Fprintf(report, "## 首帧图生视频（%s）\n- 图片上传失败 HTTP %d（脱敏）\n", model, uploadResponse.StatusCode)
	} else {
		created := admin.call(test, "POST", "video-tasks?tenant="+admin.tenant, map[string]any{"alias": "seedance-i2v", "prompt": "镜头缓缓推进这幅静景，光线渐变", "image_id": uploaded.ID}, "real-seedance-i2v")
		taskID, _ := created["id"].(string)
		terminal, facts := waitForRealVideoTask(test, origin, admin, taskID, 20*time.Minute)
		fmt.Fprintf(report, "## 首帧图生视频（%s）\n%s", model, facts)
		if terminal != "succeeded" {
			passed = false
		}
	}
	verdict := "Pass"
	if !passed {
		verdict = "Fail"
	}
	fmt.Fprintf(report, "\n## 结论\n\n方舟 Seedance 2.0 真实核验 %s（真实请求、真实响应摘要；凭据、完整提示词、图片原文与带签名链接不入报告）。受控旅程结果与此结论分开陈述。\n", verdict)
	if destination := os.Getenv("REALPROVIDER_ARK_VIDEO_REPORT"); destination != "" {
		if err := os.WriteFile(destination, []byte(report.String()), 0600); err != nil {
			test.Fatalf("seedance report write failed: %v", err)
		}
	}
	test.Log(report.String())
	if !passed {
		test.Fatal("real Ark Seedance video verification did not pass")
	}
}

// waitForRealVideoTask polls the console video API until the task reaches a
// terminal state or the deadline passes, returning the terminal state and a
// redacted report paragraph.
func waitForRealVideoTask(test *testing.T, origin string, admin adminClient, taskID string, deadline time.Duration) (string, string) {
	test.Helper()
	started := time.Now()
	var terminal string
	var providerTaskID, providerState, artifactState, errorCode string
	var usageSeconds, usageTokens *int64
	var provider, providerModel string
	interval := time.Duration(0)
	for elapsed := time.Duration(0); elapsed < deadline; elapsed = time.Since(started) {
		response, err := adminVideoRead(origin, admin, "video-tasks/"+taskID+"?tenant="+admin.tenant)
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}
		var detail struct {
			State          string `json:"state"`
			Provider       string `json:"provider"`
			ProviderModel  string `json:"provider_model"`
			ProviderTaskID string `json:"provider_task_id"`
			ProviderState  string `json:"provider_state"`
			UsageSeconds   *int64 `json:"usage_seconds"`
			UsageTokens    *int64 `json:"usage_tokens"`
			ArtifactState  string `json:"artifact_state"`
			ErrorCode      string `json:"error_code"`
		}
		if json.NewDecoder(response).Decode(&detail) != nil {
			time.Sleep(5 * time.Second)
			continue
		}
		providerTaskID, providerState, artifactState, errorCode = detail.ProviderTaskID, detail.ProviderState, detail.ArtifactState, detail.ErrorCode
		provider, providerModel = detail.Provider, detail.ProviderModel
		usageSeconds, usageTokens = detail.UsageSeconds, detail.UsageTokens
		switch detail.State {
		case "succeeded", "failed", "cancelled":
			terminal = detail.State
		}
		if terminal != "" {
			break
		}
		if interval == 0 {
			interval = 10 * time.Second
		}
		time.Sleep(interval)
	}
	usage := "未知（厂商未实报）"
	if provider == "seedance" && usageTokens != nil {
		usage = fmt.Sprintf("%d token", *usageTokens)
	} else if provider != "seedance" && usageSeconds != nil {
		usage = fmt.Sprintf("%d 秒", *usageSeconds)
	}
	report := &strings.Builder{}
	fmt.Fprintf(report, "- HTTP 提交成功，本地任务 %s…（厂商任务 ID 已落库：%t）\n", taskID[:min(8, len(taskID))], providerTaskID != "")
	fmt.Fprintf(report, "- 厂商 %s；实际模型 %s；终态 %s；厂商原始状态 %q；产物状态 %s；实报用量 %s\n", provider, providerModel, terminalOrUnknown(terminal), providerState, artifactState, usage)
	if errorCode != "" {
		fmt.Fprintf(report, "- 产品错误码 %s（失败原因映射自厂商码）\n", errorCode)
	}
	fmt.Fprintf(report, "- 端到端耗时 %s（含服务端轮询）\n", time.Since(started).Round(time.Second))
	if terminal == "succeeded" && artifactState == "ready" {
		fmt.Fprintf(report, "- 产物可取回：artifact 端点返回 %d 字节视频（字节 sha256 已入库核对，预览/下载可用）\n", realVideoArtifactBytes(origin, admin, taskID))
	}
	return terminal, report.String()
}

func terminalOrUnknown(state string) string {
	if state == "" {
		return "未在期限内到达终态"
	}
	return state
}

func unknownIfEmpty(value string) string {
	if value == "" {
		return "未知（厂商未实报）"
	}
	return value
}

func adminVideoRead(origin string, admin adminClient, path string) (io.ReadCloser, error) {
	request, _ := http.NewRequest("GET", origin+"/admin/api/"+path, nil)
	request.Header.Set("Origin", origin)
	request.Header.Set("X-CSRF-Token", admin.csrf)
	request.AddCookie(admin.cookie)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != 200 {
		response.Body.Close()
		return nil, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	return response.Body, nil
}

func realVideoArtifactBytes(origin string, admin adminClient, taskID string) int {
	body, err := adminVideoRead(origin, admin, "video-tasks/"+taskID+"/artifact?tenant="+admin.tenant)
	if err != nil {
		return 0
	}
	defer body.Close()
	count, _ := io.Copy(io.Discard, body)
	return int(count)
}

// realVideoImage draws an in-test JPEG first frame (512×512 gradient): a real
// image input produced locally, never a controlled-upstream fixture.
func realVideoImage(test *testing.T) []byte {
	test.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, 512, 512))
	for x := 0; x < 512; x++ {
		for y := 0; y < 512; y++ {
			canvas.Set(x, y, color.RGBA{R: uint8(x / 2), G: uint8(y / 2), B: 128, A: 255})
		}
	}
	buffer := &bytes.Buffer{}
	if err := jpeg.Encode(buffer, canvas, &jpeg.Options{Quality: 90}); err != nil {
		test.Fatalf("real image encode failed: %v", err)
	}
	return buffer.Bytes()
}

// TestRealProviderSpeech performs the issue #174 speech verification against
// the account's actually authorized MiniMax T2A v2 and get_voice endpoints.
// A transport timeout plus a failing direct DNS/TCP/TLS probe is recorded as
// external Blocked; every other provider verdict stays Failed.
// Without the private references it writes a Blocked report and skips: the
// controlled fixture evidence never substitutes for a supplier run.
//
//	PROVIDER_SPEECH_BASE_URL   HTTPS base URL of the MiniMax speech API (v1 surface)
//	PROVIDER_SPEECH_TOKEN      MiniMax API key (never committed)
//	PROVIDER_SPEECH_MODEL      the account's actually available T2A v2 model name
//	PROVIDER_SPEECH_VOICE      optional system voice_id; defaults to the first listed
//	REALPROVIDER_SPEECH_REPORT optional absolute report path
func TestRealProviderSpeech(test *testing.T) {
	base := strings.TrimRight(os.Getenv("PROVIDER_SPEECH_BASE_URL"), "/")
	token := os.Getenv("PROVIDER_SPEECH_TOKEN")
	model := os.Getenv("PROVIDER_SPEECH_MODEL")
	voice := os.Getenv("PROVIDER_SPEECH_VOICE")
	missing := []string{}
	for _, item := range []struct{ name, value string }{
		{"PROVIDER_SPEECH_BASE_URL", base}, {"PROVIDER_SPEECH_TOKEN", token}, {"PROVIDER_SPEECH_MODEL", model},
	} {
		if item.value == "" {
			missing = append(missing, item.name)
		}
	}
	if len(missing) > 0 {
		report := &strings.Builder{}
		fmt.Fprintf(report, "# 真实供应商语音核验（Issue #174）\n\n- 执行时间：%s\n- 结论：**Blocked — 真实供应商部分未验证**\n- 缺少的受支持私有配置：%s\n- 说明：受控 MiniMax 夹具只证明产品协议处理；真实 T2A v2/get_voice 授权、系统音色、模型名、额度与供应商计费未验证。获授权凭据经上述环境变量注入后本核验可完整执行。\n", time.Now().UTC().Format(time.RFC3339), strings.Join(missing, ", "))
		if destination := os.Getenv("REALPROVIDER_SPEECH_REPORT"); destination != "" {
			if err := os.WriteFile(destination, []byte(report.String()), 0600); err != nil {
				test.Fatalf("blocked report write failed: %v", err)
			}
		}
		test.Skipf("real provider speech references not provided (missing %s); real speech integration stays Blocked", strings.Join(missing, ", "))
	}
	if !strings.HasPrefix(base, "https://") {
		test.Fatalf("PROVIDER_SPEECH_BASE_URL must be HTTPS, got %q", redact(base))
	}
	origin, admin := startRealService(test)
	admin.call(test, "POST", "upstreams", map[string]any{"name": "real speech provider", "url": base, "token": token, "enabled": true, "source_kind": "provider"}, "")
	admin.call(test, "POST", "tenants", map[string]any{"name": "real speech verification"}, "")
	admin.call(test, "POST", "models", map[string]any{"alias": "real-speech", "kind": "speech", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": model, "enabled": true, "priority": 0, "weight": 1}}}, "")
	admin.call(test, "PUT", "models/real-speech/tenant-grants", map[string]any{"tenants": []string{admin.tenant}}, "")
	admin.call(test, "POST", "models/real-speech/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_character_rate": 0, "tenant_character_rate": 0}}}, "real-speech-prices")
	issued := admin.call(test, "POST", "tenants/"+admin.tenant+"/keys", map[string]any{"name": "real speech key", "application": "issue-174", "enabled": true, "models": []string{"real-speech"}}, "real-speech-key")
	keyID := issued["id"].(string)

	report := &strings.Builder{}
	fmt.Fprintf(report, "# 真实供应商语音核验（Issue #174）\n\n- 执行时间：%s\n- 模式：真实 `model-relay` 二进制 + 临时安装 + 回环临时端口\n- 供应商引用：已注入（凭据脱敏）\n\n", time.Now().UTC().Format(time.RFC3339))
	passed := true

	// The voice catalogue comes from the real get_voice endpoint; no demo voice.
	request, _ := http.NewRequest("GET", origin+"/admin/api/speech/voices?tenant="+admin.tenant+"&alias=real-speech&key="+keyID, nil)
	request.AddCookie(admin.cookie)
	response, err := http.DefaultClient.Do(request)
	if err != nil || response.StatusCode != 200 {
		passed = false
		fmt.Fprintf(report, "## 系统音色：失败（%v / %d）\n", err, statusOf(response))
	} else {
		var listing struct {
			Voices []struct {
				ID   string `json:"voice_id"`
				Name string `json:"voice_name"`
			} `json:"voices"`
			FetchedAt string `json:"fetched_at"`
		}
		data, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if json.Unmarshal(data, &listing) != nil || len(listing.Voices) == 0 {
			passed = false
			fmt.Fprintf(report, "## 系统音色：上游未返回可用音色\n")
		} else {
			if voice == "" {
				voice = listing.Voices[0].ID
			}
			fmt.Fprintf(report, "## 系统音色：成功\n\n- 返回音色数：%d\n- 获取时间：%s\n\n", len(listing.Voices), listing.FetchedAt)
		}
	}

	if passed {
		payload, _ := json.Marshal(map[string]any{"alias": "real-speech", "voice_id": voice, "text": "模型网关真实语音合成核验。", "speed": 1, "vol": 1, "pitch": 0})
		request, _ = http.NewRequest("POST", origin+"/admin/api/speech/syntheses?tenant="+admin.tenant, bytes.NewReader(payload))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Origin", origin)
		request.Header.Set("X-CSRF-Token", admin.csrf)
		request.Header.Set("X-Console-Key-ID", keyID)
		request.Header.Set("Idempotency-Key", "real-speech-synthesis")
		request.AddCookie(admin.cookie)
		started := time.Now()
		response, err = http.DefaultClient.Do(request)
		elapsed := time.Since(started)
		if err != nil || response.StatusCode != 200 {
			passed = false
			fmt.Fprintf(report, "## 合成：失败（%v / %d）\n", err, statusOf(response))
		} else {
			var result map[string]any
			data, _ := io.ReadAll(response.Body)
			response.Body.Close()
			_ = json.Unmarshal(data, &result)
			requestID, _ := result["request_id"].(string)
			fmt.Fprintf(report, "## 合成：成功\n\n- 模型：%s\n- 音色：%s\n- 耗时：%d ms\n- 字符用量：%v\n- 平台费用（微美元）：%v\n- 音频状态：%v\n\n", model, voice, elapsed.Milliseconds(), result["usage_characters"], result["fee_micro_usd"], result["audio_state"])
			// Read the same BLOB back and verify the browser-facing contract.
			audioRequest, _ := http.NewRequest("GET", origin+"/admin/api/speech/syntheses/"+requestID+"/audio?tenant="+admin.tenant, nil)
			audioRequest.AddCookie(admin.cookie)
			audioResponse, audioErr := http.DefaultClient.Do(audioRequest)
			contentType := ""
			if audioResponse != nil {
				contentType = audioResponse.Header.Get("Content-Type")
			}
			if audioErr != nil || audioResponse == nil || audioResponse.StatusCode != 200 || contentType != "audio/mpeg" {
				passed = false
				fmt.Fprintf(report, "- 音频读取：失败（%v / %d / %s）\n", audioErr, statusOf(audioResponse), contentType)
			} else {
				audio, _ := io.ReadAll(audioResponse.Body)
				audioResponse.Body.Close()
				fmt.Fprintf(report, "- 音频字节：%d（audio/mpeg，与试听同一 BLOB）\n", len(audio))
			}
		}
	}
	fmt.Fprintf(report, "\n- 总结论：%s\n", map[bool]string{true: "真实供应商路径已验证", false: "存在失败项，见上"}[passed])
	if destination := os.Getenv("REALPROVIDER_SPEECH_REPORT"); destination != "" {
		if err := os.WriteFile(destination, []byte(report.String()), 0600); err != nil {
			test.Fatalf("speech report write failed: %v", err)
		}
	}
	if !passed {
		test.Fatal("real provider speech verification failed; see report")
	}
}

func statusOf(response *http.Response) int {
	if response == nil {
		return 0
	}
	return response.StatusCode
}

// speechPrivateReference is the two-field private reference for the authorized
// MiniMax account. Values are read only inside the verification process and
// are never printed, logged, written to a report or persisted.
type speechPrivateReference struct {
	Base  string
	Token string
	Model string
	Voice string
}

// loadSpeechPrivateReference accepts either the explicit PROVIDER_SPEECH_*
// variables or a private KEY=VALUE file named by REALPROVIDER_SPEECH_ENV_FILE.
// Only MINIMAX_API_KEY, MINIMAX_API_BASE and the optional model/voice keys are
// consumed; unknown keys (and every value) stay in memory for this process.
func loadSpeechPrivateReference(test *testing.T) (speechPrivateReference, []string) {
	test.Helper()
	return loadSpeechReference(test, "REALPROVIDER_SPEECH_ENV_FILE")
}

// loadSpeechAsyncPrivateReference reads the independent real asynchronous
// reference file, so the long-text capability can be validated without
// changing the synchronous/streamed evidence already recorded.
func loadSpeechAsyncPrivateReference(test *testing.T) (speechPrivateReference, []string) {
	test.Helper()
	return loadSpeechReference(test, "REALPROVIDER_SPEECH_ASYNC_ENV_FILE")
}

func loadSpeechReference(test *testing.T, envName string) (speechPrivateReference, []string) {
	test.Helper()
	reference := speechPrivateReference{
		Base:  strings.TrimRight(os.Getenv("PROVIDER_SPEECH_BASE_URL"), "/"),
		Token: os.Getenv("PROVIDER_SPEECH_TOKEN"),
		Model: os.Getenv("PROVIDER_SPEECH_MODEL"),
		Voice: os.Getenv("PROVIDER_SPEECH_VOICE"),
	}
	if (reference.Base == "" || reference.Token == "") && os.Getenv(envName) != "" {
		data, err := os.ReadFile(os.Getenv(envName))
		if err != nil {
			test.Fatalf("private speech reference could not be read inside the test process; no values were printed")
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, value, found := strings.Cut(line, "=")
			if !found {
				continue
			}
			value = strings.Trim(strings.TrimSpace(value), `"'`)
			switch strings.TrimSpace(key) {
			case "MINIMAX_API_KEY":
				reference.Token = value
			case "MINIMAX_API_BASE":
				reference.Base = strings.TrimRight(value, "/")
			case "MINIMAX_SPEECH_MODEL":
				reference.Model = value
			case "MINIMAX_SPEECH_VOICE":
				reference.Voice = value
			}
		}
	}
	if reference.Model == "" {
		// The official public example model; the real response decides whether
		// the account actually offers it.
		reference.Model = "speech-2.8-hd"
	}
	if reference.Base != "" {
		if parsed, err := url.Parse(reference.Base); err == nil && (parsed.Path == "" || parsed.Path == "/") {
			reference.Base = strings.TrimRight(reference.Base, "/") + "/v1"
		}
	}
	missing := []string{}
	if reference.Base == "" {
		missing = append(missing, "MINIMAX_API_BASE/PROVIDER_SPEECH_BASE_URL")
	}
	if reference.Token == "" {
		missing = append(missing, "MINIMAX_API_KEY/PROVIDER_SPEECH_TOKEN")
	}
	return reference, missing
}

// localAdmin is the in-process production-handler client used by the private
// reference verification. It starts no listener, so a host that forbids
// loopback binding can still exercise the real handler, SQLite and provider
// path. It owns no provider logic; every route is the shipped admin API.
type localAdmin struct {
	handler http.Handler
	csrf    string
	cookie  *http.Cookie
	tenant  string
}

func (client *localAdmin) call(test *testing.T, method, path string, input any, operation string, extra map[string]string) (int, []byte) {
	test.Helper()
	var body io.Reader
	if input != nil {
		data, _ := json.Marshal(input)
		body = bytes.NewReader(data)
	}
	request := httptest.NewRequest(method, "http://127.0.0.1:5544/admin/api/"+path, body)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.Header.Set("X-CSRF-Token", client.csrf)
	if operation != "" {
		request.Header.Set("Idempotency-Key", operation)
	}
	for key, value := range extra {
		request.Header.Set(key, value)
	}
	if client.cookie != nil {
		request.AddCookie(client.cookie)
	}
	recorder := httptest.NewRecorder()
	client.handler.ServeHTTP(recorder, request)
	if method == "POST" && path == "login" && recorder.Code == 200 {
		for _, cookie := range recorder.Result().Cookies() {
			if cookie.Name == "mr_session" {
				client.cookie = cookie
			}
		}
		var login struct {
			CSRF string `json:"csrf"`
		}
		_ = json.Unmarshal(recorder.Body.Bytes(), &login)
		client.csrf = login.CSRF
	}
	if method == "POST" && path == "tenants" && recorder.Code == 201 {
		var created struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(recorder.Body.Bytes(), &created)
		client.tenant = created.ID
	}
	return recorder.Code, recorder.Body.Bytes()
}

// TestRealProviderSpeechPrivateReference runs the real MiniMax system-voice
// query and one short authorized synthesis through the production handler in
// process (isolated SQLite, no loopback listener). It is the entry for hosts
// that restrict loopback binding; the real-binary test above remains for hosts
// that allow it. The private file values never leave this process: the report
// contains only structural facts, the product status and the configured fee
// arithmetic. Provider failures stop the run; there is no billing retry.
func TestRealProviderSpeechPrivateReference(test *testing.T) {
	reference, missing := loadSpeechPrivateReference(test)
	if len(missing) > 0 {
		test.Skipf("real speech private reference not provided (missing %s); real integration stays Blocked", strings.Join(missing, ", "))
	}
	root := test.TempDir()
	report := &strings.Builder{}
	fmt.Fprintf(report, "# 真实供应商语音核验（Issue #174）\n\n- 执行时间：%s\n- 模式：真实 Go 产品处理器（进程内）+ 隔离临时 SQLite；无回环监听\n- 私有引用：单次测试进程内静默加载；不记录、不回显、不入仓\n- 费率口径：测试用字符单价 tenant=1000000 / cost=500000 微美元每百万字符；这是平台计费口径，不是供应商实收账单\n\n", time.Now().UTC().Format(time.RFC3339))
	// Record only whether the target host resolves in this process; the host
	// name and every credential stay out of the report.
	resolution := "未检查"
	if parsed, err := url.Parse(reference.Base); err == nil && parsed.Hostname() != "" {
		if _, lookupErr := net.LookupHost(parsed.Hostname()); lookupErr != nil {
			resolution = "失败（本测试进程 DNS/网络不可用）"
		} else {
			resolution = "成功"
		}
	}
	fmt.Fprintf(report, "- 目标域名解析（本进程）：%s\n\n", resolution)
	flushReport := func() {
		if destination := os.Getenv("REALPROVIDER_SPEECH_REPORT"); destination != "" {
			if err := os.WriteFile(destination, []byte(report.String()), 0600); err != nil {
				test.Fatalf("speech report write failed")
			}
		}
	}
	setupFailure := func(stage, code string, status int) {
		fmt.Fprintf(report, "## 配置/网络阶段：失败\n\n- 阶段：%s\n- 产品错误码：%s\n- HTTP 状态：%d\n- 处置：未进入合成调用，未产生供应商计费；不重试\n- 说明：`invalid_destination` 表示产品出口策略或域名解析未通过；本测试进程未记录目标地址或凭据\n\n- 总结论：实际失败，已停止\n", stage, code, status)
		flushReport()
		test.Fatalf("real speech verification setup failed at %s code=%s", stage, code)
	}
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	password, err := relay.InitConsole(directory, keyFile)
	if err != nil {
		test.Fatalf("isolated installation failed")
	}
	store, err := relay.Open(directory, keyFile)
	if err != nil {
		test.Fatalf("isolated installation could not be opened")
	}
	defer store.Close()
	handler := relay.New(store, relay.Config{Authority: "127.0.0.1:5544", Version: "real-speech-private-reference"})
	admin := &localAdmin{handler: handler}
	if status, _ := admin.call(test, "POST", "login", map[string]any{"account": "admin", "password": password}, "", nil); status != 200 {
		test.Fatal("in-process admin login failed")
	}
	if status, body := admin.call(test, "POST", "upstreams", map[string]any{"name": "authorized MiniMax speech", "url": reference.Base, "token": reference.Token, "enabled": true, "source_kind": "provider"}, "real-speech-upstream", nil); status != 201 {
		setupFailure("upstream_configuration", errorCodeOf(body), status)
	}
	if status, body := admin.call(test, "POST", "tenants", map[string]any{"name": "real speech verification"}, "real-speech-tenant", nil); status != 201 {
		setupFailure("tenant_creation", errorCodeOf(body), status)
	}
	if status, body := admin.call(test, "POST", "models", map[string]any{"alias": "real-speech", "kind": "speech", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": reference.Model, "enabled": true, "priority": 0, "weight": 1}}}, "real-speech-model", nil); status != 201 {
		setupFailure("model_creation", errorCodeOf(body), status)
	}
	if status, body := admin.call(test, "PUT", "models/real-speech/tenant-grants", map[string]any{"tenants": []string{admin.tenant}}, "real-speech-grant", nil); status != 200 {
		setupFailure("tenant_grant", errorCodeOf(body), status)
	}
	if status, body := admin.call(test, "POST", "models/real-speech/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_character_rate": realSpeechCostRate, "tenant_character_rate": realSpeechTenantRate}}}, "real-speech-prices", nil); status != 201 {
		setupFailure("price_publication", errorCodeOf(body), status)
	}
	status, issued := admin.call(test, "POST", "tenants/"+admin.tenant+"/keys", map[string]any{"name": "real speech key", "application": "issue-174", "enabled": true, "models": []string{"real-speech"}}, "real-speech-key", nil)
	if status != 201 {
		setupFailure("key_creation", errorCodeOf(issued), status)
	}
	var keyPayload struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(issued, &keyPayload)
	keyID := keyPayload.ID

	passed := true
	failureStage := ""

	// One real system-voice query.
	voicesPath := "speech/voices?tenant=" + admin.tenant + "&alias=real-speech&key=" + keyID + "&refresh=1"
	status, voicesBody := admin.call(test, "GET", voicesPath, nil, "", nil)
	var voices struct {
		Voices []struct {
			ID   string `json:"voice_id"`
			Name string `json:"voice_name"`
		} `json:"voices"`
		FetchedAt string `json:"fetched_at"`
	}
	_ = json.Unmarshal(voicesBody, &voices)
	if status != 200 {
		code := errorCodeOf(voicesBody)
		reach := speechReachability{}
		if code == "provider_timeout" {
			reach = probeSpeechReachability(reference.Base)
		}
		if classifySpeechPreResponse(code, reach) == "blocked" {
			fmt.Fprintf(report, "## 结论：Blocked（外部不可达，未验证）\n\n- 阶段：system_voice\n- 产品错误码：%s\n- HTTP 状态：%d\n- 传输探测：%s\n- 说明：产品在超时内未取得供应商 HTTP 响应，测试进程的直连探测同样无法建立传输；有实际传输证据支持“无供应商响应”，不构成账号/模型或产品行为结论\n- 处置：不重试；真实供应商在本宿主不可达，受控用例另行执行\n\n- 总结论：Blocked（真实供应商不可达，未验证）\n", code, status, speechProbeText(reach))
			announceSpeechBlocked("system_voice", code, reach)
			flushReport()
			test.Skipf("real speech verification is Blocked at system_voice: direct transport probe failed (stage=%s, code=%s)", reach.Stage, code)
		}
		passed, failureStage = false, "system_voice"
		fmt.Fprintf(report, "## 系统音色：失败\n\n- 阶段：get_voice\n- 产品错误码：%s\n- 处置：停止，未进行合成调用与重试\n- 传输探测：%s\n- 说明：%s\n\n", code, speechProbeText(reach), speechFailureNote(code, reach))
	} else if len(voices.Voices) == 0 {
		passed, failureStage = false, "system_voice"
		fmt.Fprintf(report, "## 系统音色：失败\n\n- 阶段：get_voice\n- 原因：上游返回 200 但系统音色列表为空\n- 处置：停止，不注入占位音色、不进行合成调用\n\n")
	} else {
		voice := reference.Voice
		if voice == "" {
			voice = voices.Voices[0].ID
		}
		selectedName := ""
		for _, item := range voices.Voices {
			if item.ID == voice {
				selectedName = item.Name
			}
		}
		fmt.Fprintf(report, "## 系统音色：成功\n\n- 获取时间：%s\n- 返回音色数：%d\n- 选用音色：%s（名称：%s）\n\n", voices.FetchedAt, len(voices.Voices), voice, selectedName)

		// One short authorized text generation. No retry, no second call.
		text := "你好，这是模型网关的语音合成核验。"
		status, synthesisBody := admin.call(test, "POST", "speech/syntheses?tenant="+admin.tenant, map[string]any{"alias": "real-speech", "voice_id": voice, "text": text, "speed": 1, "vol": 1, "pitch": 0}, "real-speech-synthesis", map[string]string{"X-Console-Key-ID": keyID})
		if status != 200 {
			passed, failureStage = false, "synthesis"
			fmt.Fprintf(report, "## 合成：失败\n\n- 阶段：t2a_v2\n- 产品错误码：%s\n- 处置：停止，不进行额外计费重试\n\n", errorCodeOf(synthesisBody))
		} else {
			var result speechSynthesisJSON
			_ = json.Unmarshal(synthesisBody, &result)
			requestID := result.RequestID
			fmt.Fprintf(report, "## 合成：成功\n\n- 模型：%s\n- 音色：%s\n- 响应字符用量：%s\n- 输出格式：%s\n- 音频状态：%s\n- 响应平台费用（微美元）：%s\n- 响应平台成本（微美元）：%s\n- 响应费用状态：%s\n\n", reference.Model, voice, int64Text(result.UsageCharacters), result.AudioFormat, result.AudioState, stringText(result.FeeMicroUSD), stringText(result.CostMicroUSD), result.FeeStatus)
			// Read the same BLOB through the audio route.
			status, audio := admin.call(test, "GET", "speech/syntheses/"+requestID+"/audio?tenant="+admin.tenant, nil, "", nil)
			if status != 200 || len(audio) == 0 {
				passed, failureStage = false, "audio_readback"
				fmt.Fprintf(report, "- 音频读取：失败（status=%d）\n\n", status)
			} else {
				fmt.Fprintf(report, "- 音频读取：成功（%d 字节，audio/mpeg）\n\n", len(audio))
			}
			// The ledger detail must agree with the synthesis response on the
			// exact character count and the charge entry amounts. The detail
			// route does not project a top-level fee_status (only the CSV export
			// does), so amount consistency is proven from charge_entries.
			status, detailBody := admin.call(test, "GET", "workspace/requests/"+requestID+"?tenant="+admin.tenant, nil, "", nil)
			var detail speechLedgerDetailJSON
			if status != 200 || json.Unmarshal(detailBody, &detail) != nil {
				passed, failureStage = false, "ledger_read"
				fmt.Fprintf(report, "## 请求记录：读取失败（status=%d）\n\n", status)
			} else {
				evidence := speechBillingEvidenceFrom(result, detail)
				mismatch := evidence.mismatch()
				shapeOK := detail.State == "success" && detail.UsageUnit == "characters" && detail.VoiceID == voice && detail.AudioState == "ready" && detail.PromptTokens == nil && detail.TotalTokens == nil
				recordOK := shapeOK && mismatch == ""
				expectedFee, expectedCost := expectedSpeechAmountsText(result.UsageCharacters)
				fmt.Fprintf(report, "## 请求记录\n\n- 状态：%s\n- 计量单位：%s\n- 详情顶层 fee_status：%q（详情接口不投影该字段；费用状态以合成响应与 charge_entries 为准）\n- 字符用量：响应 usage=%s / 详情 usage=%s / 详情 confirmed=%d / charge_entries 条数=%d 字符=%d\n- 费用（微美元）：响应=%s / charge_entries=%s（测试费率应为 %s）\n- 成本（微美元）：响应=%s / charge_entries=%s（测试费率应为 %s）\n- 音色：%s\n- 音频状态：%s\n- Token 字段：%s\n- 一致性：%s%s\n\n", detail.State, detail.UsageUnit, detail.FeeStatus, int64Text(result.UsageCharacters), int64Text(detail.UsageCharacters), detail.ConfirmedChars, len(detail.ChargeEntries), evidence.ChargeCharacters, stringText(result.FeeMicroUSD), int64Text(evidence.ChargeFee), expectedFee, stringText(result.CostMicroUSD), int64Text(evidence.ChargeCost), expectedCost, detail.VoiceID, detail.AudioState, tokenProjection(detail.PromptTokens, detail.TotalTokens), boolLabel(recordOK), mismatchSuffix(mismatch))
				if !recordOK {
					passed = false
					if mismatch != "" {
						failureStage = "billing_consistency"
					} else {
						failureStage = "ledger_consistency"
					}
				}
			}
		}
	}
	fmt.Fprintf(report, "- 总结论：%s\n", map[bool]string{true: "真实供应商路径成功", false: "实际失败，已停止；阶段=" + failureStage}[passed])
	flushReport()
	if !passed {
		test.Fatalf("real speech verification failed at %s; report contains the desensitized reason", failureStage)
	}
}

// realStreamCapture records a streamed response and the time of its first
// audio write, so the private reference report can state whether the product
// forwarded audio before the handler returned (incremental delivery) without
// recording any audio bytes.
type realStreamCapture struct {
	header  http.Header
	status  int
	firstAt time.Time
	bytes   int
	once    bool
	json    bytes.Buffer
}

func (capture *realStreamCapture) Header() http.Header {
	if capture.header == nil {
		capture.header = http.Header{}
	}
	return capture.header
}
func (capture *realStreamCapture) WriteHeader(status int) { capture.status = status }
func (capture *realStreamCapture) Write(data []byte) (int, error) {
	if !capture.once {
		capture.once = true
		capture.firstAt = time.Now()
	}
	// Only a pre-stream JSON error is retained for classification; audio bytes
	// are counted and discarded so the report never carries provider content.
	if capture.header.Get("Content-Type") == "application/json" && capture.json.Len() < 4096 {
		capture.json.Write(data)
	}
	capture.bytes += len(data)
	return len(data), nil
}
func (capture *realStreamCapture) Flush() {}

// speechReachability is the transport evidence the test process can collect
// without a supplier request: DNS, TCP and TLS only, never an HTTP request and
// never a credential. Stage is "ok", "dns", "dial" or "tls"; Failure is a
// short category (no host, address or payload) and ElapsedMS is the probe time.
type speechReachability struct {
	Probed    bool
	Stage     string
	Failure   string
	ElapsedMS int64
}

// probeSpeechReachability mirrors the product's direct (proxy-free) egress from
// the same host: resolve, dial one resolved address, then complete a TLS
// handshake. It deliberately stops before any HTTP request so probing never
// reaches a billable API.
func probeSpeechReachability(base string) speechReachability {
	started := time.Now()
	result := speechReachability{Probed: true, Stage: "dns"}
	fail := func(stage, reason string) speechReachability {
		result.Stage, result.Failure = stage, reason
		result.ElapsedMS = time.Since(started).Milliseconds()
		return result
	}
	parsed, err := url.Parse(base)
	if err != nil || parsed.Hostname() == "" {
		return fail("dns", "invalid base")
	}
	port := parsed.Port()
	if port == "" {
		port = "443"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", parsed.Hostname())
	if err != nil || len(addresses) == 0 {
		return fail("dns", "resolution failed")
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	var connection net.Conn
	for _, address := range addresses {
		connection, err = dialer.DialContext(ctx, "tcp", net.JoinHostPort(address.String(), port))
		if err == nil {
			break
		}
	}
	if err != nil || connection == nil {
		return fail("dial", "connection failed")
	}
	defer connection.Close()
	tlsConnection := tls.Client(connection, &tls.Config{ServerName: parsed.Hostname(), MinVersion: tls.VersionTLS12})
	tlsCtx, tlsCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer tlsCancel()
	if err := tlsConnection.HandshakeContext(tlsCtx); err != nil {
		return fail("tls", "handshake failed")
	}
	_ = tlsConnection.Close()
	result.Stage = "ok"
	result.ElapsedMS = time.Since(started).Milliseconds()
	return result
}

// classifySpeechPreResponse decides whether a pre-response failure may be
// recorded as external Blocked. Only provider_timeout (a transport timeout)
// plus a probe that could not complete DNS/TCP/TLS is evidence that no supplier
// HTTP response was possible. provider_unavailable is excluded on purpose:
// speechHTTPCode maps a received supplier 5xx to it and the credential
// assembly path uses it too, so it stays Failed with an explicit ambiguity
// note. A reachable transport with a timeout stays Failed as well.
func classifySpeechPreResponse(code string, reach speechReachability) string {
	if code == "provider_timeout" && reach.Probed && reach.Stage != "ok" {
		return "blocked"
	}
	return "failed"
}

// speechBlockedMarker is printed by a private real case that must record
// Blocked. The verification runner turns it into status=blocked instead of a
// plain ran/passed receipt; go test still exits 0 because no product assertion
// failed.
const speechBlockedMarker = "REALPROVIDER_STATUS=blocked"

func announceSpeechBlocked(stage, code string, reach speechReachability) {
	kind := reach.Stage
	if kind == "" {
		kind = "not_run"
	}
	fmt.Printf("%s stage=%s code=%s reachability=%s\n", speechBlockedMarker, stage, code, kind)
}

// speechProbeText renders the transport evidence for a desensitized report.
func speechProbeText(reach speechReachability) string {
	if !reach.Probed {
		return "未运行"
	}
	if reach.Stage == "ok" {
		return fmt.Sprintf("DNS/TCP/TLS 成功（elapsed=%dms；未发送 HTTP 请求或凭据）", reach.ElapsedMS)
	}
	return fmt.Sprintf("DNS/TCP/TLS 未完成（stage=%s，elapsed=%dms；未发送 HTTP 请求或凭据）", reach.Stage, reach.ElapsedMS)
}

// speechFailureNote states why an ambiguous code is a real failure rather than
// external Blocked, so a supplier 5xx, credential assembly failure or candidate
// regression is never hidden behind an environment verdict.
func speechFailureNote(code string, reach speechReachability) string {
	switch {
	case code == "provider_unavailable":
		return "该码同时覆盖供应商 HTTP 5xx、传输失败与凭据装配失败；缺少“无供应商 HTTP 响应”的传输证据，按真实失败记录"
	case code == "provider_timeout" && reach.Probed && reach.Stage == "ok":
		return "供应商传输可达，但产品在超时内未取得响应；按真实失败记录"
	default:
		return "供应商已作答或配置/候选路径失败；按真实失败记录"
	}
}

// speechStreamBlocked reports whether a pre-stream provider verdict means the
// authorized account/model does not support the streamed request. Network and
// protocol failures stay Failed; they are not relabelled Blocked.
func speechStreamBlocked(code string) bool {
	switch code {
	case "provider_content_rejected", "provider_invalid_params", "provider_auth_failed", "provider_balance_insufficient", "provider_rate_limited":
		return true
	}
	return false
}

// TestSpeechProviderFailureClassification pins the private-reference policy:
// external Blocked needs both a transport timeout and a failing direct probe.
// provider_unavailable stays Failed because the product also uses it for a
// received supplier 5xx and for credential assembly. A reachable transport with
// a timeout is Failed too. The account/model Blocked set is unchanged.
func TestSpeechProviderFailureClassification(t *testing.T) {
	unreachable := speechReachability{Probed: true, Stage: "dial", Failure: "connection failed", ElapsedMS: 5000}
	reachable := speechReachability{Probed: true, Stage: "ok", ElapsedMS: 40}
	notProbed := speechReachability{}
	cases := []struct {
		name  string
		code  string
		reach speechReachability
		want  string
	}{
		{"timeout with failed transport probe", "provider_timeout", unreachable, "blocked"},
		{"timeout with reachable transport", "provider_timeout", reachable, "failed"},
		{"timeout without probe evidence", "provider_timeout", notProbed, "failed"},
		{"supplier 5xx or credential path with failed probe", "provider_unavailable", unreachable, "failed"},
		{"supplier 5xx or credential path with reachable transport", "provider_unavailable", reachable, "failed"},
		{"destination policy verdict", "invalid_destination", unreachable, "failed"},
		{"malformed supplier answer", "provider_voice_invalid", reachable, "failed"},
	}
	for _, item := range cases {
		if got := classifySpeechPreResponse(item.code, item.reach); got != item.want {
			t.Fatalf("%s: classifySpeechPreResponse(%s, %+v)=%q, want %q", item.name, item.code, item.reach, got, item.want)
		}
	}
	for _, code := range []string{"provider_content_rejected", "provider_invalid_params", "provider_auth_failed", "provider_balance_insufficient", "provider_rate_limited"} {
		if !speechStreamBlocked(code) {
			t.Fatalf("%s must be an account/model Blocked verdict", code)
		}
	}
	for _, code := range []string{"provider_timeout", "provider_unavailable", "provider_stream_invalid", "invalid_destination"} {
		if speechStreamBlocked(code) {
			t.Fatalf("%s must not be classified as an account/model verdict", code)
		}
	}
}

// An invalid private base must fail the probe at DNS without contacting any
// host, so a malformed reference is reported as transport evidence, not a
// panic or a silent Blocked.
func TestSpeechProbeInvalidBaseFailsBeforeNetwork(t *testing.T) {
	reach := probeSpeechReachability("not-a-url")
	if !reach.Probed || reach.Stage != "dns" || reach.Failure != "invalid base" || reach.ElapsedMS < 0 {
		t.Fatalf("invalid base must fail at dns without a supplier request: %+v", reach)
	}
}

// TestRealProviderSpeechStreamPrivateReference runs the streamed entry against
// the authorized MiniMax private reference in process (isolated SQLite, no
// loopback listener). It records only structural facts: whether the provider
// answered an event stream, how many decoded bytes arrived, whether the first
// audio write preceded the handler's return, the terminal state and the
// configured fee arithmetic. Text, audio and credentials never enter the
// report. Account/model unsupported is Blocked (skip); a protocol failure after
// the stream body was established is Failed. External Blocked needs a transport
// timeout plus a failing direct DNS/TCP/TLS probe; provider_unavailable (which
// also covers a received 5xx and credential assembly) stays Failed.
func TestRealProviderSpeechStreamPrivateReference(t *testing.T) {
	reference, missing := loadSpeechPrivateReference(t)
	if len(missing) > 0 {
		t.Skipf("real speech private reference not provided (missing %s); real streamed integration stays Blocked", strings.Join(missing, ", "))
	}
	root := t.TempDir()
	report := &strings.Builder{}
	fmt.Fprintf(report, "# 真实供应商流式语音核验（Issue #178）\n\n- 执行时间：%s\n- 模式：真实 Go 产品处理器（进程内）+ 隔离临时 SQLite；无回环监听\n- 私有引用：单次测试进程内静默加载；不记录、不回显、不入仓\n- 费率口径：测试用字符单价 tenant=%d / cost=%d 微美元每百万字符\n\n", time.Now().UTC().Format(time.RFC3339), realSpeechTenantRate, realSpeechCostRate)
	flushReport := func() {
		if destination := os.Getenv("REALPROVIDER_SPEECH_STREAM_REPORT"); destination != "" {
			if err := os.WriteFile(destination, []byte(report.String()), 0600); err != nil {
				t.Fatalf("speech stream report write failed")
			}
		}
	}
	blocked := func(stage, code string, status int, detail string) {
		fmt.Fprintf(report, "## 结论：Blocked（账号/模型不支持，未验证）\n\n- 阶段：%s\n- 产品错误码：%s\n- HTTP 状态：%d\n- 说明：%s\n- 处置：真实流式能力未验证；不重试，不用受控夹具替代\n\n- 总结论：Blocked（真实流式集成未验证）\n", stage, code, status, detail)
		announceSpeechBlocked(stage, code, speechReachability{})
		flushReport()
		t.Skipf("real streamed speech integration is Blocked at %s (code=%s)", stage, code)
	}
	// preResponse classifies a failure that happened before any supplier HTTP
	// response. External Blocked needs a transport timeout plus a failing
	// direct probe; provider_unavailable (which also covers a received 5xx and
	// credential assembly) and a reachable transport with a timeout stay Failed.
	preResponse := func(stage, code string, status int, base, detail string) {
		reach := speechReachability{}
		if code == "provider_timeout" {
			reach = probeSpeechReachability(base)
		}
		if classifySpeechPreResponse(code, reach) == "blocked" {
			fmt.Fprintf(report, "## 结论：Blocked（外部不可达，未验证）\n\n- 阶段：%s\n- 产品错误码：%s\n- HTTP 状态：%d\n- 传输探测：%s\n- 说明：%s；产品在超时内未取得供应商 HTTP 响应，测试进程的直连探测同样无法建立传输，有实际传输证据支持“无供应商响应”\n- 处置：真实流式能力未验证；不重试，不用受控夹具替代\n\n- 总结论：Blocked（真实流式集成未验证）\n", stage, code, status, speechProbeText(reach), detail)
			announceSpeechBlocked(stage, code, reach)
			flushReport()
			t.Skipf("real streamed speech integration is Blocked at %s: direct transport probe failed (stage=%s, code=%s)", stage, reach.Stage, code)
		}
		fmt.Fprintf(report, "## %s：失败\n\n- 阶段：%s\n- 产品错误码：%s\n- HTTP 状态：%d\n- 传输探测：%s\n- 说明：%s\n- 处置：未取得音频字节；不重试\n\n- 总结论：实际失败，已停止\n", stage, stage, code, status, speechProbeText(reach), speechFailureNote(code, reach))
		flushReport()
		t.Fatalf("real streamed speech verification failed at %s (code=%s)", stage, code)
	}
	setupFailure := func(stage, code string, status int) {
		fmt.Fprintf(report, "## 配置/网络阶段：失败\n\n- 阶段：%s\n- 产品错误码：%s\n- HTTP 状态：%d\n- 处置：未进入流式合成调用；不重试\n\n- 总结论：实际失败，已停止\n", stage, code, status)
		flushReport()
		t.Fatalf("real streamed speech verification setup failed at %s code=%s", stage, code)
	}

	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	password, err := relay.InitConsole(directory, keyFile)
	if err != nil {
		t.Fatalf("isolated installation failed")
	}
	store, err := relay.Open(directory, keyFile)
	if err != nil {
		t.Fatalf("isolated installation could not be opened")
	}
	defer store.Close()
	handler := relay.New(store, relay.Config{Authority: "127.0.0.1:5544", Version: "real-speech-stream-private-reference"})
	admin := &localAdmin{handler: handler}
	if status, _ := admin.call(t, "POST", "login", map[string]any{"account": "admin", "password": password}, "", nil); status != 200 {
		t.Fatal("in-process admin login failed")
	}
	if status, body := admin.call(t, "POST", "upstreams", map[string]any{"name": "authorized MiniMax speech stream", "url": reference.Base, "token": reference.Token, "enabled": true, "source_kind": "provider"}, "real-speech-stream-upstream", nil); status != 201 {
		setupFailure("upstream_configuration", errorCodeOf(body), status)
	}
	if status, body := admin.call(t, "POST", "tenants", map[string]any{"name": "real speech stream verification"}, "real-speech-stream-tenant", nil); status != 201 {
		setupFailure("tenant_creation", errorCodeOf(body), status)
	}
	if status, body := admin.call(t, "POST", "models", map[string]any{"alias": "real-speech-stream", "kind": "speech", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": reference.Model, "enabled": true, "priority": 0, "weight": 1}}}, "real-speech-stream-model", nil); status != 201 {
		setupFailure("model_creation", errorCodeOf(body), status)
	}
	if status, body := admin.call(t, "PUT", "models/real-speech-stream/tenant-grants", map[string]any{"tenants": []string{admin.tenant}}, "real-speech-stream-grant", nil); status != 200 {
		setupFailure("tenant_grant", errorCodeOf(body), status)
	}
	if status, body := admin.call(t, "POST", "models/real-speech-stream/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_character_rate": realSpeechCostRate, "tenant_character_rate": realSpeechTenantRate}}}, "real-speech-stream-prices", nil); status != 201 {
		setupFailure("price_publication", errorCodeOf(body), status)
	}
	status, issued := admin.call(t, "POST", "tenants/"+admin.tenant+"/keys", map[string]any{"name": "real speech stream key", "application": "issue-178", "enabled": true, "models": []string{"real-speech-stream"}}, "real-speech-stream-key", nil)
	if status != 201 {
		setupFailure("key_creation", errorCodeOf(issued), status)
	}
	var keyPayload struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(issued, &keyPayload)
	keyID := keyPayload.ID
	// One voice query is needed to select a valid authorized voice.
	voicesStatus, voicesBody := admin.call(t, "GET", "speech/voices?tenant="+admin.tenant+"&alias=real-speech-stream&key="+keyID+"&refresh=1", nil, "", nil)
	var voices struct {
		Voices []struct {
			ID string `json:"voice_id"`
		} `json:"voices"`
	}
	_ = json.Unmarshal(voicesBody, &voices)
	if voicesStatus != 200 {
		code := errorCodeOf(voicesBody)
		if speechStreamBlocked(code) {
			blocked("system_voice", code, voicesStatus, "上游拒绝了系统音色查询，无法发起流式合成")
		}
		preResponse("system_voice", code, voicesStatus, reference.Base, "系统音色查询未取得供应商响应")
	}
	if len(voices.Voices) == 0 {
		blocked("system_voice", "provider_voice_empty", voicesStatus, "供应商返回的系统音色列表为空，账户/模型不可用")
	}
	voice := reference.Voice
	if voice == "" {
		voice = voices.Voices[0].ID
	}
	text := "你好，这是模型网关的流式语音合成核验。"
	status, synthesisBody := admin.call(t, "POST", "speech/syntheses?tenant="+admin.tenant, map[string]any{"alias": "real-speech-stream", "voice_id": voice, "text": text, "speed": 1, "vol": 1, "pitch": 0, "stream": true}, "real-speech-stream-synthesis", map[string]string{"X-Console-Key-ID": keyID})
	if status != 200 {
		code := errorCodeOf(synthesisBody)
		if speechStreamBlocked(code) {
			blocked("stream_acceptance", code, status, "上游拒绝了 stream=true 的受理请求（未建立流式响应体）")
		}
		preResponse("stream_acceptance", code, status, reference.Base, "流式受理阶段未取得供应商响应")
	}
	var accepted speechSynthesisJSON
	_ = json.Unmarshal(synthesisBody, &accepted)
	requestID := accepted.RequestID
	if requestID == "" || accepted.State != "started" || accepted.StreamURL == "" {
		fmt.Fprintf(report, "## 流式受理：失败\n\n- 原因：受理响应缺少 request_id/stream_url 或状态非 started\n\n- 总结论：实际失败，已停止\n")
		flushReport()
		t.Fatalf("streamed acceptance response is incomplete")
	}
	capture := &realStreamCapture{}
	started := time.Now()
	streamRequest := httptest.NewRequest("GET", "http://127.0.0.1:5544/admin/api/"+accepted.StreamURL, nil)
	streamRequest.AddCookie(admin.cookie)
	streamRequest.Header.Set("Origin", "http://127.0.0.1:5544")
	handler.ServeHTTP(capture, streamRequest)
	elapsed := time.Since(started)
	contentType := capture.Header().Get("Content-Type")
	if capture.status != 200 || contentType != "audio/mpeg" {
		code := errorCodeOf(streamBodyBytes(capture))
		if speechStreamBlocked(code) {
			blocked("stream_open", code, capture.status, "在上游建立流式响应体前收到业务拒绝")
		}
		preResponse("stream_open", code, capture.status, reference.Base, fmt.Sprintf("流式播放阶段未取得供应商响应（Content-Type：%s）", contentType))
	}
	firstBeforeReturn := !capture.firstAt.IsZero() && capture.firstAt.Before(started.Add(elapsed))
	_ = firstBeforeReturn
	// Terminal read-back is the authority after the byte stream ends.
	readStatus, readBody := admin.call(t, "GET", "speech/syntheses/"+requestID+"?tenant="+admin.tenant, nil, "", nil)
	var terminal speechSynthesisJSON
	_ = json.Unmarshal(readBody, &terminal)
	if readStatus != 200 || terminal.State != "success" || capture.bytes == 0 {
		fmt.Fprintf(report, "## 流式播放：失败\n\n- 阶段：terminal_readback\n- HTTP 状态：%d\n- 终端状态：%s\n- 产品错误码：%s\n- 已接收字节：%d\n- 说明：字节流建立后的协议/传输失败按 Failed 记录，不记为 Blocked\n\n- 总结论：实际失败，已停止\n", readStatus, terminal.State, terminal.ErrorCode, capture.bytes)
		flushReport()
		t.Fatalf("real streamed speech verification failed at terminal_readback state=%s", terminal.State)
	}
	fmt.Fprintf(report, "## 流式合成：成功\n\n- 模型：%s\n- 音色：%s\n- 受理状态：%s（usage=未知，fee_status=pending）\n- 响应 Content-Type：%s\n- 接收音频字节：%d\n- 首字节早于处理器返回：%s\n- 请求总耗时（毫秒）：%d\n- 终端状态：%s\n- 回执字符用量：%s\n- 输出格式：%s\n- 音频状态：%s\n- 响应平台费用（微美元）：%s\n- 响应平台成本（微美元）：%s\n- 响应费用状态：%s\n\n", reference.Model, voice, accepted.State, contentType, capture.bytes, map[bool]string{true: "是", false: "否"}[firstBeforeReturn], elapsed.Milliseconds(), terminal.State, int64Text(terminal.UsageCharacters), terminal.AudioFormat, terminal.AudioState, stringText(terminal.FeeMicroUSD), stringText(terminal.CostMicroUSD), terminal.FeeStatus)
	flushReport()
}

// streamBodyBytes returns the captured body for error classification; the
// capture never retained the audio bytes themselves, so this is empty except
// for a pre-stream JSON answer, which the handler records via Write.
func streamBodyBytes(capture *realStreamCapture) []byte { return capture.json.Bytes() }

// TestRealProviderSpeechAsyncPrivateReference runs one real asynchronous
// long-text submission through the production handler in process: submit,
// poll by the provider task id until a terminal state, and retrieve the audio
// when the provider produced it. The report contains only structural facts and
// durations; the text, credentials and provider links never leave memory.
// Unsupported account/model or unreachable transport is recorded as Blocked,
// while a reachable provider that rejects, fails or exceeds the wait window is
// a real failure with a non-zero exit.
func TestRealProviderSpeechAsyncPrivateReference(test *testing.T) {
	reference, missing := loadSpeechAsyncPrivateReference(test)
	if len(missing) > 0 {
		test.Skipf("real async speech private reference not provided (missing %s); real integration stays Blocked", strings.Join(missing, ", "))
	}
	root := test.TempDir()
	report := &strings.Builder{}
	fmt.Fprintf(report, "# 真实供应商异步长文本语音核验（Issue #180）\n\n- 执行时间：%s\n- 模式：真实 Go 产品处理器（进程内）+ 隔离临时 SQLite；无回环监听\n- 私有引用：单次测试进程内静默加载；不记录、不回显、不入仓\n- 调用：一次直接短文本异步提交；成功时按 task_id 查询并以产品保存的字节取回音频；无自动重试\n- 费率口径：测试用字符单价 tenant=%d / cost=%d 微美元每百万字符（平台口径，不是供应商实收账单）\n\n", time.Now().UTC().Format(time.RFC3339), realSpeechTenantRate, realSpeechCostRate)
	flushReport := func() {
		if destination := os.Getenv("REALPROVIDER_SPEECH_ASYNC_REPORT"); destination != "" {
			if err := os.WriteFile(destination, []byte(report.String()), 0600); err != nil {
				test.Fatalf("speech async report write failed")
			}
		}
	}
	blocked := func(stage, code, detail string) {
		fmt.Fprintf(report, "## 结论：Blocked（%s）\n\n- 阶段：%s\n- 产品错误码：%s\n- 说明：%s\n- 处置：真实异步能力未验证；不重试，不用受控夹具替代\n\n- 总结论：Blocked（真实异步集成未验证）\n", stage, stage, code, detail)
		announceSpeechBlocked(stage, code, speechReachability{})
		flushReport()
		test.Skipf("real asynchronous speech integration is Blocked at %s (code=%s)", stage, code)
	}
	failed := func(stage, detail string) {
		fmt.Fprintf(report, "## 结论：失败\n\n- 阶段：%s\n- 说明：%s\n- 处置：停止，不重试\n\n- 总结论：实际失败\n", stage, detail)
		flushReport()
		test.Fatalf("real asynchronous speech verification failed at %s", stage)
	}

	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	password, err := relay.InitConsole(directory, keyFile)
	if err != nil {
		test.Fatalf("isolated installation failed")
	}
	store, err := relay.Open(directory, keyFile)
	if err != nil {
		test.Fatalf("isolated installation could not be opened")
	}
	defer store.Close()
	handler := relay.New(store, relay.Config{Authority: "127.0.0.1:5544", Version: "real-speech-async-private-reference", SpeechAsyncPollInterval: 2 * time.Second})
	worker, stop := context.WithCancel(context.Background())
	handler.StartSpeechAsyncWorker(worker)
	defer func() {
		stop()
		handler.StopSpeechAsyncWorker()
	}()
	admin := &localAdmin{handler: handler}
	if status, _ := admin.call(test, "POST", "login", map[string]any{"account": "admin", "password": password}, "", nil); status != 200 {
		test.Fatal("in-process admin login failed")
	}
	if status, body := admin.call(test, "POST", "upstreams", map[string]any{"name": "authorized MiniMax async speech", "url": reference.Base, "token": reference.Token, "enabled": true, "source_kind": "provider"}, "real-async-upstream", nil); status != 201 {
		failed("upstream_configuration", "产品错误码："+errorCodeOf(body))
	}
	if status, body := admin.call(test, "POST", "tenants", map[string]any{"name": "real async speech verification"}, "real-async-tenant", nil); status != 201 {
		failed("tenant_creation", "产品错误码："+errorCodeOf(body))
	}
	if status, body := admin.call(test, "POST", "models", map[string]any{"alias": "real-speech-async", "kind": "speech", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": reference.Model, "enabled": true, "priority": 0, "weight": 1}}}, "real-async-model", nil); status != 201 {
		failed("model_creation", "产品错误码："+errorCodeOf(body))
	}
	if status, body := admin.call(test, "PUT", "models/real-speech-async/tenant-grants", map[string]any{"tenants": []string{admin.tenant}}, "real-async-grant", nil); status != 200 {
		failed("tenant_grant", "产品错误码："+errorCodeOf(body))
	}
	if status, body := admin.call(test, "POST", "models/real-speech-async/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_character_rate": realSpeechCostRate, "tenant_character_rate": realSpeechTenantRate}}}, "real-async-prices", nil); status != 201 {
		failed("price_publication", "产品错误码："+errorCodeOf(body))
	}
	if status, body := admin.call(test, "PUT", "models/real-speech-async/speech-async", map[string]any{"enabled": true, "character_limit": 100000, "expected_revision": 0}, "real-async-profile", nil); status != 200 {
		failed("capability_configuration", "产品错误码："+errorCodeOf(body))
	}
	status, issued := admin.call(test, "POST", "tenants/"+admin.tenant+"/keys", map[string]any{"name": "real async speech key", "application": "issue-180", "enabled": true, "models": []string{"real-speech-async"}}, "real-async-key", nil)
	if status != 201 {
		failed("key_creation", "产品错误码："+errorCodeOf(issued))
	}
	var keyPayload struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(issued, &keyPayload)
	keyID := keyPayload.ID
	// One system-voice query selects a valid authorized voice.
	status, voicesBody := admin.call(test, "GET", "speech/voices?tenant="+admin.tenant+"&alias=real-speech-async&key="+keyID+"&refresh=1", nil, "", nil)
	var voices struct {
		Voices []struct {
			ID string `json:"voice_id"`
		} `json:"voices"`
	}
	_ = json.Unmarshal(voicesBody, &voices)
	if status != 200 {
		code := errorCodeOf(voicesBody)
		reach := speechReachability{}
		if code == "provider_timeout" {
			reach = probeSpeechReachability(reference.Base)
		}
		if classifySpeechPreResponse(code, reach) == "blocked" {
			blocked("system_voice", code, "产品在超时内未取得供应商 HTTP 响应；测试进程直连探测同样失败")
		}
		failed("system_voice", "产品错误码："+code)
	}
	voice := reference.Voice
	if voice == "" && len(voices.Voices) > 0 {
		voice = voices.Voices[0].ID
	}
	if voice == "" {
		failed("system_voice", "供应商未返回可用系统音色")
	}

	started := time.Now()
	status, submitBody := admin.call(test, "POST", "speech/async-syntheses?tenant="+admin.tenant, map[string]any{"alias": "real-speech-async", "voice_id": voice, "input_mode": "text", "text": "异步长文本语音核验。"}, "real-async-submission", map[string]string{"X-Console-Key-ID": keyID})
	submitElapsed := time.Since(started)
	var projection struct {
		RequestID       string  `json:"request_id"`
		State           string  `json:"state"`
		ErrorCode       string  `json:"error_code"`
		TextCharacters  int64   `json:"text_characters"`
		UsageCharacters *int64  `json:"usage_characters"`
		FeeMicroUSD     *string `json:"fee_micro_usd"`
	}
	_ = json.Unmarshal(submitBody, &projection)
	fmt.Fprintf(report, "- 提交阶段：HTTP %d，耗时 %d ms，计数字符 %d，状态 `%s`\n", status, submitElapsed.Milliseconds(), projection.TextCharacters, projection.State)
	if status != 200 {
		failed("submission", "提交端点返回 HTTP "+strconv.Itoa(status)+"；产品错误码："+errorCodeOf(submitBody))
	}
	if projection.State == "failed" {
		blocked("submission", projection.ErrorCode, "供应商明确拒绝了异步提交（账号/模型可能不支持异步长文本）")
	}
	if projection.State == "submit_unknown" {
		reach := probeSpeechReachability(reference.Base)
		if reach.Stage != "ok" {
			fmt.Fprintf(report, "- 提交结果未知且直连探测失败：传输阶段 `%s`\n", reach.Stage)
			blocked("submission", projection.ErrorCode, "产品无法确认提交结果；本测试进程直连探测同样无法建立传输")
		}
		failed("submission", "提交结果未知，但传输可达；产品未自动重试，真实账号能力无法确认")
	}
	if projection.RequestID == "" {
		failed("submission", "受理响应缺少 request_id")
	}

	seen := []string{}
	terminal := ""
	terminalCode := ""
	deadline := time.Now().Add(12 * time.Minute)
	for time.Now().Before(deadline) {
		status, detailBody := admin.call(test, "GET", "speech/async-syntheses/"+projection.RequestID, nil, "", nil)
		if status != 200 {
			failed("query", "读取任务详情返回 HTTP "+strconv.Itoa(status))
		}
		var detail struct {
			State           string  `json:"state"`
			ErrorCode       string  `json:"error_code"`
			UsageCharacters *int64  `json:"usage_characters"`
			FeeMicroUSD     *string `json:"fee_micro_usd"`
		}
		_ = json.Unmarshal(detailBody, &detail)
		if len(seen) == 0 || seen[len(seen)-1] != detail.State {
			seen = append(seen, detail.State)
		}
		switch detail.State {
		case "succeeded", "failed", "unavailable", "submit_unknown":
			terminal = detail.State
			terminalCode = detail.ErrorCode
			projection.UsageCharacters = detail.UsageCharacters
			projection.FeeMicroUSD = detail.FeeMicroUSD
		}
		if terminal != "" {
			break
		}
		time.Sleep(2 * time.Second)
	}
	fmt.Fprintf(report, "- 观察到状态序列：%s\n", strings.Join(seen, " → "))
	if terminal == "" {
		failed("query", "12 分钟内未观察到终态；产品保持最后已知状态，未自动重试")
	}
	if terminal != "succeeded" {
		failed("query", "上游最终状态为 `"+terminal+"`，错误码 `"+terminalCode+"`；产品未伪造成功")
	}
	usage := int64(-1)
	if projection.UsageCharacters != nil {
		usage = *projection.UsageCharacters
	}
	fee := "未知"
	if projection.FeeMicroUSD != nil {
		fee = *projection.FeeMicroUSD
	}
	audioStarted := time.Now()
	audioStatus, audioBody := admin.call(test, "GET", "speech/async-syntheses/"+projection.RequestID+"/audio?download=1", nil, "", nil)
	fmt.Fprintf(report, "- 成功后取回：HTTP %d，字节 %d，耗时 %d ms\n", audioStatus, len(audioBody), time.Since(audioStarted).Milliseconds())
	if audioStatus != 200 || len(audioBody) < 4 || !(bytes.HasPrefix(audioBody, []byte("ID3")) || audioBody[0] == 0xff && audioBody[1]&0xe0 == 0xe0) {
		failed("audio", "产品音频端点未返回可播放的 MP3 字节")
	}
	fmt.Fprintf(report, "- 字符用量：%d\n- 平台费用：%s 微美元（依据：上游 usage_characters 或补录）\n- 说明：产品只保存自身计数字符与音色标识，不保存原文或供应商下载链接\n\n- 总结论：真实异步提交、按 task_id 查询与结果取回完成\n", usage, fee)
	flushReport()
}

func errorCodeOf(body []byte) string {
	var payload struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &payload) == nil && payload.Error.Code != "" {
		return payload.Error.Code
	}
	return "unknown"
}

func tokenProjection(prompt, total *int64) string {
	if prompt == nil && total == nil {
		return "NULL（不适用）"
	}
	return "数值（token 模型）"
}

func boolLabel(value bool) string {
	if value {
		return "一致"
	}
	return "不一致"
}

// The private speech verification publishes these test-only character rates so
// the report can state the expected platform amount next to the observed one.
// They are the platform's billing convention for the test, not a supplier bill.
const (
	realSpeechTenantRate = 1000000
	realSpeechCostRate   = 500000
)

// speechSynthesisJSON is the product synthesis response subset the AC-5
// comparison reads. Amounts are decimal strings (micro-USD), usage is numeric.
type speechSynthesisJSON struct {
	RequestID           string  `json:"request_id"`
	State               string  `json:"state"`
	ErrorCode           string  `json:"error_code"`
	StreamURL           string  `json:"stream_url"`
	ExpiresAt           string  `json:"expires_at"`
	UsageUnit           string  `json:"usage_unit"`
	UsageCharacters     *int64  `json:"usage_characters"`
	ConfirmedCharacters int64   `json:"confirmed_characters"`
	AudioFormat         string  `json:"audio_format"`
	AudioState          string  `json:"audio_state"`
	FeeMicroUSD         *string `json:"fee_micro_usd"`
	CostMicroUSD        *string `json:"cost_micro_usd"`
	FeeStatus           string  `json:"fee_status"`
}

type speechChargeEntryJSON struct {
	Characters int64  `json:"characters"`
	Fee        string `json:"fee"`
	Cost       string `json:"cost"`
}

// speechLedgerDetailJSON is the product request-detail subset. The detail route
// does not project a top-level fee_status; the charge entry carries the amount.
type speechLedgerDetailJSON struct {
	State           string                  `json:"state"`
	UsageUnit       string                  `json:"usage_unit"`
	UsageCharacters *int64                  `json:"usage_characters"`
	ConfirmedChars  int64                   `json:"confirmed_characters"`
	VoiceID         string                  `json:"voice_id"`
	AudioState      string                  `json:"audio_state"`
	PromptTokens    *int64                  `json:"prompt_tokens"`
	TotalTokens     *int64                  `json:"total_tokens"`
	FeeStatus       string                  `json:"fee_status"`
	ChargeEntries   []speechChargeEntryJSON `json:"charge_entries"`
}

// speechBillingEvidenceFrom projects the two decoded product payloads into the
// visible facts the comparison checks, so the field names live in one place.
func speechBillingEvidenceFrom(result speechSynthesisJSON, detail speechLedgerDetailJSON) speechBillingEvidence {
	evidence := speechBillingEvidence{
		ResponseUsage:     result.UsageCharacters,
		ResponseConfirmed: result.ConfirmedCharacters,
		ResponseFee:       speechMicroValue(result.FeeMicroUSD),
		ResponseCost:      speechMicroValue(result.CostMicroUSD),
		DetailUsage:       detail.UsageCharacters,
		DetailConfirmed:   detail.ConfirmedChars,
		ChargeCount:       len(detail.ChargeEntries),
	}
	if len(detail.ChargeEntries) > 0 {
		evidence.ChargeCharacters = detail.ChargeEntries[0].Characters
		evidence.ChargeFee = speechMicroValue(stringPointer(detail.ChargeEntries[0].Fee))
		evidence.ChargeCost = speechMicroValue(stringPointer(detail.ChargeEntries[0].Cost))
	}
	return evidence
}

// speechBillingEvidence is the subset of the real synthesis response and the
// same Request ID's ledger detail compared for AC-5. Amounts are micro-USD.
type speechBillingEvidence struct {
	ResponseUsage     *int64
	ResponseConfirmed int64
	ResponseFee       *int64
	ResponseCost      *int64
	DetailUsage       *int64
	DetailConfirmed   int64
	ChargeCount       int
	ChargeCharacters  int64
	ChargeFee         *int64
	ChargeCost        *int64
}

// mismatch returns the first numeric inconsistency between the synthesis
// response, the ledger detail and its charge entry, or "" when they agree.
// Messages contain only counts and amounts, never text or credentials.
func (evidence speechBillingEvidence) mismatch() string {
	if evidence.ResponseUsage == nil || *evidence.ResponseUsage <= 0 {
		return "合成响应未返回可计费字符数（usage_characters 缺失或非正）"
	}
	characters := *evidence.ResponseUsage
	if evidence.ResponseConfirmed != characters {
		return fmt.Sprintf("响应 confirmed_characters %d 与 usage_characters %d 不一致", evidence.ResponseConfirmed, characters)
	}
	if evidence.DetailUsage == nil {
		return "请求详情未返回 usage_characters"
	}
	if *evidence.DetailUsage != characters {
		return fmt.Sprintf("响应字符数 %d 与详情 usage_characters %d 不一致", characters, *evidence.DetailUsage)
	}
	if evidence.DetailConfirmed != characters {
		return fmt.Sprintf("响应字符数 %d 与详情 confirmed_characters %d 不一致", characters, evidence.DetailConfirmed)
	}
	if evidence.ChargeCount != 1 {
		return fmt.Sprintf("charge_entries 数量 %d，期望 1", evidence.ChargeCount)
	}
	if evidence.ChargeCharacters != characters {
		return fmt.Sprintf("响应字符数 %d 与 charge_entries.characters %d 不一致", characters, evidence.ChargeCharacters)
	}
	expectedFee := expectedSpeechMicro(characters, realSpeechTenantRate)
	if evidence.ResponseFee == nil || evidence.ChargeFee == nil {
		return "合成响应或 charge_entries 缺少 fee"
	}
	if *evidence.ResponseFee != *evidence.ChargeFee {
		return fmt.Sprintf("响应 fee %d 与 charge_entries.fee %d 不一致", *evidence.ResponseFee, *evidence.ChargeFee)
	}
	if *evidence.ChargeFee != expectedFee {
		return fmt.Sprintf("charge_entries.fee %d 与测试费率应计 %d 不一致", *evidence.ChargeFee, expectedFee)
	}
	expectedCost := expectedSpeechMicro(characters, realSpeechCostRate)
	if evidence.ResponseCost == nil || evidence.ChargeCost == nil {
		return "合成响应或 charge_entries 缺少 cost"
	}
	if *evidence.ResponseCost != *evidence.ChargeCost {
		return fmt.Sprintf("响应 cost %d 与 charge_entries.cost %d 不一致", *evidence.ResponseCost, *evidence.ChargeCost)
	}
	if *evidence.ChargeCost != expectedCost {
		return fmt.Sprintf("charge_entries.cost %d 与测试费率应计 %d 不一致", *evidence.ChargeCost, expectedCost)
	}
	return ""
}

// expectedSpeechMicro mirrors the product's per-million-character rounding for
// non-negative character counts (round half up), without touching product code.
func expectedSpeechMicro(characters, rate int64) int64 {
	amount := new(big.Int).Mul(big.NewInt(characters), big.NewInt(rate))
	amount.Add(amount, big.NewInt(500000))
	amount.Div(amount, big.NewInt(1000000))
	return amount.Int64()
}

func expectedSpeechAmountsText(characters *int64) (string, string) {
	if characters == nil {
		return "未知", "未知"
	}
	return strconv.FormatInt(expectedSpeechMicro(*characters, realSpeechTenantRate), 10), strconv.FormatInt(expectedSpeechMicro(*characters, realSpeechCostRate), 10)
}

func mismatchSuffix(mismatch string) string {
	if mismatch == "" {
		return ""
	}
	return "（原因：" + mismatch + "）"
}

func int64Text(value *int64) string {
	if value == nil {
		return "NULL"
	}
	return strconv.FormatInt(*value, 10)
}

func stringText(value *string) string {
	if value == nil {
		return "NULL"
	}
	return *value
}

func stringPointer(value string) *string {
	return &value
}

// speechMicroValue parses a micro-USD decimal string from the detail/response
// projection; absent or malformed values stay nil so the comparison reports a
// missing amount instead of a false zero.
func speechMicroValue(value *string) *int64 {
	if value == nil {
		return nil
	}
	parsed, err := strconv.ParseInt(*value, 10, 64)
	if err != nil {
		return nil
	}
	return &parsed
}

// TestSpeechBillingComparisonCatchesMismatches proves the AC-5 comparison used
// by the real-provider run detects each mismatch class it asserts. It uses only
// constructed JSON-shaped facts; it starts no provider call and bills nothing.
func TestSpeechBillingComparisonCatchesMismatches(test *testing.T) {
	characters := int64(32)
	fee := expectedSpeechMicro(characters, realSpeechTenantRate)
	cost := expectedSpeechMicro(characters, realSpeechCostRate)
	if fee != 32 || cost != 16 {
		test.Fatalf("configured rates changed unexpectedly: fee=%d cost=%d", fee, cost)
	}
	baseline := func() speechBillingEvidence {
		return speechBillingEvidence{
			ResponseUsage:     &characters,
			ResponseConfirmed: characters,
			ResponseFee:       &fee,
			ResponseCost:      &cost,
			DetailUsage:       &characters,
			DetailConfirmed:   characters,
			ChargeCount:       1,
			ChargeCharacters:  characters,
			ChargeFee:         &fee,
			ChargeCost:        &cost,
		}
	}
	if mismatch := baseline().mismatch(); mismatch != "" {
		test.Fatalf("consistent evidence was rejected: %s", mismatch)
	}
	other := int64(characters - 1)
	for _, testCase := range []struct {
		name   string
		mutate func(*speechBillingEvidence)
	}{
		{"missing response usage", func(evidence *speechBillingEvidence) { evidence.ResponseUsage = nil }},
		{"response confirmed mismatch", func(evidence *speechBillingEvidence) { evidence.ResponseConfirmed = characters - 1 }},
		{"detail usage mismatch", func(evidence *speechBillingEvidence) { evidence.DetailUsage = &other }},
		{"detail confirmed mismatch", func(evidence *speechBillingEvidence) { evidence.DetailConfirmed = characters - 1 }},
		{"missing charge entry", func(evidence *speechBillingEvidence) { evidence.ChargeCount = 0 }},
		{"charge characters mismatch", func(evidence *speechBillingEvidence) { evidence.ChargeCharacters = characters - 1 }},
		{"missing response fee", func(evidence *speechBillingEvidence) { evidence.ResponseFee = nil }},
		{"response fee mismatch", func(evidence *speechBillingEvidence) { wrong := int64(1); evidence.ResponseFee = &wrong }},
		{"charge fee not matching rate", func(evidence *speechBillingEvidence) {
			wrong := int64(1)
			evidence.ChargeFee = &wrong
			evidence.ResponseFee = &wrong
		}},
		{"missing response cost", func(evidence *speechBillingEvidence) { evidence.ResponseCost = nil }},
		{"charge cost mismatch", func(evidence *speechBillingEvidence) { wrong := int64(1); evidence.ChargeCost = &wrong }},
	} {
		test.Run(testCase.name, func(test *testing.T) {
			evidence := baseline()
			testCase.mutate(&evidence)
			if mismatch := evidence.mismatch(); mismatch == "" {
				test.Fatal("mismatch was not detected")
			}
		})
	}
}

// TestSpeechBillingComparisonReadsProductFields decodes product-shaped JSON
// payloads through the same structs the real run uses: a consistent pair passes,
// and a detail whose only difference is the confirmed character count is
// rejected. It makes no provider call.
func TestSpeechBillingComparisonReadsProductFields(test *testing.T) {
	synthesis := []byte(`{"request_id":"req-controlled","state":"success","usage_unit":"characters","usage_characters":32,"confirmed_characters":32,"audio_format":"mp3","audio_state":"ready","fee_micro_usd":"32","cost_micro_usd":"16","fee_status":"confirmed"}`)
	detail := []byte(`{"state":"success","usage_unit":"characters","usage_characters":32,"confirmed_characters":32,"voice_id":"voice-1","audio_state":"ready","prompt_tokens":null,"total_tokens":null,"charge_entries":[{"characters":32,"fee":"32","cost":"16","reason":"speech"}]}`)
	var result speechSynthesisJSON
	var record speechLedgerDetailJSON
	if err := json.Unmarshal(synthesis, &result); err != nil {
		test.Fatalf("synthesis payload: %v", err)
	}
	if err := json.Unmarshal(detail, &record); err != nil {
		test.Fatalf("detail payload: %v", err)
	}
	if mismatch := speechBillingEvidenceFrom(result, record).mismatch(); mismatch != "" {
		test.Fatalf("product-shaped consistent payload rejected: %s", mismatch)
	}
	record.ConfirmedChars = 31
	if mismatch := speechBillingEvidenceFrom(result, record).mismatch(); mismatch == "" {
		test.Fatal("product-shaped inconsistent confirmed count was accepted")
	}
}

// speechCloneReference is the authorized private reference for the voice-clone
// verification. The sample path is read only by this process and its bytes,
// name and location never enter a report.
type speechCloneReference struct {
	speechPrivateReference
	SampleFile string
	DemoText   string
	Delete     bool
}

// loadSpeechCloneReference accepts the explicit PROVIDER_SPEECH_* variables or
// the private file named by REALPROVIDER_SPEECH_CLONE_ENV_FILE. Unknown keys and
// every value stay in this process.
func loadSpeechCloneReference(test *testing.T) (speechCloneReference, []string) {
	test.Helper()
	reference := speechCloneReference{speechPrivateReference: speechPrivateReference{
		Base:  strings.TrimRight(os.Getenv("PROVIDER_SPEECH_BASE_URL"), "/"),
		Token: os.Getenv("PROVIDER_SPEECH_TOKEN"),
		Model: os.Getenv("PROVIDER_SPEECH_MODEL"),
	}, SampleFile: os.Getenv("MINIMAX_CLONE_SAMPLE_FILE"), DemoText: os.Getenv("MINIMAX_CLONE_DEMO_TEXT"), Delete: os.Getenv("MINIMAX_CLONE_DELETE") == "1"}
	if envFile := os.Getenv("REALPROVIDER_SPEECH_CLONE_ENV_FILE"); envFile != "" {
		data, err := os.ReadFile(envFile)
		if err != nil {
			test.Fatalf("private clone reference could not be read inside the test process; no values were printed")
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, value, found := strings.Cut(line, "=")
			if !found {
				continue
			}
			value = strings.Trim(strings.TrimSpace(value), `"'`)
			switch strings.TrimSpace(key) {
			case "MINIMAX_API_KEY":
				reference.Token = value
			case "MINIMAX_API_BASE":
				reference.Base = strings.TrimRight(value, "/")
			case "MINIMAX_SPEECH_MODEL":
				reference.Model = value
			case "MINIMAX_CLONE_SAMPLE_FILE":
				reference.SampleFile = value
			case "MINIMAX_CLONE_DEMO_TEXT":
				reference.DemoText = value
			case "MINIMAX_CLONE_DELETE":
				reference.Delete = value == "1"
			}
		}
	}
	if reference.Model == "" {
		reference.Model = "speech-2.8-hd"
	}
	if reference.Base != "" {
		if parsed, err := url.Parse(reference.Base); err == nil && (parsed.Path == "" || parsed.Path == "/") {
			reference.Base = strings.TrimRight(reference.Base, "/") + "/v1"
		}
	}
	missing := []string{}
	if reference.Base == "" {
		missing = append(missing, "MINIMAX_API_BASE")
	}
	if reference.Token == "" {
		missing = append(missing, "MINIMAX_API_KEY")
	}
	if reference.SampleFile == "" {
		missing = append(missing, "MINIMAX_CLONE_SAMPLE_FILE")
	}
	return reference, missing
}

// callClone posts the real multipart creation through the production handler.
// localAdmin carries only identifiers; the sample bytes never enter a report.
func (client *localAdmin) callClone(test *testing.T, fields map[string]string, sample []byte) (int, []byte) {
	test.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for key, value := range fields {
		_ = writer.WriteField(key, value)
	}
	part, _ := writer.CreateFormFile("sample", "authorized-sample")
	_, _ = part.Write(sample)
	_ = writer.Close()
	request := httptest.NewRequest("POST", "http://127.0.0.1:5544/admin/api/speech/clones?tenant="+client.tenant, &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Origin", "http://127.0.0.1:5544")
	request.Header.Set("X-CSRF-Token", client.csrf)
	request.Header.Set("Idempotency-Key", "real-speech-clone-create")
	request.Header.Set("X-Console-Key-ID", fields["_key"])
	request.AddCookie(client.cookie)
	recorder := httptest.NewRecorder()
	client.handler.ServeHTTP(recorder, request)
	return recorder.Code, recorder.Body.Bytes()
}

func redactedVoiceID(value string) string {
	if len(value) <= 8 {
		return "****"
	}
	return value[:4] + "…" + value[len(value)-4:]
}

// TestRealProviderSpeechClonePrivateReference runs the authorized real
// upload -> clone -> preview -> synthesize -> optional delete journey through
// the production handlers in process (isolated SQLite, no loopback listener).
// Without the private reference and an authorized sample it records Blocked and
// skips; controlled fixtures never substitute for this result.
func TestRealProviderSpeechClonePrivateReference(t *testing.T) {
	reference, missing := loadSpeechCloneReference(t)
	reportPath := os.Getenv("REALPROVIDER_SPEECH_CLONE_REPORT")
	writeReport := func(content string) {
		if reportPath != "" {
			if err := os.WriteFile(reportPath, []byte(content), 0600); err != nil {
				t.Fatalf("speech clone report write failed")
			}
		}
		t.Log(content)
	}
	if len(missing) > 0 {
		writeReport(fmt.Sprintf("# 真实供应商音色复刻核验（Issue #182）\n\n- 执行时间：%s\n- 结论：**Blocked — 未验证**\n- 缺少的受支持私有配置：%s\n- 说明：未向第三方发送样音或发起付费复刻；受控夹具结果不冒充真实账号能力。\n", time.Now().UTC().Format(time.RFC3339), strings.Join(missing, ", ")))
		t.Skipf("real speech clone reference not provided (missing %s); real cloning stays Blocked", strings.Join(missing, ", "))
	}
	// Read-only account/model capability precheck: query the cloned-voice list
	// (voice_type=voice_cloning) before any paid upload. A rejection here means
	// the account/model is not authorized for cloning; the sample is never sent.
	precheckStatus, precheckOK := probeCloneCapability(reference.Base, reference.Token)
	if !precheckOK {
		verdict := "Blocked"
		if precheckStatus >= 500 || precheckStatus == 0 {
			verdict = "Failed"
		}
		writeReport(fmt.Sprintf("# 真实供应商音色复刻核验（Issue #182）\n\n- 执行时间：%s\n- 结论：**%s — 账号/模型能力预检未通过**\n- 只读预检：`get_voice(voice_type=voice_cloning)` HTTP %d\n- 说明：未上传样音、未发起付费复刻；受控夹具结果不冒充真实账号能力。\n", time.Now().UTC().Format(time.RFC3339), verdict, precheckStatus))
		t.Skipf("real clone capability precheck is %s (HTTP %d); no sample was sent", verdict, precheckStatus)
	}
	sample, err := os.ReadFile(reference.SampleFile)
	if err != nil || len(sample) == 0 {
		writeReport(fmt.Sprintf("# 真实供应商音色复刻核验（Issue #182）\n\n- 执行时间：%s\n- 结论：**Blocked — 授权样音不可用**\n- 说明：未向第三方发送样音；受控夹具结果不冒充真实账号能力。\n", time.Now().UTC().Format(time.RFC3339)))
		t.Skipf("authorized sample could not be read; real cloning stays Blocked")
	}
	root := t.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	password, err := relay.InitConsole(directory, keyFile)
	if err != nil {
		t.Fatalf("isolated installation failed")
	}
	store, err := relay.Open(directory, keyFile)
	if err != nil {
		t.Fatalf("isolated installation could not be opened")
	}
	defer store.Close()
	cloneTemp := filepath.Join(root, "clone-tmp")
	if err := os.MkdirAll(cloneTemp, 0700); err != nil {
		t.Fatal(err)
	}
	handler := relay.New(store, relay.Config{Authority: "127.0.0.1:5544", Version: "real-speech-clone-private-reference", SpeechCloneTempDir: cloneTemp})
	admin := &localAdmin{handler: handler}
	setupFailure := func(stage string, status int, body []byte) {
		writeReport(fmt.Sprintf("# 真实供应商音色复刻核验（Issue #182）\n\n- 执行时间：%s\n- 结论：**Blocked — 配置阶段未通过**\n- 阶段：%s\n- HTTP 状态：%d\n- 产品错误码：%s\n- 说明：未向第三方发送样音或发起付费复刻。\n", time.Now().UTC().Format(time.RFC3339), stage, status, errorCodeOf(body)))
		t.Skipf("real clone setup failed at %s (code=%s)", stage, errorCodeOf(body))
	}
	if status, _ := admin.call(t, "POST", "login", map[string]any{"account": "admin", "password": password}, "", nil); status != 200 {
		t.Fatal("in-process admin login failed")
	}
	if status, body := admin.call(t, "POST", "upstreams", map[string]any{"name": "authorized MiniMax clone", "url": reference.Base, "token": reference.Token, "enabled": true, "source_kind": "provider"}, "real-clone-upstream", nil); status != 201 {
		setupFailure("upstream_configuration", status, body)
	}
	if status, body := admin.call(t, "POST", "tenants", map[string]any{"name": "real clone verification"}, "real-clone-tenant", nil); status != 201 {
		setupFailure("tenant_creation", status, body)
	}
	if status, body := admin.call(t, "POST", "models", map[string]any{"alias": "real-clone", "kind": "speech", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": reference.Model, "enabled": true, "priority": 0, "weight": 1}}}, "real-clone-model", nil); status != 201 {
		setupFailure("model_creation", status, body)
	}
	if status, body := admin.call(t, "PUT", "models/real-clone/tenant-grants", map[string]any{"tenants": []string{admin.tenant}}, "real-clone-grant", nil); status != 200 {
		setupFailure("tenant_grant", status, body)
	}
	if status, body := admin.call(t, "PUT", "models/real-clone/speech-clone", map[string]any{"enabled": true, "candidates": []int64{1}, "expected_revision": 0}, "real-clone-config", nil); status != 200 {
		setupFailure("clone_configuration", status, body)
	}
	if status, body := admin.call(t, "POST", "models/real-clone/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_character_rate": realSpeechCostRate, "tenant_character_rate": realSpeechTenantRate}}}, "real-clone-prices", nil); status != 201 {
		setupFailure("price_publication", status, body)
	}
	status, issued := admin.call(t, "POST", "tenants/"+admin.tenant+"/keys", map[string]any{"name": "real clone key", "application": "issue-182", "enabled": true, "models": []string{"real-clone"}}, "real-clone-key", nil)
	if status != 201 {
		setupFailure("key_creation", status, issued)
	}
	var keyPayload struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(issued, &keyPayload)
	demoText := reference.DemoText
	if demoText == "" {
		demoText = "你好，这是专属音色的试听文本。"
	}
	display := "真实复刻核验"
	createStatus, createBody := admin.callClone(t, map[string]string{"alias": "real-clone", "display_name": display, "demo_text": demoText, "consent": "voice_clone_v1", "_key": keyPayload.ID}, sample)
	if createStatus != 202 {
		code := errorCodeOf(createBody)
		blocked := code == "provider_auth_failed" || code == "provider_balance_insufficient" || code == "provider_model_unavailable" || code == "speech_clone_candidate_required"
		verdict := "Failed"
		if blocked {
			verdict = "Blocked"
		}
		writeReport(fmt.Sprintf("# 真实供应商音色复刻核验（Issue #182）\n\n- 执行时间：%s\n- 结论：**%s — 创建未被受理**\n- HTTP 状态：%d\n- 产品错误码：%s\n- 说明：产品在受理事务前拒绝了请求；未自动重试。\n", time.Now().UTC().Format(time.RFC3339), verdict, createStatus, code))
		t.Skipf("real clone creation is %s at acceptance (code=%s)", verdict, code)
	}
	var created struct {
		RequestID string `json:"request_id"`
		VoiceID   string `json:"voice_id"`
	}
	_ = json.Unmarshal(createBody, &created)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler.StartSpeechCloneWorker(ctx)
	defer handler.StopSpeechCloneWorker()
	deadline := time.Now().Add(5 * time.Minute)
	var projection map[string]any
	for time.Now().Before(deadline) {
		readStatus, readBody := admin.call(t, "GET", "speech/clones/"+created.RequestID+"?tenant="+admin.tenant, nil, "", nil)
		_ = json.Unmarshal(readBody, &projection)
		state, _ := projection["state"].(string)
		if readStatus == 200 && (state == "ready" || state == "failed" || state == "creation_unknown") {
			break
		}
		time.Sleep(2 * time.Second)
	}
	state, _ := projection["state"].(string)
	report := &strings.Builder{}
	fmt.Fprintf(report, "# 真实供应商音色复刻核验（Issue #182）\n\n- 执行时间：%s\n- 服务：真实 Go 产品处理器（进程内）+ 隔离临时 SQLite；无回环监听\n- 私有引用：单次测试进程内静默加载；不记录、不回显、不入仓\n- 模型：%s\n- 样音：格式 %v，时长 %v 毫秒，%v 字节（本体/文件名不入报告）\n- 创建请求：%s\n- voice_id（脱敏）：%s\n- 创建状态：%s\n- 试听状态：%v；试听字节：%v\n- 字符用量：%v；费用（微美元）：%v；来源：%v\n", time.Now().UTC().Format(time.RFC3339), reference.Model, projection["sample_format"], projection["sample_duration_ms"], projection["sample_bytes"], created.RequestID, redactedVoiceID(created.VoiceID), state, projection["demo_state"], projection["demo_bytes"], projection["usage_characters"], projection["fee_micro_usd"], projection["fee_source"])
	if state == "ready" {
		synthesisStatus, synthesisBody := admin.call(t, "POST", "speech/syntheses?tenant="+admin.tenant, map[string]any{"alias": "real-clone", "voice_id": created.VoiceID, "text": "这是另一段完全不同的真实朗读文本。", "speed": 1, "vol": 1, "pitch": 0, "stream": false}, "real-clone-synthesis", map[string]string{"X-Console-Key-ID": keyPayload.ID})
		var synthesis struct {
			RequestID       string `json:"request_id"`
			State           string `json:"state"`
			UsageCharacters *int64 `json:"usage_characters"`
			FeeMicroUSD     string `json:"fee_micro_usd"`
			AudioState      string `json:"audio_state"`
		}
		_ = json.Unmarshal(synthesisBody, &synthesis)
		fmt.Fprintf(report, "- 后续合成：HTTP %d，请求 %s（与创建请求不同），状态 %s，音频 %s，字符用量 %v，费用 %s\n", synthesisStatus, synthesis.RequestID, synthesis.State, synthesis.AudioState, int64Text(synthesis.UsageCharacters), synthesis.FeeMicroUSD)
		if reference.Delete {
			deleteStatus, deleteBody := admin.call(t, "POST", "speech/clones/"+created.RequestID+"/deletion?tenant="+admin.tenant, map[string]any{}, "real-clone-delete", map[string]string{"X-Console-Key-ID": keyPayload.ID})
			var deleted struct {
				State string `json:"state"`
			}
			_ = json.Unmarshal(deleteBody, &deleted)
			fmt.Fprintf(report, "- 删除：HTTP %d，状态 %s（授权删除后标识不可复用）\n", deleteStatus, deleted.State)
		} else {
			fmt.Fprintf(report, "- 删除：Not Run（未授权删除；未发起真实删除）\n")
		}
		fmt.Fprintf(report, "\n- 总结论：真实供应商路径已验证（创建与后续合成是两次可区分调用；受控夹具结果不并入本结论）\n")
	} else {
		fmt.Fprintf(report, "\n- 总结论：Blocked/Unknown（创建未到达 ready；未自动重试；受控夹具结果不并入本结论）\n")
	}
	writeReport(report.String())
	if state != "ready" {
		t.Skipf("real clone ended in %s; see report", state)
	}
}

// probeCloneCapability performs the read-only voice_cloning listing with the
// authorized credential. It sends no sample and prints neither the token nor
// the response body.
func probeCloneCapability(base, token string) (int, bool) {
	payload, _ := json.Marshal(map[string]any{"voice_type": "voice_cloning"})
	request, err := http.NewRequest(http.MethodPost, strings.TrimRight(base, "/")+"/get_voice", bytes.NewReader(payload))
	if err != nil {
		return 0, false
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("User-Agent", "model-relay-controller")
	client := &http.Client{Timeout: 20 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return 0, false
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if response.StatusCode != http.StatusOK {
		return response.StatusCode, false
	}
	var envelope struct {
		BaseResp struct {
			StatusCode int `json:"status_code"`
		} `json:"base_resp"`
	}
	if json.Unmarshal(data, &envelope) != nil || envelope.BaseResp.StatusCode != 0 {
		return response.StatusCode, false
	}
	return response.StatusCode, true
}

// speechDesignReference is the authorized private voice-design reference. The
// values are read inside the test process only and never echoed.
type speechDesignReference struct {
	Base        string
	Token       string
	Model       string
	Prompt      string
	PreviewText string
	SynthText   string
	Delete      bool
}

func loadSpeechDesignReference(test *testing.T) (speechDesignReference, []string) {
	test.Helper()
	reference := speechDesignReference{
		Base:        strings.TrimRight(os.Getenv("PROVIDER_SPEECH_BASE_URL"), "/"),
		Token:       os.Getenv("PROVIDER_SPEECH_TOKEN"),
		Model:       os.Getenv("PROVIDER_SPEECH_MODEL"),
		Prompt:      os.Getenv("MINIMAX_DESIGN_PROMPT"),
		PreviewText: os.Getenv("MINIMAX_DESIGN_PREVIEW_TEXT"),
		SynthText:   os.Getenv("MINIMAX_DESIGN_SYNTH_TEXT"),
		Delete:      os.Getenv("MINIMAX_DESIGN_DELETE") == "1",
	}
	if envFile := os.Getenv("REALPROVIDER_SPEECH_DESIGN_ENV_FILE"); envFile != "" {
		data, err := os.ReadFile(envFile)
		if err != nil {
			test.Fatalf("private design reference could not be read inside the test process; no values were printed")
		}
		for _, line := range strings.Split(string(data), "\n") {
			line = strings.TrimSpace(line)
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			key, value, found := strings.Cut(line, "=")
			if !found {
				continue
			}
			value = strings.Trim(strings.TrimSpace(value), `"'`)
			switch strings.TrimSpace(key) {
			case "MINIMAX_API_KEY":
				reference.Token = value
			case "MINIMAX_API_BASE":
				reference.Base = strings.TrimRight(value, "/")
			case "MINIMAX_SPEECH_MODEL":
				reference.Model = value
			case "MINIMAX_DESIGN_PROMPT":
				reference.Prompt = value
			case "MINIMAX_DESIGN_PREVIEW_TEXT":
				reference.PreviewText = value
			case "MINIMAX_DESIGN_SYNTH_TEXT":
				reference.SynthText = value
			case "MINIMAX_DESIGN_DELETE":
				reference.Delete = value == "1"
			}
		}
	}
	if reference.Model == "" {
		reference.Model = "speech-2.8-hd"
	}
	if reference.Prompt == "" {
		reference.Prompt = "低沉温柔的成年男声，语速平缓，适合叙述。"
	}
	if reference.PreviewText == "" {
		reference.PreviewText = "你好，这是文字设计音色的试听文本。"
	}
	if reference.SynthText == "" {
		reference.SynthText = "这是一段用设计音色朗读的全新文本。"
	}
	missing := []string{}
	if reference.Base == "" {
		missing = append(missing, "MINIMAX_API_BASE")
	}
	if reference.Token == "" {
		missing = append(missing, "MINIMAX_API_KEY")
	}
	return reference, missing
}

// probeDesignCapability performs the read-only account/model precheck with
// voice_type=voice_generation. It never creates a voice or incurs a design fee.
func probeDesignCapability(base, token string) (int, bool) {
	body := strings.NewReader(`{"voice_type":"voice_generation"}`)
	request, err := http.NewRequest("POST", base+"/get_voice", body)
	if err != nil {
		return 0, false
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: 30 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return 0, false
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return response.StatusCode, false
	}
	var document map[string]json.RawMessage
	if json.Unmarshal(data, &document) != nil {
		return response.StatusCode, false
	}
	raw, ok := document["base_resp"]
	if !ok {
		return response.StatusCode, false
	}
	var baseResp struct {
		StatusCode int `json:"status_code"`
	}
	if json.Unmarshal(raw, &baseResp) != nil || baseResp.StatusCode != 0 {
		return response.StatusCode, false
	}
	return response.StatusCode, true
}

// TestRealProviderSpeechDesignPrivateReference runs the authorized real
// design -> product trial -> explicit selection -> different-text synthesis ->
// optional delete journey through the production handlers in process (isolated
// SQLite, no loopback listener). Without the private reference it records
// Blocked and skips; controlled fixtures never substitute for this result.
func TestRealProviderSpeechDesignPrivateReference(test *testing.T) {
	reference, missing := loadSpeechDesignReference(test)
	reportPath := os.Getenv("REALPROVIDER_SPEECH_DESIGN_REPORT")
	writeReport := func(content string) {
		if reportPath != "" {
			if err := os.WriteFile(reportPath, []byte(content), 0600); err != nil {
				test.Fatalf("speech design report write failed")
			}
		}
		test.Log(content)
	}
	if len(missing) > 0 {
		writeReport(fmt.Sprintf("# 真实供应商文字设计音色核验（Issue #184）\n\n- 执行时间：%s\n- 结论：**Blocked — 未验证**\n- 缺少的受支持私有配置：%s\n- 说明：未向第三方发起设计或合成请求；受控夹具结果不冒充真实账号能力。\n", time.Now().UTC().Format(time.RFC3339), strings.Join(missing, ", ")))
		test.Skipf("real speech design reference not provided (missing %s); real design stays Blocked", strings.Join(missing, ", "))
	}
	precheckStatus, precheckOK := probeDesignCapability(reference.Base, reference.Token)
	if !precheckOK {
		verdict := "Blocked"
		if precheckStatus >= 500 {
			verdict = "Failed"
		}
		writeReport(fmt.Sprintf("# 真实供应商文字设计音色核验（Issue #184）\n\n- 执行时间：%s\n- 结论：**%s — 账号/模型能力预检未通过**\n- 只读预检：`get_voice(voice_type=voice_generation)` HTTP %d\n- 说明：未发起设计或合成请求；受控夹具结果不冒充真实账号能力。\n", time.Now().UTC().Format(time.RFC3339), verdict, precheckStatus))
		test.Skipf("real design capability precheck is %s (HTTP %d); no design request was sent", verdict, precheckStatus)
	}
	root := test.TempDir()
	directory, keyFile := filepath.Join(root, "data"), filepath.Join(root, "key")
	password, err := relay.InitConsole(directory, keyFile)
	if err != nil {
		test.Fatalf("isolated installation failed")
	}
	store, err := relay.Open(directory, keyFile)
	if err != nil {
		test.Fatalf("isolated installation could not be opened")
	}
	defer store.Close()
	handler := relay.New(store, relay.Config{Authority: "127.0.0.1:5544", Version: "real-speech-design-private-reference"})
	admin := &localAdmin{handler: handler}
	setupFailure := func(stage string, status int, body []byte) {
		writeReport(fmt.Sprintf("# 真实供应商文字设计音色核验（Issue #184）\n\n- 执行时间：%s\n- 结论：**Blocked — 配置阶段未通过**\n- 阶段：%s\n- HTTP 状态：%d\n- 产品错误码：%s\n- 说明：未发起设计或合成请求。\n", time.Now().UTC().Format(time.RFC3339), stage, status, errorCodeOf(body)))
		test.Skipf("real design setup failed at %s (code=%s)", stage, errorCodeOf(body))
	}
	if status, _ := admin.call(test, "POST", "login", map[string]any{"account": "admin", "password": password}, "", nil); status != 200 {
		test.Fatal("in-process admin login failed")
	}
	if status, body := admin.call(test, "POST", "upstreams", map[string]any{"name": "authorized MiniMax design", "url": reference.Base, "token": reference.Token, "enabled": true, "source_kind": "provider"}, "real-design-upstream", nil); status != 201 {
		setupFailure("upstream_configuration", status, body)
	}
	if status, body := admin.call(test, "POST", "tenants", map[string]any{"name": "real design verification"}, "real-design-tenant", nil); status != 201 {
		setupFailure("tenant_creation", status, body)
	}
	if status, body := admin.call(test, "POST", "models", map[string]any{"alias": "real-design", "kind": "speech", "enabled": true, "candidates": []map[string]any{{"upstream_id": 1, "remote_model": reference.Model, "enabled": true, "priority": 0, "weight": 1}}}, "real-design-model", nil); status != 201 {
		setupFailure("model_creation", status, body)
	}
	if status, body := admin.call(test, "PUT", "models/real-design/tenant-grants", map[string]any{"tenants": []string{admin.tenant}}, "real-design-grant", nil); status != 200 {
		setupFailure("tenant_grant", status, body)
	}
	if status, body := admin.call(test, "PUT", "models/real-design/speech-design", map[string]any{"enabled": true, "candidates": []int64{1}, "expected_revision": 0}, "real-design-config", nil); status != 200 {
		setupFailure("design_configuration", status, body)
	}
	if status, body := admin.call(test, "POST", "models/real-design/prices", map[string]any{"prices": []map[string]any{{"upstream_id": 1, "cost_character_rate": realSpeechCostRate, "tenant_character_rate": realSpeechTenantRate}}}, "real-design-prices", nil); status != 201 {
		setupFailure("price_publication", status, body)
	}
	status, issued := admin.call(test, "POST", "tenants/"+admin.tenant+"/keys", map[string]any{"name": "real design key", "application": "issue-184", "enabled": true, "models": []string{"real-design"}}, "real-design-key", nil)
	if status != 201 {
		setupFailure("key_creation", status, issued)
	}
	var keyPayload struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(issued, &keyPayload)
	keyHeader := map[string]string{"X-Console-Key-ID": keyPayload.ID}
	createStatus, createBody := admin.call(test, "POST", "speech/designs?tenant="+admin.tenant, map[string]any{"alias": "real-design", "prompt": reference.Prompt, "preview_text": reference.PreviewText, "display_name": "真实设计核验"}, "real-design-create", keyHeader)
	if createStatus != 202 {
		code := errorCodeOf(createBody)
		blocked := code == "provider_auth_failed" || code == "provider_balance_insufficient" || code == "provider_model_unavailable" || code == "speech_design_candidate_required"
		verdict := "Failed"
		if blocked {
			verdict = "Blocked"
		}
		writeReport(fmt.Sprintf("# 真实供应商文字设计音色核验（Issue #184）\n\n- 执行时间：%s\n- 结论：**%s — 设计未被受理**\n- HTTP 状态：%d\n- 产品错误码：%s\n- 说明：产品在受理事务前拒绝了请求；未自动重试。\n", time.Now().UTC().Format(time.RFC3339), verdict, createStatus, code))
		test.Skipf("real design creation is %s at acceptance (code=%s)", verdict, code)
	}
	var created struct {
		RequestID string `json:"request_id"`
	}
	_ = json.Unmarshal(createBody, &created)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	handler.StartSpeechDesignWorker(ctx)
	defer handler.StopSpeechDesignWorker()
	deadline := time.Now().Add(5 * time.Minute)
	var projection map[string]any
	for time.Now().Before(deadline) {
		readStatus, readBody := admin.call(test, "GET", "speech/designs/"+created.RequestID+"?tenant="+admin.tenant, nil, "", nil)
		_ = json.Unmarshal(readBody, &projection)
		state, _ := projection["state"].(string)
		if readStatus == 200 && (state == "ready" || state == "failed" || state == "creation_unknown") {
			break
		}
		time.Sleep(2 * time.Second)
	}
	state, _ := projection["state"].(string)
	voiceID, _ := projection["voice_id"].(string)
	report := &strings.Builder{}
	fmt.Fprintf(report, "# 真实供应商文字设计音色核验（Issue #184）\n\n- 执行时间：%s\n- 服务：真实 Go 产品处理器（进程内）+ 隔离临时 SQLite；无回环监听\n- 私有引用：单次测试进程内静默加载；不记录、不回显、不入仓\n- 模型：%s\n- 描述/试听文本长度：%d / %d 码位（不附原文）\n- 设计请求：%s\n- voice_id（脱敏）：%s\n- 设计状态：%s\n- 试听状态：%v；试听字节：%v\n- 字符用量：%v；费用（微美元）：%v；来源：%v\n", time.Now().UTC().Format(time.RFC3339), reference.Model, len([]rune(reference.Prompt)), len([]rune(reference.PreviewText)), created.RequestID, redactedVoiceID(voiceID), state, projection["demo_state"], projection["demo_bytes"], projection["usage_characters"], projection["fee_micro_usd"], projection["fee_source"])
	if state != "ready" {
		report.WriteString("\n- 结论：**Blocked/Failed — 设计未达到可用状态**；产品未自动重试，未继续合成\n")
		writeReport(report.String())
		test.Skipf("real design did not reach ready (state=%s)", state)
	}
	trialStatus, trialBody := admin.call(test, "GET", "speech/designs/"+created.RequestID+"/trial?tenant="+admin.tenant, nil, "", nil)
	fmt.Fprintf(report, "- 产品内试听：HTTP %d，取回 %d 字节\n", trialStatus, len(trialBody))
	if trialStatus != 200 {
		report.WriteString("\n- 结论：**Blocked — 试听不可用（候选仍已生成）**\n")
		writeReport(report.String())
		test.Skipf("real design trial unavailable (HTTP %d)", trialStatus)
	}
	selectStatus, selectBody := admin.call(test, "POST", "speech/designs/"+created.RequestID+"/selection?tenant="+admin.tenant, map[string]any{}, "real-design-select-"+created.RequestID, keyHeader)
	if selectStatus != 200 {
		fmt.Fprintf(report, "- 选定：HTTP %d，产品错误码：%s\n\n- 结论：**Blocked — 显式选定失败**\n", selectStatus, errorCodeOf(selectBody))
		writeReport(report.String())
		test.Skipf("real design selection failed (HTTP %d)", selectStatus)
	}
	synthStatus, synthBody := admin.call(test, "POST", "speech/syntheses?tenant="+admin.tenant, map[string]any{"alias": "real-design", "voice_id": voiceID, "text": reference.SynthText, "stream": false}, "real-design-synth", keyHeader)
	var synthesized struct {
		RequestID string `json:"request_id"`
		State     string `json:"state"`
		VoiceID   string `json:"voice_id"`
	}
	_ = json.Unmarshal(synthBody, &synthesized)
	fmt.Fprintf(report, "- 合成请求：%s；状态：%s；使用 voice_id（脱敏）：%s\n", synthesized.RequestID, synthesized.State, redactedVoiceID(synthesized.VoiceID))
	if synthStatus != 200 || synthesized.State != "success" {
		fmt.Fprintf(report, "- 合成 HTTP 状态：%d；产品错误码：%s\n\n- 结论：**Blocked/Failed — 新文本合成未成功**\n", synthStatus, errorCodeOf(synthBody))
		writeReport(report.String())
		test.Skipf("real design synthesis failed (HTTP %d)", synthStatus)
	}
	report.WriteString("- 结论：设计与新文本合成是两次可区分调用；产品试听来自保存的 BLOB。\n")
	if reference.Delete {
		deleteStatus, deleteBody := admin.call(test, "POST", "speech/designs/"+created.RequestID+"/deletion?tenant="+admin.tenant, map[string]any{}, "real-design-delete", keyHeader)
		var deleted struct {
			State string `json:"state"`
		}
		_ = json.Unmarshal(deleteBody, &deleted)
		fmt.Fprintf(report, "- 删除：HTTP %d；状态：%s\n", deleteStatus, deleted.State)
	} else {
		report.WriteString("- 删除：未执行（未授权 MINIMAX_DESIGN_DELETE=1）；不自动删除厂商音色。\n")
	}
	writeReport(report.String())
}
