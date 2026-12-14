# 设计方案：租户名称搜索显示匹配数与可见总数（Issue #219）

- Run：`6bb90dec28aa9ea93eb966f166ff5cf3`；节点 design；执行 4
- 需求基线：`requirements.md`（AC-1～AC-3，无未决问题）
- 基线代码：`web/src/features/tenants.tsx`、`web/src/styles/app.css`、`web/tests/tenants.test.tsx`、`tests/browser/focus/tenants.mjs`
- 结论：**设计就绪**。只改租户页的派生计数展示与其局部样式，不改共享组件、接口、权限、数据或架构边界。

## 架构评估与影响范围

- 现有归属不变：`TenantsPage` 位于 `console-features`，持有名称搜索与过滤状态；`DataTable` 与样式属于控制台共享层。本变更复用该归属，不新增模块或依赖。
- `architecture.json` 无需修改；基线执行 `make architecture-check` 为 `conformant`。本次不触碰 Go、持久化、HTTP 契约或共享组件。
- 影响面仅限「租户与成员」页的名称搜索区。成员表、邀请记录表继续使用各自的通用 `DataTable` 搜索，不受影响。
- 不在本页引入新的共享计数组件或通用抽象：当前只有租户页需要该计数，直接在页面内渲染最简且无额外接缝。

## 设计

### 数据与派生

在 `TenantsPage` 现有渲染函数中直接派生计数，复用同一组值：

- `tenants`：本次 `usePageData` 加载、当前账号可见的租户数组；`Y = tenants.length`。
- `visibleTenants = filterTenantsByName(tenants, tenantQuery)`：现有名称过滤结果；`X = visibleTenants.length`。
- 两者来自同一渲染快照，计数与表格行、排序、可见性天然同步；不新增 `useState`、`useEffect`、请求或缓存。
- 保留现有 `tenants.length > 0` 门控：无可见租户时不显示搜索区与计数，沿用 `DataTable` 原空状态；有可见租户时搜索区始终显示计数，包括空关键词、纯空白与无匹配。
- `X` 是过滤后的租户总数，不是 `DataTable` 每 25 行的分组当前页行数；分组、排序和 `key={needle}` 行为保持不变。

### 展示与布局

在现有 `<div className="tenant-search" role="search">` 内、清除按钮之后增加一个非交互文本节点：

```tsx
<span className="tenant-search-count">
  {`匹配 ${visibleTenants.length} / ${tenants.length} 个租户`}
</span>
```

- 文案固定为「匹配 X / Y 个租户」，纯空白或清除后显示「匹配 Y / Y 个租户」。
- 不修改搜索输入框的 `aria-label` / `placeholder`、清除按钮文本与 `disabled={!tenantQuery}` 逻辑，也不修改 `DataTable` 的 `values`、`filtered`、`empty` 与行操作。
- 无障碍：计数是搜索地标内可直接读到的可见文本，不进入 Tab 顺序，不占用输入框或清除按钮的可访问名称。不新增 `role="status"` / `aria-live`，因为外壳 `#content` 已是 `aria-live="polite"`，嵌套实时区域会造成重复播报。
- 样式写在 `web/src/styles/app.css` 的 `.tenant-search` 规则旁：

```css
.tenant-search-count{flex:0 0 auto;white-space:nowrap;color:var(--text-muted);font-size:13px}
```

- 复用 `.tenant-search` 现有 `flex-wrap` 与 `gap:12px`、输入框 `flex:1 1 220px;min-width:0`。桌面宽度下三位元素同排；390px 下计数自然换到下一行，数字完整显示，不挤压输入框、不引入页面横向滚动。颜色使用主题 token，浅色/深色均保持可读。

### 边界与失败处理

