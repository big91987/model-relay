# Issue #180 实现记录：支持可恢复进度的长文本后台配音

- Run：`475cef9de2e3f7cb28a18d29c92608d3`；节点 development；执行 5（执行 7 回退后复核清理）；日期 2026-12-04
- 基线：main `3e84df2115483f09f2402797c82e3713808e70d7`（schema 9）
- 设计：同目录 `design.md`（Ready for Development）
- 结论：后台长文本配音已按设计落成可运行路径；schema 10、控制台入口、任务列表/详情、持久恢复、幂等/未知提交、查询取回与计费均已实现。受控 Go 用例、浏览器旅程与前端组件测试通过；真实 MiniMax 异步账号未提供私有配置，保持 Blocked；固定回归与独立 QA 由后续节点执行。

## 1. 改动概览

### 后端（`internal/relay`）

| 文件 | 内容 |
| --- | --- |
| `speech_async_schema.go` | schema 10 单一步骤：`speech_async_profiles`、`speech_async_tasks` 与三列索引；结构/域探针。 |
| `speech_async_policy.go` | 计数字符 `speechAsyncCharacterCount`（汉字 2、其他 1）、输入方式/上限/参数校验、上游状态词表、9 小时取回窗口、10 秒轮询/退避常量、能力配置形状。 |
| `speech_async_provider.go` | `t2a_async_v2`、`t2a_async_query_v2`、`files/retrieve_content` 的 MiniMax wire；提交三分类（确认/明确拒绝/未知）、查询临时失败、取文件与受控下载、MP3 结构校验。 |
| `speech_async_store.go` | 两张表全部运行期 SQL 与操作级原子序列：受理、提交结算、查询推进、成功/失败/不可取回终局、重启恢复、保留清理、列表/详情/音频读取、账本 enrichment、补录目标表选择。 |
| `speech_async_lifecycle.go` | 一次受理 → 提交后一次性上游提交（`context.WithoutCancel` + 30s）→ 三分类结算 → 回读投影。 |
| `speech_async_api.go` | `/admin/api/speech/async-syntheses`（POST/GET）、`/{id}`、`/{id}/audio`、模型级 `GET/PUT /admin/api/models/{alias}/speech-async`；8 MiB/30s 长文本 JSON 读取。 |
| `speech_async_worker.go` | `speechAsyncPollWorker`：默认 10 秒、批量 20、批次内最多 3 个网络并行、查询 20s/取内容 20s/下载 60s、退避上限 5 分钟；只推进 `queued/running/fetching`。 |
| `speech_schema.go` / `store.go` / `upgrade.go` / `backup.go` | `currentSchema=10`、`CurrentSchema` 导出、新装/9→10/备份恢复白名单、启动恢复顺序追加 `recoverSpeechAsyncTasks`、保留清理追加异步 BLOB。 |
| `server.go` / `speech_runtime.go` / `main.go` | `SpeechAsyncPollInterval` 测试注入；语音运行时新增 `asyncPolls`；`serve` 启动/停止异步 worker，schema 门槛改用共享 `CurrentSchema`。 |
| `console_api.go` | 模型级长文本配置端点、catalog 的 `async_speech_enabled`/`async_speech_character_limit` 投影。 |
| `speech_store.go` | 抽出 `startCharacterRequest` 供同步/异步共用；`enrichSpeechRows` 扩展异步任务行与 `audio_path`；补录支持 `submit_unknown`/`result_unavailable` 并写 `speech_async_reconciliation`。 |

### 前端（`web/src`）

- `features/speech.tsx`：顶部显式 radio「即时朗读 / 后台长文本配音」，默认即时；模式切换不自动提交、保留共享输入、停止即时播放并清空上一模式结果；后台模式使用计数字符展示、超限本地拒绝且保留输入、异步提交体（`input_mode=text`，无 `stream`）、未知提交文案与任务列表。
- `features/speech-async.tsx`：任务列表（仅非终态每 10 秒轮询；390px 横向滚动 `role=region`）、详情抽屉、试听/下载、费用依据与日志跳转；失败/未知/不可取回明确提示原文不保存、需重新输入。
- `features/models.tsx` / `features/editors.tsx`：`kind=speech` 行新增「长文本配置」；读取/`expected_revision` 冲突沿用共享编辑器错误路径。
- `shared/format.ts`：`speechCountedCharacters` 展示镜像与新增请求状态；`shared/error-codes.ts`：新错误码文案。
- `editors.tsx` 请求详情音频改用 `audio_path`（同步与后台共用同一账本入口）。

