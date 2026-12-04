# Issue #180 独立验收复验报告（执行 19）：可恢复进度的长文本后台配音

> 日期：2026-12-04
> 仓库/分支：`big91987/model-relay` / `workflow/475cef9de2e3f7cb28a18d29c92608d3`
> 基线：`3e84df2115483f09f2402797c82e3713808e70d7`（候选为未提交工作树）
> 候选冻结：`working_tree_sha256=298075ea87affe7324e54dc85a1039221a9efe3b32b6519ec5a9c98332159990`，287 文件；本轮复算与固定回归回执 `source_before/source_after` 一致
> 同版回执：固定回归执行 17（`test-results/verification/20261204T020625Z-2005836084`）、架构/代码审查执行 18、独立 QA 执行 19
> 结论：**Go（交付人工确认）**。上轮唯一 P1（D-1 调用日志确认字符）已修复并复验；架构三项归属整改与明文下载例外收窄同版通过；真实 MiniMax 仍为 **Blocked**（无私用配置）。

本报告是执行 12 首轮验收（`qa/acceptance-report.md`，结论 No-Go）之后的复验。首轮证据与报告原样保留；本报告只记录本轮实际执行的检查、同版回执复核和仍未验证项。

## 1. 本轮范围

上轮 No-Go 的唯一阻塞为 D-1；研发随后修复 D-1、处理 P3 D-2，并按架构审查（执行 15）整改三项模型发现、按补充要求收窄明文下载例外。因此本轮验收范围：

1. **D-1 原始路径复验**：异步成功 → 任务详情 / 调用日志详情 / 列表 / CSV 导出的 `confirmed_characters` 与上游用量一致。
2. **架构整改同版核对**：catalog 能力投影、共享补录裁决、Retrieve 委托 `Policy.SupplierLink` 的归属；模型评审新回执无发现。
3. **明文下载收窄核对**：默认 HTTPS；明文仅限“本任务绑定的同一 HTTP 上游且该 authority 已被策略允许”，不得扩到其他私有目标。
4. **AC-1～AC-11 逐条复核**：优先复用同版固定回归与首轮已审证据；对本轮改动触及或证据仍薄弱的用户路径（账本、费用、重启、保留清理、下载）独立补验。
5. 记录各段耗时与实际等待、真实供应商 Blocked 状态。

## 2. 同版一致性与候选冻结

| 检查 | 事实 |
|---|---|
| 候选冻结 | `go run ./tests/evidence`：287 文件，`298075ea…`，head `3e84df2…`；QA 开工与收尾两次复算一致（`qa/evidence/candidate-freeze-exec19.txt`） |
| 固定回归（执行 17） | `source_before=source_after=298075ea…`，`source_unchanged=true`，`gate_exit=0`，`failed_commands=0`；四个选测组全部退出 0 |
| 架构/代码审查（执行 18） | base `3e84df2…`，candidate `53d4de31…`，`changed_paths=27`，`source_unchanged=true`，`architecture_model_status=no_findings`，0 基线发现/回归/建议/未决；保留报告 `candidate_snapshot=05cb6a54…` |
| QA 独立复算架构快照 | 对本轮工作树运行确定性规则：`conformant`，`snapshot=05cb6a54…`，与执行 18 保留报告的 candidate snapshot 相同（`qa/evidence/qa-exec19-archcheck-report.json`） |
| 工作树未被 QA 改动 | 收尾 `git status` 仅候选文件、本 Run 文档目录和 Git 忽略的 `test-results/`；临时夹具只写入隔离副本 |

> 说明：执行 18 回执的 `candidate` 为评审工具的 40 位候选标识，架构报告内的 `candidate_snapshot`（sha256）才是源码快照；后者与 QA 复算一致，故可认定同版。

## 3. 验收矩阵（AC-1～AC-11）

