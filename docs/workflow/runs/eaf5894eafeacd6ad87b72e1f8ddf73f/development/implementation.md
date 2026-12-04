# Issue #182 实现记录：授权样音创建专属音色并朗读新文本

- Run：`eaf5894eafeacd6ad87b72e1f8ddf73f`；节点 development；执行 5（初版）、执行 8 与执行 11（架构审查返工）、执行 15（独立 QA 返工）；日期 2026-12-04
- 基线：main `8225e731f254a95f3c1d8fb085190cead59033c0`（schema 10）
- 设计：同目录 `design.md`（执行 4，AC-1～AC-10 / R1～R13）
- 候选存储：schema 11

## 1. 实际改动

### 后端（`internal/relay`，`cmd/model-relay`）

| 落点 | 内容 |
|---|---|
| `speech_clone_schema.go` | schema 11 单一步骤：`speech_clone_profiles`、`speech_clone_candidates`、`speech_clone_jobs`（含部分唯一在途索引、清理/保留索引）与结构/域探针。 |
| `store.go` / `upgrade.go` / `cmd/model-relay/main.go` | `CurrentSchema=11`；新装与 10→11 升级调用同一 `applySpeechCloneSchema`；启动执行 `recoverSpeechClones`；`serve` 准备并清空 `<DataDir>/speech-clone-tmp`（0700），启动/停止 clone worker；deployment-contract 更新为 `init/serve 11`、`upgrade_from 1..10`、`backup/restore 1..11`。 |
| `speech_clone_policy.go` | 角色（administrator/developer 可创建，finance 只读）、显示名/试听文本边界、`mrvc`+24 hex 的 `voice_id`、确定性 clone 候选、状态/可用/可删除判定、清理退避、错误码与 HTTP 状态。 |
| `speech_clone_audio.go` | 纯 Go 按内容识别 MP3/M4A/WAV 并解析真实时长；10.000–300.000 秒、1–20,000,000 字节；损坏/伪装/不支持编码拒绝。 |
| `speech_clone_provider.go` | `POST /files/upload`（multipart、`purpose=voice_clone`、整数 `file_id`）、`POST /voice_clone`（JSON 整数 `file_id`）、`POST /delete_voice`（`voice_type=voice_cloning`）、`POST /files/delete`（JSON 整数 `file_id` + `purpose`，核对 `base_resp` 与回显 id）、`POST /get_voice(voice_type=voice_cloning)` 只读存在性、`demo_audio` 经 `Policy.SupplierLink` 的服务器端取回；明确区分成功/明确拒绝/未知。 |
| `speech_clone_store.go` | 三表全部运行期 SQL：配置读写、受理事务（角色/Key/模型/授权/候选/字符价/幂等/跨标签页在途收敛/预留/费率快照）、状态守卫与阶段推进、成功/未知/失败/中断结算、删除/核对/取消、重启恢复、列表/详情/voices/试听读取、费用来源与投影、账本 enrichment。结算事务内的计费条目按 `speech_accounting.go` 给出的计划逐条写入，不在此另定序号/原因。 |
| `speech_accounting.go` | 新增 `speechCloneChargesFor`：试听字符回执与可选每音色单价分别成条，唯一决定序号、原因、依据与 `pending`；语言无关规则，无 SQL。 |
| `speech_clone_lifecycle.go` | 只通过 `speechCloneProvider` 窄接口编排上传→复刻→试听→ready、删除三态、只读核对、取消与文件清理退避；不含任何 SQL 或具体适配器类型。 |
| `speech_clone_worker.go` | 有界节拍（默认 2 秒）与私有临时目录创建/清扫；样音路径由请求 ID 确定性推导，worker 不保存任何在途状态。 |
| `speech_clone_api.go` | multipart 入口（手动 `MultipartReader`、请求体上限、120 秒读取期限、字段级错误）、列表/详情/试听/删除/核对/取消/voices 路由。 |
| `speech_store.go` / `speech_lifecycle.go` / `speech_async_store.go` | 合成受理先解析本地 `voice_id`：同租户+同创建者才可用，绑定上游/模型不重选；流式与后台长文本在触达上游前拒绝（`voice_mode_unsupported`）；账本 `operation_type`/`voice_source` 区分创建、即时合成、后台合成；补录对创建请求使用 `speech_clone_reconciliation`。 |
| `console_api.go` | 目录增加 `speech_clone_enabled`；模型级 `GET/PUT /admin/api/models/{alias}/speech-clone`。 |
| `speech_worker.go` | 保留清理同时过期试听 BLOB。 |

### 前端（`web/src`，`web/tests`）

