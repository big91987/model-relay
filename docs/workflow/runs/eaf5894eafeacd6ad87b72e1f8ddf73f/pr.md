# 【产品功能】支持授权样音创建专属音色并朗读新文本

此前语音页只能使用平台提供的系统音色：团队用户即使拥有自己的授权样音，也无法在 Model Relay 内复刻音色，更无法用复刻结果朗读下一段文本。现在语音页新增「我的专属音色」：上传合规样音并确认说话人授权后，可在页面看到真实的上传、复刻与试听进度；音色创建成功后可先试听，再用同一音色在既有即时朗读入口读一段**不同**的文本。创建记录、失败原因与恢复操作、试听/合成各自的请求标识、字符依据和费用（已知或“未知/待确认”）都在控制台可查；音色、样音与结果按租户 + 创建者隔离，删除后标识不可复用。

本 PR 承接批次 #81 第 22 项、原需求 #103 与 Issue #182。依赖已合入的第 18 项 MiniMax 文本转语音（复用了既有语音入口、授权链、字符计量、请求日志与音频保留），按本项范围完成端到端交付。原需求 #103 保留供追溯。

## 改了什么

### 用户可见

- **独立「我的专属音色」区域**：位于既有 `#/speech` 页，创建表单默认折叠。表单要求选择当前租户可用 Key、已授权且管理员开启复刻的语音模型，填写显示名、样音、试听文本，并显式勾选「已获得该样音中说话人的使用授权」（`voice_clone_v1`）。空态按未开启复刻 / 未登记候选 / 未授权 / 未定价 / 上游不可用给出具体原因，不注入演示音色。
- **正式上传前的统一边界**：样音按内容识别 MP3 / M4A / WAV（不只看扩展名/MIME），时长 10.000–300.000 秒，大小 1–20,000,000 字节（10 进制 MB）；显示名去空白后 1–64 个 Unicode 字符；试听文本去空白后 1–10,000 Unicode 码位。前端先提示，服务端权威重算；空文件、损坏、伪装扩展名、缺授权声明均在触达厂商前拒绝，错误为字段级中文并保留已填内容。
- **真实进度，不伪造百分比**：创建记录区分 `accepted → uploading → uploaded → cloning → fetching_demo → ready`，并可进入 `failed / creation_unknown`；详情显示各阶段真实时间与已用时长。离开页面、刷新或服务重启后记录仍可查，进行中的记录按服务端状态继续推进。
- **失败与未知可操作**：明确失败给出中文原因与恢复操作（换模型/Key、缩短试听文本、重新上传合规样音、以新操作标识重试等）；超时、断连、响应缺失或无法判断的 5xx 落「创建结果未知」，说明可能已在上游产生文件或音色、可能计费且不自动重试，并提供只读核对与「以新操作标识重新创建」。
- **试听由产品托管**：厂商返回的试听 URL 只在服务端即时取回，校验为可播放 MP3 后存入受控音频，页面通过产品音频端点回放/下载；URL、原始响应、样音本体与文件名不进入浏览器、日志、导出或证据。试听取回失败时音色仍保持可用，页面显示「音色已创建，试听暂不可用；可直接用此音色同步朗读。」并提供「用此音色同步朗读」按钮，不重新拉取试听、不重复复刻。
- **先试听，再朗读不同文本**：语音表单新增「音色来源：系统音色 / 我的专属音色」。专属音色只用于即时同步生成（`stream=false`），创建记录与合成结果是两条独立请求：各有 Request ID、操作类型、字符依据与费用。系统音色原有的即时/流式/停止行为不变；系统音色查询失败只影响系统音色区域，已创建的专属音色仍可选并合成。
- **删除三态与历史保留**：只有创建者可删除自己的音色，删除使用创建时绑定的上游与凭据。成功显示「已删除」，该 `voice_id` 不可再用于试听或合成且永不复用；失败保留「可用但删除失败」并可重试；结果未知显示「删除结果未知」，核对前禁止再用该音色合成。历史请求、费用与未过期音频保留到各自保留期。
- **费用与日志可核对**：创建（含试听）与后续合成分别显示字符依据、上游字符回执（如有）、费率、平台费用与来源（实际回执 / 配置单价 / 补录 / 未知）。无回执时保持「未知/待确认」而不是 0；每条记录可带 `request_id` 跳到调用日志核对。示例受控轮次创建费用 0.000013 USD、合成 17 字符费用 0.000017 USD。
- **管理与隔离**：模型托管页对 `kind=speech` 模型新增「音色复刻配置」对话框：开启开关（默认关闭）、可选每音色复刻单价（留空与 0 不同）、候选多选（至少一个已核对候选才能开启），保存带 `expected_revision` 冲突处理。专属音色按租户 + 创建者隔离；同租户其他用户（含租户管理员）与跨租户统一 404，不泄漏存在性、显示名或费用细节；财务只读，不能创建、使用或删除音色。
- **390px**：创建表单纵向排列，创建记录表放入带标签的横向滚动容器，详情沿用既有对话框滚动与焦点处理；状态、按钮与错误均有可聚焦标签。

