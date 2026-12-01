# Issue #146 需求与验收标准：聊天与向量 Key 速率限制核对与补齐

- Run：`7326673f98b1824a99f97deed9353493`；节点 requirements；日期 2026-12-01
- 当前基线：main `e7ff735921551a3bd224b880b222e4750b84116b`（批次 #81 第 03 项，承接 #84，旧入口运行记录保留历史；第 02 项 embeddings 已由 PR #145 合入；复用 #34 与 PR #36 受控测试资产）
- 结论：**Ready for Design**。核对结论：聊天与向量共用同一条 `admit` 限额路径，次数/RPM/TPM 三维独立语义在实现层无已知分歧；真实差距集中在**向量路径的受控验证缺口（D1–D7）**与**次数自然月窗口恢复用例（D8，两端点共同缺失）**。本节点不实现、不运行验证、不声明任何 AC 通过。

## 1. 目标与范围

使用同一网关 API Key 调用普通聊天、SSE 聊天与文本向量时，看到一致的 Key/租户限流行为与用量口径：

1. 核对已合入实现（main `e7ff735`）与既有验证对次数、RPM、TPM 三维及超限/恢复/隔离/轮换场景的覆盖。
2. 只补真实差距：为向量路径补齐缺失的受控限流用例（含错误与取消的用量口径），并补一条自然月窗口恢复用例；不改既有语义。
3. 若补齐的受控测试暴露实现与既定语义不一致，按现行语义修复并在实现记录中说明，不弱化既有断言。

明确保留：聊天入口 `/v1/chat/completions`（含 SSE）、`/v1/embeddings` 契约、`GET /v1/models`、现有授权与错误码风格、在途上限与金额预留的现行语义及全部既有回归不变。本任务不新增管理端页面、限额类别或计费类别。

## 2. 角色

平台管理员：配置租户/Key 两级 calls、RPM、TPM（及在途、预算）限额并核对用量（同现有职责，无新角色）。
应用调用方：持同一把 Key 调用聊天与向量，超限时收到可诊断错误并可按 request_id 追溯记录（同现有调用方，无新角色）。

## 3. 业务规则（现行实现语义核对，稳定引用）

- **R1 三维独立语义**：calls（次数）= 自然月窗口（period `2006-01`）内接纳数；RPM = 自然分钟窗口内接纳数；TPM = 自然分钟窗口 token 量（运行中 admission 的 `tokens_reserved` + 本分钟已结算已知 token）。三者对 tenant 与 key 两级独立累计、独立判断（`internal/relay/accounting.go:82-110,278-301`）；`overLimit` 语义为余量内接纳、等值后下一单位拒绝（`accounting.go:112-114`）。
- **R2 统一限额账户**：同一 Key/租户下普通聊天、SSE 与向量共用同一 admissions 账户与同一窗口，混合计数可观察（`admit` 由入口契约选择但限额循环端点无关，`accounting.go:127-315`）；向量预留仅含输入 bound（`reserveOutput=0`，`internal/relay/protocol.go:385`），成功后按上游用量精算，输出为契约已知零。
- **R3 超限可诊断且不触达上游**：任一维度超限返回 429，错误码带 `tenant_`/`key_` 前缀（`tenant_calls_exceeded`、`key_rpm_exceeded` 等，`accounting.go:287-301`）；请求留 rejected 记录（`error_code`、`attempts=0`、`X-Request-ID`），受控上游派发计数零增量，各维度与各级用量不变。
- **R4 窗口与恢复**：自然窗口推进后计数自动恢复——分钟推进释放 RPM/TPM，自然月推进释放 calls；时钟单调防回拨（`admissionClock`，`accounting.go:116-125`），重启、备份恢复后窗口与用量守恒（既有 clock recovery 回归）。
- **R5 并发接纳、隔离与轮换**：并发竞争下接纳数不超过剩余容量（admit 事务原子）；Key 之间不共享 Key 级限额，同租户各 Key 用量之和等于租户池；轮换新旧 secret 共享同一 `key_id`，既有用量与拒绝边界延续、不重置。
- **R6 相邻机制交互**：在途上限（concurrency，批次 17 验收主体）与金额预留（budget，批次 08 验收主体）与三维检查在同一 admit 循环执行；本项保持其交互既有语义——向量在途按 input-only 预留计入 TPM 观察与并发占用，有 TPM/硬预算的 Key 可正常发起向量调用；完整验收不扩入本项。

