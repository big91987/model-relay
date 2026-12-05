# 独立验收报告：库增长后网关持续负载降速（Issue #192）

- Run：`fd9c20f63919300448b6ca7cbc803c22`；节点 qa；执行 23；日期 2026-12-05
- 候选：分支 `workflow/fd9c20f63919300448b6ca7cbc803c22`，HEAD `5705dc909500756e73bc5f637fdf055c70631ba7` + 工作树改动；代码审查候选提交 `2a7298f`（其 6891 个 blob 与当前工作树逐项一致）
- 依据：`requirements.md`（执行 15，含 §10 AC-7/AC-8）、`design.md`（执行 16，含 §11 集成与等待/时钟冻结）、`development/implementation.md`（执行 20）、固定回归回执（tests 执行 21）、架构审查回执（code_review 执行 22）、用户补充消息 2612/2620/2623/2628/2631/2647/2667/2678/2684
- 结论：**验收通过（Go）**。AC-1～AC-8 全部有一致证据；改前降速在同夹具基线实际重现，改后六臂在**与当前工作树逐文件同哈希**的宿主回执上达到全部门槛；固定回归、架构审查、既有账务/隔离/迁移/浏览器回归保持通过。六臂负载由宿主执行、QA 复核原始回执并独立复算；QA 沙箱禁止监听，未在沙箱内重跑六臂（平台既定边界，见 §7）。
- 证据边界：受控 50 ms loopback 上游只证明产品行为；真实供应商 **Not Run**。产品界面无变化（`visual_evidence=not_applicable`），浏览器用于确认相邻旅程未回归。

## 1. 版本与回执一致性（先锁版本）

| 核对项 | 事实 | 结论 |
|---|---|---|
| 候选 HEAD | `5705dc9`（主干，含 #186/#189/#190/#197）；工作树为未提交候选 | 明确 |
| 宿主持续负载回执与当前源码 | `test-results/host-issue192-teobillz/snapshot.json`：candidate_head `5705dc9`、candidate_seq 20、stage development、**726 个 source_files 逐一 sha256 与当前工作区相同（0 缺失、0 不一致）** | 同版 |
| 代码审查候选 | `2a7298f` 的 6891 个 blob 与当前工作树逐一 `git hash-object` 相同（0 缺失/0 不一致）；审查 `source_unchanged=true` | 同版 |
| 固定回归 | tests 执行 21：`base_commit=5705dc9`、`test_scope=incremental`、`source_before==source_after`（`c41d48d…`）、`candidate_unchanged=true`、`exit 0`、`GATE_END … failed_commands=0`、`CLEAN_END gate_exit=0 source_unchanged=true`（回执目录 `test-results/verification/20261205T134109Z-811493136/`） | 同版、全绿 |
| 架构审查 | code_review 执行 22：base `5705dc9`、candidate `2a7298f`、`regressions=0`、`advisories=0`、`baseline_findings=0`、`unresolved=0`、`architecture_model_status=no_findings`、`model_called=true`（1/1）、`archcheck=0` | 无架构问题 |
| 宿主回执完整性 | baseline（`host-issue192-90iedc8b/baseline-seed-10000`）与 optimized（`host-issue192-teobillz/optimized-seed-10000`）receipt 中列出的每个文件 bytes/sha256 全部匹配；`snapshot_sha256` 与 snapshot.json 实际 sha256 一致 | 原回执可信 |
| 夹具一致 | 基线与候选 receipt 的 5 个夹具哈希完全相同（`main.go 340403f5…`、`plans.go 2d7ebaff…`、`sustained.go f462ec03…`、`fixture.go 9aba808c…`、`seed.go 28091a36…`） | 同条件 |

## 2. 验收清单（逐项保留关键 AC 原文、实际断言、证据、结论）

证据类型：**独立实测**＝本轮 QA 亲自运行；**同版回执复核**＝执行 20/21/22 的同版本真实执行，本轮直接读取原文件并复算；**环境限制**＝沙箱不允许监听，按平台边界记录。

