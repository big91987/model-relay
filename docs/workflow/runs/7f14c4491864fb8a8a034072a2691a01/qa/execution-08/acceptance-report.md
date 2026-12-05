# 独立验收报告：Issue #190 单候选 SSE 中断后的冷却与可执行重试

- 日期：2026-12-05
- Run：`7f14c4491864fb8a8a034072a2691a01`；节点 qa；执行 8
- 仓库 / 分支：`big91987/model-relay` / `workflow/7f14c4491864fb8a8a034072a2691a01`
- 基线：`1a7dce999829f6f65160acab1fd07d1e927a753e`（main）
- 送审候选：`a7344ebdf59798751c320417341c2ad7e6900e82`（父提交即基线；含且仅含本单 8 个改动文件）
- 工作区：与候选逐字节一致（8/8 文件已比对）；未提交改动 = 本单改动 + 本 Run 文档
- 固定回归回执：`test-results/verification/20261205T081829Z-421408178`（tests 节点执行 6，`make verify-change`，exit 0）
- 架构 / 代码审查回执：`harness-output/review.json`（code_review 节点执行 7，base/candidate 同上）
- 验收模式：短轮复验（单一行为契约修复，上轮证据不适用于本单）
- **结论：Go（验收通过）**。P0/P1 为 0，未发现需要回研发的缺陷；真实供应商状态仍为 Not Run（需求明确排除，受控上游仅作夹具）。

## 1. 结论摘要

单候选（或全部候选仅因冷却不可用）的生成请求，在冷却窗口内现在于触达上游前返回 `503` + `error.code=upstream_cooling` + `Retry-After`（整数秒、向上取整、下限 1）；已有健康候选、永久不可用、协议错误、客户端取消、正常流均维持既有行为。已开始流仍只对应一次上游调用，窗口内拒绝不产生尝试行、用量或费用，冷却到期被动恢复，不需要人工清除，也不重放旧流。

本轮独立运行了 5 个进程内用例与 2 个针对 AC-1/AC-4 缺口的定向检查（均 `-race` 通过），并复核了同版本宿主回归回执：7 个新增冷却用例（含 2 个真实 TCP 用例）在 `go test -race` 下全部通过，固定入口四个分组（core、node-react-components、browser-console-quick、go-relay）均 exit 0。本 QA 沙箱禁止本地端口绑定，两个真实 TCP 用例未能在本会话复跑，已按环境阻塞单列，并用同版本宿主回执作为替代证据。

## 2. 版本与送审一致性

| 项目 | 事实 | 证据 |
|---|---|---|
| 基线 | `1a7dce9`（main HEAD） | prepare 回执、tests 回执 base_commit、review.json base |
| 候选 | `a7344eb`，父提交 `1a7dce9`，8 个改动文件 | `git log -1 a7344eb`、`git diff --stat 1a7dce9 a7344eb` |
| 候选与工作区 | README、routing.go、routed_proxy.go、error-codes.ts、3 份任务文档、新增测试文件全部逐字节一致 | 逐文件 `cmp`（`/dev/fd` 受限，改用临时副本） |
| 回归输入稳定 | `source_before == source_after`（working_tree_sha256 `4d3306d…`），`candidate_unchanged=true`，changed_files 与本单一致 | `test-results/.../state.json` |
| 回执完整性 | verify.log 1128495 B，sha256 `623fe2f…` 与 state.json 一致，未截断 | `shasum -a 256` 对比 |
| 审查输入稳定 | `source_unchanged=true`，model_batches 1/1 complete，findings/regressions/advisories/unresolved 均为 0 | `code-review-receipt.json` |

结论：自动化回归、架构/代码审查与本次 QA 针对同一候选，未发现基线失配。

## 3. 验收清单（AC 原文 → 实际断言 → 证据 → 结论）

### AC-1 窗口内返回可执行的重试信息 — **Pass**

