# Issue #139 设计：聊天与 Embeddings 并发调用的预算预留、结算与恢复

- Run：`b1be5908ff33a3e3bbc5b1ca559f973c`；节点 design；日期 2026-12-02
- 基线：main `2be9169cca0eff71b9edb748eb74f0b1c237885f`（prepare 回执；含向量前置与第 07 项）
- 输入：同目录 `requirements.md`（AC-1.1～AC-4.4、缺口 D1～D6，2026-12-02 复核版）
- 结论：**Ready for Development**。现有主线已具备调用前准入、在途预留、结算、未知待对账与启动恢复；本次只补验证缺口，**预期不改 Go 生产代码**。`architecture.json` 与 `tests/change-rules.json` 无需更新。

## 1. 基线与范围

本设计只覆盖当前主线的 `POST /v1/chat/completions`（普通/流式）与 `POST /v1/embeddings`，只补 D1～D6 的持久回归与真实监听端口证据，不改变计费口径、价格、路由、错误码、权限、API 契约或数据库 schema。软预算仍仅告警；空预算=无限、0=拒绝；未知用量按既有规则保留并走正式对账，不改库、不猜值。

设计与实施责任边界：本节点只给出改动位置、用例行为与失败处理；用例编写、执行、`make verify-change` 回执、架构审查与独立 QA 由后续节点完成。本节点不声明任何 AC 通过。

受影响的共享组件与接口：`admit`、`settleAdmission`、`recoverConsole` 是普通聊天、流式聊天与 Embeddings 共用的预算/预留/恢复路径（本次只补回归，预期不改代码）；额度与对账 admin API 作为断言入口，契约不变；管理台额度/记录页面不需要改动，真实服务工作台旅程沿用既有入口，由独立 QA 用同一候选核对。

## 2. 现状证据与可复用资产

### 2.1 生产路径（只读核对结论）

| 责任 | 证据 | 与本次的关系 |
|---|---|---|
| 准入在同一事务内完成授权、价格/可信上界、五类限额与预算判断 | `internal/relay/accounting.go:127`（`admit`），预算判断 `:299`：`used.Fee+used.Reserved+feeReserved` 对比硬预算 | 有限硬预算同时计入已结算与在途预留；不足时在派发前返回 `tenant_budget_exceeded`/`key_budget_exceeded` |
| 预留口径 | `accounting.go:253-265`；端点契约 `reserveOutput`（`protocol.go:349-408`，embeddings 输出预留为 0） | 聊天单候选在已有测试形状下为 200 tokens/200 micro；embeddings 三候选为 120/120 |
| 在途可见性 | `admissions.running=1` + `tokens_reserved/fee_reserved/pending`；`usageFor`（`accounting.go:82`）；额度接口返回 `budget_remaining_micro_usd=预算−已结算−预留`（`console_api.go:109-113`） | AC-1 的“剩余额度”可直接断言 |
| 终态结算与幂等 | `store.Finish`→`settleAdmission`（`store.go:666-692`、`accounting.go:349-456`）；`charge_entries` 按 `(request_id,ordinal,revision)` 去重 | 成功/失败/取消/超时/断流同一入口；重复完成不追加第二笔 |
| 启动恢复 | `store.go:547` 把 `started`/未完成 attempt 标为 `process_interrupted`；`recoverConsole`（`console_storage.go:110-159`）对 `running=1` 逐个走 `settleAdmission` | 已派发未知 attempt 保留上界；未派发（`attempt_dispatches.possible=0`）无 attempt，预留全部释放 |
| 对账 | `billing.go:204-272`，追加式、revision 校验 | 重启后的未知用量通过正式对账退出 |
| 派发边界 | `routed_proxy.go:134-144`，`possible=1` 在 `client.Do` 之前写入 | 恢复按保守“可能已送达”处理 |

### 2.2 已有回归（复用，不重写）