| AC（关键原文） | 结果 | 实际断言与证据出处 |
|---|---|---|
| **AC-1.1** 在 `f9c1860` 独立临时评测库上直连与网关各三轮并保留原始逐轮数据；**改前基线必须实际记录 Issue 所述降速** | **通过**（同版回执复核） | 基线 receipt exit 0、423.129 s、seed 10000；网关三轮 66.22/45.90/36.97 RPS、成功 100%；中位 45.90 vs 直连 390.67（**11.7%**），P95 增量中位 **461.69 ms**，逐轮继续变慢，`degraded_observed=true`，`failures` 8 条（逐轮低于 70%、P95 超 100 ms、第 3 轮恶化）。`test-results/host-issue192-90iedc8b/baseline-seed-10000/`；QA 独立复算见 `qa-threshold-recompute.txt`。执行 11 独立 QA 已核同回执；本轮文件哈希再次核对通过。 |
| **AC-1.2** 改前/改后同一口径阶段剖析（准入/用量、上游等待、结算记账、日志查询），并附同一持续负载下 CPU 剖析（采样窗口与轮次明确） | **通过** | 两臂均有 `*-phase-profile.txt`：固定阶段名，逐轮 client 与 upstream_complete 分布 + 准入/日志 SQL 100 次 p50/p95 + 管理日志列表/详情时延；两臂均有 `*-gateway-cpu-top.txt`（30 s pprof，第 1 轮网关）：改前 `usageFor` 累计 53.90%、`admissionClock` 15.24%、`admitWith` 71.04%，候选这些函数已跌出 top-80（<0.5 s / 1%），结算 `Finish` 改前仅 0.62%、候选更低。**QA 另独立补验了结算与精确查询计划**：全部 `SEARCH ... USING sqlite_autoindex_*`（`request_id` PK/唯一前缀），无增长表扫描；去掉 schema 13 索引后计划完全相同（`qa-settlement-exact-plan.txt`，源码夹具 `qa-settlement-exact-plancheck.go.txt`）。 |
| **AC-1.3** 保留准入/用量、待确认、`admissionClock`、结算、精确查询、列表分页的 `EXPLAIN QUERY PLAN` 改前/改后原文，说明扫描与临时排序消除 | **通过** | `plans-baseline.txt`：`SCAN admissions` + `USE TEMP B-TREE FOR ORDER BY`（admissionClock）、`SCAN l`（legacy）、列表 `TEMP B-TREE`；`plans-optimized.txt`：`SCAN admissions USING INDEX admissions_clock`、`SEARCH … COVERING INDEX admissions_{tenant,key}_{period,minute}`、`SCAN r USING INDEX requests_time`，无 TEMP B-TREE。**QA 本轮在当前候选重跑 `make perf-plans SEED=10000`，与开发 `plans-optimized.txt` 字节一致**（`plans-optimized.txt`、`qa-perf-plans.log`）；结算/精确查询由 §3 的定向 EXPLAIN 补齐。SQL 阶段耗时独立重跑一致：admissionClock 0.004 ms（基线 1.863）、日志分页 0.101 ms（基线 12.072）、分钟已知用量 0.006 ms（基线 2.717）（`sql-profile-optimized.txt`、`qa-perf-sql.log`）。 |
| **AC-2.1** 固定 50 ms 上游、20 并发、60 s/轮、`D1,G1,D2,G2,D3,G3`，逐臂逐轮成功率 ≥99%，直连臂不得因夹具错误失败 | **通过**（同版回执复核） | 六臂逐轮成功率 **100%**（23440/23440、18112/18112、23460/23460、19302/19302、23440/23440、18053/18053）；上游完成时延中位 50.05–50.99 ms；`summary` 记录 seed 10000、concurrency 20、round 60 s、warmup 30 s；`assertNoLimits` 保证未配置限额。**QA 从保留的 6 个逐请求 JSONL 复算**：6 个文件全部 `status=200`、无重复 request_id，n 与 receipt 逐一相等（`qa-raw-sample-recompute.txt`）。 |
| **AC-2.2** 网关三轮成功吞吐中位数 ≥ 直连中位数 70%；**任何一轮低于 70% 即使中位数通过也不得判为通过** | **通过** | 直连 390.67/391.00/390.67（中位 390.67），网关 301.87/321.70/300.88（中位 **301.87**）；中位比 **77.27% ≥70%**；逐轮 77.27% / 82.34% / 77.02%，**每轮均 ≥70%**。`optimized-sustained-summary.json`；QA 独立复算 `qa-threshold-recompute.txt`。 |
| **AC-2.3** 网关 P95 相对配对直连增量 ≤100 ms，三轮中位数判定并逐轮列出；任一轮超 100 ms 不得只报中位数 | **通过** | 逐轮 P95 增量 **22.93 / 20.32 / 24.78 ms**，中位 **22.93 ≤100**，每轮均 ≤100；P50/均值/上游完成分布逐轮保留。**QA 用原始 JSONL 独立重算每臂 mean/P50/P95 与 receipt 完全一致**（`qa-raw-sample-recompute.txt`）。本轮六臂成功率为 100%，不存在“失败 503 低 P95”污染。 |
| **AC-2.4** 记录每轮开始/结束行数；库随轮次增长；第 3 轮相对直连吞吐比例不比第 1 轮低超 10pp、P95 增量不高超 50 ms | **通过** | 网关轮 `requests` 10000→28751→48692→67384，`charge_entries` 8571→27322→47263→65955（同一隔离库连续增长）；第 3 轮较第 1 轮比例 **−0.25pp**（77.27%→77.02%）、P95 增量 **+1.85 ms**，远低于 10pp/50 ms 上限。说明中的 `rows_before` 记在预热前，预热增长计入 `rows_after` 与该轮账务窗口（不影响门槛）。 |
| **AC-3.1** 准入/用量/待确认/`admissionClock`/结算计划不得对增长表全表扫描或无界临时排序 | **通过** | `TestPerformanceQueryPlans`（12,000 行、`ANALYZE`、tenant+key 两列）本轮独立 PASS；断言要求目标表出现 `USING … INDEX`、禁止无索引 `SCAN <table>` 与 `TEMP B-TREE`。计划文本见 AC-1.3；结算与精确查询专项计划见 AC-1.2。 |
| **AC-3.2** 请求 ID 精确查询走主键；万级时间倒序分页不得先对全部 `requests` 临时排序 | **通过** | 精确查询计划 `SEARCH r USING INDEX sqlite_autoindex_requests_1 (id=?)`（独立 EXPLAIN）；列表 `SCAN r USING INDEX requests_time` 且无 TEMP B-TREE（基线为 `TEMP B-TREE FOR ORDER BY`）。 |
| **AC-3.3** 变更限于索引/迁移、热路径查询形状与必要测试/证据工具；不得重写生命周期、路由、协议或前端 | **通过（范围已冻结）** | 实际改动：schema 13 纯索引、按需用量读取、`INDEXED BY`、日志索引、迁移/部署契约、测试与夹具；另含需求 §10 / 设计 §11 **明确冻结**的请求路径有界等待重试与 `proxy.go`/`routing.go` 语义集成（保留 #189/#190/#197），以及第 20 次执行的两条架构返工（`server.go`/`store.go`/`console_clock.go`）。无协议、页面、角色或包边界变化；`architecture.json` 未改。 |
| **AC-4.1** ≥10,000 条、≥2 租户，完整 ID 命中 1 条及详情；前缀/子串/空白未知不命中；跨租户 0/404/403；AND 组合过滤 | **通过** | 本轮独立 `TestConsoleRequestIDQueryAtScale/inprocess` PASS（6,000 本租户 + 4,000 他租户）；同版宿主回执 `actual_http` PASS（`verify.log` 3736–3737 行）。用例断言完整 ID/详情=1、前缀/子串=0、带空白未知=0、跨租户列表 0、详情 404、租户管理员范围、`state`/`model` AND 组合；既有 `TestConsoleRequestIDQueryInProcess` 未删未弱化并 PASS。 |
| **AC-4.2** 既有 metering/预算/预留/取消/核对/账单回归；轮后断言 `running=0`、预留释放、`pending=0`、每成功请求恰一次确认费用、失败/拒绝无确认费用、计数对账 | **通过** | 既有语义：本轮独立 `-race` 跑通 `TestMetering*InProcess`、`TestPendingBudgetScope`、`TestMeteringHistoricalPendingScopeInProcess`、`TestMeteringBudgetKeyIsolationInProcess` 等；同版宿主全包 PASS。轮后：`accountingIssues` 的 8 项检查对每轮增量执行，任何非零都会进入 `failures` 并使 `-expect=pass` 非零退出；本回执 **`failures=[]`、exit 0**，即三轮网关的完成受理无 `running=1`、成功请求无 `pending>0`/预留残留、成功请求恰 1 条确认费用、失败无确认费用、请求与受理一一对应、无未完成状态。 |
| **AC-4.3** 相邻行为不变；浏览器旅程与 React 组件测试按选测器通过 | **通过** | 同版 `full-quick`：三视口 `console-real-go-ui`、`console-faults`（含轮换/签发丢失响应、double normal/SSE）全部 `passed`，`node --test` 86/86；**QA 本轮用项目浏览器工具独立重跑 default（1280/1440/390）exit 0、321.757 s，全部 suite passed**（`qa-browser-3widths.txt`）。#189 RPM 重试、#190 SSE 相邻用例本轮独立 PASS。 |
| **AC-5.1** schema 12→13 非破坏升级、备份、原子性、完整性/外键、行数与金额守恒、重复升级幂等、新装同计划 | **通过** | 本轮独立 `TestPerformanceIndexUpgradeConservation`、`TestPerformanceIndexMigrationFailureRetainsSource` PASS；同版宿主另含 `TestExplicitUpgradeConservation`、`TestConsoleMigrationConservation`、`TestDeploymentContractAndIdempotentUpgradeCLI` PASS。12→13 仅 `CREATE INDEX`，失败回滚保留源库与备份。 |
| **AC-5.2** 不为性能回填、删除或改写历史费用/待确认记录 | **通过** | 迁移守恒用例逐表行数与金额相等；代码复核 schema 13 无历史 UPDATE/DELETE；`plans-optimized.txt` 的旧/新形状均在同一 10k 库解释，未改历史。 |
| **AC-6.1** `implementation.md` 建立 AC→用例→证据映射；保留逐轮数据、阶段/CPU 剖析、计划原文、命令回执；证据脱敏 | **通过** | 映射见 `development/implementation.md` §2/§9/§10；逐轮 rounds/summary、phase、CPU top、plans、runner.log、receipt、逐请求 JSONL 均在宿主回执目录，本轮核对哈希；QA 证据不含凭据/提示词/本机路径。 |
| **AC-6.2** 用例进入现有分组，固定入口 `make verify-change` 实际选中的组全部退出 0 | **通过** | tests 执行 21：选组 `full-quick`（`make verify-quick-gates`，478.8 s）与 `go-relay`（整包 `-race`，1129.6 s）；`GATE_END exit=0 failed_commands=0`；`go-relay-reports` 由“完整 Relay 包覆盖显式过滤组”规则并入 go-relay（`TestConsoleRequestIDQueryAtScale` 在其中 PASS）；`verify.log` 无 `--- FAIL`，387 个顶层测试 PASS。 |
| **AC-6.3** 独立 QA 在候选版本按同一受控条件复跑，核对版本、逐轮文件、门槛、万级精确查询与隔离、账务与预算；QA 自行保留复测原始文件 | **通过（同版回执核对 + QA 独立定向复测；六臂未由 QA 在沙箱重跑）** | QA 直接读取原回执并独立复算全部门槛、用 JSONL 逐臂重算分布、核对 receipt/snapshot/夹具哈希与当前源码 726 文件全等；独立重跑 plans（字节一致）、SQL 剖析、万级精确查询、账务/预算/时钟/等待/迁移定向集、浏览器三视口与 86 个 Node 用例。六臂持续负载需真实 loopback 监听，本 QA 沙箱 `bind: operation not permitted`（与执行 11 相同），按平台既定边界不在沙箱内重跑；改前/改后均由宿主真实执行并保留原文件。 |
| **AC-7.1** 隔离夹具占满唯一写连接超预算，复现首次持久化失败；日志给出失败操作与错误类别，不永久记录凭据/提示词/本机路径 | **通过** | 本轮独立 `TestStorageFailureDiagnostics` PASS：retry_succeeds 记录 `storage_wait_retry operation=finish_attempt attempt=1 error=…`；hard_failure 记录 `storage_write_failed operation=start error=injected start failure`；并断言日志不含 key/提示词/Bearer。候选侧同时覆盖 `start_rejected`/`begin_attempt`/`advance_clock` 操作名。 |
| **AC-7.2** 等待结束后同一请求 200、`success`、`running=0`、恰 1 条 `charge_entries`、`degraded=false`，后续继续成功；只重试可回滚等待类错误，重试幂等 | **通过** | 本轮独立 PASS：`TestRequestStartRetriesWhileWriterIsBusy`、`TestTerminalWriteWaitRetriesAndSettles`（same_minute/crosses_minute，均断言耗时 ≥2 s 事务预算、200、`running=0`、charges=1、下一请求 200、`degraded=false`、分钟归属不变）、`TestBeginAttemptRetriesWhileWriterIsBusy`（attempt/decision 各 1 行）、`TestTransientStorageWaitClassification`、`TestAdvanceClockLatchRequiresCommittedWrite`。宿主回执：23 行 `storage_wait_retry`（finish_attempt 22、finish 1）全部被吸收、`storage_write_failed=0`，六臂无 503。**变异核验**：删掉重试（`storageAttempts=1`）→ `TestRequestStartRetriesWhileWriterIsBusy` FAIL（context deadline exceeded）（`qa-mutation-retry-removed.log`）。 |
| **AC-7.3** 持续硬失败时连续 503、`degraded` 粘性 true、行数不再增长；公开 `status`/`error.code`/`request_id` 与代码契约一致；不得以失败低 P95/部分成功替代 AC-2 | **通过** | `TestStorageFailureDiagnostics/hard_failure_stops_writes`、`TestRejectedStartFailureKeepsPublicContract`、`TestHeaderBoundaryAndFailureContract` 本轮独立 PASS：HTTP 503、`type=relay_error`、`code=storage_unavailable`、固定 message、`request_id` 与 header 一致；第二次仍 503，requests/admissions/charge_entries 行数不增。宿主回执 `storage_write_failed=0`、六臂无失败，未使用任何失败样本计算 AC-2。 |
| **AC-7.4** 轮后账务（与 AC-4.2 同一断言） | **通过** | 同上：`accountingIssues` 覆盖 `running`/`pending`/预留/确认费用/受理一一对应/未完成状态 8 项，`failures=[]` 且 exit 0。 |
| **AC-8.1** 同秒 .100→.900 两次观测持久下界为 .900；关闭重开且宿主回拨到 .100 后 `now()` 仍 .900，回拨不得降低高水位 | **通过** | 本轮独立 `TestClockPersistsExactSubSecondHighWater` PASS（同秒两次观测、关闭重开、宿主回拨同秒、再 `advanceClock` 后行与 `now()` 仍 .900）。**变异核验**：把观测值 `Truncate(time.Second)`（按秒合并）→ 该测试 FAIL（durable clock .000，want .900）（`qa-mutation-clock-truncate.log`），证明用例能捕捉按秒合并/向整秒取整。 |
| **AC-8.2** 过期/撤销/轮换/邀请等原恢复用例与精确截止原样通过；新用例须能捕捉“按秒合并/向未来取整” | **通过** | 本轮独立 PASS：`TestConsoleClockRecoveryInProcess`、`…SubSecondInProcess`、`TestConsoleClockQueuedDeadlineInProcess`、`TestConsoleReviewClockRollbackInProcess`、`TestConsoleGenerationExactDeadline`；同版宿主 `ActualHTTP` 变体 PASS。变异核验见 AC-8.1。 |
| **AC-8.3** 受控时钟/覆盖读取起止，分钟旋转不新增 request/token；同分钟逐字段一致；有独立已知新窗口请求时以其为基准；不得用 `after≤before` 放过 5→1 | **通过** | 本轮独立 PASS：`TestUsageMinuteWindowBoundary`（00:00→rpm2/tpm14、00:01→1/7、00:02 无调用→0/0，期间 calls/fee 不变）、`TestTerminalWriteWaitRetriesAndSettles/crosses_minute`（等待跨 12:59→13:00，minute 归属不变）。`assertRotationLimitsUnchanged`：同分钟整包 `deepEqual`；跨分钟除 rpm/tpm 外整包一致且新窗口 rpm/tpm **必须精确为 0**，5→1/0→1/5→6 全部抛出；另有受控上游 dispatch 前后不变佐证。Node 5 个用例本轮独立 86/86 PASS；宿主三视口 `console-faults` passed。 |
| **AC-8.4** 时钟/凭据写事务集合与粒度以设计记录；删除/合并须附持久化证据并保持 AC-8.1/8.2 | **通过** | 本轮复核代码：`advanceClock` 在每次调用仍以精确纳秒写库（未按秒跳过/合并），`Start`/`Finish`/`finishAttempt`/`beginAttempt` 事务保留，仅外包裹有界重试；设计记录 10 提交/请求、其中 3 个 `console_clock`，未删除写事务，故不触发“删除写事务需补持久化证据”的条件。 |

