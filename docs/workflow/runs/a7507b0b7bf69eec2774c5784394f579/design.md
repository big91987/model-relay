# Issue #189 设计方案：定位 Embeddings 空输入字段与 RPM 重试时点

- Run：`a7507b0b7bf69eec2774c5784394f579`；节点 design；执行 4；日期 2026-12-05
- 需求：同目录 `requirements.md`（执行 3，状态 Ready for Design）。AC-1～AC-5 与 R1～R7 原样引用，本文不重写验收标准，只给出落点、契约、失败处理和证据映射。
- 基线：任务分支 head `1a7dce999829f6f65160acab1fd07d1e927a753e`；复评基线 `0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853`。以下代码事实已在当前工作树核对。
- 结论：**Ready for Development**。这是既有 Embeddings 校验与 `admit` 限额路径上的两处可忽略增量字段，不改状态码、错误码、`error.type`、`request_id`/`X-Request-ID`、权限、计费、限额结构或共享速率口径；无数据库 schema 变更；无前端改动。
- 证据边界：本节点未运行 `make verify-change`、未启动服务、未发起任何上游调用，不声明 AC 通过。受控测试上游已存在于仓库夹具中，本修复不依赖真实供应商。

## 1. 设计结论

1. **D-1 错误信封只做可忽略增量。** 保持 `{"error":{"message","type":"relay_error","code"},"request_id":...}` 的既有键、类型和语义。新增键只出现在两条路径：Embeddings 本地 `input` 拒绝的 `error.param="input"`；tenant/key 两级 RPM 429 的 `Retry-After` 头与 `error.retry_after_seconds`。其他响应字节语义不变（JSON 对象键序不构成契约）。
2. **D-2 `param` 由 Embeddings 校验器返回，不下沉到共享错误码。** 不新增错误码、不改 `error.message` 措辞。`input` 缺失、`null`、空字符串、空数组、非字符串元素、token 数组形状统一返回 `invalid_request` + `param="input"`；`model`、白名单外字段、坏 JSON、`dimensions`/`encoding_format`/`user` 非法维持原错误且**不带** `param`（其他字段的 `param` 属后续范围）。
3. **D-3 等待秒数只承诺 RPM。** 仅 `tenant_rpm_exceeded` / `key_rpm_exceeded` 的 429 携带等待信息；calls、TPM、concurrency、budget 保持现有 429 信封。上游返回 429 时走既有“临时失败→换候选→耗尽”映射（客户端通常看到既有 502 `upstream_attempts_exhausted`，单次尝试的内部码仍是 `upstream_rate_limited`），本期不改变该路径，也不附加等待字段。作用域是 token 生成入口 `/v1/chat/completions` 与 `/v1/embeddings`（含共用生命周期的控制台 playground chat 入口）；语音能力的 RPM 拒绝共用 `admitReservation` 但不在本期 AC 内，保持响应结构不变。
4. **D-4 用实际时钟折算，窗口边界用有效时钟。** 窗口结束取受理判定实际使用的有效时间 `accepted` 的下一整分钟；剩余时长用服务器实际时钟（`store.wallTime()`）计算并向上取整，最小 1 秒。这样回拨保护使有效时钟领先实际时钟时，等待只会变长，客户端按秒等待不会提前。
5. **D-5 注入点在受理分支，不污染共享 helper。** `failure` 保持原实现语义，新增内部 `failureFields` 与两个轻量包装；`Retry-After` 只在 `admitWith` 返回 RPM 拒绝后由生成入口设置。`admitReservation` 的判定与签名不变，避免影响语音路径。
6. **D-6 回归放回既有组。** 新增断言进入 `internal/relay` 既有测试组（`go-relay`）与真实 HTTP 变体；不改 `tests/change-rules.json`、不新增模块。浏览器控制台旅程因 `internal/relay/*.go` 改动被选测，本改动无 UI，旅程应保持通过。

