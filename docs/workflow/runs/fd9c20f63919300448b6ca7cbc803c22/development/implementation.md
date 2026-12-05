# 实现说明：库增长后网关持续负载降速（Issue #192）

- Run：`fd9c20f63919300448b6ca7cbc803c22`；节点 development；执行 6（性能实现）、执行 8（浏览器门禁时序修复）、执行 12（复评 P1 等待重试）、执行 17（主干集成）；日期 2026-12-05
- 基线：`f9c1860b3d040e75bf186b12741fe0419cd7a06c`（设计已冻结；本节点未改基线）
- 证据目录：`docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/development/evidence/`
- 真实供应商：**Not Run**（受控 50 ms HTTP 夹具只证明产品行为）

## 1. 本轮改动

### 1.1 schema 13：纯索引步骤

新增 `internal/relay/performance_schema.go`：`performanceSchemaLevel = 13`，唯一 DDL owner
`applyPerformanceIndexes`，以及 `validatePerformanceIndexes`（`sqlite_master` 名称/表/定义 +
`PRAGMA index_info`/`index_xinfo` 列与表达式校验 + 部分索引 `index_list.partial`）。

索引：`admissions_clock(julianday(accepted))`、`admissions_{tenant,key}_{period,minute}`、
`admissions_{tenant,key}_{held,pending}` 部分索引、`legacy_pending_unresolved(period,request_id)
WHERE resolved=0`、`requests_time(time,id)`、`bill_corrections_bill(bill_id,period)`。
不新增 `key_controls(tenant_id)`（保持时间分页无临时排序）。

- `store.go`：`CurrentSchema = 13`；新装在 schema 12 步骤后调用 `applyPerformanceIndexes`。
- `upgrade.go`：新增 12→13 单事务步骤（DDL + 校验 + `UPDATE meta SET version=13`），沿用迁移前
  备份与失败回滚；`validateStorage` 在 `version >= 13` 时校验索引集合。
- `cmd/model-relay/main.go`：`upgrade_from` 增加 12；`backup_schemas`/`restore_schemas` 增加 13；
  `cmd/model-relay/deployment_test.go` 同步。
- `docs/engineering/sqlite-lifecycle.md`：schema 13、升级路径、索引归属与 serve 门槛。

### 1.2 准入/用量读取按需化

`internal/relay/accounting.go`：

- `usageNeeds` + `admissionUsageNeeds`：仅当对应 Calls/RPM/TPM/Concurrency/Budget 存在时才读取；
  `Budget == 0` 仍直接拒绝、不读用量；字符计量（`Tokens == nil`）不读 TPM。
- `readUsage`：按需发出 owner 限定、`INDEXED BY` 固定的查询；无任何限额/预算时准入不执行历史聚合。
- `usageFor` 保留原签名与全字段语义（`fullUsageNeeds`），管理端展示逐项不变。
- `admissionClock` 查询文本与排序键不变，加 `INDEXED BY admissions_clock`。
- `pendingFeeBlock` 四个查询提取为常量，SQL 文本、范围化错误码与 #186 语义原样保留。
- 检查顺序、四个范围化错误码、受理写入、预留/结算/取消/核对/账单 SQL 均未改。

## 2. AC → 用例/证据

| 验收 | 持久用例 / 证据 | 本轮结果 |
|---|---|---|
| AC-1.1 同版改前基线 | `make perf-sustained`（`-expect=degraded`，f9c1860 解包树） | **Not Run（宿主阻塞）**；见 §4 |
| AC-1.2 阶段剖析可比 | `sql-profile-baseline.txt` / `sql-profile-optimized.txt`（同一 10k 种子、100 次/语句）；CPU pprof 属持续负载 | SQL 阶段已采；pprof **Not Run（宿主阻塞）** |
| AC-1.3 查询计划与瓶颈 | `plans-baseline.txt` / `plans-optimized.txt`（同一 10k 种子、`ANALYZE`） | 已完成 |
| AC-2.1–2.4 持续负载门槛 | `make perf-sustained`（50 ms、20 并发、60 s×3、`D1,G1,D2,G2,D3,G3`） | **Not Run（宿主阻塞）**；见 §4 |
| AC-3.1 热路径计划 | `TestPerformanceQueryPlans`（`go-relay`） | 通过 |
| AC-3.2 日志计划 | `TestPerformanceQueryPlans` 的 request list page 断言 + `plans-*.txt` | 通过 |
| AC-3.3 最小改动 | 仅索引/迁移/查询形状/夹具；无生命周期、路由、协议、前端改动 | 满足 |
| AC-4.1 万级精确查询与隔离 | `TestConsoleRequestIDQueryAtScale`（6000 本租户 + 4000 他租户；InProcess/ActualHTTP） | InProcess 通过；ActualHTTP 本沙箱 `EPERM`，宿主应通过 |
| AC-4.2 账务与预算回归 | 既有 metering/#186 用例 + 持续负载轮后增量断言（`accountingIssues`） | 定向 metering/#186 用例通过；轮后断言待宿主 |
| AC-4.3 相邻行为 | `TestConsoleRequestIDQueryInProcess`、迁移/时钟用例；未改前端 | 通过（选定范围） |
| AC-5.1/5.2 迁移守恒 | `TestPerformanceIndexUpgradeConservation`、`TestPerformanceIndexMigrationFailureRetainsSource`、`TestExplicitUpgradeConservation`、各旧版本迁移用例 | 通过 |
| AC-6.1/6.2/6.3 证据/入口/QA | 本文件、`make verify-change` 回执（回归节点）、QA 同条件复测 | 定向命令见 §3；`make verify-change` 由回归节点在宿主运行 |

