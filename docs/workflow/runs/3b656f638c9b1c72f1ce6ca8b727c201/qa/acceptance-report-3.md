# 独立验收报告（第 4 轮架构返工后复验）：MiniMax 文本转语音与系统音色（Issue #174）

- Run：`3b656f638c9b1c72f1ce6ca8b727c201`；节点 qa；执行 31；日期 2026-12-03
- 需求/设计：[requirements.md](../requirements.md)（AC-1～AC-11 冻结编号）、[design.md](../design.md)
- 基线：main `4fa636bc54aedffe5795f421e320f30bda75dde1`；本 Run 改动在工作树（候选方式）
- 候选：工作树 `working_tree_sha256=bdb38e385ae3d4b159f4f1bbe06833ef1c0a973498ffe5c713ad0e486d9f494a`（273 files）；
  审查候选 commit `e950281675faf5f35b087c383bdca373084ff21a`（QA 逐字节比对 6,381 个 blob，全部一致）
- 验收模式：**短轮复验**。上一轮全量验收（[acceptance-report-2.md](acceptance-report-2.md)，执行 21）结论 Go；
  本轮差异仅为执行 28 的架构结构返工（5 条 finding 处置），先做差异分析，再复跑失败/相邻边界、核心用户旅程与公共门禁。
- 结论：**通过，可交人工确认（Go）**。AC-1～AC-11 在当前候选均有同版证据；无未关闭 P0/P1/P2；
  仅保留一条与上轮相同的 P3 测试选择观察。真实 MiniMax 复用同版固定回归 `real-speech-private` 回执，QA 未新增计费调用。

## 1. 版本锁定与同版核对

| 项 | 结果 |
|---|---|
| 固定 Change 回归（tests 执行 29） | 回执 `test-results/verification/20261203T015444Z-3273275145/`；`gate_exit=0`、`exit_code=0`、`failed_commands=0`、`source_unchanged=true`、`candidate_unchanged=true`；`verify.log` 1,111,380 字节未截断 |
| 回执候选摘要 | `source_before=source_after=bdb38e38…`（273 files） |
| QA 重算候选摘要 | `go run ./tests/evidence` → `bdb38e385ae3d4b159f4f1bbe06833ef1c0a973498ffe5c713ad0e486d9f494a`，与回执一致（独立测试前后各一次，结果相同） |
| 架构审查（code_review 执行 30） | `harness-output/review.json`：candidate `e9502816…`、base `4fa636b`、`architecture_model_status=no_findings`、`regressions=0`、`baseline_findings=0`、`advisories=0`、`unresolved=0`、`source_unchanged=true`、exit 0 |
| 候选一致性 | 候选 commit 的 6,381 个文件 blob 与当前工作树逐字节一致：0 不一致、0 缺失 |
| 架构快照 | QA 重跑 `python3 -I .harness/archcheck/inspect_project.py`：`conformant`，snapshot `bda45646…`，与 disposition `candidate_snapshot` 相同 |
| 私有引用 | `test-results/private/minimax-tts.env` 存在、权限 `0600`、被 `.gitignore` 的 `test-results/` 忽略；候选 commit 与任何证据中均无该文件；QA 未读取/回显其内容 |
| 依赖 | Go 1.27.4；playwright 1.59.1 / react 19.3.1 / vite 7.3.8 / typescript 5.9.3 / Chromium 147（candidate/node_modules，来自门禁回执） |

## 2. 差异分析（相对上轮 QA 已验证候选 `5ba41d19`）

执行 28 只做架构结构返工，未改产品语义（开发交接与本轮核对一致）：