## 3. 宿主持续负载回执复核（本轮 QA 直接读取并复算）

候选 `test-results/host-issue192-teobillz/optimized-seed-10000/`（receipt exit 0、398.311 s、sha256 `679787367a…a279d`）：

| 轮 | 臂 | 成功/完成 | 成功吞吐 | P50 / P95 (ms) | 上游 P50 (ms) | requests 行数（起→止） |
|---|---|---|---|---|---|---|
| 1 | 直连 | 23,440/23,440 | 390.67 | 51.23 / 51.40 | 50.99 | 10,000→10,000 |
| 1 | 网关 | 18,112/18,112 | **301.87** | 56.86 / 74.33 | 50.05 | 10,000→28,751 |
| 2 | 直连 | 23,460/23,460 | 391.00 | 51.22 / 51.40 | 50.98 | 28,751→28,751 |
| 2 | 网关 | 19,302/19,302 | **321.70** | 59.68 / 71.72 | 50.05 | 28,751→48,692 |
| 3 | 直连 | 23,440/23,440 | 390.67 | 51.23 / 51.40 | 51.00 | 48,692→48,692 |
| 3 | 网关 | 18,053/18,053 | **300.88** | 61.03 / 76.19 | 50.05 | 48,692→67,384 |

- 中位比 **77.27%**（≥70%）；逐轮 77.27%/82.34%/77.02%；P95 增量 22.93/20.32/24.78 ms（中位 22.93，≤100）；第 3 轮比例 −0.25pp、P95 增量 +1.85 ms；`failures=[]`。
- 轮后账务：三个网关轮的 8 项增量账务检查全部为 0（空数组被 `omitempty` 省略；任何一门非零都会写入 `failures` 并令 `-expect=pass` 非零退出，本回执 exit 0）。
- 存储等待：stderr 23 行 `storage_wait_retry`（finish_attempt 22、finish 1），`storage_write_failed` 0；六臂无失败、无 503，粘性降级未发生。
- 口径说明：`degraded_observed=false` 是“吞吐比<70% 或 P95 增量>100 ms”的汇总布尔，不是服务端 degraded 锁存；本轮“未锁存”的直接证据是六臂 **0 失败、全部 HTTP 200**（逐请求 JSONL 复核）。
- 对照改前 `host-issue192-90iedc8b/baseline-seed-10000/`：中位 11.7%、P95 增量 461.69 ms、逐轮恶化（66.22→45.90→36.97 RPS），同夹具哈希。

