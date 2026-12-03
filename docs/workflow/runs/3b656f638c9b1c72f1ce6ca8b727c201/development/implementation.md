# 实现记录：MiniMax 文本转语音与系统音色（Issue #174）

- Run：`3b656f638c9b1c72f1ce6ca8b727c201`；节点 development；执行 5；日期 2026-12-03
- 设计：[design.md](../design.md)（AC-1～AC-11 未变）
- 基线：main `4fa636bc54aedffe5795f421e320f30bda75dde1`
- 结论：实现完成，控制台/真实 Go 服务浏览器旅程三视口通过；真实 MiniMax 联调仍 Blocked（未提供私有凭据）。固定 `make verify-change` 需在宿主执行：本会话沙箱禁止 `127.0.0.1:0` 监听，所有 ActualHTTP/RealHTTP 用例在本地因 `bind: operation not permitted` 失败，而非断言失败。

## 1. 交付内容

### 后端（`internal/relay`）

| 文件 | 内容 |
|---|---|
| `speech_schema.go` | schema 8：`models.kind` 扩为 `chat\|embeddings\|video\|speech`（十二步重建，保留 `model_id`/`display_name` 与子表计数守恒）；`prices`/`request_prices` 可空字符费率；`charge_entries.characters`；`requests.usage_unit`/`usage_characters`；`speech_syntheses`、`speech_reconciliations` 与索引；结构/域探针 |
| `speech_policy.go` | kind 能力元数据、schema 门槛、10,000 Unicode 码点、speed/vol/pitch 范围、音色标识、确定性候选（priority→weight→upstream_id）、hex/MP3 校验、MiniMax 业务码映射、诊断截断 |
| `speech_provider.go` | MiniMax v2 `get_voice`/`t2a_v2` 适配器、唯一构造点、Bearer 解封、32 MiB 响应上限、`provider_*` typed failure、超时/HTTP/业务状态分类 |
| `speech_store.go` | 两个语音表的全部 SQL、请求+语音行启动、成功/失败/补录结算、音频 BLOB 读取、读取时刻过期、清理、日志投影 enrich（token 列置 NULL、`confirmed_characters`、语音字段） |
| `speech_accounting.go` | 字符价格解析（生效 + 执行版本）、受理（calls/RPM/concurrency/硬预算，TPM 不适用）、字符预留/结算、Key 级幂等（`generation_operations`）、响应投影 |
| `speech_voices.go` | 5 分钟音色缓存（upstream + execution_revision）、`fetched_at`、`refresh=1`、鉴权失败失效 |
| `speech_api.go` | 四条 `/admin/api/speech/**` 路由、会话/Origin/CSRF、Key ID、租户∧Key∧模型∧候选复核、单次上游调用、音频同源读取、平台补录 |
| `speech_worker.go` | 保留清理组件（启动即清理 + ticker + stop） |

### 共享代码改动

- `store.go`/`upgrade.go`/`backup.go`：新安装 schema 8；1–7→8 显式升级；`serve` 只接受 8；备份/恢复版本域 8。
- `console_api.go`：catalog 按 kind 投影（`tenant_character_rate`，另一组费率为 null）；价格发布按 kind 强制字符/Token 费率互斥；价格历史带字符费率与单位。
- `console_summaries.go`：`summary.sources[]` 增加 `cost_character_rate`/`tenant_character_rate`。
- `console_reports.go`/`ledger_export.go`：日志列表/详情/导出增加 `usage_unit`、`usage_characters`、`confirmed_characters`、`voice_id`、`voice_name`、`audio_state`、`retained_until`；语音 token 列 NULL；导出保持既有列顺序并把新列插在 `fee_status` 之前。
- `console_keys.go`：Key 投影新增 `speech_models`（与 `chat_models` 同一授权 join）。
- `accounting.go`/`legacy_accounting.go`/`console_api.go`：`prices`、`request_prices`、`charge_entries` 改为显式列清单，token 路径写 NULL/0，避免新列破坏既有计费。
- `configuration.go`：模型创建/编辑接受 `kind=speech`，受 schema 8 门槛。
- `cmd/model-relay/main.go`：`--speech-retention`（>0）、`StartSpeechRetention`/`StopSpeechRetention`、部署契约 schema 8。
- 错误码：`web/src/shared/error-codes.ts` 新增 text/参数/音色/价格/音频/上游 18 个中文词条；`tests/errorcodes/main.go` 登记 `validateSpeechInput`、`admitSpeech`、`speechProviderCode`、`speechHTTPCode`、`speechReconcile` 生产者。

### 前端

- `web/src/features/speech.tsx`：第 12 页 `#/speech`。Key ID 选择（不接触秘密）、kind=speech/已授权/可定价模型、服务端音色查询（`fetched_at`、缓存、失败区分、重查）、码点计数、参数范围、防双提交与操作标识复用、成功结果（Request ID/音色/字符/费用/保留期）、`<audio>` 同源试听、`Blob` 下载、调用日志关联；切租户/Key/模型清空状态，迟到音色响应由 epoch 丢弃；不写 URL/存储。
- `shared/copy.ts`、`app/App.tsx`、`shared/api.ts`（`requestWithHeaders`）、`features/editors.tsx`（speech 模型与字符价格）、`features/models.tsx`、`features/billing.tsx`、`features/records.tsx`（语音列、详情试听/下载与平台补录）、`styles/app.css`。

