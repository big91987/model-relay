# 独立验收报告（执行 34）：视频页接入 Seedance 2.0（Issue #159）

- 日期：2026-12-03；节点 qa 执行 34；Run `fdd30791c39d28cd78a9468ce0ce495b`
- 验收模式：**短轮复验**（上一轮全量验收为 qa 执行 25，见同目录 `report.md`；本轮候选相对上一轮已验行为只改了视频配置写入的代码归属与其契约测试/文档，跨层行为不变），并对核心视频旅程做独立全量浏览器复跑；AC-8 真实证据按使用者口径单独核对归属。
- 需求/设计：同目录 `../requirements.md`（AC-1～AC-10）、`../design.md`
- 固定回归：tests 执行 32，`test-results/verification/20261203T044601Z-1487083989`
- 架构审查：code_review 执行 33，candidate `2820fddd617f4bdcbbddc5a5842e00dc93831ce7`
- 结论：**受控范围 AC-1～AC-7、AC-9、AC-10 通过，无新增缺陷**；AC-8.1 的真实回执存在且 QA 已核实其归属为前候选 `f869c0da`，供应商交互路径与本候选逐字节相同，但**本候选未同版真实复验**（私有引用已由使用者归档，本轮未发起任何付费请求）。是否补发同版真实请求由使用者决定。建议交人工确认。

## 1. 被验版本（先锁版本）

| 项 | 值 |
| --- | --- |
| 仓库/分支 | model-relay，`workflow/fdd30791c39d28cd78a9468ce0ce495b` |
| 基线/HEAD | `e2993eaf02d033fa2aab982c3f6abfb5f1efc558`（main） |
| 候选工作树 | 276 文件，`working_tree_sha256=9db010d201f83e1b39b0b38ebf25d8e5717df44394e5985bff16b2b43c037c0d`（QA 用 `go run ./tests/evidence` 复算，与固定回归 source_before/after 相同） |
| 候选 tree | `f815292d8189f2ff47afc68289e144fb3f1a803b`（临时索引 `git add -A && git write-tree` 复算，与架构审查候选 `2820fddd` 的 tree 相同） |
| 架构审查同版 | code_review 执行 33：base `e2993ea`、candidate `2820fddd`、`source_unchanged=true` |
| 依赖 | go1.27.4 darwin/arm64、node v26.13.0、npm 11.20.0、playwright 1.59.1、Chromium 147.0.7727.15、react 19.3.1、vite 7.3.8（固定回执记录） |
| 数据/账号 | 项目浏览器工具的控制台旅程（隔离临时目录、临时库、随机回环端口、显式标注受控上游）；独立 Go 检查使用临时目录；未读写用户配置与真实供应商 |

## 2. 门禁回执核对

| 门禁 | 回执 | 结果 | 核对 |
| --- | --- | --- | --- |
| 自动化回归（正式入口） | tests 执行 32 | 通过 | 4 组全部 exit 0（full-quick 338s、go-tests-browser 20s、go-tests-realprovider 4s、go-relay 670s）；`GATE_END exit=0 failed_commands=0`、`CLEAN_END source_unchanged=true`、`candidate_unchanged=true`；`--- PASS` 728 / `--- FAIL` 0 / 1 个显式 SKIP（`TestConsoleClockRecoveryWorker` 自述仅用于隔离子进程）；post 组 `real-seedance-private`、`real-speech-private` 均 `not_run/private_config_absent`（未产生真实付费任务） |
| 架构审查 | code_review 执行 33 | 通过 | incremental；changed_paths 21；regressions/findings/advisories/unresolved/baseline_findings 均 0；`architecture_model_status=no_findings`；`model_called=true`、batches 1/1；archcheck exit 0；上一轮（执行 30）唯一 `saas_responsibilities` finding 已由执行 31 收敛为 `videoModelWriteGate` 单一操作，本轮无基线 finding 需处置 |
| 静态架构检查（QA 独立） | `python3 -I .harness/archcheck/inspect_project.py` | conformant | snapshot `8a5fda4f…` |
| 真实供应商核验 | 执行 29 post 组（前候选） | 通过但**非本版** | 见 §5；本版 post 组 `not_run`，未重发 |

回执摘录：`evidence/qa34-fixed-regression-excerpt.log`。

## 3. 本轮独立实测（QA 自证）

