# 【产品功能】控制台多轮流式聊天 Playground：目录选模型、会话内 Key、多轮上下文与可追溯用量

管理员此前在控制台「调用测试」页只能做单轮流式调用：模型靠手填、没有系统提示词/温度/长度参数、看不到用量与耗时，无效 Key 还会被误报成「会话失效」。现在可以在登录状态下从当前范围目录选择已授权 chat 模型、输入仅本次页面会话有效的 API Key，完成多轮流式对话验证：每轮显示真实流式回复、实际用量、耗时与请求 ID，可与同请求日志逐项对账；无效 Key、无权限、限流、流中断都会给出可纠正的中文原因。

Closes #150

（批次 #81 第 04 项，承接 #85；候选基于 main `7bba96c674c9b8e8aeef2bed32661ca79e64be89`，即本轮起点 `c569076` 叠加已合入的入口/选测修订 #147/#148 与共用选测修复 #151。候选 diff 为 9 个修改文件 + 新增 `web/tests/playground.test.tsx`，与固定门 change-diff 及独立 QA 核对一致。）

## 改了什么

产品代码（生产代码改动仅 2 个文件，网关与计量零改动）：

- `web/src/features/playground.tsx`：重写为多轮流式工作台——
  - 模型改为目录下拉，仅列出当前范围目录中启用的 `kind=chat` 模型（embeddings 不出现）；「调用测试」入口/Key 创建交接的别名不在列表时提示且不静默替换；目录读取失败可重试。
  - 多轮会话状态机：每轮 pending/complete/stopped/failed；发送时由客户端组装 `messages`（系统提示词 + 已完成 user/assistant 轮 + 本轮输入），每轮独立请求 ID、独立计费；流式逐帧渲染，解析流末 usage 块。
  - 参数表单：系统提示词、温度（0–2 数值）、最大输出长度（正整数，映射 `max_tokens`），留空不携带字段；非法值在本地拒绝、不发起网关调用；`invalid_request`/`unsupported_field` 走服务端词典兜底。
  - 每轮显示 `请求 <ID> · 耗时 <ms> · 用量 输入/输出/共 N tokens`，按请求 ID 一键打开同请求详情或日志筛选；用量未知/停止/中断时如实标注「费用可能待确认」，不编造数字。
  - 失败可诊断可恢复：401 显示「应用API Key 无效或已停用…」（不再误用控制台会话文案），Key 可就地修改后重发且已完成上下文不丢失；403/429 按词典原因并给纠正方向；流中断（错误帧或无 `[DONE]`）显示词典原因并可重发，失败轮整轮不入上下文。
  - 停止（保持「费用可能待确认」语义）、清空对话（保留 Key 与参数）、重发最后一轮；Key 仅存于页面组件内存，不写任何浏览器存储，刷新/退出后清空，不新增服务端聊天历史。
- `internal/relay/console_api.go`：catalog 只读响应增加 `kind` 字段（约 5 行，schema 5 已有该列，无 schema/契约变更，现有消费者忽略多余字段）。

测试与 harness：

- 新增 `web/tests/playground.test.tsx`：13 项组件测试（目录过滤/交接提示/失败重试、上下文组装与参数白名单、本地校验不发请求、SSE 逐帧渲染 + usage 帧、错误帧/EOF/停止/401/429 呈现、重发排除未完成轮、清空保留参数、无浏览器存储访问 + 卸载清空）。
- `tests/browser/console.go`：受控上游按互斥保护捕获最近 20 次 `messages` 经 `/test/facts` 暴露（用于断言第二轮上下文）；新增受控中断分支（首帧后断连、按对交替，保证三视口共用进程时每次旅程都是「中断→重发成功」）。
- `tests/browser/console.mjs`：新增 playground 五个旅程阶段——catalog（目录 chat 过滤）、two-turns（两轮流式 + 第二轮上下文 facts + 同请求详情一致性 3/4/7）、invalid-key（401 文案→就地改 Key→重发成功且上下文完整）、interrupt（受控中断→词典原因 + 费用待确认→重发成功）、refresh（整页刷新后 Key/对话/参数为空且保持登录态）；quota 阶段补 429 词典文案断言；既有阶段模型输入 `fill→selectOption` 等价适配（断言强度不降）。
- `tests/browser/console-faults.mjs`、`console-summary.mjs`、`journeys.mjs`、`latency-journey.mjs`：同一目录下拉的等价适配；console-summary 交接回填改为目录读取完成后再断言同值。
- `tests/realprovider/realprovider_test.go`：抽取共享的 `startRealService`（原 embeddings 用例行为不变）；新增 `TestRealProviderChat`——`PROVIDER_CHAT_MODEL` 等引用缺失即 Skipf（沿用第 02 项 Not Run 口径），配置齐全时对真实 chat 模型完成两轮流式调用并产出脱敏报告（`REALPROVIDER_CHAT_REPORT`）。