## 2. 改动位置

| 文件 | 本次责任与预期修改 |
|---|---|
| `internal/relay/protocol.go` | `endpointContract.validateRequestBody` 增加第 5 个返回值 `param`；Chat 用薄适配函数继续调用不变的 `validateRequest`；`validateEmbeddingsRequest` 返回 `"input"` 于所有由 `input` 引起的本地拒绝。 |
| `internal/relay/server.go` | `failure` 委托给 `failureFields(writer,status,code,id,extra map[string]any)`；新增 `paramFailure` 与 `retryFailure`（后者设置 `Retry-After` 头）。基础 JSON 不变。 |
| `internal/relay/proxy.go` | 两处 `validateRequestBody` 调用适配 5 返回值；校验拒绝在 `param` 非空时走 `rejectWith(..., fields)`；`admitWith` 返回的 RPM 等待秒数非零时设置头并写入 `error.retry_after_seconds`。 |
| `internal/relay/accounting.go` | `admitWith`/`admit` 增加第 4 个返回值 `retryAfter int`；新增 `rpmRetryAfter(accepted, wall time.Time) int`；只在两个 RPM 码上计算。`admitReservation`、`admitCharacterReservation` 与所有限额规则不变。 |
| `internal/relay/*_test.go` | 扩展既有拒绝矩阵与真实 HTTP 夹具；新增等待契约、回拨不提前、Key 隔离与 SDK 兼容断言。见 §6。 |
| `README.md` | 收窄 429 说明，修正 Embeddings 入口的过时陈述，公开 `param` 与 RPM 等待契约。见 §8。 |

不改动：`internal/relay/protocol.go` 的白名单与合法输入集合、`accounting.go` 的 checks 顺序与计量、`routed_proxy.go` 的上游 429 映射、数据库与 migration、`web/`、`architecture.json`、`tests/change-rules.json`。

## 3. 关键行为

### 3.1 Embeddings `error.param`

`validateEmbeddingsRequest` 保持现有判定顺序与合法输入集合，只在返回中补充字段定位：

| 请求情形（`model` 合法） | HTTP | `error.code` | `error.param` |
|---|---|---|---|
| 缺 `input` | 400 | `invalid_request` | `input` |
| `input: null` | 400 | `invalid_request` | `input` |
| `input: ""` | 400 | `invalid_request` | `input` |
| `input: []` | 400 | `invalid_request` | `input` |
| 数组含非字符串元素（含嵌套 token 数组 `[[1,2]]`） | 400 | `invalid_request` | `input` |
| 非字符串/数组的 `input`（数字、对象） | 400 | `invalid_request` | `input` |
| `dimensions`/`encoding_format`/`user` 非法 | 400 | `invalid_request` | 不出现 |
| 白名单外字段 | 400 | `unsupported_field` | 不出现 |
| 坏 JSON、缺/非法 `model` | 400 | `invalid_request` | 不出现 |

合法单条字符串与非空字符串数组保持 200、上游透传、`data[i].index==i`、用量与计费口径不变；拒绝仍发生在受理前，零上游派发、零 RPM/TPM/费用，保留 `rejected` 记录。`error.message` 措辞不改变。

### 3.2 RPM 429 的 `Retry-After` 与 `retry_after_seconds`

在 `admitWith` 中，受理判定使用 `now = admissionClock(transaction, store.now())`，`usageFor` 的分钟键就是 `now.Format("2006-01-02T15:04")`。因此：

```text
windowEnd = now.Truncate(time.Minute).Add(time.Minute)      // 有效时钟的窗口结束
wall      = store.wallTime()                                 // 服务器实际时钟
if wall < windowEnd:
    seconds = ceil((windowEnd - wall) / 1s)
else:
    seconds = 1
seconds = max(seconds, 1)
```

