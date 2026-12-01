# Issue #150 需求与验收标准：控制台多轮流式聊天 Playground

- Run：`fcaaf581cf0ed5051b7538e831d1ee6f`；节点 requirements；日期 2026-12-02
- 当前基线：main `c569076a2957fabde1fb46a6ee742ef93acf03d9`（批次 #81 第 04 项，承接 #85；第 01 项 React 工作台已由 PR #140 合入，第 02 项 embeddings 由 PR #145 合入，第 03 项 Key 速率限制由 PR #149 合入；入口与选测修订 PR #147/#148 已合入）
- 结论：**Ready for Design**。现有「调用测试」页是单轮流式调用入口，不满足 #85 的多轮 Playground 验收；真实差距集中在 **D1–D8（客户端对话能力、模型选择、用量/耗时展示、错误可诊断性与旅程/真实联调缺口）**，网关与计量侧无新增行为承诺。本节点不实现、不运行验证、不声明任何 AC 通过。

## 1. 目标与范围

管理员在控制台用已授权模型验证多轮流式聊天：从选择模型、输入本次页面会话的 API Key 开始，看到真实流式响应、实际用量、耗时和可追溯的同请求记录；失败按原因纠正后继续。先核对已进入主干的调用测试与 React 工作台，只补与本次验收有差距的行为。

1. Playground 页升级为多轮流式聊天：多轮上下文、系统提示词、温度、最大输出长度、流式输出、停止、清空、重发；参数按模型能力校验。
2. 每轮显示实际用量、耗时、请求 ID，并与同请求日志关联；无效 Key、无权限、额度/限流、流中断按原因明确展示并可纠正。
3. 聊天 Key 只在当前页面会话使用，刷新后不恢复；不新增服务端聊天历史。
4. 受控浏览器旅程与真实供应商联调分别留证；真实联调只用受支持的私有配置，缺授权时明确标记该部分未验证。

明确保留：`/v1/chat/completions`（普通+SSE）与 `/v1/models` 契约、现有授权/限额/计量语义（第 03 项回归）、记录页与同请求详情、Key 一次性弹窗「显式用于调用测试」交接、模型行/概览「调用测试」入口、既有旅程断言全部不变。本任务不新增服务端页面承诺。

## 2. 角色

平台管理员／租户管理员：创建并管理应用 Key、配置模型与授权，在 Playground 用真实 Key 验证模型（同现有职责，无新角色）。
服务端成员：按现有页面可见性使用 Playground 与已分配 Key（现有权限边界不变，无新角色）。
应用调用方（语义参照）：Playground 的每次发送等同一次普通网关调用，走同一授权、限额与记录路径（无独立通道）。

## 3. 业务规则（现行实现语义核对，稳定引用）

