# Issue #184 独立验收报告（round 24）：支持文字描述设计音色并选用朗读

- 日期：2026-12-04
- Run：`79d07006371bf364f097990f8a45f20a`；节点 `qa`；执行 24；冻结工作流版本 31
- 仓库/分支：`model-relay` @ `workflow/79d07006371bf364f097990f8a45f20a`；基线 `f4a9f8cc`
- 候选：工作区 `working_tree_sha256=7d7e2ba31b9e00949f8968d76d8151e823e0403ad3d3c897f46c2cb13b93b521`（`go run ./tests/evidence`；移除临时探针后复核同值）
- 与固定回归/架构审查同版：固定回执 `source_before/after=7d7e2ba3…`、`candidate_unchanged=true`；架构候选提交 `cc64c0b7` 与工作区逐文件一致（28 个变更路径无差异，12 个未跟踪产品/测试文件 `git hash-object` 全部相同）
- 验收模式：**短轮复验**。上轮执行 14 的全量结论仍适用；其后变更集中在私有音色所有权/投影位置（架构整改）、持久回归补强和测试时序，未改 schema、管理 API、计费金额或前端界面。
- 证据目录：本轮独立目录 `qa/round-24/`；上轮 `qa/acceptance-report.md` 与 `qa/evidence/` 原样保留，不覆盖。
- 结论：**通过（Go）**。受控范围全部验收条件通过；真实 MiniMax 设计与合成仍为 **Blocked / Not Run**（无私有配置，未向第三方发送请求），按需求 AC-8 如实区分。

## 1. 本轮实际执行

| 检查 | 结果 | 证据 |
|---|---|---|
| 候选一致性（tests/evidence + 逐文件 hash） | **Pass** 工作区 `7d7e2ba3…`；与固定回执同版；架构候选 28 路径无差异 | `evidence/candidate-and-gates.log` |
| 固定回归（tests 执行 22 原始回执） | **Pass** exit 0、`failed_commands=0`、0 个 `--- FAIL`；full-quick 467s、go-tests-browser 23s、go-tests-realprovider 4.5s、go-relay race 1074.6s；1 个既有隔离子进程 SKIP | `test-results/verification/20261204T124828Z-588585410/state.json`、`verify.log`；摘要见 `evidence/candidate-and-gates.log` |
| 架构审查（code_review 执行 23 原始回执） | **Pass** `no_findings`、`regressions=0`、`baseline_findings=0`、`advisories=0`、`unresolved=0`、模型 1/1、`source_unchanged=true`、archcheck exit 0 | `harness-output/review.json`、`architecture-disposition.json`；摘要见 `evidence/candidate-and-gates.log` |
| 上轮架构发现处置 | **已关闭** 执行 20 的两条 finding 由执行 21 修复；执行 23 报告不再出现，`findings=[]` | `development/review-evidence-21.md`；同上 |
| 设计/私有音色 Go 用例（独立执行） | **Pass** 21 个顶层用例 + 子用例，14.7s | `evidence/go-test-design-private.log` |
| React 语音设计组件（独立执行） | **Pass** 9/9，含切换 Key/模型/租户清理与迟到响应丢弃 | `evidence/vitest-speech-design.log` |
| 真实 Go 服务浏览器（1280/390/1440） | **Pass** 107.7s / 107.2s / 105.2s；设计创建→试听→选定→不同文本合成→删除全流程，含请求计数断言 | `evidence/browser-runs.log`、`evidence/qa-screenshot-speech-design-{1280,1440,390}.png` |
| 独立边界探针（临时，已删除） | **Pass** 同租户其他开发者不能读取/选定/删除/取回试听（404，厂商 0 次）；设计音色流式合成返回 `voice_mode_unsupported` 且厂商 0 次 | `evidence/qa24-probe.log`、`evidence/qa24-probe_test.go.txt` |
| 前后截图核对 | **Pass** 基线 `f4a9f8c`（schema 11）无“文字设计音色”；候选（schema 12）有独立卡片、第三种来源与候选/费用；研发 after 1280 与本轮独立截图同场景同布局 | `development/evidence/before-speech-page-1280.png`、`after-speech-design-{1280,1440,390}.png`；本报告截图 |
| 真实私有组 | **Blocked / Not Run** 六个 post 组均 `private_config_absent`；无 `REALPROVIDER_*`/`MINIMAX_*` 环境变量、无 `test-results/private` | 固定回执 `post_groups`；`development/real-speech-design.md` |

## 2. AC 逐条结果

