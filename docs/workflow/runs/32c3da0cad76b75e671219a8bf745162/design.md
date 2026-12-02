# Issue #171 设计方案：在 Playground 安全选择已有网关 Key

- Run：`32c3da0cad76b75e671219a8bf745162`；节点 design；执行 4；日期 2026-12-03
- 基线：`main` `7c0e0b970f1860367d393465df2ce32c395446df`（第 04 项 PR #152 多轮流式 Playground、第 15 项 PR #170 导出均已在主干）
- 需求：`docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/requirements.md`（下称“需求”），规则 R1–R12、验收 AC-1–AC-8
- 结论：**Ready for Development**。服务端新增一条会话认证、按 Key ID 复核身份的网关入口，复用既有请求生命周期；浏览器只取得 Key ID/安全标识，从不取得原 Key；前端增加“调用来源”切换与按 Key 授权的模型交集。无 schema、无新错误码、无包边界变化。
- 执行 8/11 架构返工：Key 可用性与可调用 chat 模型改由服务端在 Key 列表中派生（`usable`/`chat_models`），前端不再重算生命周期或模型授权；每次尝试前的身份复核仍由身份 seam 持有，不向路由循环注入鉴权回调。产品行为、接口错误语义与验收不变。

## 1. 目标与不变式

用户进入「调用测试」后可两种来源之一发起调用：

1. **手工输入 Key**（现状，默认）：浏览器直连 `/v1/chat/completions`，携带 `Authorization: Bearer <原 Key>`；
2. **选择已有 Key**（新增）：浏览器请求控制台会话认证的 `/admin/api/workspace/playground/chat/completions`，只携带 Key ID；服务端按 Key ID 在同一受理事务内复核调用者角色/指派、Key 归属与状态，然后走既有路由、限额、SSE、日志与结算。

硬性不变式（对应需求 R1、R4–R7、R11、R12）：

- 原 Key 不出现在选择路径的列表响应、调用请求/响应、页面地址、浏览器存储、导出、服务端日志中；服务端不恢复、不缓存、不新存可恢复原 Key。
- 选择路径不得绕过 `admit`、限额、幂等、记录或用量提交；与手工路径使用同一 Key 身份、同一额度账户、同一记录结构。
- 平台/租户管理员身份、`include_ungranted` 目录能力都不扩大所选 Key 的可调用模型。
- 手工路径、一次性展示、「显式用于调用测试」、既有 Playground 行为与错误文案保持不变。
- 不新增角色、表或字段；不改变 `/v1/chat/completions`、`/v1/models` 的应用契约。

## 2. 现状核对（设计输入）

| 事实 | 位置 |
| --- | --- |
| 网关只按 `Authorization: Bearer mr_...` 摘要识别 Key；`identifyKey` 返回 Key ID | `internal/relay/console.go:146-164`；`internal/relay/console_keys.go:390-416` |
| `admit` 在受理事务内用原始凭据再次 `generationIdentity`，再校验 Key∩租户模型授权、幂等、租户状态与两级限额 | `internal/relay/accounting.go:127-314` |
| 请求生命周期（记录、快照、attempt、SSE、取消、用量提交）集中在 `generate`/`routedGenerate` | `internal/relay/proxy.go:19-182`；`internal/relay/routed_proxy.go:13-313` |
| 管理 API 的会话、Origin、CSRF 校验在 `admin()` | `internal/relay/server.go:199-301` |
| 租户 Key 列表已按角色限定可见性（管理员全部、开发者仅诊断指派、财务只读可见），并返回 `id/name/hint/application/enabled/expires_at/revoked/models`，不含摘要 | `internal/relay/console_keys.go:67-82,168-205` |
| 角色解析 `scopedRole` 以 `*sql.Tx` 为参数 | `internal/relay/identity.go:99-107` |
| Playground 现有模型目录、来源与发送逻辑 | `web/src/features/playground.tsx:76-97,112-273,298-365` |
| 浏览器旅程的 Playground 阶段、Keys 创建与限额阶段 | `tests/browser/console.mjs:684-849,982-1128` |

