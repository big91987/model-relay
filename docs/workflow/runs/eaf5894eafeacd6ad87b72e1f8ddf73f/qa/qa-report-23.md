# Issue #182 独立验收报告（执行 23）：授权样音创建专属音色并朗读新文本

> 日期：2026-12-04
> Run：`eaf5894eafeacd6ad87b72e1f8ddf73f`；节点 qa；执行 23
> 仓库/分支：`model-relay` / `workflow/eaf5894eafeacd6ad87b72e1f8ddf73f`
> 候选：HEAD `8225e731f254a95f3c1d8fb085190cead59033c0` + 未提交候选；独立源码摘要 `working_tree_sha256=d5f23c5e86fa0c752a9acefac4a87cfb2461d1baba43f8c3625e1a98de29b5bea`；架构快照 `44db55c8c3d60e6f91ad0b5f0c81682a4dc2d3db7cf8c794452a5cdb393b74e1`
> 部署制品与环境：真实 Go 生产 handler + 进程内 SQLite schema 11 + 受控回环测试上游（显式测试夹具，非真实供应商）
> 验收模式：短轮复验（同版复核 + 受影响回归 + 关键用户旅程独立补验；候选相对上轮独立 QA 有研发返工）
> 结论：**Go with known issues**——AC-1～AC-10 的产品行为与验收资产在本候选上成立；上轮 QA-1～QA-5 均已闭环并经同版复核。真实 MiniMax 复刻/试听/删除仍 **Blocked/Not Run**（无授权私有配置与样音，未向第三方发送样音或付费请求）。仅保留 1 项 P3 证据标注问题，按 SOP 默认不阻塞（见 §7）。

## 1. 结论摘要

- 固定回归（tests 执行 21，`make verify-change` 实际执行）`gate_exit=0`、`failed_commands=0`、`source_unchanged=true`、`candidate_unchanged=true`；独立重算源码摘要与回执 `source_before/source_after` 完全一致，日志 sha256 与回执一致、无截断。
- 架构审查（code_review 执行 22）`exit_code=0`、`architecture_model_status=no_findings`、`regressions=0`、`baseline_findings=0`、`unresolved=0`；研发针对执行 19 的 5 条 finding（F1～F5）的修正已在本候选关闭。独立静态检查 `conformant`，快照与审查候选快照同为 `44db55c8…`，证明同一源码状态。
- 独立重跑受控克隆组 23 个测试函数（含子测共 36 项 PASS，含新增守卫、边界、试听失败、受理竞态与重启用例）；前端克隆/音频 9 用例、相邻视频/传输 22 用例通过；项目浏览器工具 1280/390 真实 Go 服务旅程均 exit 0。
- 独立浏览器旅程在受控上游下完成：开启复刻配置 → 创建（202/真实进度）→ 试听（无重复复刻）→ 用同一 `voice_id` 朗读不同文本 → 系统音色查询失败时仍用专属音色合成 → 删除 → 试听取回失败的创建显示恢复提示并能改用同步合成。创建与合成是两条独立请求，字符依据与费用可分辨。
- 试听从厂商预览 URL 由服务端取回并验证；试听失败时音色保持可用、不重复复刻；页面显示“音色已创建，试听暂不可用；可直接用此音色同步朗读。”与对应按钮（1280/390 截图在案）。
- 未发现产品功能缺陷。上轮 QA-1（P2）已由持久用例与页面恢复入口闭环；QA-2～QA-5（P3）同样闭环。仅保留 1 项 P3：研发 `before` 截图实为候选构建的“复刻关闭态”（页脚 schema 11），标注为“固定基线”不准确；不影响功能结论。

## 2. 同版版本与回执一致性（先锁版本）

