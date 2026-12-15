# 【产品功能】调用测试可重新生成最后一轮回答并在版本间切换

以前在调用测试页成功得到回答后，想比较同一问题的不同结果只能重新发送，模型会看到上一版回答，继续追问也难判断该用哪个上下文。现在可以对最后一轮完整成功的回答重新生成，保留原版并在多个版本间切换、核对请求标识，再基于选定版本继续提问或导出 Markdown。

Closes #238

## 改了什么

- **重新生成入口与请求规则**：仅当最后一轮存在完整成功的回答且当前配置可发起请求时，在调用测试页提供「重新生成最后一轮」。按钮旁明确提示这会发起新的独立调用、按实际请求计量且不会自动重试。请求使用该轮原问题、此前各轮当时选定的回答和该轮原系统提示快照，不放入待替换回答、其他备选、当前系统输入或未发送草稿；每次生成新的幂等键。沿用原有 Key 与模型授权规则，选择已有 Key 时会重新读取 Key 列表，Key 不可用或模型无授权时在本地明确说明并阻止发送，不调用网关。
- **普通与 SSE 版本保留、切换**：普通响应和 SSE 均支持重新生成。原回答始终保留，新版仅在完整成功后追加并自动选中；发送或重新生成期间不能重复触发。版本区显示「第 X 版 / 共 Y 版」及上一版/下一版按钮，正文、请求 ID、用量和「查看同 Request ID 日志」目标随所选版本同步。切换只改变本地选择，不发起推理请求。
- **追问与导出**：基于某版继续追问时，请求只携带所选回答一次；下一轮创建后，上一轮选择固定为「（已固定）」并移除切换控件。Markdown 导出只包含当前可见且被选中的对话，不含未选中的备选、密钥或失败片段。
- **失败、中断与隔离**：受控上游失败、SSE 流中断或主动停止时，保留原版本、原选中状态和输入框草稿；不完整回答不进入版本、上下文或导出，也不自动重发。清空对话、离开页面、切换租户沿用原隔离规则，晚到结果不会进入新会话。失败后可手动再次点击重新生成恢复。
- **范围**：仅修改调用测试页前端与样式尾部追加，并新增受控上游测试夹具/聚焦旅程；未改服务端、API、权限、`web/src/features/playground-export.ts`、`tests/change-rules.json` 或 `architecture.json`，不增加服务端聊天历史或跨会话存储。涉及文件：`web/src/features/playground.tsx`、`web/src/styles/app.css`、`web/tests/playground.test.tsx`、`tests/browser/focus.go`、`tests/browser/focused.mjs`、`tests/browser/focus/playground.mjs`（修改），`tests/browser/focus_upstream.go`、`tests/browser/playground-fixture.mjs`（新增测试夹具）。

## 如何验证

### 可复现步骤

1. 通过标准入口 `make dev-console` 启动控制台，打开「调用测试」页，配置可用的 Key 与模型（本轮验证使用测试进程内的受控 loopback 上游，不调用真实供应商）。
2. 发送一个问题并等待完整成功，分别勾选/取消「SSE 流式」各验证一次；点击「重新生成最后一轮」，确认出现新版本并显示版本位置，用上一版/下一版核对正文与请求 ID。
3. 选定一版后继续追问并导出 Markdown；再让受控上游返回非 2xx、中途断开 SSE 或主动停止，确认原版、草稿和请求标识保留，失败片段不进入版本、后续请求或导出。
4. 在重新生成未完成时清空对话、离开页面或切换租户，确认原结果不会出现在新会话。

### 实际执行结果

