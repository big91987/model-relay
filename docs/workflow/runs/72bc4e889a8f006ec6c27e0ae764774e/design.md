# 按 API Key 在途请求上限：设计方案

状态：Ready for Development（基线对齐 2026-12-03）。日期：2026-11-27；交付基线对齐：2026-12-03。基线：main `58f6dcb111345f1d5043fd651f534fd7bed126ae`。输入：[需求基线](product-definition.md)（尤其 §10 交付基线对齐）、[现状核对](baseline-audit.md)、[G1 需求评审](g1-review.md)。

本文只定义本轮增量，不表示实现、固定回归、双工具审查、独立 QA 或发布已经通过。验收条件直接引用需求文档 AC-1～AC-9，本文不重写业务规则。`product-definition.md` §10 已把旧文件落点替换为当前主干落点；本文按该基线更新实现与证据位置，D1～D7 的业务语义和错误契约保持不变。

## 1. 结论与影响面

**结论：现有按 Key 的 `concurrency` 限额、`admissions.running` 在途计数、受理前 429、终态结算与启动回收已经存在，本轮不重建机制。** 生产改动预期只落在 React 管理台（`web/src/**`）、项目说明和测试；Go 受理/结算代码保持不变。若新增真实 HTTP 回归暴露实际缺陷，按 3.4 节的边界最小修复并补回归。

| 项目 | 结论 |
|---|---|
| 数据模型 | 不变：复用 `resource_limits(owner_type='key'/'tenant', concurrency)`、`admissions.running`、`settleAdmission`、启动回收 |
| 管理 API | 不变：复用 `GET/PUT .../limits`；Key 列表页已逐 Key 读取同一限额接口，无需新增端点或响应字段 |
| 生成入口 | 不变：`/v1/chat/completions` 普通与 SSE；Playground 手工输入与“选择已有 Key”都解析为同一把应用 Key |
| 管理台 | 改动在 React：`web/src/features/editors.tsx`、`web/src/shared/ui.tsx`、`web/src/shared/copy.ts`、`web/src/features/keys.tsx`、`web/src/features/playground.tsx`、`web/src/shared/error-codes.ts` |
| 包边界 | 不变：`console-features` 只依赖 `console-shared`；不恢复已删除的 `internal/relay/web/workspace.js` 或 `tests/browser/workspace.test.mjs` |
| `architecture.json` | 不改。已用 `.harness/archcheck` 的现有依赖执行 `python3 -I .harness/archcheck/inspect_project.py`，结果 `status=conformant`，快照 `8ffcfa37894af7d3372320dafc015708d15b59ecd095df8a2cd2f71dd122c6b2` |
| 固定回归 | 登记入口 `make verify-change`，同一候选还须完整 `make verify` 通过；`npm test` 仍指向完整 `make verify`，两者不可互替 |
| 本轮生产缺陷预期 | 无已知缺陷；不新增第二套计数器、排队器、管理端点、表或迁移 |

范围裁剪遵循需求 §2、§7：向量 / Embeddings 当前主线不存在，列为待集成，不作通过条件；单实例边界不变；RPM/TPM/费用预算语义不变。

### 1.1 基线对齐说明（main `58f6dcb1`）

1. **控制台已迁移 React。** `internal/relay/web/workspace.js` 与 `tests/browser/workspace.test.mjs` 已从主干删除。本需求只在 `web/src/**` 与 `web/tests/**` 实现与验证，不得恢复上述文件，也不得在它们上面实现。旧设计中按行号定位 `workspace.js` 的内容由第 2、3 节替代。
2. **Playground 新增“选择已有网关 Key”（#172）。** 手工输入与选择来源都解析为同一把应用 Key：选择路径由服务端按 `X-Console-Key-ID` 解析，浏览器不保存 Key 秘密。两种来源共享同一份 Key 级在途额度；选择路径不得绕过限额，也不得新建第二套计数。AC-8 的“输入 Key”按“显式选择或输入同一把 Key”理解。
3. **固定回归入口登记为 `make verify-change`。** AC-9 的“项目固定回归”按登记入口执行；同一候选的完整 `make verify` 仍须通过，二者不可互相替代。
4. **选测规则已覆盖本次改动。** `web/src/features/**` 命中 `node-react-components` + `browser-console-one-width`；`web/src/shared/**` 命中 `node-react-components` + `browser-console-quick`；`tests/browser/*.mjs` 命中 `browser-console-quick` + `node-frontend`；`internal/relay/*_test.go` 命中 `go-relay`；`package.json` 命中 `full-quick`。新增用例放入已有分组，不登记新模块边界。
5. **工作树中的研发遗留由研发在实现阶段消解，不改变本设计或 PRD。** 当前 `tests/browser/console.mjs`、`tests/verify/main_test.go` 有未解决的冲突标记，`package.json` 有重复的 `scripts`；这些不是设计选择。消解原则：保留主干新增旅程与门禁夹具语义，再把本需求的并发断言移植进去（详见 3.3、6.3）。
6. 旧架构回执的四项只指向冻结基线 `70a4f55` 上完整未改的文件，属历史存量；本设计只要求对自己增量做必要修复，不借此扩大网关重构，也不修改架构工具、配置或审查产物。第五项涉及旧前端 `workspace.js`，已随 React 迁移不复存在，对应能力在 React 落点重新保证。