| AC | 本轮结论 | 本轮核对方式与证据 |
|---|---|---|
| AC-1 能力配置、正式入口与授权边界 | Pass | 同版固定回归 + 本轮定向 `TestSpeechAsyncSubmissionLimitAndConfiguration`（配置 GET/PUT、revision 冲突、非语音 400、catalog 投影、禁用后上游 0 命中）通过；浏览器本轮重跑“长文本配置 → 开关/上限保存 → 页面可用性”（1280/390）。catalog 现由能力模块投影，仍返回真实开关与上限。 |
| AC-2 输入限制、计数与厂商边界 | Pass | `TestSpeechAsyncCharacterCountBoundaries`（50k/50,001、emoji、组合、零宽）通过；浏览器 51 汉字=102/100 本地拒绝且输入保留、上游 0 提交，50 汉字=100/100 受理；首轮前后端同算法证据沿用。 |
| AC-3 持久化、离页与重启恢复 | Pass | 本轮独立夹具在隔离副本真实关闭并重开 store：已确认 `task_id` 的 queued 任务继续按 `remote-task-1` 查询至成功，`submit=1/query=2/retrieve=1/download=1`（`QA_RESTART`）；浏览器整页刷新后任务仍在且 `speech_async_submits` 不增；提交窗口中断→`submit_unknown` 由同版 `TestSpeechAsyncRestartRecoveryAndPersistence` 覆盖。 |
| AC-4 幂等、并发与未知提交 | Pass | 本轮定向 `ConcurrentDuplicateSubmits`（两并发→1 任务 1 提交）、`SubmitUnknownNeverResubmits`（缺 task_id/5xx/传输失败→unknown，不重发）、`SubmitRejectionAndTransportFailures`（明确拒绝释放预留）通过；浏览器提交计数只 +1。 |
| AC-5 查询、失败与重试 | Pass | `QueryRetriesBackoffAndFetchDeadline`（查询 5xx 保留状态、无 file_id 至 9h 截止→unavailable）、`RetrieveRetriesThenSucceeds`（取回失败保留 fetching 后成功）通过；本轮独立夹具验证“明确拒绝后以新操作成功重试、失败单 0 计费、成功单 1 计费”（`QA_RETRY`，submit=2）。 |
| AC-6 成功结果、下载与保留 | Pass | 浏览器 1280/390 从产品入口下载，下载字节与受控产物一致、文件名 `.mp3`；`CrossTenantAndSchemaGates` 他租户详情/音频/列表 404 或空；本轮独立夹具补验：①保留期内真实重开 store 后音频仍 200、`audio/mpeg`、字节一致（`QA_RESTART_AUDIO`）；②到期清理轮后 BLOB 置空、`audio_state=expired`，任务/用量/费用/单条计费保留，音频端点 410 `speech_audio_expired`（`QA_RETENTION`）。 |
| AC-7 费用、依据与日志一致性 | **Pass（上轮 P1 已关闭）** | 同版 `TestSpeechAsyncJourneyPersistsAndDownloads` 断言调用日志详情 `usage=7/confirmed=7`、列表 7、CSV `confirmed_characters=7`；浏览器 `speech-async-ledger-1280/390` 断言详情 4、`confirmed=4=usage`、行文本“4 / 4”。本轮独立夹具再验：日志详情 7/7、列表 7；任务详情与账本费用 7、来源 `provider_receipt`；未知提交补录 42 后账本 `confirmed=usage=42`、费用 42、原因 `speech_async_reconciliation`（`QA_FEE`/`QA_RECONCILED`）。 |
| AC-8 租户隔离、隐私与凭据 | Pass（残留观察，不阻塞） | `CrossTenantAndSchemaGates` 本轮通过：他租户详情/音频 404、列表为空、不泄漏存在性；列表不返回上游任务标识；下载链接只驻留内存，不落库/日志/接口（代码核对 `speech_async_provider.go`/`speech_async_store.go` 投影字段）。切换租户时迟到响应竞态本轮仍未单独构造 UI 用例；该区域本轮未改动，沿用首轮代码核对结论并列为增强项。 |
| AC-9 受控与真实证据分离 | 受控 Pass；真实 **Blocked** | 受控夹具显式标注 `controlled_http_not_supplier`；固定回归 `REAL_SPEECH_ASYNC status=not_run reason=private_config_absent`。未向 MiniMax 发起付费请求，真实账号/模型对异步的支持、真实状态字符串与下载字段仍未验证，不由受控结果替代。 |
| AC-10 固定回归、架构审查、独立 QA 与耗时 | Pass | 固定回归执行 17 实际执行（非跳过/截断）：`full-quick` 489.8s、`go-tests-browser` 22.2s、`go-tests-realprovider` 4.7s、`go-relay` 1190.1s（304 个顶层 PASS，含全部 14 个 `TestSpeechAsync*`）；架构/代码审查执行 18 同候选 `no_findings`；本报告记录各段耗时与独立证据。 |
| AC-11 相邻行为与数据安全不回归 | Pass | 同版 `go-relay` 全量 race、`tests/browser`、`tests/realprovider`、`full-quick`（console build、tsc、174 项 vitest、三视口真实控制台旅程）全部退出 0；页面/日志/账本/SSE/视频/Keys/预算限流/升级备份语义未见回归。 |

