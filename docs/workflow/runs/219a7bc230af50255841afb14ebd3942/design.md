# 设计方案：用量分析与调用日志快捷填写最近时间范围（Issue #213）

- Run：`219a7bc230af50255841afb14ebd3942`；节点 design；执行 19（重跑，沿用执行 4 的设计基线并补充主干整合方案）
- 来源：Issue #213、`docs/workflow/runs/219a7bc230af50255841afb14ebd3942/requirements.md`、上游交接（执行 18）
- 结论：**设计就绪，可交研发**。功能实现已在分支 `51dfb9d`；本次重跑只需完成与主干 `485efbd`（#216 租户名称搜索）的整合：解决 `web/src/styles/app.css` 文末样式追加冲突、保留两侧规则，并在整合后重跑受影响页面与租户页验证。改动仍限定在 `console-shared` 的 `FilterForm` 本地草稿交互；不新增接口、状态、依赖或模块边界。

## 1. 架构评估与选定做法

- `web/src/shared/ui.tsx` 属于 `console-shared`，已经同时被 `web/src/features/usage.tsx` 与 `web/src/features/records.tsx` 使用；`architecture.json` 中两页只依赖 `console-shared` / `console-request-read`，本次不需要新增导入或修改边界。
- 快捷项只操作 `FilterForm` 已有的本地 `values` 草稿，不写入 `console.filters`，因此不触碰 `scope.ts`、查询接口、导出地址、权限或后端时间解析（`internal/relay/console_reports.go` 已按 RFC3339Nano 校验 `from`/`to`）。
- 时间计算与格式只实现一份，放在共享 `FilterForm` 内；两页复用同一组件即保证行为一致。不新增全局状态或持久化上次选择。

### 时间与格式规则

- 每次点击只读取一次当前时刻（如 `const end = new Date()`），从同一时刻按固定毫秒数计算起点：1 小时为 `3600 * 1000` ms，24 小时为 `24 * 3600 * 1000` ms。24 小时表示严格经过 24 小时，不是本地日历日，因此不受夏令时影响。
- 起止值都格式化为 `YYYY-MM-DDTHH:mm:ssZ`（UTC、秒级、无本地偏移），与现有筛选输入、示例和后端 RFC3339Nano 接受格式一致。可直接对两个 `Date` 使用同一格式函数（例如 `date.toISOString().slice(0, 19) + 'Z'`），不要用本地 `getHours`/`toLocaleString` 拼日期。
- 两个时刻由同一次取时和整小时减法得到，再按相同精度格式化，字符串解析后严格相差 3600 秒或 86400 秒；跨 UTC 午夜、月末、年末由 `Date`/ISO 处理，无需手写进位。秒以下截断使终点不晚于点击时刻，且两值保留相同亚秒余数，差值仍精确。

### 表单与状态边界

- 在 `FilterForm` 的 `to` 输入之后、`筛选` 按钮之前加入快捷操作区（`role="group"`、`aria-label="最近时间范围"`），两个原生按钮文字为「最近 1 小时」「最近 24 小时」，都必须 `type="button"`，避免触发提交。
- 点击处理只调用函数式草稿更新：`setValues(prev => ({ ...prev, from, to }))`。只覆盖 `from`、`to`；`model`、`key`、`state`、`request_id` 的原值（包括未裁剪空白）保持不变。函数式更新避免连续点击或与手动输入同一轮更新时使用旧值。
- 不调用 `console.setFilters`，不触发 `usePageData` 重新读取，不调用导出。用户点击「筛选」时仍走现有 `onSubmit`：裁剪所有值首尾空白后交给 `console.setFilters`；导出仍读取 `c.filters`，因此未提交的快捷草稿不会进入导出。
- 快捷操作区使用可换行的 flex 容器（如 `.filter-quick{display:flex;flex-wrap:wrap;gap:8px}`），按钮不设固定宽度；外层 `.filters` 已有 `flex-wrap:wrap`，390px 下随表单换行且不产生横向滚动。

## 2. 按 AC 编号的实现清单

