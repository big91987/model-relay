# 独立验收报告（执行 10 复验）：Issue #190 单候选 SSE 中断后的冷却与可执行重试

- 日期：2026-12-05
- Run：`7f14c4491864fb8a8a034072a2691a01`；节点 qa；执行 10
- 仓库 / 分支：`big91987/model-relay` / `workflow/7f14c4491864fb8a8a034072a2691a01`
- 基线：`1a7dce999829f6f65160acab1fd07d1e927a753e`（main）
- 送审候选：`a7344ebdf59798751c320417341c2ad7e6900e82`（父提交即基线；8 个改动文件）
- 工作区：8/8 送审文件与候选逐字节一致（SHA-256 逐一比对）
- 固定回归回执：`test-results/verification/20261205T081829Z-421408178`（tests 节点执行 6，`make verify-change`，exit 0）
- 架构 / 代码审查回执：`harness-output/review.json`（code_review 节点执行 7，base/candidate 同上）
- **结论：Go（验收通过）**。AC-1～AC-5 均 Pass；P0–P3 缺陷 0；无需要回研发的阻塞。

## 0. 本轮复验缘起

上一轮（`qa/execution-08`）的验收结论为通过，但 `qa_check` 以“附件类型不可发布”为由拒收了 `error-code-lookup.mjs`（exit 10），未进入人工确认。该问题是**证据打包格式**问题，不是产品缺陷：候选、回执和产品代码均未变化。

本轮重新执行独立验收，重新实测可在本会话运行的关键检查，并按可发布文件类型归档：词典检查源码改存为 `.mjs.txt`，其余证据为 `.md` / `.log` / `.txt` / `.json`。本轮不覆盖、不移动 `execution-08` 的既有文件。

## 1. 结论摘要

单候选（或全部候选仅因冷却不可用）的生成请求，在冷却窗口内于触达上游前返回 `503` + `error.code=upstream_cooling` + 整数秒 `Retry-After`；冷却到期被动恢复，无需人工清除。已开始的流不重放、不自动重试：窗口内拒绝不产生上游尝试、用量或费用，首条记录保持 `stream_interrupted` 且只对应一次上游调用。相邻场景（健康次候选、协议错误、客户端取消、永久不可用、正常流）行为可区分。

本轮独立实测：5 个进程内冷却用例 `-race` PASS；2 个定向检查（`Retry-After` 递减与响应信封 ID 一致性、永久不可用优先于冷却历史）`-race` PASS；`go run ./tests/errorcodes` exit 0；管理台词典检查通过。同版本宿主固定入口回执复核：7 个新增冷却用例（含 2 个真实 TCP 用例）在 `-race` 下全部 PASS，四个选测分组 exit 0。QA 沙箱禁止本地端口绑定，2 个真实 TCP 用例未在本会话复跑，已单列为环境限制并以同版本宿主回执替代，见 §4、§5。

## 2. 版本与送审一致性

| 项目 | 事实 | 证据 |
|---|---|---|
| 基线 | `1a7dce9`（main HEAD） | prepare 回执、tests 回执 `base_commit`、`review.json` base |
| 候选 | `a7344eb`，父提交 `1a7dce9`，8 个改动文件 | `git diff --stat 1a7dce9 a7344eb` |
| 候选完整 | 8 个文件均在候选 tree 中（4 个产品/测试改动 + 3 份任务文档 + README） | `git cat-file -e a7344eb:<path>` 全部命中 |
| 候选与工作区 | README、`routed_proxy.go`、`routing.go`、`error-codes.ts`、新增测试、requirements/design/implementation 全部 SHA-256 相同 | 逐文件 `git show a7344eb:<path> \| shasum -a 256` 对比 |
| 回归输入稳定 | `source_unchanged=true`、`candidate_unchanged=true`，working_tree_sha256 `4d3306d…` 前后一致；changed_files 与本单 8 文件一致 | 回执 `state.json` |
| 回执完整性 | verify.log 1,128,495 B，sha256 `623fe2f…` 与 `state.json.log_sha256` 一致，未截断 | `shasum -a 256`、`stat` |
| 审查输入稳定 | `source_unchanged=true`，`model_batches 1/1 complete`，`architecture_model_status=no_findings` | `code-review-receipt.json` |