| 项 | 结果 |
|---|---|
| 当前源码摘要 | 独立 `go run ./tests/evidence`：`d5f23c5e…`，300 文件；与固定回归回执 `source_before/source_after` 完全一致；浏览器运行后复测仍为 `d5f23c5e…` |
| 固定回归 | tests 执行 21，回执 `test-results/verification/20261204T074448Z-2125973666`：`gate_exit=0`、`exit_code=0`、`failed_commands=0`、`source_unchanged=true`、`candidate_unchanged=true`；`verify.log` 1,144,919 字节，sha256 `b0a09367…` 与回执一致（独立重算一致），无截断 |
| 回归分组 | `full-quick`（453.7s）、`go-tests-browser`（26.0s）、`go-tests-realprovider`（4.6s）、`go-relay`（864.4s）四组均退出 0；FAIL 行 0，唯一 `SKIP` 为 `TestConsoleClockRecoveryWorker`（子进程 env 用例，行为由 InProcess/ActualHTTP 覆盖）；真实私有组 `REAL_SPEECH_CLONE status=not_run reason=private_config_absent` |
| 新用例确实进门禁 | `verify.log` 中 23 个 `TestSpeechClone*` 均 PASS，含本轮新增的 `DemoFetchFailure`、`SampleByteBoundary`、`TextAndNameBoundaries`、`VoiceCatalogSurvivesSystemVoiceFailure`、`CleanupObservationIsGuarded`、`AdmissionStagesSampleBeforePickup`、`RestartWithoutSampleSettlesInterrupted`、`ProviderDiagnosticsAreFixedClassifications` |
| 架构审查 | code_review 执行 22：`exit_code=0`、`review_mode=incremental`、`source_unchanged=true`、`candidate=dda18397…`、`base=8225e731…`、30 个变更路径；`findings=[]`、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`model_called=true`（1/1 批次）、archcheck `exit_code=0` |
| 独立架构静态复跑 | `python3 -I .harness/archcheck/inspect_project.py --root .` → `conformant`，`rules.findings=0`，快照 `44db55c8…`，与 `architecture-disposition.json` 的 `candidate_snapshot` 完全一致 |
| 架构基线处置 | 执行 19 的 5 条 finding（F1 `gateway_request_lifecycle`、F2 `state_ownership`、F3 `saas_responsibilities`、F4 `dependency_direction`、F5 `frontend_features`）经源码复核与回归实测均已在当前候选关闭；审查回执 `findings=[]`、`unresolved=0` |
| 真实私有组 | 独立执行 `TestRealProviderSpeechClonePrivateReference`：缺 `MINIMAX_API_BASE, MINIMAX_API_KEY, MINIMAX_CLONE_SAMPLE_FILE` → `Blocked`/SKIP，未发起任何请求 |

结论：固定回归、架构审查与本次独立验证针对**同一源码状态**（源码摘要 `d5f23c5e…`，架构快照 `44db55c8…`）。

## 3. 本轮独立执行

| 检查 | 命令/方式 | 结果 | 证据 |
|---|---|---|---|
| Go 受控克隆组 | `go test -race -count=1 ./internal/relay -run 'TestSpeechClone' -parallel=4 -v` | 23 用例全部 PASS（74.5s） | `qa-clone-group-23.log` |
| 前端克隆/音频 | `vitest run web/tests/speech-clone.test.tsx web/tests/speech-audio.test.ts` | 2 文件 / 9 用例 PASS | `qa-web-speech-clone-23.log` |
| 前端相邻（F5 传输） | `vitest run web/tests/videos.test.tsx web/tests/api.test.ts` | 2 文件 / 22 用例 PASS | `qa-web-adjacent-23.log` |
| 真实 Go 服务浏览器 1280 | 项目浏览器工具 `run scope=1280` | exit 0；`console-real-go-ui` passed；含复刻全旅程与相邻页面 | `qa-browser-runs-23.txt`、`qa-speech-clone-1280.png`、`qa-speech-clone-demo-unavailable-1280.png` |
| 真实 Go 服务浏览器 390 | 项目浏览器工具 `run scope=390` | exit 0；`console-real-go-ui` passed；390px 记录区断言通过 | `qa-browser-runs-23.txt`、`qa-speech-clone-390.png`、`qa-speech-clone-demo-unavailable-390.png` |
| 真实私有组 | `go test -v ./tests/realprovider -run TestRealProviderSpeechClonePrivateReference` | Blocked/SKIP，缺失变量已记录 | `qa-real-clone-blocked-23.log` |
| 架构静态检查 | `python3 -I .harness/archcheck/inspect_project.py --root .` | `conformant`，快照 `44db55c8…`，findings 0 | `qa-archcheck-23.md` |
| 基线/候选/回执核对 | 源码摘要、日志 sha、快照比对 | 全部一致 | `qa-receipt-check-23.txt` |
| 工作区卫生 | `git status`、根目录 `browser`、`.gitignore` | 根目录无 `browser`；`/browser` 与 `test-results/` 已忽略；未跟踪仅正式源码/测试与流程文档 | `qa-receipt-check-23.txt` |

