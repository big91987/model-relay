# Issue #238 研发实现记录

- Run：`907a2a3509c26e6d8763bcc53da289a8`；节点 development；日期 2026-12-15
- 依据：`docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/design.md`（Ready for Development，AC-1～AC-4）
- 范围：仅前端调用测试页、样式尾部追加与聚焦浏览器测试夹具；未改服务端、权限、API、`web/src/features/playground-export.ts`、`tests/change-rules.json` 或 `architecture.json`。

## 改动

### 产品代码

- `web/src/features/playground.tsx`
  - `Round` 扩展为 `systemPrompt` 快照、`versions: AnswerVersion[]`、`selected` 与 `attempt`（最近一次未形成版本的 `initial`/`regenerate` 尝试）；`roundStatus` 在有版本时保持 `complete`，初始轮无版本时沿用 `pending/failed/stopped`。
  - 抽出共享配置校验（`basicConfigIssue`/`paramsConfigIssue`）、请求构造（地址、头部、新 `Idempotency-Key`、body）与统一执行器 `executeRequest`（普通/SSE、大小上限、错误分类、停止、用量与 Request ID）；`send` 与 `regenerate` 共用，只有完成后的提交目标不同。
  - 重新生成入口仅在最后一轮存在完整版本时渲染；配置不适用时按钮禁用并显示原因；常驻提示说明会发起新的独立调用并按实际请求计量、不自动重试。请求使用目标轮原问题、目标轮 `systemPrompt` 快照、此前各完成轮当前所选版本（每轮一次），不含目标轮原回答/其他版本/当前系统输入/消息草稿；每次生成新幂等键并沿用现有端点与鉴权头。
  - 选择已有 Key 路径在重新生成前重读当前租户 Key 列表：读取失败、Key 不可用或模型不在 `chat_models` 时更新状态、清空失效选择/模型并明确阻止，不调用网关。
  - 版本 UI 显示 `第 X 版 / 共 Y 版`；最后一轮版本数大于 1 时提供上一版/下一版（边界与 busy 禁用，切换只改本地 `selected` 并同步正文、meta 请求 ID/用量与详情目标）；旧轮在追问轮创建后显示 `（已固定）` 并移除切换控件。
  - 重新生成进行中保留原版本，仅显示“正在重新生成…完整成功前不会替换当前版本。”；成功才追加并自动选中；失败/停止仅记录 `attempt` 错误/停止提示，不创建版本、不改选中、不自动重发、不读写输入草稿；初始轮既有流式片段、失败/停止导出与重发保持原行为。
  - 导出调用方按轮映射：有版本轮只取 `versions[selected]`；无版本初始轮沿用既有片段/状态映射。`playground-export.ts` 未改。
- `web/src/styles/app.css`：末尾追加简单单类选择器 `.call-regenerate`、`.call-regenerate-blocked`、`.round-versions`、`.round-version-label`、`.round-regenerate-status`、`.round-regenerate-error`，未改既有规则。

### 测试夹具与用例

- `web/tests/playground.test.tsx`：追加 9 个组件用例（55 项全部通过）。
- `tests/browser/focus_upstream.go`：聚焦浏览器测试进程内的隔离受控 loopback chat 上游（仅测试二进制，经 `TestAuthority` 准入），记录派发体/请求头并提供 `/test/facts`，按消息标记脚本化普通/SSE 成功、非 2xx 失败、SSE 中断、挂起、延迟以及每内容计数。
- `tests/browser/focus.go`：每个聚焦视口启动上述受控上游，把 authority 交给 `startConsoleUI`，通过 `RELAY_FOCUS_UPSTREAM` 暴露地址。
- `tests/browser/focused.mjs`、`tests/browser/playground-fixture.mjs`：向旅程暴露 `upstream` 与 `seedPlayground`，用管理 API 在独立临时库中创建可调用租户/模型/Key 及第二个租户。
- `tests/browser/focus/playground.mjs`：保留原字符数/清空消息检查，追加连续真实网页操作与上游实际请求内容核对。

## AC 对应用例

