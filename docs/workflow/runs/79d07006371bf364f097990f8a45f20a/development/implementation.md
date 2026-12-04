# Issue #184 实现说明：支持文字描述设计音色并选用朗读

- Run：`79d07006371bf364f097990f8a45f20a`；节点 development；执行 5（执行 7 修复固定门禁前端失败；执行 11 修复架构审查两条回归；执行 15 按独立 QA 补持久回归证据；执行 18 修复架构审查两条职责回归）；日期 2026-12-04
- 基线：main `f4a9f8cc2646fb91a7349b071ce1d4f8cabeede2`（prepare 回执 head）
- 设计：同目录 `design.md`（执行 4）；需求：同目录 `requirements.md`（执行 3）
- 真实供应商：**Blocked / Not Run**。本轮没有读取任何真实凭据，也没有向 MiniMax 发起设计、查询、删除或合成请求；受控夹具只证明产品行为。

## 1. 交付范围

在既有语音能力上新增“文字设计音色”来源，schema 11→12；系统音色、复刻音色、即时/流式/后台长文本的既有语义不变。

- 管理面：`GET/PUT /admin/api/models/{alias}/speech-design`（默认关闭、可空每音色设计单价、运营者登记候选）。
- 创建者面：`POST/GET /admin/api/speech/designs`、`GET .../designs/available`、`GET .../{id}`、`GET .../{id}/trial`、`POST .../{id}/selection|deletion|check`。
- 前端：`#/speech` 新增独立“文字设计音色”卡片与第三种音色来源“我的设计音色”；模型托管新增“文字设计配置”编辑器。
- 计费：设计请求按试听字符回执 + 可选每音色设计单价分别成条；无回执保持 `pending=1`，不写 0。
- 隐私：描述/试听文本只在受理到调用之间加密暂存，调用开始即清空；十六进制试听只在服务端解码，浏览器只访问产品音频端点。

主要新增文件：

- `internal/relay/speech_design_policy.go`、`speech_design_schema.go`、`speech_design_provider.go`、`speech_design_store.go`、`speech_design_lifecycle.go`、`speech_design_worker.go`、`speech_design_api.go`
- `internal/relay/speech_design_test.go`
- `web/src/features/speech-design.tsx`、`web/tests/speech-design.test.tsx`

共享改动：`store.go`/`upgrade.go`（schema 12、恢复）、`cmd/model-relay/main.go` 与 `deployment_test.go`（部署契约）、`speech_policy.go`（共享 provider verdict）、`speech_clone_store.go`/`speech_store.go`/`speech_async_store.go`（设计+复刻组合私有音色窄接口、设计音色合成解析）、`speech_store.go`/`speech_accounting.go`（设计结算、补录判别、账本 enrichment）、`console_api.go`（资源表与目录能力）、`speech_api.go`（路由）、`server.go`/`speech_runtime.go`/`cmd`（worker 生命周期）、`web/src/features/speech.tsx`/`editors.tsx`/`models.tsx`/`error-codes.ts`/`styles/app.css`、`tests/browser/console.go`/`console.mjs`、`tests/change-rules.json`、`tests/realprovider/realprovider_test.go`。

## 2. 实现要点与取舍