本轮新增的 `qa/execution-08`、`qa/execution-10` 文档与 `test-results/` 属于验收证据/运行材料，不属于产品源码；上述回执是针对同一候选产品树的同版本证据。产品与测试文件未在回执生成后改动。

## 3. 验收清单（AC 原文要点 → 实际断言 → 证据 → 结论）

### AC-1 窗口内返回可执行的重试信息 — **Pass**

- 原文要点：受控 HTTP 上游在 `[DONE]` 前中断已开始的 SSE 后，下一条请求返回 `503`、`error.code=upstream_cooling`、`Retry-After` 为整数秒且 ≥1、与剩余冷却一致；`X-Request-ID` 与响应体 `request_id` 指向第二条新 `rejected` 记录；尝试数 0、无用量费用；上游总共只收到第一条的一次调用。
- 实际断言：
  - `TestStreamCooldownRealHTTPRetryContract`（真实 TCP，宿主回执 PASS）：上游实际 `Hijack` 并 `SetLinger(0)` 关闭已提交的连接；第二条 `503`/`upstream_cooling`、`Retry-After=10`、新 Request ID、`calls==1`；第二条记录 `rejected`、0 尝试、`Total=nil`、`SuccessfulUpstream=nil`，路由决策含 `cooling` + `cooldown_until`。
  - 本轮定向检查 `TestQA08CoolingRetryAfterCountsDownAndEnvelopeIdentity`（`-race` PASS）：+4s 时 `Retry-After=6`、+7s 时 `=3`；响应体 `request_id` 非空、等于 `X-Request-ID`、且不等于首条 ID；恢复时上游总调用 2 次。
  - 进程内 `TestStreamCooldownWindowAndPassiveRecovery`（本轮 `-race` PASS）：窗口内 `503`/`upstream_cooling`/`Retry-After=10`，记录 `rejected`、0 尝试、`Total=nil`。
- 证据：`tests-receipt-excerpt.log`、`qa10-directed-check.log`、`cooldown-inprocess.log`、`qa10_temp_retryafter_test.go.txt`
- 反例敏感性：若实现只返回笼统 `503 upstream_unavailable`，错误码断言失败；若复用首条请求 ID，`request_id==header` 且 `header != firstID` 失败；若窗口内再次调用上游，`calls==1` 失败。仅“有 503 和 Retry-After 头”不足以通过，错误码、记录状态与调用计数同时被断言。

### AC-2 不回放、不重复调用或计费 — **Pass**

- 原文要点：窗口内再次请求仍 `503 upstream_cooling` 且剩余秒数不增加；上游调用计数不变、无自动重发；首条保持中断终态，用量只记录一次，不被拒绝改写。
- 实际断言：
  - 真实 TCP 用例（宿主回执）：第三次请求仍 `503`、`Retry-After=10`、`calls==1`；等待 20ms 且无客户端请求时断言 `calls` 仍为 1（无自动重发）；首条记录仍 `stream_interrupted`、1 次尝试、`Total=nil`、成功上游为空。
  - 进程内用例（本轮）：第三次 `503`、`Retry-After=10`、`calls==1`；首条记录未被拒绝改写。
  - 定向检查（本轮）：同一窗口内 `Retry-After` 由 6 降到 3（不增加）；到达截止时刻即恢复成功，证明冷却拒绝没有写入新冷却或延长窗口。
- 证据：同 AC-1
- 反例敏感性：若拒绝路径自动重发，`calls` 会增加；若拒绝重置冷却，截止时刻恢复请求仍会被拒。两条断言分别覆盖“重复调用”和“重复计费窗口延长”。

### AC-3 冷却到期被动恢复与正常流 — **Pass**

