# Issue #150 设计方案：控制台多轮流式聊天 Playground

- Run：`fcaaf581cf0ed5051b7538e831d1ee6f`；节点 design；日期 2026-12-02
- 基线：main `c569076a2957fabde1fb46a6ee742ef93acf03d9`
- 结论：**Ready for Development**。差距 D1–D8 全部按客户端/旅程层处理；服务端唯一改动是 catalog 只读响应暴露 `kind`（无 schema 变更）。网关、计量、限额、记录、授权语义零改动（AC-7 不变式）。

## 1. 方案总览与改动位置

| 层 | 文件 | 改动 | 规模 |
|---|---|---|---|
| 服务端 | `internal/relay/console_api.go` | catalog 响应增加只读 `kind` 字段（D3） | ~3 行 |
| 客户端 | `web/src/features/playground.tsx` | 重写为多轮流式聊天工作台（D1/D2/D4/D5/D6/D7） | 主体改动 |
| 夹具 | `tests/browser/console.go` | 受控上游捕获每请求 `messages`（角色+内容）并经 `/test/facts` 暴露；新增流中断分支 | 局部 |
| 旅程 | `tests/browser/console.mjs`、`console-faults.mjs` | 模型改为目录下拉；新增两轮上下文/用量一致性/刷新清空/无效 Key 纠正/流中断重发阶段；既有阶段等价适配 | 扩展 |
| 组件测试 | `web/tests/playground.test.tsx`（新增） | 组装/校验/SSE 解析/用量/错误文案/重发清空/Key 不落盘 | 新增 |
| 真实联调 | `tests/realprovider/realprovider_test.go` | 新增 `TestRealProviderChat`（chat 版两轮流式 harness） | 新增 |

不改动：`error-codes.ts` 词典（无新增 Go 错误码，401 区分走 Playground 本地文案，见 §4）、`proxy.go`/`routed_proxy.go`/`protocol.go`/`accounting.go`、keys/models/records/overview 各页与对话框、`requestDetail`（复用）、`architecture.json`（无模块边界变化：`playground.tsx` 仍在 console-features，仅 import console-shared 与 feature 内 `./editors`；catalog 扩展在 relay 模块内部）。

## 2. Playground 信息架构（AC-1、AC-2）

**状态与生命周期（R1、AC-1.2/1.3）**
- 全部状态（Key、对话轮、参数）留在 `PlaygroundPage` 组件本地。外壳以 `key={page|tenant|revision|filters}` 挂载页面（`App.tsx:449-455`），页面切换、租户切换、任意写操作后的 revision 递增都会卸载重挂 → 状态自然清空；刷新与退出登录同理。不新增任何外壳 ref、context 字段或持久化；无 localStorage/sessionStorage/Cookie 访问。
- Key 输入保持 `type=password`、`autoComplete=off`、`id="call-key"` 与「不会保存」文案；一次性「显式用于调用测试」交接（`consumeHandoff`）语义不变。
- 设计取舍：SPA 页面切换间不保留会话（与现行行为一致，旅程本就每次导航重填 Key）。Playground 会话中的「查看同Request ID日志」走详情对话框（`c.detail`），不触发导航、不丢状态——上下文不丢失的承诺在该会话路径内成立（AC-4.1）。

**模型选择（D3、AC-1.1）**
- 自由文本输入改为 `<select id="call-model">`。挂载时经 `c.collection(c.scoped('catalog'))` 读目录（平台管理员带 `include_ungranted=true`，成员按租户授权，与 `models.tsx:28` 同一现行目录行为），前端过滤 `enabled && kind === 'chat'`；embeddings 模型不出现在选项中。
- 服务端配套：catalog 处理器（`console_api.go:379,395`）SELECT 增加 `m.kind` 并在响应 map 增加 `"kind"`。只读响应扩展，现有消费者（billing/editors/models/overview）忽略多余字段，无 schema 变更。
- handoff 带入的别名不在过滤后列表时：置空并在下拉处提示「当前目录无此 chat 模型」，不静默替换。
- 目录读取失败：页内显示读取错误 + 「重新读取目录」动作；不降级为自由文本输入。
- 设计取舍：不在模型创建对话框加 kind 字段（非目标：不改既有交互）；旅程断言用管理 API 直接创建 embeddings 模型后断言其不在下拉中。

**对话轮状态（D1、AC-2.1/2.6/4.5）**
- 每轮：`{ role: 'user'|'assistant', content, status: 'pending'|'complete'|'stopped'|'failed', requestId?, usage?, durationMs?, errorText? }`。
- **上下文组装只取 status==='complete' 的轮**；停止/失败/中断轮在界面保留（含部分输出与原因），但整轮不进入后续请求的 `messages`（停止轮按 AC-2.6 排除 assistant 内容；用户消息随整轮排除，避免悬空 user 轮——此为设计决定）。
- 系统提示词不轮次化：发送时从当前输入框取值组装为 system 消息（可编辑/清空，立即对下一次发送生效，AC-2.2）。
- 发送体（R2/R3 白名单内字段）：`model`、`messages`（system? + 完成轮 + 新 user）、`stream`、流式时 `stream_options.include_usage`；`temperature`/`max_tokens` 仅在输入非空时携带，否则省略。每次发送新 `Idempotency-Key`（UUID）。