1. **先受理 + 有界 worker**：受理事务写 `requests`、`speech_designs(state=accepted, voice_id=NULL)`、共享受理、价格快照、加密文本与 Key 级幂等声明；worker 默认 2 秒节拍、每轮 2 条，事务外单次调用 `/voice_design`。描述/试听文本在调用开始前清空。
2. **结果三分法与未知**：仅 2xx + `base_resp` 存在且业务成功 + 非空合法 `voice_id` 算成功；明确 4xx/非零业务码为失败；超时、断连、5xx、2xx 不可读、缺 `base_resp`、缺/非法 `voice_id`、重启跨越出站与落库为 `creation_unknown`，`pending=1`，不自动重发。2xx 缺 `base_resp` 但可读出的 `voice_id` 会记录到行上供显式只读核对命中；记录本身不激活候选。
3. **试听解码**：十六进制去空白后解码，≤20 MiB，按内容识别 MP3/WAV/M4A 且正时长；失败/缺失/超大 → `demo_state=unavailable`，设计仍为 `ready`，候选可选定并合成。
4. **显式选定**：每创建者+模型一行，选定/改选免费，不调用厂商、不写请求/费用；改选写 `console_audit(action="speech_design.selected")`。候选进入 `delete_unknown`/`deleted` 时同一事务撤销选定。
5. **合成绑定**：`speechPrivateVoiceOwnership` 组合解析设计/复刻来源；设计音色要求“当前创建者+当前模型+显式选定+可用状态+候选登记+路由/上游/凭据+Key 授权”，通过后把受理上游/远端模型固定为候选绑定值。设计音色只允许同步生成；流式/后台在触达上游前以 `voice_mode_unsupported` 拒绝。
6. **删除**：`/delete_voice` 固定 `voice_type="voice_generation"` 与确切 `voice_id`；成功 `deleted`、明确失败 `delete_failed`（仍可用）、未知 `delete_unknown`（禁止选定/合成，需新操作标识重试）。不把“未找到”自动等同已删除。
7. **只读核对**：仅 `creation_unknown` 可调用 `get_voice(voice_type=voice_generation)`；只解析 `voice_generation` 数组，命中本行 `voice_id` 转 `ready`（试听不可用、字符费仍待确认），查无只记录 `reconcile_state=absent`、状态不变，调用失败记录 `failed`。
8. **费用**：`speech_design_preview`（试听字符回执）、`speech_design_voice_fee`（配置单价，0 为显式免费）、补录 `speech_design_reconciliation`；投影同时给出 `preview_fee_status/preview_fee_micro_usd/voice_fee_micro_usd/fee_source`，部分已知不呈现为完整最终费用。
9. **冲突防御**：厂商返回的 `voice_id` 已被本地其他设计/复刻行绑定时按 `creation_unknown`（`speech_design_conflict`）处理，不猜测跨租户共享命名空间；唯一索引是最后防线。
10. **重启恢复**：`accepted→failed(interrupted)` 并释放、`generating→creation_unknown`（pending=1）、`previewing→ready`（试听不可用，按已保存回执与单价写费用，字符回执缺失时 pending=1）、`deleting→delete_unknown` 并撤销选定；所有终态清空密文。

## 3. AC → 持久测试 / 证据映射

