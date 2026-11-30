# 独立验收报告：让工作台的关闭详情按钮悬停反馈更清晰（Issue #130）

- Run：`e505f1e351385095f1f9cebb5720cafd`，节点 `qa`（执行 8，接续执行 7 后中断的模型请求）
- 验收模式：短轮复验（单点 CSS 增量 + 测试资产，同轮可信快速回归可用）
- 需求/设计基线：../requirements.md、../design.md（验收条件 1–6）
- 测试范围：快速

## 版本冻结

| 项 | 值 |
|---|---|
| 仓库 / 分支 | big91987/model-relay / workflow/e505f1e351385095f1f9cebb5720cafd |
| 基线 head | 6a44c1aaed0b72fdb4adabed8c69636da22d708f |
| 候选内容 | 工作区未提交补丁：workspace.css +1 行、workspace.test.mjs +12 行、console.mjs +11 行（本节点逐行核对 `git diff`，与研发交接一致） |
| 回归对版 | tests 回执（执行 6）source-evidence：171 文件、working_tree_sha256 `b1c5c2dc…4fc6`，门禁前后哈希一致，`CLEAN_END source_unchanged=true`；node 套件中含仅存在于候选树的 `workspace detail-close button…` 用例，证明被测树即本候选 |
| 工具链 | go1.27.4 darwin/arm64、node v26.13.0、playwright 1.59.1、Chromium 147.0.7727.15（dependency-probe） |

## 验收矩阵

| # | 验收条件 | 结果 | 证据 |
|---|---|---|---|
| 1 | 悬停底色变浅蓝、移出恢复 | Pass（UI-E2E） | console-real-go-ui 新增 `detail-close-style-{width}` 阶段：默认 `rgb(255,255,255)` → hover `rgb(231,239,255)` → `mouse.move(0,0)` 恢复白底；1280/1440/390 三档全部 passed（tests 回执执行 6，BROWSER_PHASE ok=true，GATE_END exit=0） |
| 2 | 仅作用于关闭详情按钮，其他按钮样式不变 | Pass（Static Review + 静态测试） | 候选 diff 仅 `#detail-close:hover{background:#e7efff}` 一行；id 作用域优先级高于全局 `button:hover`；workspace.test.mjs 断言规则唯一、`button:hover{#edf3fc}` 与 `#logout`/`#refresh` 定制原样；HTML/JS 零改动（git diff 为空） |
| 3 | 键盘焦点描边清晰、不被悬停色遮盖 | Pass（UI-E2E） | 旅程同阶段断言 `:focus-visible` 匹配、outline solid、背景白底；`:focus-visible{outline:3px solid #8caeee;outline-offset:3px}` 规则未动 |
| 4 | 点击/Enter 仍按原方式关闭，Esc/遮罩不受影响 | Pass（UI-E2E + Static Review） | `workspace.js:94` closeModal 接线未改（git diff 为空，静态断言覆盖）；新断言之后旅程原「关闭详情」点击步骤（`service-check-dialog-{width}`）继续通过 |
| 5 | 390px 可见可关闭、无新增横向滚动；桌面布局不变 | Pass（UI-E2E） | 无布局/尺寸改动；390px 档 console-real-go-ui 全程 passed，抽屉打开/关闭及十页旅程无回归 |
| 6 | 宿主机旅程复验 + 快速回归 + 独立 QA | Pass | `make verify-quick` 完整执行并通过：format-check、go mod verify、go vet、quick-go-test（-race HTTP 集成 5 项）、go test ./tests/verify、go build、frontend-test（291 通过 0 失败）、browser-quick（console-editor-interruption / console-faults / console-real-go-ui × 3 档全 passed）；verification_receipt `test-results/verification/20261130T071237Z-804920742` |

## 架构审查核对（回执执行 7）

- `baseline_input_identical=true`、`baseline_model_incomplete=false`：送审输入与主干一致，基线模型盘点完整，无“引用失败未完成”情形。
- `baseline_findings=6`、`regressions=0`、`unresolved=0`：archcheck 退出码 1 仅因 6 项既有基线发现，本候选未引入新架构发现；`source_unchanged=true`。本次为 console 模块内单文件样式增量，符合 architecture.json 既有边界。

## 本节点独立补验

- 本地执行 `node --test tests/browser/workspace.test.mjs`：43 通过 / 0 失败（证据：qa/local-workspace-test.txt，与原 local-workspace-test.log 内容逐字节一致，sha256 `d3365a0f…58c7`；执行 12 仅补正交付扩展名，候选代码/用例/回执均未改）。
- 独立核对 `git diff`：生产改动确为单行 CSS 规则，无 HTML/JS/Go 改动，无凭据、无隐藏步骤。
- 真实浏览器旅程属宿主机固定阶段职责（本环境沙箱不可绑定端口），按项目规范复用同版回执，未重复提升权限重跑。

## 缺陷与未验项

- 新增缺陷：无。复发：无。
- 未验项：无影响结论的缺口。已知边界：悬停色 `#e7efff` 与 `#refresh:hover` 同色，属设计在既有色板内的选择，对比可感知性已由真实浏览器两态断言验证；“Enter 关闭”未在浏览器旅程单独按键回归，但 onclick 接线静态断言 + 原点击回归 + JS 零改动构成等价覆盖。

## 质量趋势

较上轮（#127 同量级）持平略升：测试资产按既有模式增量沉淀（静态断言 +1 用例、旅程 +1 阶段），无新增风险面，无环境遗留（测试均用隔离临时目录与临时端口）。

## 结论

**Go。** 验收条件 1–6 全部在当前候选快照验证通过，快速回归与架构审查同版回执一致，无 P0–P3 未关闭问题，建议进入人工确认交付。
