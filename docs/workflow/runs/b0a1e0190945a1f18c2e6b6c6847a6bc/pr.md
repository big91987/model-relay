# 【产品修复】拆清路由、语音、定价职责，统一 Key 状态与控制台显示口径

此前扩展渠道、改价格或维护控制台时，开发者要同时改 HTTP 入口、SQL 事务和另一项能力的表；Key 列表的状态由前端再推导一次，可能与真实调用结果不一致。现在路由、语音、定价各自有明确的职责边界和唯一持久化入口，Key 的可用状态与理由由服务端同一谓词给出、列表与真实调用一致，模型来源/延迟在概览与模型页使用同一规则；既有 API、错误码、账务、事务与旧库升级行为保持不变。

Closes #201

## 改了什么

九项复评发现（F1–F9）在 `795b71a` 上逐项核对后处理如下；外部契约唯一增量是 Key 列表项新增只读字段 `availability`。

| 项 | 改动 | 关键位置 |
|---|---|---|
| F1 路由决策与记录 | 选路计算收敛为纯策略包（不导入 `database/sql`/`net/http`）；决策、选择证据与 `dispatching` 尝试行改由单一事务的 `recordRouteAttempt` 原子写入；`beginAttempt` 只装载事实并调用策略 | `internal/routingpolicy/policy.go`、`internal/relay/routing.go`、`internal/relay/routing_attempt_store.go` |
| F2 语音授权与复刻来源 | 语音授权/候选/价格事实由同一准入事务上的显式存储操作读取；策略层只做纯判定（无 SQL）；共享日志通过复刻/设计能力投影组合 `voice_source`，不再直接查 `speech_clone_jobs` | `internal/relay/speech_store.go`、`speech_policy.go`、`speech_clone_store.go` |
| F3 定价发布 | 报价完整性、生效时间、幂等、租户费率一致性、费率范围与原子写入集中在 `publishPrices`；HTTP handler 只解析输入、调用操作并映射响应 | `internal/relay/pricing_publish.go`、`console_api.go`、`console_keys.go` |
| F4 Key 可用状态与理由 | `ControlledKey.Availability` 与 `Usable` 同源（`revoked → disabled → no_live_generation → expired → tenant_paused → rotation_grace → active`）；前端只映射服务端值，缺字段显示“未知”；`keys.tsx` 输出 `data-key-availability` | `internal/relay/console_keys.go`、`web/src/features/keys.tsx`、`web/src/shared/format.ts` |
| F5 媒体页写后读回 | 在基线与候选均未复现“写已确认但读回未完成”的症状，登记为**未复现（待复现）**；仅集中读回契约（`usePageReadback` + revision 结算），轮询节拍不变（视频/异步 10s、复刻/设计 2s） | `web/src/shared/pageReadback.ts`、`web/src/app/App.tsx`、`web/tests/page-readback.test.tsx` |
| F6 控制台状态与刷新 | 登录/退出/切租户/页面/读回状态收敛到 `scopeReducer`，`App.tsx` 以 `useReducer` 为唯一写入入口；迟到响应按目标 revision 结算，旧闭包被丢弃；epoch/Abort 保留 | `web/src/app/scope.ts`、`web/src/app/App.tsx`、`web/tests/app-scope.test.ts` |
| F7 页面职责 | 请求详情与导出迁到 `web/src/requests/`（唯一公开入口 `index.ts`）；共享编辑器只保留跨页编辑动作；权限、脱敏、空结果/错误文案原样 | `web/src/requests/*`、`web/src/features/editors.tsx` |
| F8 显示复用 | 模型来源与延迟统一为 `modelSourcesText`/`modelLatencyText`，概览与模型页删除本地实现；未知/缺省来源、无样本文案一致 | `web/src/shared/format.ts`、`web/src/features/overview.tsx`、`models.tsx` |
| F9 边界可验证 | `architecture.json` 新增 `routing-policy`、`console-request-read` 模块与四项 `review_checks`；新增 `go/ast` ownership 契约用例、前端边界用例、独立 `go.mod` 的 archcheck 正/负夹具；`tests/change-rules.json` 新增 `go-routing-policy`、`go-tests-architecture` 组 | `architecture.json`、`internal/relay/ownership_contract_test.go`、`tests/architecture/`、`web/tests/architecture.test.ts`、`tests/change-rules.json` |

