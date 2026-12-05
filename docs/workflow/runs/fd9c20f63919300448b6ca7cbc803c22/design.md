# 设计方案：消除库增长导致的准入/查询热路径降速（Issue #192）

- Run：`fd9c20f63919300448b6ca7cbc803c22`；节点 design；执行 5（初版）、执行 16（复评返工增补）；日期 2026-12-05
- 基线：`f9c1860b3d040e75bf186b12741fe0419cd7a06c`（已含 #186 预算隔离修复 `a55e513`；AC-1.1 引用宿主已核回执，不重跑）。发布候选改为在主干 `5705dc9` 上合入原候选 stash `557e867d220` 的集成结果，仅解决 `internal/relay/proxy.go`、`internal/relay/routing.go` 冲突。
- 上游：`requirements.md`（节点 requirements，执行 15；§10 与 AC-7/AC-8 为复评 P1 增补）
- 结论：**Ready for Development**。主修复仍是局部性能修复：schema 13 纯索引、准入用量按需读取、时钟与日志分页走索引。执行 16 增补两件已发生且必须冻结的事：**(1)** 把“请求路径写入的有界等待重试”正式纳入本次 P1 缺陷修复的最小写路径变更（§2 D6 行、§3 D7、§11.2）；**(2)** 冻结精确时钟与分钟边界的持久化合同及写事务基线（§11.3）。协议、权限、账务规则、页面与包边界仍不变。
- 证据边界：G112 原始回执未随工作区提供，以 Issue 正文为事实输入；本方案中的设计期计划数字只用于选型，不是验收证据。复评阶段的宿主证据在 `test-results/host-issue192-90iedc8b/`（改前基线 exit 0、候选 P1 失败）与 `test-results/host-issue192-2kwu13l2/`（旧候选 exit 0，仅方向参考），原始文件由平台快照保留。真实供应商 Not Run。

## 1. 目标与本期范围

同一版本、同一隔离评测库、同一 50 ms 受控上游下，网关三轮各 60 秒的成功吞吐中位数不低于直连的 70%，P95 增量中位数不超过 100 ms，且库随轮次增长不再造成逐轮恶化；万级日志的精确查询、隔离与账务回归保持通过。对应验收：

- **AC-2.1/2.2/2.3/2.4**：50 ms、20 并发、60 秒、`D1,G1,D2,G2,D3,G3`；逐臂逐轮成功率 ≥99%；网关每轮吞吐 ≥直连中位数 70%、每轮 P95 增量 ≤100 ms；第 3 轮相对直连的吞吐比例不比第 1 轮低超过 10 个百分点、P95 增量不比第 1 轮高超过 50 ms。
- **AC-3.1/3.2**：准入/用量/待确认/`admissionClock`/结算计划不得对增长表做全表扫描或无界表达式/临时排序；日志按时间倒序分页不得先对全部 `requests` 做临时 B-tree 排序。
- **AC-4/AC-5/AC-6**：万级精确查询与隔离、账务与预算语义、旧库非破坏升级、固定入口与独立 QA 全部保留。
- **AC-7/AC-8（复评增补）**：瞬时持久化等待不得使请求失败或粘性降级；首次失败可诊断且公开 503 契约不变；时钟保持亚秒高水位，跨分钟不新增 request/token 计量。

**本期不做**：重写请求生命周期/路由/协议/前端；改预算金额、价格、错误码或计费规则；异步记账或以缓存换性能；删除/改写历史行；放宽 `synchronous`、外键或跳过预留/结算；生产部署与真实供应商联调。§3 D7 的有界等待重试只属失败处理，不等同于生命周期重写。

## 2. 基线定位（`f9c1860`）

| # | 位置 | 基线行为 | 本项处理 |
|---|---|---|---|
| D1 | `internal/relay/accounting.go:93-121` `usageFor` | 每次准入对租户、Key 各执行一次：`admissions` 上 6 个条件求和（无 owner 索引，全表扫描）、`charge_entries JOIN admissions` 聚合、`legacy_pending JOIN requests JOIN key_controls` 聚合；租户再加账单修正。**即使没有任何限额/预算配置也照常执行**。 | 拆成按需查询：只有对应限额/预算存在时才读该维度；同时给各维度建立 owner 索引。 |
| D2 | `internal/relay/accounting.go:308-316` `admissionClock` | 每条准入执行 `SELECT accepted FROM admissions ORDER BY julianday(accepted) DESC LIMIT 1`；表达式排序无法用普通索引，扫描并排序全部受理。 | 增加 `julianday(accepted)` 表达式索引，SQL 语义与排序键完全不变。 |
| D3 | `internal/relay/accounting.go:143-169` `pendingFeeBlock` | 待确认阻断已按 #186 的 tenant/key 范围查询；但 `admissions`/`legacy_pending` 无对应索引。 | 增加 `pending>0` 部分索引与 `legacy_pending(resolved=0)` 部分索引，查询文本与错误码不变。 |
| D4 | `internal/relay/console_storage.go:29-36` | `admissions` 仅有 `request_id` 主键；`tenant_id/key_id/period/minute/running/pending` 无索引；`legacy_pending` 无 `resolved` 索引；`bill_corrections` 无 `bill_id` 索引。 | schema 13 纯 `CREATE INDEX` 步骤。 |
| D5 | `internal/relay/console_reports.go:217`、`ledger_export.go:352` | 列表/导出按 `r.time DESC,r.id DESC` 分页；`requests` 无 `time` 索引，计划为扫描 `requests` 后 `USE TEMP B-TREE FOR ORDER BY`。 | 增加 `requests(time,id)`，倒序分页直接反向扫索引，无临时排序。 |
| D6 | `console_clock.go` / `requests` 写入 | 每请求另有 `advanceClock`、请求开始、准入、结束/结算事务；均为 O(1) 行操作。**复评 P1 实测**：单写者上一次瞬时等待（checkpoint/fsync/排队）超过 2 s 事务预算即 503，并把进程粘性 `degraded`，此后全部快速 503；宿主候选 round 1 仅 5,538/434,047 成功。 | **（执行 16 修订）** 不删除/合并任何写事务，也不改时钟粒度；只给可完整回滚的请求路径写入加有界等待重试（§3 D7、§11.2）。稳态成本不变，其余仍以阶段数据证明不随历史行数增长。 |

### 2.1 设计期探针（仅用于选型，不作为验收）

合成 20,000 行 `requests/admissions/charge_entries`、单租户单 Key、系统 `sqlite3` 3.51.0，`ANALYZE` 后测得：