## 2. 设计决定

### D1 入口覆盖

本轮覆盖 `/v1/chat/completions` 普通请求、SSE 请求和 Playground（普通与 SSE，手工输入与选择已有 Key）。Playground 两种来源都经共享 `ApiClient.stream` 调用同一 HTTP 入口：手工来源携带 `Authorization: Bearer <key>`，选择来源携带会话材料与 `X-Console-Key-ID`，由服务端解析为同一把 Key。两者共享 Key 级额度；本轮只补可读提示与 Request ID 可见性，不新建 Playground 专用限额或客户端计数。

### D2 管理台文案与展示位置（React）

统一使用“在途请求上限 / 当前在途 / 当前在途请求”，不再使用“本地并发 / 本地活跃并发”。位置取页面说明、限额编辑器、限额摘要和 Key 列表四处，不新增页面。

| 位置 | 现状 | 目标文案/行为 |
|---|---|---|
| `web/src/shared/copy.ts` 的 `limits` 页面说明 | `次数、RPM、TPM、并发与费用独立生效；空值表示无限，0表示拒绝。` | `次数、RPM、TPM、在途请求与费用独立生效；留空表示不限，0表示拒绝新请求。` |
| `web/src/shared/copy.ts` 的 `keys` 页面说明 | `稳定应用身份、一次性秘密、诊断成员与共享额度。` | `稳定应用身份、一次性秘密、诊断成员与在途请求额度。` |
| `web/src/features/editors.tsx` 的 `limitsEditor` 字段标签 | 标签数组含 `本地并发` | 该项改为 `在途请求上限`；其余四个维度标签不变 |
| `limitsEditor` 字段帮助 | 所有字段共用 `留空无限；0为禁止；调整不会清零已用量。` | 仅 `concurrency` 字段使用 `留空为不限；0 表示拒绝所有新请求；正整数为同时受理上限。调整只影响后续受理，不清零已用量。`；其他字段保持原帮助 |
| `web/src/shared/ui.tsx` 的 `LimitSummary` 首段 | `<period> UTC · 硬/软预算` | 追加 ` · 在途请求上限 N / 当前在途 M`；N=`limits.concurrency`（`null` 显示“不限”），M=`usage.concurrency` |
| `LimitSummary` 表格行 | `本地活跃并发` | `当前在途请求`；该行“有效上限/剩余”在 `limits.concurrency === null` 时显示“不限”（其他维度仍显示“无限”）；“已用 / 含预留”显示当前在途数 |
| `web/src/features/keys.tsx` 表格列 | 无 | 新增列 `在途请求（当前 / 上限）`，单元格 `${usage.concurrency} / ${limits.concurrency === null ? '不限' : limits.concurrency}`；数据复用该页已执行的逐 Key `GET .../limits`，不新增请求类型 |
| `web/src/features/limits.tsx` | 每张 Key 卡片渲染 `LimitSummary` | 不改结构；卡片标题已区分租户与 `独立Key限额`，在途上限/当前在途由摘要首段与表格行展示 |

展示语义：这是**读取时的快照**。保存限额后现有编辑器会关闭并重新读取当前页；管理员刷新、重新进入页面或点击刷新才会看到新的在途数，不新增轮询或推送。AC-1 的“刷新后仍在”由该读回路径满足。Key 卡片的摘要断言必须限定到被编辑的那张卡，不能命中上方同文本的租户卡片。

### D3 Playground 失败提示与错误契约

只有两个精确错误码显示并发专属提示；不得用 `tenant_*` / `key_*` 前缀匹配，否则未知错误码会被误报为并发拒绝。

| 错误码 | 中文原因（前置“调用失败：”） |
|---|---|
| `key_concurrency_exceeded` | `在途请求已达上限（该 API Key）。` |
| `tenant_concurrency_exceeded` | `在途请求已达租户上限（该租户全部 Key 合计）。` |

并发拒绝的完整版式（`#call-output` 内纯文本，不用 HTML 拼接）：

```text
调用失败：在途请求已达上限（该 API Key）。
错误码：key_concurrency_exceeded
Request ID：<id>
本次请求未触达上游，不计入 RPM、TPM 或费用；名额在请求结束后归还，本页不会自动重试，请稍后自行重发。
```

实现与判定规则：

1. **先取状态与 Request ID。** `requestId` 优先取 `X-Request-ID` 响应头；响应体可解析时回退 `body.request_id`。两者都缺失时显示 `Request ID：未知`，记录按钮禁用并说明原因。
2. **非 2xx 只读取一次错误体。** 读取为文本后尝试 JSON 解析；一个用户动作只发一次请求，不因解析失败自动重试。
3. **错误体分流（必须保留 HTTP 状态）：**
   - 空响应体：`调用失败：服务返回 HTTP <status>（空错误响应）。`
   - 非 JSON 文本：`调用失败：服务返回 HTTP <status>（错误响应不是 JSON）。`
   - JSON 语法错误（`JSON.parse` 抛出）：`调用失败：服务返回 HTTP <status>（错误响应无法解析）。`
   - JSON 合法但缺少字符串 `error.code`：`调用失败：服务返回 HTTP <status>（未识别的错误结构）。`
   以上四类都显示 Request ID、不显示并发专属原因、不声称未触达上游；它们不得被当成成功或并发拒绝。
