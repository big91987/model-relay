# Issue #144 接续：需求与验收标准（沿用确认 + 与当前 main 的差距）

- Run：`15455cba439f46c63c8806c22164a21a`；节点 requirements；日期 2026-12-01
- 当前基线：main `917bf6b6ee2745da04a5d8a9b995c3c1d4f61985`（批次 #81 第 02 项，接续 #83 同一需求；#83 旧入口运行记录保留历史，不并入本轮；前置需求 01 已由 PR #140 合入）
- 结论：**Ready for Design**。本节点沿用任务材料给定范围与验收条件 AC-1～AC-4，只核对会改变交付的差距，不实现、不运行验证、不声明任何 AC 通过。

## 1. 目标与范围

使用已有网关 API Key 的调用方通过同一 Go 服务获得文本向量能力，并获得可追溯的用量与费用：

1. 新增网关入口 `POST /v1/embeddings`，按 OpenAI 兼容契约处理单条（字符串）与批量（字符串数组）文本输入。
2. 同一请求 ID 可查询本次调用的用量与费用记录。
3. 调用沿用现有授权、Key 隔离与限额规则，不新建权限或限额体系。
4. 通过已授权私有配置引用对 `embedding-3` 做真实供应商核验，结果单独报告。

明确保留：聊天入口 `/v1/chat/completions`、`GET /v1/models`、现有权限边界、现有错误码风格与既有回归全部不变。本任务不新增管理端页面承诺。

## 2. 角色

平台管理员：配置上游、模型别名、价格与限额，授权模型，核验真实供应商（同现有职责，无新角色）。
应用调用方：持已有网关 API Key，调用向量入口并按请求 ID 追溯用量与费用（同现有聊天调用方，无新角色）。

## 3. 业务规则（本期解释，稳定引用）

- **R1 契约**：`model`（必填，现有别名）与 `input`（必填，单个字符串或非空字符串数组）按 OpenAI 兼容契约处理；响应 `data` 数组与输入一一对应，`data[i].index == i`（响应顺序正确），向量内容为上游真实结果透传；embeddings 无流式语义。
- **R2 参数显式处理**：请求字段按显式白名单处理，白名单由设计确定；未支持字段明确拒绝并给出可诊断错误码，不静默转发。请求了不支持 embeddings 的模型或参数时，错误可诊断（明确指向原因），不表现为模糊的上游协议错误。
- **R3 非法输入**：坏 JSON、缺 `model`/`input`、类型错误（数组含非字符串、token 数组）、空数组等本地拒绝，返回 4xx 与现有 relay 错误信封（`error.code`、`request_id`），不触达上游；拒绝调用留下已记录证据（同聊天现有行为）。
- **R4 授权与隔离**：与聊天同一把钥匙同一套规则——密钥有效且启用、租户激活、别名经 `tenant_model_grants ∩ key_model_grants` 授权；失败返回 401/403 并留记录；Key 之间、租户之间数据不串。
- **R5 限额**：沿用 tenant+key 两级的 calls、RPM、TPM、在途数（concurrency）、金额（budget）现行语义；embeddings 调用计入同一限额；超限 429 且错误码带 `tenant_`/`key_` 前缀（同现有）；结束或拒绝后计数落库、在途释放、预留结算有据可查（沿用 admissions/charge_entries 现有机制）。
- **R6 用量语义**：用量按上游响应记录。embeddings 契约下上游只报 `prompt_tokens`/`total_tokens`，此时输入用量为已知、输出 token 为已知零（非未知）；上游缺失或不可解析用量时按现有规则记未知。已知用量入 `charge_entries` 计费；未知用量记 pending/预留，不记为已结算零元。
- **R7 费用与账单**：沿用请求时价格快照与 trusted bounds 机制计算 cost/fee，流入现有租户账单与期间汇总，不新增计费类别。
- **R8 相邻行为保留**：聊天入口与 `/v1/models` 的响应、错误码、幂等键行为不变；未知用量的展示语义（`unknown_is_not_zero`）不变；既有 legacy 密钥会计路径不变。embeddings 共享限额本身即"当前适用规则"应用于新调用类型，属沿用而非变更。
- **R9 真实验证边界**：真实供应商核验只能通过运维经受支持入口提供的已授权私有配置引用执行，引用与凭据不入库不入仓；受控 HTTP 结果只能证明实现行为，任何时候不充当真实厂商通过。

## 4. 与当前 main 的差距核对（全部为新增 embeddings 所需，聊天行为不受影响）