| AC | 持久测试 / 证据 | 实际结果 |
|---|---|---|
| AC-1 能力登记、正式入口与授权边界 | `TestSpeechDesignJourneySelectSynthesizeDelete`（配置读/写、can_design 入口）、`TestSpeechDesignIsolationAndRoles`、`TestSpeechDesignPermissionDenialMatrix`（未开启/未登记候选/未定价/非语音模型/未授权或停用 Key/跨租户 Key/暂停租户/各类硬限额，全部厂商命中 0）；浏览器 `speech-design-config-*`（真实模型托管对话框）；`web/tests/speech-design.test.tsx` 空态；`console_api.go` 目录 `speech_design_enabled` | 通过（受控）；schema 12 新装与契约见 `TestSpeechDesignSchemaInstalledAtCurrentLevel`、`cmd/model-relay/deployment_test.go` |
| AC-2 输入校验、显式提交、幂等与无隐式生成 | `TestSpeechDesignInputValidationNeverCallsProvider`（边界、厂商命中 0）、`TestSpeechDesignIdempotencyAndInFlightConvergence`（同标识重放、同内容在途收敛、不同输入冲突、终态后新标识）、`web/tests/speech-design.test.tsx`（计数/超限本地拒绝/Idempotency-Key/选定不发合成；切换 Key/模型/租户清空表单、候选、选定、试听；刷新后丢弃迟到响应） | 通过（受控） |
| AC-3 设计状态、试听与失败/未知恢复 | `TestSpeechDesignJourneySelectSynthesizeDelete`（阶段、试听字节、回放不再调厂商、账本）、`TestSpeechDesignUnknownCheckAndRecovery`（未知不重试、查无不变、命中转可用）、`TestSpeechDesignProviderFailureMatrix`（4xx/业务拒绝/5xx/超时/断连/2xx 缺 voice_id/不可读 2xx）、`TestSpeechDesignTrialUnavailableKeepsCandidate`（损坏/缺失/超大 trial 仍可选可合成）、`TestSpeechDesignTrialExpiryAndRestartRecovery`（过期 410、accepted 重启失败）、浏览器 `speech-design-*`、`speech-design-trial-*`；截图见 §5 | 通过（受控） |
| AC-4 显式选定并用设计音色朗读不同文本 | `TestSpeechDesignJourneySelectSynthesizeDelete`（选定免费、重复选定、可用候选 selected、合成独立请求/voice_id、账本 operation_type 与 voice_source）、`TestSpeechDesignSelectionSwitchesBetweenCandidates`（两候选改选、旧候选撤销、仅当前选定可合成、切换不触达厂商）、浏览器 `speech-design-select-*`/`speech-design-synthesize-*`；`speechDesignVoiceAvailable` 的未选定/跨用户/删除/未知拒绝 | 通过（受控） |
| AC-5 隔离、隐私与私有内容 | `TestSpeechDesignIsolationAndRoles`（finance 禁止、他租户/平台管理员 404）、`TestSpeechDesignSensitiveTextNeverLeavesAccounting`（创建/详情/列表/可用候选/账本/CSV 导出/进程日志均不含描述、试听文本与十六进制；派发后密文清空、试听只存解码字节）、`speechDesignVisibleJob`/`loadSpeechDesignDemo`（试听按既有请求账本可见性） | 通过（受控）；页面/日志/证据人工核对无原文与凭据 |
| AC-6 删除、未知与保留清理 | `TestSpeechDesignDeleteThreeStates`（失败仍可用、未知撤销选定并禁止合成、同操作重放不重复调用、新操作重试成功）、`TestSpeechDesignTrialExpiryAndRestartRecovery`（试听 24h 后过期、记录与账务保留）、浏览器 `speech-design-delete-*` | 通过（受控） |
| AC-7 额度、费用与日志一致性 | `TestSpeechDesignFeeMatrixAndQuota`（显式 0 单价、仅单价无回执、无回执无单价、硬预算 429 且厂商命中 0）、`TestSpeechDesignProviderFailureMatrix`（明确失败 `failed`/`not_charged`/无费用条目、未知保持 pending）、`TestSpeechDesignFailureReleasesFeeAndQuota`（失败释放预占，单份额度下重试成功，额度耗尽再次 429）；`TestSpeechDesignJourneySelectSynthesizeDelete` 的账本对比；React 费用三态文案 | 通过（受控） |
| AC-8 受控与真实证据分离 | 受控夹具显式标注为测试上游（`speechUpstream`/`tests/browser/console.go` 注释与计数器）；`TestRealProviderSpeechDesignPrivateReference` 在无私有配置时写 Blocked 报告并跳过 | 受控通过；真实 **Blocked/Not Run**（未配置账号，未向第三方发送请求） |
| AC-9 固定回归、架构审查、独立 QA | 见 §4；`tests/change-rules.json` 新增 `real-speech-design-private`，`tests/README.md` 登记 | 本地门禁与三视口浏览器通过；整包 race 见 §4 的真实限制；架构审查/独立 QA 由后续节点执行 |
| AC-10 相邻能力与数据安全不回归 | 既有 `TestSpeech*`、复刻、schema 升级/备份/恢复用例；浏览器三视口全旅程（chat/SSE、视频、Playground、Keys、日志、语音/复刻/长文本） | 定向与三视口通过；整包仅沙箱监听类失败，见 §4 |

## 4. 本次实际执行与结果

