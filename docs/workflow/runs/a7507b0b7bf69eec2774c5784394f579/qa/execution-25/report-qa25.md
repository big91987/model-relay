# Issue #189 独立验收报告：明确 Embeddings 空输入字段与 RPM 重试时点

> 节点：QA（独立验收）；执行 25；日期 2026-12-05
> Run：`a7507b0b7bf69eec2774c5784394f579`；工作流版本 34
> 仓库/分支：`github.com/big91987/model-relay` / `workflow/a7507b0b7bf69eec2774c5784394f579`
> 候选：任务分支 head `cdb4442e19f72e6482f5f3852e60e2ca6edca74f` + 已暂存的整合结果（`MERGE_HEAD=f1b4105b6cadadb0f68eb8758dd300a6d46fb79c`）；审查候选 `e9d6c8f88153daa08381ea59c7ace11557474043`，二者工作树内容完全相同
> 验收模式：整合基线 `f1b4105` 上的短轮复验（失败/冲突关闭 + 受影响 AC + 公共门禁 + 架构复核）
> 结论：**Go**。AC-1～AC-6 均有同一候选的直接行为证据；无产品缺陷；固定回归退出 0；架构审查无新增发现。仅 1 项 P3 文档整洁观察（不影响产品与 AC）。

## 1. 结论摘要

本轮要确认的是：在把主线 `f1b4105`（含 #186 分层预算隔离、#195 上游冷却 `Retry-After`）合入任务分支后，Embeddings `input` 拒绝的 `error.param="input"`、tenant/key RPM 429 的 `Retry-After` 与同值 `error.retry_after_seconds`、按实际时钟折算不提前、窗口恢复后成功、另一把 Key 隔离，以及 #186 的按层待核实 503 和预算 429 的“无等待字段”边界，是否同时成立。

结论为 Go：6 条 AC 全部通过。固定回归 `make verify-change`（tests 执行 22）在同一内容上以退出码 0 跑完 `core`、`browser-console-quick`、`go-relay`，所有本期 `*ActualHTTP` 真实监听变体实际执行并通过；架构审查（执行 24）对审查候选 `e9d6c8f` 无发现、基线盘点和模型批次均完成。本节点独立复跑了进程内定向用例、错误码覆盖、架构检查，并用自建探针读取 AC-1～AC-4 的原始响应头/体，核对结果与固定回执一致。本沙箱不能监听本地端口，真实 HTTP 变体按原执行号复用主机回执，不以本节点跳过充当通过。

## 2. 被验版本与回执一致性

