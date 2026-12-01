# Issue #150 实现说明：控制台多轮流式聊天 Playground

- Run：`fcaaf581cf0ed5051b7538e831d1ee6f`；节点 development；日期 2026-12-02
- 基线：main `c569076a2957fabde1fb46a6ee742ef93acf03d9`；设计方案 §1–§8 全部按客户端/旅程层闭环，服务端唯一改动为 catalog 只读响应暴露 `kind`。
- 结论：**实现完成，受控验收证据齐全**。三视口（1280/1440/390）真实 Go 服务旅程全部通过；组件测试 13 项通过；真实供应商 chat 联调因缺少已授权私有配置按 AC-6.2 标记「未验证」（测试以 Skipf 落地，Not Run 口径与第 02 项一致）。

## 1. 改动清单

| 文件 | 改动 |
|---|---|
| `internal/relay/console_api.go` | catalog SELECT 增加 `m.kind`，响应 map 增加只读 `"kind"`（约 3 行，无 schema 变更；现有消费者忽略多余字段） |
| `web/src/features/playground.tsx` | 重写为多轮流式工作台：目录下拉（`enabled && kind==='chat'` 过滤、失败重试、handoff 别名不在列表时提示不静默替换）、系统提示词/温度/最大输出长度参数、每轮状态机（pending/complete/stopped/failed）、SSE 逐帧渲染与 usage 帧解析、401 本地文案区分、403/429 纠正提示、清空/重发、每轮请求 ID+本地耗时+上游用量（未知不伪造）；状态全部留在页面组件，无任何浏览器存储访问 |
| `tests/browser/console.go` | 受控上游按互斥保护捕获最近 20 次 `messages`（role+content）经 `/test/facts` 超集暴露；新增受控中断分支（首条消息为 interrupt 输入时发首帧后断连，`interruptSeen` 按对交替，三视口共用进程时每次旅程确定性地「中断→重发成功」） |
| `tests/browser/console.mjs` | 既有 `key-call-fields`/`sse`/`cancel`/`quota` 与 faults 双发阶段 `fill→selectOption` 等价适配；新增阶段：playground-catalog（管理 API 建 embeddings 模型断言不在下拉）、playground-two-turns（两轮流式+第二轮上下文 facts 断言+同请求详情一致性 3/4/7）、playground-invalid-key（401 文案→就地改 Key→重发成功且上下文含前两轮）、playground-interrupt（清空后受控中断→词典原因+费用待确认→重发成功）、playground-refresh（整页刷新后 Key/对话为空、会话仍在登录态）；quota 阶段补 429 词典文案断言；旅程失败诊断补充 `error_text`/`call_output_text`/`call_round_count`/`call_model_value`（不改变成功路径断言） |
| `tests/browser/console-faults.mjs`、`journeys.mjs`、`latency-journey.mjs`、`console-summary.mjs` | 模型选择等价适配为目录下拉 `selectOption`；console-summary 的交接回填断言改为先 `waitForFunction` 等目录读取完成再断言同一值（断言强度不降，说明见 §4） |
| `web/tests/playground.test.tsx`（新增） | 13 项组件测试：目录过滤/交接提示/目录失败重试、上下文组装与参数白名单、本地校验不发请求、SSE 增量渲染+usage 帧、错误帧/EOF/停止/401/429 呈现、重发上下文排除未完成轮、清空保留参数、无存储访问+卸载清空 |
| `tests/realprovider/realprovider_test.go` | 抽取 `startRealService` 共享构建/初始化/服务流程（原 embeddings 用例行为不变）；新增 `TestRealProviderChat`：`PROVIDER_CHAT_MODEL` 等引用缺失即 Skipf（沿用 Not Run 口径）；配置齐全时对真实 chat 模型完成两轮流式调用并产出脱敏报告（`REALPROVIDER_CHAT_REPORT`，独立文件名） |

不改动（AC-7 保持）：`proxy.go`/`routed_proxy.go`/`protocol.go`/`accounting.go` 网关、计量、限额语义；`error-codes.ts` 词典（401 区分走 Playground 本地文案）；keys/models/records/overview 各页；`requestDetail` 复用；`architecture.json`（无模块边界变化）。

## 2. AC → 用例 → 已执行结果