## 3. 方案总览与改动位置

| 层 | 文件 | 改动 |
| --- | --- | --- |
| 网关生命周期 | `internal/relay/proxy.go` | 抽出 `serveGeneration`，把“请求身份”变成显式 seam（`gatewayIdentity`）；`generate` 保持原签名与 Bearer 行为 |
| 受理规则 | `internal/relay/accounting.go` | 新增 `admitWith(..., confirm)`；原 `admit` 委托并保持 Bearer 语义（既有测试不需改） |
| 控制台适配 | `internal/relay/console_playground.go`（新增） | 路由与请求校验、按 Key ID 的可见性/可用性复核、`gatewayIdentity` 构造、角色复核 helper 接入 |
| 角色查询 | `internal/relay/identity.go` | 抽出 `roleFor(query identityQuery, ...)`；`scopedRole` 委托，调用方签名不变 |
| 路由 | `internal/relay/server.go` | 在 `admin()` 的 schema≥3 分支中、`identityAPI`/`consoleAPI` 之前分发新路由（流式响应不占 `server.mu`） |
| 前端功能页 | `web/src/features/playground.tsx` | 来源切换、Key 列表与授权模型交集、选择路径发送、失效/重选/恢复、错误文案 |
| 样式 | `web/src/styles/app.css` | 新增 `.choice-picker` / `.choice-option` 单选胶囊（沿用现有 token） |
| 文档 | `docs/engineering/console-architecture.md` | 补充新入口契约与“Playground 网关调用绕过 ApiClient 的既有例外”说明 |
| 测试 | `internal/relay/console_playground_test.go`（新增）、`web/tests/playground.test.tsx`、`tests/browser/console.mjs` | 见 §8 |

不改动：`/v1/*` 路由、`protocol.go`、`routed_proxy.go`、限额/结算/账单算法、Key 创建/编辑/轮换/撤销、一次性展示、`error-codes.ts`（无新错误码）、`architecture.json`。

## 4. 服务端设计

### 4.1 新入口契约（受影响的公开接口）

```text
POST /admin/api/workspace/playground/chat/completions?tenant=<tenant_id>
Cookie: mr_session=<session>            (现有 HttpOnly 会话)
Origin: http://<authority>              (现有写请求来源校验)
X-CSRF-Token: <session csrf>            (现有 CSRF 校验)
X-Console-Key-ID: <app key id>          (Key ID，非秘密，不是摘要)
Idempotency-Key: <uuid，可选>            (语义与 /v1/chat/completions 相同)
Content-Type: application/json
Body: 与 /v1/chat/completions 完全相同的白名单字段（model/messages/stream/...）
```

- 选择 Key 放在请求头而不是请求体：`validateRequest` 的字段白名单会拒绝未知字段（`internal/relay/protocol.go:177`），放进 body 要么污染上游请求，要么需要改动公共网关契约；放进查询串则会进入页面地址与访问日志。Header 是三者中唯一不改变 `/v1` 契约、也不进入 URL 的落点。
- 租户用查询参数：与 `ApiClient`/`scoped` 的既有作用域表达一致；服务端不信任它，只用它做作用域一致性校验（Key 的 `tenant_id` 必须等于它）。
- 该路由**不读取 `Authorization`**：携带 Bearer 不会改变身份；原 Key 在服务端只可能以摘要形式存在，选择路径也不需要它。
- 公共 `/v1/chat/completions` **忽略 `X-Console-Key-ID`**，因此不存在“公共网关被该头绕过”的路径。
- 成功响应与失败响应包（`X-Request-ID`、SSE 帧、`{"error":{"code",...},"request_id"}`）与公共网关完全一致，前端沿用同一解析器。
- 路由前置失败：方法不符 `405 method_not_allowed`；无会话 `401 unauthorized`（无 `X-Request-ID`）；缺/非法 CSRF 或来源 `403 invalid_csrf`/`untrusted_origin`；未指定租户 `400 tenant_required`；`X-Console-Key-ID` 缺失或格式非法 `400 invalid_request`。这些都不产生网关记录（请求尚未进入网关生命周期）。

