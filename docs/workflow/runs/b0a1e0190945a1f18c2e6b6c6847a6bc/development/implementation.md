# 实现说明：拆清网关路由、语音与定价职责，修正控制台状态边界（Issue #201）

- Run：`b0a1e0190945a1f18c2e6b6c6847a6bc`；节点 development；执行 5；日期 2026-12-06
- 基线：`795b71aa2adcef60342a5ca476e3b72680932343`（schema 13）
- 设计输入：`../design.md`；需求：`../requirements.md`
- 外部行为不变量：API 路径/方法/错误码、SSE 终态、账务预留与结算、权限、幂等标识、旧库升级保持；唯一响应增量是 `ControlledKey.availability`。无 schema/迁移变更。真实供应商 Not Run，浏览器与 Go 集成使用受控上游。

## 1. F1 路由决策与记录

- 新增 `internal/routingpolicy/policy.go`：`Candidate`/`Input`/`Plan`、健康/延迟/探索运行时类型、`Select`、`ChooseLatency`、`LatencyPool.Describe`。包内不导入 `database/sql`、`net/http`、`internal/relay`（`policy_test.go` 的导入守卫）。
- `internal/relay/routing.go`：删除类型定义，改用 `routingpolicy` 别名；`beginAttempt` 只装载事实（模型、候选、最新上游、健康冷却、延迟池），调用 `Select`，再调用新增的存储操作。判定顺序、指纹、权重轮转、低延迟探索逐行保持。
- 新增 `internal/relay/routing_attempt_store.go::recordRouteAttempt`：单一事务写入全部决策、选择证据与 `dispatching` 尝试行；沿用 `retryStorageWait("begin_attempt")` 与超时。
- 保留 `routing_latency.go::chooseLatency` 作为测试与单步选择适配器，算法委托 `routingpolicy.ChooseLatency`；`acceptLatency` 的持久化与 #192 热路径形状不变。
- 复用既有 `TestRoutingSelectionAndEvidence`、`TestLatency*`、`TestBeginAttemptRetriesWhileWriterIsBusy`；新增 `TestRouteDecisionWriteFailureIsAtomic`（`RAISE(ABORT)` → 503 `storage_unavailable`、上游 0 次、三类行 0 行）与 `internal/routingpolicy/policy_test.go`（禁用/冷却/优先级/权重/探索/无候选/指纹重置）。

## 2. F2 语音授权与复刻来源

- `speech_policy.go` 变为纯判定：`speechAdmissionDecision(facts)`；删除 SQL 读取。既有错误码顺序保持：`not_found` → `unauthorized` → `model_unavailable`/`model_not_speech` → `model_forbidden` → `route_candidate_required`，读取失败 `storage_unavailable`。
- `speech_store.go` 新增 `speechAdmissionFacts`、`readSpeechAdmissionFacts`（准入事务内按原顺序短路读取）、`readSpeechCandidate`、`speechCallableModels`、存储适配 `speechAuthorizedModel`。同步、流式、后台与音色查询复用同一事实读取。
- `speech_clone_store.go` 新增 `speechCloneVoiceIDs`；`enrichSpeechRows` 从自身投影收集 `voice_id` 后通过该能力读取组合 `voice_source="cloned"`，不再出现 `speech_clone_jobs`。设计/复刻各自投影、日志/导出/待核费用字段不变。
- 既有 `TestSpeechGrantProjectionLivesWithPolicy` 的断言目标随所有权从策略文件迁移到 `speech_store.go`，意图（键适配器不得拥有）保留且更严（同时禁止策略含 SQL）。
- 新增 `TestSpeechAdmissionDecisionKeepsTheFrozenOrder`、`TestSpeechAdmissionFactsAreReadOnTheAdmissionTransaction`（移除授权表 → 503、无 request/synthesis/admission 部分行）；既有语音、操作类型与日志来源用例通过。

## 3. F3 定价发布

