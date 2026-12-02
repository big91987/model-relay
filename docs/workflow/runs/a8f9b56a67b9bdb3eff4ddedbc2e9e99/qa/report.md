# Issue #163 独立验收报告：导出全筛选范围的调用明细用于财务对账

- Run：`a8f9b56a67b9bdb3eff4ddedbc2e9e99`；节点 QA；执行 8；日期 2026-12-02。
- 候选：工作分支 `workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99`，基线 main `562c6e24f2a978a6479404e1b99c04161ca21a41`。
- 输入：`../requirements.md`（AC-1～AC-8）、`../design.md`、`../development/implementation.md`、自动化回归回执 `test-results/verification/20261202T103804Z-1905028467`（节点 tests 执行 6）、架构审查回执（节点 code_review 执行 7）。
- 执行 8 结论：验收通过，交人工确认。AC-1～AC-7 均有同版回执或独立实测证据；记录 1 项已说明的 CSV 标识列例外和 2 项证据边界（见 §5）。
- **执行 11 修订：AC-8 不通过。** 复核确认候选把共享 CSV 函数的 `id` 列豁免带到了账单导出，使以 `-` 开头的 `charge_entries.id` / `bill_corrections.id` 从基线的 `'-…` 变为原值，违反「账单导出保持既有行为」。本报告整体结论改为**退回研发**，详见 §9 与 [`billing-export-recheck.md`](billing-export-recheck.md)。

## 1. 验收范围

按需求 AC-1～AC-8 原编号逐条核对，不扩大范围：

1. 导出全量且与页面筛选口径一致；
2. 请求 ID、时间、模型、安全 Key 标识可追溯；
3. 实际/未知用量与 `fee_status` 三态、金额精度；
4. CSV 防公式注入且不含秘密；
5. 角色与租户隔离正反路径；
6. 空结果反馈；
7. 大范围与失败反馈；
8. 复用现有入口并保留相邻行为。

非目标（无界导出、XLSX/异步、新筛选维度、账本规则、账单导出格式）未纳入验收。

## 2. 送审版本一致性

| 检查 | 结果 | 证据 |
| --- | --- | --- |
| 基线 | `562c6e24f2a978a6479404e1b99c04161ca21a41` | prepare 回执；tests 回执 `base_commit` |
| 自动化回归源码 | `source_unchanged=true`、`candidate_unchanged=true`、工作树哈希 `71afe262…` | 回执 `state.json`；回执摘要 `evidence/fixed-regression-receipt-summary.txt` |
| 架构审查版本 | 审查候选 `8679d8d6…` 基于同基线 | code_review 回执 `candidate/base_commit` |
| 审查候选 = 当前候选 | 6 个已跟踪改动文件 `git diff` 为空；7 个未跟踪文档/测试文件与审查候选逐文件 SHA-256 相同 | QA 独立比对（2026-12-02） |
| 回执执行用例 = 当前用例 | 回执中 4 个 `TestConsoleSummariesExport*` PASS；vitest 明确列出 `tests/records-export.test.tsx (6 tests)` | 回执摘要 |

结论：自动化回归、架构审查和本次 QA 针对同一候选版本，未发现版本错配。

## 3. 自动化回归与架构审查复核

### 3.1 固定回归（节点 tests 执行 6，复用原回执）

- 命令：`go run ./tests/verify -change`；回执 `20261202T103804Z-1905028467`；`GATE_END exit=0 failed_commands=0`。
- 选测组：`core`（format-check/vet/build）、`node-react-components`（`make console-test`）、`browser-console-quick`（`go run ./tests/browser -quick`）、`go-relay`（`go test -race ./internal/relay`）。
- 新增 Go 用例：`TestConsoleSummariesExportFullRange`、`FeeStatus`、`SafetyAndScope`、`Feedback` 全部 PASS。
- 前端：21 文件 / 106 用例 PASS，其中 `records-export.test.tsx` 6 例 PASS。
- 真实控制台：`console-real-go-ui`、`console-theme`、`console-faults`、`console-editor-interruption` 在 1280/1440/390 三视口 PASS（in-process production handler + 受控回环上游，非真实供应商）。
- 相邻回归：`TestConsoleRequestIDQueryInProcess`、`TestConsoleSummariesInProcess`、`TestConsoleGovernanceInProcess`、`TestConsolePeopleScopeInProcess`、`TestConsoleAccountingInProcess`（含账单导出）、`TestConsoleActualHTTPQuotaBillingAndSSE` 均 PASS。

