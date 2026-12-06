# Issue #201 独立验收报告（QA execution 8）

> 日期：2026-12-06
> 仓库/分支：`github-issue-6820587864`，`workflow/b0a1e0190945a1f18c2e6b6c6847a6bc`
> 基线：`795b71aa2adcef60342a5ca476e3b72680932343`（main，schema 13）
> 候选：未提交工作树，`working_tree_sha256=5696d3cc40e18149500a9171742f0c1bca5b21b1ce8211b89c1e62e6275909ef`（351 files）
> 制品/环境：Go 1.27.4、Node 26.13.0、Chromium 147、受控 loopback HTTP 上游；真实付费供应商 Not Run
> 验收模式：全量验收（本候选单轮，复用同版固定回归回执 + 独立补验）
> 结论：**Pass / Go with known non-blocking issues**。无 P0/P1；建议进入 `qa_check`。

## 1. 结论摘要

九项边界整改在候选上全部落地；F5 按 AC-5.3 保持“未复现（待复现）”，未冒充已修。自动化回归 `make verify-change` 在同版候选上四个组全部退出 0（966 PASS、0 FAIL、0 DATA RACE）；架构审查同版增量 0 findings / 0 regressions，`make architecture-check` 独立复核为 `conformant`。QA 独立复跑路由策略、架构夹具、前台 216 项、浏览器三视口与关键失败路径；并用定向用例补验了 Key 全生命周期（含轮换结束）与 React 状态渲染。未发现影响用户结果的产品缺陷，剩余为 4 项 P3 级测试/覆盖加固建议（见 §5）。

## 2. 候选锁定与同版核对

| 输入 | 回执/事实 | 一致性 |
|---|---|---|
| 固定回归（node tests，执行 6） | `test-results/verification/20261206T035107Z-1457034778`；gate_exit=0；base=`795b71a`；source_unchanged=true；working_tree_sha256=`5696d3cc…` | ✅ 与当前工作树重算值一致 |
| 架构审查（code_review，执行 7） | `harness-output/review.json`；candidate=`9911dade…`；review_mode=incremental；baseline_findings=0；regressions=0；advisories=0；archcheck=0 | ✅ 同版；增量审查，未代替整仓评分 |
| 架构机器快照 | `make architecture-check` → `status=conformant`，snapshot=`92bbe91a…`，与审查候选快照一致 | ✅ |
| QA 重算源清单 | `go run ./tests/evidence` → 351 files / `5696d3cc…` | ✅ |

固定回归实际选组：`full-quick`（含 node-frontend、node-react-components、node-lint、browser-console-quick）、`go-routing-policy`、`go-tests-architecture`、`go-relay`（`-race` 全包，含真实 HTTP/迁移/并发）。

## 3. 本轮覆盖

- **角色/作用域**：平台管理员、租户管理员、开发者、财务观察者；本单覆盖平台管理员与租户管理员旅程，开发者/财务口径由既有用例与账本断言保活。
- **核心旅程（真实 Go 服务 + 受控上游）**：登录 → 切租户 → 十二页；Key 创建/编辑/轮换/撤销/调用；视频提交/刷新/预览/下载/失败纠正；语音即时/流式播放/停止/下载；后台长文本；复刻与设计音色创建/试听/合成/删除；调用日志详情/导出/Request ID 精确查询；定价发布。
- **跨层事实**：列表/详情/导出/费用字段；Key 列表 `availability` ↔ 真实调用 200/401/403；路由决策/证据/尝试行；语音日志 `voice_source` 与费用；架构契约与负向夹具。
- **并发/恢复**：`-race` 全包；SSE 提交后不重放；路由决策并发序列；语音重复提交/重启；价格拒绝矩阵与写失败无部分行；迁移 12→13 守恒。
- **UI**：QA 独立运行项目浏览器检查（3 视口）+ 临时 React 列表用例（全部 Key 可用性状态）。
- **工程门禁**：format、vet、build、tsc、vitest 216、架构负向夹具、`make architecture-check`。

### 核心旅程结果

