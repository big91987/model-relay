# 实现记录：并发聊天请求的 Key 预算预留、结算与恢复（Issue #139）

- Run：`b1be5908ff33a3e3bbc5b1ca559f973c`；节点 development；日期 2026-12-02
- 基线：main `2be9169cca0eff71b9edb748eb74f0b1c237885f`（prepare 回执），设计见同目录 `design.md`
- 结论：按设计只补持久回归，**未改动任何 Go 生产代码**。准入、结算、恢复沿用现有 `admit` / `settleAdmission` / `recoverConsole`；`architecture.json` 与 `tests/change-rules.json` 未改。

## 1. 改动范围

| 文件 | 改动 |
|---|---|
| `internal/relay/metering_regression_test.go` | 新增 AC-1.1/1.2、AC-2.1/2.2、AC-2.5、AC-3.1/3.2、AC-3.4 用例与助手（`meteringContend`、`meteringRemaining`、`meteringContextChat`、`meteringAwaitDetail`、`meteringGiveKeyBudget`）；受控上游新增模式 8（首字节后 EOF）、9（首字节后错误 data 事件）、10（`/first/` 候选预提交 503） |
| `internal/relay/embeddings_test.go` | 新增 AC-2.3、AC-2.4、AC-3.3 用例；`vectorUpstream` 的聊天分支识别 `stream:true` 并输出合法 SSE，供混合竞争包含流式聊天 |
| `internal/relay/console_process_test.go` | 抽取 `startRecoveryWorker` / `processCall` / 恢复断言助手；扩展 AC-4.1 聊天恢复（Key 预算与重启后拒绝）；新增 AC-4.2 Embeddings 恢复、AC-4.3 混合恢复与未派发准入 `Close`/`Open` 恢复 |
| `docs/workflow/runs/b1be5908ff33a3e3bbc5b1ca559f973c/development/implementation.md` | 本文件 |

未修改 `console_resource_matrix_test.go`（其预算维度与本次互补），未改费率、价格、路由、错误码、API 或 schema。

## 2. AC → 用例 → 已执行结果

本地研发环境为沙箱：**不能绑定 127.0.0.1 临时端口**（见 §3.2），因此 `ActualHTTP` 与真实进程用例在本会话无法执行。下表中的 “InProcess 已执行” 为本会话 `-race` 实测；“宿主待执行” 为同一用例的 `ActualHTTP` / 真实进程兄弟用例，代码与断言均已保留，交固定宿主节点执行，**跳过/未执行不计作通过**。

