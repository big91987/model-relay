# 设计与 G2 交接：拆清网关路由、语音与定价职责，修正控制台状态边界（Issue #201）

- Run：`b0a1e0190945a1f18c2e6b6c6847a6bc`；节点 design；执行 4；日期 2026-12-06
- 输入：`docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/requirements.md`（Ready for Design；F1–F9 与 AC-1–AC-10 编号稳定）
- 基线：`795b71aa2adcef60342a5ca476e3b72680932343`（当前主干，schema 13，已含 #186–#192 及主干后续修复）
- 结论：**Ready for Development**。本节点只冻结目标边界、操作接口、可执行检查与用例落点；未运行任何探针、回归或架构检查，不声明 AC 通过
- 信息边界：当前事实来自工作区静态核对（文件/函数），不是运行复现；F5 的用户可见症状仍需开发/QA 按 §3.5 复现；真实供应商本单 Not Run

## 1. 设计判断与总体方向

本单是**保持外部行为的工程边界整改**。目标状态用一句话概括：

> 每项业务规则、状态和持久化操作只有一个所有者；HTTP/React 只负责解析、呈现与映射；选路与准入规则只消费已取得的事实；控制台只显示服务端给出的可用性与读回结果。

采用最小必要设计，只增加两个真实的模块边界（它们有独立规则与可被检查的方向约束），其余边界用**操作级所有权 + 可失败的静态检查**表达：

1. **新增 Go 包 `internal/routingpolicy`**：路由选路算法与运行时选择状态（健康冷却、权重、延迟 EWMA、探索）的唯一归属；不得依赖数据库、HTTP 或 relay 包。这是原复评 A1.2「路由模块混合策略状态、持久化与会话输运证据」的直接整改，也是 `review_checks.gateway_upstream_separation` 已声明要求的可执行化。
2. **新增前端模块 `web/src/requests/**`**：请求详情与导出的读取能力，带唯一公开入口 `index.ts`；`console-features` 通过公开入口依赖它，反向依赖被检查拒绝。这是 A2.1「缺显式 public 入口」与 F7 的直接整改。
3. **语音与定价不新增包**：它们的规则必须与同一 `*sql.Tx` 上的存储操作紧邻，拆包会引入无独立生命周期的转发层。改为把「事实读取」和「规则判定」分开，并用项目自有的所有权检查（Go AST + 负向夹具）钉死；`architecture.json` 增加对应的 `review_checks` 声明。

不采用的做法（理由）：

- 不把 `internal/relay` 整体拆成 gateway/speech/console/storage 多包：会改变事务、锁与初始化顺序，超出本单「沿现有模块和接口做必要调整」的范围，且难以在单次改动内证明行为不变。
- 不新增 schema/迁移：R6 与 #192 的 schema 13 保持不变；旧库升级用例照跑。
- 不以文件级字符串断言作为唯一规则：Go 侧用 `go/ast` 解析函数与字面量，前端用源码模块图；字符串断言只作为既有测试的补充。

## 2. 目标责任与事实源

| 能力 | 事实源 | 决策/规则所有者 | 持久化操作 | 传输/呈现责任 |
|---|---|---|---|---|
| 网关路由 | `route_candidates`、`upstream`、`models`、`request_attempts`、`request_route_decisions`、`route_selection_evidence` | `internal/routingpolicy.Select`（纯函数）+ 健康/延迟运行时状态 | `recordRouteAttempt`：一个事务写决策、选择证据、尝试行；`finishAttempt` 保持 | `routed_proxy.go` 编排请求生命周期；`console`/导出只读投影 |
| 语音准入 | `models`、`key_controls`、`key_generations`、`tenant_model_grants`、`route_candidates`、`prices` | `speechAdmissionDecision`（纯）+ 既有字符/价格/分类规则 | `readSpeechAdmissionFacts`（准入事务内读取）+ `admitSpeechSynthesis`（同一事务写入） | `speech_api.go` 只解码与映射状态码 |
| 语音日志来源 | `speech_syntheses`、`speech_async_tasks`、`speech_clone_jobs`、`speech_designs` | 各能力自己的投影；共享日志只组合 | 各能力 store 的 enrich 投影 | 共享日志/导出序列化映射 |
| 定价发布 | `prices`、`route_candidates`、`upstream`、`models`、`console_operations` | `publishPrices` 操作：完整性/租户一致性/范围/生效时间/候选对应/幂等 | 同一请求事务内原子写入并提交 | `console_api.go` 只解析输入、调用操作、映射响应 |
| 控制台会话/租户/读回 | 服务端会话与租户列表；shell 内存 | shell 的 scope reducer（唯一权威） | 无（浏览器内存） | 功能页只消费上下文，不维护第二份会话/租户状态 |
| Key 可用性 | `app_keys`、`key_controls`、`key_generations`、`tenants` | `keyAccess.usable` + `keyAvailabilityState`（同一谓词给出状态与理由） | 只读 | Key 页只按服务端 `availability` 显示本地化文案 |
| 来源/延迟显示 | catalog `summary.sources`/`average_duration_ms` | `shared/format.ts` 的单一展示规则 | 无 | 概览与模型页共同调用 |

## 3. 分项设计

### 3.1 F1 / AC-1：路由决策与记录

**目标**：健康、优先级、权重、延迟样本、冷却与配置变化的判断只消费事实；决策/选择证据/尝试行由显式存储操作一次原子写入；选路路径不出现 `*sql.DB`/`*sql.Tx`/`BeginTx`/SQL 字面量。

#### 3.1.1 新包 `internal/routingpolicy`

职责：纯选择算法与运行时选择状态。不得导入 `database/sql`、`net/http`、`model-relay/internal/relay`。

