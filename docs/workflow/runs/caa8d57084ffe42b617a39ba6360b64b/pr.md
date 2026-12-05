# 【产品修复】纠正聊天请求在调用日志中的操作类型

普通聊天请求此前会被共享调用日志投影统一标成语音合成，管理员或财务按完整 Request ID 排查、对账时，会把一笔 Token 调用误读成语音操作。现在同一笔聊天在列表、详情和 CSV 导出中都显示「Token 请求」/`token_request`、`tokens` 计量且不带语音字段；语音请求继续保留各自操作类型、音色来源与字符口径，金额、`fee_status`、待核对与预留保持原样。

本 PR 完整交付 Issue #191；关联 #163（全范围调用明细导出），本单只纠正操作类型投影，不关闭 #163。

## 改了什么

### 用户可见

- **调用日志列表**：在「状态」后新增「操作类型」列。聊天/Token 行显示「Token 请求」；同步语音、后台长文本、声音复刻、音色设计分别显示「语音合成」「后台长文本配音」「声音复刻（创建音色）」「音色设计（创建音色）」。未知值显示「未知（原值）」，缺失显示「未知」。
- **单请求详情**：通用事实树以同一标签表显示「操作类型」，不再直接暴露原始 `operation_type=speech_synthesis`；聊天详情不出现 `voice_id`、`voice_source`、`audio_state`、`speech_params`。
- **CSV 导出**：新增稳定机器列 `operation_type`，值为 `token_request` 或既有四个 `speech_*`，与列表项和详情 JSON 逐字一致；列位置在 `retained_until` 与 `fee_status` 之间，`fee_status` 仍为末列。
- **计量单位与费用**：聊天行 `usage_unit=tokens`，Token 列适用；语音行 `usage_unit=characters`，字符列适用、Token 列显示「不适用」。金额、`fee_status`、`pending`、`fee_reserved` 未改，确认零费用与待核实费用继续区分。
- **精确 ID 与可见范围**：完整 ID、带首尾空白 ID、未知 ID、跨租户与未分配 Key 的既有语义不变。

### 后端投影

- **单一分类权威**：`internal/relay/speech_store.go` 的 `enrichSpeechRows` 仍是列表、详情、导出唯一的组合点。派生顺序改为：先取 `requests.usage_unit`；非 `characters` 行写 `token_request`；仅命中 `speech_syntheses` 的行写 `speech_synthesis`；后台长文本、复刻创建、设计创建继续由各自能力 enricher 覆写为对应类型。
- **不再污染聊天行**：去掉对全部请求行无条件写 `operation_type=speech_synthesis` 与 `confirmed_characters=0` 的逻辑。非字符行不再携带确认字符；`characters` 行保留确认字符缺省，再由能力 enricher 覆盖为权威合计。
- **异常保护**：`characters` 行若未命中任何语音能力表，不写 `operation_type`，界面显示「未知」、CSV 留空，不回落成 Token 请求，也不猜测语音类型。
- **只读修复**：无 INSERT/UPDATE/DELETE，无 schema、迁移或回填；`requests`、`admissions`、`charge_entries`、`legacy_pending` 与账单均未被改写。
- **文档**：`docs/engineering/console-architecture.md` 补充 `operation_type` 派生规则、中性值与 CSV 列契约。

### 测试

- `internal/relay/console_operation_type_test.go` 新增 `TestConsoleOperationTypeProjection`：同一安装内经真实产品入口产生聊天（非流式 + SSE）、同步合成、后台长文本、复刻创建、设计创建，并插入一条无语音能力表的历史聊天行与一条异常字符行；对每个精确 ID 对照列表、详情、单 ID CSV 的类型/单位/用量/金额/`pending`/预留，断言聊天行无语音字段、语音行保留类型与来源，读取前后账本行数与金额汇总不变。
- `internal/relay/console_request_id_query_test.go` 扩展 `requestIDQueryScenario`：真实网关普通、SSE、多尝试与最终失败请求在列表和详情均为 `token_request`/`tokens`、无语音字段；单 ID 导出 `operation_type=token_request` 且 `fee_status` 为末列；保留精确 ID、空白、未知、跨租户与组合筛选断言。
- `web/tests/records-operation-type.test.tsx` 与 `web/tests/format.test.ts`：列表/详情中文标签、未知值保留、聊天详情无语音字段。
- 浏览器 `tests/browser/console.mjs`、`journeys.mjs`、`console-visual.mjs`：真实 Go 服务 records 旅程断言聊天行与详情显示「Token 请求」且无语音字段；CSV 按列名断言 `operation_type=token_request` 与末列 `fee_status`；列清单同步新增「操作类型」。