### 测试与文档

- `internal/relay/speech_async_test.go`：受控异步上游（提交/查询/取文件/下载、计数、脚本化状态与失败），覆盖 22 项边界/旅程/恢复/补录用例。
- `web/tests/speech-async.test.tsx`：模式切换不提交、计数字符、超限保留输入、异步提交体、未知文案、列表/详情/下载。
- `tests/browser/console.go` + `tests/browser/console.mjs`：受控异步端点、模式/任务/状态控制、异步 worker（1s）与 390/1280 旅程（配置、超限、边界、离开页面刷新、成功取回/下载、日志与 390 滚动区）。
- `tests/realprovider/realprovider_test.go` + `tests/change-rules.json` + `tests/verify/change_test.go` + `tests/README.md`：新增独立 post 组 `real-speech-async-private` 与 `TestRealProviderSpeechAsyncPrivateReference`，无私有配置时 `not_run/private_config_absent`。
- `docs/engineering/sqlite-lifecycle.md`、`docs/engineering/console-architecture.md` §7：schema 10 与异步模块归属/生命周期。

## 2. AC → 测试与证据

| AC | 持久用例 / 用户旅程 | 本轮实际结果 |
| --- | --- | --- |
| AC-1 能力配置、正式入口与授权边界 | `TestSpeechAsyncSubmissionLimitAndConfiguration`（配置 GET/PUT、revision 冲突、非语音模型拒绝、catalog 投影、禁用后上游 0 命中）；浏览器「长文本配置」+ 目录过滤；`TestSpeechAsyncCrossTenantAndSchemaGates` | 通过 |
| AC-2 输入限制、计数与厂商边界 | `TestSpeechAsyncCharacterCountBoundaries`（ASCII/汉字/50k/50,001/emoji/组合字符/零宽）；`TestSpeechAsyncSubmissionLimitAndConfiguration`（恰好上限接受、超 1 拒绝且上游 0 命中）；`web/tests/speech-async.test.tsx` 超限保留输入；浏览器 102/100 边界 | 通过 |
| AC-3 持久化、离页与重启恢复 | `TestSpeechAsyncJourneyPersistsAndDownloads`（受理即列表可见、状态推进）；`TestSpeechAsyncRestartRecoveryAndPersistence`（提交窗口关闭后重开为 `submit_unknown`、请求/受理一致、无上游调用）；浏览器提交后刷新仍见任务、worker 推进到成功 | 通过（真实重启语义由 Relay 用例证明，浏览器只证明刷新） |
| AC-4 幂等、并发与未知提交 | `TestSpeechAsyncSubmitUnknownNeverResubmits`（缺 task_id、5xx/传输失败、重启恢复、重复读回不重发）；`TestSpeechAsyncConcurrentDuplicateSubmits`（两并发一任务一提交）；`TestSpeechAsyncSubmitRejectionAndTransportFailures`（明确拒绝释放预留） | 通过 |
| AC-5 查询、失败与重试 | `TestSpeechAsyncQueryRetriesBackoffAndFetchDeadline`（临时 5xx 保持状态/退避、成功推进、无 file_id 到 9 小时截止转 `unavailable`）；`TestSpeechAsyncRetrieveRetriesThenSucceeds`（取回失败保留 `fetching` 后成功） | 通过 |
| AC-6 成功结果、下载与保留 | 同上旅程（BLOB 字节、`audio/mpeg`、文件名、`no-store`）、`TestSpeechAsyncCrossTenantAndSchemaGates`（详情/音频/列表跨租户）、注入时钟 24 小时过期与账本保留；浏览器实际下载字节与受控产物一致 | 通过 |
| AC-7 费用、依据与日志一致性 | 旅程断言 `usage_characters`/费用/`fee_source=provider_receipt`；`TestSpeechAsyncReconciliationAndRequestLogProjection`（未知提交补录为 `speech_async_reconciliation`、账本 `audio_path`/voice/计数字符）；浏览器详情费用与日志跳转 | 通过 |
| AC-8 租户隔离、隐私与凭据 | 跨租户详情/音频 404、列表空；提交 payload 只含模型/文本/音色/参数，任务行不保存原文；下载链接只在内存使用 | 通过（受控） |
| AC-9 受控与真实证据分离 | 受控夹具显式标注；真实用例 `TestRealProviderSpeechAsyncPrivateReference` 已登记 post 组；本轮无私钥/额度，`not_run/private_config_absent` | Blocked（真实账号未提供） |
| AC-10 固定回归、架构审查、独立 QA 与耗时 | 见 §3；架构检查 `conformant`；固定回归与独立 QA 由下游执行 | 部分完成（本地受控检查通过；host-only 回归待执行） |
| AC-11 相邻行为与数据安全不回归 | 既有 `TestSpeech*`、前端 174 项组件测试、浏览器 390/1280 既有即时/流式/视频旅程；schema 9→10 升级/备份恢复用例 | 通过（本地可运行部分） |