| AC | 实现与核对点 | 关键反例 |
| --- | --- | --- |
| AC-1.1 | 在 `web/src/shared/ui.tsx` 的 `FilterForm` 内渲染两个 `type="button"` 快捷按钮；`usage.tsx`、`records.tsx` 不各自复制按钮或时间逻辑。 | 不要把按钮放在 `AsyncBody` 内；结果读取失败时表单仍须可操作。 |
| AC-1.2 | 每次点击捕获一个 `new Date()`，减去 1h/24h，两个值用同一 UTC 秒级格式写入 `from`/`to`。 | 不要分别两次取 `new Date()`；不要用本地日期加减或带本地时区的字符串；检查 00:30 跨午夜、3/1 跨 2 月末、1/1 跨年末及闰年。 |
| AC-1.3 | 草稿更新基于函数式 `prev` 展开，只替换 `from`/`to`。 | 不得先裁剪其他字段或从 `console.filters` 重建草稿，否则会丢失未提交的模型/Key/状态/Request ID 与空白。 |
| AC-2.1 | 快捷处理器只调用 `setValues`；保持结果区、页码、`c.filters` 和 `#208` 清除按钮的已有判断不变。 | 快捷填充后不得出现「清除筛选」（它只指向已应用筛选），不得产生列表或导出请求。 |
| AC-2.2 | 继续复用现有 `onSubmit` 的裁剪与 `console.setFilters`；非法时间仍由现有请求返回 400 并在结果区报错。 | 快捷按钮若缺少 `type="button"` 会意外提交；提交时应使用实际输入而非快捷计算值。 |
| AC-2.3 | 不改 `usage.tsx` / `records.tsx` 的 `exportData` 调用；保持导出读取 `c.filters`。 | 不要为「预览时间范围」把草稿合并进导出参数；提交前导出旧范围，提交后导出新范围。 |
| AC-3.1 | 每次点击重新取当前时刻并整组覆盖 `from`/`to`，不缓存上次范围、不因已有草稿或结果而跳过。 | 连续点击或在手工改写后点击都必须覆盖；不要用 `useMemo` 固化首次时间。 |
| AC-3.2 | 快捷区与现有 `.filters` 同为可换行布局，无固定宽度或 `nowrap`；在 `web/src/styles/app.css` 仅补必要的 flex-wrap 间距规则。 | 390px 下不要把两个按钮放进不可换行且固定宽的行，也不要引入页面级横向滚动。 |
| AC-3.3 | 不改 `records.tsx` 的 `appliedFilters(c.filters)` 与清除按钮；`setFilters({})` 经现有 `pageKey` 重挂载表单并清空草稿。快捷填充填入合法时间后再次提交即可从非法时间错误恢复。 | 不能用表单局部 `values` 推导清除按钮或导出范围；快捷草稿不算已应用条件，手动改回合法值或再点快捷项都要能重新提交。 |
| AC-3.4 | 复用现有页面重挂载、租户/登出清空筛选、提交回第 1 页和空白视为未填的逻辑，不做额外状态迁移。 | 不要把本次草稿提升到 scope 或 URL，否则会改变切页保留、租户切换清空及 #208 的已应用语义。 |

## 3. 影响、失败处理与评审要点

- 影响文件：`web/src/shared/ui.tsx`（核心）、`web/src/styles/app.css`（如需快捷区布局）、`web/tests/` 组件测试、`tests/browser/console.mjs`（真实服务旅程）。不修改 Go、API、schema、导出地址或 `architecture.json`。
- 现有复用入口：`FilterForm` 提交裁剪与 `console.setFilters`（`web/src/shared/ui.tsx:335`）；`appliedFilters` 与清除筛选（`web/src/features/records.tsx:10,31`）；`pageKey` 随 filters 重挂载（`web/src/app/App.tsx:422`）；两页导出与查询读取 `c.filters`（`usage.tsx:141`、`records.tsx:17`）；后端时间校验（`internal/relay/console_reports.go:68`）。
- 失败路径：快捷计算为纯本地时间运算，没有新的网络或存储失败。非法时间仍走既有 400 提示、表单可编辑与重新提交恢复；没有额外通知、重试或自动查询。
- 评审重点：确认草稿与已应用筛选的边界没有被破坏；确认两页只通过共享组件获得同一 UTC 格式与精确差值；确认 `#208` 清除与导出行为无回归。

