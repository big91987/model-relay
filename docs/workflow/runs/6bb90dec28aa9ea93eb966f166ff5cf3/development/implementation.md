# 实现记录：租户名称搜索显示匹配数与可见总数（Issue #219）

- Run：`6bb90dec28aa9ea93eb966f166ff5cf3`；节点 development；执行 5
- 依据：同目录 `requirements.md`、`design.md`；基线 `f7019fedfdb68d234af2096a6362f1d311d81e76`
- 范围：仅租户页名称搜索区的派生计数文本与局部样式；未改后端、共享组件、接口、`architecture.json` 或持久化。

## 1. 改动

| 文件 | 改动 |
|---|---|
| `web/src/features/tenants.tsx` | 在现有 `<div className="tenant-search" role="search">` 内、清除按钮后新增非交互 `<span className="tenant-search-count">{`匹配 ${visibleTenants.length} / ${tenants.length} 个租户`}</span>`。直接复用同一渲染快照的 `visibleTenants`（X）与已加载可见 `tenants`（Y），无新增状态/请求/副作用；沿用 `tenants.length > 0` 门控，无可见租户时不渲染搜索区与计数；未改输入框、清除按钮、`DataTable`、选择/成员/邀请/行操作或排序。 |
| `web/src/styles/app.css` | 在 `.tenant-search` 规则后新增 `.tenant-search-count{flex:0 0 auto;white-space:nowrap;color:var(--text-muted);font-size:13px}`；复用现有 `flex-wrap`，390px 下计数自然换行且不横向溢出。 |
| `web/tests/tenants.test.tsx` | 在既有离线租户搜索用例中补充断言，并新增一个计数展示/非交互断言用例（共 8 个用例）：初始、英文/中文/部分匹配过滤、仅名称匹配、无匹配 0/Y、清除/空白/清空恢复 Y/Y、无可见租户无搜索区与计数、角色受限列表 Y 与 X、计数不改变搜索控件可访问名称/角色或位置、成员表通用搜索不改变租户计数；保留全部原有顺序/选择/成员/邀请/请求数/行操作断言。 |
| `tests/browser/focus/tenants.mjs` | 真实 Go 服务聚焦旅程新增计数断言（1280/390 各 94 项检查）：搜索区初始计数等于已加载可见租户数、过滤后 X 与过滤行数一致且 Y 不变（英文大小写/空白、中文）、无匹配 0/Y 并保留空结果引导与清除、清除/纯空白/清空恢复 Y/Y；计数可见、完整位于视口内、无截断、字号 ≥12px、非按钮/非 label/无 tabindex/无 role、不引入页面横向滚动；搜索框与清除按钮可访问名称不变；沿用无额外 API 请求、当前租户/成员/邀请/顺序/行操作不变断言。 |

## 2. AC → 测试 → 结果

| AC | 持久测试与断言 | 本地结果 |
|---|---|---|
| AC-1 匹配 X / Y 可见总数 | `tenants.test.tsx`：初始 `匹配 4 / 4 个租户`；`  ALPHA  `→`2 / 4`、`客户`/`星`/`studio`→`1 / 4`；仅名称匹配无结果→`0 / 4`；行操作用例 `labs`→`1 / 4`；角色受限列表初始 `2 / 2`、`two`→`1 / 2`、`Alpha`→`0 / 2`。`focus/tenants.mjs`：初始 `匹配 ${total} / ${total}`，英文/中文过滤后 X 与过滤行数一致、Y 为已加载可见总数，且全程 `apiCalls` 不变。 | 通过 |
| AC-2 无匹配 0/Y 与恢复/空租户 | `tenants.test.tsx`：无匹配显示 `0 / 4` 且保留空结果引导与可用清除按钮；点击清除、纯空白、清空输入均恢复 `4 / 4` 与完整列表；`tenants=[]` 时无搜索区、无计数文本、显示「当前范围暂无数据」；选择/成员/邀请/请求数不变。`focus/tenants.mjs`：无匹配 `0 / ${total}` 与空结果引导/清除按钮/成员区可见；清除、纯空白、清空输入恢复 `${total} / ${total}` 与完整列表，无额外 API 请求，当前租户/成员/邀请不变。 | 通过 |
| AC-3 桌面与窄屏可读、无额外请求与隔离 | `focus/tenants.mjs` 在 1280 与 390 两视口验证计数 visible、boundingBox 在视口内、尺寸 >0、`scrollWidth/scrollHeight` 未截断、字号 ≥12px、非交互文本、`documentElement.scrollWidth <= innerWidth`；搜索框/清除按钮可访问名称不变；成员表和邀请记录表与通用搜索保持可用、选择与行操作生效、`apiCalls` 无新增。`tenants.test.tsx` 保留成员表通用搜索独立性断言并加计数不变断言。 | 通过 |