- 新增 `internal/relay/pricing_publish.go::publishPrices`：报价完整性、生效时间、幂等、候选数量/对应、重复、租户费率一致、费率范围、写入、操作记录与提交全部在操作内；返回 `{status,code,body}`。
- `console_keys.go` 增加 `operationStartFor(operation,path,...)`，不接收 `*http.Request`；`operationStart` 委托它，其他写入路径行为不变。
- `console_api.go::manageModelFinance` 的 POST 分支只解码 `pricePublishInput`、取 `Idempotency-Key` 与路径、调用发布操作并映射响应；GET 价格读取不变。
- 新增 `TestPricePublishRejectionMatrixIsAtomic`（缺报价/无效生效时间/候选数量/重复/租户不一致/无效费率/无效报价/候选不存在/缺幂等，逐项断言状态码、错误码与 `prices`/`console_operations` 零增长）、`TestPricePublishWriteFailureLeavesNoPartialRows`（触发器 → 503 无部分行）、`TestPricePublishAppliesAndReplaysIdempotently`（201 → 200 `already_applied`，价格行只增一次）。

## 4. F4 Key 可用性

- `ControlledKey` 增加只增字段 `Availability`；`keyAvailabilityState` 与 `Usable` 同源：`revoked` → `disabled` → `no_live_generation` → `expired` → `tenant_paused` → `rotation_grace` → `active`。`usable` 恒等于 `active|rotation_grace`。
- 撤销优先于停用：撤销操作本身会清 `enabled`，但操作者可见理由必须保持既有的“已撤销”，这是对设计顺序的一处有意修正，已由 `TestKeyAvailabilityMatchesGateway` 固定。
- 新增 `TestKeyAvailabilityMatchesGateway`：逐项设置暂停/过期/停用/无代际/轮换过渡/撤销，断言列表 `availability`+`usable` 与真实网关调用拒绝一致（403 `tenant_paused` 或 401）。
- 前端 `keyAvailabilityText` 只映射服务端值；缺字段显示“未知”，未知枚举显示 `未知（value）`。`keys.tsx` 输出 `data-key-availability`。

## 5. F5 媒体页写后读回（复现结论：未复现）

- 在真实 Go 服务 + 项目浏览器入口上运行受控控制台旅程（1280/1440/390）：视频文本/首帧提交、幂等、预览、下载、失败纠正、刷新；语音即时/流式播放、停止、下载；后台长文本提交/刷新/下载/日志；复刻创建/试听/合成/删除；设计创建/试用/选择/合成/删除；均通过。基线 `795b71a` 与候选同样通过，未观察到“写入已确认但页面读回未完成通知/旧行残留”的症状。
- 因此 F5 按设计 §3.5 登记为**未复现（待复现）**，不写“已修”。本次只落地读回契约的集中化：
  - `web/src/shared/pageReadback.ts::usePageReadback`；`VideosPage`、`SpeechPage`、`PlaygroundPage` 以主数据聚合加载态调用。
  - shell 的 `settlePage` 按当前渲染 revision 闭包化；读回等待绑定 `revision+1`，旧页面旧闭包不能结束新读回。
  - 页面自身重试入口与轮询节拍未改（视频/异步 10s，复刻/设计 2s）。
- 证据：`development/evidence/before-*`（基线）与 `after-*`（候选）同场景/视口/主题/受控数据，覆盖概览、模型托管、视频、语音、控制台末态；浏览器回执 `BROWSER_CONSOLE ... result=passed`（三视口）。脱敏：测试密钥、密码与对话未进入截图。

## 6. F6 控制台状态与刷新

- 新增 `web/src/app/scope.ts`：boot/session/tenants/tenant/page/filters/pageNumber/revision/readback 的 `scopeReducer` 与 `settleReadback`。`App.tsx` 以 `useReducer` 为唯一写入入口，refs 仅作只读镜像；切租户、退出、路由变化、reload 集中转场。
- 迟到响应：`ApiClient` epoch/Abort 保留；读回等待绑定目标 revision；`reload` 若读回 pending 会把目标改到新 revision；旧页面 `settlePage` 被丢弃。
- 新用例 `web/tests/app-scope.test.ts`（租户切换、同租户保留筛选、退出、过期 token、旧 revision、导航失效、reload 重定向）；既有 `api.test.ts`、`dialogs.test.tsx` 未改。

## 7. F7 页面职责

- 新增 `web/src/requests/detail.tsx`（`requestDetail` + 详情试听/下载/核对动作）与 `export.ts`（CSV 导出/空结果提示），`index.ts` 为唯一公开入口。
- `features/editors.tsx` 删除请求详情与导出，只保留跨页编辑动作；`records/usage/playground/billing` 改从 `../requests` 导入。权限、脱敏、错误与文案原样。
- `web/tests/architecture.test.ts` 与 `architecture.json` 的 `console-request-read` 模块/公开入口共同约束；既有 `records-export`、`billing-routes`、语音与请求 ID 组件用例通过。

