# Issue #144 接续：/v1/embeddings 设计（Run `15455cba439f46c63c8806c22164a21a`，节点 design，2026-12-01）

- 基线：main `917bf6b`；输入：同目录 `requirements.md`（AC-1～AC-4、R1–R9、差距 D1–D7）。
- 结论：**Ready for Development**。方案为在 `internal/relay` 既有网关生命周期内新增 embeddings 端点契约，模型能力标记需一次显式 schema 升级（4→5），其余全部落在现有模块内。`architecture.json` 模块边界不变，无需更新。

## 1. 方案概述

embeddings 复用聊天入口已验证的完整请求生命周期（识别 → 校验 → 授权 → 快照 → 记录 → admit 限额/预留 → 候选路由 → 上游转发 → 响应校验 → 结算），差异只在端点契约的四个接缝，由一个端点契约值（`chat` / `embeddings`）驱动：

| 接缝 | 现状（chat） | embeddings |
|---|---|---|
| 请求校验 | `validateRequest`（messages 契约） | `validateEmbeddingsRequest`（§4 白名单） |
| 上游路径 | `upstream.URL + "/chat/completions"`（routed_proxy.go:116） | `upstream.URL + "/embeddings"` |
| 响应校验/用量 | `validResponse` + `usageFrom` | `validateEmbeddingsResponse` + `embeddingsUsageFrom`（输出已知零，§5） |
| bounded 预留 | `boundedPayload` 按 `max_tokens` 封顶 | 输入界预留、无输出封顶（§6） |

能力来源（D7）：`models.kind`（`chat`/`embeddings`，默认 `chat`），经显式 schema 5 升级落地。聊天入口与 `/v1/models` 行为不变（R8）；既有别名全部默认 `chat`，不产生行为漂移。

## 2. 差距闭合与改动位置（D1–D7）

| 差距 | 闭合方式 | 位置（基线 file:line） |
|---|---|---|
| D1 路由缺失 | `ServeHTTP` 新增 `case /v1/embeddings POST → server.generate(writer, request, endpointEmbeddings)`；错误信封、`X-Request-ID`、413/400 读体路径全部复用 | `internal/relay/server.go:158-161`、`internal/relay/proxy.go:19-170` |
| D2 上游路径硬编码 | 转发路径取自端点契约（`/chat/completions` ↔ `/embeddings`）；Accept 恒 `application/json`（embeddings 无流式，`record.Stream` 恒 false） | `internal/relay/routed_proxy.go:116-130` |
| D3 响应校验/用量 | 新增 `validateEmbeddingsResponse`（§5）与 `embeddingsUsageFrom`；非 200 上游错误体同样用端点用量解析器 | `internal/relay/protocol.go:311-374`、`routed_proxy.go:150-158,233-273` |
| D4 请求校验聊天专用 | 新增 `validateEmbeddingsRequest`（§4）；401 记录补全路径（proxy.go:82）按端点选用校验器 | `internal/relay/protocol.go:169-310`、`proxy.go:75-90` |
| D5 bounded 拒绝 embeddings | admit 按 `snapshot.Model.Kind` 分支：embeddings 走字段集断言 + 仅输入界预留；不再注入 `max_tokens` | `internal/relay/accounting.go:187-259,311-341` |
| D6 已知零输出被记未知 | `embeddingsUsageFrom` 在解析层把契约内 usage 的输出记为已知 0（指针非 nil）；attempt 落库 `completion_tokens=0` 后 `settleAdmission` 现有逻辑自然全额结算，结算层零改动 | `internal/relay/protocol.go`（新增）、`accounting.go:343-450`（不改） |
| D7 能力标记缺失 | schema 5：`models.kind`，§7 迁移链；`/v1/embeddings` 调 chat 别名 → 400 `model_not_embeddings`，`/v1/chat/completions` 调 embeddings 别名 → 400 `model_not_chat` | `internal/relay/store.go:175-177`、`upgrade.go`、`backup.go`、`configuration.go:332-360,438-460`、`cmd/model-relay/main.go:62,148` |

## 3. 入口生命周期（D1）

`generate` 增加端点参数，内部按契约分派（不复制 handler；`admit`/`routedGenerate` 经 `snapshot.Model.Kind` 感知端点，签名除 `generate` 外不变）：

1. 识别 Key → 降级检查 → 读体（1 MiB、application/json）——与 chat 完全共用。
2. 请求校验用端点校验器；`record.Stream=false`。
3. `authorizeModel`（租户激活 + grants 交集）→ 能力检查（§7）：先鉴权后能力，不向未授权方泄露模型配置。
4. 快照 → `Start` → `admit`（grants 复核、五类限额、幂等键、bounded 预留）→ `routedGenerate`（重试 ≤3、attempt 证据、超时/取消/降级路径共用）。

