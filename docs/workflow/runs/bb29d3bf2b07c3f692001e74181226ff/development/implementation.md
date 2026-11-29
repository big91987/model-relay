# 实现记录：刷新按钮悬停反馈（Issue #121）

来源：docs/workflow/runs/bb29d3bf2b07c3f692001e74181226ff/design.md（执行 4 设计就绪）
测试范围：快速

## 改动

1. `internal/relay/web/workspace.css`：在 `#logout` 规则后追加 `#refresh:hover{background:#e7efff}`。ID 选择器特异性高于全局 `button:hover(#edf3fc)`，只命中刷新按钮；移开由 CSS 自动恢复常态 `white`；`:focus-visible` 描边、`.primary:hover`、`#logout:hover` 均未触碰。仅此一行样式改动，JS/HTML 未改（`internal/relay/web/workspace.js:281` 刷新处理器原样）。
2. `tests/browser/console.mjs`（快速浏览器套件，覆盖 1280/1440/390 三种视口，含验收要求的 1440 与 390）：在既有 `logout-style` 阶段后新增两个阶段：
   - `refresh-style-{width}`：真实 `page.hover()` 悬停 `#refresh`，断言 computed 背景 `rgb(231, 239, 255)`（`#e7efff`）；鼠标移开后断言恢复 `rgb(255, 255, 255)`；键盘模态下触发焦点，断言 `:focus-visible` 命中、outline 为 `solid` 且背景仍为常态白。
   - `refresh-click-{width}`：点击刷新按钮，断言发出 `GET /admin/api/tenants` 且返回 200、页面 URL 不变，随后等待内容加载完成。
   - 相邻回归复用既有 `logout-style-{width}` 阶段：`#logout:hover` computed 背景仍断言为 `rgb(255, 228, 230)`（`#ffe4e6`），焦点描边与移开恢复均保留。
3. `tests/browser/workspace.test.mjs`：新增静态守卫，断言 `#refresh:hover{background:#e7efff}` 存在于媒体查询之外、`#refresh` 相关规则仅此一条（无其他按钮样式误伤）、全局 `button`/`button:hover`/`:focus-visible` 原样，以及刷新处理器源码未变。

## 实际验证（本机已执行）

- `node --test tests/browser/*.test.mjs`：288/288 通过（含新增静态守卫）。
- `make format-check` / `go vet ./...` / `go build`：通过。
- `go test -race -count=1 ./tests/verify`：通过。

## 待验项（交自动化回归节点，主机环境执行）

- `make quick-go-test` 与 `make browser-quick` 在本 Agent 沙箱无法运行：本地端口绑定被沙箱拒绝（`listen tcp 127.0.0.1:0: bind: operation not permitted`，EPERM）。这是沙箱限制而非本次改动问题；失败输出保留在日志中。沙箱限制需由维护方决定是否放开（`sandbox.network.allowLocalBinding: true`），不影响固定回归节点的主机验证。
- 真实浏览器证据（1440/390 悬停、移开恢复、焦点描边、点击不跳页、相邻 logout 配色）由自动化回归节点的快速套件（`make verify-quick` 内 `browser-quick`）产出，交独立 QA。

## 架构影响

无。改动全部位于 `internal/relay/web/**` 与 `tests/browser/**` 内部，architecture.json 未更新，`make architecture-check` 行为不变。
