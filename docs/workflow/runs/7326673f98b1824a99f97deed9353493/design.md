# 设计方案：核对并补齐聊天与向量 Key 速率限制验证（Issue #146，批次 #81 第 03 项）

上游：同目录 `requirements.md`（R1–R6 语义、D1–D8 差距、AC-1～AC-6）。本方案只决定用例组织、夹具复用、断言口径与验证计划；不改限额维度、窗口粒度、`overLimit` 等值语义、错误码清单与任何既有断言。

## 1. 结论

纯验证覆盖补齐，无产品语义变更、无架构边界变化：

- **改动落点**：`internal/relay/embeddings_test.go`（D1–D7：新增 5 组测试函数 + `vectorUpstream` 两个失败模式 + 3 个文件内辅助函数 + `embeddingsLimitsMixed` 最小扩展）与 `internal/relay/metering_regression_test.go`（D8：新增 1 组测试函数）。不新建测试文件与测试框架。
- **预期产品代码零改动**：取消/超时处理端点无关（`routed_proxy.go:19-33,287-296` 由 `request.Context()`/`ctx` 判定），限流检查端点无关（`Store.admit` 由入口契约选择限额外循环端点无关）。若新用例暴露实现与 R1–R6 不一致，按现行语义修复、既有断言不弱化，并在 implementation.md 记录差异与修复证据（requirements §7 已授权）。
- **architecture.json 核对**：改动全部为 `internal/relay/*_test.go`，在 archcheck 排除清单（`**/*_test.go`）内且属于既有 `relay` 模块，无新包、无跨模块依赖变化，**不需要更新**。
- **选测规则核对**：`internal/relay/*_test.go` 命中既有 `relay-go-tests` 规则（`tests/change-rules.json`）→ `go-relay` 组（`go test -race -count=1 ./internal/relay -parallel=4`），**不需要修改 change-rules.json**。若实现缺陷修复触及产品代码，将命中 `relay-go-shared`（`accounting.go`/`routed_proxy.go` 在列）→ `go-relay` + `browser-console-quick`。

## 2. 被测语义锚点（main `e7ff735`，稳定引用）

| 语义 | 位置 |
| --- | --- |
| 五维检查循环（tenant 先、key 后）：calls→rpm→tpm→concurrency→budget；429 码 `{tenant\|key}_calls_exceeded` 等 | `internal/relay/accounting.go:278-301` |
| `overLimit`：余量内接纳、等值后下一单位拒绝（`used > *limit \|\| additional > *limit-used`） | `accounting.go:112-114` |
| 窗口口径：calls=自然月 `2006-01`，RPM/TPM=自然分钟 `2006-01-02T15:04`；TPM=running `tokens_reserved` + 本分钟已结算已知 token | `accounting.go:82-110`（`usageFor`） |
| 向量契约 `reserveOutput ≡ 0` → 预留仅含 input bound | `protocol.go:385`、`accounting.go:253-265` |
| 非 200 响应同样解析 usage（vector 失败口径的依据） | `routed_proxy.go:152-161` |
| 500 为 temporary → 跨 3 候选重试 | `routing.go:371-373`、`routed_proxy.go:34,308-311` |
| 取消/超时判定端点无关；`canceled/client_canceled`、`timeout/request_timeout` | `routed_proxy.go:19-33,287-296` |
| 时钟：`fixture.clock` seam → `Config.Clock`；持久高水位 `console_clock` 单调防回拨 | `console_contract_test.go:88`、`console_clock.go:62-103` |

## 3. 夹具常量与期望值推导

`embeddingsInstallation` 夹具常量：3 候选、bounds `max_input=40/max_output=8`、tenant 输入/输出费率 `1e6`、`knownUsage(1)` = prompt 7 / total 7（completion 契约已知零）。由此推导（研发实现时按同一式子复核，若夹具常量调整须同步重算）：

- **向量单次接纳预留** = 3 × (40 input + 0 output) = **120 tokens**，fee 预留 **120**（`embeddingsBounded` 已实证在飞值）。
- **已知结算** = 7 tokens、fee 7（`embeddingsLedger` 已实证）。
- **TPM 等值边界**：1 次已知调用后 `used.TPM=7`；limit=127 → `additional(120) = limit-used(120)` → **等值接纳**；结算后 `used=14`，下次 `120 > 113` → 拒绝。等值接纳本身即 input-only 参与比较的证明——chat 形状预留 3×(40+8)=144 会在此边界拒绝。
- **失败未知持仓**（单次已派发 attempt、无 usage）= 40+8 = **48**（`embeddingsUsageFrom` 对缺失 usage 对象按全未知处理，`protocol.go:520-529`；`embeddingsLedger` mode 1 已实证 48）。

