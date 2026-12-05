# SQLite 独立运行入口与生命周期

本文说明 `SQLITE_PATH` 与六条生命周期命令（`init`、`serve`、`upgrade`、`backup`、`restore`、`reset-password`）的实现契约。代码位于 `cmd/model-relay/main.go`、`internal/relay/location.go`、`internal/relay/store.go`、`internal/relay/upgrade.go`、`internal/relay/backup.go`。

## 1. 坐标模型

```go
type Location struct {
    Database string // 绝对路径，SQLite 数据库文件
    KeyFile  string // 绝对路径，独立主密钥
    DataDir  string // 默认布局为安装目录；自定义布局为数据库父目录
    Custom   bool   // true 表示由 SQLITE_PATH 选择数据库文件
}
```

- 命令层解析参数后用 `os.LookupEnv("SQLITE_PATH")` 读取一次环境，并记录 `--data-dir` 是否被显式传入（`flag.Visit`）。`relay` 包不读环境变量：`relay.ResolveConfiguredLocation` 接收可选值，便于单测与注入。
- 默认布局（未设置 `SQLITE_PATH`）：`Database=<abs(--data-dir)>/relay.db`、`DataDir=<abs(--data-dir)>`、`KeyFile=<abs(--key-file)>`、`Custom=false`。
- 自定义布局：`Database=<abs(SQLITE_PATH)>`（相对路径按当前工作目录；父目录解析符号链接后取真实路径）、`DataDir=父目录`、`KeyFile=<abs(--key-file)>`、`Custom=true`。
- 任何文件系统副作用之前完成解析与冲突检查；`SQLITE_PATH` 与显式 `--data-dir` 同用立即失败。

## 2. 路径校验与拒绝规则

| 条件 | 结果 |
|---|---|
| `SQLITE_PATH` 设置且显式传 `--data-dir` | `--data-dir cannot be combined with SQLITE_PATH` |
| `SQLITE_PATH` 设置但为空/全空白/含 NUL、CR、LF | `SQLITE_PATH must not be blank` 或 `invalid SQLITE_PATH` |
| 父目录不存在或不是目录 | `SQLITE_PATH parent directory must exist` |
| 父目录是符号链接 | 解析真实父目录后继续 |
| 目标已存在且是普通文件 | `init`/`restore` 拒绝；`serve`/`upgrade`/`backup`/`reset-password` 接受 |
| 目标是目录、符号链接、设备、FIFO 等 | `SQLITE_PATH must be a regular file path` |
| 目标不存在 | `init`/`restore` 允许；其余命令报 `installation missing`，绝不自动创建 |
| 密钥与数据库规范化后相同，或等于 `-wal`/`-shm`/`.lock` | `key must be separate` |
| 密钥与数据库是同一 inode（硬链接，`os.SameFile`） | `key must be separate` |
| 备份输出已存在 | 备份以 `O_CREATE\|O_EXCL` 打开，失败即拒绝，不覆盖 |

网络文件系统上的 SQLite 与 `flock` 不受支持；必须使用本地磁盘。工具不做不可移植的自动探测。

## 3. 权限

- `main` 启动即 `syscall.Umask(0077)`；新建数据库、密钥、锁、备份为 0600，默认布局数据目录为 0700。
- 打开安装后对已存在的数据库、密钥、`-wal`/`-shm`、锁执行收紧：权限宽于 0600 即 `chmod`，无法收紧则报错退出；默认布局数据目录收紧到 0700（`tightenInstallation`）。
- 不把密钥、数据库、WAL、备份写入源码目录、仓库、日志或标准输出；`init` 只输出一次性管理员密码。

## 4. 单实例锁

- 每个数据库持有 `<database>.lock`（`flock(LOCK_EX|LOCK_NB)`）；不同数据库可并行。默认布局为兼容旧安装，同时持有 `<data-dir>/.lock` 与 `<data-dir>/relay.db.lock`；自定义布局只持有 `<database>.lock`。
- `serve` 期间 `backup`/`upgrade`/`reset-password`/`restore` 因锁冲突失败。正常退出只释放 `flock`，锁文件保留为无害标记；失败清理只删除本次创建且未被他人持有的锁文件。