| SQL | 改前计划 | 单次耗时 | 加索引/拆分后计划 | 单次耗时 |
|---|---|---|---|---|
| `admissionClock` | `SCAN admissions` + `TEMP B-TREE FOR ORDER BY` | 1–8 ms，随行数线性增长 | `SCAN admissions USING INDEX admissions_clock`（LIMIT 1 只读 1 项） | ~0.01 ms |
| 期末调用数 | `SCAN admissions` | 3 ms（20k） | `SEARCH ... USING COVERING INDEX admissions_tenant_period` | <0.1 ms |
| 分钟 RPM | `SCAN admissions` | 1 ms（8k） | `SEARCH ... USING COVERING INDEX admissions_tenant_minute` | <0.1 ms |
| 在途/预留/待确认 | `SCAN admissions` | <0.1 ms | `SEARCH ... USING INDEX admissions_tenant_held (tenant_id=?)` | <0.1 ms |
| 分钟已知 token | `SCAN admissions` + 逐行回表 | 16 ms（8k） | `SEARCH a USING INDEX admissions_tenant_minute` + `SEARCH c USING UNIQUE(request_id)` | 与分钟行数成正比 |
| 期间费用 | `SCAN charge_entries` | 6 ms（20k） | `SEARCH a USING INDEX admissions_tenant_period` + `SEARCH c USING UNIQUE(request_id)` | 与租户行数成正比 |
| 日志列表 | `SCAN requests` + `TEMP B-TREE FOR ORDER BY` | — | `SCAN requests USING INDEX requests_time`（无临时排序） | — |

探针结论：**默认未配置限额时，最大的成本不是索引缺失，而是无条件执行 `usageFor`**；配置限额时，owner+期间/分钟的索引范围聚合才是可接受上界。WAL `synchronous=FULL` 单次提交在本机探针约 0.1 ms，每请求 4 个 O(1) 事务不构成主要门槛；该数字只用于排除“写路径明显不可能达标”，实测以 AC-2 为准。

## 3. 设计决策

### D1 准入用量按需读取（核心）

新增包内纯函数与读取器（`internal/relay/accounting.go`，不新包）：

```go
type usageNeeds struct{ calls, rpm, tokens, concurrency, fee bool }

func admissionUsageNeeds(limits ResourceLimits, tokens *int64) usageNeeds {
    return usageNeeds{
        calls:       limits.Calls != nil,
        rpm:         limits.RPM != nil,
        tokens:      tokens != nil && limits.TPM != nil,
        concurrency: limits.Concurrency != nil,
        // budget==0 恒超限，不需要读取已用量
        fee: limits.Budget != nil && *limits.Budget != 0,
    }
}
```

- `admitReservation` 对每个 owner 调用 `readUsage(tx, owner, period, minute, admissionUsageNeeds(limits, request.Tokens))`；检查顺序与错误码原样保留（calls、rpm、tpm、concurrency、budget，先 tenant 后 key）。
- `usageFor`（管理端用量展示，`console_api.go:104`、`console_summaries.go:29`）保留原签名与全字段语义，内部改为 `readUsage(..., allNeeds)`；展示值（Calls/RPM/TPM/Concurrency/Fee/Reserved/Pending）逐项不变。
- 等价性：`overLimit` 对 nil 限额恒为 false；Fee/Reserved 只服务预算判断。因此跳过未配置维度不可能改变准入结果。此前“数据库错误导致 503”的作用面收窄到真正参与判定的查询；存储健康时行为不变。
- 退化场景：无任何限额/预算时，准入不再执行 5 条历史聚合，直接读取 PK 级限额/租户/价格/时钟并写入受理，成本与历史行数无关。

### D2 `admissionClock` 用表达式索引，不改查询语义

`CREATE INDEX admissions_clock ON admissions(julianday(accepted));`，查询加 `INDEXED BY admissions_clock`。理由：

- 保持与基线完全相同的排序键（`julianday(accepted)`），不依赖 RFC3339Nano 文本序，因此不受小数位长度/时区/回拨影响；
- 不引入新表、新写点或高水位回填，`accepted` 数据零改写；
- 空表、极小库与 20k 行均返回同一语义的最大值；原查询本身未定义并列时的具体行，索引实现同样只要求表达式最大值。

被否方案：改成 `ORDER BY accepted DESC`（RFC3339Nano 变长小数在“短分数是长分数前缀”时文本序与时间序不一致，无法证明等价）；新增时钟高水位表（多一个写点与迁移回填，收益相同）。

### D3 schema 13：纯索引步骤

新文件 `internal/relay/performance_schema.go`，`performanceSchemaLevel = 13`，DDL 为一次 `CREATE INDEX` 集合（详见 §4）；`applyPerformanceIndexes` 同时服务新装与 12→13 升级，`validatePerformanceIndexes` 通过 `sqlite_master` + `PRAGMA index_info` 校验名称与列。无表重建、无历史 UPDATE。

索引与用途：

| 索引 | 服务的查询 |
|---|---|
| `admissions_clock(julianday(accepted))` | 准入时钟 |
| `admissions_tenant_period(tenant_id,period)` / `admissions_key_period(key_id,period)` | 期间调用数、期间费用 join、账单关闭读取 |
| `admissions_tenant_minute(tenant_id,minute)` / `admissions_key_minute(key_id,minute)` | 分钟 RPM、分钟已知 token join |
| `admissions_tenant_held(tenant_id) WHERE running=1 OR pending>0 OR tokens_reserved>0 OR fee_reserved>0`（及 `_key_`） | 并发、在途 token/费用、待确认计数；只扫非零行 |
| `admissions_tenant_pending(tenant_id) WHERE pending>0`（及 `_key_`） | 待确认阻断的无界费用查询 |
| `legacy_pending_unresolved(period,request_id) WHERE resolved=0` | 历史待确认的调用数与分钟计数 |
| `requests_time(time,id)` | 日志列表/导出的时间倒序分页 |
| `bill_corrections_bill(bill_id,period)` | 租户用量展示的账单修正 join |

不新增 `key_controls(tenant_id)` 索引：日志可见性谓词在 `c.tenant_id` 上，若给该列建索引，规划器可能改为从 Key 集合驱动并重新引入排序，破坏 AC-3.2 的“无临时排序”；租户过滤列表保持按时间索引扫描。

### D4 热路径查询形状与目标计划