- `TestConsoleResourceMatrix*`（`console_resource_matrix_test.go:105-190`）已覆盖预算维度：零预算拒绝、在途预留使竞争者 429、有限→无限恢复；但未断言错误码、`budget_remaining`、五个并发者的 ID/attempts 证据。
- `TestMeteringCompetition*`（`metering_regression_test.go:386-523`）是 RPM/TPM 维度的同 Key 并发与跨 Key/跨租户并发资产，含启动门、`entered` 阻塞门、去重 ID 与零派发断言，可直接套用。
- `TestMeteringTerminal*`、`TestMeteringTimeout*`、`TestMeteringCancellation*`、`TestMeteringUndispatched*` 覆盖聊天成功/失败/未知/超时/SSE 取消与重复终态。
- `TestEmbeddingsLedger*`、`TestEmbeddingsCompetition*`、`TestEmbeddingsKeyIsolation*`、`TestEmbeddingsFailureAccounting*` 覆盖 embeddings 预留、输入上界、竞争（RPM）与失败/取消。
- `TestConsoleRealProcessCrashRecovery`（`console_process_test.go:39`）用真实进程 kill/restart 同一数据目录，覆盖聊天 `process_interrupted` 与对账；未断言预算剩余与重启后新调用的预算约束。
- `TestRoutingRealHTTPSelectionFailoverAndRecovery`（`routing_http_test.go:85`）覆盖两候选预提交失败切换；未组合预算/账本断言。

### 2.3 本次缺口（D1～D6）与补充方式

| 缺口 | 补充 |
|---|---|
| D1 预算维度同 Key 并发竞争 | 聊天/流式/embeddings/混合四组五个并发者，预算仅够一个准入预留 |
| D2 在途预留直接触发拒绝 | 专门用例断言 `budget_remaining`、错误码、同 ID 零 attempt |
| D3 多 Key/无限 Key 隔离与无全局串行 | 两条 Key 同时在途 + 一条被预算拒绝，不同 Key 无请求级串行 |
| D4 Embeddings/混合重启恢复、聊天恢复预算断言 | 新增真实进程 embeddings 与混合恢复；扩展现有聊天恢复 |
| D5 渠道切换后的预算结算 | 两候选预提交失败→成功，断言每 attempt 一次记账、切换不重复扣费 |
| D6 已派发取消/首字节后断流/embeddings 超时的账本与预算 | 终态表驱动用例补 pending/预留/剩余额度/无重放 |

## 3. 设计原则与预算标定

### 3.1 确定性并发机制（沿用现有资产）

1. 受控 HTTP 上游在**写出任何响应字节前** `hits.Add(1)` 并向 `entered` 发信号，然后阻塞在 `block`/`release` 或 `request.Context().Done()`。
2. 竞争者通过同一个 `gate` channel 同时起跑；只有收到 `entered` 才证明“进入上游”，不用固定 sleep 作为通过依据。
3. 等待 `entered`、收集其余 429、读取额度快照，再释放阻塞门；每个等待都带 5s deadline，超时即失败。
4. 每个拒绝按同一 `request_id` 查 `workspace/requests/{id}`：`state=rejected`、错误码精确、`attempts` 为空；拒绝前后 `hits` 不变。
5. 结束时用 close-once 释放阻塞门，避免二次关闭；真实 HTTP 用例沿用 `skipWithoutListener`，但**跳过不计通过**。

### 3.2 预算标定（固定形状，千分位为 micro USD）

现有测试夹具费率均为输入/输出 `1e6 micro/token`，因此 fee 数值等于 token 数。

| 形状 | 单请求准入预留 | 已知成功结算 | 未知终态持有（既有口径） |
|---|---|---|---|
| 聊天，单候选，bounds 100/100 | 200 tokens / 200 | usage 3+4 → 7 | 输入 100 + 输出 100 → 200 |
| Embeddings，三候选，bounds 40/8，输出预留 0 | 3×40 = 120 / 120 | prompt 7 → 7 | 每个已派发 attempt 持有输入 40 + 输出 8 → 48（`settleAdmission` 对未知输入/输出都保留上界；`embeddingsLedger`/`embeddingsFailureAccounting` 已固化该值） |