| 检查 | 命令 | 结果 |
|---|---|---|
| 格式 | `make format-check` | exit 0 |
| vet | `go vet ./...` | exit 0 |
| 构建 | `go build ./...`、`make build`、`make console-build` | exit 0 |
| 设计定向（受控） | `go test -count=1 ./internal/relay -run 'TestSpeechDesign'` | 通过（9 个顶层用例） |
| 语音/schema 定向 race | `go test -race -count=1 ./internal/relay -run 'TestSpeech\|TestExplicitUpgrade\|TestBackup\|TestInstallationRecovery\|TestConsoleMigration\|TestSchema'` | 通过（317s） |
| 前端类型 | `tsc --noEmit -p web/tsconfig.json` | 通过 |
| 前端组件 | `make console-test`（含 errorcodes、vitest） | 28 文件 / 189 用例通过；error code coverage 133 |
| Node 工具测试 | `node --test tests/browser/*.test.mjs` | 70 通过 |
| 验证包 | `go test -count=1 ./tests/verify` | 通过（40s） |
| 真实服务浏览器 | 项目浏览器工具 scope=1280 / 390 / 1440 | 三视口全部通过；新增设计配置、创建、试听、选定、不同文本合成、删除断言 |
| 架构检查 | `python3 -I .harness/archcheck/inspect_project.py` | `incomplete`（`.harness/archcheck` 依赖未安装，设计 §10 已记录）；`architecture.json` 无新增边界 |
| 整包 Relay（无 race） | `go test -count=1 ./internal/relay -parallel=8` | 已完成调用有原始回执（6885356）；失败仅为 `real HTTP listener unavailable: listen tcp 127.0.0.1:0: bind: operation not permitted` 类沙箱监听用例，**未发现可归因于本次产品的断言失败** |
| 整包 Relay（race） | `go test -race -count=1 ./internal/relay -parallel=4` | **未得到套件结论**：Bash `timeout=600000` 到期 exit 143（6885258→6885280）。按范围反馈 2460 与用户指示不再重跑；整包 race 覆盖交固定增量 `go-relay` 门禁 |
| 整包日志核对 | 对已完成调用 6885437、6885500 的原始输出筛选 | 仅用于汇总既有回执，不产生新的套件结论；不再重复启动整包获取失败名 |

- 沙箱限制：本会话禁止本地监听；`real HTTP listener unavailable`、`tests/browser` 的 `httptest.NewServer` 与 `make browser-quick` 的 `bind` 失败均为环境限制，不是代码结论。真实服务浏览器由项目浏览器工具在允许监听的运行时执行并通过。
- 未做手工改库；测试全部使用隔离临时目录与随机端口/受控上游。
- 未发现“有证据的本次产品失败”；执行 7 只修复 `videos.test.tsx` 的忙锁时序依赖（§5.2），未修改产品代码、未放宽或删除断言。
- 执行 7 复验（门禁失败修复后）：`make console-test` 通过（28 文件 / 189 用例；133 错误码；tsc 通过）；`videos`+`speech-design` 定向连续 5 轮通过；未再启动整包。

## 5. 视觉证据（前后截图）

同一场景：`#/speech`、1280 视口、浅色主题、受控上游与真实 Go 处理器；前后均为项目浏览器工具 `run scope=1280` 产生。

- 前（基线）：`development/evidence/before-speech-page-1280.png`
  - 基线 `f4a9f8c` 的语音页（schema 11），只有“我的专属音色”与既有合成表单，没有“文字设计音色”区域。
  - 复现：将候选改动临时 stash（`git stash push -u -- cmd internal web tests docs/engineering`）→ `make console-build && make build` → 浏览器工具 scope=1280 → 旅程写入 `test-results/speech-form-1280.png` → 恢复 stash 并重建候选。
- 后（候选）：`development/evidence/after-speech-design-1280.png`（另有 `after-speech-design-1440.png`、`after-speech-design-390.png`）
  - 候选语音页，含“文字设计音色”描述/试听表单、可用候选、设计记录与费用；受控设计已到 `ready`，试听可取回。
  - 复现：项目浏览器工具 `run scope=1280`（旅程阶段 `speech-design-1280`，截图写入 `test-results/speech-design-1280.png`）。
- 截图不含描述/试听原文、十六进制、凭据、上游地址或本机路径；只显示产品生成的显示名与脱敏请求标识。

## 5.1 范围反馈 2460 的落实

- **保留候选与真实状态**：候选代码、测试与前后截图保持不变；真实供应商仍为 **Blocked / Not Run**（`development/real-speech-design.md`），不因受控结果或本地门禁转为通过。`make verify-change`、架构审查与独立 QA 均标为“未执行/由后续节点执行”，不声明 AC-9 通过。
- **不重复启动整包**：不再为获取失败名启动新的整包运行；已有无 race 整包回执只用于说明“监听受限，无产品断言失败”，race 整包未得到结论的事实保留。
- **固定门禁归属**：整包 race、部署契约与三视口固定浏览器旅程由 `make verify-change` 的 `go-relay`/`core`/`browser-console-quick` 组负责；本节点只保留本需求必要的定向验证。
- **不掩盖失败**：没有发现与本次实现相关的确定产品失败；若后续门禁出现此类失败，应按最小用例复现并修复，而不是削弱既有断言。