## 3. 实际验证与耗时

| 检查 | 命令 / 入口 | 结果与耗时 |
| --- | --- | --- |
| 格式、vet、构建 | `make format-check`、`go vet ./...`、`make build` | 通过；构建含 console 产物 |
| 异步受控套件（race） | `go test -race -count=1 ./internal/relay -run 'TestSpeechAsync'` | 通过，约 29.3s |
| 相邻语音/schema 套件（race） | `go test -race ... -run 'TestSpeechRuntimeHasOneOwner\|TestSpeechCharacterCountHasOneOwner\|TestConsoleAssetsMatchSources\|TestUpgradeRefusalIsNonMigrating\|TestExplicitUpgrade\|TestConsoleMigration'` | 通过，约 5.5s |
| 选测契约 | `go test -count=1 ./tests/verify` | 通过，约 41.8s |
| 浏览器包单测 | `go test -count=1 ./tests/browser -run 'TestMigrationUpgradeTargetContracts\|TestConsole'` | 通过，约 4.8s |
| 部署契约 | `go test -count=1 ./cmd/model-relay -run TestDeploymentContractAndIdempotentUpgradeCLI` | 通过，约 2.4s |
| 前端 | `make console-test`（构建 + `go run ./tests/errorcodes` + `tsc` + `vitest`） | 174 项通过，约 3.2s（vitest） |
| 真实 Go 服务浏览器旅程 390 | 项目浏览器工具 scope=390 | 通过，约 94.9s；含异步配置/超限/提交/刷新/成功/下载/日志 |
| 真实 Go 服务浏览器旅程 1280 | 项目浏览器工具 scope=1280 | 通过，约 94.4s |
| 架构检查 | `make architecture-check` | `{"status":"conformant"}`，snapshot `3ee0cc5e…` |
| 全 Relay 包（本地） | `go test -count=1 ./internal/relay` | 约 65.8s；除既有本机回环监听用例（`listen tcp 127.0.0.1:0: operation not permitted`）外，发现的资产/升级断言已修正并通过 |

未在本沙箱执行、需宿主/固定回归完成：

- `make verify-change` 的 `go-relay`（race 全量）与依赖真实回环监听的既有 `*ActualHTTP`/`*RealHTTP` 用例：沙箱禁止本地端口绑定，报 `operation not permitted`；不是产品断言失败。固定测试节点在宿主运行同一入口。
- `real-speech-async-private`：本轮无 `REALPROVIDER_SPEECH_ASYNC_ENV_FILE`，选测器应为 `not_run/private_config_absent`；未向 MiniMax 发起付费请求。账号/模型/额度/真实状态字符串与下载字段仍待真实回执确认。
- 9 小时取回截止只用注入时钟验证，未真实等待。

## 4. 关键规则与实现选择