```go
package routingpolicy

type Candidate struct {
    UpstreamID int64
    RemoteModel string
    ExecutionRevision int64
    Enabled bool          // candidate.Enabled
    Present bool          // 当前配置仍包含该候选
    UpstreamEnabled bool  // snapshot 与最新 upstream 均启用
    CredentialConfigured bool
    Priority, Weight int
    Tried bool
    ConfigurationChanged bool // epoch/模型 revision/上游 execution revision 改变
    Cooldown *time.Time       // 该候选当前健康冷却到期时间
    Pool *LatencyPool         // 该候选该来源的延迟池
}

type Input struct {
    Round int
    Now time.Time
    ModelEnabled bool
    ModelRevision int64
    Strategy string
    Stream bool
    Epoch uint64
    Candidates []Candidate
    Runtime *Runtime
}

type Selection struct {
    UpstreamID int64
    RemoteModel string
    ExecutionRevision int64 // upstream execution revision
    CandidateExecution int64
}

type Health struct { // 与现有 routeHealth 字段一致
    Sequence int64
    InvalidatedThrough int64
    Cooldown time.Time
    State string
    Observed time.Time
    CandidateRevision int64
}

type Runtime struct { // 与现有 routeRuntime 字段一致
    Fingerprint string
    Current map[int64]int
    Exploration map[bool]*ExplorationState
}

type Plan struct {
    Decisions []Decision        // JSON 与现有 request_route_decisions / 详情一致
    Observations []Observation  // JSON 与现有 route_selection_evidence 一致
    Selected *Selection         // nil = 无可派出候选
    CoolingUntil *time.Time     // 仅当存在「除冷却外均合格」的候选
}

func Select(input Input) Plan
func (pool *LatencyPool) Describe(now time.Time) (state string, count int, ewma *float64, measured *string, age *float64)
```

约束：

- 判定顺序与现有 `beginAttempt` 完全一致：`disabled_model` → `configuration_changed` → `disabled_upstream` → `disabled_candidate` → `credential_missing` → `cooling` → `already_attempted` → 合格。
- 合格组按 `priority` 最高收集，组内按 `upstream_id` 升序；指纹重置、权重轮转、`chooseLatency` 的「每 5 次有界探索 / 否则最低 EWMA / 否则权重」与现有逐行等价。
- `Decision`、`Observation`、`Health`、`LatencyPool`、`Runtime` 由本包定义；relay 用类型别名保持既有字段访问与 JSON：
  `type RouteDecision = routingpolicy.Decision`、`type SelectionObservation = routingpolicy.Observation`、`type routeHealth = routingpolicy.Health`、`type latencyPool = routingpolicy.LatencyPool`、`type routeRuntime = routingpolicy.Runtime`。
- 运行时状态仍由 `Server` 持有（`server.health`、`server.latency`、`server.routing`），并由 `server.mu` 保护；选择与持久化仍在同一临界区，保持并发顺序与 #192 的热路径形状。
- 延迟度量名与 TTL（`latencyMetric`、`latencyTTL`）随观察规则移入本包，由 `acceptLatency` 与选择共同引用，避免两处定义；`LatencyResult`（持久化证据）仍留在 relay。
- 包内自带失败用例：禁用/冷却/优先级/权重/低延迟/无候选；禁止导入的自我守卫（`go/build` 读取本包导入，出现 `database/sql`、`net/http` 即失败）。

#### 3.1.2 事实装载（留在 relay）

`snapshot(alias)` 保持只读事实装载：模型、候选、上游、`config_revision`、运行时指针。它不做选择、不写库。`beginAttempt` 的职责缩减为：

1. 既有前置校验（时钟、上下文、降级、身份、模型授权）；
2. 读取 `current` 模型与每个候选的最新上游，构造 `routingpolicy.Input`（每项事实都来自现有同一批查询，不新增查询）；
3. 调用 `Select`；
4. 若 `Selected != nil`，分配 `dispatchSequence` 并构造 `Attempt`（字段与现在相同）；
5. `recordRouteAttempt(record.ID, plan, attempt)`；
6. 返回 `(selected, attempt, "", coolingUntil)`；写入失败统一返回 `storage_unavailable`，不派发上游。

#### 3.1.3 存储操作 `recordRouteAttempt`（新文件 `internal/relay/routing_attempt_store.go`）

```go
func (store *Store) recordRouteAttempt(requestID string, plan routingpolicy.Plan, attempt *Attempt) error
```

- 单一事务：插入全部 `request_route_decisions` → 全部 `route_selection_evidence`（JSON 不变）→ 若 `attempt != nil` 插入 `request_attempts`（`state='dispatching'`）→ 提交。
- 沿用 `retryStorageWait("begin_attempt", storageAttempts, ...)` 与 `storageAttemptTimeout`；瞬时等待重试、硬错误立即失败并走 `storageFailureCause("begin_attempt", err)`，与现在一致。
- 失败时不留任何本轮决策/证据/尝试行；`routed_proxy.go` 的 `respond(503, ..., "storage_unavailable")` 不改。
- `finishAttempt` 保留在 Store，可同文件迁移，语义不变（含 schema≥3 的 `finished_at IS NULL AND EXISTS(... state='started')` 守卫）。

#### 3.1.4 AC 对应与定向用例

| 验收条件 | 设计响应 | 用例落点 |
|---|---|---|
| AC-1.1 职责分离 | 选择在 `routingpolicy`，无 DB/HTTP；`beginAttempt` 不出现 `BeginTx`/SQL 字面量 | `internal/routingpolicy/policy_test.go`；`internal/relay/ownership_contract_test.go` 断言 `routing.go`/`routed_proxy.go` 无写事务与决策 SQL |
| AC-1.2 候选/无候选 | 原判定顺序与权重/低延迟算法不变 | 既有 `TestRouting*`、`TestLatency*` 全量通过；新包单测覆盖同优先级、权重、冷却、禁用、无候选 |
| AC-1.3 写入失败原子性 | 单事务；失败不派发 | 新增 `TestRouteDecisionWriteFailureIsAtomic`：在测试库 `request_route_decisions` 上建 `RAISE(ABORT)` 触发器 → 断言 503 `storage_unavailable`、上游 0 次、`request_attempts`/决策/证据 0 行、请求终态可诊断 |
| AC-1.4 并发与 SSE | 选择+写入仍持 `server.mu`；SSE 提交逻辑不动 | 既有 `TestRoutingRealHTTPCommittedStreamNeverReplays`、`TestLatencyRealHTTPConcurrentGenerationAndSequence`、全包 `-race`；新增并发决策轮次隔离用例 |
| AC-1.5 性能不回退 | 无新增查询、无锁粒度变化；同一事务与重试 | 既有 `go-relay`（含 `TestBeginAttemptRetriesWhileWriterIsBusy`）；若实现触及热路径，按 #192 口径补证据 |