`meteringInstallation` 常量（D8 用）：单候选 upstream 3、bounds 100/100、`knownUsage` 3/4/7 → 单次预留 **200** tokens/fee，已知结算 7 tokens/fee 7；起点时钟 2026-10-01T00:01Z。

## 4. 用例设计（D1–D8 → 测试函数）

全部新函数沿用既有 `InProcess`/`ActualHTTP` 双入口模式（embeddings 系先 `skipWithoutListener`，metering 系与其同文件兄弟一致）。每组独立 fixture，subtest 间零耦合，`-parallel=4` 安全。

### 4.1 D1+D2+D3：`TestEmbeddingsRateDimensions*`（embeddings_test.go）

subtest 矩阵（每例独立 fixture，PUT limits 用 `update()` 闭包维护 revision，租户首 PUT `Revision:1`、key 首 PUT `Revision:1`）。bounded 语义全程不得解除：非目标维度的既有约束原样保留（tenant 侧 `TPM:10000`+`Budget:10000` 为夹具默认，key 侧 PUT 照 `meteringWindows` 携带 `TPM:10000`）；`tenant_tpm`/`key_tpm` 的 PUT 以目标边界值（127）替换目标 scope 的 TPM、保留 `Budget` 与 `Hard:true`：

| subtest | scope | 编排 | 断言 |
| --- | --- | --- | --- |
| `tenant_tpm` | tenant | 已知向量调用 1 次 → tenant TPM=127 → 第 2 次接纳（等值）→ 第 3 次 429 | 等值接纳（input-only 证明，见 §3）；429 `tenant_tpm_exceeded`；rejected 证据（`rejectEvidence`：`error_code`、`state=rejected`、`attempts=0`）；派发零增量；tenant+key 双 scope 用量逐字段不变 |
| `key_tpm` | key | 同上编排于 key 路径 `tenants/<t>/keys/<id>/limits` | 429 `key_tpm_exceeded`；同上全套（key 触发时 tenant 用量不变） |
| `key_rpm` | key | key RPM=1 → 1 次接纳 → 第 2 次 429 | 429 `key_rpm_exceeded`；同上全套 |
| `tenant_calls` | tenant | tenant Calls=2 → 2 次接纳 → 第 3 次 429 | 429 `tenant_calls_exceeded`；双 scope 用量不变（含 key 级 calls 停在 2） |
| `key_calls` | key | key Calls=2 → 2 次接纳 → 第 3 次 429 | 429 `key_calls_exceeded`；tenant 用量不变 |

公共断言封装为新辅助 `vectorReject`（见 §5），语义对齐 `meteringReject`（metering_regression_test.go:150-167）。每个 subtest 的接纳步用 `resourceUsage` 观察中间值（等值接纳后 TPM=14 等），保证拒绝确因目标维度触发。

### 4.2 D4：`TestEmbeddingsWindowRecovery*`（embeddings_test.go）

scope ∈ {tenant, key} 循环。编排：**先把时钟前移到月内**（`fixture.clock.Store(time.Date(2026,10,15,8,0,0,0,time.UTC).UnixNano())`，理由见 §6 陷阱 1）→ 目标 scope RPM=2 → 2 次接纳 → 第 3 次 429 `*_rpm_exceeded` → `fixture.clock.Add(int64(time.Minute))` → 第 4 次接纳 200。

断言（`resourceUsage` 双 scope）：恢复后 `RPM=1`（旧分钟不计入）、`Calls` 保留为 4（月计数跨分钟保留）、`TPM` 只含新分钟已结算值（旧分钟 known token 释放）且无在途残留（Reserved=0、Pending=0、Concurrency=0）。覆盖 AC-3.1（向量分钟恢复）+ 维度互证（calls 月窗 ≠ rpm 分钟窗）。

### 4.3 D5：`TestEmbeddingsCompetition*`（embeddings_test.go）

镜像 `meteringCompetition`（metering_regression_test.go:386-523）的单池简化版，全部走 `/v1/embeddings`：

