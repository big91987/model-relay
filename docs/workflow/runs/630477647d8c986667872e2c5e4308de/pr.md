# 【产品功能】在调用测试输入区分别显示消息和系统提示词字符数

调试长提示词时，此前需要把文本复制到外部工具才能知道长度，而且系统提示词与用户消息容易混淆。现在调用测试页的两个输入区会分别实时显示各自本地草稿的 Unicode 码点字符数，无需填写 Key 或发送请求即可查看，不改输入正文、发送条件与导出行为。

Closes #204

## 改了什么

- `web/src/features/playground.tsx`
  - 新增模块内纯函数 `characterCount(value) = Array.from(value).length`，按 Unicode 码点计数，保留空格与换行，不做字素簇合并。
  - 在 `#call-system` 与 `#call-message` 两个 textarea 下方分别显示 `<small id="call-system-count">系统提示词字符数：N</small>`、`<small id="call-message-count">消息字符数：N</small>`，并通过 `aria-describedby` 与各自输入区关联；计数直接由既有 `system` / `message` 状态渲染派生，无新增 state、effect、事件、定时器或请求。
  - 既有 label 文案、字段顺序、`id`、`data-sensitive`、`required`、`onChange`、发送校验、清空/重发/停止及 #169 导出 Markdown 逻辑均未改动；未改样式文件、`playground-export.ts`、后端或 `architecture.json`。
- `web/tests/playground.test.tsx`：新增 `Playground 输入字符数` 3 个组件用例，覆盖初始/输入/粘贴/删除/清空、两区独立、Unicode 码点与空白计数、发送校验与导出保留。
- `tests/browser/focus/playground.mjs`：新增调用测试页聚焦真实 Go 控制台旅程，在 1280 与 390 视口验证上述行为与可读性。

## 改动前后

版本说明：改动前为基线 main `3e94c263aa3ed90ccdd161bae7bf88b7decf135f` 构建，改动后为当前工作区候选构建；截图为浅色主题，未填 API Key、未发送请求，测试数据为系统提示词 `系统😀`、消息 `中😀A\n `（末尾换行与空格）。

