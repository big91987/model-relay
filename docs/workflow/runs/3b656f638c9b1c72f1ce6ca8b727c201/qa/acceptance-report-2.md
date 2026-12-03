# 独立验收报告（复验）：MiniMax 文本转语音与系统音色（Issue #174）

- Run：`3b656f638c9b1c72f1ce6ca8b727c201`；节点 qa；执行 21；日期 2026-12-03
- 需求/设计：[requirements.md](../requirements.md)（AC-1～AC-11）、[design.md](../design.md)
- 基线：main `4fa636bc54aedffe5795f421e320f30bda75dde1`
- 候选（工作树）：`working_tree_sha256=cafce2f483eaa41b1b65753c8016b0965df2cfa70ae045408a2429708e720145`（272 files；QA 复验前后各重算一次，结果相同）
- 结论：**通过，可交人工确认**。AC-1～AC-11 在当前候选全部有同版证据；上一轮 QA-1～QA-7 已逐项关闭；无未关闭 P0/P1。真实 MiniMax 合成由同版固定回归的私有用例执行并保留脱敏回执，QA 按“不增加计费调用”约束复核回执而不重复付费调用。
- 上轮报告：[acceptance-report.md](acceptance-report.md)（执行 14，结论“不通过，需研发处理”）。

## 1. 版本锁定与同版核对

| 项 | 结果 |
|---|---|
| HEAD | `4fa636b`（基线提交；本任务全部改动在工作树，属预期） |
| 工作树摘要 | `cafce2f4…`（272 files），与固定回归 `source_before/after` 完全一致；QA 写完本报告与证据后重算仍相同 |
| 固定回归（tests 执行 19） | `test-results/verification/20261203T005503Z-751167844/`，`gate_exit=0`、`failed_commands=0`、`source_unchanged=true`、日志 1,106,221 字节未截断 |
| 架构审查（code_review 执行 20） | `harness-output/review.json`：candidate `5ba41d19…`、base `4fa636b`、`architecture_model_status=no_findings`、`regressions=0`、`unresolved=0`、`source_unchanged=true`、exit 0 |
| 候选一致性 | QA 对 code_review 候选 commit 的全部 6,360 个文件 blob 与工作树逐字节比对：0 不一致、0 缺失 |
| 架构快照 | QA 重跑 `python3 -I .harness/archcheck/inspect_project.py`：`conformant`，snapshot `321eb658…`，与回执 `candidate_snapshot` 相同 |
| 私有引用 | `test-results/private/minimax-tts.env` 存在、权限 `0600`、被 `.gitignore` 的 `test-results/` 忽略；QA 未读取其内容，未进入截图/日志/归档/Git |

## 2. 本轮独立执行

| 验证 | 结果 | 证据（本轮新建） |
|---|---|---|
| 项目浏览器工具 `run`，scope=default（1280/1440/390，真实 Go 生产处理器 + 显式受控上游） | 三视口全部 passed；`provider=controlled_http_not_supplier` | `evidence/exec21-browser-console.log`、`exec21-speech-form-*.png`、`exec21-speech-result-*.png`、`exec21-overview-nav-1280.png` |
| `go test -race ./internal/relay -run '^TestSpeech' -v` | 17/17 顶层用例 PASS（含权限矩阵 11 子例、故障矩阵 9 子例） | `evidence/exec21-speech-tests.log` |
| `vitest web/tests/speech.test.tsx` | 8/8 PASS | `evidence/exec21-web-speech-tests.log` |
| 迁移/生命周期：`TestConsoleMigrationConservation`、`TestVideoSchemaSixMigrationConservesData`、`TestExplicitUpgradeConservation`、`TestInstallationRecovery`、`TestLockIsBoundToTheDatabaseFile` | PASS（schema 8 守恒与升级） | `evidence/exec21-migration-tests.log` |
| 受控计费比较：`TestSpeechBillingComparisonCatchesMismatches`（11 类偏差）、`TestSpeechBillingComparisonReadsProductFields` | PASS；真实用例无私有配置时 Skip（本轮不新增计费调用） | `evidence/exec21-realprovider-controlled.log` |
| CLI 部署契约：`TestDeploymentContractAndIdempotentUpgradeCLI`、`TestCLIServeRejectsLegacySchema`、`TestCLISQLitePathLifecycle`、`TestCLIManagementConfigurationContract` | PASS（确认 schema 8 的 `init/serve/upgrade/backup/restore` 契约与旧 schema 拒绝） | `evidence/exec21-cmd-tests.log` |
| 架构检查 | conformant（见 §1） | `evidence/exec21-architecture-summary.md` |
| 固定回归日志复核 | 714 PASS / 0 FAIL / 0 panic；唯一 SKIP 为 `TestConsoleClockRecoveryWorker`（仅隔离恢复子进程运行，非语音缺口）；17 个 `TestSpeech*` 全部在宿主执行并 PASS | `evidence/exec21-fixed-regression-summary.md` |
| 研发 before/after 截图核对 | `speech-before-overview-1280`（schema 7，导航无“语音合成”）与 `speech-after-*`（schema 8，导航含“语音合成”，表单/结果与当前候选一致）均相符；上轮 QA-5 已关闭 | `../development/evidence/*.png`、`exec21-*.png` |

