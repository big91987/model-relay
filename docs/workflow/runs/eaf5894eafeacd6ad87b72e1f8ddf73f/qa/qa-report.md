# Issue #182 独立验收报告：授权样音创建专属音色并朗读新文本

> 日期：2026-12-04
> Run：`eaf5894eafeacd6ad87b72e1f8ddf73f`；节点 qa；执行 14
> 仓库/分支：`model-relay` / `workflow/eaf5894eafeacd6ad87b72e1f8ddf73f`
> 候选：HEAD `8225e731f254a95f3c1d8fb085190cead59033c0` + 未提交候选；`working_tree_sha256=aa5820c03def1cb69449b476c326aebc95dc4d8a354a11d0d9e44074875b6a8e`；架构快照 `1fc31395081772556e2a49b56a83317478d084df94cdbf9ab1a21d537d8f64a2`；架构审查候选提交 `0727fd4753e445df86731252b74c23be903db9b6`
> 部署制品与环境：项目浏览器工具的真实 Go 生产 handler + 进程内 SQLite schema 11 + 受控回环测试上游（显式测试夹具，非真实供应商）；固定回归在宿主隔离候选执行
> 验收模式：短轮复验（同版复核 + 关键路径独立补验）
> 结论：**No-Go（本轮）**——产品行为在独立验证中通过；但 AC-3 / R12 明确要求的“试听取回失败”持久用例缺失，且该状态的页面恢复提示与设计不一致，需研发补齐后重跑固定回归与同版 QA。真实 MiniMax 仍 **Blocked/Not Run**。

## 1. 结论摘要

- 同一候选上，固定回归（tests 执行 12）与架构审查（code_review 执行 13）回执均已核对：回归四组退出 0、源未变；架构 `findings=[]`、`regressions=0`、`unresolved=0`，快照与独立复跑的静态检查一致。
- 独立 QA 重跑了克隆组 17 个 Go 用例、前端聚焦用例，并在真实 Go 服务上独立执行 1280 与 390 浏览器旅程：创建→进度→试听→同 `voice_id` 朗读不同文本→删除全链路通过，每次创建恰好 1 次上传、1 次复刻、1 次试听取回、1 次删除。
- 用户补充的“受理提交后才放置样音”竞态线索：独立并发探针（创建进行中同时持续取任务）12/12 记录全部 `ready`，上传 12、复刻 12、临时目录清空，未出现提前 `interrupted`；真正重启且缺样音仍为 `failed/speech_clone_interrupted` 且零上游调用。
- 未发现产品功能缺陷；发现 1 个 P2 验收资产缺口和 4 个 P3 证据/一致性问题（见 §3）。
- 真实供应商复刻/试听/删除、真实费用与账号能力：无私有配置与已授权样音，**Blocked/Not Run**，未向第三方发送样音或付费请求。

## 2. 本轮覆盖

### 2.1 版本与回执一致性（先锁版本）

| 项 | 结果 |
|---|---|
| 当前源码摘要 | `go run ./tests/evidence` 实测 `aa5820c0…`，与固定回归回执 `source_before/source_after` 完全一致 |
| 固定回归 | `make verify-change`（tests 执行 12，回执 `test-results/verification/20261204T053848Z-2703109209`）：`gate_exit=0`、`failed_commands=0`、`source_unchanged=true`、`candidate_unchanged=true`；`verify.log` 1,139,409 字节、sha256 `e49c48c8…` 与回执一致，无截断 |
| 回归分组 | `full-quick`、`go-tests-browser`、`go-tests-realprovider`、`go-relay` 四组均 exit 0；`go-relay` 完整 897s 通过；唯一 `SKIP` 为 `TestConsoleClockRecoveryWorker`（需隔离子进程 env，实际行为由 InProcess/ActualHTTP 用例覆盖） |
| 架构审查 | code_review 执行 13：`exit_code=0`、`regressions=0`、`static_regressions=0`、`baseline_findings=0`、`advisories=0`、`unresolved=0`、`model_called=true`、`architecture_model_status=no_findings`、`source_unchanged=true`；`harness-output/review.json`、`harness-output/architecture/architecture-disposition.json` 与 `latest-report.json` 一致，`findings=[]`；上一轮异步入口归属发现已在本候选关闭 |
| 独立架构静态复跑 | `python3 -I .harness/archcheck/inspect_project.py` → `conformant`，快照 `1fc31395…`（与 disposition 候选快照一致） |
| 真实私有组 | `real-speech-clone-private` 已登记；独立执行 `TestRealProviderSpeechClonePrivateReference` → 缺 `MINIMAX_API_BASE, MINIMAX_API_KEY, MINIMAX_CLONE_SAMPLE_FILE`，`Blocked`，未发起请求 |