外部行为说明：API 路径/方法/状态码/错误码、SSE 终态、鉴权与租户隔离、预算预留/结算/待核/账单/导出、媒体同步/流式/异步/复刻/设计、幂等语义均未改变；无 schema 变更（schema 13），无迁移。设计、需求、实现与 QA 记录见 [design.md](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/design.md)、[requirements.md](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/requirements.md)、[implementation.md](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/implementation.md)、[QA 验收报告](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/qa/execution-8/acceptance.md)。

## 如何验证

### 复现步骤

环境：Go 1.27.4、Node 26.13.0、Chromium 147（前端依赖已锁定）。固定入口为项目自有 `make verify-change`，使用隔离临时目录与临时端口，受控 loopback 上游，不触真实供应商。

```sh
git switch workflow/b0a1e0190945a1f18c2e6b6c6847a6bc
make verify-change        # 按改动选测并执行固定回归（4 组）
make architecture-check   # 架构契约（archcheck 0.4.1）
make browser              # 可选：全量真实服务浏览器旅程（J01–J07）
```

用户可见路径（真实 Go 服务 + 受控上游）：

1. 进入 **API Keys**，逐项核对状态/理由与真实调用：停用、撤销、过期、轮换过渡、轮换结束、租户暂停；同一 Key 在列表显示不可用时，调用应返回对应的 401 或 403 `tenant_paused`。
2. 进入 **模型托管** 与 **工作台**，核对同一模型的来源与延迟文案（未知来源、缺省来源、无样本）。
3. 进入 **视频任务 / 语音合成**，提交任务并刷新列表，确认最终行是已更新事实、任务轮询继续、无“读取失败/未完成”残留。

### 实际执行结果（同一候选）

候选锁定：基线 `795b71a`，分支 `workflow/b0a1e0190945a1f18c2e6b6c6847a6bc`，工作树 `working_tree_sha256=5696d3cc…`（351 files）；自动化回归、增量架构审查与 QA 三方同版，QA 重算源哈希未变。

| 组 | 命令 | 退出码 | 结果 |
|---|---|---|---|
| full-quick | `make verify-quick-gates`（format、lint、vet、build、tsc、vitest、browser-console-quick） | 0 | 通过；vitest 216 项、32 个文件；浏览器 1280/1440/390 全部 passed |
| go-routing-policy | `go test -race -count=1 ./internal/routingpolicy` | 0 | 通过 |
| go-tests-architecture | `go test -race -count=1 ./tests/architecture` | 0 | 通过（违规夹具退出 1、合规夹具退出 0） |
| go-relay | `go test -race -count=1 -timeout=0 ./internal/relay -parallel=4` | 0 | 通过（约 1016s，含真实 HTTP/并发/SSE/迁移/备份） |

汇总：`966` PASS 行（含顶层用例与子用例，未拆分为独立顶层计数）、`0` FAIL、`0` DATA RACE、`1` SKIP（`TestConsoleClockRecoveryWorker`）。真实供应商 6 组均 `not_run / private_config_absent`，不作为通过证据。原始回执：[regression-receipt-extract.txt](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/qa/execution-8/evidence/regression-receipt-extract.txt)。

独立 QA 在同一候选上的补验：

- `tsc --noEmit`、`vitest run` 216 项、format/vet/build、`internal/routingpolicy` 与 `tests/architecture` 全部通过（[qa-frontend.log](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/qa/execution-8/evidence/qa-frontend.log)、[qa-format-vet.log](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/qa/execution-8/evidence/qa-format-vet.log)）。
- 10 个不依赖端口监听的定向 relay 用例（路由所有权、语音 facts/decision、定价发布、Key 可用性）通过（[qa-focused-go-tests.log](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/qa/execution-8/evidence/qa-focused-go-tests.log)）。
- Key 全生命周期独立复核（含轮换结束：旧凭证 401、新凭证 200；active 200、tenant_paused 403）与 React 列表 9 种可用性状态渲染（[qa-key-consistency.log](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/qa/execution-8/evidence/qa-key-consistency.log)、[qa-key-availability-ui.log](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/qa/execution-8/evidence/qa-key-availability-ui.log)）。
- QA 独立运行项目浏览器旅程，覆盖 1280/1440/390 三视口；十二页、视频/语音/复刻/设计全链路、详情/导出/试听均 passed（[qa-browser-run.txt](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/qa/execution-8/evidence/qa-browser-run.txt)）。
- 架构：`make architecture-check` 独立复跑 `status=conformant`（snapshot `92bbe91a…`）；增量架构审查候选 `9911dade…`，0 findings / 0 regressions / 0 advisories，**不代替**整仓评分（[architecture-check.log](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/qa/execution-8/evidence/architecture-check.log)）。

