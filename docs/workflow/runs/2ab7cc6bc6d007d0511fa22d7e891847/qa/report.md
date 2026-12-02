# 独立验收报告：用量页筛选范围费用合计（Issue #165）

- Run：`2ab7cc6bc6d007d0511fa22d7e891847`；节点 QA；执行 11；日期 2026-12-02。
- 结论：**通过**。本次候选满足 AC-1～AC-6；未发现需研发处理的缺陷。建议交人工确认。
- 候选：base/head `774f9783903440e7bae13901cb8ee05dad7e31c5`；架构审查候选 `48b69e405393d76e10aa7ecdd872c03ac1c6e2ff`。
- 证据边界：受控 HTTP 上游只证明协议与账务口径，不是真实供应商证据；未访问用户配置、数据或生产部署。

## 1. 版本与回执一致性（同版核对）

| 项 | 结果 |
|---|---|
| 固定增量回归（tests 执行 9） | 实际执行，非复用；`base_commit=774f978…`、`mode=executed`；`source_unchanged=true`；change-diff 列出的 8 个修改文件与 6 个未跟踪文件与当前 `git status` 完全一致。 |
| 架构审查（code_review 执行 10） | 候选 `48b69e4`，base `774f978`；`exit_code=0`、`archcheck=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`architecture_model_status=no_findings`、`source_unchanged=true`。 |
| 代码同版 | 架构候选树中 8 个受审/改动文件的 blob 与当前工作区逐一相同（含 `ledger_export.go`、`console_reports.go`、`console_summaries_test.go`、`usage.tsx`、architecture 文档、3 个浏览器夹具文件）；`web/tests/usage-summary.test.tsx` 候选 blob `b58ef7b…` 与工作区一致。 |
| 架构发现处置 | 执行 8 已按 3 条 finding（业务规则归属、抽象必要性、SaaS 职责）收敛为单一 `requestLedgerUsage` / `requestLedgerSettlementProjection`；执行 10 复核未再发现回归或未决项。 |

固定回归实际选组（以回执为准）：`core`、`go-tests-browser`、`node-frontend`、`node-react-components`、`browser-console-quick`、`go-relay`，共 6 组，`GATE_END exit=0 failed_commands=0`。设计预期的 `go-relay-reports` 与 `browser-console-one-width` 被规则收敛：完整 `go-relay` 覆盖全部 relay 子组，`browser-console-quick` 覆盖 390/1280/1440 三视口。回执日志中 4 个新增 Go 用例各出现 1 次且 `--- PASS`，浏览器三视口均 `result=passed`。

## 2. 独立实测（QA 本轮亲自执行）

| 验证 | 命令/入口 | 结果 |
|---|---|---|
| Go 范围合计、边界、状态、权限、失败、归属契约 | `go test -count=1 ./internal/relay -run '^(TestConsoleSummariesUsageTotals.*\|TestConsoleSummariesExportOwnershipContract)$' -v` | 5 项 PASS（独立执行）。证据 `evidence/go-usage-totals.log`。 |
| 逐 alias 与 CSV/账本对账（独立补充用例，overlay 方式运行、不改候选源码） | `go test -overlay=… -run '^TestQAUsagePerAliasReconciliation$'` | PASS。断言：每个 alias 行的请求数/费用/成本/待确认/预留 = 同筛选 CSV 分组聚合；`sum(items)` = `totals` 五项；三类状态计数 = CSV `fee_status` 行数；零费用 = `not_charged` + 已定稿费用 0；totals = CSV 精确和 = 直接 `charge_entries` 求和；窗口外记录不进入任何一侧；`9007199254741007` 微美元逐项精确。证据 `evidence/go-per-alias-reconciliation.log`、`evidence/qa-per-alias-reconciliation_test.go.txt`。 |
| React 组件 | `vitest run web/tests/usage-summary.test.tsx` | 5/5 PASS（独立执行）。证据 `evidence/vitest-usage-summary.log`。 |
| 真实 Go 服务浏览器 1440 | 项目浏览器工具 `console` 套件 1440 | `console-real-go-ui`、`console-faults`、`console-theme`、`console-editor-interruption` 全部 passed，含 `usage-summary*` 阶段。证据 `evidence/browser-1440.log`、`evidence/after-usage-summary-1440.png`。 |
| 真实 Go 服务浏览器 390 | 项目浏览器工具 `console` 套件 390 | 全部 passed；390 汇总区可见、无横向溢出。证据 `evidence/browser-390.log`、`evidence/after-usage-summary-390.png`。 |
| 研发前后截图核对 | 读取 PNG 比对 | `before/after-usage-summary-390.png` 与独立运行产物的 sha256 相同（`156d51d5…` / `2b000aa6…`）；同租户、同夹具、同 390 视口，差异仅为新增「筛选范围费用合计」卡，表格与分页未变，与基线/候选/场景相符。 |

QA 独立读取 1440 页面核对：顶部显示「共 26 条请求」「已确认租户费合计 9007199254.762203 USD」「已确认供应商成本合计 0.002311 USD」「保守预留 0.000777 USD」「已定稿 23 · 待确认/未知 1 · 未计费 2」「其中真实零费用 3 条」及待确认非最终提示。可见第 1 组 25 行费用合计 0.021210 USD，而页面合计包含第 2 组的 `9007199254.762193 USD`，直接证明合计覆盖完整筛选范围而非当前可见行；逐行金额与合计精确相加一致。

## 3. 按验收条件

| AC | 结果 | 证据与说明 |
|---|---|---|
| AC-1 UTC 口径、起止边界、时区显示 | 通过（独立实测 + 同版回执复核） | Go 边界用例独立 PASS：起止相等计入、±1 秒排除、只填一端、`+08:00` 等价、首尾空白去除并回显 `applied_time`、非法时间 400。浏览器独立 1440/390：`2026-09-01T00:00:00Z`–`23:59:59Z` 得 25 条、费用 0.021210 USD，窗口外 >2^53 记录被排除；只填起点显示「截止 未设置」；页面固定显示「UTC，起止均包含」，不做本地时区换算。 |
| AC-2 全量聚合与翻页/搜索稳定 | 通过（独立实测 + 同版回执复核） | Go：`page=2&page_size=5` 不改变合计，`sum(items)=totals`。QA overlay：五项逐项相等。React：26 组翻到第 2 组、搜索子集、清空后汇总文本与「共 26 条请求」不变。浏览器 1440/390：翻页与搜索前后汇总文本完全相同；截图证明合计包含未显示的下一组金额。导出上限 413 与空导出提示由既有导出用例覆盖且本次同版全量回归 PASS。 |
| AC-3 已确认、真实零费用、未知/待确认可辨 | 通过（独立实测 + 同版回执复核） | Go：6 条夹具得 3/2/1 状态、零费用 2、`legacy_pending` 未解决记待确认、计数之和 = 请求数。QA overlay：状态计数与零费用定义逐项对 CSV。React：待确认提示与「本范围已确认真实零费用」分支、空态不出现 0 金额。浏览器：23/1/2、零费用 3、待确认提示可见；待确认行费用只显示已确认部分。 |
| AC-4 与账本及调用明细导出逐项对账（含精度） | 通过（独立实测） | QA overlay 证明逐 alias、总计、状态三类与 CSV 及 `charge_entries` 精确对账，`9007199254741007` 微美元无浮点误差；Go 用例另证 `9007199254741005` 以十进制字符串返回、`usage/export` 同一 CSV 列与行集。浏览器显示 `9007199254740993` 微美元为 `9007199254.762203 USD`。CSV 列、`fee_status`、10,000 行上限与 413 契约未变。 |
| AC-5 角色与租户隔离正反路径 | 通过（独立实测） | Go scope 用例独立 PASS：平台全部租户 2 条/7 微美元、选定租户 1 条/3；租户管理员与财务各自 1 条/3，跨租户 404；开发者未分配诊断 Key 合计 0，跨租户 404；非平台缺租户 400；匿名 401；拒绝响应为 JSON 且不含其他租户数字。合计复用 `reportVisibility` 谓词，与明细/导出同源（归属契约用例钉死）。财务只读沿用既有角色权限，本次未新增写路径。 |
| AC-6 无数据、越权、读取失败与恢复 | 通过（独立实测 + 同版回执复核） | Go：空范围返回 0 请求且不虚构费用；非法时间 400；`DROP TABLE charge_entries` 后 503 `storage_unavailable` JSON。React：非法时间后筛选表单保留可编辑、修正后恢复；空态与真实零费用分别呈现；切租户旧合计不再显示且请求携带新租户。浏览器：非法时间显示「读取失败：时间筛选无效」、输入保留、修正后恢复；390 无横向溢出。导出失败只在导出提示层处理，不重置已加载合计（`exportData` 仅提示，页面数据状态独立；沿用既有语义）。 |

## 4. 缺陷、未验与说明

- 未发现功能缺陷或需研发返工的问题。
- 未验（超出本项证据边界）：真实供应商联调、生产部署与吞吐；符合需求 R11。
- 说明：用量路由的越权契约沿用既有设计，跨租户为 404、非平台缺租户为 400、未登录 401，本路径不存在独立的 403 分支；与需求 R9 列出的错误码集合一致，未因本项改变。
- 说明：导出失败不影响页面合计未新增专门浏览器用例，依据为 `exportData` 失败仅触发提示、页面数据读取状态独立，以及既有导出失败/空结果用例；不影响本次 AC 判断。

## 5. 交付物

- 报告：`docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/qa/report.md`
- 独立证据目录：`docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/qa/evidence/`
  - `after-usage-summary-1440.png`、`after-usage-summary-390.png`（QA 本轮运行）
  - `browser-1440.log`、`browser-390.log`（脱敏纯文本）
  - `go-usage-totals.log`、`go-per-alias-reconciliation.log`、`qa-per-alias-reconciliation_test.go.txt`
  - `vitest-usage-summary.log`（已去除本机路径）