| Journey | 角色 | 起始状态 | 实际步骤 | 期望/最终事实 | 结果 | 证据 |
|---|---|---|---|---|---|---|
| J-Key 生命周期 | 租户管理员 | 已有 Key | 列表 → 轮换（1h）→ 结束过渡 → 停用/启用 → 撤销；每步真实调用 | 列表理由与真实调用一致；轮换旧凭证在过渡期可用、结束后 401 | **Pass** | `qa-key-consistency.log`、`qa-key-availability-ui.log`、`qa-browser-console-1280.png` |
| J-媒体写后读回 | 租户管理员 | 空/已有任务 | 提交视频、同步/流式语音、后台长文本、复刻、设计；刷新 | 写入确认后展示已更新事实，无“读回未完成”残留 | **未复现（待复现）** | `qa-browser-run.txt`；F5 说明 |
| J-路由与 SSE | 开发者 | 已配置模型/Key | 正常/无候选/冷却/并发/SSE 中断 | 选择与记录原子、错误码不变、不重放 | **Pass** | 固定回归 `go-relay`；`qa-focused-go-tests.log` |
| J-定价发布 | 平台管理员 | 已配置候选 | 有效发布、重复提交、缺报价/费率冲突 | 201/`already_applied`/拒绝矩阵，拒绝无部分行 | **Pass** | 固定回归三个 `TestPricePublish*`；`qa-focused-go-tests.log` |
| J-控制台隔离 | 租户管理员 | 两租户 | 切租户、退出、迟到响应、重复提交 | 旧响应不覆盖新范围；按钮在途态；无二次写 | **Pass** | `app-scope`/`api`/`dialogs` 用例（216 项）；浏览器旅程 |
| J-请求详情/导出/试听 | 财务观察者/管理员 | 已有调用 | 详情、CSV 导出、音频/视频播放与下载 | 权限/脱敏/空结果不变 | **Pass** | 固定回归 `go-relay`；浏览器 `console-real-go-ui` |

## 4. F1–F9 逐项结论（关键 AC 原文 + 实际断言 + 证据）

### F1 路由决策与记录 — **已修**
- AC-1.1「健康、优先级、权重、延迟样本、冷却等选路计算不再直接开启/提交数据库写；决策与尝试记录通过显式存储操作写入。」
  - 实际：`internal/routingpolicy.Select` 只消费事实；`relay` 用类型别名保持 JSON；AST 所有权检查断言 `routing.go`/`routed_proxy.go`/`routing_latency.go` 无三类决策写入与 `BeginTx`；`recordRouteAttempt` 单事务写决策/证据/尝试行。
  - 证据：`qa-focused-go-tests.log`（`TestRoutingSelectionOwnsNoPersistence`）、`make architecture-check` conformant。
- AC-1.2「正常候选、同优先级、权重、低延迟、冷却、禁用候选、无候选的行为与错误码保持。」
  - 实际：`routingpolicy` 单测覆盖禁用/冷却/优先级/权重/探索/无候选/指纹；既有 `TestRouting*`/`TestLatency*` 通过。
  - 证据：固定回归 `go-relay`（`TestRoutingSelectionAndEvidence` PASS）；`qa-focused-go-tests.log`。
- AC-1.3「写入失败时，请求不派发上游、返回既有可诊断错误，数据库中无该轮部分决策/尝试行。」
  - 实际：`TestRouteDecisionWriteFailureIsAtomic` 在 `request_route_decisions` 注入 `RAISE(ABORT)`，断言 503 `storage_unavailable`、上游 0 次、三类行 0 行；代码检查确认三类插入共用同一 `transaction`、末尾一次 `Commit`、`defer Rollback`。
  - 证据：固定回归 PASS（本机沙箱禁止监听，无法复跑该 listener 用例）；`internal/relay/routing_attempt_store.go`。
- AC-1.4「并发请求的决策/尝试记录互不交叉；SSE 不重放；`-race` 通过。」
  - 实际：`TestRoutingRealHTTPCommittedStreamNeverReplays`、`TestLatencyRealHTTPConcurrentGenerationAndSequence`、`TestBeginAttemptRetriesWhileWriterIsBusy` PASS；全包 0 race。
  - 证据：`regression-receipt-extract.txt`。
