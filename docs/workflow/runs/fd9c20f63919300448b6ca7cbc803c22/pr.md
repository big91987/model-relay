# 【产品修复】消除库增长导致的网关持续负载降速，并修复瞬时写等待造成的粘性 503

在固定 50 ms 受控上游、20 并发、每轮 60 秒的持续负载下，隔离评测库达到万级历史数据后，网关此前只剩直连 11.75% 的中位成功吞吐，P95 比直连高 461.69 ms，且逐轮继续变慢；复评中还出现过一次 SQLite 瞬时写等待触发进程粘性降级，整轮请求全部 503。现在同条件下六臂成功率均为 100%，网关每轮成功吞吐都不低于直连 70%（中位 77.27%），P95 增量中位 22.93 ms（每轮 ≤100 ms），库随轮次增长不再造成逐轮恶化；预算准入、费用记账、租户/Key 隔离与万级日志精确查询保持既有结果。

本 PR 完整交付 [Issue #192](https://github.com/big91987/model-relay/issues/192)，依赖任务 #186 已合入改前基线 `f9c1860`。复评基线为 [0b1e810](https://github.com/big91987/model-relay/commit/0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853)（2026-12-04《Agent Workflow 模型网关复评》G112 `performance-summary.json`、`accounting-query-plan.log`）；本次以项目固定入口、宿主同版回执和独立 QA 为准，不沿用其 19.5% 旧数字。

Closes #192

## 改了什么

基线为 `5705dc9`（已含 #186/#189/#190/#197），候选是该基线上的工作树改动；代码审查候选提交 `2a7298f` 的 6891 个 blob 与发布工作树逐项相同。改动保持既有包边界，`architecture.json`、`tests/change-rules.json` 未改，无协议、路由、页面、角色或账本规则变化。

### 1. 准入/用量读取按需化（降速主因）

- `internal/relay/accounting.go`：新增 `usageNeeds`/`admissionUsageNeeds`，只有对应限额或预算真正存在时才读取该维度的历史用量；`Budget == 0` 仍按恒超限直接拒绝且不读用量，字符计量（`Tokens == nil`）不读 TPM。未配置任何限额/预算时，准入不再执行原先每条请求 5 条 `admissions`/`charge_entries` 聚合。
- `readUsage` 按需发出 owner 限定、`INDEXED BY` 固定的查询；管理端 `usageFor` 保留原签名与全字段语义，展示值逐项不变。
- `admissionClock` 查询文本与排序键不变（`julianday(accepted)`），改用表达式索引并固定索引；`pendingFeeBlock` 的 #186 Key/租户范围规则、四个范围化错误码、检查顺序、受理/预留/结算/取消/核对/账单 SQL 均未改。

### 2. schema 13：纯索引的非破坏升级

- 新增 `internal/relay/performance_schema.go` 作为唯一 DDL owner：`admissions_clock(julianday(accepted))`、`admissions_{tenant,key}_{period,minute}`、`admissions_{tenant,key}_{held,pending}` 部分索引、`legacy_pending_unresolved(period,request_id) WHERE resolved=0`、`requests_time(time,id)`、`bill_corrections_bill(bill_id,period)`。
- `internal/relay/upgrade.go`：新增 12→13 单事务步骤（DDL + 索引校验 + `UPDATE meta SET version=13`），沿用迁移前备份与失败回滚；`store.go` 新装在同一版本落地；`cmd/model-relay/main.go` 与部署契约测试同步 `upgrade_from`/备份恢复版本。
- 只 `CREATE INDEX`，不更新/回填/删除任何历史费用或待确认行；升级前后行数与金额守恒、重复升级幂等、失败回滚保留源库与备份（`TestPerformanceIndexUpgradeConservation`、`TestPerformanceIndexMigrationFailureRetainsSource`）。

### 3. 持久化等待有界重试与失败可诊断（复评 P1 返工）

- 同版复评曾出现：唯一 SQLite 写连接被瞬时占用超过 2 s 事务预算，首次终态写入失败后进程粘性 `degraded`，此后全部请求快速 503（候选首轮仅 5,538/434,047 成功）。受控最小复现确认首个底层错误为 `context deadline exceeded`，与 UTC 分钟边界无关。
- `store.go`/`routing.go`/`proxy.go`/`routed_proxy.go`：仅对事务已完整回滚的 `deadline_exceeded`/`canceled`/SQLite `BUSY`/`LOCKED` 做有界等待重试（每次沿用 2 s 事务预算、最多 3 次），硬错误立即失败；`Start` 纯 INSERT、`Finish` 由账本重推结算、`finishAttempt` 只更新未完成行、时钟写同一精确值，重试幂等。
- `server.go`：首次失败记录 `storage_write_failed operation=<op> error=<class>`，每次等待重试记录 `storage_wait_retry operation=<op> attempt=<n> error=<class>`；公开 503 结构（HTTP 503、`type=relay_error`、`code=storage_unavailable`）与连续失败后的粘性降级保护原样保留。
- `console_clock.go`：请求入口、准入、路由选择仍写入精确纳秒高水位，不按秒合并、不向未来取整、不改变 UTC 分钟/期间归属；未删除或合并任何写事务（普通成功请求仍 10 个同步提交/请求，其中 3 个 `console_clock`）。

### 4. 日志分页与万级精确查询

- `requests(time,id)` 索引让时间倒序分页直接反向扫索引，消除基线对全部 `requests` 的临时 B-tree 排序。
- `internal/relay/console_request_id_query_test.go` 新增万级规模用例 `TestConsoleRequestIDQueryAtScale`（6,000 本租户 + 4,000 他租户）：完整 ID/详情命中 1、前缀/子串/带空白未知 0、跨租户列表 0/详情 404、角色范围与 `state`/`model` AND 组合过滤；既有小规模精确查询用例未删未弱化。

### 5. 测试与夹具

- 新增 `performance_schema_test.go`、`storage_wait_test.go`、`storage_terminal_test.go`、`accounting_usage_test.go`，以及 `tests/latency-experiment/{plans.go,sustained.go}`（阶段剖析/查询计划/持续负载）和 `tests/latencyfixture/seed.go`（10,000 行隔离种子）。新用例进入既有分组，由 `make verify-change` 自动选择。
- 仅测试修复：`tests/browser/console-faults.mjs` 的分钟归属改为读取前后同分钟才归窗、跨边界重试；跨分钟只允许 rpm/tpm 精确归零，5→1 等新增计量一律拒绝；`console-faults.test.mjs` 5 个 Node 用例覆盖这些边界。产品源码未因此改动。

## 如何验证

### 复现步骤

六臂与原回执均在宿主执行；隔离临时目录、随机端口、独立 SQLite，受控 loopback 上游显式标注 `controlled_http_not_supplier`，不触碰用户配置的上游或数据。

1. **查询计划与 SQL 阶段**：`make perf-plans SEED=10000`、`make perf-sql SEED=10000`；基线在 `git archive f9c1860` 的独立解包树覆盖同一夹具（5 个夹具文件哈希与候选回执逐项一致）后同样执行。
2. **持续负载对照**：宿主 `make perf-sustained SEED=10000 LABEL=optimized EVIDENCE=<目录>`；基线以同一命令加 `EXPECT=degraded` 在 f9c1860 解包树运行。条件：固定 50 ms、20 并发、每臂 60 秒 × 3 轮、各臂 30 秒预热、顺序 `D1,G1,D2,G2,D3,G3`、种子 10,000 requests / 10,000 admissions / 8,571 charge_entries，判定逐轮成功率 ≥99%、每轮网关吞吐 ≥直连中位 70%、每轮 P95 增量 ≤100 ms、第 3 轮比例下降 ≤10pp 且 P95 增量增长 ≤50 ms，并在每轮后重查 8 项账务增量。
3. **固定回归**：`make verify-change`（自动化回归节点，宿主）。
4. **定向回归**：`go test -race -count=1 ./internal/relay -run 'TestPerformanceQueryPlans|TestConsoleRequestIDQueryAtScale|TestStorageFailureDiagnostics|TestTerminalWriteWaitRetriesAndSettles|TestBeginAttemptRetriesWhileWriterIsBusy|TestRejectedStartFailureKeepsPublicContract|TestTransientStorageWaitClassification|TestClockPersistsExactSubSecondHighWater|TestUsageMinuteWindowBoundary|TestPerformanceIndexUpgradeConservation'`。
5. **相邻界面旅程**：`node --test tests/browser/*.test.mjs` 与项目浏览器工具三视口（1280/1440/390）真实 Go 服务控制台旅程。

### 实际执行结果

| 检查 | 版本 / 回执 | 实际结果 | 证据 |
| --- | --- | --- | --- |
| 同版宿主持续负载（候选） | 分支 `workflow/fd9c20f63919300448b6ca7cbc803c22`，HEAD `5705dc9` + 工作树；快照 726 个源文件与工作树逐一 sha256 相同；receipt exit 0、398.311 s、sha256 `679787367a…a279d` | 六臂成功率 **100%**；网关三轮 18,112/18,112、19,302/19,302、18,053/18,053，RPS 301.87/321.70/300.88（直连 390.67/391.00/390.67）；中位比 **77.27%**，逐轮 77.27%/82.34%/77.02%（对直连中位数）均 ≥70%；P95 增量 22.93/20.32/24.78 ms，中位 **22.93** ≤100；第 3 轮较第 1 轮 −0.25pp、+1.85 ms；`failures=[]`、`degraded_observed=false`；`storage_wait_retry=23`、`storage_write_failed=0`，无 503 | [QA 门槛复算](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/execution-23/evidence/qa-threshold-recompute.txt) · [逐请求复算](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/execution-23/evidence/qa-raw-sample-recompute.txt) |
| 同夹具改前基线（实际重现退化） | f9c1860；receipt exit 0、423.129 s、sha256 `c6eea3e8…668c`；夹具哈希与候选相同 | 网关三轮 66.22/45.90/36.97 RPS（直连 390.67/390.67/390.92）；中位比 **11.75%**；P95 增量 328.06/461.69/577.02 ms，中位 **461.69**；`failures` 8 条（逐轮低于 70%、P95 超 100 ms、第 3 轮继续恶化），确认降速被复现 | [QA 门槛复算](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/execution-23/evidence/qa-threshold-recompute.txt) |
| 阶段剖析与查询计划 | 同一 10k 种子、`ANALYZE`、100 次/语句 | `admissionClock` 计划由 `SCAN admissions` + `USE TEMP B-TREE FOR ORDER BY` 变为 `SCAN admissions USING INDEX admissions_clock`（无临时排序）；日志分页由 `SCAN requests … + TEMP B-TREE` 变为 `SCAN requests USING INDEX requests_time`；准入 SQL p50 `admissionClock` **1.863→0.004 ms**、分钟已知用量 **2.717→0.014 ms**、日志分页 **12.072→0.108 ms**。CPU 剖析中改前 `usageFor` 累计 53.90%、`admissionClock` 15.24%、`admitWith` 71.04%，候选这些函数已跌出 top-80（<1%） | [改前计划](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/development/evidence/plans-baseline.txt) · [改后计划](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/development/evidence/plans-optimized.txt) · [改前 SQL](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/development/evidence/sql-profile-baseline.txt) · [改后 SQL](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/development/evidence/sql-profile-optimized.txt) |
| 固定回归 `make verify-change` | tests 执行 21；base `5705dc9`、命令版本 54、`test_scope=incremental`、`source_unchanged=true` | 选中 `full-quick`（`make verify-quick-gates`，478.8 s）与 `go-relay`（整包 `-race`，1129.6 s），均 exit 0；`GATE_END exit=0 failed_commands=0`、`CLEAN_END gate_exit=0`。日志 937 条通过（387 条顶层 + 550 条子用例；5 个顶层用例在 quick gate 与整包中各出现一次）、0 条 `--- FAIL`、1 条显式 SKIP（`TestConsoleClockRecoveryWorker`，源码注明仅作隔离子进程入口，父用例已 PASS），无重复错误行 | [QA 验收报告](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/execution-23/acceptance.md) · 原始回执 `test-results/verification/20261205T134109Z-811493136/`（引用，sha256 见哈希清单） |
| 架构审查 | code_review 执行 22；base `5705dc9`、candidate `2a7298f`、changed_paths 12 | `regressions=0`、`advisories=0`、`baseline_findings=0`、`unresolved=0`、`architecture_model_status=no_findings`、model 1/1、archcheck exit 0、`source_unchanged=true` | [QA 验收报告 §5](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/execution-23/acceptance.md) |
| 独立 QA | qa 执行 23（执行 25 只修交接文件列表，沿用原判定） | **验收通过（Go）**：AC-1～AC-8 全部有一致证据，无 P0/P1/P2、无未验强制 AC；726 个源文件与宿主快照逐一同哈希，6891 个候选 blob 与工作树逐项相同。QA 独立重跑计划（与开发产物字节一致）、SQL 剖析、万级精确查询、账务/预算/时钟/等待定向集、变异核验、Node 86/86 与三视口浏览器旅程 | [QA 验收报告](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/execution-23/acceptance.md) · [交接修复说明](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/execution-25/acceptance.md) · [版本一致性](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/execution-23/evidence/qa-version-consistency.txt) |
| 万级日志与账务/隔离 | 候选同版 | `TestConsoleRequestIDQueryAtScale/inprocess` PASS（6,000 本租户 + 4,000 他租户，5.52 s）；同版宿主 `ActualHTTP` 变体 PASS。三个网关轮 `accountingIssues` 均为空（运行中受理、预留、待确认、确认费用、计数对账 8 项），`failures=[]` 且 exit 0 | [万级查询](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/execution-23/evidence/qa-scale-query-10k.log) · [方向回归](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/execution-23/evidence/qa-focused-go-tests-summary.txt) |

### 改动前后（同夹具、同 seed、同门槛）

本项无页面结构/布局/交互变化，`visual_evidence=not_applicable`，没有可对照截图，故以同条件回执对比（“前”为 f9c1860 宿主基线，“后”为当前候选同版回执）：

| 场景 | 改动前（f9c1860） | 改动后（候选） |
| --- | --- | --- |
| 六臂成功率（50 ms / 20 并发 / 60 s × 3） | 100%，但吞吐极低 | **100%**，无失败样本 |
| 网关中位成功吞吐 / 直连 | 45.90 / 390.67 = **11.75%** | 301.87 / 390.67 = **77.27%** |
| 逐轮吞吐比例（对直连中位数） | 16.95% → 11.75% → 9.46%（逐轮恶化） | 77.27% → 82.34% → 77.02%（稳定） |
| P95 增量中位（逐轮） | **461.69 ms**（328.06 / 461.69 / 577.02） | **22.93 ms**（22.93 / 20.32 / 24.78） |
| 准入时钟 / 日志分页 SQL p50 | 1.863 ms / 12.072 ms（全表扫描 + 临时排序） | 0.004 ms / 0.108 ms（索引，无临时排序） |
| 瞬时写等待与降级 | 复评候选曾因 2 s 写等待首轮仅 5,538/434,047 成功并持续 503 | `storage_wait_retry=23` 全部吸收、`storage_write_failed=0`、无 503、无粘性降级 |
| 轮后账务 | 失败轮存在未完成受理/请求 | 8 项增量检查全为 0，`failures=[]` |

## 说明与限制

- **受控上游不是真实供应商**：全部性能与 HTTP 结论来自固定 50 ms loopback 夹具（`controlled_http_not_supplier`）。真实供应商调用 **Not Run**，本单不要求，也不把受控结果表述为供应商联调通过。
- **六臂证据来源**：研发与 QA 沙箱均禁止本地监听（`bind: operation not permitted`），六臂由宿主真实执行；QA 直接读取原回执、核对 726 个源文件同版、复算全部门槛与逐请求分布。原始 `test-results/`、`harness-output/` 与 6 个逐请求 JSONL 不在本分支（仓库忽略运行产物），保留在原路径并由平台快照留存；其 sha256 与字节数见 [引用哈希清单](https://github.com/big91987/model-relay/blob/workflow/fd9c20f63919300448b6ca7cbc803c22/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/execution-25/evidence/qa-reference-hashes.txt)（候选 receipt 文件 sha256 `679787367a…a279d`，基线 `c6eea3e8…668c`）。
- **已声明的性能残余**：配置硬/软费用预算时，`period fee` 仍按 owner 当前期间行数做索引范围扫描（10k 种子 p50 约 2.358 ms），属设计 §9 记录的残余，不在 AC-2“默认无限制”主基准内；本次未为此放宽账务语义。
- **测试口径观察（非产品缺陷）**：持续负载 P95 以窗口内全部完成样本计算而非仅成功样本，本次六臂 0 失败故不影响结论；`degraded_observed` 是门槛汇总字段而非服务端锁存；`rows_before` 记在预热前，预热增长计入 `rows_after` 与该轮账务窗口。
- **未执行项**：真实供应商联调；生产部署；多实例/跨实例扩展；语音、视频与 Playground 功能改动。协议、权限、页面与包边界均未改，`architecture.json` 未改。
- **待处理**：提交、推送、PR 与 Issue 回写由平台执行；合并与发布仍需按流水线完成。PR 的创建不代表验证通过或已合入。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