| 状态 | 行为 |
| --- | --- |
| 无关键词 | `X = Y`，显示「匹配 Y / Y 个租户」 |
| 纯空白 | 规范化后视为无关键词，`X = Y`，保持原清除按钮行为 |
| 有匹配 | `X` 等于过滤后列表条数，`Y` 等于已加载可见租户数 |
| 无匹配 | 显示「匹配 0 / Y 个租户」，保留原空结果引导与可用的清除搜索 |
| 无可见租户 | 不渲染搜索区与计数，沿用「当前范围暂无数据」 |
| 页面读取失败/加载中 | 继续由现有 `AsyncBody` 处理，计数不独立发请求或报错 |

## 按 AC 的设计落实与验证清单

| AC | 设计落实 | 必须覆盖的行为与反例 | 归属 |
| --- | --- | --- | --- |
| AC-1 | 复用 `visibleTenants.length` 与 `tenants.length` 同步渲染 | 初始 X=Y=已加载可见总数；英文大小写与首尾空白、中文关键词后 X 等于过滤行数且计数随输入更新；不额外请求；保留原顺序与行操作；角色受限列表的 Y 仍只统计服务端可见租户 | 研发定向：`web/tests/tenants.test.tsx`、`tests/browser/focus/tenants.mjs` |
| AC-2 | 在搜索区门控内渲染，空结果与空租户状态各自沿用原逻辑 | 无匹配显示 0/Y 且保留空结果引导与清除按钮；点击清除、清空输入、仅输入空格后恢复 Y/Y；`tenants=[]` 时无搜索区、无计数且显示原空状态；选择、成员表、邀请记录不变 | 研发定向：`web/tests/tenants.test.tsx`（含无可见租户离线夹具）、`tests/browser/focus/tenants.mjs`（清除/空白/空结果） |
| AC-3 | 计数为搜索区内不换行、不收缩的文本，沿用 flex-wrap 与主题 token | 1280 与 390 下计数可见、在视口内、数值与过滤结果一致，无页面横向滚动；选择、成员表、邀请记录、行操作、顺序不变；不产生 API 请求；通用搜索与其他页不受影响 | 研发定向：`tests/browser/focus/tenants.mjs`（两个宽度）；组件测试保留现有隔离断言并加计数断言；固定回归覆盖其余宽度、公共旅程、通用表格、lint 与构建 |

固定回归由自动化回归节点运行 `make verify-change` 并按改动规则选择测试；独立 QA 核对实际覆盖与回执。本变更不新增测试分组或 `tests/change-rules.json` 规则。

## 研发验证入口

1. 定向组件测试：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/tenants.test.tsx`。在现有用例中补充：搜索区与 `role="search"` 内计数初始值、过滤/无匹配/清除/空白/清空后的计数、无可见租户时无计数、角色受限列表的 Y 与 X，以及既有选择/成员/邀请/请求数/顺序断言继续成立。
2. 定向真实服务旅程：先采集改前证据（如 `make browser-focus-before`），再执行 `make browser-focus` 运行 `tests/browser/focus/tenants.mjs` 的 1280 与 390 两个视口。断言计数与过滤行数/DOM 总数一致、空结果 0/Y、清除与纯空白恢复 Y/Y、计数在视口内且无横向滚动，并沿用现有的无额外 API 请求、当前租户/成员/邀请/顺序/行操作断言。
3. 研发在 `implementation.md` 记录每条 AC 对应的新增断言与定向运行结果，交由固定回归和独立 QA 核对。

## 可复用代码与明确不改项

- 复用：`normalizeTenantQuery`、`filterTenantsByName`、`TenantsPage` 内现有 `tenants`/`visibleTenants` 派生、`.tenant-search` 布局与主题 token、`DataTable` 原空结果与分组逻辑。
- 不改：后端接口与可见性、`DataTable`、通用搜索、其他页面、路由、选择与导航、成员/邀请逻辑、错误与加载处理。
- 覆盖缺口说明：无可见租户的浏览器旅程未新增独立服务夹具，由组件测试覆盖；1280/390 的窄屏可读性由租户聚焦旅程覆盖，其余宽度与公共旅程由固定回归承担。