- **R1 会话内 Key**：Key 仅存于页面内存（组件状态／外壳 handoff ref），不写入浏览器存储、不发送到管理端持久化；刷新、退出登录后不恢复。服务端无聊天历史存储——`console_storage.go` 无会话/消息表，requests 记录不含提示词与回答内容（v0.1.0 S5 隐私契约）。
- **R2 客户端组装上下文**：每轮发送由 Playground 把系统提示词与已完成的 user/assistant 轮组装成完整 `messages` 数组发起独立网关调用；每次调用有独立请求 ID、独立受理与计费（`proxy.go:19-31`），服务端不维护会话。
- **R3 参数显式白名单**：网关聊天字段白名单含 `model messages stream temperature top_p max_tokens … stream_options`（`protocol.go:177`）；`temperature` 类须为数值、`max_tokens` 须为正整数（`protocol.go:229-235`），类型错误返回 400 `invalid_request`／`unsupported_field`。Playground 只发送其界面提供的字段，留空不携带。
- **R4 模型选择来自当前范围目录**：目录 API `catalog` 已按租户授权过滤（`catalogAliases`，`console_api.go:364-432`；成员必须带租户范围，平台管理员可 `include_ungranted`）；模型能力标记仅有 `kind`（chat/embeddings，schema 5，`store.go:184`）。Playground 可选列表限当前范围目录中启用且 `kind=chat` 的模型；Key 与模型的授权错配在调用时以 403 `model_forbidden` 显式暴露（`proxy.go:124-131`）。
- **R5 每轮结果可观察**：网关响应头 `X-Request-ID`（`proxy.go:27`）；非流式响应体与流末 usage 块都携带上游实际用量（`stream_options.include_usage` 时 usage 块被校验、转发并落记录，`proxy.go:296-313`、`routed_proxy.go:246`）；服务端记录 `duration_ms`、`total_tokens`、已确认计费 Token 并可在记录页与同请求详情查询（`records.tsx:35-39`、`editors.tsx:271-330`）。
- **R6 失败按原因可诊断**：无效/停用 Key → 401 `unauthorized`（`proxy.go:93,137`）；Key/租户未授权 → 403 `model_forbidden`/`tenant_paused`；模型未知或停用 → 404 `model_unavailable`；能力不匹配 → 400 `model_not_chat`；限额 → 429 `tenant_`/`key_` 前缀码（`accounting.go:278-301`）；流中错误帧 `event: error` 携带 `relay_error` 码（`proxy.go:224-225`）；流未以 `[DONE]` 结束按 `stream_interrupted` 处理（`proxy.go:326-328`）。全部拒绝留 rejected 记录与请求 ID。
- **R7 停止语义保持**：停止＝中止本地接收并取消上游请求（`client_canceled`，M1-C「取消中止上游」契约），已有文案如实标注「费用可能待确认」；被停止轮次不得伪装为成功轮。
- **R8 计量口径不变**：用量按上游响应记录，缺失即未知（`unknown_is_not_zero` 保持）；Playground 展示上游原报用量，中断/未知场景不得编造数字。第 03 项全部限流与取消/错误用量口径回归不弱化。
- **R9 受控／真实证据分离**：受控上游旅程只证明 UI 与网关行为；真实供应商核验经已授权私有配置引用（env 注入，不入库不入仓）单独报告；受控结果任何时候不充当真实厂商通过。

## 4. 与当前 main 的差距核对

现有 Playground（`web/src/features/playground.tsx`，145 行）已具备：Key/模型/消息表单、普通与 SSE 调用、流帧解析与本地 1MB 上限、停止本地接收、按请求 ID 打开同请求详情、错误码中文映射、Key 一次性交接填充。以下为本次验收的实际差距：

| # | 差距 | 证据（main `c569076`） | 对验收的影响 |
|---|---|---|---|
| D1 | 仅单轮：每次发送 `messages` 只含当前一条 user 消息，无对话状态 | `playground.tsx:43-48` | AC-2.1 多轮上下文需新增会话状态与组装 |
| D2 | 无系统提示词／温度／最大输出长度输入 | 表单仅 key/model/message/stream 四项（`playground.tsx:128-135`）；后端已接受这些字段（`protocol.go:177,229-231`） | AC-2.2/AC-2.3 需新增参数表单，纯 UI 差距 |
| D3 | 模型为自由文本输入，无从目录选择；目录响应不含 `kind`，无法在 UI 区分 chat/embeddings | `playground.tsx:131`；catalog 响应硬编码 `protocol:"chat.completions"`（`console_api.go:395`）；`kind` 仅管理端 `models` 列表返回（`configuration.go:337,347-348`） | AC-1.1 需目录选择与 chat 过滤；需设计 kind 暴露方式（只读响应扩展，无 schema 变更） |
| D4 | 不显示用量与耗时：流式只提取 `delta.content`，usage 块被忽略；非流式只取 `message.content`；无耗时显示 | `playground.tsx:64,89-96`；usage 块已由网关转发并落记录（`proxy.go:301-313`） | AC-3.1/AC-3.2 需解析并展示用量、耗时、请求 ID |
| D5 | 无效 Key 提示语义错位：网关 401 码 `unauthorized` 映射为「未登录或会话已失效」的控制台会话文案 | `proxy.go:93`；`error-codes.ts:3` | AC-4.1 需按场景区分「应用 Key 无效」与会话失效 |
| D6 | 无清空、无重发 | `playground.tsx:136-141` 仅有发送与停止 | AC-2.7/AC-2.8 |
| D7 | 参数无本地校验：非法温度／长度直接发往网关，以通用失败呈现 | 表单无校验逻辑（`playground.tsx:24-49`） | AC-2.4 本地校验与服务端兜底映射 |
| D8 | 旅程与真实联调缺口：现有旅程覆盖单轮 SSE／停止／429／Key 交接，无两轮上下文、用量一致性、刷新不恢复断言；真实供应商 harness 仅 embeddings | `tests/browser/console.mjs:261-269,377`；`tests/realprovider/realprovider_test.go:2,17-18,127` | AC-5/AC-6 需扩展旅程与 chat 版真实核验 |

