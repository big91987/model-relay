# Issue #204 独立验收报告：调用测试输入区字符数

- Run：`630477647d8c986667872e2c5e4308de`；节点 qa；执行 8；日期 2026-12-14
- 验收模式：局部增量验收（单一既有页面行为变更；按 AC-1～AC-3 完整核对，无平台发布级跨模块范围）
- 基线：main `3e94c263aa3ed90ccdd161bae7bf88b7decf135f`
- 候选：当前任务工作区（`git diff HEAD` 仅 `web/src/features/playground.tsx`、`web/tests/playground.test.tsx`；新增 `tests/browser/focus/playground.mjs` 与流程文档）
- 需求/设计：`docs/workflow/runs/630477647d8c986667872e2c5e4308de/requirements.md`、`design.md`
- 交接：`docs/workflow/runs/630477647d8c986667872e2c5e4308de/development/implementation.md`
- 结论：**验收通过（Go）**，无阻塞缺陷；交人工确认后进入后续流程。

## 1. 版本与证据一致性

| 项 | 证据 | 核对结果 |
| --- | --- | --- |
| 固定回归候选 | `test-results/verification/20261214T154451Z-1466438101/state.json`、`verify.log` | base `3e94c2…`；`source_before`/`source_after` 同为 `af1e9387…`，`source_unchanged=true`、`candidate_unchanged=true`；改动文件含 `web/src/features/playground.tsx`、`web/tests/playground.test.tsx`、`tests/browser/focus/playground.mjs`；回执生成时间 15:45Z（本地 23:45），晚于源码与测试最后修改时间（本地 23:41–23:43） |
| 架构/代码审查 | `harness-output/review.json`、`harness-output/architecture-disposition.json` | base `3e94c2…`，changed_paths 1（`web/src/features/playground.tsx`），`source_unchanged=true`，archcheck exit 0，`review_mode=incremental`，model 1/1 批次完成，findings 0、regressions 0、advisories 0、baseline_findings 0、unresolved 0 |
| 独立 QA 浏览器运行 | 本报告 §3，`qa/execution-8/evidence/browser-focus-output.txt` | 同一工作区候选，项目浏览器工具 `scope=focus` 重新构建/复用 console 产物（`console build up to date (60f7754e61cd)`）并在隔离真实 Go 安装 1280/390 运行；exit 0 |
| 依赖环境 | state.json `versions` / `dependency_receipt` | Go 1.27.4、Node v26.13.0、npm 11.20.0、Playwright 1.59.1、React 19.3.1、Vite 7.3.8、TypeScript 5.9.3、Chromium 147.0.7727.15 |

版本说明：tests 回执与代码审查均在 development 修改完成后、无后续源码变动的情况下执行；两份回执的 base 一致，工作区当前 diff 与回执列出的改动文件一致，未发现旧证据或版本失配。

## 2. 逐条验收（AC 原文、实际断言、反例检查、结论）

### AC-1 独立实时更新 —— 通过

**AC 原文（关键句）**：分别在系统提示词与消息输入区键入、粘贴、删除内容，对应计数随内容即时变化；清空任一输入区后该区计数显示 `0`；仅编辑系统提示词时消息计数不变，仅编辑消息时系统提示词计数不变；输入区正文与已有一切操作不受影响。

**实际断言与证据**：
- 组件测试（同版回执复核，`node-react-components: make console-test` 32 files / 219 tests，其中 `tests/playground.test.tsx` 44 tests 全部通过；`web/tests/playground.test.tsx:830-876`）：初始 `系统提示词字符数：0` / `消息字符数：0`；系统提示词输入 `abc` → 3 且消息仍 0；消息输入 `hello` → 5 且系统仍 3；消息删除为 `helo` → 4；系统清空 → 0 且消息仍 4；消息清空 → 0；textarea 正文保持；`fetchMock` 未被调用；发送按钮仍启用、消息 `required` 保留。
- 独立实测浏览器旅程（`scope=focus`，exit 0；`tests/browser/focus/playground.mjs:45-90`）：真实 Go 控制台 1280 与 390 各 59 checks 通过。初始 0/0；键入系统提示词 `系统草稿` → (4,0) 且正文原样；键入消息 `中😀A` → (4,3)；追加换行空格 → (4,5)；真实 InputEvent 粘贴 `粘贴😀文本` → (4,5) 且正文原样；全选 Backspace 删除 → (4,0) 且消息为空；单换行消息 → (4,1)；清空系统提示词 → (0,1)；清空消息 → (0,0)。
- 视觉核对：独立截图与研发前后截图均显示计数紧邻对应输入区下方，正文与既有按钮完整保留。