### 测试/证据

- `internal/relay/speech_test.go`：受控 MiniMax 夹具（显式测试上游）+ 7 个用例。
- `web/tests/speech.test.tsx`：4 个组件用例。
- `tests/browser/console.go`/`console.mjs`：受控 `get_voice`/`t2a_v2`、失败路径、三视口语音旅程（建模型/授权/字符定价/Key 授权/音色/生成/下载/日志/失败），导航允许页加入 `speech`。
- `tests/realprovider/realprovider_test.go`：`PROVIDER_SPEECH_BASE_URL/TOKEN/MODEL`（可选 `PROVIDER_SPEECH_VOICE`、`REALPROVIDER_SPEECH_REPORT`）；缺失时写 Blocked 报告并 Skip。
- 文档：`docs/engineering/console-architecture.md`（十二页、语音模块归属、导出列）、`docs/engineering/sqlite-lifecycle.md`（schema 8、保留清理）。

## 2. AC → 持久测试映射

| AC | 测试/证据 | 结果 |
|---|---|---|
| AC-1 能力接入 | `TestSpeechVoicesCacheAndSynthesisJourney`（kind=speech 目录与价格）、`TestSpeechAuthorizationAndPricingGates`（kind 双向错配）、`TestConsoleMigrationConservation`/`TestVideoSchemaSixMigrationConservesData`/`TestConsoleFavorites…`（schema 6/7→8、失败保留、备份恢复）、`web/tests/speech.test.tsx` 空态 | 本地通过（除宿主 HTTP 用例见 §3） |
| AC-2 入口与系统音色 | `TestSpeechVoiceFailureAndEmptyStates`（空目录 200 `[]` 无占位、业务/HTTP/畸形分别 `provider_auth_failed`/`provider_unavailable`/`provider_voice_invalid`、失败不入缓存）；`TestSpeechVoicesCacheAndSynthesisJourney`（成功/缓存/refresh/`voice_type=system`）；`web/tests/speech.test.tsx`「distinguishes an empty voice catalogue from a provider failure and retries」「clears stale voices and ignores a late response when the model changes」「clears the previous result when the tenant changes」；浏览器 `speech-voice-recovery-*`（受控空目录→鉴权拒绝→重试成功，三视口） | 通过 |
| AC-3 输入限制 | `TestSpeechInputValidationNeverCallsProvider`（空白、10001、参数、音色、恰好 10000 emoji、上游命中 0）；组件测试码点计数与本地拒绝 | 通过 |
| AC-4 生成/试听/下载/幂等 | `TestSpeechVoicesCacheAndSynthesisJourney`（一次上游调用、响应字段、音频字节一致、attachment 文件名、同操作返回同一请求且调用数仍 1、不同输入 409）；`TestSpeechExpiredIdempotentReplay`（保留期外同操作返回同一 `request_id`、`audio_state=expired`、不增上游调用/费用、音频 410）；组件「shows expired guidance and withholds audio for an expired retained result」；浏览器生成/下载/日志关联 | 通过 |
| AC-5 用量/费用/日志 | 上述金额断言（5 字符、租户 1,000,000 → 5 微美元、成本舍入 3）、未知用量 `TestSpeechUnknownUsageStaysPendingUntilReconciliation`、日志详情 token 列 NULL/字符列、未定价拒绝；浏览器日志行“不适用”；浏览器 `speech-ledger-*` 直接比较同 Request ID 详情的 `usage_characters`/`confirmed_characters`/`charge_entries.characters`/`fee`/`cost` 与合成响应，并打开详情确认渲染同一费用；真实用例 `TestRealProviderSpeechPrivateReference` 比较响应/详情/计费明细（见 §8） | 通过 |
| AC-6 权限拒绝 | `TestSpeechPermissionDenialMatrix`（无会话 401、未知/他租户/停用 Key 401、未授权模型 403、暂停租户 403、tenant/key calls·RPM·并发·预算 429；每例断言上游命中 0 且无成功记录/费用）；`TestSpeechAuthorizationAndPricingGates`（kind、未定价）、`speechAuthorizedModel` 的 Key/租户/授权链；浏览器只列可用 Key；跨租户 404 见 AC-8 | 通过 |
| AC-7 上游失败 | `TestSpeechFailureMatrix` 9 例：HTTP 401/429/503、1004/1008/1026/2013（参数码路径）、`data.status≠2`、坏 hex、非 MP3、超时；断言错误 JSON、无音频、状态失败、零费用、必带 request_id；浏览器受控拒绝文案且不出现播放器 | 通过 |
| AC-8 隔离/保留/重启 | `TestSpeechRetentionExpiryAndTenantIsolation`（他租户 404 且无字节、24h 边界读取即 410、BLOB 清空、费用/请求保留、清理幂等）、`TestSpeechRestartInterruptsStartedRequest`（启动恢复 `process_interrupted`、受理释放、无音频/费用）、`TestSpeechRetentionWorkerRestartAndCleanup`（数据库 0600；重启后 `StartSpeechRetention` 启动即清理过期字节、窗口内音频仍可读；`StopSpeechRetention`；周期 ticker 在时钟越界后自动清理；二次清理 0 行且账务不变） | 通过 |
| AC-9 真实/受控分离 | 受控夹具显式标注；`TestRealProviderSpeech` 缺 env 时 Blocked/Skip；`make verify-change` 回执（宿主待执行）；三视口浏览器日志 | 受控通过；真实 Blocked |
| AC-10 固定回归/架构 | `make verify-change`（本地受阻，见 §3）、`make architecture-check` conformant、三视口旅程、独立 QA 待平台 | 进行中 |
| AC-11 相邻行为 | 全量 Relay 非 HTTP 用例；升级/恢复/identity/video/embeddings/ledger 既有断言；`charge_entries`/`request_prices` 显式列改造由既有 token 用例覆盖；重启恢复用例 | 本地通过（宿主 HTTP 待跑） |

