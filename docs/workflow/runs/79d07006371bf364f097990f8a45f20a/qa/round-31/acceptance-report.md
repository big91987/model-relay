# Issue #184 独立验收报告（round 31）：支持文字描述设计音色并选用朗读

- 日期：2026-12-04
- Run：`79d07006371bf364f097990f8a45f20a`；节点 `qa`；执行 31；冻结工作流版本 31
- 仓库/分支：`model-relay` @ `workflow/79d07006371bf364f097990f8a45f20a`；基线 `f4a9f8cc2646fb91a7349b071ce1d4f8cabeede2`
- 候选：工作区 `working_tree_sha256=7d7e2ba31b9e00949f8968d76d8151e823e0403ad3d3c897f46c2cb13b93b521`（`go run ./tests/evidence`；三个临时探针移除后复核同值）
- 架构快照：本机 `make architecture-check` 输出 `status=conformant`、`snapshot=816a974ccbde13243ad7f16810d1e0adc38fb57c077c6f145c212b91122dae70`，与执行 23 模型实际审查、执行 30 复用的 candidate snapshot 完全相同
- 同版对齐：固定回归由 tests 执行 29 以 `mode=reused original_seq=22` 返回原执行 22 回执（`fixed_test_input=c9f46e4d…`、基线 `f4a9f8c`、exit 0）；架构审查由 code_review 执行 30 复用执行 23 的模型结论（`source_unchanged=true`、`model_scope_sha256=462b4cb5…`、`no_findings`）
- 本轮背景：development 执行 28 只按用户回退要求校正结构化交接截图元数据（before 1 张、after 1 张，同为 1280 场景/视口）；产品源码、测试、文档与既有 PNG 均未改动，候选与执行 22/23/24 相同
- 证据目录：本轮独立目录 `qa/round-31/`；`qa/acceptance-report.md`、`qa/evidence/`、`qa/round-24/` 原样保留，不覆盖
- 结论：**通过（Go）**。受控范围内 AC-1～AC-10 通过；真实 MiniMax 设计/查询/删除/合成为 **Blocked / Not Run**（无私有配置，未向第三方发送任何请求），按需求 AC-8 如实区分，不用受控夹具替代。

## 1. 本轮实际执行

| 检查 | 结果 | 证据 |
|---|---|---|
| 候选一致性与同版核对 | **Pass** 工作区 `7d7e2ba3…` 与固定回执 `source_before/after` 相同；审查后无源码文件变更；本机架构快照 `816a974c…` 与模型审查快照相同 | `evidence/candidate-and-gates.log` |
| 固定回归（tests 执行 29 复用执行 22 原回执） | **Pass** exit 0、`gate_exit=0`、`failed_commands=0`、`candidate_unchanged/source_unchanged=true`；`--- FAIL` 0；1 个既有 `TestConsoleClockRecoveryWorker` SKIP；full-quick 467s、go-tests-browser 23s、go-tests-realprovider 4.5s、go-relay race 1074.6s；六个私有 post 组均 `not_run/private_config_absent` | `test-results/verification/20261204T124828Z-588585410/state.json`、`verify.log`；摘要见 `evidence/candidate-and-gates.log` |
| 架构审查（code_review 执行 30 复用执行 23） | **Pass** `no_findings`、`regressions=0`、`baseline_findings=0`、`advisories=0`、`unresolved=0`、`source_unchanged=true`、`changed_paths=28`、`model_called=false`、`model_reused_from=23`；archcheck exit 0 | `harness-output/review.json`；摘要见 `evidence/candidate-and-gates.log` |
| 本机架构边界检查（独立执行） | **Pass** `status=conformant`，快照与模型审查相同（`evidence/architecture-check.log`） | 同左 |
| 设计/私有音色/reconciliation Go 定向（独立执行） | **Pass** 22 个顶层用例及全部子用例，13.9s | `evidence/go-test-design.log` |
| React 语音组件（独立执行） | **Pass** 3 文件 26 用例（含 `speech-design` 9 用例），3.1s | `evidence/vitest-speech.log` |
| 项目浏览器真实 Go 服务旅程（1280/1440/390） | **Pass** 105.3s / 104.9s / 105.7s；真实 Go 处理器、schema 12、受控回环上游；设计配置→创建→试听→选定→不同文本合成→删除全流程及相邻页面 | `evidence/browser-runs.log`、`evidence/qa-screenshot-speech-design-{1280,1440,390}.png` |
| 独立边界探针 1（临时，已删除） | **Pass** 同租户其他开发者读/选定/删除/试听/目录全部拒绝、厂商命中 0；浏览/详情/列表/试听不触发生成；设计音色流式合成 409 `voice_mode_unsupported`、厂商 0 次 | `evidence/qa31-probe.log`、`evidence/qa31-probe_test.go.txt` |
| 独立重启分支探针 2（临时，已删除） | **Pass** `generating→creation_unknown`（request `submit_unknown`、pending=1、无费用、厂商 0 次）、`previewing→ready`（试听不可用、按回执+单价写 5+7 两条费用、pending=0）、`deleting→delete_unknown`（撤销选定、禁止合成、未自动删除厂商音色） | `evidence/qa31-restart-probe.log`、`evidence/qa31-restart-probe_test.go.txt` |
| 独立模式拒绝探针 3（临时，已删除） | **Pass** 设计音色提交后台长文本入口返回 409 `voice_mode_unsupported`，后台提交命中数不变 | `evidence/qa31-async-probe.log`、`evidence/qa31-async-probe_test.go.txt` |
| 前后截图核对 | **Pass** 基线 `f4a9f8c`（schema 11）无“文字设计音色”；候选（schema 12）有独立卡片、三类来源、可用候选/设计记录与费用；研发 after 1280 与本轮独立截图同场景同布局 | `development/evidence/before-speech-page-1280.png`、`development/evidence/after-speech-design-{1280,1440,390}.png`；本轮三视口截图 |
| 真实私有组 | **Blocked / Not Run** 无 `REALPROVIDER_*`/`MINIMAX_*` 环境变量、无 `test-results/private`；固定回执六个 post 组均 `private_config_absent` | `development/real-speech-design.md`；固定回执 `post_groups` |