说明：embeddings 的**准入**预留只含输入上界（三候选 120 / 单候选 40），但未知终态按既有结算口径持有输入+输出（48）。验收只要求“不超支、按既有口径保留与释放”，不要求预留等于实际费用，因此不得为对齐数值改动结算口径。并发与超时用例使用三候选夹具（准入 120），真实进程恢复用例使用单候选别名（准入 40，重启后未知持有 48），以降低恢复配置复杂度并符合“单一候选”的验收默认。

### 3.3 预算取值

| 场景 | 预算作用域与值 | 标定依据 |
|---|---|---|
| AC-1.1 同 Key 在途 | Key 硬预算 207 | 200 预留 + 7 实际；在途时剩余 7，第二个 200 预留被拒；结算后剩余 200，恰好可再准入一次 |
| AC-1.2 同租户在途 | Tenant 硬预算 207，Key 无限 | 同上；证明 Key 未设预算不豁免租户 |
| AC-2.1/2.2 聊天竞争 | Key 硬预算 200 | 只够一个 200 预留 |
| AC-2.3 Embeddings 竞争 | Key 硬预算 120 | 只够一个 120 预留 |
| AC-2.4 混合竞争 | Key 硬预算 200 | 聊天 200、embeddings 120；任意两个合计最小 240 > 200，单个 120/200 均可过 → 恰好一个 |
| AC-2.5 多 Key | Tenant 不限；Key A 硬预算 207，Key B 无限制 | Key A 在途时 B 可多个同时在途 |
| AC-3.1 普通聊天取消 | Key 硬预算 207 | 取消后未知持有 200，剩余 7 |
| AC-3.2 流式终态 | Key 硬预算 207 | 成功按已知结算；未知终态（超时/取消/首字节后断流/错误）持有 200 |
| AC-3.3 Embeddings 超时 | Key 硬预算 127 | 准入 120；超时未知持有 48；对账 7/0 后 7+120=127 恰好恢复 |
| AC-3.4 渠道切换 | Key 硬预算 414 | 两候选准入预留 400；首个失败未知持有 200 + 第二个成功 7；对账 attempt1（3/4）后 14+400=414 恰好恢复 |
| AC-4.1 聊天恢复 | Key 硬预算 207 | 重启后持有 200，剩余 7；对账后恢复 |
| AC-4.2 Embeddings 恢复（单候选） | Key 硬预算 47 | 准入 40；重启后未知持有 48，剩余 −1；对账 7/0 后 7+40=47 恰好恢复 |
| AC-4.3 混合恢复（聊天单候选 + embeddings 单候选） | Key 硬预算 240 | 崩溃前聊天 200 + embeddings 40 同时准入；重启后持有 200+48=248；对账 chat 7 + embeddings 7 后 Reserved=0、已结算 fee 14 保留、剩余 226（=240−14）；新聊天 200 后 14+200=214 ≤ 240 |

AC-4 的“预算占用归零”在本设计中明确为：**在途/待对账预留归零，已结算费用不清零**。对账一个请求只释放该请求的在途预留并把其用量转为实际费用，不得清零其它请求或历史的已结算费用；余额始终按“预算 − 已结算费用 − 在途预留”计算（`budget_remaining_micro_usd` 同口径），因此全部对账后剩余额度是预算减已结算费用，而不是回到满额。

所有预算均为 `Hard:true`；`Budget:nil` 保持无限，`Budget:0` 保持拒绝（既有资源矩阵已覆盖 0 边界，本次不重复）。

## 4. 用例设计（按 AC 原始编号）

用例全部落在既有 `internal/relay` 测试组；文件名、函数名仅供定位，研发可按既有风格合并或拆分。每个用例使用独立夹具、临时目录与临时端口，不触达用户上游或数据。

