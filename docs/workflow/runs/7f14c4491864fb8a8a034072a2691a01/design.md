# 设计方案：单候选 SSE 中断后的冷却与可执行重试契约（Issue #190）

- 状态：Ready for Development
- Run：`7f14c4491864fb8a8a034072a2691a01`；节点 design；执行 4；日期 2026-12-05
- 基线：`1a7dce999829f6f65160acab1fd07d1e927a753e`（main，已含 #193；本单不涉及）
- 需求输入：[requirements.md](requirements.md)（AC-1～AC-5、C1～C6、R1～R5）
- 架构检查：`architecture.json` 与当前代码一致，本设计不改变包边界；`python3 -I .harness/archcheck/inspect_project.py` 在基线上返回 `status=conformant`。Go 改动留在 `relay` 包内，前端改动留在 `console-shared`，无新模块。

本文只定义本轮增量与实现接缝，直接引用需求 AC，不重写业务规则。实际用例编写、执行与 `implementation.md` 证据由研发完成；固定回归由自动化回归节点运行 `make verify-change`，独立 QA 核对实际覆盖。

## 1. 结论与影响面

**结论：保留现有 30 秒冷却（可配置），只补齐冷却窗口内的可执行重试信息。** 冷却状态已经在 `server.health[*].Cooldown` 中维护、路由决策已经落盘 `reason=cooling` 与 `cooldown_until`；本轮不新增存储、表、后台任务或第二套状态，只把这些既有状态里的“最早可恢复时间”带到生成入口的拒绝响应上。

| 项目 | 结论 |
|---|---|
| 数据模型 / schema | 不变；复用 `server.health`、`request_route_decisions.cooldown_until` |
| 管理 API | 不变；不由管理接口暴露倒计时，管理台不新增轮询或自动重试 |
| 生成入口 | `/v1/chat/completions` 普通与 SSE 的 Bearer 入口和 Playground 入口都经 `serveGeneration → routedGenerate`，一处改动同时覆盖 |
| 冷却语义 | 时长、触发条件（提交后暂态中断 / 上游超时）、被动恢复、多候选切换规则都不变 |
| 包边界 | 不变：`internal/relay/*.go` 仍属 `relay`；`web/src/shared/error-codes.ts` 仍属 `console-shared` |
| `architecture.json` | 不改 |
| 文档 | `README.md` 冷却与并发限额两段按 §4.4 同步 |

改动只影响“没有任何可路由候选、且至少一个候选仅因冷却不可用”的拒绝路径；健康次候选、正常流、协议错误、客户端取消、永久不可用、并发限额 429 都保持既有行为。

## 2. 改动位置

| 文件 | 改动 |
|---|---|
| `internal/relay/routing.go` | `beginAttempt` 增加第 4 个返回值 `*time.Time`：本轮筛选中“仅因冷却不可用、且冷却到期后会重新可路由”的候选里最早的 `Cooldown` 截止时间；无此候选返回 `nil`。新增 `cooldownRetryAfter(now, until time.Time) int` 计算 `Retry-After` 秒数。其余筛选、落盘、权重轮转不变。 |
| `internal/relay/routed_proxy.go` | `routedGenerate` 接住第 4 个返回值；在 `candidate == nil && len(tried) == 0` 时按 §3.2 返回 `503 upstream_cooling` + `Retry-After`，否则维持 `upstream_unavailable`。`respond` 在把结果改写为 `504 request_timeout` 或 `storage_unavailable` 时删除已设置的 `Retry-After`。 |
| `web/src/shared/error-codes.ts` | `upstream_unavailable` 附近登记 `"upstream_cooling": "上游服务暂时冷却，请稍后重试（见 Retry-After）"`。不改界面交互。 |
| `README.md` | 第 118 行路由/冷却段落追加冷却拒绝契约；第 131 行把“不返回 `Retry-After`”限定为并发限额场景。见 §4.4。 |
| `internal/relay/stream_cooldown_regression_test.go`（新） | AC-1～AC-5 的回归，放入既有 `go-relay` 组；至少一条走真实 HTTP 上游中断已开始的 SSE。 |

不改动：`server.go` 的冷却默认值、`routing.go` 的冷却触发与 `observe` 规则、`RouteDecision` 字段、管理 API、Playground 前端、`tests/change-rules.json`、`architecture.json`。

`beginAttempt` 只有 `routedGenerate` 一个生产调用方。新增第 4 个返回值时保持错误码仍在第 3 位：`tests/errorcodes/main.go` 的 `returnCodeIndex["beginAttempt"] = 2` 无需改动；`respond` 的 `"upstream_cooling"` 字面量会被同一门禁自动收集，因此字典登记是硬性门禁，不是可选文案。