### 九项发现逐项结果（QA 在候选上核对）

| 项 | 结论 | 依据摘要 |
|---|---|---|
| F1 路由决策与记录 | 已修 | `routingpolicy.Select` 只消费事实；AST 守卫无决策写入/`BeginTx`；`TestRouteDecisionWriteFailureIsAtomic` 断言 503、上游 0 次、三类行 0 行；并发与 SSE 用例 PASS |
| F2 语音授权与复刻来源 | 已修 | 事实读取在准入事务内、策略无 SQL；`voice_source` 由能力投影组合；拒绝矩阵与复刻/设计旅程 PASS |
| F3 定价发布 | 已修 | 拒绝矩阵逐项断言零部分写入；写失败 503 无残行；201 → 200 `already_applied` |
| F4 Key 可用状态与理由 | 已修 | 服务端单一谓词；列表与真实调用一致（QA 全状态复核） |
| F5 媒体页写后读回 | **未复现（待复现）** | 基线与候选同场景均未见“读回未完成/旧行残留”；未标“已修”，步骤与截图保留 |
| F6 控制台状态与刷新 | 已修 | `scopeReducer` 唯一写入入口；旧 revision/退出/切租户迟到响应被丢弃；重复提交单次派发 |
| F7 页面职责 | 已修 | 详情/导出迁出编辑器；真实旅程详情、CSV 导出、音视频播放/下载 PASS |
| F8 显示复用 | 已修 | 两页共用 `format.ts`；未知/缺省/无样本边界用例 PASS |
| F9 边界可验证 | 已修 | 契约 + 负向夹具可失败；`make architecture-check` conformant；选测已登记并实际执行 |

## 改动前后

页面布局与文案在受控场景下保持不变（本次是保持外部行为的边界整改）；截图差异为运行时间戳、行顺序与底部状态栏位置。版本：改前 `795b71a`；改后为候选工作树（`working_tree_sha256=5696d3cc…`，待本分支提交后对应同一快照）。主题均为“跟随系统”，实际渲染为浅色。测试数据：受控 loopback 上游（`controlled_http_not_supplier`）、fixture 租户 `Team 1280`、schema 13、合成 Key/任务数据；截图已脱敏，不含凭据。

| 场景（视口） | 改前 `795b71a` | 改后（候选） |
|---|---|---|
| 工作台概览（390） | ![改前·概览 390](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-overview-nav-390.png?raw=true) | ![改后·概览 390](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-overview-nav-390.png?raw=true) |
| 工作台概览（1280） | ![改前·概览 1280](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-overview-nav-1280.png?raw=true) | ![改后·概览 1280](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-overview-nav-1280.png?raw=true) |
| 工作台概览（1440） | ![改前·概览 1440](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-overview-nav-1440.png?raw=true) | ![改后·概览 1440](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-overview-nav-1440.png?raw=true) |
| 模型托管·来源/延迟（390） | ![改前·模型 390](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-after-model-protocol-390.png?raw=true) | ![改后·模型 390](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-after-model-protocol-390.png?raw=true) |
| 模型托管·来源/延迟（1280） | ![改前·模型 1280](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-after-model-protocol-1280.png?raw=true) | ![改后·模型 1280](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-after-model-protocol-1280.png?raw=true) |
| 模型托管·来源/延迟（1440） | ![改前·模型 1440](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-after-model-protocol-1440.png?raw=true) | ![改后·模型 1440](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-after-model-protocol-1440.png?raw=true) |
| 视频任务·列表（390） | ![改前·视频 390](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-videos-390.png?raw=true) | ![改后·视频 390](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-videos-390.png?raw=true) |
| 视频任务·列表（1280） | ![改前·视频 1280](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-videos-1280.png?raw=true) | ![改后·视频 1280](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-videos-1280.png?raw=true) |
| 视频任务·列表（1440） | ![改前·视频 1440](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-videos-1440.png?raw=true) | ![改后·视频 1440](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-videos-1440.png?raw=true) |
| 语音合成·写后读回（390） | ![改前·语音 390](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-speech-form-390.png?raw=true) | ![改后·语音 390](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-speech-form-390.png?raw=true) |
| 语音合成·写后读回（1280） | ![改前·语音 1280](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-speech-form-1280.png?raw=true) | ![改后·语音 1280](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-speech-form-1280.png?raw=true) |
| 语音合成·写后读回（1440） | ![改前·语音 1440](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-speech-form-1440.png?raw=true) | ![改后·语音 1440](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-speech-form-1440.png?raw=true) |
| API Keys·状态列（390） | ![改前·Keys 390](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-console-390.png?raw=true) | ![改后·Keys 390](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-console-390.png?raw=true) |
| API Keys·状态列（1280） | ![改前·Keys 1280](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-console-1280.png?raw=true) | ![改后·Keys 1280](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-console-1280.png?raw=true) |
| API Keys·状态列（1440） | ![改前·Keys 1440](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/before-console-1440.png?raw=true) | ![改后·Keys 1440](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/development/evidence/after-console-1440.png?raw=true) |