## 8. F8 显示复用

- `shared/format.ts` 新增 `modelSourcesText`、`modelLatencyText`；`overview.tsx`、`models.tsx` 删除本地实现。未知来源、`unspecified`、无候选、无样本、未知数值都有明确文案。
- `format.test.ts` 覆盖全部来源/延迟/可用性边界（规则从 `keyStatus` 迁移为 `keyAvailabilityText`，不是弱化）。

## 9. F9 边界可验证

- `architecture.json`：新增 `routing-policy`（`forbid_imports: database/sql*, net/http*`）、`console-request-read`（仅 shared + 公开 `index.ts`）；`relay` 允许 `routing-policy`，`console-features` 允许 `console-request-read`；新增四项 `review_checks`。
- `internal/relay/ownership_contract_test.go`：用 `go/ast` 检查导入、函数内字面量与 `BeginTx`，并对合成违规源码断言逐条命中（`TestRoutingSelectionOwnsNoPersistence`、`TestSpeechPolicyOwnsNoSql`、`TestPricePublishOwnsItsRules`、`TestOwnershipCheckerRejectsSyntheticViolations`）。
- `web/tests/architecture.test.ts`：`consoleBoundaryViolations` 对真实源码 0 违规、对 8 类合成违规逐条失败。
- `tests/architecture/`：独立 `go.mod` 的违规/合规 archcheck 夹具（违规退出 1 且 `rule=forbidden_import`、合规退出 0），并守卫 `architecture.json` 的模块与四项 review_checks 不被删除。
- `tests/change-rules.json`：新增 `go-routing-policy`、`go-tests-architecture` 组与 `internal/routingpolicy/**`、`web/src/requests/**`、`tests/architecture/**`、`architecture.json` 规则。
- 文档：`docs/engineering/architecture-checks.md`、`docs/engineering/console-architecture.md`、`tests/README.md` 同步更新。

## 10. 执行记录（本机候选）

| 检查 | 命令 | 结果 |
|---|---|---|
| 格式 | `make format-check` | 通过 |
| 静态 | `go vet ./...` | 通过 |
| 构建 | `go build ./...`、`make build` | 通过 |
| 架构 | `python3 -I .harness/archcheck/inspect_project.py` | `status=conformant`（候选 `e57e1c2c…`） |
| 选路纯测 | `go test ./internal/routingpolicy` | 通过 |
| 架构夹具 | `go test ./tests/architecture -v` | 3 项通过 |
| Relay 定向 | `go test ./internal/relay -run 'TestSpeech\|TestPricePublish\|TestKeyAvailability\|TestRoutingSelectionAndEvidence\|TestBeginAttemptRetriesWhileWriterIsBusy'` | 通过 |
| 前端 | `tsc --noEmit`、`vitest run` | 215 项通过（含新增 scope/readback/architecture/format） |
| 真实服务浏览器 | 项目浏览器入口，默认三视口 | `console`/`console-real-go-ui` 1280/1440/390 全部 passed |

沙箱限制：本机会话禁止本地端口监听，`internal/relay` 中依赖 `httptest` 真实监听或真实子进程的用例报 `bind: operation not permitted`（含 `TestRoutingRealHTTP*`、`TestLatencyRealHTTP*`、迁移/备份真实进程用例）。这些用例不是断言失败，需由自动化回归在宿主运行 `make verify-change` 取证；架构负向夹具与全部非监听用例已在本地通过。真实供应商 Not Run。

## 11. 未完成与待宿主执行

- 自动化回归运行 `make verify-change`，重点确认 `go-relay`（`-race`、真实 HTTP 路由/延迟/并发）、`go-relay-backup`（旧库升级）、`browser-console-quick` 与新增 `go-routing-policy`/`go-tests-architecture`。
- `tests/browser/journeys.mjs` 的完整控制台旅程（J01–J07，含新增 `data-key-availability` 断言与 `key-states` 截图）属全量浏览器入口，本机未运行；由宿主固定回归覆盖，QA 复核。
- F5 仍为“待复现”：若 QA 在宿主复现媒体页读回未完成，应基于本次 `usePageReadback` + revision 结算定位并补页面级修复证据。
