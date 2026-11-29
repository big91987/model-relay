# 实现记录：工作台侧栏当前页竖线标记（Issue #124）

来源：docs/workflow/runs/7df01c6a938d23c200a14067339955fa/design.md（执行 4 设计就绪）
测试范围：快速

## 改动

1. `internal/relay/web/workspace.css`（保持单行压缩风格，仅两处追加，未重排无关规则）：
   - `nav button{...padding:10px 16px}` 规则追加 `position:relative`（仅建立定位上下文，不参与布局）。
   - `nav button[aria-current=page]{...}` 后追加 `nav button[aria-current=page]::before{content:"";position:absolute;left:0;top:8px;bottom:8px;width:3px;border-radius:2px;background:var(--blue)}`。伪元素绝对定位脱离文档流，导航项宽度、文字位置、`padding` 均不变；颜色 `var(--blue)`（`#3e67b2`）在 `#eaf0fb` 当前页背景上对比清楚。
   - JS/HTML 零改动：唯一性由 `navigate()`（`internal/relay/web/workspace.js:276`）既有 `aria-current=page/false` 统一设置保证，切换页面标记自动移动；`aria-current` 语义与全局 `:focus-visible` 描边未触碰；桌面与窄屏共用同一规则，无媒体查询。
2. `tests/browser/console.mjs`（快速浏览器套件，覆盖 1280/1440/390 三视口，含验收要求的 390 窄屏开菜单场景）：在 `refresh-click` 阶段后新增两个阶段：
   - `nav-marker-{width}`：390 下先点「菜单」打开侧栏；断言全导航同一时刻恰好一个 `aria-current=page`（初始为工作台），其 `::before` computed `content:'""'`、`backgroundColor:'rgb(62, 103, 178)'`、`width:'3px'`；其余项 `::before` `content:'none'`（无竖线）。随后键盘模态下聚焦当前页项，断言 `:focus-visible` 命中且 outline 为 `solid`（焦点描边不受影响）。
   - `nav-marker-switch-{width}`：切换至「租户与成员」后，断言标记唯一移动到新当前页（`data-page=tenants`），原工作台项 `::before` 为 `none`，且切换前后所有导航项的 `getBoundingClientRect().x` 与宽度逐一相等（布局稳定）。
3. `tests/browser/workspace.test.mjs`：新增静态守卫，断言两条规则按压缩原文存在、`::before` 为 `position:absolute`（不补偿盒模型）、全文件 `aria-current` 仅出现 2 次（无误写 `[aria-current]` 裸选择器命中所有项）、`--blue:#3e67b2` 与 `:focus-visible` 描边原样、`navigate()` 的 `aria-current` 唯一性设置源码未变。

## 实际验证（本机已执行）

- `make frontend-test`（锁定依赖 `npm ci` 后 `node --test tests/browser/*.test.mjs`）：289/289 通过，含新增静态守卫。
- `make format-check` / `make vet` / `make build`：通过。
- `go test -race -count=1 ./tests/verify`：通过（26.7s）。

## 待验项（交自动化回归节点，主机环境执行）

- `make quick-go-test` 与 `make browser-quick` 在本 Agent 沙箱无法运行：本地端口绑定被沙箱拒绝（`listen tcp 127.0.0.1:0: bind: operation not permitted`，EPERM），实际失败输出已保留。与 #121 相同的沙箱限制，非本次改动问题；是否放开由维护方决定（`sandbox.network.allowLocalBinding: true`）。
- 真实浏览器证据（1280/1440/390 三视口的竖线存在性、切换移动、布局稳定、焦点描边）由自动化回归节点的快速套件（`make verify-quick` 内 `browser-quick` → `console.mjs` 新增 `nav-marker-*` 阶段）产出，交独立 QA 对照桌面及 390px 窄屏复验。

## 返工记录（执行 7：修复回归失败 nav-marker-switch-390）

回归证据：tests 节点执行 6，`make verify-quick` exit 2；`console-real-go-ui` 在 `nav-marker-switch-390` 阶段 TimeoutError（1280/1440 两视口全部通过，289/289 前端静态测试通过）。

根因（本轮回合引入的测试驱动缺陷，非产品缺陷）：窄屏（≤600px）下 `#sidebar{display:none}`，仅 `.open` 时显示（workspace.css 媒体查询）。`nav-marker-390` 阶段的 `navMarker()` 点「菜单」打开侧栏后保持打开；随后 `nav-marker-switch-390` 的 `pressNav` 无条件再点一次「菜单」，`nav-toggle` 是开关（workspace.js:283），第二次点击把侧栏关成 `display:none`，`navigate()` 等待隐藏按钮可点击直至超时。1280/1440 无媒体查询隐藏，故不触发。

修复（`tests/browser/console.mjs`，仅测试驱动一行，产品代码零改动）：`pressNav` 改为状态感知——仅当 `#sidebar` 未处于 `.open` 时才点「菜单」：`if(width===390&&await page.locator('#sidebar').evaluate(element=>!element.classList.contains('open')))`。修复后各阶段无论侧栏残留状态如何都能正确打开菜单；`navigate()`（workspace.js:276）点击后仍会收起侧栏，既有流程语义不变。`workspace.test.mjs` 守卫仅按 `const pressNav=` 定位、未锁定函数体原文，无需同步修改。

本机已验证：`make frontend-test` 289/289 通过；`make format-check` / `make vet` / `make build` 通过。

仍待回归（沙箱限制不变，本轮复测 `node` 绑定 `127.0.0.1:0` 仍 `EPERM`）：`make quick-go-test`、`make browser-quick`（含 `nav-marker-*` 三视口真实浏览器证据），交自动化回归节点主机环境执行，独立 QA 对照复验。

## 架构影响

无。改动全部位于 `internal/relay/web/**` 与 `tests/browser/**` 内部，architecture.json 未更新，`make architecture-check` 行为不变。