- 正常情况 `now == wall`：窗口剩余 1～60 秒，例如 `:00` 得 60、`:59` 得 1。
- 回拨保护使有效时钟领先实际时钟时（如有效 `08:00:30`、实际 `07:59:30`）：`windowEnd=08:01:00`，等待 90 秒；等到实际时钟到 `08:01:00` 时有效时钟才进入新分钟。**若误用有效时钟做减法会得到 ≤60 秒，客户端会在旧窗口内重试而提前。**
- 不设上限：主机时钟大幅回拨时等待会相应变长，属正确行为，文档写明。窗口结束后仍可能被其他维度拒绝，不承诺“必定成功”。
- 仅两个 RPM 码产生等待信息；其他 429 保持原信封且不设置 `Retry-After`。头与体为同一整数秒；响应头在写响应前设置，体字段类型为 JSON number。

### 3.3 判定与响应顺序

1. 校验阶段拒绝（含 `input`）：写 `rejected` 记录 → 400 + 可选 `error.param`。
2. 受理阶段 RPM 拒绝：`admitReservation` 返回码 → `finish("rejected", code)` → 设置 `Retry-After` → 429 + `error.retry_after_seconds`。拒绝不写 admission 行，不派发，不增加 RPM/TPM/费用。
3. 其他受理拒绝：与现在完全一致。
4. 请求成功后：不出现 `param`/等待字段；用量、聊天/向量共享的 tenant/key 分钟账户不变。

## 4. 失败与边界处理

- **存储失败**：`advanceClock`/受理事务/记录写入失败完全沿用现有处理（degraded；`reject` 路径返回 `storage_unavailable` 503；受理拒绝分支维持既有响应行为）。本设计不改变这些分支，也不新增额外重试或持久化。
- **窗口恰好结束**：`wall >= windowEnd` 时返回 1 秒；该场景在 `advanceClock` 后通常不可达，作为防御性下限。
- **取整边界**：始终向上取整；`wall = windowEnd - 1ns` 得 1 秒，客户端等待 1 秒后落入新窗口，不会提前。
- **并发**：等待秒数在受理拒绝时用当时的有效接收时间与实际时钟计算；并发请求各自结算，不共享可写状态，不加锁、不排队、不自动重试。
- **误加字段防护**：只有 `admitWith` 的两个 RPM 码返回非零 `retryAfter`；calls/TPM/concurrency/budget 分支返回 0。上游 429 不经过该分支，既有重试/耗尽映射与响应结构不变。
- **不改数据库**：不持久化等待秒数，不新增列；回执以 HTTP 响应与既有 `rejected` 记录为准。

## 5. 验收条件（原文）

