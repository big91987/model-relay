# 【产品功能】支持可恢复进度的长文本后台配音

此前长文本语音只能走即时朗读：页面关掉、刷新或服务重启后任务就没了，用户也看不到上游是否受理、真实进度和取回结果。现在语音页新增「后台长文本配音」模式，提交后可以离开页面；刷新或服务重启后仍能按上游真实状态查看任务，成功后可在保留期内试听、下载 MP3，并从任务详情核对字符依据、费用与调用日志。即时朗读（含流式播放与停止）保持原行为。

本 PR 承接批次 #81 第 21 项与 Issue #180，接续原需求 #102。原 #102 早于正式入口切换且原入口未曾受理，本项在 8797 按原需求交付；#102 保留供追溯，待正式受理后关闭旧单。

## 改了什么

### 用户可见

- **显式模式，不自动切换**：语音页顶部新增「即时朗读 / 后台长文本配音」单选，默认即时。切换只改变校验口径、提交端点与结果区，不自动提交、不按文本长度自动切换；共享输入与任务列表保留，上一模式结果清空并停止即时播放。
- **计数字符与超限拒绝**：后台模式显示「输入方式：直接文本」和「已用 N / 上限 M 计数字符（汉字计 2，其他字符计 1）」。前端与后端同一算法；恰好达到上限可提交，超过 1 个计数字符即在本地/服务端拒绝，输入保留并提示缩短或手动分段，绝不截断、自动拆分或改写后提交。
- **可恢复任务列表与详情**：任务提交后在触达上游前即可见，显示真实状态（提交中/提交结果未知/排队中/合成中/结果获取中/成功/失败/结果无法取回）、时间、模型、音色、计数字符、用量与费用。列表仅在存在非终态任务时每 10 秒轮询；刷新或服务重启后任务仍在，已有上游 `task_id` 的继续按原任务查询。
- **不确定状态诚实呈现**：出站提交超时、断连、响应丢失、缺 `task_id` 或提交窗口重启一律显示「提交结果未知」，说明可能已被上游受理且系统不会自动重发；查询临时失败保留最后已知状态并退避重试，不猜测成失败或成功。
- **结果下载与保留**：成功后由产品取回字节、校验 MP3 并落库，详情提供试听与下载（`audio/mpeg`、可识别文件名、`no-store`）。默认保留 24 小时，到期返回「音频已过期」而不是 500，字节清理但任务、请求、用量与费用元数据保留。
- **费用依据与日志**：详情显示输入计数字符、上游字符用量、字符费率、平台费用/成本与费用来源（实际回执/补录/未知）；无回执时保持「未知/待确认」而不是 0，并可带 `request_id` 跳到调用日志核对。修复了异步成功记录在调用日志详情、列表与 CSV 中确认字符恒为 0 的问题。
- **管理与隔离**：「模型托管」对 `kind=speech` 模型新增「长文本配置」（启用开关与 1–1,000,000 生效上限，`expected_revision` 冲突沿用共享编辑器路径）；未配置/未授权的模型不列为可用后台入口。跨租户访问任务、状态或音频统一拒绝，不泄漏存在性与字节。
- **390px**：模式单选纵向排列，任务表放入 `role="region"` 横向滚动容器，详情沿用既有对话框滚动与焦点处理。

### 后端、协议与存储