| AC | 用例/证据 | 结果 |
|---|---|---|
| AC-1.1 目录选择 chat 过滤 | 组件测试「只提供目录中启用的 chat 模型」「交接别名不在 chat 过滤列表」「目录读取失败…」；旅程 playground-catalog+two-turns（管理 API 建 `embeddings-390` 后下拉仅含 `model-390`，`playground_chat_options:["","model-390"]`） | ✅ 通过 |
| AC-1.2/1.3 会话内 Key、刷新不恢复 | 组件测试「不写入浏览器存储，卸载后状态清空」（spy Storage，未调用）；旅程 playground-refresh（`page.reload()` 后回退 overview，重进调用测试 `#call-key` 为空、`尚未调用`、会话在登录态）+ 既有退出清理断言保持 | ✅ 通过 |
| AC-2.1 两轮上下文+独立请求 ID | 旅程 facts 断言第二轮 `messages=[system,user₁,assistant₁,user₂]`（playground-390-receipt.json `second_turn_messages`），两轮请求 ID 不同；组件测试「组装系统提示词、完成轮与新用户消息」 | ✅ 通过 |
| AC-2.2/2.3 系统提示词与参数 | 同上 facts 首条为 system；组件测试断言 `temperature` 数值携带、留空字段不携带、流式带 `stream_options.include_usage`、每次新 Idempotency-Key | ✅ 通过 |
| AC-2.4 参数本地校验 | 组件测试「非法温度与长度在本地拒绝，不发起网关调用」（fetch 未调用、无记录）；非 chat 模型不可选（AC-1.1 证据）；`invalid_request`/`unsupported_field` 走词典兜底 | ✅ 通过 |
| AC-2.5 流式与普通模式 | 组件测试断言逐帧渲染（首增量先于 usage 帧可见）；旅程 sse 阶段（流式）与 quota/faults 阶段（普通）均通过 | ✅ 通过 |
| AC-2.6 停止 | 组件测试「停止保留部分输出、标注费用待确认，并不进入后续上下文」；既有 `cancel` 旅程阶段原样通过（停止按钮、`已停止本地接收`、同请求详情） | ✅ 通过 |
| AC-2.7/2.8 清空与重发 | 组件测试「清空对话只重置轮次，保留 Key、模型与参数」「流中错误帧标记失败并可重发」；旅程 invalid-key（401→改 Key→重发成功，上下文含前两轮完整内容）与 interrupt（中断→重发成功） | ✅ 通过 |
| AC-3.1 用量/耗时/请求 ID | 每轮渲染 `请求 <ID> · 耗时 <ms> ms · 用量 输入 3 · 输出 4 · 共 7 tokens`（截图 after-playground-two-turns-390.png）；组件测试断言请求 ID 与用量行 | ✅ 通过 |
| AC-3.2 同请求一致性 | 旅程按第二轮 ID 打开详情：记录 `total_tokens=7`、confirmed 3/4 与页内一致（playground-detail-390.png） | ✅ 通过 |
| AC-3.3 未知不伪造 | 组件测试「非流式响应缺用量时如实标注未知」；停止/失败轮显示「费用可能待确认」不显示编造数字 | ✅ 通过 |
| AC-4.1 无效 Key | 组件测试 401 本地文案（不出现「未登录或会话已失效」）；旅程 401→纠正→重发成功且上下文不丢失（`playground_invalid_key_reason`/`playground_context_survives_key_fix`） | ✅ 通过 |
| AC-4.2/4.3 无权限与限流 | 词典映射+纠正提示（组件测试 429 用例）；旅程 quota 阶段补断言「本周期调用次数已用尽」（`playground_limit_reason`） | ✅ 通过 |
| AC-4.4/4.5 流中断 | 旅程 interrupt 阶段：上游无 [DONE] → 网关错误帧 `upstream_protocol_error` → 页面显示词典原因「上游响应不符合协议」+「费用可能待确认」→ 重发成功；失败轮整轮排除出上下文（facts 断言重发 messages 仅 1 条 user） | ✅ 通过 |
| AC-5.1–5.3 受控旅程 | `make` 等价入口 `go run ./tests/browser -quick`（平台浏览器工具，default=三视口）全部 `result=passed`；每视口产出 `test-results/playground-<width>.json`（证据副本在 development/evidence/playground-*-receipt.json） | ✅ 通过（1280/1440/390） |
| AC-5.4 既有旅程保持 | console.mjs 全部既有阶段（key-secret-transfer、sse、cancel、rotate、favorites、native-faults、quota、all-pages、keyboard、secret-free-screenshot）与 console-faults 四用例在候选上原样通过；唯一适配是模型 fill→selectOption 同值断言 | ✅ 通过 |
| AC-6 真实联调 | `go test ./tests/realprovider` 本地执行：`TestRealProviderChat` 与 embeddings 均按缺引用 Skipf（Not Run）；**真实联调未验证**，所需输入：`PROVIDER_BASE_URL`、`PROVIDER_TOKEN`、`PROVIDER_CHAT_MODEL`（可选 `REALPROVIDER_CHAT_REPORT`） | ⏸️ 按口径未验证（不阻塞） |
| AC-7 相邻行为 | 服务端仅 catalog 只读扩展；既有 relay 旅程/faults/配额断言全部通过；网关与计量代码零改动 | ✅ 保持 |