### 后端、协议与存储

- **schema 11**：新增 `speech_clone_profiles`（模型级开关、可选每音色单价、revision）、`speech_clone_candidates`（alias + upstream 能力登记）与 `speech_clone_jobs`（创建尝试/音色、状态与阶段时间、样音元数据、试听 BLOB、费用快照、清理与删除状态），含在途唯一索引与清理/保留索引。新装直接建 11，升级支持 1–10 → 11（先备份、失败保留源数据）；`serve` 只接受 11，备份/恢复白名单同步；启动执行 `recoverSpeechClones` 并清空私有临时目录。
- **上传与临时样音**：multipart 逐部分读取（不用 `ParseMultipartForm`），请求体上限为样音上限 + 256 KiB，读取总时限 120 秒；样音流式写入 `<DataDir>/speech-clone-tmp`（目录 0700、文件 0600），上传厂商调用结束后立即删除，受理失败/取消/重启同样清理。数据库只保留格式、时长、字节数、内部哈希与厂商文件标识，不保存路径或文件名。
- **MiniMax 协议适配**：`POST /v1/files/upload`（multipart `purpose=voice_clone`，整数 `file_id`）、`POST /v1/voice_clone`（JSON 整数 `file_id`、产品生成的 `voice_id`、试听文本与模型）、`POST /v1/delete_voice`（`voice_type=voice_cloning`）、`POST /v1/files/delete`（JSON 整数 `file_id` + `purpose`，同时核对 HTTP 与 `base_resp` 业务状态）、`POST /v1/get_voice(voice_type=voice_cloning)` 只读核对。`demo_audio` 经既有 `Policy.SupplierLink` 在服务端取回（HTTPS 或绑定上游同源 HTTP、30 秒超时、20 MB 上限），校验 MP3 后落库；URL 不落库、不进浏览器/日志/证据。
- **至多一次创建，未知不重发**：创建使用 `generation_operations`（Key + `Idempotency-Key`）与「租户+创建者+Key+alias+显示名+样音哈希+试听文本哈希」的在途唯一索引；并发双击、跨标签页与重复请求收敛到同一记录，至多一次上传、一次复刻。只有明确成功或明确拒绝才落成功/失败；超时、断连、缺关键字段、无法判断的 5xx 与重启窗口落「未知」，持久化且不自动重发。`voice_id` 由服务端生成 `mrvc` + 24 位小写十六进制（28 位），本地唯一，删除后也不复用。
- **绑定上游与合成解析**：创建记录保存模型、上游与 `voice_id`。后续试听/删除/合成只使用这条绑定，不参与通用候选路由或故障切换；专属音色仅允许即时同步生成，流式与后台长文本在受理前返回 `voice_mode_unsupported`，页面同时禁用并说明。合成前复核租户、创建者、状态、alias、候选登记、上游可用、Key 授权与字符价，任一不满足在触达厂商前拒绝。
- **清理与删除**：本地样音在所有路径删除；厂商样音文件在上传成功且复刻结束后调用 `files/delete`，按 30 秒 → 2 分钟 → 10 分钟 → 1 小时封顶退避重试，状态区分待清理/已清理/清理失败/保留待核对/结果未知，不伪装已清理。创建未知时不自动删除可能仍被引用的厂商文件。删除音色不删除历史请求、费用与非过期音频。
- **计费与账务**：创建请求 `usage_unit=characters`，试听按字符与受理时费率快照结算，可选每音色单价作为独立费用条目，来源可辨（`provider_receipt` / `configured_voice_price` / 组合 / `reconciliation`）；无回执保持 `pending=1`，未知不写 0。合成沿用既有字符计费，token 不适用。调用日志新增 `operation_type=speech_clone_create` 与 `voice_source=cloned`，创建行不显示显示名。
- **模块归属**：lifecycle 只通过 `speechCloneProvider` 窄接口编排，SQL 与资金写入归 store，费用计划归 `speech_accounting.go`；同步与异步入口共用只读音色归属接口与单一入口规则；`serve` 拥有私有临时目录，relay 只消费显式配置。`architecture.json` 现有边界保持，新增能力在既有包内按职责归属。

