# Issue #167 研发实现记录

- Run：`21d8c2031f5a206e3772bd6c545480d9`；节点 development；执行 5/8/11；日期 2026-12-03
- 基线：`main` `57cf53f`；设计见同目录 `design.md`
- 结论：实现完成。稳定模型身份、受理时快照、按 `model_id` 的单一分组读模型、schema 6→7 迁移与用量页展示均已落地；`architecture.json` 未改动，`make architecture-check` 通过。

## 1. 改动清单

> 本节是执行 5 的初始实现清单；执行 8 按架构审查将用量分组拆到 `usage_report.go`、身份规则拆到 `model_identity.go`，见 §6。

| 文件 | 改动 |
|---|---|
| `internal/relay/model_identity_schema.go`（新增） | schema 7：`models` 十二步重建加入 `model_id`（`mdl_`+24 hex，列默认表达式、UNIQUE NOT NULL）与 `display_name`；`requests` 加 `model_id`/`model_display_name`；一次性幂等回溯；子表（含 `video_tasks`、`requests`）计数守恒；`validateModelIdentity` 结构/唯一/格式校验。 |
| `internal/relay/store.go` | `InitConsole*` 目标 7；初始化序列加入身份重建；`openLocation` 接受 1–7；`Store.Start` 在 schema ≥7 时同一条 INSERT 快照 `model_id`/`display_name`，未知别名写 NULL。 |
| `internal/relay/upgrade.go` | `UpgradeConsole*` 目标 7；6→7 步骤；`foreignKeysOff = from<7 && target>=7`；`validateStorage` 覆盖新列。 |
| `internal/relay/backup.go` | 备份/恢复版本白名单加 7。 |
| `cmd/model-relay/main.go` | `deployment-contract`：`init/serve=7`、`upgrade_from=1..6`、backup/restore=1..7；`serve` 只接受 schema 7。 |
| `internal/relay/ledger_export.go` | `requestLedgerUsage` 改为单次逐请求扫描：同一事务快照、同一谓词，按 `r.model_id` 归组，同时累计组与 totals；组含四态、名称/别名历史、组级状态计数；组与 totals 逐项对账，不一致返回错误；未知组固定最后。 |
| `internal/relay/console_reports.go` | `usage` 响应追加 `unknown_identity`（复用 totals 字段集合），其余字段不变。 |
| `web/src/features/usage.tsx` | 汇总卡在待确认提示后显示「模型身份未知」说明（仅 >0）；明细新增稳定标识列、模型状态/名称历史、组级已定稿/待确认/未计费/真实零费用；待确认组金额标注「非最终，含待确认」。复用 `DataTable`/`TechnicalValue`/`money`/`AsyncBody`，未改 shared。 |
| `tests/browser/console.go`、`console.mjs`、`console_ui_test.go` | 夹具写入 26 个稳定身份组（含同模型双历史名称/别名、同名双身份、停用、缺失、未知、>2^53）；旅程断言身份列、历史、状态、未知说明、翻页/搜索金额不变；schema 期望 6→7。 |
| 迁移/版本测试与文档 | `console_migration_test.go`、`console_favorites_test.go`、`embeddings_test.go`、`video_test.go`、`location_test.go`、`cmd/model-relay/{main,deployment}_test.go`、`tests/browser/migration*` 同步 schema 7；`docs/engineering/sqlite-lifecycle.md`、`console-architecture.md` §7.2 更新。 |

不改：网关/计量/账本写入、`feeStatus` 规则、可见范围规则、`usage/export` 列与 10,000 行上限、`model` 筛选（仍为 `r.alias` 精确等值）、`architecture.json`。

## 2. AC → 用例与结果