## 5.2 执行 7：固定门禁前端失败的最小修复

自动化回归（执行 6）运行 `make verify-change` 返回 exit 2：`full-quick` 组 `make verify-quick-gates` → `make console-test` 中 `web/tests/videos.test.tsx:212` 失败（期望第 2 次 POST，实际 1 次）；`go-tests-browser`、`go-tests-realprovider` 通过；`go-relay` 因此前失败跳过；真实私有组均 `not_run/private_config_absent`。测试输入哈希 `ec1e1523…`，基线 `f4a9f8c`。

- **归因（非本需求产品缺陷）**：该用例在首次提交后立即再次点击“同内容重放”。提交路径的忙锁 `busyRef` 在产物页 `readList()` 完成前保持为真（按钮同周期 `disabled`），这是既有的防双击设计；高负载下 `waitFor(() => postCalls.length===1)` 可能在忙锁释放前返回，于是第二次点击被按设计吞掉。CI 失败快照里表单已空闲、提示词/时长仍为首单内容，说明点击落在忙锁窗口内。产品代码与语音设计实现均未改动。
- **修复（仅测试同步，不改断言、不改产品）**：`web/tests/videos.test.tsx` 在第二次、第三次提交前等待提交按钮恢复可用（`waitFor(() => expect(submitButton()).not.toBeDisabled())`），再执行原有点击与 `toBe(2)`/`toBe(3)`、操作标识相等/不等断言。原断言全部保留。
- **确定性复现与修前/修后对照**：临时副本 `web/tests/videos-race-proof.test.tsx`（验证后删除，不入交付）在桩里给 POST 加 200 ms 延迟：
  - 移除空闲等待（修前语义）→ 同一用例在 `:217` 失败（expected 2, received 1），与 CI 失败一致；
  - 加回空闲等待 → 同一延迟下用例通过。
  说明该用例原本依赖微任务时序，修复只消除时序依赖。
- **复验**：`make console-test` 通过（errorcodes 133 码、`tsc --noEmit` 通过、vitest 28 文件 / 189 用例通过）；`vitest run web/tests/videos.test.tsx web/tests/speech-design.test.tsx` 连续 5 轮均 2 文件 / 20 用例通过；`git status` 无临时复现文件残留。
- **范围纪律**：按用户指示不再启动整包；候选、真实供应商状态（**Blocked / Not Run**）、前后截图均不变；`make verify-change`、架构审查、独立 QA 仍由后续节点执行。

## 6. 未验与待宿主执行

- Blocked 记录：`development/real-speech-design.md`（未配置私有凭据，未向第三方发送任何请求）。
- 真实 MiniMax 账号/模型是否开通 `voice_design`、真实费率、`trial_audio` 实际容器/大小、真实 `base_resp`/usage/trace 字段、删除“未找到”语义：**Blocked/Not Run**。私有组 `real-speech-design-private` 需要 `REALPROVIDER_SPEECH_DESIGN_ENV_FILE`（`MINIMAX_API_BASE`、`MINIMAX_API_KEY`、可选 `MINIMAX_SPEECH_MODEL`/`MINIMAX_DESIGN_*`）；报告 `real-speech-design.md` 只含脱敏结构事实。
- 固定增量 `make verify-change`：由自动化回归节点执行；其中 `go-relay` 会覆盖整包 race，`browser-console-quick` 覆盖三视口真实服务旅程，`cmd/model-relay` 契约测试覆盖 schema 12 数组。
- 架构审查与同版独立 QA：由后续节点执行；本轮 `architecture.json` 未新增模块边界，新文件均落在既有 `relay` 与 `console-features`。
- 受控夹具不证明真实供应商能力；真实设计音色是否可用于流式/后台长文本本期按未验证组合禁用，若真实账号验证支持需另立变更。

## 5.3 执行 11：架构审查两条回归的修复

架构审查（`code_review` 执行 10，候选 `fb194e3d`）报告 `static_regressions=0`、`baseline_findings=0`、`regressions=2`、`unresolved=0`，两条均为本次改动 `worsened`。详细逐项说明见 `development/review-evidence-11.md`。

