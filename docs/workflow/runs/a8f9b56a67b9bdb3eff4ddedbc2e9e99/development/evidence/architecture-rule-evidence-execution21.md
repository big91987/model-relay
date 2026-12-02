# 执行 20 架构审查规则核对（执行 21）

- 审查候选：`add55dcb678f6b186a9e1498a5b352b1f9724a1e`；base `562c6e24f2a978a6479404e1b99c04161ca21a41`；mode incremental；`static_regressions=0`、`baseline_findings=0`、`blockers=[]`、`unresolved=0`、`regressions=1`。
- 报告：`harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`；finding check 为内置 `module_responsibilities`。

## 架构声明原文（`architecture.json`，执行 21 工作区未改动，`git diff --quiet -- architecture.json` 通过）

```json
{
  "name": "relay",
  "paths": ["internal/relay/*.go"],
  "allow": []
}
```

同一文件声明的场景要求：

```text
saas_responsibilities:
For rule-rich SaaS capabilities, HTTP adapts requests to application use cases; independent domain packages own business rules, and infrastructure implements operation-level atomic storage. Preserve transactions and avoid forcing rich models on trivial CRUD.
```

内置检查原文（`.harness/archcheck/archcheck/review.py`，版本 0.4.1）：

```text
module_responsibilities: Modules own cohesive responsibilities and expose small explicit interfaces; file names alone do not establish isolation.
```

## 报告原文（逐字节选）

- "The visibility type reportVisibility (C151-C155) lives in console_collection.go, while the export scope duplicates the same fields (C74-C84)."
- "The new rule/persistence code has no separate owning capability boundary, so a changed failure would require either duplicating the join and fee_status logic or coupling to the handler's package."
- "This collapses the report/ledger capability and the HTTP adapter responsibility into one package ..."

## 判定

1. **可验证的具体问题**：`requestLedgerExportScope` 重复 `reportVisibility` 的 `AllTenants/TenantID/DiagnosticUserID` 字段，并复制了租户/开发者可见范围 SQL。已在执行 21 修复：scope 嵌入 `reportVisibility`，导出的 `predicate()` 直接调用 `reportVisibility.predicate()` 后追加导出筛选；字段与谓词各只有一份。
2. **“必须另拆 Go 包”的推断**：当前 `architecture.json` 明确把 `internal/relay/*.go` 归为同一个 `relay` 模块，未声明独立账本/领域包；`tests/change-rules.json` 也无该模块。执行 21 未新增 Go 包、未修改 `architecture.json` 或选测规则，静态检查 `status=conformant`。`saas_responsibilities` 的场景要求与当前模块声明存在张力，但不能据此把报告推断当作已声明事实。
3. **同模块内的归属处理**：导出规则与读模型集中到 `internal/relay/ledger_export.go`，HTTP 适配器只映射与序列化；这是同一 `relay` 模块内的职责归位，沿用仓库既有模式（`video_store.go` + `TestVideoStorageOwnershipContract`）。新增 `TestConsoleSummariesExportOwnershipContract` 只用于阻止规则/投影出现第二份，不主张“以文件名建立模块隔离”。
4. 若后续复审仍以“必须新建 Go 包”为结论，应以本文件与 `architecture.json` 的模块声明为准记录该冲突，不再通过移动文件继续尝试。

## 已执行的核对

- `git diff --quiet -- architecture.json`、`git diff --quiet -- tests/change-rules.json`：均未改动。
- `python3 -I .harness/archcheck/inspect_project.py`：`status=conformant`，snapshot `ac10e6ce…`（`evidence/architecture-static-execution21.log`）。
- 归属契约红测与恢复：`evidence/ownership-contract-mutation-execution21.log`。
- 行为回归：`evidence/architecture-rework-execution21.log`、`evidence/browser-execution21.log`。