## 3. 实际执行与结果

本地统一设置 `GOCACHE=$PWD/.cache/go-build CGO_ENABLED=1`（沙箱禁止写默认缓存与绑定端口）。

| 命令 | 结果 |
|---|---|
| `make format-check` | 通过 |
| `make vet` | 通过 |
| `make build` | 通过（`bin/model-relay`） |
| `go test ./internal/relay -run '^(TestPerformance.*|TestAdmissionUsage.*|TestConsoleRequestIDQueryInProcess|TestConsoleRequestIDQueryAtScale/inprocess)$'` | 全部通过 |
| `go test ./internal/relay -run '^(TestConsoleMigrationConservation|TestModelFavoritesMigrationFromConsoleSchemas|TestModelIdentityMigrationBackfill|TestVideoSchemaSixMigrationConservesData|TestVideoProviderMigrationFromSchemaEight|TestLatencyPolicyMigrationAndCompatibility|TestLatencyMigrationOldSchemaAndCorruption|TestExplicitUpgradeConservation|TestUpgradeAtomicFailureAndSchemaValidation|TestSpeechDesignSchemaInstalledAtCurrentLevel|TestSpeechDesignTrialExpiryAndRestartRecovery)$'` | 全部通过 |
| `go test ./internal/relay -run '^(TestPendingBudgetScope|TestMeteringPendingScopeInProcess|TestMeteringHistoricalPendingScopeInProcess|TestMeteringSafetyInProcess|TestMeteringTerminalInProcess|TestMeteringWindowsInProcess|TestMeteringBudgetInFlightInProcess|TestMeteringBudgetKeyIsolationInProcess|TestMeteringMonthWindowInProcess|TestConsoleClockRecoveryInProcess)$'` | 全部通过 |
| `go test ./cmd/model-relay -run '^TestDeploymentContractAndIdempotentUpgradeCLI$'` | 通过 |
| `go test ./tests/latency-experiment` | 通过（阈值判定/中位数/配对 P95 单测） |
| `go test ./tests/latencyfixture` | 本沙箱 `EPERM`（`httptest` 无法监听）；纯夹具用例需宿主执行 |
| `make perf-plans`（10k，候选） | 通过，产物 `plans-optimized.txt` |
| 基线解包树 `-plans`（f9c1860 + 同一夹具哈希） | 通过，产物 `plans-baseline.txt` |
| `make perf-sql`（10k，候选） | 通过，产物 `sql-profile-optimized.txt` |
| 基线解包树 `-sqlprofile` | 通过，产物 `sql-profile-baseline.txt` |

基线解包方式与覆盖文件哈希见 `evidence/baseline-source.txt`（`git archive f9c1860` → 未提交覆盖
`tests/latencyfixture/{fixture.go,seed.go}`、`tests/latency-experiment/{main.go,plans.go,sustained.go}`，
并复制本次构建的 `internal/relay/web/dist` 以便编译；未修改基线产品代码）。

### 3.1 计划证据结论

- 基线 `admissionClock`：`SCAN admissions` + `USE TEMP B-TREE FOR ORDER BY`；
  候选：`SCAN admissions USING INDEX admissions_clock`（无临时排序）。
- 基线期间/分钟聚合、在途/待确认为 `SCAN admissions`；候选为
  `SEARCH ... USING [COVERING] INDEX admissions_{tenant,key}_{period,minute,held}` 或
  `admissions_{tenant,key}_pending`。
- 基线 `legacy_pending` 为 `SCAN l`；候选为 `SCAN l USING COVERING INDEX legacy_pending_unresolved`。
- 基线日志分页 `SCAN r USING INDEX sqlite_autoindex_requests_1` + `USE TEMP B-TREE FOR ORDER BY`；
  候选 `SCAN r USING INDEX requests_time`，无临时 B-tree。

### 3.2 SQL 阶段耗时（10k 种子，100 次）