4. **精确错误码分流。** 仅 `key_concurrency_exceeded` / `tenant_concurrency_exceeded` 走上表完整版式；其他已知码显示 `调用失败：<词典原因>` 并保留 Request ID；未知码显示 `未知错误（<code>）`，保留原码。非并发 429（次数/RPM/TPM）提示 `请稍后自行重发、调整限额或更换 Key；本页不会自动重试。`，不使用“限额窗口”口径。
5. **错误体读取中途取消或网络失败。** 用户主动停止（`AbortError`）标记为 stopped，不显示失败；其他读取错误保留已知 HTTP 状态与原可读提示，例如 `调用失败：服务返回 HTTP <status>（读取错误响应失败：<message>）`，并提示费用可能待确认；“费用可能待确认”用于无法确认是否计费的路径，并发 429 仍按“未触达上游”处理。
6. **200 已开始流式后失败按真实中断处理。** SSE 流内 `event: error` 帧使用同一错误词典，显示 `调用失败：<词典原因或未知码>` 与 `流已开始，费用可能待确认；本页不会自动重试。`，保留已接收内容；即使流内出现并发错误码，也不得显示入站并发拒绝版式、不得宣称“未触达上游 / 不计费用”。
7. **网络失败/流中断**：保留已收到内容，显示 `调用失败：流式接收中断（<message>）` 或现有可读文本，并提示费用可能待确认；不自动重发。
8. **记录入口**：`查看同Request ID日志` 在最近一轮 `requestId` 非空时启用；并发拒绝路径打开同 ID 的 `rejected` 记录。按钮保持单个，取最近一条非空 Request ID。
9. **选择已有 Key 路径**沿用同一映射与同一版式；401/403 的现有选择路径提示保持不变，不被并发文案覆盖。

### D4 是否增加 `Retry-After`

不加。名额何时释放取决于在途请求何时结束，网关没有可承诺的等待时间；返回 `Retry-After` 会暗示网关排队或定时重试，而现有契约明确不排队、不自动重试。README 说明客户端自行退避。

### D5 错误码族文档位置

沿用已在 `README.md` 落地的两节 H3：`### 并发限额拒绝` 与 `### 向量 / Embeddings`。要求保持：429 表格（两个错误码、触发范围）、Request ID 位置、0 上游尝试、不计 RPM/TPM/费用、不排队不重试、不返回 `Retry-After`、以“当前在途”为口径；向量入口当前不存在、不受本版保护、主线新增时接入同一额度并补真实 HTTP 回归。能力清单、安装后第 5/6 条与低延迟一节的措辞保持“在途请求上限/在途请求”。

### D6 业务语义不变

留空不限、`0` 拒绝新请求、正整数为同时受理上限；超限在触达上游前 429，不排队、不自动重试、不消耗 RPM/TPM/金额、0 次上游尝试；修改只影响后续受理，不中断在途、不清零已用量；Key 间独立但租户级共享上限仍约束全部 Key；成功、响应前失败、超时、取消、真实 TCP 断连均释放名额；SSE 在流结束前持续占用；重启释放未完成名额、保留上限、被中断请求不伪装成功。验收只读取 `usage.concurrency` 或等价管理计数。

### D7 错误契约不变

生成入口仍返回英文机器消息与稳定 `error.code`（`Request could not be completed: <code>`），`X-Request-ID` 与 `body.request_id` 同时存在。中文只出现在管理台 Playground，不进入生成 API 契约，避免影响既有调用方和上游错误语义。`web/src/shared/error-codes.ts` 中两个并发码的通用文案由“并发已满”改为“在途请求已达上限 / 已达租户上限”，但它只是通用词典；并发专属原因、错误码行、Request ID 行和“未触达上游”声明仍由 Playground 的分支组装。

## 3. 改动位置

### 3.1 React 管理台

1. `web/src/shared/copy.ts`：按 D2 更新 `keys` 与 `limits` 的页面说明。
2. `web/src/features/editors.tsx` 的 `limitsEditor`：标签数组把 `本地并发` 改为 `在途请求上限`；字段构造函数仅为 `concurrency` 提供专门 help，其余字段保持原帮助。提交体仍把空值转为 `null`，不改限额读写协议。
3. `web/src/shared/ui.tsx` 的 `LimitSummary`：表格行改为 `当前在途请求`；`concurrency` 的空上限显示 `不限`；首段追加 ` · 在途请求上限 N / 当前在途 M`。保持段落/表格子节点数量与顺序稳定，避免影响其他页面测试。
4. `web/src/features/keys.tsx`：在现有列中新增 `在途请求（当前 / 上限）`，使用 `row.resources.usage.concurrency` 与 `row.resources.limits.concurrency`；`null` 显示 `不限`。不新增列表请求。
5. `web/src/features/playground.tsx`：按 D3 重写 `gatewayFailure` 的并发分支（精确错误码、去除“限额窗口”）、非 2xx 错误体分流、HTTP 状态保留、流中错误与中断处理；`Round` 增加 `errorCode` 并在失败块渲染 `错误码：` 与 `Request ID：` 行。保持现有 `send` 的单次请求、`AbortController`、上下文过滤和导出逻辑不变。
6. `web/src/shared/error-codes.ts`：更新两个并发码的通用文案；不删除未知码原码回显。

### 3.2 `README.md`