| AC | 用例（文件） | 关键断言 | 本会话结果 |
|---|---|---|---|
| AC-1.1 | `TestMeteringBudgetInFlightInProcess/key_scope`、`TestMeteringBudgetInFlightActualHTTP/key_scope` | 在途 `Calls=1,RPM=1,TPM=200,Concurrency=1,Fee=0,Reserved=200`；`budget_remaining_micro_usd=7`；第二请求 429 `key_budget_exceeded`、同 ID `rejected`、`attempts=[]`、`hits` 不增；结算后 `Fee=7,Reserved=0`、剩余 200，再发一次 200 | InProcess 通过；ActualHTTP 宿主待执行 |
| AC-1.2 | `.../tenant_scope`（InProcess/ActualHTTP） | 租户预算 207、Key 不设限；在途租户剩余 7；另一 Key 请求 429 `tenant_budget_exceeded`、零派发；结算后另一 Key 恰好准入 | InProcess 通过；ActualHTTP 宿主待执行 |
| AC-1.3 | `TestMeteringBoundViolationInProcess/ActualHTTP`（扩展） | 越界结算删除 bounds 后，不带/带请求自带 `max_tokens:100` 均 503 `trusted_bound_required`、零派发、同 ID rejected | InProcess 通过；ActualHTTP 宿主待执行 |
| AC-2.1 | `TestMeteringBudgetChatCompetitionInProcess/ordinary`、`...ActualHTTP/ordinary` | Key 预算 200；5 并发恰好 1 个 200、4 个 429 `key_budget_exceeded`，ID 互异；在途 `Reserved=200,Concurrency=1`；释放后 `hits=1`、`charge_entries` 1 条、`Fee=7`、剩余 193 | InProcess 通过；ActualHTTP 宿主待执行 |
| AC-2.2 | `.../stream`（InProcess/ActualHTTP） | 同上；唯一胜者返回含 `data:` 与 `[DONE]` 的 SSE，只结算一次，无第二次上游请求 | InProcess 通过；ActualHTTP 宿主待执行 |
| AC-2.3 | `TestEmbeddingsBudgetCompetitionInProcess/ActualHTTP` | Key 预算 120；5 并发恰好 1 个进入、4 个 429；在途 `Reserved=120,TPM=120,Concurrency=1`；成功后 `Fee=7`、剩余 113 | InProcess 通过；ActualHTTP 宿主待执行 |
| AC-2.4 | `TestEmbeddingsBudgetMixedCompetitionInProcess/ActualHTTP` | 聊天收敛单候选后同一 Key 预算 200，5 并发含普通聊天、流式聊天、Embeddings；恰好 1 个 200、4 个 429；在途预留按胜者 alias 为 200 或 120 且 `Concurrency=1`；最终 `Fee=7`、剩余 193 | InProcess 通过（本次运行胜者为 `vector`，断言按 alias 自适应）；ActualHTTP 宿主待执行 |
| AC-2.5 | `TestMeteringBudgetKeyIsolationInProcess/ActualHTTP` | 租户不限预算、Concurrency 3；Key A 预算 207、Key B 无限；A 在途时 A 第二个 429 `key_budget_exceeded`；B 两个同时进入；租户在途 `Calls=3,Reserved=600,Concurrency=3`；完成后 A `Fee=7`、B `Fee=14` | InProcess 通过；ActualHTTP 宿主待执行 |
| AC-3.1 | `TestMeteringBudgetTerminalInProcess/ordinary_cancel`、`...ActualHTTP`；复用 `TestMeteringTerminal*`、`TestMeteringUndispatched*` | 已派发取消：`state=canceled,error_code=client_canceled,attempts=1`，未知持有 200、并发槽 0、`hits=1`；预算 207 剩余 7，下一请求拒绝；对账 3/4 后 `Fee=7,Reserved=0`、剩余 200，再发 200；对账重放不追加 | InProcess 通过；ActualHTTP 宿主待执行 |
| AC-3.2 | `TestMeteringBudgetTerminalInProcess` 子用例 `stream_timeout`、`stream_eof_after_first_byte`、`stream_error_after_first_byte`（及 ActualHTTP）；复用既有 SSE 成功/未知/取消 | 超时 `504 timeout/request_timeout`；首字节后 EOF/错误 chunk `200 stream_interrupted/upstream_protocol_error`；均 `attempts=1`、`Reserved=200,Pending=1,Concurrency=0`、`hits=1`；对账后可再次准入，不重复扣费 | InProcess 通过（含 2s 超时用例）；ActualHTTP 宿主待执行 |
| AC-3.3 | `TestEmbeddingsBudgetTimeoutInProcess/ActualHTTP`；复用 `TestEmbeddingsFailureAccounting*` | 整体超时 `504 timeout/request_timeout`、`attempts=1`；未知持有 48、并发槽 0、`hits=1`；预算 127 剩余 79，下一请求拒绝；对账 7/0 后 `Fee=7,Reserved=0`、剩余 120，下一请求恰好准入 | InProcess 通过；ActualHTTP 宿主待执行 |
| AC-3.4 | `TestMeteringBudgetFailoverInProcess/ActualHTTP` | 两候选预算 414；attempt1 预提交 503 未知持 200、attempt2 成功 fee 7；`charge_entries` 两条（0/7）；对账 attempt1 后 `Fee=14,Reserved=0`、剩余 400，重放不追加，下一请求 200 | InProcess 通过；ActualHTTP 宿主待执行 |
| AC-3.5 | 复用 `TestMeteringTerminal*`（同 Idempotency-Key 409 同 ID）、`TestMeteringUndispatched*`（迟到 Finish 不二次释放）；本文件各类对账用例均重复提交同一操作验证不追加 | 终态、账本、预留不被迟到/重放改变 | 既有用例 InProcess 通过 |
| AC-4.1 | `TestConsoleRealProcessCrashRecovery`（扩展） | 重启后 `process_interrupted`、pending 1、`fee_reserved=200`、concurrency 0；Key 剩余 7、重启后新聊天 429 `key_budget_exceeded` 且零派发；对账 3/4 后 `Fee=7,Reserved=0`、剩余 200；放开上游后新聊天 200，最终 `Fee=14,Reserved=0` | 环境受限未执行（§3.2），宿主待执行 |
| AC-4.2 | `TestConsoleRealProcessEmbeddingsRecovery`（新增） | 单候选 embeddings、Key 预算 47；重启后 `process_interrupted`、attempts 1、`fee_reserved=48`、concurrency 0、剩余 -1；新 embeddings 429 零派发；对账 7/0 后 `Fee=7,Reserved=0`、剩余 40；下一 embeddings 200 | 环境受限未执行，宿主待执行 |
| AC-4.3 | `TestConsoleRealProcessMixedRecovery`（新增） | 聊天 200 + embeddings 40 同时准入；重启后两条 `process_interrupted`，预留 200+48=248、concurrency 0、剩余 -8；**对账聊天只释放聊天预留，embeddings 仍 pending/48，已结算 fee 7 保留**（剩余 185）；再对账 embeddings（7/0）后 `Reserved=0`、已结算 fee 14 保留、剩余 226；新聊天 14+200=214≤240 通过，最终 fee 21 | 环境受限未执行，宿主待执行 |
| AC-4.3 | `TestConsoleUnsettledAdmissionRecovery`（新增） | `admit` 后未派发直接 `Close`/`Open`：恢复后 `reserved=0,pending=0`、`calls=1,rpm=1`、请求 `process_interrupted`、attempts 0，不永久占用 | InProcess 通过 |
| AC-4.4 | 固定入口 `make verify-change` | 见 §3.1；正式回执由交接后的固定宿主节点执行 | 研发会话未重复整套入口 |