说明：固定回执的浏览器套件为 `-quick` 快速旅程，未点击「导出筛选」；完整 J06/J07 导出旅程不在该回执内（研发本地声明通过）。该缺口由本次独立实测的分层证据补足（§4）。

### 3.2 架构审查（节点 code_review 执行 7）

- `exit_code=0`、`advisories=0`、`baseline_findings=0`、`regressions=0`、`unresolved=0`。
- `architecture_model_status=no_findings`、`model_called=true`、`model_batches 1/1`、`source_unchanged=true`、`archcheck exit=0`。
- 结论：模型盘点已完成且无架构发现；不存在「基线盘点未完成」的未决项。改动仍在既有 relay/console 模块内，未新增包边界，`architecture.json` 无需更新。

## 4. 独立实测

独立实测使用隔离临时数据库、受控上游与 in-process 生产 handler，不修改用户数据、不依赖真实供应商。QA 自己的临时测试与日志见 `evidence/`；测试源文件仅作为本次证据归档，未留在产品源码中。

| 编号 | 独立实测内容 | 结果 |
| --- | --- | --- |
| QA-1 | 26+ 条不在独立脚本内重复（复用同版回执）；独立验证页面/接口字段与集合口径 | 见 AC-2/AC-3 |
| QA-2 | 部分未知真实请求：导出 `cost_micro_usd=44`、`fee_micro_usd=14`、`pending=1`、`fee_status=pending`；核对后 `pending=0`、`fee_status=confirmed`、费用 21 / 成本 66、已确认 Token 9/12，逐项等于账本 `charge_entries` 汇总 | PASS（`evidence/go-independent-export.log`） |
| QA-3 | 开发者未分配诊断 Key 导出 0 行；写入 `key_diagnostic_members` 后导出全部本租户行（`X-Export-Rows=1`） | PASS |
| QA-4 | 平台管理员未选租户导出包含另一租户行；选择本租户后不包含另一租户行 | PASS |
| QA-5 | 服务端生成的请求 ID 以 `-` 开头时 CSV 值逐字节保持 `-qa-leading-id`；历史缺失 `alias`/`key_id` 输出空白不补造 | PASS |
| QA-6 | 前端导出 6 例独立重跑：0 行不下载并提示、413 保留筛选、400/503/网络中文提示、正常下载 | PASS（`evidence/react-records-export.log`） |
| QA-7 | `downloadReport` 对 401 触发 `onUnauthorized`、403 触发 `onForbidden` 并抛中文 `ConsoleError`；无 `X-Export-Rows` 时 `rows=null`（账单导出兼容） | PASS（`evidence/react-download-auth.log`） |
| QA-8 | 项目浏览器工具独立运行真实 Go 服务控制台旅程（1280/1440/390） | PASS（全文见 §4.1） |

### 4.1 界面独立验证与截图核对

- 项目浏览器工具（本会话独立执行）在 1280/1440/390 三视口运行 `console-real-go-ui`、`console-theme`、`console-faults`、`console-editor-interruption` 全部 passed，真实 Go 管理后台、受控上游，覆盖调用日志 Request ID 精确查询、空状态与非法时间恢复；390 视口侧栏/布局正常。
- 独立截图（候选代码，本会话运行）：
  - `evidence/qa-console-records-1280.png`：调用日志页，说明区显示新增的「CSV 的 cost_micro_usd / fee_micro_usd 为账本已确认金额…fee_reserved 为保守预留」。
  - `evidence/qa-console-records-390.png`：同一说明在 390 视口完整换行显示，未遮挡操作。
  - `evidence/qa-console-records-empty-390.png`：空筛选列表状态，无伪造行。