失败处理沿用现状：本地拒绝写 rejected 记录不触达上游；上游 4xx/5xx 分类、临时性重试、`storage_unavailable` 降级路径零改动。幂等键 payload 指纹通用，embeddings 自动继承（沿用 requirements §4.1）。

## 4. 请求契约（D4，R1–R3）

白名单（显式，未列出即 400 `unsupported_field`）：`model`、`input`、`dimensions`、`encoding_format`、`user`。

| 字段 | 规则 | 违例 |
|---|---|---|
| `model` | 必填，`validAlias` 同聊天 | 400 `invalid_request` |
| `input` | 必填：字符串（非空）或非空数组且元素全为字符串；数组嵌套（token 数组）拒绝 | 400 `invalid_request` |
| `dimensions` | 可选，正整数 | 400 `invalid_request` |
| `encoding_format` | 可选，仅 `"float"`（网关 v1 契约只透传浮点向量；`base64` 显式拒绝，可诊断，不静默转发） | 400 `invalid_request` |
| `user` | 可选，字符串 | 400 `invalid_request` |

坏 JSON / 非 JSON 对象 / 缺 `model`、`input` / 空数组 / 混入非字符串：400 `invalid_request`；未知键：400 `unsupported_field`。全部本地拒绝，留 rejected 记录，不触达上游。批大小不设本地上限：1 MiB 体上限已约束，超提供方批限由上游 4xx → `upstream_rejected` 可诊断。

## 5. 响应契约与用量（D3+D6，R6）

`validateEmbeddingsResponse`（只判定上游响应是否契约有效，透传原文不改写）：

- 唯一 JSON 对象、无 `error` 键（同聊天）。
- `data` 为非空数组，长度必须等于请求 `input` 条数；每项为对象，`index` 为等于其下标 `i` 的整数，`embedding` 为非空数字数组。任一不满足 → `upstream_protocol_error`（可重试类，AC-1.2 顺序/条数在此保证）。其余键（如 `object`、`model`、`usage`）宽松容忍，不阻断。
- `usage` 宽松：缺失或坏字段不判响应无效，走"未知用量"路径。

`embeddingsUsageFrom`（对 embeddings 响应统一使用，含非 200 错误体）：

- 按 `usageFrom` 逐字段解析 `prompt_tokens`/`total_tokens`；
- `completion_tokens`：解析成功取其值；**缺失或不可解析时记已知 0（指针非 nil）**——embeddings 契约不产生输出 token，这是"已知零"而非未知（AC-3.2 / R6）；
- usage 整体缺失（无 `usage` 对象）→ 全未知，沿用现有 pending/预留/对账路径（R6"缺失或不可解析记未知"），已知费用不记已结算零元（AC-3.3 现有断言不弱化）。

结算（`settleAdmission`）不改：attempt 行带已知 `completion_tokens=0` 后，现有 known/unknown 判定、`charge_entries`、预留释放全部按聊天同规则执行。请求 ID 关联（AC-3.1）沿用 `workspace/requests/{id}` 现有查询，零改动。

## 6. bounded 预留（D5，R5/AC-2.4）

`admit` 内 bounded 分支按 `snapshot.Model.Kind` 区分：

- embeddings：字段集断言（§4 白名单子集，防聊天专用字段进入 bounded 路径）；**不注入 `max_tokens`**（契约无输出封顶参数）；信任界仍要求 `model_bounds` 行 `max_input>0` 且 `max_output>0`（保持 `unbounded_usage_pending` 可对账语义不变）；预留改为 `tokenBounds = price.Input`、`fee = microReserve(price.Input, 0, FeeIn, FeeOut)`——输出按定义零，不多占 TPM/预算。
- chat：`boundedPayload` 现行为逐字不动（AC-2.5/AC-1.5）。
- `unbounded_usage_pending` 检查（accounting.go:196 的 `max_input=0 OR max_output=0`）不改：embeddings 的 request_prices 行同要求完整信任界。
- 五类限额（calls/RPM/TPM/并发/预算）代码路径不改，embeddings 自动共用同一限额账户（AC-2.2 混合计数）。

## 7. 模型能力标记（D7，AC-1.4）与 schema 5

能力归别名所有（`models.kind`），不落在候选级：调用方面对的是别名契约；候选级标记会让路由把 chat 候选选进 embeddings 别名，制造不可诊断失败。运维为 embeddings 别名配置候选时保证上游该模型支持 embeddings（与今天 chat 别名的配置责任一致）。

**契约变更**：`models` 增加 `kind TEXT NOT NULL DEFAULT 'chat' CHECK(kind IN('chat','embeddings'))`。

