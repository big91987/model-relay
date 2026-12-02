# Issue #163 独立验收报告：导出全筛选范围的调用明细用于财务对账

- Run：`a8f9b56a67b9bdb3eff4ddedbc2e9e99`；节点 QA；本次执行 27；日期 2026-12-02。
- 候选：`b02d38a43c3de0c41d75149cd34501488e3801a1`（节点 code_review 执行 26 的候选），基线 main `562c6e24f2a978a6479404e1b99c04161ca21a41`。
- 输入：`../requirements.md`（AC-1～AC-8）、`../design.md`、`../development/implementation.md`、固定回归回执 `20261202T133921Z-1922546920`（节点 tests 执行 25）、架构审查回执（节点 code_review 执行 26）。
- **结论：验收通过，交人工确认。** AC-1～AC-8 均满足；执行 11 退回的 AC-8 账单导出回归已在当前候选上由独立基线与候选对照确认消除（见 §5.8 与 [`billing-export-recheck-exec27.md`](billing-export-recheck-exec27.md) §9）。1 项已说明的标识列例外、1 项模型审查结论前后不一致以及若干证据边界见 §6、§7。

## 1. 验收范围

按需求 AC-1～AC-8 原编号逐条核对，不扩大范围：

1. 导出全量且与页面筛选口径一致；
2. 请求 ID、时间、模型、安全 Key 标识可追溯；
3. 实际/未知用量与 `fee_status` 三态、金额精度；
4. CSV 防公式注入且不含秘密；
5. 角色与租户隔离正反路径；
6. 空结果反馈；
7. 大范围与失败反馈；
8. 复用现有入口并保留相邻行为（含既有账单导出格式）。

非目标（无界导出、XLSX/异步、新筛选维度、账本规则、账单导出格式变更）未纳入验收。

## 2. 送审版本一致性

| 检查 | 结果 | 证据 |
| --- | --- | --- |
| 基线 | `562c6e24f2a978a6479404e1b99c04161ca21a41` | prepare 回执；两个回执的 `base_commit` |
| 当前工作区源码指纹 | `working_tree_sha256=9f2cd5ce…`（248 文件，head 562c6e24） | QA 执行 27 独立运行 `go run ./tests/evidence`（`evidence/source-evidence-exec27.log`） |
| 固定回归版本 | 回执 `20261202T133921Z-1922546920`；`source_before=source_after=9f2cd5ce…`；`source_unchanged=true`、`candidate_unchanged=true` | 节点 tests 执行 25；`evidence/fixed-regression-execution25-summary.txt` |
| 架构审查版本 | 候选 `b02d38a`、base `562c6e24`、`source_unchanged=true`；7 个改动路径、`no_findings`、0 回归；静态快照 `ac10e6ce…`、`archcheck exit=0` | 节点 code_review 执行 26 回执（`evidence/architecture-review-execution26-receipt.txt`）；QA 静态复核（`evidence/architecture-static-exec27.log`） |
| 审查候选 = 工作区 | 7 个已跟踪改动文件 `git diff` 为空；未跟踪 `internal/relay/ledger_export.go`（blob `dd837340…`）与 `web/tests/records-export.test.tsx`（blob `b9c23923…`）与候选提交内容哈希相同 | QA 执行 27 独立比对 |
| 回执执行用例 = 当前用例 | 回执内 7 个 `TestConsoleSummariesExport*` PASS；vitest 21 文件 / 106 用例 PASS（含 `records-export.test.tsx` 6 例） | 回执摘要；§4 |

结论：固定回归、架构审查和本次 QA 针对同一源码内容（`9f2cd5ce…` / 候选快照 `ac10e6ce…`），未发现版本错配；QA 未改产品源码。

## 3. 自动化回归与架构审查复核

### 3.1 固定增量回归（节点 tests 执行 25，复用原回执）