按 D5 保持现有并发限额与向量入口说明；如文案与最终 UI 不一致，只做一致性修正，不新增独立 API 文档，不改历史 Run 文档。

### 3.3 测试与研发冲突消解

- 保留 `internal/relay/key_concurrency_test.go` 与 `internal/relay/key_concurrency_process_test.go` 两份 Go 覆盖，并按第 5、6 节核对与补齐；测试放进现有 `internal/relay` 分组，不登记新模块边界。
- 在 `web/tests/` 增加定向 React 回归（第 6.2 节），放入已有 `node-react-components` 分组；可新增 `limits-concurrency.test.tsx`、扩展 `playground.test.tsx`，不新建模块边界。
- 更新 `web/tests/` 中因文案变化失效的断言（例如 `tenant_calls_exceeded` 的纠正提示不再含“限额窗口”）。
- 更新 `tests/browser/console-visual.mjs` 的 keys/limits 列定义、摘要文本与编辑器标签；保持三视口定义一致。
- 更新 `tests/browser/console.mjs`：把 key-concurrency 阶段移植到 React 旅程（6.3）。当前文件有 Issue #112 与 main 的冲突标记，**保留 main 的 `sse`/`cancel`（含导出与停止）、`records-request-id`、`rotate` 阶段与 `selectOption` 用法**，把并发阶段插入到 `cancel` 之后、`records-request-id` 之前；删除冲突标记，不丢失主干断言。
- 更新 `tests/verify/main_test.go`：当前冲突标记按主干语义消解——冲突块采用 main 的原子发布 ready 回执（`.tmp` + rename）、`timeout_gate` 场景特定的发布顺序、`timeoutGateFixtureBudget` 与父上下文预算，不恢复直接重定向或更短父期限；删除 Issue #112 侧因采用 main 常量而不再使用的 `gateBudget` 局部变量，保证编译。Issue #112 侧对 `TestRunnerSIGTERMPersistsCleanup` 的非冲突原子回执修复（`.part` + rename）与本轮关心的 cancel-ready 竞态同类，保留它且不改变门禁判定语义。
- `package.json`：合并为单个 `scripts` 对象，保留 `build:console`、`typecheck:console`、`test:console`、`test`（`make verify`）、`verify`、`console-build`；不改变 `npm test` 指向完整 `make verify` 的契约。
- 已删除的 `internal/relay/web/workspace.js` 与 `tests/browser/workspace.test.mjs` 保持删除。

### 3.4 生产 Go 代码的修改边界

默认不改 `internal/relay/accounting.go`、`proxy.go`、`routed_proxy.go`、`console_*.go`、`server.go` 的路由与授权路径。仅当新增真实 HTTP 回归出现以下**实际缺陷**时最小修复并附回归：

- 某个终态路径未释放 `running=1`；
- 受理与计数存在瞬时超发；
- 拒绝路径产生上游尝试或消耗其他额度；
- 启动回收未释放 Key 级名额或改写被中断请求为成功。

修复必须保持现有语义，不得新增表、端点、排队器或第二套限流器；若修复需要改变产品契约（如排队、自动重试、多实例共享），停止并向需求节点回传，不在研发阶段自行扩大边界。架构审查提到的既有包职责、路由耦合、授权 SQL、Server 状态与控制台组织问题，如经证据确认在冻结基线已存在且本次未加重，只记录为历史债，不在本需求内重构。

## 4. 关键行为与失败处理

### 4.1 受理与拒绝（复用现状）

`Store.admit` 在单进程锁内串行执行：先按租户、Key 两个 owner 依次检查 Calls/RPM/TPM/Concurrency/Budget，全部通过才插入 `admissions(running=1)` 并提交；任一超限返回 `<owner.kind>_concurrency_exceeded`，事务回滚，拒绝记录经 `Store.Finish("rejected", code)` 结算，响应带 `X-Request-ID`。拒绝不产生 `attempt_dispatches`/`request_attempts`，也不计入其他额度。设计不改变该顺序。

### 4.2 名额释放路径（需由回归逐条证明）

| 终态 | 机制 | 用户可观察结果 |
|---|---|---|
| 普通成功 | 上游响应体完整读取并成功结算后（写回客户端前）`finish("success")` → `settleAdmission` 置 `running=0` | 下一次同 Key 调用可受理 |
| SSE 正常 `[DONE]` | `streamFinish("success")` 后才发送 `[DONE]` | 流结束前在途保持；结束后归零 |
| 受理后、响应前上游失败 | `classify`→`respond`→`finish` | 客户端收到 502/504 与 Request ID；名额释放 |
| 主动取消（SSE/普通） | 请求 context 取消；`finish` 覆盖为 `canceled/client_canceled` | 本地结束；记录非成功；名额在服务端观察取消后释放 |
| 客户端真实 TCP 断连 | 连接关闭 → 请求 context 取消 → 上游请求中止 / 下游写失败 → `finish` | 在途数在有限等待内归零；记录非成功 |
| 超时 | `TotalTimeout`/`AttemptTimeout` → 504 或流内 error | 名额释放；下一次可受理 |
| 重启 | 启动扫描 `admissions.running=1`，逐条 `settleAdmission` + `request.recover` 审计 | 在途归零；上限保留；原请求 `process_interrupted`，未知用量不补零 |