| AC | 用例/用户旅程 | 结果 |
|---|---|---|
| AC-1 稳定标识分组且各组解释总额 | `TestConsoleSummariesUsageModelIdentityReconciliation`（组=身份、逐项对账、未知组计入 totals、>2^53 精确）；React `usage-summary.test.tsx` 分组渲染；真实旅程用量阶段 | Go 通过；React 通过；浏览器 1280/1440/390 通过 |
| AC-2 改名/别名轮换/同名模型 | 同上一 Go 用例（同一 `model_id` 两个请求时显示名/别名合并为一行；两个 `model_id` 同名分行；`model=id-alias-2` 子集）；`TestConsoleSummariesUsageModelIdentitySnapshot`；React 同名两行/历史名称；旅程历史名称、稳定标识搜索 | 通过 |
| AC-3 停用/删除/未知历史 | 同上 Go 用例（`active/disabled/missing/unknown` 四态与各自金额/计数）；`TestModelIdentityMigrationBackfill`（可回溯别名回填、已删除/空别名留未知、幂等）；React 状态标签与未知说明；旅程停用/缺失/未知行 | 通过 |
| AC-4 分页/搜索/排序不改金额 | React 26 组翻页、历史名称/稳定标识搜索前后摘要不变；旅程同样的翻页/搜索断言 | 通过 |
| AC-5 角色/租户隔离与失败 | 既有 `TestConsoleSummariesUsageTotalsScope`（平台/租户管理员/财务/开发者、跨租户 404、缺租户 400、未登录 401）与 `TestConsoleSummariesUsageTotalsFailures`（空态、非法时间 400、`DROP TABLE`→503 不返回部分）继续通过；新分组与 totals 共用 `scope.predicate()` | 通过 |
| AC-6 固定回归/架构/真实旅程 | `make architecture-check` conformant；真实 Go 服务浏览器旅程三角色视口通过；`make verify-change` 由自动化回归节点在宿主执行 | 本地定向通过；固定回归待宿主回执 |

## 3. 实际执行的验证

在本次开发环境（macOS sandbox，禁止本地端口绑定）执行：

- `make format-check`、`go vet ./internal/relay ./cmd/model-relay ./tests/browser`、`go build ./...`：通过。
- `go test ./internal/relay -run 'TestConsoleSummaries|TestModelIdentity|TestConsoleAssetsMatchSources|TestConsoleMigrationConservation|TestConsoleFavoritesMigration|TestVideoSchemaSixMigrationConservesData|TestModelKindUpgradeFromSchemaFour'`：除 `TestConsoleSummariesActualHTTP` 因 `listen tcp 127.0.0.1:0: bind: operation not permitted` 被沙箱阻止外全部通过；同组 in-process 用例通过。
- `go test ./internal/relay`（全包）：失败项均为 `real HTTP listener unavailable ... operation not permitted`，无功能性失败。
- `go test ./tests/verify`：通过（39.8s）。
- `go test ./tests/browser -run 'TestConsoleUsageSeededFixture'`：通过；`-run 'TestMigrationUpgradeTargetContracts'`：通过。
- `go test ./cmd/model-relay`：除 `TestCLIInstallationCommands`（端口占用检查）被沙箱阻止外通过。
- `tsc --noEmit -p web/tsconfig.json` 与 `vitest run`：114 个前端用例通过（含新增 3 个用量身份用例）。
- `node --test tests/browser/*.test.mjs`：70 个通过。
- `make architecture-check`：`conformant`。
- 项目浏览器工具（真实 Go 服务、隔离 SQLite、受控上游）：
  - `default`（1280/1440/390）：`console-real-go-ui` 全部通过，覆盖身份列、历史名称、同名分行、停用/缺失/未知、未知汇总说明、翻页/搜索金额不变、390px 无页面级横向溢出。
  - `1280` 基线（`main` 工作树，schema 6）与候选（schema 7）各跑一次，截图见 §4。
- 未在本环境执行：`make verify-change` 的宿主浏览器/监听组与真实供应商验证；由自动化回归节点用固定 Connector 在宿主执行，独立 QA 核对回执。

## 4. 视觉证据

