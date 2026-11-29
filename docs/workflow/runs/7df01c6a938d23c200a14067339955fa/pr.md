# 【产品功能】在工作台侧栏用竖线标出当前页面

管理员在工作台切换页面后，侧栏此前只靠背景色和文字颜色提示当前位置，相邻栏目并排时不易一眼分辨。本 PR 在主导航当前页菜单项左侧增加一条蓝色竖线（`--blue`，3px，圆角 2px），切换页面时标记立即随新当前页移动，其余菜单项无标记；窄屏（390px）打开菜单后表现一致。导航宽度、文字位置、键盘焦点描边与既有路由行为均不变。

关联 Issue：#124

## 改动

- `internal/relay/web/workspace.css`（唯一产品代码改动，2 行）：
  - `nav button` 增加 `position:relative`，为标记提供定位基准；
  - 新增 `nav button[aria-current=page]::before{content:"";position:absolute;left:0;top:8px;bottom:8px;width:3px;border-radius:2px;background:var(--blue)}`。
  - 伪元素绝对定位、脱离文档流，不影响导航项宽度与文字排布；颜色沿用现有 `--blue`（#3e67b2），未新增色值。
- 无 JavaScript 改动：当前页判定沿用 `workspace.js` 中 `navigate()` 对所有导航按钮统一设置 `aria-current=page/false` 的既有逻辑（唯一性来源），无障碍语义不变。
- 测试加固：
  - `tests/browser/workspace.test.mjs` 新增静态守卫，锁定标记为布局无关的 `::before`、绑定 `aria-current=page` 选择器，且调色板、焦点描边、导航接线不被回归改动；
  - `tests/browser/console.mjs` 在 `console-real-go-ui` 套件新增 `nav-marker-{1280,1440,390}` 与 `nav-marker-switch-{1280,1440,390}` 阶段：断言标记计算样式（`content:'""'`、`backgroundColor:rgb(62, 103, 178)`、`width:3px`）、仅当前页有标记、切换后标记移动且旧页消失、切换前后各导航项 `x/width` 逐一相等、`:focus-visible` outline 为 solid；390px 场景先点「菜单」开侧栏再断言。并修复 `pressNav` 在 390px 下的状态感知（侧栏已打开时不重复点开关），此为测试驱动修复，产品代码零改动。

## 验证结果

固定源码基线 head `5024666dbb284b5c5e23a8d026b74a65a60d2fde`（prepare / tests / code_review 三处一致，源码执行前后哈希不变）。

- 快速回归（tests 节点执行 8，`make verify-quick`，exit 0，`mode=executed`，回执 `test-results/verification/20261129T124929Z-259810926`）：
  - 前端静态测试 289/289 通过（含新增竖线守卫）；
  - 浏览器套件 9/9 通过：`console-editor-interruption` / `console-faults` / `console-real-go-ui` × 1280/1440/390 全部 `passed`，含本轮新增 `nav-marker` 与 `nav-marker-switch` 全部六个阶段；返工修复的 `nav-marker-switch-390` 已含在通过套件内；
  - 浏览器依赖：Playwright 1.59.1 / Chromium 147.0.7727.15；Go 1.27.4。浏览器套件上游为受控 HTTP 测试上游，非真实供应商（本改动为纯界面，不涉及供应商集成）。
- 架构审查（code_review 节点执行 9）：`regressions=0`、`unresolved=0`、`baseline_input_identical=true`；archcheck 的 5 条 finding 为主干既有基线，无新增架构差异，`architecture.json` 未改动。
- 独立 QA（执行 10，结论：通过，建议交付）：CSS 与设计逐字一致亲验；`make frontend-test` 本机复跑 289/289；桌面 1280px 截图目视确认当前页左侧蓝色竖线且其余项无标记，既有浅蓝背景与加粗文字状态保留。逐项验收对照见 [QA 报告](docs/workflow/runs/7df01c6a938d23c200a14067339955fa/qa/report.md)。
- 脱敏截图：[桌面 1280px](docs/workflow/runs/7df01c6a938d23c200a14067339955fa/qa/evidence/nav-marker-desktop-1280.png)、[窄屏 390px 收起态](docs/workflow/runs/7df01c6a938d23c200a14067339955fa/qa/evidence/nav-marker-collapsed-390.png)（窄屏开菜单下的标记存在性/唯一性/切换/焦点由 `nav-marker-390` 计算样式断言覆盖）。
- 操作者确认（执行 11）：已核对同版证据并确认进入交付。

## 待确认事项

- 无阻塞项。待平台 Connector 完成分支推送与 PR 创建后由维护方审核合入。
- 已知环境限制（与本改动无关）：Agent 沙箱内本地端口绑定 EPERM，仅影响 QA 在沙箱内重跑主机测试，不影响上述证据效力；是否放开由维护方决定（`sandbox.network.allowLocalBinding: true`）。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