## 如何验证

### 复现步骤

1. 用项目固定入口启动服务与受控上游，各发起一笔普通聊天（可含 SSE）与一笔语音请求，记录各自完整 Request ID。
2. 进入「调用日志」，在 Request ID 框粘贴完整 ID → 筛选：列表该行的「操作类型」应为「Token 请求」或对应语音标签，计量列按单位适用。
3. 点该行「详情 / 核对」：操作类型显示同一标签；聊天详情不出现 `voice_id`、`voice_source`、`audio_state`、`speech_params`。
4. 同一筛选点「导出筛选」：解析 CSV 的 `operation_type` 列，应与列表、详情同为机器值，`fee_status` 为最后一列；对照金额、`pending`、`fee_reserved` 与列表/详情一致。
5. 宿主执行项目固定入口 `make verify-change`；本 Run 的实际回执见下表。

### 实际执行结果

| 检查 | 版本 / 回执 | 实际结果 | 证据 |
| --- | --- | --- | --- |
| 固定回归 `make verify-change` | 基线 HEAD `1a7dce999829f6f65160acab1fd07d1e927a753e`；工作树 314 文件、`working_tree_sha256=ec1f63e79d901c6f82b68549263212c7410c37bd7845505b94580e7ce1068bfe`；回执 `20261205T085019Z-4112616035` | gate exit 0；5 组全部 exit 0（core、node-frontend、node-react-components、browser-console-quick、go-relay）；`source_unchanged=true`。go-relay 原始 `-v` 日志 812 条 `--- PASS`（345 条顶层 + 467 条子用例/嵌套）、0 条 `--- FAIL`、1 条 SKIP（`TestConsoleClockRecoveryWorker`，子进程专用入口）；node-frontend 70/70 通过；console-test 29 文件 / 198 测试通过；quick 在 1280/1440/390 均 `passed`（受控上游）；错误码覆盖 133 个 | [固定回归摘录](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/qa/exec-8/evidence/verify-change-receipt-excerpt.log) |
| 正式架构审查 | code_review 执行 7；候选 `e331cae0799b44fbd2672447184fdf062c6184cc`，base `1a7dce9` | exit 0；findings / regressions / advisories / unresolved / baseline_findings 均为 0；`architecture_model_status=no_findings`；`model_called=true`；`source_unchanged=true` | [QA 报告 §2](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/qa/exec-8/acceptance-report.md) |
| 独立 QA 复核 | qa 执行 8；同一候选（HEAD `1a7dce9` + 工作树；审查候选 `e331cae` 内容一致） | 结论 **Go**，AC-1～AC-6 全部通过，P0/P1/P2 缺陷 0。独立执行 `go test -race` 4 个定向用例 PASS（14.665s）；`make console-test` 29 文件 / 198 测试通过；1280 真实 Go 服务 `console-real-go-ui` 旅程 `passed`（109.7s，含新增记录列表/详情断言） | [验收报告](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/qa/exec-8/acceptance-report.md) · [定向日志](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/qa/exec-8/evidence/go-projection-race.log) · [前端日志](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/qa/exec-8/evidence/console-test.log) · [浏览器日志](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/qa/exec-8/evidence/browser-mcp-1280.log) |

验收项核对（均以同一候选的实际回执为准）：

| 验收项 | 结果 | 依据 |
| --- | --- | --- |
| AC-1 聊天在列表、详情、导出显示真实类型 | 通过 | 聊天（非流式 + SSE）三处均为 `token_request`/`tokens`，无语音字段；列表/详情显示「Token 请求」 |
| AC-2 语音类型、来源、单位与费用保持 | 通过 | 四个语音类型与 `voice_source` 保持，`usage_unit=characters`，确认字符正确 |
| AC-3 同一 Request ID 三视图逐笔一致 | 通过 | 8 个精确 ID 的类型/单位/用量/金额/`fee_status`/`pending`/预留逐笔相等，单 ID 导出各 1 行 |
| AC-4 零费用与待核实继续区分 | 通过 | `confirmed`/`not_charged` 与 `pending` 精确断言；读取前后账本行数与金额不变 |
| AC-5 精确 ID、历史行与可见范围不变 | 通过 | 完整/空白 ID 命中 1 行；前缀/未知/跨租户为空/404；无回填的历史聊天行读为 `token_request` |
| AC-6 固定回归、真实旅程与独立 QA | 通过 | `make verify-change` exit 0；真实 Go 服务旅程 `passed`；独立 QA 结论 Go |

