# 设计方案：用量分析按应用 Key 对账（Issue #237）

- Run：`34b6c2e510a398eef4c0c20ba902cdc3`；节点 design；基线 main `daab198f0fecd8c3d9cd1dbd41640a3b78b7b35a`
- 需求依据：同目录 `requirements.md`（AC-1～AC-4 沿用原编号）
- 结论：**设计就绪，可交研发**；不改扣费、预算、Key 生命周期、权限/租户可见范围、CSV 列与格式、数据库记录或 schema；`architecture.json` 不变。

## 架构判断（最小必要）

- 范围与边界：这是既有「用量分析」读模型在同一范围内增加一个稳定分组维度，不是新领域。所有改动仍在 `internal/relay` 包与 `web/src/` 现有模块内；不新增包、表、写接口或迁移。
- 事实源：分组键是账本事实 `requests.key_id`（请求写入后不变；轮换只新增/失效 `key_generations`，Key ID 和请求 `key_id` 不变）。名称与生命周期状态是当前 Key 配置，只在扫描结束后由独立身份解析步骤读取，**不进入账本扫描/聚合**，因此改名、停用、撤销、轮换或配置缺失都不能改变归组或金额。
- 单一规则沿用：费用分类与累计继续只由 `ledger_export.go` 的 `feeStatus`、`requestLedgerSettlementProjection` 与 `requestLedgerTotalsResult.accumulate/add` 持有；分组、排序、对账只由 `usage_report.go` 持有；Key 生命周期状态继续只由 `console_keys.go` 的 `loadKeyAccess`/`keyAvailabilityState` 判定，新 `key_identity.go` 只负责按 Key ID 解析展示名称/状态，不重写可用性规则、不读 `digest`/`hint`。
- 失败边界：非法分组参数 400；扫描、身份读取或对账不一致均使整次读取失败（503），不返回部分行或不可解释合计；前端失败时结果区只保留错误与重试，不显示旧范围/旧分组/旧租户合计。

## 共用决策（各 AC 引用）

### D-1 服务端分组契约（`internal/relay/console_reports.go`、`usage_report.go`、`ledger_export.go`、新增 `key_identity.go`）

- `GET /admin/api/usage` 新增查询参数 `group_by`：空/`model`（默认，保持现有按模型响应不变，仅新增回显字段 `group_by:"model"`）或 `key`；其他值返回 `400 invalid_group_by`（同步登记 `web/src/shared/error-codes.ts`）。`usage/export` 不读取 `group_by`。
- `ledger_export.go`：`requestLedgerRow` 增加 `KeyID string`（读 `r.key_id`，NULL 归为空串），仅供报表分组消费；结算投影、导出列、导出谓词、`feeStatus` 不变。`scanRequestLedger` 仍是唯一逐请求扫描入口。
- `usage_report.go`：把现有模型分组累积抽象为按分组维度取键的同一套扫描/累计/逐项对账流程，`requestLedgerUsage` 增加维度参数；模型维度保留现有字段与排序，Key 维度按 `row.KeyID` 累积（空串即未知组）。每个请求只经 `feeStatus` 分类一次并同时入组与入合计；组逐项 `add` 后必须等于 `totals`，否则返回错误（适配器 503）。未知组固定排最后；已知组按名称小写、再按 Key ID 排序，保证同名不同 Key 分行且顺序稳定。
- `key_identity.go`（新）：在扫描结束后按去重后的非空 Key ID 各读一次当前配置，返回类型化状态：
  - `app_keys` 与 `key_controls` 记录齐全：`name` 来自 `app_keys.name`，`key_status` 复用 `keyAvailabilityState`（经 `loadKeyAccess` 与代次、租户状态判定，产出 `active|rotation_grace|disabled|revoked|expired|no_live_generation|tenant_paused`）；只选显式列，不选 `digest`/`hint`。
  - 任一记录缺失：`key_status="missing"`，`name=""`，仍按该 Key ID 成行；不用别名、请求列或租户记录猜名称。
  - 空 Key ID：`key_status="unknown"`，`key_id=""`、`name=""`，按固定未知组展示且不提供按 Key 筛选；其请求与金额照常计入合计。
- 响应（`group_by=key`）：`{"group_by":"key","items":[...],"totals":{...},"unknown_key":{...totals 字段...},"applied_time":{...},"currency":"USD","unknown_is_not_zero":true}`。每个 item 为 `key_id`、`name`、`key_status` 加上 `requestLedgerTotalsResult.response()` 的全部字段（`requests`、`fee_micro_usd`、`cost_micro_usd`、`reserved_micro_usd`、`pending`、`confirmed_requests`、`pending_requests`、`not_charged_requests`、`zero_fee_requests`）；金额仍为十进制字符串。未知行也出现在 `items` 中（计入合计），`unknown_key` 供表分页外解释。响应体不得出现密钥正文、`digest`、`hint`、代次凭据等任何凭据派生字段。
- 归属契约测试 `TestConsoleSummariesExportOwnershipContract` 同步把 `key_identity.go` 列入 owner，并把 Key 身份解析标记纳入唯一归属守卫，防止别处复制费用/分组/生命周期规则。