- 原文要点：受控 HTTP 上游中断已开始 SSE 后，下一条请求返回 `503`、`error.code=upstream_cooling`、`Retry-After` 为非负整数且 ≥1、与剩余冷却一致；`X-Request-ID` 与响应体 `request_id` 指向第二条新 `rejected` 记录；尝试数 0、无用量费用；上游总共只收到第一条的一次调用。
- 实际断言：
  - `TestStreamCooldownRealHTTPRetryContract`（真实 TCP，宿主回执 PASS）：首条下游收到 `controlled` 帧、记录 `stream_interrupted`、1 次尝试、无成功上游；第二条 `503`/`upstream_cooling`、`Retry-After=10`、新 Request ID、上游调用计数仍为 1；第二条记录 `rejected`、0 尝试、`Total=nil`、路由决策含 `cooling` + `cooldown_until`。
  - 独立定向检查（本轮 `-race` PASS）：时钟推进 4s/7s 时 `Retry-After` 分别为 `6`/`3`；响应体 `request_id == X-Request-ID ≠` 首条 ID。
  - 静态复核：`serveGeneration` 用同一 `record.ID` 设置 `X-Request-ID` 和调用 `failure(..., id)`，响应体 `request_id` 与头一致由构造保证。
- 证据：`tests-receipt-excerpt.log`（7 条 `PASS: TestStreamCooldown*`）、`qa08-directed-check.log`、`qa08_temp_retryafter_test.go.txt`
- 反例敏感性：若实现只返回笼统 `503 upstream_unavailable` 或复用旧请求 ID，断言分别因错误码不符、`secondID==firstID` 失败；若窗口内再次调用上游，`calls.Load()==1` 失败。

### AC-2 不回放、不重复调用或计费 — **Pass**

- 原文要点：窗口内再次请求仍为 `503 upstream_cooling` 且剩余秒数不增加；上游调用计数不变、无自动重发；首条记录保持中断终态、用量只记录一次、不被拒绝改写。
- 实际断言：
  - 真实 TCP 用例：窗口内第三次请求仍 `503`、`Retry-After=10`、`calls==1`；等待 20ms 无客户端请求时断言无自动重发；首条记录仍 `stream_interrupted`、1 次尝试、`Total=nil`、无成功上游。
  - 独立定向检查：同一冷却窗口内 `Retry-After` 由 6 降到 3（不增加）；到截止时刻恢复成功，证明窗口内拒绝没有延长冷却（若拒绝路径写入新冷却，恢复请求仍会被拒）。
- 证据：同 AC-1
- 反例敏感性：若拒绝路径触发重发或重置冷却，`calls` 计数与截止时刻恢复断言会失败。

### AC-3 冷却到期被动恢复与正常流 — **Pass**

- 原文要点：截止前仍拒绝，截止后被正常受理；恢复请求对上游恰好一次调用，客户端收到增量与终止，记录成功；新 Request ID、不重放首条内容；无需重启或人工清除。
- 实际断言（真实 TCP 用例）：截止前 1 秒 `Retry-After=1`；截止时刻 `200`、无 `Retry-After`、正文含 `recovered` 与 `[DONE]` 且不含首条 `controlled`；`calls==2`；恢复记录 `success`、1 次尝试、成功上游=1、新 Request ID。
- 证据：同 AC-1
- 反例敏感性：若冷却未被动恢复，截止时刻仍会 `503`；若复用首条内容，正文包含 `controlled` 断言失败。

### AC-4 可重试与不可重试、相邻失败类型可区分 — **Pass**

| 场景 | 实际断言 | 证据 | 结果 |
|---|---|---|---|
| 无可用候选 | `503 upstream_unavailable`、无 `Retry-After`、`rejected`、0 尝试 | `TestStreamCooldownPermanentUnavailabilityHasNoRetryAfter` | Pass |
| 唯一候选被禁用（且已有冷却历史） | `503 upstream_unavailable`、无 `Retry-After`、`rejected`、0 尝试、正文不含 `upstream_cooling` | 本轮独立定向检查 `TestQA08PermanentUnavailabilityWinsOverCoolingHistory` | Pass |
| 主候选冷却、健康次候选 | 第二条请求 `200` 成功、无 `Retry-After`，成功上游=2，两上游各 1 次调用 | `TestStreamCooldownHealthySecondaryCandidateIsNotRejected` | Pass |
| 协议错误 | 非法 SSE 帧 → `stream_interrupted`/`upstream_protocol_error`，不冷却；随后请求成功，`calls==2` | `TestStreamCooldownProtocolErrorDoesNotCool` | Pass |
| 客户端取消 | 真实 HTTP 取消已开始流 → 记录 `canceled`；随后请求 `200` 成功、无冷却拒绝，`calls==2` | `TestStreamCooldownClientCancelDoesNotCool` | Pass（宿主回执） |
| 正常单候选流 | `200`、无 `Retry-After`、记录 `success`、1 次尝试 | `TestStreamCooldownNormalStreamHasNoRetryAfter` | Pass |

