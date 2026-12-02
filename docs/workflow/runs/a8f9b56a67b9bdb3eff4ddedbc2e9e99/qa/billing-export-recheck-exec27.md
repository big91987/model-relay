# Issue #163 独立验收复核：账单导出标识列转义（执行 11）

- Run：`a8f9b56a67b9bdb3eff4ddedbc2e9e99`；节点 QA；执行 11；日期 2026-12-02。
- 基线：main `562c6e24f2a978a6479404e1b99c04161ca21a41`。
- 候选：`8679d8d6dbf170e60f8669190f4a7bfb3d1913b6`（架构审查同版候选；6 个已跟踪产品改动文件与当前工作树一致，未跟踪 `web/tests/records-export.test.tsx` 的 SHA-256 在工作树与候选提交中均为 `f6008d36…`）。
- 触发：report 执行 10 的交付前退回说明；AC-8 要求既有账单导出保持原行为。
- **结论：确认发生行为变化。原 QA 执行 8 的 AC-8「通过」结论不成立；本候选退回研发。** 其余 AC 沿用执行 8 的同版证据，本次未重跑完整套件。

## 1. 待核问题

候选在共享 `writeCSVWithMetadata` 内按列名豁免 `id` / `key_id` / `tenant_id` 的前导危险字符处理（`internal/relay/console_collection.go:129`）。账单导出仍经 `writeCSV` 调用同一函数（`internal/relay/billing.go:142`），且以 `id` 列输出 `charge_entries.id` 与 `bill_corrections.id`。两类 ID 在生产中由 `randomSecret(16)` 生成（`internal/relay/accounting.go:444`、`internal/relay/legacy_accounting.go:131`、`internal/relay/billing.go:196`），编码为 `base64.RawURLEncoding`（`internal/relay/security.go:25`），前导 `-` 合法。

本复核回答：候选是否把账单导出中以 `-` 开头的 `id` 从基线的 `'-…` 改成原值，以及 `request_id` 转义、负数金额、列顺序和文件名是否仍保持一致。

## 2. 方法

1. 用 `git archive` 在任务工作区的 Git 忽略目录 `test-results/qa-recheck/` 下分别导出基线 `562c6e24`（`baseline/`）与候选 `8679d8d6`（`candidate/`）两棵独立源码树，不切换当前任务工作区版本，也未改动产品源码；临时数据库、`GOCACHE`、`GOTMPDIR` 与 `TMPDIR` 均指向该目录内，未向工作区外写验证文件。
2. 两棵树放入同一份 QA 探针测试（归档源见 `evidence/billing-export-probe_test.go.txt`），使用项目既有 `governedInstallation` 夹具创建临时 SQLite、租户、管理员请求会话。
3. 探针在临时库中构造受控账本数据：
   - `charge_entries.id = -qa-charge-entry`、`-qa-detail-charge`；
   - `bill_corrections.id = -qa-correction-id`；
   - 账单请求的 `request_id = =qa-formula-request`，账单 `id = -qa-bill-id`；
   - 负数调整 `amount = -10`；
   - 调用明细请求 `id = -qa-leading-request`、`key_id = -qa-key-id`、`alias = -A1`。
4. 通过 in-process 生产 handler 调用 `GET /admin/api/bills/{id}/export?tenant=…` 与 `GET /admin/api/workspace/requests/export?tenant=…&request_id=…`，原样打印响应头与 CSV 字节。
5. 命令（两棵树各执行一次，`GOCACHE`/`GOTMPDIR`/`TMPDIR` 均指向 `test-results/qa-recheck/`）：
   ```
   go test -run TestQABillingExportProbe -count=1 -v -timeout=300s ./internal/relay
   ```
   未绑定监听端口；临时 SQLite 在 `t.TempDir()`（即 `test-results/qa-recheck/tmp`）内；未触碰用户数据或真实上游。
6. 在该约束下复跑一次，结果与首次一致；`test-results/qa-recheck/` 为 Git 忽略目录，最终只把脱敏日志与探针源复制到 `qa/evidence/`，不归档数据库或缓存。

说明：受控 ID 直接写入临时库，仅为构造边界值；没有修改任何既有数据库记录来让测试通过，也没有改产品源码或断言。

## 3. 实测结果

基线（`562c6e24`）账单导出 `bills/-qa-bill-id/export`：

```
PROBE_BILL_LINE "kind,id,period,request_id,ordinal,cost_micro_usd,fee_micro_usd,reason,evidence"
PROBE_BILL_LINE "adjustment,'-qa-correction-id,2026-09,'-qa-bill-id,,,-10,controlled credit,platform-admin"
PROBE_BILL_LINE "usage,'-qa-charge-entry,2026-09,'=qa-formula-request,1,44,14,controlled,controlled"
PROBE_BILL_LINE "usage,'-qa-detail-charge,2026-09,'-qa-leading-request,1,10,5,controlled,controlled"
PROBE_BILL_LINE "usage,qa-plain-charge,2026-09,'=qa-formula-request,2,1,1,controlled,controlled"
```