| 检查 | 结果 | 证据 |
| --- | --- | --- |
| 项目浏览器工具 scope=default（1280/1440/390 三视口，真实 Go 服务、schema 9、受控上游） | 三视口 `console-real-go-ui result=passed`，exit 0；含 Seedance 文生/首帧、参数域、防重、图片边界、失败/expired、刷新查回，以及既有 MiniMax 旅程与语音旅程 | `evidence/qa34-browser-controlled-default.log`；截图 `evidence/qa34-video-form-seedance-{1280,390,1440}.png`、`qa34-video-tasks-seedance-{1280,390}.png`、`qa34-video-minimax-1280.png` |
| 视频域关键契约用例（6 个，本候选源码） | PASS | `evidence/qa34-independent-checks.log` §3 |
| `cmd/model-relay` 契约（除需监听的一个） | 5 个 PASS | 同上 §3 |
| `tests/realprovider` 的 D-1 修复回归与私有引用/登录 Origin 契约 | 3 个 PASS | 同上 §5.1 |
| 错误码词典 | 129 codes | 同上 §3 |
| 候选/回执/架构审查同版 | 摘要与 tree 一致 | 同上 §1、§2 |
| 真实方舟 | 本轮未发起；原回执归属已复算 | `evidence/qa34-real-evidence-attribution.md` |

沙箱限制：本会话 Bash 禁止 loopback 监听（实测 `bind: operation not permitted`），因此监听型 Go 用例由宿主固定回归执行，浏览器旅程由项目浏览器工具在隔离服务中执行；不属于产品缺陷。`make verify-change` 未由 QA 重复启动，按分工复用执行 32 的回执。

## 4. 验收矩阵（按 AC）

结果标记：**实测** = 本轮 QA 亲自运行；**复核** = 同版回执/持久用例/代码核对；**未验** = 未执行。