| 变更 | 性质 | 对用户行为的影响 |
|---|---|---|
| `speech_store.go` 新增 `admitSpeechSynthesis`/`settleSpeechSynthesis`/`reconcileSpeechSynthesis`/`loadSpeechAudio`/`readBackSpeechClaim` | 事务编排移入操作级原子存储 | 无：授权→校验→价格→幂等→受理→结算顺序不变 |
| `speech_lifecycle.go` 只保留授权顺序、事务外厂商调用与结果映射 | 删除 use case 内事务/SQL | 无：仍单次上游调用、不重试、幂等读回 |
| 新增 `speech_runtime.go`；`server.go` 只保留 `speech speechRuntime` | 单一运行时组件 | 无 |
| `speech_policy.go` 新增 `speechCharacterCount`/`speechCallableModels`；`kindRateUnit` 从能力表派生 | 规则单一 owner | 无：字符上限/计数、授权投影、费率单位不变 |
| `shared/api.ts` 新增 `url()` 与类型化 `RequestOptions.keyID`；`shared/format.ts` 新增 `characterCount`；`speech.tsx`/`editors.tsx` 改用 | 前端传输/计数 helper 收敛 | 无：请求路径、头名、同源音频 URL、页面 DOM/文案不变 |
| `speech_test.go` / `web/tests/api.test.ts` / `format.test.ts` / `speech.test.tsx` | 测试更新 | 仅结构契约新增/改名；产品行为断言无删除或弱化（逐 hunk 核对） |

结论：不需要升级为全量验收；本轮按短轮复验执行「结构契约 → 语音行为 → 用户旅程 → 公共门禁 → 真实回执复核」。

## 3. 本轮独立执行

| 验证 | 结果 | 证据（本轮新建） |
|---|---|---|
| 项目浏览器工具 `run`，scope=default（1280/1440/390，真实 Go 生产处理器 + 显式受控上游） | 三视口全部 `console-real-go-ui=passed`；含语音建模型/授权/字符价、服务端音色、16/10000 计数、生成、Request ID、播放器、MP3 下载、日志详情字符/费用一致、空列表→鉴权失败→重试、上游拒绝不出现播放器 | `evidence/exec31-browser-console.log`、`exec31-speech-form-1280.png`、`exec31-speech-result-1280.png`、`exec31-speech-form-390.png`、`exec31-speech-result-390.png`、`exec31-overview-nav-1280.png` |
| `go test -race -count=1 ./internal/relay -run '^TestSpeech'` | 20/20 顶层用例 PASS（含 11 子例权限矩阵、9 子例故障矩阵） | `evidence/exec31-speech-tests.log` |
| 架构返工结构契约（5 用例） | `TestSpeechLifecycleDelegatesAtomicOperations`、`TestSpeechRuntimeHasOneOwner`、`TestSpeechCharacterCountHasOneOwner`、`TestSpeechGrantProjectionLivesWithPolicy`、`TestKindRateUnitDerivesFromCapabilities` 全部 PASS | `evidence/exec31-speech-structure-tests.log` |
| `vitest web/tests/{speech,api,format}.test.tsx` | 3 文件 / 21 测试 PASS | `evidence/exec31-web-tests.log` |
| CLI 部署契约（`cmd/model-relay`） | `TestDeploymentContractAndIdempotentUpgradeCLI`、`TestCLIServeRejectsLegacySchema`、`TestCLISQLitePathLifecycle`、`TestCLIManagementConfigurationContract` 4/4 PASS | `evidence/exec31-cmd-tests.log` |
| 受控计费比较（不调用供应商） | `TestSpeechBillingComparisonCatchesMismatches`、`TestSpeechBillingComparisonReadsProductFields` PASS | `evidence/exec31-realprovider-controlled.log` |
| 错误码词典 | `go test ./tests/errorcodes` PASS | `evidence/exec31-errorcodes-tests.log` |
| 架构静态检查 | `conformant`，snapshot `bda45646…` | `evidence/exec31-architecture-summary.md` |
| 固定回归日志复核 | 261 顶层 PASS / 0 FAIL / 0 panic；唯一 SKIP 为与语音无关的 `TestConsoleClockRecoveryWorker`；20 个 `TestSpeech*` 全部在宿主 PASS；`real-speech-private` exit 0 | `evidence/exec31-fixed-regression-summary.md`、`evidence/exec31-real-speech.md` |
| 研发 before/after 截图核对 | `speech-before-overview-1280`（schema 7，导航无“语音合成”）与 `speech-after-overview-1280` / `speech-after-form-1280` / `speech-after-result-1280`（schema 8，导航、语音表单/结果与当前候选一致）同场景、同视口成对；QA 三视口截图独立复现同一界面 | `../development/evidence/*.png`、`exec31-*.png` |

## 4. AC 逐条结果