### 测试与核验入口

- `internal/relay/speech_clone_test.go`：受控复刻夹具（显式测试上游），覆盖创建→进度→试听→同 `voice_id` 合成不同文本→删除、样音格式/时长/字节边界、授权与跨租户/跨用户拒绝、未知与只读核对、幂等与跨标签页收敛、删除失败/未知、文件清理失败与退避、受理与后台取任务竞态、重启缺样音、未知费用补录、临时样音 0600 且用后删除。
- `web/tests/speech-clone.test.tsx`、`web/tests/speech-audio.test.ts`：创建表单、边界预检、恢复入口、音色来源与合成提交。
- `tests/browser/console.go` / `console.mjs`：受控上游增加复刻接口与计数；真实 Go 服务 1280/390 旅程覆盖配置对话框、创建 202、真实进度、试听不重复复刻、同音色朗读不同文本、系统音色失败恢复、删除与试听不可用恢复。
- `tests/realprovider/realprovider_test.go`：新增 `real-speech-clone-private` 私有组，先做只读 `get_voice(voice_type=voice_cloning)` 能力预检，再上传授权样音、复刻/试听、同 `voice_id` 合成不同文本、授权时删除；缺配置时逐个记录 Blocked 并跳过。
- `tests/change-rules.json`、`tests/README.md`、`docs/engineering/sqlite-lifecycle.md`、`docs/engineering/console-architecture.md` 同步新组、schema 11 与「行可见时样音字节已在位」的不变式。

## 如何验证

### 复现步骤

1. **管理员开启能力**：进入「模型托管」，对 `kind=speech` 模型点「音色复刻配置」，至少勾选一个已核对支持复刻的候选并开启（可留空或填写每音色单价），保存后回读；确保目标租户已授权该模型并持有可用 Key。
2. **上传与创建**：进入「语音」→「我的专属音色」→「创建专属音色」，选择模型、Key，填写显示名与试听文本，选择 10 秒至 5 分钟的 MP3/M4A/WAV，勾选授权声明后提交。观察记录从 `accepted` 推进到 `ready`；用 9.999 秒、300.001 秒或超过 20,000,000 字节的文件应在本地/服务端被拒绝且不产生上游调用。
3. **试听与朗读不同文本**：在记录行试听；再切「音色来源：我的专属音色」，选中该音色，输入与试听文本不同的内容并即时朗读。核对创建与合成是两条不同 Request ID 的记录，字符依据与费用分别显示，调用日志各恰好一条。
4. **失败恢复**：让受控上游令试听下载失败，新建记录应显示「音色已创建，试听暂不可用」与「用此音色同步朗读」按钮；点击后只切到同步朗读并选中该音色，不自动提交、不重复复刻。
5. **删除与隔离**：删除自己的音色后，该 `voice_id` 不能再用于合成；用同租户其他用户或他租户账号按标识读取/使用/删除应统一 404。删除失败可重试，删除未知时禁止合成。
6. **仓库验证**：宿主执行项目固定入口 `make verify-change`；本 Run 的自动化回归、架构审查与独立 QA 回执见下表。

### 实际执行结果