补充约束（用户执行 7 澄清，已按此断言）：AC-4.3 的“预算占用归零”指**在途/待对账预留归零，已结算费用保留并计入已用预算**；余额=预算−已结算−在途预留。混合恢复用例逐条断言了对账一个请求只释放该请求预留、不改变另一请求与历史费用。

## 3. 验证记录

### 3.1 固定入口

按用户本轮指示，正式回归由交接后的固定宿主节点执行 `make verify-change`（项目 `tests/change-rules.json` 对 `internal/relay/*_test.go` 选 `core`+`go-relay`），研发会话不再重复整套入口。

本会话在最终断言补充前曾尝试一次 `VERIFY_CHANGE_BASE=2be9169cca0eff71b9edb748eb74f0b1c237885f make verify-change`，用于确认选组与核心门禁：

- `core: make format-check` exit 0；`core: make vet` exit 0；`core: make build` exit 0。
- `go-relay: go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4` exit 1。
- 该次回执位于 `test-results/verification/20261202T034141Z-1881416874/`（`state.json`、`verify.log`，`log_sha256=39d67fe9bd3630540f9adee07ebe78cca9481f8a6b216bd133d887514ae2dcd2`，`log_bytes=907666`，gitignored）。该回执**不作为通过证据**：其唯一失败原因是本沙箱不能绑定本地端口，所有失败用例均为真实 HTTP / 真实进程用例（日志中 179 处 `real HTTP listener unavailable / bind: operation not permitted`，非监听类日志中没有断言失败）；该回执不含最终 3 行“预算剩余”断言的版本，正式回执以宿主节点为准。
- 另有一次在本会话重复执行整套入口的尝试被主动中止（退出码 137），仅留下未完成目录 `test-results/verification/20261202T035053Z-3077777489`；它不是宿主门禁结果，未用于任何结论，也不再在本会话重试。