## 4. 架构整改与明文下载收窄核对（本轮重点）

| 项 | 核对 | 结果 |
|---|---|---|
| `state_ownership` | `console_api.go` 只调用 `speechAsyncCatalogProjection`，不再出现 `profile.Enabled`；规则在 `speech_async_policy.go` 的 `speechAsyncCatalogOffer` | 通过（代码 + `TestSpeechAsyncArchitectureOwnershipContract`） |
| `business_rule_ownership` | `speech_store.go` 只消费 `speechAsyncReconcilable`，不再内联 `submit_unknown`/`result_unavailable` 集合 | 通过（代码 + 契约用例） |
| `gateway_upstream_separation` | `Retrieve` 调用 `provider.policy.SupplierLink(downloadURL, provider.baseURL)`，适配器不再比较主机/判定链接 | 通过（代码 + 契约用例断言无 `loopback`/`base.Host`） |
| 明文下载范围（补充要求） | `security.go:SupplierLink`：默认仅 HTTPS；HTTP 仅当绑定上游为 HTTP、`parsed.Host == upstream.Host`（含端口）、且 authority 已被 `TestAuthority` 或 `PrivateAuthorities` 允许；userinfo/CRLF/非 http(s)/Opaque 拒绝 | 通过。`TestSpeechAsyncSupplierLinkScope` 8 个边界 + 未授权同主机全部符合；`TestSpeechAsyncRetrieveRefusesCleartextOutsideTheBoundUpstream`：查找 1 次、下载 0 次、终态 `provider_result_unavailable`，未访问外部目标 |
| Dial/重定向/上限/不泄址 | `Policy.Dial` 连接时校验目的地；`CheckRedirect=ErrUseLastResponse`；`speechAudioMaxBytes`/Content-Length 上限；链接不落库/日志/接口 | 未改动，同版回归通过 |

模型评审执行 18 对新候选给出 `no_findings`（1/1 批完成、27 路径全覆盖），确定性规则 `conformant`。首轮架构发现已按上述归属整改闭环。

## 5. 独立实测与耗时

| 检查 | 命令/入口 | 结果与耗时 |
|---|---|---|
| 候选冻结复算 | `go run ./tests/evidence` | `298075ea…`，287 文件；开工与收尾一致（~2s/次） |
| 确定性架构检查 | `python3 -I .harness/archcheck/inspect_project.py --root .` | `conformant`，snapshot `05cb6a54…`（~3s） |
| 异步定向套件（race） | `go test -race -count=1 -run 'TestSpeechAsync|TestSpeechUnknownUsageStaysPendingUntilReconciliation|TestDestinationAndProtocol' ./internal/relay -v` | 16 项通过，测试 40.7s，墙钟 79s |
| 前端语音组件 | `vitest run web/tests/speech-async.test.tsx` | 8 项通过，0.94s |
| 真实 Go 服务浏览器 1280 | 项目浏览器工具 scope=1280 | 通过 96,227ms；覆盖后台长文本配置/上限/提交/刷新/成功/下载/日志字符核对；`confirmed=4=usage`，行文本“4 / 4” |
| 真实 Go 服务浏览器 390 | 项目浏览器工具 scope=390 | 通过 97,239ms；含 390px 任务表 `role=region` 与同一账本断言 |
| 独立夹具（隔离副本） | `go test -race -count=1 -run TestQASpeechAsync ./internal/relay -v` | 6 项通过，测试 19.5s，墙钟 24s：账本 7/7、重启续查、拒绝后新操作、保留清理、重启后音频、费用/补录 |
| 固定回归 | 执行 17 回执（宿主） | 四组退出 0；门级耗时 1713.1s（28m33s） |