### 3.2 F2 / AC-2：语音授权与复刻来源

**目标**：授权链与候选由**同一准入事务上的显式存储操作**提供事实，策略层只判定、不执行 SQL；共享日志通过复刻/设计能力提供的结果组合 `voice_source`，不直接查询能力表。

#### 3.2.1 事实读取与判定拆分（均在 `internal/relay`，不新增包）

`speech_store.go` 新增：

```go
type speechAdmissionFacts struct {
    RoleOK bool
    KeyExists, KeyUsable bool
    ModelFound, ModelEnabled bool
    ModelKind string
    Granted int
    CandidateFound bool
    CandidateUpstreamID int64
    CandidateRemoteModel string
    Err error // 读取失败 → storage_unavailable
}

func readSpeechAdmissionFacts(transaction *sql.Tx, principal Principal, tenantID, keyID, alias string, now time.Time) speechAdmissionFacts
func readSpeechCandidate(transaction *sql.Tx, alias string) (upstreamID int64, remoteModel string, found bool, err error)
```

`speech_policy.go` 改为纯判定（不得导入 `database/sql`）：

```go
func speechAdmissionDecision(facts speechAdmissionFacts) (upstreamID int64, remoteModel, code string, ok bool)
```

判定顺序与错误码保持现状：`not_found` → `unauthorized` → `model_unavailable`/`model_not_speech` → `model_forbidden` → `route_candidate_required`；读取错误 `storage_unavailable`。`admitSpeechSynthesis` 在同一事务内先取事实、再判定、再做本地校验、价格、预留、请求/合成行、费率快照与幂等领取——事务边界与提交点不变。`speechVoiceUpstream` 复用同一事实读取。

`speechCallableModels` 是读操作，移到 `speech_store.go`；既有 `TestSpeechGrantProjectionLivesWithPolicy` 的意图（「不得由 keys 适配器拥有」）保留，断言目标改为语音存储所有者，并在 implementation.md 说明该断言随所有权迁移而更新，不删除、不弱化。

#### 3.2.2 音色来源 seam

- `speech_clone_store.go` 新增 `speechCloneVoiceIDs(transaction *sql.Tx, voiceIDs []string) (map[string]bool, error)`，只查 `speech_clone_jobs`。
- `speech_store.go::enrichSpeechRows` 从自身投影收集 `voice_id`，调用该能力函数，组合出 `voice_source="cloned"`；**不再出现 `speech_clone_jobs`**。
- `speech_design_store.go::enrichSpeechDesignRows` 继续按设计能力自己的投影标记 `designed`，顺序与覆盖语义不变（冲突标识保持 `creation_unknown`）。
- 日志、导出、待核费用口径不变：只改来源标记的取得路径，不改字段集合、金额或状态。

#### 3.2.3 AC 对应与定向用例

| 验收条件 | 用例落点 |
|---|---|
| AC-2.1 授权/候选来源 | `TestSpeechAdmissionFactsAreReadOnTheAdmissionTransaction`（注入读取失败 → `storage_unavailable`，无部分行）；所有权检查断言 `speech_policy.go` 不导入 `database/sql` 且无 SQL 字面量 |
| AC-2.2 拒绝与无部分写入 | 既有 `TestSpeechPermissionDenialMatrix`、`TestSpeechAuthorizationAndPricingGates`；新增停用上游、同优先级、无候选的子用例，断言错误码与行数不变 |
| AC-2.3 正常与音色来源 | 既有 `TestSpeechVoicesCacheAndSynthesisJourney`、`TestSpeechCloneCreateDemoSynthesizeDeleteJourney`、`TestSpeechDesignJourneySelectSynthesizeDelete`；新增 `TestSpeechVoiceSourceComesFromCapabilityProjection`：普通合成无 `voice_source`、复刻合成 `cloned`、复刻创建 `cloned`、设计创建/设计音色合成 `designed`，并核对日志/导出费用字段 |
| AC-2.4 操作类型保持 | 既有 `TestConsoleOperationType*`、`TestSpeechAsyncReconciliationAndRequestLogProjection` 不回退 |
| AC-2.5 并发/事务 | 既有 `TestSpeechAsyncConcurrentDuplicateSubmits`、幂等回放与结算用例；`-race` 全包 |

### 3.3 F3 / AC-3：定价发布

**目标**：报价完整性、租户费率一致性、费率范围、生效时间、与路由候选的对应关系、幂等与原子写入由一个发布操作负责；HTTP 入口只解析与响应。

#### 3.3.1 发布操作（新文件 `internal/relay/pricing_publish.go`）

```go
type pricePublishInput struct {
    Effective string          `json:"effective_at"`
    Prices    []PriceSnapshot `json:"prices"`
}

type pricePublishResult struct {
    Status int
    Body   map[string]any // {"id":..., "currency":"USD", "unit":...} 或 {"id":..., "already_applied":true}
}

// publishPrices 在调用方（consoleAPI）已开启的同一事务上执行全部规则、
// 插入、操作记录与提交；拒绝时返回前不提交，由外层 defer Rollback 收尾。
// 传输只把 Idempotency-Key 与请求路径作为已解析值传入；指纹、既有操作
// 查询与幂等判定都属于发布操作。
func publishPrices(transaction *sql.Tx, principal Principal, requestPath, operationKey string,
    alias string, input pricePublishInput, now time.Time) pricePublishResult
```

规则顺序（必须与现状逐项一致）：