重复/迟到终态按 `request_id` 幂等，不重复释放。SSE 在流未结束（包括已发送首帧但未 `[DONE]`）期间必须持续占用；回归在第 3 个请求被拒的同时核对两个流仍未结束。

### 4.3 限额修改与重启的用户可观察结果

| 操作 | 管理台/调用方看到什么 |
|---|---|
| 调高上限（2→3，在途 2） | 保存后读回上限 3；第 3 个请求立即受理；已受理请求不中断 |
| 调低上限（3→1，在途 3） | 读回上限 1、当前在途 3；新请求 429；已有 3 个继续；释放到 0 后新请求受理 |
| 设为 0 | 上限 0；已有在途继续；所有新请求 429，Playground 显示中文原因、错误码与 Request ID |
| 清空 | 读回显式 `"concurrency": null`；摘要显示“在途请求上限 不限 / 当前在途 0”；Key 列表显示 `0 / 不限`；新请求恢复受理；历史用量不清零 |
| 重启（上限 1，1 个在途） | 原连接结束；上限仍为 1、当前在途 0；原请求显示“进程中断”与待确认，不显示成功；同 Key 新请求 200，再并发一个 429 |

在途数只用作受理判断与展示，不用 RPM/TPM/金额代替；管理台显示是读取时快照，不承诺实时推送。

### 4.4 UI 失败处理

- 限额保存失败（403/409/503）沿用现有编辑器错误提示与“安全读回”语义，不乐观更新页面。
- Playground 非 2xx 按 D3 分流；并发 429 显示完整版式；非 JSON/空/语法错误/缺字段保留 HTTP 状态并显示 Request ID；网络错误与流中断保留已接收内容与费用待确认提示，不自动重试。
- 响应头缺失时用 body `request_id` 填充；两者都缺失时禁用记录按钮并明确说明。
- 任何路径都不得在页面、日志或证据中输出应用 Key、上游凭据或消息正文。

## 5. 受控上游与回归夹具

使用明确标注的测试上游，不接真实供应商；每个子测试使用独立临时安装与随机端口。在 `governedInstallationWithHandler` 基础上构造 `keyConcurrencyInstallation(test)`（真实 HTTP 监听），把模型收敛为**单一受控候选**（参考 `meteringInstallation` 的配置方式），使 dispatch 次数与失败重试可预测；租户在途上限默认留空（跨 Key 与租户共享子测试除外）。本轮生命周期用例只以真实 HTTP 运行；如另加进程内补充，只覆盖 hold/admission 模式，不把 hijack/断连/超时当作进程内证据。按请求体 `messages[0].content` 选择模式：

| 模式标识 | 受控上游行为 | 用途 |
|---|---|---|
| `kc hold` | 记录已到达；阻塞直到测试发放一个释放令牌或请求 context 结束；随后返回普通 200 响应 | 普通请求共享额度、N+1 拒绝、限额变更、跨 Key |
| `kc sse hold` | 返回 `text/event-stream`，发送一个合法 chunk 并 Flush；等待释放令牌或 context 结束；再发送 usage chunk 与 `[DONE]` | SSE 结束前持续占用、结束后释放 |
| `kc fail before response` | `http.Hijacker` 取得连接，`SetLinger(0)` 后直接关闭，不写任何响应字节 | 受理后、响应前失败（客户端收到 502） |
| `kc slow` | 记录已到达后阻塞到 context 结束/固定延时，不返回响应 | 超时释放（该子测试把 `Config.TotalTimeout`、`AttemptTimeout` 设为约 300ms） |

释放令牌使用带缓冲 channel，一个令牌释放一个在途请求；测试按“发放一个 → 轮询 `usage.concurrency` 减一”验证逐个释放，不依赖请求完成顺序。真实 TCP 断连不使用 `context.Cancel`：测试用 `net.Dial` 连接 relay，手工发送带 `Content-Length` 的 HTTP/1.1 SSE 请求，读取响应头与首个 `data:` 帧后对 `*net.TCPConn` 执行 `SetLinger(0)` + `Close()`（RST），再以 5 秒为上限轮询 `usage.concurrency==0`，随后发起新请求断言 200。若 5 秒内未释放，视为实现缺陷调查，不放宽断言。

夹具自身的失败处理必须满足：

1. **清理无条件释放。** 每个持有请求的夹具用 `defer` 关闭释放 channel / 取消 context；即使断言失败或提前 `Fatalf`，也不会留下阻塞的 handler 或等待 goroutine。释放操作非阻塞（缓冲 channel 或 close），重复释放安全。
2. **探针上下文有界。** 超时探针与“等待在途归零”的轮询都使用自身上下文/截止时间（如 5 秒），不依赖服务端配置或测试全局期限；到期后给出可归因错误（包含最后观察值），不以固定 `time.Sleep` 代替断言。
3. **慢上游可及时释放。** `kc slow` 在 `r.Context().Done()` 或独立计时器任一触发时返回/退出，不因测试提前结束而泄漏 goroutine。
4. **goroutine 不直接调用 `testing.T`。** 并发请求的结果经带缓冲 channel 交回主 goroutine 断言；主 goroutine 在读取结果前不提前结束测试，避免 “Log in goroutine after test has completed”。重启测试还需断言客户端可见结果为非成功（错误或非 2xx），而不只检查持久记录。
5. **子进程日志先排空再回收。** 失败时 `Kill` 子进程后先等待扫描 goroutine 读到 EOF（有上限，如 5 秒），再 `Wait` 回收；不得先 `Wait` 关闭管道读端而丢掉 panic/race 尾部。等待本身有界，不为了诊断引入无限等待。
6. **无敏感数据。** 测试只使用 `t.TempDir()` 与随机端口，不读取用户安装、供应商或凭据；日志与证据不包含 Key、令牌或消息正文。

