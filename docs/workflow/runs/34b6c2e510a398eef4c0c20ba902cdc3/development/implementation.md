# 研发实现记录：用量分析按应用 Key 对账（Issue #237）

- Run：`34b6c2e510a398eef4c0c20ba902cdc3`；节点 development；基线 main `daab198f0fecd8c3d9cd1dbd41640a3b78b7b35a`
- 设计依据：`docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/design.md`（D-1～D-3）
- 改动范围：仅新增查询与对账视图；未改扣费、预算、核对规则、Key 生命周期、权限/租户可见范围、CSV 列与格式、数据库 schema 或记录；`architecture.json`、`tests/change-rules.json` 未改。

## 改动摘要

- 后端
  - `internal/relay/console_reports.go`：`GET /admin/api/usage` 解析 `group_by=model|key`（默认/空为 `model`，非法值在任何读取前返回 `400 invalid_group_by`）；`usage/export` 不读取该参数。响应回显 `group_by`，Key 维度返回 `items`、`totals`、`unknown_key`，模型维度保留 `unknown_identity` 与既有字段。
  - `internal/relay/ledger_export.go`：`requestLedgerRow` 与行流投影补 `r.key_id`（NULL 归空串），仅供报表分组消费；结算投影、`feeStatus`、导出列与导出谓词不变。
  - `internal/relay/usage_report.go`：`requestLedgerUsage` 增加 `groupBy` 维度，模型与 Key 共用同一 `scanRequestLedger` 行流、同一 `feeStatus`/`accumulate`/`add` 对账流程。Key 维度按稳定 `requests.key_id` 分组；空串为未知组固定排最后并计入合计；已知行按名称小写再按 Key ID 排序；组逐项相加必须等于范围合计，否则读取失败。Key 维度不读取 token 历史或账本表之外的配置。
  - `internal/relay/key_identity.go`（新增）：扫描结束后按去重非空 Key ID 各读一次，复用 `loadKeyAccess` 与 `keyAvailabilityState` 输出 `name`/`key_status`；`app_keys`/`key_controls` 缺失为 `missing` 且不猜名称；只选显式安全列，不读/不返回密钥正文、摘要或 hint。
  - `internal/relay/console_summaries_test.go`：归属契约测试把 `key_identity.go` 纳入 owner，禁止其他文件复制 Key 身份/lifecycle 规则与读取 `app_keys`/`key_generations`，并验证 `key_identity.go` 复用共享可用性规则且不含凭据列。
- 前端
  - `web/src/app/scope.ts`、`web/src/shared/context.ts`、`web/src/app/App.tsx`：新增 `usageGroup` 与 `usageKeyUndo` 作用域状态及 `usageGroupSet`/`usageKeyFilterApplied`/`usageKeyFilterUndo`；普通 `filtersSet` 保留分组、清撤销；租户切换、跨页 `routeChanged`、`signedOut` 重置为 `model` 并清撤销；重复点击已应用 Key 不覆盖原撤销快照。
  - `web/src/shared/usePageData.ts`：可选依赖键；状态绑定加载时的依赖键与重试序号，依赖变化的首帧即视为加载中，effect 清理丢弃迟到响应；未传依赖的现有调用方行为不变。
  - `web/src/features/usage.tsx`：新增 `aria-label="分组方式"` 的「按模型」/「按应用 Key」切换与「撤销按 Key 筛选」；切换不触碰 `FilterForm` 草稿。查询 URL 仅在 Key 分组时加 `group_by=key`；导出 URL 只由已应用 `c.filters` 构造。Key 表格列：名称+状态、稳定标识、请求、已确认租户费（待确认时标「非最终，含待确认」）、待确认请求数、保守预留、已定稿、未计费、真实零费用、操作（按此 Key 筛选）；未知行固定「归属未知」且无 Key ID/无筛选按钮；`missing` 行只显示 Key ID 与「记录缺失」；摘要区补充未知归属说明。客户端校验 `totals`、`items`、`unknown_key` 及 Key 行必填字段，缺失按读取失败处理。
  - `web/src/shared/format.ts`：共享 `keyAvailabilityText` 词典补 `missing: 记录缺失`、`unknown: 归属未知`。
  - `web/src/shared/error-codes.ts`：登记 `invalid_group_by`。