- **schema 10**：新增 `speech_async_profiles`（模型级开关/上限/revision）与 `speech_async_tasks`（任务、上游 `task_id`/`file_id`、状态与时间、音频 BLOB、保留截止、操作标识）。`init` 直接建 10，`upgrade` 支持 1–9 → 10（先备份、失败保留源数据），`serve` 只接受 10，备份/恢复白名单同步更新；启动恢复顺序追加异步任务恢复。
- **先落任务再触达上游**：受理在本地事务内写请求、任务、共享受理、价格快照与 Key 级幂等声明；事务提交后、事务外执行一次上游提交（30s 独立超时，客户端断连不取消）。提交结果三分：明确 2xx + 业务成功 + 非空 `task_id` 落 `queued`；明确业务/HTTP 拒绝落 `failed` 并释放预留；超时、断连、未知 5xx、缺 `task_id`、解析失败与提交窗口重启落 `submit_unknown`，永不自动重发。
- **异步协议适配**：新增 `POST /v1/t2a_async_v2` 提交、`GET /v1/query/t2a_async_query_v2` 按 `task_id` 查询、`GET /v1/files/retrieve_content` 按 `file_id` 取内容；下载地址只在内存使用，不落库、不进日志与接口，`Content-Length`/读取上限 20 MiB，校验 MP3 结构。查询不被当作撤销或幂等担保。
- **有界后台 worker**：默认 10 秒节拍、批量 20、批次内最多 3 个网络并行（查询 20s / 取内容 20s / 下载 60s，退避上限 5 分钟），只推进 `queued/running/fetching`；没有到期任务时不建立上游连接，长任务不占用交互请求并发。
- **取回截止与保留**：从首次观察到上游成功起 9 小时仍未取回则落「结果无法取回」，保留用量与费用；产品保留期自实际取回起 24 小时，周期清理只删 BLOB，不改账务；存储权限沿用 0600。
- **计费**：沿用字符费率与整数微美元；成功有回执写唯一 `charge_entries(reason=speech_async)`，无回执保持 `pending=1`，补录写 `speech_async_reconciliation`。调用日志的 `confirmed_characters` 改为从 `charge_entries.characters` 汇总，与同步路径同口径。
- **模块归属**：catalog 只消费能力投影（`speechAsyncCatalogProjection` / `speechAsyncCatalogOffer`）；共享补录只消费异步裁决（`speechAsyncReconcilable` / `speechAsyncReconciliationAllowed`）；下载链接准入统一委托 `Policy.SupplierLink`，默认 HTTPS，明文仅限「本任务绑定的同一个、已配置为 HTTP 且已被策略允许的上游」，未扩到其他私有目标。

### 测试与核验入口

- `internal/relay/speech_async_test.go`：受控异步上游覆盖计数边界、配置与授权、并发幂等、未知提交不重发、查询退避、取回截止、重启恢复、跨租户、保留清理、费用/补录与三项模块归属契约。
- `web/tests/speech-async.test.tsx`：模式切换不提交、计数字符、超限保留输入、异步提交体、未知文案、任务列表/详情/下载。
- `tests/browser/console.go` + `console.mjs`：受控异步端点与状态控制、异步 worker、1280/390 真实 Go 服务旅程（配置、超限、边界、提交后刷新、成功取回/下载、账本字符核对、390px 滚动区）。
- `tests/realprovider/realprovider_test.go` + `tests/change-rules.json`：新增独立 `real-speech-async-private` 组与 `TestRealProviderSpeechAsyncPrivateReference`，无私有配置时为 `not_run/private_config_absent`。
- `docs/engineering/sqlite-lifecycle.md`、`docs/engineering/console-architecture.md` §7 同步 schema 10 与异步模块生命周期。

## 如何验证

### 复现步骤

1. **管理员配置**：进入「模型托管」，对 `kind=speech` 模型点「长文本配置」，开启并设置生效计数字符上限（表单初值 100,000）；对目标租户授权该模型与可用 Key。
2. **提交长文本**：进入「语音」，选择「后台长文本配音」，选 Key、已授权语音模型与系统音色，输入长文本。观察「已用 N / 上限 M」；输入 50 个汉字（100 计数字符）可受理，输入 51 个汉字（102）时本地拒绝且输入保留、不产生上游提交。
3. **离开与恢复**：提交后离开页面或整页刷新，任务仍在列表并继续推进；服务重启后已有 `task_id` 的任务按原任务继续查询，上游提交次数仍为 1。
4. **结果与费用**：等待任务成功后，在详情试听/下载 MP3，核对下载字节与产品入库一致；费用与来源显示实际回执或「未知」，点「在调用日志中核对」用同一 `request_id` 比对用量与确认字符。
5. **隔离与保留**：用他租户账号按任务标识访问详情/音频应被拒绝；把时钟推进到保留期后，音频端点返回已过期，任务与费用元数据仍在。
6. **仓库验证**：宿主执行 `make verify-change`（本 Run 的自动化回归节点入口）；研发/QA 的定向命令与浏览器旅程见下方结果表。

### 实际执行结果