`readUsage` 只发出一条 owner 维度查询的组合；所有涉及增长表的读取都用 `INDEXED BY` 固定计划（schema 13 校验保证索引存在，缺失则打开失败而不是静默退化）：

| 读取 | SQL 形状（owner 列由 tenant/key 选择，索引名同步） | 目标计划 |
|---|---|---|
| calls | `SELECT count(*) FROM admissions INDEXED BY admissions_tenant_period WHERE tenant_id=? AND period=?` | `SEARCH admissions USING COVERING INDEX ... (tenant_id=? AND period=?)` |
| rpm | 同上，`minute` | `SEARCH ... COVERING INDEX (tenant_id=? AND minute=?)` |
| held | `SELECT sum(tokens_reserved),sum(fee_reserved),sum(pending),sum(CASE WHEN running=1 THEN 1 ELSE 0 END) FROM admissions INDEXED BY admissions_tenant_held WHERE tenant_id=? AND (running=1 OR pending>0 OR tokens_reserved>0 OR fee_reserved>0)` | `SEARCH admissions USING INDEX admissions_tenant_held (tenant_id=?)` |
| known tokens | `SELECT sum(c.input_tokens+c.output_tokens) FROM admissions a INDEXED BY admissions_tenant_minute CROSS JOIN charge_entries c ON c.request_id=a.request_id WHERE a.tenant_id=? AND a.minute=?` | `a` 用 minute 索引，`c` 用 `UNIQUE(request_id,ordinal,revision)` 前缀查找 |
| period fee | `SELECT sum(c.fee) FROM admissions a INDEXED BY admissions_tenant_period CROSS JOIN charge_entries c ON c.request_id=a.request_id WHERE a.tenant_id=? AND c.period=?` | `SEARCH a USING INDEX ... (tenant_id=?)` → `c` 按 `request_id` 查找；不依赖 `c.period=a.period` 的不变量 |
| corrections（仅租户） | `SELECT sum(c.amount) FROM bill_corrections c JOIN bills b ON b.id=c.bill_id WHERE b.tenant_id=? AND c.period=?` | `b` 用 `UNIQUE(tenant_id,period)`，`c` 用 new `bill_corrections_bill` |
| legacy calls | `... FROM legacy_pending l INDEXED BY legacy_pending_unresolved JOIN requests r ON r.id=l.request_id JOIN key_controls c ON c.key_id=r.key_id WHERE l.resolved=0 AND l.period=? AND c.<owner>=?` | unresolved 部分索引 → `requests` PK → `key_controls` PK |
| legacy rpm | 同上，条件为 `substr(r.time,1,16)=?` | 只扫未决历史行；`substr` 语义原样保留 |
| 待确认无界 | `... FROM admissions a JOIN request_prices p ON p.request_id=a.request_id WHERE a.<owner>=? AND a.pending>0 AND (p.max_input=0 OR p.max_output=0)` | `admissions_*_pending` 部分索引 → `request_prices` PK |

约束：`CROSS JOIN` 与 `INDEXED BY` 只用于固定计划，不改变连接语义；已知 token 与费用两列原本就是同一行集上的独立条件求和，拆成两条查询结果逐项相等（用参考实现差分测试证明）。

### D5 日志精确查询与分页

- 精确查询：`base + " AND r.id=?"` 继续使用 `requests` 主键；详情中的 attempts/prices/charge_entries 均按 PK/唯一索引读取。
- 列表/导出：仅新增 `requests_time(time,id)`；`ORDER BY r.time DESC,r.id DESC` 反向扫索引，无临时 B-tree。既有 `julianday(r.time)` 时间窗过滤文本不改，避免改变 `from/to` 边界语义；时间窗不是“全表排序”的来源。
- 租户过滤的 `count(*)` 仍按可见历史求值（无排序）；设计明确其代价随可见历史增长、没有毫秒级 SLA（需求未给），并在万级规模记录计划与实测延迟。

### D6 基准条件与残余

- AC-2 主基准**不配置任何限额/硬软预算**（需求 §6“不配置会触发 429 的限额/预算”），即默认管理员装配。这正是 G112 症状的配置：基线仍然无条件执行 `usageFor`。
- 配置限额/预算时的期间/分钟聚合仍与该 owner 当前期间/分钟行数成正比；本轮按 AC-3.1 允许的“按 owner/期间限定的索引范围扫描”处理，用 10k 规模计划与短探查记录，不作为 AC-2 门槛。要同时满足“配置限额下同等门槛”需要事务内用量汇总，会触及全部账务写入方并需回填，超出 AC-3.3 最小改动，本轮不做；若后续要求，另立设计。
- 阶段分析集中在准入/用量（含时钟）、结算、日志；`prices` 的 `ORDER BY julianday(effective)` 只扫该 alias/upstream 的少量价格行，不随历史增长，保持不动并在计划证据中标注上界。

### D7 请求路径写入的有界等待重试（执行 16；对应 §2 D6 行修订与 AC-7.2）

**触发事实**：唯一 SQLite 连接在 `synchronous=FULL`+WAL 下遇到 checkpoint/fsync/排队停顿，某次写入在 2 s 事务预算内未提交；旧实现把这次“已完整回滚的等待”当作存储故障，返回 503 并粘性 `degraded`，同一请求的受理停在 `running=1`、终态未写。宿主候选 round 1 的 18 个未完成请求、12 个 running admission、round 2/3 行数不增长与该形状一致。

**设计**（`internal/relay/store.go` 与 `server.go`，均在既有 relay 包内）：

```go
const storageAttemptTimeout = 2 * time.Second // 单次尝试预算
const storageAttempts = 3                     // 有界重试次数

func transientStorageWait(err error) bool // context.DeadlineExceeded/Canceled
                                          // 或 sqlite3 ErrBusy/ErrLocked
func retryStorageWait(operation string, attempts int, action func() error) error
```