### 2.2 核心用户旅程（独立执行）

| Journey | Actor / 范围 | 连续步骤 | 结果 | 证据 |
|---|---|---|---|---|
| J1 管理端开启复刻并配置单价 | 平台管理员 | 读取模型复刻配置 → 开启并勾选候选 → 保存；语音模型行出现“音色复刻配置” | Pass（API-E2E + 编辑器接线探针；浏览器未点开该对话框，见 QA-5） | 浏览器旅程配置段、`qa-admin-editor.log`、`TestSpeechClone…` |
| J2 创建→试听→新文本朗读→删除 | 租户创建者 | 语音页展开创建 → 选 10s WAV/填写试听文本/勾选授权 → 202 accepted → 轮询到 ready → 试听 → 切“我的专属音色”朗读另一段文本 → 删除 | Pass（UI-E2E 1280/390，同一会话连续完成；后端计数 1/1/1/1） | `qa-browser-runs.txt`、`qa-speech-clone-1280.png`、`qa-speech-clone-390.png`、`qa-clone-group.log` |
| J3 失败与恢复 | 创建者 | 未知创建不自动重发；只读核对三值；明确失败用新操作标识重试；删除失败/未知；重启中断 | Pass（产品行为）；试听下载失败仅 QA 探针覆盖 | 克隆组用例、`qa-interleave-probe.log`、`qa-demo-failure-probe.log`、`qa-demo-text.log` |
| J4 隔离与私有内容 | 他租户/同租户其他用户/财务/平台管理员 | 读取、使用、删除他人样音/音色；跨租户请求 | Pass（统一 404/403、厂商命中 0；显示名不进共享账本；投影不含 BLOB/哈希/URL） | `TestSpeechCloneAuthorizationAndIsolation`、`TestSpeechClonePrivateVoiceRefusedOnBackgroundEntry`、静态复核 |
| J5 受理与后台取任务交叠 | 创建者 + worker | 受理进行中持续轮询取任务；样音就绪后上传/复刻各一次；结束后暂存清理；真正重启缺样音 | Pass（12/12 ready，12 upload/12 clone，temp=0；重启缺样音 failed/interrupted、零上游） | `qa-interleave-probe.log`、`qa-clone-group.log` |
| J6 仅系统音色失败时的专属音色 | 创建者 | 上游系统音色查询被拒 → 专属音色目录仍加载 → 同步合成成功 | Pass（组件级独立探针；后端两条加载链互不阻塞） | `qa-system-voice-failure.log` |

### 2.3 AC 逐条结论