## 4. 与当前 main 的差距核对（均为验证覆盖缺口；实现为共享路径，无已知行为分歧）

| # | 差距 | 证据（main `e7ff735`） | 对验收的影响 |
|---|---|---|---|
| D1 | 向量路径无 TPM 拒绝用例：`*_tpm_exceeded` 仅存在于 chat（tenant/key 两 scope） | `metering_regression_test.go:349-368`；embeddings 测试中 TPM 均设 10000 不设限（`embeddings_test.go:511,576`） | AC-1.2 需补向量 TPM 等值/超出用例，并以 input-only 预留参与等值边界 |
| D2 | 向量路径无 Key 级限额用例：向量 429 用例仅 tenant 前缀 | `embeddings_test.go:541,588`（`tenant_concurrency_exceeded`、`tenant_rpm_exceeded`）；mixed 用例只设 tenant RPM（`embeddings_test.go:576`） | AC-2.1 需补 `key_rpm_exceeded`/`key_tpm_exceeded` 向量用例 |
| D3 | 向量路径无 calls 次数用例：全测试树无 `*_calls_exceeded` 向量触发；混合计数仅有 usage 快照观察、无拒绝路径 | `embeddings_test.go:592-597`（观察 Calls=2）；grep 全树 `calls_exceeded` 测试零命中 | AC-1.3 需补向量 calls 拒绝用例 |
| D4 | 向量路径无自然窗口恢复用例：分钟推进恢复仅 chat | `metering_regression_test.go:337-345`（RPM 新分钟恢复）、`:365-366`（TPM pending 跨分钟） | AC-3.1 需补向量分钟恢复用例 |
| D5 | 向量路径无并发接纳竞态：向量仅串行在途（1 在途 + 1 拒绝） | `embeddings_test.go:524-547`；chat 有 8 路原子竞争（`metering_regression_test.go:450-476`、`console_resource_matrix_test.go:240-254`） | AC-2.2 需补向量并发竞争用例（对齐既有断言模式） |
| D6 | 向量路径无 Key 隔离与轮换用例：multi_key 与 old_new_generation 仅 chat | `metering_regression_test.go:396-486`、`console_resource_matrix_test.go:202-304` | AC-2.3/AC-2.4 需补向量隔离与轮换不重置用例 |
| D7 | 向量路径错误/取消口径不完整：无客户端取消用例；上游违规用例不断言结算口径（usage 已报/未报） | `embeddings_test.go:649-685`（只断言 state/error_code/attempts）；ledger 口径仅覆盖成功路径（`embeddings_test.go:406-494`）；chat/SSE 错误与取消完整（`metering_regression_test.go` Terminal/Cancellation/Undispatched/Timeout） | AC-4.2/AC-4.3 需补向量失败与取消的用量口径用例；取消/超时处理端点无关（`routed_proxy.go:19-33,287-296`），预期无需产品代码变更 |
| D8 | 次数自然月窗口恢复无用例（chat 与向量共同缺失）：全树无跨自然月时钟推进；clock recovery 仅验证回拨防护与守恒 | `console_clock_recovery_test.go:78-99`（`month regressed` 防回拨）；grep 无 AddDate/月跨推进 | AC-3.2 需补一条自然月推进恢复用例（端点任选，chat 或向量） |

### 4.1 已确认可复用（非差距，不重做）