### 4.2 身份 seam（`gatewayIdentity`）

`proxy.go` 把当前 `generate` 的主体抽为 `serveGeneration(writer, request, endpoint, identity)`。身份只保留三个事实：

```go
type gatewayIdentity struct {
    KeyID   string                          // 写入 requests.key_id、幂等与限额归属
    OK      bool                            // 进入请求生命周期前的身份结论
    Refresh func() (string, bool)           // 在 server.mu 内、Start 前复核（对应现有 appID）
    Confirm func(transaction *sql.Tx) bool  // 在 admit 的受理事务内复核（对应现有 generationIdentity）
}
```

- Bearer 路径：`KeyID/OK` 来自 `identifyKey`；`Refresh` = `appID(request)`；`Confirm` = `generationIdentity(tx, credential) == KeyID`。行为与现状逐项一致。
- 选择路径：`KeyID` 来自 `X-Console-Key-ID`，其余见 §4.3。
- `serveGeneration` 中 `record.KeyID = identity.KeyID`，其余流程（MediaType、请求体上限、目录/授权预检、快照、能力检查、Start、`admitWith`、`routedGenerate`）不变。

### 4.3 受理事务内按 Key 身份复核（核心）

`admit` 的原始凭据复核（`accounting.go:136-146`）替换为 `confirm(transaction)`；新增 `admitWith`，原 `admit` 保留为 Bearer 包装（`console_process_test.go:741` 等既有直接调用不受影响）。

选择路径的 `consoleKeyAccess(query identityQuery, principal, tenantID, keyID, now) (exists, usable bool)` 依次复核：

1. `key_controls` 联接 `app_keys` 取 `tenant_id/enabled/revoked/expires`；不存在 → `exists=false`。
2. `tenant_id == 请求的 tenantID`（跨租户一律视为不存在，不泄露名称/状态）。
3. `enabled=1`、`revoked=0`、`expires` 为空或 `now < expires`。
4. 存在至少一个 `key_generations.retired=0` 的代际（与“存在可用凭据”等价；轮换后同一 Key 身份继续可用）。
5. `roleFor(query, principal, tenantID)`：平台管理员在该租户存在时为 `administrator`；否则取 `memberships`（要求 `users.active=1`）。
6. 角色为 `administrator` 或（`developer` 且 `key_diagnostic_members` 有该 Key 的指派）；`finance`、非成员、未指派开发者一律不可用。
7. **不在此检查租户 `active`**：租户暂停由 `admit` 既有的 `tenant_paused` 分支返回 `403`，沿用需求 R5/AC-5 的语义。

`confirm` 在受理事务内重新执行同一函数，因此“选中后撤销/停用/过期、模型或租户授权变更、调用者角色或诊断指派撤销”在下一次调用立即生效。`Refresh` 在 `server.mu` 内、`Start` 前再执行一次（对应现状 `appID` 二次确认）；即便它与 `Confirm` 之间的毫秒级窗口发生变化，最终由受理事务内复核兜底。

错误语义（全部复用现有错误码，无词典变更）：

| 情形 | 结果 |
| --- | --- |
| Key 不在本租户 / 不存在 | 记录 `401 unauthorized`，`key_id` 留空，不触达上游 |
| Key 存在但撤销/停用/过期/无可用代际/角色或指派不再有效 | 记录 `401 unauthorized`，`key_id` 记为该 Key，不触达上游 |
| 租户暂停 | `403 tenant_paused`（`admit` 现有分支） |
| 模型不在 Key∩租户授权 | `403 model_forbidden`（目录预检与受理事务各一次） |
| 模型停用/不存在 | `404 model_unavailable` |
| 能力不匹配 | `400 model_not_chat` |
| 限额 | `429 key_*_exceeded` / `tenant_*_exceeded` |
| 幂等冲突/重放 | `409 idempotency_conflict` / `logical_call_already_exists`（重放带原 `X-Request-ID`） |
| 存储失败 | `503 storage_unavailable` |

### 4.4 计量、限流、幂等与日志归属

全部沿用既有实现，选择路径没有独立旁路：