### 3.1 相对上轮独立 QA 的差异与复验选择

上轮独立 QA（执行 14）后，候选经历三段研发改动：

- 执行 15（QA-1～QA-5 返工）：新增试听失败/边界/系统音色失败持久用例，页面恢复入口，厂商诊断固定分类，浏览器模型对话框与系统音色失败旅程；
- 执行 17（固定回归夹具竞态）：仅 `tests/browser/console.mjs` 的任务定位与播放计数时序，断言强度未降低；
- 执行 20（架构 F1～F5）：清理到期/退避归属回 lifecycle、清理与状态落账守卫、候选/可用性 SQL 移入 store、私有目录改由 `serve` 拥有、`ApiClient.upload` 传输中性化。

因此本轮按短轮复验执行：先重跑受影响的受控克隆组、前端克隆/相邻用例与 1280/390 真实服务旅程，再核对宿主固定回归（四组，含完整 `internal/relay` 与相邻页面的全量快测）与架构审查；未改动的 chat/SSE、embeddings、视频、Keys、账本等由宿主门禁与同轮浏览器相邻旅程覆盖，不重复单独重跑。

## 4. AC 逐条结论（本候选）

证据类型说明：`UI-E2E` 为真实 Go 服务 + 真实浏览器页面操作；`API-E2E` 为真实 handler 的 HTTP 用例；`Data Reconciliation` 为投影/账本/上游计数对账；`Static Review` 为源码与架构静态复核；`External State` 为真实供应商（本轮 Blocked）。受控上游的故障注入（系统音色拒绝、试听下载失败）只用于准备故障场景，不是用户步骤的替代。

| AC | 结果 | 本版证据（类型） |
|---|---|---|
| AC-1 能力登记、正式入口与授权边界 | **Pass** | `TestSpeechCloneAuthorizationAndIsolation`（未授权/停用 Key/其他创建者触达上游前拒绝、计数 0）；浏览器旅程经模型页“音色复刻配置”对话框保存开关与候选再回读，语音页出现创建入口；`speech_clone_enabled` 目录项由 Go 用例覆盖 |
| AC-2 样音上传校验与授权声明 | **Pass** | `TestSpeechCloneSampleValidationNeverCallsProvider`、`SampleByteBoundary`（20,000,000 接受 / 20,000,001 拒绝）、`TextAndNameBoundaries`、`TempSampleRemovedAndPrivate`（0600、用后删除）；浏览器用内存 10.000s WAV 创建成功，前端边界用例通过；缺授权由 Go 用例拒绝且厂商命中 0 |
| AC-3 创建、进度、试听与失败恢复 | **Pass** | `TestSpeechCloneCreateDemoSynthesizeDeleteJourney`、`UnknownAndReadOnlyCheck`、`DefiniteFailureIsRetryable`、`DemoFetchFailureKeepsCreatedVoice`（HTTP 失败/非 MP3/超上限三支：`ready+unavailable`、试听 409、不重复复刻、同音色可合成、投影无厂商 URL/自由文本）；浏览器 1280/390 断言提示“音色已创建，试听暂不可用”及“用此音色同步朗读”按钮并以同一 `voice_id` 合成成功 |
| AC-4 使用专属音色朗读不同文本 | **Pass** | 创建与合成独立请求/上游调用（浏览器断言两次 202/200、请求标识不同、同一 `voice_id`）；`TestSpeechCloneVoiceCatalogSurvivesSystemVoiceFailure`（系统音色 401 时专属音色仍可选并合成）；`TestSpeechClonePrivateVoiceRefusedOnBackgroundEntry`（本人后台 409、他人 404、上游 0）；浏览器在系统音色失败场景用专属音色合成后恢复 |
| AC-5 隔离、隐私与私有内容 | **Pass** | 跨创建者/跨角色/跨租户矩阵与厂商命中 0；详情/列表/voices 仅按 `tenant_id+created_by`；`DemoFetchFailure` 断言投影/错误体不含厂商域名、文件名或自由文本；本轮截图与日志扫描无样音本体、厂商 URL、凭据或本机路径 |
| AC-6 删除、清理与可观察结果 | **Pass** | `DeletionFailureKeepsVoiceUsable`、`DeleteUnknownBlocksSynthesisAndRetries`、`SampleFileCleanupFailureIsVisibleAndRetried`、`CleanupObservationIsGuarded`、`AbandonRemovesPrivateSample`；浏览器删除旅程断言恰好 1 次删除调用、删除后状态；文件清理 `file_id` 整数、退避重试、观测守卫均有用例 |
| AC-7 费用、依据与日志一致性 | **Pass** | `UnknownFeeStaysPendingAndReconciles`、`ConfiguredVoicePriceIsASeparateEntry`；浏览器中创建记录费用与合成费用分列（示例：创建 0.000013 USD、合成 17 字符 0.000017 USD），请求标识与操作类型可分辨；无回执保持 pending/未知 |
| AC-8 受控与真实证据分离 | **Pass（真实 Blocked）** | 受控夹具显式标注测试上游且只在真实 Go handler 内使用；真实私有组独立执行记 Blocked 及缺失变量；未发送样音/付费请求；公开证据无样音本体、文件名、厂商 URL、原始响应或凭据 |
| AC-9 固定回归、架构审查、独立 QA 与阶段记录 | **Pass** | 固定回归回执与日志 sha 核对；架构审查同候选 `findings=[]`；本报告与新目录证据在案；实现记录含 AC→持久测试映射与本轮新增用例；阶段/等待时间见 §6。保留 P3 证据标注问题（§7） |
| AC-10 相邻能力与数据安全不回归 | **Pass** | 宿主固定回归四组全通过（含完整 `internal/relay` 864s：升级/备份/恢复/账本/既有语音/视频）；独立浏览器 1280/390 的 video、keys、playground、即时/流式/后台长文本等旅程 passed；本轮 F5 传输中性化后 videos/api 前端用例独立通过 |