- **只重试可完整回滚的写入**：`Store.Start`、`Store.advanceClock`、`beginAttempt` 的路由决策+尝试插入、`finishAttempt`、`Store.Finish`。硬错误（结构/索引/IO/约束等）第一次就返回，进入既有粘性 `degraded`；不重试、不吞错。
- **幂等性依据**：`Start` 是主键纯 INSERT；`Finish` 从 `request_attempts`/`charge_entries` 重推结算并只在 `state='started'` 上结算一次；`finishAttempt` 只更新 `finished_at IS NULL` 且请求仍为 `started` 的行；时钟 `UPDATE` 每次写入 `max(原值, store.wallTime())` 的精确观测值，重试与首次写同一语义。
- **不包裹**：准入事务（`admitWith` 的 `admitReservation` 写入）、`attempt_dispatches` 标记与延迟证据写。它们没有按次 deadline，只会等待连接，不会因等待被判失败；本轮不为它们新增超时，也不改变事务边界。
- **失败可诊断**：每次重试记录 `storage_wait_retry operation=<op> attempt=<n> error=<class>`；最终失败记录 `storage_write_failed operation=<op> error=<class>`（截断 160 字符、去换行，不含凭据/提示词/本机路径）。公开响应不变：HTTP 503、`type=relay_error`、`code=storage_unavailable`、原 `message`；`request_id` 仍按既有生成点（请求入口时钟写失败时为空，进入请求生命周期后为生成的 ID）。
- **保护不削弱**：重试耗尽后仍 `degraded.Store(true)` 粘性短路，健康端点 503、后续请求不再写库、行数不增长；`/healthz` 与故障注入契约用例保持。
- **时延上界**：单操作最坏 3×2 s；`Config.TotalTimeout`（默认 300 s）仍约束整请求。重试使用后台上下文，因此客户端断开后终态/结算仍会写完（`Finish` 原本即如此）。
- **对 AC-3.3 的影响（冻结）**：这是本轮唯一的写路径行为变化，且只处理“事务已回滚的等待”。事务集合与粒度不变（每成功请求 10 个同步提交，其中 3 个 `console_clock`，见 §11.3）、schema 不变、不新增表/列、不放宽 `synchronous`/外键、不异步记账、不改结算或时钟精度。需求 §10.4 已把该变化列为本次缺陷修复范围内，故 AC-3.3 仍成立，但不得再扩大：若为 AC-2.2 继续做查询级优化，须先回设计（§11.6）。

## 4. 迁移、升级与守恒（AC-5）

- `store.go`：`CurrentSchema = 13`；新装路径在 schema 12 步骤后调用 `applyPerformanceIndexes`。
- `upgrade.go`：新增 `if target >= performanceSchemaLevel && from < performanceSchemaLevel` 步骤，单事务执行 DDL + 校验 + `UPDATE meta SET version=13`；沿用“迁移前备份、失败回滚保留源库与备份”。`modelsRebuilt` 不受影响（13 不重建表）。
- `validateStorage`：`version >= 13` 时执行 `validatePerformanceIndexes`；索引缺失/列不符使 `Open`/`serve` 明确失败。
- 守恒断言（新测试）：12→13 前后 `requests/admissions/charge_entries/request_prices/legacy_pending/bills/bill_corrections` 行数、`sum(charge_entries.cost/fee)`、`bills.original_cost/original_fee` 完全相等；`PRAGMA integrity_check`、`foreign_key_check` 通过；重复 `upgrade` 返回 `already_current` 且不写备份；新装库与升级库的索引集合与目标计划一致。
- 失败路径：升级事务内任一 `CREATE INDEX` 失败（测试用同名冲突索引制造）→ 回滚，`meta.version` 保持 12，源行数与金额不变，备份保留。
- `cmd/model-relay/main.go` 部署契约：`upgrade_from` 增加 12，`backup_schemas`/`restore_schemas` 增加 13；`cmd/model-relay/deployment_test.go:41` 的数组长度/元素同步。`serve` 继续只接受 `relay.CurrentSchema`，schema 12 必须显式 `upgrade`。
- 文档：更新 `docs/engineering/sqlite-lifecycle.md`（schema 13、升级路径、索引归属、serve 门槛）。

## 5. 准入语义保持（R2/R3/R4 与 #186）

- 检查顺序与错误码不变：`tenant_calls_exceeded`、`tenant_rpm_exceeded`、`tenant_tpm_exceeded`、`tenant_concurrency_exceeded`、`tenant_budget_exceeded`，随后 Key 同序；`pendingFeeBlock` 四个范围化码与 `feeBudgetScope` 原样。
- `pendingFeeBlock` 仍只由硬费用预算触发；租户硬预算优先，其次 Key 硬预算；软预算/TPM 不拥有待确认阻断（#186 `TestPendingBudgetScope`、`TestMeteringPendingScope*`、`TestMeteringHistoricalPendingScope*` 必须继续通过）。
- 受理写入、预留、结算、取消、核对 revision、账单关闭与更正 SQL 均不改；`settleAdmission` 仍全部走 PK/唯一索引。
- 共享准入闸门 `admitReservation` 同时服务聊天、嵌入、语音合成/clone/design/异步；按需读取对 `Tokens == nil` 的字符计量同样成立（TPM 不参与）。

## 6. 持续负载与阶段剖析夹具（AC-1/AC-2）

### 6.1 落点

- `tests/latencyfixture/fixture.go`（扩展）：`Scenario.Fixed time.Duration`（>0 时固定输出延迟，零值保持现有时延剧本）；`CreateControlledTenant`/`IssueKeyFor` 复用管理 API 建立第二租户；`SeedHistory`（新文件）按确定性规则写同版 schema 的历史行。
- `tests/latency-experiment/sustained.go`（新）：持续负载臂、轮次编排、阈值判定、收据。
- `tests/latency-experiment/main.go`：只新增 `-sustained`、`-seed`、`-label`、`-evidence`、`-expect=degraded|pass`、`-plans` 标志；默认无标志路径完全不变（`make verify` 继续跑原时延实验）。
- `tests/latency-experiment/plans.go`（新）：对保留/新建评测库打印 `EXPLAIN QUERY PLAN`；冻结“改前形状”（f9c1860 原文，标注文件/行）与“改后形状”两组 SQL，自身不依赖 relay 内部常量，因此同一文件可覆盖到基线树。
- `Makefile`：新增 `perf-sustained`（直接调用上面的入口）；不改默认 `verify`/`verify-quick` 组成。

### 6.2 评测库与种子

每次运行新建临时目录与 SQLite 文件（`relay.InitConsole`，版本随二进制）；种子 ≥10,000 条，跨 ≥2 租户（主租户 + 受控第二租户），成功/失败混合，具备 `requests/admissions/request_prices/charge_entries`；金额与 token 为确定性合成值；`accepted/time` 位于当前期间内、早于运行时刻；不使用真实提示词。种子仅写入隔离评测库，不通过种子改写产品断言。

### 6.3 轮次、预热与口径

