// Package main contains the real-provider verification helper for the
// embeddings entry (run 15455cba439f46c63c8806c22164a21a, AC-4).
//
// The helper stays inert until an operator injects all three authorized
// private configuration references through the environment:
//
//	PROVIDER_BASE_URL          HTTPS base URL of the real provider, e.g. https://api.example/v1
//	PROVIDER_TOKEN             API token for that provider (never committed)
//	PROVIDER_EMBEDDING_MODEL   the provider's actual remote model name for embedding-3
//
// Optional:
//
//	REALPROVIDER_REPORT        absolute output path for the markdown report
//
// With references present it builds the real binary, initializes an isolated
// temporary installation, serves it on a loopback ephemeral port, configures
// upstream/model(kind=embeddings)/tenant/key through the standard admin API,
// and calls POST /v1/embeddings (single and batch) from the server side. The
// report summarizes the actual provider responses (model, dimensions, usage,
// latency) with credentials and full vectors redacted. Without references the
// test skips; controlled-HTTP evidence never substitutes for this run.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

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
	defer func() {
		serve.Process.Kill()
		serve.Wait()
	}()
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