### D-2 页面分组与行筛选状态（`web/src/app/scope.ts`、`App.tsx`、`shared/context.ts`、`shared/usePageData.ts`、`features/usage.tsx`）

- 页面在 `filtersSet` 时会按 `pageKey` 重挂载，因此分组选择和「按 Key 筛选」撤销快照必须与筛选一样由 `scope.ts` 单一持有（shell 是唯一写入者）：
  - `usageGroup: 'model' | 'key'`（默认 `model`），action `usageGroupSet`；不进入 `filters`、不作为筛选条件。
  - `usageKeyUndo: { previousFilters: Record<string,string>; appliedKey: string } | null`，action `usageKeyFilterApplied { keyID }` 写入开启态（保留原筛选快照）并设置 `filters = {...filters, key: keyID}`；`usageKeyFilterUndo` 恢复 `previousFilters` 并清空；若点击行 Key 已等于当前已应用 Key，保留已有撤销记录不重复覆盖。
  - `filtersSet`（普通提交/清除/撤销后被导航覆盖）清空 `usageKeyUndo`，不改 `usageGroup`；`tenantSelected`、租户变化或跨页的 `routeChanged`、`signedOut` 重置 `usageGroup='model'` 与 `usageKeyUndo=null`（沿用并扩展现有重置语义，不改变 filters 既有规则）。
- `usePageData` 增加可选依赖键（如 `group_by` + 已应用条件）；状态携带加载时的依赖键，依赖已变化的首次渲染即视为 loading，不把旧分组/旧范围结果显示在新选择下；effect 清理用 active 标志丢弃迟到响应。现有调用方不传依赖时行为不变。
- `UsagePage`：
  - 在 `AsyncBody` 外渲染分组切换（`aria-label="分组方式"`，选项「按模型」「按应用 Key」，默认按模型）和撤销控件；切换只 dispatch `usageGroupSet`，不触碰 `FilterForm` 草稿，不改变导出。
  - 查询 URL 由 `c.filters`（沿用去空白后的已应用条件）+ `group_by=key`（仅 Key 分组）构造；导出仍只用 `c.filters` 构造 `usage/export?...`，与分组无关。`TOTALS_FIELDS`/响应校验覆盖 totals 与 `items` 必填字段，缺字段或形状不符按读取失败处理（抛错进入错误区），不静默显示空表。
  - Key 分组表格列：名称+状态、稳定标识（`key_id`，技术值）、请求、已确认租户费、待确认请求数（`pending_requests`）、保守预留、已定稿、未计费、真实零费用，以及「按此 Key 筛选」操作；未知行显示固定未知标签、无 Key ID、无筛选按钮；`missing` 行只显示 Key ID 与记录缺失。状态用共享 `keyAvailabilityText` 词典（补 `missing: 记录缺失`、`unknown: 归属未知`）展示，页面不重推生命周期。费用单元格在 `pending_requests>0` 标「非最终，含待确认」；零请求范围仍显示「当前筛选范围无请求」而非真实零费用；真实零费用用 `zero_fee_requests` 列区分。摘要区在 Key 分组补充未知行说明（复用现有 `unknown_identity` 说明样式）。
  - 行筛选点击 dispatch `usageKeyFilterApplied`；撤销按钮仅在 `usageKeyUndo` 且当前已应用 Key 等于 `appliedKey` 时显示，点击 `usageKeyFilterUndo`。`清除筛选` 仍清空全部已应用条件（含 Key 与撤销记录）。

### D-3 浏览器夹具与文档

- `tests/browser/console.go` 增加独立测试路由 `/test/seed-usage-keys`（经 `tests/browser/usage-fixture.mjs` 导出新辅助函数，不改现有 `/test/seed-usage` 的 27 请求/26 模型组契约），每次生成隔离租户与多 Key 受控数据：同名不同 Key、同一 Key 轮换前后请求（含新代与已 retired 旧代）、停用/撤销/过期 Key 历史、非空 Key ID 但配置缺失、缺 Key ID（NULL/空）、待确认/未计费/真实零费用/已定稿/超过 2^53 金额，并让 Key 行超过 25 行以覆盖翻页与表内搜索；可重复调用生成第二个隔离租户。夹具只准备受控数据，不调用厂商，不直接改产品测试结论。
- 更新 `docs/engineering/console-architecture.md` §7.2：记录 `group_by=key` 契约、Key 行字段/状态、`key_identity.go` 归属与不含凭据的边界。

## 按 AC 的增量决策