- 研发前后截图核对：`before-records-full-id-1280.png` 与 `after-records-full-id-1280.png` 为同页面、同租户、同 Request ID 精确筛选场景；可见差异仅为新增的金额列语义说明，与候选实现一致。两张图的 Request ID/时间不同是夹具每次随机生成所致，不影响场景一致性。
- 边界：研发提供的 `after-records-empty-1280.png` 展示的是列表空状态，不是点击「导出筛选」后的空结果提示；该提示由 QA 独立重跑的 React 用例（`当前筛选条件下无匹配记录，未导出数据`、不创建下载）确认，属证据展示边界，不是实现缺陷。

## 5. 逐条 AC 结论

标注：**[独立]** 本次独立实测；**[回执]** 同版自动化回执复核；**[代码]** 代码/契约核对。

| AC | 结论 | 证据与说明 |
| --- | --- | --- |
| AC-1 全量且与筛选一致 | 通过 | **[回执]** `TestConsoleSummariesExportFullRange`：26 条真实请求，传 `page=2&page_size=5` 仍导出 26 行；CSV 请求 ID 顺序 = 列表逐页并集；`X-Export-Rows` 与列表 `total` 一致；非法时间 400 且无 CSV。**[回执]** 既有 `TestConsoleRequestIDQueryInProcess` 证明导出沿用精确 ID、去首尾空白。时间窗闭区间由共享筛选构造与列表测试覆盖。 |
| AC-2 请求/时间/模型/Key 可追溯 | 通过 | **[回执]** 导出字段与详情逐列比对（time/key_id/alias/state/error_code/duration_ms/tenant_id）；`key_id` 来自请求行，轮换不改变历史值。**[独立]** 请求 ID 逐字节一致（含前导 `-`）；历史缺失 alias/key_id 为空白。**[代码]** CSV 仅含 `key_id`，不含完整 Key/hint/摘要。 |
| AC-3 用量与费用状态 | 通过 | **[独立]** 14/44、`pending=1`、`fee_status=pending`；核对后 21/66、`pending=0`、`confirmed`、已确认 Token 9/12 均等于账本汇总；真实 0 与未知空白由 **[回执]** `FeeStatus` 固定；负数金额原值保留。**[回执]** 表驱动覆盖 legacy/rejected 无受理/无受理终态/started/running/pending/fee_reserved/confirmed。 |
| AC-4 防注入且不含秘密 | 通过（含 1 项已说明例外） | **[回执]** `-A1→'-A1`、`=1+1→'=1+1`；全文不含应用 Key/上游 token/hint；`text/csv; charset=utf-8` + 附件；负数金额不转义。**[独立]** 服务端生成的 `id/key_id/tenant_id` 以 `-` 开头时保持原值（见 §5.1）。 |
| AC-5 角色与租户隔离 | 通过 | **[回执]** 平台全量/指定租户；租户管理员、财务仅本租户；开发者未分配 Key 为 0 行；跨租户 404、非平台缺租户 400、未登录 401，拒绝均为 JSON 无 CSV。**[独立]** 开发者分配 Key 后可见本租户行、撤销后 0 行；平台未选租户含另一租户行、选租户后不含。 |
| AC-6 空结果反馈 | 通过 | **[回执]** 200 仅表头 + `X-Export-Rows: 0`。**[独立]** React 用例确认提示中文、不创建 blob/不点击下载、筛选保留；浏览器空状态截图无伪造行。 |
| AC-7 大范围与失败反馈 | 通过 | **[回执]** 10001 行→413 `export_requires_narrower_filter` 且无 CSV/无行数头；`DROP charge_entries`→503 无 CSV；非法时间 400。**[独立]** React 覆盖 413/400/503/网络中文提示与 413 后筛选保留；`downloadReport` 401/403 走既有会话/权限处理。 |
| AC-8 复用入口与相邻行为 | **不通过（执行 11 修订）** | 导出入口、文件名、列顺序与请求 ID 查询回归仍通过，但账单导出 `id` 列的前导 `'` 转义被共享函数豁免掉：基线 `'-qa-charge-entry` / `'-qa-correction-id`，候选为原值。执行 11 以基线/候选对照实测确认，见 §9 与 [`billing-export-recheck.md`](billing-export-recheck.md)。 |

### 5.1 已说明的实现例外：标识列不做公式前缀中和