- 浏览器夹具与文档
  - `tests/browser/console.go`：新增独立路由 `/test/seed-usage-keys` 与 `seedUsageKeysFixture`，每次生成隔离租户的 33 个已配置 Key 行（同名不同 Key、轮换、停用/撤销/过期、待确认/未计费/真实零费用、超 2^53、24 个批量行）、一个无配置的非空 Key ID 与未知归属历史；`/test/seed-usage` 的 27 请求/26 模型组契约不变。
  - `tests/browser/usage-fixture.mjs`、`tests/browser/focus/usage.mjs`：不改通用入口 `tests/browser/focused.mjs`（保持原导入、exercise 参数与旧用法，不向页面透传私密能力）；`seedUsage` 在用量夹具模块内记录本视口私有 origin/token，同模块导出 `seedUsageKeys()` 仅由用量旅程调用 `/test/seed-usage-keys`，扩展真实 Go 服务定向旅程覆盖按 Key 对账、翻页/搜索、分组切换与导出、行筛选/撤销、两租户切换、失败恢复、全部租户缺失/未知行与响应字段安全检查。
  - `tests/browser/console_ui_test.go`：新增 `TestConsoleUsageKeysSeededFixture` 固定夹具能力保护、33 行与合计契约。
  - `docs/engineering/console-architecture.md` §7.2：记录 `group_by=key` 契约、Key 行字段/状态、`key_identity.go` 归属与不含凭据边界、前端作用域状态与加载/失败语义。

## AC 与持久测试映射

| AC | 持久测试 | 关键断言 / 反例 | 定向运行证据 |
| --- | --- | --- | --- |
| AC-1 | `internal/relay/console_usage_key_test.go`：`TestConsoleSummariesUsageKeyGroups`、`TestConsoleSummariesUsageKeyScopeAndRoles`；`web/tests/usage-key-groups.test.tsx`；`tests/browser/focus/usage.mjs`（真实 Go 服务 + `seed-usage-keys`）；`tests/browser/console_ui_test.go`：`TestConsoleUsageKeysSeededFixture` | 同名不同 Key ID 分行；轮换前后请求按同一 Key ID 合并为一行（`rotation_grace`）；停用/撤销/过期历史保留；配置缺失行 `name=""`/`key_status=missing` 不猜名称；空 Key ID 归唯一未知行且排最后、不可筛选；响应顶层/行字段固定且原始 JSON 不含 `digest`/`hint`/密钥；默认 `group_by=model` 响应不变 | Go 定向通过；vitest 6 文件 43 用例通过；browser focus 1280/390 各 880 checks 通过 |
| AC-2 | `internal/relay/console_usage_key_test.go`：`TestConsoleSummariesUsageKeyGroups`、`TestConsoleSummariesUsageKeyFailures`；`web/tests/usage-key-groups.test.tsx`；`web/tests/usage-summary.test.tsx`；`tests/browser/focus/usage.mjs` | 服务端单次扫描累计请求数、已确认租户费、待确认请求数、保守预留、已定稿/未计费/真实零费用；整数微美元及 >2^53 十进制字符串精确；各行逐项相加等于合计（含未知行）；`page/page_size` 与表内搜索/翻页不改变合计；待确认行标非最终、真实零费用与无请求可分辨；导出与合计对账；对账不匹配直接失败、存储/身份解析失败返回 503 无部分行 | Go 定向通过；vitest 通过；browser focus 通过（服务端响应逐行对账、33 行两页、搜索不变合计） |
| AC-3 | `web/tests/usage-key-groups.test.tsx`（分组切换保留草稿与已提交条件、行筛选/撤销/清除、租户切换重置）；`internal/relay/console_usage_key_test.go`：`TestConsoleSummariesUsageKeyGroups`；`tests/browser/focus/usage.mjs`；既有 `web/tests/usage-clear-filters.test.tsx`、`web/tests/filter-time-quick.test.tsx`、`web/tests/records-clear-filters.test.tsx` | 切换分组沿用同一已提交条件、未提交草稿保留且不自动生效；查询 URL 仅 Key 维度带 `group_by`；导出 URL 只含已应用条件、`usage/export` 忽略 `group_by` 且 CSV 与切换前逐字一致；行筛选设置 Key ID 并保留其他条件，导出按已应用条件缩小；撤销恢复原条件（含原已有 Key 条件）或原空；清除筛选清空条件且保留分组；分组与撤销由用量功能页本地持有，随页面身份变化复位 | Go 定向通过；vitest 通过；browser focus 通过（含模型条件 + 行筛选 + 撤销 + 清除） |
| AC-4 | `internal/relay/console_usage_key_test.go`：`TestConsoleSummariesUsageKeyScopeAndRoles`、`TestConsoleSummariesUsageKeyFailures`；`web/tests/usage-key-groups.test.tsx`（迟到响应、失败清空旧结果、重试恢复、租户切换重置、响应字段缺失报错）；`tests/browser/focus/usage.mjs`（两隔离租户、平台全部/选定租户、切换租户无旧租户残留、非法时间 400 后清除恢复、全部租户缺失/未知行）；既有 `web/tests/usage-summary.test.tsx` 与 `TestConsoleSummariesUsageTotalsScope` 权限回归 | 平台管理员全部/选租户、租户管理员、财务观察者、开发者（仅分配 Key）、未登录 401、缺租户 400、跨租户 404、非法时间 400 语义不变；响应只含当前可见范围；切换租户重置分组并只读新租户；旧请求迟到响应丢弃；失败仅显示错误+重试，不显示旧合计/行；修正后恢复 | Go 定向通过；vitest 通过；browser focus 通过 |

