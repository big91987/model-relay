# Issue #180 独立验收报告：可恢复进度的长文本后台配音

> 日期：2026-12-04
> 仓库/分支/Commit：`big91987/model-relay` / `workflow/475cef9de2e3f7cb28a18d29c92608d3` / 基线 `3e84df2115483f09f2402797c82e3713808e70d7`（候选为未提交工作树）
> 候选冻结：`working_tree_sha256=2e192a9ec54b32954bdd58331fb1fede64d997fca018a5edc1f0a530c12e9349`，287 文件；本轮复算与固定回归回执 `source_before/source_after` 完全一致
> 部署制品与环境：候选源码构建的真实 Go 处理器（项目浏览器工具 in-process production handler）+ 隔离 SQLite（schema 10）+ 受控 HTTP 测试上游（显式 `controlled_http_not_supplier`）；Go 1.27.4、Node 26.13.0、Playwright 1.59.1、Chromium 147
> 验收模式：全量（本功能首次验收，按 AC-1～AC-11 覆盖）
> 结论：**No-Go（1 项 P1 数据一致性缺陷，交回研发修复；无 P0，真实供应商为 Blocked）**

## 1. 结论摘要

后台长文本配音的核心旅程成立：控制台配置能力与上限、提交、离开/刷新后恢复、按原 `task_id` 查询、产品自存音频下载、跨租户拒绝、未知提交不重发、并发幂等、9 小时取回截止与 24 小时保留均有同候选实测证据；固定回归四组退出 0，架构审查同版无发现，真实 MiniMax 因无私用配置正确记为 `not_run/private_config_absent`。

但调用日志/导出与任务详情对同一异步成功请求的“已确认字符”不一致：任务详情与账本计费条目为 7，而 `workspace/requests` 详情、列表和 CSV 导出的 `confirmed_characters` 恒为 0（`web/src/features/records.tsx:72` 会把该列渲染为“7 / 0”）。费用金额本身正确，影响集中在强制 AC-7 的页面/日志/用量/账单一致性，故按 P1 交回研发修复；修复面集中，可在短轮复验中先跑本条原始路径再跑相邻回归。

## 2. 本轮覆盖

- **角色/范围**：平台管理员（配置、跨租户列表/详情）、租户管理员（提交、刷新、下载、日志）、他租户管理员（统一 404）；未指派开发者等更细角色沿用共享账本可见性用例与代码路径，未单独构造。
- **核心旅程（UI-E2E）**：1280 与 390 各一条真实 Go 服务 + 真实页面刷新旅程，同一管理员会话连续完成：模型页开启后台长文本并设上限 100 → 语音页切换后台模式 → 51 个汉字（102 计数字符）超限本地拒绝且输入保留 → 50 个汉字（100/100）边界提交 → 立即结果卡与任务列表均为 `queued` → 整页刷新后任务仍在且未重发 → 受控上游推进成功后列表变 `succeeded` → 详情显示上游任务标识/字符用量/费用来源 → 下载字节与受控产物一致 → 跳转调用日志按同一请求标识核对。390px 另有任务列表 `role=region` 横向滚动区断言。
- **受控 Relay 用例**：独立重跑 `TestSpeechAsync*` 11 项（race）全部通过；另以隔离副本补验三项（见 §4），其中 1 项失败。
- **持久化/重启**：补验“已确认 `task_id` 后真实关闭并重开安装”，任务按原 `remote-task-1` 继续查询并取回，上游提交次数保持 1；既有用例覆盖提交窗口重启→`submit_unknown`。
- **并发/幂等/未知**：两并发同操作收敛一个任务一次提交；不同输入同操作 409 且上游 0 命中；缺 `task_id`/5xx/传输失败落 `submit_unknown`，刷新/重启不重发、费用待确认；成功重放返回同一任务；补验“明确拒绝后以新操作成功重试、失败单 0 计费、成功单 1 计费”。
- **失败矩阵**：查询临时 5xx 保留最后状态并按退避重试；取回失败保留 `fetching` 后成功；成功无 `file_id` 至 9 小时截止转 `unavailable`（`provider_result_missing`）；明确拒绝释放预留。
- **权限/数据**：他租户详情/音频/列表全拒绝且不泄漏存在性；任务列表不含上游任务标识；原文不落库；响应/接口仅含产品字段。
- **工程门禁**：固定 `make verify-change`（执行 10）四组退出 0；架构审查（执行 11）同基线、无发现；前端 19 项语音组件测试独立通过。
- **真实供应商**：未执行（无 `REALPROVIDER_SPEECH_ASYNC_ENV_FILE`），不发起付费请求，不以受控证据替代。

## 3. 验收矩阵