- 统一限额实现：`Store.admit` 五维检查循环与 429 错误码（`accounting.go:278-305`）、`usageFor` 窗口累计（`accounting.go:82-110`）；向量与聊天共用，无端点分支。
- chat 侧矩阵资产（#34 / PR #36）：metering（RPM/TPM 两 scope 等值/超出/近边界/分钟恢复/未知携带/对账）、metering competition（并发接纳、multi_key 隔离、轮换不重置）、resource matrix（五维 × 两 scope 零界/等值/null）、shared resources（并发 N 容量、轮换）、clock recovery（calls 月守恒、重启/恢复）、metering Terminal/Cancellation/Undispatched/Timeout（聊天与 SSE 错误、取消、超时口径）。
- 向量侧已有覆盖：混合租户 RPM 共享窗（`embeddings_test.go:562-598`）、在途上限与 input-only 预留（`embeddings_test.go:496-560`）、成功路径账本口径 known/unknown/partial 与对账（`embeddings_test.go:406-494`）、上游违规 502 可诊断（`embeddings_test.go:639-685`）、本地与授权拒绝零派发（`embeddings_test.go:250-351,600-637`）。
- 断言与夹具模式：`meteringReject`/`rejectEvidence`（同 id 证据 + 派发零增量）、`resourceUsage`（权威用量观测）、`governedInstallationWithHandler`/`embeddingsInstallation`（受控上游与 clock seam）、阈值内接纳已由全部成功用例在非零 tenant TPM/预算下持续证明。
- 固定验证入口与选测：`make verify-change` 起步；`internal/relay/*_test.go` 改动命中既有 `relay-go-tests` 规则（`tests/change-rules.json`），无新模块边界则无需登记。

## 5. 验收标准（本期解释，编号本 Run 内稳定引用）

**AC-1 三维独立语义与统一账户（向量与聊天一致）**
- AC-1.1 混合计数：同一 Key 依次聊天与向量调用后，tenant 与 key 两级 `usage.calls/rpm/tpm` 同时计入两类调用（既有 mixed 用例保持，补 Key 级观察）；`GET limits` 用量口径不变。
- AC-1.2 TPM 独立拒绝（向量）：tenant 或 key 级 TPM 设为等值边界时，向量调用以 input-only 预留参与比较——余量内接纳、超出返回 429 `*_tpm_exceeded`；向量预留不含输出 bound。
- AC-1.3 calls 独立拒绝（向量）：月窗阈值内接纳、等值后下一笔返回 429 `*_calls_exceeded`（tenant/key 至少一侧覆盖，建议两侧）。
- AC-1.4 维度互不串扰：任一维度超限拒绝不改变其他维度、另一级 scope 的用量与受控上游派发计数（沿用 `meteringReject` 断言模式；新增拒绝用例一律断言派发零增量，含既有 mixed 用例未覆盖的该断言）。

**AC-2 Key 级限额、并发接纳、隔离与轮换（向量路径）**
- AC-2.1 Key 级拒绝：向量触发 `key_rpm_exceeded` 与 `key_tpm_exceeded` 各至少一例，429、rejected 证据、零派发。
- AC-2.2 并发接纳：向量路径多路并发竞争同一限额账户，接纳数不超过剩余容量，拒绝者 429 且 request_id 唯一、零派发；接纳完成后结算正确（对齐 `meteringCompetition` 断言模式）。
- AC-2.3 Key 隔离：同租户两把 Key 的 Key 级用量互不共享，两级之和等于租户池；第三把独立租户 Key 不消费原租户池。
- AC-2.4 轮换不重置：轮换产生新 secret 后，旧/新 secret 共享同一 `key_id` 用量与窗口，既有用量、在途与拒绝边界不变；keys 列表仍为单应用多 generation。

**AC-3 自然窗口恢复**
- AC-3.1 向量分钟恢复：向量调用被 RPM（或 TPM）拒绝后，时钟推进到下一自然分钟，同 Key 向量调用恢复接纳，旧分钟用量不再计入 RPM/TPM（calls 月计数保留）。
- AC-3.2 calls 月窗恢复：时钟跨自然月推进后，新 period 计数从零、先前接纳不再计入当前 calls；既有防回拨与重启/恢复守恒回归保持（端点任选，chat 或向量均可）。

