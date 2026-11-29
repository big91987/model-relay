# 【产品功能】管理工作台「刷新当前事实」按钮悬停反馈

管理工作台底部的「刷新当前事实」按钮此前悬停时只有全局弱对比的 `#edf3fc` 底色，用户难以确认指针已落在刷新操作上。本次为该按钮增加了专属的浅蓝悬停背景 `#e7efff`，指针移开即恢复常态；在 1440px 桌面和 390px 窄屏下，具备鼠标输入的用户都能看到明确反馈，且按钮文字、位置、键盘焦点描边和点击刷新行为全部保持不变。

关联 Issue:https://github.com/big91987/model-relay/issues/121

## 改动内容

- `internal/relay/web/workspace.css`:追加 1 行 `#refresh:hover{background:#e7efff}`，置于 `#logout` 规则之后、所有 `@media` 块之外。ID 选择器特异性高于全局 `button:hover`，稳定生效且只命中刷新按钮；退出按钮 `#logout:hover` 的 `#ffe4e6` 及其余按钮配色不受影响。
- `tests/browser/console.mjs`:新增 `refresh-style-{width}` 与 `refresh-click-{width}` 两个阶段（18 行），不改既有断言。
- `tests/browser/workspace.test.mjs`:新增 1 个静态守卫（12 行），读取候选树源码断言悬停规则为 ID 作用域，且共享配色、焦点描边与刷新处理器源码未变。

合计 3 个文件、+31 行；无 HTML/JS 产品行为改动，无架构边界变化，architecture.json 无需更新。

## 验证结果

所选测试范围：快速套件（`make verify-quick`），在隔离候选（head `ddc7d803572d1ed9b2006e5c63e3b28b08c40273`）上实际执行，`gate_exit=0`，回执 `test-results/verification/20261129T090435Z-1657978010`：

- format-check、vet（go vet ./...）、build 全部通过。
- quick-go-test:`model-relay/internal/relay` ok 18.3s;`go test -race ./tests/verify` ok 24.4s。
- frontend-test:node --test 288/288 通过，含本次新增静态守卫。
- browser-quick：真实 Chromium 147 对真实 Go 服务执行，1280/1440/390 三视口全部 passed。其中：
  - 1440 与 390 视口对 `#refresh` 真实 hover 断言 computed 背景为 `rgb(231, 239, 255)`（即 `#e7efff`），鼠标移开后恢复 `rgb(255, 255, 255)`，键盘聚焦下 `:focus-visible` 命中且 outline 为 solid；
  - 点击断言发出 `GET /admin/api/tenants` 返回 200 且页面 URL 不变（不跳页）；
  - 既有 `logout-style` 断言继续验证退出按钮 `#ffe4e6` 配色与焦点提示未变。
- 证据完整性：verify.log 实测 SHA-256 与字节数同 state.json 记录一致；source_before==source_after（working_tree_sha256 `f30d6e…`），运行期源码未被改动。
- 架构审查（code_review）:exit 0，`regressions=0`、`unresolved=0`，5 条基线发现均为既有项，`baseline_input_identical=true`、`source_unchanged=true`。
- 独立 QA（docs/workflow/runs/bb29d3bf2b07c3f692001e74181226ff/qa/acceptance.md)：验收通过，5 条验收条件逐条核对满足，无缺陷；QA 亲自查看 browser/ 留存截图确认 1440 与 390 下按钮布局与退出按钮配色正常。
- 操作者已确认准予正式交付。

说明：浏览器验证使用受控 HTTP 测试上游，未接入真实供应商凭据（本改动为纯前端样式，不涉及供应商链路）。

## 待确认事项

- 无代码层面待决项。悬停证据为 computed-style 断言，未单独留存悬停瞬间截图，既有断言已覆盖验收条件全部要素（QA 已确认可接受）。
- 剩余动作：正式 PR 创建与人工合并（由平台 Connector 负责）。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
