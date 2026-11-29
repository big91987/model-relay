# 【产品功能】窄屏工作台菜单按钮提示侧栏已展开

关联 Issue: https://github.com/big91987/model-relay/issues/127

手机宽度下管理员打开工作台侧栏后，顶部「菜单」按钮看起来和收起时完全一样，无法直接判断侧栏是否打开。本 PR 让按钮在侧栏展开时呈现清楚可辨的浅蓝色背景（沿用工作台既有色板 `#eaf0fb`），收起时恢复原有白底外观，按钮的展开状态与操作行为完全复用现有实现，不新增任何 JS 逻辑。

## 改动

纯 CSS 局部改动，唯一的产品代码修改在 `internal/relay/web/workspace.css`（单行压缩格式，仅在现有 `@media(max-width:600px)` 块内追加，未重排无关规则）：

- `#nav-toggle{display:block}` 改为 `#nav-toggle{display:block;position:relative;z-index:5}`：侧栏打开时（`z-index:4`）按钮保持在可点击层级之上，修复了展开后侧栏盖住按钮、用户实际点不到的问题（QA 记录 D-127-1）。
- 新增 `#nav-toggle[aria-expanded=true]{background:#eaf0fb}`：展开态显示当前页同款浅蓝背景。选择器特异性高于全局 `button:hover`，展开态在悬停下保持稳定，不会被误认为悬停残留；收起后随现有 `aria-expanded` 复位（`navigate()` 复位路径）自动恢复白底。

行为边界：

- 状态源零新增：按钮的 `aria-expanded` 已由现有代码维护（点击切换 + `navigate()` 复位），属性选择器跟随同一状态源，展开后点任一导航项侧栏关闭、按钮自动恢复收起外观。
- 视口隔离：规则只命中 ≤600px 媒体条件；1280px/1440px 桌面下按钮仍为 `display:none`，主导航与 #124 竖线标记不受影响。
- 文字沿用现有 `#334766`，对浅蓝背景对比度约 8:1；全局 `:focus-visible` 3px 焦点描边未被覆盖，键盘焦点依然清晰。

测试资产同步更新（无产品代码改动）：

- `tests/browser/console.mjs`：真实浏览器旅程 `console-real-go-ui` 新增 `nav-toggle-390` 阶段，390px 下逐态断言「收起→展开→悬停保持→焦点→收起→第三次展开→点导航复位」；1280/1440 断言按钮隐藏。
- `tests/browser/workspace.test.mjs`：新增静态钉住用例（规则串、z-index 层叠基线、`aria-expanded` 接线）。

## 界面变化（脱敏截图）

同版验证回执中已人工核验脱敏的归档副本（与原件逐字节一致，仅含一次性测试夹具安全标识，无凭据无本机路径）：

- [390px 旅程结束态（「菜单」按钮收起白底）](docs/workflow/runs/8ead5e3a5417451c06635ff167c2cce8/qa/evidence/console-390-collapsed.png)
- [1280px 桌面（header 无「菜单」按钮、#124 竖线标记在位）](docs/workflow/runs/8ead5e3a5417451c06635ff167c2cce8/qa/evidence/console-1280-desktop.png)

## 验证结果

被验版本冻结：head `fca030ee1f2659c14c054ba91a2c59899bd6ae33` + 本 PR 三个改动文件；固定回归前后 working_tree_sha256 一致（`93b3ba6f…`，`source_unchanged=true`），QA 与架构审查送审快照均核对为同一工作树版本，无 Baseline Mismatch。

- 固定快速回归（tests 连接器，回执 `test-results/verification/20261129T143158Z-3849856676`，`make verify-quick` 隔离 candidate 完整实跑，`exit=0`）：
  - Go 1.27.4：构建、`go vet ./...`、单测与 HTTP 集成无 FAIL。
  - Node 静态检查：290/290 通过、0 失败。
  - 真实浏览器 `console-real-go-ui`（Playwright 1.59.1 + Chrome for Testing 147.0.7727.15，受控 HTTP 上游非真实供应商）：1280、1440、390 三宽度全部 passed；390 含本任务 `nav-toggle-390` 阶段（展开 `rgb(234,240,251)`+`aria-expanded=true` → 悬停保持浅蓝 → 焦点 `:focus-visible`+实线 outline → 收起白底+`false` → 第三次展开 → 点导航复位）。
  - 清理完成（`candidate_removed`、无遗留进程组）。
- 架构审查（code_review 连接器）：`regressions=0`、`unresolved=0`、5 项基线发现全部一致（`baseline_input_identical=true`）、基线模型盘点完整；本任务改动未触碰 architecture.json 边界。
- 独立 QA（执行 12，结论 Go）：`node --test tests/browser/workspace.test.mjs` 42/42 本机复跑通过、`console.mjs` 语法通过、逐行 diff 与设计一致、截图人工核对；两个缺陷 D-127-1（z-index 层叠）与 D-127-2（旅程悬停残留）均已在原始真实浏览器层红转绿关闭，无未关闭问题。QA 报告与证据摘要：[report.md](docs/workflow/runs/8ead5e3a5417451c06635ff167c2cce8/qa/report.md)、[evidence.md](docs/workflow/runs/8ead5e3a5417451c06635ff167c2cce8/qa/evidence.md)。

未执行项说明：浏览器旅程属 host-only 门禁，QA 沙箱无法绑定端口/启动 Chromium（项目 AGENTS.md 已声明的限制），UI 主证据复用固定阶段同版回执；展开态按钮文字色未在旅程中单独断言（继承全局样式，设计对比度推算 + 静态调色板钉住覆盖），为证据粒度观察项，不构成缺陷。真实供应商联调不在本任务范围，截图页脚已标注「未联调」。

## 待确认事项

- 合并动作尚未执行，由人工确认后处理。
- 其余依赖、验证、审批均已完成并记录如上，无未决阻塞。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