| 落点 | 内容 |
|---|---|
| `web/src/features/speech-clone.tsx` | 独立“我的专属音色”区域：创建表单（显示名、样音、试听文本、授权声明）、真实记录列表、详情抽屉、试听/删除/核对/取消；在途记录 2 秒轮询；空态原因；切换租户清空。 |
| `web/src/features/speech.tsx` | 新增“音色来源：系统音色 / 我的专属音色”；专属音色只用于即时同步生成（`stream=false`），结果经产品音频端点播放；后台长文本自动切回系统音色并在服务端拒绝；系统音色既有流式/停止行为不变。 |
| `web/src/shared/speech-audio.ts` | 与 Go 同一组格式/时长/大小边界的浏览器预检（仅提示，服务端权威）。 |
| `web/src/shared/api.ts` | `upload` 增加受控 `X-Console-Key-ID` 选项。 |
| `web/src/shared/error-codes.ts` | 登记新增错误码。 |
| `web/src/features/editors.tsx` / `models.tsx` | 语音模型行新增“音色复刻配置”：开关、可选每音色单价（空≠0）、候选多选。 |

### 验证与文档

- `internal/relay/speech_clone_test.go`：受控复刻夹具（显式测试上游），覆盖创建→进度→试听→用同一 `voice_id` 合成不同文本→删除、样音边界、授权/隔离、未知与只读核对、明确失败重试、幂等/跨标签页收敛、删除失败/未知、文件清理失败与退避、未知费用补录、临时样音 0600 且用后删除。
- `tests/browser/console.go` / `console.mjs`：受控上游增加复刻接口与计数；真实 Go 服务旅程新增创建、试听、专属音色同步朗读、删除与 390px 记录区断言。
- `tests/realprovider/realprovider_test.go`：新增 `real-speech-clone-private`；先做只读 `get_voice(voice_type=voice_cloning)` 能力预检，再上传授权样音、轮询、试听、同 `voice_id` 合成不同文本、授权时删除；报告脱敏。缺配置/授权样音记 Blocked 并跳过。
- `tests/change-rules.json`、`tests/README.md`、`docs/engineering/sqlite-lifecycle.md`、`docs/engineering/console-architecture.md` 同步。

## 2. AC → 测试与执行

| AC | 持久用例 | 本次实际结果 |
|---|---|---|
| AC-1 能力登记、正式入口与授权边界 | `TestSpeechCloneAuthorizationAndIsolation`、`TestSpeechCloneSampleValidationNeverCallsProvider`；浏览器 `speech-clone-config-*`、模型页“音色复刻配置”；catalog `speech_clone_enabled` | 通过；未授权/停用 Key/其他创建者在触达上游前拒绝，计数为 0。 |
| AC-2 样音校验与授权声明 | `TestSpeechCloneSampleValidationNeverCallsProvider`、`TestSpeechCloneTempSampleRemovedAndPrivate`、`web/tests/speech-audio.test.ts`；浏览器 1280/390 创建旅程（内存 WAV，`setInputFiles`） | 通过；10.000/300.000 秒接受，9.999/300.001 秒、空/损坏/伪装拒绝；临时文件 0600 且上传后删除；缺授权 400。 |
| AC-3 创建、进度、试听与恢复 | `TestSpeechCloneCreateDemoSynthesizeDeleteJourney`、`TestSpeechCloneUnknownAndReadOnlyCheck`、`TestSpeechCloneDefiniteFailureIsRetryable`、`TestSpeechCloneIdempotentReplayAndCrossTabConvergence` | 通过；真实阶段推进、试听经产品端点、未知不自动重发、核对三值、明确失败可用新操作重试。 |
| AC-4 用专属音色朗读不同文本 | 同上的合成段、`TestSpeechCloneAuthorizationAndIsolation`（其他创建者 404）、流式拒绝；浏览器 `speech-clone-synthesize-*` | 通过；创建与合成是两条独立请求/上游调用；系统音色既有流式旅程继续通过。 |
| AC-5 隔离、隐私与私有内容 | 隔离/详情/voices/试听可见性用例；账本断言不含显示名；截图与报告脱敏 | 通过；创建者独占目录/详情/删除/核对；显示名不进共享账本；无样音/URL/原文进入公开产物。 |
| AC-6 删除、清理与可观察结果 | `TestSpeechCloneDeletionFailureKeepsVoiceUsable`、`TestSpeechCloneDeleteUnknownBlocksSynthesisAndRetries`、`TestSpeechCloneSampleFileCleanupFailureIsVisibleAndRetried`；浏览器删除断言 | 通过；删除三态、未知禁止合成、新操作重试、文件清理失败可见并按退避重试、历史请求/费用/音频保留。 |
| AC-7 费用、依据与日志 | 创建成功回执费用、`TestSpeechCloneConfiguredVoicePriceIsASeparateEntry`、`TestSpeechCloneUnknownFeeStaysPendingAndReconciles`、账本 `operation_type`/`voice_source` | 通过；有回执写 `speech_clone_demo`，配置单价另写 `speech_clone_voice_fee`（两条例目、来源 `provider_receipt+configured_voice_price`），无回执保持 pending/未知，补录写 `speech_clone_reconciliation`。 |
| AC-8 受控与真实证据分离 | 受控夹具显式标注；`real-speech-clone-private` 无私有配置时 Blocked | 受控通过；真实复刻 **Blocked/Not Run**（无授权私有配置与样音，未向第三方发送样音或付费请求）。 |
| AC-9 固定回归、架构审查、独立 QA | `make format-check`、`go vet`、`go build`、前端测试、浏览器旅程、`make architecture-check` | 见 §3；固定 `make verify-change` 与独立 QA 由自动化回归/QA 节点执行。 |
| AC-10 相邻能力不回归 | 既有 `TestSpeech*`、chat/SSE/embeddings/video/账本/备份升级用例；三视口浏览器旅程 | 本机可执行部分通过；监听端口相关用例受沙箱限制，待宿主固定回归复验。 |