## 5. 六命令行为

| 命令 | 前置 | 成功结果 | 失败与清理 |
|---|---|---|---|
| `init` | 目标不存在；密钥不存在；默认布局数据目录为空 | 打印一次性管理员密码；数据库/密钥/锁 0600 | 只清理本次创建的临时文件、密钥、空数据目录与锁；不覆盖既有数据库或密钥 |
| `serve` | 数据库为普通文件；密钥匹配；schema 13 | 监听 loopback，`/healthz` 报告实际 schema；启动服务端视频轮询 worker 与后台长文本语音 worker（启动点即以 defer 注册 stop；stop 自取消派生 context 后等待在途轮询，任何返回路径先于 store 关闭解开 worker） | 缺失/非普通文件/密钥不匹配/非 schema 13/锁冲突/监听失败均非零退出，安装保留；worker 收尾由 defer 兜住，不留轮询 goroutine |
| `upgrade` | 数据库存在；`--output` 为新文件 | schema 1/2/3/4/5/6/7/8/9/10/11/12→13，返回 `migrated` 或 `already_current` | 先备份；单事务迁移（12→13 仅 CREATE INDEX 集合，11→12、10→11、9→10 仅 CREATE TABLE/INDEX，8→9 仅三条 ALTER，7→8、6→7 与 5→6 的 models 重建在事务外以连接级 pragma 关闭外键，提交后恢复）；失败回滚、源数据与备份保留 |
| `backup` | 数据库存在；`--output` 新文件 | checkpoint(TRUNCATE) 后生成含 manifest 与 sha256 的 tar，0600 | 锁冲突/输出已存在/checkpoint 未完成即失败，删除本次输出 |
| `restore` | 归档有效；目标不存在（默认布局要求空目录）；密钥匹配归档 | 校验条目、大小、checksum、schema 与管理员后原子发布 | 校验失败不发布；清理临时目录；绝不覆盖既有目标 |
| `reset-password` | `--password-stdin`；数据库存在；密钥匹配 | 事务内替换管理员密码盐/哈希 | 输入为空/超长/锁冲突/密钥不匹配即失败，不回显密码 |

`deployment-contract` 为只读命令，输出 `storage.sqlite_path: true` 并保持 `contract_version: 1`；它不创建任何文件。

## 6. 初始化与恢复的原子发布

- `init`：校验后取锁 → 0600 独占创建密钥 → 在同目录以 `journal_mode=DELETE` 创建 `<database>.init-<random>.tmp` 并写入完整 schema 13 → 提交后 `fsync` 数据库与目录 → `os.Link(temp, target)` 原子独占发布 → 删除临时文件。任一步失败回滚并清理本次产物。
- `restore`：校验归档结构与 checksum → 解压到目标父目录内临时目录 → 用目标密钥打开临时库校验 schema 与管理员 → 自定义布局用同目录硬链接发布，默认布局用目录重命名发布。不支持原子独占发布的文件系统明确失败，不降级为覆盖写。
- 进程被杀后临时文件可能残留，但目标要么不存在、要么是完整安装；下次运行不会把残留临时文件当作安装。

## 7. 升级

```text
解析坐标 → 取锁 → 打开并校验当前 schema/material
  → 已是最新：integrity_check 后返回 already_current（不写备份）
  → 需要迁移：要求 --output 新文件 → 先 backup（archive + manifest + sha256）
  → 单事务逐级执行 schema 1→2→3→4→5→6→7→8→9→10→11→12→13 中缺失的级 → 校验 material/console/routing/integrity(+foreign_key_check)
  → 提交；失败回滚并保留源数据库与备份
```

