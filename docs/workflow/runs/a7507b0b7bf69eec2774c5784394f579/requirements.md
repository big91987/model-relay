# 需求与验收标准：明确 Embeddings 空输入字段与 RPM 重试时点（Issue #189）

- Run：`a7507b0b7bf69eec2774c5784394f579`；节点 requirements；执行 19（人工回退后重入，保留原需求基线）；日期 2026-12-05
- 来源：[Issue #189](https://github.com/big91987/model-relay/issues/189)；关联 #144（Embeddings 入口）、#146（聊天与向量 Key 速率限制）
- 基线：任务材料复评基线 `0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853`；任务分支 head `cdb4442e19f72e6482f5f3852e60e2ca6edca74f`；prepare 回执整合基线 `f1b4105b6cadadb0f68eb8758dd300a6d46fb79c`（已含 #186 分层预算隔离与 #194/#195/#196/#198）
- 结论：**Ready for Design**。AC-1～AC-5 与 R1～R7 保持不变；本次重入只增加整合基线带来的共存约束（AC-6/R8）：在 f1b4105 的分层预算隔离之上重放 RPM 等待字段，并解决 `internal/relay/accounting.go` 与 `README.md` 两处合并冲突，不重开 Embeddings/RPM 的产品范围。本节点不实现、不运行回归、不声明任何 AC 通过。

## 0. 本次重入的范围变化（相对执行 3）

- 上游已将 #186「隔离同租户不同 Key 的待核实费用和硬预算」合入主线：`admitWith` 的待核实费用阻塞由租户级整体判定改为按 `feeBudgetScope`（共享租户硬预算优先，否则该 Key 自身硬预算）返回 `tenant_*` / `key_*_historical_usage_pending`、`..._unbounded_usage_pending` 503。
- 任务分支的 RPM 等待实现（`admitWith` 第 4 返回值、`rpmRetryAfter`、`Retry-After`/`error.retry_after_seconds`）与上述改动在 `internal/relay/accounting.go` 同一函数区域冲突；README 并发限额段落与 #195 的上游冷却 `Retry-After` 说明冲突。
- 本次要求：保留 #186 的分层预算隔离语义与任务分支的协议/RPM/Embeddings 行为，二者共存；原 AC-1～AC-5 不因整合放宽，新增 AC-6 固定预算隔离不被回退。

## 1. 目标与用户结果

应用调用方通过 `POST /v1/embeddings` 提交空或类型不合法的 `input` 时，除收到与现在相同的 400 外，还能从机器可读的错误信息直接知道要改的是 `input` 字段，而不是只能看到通用 `invalid_request`；合法单条或批量向量调用继续成功。

同一租户/API Key 的 RPM 达到上限时，调用方仍收到 429，并同时得到按服务器实际时钟校准的等待秒数；按该秒数等待后重试不会早于窗口恢复，恢复后请求成功。等待信息不改变对话与向量共享同一 Key/租户速率账户的口径，不改变权限、计费、限额判断或其他 429 的既有语义。

## 2. 基线与差距（基线代码事实）

行号以任务分支 head `cdb4442` 为准；整合 `f1b4105` 后行号会整体位移，以函数名为准，设计/研发不得以行号作为契约。

| 项 | 当前事实 | 对本期的含义 |
|---|---|---|
| Embeddings 输入校验 | `validateEmbeddingsRequest` 对缺失、`null`、空字符串、空数组及元素类型不合法的 `input` 统一返回 `invalid_request`（`internal/relay/protocol.go:414-465`，输入分支 `:429-449`）；校验在受理前完成 | 错误原因可判定，但返回值没有字段定位信息 |
| 错误信封 | 所有网关错误经 `failure` 返回 `{"error":{"message":"Request could not be completed: <code>","type":"relay_error","code":<code>},"request_id":...}`（`internal/relay/server.go:133-135`）；`reject` 记录 `rejected` 状态与零上游派发（`internal/relay/proxy.go:180-235`） | 新增字段必须保持 `type`、`code`、`request_id` 与 `X-Request-ID` 语义不变 |
| 限额拒绝码 | `admitReservation` 在 tenant/key 两级依次检查 calls、RPM、TPM、concurrency、budget；RPM 超限返回 `tenant_rpm_exceeded` / `key_rpm_exceeded` 与 429（`internal/relay/accounting.go:199-225`，调用点 `:435-444`） | RPM 有确定的自然分钟窗口，可给出恢复时间；其他 429 维度恢复条件不同，本期不承诺等待秒数 |
| 分层预算隔离（整合基线 #186/a55e513） | `admitWith` 在受理前用 `feeBudgetScope(tenantLimit,keyLimit)` 选出待核实费用真正可能耗尽的唯一预算层（共享租户硬预算优先，否则该 Key 自身硬预算），再由 `pendingFeeBlock` 按层返回 `tenant_historical_usage_pending` / `key_historical_usage_pending` / `tenant_unbounded_usage_pending` / `key_unbounded_usage_pending`（503）；软预算与 TPM 不拥有该阻塞（`f1b4105:internal/relay/accounting.go` 约 `:123-170`、`:392-405`） | 本期合并必须原样保留按层判定与按层错误码；RPM 等待字段只注入 RPM 分支，不得落在这些 503 或 budget 429 上；同租户另一把 Key 的硬预算/待核实阻塞不得被本期的改动扩散 |
| 窗口时钟 | 受理使用 `admissionClock`（`internal/relay/accounting.go:264-273`）；`store.now()` 取受回拨保护的有效时钟（`internal/relay/store.go:32-46`），`advanceClock` 以高水位前推（`internal/relay/console_clock.go:62-103`） | 窗口边界按有效时钟；对客户端承诺的实际等待必须用服务器实际时钟（wall clock）折算，否则回拨保护会使客户端过早重试 |
| 现有 429 文档 | README 并发限额一节：并发拒绝不返回 `Retry-After`（释放时间不可承诺）；上游冷却 `503 upstream_cooling` 按 f1b4105 已返回 `Retry-After`；Embeddings 一节已描述入口与共享账户（`README.md:122-135` 及相邻段落） | 合并后的文档必须同时保留三档：并发无等待承诺、上游冷却有既有 `Retry-After`、本期新增 tenant/key RPM 的 `Retry-After`+`error.retry_after_seconds`；不得把 RPM 等待扩大到 calls/TPM/预算/供应商 429 |
| 现有回归 | 向量拒绝矩阵（`internal/relay/embeddings_test.go:405-454`）、分钟窗口恢复（`:798-853`）、聊天/向量混合 RPM 口径（`:665-711`）、错误码词典覆盖（`tests/errorcodes/main.go:84-136`）、#186 的分层预算回归（`metering_regression_test.go` 同租户多 Key 待核实/硬预算） | 本期只增加断言与用例，不弱化既有断言；不新增错误码可避免词典与 SDK 映射变化；AC-6 固定 #186 行为 |
| SDK 兼容 | 错误信封为 JSON 对象，客户端按 `error.code` 等已知键解析；仓库无独立 SDK 包 | 只做可忽略的增量字段，既不新增必需字段也不改状态码/错误码 |

## 3. 范围

### 3.1 本期做

1. 为 Embeddings `input` 引起的本地 400 拒绝补充机器可读字段定位，稳定指向 `input`；缺失、`null`、空字符串、空数组和元素类型不合法均适用。
2. 为 tenant/key 两级 RPM 超限的 429 补充可计算的等待秒数（标准响应头 + 错误体内的同值字段），以服务器实际时钟校准到当前有效分钟窗口结束，确保按秒数等待不会提前。
3. 补充真实 HTTP 与受控时钟回归：空输入定位、合法调用保持、RPM 窗口恢复、回拨保护下的不提前、另一个 Key 不受影响、共享聊天/向量速率口径。
4. 同步收窄 README 中“所有 429 不返回 Retry-After”的表述，明确 RPM 例外与其他 429 的既有边界，同时保留上游冷却的既有 `Retry-After` 说明。
5. 在整合基线 `f1b4105` 上重放上述行为：解决 `internal/relay/accounting.go` 与 `README.md` 两处冲突，保留 #186 的分层预算隔离与按层 503 错误码，不因合并丢弃任一方的既有行为。

### 3.2 非目标

- 不改变 Embeddings 请求/响应契约、合法输入集合、上游转发路径、用量与计费口径。
- 不新增错误码，不改变任何既有状态码、`error.type`、`error.code` 或 `request_id`/`X-Request-ID` 语义；`unsupported_field` 仍用于白名单外字段。
- 不为 calls、TPM、concurrency、budget 或上游返回的 429（`upstream_rate_limited`）增加等待秒数或恢复时点承诺；这些拒绝的恢复条件不是单一自然分钟窗口。
- 不排队、不自动重试、不在服务端持有重试；不调整 tenant/key 限额的结构、优先级或计量。
- 不改变管理台限额/Key 页面、Playground 文案与错误码中文映射；本期不新增展示等待秒数的 UI 承诺。
- 不进行真实供应商联调；本修复是网关本地行为，受控上游足以证明，且受控结果不冒充真实厂商证据。
- 不做数据库 schema 变更；不修改既有记录（不得为通过测试改数据库）。
- 不改变 #186 引入的待核实费用归属规则、`feeBudgetScope` 选择顺序、按层 503 错误码集合，也不把 RPM 等待字段扩散到这些错误或 budget 429。

## 4. 业务规则（本期稳定引用）

- **R1 输入错误保真**：`input` 缺失、`null`、空字符串、空数组、数组含非字符串元素、token 数组形状等本地拒绝仍为 HTTP 400、`error.code=invalid_request`、`error.type=relay_error`，并新增 `error.param="input"`。只由 `input` 引起的拒绝带该字段；`model`、未知字段、坏 JSON 等既有拒绝不因本期改变错误码或状态码。
- **R2 合法调用不变**：合法单条字符串输入与非空字符串数组输入仍返回 200，响应体仍为上游透传并通过既有响应校验；空输入拒绝在受理前发生，不触达上游、不计 RPM/TPM/费用，仍留 `rejected` 记录。
- **R3 RPM 等待契约**：仅当拒绝码为 `tenant_rpm_exceeded` 或 `key_rpm_exceeded` 时，429 响应携带：
  - 标准 `Retry-After` 响应头，值为正整数秒；
  - 错误体内的 `error.retry_after_seconds`，与响应头数值一致。
  两者描述“从响应发出时刻起，到当前有效分钟窗口结束还需等待的整秒数”。其他 429 保持现有信封，不带这两个字段。
- **R4 不提前校准**：等待秒数按服务器实际时钟（wall clock）到有效窗口结束的剩余时长向上取整计算，至少 1 秒；有效时钟因回拨保护领先实际时钟时，等待秒数相应变长，使客户端按其本地时钟等待该秒数后不会落在窗口结束之前。等待秒数只承诺“不会提前”，不承诺窗口一结束就必定成功（其他维度仍可能拒绝）。
- **R5 速率账户不变**：RPM 仍按 tenant 与 key 两级自然分钟窗口计数；聊天（普通与 SSE）与向量共用同一账户。拒绝不消耗 RPM/TPM/费用、不增加上游派发；窗口推进后计数释放。另一个 Key 的 Key 级额度互不共享，租户总额度充足时不受该 Key 拒绝影响。
- **R6 增量兼容**：新增键只出现在本期约定的路径与条件下；既有按已知键解析的客户端无需修改即可继续读取 `error.code`、`error.message`、`error.type` 与 `request_id`。新增键可被忽略，缺失时不代表请求合法。
- **R7 文档与映射同步**：公开错误/限流说明按 R3 收窄；不新增错误码，因此管理台中文词典与错误码覆盖检查不需要新增条目，既有映射行为保持。
- **R8 整合保真**：在 `f1b4105` 上合并后，`admitWith` 仍先执行 #186 的 `feeBudgetScope`/`pendingFeeBlock` 分层待核实判定，并按层返回既有 503 错误码；RPM 等待秒数仍只在 `tenant_rpm_exceeded`/`key_rpm_exceeded` 分支产生。待核实 503 与 `tenant_budget_exceeded`/`key_budget_exceeded` 不带 `error.param`、`Retry-After` 或 `error.retry_after_seconds`。README 合并后保留“并发无等待承诺 / 上游冷却既有 `Retry-After` / RPM 新增等待”三档区分。权限、计费、共享速率口径与数据库行为不因合并改变。

## 5. 验收标准（AC-1～AC-6，本 Run 内稳定编号；AC-1～AC-5 与执行 3 一致，AC-6 为整合基线新增）

| 编号 | 场景与操作 | 可观察结果 | 证据 |
|---|---|---|---|
| **AC-1 Embeddings 空输入定位 `input`** | 经正式服务入口 `POST /v1/embeddings`（真实 HTTP）依次提交：缺 `input`、`input:null`、`input:""`、`input:[]`、数组含非字符串元素、token 数组；每次使用已授权 Key 与合法 `model` | 每次均为 HTTP 400；`error.code=invalid_request`、`error.type=relay_error`、`error.param="input"`；`request_id` 与 `X-Request-ID` 一致；留 `rejected` 记录且上游派发计数零增量；RPM/TPM/费用不变 | 真实 HTTP 拒绝矩阵日志与响应体；rejected 记录/attempts；受控上游派发计数；脱敏回执 |
| **AC-2 合法调用继续成功** | 同一已授权 Key 提交合法单条字符串与非空字符串数组（含 ≥2 条）向量请求；另发一条合法聊天请求 | 向量请求 200，`data` 条数与输入一致且 `data[i].index==i`，响应体保持上游透传；聊天仍 200；上述响应不含新增的 `param`/等待字段；用量与计费口径与基线一致 | 真实 HTTP 成功响应；请求记录与用量；既有 embeddings/chat 回归 |
| **AC-3 RPM 429 给出可计算等待并在恢复后成功** | 对 `/v1/embeddings` 与 `/v1/chat/completions` 各覆盖 tenant 与 key 两级 RPM：设 RPM=1，填满一分钟窗口后发起下一请求；记录响应时刻与受控时钟；随后按响应给出的秒数推进受控时钟并重试 | 超限请求为 429，错误码为对应的 `*_rpm_exceeded`；`Retry-After` 为 ≥1 的整数秒，`error.retry_after_seconds` 与响应头相等，且等于“有效窗口结束−服务器实际时钟”向上取整；拒绝不派发、不增加 RPM/TPM/费用；推进该秒数后同一请求成功，新分钟 RPM 从新窗口计数，月 calls 与已结算费用保留 | 真实 HTTP 429 响应头/体；受控时钟推进前后用量快照；rejected/attempts 记录；两个入口、两个 scope 的日志 |
| **AC-4 回拨保护下不提前且 Key 隔离** | 构造有效时钟领先实际时钟的回拨场景：填满 RPM 后把实际时钟回拨，取得 429 的等待秒数；分别在实际等待“秒数−1”和“等于秒数”时重试。另在同一租户准备第二把 Key（Key 级额度充足、租户 RPM 仍有余量），在第一把 Key 被拒时调用 | “秒数−1”时仍为 429（不提前）；“等于秒数”时窗口已推进并成功；第一把 Key 的拒绝不改变其已用 RPM；第二把 Key 在拒绝期间成功，且只增加自己的用量；共享聊天/向量窗口口径不变 | 回拨场景的时钟/响应时间线；两把 Key 的用量快照；真实 HTTP 日志；脱敏回执 |
| **AC-5 错误映射、SDK 兼容与固定回归** | 运行项目 `make verify-change`；对代表性既有错误（401/403/404/400 `unsupported_field`/413/非 RPM 的 429/502/503）核对状态与错误码；用仅含既有键的客户端结构解析本期 400/429 响应；检查管理台错误码映射与文档 | 所有既有状态码与 `error.code` 不变，`error.type=relay_error`，`request_id`/`X-Request-ID` 保持；非 RPM 429 不带等待字段；旧式解析不因新增键失败；错误码词典覆盖检查通过且无新增必需条目；README 的 429 说明与 R3/R8 一致；`make verify-change` 退出 0，实际执行真实 HTTP 集成且无跳过或弱化断言；既有 embeddings 拒绝/窗口恢复/混合计量与聊天回归全部通过 | `make verify-change` 回执与日志；错误矩阵；SDK 兼容解析断言；错误码覆盖输出；文档 diff；独立 QA 复核同一候选 |
| **AC-6 分层预算隔离共存（整合 #186 回归）** | 在整合 `f1b4105` 后的候选上，构造同租户两把 Key 与未核实费用：A 有自身硬预算且存在未核实费用，B 自有硬预算充足；另分别构造仅租户共享硬预算受威胁、仅设软预算或 TPM、以及 budget 429 的场景。同时复跑 RPM 超限路径 | 待核实阻塞只落在 `feeBudgetScope` 选中的层：共享租户硬预算优先时返回 `tenant_historical_usage_pending`/`tenant_unbounded_usage_pending` 503，否则落在该 Key 的 `key_*` 503；B 不受 A 的待核实阻塞影响；仅软预算/TPM 不触发待核实阻塞；上述 503 与 `tenant_budget_exceeded`/`key_budget_exceeded` 不带 `error.param`、`Retry-After`、`error.retry_after_seconds`；同一候选上 RPM 429 仍按 AC-3 给出等待字段，聊天与向量共享速率口径不变；`make verify-change` 退出 0，既有 #186 回归用例原样通过，未修改数据库记录 | `make verify-change` 回执与日志；#186 分层预算回归用例输出（含按层错误码与两 Key 快照）；非 RPM 错误无等待字段断言；RPM 等待字段断言；README 合并后 diff；独立 QA 复核同一候选 |

## 6. 已采用的普通决策（按用户委托自动推进，供设计与 QA 引用）

- **D1 错误码不变、增加 `error.param`**：沿用 `invalid_request` 与 400，新增 OpenAI 兼容的 `error.param`，本期值为 `"input"`。理由是既有 SDK 普遍按这组键解析，新增可忽略键比新增错误码对映射与词典影响更小。人类可读 `error.message` 的具体措辞不作为本期契约，客户端以 `error.param` 定位字段；既有错误码中文映射也不因本期改变。
- **D2 等待信息双通道**：同时提供标准 `Retry-After` 头与错误体 `error.retry_after_seconds`（同值整数秒）。只用头会让只能拿到响应体的客户端无法计算；只用体则失去通用 HTTP 语义。
- **D3 只承诺 RPM**：calls、TPM、concurrency、budget 与上游 429 的恢复条件不是单一自然分钟边界，维持现状，不返回等待字段。
- **D4 用实际时钟折算**：窗口边界取有效时钟，等待时长取实际时钟到该边界的差并向上取整、最小 1 秒。这样客户端按本地计时等待不会提前；回拨保护导致等待超过 60 秒属正确行为，需在文档说明。
- **D5 不加 UI 承诺**：管理台继续用既有错误码中文映射；等待秒数是否展示不在本期验收内，客户端能力以 HTTP 响应为准。
- **D6 受控证据**：本修复不依赖真实供应商；受控上游 + 注入时钟足以验证，报告明确标注测试上游。
- **D7 整合策略**：以 `f1b4105` 为整合基线重放任务分支。`internal/relay/accounting.go` 冲突取“#186 分层待核实判定 + 任务分支第 4 返回值与 `rpmRetryAfter`”的合并结果，不删除任一侧规则；`README.md` 冲突同时保留 #195 的上游冷却 `Retry-After` 与本期 RPM 等待例外。整合只处理这两处冲突，不重写原设计、不改产品范围。

## 7. 依赖、风险与开放问题

- **依赖**：#144 的 Embeddings 入口与字段白名单、#146 的 tenant/key 速率语义与窗口恢复回归仍在当前主线；本修复只在其上增加可观察信息，不重设限额结构。
- **风险 R1**：`failure` 是共享信封，改型或广泛加键会波及大量既有测试与客户端；必须把新增键限定在本次两条路径，其余响应保持原结构。
- **风险 R2**：等待秒数若用有效时钟做减法，会在回拨保护场景下提前；AC-4 用“秒数−1 仍拒绝、等于秒数成功”固定该边界。
- **风险 R3**：边界瞬间的秒级取整可能让客户端恰好在窗口结束前后重试；向上取整与最小 1 秒避免提前，窗口结束后仍可能被其他维度拒绝，文档不得承诺“必定成功”。
- **风险 R4**：只测试进程内路径会漏掉真实 HTTP 头与信封差异；AC-1～AC-6 要求真实 HTTP 与固定入口回执。
- **风险 R5（整合）**：机械解决 `accounting.go` 冲突可能整体采用一侧，静默丢失 #186 的按层错误码或本期的等待字段；AC-6 与既有 #186 回归、AC-3 在同一候选上同时验证，独立 QA 需检查冲突处的最终代码而非仅看合并成功。
- **开放问题**：无阻塞性产品边界问题。`input` 之外其他字段是否也提供 `param`、是否给 calls 月份窗口也返回等待信息，均属后续独立范围，本期不承诺、不扩入验收。

## 8. 收口

本基线覆盖 Issue #189 的三条验收：空输入稳定定位 `input` 且仍为 400、合法调用成功（AC-1/AC-2）；RPM 429 可计算等待、不提前、恢复成功、另一 Key 不受影响（AC-3/AC-4）；既有错误映射与 SDK 兼容回归（AC-5）。整合 `f1b4105` 后新增 AC-6，固定 #186 分层预算隔离与本期 RPM/Embeddings 行为共存、互不污染。状态：**Ready for Design**。设计节点需在不改变权限、计费与共享速率口径的前提下，落实 `error.param`、`Retry-After`/`error.retry_after_seconds` 的注入点与实际时钟换算，说明两处冲突的整合方式，并把 AC-1～AC-6 映射到项目既有测试组与真实 HTTP 用例；原设计只需按整合基线补冲突处理与 AC-6 证据映射，不重写已确认的契约。
