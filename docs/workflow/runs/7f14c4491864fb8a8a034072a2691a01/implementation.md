# 实现说明：单候选 SSE 中断后的冷却与可执行重试（Issue #190）

- Run：`7f14c4491864fb8a8a034072a2691a01`；节点 development；执行 5；日期 2026-12-05
- 设计依据：[design.md](design.md)；需求：[requirements.md](requirements.md)
- 起点：`1a7dce999829f6f65160acab1fd07d1e927a753e`（main）；分支 `workflow/7f14c4491864fb8a8a034072a2691a01`

## 1. 结论

保留现有冷却时长、触发条件与多候选语义，只在“本轮尚未触达任何上游、且存在仅因冷却不可用的可恢复候选”时，把路由筛选快照里的最早恢复时间转换成 `503 upstream_cooling` + `Retry-After`。冷却拒绝在触达上游前发生，不产生尝试行、用量或费用，也不调用 `observe`，因此不会延长冷却；冷却到期由既有被动恢复逻辑处理，无需人工清除。已开始流仍只对应一次上游调用，不重放、不续传。

## 2. 改动文件

| 文件 | 改动 |
|---|---|
| `internal/relay/routing.go` | `beginAttempt` 返回第 4 个值 `*time.Time`（仅统计已通过全部非冷却排除条件、冷却后会重新参与路由的候选里最早的 `Cooldown`）；新增 `cooldownRetryAfter`（向上取整、下限 1）。错误码仍在第 3 位，`tests/errorcodes` 的 `returnCodeIndex["beginAttempt"]=2` 未改。 |
| `internal/relay/routed_proxy.go` | 接收第 4 个返回值；`candidate == nil && len(tried) == 0 && coolingUntil != nil` 时在响应头写入 `Retry-After` 并返回 `503 upstream_cooling`，否则维持 `upstream_unavailable`；`respond` 在改写为 `504 request_timeout` 或 `503 storage_unavailable` 时删除 `Retry-After`。请求已取消时不写冷却承诺。 |
| `web/src/shared/error-codes.ts` | 登记 `upstream_cooling` 中文说明（错误码门禁硬性要求）。 |
| `README.md` | 冷却段追加窗口内 `503 upstream_cooling` + `Retry-After` 契约与“不回放、不自动重试”；并发限额段的“不返回 `Retry-After`”限定为仅并发限额。 |
| `internal/relay/stream_cooldown_regression_test.go`（新） | 新增 7 个回归用例，见 §3。 |

未改：冷却默认值/触发规则、`observe`、路由优先级与权重、尝试上限、管理 API、Playground 前端、`tests/change-rules.json`、`architecture.json`。

## 3. AC → 用例 → 结果

| AC | 用例（`internal/relay/stream_cooldown_regression_test.go`） | 覆盖要点 | 本地结果 |
|---|---|---|---|
| AC-1 | `TestStreamCooldownWindowAndPassiveRecovery`（进程内受控流）；`TestStreamCooldownRealHTTPRetryContract`（真实 TCP） | 首条流开始后中断；下一条请求 `503 upstream_cooling`、`Retry-After=10`、新 Request ID、`rejected` 记录、尝试数 0、无用量、上游调用仍为 1。真实 TCP 用例用 `httptest` 上游发一帧后 Hijack + `SetLinger(0)` 关闭。 | 进程内 PASS；真实 TCP 待宿主执行（见 §4） |
| AC-2 | 同上 | 窗口内重复请求仍 `upstream_cooling` 且 `Retry-After` 不增加；无客户端请求时不自动重发；首条记录保持 `stream_interrupted`、单次尝试、无成功上游/用量 | 进程内 PASS；真实 TCP 待宿主执行 |
| AC-3 | 同上 | 受控时钟推进到截止前 1 秒仍拒绝且 `Retry-After=1`；到截止时刻正常受理，上游恰好第二次调用，返回新的 `recovered` 增量与 `[DONE]`，记录成功、新 Request ID、不包含首条内容 | 进程内 PASS；真实 TCP 待宿主执行 |
| AC-4（健康次候选） | `TestStreamCooldownHealthySecondaryCandidateIsNotRejected` | 主候选冷却、次候选健康时路由到次候选成功，不出现 `upstream_cooling`/`Retry-After`；主候选仍只有 1 次调用 | PASS |
| AC-4（协议错误） | `TestStreamCooldownProtocolErrorDoesNotCool` | 非法 SSE 帧终止为 `stream_interrupted`/`upstream_protocol_error`，不冷却；紧随请求正常成功 | PASS |
| AC-4（客户端取消） | `TestStreamCooldownClientCancelDoesNotCool` | 真实 HTTP 下取消已开始流，记录 `canceled`；后续请求正常成功、无冷却拒绝 | 待宿主执行 |
| AC-4（永久不可用） | `TestStreamCooldownPermanentUnavailabilityHasNoRetryAfter` | 无候选时 `503 upstream_unavailable`、无 `Retry-After`、`rejected`、尝试数 0 | PASS |
| AC-4（正常流） | `TestStreamCooldownNormalStreamHasNoRetryAfter` | 唯一候选完整 SSE 成功，无冷却拒绝与 `Retry-After` | PASS |
| AC-5 | 上述用例内断言 | 每条请求独立记录；冷却拒绝为 `rejected`；`selection_decisions` 含 `reason=cooling` 且 `cooldown_until` 非空；`tests/errorcodes` 通过 | PASS |