## 2. AC 逐条结果

| AC | 结果 | 证据类型 | 证据与判断 |
|---|---|---|---|
| AC-1 能力登记、正式入口与授权边界 | **Pass** | 独立执行持久用例 + 同版回执复核 + 独立浏览器实测 | `TestSpeechDesignPermissionDenialMatrix` 覆盖 15 个拒绝场景（无会话、未知/跨租户/停用 Key、未授权模型、非语音模型、能力关闭、候选未登记、字符价缺失、暂停租户、租户/Key 各类硬限额），逐项断言 HTTP/错误码、厂商命中 0、无成功/费用/设计行；`TestSpeechDesignJourney…` 覆盖配置读写、`can_design` 与默认关闭；浏览器真实模型托管对话框开启能力并登记候选；fixed 回执 `cmd/model-relay` 部署契约与 schema 12 通过。独立执行通过。 |
| AC-2 输入校验、显式提交、幂等与无隐式生成 | **Pass** | 独立执行持久/组件用例 + 独立探针 + 同版回执复核 | `TestSpeechDesignInputValidationNeverCallsProvider`（空/超限/控制字符，厂商 0 次）、`TestSpeechDesignIdempotencyAndInFlightConvergence`（同标识重放、同内容在途收敛、不同输入冲突、终态后新标识）；React 覆盖本地拒绝与保留输入、`Idempotency-Key`、选定不发合成、切换范围清空与迟到响应丢弃（本轮 26/26 通过）；浏览器断言试听/选定不增加设计或合成调用；探针 1 确认浏览/详情/列表/试听不触发生成。 |
| AC-3 设计状态、试听与失败/未知恢复 | **Pass** | 独立执行持久用例 + 独立探针 + 同版回执复核 | `TestSpeechDesignJourney…`（受理不调厂商、阶段、试听字节与 Content-Type、回放不再调厂商、下载扩展名、账本）、`TestSpeechDesignUnknownCheckAndRecovery`（未知不重试、查无不变、命中转可用）、`TestSpeechDesignProviderFailureMatrix`（401、业务拒绝、5xx、超时、断连、缺 `voice_id`、不可读 2xx）、`TestSpeechDesignTrialUnavailableKeepsCandidate`（损坏/缺失/超大仍可选可合成）、`TestSpeechDesignTrialExpiryAndRestartRecovery`（24h 过期 410、accepted 重启失败）；探针 2 补验 `generating`/`previewing` 重启语义。 |
| AC-4 显式选定并用设计音色朗读不同文本 | **Pass** | 独立执行持久用例 + 独立浏览器实测 + 独立探针 | `TestSpeechDesignJourney…`：选定免费、重复选定幂等、用选定 `voice_id` 合成不同文本、设计/合成两条独立请求与账本 `operation_type`/`voice_source` 可区分、删除后不可合成；`TestSpeechDesignSelectionSwitchesBetweenCandidates`：改选替换、未选定旧候选拒绝、选定不触达厂商；浏览器三视口完成选定→不同文本合成且 `speech_design_creates` 不增；探针 1 确认流式组合在触达上游前拒绝，探针 3 确认后台长文本入口同样在触达上游前拒绝。 |
| AC-5 隔离、隐私与私有内容 | **Pass** | 独立执行持久用例 + 独立探针 + 独立截图核对 | `TestSpeechDesignIsolationAndRoles`（财务创建/选定/删除拒绝、他租户管理员详情 404）、`TestSpeechDesignSensitiveTextNeverLeavesAccounting`（创建/详情/列表/可用/账本/CSV/进程日志均不含描述、试听文本、十六进制；派发后密文清空；试听只存解码字节）；探针 1 独立验证同租户其他开发者的详情/选定/删除/试听/目录全部拒绝、厂商 0 次；三视口截图无描述原文、十六进制、凭据或本机路径。 |
| AC-6 删除、未知与保留清理 | **Pass** | 独立执行持久用例 + 独立探针 + 独立浏览器实测 | `TestSpeechDesignDeleteThreeStates`（失败仍可用、未知撤销选定并禁止合成、同操作重放不重复调用、新操作重试成功）、`TestSpeechDesignTrialExpiryAndRestartRecovery`（过期清 BLOB、记录/账务保留）、`TestSpeechDesignIdentifierCollisionWithCloneStaysUnknown`（复刻标识冲突 → `creation_unknown`/`speech_design_conflict`、不绑定、pending、厂商 1 次）；浏览器删除使用绑定上游、确切 `voice_id` 与 `voice_type=voice_generation`；探针 2 确认 `deleting` 重启不自动删除厂商音色且撤销选定。 |
| AC-7 额度、费用与日志一致性 | **Pass** | 独立执行持久用例 + 独立探针 + 同版回执复核 | `TestSpeechDesignFeeMatrixAndQuota`（显式 0 单价、仅单价无回执、无回执无单价、硬预算 429 且厂商 0 次）、`TestSpeechDesignProviderFailureMatrix`（明确失败 `failed`/`not_charged`/无费用条目/预占释放；未知 pending）、`TestSpeechDesignFailureReleasesFeeAndQuota`（失败释放后单份额度重试成功，随后超额 429 且厂商不增）、`TestSpeechDesignJourney…` 账本对比；探针 2 确认 previewing 重启按已保存回执与单价写 `speech_design_preview`(5) + `speech_design_voice_fee`(7) 并清零预占。React 费用三态文案通过。 |
| AC-8 受控与真实证据分离 | **Pass（真实部分 Blocked）** | 受控独立执行；真实部分 Blocked/未验 | 受控夹具显式标注测试上游（`internal/relay/speech_design_test.go`、`tests/browser/console.go`）；`real-speech-design-private` 为 `not_run/private_config_absent`；本轮未读取私有配置、未向 MiniMax 发起设计/查询/删除/合成请求；`development/real-speech-design.md` 逐项 Blocked/Not Run，未用受控结果替代。 |
| AC-9 固定回归、架构审查、独立 QA 与阶段记录 | **Pass** | 同版回执复核 + 独立架构检查 | 固定回执（执行 22，执行 29 复用）与当前候选同版、exit 0；架构审查（执行 23，执行 30 复用）无 finding，本机 archcheck 快照相同；本轮独立 QA 使用 `qa/round-31/` 并保留上轮证据；阶段与等待时间见 §5。 |
| AC-10 相邻能力与数据安全不回归 | **Pass** | 同版回执复核（整包 race/schema）+ 独立浏览器与探针 | 固定回执整包 `go test -race ./internal/relay` 1074.6s 全绿（0 FAIL），含 schema 12 升级/备份/恢复与既有语音/复刻/视频/日志/账单用例；三视口真实服务旅程覆盖 chat/SSE、视频、Playground、Keys、日志、系统/复刻/流式/后台长文本语音；探针 2 确认设计中/删除中重启不伪造成功、不自动重发、不重复计费。 |