## 4. 本轮独立实测（QA 在候选上亲自运行）

1. `go test -race -count=1 ./internal/relay -run '<定向集>'`：38 个顶层用例 PASS，覆盖 AC-3/4/5/7/8 与 #189/#190 相邻语义（`qa-focused-go-tests.log`、`qa-focused-go-tests-summary.txt`）。唯一失败 `TestStorageFailClosed` 仅因沙箱 `listen tcp 127.0.0.1:0: bind: operation not permitted`；同版宿主固定回归该用例 PASS（`verify.log` 3387 行），属环境限制。
2. `TestConsoleRequestIDQueryAtScale/inprocess`：PASS（5.52 s，6,000+4,000 行、2 租户隔离）（`qa-scale-query-10k.log`）。
3. `make perf-plans SEED=10000`：PASS，产物与开发 `plans-optimized.txt` **字节一致**（`plans-optimized.txt`、`qa-perf-plans.log`）。
4. `make perf-sql SEED=10000`：PASS，准入时钟 0.004 ms、已知用量 0.006 ms、日志分页 0.101 ms（改前 1.863/2.717/12.072）（`sql-profile-optimized.txt`、`qa-perf-sql.log`）。
5. 结算与精确查询 `EXPLAIN QUERY PLAN` 定向补验：全部 PK/唯一索引 `SEARCH`，去掉 schema 13 索引后一致（`qa-settlement-exact-plan.txt`；可复跑源码 `qa-settlement-exact-plancheck.go.txt`，复跑时恢复为 `main.go`）。
6. 变异核验（隔离 `git archive 2a7298f` 副本，未改工作区）：按秒合并时钟 → AC-8.1 用例 FAIL；去掉重试 → AC-7.2 用例 FAIL（`qa-mutation-description.txt`、`qa-mutation-*.log`）。
7. `go test ./tests/latency-experiment`、`TestDeploymentContractAndIdempotentUpgradeCLI`：PASS（`qa-adjacent-tests.log`）。
8. `node --test tests/browser/*.test.mjs`：86/86 PASS（`qa-node-browser-unit.log`）。
9. 项目浏览器工具 default（1280/1440/390）：exit 0、321.757 s，`console-real-go-ui`/`console-faults`/`editor-interruption`/`speech-stream-timeline`/`console-theme` 全部 passed（`qa-browser-3widths.txt`）。
10. 同版回执复核：726 文件快照逐项一致、receipt 文件哈希全部匹配、原始 JSONL 分布重算与 receipt 完全一致（`qa-version-consistency.txt`、`qa-threshold-recompute.txt`、`qa-raw-sample-recompute.txt`）。