| AC | 结果 | 证据与判断 |
|---|---|---|
| AC-1 能力登记、正式入口与授权边界 | **Pass** | `TestSpeechDesignPermissionDenialMatrix` 覆盖 15 个拒绝场景（无会话、未知/跨租户/停用 Key、未授权模型、非语音模型、能力关闭、候选未登记、字符价缺失、暂停租户、租户/Key 各类硬限额），逐项断言 HTTP/错误码、厂商命中 0、无成功/费用/设计行；`TestSpeechDesignJourney…` 覆盖配置读写与 `can_design`；React 空态与浏览器真实配置旅程通过。 |
| AC-2 输入校验、显式提交、幂等与无隐式生成 | **Pass** | `TestSpeechDesignInputValidationNeverCallsProvider`（边界/超限/控制字符，厂商 0 次）与 `TestSpeechDesignIdempotencyAndInFlightConvergence`（同标识重放、同内容在途收敛、不同输入冲突、终态后新标识）；React 覆盖本地拒绝、Idempotency-Key、选定不发合成、切换范围清空与迟到响应丢弃；浏览器断言试听/选定不增加设计或合成调用。 |
| AC-3 设计状态、试听与失败/未知恢复 | **Pass** | `TestSpeechDesignJourney…`（阶段、试听字节、回放不调厂商、账本）、`TestSpeechDesignUnknownCheckAndRecovery`、`TestSpeechDesignProviderFailureMatrix`（401、业务拒绝、5xx、超时、断连、缺 `voice_id`、不可读 2xx）、`TestSpeechDesignTrialUnavailableKeepsCandidate`（损坏/缺失/超大仍可选）、`TestSpeechDesignTrialExpiryAndRestartRecovery`。 |
| AC-4 显式选定并用设计音色朗读不同文本 | **Pass** | `TestSpeechDesignJourney…`（选定免费、重复选定、合成独立请求与 `voice_id`、账本可区分）、`TestSpeechDesignSelectionSwitchesBetweenCandidates`（改选替换、旧候选拒绝、切换不调厂商）；浏览器完成不同文本合成且 `speech_design_creates` 不增。未验证的流式组合由本轮独立探针确认 409 `voice_mode_unsupported`、厂商 0 次。 |
| AC-5 隔离、隐私与私有内容 | **Pass** | `TestSpeechDesignIsolationAndRoles`（财务创建 403/选定 403/删除 404；跨租户管理员详情 404）、`TestSpeechDesignSensitiveTextNeverLeavesAccounting`（创建/详情/列表/可用候选/账本/CSV 导出/进程日志均不含描述、试听文本、十六进制；派发后密文清空；试听按解码字节保存）。同租户其他开发者路径由本轮临时探针独立验证：详情/选定/删除/试听全部拒绝、厂商 0 次（等价证据，见 §4 R1）。截图无描述原文、十六进制或凭据。 |
| AC-6 删除、未知与保留清理 | **Pass** | `TestSpeechDesignDeleteThreeStates`（失败仍可用、未知撤销选定并禁止合成、同操作重放不重复调用、新操作重试成功）、`TestSpeechDesignTrialExpiryAndRestartRecovery`（24h 过期、记录/账务保留）、`TestSpeechDesignIdentifierCollisionWithCloneStaysUnknown`（真实复刻标识冲突 → `creation_unknown`/`speech_design_conflict`、不绑定、费用 pending、厂商 1 次）；浏览器删除旅程使用绑定上游、确切 `voice_id` 与 `voice_type=voice_generation`。 |
| AC-7 额度、费用与日志一致性 | **Pass** | `TestSpeechDesignFeeMatrixAndQuota`（显式 0 单价、仅单价无回执、无回执无单价、硬预算 429 且厂商 0 次）、`TestSpeechDesignProviderFailureMatrix`（明确失败 `failed`/`not_charged`/无费用条目/预占释放；未知保持 pending）、`TestSpeechDesignFailureReleasesFeeAndQuota`（失败释放后单份额度可重试成功，随后超额 429 且厂商不增）、`TestSpeechDesignJourney…` 账本对比。 |
| AC-8 受控与真实证据分离 | **Pass（真实部分 Blocked）** | 受控夹具显式标注测试上游；真实 `real-speech-design-private` 为 `not_run/private_config_absent`，未读取私有配置、未向 MiniMax 发起设计/查询/删除/合成请求；报告 `development/real-speech-design.md` 逐项 Blocked。 |
| AC-9 固定回归、架构审查、独立 QA 与阶段记录 | **Pass** | 固定回执（执行 22）exit 0 与当前候选同版；架构审查（执行 23）无 finding；本轮独立 QA 使用 `qa/round-24/` 并保留上轮证据；阶段与等待时间见 §5。 |
| AC-10 相邻能力与数据安全不回归 | **Pass** | 固定回执整包 `go test -race ./internal/relay` 1074.6s 全绿（0 FAIL）；三视口真实服务旅程同时覆盖 chat/SSE、视频、Playground、Keys、日志、系统/复刻/流式/后台长文本语音；schema 12 升级/备份/恢复与存储所有权契约在固定回执中通过。 |

## 3. 缺陷与关闭情况