- 臂：直连（同一 50 ms 受控上游、夹具凭据、不写库）与网关（普通非流式请求，同一请求体/模型/Key）。
- 顺序 `D1,G1,D2,G2,D3,G3`；每臂每轮前 30 秒（或 600 个成功请求，先到为准）同并发预热，预热不计入 60 秒窗口；网关库增长连续累计。
- 20 并发，复用连接；成功 = HTTP 200 + 请求体完整读取；网关轮次结束后按时间窗统计 `requests` 状态，确认产品状态 `success`；计时窗口内不查详情、不截图、不收集日志。
- 每轮记录：开始/结束 UTC、`requests/admissions/charge_entries/legacy_pending` 行数、请求数/成功数、吞吐、P50/P95/均值（nearest-rank）、上游时延分布（夹具记录，核对中位约 50 ms）。
- 阈值由夹具直接判定（优化臂 `-expect=pass` 非零退出）：逐臂逐轮成功率 ≥99%；网关每轮吞吐 ≥直连中位数 70%；每轮 P95 增量 ≤100 ms；中位数门槛；第 3 轮相对第 1 轮的 10 个百分点/50 ms 退化上限。基线臂 `-expect=degraded` 只采指标并记录实际降速。
- 轮后账务断言（增量口径）：完成的受理 `running=0`、预留释放、已知用量 `pending=0`；每个成功请求恰有确认费用一次、失败/拒绝无确认费用；成功/失败计数与受理数对账。预算/#186 语义由现有 `go-relay` 用例覆盖。

### 6.4 阶段剖析

同一轮次内采集，阶段名称与口径改前/改后一致：

| 阶段 | 口径 |
|---|---|
| 准入与用量读取 | 轮内 30 秒 CPU pprof（`-cpuprofile`）按函数归属 `admitWith/admitReservation/usageFor/readUsage/limitsFor/admissionClock` 的累计占比；加上评测库上各条 SQL 的 100 次中位耗时（轮后采集） |
| 受控上游等待 | 夹具 `Timing`（50 ms 固定）与客户端总时延的差值分布 |
| 结算与记账 | pprof 中 `Finish/settleAdmission/aggregateUsage/microCharge` 累计占比 + SQL 耗时 |
| 日志精确查询与分页 | 轮后管理 API：完整请求 ID 精确查询与列表分页各 50 次，记录 P50/P95/扫描行数 + `EXPLAIN QUERY PLAN` |

`pprof` 以文本 `-top` 输出与原始 profile 一起保留；原始 profile 只放 `test-results/`（不提交）。

### 6.5 改前基线复采（AC-1.1）

> **执行 16 起：改前基线已由宿主回执满足（需求 §10.1），不再重跑。** `test-results/host-issue192-90iedc8b/baseline-seed-10000/` 已在 `f9c1860` + 同夹具哈希下跑完六臂，QA 已核实际重现退化；本小节仅保留通用复采方法，供夹具哈希变化或需重新冻结基线时使用。

在 `f9c1860` 的独立解包树中运行同一夹具：`git archive <f9c1860> | tar -x -C <tmp>`，把分支上的夹具文件（`tests/latencyfixture/*.go`、`tests/latency-experiment/{main.go,sustained.go,plans.go}`）以未提交覆盖方式复制进去，记录覆盖文件 sha256 与 `git rev-parse HEAD`；用同一 `-seed`、同一标志、同一机器、同一评测库脚本跑 `-expect=degraded`。改后在同一分支候选上以相同夹具哈希跑 `-expect=pass`。若默认万级种子未复现 Issue 所述降速，按 AC-1.1 在同一口径内提高历史规模并记录理由。改前/改后 `-plans` 分别在各自树新建库并输出计划文本。

## 7. 持久测试与选测（AC-4/AC-6）

| 用例 | 文件（现有分组） | 断言 |
|---|---|---|
| `TestPerformanceIndexUpgradeConservation` | `internal/relay/performance_schema_test.go`（`go-relay`） | 12→13 行数/金额守恒、完整性/外键、索引集合、重复升级幂等、新装/升级计划一致 |
| `TestPerformanceIndexMigrationFailureRetainsSource` | 同上 | 索引冲突时回滚，版本 12、数据与备份不变 |
| `TestPerformanceQueryPlans` | 同上 | 见 §3 表：增长表只允许 `SEARCH ... USING INDEX` 或带索引的 `SCAN`；不得出现无索引 `SCAN admissions/charge_entries/requests/legacy_pending` 或 `USE TEMP B-TREE FOR ORDER BY`；tenant/key 两列都断言 |
| `TestAdmissionUsageMatchesFullAggregates` | `internal/relay/accounting_usage_test.go`（`go-relay`） | 随机行集上按需读取与“原三段聚合”参考实现逐字段相等；覆盖无限额、calls/rpm/tpm/concurrency/budget 各组合与 pending |
| `TestAdmissionUsageNeeds` | 同上 | 需求矩阵（`Budget==0` 不需读取等） |
| `TestConsoleRequestIDQueryAtScale` | `console_request_id_query_test.go`（`relay-reports` → `go-relay-reports`） | ≥10,000 条、≥2 租户：完整 ID 命中 1 条、前缀/子串/空白未知 ID 不命中、AND 组合过滤、跨租户/角色返回 0 或 404/403；既有小数据用例不删不弱化 |
| 持续负载/阶段/计划 | `tests/latency-experiment`、`tests/latencyfixture`（`verify-support` → `full-quick` 的默认模式不变） | 见 §6；证据运行由 `make perf-sustained` 显式执行 |
| AC-7/AC-8 持久用例 | `internal/relay/storage_wait_test.go`、`storage_terminal_test.go`、`console_clock_recovery_test.go`、`boundary_test.go`、`tests/browser/console-faults*.mjs`（均为现有分组） | 见 §11.2–§11.4：等待重试、时钟亚秒/恢复、日志与公开契约、分钟边界；无需新增规则 |

- 选测：改动 `accounting.go/store.go/新 schema` → `go-relay` + `browser-console-quick`；`console_request_id_query_test.go` → `go-relay-reports` + `browser-console-quick`；`cmd/**`、`Makefile`、夹具 → `full-quick`。**无需修改 `tests/change-rules.json`**：所有新文件落在既有规则路径内（`internal/relay/*.go`、`internal/relay/*_test.go`、`tests/latency-*`、`cmd/**`、`Makefile`）。回归节点运行 `make verify-change`，实际选中的组必须全部退出 0。
- 证据：`docs/workflow/runs/<run>/development/implementation.md` 建立 AC→用例→运行回执映射；保留改前/改后逐轮摘要 JSON、阶段剖析文本、CPU `-top`、两份计划文本、日志查询延迟；逐请求原始 JSONL 与 profile 只留在 `test-results/`（已忽略），收据不写凭据/提示词/绝对路径/数据库文件。