**参数校验（D7、AC-2.4）**
- 本地校验在提交时执行，不满足则页内提示且**不发起网关调用**（不产生记录）：`temperature` 必须为数值且在 0–2（依据 OpenAI Chat Completions 协议文档 temperature ∈ [0,2]；网关白名单只校验数值类型 `protocol.go:229-230`，范围约束属客户端采用值）；最大输出长度必须为正整数（映射 `max_tokens`，`protocol.go:231-232`），不设任意上限（白名单无上界，供应商侧限制以 `upstream_*` 错误如实呈现）。
- 输入用文本框 + JS 校验（不用原生 number 约束，避免 `:invalid` 计数与既有旅程诊断耦合）。
- 类型级服务端错误兜底：`invalid_request`/`unsupported_field` 经词典映射为可读提示（词典已有条目）。

**流式与停止（AC-2.5/2.6、R7）**
- SSE 解析沿用现有帧循环，增量写入 pending assistant 轮（不缓冲全流）；解析 usage 帧（`choices` 为空且带 `usage`）捕获 prompt/completion/total；`[DONE]` → complete；`event: error` 帧或 EOF 无 `[DONE]` → failed（`stream_interrupted` 等）。
- 停止 = 现行 abort 语义不变：本地中止 + 取消上游，轮标记 stopped，显示「费用可能待确认」，部分输出保留；按钮文案保持如实语义。
- 普通（非流式）模式保留：从响应体取 `message.content` 与 `usage`（缺失显示「未知」，`unknown_is_not_zero` 不伪造，AC-3.3）。
- 每轮显示：请求 ID（`X-Request-ID`）、实际用量（上游原报；未知如实标注）、本地端到端耗时（`performance.now` 测量；AC-3.2 明示与服务端 `duration_ms` 口径差异不构成失败）。

**清空与重发（AC-2.7/2.8）**
- 清空：仅重置对话轮数组；Key、模型、参数保留。
- 重发：最近一轮非 complete（failed/stopped/interrupted）时可用；以该轮原 user 内容开新轮发送（新请求 ID），组装上下文不含任何未完成轮。

## 3. 错误呈现（D5、AC-4）

Playground 直连 `/v1/chat/completions`（不经 ApiClient，天然不触发控制台登出流程）。呈现规则：

| 场景 | 呈现 |
|---|---|
| 401 `unauthorized` | **Playground 本地文案**「应用 API Key 无效或已停用，请检查后重试」——不改动共享词典（该码在管理端语境仍表示控制台会话失效），Key 可就地修改，纠正后重发（AC-4.1） |
| 403 `model_forbidden`/`tenant_paused` | 词典文案 + 纠正提示「改用已授权模型或联系管理员」（AC-4.2） |
| 404 `model_unavailable`、400 `model_not_chat` | 词典文案（model_not_chat 仅在绕过下拉直连时可达） |
| 429 `tenant_*`/`key_*` | 词典文案 + 提示「等待窗口后重发、调整限额或换 Key」（AC-4.3） |
| 流中错误帧 / 无 `[DONE]` / 网络中断 | 词典文案 + 「费用可能待确认」，轮标记 failed，可重发（AC-4.4） |
| 停止（abort） | stopped，非失败伪装；不进入上下文（AC-4.5） |

错误显示在该轮内（与部分输出区分），不覆盖已完成轮内容。

## 4. 受控旅程与夹具（AC-5）

**夹具扩展（`console.go`）**
- 每次派发捕获完整 `messages`（role+content）入互斥保护的有界列表（保留最近 ~20 次），`/test/facts` 返回 `{dispatches, turns}`。
- 新增中断分支：首条消息为 `controlled interrupt input` 时发出首个 SSE 帧后直接结束连接（无 usage、无 `[DONE]`）→ 网关按 `stream_interrupted` 处理。不触碰既有 3/4/7 usage、取消挂起、双发分支。

**旅程新增阶段（`console.mjs`，沿用导航助手，390px 专项重跑）**
1. 两轮会话：目录下拉选 `model-<width>` → 填 Key（既有交接阶段保持）→ 设系统提示词 → 第一轮流式回复（断言增量文本与 usage 显示 3/4/7）→ 第二轮发送 → 经 `/test/facts` 断言第二次请求 `messages` = [system, user₁, assistant₁, user₂] 且每轮请求 ID 不同 → 按请求 ID 打开同请求详情，断言记录 token 总量与页内一致（AC-5.1、AC-3.2）。
2. 无效 Key 纠正：第二轮改为填错 Key → 401 断言「应用 API Key」文案 → 就地改回正确 Key → 重发成功，且上游捕获的上下文含第一轮完成内容（AC-5.3 + AC-4.1 + AC-2.8 一条流贯通）。
3. 流中断重发：`controlled interrupt input` → 断言中断原因 + 费用待确认文案 → 重发 → 成功轮（AC-4.4）。
4. 刷新清空：`page.reload()` 后断言 `call-key` 为空、对话轮列表为空、会话仍在登录态（AC-5.2）。
5. 429 阶段（既有配额路径）补断言页内词典文案；`console-faults.mjs` 双发阶段改用下拉选择，其余断言不变。

