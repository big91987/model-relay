# 设计方案：让工作台的关闭详情按钮悬停反馈更清晰（Issue #130）

来源需求：docs/workflow/runs/e505f1e351385095f1f9cebb5720cafd/requirements.md
测试范围：快速
变更量级：局部单点样式改动（与 #124、#127 同量级），不触碰接口、权限、数据或架构边界。

## 改动位置

仅一处：`internal/relay/web/workspace.css` 末尾的按钮定制区（现有第 7–9 行 `#logout` / `#logout:hover` / `#refresh:hover` 之后）新增一条 id 作用域规则：

```css
#detail-close:hover{background:#e7efff}
```

不改 `internal/relay/web/workspace.html`、`internal/relay/web/workspace.js` 及任何 Go 代码。

## 关键行为

- 悬停取值 `#e7efff`（rgb(231, 239, 255)）：沿用既有浅蓝色板中与 `#refresh:hover` 相同的定制悬停色，是色板内（`#eaf0fb` / `#edf3fc` / `#e7efff` / `#eef3fc`）与默认白底对比最强的一档，相对全局弱反馈 `button:hover{#edf3fc}` 有可感知区分，满足「清楚可辨」；与按钮文字 `#334766`、焦点描边 `#8caeee` 同时可辨，不遮盖 `:focus-visible` 提示。
- 鼠标移出后浏览器自动回到未悬停样式（白底），无额外规则。
- 规则按 id 作用域，优先级高于全局 `button:hover` 且只命中 `#detail-close`，不影响全局悬停、`#logout:hover`、`#refresh:hover` 及其他按钮。
- 键盘焦点描边（全局 `:focus-visible{outline:3px solid #8caeee;outline-offset:3px}`）、点击/Enter 经 `closeModal` 关闭抽屉的逻辑（`workspace.js` 第 93–94 行）、Esc/遮罩关闭途径均不改动。
- 抽屉宽度 `min(660px,100vw)` 与按钮布局不变，390px 窄屏不引入新尺寸，无新增横向滚动风险。

## 失败处理

纯 CSS 增量规则，无运行时失败路径；规则无效时仅退化为现有全局悬停反馈，不破坏关闭功能。

## 验收对照（引用原验收条件）与验证安排

1. 「鼠标移入底色变为清楚可辨的浅蓝、移出恢复」——由 `#detail-close:hover` 规则承担；研发在 `tests/browser/console.mjs` 的 `console-real-go-ui` 旅程中，于已打开详情抽屉的阶段复用 logout/refresh 的 hover→`mouse.move(0,0)`→焦点断言模式，补「关闭详情」悬停两态断言（悬停 `rgb(231, 239, 255)`、移出恢复白底）。
2. 「其他按钮样式不变」——研发在 `tests/browser/workspace.test.mjs` 按既有模式断言：新规则存在且 `#detail-close` 选择器只出现一次、`button:hover{#edf3fc}` 与 `:focus-visible` 规则保持原样。
3. 「焦点描边清晰」——CSS 未触碰焦点规则；旅程断言保留焦点检查。
4. 「点击/Enter 仍按原方式关闭」——JS 零改动；旅程已有关闭详情步骤继续作为回归。
5. 「390px 可见、可关闭、无新增横向滚动」——无布局改动；旅程窄屏阶段复验。
6. 「快速回归」——由固定测试阶段执行 `make verify-quick`（含 `node --test tests/browser/workspace.test.mjs`、Go 构建与真实浏览器旅程）；失败时走已合入的宿主机 browser_recheck 返工入口。

## 设计引入的验证风险（交研发实现级追踪）

- console.mjs 断言需先打开详情抽屉再 hover，注意旅程中抽屉关闭后 `#detail-close` 不可交互，断言必须插在抽屉打开阶段内。
- 390px 与桌面宽度都应覆盖悬停两态断言，沿用旅程按 width 分段的现有结构。

## 架构检查

`architecture.json` 已核对：`internal/relay/web/**` 属既有 console 模块，本次为模块内单文件样式增量，不涉及包边界变化，无需更新 architecture.json，无需架构评审升级。