| ID | 基线要求（摘要） | 角色/范围 | 连续用户步骤/检查 | 最终事实 | 证据类型 | 结果 | 证据位置 |
|---|---|---|---|---|---|---|---|
| AC-1 | 能力配置、正式入口与授权边界 | 平台管理员/租户管理员 | 模型页开启并设上限 100；目录/页面只列可用模型；禁用后提交拒绝且上游 0 命中；非语音模型写入 400；revision 冲突 409；未授权/停用/未定价在触达上游前拒绝 | 配置持久、catalog 投影正确、授权先于上游 | UI-E2E + Contract | Pass | `qa-browser-1280.log`/`qa-browser-390.log`；`qa-relay-async-suite.log`（`TestSpeechAsyncSubmissionLimitAndConfiguration`、`TestSpeechAsyncCrossTenantAndSchemaGates`） |
| AC-2 | 输入限制、计数与厂商边界 | 租户管理员 | 页面显示“直接文本 / 100 / 100 计数字符（汉字 2，其他 1）”；51 汉字超限本地拒绝且输入保留、上游 0 命中；50 汉字边界受理；服务端用同一算法复算；50,000/50,001 汉字、emoji、组合字符、零宽字符计数用例；越界参数本地拒绝 | 恰好上限可提交、超 1 拒绝、无截断 | UI-E2E + Contract | Pass | 浏览器截图 `qa-speech-async-1280.png`/`qa-speech-async-390.png`；`qa-relay-async-suite.log`（`TestSpeechAsyncCharacterCountBoundaries`、`SubmissionLimit...`）；前端 19 项含超限保留输入 |
| AC-3 | 任务持久化、离页与重启恢复 | 租户管理员 | 提交后整页刷新仍见同一任务且未重发；真实关闭并重开 store 后已有 `task_id` 任务继续按原上游查询并成功取回，提交次数 1；提交窗口内中断→`submit_unknown`；受理后 `admissions.running=0` | 任务与真实状态可恢复，不重复提交 | UI-E2E + Data/Contract | Pass | `qa-independent-extra-tests.log`（`TestQASpeechAsyncRestartQueuedContinues`）；浏览器 refresh 阶段；`TestSpeechAsyncRestartRecoveryAndPersistence` |
| AC-4 | 幂等、并发与未知提交 | 租户管理员 | 两并发同操作→1 任务 1 请求 1 次上游；不同输入同操作→409、上游 0；缺 `task_id`/5xx/传输失败→`submit_unknown`，刷新/重启仍未知且不重发；成功重放同任务 | 至多一次提交，未知不伪装 | Contract + Data | Pass | `qa-relay-async-suite.log`（`ConcurrentDuplicateSubmits`、`SubmitUnknownNeverResubmits`、`SubmitRejectionAndTransportFailures`、`JourneyPersistsAndDownloads`） |
| AC-5 | 查询、失败与重试 | 租户管理员/维护者 | 排队→合成中→成功；查询 5xx 保留最后状态并退避；取回失败保留 `fetching` 后成功；无文件至 9 小时截止→`unavailable`；明确拒绝→`failed`，随后以新操作成功、失败单 0 计费/成功单 1 计费 | 状态真实、可在链接有效期内取回、无自动重试 | Contract + Data | Pass | `qa-relay-async-suite.log`；`qa-independent-extra-tests.log`（`TestQASpeechAsyncRejectedThenNewOperationSucceeds`） |
| AC-6 | 成功结果、下载与保留 | 租户管理员/他租户管理员 | 成功后试听/下载；下载字节等于产品自存 BLOB、`audio/mpeg`、文件名含别名与 id8、`no-store`；重复读取不触上游；他租户按标识访问任务/音频均 404；注入时钟 24 小时后音频 410 且账本元数据保留；重启后未过期音频可读 | 产品自存音频、跨租户拒绝、保留期边界正确 | UI-E2E + Contract + Data | Pass | 浏览器 download 阶段（字节比对）；`qa-relay-async-suite.log`（`JourneyPersistsAndDownloads`、`CrossTenantAndSchemaGates`）；截图 |
| AC-7 | 费用、依据与日志一致性 | 租户管理员/平台管理员 | 任务详情与调用日志同请求标识；上游用量 7、费用来源 `provider_receipt`、费用金额与费率/用量一致；调用日志详情/列表/导出确认字符与计费条目一致 | 页面/日志/用量/账单一致 | Contract + Data（UI 静态映射） | **Fail（P1）** | `qa-independent-extra-tests.log`：`detail_confirmed=7`、`ledger_confirmed=0`、`list_confirmed=0`；定位 `internal/relay/speech_async_store.go:990`、`web/src/features/records.tsx:72` |
| AC-8 | 租户隔离、隐私与凭据 | 他租户管理员 | 他租户详情/音频/列表 404 或空，不泄漏存在性；列表不返回 `provider_task_id`；原文未落库；响应无上游地址/下载链接/凭据 | 隔离与脱敏成立 | Contract + Static | Pass | `qa-relay-async-suite.log`（`CrossTenantAndSchemaGates`）；代码核对 `speech_async_store.go` 投影字段；切租户迟到响应用例未单独构造（见 §5） |
| AC-9 | 受控与真实证据分离 | 维护者/独立 QA | 受控夹具显式标注，覆盖提交/查询/取回/失败/未知/并发/重启/幂等；真实组无配置 | 受控证据成立；真实能力未知 | Contract + Blocked | 受控 Pass；真实 Blocked | 固定回归日志 `REAL_SPEECH_ASYNC status=not_run reason=private_config_absent`；`fixed-regression-key-lines.log` |
| AC-10 | 固定回归、架构审查、独立 QA 与耗时 | 维护者/独立 QA | `make verify-change` 实际执行；架构审查同候选；独立 QA 按 AC 核对并留证 | 同候选门禁通过；QA 发现 1 项 AC-7 缺陷 | Receipt + Static | Pass（门禁）；验收结论见 AC-7 | `fixed-regression-state.json`、`fixed-regression-key-lines.log`、`code-review-receipt.json`、`candidate-freeze.txt` |
| AC-11 | 相邻行为与数据安全不回归 | 全角色 | 固定回归含 chat/SSE、embeddings、视频、Playground、Keys、租户、预算/限流、日志/导出、用量/账单、即时/流式语音；schema 9→10 升级/备份恢复；浏览器三视口既有旅程 | 相邻语义保持；无回归 | Contract + UI-E2E | Pass | 固定回归 `go-relay` 809.6s 全通过、`full-quick` 411.0s；浏览器 1280/390 独立通过 |