- AC-1.5「#192 的持久化等待、查询计划/持续负载门槛不被削弱。」
  - 实际：选择仍在 `server.mu` 临界区内、决策写入仍是同一事务与同一批 SQL，没有新增查询；`acceptLatency` 持久化形状未变。
  - **缺口**：未在候选上重跑 `perf-sustained` 持续负载实验；沿用 #192 既有证据。见 §5 P3-4 / §7。

### F2 语音授权与复刻来源 — **已修**
- AC-2.1「授权链与候选由同一准入事务上的显式存储操作提供；策略层只消费返回事实，不执行 SQL。」
  - 实际：`readSpeechAdmissionFacts` / `readSpeechCandidate` 在准入事务内读取；`speechAdmissionDecision` 纯判定，`speech_policy.go` 无 `database/sql` 与 SQL 字面量；判定顺序与错误码逐项保持。
  - 证据：`qa-focused-go-tests.log`（`TestSpeechAdmissionFactsAreReadOnTheAdmissionTransaction`、`TestSpeechAdmissionDecisionKeepsTheFrozenOrder`、`TestSpeechPolicyOwnsNoSql`）。
- AC-2.2「停用渠道、同优先级、无候选、无报价、未授权、租户暂停等拒绝码保持；失败后无部分行。」
  - 实际：既有 `TestSpeechPermissionDenialMatrix`、`TestSpeechAuthorizationAndPricingGates` PASS；读取失败注入断言 503 且无 request/synthesis/admission 部分行。
  - 证据：固定回归 `go-relay`。
- AC-2.3「普通合成、复刻音色、复刻创建、设计音色的成功路径、日志、导出、待核费用口径不变；共享日志不直接查询复刻/设计/异步表。」
  - 实际：`enrichSpeechRows` 通过 `speechCloneVoiceIDs` 组合 `voice_source="cloned"`，`speech_store.go` 不再出现 `speech_clone_jobs`；复刻与设计用例断言 `cloned`/`designed`；操作类型/费用/导出字段不变。
  - 证据：`TestSpeechCloneCreateDemoSynthesizeDeleteJourney`、`TestSpeechDesignJourneySelectSynthesizeDelete`、`TestConsoleOperationTypeProjection` PASS；`TestSpeechPolicyOwnsNoSql` PASS。
  - **弱项**：设计要求的独立 `TestSpeechVoiceSourceComesFromCapabilityProjection` 未新增；普通合成“无 `voice_source`”没有被直接断言（复刻/设计已断言）。见 §5 P3-2。
- AC-2.4「#196 操作类型修正不回退。」
  - 证据：`TestConsoleOperationTypeProjection` PASS；`format.test.ts` 操作类型文案通过。
- AC-2.5「并发提交、幂等回放、结算/取消/核对、重启通过。」
  - 证据：`TestSpeechAsyncConcurrentDuplicateSubmits`、`TestKeyConcurrencyLifecycle`、`TestMeteringCompetitionActualHTTP` PASS；全包 `-race` 0 race。

### F3 定价发布 — **已修**
- AC-3.1「报价完整性、租户费率一致性、范围、生效时间、候选对应、幂等与原子写入由发布操作负责；HTTP 只解析与映射。」
  - 实际：`publishPrices` 拥有全部规则与写入；`manageModelFinance` POST 分支只解码、取 `Idempotency-Key`/路径、调用并映射；AST 检查断言 HTTP 内无 `INSERT INTO prices` 与拒绝码字面量。
  - 证据：`qa-focused-go-tests.log`（`TestPricePublishOwnsItsRules`）。
- AC-3.2「缺报价/重复/租户不一致/无效费率/无效生效时间/无效报价/候选不存在返回与现状一致；拒绝后无部分 `prices` 与操作记录。」
  - 实际：`TestPricePublishRejectionMatrixIsAtomic` 逐项断言状态码/错误码与 `prices`、`console_operations` 零增长；`TestPricePublishWriteFailureLeavesNoPartialRows` 断言触发器失败 503 无部分行。
  - 证据：固定回归 PASS；`qa-focused-go-tests.log`。