必须保留的邻近行为：token 模型价格/结算与导出列语义不变；`/v1/models`、chat/SSE、embeddings、video 行为不变；schema 7 数据升级后 `model_id`/`display_name` 不丢失；日志导出最后一列为 `fee_status`（既有契约测试）。

## 3. 本地实际执行

| 命令 | 结果 |
|---|---|
| `make console-build` | 通过（资产 8ac9369a4466） |
| `make console-test`（tsc + vitest） | 通过：24 文件 / 153 测试 |
| `node --test tests/browser/*.test.mjs` | 通过：70 测试 |
| `go test ./tests/verify` | 通过 |
| `go test ./internal/relay -run '^TestSpeech'` | 通过（7 用例） |
| `go test ./internal/relay -skip 'ActualHTTP\|RealHTTP'` | 仅 `127.0.0.1:0` 绑定失败（沙箱），无断言失败；其余包内回归通过 |
| `make architecture-check` | conformant |
| `make format-check` / `go mod verify` | 通过 |
| 浏览器工具 1280 / 1440 / 390 | 三视口 `console-real-go-ui` 通过（含 speech 阶段） |
| `VERIFY_CHANGE_BASE=HEAD go run ./tests/verify -change` | **沙箱受阻**：`quick-go-test` 与 `tests/browser` 因 `bind: operation not permitted` 失败，`go-relay` 未启动；回执 `test-results/verification/20261202T223526Z-3624532820`。新 receipt 同时记录 `real_speech.status=not_run`、`reason=controlled_regression_failed`（受控失败不启动真实用例、不计费） |
| `go test ./tests/verify`（含 post 组契约/执行门/配置解析） | 通过 |
| 真实 MiniMax | 已接入合法私有引用并实际尝试；本会话网络/DNS 不可用，产品在配置上游阶段返回 `invalid_destination`，**未进入合成端点、未产生供应商计费、未重试**。脱敏报告：`development/evidence/realprovider-speech-live.md`；无凭据时的 Blocked 模板：`realprovider-speech-blocked.md`。宿主/独立 QA 用同一引用可重跑。 |

宿主需执行：`make verify-change`（固定回归）。

真实供应商入口（本轮已实现并以真实私有引用运行）：
- 私有引用：任务工作区内的授权 MiniMax 文件（0600、Git 忽略；路径由 `REALPROVIDER_SPEECH_ENV_FILE` 指定），仅由测试进程读取 `MINIMAX_API_KEY`/`MINIMAX_API_BASE`（可选 `MINIMAX_SPEECH_MODEL`/`MINIMAX_SPEECH_VOICE`）；值不回显、不写报告、不入仓、不进入截图/HAR/归档。
- 入口：`REALPROVIDER_SPEECH_ENV_FILE=<私有文件> REALPROVIDER_SPEECH_REPORT=<脱敏报告> go test ./tests/realprovider -run TestRealProviderSpeechPrivateReference`
  - 使用真实 Go 产品处理器（进程内）+ 隔离临时 SQLite，无回环监听；同样配置上游/租户/模型/授权/字符价/Key，调用真实 `get_voice` 与一次短文本 `t2a_v2`，并读回音频、请求记录与费用。
  - 若 `get_voice` 或合成失败：报告阶段、产品错误码、HTTP 状态与“未计费/已停止”，不进行计费重试；成功时记录模型、音色、字符用量、格式、字节、耗时、平台费用/成本与日志一致性（不含文本、凭据、地址或厂商原文）。