## 3. 本次实际执行与结果

| 检查 | 命令 | 结果 |
|---|---|---|
| 格式 | `make format-check` | exit 0 |
| vet | `go vet ./...` | exit 0 |
| 构建 | `go build ./...`、`make build` | exit 0 |
| Go 定向 | `go test ./internal/relay -run 'TestSpeechClone'` | 通过 |
| Go 定向 | `go test ./internal/relay -run 'TestSpeech\|TestExplicitUpgrade\|TestConsoleMigration\|TestInstallationRecovery\|TestBackup'` | 通过（`TestHTTPRestartAndBackup` 需真实监听，沙箱 `bind: operation not permitted`，未计入代码失败） |
| 前端类型 | `tsc --noEmit -p web/tsconfig.json` | 通过 |
| 前端组件 | `vitest run` | 27 文件 / 181 用例通过 |
| 错误码契约 | `go run ./tests/errorcodes` | 通过（133 codes） |
| Node 工具测试 | `node --test tests/browser/*.test.mjs` | 70 通过 |
| 真实服务浏览器 | 项目浏览器工具 1280 / 390 / 1440 | 全部通过；新增 clone 创建/试听/同步朗读/删除断言；390px 记录区在带标签滚动容器内 |
| 架构 | `make architecture-check` | `conformant` |
| 受控样音/凭据 | 仅内存/WAV 与标记测试上游 | 未向真实第三方发送样音 |

本机沙箱关闭了回环监听绑定，因此 `make verify-change` 中依赖 `httptest.NewServer` / 真实 `net.Listen` 的 Go 用例无法在本会话内完整执行；这不是产品失败。固定回归与独立 QA 应在宿主运行并以其回执为准。

## 4. 视觉证据

- 前：`development/evidence/before-speech-page-1280.png`（基线 `8225e731…` 的真实 Go 服务 + 受控上游，语音页 1280）
- 后：`development/evidence/after-speech-clone-1280.png`（同一旅程与视口，候选版语音页，含“我的专属音色”与已创建的受控音色记录）
- 复现：项目浏览器工具 `run scope=1280`；旅程写入 `test-results/speech-form-1280.png`（前基线等价场景）与 `test-results/speech-clone-1280.png`（候选）。截图不含样音本体/文件名、URL、凭据或本机路径。

## 5. 未验与待宿主执行

- 真实 MiniMax 账号是否开通复刻、模型是否支持、试听 URL 有效期/回执字段/计费口径、`get_voice(voice_type=voice_cloning)` 实际结构、`files/delete` 真实语义：**Blocked/Not Run**，需 `REALPROVIDER_SPEECH_CLONE_ENV_FILE` 指向含 `MINIMAX_API_KEY`、`MINIMAX_API_BASE`、`MINIMAX_SPEECH_MODEL`、`MINIMAX_CLONE_SAMPLE_FILE` 的私有文件（可选 `MINIMAX_CLONE_DEMO_TEXT`、`MINIMAX_CLONE_DELETE=1`）。
- `make verify-change` 的完整 `go-relay` 监听类用例与 CLI 端口占用用例需在宿主执行。
- 删除/未知后的历史音频回放、重启恢复中的已知回执计费：实现保持保守（`demo_error=speech_clone_interrupted` + pending），未用受控用例替代真实账号结论。
- 流式/后台长文本与专属音色的组合按本期设计禁用；若真实账号验证支持，需另立变更。