### 3.1 视觉证据核对

- 研发提供同场景同视口前后图：`development/evidence/speech-before-1280.png`（基线 schema 9，无提交方式选择）→ `speech-after-1280.png`（候选 schema 10，新增“提交方式”单选，默认即时朗读）；390 同理。
- 本轮独立重跑在同一候选生成 `qa-speech-form-1280.png`/`qa-speech-form-390.png`；后台模式提交态生成 `qa-speech-async-1280.png`/`qa-speech-async-390.png`，与研发 `speech-async-task-390.png` 的场景、状态（100/100、已受理/排队中、费用/用量未知）一致。390px 模式单选纵向排列、任务表位于可聚焦横向滚动区。

## 4. 独立验证与证据

| 检查 | 命令/入口 | 结果与耗时 |
|---|---|---|
| 候选冻结复算 | `go run ./tests/evidence` | `working_tree_sha256=2e192a9e…`，287 文件，与固定回归回执一致；源码/测试自回执后无新修改 |
| 受控异步套件（race） | `go test -race -count=1 -run TestSpeechAsync ./internal/relay -v` | 11 项通过，29.6s（墙钟 34.3s） |
| 前端语音组件 | `vitest run web/tests/speech-async.test.tsx web/tests/speech.test.tsx` | 19 项通过，3.0s |
| 真实 Go 服务浏览器旅程 1280 | 项目浏览器工具 scope=1280 | 通过，95,103ms |
| 真实 Go 服务浏览器旅程 390 | 项目浏览器工具 scope=390 | 通过，95,615ms |
| 补验：账本确认字符一致性 | 隔离副本 + 项目受控夹具（夹具见归档） | **失败**：详情 7 / 日志详情 0 / 日志列表 0，0.27s |
| 补验：重启后 queued 任务续查 | 同上 | 通过：`state=succeeded`、`provider_task_id=remote-task-1`、submit=1/query=2/retrieve=1，0.26s |
| 补验：明确拒绝后新操作重试 | 同上 | 通过：submit=2、失败单 0 计费、成功单 1 计费，0.27s |

补验夹具按纯文本归档：`qa/evidence/qa_speech_async_extra_test.go.txt`；本轮隔离副本实际路径
`test-results/qa-20261204T005954Z/candidate/`（Git 忽略目录，仅本轮临时验证使用，候选源码未改动）。
固定回归完整回执位于 `test-results/verification/20261204T003657Z-2719500885/`（`state.json`、`verify.log`），
本轮归档其状态文件与关键行。

## 5. 缺陷及进展