- 本会话结果：进程内 DNS 解析失败（沙箱网络不可用），产品在 `upstream_configuration` 返回 `invalid_destination`；未触达 MiniMax 合成端点，未产生费用。宿主/QA 网络可用时用同一命令即可完成最低真实证据；这是环境阻塞，不是账号或权限结论。
- 固定入口集成：`tests/change-rules.json` 新增带 `post` 标记的 `real-speech-private` 组，`make verify-change` 在所有受控检查成功后、且明确提供私有配置时运行上述入口；无配置时回执 `real_speech.status=not_run`/`private_config_absent`，受控失败时 `controlled_regression_failed`，均不计费。真实用例的退出码与脱敏报告 `real-speech.md` 写入同一 verification receipt（`state.real_speech`），供独立 QA 核对同版回执。选择器只解析路径，不读取、不复制、不打印私有文件内容；候选目录与回执不含该文件。该集成不关闭出站策略、不指定自定义 IP、不放宽私网/重定向，失败即停止且不重试。
- 另有真实二进制入口 `TestRealProviderSpeech`（`PROVIDER_SPEECH_*`），适用于允许 loopback 监听的宿主。

## 4. 视觉证据

同场景（控制台导航总览）、同视口 1280、同主题（跟随系统）、同测试数据（受控浏览器旅程的 Team 1280）。第 15 步按当前候选重拍（`overview-nav-1280` / `speech-form-*` / `speech-result-*`），导航已显示“语音合成”：

- 基线（main `4fa636b`，schema 7）：`development/evidence/speech-before-overview-1280.png`（导航无“语音合成”）。
- 候选：`development/evidence/speech-after-overview-1280.png`（当前候选，导航含“语音合成”）、`speech-after-form-1280.png`（模型/Key/系统音色/计数/参数）、`speech-after-result-1280.png`（Request ID、字符 16、费用 0.000016 USD、播放器、下载与日志入口）。
- 附加：`speech-after-form-390.png`（390px）、`speech-after-result-1440.png`（1440px）；三视口运行摘要见 `development/evidence/browser-console.md`。
- 复现：项目浏览器工具 `run`（scope `1280`/`1440`/`390`）；截图由 `console.mjs` 的 `overview-nav-*`/`speech-form-*`/`speech-result-*` 阶段写入 `test-results/`。

## 5. 未决/限制

- 真实供应商授权、模型名、系统音色集合、额度与供应商计费未能在本会话验证：开发沙箱无 DNS/外网，实际尝试停在配置阶段（`invalid_destination`），未计费、未重试。宿主/独立 QA 需用同一私有引用重跑 `TestRealProviderSpeechPrivateReference`；结果以实际响应为准（见 §3 与 `realprovider-speech-live.md`）。
- 语音本地校验失败不落 `rejected` 请求行（设计 §6 表述为“有身份时落 rejected”）；AC-3 只要求不触达上游、无成功记录/费用，当前实现满足。若后续要求拒绝也进入调用日志，需要单独补充并回归。
- 语音请求不写 `request_attempts`，详情不提供 token 核对动作；平台在成功且用量未知时可补录字符。

## 6. 架构审查返工（执行 8）

- 审查回执：`code_review` 执行 7，exit 10，`architecture_model_status=findings`，`baseline_findings=0`、`regressions=3`、`advisories=0`、`unresolved=0`，候选 `08b93cf39f0932086407887e4a4f5b4ea26cf52e`；报告 `harness-output/architecture/latest-report.json` 与 `harness-output/architecture-disposition.json` 已核对。逐项分析见 `development/review-evidence-1.md`。
- F1 业务规则归属：语音价格行形态/一致性/范围规则从 `console_api.go` 移入 `speech_policy.go`（`speechPricePublishError`、`speechPriceRowView`），读取侧 `speechPriceFor` 复用同一 `speechCharacterRateValid` 定义；catalog/价格的按 kind 费率投影与单位移入 `video_policy.go` 的 `kindTenantRateProjection`/`kindRateUnit`；handler 只映射错误码。
- F2/F3 文档与边界一致：`speech_accounting.go` 的全部运行期 SQL（价格解析、`admissions`/`request_prices`、`generation_operations`、`charge_entries`、`requests` 生命周期读取）移入 `speech_store.go`；`console-architecture.md` 与 `sqlite-lifecycle.md` 按实际文件归属重写语音模块说明，并更正 `kindCapabilities` 位于 `video_policy.go` 的事实。
- 新增持久回归：`TestSpeechPricePublishRuleIsOneOwner`、`TestSpeechStorageOwnershipContract`（修改前 `speech_accounting.go` 持有 SQL 会使后者失败）。
- 本轮验证：`gofmt -l cmd internal tests` 无输出、`go build ./...`、`go vet`、`go test ./internal/relay -run '^TestSpeech'`（9 用例）、catalog/管理面定向用例、`go test ./tests/verify ./tests/realprovider` 全部通过；`go test ./internal/relay -skip 'ActualHTTP\|RealHTTP'` 仅剩沙箱禁止 `127.0.0.1:0` 的 44 处已知失败（19 个用例，无断言失败）；`python3 -I .harness/archcheck/inspect_project.py` conformant（snapshot `c593de5e9f06e76a30044e16a3db95dfadddb1a60ba6a7e06c77746b7b3c4b5a`）。
- 待宿主：`make verify-change` 需在固定 Connector 重跑；执行 6 的宿主回执曾以 `real-speech-private` 成功运行真实语音（exit 0，5.01s，报告 `real-speech.md`），本次返工未改该入口。模型复审由平台 `code_review` 在本次候选重跑。