- **提交三分法**：只有“2xx + 业务 0 + 非空 task_id”落 `queued`；HTTP 2xx 业务拒绝/4xx 落 `failed`（释放预留）；5xx、超时、断连、缺 task_id、解析失败与提交窗口重启落 `submit_unknown`（`pending=1`，永不自动重发）。
- **先落任务再触达上游**：受理事务提交后、事务外执行一次上游提交；客户端断连不取消提交上下文。
- **产品自存音频**：`file_id` 取回临时链接后立即下载、校验 MP3 并写 BLOB；链接不落库、不进日志/接口。保留期自产品取回时刻起算 24 小时，只清 BLOB。
- **查询不是撤销/幂等担保**：临时失败保持最后已知状态并按 2 倍退避重试（上限 5 分钟）；未知状态字符串不猜测。
- **计费**：沿用字符费率与整数微美元；成功/不可取回有回执写唯一 `charge_entries(reason=speech_async)`，无回执保持 `pending=1`；补录写 `speech_async_reconciliation`。
- **下载链接协议例外（供架构/QA 复核）**：供应商下载链接仍只接受 HTTPS；唯一例外是链接回指“运营者已配置的上游主机”且该上游本身为 HTTP 时（隔离受控上游/自托管）。这样真实供应商语义不变，同时让受控 HTTP 夹具能完成浏览器与 Relay 下载验证；出站策略仍决定该主机是否可达。该例外已在代码注释与本记录说明，未放宽其他目的地或关闭出站策略。
- **能力上限**：配置开启时必须显式给出 1–1,000,000 的计数字符上限；公开的 100,000 只是表单单初值，运行期无隐式回退。

## 5. 视觉证据

- 前后对比（同场景、同视口、同主题、同受控测试文本）：
  - 1280：`development/evidence/speech-before-1280.png`（基线 main，schema 9 语音页）→ `development/evidence/speech-after-1280.png`（当前候选，新增提交方式 radio）。
  - 390：`development/evidence/speech-before-390.png`（基线流式生成态）→ `development/evidence/speech-after-390.png`（当前候选同一生成态，radio 可见）。
- 变化时刻补充：`development/evidence/speech-async-task-390.png`（后台模式提交后的任务列表，390px）。
- 复现：项目浏览器工具 scope=390/1280；受控上游、隔离 SQLite、`REAL_CONSOLE_*` 固定夹具；截图不含凭据或个人数据。

## 6. 待下游处理

1. 固定测试节点在宿主运行 `make verify-change`，确认 `go-relay` 全量、`real-speech-async-private` 的 `not_run` 语义与浏览器分组回执。
2. 独立 QA 复核跨租户、保留/清理、费用/补录与 390px 旅程，并保留本轮已审证据。
3. 若提供真实 MiniMax 异步私有引用，运行 `TestRealProviderSpeechAsyncPrivateReference`；账号/模型不支持时写 Blocked 报告，传输可达后的失败记 Failed。
4. 架构审查复核下载链接协议例外与模块归属；如需严格 HTTPS-only，可改为受控 TLS 夹具并撤回该例外。

## 7. 执行 7 回退后复核清理（人工回退至 development）

上一轮固定回归在受控门禁停止，未触达真实供应商。本轮未重跑研发大套回归，仅做候选核对与产物归位：

- **根目录未知文件 `browser`**：核对为 `Mach-O 64-bit executable arm64`，16,835,090 字节，是本机临时浏览器编译产物，非源码/交接文件。已按原字节移入既有 Git 忽略的 `test-results/build-artifacts-20261204T0030Z/browser`；移动前后 SHA-256 均为 `f7c605db8cb9edf56a5a37cc505ffe9d1469661b562888d0f60b6189c27db0fa`。未修改 `tests/change-rules.json` 或任何忽略规则。
- **其余编译输出**：`.gitignore` 既有忽略的 `bin/model-relay` 是标准构建输出目录（`bin/` 已在 `.gitignore:3` 忽略），属受支持位置，未混入候选取证；后续工具构建请显式 `-o` 到本轮临时目录。
- **候选复核**：`git status` 的未跟踪项只剩本任务文档/证据、`internal/relay/speech_async_*.go` 与 `web/src/features/speech-async.tsx`、`web/tests/speech-async.test.tsx`；未发现 `.env`、`.db`/SQLite、私钥或凭据文件；新增源码与文档的常见密钥模式扫描无命中。
- 产品代码、已有用例、前后截图、`make verify-change`、选测规则、架构与独立 QA 约定均未改动。固定回归仍应在宿主执行同一候选。