- 行为：`writeCSV` 对 `id`、`key_id`、`tenant_id` 三个服务端生成列豁免 `= + - @ Tab CR` 前缀加 `'`；`alias` 等操作者可控列仍完整中和。
- 影响：若请求 ID 以 `-` 开头（base64url 允许），CSV 中保持 `-…` 原值，而不是 `'-…`。
- 接受理由：这三列由 `crypto/rand` 生成、操作者不可控，无法构造 `=cmd|…` 一类可执行公式；若加 `'` 会改变请求 ID/Key 标识，直接违反 AC-2「值与列表/详情一致」和财务逐行对账。QA 独立实测确认 `-qa-leading-id` 原样导出，`alias` 的 `-A1`/`=1+1` 仍被中和。
- 残留风险：与 AC-4「所有文本单元格…中和」的字面表述存在差异；设计文档未单列该例外，研发在 `implementation.md §2.3` 记录。建议人工确认时知悉；不影响本次功能验收。若后续要求严格按字面执行，需要在 AC-2 与 AC-4 之间重新裁定，而不是由实现单方选择。

## 6. 未验与证据边界

- 项目沙箱禁止本机监听，QA 的 Bash 无法启动真实 `serve` 端口；因此导出 HTTP 证据使用 in-process 生产 handler 的独立 Go 用例，浏览器证据使用项目浏览器工具在宿主运行。测试隔离临时目录/端口，不触碰用户数据与真实上游。
- 固定回执的浏览器套件为 `-quick`，未执行完整 J06/J07 导出点击旅程；QA 以「服务端 HTTP 实测 + React 组件实测 + 三视口控制台旅程」分层覆盖同一用户路径，未发现行为差异。
- 真实供应商联调、性能/SLA、无界导出不在本项范围，未验证。
- 研发交付的截图未包含导出空结果提示的浏览器画面；该提示已由独立 React 实测覆盖（见 §4.1）。

## 7. 证据清单

均位于本目录 `qa/evidence/`：

- `fixed-regression-receipt-summary.txt`：固定回归回执 `20261202T103804Z-1905028467` 的脱敏摘录（选测组、阶段结果、新用例 PASS、前端汇总、三视口浏览器结果、源码哈希）。
- `go-independent-export.log`：QA 独立 Go 导出实测（14/44、pending→confirmed、开发者范围、平台范围、标识列、历史空值）。
- `qa-independent-export_test.go.txt`：上述独立用例源文件（仅归档，未留在产品源码）。
- `react-records-export.log`：独立重跑 `web/tests/records-export.test.tsx` 6 例。
- `react-download-auth.log`、`qa-independent-download-auth.test.ts.txt`：独立验证 401/403 会话处理与账单导出 `rows=null` 兼容。
- `qa-console-records-1280.png`、`qa-console-records-390.png`、`qa-console-records-empty-390.png`：本会话真实控制台截图。

## 8. 结论（执行 8）

执行 8 时判定 AC-1～AC-8 均满足需求，建议交人工确认。该结论中的 AC-8 已被执行 11 的账单导出对照复核推翻，整体状态以 §9 为准。

## 9. 执行 11 修订：AC-8 账单导出回归（2026-12-02）

- 复核对象：基线 `562c6e24` 与候选 `8679d8d6`，同一探针在隔离临时树运行（详见 [`billing-export-recheck.md`](billing-export-recheck.md)）。
- 确认：账单导出 `id` 列以 `-` 开头时，基线输出 `'-…`，候选输出原值 `-…`；`request_id` 转义、负数金额、列顺序、文件名和 `Content-Type` 均未变。受影响 ID 由 `randomSecret(16)` 的 base64url 生成，前导 `-` 合法。
- 结论：**AC-8 不通过，执行 8 的 AC-8 通过结论不成立。** AC-1～AC-7 的执行 8 证据仍可复用；本项修复需把标识列豁免限制在调用明细导出，恢复账单导出的基线转义，并新增针对前导 `-` 账单 ID 的回归用例。
- 后续：本候选退回研发；修复后需重新执行固定回归（旧回执 `20261202T103804Z-1905028467` 对应旧候选，不可复用）和独立 QA。
