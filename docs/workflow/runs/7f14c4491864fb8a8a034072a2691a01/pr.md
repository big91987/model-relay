# 【产品修复】单候选 SSE 中断后返回可执行的重试信息，不再无期限等待

流式请求被上游中断后，客户端紧接着重试时此前只能收到笼统的 `503 upstream_unavailable`，无法判断这是暂时冷却还是配置永久不可用、何时可以重试，实测要等约 31 秒（30 秒冷却加请求时延）才恢复。现在冷却窗口内的新请求会在触达上游前返回 `503` + `error.code=upstream_cooling` + 整数秒 `Retry-After`；冷却到期自动恢复，无需人工清除；已开始的流不回放、不自动重试，窗口内拒绝不产生上游调用或费用。

Closes #190

关联 #150（控制台多轮流式 Playground）。本单只补齐冷却拒绝的对外契约，不改变冷却时长、触发条件与多候选路由语义。

## 改了什么

| 文件 | 改动 |
|---|---|
| `internal/relay/routing.go` | `beginAttempt` 额外返回“本轮筛选中仅因冷却不可用、且冷却到期后会重新参与路由的候选里最早的冷却截止时间”；新增 `cooldownRetryAfter`，按剩余时间向上取整到整秒，下限 1。错误码仍在第 3 个返回值，错误码门禁的索引不变。 |
| `internal/relay/routed_proxy.go` | 本轮尚未触达任何上游、且存在可恢复的冷却候选时，返回 `503 upstream_cooling` 并写 `Retry-After`；否则维持既有 `upstream_unavailable`。结果被改写为 `504 request_timeout` 或 `503 storage_unavailable` 时删除 `Retry-After`，保证响应头与最终状态一致。 |
| `web/src/shared/error-codes.ts` | 登记 `upstream_cooling` 的中文说明，管理台不再显示“未知错误”。 |
| `README.md` | 补充冷却窗口内 `503 upstream_cooling` + `Retry-After` 与“不回放、不自动重试”的说明；把“并发限额不返回 `Retry-After`”明确限定为仅并发限额场景。 |
| `internal/relay/stream_cooldown_regression_test.go`（新） | 7 个回归用例，覆盖窗口内拒绝、重复窗口内请求、到期恢复、健康次候选、协议错误、客户端取消、永久不可用与正常流。 |

行为口径：

- **可重试**：唯一候选或全部候选仅因冷却不可用，且冷却到期后至少一个候选会重新参与路由 → `503 upstream_cooling`，`Retry-After=ceil(最早冷却截止时间 - 当前时间)` 且 `≥1`。
- **不可重试**：无候选、全部禁用、缺少凭据、模型禁用等永久不可用 → 仍为 `503 upstream_unavailable`，不带 `Retry-After`。
- **存在健康候选**：按既有优先级/权重正常路由，不出现冷却拒绝。
- **不回放、不重复计费**：已开始的流只对应一次上游调用；冷却拒绝发生在触达上游之前，记录为 `rejected`、尝试数为 0、无用量或费用，也不调用 `observe`，因此不会延长冷却；`Retry-After` 不是续传令牌，重试是一条拥有新 Request ID 的新请求。

## 如何验证

复现步骤（受控 HTTP 上游，仅作测试夹具）：

1. 为某模型只启用一个候选，指向受控 HTTP 上游；上游收到请求后发送至少一个合法 SSE 数据帧，然后在 `[DONE]` 前异常中断连接。
2. 发起一条合法流式请求，确认客户端收到已开始流的中断终态（`stream_interrupted`）。
3. 立即发起第二条合法流式请求：

   ```bash
   curl -i https://<relay-host>/v1/chat/completions \
     -H "Authorization: Bearer $RELAY_KEY" \
     -H "Content-Type: application/json" \
     -d '{"model":"<model>","stream":true,"messages":[{"role":"user","content":"hi"}]}'
   ```

   预期（冷却期内，示例冷却 10 秒）：

   ```http
   HTTP/1.1 503 Service Unavailable
   Content-Type: application/json
   Retry-After: 7
   X-Request-ID: <第二条请求的新 ID>

   {"error":{"message":"Request could not be completed: upstream_cooling","type":"relay_error","code":"upstream_cooling"},"request_id":"<与响应头相同的第二条请求新 ID>"}
   ```

4. 冷却窗口内再次请求：仍为 `503 upstream_cooling`，剩余秒数不增加；受控上游调用计数保持不变。
5. 等待 `Retry-After` 指示的时间后请求：被正常受理，上游恰好收到一次新调用，客户端收到增量与 `[DONE]`，记录为成功且拥有新的 Request ID。

实际执行结果：