**反例检查**：若计数共用同一状态，会得到相同数字而非 (4,0)/(4,3)/(4,5)/(0,1)，断言失败；若需失焦才更新，键入后立即读取断言失败；若清空不清零，`0` 断言失败；若计数改写正文，`inputValue` 逐字断言失败。断言能区分错误实现。

**结论**：通过（断言覆盖键入、真实粘贴、删除、清空及两区双向独立）。

### AC-2 Unicode 码点计数与空白计入 —— 通过

**AC 原文（关键句）**：输入「中😀A」时该区计数显示 `3`；在同一内容后追加一个换行和一个空格时显示 `5`；仅输入空白或换行时按字符数显示非零值（如一个换行显示 `1`）；两个输入区遵循同一规则且互不串扰；未选择 Key、未发送请求即可查看。

**实际断言与证据**：
- 组件测试（同版回执复核，`web/tests/playground.test.tsx:878-905`）：未填 API Key 时消息输入 `中😀A` → `消息字符数：3`；追加 `\n ` → 5 且正文保留尾随空白；单独 `\n` → 1；系统提示词输入 `中😀A\n ` → 5 且消息仍 1；组合重音 `é` → 2（不合并字素簇）；`fetchMock` 未被调用。
- 独立实测浏览器旅程（`tests/browser/focus/playground.mjs:45-90,145`）：API Key 为空、未发送时 `中😀A` → 3；追加换行和空格 → 5 且正文值严格等于 `中😀A\n `；单换行 → 1；系统提示词 `系统😀` → 3（代理对按 1 码点计，而 UTF-16 长度会是 4），消息为 5，两区独立；整个旅程请求记录为 0，发送按钮保持启用。
- 视觉核对：独立截图 `qa-1280-counts.png`、`qa-390-counts.png` 显示系统提示词 `系统😀` 下为 `系统提示词字符数：3`、消息下为 `消息字符数：5`。

**反例检查**：若用 `String.length`，`中😀A` 得 4 且 `系统😀` 得 4，两处断言均失败；若裁剪首尾空白，`中😀A\n ` 得 3、单换行得 0，断言失败；若按字素簇合并，`é` 得 1，组件断言失败；若两区串扰，交叉计数断言失败。断言能区分错误实现。

**结论**：通过。

### AC-3 桌面与窄屏可读且编辑无副作用 —— 通过

**AC 原文（关键句）**：在 1280 与 390 视口下打开调用测试页；两个输入区的字符数均可见、可读且能明确区分归属；编辑输入或等待计数更新不会触发模型调用或后端写入，输入正文保持不变；既有发送条件、表单错误提示、导出 Markdown 的触发与输出不变；不存在新增长度上限或输入拦截。

**实际断言与证据**：
- 独立实测浏览器运行（项目浏览器工具 `scope=focus`，显式传入；exit 0，1280 与 390 各 59 checks、2 shots、`result=passed`；输出见 `qa/execution-8/evidence/browser-focus-output.txt`）：
  - 布局/可读性（`tests/browser/focus/playground.mjs:92-130`）：计数元素可见；计算字号 ≥ 10px；不透明且非透明颜色；`scrollWidth` 无裁切；占据可见区域；与对应 textarea 不重叠且位于其下方；位于下一标签上方不重叠；在 1280/390 视口内。文案包含归属名「系统提示词字符数：」「消息字符数：」，可区分。
  - 无副作用（`:132-147`）：等待 100ms 后请求记录为 0（监听所有非 GET/HEAD 请求、同源非 GET、网关 `/v1/chat/completions` 与 `/admin/api/workspace/playground/chat/completions`）；编辑后系统提示词仍为 `系统😀`、消息仍为 `中😀A\n `；消息 `required` 保留，清空后 `validity.valid=false`，恢复后 `valid`；发送按钮保持启用；两个 textarea 均无 `maxlength`；`aria-describedby` 分别关联 `call-system-count` / `call-message-count`。
  - 导出与表单错误（`:149-154` 及同版组件回执）：空会话点击「导出 Markdown」只显示「当前会话没有可导出的对话」且不创建下载、不触发请求，导出按钮可见；组件新增用例（`web/tests/playground.test.tsx:907-931`）验证缺 Key 时点发送显示「请先输入应用 API Key」且 `fetchMock` 未被调用；既有 `Playground 导出 Markdown` 组件用例（精确 Markdown 输出、Unicode/代码块逐字保留、流式/停止/失败状态导出快照）在 219 项全量组件测试中全部通过。
  - 独立截图（本人用 Read 打开检查）：`qa/execution-8/evidence/qa-1280-initial.png`、`qa-1280-counts.png`、`qa-390-initial.png`、`qa-390-counts.png`。初始显示两区 `0`；输入后显示 3 与 5；桌面与窄屏均清晰可读，无遮挡输入框或按钮，无横向溢出。