明确不改动（AC-7 保持）：`proxy.go`/`routed_proxy.go`/`protocol.go`/`accounting.go` 网关、SSE 透传、授权、限额与计量语义；`web/src/shared/error-codes.ts` 词典（401 区分走 Playground 本地文案，无新增 Go 错误码登记义务）；keys/models/records/overview 各页；`architecture.json` 无边界变化。

## 改动前后

统一条件：控制台默认浅色主题；视口 390（另有 1280 佐证图）；受控回环上游 sse 场景（Team 390、模型 `model-390`，目录过滤另建 `embeddings-390`，受控用量固定为输入 3/输出 4/共 7 tokens）；应用 API Key 全程掩码显示，无凭据、无用户数据。改动前 = 基线 main `c569076`（经平台浏览器工具实跑捕获）；改动后 = 本候选（真实 Go 服务 in-process production handler，运行版本 `console-controlled-verification · schema 5`，页脚如实标注「真实供应商 / 外部支付：未联调」）。

| 场景（390 视口） | 改动前（基线 c569076） | 改动后（本候选） |
|---|---|---|
| 表单：模型目录下拉 + 系统提示词/温度/最大输出长度 | ![改动前·表单](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/before-playground-form-390.png?raw=true) | ![改动后·表单](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/after-playground-form-390.png?raw=true) |
| 单轮流式结果：请求 ID/耗时/用量行 | ![改动前·单轮调用](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/before-playground-called-390.png?raw=true) | ![改动后·单轮调用](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/after-playground-called-390.png?raw=true) |

新增能力场景（基线无对应能力，仅有改动后；均为 QA 独立实跑同一候选核对相符的研发截图）：

两轮流式对话——第二轮上下文生效，每轮独立请求 ID 与用量 3/4/7：

![改动后·两轮流式](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/after-playground-two-turns-390.png?raw=true)

按第二轮请求 ID 打开的同请求详情（原始上游总 Token 7、输入 3、输出 4，与页内一致）：

![改动后·同请求详情](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/after-playground-detail-390.png?raw=true)

受控流中断：词典原因「上游响应不符合协议」+「费用可能待确认」+ 用量未知 + 重发入口：

![改动后·受控中断](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/after-playground-interrupt-390.png?raw=true)

整页刷新后 Key/对话/参数为空、会话仍在登录态（Key 不恢复）：

![改动后·刷新清空](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/after-playground-refreshed-390.png?raw=true)

1280 视口佐证（表单 / 两轮流式）：

![改动后·表单 1280](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/after-playground-form-1280.png?raw=true)

![改动后·两轮流式 1280](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/after-playground-two-turns-1280.png?raw=true)

## 如何验证

**1. 固定增量回归（宿主三组，全部 exit 0；回执 `test-results/verification/20261201T180753Z-4118118712`，change-head=`7bba96c`，source/candidate unchanged；存档见 [fixed-gate-verify.log](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/qa/evidence/fixed-gate-verify.log)、[fixed-gate-state.json](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/qa/evidence/fixed-gate-state.json)）**

| 组 | 命令 | 结果 |
|---|---|---|
| full-quick | `make verify-quick-gates` | exit 0（185.9s）：Go 快测、错误码登记检查（102 码）、tsc、vitest 16 文件 59 用例（1.85s）、旅程静态单测 70 用例（70 过 0 失败）、受控浏览器三视口真实 Go 服务旅程全部 passed |
| go-relay | `go test -race -count=1 ./internal/relay -parallel=4` | ok（491.5s） |
| go-tests-browser | `go test -race -count=1 ./tests/browser` | ok（15.5s） |

三视口（1280/1440/390）旅程均含 playground 五个新增阶段、全部既有阶段（key-secret-transfer、sse、cancel、rotate、favorites、quota、all-pages、keyboard、secret-free-screenshot 等）与 faults 四用例，`result=passed`。

**2. 独立 QA 验收：Go，AC-1～AC-5、AC-7 全部 Pass（报告：[acceptance-report.md](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/qa/acceptance-report.md)）**