Key 级重启复用现有真实子进程模式：父测试创建独立安装、租户、受控上游、模型与 Key，仅给 Key 设置 `concurrency=1`；子进程打开同一安装并监听随机端口；父测试发起一个阻塞在受控上游的请求后 `Kill` 子进程，再启动新子进程。重启后读取 `GET tenants/{t}/keys/{id}/limits`，断言 `limits.concurrency==1`、`usage.concurrency==0`；原请求详情为 `process_interrupted` 且非成功；同 Key 新请求 200，持有期间第二个请求 429。不新建第二套 worker 或第二套夹具。

新增测试必须能通过 `-race -count=1`。

## 6. 验证计划

### 6.1 实际入口

| 层级 | 命令 | 说明 |
|---|---|---|
| 定向 Go（真实 HTTP） | `go test ./internal/relay -run 'TestKeyConcurrency' -count=1 -v` | 主机执行；含普通/SSE/取消/断连/超时/限额变更/跨 Key |
| Key 级重启 | `go test ./internal/relay -run 'TestKeyConcurrencyRealProcessCrashRecovery' -count=1 -v` | 真实子进程、随机端口 |
| React 组件与前端契约 | `make frontend-test`（即 `console-build` + 错误码 + `tsc` + `vitest` + Node 测试） | 含 `web/tests/**` 与 `tests/browser/*.test.mjs` |
| 浏览器 | `make browser` | 实际 Go 服务 + 受控上游 + Playwright Chromium，三视口 |
| 选测定向 | `make verify-change` | 登记固定入口；按改动命中 `go-relay` / `node-react-components` / `browser-console-quick` / `full-quick` |
| 完整固定回归 | `make verify` | 同一候选必须实际 exit 0 并保留回执 |
| 架构 | `make architecture-check` | 本节点已用检查器得到 `conformant`；研发同版重跑 |

本节点沙箱不能监听本地端口，真实 HTTP 与浏览器只能由项目固定主机 Connector 执行；进程内测试、静态 `browser.check`、构建成功都不作为真实 HTTP/UI 证据。同版候选必须由研发在主机执行上述入口并保存真实日志/回执，再由双工具审查与独立 QA 核对。

### 6.2 AC → 证据映射

| AC | 最小新增证据 |
|---|---|
| AC-1 | React 组件：`LimitSummary` 显示 `在途请求上限 2 / 当前在途 0`、行名“当前在途请求”、空上限显示“不限”、0 显示 0；编辑器标签“在途请求上限”与专属帮助。浏览器：Key 限额页保存 2 后读回仍为 2，摘要限定到该 Key 卡片；清空后显示“在途请求上限 不限 / 当前在途 0”，Key 列表 `0 / 不限`。Go：`GET .../limits` 读回一致 |
| AC-2 | Go 真实 HTTP：全新安装、上限 2，2 个普通请求同时阻塞且都 200、在途 2；第 3 个 429。另一全新安装、上限 2，2 个 SSE 各收到首帧、在途 2、流未结束时第 3 个 429；逐个释放后流结束、在途归 0 |
| AC-3 | Go 真实 HTTP：上限 2 在途 2 时第 3 个 429、`error.code=key_concurrency_exceeded`、`X-Request-ID` 与 body `request_id` 一致；受控上游 dispatch 计数仍为 2；管理详情 `rejected`、attempts 0；前后完整 `usage` 的 calls/rpm/tpm/fee/reserved/pending 不变 |
| AC-4 | Go 真实 HTTP：①普通成功、SSE 正常 `[DONE]`；②`kc fail before response` 后 502 且下一次 200；③SSE 主动取消后下一次 200；④原始 TCP RST 后在 5 秒内归零且下一次 200；⑤`kc slow` + 短超时后 504 且下一次 200。每项同时核对客户端结果、`usage.concurrency`、下一次调用 |
| AC-5 | Go 真实 HTTP：2→3 第 3 个受理；3→1 第 4 个 429、已受理继续；释放到 0 后新请求受理；在途 1 设为 0 新请求 429、已有正常结束；清空后恢复受理；全程 calls/fee 不清零。浏览器读回上限与当前在途；清空读回显式 `concurrency:null` |
| AC-6 | 真实子进程重启：重启后 Key 上限仍 1、在途 0；原请求 `process_interrupted`/非成功且客户端可见结果非 2xx；同 Key 新请求 200，再并发 429 |
| AC-7 | Go 真实 HTTP：未设租户上限时 Key A/B 各限 1，A 占满不影响 B；A2/B2 均 429；结束后各自恢复。再设租户并发 1：A 在途时 B 429（Key 槽位空闲也不绕过租户上限） |
| AC-8 | React 组件：普通 HTTP 与 SSE 的 `key_concurrency_exceeded` 拒绝显示中文原因、`错误码：`、`Request ID：`，记录入口可用；未知码、非 JSON、空体、JSON 语法错误、缺字段保留 HTTP 状态且不显示并发原因；流已开始后的错误不显示入站并发版式、不宣称无费用；一次动作只发一次 `fetch`。浏览器：Key 上限 0 时手工普通与“选择已有 Key”SSE 均被 429 并显示完整版式，记录打开同 ID“已拒绝”；上限 1 时 Node `fetch` 占用一个外部 SSE 名额，Playground 被 429，释放后 200；受控上游 dispatch 不因拒绝增加 |
| AC-9 | 同版 `make verify-change` 实际 exit 0 回执 + 完整 `make verify` 实际 exit 0 回执、双工具审查回执、独立 QA 回执；证据列出命令、受控上游、真实供应商 Not Run、向量/Embeddings Not Run |