## 3. 关键行为设计

### 3.1 从路由冷却状态得到最早恢复时间

在 `beginAttempt` 现有的候选筛选循环里，候选进入 `decision.Reason = "cooling"` 分支时（该分支之前的模型启用、配置版本、上游/候选启用、凭据检查都已通过，因此冷却结束后它确实会重新参与路由），维护：

```go
// 仅在该候选已通过全部非冷却排除条件时更新。
if earliest == nil || health.Cooldown.Before(*earliest) {
    copy := health.Cooldown
    earliest = &copy
}
```

返回值约定：`(*Candidate, *Attempt, string, *time.Time)`；所有早退错误分支第 4 位返回 `nil`。不读新表、不新增字段、不加锁范围外访问 `server.health`（仍在既有 `server.mu` 内）。

语义边界：

- 只统计“仅因冷却不可用”的候选。`disabled_upstream`、`disabled_candidate`、`credential_missing`、`configuration_changed`、`disabled_model` 等候选即使历史上有 `Cooldown` 也不计入——它们冷却到期后也不会恢复，符合 C3。
- 多个冷却候选取最早截止时间；`Retry-After` 只承诺“到该时间后至少一个候选重新参与路由”。
- 该值只在 `len(tried) == 0`（本轮尚未触达任何上游）时使用。已有尝试后耗尽仍返回既有 `502 upstream_attempts_exhausted`。
- 冷却中的候选在 `tried` 之前判定，但 `len(tried) == 0` 排除了“本请求已试过该上游”的情形。

### 3.2 生成入口的拒绝

`routedGenerate` 的 `candidate == nil` 分支改为：

```go
if candidate == nil {
    if len(tried) == 0 {
        if coolingUntil != nil {
            if request.Context().Err() == nil && ctx.Err() == nil {
                writer.Header().Set("Retry-After", strconv.Itoa(cooldownRetryAfter(server.routingNow(), *coolingUntil)))
            }
            respond(503, "rejected", "upstream_cooling")
            return
        }
        respond(503, "rejected", "upstream_unavailable")
    } else {
        respond(502, "upstream_failed", "upstream_attempts_exhausted")
    }
    return
}
```

结果：`record.State = "rejected"`、`error_code = "upstream_cooling"`、没有 `request_attempts` 行（尝试数 0）、`Usage` 为空；响应为既有 `relay_error` 信封，`X-Request-ID` 与 `request_id` 指向这条新记录。未发生上游调用，因此没有 token 用量或费用。冷却拒绝本身不调用 `observe`，所以不会延长冷却（AC-2）。

Playground 入口复用同一 `serveGeneration`，因此自动获得同一响应，不需要单独分支。

### 3.3 `Retry-After` 计算

```go
// 距最早恢复候选的剩余冷却时间，向上取整到整秒；仍处于冷却时至少为 1。
func cooldownRetryAfter(now, until time.Time) int {
    seconds := int(math.Ceil(until.Sub(now).Seconds()))
    if seconds < 1 {
        seconds = 1
    }
    return seconds
}
```

- 用 `server.routingNow()` 读取时间，测试可通过 `server.latencyClock` 受控（与既有 `TestRoutingPassiveCooldown` 一致）。
- 冷却截止时间固定，后续窗口内请求的剩余秒数只会持平或减少，不会增加（AC-2）。
- 若在筛选与写响应之间候选恰好到期，`until.Sub(now)` 可能 ≤0，按契约下限返回 `1`；这条请求仍是“筛选时处于冷却”的拒绝，`Retry-After` 只承诺“该时间后候选重新参与路由”，不承诺上游一定成功（C2）。
- 并发 `observe` 可能把同一候选的冷却推后，本响应返回的是筛选时的快照值；客户端重试可能再次得到新的 `upstream_cooling` 与新的剩余时间，这是允许的承诺边界，不构成重放或自动重试。

### 3.4 响应规范化与失败处理

冷却拒绝必须只出现在最终结果为 `503 upstream_cooling` 时：

| 情形 | 结果 |
|---|---|
| 筛选到写响应之间请求整体超时（`ctx.Err() != nil`） | 既有 `504 request_timeout`，删除 `Retry-After` |
| 写拒绝记录失败（`finish` 返回 false） | 既有 `503 storage_unavailable` + degraded，删除 `Retry-After` |
| 客户端取消（`request.Context().Err() != nil`） | 既有取消语义，不写 503 冷却承诺 |
| 正常冷却拒绝 | `503 upstream_cooling` + `Retry-After`，`rejected` 记录 |