## 7. 架构审查返工（执行 11，第 2 轮）

- 审查回执：`code_review` 执行 10，exit 10，`architecture_model_status=findings`，`baseline_findings=0`、`regressions=5`（4 new_or_extended + 1 worsened）、`advisories=0`、`unresolved=0`，候选 `746bb3c8f3487f4c38f36c4116ffd7c3c46b1f00`；报告 `harness-output/architecture/latest-report.json` 与 `harness-output/architecture-disposition.json` 已核对。逐项分析见 `development/review-evidence-2.md`。
- F1 业务规则归属：新增共享受理解 `admitReservation`（`accounting.go`，tenant 激活/calls/RPM/TPM/并发/硬预算 + `admissions` 写入）与共享幂等 `generationOperation`/`claimGenerationOperation`；`speech_accounting.go` 的 `admitSpeech` 只换算字符费用并委托，不再复制限额循环；schema 门槛谓词 `speechSchemaReady` 与授权链 `speechAuthorizedModel` 移入 `speech_policy.go`；音频可见性移入 `ledger_export.go` 的 `requestLedgerTenant`/`requestLedgerVisible`。
- F2 请求生命周期：新增 `internal/relay/speech_lifecycle.go` 作为语音应用用例 owner（授权/校验/价格/幂等/事务外厂商调用/单次结算 `settleSpeechSynthesis`/补录/音频读取）；`speech_api.go` 只做传输，无事务与 SQL。两个 finish helper 合并为一个结算函数。
- F3 上游分离：字符金额规则移入 `speech_accounting.go` 的 `speechChargeAmountsFor`；已出账期规则移入 `billing.go` 的 `billPeriodClosed`（token/legacy/speech 共用）；存储 `writeSpeechSuccess`/`writeSpeechReconciliation` 只写给定金额；补录决策在 lifecycle。
- F4 前端边界：删除 `shared/api.ts` 的 `requestWithHeaders` 与语音专属注释；`ApiClient.request` 接受调用方声明的非秘密头，`X-Console-Key-ID` 由 `features/speech.tsx` 持有；新增 `web/tests/api.test.ts` 透传用例。
- F5 迁移归属：`model_identity_schema.go` 新增唯一 `rebuildModelsKind` seam 与 `modelsRebuilt(from,target)` pragma 规则；video/speech schema 只提供冻结 DDL；`speech_schema.go` 的 `applySpeechSchema` 是唯一 schema-8 步骤，store/upgrade 都只调用它；删除 `from < target`。
- 新增持久回归：`TestSpeechTransportOwnsNoSql`、`TestSpeechAdmissionReusesGatewayGate`、`TestModelKindRebuildHasOneOwner`（均在修前会失败）、`web/tests/api.test.ts` 头透传用例；既有 9 个 `TestSpeech*` 继续通过。
- 本轮验证：`gofmt`/`go build ./...`/`go vet ./...` 通过；`go test ./internal/relay -run '^TestSpeech|^TestModelKindRebuild'`（12 用例）、受理/余额/并发/迁移/视频/日志定向回归、`go test ./tests/verify ./tests/realprovider` 通过；全包 `-skip 'ActualHTTP|RealHTTP'` 仅剩沙箱禁止 `127.0.0.1:0` 的 44 处已知失败（19 个顶层用例，无断言失败）；`tests/browser` 因沙箱禁止 httptest 监听未执行断言；tsc 与 vitest 24 文件/154 测试通过；`make console-build` 后资产契约用例通过；项目浏览器工具三视口 `console-real-go-ui`（1280/1440/390）全部通过；`inspect_project.py` conformant（snapshot `44c037cea8b62469a5f12a34efcdd8d749668d4117db5ffb8171d60a96b71968`）。
- 待宿主：`make verify-change` 由固定 Connector 重跑；`real-speech-private` 未改，独立 QA 核对同版 `real_speech` 回执；模型复审由平台 `code_review` 在本次候选重跑。本轮无页面 DOM/交互变化，沿用既有 before/after 截图。

## 8. AC-5 真实语音字符/金额一致性补证（执行 11 补充）

