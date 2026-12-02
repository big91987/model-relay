# 实现说明：用量页筛选范围费用合计（Issue #165）

- Run：`2ab7cc6bc6d007d0511fa22d7e891847`；节点 development；执行 5 初版、执行 8 承接架构审查返工；日期 2026-12-02
- 基线：`main` `774f9783903440e7bae13901cb8ee05dad7e31c5`（与 prepare 回执一致）
- 设计：同目录 `design.md`。实现按其 §2–§5 落地，未新增 schema、写接口、服务端分页或第二套费用/范围规则。
- 架构审查候选：`abcddb46c6d10ba9d1b7315c41aea1a8a35b4380`；回执 `harness-output/review.json`（regressions=3，unresolved=0），报告 `harness-output/architecture/latest-report.json` 与 `harness-output/architecture-disposition.json`。

## 1. 改动

| 文件 | 改动 |
|---|---|
| `internal/relay/ledger_export.go` | 新增 `requestLedgerTotalsResult`、`requestLedgerTotals(transaction, scope)` 与响应序列化 `response()`。复用既有 `requestLedgerExportScope.predicate()`、`requestFeeStatus`/`feeStatus`，逐请求分类累计请求数、三项金额、待确认尝试数、三类状态计数与真实零费用；金额为 `int64` 微美元，以十进制字符串输出。文件头注释更新为「导出 + 同范围合计」的唯一归属。 |
| `internal/relay/console_reports.go` | 把筛选解析收敛到一次 `requestLedgerExportScope`：列表/详情、`usage` 分组、`usage/export` 与合计共用同一谓词。`usage` 响应新增 `totals` 与 `applied_time`；`items`、分组、25 项客户端分页与导出 CSV 契约不变。 |
| `web/src/features/usage.tsx` | `FilterForm` 移到 `AsyncBody` 外；明细上方新增「筛选范围费用合计」卡（UTC 口径与起止、租户/筛选回显、三项金额、三类状态、真实零费用、待确认非最终提示、无数据空态）。`DataTable` 未改。 |
| `docs/engineering/console-architecture.md` | 更新账本能力归属；新增 §7.2 `usage` 范围合计与 `applied_time` 响应契约。 |
| `internal/relay/console_summaries_test.go` | 新增 4 组 Go 回归并扩展归属契约测试。 |
| `web/tests/usage-summary.test.tsx` | 新增 5 个 React 用例。 |
| `tests/browser/console.go` / `console.mjs` / `console_ui_test.go` | 增加仅 harness 的隔离夹具预置（随机 capability 保护、独立临时库、不进入产品路由）与真实 Go 服务用量旅程；新增预置本身的 Go 契约测试。 |

关键语义：
- `totals.confirmed_requests + pending_requests + not_charged_requests == requests`；`zero_fee_requests = not_charged + 已定稿且 charge_entries.fee 合计为 0`；待确认不计真实零费用。
- `totals` 覆盖完整筛选范围，`page`/`page_size`、别名分组与页面内搜索都不影响；`applied_time` 回显去空白后的起止。
- 范围仍由 `resolveReportVisibility` 解析；合计不宽于明细或导出。
- 无 `totals` 字段时页面显示「读取失败：用量合计缺失」，不猜测为 0。

## 2. 验收条件 → 用例/旅程 → 执行结果

