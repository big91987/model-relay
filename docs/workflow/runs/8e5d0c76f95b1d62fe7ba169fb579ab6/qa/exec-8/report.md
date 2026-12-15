# 独立验收报告：调用测试一键清空待发消息，保留系统提示和已有对话（Issue #227）

- Run：`8e5d0c76f95b1d62fe7ba169fb579ab6`；节点 `qa`；执行 8；冻结工作流版本 40
- 候选基线：main `6f790a4ec19281ea6684947107fbbebb39f67ac9` + 工作区未提交候选（4 个修改文件：`web/src/features/playground.tsx`、`web/src/styles/app.css`、`web/tests/playground.test.tsx`、`tests/browser/focus/playground.mjs`）
- 候选源摘要：`1d3c351b31978094da0feb5a1571608baf0b53743b9d3fe28c5c5ce914170af5`（368 files），独立 `make dev-evidence` 复算结果与同版固定回归回执 `source_before` / `source_after` 完全一致（`evidence/source-evidence.json`）
- 结论：**通过**。AC-1～AC-3 均有当前候选的独立实测（组件定向测试 + 平台项目浏览器真实 Go 服务聚焦旅程）及同版固定回归回执证据；无阻塞项、无未验 AC。建议交人工确认（`qa_check`）。

## 0. 环境事实与验收范围

- 本轮只验证调用测试页消息草稿的「清空消息」增量行为与相邻不回归；服务端零改动，不涉及真实供应商。
- 固定回归回执（节点 tests，执行 6）：`test-results/verification/20261215T001744Z-1364282607`，`gate_exit=0`、`failed_commands=0`、`candidate_unchanged=true`、`source_unchanged=true`；本轮未重跑整套公共套件，只独立复验调用测试页定向入口。
- 独立实测全部在当前候选上执行，临时文件与日志放在工作区被 Git 忽略的 `test-results/qa/exec-8/`；`TMPDIR` 指向该子目录，未使用系统临时目录。未遇到沙箱阻断。

## 1. 验证口径与依据