- **F1 `saas_responsibilities`**：组合私有音色 seam 迁到设计能力并把复刻分类并入联合类型。修复：复刻能力 seam 按 main 原样恢复到 `speech_clone_store.go`（该文件对 main 无代码差异）；设计能力在 `speech_design_store.go` 自有 `speechDesignVoiceOwnership`/`speechDesignVoiceOwnershipFor(level)`；路由顺序由合成入口 `speech_store.go` 的 `resolveSpeechPrivateVoice` 拥有，联合结果只作入口内部路由，不再由任一私有音色能力定义。
- **F2 `testability`**：两个 seam 各自单 schema level、只读自己的表，可独立构造与验证。新增 `internal/relay/speech_design_test.go` 的 `TestSpeechPrivateVoiceSeamsStayPerCapability`，验证设计/复刻 seam 互不可见、各自的 schema 门槛与归属分类。
- **验证**：`go build ./...`、`go vet ./internal/relay`、`gofmt` 通过；新增 seam 用例与设计/复刻关键旅程通过；`go test -race -run 'TestSpeech' ./internal/relay` 通过（269s）。既有 HTTP 级断言未放宽或删除。未重复启动整包。
- **行为不变**：设计优先于复刻的路由、`system/owned/foreign` 分类、拒绝码、计费与用户流程均未变；本轮无界面改动，沿用既有前后截图。
- **设计差异**：设计 §6.4 原写“扩展 `speechVoiceOwnership` 为组合窄接口”，与本次审查要求冲突；实现改为能力自持 + 入口路由，已在 `review-evidence-11.md` 记录，若再进入设计节点应由设计所有者同步该句。
- **真实供应商**：仍为 **Blocked / Not Run**，未向 MiniMax 发起任何请求。`make verify-change`、架构审查与同版独立 QA 仍由后续节点执行。

## 5.4 执行 15：独立 QA（执行 14）No-Go 回归补强

独立 QA 未发现产品行为缺陷，阻塞项是把失败/费用/额度恢复与授权矩阵只留在临时探针里。本轮把探针场景沉淀为持久用例，不改产品行为；真实 MiniMax 仍为 **Blocked / Not Run**。

- **G1（P1，AC-3/AC-7/AC-9）**：新增 `TestSpeechDesignProviderFailureMatrix`（HTTP 401、200+业务 1004、5xx、`context.DeadlineExceeded`、传输断连、2xx 缺 `voice_id`、不可读 2xx；明确失败断言 `failed`/`provider_auth_failed`/`fee_micro_usd=null`/`fee_source=not_charged`/预占 `running=pending=fee_reserved=0`/无费用条目，未知断言 `creation_unknown`/`pending`/不自动重试）与 `TestSpeechDesignFailureReleasesFeeAndQuota`（失败释放预占后，额度恰为一次设计时可重试成功；成功后额度耗尽再次 429 且厂商命中不增）。`TestSpeechDesignTrialUnavailableKeepsCandidate` 增加 `oversized` 子用例（超过 20 MiB 解码上限 → `demo_state=unavailable`、`speech_design_trial_too_large`、候选仍可选定与合成）。
- **G2（AC-1）**：新增 `TestSpeechDesignPermissionDenialMatrix`，覆盖无会话、未知/跨租户/停用 Key、未授权模型、非语音模型、能力未开启、候选未登记、字符单价缺失、暂停租户与租户/Key 各类硬限额；每项断言 HTTP 状态与错误码、厂商命中 0、无成功请求/费用条目/设计行。
- **G3（AC-4）**：新增 `TestSpeechDesignSelectionSwitchesBetweenCandidates`，先选 A 再选 B 后可用目录指向 B、A 撤销选定，选定不调用厂商；B 可合成，未选定的 A 以 `speech_design_not_selected` 拒绝。
- **G4（AC-2/AC-5）**：`web/tests/speech-design.test.tsx` 增加 3 个用例：切换 Key 清空表单/候选/选定/试听并卸载播放器；切换模型与租户清空表单；`refreshToken` 变化后旧候选请求迟到返回被 epoch 丢弃。全套 28 文件 / 192 用例通过。
- **G5（AC-2/AC-5）**：新增 `TestSpeechDesignSensitiveTextNeverLeavesAccounting`，直接扫描创建响应、详情、列表、可用候选、调用账本、CSV 导出与进程日志，断言不含描述、试听文本和厂商十六进制；并断言派发后 `prompt_encrypted/preview_encrypted` 已清空、试听只以解码字节保存。浏览器 harness 的静态 `coverage` 文本补上文字设计阶段。
- **次要清理**：`admitSpeechDesign` 中重复且不可达的 profile 启用判断已删除（`speechDesignEntryReason` 在同一事务内已负责该条件），仍保留读取配置单价与错误处理；未改变行为。
- **本轮实际执行**：`go build ./...`、`go vet ./internal/relay`、`gofmt -l` 通过；`go test -count=1 ./internal/relay -run 'TestSpeechDesign|TestSpeechPrivateVoiceSeamsStayPerCapability'` 通过（10.7s），同一组 `-race` 通过（113.1s）；`go test -count=1 ./internal/relay -run 'TestSpeech'` 通过（32.7s）；`go test -count=1 ./tests/verify` 通过（39.6s）；`tsc --noEmit -p web/tsconfig.json` 通过；`vitest run` 28 文件 / 192 用例通过；`go run ./tests/errorcodes` 133 码通过；`node --test tests/browser/*.test.mjs` 70 用例通过；项目浏览器 `scope=1280` 真实 Go 旅程通过（107s），coverage 文本已含 `speech text-design ...`。
- **未执行**：`make verify-change`、架构审查与同版独立 QA 仍由后续节点执行；按范围反馈 2460 未再启动整包。真实 MiniMax 设计与合成保持 Blocked。
- **视觉证据**：本轮只改测试与一处不可达分支清理，无界面变化；沿用执行 5 的同场景前后截图：前 `development/evidence/before-speech-page-1280.png`，后 `development/evidence/after-speech-design-1280.png`、`after-speech-design-1440.png`、`after-speech-design-390.png`。