### 改动前后

同场景、同视口的前后截图（研发交付，独立 QA 已核对）：

| 场景 | 改动前：基线 `1a7dce9`（缺陷：聊天被标成语音合成） | 改动后：当前候选 |
| --- | --- | --- |
| 调用日志列表 1280px | ![改动前列表](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/development/evidence/before-records-list-1280.png?raw=true) | ![改动后列表](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/development/evidence/after-records-list-1280.png?raw=true) |
| 调用日志详情 1280px | ![改动前详情](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/development/evidence/before-records-detail-1280.png?raw=true) | ![改动后详情](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/development/evidence/after-records-detail-1280.png?raw=true) |

- **版本**：改前为基线 `1a7dce999829f6f65160acab1fd07d1e927a753e`（暂存本轮改动后构建），改后为当前候选（工作树 `ec1f63e7…`）；schema 12，console build `console-controlled-verification`。
- **视口与主题**：1280 × 900；控制台「跟随系统」（Chromium 解析为浅色）。
- **测试数据**：受控回环上游（`controlled_http_not_supplier`，非真实供应商）、租户 Team 1280、模型 `model-1280`、隔离临时库与临时端口；前后为同一 records 场景的两次运行，因此 Request ID 不同，提示词与响应均为受控测试字符串，截图不含凭据或完整 Key。
- **观察点**：改前列表没有「操作类型」列，详情直接显示原始 `operation_type = speech_synthesis`；改后列表与详情均显示「操作类型 = Token 请求」。

QA 在 1280 真实 Go 服务上另存的独立截图：

| 场景 | 截图 |
| --- | --- |
| 完整 Request ID 精确筛选 | ![QA 完整 ID](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/qa/exec-8/evidence/records-full-id-1280.png?raw=true) |
| 单请求详情（操作类型 = Token 请求） | ![QA 详情](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/qa/exec-8/evidence/records-detail-1280.png?raw=true) |
| 带首尾空白 Request ID 仍精确命中 | ![QA 空白 ID](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/qa/exec-8/evidence/records-padded-1280.png?raw=true) |
| 前缀/未知 ID 为空状态 | ![QA 空结果](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/qa/exec-8/evidence/records-prefix-empty-1280.png?raw=true) |
| 后台长文本语音行（类型与「不适用」保留） | ![QA 后台语音](https://github.com/big91987/model-relay/blob/workflow/caa8d57084ffe42b617a39ba6360b64b/docs/workflow/runs/caa8d57084ffe42b617a39ba6360b64b/qa/exec-8/evidence/speech-async-ledger-1280.png?raw=true) |

## 说明与限制

- **CSV 位置契约**：`operation_type` 插在 `retained_until` 与 `fee_status` 之间，`fee_status` 仍为末列；按列名解析的消费者不受影响，按位置解析的消费者会看到末列后移。既有列名、语义与顺序未改。
- **历史 chat/embeddings 的中性回退**：`requests` 不持久化请求时端点能力，历史行无法从现有账本可靠区分聊天与嵌入，因此统一显示中性的「Token 请求」。要逐笔区分需在受理时持久化请求时能力，属独立变更。
- **异常数据**：`usage_unit=characters` 但未命中任何语音能力表的行显示「未知」、CSV 留空，不伪装成 Token 或某个语音类型，也不写 0。
- **未在 QA 会话重跑监听型用例**：QA 沙箱禁止本地监听，`TestConsole*ActualHTTP` 未在 QA 会话重跑；同候选宿主固定回归已实际执行并通过（`TestConsoleRequestIDQueryActualHTTP` PASS 15.56s）。
- **390/1440 未由 QA 单独重跑**：同候选固定回归 quick 已在 1280/1440/390 全部 `passed`；新增列为表格横向滚动内列。
- **真实供应商未执行**：`REAL_*` 各组均为 `not_run/private_config_absent`；本轮非目标，不构成供应商验证结论。
- **G112 样例缺失**：任务材料提到的 `ledger-sample.json` 未随材料提供；以「无写路径 diff + 读取前后账本不变量 + 费用状态回归」替代外部修复前快照。
- **语音来源架构调整**：按任务要求单独复核，不在本期结论内。
- **待处理**：本 PR 需正式评审与合并；PR 创建不代表验证通过或已合入。合并后关闭 #191，#163 保持开放。

Closes #191

🤖 Generated with [Claude Code](https://claude.com/claude-code)