| AC | 结果 | 证据与说明 |
|---|---|---|
| AC-1 能力登记、正式入口与授权边界 | **Pass** | 管理 API 读写复刻开关/候选/单价与目录 `speech_clone_enabled` 在 Go/浏览器用例中实际执行；未授权、停用 Key、finance、他创建者均在触达上游前拒绝且计数 0；编辑器 UI 接线由独立探针验证（`qa-admin-editor.log`）。残留 P3：浏览器未走模型页对话框（QA-5） |
| AC-2 样音上传校验与授权声明 | **Pass** | 克隆组覆盖缺授权/缺文件/非音频/9.999s/300.001s/空文件/删除临时样音/0600；独立探针补齐服务端**恰好 20,000,000 字节接受、20,000,001 字节 413**（`qa-sample-byte-boundary.log`）；前端镜像边界 7 用例通过；1280/390 旅程使用内存 WAV |
| AC-3 创建、进度、试听与失败恢复 | **Fail（验收资产）** | 产品行为经独立探针通过：试听 HTTP 失败与非 MP3 均落 `ready + demo_state=unavailable`、试听端点 409、同音色可继续合成且不重复复刻（`qa-demo-failure-probe.log`）；空/超 10000 码位试听文本与空显示名均本地拒绝且厂商命中 0（`qa-demo-text.log`）。但 R12/AC-3 要求的“试听取回失败”与试听文本/显示名边界**无持久用例**，业务失败仅由 401 代表；页面该状态仅显示禁用的“试听不可用”，未呈现“音色已创建、试听暂不可用 + 改用合成”的明确恢复提示。见 QA-1 |
| AC-4 使用专属音色朗读不同文本 | **Pass** | 创建与合成两条独立请求/上游调用；后台长文本遇到本人音色 409、他人音色 404 且零上游；流式组合受理前拒绝；系统音色查询失败时专属音色仍可选并同步合成（独立探针）。残留 P3：该独立性无持久用例（QA-3） |
| AC-5 隔离、隐私与私有内容 | **Pass（附 P3）** | 跨创建者/跨角色/跨租户矩阵与厂商命中 0；详情/列表/voices 只按 `tenant_id + created_by`；投影不含样音 BLOB、哈希、密文或厂商 URL；证据与截图扫描无本机路径/凭据/样音/URL。P3：`provider_message` 保存并随详情返回厂商 `status_msg` 自由文本，与设计 §7.2“只保存固定分类”不一致（QA-4） |
| AC-6 删除、清理与可观察结果 | **Pass** | 删除成功/失败/未知、未知禁止合成、新操作标识重试、`voice_id` 不复用、历史请求/费用保留；样音文件清理 `file_id` 为整数、`purpose=voice_clone`、失败可见并按退避重试；本地临时样音全路径删除；浏览器删除旅程通过 |
| AC-7 费用、依据与日志一致性 | **Pass** | 试听字符费与可选每音色单价分条例目、来源可辨；无回执保持 pending/未知不写 0；创建 `speech_clone_create` 与合成 `speech_synthesis` 各一条、请求标识不同；显示名不出现在共享账本 |
| AC-8 受控与真实证据分离 | **Pass（真实 Blocked）** | 受控夹具显式标注测试上游；真实私有组独立执行记 Blocked 及缺失变量；未发送样音/付费请求；真实样音/文件名/URL 未进入公开产物。受控夹具对“试听取回失败”的覆盖缺口见 QA-1 |
| AC-9 固定回归、架构审查、独立 QA 与阶段记录 | **Fail（验收资产）** | 固定回归与架构审查同版通过并核对；本报告与本轮独立目录、证据在案。但“每个本期变更行为映射到持久测试”对试听失败路径不成立（QA-1），故本轮不能据此放行 |
| AC-10 相邻能力与数据安全不回归 | **Pass** | 宿主完整 `internal/relay`（含升级/备份/恢复/账本/schema）与浏览器/真实服务组通过；独立运行 `cmd/model-relay` 部署契约与 CLI 生命周期用例通过（`TestCLIInstallationCommands` 因沙箱禁止回环监听，`bind: operation not permitted`，非产品失败，见 §5） |

## 3. 缺陷与验收资产缺口