## 8. 验收映射

| 验收 | 设计落点 | 持久用例/证据 |
|---|---|---|
| AC-1.1 同版基线 | 需求 §10.1：引用宿主 `f9c1860` 六臂回执，不重跑；`test-results/host-issue192-90iedc8b/baseline-seed-10000/` | 宿主 `baseline` receipt/rounds/summary 与夹具 hash；QA 已核实际重现退化 |
| AC-1.2 阶段剖析可比 | §6.4 固定阶段表 + 30s pprof | `baseline-phase-profile.txt` / `optimized-phase-profile.txt` |
| AC-1.3 计划与瓶颈 | §3 目标计划表 + §6.5 `-plans` | `baseline-plans.txt` / `optimized-plans.txt` |
| AC-2.1–2.4 持续负载门槛 | §6.3 夹具逐轮判定（含逐轮 70%/100ms/10pp/50ms） | `optimized-rounds.json`、`sustained-summary.json` |
| AC-3.1 热路径计划 | §3 D4 owner 索引 + `INDEXED BY` | `TestPerformanceQueryPlans` + 计划文本 |
| AC-3.2 日志计划 | §3 D5 `requests_time` | 同上；万级列表计划与延迟 |
| AC-3.3 最小改动 | 索引/迁移/查询形状/夹具 + §3 D7 的 P1 有界等待重试（唯一写路径行为变化，已冻结） | 无生命周期/协议/前端改动；事务集合与粒度不变 |
| AC-4.1 万级精确查询与隔离 | §7 新规模用例 | `TestConsoleRequestIDQueryAtScale`（InProcess+ActualHTTP） |
| AC-4.2 账务/预算回归 | §5/§6.3 轮后增量断言 | 现有 metering/#186 用例 + 轮后断言回执 |
| AC-4.3 相邻行为 | 未改协议/页面；选测含浏览器旅程 | `go-relay`、`browser-console-quick`、`go-relay-reports` |
| AC-5.1/5.2 迁移守恒 | §4 | `TestPerformanceIndexUpgradeConservation`、失败回滚用例 |
| AC-6.1/6.2/6.3 证据/入口/QA | §6/§7 | `implementation.md`、`make verify-change` 回执、QA 同条件复测原始文件 |
| AC-7.1 首次失败可诊断 | §3 D7 日志与操作名 | `TestStorageFailureDiagnostics`（新增，go-relay）；重试/最终日志原文 |
| AC-7.2 瞬时等待后成功且账务一致 | §3 D7 有界重试 + 幂等 | `TestRequestStartRetriesWhileWriterIsBusy`、`TestTerminalWriteWaitRetriesAndSettles`（go-relay） |
| AC-7.3 降级保护与公开错误 | §3 D7 粘性 degraded 保持 | `TestHeaderBoundaryAndFailureContract`、`TestStorageFailureDiagnostics`、`health_test` |
| AC-7.4 轮后账务 | §6.3 轮后增量断言（与 AC-4.2 同一断言） | `make perf-sustained` 的 `accountingIssues`，集成后重跑 |
| AC-8.1 亚秒高水位 | §11.3 精确纳秒持久化 | `TestClockPersistsExactSubSecondHighWater` |
| AC-8.2 恢复/截止不变且新用例能捕捉回归 | §11.3 | 既有恢复/截止用例 + `TestConsoleClockRecoverySubSecondInProcess` + 变异验证记录 |
| AC-8.3 跨分钟不新增计量 | §11.3 分钟归属与浏览器断言 | `assertRotationLimitsUnchanged` 的 Node 用例、`console-faults` 旅程、`TestTerminalWriteWaitRetriesAndSettles/crosses_minute`、`TestUsageMinuteWindowBoundary` |
| AC-8.4 写事务集合与证据 | §11.3 基线：10 提交/请求、3 个 console_clock、未合并 | commit hook 计数回执；本设计即基线记录 |

## 9. 风险、失败处理与回滚

- **配置限额时的残余聚合**：期间费用/分钟 token 仍随 owner 当前窗口行数增长。AC-2 在无限制配置下判定；配置限额的短探查只记录计划与成本。若 QA 坚持在配置限额下复测 AC-2，必须先回到需求/设计决定是否引入事务内用量汇总（触及全部账务写入方），不得以缓存或跳账换取。
- **测量风险**：预热量不足、连接未复用、窗口内查详情都会污染 P95/吞吐；夹具固定前述口径并在收据记录参数。基线必须实际复现降速（AC-1.1）。
- **计划稳定性**：分区索引/表达式索引用 `INDEXED BY` 固定，`validatePerformanceIndexes` 保证存在；计划测试用 10k 种子并 `ANALYZE`，避免小库规划器直扫导致误判。
- **迁移成本**：大库建索引一次性耗时并占磁盘，位于迁移前备份之后、单事务内；失败回滚保留源库与备份（AC-5.1）。
- **写路径不确定性**：若改后 AC-2 仍不达标，按阶段剖析区分“残余历史聚合”与“固定 per-request 事务”，前者按 §3 D4 收敛，后者属于请求生命周期/持久化策略，需带数据回到需求/设计，不放宽 `synchronous`、不跳过预留/结算。
- **重试的业务风险（执行 16）**：有界重试只在事务已完整回滚时重复，硬错误不重试；但单操作最坏累计约 3×2 s（含首次尝试；连接 `_busy_timeout=2000` 与按次 deadline 同量级），写入长时间停顿时会推高该请求时延（不改变成功判定，超时仍按既有 504/取消路径）。重试日志按请求路径写入，负载失败窗口可能放大 stderr 量；日志只含操作名与截断错误类别，不含凭据/提示词/路径。若未来减少写事务（如按秒合并时钟），须先带回设计与持久化证据。
- **集成风险**：`proxy.go`/`routing.go` 冲突只能按语义合并（§11.1），不得整文件取一侧；任何一边丢失 #189 重试头、#190 SSE 恢复或本轮时钟/等待语义都会造成可观察回归。合并后先跑定向用例再跑固定入口。
- **性能预期**：重试不减少稳态写事务，因此不预期提升 AC-2 吞吐；它修复的是 1.28%/0% 成功率与三轮中断。旧候选 `host-issue192-2kwu13l2` exit 0（网关 312–326 RPS、直连 384–385、P95 增量约 19–27 ms）只证明方向可行，不替代集成后复跑。
- **回滚**：schema 13 仅新增索引；如需回滚到 12，可用迁移前备份恢复，索引不影响历史读语义。产品不自动降级。
- **架构**：无新包/新组件/新接口/权限变化；执行 16 重新核对 `architecture.json`：`relay` 模块仍覆盖 `internal/relay/*.go`，`performance_schema.go` 与新测试均在该模块内，`cmd/**` 只改版本契约数组，`tests/**` 不在 `source_roots`。`architecture.json` 不需要修改；`make architecture-check` 与流水线架构评审应继续通过。