- 场景：`/test/seed-usage` 隔离夹具（26 个稳定身份组 + 1 条同模型历史请求；含同模型双名称、同名双身份、停用、缺失、未知、>2^53），平台管理员查看「用量分析」，主题跟随系统，视口 1280×900，整页截图。
- `development/evidence/before-usage-summary-1280.png`：`main` 基线（schema 6，别名分组 8 列，无身份/未知说明）。
- `development/evidence/after-usage-summary-1280.png`：当前候选（稳定标识、状态、历史名称、组级状态、未知说明；表格横向滚动）。
- 复现：`git stash push -u` 后 `make build` 并以 `-scope 1280` 跑浏览器工具取基线；恢复后 `make build` 再跑候选；脚本位于 `tests/browser/console.mjs` 的 usage 阶段，截图路径 `test-results/after-usage-summary-<width>.png`。

## 5. 未决/待宿主验证

- `make verify-change` 全量回执（尤其 `go-relay`、`browser-console-quick`、`browser-console-one-width` 的真实监听用例）需由自动化回归节点在宿主运行；沙箱禁端口绑定，本地无法替代。
- 真实供应商响应不在本项证据范围；受控上游只证明产品行为。
- 没有需求/设计阻塞项；后续若提供模型改名入口，复用 `models.display_name` 即可，无需改账本分组。

## 6. 架构审查返工（执行 8）

代码审查回执（执行 7）：`exit_code=10`，`architecture_model_status=findings`，`regressions=4`，`baseline_findings=0`，无 blocker。四项均为模型架构发现，行为与测试本身通过。本轮按四项逐项返工，未改变对外契约与页面行为。

| 发现 | 处理 |
|---|---|
| `dependency_direction`（worsened）：账本读模型 `LEFT JOIN models` 读取当前模型配置。 | `ledger_export.go` 只读账本表；新增行流 seam `scanRequestLedger`（结算投影 + 请求时身份快照 + 已确认 token）。`usage_report.go` 只消费该行流；当前身份状态由 `model_identity.go` 的 `modelIdentityStates` 每身份读取一次。账本与用量读取不再出现 `FROM/JOIN models`，契约测试钉死。 |
| `business_rule_ownership`（新增）：别名精确命中的身份规则散落在迁移、受理 INSERT、读取路径三处。 | `model_identity.go` 单一持有 `modelIdentityForAlias`（唯一别名解析表达式），受理写入与迁移回溯共同复用；四态分类只由 `modelIdentityViewFor` 决定。迁移的 `modelIdentityBackfill` SQL 常量删除，改由 `backfillModelIdentity` 复用同一表达式。 |
| `business_rule_ownership`（新增）：范围聚合/排序/对账/未知组落定移入账本读模型与逐行扫描。 | 这些职责移入独立归属文件 `usage_report.go`（`requestLedgerUsage` 单一入口）；`ledger_export.go` 只保留结算投影、定稿规则、导出与合计、以及 `scanRequestLedger` 行流。组状态改为按身份读取一次，不再逐行信任 `m.enabled`。 |
| `state_ownership`（worsened）：`Store.Start` 内联 schema 分支与身份子查询。 | `Store.Start` 只委派 `store.startRequest`；INSERT 语句与别名解析由 `model_identity.go` 的 `requestStartStatement`/`modelIdentityForAlias` 持有。schema<7 无身份列的历史兼容分支集中在该 seam，受理与回溯不再各自维护解析逻辑。 |

回归增强：扩展 `TestConsoleSummariesExportOwnershipContract`，钉死三处归属、账本/用量读取不 join `models`、`Store.Start` 不内联身份 SQL、迁移回溯复用身份模块；既有 `TestConsoleSummariesUsageModelIdentityReconciliation`/`UsageModelIdentitySnapshot`/`TestModelIdentityMigrationBackfill` 与用量合计用例保持通过。

本地复验（执行 8，本沙箱）：

