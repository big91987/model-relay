# Issue #139 独立验收报告：聊天与 Embeddings 并发预算预留、结算与恢复

- Run：`b1be5908ff33a3e3bbc5b1ca559f973c`；节点 qa（执行 11）；日期 2026-12-02
- 验收模式：全量验收（本轮为该候选首次独立验收；范围为本 Issue 的 AC-1～AC-4）
- 结论：**通过（Go）**。未发现 P0/P1/P2 缺陷；所有 AC 均有同版本证据，交人工确认。

## 1. 冻结的被验版本与环境

| 项目 | 值 |
|---|---|
| 仓库/分支 | `model-relay` / `workflow/b1be5908ff33a3e3bbc5b1ca559f973c` |
| 基线 Commit | `2be9169cca0eff71b9edb748eb74f0b1c237885f`（main，prepare 回执） |
| 工作区改动 | 3 个测试文件 `internal/relay/{metering_regression,embeddings,console_process}_test.go` + 本 Run 文档；**无 Go 生产代码、schema、路由、价格或错误码改动** |
| working_tree_sha256 | `9c607042d27ed5bd241fef95fad945a0d1927b45fa5fcd99b52e0aa24f0b5266`（宿主回执前/后一致；code_review 复核 source_unchanged=true） |
| 工具链 | go1.27.4 darwin/arm64；node v26.13.0（仅测试前置） |
| 测试数据 | 隔离控制台实例、临时目录/临时端口、受控 HTTP 上游（显式标注 test-only，非供应商证据） |
| 版本一致性 | 测试文件与 implementation.md 的 mtime（11:40–11:56）早于宿主回归开始（11:57 本地）；回执 source_before=source_after，候选未变 |

## 2. 送审回执核对

### 2.1 自动化回归（tests 节点，执行 9）

- 回执：`test-results/verification/20261202T035749Z-640987196/`（`state.json` + `verify.log`）
- 命令：`make verify-change`（增量选组），`test_scope=incremental`，base=`2be9169`
- 选组：`core`（format-check / vet / build）+ `go-relay`（`go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4`）
- 结果：`exit_code=0`、`gate_exit=0`、`source_unchanged=true`；日志 213 个顶层 `--- PASS`、`--- FAIL` 为 0、`listener unavailable` 为 0
- 唯一 SKIP 为 `TestConsoleClockRecoveryWorker`（该用例仅在隔离子进程内运行，属既有设计，非本任务用例）
- 结论：本候选的固定回归实际执行并通过，真实 HTTP 与真实子进程用例均已执行（非跳过）。

### 2.2 架构审查（code_review 节点，执行 10）

- `exit_code=0`，`review_mode=incremental`，base=`2be9169`
- `architecture_model_status=no_findings`，`baseline_findings=0`，`regressions=0`，`unresolved=0`，`advisories=0`
- `tool_exit_codes.archcheck=0`，`source_unchanged=true`
- `changed_paths=0`：本轮仅测试代码，`architecture.json` 声明的生产包边界无改动，因此无需模型盘点；无基线发现需处置。
- 结论：无架构发现遗留，未发现与本次改动相关的边界违例。

## 3. 独立验收执行

按项目规则，独立 QA 不重复整套固定入口，也不以沙箱提权重跑宿主监听用例；本轮自行执行不需要本地监听的定向用例，并核验同版本宿主回执。

| 独立执行（QA 本会话） | 结果 |
|---|---|
| `go test -race ./internal/relay` 定向 InProcess：`InFlight`、`ChatCompetition`、`KeyIsolation`、`Terminal`、`Failover`、`EmbeddingsBudgetCompetition`、`EmbeddingsBudgetMixedCompetition`、`EmbeddingsBudgetTimeout`、`UnsettledAdmissionRecovery` | 9 个顶层用例全部 PASS |
| AC-1.3 与幂等复用：`MeteringBoundViolationInProcess`、`MeteringUndispatchedInProcess`、`MeteringTerminalInProcess`、`EmbeddingsFailureAccountingInProcess` | 全部 PASS |
| `ActualHTTP` 用例（9 个） | 本会话沙箱禁止绑定 127.0.0.1（`bind: operation not permitted`），未执行、不计通过；以同版本宿主回执为准 |
| 真实子进程恢复（Crash/Embeddings/Mixed） | 同上，沙箱监听 EPERM，未执行、不计通过；以同版本宿主回执为准 |