| 材料 | 路径/回执 | 用途 |
| --- | --- | --- |
| 需求基线 | `docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/requirements.md` | AC-1～AC-3 原文、范围与验证口径 |
| 设计 | `docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/design.md` | 原生按钮禁用策略、仅本地 `setMessage('') + focus`、不触碰其他状态 |
| 研发实施记录 | `docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/development/implementation.md` | 改动摘要、AC 用例映射、before 基线失败说明 |
| 固定回归回执（同版） | `test-results/verification/20261215T001744Z-1364282607` | 4 个选中组全部通过、源未变化；`evidence/fixed-regression-summary.txt` |
| 代码审查回执（执行 7） | `architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`source_unchanged=true`、`tool_exit_codes.archcheck=0`、`changed_paths=1` | 架构结论与零回归发现 |
| 独立实测 | `evidence/vitest-playground.log`、`evidence/vitest-gap.log`、`evidence/browser-focus.txt`、`evidence/qa-*.png` | 当前候选组件定向、缺口补验、真实 Go 浏览器聚焦旅程与截图 |

固定回归选中并全部通过：`core`（format-check / vet / build）、`node-lint`（`make lint`）、`node-react-components`（`make console-test` → 36 files / 252 tests passed）、`browser-focus-matched`（`playground.mjs` 1280/390 各 100 checks / 2 shots passed）；`GATE_END exit=0 failed_commands=0`，`source_unchanged=true`。`REAL_*` 私有供应商组因 `private_config_absent` 未运行，本期明确无需真实供应商，不构成缺口。

## 2. 逐项 AC 核验

### AC-1 原文
> 有未发送内容时可用键盘和鼠标清空整段消息，包括换行、空白和表情。清空后计数归零，焦点回到消息框。空内容时操作不可用或隐藏，重新输入后能再次使用。

**实际断言与证据**
- 独立组件测试（当前候选，`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/playground.test.tsx` → 1 file / 46 tests passed，`evidence/vitest-playground.log`）：新增用例 `清空混合草稿、计数归零并恢复焦点，空草稿禁用、重新输入恢复` 断言初始 `disabled=true`、`type=button`、`aria-controls=call-message`；输入 `中😀A\n ` 计数为 5 后可清空；鼠标 `click` 后 `value=''`、计数 `消息字符数：0`、`document.activeElement === messageInput`、按钮禁用；随后直接输入「继续」计数 2 且按钮恢复可用；纯空白 `\n ` 同样可清空；`userEvent` 键盘 Enter 与 Space 均清空、计数归零、焦点回消息框。系统提示词及其计数不受影响。
- 独立真实浏览器旅程（平台项目浏览器 `scope=focus`，当前候选真实 Go 服务，`evidence/browser-focus.txt`）：1280 与 390 各 100 项断言 passed。断言空草稿时「清空消息」禁用且 `aria-controls=call-message`；输入 `中😀A\n ` 后可用；鼠标点击后输入框为空、计数 0、`document.activeElement.id === 'call-message'`、按钮禁用；在已聚焦的消息框直接继续输入「继续」后计数 2、按钮恢复可用；再次输入 `键盘😀\n` / `空格😀` 后聚焦按钮按 Enter / Space 均清空、计数 0、焦点回消息框并回到禁用。
- 独立缺口补验（`evidence/vitest-gap.log`，2 用例通过；源码夹具见 `evidence/gap-verification.test.tsx.txt`）：从消息框按 `userEvent.tab()` 实际键盘 Tab 可到达「清空消息」按钮，按 Enter 清空后焦点回消息框，验证按钮不仅可用程序化 focus 触发，也处于正常 Tab 顺序。
- 实现核对：`web/src/features/playground.tsx` 中原生 `<button type="button" aria-controls="call-message" disabled={message === ''}>` 在 `onClick` 中仅 `setMessage('')` 与 `messageRef.current?.focus()`，计数由既有 `characterCount(message)` 派生。

**反例检查**：若只删除非空白字符或只清一部分，`中😀A\n ` 清空后 `value === ''` 断言失败；若清空后未聚焦，`activeElement` 断言失败；若空草稿仍可点击或重新输入后不恢复，`isDisabled()` 断言失败；若计数未归零，`消息字符数：0` 断言失败。**通过。**

### AC-2 原文
> 清空操作只影响当前草稿。系统提示词、模型和发送选项、已完成对话、清空对话及导出行为保持，不能触发表单提交、模型调用或额外写请求。

**实际断言与证据**
- 独立组件测试新增用例 `只清空当前草稿，保留系统提示词、参数与已完成轮次，不提交也不发请求`：设置系统提示词「保留系统提示词」、模型 `chat-a`、温度 `0.7`、最大输出 `128`、SSE 流式勾选并完成一轮对话后，输入草稿 `待发草稿 😀\n`（计数 7）并点击清空；断言消息空、计数 0、焦点回消息框、`#call-form` 的 `submit` 监听器未被调用、系统提示词/模型/温度/最大输出/SSE 勾选/已完成轮次文本与轮次数均保持、`fetchMock` 调用次数仍为 1、`notice` 未调用；随后导出 Markdown 仍包含已完成轮「第一轮问题 / 第一轮答复」且无新增 fetch；清空后直接提交表单仍显示「请输入消息」且无新增 fetch；点击「清空对话」仍只重置轮次并保留系统提示词、模型与参数。
- 独立缺口补验（`evidence/vitest-gap.log`）：
  - 清空后应用 API Key 输入值仍为 `sk-qa-key`，系统提示词、模型、温度、最大输出、流式选项不变；`Storage.prototype.setItem` 未被调用，`fetch` 未被调用（覆盖需求基线中「Key」与「不写浏览器存储」边界）。
  - 流式轮次进行中（轮次 `data-status=pending`，停止按钮可用、发送与清空对话禁用）输入新草稿并点击清空：草稿清空、计数 0、焦点回框，在途轮仍为 1 个且 `pending`、原文保留，停止按钮仍可用、发送与清空对话仍禁用，`fetch` 仍只调用 1 次，Key/模型/系统提示词/流式选项保持；随后流正常完成显示答复，页面仍无额外请求（覆盖需求基线中「进行中的轮次与相关按钮状态」边界）。
- 独立真实浏览器旅程（1280/390 各 100 checks passed）：清空全程监听收集器 `requests` 为空 `[]`（含非 GET 写请求与网关路径），清空后系统提示词仍为「系统😀」、发送按钮仍可用、既有空会话「导出 Markdown」提示与不创建下载断言保留；旅程原有发送必填约束、无长度限制、`aria-describedby` 关联断言保留。
- 服务端零改动：diff 仅涉及上述 4 个前端/测试/样式文件，未改 Go 服务端或 API；`exportMarkdown`、`resend`、清空对话、发送校验与上下文组装代码均未修改。

**反例检查**：若清空按钮缺少 `type="button"` 触发表单提交，组件用例 `submitSpy.not.toHaveBeenCalled()` 与其后直接提交才出现「请输入消息」的断言、`fetchMock.toHaveBeenCalledTimes(1)` 会失败；若清空重置系统提示词/选项/完成轮，对应 `value` / `checked` / 轮次断言失败；若清空写入存储或发额外请求，`setItem` / `fetch` 断言失败；若清空中止在途流或影响按钮状态，`pending` 状态与按钮可用性断言失败。**通过。**

