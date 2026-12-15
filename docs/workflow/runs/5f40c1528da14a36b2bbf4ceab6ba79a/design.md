# 最近 7 天时间快捷项 — 增量设计

Issue: #233　需求基线：`requirements.md`（沿用 AC-1～AC-3）
范围：仅共享时间快捷选项与受影响的两个既有页面；不改后端、查询/导出语义、计费统计、样式规则或架构边界。

## 架构评估

- 改动只落在 `web/src/shared/ui.tsx` 的私有常量数组 `QUICK_RANGES` 数据内容；不新增模块、导出、状态、类型、接口或依赖，`console-shared` 不引入 features/app，符合 `architecture.json`（无需更新）。
- 两个受影响页面 `web/src/features/records.tsx`、`web/src/features/usage.tsx` 均通过既有 `FilterForm` 获得选项，无需页面改动。共用一次即可覆盖两页。
- 复用既有 `utcSecond`、点击处理与草稿 state；不新增抽象层或配置项。`FilterForm` 的提交、导出、清除筛选、非法时间恢复均由既有 console context 与页面逻辑持有，本次不触碰。

## 增量决策（按 AC）

| AC | 改动入口 | 复用点 | 关键反例 / 边界 | 验证入口 |
| --- | --- | --- | --- | --- |
| AC-1 | `web/src/shared/ui.tsx` 的 `QUICK_RANGES` 追加 `['最近 7 天', 7 * 24 * 3600 * 1000]`。 | 既有 `onClick` 同时刻取 `end = new Date()`，`from = utcSecond(end - span)`、`to = utcSecond(end)`；UTC 秒级格式和毫秒级精确跨度。 | 跨月/跨年/闰年仍严格相差 604800 秒；点击瞬间取一次时间，起止不漂移；不改变 1 小时、24 小时数值与顺序语义。 | 组件测试 `web/tests/filter-time-quick.test.tsx` 扩展两页可见性与 168 小时精确计算（含跨年、闰年）；浏览器 `focus/records.mjs`、`focus/usage.mjs` 断言两页按钮与差值。 |
| AC-2 | 不改 `FilterForm` 的 `onClick`/`onChange`/提交与清除逻辑。 | 快捷项只 `setValues(prev => ...)` 更新 `from`/`to` 草稿；提交沿用现有 `FilterForm` 表单与 `console` 已应用筛选；导出读已应用条件；清除筛选走 #208/#222 既有路径。 | 草稿保留未裁剪的其他字段；点击不请求、不改变导出范围、不显示清除筛选；手工改写后按改写值提交；未提交快捷草稿不影响导出；清除后时间字段清空并恢复无筛选；切页保留已应用筛选；非法时间提示后仍可编辑并用快捷项恢复。 | 组件测试扩展现有草稿保留、导出隔离、提交已编辑值、非法时间恢复、清除筛选用例，对两页各覆盖 7 天；浏览器 focus 旅程在提交/导出/清除序列中插入 7 天操作。既有 `records-clear-filters.test.tsx`、`usage-clear-filters.test.tsx` 继续由组件回归覆盖。 |
| AC-3 | 无样式改动；沿用 `.filter-quick{display:flex;flex-wrap:wrap;gap:8px}`。 | 现有快捷按钮渲染结构与 `type="button"`。 | 新增第三项在 390 换行但仍完整位于视口内、无横向滚动；桌面 1280/1440 按钮可见可点；1 小时/24 小时仍可用、其他筛选控件不回归。 | 浏览器 focus 旅程把 7 天纳入可见性、`boundingBox` 在视口内与 `documentElement.scrollWidth <= innerWidth` 断言；固定回归全宽度重放既有 `console.mjs` recent-range 阶段。 |

## 验证覆盖分工

- **研发定向检查**
  - `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/filter-time-quick.test.tsx`：扩展为三档快捷项的 UTC 格式、精确跨度（含跨月/跨年/闰年）、两页可见性、草稿保留未裁剪文本、不查询/不导出、提交按显示或改写值、非法时间恢复、清除筛选恢复原行为。`records-clear-filters.test.tsx`、`usage-clear-filters.test.tsx` 作为相邻行为复验。
  - `make browser-focus`（可先 `make browser-focus-before` 取改前证据）：更新 `tests/browser/focus/records.mjs` 与 `tests/browser/focus/usage.mjs` 的快捷项段落，加入第三按钮的可见/视口内/类型、604800 秒精确差、保留其他草稿、点击不请求、提交按显示时间查询、草稿不进入导出、清除后恢复；保留 1 小时/24 小时既有断言。两页旅程都更新，保证共享选项影响页与旅程一一对应。
- **固定回归已有覆盖（不重复新增）**
  - `make verify-change` 的 `node-react-components` 运行全部组件与构建契约测试；`node-lint` 保持既有范围；基础格式、vet、构建保留。
  - `tests/browser/console.mjs` 的 `recent-range` 阶段已覆盖共享组、1h/24h、手工提交、非法时间恢复、导出隔离与三视口布局；本次不修改该文件，保留其作为完整回归覆盖，新增 7 天的真实页面断言放在两页 focus 旅程。仅在仅改 `QUICK_RANGES` 常量数据且两页 focus 旅程同步更新时，`shared-ui-impact` 会把控制台三视口旅程收敛为这两页各跑 1280/1440/390；否则自动回到完整控制台旅程。
- **独立 QA**：按 AC-1～AC-3 核对上述回执、改前/改后截图与两页在桌面/窄屏可找到并操作 7 天选项；Go、导出后端、计费统计无改动，无需额外 Go 定向用例。

## 失败处理与风险

- 无新增失败路径；非法时间、查询失败、空结果与清除失败语义均沿用现有实现。
- 若 7 天跨度实现偏离“同一时刻向前 168 小时”（如按日历日或本地时区计算），组件跨月/跨年/闰年用例与浏览器差值断言会失败。
- 若在点击时触发查询或直接写入已应用筛选，草稿隔离、导出与清除筛选现有断言会失败。
- 若只更新一个页面的 focus 旅程，共享选项收窄不成立，固定回归保留完整控制台旅程，不会漏验另一页。
