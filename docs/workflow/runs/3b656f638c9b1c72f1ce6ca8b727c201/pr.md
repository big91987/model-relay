# 【产品功能】接入 MiniMax 文本转语音与系统音色

控制台此前没有语音能力，用户无法把文本合成为语音，也无法在日志里核对语音调用的用量与费用。现在管理员可以把 MiniMax 语音上游接入为新的 `speech` 能力并授权，租户成员在「语音合成」页选择服务端返回的系统音色、输入文本并生成 MP3，在原页面试听与下载，并通过同一 Request ID 在调用日志核对字符用量、平台费用与保留状态。

## 改了什么

### 正式入口与页面

- 控制台新增稳定页面 `#/speech`「语音合成」：按当前租户选择可用 Key（只传 Key ID，不接触密钥）、已授权且可定价的 `kind=speech` 模型；服务端用上游凭据查询 `get_voice(voice_type=system)`，页面展示真实 `voice_id`/`voice_name` 与获取时间，不显示凭据、上游地址或厂商链接。
- 输入按 Unicode 码点计数，上限 10,000，前后端同一算法；支持 `speed` 0.5–2.0（默认 1.0）、`vol` 0.1–10（默认 1.0）、`pitch` -12–12（默认 0）；输出固定 MP3。
- 成功后在原页面展示 Request ID、状态、音色、字符用量、平台费用与音频保留期，提供同源 `<audio>` 试听、MP3 下载和「在调用日志核对」入口；切换租户/Key/模型会清空旧音色、输入与结果，迟到响应按 epoch 丢弃。
- 失败按本地校验、权限拒绝、上游 HTTP/业务错误、超时、无效/损坏音频分别给出简体中文原因和纠正方向；错误响应只返回 JSON，页面不会把错误体当音频播放或下载。

### 后端、存储与计费

- 新增 `kind=speech` 能力及 `/admin/api/speech/` 四条管理面路由：`GET voices`、`POST syntheses`、`GET syntheses/{id}/audio`、`POST syntheses/{id}/reconciliation`（平台补录）。生成严格只发起一次上游 `t2a_v2` 调用，秒级厂商往返不占全局锁。
- 语音用量以字符计量，优先取上游 `extra_info.usage_characters`；按管理员配置的字符单价（微美元/百万字符，租户费率与成本费率分开）用整数微美元结算。token 字段对语音显式置 NULL 并在页面显示“不适用”，字符数不会混入 token 列；未配置字符单价的模型在触达上游前拒绝，未知用量保持 pending 而非按 0 计费。
- 同一操作标识（`generation_operations`）在保留期内重放返回同一请求与同一音频、不重复调用或计费；保留期外不返回音频、不新建调用，页面提示已过期并引导重新生成。不同输入复用同一标识返回 409。
- SQLite schema 升级到 8：`models.kind` 扩为 `chat|embeddings|video|speech`，新增字符费率、`charge_entries.characters`、`requests.usage_unit/usage_characters`、`speech_syntheses`/`speech_reconciliations` 等，经十二步重建保持既有模型与子表数据守恒；新装即 8，1–7 经显式 `upgrade` 先备份再迁移，`serve` 只接受 8，`backup`/`restore` 版本域同步为 8。
- 音频以 SQLite BLOB 按租户与授权访问，默认保留 24 小时（`--speech-retention`，必须为正），启动时清理过期字节并在运行期周期清理，幂等且不影响请求/账务元数据；数据库文件维持 0600。日志列表/详情/导出新增 `usage_unit`、`usage_characters`、`confirmed_characters`、`voice_id`、`voice_name`、`audio_state`、`retained_until`，导出列顺序保持既有契约。

### 验证入口

- `tests/change-rules.json` 新增 `realprovider-harness` 规则与 `go-tests-realprovider` 组；`make verify-change` 在受控回归成功后，仅当工作区明确提供本次私有配置时，由宿主固定 Connector 运行最少的真实语音用例（一次系统音色查询、一次短文本合成），退出码与脱敏报告写入同一 verification receipt。无私有配置时明确报告 `real_speech.status=not_run`，常规 CI 与其他工作区不受影响，且不会读取、复制或打印私有文件内容。
- `tests/realprovider/realprovider_test.go` 的私有用例复用真实 Go 产品处理器 + 隔离临时 SQLite，比较合成响应、同 Request ID 详情与 `charge_entries` 的字符/费用/成本，报告只写脱敏结构与金额。

## 如何验证

### 复现步骤