| AC | 结果 | 证据（类型：独立实测 / 同版回执 / 代码核对） |
|---|---|---|
| **AC-1 能力接入与模型配置** | 通过 | 独立实测 CLI 部署契约 4/4（`init=8`、`serve` 仅 schema 8、`upgrade`、`backup/restore` 域、旧 schema 拒绝）；同版回执中 schema 6/7→8 守恒、显式升级、安装恢复用例 PASS；独立浏览器旅程创建 speech 模型、租户/Key 授权、字符价并显示费率；`TestSpeechAuthorizationAndPricingGates` 覆盖双入口能力错配；架构 conformant |
| **AC-2 正式入口与系统音色** | 通过 | 独立浏览器三视口：导航“语音合成”、仅列可用 Key/授权模型、服务端 `male-qn-qingse`/青涩青年音色与 `fetched_at`、页面无凭据/上游地址/厂商链接；空列表→鉴权失败→重试成功；`TestSpeechVoiceFailureAndEmptyStates`、组件测试（失败/空列表/重试/切换清空/迟到响应丢弃）独立 PASS |
| **AC-3 输入限制与参数** | 通过 | `TestSpeechInputValidationNeverCallsProvider` 独立 PASS：空白、10,001 字符、speed/vol/pitch 越界、非法音色 400 且上游命中 0；恰好 10,000 emoji 合法；浏览器计数 16/10000、参数默认值与范围；组件计数用例 PASS |
| **AC-4 合法生成、试听与下载** | 通过 | 独立浏览器：一次生成 → 一条成功请求，Request ID、`<audio>` 同源 src、MP3 下载名；`TestSpeechVoicesCacheAndSynthesisJourney`（上游调用 1、字节一致、下载 disposition、同操作重放同请求、不同输入 409）与 `TestSpeechExpiredIdempotentReplay`（保留期外同标识 expired、不新增调用/费用、音频 410）独立 PASS |
| **AC-5 用量、费用与日志关联** | 通过 | 独立浏览器同一 Request ID 直接比较：`usage_characters`/`confirmed_characters`/`charge_entries[0].characters`=16，`charge_entries` fee/cost 与合成响应一致，详情渲染同一费用；同版真实回执 32 字符 / fee 32 / cost 16 / `charge_entries` 一致；未知用量 pending 与补录、未定价前置拒绝、token 列 NULL/“不适用”由持久用例覆盖 |
| **AC-6 权限拒绝** | 通过 | `TestSpeechPermissionDenialMatrix` 独立 PASS（11 子例：无会话/未知 Key/他租户 Key/停用 Key 401，未授权模型 403，暂停租户 403，tenant calls/RPM/并发/预算与 key calls 429；每例断言上游命中 0、无成功记录/费用）；双入口能力错配见 AC-1；跨租户 404 见 AC-8 |
| **AC-7 上游失败与错误不可当音频** | 通过 | `TestSpeechFailureMatrix` 独立 PASS（9 子例：HTTP 401/429/503、余额/敏感/参数业务码、`data.status≠2`、坏 hex、非 MP3、超时；均 JSON、无音频、失败状态、零费用、带 request_id）；浏览器受控拒绝显示中文原因且不出现播放器 |
| **AC-8 租户隔离、临时保留与清理** | 通过 | `TestSpeechRetentionExpiryAndTenantIsolation`（他租户 404 无字节、24h 边界 410、BLOB 清空、账务保留）、`TestSpeechRetentionWorkerRestartAndCleanup`（0600、启动/周期清理、重启窗口内同字节可读、幂等、账务不变）、`TestSpeechRestartInterruptsStartedRequest` 独立 PASS |
| **AC-9 真实与受控证据分离** | 通过 | 受控浏览器显式 `provider=controlled_http_not_supplier`；真实 MiniMax 由同版固定回归 `real-speech-private` 用工作区私有引用执行：327 个系统音色、`speech-2.8-hd`+`male-qn-qingse`、32 字符、MP3 65,652 字节、fee 32/cost 16、响应/详情/`charge_entries` 一致；报告脱敏，不含凭据/地址/文本/原文 |
| **AC-10 固定回归与架构审查** | 通过 | `make verify-change` 同版 exit 0、无截断、仅 1 个无关 SKIP；20 个语音持久用例宿主 PASS；架构复审 0 findings、0 regressions、候选与工作树逐字节一致；实现记录 AC→测试映射使用实际用例名 |
| **AC-11 相邻行为与数据安全** | 通过 | 同版全量 `go-relay` 704.6s exit 0，含 chat/SSE/embeddings/video/Playground/Keys/日志/用量/账单与迁移；独立 CLI 生命周期、错误码、组件测试 PASS；字符未混入 token 列、失败不计费；无改库或弱化断言迹象；工作树摘要执行前后一致 |