- 静态复核：`beginAttempt` 的 `disabled_model → configuration_changed → disabled_upstream → disabled_candidate → credential_missing → cooling` 判定顺序保证永久不可用候选不会进入 `coolingUntil`，与 C3 一致。

### AC-5 既有记录与诊断保持 — **Pass**

- 原文要点：每条请求独立记录，状态/错误码/尝试数/用量/Request ID 一致；冷却拒绝为 `rejected`；管理台错误码字典有中文说明、不显示未知错误，并通过 `tests/errorcodes`；既有“已开始流不切换/不重放”断言继续成立。
- 实际断言/证据：
  - 各用例均以 `X-Request-ID` 读取独立记录，断言 `rejected`/`stream_interrupted`/`success` 与尝试数、成功上游、`cooling` + `cooldown_until`。
  - 独立运行 `go run ./tests/errorcodes`：exit 0，`error code coverage: 134 codes`（门禁 fail-closed，逐字面量与字典比对）。
  - 独立检查词典：`upstream_cooling` → “上游服务暂时冷却，请按 Retry-After 稍后重试”；未知码仍回退“未知错误（code）”。
  - 全量 `./internal/relay` `go test -race` 在宿主回执中 PASS（含既有提交后不切换/不重放断言）。
- 证据：`errorcodes.log`、`error-code-lookup.mjs`、`tests-receipt-excerpt.log`

## 4. 执行记录

### 4.1 独立实测（本会话）

| 命令 / 检查 | 结果 | 日志 |
|---|---|---|
| `go test -race -run 'TestStreamCooldown' ./internal/relay` | 5 个进程内用例 PASS；2 个真实 TCP 用例因沙箱 `listen tcp 127.0.0.1:0: bind: operation not permitted` 未执行（环境限制，非产品失败） | `cooldown-focused-race.log` |
| `TestQA08CoolingRetryAfterCountsDownAndEnvelopeIdentity`（临时定向检查，运行后删除） | PASS：Retry-After 6→3、body `request_id` 与头一致、截止恢复、上游 2 次调用 | `qa08-directed-check.log`、`qa08_temp_retryafter_test.go.txt` |
| `TestQA08PermanentUnavailabilityWinsOverCoolingHistory`（临时定向检查，运行后删除） | PASS：冷却历史 + 候选禁用 → `upstream_unavailable` 且无 `Retry-After` | `qa08-permanent-check.log`、`qa08_temp_permanent_test.go.txt` |
| `go run ./tests/errorcodes` | exit 0，134 codes | `errorcodes.log` |
| `go vet ./internal/relay/` | exit 0 | 无输出 |
| Node 词典查询 | `upstream_cooling` 命中中文，未知码回退“未知错误” | `error-code-lookup.mjs` |

临时 `.go` 检查文件运行后已删除，工作区恢复为送审候选；复跑说明见各 `.go.txt` 首部注释（恢复文件名即去掉 `.txt`）。

### 4.2 同版回执复核（复用）

`test-results/verification/20261205T081829Z-421408178`（tests 节点执行 6）：

- 选测分组：core（format-check/vet/build）、node-react-components（`make console-test`，28 files / 195 tests passed，含 `tests/errorcodes`）、browser-console-quick（390/1280/1440 全部 `BROWSER_CONSOLE result=passed`）、go-relay（`go test -race -count=1 ./internal/relay`，1411s，`PASS`）。
- 7 个新增用例在该 `-race` 运行中全部 PASS，包括 `TestStreamCooldownRealHTTPRetryContract`、`TestStreamCooldownClientCancelDoesNotCool`。
- `GATE_END exit=0 cancelled=false failed_commands=0`；`source_unchanged=true`、`candidate_unchanged=true`。
- 真实供应商分组（seedance/speech 系列）均为 `not_run` / `private_config_absent`，与本单要求一致，不冒充供应商验证。