1. `len(prices)==0 || len(prices)>100` → 400 `invalid_prices`
2. `effective_at` 解析失败 → 400 `invalid_effective_at`
3. `operationStart` 失败 → 409 `idempotency_key_required`/`idempotency_conflict`；`prior != ""` → 200 `already_applied`
4. 生效时间早于 `now-1min` → 400 `invalid_effective_at`
5. 候选数 != 报价数 → 400 `all_candidate_prices_required`
6. 模型不存在 → 404 `not_found`
7. 逐报价：重复 → `duplicate_price`；语音行按 `speechPricePublishError`；其他行禁止字符字段、租户费率一致、四个费率范围 → `invalid_prices`/`tenant_rates_must_match`/`invalid_rate`
8. 每个报价对应的 `route_candidates` 不存在 → 400 `route_candidate_required`；读取执行修订并插入 `prices`
9. `operationFinish` + `Commit` 失败 → 503 `storage_unavailable`
10. 成功 → 201 `{id, currency, unit}`

`console_api.go` 的 `manageModelFinance` POST 分支只保留：解码 `pricePublishInput`（解码失败 → `invalid_prices`）、从请求头/路径取出 `Idempotency-Key` 与路径、调用 `publishPrices`、`reply/failure` 映射。默认生效时间的填充、指纹与既有操作查询、幂等判定都在操作内（与现状一致使用 `server.Store.now()`）。`operationStart` 可拆出一个以显式参数接收 operation 与 path、不接收 `*http.Request` 的内部形式复用。GET 价格读取路径不变。

#### 3.3.2 AC 对应与定向用例

| 验收条件 | 用例落点 |
|---|---|
| AC-3.1 发布操作 | `console_api.go` 不得含 `INSERT INTO prices` 与发布错误码字面量；`pricing_publish.go` 必须同时拥有规则与写入（所有权检查） |
| AC-3.2 拒绝矩阵 | 新增 `TestPricePublishRejectionMatrixIsAtomic`：缺报价、重复、租户不一致、无效费率、无效生效时间、无效报价、候选不存在、幂等冲突；每项断言状态码/错误码且 `prices`、`console_operations` 无新增行 |
| AC-3.3 有效发布与幂等 | 既有账单/价格用例 + 新增重复提交返回 `already_applied`，价格历史/账单快照不变 |
| AC-3.4 定向用例 | 新增写失败用例：在测试库给 `prices` 建 `RAISE(ABORT)` 触发器 → 503 且无部分行；用例在「先写一半再校验」的实现上会失败（断言拒绝前零行） |

### 3.4 F4 / AC-4：Key 可用状态与理由

**目标**：Key 列表的可用状态与不可用理由由服务端同一谓词给出；前端不再推导。

#### 3.4.1 后端

`ControlledKey` 新增**只增不改**字段：

```go
Availability string `json:"availability"` // active|rotation_grace|expired|revoked|disabled|no_live_generation|tenant_paused
```

保留既有 `usable`；二者由同一函数产生：

```go
// console_keys.go
func keyAvailabilityState(access keyAccess, generations []map[string]any, tenantActive bool, now time.Time) (usable bool, status string)
```

顺序（与真实调用一致）：`disabled` → `revoked` → `no_live_generation` → 过期（`app_keys`/`key_controls.expires`）→ `tenant_paused` → `rotation_grace`（存在未退役且未来过期的旧代际）→ `active`。`usable` 恒等于 `status ∈ {active, rotation_grace}`。`fillKeyAvailability` 同时写 `Usable` 与 `Availability`，列表与详情共用。

网关侧 `keyAccess.usable`、`generationIdentity`、`authorizeModel` 的判定顺序不变；`tenant_paused` 仍由模型授权阶段返回。因此「列表理由」与「实际调用拒绝码」的对应关系是：`disabled/revoked/expired/no_live_generation → unauthorized（401）`，`tenant_paused → tenant_paused（403）`。

#### 3.4.2 前端

`web/src/shared/format.ts` 删除 `keyStatus` 的本地推导，改为纯展示映射：

```ts
export function keyAvailabilityText(key: any): string // 缺字段 → '未知'；未知枚举 → `未知（value）`
```

`keys.tsx` 的状态列使用该函数，并输出 `data-key-availability={key.availability ?? 'unknown'}` 供浏览器用例断言。未把 `usable` 当作展示依据，避免「未知」被显示成可用。

#### 3.4.3 AC 对应与定向用例

| 验收条件 | 用例落点 |
|---|---|
| AC-4.1 单一来源 | 后端 `TestKeyAvailabilityMatchesGateway`：过期、撤销、停用、租户暂停、轮换过渡/结束逐项断言列表 `availability` 与网关调用结果；前端 `format.test.ts` 断言缺字段=未知、各枚举文案 |
| AC-4.2 场景一致 | 同上，并与既有 `console_playground_test` 的 paused/rotation/revoked/expired `usable` 断言合并 |
| AC-4.3 回归 | `web/tests` 组件用例；`tests/browser/console.mjs` 在 390px 与桌面断言 Keys 行状态（含轮换过渡）与调用结果一致，并保留脱敏截图 |

### 3.5 F5 / AC-5：媒体页写后读回

**处理规则（严格遵守 AC-5.3）**：先复现，再决定修复；未复现不得标「已修」。

#### 3.5.1 复现步骤（在当前候选的真实 Go 服务上）

1. 通过项目固定浏览器入口启动真实 Go 服务（隔离临时目录/端口，受控 HTTP 上游；不发真实供应商请求）。
2. 管理员登录 → 选择租户 → 依次进入「视频任务」「语音合成（即时/流式）」「后台配音」「声音复刻」「音色设计」。
3. 每条入口执行一次写入（提交视频、同步合成、流式合成并停止、后台长文本提交、复刻创建、设计创建），记录写请求与随后读请求的响应序列、页面通知、列表最终行、控制台是否有「读取失败/未完成/旧行残留」；保存 390px 与桌面截图。
4. 额外核对共享编辑器路径：当页存在 `c.edit` 触发的写入时，观察 shell 读回等待是否在 15 秒内结算；若页面不提供共享编辑器入口，记录「该路径在当前页面不可达」。
5. 将请求/状态序列与截图（脱敏）写入 implementation.md；F5 登记为「已复现」或「未复现（待复现）」。

