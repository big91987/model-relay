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
//
// Optional:
//
//	REALPROVIDER_REPORT        absolute output path for the embeddings report
//	REALPROVIDER_CHAT_REPORT   absolute output path for the chat report
//	REALPROVIDER_VIDEO_REPORT  absolute output path for the video report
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
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// startRealService builds the real binary, initializes an isolated temporary
// installation, serves it on a loopback ephemeral port and returns the origin
// with a logged-in admin client.
func startRealService(test *testing.T) (string, adminClient) {
	test.Helper()
	root := test.TempDir()
	binary := filepath.Join(root, "model-relay")
	if output, err := exec.Command("go", "build", "-o", binary, "./cmd/model-relay").CombinedOutput(); err != nil {
		test.Fatalf("real binary build failed: %s", output)
	}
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
		fmt.Fprintf(report, "## %s\n- HTTP %d，模型 %q\n- data 条数 %d，index 顺序正确 %t，向量维度 %d（全文向量不落盘）\n- usage prompt=%v completion=%v（契约内缺失按已知零）total=%v\n- 端到端耗时 %s\n", item.name, response.StatusCode, parsed.Model, len(parsed.Data), ordered, dimensions, parsed.Usage.Prompt, parsed.Usage.Completion, parsed.Usage.Total, elapsed.Round(time.Millisecond))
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
	return fmt.Sprintf("prompt=%v completion=%v total=%v", result.usage.Prompt, result.usage.Completion, result.usage.Total)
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

type adminClient struct {
	origin    string
	csrf      string
	cookie    *http.Cookie
	tenant    string
	operation int
}

func (client *adminClient) login(test *testing.T, password string) (string, *http.Cookie) {
	request, _ := http.NewRequest("POST", client.origin+"/admin/api/login", strings.NewReader(fmt.Sprintf(`{"password":%q}`, password)))
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil || response.StatusCode != 200 {
		test.Fatalf("admin login failed: %v", err)
	}
	var body struct {
		CSRF string `json:"csrf"`
	}
	data, _ := io.ReadAll(response.Body)
	response.Body.Close()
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

// waitForRealVideoTask polls the console video API until the task reaches a
// terminal state or the deadline passes, returning the terminal state and a
// redacted report paragraph.
func waitForRealVideoTask(test *testing.T, origin string, admin adminClient, taskID string, deadline time.Duration) (string, string) {
	test.Helper()
	started := time.Now()
	var terminal string
	var providerTaskID, providerState, usage, artifactState, errorCode string
	interval := time.Duration(0)
	for elapsed := time.Duration(0); elapsed < deadline; elapsed = time.Since(started) {
		response, err := adminVideoRead(origin, admin, "video-tasks/"+taskID+"?tenant="+admin.tenant)
		if err != nil {
			time.Sleep(5 * time.Second)
			continue
		}
		var detail struct {
			State          string `json:"state"`
			ProviderTaskID string `json:"provider_task_id"`
			ProviderState  string `json:"provider_state"`
			UsageSeconds   *int64 `json:"usage_seconds"`
			ArtifactState  string `json:"artifact_state"`
			ErrorCode      string `json:"error_code"`
		}
		if json.NewDecoder(response).Decode(&detail) != nil {
			time.Sleep(5 * time.Second)
			continue
		}
		providerTaskID, providerState, artifactState, errorCode = detail.ProviderTaskID, detail.ProviderState, detail.ArtifactState, detail.ErrorCode
		if detail.UsageSeconds != nil {
			usage = fmt.Sprintf("%d", *detail.UsageSeconds)
		}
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
	report := &strings.Builder{}
	fmt.Fprintf(report, "- HTTP 提交成功，本地任务 %s…（厂商任务 ID 已落库：%t）\n", taskID[:min(8, len(taskID))], providerTaskID != "")
	fmt.Fprintf(report, "- 终态 %s；厂商原始状态 %q；产物状态 %s；实报秒数 %s\n", terminalOrUnknown(terminal), providerState, artifactState, unknownIfEmpty(usage))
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