### 2.1 环境限制（不改变产品结论）

- Agent 内沙箱禁止 `127.0.0.1:0` 监听与子进程信号：`TestHTTPRestartAndBackup`、`TestCLIInstallationCommands` 的端口占用检查、以及 `tests/verify` 的网关子进程用例在本会话失败，原因均为 `bind: operation not permitted` / `signal: terminated`，不是断言失败。对应行为由同版宿主固定回归回执覆盖（`go-relay`、`go-tests-verify`、`go-tests-browser` 均 exit 0），另见 `evidence/exec21-harness-tests.log` 中明确的环境错误前缀。
- 观察（P3，非阻塞）：`make verify-change` 的 `cmd-entry` 规则只扩到 `make verify-quick-gates`，该组不执行 `cmd/model-relay` 包测试。QA 已独立执行该包（关键契约用例 PASS，仅端口占用检查受沙箱限制），并确认 schema 8 的部署契约另有 `internal/relay` 迁移用例在固定回归中覆盖。建议后续把 CLI 合约测试纳入固定选择，不影响本次验收。

## 3. AC 逐条结果

| AC | 结果 | 证据（类型：独立实测 / 同版回执 / 代码核对） |
|---|---|---|
| **AC-1 能力接入与模型配置** | 通过 | 独立实测 schema 6/7→8 迁移守恒、显式升级与安装恢复用例 PASS；CLI 部署契约独立 PASS（`init=8`、`serve` 仅 8、`upgrade` 1→7、`backup/restore` 域为 8、旧 schema 被拒绝）；浏览器旅程实际创建 speech 模型、配置字符价格、授权租户与 Key，目录显示字符费率；`TestSpeechAuthorizationAndPricingGates` 断言双向能力错配；架构 conformant |
| **AC-2 正式入口与系统音色** | 通过 | 独立浏览器三视口：导航进入“语音合成”、Key/模型仅列可用项、服务端返回 `male-qn-qingse`/青涩青年音色与 `fetched_at`；页面无凭据/上游地址/厂商链接；本轮 `TestSpeechVoiceFailureAndEmptyStates` PASS（空列表 200 `[]` 无占位、鉴权/HTTP/畸形分别可区分、失败不缓存）；浏览器 `speech-voice-recovery` 空列表→鉴权失败→重试成功；组件用例覆盖失败文案与重试、切换租户/模型清空、迟到响应丢弃 |
| **AC-3 输入限制与参数** | 通过 | `TestSpeechInputValidationNeverCallsProvider` PASS：空白、10,001 字符、speed/vol/pitch 越界、非法音色均 400 且上游命中 0；恰好 10,000 个 emoji 合法；浏览器计数 16/10000、参数显示默认与官方范围；组件用例覆盖码点计数与本地拒绝 |
| **AC-4 合法生成、试听与下载** | 通过 | 独立浏览器：一次生成 → 一条成功请求，Request ID、`<audio>` 同源 `src`、下载文件名 `.mp3`；`TestSpeechVoicesCacheAndSynthesisJourney` 断言上游调用数 1、音频字节与上游一致、下载 disposition、同操作标识重放同一请求且调用数仍 1、不同输入 409；`TestSpeechExpiredIdempotentReplay` 断言保留期外同一标识返回同一请求、`audio_state=expired`、不新增调用/费用、音频端点 410；页面提供调用日志入口 |
| **AC-5 用量、费用与日志关联** | 通过 | 浏览器同一旅程直接比较同 Request ID 详情：`usage_characters`/`confirmed_characters`/`charge_entries[0].characters` 均为 16，详情费用/成本与结果一致，详情面板渲染同一费用；`TestSpeechUnknownUsageStaysPendingUntilReconciliation` 覆盖未知用量 pending 与补录；`TestSpeechAuthorizationAndPricingGates` 覆盖未定价前置拒绝；token 列在列表/详情为 NULL 且页面显示“不适用”；真实回执（同版）响应/详情/计费明细 32 字符、fee 32、cost 16 一致 |
| **AC-6 权限拒绝** | 通过 | `TestSpeechPermissionDenialMatrix` 11 子例 PASS：无会话/未知 Key/他租户 Key/停用 Key 401、未授权模型 403、暂停租户 403、tenant calls/RPM/并发/预算与 key calls 429；每例断言上游命中 0、无成功记录、无 `charge_entries`；跨租户访问 404 见 AC-8；双入口能力错配见 AC-1 |
| **AC-7 上游失败与错误不可当音频** | 通过 | `TestSpeechFailureMatrix` 9 子例 PASS：HTTP 401/429/503、余额/敏感内容/参数业务码、`data.status≠2`、坏 hex、非 MP3、超时；均为 JSON、无音频、请求为失败、零费用、带 request_id；浏览器受控拒绝显示中文原因且不出现播放器；用户可用新操作标识重试，不自动重放 |
| **AC-8 租户隔离、临时保留与清理** | 通过 | `TestSpeechRetentionExpiryAndTenantIsolation`：他租户 404 且无字节、读时 24h 边界 410、BLOB 清空、请求/费用保留、清理幂等；`TestSpeechRetentionWorkerRestartAndCleanup`：数据库 0600、重启后启动即清理过期字节、保留期内音频同字节可读、周期 ticker 清理、二次清理 0 行且账务不变；`TestSpeechRestartInterruptsStartedRequest` 覆盖生成中重启 `process_interrupted`、无音频/费用 |
| **AC-9 真实与受控证据分离** | 通过 | 受控浏览器显式标注 `controlled_http_not_supplier`；真实 MiniMax 由同版固定回归 `real-speech-private` 用工作区私有引用执行：系统音色 327 个、`speech-2.8-hd` + `male-qn-qingse`、32 字符、MP3 64,500 字节、fee 32/cost 16 微美元、响应/详情/charge_entries 一致；回执报告不含凭据、上游地址、文本或厂商原文；QA 未重复计费调用，按 2184 号补充约束执行 |
| **AC-10 固定回归与架构审查** | 通过 | `make verify-change` 同版 exit 0、无截断、仅 1 个与语音无关的隔离恢复 SKIP；17 个语音持久用例在宿主全部 PASS；架构复审 0 findings、候选与工作树逐字节一致；实现记录的 AC→持久测试映射已使用实际用例名（上轮 QA-7 关闭） |
| **AC-11 相邻行为与数据安全** | 通过 | 同版全量 `go-relay` 714 PASS，含 chat/SSE/embeddings/video/Playground/Keys/日志/用量/账单；独立迁移与 CLI 生命周期用例 PASS；`charge_entries`/`request_prices` 显式列改造由既有 token 计费用例覆盖；无改库或弱化断言迹象 |