### 4.1 AC-1 在途预留计入有限余额并在调用前拒绝

| AC | 用例与步骤 | 必须断言 |
|---|---|---|
| AC-1.1 | `TestMeteringBudgetInFlight`（InProcess/ActualHTTP）子用例 `key_scope`：Key 硬预算 207；请求 A 在受控上游阻塞 | 在途额度：`Calls=1,RPM=1,TPM=200,Concurrency=1,Fee=0,Reserved=200`，`budget_remaining_micro_usd="7"`；请求 B 返回 429 `key_budget_exceeded`、同 ID `rejected`、`attempts=[]`、`hits` 不增；释放 A 成功（fee 7）；额度 `Fee=7,Reserved=0`、剩余 `"200"`；再发一次聊天成功（预算内可再次通过） |
| AC-1.2 | 子用例 `tenant_scope`：Tenant 硬预算 207，Key 不设限；Key A 在途，Key B 发起 | B 返回 429 `tenant_budget_exceeded`、零 attempt、`hits` 不增；租户 `budget_remaining_micro_usd="7"`；A 结算后 B 可按 207 边界通过 |
| AC-1.3 | 扩展现有 `meteringBoundViolation`：上游回报超界后 `model_bounds` 被删除；再发带 `max_tokens:100` 的请求 | 503 `trusted_bound_required`、零派发、同 ID `rejected`；证明请求自带参数不被当作可信上界（该行为是保留语义，不需新规则） |

### 4.2 AC-2 同 Key 竞争最多一个进入上游，不同 Key 无全局串行

| AC | 用例与步骤 | 必须断言 |
|---|---|---|
| AC-2.1 | `TestMeteringBudgetChatCompetition` 子用例 `ordinary`：Key 预算 200；关闭起跑门后 5 个普通聊天同时发起 | 恰好 1 个 200、4 个 429 `key_budget_exceeded`，请求 ID 互不相同；拒绝方同 ID 无 attempt 且 `hits` 只增 1；在途快照 `Calls=1,Concurrency=1,Reserved=200,Fee=0`；释放后唯一请求成功、`hits=1`、`charge_entries` 1 条、fee 7；最终 `Fee=7,Reserved=0`，不超预算 |
| AC-2.2 | 子用例 `stream`：同上，但 5 个 `stream:true`；上游在写出前阻塞并计数 | 恰好 1 个进入；4 个 429 且零派发；释放后唯一请求返回 200 SSE（含 `data:` 与 `[DONE]`）、只结算一次（fee 7）、无第二次上游请求；在途 `Reserved=200` |
| AC-2.3 | `TestEmbeddingsBudgetCompetition`：向量 Key 硬预算 120；5 个真实并发 `/v1/embeddings` | 恰好 1 个进入、4 个 429 `key_budget_exceeded`；在途 `Reserved=120,Concurrency=1`；释放后成功一次、fee 7、`Reserved=0`；余额按实际用量更新 |
| AC-2.4 | `TestEmbeddingsBudgetMixedCompetition`：同一 Key 预算 200；先把聊天模型收敛为单候选（`remote_model` 不变，价格/上界仍适用），再 5 个并发至少含普通聊天、流式聊天、Embeddings 各一 | 恰好 1 个 200、4 个 429 `key_budget_exceeded`；零额外派发；在途只允许 `Reserved=200`（聊天/流式）或 `120`（embeddings）之一，`Concurrency=1`；按胜者同 ID 查 alias 确认类型，并断言 `Fee=7`、未出现两种端点同时消耗同一笔不足余额 |
| AC-2.5 | `TestMeteringBudgetKeyIsolation`：Tenant 不设限；Key A 硬预算 207，Key B 无限；A 在途时发 A 第二个、并发发 B 两个 | A 第二个 429 `key_budget_exceeded`；B 两个同时进入上游（`entered` 两次），租户 `Concurrency=3,Reserved=200+200+200`；释放后全部完成，A fee 7、B fee 14，无跨 Key 请求级串行；拒绝不消耗 B 的额度 |