| 检查 | 版本 / 回执 | 实际结果 | 证据 |
| --- | --- | --- | --- |
| 固定回归 `make verify-change` | 基线/HEAD `8225e731…`；候选工作树 `d5f23c5e…`（300 文件，go1.27.4）；tests 执行 21，回执 `test-results/verification/20261204T074448Z-2125973666` | `gate_exit=0`、`exit_code=0`、`failed_commands=0`、`source_unchanged=true`、`candidate_unchanged=true`；四组全过：`full-quick` 453.7s、`go-tests-browser` 26.0s、`go-tests-realprovider` 4.6s、`go-relay` 864.4s（总 22m36s）。`verify.log` 1,144,919 字节，sha256 `b0a09367…` 与回执一致、无截断；0 条 FAIL，唯一 `SKIP` 为 `TestConsoleClockRecoveryWorker`（子进程 env 用例，行为由 InProcess/ActualHTTP 覆盖）。日志中 327 条顶层 PASS 行、322 个唯一测试名（5 个同名用例各出现两次）；23 个 `TestSpeechClone*` 顶层用例全部 PASS（含子测共 36 项）。真实私有组均为 `not_run/private_config_absent` | [QA 同版回执核对](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/qa/evidence-23/qa-receipt-check-23.txt) |
| 正式架构/代码审查 | code_review 执行 22；base `8225e731…`，候选 `dda18397…`，`changed_paths=30`，候选快照 `44db55c8…` | `exit_code=0`、`review_mode=incremental`、`source_unchanged=true`、`model_called=true`（1/1 批）；`architecture_model_status=no_findings`；findings / baseline_findings / regressions / advisories / unresolved 均 0；archcheck exit 0。独立静态复跑 `conformant`，快照同为 `44db55c8…`，确认同一源码状态；执行 19 的 F1～F5 已关闭 | [审查口径](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/development/review-evidence-20.md) · [QA 静态架构复跑](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/qa/evidence-23/qa-archcheck-23.md) |
| 独立 QA 同版验收 | qa 执行 23；同一候选 `d5f23c5e…`，独立源码摘要与回执 `source_before/source_after` 一致，浏览器运行后复测不变 | 结论 **Go with known issues**：AC-1～AC-10 产品行为与验收资产在本候选成立；上轮 QA-1（P2）与 QA-2～QA-5（P3）全部 Closed 并经同版复跑；仅保留 1 项 P3 证据标注问题（R1，不影响功能结论）。真实 MiniMax 复刻/试听/删除仍 Blocked/Not Run | [QA 报告](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/qa/qa-report-23.md) |
| QA 受控克隆组（race） | 同候选，受控回环测试上游 | 23 个测试函数全部 PASS（74.5s），含子测共 36 项；覆盖创建→试听→同音色合成→删除、样音/文本/显示名边界、授权与隔离、试听失败三支、未知与只读核对、删除三态、清理退避、受理竞态与重启 | [克隆组日志](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/qa/evidence-23/qa-clone-group-23.log) |
| QA 前端组件 | `vitest run web/tests/speech-clone.test.tsx web/tests/speech-audio.test.ts` | 2 文件 / 9 用例 PASS；相邻视频/传输 2 文件 / 22 用例 PASS | [克隆前端](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/qa/evidence-23/qa-web-speech-clone-23.log) · [相邻前端](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/qa/evidence-23/qa-web-adjacent-23.log) |
| QA 真实 Go 服务浏览器 1280 / 390 | 项目浏览器工具，真实 Go 生产 handler + 进程内 SQLite schema 11 + 受控回环上游（显式测试夹具） | 两次均 exit 0，`console-real-go-ui` passed（105.4s / 102.4s）。同一会话连续完成：开启复刻配置→创建 202→真实进度→试听（不重复复刻）→同 `voice_id` 朗读不同文本→系统音色查询失败时用专属音色合成→删除→试听下载失败时显示恢复提示并改用同步合成；390px 记录区滚动断言通过 | [浏览器运行摘要](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/qa/evidence-23/qa-browser-runs-23.txt) |
| 真实 MiniMax 复刻/试听/删除 | `real-speech-clone-private` | **Blocked / Not Run**：缺 `MINIMAX_API_BASE`、`MINIMAX_API_KEY`、`MINIMAX_CLONE_SAMPLE_FILE`；未上传真实个人样音、未向第三方发送样音或付费请求 | [Blocked 记录](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/qa/evidence-23/qa-real-clone-blocked-23.log) |

说明：固定回归、架构审查与独立 QA 均为本 Run 宿主节点回执，不是 GitHub CI；提交、推送、PR 创建与合入由平台执行，PR 创建不代表已合入。受控上游只证明产品协议与状态处理，不冒充真实供应商能力。

### 改动前后

同场景、同视口、同浅色主题的截图（研发交付；改动后由独立 QA 同版旅程复核）：

| 场景 | 改动前 | 改动后 |
| --- | --- | --- |
| 语音页 1280px（专属音色区、创建记录、音色来源） | ![改动前 1280](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/development/evidence/before-speech-page-1280.png?raw=true)（注：该图为候选构建的「复刻关闭态」，非 `8225e731` 基线构建；独立 QA R1 已指出，见限制） | ![改动后 1280](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/development/evidence/after-speech-clone-1280.png?raw=true) |
| 试听不可用恢复入口 1280px | 旧版无专属音色，无此状态 | ![试听不可用 1280](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/development/evidence/after-speech-clone-demo-unavailable-1280.png?raw=true) |
| 试听不可用恢复入口 390px | 旧版无专属音色，无此状态 | ![试听不可用 390](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/development/evidence/after-speech-clone-demo-unavailable-390.png?raw=true) |