### 6.3 浏览器 `key-concurrency` 阶段（`tests/browser/console.mjs`）

阶段放在现有 Key 签发、手工调用、SSE、取消（含主干新增的导出断言）之后，`records-request-id` 之前；使用已签发的 `issued.key` 与标题为 `Application <width>` 的 Key。三个视口（390/1280/1440）都执行，保持 390px 无横向溢出。

1. 轮询辅助 `keyConcurrencyLimits` 先校验 `/limits` 响应形状（`limits`/`usage` 对象且 `usage.concurrency` 为数字），失败时抛出包含状态和最后观察值的可归因错误；`waitForKeyConcurrency` 以 5 秒为上限轮询。
2. “配额与预算”内把定位限定到该 Key 卡片（`.card` 过滤 `Application <width>`），点击“调整Key限额”，填“在途请求上限”2；在保存前轮询服务端在途为 0（前面取消/停止可能尚未完成），再保存并读回；卡片内等待“在途请求上限 2 / 当前在途 0”。
3. “API Keys”断言该行“在途请求（当前 / 上限）”单元格为 `0 / 2`。
4. 回到限额页把上限设为 0，保存并读回；卡片内“在途请求上限 0 / 当前在途 0”，Key 列表 `0 / 0`。
5. Playground 普通调用（手工输入）：记录上游 dispatch 前值；用“点击 + waitForResponse”同一 `Promise.all` 发出一次；断言 429、`X-Request-ID`、`#call-output` 含“在途请求已达上限（该 API Key）。”、“错误码：key_concurrency_exceeded”、“Request ID：<id>”；dispatch 计数不变；打开同 ID 记录，详情含同一 ID 且状态“已拒绝”，关闭。
6. Playground SSE 调用用“选择已有 Key”来源：选择该 Key 与模型、勾选 SSE，同样单次发送；断言 429 与同样的中文原因/错误码/Request ID，dispatch 不变；测完取消勾选并切回手工来源，证明选择路径不绕过限额。
7. 上限改为 1，保存读回；Key 列表 `0 / 1`。用 Node `fetch` 发起一个 `controlled cancel input` 的外部 SSE 并读取首帧，轮询该 Key `usage.concurrency==1`，Key 列表 `1 / 1`。
8. Playground 普通调用被 429（完整版式）；`controller.abort()` 关闭外部 SSE；轮询到在途 0；Playground 再调用 200（受控上游响应）。
9. 清空该 Key 在途上限并读回：卡片内显示“在途请求上限 不限 / 当前在途 0”；服务端读回断言 `limits` 为对象、显式包含 `concurrency` 且值为 `null`、`usage.concurrency==0`（缺字段或缺少 `limits` 不算通过）；再回“API Keys”断言该行单元格 `0 / 不限`，且断言限定到本次编辑的 Key 行。
10. 继续主干的轮换/搜索/邀请等阶段；清空后不残留 Key 级上限。

浏览器阶段的失败处理：点击与响应等待放在同一 `Promise.all`，点击失败立即暴露；`dispatches` 读取受控上游 `/test/facts` 的辅助函数与 `console-faults.mjs` 共用一份实现（导出复用或抽到同一测试模块），不复制环境变量、凭据和路径字面量；所有断言使用脱敏诊断值。

### 6.4 证据边界

- 真实 HTTP/SSE/浏览器由主机 Connector 执行并保留 `verify.log`、`state.json`、浏览器产物；本节点不生成这些回执。
- 真实供应商并发 **Not Run**（无凭据、无供应商响应）；受控上游不是供应商集成证据。
- 向量 / Embeddings **Not Run / 待集成**：入口不存在，不能宣称受在途额度保护。
- 多实例/分布式共享额度为**非目标**，不作通过条件。
- 证据与回写使用脱敏内容，不提交数据库、密钥、会话、本机路径或含敏感的日志。

## 7. 风险、未决与回退

