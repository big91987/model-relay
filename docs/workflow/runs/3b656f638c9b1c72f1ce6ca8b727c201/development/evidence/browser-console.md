# 真实 Go 服务浏览器旅程（研发）

受控 MiniMax 夹具明确标注为测试上游，不是真实供应商证据。

| 视口 | 命令 | 结果 |
|---|---|---|
| 1280 | 项目浏览器 `run`（scope=1280） | `console-real-go-ui` passed；含 speech 建模型/授权/字符定价/Key 授权/音色/生成/下载/日志/失败 |
| 1440 | 项目浏览器 `run`（scope=1440） | passed（同上） |
| 390 | 项目浏览器 `run`（scope=390） | passed（同上，侧栏隐藏下的导航断言） |

三视口输出均含 `console-real-go-ui`、`console-theme`、`console-editor-interruption`、`console-faults` 通过；`BROWSER_CONSOLE width=<w> result=passed provider=controlled_http_not_supplier`。

截图（同主题跟随系统、同受控测试数据，来自各视口运行）：
- `speech-before-overview-1280.png`：基线 main `4fa636b`（schema 7），导航无“语音合成”。
- `speech-after-overview-1280.png`：候选导航新增“语音合成”。
- `speech-after-form-1280.png` / `speech-after-result-1280.png`：表单与生成结果。
- `speech-after-form-390.png`：390px 表单。
- `speech-after-result-1440.png`：1440px 结果。

复现：`make build` 后运行项目浏览器工具对应 scope，或 `go run ./tests/browser -quick -console-width=<w>`（需宿主允许 loopback 监听）。

## 第 2 轮架构返工后复验（执行 11）

- 触发：架构审查 F4 要求共享传输层不带页面专属头；`shared/api.ts` 改为 `request(..., extraHeaders?)`，`features/speech.tsx` 自持 `X-Console-Key-ID`。
- 命令：项目浏览器 `run`（scope=default，覆盖 1280/1440/390），2026-12-02T23:31:25Z–23:33:16Z。
- 结果：三视口 `console-real-go-ui` 全部 passed（含 speech 阶段：kind=speech 建模型、租户/Key 授权、字符定价、服务端音色、生成、试听/下载、调用日志关联）；`console-theme`、`console-editor-interruption`、`console-faults` 同轮通过；provider=`controlled_http_not_supplier`。
- 页面 DOM、文案与交互未变，截图沿用上方同版候选图。

## 独立 QA 返工后复验（执行 15）

- 触发：QA-1（受控音色空/失败/重试）、QA-5（after-overview 截图）、QA-6（日志详情费用一致）返工。
- 命令：项目浏览器 `run`，scope=1280 / 1440 / 390 分别执行，2026-12-03T00:23Z–00:25Z。
- 结果：三视口 `console-real-go-ui` 全部 passed；新增语音阶段：
  - `speech-voice-recovery-*`：受控 `get_voice` 空目录 → `上游未返回系统音色` 且无播放器；切到业务拒绝 → `上游鉴权失败` 可读；切回成功 → 音色选项恢复。
  - `speech-ledger-*`：同 Request ID 详情 `usage_characters`/`confirmed_characters`/`charge_entries` 字符、fee、cost 与合成响应一致，并打开“详情 / 核对”确认渲染同一费用。
  - output 标记：`diagnostics.speech_voice_recovery=true`、`diagnostics.speech_ledger_fee_match=true`。
- 截图已按当前候选重拍并覆盖 `speech-after-*.png`（导航含“语音合成”）。
- 受控夹具说明：`get_voice` 模式切换只存在于 `tests/browser/console.go` 测试上游，不是产品逻辑或真实供应商证据。

## 第 3 轮架构返工后复验（执行 18）

- 触发：架构审查 F1–F3（受理费用规则、清理默认归属、语音生命周期回读收敛）返工；页面无用户可见变化。
- 命令：项目浏览器 `run`，scope=1280 / 1440 / 390 分别执行，2026-12-03T00:50:46Z–00:52:49Z。
- 结果：三视口 `console-real-go-ui`、`console-theme`、`console-editor-interruption`、`console-faults` 全部 passed；`BROWSER_CONSOLE width=<w> result=passed provider=controlled_http_not_supplier`；各视口重新生成 `speech-form-*`/`speech-result-*` 截图并覆盖 `development/evidence/speech-after-*.png`。
- 复现：项目浏览器工具对应 scope（`serve=in-process-production-handler`、`schema=8`、`policy=controlled-loopback`）。