## 10. 下游工作

1. **（执行 16 起）先完成集成**：在主干 `5705dc9` 上按 §11.1 只解开 `internal/relay/proxy.go`、`internal/relay/routing.go` 冲突，保留 #189/#190/#197 与候选的等待/时钟语义；工作区其余候选文件不动。
2. 集成后先按 §6.3 在宿主用同一夹具、同一 seed（10000）、同一命令 `make perf-sustained` 核查三对 60 秒；改前引用 `test-results/host-issue192-90iedc8b/baseline-seed-10000/` 的 f9c1860 回执，不重跑；旧候选 `host-issue192-2kwu13l2` 只作方向参考。性能未过时不得先跑 25 分钟固定回归。
3. 性能过后按 §11.4 补/对齐 AC-7/AC-8 持久用例（含新增日志/公开契约用例），跑定向 go-relay；再按 §4/§3 保持 schema 13 与查询形状，运行 `make verify-change`，`implementation.md` 建立 AC→用例→回执映射。
4. 证据脱敏后交回归与独立 QA；QA 用同一夹具、同一 seed、同一门槛独立复测并保留原始逐轮文件，且核对成功请求 P95、轮后账务与写事务计数。

## 11. 复评返工增补（执行 16）：AC-7 / AC-8 与集成冻结

### 11.1 集成范围与冲突解析规则

发布候选 = 主干 `5705dc9` + 原候选 stash `557e867d220`；只允许整合 `internal/relay/proxy.go`、`internal/relay/routing.go` 的实际冲突（需求 §10.1）。按语义合并，禁止整文件取任一侧：

1. **`proxy.go`**：保留主干的 `rejectWith`/`paramFailure`（#197 字段定位）、`admitWith` 四返回值与 `retryAfter`/`retryFailure`（#189 RPM 重试头）；把 `Start`/`Finish`/拒绝路径的失败处理改为候选的 `storageFailureCause(operation, err)`。公开 body、状态码与 `Retry-After` 行为不变。
2. **`routing.go`**：保留主干 `beginAttempt` 四返回值、`coolingUntil`、`cooldownRetryAfter` 与调用方的 `Retry-After` 设置/删除；把路由决策+尝试插入改为候选的 `persist()` + `retryStorageWait("begin_attempt", …)`；所有读取/时钟失败经 `fail(err)` 记录 `begin_attempt` 并返回 `storage_unavailable`；`finishAttempt` 保持 `retryStorageWait("finish_attempt", …)`。
3. **`routed_proxy.go`**：保留主干 #190 的 SSE 恢复、重试头删除与冷却语义；`finishAttempt` 失败调用 `storageFailureCause("finish_attempt", err)`；`beginAttempt` 已记录 cause 时不再在 `routedGenerate` 中重复 `storageFailure()`；`dispatch_mark`、延迟证据等写失败保留 cause 日志。
4. **`server.go`**：保留主干 `failureFields`/`paramFailure`/`retryFailure`，加入候选的 `storageFailureCause`/`transientStorageWait`/`storageErrorText`；粘性 `degraded` 与 `/healthz` 契约不变。
5. 其余文件按 stash 候选原样；不得把与 #189/#190/#197 冲突的旧实现带回来。冲突合并后 `go build ./...`、定向用例通过，再进入持续负载。

### 11.2 AC-7 设计落点（持久化等待与降级保护）

| AC | 设计 | 持久用例（文件 → 组） |
|---|---|---|
| AC-7.1 | §3 D7 日志：重试与最终失败均含 `operation` + `error` 类别；不记录凭据、提示词、路径 | **新增** `TestStorageFailureDiagnostics`（`storage_terminal_test.go` → go-relay）：注入硬失败并捕获日志，断言操作名/类别出现且无敏感内容 |
| AC-7.2 | §3 D7 有界 3×2 s 重试；只对 deadline/canceled/BUSY/LOCKED；幂等写入 | `TestRequestStartRetriesWhileWriterIsBusy`、`TestTransientStorageWaitClassification`（`storage_wait_test.go`）、`TestTerminalWriteWaitRetriesAndSettles`（same_minute/crosses_minute，`storage_terminal_test.go`）→ go-relay |
| AC-7.3 | 重试耗尽 → `storage_write_failed` + 粘性 `degraded`；公开 503 结构不变；后续请求与行数不增长 | `TestHeaderBoundaryAndFailureContract`、`TestStorageFailureDiagnostics`、`health_test` 的 degraded/closed 分支 → go-relay |
| AC-7.4 | 与 AC-4.2 同一轮后断言：完成受理 `running=0`、预留释放、已知用量 `pending=0`、每成功请求恰 1 条确认费用、失败/拒绝无确认费用、计数对账 | `make perf-sustained` 的 `accountingIssues`（`tests/latency-experiment`）→ 宿主；集成后重跑 |

- 失败样本的 P95、失败轮部分成功数、SQL 计时均不得用于 AC-2.2/AC-2.3（需求 §10.1）。
- 首次失败可诊断以受控复现的日志为准：`TestStorageFailureDiagnostics` 必须覆盖“重试成功仍记录 `storage_wait_retry operation=… attempt=1 error=…`”和“最终失败记录 `storage_write_failed operation=… error=…`”两种。

### 11.3 AC-8 精确时钟与分钟边界合同（含 AC-8.4 写事务基线）

**持久化合同（不变）**：`advanceClock` 在请求入口、准入事务前、路由选择各观测一次，每次都把 `store.wallTime()` 的**精确纳秒值**与库内值取最大后写回；不截断到整秒、不向未来取整、不改变 UTC 分钟/期间归属，也不把已失效状态在重启/回拨后恢复有效（需求 R11、AC-8.1/8.2）。