- 触发：用户补充冻结 AC-5 的可复现证据缺口。执行 9 的真实 MiniMax 成功回执（`test-results/verification/20261202T230456Z-1076818274/real-speech.md`）保留不动；本轮不新增真实供应商调用。
- 原缺口：`TestRealProviderSpeechPrivateReference` 的 `recordOK` 只校验状态/单位/音色/音频/token；未比较合成响应 `usage_characters` 与同 Request ID 详情的 `usage_characters`/`confirmed_characters`，也未比较详情的 `charge_entries.characters` 与 fee/cost；报告用 `%v` 打印 `*int64` 显示地址；详情顶层 `fee_status` 为空（详情接口本不投影，只有 CSV 导出与合成响应有）。
- 处置：
  - 用类型化 JSON（`speechSynthesisJSON`/`speechLedgerDetailJSON`）读取已返回字段；新增 `speechBillingEvidence.mismatch`，逐项比较响应 usage/confirmed/fee/cost、详情 usage/confirmed、`charge_entries` 条数/字符/fee/cost，并按测试费率（tenant 1,000,000、cost 500,000 微美元/百万字符）校验应计金额。
  - 报告写出脱敏的实际字符与微美元金额及“一致/不一致（原因）”；详情 `fee_status` 为空改为显式说明并以 `charge_entries` 为准，生产接口不变。
  - 指针打印统一走 `int64Text`（同时修正 embeddings/chat 报告中的 `%v` 指针显示）。
  - 新增受控证明：`TestSpeechBillingComparisonCatchesMismatches`（11 类偏差均被发现）、`TestSpeechBillingComparisonReadsProductFields`（同形 JSON 解码后一致通过、仅改 confirmed 即失败），均不调用供应商。
  - 固定入口：`tests/change-rules.json` 新增 `realprovider-harness` 规则与 `go-tests-realprovider` 组（`go test -race -count=1 ./tests/realprovider`），无私有配置时真实用例 Skip、受控断言照常执行；`real-speech-private` post 组命令与私有引用门槛不变，仍只执行一次真实音色查询与一次短文本合成。
- 证据：`development/evidence/realprovider-speech-ac5.md`（保留回执数字 32 字符 / fee 32 / cost 16，及新增比较字段与受控证明）。
- 本轮验证：`go test ./tests/realprovider -run 'TestSpeechBillingComparison' -v`、`go test -race -count=1 ./tests/realprovider`、`go test ./tests/verify` 均通过；gofmt/build/vet 干净；真实供应商本轮未调用。

## 9. 独立 QA 返工（执行 15）

- 上游：`qa` 执行 14 结论“不通过，需研发处理”，QA-1～QA-7 见 `qa/acceptance-report.md`；同版候选 digest `8df0988…`（272 files），固定回归执行 12 exit 0，架构执行 13 0 findings。本轮不新增真实供应商调用，真实语音仍由固定回归 `real-speech-private` post 组按既有门槛重跑。

### 9.1 持久回归补齐（QA-1～QA-4）

| QA | 新增持久证据 |
|---|---|
| QA-1 受控音色失败/空列表 | `internal/relay/speech_test.go::TestSpeechVoiceFailureAndEmptyStates`（空目录 200 `[]` 无占位；`provider_auth_failed`/`provider_unavailable`/`provider_voice_invalid`；失败不入缓存）；`web/tests/speech.test.tsx`「distinguishes an empty voice catalogue from a provider failure and retries」（空列表禁用、失败中文原因与纠正、重试成功）；浏览器 `speech-voice-recovery-*`（受控空目录 → 鉴权拒绝 → 重试成功，三视口） |
| QA-1 切换租户/模型清空与迟到响应 | `web/tests/speech.test.tsx`「clears the previous result when the tenant changes」「clears stale voices and ignores a late response when the model changes」（迟到 voice 响应按 epoch 丢弃） |
| QA-2 保留期外幂等重放 | `internal/relay/speech_test.go::TestSpeechExpiredIdempotentReplay`（同 `Idempotency-Key` 返回同一 `request_id`、`audio_state=expired`、上游命中不增、音频 410、费用仅 1 条）；`web/tests/speech.test.tsx`「shows expired guidance and withholds audio for an expired retained result」（“音频已过期，请重新生成”、无播放器/下载、日志入口保留） |
| QA-3 权限拒绝矩阵 | `internal/relay/speech_test.go::TestSpeechPermissionDenialMatrix` 11 例：无会话/未知 Key/他租户 Key/停用 Key 401，未授权模型 403，暂停租户 403，tenant calls/RPM/并发/预算 429，key calls 429；每例经 `speechDenied` 断言上游命中 0、无 success 记录、无 `charge_entries` |
| QA-4 保留 worker 与重启清理 | `internal/relay/speech_test.go::TestSpeechRetentionWorkerRestartAndCleanup`：`relay.db` 0600；重启后 `StartSpeechRetention` 启动即清理过期字节、窗口内音频仍同字节可读；时钟越界后周期 ticker（测试注入 5ms）自动清理；`StopSpeechRetention` 退出；二次 `expireSpeechAudio` 0 行且费用/请求不变 |

### 9.2 证据质量（QA-5～QA-7）

- QA-5：按当前候选（含 `speech-voice-recovery` 与详情费用断言）重跑项目浏览器工具 1280/1440/390 三视口；重拍 `development/evidence/speech-after-overview-1280.png`，导航已显示“语音合成”；同步刷新 form/result 截图（见 §4）。
- QA-6：浏览器 `speech-ledger-*` 现直接读取同 Request ID 详情，比较 `usage_characters`、`confirmed_characters`、`charge_entries[0].characters`、`fee`、`cost` 与合成响应，并打开“详情 / 核对”确认渲染同一费用（`diagnostics.speech_ledger_fee_match=true`）。`console.go` 的 `fee`/`cost` 以字符串投影（避免 2^53 精度），比较用 `String(...)`。
- QA-7：§2 的 AC-2/AC-4/AC-5/AC-6/AC-8 映射已改为实际持久用例名，不再把设计要求写成已覆盖。

