# 独立验收报告：库增长后网关持续负载降速（Issue #192）

- Run：`fd9c20f63919300448b6ca7cbc803c22`；节点 qa；执行 11；日期 2026-12-05
- 候选：分支 `workflow/fd9c20f63919300448b6ca7cbc803c22`，HEAD `f9c1860b3d040e75bf186b12741fe0419cd7a06c` + 工作树改动（生产 6、测试/夹具 7、文档/证据）；代码审查候选 `f8f042e57a9612ce2aabf7b2fa87345076ce52ed`
- 依据：`requirements.md`（执行 4）、`design.md`（执行 5）、`development/implementation.md`（执行 6/8）、固定回归回执（执行 9）、代码审查回执（执行 10）、用户补充消息 2612
- 结论：**验收不通过（No-Go / Blocked）**。可执行的门禁、计划/剖析、万级查询、隔离、账务与迁移均通过，未发现产品代码缺陷；但 **AC-1.1 改前基线、AC-2.1–2.4 持续负载门槛、AC-1.2 的 CPU pprof 以及 AC-4.2 的轮后增量账务断言均未执行**，核心性能承诺没有端到端证据。不得交接发布。
- 证据边界：受控 50 ms 上游只证明产品行为；真实供应商 Not Run / 不适用。G112 原始 `performance-summary.json`、`accounting-query-plan.log` 未随工作区提供，以 Issue 正文为事实输入。

## 1. 版本与回执一致性