修前可捕捉性：
- 未改实现前运行 `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/tenants.test.tsx`：`7 failed | 1 passed (8)`，失败均因搜索区内无计数文本；实现后 `8 passed`。
- 基线浏览器取证 `scope=before` 退出码 2（预期基线失败）：1280/390 均在初始状态断言「搜索区显示计数」失败，并已在断言前保留基线截图；候选 `scope=focus` 退出码 0。

## 3. 本地实际执行

| 命令 / 入口 | 结果 |
|---|---|
| `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/tenants.test.tsx`（实现前） | 1 文件失败：`7 failed | 1 passed (8)`（确认新断言可捕捉原缺失行为） |
| `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/tenants.test.tsx`（实现后） | 1 文件 `8 passed (8)` |
| `./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` | 通过 |
| 项目浏览器工具 `scope=before`（`make browser-focus-before`） | 退出码 2（预期基线缺少计数）；1280/390 各输出 1 张基线截图，`FOCUS_BASE f7019fe…`，基线前端清单 `0594579b7414` |
| 项目浏览器工具 `scope=focus`（`make browser-focus`） | 退出码 0；`tests/browser/focus/tenants.mjs` 1280 与 390 各 `checks=94, shots=3, result=passed`；候选前端清单 `a16fa6fd5806` |

未运行（留给固定回归/独立 QA）：`make verify-change` 全量回归、其他视口 `browser-console-quick`、构建与架构审查；本变更未触及 `architecture.json` 边界或 Go 代码。

## 4. 视觉证据（同场景、同数据、同视口、同主题、同操作时刻）

场景：租户与成员页，隔离真实 Go 服务，新建租户 `StarLight 客户 <width>` 与 `星河物流 <width>`，选中前者并保留邀请记录；浅色主题，高度 900，搜索前滚动到顶部后抓取初始状态。候选另附中文筛选「星河」与无匹配两种状态截图（仅改动后）。

- 基线（`f7019fe` HEAD，无计数）：`development/evidence/before-tenant-search-1280.png`、`development/evidence/before-tenant-search-390.png`
- 候选（当前工作区，前端清单 `a16fa6fd5806`）：`development/evidence/after-tenant-search-1280.png`、`development/evidence/after-tenant-search-390.png`
- 候选补充（仅改动后）：`development/evidence/after-tenant-search-filtered-1280.png`（匹配 1 / 2）、`development/evidence/after-tenant-search-filtered-390.png`、`development/evidence/after-tenant-search-empty-1280.png`（匹配 0 / 2）、`development/evidence/after-tenant-search-empty-390.png`

差异：基线搜索区仅有输入框与「清除搜索」按钮；候选在其后显示「匹配 X / Y 个租户」，1280 下与搜索控件同排，390 下自然换到下一行并完整显示，无截断、无页面横向滚动，其余布局与数据未变。

复现方式：
1. 基线截图：保留新增断言后执行项目浏览器工具 `scope=before`（或 `make browser-focus-before`），预期在初始计数断言失败并输出 `FOCUS_IMAGE`。
2. 候选截图与聚焦结果：执行 `scope=focus`（或 `make browser-focus`），输出 1280/390 各 3 张 `FOCUS_IMAGE` 且 94 项检查通过。

## 5. 待固定检查项

- 自动化回归节点运行 `make verify-change`，按改动选择 `node-react-components`、`node-lint`、聚焦旅程（`tests/browser/focus/tenants.mjs` 已含 1280/390）及其他受选检查；独立 QA 核对 AC-1～AC-3 覆盖与回执。
- 无可见租户的浏览器旅程未新增独立服务夹具，由 `tenants.test.tsx` 离线用例覆盖（与设计一致）。
