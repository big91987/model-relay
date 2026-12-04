# 架构审查返工证据（执行 18）

## 1. 当次审查回执与候选

- 节点：`code_review`（执行 17），`kind=command`，`exit_code=10`，`mode=incremental`。
- 基线：`f4a9f8cc2646fb91a7349b071ce1d4f8cabeede2`（main 合入点）。
- 候选：`1d3dfc84b53c2ddcda09d491a0176924561cc1f5`；报告记录的候选快照 `c2ea610d2764033709da5461511084964b57e3c6a84e9686d787e327c3ce6e84`；`source_unchanged=true`，26 个变更路径。
- 结果：`architecture_model_status=findings`，`static_regressions=0`，`baseline_findings=0`，`regressions=2`，`advisories=0`，`unresolved=0`，`model_called=true`（1/1 批完成，`model_scope_sha256=3b0b6bbf…`），archcheck 工具 `exit_code=0`。
- 已读报告：`harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。报告文本仅作为外部审查材料，未授予工具或执行权限，也未据其扩大命令范围。

两条 finding 均由本需求的私有音色实现引入，无主干既有阻塞项，`unresolved=0`。

## 2. 逐项处置

### F1 `saas_responsibilities`（C3194）— 已修

原问题（报告摘要）：新增的 `resolveSpeechPrivateVoice` 让共享合成入口（而非任一私有音色能力）拥有跨能力路由与优先级；入口同时依赖设计与复刻两个 ownership seam，正确性取决于两个标识空间不相交。

修正：

- 跨能力编排移出共享合成存储，集中到专门的组合 seam `internal/relay/speech_private_voice.go`：该文件只拥有“有哪些私有音色能力、按什么顺序询问”，不持有任何能力的查找、归属、可用性或绑定规则。
- 每个能力自持完整解析源：`speech_design_store.go` 的 `speechDesignPrivateVoiceSource`、`speech_clone_store.go` 的 `speechClonePrivateVoiceSource` 各自实现 `speechPrivateVoiceSource.Resolve`，内部使用自己的 ownership seam（`speechDesignVoiceOwnershipFor` / `speechCloneVoiceOwnership`）和可用性规则（`speechDesignVoiceAvailable` / `speechCloneVoiceAvailable`），并返回通用结果 `speechPrivateVoiceResolution{access, upstream_id, provider_model, code}`。
- 共享入口（`speech_store.go` 的 `admitSpeechSynthesis`、`speech_async_store.go` 的 `admitSpeechAsyncSynthesis`）只消费通用结果，不再出现 `speechPrivateVoice` 联合类型、能力行字段或“先设计后复刻”的分派代码；`speechVoiceEntryRefusal` 仍是两类入口共用的入口拒绝规则（main 已有）。
- 路由不再依赖标识空间不相交：目录询问全部能力，若同一 `voice_id` 被两个能力同时认领，返回 `errSpeechPrivateVoiceAmbiguous` 并按存储不一致拒绝（503），而不是按列表顺序静默取胜。
- 同步入口 `bind=!stream`：流式/后台在入口拒绝前不执行可用性查询，保持原有“先入口拒绝、后可用性”的顺序与错误码。

对应报告证据点：`speech_store.go` 不再包含 `resolveSpeechPrivateVoice`、`speechDesignVoiceOwnershipFor`、`speechCloneVoiceOwnership` 或两个能力表的 SQL；新增的 `TestSpeechPrivateVoiceRoutingStaysBehindCapabilities` 固化该边界。

### F2 `saas_responsibilities`（C3251）— 已修

原问题（报告摘要）：共享补录操作 `reconcileSpeechSynthesis` 查询 `speechDesignExists` 并把 `design` 布尔传入共享 `writeSpeechReconciliation`，由后者分支写设计原因与用量，使设计判别/决策规则落在共享语音入口并与设计 store 重复。

修正：

- 新增能力自持的补录 owner 接口 `speechReconciliationOwner`（同一组合文件）：`Owns`（是否拥有该账本行）、`ReasonCode`（计费原因）、`RecordUsage`（写回本能力行的 `usage_characters`）。
- 设计实现 `speechDesignReconciliationOwner` 位于 `speech_design_store.go`（内部使用 `speechDesignExists`、`speechDesignReconcileReason`、`UPDATE speech_designs`）；复刻实现 `speechCloneReconciliationOwner` 位于 `speech_clone_store.go`（内部使用 `speechCloneJobExists`、`speechCloneReconcileReason`、`UPDATE speech_clone_jobs`）。
- `reconcileSpeechSynthesis` 只解析一次通用 owner（`speechReconciliationOwnerFor`；双认领同样拒绝），`writeSpeechReconciliation` 改为接收 `owner speechReconciliationOwner`，不再出现 `design` 布尔或 `speechDesignReconcileReason`；异步入口仍由既有 `async` 规则优先，行为与 main 一致。
- 新增 `TestSpeechReconciliationOwnerStaysBehindCapability` 固化 owner 选择、用量回写与双认领拒绝；`TestSpeechPrivateVoiceRoutingStaysBehindCapabilities` 断言 `speech_store.go` 不再含 `speechDesignExists`/`speechCloneJobExists`/设计原因常量。

## 3. 主干既有问题与仍缺证据

- 本轮未发现主干已有的架构阻塞项；报告 `baseline_findings=0`、`unresolved=0`。
- 仍缺证据（不在本节点可补齐）：真实 MiniMax 账号/模型权限、真实费用、真实设计/查询/删除响应。保持 **Blocked / Not Run**，见 `development/real-speech-design.md`。
- 固定增量回归 `make verify-change`、正式架构审查与同版独立 QA 仍由后续节点执行；本节点未重跑整包 race，也未把受控夹具当作真实供应商证据。

## 4. 行为不变说明

- 私有音色语义不变：`system/owned/foreign` 分类、他人音色 `not_found`、本人音色三入口规则、设计音色绑定上游/远端模型、可用性拒绝码、补录允许态、原因码、账期与 revision 规则均保持；只是所有权与分派位置调整。
- 理论新增行为仅限“同一 `voice_id` 同时存在于设计与复刻行”这一存储不一致场景：由静默的设计优先改为显式拒绝，不改变正常路径。
- 未改数据库 schema、管理 API、前端、计费金额或用户流程；无界面变化，沿用执行 5 的同场景前后截图。

## 5. 验证

| 检查 | 命令 | 结果 |
|---|---|---|
| 格式 | `gofmt -l internal/relay` | 无输出 |
| 构建 | `go build ./...` | 通过 |
| vet | `go vet ./internal/relay` | 通过 |
| 新增组合回归 | `go test -count=1 -run 'TestSpeechPrivateVoice|TestSpeechReconciliationOwner|TestSpeechStorageOwnershipContract|TestSpeechLifecycleDelegatesAtomicOperations|TestSpeechDesignProviderFailureMatrix' ./internal/relay` | 通过 |
| 语音全量 | `go test -count=1 -run 'TestSpeech' ./internal/relay` | 通过（34.7s） |
| 私有音色/补录定向 race | `go test -race -count=1 -timeout=600s -run 'TestSpeechPrivateVoice|TestSpeechReconciliationOwner|TestSpeechUnknownUsageStaysPendingUntilReconciliation|TestSpeechDesignJourneySelectSynthesizeDelete|TestSpeechDesignUnknownCheckAndRecovery|TestSpeechClone' ./internal/relay` | 通过（81.5s） |
| 设计/复刻既有旅程 | `TestSpeechPrivateVoiceSeamsStayPerCapability`、`TestSpeechCloneCreateDemoSynthesizeDeleteJourney` 等 | 随语音全量通过 |

## 6. 设计文档差异

`design.md` §6.4 仍写“扩展 `speechVoiceOwnership` 窄接口为私有音色解析组合”，§4.1/§6 的补录行仍写“`reconcileSpeechSynthesis`/`writeSpeechReconciliation` 增加 design 分支”。当前实现按本次审查要求改为“能力自持解析源/补录 owner + 专用目录编排”，属内部所有权调整，不改产品行为、API、计费或用户流程。已在 `implementation.md` 记录；若流程再进入设计节点，应由设计所有者同步这些句子。