| 编号 | 场景与操作 | 可观察结果 | 证据 |
|---|---|---|---|
| **AC-1 Embeddings 空输入定位 `input`** | 经正式服务入口 `POST /v1/embeddings`（真实 HTTP）依次提交：缺 `input`、`input:null`、`input:""`、`input:[]`、数组含非字符串元素、token 数组；每次使用已授权 Key 与合法 `model` | 每次均为 HTTP 400；`error.code=invalid_request`、`error.type=relay_error`、`error.param="input"`；`request_id` 与 `X-Request-ID` 一致；留 `rejected` 记录且上游派发计数零增量；RPM/TPM/费用不变 | 真实 HTTP 拒绝矩阵日志与响应体；rejected 记录/attempts；受控上游派发计数；脱敏回执 |
| **AC-2 合法调用继续成功** | 同一已授权 Key 提交合法单条字符串与非空字符串数组（含 ≥2 条）向量请求；另发一条合法聊天请求 | 向量请求 200，`data` 条数与输入一致且 `data[i].index==i`，响应体保持上游透传；聊天仍 200；上述响应不含新增的 `param`/等待字段；用量与计费口径与基线一致 | 真实 HTTP 成功响应；请求记录与用量；既有 embeddings/chat 回归 |
| **AC-3 RPM 429 给出可计算等待并在恢复后成功** | 对 `/v1/embeddings` 与 `/v1/chat/completions` 各覆盖 tenant 与 key 两级 RPM：设 RPM=1，填满一分钟窗口后发起下一请求；记录响应时刻与受控时钟；随后按响应给出的秒数推进受控时钟并重试 | 超限请求为 429，错误码为对应的 `*_rpm_exceeded`；`Retry-After` 为 ≥1 的整数秒，`error.retry_after_seconds` 与响应头相等，且等于“有效窗口结束−服务器实际时钟”向上取整；拒绝不派发、不增加 RPM/TPM/费用；推进该秒数后同一请求成功，新分钟 RPM 从新窗口计数，月 calls 与已结算费用保留 | 真实 HTTP 429 响应头/体；受控时钟推进前后用量快照；rejected/attempts 记录；两个入口、两个 scope 的日志 |
| **AC-4 回拨保护下不提前且 Key 隔离** | 构造有效时钟领先实际时钟的回拨场景：填满 RPM 后把实际时钟回拨，取得 429 的等待秒数；分别在实际等待“秒数−1”和“等于秒数”时重试。另在同一租户准备第二把 Key（Key 级额度充足、租户 RPM 仍有余量），在第一把 Key 被拒时调用 | “秒数−1”时仍为 429（不提前）；“等于秒数”时窗口已推进并成功；第一把 Key 的拒绝不改变其已用 RPM；第二把 Key 在拒绝期间成功，且只增加自己的用量；共享聊天/向量窗口口径不变 | 回拨场景的时钟/响应时间线；两把 Key 的用量快照；真实 HTTP 日志；脱敏回执 |
| **AC-5 错误映射、SDK 兼容与固定回归** | 运行项目 `make verify-change`；对代表性既有错误（401/403/404/400 `unsupported_field`/413/非 RPM 的 429/502/503）核对状态与错误码；用仅含既有键的客户端结构解析本期 400/429 响应；检查管理台错误码映射与文档 | 所有既有状态码与 `error.code` 不变，`error.type=relay_error`，`request_id`/`X-Request-ID` 保持；非 RPM 429 不带等待字段；旧式解析不因新增键失败；错误码词典覆盖检查通过且无新增必需条目；README 的 429 说明与 R3 一致；`make verify-change` 退出 0，实际执行真实 HTTP 集成且无跳过或弱化断言；既有 embeddings 拒绝/窗口恢复/混合计量与聊天回归全部通过 | `make verify-change` 回执与日志；错误矩阵；SDK 兼容解析断言；错误码覆盖输出；文档 diff；独立 QA 复核同一候选 |

## 6. 测试落点与 AC 映射（用例编写与执行交研发）

以下均为既有 `internal/relay` 测试组内的增量断言；实际 HTTP 用例沿用 `skipWithoutListener`，沙箱只运行进程内变体，固定 Connector 在主机运行真实监听变体。