- 原文要点：截止前仍拒绝，截止后被正常受理；恢复请求对上游恰好一次调用，客户端收到增量与终止，记录成功；新 Request ID，不重放首条内容；无需重启或人工清除。
- 实际断言：
  - 进程内用例（本轮）：+9s 仍 `503`、`Retry-After=1`；+10s `200`、无 `Retry-After`、正文含 `recovered` 与 `[DONE]`、不含首条 `controlled`；`calls==2`；记录 `success`、成功上游 1。
  - 真实 TCP 用例（宿主回执）：截止时刻 `200`，正文含 `recovered`/`[DONE]` 且不含 `controlled`；恢复记录 `success`、1 次尝试、`SuccessfulUpstream==1`、新 Request ID；`calls==2`。
- 证据：同 AC-1
- 反例敏感性：若冷却不被动恢复，+10s 仍为 503；若重放首条内容，正文出现 `controlled` 而失败；若复用首条 ID，`recoveredID != firstID/secondID` 失败。

### AC-4 可重试与不可重试、相邻失败类型可区分 — **Pass**

| 场景 | 实际断言 | 证据 | 结果 |
|---|---|---|---|
| 无可用候选（候选集为空） | `503 upstream_unavailable`、无 `Retry-After`、记录 `rejected`、0 尝试 | `TestStreamCooldownPermanentUnavailabilityHasNoRetryAfter`（本轮 `-race` PASS） | Pass |
| 唯一候选有冷却历史后被禁用 | `503 upstream_unavailable`、无 `Retry-After`、正文不含 `upstream_cooling`、记录 `rejected`、0 尝试 | 本轮定向 `TestQA08PermanentUnavailabilityWinsOverCoolingHistory`（PASS） | Pass |
| 主候选冷却、健康次候选 | 第二条 `200`、无 `Retry-After`、成功上游=2，两上游各 1 次调用 | `TestStreamCooldownHealthySecondaryCandidateIsNotRejected`（本轮 PASS） | Pass |
| 协议错误 | 畸形 SSE → `stream_interrupted`/`upstream_protocol_error`，不冷却；随后请求 `200`，`calls==2` | `TestStreamCooldownProtocolErrorDoesNotCool`（本轮 PASS） | Pass |
| 客户端取消 | 真实 HTTP 取消已开始流 → 记录 `canceled`；随后请求 `200`、无冷却拒绝、无 `Retry-After`，`calls==2` | `TestStreamCooldownClientCancelDoesNotCool`（宿主回执 PASS，本轮沙箱无法绑定端口） | Pass（同版回执） |
| 正常单候选流 | `200`、无 `Retry-After`、`[DONE]` 送达、记录 `success`、1 次尝试 | `TestStreamCooldownNormalStreamHasNoRetryAfter`（本轮 PASS） | Pass |

- 静态复核：`beginAttempt` 的判定顺序 `disabled_model → configuration_changed → disabled_upstream → disabled_candidate → credential_missing → cooling` 保证永久不可用候选不会贡献 `coolingUntil`；只有通过全部非冷却检查的候选才计入最早恢复时间。`routedProxy` 仅在“尚未尝试任何上游”且请求未超时/未取消时设置 `Retry-After`；结果被重写为 timeout 或 storage 失败时显式删除该头。
- 证据：`cooldown-inprocess.log`、`qa10-directed-check.log`、`qa10_temp_permanent_test.go.txt`、`tests-receipt-excerpt.log`

### AC-5 既有记录与诊断保持 — **Pass**

- 原文要点：每条请求独立记录，状态/错误码/尝试数/用量/Request ID 一致；冷却拒绝为 `rejected`；管理台错误码字典有中文说明、不显示未知错误，并通过 `tests/errorcodes`；既有“已开始流不切换/不重放”断言继续成立。
- 实际断言/证据：
  - 各用例均以 `X-Request-ID` 读取独立记录，断言 `rejected`/`stream_interrupted`/`canceled`/`success`、尝试数、成功上游与 `cooling`+`cooldown_until` 决策。
  - 本轮独立运行 `go run ./tests/errorcodes`：exit 0，`error code coverage: 134 codes`。
  - 本轮独立词典检查：`upstream_cooling` → “上游服务暂时冷却，请按 Retry-After 稍后重试”；未知码回退“未知错误（code）”；字典共 225 条（含前端/历史条目，服务端覆盖门禁为 134 条）。
  - 全量 `./internal/relay` `go test -race` 在宿主回执中 PASS（含既有“已提交流不重放”断言）；`browser-console-quick` 390/1280/1440 三视口 `result=passed`。