## 4. 验证映射与已有入口

### 组件测试（`web/tests/`，加入 `node-react-components`）

新建聚焦用例或扩展现有用例（参考 `web/tests/records-clear-filters.test.tsx`、`web/tests/usage-summary.test.tsx` 的 `renderApp` 与 fetch 拦截方式），仅伪造 `Date`（避免伪造 `waitFor` 依赖的定时器），并覆盖：

- AC-1.1～AC-1.3：两页均显示按钮；受控时刻下 1h/24h 的 UTC 字符串、精确差值、跨午夜/月末/年末；其他草稿字段（含空白）不变。
- AC-2.1～AC-2.3：点击前后请求数、结果与页码不变；未提交导出使用旧 `c.filters`，提交后导出使用裁剪后的新时间；手工改写后提交以实际输入为准。
- AC-3.1、AC-3.3：推进受控时钟后重复点击覆盖旧值；非法时间提交报错后快捷填充并提交恢复；`#208` 清除按钮只在已应用筛选时出现，快捷草稿不会让其出现，清除后表单与筛选均复位。
- AC-3.4：沿用已有 `records-clear-filters`、`usage-summary`、`records-export`、`records-navigation`、`app-scope` 用例回归页码、空白、租户/登出和切页语义。

本地定向运行可用 `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/<file>`；正式回归仍由 `make verify-change` 执行。

### 真实服务浏览器旅程（`tests/browser/console.mjs`，三视口）

在现有控制台旅程中增加一个聚焦 stage，对用量分析页和调用日志页分别验证：

- AC-1.1、AC-1.2、AC-3.2：1280/1440/390px 下按钮可见、可点击、位于视口内；点击后起止输入框为 UTC 秒级格式且解析差值精确为 3600/86400 秒，终点落在点击时的实际时间附近；页面 `scrollWidth <= innerWidth`。
- AC-2.1、AC-2.2、AC-3.3：监听 `/admin/api/usage` 与 `/admin/api/workspace/requests`，点击快捷项不新增请求；记录页在有/无已应用条件时核对清除按钮可见性；制造 `not-a-time` 报错后表单仍可编辑，点击快捷项并提交可恢复。
- 旅程应使用真实 Go 服务与受控测试数据，不依赖真实供应商；宽度覆盖沿用 `console.mjs` 的 1280/1440/390 三视口。

### 选测与正式回归

- `web/src/shared/ui.tsx` 命中 `react-shared` 规则，自动执行 `node-react-components` 与三视口 `browser-console-quick`；若改 `app.css` 会额外命中 390px 控制台规则；`web/tests/**` 与 `tests/browser/*.mjs` 也已归入现有组，无需新增 `tests/change-rules.json` 规则。
- 研发在 `implementation.md` 按 AC-1～AC-3 记录新增用例与运行证据；最终由回归节点运行项目配置的 `make verify-change`，独立 QA 按 AC 核对。

## 5. 未决问题（执行 4）

无。需求边界、时间格式、状态边界和验证入口均已明确，可进入研发实现。

## 6. 重跑补充：整合主干 `485efbd` 的合并方案（执行 19）

当前工作区处于合并 `485efbd` 的未完成状态，唯一未合并路径为 `web/src/styles/app.css`（`git diff --check` 报第 12/15/17 行冲突标记）。两侧差异仅在文件末尾的 CSS 追加，`.filter-quick` 与 `.tenant-search` 为互不相关的独立选择器，无属性覆盖或级联顺序依赖。

### 6.1 冲突解决（必须保留两侧）