- 命令：`make verify-change` → `go run ./tests/verify -change`；回执 `20261202T133921Z-1922546920`；`GATE_END exit=0 failed_commands=0`。
- 选测组：`core`（format-check/vet/build）、`node-react-components`（`make console-test`）、`browser-console-quick`（`go run ./tests/browser -quick`）、`go-relay`（`go test -race ./internal/relay`，整包 exit 0）。
- 新增 Go 用例：`TestConsoleSummariesExportFullRange`、`Filters`、`FeeStatus`、`SafetyAndScope`、`BillingNeutralization`、`Feedback`、`OwnershipContract` 全部 PASS。
- 前端：21 文件 / 106 用例 PASS，其中 `records-export.test.tsx` 6 例 PASS。
- 真实控制台：`console-real-go-ui` 等套件在 1280/1440/390 三视口 PASS（in-process 生产 handler + 受控回环上游，非真实供应商）。
- 说明：浏览器套件为 `-quick` 快速旅程，未点击「导出筛选」；该段由 §4 的独立 HTTP 探针与 React 实测覆盖（证据边界见 §7）。

### 3.2 架构审查（节点 code_review 执行 26）

- 回执（脱敏摘录 `evidence/architecture-review-execution26-receipt.txt`）：`exit_code=0`、`advisories=0`、`baseline_findings=0`、`regressions=0`、`unresolved=0`、`changed_paths=7`、`source_inventory_sha256=7cbcc01…`。
- `architecture_model_status=no_findings`、`model_called=true`、`model_batches 1/1 complete`、`blockers=[]`、`findings=[]`；`source_unchanged=true`；`archcheck exit=0`。
- QA 静态复核（`evidence/architecture-static-exec27.log`）：`status=conformant`、快照 `ac10e6ce…`（与执行 23/24/26 相同）；`architecture.json` 与 `tests/change-rules.json` 相对基线未改（`git diff --quiet 562c6e24 -- architecture.json tests/change-rules.json` 通过）。改动仍在既有 `relay` 模块内，与已批准设计（`design.md` 第 174 行“不新增包”）一致。
- **模型审查结论前后不一致（记录，不据此判失败）**：执行 23 对候选 `16ff0ab`（候选快照同为 `ac10e6ce…`）给出 5 项 `new_or_extended` finding（要求新增 Go 包、把规则移回 `accounting.go`、反对复用 `reportVisibility`），与执行 20 的要求直接相反；执行 24 未改产品代码并留下逐项矛盾证据（`../development/evidence/architecture-review-execution23-analysis.md`）。执行 26 对同一快照给出 `findings=[]`。同一内容两次模型审查结论相反属于审查模型的不确定性，不是产品缺陷；当前候选以**最新一次**同版回执 `no_findings` + 静态 `conformant` 作为架构结论。精确版本、规则与两轮原文见上述分析文件；若平台要求确定性裁决，需在审批环节知悉，而不是由 QA 通过移动文件改变候选。
- 基线处置：`baseline_findings=0`，无主干既有问题需要豁免。

## 4. 独立实测（执行 27，当前候选）

独立实测使用隔离临时源码树、临时 SQLite 与受控上游/生产 handler，不修改用户数据、不连接真实供应商。临时树、缓存与日志位于工作区 Git 忽略目录 `test-results/qa-recheck/`，最终只归档脱敏日志；未向工作区外写验证文件。