## 5.5 执行 18：架构审查（执行 17）两条职责回归的修复

架构审查候选 `1d3dfc84`，`exit_code=10`、`static_regressions=0`、`baseline_findings=0`、`regressions=2`、`unresolved=0`；两条均为本次私有音色实现引入的 `saas_responsibilities` finding。逐项回执与报告摘录见 `development/review-evidence-18.md`。

- **F1（C3194）共享合成入口拥有跨能力路由**：新增 `internal/relay/speech_private_voice.go` 作为专用私有音色目录，只负责能力清单与顺序、双认领拒绝；设计/复刻分别在各自 store 实现 `speechPrivateVoiceSource`（`speechDesignPrivateVoiceSource` / `speechClonePrivateVoiceSource`），自持查找、归属、可用性与绑定。`speech_store.go`/`speech_async_store.go` 只消费通用 `speechPrivateVoiceResolution`；移除联合类型 `speechPrivateVoice` 与共享入口内的分派代码。正常路径的 `system/owned/foreign` 分类、错误码与绑定值不变；仅“同一 `voice_id` 同时被两能力认领”的存储不一致改为一律 503 拒绝。
- **F2（C3251）共享补录器含 design 分支**：新增 `speechReconciliationOwner` 接口；设计/复刻分别在各自 store 实现（`speechDesignReconciliationOwner` / `speechCloneReconciliationOwner`），自持行判别、原因码与 `usage_characters` 回写。`writeSpeechReconciliation` 改收 `owner` 而不再收 `design bool`，`reconcileSpeechSynthesis` 只解析一次通用 owner；异步 `async` 优先级与 main 一致。
- **新增持久回归**：`internal/relay/speech_private_voice_test.go`
  - `TestSpeechPrivateVoiceDirectoryRoutesPerCapability`：设计/复刻/系统音色各自路由，绑定结果透传。
  - `TestSpeechPrivateVoiceDirectoryRefusesDoubleClaim`、`TestSpeechReconciliationOwnerStaysBehindCapability`：双认领拒绝、owner 选择与用量回写。
  - `TestSpeechPrivateVoiceRoutingStaysBehindCapabilities`：断言 `speech_store.go` 不再含能力判别/原因/表更新，能力 store 各自实现解析源与 owner。
