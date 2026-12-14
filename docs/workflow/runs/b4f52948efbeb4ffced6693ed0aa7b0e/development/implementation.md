# 实现说明：按租户名称快速找到可管理的租户（Issue #212）

- Run：`b4f52948efbeb4ffced6693ed0aa7b0e`；节点 development；执行 5；日期 2026-12-15。
- 基线：`main` `f05c1d8d21a7384096c6d3630f41141a72e6300e`。
- 设计输入：`docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/design.md`。
- 结论：实现完成，可进入自动化回归。纯前端页面增量，无 Go、接口、存储、权限、依赖或架构边界变化。

## 1. 改动文件

| 文件 | 改动 |
|---|---|
| `web/src/features/tenants.tsx` | `TenantsPage` 新增本地 `tenantQuery` 状态；新增 `normalizeTenantQuery`（`trim().toLocaleLowerCase()`）与 `filterTenantsByName`（仅匹配 `row.name`，保持原顺序）；`tenants.length > 0` 时在租户表上方渲染 `.tenant-search`（`role="search"`，输入框 `aria-label`/`placeholder`「按名称搜索租户」，按钮「清除搜索」，无关键词时禁用）；租户 `DataTable` 传入 `values={visibleTenants}`、`filtered`、`empty` 搜索专用文案（无可见租户时仍用默认「当前范围暂无数据」），并以 `key={needle}` 在关键词变化时重置分组。未改列定义、行操作、成员/邀请表、`selectTenant` 或任何 API 调用。 |
| `web/src/styles/app.css` | 末尾追加 `.tenant-search{display:flex;flex-wrap:wrap;gap:12px;align-items:center;margin-bottom:16px}.tenant-search input{flex:1 1 220px;min-width:0}`；复用现有控件样式，不新增主题颜色。 |
| `web/tests/tenants.test.tsx` | 新增 7 个离线组件用例，参考 `app-harness.tsx` 渲染真实 App，覆盖中英文/大小写/首尾空白/纯空白、仅名称匹配、空结果与清除、原顺序、已选租户与成员/邀请表不变、无额外请求、行操作绑定筛选行、无可见租户默认空表、非平台角色可见范围与权限。 |
| `tests/browser/focus/tenants.mjs` | 新增租户页聚焦真实 Go 服务旅程（1280/390），隔离库创建 `StarLight 客户 <width>` 与 `星河物流 <width>` 两个测试租户、选择当前租户并创建测试邀请；记录筛选前 API 请求并校验筛选/空结果/清除期间无新请求与成员/邀请区域不变。 |

未改动：`web/src/shared/ui.tsx`（共享 `DataTable` 逻辑保持原样）、Go 代码、`architecture.json`、`tests/browser/console.mjs` 与视觉夹具。

## 2. 验收条件 → 测试与本地结果

| AC | 持久测试/旅程 | 本地结果 |
|---|---|---|
| AC-1 名称部分匹配、忽略首尾空白与英文大小写、中文 | `web/tests/tenants.test.tsx`「matches part of the name, ignoring case and surrounding spaces, while preserving order」「matches only tenant names, not other row fields or ids」「keeps row actions tied to the filtered tenant」；`tests/browser/focus/tenants.mjs` 输入 `  STARLIGHT  ` 与 `星河` 命中/排除断言 | 组件通过；浏览器 1280/390 各 47 项检查通过 |
| AC-2 空结果、清除与空白恢复完整列表 | 组件「shows a clear search empty state and restores the full list via clear or whitespace」「keeps the default empty table when no tenant is visible」；浏览器无匹配文案、清除按钮与清除后顺序恢复、纯空白/清空恢复、API 请求数不变 | 通过 |
| AC-3 不影响已选租户、成员表、权限，双视口可用 | 组件「keeps the selected tenant, member and invitation tables and permissions unchanged」「does not widen a role-scoped visible tenant list or grant actions」+ `web/tests/table.test.tsx`（共享 DataTable 回归）；浏览器保持当前租户值、成员/邀请区域文本、邀请表自身通用搜索，1280/390 控件在视口内且 `scrollWidth <= innerWidth` | 组件 10/10（含 table.test.tsx）；浏览器 1280/390 均通过 |
| AC-3.4 相邻行为不变 | 未改共享组件与行操作；成员表自身通用搜索在组件用例中验证仍独立工作；`web/tests/table.test.tsx` 通过 | 通过 |

修复前验证：
- 组件测试在未改页面时运行，7 个用例中 6 个失败（无专用搜索控件/空结果文案等），仅「无可见租户默认空表」原本即成立；实现后 7/7 通过。
- 浏览器 `before` 作用域在基线 `f05c1d8d…` 上运行新旅程，在首次搜索控件断言处失败并保留基线截图；候选 `focus` 作用域在两个宽度均通过。

## 3. 本地已执行检查

| 命令/入口 | 结果 |
|---|---|
| `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/tenants.test.tsx` | 7 passed（实现前 6 failed / 1 passed） |
| 同上含 `web/tests/table.test.tsx` | 2 files / 10 tests passed |
| `./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` | exit 0 |
| 项目浏览器工具 scope `before`（`make browser-focus-before`） | 按预期失败于「租户列表旁提供搜索区域」，基线版本 `f05c1d8d…`，1280/390 截图已保留 |
| 项目浏览器工具 scope `focus`（`make browser-focus`） | 1280、390 均 passed，`checks: 47` |

待固定检查项：`make verify-change`（自动化回归节点）与独立 QA 复核；本地未运行全量 `console-test`/`make lint`/三视口控制台旅程（按增量开发约定留给固定节点）。

## 4. 视觉证据

同一场景（租户页已创建两个隔离测试租户、选中 `StarLight 客户 <width>` 并存在一条测试邀请，浅色主题「跟随系统」，1280×900 / 390×900），操作前滚动到页首。基线显示通用「搜索当前列表」；候选显示按名称搜索工具栏（初始「清除搜索」禁用）、筛选结果与空结果。

| 版本 | 1280 | 390 |
|---|---|---|
| 基线 `f05c1d8d` | `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/development/evidence/tenants-search-before-1280.png` | `…/development/evidence/tenants-search-before-390.png` |
| 候选（初始搜索态） | `…/development/evidence/tenants-search-after-1280.png` | `…/development/evidence/tenants-search-after-390.png` |
| 候选筛选态（`星河`） | `…/development/evidence/tenants-search-filtered-1280.png` | `…/development/evidence/tenants-search-filtered-390.png` |
| 候选空结果态 | `…/development/evidence/tenants-search-empty-1280.png` | `…/development/evidence/tenants-search-empty-390.png` |

复现方式：新旅程先以 `make browser-focus-before`（或浏览器工具 scope `before`）对 HEAD 基线运行得到 before 图；再以 `make browser-focus`（scope `focus`）对候选运行得到 after/filtered/empty 图，文件位于 `test-results/focus/tenants-<width>-*/<n>.png`。截图中的账号均为受控示例文本，无真实凭据或真实租户数据。

## 5. 待验/后续

- 自动化回归节点执行 `make verify-change`，预计命中 `core`、`node-react-components`、`browser-console-one-width`（`web/src/styles` 规则）、`browser-focus`（新旅程）等；`tests/browser/focus/tenants.mjs` 也会触发 `browser-focus` 的 run_matched 定向执行。
- 独立 QA 核对 AC-1～AC-3（含角色可见范围、筛选后行操作与双视口不溢出）及视觉配对证据。
- 无设计变更需求，无阻塞。
