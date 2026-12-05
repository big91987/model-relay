# 开发沙箱限制（非产品失败）

研发执行环境禁止本机 loopback 端口绑定，以下入口在本机无法完成，需由宿主固定回归执行：

- `go run ./tests/browser -quick -console-width=390`：`console journey requires make build`（首次未先构建），构建后报 `console controlled upstream listener unavailable: listen tcp 127.0.0.1:0: bind: operation not permitted`。
- `go test ./tests/browser` 整包：`TestContinuousUpstreamRelayHTTP` 触发 `httptest: failed to listen on a port: listen tcp6 [::1]:0: bind: operation not permitted` 后 panic；与本次改动无关的既有 HTTP 用例。
- `make verify-change` / `make verify`：包含上述本机监听和完整浏览器旅程，留待宿主固定回归与独立 QA。

可用的替代证据：经平台项目浏览器工具（宿主运行）完成 390/1280/1440 真实 Go 服务控制台旅程；定向非监听用例（契约、幂等、组件、lint）在本机通过。