| 编号 | 独立实测内容 | 结果 |
| --- | --- | --- |
| QA-27-1 | 基线 `562c6e24` 与当前候选 `b02d38a` 运行同一账单/明细 CSV 探针（逐字节相同的探针），比较账单导出响应 | 账单 8 行 `PROBE_BILL_*` 全部逐字节相同；`BILL_LINES_IDENTICAL true`（`evidence/billing-probe-baseline-exec27.log`、`billing-probe-candidate-exec27.log`、`billing-export-diff-exec27.log`） |
| QA-27-2 | 独立 Go 验收用例（沿用执行 8 的 QA 探针，在候选树重跑）：部分未知→核对后与账本一致、开发者 Key 分配正反路径、平台全租户/选定租户、前导 `-` 标识原值、历史空值 | PASS：14/44 `pending=1` → 21/66、Token 9/12、`confirmed`；未分配 0 行 → 分配后 1 行；平台全量含他租户、选定后不含；`-qa-leading-id` 原值；历史 alias/key 空白（`evidence/independent-export-exec27.log`） |
| QA-27-3 | 在候选树重跑导出与相邻 Go 用例（9 项） | 全 PASS（`evidence/export-focused-exec27.log`） |
| QA-27-4 | 前端导出 6 例独立重跑 | 6/6 PASS：空结果不下载并提示、413 保留筛选、400/503/网络中文提示、正常下载（`evidence/react-records-export-exec27.log`） |
| QA-27-5 | 项目浏览器工具独立运行真实 Go 服务控制台旅程（1280/1440/390） | 全部 passed；真实 Go 管理后台、受控上游，覆盖调用日志 Request ID 精确查询、空状态与非法时间恢复、390 侧栏布局（`evidence/browser-console-exec27.log`） |
| QA-27-6 | 研发前后截图核对 | `before-records-full-id-1280.png` 与 `after-records-full-id-1280.png` 为同页面、同租户、同 Request ID 精确筛选场景；可见差异仅为说明区新增金额列语义，与候选一致。`after-records-empty-1280.png` 为列表空状态（证据边界见 §7） |
| QA-27-7 | 独立前端探针（临时，位于 `test-results/qa-recheck/`）验证导出拒绝与会话处理：401/403、无 `X-Export-Rows` 的账单导出、`X-Export-Rows: 0` | 4/4 PASS：401→`onUnauthorized`、403→`onForbidden` 且抛对应状态 `ConsoleError`；账单导出保持 file；0 行为 empty（`evidence/qa-independent-download-auth-exec27.log`、`qa-independent-download-auth-exec27.test.tsx.txt`） |

## 5. 逐条 AC 结论

标注：**[独立]** 本次独立实测；**[回执]** 同版自动化回执复核（QA 已确认回执源码指纹与当前候选一致）；**[代码]** 代码/契约核对。

### 5.1 AC-1 导出全量且与筛选口径一致 — 通过

- **[回执]** `TestConsoleSummariesExportFullRange`：26 条真实请求，传 `page=2&page_size=5` 仍导出 26 行；CSV 请求 ID 顺序 = 列表逐页并集（`time DESC, id DESC`）；`X-Export-Rows` 与列表 `total` 一致；非法时间 400 且无 CSV。
- **[回执]** `TestConsoleSummariesExportFilters`：model/key/state/from-to 与粘贴值去空白逐项对照列表 `total`，导出与列表同口径；`LIMIT 10000` 与 413 判定在账本导出读模型内先于取行。
- **[独立]** QA 在候选树重跑以上两项均 PASS（`evidence/export-focused-exec27.log`）。

### 5.2 AC-2 请求 ID、时间、模型、安全 Key 标识可追溯 — 通过

- **[独立]** 明细导出 `id`、`key_id` 以 `-` 开头时逐字节保持原值（`-qa-leading-request` / `-qa-key-id`），可直接与列表/详情及账本行匹配；历史行缺失 `alias`/`key_id` 输出空白，不补造。
- **[回执]** 导出字段 `time/key_id/alias/state/error_code/duration_ms/tenant_id` 与详情逐列比对；`key_id` 来自请求行，轮换不改变历史值。
- **[代码]** CSV 只含 `key_id`（安全标识），不含完整 Key、hint 或摘要。

### 5.3 AC-3 用量与费用状态、金额精度 — 通过

- **[独立]** 部分未知真实请求：导出 `cost_micro_usd=44`、`fee_micro_usd=14`、`pending=1`、`fee_status=pending`；核对后 `pending=0`、`fee_status=confirmed`、费用 21 / 成本 66、已确认 Token 9/12，逐项等于账本 `charge_entries` 汇总。
- **[回执]** `TestConsoleSummariesExportFeeStatus` 表驱动覆盖 legacy/rejected 无受理/无受理终态/started/running/pending/fee_reserved/confirmed；真实 0 输出 `0`、未知输出空白；负数金额原值。