### 4.1 核心用户旅程（同一会话连续执行，UI-E2E）

| Journey | AC | Actor / 范围 | Start State | 连续 UI 步骤 | 预期 UI 结果 | 最终事实 | 结果 |
|---|---|---|---|---|---|---|---|
| J1 首次开启复刻能力 | AC-1 | 平台管理员 / Team 1280、Team 390 | 模型尚未开启复刻 | 模型托管 → 语音模型行“音色复刻配置” → 勾选开启并选候选 → 保存 → 回读 | 语音页出现“创建专属音色”入口 | 配置 API 回读 `enabled=true` 且有候选 | Pass（UI-E2E + API-E2E） |
| J2 创建→试听→不同文本朗读→删除 | AC-2、AC-3、AC-4、AC-6、AC-7 | 租户创建者 / Team 1280、Team 390 | 空创建记录 | 语音页创建（内存 10.000s WAV、显示名、试听文本、授权声明）→ 202 → 轮询到可用的真实阶段 → 试听 → 切“我的专属音色” → 朗读另一段文本 → 删除 | 记录显示进度/费用/voice_id；试听可播放；合成成功并显示独立 Request ID；删除后状态为已删除 | 上传 1、复刻 1、试听取回 1、合成 1、删除 1；创建与合成请求标识不同，字符费用分别 0.000013 / 0.000017 USD（示例轮次） | Pass（UI-E2E + API-E2E + Data Reconciliation） |
| J3 试听不可用恢复 | AC-3 | 租户创建者 / Team 1280、Team 390 | 已有正常音色记录 | 受控上游仅令预览下载失败 → 新建设名 → 等待 `ready + demo_state=unavailable` → 点击“用此音色同步朗读” → 输入不同文本 → 生成 | 行内显示“音色已创建，试听暂不可用；可直接用此音色同步朗读。”与按钮；点击后选中该音色但不自动提交 | 复刻仍为 2 次（失败预览未重复复刻）、试听端点 409、同 `voice_id` 同步合成 200 | Pass（UI-E2E + API-E2E） |
| J4 系统音色失败时使用专属音色 | AC-4 | 租户创建者 | 已创建专属音色 | 切系统音色 → 令系统音色查询 401 → 重新查询 → 显示上游鉴权失败 → 切“我的专属音色” → 朗读 → 恢复系统音色 | 系统音色区显示错误；专属音色仍可选并成功朗读 | 专属音色合成 200、同一 `voice_id`；后端系统音色失败不阻塞专属目录 | Pass（UI-E2E + API-E2E） |
| J5 受理与后台取任务交叠 | AC-3、AC-6 | 创建者 + worker | 有效申请受理瞬间 | （受控 Go 用例）受理后行可见时样音已在确定性路径；立即执行 worker 轮次；重复轮次；真正重开 store 且清空样音 | 不提前 `interrupted`；样音就绪后最多一次上传/一次复刻；临时目录清空；真正重启缺样音仍失败且零上游 | 上传/复刻各 1；重启用例 `failed/speech_clone_interrupted` 且上游 0 | Pass（API-E2E + Data Reconciliation） |
| J6 真实供应商复刻 | AC-8 | 授权账号 | 无私有配置 | 只读能力预检 → 上传授权样音 → 复刻/试听 → 同音色合成 → 删除 | 需要真实账号与授权样音 | 缺 3 个私有变量，未发起请求 | Blocked / Not Run（External State） |