### 4.1 已确认可复用（非差距，不重做）

- 网关聊天契约、SSE 透传、usage 块转发与落记录、`X-Request-ID`（`proxy.go`、`routed_proxy.go`）。
- 授权链与限额：`identifyKey`→`authorizeModel`→kind 检查→`admit` 五维 429（`proxy.go:124-180`、`accounting.go`）；第 03 项 metering 回归全部保留。
- 错误中文词典与 `errorMessage` 映射、SSE `event: error` 帧解析（`error-codes.ts`、`playground.tsx:88-90`）。
- 一次性 Key「显式用于调用测试」交接与模型行／概览「调用测试」带别名进入（`dialogs.tsx:349`、`App.tsx:595,348-357`、`models.tsx:153`、`overview.tsx:89`）。
- 同请求详情对话框与「在当前范围查看日志」筛选跳转（`editors.tsx:271-330`）。
- 受控上游夹具：SSE+usage 块（3/4/7）、取消挂起、派发计数（`tests/browser/console.go:44-98`）；`make verify-change` 选测与固定入口。
- 真实供应商核验模式与「Not Run／阻塞」报告口径（`tests/realprovider`、第 02 项 `real-provider-report.md`）。

## 5. 验收标准（本期新增 AC-1～AC-7，编号本 Run 内稳定引用）

**AC-1 模型选择与会话内 Key**
- AC-1.1 登录状态下 Playground 从当前范围目录选择模型：可选列表仅含目录中启用的 chat 模型（成员按租户授权目录；平台管理员沿用现有目录行为）；embeddings 模型不出现在可选列表；模型行／概览「调用测试」带别名进入与 Key 创建「显式用于调用测试」自动填充保持可用。
- AC-1.2 Key 仅在页面会话内使用：不写入 localStorage/sessionStorage/Cookie，不进入任何管理端存储或日志；Key 输入框保持「不会保存」语义。
- AC-1.3 刷新与退出不恢复：同一标签页刷新后 Playground 的 Key、对话与结果显示为空；退出登录同样清空；服务端无聊天历史接口与存储（不新增表、不新增持久化字段）。