| 语句 | 基线 p50 / p95 (ms) | 候选 p50 / p95 (ms) |
|---|---|---|
| admissionClock | 1.863 / 2.331 | 0.004 / 0.006 |
| 租户期间调用数（原聚合） | 1.174 / 1.454 | 0.118 / 0.131 |
| 租户已知 usage（minute） | 2.717 / 3.387 | 0.014 / 0.017 |
| 在途/待确认（held） | 含在原聚合 | 0.009 / 0.012 |
| 待确认无界 | 0.361 / 0.632 | 0.007 / 0.009 |
| 日志列表分页 | 12.072 / 15.659 | 0.108 / 0.126 |

未配置限额时候选准入只读 `admissionClock`（p50 0.004 ms）与 PK 级配置，不再执行历史聚合；
这是 AC-2 主基准（默认无限制装配）预期的吞吐恢复来源。

残余（设计已声明）：配置硬/软预算时 `period fee` 仍按 owner 当前期间行数做索引范围扫描
（10k 种子 p50 2.358 ms），不作为 AC-2 门槛；若 QA 要求在配置限额下同等门槛，需带阶段数据回
需求/设计。

## 4. 阻塞证据与宿主复跑

本开发会话禁止本地端口绑定（TCP 与 Unix 均 `PermissionError(1, 'Operation not permitted')`），
`httptest` 报 `listen tcp 127.0.0.1:0: bind: operation not permitted`。因此 AC-1.1、AC-1.2 的
CPU pprof、AC-2 与 AC-4.2 的轮后断言无法在本沙箱执行；不以任何替代数字冒充。见
`evidence/sustained-blocked.txt`。

宿主（可绑定端口的项目测试环境）执行：

```sh
# 候选（同一工作区）
make perf-sustained SEED=10000 LABEL=optimized \
  EVIDENCE="$PWD/docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/development/evidence/optimized-sustained"

# 改前基线：在 f9c1860 的独立解包树，覆盖同一夹具/实验文件（哈希见 baseline-source.txt）
# 复制本次 internal/relay/web/dist 后：
make perf-sustained SEED=10000 LABEL=baseline EXPECT=degraded \
  EVIDENCE="$PWD/<run>/development/evidence/baseline-sustained"
```

两组均需保留 `<label>-rounds.json`、`<label>-sustained-summary.json`、`<label>-phase-profile.txt`、`<label>-gateway-cpu-top.txt`（可选）、逐请求 JSONL
（`test-results/latency-sustained/`，不提交）。基线 `EXPECT=degraded` 会在未复现降速时非零退出，
要求提高 `SEED` 并记录理由。判定：逐轮成功率 ≥99%、每轮吞吐 ≥直连中位数 70%、每轮 P95 增量
≤100 ms、第 3 轮比例下降 ≤10pp、P95 增量增长 ≤50 ms。

`make verify-change` 由自动化回归节点在宿主运行。按 `tests/change-rules.json` 预期命中：
`relay-go-shared`（`accounting.go`/`store.go`/`performance_schema.go`）→ `go-relay` +
`browser-console-quick`；`relay-reports`（`console_request_id_query_test.go`）→ `go-relay-reports` +
`browser-console-quick`；`relay-go-local`（`upgrade.go`）→ `go-relay`；`cmd/**`、`Makefile`、
`tests/latency-experiment/**` → `full-quick`；`tests/latencyfixture/**` 无专属规则，按既有回退同样
widen 到 `full-quick`（设计与本次均未改选测规则）。本地定向命令已覆盖 schema/用量/万级查询/
预算隔离/迁移。ActualHTTP 子用例与浏览器旅程在本沙箱同样因 `EPERM` 无法执行，宿主应通过。

## 5. 保留的相邻行为

- 准入检查顺序与四个范围化错误码（calls/rpm/tpm/concurrency/budget，先租户后 Key）不变；
- `pendingFeeBlock` 的 #186 tenant/key 范围规则与 `feeBudgetScope` 不变；
- 受理/预留/结算/取消/核对/账单 SQL 与事务边界不变；未放宽 `synchronous`、未禁用外键/完整性检查；
- schema 13 不更新任何历史行；12→13 前后行数与金额守恒、重复升级幂等、失败回滚保留源库与备份；
- 未新增/扩大角色、接口、页面或包边界；`architecture.json` 未改。

## 6. 执行 8：回归门禁的浏览器分钟边界修复（测试）

执行 7 的 `make verify-change` 在 `full-quick` 组失败于
`console-real-go-ui` / `fault-rotation-recover-1280`：轮换恢复后 limits 快照与轮换前
整包比较时，只有 `usage.rpm`/`usage.tpm` 从 5/21 变为 0/0。定位见
`evidence/browser-gate-minute-boundary.txt`：

- 该接口的 rpm/tpm 是**当前自然分钟**口径（`console_api.go` 传 `now.Format(...15:04)`），
  同一次轮换内两次读取跨过 UTC 分钟边界即会归零；期间口径 `calls`/`fee`/`reserved`/
  `pending` 与 `limits` 全部保持一致。