- 证据：`errorcodes.log`、`error-code-lookup.log`、`error-code-lookup.mjs.txt`、`tests-receipt-excerpt.log`

## 4. 本轮执行记录

### 4.1 本轮独立实测（本会话）

| 检查 | 结果 | 证据 |
|---|---|---|
| `go test -race -run 'TestStreamCooldownWindowAndPassiveRecovery\|…\|TestStreamCooldownNormalStreamHasNoRetryAfter' ./internal/relay` | 5 个进程内用例全部 PASS（31.2s） | `cooldown-inprocess.log` |
| 恢复定向检查 `TestQA08*`（运行后删除临时 `.go`，源码归档为 `.txt`） | 2 个检查 PASS（13.9s），含 Retry-After 6→3、正文/头部 ID 一致、截止恢复、永久不可用优先 | `qa10-directed-check.log`、`qa10_temp_*.go.txt` |
| `go test -race -run 'TestStreamCooldownRealHTTPRetryContract\|TestStreamCooldownClientCancelDoesNotCool'` | 本会话被沙箱拒绝：`listen tcp 127.0.0.1:0: bind: operation not permitted`；环境限制，非产品失败 | `real-tcp-sandbox-blocked.log` |
| `go run ./tests/errorcodes` | exit 0，134 codes | `errorcodes.log` |
| `node --no-warnings` 读取 `web/src/shared/error-codes.ts` | exit 0，中文说明与未知码回退正确 | `error-code-lookup.log` |

临时 `.go` 检查文件在运行后已删除，`git status` 仅剩本单送审文件与运行文档；工作区产品代码仍与候选一致。失败/受限日志按原样保留并标注原因。

### 4.2 同版回执复核（复用）

`test-results/verification/20261205T081829Z-421408178`（tests 节点执行 6）：

- 选测分组：core（format-check/vet/build）、node-react-components（`make console-test`，含 `tests/errorcodes`）、browser-console-quick（390/1280/1440 全 passed）、go-relay（`go test -race -count=1 ./internal/relay`，1411s，PASS）。
- 7 个新增冷却用例在该 `-race` 运行中全部 PASS，包括真实 TCP 的 `TestStreamCooldownRealHTTPRetryContract` 与 `TestStreamCooldownClientCancelDoesNotCool`。
- `GATE_END exit=0 cancelled=false failed_commands=0`；回执前后 `source_unchanged=true`，日志 sha256/字节数与 `state.json` 一致。
- 真实供应商分组（seedance/speech 系列）均 `not_run` / `private_config_absent`，本单不冒充供应商验证。

`harness-output/review.json`（code_review 节点执行 7）：base/candidate 同上，`architecture_model_status=no_findings`，`model_batches 1/1 complete`，`findings/regressions/advisories/unresolved` 均为 0，`tool_exit_codes.archcheck=0`。基线发现为 0，无待处置项；模型盘点已完成，不属于“盘点未完成”。`architecture-disposition.json` 记录 `findings=[]`、`static_regressions=0`。

## 5. 未执行与环境限制

| 项 | 状态 | 原因 / 替代证据 |
|---|---|---|
| 2 个真实 TCP 冷却用例的本会话复跑 | Blocked（QA 沙箱） | 沙箱关闭本地端口绑定（`sandbox.network.allowLocalBinding=false`），`net.Listen` 返回 EPERM。替代证据：同版本宿主固定入口回执在 `-race` 下两条均 PASS（`tests-receipt-excerpt.log`），且候选一致性、日志哈希已独立复核；用例源码已审阅（真实 `Hijack`+`SetLinger(0)` 中断已提交连接，随后用真实 HTTP 发新请求）。 |
| 真实供应商联调 | Not Run | 需求明确排除；受控上游仅为测试夹具。 |
| 界面视觉/交互验证 | Not applicable | 本单无界面视觉或交互变化，仅错误码词典文案与 HTTP 响应头契约；`browser-console-quick` 三视口通过记录在回执中。 |

