# 设计方案：刷新按钮悬停反馈（Issue #121）

来源：docs/workflow/runs/bb29d3bf2b07c3f692001e74181226ff/requirements.md
测试范围：快速
变更性质：CSS-only 局部改动，不涉及接口、权限、数据或架构边界。

## 改动位置

唯一改动文件：`internal/relay/web/workspace.css`。

在现有 `#logout` 规则附近追加一条 ID 专属规则：

```css
#refresh:hover{background:#e7efff}
```

## 关键行为

- `#refresh:hover` 的 ID 选择器特异性（1,1,0）高于全局 `button:hover`（0,1,1），无论规则顺序均稳定生效，且只命中 `#refresh` 一个按钮；其他按钮（含 `.primary:hover{background:#345b9e}`、`#logout:hover{background:#ffe4e6}`、导航及表格内按钮）配色完全不变。
- 悬停背景由 CSS `:hover` 自动管理：指针进入显示 `#e7efff`，移开即恢复常态背景（当前常态为 `white`），无需 JS。
- 键盘焦点描边不变：全局 `:focus-visible{outline:3px solid #8caeee;outline-offset:3px}` 未被覆盖，hover 只改背景不碰 outline。
- 1440px 桌面与 390px 窄屏共用同一规则；本改动不含媒体查询，悬停反馈面向具备鼠标输入的用户，窄屏模拟器带鼠标时同样可见。
- 行为不变：`internal/relay/web/workspace.js:281` 的刷新处理器（重新同步租户并重新读取当前页数据、失败仅提示不跳页）一行不改；HTML 中按钮文字与位置不变。
- 失败处理：纯样式改动无运行期失败路径；若选择器误写（如拼错 ID 或误用 `button:hover` 全局覆盖）会直接被验收条件 1/3 的浏览器断言发现。

## 验收条件（引用 requirements.md，未作变更）

1. 1440px 桌面与 390px 窄屏的工作台中，刷新按钮悬停背景为 `#e7efff`，指针移开后恢复常态背景，键盘焦点描边仍清晰。
2. 点击刷新按钮仍触发已有刷新（重新读取当前页面数据），且不跳离当前页面。
3. 相邻操作按钮与退出按钮的配色和交互维持原样。
4. 用真实浏览器针对上述行为补验或复用已有断言，证据交独立 QA。
5. 研发完成相关局部检查，自动化回归执行所选的快速套件；保留标准审查、独立 QA 及正式 PR 流程。

## 设计引入的验证风险（实现级追踪交研发）

- 断言值换算：`#e7efff` 的 computed `background-color` 为 `rgb(231, 239, 255)`；常态恢复断言应为 `rgb(255, 255, 255)`（按钮默认 `background:white`）。
- 悬停必须真实触发：用 `page.hover()`（或等价真实鼠标移动）触发，再移开（hover 页面空白处或另一元素）验证还原；不要依赖强制 `:hover` 伪类状态。
- 断言须同时覆盖 1440px 与 390px 两种视口；390px 下刷新按钮位于底部 footer，断言前先确保其可见。
- 相邻按钮回归：断言 `#logout:hover` computed 背景仍为 `rgb(255, 228, 230)`（`#ffe4e6`），防止规则误伤。
- 焦点描边回归：对 `#refresh` 触发键盘焦点（Tab 或 `focus()`），断言 `:focus-visible` outline 仍渲染（computed outline 非 `none`/非 0 宽度）。
- 复用入口：`tests/browser/journeys.mjs:171` 已有「刷新当前事实」按钮定位 helper（`button(page,'刷新当前事实')`）与 `refresh()` helper，可在其基础上补充悬停断言，或新建轻量旅程；由研发按快速套件结构选择，加入所选快速回归。
- 点击不跳页复验：点击后断言 URL 不变且刷新请求已发出（可复用现有 refresh 等待逻辑）。

## 架构影响

architecture.json 无需更新：改动全部落在 `internal/relay/web/**`（console 模块）内部，不新增依赖、不跨越模块边界，`make architecture-check` 行为不变。