## 3. 缺陷与遗留建议

本轮未发现新的产品行为缺陷；无 P0/P1/P2。执行 20 的两条架构 finding 已在执行 21 修复并关闭（执行 23/30 均无 finding）。

| 项 | 等级 | 状态 | 说明 |
|---|---|---|---|
| R1 同租户其他开发者的候选隔离仅有临时探针 | P3（非阻塞） | **本轮独立探针通过，仍建议沉淀持久用例** | 探针覆盖详情/选定/删除/试听/目录拒绝、厂商 0 次；交付套件仍缺同租户 developer 的持久用例 |
| R2 设计音色的流式/后台组合缺设计侧持久用例 | P3（非阻塞） | **本轮独立探针通过（流式与后台均验证）** | 后台路径另有共享 `speechVoiceEntryRefusal` 与复刻持久用例覆盖；仍建议补设计侧两条持久用例 |
| R3 重启恢复的 `generating`/`previewing`/`deleting` 分支缺持久用例 | P3（非阻塞） | **本轮独立探针通过** | 建议把探针场景沉淀到 `speech_design_test.go`，避免后续回归无守护 |
| 全页截图像素宽度随内容 scrollWidth 变化 | 观察项 | 不计缺陷 | 1280 视口下研发/QA 全页截图宽 1296/1297（before 为 1280），390 视口约 1035；同一场景/视口独立复现，三视口旅程均通过滚动区域断言，未见操作不可达 |

