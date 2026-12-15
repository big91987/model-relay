# 设计方案：用量分析页一键清除筛选并恢复当前租户可导出结果（Issue #222）

- Run：`98ab4c0232be8c91fb7da13e06276b12`；节点 design；执行 4
- 需求基线：`docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/requirements.md`（AC-1～AC-3）
- 结论：**设计就绪，交研发实现**。仅调整用量分析页与直接相关回归；不新增状态、接口、模块边界或依赖，不修改 `architecture.json`、后端、导出格式与权限。

## 1. 架构与边界评估

- 涉及模块只有 `console-features` 的 `web/src/features/usage.tsx`：它已依赖 `console-shared` 与 `console-request-read`，`architecture.json` 现有约束无需变化，也不新增跨模块导入。
- 复用调用日志 #208 已验证的机制，不另建筛选状态：
  - `c.setFilters({})` 调用既有 `scopeReducer` 的 `filtersSet`（`web/src/app/scope.ts`），把 `filters` 置空并把 `pageNumber` 归 1，租户、页面、token、角色不变；
  - `App.tsx` 的 `pageKey` 含 `JSON.stringify(filters)`，清除后 `UsagePage` 重挂载，`FilterForm` 本地草稿（含未提交输入与非法时间值）与 `usePageData` 的旧数据/错误一并销毁，新实例按空筛选重读；
  - 「导出当前筛选」的 `pageAction` 在重挂载后以空 `c.filters` 重新注册，`exportData` 通过 `c.scoped` 仍带当前租户，因此导出自动与页面范围一致。
- 不修改 `web/src/shared/ui.tsx` 的 `FilterForm`（已有 `children` 插槽）、`web/src/features/records.tsx`、`web/src/app/**`、`web/src/styles/**`、`web/src/requests/**` 或任何 Go 后端代码。用量页把清除按钮作为 `FilterForm` 的 `children` 传入，与调用日志同构；不改 `FilterForm` 可避免影响调用日志 #208 与时间快捷项 #213。
- 后端事实核对：`internal/relay/console_reports.go` 的 `workspace/usage` 与 `workspace/usage/export` 共用同一 `requestLedgerExportScope` 谓词（含 `request_id`、`from`/`to` 与租户可见范围），现有 `internal/relay/console_request_id_query_test.go` 与 `console_summaries_test.go` 已覆盖按 Request ID 精确查询、无效时间 400、租户隔离与导出一致性，无需新增接口或后端用例。

## 2. 实现清单（按 AC）

文件：`web/src/features/usage.tsx` — `UsagePage`

1. 文件内新增与 `records.tsx` 相同语义的小函数（AC-1）：
   ```ts
   function appliedFilters(filters: Record<string, string>) {
     return Object.entries(filters).filter(([, value]) => (value ?? '').trim() !== '');
   }
   ```
   只读已应用状态 `c.filters`，不读表单本地草稿；`hasFilters = appliedFilters(c.filters).length > 0`。刻意保留为页面内函数，不改动调用日志或共享模块，避免扩大回归面。
2. 仅当 `hasFilters` 为真时在 `FilterForm` 内渲染清除按钮（AC-1、AC-2）：
   ```tsx
   <FilterForm>
     {hasFilters ? (
       <button type="button" onClick={() => c.setFilters({})}>清除筛选</button>
     ) : null}
   </FilterForm>
   ```
   按钮为 `type="button"`，不触发表单提交；判定为假时不渲染，因此未提交输入、空提交、仅空白提交都不提供可点击的清除操作。位置在筛选区内、`AsyncBody` 之外，零结果与时间非法 400 报错时仍可见可点。沿用 `.filters` 的 `flex-wrap`，不新增样式，按钮不设固定宽度，390px 下随表单换行。
3. 保持 `query = new URLSearchParams(c.filters).toString()`、`c.scoped(\`usage?${query}\`)`、`usePageAction('导出当前筛选', () => exportData(c, \`usage/export?${query}\`))` 不变（AC-3）：清除后重挂载使 `query` 为空、`c.scoped` 仍带当前租户；筛选期间导出仍只带已应用条件与当前租户。不调用 `navigate` / `selectTenant`，不新增 `scope` 字段或 action。
4. 清除后无筛选读取若自身失败，由重挂载后的 `usePageData` 按现有 `AsyncBody` 展示新错误与「重试读取」，不恢复旧条件或旧错误（AC-2）。筛选表单在错误时仍可编辑。

## 3. 关键反例与约束

| 场景 | 期望 | 实现依据 |
| --- | --- | --- |
| 仅在输入框输入未提交草稿（含快捷时间填充） | 不出现「清除筛选」，不触发查询 | 只读 `c.filters`，忽略 `FilterForm` 本地 `values` |
| 提交空表单或仅提交空白/首尾空白 | `trim` 后为空，不算已应用条件 | 与提交时的 `trim` 及服务端空白语义一致 |
| 零结果（如 `request_id` 未命中） | 清除按钮仍可见可点；点击后旧零结果被未筛选合计与明细替换 | 按钮在 `AsyncBody` 外，不依赖 `report` |
| 已应用条件 + 非法时间 400 | 按钮在错误区之外可见可点；点击后旧错误消失、表单含非法时间值清空、以空筛选重读 | `filtersSet` 改变 `pageKey` 触发重挂载；不要在按钮回调中只改本地表单 state |
| 已应用条件 + 额外未提交草稿 | 清除同时清掉草稿 | 重挂载后 `FilterForm` 从空 `console.filters` 重新初始化 |
| 清除后无筛选读取失败 | 仅显示新错误并可重试 | 重挂载后的新 `usePageData` 实例 |
| 从调用日志/路由带入的非空 `c.filters`（同租户切换页面保留筛选） | 用量页显示已应用条件与清除按钮，清除后查询与导出都不带旧条件 | `c.filters` 为唯一已应用状态源；`routeChanged` 保留同租户筛选 |
| 切换租户、登出、刷新 | 现有重置规则不变 | 未改 `scope.ts` / `App.tsx` |
| 导出 | 筛选时只含命中行与当前租户；清除后无旧参数、只含当前租户完整结果 | 现有 `exportData` + `c.scoped`，后端共用查询谓词 |