QA 用自己的三视口实跑（非仅研发回执）证实，关键事实来自 QA 运行收据（[playground-390.json](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/qa/evidence/playground-390.json)、[playground-1280.json](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/qa/evidence/playground-1280.json)、[playground-1440.json](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/qa/evidence/playground-1440.json)）：

- 第二轮流式请求上游实际收到 `messages=[system, user₁, assistant₁, user₂]`（多轮上下文生效）；全程 6 个请求 ID 互不相同。
- 每轮页内用量 3/4/7 与同请求详情记录逐项一致（受控固定值精确断言）。
- 无效 Key 401 纠正后重发成功，`retry_turn_messages` 含前两轮完整内容（上下文不丢失）。
- 受控中断轮重发仅含该轮 user 消息（`interrupt_turn_messages=[user]`，失败轮不入上下文）。
- 刷新后 Key/对话/参数为空且保持登录态；`playground.tsx` 无 localStorage/sessionStorage/cookie 访问（Static + Storage spy 双证）。
- 研发交付的 10 张前后截图由 QA 逐一目视核对，与基线/候选/场景/视口全部相符，Key 全程掩码。

研发侧证据（三视口收据、复现方式）见 [implementation.md](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/implementation.md) 与 [playground-390-receipt.json](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/playground-390-receipt.json)。

**3. 架构审查：通过（archcheck exit 0，`no_findings`，0 回归，0 未决；生产代码改动路径仅 `internal/relay/console_api.go` 与 `web/src/features/playground.tsx`，候选为同版同树快照提交 `8b33581`）**

**4. 运行侧指出的首轮 Vitest 420 秒挂起已闭环（按「保留原始结果、先隔离定位再修」处理）**

- 原始结果保留：420 秒超时那次（exit 143）未落盘用例级结果，事实以实现说明 §3.1 记录为准；全部调查日志归档于 [vitest-hang-investigation/](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/implementation.md)。
- 先隔离定位：单用例 `-t` 逐个执行把卡点缩到 SSE 帧解析路径，独立流探针排除测试桩后，[有界复现脚本](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/vitest-hang-investigation/frame-loop-repro.mjs)定量证实根因唯一——旧解析循环不重算帧边界的同步死循环（2 秒空转 49,260,046 次、停在 boundary=49，见[输出](https://github.com/big91987/model-relay/blob/workflow/fcaaf581cf0ed5051b7538e831d1ee6f/docs/workflow/runs/fcaaf581cf0ed5051b7538e831d1ee6f/development/evidence/vitest-hang-investigation/frame-loop-repro-output.json)），与 420s 超时和高 CPU 完全吻合；未对未变化候选重复重跑。
- 修复后：帧解析每帧重算 `indexOf('\n\n')`；同一范围 13 用例 verbose 总计 651ms、单用例隔离 527ms，本轮固定门内 vitest 16 文件 59 用例 1.85s 正常完成（复跑证据）。

**5. 真实供应商联调：未验证（按规格 AC-6.2 口径如实标记，不阻塞）**

QA 独立复跑 `go test ./tests/realprovider -run TestRealProvider -v`：`TestRealProviderChat` 与 embeddings 用例均因缺引用 Skipf（Not Run）。本轮受控浏览器旅程使用受控回环上游（`controlled_http_not_supplier`），只证明 UI 与网关行为，不充当真实供应商通过；候选截图页脚亦标注「真实供应商 / 外部支付：未联调」。

## 说明与限制

- **真实供应商 chat 联调未验证**（规格允许；唯一未验 AC）。补验方式：注入 `PROVIDER_BASE_URL`、`PROVIDER_TOKEN`、`PROVIDER_CHAT_MODEL`（可选 `REALPROVIDER_CHAT_REPORT` 指定报告路径）后运行 `go test ./tests/realprovider -run TestRealProviderChat`；凭据 env 注入、不入库不入仓，报告脱敏。
- **journeys.mjs / latency-journey.mjs 的 `fill→selectOption` 适配待全量 `make verify` 门复核**：该连续旅程不在本轮固定选测组内；同一交互已在 console.mjs 三视口实跑验证，风险限于测试代码适配，产品路径不受影响。
- **Key 与隐私边界**：聊天 Key 仅存于当前页面会话内存，不写浏览器存储、不进管理端存储与日志；刷新/退出即清空，服务端零新增存储（无聊天历史表、记录不含提示词与回答内容）。测试均用隔离临时目录与临时端口，未触碰用户配置上游或数据。
- **合并状态**：本 PR 由平台流水线从候选分支创建，尚未合并；固定增量回归、架构审查、独立 QA 与操作者确认均已在当前候选上完成，合并前无需其他人工步骤。