### AC-3 原文
> 在桌面和窄屏上入口清楚且不遮挡计数和原有操作。无需修改服务端。

**实际断言与证据**
- 独立真实浏览器旅程在 1280 与 390 两宽度分别断言（各 100 checks passed）：有值时「清空消息」可见、`width/height > 0`、完全位于视口内（`x >= -1 && right <= width + 1`）、`document.elementFromPoint` 命中按钮本身（未被遮挡）、与计数 `#call-message-count`、消息框、温度标签以及发送/清空对话/导出 Markdown 三个原有按钮均无矩形重叠；发送、清空对话、导出 Markdown 仍可见。既有计数断言保留：计数字号可读、颜色可见、未被裁切、位于输入框下方、位于下一个标签上方且不溢出视口。
- 独立 QA 当前候选截图已逐张打开核对：`evidence/qa-1280-empty-disabled.png` / `qa-390-empty-disabled.png` 为草稿为空状态，「清空消息」显示在计数行右侧（390 下与计数同行、不遮挡），按钮禁用样式变淡；`evidence/qa-1280-draft.png` / `qa-390-draft.png` 为草稿 `中😀A\n ` 状态，按钮可用、样式与页面现有按钮一致，计数「消息字符数：5」与原有按钮位置/可用性未弱化。
- 研发交付的前后截图已逐张打开核对：`development/evidence/before-notice-1280.png` / `before-notice-390.png`（基线 `6f790a4`，同状态无「清空消息」入口）与 `after-notice-1280.png` / `after-notice-390.png`（当前候选同场景出现「清空消息」，1280 右对齐计数行、390 与计数同行不溢出）和基线、候选、场景一致；研发旧证据未被修改。
- 样式实现仅新增 `.call-message-meta{display:flex;flex-wrap:wrap;justify-content:space-between;align-items:center;gap:8px}`，沿用现有全局按钮与 `<small>` 样式，不改变 `.actions` 原按钮组布局。

**反例检查**：若入口被隐藏、移出视口、被其他元素覆盖、或与计数/温度标签/既有按钮重叠，`isVisible`、视口范围、`elementFromPoint` 与矩形相交断言会失败；若计数被挤压裁切或脱离原位置，既有计数布局断言会失败；若 390 宽度下溢出，视口范围与计数视口断言失败。**通过。**

## 3. 相邻行为、回归与架构

- 相邻行为：除调用测试页外无产品代码改动；组件全量 `make console-test`（36 files / 252 tests）与 `playground.test.tsx` 既有「输入字符数」「清空对话只重置轮次，保留 Key、模型与参数」「不写入浏览器存储」「导出 Markdown」等用例在同版固定回归与独立定向运行中均通过。
- 测试覆盖说明：历史状态（已完成轮次、导出、参数保留、在途轮与不写存储）按任务要求由组件层覆盖；浏览器层覆盖桌面/窄屏入口可见不遮挡与鼠标/键盘清空、计数与焦点；服务端无改动无需新增 Go 用例与 `tests/change-rules.json` 规则。
- 架构：设计确认仅改 `console-features` 内单页局部行为与样式，无新模块边界或 `architecture.json` 变更；代码审查回执 `architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`tool_exit_codes.archcheck=0`、`source_unchanged=true`。无架构差异，不存在主干盘点失败。

## 4. 失败与未验项

- 失败：无。
- 未验 AC：无。
- 覆盖边界说明：真实供应商调用不在本期范围（`REAL_*` 私有组 `private_config_absent`）；浏览器旅程仅在无真实调用的会话中验证，已完成轮次/导出/在途流与存储隔离由当前候选组件层独立实测覆盖。
- 临时夹具归档：QA 缺口补验源码以纯文本归档为 `evidence/gap-verification.test.tsx.txt` 与 `evidence/vitest.config.ts.txt`；复跑时分别恢复为工作区 `test-results/qa/exec-8/gap.test.tsx` 与 `test-results/qa/exec-8/vitest.config.ts`，在仓库根目录执行 `TMPDIR="$PWD/test-results/qa/exec-8/tmp" ./node_modules/.bin/vitest run --config test-results/qa/exec-8/vitest.config.ts`（测试内相对导入路径依赖该恢复位置）。

## 5. 交付产物

- 报告：`docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/qa/exec-8/report.md`
- 证据（同目录 `evidence/`）：`vitest-playground.log`、`vitest-gap.log`、`browser-focus.txt`、`fixed-regression-summary.txt`、`source-evidence.json`、`gap-verification.test.tsx.txt`、`vitest.config.ts.txt`、`qa-1280-empty-disabled.png`、`qa-1280-draft.png`、`qa-390-empty-disabled.png`、`qa-390-draft.png`