实现上：`Retry-After` 在调用 `respond` 之前设置；`respond` 在 `ctx.Err()` 改写为 504、以及 `!finish(...)` 改写为 `storage_unavailable` 的两个分支执行 `writer.Header().Del("Retry-After")`，保证头与最终状态码/错误码一致。客户端取消分支本就不写响应体，不需要额外处理。

### 3.5 可重试与不可重试的区分矩阵

| 场景 | HTTP / `error.code` | `Retry-After` |
|---|---|---|
| 唯一/全部候选仅因冷却不可用，且冷却到期后可路由 | `503 upstream_cooling` | 有，≥1 的整数秒 |
| 存在健康候选（任意优先级） | 按现有路由成功或既有上游错误 | 冷却路径不出现 |
| 无候选 / 全部禁用 / 缺凭据 / 模型禁用等永久不可用 | `503 upstream_unavailable`（或既有准入码） | 无 |
| 冷却候选与永久不可用候选并存，冷却到期后至少一个可路由 | `503 upstream_cooling` | 有，取最早冷却候选 |
| 协议错误（畸形/超长/非法帧） | 既有 `stream_interrupted + upstream_protocol_error`，不冷却 | 后续请求不因冷却被拒 |
| 客户端取消 | 既有 `canceled`，不冷却 | 无 |
| 正常完整 SSE | 成功 | 无 |
| 并发限额 429 | 既有 `key/tenant_concurrency_exceeded` | 仍无（本单不改变） |

注意：schema 3+ 的准入事务在 `routedGenerate` 之前运行；价格缺失等准入失败仍返回既有 `price_not_ready` 等码，不属于冷却契约。冷却契约只覆盖“通过准入、进入路由筛选后无候选可用”的路径。

### 3.6 错误码字典与门禁

`web/src/shared/error-codes.ts` 在 `"upstream_unavailable"` 旁登记 `upstream_cooling` 中文说明，避免管理台显示“未知错误”。`tests/errorcodes` 从 `respond(status, state, code)` 收集该字面量并与字典比对，未登记会使 `make verify-change` 失败。

## 4. 文档契约（README）

### 4.1 冷却段落（第 118 行同一自然段）

在“暂时失败冷却 30 秒后被动恢复。”之后追加：

> 冷却期间若不存在其他可路由候选（单候选或全部候选冷却），新的生成请求在触达上游前返回 `503`、`error.code=upstream_cooling` 与 `Retry-After`；`Retry-After` 为整数秒，取最早恢复候选的剩余冷却时间向上取整且至少为 1。冷却到期后候选被动恢复，无需人工清除。已开始的流不回放、不自动重试，客户端重试必须是一条新的请求。

### 4.2 并发限额段落（第 131 行）

把“网关不排队、不自动重试，也不返回 `Retry-After`，客户端应自行退避后重试。”限定为：

> 并发限额拒绝不排队、不自动重试，也不返回 `Retry-After`（名额释放时间不可承诺），客户端应自行退避后重试。该“不返回 `Retry-After`”仅适用于并发限额；上游冷却拒绝按上一节返回 `Retry-After`。

## 5. 影响面

- **共享组件**：`beginAttempt` 是公开路由与 Playground 共用的唯一筛选入口；`respond` 是 `routedGenerate` 的统一响应收口。改动保持这两个接缝，不复制冷却逻辑到入口层。
- **接口契约**：只新增一个机器可读错误码和一个标准响应头；请求体、成功响应、SSE 帧格式、`[DONE]` 落盘顺序、计量和记录字段都不变。
- **用户旅程**：公网 Bearer 流式调用、Playground 调用、管理台请求详情/错误码展示共用同一记录与字典；管理台不新增倒计时按钮或自动重试。
- **架构约束**：`relay` 模块 `allow=[]`，改动不引入跨包依赖；前端只改 `console-shared`。`architecture.json` 无需更新。
- **相邻行为保留**：多候选优先级/权重/最多 3 个不同上游、提交前切换白名单、提交后停止切换、协议错误与取消不冷却、429 并发拒绝不带 `Retry-After`。

## 6. 验证设计（用例与执行归研发）

新增用例放 `internal/relay/stream_cooldown_regression_test.go`（既有 `internal/relay/*_test.go` 选择规则 → `go-relay`）。使用隔离临时目录与临时端口；不得访问用户配置或真实供应商。