候选（`8679d8d6`）同一请求：

```
PROBE_BILL_LINE "kind,id,period,request_id,ordinal,cost_micro_usd,fee_micro_usd,reason,evidence"
PROBE_BILL_LINE "adjustment,-qa-correction-id,2026-09,'-qa-bill-id,,,-10,controlled credit,platform-admin"
PROBE_BILL_LINE "usage,-qa-charge-entry,2026-09,'=qa-formula-request,1,44,14,controlled,controlled"
PROBE_BILL_LINE "usage,-qa-detail-charge,2026-09,'-qa-leading-request,1,10,5,controlled,controlled"
PROBE_BILL_LINE "usage,qa-plain-charge,2026-09,'=qa-formula-request,2,1,1,controlled,controlled"
```

逐项对照：

| 检查项 | 基线 `562c6e24` | 候选 `8679d8d6` | 结论 |
| --- | --- | --- | --- |
| 账单导出 `id`（`charge_entries.id` 以 `-` 开头） | `'-qa-charge-entry` | `-qa-charge-entry` | **变化** |
| 账单导出 `id`（`bill_corrections.id` 以 `-` 开头） | `'-qa-correction-id` | `-qa-correction-id` | **变化** |
| 账单导出 `request_id`（以 `=` 开头） | `'=qa-formula-request` | `'=qa-formula-request` | 未变 |
| 账单导出 `request_id`（以 `-` 开头） | `'-qa-bill-id` / `'-qa-leading-request` | 同左 | 未变 |
| 负数调整 `fee_micro_usd` | `-10` | `-10` | 未变 |
| 列名与顺序 | `kind,id,period,request_id,ordinal,cost_micro_usd,fee_micro_usd,reason,evidence` | 同左 | 未变 |
| `Content-Type` / `Content-Disposition` | `text/csv; charset=utf-8` / `attachment; filename=relay-export.csv` | 同左 | 未变 |
| 调用明细 `id` / `key_id`（以 `-` 开头） | `'-qa-leading-request` / `'-qa-key-id` | `-qa-leading-request` / `-qa-key-id` | 候选按已说明例外保持原值 |
| 调用明细 `alias`（`-A1`，操作者文本） | `'-A1` | `'-A1` | 未变（仍中和） |

候选调用明细导出在既有 19 列后新增 `fee_status`（本项预期功能），与本复核的账单问题无关。

注：两棵树各自新建临时租户，调用明细行里的 `tenant_id` 随机值不同，不是行为差异；账单导出差异文件只保留不含租户 ID 的 `PROBE_BILL_*` 行。

## 4. 影响判断

- **只有在 ID 以 `-` 开头时才触发**。生产 ID 使用 base64url（64 字符字母表），单个 ID 前导 `-` 的概率约 1/64（≈1.6%）；一张包含较多 `charge_entries` 或调整分录的账单，出现受影响行的概率随行数上升。因此这是可实际观察到的、间歇性的账单 CSV 差异，而不是纯理论边界。
- 基线的前导 `'` 是既有 CSV 公式中和规则的一部分。候选让账单导出的 `id` 单元格以 `-` 开头，表格软件会把它当公式/表达式解析（例如显示 `#NAME?`），既改变了对账可见值，也削弱了账单导出原有的 CSV 安全处理。服务端生成 ID 不能被操作者构造恶意 `=cmd|…` 公式，但这不改变「既有账单导出行为被改变」的事实。
- 路由盘点：当前代码只有 `bills/{id}/export`（`internal/relay/billing.go:136-142`）与 `tenants/{tenant}/bills` JSON 列表（`internal/relay/billing.go:19`）；**不存在按 period 的 `bills/export` 路由**。前端「导出周期完整账单」走 `bills/{bill_id}/export`（`web/src/features/billing.tsx:67`）。因此账单导出的受影响面就是这一条 CSV 路由。

## 5. 自动化覆盖缺口

- 候选新增的 `TestConsoleSummariesExport*` 只覆盖调用明细导出；受控 `charge_entries.id` 形如 `<请求ID>-charge-<序号>`，不以 `-` 开头。
- 既有 `TestConsoleActualHTTPQuotaBillingAndSSE` 对账单导出只断言包含 `usage` 与请求 ID，未断言 `id` 列的首字符转义。
- 因此固定回归可以保持绿色，而账单导出转义已经变化。原固定回归回执 `20261202T103804Z-1905028467` 针对旧候选，修复后不能复用。