**不构成通过项复核**：未使用静态原型、受控夹具冒充真实联调（真实/受控分别报告）；未知用量未以 0 冒充；字符未混入 token 列；错误 JSON 未被当作音频；浏览器与回归均有退出码与完整日志。

## 4. 上一轮问题关闭情况

| 编号 | 上轮问题 | 本轮核对 |
|---|---|---|
| QA-1（P1） | 受控音色失败/空列表未沉淀 | 已关闭：`TestSpeechVoiceFailureAndEmptyStates`、组件失败/空列表/重试/切换清空用例、浏览器 `speech-voice-recovery` 三视口 |
| QA-2（P1） | 保留期外幂等重放与过期页提示 | 已关闭：`TestSpeechExpiredIdempotentReplay`、组件“音频已过期”且无播放器/下载用例 |
| QA-3（P1） | 语音路由权限矩阵 | 已关闭：`TestSpeechPermissionDenialMatrix` 11 子例，每例上游命中 0 |
| QA-4（P1） | 保留 worker 与重启清理 | 已关闭：`TestSpeechRetentionWorkerRestartAndCleanup`（0600、启动/周期清理、幂等、账务不变） |
| QA-5（P3） | 研发 after-overview 截图与候选不符 | 已关闭：`speech-after-overview-1280.png` 导航已含“语音合成”，与候选和 QA 截图一致 |
| QA-6（P3） | 浏览器未比较日志费用与结果费用 | 已关闭：同一旅程比较详情 `usage/confirmed/charge_entries/fee/cost` 并渲染详情费用（`diagnostics.speech_ledger_fee_match`） |
| QA-7（P3） | 实现记录映射与实际用例名不符 | 已关闭：实现记录 AC-2/4/5/6/8 映射已改为实际持久用例名 |

