# 实现记录：窄屏工作台菜单按钮提示侧栏已展开（Issue #127）

来源：同目录 requirements.md、design.md。测试范围：快速。

## 返工记录（执行 9，处理固定回归失败）

执行 8 固定回归 `make verify-quick` 仍在 `console-real-go-ui` 的 `nav-toggle-390` 阶段失败，但错误从执行 6 的 TimeoutError 变为 AssertionError（1280/1440 全量旅程、Go 构建/vet/单测、290 项 Node 检查均通过）。说明执行 7 的 z-index 修复已让按钮在展开侧栏之上可点，超时消除；失败点前进到收起态静止外观断言。

根因（旅程自身的指针状态问题，非产品缺陷）：Playwright `click()` 会把鼠标留在按钮中心。`console.mjs` 中第二次点击收起侧栏后，按钮处于「收起 + 悬停」状态，命中通用 `button:hover{background:#edf3fc}`（无 ID/属性选择器压制），而紧随其后断言期望静止白底 `rgb(255,255,255)`，于是 AssertionError；第三次点击后鼠标同样悬停，`pressNav('工作台')` 只执行页内 JS 导航、不移动鼠标，其后的复位断言也会因悬停底色失败。展开态断言不受影响是因为 `#nav-toggle[aria-expanded=true]` 的特异性高于 `button:hover`。执行 6 时第二次点击超时，从未执行到这些断言，故该问题直到执行 8 才暴露。

修复（仅 `tests/browser/console.mjs`，产品代码不动）：在第二、三次 `navToggle.click()` 之后、断言收起态静止外观之前各加 `await page.mouse.move(0,0)`，与旅程既有模式一致（logout/refresh 阶段断言静止背景前均先移开鼠标）。断言内容、CSS 与 JS 接线全部不变。

验证（本轮研发环境）：
- `node --test tests/browser/workspace.test.mjs`：42 项全部通过。
- `node --check tests/browser/console.mjs`：语法通过。

## 返工记录（执行 7，处理固定回归失败）

执行 6 固定回归 `make verify-quick` 在真实浏览器 `console-real-go-ui` 的 `nav-toggle-390` 阶段报 TimeoutError（1280/1440 两个宽度全量旅程通过，Go 构建/vet/单测与 290 项 Node 检查全部通过）。最小复现定位为该阶段第二步 `navToggle.click()`（侧栏已展开时再次点击「菜单」收起）动作性等待超时。

根因（本轮改动引出的既有布局问题，非主干回归）：`#sidebar` 为 `position:fixed;inset:0 auto 0 0;width:226px;z-index:4`（`workspace.css`），窄屏下 `.workspace-body{margin-left:0}`，header 在左上角普通流内、无自身 z-index，侧栏展开后完全盖住「菜单」按钮（按钮位于 header 首个子位，x∈[16,~80]、y∈[10,~46]，落在侧栏 226×72 覆盖区内）。后果不只是测试点不动：展开状态下用户根本看不到也点不到按钮，本需求「按钮提示侧栏已打开」在视觉上不成立。因此这是实现缺陷而非断言过严。

修复：`@media(max-width:600px)` 块内 `#nav-toggle{display:block}` 改为 `#nav-toggle{display:block;position:relative;z-index:5}`，使按钮在展开侧栏（z-index:4）之上保持可见可点；`position:relative` 不改变布局，仅建立层叠。展开浅蓝规则与全部既有行为不变。

同步更新：`tests/browser/workspace.test.mjs` 静态检查改为钉住新规则串 `#nav-toggle{display:block;position:relative;z-index:5}`，并新增断言钉住 `#sidebar` 的 `z-index:4` 基线，防止层级关系被无意反转；用例标题补充「stays above the open sidebar」。`tests/browser/console.mjs` 旅程不变（超时由 CSS 修复消除）。

验证（本轮研发环境）：
- `node --test tests/browser/workspace.test.mjs`：42 项全部通过。
- `node --check tests/browser/console.mjs`：语法通过。
- 曾尝试本地无服务端的几何复现（真实 workspace.css + 极简夹具）：Playwright 1.59.1 与缓存 chromium-1217 可用，但 Chromium 在本沙箱无法启动（`bootstrap_check_in org.chromium.Chromium.MachPortRendezvousServer: Permission denied`，Seatbelt 限制），按 AGENTS.md 浏览器检查属 host-only，交固定阶段。沙箱限制单独记录，不计入产品缺陷。

## 改动

1. `internal/relay/web/workspace.css`（单行压缩格式，保持原风格不重排无关规则）
   - 在 `@media(max-width:600px)` 块内，将 `#nav-toggle{display:block}` 扩展为 `#nav-toggle{display:block;position:relative;z-index:5}`，并紧跟追加 `#nav-toggle[aria-expanded=true]{background:#eaf0fb}`。
   - html/js 零改动；状态源复用 `workspace.js:283`（点击切换写入 `aria-expanded`）与 `workspace.js:276`（`navigate()` 复位为 `false`）。
2. `tests/browser/console.mjs`（`console-real-go-ui` 旅程，在既有白底断言后、`refresh-style` 阶段前新增 `nav-toggle-${width}` 阶段）
   - 390px：点击「菜单」断言 `aria-expanded==='true'` 且背景 `rgb(234, 240, 251)`；悬停背景保持浅蓝（ID+属性选择器特异性高于 `button:hover`）；`focus()` 断言 `:focus-visible` 且 outline 为 solid、背景仍为浅蓝；再次点击断言收起（`aria-expanded==='false'`、背景白）；第三次展开后经 `pressNav('工作台')` 走 `navigate()` 复位路径，断言按钮恢复收起外观（对应验收条件 3）。全部断言位于后续旅程任何 `pressNav` 之前，不与侧栏已开状态冲突。
   - 1280px/1440px：断言 `#nav-toggle` `getComputedStyle().display==='none'`（对应验收条件 4）。
3. `tests/browser/workspace.test.mjs`
   - 聚焦静态检查：新规则存在于含 `#nav-toggle{display:block;position:relative;z-index:5}` 的 `@media(max-width:600px)` 块内、全文件仅出现一次；钉住 `#sidebar` 层叠基线 `z-index:4`；既有调色板（白底按钮、`button:hover` `#edf3fc`、当前页 `#eaf0fb`）、`:focus-visible` 描边与两处 `aria-expanded` 接线保持不变。

## 实际验证（本轮研发环境已执行）

- `node --test tests/browser/workspace.test.mjs`：42 项全部通过（含更新后的静态检查）。
- `node --check tests/browser/console.mjs`：语法通过。

## 待验项（交固定测试阶段，host-only）

- `make verify-quick`（快速范围）：Go 构建、vet、HTTP 集成与真实浏览器 `console-real-go-ui`（含 390px 菜单按钮展开/收起/导航复位及 1280/1440 隐藏断言）。本研发环境无法绑定所需监听端口且 Chromium 无法启动（见返工记录），按 AGENTS.md 交由固定回归执行，结果记录在该阶段。重点复验：执行 6/8 失败的 `nav-toggle-390` 阶段——收起态静止白底断言（点击后先 `mouse.move(0,0)` 消除悬停干扰）与导航复位断言。

## 备注

- 改动全部落在 `internal/relay/web/**` 与既有测试文件内，architecture.json 边界无变化。
- 无运行期失败路径；选择器误写会被上述浏览器断言直接发现。