- `record.KeyID` = 所选 Key，`admissions`/`charge_entries`/`requests` 均按该 Key 归属；租户账户仍由 Key 记录派生，不接受客户端提交的归属。
- Key 与租户两级 `calls/rpm/tpm/concurrency/budget` 同时生效，流式调用同样占用并释放并发。
- `Idempotency-Key` 以 `(key_id, operation)` 为键；选择路径与手工路径对同一 Key 的操作标识空间一致。
- 上游请求只使用既有上游凭据（`routed_proxy.go:128`），不转发 `X-Console-Key-ID`、Cookie 或 CSRF。
- 拒绝在 `Start`/`admit` 阶段按既有规则落记录；列表读取（§5.2）是只读 GET，不产生记录、不改变用量。

### 4.5 隐私

选择路径从不接收、解密或缓存原 Key；`hint`/Key ID 是仅有的标识。`requests` 表不新增列；“调用来源”不需要新字段——`key_id` 已能定位归属，来源差异属于请求入口而非业务事实。服务端日志不记录请求体或凭据（现状如此），新增代码不引入日志。

## 5. 客户端设计

### 5.1 调用来源（R1、AC-2、AC-7）

- 表单新增单选组 `role="radiogroup" aria-label="调用来源"`，选项 **「手工输入 Key」（默认）** 与 **「选择已有 Key」**，使用新增 `.choice-picker`/`.choice-option` 胶囊样式（复用现有 token）。
- 两个来源的控件始终挂载，非当前来源的控件 `disabled`，其值保留：这样能同时保留手输内容与已选 Key，且界面始终显示来源。另有一行 `#call-source-summary` 明确“本次调用来源：手工输入的应用 API Key / 已选 Key「名称 · hint」”。
- **默认手工**：手输路径与一次性交接（`consumeHandoff` 的 key/model）保持基线行为；既有旅程与组件测试无须改默认路径。“显式用于调用测试”仍把手输 Key 填入并走手工来源，不自动改成选择 Key。
- 发送严格按当前来源选路，**不存在静默回退**：选择来源不可用时给出错误，不会改发手输 Key。
- 移除 `#call-key` 的 `required` 属性：选择来源下该输入为空是合法状态；手工来源仍由既有 JS 校验（`playground.tsx:119`）给出「请先输入应用 API Key」。原生必填只会阻止选择路径提交，属于必须移除的耦合。

### 5.2 Key 列表与模型交集（AC-1、AC-3）

- **复用现有租户 Key 列表** `GET /admin/api/tenants/{tenant}/keys`（只读，不做额外投影）：服务端已按作用域与角色过滤（管理员全部、开发者仅诊断指派），响应字段都是调用者本就可读的管理字段；页面只渲染 `id/name/application/hint/enabled/revoked/expires_at/models`，**不渲染 `generations`、`diagnostic_members`，也从不请求/显示摘要或原 Key**。
- 进入选择来源（或点「重新读取 Key 与模型」）时按需加载，手工路径不增加任何请求：
  - `c.collection(c.tenantPath('keys'))`；
  - `c.collection(c.scoped('catalog'))`——不带 `include_ungranted`，因此平台管理员在选定租户时也只拿到该租户已授权的模型，得到“启用 chat ∩ 租户授权”。
  - 任一读取失败：显示错误与「重新读取 Key 与模型」；不做部分列表、不降级为手输。
- 可选项计算（服务端是唯一裁决与规则归属）：
  - Key 列表响应增加两个服务端派生字段：`usable`（`keyAccess.usable` 且租户 active）与 `chat_models`（`models.enabled && kind='chat'` 且同时被租户与 Key 授权，使用与 `authorizeModel`/受理事务相同的授权 join）。页面只按这两个字段渲染：`usable !== true` 的 **不渲染为可调用项**（撤销/停用/过期/租户暂停后重新读取即消失）。
  - 选项文案为 `名称 · 应用 · hint · N 个可用 chat 模型`，`N = chat_models.length`；为空的 Key 仍显示（它是可识别的 Key），但选项标注「（无可用 chat 模型）」并禁用，选中后模型下拉显示「该 Key 没有可用的 chat 模型」且无法发送。选中 Key 后在其下方列出该 Key 的实际可用模型，便于用户判断。浏览器不请求租户目录来做交集，也不读取生命周期字段做过滤。