### 9.3 本轮实际执行

| 命令/工具 | 结果 |
|---|---|
| `go test ./internal/relay -run 'TestSpeechVoiceFailureAndEmptyStates\|TestSpeechExpiredIdempotentReplay\|TestSpeechPermissionDenialMatrix\|TestSpeechRetentionWorkerRestartAndCleanup' -v` | 4 个用例（含 11 子例）全部 PASS |
| `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/speech.test.tsx` | 8/8 PASS |
| 项目浏览器工具 scope=1280 / 1440 / 390 | 三视口 `console-real-go-ui` 全部 passed；新增 `speech-voice-recovery` 与 `speech-ledger` 费用一致断言；输出 `diagnostics.speech_voice_recovery=true`、`speech_ledger_fee_match=true` |
| `go vet ./tests/browser ./internal/relay`、`go build ./tests/browser` | 通过 |
| 真实 MiniMax | 本轮未调用；固定回归的 `real-speech-private` post 组按既有私有用例重跑，不新增计费调用 |

- 未改产品语义：本轮只新增/增强测试、受控浏览器夹具的音色模式开关与实现记录；未改路由、计费、保留或页面行为。因此既有 before/after 逻辑不变，仅按当前候选刷新截图。
- 待宿主：`make verify-change`（含 schema/迁移/全包回归与 `real-speech-private`）由自动化回归节点执行；独立 QA 用同一私有引用核对同版回执。

## 10. 架构审查返工（执行 18，第 3 轮）

- 审查回执：`code_review` 执行 17，exit 10，`architecture_model_status=findings`，`baseline_findings=0`、`regressions=3`（均 `new_or_extended`）、`advisories=0`、`unresolved=0`，候选提交 `2f96d6f`（快照 `44c037ce…`）；`latest-report.json` 与 `architecture-disposition.json` 已核对（字节一致，3 条 finding）。逐项分析见 `development/review-evidence-3.md`。

### 10.1 改动

| 文件 | 改动 | 对应 finding |
|---|---|---|
| `internal/relay/accounting.go` | 新增唯一预留金额规则 `reservationFee` 与字符受理适配 `admitCharacterReservation`；token `admitWith` 改用 `reservationFee` | F1 |
| `internal/relay/speech_accounting.go` | 移除 `admitSpeech`；文件只保留字符计费金额与响应投影，不再推导受理费用 | F1 |
| `internal/relay/server.go` | 删除清理周期默认的 `New()` 归一化，改为把 `SpeechCleanupInterval` 原样传给 `speechRetentionWorker` | F2 |
| `internal/relay/speech_worker.go` | `cadence()` 作为清理周期默认的唯一解析 owner（注释与事实一致） | F2 |
| `internal/relay/speech_lifecycle.go` | 重放投影收敛为 `speechReplay`；成功结算 `settleSpeechSynthesis` 在结算事务内渲染并返回投影，删除结算后独立回读事务；修正字符受理调用 | F3 |
| `tests/errorcodes/main.go` | 生产者登记由 `admitSpeech` 改为 `admitCharacterReservation` | F1 |
| `internal/relay/speech_test.go` | 扩展 `TestSpeechAdmissionReusesGatewayGate`；新增 `TestSpeechRetentionDefaultHasOneOwner`、`TestSpeechLifecycleOwnsReplayPolicy` | F1–F3 |
| `docs/engineering/console-architecture.md`、`docs/engineering/sqlite-lifecycle.md` | 按返工后的实际归属改写语音模块说明 | F1–F3 |

### 10.2 实际验证（同版返工候选）

| 命令/工具 | 结果 |
|---|---|
| `gofmt -l cmd internal tests` | 无输出 |
| `go build ./...` / `go vet ./internal/relay ./tests/errorcodes ./tests/verify ./tests/realprovider` | 通过 |
| `go test ./internal/relay -run '^TestSpeech' -count=1` | 17 个顶层用例 PASS（含 11 子例权限矩阵） |
| `go test ./internal/relay -run '^(TestSpeech\|TestMetering\|TestConsoleAccounting\|TestConsoleGovernance\|TestConsoleMigration\|TestVideo\|TestModelIdentity\|TestConfiguration\|TestConsumption)' -skip 'ActualHTTP\|RealHTTP' -count=1` | 通过 |
| `go test ./tests/errorcodes ./tests/verify ./tests/realprovider -count=1` | 通过（真实用例无私有配置时 Skip，未计费） |
| 修前复验 | 临时恢复候选中的 `admitSpeech` 与清理默认归一化，两个新用例分别失败；恢复后 PASS |
| `python3 -I .harness/archcheck/inspect_project.py` | `conformant`，snapshot `321eb658…` |
| 项目浏览器工具 scope=1280 / 1440 / 390 | 三视口 `console-real-go-ui` 全部 passed；按当前候选重拍 `development/evidence/speech-after-*.png`，导航含“语音合成”，生成/试听/下载/日志入口可见 |

