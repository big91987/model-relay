# 架构审查返工证据（第 4 轮）

- Run：`3b656f638c9b1c72f1ce6ca8b727c201`；节点 development；执行 28；日期 2026-12-03
- 触发：节点 `code_review` 执行 27 返回非零（exit 10，架构模型审查有发现）
- 基线：main `4fa636bc54aedffe5795f421e320f30bda75dde1`
- 审查候选：`aa4fd98a99e7fde8741bc83d5681a13646f48b02`（本地不可变审查快照 "Local immutable review candidate"）
- 本轮结论：5 条 regression 均可在本需求内收敛；已按操作级原子存储、单一运行时组件、单一规则 owner 完成结构返工并新增/更新持久回归。模型复审仍需平台 `code_review` 在返工后的候选上重跑。

## 1. 审查回执与报告核对

| 项 | 实际值 |
|---|---|
| exit_code | 10 |
| architecture_model_status | findings |
| review_mode | incremental |
| changed_paths | 38 |
| baseline_findings | 0（主干无同类既有 finding） |
| regressions | 5 |
| advisories / unresolved | 0 / 0 |
| static rules（archcheck） | exit 0，`static_regressions=0` |
| source_unchanged | true |
| model_called | true（1/1 batch） |
| source_inventory_sha256 | `54f20366fbd3862552cd6bb0a89de993dd12d3d94eddf5c660593dee656c8e64` |
| report_files.archcheck | `harness-output/architecture/latest-report.json` |
| report_files.comparison | `harness-output/architecture-disposition.json` |

已核对 `architecture-disposition.json`：`base_snapshot=916c906c…`、`candidate_snapshot=321eb658…`、38 个 changed paths、`static_regressions=0`、`findings` 5 条（`saas_responsibilities`、`gateway_request_lifecycle`、`state_ownership` worsened、`business_rule_ownership`、`frontend_features`）与回执 `regressions=5` 一致，`unresolved=0`。本轮在本地运行 `make architecture-check` 校验静态规则时重新生成了 `latest-report.json`（静态报告）；模型 finding 原文仍完整保留在 `architecture-disposition.json`（30,801 bytes），下面逐条引用其 change ids 与证据路径。

原始批次响应还包含 5 条模型观察：`gateway_upstream_separation`、`business_rule_ownership`（`kindRateUnit` 重复）、`state_ownership`（结算金额跨 owner）、`frontend_features`（头名落到 feature）、`module_responsibilities`（事务顺序在 use case）。其中 3 条与 disposition 的 5 条重叠，`kindRateUnit`、结算金额与事务顺序 3 条已在本轮一并收敛；`gateway_upstream_separation` 见 §4 保留说明。

## 2. 逐项说明与处置

### F1 `saas_responsibilities`（new_or_extended）

- 审查要点：`synthesizeSpeech` 自己按 `startSpeechRequest → admitCharacterReservation → insertSpeechPrice → claimGenerationOperation` 的手工顺序编排共享计费表写入，补录也在 lifecycle 里协调 `billPeriodClosed`、`speechAdmissionRates`、`speechChargeAmountsFor`、`writeSpeechReconciliation`，等于在 token 的 `admitWith`/`settleAdmission` 之外定义了第二套结算管线。
- 归属：本需求新增代码引入（`baseline_findings=0`）；不是主干既有缺陷。
- 处置：
  - `speech_store.go` 新增操作级原子入口 `admitSpeechSynthesis`：在同一事务内完成授权/候选、校验、价格解析、请求与 speech 行、共享受理 `admitCharacterReservation`、费率快照和 Key 级幂等声明；`readBackSpeechClaim` 持有并发首提交失败后的独立只读回读。
  - 结算移入存储操作 `settleSpeechSynthesis`；补录移入 `reconcileSpeechSynthesis`；音频读取移入 `loadSpeechAudio`（含账本可见性）。
  - `speech_lifecycle.go` 只保留授权顺序、厂商调用与结果映射，不再出现 `Store.DB.Begin()`、`transaction.Exec` 或计费表写入。