- 平台管理员在「全部租户」（`c.tenant === ''`）时选择来源显示「请先选择租户后再选择 Key」，且不发起列表读取；手工来源不受影响（AC-1）。
- 角色门槛：`c.role()` 为 `administrator` 或 `developer` 才提供选择来源；`finance`/未知角色显示「当前角色只能手工输入 Key」（财务观察者保留手工路径，符合需求 §7.1）。
- 模型下拉随来源变化：手工来源维持现有目录行为（平台 `include_ungranted`）；选择来源只列出所选 Key 的交集；未选 Key 时显示「请先选择 Key」。切换 Key/来源时若当前模型不在新列表，清空并在下拉处提示，避免带着无权模型发送。

### 5.3 选择路径发送（AC-2、AC-4、AC-10）

- 请求：

```ts
fetch(`/admin/api/workspace/playground/chat/completions?tenant=${encodeURIComponent(c.tenant)}`, {
  method: 'POST',
  credentials: 'same-origin',
  signal: controller.signal,                       // 复用停止/作用域失效
  headers: {
    'Content-Type': 'application/json',
    'X-CSRF-Token': c.csrf,
    'X-Console-Key-ID': selectedKeyId,
    'Idempotency-Key': crypto.randomUUID(),
  },
  body: JSON.stringify(body),                      // 与手工路径同一 body 组装
})
```

- 不设置 `Authorization`，不读写任何浏览器存储；Key ID 与 hint 只在组件状态。
- 流式/非流式解析、停止、`[DONE]`、usage、`X-Request-ID`、耗时、重发、清空、导出全部复用现有代码路径（同一个 `send`，只在取 URL/headers 处分叉）。
- 轮次仍只把 `complete` 轮放入上下文；失败轮保留可重发。

### 5.4 错误呈现与恢复（R9、AC-5）

`gatewayFailure` 增加来源参数：

| 情形 | 文案与提示 |
| --- | --- |
| 手工 401 `unauthorized` | 沿用「应用API Key 无效或已停用，请检查后重试」（既有旅程断言，不改） |
| 选择 401 且响应有 `X-Request-ID` | 「所选 Key 已失效，请重新选择」＋「Key 可能已被撤销、停用或过期；重新读取列表并选择有效 Key 后重发。」 |
| 选择 401 且无 `X-Request-ID` | 「管理会话已失效，请刷新页面后重新登录」（会话/CSRF 前置失败，不误报为 Key 失效） |
| 403 `model_forbidden`/`tenant_paused` | 词典文案＋「请改用该 Key 已授权模型、更换 Key，或联系管理员」 |
| 429 `key_*`/`tenant_*` | 词典文案＋等待窗口/调整限额/更换 Key |
| 400 `tenant_required` | 「请先选择租户」 |
| 403 `invalid_csrf`/`untrusted_origin` | 词典文案＋「请刷新页面后重试」 |

- 失效恢复：失败轮保留；点「重新读取 Key 与模型」→ 失效 Key 从列表消失（或标注不可用）→ 选择有效 Key → 「重发最后一轮」成功，已完成轮与上下文保留。
- 选择状态只存组件内存；切租户/刷新/退出由 `pageKey`（`App.tsx:456,569`）重挂整页清空，重新进入时按新作用域读取列表。

### 5.5 布局与可访问性

- 新控件沿用 `.card`/`label`/`select`/原生 radio 与既有 focus token；`#call-form` 已是单列 grid，390px 下自然堆叠，不新增固定宽度。
- 所有新控件都有 label；来源单选组与 Key 下拉可用键盘操作；按钮在不可用时如实 `disabled`。

## 6. 失败与边界处理清单