## 5. 证据边界与未验项

- **真实 MiniMax**：复用同版固定回归回执（`test-results/verification/20261203T005503Z-751167844/real-speech.md`，已复制为 `evidence/exec21-real-speech.md`）。QA 未新增计费调用；真实账号权限与额度以该实际响应为准，供应商实收账单未核验（平台费用口径）。
- **受控上游**：浏览器 `provider=controlled_http_not_supplier`，只证明产品协议处理，不替代真实联调。
- **浏览器音频**：headless 播放器显示 0:00/0:00，按设计 §9 不以真实解码时长为通过条件；已断言音频同源 URL、MP3 字节与下载文件名。
- **未在本会话执行**：宿主 loopback 监听类测试（沙箱限制，见 §2.1）、`make verify-change` 全量重跑（按平台分工复用 tests 执行 19 同版回执）。二者均有同版宿主回执或独立实测替代，不构成 AC 缺口。
- **环境恢复**：QA 临时文件仅写入 `test-results/qa-exec21/`（Git 忽略），未改产品源码、数据库或私引用；工作树摘要复验前后一致。

## 6. 质量趋势

- 上轮 4 个 P1 证据缺口与 3 个 P3 证据质量问题全部关闭，并沉淀为持久测试/浏览器断言，不是一次性探针。
- 新增架构返工（执行 18）后复审 0 findings，候选与回执逐字节一致；本轮未发现复发缺陷或新 P0/P1。
- 覆盖真实性提高：真实供应商回执与受控夹具分离，且 AC-5 真实字符/费用一致性由类型化比较与 11 类受控反例证明。
- 剩余风险：真实供应商仅一次成功路径（系统音色 + 短文本合成），供应商侧限流/余额失败仍由受控故障矩阵覆盖，真实账号异常未逐一触发（避免额外计费）；记录为已知边界。

## 7. 判定

**Go** —— AC-1～AC-11 全部通过，上一轮问题全部关闭，无未关闭 P0/P1；证据同版、可复验。建议进入人工确认。

## 8. 本轮产物

- 本报告：`qa/acceptance-report-2.md`
- 固定回归复核：`qa/evidence/exec21-fixed-regression-summary.md`
- 架构审查复核：`qa/evidence/exec21-architecture-summary.md`
- 浏览器旅程日志：`qa/evidence/exec21-browser-console.log`
- 独立测试日志：`qa/evidence/exec21-speech-tests.log`、`exec21-web-speech-tests.log`、`exec21-migration-tests.log`、`exec21-realprovider-controlled.log`、`exec21-cmd-tests.log`、`exec21-harness-tests.log`
- 真实语音脱敏回执副本：`qa/evidence/exec21-real-speech.md`
- 独立三视口截图：`qa/evidence/exec21-speech-form-1280.png`、`exec21-speech-form-1440.png`、`exec21-speech-form-390.png`、`exec21-speech-result-1280.png`、`exec21-speech-result-1440.png`、`exec21-speech-result-390.png`、`exec21-overview-nav-1280.png`