## 4. 验证设计

正式回归由自动化回归节点运行 `make verify-change`；研发在 `implementation.md` 记录 AC 到测试名与运行证据。

### 研发定向检查

1. **新增离线组件测试** `web/tests/usage-clear-filters.test.tsx`（沿用 `records-clear-filters.test.tsx` 的真实 App + 桩 HTTP 方式）：
   - AC-1：初始无按钮；未提交草稿不显示且不发查询；空提交、纯空白提交不显示；多字段筛选后出现；手动提交仍裁剪首尾空白；快捷时间项只填草稿、不使清除出现。
   - AC-2：零结果下按钮可见可点，清除后最新 `/admin/api/usage` 不带旧条件、合计恢复、旧零结果消失、所有输入清空、「用量分析」标题与当前租户不变；已应用条件 + `from=not-a-time` 400 时按钮在 `.error` 外且可点，先输入额外草稿再清除，旧错误消失、草稿与非法值清空、恢复未筛选数据；清除后无筛选读取 503 时只显示新错误，重试后恢复。
   - AC-3：筛选时导出 URL 带已应用 `request_id` 与当前租户；清除后导出 URL 无任何筛选参数且保留当前租户；从调用日志携带已应用筛选进入用量页时可清除。
2. **更新既有断言**：`web/tests/usage-summary.test.tsx` 原第 199–201、209 行断言“用量页不渲染清除筛选”，与新需求冲突；改为断言已应用条件（含非法时间报错状态）下可见「清除筛选」，并在清除后消失，保留原有合计、错误恢复与租户切换断言。确认 `web/tests/filter-time-quick.test.tsx` 与 `web/tests/records-clear-filters.test.tsx` 等调用日志/共用表单测试保持通过。
3. **扩展真实 Go 浏览器聚焦旅程** `tests/browser/focus/usage.mjs`（自动在 1280 与 390 独立 Go 服务运行）：
   - 旅程开头连续调用两次 `const primary = await seedUsage(); const other = await seedUsage();`，使当前库中存在两个含数据的隔离租户（各 27 条请求）；选中 `primary.tenant`，确认用量请求与页面只针对该租户。
   - AC-1：进入无已应用条件；未提交草稿（含现有快捷项填充）不显示清除、不查询；提交纯空白后不显示。
   - AC-3：按请求 ID `primary.tenant + '-01'` 筛选 → 合计「共 1 条请求」，触发「导出当前筛选」并用 Playwright download 读取真实 CSV：表头 + 1 行，`id` 为该请求 ID、`tenant_id` 为 `primary.tenant`，不含 `other.tenant`。随后点击清除 → 合计恢复「共 27 条请求」、明细恢复、输入清空、无清除按钮、页面与租户不变、最新用量请求无旧筛选且 `tenant=primary.tenant`；再次导出得到 27 行、全部 `tenant_id=primary.tenant`，不含 `other.tenant` 的任何行，且包含 `primary` 的完整请求（同时依赖真实后端验证页面与导出一致）。
   - AC-2：零结果（`missing-request-id`）时清除仍在视口内可点，清除后旧空结果被未筛选结果替换；已应用请求 ID + `from=not-a-time` 触发 400 报错时清除仍在错误区外可见可点，附带未提交草稿，清除后错误消失、全部输入清空、恢复 27 条合计；检查清除按钮 `type=button`、在视口内、`scrollWidth <= innerWidth`。
   - 保留现有最近时间范围快捷项断言（仅填草稿、保留其他字段、不查询、1280/390 可操作）。

本地定向命令（不替代正式回归）：

- `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/usage-clear-filters.test.tsx web/tests/usage-summary.test.tsx web/tests/filter-time-quick.test.tsx web/tests/records-clear-filters.test.tsx`
- `make browser-focus`（或 `make browser-focus-before` 采集修前证据）

### 固定回归已有覆盖与缺口

- 完整 `make console-test` 覆盖 `web/tests/*`（含调用日志清除筛选、时间快捷项、用量合计）与 lint；本次改动仅页面、测试与同名聚焦旅程，`make verify-change` 应选中组件测试、lint 与 `usage.mjs` 的双视口聚焦旅程，不改共享文件，不扩大公共控制台旅程范围。
- 真实多租户后端查询/租户隔离与 `usage/export` 行集合一致性由现有 Go 测试和上述真实 Go 浏览器导出覆盖，不新增后端接口或迁移。
- 清除后无筛选读取失败（503）用离线组件测试覆盖；真实后端无法在固定数据下自然产生该错误，不在浏览器旅程中造假。未覆盖项仅此一项，由组件测试保证。