1. 未登录/会话过期：`admin()` 前置 401，页面提示刷新登录；不产生网关记录。
2. CSRF/来源不符：403，页面提示刷新；不产生网关记录。
3. 平台未选租户：400 `tenant_required`；选择来源不发起调用。
4. Key 不存在/跨租户：401，`key_id` 留空，列表与外键均不泄露该 Key 的任何信息。
5. Key 撤销/停用/过期/无可用代际/角色或指派失效：401，记录归属该 Key，不触达上游；重新读取后不再可选。
6. 租户暂停：403 `tenant_paused`；页面读取列表时显示暂停横幅并禁用发送。
7. Key/租户模型授权变更：下一次调用 403 `model_forbidden`；目录/下拉重新读取后收敛。
8. 模型停用/不存在/能力不符：404 `model_unavailable` / 400 `model_not_chat`，与手工路径一致。
9. 限额：429 `key_*`/`tenant_*`；调整限额或更换 Key 后恢复。
10. 幂等重放：409 `logical_call_already_exists`（带原请求 ID），不重复派发与计费。
11. 存储失败：503 `storage_unavailable`，不伪造成功。
12. 上游失败/流中断/停止/超时：沿用 `routedGenerate` 与 `stream` 的现有分类与“费用可能待确认”。
13. 列表/目录读取失败：显式错误 + 重试；不提供部分或降级选择。
14. 选择来源下 Key 下拉为空：明确空态并保留手工路径。

## 7. 架构与边界核对

- `architecture.json` **无需修改**：新 Go 文件仍在 `relay` 模块（`internal/relay/*.go`）；前端改动仍在 `console-features`，只依赖 `console-shared`；样式在既有 `web/src/styles`。无新包、无新跨模块依赖。
- 评审检查项对应：
  - `gateway_request_lifecycle`：新入口只替换身份 seam，记录、快照、尝试、SSE、取消、超时、提交与 `admit` 全部复用；选择路径没有独立派发逻辑。
  - `gateway_upstream_separation`：上游适配、路由与策略零改动；不转发任何控制台凭据。
  - `saas_responsibilities`：HTTP 适配（`console_playground.go`）只做入口校验与身份解析；业务规则仍在 `admit`/`accounting.go`；存储仍是操作级事务。
  - `frontend_features`：Playground 业务 UI/状态留在 feature；共享传输不变；无跨层 import。
- 实施时更新 `docs/engineering/console-architecture.md`：补充新入口契约、Key ID 头与“Playground 网关调用（手工/选择）是唯一绕过 `ApiClient` 的既有例外（流式与中止）”。
- 不触发迁移：无表/列变更，无需升级/回滚回归；旧 schema 安装不暴露该入口（`admin()` 的 schema≥3 分支内）。

## 8. 验证计划（设计到用例的映射）

固定入口 `make verify-change`；预计命中：`core`、`go-relay`、`browser-console-quick`、`node-react-components`、`browser-console-one-width`、`node-frontend`（改动 `internal/relay/*.go`、`web/src/features/**`、`web/src/styles/**`、`web/tests/**`、`tests/browser/*.mjs`）。实际以回执为准。

### 8.1 Go 集成（`internal/relay`，真实 HTTP + 受控 loopback 上游）

新增 `TestPlaygroundSelectedKeyActualHTTP`（与 `console_http_test.go` 同风格：临时目录、临时端口、受控上游），覆盖：

- 成功：登录取 CSRF → 建租户/上游/两个 chat 模型/租户授权/价格/Key A（仅 m1）/Key B（m1+m2）→ 选择路径非流式与 SSE 均 200；`X-Request-ID`；记录 `key_id`=所选 Key、Token/状态/耗时；上游只收到一次派发且 Authorization 为上游凭据；服务端日志缓冲中不出现原 Key、记录中没有摘要。
- 模型授权：Key A + m2 → 403 `model_forbidden` 且上游派发数不变；Key B + m2 成功；移除租户 m1 授权后 Key A + m1 → 403；停用模型 → 404；embeddings → 400 `model_not_chat`。
- 权限负例：无会话、缺 CSRF、跨租户 Key、未知 Key、财务观察者、未指派开发者、指派开发者、平台未选租户、租户暂停、Key 撤销/停用/过期；断言状态码、拒绝记录与零上游派发。
- 生命周期：选中后撤销 → 下一次 401；轮换后同一 Key ID 仍可调用且列表 `hint` 反映新代际；重新读取列表不含撤销 Key。
- 列表只读：读取 `GET /admin/api/tenants/{tenant}/keys` 前后请求数/用量不变，响应不含 `digest`/原 Key。
- 限额与幂等：Key 级 `calls=1` → 第二次 429 `key_calls_exceeded`；租户级更小者生效；同一 `Idempotency-Key` 重放 → 409 + 原请求 ID，上游派发不增加；流式并发占用/释放。
- 手工路径回归：同一测试内用 `Authorization` 直连仍 200，且 `X-Console-Key-ID` 对公共网关无影响。