#### 3.5.2 读回契约（作为 F6 集中化的一部分实现，防止重复页面各自结算）

- 上下文中的 `settlePage(success)` 由 shell 按**当前渲染的 revision** 闭包化；`usePageData` 与新增 `usePageReadback` 只调用它，不自己传 revision。旧页面（remount 前）持有的旧闭包携带旧 revision，shell 与 `readback.targetRevision` 比较后丢弃，不会提前解除新读回的 pending。`ConsoleContextValue` 的 `settlePage` 签名不变。
- 新增 `web/src/shared/pageReadback.ts`：

```ts
export function usePageReadback(loading: boolean, error?: Error | null): void
```

  页面在首次主数据读取完成后调用 `console.settlePage(!error)`；只在 `loading` 由 true 变为 false（或直接以错误结束）时结算一次。
- `usePageData` 内部复用同一结算函数；`VideosPage`、`SpeechPage`、`PlaygroundPage` 增加 `usePageReadback`，用其主数据聚合加载态（视频：任务列表 + 目录；语音：目录 + Key；调用测试：目录 + Key）。
- 若复现显示媒体页本地读回失败/未完成：保留页面自己的重试入口（视频/异步列表 `AsyncBody.retry`、复刻/设计 `load`/`reload`），不引入自动重复提交；轮询节拍不变（视频/异步 10s，复刻/设计 2s）。
- 若未复现：只落地上述契约与回归（属于 F6 的读回权威集中），F5 仍记「待复现」，并保留复现证据。

#### 3.5.3 AC 对应与定向用例

| 验收条件 | 用例落点 |
|---|---|
| AC-5.1 复现 | implementation.md 中保留步骤、请求序列、视口与截图路径；QA 独立复核 |
| AC-5.2 修复后行为（若复现） | `web/tests/page-readback.test.tsx`：模拟媒体页读回成功/失败/超时；写入后最终展示新行；不出现重复提交 |
| AC-5.3 未复现 | 不标「已修」；保留「不可达/未出现」证据与无异常截图 |
| AC-5.4 回归 | `videos.test.tsx`、`speech-async.test.tsx`、`speech.test.tsx`、`speech-clone.test.tsx`、`speech-design.test.tsx`；真实旅程提交/刷新/轮询/下载 |

### 3.6 F6 / AC-6：会话、租户与迟到响应

**目标**：登录、退出、会话过期、切租户、页面导航与读回的权威状态集中在 shell 一处；功能页不维护第二份会话/租户状态。

#### 3.6.1 shell scope reducer（新文件 `web/src/app/scope.ts`）

```ts
export interface ScopeState {
  boot: 'loading' | 'signedOut' | 'signedIn';
  session: SessionState | null;
  tenants: Tenant[];
  tenant: string;
  page: Page;
  filters: Record<string, string>;
  pageNumber: number;
  revision: number;
  readback: { token: number; targetRevision: number; pending: boolean; error: Error | null };
}
export type ScopeAction = /* signIn | signOut | tenantsSynced | tenantSelected | routeChanged | reload | readbackBegin | readbackSettle | readbackFail | filtersSet | pageNumberSet */;
export function scopeReducer(state: ScopeState, action: ScopeAction): ScopeState;
```

- 所有会改变租户/会话/页面的路径（header 选择、hashchange、`syncTenants` 回落、退出、会话时钟、登录成功）统一 dispatch；`scopeReducer` 是唯一转场定义。
- 切换租户、退出、登录建立新会话：递增 revision、清空 filters/pageNumber、关闭覆盖层、使在途请求失效（继续由 `ApiClient.bumpEpoch` + `AbortController` 承担）。
- `App.tsx` 的注册项/编辑器/详情/通知/邀请/版本等**界面覆盖状态**保留为组件状态；只有 scope 字段进入 reducer。
- 回调（导航、读回、同步租户、API scope）继续使用只读 `ref` 镜像读取最新 scope；reducer 是唯一写入入口，ref 在每次转场后同步，避免闭包旧值造成第二套状态。
- 功能页只能通过上下文读取 `tenant/user/page`；页内 `epoch`/`polling` 只允许作为页面局部排序，不得保存第二份 tenant/session。

#### 3.6.2 迟到响应

- 继续使用 `ApiClient` 的 epoch + 当前用户快照 + AbortController；读回结算经 shell 的 revision 闭包，旧页面的迟到结算不会命中新读回。
- 新增 reducer 用例：`tenantSelected` 后旧 revision 的 `readbackSettle` 不生效；`signOut` 后任何 settle 不生效。
- 保留既有 `api.test.ts`（epoch 变化的迟到响应、流响应丢弃）与 `dialogs.test.tsx`（重复提交）不动。

#### 3.6.3 AC 对应与定向用例

| 验收条件 | 用例落点 |
|---|---|
| AC-6.1 单一状态所有者 | `web/tests/app-scope.test.ts`（纯 reducer 转场）；`web/tests/architecture.test.ts` 断言 features 不保存会话/租户（见 §3.9） |
| AC-6.2 重复提交 | 既有 `dialogs.test.tsx` 不弱化；新增登录/邀请表单在途禁用断言（若尚未覆盖） |
| AC-6.3 跨租户旧响应 | 既有 `api.test.ts` + 新 reducer 用例；`app-harness` 集成用例：切租户后旧读回不结束新读回 |
| AC-6.4 回归 | `login.test.tsx`、`app-harness`、真实旅程 390px/桌面登录→切租户→退出 |

### 3.7 F7 / AC-7：页面职责（请求详情与导出）

**目标**：请求详情与导出从共享编辑器移出，归入显式的请求读取能力；共享编辑器只保留跨页复用的编辑动作。

#### 3.7.1 新前端模块 `web/src/requests/**`