- 失败在 `10:38:00.620Z` 抛出，晚于 `10:38:00` 边界 0.6 s；断言自基线 `f9c1860` 起未变。
  这是旅程断言的时序缺陷，**不是本轮产品改动引入的回归**。

受控复现（产品读取模型）：`internal/relay/accounting_usage_test.go` 新增
`TestUsageMinuteWindowBoundary`，同一隔离库在 `00:00` 写 2 条准入、`00:01` 写 1 条，直接
调用 `usageFor` 断言 `00:00`→rpm2/tpm14、`00:01`→rpm1/tpm7、`00:02`（无准入）→0/0，
而 calls/fee 期间口径始终为 3/30。用于区分正常窗口切换与错账，并证明空新窗口必须为 0。

修复（仅 `tests/browser/console-faults.mjs` 与新增单测，未改产品）：

- **分钟归属**：`limitsSnapshot` 读取前后各取 UTC 分钟，起止同分钟才归窗；跨边界的读取
  重试（≤4 次），避免把边界读错标到旧窗口。
- 导出 `assertRotationLimitsUnchanged`：同一分钟内保留原整包 `deepEqual`；跨分钟时除
  `rpm`/`tpm` 外整包必须一致，且**新窗口 rpm/tpm 必须精确为 0**——恢复段落无任何网关
  调用，5→1 这类残留就是新发生计量，不能用 `after<=before` 放过；跨分钟回执写入
  `facts.observations`。
- 轮换段落另断言受控上游 dispatch 计数恢复前后不变，佐证无上游请求；预算、日志与保留费用
  断言保持原样。
- `tests/browser/console-faults.test.mjs`（5 个用例）覆盖同分钟相等/漂移拒绝、跨分钟
  仅计数归零放行、期间与限额漂移拒绝、跨分钟 5→1、0→1、5→6 均拒绝；由既有
  `node --test tests/browser/*.test.mjs` 自动发现。

本地复验（项目浏览器工具，真实 Go 服务、受控 loopback 上游）：

| 范围 | 结果 |
|---|---|
| `-quick -console-width=1280`（首版） | 通过（console-faults 4 case + real-go-ui 全旅程），116907 ms |
| `-quick`（1280、1440、390，首版） | 三个宽度全部通过，330509 ms |
| `-quick -console-width=1280`（分钟归属/零计量加强版） | 通过，114217 ms |
| `-quick`（1280、1440、390，最终交付文件） | 三个宽度全部通过，320368 ms |
| `go test ./internal/relay -run '^(TestUsageMinuteWindowBoundary|TestAdmissionUsageMatchesFullAggregates|TestAdmissionUsageNeeds|TestPerformanceQueryPlans)$'` | 通过 |
| `node --test tests/browser/*.test.mjs` | 86 通过、0 失败 |

产品源码、schema、查询与证据自执行 6 起未再改动；AC-2 持续负载与 CPU pprof 仍需宿主
可绑定端口的运行环境，见 §4，不能以本地任何替代数据判通过。`make verify-change` 交由
自动化回归节点在宿主重跑。

## 7. 执行 12：复评 P1 返工（候选网关存储失败 → 粘性 503）

### 7.1 失败定位（直接读取宿主原回执 + 受控复现）

本节点直接读取工作区内 `test-results/host-issue192-90iedc8b/`（非二手转述）：
候选 round 1 网关窗口约 11:36:41.6–11:37:41.6Z，窗口内 5538/434047 成功（1.28%），
20.4 s 内约 271 RPS（70% 门槛 273.5），p50 1.514 ms；round 2/3 为 0/620097、0/621646；
三轮 rows（requests/admissions/charge_entries）在 round 2/3 不再增长；round 1 末
`accounting_issues=["finished admissions still running: 12","unfinished request states: 18"]`；
11:37:02–03Z 共 18 行 `storage_write_failed`，之后持续快速 503。宿主逐请求 raw JSONL 未随回执
进工作区，11:37:00.932865Z 是 started 还是 finished 无法在本节点逐样本确认；两种读法都与
“终态写 2 s 超时后粘性短路”一致，受控复现见 §7.1.1。

写事务计数（测试注入 SQLite commit hook）：普通成功请求 **10 个同步提交**，其中
**3 个是纯 `console_clock`**（ServeHTTP、admitWith、beginAttempt 各一次）。本轮**未删除任何写事务**
（见 §7.2 时钟合同），10 个提交保持原样。

#### 7.1.1 终态写入受控最小复现（无端口）

`TestTerminalWriteWaitRetriesAndSettles`：在“准入已提交、上游响应刚返回”的 seam 占用唯一连接
2.6 s（递归 CTE + 上下文中断），命中 `finishAttempt`/`Finish`。