| 验证 | 结果 |
|---|---|
| 项目固定入口 `make verify-change`，回执 `20261205T081829Z-421408178` | exit 0，`source_unchanged=true`；选测 `core`、`node-react-components`、`browser-console-quick`、`go-relay`，`GATE_END failed_commands=0` |
| `go test -race -count=1 -v ./internal/relay`（固定入口） | 全包 PASS；新增 7 个顶层冷却用例全部 PASS，其中 2 个走真实 TCP/HTTP 全流程（含中断已提交连接与客户端取消） |
| `browser-console-quick`（固定入口） | 1280 / 1440 / 390 三视口 `result=passed`（受控 HTTP 上游，非真实供应商） |
| 独立 QA 复验（执行 12，同一候选 `a7344eb`） | 5 个进程内冷却用例 `-race` PASS；2 个定向检查 `-race` PASS（`Retry-After` 6→3 递减、正文与头部 request_id 一致、截止恢复、永久不可用优先）；`go run ./tests/errorcodes` exit 0，134 codes；代码审查 0 findings、架构 0 发现 |
| 缺陷 | P0–P3 均为 0；AC-1～AC-5 均 Pass |

证据（同一分支）：

- [独立验收报告](https://github.com/big91987/model-relay/blob/workflow/7f14c4491864fb8a8a034072a2691a01/docs/workflow/runs/7f14c4491864fb8a8a034072a2691a01/qa/execution-12/acceptance-report.md)
- [固定入口回执脱敏摘录](https://github.com/big91987/model-relay/blob/workflow/7f14c4491864fb8a8a034072a2691a01/docs/workflow/runs/7f14c4491864fb8a8a034072a2691a01/qa/execution-12/tests-receipt-excerpt.log)
- [进程内冷却用例日志](https://github.com/big91987/model-relay/blob/workflow/7f14c4491864fb8a8a034072a2691a01/docs/workflow/runs/7f14c4491864fb8a8a034072a2691a01/qa/execution-12/qa12-inprocess.log) · [定向检查日志](https://github.com/big91987/model-relay/blob/workflow/7f14c4491864fb8a8a034072a2691a01/docs/workflow/runs/7f14c4491864fb8a8a034072a2691a01/qa/execution-12/qa12-directed-check.log) · [错误码门禁日志](https://github.com/big91987/model-relay/blob/workflow/7f14c4491864fb8a8a034072a2691a01/docs/workflow/runs/7f14c4491864fb8a8a034072a2691a01/qa/execution-12/errorcodes.log) · [管理台词典检查](https://github.com/big91987/model-relay/blob/workflow/7f14c4491864fb8a8a034072a2691a01/docs/workflow/runs/7f14c4491864fb8a8a034072a2691a01/qa/execution-12/error-code-lookup.log)
- 需求 / 设计 / 实现：[requirements.md](https://github.com/big91987/model-relay/blob/workflow/7f14c4491864fb8a8a034072a2691a01/docs/workflow/runs/7f14c4491864fb8a8a034072a2691a01/requirements.md) · [design.md](https://github.com/big91987/model-relay/blob/workflow/7f14c4491864fb8a8a034072a2691a01/docs/workflow/runs/7f14c4491864fb8a8a034072a2691a01/design.md) · [implementation.md](https://github.com/big91987/model-relay/blob/workflow/7f14c4491864fb8a8a034072a2691a01/docs/workflow/runs/7f14c4491864fb8a8a034072a2691a01/implementation.md)

## 说明与限制

- **无界面视觉变化**：本单只新增错误码中文文案与 HTTP 响应头契约，管理台既有错误码/Request ID 展示与交互不变，因此没有改动前后截图；三视口浏览器套件仅作回归，不是视觉验收。
- **`Retry-After` 是选择时快照**：并发失败观察可能把同一候选的冷却推后，客户端按该值重试仍可能再次收到新的 `upstream_cooling`；契约只承诺“到该时间后至少一个候选重新参与路由”，不承诺上游届时一定成功，也不构成重放或自动重试。
- **并发限额不受影响**：`429 key/tenant_concurrency_exceeded` 仍不返回 `Retry-After`，仍不排队、不自动重试。
- **真实供应商 Not Run**：受控 HTTP/SSE 上游仅作确定性测试夹具，不代表真实供应商联调。
- **QA 会话限制**：独立 QA 沙箱禁止本地端口绑定，2 个真实 TCP 用例未在 QA 会话复跑；以同一候选的宿主固定入口回执（`-race` 下两条均 PASS）加用例源码审阅替代，已在验收报告 §5 明示。
- 提交、推送与 PR 创建由平台处理；本单未执行合并或部署。