1. 构建并启动：`make build`。新安装执行 `bin/model-relay init --data-dir <目录> --key-file <密钥文件>`；已有 schema 7 安装先执行 `bin/model-relay upgrade --data-dir <目录> --key-file <密钥文件> --output <升级前备份.tar>`，再 `bin/model-relay serve --data-dir <目录> --key-file <密钥文件> --listen 127.0.0.1:5544`。
2. 在控制台「供应商与服务」配置 MiniMax 上游，「模型托管」创建 `kind=speech` 模型并填写账号实际可用的远程模型名（不硬编码官方示例），「定价与账单」为该模型配置字符单价，再授权租户与 Key。
3. 打开 `#/speech`：选择 Key 与语音模型，等待服务端返回系统音色（页面显示获取时间），输入合法文本、调整参数后点「生成语音」；用同一 Request ID 对照结果面板与「调用日志」详情，检查字符用量、平台费用、成本与保留状态；下载 MP3 并在保留期内回听。
4. 负向复现：文本留空或输入 10,001 字符、参数越界、选择无权限 Key/模型；受控上游可返回 HTTP 401/429/5xx、业务错误码、坏 hex 或非 MP3，确认返回 JSON 错误、无播放器、无成功记录与费用。

### 固定回归、架构审查与独立验收（同版候选）

候选为工作树摘要 `bdb38e385ae3d4b159f4f1bbe06833ef1c0a973498ffe5c713ad0e486d9f494a`（273 files），固定回归执行前后摘要一致；架构审查候选 commit 与工作树逐字节一致。

| 检查 | 版本/回执 | 实际结果 |
|---|---|---|
| `make verify-change`（tests 执行 29） | receipt `test-results/verification/20261203T015444Z-3273275145/`；base `4fa636b` | `gate_exit=0`、`failed_commands=0`、`source_unchanged=true`、`verify.log` 1,111,380 字节未截断；718 行 `--- PASS`（其中顶层 261 个）、0 行 `--- FAIL`、0 panic；唯一 `--- SKIP` 为与本功能无关的 `TestConsoleClockRecoveryWorker`；同一回执内 `real-speech-private` exit 0 |
| 架构审查（code_review 执行 30） | candidate `e950281675faf5f35b087c383bdca373084ff21a`；base `4fa636b` | `architecture_model_status=no_findings`、`regressions=0`、`baseline_findings=0`、`advisories=0`、`unresolved=0`、exit 0；archcheck `conformant`（snapshot `bda45646…`） |
| 独立验收（qa 执行 31） | [acceptance-report-3.md](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/qa/acceptance-report-3.md) | AC-1～AC-11 全部通过，无未关闭 P0/P1/P2；QA 独立复跑三视口真实 Go 服务旅程、20 个 `TestSpeech*`、结构契约 5/5、前端 3 文件 21 测试、CLI 契约 4/4、受控计费比较 2/2 与错误码；真实语音复用同版回执，未新增计费调用 |

### 语音专项与相邻回归

| 验证 | 实际执行结果 |
|---|---|
| `go test -race -v ./internal/relay`（宿主固定回归） | 20 个顶层 `TestSpeech*` 全部 PASS；权限拒绝矩阵 11 个子例、上游故障矩阵 9 个子例均通过；全包 704.6s exit 0，同时覆盖 chat/SSE、embeddings、video、Playground、Keys、日志、用量、账单与迁移等相邻行为 |
| 语音幂等/隔离/保留 | 同操作标识重放不增调用与费用；保留期外返回同一请求、`audio_state=expired`、音频 410；他租户 404 且无字节；24h 边界、启动与周期清理、重启恢复、清理幂等与账务不变均有持久用例 |
| 组件测试 | `web/tests/speech.test.tsx`、`api.test.ts`、`format.test.ts` 共 3 文件 21 测试 PASS（空目录与失败区分、重试、码点计数、切换清理、迟到响应丢弃、过期提示、费用展示） |
| 迁移与部署契约 | 同版回执中 schema 6/7→8 迁移守恒、显式升级、安装恢复用例 PASS；`cmd/model-relay` 4 个 CLI 契约用例 PASS（新装 8、serve 仅 8、旧 schema 拒绝、备份恢复域 8） |
| 真实 Go 服务浏览器旅程 | QA 执行 31 独立复跑 1280/1440/390 三视口 `console-real-go-ui` 全部 passed：建 speech 模型/授权/字符定价、系统音色与获取时间、16/10000 计数、生成、Request ID、同源试听、MP3 下载、日志详情字符/费用/成本一致、空音色→鉴权失败→重试、上游拒绝不出现播放器 |

日志与摘要：[固定回归复核](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/qa/evidence/exec31-fixed-regression-summary.md)、[架构审查复核](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/qa/evidence/exec31-architecture-summary.md)、[浏览器日志](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/qa/evidence/exec31-browser-console.log)、[语音测试日志](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/qa/evidence/exec31-speech-tests.log)、[结构契约日志](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/qa/evidence/exec31-speech-structure-tests.log)、[实现记录](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/development/implementation.md)。

### 真实 MiniMax 与受控上游（分开记录）