**AC-2 多轮流式对话能力**
- AC-2.1 多轮上下文：完成一轮后继续输入，第二次请求的 `messages` 包含系统提示词（如设置）与此前完整的 user/assistant 轮次（受控上游断言请求体）；每轮独立请求 ID。
- AC-2.2 系统提示词：可设置、编辑、清空，作为 system 消息发送，不计为用户轮次。
- AC-2.3 温度与最大输出长度：可设置 `temperature`（数值）与最大输出长度（正整数，映射 `max_tokens`）；留空则不带该字段。
- AC-2.4 参数按模型能力校验：非 chat 模型不可选，直连调用被 `model_not_chat` 拒绝并显示可读原因；非法温度（非数值或超出协议允许范围）与非正整数长度在本地拒绝发送并给出可读提示，不产生网关记录；类型级服务端错误（`invalid_request`／`unsupported_field`）映射为可读提示兜底。
- AC-2.5 流式输出：SSE 增量实时渲染，不缓冲完整流；`[DONE]` 后该轮完成；普通（非流式）模式继续可用。
- AC-2.6 停止：流进行中可停止本地接收并中止上游，文案保持「费用可能待确认」如实语义；被停止轮次不进入后续请求的上下文（其已显示的部分输出保留在界面，但组装上下文不含该轮 assistant 内容）。
- AC-2.7 清空：一键清空对话与结果显示，Key 与参数保留，从空会话继续。
- AC-2.8 重发：最近一轮失败／中断／停止后可不重新输入直接重发该轮用户消息；重发产生新请求 ID，不向上下文重复追加未完成轮次。

**AC-3 用量、耗时与同请求日志关联**
- AC-3.1 每轮显示请求 ID、实际用量（prompt/completion/total tokens，取自响应体或流末 usage 块）与耗时（本地测量的该轮端到端时长）。
- AC-3.2 一致性：按请求 ID 打开同请求日志（详情对话框或日志筛选），记录的模型、状态、token 总量与已确认用量和 Playground 显示一致（受控上游固定 3/4/7 可精确断言）；服务端 `duration_ms` 与本地耗时的测量口径差异不构成失败。
- AC-3.3 用量未知不伪造：中断／停止／上游未报用量时明确标注「费用可能待确认」，不显示编造用量；服务端 pending/unknown 语义不变。

**AC-4 失败场景可诊断可恢复**
- AC-4.1 无效 Key：401 显示明确指向「应用 Key 无效」的中文原因（不再显示控制台会话文案），Key 可就地修改，纠正后重发成功且已完成对话上下文不丢失；拒绝留可查记录。
- AC-4.2 无权限：`model_forbidden`／`tenant_paused` 显示对应中文原因并指明纠正方向（改用已授权模型或联系管理员）；`model_unavailable`、`model_not_chat` 同样可读显示。
- AC-4.3 额度／限流：429（`tenant_`/`key_` 前缀码）显示对应中文原因；按原因纠正（等待窗口、调整限额或换 Key）后可继续。
- AC-4.4 流中断：流中错误帧（`stream_interrupted`、`upstream_*`）或未收到 `[DONE]` 的终止显示明确原因与「费用可能待确认」提示；该轮标记失败并可重发。
- AC-4.5 无成功伪装：失败轮不进入上下文 assistant 部分，错误提示与部分输出区分显示。

**AC-5 受控浏览器旅程（真实 UI 留证）**
- AC-5.1 两轮会话旅程：真实 Go 服务 + 受控上游完成——选择模型→输入 Key→第一轮流式回复→第二轮请求体含第一轮上下文（上游断言）→两轮用量显示→按请求 ID 打开同请求日志且用量一致。
- AC-5.2 刷新不恢复 Key：旅程内刷新页面后断言 Key 与对话为空（AC-1.3 的可观察证据）。
- AC-5.3 失败纠正旅程：至少覆盖无效 Key 纠正后重发成功、以及 429 或流中断之一按原因显示并可恢复。
- AC-5.4 既有旅程保持：key-secret-transfer、单轮 SSE、停止本地接收、429 拒绝、全页导航等现有 `console.mjs` 断言不弱化不删除；UI 演进必须同步等价断言并说明；390px 下关键操作可用（沿用双视口约定）。