| AC | 组件用例（`web/tests/playground.test.tsx`） | 浏览器聚焦旅程（`tests/browser/focus/playground.mjs`，1280/390） |
|---|---|---|
| AC-1 | “仅完整成功轮提供重新生成与计量提示…”、“普通响应重新生成使用原问题、原系统快照…”、“选择已有 Key 重新生成前重读…” | 首轮成功入口/提示/视口内；修改系统提示词与草稿后重新生成核对实际请求 body/headers/新幂等键；Key 撤销本地阻止且上游零派发；手工无效 Key 网关 401 且上游零派发 |
| AC-2 | “普通响应重新生成…并可切换”、“SSE 重新生成…重复点击只发一次” | 普通与 SSE 首轮/重新生成、版本位置、自动选中、前一版/下一版切换仅改 UI、请求 ID/meta/同 ID 日志目标随切换变化；发送/重新生成期间重复触发仅一次派发 |
| AC-3 | “追问只携带所选版本一次并锁定旧轮…”、“追问轮创建即锁定…” | 选旧版后追问上游 body 仅含所选版一次、旧轮固定无切换控件；导出 Markdown 仅含所选版本且不含另一版本/密钥/系统提示词/请求 ID/失败信息，导出零请求 |
| AC-4 | “重新生成 HTTP 失败…不自动重试可手动重试”、“重新生成流中断与主动停止…”、“卸载后挂起…” | 非 2xx 失败、流中断无 `[DONE]`、挂起流主动停止：保留原版/选中/草稿、失败片段不进入版本/导出/后续上下文、无自动重发、手动重试恢复；清空重置版本；切换租户与离开页面后挂起结果不串入新会话 |

## 定向验证结果

- 组件测试：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/playground.test.tsx` → 55 passed。
- 类型检查：`./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` → 通过。
- 浏览器聚焦（项目工具 `scope=focus`，等价 `make browser-focus`）：1280 与 390 均通过，各 276 checks、4 shots、exit 0。
- 浏览器修前对照（项目工具 `scope=before`，`FOCUS_BASE daab198...`）：旧夹具无受控上游，用例在原有字符数/清空检查后于新检查“聚焦夹具提供隔离的受控上游”真实失败（exit 2），每个视口已保留 2 张修前截图。
- `make dev-go-test PKG=./tests/browser RUN='TestFocused|TestWidths|TestConsoleUIAdmits|TestVideoFixture'`：
  - 通过：`TestConsoleUIAdmitsControlledLoopbackUpstream`、`TestFocusedJourneyRejectsMissingAndEscapingInputs`、`TestFocusedWorkersIsolateDriversAndKeepTheFailingWidth`、`TestVideoFixtureResetsBetweenWidths`、`TestWidthsIndependentAndFailuresRetained`、`TestWidthsCanRunOnSingleWorker`、`TestFocusedWidthsKeepNarrowFailure`。
  - 失败（沙箱权限限制，与本次改动无关）：`TestFocusedJourneyListsEditsAndNewFiles`、`TestFocusedJourneyAfterMainMoves`、`TestFocusedJourneyRejectsAmbiguousMerge` 在 `git init` 复制命令行工具模板钩子时被 Seatbelt 拒绝写 `/Library/...` 下访问（`Operation not permitted`）；`TestContinuousUpstreamRelayHTTP` 在 `httptest.NewServer` 监听时被拒绝。未调整仓库或权限，交固定回归节点在允许环境执行。

## 截图与证据

`docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/`：

- 同场景配对（修前/修后，相同旅程点）：
  - `before-1280-1.png` / `after-1280-1.png`、`before-1280-2.png` / `after-1280-2.png`
  - `before-390-1.png` / `after-390-1.png`、`before-390-2.png` / `after-390-2.png`
- 修后新增界面证据（修前夹具无法完成模型轮次，故仅存在修后图）：
  - `after-1280-versions.png`、`after-390-versions.png`（两版、版本位置、切换按钮、重新生成提示与锁定提示）
  - `after-1280-failure.png`、`after-390-failure.png`（重新生成失败提示、错误码与 Request ID，保留原版与草稿）

截图为 1280/390、浅色主题；密钥输入框由测试脚本遮罩为洋红色，不含真实凭据。

## 复现方法

- 组件：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/playground.test.tsx`
- 类型：`./node_modules/.bin/tsc --noEmit -p web/tsconfig.json`
- 聚焦浏览器：`make browser-focus`（或工作区工具 `run(scope=focus)`）
- 修前对照：`make browser-focus-before`（或工作区工具 `run(scope=before)`）

## 待固定检查项

- `make verify-change`（构建、格式、vet、组件测试、lint、选测及 390 控制台公共旅程含既有 `console.mjs` 调用测试页回归）。
- `tests/browser` 包 Go 测试中因本地沙箱权限受限的 git 模板/监听用例，需在固定环境运行。
- 三宽度公共控制台旅程与 Relay/架构回归由固定节点按选测执行。