| AC | 结果 | 证据 |
| --- | --- | --- |
| AC-1.1 厂商声明与旧配置兼容 | Pass | QA 实测 `TestVideoProviderMigrationFromSchemaEight`（真实 schema 8→9，旧上游/旧任务默认 MiniMax）；固定回执迁移链与 CLI 契约（复核） |
| AC-1.2 厂商选择与按厂商参数 | Pass | QA 三视口实测：厂商=`Seedance（方舟）`、模型按厂商过滤、`4k` 存在且 `768P` 不在、`adaptive`、300–6000px 文案；截图 `qa34-video-form-seedance-*`；页面说明切换会清空厂商专属参数（实现见 `web/src/features/videos.tsx`） |
| AC-1.3 不可用模型不显示 | Pass | 受控旅程只显示已授权模型；固定回执 `TestVideoFreshInstallAndKindGates` 与组件空态（复核）；未注入演示任务 |
| AC-1.4 混配候选拒绝 | Pass | 固定回执 `TestVideoProviderConfigurationAndFeasibility`（混配/Seedance 错模型/第二个候选禁用仍拒绝）；QA 实测 `TestVideoProviderRuleOwner`、`TestVideoRouteGateOwnership`；代码差异仅归属迁移，行为不变 |
| AC-2.1 Seedance 文生提交 | Pass | QA 旅程断言方舟路径、模型精确 `doubao-seedance-2-0-260128`、仅 text 项；固定回执 Go 旅程（复核） |
| AC-2.2 回执、进度、预览、下载 | Pass | QA 实测：厂商任务 ID 落库、创建计数 +1、详情显示厂商/实际模型、轮询至成功、下载字节 sha256 与入库产物一致；截图任务列表 `4321 token` |
| AC-2.3 操作标识与拒绝证据 | Pass | QA 旅程幂等重放同一任务；固定回执 Go 用例断言操作标识/任务 ID/厂商任务 ID（复核） |
| AC-3.1 首帧图片厂商化校验 | Pass | QA 实测 280px 图片被本地拒绝且 `seedance_creates` 不增；固定回执 `TestVideoSeedanceImageBoundsAndProviderScopedUpload`（5800px 对 Seedance 合法、对 MiniMax 拒绝） |
| AC-3.2 首帧旅程与隐私 | Pass | QA 实测 `role=first_frame` + data URL、成功后详情显示「首帧图生视频」；代码无提示词/图片/链接日志（复核） |
| AC-3.3 文生/首帧可区分、MiniMax 保留 | Pass | QA 实测：同页 Seedance 与 MiniMax 任务并存，输入类型列与详情可区分；MiniMax 文生/首帧旅程在本次三视口运行中通过 |
| AC-4.1 重复提交至多一个厂商任务 | Pass | QA 旅程：同操作重放后创建计数不增；Go 用例（复核） |
| AC-4.2 结果未知与安全读回 | Pass | 固定回执 `TestVideoSeedanceCreateUnknownAndProviderInputContract`（缺 id→create_unknown）与组件「结果未知」；QA 实测刷新后 Seedance 任务查回 |
| AC-4.3 重启恢复与厂商绑定 | Pass | 固定回执 `TestVideoRestartConservation`、`TestVideoTaskProviderBindingSurvivesUpstreamEdit`（复核）；浏览器旅程未在旅程内重启服务（O-2） |
| AC-5.1 状态映射与 expired | Pass | QA 实测 `TestVideoSeedanceExpiredAndFailureMapping`（queued/running/succeeded/failed/cancelled/expired；expired→failed+`provider_task_expired` 并停轮询）；旅程详情显示「供应商任务已超时」与原始 `expired` |
| AC-5.2 状态/时间展示与推进 | Pass | QA 实测列表 排队中→成功、刷新后仍推进（截图）；详情渲染最近状态变更（代码核对 `videos.tsx:313`），旅程核对厂商原始状态 |
| AC-5.3 失败原因与纠正方向 | Pass | QA 实测旅程中文原因「供应商判定内容敏感」「供应商模型不可用」「供应商任务已超时」；固定回执 5xx 轮询保持最后状态（复核） |
| AC-6.1 租户隔离与授权 | Pass | 固定回执 `TestVideoTenantIsolation`（跨租户列表/详情/产物 404、字节不泄漏、未授权提交、跨租户首帧图片拒绝，实测于上一轮，本轮同版复核） |
| AC-6.2 费用未知与用量单位 | Pass | QA 实测：Seedance 行 `4321 token`、MiniMax 行 `6 秒`、费用均为「未知」；不跨单位换算 |
| AC-6.3 不产生 token 计费条目 | Pass | 固定回执 `TestVideoTextJourneyIdempotencyArtifactAndFees`（复核）；本轮未改计量/账单路径 |
| AC-7.1 参数域互不串用 | Pass | QA 实测旅程两厂商选项互斥（Seedance 无 `768P`/自由比例，MiniMax 无 `adaptive`/`4k` 发送）；Go 契约用例（实测） |
| AC-7.2 提示词边界 | Pass | QA 实测页面「0/12000 字符（传输上限）」与官方建议长度提示；固定回执 7001 接受 / 12001 拒绝、MiniMax 7000 不变（复核） |
| AC-7.3 相邻能力保护 | Pass | 固定回执能力错配用例与语音回归（复核）；QA 三视口旅程覆盖 Playground 仅 chat、语音页正常 |
| AC-8.1 真实方舟文生/首帧 | **部分：原回执通过（归属前候选），本版未同版实测** | 执行 29 post 组 ran/exit 0，文生与首帧各一次 succeeded、模型固定、108900 token、产物字节可核对；QA 复算该回执属于 `f869c0da`（275 文件 sha256 `0c340086…`）。本候选供应商路径与 `f869c0da` 零差异，但视频模型写入路径有归属调整；按使用者口径每模式仅一次真实付费请求，本版不重发。见 §5、§10 |
| AC-8.2 未验原因与补齐入口 | Pass | 执行 32 `real-seedance-private=not_run/private_config_absent`；未伪造真实结论；缺引用时 Skip + Blocked 报告逻辑保留（QA 实测 `TestArkVideoPrivateReferenceFile`） |
| AC-8.3 前后截图与分开记录 | Pass | 研发 before/after 截图与 AC 场景相符（仅 MiniMax 7000/256–5760/W:H → Seedance 12000/300–6000/adaptive，无凭据/完整提示词/图片原文）；QA 本轮另存三视口独立截图；本报告分开陈述受控与真实 |
| AC-9.1 schema 8→9 迁移 | Pass | QA 实测 8→9；固定回执 1/2/3/4/5/6→9 迁移链、失败保留源数据、新装 9（复核）；QA 实测 `TestCLIServeRejectsLegacySchema` |
| AC-9.2 重启守恒 | Pass | 固定回执 `TestVideoRestartConservation` 与 provider 绑定（复核）；语音/字符账本/模型标识回归在固定回执通过 |
| AC-9.3 固定入口与用例落组 | Pass（附 O-1） | `make verify-change` exit 0；新用例在既有分组；`console.mjs` 既有断言保留；`tests/errorcodes` 129 码；`cmd/model-relay` 包测试不由选组执行（O-1，QA 已独立补跑） |
| AC-10.1 受控浏览器完整旅程 | Pass | QA 三视口实测：提交→轮询→成功→预览→下载，断言固定模型与创建次数 |
| AC-10.2 旅程覆盖面 | Pass | QA 实测厂商切换/参数、非法图片、防重、刷新、内容拒绝/模型无权限/expired、费用未知；服务重启由 Go 用例等价覆盖（O-2） |
| AC-10.3 桌面与 390px | Pass | QA 三视口 exit 0、390 无横向溢出、既有 MiniMax 两条旅程与语音旅程保留 |