## 6. 发布预检：临时浏览器二进制

- 根目录 `browser` 是项目浏览器工具对 `./tests/browser` 的临时编译产物，不是产品源码。交接前核对时该文件已不存在（最近一次浏览器工具运行已结束，未留下活动构建占用）；工作区也没有其他根目录大型可执行残留。
- 为防止宿主固定回归期间工具再次把二进制写在源码树并进入发布快照，`.gitignore` 增加 `/browser`；证据/临时产物统一放入已忽略的 `test-results/browser-artifacts/`。之后本节点的临时构建均显式输出到 `bin/`、`.cache/`、`$TMPDIR` 或 `test-results/` 等已忽略位置。
- 交接前 `git status` 仅包含正式代码、测试、文档和本次证据；未跟踪的 `browser` 不再出现。

## 7. 架构审查返工（执行 8）

架构审查（`code_review` 执行 7，候选 `5202de1e…`，报告 `harness-output/architecture/latest-report.json`）报 4 项 `new_or_extended` 模型发现、静态回归 0。逐项处理：

| 审查发现 | 处理 | 位置 |
|---|---|---|
| `saas_responsibilities`：lifecycle 内嵌 `charge_entries`/`admissions`/`demo_text_encrypted` SQL 与资金写入 | 全部结算、阶段推进、清理/核对/删除/取消写入移入 store 归属；lifecycle 不再含 SQL | `speech_clone_store.go`（新增 `markSpeechCloneUploaded`/`markSpeechCloneCloningStarted`/`markSpeechCloneCloned`/`clearSpeechCloneDemoText`/`beginSpeechCloneDeletion` 及 settle/record 系列），`speech_clone_lifecycle.go` |
| `saas_responsibilities`：lifecycle 自行决定费用序号/原因/依据，与既有会计路径重复 | 新增计费计划 `speechCloneChargesFor` 到会计归属；store 逐条原样写入；费用来源查询复用同一组原因常量 | `speech_accounting.go`、`speech_clone_store.go`、`speech_store.go` |
| `gateway_request_lifecycle`：worker 内存 map 与重启恢复各自持有在途样音状态 | 取消内存 map；样音路径由请求 ID 确定性推导（`sample-<request_id>`），受理后从随机上传名原子改名；取消/中断按同一路径清理 | `speech_clone_worker.go`、`speech_clone_api.go` |
| `gateway_upstream_separation`：lifecycle 依赖具体 `*minimaxSpeech` | 新增 `speechCloneProvider` 窄接口；构造点留在 provider 归属，lifecycle 只通过接口调用 | `speech_clone_provider.go`、`speech_clone_lifecycle.go` |

本次返工不改变产品行为、数据库 schema（仍为 11）或前端；`git diff` 仅后端归属调整与两份工程文档、实现记录。视觉与既有证据不变。

返工后实际执行（本机沙箱内）：

| 检查 | 结果 |
|---|---|
| `make format-check` | exit 0 |
| `go build ./...`、`make build` | 通过 |
| `go vet ./...` | 通过 |
| `go test -race ./internal/relay -run 'TestSpeechClone'` | 15 个用例全部通过；新增 `TestSpeechCloneAcceptedWithoutSampleSettlesInterrupted`（重启清空样音后按 interrupted 收敛且不触达上游）与 `TestSpeechCloneAbandonRemovesPrivateSample`（取消删除确定性样音文件）锁定本次归属调整的行为 |
| `go test ./internal/relay -run 'TestSpeech|TestWriteSpeech|TestReconciliation'` | 通过 |
| 项目浏览器工具 `run scope=1280` / `scope=390` | 真实 Go 服务 + 受控上游旅程通过（含 clone 创建/试听/同音色同步朗读/删除与 390px 记录区）；两次运行 exit 0 |
| `make architecture-check` | `conformant`（最终 snapshot `ec79a83e…`） |

未验项与 §5 相同：`make verify-change` 的宿主回归、真实 MiniMax 复刻/试听/删除仍为 Blocked/Not Run；本轮未向第三方发送样音或付费请求。

## 8. 架构审查返工（执行 11：异步入口归属）

架构审查（`code_review` 执行 10，候选 `4f4fd8c5…`，报告 `harness-output/architecture/latest-report.json` 与 `architecture-disposition.json`）报 1 项 `new_or_extended`、静态回归 0：

- `saas_responsibilities`：`speech_async_store.go` 在异步受理事务内直接调用 `speechCloneJobByVoice`（voice-clone store 读取器）并内联推导 `voice_mode_unsupported`，把另一能力的归属判定嵌进异步存储路径，且与 `speech_store.go` 的同步入口重复。主干无此跨能力耦合。