说明：J5 的 worker 触发是产品后台行为，不是用户 UI 步骤；J3/J4 的故障开关是受控测试上游的准备操作，用户步骤仍全部由页面完成。

## 5. 上轮 QA 问题闭环（同版复核）

| 上轮项 | 本版结果 | 证据 |
|---|---|---|
| QA-1（P2）试听取回失败无持久用例、页面无恢复入口 | **Closed** | `TestSpeechCloneDemoFetchFailureKeepsCreatedVoice` 三支失败分支进门禁；`speech-clone.tsx` 显示恢复提示与按钮；浏览器 1280/390 断言并通过 |
| QA-2（P3）字节/文本/显示名边界无持久用例 | **Closed** | `TestSpeechCloneSampleByteBoundary`、`TestSpeechCloneTextAndNameBoundaries`（含 64/65 码位、10000/10001 码点）进门禁 |
| QA-3（P3）系统音色失败时专属音色无持久/浏览器覆盖 | **Closed** | Go 用例 + 浏览器系统音色拒绝→专属音色合成→恢复 |
| QA-4（P3）`provider_message` 保存厂商自由文本 | **Closed** | 厂商 `status_msg` 不再读取；`ProviderDiagnosticsAreFixedClassifications` 锁定固定分类；源码复核确认 |
| QA-5（P3）模型页复刻配置无浏览器 E2E | **Closed** | 浏览器旅程在模型托管行打开“音色复刻配置”对话框，保存并回读能力/候选 |

## 6. 阶段与实际等待

| 阶段 | 实际时间 |
|---|---|
| 固定回归（tests 执行 21） | 2026-12-04T07:45:04Z → 08:07:40Z（22m36s）；其中 full-quick 453.7s、go-relay 864.4s、browser 组 26.0s、realprovider 组 4.6s |
| 架构审查（code_review 执行 22） | 2026-12-04T08:09Z 前后，exit 0，1 个模型批次完成 |
| 本轮独立 QA | 约 2026-12-04T08:10Z 起：克隆组 69.7s + 74.5s、前端 2.3s + 2.7s、浏览器 105.4s + 102.4s、真实组 0.9s、静态架构检查数秒 |
| 合入 | 未合入；本节点不提交、不推送、不创建 PR（由平台负责） |

## 7. 缺陷与遗留问题

| ID | 等级 | 问题 | 影响/处置 |
|---|---|---|---|
| R1 | P3 | 研发 `before-speech-page-1280.png` 页脚显示“console-controlled-verification · schema 11”，实为候选构建的“复刻关闭态”，不是 `8225e731` 基线构建；交接文字称其为“固定基线”不准确 | 不影响产品结论：变更后的页面与操作已由本轮独立 1280/390 浏览器旅程和截图复核，`after` 与真实候选相符；建议后续轮次用真实基线构建重拍或改标注为“候选克隆关闭态” |
| R2 | 观察 | `expireSpeechCloneDemos` 仍以 SQL `julianday` 批量过期保留期音频 | 属既有保留期清理，不在本轮 F1 清理重试策略范围；架构审查未再报，保持现状 |

