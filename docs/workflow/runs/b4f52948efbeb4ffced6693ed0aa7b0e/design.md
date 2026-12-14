# 设计方案：按租户名称快速找到可管理的租户（Issue #212）

- Run：`b4f52948efbeb4ffced6693ed0aa7b0e`；节点 design；执行 4
- 基线：main `f05c1d8d21a7384096c6d3630f41141a72e6300e`
- 输入：`docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/requirements.md`（AC-1～AC-3）
- 结论：**设计就绪**。无新增后端接口、权限、数据或架构边界变更；纯前端页面内增量。

## 1. 架构评估与边界

- 入口：`web/src/features/tenants.tsx`（`TenantsPage`），属于 `console-features`，仅依赖 `console-shared`；无需改动 `architecture.json` 或 `docs/engineering/console-architecture.md`。
- 不修改 `web/src/shared/ui.tsx` 的 `DataTable` 通用搜索。原因：该搜索被成员表、邀请记录表、账单、Key、模型、用量等共用，扩展其匹配规则或空状态会直接改变其他表格（违反 AC-3.4）。租户列表改用 `DataTable` 的既有 `filtered` 与 `empty` 两个可选入口，外部提供筛选结果，即天然绕过通用搜索、保留排序与行操作。
- 状态归属：关键词只存在 `TenantsPage` 组件本地 `useState`，只对 `usePageData` 已加载的 `tenants` 做 `Array.prototype.filter`；不写 URL/存储，不触发 `c.api.request`、不改 `c.selectTenant` / 当前租户 / 页面数据，不涉及成员与邀请表（AC-3.1、AC-3.2）。

## 2. 交互与实现清单（按 AC 编号）

实现文件：`web/src/features/tenants.tsx`、`web/src/styles/app.css`。测试文件：`web/tests/tenants.test.tsx`（新增）、`web/tests/table.test.tsx`（保留不改作回归）、`tests/browser/console.mjs`（扩展真实 Go 服务旅程）。

**AC-1 按名称部分匹配**
- 在租户列表 `DataTable` 正上方渲染工具栏（`<div className="tenant-search" role="search">`），包含受控输入框（`type="search"`、`aria-label`/`placeholder`「按名称搜索租户」）与清除按钮。仅当 `tenants.length > 0` 时显示工具栏，避免与「没有可见租户」的默认空表混淆。
- 新增纯函数（同文件，feature 内持有业务规则）：`normalizeTenantQuery = query.trim().toLocaleLowerCase()`；`filterTenantsByName(tenants, query)` 在 `needle` 为空时返回原数组，否则 `tenants.filter(row => String(row?.name ?? '').toLocaleLowerCase().includes(needle))`。
- 匹配仅用 `row.name`，不匹配 id/状态/负责人/模型等字段（避免通用表格 JSON 搜索的误命中）；`Array.prototype.filter` 保持服务端返回顺序（AC-1.3）。`toLocaleLowerCase` 保证英文大小写不敏感，中文按原字符包含匹配（AC-1.2）。
- 过滤结果直接作为 `DataTable` 的 `values`，并传 `filtered`，阻止内部发起另一层搜索；列定义与 `Actions` 渲染完全不动，行操作仍接收原始行对象（AC-1.3）。

**AC-2 空结果、清除与恢复完整列表**
- 清除按钮（文案「清除搜索」，在无关键词时隐藏或禁用；建议沿用现有按钮语义，用 `disabled={!query}` 或条件渲染，测试按可点击状态断言）点击后 `setQuery('')`，恢复 `tenants` 全量。
- 传给租户 `DataTable` 的 `empty` 改为搜索专用文案，如「没有名称匹配的租户，可修改关键词或清除搜索」；注意该 `empty` 只在 `tenants.length > 0` 分支使用，因此不会覆盖服务端无可见租户时的默认「当前范围暂无数据」。关键词 trimmed 为空时 `visible` 等于全量，不会出现搜索空结果（AC-2.3）。
- 受控输入清空或改为纯空白即 `needle === ''`，回到全量（AC-2.2）。`DataTable` 在 `values` 空时渲染 `empty`，有数据时沿用 25 行分组；分组页码会按 `Math.min(group, pages)` 自动收敛，无需额外重置（如需切换关键词回到第 1 组，可把 `query` 纳入该 `DataTable` 的 `key`，由研发按测试验证结果决定，但不要改 `shared/ui.tsx`）。

**AC-3 不影响选择、成员表与权限，且双视口可用**
- 不修改 `c.selectTenant`、`usePageData` 回调、`members` / `invitations` 区域与角色判断；筛选期间不调用任何 `c.api.*` 或上下文写方法。成员表与邀请记录表各自仍是未传 `filtered` 的默认 `DataTable`，原有通用搜索与空状态不变（AC-3.1、AC-3.4）。
- 可见租户集合仍完全来自 `c.collection('tenants')` 的服务端结果，客户端不新增可见性逻辑（AC-3.2）。
- 样式加到 `web/src/styles/app.css`：`.tenant-search{display:flex;flex-wrap:wrap;gap:12px;align-items:center;margin-bottom:16px}` 且 `.tenant-search input{flex:1 1 220px;min-width:0}`。复用现有 `.toolbar` 的换行思路与 `.empty` 空状态外观；`flex-wrap` + `min-width:0` 保证 390px 下输入框与按钮可换行且不撑宽页面、1280px 单行展示（AC-3.3）。不新增主题颜色或内联样式。
- 复用/反例提示：
  - 反例：给 `DataTable` 的 `query` 匹配逻辑加 `match` 回调并改默认行为 → 会影响其他页面；本方案不动共享组件。
  - 反例：用 `row.name.toLowerCase()` 前不 `trim` 关键词，或对整行 `JSON.stringify` 匹配 → 违反 AC-1.2 / 只匹配名称。
  - 反例：在搜索时调用 `selectTenant` 或重新 `collection('tenants')` → 违反 AC-3.1/隔离。
  - 反例：把 `empty` 传成默认文案或全局替换「当前范围暂无数据」→ 无法区分搜索无结果与无可见租户。

## 3. 验证入口（供研发映射）

- 离线组件测试：`web/tests/tenants.test.tsx`，参考 `web/tests/app-harness.tsx` 与 `web/tests/records-clear-filters.test.tsx` 的渲染方式；覆盖至少两个不同名称租户（含中英文与大小写混合）、部分匹配、首尾空白、纯空白、无匹配文案与清除按钮、恢复顺序、已选租户与成员表不变、不产生额外 API 请求。`make dev-go-test` 面向 Go 测试，离线组件用 `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/tenants.test.tsx`。
- 真实 Go 服务浏览器旅程：扩展 `tests/browser/console.mjs`（或按 `tests/README.md` 选择租户聚焦入口），在隔离测试环境准备至少两个名称可区分的租户，于 1280 与 390 验证输入/空结果/清除、无横向溢出、已选租户与成员表不变；保持 `tests/browser/console-visual.mjs` 既有快照/断言不被搜索入口误伤。
- 正式回归由 `make verify-change` 运行，`implementation.md` 记录 AC 与测试证据。

## 4. 风险与未决问题

- 无未决需求问题、无架构变更。实现时注意 `DataTable` 过滤模式下分组页码的既有行为，按测试确认切换关键词后的分组位置即可。