| 核对项 | 事实 | 结论 |
|---|---|---|
| 分支 head 与测试起点 | 执行 9 回执 `base_commit=f9c1860…`、`test_scope=incremental`，`change-head` 输出同一 commit | 同版 |
| 送审内容与回归回执 | 执行 9 `source_before`/`source_after` 均为 `working_tree_sha256=d4b32586…`、`source_unchanged=true`、`candidate_unchanged=true`；改动文件清单与本地一致 | 同版 |
| 送审内容与代码审查候选 | 本地 `git diff f8f042e --` 6 个生产路径无差异；`performance_schema.go` 与 `git show f8f042e:…` 的 sha256 均为 `227bff3c…` | 同版 |
| 回执后是否再改候选 | 生产/测试源文件 mtime 均早于回归开始 `2026-12-05T19:02:56+08:00`；本轮仅新增 QA 证据与 `test-results/` 临时物 | 未被覆盖 |
| 固定回归选组 | `make verify-change` 选中 `full-quick`（`make verify-quick-gates`，459439 ms，exit 0）与 `go-relay`（`go test -race … ./internal/relay`，1022194 ms，exit 0）；`GATE_END exit=0 failed_commands=0` | 实际执行并全绿 |
| 架构审查 | `architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`archcheck=0`、`model_called=true`（1/1 批次）、`source_unchanged=true`；审查范围 6 个生产文件 | 无架构问题，无基线发现需处置 |
| 变更范围 | 产品：`accounting.go`、`store.go`、`upgrade.go`、`performance_schema.go`、`cmd/model-relay/main.go`、`docs/engineering/sqlite-lifecycle.md`；测试/夹具：`performance_schema_test.go`、`accounting_usage_test.go`、`console_request_id_query_test.go`、`speech_design_test.go`、`deployment_test.go`、`tests/browser/console-faults.*`、`tests/latency-*`；`Makefile`。无协议、页面、路由或包边界变化 | 与 AC-3.3 最小改动一致 |

## 2. 验收清单（逐项保留关键 AC 原文）

证据类型：**独立实测**＝本轮在候选上亲自运行；**同版回执复核**＝执行 9/10 中同版本的真实执行；**未验/阻塞**＝本轮无有效证据。

| AC（关键原文） | 结果 | 实际断言与证据出处 |
|---|---|---|
| **AC-1.1** 在 `f9c1860` 独立临时评测库上直连与网关各三轮，保留原始逐轮数据与行数；改前基线必须实际记录 Issue 所述降速 | **未验** | 开发回执明确 `Not Run`（`development/evidence/sustained-blocked.txt`），无基线逐轮文件。QA 同样无法启动双臂（本地监听被禁，见 §4）。 |
| **AC-1.2** 改前/改后同一口径阶段剖析，给出每阶段请求数、均值/P50/P95 或占比，并附同一持续负载下的 CPU 剖析 | **部分通过** | SQL 阶段：改前/改后均在本轮独立复现（10k 种子、100 次/语句、`ANALYZE`）：准入时钟 p50 1.426→0.004 ms，租户期间调用 0.848→0.112 ms，租户已知用量 2.402→0.013 ms，日志分页 8.930→0.098 ms（`evidence/sql-profile-qa-baseline.txt`、`sql-profile-qa-optimized.txt`、`qa-independent-plan-profile-compare.txt`）。**CPU pprof 与持续负载内阶段请求数 Not Run**。 |
| **AC-1.3** 保留准入/用量/待确认/`admissionClock`/结算/精确查询/分页的 `EXPLAIN QUERY PLAN` 改前改后原文，说明扫描与临时排序的消除 | **通过** | 本轮独立在 `f9c1860` 解包树与候选各建 10k 库重跑：改前 `SCAN admissions` + `USE TEMP B-TREE FOR ORDER BY`、日志分页 `TEMP B-TREE`；候选 `SCAN admissions USING INDEX admissions_clock`、`SEARCH … COVERING INDEX admissions_{tenant,key}_{period,minute}`、`SCAN r USING INDEX requests_time`，无临时 B-tree（`plans-qa-baseline.txt`、`plans-qa-optimized.txt`）；两份文件与开发 `plans-*.txt` 字节一致。 |
| **AC-2.1** 固定 50 ms 上游、20 并发、60 s/轮，`D1,G1,D2,G2,D3,G3`，逐臂逐轮成功率 ≥99% | **阻塞/未验** | `make perf-sustained` 需要真实监听；开发与 QA 沙箱均 `bind: operation not permitted`。无任何轮次数据。 |
| **AC-2.2** 网关三轮成功吞吐中位数 ≥直连中位数 70%，任一轮低于 70% 即不得通过 | **阻塞/未验** | 同上；无直连/网关吞吐数据。SQL 计时不能替代。 |
| **AC-2.3** 网关 P95 相对配对直连 P95 增量 ≤100 ms（三轮中位数并逐轮列出） | **阻塞/未验** | 同上；无 P50/P95/均值与增量文件。 |
| **AC-2.4** 记录每轮开始/结束行数；第 3 轮相对第 1 轮吞吐比例下降 ≤10pp、P95 增量上升 ≤50 ms | **阻塞/未验** | 同上；无行数与逐轮稳定性数据。 |
| **AC-3.1** 准入/用量/待确认/`admissionClock`/结算计划不得全表扫描增长表或无界临时排序 | **通过** | 本轮独立 `TestPerformanceQueryPlans` PASS；计划显示 owner 索引 `SEARCH … COVERING INDEX`、`admissionClock` 表达式索引、`legacy_pending_unresolved` 部分索引、`admissions_*_pending` 部分索引；`key_controls` 小表扫描不属于增长表。 |
| **AC-3.2** 请求 ID 精确查询走主键；万级时间倒序分页不得先全表临时 B-tree 排序 | **通过** | 计划：`r.id=?` 主键查找；分页 `SCAN r USING INDEX requests_time` 且无 `TEMP B-TREE`。独立 plans 证据同上。 |
| **AC-3.3** 变更限于索引/迁移/热路径查询形状/测试夹具；不得重写生命周期、路由、协议或前端 | **通过** | 变更清单与 diff 复核：无前端产品代码、无路由/协议/生命周期改动；前端仅测试文件 `console-faults.mjs`。 |
| **AC-4.1** ≥10,000 条、≥2 租户，完整 ID 命中 1 条、前缀/子串/空白不命中、AND 组合、跨租户 0/404/403 且不泄露 | **通过** | 本轮独立 `TestConsoleRequestIDQueryAtScale/inprocess` PASS（6,000 本租户 + 4,000 他租户）；同版回执 `…/actual_http` PASS（8.02 s，真实 listener）。既有 `TestConsoleRequestIDQueryInProcess` 未删未弱化并通过。 |
| **AC-4.2** 既有 metering/budget/预留/取消/核对/账单回归 + 持续负载轮后增量账务断言 | **部分通过** | 既有语义：`go-relay` 全包（含 `TestPendingBudgetScope` 7 子例、`TestMeteringBudgetKeyIsolationInProcess/ActualHTTP`、`TestAdmissionUsageMatchesFullAggregates` 等）通过，本轮独立复跑亦通过。**“持续负载轮次结束后断言 running=0/预留释放/每个成功请求恰确认一次”未验**（轮次未运行）。 |
| **AC-4.3** 相邻行为不变；浏览器旅程与 React 组件测试按选测器通过 | **通过** | 执行 9 `full-quick`：vitest 28 文件/199 用例通过；`node --test tests/browser/*.test.mjs` 86 通过/0 失败；`console-real-go-ui` 1280/1440/390 三视口 `result=passed`。本轮独立跑 1280：`console-faults` 4 例、`console-real-go-ui` 全旅程通过（`evidence/browser-1280-receipt.txt`）。 |
| **AC-5.1** 12→13 非破坏迁移、备份、原子性、完整性/外键、行数与金额守恒、重复升级幂等、新装同计划 | **通过** | 本轮独立 `TestPerformanceIndexUpgradeConservation`、`TestPerformanceIndexMigrationFailureRetainsSource` PASS；同版回执另含 `TestExplicitUpgradeConservation`、`TestConsoleMigrationConservation` PASS；`TestDeploymentContractAndIdempotentUpgradeCLI` 本轮复跑 PASS。 |
| **AC-5.2** 不为性能回填、删除或改写历史费用/待确认记录 | **通过** | schema 13 仅 `CREATE INDEX`；迁移守恒用例逐表行数与金额相等；代码复核无历史 UPDATE/DELETE。 |
| **AC-6.1** `implementation.md` 建立 AC→用例→证据映射；保留逐轮数据、阶段/CPU 剖析、计划原文、命令回执 | **部分通过** | 映射存在，计划与 SQL 剖析原文存在；**逐轮数据、CPU 剖析缺失**。 |
| **AC-6.2** 用例进入现有分组，固定入口 `make verify-change` 实际选中的组全部退出 0 | **通过** | 执行 9 回执：2 组、exit 0、failed_commands=0；新用例位于 `internal/relay`、`tests/browser`、`tests/latency-*` 既有分组。 |
| **AC-6.3** 独立 QA 在候选上按同一受控条件复跑，核对版本、逐轮文件、门槛、万级查询与隔离、账务与预算 | **未完成** | 已独立复跑计划、SQL 剖析、万级查询（InProcess）、账务/预算、迁移、浏览器 1280；**AC-2 同条件复测因监听受限无法执行**，无逐轮原始文件可核对。 |

## 3. 本轮独立实测（候选上亲自运行）

1. `make perf-plans SEED=10000`（候选）：通过，重导出与开发一致的候选计划。
2. `git archive f9c1860` 独立解包树 + 同夹具哈希（`baseline-source.txt` 所列 sha256 全部核对一致）+ 同 `web/dist`：`-plans` 与 `-sqlprofile` 均通过，得到改前计划与改前 SQL 计时。
3. `make perf-sql SEED=10000`（候选）：通过；与基线同机对比见 `qa-independent-plan-profile-compare.txt`。
4. 定向 Go：`TestPerformanceQueryPlans`、`TestPerformanceIndexUpgradeConservation`、`TestPerformanceIndexMigrationFailureRetainsSource`、`TestAdmissionUsageMatchesFullAggregates`、`TestAdmissionUsageNeeds`、`TestUsageMinuteWindowBoundary`、`TestConsoleRequestIDQueryAtScale/inprocess`、`TestPendingBudgetScope`、`TestConsoleRequestIDQueryInProcess` 全部 PASS；`…/actual_http` 仅因沙箱禁止监听失败（同版宿主回执已通过，见 `qa-focused-go-tests.log` 与摘要）。
5. 相邻：`go test ./tests/latency-experiment` PASS；`TestDeploymentContractAndIdempotentUpgradeCLI` PASS；`TestCLIInstallationCommands` 仅监听子步骤因沙箱 EPERM 失败（非本单改动路径）。
6. 浏览器：项目浏览器工具 1280 实跑通过，含 `console-faults`、真实控制台十二页旅程与请求 ID 精确查询（`browser-1280-receipt.txt`）。
7. `make perf-sustained`：短诊断窗尝试即被沙箱拒绝（`panic: httptest: … bind: operation not permitted`），未产生任何负载数据（`sustained-blocked-qa.txt`）。

## 4. 用户补充核对：轮换恢复跨 UTC 分钟（消息 2612）

- **同分钟**：保留原整包 `deepEqual`，逐字段一致；单测同时拒绝同分钟内的 rpm/limit 漂移。
- **跨分钟**：只允许 `usage.rpm`/`usage.tpm` 变化，且新窗口必须**精确为 0**；不使用 `after ≤ before`，因此 5→1、0→1、5→6 全部判失败（`console-faults.test.mjs` 5 个用例）。
- **独立佐证无新增计量**：恢复段落断言受控上游 dispatch 计数前后不变。
- **分钟归属**：`limitsSnapshot` 读取前后各取 UTC 分钟，起止同分钟才采用，否则最多重试 4 次，避免边界读被归错窗。
- **受控产品读取**：`TestUsageMinuteWindowBoundary` 用固定分钟 00:00 两条、00:01 一条准入，得到 00:00→rpm 2/tpm 14、00:01→rpm 1/tpm 7、00:02（无准入）→0/0，期间 calls=3、fee=30 不变，直接证明空新窗口为零而非残留。
- 执行 9 的 `node --test` 86 通过/0 失败，含上述 5 例；本轮独立 1280 浏览器运行 `console-faults` 4 例通过，但该次未自然跨分钟（无 `minute_reset` 观测），跨分钟分支由单测与受控 Go 测试覆盖。**未发现该修复通过放宽断言或 `after≤before` 放过新增计量。**

## 5. 阻塞项与谁可处理

| 编号 | 缺口 | 影响 | 谁可处理 / 需要做什么 |
|---|---|---|---|
| G1 | AC-2.1–2.4 持续负载未运行；AC-1.1 改前基线未运行 | 核心性能承诺无端到端证据；无法判断 70% 吞吐、100 ms P95 增量、逐轮稳定性与库增长退化 | 具备本机 loopback 监听的项目宿主/测试运行器（当前开发与 QA 沙箱均禁止 bind）。运行 `make perf-sustained` 候选与 `f9c1860` 基线，保留 rounds/summary/phase-profile/逐请求 JSONL，再由 QA 核对 |
| G2 | AC-1.2 CPU pprof 与持续负载内阶段请求数缺失 | 只有 SQL 语句计时，不能证明阶段占比与瓶颈定位在真实持续负载下成立 | 同上，随 G1 的 `make perf-sustained` 产出 `*-gateway-cpu-top.txt` 与阶段剖析 |
| G3 | AC-4.2 轮后增量账务断言未执行 | 只有既有账务语义回归，缺少“本轮负载产生的受理 running=0、预留释放、每成功请求恰一次确认”的轮后证据 | 同上，`make perf-sustained` 的轮后 `accountingIssues` 断言 |

命令（在可绑定端口的宿主、当前候选工作区与基线解包树）：

```sh
make perf-sustained SEED=10000 LABEL=optimized \
  EVIDENCE="$PWD/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/execution-11/evidence/optimized-sustained"
# 基线：f9c1860 解包树 + baseline-source.txt 所列同夹具哈希 + 同 web/dist
make perf-sustained SEED=10000 LABEL=baseline EXPECT=degraded \
  EVIDENCE="$PWD/<run>/qa/execution-11/evidence/baseline-sustained"
```

说明：`EXPECT=degraded` 在基线未复现降速时会非零退出，需要按 AC-1.1 在同一口径内提高历史规模并记录理由；不能用未复现条件或旧回执代替。恢复监听能力属于宿主/用户侧环境决定，QA 未申请提权。

## 6. 缺陷与判定

- **产品代码缺陷**：未发现。可执行部分（计划、SQL 剖析、万级精确查询与隔离、预算/账务回归、迁移守恒、三视口/单视口浏览器旅程、86 个浏览器单测、架构审查）全部通过。
- **验收阻塞**：G1–G3 属于强制 AC 证据缺失，按规则不得判通过，也不得用 SQL 计时、相邻断言或历史绿色替代。
- **质量趋势**：相对需求阶段（无实现）明显推进：静态热路径与查询计划已收敛，功能回归全绿；但性能验收证据链未闭合，不能进入发布。
- **结论：No-Go / Blocked**，交回研发/宿主补齐 G1–G3 后重提验收；补齐前不交接发布。

## 7. 本轮产物

- `qa/execution-11/acceptance.md`（本报告）
- `qa/execution-11/evidence/plans-qa-baseline.txt`、`plans-qa-optimized.txt`（独立计划原文）
- `qa/execution-11/evidence/sql-profile-qa-baseline.txt`、`sql-profile-qa-optimized.txt`、`qa-independent-plan-profile-compare.txt`
- `qa/execution-11/evidence/qa-focused-go-tests.log`、`qa-focused-go-tests-summary.txt`
- `qa/execution-11/evidence/qa-adjacent-tests.log`
- `qa/execution-11/evidence/browser-1280-receipt.txt`
- `qa/execution-11/evidence/minute-boundary-review.txt`
- `qa/execution-11/evidence/sustained-blocked-qa.txt`
- `qa/execution-11/evidence/regression-receipt-extract.txt`（执行 9 回执脱敏摘录；原 `verify.log` sha256 `da9e95a2…`，1196034 bytes）
- 完整固定回执目录 `test-results/verification/20261205T110256Z-2518574473/`（工作区忽略，未复制）