- `web/src/requests/detail.tsx`：`requestDetail`、`RequestSummary`（含语音试听/下载、核对动作）。
- `web/src/requests/export.ts`：`exportData`（CSV 导出、空结果提示）。
- `web/src/requests/index.ts`：唯一公开入口，re-export 上述两个函数。
- `web/src/features/editors.tsx`：删除 `requestDetail`、`RequestSummary`、`exportData` 及其失去依赖的 import；保留 `editorAction`、`modelEditor`、`keyEditor`、`priceEditor`、`grantEditor`、`boundEditor`、`limitsEditor`、`serviceEditor`、`speechAsyncEditor`/`speechCloneEditor`/`speechDesignEditor`。
- 调用方改为从 `../requests` 导入：`records.tsx`（详情+导出）、`usage.tsx`（导出）、`playground.tsx`（详情）、`billing.tsx`（导出）。权限、脱敏、错误处理、空结果文案原样保留。

边界由 `architecture.json` 的 `console-request-read` 模块 + 公开入口强制：`console-features` 可依赖它；它只能依赖 `console-shared`，不能依赖 `console-features`/`console-shell`。

#### 3.7.2 AC 对应与定向用例

| 验收条件 | 用例落点 |
|---|---|
| AC-7.1 职责迁移 | `web/tests/architecture.test.ts` 负向夹具；`archcheck` 模块/公开入口规则 |
| AC-7.2 行为复验 | 既有 `records-export.test.tsx`、`billing-routes.test.tsx`、`records-navigation.test.tsx`、`speech*.test.tsx`；真实旅程导出、音频/视频下载与试听 |
| AC-7.3 回归 | `tsc --noEmit`、`vitest`、`browser-console-quick`；无循环依赖由 archcheck 保证 |

### 3.8 F8 / AC-8：来源与延迟显示复用

`web/src/shared/format.ts` 增加两个唯一展示规则：

```ts
export function modelSourcesText(model: any): string
// provider → 供应商API；self_hosted → 已有自托管；unspecified/缺省 → 待确认；未知 token → 未知（token）；无候选 → 无候选服务
export function modelLatencyText(summary: any): string
// null/缺失 → 未测（当前范围无已结束调用）；数值 → `${round} ms（当前范围已结束调用均值）`
```

`overview.tsx` 与 `models.tsx` 删除各自的 `sources`/`latency` 实现，统一调用。两页的未知/缺省/无样本/正常值显示一致；`models.tsx` 的价格投影不变。

用例：`web/tests/format.test.ts` 覆盖 `provider`、`self_hosted`、`unspecified`、null、未知 token、无候选、无样本、0/正常数值；现有 `keyStatus` 用例按 §3.4 改为 `keyAvailabilityText` 用例（规则被移除，不是弱化；新用例覆盖更多边界）。真实旅程在概览与模型页比较同一模型的来源/延迟文本。

### 3.9 F9 / AC-9：架构契约与可执行检查

#### 3.9.1 `architecture.json`（与实现同提交更新，避免指向不存在源码）

```json
{
  "modules": [
    {"name": "startup", "paths": ["cmd/**"], "allow": ["relay"]},
    {"name": "routing-policy", "paths": ["internal/routingpolicy/**"], "allow": [], "allow_external": [],
     "forbid_imports": ["database/sql*", "net/http*"]},
    {"name": "relay", "paths": ["internal/relay/*.go"], "allow": ["routing-policy"]},
    {"name": "console-shell", "paths": ["web/src/app/**", "web/src/main.tsx"],
     "allow": ["console-shared", "console-features"]},
    {"name": "console-shared", "paths": ["web/src/shared/**"], "allow": []},
    {"name": "console-request-read", "paths": ["web/src/requests/**"], "allow": ["console-shared"],
     "public": ["web/src/requests/index.ts"]},
    {"name": "console-features", "paths": ["web/src/features/**"],
     "allow": ["console-shared", "console-request-read"]},
    {"name": "console-build", "paths": ["web/vite.config.ts", "web/scripts/**"], "allow": []}
  ],
  "review_checks": [
    "…既有四项保留…",
    {"name": "gateway_routing_storage_separation",
     "requirement": "路由选择是只消费事实的纯策略；决策、选择证据与尝试记录由一个存储操作原子写入；选择函数不持有数据库或 HTTP；运行时状态受同一锁保护。"},
    {"name": "speech_admission_facts_ownership",
     "requirement": "语音授权与候选由同一准入事务上的存储操作提供事实，策略判定不执行 SQL；共享日志通过复刻/设计能力的结果组合音色来源，不直接读能力表。"},
    {"name": "price_publish_operation_ownership",
     "requirement": "定价发布在一个操作内完成报价完整性、租户费率一致性、范围、生效时间、候选对应、幂等与原子写入；HTTP 只解析和映射。"},
    {"name": "console_availability_and_readback_ownership",
     "requirement": "Key 可用状态与理由、模型来源与延迟、写后读回结算各只有一处权威；功能页不重复推导服务端已给出的状态。"}
  ]
}
```

注意：Go 侧以整个包为边界，`forbid_imports` 是编译器之外的第二道规则；`internal/routingpolicy` 自身另有导入守卫测试，二者同时存在。

#### 3.9.2 项目所有权检查（新文件 `internal/relay/ownership_contract_test.go`）

用 `go/parser`/`go/ast`（非纯字符串）实现可复用检查器：

```go
// violations: 支持 (file, importPath)、(file, function, literal) 两种规则；
// 对真实源码运行，也对合成源码运行（负向夹具）。
```

规则：

1. `routing.go`、`routed_proxy.go`、`routing_latency.go` 中不得出现 `BeginTx`、`INSERT INTO request_route_decisions`、`INSERT INTO request_attempts`、`INSERT INTO route_selection_evidence`；决策写入只允许在 `routing_attempt_store.go`。
2. `speech_policy.go` 不导入 `database/sql`，且无 `FROM `/`INSERT INTO `/`UPDATE ` 字面量；`speech_store.go::enrichSpeechRows` 不出现 `speech_clone_jobs`，`speech_clone_store.go` 提供 `speechCloneVoiceIDs`。
3. `console_api.go` 的 `manageModelFinance` 不含 `INSERT INTO prices`、`all_candidate_prices_required`、`duplicate_price`、`tenant_rates_must_match`、`invalid_rate`；`pricing_publish.go` 必须包含 `publishPrices` 与全部拒绝码。
4. 负向夹具：上述检查器对合成源码（含违规 import 或字面量）必须报告违规；对真实源码必须报告 0 违规。测试名如 `TestRoutingSelectionOwnsNoPersistence`、`TestSpeechPolicyOwnsNoSql`、`TestPricePublishOwnsItsRules`。