## 5. AC-8 真实证据层级（使用者要求逐版核对）

- 原层回执：`test-results/verification/20261203T041055Z-2234906492/real-seedance.md`，SHA256 `a4a01ec1…5aedb`；留存副本 `development/evidence/real-seedance-29.md` 同哈希。
- 归属复算：执行 29 源码摘要 `0c340086…`（275 文件）；QA 对 `f869c0da` 树独立复算得到同一摘要，确认回执属于该候选。
- 本候选：`9db010d2…`（276 文件），相对 `f869c0da` 的代码差异只有配置写入的代码归属（`configuration.go` → 新增 `video_configuration.go`）与其契约测试/错误码登记；`video_provider.go`、`video_worker.go`、`video_api.go`、`video_store.go`、`video_schema.go`、`video_policy.go` 零差异。
- 因此：**创建、轮询、产物、用量上游契约未变**；配置写入行为经受控用例与全量回归通过，但真实核验脚本的初始化会经过该路径，严格意义上本候选没有同版真实回执。按使用者口径不标为同版真实通过。
- 使用者已明确 AC-8.1 每模式仅一次真实付费请求；执行 29 已各完成一次，本轮**不补发、不重复计费**。原报告字节保持不变（SHA256 `a4a01ec1…5aedb`，QA 本轮再次复算一致）。真实回执的证据边界与同版门禁的逐路径核对见 §10；`test-results/private` 为空。

## 6. 缺陷与观察

本轮无新增缺陷；上一轮 D-1（真实方舟入口构建路径）已修复并由 QA 独立验证（`TestRealProviderBinaryBuildResolvesModuleRoot` PASS）。

| 编号 | 等级 | 内容 | 状态 |
| --- | --- | --- | --- |
| O-1 | P3（测试选择） | `cmd/**` 改动只把 `full-quick` 拉入，但 `verify-quick-gates` 不执行 `cmd/model-relay` 包测试；本候选的 `cmd` 版本断言由 `TestDeploymentContractAndIdempotentUpgradeCLI` 覆盖，QA 已独立补跑（`TestCLIInstallationCommands` 因沙箱禁止监听未执行） | 保留，不阻塞 |
| O-2 | P3（证据层级） | 浏览器旅程覆盖刷新查回，但不在旅程内重启服务；重启不变量由 Go 用例覆盖 | 保留 |
| O-3 | P3（测试深度） | Seedance 未知原始状态无独立夹具，共享注解路径由 5xx 轮询用例覆盖 | 保留 |
| O-6 | — | 已修复：`tests/change-rules.json` 已有 `real-seedance-private` post 组（执行 26 接入），本轮按缺引用 `not_run` | 关闭 |
| O-7 | P3（测试深度） | 视频模型编辑（`PUT /admin/api/models/{alias}`）与创建共用 `routeModels` 和同一 `videoModelWriteGate` 调用，但未找到单独的视频编辑持久用例；真实核验也未走编辑路径 | 保留，不阻塞 |

## 7. 未验与边界

- 本版真实方舟重跑未执行：使用者已明确每模式仅一次真实付费请求，执行 29 已各完成一次，不补发；证据边界见 §10。
- `TestCLIInstallationCommands` 需要本地端口监听，本会话无法执行；其契约由 `TestDeploymentContractAndIdempotentUpgradeCLI` 与 `tests/browser` 迁移用例覆盖，且不在固定选组内（O-1）。
- 既有 MiniMax 真实供应商（非本项）未重验；本项只要求 Seedance 真实核验。
- 环境：浏览器旅程与 Go 检查均使用隔离临时目录/随机端口；未修改产品源码、配置或数据；QA 仅新增 `qa/` 报告与证据。