- 定向日志：`qa/evidence/qa-inprocess-recheck.log`
- 环境限制最小复现：`qa/evidence/qa-actualhttp-attempt.log`、`qa/evidence/qa-process-recovery-attempt.log`
- 宿主回执摘录（含 real_http=true 证据、进程恢复 PASS）：`qa/evidence/host-receipt-excerpt.log`

## 4. AC 验收矩阵

证据类型：`Host-Exec` = 同版本宿主固定回归回执；`QA-Exec` = 独立 QA 本会话实测；`Code` = 生产路径只读核对。

| AC | 场景 | 用例 | 证据 | 结果 |
|---|---|---|---|---|
| AC-1.1 | Key 硬预算计入在途预留，余额不足调用前拒绝 | `TestMeteringBudgetInFlight/.../key_scope` | Host-Exec（InProcess+ActualHTTP，real_http=true）；QA-Exec InProcess | 通过：在途 Reserved=200、剩余 7、第二请求 429 `key_budget_exceeded` 零派发；结算后 Fee=7、剩余 200 可再次准入 |
| AC-1.2 | 租户硬预算计入在途，Key 无限不豁免 | `.../tenant_scope` | Host-Exec（两种模式）；QA-Exec InProcess | 通过：429 `tenant_budget_exceeded`、零 attempt、结算后另一 Key 可准入 |
| AC-1.3 | 可信上界缺失时调用前拒绝，请求自带参数不作上界 | `TestMeteringBoundViolation`（扩展） | Host-Exec（两种模式）；QA-Exec InProcess | 通过：带/不带 `max_tokens:100` 均 503 `trusted_bound_required`，派发增量为 0 |
| AC-2.1 | 同 Key 5 并发普通聊天仅一个进入 | `TestMeteringBudgetChatCompetition/ordinary` | Host-Exec（real_http=true）；QA-Exec InProcess | 通过：1 个 200、4 个 429（ID 互异、零 attempt），hits=1，结算 Fee=7、剩余 193 |
| AC-2.2 | 5 并发流式仅一个进入，结算一次 | `.../stream` | Host-Exec（real_http=true）；QA-Exec InProcess | 通过：胜者含 `data:`/`[DONE]`、只结算一次、无第二次上游请求 |
| AC-2.3 | 5 并发 Embeddings 仅一个进入 | `TestEmbeddingsBudgetCompetition` | Host-Exec（两种模式）；QA-Exec InProcess | 通过：在途 Reserved=120/TPM=120，1 进入 4 拒绝，Fee=7、剩余 113 |
| AC-2.4 | 聊天/流式/向量混合竞争同一 Key 预算 | `TestEmbeddingsBudgetMixedCompetition` | Host-Exec（real_http=true，胜者 alias=vector，Reserved=120）；QA-Exec InProcess（胜者 governed，Reserved=200） | 通过：恰好 1 个进入，按胜者 alias 自适应断言预留，未出现两类端点同时占用 |
| AC-2.5 | 不同 Key / 无限 Key 隔离，无全局串行 | `TestMeteringBudgetKeyIsolation` | Host-Exec（两种模式）；QA-Exec InProcess | 通过：Key A 第二个 429，Key B 两个同时在途（租户 Concurrency=3、Reserved=600），最终 A Fee=7 / B Fee=14 |
| AC-3.1 | 普通聊天成功/失败/取消/超时结算或释放，不重复扣费 | `TestMeteringBudgetTerminal/ordinary_cancel` + 既有 `TestMeteringTerminal*` | Host-Exec（两种模式）；QA-Exec InProcess | 通过：取消后 `canceled/client_canceled`、attempts=1、未知持有 200、并发槽 0、hits=1；对账后 Fee=7、Reserved=0、剩余 200；重放对账不追加 |
| AC-3.2 | 流式成功/失败/取消/超时/首字节后断流 | `TestMeteringBudgetTerminal` 子用例 + 既有 SSE 用例 | Host-Exec（两种模式）；QA-Exec InProcess | 通过：超时 504 `timeout/request_timeout`；EOF/错误 chunk `stream_interrupted`；均 attempts=1、Reserved=200、并发槽 0、不重放 |
| AC-3.3 | Embeddings 成功/失败/取消/超时 | `TestEmbeddingsBudgetTimeout` + 既有 `TestEmbeddingsFailureAccounting*` | Host-Exec（两种模式）；QA-Exec InProcess | 通过：超时 504、未知持有 48、剩余 79；对账后 Fee=7、Reserved=0、剩余 120，可再次准入 |
| AC-3.4 | 渠道切换只形成一个最终结算，每尝试记账一次 | `TestMeteringBudgetFailover` | Host-Exec（两种模式）；QA-Exec InProcess | 通过：attempts=2，charge_entries 两条（0/7），对账 attempt1 后 Fee=14、Reserved=0、剩余 400，重放不追加 |
| AC-3.5 | 重复完成/迟到结果不改变终态、不追加账本 | 既有 `TestMeteringTerminal*`、`TestMeteringUndispatched*` + 新用例内重放 | Host-Exec；QA-Exec InProcess（Terminal/Undispatched） | 通过：迟到 Finish 不二次释放；重放对账不追加 |
| AC-4.1 | 普通聊天真实进程中断/重启恢复并受预算约束 | `TestConsoleRealProcessCrashRecovery`（扩展） | Host-Exec（真实子进程 PASS） | 通过：重启后 `process_interrupted`、fee_reserved=200、并发槽 0、剩余 7；新调用 429 零派发；对账后 Fee=7、剩余 200，再调用成功 |
| AC-4.2 | Embeddings 真实进程恢复 | `TestConsoleRealProcessEmbeddingsRecovery` | Host-Exec（真实子进程 PASS） | 通过：重启后 pending=1、fee_reserved=48、剩余 -1；新 embeddings 429；对账后 Fee=7、Reserved=0、剩余 40 |
| AC-4.3 | 聊天+向量混合恢复；对账一个只释放该请求；预留归零而费用保留 | `TestConsoleRealProcessMixedRecovery`；`TestConsoleUnsettledAdmissionRecovery` | Host-Exec（真实子进程 PASS）；QA-Exec InProcess（未派发恢复） | 通过：重启后 Reserved=248；对账聊天后仅聊天释放（fee 7 保留、embeddings 仍 pending/48、剩余 185）；对账 embeddings 后 Reserved=0、已结算 fee 14 保留、剩余 226；新聊天 214≤240 通过；未派发准入恢复后 reserved=0/pending=0、calls/rpm 保留 |
| AC-4.4 | 固定入口执行、回执与 AC 记录 | `make verify-change` | Host-Exec 回执 exit 0；implementation.md 按 AC 记录 | 通过：选组 core+go-relay，回执保留；未新增固定门禁 |