独立 QA 另存的同版验收截图：

| 场景 | 截图 |
| --- | --- |
| 创建→试听→合成→删除后的记录 1280px | ![QA 1280](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/qa/evidence-23/qa-speech-clone-1280.png?raw=true) |
| 同上 390px | ![QA 390](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/qa/evidence-23/qa-speech-clone-390.png?raw=true) |
| 试听不可用恢复入口 1280px | ![QA 试听不可用 1280](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/qa/evidence-23/qa-speech-clone-demo-unavailable-1280.png?raw=true) |
| 试听不可用恢复入口 390px | ![QA 试听不可用 390](https://github.com/big91987/model-relay/blob/workflow/eaf5894eafeacd6ad87b72e1f8ddf73f/docs/workflow/runs/eaf5894eafeacd6ad87b72e1f8ddf73f/qa/evidence-23/qa-speech-clone-demo-unavailable-390.png?raw=true) |

- **版本**：候选工作树 `working_tree_sha256=d5f23c5e86fa0c752a9cefac4a87cfb2461d1baba43f8c3625e1a98de29b5bea`（300 文件，HEAD `8225e731f254a95f3c1d8fb085190cead59033c0`），schema 11，Go 1.27.4（darwin/arm64），React 19.3.1，Playwright 1.59.1，Chromium 147.0.7727.15。
- **视口与主题**：1280×900、390×900；控制台浅色主题（`colorScheme=light`）；截图为整页。
- **测试数据**：受控回环测试上游（显式标注 `controlled_http_not_supplier`，非真实供应商）、隔离 SQLite schema 11 与临时目录、随机端口；租户 Team 1280；语音模型 `voice-1280`；样音为内存生成的 10.000 秒 WAV；试听/合成使用受控文本。截图不含样音本体、文件名、厂商 URL、凭据或本机路径。

## 说明与限制

- **真实 MiniMax 复刻/试听/删除：Blocked，未验证。** 本 Run 缺 `MINIMAX_API_BASE`、`MINIMAX_API_KEY`、`MINIMAX_CLONE_SAMPLE_FILE`，未上传真实个人样音、未向第三方发送样音或付费请求；固定回归记录 `REAL_SPEECH_CLONE status=not_run reason=private_config_absent`。因此真实账号是否开通复刻、所选模型是否支持、真实计费口径、`get_voice(voice_type=voice_cloning)` 响应结构、删除「未找到」语义与厂商试听 URL 有效期均未验证；受控夹具结果不冒充真实能力。提供上述私有配置后可单跑 `real-speech-clone-private` 组补证，无需重做本 PR。
- **流式与后台长文本暂不支持专属音色**：本项只启用已验证的即时同步生成路径；流式与后台长文本组合在页面禁用、服务端在触达上游前返回 `voice_mode_unsupported`。这是当前支持边界，不是缺陷；若后续真实账号验证支持，需另立变更。
- **P3 证据标注（R1）**：研发交付的 `before-speech-page-1280.png` 页脚显示 schema 11，实为候选构建的「复刻关闭态」，不是 `8225e731` 基线构建。改动后的页面与操作已由独立 QA 1280/390 旅程与截图复核，不影响产品结论；建议后续文档轮次用真实基线构建重拍或改标注。若接受该 P3，可直接推进合入。
- **R2 观察**：保留期试听音频仍由既有 `julianday` 批量清理，不属本轮清理重试策略范围，架构审查未再报，保持现状。
- **边界采用更严格口径**：样音上限按 20,000,000 字节（10 进制 MB），已由持久用例覆盖 20,000,000 接受 / 20,000,001 拒绝；与厂商计数口径若有差异，按上游错误映射，不自动压缩或裁剪。
- **固定回归/架构/QA 是本 Run 节点回执，不是 GitHub CI**：三者针对同一源码摘要 `d5f23c5e…` 与架构快照 `44db55c8…`；合入前仍需完成正式合并与平台流程。
- **待处理**：请确认是否接受 R1 的 P3 证据标注；确认后由平台完成合入，Issue #182 随合入关闭，原需求 #103 保留供追溯。提交、推送、PR 与 Issue 回写由平台执行。

Closes #182

🤖 Generated with [Claude Code](https://claude.com/claude-code)