### 8.2 React 组件（`web/tests/playground.test.tsx`）

在现有手工路径用例全部保留的前提下新增：来源切换与默认值；选择来源加载 Key+租户目录、按角色/状态过滤、无模型 Key 禁用、空/失败/重试、平台无租户提示；按 Key 过滤模型并在切换时清理无效模型；选择路径请求的 URL/凭据头（无 `Authorization`、有 Key ID/CSRF、`credentials:'same-origin'`）、SSE 与用量；401 失效文案与「重新读取→选择有效 Key→重发」恢复；不写 `localStorage`/`sessionStorage`/Cookie；手工路径请求不变。

### 8.3 真实浏览器旅程（`tests/browser/console.mjs`，真实 Go 服务 + 受控上游）

在既有 Playground 阶段之后、视频阶段之前新增 `playground-select-key-*` 阶段（1280/1440/390 同断言）：

1. 通过管理 API 创建 `model2-{width}`（同一上游、租户授权、价格）与专用 Key A（仅 m1）、Key B（m1+m2）、另一租户及其 Key C；不改动后续阶段依赖的 `issued` Key。
2. 进入调用测试 → 切换「选择已有 Key」→ 断言列表只含当前租户可用 Key、不出现 C、不含原 Key/摘要；断言 URL、`localStorage`/`sessionStorage`/Cookie 不含原 Key。
3. 选 Key A：模型下拉只有 m1、没有 m2；用 `page.request` 以 Key A + m2 伪造调用 → 403 且上游派发数不变。
4. 选 Key B：m2 可见；UI 发送 SSE；捕获请求头/体断言无 `Authorization`、无原 Key、含 Key ID 与 CSRF；断言流式文本、请求 ID、用量；打开同请求日志并断言响应 `key_id`=Key B、Token 3/4/7。
5. 通过 API 撤销 Key A → 页面再次发送被 401，显示「所选 Key 已失效」；「重新读取 Key 与模型」后 A 消失；选 Key B 重发成功，已完成轮与上下文保留。
6. 以 Key C 在租户 A 作用域伪造调用 → 401，不泄露 C 信息、上游零派发；切换「全部租户」→ 选择来源提示先选租户。
7. `scrollWidth <= innerWidth`；截图与 JSON 证据不含原 Key、凭据、完整提示词或回答、SQLite 或本机路径。

既有旅程（手工 Key、两轮、流式、停止、无效 Key、中断、刷新清空、导出、额度拒绝）断言保留，不弱化。

### 8.4 证据与边界

- 受控上游只证明产品行为，不冒充真实供应商；本项未配置私有供应商授权，**真实供应商验证记录为未执行/待私有授权**，不阻塞受控旅程交付。
- Go 测试在进程内捕获服务端日志，断言原 Key 与摘要不出现；浏览器证据断言请求/响应/存储/地址/导出不含原 Key。
- 独立 QA 复核同一候选的回执、权限负例、实际用户旅程与 390px；主机侧监听由固定项目 Connector 执行。
- 实施完成后运行 `make architecture-check` 存档；本项不应产生规则变更。

### 8.5 验收追踪