`serve` 从不隐式升级；schema≠13 明确要求 `upgrade`。升级保留旧管理员、应用 Key、模型/路由（含 kind 能力域）、预算、日志、用量与账单。schema 6 引入 `video_tasks`/`video_images`（视频任务、厂商关联与产物字节 BLOB）并把 `models.kind` 域扩为 `chat|embeddings|video`（官方十二步表重建：新建同形表→复制→删旧→改名，重建期间外键关闭并在提交后恢复，逐表计数守恒断言）。schema 7 引入稳定模型身份：`models.model_id`（`mdl_` + 24 位小写十六进制，列默认表达式生成、`UNIQUE NOT NULL`、不复用）、`models.display_name`（空串表示等同当前公共别名）与 `requests.model_id`/`requests.model_display_name` 受理时快照；`models` 按同一十二步重建，子表计数守恒包含 `video_tasks`，随后一次性、幂等回溯仅别名精确命中现存模型的既有请求，其余保持未知；迁移前备份、单事务、失败保留源数据。schema 8 引入语音合成：`models.kind` 域扩为 `chat|embeddings|video|speech`（同一十二步重建，并显式携带 schema 7 的 `model_id`/`display_name`，子表计数守恒含 `video_tasks`）；`prices`/`request_prices` 增加可空字符费率 `cost_characters`/`tenant_characters`，`charge_entries.characters`（默认 0），`requests.usage_unit`（`tokens|characters`，默认 tokens）与 `usage_characters`；新增 `speech_syntheses`（含音频 BLOB、音色、字符用量、保留期与状态）与 `speech_reconciliations`。音频默认保留 24 小时，`serve --speech-retention` 注入，启动与周期清理只把过期行置为 `expired` 并清空 BLOB，不改请求/费用/受理；读取时刻到期即返回 410。语音 SQL 的单一归属：schema 8 由 `speech_schema.go` 的单一步骤 `applySpeechSchema` 持有（DDL、结构/域探针，并经 `model_identity_schema.go` 的共享 `rebuildModelsKind` 扩 `models.kind` 域），`store.go` 的新装路径与 `upgrade.go` 的 1–7→8 路径都只调用这一入口、不持有语音 SQL；`models` 表在 schema 5–8 的每一步重建，升级的外键 pragma 由同一 owner 的 `modelsRebuilt(from,target)` 按实际重建步骤判定。`speech_syntheses`/`speech_reconciliations` 以及生效字符价解析、`request_prices` 费率快照、请求生命周期与 `charge_entries` 读取等运行期 SQL 全部在 `speech_store.go`；`admissions` 与 `generation_operations` 的写入由共享的 `admitReservation`/`claimGenerationOperation`（`accounting.go`）持有；字符计费金额与日志投影规则在 `speech_accounting.go`，该文件不持有 SQL；字符预留适配与共享的预留金额规则 `admitCharacterReservation`/`reservationFee` 在 `accounting.go`。清理周期的产品默认只由保留工作组件 `speech_worker.go` 解析，服务端构造只透传配置。 schema 9 引入视频厂商归属：三条 `ALTER TABLE ADD COLUMN` 增加 `upstream.provider`（`minimax|seedance`，默认 minimax）、`video_tasks.provider`（提交时绑定，默认 minimax）与 `video_tasks.usage_tokens`（Seedance 输出 token，MiniMax 继续用 `usage_seconds`）；旧上游与旧任务按 MiniMax 解释，无需重建或重新授权。schema 9 不重建 `models`，因此 `modelsRebuilt` 仍只覆盖 5–8，`upgrade.go` 的 8→9 步骤由 `video_schema.go` 的单一 `applyVideoProviderSchema` 持有，新装路径调用同一入口；两次 `provider` 列的域探针与 `usage_tokens` 可空非负检查由 `validateVideoProviderSchema` 承担。视频运行面以 `videoProviderSchemaLevel = 9` 为门槛。schema 10 引入可恢复的后台长文本语音：`speech_async_profiles`（alias 主键、enabled、1–1,000,000 的计数字符上限、revision、更新者与审计字段）与 `speech_async_tasks`（请求/租户/创建者、受理上游、上游任务标识、产品状态、上游状态、file_id、字符用量、轮询失败数、产品音频 BLOB/哈希/字节数/格式、阶段时间、9 小时取回截止与 24 小时保留期）；三列索引分别服务租户列表、到期轮询与保留清理。schema 10 是纯 `CREATE TABLE`/`CREATE INDEX` 步骤，不重建 `models`，`modelsRebuilt` 仍只覆盖 5–8；`speech_async_schema.go` 的单一 `applySpeechAsyncSchema` 同时服务新装与 9→10 升级，并由 `validateSpeechAsyncSchema` 做结构/域探针。运行期 SQL 全部在 `speech_async_store.go`（受理、提交三分类结算、查询推进、成功/失败/不可取回终局、重启恢复、保留清理、列表/详情/音频读取），worker 只调度，provider 只做 wire，API 只做传输。重启时 `submitting` 且无上游任务标识的任务恢复为 `submit_unknown`（请求同步、受理 `pending=1`、释放预留），`queued/running/fetching` 按原任务标识继续查询；绝不自动重发。`currentSchema` 为 10。