## 8. 质量趋势

- 相对上一轮（qa 执行 25）：D-1 关闭、O-6 关闭；架构 finding 清零；固定回归同版 0 失败；无新增缺陷。
- 覆盖：视频域新增用例（写入归属、8→9 迁移、Seedance 全旅程）均在本轮同版回归或 QA 实测中执行；相邻能力（语音、字符账本、模型标识、并发预算）保持通过。
- 趋势：**提高**（缺陷关闭、证据链完整、供应商路径稳定性已用摘要与逐文件差异证明）。

## 9. 结论

**受控范围 Go**：AC-1～AC-7、AC-9、AC-10 在同一候选上通过（固定回归 + 架构审查 + QA 独立三视口旅程与定向用例），无 P0/P1/P2 缺陷。
**AC-8.1**：真实回执真实存在且已核实归属前候选 `f869c0da`；本候选供应商交互路径零差异、配置写入路径变更已受控覆盖。按使用者口径（每模式仅一次真实付费请求）不补发；真实证据按「前候选层证据 + §10 边界陈述」交付，不得表述为同版真实通过。
合并前保持 #159 与原 #90 开放。

## 10. 执行 34 追加：AC-8 真实证据边界与同版门禁逐路径核对

### 10.1 前提

- AC-8.1 明确：每个模式只发起一次真实付费请求。执行 29 已完成文生一次、首帧图生一次；本轮**不补发、不重试、不重复计费**，也不补造任何 ID、进度或金额。
- 原层报告按字节保留：`test-results/verification/20261203T041055Z-2234906492/real-seedance.md`，SHA256 `a4a01ec142a1b6d9b17a757a606aa6cb59919b29416111c5faaa9ab4fbd5aedb`；留存副本 `development/evidence/real-seedance-29.md` 同哈希。QA 本轮再次复算一致，未修改原件；所有补充仅写入本 QA 报告。

### 10.2 真实回执实际记录了什么（不多不少）

| 事实 | 文生视频 | 首帧图生视频 |
| --- | --- | --- |
| 提交 | HTTP 提交成功 | HTTP 提交成功 |
| 本地任务 ID | 仅前缀 `jJcY-9lj…` | 仅前缀 `1a2Ptk_y…` |
| 厂商任务 ID | 仅「已落库：true」（布尔），无原值 | 同左 |
| 厂商/模型 | seedance / `doubao-seedance-2-0-260128` | 同左 |
| 状态 | 终态 succeeded；厂商原始状态 `"succeeded"` | 同左 |
| 产物 | ready；artifact 端点 2,237,111 字节；字节 sha256 已入库核对；预览/下载可用 | ready；1,634,363 字节；同口径 |
| 用量 | 108900 token | 108900 token |
| 耗时 | 3m30s（含服务端轮询） | 4m40s |

**报告未记录**：厂商任务 ID 原值、供应商中间状态序列（如 queued/running）、查询次数或轮询时间线、供应商响应全文/错误码（成功路径没有）、费用金额或账单、带签名下载链接、提示词与图片原文。

### 10.3 成本与进度口径（按实际证据陈述）

- **费用**：原报告没有给出厂商实际金额；产品口径为「未知」（AC-6.2）。QA 不能从该回执核对厂商账单金额，也不以 0、估算或缺省值补齐。
- **进度**：真实回执只有两次终态，没有供应商中间状态序列。受控旅程（本轮三视口）覆盖了排队→处理中→成功、失败、`expired` 与 5xx 保持最后状态，但这是**受控夹具证据**，不能当作该真实账号的中间进度记录。真实的进度结论只能到「两条任务最终 succeeded」。
- **用量**：108900 token 来自产品回执的厂商实报字段；报告未提供厂商账单侧核对。

### 10.4 同版门禁与候选差异（执行 32/33）