**AC-6 真实供应商联调（单独留证）**
- AC-6.1 经受支持的私有配置引用（env 注入，不入库不入仓）从服务端对真实 chat 模型完成至少两轮流式调用，单独报告：模型、每轮实际用量、耗时、请求 ID 及第二轮上下文生效的脱敏事实描述；凭据与完整对话内容不入报告。
- AC-6.2 缺少已授权私有配置或模型权限时：报告明确标记「真实联调未验证／阻塞」并列出所需输入（沿用第 02 项报告口径）；受控旅程证据照常交付。
- AC-6.3 受控上游结果任何时候不声明为真实厂商通过；真实结论与受控结果分开陈述。

**AC-7 相邻行为与批次交互保持**
- AC-7.1 网关契约不变：`/v1/chat/completions` 与 `/v1/models` 请求白名单、错误码、幂等键、SSE 透传、`X-Request-ID` 行为不变，既有 Go 回归不弱化。
- AC-7.2 限额与计量不变：第 03 项全部限流／取消／错误用量口径回归保持；Playground 调用与其他网关调用共用同一限额账户与记录结构。
- AC-7.3 工作台基线保持：第 01 项交付的十页导航、对话框、空态、窄屏（390px）、收藏等行为不受影响；目录需暴露 `kind` 时按现有只读响应扩展，无 schema 变更（`kind` 列已在 schema 5 存在）。

## 6. 非目标

- 不做服务端聊天历史、会话保存、跨页面恢复或会话分享；不新增聊天相关存储。
- 不新增管理端页面、角色或权限模型；不改动 Key 管理、租户授权与限额配置的既有交互。
- 不扩入 embeddings Playground、工具调用（tools）界面、多模态输入；不承诺 `temperature` 之外采样参数的 UI（`top_p` 等仍走服务端白名单，由请求方按需直接使用）。
- 不改既有错误码清单、状态码语义与网关校验行为；Playground 的会话内纠错不改变网关语义。
- 不承诺缺授权时的真实供应商联调完成；受控上游不充当真实证据。
- 不在本 Run 内合并、部署或平台仓回写（平台 Connector 负责）。

## 7. 未决问题

无需要用户决定的产品边界冲突。会话内 Key 的组件归属、重发与清空的具体交互、目录 `kind` 的暴露方式、本地参数校验的具体上限数值、Playground 状态是否在 SPA 页面切换间保留（刷新必须清空，AC-1.3 不变）均属设计职责，按既有授权自主决策并记录。真实联调依赖已授权私有配置，缺失时按 AC-6.2 标记，不阻塞本轮交付。

## 8. 交设计的输入

1. Playground 信息架构：模型选择（目录来源与 `kind` 过滤方案，D3）、多轮消息状态与参数表单组织、Key 生命周期（handoff 链与 AC-1.2/1.3 约束）；SPA 页面切换是否保留会话状态作为设计选择，刷新与退出必须清空。
2. 错误呈现方案：D5 的 401 文案区分与 AC-4 各场景的原因→纠正动作映射；若扩展 `error-codes.ts` 词典需遵守「新增 Go 错误码必须同步登记」规则。
3. 参数本地校验规则（AC-2.4）：与服务端白名单与类型约束对齐，明确 temperature 范围与长度上限的采用值及其依据（协议文档引用）。
4. 受控上游夹具扩展：`tests/browser/console.go` 捕获并断言第二次请求 `messages`（上下文证据），旅程断言沿用 `console.mjs` 导航助手并注意 390px。
5. 真实联调方案：chat 版 harness（扩展 `tests/realprovider` 或并列新增）、env 引用注入、脱敏报告产出位置与「Not Run／阻塞」口径（AC-6）。
6. 验证计划：React 组件测试（`web/tests/`）、浏览器旅程（`tests/browser/`）与 Go 回归的组织；`make verify-change` 起步、全量 `make verify` 为最终门槛。`web/src/features/playground.tsx` 改动命中 `react-features` 选测规则（组件测试+390px 旅程）；若触及共享/app 层或新增模块边界，按 `tests/change-rules.json` 相应规则或登记说明处理。