### 4.3 AC-3 终态结算/释放与不重复扣费

| AC | 用例与步骤 | 必须断言 |
|---|---|---|
| AC-3.1 | 复用 `TestMeteringTerminal*` 的成功/失败/未知/重复；新增 `TestMeteringBudgetTerminal/ordinary_cancel`：普通聊天已派发后客户端取消 | 取消后 `state=canceled`、`error_code=client_canceled`、attempts=1、`pending=1,Reserved=200,Concurrency=0`、`hits=1`（不重放）；预算 207 时剩余 7，第二个请求被拒；正式对账 3/4 后 fee 7、Reserved=0、剩余 200，后续请求通过；重复完成/迟到结果不追加账本（沿用既有终态测试） |
| AC-3.2 | 新增 `TestMeteringBudgetTerminal` 子用例 `stream_timeout`、`stream_eof_after_first_byte`、`stream_error_after_first_byte`；复用既有 SSE 成功/未知与取消 | 每个终态都断言状态与错误码（超时 `timeout/request_timeout`；首字节后 EOF/error chunk 为 `stream_interrupted`）、attempts=1、`pending=1,Reserved=200,Concurrency=0`、`hits=1`（已提交输出后不切换不重放）；预算 207 时剩余 7，后续请求被拒；对账后释放并可再次通过 |
| AC-3.3 | 复用 embeddings 成功/失败/取消；新增 `TestEmbeddingsBudgetTimeout`：整体超时 2s，上游阻塞 | 504、`state=timeout`、attempts=1、`pending=1,Reserved=48,Concurrency=0`、`hits=1`；预算 127 时剩余 79、下一请求被拒；对账 7/0 后 fee 7、Reserved=0、剩余 120，下一请求恰好通过；不重复扣费 |
| AC-3.4 | `TestMeteringBudgetFailover`：模型两候选；第一候选 503 无 usage，第二候选成功；Key 预算 414 | 准入预留 2×200=400；attempts=2、首个 unknown 持 200、第二个 fee 7；对账前 `charge_entries` 为两条（attempt1 fee 0、attempt2 fee 7），不因切换重复扣同一笔；剩余 207；对账首个 3/4 后追加一条 attempt1 的 7（fee 合计 14、Reserved=0、剩余 400），重放对账不追加，下一请求恰好准入；已开始输出后不切换沿用既有路由回归，不新增预算规则 |
| AC-3.5 | 复用既有 `TestMeteringTerminal*`（同 Idempotency-Key 409 同 ID）与 `TestMeteringUndispatched*`（迟到 Finish 不二次释放）；新增用例内对成功请求重放一次对账/幂等键 | 重放不改变终态、不追加 `charge_entries`、不重复释放或占用；拒绝者请求 ID 不重复 |

### 4.4 AC-4 重启恢复不静默清零、不永久占用

