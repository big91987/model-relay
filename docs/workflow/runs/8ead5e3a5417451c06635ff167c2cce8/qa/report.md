# 独立验收报告：窄屏工作台菜单按钮提示侧栏已展开（Issue #127）

- 验收模式：短轮复验（本轮首次 QA，改动仅 CSS 局部 + 既有测试文件，上轮无全量基线需沿用）
- 测试范围：快速（`make verify-quick`）
- 验收时间：2026-11-29
- 结论：**Go**（无未关闭 P0/P1/P2/P3）

## 1. 被验版本（冻结）

| 项 | 值 |
|---|---|
| 仓库分支 | workflow/8ead5e3a5417451c06635ff167c2cce8（base: main） |
| 主干 Commit | fca030ee1f2659c14c054ba91a2c59899bd6ae33 |
| 未提交改动 | `internal/relay/web/workspace.css`、`tests/browser/console.mjs`、`tests/browser/workspace.test.mjs`（即本任务全部改动，随分支提交） |
| 工具链 | Go 1.27.4、Node v26.13.0、npm 11.20.0、Playwright 1.59.1、Chromium（Chrome for Testing 147.0.7727.15） |

版本一致性核对：固定测试回执（执行 10）source head = fca030e，测试前后 working_tree_sha256 相同（93b3ba…，scope 含产品+测试+构建锁+合同文档，source_unchanged=true）；三个改动文件的修改时间均早于该回执门禁开始时间（14:31:58Z），即当前工作区与被测版本一致。架构审查回执（执行 11）candidate 6b0213f 为同一工作树的送审快照，source_unchanged=true。无 Baseline Mismatch。

## 2. 同版回执核对

### 2.1 自动化回归（tests 连接器，执行 10，已读取原始回执）

- 回执：`test-results/verification/20261129T143158Z-3849856676`（state.json + verify.log 529 行 + browser/ 截图与 JSON，均未截断），`exit_code=0`、`gate_exit=0`、`mode=executed`、`test_scope=quick`、`fixed_test_input=73f46591…`。
- 命令为完整 `make verify-quick`（隔离 candidate 实跑），非复用标记；`cleanup: candidate_removed`、`owned_group_absent=true`。
- Go 阶段：构建（`go build -trimpath -o bin/model-relay`）、`go vet ./...`、单测与 HTTP 集成均在门禁日志中执行且无 FAIL 行。
- Node 静态检查：290/290 通过、0 失败（日志 `ℹ pass 290 / ℹ fail 0`）。
- 真实浏览器 `console-real-go-ui`（controlled_http 上游，十页旅程 + 签发/调用/台账/限额拒绝 + 对话框键盘 + 秘密清理）：1280、1440、390 三个宽度全部 `"result":"passed"`。390 宽度通过即包含本任务 `nav-toggle-390` 阶段（阶段失败会使整个 suite 失败）。
- 视觉证据：browser/console-390.png（旅程结束时按钮恢复收起白底外观）、console-1280.png（header 无「菜单」按钮、#124 竖线标记仍在当前页导航项）。已核验脱敏的归档副本随本 Run 保存于 `qa/evidence/`（console-390-collapsed.png、console-1280-desktop.png、verify-20261129T143158Z-state.json），与原件逐字节一致；`test-results/` 原件仅作内部引用。

### 2.2 架构审查（code_review 连接器，执行 11）

- `regressions=0`、`unresolved=0`、`baseline_findings=5`、`baseline_input_identical=true`、`baseline_model_incomplete=false`、`archcheck exit=1`。5 项发现全部与基线一致（属既有基线发现，无新增），基线模型盘点完整完成，本任务改动未触碰 architecture.json 边界（diff 仅 web 资源与测试文件）。无需区分「无架构差异」与「盘点未完成」情形——两者均正常。

## 3. 验收条件映射（AC → 证据）

