# 设计方案：调用日志一键清除已应用筛选（Issue #208）

- Run：`82988028ea73f34ff042d1b6493d43b4`；节点 design；执行 4
- 需求基线：`docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/requirements.md`（AC-1～AC-3）
- 结论：**设计就绪，交研发实现**。属于既有边界内的局部前端增量，不需要修改 `architecture.json`、后端接口或持久化。

## 1. 架构与边界评估

- 涉及模块：`console-features`（`web/src/features/records.tsx`）与 `console-shared`（`web/src/shared/ui.tsx`）。`console-features` 可依赖 `console-shared`，现有 `architecture.json` 已覆盖，无新增模块、接口、权限或数据归属。
- 无新增状态源：清除筛选复用现有 `scopeReducer` 的 `filtersSet`（`web/src/app/scope.ts:130`），它同时写入 `filters` 并把 `pageNumber` 重置为 1；租户、页面、revision 等字段保持不变。
- 无新增依赖、无新上下文方法、无后端/API/导出契约变化。`App.tsx` 的 `pageKey` 已包含 `JSON.stringify(filters)`，筛选变化会重挂载 `RecordsPage`，表单本地状态、`usePageData` 错误与旧数据随之重置。**不要改动这一重挂载机制，也不要另建一份筛选状态副本。**

## 2. 研发实现清单（按编号引用 AC）

### 2.1 共享筛选表单增加纯展示插槽（支撑 AC-3.4）

文件：`web/src/shared/ui.tsx` — `FilterForm`

- 新增可选 `children?: ReactNode`，渲染在提交按钮「筛选」之后、`<form className="filters">` 内部。
- `FilterForm` 不读取、不管理“已应用条件”，不放按钮文案或清除逻辑；用量分析页仍以 `<FilterForm />` 调用，DOM 与行为完全不变（无新增节点）。
- 不改变现有字段、回显、`trim` 提交语义与 `console.setFilters` 调用。
- 清除按钮不由表单提交触发（使用 `type="button"`），避免在 `onSubmit` 中混入清除分支。

### 2.2 调用日志页提供「清除筛选」（支撑 AC-1、AC-2、AC-3.1～3.3）

文件：`web/src/features/records.tsx` — `RecordsPage`

- 复用现有筛选状态 `c.filters`，判定：
  `Object.values(c.filters).some(value => (value ?? '').trim() !== '')`（与 `RecordsTable` 的 `active` 判定及需求“已应用条件”定义一致）。可抽成文件内小函数，供按钮与空结果文案共用，避免两处规则漂移。
- 仅当判定为真时，向 `FilterForm` 传入一个 `type="button"` 的「清除筛选」按钮：
  - 点击执行 `c.setFilters({})`。不新增 action；`filtersSet` 把 `pageNumber` 归 1。
  - 判定为假时不渲染该按钮（采用隐藏方案，满足 AC-1.3/AC-3.3“不提供可点击的清除操作”）。
- 位置在 `FilterForm` 内部的 `.filters` 弹性容器（已有 `flex-wrap: wrap`），无需修改 `web/src/styles/**`；不要给按钮设置固定宽度。
- 导出「导出筛选」已由 `c.filters` 构造 URL（`records.tsx:10`），清空后自动不带旧条件，无需改动。
- 结果区保持现状：`FilterForm` 位于 `AsyncBody` 之外（`records.tsx:19-27` 注释），因此非法时间 400 报错时表单与清除按钮仍在结果区错误之外可见可点；点击清除后 `filters` 变化触发 `pageKey` 重挂载，`usePageData` 以空筛选重新请求，旧错误随旧实例销毁，不再显示；若此次无筛选读取自身失败，则按新的 `AsyncBody` 错误如实展示并可重试。
- 表单显示值清空由重挂载保证：`FilterForm` 的 `values` 初始化为 `{ ...console.filters }`，清除后 `filters` 变为 `{}` 且 key 变化，新实例输入框全为空。程序化入口（Key「历史」、日志详情「查看日志」、语音日志链接）写入的 `c.filters` 同样参与判定，并在挂载时回显到表单，因此清除同样生效。
- 不改变：手动筛选提交、分页、详情入口、`管理审计`、导出、租户切换/登出/路由切换语义。

### 2.3 关键反例与实现约束