本轮未发现产品行为缺陷。

| 上轮项 | 原等级 | 状态 | 本轮证据 |
|---|---|---|---|
| G1 失败/未知/费用/额度恢复只存在于临时探针 | P1 | **已关闭** | 持久用例 `TestSpeechDesignProviderFailureMatrix`、`TestSpeechDesignFailureReleasesFeeAndQuota`、`TestSpeechDesignPermissionDenialMatrix` 独立执行通过；行为与断言一致。 |
| G2 设计端点授权矩阵缺失 | P2 | **已关闭** | `TestSpeechDesignPermissionDenialMatrix` 15 个场景全部断言厂商命中 0 与无副作用。 |
| G3 改选另一候选无持久回归 | P2 | **已关闭** | `TestSpeechDesignSelectionSwitchesBetweenCandidates`。 |
| G4 切换范围/迟到响应无组件用例 | P2 | **已关闭** | React 新增 3 个用例，9/9 通过。 |
| G5 隐私/试听十六进制断言与浏览器 coverage 文本 | P3 | **已关闭** | `TestSpeechDesignSensitiveTextNeverLeavesAccounting`；`console.mjs` coverage 已含 `speech text-design …`。 |

## 4. 未验范围与遗留建议

- **真实 MiniMax（Blocked / Not Run）**：`voice_design` 账号/模型权限、真实费率与费用、`trial_audio` 实际容器/大小、`base_resp`/usage/trace 字段、`get_voice(voice_type=voice_generation)` 查询语义、`delete_voice` 的“未找到”语义、删除后 ID 不可复用、真实试听可取回字节数均未验证。需授权环境提供 `REALPROVIDER_SPEECH_DESIGN_ENV_FILE` 后运行 `real-speech-design-private`，并保留脱敏报告。
- **R1（P3，非阻塞）**：同租户其他开发者的候选隔离目前只有本轮临时探针作为等价证据，未沉淀持久用例；建议后续在 `speech_design_test.go` 增加同租户 developer 的详情/选定/删除/试听拒绝用例（AC-5）。
- **R2（P3，非阻塞）**：设计音色的流式/后台组合由共享 `speechVoiceEntryRefusal` 和复刻持久用例覆盖，本轮探针确认设计路径同样 409；建议补一条设计侧持久用例（AC-4）。
- 设计文档 §6.4 与实现（能力自持 + 目录编排）存在表述差异，研发已在 `review-evidence-11.md`/`implementation.md` 记录；不影响产品验收，若再进入设计节点应由设计所有者同步。
- 流式/后台使用设计音色在本期按未验证组合禁用，符合设计；真实账号是否支持需另立变更。

## 5. 阶段与等待时间

| 阶段 | 时间（UTC） | 实际耗时/等待 |
|---|---|---|
| 固定回归（tests 执行 22） | 12:48:40 → 13:14:55 | gate 26m15s；go-relay race 17m55s；full-quick 7m47s；QA 等待该回执完成 |
| 架构审查（code_review 执行 23） | 13:15 前后完成 | 模型 1/1 批；无 finding |
| 本轮独立 QA | 约 13:15 → 13:24 | Go 定向 15s；React 1s；浏览器三视口各约 107s；边界探针 1.9s |
| 真实供应商 | 未启动 | 私有配置缺失，等待授权环境 |

## 6. 环境与产物

- 临时验证文件仅在 `test-results/qa-24/`（Git 忽略）；临时探针 `internal/relay/zz_qa24_probe_test.go` 运行后已删除，工作区 `tests/evidence` 复核回到 `7d7e2ba3…`。
- 未手工改库；所有测试使用隔离临时 SQLite/随机端口/受控回环上游；未读取或修改用户已有安装、凭据或数据。
- 本轮交付只写入 `qa/round-24/` 与既有 `test-results/qa-24/` 临时目录；证据不含描述原文、试听文本、十六进制音频、凭据或本机路径。

## 7. 质量趋势

- 相对执行 14：上轮唯一的 P1 证据缺口与 G2–G5 全部关闭；失败/未知/费用/额度恢复与授权矩阵从临时探针转为持久回归，测试真实性明显提高。
- 本轮无新增产品缺陷、无复发；固定回归与架构审查同版通过；成功旅程在 1280/390/1440 稳定。
- 剩余风险集中在真实供应商能力与费率（Blocked）以及两条建议沉淀的隔离/模式持久用例（P3）。

## 8. Go / No-Go

**Go（通过）**：同一候选（`7d7e2ba3…`）的固定回归、架构审查与独立 QA 均完成；AC-1～AC-10 在受控范围通过，无未关闭 P0/P1。真实 MiniMax 设计/查询/删除/合成按需求如实记为 **Blocked / Not Run**，不作为受控产品行为的替代通过。建议交人工确认后发布；真实供应商联调需另行提供授权配置。
