# 设计方案：模型列表「已收藏」按钮悬停反馈（Issue #136）

来源需求：docs/workflow/runs/46ce1a3a50da9555eecb1096926bc097/requirements.md
性质：局部视觉修复，纯 CSS 选择器层改动；无后端、API、持久化、权限或架构边界变化。

## 根因（CSS 优先级，已核实）

`internal/relay/web/workspace.css` 中：

- 通用悬停规则 `button:hover{background:#edf3fc}` 的优先级为 0-1-1（元素 + 伪类）。
- 已收藏静态规则 `.favorite-toggle[aria-pressed=true]{background:#eaf0fb;color:#315ea8;border-color:#b9cdec}` 的优先级为 0-2-0（类 + 属性选择器），**高于**通用悬停规则。

因此鼠标移入「已收藏」时，pressed 静态背景压制了通用 `button:hover`，视觉上无任何变化。其他按钮（`#logout:hover`、`#refresh:hover`、`#detail-close:hover`，优先级 1-1-0）各自有更高优先级的悬停规则，故不受此影响——与需求确认的现象一致。

## 改动位置与内容

仅改 `internal/relay/web/workspace.css`：在现有 `.favorite-toggle[aria-pressed=true]` 规则之后追加一条规则：

```css
.favorite-toggle[aria-pressed=true]{background:#eaf0fb;color:#315ea8;border-color:#b9cdec}
.favorite-toggle[aria-pressed=true]:hover{background:#dde8f9;border-color:#a2b9e3}
```

设计要点：

- 优先级 0-3-0，仅在 `:hover` 时覆盖 pressed 静态底色与边框色；移出后自然回落到静态规则，无需额外规则。
- 悬停色沿用现有 pressed 蓝系（`#eaf0fb` 加深为 `#dde8f9`，边框 `#b9cdec` 加深为 `#a2b9e3`），与页面既有 `#e7efff`/`#eaf0fb` 悬停风格同族，不引入新色板；文字色 `#315ea8` 保持不变，确保未悬停时仍与「收藏」（白底）清晰区分。
- 不触碰 `:focus-visible`（全局 `outline:3px solid #8caeee` 不变）、`aria-pressed` 语义、禁用态（`button:disabled{opacity:.6}` 继续生效，禁用期间悬停仅表现为加深底色+半透明，属可接受且与现有按钮一致）、按钮尺寸与布局。
- 未收藏态「收藏」按钮继续走通用 `button:hover{background:#edf3fc}`，不在本次改动范围；其他控件规则一行不动。

## 关键行为保持不变（回归基线）

引用原验收条件：

1. 「在桌面模型列表中，未悬停的『已收藏』仍能和『收藏』区分。鼠标移入『已收藏』时出现可辨的样式变化，移开后恢复。」→ 由上述规则保证；悬停前 rgb(234,240,251)、悬停中 rgb(221,232,249)、移开后恢复 rgb(234,240,251)。
2. 「保留键盘焦点提示、收藏和取消收藏行为。未收藏按钮及其他页面控件的样式按现有行为。」→ 不改任何 JS；现有 `workspace.test.mjs` 中收藏模块断言（aria-pressed 切换、禁用恢复、失败不落库）与 `console.mjs` 收藏旅程保持绿即证明。
3. 「独立 QA 用同版增量回归证据核对上述交互，并补验缺少的本需求证据。」→ 本次需新增悬停前/中/后真实浏览器断言（见下）。

## 设计引入的验证风险与测试要求

实现级追踪与验证交给研发，设计要求如下：

- `tests/browser/workspace.test.mjs`：新增一条 CSS 断言测试（仿照现有 `#refresh:hover`/`#detail-close:hover` 用例的写法），断言：
  - 无条件区（media query 之外）存在 `.favorite-toggle[aria-pressed=true]:hover{background:#dde8f9;border-color:#a2b9e3}`；
  - pressed 静态规则 `.favorite-toggle[aria-pressed=true]{background:#eaf0fb;color:#315ea8;border-color:#b9cdec}` 保持原样且仅出现一次；
  - 通用 `button:hover{background:#edf3fc}` 与 `:focus-visible{outline:3px solid #8caeee;outline-offset:3px}` 保持不变。
- `tests/browser/console.mjs`（console-real-go-ui 真实服务旅程）：在收藏旅程中「已收藏」按钮出现后（现有 `favorites-inflight` 阶段附近）补充样式断言，两个视口均执行：
  - 悬停前背景 rgb(234,240,251)；`hover()` 后 rgb(221,232,249) 且边框色 rgb(162,185,227)；`mouse.move(0,0)` 后恢复 rgb(234,240,251)；
  - `focus()` 后 `:focus-visible` 为 true、outline 为 solid、背景仍为静态色（焦点提示未被悬停规则破坏）；
  - 断言行文与现有 logout/refresh/detail-close 悬停断言风格一致。
  - 失败处理：若真实浏览器旅程失败，按现有流程交接 Host browser recheck（browser_recheck）做定向复验，不作为通过证据。
- 本机不运行浏览器/服务绑定类检查；固定测试阶段跑 `make verify-quick`（含 Go build 与真实 HTTP/浏览器检查），结果记录在固定阶段回执。

## 架构核对

`architecture.json` 存在且与项目一致；本次改动落在 console 模块（`internal/relay/web/**`）既有边界内，无新增依赖、无模块/接口/数据边界变化，architecture.json 无需更新，`make architecture-check` 预期不受影响。

## 范围外（明确不做）

- 不调整未收藏按钮、窄屏（390px）专属行为、其他页面控件样式；
- 不改收藏业务逻辑、API、持久化；不引入 CSS 预处理器或新文件。