### 5.4 AC-4 CSV 防公式注入且不含秘密 — 通过（含 1 项已说明例外）

- **[独立]** 明细导出中操作者可控字段 `alias=-A1` 仍输出 `'-A1`；账单导出 `request_id` 的 `=`/`-` 前缀仍中和为 `'…`，负数 `-10` 原值。
- **[回执]** `-A1→'-A1`、`=1+1→'=1+1`；全文不含应用 Key/上游 token/hint；`text/csv; charset=utf-8` + 附件。
- **[代码]** 标识列例外只对调用明细导出显式启用（`id`/`key_id`/`tenant_id`），账单导出经 `writeCSV` 传入 `nil`，恢复完整中和。理由与残留风险见 §6。

### 5.5 AC-5 角色与租户隔离 — 通过

- **[独立]** 开发者未分配诊断 Key 导出 0 行；写入 `key_diagnostic_members` 后导出本租户行（`X-Export-Rows=1`）。平台管理员未选租户导出包含另一租户行；选择本租户后不包含。
- **[回执]** 平台全量/指定租户；租户管理员、财务仅本租户；跨租户 404、非平台缺租户 400、未登录 401，拒绝均为 JSON 无 CSV。
- **[独立]** 前端拒绝路径：401 触发 `onUnauthorized`、403 触发 `onForbidden`，均抛对应状态 `ConsoleError`（`evidence/qa-independent-download-auth-exec27.log`）。

### 5.6 AC-6 空结果反馈 — 通过

- **[回执]** 200 仅表头 + `X-Export-Rows: 0`。
- **[独立]** React 用例确认提示「当前筛选条件下无匹配记录，未导出数据」、不创建下载、筛选保留；浏览器空筛选列表无伪造行。

### 5.7 AC-7 大范围与失败反馈 — 通过

- **[回执]** 10001 行 → 413 `export_requires_narrower_filter` 且无 CSV/无行数头；`DROP charge_entries` → 503 无 CSV；非法时间 400。
- **[独立]** React 覆盖 413/400/503/网络四类中文提示，413 后筛选保留；独立前端探针另确认 401/403 走既有会话/权限处理、无 `X-Export-Rows` 的账单导出仍为 file、`X-Export-Rows: 0` 为 empty（`evidence/qa-independent-download-auth-exec27.log`）。

### 5.8 AC-8 复用现有入口并保留相邻行为 — 通过（执行 11 回归已消除）

- **[独立]** 基线/候选账单导出探针：账单 CSV 的状态、`Content-Type`、`Content-Disposition`、表头与 4 条数据行逐字节相同；`charge_entries.id`/`bill_corrections.id`/账单 `request_id` 以 `-` 开头时均为 `'-…`，`=` 前缀为 `'=…`，负数 `-10` 原值，列顺序与文件名不变。
- **[回执]** 新增 `TestConsoleSummariesExportBillingNeutralization` 在同一候选上 PASS：账单 `id`/`request_id` 保持 `'-…`，明细 `id`/`key_id` 保持原值；`TestConsoleAccountingInProcess`（含账单导出）、`TestConsoleRequestIDQueryInProcess` 等相邻用例 PASS。
- **[代码]** 导出入口仍为 `workspace/requests/export`、文件名 `relay-export.csv`、列顺序在既有 19 列末尾追加 `fee_status`；账单导出不携带 `X-Export-Rows`。

## 6. 已说明的实现例外

- **调用明细标识列不做公式前缀中和**：`id`、`key_id`、`tenant_id` 三个服务端生成列在明细导出中保持原值；账单导出与操作者可控列（如 `alias`）仍完整中和。
- 依据：base64url 允许前导 `-`，若加 `'` 会改变请求 ID/Key 标识，违反 AC-2“与列表/详情一致”和财务逐行对账；这些值由 `crypto/rand` 生成，操作者不可控，无法构造可执行公式。
- 边界：与 AC-4“所有文本单元格中和”的字面表述存在差异；研发已在 `implementation.md §2.3` 记录，设计文档未单列。本次独立实测确认明细原值例外与账单中和同时成立；若后续要求严格按字面执行，需在 AC-2 与 AC-4 之间重新裁定，而不是由实现单方选择。