| # | 差距 | 证据（main `917bf6b`） | 对验收的影响 |
|---|---|---|---|
| D1 | `/v1/embeddings` 不存在，路由仅 `/v1/models` 与 `/v1/chat/completions`；全仓无 "embeddings" 命中 | `internal/relay/server.go:158-161` | AC-1 需从零新增入口，含错误信封与 `X-Request-ID` |
| D2 | 上游转发 URL 硬编码 `/chat/completions` | `internal/relay/routed_proxy.go:116` | AC-1 需按候选上游契约请求 `/embeddings` |
| D3 | 上游响应校验要求 `choices`；embeddings 响应（`object=list`、`data[].embedding`、usage 无 `completion_tokens`）会被判 `upstream_protocol_error` | `internal/relay/protocol.go:336-337`（validResponse）、`protocol.go:311-324`（usageFrom） | AC-1 需新增 embeddings 响应校验与顺序/索引核对；AC-2 成功路径依赖 |
| D4 | 请求校验是聊天专用契约 | `internal/relay/protocol.go:169-310`（validateRequest） | AC-1 需新增 embeddings 输入校验（R1–R3） |
| D5 | bounded（TPM/硬预算）请求检查按聊天字段集与 `messages` 校验，embeddings 请求体会被拒 `unsupported_bounded_request` | `internal/relay/accounting.go:311-341`（boundedPayload）、`accounting.go:226-250` | AC-2 要求 embeddings 沿用 TPM/金额规则，须设计 embeddings 的预留与 bounded 校验路径（R5） |
| D6 | 结算把缺失 `completion_tokens` 视为未知输出：输出计 0、按 bound 保留 token/费用、`pending++` | `internal/relay/accounting.go:384-428`（settleAdmission） | 若不处理，embeddings 成功调用会被永久记为未决未知并占用预留，违反 R6/AC-3 的已知/未知区分；须在解析或结算层把契约内 embeddings 用量识别为已知（输出记已知零） |
| D7 | 模型无能力标记：`models`/`route_candidates` 无 kind/capability 字段 | `internal/relay/store.go:175-177`（configurationSchema） | AC-1"模型或参数不支持时可诊断"需要设计决定能力来源（管理配置标记或上游诊断映射）；若需 schema 变更，沿用现行显式 upgrade/备份失败保留契约（当前 schema 4，`serve_schemas:[4]`，`cmd/model-relay/main.go:62`） |

### 4.1 已确认可复用（非差距，不重做）

- 授权与隔离：`identifyKey`/`appID` + `authorizeModel` + admit 内 grants 复核（`internal/relay/accounting.go:137-146`）。
- 限额框架与证据：admit 的 calls/RPM/TPM/并发/预算检查（`accounting.go:273-296`）、`Store.Start`/`Finish`、`settleAdmission`（`accounting.go:343-450`）；既有 metering 回归测试覆盖拒绝与释放。
- 请求 ID 关联与查询：`X-Request-ID`（`internal/relay/proxy.go:23`）、`requests.id` 与 admissions/attempt/prices/charge_entries 关联（`internal/relay/console_reports.go:158-194`）、`unknown_is_not_zero`（`console_reports.go:216`）、记录页展示（`web/src/features/records.tsx:22`）。embeddings 记录走同一结构后查询能力自动成立。
- 幂等键（`accounting.go:147-170`）payload 通用，embeddings 自动继承"当前适用规则"。
- 受控上游夹具与固定验证入口：tests/verify、tests/browser 的 httptest 上游、`make verify-change` 与 `tests/change-rules.json`（`internal/relay/**` 已有选测规则；如出现新模块边界须按规则登记）。

## 5. 验收标准（沿用任务材料原编号 AC-1～AC-4，本期解释）

**AC-1 embeddings 契约入口**
- AC-1.1 持有效 Key `POST /v1/embeddings`，`input` 为单个字符串：返回 200，`data` 含 1 条，向量与上游真实结果一致，`usage` 按上游报告记录，响应头含 `X-Request-ID`。
- AC-1.2 `input` 为字符串数组（≥2 条）：返回 `data` 条数与输入一致且 `data[i].index == i`，顺序正确，不重排不丢失。
- AC-1.3 非法输入（坏 JSON、缺 model/input、数组混入非字符串、空数组、未支持字段）返回 4xx + 现有错误信封与 `request_id`，不触达受控上游（断言上游计数为零）。
- AC-1.4 请求不支持 embeddings 的别名或参数时，返回可诊断错误（能区分"模型不支持 embeddings"与"参数不支持"，区别于 `upstream_protocol_error` 类模糊失败）。
- AC-1.5 保留相邻行为：同一 Key 的 `/v1/chat/completions` 与 `/v1/models` 契约、错误码、幂等键行为不变（既有回归继续通过）。