- **文档同步**：`docs/engineering/console-architecture.md`（语音与设计两段）与 `docs/engineering/sqlite-lifecycle.md`（schema 12 共享语句归属）改为“各自能力自持解析源/补录 owner，`speech_private_voice.go` 只编排”。
- **本轮实际执行**：`gofmt -l internal/relay` 无输出；`go build ./...`、`go vet ./internal/relay` 通过；新增/边界定向用例通过；`go test -count=1 -run 'TestSpeech' ./internal/relay` 通过（34.7s）；私有音色/补录定向 `-race` 通过（81.5s）。
- **未执行**：`make verify-change`、正式架构审查与同版独立 QA 由后续节点执行；未重跑整包 race。真实 MiniMax 设计与合成保持 **Blocked / Not Run**。
- **视觉证据**：内部所有权调整，无界面变化；沿用执行 5 的同场景前后截图（1280/1440/390）。

## 5.6 执行 21：架构审查（执行 20）标识归属与投影归属回归的修复

架构审查候选 `c8b09738`，`exit_code=10`、`static_regressions=0`、`baseline_findings=0`、`regressions=2`、`advisories=0`、`unresolved=0`；两条均指向本次私有音色实现的跨能力职责。逐项回执与报告摘录见 `development/review-evidence-21.md`。

- **F1（C2407/C3524，`business_rule_ownership`）标识碰撞规则读取邻居表**：`speechPrivateVoiceSource` 新增 `VoiceIDTaken(transaction, requestID, voiceID)`，设计与复刻分别在各自 store 用本能力表回答；`speech_private_voice.go` 新增 `speechPrivateVoiceIDTaken`，只询问“请求者之外”的能力。`speechDesignVoiceIDTaken` 改为一次目录调用，不再出现 `speech_clone_jobs`。
- **F2（C3449/C3501/C3506/C3524，`saas_responsibilities`）共享投影持有设计来源 SQL**：删除 `speech_store.go` 的 `markDesignSynthesisSources`；合成行 `voice_source=designed` 归属移入 `speech_design_store.go` 的 `enrichSpeechDesignRows`，只查本能力 `speech_designs`，输入是共享投影已提供的 `voice_id`。共享 `enrichSpeechRows` 只按既有顺序组合能力 enricher，不含 `speech_designs` SQL 或 design 分支，`TestSpeechStorageOwnershipContract` 继续成立。
- **新增持久回归**：`speech_private_voice_test.go` 的 `TestSpeechPrivateVoiceIDCollisionStaysBehindCapabilities`（目录排除请求者自身、其他能力绑定即冲突）；`speech_design_test.go` 的 `TestSpeechDesignIdentifierCollisionWithCloneStaysUnknown`（真实复刻旅程的 `voice_id` 被设计接口返回 → `creation_unknown`/`speech_design_conflict`、`voice_id` 不本地绑定、费用 `pending`、厂商仅 1 次不重试）；`TestSpeechPrivateVoiceRoutingStaysBehindCapabilities` 增强为断言共享 store 无 `speech_designs`/`markDesignSynthesisSources`、设计 store 无 `speech_clone_jobs`、两能力各自实现 `VoiceIDTaken`。
- **文档同步**：`docs/engineering/console-architecture.md`（复刻与设计两段）与 `docs/engineering/sqlite-lifecycle.md`（schema 12 共享语句归属）改为“标识占用与合成来源映射由各能力自持，`speech_private_voice.go` 只编排，共享投影不读取 `speech_designs`”。
- **本轮实际执行**：`gofmt -l internal/relay` 无输出；`go build ./...`、`go vet ./internal/relay` 通过；`go test -count=1 -run 'TestSpeechStorageOwnershipContract|TestSpeechDesign|TestSpeechPrivateVoice|TestSpeechReconciliationOwner' ./internal/relay` 通过（13.3s）；`go test -count=1 -run 'TestSpeech' ./internal/relay` 通过（40.8s）；定向 `-race` 通过（126.2s）。
- **未执行/未验**：`make verify-change`、正式架构审查与同版独立 QA 仍由后续节点执行；未重跑整包 race。真实 MiniMax 设计/查询/删除/合成保持 **Blocked / Not Run**（无私有凭据，未向第三方发送请求）。
- **视觉证据**：内部所有权与投影位置调整，无界面变化；沿用执行 5 的同场景前后截图：前 `development/evidence/before-speech-page-1280.png`，后 `development/evidence/after-speech-design-1280.png`、`after-speech-design-1440.png`、`after-speech-design-390.png`。