| 视口 | 改动前（基线） | 改动后（候选） |
| --- | --- | --- |
| 1280×900 | ![改动前 1280](https://github.com/big91987/model-relay/blob/workflow/630477647d8c986667872e2c5e4308de/docs/workflow/runs/630477647d8c986667872e2c5e4308de/development/evidence/before-1280.png?raw=true) | ![改动后 1280](https://github.com/big91987/model-relay/blob/workflow/630477647d8c986667872e2c5e4308de/docs/workflow/runs/630477647d8c986667872e2c5e4308de/development/evidence/after-1280.png?raw=true) |
| 390×900 | ![改动前 390](https://github.com/big91987/model-relay/blob/workflow/630477647d8c986667872e2c5e4308de/docs/workflow/runs/630477647d8c986667872e2c5e4308de/development/evidence/before-390.png?raw=true) | ![改动后 390](https://github.com/big91987/model-relay/blob/workflow/630477647d8c986667872e2c5e4308de/docs/workflow/runs/630477647d8c986667872e2c5e4308de/development/evidence/after-390.png?raw=true) |

基线截图无计数元素；候选截图中两个输入区下方分别显示 `系统提示词字符数：3` 与 `消息字符数：5`，桌面与窄屏均清晰可读、不遮挡输入框与操作按钮。独立 QA 在同场景复核并查看独立截图（[1280 初始](https://github.com/big91987/model-relay/blob/workflow/630477647d8c986667872e2c5e4308de/docs/workflow/runs/630477647d8c986667872e2c5e4308de/qa/execution-8/evidence/qa-1280-initial.png?raw=true)、[1280 计数](https://github.com/big91987/model-relay/blob/workflow/630477647d8c986667872e2c5e4308de/docs/workflow/runs/630477647d8c986667872e2c5e4308de/qa/execution-8/evidence/qa-1280-counts.png?raw=true)、[390 初始](https://github.com/big91987/model-relay/blob/workflow/630477647d8c986667872e2c5e4308de/docs/workflow/runs/630477647d8c986667872e2c5e4308de/qa/execution-8/evidence/qa-390-initial.png?raw=true)、[390 计数](https://github.com/big91987/model-relay/blob/workflow/630477647d8c986667872e2c5e4308de/docs/workflow/runs/630477647d8c986667872e2c5e4308de/qa/execution-8/evidence/qa-390-counts.png?raw=true)），确认初始 0/0、输入后 3/5 且无遮挡。

## 如何验证

人工复现步骤：

1. 打开已登录控制台的调用测试页，不填写 API Key、不发送请求。
2. 分别在「系统提示词（可留空）」与「消息」输入区键入、粘贴、删除；对应输入区下方的计数即时更新，清空后回到 `0`，另一输入区计数不变。
3. 在消息区输入 `中😀A` 应显示 `3`；追加一个换行和一个空格后显示 `5`；仅输入一个换行显示 `1`。
4. 在 1280 与 390 视口确认两处计数与归属文案清晰可读；编辑过程中网络面板无模型调用或后端写入请求，正文不变，发送必填约束与「导出 Markdown」行为不变。

实际执行结果（版本：基线 main `3e94c263aa3ed90ccdd161bae7bf88b7decf135f`，候选为当前工作区；Go 1.27.4、Node v26.13.0、npm 11.20.0、Playwright 1.59.1、React 19.3.1、Vite 7.3.8、TypeScript 5.9.3、Chromium 147.0.7727.15）：

- **固定回归 `make verify-change`**：回执 `test-results/verification/20261214T154451Z-1466438101`，`source_unchanged=true`、`candidate_unchanged=true`。
  - `core`（`make format-check`、`make vet`、`make build`）通过。
  - `node-lint`（`make lint`）通过。
  - `node-react-components`（`make console-test`）通过：顶层测试文件 **32/32** 通过，测试用例 **219/219** 通过（其中 `tests/playground.test.tsx` 44 项通过）。
  - `browser-focus-matched`（`go run ./tests/browser -focus tests/browser/focus/playground.mjs`）通过，exit 0：1280 与 390 视口各 **59 checks / 2 shots**，`result=passed`。
  - `GATE_END exit=0 cancelled=false failed_commands=0`；`outside_rules` 为空。真实供应商私有组均为 `not_run`（`private_config_absent`），本题 AC 不依赖真实供应商调用。
- **架构/代码审查**（`harness-output/review.json`）：模型审查 1/1 批次完成，findings 0、regressions 0、advisories 0、unresolved 0，archcheck exit 0，包边界无变化。
- **独立 QA 验收**：通过（Go），无阻塞缺陷，详见 [QA 报告](https://github.com/big91987/model-relay/blob/workflow/630477647d8c986667872e2c5e4308de/docs/workflow/runs/630477647d8c986667872e2c5e4308de/qa/execution-8/report.md) 与 [浏览器运行输出](https://github.com/big91987/model-relay/blob/workflow/630477647d8c986667872e2c5e4308de/docs/workflow/runs/630477647d8c986667872e2c5e4308de/qa/execution-8/evidence/browser-focus-output.txt)。QA 使用项目浏览器工具显式 `scope=focus` 复跑，exit 0，1280/390 各 59 checks、2 shots；逐条反例核对确认 AC-1（键入、真实粘贴、删除、清空、两区独立）、AC-2（`中😀A`→3、追加换行空格→5、单换行→1、无 Key 无请求）、AC-3（双视口可读、编辑零请求、正文不变、`required`/`maxlength`/发送条件与导出保留）均通过。

## 说明与限制

- 计数仅针对本地草稿按 Unicode 码点统计，空格、换行与 Emoji 代理对均计 1，组合字形不合并；不估算 Token 或费用，不新增输入长度限制，不发送或持久化数据。
- 非阻塞观察（P3）：`web/src/features/playground.tsx` 新增的局部 `characterCount` 与 `web/src/shared/format.ts` 已导出同名同实现函数重复，行为一致，本次不阻塞合入，后续可复用共享函数。
- 残余覆盖说明：真实浏览器旅程对消息区触发了真实 `paste` 事件；系统提示词区的粘贴未单独触发浏览器 paste，但两区共用同一受控 textarea + `onChange` 路径，系统提示词区已有真实键入、清空与组件 change 断言，风险极低。导出 Markdown 的有内容路径由既有组件精确输出断言覆盖，浏览器旅程覆盖空会话导出提示。
- 未执行真实供应商联调（私有配置缺失，项目回归中对应组 `not_run`），本题验收不依赖真实供应商。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