`harness-output/review.json`（code_review 节点执行 7）：base/candidate 同上，`architecture_model_status=no_findings`，`model_batches 1/1 complete`，`findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`tool_exit_codes.archcheck=0`。架构基线发现为 0，无待处置项；模型盘点已完成，不属于“盘点未完成”。

### 4.3 文档契约（C6）

`README.md` 冷却段与并发限额段已与实现一致：冷却拒绝返回 `503 upstream_cooling` + `Retry-After`；并发限额仍不返回 `Retry-After`，并用一句话限定该说明仅适用于并发限额；明确已开始流不回放、不自动重试、重试须为新请求。

## 5. 未执行与环境限制

| 项 | 状态 | 原因 / 替代证据 |
|---|---|---|
| 两个真实 TCP 冷却用例的本会话复跑 | Blocked（本 QA 沙箱） | `bind: operation not permitted`（沙箱 `sandbox.network.allowLocalBinding` 关闭）。替代证据：同版本宿主固定入口回执在 `-race` 下两条均 PASS（`tests-receipt-excerpt.log`），且我独立复核了候选一致性与日志哈希 |
| 真实供应商联调 | Not Run | 需求/设计明确排除；受控上游仅为测试夹具 |
| 界面视觉/交互验证 | Not applicable | 本单无界面视觉或交互变化（仅错误码词典文案与响应头契约）；既有 `browser-console-quick` 三视口通过仍记录在回执中 |

## 6. 缺陷与残余风险

- 缺陷：无（P0–P3 均 0）。
- 残余风险（均为已接受的设计边界，不阻塞）：
  1. `Retry-After` 是筛选时快照值，并发 `observe` 可能推后冷却，客户端重试可能再次得到新的冷却拒绝；设计 §3.3 已声明该承诺边界，不构成重放或自动重试。
  2. 冷却确定性依赖受控时钟测试，真实 30 秒窗口的墙钟行为未单独跑长时用例；逻辑与默认值未改，风险低。
  3. 真实供应商未验证（Not Run）。

## 7. 质量趋势

- 本单为 Issue #190 首轮独立验收：新增 7 个自动化回归（含 2 个真实 TCP 用例）+ 2 个 QA 定向检查；未发现回归、复发或遗漏。
- 相对开发自述：开发标注为“待宿主执行”的两条真实 TCP 用例已在固定入口回执中通过；本 QA 另补了 `Retry-After` 递减、响应体 `request_id` 一致性和“永久不可用优先于冷却历史”三项此前未直接断言的证据。
- 自动化沉淀：新增用例已进入既有 `go-relay` 选择组；`tests/errorcodes` 门禁覆盖新错误码。

## 8. Go / No-Go

- 判定：**Go（验收通过）**。强制 AC-1～AC-5 均有可复现证据；无未关闭 P0/P1；固定入口与架构/代码审查同版本通过。
- 阶段边界：本单只证明“保留现有 30 秒冷却 + 窗口内可执行重试信息”的契约；不改变冷却时长、多候选语义、计量与并发限额行为；真实供应商能力不在本单范围。
- 交接：目标 `qa_check`，进入人工确认。

## 9. 证据索引（本目录）

| 文件 | 内容 |
|---|---|
| `acceptance-report.md` | 本报告 |
| `tests-receipt-excerpt.log` | 固定入口回执脱敏摘录：选测、7 条冷却用例 PASS、浏览器套件、GATE_END |
| `cooldown-focused-race.log` | 本会话 7 用例 `-race` 运行：5 PASS + 2 沙箱绑定失败 |
| `qa08-directed-check.log` | Retry-After 递减 / 信封 ID 一致性定向检查 PASS |
| `qa08-permanent-check.log` | 永久不可用优先于冷却历史定向检查 PASS |
| `qa08_temp_retryafter_test.go.txt` | 定向检查源码（复跑时恢复为 `internal/relay/qa08_temp_retryafter_test.go`） |
| `qa08_temp_permanent_test.go.txt` | 定向检查源码（复跑时恢复为 `internal/relay/qa08_temp_permanent_test.go`） |
| `errorcodes.log` | `go run ./tests/errorcodes` 输出（134 codes，exit 0） |
| `error-code-lookup.mjs` | 管理台词典对 `upstream_cooling` 的解析检查 |
| `code-review-receipt.json` | 架构/代码审查回执（0 findings / 1 of 1 model batch） |
| `architecture-disposition.json` | 架构盘点处置明细（changed_paths、findings=[]） |