## 6. 处置要求（交回研发）

1. 把标识列豁免从共享 `writeCSVWithMetadata` 移出，恢复 `writeCSV` 的基线转义；只允许调用明细导出显式传入豁免列集合（例如新的函数参数或明细导出专用包装），账单导出默认不豁免。
2. 增加回归用例：在临时库构造 `charge_entries.id` 与 `bill_corrections.id` 以 `-` 开头的账单，断言 `bills/{id}/export` 的 `id` 单元格为 `'-…`；同时断言调用明细导出的 `id`/`key_id` 仍逐字节原样、`request_id` 与负数金额规则不变。
3. 修复后重新执行原固定回归（`make verify-change`）并重新走独立 QA。当前回归回执与架构审查回执均针对旧候选，不可作为修复后候选的发布依据。
4. 按项目流程更新 `pr.md` 的账单导出结论与证据表，再提交人工确认。

## 7. 证据边界与未验

- 使用 in-process 生产 handler 与临时 SQLite；未绑定真实监听端口，不能替代固定回归或宿主监听验证。
- 受控 ID 是直接写入临时库的边界值；ID 的生成算法与字母表已按源码核对，但本实验未依赖随机生成恰好出现前导 `-`。
- 未连接真实供应商；本复核只针对 CSV 转义与既有账单导出契约，不评价性能、SLA 或无界导出。
- 未重跑完整回归、前端套件或三视口控制台旅程；这些沿用执行 8 的同版证据，且不能抵消本项 AC-8 失败。

## 8. 证据清单

均位于 `qa/evidence/`：

- `billing-export-baseline.log`、`billing-export-candidate.log`：两棵树完整探针输出（脱敏纯文本，无本机路径或凭据）。
- `billing-export-baseline.probe.txt`、`billing-export-candidate.probe.txt`：仅探针结果行。
- `billing-export-diff.txt`：账单导出行的基线/候选差异（只含 `PROBE_BILL_*`，不含随机租户 ID）。
- `billing-export-probe_test.go.txt`：本次探针源文件，仅归档，未留在产品源码。

## 9. 执行 27 复核（当前候选 b02d38a）：账单导出已恢复基线行为

- 触发：report 执行 10 的交付前退回说明；本轮需在当前候选上独立确认 AC-8 的账单 CSV 兼容性，而不只是重读研发的新用例。
- 版本：基线 `562c6e24f2a978a6479404e1b99c04161ca21a41`；候选 `b02d38a43c3de0c41d75149cd34501488e3801a1`（节点 code_review 执行 26 的候选，与当前工作区产品源码逐文件一致；QA 另以 `go run ./tests/evidence` 得到工作树 `9f2cd5ce…`，与固定回归执行 25 回执相同）。
- 方法：沿用执行 11 的同一探针（`evidence/billing-export-probe_test.go.txt`，逐字节未改），在两棵隔离源码树上运行：
  - 基线树 `test-results/qa-recheck/baseline`（`git archive 562c6e24`，沿用执行 11）；
  - 当前候选树 `test-results/qa-recheck/candidate-exec27`（`git archive b02d38a`，本轮新建）。
  - 两棵树均在 `test-results/qa-recheck/` 内运行，`GOCACHE`/`GOTMPDIR` 指向该目录；未切换或修改任务工作区版本，未向工作区外写文件，未绑定监听端口，临时 SQLite 位于 `t.TempDir()`。
  - 命令：`go test -run '^TestQABillingExportProbe$' -count=1 -v -timeout=300s ./internal/relay`
- 结果（日志 `evidence/billing-probe-baseline-exec27.log`、`evidence/billing-probe-candidate-exec27.log`，对照 `evidence/billing-export-diff-exec27.txt`）：
  - 账单导出全部 8 行 `PROBE_BILL_*`（状态、`Content-Type`、`Content-Disposition`、表头、4 条数据行）基线与候选逐字节相同；`BILL_LINES_IDENTICAL true`。
  - `charge_entries.id`、`bill_corrections.id`、账单 `request_id` 以 `-` 开头时均保持 `'-…`；`request_id` 的 `=` 前缀保持 `'=…`；负数调整 `-10` 原值；列顺序与文件名不变。
  - 调用明细导出保持已说明例外：`id=-qa-leading-request`、`key_id=-qa-key-id` 原值，`alias=-A1` 仍为 `'-A1`；并如本项功能预期新增 `fee_status` 列。
- 结论：执行 11 指出的账单导出回归在当前候选上**已消除**；AC-8 的既有账单导出契约恢复，且调用明细的标识列例外与新增 `fee_status` 同时成立。研发新增的 `TestConsoleSummariesExportBillingNeutralization` 在同一候选上 PASS（`evidence/export-focused-exec27.log`），与本独立探针结论一致。