- 研发前后截图核对：`development/evidence/before-1280.png` / `before-390.png` 为基线 3e94c26 同场景（系统 `系统😀`、消息 `中😀A\n `、未填 Key、无计数元素），`after-1280.png` / `after-390.png` 为当前候选同场景并出现 `系统提示词字符数：3`、`消息字符数：5`；视图、主题、字段顺序与操作区一致，差异仅为新增计数行，与独立运行结果相符。未发现缺图或图文不符。
- 代码审阅：`web/src/features/playground.tsx:147-151` 新增纯函数 `Array.from(value).length`；`:610-630` 仅在两个 textarea 后新增 `<small>` 计数与 `aria-describedby`，未新增 state/effect/事件/定时器/请求，未改 `onChange`、校验、按钮与导出逻辑；未改样式文件、后端或接口。

**反例检查**：若文本过淡、被裁切、覆盖输入框或下一标签，布局断言与截图核对失败；若编辑触发任何写请求或网关请求，请求记录非 0 断言失败；若计数更新改写正文，`inputValue` 断言失败；若新增长度限制，`maxlength` 与 `validity` 断言失败；若导出输出被污染，既有导出用例的精确字符串断言失败。断言能区分错误实现。

**结论**：通过。

## 3. 固定回归与架构审查复核

- **固定回归（同版回执复核）**：`test-results/verification/20261214T154451Z-1466438101/state.json`、`verify.log`。
  - `make verify-change` 变更选组：`core`（format-check、vet、build，exit 0）、`node-lint`（make lint，exit 0）、`node-react-components`（make console-test，exit 0；verify.log:646-647 `32 passed`、`219 passed`）、`browser-focus-matched`（`go run ./tests/browser -focus tests/browser/focus/playground.mjs`，exit 0；1280/390 各 59 checks、2 shots 通过，verify.log:656-667）；`GATE_END exit=0 cancelled=false failed_commands=0`（verify.log:674）。`outside_rules` 为空。
  - `post_groups` 中真实供应商私有组均为 `not_run / private_config_absent`（未配置私有凭据，按项目规则跳过）；本题 AC 不依赖真实供应商调用。
- **架构/代码审查（同版回执复核）**：`harness-output/review.json`、`harness-output/architecture-disposition.json`：`architecture_model_status=no_findings`，findings 0、regressions 0、advisories 0、unresolved 0，archcheck exit 0，模型审查 1/1 批次完成；基线 findings 0，无待处理基线项。未发现包边界变化。

## 4. 发现、限制与残余风险

- **未发现缺陷或未验关键 AC**。无阻塞项返回研发。
- P3 观察（不阻塞、不影响 AC）：`web/src/features/playground.tsx` 新定义模块内 `characterCount`，与 `web/src/shared/format.ts` 已导出的同名同实现函数重复（该文件注释写明“Keeping the count here means no page re-implements it”）。行为一致且无副作用，建议后续可改为复用共享函数以消除重复；本轮不要求返工。
- 证据范围说明：真实浏览器旅程对消息区触发了真实 `paste` InputEvent；系统提示词区的粘贴未单独触发浏览器 paste 事件，但两区共用同一受控 textarea + `onChange` 机制，系统提示词区已有真实键入、清空（删除）与组件 change 断言，残余风险极低。
- 真实上游模型调用与导出下载的有内容路径由既有组件测试覆盖（精确输出断言），浏览器旅程覆盖空会话导出提示；本题不涉及真实供应商联调。
- 独立验证临时运行截图保留在被忽略的 `test-results/focus/playground-1280-UZfmw4/`、`test-results/focus/playground-390-r7Xdgb/`，本轮脱敏交付副本在 `qa/execution-8/evidence/`；未改动或覆盖已审候选的研发证据。

## 5. 结论

All three acceptance criteria (AC-1, AC-2, AC-3) pass with independent real-browser evidence on 1280 and 390 plus same-version component/automated-regression receipts and clean architecture review. **验收通过**，交人工确认；无需交回研发。