- AC-3.3「有效发布 201；重复提交返回既有幂等结果；价格/账单快照不回算。」
  - 证据：`TestPricePublishAppliesAndReplaysIdempotently` PASS（201 → 200 `already_applied`，价格行只增一次）。
- AC-3.4「至少覆盖缺报价、费率冲突、有效发布、拒绝后无部分写入；用例能在错误实现上失败。」
  - 实际：拒绝矩阵先断言零行再允许写入，可区分“先写一半再校验”的实现。
  - 证据：同上。

### F4 Key 可用状态与理由 — **已修（QA 补验）**
- AC-4.1「可用状态与不可用理由来自服务端同一可用性谓词；前端不重新推导；未知/缺字段显示‘未知’。」
  - 实际：`ControlledKey.Availability` 与 `Usable` 同源（`keyAvailabilityState`）；前端 `keyAvailabilityText` 只映射服务端值，缺字段=未知、未知枚举=`未知（value）`；`keys.tsx` 输出 `data-key-availability`。
  - 证据：`TestKeyAvailabilityMatchesGateway` PASS；`format.test.ts` PASS；`architecture.test.ts` 禁止 feature 重推导。
- AC-4.2「过期、轮换过渡中、轮换结束、撤销、停用、租户暂停时，列表状态/理由与真实调用结果一致。」
  - 实际（QA 定向）：在真实 fixture 上逐状态断言列表 `availability`/`usable` 与真实凭证调用：active 200、tenant_paused 403 `tenant_paused`、expired 401、rotation_grace 200（新旧凭证）、轮换结束 active + 旧 401/新 200、disabled 401、no_live_generation 401、revoked 401。
  - 证据：`qa-key-consistency.log`（QA 临时 overlay 用例，源码见 `qa-temp-key-consistency.go.txt`）。
  - **弱项**：候选自带的 `TestKeyAvailabilityMatchesGateway` 的 tenant_paused 探针用 chat 端点（fixture Key 只授权 speech 模型），active 时也返回 403，故该 403 断言不具区分力；QA 用 `GET /v1/models` 复核并确认产品行为正确。见 §5 P3-1。
- AC-4.3「Go 谓词用例、React 列表用例和真实控制台旅程（至少 390px 与桌面）覆盖上述场景。」
  - 实际：Go 谓词用例 PASS；QA 临时 React 用例断言 9 种服务端值与 `data-key-availability` 一一对应（active/rotation_grace/expired/revoked/disabled/no_live_generation/tenant_paused/缺字段/未知枚举）；真实控制台旅程 390/1280/1440 PASS，截图显示 已撤销/已启用/过渡中。
  - 证据：`qa-key-availability-ui.log`、`qa-temp-keys-availability.test.tsx.txt`、`qa-browser-run.txt`、`qa-browser-console-*.png`。
  - **缺口**：候选新增的 `tests/browser/journeys.mjs` J03 `data-key-availability` 断言和 `key-states` 截图未被执行（固定回归只跑 console quick，全量 `make browser` 未选）。QA 以 React 列表用例 + 三视口真实旅程补足同一用户结果。见 §5 P3-3。

### F5 媒体页写后读回 — **未复现（待复现）**
- AC-5.1「在 `795b71a` 上按明确步骤复现；记录是否出现读回未完成/旧行残留。」
  - 实际：开发在基线/候选同场景（视频、同步/流式语音、后台长文本、复刻、设计）未复现；QA 独立运行项目浏览器候选旅程（390/1280/1440）覆盖视频提交/刷新、语音即时/流式、后台长文本、设计创建/合成/删除，未见“读取失败/未完成/旧行残留”。
  - 证据：`qa-browser-run.txt`；开发截图 `development/evidence/after-videos-1280.png` 等。
- AC-5.2/5.3「若复现则修复；未复现不得标‘已修’，保留步骤与证据。」
  - 实际：按设计登记“未复现（待复现）”；仅集中读回契约（`usePageReadback` + revision 结算），轮询节拍未改（视频/异步 10s，复刻/设计 2s）。
  - 证据：`implementation.md` §5；`web/src/shared/pageReadback.ts`、`web/tests/page-readback.test.tsx` PASS。