## 3. 已执行的本地验证（沙箱受限环境）

本机 Bash 沙箱禁止本地端口绑定（`net.Listen`/`httptest` 报 EPERM），监听类检查经平台浏览器工具（宿主）执行：

| 检查 | 命令 | 结果 |
|---|---|---|
| 格式/vet | `gofmt -l cmd internal tests`、`go vet ./...` | ✅ 干净 |
| React 全组 | `make console-test`（console-build + errorcodes 102 码 + tsc + vitest 16 文件 59 用例） | ✅ 全过 |
| 旅程静态单测 | `node --test tests/browser/*.test.mjs`（70 用例） | ✅ 全过 |
| 组件测试（定向） | `vitest run playground`（13 用例） | ✅ 全过 |
| 真实服务旅程 ×3 视口 | 平台浏览器工具 default（1280/1440/390，`go run ./tests/browser -quick`） | ✅ 全过（含全部新增阶段与既有阶段） |
| 真实服务旅程 390（多轮迭代） | 平台浏览器工具 scope=390 | ✅ 通过 |
| realprovider Skip 口径 | `go test ./tests/realprovider -run TestRealProvider -v` | ✅ 两个用例均 Skipf（Not Run） |
| harness Go 包测试 | `go test ./tests/browser` | ⏸️ 本地不可执行：`TestContinuousUpstreamRelayHTTP` 需 httptest 监听（EPERM）；**待宿主执行**（`go-tests-browser` 选测组），旅程本身已三次实跑通过 |
| relay 包测试（go-relay 组） | `go test -race ./internal/relay` | ⏸️ 本地不可执行（同样需监听）；**待宿主执行**；catalog `kind` 为只读超集，三视口旅程实跑已覆盖该响应路径 |

### 3.1 首轮 Vitest 420 秒超时的定位与修复（保留原始结果）

**事实**：本地时间 01:15:02 开始的 `tsc && vitest run playground`（当时未修复候选）运行 420 秒被外部终止、Node 子进程持续占用 CPU；因输出经管道缓冲，该次未落盘任何用例级结果，此事实以本节记录为准（原始调用回执：exit 143 / timeout 420000ms）。随后所有调查原始日志已归档至 `development/evidence/vitest-hang-investigation/`（vp-all*.log、vp-ctx.log、vp-stop*.log、vp1/2/3.log、vitest-play.log、vitest-errors.log、vp-probe*.log、stream-probe.mjs），未删改。

**最小复现与卡点确认**（先隔离、后修复）：
1. 单用例隔离：`vitest run -t '<用例名>'` 逐个执行——「只提供目录中启用的 chat 模型」1.03s 通过、「交接别名…」1.27s 通过、SSE 上下文用例挂起（vp1/vp2/vp3.log），把卡点缩小到 SSE 帧解析路径。
2. 组件内插桩（vp-probe*.log）确认读帧序列后，用独立流探针 stream-probe.mjs 排除测试桩本身。
3. 最终以有界脚本 `frame-loop-repro.mjs` 定量复现（输出见 frame-loop-repro-output.json）：旧解析循环对 2 帧 SSC 输入在 2 秒内空转 **49,260,046 次**、永远停在首个帧边界（boundary=49），属同步死循环——vitest 的 testTimeout 无法打断同步循环，只能外部终止，与 420 秒超时和高 CPU 完全吻合。

**修复**：`web/src/features/playground.tsx` 帧解析循环改为每帧重算 `buffer.indexOf('\n\n')`（`for(;;){ const boundary=…; if (boundary<0) break; … }`），并逐项修复了排查过程中暴露的测试桩问题（闸门 Promise 预创建、abort 拒绝、流式重发返回 SSE、目录异步竞态）。

**修复后定位能力与时长的对照**（同一 Playground 范围、当前候选）：
- 全量 13 用例 verbose 输出逐用例命名+耗时（10–36ms/用例，总计 651ms）：vp-final / verbose 日志已留存；
- 单用例隔离 `-t '停止保留部分输出'`：527ms 通过；
- `make console-test` 全量（含 errorcodes/tsc/vitest 59 用例）：1.96s 通过；
- 未再对未变化候选重复执行同一命令；三视口真实服务旅程均在最终候选源码上实跑通过。