## 8. 执行 9：固定回归浏览器歧义定位修复

固定回归（执行 8）在 `full-quick` 的 `console-real-go-ui` 1280 旅程失败，其余分组通过（`go-tests-browser`、`go-tests-realprovider` 通过；`go-relay` 因先前失败跳过）。失败回执：

- 阶段 `speech-async-submit-1280`，`error_kind=ambiguous_locator`；Playwright strict mode 报
  `[data-speech-async-task-id="…"]` 同时匹配到本次提交结果卡与任务列表 `<tr>`（两处都带 task id，属产品有意展示）。
- 原因在旅程选择器写得过宽，不是产品行为错误；断言值（`queued`、计数字符、上游提交计数）已在响应断言中校验。

本轮修复仅限 `tests/browser/console.mjs` 的旅程选择器，无产品源码、schema 或用例语义变化：

- 提交后分别断言结果卡 `[data-speech-async-result][data-speech-async-task-id=…]` 的状态为 `queued`，再等待任务列表 `[data-speech-async-tasks] tr[data-speech-async-task-id=…]`，显式覆盖两个界面表面。
- 刷新恢复、worker 成功态与详情按钮统一限定在任务列表行内，避免同一 task id 在结果卡与列表中的歧义。

复验（同一真实 Go 服务、隔离 SQLite、受控 HTTP 夹具）：

| 检查 | 结果与耗时 |
| --- | --- |
| 项目浏览器工具 scope=1280（含异步配置/超限/提交/刷新/成功/下载/日志） | 通过，95,020 ms |
| 项目浏览器工具 scope=390（同上 + 390px 任务列表滚动区域断言） | 通过，96,137 ms |
| `node --test tests/browser/*.test.mjs` | 70 项通过，190 ms |

视觉证据沿用 §5：本轮产品界面未变，前后截图仍为同一候选；`speech-async-task-390.png` 仍是 390px 后台任务列表的变化时刻。

仍需固定回归在宿主执行 `make verify-change`（本地沙箱不能绑定回环端口，`go-relay` 全量与 `*ActualHTTP` 用例须宿主运行），独立 QA 与架构审查照旧。

## 9. 执行 13：独立验收 D-1 修复（异步确认字符投影）

独立验收（执行 12）No-Go 的唯一 P1：异步成功（受控上游 `usage_characters=7`）后，任务详情
`confirmed_characters=7`，但 `GET /admin/api/workspace/requests/{id}` 详情、列表与 CSV 导出的
`confirmed_characters` 恒为 0，调用日志页面因此显示“7 / 0”。

### 9.1 根因与修改

- **根因**：`internal/relay/speech_async_store.go` 的 `enrichSpeechAsyncRows` 对异步行固定写
  `confirmed_characters=0`，没有像同步语音路径 `enrichSpeechRows`（`speech_store.go:403-425`）
  那样从 `charge_entries.characters` 汇总。
- **修改**：在同一查询中增加
  `coalesce((SELECT sum(e.characters) FROM charge_entries e WHERE e.request_id=speech_async_tasks.request_id),0)`，
  扫描为 `confirmed` 并写入 `confirmed_characters`。与同步/补录同口径：`speech_async` 回执与
  `speech_async_reconciliation` 补录都只会在“未知用量”分支二选一写入，汇总不会重复计数。
  未改 schema、接口字段、前端代码或费用金额规则。
- **D-2（P3，顺带处理）**：`tests/browser/console.mjs` 的 `console-real-go-ui` 摘要 `coverage`
  文案补入即时/流式语音与后台长文本阶段（配置、上限、提交、刷新、成功、下载、日志字符核对），
  固定回归摘要可直接看出覆盖。

### 9.2 回归资产（进入既有自动发现入口）