| 验收 | 设计落点 | 证据类型 |
| --- | --- | --- |
| AC-1 | §5.2 列表/作用域/角色/安全字段；§4.1 无租户 400 | React + Go + 浏览器（平台无租户） |
| AC-2 | §4.1/4.5 无原 Key 入口；§5.3 请求形态；§5.1 来源 | Go 日志/记录 + 浏览器请求/存储 + React |
| AC-3 | §4.3 授权复核；§5.2 模型交集 | Go 负例 + React + 浏览器伪造调用 |
| AC-4 | §4.4 同一受理/限额/幂等/归属 | Go 限额/幂等/记录 + 浏览器日志 |
| AC-5 | §4.3 生命周期/角色复核；§5.4 恢复 | Go 全矩阵 + 浏览器撤销/重选/跨租户 |
| AC-6 | §8.3 | 真实 Go 服务浏览器旅程 + 截图/JSON |
| AC-7 | §5.1 默认手工、一次性交接不变；§3 不改公共契约 | 既有旅程 + Go 回归 |
| AC-8 | §8 验证入口/分组/QA/供应商边界 | `make verify-change` 回执 + 架构审查 |

## 9. 决策记录

| 编号 | 决策 | 理由 | 被否方案 |
| --- | --- | --- | --- |
| D1 | 新入口 `POST /admin/api/workspace/playground/chat/completions?tenant=` + `X-Console-Key-ID` | 复用会话/CSRF/Origin；不改变 `/v1` 白名单；Key ID 不进 URL/日志；流式不占全局锁 | 在 body 加 `key_id`（被白名单拒绝/污染上游）；放查询串（进地址与访问日志）；新增 `/v1` 会话认证端点（混淆应用认证） |
| D2 | 复用租户 Key 列表，不新增列表 API | 字段与可见性已由服务端按角色限定，满足 R2；减少接口面 | 新增选择专用投影（重复可见性规则，易漂移） |
| D3 | 来源单选，默认手工 | 基线路径与既有旅程不变；选择失效绝不静默回退；两来源值同时保留 | 默认选择（改变基线体验）；单输入框自动识别（来源歧义） |
| D4 | `gatewayIdentity{KeyID,OK,Refresh,Confirm}` + `admitWith` | 只替换身份 seam，受理/限额/幂等/记录/SSE 零复制；事务内复核满足 R7 | 会话认证后跳过 `admit` 复核（撤销不及时生效）；服务端解密原 Key（存储只有摘要，且违反隐私） |
| D5 | 无新错误码、无新表/字段 | 现有码已覆盖全部拒绝语义；来源差异由入口表达，`key_id` 已定位归属 | 新增 `playground_*` 码/来源列（词典与迁移成本，无业务收益） |
| D6 | 模型交集在客户端计算、服务端裁决 | 数据已由现有列表与租户目录提供；服务端每次受理复核 | 新增“Key 可用模型”接口（重复授权规则） |
| D7 | 专用 Key A 参与浏览器撤销负例 | 不影响后续阶段依赖的有效 Key；隔离证据 | 撤销 `issued`（破坏后续 429 阶段） |

## 10. 风险、假设与回滚

- 风险：若实现把确认逻辑放在 `Start` 之前而不在受理事务内，撤销/授权变更可能在下一次调用不及时生效。设计中 `Confirm` 是硬要求。
- 风险：若前端在 Key 失效时回退到手输 Key，会违反 R1/AC-2。发送路径由 `source` 单一决定，不存在尝试-回退。
- 风险：390px 下新增控件溢出。沿用单列 grid 与既有 token，旅程在 390 视口断言 `scrollWidth`。
- 假设：Key 的 `hint` 是安全标识（既有 Keys 页已展示）；Key ID 非秘密但需会话与角色才能使用。
- 回滚：删除新路由与前端入口即可回到基线；无数据迁移、无 schema 变更、无公开网关契约变化。

## 11. 交付边界

- 本节点只产出设计，不实现、不运行验证、不声明任何 AC 通过。
- 交研发：按 §3 文件清单实现；把 §8 的实际用例关联写入 `implementation.md`，执行 `make verify-change` 并保存回执。
- 交 QA：按 §8/§8.5 复核权限负例、真实浏览器旅程、同候选证据与 390px。