**不构成通过项复核**：未用静态原型或受控夹具冒充真实联调；未知用量未以 0 冒充；字符未混入 token；错误 JSON 未被当作音频；浏览器与回归均有退出码与完整日志。

## 5. 缺陷与问题

本轮**未发现新的 P0/P1/P2**；上一轮 QA-1～QA-7 均保持关闭（对应用例本轮独立复跑 PASS）。

- **P3（沿用上轮观察，非阻塞）**：`make verify-change` 的 `cmd-entry` 规则只扩到 `make verify-quick-gates`，该组不执行 `cmd/model-relay` 包测试。QA 已独立执行该包 4 个部署契约用例（本轮 4/4 PASS）；schema 8 迁移另有 `internal/relay` 用例在固定回归中覆盖。建议后续把 CLI 合约测试纳入固定选择，不影响本次验收。
- 真实供应商仅覆盖一次成功路径（系统音色 + 短文本合成）；账号侧限流/余额/权限失败仍由受控故障矩阵覆盖，未额外触发以避免计费。记录为已知边界，不是缺陷。

## 6. 证据边界与未验项

- **真实 MiniMax**：复用同版固定回归回执（`test-results/verification/20261203T015444Z-3273275145/real-speech.md`，复制为 `evidence/exec31-real-speech.md`）。QA 未新增计费调用；真实账号权限与额度以该实际响应为准；供应商实收账单未核验（平台费用口径）。
- **受控上游**：浏览器工具为 `controlled_http_not_supplier`，只证明产品协议处理，不替代真实联调。
- **浏览器音频**：headless 播放器显示 0:00/0:00，按设计 §9 不以真实解码时长为通过条件；已断言同源 URL、MP3 字节与下载文件名。
- **未在本会话执行**：`make verify-change` 全量重跑（按平台分工复用 tests 执行 29 同版回执）。本轮无需 loopback 监听用例；沙箱限制未影响任何断言。
- **环境恢复**：QA 临时文件只写入 `test-results/qa-exec31/`（Git 忽略）；未改产品源码、数据库或私有引用；工作树摘要复验前后均为 `bdb38e38…`。

## 7. 质量趋势

- 执行 28 的 5 条架构 finding 全部在复审中归零（`regressions=0`、`baseline_findings=0`），结构契约新增为持久测试；行为测试与用户旅程无回归。
- 相对上轮：无新增缺陷、无复发；覆盖真实性保持（真实/受控分离、同版回执、逐字节候选核对）。
- 质量评估：**持平偏好**——结构可维护性提高，用户可见质量与上轮一致。

## 8. 判定

**Go** —— AC-1～AC-11 在当前候选全部通过，无未关闭 P0/P1/P2；固定回归、架构审查与独立 QA 证据同版、可复验。建议进入人工确认，并沿用已核验的 1280 成对 before/after 作为 PR 正文展示（390 作为 AC-2 窄窗口证据）。

## 9. 本轮产物

- 本报告：`qa/acceptance-report-3.md`
- 固定回归复核：`qa/evidence/exec31-fixed-regression-summary.md`
- 架构审查复核：`qa/evidence/exec31-architecture-summary.md`
- 浏览器旅程日志：`qa/evidence/exec31-browser-console.log`
- 独立测试日志：`qa/evidence/exec31-speech-tests.log`、`exec31-speech-structure-tests.log`、`exec31-web-tests.log`、`exec31-cmd-tests.log`、`exec31-realprovider-controlled.log`、`exec31-errorcodes-tests.log`
- 真实语音脱敏回执副本：`qa/evidence/exec31-real-speech.md`
- 独立三视口截图：`qa/evidence/exec31-speech-form-1280.png`、`exec31-speech-result-1280.png`、`exec31-speech-form-390.png`、`exec31-speech-result-390.png`、`exec31-overview-nav-1280.png`