- 修前原语义（去重试 + 保留粘性 degraded）实测：首次调用 2.602 s、HTTP 503、
  `{"error":{"code":"storage_unavailable","message":"Request could not be completed: storage_unavailable","type":"relay_error"},"request_id":"…"}`；
  数据库 `state="started"`、`admission running=1`、`charge_entries=0`、`degraded=true`；
  其后第 2/3/4 次调用 100.5/46.6/40.4 µs、均 503 `storage_unavailable`，requests 行数不再增加。
  与宿主 round1 末 18 个未完成请求 / 12 个 running admission、round2/3 0 成功、行数不增长、
  P50≈1.5 ms 同形；首个底层错误 = `context deadline exceeded`（操作 finish_attempt/start）。
- 修后：同一调用 200、请求 `success`、`running=0`、恰好 1 条 charge、`degraded=false`，
  下一调用仍 200；受控时钟在等待中跨 12:59→13:00 时 minute 归属不变。
- 结论：失败来自单写者被占满超过事务预算，不是 UTC 分钟边界；分钟边界只影响读取 rpm/tpm。

9 个 schema-13 `admissions` 索引占写入体积约 25%（约 40 → 29.6 WAL 帧/请求，串行测量 ±2 帧）；
它们是 AC-3 计划收益来源，本轮不改。

### 7.2 修复（合同保持 + 有界等待重试）

- **时钟/凭据合同**：`console_clock.go` 不做按秒合并。请求入口、准入事务、路由选择各自仍把
  `store.wallTime()` 的**精确纳秒值**（单调、不回拨）写入 `console_clock`；不截断到整秒、不向未来
  取整、不改变 UTC 分钟/期间归属。观测到过期/撤销/窗口切换后，重启或宿主 UTC 回拨都不能把失效
  状态恢复有效。**未删除任何时钟写事务**，因此不涉及“删除写事务的持久化证据”。
- `store.go`/`routing.go`：`Start`、时钟、`beginAttempt`（路由决策/尝试写入）、`Finish`、`finishAttempt` 仅对
  `deadline_exceeded`/`canceled`/SQLite `BUSY`/`LOCKED`（事务已完整回滚）带新 2 s 预算重试，
  每次 3 次；硬错误立即返回。`Start` 纯 INSERT、`Finish` 从 `request_attempts/charge_entries`
  重推结算、`finishAttempt` 只更新 `finished_at IS NULL`、时钟写同一精确值，重试幂等。
- `server.go`：`storageFailureCause(operation, err)` 记录
  `storage_write_failed operation=<op> error=<class>` 并**保持粘性 degraded**（原 fail-stop 保护不变）；
  每次等待重试另记 `storage_wait_retry operation=<op> attempt=<n> error=<class>`，供宿主直接定位
  第一次底层等待。旧代码丢弃操作名与错误，是本轮无法从原回执归因的原因。
- 公开错误结构、四个范围化错误码、准入顺序、预算/待核实费用范围、结算与防重复 SQL 均未变；
  未放宽 `synchronous`/外键/完整性检查，未改 schema/索引/前端。

### 7.3 AC → 用例/证据（本轮）

| 验收 | 回归 | 本轮结果 |
|---|---|---|
| AC-1.1 同版改前基线 | 宿主 `make perf-sustained`（f9c1860，EXPECT=degraded） | 用户宿主已完成，QA addendum-2 确认 |
| AC-1.2 阶段剖析 | 既有 plans/sql-profile 证据 | 保持；CPU pprof 需宿主持续负载 |
| AC-2.1–2.4 持续负载 | 宿主 `make perf-sustained` 六臂（修复后） | **待宿主**；本轮无稳态写减少，271 RPS 与门槛相差约 1%，不作达标声明 |
| AC-3.1/3.2 计划收益 | `TestPerformanceQueryPlans` | 通过；9 索引保留 |
| AC-3.3 最小改动 | 仅等待重试 + 失败日志；10 个提交与 3 个时钟写保持 | 满足；schema/索引/写事务未动 |
| AC-4.1 万级精确查询与隔离 | `TestConsoleRequestIDQueryInProcess`、`TestMetering*InProcess` | 通过（ActualHTTP 待宿主） |
| AC-4.2 账务/预算/防重复 | `TestMetering*`、`TestPendingBudgetScope*`、`TestHeaderBoundaryAndFailureContract` | 通过；轮后断言待宿主六臂 |
| AC-4.3 相邻行为/浏览器 | 项目浏览器 default（1280/1440/390） | 全部 passed，322 s |
| AC-5 迁移守恒 | `TestPerformanceIndexUpgradeConservation` 等 | 通过 |
| 时钟/凭据合同 | `TestClockPersistsExactSubSecondHighWater`、`TestConsoleClockRecoverySubSecondInProcess`、原 `TestConsoleClockRecovery*`、`TestConsoleGenerationExactDeadline` | 通过；两个新用例已证可捕捉“按秒合并”回归 |
| 等待重试 | `TestRequestStartRetriesWhileWriterIsBusy`、`TestTerminalWriteWaitRetriesAndSettles`、`TestTransientStorageWaitClassification` | 通过；重试用例已逐项验证修前失败（`-race` 亦通过） |