- `internal/relay/speech_async_test.go` `TestSpeechAsyncJourneyPersistsAndDownloads`：
  - 调用日志详情断言 `usage_characters=7 && confirmed_characters=7`；
  - 调用日志列表（`workspace/requests` 的 `items`）同一请求 `confirmed_characters=7`；
  - CSV 导出（`workspace/requests/export`）`confirmed_characters` 列为 `7`，首列 Request ID 匹配。
- `tests/browser/console.mjs` `speech-async-ledger-<width>` 阶段：
  `asyncLedger.confirmed_characters=4` 且等于 `usage_characters`；调用日志行渲染“4 / 4”；
  另存 `test-results/speech-async-ledger-<width>.png` 作为该变化时刻截图。

修前可捕捉（临时把该行改回 `int64(0)`，随后恢复）：

| 检查 | 修前结果 | 修后结果 |
| --- | --- | --- |
| `go test -run TestSpeechAsyncJourneyPersistsAndDownloads ./internal/relay` | 失败：`ledger detail characters: ... confirmed_characters:0 ... usage_characters:7` | 通过 |
| 项目浏览器工具 scope=1280 | 失败：`speech-async-ledger-1280`，`confirming characters aggregate the charge entry, not zero 0 !== 4`；截图见 `development/evidence/speech-async-ledger-before-1280.png` | 通过；`speech-async-ledger-after-1280.png` |

### 9.3 本地定向验证（候选源码，受控上游）

| 检查 | 结果与耗时 |
| --- | --- |
| `gofmt -l` 两个改动文件 | 无输出 |
| `go vet ./internal/relay ./tests/browser`（`GOCACHE` 指向 Git 忽略的 `test-results/dev-fix-20261204/gocache`） | 通过 |
| `go test -race -count=1 -run TestSpeechAsync ./internal/relay` | 11 项通过，29.7s |
| `go test -race -count=1 -run TestSpeech ./internal/relay` | 同步/流式/异步共 39 项通过，169.3s（含 `TestSpeechUnknownUsageStaysPendingUntilReconciliation` 等账本相邻用例） |
| 项目浏览器工具 scope=1280（真实 Go 处理器 + 隔离 SQLite + 受控 HTTP 上游） | 通过，94,814 ms |
| 项目浏览器工具 scope=390（同上，含 390px 任务滚动区断言） | 通过，95,973 ms |

- 过程说明：一次修前截图运行先在 `speech-autoplay-1280` 以
  `explicit play must not create a second upstream request 7 !== 6` 停止；同一二进制重跑到达目标阶段，
  判定为既有流式播放计数时序抖动，与本投影改动无关。本记录只把重跑结果作为该阶段证据。
- 视觉前后：`development/evidence/speech-async-ledger-before-1280.png`（同行显示“4 / 0”）→
  `speech-async-ledger-after-1280.png`（同一场景/视口/主题显示“4 / 4”）；复现方式为项目浏览器工具
  scope=1280 的 `speech-async-ledger-1280` 阶段，受控上游与隔离 SQLite 自动创建。
- 候选核对：`git status` 无规则外未跟踪文件；本轮未产生根目录编译产物（Go 缓存与临时输出均在
  `test-results/`）。未修改数据库记录、选测/忽略规则、架构声明或权限。

### 9.4 待下游

1. 固定测试节点在宿主运行 `make verify-change`（同一候选；浏览器分组将执行新增断言与摘要文案）。
2. 独立 QA 先复跑 D-1 原始路径（异步成功 → 调用日志详情/列表/导出确认字符），再复验相邻账本、
   前端与浏览器日志阶段；真实 MiniMax 仍需私有配置，未执行时保持 Blocked。
3. 架构审查照旧；本轮无包边界或依赖变化。

## 10. 执行 16：架构审查（执行 15）三项模型发现整改

触发：节点 code_review（执行 15，候选 `36937001b24f3eeb91272505a2cac6574ff282ea`，base `3e84df21…`）退出码 10；确定性规则违规 0、基线发现 0、未决 0，模型评审 1 批完成并给出 3 项 `new_or_extended`（均由本需求新增代码引入，非主干既有）。原始回执与发现文本保留在 `development/evidence/architecture-review-exec15-disposition.json`。

逐项处置（均为规则归属调整，不改变用户可见行为、接口字段、schema 或计费）：