- 执行 32 固定回归：4 组 exit 0，`--- PASS` 728 / `--- FAIL` 0，源码摘要 `9db010d2…`（与当前工作树一致）；post 组真实方舟 `not_run/private_config_absent`。
- 执行 33 架构审查：candidate `2820fddd`（tree 与当前工作树一致）、0 findings/0 regressions/0 baseline findings、model 1/1。
- 候选差异（相对真实回执所属 `f869c0da`）：仅 `configuration.go` 的模型写入编排迁到新增 `video_configuration.go`（`videoModelWriteGate`）及其契约测试/错误码登记/文档；`video_provider.go`、`video_worker.go`、`video_api.go`、`video_store.go`、`video_schema.go`、`video_policy.go` 零差异。
- QA 独立复跑：`TestVideoRouteGateOwnership`、`TestVideoProviderRuleOwner`、`TestVideoPolicyHasNoStorageCalls`、`TestVideoProviderMigrationFromSchemaEight`、`TestVideoSeedanceExpiredAndFailureMapping`、`TestVideoSeedanceCreateUnknownAndProviderInputContract` 均 PASS；三视口受控旅程用同一管理 API 创建 `provider=seedance` 上游与固定模型视频模型并完成全旅程。

### 10.5 逐路径证据边界

| 路径 | 本候选同版证据 | 真实回执事实 | 边界与结论 |
| --- | --- | --- | --- |
| 模型/服务配置-创建（真实核验初始化实际走的路径） | 执行 32 `TestVideoProviderConfigurationAndFeasibility` PASS（混配、禁用候选仍按混配拒绝、Seedance 错模型、非法 provider、零候选可保存）；QA 本轮旅程经同一 API 建 Seedance 上游与固定模型，201/200 | 初始化发生在 `f869c0da`；报告未记录初始化细节，仅任务结果证明配置成立 | 差异仅在门禁代码归属；接受/拒绝分支均有同版受控覆盖，不改变真实结果含义 |
| 模型编辑（PUT） | 与创建共用 `routeModels` 和同一 `videoModelWriteGate` 调用；未找到单独的视频编辑持久用例（O-7） | 真实核验未走编辑（只创建） | 该分支不影响真实覆盖；测试深度局限记录为 O-7 |
| 从服务导入 | 执行 32 `TestUpstreamModelImportWritesSelectedKind`（含 kind=video）、`TestUpstreamModelImportRejectsUnsupportedKindWithoutWrites` PASS；浏览器导入旅程为 embeddings（不覆盖 video 导入） | 真实核验未用导入 | 导入视频路径有同版 Go 覆盖；与真实结果无交集 |
| 提交创建 | `video_provider.go` 零差异；QA 旅程断言 `/ark/api/v3/contents/generations/tasks`、模型精确固定、text/首帧 `role=first_frame`、一次创建 | HTTP 提交成功；本地任务 ID 前缀；厂商任务 ID 落库布尔 | 路径未变，真实与受控一致 |
| 轮询 | `video_worker.go` 零差异；受控覆盖 queued/running→succeeded、failed/cancelled/`expired`、5xx 保持最后状态并可重试查询 | 仅两条终态 succeeded，无中间序列 | 真实侧只能声明终态；中间进度属受控证据，两者不得混写 |
| 下载/产物 | `video_store.go` 零差异；QA 旅程下载字节 sha256 与入库产物一致 | artifact 字节数、sha256 已入库核对、预览/下载可用；无签名链接 | 一致；真实报告未保存链接，符合隐私口径 |
| 用量 | 厂商解析零差异；受控 Seedance 4321 token、MiniMax 6 秒 | 两次 108900 token | 用量字段一致；无厂商账单金额可核对 |
| 费用 | 产品恒「未知」，不以 0/估算冒充 | 报告无金额 | 费用未知结论成立；不补造金额 |
| 两次真实结果 | 不重发 | 文生、首帧各一次，均 succeeded | 满足每模式一次；不能表述为同版真实通过 |

### 10.6 判定

- **差异是否实质影响真实覆盖：否。** 唯一差异是视频模型写入代码的归属，供应商交互与任务/产物/用量路径逐字节未变；该门禁的接受与拒绝分支都有同版受控用例或本轮三视口旅程通过。真实核验的关键承诺（账号可用固定模型、两模式各一次终态成功、产物可取回、token 用量、费用未知）仍由原回执支持。
- **仍需保留的表述边界：** 真实证据归属 `f869c0da`，不标为当前候选的同版真实通过；真实侧只有终态、无中间进度序列与厂商金额；受控进度覆盖单独陈述。
- **仍待验的 AC：无新增。** 若未来改动触及六条供应商交互/存储路径、状态映射或产物取回，需重新界定真实覆盖范围。
- **不自动退回研发：** 本轮无缺陷，按使用者口径不补发；交人工确认。