| 项 | 值 | 核对结果 |
|---|---|---|
| 分支 / 任务 head | `workflow/a7507b0b...` / `cdb4442e19f72e6482f5f3852e60e2ca6edca74f`（父 `1a7dce9`） | 与 prepare、tests、code_review 回执一致 |
| 整合基线 / merge-base | `f1b4105b6cadadb0f68eb8758dd300a6d46fb79c` / `1a7dce999829f6f65160acab1fd07d1e927a753e` | 与 prepare 回执 `integration_base` 一致；工作树为已暂存合并且无冲突标记 |
| 候选内容同一性 | 工作树索引 tree `ad179900a1c109c469036559cae499fd6c5d3eb0`；审查候选 `e9d6c8f` 的 tree 相同；tests 回执 `worktree_diff_sha256=22911e2e...` 由本节点从当前树重算得到同值 | 固定回归、架构审查、本 QA 轮为**同一内容**（`qa25-source-identity.txt`） |
| 固定回归（tests 执行 22） | `test-results/verification/20261205T102110Z-2983677027`，`gate_exit=0`，`failed_commands=0`，10:21:10Z–10:46:55Z | `source_before`/`source_after` 工作树哈希同为 `45628fb6...`；`source_unchanged=true`、`candidate_unchanged=true`；日志 sha256 与 `state.json.log_sha256` 相同 |
| 选测组 | `core`（format-check/vet/build）、`browser-console-quick`、`go-relay`；无 `outside_rules` | 三组均 exit 0；go-relay `ok model-relay/internal/relay 1142.306s` |
| 架构审查（执行 24） | base `f1b4105`、candidate `e9d6c8f`、`review_mode=incremental`、`changed_paths=4` | `architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`model_called=true`、`model_batches 1/1`、`archcheck` exit 0、`source_unchanged=true` |
| 架构独立复核 | `make architecture-check` → `{"status":"conformant"}`，exit 0 | 与审查回执一致；`architecture.json` 相对基线无改动 |
| 依赖 / 工具 | go1.27.4、node v26.13.0、playwright 1.59.1、chromium 147 | 来自固定回归 dependency-probe 与 state.json |
| 错误码覆盖 | `go run ./tests/errorcodes` exit 0，134 codes | 本节点独立执行；相对基线无新增必需条目（`qa25-errorcodes.log`） |

说明：执行 23 的架构审查曾因隔离仓缺少另一侧主干提交而失败（exit 20）；修订后执行 24 同时取得 base 与 candidate，基线存量盘点和模型批次均完成，因此本轮不存在“基线盘点未完成”的残留。旧 `report-qa8.md` 及其证据是整合前候选，保留原路径不动，仅作历史对照，不作为本轮通过依据。

## 3. 验收矩阵（AC 原文要点 · 实际断言 · 证据 · 结果）

结果类型：`API-E2E`=真实 HTTP（复用同一内容的主机回执）；`Contract`=生产 handler 契约（本节点独立进程内执行）；`QA-Probe`=本节点自建探针读取原始响应；`Static`=代码/文档审阅；`Receipt`=同版固定回执。

| ID | AC 原文要点 | 实际断言与结果 | 证据 | 结果 |
|---|---|---|---|---|
| **AC-1** | 经正式入口 `POST /v1/embeddings` 提交缺 `input`、`null`、空串、空数组、非字符串元素、token 数组；每次 400、`invalid_request`、`relay_error`、`param="input"`；`request_id` 与 `X-Request-ID` 一致；留 `rejected` 记录、零派发、RPM/TPM/费用不变 | 探针 8 类 `input` 情形全部 `400 / invalid_request / relay_error / param="input"`，`request_id` 与 `X-Request-ID` 同值，`hits_delta=0`，tenant/key 用量为零；`missing_model` 与白名单外字段不带 `param`；持久用例另断言 `rejected`、零 attempts。真实 HTTP 拒绝矩阵 15 个子用例全 PASS | QA-Probe `qa25-probe.log`（`QA25_INPUT`）；独立 `qa25-inprocess-ac1-5.log`（`TestEmbeddingsRejectsInProcess`）；主机回执 `qa25-regression-excerpt.log`（`TestEmbeddingsRejectsActualHTTP` PASS + 15 子用例） | **Pass** |
| **AC-2** | 同一 Key 提交合法单条与非空数组（≥2）向量请求，另发合法聊天；向量 200、`data` 条数与输入一致且 `data[i].index==i`、上游透传；聊天仍 200；响应不含新增字段；用量/计费口径不变 | 探针：单条 200、`data_count=1`、`indexes=[0]`；批量 200、`data_count=2`、`indexes=[0 1]`；两者头无 `Retry-After`、体无 `param`/`retry_after_seconds`；tenant/key 均为 `Calls:2 RPM:2 TPM:21 Fee:21`。持久用例逐字节比对受控上游成功体；全包含既有聊天成功回归 | QA-Probe `QA25_VALID`/`QA25_VALID_USAGE`；独立 `TestEmbeddingsContractInProcess`；主机回执 `TestEmbeddingsContractActualHTTP` PASS；全包聊天/计量回归 exit 0 | **Pass** |
| **AC-3** | 对 chat/embeddings × tenant/key 设 RPM=1，填满后 429 为对应 `*_rpm_exceeded`；`Retry-After` ≥1 整数、体字段同值、等于有效窗口结束−实际时钟上取整；拒绝零派发、不增用量；按秒数推进后成功，新分钟 RPM 重置、月 calls/费用保留 | 探针（向量 tenant）：429 `tenant_rpm_exceeded`，头 `30`、体 `30`，`wall=08:00:30`、`window_end=08:01:00`、`wall+30s==window_end`；用量与派发前后不变；推进 30 秒后 200，`Calls:2 RPM:1 TPM:7 Fee:14`。持久用例覆盖四组合并固定 30 秒；边界表 8 项（60/30/1/亚秒上取整/窗口前 1ns/窗口已过/实际超前/回拨 90 秒）；主机真实 HTTP 四组合 `real_http=true` 全 PASS | QA-Probe `QA25_RPM`/`QA25_RPM_RECOVERY`；独立 `TestRPMRetryWindowInProcess`、`TestRPMRetryAfterBoundary`；主机回执 `RPM_RETRY endpoint=... real_http=true` 四行 + `TestRPMRetryWindowActualHTTP` PASS | **Pass** |
| **AC-4** | 回拨场景：有效时钟领先实际时钟，取得 429 等待；`秒数−1` 重试仍 429、`等于秒数` 成功；第一把 Key 已用 RPM 不变；同租户第二把 Key 在拒绝期间成功且只增自身用量；共享聊天/向量口径不变 | 探针：回拨后 429 `key_rpm_exceeded`，头/体均 `90`，`wall=07:59:30`、`effective=08:00:30`、`window_end=08:01:00`；第二把 Key 在拒绝期间 200，仅 `Calls:1 RPM:1 TPM:7 Fee:7`，第一把不变；等待 89 秒仍 429（新等待 1 秒）、再 1 秒后 200；第一把恢复为 `Calls:2 RPM:1 TPM:7 Fee:14`，租户 `Calls:3 RPM:1 TPM:7 Fee:21`。持久用例同口径通过；主机真实 HTTP 变体 PASS | QA-Probe `QA25_ROLLBACK*`；独立 `TestRPMRetryRollbackInProcess`；主机回执 `RPM_RETRY_ROLLBACK ... seconds=90 early_retry=429 full_wait=200 second_key_isolated=true real_http=true` + `TestRPMRetryRollbackActualHTTP` PASS | **Pass** |
| **AC-5** | 既有 401/403/404/400 `unsupported_field`/413/非 RPM 429/502/503 状态与错误码不变；旧式客户端解析本期 400/429；错误码词典通过且无新增必需条目；README 与 R3 一致；真实 HTTP 集成实际执行、无跳过/弱化；既有回归全过 | 全包 `go test -race` 退出 0（含数百个既有错误/计量/控制台用例）；`assertLegacyEnvelope` 用只含 `message/type/code/request_id` 的结构解析 400/429；供应商 429 仍映射 502 `upstream_attempts_exhausted` 且无等待字段；calls/TPM/并发/预算/503 均断言无 `Retry-After`/`retry_after_seconds`/`param`；`go run ./tests/errorcodes` exit 0、134 codes；README 三档说明与 R3/R8 一致；本期净改动不触及 `web/`、`tests/errorcodes`、管理台错误映射 | 主机回执（`GATE_END exit=0`、`TestRPMUpstreamRateLimitNoWaitActualHTTP` PASS、`RPM_UPSTREAM_429 ... wait_fields=absent`）；独立 `qa25-inprocess-ac1-5.log`；`qa25-errorcodes.log`；README diff 审阅；`git diff f1b4105 -- web tests/errorcodes` 为空 | **Pass** |
| **AC-6** | 整合后待核实阻塞只落在 `feeBudgetScope` 选中层（租户硬预算优先，否则 Key 自身）；B 不受 A 影响；软预算/TPM 不触发；上述 503 与 budget 429 不带 `param`/`Retry-After`/`retry_after_seconds`；同一候选上 RPM 429 仍带等待字段；既有 #186 回归原样通过、未改数据库 | 独立执行 `TestPendingBudgetScope` 7 个子场景、`TestMeteringPendingScopeInProcess`（key_isolation/key_self_block/tenant_shared_and_reconcile/soft_budget_no_block/tpm_only_no_pending_block）、`TestMeteringHistoricalPendingScopeInProcess`、`TestMeteringBudgetKeyIsolationInProcess`、`TestMeteringBudgetTerminal/InFlight/ChatCompetition`、`TestMeteringWindowsInProcess` 全 PASS；日志保留按层码与两 Key 快照；负断言由 `assertNoWait`（含 `error.param` 缺失）覆盖 503 与 budget 429；同轮 RPM 等待用例同时通过；主机回执含对应 `*ActualHTTP` PASS | 独立 `qa25-inprocess-ac6.log`（`PENDING_SCOPE ... key_self_block=key_unbounded_usage_pending tenant_shared=tenant_unbounded_usage_pending`、`METERING_BUDGET_KEY_ISOLATION ... rejected_consumed=0`）；主机回执 `PENDING_REJECT`/`PENDING_SCOPE`/`TestMeteringPendingScopeActualHTTP` 等 PASS；代码审阅 `accounting.go` 冲突段 | **Pass** |

## 4. 合并冲突专项（R8/D7）

- `internal/relay/accounting.go`：`git diff f1b4105` 显示冲突段最终采用 #186 的 `feeBudgetScope(tenantLimit,keyLimit)` + `pendingFeeBlock` 按层判定，两个返回补第 4 个 `0`；HEAD 侧旧的租户级 `historical_usage_pending`/`unbounded_usage_pending` 已删除；`admitWith`/`admit` 的全部返回均为 4 值；`rpmRetryAfter(now, store.wallTime())` 只在 `tenant_rpm_exceeded`/`key_rpm_exceeded` 分支计算。`grep` 确认无冲突标记；`make vet`/`build` 与全包测试通过。
- `README.md`：并发限额段同时保留三档：并发拒绝无 `Retry-After`；上游冷却 503 按既有说明返回 `Retry-After`；仅 tenant/key RPM 429 返回 `Retry-After` + 同值 `error.retry_after_seconds`；calls/TPM/预算/上游 429 不带等待字段。Embeddings 小节改为存在入口、共享额度、`param="input"` 与合法单条/批量透传。
- 未发现“整体采用一侧”导致的行为丢失：#186 按层回归与本期 RPM/Embeddings 用例在同一候选、同一固定回执中同时通过。

## 5. 反例检查（AC 要求失败时断言是否仍会通过）

| AC 结论 | 若实现错误，现有断言是否失败 | 判定 |
|---|---|---|
| `input` 拒绝定位 `input` | 缺 `param`/值不是 `input`/非 `input` 拒绝误带 `param`，分别触发 `has_param`、`param` 相等、`unexpected param` 断言失败；状态码/错误码/`type`/ID 改变亦失败 | 断言有效 |
| 合法调用无新增字段且顺序正确 | 成功体出现 `param`/`retry_after_seconds`、头出现 `Retry-After`、`data` 条数或 `index` 错误均失败 | 断言有效 |
| RPM 等待秒数正确且不提前 | 若误用有效时钟做减法，回拨用例期望 90 而实际 ≤60 → 失败；未向上取整时亚秒/窗口前 1ns 用例失败；`wall+seconds < windowEnd` 失败；`秒数−1` 被放行触发 `early retry admitted` | 断言有效 |
| 仅 RPM 429 带等待字段 | calls/TPM/并发/预算/503/上游 429 均断言无头、无体字段、无 `param`；`retryAfter` 只由两个 RPM 码的 switch 产生 | 断言有效 |
| 旧式 SDK 兼容 | `assertLegacyEnvelope` 缺任一基础键或类型改变即失败；新增键存在不影响解析 | 断言有效 |
| #186 分层隔离共存 | 若机械采用 HEAD 侧旧租户级阻塞，`PENDING_SCOPE key_self_block` 会返回旧错误码 → 失败；若等待字段泄漏到 503，`assertNoWait` 失败 | 断言有效 |
| 恢复后成功 | 推进时钟后仍 429、用量未按新窗口重置、月 calls/费用丢失均失败 | 断言有效 |

未发现“AC 要求失败但断言仍会通过”的项。

## 6. 缺陷与观察

- **产品缺陷：无（P0–P3 均无）。** 无复发、无遗留待研发处理项。
- **非阻塞文档观察（P3，建议研发顺手修正）：** `development/implementation.md` 文件头仍写“执行 5 / 设计 4 / 需求 3”，而 §6 已完整记录执行 21 的整合实现与 AC-6 证据。内容不缺失、不影响产品、AC 与回执，人工确认时可忽略；若后续再改该文档，建议同步头部执行编号。

## 7. 未执行、受限与替代证据

| 项 | 状态 | 原因与替代 |
|---|---|---|
| 本节点亲自执行真实 HTTP 监听变体（`TestEmbeddingsRejectsActualHTTP`、`TestEmbeddingsContractActualHTTP`、`TestRPMRetryWindowActualHTTP`、`TestRPMRetryRollbackActualHTTP`、`TestRPMUpstreamRateLimitNoWaitActualHTTP`） | **Not Run（Blocked）** | QA 沙箱不允许本地端口监听：`listen tcp 127.0.0.1:0: bind: operation not permitted`，用例按既有 `skipWithoutListener` 跳过（`qa25-actualhttp-sandbox.log`）。替代证据为**同一内容**（worktree digest `22911e2e...` 重算一致）的主机固定回执：上述真实 HTTP 用例全部实际执行并 PASS，日志含 `real_http=true` 与真实响应头/体断言。本节点跳过的 5 项不写成通过。 |
| 真实供应商联调 | Not Run（非本期范围） | 本期为网关本地行为，受控上游足以证明；固定回执 `REAL_*` 私有组 `not_run reason=private_config_absent`，不冒充厂商证据。 |
| 界面视觉/交互 | Not Applicable | 本期净改动不触及 `web/`；固定回执 `browser-console-quick` 在 1280/1440/390 三视口 PASS（`BROWSER_CONSOLE ... result=passed`）。`visual_evidence=not_applicable`。 |
| 固定回执唯一 SKIP：`TestConsoleClockRecoveryWorker` | 与本单无关的既有跳过 | 不涉及本期 AC；除此之外无 SKIP/FAIL。 |
| `core`/`browser-console-quick` 重复执行 | 复用同版回执 | 同一候选内容，tests 执行 22 已实际执行；本节点不重复 25 分钟全量回归，改为定向复跑与探针补证。 |

## 8. 阶段边界

- 本期承诺：Embeddings `input` 本地拒绝的 `error.param="input"`；tenant/key RPM 429 的 `Retry-After` + `error.retry_after_seconds`；README 三档说明；#186 分层预算隔离共存。
- 明确不在本期：其他字段的 `param`、calls/TPM/并发/预算/上游 429 的等待信息、语音入口等待字段、UI 展示等待秒数、真实供应商验证。均未作为通过依据。
- 未改变权限、计费、限额结构、共享速率口径、数据库 schema 与前端；未修改数据库记录。

## 9. 环境恢复

- 本节点临时文件位于 Git 忽略的 `test-results/qa25-tmp/`（探针 overlay、TMPDIR、GOCACHE）；探针通过 `go test -overlay` 注入 `internal/relay/zz_qa25_probe_test.go`，未写入产品源目录，未修改候选。源码副本作为 `qa25_probe_test.go.txt` 归档，可复跑。
- 未使用用户配置上游、共享数据库或固定端口；`make architecture-check` 仅生成仓库已忽略的 `harness-output/`。无服务、任务或端口残留。
- 本轮结束时工作树仍为原有 145 个已暂存整合项 + 1 个 QA 文档目录；未覆盖、移动或删除 `qa8` 旧证据。

## 10. 质量趋势

- 相对整合前 QA 执行 8：候选内容因主线合入而实质变化，故重新完整验收 AC-1～AC-6，而非沿用旧结论；新增证据包括冲突处最终代码核对、AC-6 负断言、同一内容三回执一致性（固定回归/架构审查/QA）。
- 缺陷趋势：无新增、无复发。自动化沉淀：AC-1/2/3/4/5 进入既有 `go-relay` 真实 HTTP 与进程内用例，AC-6 以既有 #186 回归加负断言固定；未新增模块或测试分组。质量判断：提高（冲突面已由同一候选的多层证据封住）。

## 11. Go / No-Go

**Go。** AC-1～AC-6 均有同一候选的直接行为证据；无未关闭产品缺陷；固定回归、架构审查与独立复核一致。唯一 P3 为研发文档头部的执行编号整洁问题，不影响产品、AC、权限、计费或发布门槛。

## 12. 证据索引

| 文件（本目录） | 内容 |
|---|---|
| `report-qa25.md` | 本报告 |
| `qa25-regression-receipt.json` | 固定回归回执关键字段（三组命令、源哈希、选测、依赖） |
| `qa25-regression-excerpt.log` | 固定回归脱敏摘录：选测、组退出码、AC 用例 PASS、`RPM_RETRY`/`RPM_UPSTREAM_429`/`PENDING_*`、`GATE_END`、唯一 SKIP |
| `qa25-code-review-receipt.json` | 架构审查执行 24 回执摘录与基线处置说明 |
| `qa25-architecture-check.log` | 本节点独立 `make architecture-check`（conformant，exit 0） |
| `qa25-source-identity.txt` | 分支/head/base、候选 tree 与 digest 重算、文件哈希、mtime、三份回执一致性 |
| `qa25-probe.log` | 本节点探针：AC-1 逐类信封、AC-2 合法单条/批量、AC-3 RPM 头/体/窗口、AC-4 回拨与 Key 隔离 |
| `qa25-inprocess-ac1-5.log` | 本节点独立 `-race` 定向用例（AC-1～AC-5） |
| `qa25-inprocess-ac6.log` | 本节点独立 `-race` AC-6 分层预算回归与负断言 |
| `qa25-actualhttp-sandbox.log` | 本节点真实监听的沙箱跳过记录（EPERM，作受限说明） |
| `qa25-errorcodes.log` | `go run ./tests/errorcodes`（134 codes，exit 0） |
| `qa25_probe_test.go.txt` | 探针源码；复跑时恢复为 `internal/relay/zz_qa25_probe_test.go` 并用 `go test -overlay` 注入 |

复跑示例（探针）：

```sh
# overlay.json: {"Replace":{"<repo>/internal/relay/zz_qa25_probe_test.go":"<repo>/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/execution-25/qa25_probe_test.go.txt"}}
TMPDIR=$PWD/test-results/qa25-tmp/tmp GOCACHE=$PWD/test-results/qa25-tmp/gocache \
go test -overlay test-results/qa25-tmp/probe/overlay.json -count=1 -v -run 'TestQA25' ./internal/relay
```