## 5. 架构发现处置

- 执行 19 复核提出的两项（`dependency_direction`、`state_ownership`）在本候选已处置，并由执行 22 的新增量审查确认：`regressions=0`、`advisories=0`、`baseline_findings=0`、`unresolved=0`、`model_batches 1/1 complete`、`source_unchanged=true`、`archcheck=0`。
- 本轮代码复核一致：`transientStorageWait` 位于 `internal/relay/store.go`（`server.go` 不再导入 `sqlite3`/`context`）；`advanceClock` 仅在 `retryStorageWait` 成功（已提交）后、于 `clockMu` 下发布 drift 警告与 `effectiveTime`；`TestAdvanceClockLatchRequiresCommittedWrite` 本轮独立 PASS，覆盖“回滚尝试不得锁存警告/抬高水位、提交后只锁存一次”。
- 无需要本轮处置的未关闭架构发现。

## 6. 界面与用户可见行为

- 本需求不改变产品界面；研发 `visual_evidence=not_applicable`。本轮仍独立执行真实 Go 服务三视口控制台旅程，确认轮换恢复、请求 ID 精确查询、普通/SSE 双提交、语音/视频/Playground 等既有用户可见路径未因集成或等待重试回归（`qa-browser-3widths.txt`）。
- 未发现需要前后截图对照的视觉变化；无接口/字段/文案变化。