| 发现 | 问题 | 整改 | 归属 |
| --- | --- | --- | --- |
| `state_ownership`（console_api.go） | catalog 处理器内联“已启用且有上限才提供”的规则并直接读能力表，重复了受理/配置端点的解释 | 新增 `speechAsyncCatalogProjection`（`speech_async_store.go`，读取 + 消费规则）与 `speechAsyncCatalogOffer`（`speech_async_policy.go`，规则本体）；catalog 只传输能力投影 | catalog 不再解释异步能力状态 |
| `business_rule_ownership`（speech_store.go） | 同步补录流程内联异步终态集合，异步状态词表被拆分到 `speech_store.go` | 新增 `speechAsyncReconciliationAllowed`（`speech_async_policy.go`）与 `speechAsyncReconcilable`（`speech_async_store.go`）；共享补录只消费异步能力的裁决 | 异步补录资格只由异步模块拥有 |
| `gateway_upstream_separation`（speech_async_provider.go） | Retrieve 适配器自行比较下载链接与 `provider.baseURL` 决定是否允许 HTTP | 新增 `Policy.SupplierLink`（`security.go`）：HTTPS 全域允许，HTTP 仅限本任务绑定的同一个 HTTP 上游（且该主机已被策略允许，见 §10.4 收窄）；适配器携带 `Config.Policy` 与绑定上游并委托判定，`Policy.Dial` 仍在连接时执行目的地校验 | 出站链路准入归策略，wire 适配器只做协议 |

其余说明：`architecture.json` 模块/依赖未变，无新增包或 allow 边；未发现主干既有同类问题（baseline 0）；真实 MiniMax 异步账号仍未提供私有配置，未发起付费请求，继续 Blocked。

### 10.1 持久回归

- `internal/relay/speech_async_test.go` 新增 `TestSpeechAsyncArchitectureOwnershipContract`，钉住三条归属：
  catalog 调用能力投影且不出现 `profile.Enabled`；共享补录文件不含异步终态字面量；Retrieve 调用
  `provider.policy.SupplierLink(` 且不再自行判定链接可达性/比较 base host；异步策略文件不含 SQL/HTTP。
- 既有行为用例保持：`TestSpeechAsyncSubmissionLimitAndConfiguration`（catalog 字段与上限）、
  `TestSpeechAsyncReconciliationAndRequestLogProjection`（异步补录）、`TestSpeechAsyncJourneyPersistsAndDownloads`
  （下载/账本）、`TestSpeechUnknownUsageStaysPendingUntilReconciliation`（同步补录）、
  `TestDestinationAndProtocol`（出站策略）。

修前可捕捉实证：临时在 `console_api.go` 的 catalog 分支写入旧规则标记，单测以
`catalog must not re-encode the async enable rule` 失败；随后按原字节恢复，SHA-256
`06497e726600184830cb295687c28f71ece4e4207211e42c601329e9370d0c3e` 与改动前一致，单测通过。

### 10.2 本地定向验证（同一候选，受控上游）

| 检查 | 结果与耗时 |
| --- | --- |
| `gofmt -l`（改动 Go 文件） | 无输出 |
| `go vet ./internal/relay`（`GOCACHE` 在 Git 忽略的 `test-results/dev-archfix-20261204/gocache`） | 通过 |
| `go test -race -count=1 -run 'TestSpeech' ./internal/relay`（同步/流式/异步 39 项） | 通过，178.2s |
| `go test -race -count=1 -run 'TestSpeechAsync\|TestSpeechUnknownUsageStaysPendingUntilReconciliation\|TestDestinationAndProtocol' ./internal/relay` | 通过，35.0s |
| `make architecture-check`（确定性规则，最终快照含文档更新） | `{"status":"conformant"}`，snapshot `68f1048f…` |
| 项目浏览器工具 scope=1280（真实 Go 处理器 + 隔离 SQLite + 受控 HTTP 上游，含后台长文本提交/刷新/成功/下载/日志） | 通过，95,889 ms（`BROWSER_CONSOLE … result=passed`） |