| 检查 | 版本 / 回执 | 实际结果 | 证据 |
| --- | --- | --- | --- |
| 固定回归 `make verify-change` | 基线/HEAD `3e84df2`；候选工作树 `working_tree_sha256=298075ea…`（287 文件，go1.27.4）；tests 执行 17，回执 `test-results/verification/20261204T020625Z-2005836084` | 4 个选测组全部 exit 0：`full-quick` 489.8s、`go-tests-browser` 22.2s、`go-tests-realprovider` 4.7s、`go-relay` 1190.1s；门级 `GATE_END exit=0 failed_commands=0`，总耗时 1713.1s（28m33s）；`go-relay` 全量 race 含 304 条顶层 PASS（其中 14 个 `TestSpeechAsync*`），0 条失败；`source_before=source_after`、`source_unchanged=true`；浏览器、受控上游与依赖探测均按候选版本执行；post 组 `REAL_SPEECH_ASYNC status=not_run reason=private_config_absent`，未发起真实付费请求 | [固定回归关键行](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-fixed-regression-key-lines.log) |
| 正式架构/代码审查 | code_review 执行 18；base `3e84df2…`，候选 `53d4de31…`，`changed_paths=27`，候选快照 `05cb6a54…` | `model_called=true`、1/1 批完成；`architecture_model_status=no_findings`；findings / regressions / advisories / unresolved / baseline_findings 均 0；archcheck exit 0；`source_unchanged=true`。QA 独立复算确定性规则为 `conformant`，快照 `05cb6a54…` 与审查保留报告一致 | [审查回执](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/code-review-receipt-exec18.json) · [QA 架构复算](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-archcheck-report.json) |
| 独立 QA 复验 | qa 执行 19；同一候选 `298075ea…`（开工/收尾复算一致） | 结论 **Go**：上轮唯一 P1（调用日志确认字符恒为 0）已关闭；AC-1～AC-11 逐条复核通过；未发现新缺陷 | [QA 复验报告](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/acceptance-report-exec19.md) · [候选冻结](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/candidate-freeze-exec19.txt) |
| QA 定向 Go 套件（race） | 同候选，受控异步上游 | 16 项通过（测试 40.7s，墙钟 79s）：配置/上限、计数边界、并发幂等、未知提交不重发、拒绝释放预留、查询退避与取回截止、重启恢复、跨租户、明文下载边界与模块归属契约 | [套件日志](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-async-suite.log) |
| QA 前端组件 | `vitest run web/tests/speech-async.test.tsx` | 8 项通过，0.94s | [vitest 日志](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-speech-async-vitest.log) |
| QA 真实 Go 服务浏览器旅程 1280 | 项目浏览器工具，受控 HTTP 上游 `controlled_http_not_supplier` | 通过 96,227ms：后台配置、100/100 受理、102/100 本地拒绝且输入保留、提交后刷新、worker 成功、产品入口下载、日志确认字符 4/4 | [1280 日志](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-browser-1280.log) |
| QA 真实 Go 服务浏览器旅程 390 | 同上，含 390px 任务表滚动区断言 | 通过 97,239ms；账本同样为 4/4 | [390 日志](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-browser-390.log) |
| QA 独立夹具（隔离副本） | `go test -race -run TestQASpeechAsync` | 6 项通过（测试 19.5s，墙钟 24s）：账本 7/7、真实重开 store 后续查、拒绝后以新操作成功重试、保留到期 BLOB 清理与 410、重启后音频可读、费用/补录 42 | [夹具日志](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-extra-fixture.log) · [夹具源码](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-extra-fixture_test.go.txt) |
| 真实 MiniMax 异步 | `real-speech-async-private` | **Blocked**：无私有配置，未发起付费请求；账号是否开通、真实状态字符串、`file_id`/下载字段与真实用量回执均未验证 | [实现记录 §3](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/development/implementation.md) |

说明：固定回归与架构审查是本 Run 宿主节点执行的回执，不是 GitHub CI；发布前仍需完成正式合并。

### 改动前后

同场景、同视口、同浅色主题的前后截图（研发交付、独立 QA 已核对）：

| 场景 | 改动前 | 改动后 |
| --- | --- | --- |
| 语音页 1280px | ![改动前 1280](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/development/evidence/speech-before-1280.png?raw=true) | ![改动后 1280](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/development/evidence/speech-after-1280.png?raw=true) |
| 语音页 390px | ![改动前 390](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/development/evidence/speech-before-390.png?raw=true) | ![改动后 390](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/development/evidence/speech-after-390.png?raw=true) |
| 后台任务列表 390px | — | ![后台任务列表 390](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/development/evidence/speech-async-task-390.png?raw=true) |
| 调用日志确认字符 1280px | ![账本改动前](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/development/evidence/speech-async-ledger-before-1280.png?raw=true)（显示“4 / 0”） | ![账本改动后](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/development/evidence/speech-async-ledger-after-1280.png?raw=true)（显示“4 / 4”） |