| 场景 | 期望 | 实现要点 |
| --- | --- | --- |
| 未提交的表单输入 | 不算已应用条件，不出现按钮 | 只读 `c.filters`，不读 `FilterForm` 本地 `values` |
| 提交空表单或仅空白 | 不算已应用条件，不出现按钮 | 判定前 `trim()`；沿用提交时的 `trim` |
| 筛选产生零结果（含 Request ID 未命中） | 按钮可见可点；清除后无筛选结果替代零结果文案 | 按钮在 `AsyncBody` 外，不依赖 `report` |
| 非法时间 400 报错 | 按钮仍可点；清除后旧错误消失、以空筛选重读；导出不带旧条件 | 依赖 `filtersSet` + `pageKey` 重挂载；不要在按钮回调里只改本地表单 state |
| 清除后无筛选读取失败 | 显示新的读取失败与重试，不恢复旧条件错误 | 重挂载后的 `usePageData` 新错误 |
| 清除前在第 2 页及以后 | 回到第 1 页 | `filtersSet` 已重置 `pageNumber: 1` |
| 清除过程中当前租户与页面 | 不变、不跳转 | 只调用 `c.setFilters({})`，不调用 `navigate`/`selectTenant` |
| 程序化带入 `key` / `request_id` | 按钮存在，清除后输入框与查询都清空 | 判定与回显均基于 `c.filters` |
| 用量分析页 | 无「清除筛选」，原筛选/查询/报错恢复不变 | `FilterForm` 插槽可选，用量页不传 |

## 3. 验证入口与测试映射

正式回归由自动化回归节点执行 `make verify-change`；研发在 `implementation.md` 记录每条 AC 的测试名与运行证据。改动 `web/src/shared/ui.tsx` 会选中 `node-react-components` 与三视口 `browser-console-quick`（1280/1440/390），改动 `web/src/features/records.tsx` 会选中 `node-lint`、`node-react-components`、`browser-console-one-width`（390）。

| AC | 覆盖位置 | 断言要点 |
| --- | --- | --- |
| AC-1.1/1.2/1.3 | 新增离线用例 `web/tests/records-clear-filters.test.tsx`（沿用 `records-request-id.test.tsx` 的真实 App + 桩 HTTP 方式） | 初始/未提交输入/空白提交无按钮；多字段筛选后出现按钮；点击后所有输入框为空、最新 `workspace/requests` 请求无任何筛选参数且 `page=1`、`#page-title` 仍为调用日志、URL 仍为当前租户；随后导出 URL 不含旧参数；第 2 页清除回第 1 页；Key「历史」程序化筛选可清除 |
| AC-2.1 | 同上 | Request ID 未命中与通用筛选零结果下按钮可见；清除后旧零结果文案消失并展示无筛选行 |
| AC-2.2/2.3 | 同上；保留并运行 `web/tests/records-request-id.test.tsx` 的非法时间用例 | `from` 非法返回 400 时按钮在错误外可点；清除后以空筛选重新请求、`读取失败：时间筛选无效` 消失、字段清空、导出无旧参数；仅空白/空表单无按钮；清除后无筛选读取 503 时显示新错误而非旧错误 |
| AC-3.1 | 真实 Go 浏览器旅程 `tests/browser/console.mjs` 的 records 阶段（每个视口都跑，默认覆盖 1280/1440/390） | 存在已应用条件时「清除筛选」可见、可点击、不要求横向滚动；`document.documentElement.scrollWidth <= innerWidth`；分别在非法时间报错与零结果状态清除，确认请求参数为空且 `page=1`、当前租户保持、旧错误/空结果文案消失、无筛选行恢复；保留现有 Request ID、padding、操作类型与详情断言不弱化 |
| AC-3.2/3.3 | 现有 `web/tests/records-request-id.test.tsx`、`records-navigation.test.tsx`、`records-operation-type.test.tsx` 全部保持通过；新用例补未应用输入断言 | 手动筛选、分页、导出、详情、租户切换/登出/路由语义不变 |
| AC-3.4 | 现有 `web/tests/usage-summary.test.tsx` 保持通过；新用例或该文件补一条断言 | 用量分析页不渲染「清除筛选」，筛选提交、查询与非法时间恢复不变 |

本地定向运行（不替代正式回归）：

- `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/records-clear-filters.test.tsx web/tests/records-request-id.test.tsx web/tests/records-navigation.test.tsx web/tests/usage-summary.test.tsx`
- 真实服务浏览器旅程：`go run ./tests/browser -quick`（或针对 390 的 `-quick -console-width=390`）。