## 7. 未验与证据边界

- 本沙箱禁止本机监听，QA 的 Bash 不能启动真实 `serve` 端口；CSV HTTP 证据使用隔离源码树中的 in-process 生产 handler。项目浏览器工具由宿主运行真实 Go 服务（in-process handler + 受控回环上游）。
- 固定回归的浏览器套件为 `-quick`，未点击「导出筛选」；QA 以“服务端 HTTP 探针 + React 组件实测 + 三视口控制台旅程”分层覆盖同一用户路径。
- 研发交付的 `after-records-empty-1280.png` 展示列表空状态，不是点击「导出筛选」后的空结果提示；该提示由独立 React 用例确认，属证据展示边界，不是实现缺陷。
- 真实供应商联调、性能/SLA、无界导出不在本项范围，未验证。
- 架构模型审查同一快照两次结论相反（执行 23 与执行 26）；本次以最新同版回执 `no_findings` 与静态 `conformant` 为准，矛盾原文已保留，供人工确认知悉。

## 8. 证据清单

均位于本目录 `qa/evidence/`：

- `fixed-regression-execution25-summary.txt`：当前固定回归回执 `20261202T133921Z-1922546920` 的脱敏摘录（源码哈希、选测组、阶段结果、7 个导出用例、vitest 21/106、三视口浏览器）。
- `source-evidence-exec27.log`：QA 独立重算的当前工作区源码指纹（`9f2cd5ce…`）。
- `architecture-review-execution26-receipt.txt`：架构审查执行 26 的平台回执摘录（候选 b02d38a、7 个改动路径、no_findings、0 回归、source_unchanged）。
- `architecture-static-exec27.log`：QA 静态架构复核（conformant、快照 ac10e6ce、两个架构/选测配置未改）。
- `billing-probe-baseline-exec27.log`、`billing-probe-candidate-exec27.log`：基线/当前候选同一账单探针的完整输出。
- `billing-export-diff-exec27.txt`：账单行逐字节相同与明细列差异的对照。
- `independent-export-exec27.log`：独立 Go 验收用例（费用状态、Key 范围、平台范围、标识列、历史空值）。
- `export-focused-exec27.log`：候选树 9 项导出/相邻 Go 用例。
- `react-records-export-exec27.log`：独立重跑前端导出 6 例。
- `qa-independent-download-auth-exec27.log`、`qa-independent-download-auth-exec27.test.tsx.txt`：独立前端探针（401/403、账单导出无行数头、0 行）及源文件（仅归档，未留在产品源码）。
- `browser-console-exec27.log`：项目浏览器工具三视口真实控制台旅程。
- 历史证据（执行 8/11，对应旧候选，仅作沿革）：`go-independent-export.log`、`billing-export-baseline.log`、`billing-export-candidate.log`、`billing-export-diff.txt`、`qa-*.png` 等。

## 9. 沿革与最终结论

- 执行 8 曾判定 AC-1～AC-8 通过；执行 11 以基线/候选对照推翻其中 AC-8（共享写函数把标识列豁免带到了账单导出），候选退回研发。
- 研发执行 12 把豁免收窄为调用明细显式选项，恢复账单 `writeCSV` 基线转义，并新增 HTTP 级回归用例；后续执行 15/18/21 的架构归位未改变 CSV 列、转义、上限、权限或文案。
- 本次执行 27 在当前候选 `b02d38a`（源码 `9f2cd5ce…`）上独立复核：AC-1～AC-8 全部满足，执行 11 的账单回归已消除；固定回归与架构审查均为同版且通过。
- **最终结论：验收通过，交人工确认。** 待人工确认的事项：§6 的明细标识列例外、§7 的架构模型审查结论不一致，以及待合并的产品 PR。