### 7.4 验证与待宿主

本地：`make format-check vet build` 通过；定向 InProcess 回归 15.4 s 全通过；
`go test ./cmd/model-relay -run '^TestDeploymentContractAndIdempotentUpgradeCLI$'` 通过；
`tests/latency-experiment` 通过；`node --test tests/browser/*.test.mjs` 86 通过；
项目浏览器三视口全通过。本地沙箱禁止监听，ActualHTTP/真实进程用例与六臂持续负载由宿主执行。

吞吐口径：失败前 271 RPS 与门槛 273.5 相差约 1%，本轮不减少稳态写事务，**不预期显著提升**；
修复目标是 1.28%/0% 成功率与三轮中断。AC-2.2 必须由宿主六臂同夹具复跑决定；若仍略低，
下一步应针对每请求约 25 条查询做不触碰持久化/时钟合同的定向优化（需设计确认）。

**本轮在研发节点正式等待宿主回执**：同版候选命令、可比基线（已通过“重现退化”的同条件
f9c1860 回执，夹具哈希逐项一致）与需回传的产物（含逐请求 JSONL 与新日志行）见
`evidence/host-perf-sustained-command.txt`。按协调者要求，性能门未过前不再先跑固定回归。

证据：`evidence/storage-write-path-fix.txt`、`evidence/focused-regression.txt`、
`evidence/host-perf-sustained-command.txt`。

### 7.5 设计说明

设计 D6 原写“不改写路径，仅以阶段数据证明其不随历史行数增长”。本轮依据复评实测只增加等待重试
与失败日志，**没有修改**写事务集合、时钟持久化粒度或索引；D6 的写路径约束仍然成立。若后续为
AC-2.2 做查询级优化，应在设计中记录后再改。

## 8. 执行 17：主干 5705dc9 + 候选 stash 的集成

用户人工回退到 prepare（命令版本 54）后，按设计 §11.1 在主干 `5705dc9` 上应用候选
`stash@{0}`（557e867d220），只解决 `internal/relay/proxy.go`、`internal/relay/routing.go`
的实际冲突；其余候选文件原样落盘。工作树 HEAD 仍为 `5705dc9`，未提交。完整事实见
`evidence/integration-merge.txt`。

### 8.1 冲突解析

- `proxy.go`：保留主干 `rejectWith`/`paramFailure`、`admitWith` 四返回值、`retryAfter`/`retryFailure`；
  仅把 `Start`/`Finish` 失败处理换成候选的 `storageFailureCause("start"/"start_rejected"/"finish", err)`。
- `routing.go`：保留主干四返回值（`coolingUntil`）与冷却重试头；`fail(err)` 同步返回四值，
  时钟/授权/routeModel/upstreamByID 失败经 `fail` 记录 `begin_attempt`；决策+尝试插入改为候选
  `persist()` + `retryStorageWait("begin_attempt", …)`；`finishAttempt` 保持有界重试。
- `routed_proxy.go`（stash 干净落盘）：保留 #190 SSE 恢复/冷却删除头；`beginAttempt` 已记 cause
  时不再重复标记；`dispatch_mark`、延迟证据失败保留 cause 日志。

### 8.2 验证（本地；ActualHTTP/真实进程因沙箱禁止监听留宿主）

| 检查 | 结果 |
|---|---|
| `make format-check vet build` | 通过 |
| AC-7/AC-8 与冲突相邻 InProcess 用例（`-race`） | 通过；仅 2 个真实监听用例因 `listen … operation not permitted` 失败（沙箱，非产品） |
| 新增 `TestStorageFailureDiagnostics`（retry_succeeds / hard_failure_stops_writes） | 通过；变异核验（改回 `storageFailure()`）→ FAIL，可捕捉修前“无操作名/类别”的问题 |
| 写事务计数（临时 commit/update hook 探针，未提交） | 10.00 提交/请求，其中 3 个 `console_clock`；与执行 12 基线一致 |
| 夹具哈希（5 个文件） | 与改前基线回执逐项一致 |

AC-2.1–2.4 仍**未验**：集成后必须在宿主以同一夹具、同一 `seed=10000` 跑一次
`make perf-sustained`；改前引用 `test-results/host-issue192-90iedc8b/baseline-seed-10000/`，
不重跑。命令与需回传产物见 `evidence/host-perf-sustained-command.txt`。性能未过前不先跑
25 分钟固定回归，也不宣布任何 AC-2 通过；失败 503 的 P95 不参与判定。