## 8. 重启守恒

同一 `SQLITE_PATH` 停止后重启不会重新初始化、不重建 schema、不重签 Key、不清空日志/用量/账单；账号、租户、成员、邀请、Key（含轮换代际）、模型/路由、预算、限额、日志、账单、更正与视频任务（状态、厂商关联、产物字节）全部可读回。重启把在途 `creating` 视频任务如实映射为 `create_unknown`，`queued/running` 与 `pending` 产物由 worker 续推；不伪造终态。测试用真实进程：创建事实 → 停止 → 同路径重启 → 通过 API/页面读回，不用直接改数据库制造通过。

## 9. 测试矩阵

- 路径单测（`internal/relay/location_test.go`）：默认/自定义坐标、空白与空值、父目录缺失、目录/符号链接/硬链接目标、密钥分离、`SQLITE_PATH` 与 `--data-dir` 冲突、打开时收紧权限。
- 真实 CLI 进程测试（`cmd/model-relay/main_test.go`）：自定义 `init` 权限与不覆盖、冲突/空值拒绝、备份、恢复不覆盖、`upgrade` 已最新、`reset-password`、`serve` 不自动初始化、`deployment-contract` 字段。
- 内存生命周期测试（`internal/relay/location_test.go` 的 `TestSQLitePathLifecycle`、`TestLockIsBoundToTheDatabaseFile`）：备份→恢复→读回管理员、同库第二实例拒绝、不同库并行。
- 完整门禁由 `make verify` 统一执行；定向单测或构建成功不等于生命周期契约通过。真实供应商与出口代理不在本矩阵。

schema 11 引入授权样音创建专属音色（Issue #182）：`speech_clone_profiles`（alias 主键、默认关闭的复刻开关、可空的每音色单价、revision 与更新者）、`speech_clone_candidates`（alias+upstream 主键，运营者显式登记“该上游可用真实账号复刻”）与 `speech_clone_jobs`（一次创建尝试：租户/创建者/Key、绑定上游与模型、服务端生成的唯一 `voice_id`、显示名、状态机、授权声明、试听文本的 SHA-256 与密封密文、样音格式/时长/字节数/哈希、厂商文件标识与清理状态、试听 URL 的取回结果 BLOB、字符用量、可空单价快照、删除/核对状态与阶段时间）。索引服务创建者列表、worker 到期领取、样音文件清理重试、试听保留清理，并用部分唯一索引保证同一创建者+Key+模型+显示名+样音哈希+试听文本在同一时刻至多一条在途记录。schema 11 是纯 `CREATE TABLE`/`CREATE INDEX` 步骤，不重建 `models`；`speech_clone_schema.go` 的单一 `applySpeechCloneSchema` 同时服务新装与 10→11 升级，`validateSpeechCloneSchema` 做结构/域探针。样音只在 `DataDir/speech-clone-tmp`（0700、文件 0600）的私有临时文件中存在，路径由请求 ID 确定性推导（worker 不持有在途状态），上传厂商调用结束立即删除；该目录由启动组件 `serve` 创建并在启动时清空，relay 只消费显式注入的路径；样音本体、文件名、厂商试听 URL 与原始响应不进入 SQLite、日志、导出或证据。创建与后续合成各是一条独立 `requests` 行；试听字符费与可选每音色单价是可分辨的费用条目，无回执时 `pending=1` 而非 0。`currentSchema` 为 12。