补充确认（用户执行 7 澄清）：AC-4.3 的“预算占用归零”在本候选断言为**在途/待对账预留归零、已结算费用保留**；余额按“预算 − 已结算 − 在途预留”计算。混合恢复用例逐条断言了对账一个请求只释放该请求预留，未清零另一请求或历史费用。

## 5. 缺陷与未执行项

- 缺陷：无。未发现核心旅程、权限、数据一致性、计费口径或恢复路径问题；无 P0/P1/P2/P3。
- 未执行（环境限制，非用例失败）：独立 QA 会话的 `ActualHTTP` 与真实子进程用例因沙箱禁止本地监听（`bind: operation not permitted`）未执行，**不计作通过**；由同版本宿主固定回归回执（`verify.log` 中 `real_http=true`、0 处 listener unavailable、3 个真实进程恢复用例 PASS）覆盖。
- 环境恢复：所有测试使用临时目录与临时端口，未触达用户配置的 upstream/数据；QA 未改生产代码与数据库。

## 6. 质量评估与结论

- 覆盖：AC-1～AC-4 全部有同版本证据；D1～D6 缺口均有持久回归；测试断言包含零派发、同 ID 拒绝证据、账本条目数、余额数值与幂等重放，未以 sleep 或状态码单独作为通过依据。
- 趋势：本任务为“只补验证缺口、零生产改动”，新增 3 个测试文件扩充（约 1516 行），全部在既有 `go-relay` 组；无缺陷、无回归、无复发。相对上一轮开发会话的“宿主待执行”，本轮宿主回执已实际执行全部真实 HTTP/进程用例，证据闭合。
- 最终判定：**Go**。验收通过，交人工确认。纯非视觉改动（仅测试与文档），`visual_evidence=not_applicable`。