夹具源码按纯文本归档：`qa/evidence/qa-exec19-extra-fixture_test.go.txt`、`qa-exec19-retention-cleanup_test.go.txt`、`qa-exec19-fee-reconciliation_test.go.txt`、`qa-exec19-restart-audio_test.go.txt`。实际运行目录为 Git 忽略的 `test-results/qa-accept-exec19/candidate/`（隔离副本，候选源码未改）。

## 6. 缺陷状态

| ID | 等级 | 状态 | 本轮证据 |
|---|---|---|---|
| D-1 调用日志确认字符恒为 0 | P1 | **Closed** | `speech_async_store.go` 以 `sum(charge_entries.characters)` 投影；产品用例断言详情/列表/CSV 均为 7；独立夹具 7/7；浏览器行文本“4 / 4”；研发前后截图 `speech-async-ledger-before-1280.png`（4 / 0）→ `after`（4 / 4）与本轮 QA 截图一致 |
| D-2 浏览器旅程摘要未含后台配音 | P3 | **Closed** | 同版浏览器输出 `coverage` 已含“background long-text … call-log character reconciliation”；本轮 1280/390 日志可见 |
| 架构执行 15 三项模型发现 | 阻断审查 | **Closed** | 执行 18 `no_findings`；契约用例 + 确定性规则通过；明文范围收窄边界用例通过 |

本轮未发现新缺陷。

## 7. 视觉证据核对

- 研发前后图：`development/evidence/speech-before-1280.png`（基线 schema 9，无“提交方式”）→ `speech-after-1280.png`（候选 schema 10，新增“即时朗读 / 后台长文本配音”，默认即时）；同一页面、同一文本、同一模型/音色场景，与实际候选一致。
- 账本前后图：`speech-async-ledger-before-1280.png`（同一场景显示“4 / 0”）→ `speech-async-ledger-after-1280.png`（“4 / 4”）；本轮独立生成 `qa-exec19-speech-async-ledger-1280.png`（4 / 4）与 390 版本，场景、视口、状态一致。
- 后台模式提交态：`qa-exec19-speech-async-1280.png` / `-390.png` 显示 100/100、已受理/排队中、用量与费用“未知（待上游回执）”、任务列表与 390px 横向区域，与研发 `speech-async-task-390.png` 语义一致。

## 8. 未验、Blocked 与残余风险

- **真实 MiniMax 异步：Blocked**。无 `REALPROVIDER_SPEECH_ASYNC_ENV_FILE`；未发起付费请求；账号是否开通、真实状态字符串、`file_id`/下载字段与真实用量回执均未验证。
- **9 小时真实等待：未执行**。以注入时钟验证取回截止；未真实等待供应商链接过期。产品保留期 24 小时与供应商 9 小时链接期是两套边界，真实环境下的长任务取回时机仍待真实账号验证。
- **供应商下载明文例外**：仅受控 HTTP 上游可用；真实 MiniMax 链接为 HTTPS，按默认路径。未对真实供应商验证明文拒绝路径（受控边界用例已覆盖）。
- **切换租户迟到响应竞态**：本轮未单独构造 UI 用例；该区域未改动，沿用首轮代码核对，列为后续增强。
- 固定回归中真实组（Seedance/语音/流式/异步）均 `not_run/private_config_absent`，不是产品失败。

## 9. 环境与清理

- 浏览器工具每次运行自建隔离 SQLite（schema 10）、受控 HTTP 上游与进程内生产处理器，结束即关闭；未遗留监听服务。
- 临时文件、Go 缓存、隔离副本均在 Git 忽略的 `test-results/qa-accept-exec19/`；未修改候选源码、数据库记录、选测/忽略规则或权限。
- 任务文档目录只写脱敏报告、日志、截图与夹具文本；无凭据、原文、音频或本机私有配置。

## 10. Go / No-Go

- **Go**：上轮 P1 已修复并由产品用例、独立夹具与真实浏览器旅程三方复验；固定回归与架构审查同候选通过；无新增阻塞缺陷。
- 真实 MiniMax 异步能力保持 **Blocked**，不构成受控范围内的产品失败，但需在提供私有配置后单独验收。
- 建议进入人工确认；若 Owner 要求真实供应商证据，需提供 `REALPROVIDER_SPEECH_ASYNC_ENV_FILE` 后单跑 `real-speech-async-private` 组。
