# 设计方案：窄屏工作台菜单按钮提示侧栏已展开（Issue #127）

来源：docs/workflow/runs/8ead5e3a5417451c06635ff167c2cce8/requirements.md
测试范围：快速
变更性质：CSS-only 局部改动，不涉及接口、权限、数据或架构边界。

## 改动位置

唯一改动文件：`internal/relay/web/workspace.css`（单行压缩格式，改动为在现有媒体查询内追加一条规则）。

在现有 `@media(max-width:600px){…#nav-toggle{display:block}…}` 块内、紧跟 `#nav-toggle{display:block}` 之后追加：

```css
#nav-toggle[aria-expanded=true]{background:#eaf0fb}
```

`workspace.html` 与 `workspace.js` 零改动。

## 关键行为

- 状态来源零新增：按钮的 `aria-expanded` 已由现有代码维护——`workspace.js:283` 点击切换侧栏 `.open` 并同步写 `aria-expanded`，`workspace.js:276` `navigate()` 复位为 `false`。属性选择器 `[aria-expanded=true]` 跟随同一状态源，无需 JS 钩子，收起→展开→收起全程外观与状态天然一致，点导航项后由 `navigate()` 复位、按钮自动恢复收起外观。
- 颜色取值 `#eaf0fb`（rgb(234, 240, 251)）：既有色板内的当前页背景浅蓝，与全局按钮悬停 `#edf3fc` 有明确区分（展开态不会被误认为悬停残留）；按钮文字沿用现有 `#334766`（rgb(51, 71, 102)），对 `#eaf0fb` 对比度约 8:1，文字清晰可读；全局焦点描边 `:focus-visible{outline:3px solid #8caeee;outline-offset:3px}` 未被覆盖，`#8caeee` 深于背景且 3px 实线，焦点依然清晰。
- 展开态在悬停下保持稳定：`#nav-toggle[aria-expanded=true]` 特异性（1,1,0）高于全局 `button:hover`（0,1,1），悬停不会把展开态刷回 `#edf3fc`，三态（收起白底 / 展开浅蓝 / 悬停仅作用于收起态）语义清楚。
- 视口隔离：规则放在 `@media(max-width:600px)` 块内，桌面 1280px/1440px 下 `#nav-toggle` 仍为 `display:none` 且该规则不命中媒体条件；主导航与 #124 竖线标记（`nav button[aria-current=page]::before`）不受影响。
- 失败处理：纯样式改动无运行期失败路径；选择器误写（如误用 `[aria-expanded]` 不带值，或误放媒体查询外影响桌面）会被验收条件 1/4 的浏览器断言直接发现。

## 验收条件（引用 requirements.md，未作变更）

1. 390px 窄屏下，点「菜单」展开侧栏后按钮呈清楚可辨的浅蓝色背景；再次点击收起后恢复现有白色背景外观；第三次操作结果一致（收起→展开→收起全过程外观与 `aria-expanded` 状态一致）。
2. 展开状态下按钮文字仍清晰可读，键盘焦点描边依然清晰可见。
3. 展开侧栏后点击任一导航项，侧栏关闭且按钮恢复收起外观（沿用现有 `navigate()` 复位行为）。
4. 1280px 和 1440px 桌面下，「菜单」按钮依然隐藏，主导航与既有当前页样式（含 #124 竖线标记）不变。
5. 用真实浏览器（含 390px 窄屏）针对上述行为补验或更新已有断言，证据交独立 QA；研发完成相关局部检查，自动化回归执行所选的快速套件，保留标准审查、独立 QA 及正式 PR 流程。

## 设计引入的验证风险（实现级追踪交研发）

- 断言更新点：`tests/browser/console.mjs:147` 现有断言（`#nav-toggle` 白底 `rgb(255, 255, 255)`、文字 `rgb(51, 71, 102)`）描述的是收起态，保留作为收起断言；在其后仅 390px 下补展开两态断言：点「菜单」后断言 `background` 为 `rgb(234, 240, 251)`（`#eaf0fb`）且 `aria-expanded==='true'`；再点一次断言回到 `rgb(255, 255, 255)` 且 `aria-expanded==='false'`，覆盖收起→展开→收起一致性。注意 390px 下该旅程登录后侧栏处于收起状态，展开/收起断言须在调用 `pressNav` 之前完成，避免与侧栏已开的后续旅程冲突。
- 焦点断言：展开态下用 `element.focus()` 触发焦点（沿用现有测试写法），断言 `matches(':focus-visible')` 为真且 outline 为 `solid`，背景仍为 `rgb(234, 240, 251)`，随后 `blur()`。
- 点导航复位断言：展开侧栏后点任一导航项，断言按钮背景恢复白底、`aria-expanded==='false'`（由 `navigate()` 复位路径覆盖，对应验收条件 3）。
- 桌面断言：1280px 与 1440px 下断言 `#nav-toggle` `getComputedStyle().display` 为 `none`，且展开浅蓝规则在桌面不可见（按钮隐藏即不渲染），确认验收条件 4 无回归。
- 编辑注意：`workspace.css` 为单行压缩文件，在 `@media(max-width:600px)` 块内追加规则时保持压缩风格，不重排无关规则，避免无关 diff 干扰审查。

## 架构影响

architecture.json 无需更新：改动全部落在 `internal/relay/web/**`（relay 模块的 web 资源）内部，不新增依赖、不跨越模块边界，`make architecture-check` 行为不变。