- 邻近行为：授权→校验→价格→幂等→受理→快照→声明的顺序不变；并发首提交仍只调用一次供应商；幂等重放仍返回同一 Request ID。
- 持久回归：`TestSpeechLifecycleDelegatesAtomicOperations` 要求 lifecycle 调用 `admitSpeechSynthesis(`/`settleSpeechSynthesis(` 且不含事务/SQL 标记；`TestSpeechStorageOwnershipContract` 仍限制 speech 表语句只在 `speech_store.go`/`speech_schema.go`。

### F2 `gateway_request_lifecycle`（new_or_extended）

- 审查要点：speech 写路径依赖三个独立 Begin/Rollback，claim 冲突时再开只读事务，deferred rollback 由局部 `committed` 标志守护；token 网关的 attempt 生命周期是单一 owner，speech 引入平行生命周期，且“claim 已写、后续 admission/price 报错”的路径未被静态证明一致。
- 归属：本需求新增代码引入。事实核对：旧实现的顺序是 admission/price 在 claim 之前，commit 失败会整体回滚，claim 不会单独残留；但“事务顺序写在 use case 内”的观感与第二次读过事务确实存在。
- 处置：
  - 事务边界全部移入 `speech_store.go` 的操作级函数（`admitSpeechSynthesis` 单事务提交，`settleSpeechSynthesis` 单结算事务，`reconcileSpeechSynthesis` 单补录事务），删除 lifecycle 内的 `committed` 标志与手工 rollback。
  - 并发 claim 冲突的回读收敛为 `readBackSpeechClaim`，与新请求 admission 同处存储 owner，不再由 use case 重开事务。
  - lifecycle 只保留一次厂商调用（严格在事务外、`context.WithoutCancel` 绑定自身超时），与主干 `video_api.go` 创建用例同构：非路由能力在本地持有厂商 dispatch，但没有第二套受理/幂等/结算 owner。
- 邻近行为：厂商调用仍脱离客户端 context；失败仍返回 request_id；幂等冲突码与响应不变。
- 持久回归：`TestSpeechLifecycleDelegatesAtomicOperations` 断言 lifecycle 无 `Store.DB.Begin()`/`transaction.Exec`/`INSERT INTO`/`routedGenerate`/`request_attempts`；`TestSpeechStorageOwnershipContract` 断言存储语句归属。

### F3 `state_ownership`（worsened）

- 审查要点：Server 在主干已持有多组共享可变 map；候选又把 `speechRetention` 与 `voiceCache` 两个可变组件加到同一 struct，加重了不相关能力状态在全局对象上的集中。
- 归属：本需求新增代码引入；主干已有 `videoPolls videoPollWorker` 的“专用组件”先例，speech 没有沿用。
- 处置：
  - 新增 `speech_runtime.go`：`speechRuntime` 同时持有 retention 与 voice cache，是 speech 能力唯一可变运行时组件；`Server` 只保留一个 `speech speechRuntime` 字段，与 `videoPolls` 同构。
  - 删除 `server.go` 的 `speechRetention`/`voiceCache` 两个散落字段；worker/cache 内部同步不变。
- 邻近行为：清理周期默认仍由 `speechRetentionWorker.cadence()` 单点解析；音色缓存键仍为 upstream + execution_revision，鉴权失败即失效。
- 持久回归：`TestSpeechRuntimeHasOneOwner` 要求 `server.go` 只出现 `speech speechRuntime`，`speech_runtime.go` 同时持有两个子组件；`TestSpeechRetentionDefaultHasOneOwner` 仍要求构造处透传配置、worker 解析默认。

### F4 `business_rule_ownership`（new_or_extended）