固定回归范围（交自动化回归）：`make verify-change` 选择到的 Relay 组、前端组与公共控制台旅程；设计未新增分组或改动 `tests/change-rules.json`/`architecture.json`。

## 定向运行记录

- `make dev-go-test PKG=./internal/relay RUN='TestConsoleSummariesUsageKey|TestConsoleSummariesUsageTotals|TestConsoleSummariesExportOwnershipContract|TestConsoleSummariesUsageModelIdentity'`：通过（`TestConsoleSummariesUsageKeyGroups`、`TestConsoleSummariesUsageKeyScopeAndRoles`、`TestConsoleSummariesUsageKeyFailures`、`TestConsoleSummariesExportOwnershipContract` 及既有合计/模型身份用例全部 PASS）。
- `GOCACHE=$PWD/.cache/go-build go test -count=1 -run 'TestConsoleUsageKeysSeededFixture|TestConsoleUsageSeededFixture' ./tests/browser`：通过。
- `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/usage-key-groups.test.tsx web/tests/usage-summary.test.tsx web/tests/app-scope.test.ts web/tests/usage-clear-filters.test.tsx web/tests/filter-time-quick.test.tsx web/tests/architecture.test.ts`：6 文件、43 用例全部通过。
- 浏览器定向：`browser.run(scope=focus)` → 退出码 0；`tests/browser/focus/usage.mjs` 在 1280 与 390 各 880 checks、11 张截图，均 `result:"passed"`（候选 console 资产 `index-Bx-4H9GH.js`，manifest `9eae876589f3`，schema 13）。协调后复验：`tests/browser/focused.mjs` 与 HEAD 无差异，`usage-fixture.mjs`/`usage.mjs` 改动后再次运行 focus，1280/390 各 880 checks 通过并刷新 after 截图。
- 基线取证：`browser.run(scope=before)` 基于 HEAD `daab198` 构建旧前端/后端，当前旅程先完成原有模型用量流程并产出 1280/390 各 6 张基线图；随后调用新增 `/test/seed-usage-keys` 在旧基线返回 404 导致该次退出码 2（预期：旧版本无此新交互）。已配对保留同场景首帧（草稿态）与筛选结果态的 1280/390 前后图。
- 自动化回归首轮（执行 6）在 `node-react-components: make console-test` 失败：既有 `web/tests/tenants.test.tsx` 的角色范围用例在整包并行负载下偶发竞态，`findByText('Scoped One')` 先命中壳层租户下拉选项，而页面表格/搜索区仍在加载，随后 `getByRole('search')` 失败。该用例业务代码与断言未改（产品 UI 无改动），仅在读取当前租户前增加真实页面就绪等待 `await screen.findByRole('search')`，消除既有测试对时序的依赖。复验：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/tenants.test.tsx` 通过（8/8）；`make console-test` 通过（errorcodes 130、tsc 通过、vitest 37 文件 263 用例全部通过，console 构建仍为 `9eae876589f3`）。前端产品代码未变化，之前 `browser.run(scope=focus)` 的 1280/390 880 checks 与截图证据继续有效。

## 截图证据（`development/evidence`，脱敏）

- 前后配对（同序列：1280 草稿态、390 草稿态、1280 筛选结果态、390 筛选结果态）：
  - before：`before-usage-1280-01-draft.png`、`before-usage-390-01-draft.png`、`before-usage-1280-04-filtered.png`、`before-usage-390-04-filtered.png`
  - after：`after-usage-1280-01-draft.png`、`after-usage-390-01-draft.png`、`after-usage-1280-04-filtered.png`、`after-usage-390-04-filtered.png`
- 新增按 Key 交互（仅候选图，旧版本无对应视图）：`after-usage-1280-07-key-groups.png`、`after-usage-390-07-key-groups.png`（按 Key 首屏与合计）、`after-usage-1280-08-key-page2.png`、`after-usage-390-08-key-page2.png`（翻页）、`after-usage-1280-09-key-row-filter.png`、`after-usage-390-09-key-row-filter.png`（行筛选与撤销按钮）、`after-usage-1280-10-key-error.png`、`after-usage-390-10-key-error.png`（非法时间失败态）、`after-usage-1280-11-all-tenants.png`、`after-usage-390-11-all-tenants.png`（全部租户含缺失配置/未知行）。
- 复现：`browser.run(scope=focus)` 重新生成候选图到 `test-results/focus/usage-<width>-*/`；`browser.run(scope=before)` 生成基线图（新路由 404 为预期）。截图为浅色主题、1280×900 与 390×900 视口、同夹具数据与操作序列。已用 Read 检查候选 1280/390 关键图：分组开关与 Key 表、缺失/未知行、错误区与滚动容器均正常，无页面级横向溢出。

## 架构审查返工记录（执行 10）

架构审查（执行 9，候选 `620a9a66`，基线 `daab198`）`architecture_model_status=findings`、`baseline_findings=0`、`regressions=3`、`unresolved=0`。三项均为本次改动引入，主干无既有问题：

1. `web/src/features/usage.tsx:7` 从 `../app/scope` 导入类型，违反 `console-features cannot depend on console-shell`。
2. `web/src/shared/context.ts:4` 从 `../app/scope` 导入类型，违反 `console-shared cannot depend on console-shell`。
3. `web/src/app/scope.ts` ↔ `web/src/shared/context.ts` 形成依赖环（`scope.ts` 原本就依赖 `shared/context.ts`，新增反向类型导入导致）。

修复：把共享展示类型 `UsageGroup`、`UsageKeyUndo` 定义移到业务中立的 `web/src/shared/context.ts`；`web/src/app/scope.ts` 从 `shared/context.ts` 导入并转出这两个类型（reducer 与作用域状态仍由 `scope.ts` 单一持有）；`web/src/features/usage.tsx` 改为从 `../shared/context` 导入 `type UsageGroup`，不再引用 `app/`；`docs/engineering/console-architecture.md` §7.2 同步说明类型归属约束。仅为 TypeScript 类型位置调整，无运行时行为、可见 UI、样式、数据夹具或断言变化；截图证据（1280/390 前后配对与 11 张候选图）继续有效，构件 `index-Bx-4H9GH.js`（`92ccf95ad056`）与先前一致。

本轮验证：
- `make architecture-check`：`{"status": "conformant"}`，报告 `harness-output/architecture/2967c2444eaa45e280e1711752ca7c5a/report.json`（零 findings，三项回归消除）。
- `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/app-scope.test.ts web/tests/usage-key-groups.test.tsx web/tests/architecture.test.ts`：3 文件 16 用例通过。
- `make console-test`：错误码 130、`tsc --noEmit` 通过、vitest 37 文件 263 用例全部通过。
- 通用入口 `tests/browser/focused.mjs` 仍保持 HEAD 原状；测试数据准备仍收在 `tests/browser/usage-fixture.mjs` 与 `tests/browser/focus/usage.mjs` 内。

## 遗留与待固定检查项

- 无未决实现问题。固定回归需覆盖：`make verify-change` 全选中的 Relay 与前端/公共浏览器组、lint/vet/format/build、1440 宽度公共旅程与既有角色/筛选旅程（本节点未重复运行整包与 1440，按项目分工交自动化回归与独立 QA）。
- 已知边界（与设计一致）：缺失配置的非空 Key ID 与空 Key ID 请求沿用既有 `key_controls` 可见性连接，仅在平台管理员「全部租户」等原本可见范围成行；租户范围不出现。对账不匹配路径通过 `requestLedgerUsageKeys` 单测覆盖（公开 API 在正确实现下无法构造不匹配），身份解析失败与存储失败通过真实 HTTP 503 覆盖。

## 架构审查返工记录（执行 13）

架构审查（执行 12，候选 `95783121`，基线 `daab198`）`architecture_model_status=findings`、`baseline_findings=0`、`static_regressions=0`、`regressions=1`、`unresolved=0`。唯一 finding 为 `frontend_features`（模型审查，非静态规则）：用量功能的分组维度、行筛选撤销快照与 `setUsageGroup`/`applyKeyFilter`/`undoKeyFilter` 回调仍放入全局共享 `ConsoleContext` 并由 shell 的 `scope.ts` reducer 持有，功能页交互职责泄漏到业务中立共享层。

修复（未改后端、权限、计费口径、CSV 或测试数据准备；`tests/browser/focused.mjs` 保持 HEAD 原状）：

- `web/src/shared/context.ts`、`web/src/app/scope.ts`、`web/src/app/App.tsx`：完全移除 `UsageGroup`/`UsageKeyUndo` 类型、`usageGroup`/`usageKeyUndo` 状态及 `setUsageGroup`/`applyKeyFilter`/`undoKeyFilter` 回调；`scope.ts` 与 `context.ts` 回到与 HEAD 一致（仅共享作用域状态）。
- `web/src/features/usage.tsx`：分组维度与一步撤销快照改为功能页自身的 `useState`；类型只定义在功能页内。普通筛选提交（`FilterForm` 的 `onApplied`）与「清除筛选」清除撤销但保留分组；行筛选/撤销只经共享的 `c.setFilters` 提交查询条件。
- `web/src/app/App.tsx`：页面重挂键改为身份三元组 `${page}|${tenant}|${revision}`；筛选与页码变化不再重挂页面，由功能页数据依赖重新读取（`web/src/features/records.tsx` 的 `usePageData` 增加 query 依赖），`web/src/shared/ui.tsx` 的 `FilterForm` 在已应用条件变化时同步草稿。功能页交互状态因此随导航/租户/刷新/签出复位，跨筛选提交保留。
- `web/tests/app-scope.test.ts`：移除以已删除 reducer/scope 状态为对象的用量专用断言（该文件恢复 HEAD 原状）；行为断言继续由 `web/tests/usage-key-groups.test.tsx` 与浏览器旅程持有。
- `docs/engineering/console-architecture.md` §7.2 同步说明交互状态归属与页面重挂/筛选同步契约。

本轮定向验证：

- `make architecture-check`：status=conformant，零 findings（报告 `harness-output/architecture/781c47bb253748259024d65b5046dc6c/report.json`）。
- `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/usage-key-groups.test.tsx web/tests/usage-clear-filters.test.tsx web/tests/filter-time-quick.test.tsx web/tests/usage-summary.test.tsx web/tests/records-navigation.test.tsx web/tests/records-clear-filters.test.tsx web/tests/records-request-id.test.tsx web/tests/tenants.test.tsx web/tests/app-scope.test.ts web/tests/architecture.test.ts`：10 文件 67 用例通过；`./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` 通过。
- `make console-test`：错误码 130、tsc 通过、vitest 37 文件 261 用例全部通过（较前减少 2 条为移除的 scope reducer 用量专用断言，行为覆盖仍在功能页测试）；console 构建 `index-DeSl8C73.js`（`13e400faccfc`）。
- `browser.run(scope=focus)`：退出码 0；`tests/browser/focus/usage.mjs` 在 1280 与 390 各 880 checks、11 张截图，均 `result:"passed"`（真实 Go 服务、独立租户与夹具）。
- Go 代码未改，既有定向 Go 结果沿用。截图证据无可见差异（同一 UI、同夹具、同序列），沿用既有 `development/evidence` 中 4 张 before 与 4 张配对 after 及 7 组候选截图；人工检查与像素级基线采集均由固定回归/独立 QA 复核。

未决问题：无。请按固定入口 `make verify-change` 验证整合版本（含 Relay 整包、前端组、公共控制台旅程与架构审查）。