| 用例 | 覆盖 AC | 关键断言 |
|---|---|---|
| 真实 HTTP 上游发送一个合法 SSE 帧后 `Hijack` + 关闭连接（`SetLinger(0)`，参考 `key_concurrency_test.go` 的 `keyConcurrencyFail`），客户端读到已开始流的中断终态；随即发第二条请求 | AC-1 | 第二条 `503`、`error.code=upstream_cooling`、`Retry-After` 为 ≥1 整数；`X-Request-ID` 与 `request_id` 一致且为新 ID；该记录 `rejected`、尝试数 0、无用量；上游调用计数仍为 1 |
| 冷却窗口内再次请求，并观察无客户端请求时是否有自动重发 | AC-2 | 仍 `503 upstream_cooling`，剩余秒数不增加；上游计数不变；第一条记录保持 `stream_interrupted`/`timeout`，成功上游为空，用量只记录一次 |
| 受控时钟推进到截止前 / 截止后；恢复后上游返回完整 SSE（数据帧 + `[DONE]`） | AC-3 | 截止前仍 `upstream_cooling`；截止后被正常受理、上游恰好一次调用、收到增量与终止、记录成功、新 Request ID、不包含第一条内容；无需重启或手工清除 |
| 无可用候选 / 唯一候选禁用或缺凭据 | AC-4 | `503 upstream_unavailable` 且无 `Retry-After` |
| 两个候选，主候选冷却、次候选健康 | AC-4 | 成功路由到次候选，不返回 `upstream_cooling` |
| 畸形/超长/非法 SSE 帧后紧随合法请求 | AC-4 | 前一请求 `upstream_protocol_error` 且不冷却；后一请求不被 `upstream_cooling` 拒绝 |
| 客户端取消已开始流后紧随合法请求 | AC-4 | 取消不冷却；后一请求不被 `upstream_cooling` 拒绝 |
| 唯一候选返回完整合法 SSE | AC-4 | 成功，不出现冷却拒绝与 `Retry-After` |
| 上述请求的详情与记录 | AC-5 | 每条独立记录；冷却拒绝为 `rejected`；`route decisions` 仍含 `cooling` + `cooldown_until`；`tests/errorcodes` 通过 |

实现建议：

- AC-1～AC-3 用 `newFixture` + 真实 `httptest` 上游（`localServer`）验证真实连接中断；`value.server.Config.Cooldown` 设为秒级或毫秒级，`Retry-After` 的确定性用 `value.server.latencyClock` 受控时钟（与 `TestRoutingPassiveCooldown` 一致）。
- 分类类场景复用 `newConsoleFixture` + `roundTrip` 夹具（与 `sse_terminal_regression_test.go` 一致），但至少保留一条真实 HTTP 中断证据。
- 断言上游实际调用次数（`atomic.Int64` 计数）与记录尝试数/用量，不能只看响应码。
- 既有 `TestRoutingHealthEpochSequenceDisableAndRestart` 断言“全部冷却时 503 且上游访问 0 次”，状态码不变，仍然通过；需确认其不依赖 `upstream_unavailable` 文案。

固定入口：`make verify-change`。预期选测：`internal/relay/routed_proxy.go`、`routing.go`、新增 `*_test.go` → `go-relay` + `browser-console-quick`；`web/src/shared/error-codes.ts` → `node-react-components`（含 `tests/errorcodes`）+ `browser-console-quick`；`README.md` 不单独加组。证据写入本 Run 的 `implementation.md`。

## 7. 明确不做

- 不缩短/取消冷却，不新增自动重试、自动续传、排队或服务端等待。
- 不把 `Retry-After` 做成续传令牌；重试必须新请求、新 Request ID。
- 不改多候选优先级/权重/尝试上限，不改提交后停止切换。
- 不新增管理台倒计时、自动重放按钮或轮询；只登记错误码中文说明。
- 不为永久不可用或并发限额添加 `Retry-After`。
- 不以受控上游冒充真实供应商验证；真实供应商状态仍为 Not Run。

## 8. 风险与边界

| 风险 | 处理 |
|---|---|
| 候选在筛选与写响应之间到期 | 返回下限 1 秒；客户端重试可能再次冷却，契约不承诺成功 |
| 并发 `observe` 推后冷却 | 返回筛选时快照；多次重试可能看到更大剩余时间，仍不重放、不自动调用 |
| schema 3+ 价格/准入失败早于路由 | 保持既有 `price_not_ready` 等码，不套冷却契约；用例避免混淆两者 |
| Playground 入口遗漏 | 复用同一 `serveGeneration`，不新增分支；回归可在共享入口断言 |
| 错误码门禁 | 新增字面量必须与字典同时提交，否则 `make verify-change` 失败 |