- 本轮未改产品语义、路由、计费口径或页面行为；未修改 provider、`tests/realprovider` 或私有引用，未发起真实 MiniMax 调用，未读取/回显 `test-results/private/minimax-tts.env`。
- 待宿主：`make verify-change`（含 `real-speech-private` post 组）与独立 QA 同版复验；模型复审由平台 `code_review` 在新候选重跑。

## 11. 架构审查返工（执行 28，第 4 轮）

- 审查回执：`code_review` 执行 27，exit 10，`architecture_model_status=findings`，`baseline_findings=0`、`regressions=5`、`advisories=0`、`unresolved=0`，候选提交 `aa4fd98a…`；逐条分析见 `development/review-evidence-4.md`。
- 本轮把事务编排从 use case 移到操作级原子存储，并把新增的规则/状态收敛到单一 owner。

### 11.1 改动

| 文件 | 改动 | 对应 finding |
|---|---|---|
| `internal/relay/speech_store.go` | 新增 `admitSpeechSynthesis`（单事务受理+幂等）、`settleSpeechSynthesis`（单结算事务与响应投影）、`reconcileSpeechSynthesis`、`loadSpeechAudio`、`readBackSpeechClaim`、`speechVoiceUpstream`；`writeSpeechSuccess` 在同一结算事务内读取费率并应用字符金额规则 | F1/F2、结算 owner |
| `internal/relay/speech_lifecycle.go` | 只保留授权顺序、厂商调用（事务外、`context.WithoutCancel`）与结果映射；无 `Store.DB.Begin`/SQL/计费写入 | F1/F2 |
| `internal/relay/speech_runtime.go` | 新增 `speechRuntime`，同时持有 retention worker 与 voice cache；Server 只保留一个 `speech` 组件 | F3 |
| `internal/relay/server.go`、`speech_worker.go`、`speech_voices.go` | 删除 `speechRetention`/`voiceCache` 散落字段，改经 `server.speech.*` | F3 |
| `internal/relay/speech_policy.go` | 新增 `speechCharacterCount`、`speechCallableModels`；补录输入形态移入 policy | F4 |
| `internal/relay/console_keys.go`、`video_policy.go` | 删除 `callableKindModels`（speech 投影回 policy）；`kindRateUnit` 从 `kindCapabilities` 派生 | F4、原始批次 |
| `web/src/shared/api.ts`、`format.ts` | 新增 `ApiClient.url`、类型化 `RequestOptions.keyID`（头名只在 shared）；新增共享 `characterCount` | F4/F5 |
| `web/src/features/speech.tsx`、`editors.tsx` | 音频 `src` 走 `api.url`；提交改用 `{ keyID }`；字符计数用共享 helper | F4/F5 |
| `internal/relay/speech_test.go`、`web/tests/api.test.ts`、`speech.test.tsx`、`format.test.ts` | 更新/新增结构契约与传输契约回归 | F1–F5 |
| `docs/engineering/console-architecture.md` | 按本轮归属重写语音模块说明 | F1–F5 |

### 11.2 实际验证（同版返工候选）

| 命令/工具 | 结果 |
|---|---|
| `gofmt -l cmd internal tests` | 无输出 |
| `go build ./...` / `go vet ./internal/relay ./tests/errorcodes ./tests/verify ./tests/realprovider` | 通过 |
| `go test ./internal/relay -run '^TestSpeech' -count=1` | PASS（20 顶层用例，含 11 子例权限矩阵） |
| 定向回归（Speech/Video/Kind/ModelKind/ConsoleKeys/ConsoleSummaries/Accounting/Governance/Metering，跳过监听用例） | PASS |
| `go test ./tests/errorcodes ./tests/verify ./tests/realprovider -count=1` | 通过（真实用例无私有配置时 Skip，未计费） |
| `tsc --noEmit` / `vitest run` | 通过（24 文件 / 160 测试） |
| `make console-build` + `TestConsoleAssetsMatchSources` | 通过 |
| `python3 -I .harness/archcheck/inspect_project.py` | `conformant`，snapshot `bda45646…` |
| 项目浏览器工具 scope=1280 | `console-real-go-ui` passed；按当前候选刷新 `development/evidence/speech-after-overview-1280.png`、`speech-after-form-1280.png`、`speech-after-result-1280.png` |
| 修前证据 | 第 27 步 `architecture-disposition.json`（5 条 finding、38 changed paths、`static_regressions=0`）保留 |

- 视觉：本轮无页面 DOM/交互/文案变化（只改传输 helper 与计数 helper），before/after 仍为同场景 1280px 对照；after 重新取自当前候选。
- 未改 provider、`tests/realprovider`、私有引用或计费口径；本轮未发起真实 MiniMax 调用，未读取/回显私有配置。
- 待宿主：`make verify-change`（含 `real-speech-private` post 组）与独立 QA 同版复验；模型复审由平台 `code_review` 在新候选重跑。