schema 12 引入文字描述设计音色（Issue #184）：`speech_design_profiles`（alias 主键、默认关闭、可空每音色设计单价、revision 与更新者）、`speech_design_candidates`（alias+upstream 主键，运营者显式登记的已核对设计上游）、`speech_designs`（一次设计尝试：租户/创建者/Key、绑定上游与远端模型、厂商生成的唯一 `voice_id`（受理时 NULL）、显示名、状态机、描述与试听文本的码位/摘要/密封密文、试听 BLOB 与保留期、字符用量、可空设计单价快照、删除/核对状态与阶段时间）与 `speech_design_selections`（租户+创建者+alias 主键的当前显式选定）。部分唯一索引保证同一创建者+Key+模型+显示名+描述摘要+试听摘要在同一时刻至多一条在途记录；另有租户列表、worker 到期领取与试听保留清理索引。schema 12 是纯 `CREATE TABLE`/`CREATE INDEX` 步骤，不重建 `models`；`speech_design_schema.go` 的单一 `applySpeechDesignSchema` 同时服务新装与 11→12 升级，`validateSpeechDesignSchema` 做结构/域探针。描述与试听文本只在受理事务中以 `seal` 加密暂存，worker 取用一次、调用开始即清空；两者不进入日志、审计、导出、URL、浏览器存储或证据，投影从不选择密文与 BLOB。设计试听只在产品端点回放并默认保留 24 小时，过期只清 BLOB/置 `expired`，候选与请求/费用记录保留。设计请求与后续合成各是一条独立 `requests` 行；试听字符回执与可选设计单价是可分辨费用条目，无回执时 `pending=1`。重启把 `accepted` 置为失败（未派发）、`generating` 置为结果未知、`previewing` 以已知回执结算成功但试听不可用、`deleting` 置为删除未知并撤销选定；不自动重发、不自动删除厂商音色。共享语句归属：设计运行期 SQL 在 `speech_design_store.go`，设计能力以自有的 `speechDesignPrivateVoiceSource`/`speechDesignReconciliationOwner` 向共享合成与补录暴露判别、可用性、标识占用与用量回写，合成行的来源映射（`voice_source=designed`）由 `speech_design_store.go` 的 `enrichSpeechDesignRows` 只查本能力 `speech_designs` 完成，`speech_private_voice.go` 只做能力编排与冲突拒绝，`writeSpeechReconciliation` 不再含 design 分支；`enrichSpeechRows` 只按顺序组合各能力 enricher，不读取 `speech_designs`；`speech_design_provider.go` 只做 wire，`speech_design_lifecycle.go` 排序调用，`speech_design_worker.go` 只调度，`speech_design_api.go` 只做传输。