| AC | 改动入口 | 复用点 | 关键反例 | 验证入口（研发定向 / 固定回归补充） |
| --- | --- | --- | --- | --- |
| AC-1 | D-1 的 key 分组与 `key_identity.go`；D-2 的 Key 列/状态/未知行 | `requests.key_id` 稳定标识；现有 `keyAvailabilityState` 生命周期状态；未知组固定排最后 | 把 `app_keys` 连进扫描/聚合会让改名/删除影响金额或拆分历史；用名称做分组键会合并同名 Key；配置缺失时猜测名称或并入其他 Key；响应带出 `digest`/`hint` | 研发：`internal/relay/console_usage_key_test.go`（同名分行、轮换同 Key ID 合并、停用/撤销/过期保留、配置缺失行、未知行、响应字段与序列不含凭据）；`web/tests/usage-key-groups.test.tsx`（Key 列渲染/未知行无按钮/缺失状态）；浏览器 `tests/browser/focus/usage.mjs` 用真实 Go 服务与 `seed-usage-keys` 核对页面/网络响应并检查无密钥派生字段。固定回归：`make verify-change` 选中的 Relay/前端组及既有按模型识别回归。 |
| AC-2 | D-1 的单一扫描、分组累计与 `add` 对账；D-2 表格与状态展示 | `scanRequestLedger`、`feeStatus`、`requestLedgerTotalsResult.response/accumulate/add`、客户端 `DataTable` 翻页/搜索不改服务端合计 | 客户端累加 items 或在 SQL 二次实现 `feeStatus`；翻页/搜索影响合计；把待确认当最终 0、把无请求当真实零费用；未知行不计入合计或对账不匹配仍发布 | 研发：Go 集成测试覆盖两租户多 Key、待确认/未计费/真实零费用/超 2^53、含未知行的逐项相加等于 totals、`page/page_size` 不改变结果、导出 CSV 与账本对账、对账失败与存储失败返回 503 无部分结果；组件测试（含 26 项翻页/搜索、状态区分）；浏览器 focus 真实服务翻页/搜索并核对合计。固定回归：现有用量合计/导出/费用状态用例与公共控制台旅程。 |
| AC-3 | D-2 的 scope 状态、查询与导出 URL 分离、行筛选/撤销；D-1 中 export 不读 `group_by` | 现有 `FilterForm` 草稿/去空白/清除/时间快捷项；`requestLedgerExportScope` 与 `usage/export` 原样 | 分组切换重挂载导致未提交草稿丢失或自动生效；`group_by` 进入导出查询或改变导出集合；行筛选丢失其他已应用条件；撤销恢复成空筛选而不是点击前（含已有 Key 条件） | 研发：`app-scope.test.ts`（新 action 与重置）；`usage-key-groups.test.tsx`（切换保留草稿且带相同已应用参数、导出 URL 不含 `group_by`、行筛选保留其他条件、撤销恢复原 Key 条件/原空、清除后状态）；Go 测试 `usage/export` 忽略 `group_by` 且行集不变；浏览器 focus 在真实服务上切换分组、行筛选/撤销并核对导出 CSV 参数与行集。固定回归：现有 `usage-clear-filters`/筛选组件测试与控制台导出行程。 |
| AC-4 | D-1 沿用 `resolveReportVisibility`/`requestLedgerExportScope`；D-2 依赖键加载与错误区；D-3 两租户夹具 | 现有角色/租户地址与 401/400/404 语义；`AsyncBody` 错误+重试与 `FilterForm` 在错误区外；租户切换 reducer 重置；`usePageData` 迟到响应丢弃 | 分组/行筛选扩大可见范围或跨租户泄露；租户切换或分组切换后旧请求迟到覆盖新结果，或失败时旧合计/行继续当作本次结果；身份解析在可见范围之外读取/输出其他 Key | 研发：Go 测试覆盖平台管理员全部/选租户、租户管理员、财务观察者、开发者、未登录 401、缺租户 400、跨租户 404、非法时间 400、存储/分组失败 503 后修正恢复；组件测试迟到响应（延迟 Promise 乱序）、失败清空旧结果并重试、切换租户/分组、行筛选失败后撤销可用；浏览器 focus 用两个隔离租户数据验证切换租户、筛选、失败后修正恢复、无旧租户残留；开发者/角色 UI 可见范围沿用现有控制台角色旅程与 Go HTTP 集成证据。固定回归：既有权限/租户隔离与用量失败恢复用例。 |

## 验证范围与缺口说明

- 研发定向运行：`make dev-go-test PKG=./internal/relay RUN='TestConsoleSummariesUsageKey|TestConsoleSummariesUsageTotals|TestConsoleSummariesExportOwnershipContract'`；`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/usage-key-groups.test.tsx web/tests/usage-summary.test.tsx web/tests/app-scope.test.ts`；`make browser-focus`（含修前对照时 `make browser-focus-before`）。
- 改动触及 `scope.ts`/`App.tsx`/`shared/usePageData.ts` 等共享前端文件与 Relay 报表共享读取，固定回归 `make verify-change` 会保留/扩大对应 Relay 与公共浏览器组；无需新增测试分组或改 `tests/change-rules.json`、`architecture.json`。
- 已知边界：租户范围可见性继续由 `key_controls` 连接决定，因此缺 Key ID 的请求只在平台管理员「全部租户」等原本可见的范围出现，租户范围不可见；配置记录缺失的非空 Key ID 同样只在原本可见范围成行。这是“范围之外不进入响应”的既有语义，不做回填或可见性变更。
- 固定回归负责跨宽度公共控制台旅程、lint/vet/build 与整包选择；本次定向旅程覆盖 1280/390 与真实 Go 服务关键对账路径。独立 QA 按 AC-1～AC-4 核对实际覆盖与失败证据。