处理：

| 审查发现 | 处理 | 位置 |
|---|---|---|
| 异步存储直读 clone 表并重复归属判定 | 新增只读音色归属窄接口 `speechVoiceOwnership`（`VoiceAccess` 返回 `speechVoiceSystem`/`speechVoiceOwned`/`speechVoiceForeign`），实现 `cloneVoiceOwnership` 与唯一构造点 `speechCloneVoiceOwnership` 留在 clone 能力，schema 门槛也由实现持有；同步与异步受理都只依赖该接口 | `speech_clone_store.go`、`speech_store.go`、`speech_async_store.go` |
| 两个入口各写一遍“谁能用、哪个入口可用” | 单一规则 `speechVoiceEntryRefusal`：他人音色统一 `not_found`，本人音色仅同步入口可用，流式与后台在触达上游前 `voice_mode_unsupported` | `speech_clone_policy.go` |
| 行为差异（异步遇到他人私有音色此前会落入普通合成路径） | 统一为 `not_found`（404），不泄露他租户音色存在性，仍不触达上游 | `speech_async_store.go`、新增用例 |

新增持久回归（`internal/relay/speech_clone_test.go`）：`TestSpeechClonePrivateVoiceRefusedOnBackgroundEntry`
- 本人私有音色提交后台长文本：409 `voice_mode_unsupported`，受控上游 `submitHits=0`。
- 同租户另一管理员（不同创建者）提交同一 `voice_id`：404 `not_found`，`submitHits=0`。
- 该用例进入既有 `TestSpeechClone*` 组；修前代码在第二段会落入普通异步路径并触达上游，可捕捉本次行为修正。
- 红/绿验证：临时恢复旧的异步内联判定后运行该用例，第二段实际返回 `200`/`state=queued`/`provider_task_id=remote-task-1`（即他人音色被真实提交）；恢复修复后通过。失败输出见 `development/evidence/red-speech-voice-seam.log`（已脱敏，仅含请求/状态字段）。

本次返工不改变数据库 schema（仍为 11）、API 合同或前端；`speech_clone_test.go`/`speech_async_test.go` 仅增用例与一个小型测试辅助（`postAsyncAs`）。

返工后实际执行（本机沙箱内）：

| 检查 | 结果 |
|---|---|
| `make format-check` | exit 0 |
| `go build ./...`、`make build` | 通过 |
| `go vet ./...` | 通过 |
| `go test -race ./internal/relay -run 'TestSpeechClone'` / `'TestSpeechClone\|TestSpeechAsync'` | 通过 |
| `go test -race ./internal/relay -run 'TestSpeech\|TestWriteSpeech\|TestReconciliation\|TestLedger'` | 通过 |
| 项目浏览器工具 `run scope=1280` / `scope=390` | 通过；`speech_clone_config/create/demo/synthesis/delete` 与 `speech_async_*` 均 true。390 首次运行在无关的 `seedance-success-390` 详情文本断言偶发失败（`detail shows the provider`，视频旅程），同 scope 立即重跑通过；非本次改动路径 |
| `make architecture-check` | `conformant`（snapshot `29466bcc80a3fae9d6b75e3872458a0014c65025583ae3a5e0269d6f5692bdb2`） |

未验项与 §5 相同：`make verify-change` 的宿主回归、真实 MiniMax 复刻/试听/删除仍 Blocked/Not Run；本轮未向第三方发送样音或付费请求。

## 9. 同版线索复核（执行 11 追加：受理与后台取任务的样音竞态）

用户补充的同版静态风险：受理事务提交 `accepted` 后才把样音改名到确定性路径，后台可即时取到该行，缺文件分支可能误判 `interrupted`。按受控样音与受控上游复核，**风险属实**：

- 红证据：按原顺序（提交 `accepted` → 立即 worker 轮次 → 再改名）执行，行落 `failed/speech_clone_interrupted`，上游上传=0、复刻=0。
- 修正：`speechCloneCreate` 先确定请求标识并把样音放到确定性私有路径，再调用 `admitSpeechClone`（受理接收调用方 `requestID`）；受理失败/幂等回放/并发收敛时删除该文件。删除不再使用的 `stageSpeechCloneSample`，缺文件兜底保留。
- 不变项：schema 11、API、前端与视觉不变；真实重启的缺样音仍由 `recoverSpeechClones` 落 interrupted 且零上游。

新增持久回归：`TestSpeechCloneAdmissionStagesSampleBeforePickup`（受理后即 accepted 不提前失败；样音已在位；一次 worker 轮次恰好 1 次上传 + 1 次复刻；重复轮次不重复；临时目录清空）与 `TestSpeechCloneRestartWithoutSampleSettlesInterrupted`（真正重开 store 后 interrupted、受理释放、零上游）。既有 `TestSpeechCloneAcceptedWithoutSampleSettlesInterrupted` 继续通过。