#### 3.9.3 前端模块与页面所有权检查（新文件 `web/tests/architecture.test.ts`）

读取 `web/src` 源码，纯函数 `consoleBoundaryViolations(files)` 报告：

1. `features/editors.tsx` 不得导出 `requestDetail`/`exportData`；`features/**` 不得从 `./editors`/其他 feature 导入二者，必须从 `../requests`（公开入口）导入。
2. `requests/**` 不得 import `../features/` 或 `../app/`。
3. `features/**` 不得定义 `keyStatus`、`function sources(`、`function latency(`；`shared/format.ts` 必须是来源/延迟/可用性文案的唯一出处。
4. 每个导出的 `*Page` 组件必须使用 `usePageData` 或 `usePageReadback`（页面读回结算契约完整）。
5. `features/**` 不得使用 `localStorage`/`sessionStorage` 保存 scope，也不得 `useState` 名为 `tenant`/`session` 的权威状态。

真实源码必须 0 违规；合成夹具必须各命中一条（失败可辨）。

#### 3.9.4 `archcheck` 负向夹具（新目录 `tests/architecture/`）

- `tests/architecture/fixtures/forbidden-import/`：独立 `go.mod` + `architecture.json` + `README.md`（documents 必须存在）+ `internal/routingpolicy/policy.go`（故意导入 `database/sql`）。已用同结构临时夹具验证：`archcheck.py check` 退出 1，报告 `rule=forbidden_import`。
- `tests/architecture/fixtures/compliant/`：同结构但不含禁止导入，退出 0。
- `tests/architecture/negative_test.go`（配 `doc.go` 包声明）：调用 `.harness/archcheck/archcheck.py check --root <fixture>`，断言违规夹具退出码 1 且报告含 `forbidden_import`，合规夹具退出 0；另解析真实 `architecture.json`，断言 `routing-policy` 的 `forbid_imports`、`console-request-read` 的 `public` 与四项 `review_checks` 存在（防止为变绿删除规则）。
- 运行依赖：`python3` 与仓库内版本化工具（与 `make architecture-check` 一致）；Go 夹具不需要 npm，避免引入 Node 安装。

#### 3.9.5 `tests/change-rules.json`

新增组与规则（合并语义为并集）：

```json
"groups": {
  "go-routing-policy": {"commands": [["go","test","-race","-count=1","-v","./internal/routingpolicy"]], "budget_ms": 300000},
  "go-tests-architecture": {"commands": [["go","test","-race","-count=1","-v","./tests/architecture"]], "budget_ms": 300000}
},
"rules": [
  {"id":"routing-policy","match":["internal/routingpolicy/**"],"groups":["go-routing-policy","go-relay","go-tests-architecture"]},
  {"id":"console-request-read","match":["web/src/requests/**"],"groups":["node-lint","node-react-components","browser-console-quick"]},
  {"id":"architecture-tests","match":["tests/architecture/**"],"groups":["go-tests-architecture"]},
  {"id":"architecture-contract","match":["architecture.json"],"groups":["go-tests-architecture"]}
]
```

`internal/relay/*.go`、`web/src/features/**`、`web/tests/**` 已有规则继续覆盖；`architecture.json` 仍命中 `toolchain → full-quick`，两者并集。

#### 3.9.6 AC 对应

| 验收条件 | 证据 |
|---|---|
| AC-9.1 契约更新 | `make architecture-check` 在候选上退出 0；模块/规则上述声明 |
| AC-9.2 负向可失败 | `go-tests-architecture` 的违规/合规夹具；`internal/relay` 与 `web/tests` 的合成违规夹具；规则删除守卫 |
| AC-9.3 定向用例 | 路由：policy 单测 + 原子性；语音：facts/来源；价格：拒绝矩阵；控制台：reducer/模块检查 |
| AC-9.4 选测登记 | 上述 change-rules；`make verify-change` 回执列出实际组 |
| AC-9.5 既有边界不回退 | 既有 ownership/架构用例保留；新规则与旧规则并存 |

## 4. 事务、并发、失败与不变量

- **R1 外部契约**：API 路径/方法/状态码/错误码/SSE 终态/媒体状态与幂等标识不变；唯一响应增量是 Key 投影的 `availability` 字段（满足 AC-4.1 的「服务端给出理由」，既有 `usable` 保留）。未知用量仍为未知。
- **R2 权限与隔离**：角色、CSRF/Origin、平台管理员、Key+租户授权求交、租户暂停、过期/轮换/撤销规则不变；日志与导出不泄露跨租户数据。
- **R3 账务与事务**：定价发布仍在 `consoleAPI` 同一请求事务内提交；语音事实读取与准入写入在同一事务；预留/结算/待核/核对/账单/导出与 #186 的 Key/租户范围不变；拒绝路径在提交前返回，`defer Rollback` 清理。
- **R4 路由与流式**：候选选择、优先级/权重/低延迟、冷却、有限尝试、提交后不重放、SSE 中断恢复与 #192 持久化/性能形状不变；决策行、证据行、尝试行沿用现有 SQL 与 JSON。
- **R5 单一所有权**：路由策略、语音事实/判定、定价发布、控制台 scope/显示/读回各一处；HTTP 不持有业务规则；策略不持有 SQL。
- **R6 数据与迁移**：无 schema 变更，schema 13 不变；旧库升级、备份、完整性/外键检查用例照跑。
- **R7 可验证性**：每项整改有能在错误实现上失败的用例；边界检查有合成违规夹具。
- **R8 证据与分步**：见 §7；implementation.md 维护 F→AC→用例→证据。
- **R9 受控与真实分离**：仅隔离目录/端口/受控上游/合成数据；真实供应商 Not Run。

失败处理：