| AC | 用例与步骤 | 必须断言 |
|---|---|---|
| AC-4.1 | 扩展 `TestConsoleRealProcessCrashRecovery`：Setup 增加 Key 硬预算 207；真实子进程派发聊天并阻塞时 kill；同一数据目录重启 | 沿用现有断言（`process_interrupted`、pending 1、fee_reserved 200、concurrency 0）；新增 Key 额度剩余 `"7"`、重启后新聊天 429 `key_budget_exceeded` 且零派发；正式对账 3/4 后 fee 7、Reserved=0、剩余 200；关闭一次上游阻塞门后新聊天 200，最终 fee 14、Reserved=0；不手工改库 |
| AC-4.2 | 新增 `TestConsoleRealProcessEmbeddingsRecovery`：配置单候选 `kind=embeddings` 别名、价格/bounds、Key 预算 47；子进程派发 `/v1/embeddings` 并阻塞时 kill/restart | 请求 `process_interrupted`、attempts 保留、`pending=1,Reserved=48`、concurrency 0；剩余 −1；新 embeddings 被拒；对账 7/0 后 fee 7、Reserved=0、剩余 40；下一 embeddings 200；端点类型不被跳过或清零 |
| AC-4.3 | 新增 `TestConsoleRealProcessMixedRecovery`：聊天与 embeddings 同时派发并阻塞（Key 预算 240，Tenant 不限并发）时 kill/restart；另加不派发恢复用例（见下） | 两条都 `process_interrupted`，分别保留 200 与 48，合计 248；concurrency 0；对账聊天后仅聊天释放（fee 7 保留、embeddings 仍 pending/48，Reserved=48），对账 embeddings（7/0）后 Reserved=0、已结算 fee 14 保留、剩余 226；期间新聊天按 240 预算受约束，全部对账后 214 ≤ 240 可通过；不得出现“对账后费用归零”或“对账一个请求清零另一个/历史费用”。未派发用例：`admit` 后直接 `Close`/`Open`，恢复路径把 reserved 清零、`pending=0`、calls/rpm 保留 1、请求为 `process_interrupted`，不出现永久占用 |
| AC-4.4 | 固定入口仅本 Run 已登记的 `make verify-change`，按 `tests/change-rules.json` 选组，不新增额外固定门禁；保留回执；实现文档按 AC 编号记录用例与回执 | 见 §7 |

## 5. 测试基础设施改动（仅测试代码）

| 文件 | 改动 |
|---|---|
| `internal/relay/metering_regression_test.go` | 新增预算用例与 `meterContend`（可传路径/请求体/密钥，返回状态、ID、响应体）、“读取 `budget_remaining_micro_usd`”助手、close-once 释放；给受控上游增加模式：`8`=写出 `terminalChunk` 后 EOF（首字节后断流）、`9`=写出首 chunk 后错误 chunk、`10`=`/first/` 候选返回 503 预提交失败（用于切换预算用例） |
| `internal/relay/embeddings_test.go` | 新增 AC-2.3/2.4/3.3 用例；`vectorUpstream` 的非 embeddings 分支识别 `stream:true` 并输出合法 SSE（供混合竞争包含流式聊天）；复用现有 `resourceReceipt`/`vectorContend`/`rejectEvidence` |
| `internal/relay/console_process_test.go` | 抽取 `startRecoveryWorker`/停止（沿用现有 `-test.run` 子进程模式）；扩展聊天恢复；新增 embeddings 与混合恢复；新增未派发准入的 `Close`/`Open` 恢复用例；受控上游按 `/embeddings` 路径返回合法向量响应并支持 close-once 释放 |
| `tests/change-rules.json` | 不改：`internal/relay/*_test.go` 已归入 `go-relay`；若研发确需改生产文件，`accounting.go`/`store.go`/`console_storage.go` 已在 `relay-go-shared`，会追加 `browser-console-quick` |

不新增 Go 包、前端页面或浏览器旅程。受控上游继续显式标注“仅测试、非供应商证据”。

## 6. 失败处理、确定性与清理

- 所有“进入上游”等待都带 5s deadline；未到达即测试失败，不跳过、不用 sleep 替代。
- 拒绝判定以响应状态 + 同 ID 记录 + `hits` 为准；禁止只看状态码。
- 阻塞门/取消函数统一 close-once，`t.Cleanup` 中释放，避免 goroutine 泄漏与二次关闭。
- 真实监听端口用例在无法 bind 时按既有 `skipWithoutListener` 跳过，但实现文档必须记录“跳过不算通过”；固定主机验证与独立 QA 必须实际执行关键并发与恢复旅程。
- 恢复只用正式 `Open`/启动服务与 admin 对账接口，不修改数据库记录；对账重复提交必须验证不重复扣费。
- 并发用例的胜者在混合场景中可能属于任一类型：断言按胜者同 ID 查询 alias 后选择 200 或 120 的预留期望，不允许用固定 sleep 猜测顺序。
- `make verify-change` 对测试文件改动选择 `core`（format/vet/build）+ `go-relay`；若出现生产文件改动，按选测规则追加 `browser-console-quick`，并在回执中如实记录。