| AC | 测试位置 | 最小断言 |
|---|---|---|
| AC-1 | `embeddings_test.go` 的 `embeddingsRejects`（`TestEmbeddingsRejectsInProcess` / `...ActualHTTP`） | 响应信封增加 `Param`；上表六个输入用例断言 `param=="input"`，其他拒绝断言 `param==""`；保持 400、`invalid_request`、ID 一致、零派发、`rejectEvidence`、用量不变。 |
| AC-2 | 既有合法单条/批量向量成功用例 | 新增反断言：200 响应体不含 `param` 与 `retry_after_seconds`；既有 `data` 条数/顺序与聊天成功用例继续通过。 |
| AC-3 | `metering_regression_test.go` 的 `meteringReject`（聊天 tenant/key）与 `embeddings_test.go` 的 `vectorReject`（向量 tenant/key），加一个边界表测试 | 头存在、为 ≥1 整数、与体字段相等；体字段等于受控时钟下的上取整值；拒绝零派发、用量不变；到点后同一请求成功且月 calls/费用保留。RPM 检查在 helper 中按错误码分支，calls/TPM/concurrency/budget 断言**没有**头与体字段。 |
| AC-4 | 新增 `rpm_retry_test.go`（同包）回拨用例 | 原地填满后回拨实际时钟取得 90 秒级等待；“秒数−1”仍 429，“等于秒数”成功；第二把 Key 在拒绝窗口内成功且两把 Key/租户用量快照符合预期；聊天与向量共享窗口口径不变。 |
| AC-5 | 全包既有回归 + `tests/errorcodes` + 新增断言 | 既有 401/403/404/413/`unsupported_field`/502/503 与错误码不变；用只含 `message/type/code/request_id` 的旧式结构解析本期 400/429 成功；本地非 RPM 429（calls/TPM/concurrency/budget）无等待字段；受控上游返回 429 时保持既有重试与 `upstream_attempts_exhausted` 502 映射，最终响应无 `Retry-After`/`retry_after_seconds`（当前仓库无该客户端出口用例）；`go run ./tests/errorcodes` 通过；README diff 与契约一致；`make verify-change` 退出 0。 |

测试夹具注意事项（设计引入的风险）：

- RPM 用例设置限额时保留 tenant 的 TPM 或 Budget，让请求继续走既有的有界受理分支（既有 embeddings/metering 用例同样如此），不要只设 RPM 而清空其余限额；默认受控聊天夹具还要求有界请求带 `max_tokens=100`。
- 现有 `gateway`/`generate` 只返回状态与 ID，看不到响应头。需在测试内抽出 header-aware 版本（返回 `http.Header`、body、ID），原 helper 保留为包装，避免大范围改调用点。真实 HTTP 与进程内两种模式都必须读到同一个头。
- 时钟统一用 `fixture.clock`（`Config.Clock`），窗口边界用 `...Truncate(time.Minute)` 计算；用例先把时间设到月中（如 `2026-10-15 08:00 UTC`），避免分钟推进跨月改变 `period`；回拨用例先正向填满窗口，再用 `clock.Store` 回退实际时钟，不能直接改数据库。
- 第二把 Key 用同一管理端点创建并授予 `governed`、`vector`；其 Key 级限额留空，tenant 限额充足。
- `admitWith`/`admit` 返回值从 3 个增至 4 个，除 `proxy.go` 外，测试中直接调用 `store.admit` 的 `console_process_test.go` 与 `metering_regression_test.go` 需同步接收新返回值（仅编译适配，不改断言）。
- 等待用例应以 `RPM_RETRY` 前缀记录脱敏证据：实际时钟、有效接收时间、窗口结束、计算秒数、响应头与体字段、请求 ID、派发计数与前后用量；回拨用例额外记录回退量与两个重试时点，供 QA 核对“不提前”。

执行要求：研发在 `implementation.md` 记录 AC→用例→命令/结果的对应；正式归回由固定 `make verify-change` 执行（本改动命中 `core`、`go-relay`、`browser-console-quick`），`go run ./tests/errorcodes` 作为 AC-5 的额外汇总证据；独立 QA 复核同一候选。

## 7. 共享组件、不变式与风险

受影响的共享组件与接口：

- `failure` 被所有网关错误共用 → 只委托到新 helper，基础键/类型/码保持一致；不改变调用点。
- `endpointContract` 同时服务 Chat 与 Embeddings → 仅扩展校验返回值；Chat 的合法集合与错误码不变。
- `admitWith` 同时服务公网 Bearer 与控制台 playground → 两者都会得到相同的 RPM 等待语义（同一 Key 额度，无权限扩张）。
- `admitReservation` 同时服务 token 与语音 → **签名与判定不变**；语音不进入本期等待字段范围。
- 浏览器控制台旅程因选测规则被包含 → 无 UI 变更，应保持通过；管理台已有的中文错误映射不新增条目。