- AC-5.4「组件用例与真实浏览器旅程通过；不因整改去掉轮询或隐藏真实失败。」
  - 证据：固定回归 `go-relay` 媒体用例 + 浏览器旅程；216 项组件测试。

### F6 控制台状态与刷新 — **已修**
- AC-6.1「登录、退出、会话过期、切租户、页面导航和迟到响应的权威状态集中在 shell 一处；功能页不维护第二份会话/租户状态。」
  - 实际：`web/src/app/scope.ts` 的 `scopeReducer` 是唯一转场定义；`App.tsx` 用 `useReducer`，refs 只读镜像；`architecture.test.ts` 禁止 feature 保存 tenant/session 或浏览器存储 scope。
  - 证据：`app-scope.test.ts`、`architecture.test.ts` PASS；216 项全绿。
- AC-6.2「重复提交不产生二次写/二次计费；在途态保持。」
  - 证据：`dialogs.test.tsx`、`api.test.ts` 未弱化并通过；真实旅程 `console-faults` double-normal/double-sse 均单次派发。
- AC-6.3「切租户、退出或较新读取完成后，旧结果被丢弃。」
  - 实际：ApiClient epoch/Abort 保留；读回按 `targetRevision` 结算，旧页闭包被丢弃；`readbackEnd` 以 token 归属。
  - 证据：`app-scope.test.ts`（旧 revision、退出、导航失效、reload 重定向）PASS；`page-readback.test.tsx` PASS。

### F7 页面职责（请求详情/导出） — **已修**
- AC-7.1「请求详情与导出从共享编辑器移出，归入请求/记录能力；共享编辑器只保留跨页编辑。」
  - 实际：`web/src/requests/{detail.tsx,export.ts,index.ts}` 唯一公开入口；`features/editors.tsx` 仅剩编辑动作；调用方改从 `../requests` 导入。
  - 证据：`architecture.test.ts` 真实源码 0 违规 + 8 类合成违规逐条失败；`make architecture-check` conformant。
- AC-7.2「编辑保存、CSV 导出、音频/视频下载、试听均通过；权限/脱敏/空结果/错误提示不变。」
  - 证据：固定回归 `go-relay`（详情/导出/账本）；浏览器 `console-real-go-ui`（详情、导出、视频预览/下载、语音播放/下载、设计试听/合成）PASS。
- AC-7.3「组件测试与真实旅程覆盖详情/导出/试听；移动不造成循环依赖或构建失败。」
  - 证据：216 项 + tsc + build + archcheck 0 违规。

### F8 来源与延迟显示 — **已修**
- AC-8.1「模型来源与延迟显示使用同一函数/规则，概览与模型页不再各写一份。」
  - 实际：`shared/format.ts` 的 `modelSourcesText`/`modelLatencyText` 唯一实现；两页删除本地函数；`architecture.test.ts` 禁止 feature 定义 `sources/latency`。
- AC-8.2「未知来源、缺省来源、unspecified、无样本、正常数值在两页显示一致。」
  - 实际：`provider`→供应商API、`self_hosted`→已有自托管、`unspecified`→待确认、未知 token→`未知（token）`、空来源→无候选服务、null/缺失→未测、正常值→`N ms（当前范围已结束调用均值）`；两页共用同一函数故一致。
  - 证据：`format.test.ts` PASS（QA 复跑）。
  - 说明：缺省 `source_kind` 现显示“未知”（沿用模型页旧规则），与设计文字“待确认”有轻微差异；两页仍一致，不影响 AC-8.2。
- AC-8.3「`format.test.ts` 或组件用例覆盖边界；真实旅程核对两页。」
  - 证据：`format.test.ts` 覆盖全部边界并 PASS；浏览器旅程覆盖模型页；概览与模型页一致性由共享函数 + 架构检查保证（未单独做两页 DOM 对比断言）。