- 迁移链（沿用现行显式 upgrade / 备份失败保留契约）：`upgradeToAt` 目标 5，`from ∈ {1,2,3,4}` 统一执行 `ALTER TABLE models ADD COLUMN kind ...` + `meta.version=5` + 校验（SQLite ADD COLUMN 允许带 CHECK 的 NOT NULL DEFAULT 列）；失败回滚保留源数据，备份先行。全新安装：`schema` 常量在 `configurationSchema` 后追加同一 ALTER（`configurationSchema` 本体不动，1→2 路径的按位 INSERT 不受影响）。
- `openLocation` 接受版本 5；`validateStorage` 对 version≥5 探测 `kind` 列；`backup.go` 备份/恢复接受 5（旧档仍可恢复后显式升级）；`main.go`：`init_schema 5`、`serve_schemas [5]`、`upgrade_from [1,2,3,4]`、`backup/restore_schemas [1,2,3,4,5]`、serve 门槛 `Schema != 5` 拒启。
- 管理端：`/admin/api/models` POST 增加可选 `kind`（缺省 `chat`，值域校验）；PATCH 的 `kind` 为可选，未提供不变更（控制台现有表单不发送该字段，行为不变；本里程碑不承诺工作台 UI 扩展——requirements 非目标）。kind 变更走现有 revision 机制，在途请求经 `configuration_changed` 安全拒绝。管理 API 响应新增 `kind` 字段（增量，控制台忽略未知字段）。
- 端点能力检查：`/v1/embeddings` 调 `chat` 别名 → 400 `model_not_embeddings`；`/v1/chat/completions` 调 `embeddings` 别名 → 400 `model_not_chat`。两者均在授权之后、`Start` 之前判定并留 rejected 记录。既有别名全为 `chat`，聊天入口对存量数据零行为变化（AC-1.5/R8）。

**决策记录（备选与代价）**

- K1 能力来源选管理配置标记（schema 5），备选"上游错误诊断映射"被否：映射无法在派发前拒绝，只能产生事后 4xx，区分不了"模型不支持 embeddings"与坏参数，不满足 AC-1.4 的"明确指向原因"。代价：一次显式升级与配套测试（§9），运维需升级后建 embeddings 别名。
- K2 已知零输出落解析层，备选"结算层感知端点"被否：settleAdmission 从库行读取、无端点上下文，需新增列或传参贯通；解析层一行完成且下游（usageParts、记录页、结算）全部自动正确。代价：错误体若含畸形 usage 也会按契约语义解释（embeddings 输出恒零，语义无害）。
- K3 bounded 预留仅输入界；保留 `max_output>0` 信任界要求，换取 `unbounded_usage_pending` 可对账语义零改动。代价：预留略保守（要求信任界行存在），对账后精确释放。

## 8. 错误码清单（新增/复用）

| 码 | HTTP | 来源 | 语义 |
|---|---|---|---|
| `unsupported_field` | 400 | 复用 | 白名单外字段（"参数不支持"可诊断项） |
| `invalid_request` | 400 | 复用 | 坏 JSON、缺/错 `model`/`input`、空数组、非字符串元素、token 数组、空字符串输入、dimensions/encoding_format 非法 |
| `model_not_embeddings` | 400 | 新增 | 别名能力为 chat，请求 embeddings（"模型不支持 embeddings"可诊断项） |
| `model_not_chat` | 400 | 新增 | 对称防护：embeddings 别名调聊天入口 |
| `unauthorized`/`model_forbidden`/`tenant_paused` | 401/403/403 | 复用 | AC-2.1，留 rejected 记录 |
| `tenant_*_exceeded`/`key_*_exceeded` | 429 | 复用 | AC-2.2，前缀码不变 |
| `upstream_protocol_error` | 502 | 复用 | embeddings 响应缺 `data`/索引错序/条数不符/向量非数字数组 |
| `upstream_rejected` 等 | 同现有 | 复用 | 上游 4xx/5xx 分类不变 |

错误信封、`request_id`、`X-Request-ID` 头全部复用现有 `failure`/入口头部（AC-1.1/1.3）。

## 9. 验证计划（新增用例入既有分组；`make verify-change` 起步，全量 `make verify` 门槛）