schema 13 是库增长后的准入与查询热路径纯索引步骤（Issue #192）：新增 `performance_schema.go` 持有 `performanceSchemaLevel = 13` 与唯一的 `CREATE INDEX` 集合，新装路径与 12→13 升级都只调用 `applyPerformanceIndexes`，`validatePerformanceIndexes` 用 `sqlite_master` 与 `PRAGMA index_info`/`index_xinfo` 校验索引名、表、列与部分索引谓词，缺失或定义不符时 `Open`/`serve` 明确失败。索引及用途：`admissions_clock(julianday(accepted))` 表达式索引服务准入时钟的原有排序键（不改为文本序）；`admissions_tenant_period`/`admissions_key_period` 与 `admissions_tenant_minute`/`admissions_key_minute` 服务期间调用数、期间费用与分钟 RPM/已知 token；`admissions_tenant_held`/`admissions_key_held`（`WHERE running=1 OR pending>0 OR tokens_reserved>0 OR fee_reserved>0`）服务并发、在途预留与待确认计数；`admissions_tenant_pending`/`admissions_key_pending`（`WHERE pending>0`）服务待确认的无界费用检查；`legacy_pending_unresolved(period,request_id) WHERE resolved=0` 只扫未决历史行；`requests_time(time,id)` 让日志列表与导出按时间倒序反向扫索引、不再对全部 `requests` 做临时 B-tree 排序；`bill_corrections_bill(bill_id,period)` 服务租户用量展示的账单修正 join。不新增 `key_controls(tenant_id)` 索引：日志可见性谓词在 `c.tenant_id` 上，从 Key 集合驱动会重新引入排序，破坏时间分页的无临时排序目标。准入读取改为按限额需要才查询（`admissionUsageNeeds`/`readUsage`），无任何限额/预算时准入不再执行历史聚合；`usageFor` 保留全字段语义供管理端展示。检查顺序、四个范围化错误码、预算/待确认隔离与账务写入全部不变。schema 13 不改写任何历史行，迁移前备份、单事务与失败回滚保留源库与备份；`deployment-contract` 的 `upgrade_from` 包含 12，`backup_schemas`/`restore_schemas` 包含 13。

## 10. 单写者等待重试、时钟持久化与失败锁存（Issue #192 复评）

- **时钟持久化保持逐次精确**：`advanceClock` 在请求入口、准入事务和路由选择各调用一次，每次都在提交的
  事务里写入**精确的观测值**（纳秒、单调、不回拨），不做按秒合并、不向未来取整、不改变分钟/期间归属。
  因此“观测到过期、撤销或限额窗口切换”之后，进程重启或宿主 UTC 回拨都不会把已失效状态恢复有效；
  亚秒语义由 `TestClockPersistsExactSubSecondHighWater`、`TestConsoleClockRecoverySubSecondInProcess`
  与原有 `TestConsoleClockRecovery*`、`TestConsoleGenerationExactDeadline` 覆盖。本轮**未删除任何时钟写事务**，
  普通成功请求仍是 10 个同步提交（其中 3 个是 `console_clock`）。
- **请求路径写事务清单**（schema 13，普通成功请求）：3×`console_clock`、`requests` 起始 INSERT、准入事务
  （`admissions`+`request_prices`）、`beginAttempt`（路由决策/证据/`request_attempts`/`attempt_dispatches`）、
  `attempt_dispatches.possible`、`request_attempts` 结束、`Finish`（`requests`+`charge_entries`+`admissions` 结算）、
  `route_latency_evidence`。事务边界与账务/限额/防重复语句不变。
- **有界等待重试**：`Start`、`Finish`、`finishAttempt` 与时钟写入使用 2 s 事务预算；返回
  `context.deadline_exceeded`/`context.canceled` 或 SQLite `BUSY`/`LOCKED` 时，事务已完整回滚，允许带新预算重试
  （请求起始、时钟、路由选择、准入后尝试写入与终态结算均为 3 次）。每次重试记录 `storage_wait_retry operation=<op> attempt=<n> error=<class>`，
  这是下一次复评定位第一次底层等待的直接证据。`Start` 是纯主键 INSERT，`Finish` 从 `request_attempts`/
  `charge_entries` 重推结算，`finishAttempt` 只更新 `finished_at IS NULL` 的行，重试幂等。
- **degraded 仍为粘性 fail-stop**：任一请求路径写失败都记录 `storage_write_failed operation=<op> error=<class>`
  （旧代码丢弃了操作与错误）并把 `degraded` 置为粘性，`/healthz` 保持 503，进程不再以无法核验的账务继续服务；
  恢复路径仍是重启后的 `recoverConsole`。故障注入 `TestHeaderBoundaryAndFailureContract` 覆盖该锁存。
- 证据：`docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/development/evidence/storage-write-path-fix.txt`。