单独证据：`development/evidence/clone-admission-pickup.md`（线索、红/绿证据与命令）。`docs/engineering/console-architecture.md` 同步“行可见时字节已在位”的不变式。

执行结果（本机沙箱）：

| 检查 | 结果 |
|---|---|
| `make format-check`、`go vet ./...`、`go build ./...`、`make build` | 通过 |
| `go test -race ./internal/relay -run 'TestSpeechClone|TestSpeechAsync'` | 通过 |
| `go test -race ./internal/relay -run 'TestSpeech\|TestWriteSpeech\|TestReconciliation\|TestLedger'` | 通过 |
| `make architecture-check` | `conformant`（最终 snapshot `1fc31395081772556e2a49b56a83317478d084df94cdbf9ab1a21d537d8f64a2`；§8 的 `29466bcc…` 为上一轮源码状态） |
| 项目浏览器工具 `run scope=1280` / `scope=390` | 通过（真实 Go 服务 + 受控上游；clone 创建/试听/同步朗读/删除断言未受影响） |

本轮无可见 UI 变化，视觉证据沿用 §4 的同场景 1280 前后 PNG。

真实 MiniMax 复刻/试听/删除仍 Blocked/Not Run（无私有配置与已授权样音）；未上传真实个人样音。

## 10. 独立 QA（执行 14，No-Go）返工（执行 15）

独立 QA 复核产品行为通过，但按 AC-3/R12/AC-9 判定验收资产不足：试听取回失败没有持久用例，页面在 `ready + demo_state=unavailable` 时没有“音色已创建、试听暂不可用 / 改用同步朗读”的恢复入口；另有 4 个 P3 覆盖/一致性问题。逐项处理如下。

| 项 | 处理 | 落点 |
|---|---|---|
| QA-1（P2）试听取回失败持久覆盖 | 受控夹具新增预览下载开关；Go 用例覆盖 HTTP 失败、非 MP3、超产品上限三条真实失败分支：状态 `ready` + `demo_state=unavailable`、试听端点 409、同音色继续同步合成、重复 worker 轮次不重复复刻、投影不含厂商 URL/自由文本。浏览器真实 Go 旅程新增“预览下载失败”创建：断言提示与恢复按钮、点击后以同一 `voice_id` 同步朗读成功、上游复刻仍为 1 次。 | `internal/relay/speech_clone_test.go`（`TestSpeechCloneDemoFetchFailureKeepsCreatedVoice`）、`tests/browser/console.go`、`tests/browser/console.mjs`、`web/tests/speech-clone.test.tsx` |
| QA-1 页面恢复入口 | `ready`/`delete_failed` 且 `demo_state != ready` 时显示“音色已创建，试听暂不可用；可直接用此音色同步朗读。”和“用此音色同步朗读”按钮；点击切到即时同步、选中该音色，不自动提交、不重新取回试听、不重新复刻。 | `web/src/features/speech-clone.tsx`、`web/src/features/speech.tsx` |
| QA-2（P3）服务端边界 | 新增持久用例：20,000,000 字节接受 / 20,000,001 字节 413；空/空白显示名、65 码位显示名、空试听文本、10001 码点试听文本拒绝；64 码位显示名与 10000 码点试听文本接受。 | `internal/relay/speech_clone_test.go`（`TestSpeechCloneSampleByteBoundary`、`TestSpeechCloneTextAndNameBoundaries`） |
| QA-3（P3）系统音色失败 | 新增 Go 用例：系统音色查询 401 时专属音色目录仍返回该音色并可同步合成；浏览器旅程在已创建音色后切换系统音色为拒绝、重新查询失败，再切回专属音色朗读成功，最后恢复系统音色。 | `internal/relay/speech_clone_test.go`（`TestSpeechCloneVoiceCatalogSurvivesSystemVoiceFailure`）、`tests/browser/console.mjs` |
| QA-4（P3）`provider_message` 自由文本 | 厂商 `base_resp.status_msg` 不再读取/保存；创建/删除诊断只存产品码与固定分类（HTTP/业务拒绝均写 `provider rejected the request`），新增纯分类用例锁定。设计 §7.2 原口径即“固定分类”，实现与之对齐。 | `internal/relay/speech_clone_provider.go`、`internal/relay/speech_clone_test.go` |
| QA-5（P3）模型页配置对话框 | 浏览器旅程改为在模型托管行点开“音色复刻配置”，勾选开启与候选后保存，再回读能力与候选；不再只依赖直接 PUT。 | `tests/browser/console.mjs` |