**AC-4 错误与取消的用量口径**
- AC-4.1 聊天与 SSE 既有错误/取消回归保持：Terminal（失败 502 known/unknown）、Cancellation（SSE 取消，预留保持、无上游重放、跨分钟释放）、Undispatched、Timeout 全部既有断言不弱化。
- AC-4.2 向量上游失败口径：受控上游失败且已报 usage → 已知结算（pending=0、预留释放）；未报 usage → pending 保留、input bound 预留保持；记录 state=`upstream_failed`、错误码与 attempts 关联可诊断。
- AC-4.3 向量客户端取消：在途向量调用取消后 state=`canceled`/`client_canceled`、并发占用释放、预留按现行取消结算语义保持、上游零重放；口径与聊天取消一致。
- AC-4.4 SSE 不适用于向量：向量请求 `stream` 字段本地拒绝（既有覆盖保持）；不新增向量流式承诺。

**AC-5 相邻行为与批次交互**
- AC-5.1 聊天矩阵回归保持：metering、resource matrix、shared resources、clock recovery 全部既有断言与窗口语义不变。
- AC-5.2 交互语义保持：向量在途按 input-only 预留计入 TPM 观察与并发占用（既有 embeddingsBounded 保持）；有 TPM/硬预算的租户/Key 可正常发起向量调用；在途上限与金额预留的完整验收仍归批次 17/08，本项不扩入。
- AC-5.3 错误码风格不变：429 信封含 `error.code` 与 `X-Request-ID`/`request_id`，不新增错误码类别或状态码语义。

**AC-6 真实验证边界**
- AC-6.1 Key 速率限制属网关本地行为，以受控上游验证为准；真实厂商验证范围本项无新增（限流不依赖供应商）。上游自身 429 的既有映射 `upstream_rate_limited`（`routed_proxy.go:166-169`）回归保持，不声明为真实供应商限流已验；受控结果任何时候不充当真实厂商证据。

## 6. 非目标

- 不改变限额维度定义、窗口粒度（月/分钟）、`overLimit` 等值语义、错误码清单或状态码映射。
- 不新增管理端页面、工作台功能、权限角色、限额或计费类别；不做 schema 变更。
- 不扩入在途上限（批次 17）与金额预留（批次 08）的验收主体，仅保持交互语义。
- 不承诺 `/v1/embeddings` 流式；不承诺真实供应商限流联调；不在本 Run 内合并、部署或平台仓回写。

## 7. 未决问题

无需要用户决定的产品边界冲突。三维语义、窗口口径与错误码均由现行实现与既有测试断言确认；D1–D8 全部为验证覆盖缺口，用例组织、夹具复用与断言粒度属设计职责，按既有授权自主决策并记录。若新用例暴露实现缺陷，按现行语义修复并在实现记录中说明，不需用户裁决。

## 8. 交设计的输入

1. D1–D8 的补齐方案：向量路径 TPM/calls 拒绝、Key 级限额、分钟与月窗恢复、并发接纳、隔离与轮换、失败与取消口径的用例设计；建议扩展 `embeddings_test.go` 既有分组（复用 `embeddingsInstallation`、clock seam、`meteringReject`/`rejectEvidence`/`resourceUsage` 模式），不新建测试框架。
2. AC-3.2 月窗推进用例的端点选择与实现方式（clock seam 前向推进，注意 `admissionClock` 单调语义与价格/ bound 的 effective 过滤不受影响）。
3. 验证计划：新增用例落 `internal/relay/*_test.go` 既有分组（`go-relay` 选测规则已覆盖，无新边界则不改 `tests/change-rules.json`）；`make verify-change` 起步、全量 `make verify` 为最终门槛；进程内与 ActualHTTP 双模式沿用既有约定。
4. 若测试暴露实现与既定语义不一致：按 R1–R6 修复，保持既有断言不弱化，并在 implementation.md 记录差异与修复证据。
5. 交付与 QA 按批次要求记录阶段耗时、等待、PR 与合入证据；受控测试单独留证；独立 QA 按实际执行的用例核对聊天、SSE 与向量限流覆盖，若选测扩大到快测，报告列出实际命中用例及受限项。