- 审查要点一：`callableKindModels` 把“每 kind 可调用模型”投影放在 keys adapter，并在其中拆出 chat/speech 两个变体，授权规则脱离能力 policy。
- 审查要点二：lifecycle 内联 `len([]rune(text))`，页面另算字符数，字符计数规则两处。
- 归属：本需求新增代码引入。
- 处置：
  - 删除 `console_keys.go` 的 `callableKindModels` 与 speech 变体；`callableChatModels` 直接使用共享 `modelGrantJoin` 的 chat 谓词；speech 集合投影 `speechCallableModels` 移到 `speech_policy.go`，与 `speechAuthorizedModel` 同层共享同一 grant join。
  - 新增 `speechCharacterCount` 作为 Go 侧唯一计数规则；`validateSpeechInput` 与 admission 都调用它，lifecycle/store 不再内联 `len([]rune(...))`。
  - 前端新增共享 `shared/format.ts::characterCount`（Unicode 码点，仅展示），`speech.tsx` 使用它，不再私有 `[...text].length`；服务端 `speechCharacterCount` 仍是权威并复校验。
  - 原始批次的 `kindRateUnit` 重复同时收敛：`kindRateUnit` 从 `kindCapabilities` 派生，不再二次声明 speech 费率单位。
- 邻近行为：chat 可调用模型集合、speech 授权判定、字符上限与 emoji 计数（码点）不变；费率单位字符串不变。
- 持久回归：`TestSpeechGrantProjectionLivesWithPolicy`、`TestSpeechCharacterCountHasOneOwner`、`TestKindRateUnitDerivesFromCapabilities`；`web/tests/format.test.ts` 新增 `characterCount` 码点用例。

### F5 `frontend_features`（new_or_extended）

- 审查要点：`speech.tsx` 直接拼 `/admin/api/...` 音频 URL 并对自建路径调用 `download`；`editors.tsx` 详情同样拼 `/admin/api/...`；shared 传输改为透传任意额外头，头名 `X-Console-Key-ID` 落在 feature，业务/协议头知识分散。
- 归属：本需求新增/扩展。
- 处置：
  - `shared/api.ts` 新增 `url(path)`：feature 只传自己拥有的逻辑路径，`/admin/api` 前缀由共享传输持有；`speech.tsx` 与 `editors.tsx` 的音频 `src` 都改用它。
  - `request` 的第 5 个参数改为类型化 `RequestOptions { keyID?: string }`；共享传输把 `keyID` 转成 `X-Console-Key-ID`，头名常量只在 `shared/api.ts` 出现，feature 不再持有协议头名。
- 邻近行为：请求路径、CSRF、幂等头、下载 BLOB 与同源策略不变；页面 DOM/交互不变。
- 持久回归：`web/tests/api.test.ts` 改为“选中 Key 标识 → 声明头”与 `url()` 同源路径两条用例；`web/tests/speech.test.tsx` 断言第 5 参数为 `{ keyID }` 且播放器 `src` 仍为 `/admin/api/speech/syntheses/<id>/audio?tenant=t1`。

## 3. 持久回归与执行

| 用例 | 覆盖 | 本轮结果 |
|---|---|---|
| `TestSpeechLifecycleDelegatesAtomicOperations`（替换并扩展自 `TestSpeechLifecycleOwnsReplayPolicy`） | 原子操作在存储、replay 单 owner、结算同事务投影、lifecycle 无事务/SQL | PASS |
| `TestSpeechRuntimeHasOneOwner` | Server 单一 speech 运行时组件 | PASS |
| `TestSpeechCharacterCountHasOneOwner` | Go/TS 字符计数单一规则 | PASS |
| `TestSpeechGrantProjectionLivesWithPolicy` | speech 授权投影与授权判定同层 | PASS |
| `TestKindRateUnitDerivesFromCapabilities` | 费率单位来自唯一能力表 | PASS |
| `web/tests/api.test.ts`（2 条） | keyID 类型化选项 + `url()` | PASS |
| `web/tests/format.test.ts::characterCount` | 码点计数含 emoji | PASS |
| 既有 `TestSpeech*`（20 个顶层用例，含 11 子例权限矩阵） | 生成/试听/下载/幂等/过期重放/失败矩阵/隔离/保留/重启/补录/价格归属/结构契约 | 全部 PASS |