- `gofmt`、`go build ./...`、`go vet ./internal/relay ./cmd/model-relay ./tests/browser`：通过。
- `go test ./internal/relay -run 'TestConsoleSummariesExportOwnershipContract|TestConsoleSummariesUsage.*|TestConsoleSummariesExport.*|TestModelIdentityMigrationBackfill' -count=1`：14 个用例全部通过。
- 视觉：纯架构重构，页面与交互无可见变化；沿用 §4 的同场景 before/after 证据。
- 待宿主：`make verify-change` 全量回执与独立 QA；真实监听用例与真实供应商响应仍不在本地沙箱能力范围。

## 7. 架构审查返工（执行 11）

代码审查回执（执行 10）：`exit_code=10`，`architecture_model_status=findings`，`regressions=2`，`baseline_findings=0`，无 blocker。两项都针对执行 8 引入的同一处实现：`modelIdentityForAlias` 生成 SQL 片段并被拼接进受理 INSERT 与迁移 UPDATE。行为、API 契约、金额口径和页面均未改变。

| 发现 | 根因 | 处理 |
|---|---|---|
| `dependency_direction`：请求写入路径在 INSERT 内嵌 `models` 相关子查询，请求存储因此耦合配置 schema。 | 执行 8 为避免规则重复，把身份解析留在 SQL 表达式并塞进同一条 INSERT。 | `model_identity.go` 的 `modelIdentityForAlias` 改为 Go 解析函数（`QueryRowContext` 一次精确别名查询，返回类型化 `model_id`/显示名）；`store.go` 新增纯参数化 `insertRequestStart`（`requestStartColumns` + 值参数），语句不出现 `models`。schema ≥7 时 `startRequest` 在同一事务内先解析再 INSERT，快照与请求行仍来自同一数据库快照；schema <7 保持无身份列的兼容分支。未知别名写 NULL。 |
| `business_rule_ownership`：别名归属规则以原始 SQL 文本生成器形式存在于两个不同语句上下文。 | 同一 SQL 片段被拼接进参数化 INSERT 和引用 `requests.alias` 的 UPDATE，规则归属退化为字符串生成器。 | 解析规则只存在于一个 Go 函数；`backfillModelIdentity` 先取待回溯的去重别名，再逐别名调用同一函数，用类型化参数执行 `UPDATE ... WHERE alias=?`。迁移仍只回溯精确命中的别名，显示名仍写请求时别名，未证明的历史保持未知。设计文档 §受理快照描述的是“同一条 INSERT 解析”，此处实现改为同事务两步；语义（受理时快照、改名不回写、未知不猜测）不变，若设计节点要求同步措辞可后续修订。 |

回归增强：`TestConsoleSummariesExportOwnershipContract` 改为钉死新归属——`Store.Start` 只委派身份 seam；`insertRequestStart` 持有纯 INSERT 且函数体不引用 `models`；`model_identity.go` 持有 Go 解析规则、受理 seam、回溯与状态分类，且不得出现 `aliasExpr` 或拼接式解析。既有 `TestConsoleSummariesUsageModelIdentityReconciliation`、`TestConsoleSummariesUsageModelIdentitySnapshot`、`TestModelIdentityMigrationBackfill`、用量合计/导出与迁移用例保持通过（快照用例继续断言未知别名写 NULL、改名不回写历史）。

本地复验（执行 11，本沙箱）：

- `gofmt -l`（改动文件）、`go build ./...`、`go vet ./...`：通过。
- `go test -count=1 -run 'TestConsoleSummariesUsageModelIdentity|TestModelIdentityMigrationBackfill|TestConsoleSummariesExportOwnershipContract|TestConsoleSummariesUsageTotals' ./internal/relay`：通过。
- `go test -count=1 ./internal/relay`：失败项全部为沙箱 `listen tcp 127.0.0.1:0: bind: operation not permitted`（真实监听用例），无非监听功能失败；`go test ./cmd/...` 同样仅 `TestCLIInstallationCommands` 因端口占用检查受限。
- 视觉：纯后端归属返工，页面无可见变化；沿用 §4 同场景 before/after 证据。
- 待宿主：`make verify-change` 全量回执与独立 QA。