### 3.2 本会话已执行（定向、-race）

| 命令 | 结果 |
|---|---|
| `gofmt -l internal/relay/*.go` | 无输出（通过） |
| `make vet` | exit 0 |
| `go test -race -count=1 ./internal/relay -parallel=4 -run '^(TestMeteringBudget.*InProcess\|TestEmbeddingsBudget.*InProcess\|TestConsoleUnsettledAdmissionRecovery\|TestMeteringBoundViolationInProcess\|TestMeteringTerminalInProcess\|TestMeteringCancellationInProcess\|TestEmbeddingsLedgerInProcess\|TestEmbeddingsFailureAccountingInProcess)$' -v` | exit 0，14 个顶层用例全部 PASS（含新增全部 InProcess 用例，33.8s） |

受影响既有 InProcess 套件（`TestEmbeddings*InProcess`、`TestMetering*InProcess`、`TestModelKind*`、`TestConsoleResource*InProcess`、`TestConsoleSharedResourcesInProcess`）另行执行全部 PASS，未见回归。

### 3.3 环境限制（最小复现，保留真实用例与断言）

本会话 Seatbelt 沙箱禁止本地监听，故 `ActualHTTP` 与真实子进程用例无法执行；这是环境限制，不是用例或产品失败：

```
$ go test -count=1 ./internal/relay -run '^TestConsoleRealProcess(CrashRecovery|EmbeddingsRecovery|MixedRecovery)$' -v
--- FAIL: TestConsoleRealProcessCrashRecovery
    console_process_test.go:187: real HTTP listener unavailable: listen tcp 127.0.0.1:0: bind: operation not permitted
--- FAIL: TestConsoleRealProcessEmbeddingsRecovery
    console_process_test.go:343: real HTTP listener unavailable: listen tcp 127.0.0.1:0: bind: operation not permitted
--- FAIL: TestConsoleRealProcessMixedRecovery
    console_process_test.go:496: real HTTP listener unavailable: listen tcp 127.0.0.1:0: bind: operation not permitted

$ go test -count=1 ./internal/relay -run '^TestEmbeddingsBudgetCompetitionActualHTTP$' -v
--- FAIL: TestEmbeddingsBudgetCompetitionActualHTTP
    embeddings_test.go:1491: real HTTP listener unavailable: listen tcp 127.0.0.1:0: bind: operation not permitted
```

真实进程用例与全部正常断言均已保留，未改为跳过或放宽。

## 4. 交固定宿主执行的重点

1. `make verify-change`（按项目选组）应 exit 0，并保留 `state.json` / `verify.log`。
2. AC-2 真实端口并发：`TestMeteringBudgetChatCompetitionActualHTTP`（普通/流式）、`TestEmbeddingsBudgetCompetitionActualHTTP`、`TestEmbeddingsBudgetMixedCompetitionActualHTTP`、`TestMeteringBudgetKeyIsolationActualHTTP`。
3. AC-3 真实端口终态：`TestMeteringBudgetTerminalActualHTTP`（取消/超时/首字节后 EOF/错误 chunk）、`TestEmbeddingsBudgetTimeoutActualHTTP`、`TestMeteringBudgetFailoverActualHTTP`。
4. AC-4 真实进程恢复：`TestConsoleRealProcessCrashRecovery`、`TestConsoleRealProcessEmbeddingsRecovery`、`TestConsoleRealProcessMixedRecovery`（独立 QA 亲验混合恢复“只释放对应预留、已结算费用保留”）。
5. AC-1.3：`TestMeteringBoundViolationActualHTTP`。

## 5. 待验 / 未决

- 上述宿主用例在本会话未执行，不计作通过；最终结果以固定回归回执为准。
- 研发未发现需要修改生产代码或设计的缺口；未手工改库、未改计费口径与路由边界。
- 无需求边界待澄清项。