界面未变，视觉证据沿用 §5 与 §9 的前后截图（`speech-before-1280.png` → `speech-after-1280.png`、
`speech-async-ledger-before-1280.png` → `speech-async-ledger-after-1280.png`），本轮无新增截图；
本轮 1280 旅程再次证明受控 HTTP 下载路径经 `Policy.SupplierLink` 仍可用。

### 10.3 待下游

1. 固定测试节点在宿主运行 `make verify-change`（同一候选）。
2. 架构审查对新候选复跑模型评审：本轮只能运行确定性规则（`conformant`），无法调用私有 review-command；
   三项整改的代码归属已由上述契约用例钉住。若模型仍有意见，按新回执再评估。
3. 独立 QA 沿用上轮证据目录，复验异步下载/账本/跨租户与 390px；真实 MiniMax 仍 Blocked。

### 10.4 同版收窄：明文下载例外不得扩到策略全局私有目标

补充核对发现 §10 的 `Policy.SupplierLink` 把明文 HTTP 例外从“本任务绑定的同一个、显式 HTTP 受控上游”扩到了 `PrivateAuthorities` 的任意目标，超出前一架构候选与设计 §7.2 的默认 HTTPS 边界。本轮同版修正，不另起 Run：

- **规则**：`SupplierLink(raw, upstreamBase)` 默认只接受 HTTPS；明文仅当同时满足：绑定上游本身为 HTTP、链接 authority 与绑定上游完全相同、该 authority 已被策略允许（`TestAuthority` 或 `PrivateAuthorities`）。其他已配置私有目标、同主机不同端口、HTTPS 上游返回的 HTTP 链接、带 userinfo/CRLF/非 http(s) 方案一律拒绝。
- **适配器**：`Retrieve` 仅把绑定事实 `provider.baseURL` 交给策略，仍不自行判定；`Policy.Dial` 在连接时做目的地校验，`server.go` 的 `CheckRedirect` 保持 `ErrUseLastResponse`（不跟随重定向），`speechAudioMaxBytes`/`Content-Length` 上限与“链接只驻留内存、不落库/日志/接口”的要求均未改动。
- **持久边界用例**（私有夹具，不访问外部目标）：
  - `TestSpeechAsyncSupplierLinkScope`：HTTPS 任意主机允许；同一绑定的 HTTP 受控上游允许；另一个已配置私有目标、同主机另一端口、HTTPS 上游的明文链接、userinfo、非 http(s)、CRLF 注入、未被策略允许的同主机 HTTP 全部拒绝。
  - `TestSpeechAsyncRetrieveRefusesCleartextOutsideTheBoundUpstream`：受控夹具把下载地址指向另一私有目标时，文件查找仍执行 1 次、下载次数为 0，并返回 `provider_result_unavailable` 终态；不发起任何外部请求。
  - `TestSpeechAsyncArchitectureOwnershipContract` 更新为要求适配器以 `provider.policy.SupplierLink(downloadURL, provider.baseURL)` 委托绑定事实。
- **修前可捕捉**：临时把同主机判断改成恒真（模拟上一版放宽），`TestSpeechAsyncSupplierLinkScope` 以
  `another configured private target stays refused: allowed=true` 失败；恢复后 SHA-256
  `65b92938910db4f5dbd4681393de567ce81d5ee5c6e4282f030a87ea08df8fae` 一致，用例通过。

同轮定向复验：

| 检查 | 结果与耗时 |
| --- | --- |
| `gofmt -l` / `go vet ./internal/relay` | 无输出 / 通过 |
| 新增三个边界用例（plain） | 通过，0.95s |
| `go test -race -count=1 -run 'TestSpeech' ./internal/relay` | 通过，211.2s |
| `go test -count=1 -run '^$' ./tests/browser ./cmd/model-relay`（编译） | 通过 |
| 项目浏览器 scope=1280（受控 loopback HTTP 上游，含后台长文本提交/刷新/成功/下载/日志） | 通过，97,791 ms |
| `make architecture-check`（确定性规则） | `{"status":"conformant"}`，snapshot `05cb6a54…` |

界面未变，视觉证据仍沿用既有前后截图；浏览器旅程再次证明“同一受控 HTTP 上游”的明文例外保留可用。