- **组件测试**：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/playground.test.tsx` → 1 个文件、55 项顶层用例通过（独立 QA 复跑一致，见 [component-tests.log](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/qa/8/component-tests.log)）。
- **类型检查**：`./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` → exit 0（[typecheck.log](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/qa/8/typecheck.log)）。
- **真实 Go 控制台 + 受控上游浏览器聚焦旅程**：项目浏览器工具 `scope=focus`（等价 `make browser-focus`）在 1280 与 390 宽度下各 **276 checks、4 shots、exit 0**；独立 QA 在同一候选上复跑结果一致（[qa-focus-output.log](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/qa/8/qa-focus-output.log)）。
- **独立 QA 补充定向旅程**：在 1280 与 390 宽度下各 **68 checks、1 shot、exit 0**，补验多轮追问后对第 2 轮重新生成的精确请求体、连续追问固定、多轮导出、忙碌时重复触发仅一次、非法温度零请求及延迟结果切换租户不串入（临时旅程已归档为 [qa_verify.mjs.txt](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/qa/8/qa_verify.mjs.txt)，输出见 [qa-gap-journey-output.log](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/qa/8/qa-gap-journey-output.log)）。
- **同版固定回归回执复核（未逐项重跑）**：候选源码摘要 `working_tree_sha256=3c89a45bf3341db93f6d97295bc9ddb4fb69705b6d71506e5cc9a7243ef80375`（`make dev-evidence`，[source-evidence.json](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/qa/8/source-evidence.json)）。`test-results/verification/20261215T123815Z-2155546581/` 中 `gate_exit=0`、`source_unchanged=true`、`failed_commands=0`，覆盖 format-check、vet、build、`go test -race -count=1 ./tests/browser`、Node 测试、lint、`make console-test`（36 文件 / 264 用例通过，含调用测试页 55 用例）、三宽度公共控制台旅程（含既有调用测试页回归）与聚焦旅程。回执副本见 [fixed-gate-state.json](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/qa/8/evidence/fixed-gate-state.json) 与 [fixed-gate-verify.log](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/qa/8/evidence/fixed-gate-verify.log)。
- **代码与架构审查回执**：exit 0，`advisories=0`、`regressions=0`、`unresolved=0`、`architecture_model_status=no_findings`、`archcheck=0`。
- **独立 QA 结论**：AC-1～AC-4 在当前候选上通过，无产品缺陷（P0–P3 均为 0），无回归。完整断言、反例与证据见 [验收报告](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/qa/8/acceptance-report.md)。

## 改动前后

截图版本：改动前为 `HEAD daab198`，改动后为候选（`HEAD daab198` + 本次工作树改动）；均由研发交付并经独立 QA 核对与基线/候选实际操作一致。界面均为浅色主题（顶部主题选择「跟随系统」），测试数据来自本地临时租户与受控测试上游（模型名、租户名带 `Focus Playground` 标识；密钥输入框由测试脚本以洋红色遮罩，不含真实凭据）。

| 场景 | 视口 | 改动前 | 改动后 | 测试数据 |
|---|---|---|---|---|
| 原有调用测试页初始空态（回归对照） | 1280 | ![改动前 1280 初始态](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/before-1280-1.png?raw=true) | ![改动后 1280 初始态](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/after-1280-1.png?raw=true) | 全部租户、手工输入 Key、空白表单；该场景未调用模型，不触发新增功能，改动前后一致 |
| 输入区字符数与清空消息（既有行为） | 1280 | ![改动前 1280 输入区](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/before-1280-2.png?raw=true) | ![改动后 1280 输入区](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/after-1280-2.png?raw=true) | 同上，检查系统提示词/消息字符数与「清空消息」 |
| 原有调用测试页初始空态（回归对照） | 390 | ![改动前 390 初始态](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/before-390-1.png?raw=true) | ![改动后 390 初始态](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/after-390-1.png?raw=true) | 全部租户、空白表单，未调用模型，改动前后一致 |
| 输入区字符数与清空消息（既有行为） | 390 | ![改动前 390 输入区](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/before-390-2.png?raw=true) | ![改动后 390 输入区](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/after-390-2.png?raw=true) | 同上，390 宽度下输入区换行与清空行为 |
| 重新生成成功与版本切换 | 1280 | 无同场景改动前截图（旧测试夹具无受控上游，无法完成模型轮次；修前旅程按预期失败） | ![改动后 1280 版本切换](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/after-1280-versions.png?raw=true) | 租户/模型 `focus-chat-1280-1797338245552`；问题 `focus normal question 1280 [a=alpha]`；系统字段已改为 `focus edited system 1280`、草稿为 `focus unsent draft 1280`；当前第 2 版 `controlled alpha reply 2`，可切换上一版；显示独立调用与计量提示 |
| 重新生成失败保留原版与草稿 | 1280 | 无同场景改动前截图（同上） | ![改动后 1280 重新生成失败](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/after-1280-failure.png?raw=true) | 模型 `focus-chat-1280-1797338245552`；问题 `focus fail question 1280 [a=fail] [focus error-second]`；草稿 `focus fail draft 1280`；受控上游返回 502 `upstream_rejected`，仍为第 1 版 `controlled fail reply 1`，显示失败请求 ID |
| 重新生成成功与版本切换 | 390 | 无同场景改动前截图（旧测试夹具无受控上游，无法完成模型轮次；修前旅程按预期失败） | ![改动后 390 版本切换](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/after-390-versions.png?raw=true) | 模型 `focus-chat-390-1797338245566`；问题 `focus normal question 390 [a=alpha]`；系统字段已改为 `focus edited system 390`、草稿为 `focus unsent draft 390`；当前第 2 版 `controlled alpha reply 2`，390 宽度无横向溢出 |
| 重新生成失败保留原版与草稿 | 390 | 无同场景改动前截图（同上） | ![改动后 390 重新生成失败](https://github.com/big91987/model-relay/blob/workflow/907a2a3509c26e6d8763bcc53da289a8/docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/after-390-failure.png?raw=true) | 模型 `focus-chat-390-1797338245566`；问题 `focus fail question 390 [a=fail] [focus error-second]`；草稿 `focus fail draft 390`；受控上游返回 502 `upstream_rejected`，仍为第 1 版 `controlled fail reply 1` |

## 说明与限制

- **测试上游与真实供应商**：全部请求发往测试进程内受控 loopback 上游（仅测试二进制经准入），未调用任何真实供应商、未产生外部费用；固定回归中的私有真实供应商组按预期 `not_run(private_config_absent)`，不属于本任务范围。
- **测试范围**：本轮新增聚焦网页旅程与组件用例；未新增服务端行为。QA 补充定向旅程归档为文本证据，未并入长期聚焦旅程。
- **残余低风险（不阻塞）**：选择已有 Key 路径下「Key 列表读取失败」的阻止分支经源码核对，未单独浏览器注入（Key 撤销、模型授权撤销均有实测/组件覆盖）；退出登录按钮未单独操作，离开页面与切换租户的卸载隔离已覆盖。390 宽度 QA 补充全页截图存在 Playwright 密码掩码层位置偏移（输入框仅圆点，无明文密钥），390 主要视觉证据以上述研发修后截图与 QA 聚焦截图为依据。
- **环境限制**：独立 QA 的 Bash 沙箱禁止本地端口监听，网页实测通过项目浏览器工具完成；Go `tests/browser` 包级竞态测试以同版固定回归回执复核。
- **待确认事项**：无阻塞待确认项；无已知产品缺陷或回归。