| AC | 结果 | 证据 |
|---|---|---|
| 1. 390px 收起→展开→收起外观与 `aria-expanded` 一致；展开浅蓝、收起恢复白底；第三次操作一致 | Pass | UI-E2E：console-real-go-ui@390 通过，内含 nav-toggle-390 阶段逐态断言（展开 `rgb(234,240,251)`+`aria-expanded=true` → 悬停保持浅蓝 → 收起 `rgb(255,255,255)`+`false` → 第三次展开 → 复位） |
| 2. 展开态文字可读、键盘焦点清晰 | Pass | UI-E2E：展开态 `:focus-visible=true`、outline `solid`、背景保持浅蓝的断言通过；文字色沿用基线 `#334766`（对 `#eaf0fb` 对比约 8:1，设计文档推算，静态检查钉住调色板未变） |
| 3. 展开后点导航项，侧栏关闭且按钮恢复收起外观 | Pass | UI-E2E：第三次展开后 `pressNav('工作台')` 走 `navigate()` 复位路径，断言按钮 `aria-expanded=false`、白底通过 |
| 4. 1280/1440 按钮隐藏、主导航与 #124 标记不变 | Pass | UI-E2E：两宽度断言 `#nav-toggle` `display:none` 通过；console-1280.png 截图核对 header 无菜单按钮、竖线标记在位 |
| 5. 真实浏览器证据与本轮验收对应 | Pass | 回执 20261129T143158Z-3849856676 即本轮证据（见第 2.1 节对应关系）；研发局部检查齐全 |

## 4. QA 亲自补验（本环境可执行项）

- `node --test tests/browser/workspace.test.mjs`：42/42 通过、0 失败（本机复跑，覆盖新规则串、z-index 层叠基线、aria-expanded 接线的静态钉住）。
- `node --check tests/browser/console.mjs`：语法通过。
- 逐行 diff 审查：CSS 改动与设计完全一致且仅两处（`#nav-toggle{display:block;position:relative;z-index:5}` + `#nav-toggle[aria-expanded=true]{background:#eaf0fb}`，均在 600px 媒体块内，压缩风格保持）；console.mjs 新增 nav-toggle 阶段与两次 `mouse.move(0,0)` 悬停消除，无产品代码改动；workspace.test.mjs 新增静态钉住用例。未引入凭据、日志泄露或额外依赖。
- 截图人工核对（见 2.1）。

证据类型：UI-E2E（固定阶段 Playwright 真浏览器）+ Static Review + 本机 Node 静态测试。真实浏览器旅程属 host-only，本 QA 沙箱无法绑定监听端口/启动 Chromium（AGENTS.md 已声明的沙箱限制，非产品缺陷），故 UI 层证据复用执行 10 同版回执，未降级为读代码写 Pass。

## 5. 缺陷与红转绿记录

| 编号 | 发现轮 | 层 | 现象 | 关闭情况 |
|---|---|---|---|---|
| D-127-1 | 执行 6 | UI-E2E | 390px 第二次点击「菜单」收起超时（侧栏盖住按钮，用户实际也点不到） | 执行 7 z-index 修复；执行 8/10 原旅程复跑不再超时 → 关闭 |
| D-127-2 | 执行 8 | UI-E2E | 收起态静止外观断言 AssertionError（旅程自身鼠标悬停残留命中 `button:hover`） | 执行 9 加 `mouse.move(0,0)`；执行 10 原旅程（同宽度同阶段）绿 → 关闭 |

两缺陷均按 SOP 在原始发现层（真实浏览器 390px 旅程同一阶段）红转绿，未用底层测试替代。回归资产已沉淀：workspace.test.mjs 钉住规则串与 z-index 基线，console.mjs 保留完整三态+复位断言。执行 8 失败回执（20261129T142443Z）留档可对照。

## 6. 未执行/受限项

- QA 沙箱内无法复跑 host-only 浏览器门禁（端口绑定/Chromium 启动受限），UI 主证据来自执行 10 固定阶段同版回执——已声明替代关系，矩阵对应项不另记 Pass 来源混淆。
- 展开态按钮文字色未在旅程中单独断言（继承全局样式，设计对比度推算 + 静态调色板钉住覆盖）；属证据粒度观察项，不构成缺陷。
- 真实供应商/外部支付：截图页脚「未联调」，与本任务范围无关，不属本轮承诺。

## 7. 环境恢复与质量趋势

- 固定阶段清理完成（candidate_removed、无遗留进程组）；本 QA 未改动业务实现、未遗留临时文件。
- 质量趋势：**提高**。本轮关闭 2 个 UI 缺陷（含一个影响真实用户可见/可点的层叠缺陷），新增静态钉住与旅程断言资产，无新增缺陷、无复发；快速门禁全绿且证据可对应版本。

## 8. 最终判定

**Go**。全部验收条件通过，无未关闭问题，建议进入人工确认交付。剩余风险：仅上述沙箱复跑限制（平台流程已覆盖）与证据粒度观察项，均不阻塞。