## 7. 环境限制与边界（不影响结论，但须保留）

| 限制 | 影响 | 处置 |
|---|---|---|
| QA 沙箱禁止本地监听（`bind: operation not permitted`） | 不能在沙箱内重跑六臂 `make perf-sustained`，也不能本地跑 `ActualHTTP` 类用例 | 六臂由宿主执行并保留原回执；QA 直接读取原文件、核对 726 文件同版、复算全部门槛与逐请求分布；`ActualHTTP` 用例由同版宿主固定回归覆盖（PASS）。与执行 11 记录的限制一致，未申请提权。 |
| 原始 CPU profile 二进制未随回执保留 | 只能复核 `-top` 文本 | CPU top 与 phase profile 足够区分阶段主导项；如后续需精确 pprof 归因，可要求宿主保留原始 profile。 |

固定回归 `verify.log` 唯一 SKIP 为 `TestConsoleClockRecoveryWorker`（0.00 s）：该用例是隔离恢复子进程的辅助入口，仅当父用例设置 `MODEL_RELAY_CLOCK_STATE` 时执行；父用例 `TestConsoleClockRecoveryInProcess` 已 PASS，并断言子进程输出 `CLOCK_RECOVERY_PASS`，不构成未验项。

**非阻塞观察（测试工程建议，不影响本次用户结果，不构成缺陷）**
1. 持续负载夹具的 P95 以窗口内全部完成样本计算，而非仅成功样本。本次六臂 0 失败，P95 即成功请求 P95，AC-2.3 结论有效；建议后续把分布限制为 `success` 样本，避免轻微失败率时被快速 503 拉低 P95。
2. `degraded_observed` 是阈值汇总字段而非服务端 degraded 锁存；建议改名或在回执注明，避免与 AC-7.3 的进程状态混淆。
3. `rows_before` 记在预热前，预热增长计入 `rows_after` 与该轮账务窗口；建议在回执注明该口径。
4. 阶段剖析的结算阶段仅以 CPU 累计占比表示（基线 `Finish` 0.62%，候选低于 top 阈值），本轮已用结算 SQL 计划补证；如需逐阶段请求数/耗时，需扩展夹具。