- 路由写入失败：503 `storage_unavailable`，无部分行，不派发；瞬时写等待沿用重试。
- 语音事实读取失败：`storage_unavailable`，不产生部分请求/预留/费用。
- 定价提交失败：503，无部分 `prices`/操作记录。
- 读回失败/超时：shell 显示「写入已确认，但读取失败」+ 重试；不显示旧行作为当前事实；不重复写入。
- Key 未知字段：显示「未知」，不显示为可用。

## 5. 验证与证据

- **固定入口**：自动化回归运行 `make verify-change`；实现可本地预跑但验收以回执为准。架构检查由 `make architecture-check`（verify-gates/PR 作业）执行；`go-tests-architecture` 在 verify-change 内提供负向夹具与规则删除守卫。
- **测试落点**：
  - Go：`internal/relay/*_test.go`（既有分组）、`internal/routingpolicy/*_test.go`、`tests/architecture/negative_test.go`。
  - React：`web/tests/*.test.tsx`（既有）、新增 `app-scope.test.ts`、`page-readback.test.tsx`、`architecture.test.ts`。
  - 浏览器：`tests/browser/console.mjs` 复用现有导航/助手，390px 与桌面；新增 Keys 可用性、来源/延迟一致性、媒体写后读回断言与脱敏截图。
- **并发/迁移**：`go-relay` 全包 `-race`；AC-10.6 要求的历史库升级用现有备份/迁移用例（`go-relay-backup` 组）覆盖 12→13 及更早；不触碰用户库/上游。
- **真实供应商**：Not Run；受控上游在证据中明确标注。
- **QA 输入**：implementation.md 的 F→AC→用例→证据映射、`make verify-change` 回执（比较起点、改动文件、选测、命令、退出码、耗时）、`make architecture-check` 报告、浏览器截图；QA 按 AC-10.3/10.4 输出九项清单与 engineering-v3 五子项，证据不全报告缺项、不估分。

## 6. 迁移与兼容

- 无数据库迁移、无新表/列；schema 13 与既有 5→1、3→12、12→13 升级路径不变。
- 唯一 API 增量是 `ControlledKey.availability`（JSON 字段，旧客户端忽略）；`usable` 语义不变。
- 新 Go 包与前端模块只在仓库内部；二进制入口、部署命令、环境变量不变。

## 7. 分步提交建议（可独立验证）

1. **路由**：新增 `internal/routingpolicy` + `routing_attempt_store.go`，改造 `beginAttempt`，加 policy 单测、原子性/并发用例、导入守卫；更新 `architecture.json` 的 `routing-policy`/`relay` 与 change-rules。
2. **语音**：facts/decision 拆分、`speechCloneVoiceIDs` 与日志组合、所有权检查更新；跑语音/账务/导出用例。
3. **定价**：`pricing_publish.go`、`console_api.go` 收薄、拒绝矩阵与写失败用例。
4. **控制台**：`web/src/requests/**`、scope reducer、`usePageReadback` 与 revision 结算、`availability`、`format` 统一、静态检查与浏览器断言；更新 `console-architecture.md` 与 change-rules。
5. **文档与证据**：`docs/engineering/architecture-checks.md` 增列 `routing-policy`/`console-request-read` 模块、四项 `review_checks`、负向夹具与 `go-tests-architecture`；`docs/engineering/console-architecture.md` 增列 requests 模块、`availability`、读回 revision 结算与统一显示规则；`tests/README.md` 的选测表增列新组；`docs/workflow/runs/<run>/implementation.md` 与 F5 复现记录由开发维护；最后运行固定入口。

## 8. 风险与未决

- **选路抽取的行为漂移**：权重/探索/EWMA 的调用顺序与状态变更最易出错。缓解：保持原算法逐行等价、保留既有 12/4 权重用例、低延迟与并发序列用例、全包 `-race`。
- **负向架构测试引入 python 依赖**：`go-tests-architecture` 需要 `python3` 与 `.harness/archcheck`。这与项目已有 `make architecture-check` 依赖一致；测试失败时给出明确原因，不静默跳过。
- **健康/延迟状态仍在 relay**：本次只把算法与选择状态类型移出，`Server` 仍持有运行时 map；这是为了保持锁与 #192 热路径。审查时按 `gateway_upstream_separation` 的「路由拥有策略与运行时状态、无 HTTP/SQL」逐项核对。
- **语音/定价仍是同包操作**：边界由存储操作 + AST 所有权检查保证，不由包隔离保证；这是最小必要设计的取舍，已由 AC-9 允许的「静态 ownership 规则」表达。
- **可用性枚举漂移**：后端枚举与前端文案表可能不一致。缓解：后端单测逐枚举、前端缺省=未知、浏览器端到端断言。
- **读回 revision 结算**：若实现只改 `usePageData` 而漏掉媒体页，仍可能出现等待超时。缓解：页面契约静态检查（每个 `*Page` 必须参与）+ 媒体页测试。
- **未决产品问题**：无。未发现必须改变外部 API、账务语义、权限或需要真实供应商/破坏性迁移的事项；无需回退需求。

## 9. G2 自查与交接

- **状态**：`Ready for Development`。仅表示边界与用例可实现，不代表任何 AC 通过或回归结果。
- **目标状态**：责任、事实源、操作边界与失败处理见 §2–§4；外部行为、权限、账务、事务、迁移不变量逐项对齐 R1–R9。
- **可执行边界**：`architecture.json` 两个真实模块 + 四项 review_checks；Go AST 所有权检查与前端模块检查均带合成违规夹具；archcheck 负向夹具独立于生产源码。
- **F5 处理**：先复现；未复现保持「待复现」，不写「已修」；读回契约作为 F6 集中化的一部分落地。
- **证据责任**：开发维护 implementation.md 与分步提交；回归运行 `make verify-change`；QA 在同一候选上复核九项与五子项；真实供应商 Not Run；不合并、不部署、不改 Harness。
- **遗留**：完整多包拆分（gateway/speech/console/storage）不在本单；若后续复评仍要求，应按独立变更设计，不在本次扩大。
- **阻塞事项**：无。