1. 已知向量 warmup（hits=1，已结算）；
2. tenant RPM=2；置 `fixture.block/entered`（entered 容量 8）；
3. 启动 1 个向量调用，`resourceWait(entered)` 确认在飞（hits=2，Reserve=120，Concurrency=1）；
4. gate 放行 8 路并发 `vectorContend`（同一 embeddingsKey）→ 恰 1 路接纳（`resourceWait` 第 2 次），7 路 429 `tenant_rpm_exceeded`；
5. 断言：7 个拒绝 request_id 互异且非空、`rejectEvidence` 各自 attempts=0、期间 hits 停在 3；占用快照 `tenant {Calls:3, RPM:3, TPM:247, Concurrency:2, Fee:7, Reserved:240}`；
6. `releaseResources` → 2 路接纳各 200 → 终态 `{Calls:3, RPM:3, TPM:21, Fee:21, Concurrency:0, Reserved:0, Pending:0}`（结算正确），hits=3；key 级用量 == tenant 级（单 Key 租户）。

deferred 兜底释放 + 5s deadline 收割，全部照抄 `meteringCompetition` 的 drain 模式（:436-449）。

### 4.4 D6a：`TestEmbeddingsKeyIsolation*`（embeddings_test.go）

1. 同租户发第二把向量 Key（`KeyInput{Models: ["governed","vector"]}`）；
2. key1 限额 RPM=1 → key1 向量 1 次接纳 → key1 第 2 次 429 `key_rpm_exceeded`（零派发）；
3. key2 向量调用接纳 200 —— key1 的 Key 级耗尽不泄漏到 key2；
4. 断言 `key1{Calls:1,RPM:1}` + `key2{Calls:1,RPM:1}` 逐字段之和 == tenant 池 `{Calls:2,RPM:2}`；
5. 独立租户：新建 tenant → `PUT models/vector/tenant-grants` 置 `[原租户, 新租户]` → 新租户发 Key（Models 含 vector）→ 向量接纳 200，原 tenant 用量逐字段不变（第三把独立租户 Key 不消费原池）。

### 4.5 D6b：`TestEmbeddingsRotationNonReset*`（embeddings_test.go）

1. 旧 secret 向量 warmup（key 级 Calls=1）→ `POST tenants/<t>/keys/<embeddingsKeyID>/rotations` `{expected_revision:1, transition_hours:1}` → **断言轮换后 key/tenant 用量逐字段不变**（不重置）；
2. key RPM=2 → 新 secret 向量接纳 200（Calls=2，等值）；
3. 旧 secret 向量调用 → 429 `key_rpm_exceeded`（新旧 generation 共享同一 key_id 窗口与拒绝边界）；新 secret 再次调用同样 429；
4. `GET tenants/<t>/keys`：单应用单条目、revision 2、generations 长度 2（镜像 `sharedResourcesScenario` old_new_generation 尾部断言，console_resource_matrix_test.go:295-304）。

### 4.6 D7：`TestEmbeddingsFailureAccounting*`（embeddings_test.go）

单 fixture 内三个顺序 case（`mode` 为 `atomic.Int64` 可切换）：

| case | 编排 | 断言 |
| --- | --- | --- |
| A 已报 usage 失败 | `vectorUpstream` 新 mode 9：`500 + {"error":{...},"usage":{"prompt_tokens":7,"total_tokens":7}}`（embeddings 路径；非 embeddings 路径维持现 chat 应答） | 502 `upstream_attempts_exhausted`；detail `state=upstream_failed`、`attempts=3`（500 temporary 跨 3 倨选）；账本：`pending=0`、`tokens_reserved=0`、`fee_reserved=0`、每 attempt usage 7 tokens 已记录；tenant `{Calls:1, RPM:1, TPM:21, Fee:21}`（已知结算 ×3） |
| B 未报 usage 失败 | 新 mode 10：`500 + {"error":{"code":"controlled_unknown"}}` | 502 exhausted、`state=upstream_failed`；`pending=3`（每 attempt 各自 unknown）、`tokens_reserved=144`、`fee_reserved=144`（3×48，对齐 §3 推导） |
| C 客户端取消 | mode 0 + `fixture.block` 阻塞在飞；新增 `embedContext(ctx, body, operation)` 发可取消向量请求；`entered` 确认在飞 → `cancel()` → 轮询 detail（5s deadline，镜像 `meteringCancellation` :699-712） | `state=canceled`、`error_code=client_canceled`、attempts=1；`hits=1`（上游零重放）；用量 `{Calls:1, RPM:1, TPM:48, Reserved:48, Pending:1, Concurrency:0}`（并发占用释放、预留按取消结算语义保持）；时钟 +1min 后 `RPM=0`、`TPM/Reserved/Pending` 保留、`Calls` 保留 |