| 类别 | 数据与结果 |
|---|---|
| 真实 MiniMax（同版宿主固定回归 `real-speech-private`，exit 0） | 系统音色查询成功返回 327 个；选用 `male-qn-qingse`（青涩青年音色）；以 `speech-2.8-hd` 合成 32 字符合法测试文本，输出 MP3 65,652 字节、`audio/mpeg`；平台费用 32 微美元、成本 16 微美元（测试费率 1,000,000/500,000 微美元每百万字符）；响应 usage=32、详情 usage=32、confirmed=32、`charge_entries` 1 条字符=32，fee/cost 一致，token 字段 NULL；详情顶层 `fee_status` 为空，费用状态以合成响应与 `charge_entries` 为准。报告不含凭据、上游地址、文本或厂商原文 |
| 受控上游（浏览器与 Go 夹具） | 显式标注 `provider=controlled_http_not_supplier`，只证明产品协议处理；覆盖语音成功、空列表、鉴权失败、HTTP/业务失败、超时、坏 hex 与非 MP3，不替代真实联调 |

真实回执：[exec31-real-speech.md](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/qa/evidence/exec31-real-speech.md)。私有引用仅由单次测试进程静默加载，已排除于截图、HAR、日志、归档与 Git。

### 改动前后

同主题（跟随系统）、同测试数据（受控浏览器旅程的 Team 1280，模型 voice-1280 @ 1.000000 USD/百万字符，系统音色 青涩青年音色 `male-qn-qingse`，16 字符文本）；以下研发交付截图已由独立 QA 执行 31 按当前候选核对。正文以 1280px 同场景前后对照为主，生成结果优先 1280/1440；390px 窄窗口证据见下方 QA 链接。

| 场景 | 改动前（main `4fa636b`，schema 7） | 改动后（当前候选，schema 8） |
|---|---|---|
| 导航与页面入口（1280） | ![改动前：导航无语音合成](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/development/evidence/speech-before-overview-1280.png?raw=true) | ![改动后：导航含语音合成](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/development/evidence/speech-after-overview-1280.png?raw=true) |
| 语音合成表单（1280） | 页面不存在 | ![改动后：表单 1280](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/development/evidence/speech-after-form-1280.png?raw=true) |
| 生成结果（1280） | 页面不存在 | ![改动后：结果 1280](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/development/evidence/speech-after-result-1280.png?raw=true) |
| 生成结果（1440，附加视口） | 页面不存在 | ![改动后：结果 1440](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/development/evidence/speech-after-result-1440.png?raw=true) |

390px 窄窗口（AC-2 证据，不占正文主图）：独立 QA 截图 [表单 390](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/qa/evidence/exec31-speech-form-390.png)、[结果 390](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/qa/evidence/exec31-speech-result-390.png)；三视口运行明细见 [exec31-browser-console.log](https://github.com/big91987/model-relay/blob/workflow/3b656f638c9b1c72f1ce6ca8b727c201/docs/workflow/runs/3b656f638c9b1c72f1ce6ca8b727c201/qa/evidence/exec31-browser-console.log)。

## 说明与限制

- **真实供应商覆盖边界**：本次真实 MiniMax 只执行一次系统音色查询与一次短文本成功合成，未逐一触发供应商侧限流、余额或敏感内容异常，以避免额外计费；这些失败形态由受控故障矩阵覆盖。供应商实收账单未核验，32/16 微美元是平台计费口径。
- **受控上游不是供应商联调**：浏览器与 Go 夹具均为显式标注的测试上游，结论只适用于产品协议、授权、计量、保留与失败处理。
- **未包含公共音频协议**：本期唯一用户入口是控制台「语音合成」页，未新增 `/v1/audio/speech` 等公共端点，既有 `/v1/models`、chat/SSE、embeddings、video 契约保持不变。
- **已知环境限制**：Agent 沙箱禁止 loopback 监听与子进程信号，相关真实 HTTP/CLI 用例只在宿主固定回归执行；本 PR 引用的 `go-relay`、`go-tests-verify`、`go-tests-browser` 与真实语音回执均来自同版宿主执行（exit 0）。
- **私有引用排除**：`test-results/private/minimax-tts.env`（权限 0600，Git 忽略）只由单次测试进程静默加载，未读写回显、未进入截图、日志、归档或 Git。
- **非阻塞观察（P3）**：`verify-change` 的 `cmd-entry` 规则只扩到 `make verify-quick-gates`，不执行 `cmd/model-relay` 包测试；独立 QA 已单独执行并通过 4 个契约用例，建议后续纳入固定选择。
- **待处理**：剩余动作是平台创建 PR、CI 与合入；当前没有 CI 回执或发布动作。供应商异常路径与账单对账留作后续真实运营核对。

## 关联

本次完整交付 Issue #174（批次 #81 第 18 项，接续原需求 #99）；后续第 20–23 项复用本项音频接入、系统音色、音频产物与字符计量能力。

Closes #174

🤖 Generated with [Claude Code](https://claude.com/claude-code)
