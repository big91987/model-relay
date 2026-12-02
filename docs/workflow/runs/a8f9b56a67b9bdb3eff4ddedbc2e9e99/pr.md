# 【产品功能】导出全筛选范围的调用明细用于财务对账

此前调用日志已有 CSV 导出，但费用未知的请求会和真实零费用一样显示为 0，空结果会下载一个只有表头的文件，413/400/503 等失败也只给一句笼统提示，财务无法据此判断费用是否定稿。现在平台管理员、租户管理员和财务观察者可以按租户权限、时间、模型、Key、状态或 Request ID 筛选后，导出当前范围内的全部匹配行（不受页码影响，上限沿用 10,000 行），逐行核对请求 ID、时间、模型、安全 Key 标识、原始/已确认用量、金额与 `fee_status`；空结果、超上限和失败分别给出中文反馈，失败不会产生空文件或截断文件。

Closes #163

> **状态：QA 执行 27 验收通过；本 Run 的人工确认步骤按任务选项自动继续，合并前仍需人工审阅。** 执行 11 曾确认账单导出 `id` 列前导 `'` 转义回归并退回研发；研发执行 12 将标识列豁免收窄为调用明细导出显式选项、恢复账单 `writeCSV` 基线转义并新增 `TestConsoleSummariesExportBillingNeutralization`。QA 执行 27 以基线 `562c6e24` 与当前候选 `b02d38a` 同探针对照，确认账单导出行逐字节一致（`'-…` 保留），明细标识列原值例外仍成立。固定回归 `20261202T133921Z-1922546920` 与架构审查执行 26 均为同版且通过。独立结论见 [report-exec27.md](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/report-exec27.md) 与 [billing-export-recheck-exec27.md](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/billing-export-recheck-exec27.md) §9。