## 4. 未验范围与遗留风险

- **真实 MiniMax（Blocked / Not Run）**：`voice_design` 账号/模型权限、真实费率与费用、`trial_audio` 实际容器/大小、`base_resp`/usage/trace 字段、`get_voice(voice_type=voice_generation)` 查询语义、`delete_voice` 的“未找到”语义、删除后 ID 不可复用、真实试听可取回字节数均未验证。需授权环境提供 `REALPROVIDER_SPEECH_DESIGN_ENV_FILE` 后运行 `real-speech-design-private` 并保留脱敏报告。
- 流式/后台使用设计音色本期按未验证组合禁用，符合设计；真实账号是否支持需另立变更。
- 设计文档 §6.4 与实现（能力自持 + 目录编排）的表述差异仍存在，研发已在 `review-evidence-11.md`/`implementation.md` 记录；不影响产品验收。

## 5. 阶段与等待时间

| 阶段 | 时间（UTC） | 实际耗时/等待 |
|---|---|---|
| 固定回归（tests 执行 22；执行 29 复用） | 12:48:40 → 13:14:55 | gate 26m15s；go-relay race 17m55s；full-quick 7m47s；browser 23s；realprovider 4.5s |
| 架构审查（code_review 执行 23；执行 30 复用） | 执行 23 于 13:15 前后；执行 30 于 21:42 | 模型 1/1 批（执行 23）；执行 30 未调用模型，快照相同 |
| 研发截图元数据校正（执行 28） | 21:29–21:42 间 | 仅交接元数据，无源码/截图文件变更 |
| 本轮独立 QA（执行 31） | 约 21:43 → 22:02 | Go 定向 13.9s；React 3.1s；浏览器三视口各约 105s；探针 1.9s + 1.7s + 1.2s；架构检查约 1s |
| 真实供应商 | 未启动 | 私有配置缺失，等待授权环境 |

## 6. 环境与产物

- 临时验证文件只在 `test-results/qa-31/`（Git 忽略）；三个探针源码保存在本轮证据目录后已从 `internal/relay` 删除，工作区 `tests/evidence` 复核回到 `7d7e2ba3…`。
- 未手工修改产品数据库记录；所有测试使用隔离临时 SQLite、随机端口与受控回环上游；未读取或修改用户已有安装、凭据或数据。
- 本轮交付只写入 `qa/round-31/`；证据不含描述原文、试听文本、十六进制音频、凭据或本机路径。

## 7. Go / No-Go

**Go（通过）**：同一候选（`7d7e2ba3…`，架构快照 `816a974c…`）的固定回归、架构审查与独立 QA 均完成；AC-1～AC-10 在受控范围通过，无未关闭 P0/P1/P2。真实 MiniMax 设计/查询/删除/合成按需求如实记为 **Blocked / Not Run**，不作为受控产品行为的替代通过。建议交人工确认后发布；真实供应商联调需另行提供授权配置。