QA 核对说明：QA 抽查了上述研发截图，并用自己的候选浏览器运行独立取证；概览 390/1440 与模型页 390/1280 四对截图字节相同，与“这些视图本无可见变化、渲染确定性”一致，QA 结论不依赖这四对图。QA 独立捕获的候选 Keys 页（含 已撤销/已启用/过渡中 行，真实 Go 服务生成）如下：

| 视口 1280 | 视口 1440 | 视口 390 |
|---|---|---|
| ![QA 候选 1280](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/qa/execution-8/evidence/qa-browser-console-1280.png?raw=true) | ![QA 候选 1440](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/qa/execution-8/evidence/qa-browser-console-1440.png?raw=true) | ![QA 候选 390](https://github.com/big91987/model-relay/blob/workflow/b0a1e0190945a1f18c2e6b6c6847a6bc/docs/workflow/runs/b0a1e0190945a1f18c2e6b6c6847a6bc/qa/execution-8/evidence/qa-browser-console-390.png?raw=true) |

## 说明与限制

- **F5 仍为“待复现”**：基线与候选在视频、同步/流式语音、后台长文本、复刻、设计入口均未出现“写入已确认但读回未完成/读取失败/旧行残留”，按 AC-5.3 不标“已修”；已集中读回契约并保留步骤与截图。若后续在宿主复现，应按 AC-5.2 补页面级修复与证据。
- **四项 P3 非阻塞建议**（QA 记录，均不影响用户结果）：QA-01 候选自带 `TestKeyAvailabilityMatchesGateway` 的 `tenant_paused` 探针走 chat 端点、fixture Key 只授权 speech，active 时亦 403，断言不具区分力（QA 已用 `GET /v1/models` 复核真实行为）；QA-02 设计要求的独立 voice-source 用例未加，普通合成“无 `voice_source`”无直接断言；QA-03 固定回归只跑 console quick，未执行 `tests/browser/journeys.mjs` J01–J07（含 J03 `data-key-availability`），QA 以 React 列表用例 + 三视口旅程补足；QA-04 未在候选重跑 `perf-sustained`（#192 证据保留，代码未新增查询/锁变化）。
- **未执行项**：真实付费供应商 6 组均 Not Run（`private_config_absent`）；候选未重跑持续负载实验；全量 `make browser`（migration + J01–J07）未纳入固定回归。开发会话禁止本地端口监听，依赖 `httptest` 的原子性/真实 HTTP 用例由宿主回归回执覆盖，不是断言失败。
- **评分口径**：本单未出具新版 engineering-v3 整仓评分。历史 `42.50/100`（版本 `0b1e810`）只作基线记录；增量架构审查（0 findings/0 regressions）不能代替整仓评分。证据不全的分项在 QA 报告中记缺项，不估分。
- **无迁移**：schema 保持 13；旧库升级/备份/重复迁移用例在 `go-relay` 全包中通过。#186–#192 及 #196 的既有修复与测试保留，未删除或弱化。
- **待合并**：本分支尚未合并；PR 创建不代表验证或合入完成，合并由维护者按既有授权处理。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