## 6. 缺陷与残余风险

- 缺陷：无（P0–P3 均为 0）。
- 残余风险（已接受的设计边界，不阻塞）：
  1. `Retry-After` 是选择时快照，并发 `observe` 可能推后冷却，客户端按该值重试仍可能收到新的冷却拒绝；契约只承诺“到该时间后候选重新参与路由”，不承诺上游届时成功。设计 §3 已声明。
  2. 冷却确定性依赖受控时钟测试；真实 30 秒墙钟未单独跑长时用例，默认值与冷却逻辑未改，风险低。
  3. 真实供应商未验证（Not Run）。

## 7. 反例检查记录

| AC | 若需求结果未达成，断言是否仍能通过？ | 结论 |
|---|---|---|
| AC-1 | 不能：同时要求 `error.code=upstream_cooling`、`Retry-After≥1`、新 ID 且正文 ID 一致、`calls==1`、记录 `rejected`/0 尝试 | 未放水 |
| AC-2 | 不能：要求窗口内剩余秒数不增、截止时刻可恢复、`calls` 恒为 1、首条记录不改写 | 未放水 |
| AC-3 | 不能：要求截止前仍 503、截止后 200、正文含 `recovered` 且不含 `controlled`、`calls==2`、成功记录新 ID | 未放水 |
| AC-4 | 不能：永久不可用要求无 `Retry-After` 且 `upstream_unavailable`；健康次候选要求 200；协议错误/取消要求后续 200 且 `calls==2` | 未放水 |
| AC-5 | 不能：错误码门禁 fail-closed；词典检查区分已知/未知码；记录字段逐项断言 | 未放水 |

## 8. Go / No-Go 与交接

- 判定：**Go（验收通过）**。AC-1～AC-5 均有可复现证据；无未关闭 P0/P1；固定入口与架构/代码审查同版本通过；真实 TCP 缺口已用同版本宿主回执替代并在 §5 明示。
- 阶段边界：只证明“保留现有冷却 + 窗口内可执行重试信息”的契约；不改变冷却时长、多候选语义、计量与并发限额行为。
- 交接：目标 `qa_check`，进入人工确认。本轮 artifacts 均为可发布类型（`.md`/`.log`/`.txt`/`.json`），不含 `.mjs` 等被拒类型。

## 9. 证据索引（本目录）

| 文件 | 内容 |
|---|---|
| `acceptance-report.md` | 本报告 |
| `cooldown-inprocess.log` | 本轮 5 个进程内冷却用例 `-race` PASS |
| `qa10-directed-check.log` | 本轮 2 个定向检查 PASS |
| `qa10_temp_retryafter_test.go.txt` | 定向检查源码（复跑时恢复为 `internal/relay/qa10_temp_retryafter_test.go`） |
| `qa10_temp_permanent_test.go.txt` | 定向检查源码（复跑时恢复为 `internal/relay/qa10_temp_permanent_test.go`） |
| `tests-receipt-excerpt.log` | 固定入口回执脱敏摘录：选测、7 条冷却用例 PASS、三视口浏览器套件、GATE_END、回执哈希 |
| `real-tcp-sandbox-blocked.log` | 本会话真实 TCP 用例的沙箱绑定失败原样记录（环境限制） |
| `errorcodes.log` | `go run ./tests/errorcodes`：134 codes，exit 0 |
| `error-code-lookup.log` | 管理台词典对 `upstream_cooling` 的解析与未知码回退 |
| `error-code-lookup.mjs.txt` | 词典检查源码（复跑时复制为仓库根目录 `error-code-lookup.mjs`） |
| `code-review-receipt.json` | 架构/代码审查回执（0 findings / 1 of 1 model batch） |
| `architecture-disposition.json` | 架构盘点处置明细（changed_paths、findings=[]） |