| ID | 等级 | 问题（用户/验收影响） | 复现/证据 | 定位信息 | 建议 |
|---|---|---|---|---|---|
| QA-1 | P2 | AC-3/R12 要求的“试听取回失败”没有持久用例；当前由 QA 临时探针证明行为正确。若该分支回归，固定门禁不会发现。成功创建但试听不可用时，记录行只显示禁用的“试听不可用”，未呈现 AC 要求的“音色已创建、试听暂不可用”及改用合成的明确恢复入口 | QA 探针：`qa-demo-failure-probe.log`；持久套件 `grep demo_state` 仅覆盖 ready/核对路径 | `internal/relay/speech_clone_test.go`；`web/src/features/speech-clone.tsx`（按钮禁用/提示） | 在受控夹具加 HTTP 失败、非 MP3、超上限的持久用例，并断言不重复复刻、可继续合成、投影/日志无厂商 URL；页面补充该状态文案与“用此音色同步朗读”入口 |
| QA-2 | P3 | 服务端 20,000,000/20,000,001 字节边界、空/超限试听文本、空显示名无持久用例（前端镜像部分覆盖） | 独立探针通过：`qa-sample-byte-boundary.log`、`qa-demo-text.log` | `internal/relay/speech_clone_test.go` | 将精确边界与文本/显示名边界加入校验用例 |
| QA-3 | P3 | “系统音色查询失败时专属音色仍可用并合成”无持久/浏览器用例 | 独立组件探针通过：`qa-system-voice-failure.log` | `web/tests/`、`tests/browser/console.mjs` | 加组件或用例断言独立加载与 `stream=false` 提交 |
| QA-4 | P3 | 创建/删除诊断把厂商 `base_resp.status_msg` 自由文本存入并经详情投影返回，设计 §7.2 要求只保存产品码与固定分类 | 源码：`internal/relay/speech_clone_provider.go`（`cloneRejected`/`cloneBusinessVerdict`）、`speech_clone_store.go`（`provider_message`） | 同上 | 映射为固定分类，或明确接受并更新设计/隐私说明；UI 已只显示固定纠正文案 |
| QA-5 | P3 | 模型页“音色复刻配置”对话框无浏览器 E2E；当前由管理 API E2E + 编辑器接线探针覆盖 | `qa-admin-editor.log`；`console.mjs` 仅直接 PUT 配置 | `tests/browser/console.mjs`、`web/src/features/models.tsx` | 在模型托管旅程点开对话框保存一次；或记录为接受的覆盖边界 |

## 4. 证据索引（本目录）

- `qa-report.md`（本文件）
- `evidence/qa-clone-group.log`：独立 `go test -race ./internal/relay -run TestSpeechClone`（17 个用例通过）
- `evidence/qa-interleave-probe.log`：受理与后台取任务并发探针（12/12 ready、12 上传、12 复刻、temp=0）
- `evidence/qa-sample-byte-boundary.log`：服务端 20,000,000/20,000,001 字节边界
- `evidence/qa-demo-failure-probe.log`：试听 HTTP 失败/非 MP3 → ready+unavailable、可继续合成、不重复复刻
- `evidence/qa-demo-text.log`：空/超 10000 码位试听文本与空显示名本地拒绝、厂商命中 0
- `evidence/qa-system-voice-failure.log`：系统音色失败时专属音色加载并同步合成
- `evidence/qa-admin-editor.log`：管理端复刻配置读写接线（含 0 与空值区分、非语音模型拒绝）
- `evidence/qa-web-speech-clone.log`：前端 `speech-clone`/`speech-audio` 7 用例
- `evidence/qa-real-clone-blocked.log`、`evidence/qa-real-speech-clone-blocked.md`：真实私有组 Blocked 记录
- `evidence/qa-browser-runs.txt`：本会话 1280/390 真实 Go 服务浏览器运行摘要
- `evidence/qa-speech-clone-1280.png`、`evidence/qa-speech-clone-390.png`：本会话独立截图（clone 记录、费用、voice_id；390px 滚动区）
- `evidence/qa-cmd-deployment.log`：`cmd/model-relay` 部署契约通过；一条 CLI 用例受沙箱回环限制
- `evidence/qa-archcheck.log`：独立静态架构检查 `conformant` + 快照
- 复用的同版回执：`test-results/verification/20261204T053848Z-2703109209/{state.json,verify.log}`；`harness-output/review.json`、`harness-output/architecture/architecture-disposition.json`、`harness-output/architecture/latest-report.json`
- 临时探针源码（不随交付发布，保存在 Git 忽略目录）：`test-results/qa-20261204/probe/`（通过 `go test -overlay` 注入，未修改源码树）
- 研发前后截图：`../development/evidence/before-speech-page-1280.png`、`../development/evidence/after-speech-clone-1280.png`（与基线/候选、同场景、同视口、同主题一致；基线无专属音色区，候选有真实受控记录与音色来源选择）