**写事务基线（AC-8.4，本轮记录）**：普通成功请求仍是 **10.00 个同步提交/请求**，其中 **3 个 `console_clock`**；提交点包括请求入口（`server.go:265`）、`routing.beginAttempt`、`admitWith`。本轮**未删除或合并任何写事务**，只在其外包裹有界重试；因此 AC-8.4 的“删除/合并须附持久化证据”目前不适用。若后续为 AC-2.2 做查询级优化而触及写事务集合，必须先回设计并补重启/回拨/恢复证据，不得以“同秒不写”或缓存时钟换取吞吐。

| AC | 设计 | 持久用例/证据 |
|---|---|---|
| AC-8.1 | 同秒 .100→.900 两次观测，持久值必须 .900；关闭重开、宿主回拨到 .100 后 `now()` 仍 .900 | `TestClockPersistsExactSubSecondHighWater`（`storage_wait_test.go`） |
| AC-8.2 | 既有过期/撤销/轮换/邀请恢复与精确截止用例原样；新增同秒截止（+400 ms）变体；先证明能捕捉“按秒合并/向未来取整” | `TestConsoleClockRecoveryInProcess`/`ActualHTTP`、`TestConsoleClockRecoverySubSecondInProcess`、`TestConsoleGenerationExactDeadline`；变异验证记入 `implementation.md`（不提交临时代码） |
| AC-8.3 | 分钟归属覆盖读取起止或用受控时钟固定；跨分钟旋转不新增 request/token；同分钟逐字段一致；有独立已知新窗口请求时以其为基准 | 浏览器 `assertRotationLimitsUnchanged` + `tests/browser/console-faults.test.mjs`；`console-faults` 旅程（三视口）；`TestTerminalWriteWaitRetriesAndSettles/crosses_minute`；`TestUsageMinuteWindowBoundary` |
| AC-8.4 | 见上：10 提交/请求、3 个 console_clock、未合并；未删除写事务 | 本设计记录 + `focused-regression.txt` 的 commit hook 计数 + 集成后复测计数 |

**分钟归属语义**：准入的 `period/minute` 由 `admitWith` 内 `admissionClock(transaction, store.now())` 在同一事务中一次确定并写入受理；读取与写入使用同一值，因此边界读不会归错窗。终态等待/重试不重新计算该归属。浏览器侧用“读取开始/结束同分钟”固定快照；若跨分钟，则 `usage.rpm/tpm` 必须为 0（该段没有网关调用），其余字段逐项一致，且旋转恢复期间无上游派发。

### 11.4 持久用例与选测规则（执行 16）

| 用例/文件 | 组（现有规则） | 说明 |
|---|---|---|
| `internal/relay/storage_wait_test.go`、`storage_terminal_test.go` | `relay-go-tests` → `go-relay` | 新增 AC-7/AC-8 用例；无需改 `tests/change-rules.json` |
| `internal/relay/console_clock_recovery_test.go`、`boundary_test.go`、`health_test.go` | `relay-go-tests` → `go-relay` | 恢复/截止/降级契约保持 |
| `internal/relay/accounting.go`、`proxy.go`、`routing.go`、`routed_proxy.go`、`console_clock.go`、`store.go`、`performance_schema.go` | `relay-go-shared` 或 `relay-go-local` → `go-relay` + `browser-console-quick` | 共享路径；浏览器旅程必须通过 |
| `tests/browser/console-faults.mjs` | `browser-harness-mjs` → `browser-console-quick` + `node-frontend` | 旋转/分钟边界断言 |
| `tests/browser/console-faults.test.mjs` | `node-test-files` → `node-frontend`（matched 文件） | 同分钟逐字段一致、跨分钟零新增计量 |
| `tests/latency-experiment/**`、`tests/latencyfixture/**`、`Makefile` | `verify-support`/`toolchain` → `full-quick` | 夹具未改；sustained 仍由 `make perf-sustained` 显式执行 |

### 11.5 不变项（本轮明确保留）

- schema 13；`admissions` 上 9 个索引 + `legacy_pending_unresolved`/`requests_time`/`bill_corrections_bill` 共 12 个索引，不增删（§3 D3）。
- AC-2 口径与门槛：50 ms、20 并发、60 s、`D1,G1,D2,G2,D3,G3`；逐臂逐轮成功率 ≥99%；每轮网关成功吞吐 ≥直连中位数 70%；成功请求 P95 增量 ≤100 ms；第 3 轮比例下降 ≤10pp、P95 增量增长 ≤50 ms。失败 503 的 P95 不参与判定。
- AC-4/AC-5 语义：万级精确查询与隔离、账务/预算/待确认/核对/账单、旧库非破坏升级与守恒、失败回滚全部保持。
- 角色、权限、协议、页面、真实供应商范围不变；`architecture.json` 不变。
- **架构裁剪（最小必要设计）**：本轮不新增能力域、领域对象、独立 ID、公开接口或状态机；`retryStorageWait` 只是 relay 模块内的失败处理机制，事实源仍是既有 `requests`/`admissions`/`charge_entries` 与 `console_clock`，权威写入路径仍是既有网关/准入/结算事务。没有需要独立生命周期或权限的新接缝，因此不引入新包、适配器或配置项。

### 11.6 待验与后续（不阻塞开发）

- 集成后必须重跑：AC-2.1–2.4（宿主同夹具三对 60 秒）、AC-1.2 候选 CPU 剖析、AC-4.2/AC-7.4 轮后账务、AC-6.3 独立 QA。
- 若集成后 AC-2 仍略低于 70%，按阶段数据判断是否属于“每请求约 25 条查询”的固定成本；任何进一步查询级优化（含减少/合并写事务）都必须先回到设计，冻结新的证据与语义，不在本设计内自行扩大。
- 旧候选 `host-issue192-2kwu13l2` 的 exit 0 只作方向参考；不得替代集成后复跑，也不得据此宣布 AC-2 通过。
- 会改变架构的未知项：无。剩余未知仅为集成后的性能与证据是否达标（AC-2、AC-1.2、AC-4.2/AC-7.4、AC-6.3），不涉及能力、边界或数据所有权；若出现，按 §11.6 回到设计而不是在本轮内自行扩大。

## 12. 参考

- SQLite 部分索引：https://www.sqlite.org/partialindex.html
- SQLite 表达式索引：https://www.sqlite.org/expridx.html
- SQLite 查询规划器：https://www.sqlite.org/optoverview.html
- SQLite WAL 与 `synchronous`：https://www.sqlite.org/wal.html