**既有阶段适配（AC-5.4，等价断言说明）**：`key-call-fields`/`sse`/`cancel`/`quota` 及 faults 双发阶段中 `getByLabel('公共模型名').fill(...)` 变为 `getByLabel('公共模型名').selectOption('model-'+width)`——同一业务断言（向授权模型发起调用），断言强度不降；`call-form`/`call-key`/`call-output` 元素 id 保持。新增 `web/tests/playground.test.tsx`（命中 `react-tests`/`react-features` 选测规则）。

## 5. 真实供应商联调（AC-6）

- `tests/realprovider` 新增 `TestRealProviderChat`：复用 `PROVIDER_BASE_URL`/`PROVIDER_TOKEN`，新增 `PROVIDER_CHAT_MODEL`；缺任一引用即 `Skipf`（沿用第 02 项「Not Run／阻塞」口径）。配置齐全时：真实二进制 + 临时安装 + 回环端口 + 标准 admin API 配置（kind=chat 模型）→ 服务端发起两轮流式调用，报告记录模型、每轮 usage、耗时、请求 ID 与第二轮上下文生效的脱敏事实；凭据与完整对话内容不入报告（沿用 `REALPROVIDER_REPORT` 机制，独立文件名）。
- 受控上游结果任何时候不声明为真实厂商通过（R9/AC-6.3）；缺授权私有配置时实现节点在交付材料明确标记「真实联调未验证」并列出所需 env，不阻塞交付。

## 6. 验证计划

选测（按 `tests/change-rules.json`）：`internal/relay/console_api.go` 命中 `relay-go-shared`（go-relay + browser-console-quick）；`web/src/features/**` 命中 `react-features`（node-react-components + browser-console-one-width）；`web/tests/**` 命中 `react-tests`；`tests/browser/*.go|*.mjs` 命中 `browser-harness-go`/`browser-harness-mjs`；`tests/realprovider/**` 无规则覆盖 → **fallback full-quick**。实现自 `make verify-change` 起步，全量 `make verify` 为最终门槛；390px 视口专项重跑既有约定保持。

AC → 证据映射（执行留证在 `implementation.md`）：
- AC-1.1/1.2：组件测试（过滤、无存储访问）+ 旅程（embeddings 模型不在下拉、密码输入语义）
- AC-1.3/AC-5.2：旅程刷新阶段 + 退出登录既有断言
- AC-2.1–2.8：组件测试（组装/校验/增量渲染/停止/清空/重发）+ 旅程两轮上下文（上游捕获）与中断重发
- AC-3.1–3.3：旅程 3/4/7 精确断言 + 同请求详情一致性 + 组件测试未知用量标注
- AC-4.1–4.5：旅程无效 Key 纠正/流中断 + 组件测试 401 文案区分与纠正提示
- AC-5.1–5.4：旅程各阶段 JSON 证据 + 既有阶段全量保持 + 双视口截图（脱敏）
- AC-6：`TestRealProviderChat` 报告或「未验证」标记
- AC-7：go-relay 既有回归 + faults/配额旅程不变式

## 7. 设计引入的验证风险

1. catalog 增加 `kind` 后，`console.mjs` 既有 `catalog_status` 监听与 favorites 流程理论不受影响，但旅程为全程串联——实现须先跑 `browser-console-one-width`（390）验证适配，再回补三视口。
2. 夹具 `/test/facts` 响应结构扩展为超集（保留 `dispatches`），faults 旅程读取该端点处的兼容性需在 go-tests-browser 中先验证。
3. 页面重挂清状态依赖外壳 `pageKey` 机制：若实现中把状态上移到外壳（禁止），AC-1.3 断言路径失效——组件测试须断言状态确在页面组件内（卸载即清）。
4. `TestRealProviderChat` 与 embeddings 测试共用真实服务安装流程，若并行执行会各自起独立临时安装（无共享状态），但 `go test` 同包串行执行即可，不引入并行假设。

## 8. 交接研发的注意项

- 401 区分务必走 Playground 本地映射；不要改 `error-codes.ts` 的 `unauthorized` 条目（管理端语义不变）。
- Playground 请求不经过 `ApiClient.request`（避免 401 触发 `onUnauthorized` 登出）；保持现行 raw fetch + `c.api.track/untrack` 模式。
- 旅程新增阶段置于既有 `native-faults` 之后、`quota` 阶段前后均可，但刷新清空阶段须在其后阶段重填 Key 前明确断言，避免顺序耦合。
- 截图按现行 `test-results/*.png` 机制产出脱敏证据，PR 正文引用。