case C 前时钟先前移月内（§6 陷阱 1）。case A/B 恢复 `mode.Store(0)` 收尾防串扰。

### 4.7 D8：`TestMeteringMonthWindow*`（metering_regression_test.go，端点选 chat）

scope ∈ {tenant, key} 循环（对齐 `meteringWindows` 结构，补齐 calls 维度的窗口矩阵）。编排与断言：

1. 目标 scope limits 加 `Calls=2`（其余维度保持 `TPM:10000`/budget，租户侧 `Revision:1` 起、key 侧 `Revision:1` 起）；
2. chat 2 次接纳 → `meteringAssert` 双 scope `{Calls:2, RPM:2, TPM:14, Fee:14}`（等值满）；
3. 第 3 次 → `meteringReject(…, 429, scope+"_calls_exceeded")`（复用既有 helper：双 scope 用量不变 + 派发零增量 + 同 id rejected 证据）；
4. `fixture.clock.Store(time.Date(2026,11,1,0,2,0,0,time.UTC).UnixNano())` 跨自然月 → 第 3 次同 body **接纳 200**：旧月计数不再计入（`usageFor` period 口径换月），新月 `{Calls:1, RPM:1, TPM:7, Fee:7}`（fee 亦 period 口径，旧月费用不混入）；
5. 再接纳 1 次（新月等值 2）→ 第 3 次 `meteringReject` 再拒 —— 证明限额在**新月窗口重新武装**，而非全局终身计数；
6. 不重复既有防回拨/重启守恒断言（`console_clock_recovery_test.go` 保持不动）。

### 4.8 既有用例最小扩展：`embeddingsLimitsMixed`（AC-1.1/AC-1.4）

现有 mixed 用例（embeddings_test.go:570-598）已断言 tenant `{Calls:2,RPM:2}` 与 key `Calls=2`。补三处、不改既有断言：

1. 429 后补 `rejectEvidence(id, "tenant_rpm_exceeded")`（已有 id）；
2. 补派发零增量断言（拒绝前后 `value.hits` 不变——当前缺失）；
3. key 级 `resourceUsage` 补 `RPM=2` 观察（与 tenant 共窗，AC-1.1 的 Key 级观察）。

## 5. 新增辅助（全部文件内小函数，不建框架）

| 辅助 | 签名意图 | 依据模式 |
| --- | --- | --- |
| `vectorReject` | 快照 tenant+key 用量与 hits → 调 `embed` → 断言 429/`error.code`/`request_id` 与 `X-Request-ID` 一致 → `rejectEvidence` → 双 scope 用量逐字段不变 → 派发零增量 | `meteringReject` |
| `vectorContend` | goroutine 内 POST `/v1/embeddings`（可带 secret），返回 `resourceReceipt{status,id,err}` | `resourceGenerate` |
| `embedContext` | `gateway` 变体，接受 `context.Context` 构造可取消请求 | `meteringCancellation` 请求构造 |
| `vectorUpstream` 扩展 | mode 9/10（§4.6）；既有 0–8 分支与 chat 回退分支不动 | — |

## 6. 设计引入的验证风险（实现级注意，交研发）

1. **时钟与月界耦合（最重要）**：embeddings fixture 起点为 2026-09-30T23:59Z，距自然月界仅 1 分钟。凡「+1 分钟后断言 Calls 保留」的用例（§4.2、§4.6 case C），必须先把时钟**前移**到月内（如 2026-10-15T08:00Z），否则 +1min 跨月使 `usageFor` 的 period 口径换月、Calls 归零——那是窗口语义而非实现缺陷，误判会引出错误「修复」。只前移不回拨（`admissionClock`/`console_clock` 高水位单调，`accounting.go:116-125`）；前移不影响价格 `effective` 过滤（建价时刻 ≤ 任何前移后的 now）。D8 直接利用起点贴月界 + `Store` 到 11 月完成跨月。
2. **500 重试放大断言**：向量 500 触发 3 倌选重试，失败口径断言必须按 attempts=3 推导（§3/§4.6），不能照抄 chat 单候选直觉；若期望单 attempt，应改用非 temporary 失败形状（既有违规用例已覆盖，不重复）。
3. **PUT limits 全量替换**：`ResourceLimits` PUT 覆盖整行，新用例构造 limits 时须携带 `Hard:true` 与既有 TPM/Budget（否则意外解除 bounded，触发不同校验路径）；revision 递增按 meteringWindows 的 `update()` 闭包模式。
4. **竞争测试的确定性**：先 warmup+在飞占满 N-1 槽再放行竞争者（§4.3 顺序不可倒置）；所有等待用 channel/带 deadline 轮询，禁止 sleep 计步；defer 兜底 `releaseResources` 防 goroutine 泄漏污染 -race。
5. **取消结算时序**：`cancel()` 后 settle 异步完成，断言前轮询 detail 至 `state=canceled`（沿用 meteringCancellation 5s deadline 模式），不要假设同步可见。
6. **预算约束**：新增约 24 个 fixture 实例（双模式合计），与既有矩阵同量级，`go-relay` 600s 预算不变；不以缩短 deadline/减少等待为优化手段（会引入 flaky）。