| 风险 | 处理 |
|---|---|
| React 文案改动影响既有组件/浏览器精确选择器 | 同一候选更新 `web/tests`、`console-visual.mjs` 与 `console.mjs`；不放宽断言、不只改测试不改文案 |
| 冲突消解丢失主干旅程（导出、停止、精确 Request ID 查询） | 保留 main 侧阶段与 `selectOption` 用法，只在 `cancel` 后插入并发阶段；删除冲突标记后逐段核对主干断言 |
| 清空限额断言命中租户卡片导致假通过 | 卡片断言限定到 `Application <width>`；服务端回读显式 `concurrency:null`，缺字段失败；Key 列表再读 `0 / 不限` |
| 非 JSON/空错误体被误报为并发拒绝或成功 | D3 分流；React 测试覆盖空体、非 JSON、语法错误、缺字段、读取中断与未知码 |
| 流已开始后的错误被显示为入站并发拒绝或“无费用” | 流内错误走真实中断文案；测试断言不含“未触达上游/不计费用” |
| `LimitSummary` 新增文本破坏其他页面测试 | 合并进现有首段，保持节点顺序；跑整套 `node-react-components` |
| 新增列在 390px 溢出 | 使用短列头 `在途请求（当前 / 上限）` 与紧凑单元格；浏览器 390px 检查根节点不横向溢出 |
| 真实 TCP 断连检测依赖 Go 取消传播，可能不是瞬时 | 以 5 秒为上限轮询；未释放按缺陷调查，不把 `context.Cancel` 当作断连证据 |
| 夹具失败时卡住测试关闭或丢日志尾部 | 5 节：无条件释放、探针自身上下文有界、goroutine 经缓冲 channel、先排空再 `Wait` |
| 子进程重启竞态（端口/启动就绪） | 复用现有 `RECOVERY_READY` 就绪行与 10 秒启动上限，不缩短现有等待 |
| 超时测试改短 `TotalTimeout` 可能影响同夹具其他子测试 | 超时子测试使用独立安装与独立夹具实例，不共享配置 |
| 存储 degraded 时拒绝新请求 | 不作为“名额已释放”证明；相关场景不在本轮 AC 内 |
| 无生产缺陷 | 回退只需还原 React 文案/提示、README、测试与冲突消解；无 schema 或数据迁移，不影响已持久化的限额与历史 |

无阻塞性需求缺口。若研发阶段发现必须改变业务规则（排队、自动重试、多实例共享、向量入口）才能满足某条 AC，停止实现并交回需求节点；当前不需要用户澄清。

## 8. 交研发清单

1. 按 D2/3.1 完成 React 文案与展示，保持 D3 的准确文案、错误体分流与展示位置。
2. 按 D3 完成 Playground 的并发专属提示、HTTP 状态保留、未知码、流中错误与中断处理；`error-codes.ts` 只更新通用文案。
3. 保留并核对 `key_concurrency_test.go` 与 `key_concurrency_process_test.go`，覆盖 6.2 全部 AC；按 5 节修正夹具的清理、上下文、goroutine 与日志排空问题。
4. 新增/更新 `web/tests` 定向回归，覆盖 AC-1、AC-5、AC-8 的 React 行为与错误边界。
5. 消解 `tests/browser/console.mjs`、`tests/verify/main_test.go` 冲突并合并 `package.json` 的 `scripts`；按 6.3 移植 key-concurrency 阶段，保留主干旅程与门禁夹具语义。
6. 更新 `console-visual.mjs` 的 keys/limits 定义，跑三视口浏览器旅程。
7. 在主机执行 6.1 的定向 Go、Key 级重启、`make frontend-test`、`make browser`、`make verify-change`、完整 `make verify`、`make architecture-check`；记录实际命令、退出码、受控上游、失败证据与未验项。
8. 不改 `architecture.json`；不新增表、管理端点、第二套计数器；不改 RPM/TPM/金额语义；不恢复已删除的 workspace 文件。
9. 交付说明区分：已完成的代码/测试、已通过的本地入口、需主机 Connector 的真实 HTTP/浏览器证据、独立 QA 与真实供应商 Not Run；不把设计或实现完成说成验收通过。

## 9. 本节点执行与边界

- 工作区 HEAD `58f6dcb111345f1d5043fd651f534fd7bed126ae`，与交付基线一致。
- 已核对当前主干 React 落点：`web/src/shared/copy.ts` 页面说明、`web/src/features/editors.tsx` 的 `limitsEditor`、`web/src/shared/ui.tsx` 的 `LimitSummary`、`web/src/features/keys.tsx` 列定义、`web/src/features/playground.tsx` 的 `gatewayFailure`/错误体处理、`web/src/shared/error-codes.ts` 的并发码文案。
- 已执行 `python3 -I .harness/archcheck/inspect_project.py`，结果 `status=conformant`，快照 `8ffcfa37894af7d3372320dafc015708d15b59ecd095df8a2cd2f71dd122c6b2`；`architecture.json` 与当前 React 模块划分匹配，无需更新。
- 已阅读上一候选的 `harness-output/code-review/report.md`，把夹具清理、goroutine、日志排空、浏览器辅助形状校验、清空后 Key 列表回读等发现转化为 5、6 节的设计约束；未修改审查器、架构配置或原始产物。
- 工作树中存在研发未完成的 `tests/browser/console.mjs`、`tests/verify/main_test.go` 冲突标记与 `package.json` 重复 `scripts`；本设计节点不修改这些实现文件，由研发按 3.3 消解。
- 未执行：完整 `make verify`、`make verify-change`、真实监听 HTTP/SSE、浏览器 Playground 旅程、Key 级重启、双工具审查、独立 QA、真实供应商并发。本节点沙箱不能监听本地端口；这些必须由主机 Connector 在后续节点执行。
- 本节点只更新本设计文档，未改源码、测试、`architecture.json`、历史 Run 或项目级契约；未提交、推送或创建 PR，由平台 Connector 负责。