### F9 边界可验证 — **已修**
- AC-9.1「`architecture.json` 和检查规则声明路由、语音、定价、控制台边界；`make architecture-check` 通过。」
  - 实际：新增 `routing-policy`（`forbid_imports: database/sql*, net/http*`）、`console-request-read`（仅 shared + 公开 `index.ts`）与四项 `review_checks`；`relay`/`console-features` 依赖声明更新。
  - 证据：`architecture-check.log`（`status=conformant`，snapshot `92bbe91a…`）。
- AC-9.2「故意制造边界违规必须被拒绝。」
  - 实际：`tests/architecture` 违规夹具退出 1（`rule=forbidden_import`）、合规夹具退出 0；`ownership_contract_test.go` 对合成源码逐条命中 forbidden import / `BeginTx` / 字面量；`architecture.test.ts` 8 类合成违规逐条失败；规则删除守卫存在。
  - 证据：`qa-focused-go-tests.log`（`TestOwnershipCheckerRejectsSyntheticViolations` 等）；`qa-frontend.log`。
- AC-9.3/9.4「路由/语音/价格/控制台各有可失败用例；按影响登记选测。」
  - 实际：四类定向用例存在；`tests/change-rules.json` 新增 `go-routing-policy`、`go-tests-architecture` 与 `internal/routingpolicy/**`、`web/src/requests/**`、`tests/architecture/**`、`architecture.json` 规则；固定回归实际选中并执行。
  - 证据：`regression-receipt-extract.txt` 的 CHANGE_SELECTION 与组退出码。
- AC-9.5「既有 speech/video/console ownership 与架构用例不删除、不弱化。」
  - 证据：全包用例数量与既有测试均保留（966 PASS）；`TestSpeechGrantProjectionLivesWithPolicy` 断言随所有权迁移且更严。

### AC-10 证据与固定入口
- AC-10.2「自动化回归运行 `make verify-change`，实际选中组全部退出 0，回执保留起点/改动/选测/命令/退出码/耗时。」
  - 证据：`regression-receipt-extract.txt`；4 组 exit=0。
- AC-10.3「QA 在同一候选逐项列出 F1–F9 依据。」→ 本节。
- AC-10.4「按 engineering-v3 五子项记录基线/候选/执行/结果/未完成，不估分。」→ §6。
- AC-10.5「AC-4/5/6/7/8 保留真实 Go 服务浏览器用例和截图（390px 与桌面）。」
  - 证据：固定回归浏览器三视口 PASS；QA 三视口 PASS + 三张截图；开发 before/after 截图已抽查。
- AC-10.6「迁移或共享事务跑真实历史库升级和/或并发 HTTP/race。」
  - 证据：`go-relay` 全包 `-race` 含 `TestExplicitUpgradeConservation`（12→13）、`TestBackup`、`TestHTTPRestartAndBackup`、并发/SSE 用例 PASS。
- AC-10.7「#186–#192 及后续修复不回退；历史 Run 文档不改写。」
  - 证据：相关用例 PASS；`docs/workflow/runs/` 历史目录未改动。
- AC-10.8「真实供应商本单 Not Run；受控上游明确标注。」
  - 证据：回执 6 个 `real-*-private` 组均 `not_run/private_config_absent`；浏览器输出 `provider=controlled_http_not_supplier`。

## 5. 缺陷与建议（均非阻塞）