## 8. 质量趋势与最终判定

- 本轮关闭：执行 11/复评 P1（候选存储等待 → 粘性 503）已修复并有同版宿主六臂证据；AC-1.1/1.2/2.1–2.4/4.2/7.4/6.3 的证据缺口闭合；架构两项返工关闭。
- 新增/复发缺陷：无。可执行范围内未发现产品缺陷。
- 遗漏发现：无新的用户影响问题；仅 §7 的测试口径建议。
- 自动化沉淀：性能/计划/SQL/万级查询/等待重试/时钟精度/分钟边界/浏览器断言均落在既有分组，`make verify-change` 全绿；变异核验证明关键新用例能在修前失败。
- 剩余风险：真实供应商 Not Run（本单选型明确不要求）；沙箱不能本地复跑六臂（由宿主回执与同版哈希核对覆盖）。
- 结论：**Go（验收通过）**，交人工确认。无 P0/P1/P2 缺陷，无未验的强制 AC。

## 9. 本轮产物

- `qa/execution-23/acceptance.md`（本报告）
- `qa/execution-23/evidence/qa-version-consistency.txt`
- `qa/execution-23/evidence/qa-threshold-recompute.txt`
- `qa/execution-23/evidence/qa-raw-sample-recompute.txt`
- `qa/execution-23/evidence/qa-focused-go-tests.log`、`qa-focused-go-tests-summary.txt`
- `qa/execution-23/evidence/qa-scale-query-10k.log`
- `qa/execution-23/evidence/plans-optimized.txt`、`qa-perf-plans.log`
- `qa/execution-23/evidence/sql-profile-optimized.txt`、`qa-perf-sql.log`
- `qa/execution-23/evidence/qa-settlement-exact-plan.txt`、`qa-settlement-exact-plancheck.go.txt`
- `qa/execution-23/evidence/qa-mutation-description.txt`、`qa-mutation-clock-truncate.log`、`qa-mutation-retry-removed.log`
- `qa/execution-23/evidence/qa-adjacent-tests.log`、`qa-node-browser-unit.log`
- `qa/execution-23/evidence/qa-browser-3widths.txt`
- 原回执（保留原路径、未移动）：`test-results/host-issue192-teobillz/`（候选六臂）、`test-results/host-issue192-90iedc8b/`（改前基线）、`test-results/verification/20261205T134109Z-811493136/`（固定回归）