| AC | 用例（新增于 `internal/relay/*_test.go`，复用 `newFixture` 受控上游） | 组（tests/change-rules.json） |
|---|---|---|
| AC-1.1/1.2 | 单条与批量（≥2）透传：响应字节与上游一致、`data[i].index==i`、条数一致、`X-Request-ID` 头、usage 按上游记录 | go-relay |
| AC-1.3 | 坏 JSON/缺字段/空数组/非字符串/未知字段/`base64`/空字符串：4xx + 信封 + 上游计数为 0 + rejected 记录 | go-relay |
| AC-1.4 | chat 别名调 embeddings → `model_not_embeddings`；embeddings 别名调聊天 → `model_not_chat`；未知参数 `unsupported_field`，三者互异且非 `upstream_protocol_error` | go-relay |
| AC-1.5 | 既有聊天/`/v1/models` 回归不改全绿 | go-relay（既有） |
| AC-2.1/2.2 | 401/403/暂停 403 留痕；tenant/key RPM、TPM、并发、calls、budget 各 429；聊天+embeddings 交错共用同一限额账户触发 `tenant_rpm_exceeded` | go-relay |
| AC-2.3/2.4 | 拒绝与结束后 admissions/pending/预留落库断言（沿 metering_regression 模式）；bounded 租户 embeddings 成功：预留仅输入界、结算全额释放 | go-relay |
| AC-3.1–3.4 | embeddings 成功后 `workspace/requests/{id}`：attempts/prices/charge_entries/admissions 关联完整、`charge_entries` 输出 0 已知、pending=0；上游不报 usage → pending+预留、`unknown_is_not_zero` 不变、对账可解；聊天关联回归不变 | go-relay + go-tests-verify |
| AC-4 | 真实核验程序（§10），报告落本 Run 目录 | 交付物评审（非沙箱组） |
| schema 5 | 4→5 升级保数据、kind 默认 chat；1→5 全链；备份/恢复 5 往返；deployment-contract 新契约数；`upgrade_test`/`console_migration_test` 扩展 | go-relay + go-tests-verify |

选测规则：改动全部落在 `relay-go-shared`/`relay-go-tests` 已覆盖路径，`tests/change-rules.json` **无需修改**；若开发期新增 `tests/realprovider/**` 助手，将按 fallback 全量快测，可接受。控制台 UI 零改动，`console-real-go-ui` 旅程作为共享路径回归继续运行。

**设计引入的验证风险**：(a) schema 5 波及升级/备份/恢复/部署契约四类既有测试，任何一处契约数不同步会在 `go-tests-verify`/`full-quick` 显式失败；(b) `embeddingsUsageFrom` 对"有 usage 对象但 prompt 缺失"的组合（prompt 未知、输出已知零）是新旧行为交界，用例需显式覆盖该组合的 pending=仅输入预留；(c) 透传原文字节与内部 usage 解释并行，测试须断言"响应原文未改写"。

## 10. AC-4 真实供应商核验（R9/AC-4.1–4.3）

执行契约（凭据与引用不入库不入仓，全程环境变量 + 临时数据目录）：

1. 运维提供已授权私有配置引用：真实提供方 HTTPS base URL、API token（env `PROVIDER_TOKEN`）、已授权的 embeddings 远端模型名（`embedding-3` 在该提供方的实际 remote model）、出网许可。
2. 用真实 `model-relay` 二进制在临时目录起服务（标准 init/serve 入口），经 `/admin/api` 按产品路径配置：upstream（真实 URL+token）→ models 别名（`kind=embeddings`，候选指向真实远端模型）→ 租户/Key/grants。
3. 服务端持网关 Key 调 `POST /v1/embeddings`（单条+批量），记录：实际请求、实际响应摘要（模型、向量维度、usage、耗时）——摘要脱敏，不含 token、不含完整向量原文。
4. 报告写入 `docs/workflow/runs/15455cba439f46c63c8806c22164a21a/real-provider-report.md`，与受控 HTTP 结果分开陈述（AC-4.1），结尾按"供应商联调 Pass / Not Run"口径单独给结论（AC-4.3）。
5. 缺任一引用输入或模型权限：不虚构执行，报告明确标记**真实联调阻塞**，逐项列出缺失输入（AC-4.2）；受控 HTTP 实现与验证照常交付，任何受控结果不充当真实厂商通过。

## 11. 受影响共享组件与旅程

- 共享组件：`proxy.go`/`routed_proxy.go`/`protocol.go`/`accounting.go`/`store.go`/`configuration.go`/`upgrade.go`/`backup.go`/`server.go`/`cmd/model-relay/main.go`——聊天路径改动点仅 `generate` 参数化、能力检查与上游路径变量，均为等值替换（chat 分支行为与现状逐字节等价）；权限模型、限额模型、计费类别、`architecture.json` 模块边界均不变。
- 旅程：网关调用方获得新端点；控制台记录页只读呈现新记录形状（completion 已知零显示 0），无代码改动；运维新增一次 schema 5 显式升级与 embeddings 别名配置能力（仅 admin API）。
