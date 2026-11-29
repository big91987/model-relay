# 验收证据摘录（脱敏）：Issue #127 窄屏菜单按钮

本文件摘录本轮验收引用的关键回执事实，完整原件见仓库相对路径，不含任何凭据、秘密值或本机绝对路径。

## 1. 固定自动化回归（tests 连接器，执行 10）

- 回执目录：`test-results/verification/20261129T143158Z-3849856676/`（state.json、verify.log、browser/）
- 命令：`make verify-quick`（隔离 candidate 完整实跑），`exit_code=0`、`gate_exit=0`、`mode=executed`、`test_scope=quick`
- 版本：head `fca030ee1f2659c14c054ba91a2c59899bd6ae33`；测试前后 working_tree_sha256 一致（`93b3ba6f…964b4`，171 个文件，Go 1.27.4）；`source_unchanged=true`、`candidate_unchanged=true`
- 依赖：Playwright 1.59.1（candidate/node_modules 解析）、Chrome for Testing 147.0.7727.15
- Go：构建、vet、单测+HTTP 集成无 FAIL
- Node 静态检查：`ℹ tests 290 / ℹ pass 290 / ℹ fail 0`
- 浏览器 `console-real-go-ui`（provider=controlled_http_not_supplier）：
  - width 1280：passed
  - width 1440：passed
  - width 390：passed（含本任务 nav-toggle-390 阶段）
- 清理：`candidate_removed`、`owned_group_absent=true`
- 视觉证据：`browser/console-390.png`（收起白底）、`browser/console-1280.png`（桌面无菜单按钮、#124 标记在位）

## 2. 架构审查（code_review 连接器，执行 11）

- base `fca030ee…` / candidate `6b0213f0…`（同一工作树送审快照）
- `regressions=0`、`unresolved=0`、`baseline_findings=5`（全部基线一致）、`baseline_input_identical=true`、`baseline_model_incomplete=false`
- `archcheck exit=1`（基线发现存在但无新增）、`source_unchanged=true`

## 3. QA 本机复验（独立验收节点，执行 12）

- `node --test tests/browser/workspace.test.mjs` → tests 42 / pass 42 / fail 0
- `node --check tests/browser/console.mjs` → 语法通过
- `git diff` 逐行审查：改动仅限 `internal/relay/web/workspace.css`、`tests/browser/console.mjs`、`tests/browser/workspace.test.mjs`，与设计/实现记录一致，无凭据或秘密内容
- 截图人工核对：console-390.png、console-1280.png（结论见 report.md 第 2.1 节）

## 4. 缺陷红转绿对照

- 执行 8 失败回执：`test-results/verification/20261129T142443Z-3453739008/verify.log` 含 1 处 AssertionError（nav-toggle-390 收起态静止外观）
- 执行 10 同旅程同阶段通过 → D-127-2 在原始 UI 层关闭；执行 6 TimeoutError（D-127-1）已于执行 8/10 复跑中消除

## 5. 归档副本（本 Run 目录内，已核验脱敏）

以下文件为执行 10 同版回执中已人工核验脱敏的证据副本，随本 Run 任务目录归档，供公开发布引用；内容与 `test-results/` 原件逐字节一致（state.json SHA256 `b317307b…7882` 两侧相同）。截图仅含一次性测试夹具的安全标识前缀（非秘密值），无凭据、无本机绝对路径。

- `qa/evidence/verify-20261129T143158Z-state.json`：门禁状态（版本、哈希、退出码、清理、依赖）
- `qa/evidence/console-390-collapsed.png`：390px 旅程结束态（「菜单」按钮收起白底）
- `qa/evidence/console-1280-desktop.png`：1280px 桌面（header 无「菜单」按钮、#124 竖线标记在位）

原始完整回执（verify.log、其余截图与 JSON）保留在 `test-results/verification/20261129T143158Z-3849856676/`，仅作内部证据引用，不进入发布归档清单。