### 8.3 待宿主与后续

- 本节点正式等待宿主 `make perf-sustained` 回执（三对 60 s + 预热，含三轮 rounds/summary/
  phase/CPU/receipt 与 stderr 中的 `storage_wait_retry`/`storage_write_failed` 行）。
- 回执到达后：核对逐轮成功率/吞吐/P95 增量与轮后账务；性能通过再跑 `make verify-change`，
  交独立 QA 用同条件复测。若 AC-2 仍未达 70%，带阶段数据分析是否回设计，不自行减少/合并
  写事务或放宽时钟语义。

## 9. 执行 17（续）：同版宿主回执核对与整合相邻用例

### 9.1 宿主持续负载回执（直接读取原文件核对）

原始文件：`test-results/host-issue192-_e3bdv6j/`（候选）、`test-results/host-issue192-90iedc8b/`
（改前基线）。详细核对见 `evidence/host-sustained-receipt.txt`。

- 同版：`snapshot.json` candidate_head=5705dc9、stage=development、candidate_seq=17；
  726 个 source_files 逐一 sha256 与本工作区相同（0 缺失、0 不一致）；夹具 5 文件哈希与基线回执相同。
- `receipt.json` sha256=4632ad98489a56505be91c49ee04dcb6d49f423f2b8713f1fcbc92de51fa91b5，
  exit_code 0，400.164 s，seed 10000。
- 六臂：D1 390.67 / G1 295.70 / D2 391.00 / G2 312.02 / D3 390.67 / G3 322.17 RPS；成功 100%。
- 门槛：中位比 312.02/390.67 = **79.87%**（≥70%）；逐轮 75.69/79.80/82.46%（均 ≥70%）；
  P95 增量 46.23/20.22/20.38 ms，中位 **20.38 ms**（≤100）；第 3 轮比第 1 轮 +6.77pp、
  P95 增量下降；`failures=[]`、`degraded_observed=false`。
- 轮后账务：三个网关轮均无 `accounting_issues`（AC-4.2/AC-7.4 同一断言）。
- 写入等待：27 行 `storage_wait_retry operation=finish_attempt attempt=1 error=context deadline exceeded`，
  `storage_write_failed` 0 行 → 瞬时等待被有界重试吸收，无粘性降级（对照改前 1.28%/0%）。
- 样本：6 个 JSONL 全部 200，无 error_code，无重复 request_id；sha256 与清单一致。
- 残余：阶段 SQL 中“期间费用”在约 6.8 万行时为 43.08 ms（p50），仅在配置费用预算时进入准入路径，
  属设计 §9 已声明残余，不在 AC-2 无限制主基准内；admissionClock 0.004 ms、日志分页 0.105 ms。

### 9.2 新增两个整合相邻定向用例（go-relay 自动发现）

| 用例 | 文件 | 钉住的行为 | 变异核验（已还原） |
|---|---|---|---|
| `TestBeginAttemptRetriesWhileWriterIsBusy` | `storage_wait_test.go:152` | 在路由选择后、决策/尝试事务前占用唯一写连接 2.5 s：`begin_attempt` 首次 2 s 超时后有界重试提交；请求 200、无降级、`request_attempts`/`route_decision` 各恰 1 行、结算完成；日志 `storage_wait_retry operation=begin_attempt attempt=1`，无 `storage_write_failed` | 把重试次数改为 1 → FAIL（503 storage_unavailable） |
| `TestRejectedStartFailureKeepsPublicContract` | `storage_terminal_test.go:304` | 拒绝路径（无可用凭据）写入注入硬错误：保留 `rejectWith` 包装、记录 `storage_write_failed operation=start_rejected error=…`、公开 503 逐字段不变、粘性 degraded、行数不再增长 | 改回 `storageFailure()` → FAIL（无操作名/类别） |

两用例与既有 `TestStorageFailureDiagnostics`、`TestTerminalWriteWaitRetriesAndSettles`、
`TestRequestStartRetriesWhileWriterIsBusy` 等一起以 `-race -count=3` 运行通过；完整定向集
（含 #189/#190/#197 相邻用例）`-race` 通过（61.8 s）。

### 9.3 本地门禁与结论

| 检查 | 结果 |
|---|---|
| `make format-check vet build` | 通过 |
| `make architecture-check` | `conformant`（architecture.json 未改） |
| AC-7/AC-8 与整合相邻定向集（`-race`，含 3 次稳定性） | 通过 |
| 写事务计数 | 10.00 提交/请求，其中 3 个 `console_clock`（集成后复测） |

AC-2.1–2.4 由同版宿主回执判定为**通过**；AC-1.1 引用改前基线回执；AC-1.2 阶段/CPU、AC-1.3 计划
由 `test-results/host-issue192-_e3bdv6j/optimized-seed-10000/` 与 `evidence/plans-optimized.txt` 提供。
真实供应商 **Not Run**（受控 50 ms 夹具只证明产品行为）。