| 命令/工具 | 结果 |
|---|---|
| `gofmt -l cmd internal tests` | 无输出 |
| `go build ./...` | 通过 |
| `go vet ./internal/relay ./tests/errorcodes ./tests/verify ./tests/realprovider` | 通过 |
| `go test ./internal/relay -run '^TestSpeech' -count=1` | PASS（8.9s） |
| `go test ./internal/relay -skip 'ActualHTTP\|RealHTTP\|RealProcess\|Real' -run '^(TestSpeech\|TestVideo\|TestKind\|TestModelKind\|TestConsoleIdentityAndKeys\|TestConsoleKeyCollectionContract\|TestConsoleSummariesExportOwnershipContract\|TestConsoleSummariesInProcess\|TestConsoleAccountingInProcess\|TestConsoleGovernanceInProcess\|TestConsoleResourceDimensionsInProcess\|TestMeteringSafetyInProcess\|TestMeteringTerminalInProcess\|TestMeteringWindowsInProcess)'` | PASS（12.3s） |
| `go test ./tests/errorcodes ./tests/verify ./tests/realprovider -count=1` | 通过（真实用例无私有配置时 Skip，未计费） |
| `./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` | 通过 |
| `./node_modules/.bin/vitest run --config web/vite.config.ts` | 24 文件 / 160 测试 PASS |
| `make console-build` | 通过（内嵌资产刷新） |
| `go test ./internal/relay -run '^TestConsoleAssets\|^TestSpeech'` | PASS（资产摘要一致） |
| `python3 -I .harness/archcheck/inspect_project.py` | `conformant`，snapshot `bda45646…` |
| 项目浏览器工具 scope=1280 | `console-real-go-ui` passed（provider=controlled_http_not_supplier），speech 生成/试听/下载/日志阶段通过；刷新 `speech-after-overview-1280.png` 等 after 截图 |

- `TestKeyConcurrencyLifecycle` 在开发沙箱仅因 `listen tcp 127.0.0.1:0: bind: operation not permitted` 无法执行（无断言失败），交宿主固定回归；与本轮改动无关。

## 4. 仍缺证据与保留说明

- 模型复审：本地无 `CODE_REVIEW_*` 私有配置，需平台 `code_review` 在返工后的候选上重跑，确认 5 条 finding 归零或只剩已说明的设计层保留意见。
- 固定回归：交 `tests` 节点在宿主重跑 `make verify-change`（含 schema/迁移/全包与既有 `real-speech-private` post 组）。本轮未改 provider、`tests/realprovider`、私有引用或计费口径，未发起真实 MiniMax 调用。
- 独立 QA：按同版回执复验 AC-1～AC-11；真实 MiniMax 仍由宿主固定 Connector 用工作区私有引用运行 `TestPrivateReference` 入口。
- 保留说明（`gateway_upstream_separation`，原始批次观察，不在 disposition 5 条内）：`speechAdapterFor` 与主干 `videoAdapterFor` 采用同一 provider seam——上游适配器拥有网络/协议实现，配置只提供 base URL 与凭据；主干视频能力已是同构先例。若架构 owner 要求“上游声明 vendor 并由注册表选择适配器”，需要新增上游协议字段与配置/迁移，属于设计层变更，应交回设计节点，不在本需求内自行扩张。
- 保留说明（provider dispatch 在 use case）：`synthesizeSpeech` 仍持有单次厂商调用与结果映射，与主干视频创建用例同构；事务、受理、幂等声明、结算与补录已全部移入存储操作，use case 不再拥有第二套结算管线。
- 私有 MiniMax 引用未进入任何截图、日志、报告或归档；本轮所有命令未读取/回显 `test-results/private/minimax-tts.env`。