## 7. AC 覆盖矩阵

| AC | 覆盖用例 |
| --- | --- |
| AC-1.1 混合计数 + Key 级观察 | §4.8 mixed 扩展（key RPM）；§4.4 key2 观察旁证 |
| AC-1.2 向量 TPM 独立拒绝（input-only 等值） | §4.1 `tenant_tpm`/`key_tpm` |
| AC-1.3 向量 calls 独立拒绝 | §4.1 `tenant_calls`/`key_calls`（两侧） |
| AC-1.4 维度/级互不串扰 + 派发零增量 | `vectorReject` 全量断言；§4.8 补派发零增量 |
| AC-2.1 Key 级拒绝 | §4.1 `key_rpm`/`key_tpm` |
| AC-2.2 并发接纳 | §4.3 Competition |
| AC-2.3 Key 隔离 | §4.4 KeyIsolation |
| AC-2.4 轮换不重置 | §4.5 RotationNonReset |
| AC-3.1 向量分钟恢复 | §4.2 WindowRecovery |
| AC-3.2 calls 月窗恢复 | §4.7 MonthWindow（chat，双 scope） |
| AC-4.1 chat/SSE 既有回归保持 | 不改 `metering_regression_test.go` 既有函数一字（仅文件尾新增） |
| AC-4.2 向量上游失败口径 | §4.6 case A/B |
| AC-4.3 向量客户端取消 | §4.6 case C |
| AC-4.4 向量无流式 | 既有 `stream_field` 拒绝保持（不动） |
| AC-5.1 chat 矩阵保持 | 不动既有矩阵文件断言 |
| AC-5.2 在途/预算交互保持 | 既有 `embeddingsBounded` 不动；§4.1 等值边界再次实证 input-only |
| AC-5.3 错误码信封不变 | 全部 429 断言 `error.code` + `request_id`/`X-Request-ID`，不新增码 |
| AC-6.1 真实验证边界 | 本项无新增真实厂商验证范围；受控结果仅作受控证据；`upstream_rate_limited` 映射回归不动 |

## 8. 验证计划与交付证据

1. **起步**：`make verify-change`（改动命中 `relay-go-tests` → `go-relay`）；
2. **最终门槛**：全量 `make verify`（format/vet/build + 全部测试组）；
3. 双模式：新函数一律 `InProcess` + `ActualHTTP` 双入口；embeddings 系 ActualHTTP 先 `skipWithoutListener`（本地沙箱受限时由固定 Connector 在宿主执行，缺测如实记录）；
4. implementation.md 按用例记录实际执行证据（METERING/EVIDENCE 日志行沿用既有 `test.Logf` 风格），标注阶段耗时、等待与 PR/合入证据；受控测试单独留证，不充当真实厂商证据；
5. 独立 QA 按实际执行的用例核对聊天、SSE 与向量限流覆盖；若选测扩大到快测，报告列实际命中用例及受限项。

## 9. 非目标（与 requirements §6 一致，设计未引入偏离）

不改限额维度/窗口/等值语义/错误码清单；不改 schema；不动在途上限与金额预留的验收主体；不承诺向量流式；不新增管理端面；不合并、不部署。

## 10. 交研发实现清单

1. `embeddings_test.go`：`vectorUpstream` 增 mode 9/10 → 新增 `vectorReject`/`vectorContend`/`embedContext` → 按序实现 §4.1–§4.6 五组函数 → `embeddingsLimitsMixed` 三处扩展；
2. `metering_regression_test.go`：文件尾新增 §4.7 月窗函数（既有函数零改动）；
3. 跑 `make verify-change` → 修复（如有）→ 全量 `make verify` → implementation.md 留证（含 §6 各风险点的实际处理）。