待流水线：自动化回归运行 `make verify-change`（预期 `go-relay`、`go-relay-reports`、
`browser-console-quick`、`full-quick`），随后架构审查与独立 QA 用同一夹具/seed/门槛复测并保留
原始逐轮文件。界面无视觉变化，`visual_evidence=not_applicable`。

## 10. 执行 20：架构审查两条 regression 的返工

审查回执（`harness-output/review.json`）：base 5705dc9、candidate 8b0463c、exit 10、regressions 2、baseline 0。
逐条处理（完整证据见 `evidence/arch-review-fix.txt`）：

| 审查问题 | 处置 | 结果 |
|---|---|---|
| `dependency_direction`（new/extended）：`transientStorageWait` 在 `server.go` 中导入 sqlite3 并检查驱动错误码，策略层耦合驱动 | 将分类函数移入 `store.go`（驱动的选择与打开、事务预算同处），`server.go` 不再导入 sqlite3 / context；分类规则逐条不变 | `server.go` 0 处 sqlite3；`TestTransientStorageWaitClassification` 原断言通过 |
| `state_ownership`（worsened）：`advanceClock` 在可回滚的 persist 闭包内读写 `clockWarned`、写 `observed`，回滚尝试可锁存粘性警告，重试后发布值可能来自另一次尝试 | persist 仅在 `Commit` 成功后交出 `committed`/`drift`；提交后在 `clockMu` 下一次性发布 warn/`clockWarned`/`effectiveTime`（恢复主干“先提交后发布”语义） | 新增 `TestAdvanceClockLatchRequiresCommittedWrite`；对 8b0463c 的旧实现变异核验 FAIL（警告被回滚尝试锁存），修复后 PASS |

范围冻结：本轮只改上述两项。`routing.go`、`proxy.go`/`routed_proxy.go`、错误响应、事务重试口径与
精确时钟语义均保持审查候选（8b0463c）原样；相对该候选仅 `server.go`、`store.go`、`console_clock.go`
与 `storage_wait_test.go` 四个文件变化。

本地：`make format-check`、`go vet ./...`、`make build`、`make architecture-check`（conformant）通过；
定向集 `-race` 通过（含 #192 存储等待/终态/账务/计划用例、时钟恢复与预算边界、`TestConsoleRequestIDQueryAtScale/inprocess`）。
两个 ActualHTTP 变体因沙箱禁止监听（`bind: operation not permitted`）留宿主固定回归，非产品错误。
写事务数/语句/索引/并发未变（普通成功请求仍 10 提交/请求，3 个 console_clock）。

待流水线：`make verify-change`（预期 go-relay、go-relay-reports、browser-console-quick、full-quick）→ 架构审查 → 独立 QA。
宿主持续负载回执采集于上一文件集；本轮未改写路径事务数，若要求逐文件同哈希回执需宿主重采（见证据 I 段）。
界面无视觉变化，`visual_evidence=not_applicable`。

### 10.1 修复版同版宿主持续负载回执（执行 20 续）

`test-results/host-issue192-teobillz/`（核对明细见 `evidence/host-sustained-receipt-review2.txt`）：
snapshot 726 文件与当前工作区 sha256 逐项一致（candidate_seq=20、head 5705dc9）；receipt exit 0、
398.311 s、sha256 `679787367a…a279d`；夹具哈希与 f9c1860 基线相同。
- 六臂 RPS：D1 390.67 / G1 301.87 / D2 391.00 / G2 321.70 / D3 390.67 / G3 300.88；成功率均 100%。
- 中位比 **77.27%**（≥70%），逐轮 77.27/82.34/77.02%；P95 增量 22.93/20.32/24.78 ms，中位 **22.93 ms**（≤100）；
  第 3 轮较第 1 轮比例 -0.25pp、P95 增量 +1.85 ms，无库增长恶化。
- 网关轮 `accounting_issues` 均为空；`failures=[]`、`degraded_observed=false`；
  stderr 23 行 `storage_wait_retry`（finish_attempt 22、finish 1），`storage_write_failed` 0 行。
- 6 个逐请求 JSONL 哈希与清单一致，全 200、无 error_code、无重复 request_id。
- 对照 f9c1860 基线（90iedc8b）：11.7%、P95 增量 461.69 ms、逐轮变慢，保持引用不重跑。

同版定向复验：两个整合相邻用例 `TestBeginAttemptRetriesWhileWriterIsBusy`、
`TestRejectedStartFailureKeepsPublicContract` 与 `TestStorageFailureDiagnostics` 等以 `-race` 通过（17.7 s）。
AC-2 性能门槛在本版同版回执上通过，交固定回归；真实供应商仍未调用。