| ID | 等级 | 用户能看到的问题 | 复现步骤 | 影响 | 定位信息 | 当前状态 | 回归资产 |
|---|---|---|---|---|---|---|---|
| D-1 | **P1** | 后台配音成功的调用日志里，“字符用量（已确认）”显示“7 / 0”；同请求的任务详情与计费条目为 7。CSV 导出的 `confirmed_characters` 也是 0 | 受控上游回执 `usage_characters=7` 并成功取回音频后：`GET /admin/api/workspace/requests/{id}` 返回 `usage_characters=7, confirmed_characters=0`；列表行同样为 0；任务详情 `confirmed_characters=7` | 违反强制 AC-7“页面/日志/用量/账单一致”；金额与任务详情本身正确，影响对账/导出确认字符列 | `internal/relay/speech_async_store.go:990` 对异步行固定写 0，未像同步路径（`speech_store.go:403-425`）汇总 `charge_entries.characters`；`web/src/features/records.tsx:72` 直接展示该字段 | Open | 建议在 `TestSpeechAsyncJourneyPersistsAndDownloads` 与浏览器 `speech-async-ledger` 阶段增加 `confirmed_characters == usage_characters` 断言；本轮夹具已可复现 |
| D-2 | P3（测试工程） | 无用户可见影响；浏览器旅程汇总行 `coverage` 文案未包含后台配音阶段，固定回归日志难以从摘要看出覆盖 | 查看 `console-real-go-ui` 的 `coverage` 字段 | 仅影响测试可读性/审计 | `tests/browser/console.mjs:2014` 静态字符串；阶段断言实际执行 | Open | 更新摘要文案；同上补 `confirmed_characters` 断言 |

**分级说明**：D-1 按 SOP“数据一致性或强制 AC 错误 → P1”定级；若 Owner 认为该列可延后，需要明确接受风险并调整 AC-7 口径。D-2 不阻塞。

## 6. 未执行与环境限制

- **真实 MiniMax 异步调用：Blocked**。无 `REALPROVIDER_SPEECH_ASYNC_ENV_FILE` 私有配置，固定选测输出 `REAL_SPEECH_ASYNC status=not_run reason=private_config_absent`；未向供应商发起付费请求。账号是否支持异步、真实状态字符串/下载字段/用量回执仍未验证，不能由受控结果替代。
- **9 小时真实等待：未执行**，以注入时钟验证截止；未真实等待。
- **切换租户时慢响应竞态：未单独构造 UI 用例**；列表加载使用 tenant 作用域 + epoch 丢弃迟到响应（代码核对），既有组件/旅程未覆盖该竞态。不构成新缺陷，列为下轮可增强项。
- **未指派开发者等更细角色**：沿用共享账本可见性组件与既有用例，本轮未单独构造异步任务矩阵。
- 固定回归中的真实组（Seedance/语音/流式/异步）均按设计 `not_run/private_config_absent`，不属于本轮产品失败。

## 7. 阶段边界

- 本轮验证的是**受控上游下的产品协议、持久化、恢复、计费与界面**；真实 MiniMax 协议兼容性与账号能力仍需私有配置单独验收。
- 不包含：文件上传/zip、取消上游、自动重试、长期归档、公共异步音频协议（与需求一致）。
- 架构审查（执行 11）同基线 `3e84df2`、候选 `2bcc5eb`、`source_unchanged=true`、`architecture_model_status=no_findings`、0 基线发现/回归/建议/未决；下载链接的受控 HTTP 例外已被该审查覆盖。

## 8. 环境恢复

- 浏览器工具每次运行自建隔离 SQLite/受控上游并在结束时关闭；未遗留监听服务。
- 临时验证文件均在 Git 忽略的 `test-results/qa-20261204T005954Z/`（隔离副本 4.1MB、Go 缓存、临时目录）；未修改候选源码、未改数据库记录、未改选测/忽略规则。
- 任务文档目录只写报告与脱敏证据，无凭据、原文、音频或本机私有配置。

## 9. 质量趋势

- 本轮为 #180 首次独立验收，无上轮 QA 基线。受控覆盖完整、固定回归全绿、架构无发现；新增 1 项 P1（异步账本确认字符投影）与 1 项 P3（旅程摘要文案）。
- 自动化沉淀建议：D-1 修复后把 `confirmed_characters == 上游用量` 加入 Relay 旅程与浏览器日志阶段断言，防止再次遗漏；D-2 更新 `coverage` 摘要。
- 剩余风险：真实供应商能力未知（Blocked）；长任务预算预留与 9 小时窗口只在注入时钟下验证。

## 10. Go / No-Go

- **No-Go**：存在未关闭 P1（D-1），违反强制 AC-7 的日志/用量一致性。
- 其余 AC 在受控范围内通过；无 P0、无安全/权限阻断、无固定回归失败。
- 建议研发修复 D-1（汇总 `charge_entries.characters`，与同步路径同口径）并顺带处理 D-2；短轮复验顺序：D-1 原始路径（异步成功→调用日志确认字符）→ 相邻异步/账本用例 → 前端与浏览器日志阶段 → 固定增量。