**修前/修后对照**：临时仅回退 `internal/relay/routing.go`、`internal/relay/routed_proxy.go`（保留新用例）运行 `TestStreamCooldownWindowAndPassiveRecovery`，得到 `status=503 retry="" code=upstream_unavailable`，用例在“window rejection”处失败；恢复改动后同一用例通过。证明新用例能捕捉“冷却窗口内只有笼统 503、无重试信息”的原缺陷。

## 4. 已执行命令与实际结果

在项目 Go 缓存（`GOCACHE=$PWD/.cache/go-build`）下执行，避免触碰用户全局缓存：

| 命令 | 结果 |
|---|---|
| `make console-build` | 成功（生成嵌入前端产物） |
| `go build ./...`、`go vet ./internal/relay/` | 通过 |
| `gofmt -l`（改动与新增文件） | 无输出 |
| `go test -count=1 -run '^TestStreamCooldown(WindowAndPassiveRecovery\|HealthySecondaryCandidateIsNotRejected\|ProtocolErrorDoesNotCool\|PermanentUnavailabilityHasNoRetryAfter\|NormalStreamHasNoRetryAfter)$' ./internal/relay/` | PASS（5/5） |
| `go test -race -count=1 -run '^TestStreamCooldown(WindowAndPassiveRecovery\|HealthySecondaryCandidateIsNotRejected\|ProtocolErrorDoesNotCool\|PermanentUnavailabilityHasNoRetryAfter\|NormalStreamHasNoRetryAfter)$' ./internal/relay/` | PASS（5/5），无竞态报告 |
| 回退两个 Go 源文件后运行 `TestStreamCooldownWindowAndPassiveRecovery` | 按预期 FAIL（`upstream_unavailable`、无 `Retry-After`），恢复后 PASS |
| `go test -count=1 -run '^(TestSSEOverlongLineNeverSwitchesOrCools\|TestSSEDoneTerminalAttribution\|TestRoutingHealthEpochSequenceDisableAndRestart\|TestRoutingPassiveCooldown\|TestRoutingSelectionAndEvidence)$' ./internal/relay/` | PASS（邻近行为无回归） |
| `go run ./tests/errorcodes` | 通过，134 codes；字典无缺失 |
| `go test -count=1 ./tests/errorcodes/` | ok |
| `./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` | 通过 |
| `./node_modules/.bin/vitest run --config web/vite.config.ts` | 28 files / 195 tests passed |

**沙箱限制（需宿主执行）**：本会话的 OS 沙箱禁止本地端口绑定。两个使用真实 `httptest` 监听的用例失败于 `listen tcp 127.0.0.1:0: bind: operation not permitted`（`TestStreamCooldownRealHTTPRetryContract`、`TestStreamCooldownClientCancelDoesNotCool`），未取得本地执行结果。这不是产品缺陷；项目固定入口在宿主环境运行，需由自动化回归节点执行 `make verify-change`（预期命中 `go-relay`、`node-react-components`、`browser-console-quick`）确认。

## 5. 待验项（交自动化回归 / 独立 QA）

1. 宿主执行 `make verify-change`，重点确认 AC-1～AC-3 的真实 HTTP 中断链与客户端取消链通过，并在 `-race` 下无竞态。
2. 确认错误码门禁在完整入口中通过（本地已单独通过）。
3. 本需求无界面视觉/交互变化（仅新增错误码中文文案与响应头契约），`visual_evidence=not_applicable`；管理台既有错误码/Request ID 展示不变。
4. 真实供应商联调仍为 Not Run，受控上游仅作测试夹具。