## 7. 验证、交接与 AC 对应

- 固定入口：仅本 Run 已登记的 `make verify-change`（必要时 `VERIFY_CHANGE_BASE=origin/main`），按项目 `tests/change-rules.json` 自动选组；不新增额外固定门禁、不追加自定义命令批次。保存 `verification_receipt` 的 `state.json`/`verify.log`；实现文档 `development/implementation.md` 按 AC-1.1～AC-4.4 记录用例名、实际命令、退出码、真实 HTTP 是否执行、失败/跳过如实记录。
- 架构审查与独立 QA 保持原顺序；独立 QA 亲自复验关键并发（AC-2）、取消/断流（AC-3.1～3.3）和重启恢复（AC-4.1～4.3），不得只读实现文档。
- 本设计不产生 PR、Issue 回写或部署；平台负责提交与关闭范围。

## 8. 架构核对

已核对 `architecture.json`：`source_roots` 覆盖 `cmd`、`internal`、`web`，`internal/relay/*.go` 归属 `relay`（`allow:[]`），`**/*_test.go` 明确排除；本次改动全部是 `internal/relay/*_test.go` 的测试与既有夹具扩展，不新增包、不新增跨模块依赖、不改变生产接口或数据边界，因此**不更新 architecture.json**，也不改 `.harness/archcheck` 与 `docs/engineering/architecture-checks.md`。架构审查仍按流水线独立执行；规则通过不代表产品验收通过。

## 9. 风险与开放问题

- **保守预留**：聊天按候选上界预留、embeddings 按 3×输入上界预留，均高于单次实际费用；验收只要求不超支与按实际用量结算，不要求预留等于实际费用。
- **未知 embeddings 持有 48**：准入只预留输入上界（三候选 120 / 单候选 40），未知终态按既有结算口径持输入+输出 48（既有测试已固化）。若并发/恢复用例暴露实现竞态，修复仅限准入预留、结算与恢复路径（`admit`/`settleAdmission`/`recoverConsole`），不得改动费率、价格、路由、API 或 schema。
- **混合胜者类型不确定**：混合竞争与恢复的断言必须依据同一请求 ID 的实际类型选择期望值，不能假设必然由某端点胜出。
- **进程测试成本**：新增两条真实进程恢复用例会拉长 `go-relay`；使用临时目录、临时端口与 close-once，不与其他用例共享状态。
- **沙箱监听限制**：真实端口用例可能被跳过；跳过不算通过，由固定主机验证与独立 QA 补齐。
- 无待用户澄清的产品边界；无需求缺口需要退回。

## 10. G2 自查

- 状态：`Ready for Development`，仅表示设计可实现，不是功能验收或独立 QA 结论。
- 范围：AC-1.1～AC-4.4 逐条有确定用例、预算标定与可观察断言；D1～D6 一一对应，未扩入新计费能力、视频端点或前端页面。AC-4.3 的“预算占用归零”已明确为在途/待对账预留归零、已结算费用保留，余额按预算减已结算费用计算；对账单个请求只释放该请求预留。
- 验证入口：仅使用本 Run 已登记的 `make verify-change` 并按项目选组，不新增额外固定门禁。
- 责任边界：复用既有准入/结算/恢复与受控上游资产；预期零生产改动；若需修复，边界限定在预算/预留/释放/恢复，保持既有成功与计费边界。
- 质量属性：确定性并发（门/超时/零派发/同 ID 证据）、恢复不依赖改库、真实端口证据与跳过如实记录。
- 架构：`architecture.json` 与本变更一致且无需更新；测试落在既有选测分组。
- 未决：无。可沿 `development` 交研发实现用例并运行固定验证。