| ID | 等级 | 用户/交付影响 | 事实与复现 | 定位 | 状态/建议 |
|---|---|---|---|---|---|
| QA-01 | P3 | 不影响用户；降低 AC-4.2 证据强度 | 候选自带 `TestKeyAvailabilityMatchesGateway` 用 `/v1/chat/completions` + `alpha` 探针；该 fixture Key 只授权 `voice`，active 时也 403（`qa-key-probe-diagnostic.log`：active chat 403 / models 200；paused chat 403 / models 403），故 tenant_paused 的 403 断言不能区分错误实现 | `internal/relay/key_availability_test.go:70-90` | QA 已用 `GET /v1/models` 独立复核全部状态（`qa-key-consistency.log`）；建议把持久用例的探针改为 active 可成功的入口，或给 fixture Key 授予 chat 模型 |
| QA-02 | P3 | 不影响用户；语音来源回归资产偏薄 | 设计 §3.2.3 要求的 `TestSpeechVoiceSourceComesFromCapabilityProjection` 未新增；普通合成“无 voice_source”没有直接断言（复刻/设计已断言 `cloned`/`designed`） | `internal/relay/speech_store.go::enrichSpeechRows`、`console_operation_type_test.go` | 建议补充普通合成/复刻/设计/复刻创建四行来源矩阵断言 |
| QA-03 | P3 | 不影响用户；浏览器级状态断言未在固定门禁执行 | `make verify-change` 只跑 `browser-console-quick`，未执行 `tests/browser/journeys.mjs` J01–J07（含 J03 `data-key-availability` 与 `key-states`）；全量 `make browser` 未选 | `tests/change-rules.json`、`tests/browser/main.go` | QA 已用三视口真实旅程 + 临时 React 列表用例补验；建议把 J03 或等价断言纳入固定回归 |
| QA-04 | P3 | 性能门槛未在候选复测 | 改动触及 `beginAttempt` 热路径；代码未新增查询、未改锁粒度/事务形状，但未重跑 `perf-sustained`（#192 证据保留） | `Makefile: perf-sustained`、`tests/latency-experiment` | 若发布门槛要求热路径同口径证据，建议宿主补跑一次 sustained；当前残余风险低 |

**观察（不计缺陷）**：开发交付的 before/after 截图中有 4 对字节完全相同（overview-nav-390/1440、after-model-protocol-390/1280），与“这些视图本无可见变化、渲染确定性”一致；但仅凭文件无法证明来自两次不同构建。QA 已用自己的候选浏览器运行独立取证（`qa-browser-console-*.png`），结论不依赖该 4 对截图。

## 6. engineering-v3 五子项同口径证据（不估分）

历史基线（原报告，仅记录）：基础工程验证 5.00 / 职责与状态归属 6.25 / 依赖与封装 10.00 / 复用与变更影响 15.00 / 协议与失败路径测试 6.25，总分 42.50（权重 10/25/20/20/25）。

| 分项 | 基线（历史） | 候选实际执行 | 测试结果 | 未完成项/缺项 |
|---|---:|---|---|---|
| 基础工程验证（10） | 5.00 | format-check、lint、go mod verify、vet、build；tsc；vitest 216；浏览器三视口；`-race` 全包；迁移/备份用例 | 全部通过；0 FAIL / 0 race | `perf-sustained` 未在候选重跑（QA-04）；全量 `make browser`（migration+J01–J07）未在固定回归执行 |
| 职责与状态归属（25） | 6.25 | F2 语音 facts/decision 拆分 + 来源组合；F4 availability 单一谓词；F6 scope reducer；对应 Go/React 用例 | PASS（含 QA 补验 Key 全状态与 React 渲染） | 候选自带的 tenant_paused 探针不具区分力（QA-01，已独立复核） |
| 依赖与封装（20） | 10.00 | `internal/routingpolicy` 无 DB/HTTP；`requests` 公开入口；archcheck conformant；AST/module 负向夹具 | PASS；真实源码 0 违规，合成违规逐条失败 | 无 |
| 复用与变更影响（20） | 15.00 | 来源/延迟统一 `shared/format.ts`；Key 文案统一；请求详情/导出迁出编辑器；三视口真实旅程 | PASS；216 项组件测试；旅程通过 | 未做概览与模型页两页 DOM 对比断言（共享函数 + 架构守卫替代） |
| 协议与失败路径测试（25） | 6.25 | 路由写失败原子性；定价拒绝矩阵/写失败；语音读取失败；并发/SSE；Embeddings/账务/重启既有用例 | PASS；0 race；受控上游明确标注 | 真实供应商 Not Run（本单范围）；普通合成 voice_source 缺直接断言（QA-02） |

**不估分**：本报告只记录可核对证据，不以单个 PR 的增量架构审查结果代替整仓评分，也不沿用 42.50 作为当前分数。

## 7. 未执行与环境限制