不变式：聊天与向量继续共用 tenant/key 两级自然分钟账户；拒绝不消耗额度；另一 Key 的 Key 级额度不共享；权限、计费、日志、审计、导出与响应透传不变。

设计引入的风险与对策：

| 风险 | 对策 |
|---|---|
| 错误信封改为 `map[string]any` 可能意外改变既有输出 | 基础字段与类型逐项保持；全包既有错误矩阵回归；只在新路径传 `extra`。 |
| 等待秒数误用有效时钟导致回拨场景提前 | `rpmRetryAfter` 明确以 `wallTime()` 做减法；回拨用例固定“秒数−1 仍拒绝”。 |
| 头泄漏到非 RPM 429/上游失败路径 | 只在 `admitWith` 的两个 RPM 码设置；helper 与非 RPM 分支断言无头无字段；上游 429 的重试/耗尽代码不改，回归确认无等待字段。 |
| 校验签名变更波及 Chat 或测试直调 | Chat 用适配器保持 `validateRequest` 四返回值不变；仅两处调用点适配。 |
| 真实 HTTP 下看不到头或夹具变成无界模式 | header-aware 测试 helper + 保留 tenant TPM/Budget；进程内与真实 HTTP 双跑。 |
| 语音 RPM 被误认为本期范围 | 文档与交接明确只承诺 token 生成入口；语音路径不改。 |

## 8. 文档变更（README）

1. **协议入口陈述**：把“仅支持 `GET /v1/models` 和文本/函数工具子集的 `POST /v1/chat/completions`”修正为同时包含 `POST /v1/embeddings` 的准确表述。
2. **并发限额拒绝**：把“也不返回 `Retry-After`”收窄为：并发限额拒绝不返回；仅 tenant/key RPM 超限的 429 返回 `Retry-After` 与同值 `error.retry_after_seconds`（到当前有效分钟窗口结束向上取整、最小 1 秒，实际时钟回拨时可能大于 60 秒）；calls/TPM/concurrency/budget 与上游 429 仍不返回等待字段。
3. **向量 / Embeddings 小节**：替换“没有入口”的过时内容，说明入口存在、接入同一 tenant/key 额度，`input` 本地拒绝返回 400 `invalid_request` + `error.param="input"`，合法单条/批量透传，RPM 429 的等待字段同样适用。
4. 在协议边界处补一句错误信封的增量契约：只新增上述两个可忽略字段，不改变既有状态码/错误码/`request_id`；不新增错误码，管理台中文词典无需变更。

不更新历史 `docs/workflow/design.md`（其为旧任务局部设计，非本期契约来源）；不新增 API 文档目录。

## 9. 架构核对

- `architecture.json` 已存在并与项目一致：`internal/relay/*.go` 仍归属单一 `relay` 模块，`web/**` 分层不变。
- 本次改动只在 `internal/relay` 内新增函数/返回值，不新增跨模块 import、不改变模块边界或数据归属，因此**不更新 `architecture.json`**。计划改动不触及 `cmd/**`、`web/**` 或新包，架构检查预期无新发现；正式门禁仍由流水线的架构评审复核。
- 无新增公共 API 版本、进程、存储引擎或第三方依赖。

## 10. 交接与未决

- 状态：**Ready for Development**。实现范围见 §2，契约见 §3，失败处理见 §4，证据映射见 §6，文档见 §8。
- 无阻塞性产品边界问题。`input` 之外字段的 `param`、calls 月窗的等待信息、语音入口的 RPM 等待字段均为后续独立范围。
- 研发完成后必须报告真实的 `make verify-change` 退出码与实际执行的测试组；若沙箱不能监听，保留进程内结果并说明真实 HTTP 变体由固定主机 Connector 执行，不能把跳过当通过。独立 QA 以同一候选的固定回执、响应头/体与代码一致性为准。