上轮未发现产品功能缺陷；本轮独立验证亦未发现新的产品功能缺陷。跨租户/角色矩阵、失败清理、删除三态、已知/未知费用均有持久用例与实测证据。

## 8. 未验与环境限制

- **真实 MiniMax 复刻/试听/删除、真实账号能力、真实计费口径：Blocked/Not Run**。缺 `MINIMAX_API_BASE`、`MINIMAX_API_KEY`、`MINIMAX_CLONE_SAMPLE_FILE`；未上传真实个人样音、未向第三方发送付费或样音请求。受控结果不冒充真实能力。
- 本机沙箱禁止回环监听，未在本会话重跑依赖真实监听的 `cmd/model-relay` CLI 端口用例；固定回归以宿主回执（tests 执行 21）为准，四组全通过。
- 固定回归未由 QA 重跑，按原执行号复用；已用独立源码摘要、日志 sha、`source_unchanged` 与架构快照证实对应同一候选。
- 流式/后台长文本与专属音色的组合按本期设计在受理前禁用，不作为支持能力验证。
- `get_voice(voice_type=voice_cloning)` 的真实响应结构、删除“未找到”业务码、厂商试听 URL 实际有效期仍未验证（随真实组 Blocked）。

## 9. 证据索引（本目录）

- `qa-report-23.md`（本文件）
- `evidence-23/qa-clone-group-23.log`：独立 `go test -race ./internal/relay -run TestSpeechClone -v`，23 个测试函数 / 36 项（含子测）PASS
- `evidence-23/qa-web-speech-clone-23.log`：克隆/音频前端 2 文件 9 用例
- `evidence-23/qa-web-adjacent-23.log`：视频/传输前端 2 文件 22 用例
- `evidence-23/qa-real-clone-blocked-23.log`：真实私有组 Blocked 记录
- `evidence-23/qa-archcheck-23.md`：独立静态架构检查 `conformant` 与快照
- `evidence-23/qa-receipt-check-23.txt`：同版源码摘要、固定回归、架构回执与日志 sha 核对
- `evidence-23/qa-browser-runs-23.txt`：本会话 1280/390 浏览器运行摘要
- `evidence-23/qa-speech-clone-1280.png`、`qa-speech-clone-390.png`：独立创建→试听→合成→删除旅程截图
- `evidence-23/qa-speech-clone-demo-unavailable-1280.png`、`qa-speech-clone-demo-unavailable-390.png`：试听不可用时的恢复提示与“用此音色同步朗读”按钮
- 复用的同版回执：`test-results/verification/20261204T074448Z-2125973666/{state.json,verify.log}`；`harness-output/review.json`、`harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`
- 上轮已审证据保留：`qa/qa-report.md`、`qa/evidence/`（未覆盖）
- 研发前后截图：`../development/evidence/before-speech-page-1280.png`、`../development/evidence/after-speech-clone-demo-unavailable-1280.png`、`../development/evidence/after-speech-clone-demo-unavailable-390.png`（P3 标注问题见 §7）
- 临时验证文件与缓存：`test-results/qa-20261204-23/`（Git 忽略，不随交付）

## 10. 环境恢复

- 所有临时缓存、浏览器产物与日志均在 `test-results/qa-20261204-23/`（Git 忽略）内；未修改源码树。
- 浏览器运行后复测源码摘要仍为 `d5f23c5e…`；根目录无 `browser` 临时二进制；`git status` 仅含正式代码/测试/流程文档。
- 浏览器与 Go 用例均使用隔离临时目录、内存样音、随机端口/进程内 handler；未读写用户既有数据或配置。

## 11. Go / No-Go

**Go with known issues**：本候选 AC-1～AC-10 的产品行为与验收资产经同版复核与独立补验成立；固定回归与架构审查均通过且对应同一源码状态；上轮 QA-1～QA-5 全部闭环，无 P0/P1/P2 未关闭问题。真实 MiniMax 复刻/试听/删除保持 **Blocked/Not Run**，不因受控结果升级为已验证。§7 的 P3 证据标注问题（`before` 截图实为候选复刻关闭态）按 SOP 默认不阻塞，Owner 可在后续文档轮次选择修正或接受为已知问题。交人工确认交付。