红/绿与失败证据：

- QA-4 红证据：临时恢复 `base.StatusMsg` 后运行分类用例，实际输出 `business rejection diagnostic: "invalid api key: internal detail"`；恢复固定分类后通过。日志见 `development/evidence/red-provider-message.log`（受控合成文本，不含样音文件名）。
- QA-1 页面红/绿：新增前端用例要求在 `demo_state=unavailable` 时渲染提示与“用此音色同步朗读”；修前页面只有禁用的“试听不可用”且无该按钮，用例无法通过；修后 6 个前端用例通过（含从恢复入口以同一 `voice_id` 同步提交的页面级断言）。
- 其余新增用例针对 QA 已独立探针确认的正确行为建立持久回归，修前同样通过（属覆盖补齐而非行为修正）。

本轮实际执行（本机沙箱，隔离 `GOCACHE=test-results/gocache`）：

| 检查 | 命令 | 结果 |
|---|---|---|
| 格式 | `make format-check` | exit 0 |
| vet | `go vet ./cmd/... ./internal/... ./tests/browser ./tests/realprovider ./tests/verify ./tests/errorcodes` | exit 0 |
| 构建 | `go build ./...`、`make build`、`make console-build` | 通过 |
| Go 克隆组 | `go test -race -count=1 ./internal/relay -run 'TestSpeechClone' -parallel=4` | 通过（含新增 5 个用例/子测） |
| Go 相邻 | `go test -race -count=1 -timeout=0 ./internal/relay -run 'TestSpeech\|TestWriteSpeech\|TestReconciliation\|TestLedger' -parallel=4` | 通过 |
| 前端 | `vitest run --config web/vite.config.ts` | 27 文件 / 183 用例通过 |
| 真实服务浏览器 | 项目浏览器工具 `run scope=1280` 与 `scope=390` | 均 exit 0；新增模型对话框保存、系统音色失败恢复、预览不可用创建与恢复朗读断言；390px 记录区仍在带标签滚动容器内 |
| 架构 | `make architecture-check` | `conformant`（snapshot `f2a380a7…`） |
| 发布预检 | 根目录 `browser` 临时二进制在工具结束后移入 `test-results/browser-artifacts/model-relay-browser-tool`；`git status` 只含正式代码/测试/文档 | 通过 |

视觉证据（本轮新增状态）：
- 前：`development/evidence/before-speech-page-1280.png`（固定基线 `8225e731` 的语音页，无专属音色区）
- 后：`development/evidence/after-speech-clone-demo-unavailable-1280.png`（当前候选，受控创建成功但预览取回失败的记录；显示“音色已创建，试听暂不可用”与“用此音色同步朗读”）
- 同场景 390px：`development/evidence/after-speech-clone-demo-unavailable-390.png`
- 复现：项目浏览器工具 `run scope=1280|390`；旅程使用内存 WAV、受控回环上游并在 `/test/speech-clone-demo-mode` 显式开启预览失败；截图不含样音本体/文件名、厂商 URL、凭据或本机路径。

真实 MiniMax 复刻/试听/删除仍 **Blocked/Not Run**：缺 `MINIMAX_API_BASE`、`MINIMAX_API_KEY`、`MINIMAX_CLONE_SAMPLE_FILE`，未向第三方发送样音或付费请求；受控结果不冒充真实能力。

## 11. 固定回归 390 视频详情偶发失败：夹具竞态修正（执行 17）

固定回归 `make verify-change` 返回 exit 2：`full-quick: make verify-quick-gates` 在
`console-real-go-ui` 的 `seedance-success-390` 断言 `detail shows the provider` 失败；
同次的 1280/1440 与全部 `speech_clone_*`/`speech_async_*` 诊断通过。复核为**测试夹具
读取时机竞态，不是产品行为变化**，本需求源码与验收范围不变。

- 根因：Seedance 文生提交只等 POST 响应就取列表首行；页面随后 `readList()` 的刷新
  尚未落地时，首行仍是上一段 MiniMax 任务（已 succeeded），于是拿到了旧任务标识，
  “查看”打开的是 MiniMax 详情。
- 修正：任务标识改取提交回执 `id` 并等待该行；打开详情先等标题含任务标识；首帧
  提交同样以回执 `id` 定位。断言强度未降低（一次创建、重放不重复、详情厂商/远端
  模型、产物字节与费用未知均保留）。
- 同轮 1440 复验发现既有自动播放计数竞态（受控上游异步计数，`7 !== 6`）：改为提交
  前取基线、等本次提交回执后再比较显式播放前后计数。若显式播放真的新建上游请求，
  断言仍会失败。