## 4. 设计落地说明与等价断言记录

1. **401 区分**：Playground 本地文案「应用API Key 无效或已停用，请检查后重试」，未改 `error-codes.ts`（`unauthorized` 管理端语义不变，无新增 Go 错误码登记义务；errorcodes 检查 102 码通过）。
2. **请求不经 ApiClient.request**：保持 raw fetch + `c.api.track/untrack`，401 不触发控制台登出（旅程 401 纠正阶段实证：会话未失效）。
3. **上下文组装**：只取 `complete` 轮；停止/失败轮整轮排除（含其 user 消息），避免悬空轮——组件测试与旅程 facts 双重断言。
4. **流中断的可观察原因**：网关对无 `[DONE]` 终止记账为 `stream_interrupted` 状态、错误帧携带 `upstream_protocol_error` 码；页面按词典显示「上游响应不符合协议」+「费用可能待确认」，满足 AC-4.4（upstream_* 类可读原因）。组件测试另覆盖客户端直收 `stream_interrupted` 错误帧与裸 EOF 两条路径。
5. **console-summary 等价适配**：`summary-model-context-call` 原断言（交接别名已填、Key 为空）改为目录读取完成后 `waitForFunction` 同值成立再断言，断言强度不降。
6. **journeys.mjs / latency-journey.mjs（连续旅程，`make verify` 全量门）**：仅模型 `fill→selectOption` 等价适配（Playwright selectOption 会等待选项出现，覆盖目录异步读取）。本沙箱无法绑定端口、平台工具仅覆盖 console quick 旅程，该适配**待全量 `make verify` 宿主复核**（不在本轮固定选测组内）。
7. **夹具中断分支**：设计为「首条消息为 interrupt 输入」，实现保持该语义并用按对交替计数保证同一夹具进程服务三视口时每次旅程都是「首次中断、重发成功」。
8. **诊断增强**：console.mjs 失败转储补充 `error_text`（截断 400 字符）与 call-output 状态字段，仅用于失败诊断，不影响成功路径与脱敏（密码输入全程掩码）。

## 5. 截图证据（脱敏，development/evidence/）

- `before-playground-form-390.png` / `before-playground-called-390.png`：基线（main `c569076`，经平台浏览器工具在改动前实跑捕获，同一 sse 场景、390 视口）。
- `after-playground-form-390.png` / `after-playground-called-390.png`：候选同场景对照（目录下拉+参数表单；单轮流式结果与请求 ID/用量行）。
- `after-playground-two-turns-390.png`（另有 1280 版）：两轮流式对话，每轮请求 ID/耗时/用量 3/4/7。
- `after-playground-detail-390.png`：按第二轮请求 ID 打开的同请求详情（原始上游总 Token 7 与页内一致）。
- `after-playground-interrupt-390.png`：受控中断轮的词典原因+费用待确认+重发入口。
- `after-playground-refreshed-390.png`：整页刷新后 Key/对话/参数为空、会话仍在登录态。
- `playground-*-receipt.json`：三视口结构化收据（请求 ID、用量、第二轮上下文消息）。
- `vitest-hang-investigation/`：首轮 Vitest 420 秒超时的全部原始调查材料（归档日志、单用例隔离记录、插桩输出、独立流探针）与有界最小复现 `frame-loop-repro.mjs` 及其输出，见 §3.1。

复现方式：`go run ./tests/browser -quick -console-width=390`（截图与 JSON 落在 `test-results/`）；390 视口旅程内 `playground-*` 阶段产出。所有截图密码输入均为掩码，无凭据、无用户数据。

## 6. 待宿主/下游执行项

1. 固定增量回归 `make verify-change`（选测组：go-relay、go-tests-browser、node-react-components、browser-console-one-width、browser-console-quick、node-frontend；`tests/realprovider/**` 无规则命中 → fallback full-quick）。
2. `go test -race ./internal/relay` 与 `go test -race ./tests/browser` 在宿主执行（本沙箱无监听权限）。
3. 全量 `make verify`（含 journeys.mjs 连续旅程与 console-visual 全页评审）复核 §4.6 的下拉适配。
4. 真实供应商 chat 联调：注入 `PROVIDER_BASE_URL`/`PROVIDER_TOKEN`/`PROVIDER_CHAT_MODEL` 后运行 `go test ./tests/realprovider -run TestRealProviderChat`，报告写入 `REALPROVIDER_CHAT_REPORT`；缺授权时维持本说明的「未验证」标记（AC-6.2）。