## 5. 未执行与环境限制

- **真实 MiniMax 复刻/试听/删除、真实账号能力、真实计费口径：Blocked/Not Run**。缺少 `REALPROVIDER_SPEECH_CLONE_ENV_FILE` 指向的 `MINIMAX_API_KEY`、`MINIMAX_API_BASE`、`MINIMAX_CLONE_SAMPLE_FILE`；未上传真实个人样音、未发起付费请求。受控结果不冒充真实能力。
- 本机沙箱禁止回环监听：`TestCLIInstallationCommands` 报 `listen tcp 127.0.0.1:0: bind: operation not permitted`；其余 `cmd/model-relay` 部署/生命周期用例通过。固定回归以宿主回执（执行 12）为准。
- 固定回归未由 QA 重跑，按原执行号（tests 执行 12）复用；已用源码摘要、日志 sha 与 `source_unchanged` 证实对应同一候选。
- 流式/后台长文本与专属音色的组合按本期设计在受理前禁用，未作为支持能力验证。
- `get_voice(voice_type=voice_cloning)` 的真实响应结构、删除“未找到”业务码、厂商试听 URL 实际有效期仍未验证（随真实组 Blocked）。

## 6. 阶段边界

- 当前版本正确性：创建/试听/同步朗读/删除/隔离/费用/清理在受控上游与真实 Go 服务上成立；受理竞态与重启恢复成立。
- 下一轮闭环：补齐 QA-1 的持久用例与页面恢复提示；按需处理 QA-2～QA-5；随后重跑固定 `make verify-change`、架构审查与同版独立 QA。
- 未来能力：真实 MiniMax 私有组、流式/长文本专属音色（若厂商验证支持）、多段样音等不在本期。

## 7. 环境恢复

- 所有临时探针、缓存、隔离安装与日志均在 `test-results/qa-20261204/`（Git 忽略）内；探针通过 `go test -overlay` 注入，未写入源码树。
- 交接前复测源码摘要仍为 `aa5820c0…`；根目录无 `browser` 临时二进制；`git status` 仅含正式代码/测试/文档与流程文档，无新增数据文件。
- 浏览器与 Go 用例均使用隔离临时目录、内存样音、随机端口/进程内 handler；未读写用户既有数据或配置。

## 8. 质量趋势

- 关闭：架构审查两轮发现（生命周期归属、异步入口重复判定）在本候选均已关闭；用户补充的受理/取任务竞态经红/绿修正并由 QA 独立并发探针复核。
- 新增：0 个产品缺陷；1 个 P2 验收资产缺口（试听失败持久覆盖与页面恢复提示）、4 个 P3 覆盖/一致性问题。
- 复发：无已知缺陷复发；固定门禁未发现相邻能力回归。
- 剩余风险：真实供应商能力与计费仍未知；`provider_message` 自由文本的口径需明确；模型页配置对话框缺少端到端覆盖。

## 9. Go / No-Go

**No-Go（本轮，交回研发）**：产品行为经独立验证通过，但 AC-3 / R12 明确要求的“试听取回失败”持久用例与页面恢复提示缺失，违反 AC-9“每个本期变更行为映射到持久测试”的门禁要求。建议研发补齐 QA-1（并顺带处理 QA-2～QA-4）后，重跑固定回归与架构审查，再交同版独立 QA 复核。真实 MiniMax 仍按 Blocked 记录，不因受控结果升级为已验证。