- 红/绿证据与命令：`development/evidence/console-detail-race.md`；固定回归红证据为
  `test-results/verification/20261204T064347Z-1841047510/verify.log:417`（本地隔离回执）。

本轮实际执行（项目浏览器工具，真实 Go 服务 + 受控回环上游）：

| 检查 | 结果 |
|---|---|
| `node --check tests/browser/console.mjs` | 通过 |
| `run scope=390`（修正后两次） | exit 0；`console-real-go-ui` passed |
| `run scope=1280` | exit 0 |
| `run scope=1440`（自动播放计数修正后） | exit 0 |
| 固定回归 `make verify-change` 的宿主重跑 | 待自动化回归节点执行 |
| `make architecture-check` | 本段未改产品包边界；候选仍沿用 §10 的 `conformant` 结论 |

真实 MiniMax 复刻/试听/删除仍 Blocked/Not Run（无私有配置与已授权样音）；未上传
真实个人样音、未向第三方发起付费请求。视觉证据沿用 §10（本轮无可见 UI 变化）。

## 12. 架构审查返工（执行 20）

`code_review`（执行 19）候选 `8a0be181` 返回 exit 10：0 条静态回归、5 条模型 finding
（4 条 `new_or_extended`，1 条 `worsened`）、0 条 unresolved、无 blocker。逐项回执与
处置见 `development/review-evidence-20.md`。本轮修正与其持久回归：

| Finding | 修正 | 回归/证据 |
|---|---|---|
| `gateway_request_lifecycle` | store 只按状态选择清理行并返回 `sample_file_retry_at`；到期比较与退避只在 lifecycle/policy 纯函数 | `TestSpeechCloneSampleFileCleanupFailureIsVisibleAndRetried`（退避前后零/一次上游删除） |
| `state_ownership` | 清理观测改为“清理状态 + 尝试次数”双条件守卫，尝试数 SQL 内原子 +1；上传/复刻落账返回是否赢得守卫 | 新增 `TestSpeechCloneCleanupObservationIsGuarded`；既有 `TestSpeechCloneUnknownAndReadOnlyCheck`、删除/重启用例 |
| `saas_responsibilities` | 候选与本人音色可用性 SQL 从 `speech_clone_policy.go` 移入 `speech_clone_store.go`，policy 保持纯规则 | `TestSpeechCloneAuthorizationAndIsolation`、`TestSpeechClonePrivateVoiceRefusedOnBackgroundEntry`、`TestSpeechCloneVoiceCatalogSurvivesSystemVoiceFailure` |
| `dependency_direction` | relay 删除 `os.TempDir` 默认与 `ClearSpeechCloneTempDir`；serve 以 `prepareSpeechCloneTempDir` 创建并清空 0700 目录，relay 只消费显式配置 | `TestSpeechCloneRestartWithoutSampleSettlesInterrupted`、`TestSpeechCloneTempSampleRemovedAndPrivate`、浏览器真实服务旅程 |
| `frontend_features` | `ApiClient.upload` 只接受通用 `operation`/`headers`；特性经 `gatewayKeyHeaders` 传入已声明头 | `web/tests/speech-clone.test.tsx`、`web/tests/videos.test.tsx` |

本轮实际执行（本机沙箱，隔离 `GOCACHE=$TMPDIR/go-build-cache`）：

| 检查 | 结果 |
|---|---|
| `go build ./...`、`make format-check`、`go vet ./...` | 通过 |
| `go test ./internal/relay -run 'TestSpeechClone' -count=1` | 通过 |
| `go test ./internal/relay -run 'TestSpeech' -count=1` | 通过 |
| `npm run typecheck:console`；聚焦 vitest（克隆/音频/视频） | 通过（3 文件 / 23 用例） |
| 项目浏览器工具 `scope=1280`、`390`、`1440` | 均 exit 0；`console-real-go-ui` passed |
| `make architecture-check` | `conformant`（snapshot `44db55c8…`） |
| 宿主固定回归 `make verify-change` | 待自动化回归节点重跑 |

未验：真实 MiniMax 复刻/试听/删除仍 Blocked/Not Run（缺 `MINIMAX_API_BASE`、
`MINIMAX_API_KEY`、`MINIMAX_CLONE_SAMPLE_FILE`，未上传真实个人样音、未向第三方发送
付费请求）；架构审查需对同一候选重跑确认 finding 清零。本轮无可见 UI 变化，视觉证据
沿用 §10 的同场景前后图。QA 遗留探针目录已移入 Go 忽略名 `test-results/qa-20261204/_probe`
以保证 `go vet ./...` 不扫描临时包，未删除证据。