- **版本**：候选工作树 `working_tree_sha256=298075ea87affe7324e54dc85a1039221a9efe3b32b6519ec5a9c98332159990`（287 文件，HEAD `3e84df2115483f09f2402797c82e3713808e70d7`），schema 10，Go 1.27.4，React 19.3.1，Chromium 147.0.7727.15。
- **视口与主题**：1280×900、390×900 视口；控制台浅色主题（浏览器 `colorScheme=light`）；截图为整页。
- **测试数据**：受控 HTTP 上游（显式标注 `controlled_http_not_supplier`，非真实供应商）、隔离 SQLite 与临时目录、随机端口；租户 Team 1280 / Team 390；语音模型 `voice-1280`/`voice-390`，系统音色“青涩青年音色”；文本为受控测试字符串；账本场景上游用量 4 个计数字符。截图不含凭据、原文或音频字节。
- **改动前**为基线 main `3e84df2`（schema 9）的语音页；**改动后**为同一候选新增提交方式与任务区。账本前后为同一候选修复前/后同一场景（异步成功 4 字符，日志行“4 / 0”→“4 / 4”）。

QA 独立另存的验收截图：

| 场景 | 截图 |
| --- | --- |
| 后台长文本表单 1280px | ![QA 表单 1280](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-speech-form-1280.png?raw=true) |
| 后台长文本表单 390px | ![QA 表单 390](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-speech-form-390.png?raw=true) |
| 已受理任务 1280px | ![QA 任务 1280](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-speech-async-1280.png?raw=true) |
| 已受理任务 390px | ![QA 任务 390](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-speech-async-390.png?raw=true) |
| 调用日志“4 / 4” 1280px | ![QA 账本 1280](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-speech-async-ledger-1280.png?raw=true) |
| 调用日志“4 / 4” 390px | ![QA 账本 390](https://github.com/big91987/model-relay/blob/workflow/475cef9de2e3f7cb28a18d29c92608d3/docs/workflow/runs/475cef9de2e3f7cb28a18d29c92608d3/qa/evidence/qa-exec19-speech-async-ledger-390.png?raw=true) |

## 说明与限制

- **真实 MiniMax 异步：Blocked**。本 Run 无 `REALPROVIDER_SPEECH_ASYNC_ENV_FILE`，固定回归记录 `REAL_SPEECH_ASYNC status=not_run reason=private_config_absent`，未向 MiniMax 发起真实付费请求。账号是否开通异步、真实状态字符串、`file_id`/下载字段与真实用量回执均未验证；受控夹具结果不冒充真实供应商能力。若 Owner 需要真实证据，提供私有配置后单跑 `real-speech-async-private` 组即可，无需重做本 PR。
- **9 小时取回截止未真实等待**：用注入时钟验证从上游成功到取回截止的转态；产品 24 小时保留期同样由注入时钟验证。真实环境下长任务取回时机仍待真实账号验证。
- **明文下载例外的边界**：默认仅 HTTPS；明文仅允许「本任务绑定的同一个、显式配置为 HTTP 且已被策略允许的上游」，其他已配置私有目标、同主机异端口、HTTPS 上游返回的明文链接、userinfo/CRLF/非 http(s) 均拒绝。该例外只为受控夹具与本机自托管场景，未放宽真实供应商或全局出站策略；真实 MiniMax 链接为 HTTPS，按默认路径。`Dial`、不跟随重定向、20 MiB 上限与「链接不落库/日志/接口」未改动。
- **未单独构造的场景**：切换租户时迟到响应的 UI 竞态未单独做浏览器用例；该区域本项未改动，沿用首轮代码核对结论，列为后续增强项（非阻塞）。真实供应商的明文拒绝路径未对真实账号验证，已由受控边界用例覆盖。
- **证据层级**：受控上游只证明产品行为；`full-quick` 的真实组（Seedance/语音/流式/异步）均 `not_run/private_config_absent`，不是产品失败。固定回归、架构审查与独立 QA 针对同一候选（`298075ea…`）执行，但均为本 Run 节点回执，不是 GitHub CI。
- **待处理**：本 PR 需完成正式合并；Issue #180 随本 PR 关闭；原 #102 保留供追溯，待正式受理后关闭。提交、推送、PR 与 Issue 回写由平台执行，PR 的创建不代表验证通过或已合入。

Closes #180

🤖 Generated with [Claude Code](https://claude.com/claude-code)