关联 [#163](https://github.com/big91987/model-relay/issues/163)，承接 [#93](https://github.com/big91987/model-relay/issues/93)、批次 #81 第 12 项；本 PR 完整交付 #163。需求与设计依据：[requirements.md](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/requirements.md)、[design.md](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/design.md)。

## 改了什么

### 导出内容与费用口径

- 继续复用 `GET /admin/api/workspace/requests/export` 与调用日志页「导出筛选」按钮，路由、文件名 `relay-export.csv`、10,000 行上限和现有 19 列位置不变，末尾新增 `fee_status` 列。
- `fee_status` 取值稳定为 `confirmed` / `pending` / `not_charged`。推导优先级：未解决的历史待核对 > 拒绝且无受理/派发 > 无受理的其他终态 > 在途（`started`/`running`）> `pending>0` 或 `fee_reserved>0` > `confirmed`；拒绝但已有受理并结算的请求为 `confirmed`、费用 0。
- `cost_micro_usd` / `fee_micro_usd` 保持原名与整数微美元精度，语义固定为该请求 `charge_entries` 已确认汇总；`pending` 行的金额只代表已确认部分，`fee_reserved` 是保守预留，不是实际费用。原始用量未知仍为空白，上游真实返回 0 仍为 `0`。
- 导出改为单条聚合 SQL 一次取回已确认 Token、成本/费用、未核对历史、受理记录与运行状态，删除导出路径的逐行查询；列表、详情和用量分析的 SQL 未改。
- 成功响应新增 `X-Export-Rows`（本次写入的数据行数，与行集同一快照）；0 行仍返回 200 + 仅表头 CSV，前端据此提示且不创建下载。

### 反馈与 CSV 安全

- `writeCSV` 改为先在内存完整生成并检查编码错误，成功后再写响应；编码失败返回 503 JSON，不再可能产生「表头 + JSON」或截断文件。账单导出共用该函数且不携带 `X-Export-Rows`；`writeCSV` 默认不豁免任何列，账单导出 `id`/`request_id` 保持基线 `'…` 转义（QA 执行 27 对照确认）。
- CSV 只含安全 `key_id`，不包含完整应用 Key、hint、摘要、上游凭据、会话 Cookie、加密密钥或提示词/补全内容。
- 文本单元格继续按 `= + - @`、Tab、CR 危险前缀加前导 `'`，合法负数金额保持原值；操作者可控的 `alias` 等字段完整中和。调用明细导出中服务端生成的 `id` / `key_id` / `tenant_id` 按已说明例外不做前导 `'` 中和；该例外仅由调用明细导出显式启用，账单导出不受影响，见「说明与限制」。
- 前端统一文件响应处理：非 2xx 解析 `error.code` 并复用 `error-codes.ts` 中文映射，401/403 走既有会话/权限处理，网络失败提示「下载失败，请检查网络连接后重试」；超上限、非法时间、存储失败和空结果均给中文反馈，失败不丢失已应用筛选。

### 测试

- `internal/relay/console_summaries_test.go` 新增 7 个顶层用例：`TestConsoleSummariesExportFullRange`、`Filters`、`FeeStatus`、`SafetyAndScope`、`BillingNeutralization`、`Feedback`、`OwnershipContract`，覆盖 AC-1～AC-8 的服务端行为；其中 `BillingNeutralization` 固定账单 `'-…` 与明细标识列原值的边界。
- `web/tests/records-export.test.tsx` 新增 6 个用例：空结果不下载并提示、413/400/503/网络中文映射、413 后筛选保留、正常下载。
- 未改路由、筛选语义、权限模型、账本写入、数据库 schema、错误码词典或账单导出格式；`architecture.json` 与 `tests/change-rules.json` 未改。

## 如何验证

### 复现步骤

1. 在候选分支启动真实 Go 服务，以平台管理员登录，进入「调用日志」。
2. 组合租户、公共模型、Key、终态、时间或 Request ID 筛选，使匹配记录超过一页（例如 26 条）并翻到第 2 页，点击「导出筛选」。确认 `relay-export.csv` 数据行数等于列表 `total`、请求 ID 集合等于逐页列表并集、顺序为 `time DESC, id DESC`，且传入 `page` / `page_size` 不缩小导出范围。
3. 构造一次上游部分尝试未知的请求并导出，确认 `cost_micro_usd=44`、`fee_micro_usd=14`、`pending=1`、`fee_status=pending`；完成核对后再导出，确认 `pending=0`、`fee_status=confirmed`、金额变为 21/66 且与账本逐项一致。
4. 用 0 匹配的筛选点击导出，确认提示「当前筛选条件下无匹配记录，未导出数据」且不下载文件；再用超过 10,000 条匹配的筛选，确认返回 413 与「数据过多，请缩小筛选范围后再导出」，筛选保留。
5. 分别以租户管理员、财务观察者、开发者导出，确认只含本租户或已分配诊断 Key 的行；跨租户 404、非平台缺租户 400、未登录 401，拒绝响应为 JSON 而非 CSV。
6. 在仓库根目录运行固定增量回归 `make verify-change`，并核对架构审查与独立 QA 报告。

### 实际执行结果（同版候选）

被验版本：基线 main `562c6e24f2a978a6479404e1b99c04161ca21a41`，候选 `b02d38a43c3de0c41d75149cd34501488e3801a1`，候选工作树 `working_tree_sha256=9f2cd5ceeb8365c9162fab23c783e3e4b9109f709f4a719da5639de92811ca67`（files=248，Go 1.27.4）。

| 门禁 | 回执 / 证据 | 结果 |
| --- | --- | --- |
| 固定增量回归 | [tests 执行 25 回执摘要](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/evidence/fixed-regression-execution25-summary.txt)；回执 `20261202T133921Z-1922546920`，日志未截断 | **exit 0**，`GATE_END failed_commands=0`；`source_unchanged=true`、`candidate_unchanged=true`、`clean_start_measured=true`；源码指纹 `9f2cd5ce…` 与 QA 重算一致 |
| 选测组 core | `make format-check`、`make vet`、`make build` | 3 项均 exit 0 |
| 选测组 node-react-components | `make console-test` | **21 个测试文件 / 106 个用例通过**；其中 `records-export.test.tsx` 6 例通过 |
| 选测组 browser-console-quick | `go run ./tests/browser -quick` | 1280 / 1440 / 390 三视口的 `console-real-go-ui`、`console-theme`、`console-faults`、`console-editor-interruption` 全部 passed；`console-real-go-ui` 覆盖请求 ID 精确查询、空状态与非法时间恢复；`provider=controlled_http_not_supplier` |
| 选测组 go-relay | `go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4` | exit 0，`ok model-relay/internal/relay 586.234s`；7 个新增导出用例均 PASS，未出现失败行 |
| 架构审查 | code_review 执行 26，候选 `b02d38a`，基线 `562c6e24` | **exit 0**；`architecture_model_status=no_findings`、`advisories=0`、`baseline_findings=0`、`regressions=0`、`unresolved=0`、`model_called=true`、`model_batches 1/1`、`source_unchanged=true`、`archcheck exit=0`；候选快照 `ac10e6ce…` |
| 独立 QA | qa 执行 27，[验收报告](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/report-exec27.md)；[账单导出复核](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/billing-export-recheck-exec27.md) §9 | **AC-1～AC-8 通过**；账单导出行与基线逐字节一致（`'-…` 保留），明细标识列原值例外与新增 `fee_status` 同时成立 |

QA 执行 27 在当前候选 `b02d38a`（源码 `9f2cd5ce…`）上重跑独立探针与前端用例（日志后缀 `exec27`）：

- 部分未知行导出 `cost_micro_usd=44`、`fee_micro_usd=14`、`pending=1`、`fee_status=pending`；核对后 `pending=0`、`fee_status=confirmed`，金额 21/66、已确认 Token 9/12 逐项等于账本 `charge_entries` 汇总（[日志](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/evidence/independent-export-exec27.log)）。
- 开发者未分配诊断 Key 导出 0 行，写入分配后可见本租户行；平台管理员未选租户包含另一租户行，选租户后不包含。
- 以 `-` 开头的服务端请求 ID 逐字节保留，历史缺失 `alias` / `key_id` 输出空白不补造。
- 0 行不下载并提示；413/400/503/网络均有中文提示，413 后筛选保留；401/403 走既有会话/权限处理。前端 6 例独立重跑通过（[日志](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/evidence/react-records-export-exec27.log)），401/403 另有独立探针（[日志](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/evidence/qa-independent-download-auth-exec27.log)）。
- 账单导出与基线逐字节对照：8 行 `PROBE_BILL_*` 完全一致，`'-…` 前缀保留（[对照](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/evidence/billing-export-diff-exec27.txt)）。
- 真实控制台 1280 / 1440 / 390 三视口独立运行 passed，截图见下方「改动前后」。

测试数量口径：以上按回执明确列出的顶层用例、测试文件与视口计数；`go test -v` 的子测试和重复日志行不重复计入。原始回执日志未截断，摘要只摘录已执行命令与结果。

## 改动前后

截图均为真实 Go 服务 + 受控测试上游（临时 SQLite，旅程自建租户/模型/Key），主题「跟随系统」实际渲染浅色。研发前后图为 1280×900，同一管理员会话、租户 `Team 1280`、公共模型 `model-1280`、Request ID 精确筛选场景；改动前为基线 `562c6e24` 构建，改动后为候选工作树 `9f2cd5ce…`。旅程每次随机生成请求 ID，故前后图的 Request ID 不同（改动前 `5ZWoRIMXzR1jwIADskci6Q`，改动后 `ubsNcC4aAeKJGwBEPEMmcw`），场景与数据口径一致。

| 场景 | 改动前（基线 `562c6e24`，研发交接，1280） | 改动后（候选，研发交接，1280） | 独立 QA 同场景复核（1280） |
| --- | --- | --- | --- |
| 调用日志页说明区与筛选 | ![改动前：说明区只有 Token 口径一句](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/development/evidence/before-records-full-id-1280.png?raw=true) | ![改动后：新增 CSV 金额列与 fee_status/fee_reserved 语义说明](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/development/evidence/after-records-full-id-1280.png?raw=true) | ![独立 QA：同一说明区与 Request ID 精确筛选](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/evidence/qa-console-records-1280.png?raw=true) |

窄屏与空状态（候选）：

| 场景 | 截图 | 说明 |
| --- | --- | --- |
| 390 视口调用日志与说明换行 | ![QA 390：说明完整换行、操作未被遮挡](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/evidence/qa-console-records-390.png?raw=true) | 独立 QA 真实服务旅程，390×1052，Team 390 租户下 Request ID 精确查询 |
| 空筛选列表状态（独立 QA） | ![QA 390：空筛选提示、无伪造行](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/evidence/qa-console-records-empty-390.png?raw=true) | 390×1034；列表空状态提示「未找到该 Request ID 对应的请求」，无伪造行 |
| 空筛选列表状态（研发交接，1280） | ![研发交接：空筛选列表状态](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/development/evidence/after-records-empty-1280.png?raw=true) | 该图为列表空状态，不是点击「导出筛选」后的空结果提示；导出提示由独立 React 用例覆盖（见「说明与限制」） |

## 说明与限制

- **账单导出回归（QA 执行 11 发现，执行 27 确认已修复）**：标识列豁免已改为调用明细导出显式参数；`internal/relay/billing.go` 的账单导出经 `writeCSV` 传入 `nil`，`charge_entries.id` / `bill_corrections.id` / `request_id` 以 `-` 开头时恢复基线 `'-…`。QA 以基线 `562c6e24` 与当前候选 `b02d38a` 同探针对照，账单 CSV 状态、头、表头与 4 条数据行逐字节一致；详细证据见 [billing-export-recheck-exec27.md §9](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/qa/billing-export-recheck-exec27.md)。
- **固定回归的浏览器套件为 `-quick`**：该回执未点击「导出筛选」，完整 J06/J07 导出点击旅程不在回执内；QA 以「服务端 HTTP 实测 + React 组件实测 + 三视口控制台旅程」分层覆盖同一用户路径，未发现行为差异。
- **空结果导出提示的截图边界**：研发交付的空状态截图为列表空状态，不是导出提示；该提示由 QA 独立重跑的 React 用例确认（中文提示且不创建下载），属证据展示边界，不是实现缺陷。
- **本机监听限制**：研发会话所在沙箱禁止本地 TCP 监听，固定回归由自动化节点在宿主执行；QA 的独立 HTTP 证据使用 in-process 生产 handler，不替代固定回归，也不表述为真实监听端口验证。
- **受控测试上游，不是真实供应商**：所有浏览器与 HTTP 成功证据来自明确标注的隔离回环测试上游（`provider=controlled_http_not_supplier`），不代表真实供应商集成。真实供应商联调未在本项范围，未验证。
- **范围边界**：10,000 行上限、复用的导出入口和既有筛选/权限语义不变；无界导出、XLSX/异步导出、新增筛选维度、账本计算规则与账单导出格式不在本项范围。性能/SLA 未作承诺。

## 待确认事项

当前状态：功能实现、固定增量回归、架构审查与独立 QA 已完成；**QA 执行 27 判定 AC-1～AC-8 通过**；本 Run 的人工确认步骤按任务选项自动继续，PR 创建与合并仍需人工审阅。真实供应商联调与性能/SLA 未验。

- **明细标识列例外的人工确认**：调用明细导出中 `id` / `key_id` / `tenant_id` 不做前导 `'` 中和，以保持与列表/详情逐字节一致、便于财务按请求 ID 对账。QA 已独立确认 `-qa-leading-id` 原样导出，并记录本项与 AC-4「所有文本单元格中和」字面表述的差异为已说明例外；实现记录见 [implementation.md §2.3](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/development/implementation.md)。该例外仅适用于调用明细导出，账单导出已由 QA 对照确认为基线行为。
- **架构模型审查结论不一致（记录）**：执行 23 与执行 26 对同一候选快照 `ac10e6ce…` 给出相反的模型结论；最新执行 26 为 `no_findings`、`baseline_findings=0`、`regressions=0`，静态 `conformant`；`architecture.json` 与 `tests/change-rules.json` 未改，设计与 `architecture.json` 均不要求新增包。精确版本与两轮原文见 [architecture-review-execution23-analysis.md](https://github.com/big91987/model-relay/blob/workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99/docs/workflow/runs/a8f9b56a67b9bdb3eff4ddedbc2e9e99/development/evidence/architecture-review-execution23-analysis.md)；如审批要求确定性裁决，请在该环节知悉。
- **PR 与合并**：本 PR 由平台连接器创建，创建不代表已合入或已部署；合入前需核对最新 main 与同版证据（基线 `562c6e24`、候选 `b02d38a`、工作树 `9f2cd5ce…`）。若 main 前移，需重新执行 `make verify-change` 与架构审查。
- **真实供应商与性能**：真实供应商联调、吞吐/SLA、无界导出尚未执行，按上述范围边界留待后续独立任务。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