**AC-2 授权、隔离与限额**
- AC-2.1 未授权/停用 Key 401；别名未授予该 Key 或租户 403；租户暂停 403；均留 rejected 记录，不触达上游。
- AC-2.2 超过 calls/RPM/TPM/在途/金额任一限额返回 429（`tenant_`/`key_` 前缀码），embeddings 调用与聊天共用同一限额账户（混合计数可观察）。
- AC-2.3 拒绝路径有记录证据；成功或失败结束后 admissions 计数落库、并发释放、预留结算有据（沿用现有表结构与 metering 证据方式）。
- AC-2.4 有 TPM/硬预算限制的租户/密钥可正常发起 embeddings 调用（D5 差距闭合），预留与结算语义与聊天一致。
- AC-2.5 保留相邻行为：聊天在相同限额下的行为与既有 metering 回归不变。

**AC-3 请求 ID 关联用量与费用**
- AC-3.1 同一请求 ID（响应头 `X-Request-ID`）可在服务端查询到调用记录与用量明细：attempts、prices、charge_entries、admissions 关联完整（沿用 `workspace/requests/{id}` 现有查询）。
- AC-3.2 已知用量写入 `charge_entries` 并计出 cost/fee；上游未报用量时记未知（pending/预留），`unknown_is_not_zero` 语义保持；embeddings 契约内成功调用不因缺 `completion_tokens` 被误记未知（D6 差距闭合）。
- AC-3.3 未知费用不记为已结算零元（沿用现有账本语义，既有断言不弱化）。
- AC-3.4 保留相邻行为：聊天请求的关联查询与账单汇总不变。

**AC-4 真实供应商核验（单独报告）**
- AC-4.1 从服务端经已授权私有配置引用对真实上游 `embedding-3` 发起调用，单独报告实际请求、实际响应摘要（模型、维度、usage、耗时）与结论；真实结果不与受控 HTTP 结果混合陈述。
- AC-4.2 缺安全引用（无已授权私有配置）或缺模型权限时，交付明确标记"真实联调阻塞"并列出所需具体输入；受控 HTTP 的实现与验证照常保留并交付。
- AC-4.3 任何受控上游结果不声明为真实厂商通过；真实联调未执行时保持未验状态（沿用"供应商联调 Not Run"的报告口径）。

## 6. 非目标

- 不新增管理端页面或工作台功能承诺；不新增权限角色、限额类别或计费类别。
- 不改动聊天入口契约、既有错误码语义、既有 schema 迁移约定（如设计确需 schema 变更，按现行 upgrade/备份契约执行）。
- 不承诺 `/v1/embeddings` 之外的 OpenAI 协议端点；不声称兼容未实现的协议参数。
- 不在本 Run 内合并、部署或平台仓回写（平台 Connector 负责）。

## 7. 未决问题

无需要用户决定的产品边界冲突。AC 与规则已由任务材料给定，R2 白名单、D5/D6/D7 的实现取向、AC-4 私有引用的提供方式（运行时经受支持入口注入、不入库不入仓）均属设计职责，按既有授权自主决策并记录；引用缺失时按 AC-4.2 标记阻塞，不阻塞本轮交付。

## 8. 交设计的输入

1. 补齐 D1–D7 的整体方案：入口与校验（D1/D4）、上游 `/embeddings` 请求与响应校验、顺序/索引核对（D2/D3）、bounded 预留路径（D5）、已知零输出结算语义（D6）、模型能力来源（D7）。
2. embeddings 参数白名单与错误码清单（R1–R3），考虑 `embedding-3` 真实验证可能需要的可选参数（如 `dimensions`），未支持参数明确拒绝。
3. 模型能力标记若需 schema 变更：按现行显式 upgrade、失败保留源数据、备份/恢复契约设计迁移链。
4. AC-4 真实核验的执行方式：私有配置引用的安全注入与"单独报告"的产出位置；阻塞标记的呈现形式。
5. 验证计划：新增用例放入既有分组（`internal/relay/*_test.go`、`tests/verify`、受控上游夹具）；`make verify-change` 起步、全量 `make verify` 为最终门槛；选测规则如需登记新边界，改 `tests/change-rules.json` 并说明理由。