- 合并结果保留一份共有的 `#speech-form,[data-speech-design-form]…` 规则行，在其后依次保留本分支新增的 `.filter-quick{display:flex;flex-wrap:wrap;gap:8px}` 与主干新增的 `.tenant-search{display:flex;flex-wrap:wrap;gap:12px;align-items:center;margin-bottom:16px}` 和 `.tenant-search input{flex:1 1 220px;min-width:0}`。不得使用 `--ours` / `--theirs` 整文件覆盖而丢掉任一侧规则。
- 解决后清除所有冲突标记，`git diff --check` 通过，并以 `git add web/src/styles/app.css` 标记冲突已解决、完成本地合并状态（推送与 PR 由平台处理）。
- 对账方法：`git diff 485efbd -- web/src/styles/app.css` 只应显示新增 `.filter-quick` 一行；`git diff 51dfb9d -- web/src/styles/app.css` 只应显示新增 `.tenant-search` 两段规则（与主干原样一致）。这同时证明冲突解决没有丢失 #216 的租户搜索样式或本分支的快捷区样式。
- 除该冲突外不得改动 #216 带入的 `web/src/features/tenants.tsx`、`web/tests/tenants.test.tsx`、`tests/browser/focus/tenants.mjs`、视口/焦点工具文件，也不得回退 `51dfb9d` 的功能实现。

### 6.2 390px 布局确认（不新增样式改动）

- 快捷项位于现有 `<form className="filters">`（已有 `display:flex;flex-wrap:wrap;gap:12px`）内，`.filter-quick` 自身 `flex-wrap:wrap`、无固定宽度/`nowrap`，按钮沿用全局 `min-height:36px;padding:7px 12px`，390px 下内容宽约 358px（`main` 左右 16px），两个按钮按需换行或并排，不会撑出页面横向滚动。
- `.tenant-search` 是租户页独立容器（`role="search"`），`input{flex:1 1 220px;min-width:0}` 允许收缩换行；它只在「租户与成员」页出现，不与 `.filters`/`.filter-quick` 同页嵌套，两条规则互不影响。
- 不新增或修改 CSS 规则；现有浏览器旅程已断言两页 `document.documentElement.scrollWidth <= innerWidth` 且按钮 boundingBox 在视口内（`tests/browser/focus/usage.mjs:40-43`、`tests/browser/focus/records.mjs:111-114`、`tests/browser/console.mjs:2395,2456`），租户页已有同类断言（`tests/browser/focus/tenants.mjs:107,125`）。

### 6.3 整合后的验证范围

合入主干后验证基线变为 `485efbd`。受影响与需回归的入口如下（正式回归仍由自动化回归节点执行 `make verify-change`）：

| 范围 | 入口 | 核对 AC/回归点 |
| --- | --- | --- |
| 组件（快捷项） | `web/tests/filter-time-quick.test.tsx`；并跑 `web/tests/records-clear-filters.test.tsx`、`web/tests/usage-summary.test.tsx` | AC-1～AC-3、#208 清除筛选兼容 |
| 组件（租户搜索） | `web/tests/tenants.test.tsx` | #216 搜索/清除/空结果、筛选顺序不受影响 |
| 用量分析 / 调用日志 1280/390 真实服务旅程 | `go run ./tests/browser -focus tests/browser/focus/usage.mjs tests/browser/focus/records.mjs`（或 `make browser-focus`） | AC-1～AC-3、快捷区可见可点且 390px 无横向滚动、UTC 格式与精确差值、只填草稿不查询 |
| 租户页 1280/390 真实服务旅程 | `go run ./tests/browser -focus tests/browser/focus/tenants.mjs` | #216 租户名称搜索、清除、空结果与 390px 无横向滚动；因 `tenants.mjs` 相对新基线 `485efbd` 未改动，自动选测可能不包含它，需显式运行 |
| 共享控制台三视口回归 | `make verify-change` 中的 `node-react-components`、`browser-console-quick`（含 `recent-range-${width}` stage 与 `console-real-go-ui`） | AC-1～AC-3 及全站现存旅程 |

- 合入后 `git diff 485efbd` 的变更面应为：功能实现文件（`web/src/shared/ui.tsx`、`web/src/styles/app.css` 中的 `.filter-quick`、测试/旅程及文档），不包含主干已有文件的无意改动。
- 研发在 `implementation.md` 记录冲突解决对账命令结果与整合后定向运行证据（组件 + 上述三段 focus 旅程），并注明正式回归由门禁 `make verify-change` 执行；`architecture.json` 无需变更。

### 6.4 未决问题

无。