| AC | 落点（用例/旅程） | 结果 |
|---|---|---|
| AC-1 时间口径与边界 | Go `TestConsoleSummariesUsageTotalsBoundaries`：起止均包含、`from`/`to` ±1 秒、只填一端、`+08:00` 等价、空白去重、非法时间 400、`applied_time` 回显；React `usage-summary` 恢复用例断言回显 UTC 起止；浏览器 `usage-summary-window` 断言 25 条与窗口金额 | Go PASS；React PASS；浏览器 390/1280 PASS |
| AC-2 全量聚合/翻页稳定 | Go 同上：`page=2&page_size=5` 合计不变、`sum(items) == totals`；React「26 组翻页/搜索合计不变」；浏览器 `usage-summary-paging` 从第 1 组翻到第 2 组、搜索子集后合计文本不变 | Go PASS；React PASS；浏览器 PASS |
| AC-3 已确认/真实零/待确认可辨 | Go `TestConsoleSummariesUsageTotalsStatusAndReconciliation`：已定稿、真实零、`not_charged`、`pending+reserved`、`legacy_pending`、三类计数之和与零费用集合；React 渲染三类计数、待确认提示、真实零提示与无数据分支；浏览器断言「已定稿 23 · 待确认/未知 1 · 未计费 2」「其中真实零费用 3 条」 | Go PASS；React PASS；浏览器 PASS |
| AC-4 账本/导出对账与精度 | Go 同上：同一 scope 的 `usage/export` CSV 行和、直接 `charge_entries` 汇总与 `totals` 逐项相等；`9007199254740993` 微美元精确；`usage/export` 直接覆盖；浏览器断言页面金额 `9007199254.762203 USD`。React `money()` 精度用例 | Go PASS；React PASS；浏览器 PASS |
| AC-5 角色与租户隔离 | Go `TestConsoleSummariesUsageTotalsScope`：平台全部/选定租户、租户管理员、财务、开发者未分配 Key、跨租户 404、缺租户 400、未登录 401；React 切换租户后旧合计不保留、请求携带新租户 | Go PASS；React PASS |
| AC-6 失败与恢复 | Go `TestConsoleSummariesUsageTotalsFailures`：空范围、非法时间、`DROP TABLE charge_entries` 后 503 JSON；React 非法时间后表单保留并可重试；浏览器 `usage-summary-recovery` 修正后恢复 | Go PASS；React PASS；浏览器 PASS |

必须保留的邻近行为：`usage` 的 `items` 形状与按 alias 分组、25 项客户端分页、`usage/export` CSV 列/转义/10,000 行上限、`workspace/requests` 列表/详情筛选、角色可见范围规则。

## 3. 实际执行的验证

- Go 定向（开发沙箱内，无监听）：
  - `go test -race -count=1 -timeout=0 ./internal/relay -parallel=4 -run '^(TestConsoleSummariesInProcess|TestConsoleGovernanceInProcess|TestConsolePeopleScopeInProcess|TestConsoleResourceDimensionsInProcess|TestConsoleSummariesUsageTotals.*|TestConsoleSummariesExport.*)$' -v`：15 项全部 PASS（含 4 组新增用例与归属契约）。
  - `go test -race ... -run '^TestConsoleRequestIDQueryInProcess$'`：PASS。
  - `go test -count=1 ./tests/browser -run '^TestConsoleUsageSeededFixture$' -v`：PASS；`TestConsoleUIAdmitsControlledLoopbackUpstream`：PASS。
- 前端：`./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` 通过；`vitest run --config web/vite.config.ts` 22 个文件、111 项全部通过（含新增 `usage-summary.test.tsx` 5 项）。
- 工程门禁：`gofmt -l cmd internal tests` 无输出；`go vet ./...` 通过；`go build -trimpath -o bin/model-relay ./cmd/model-relay` 通过；`go run ./tests/errorcodes` 覆盖 112 codes。
- 真实服务浏览器（平台浏览器工具，项目固定入口）：
  - 390px：`console-real-go-ui`、`console-faults`、`console-theme`、`console-editor-interruption` 全部 passed（含新增 `usage-summary-*` 阶段）。
  - 1280px：同上全部 passed。
- 视觉证据（同场景：受控夹具租户、26 组、跟随系统浅色、390 视口；基线为 `774f978` 的 `usage.tsx`，候选为本轮代码）：
  - `development/evidence/before-usage-summary-390.png`
  - `development/evidence/after-usage-summary-390.png`
  - 差异：新增「筛选范围费用合计」卡及其金额、状态计数、零费用与待确认提示；明细表与其分页不变。

开发沙箱不允许本地监听（EPERM），因此 `internal/relay` 的 `*ActualHTTP` 与 `tests/browser` 中需要 `httptest` 监听的既有用例未在本地重跑；这些由自动化回归的宿主机 `make verify-change` 执行。平台浏览器工具已实际启动真实 Go 服务完成 390/1280 旅程。

## 4. 待自动化回归/QA

- 运行 `make verify-change`，以回执为准覆盖 `go-relay`（全量，含实际 HTTP）、`go-relay-reports`、`go-tests-browser`、`node-react-components`、`node-frontend`、`browser-console-quick`、`browser-console-one-width`。
- 独立 QA 核对 `totals` 与导出/账本的逐项对账、角色隔离与失败分支，以及 1440 视口。`architecture.json` 未变（能力仍在 `internal/relay`）。