1. **本机会话禁止本地端口监听**：`TestRouteDecisionWriteFailureIsAtomic` 等依赖 `httptest` 真实监听的用例无法在本会话复跑（`bind: operation not permitted`）。同版宿主回执已 PASS；本报告据宿主回执 + 代码检查（单事务）判定。
2. **全量浏览器门禁未在固定回归执行**：J01–J07 未跑；QA 用项目浏览器 quick 三视口 + 临时 React 列表用例补验（QA-03）。
3. **持续负载实验未重跑**：`perf-sustained` 未在候选执行；#192 证据保留（QA-04）。
4. **真实供应商**：6 个 `real-*-private` 组均 `not_run/private_config_absent`，不作为通过证据。
5. **F5**：按 AC-5.3 保持“未复现（待复现）”，未标“已修”。

## 8. 环境恢复与质量趋势

- **环境恢复**：临时 React 用例已移出 `web/tests/`，临时 Go 文件已移出模块目录（归档为 `.txt`），工作树重算仍为 351 files / `5696d3cc…`，与固定回归同版；`test-results/qa-20261206T0428/` 保留本轮临时文件；未改数据库、未触真实上游、未提交。
- **质量趋势**：相对历史 42.50 基线，本候选在职责边界（F1/F2/F3/F9）与用户状态一致性（F4/F6/F7/F8）上均有可执行契约和定向用例，属**提升**；固定回归与架构审查同版全绿。遗留风险集中在证据模态（浏览器全量、性能复测）与两处测试断言强度，不在产品行为。

## 9. Go / No-Go

- 无 P0/P1 缺陷；强制门禁同版通过；核心用户结果（Key 状态/调用一致、路由原子性、语音/定价不变、媒体读回未复现、控制台隔离、详情/导出/试听、来源/延迟一致）已用两类以上证据核对。
- **结论：Go with known non-blocking issues**。P3 建议由研发按计划加固（QA-01/02/03/04），不阻塞本候选进入 `qa_check`；F5 保持“待复现”，若后续复现应按 AC-5.2 修复。

## 10. 证据索引（本目录相对路径）

| 证据 | 内容 |
|---|---|
| `evidence/candidate-lock.txt` | 候选/基线/分支/源清单哈希/同版快照 |
| `evidence/regression-receipt-extract.txt` | 固定回归组、退出码、PASS/FAIL/race、关键用例、真实组状态、浏览器阶段 |
| `evidence/architecture-check.log` | `make architecture-check` conformant |
| `evidence/qa-focused-go-tests.log` | 路由策略/架构夹具/定向 relay 用例 |
| `evidence/qa-frontend.log` | tsc + vitest 216 项 |
| `evidence/qa-format-vet.log` | format-check + vet |
| `evidence/qa-browser-run.txt` | QA 独立三视口真实浏览器旅程 |
| `evidence/qa-browser-console-390.png` / `-1280.png` / `-1440.png` | QA 候选浏览器截图（Keys 页，脱敏受控数据） |
| `evidence/qa-key-availability-ui.log` | QA 临时 React 列表用例（9 种可用性状态） |
| `evidence/qa-key-consistency.log` | QA 临时 Go 用例（全生命周期含轮换结束，真实 200/401/403） |
| `evidence/qa-key-probe-diagnostic.log` | 候选自带 tenant_paused 探针不具区分力的诊断 |
| `evidence/qa-temp-keys-availability.test.tsx.txt` | 临时 React 用例源码；复跑时恢复为 `web/tests/qa-temp-keys-availability.test.tsx` |
| `evidence/qa-temp-key-consistency.go.txt` | 临时 Go 用例源码；复跑时恢复为 `internal/relay/qa_temp_key_consistency_test.go`（`go test -overlay`） |
| `evidence/qa-temp-key-probe-diagnostic.go.txt` | 诊断用例源码；恢复为 `internal/relay/qa_temp_diag_test.go` |
| `evidence/qa-temp-rotation-end.go.txt` | 轮换结束初版用例（已被一致性用例覆盖，保留过程） |

固定回归原始回执：`test-results/verification/20261206T035107Z-1457034778/{state.json,verify.log}`（仓库内 Git 忽略目录，本轮未改动）。