## 5. 架构审查返工（执行 8）

审查回执：`exit_code=10`，`architecture_model_status=findings`，`regressions=3`，`unresolved=0`。三条 finding 均属本轮引入，逐项处理如下：

| finding | 问题 | 本轮修正 |
|---|---|---|
| `business_rule_ownership` | `requestLedgerTotals` 内联第二份 `SELECT r.state,a.request_id,...` 投影，并另起分类循环，与导出读模型可能各自漂移。 | 在 `ledger_export.go` 提取唯一结算投影 `requestLedgerSettlementProjection` 与共享 join/谓词边界 `requestLedgerFrom`；导出投影 `requestLedgerExportProjection` 在其上追加展示列，合计直接复用该常量。新增具名 `requestLedgerSettlement`，导出（map 行）与合计（流式扫描）都调用同一个 `settlement.feeStatus()` → `feeStatus`，不存在第二份分类实现。 |
| `necessary_abstractions` | 合计用 `queryMaps` 把整个筛选范围载入内存。 | `requestLedgerTotals` 改为 `transaction.Query` 逐行 `Scan` 到 `requestLedgerSettlement` 并即时累计，内存与范围大小无关。金额 Sum 仍可由 SQL 完成，但状态分类必须逐请求复用 `feeStatus`；用 SQL `CASE` 汇总会制造第二套规则，故保持单规则流式扫描。 |
| `saas_responsibilities` | 适配器在同一请求内排序两次能力查询，totals 读取契约由适配器驱动，且文档声称账本模块拥有合计。 | 新增单一能力入口 `requestLedgerUsage(transaction, scope)`，在 `ledger_export.go` 内基于同一 scope 谓词与同一事务快照先后读取别名分组和合计并返回 `requestLedgerUsageResult`；`console_reports.go` 的 usage 分支只调用一次并序列化 `items`/`totals`/`applied_time`，不再持有分组 SQL 或排序合计。 |

配套更新：
- `docs/engineering/console-architecture.md` 的归属段与 §7.2 传输归属改为「唯一结算投影 + `requestLedgerUsage` 单入口 + 流式合计」。
- `TestConsoleSummariesExportOwnershipContract` 增加 `requestLedgerUsage`、`requestLedgerSettlementProjection` 标记，禁止适配器出现 `GROUP BY r.alias` 或分组金额聚合，并断言导出与合计至少各引用一次共享结算投影，防止再次内联第二份 SQL。
- 行为与响应契约不变：`items` 形状、`totals` 字段、`applied_time`、导出 CSV 列/上限、`page`/`page_size` 忽略语义均未改；前端与浏览器用例无需改动。

本轮实际验证（沙箱内，Go 缓存指向 `$TMPDIR`）：
- `gofmt -l internal tests cmd` 无输出；`go vet ./internal/relay ./tests/browser` 通过；`go build ./...` 通过。
- `go test -count=1 ./internal/relay -run '^(TestConsoleSummaries.*|TestConsoleRequestIDQueryInProcess|TestConsoleGovernanceInProcess|TestConsolePeopleScopeInProcess)$' -v`：除 `TestConsoleSummariesActualHTTP` 因沙箱禁止 `127.0.0.1:0` 监听（`bind: operation not permitted`）未执行外，其余 16 项全部 PASS，含 4 组合计用例与扩展后的归属契约。
- 平台浏览器工具真实 Go 服务：390px、1280px 的 `console-real-go-ui`/`console-faults`/`console-theme`/`console-editor-interruption` 全部 passed；`usage-summary*` 阶段（合计、翻页/搜索稳定、时间窗口、单端/非法时间恢复）随套件通过。
- 本轮仅改服务端读模型与文档，页面渲染、视口与测试夹具未变，故沿用执行 5 的同场景 before/after 截图。

仍需宿主机执行：`make verify-change`（`*ActualHTTP`、`tests/browser` 的监听用例与全量 `go-relay`）。独立 QA 继续核对 totals 与 CSV/直接 `charge_entries` 对账、>2^53、越权分支与 1440 视口。
