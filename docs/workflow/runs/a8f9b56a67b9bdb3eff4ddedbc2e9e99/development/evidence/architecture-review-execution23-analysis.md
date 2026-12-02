# 执行 24：架构审查（执行 23）逐项核对与边界冲突记录

- 审查回执（节点 code_review，执行 23）：候选 `16ff0ab34593fb3563f737bf4920af76ba7219ef`，base `562c6e24f2a978a6479404e1b99c04161ca21a41`，`exit_code=10`，`review_mode=incremental`，`static_regressions=0`，`baseline_findings=0`，`regressions=5`，`unresolved=0`，`advisories=0`，`source_unchanged=true`，`source_inventory_sha256=455c6bc55b3035726918bdf7b557572c2774e1e7f9b2db0d1a5dfbf4f28f7803`。
- 报告文件：`harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`（脱敏副本：`architecture-disposition-execution23.json`、`architecture-review-execution23.json`）。
- 候选快照：`ac10e6ce7556ff7c2ca50b45ce71a36e6bc784597ad5526bcc16cf8a50f23478`。执行 24 静态检查（`python3 -I .harness/archcheck/inspect_project.py`）返回相同快照 `ac10e6ce…` 且 `status=conformant`（`architecture-static-execution24.log`），说明本轮开始时工作区与审查候选逐字节一致，未夹带未审查改动。
- 本轮未改产品代码：7 个 `TestConsoleSummariesExport*` 用例在候选快照上全部 PASS（`export-focused-execution24.log`）；固定增量回归执行 22 回执 `20261202T132249Z-1995827976`（`exit_code=0`，`source_unchanged=true`）即对同一快照，仍有效。

## 1. 本次改动引入的问题、主干已有问题与证据缺口

| # | check | 报告结论 | 归属判定 | 本轮证据 |
|---|---|---|---|---|
| 0 | `module_responsibilities` | `ledger_export.go` 在同一 package 内“自声明”为导出归属模块，未建立新 Go 包边界，文件命名 + 契约测试不构成隔离。 | 本批改动引入（新文件）；**但要求的修复是新增 Go 包**，当前架构声明与已批准设计均不包含。 | `architecture-disposition-execution23.json` finding 0；`architecture.json` relay 模块原文（见 §2）。 |
| 1 | `dependency_direction` | `requestLedgerExportScope` 嵌入 `reportVisibility` 并调用其 `predicate()`，导出读模型依赖控制台适配器的 SQL 谓词，而非显式可见范围接口。 | 本批改动引入；**该嵌入正是执行 21 对执行 20 可验证问题的修复**。 | 执行 20 报告原文（见 §3）与 `architecture-disposition-execution20.json`。 |
| 2 | `business_rule_ownership` | `fee_status` 定稿规则放在导出读模型旁，应归“拥有收费状态的结算/会计能力”。 | 本批改动引入；**执行 20 曾指同一规则在 `accounting.go` 时“没有独立归属能力”**。 | 执行 20 报告原文（见 §3）。 |
| 3 | `necessary_abstractions` | `requestLedgerExportScope`/`requestLedgerExportResult`/`requestLedgerExport` 是同包 helper，不是受约束的接口边界。 | 本批改动引入；修复同样要求新增包/接口边界。 | finding 3 原文。 |
| 4 | `state_ownership` | 可见范围解析在 handler，导出能力接收该对象；可见范围 owner 在 handler 与 `ledger_export.go` 之间不唯一。 | 本批改动引入；可见范围对象共享是执行 20 重复字段问题的修复结果。 | finding 4 原文；执行 21 §10.1。 |

主干已有问题：无。`baseline_findings=0`，5 项均为 `disposition=new_or_extended`，报告未指出主干同类结构。

仍缺的证据：报告未给出“新增哪个包、放在何路径、如何满足 `architecture.json` 与 `tests/change-rules.json`”的可执行边界，也未说明在同一 Go package 内如何满足其“文件命名不构成隔离”的判据。

## 2. 架构声明原文（本轮未改动，`git diff --quiet -- architecture.json` 通过）

```json
{
  "name": "relay",
  "paths": ["internal/relay/*.go"],
  "allow": []
}
```

已批准设计原文（`design.md` 第 174 行）：

```text
架构：改动都在既有 `relay` / `console-shared` / `console-features` 模块内，不新增包或跨模块依赖，`architecture.json` 无需更新；架构审查节点仍独立核对。
```

内置检查原文（`.harness/archcheck/archcheck/review.py`，工具 0.4.1）：

```text
module_responsibilities: Modules own cohesive responsibilities and expose small explicit interfaces; file names alone do not establish isolation.
```

结论：finding 0 / 3 的修复只能通过新增 Go 包（并同步 `architecture.json`、`tests/change-rules.json` 与设计）实现。这超出本需求边界，且与当前架构声明、已批准设计及用户执行 21 的明确指令冲突，不能把报告推断当作已声明要求执行。

## 3. 执行 20 → 执行 21 → 执行 23 的直接矛盾

执行 20 报告（候选 `add55dcb…`，`module_responsibilities`）原文：

```text
The fee_status business rule (C21-C44) and the whole export read model (C120-C145) are placed in accounting.go under package relay ...
The visibility type reportVisibility (C151-C155) lives in console_collection.go, while the export scope duplicates the same fields (C74-C84).
The new rule/persistence code has no separate owning capability boundary ...
```

执行 21 据此做了两件事：
1. 把规则与读模型集中到 `internal/relay/ledger_export.go`（同一 `relay` 模块内的职责归位）；
2. 让 `requestLedgerExportScope` 嵌入 `reportVisibility` 并复用同一 `predicate()`，消除重复字段与第二份可见范围 SQL。

执行 23 报告对同一份代码给出相反结论：
- finding 0/3：`ledger_export.go` 仍不算边界，必须新包；
- finding 1：嵌入 `reportVisibility` 反而构成适配器依赖；
- finding 2：规则应回到 `accounting.go`（拥有收费状态的结算能力）；
- finding 4：共享可见范围对象导致 owner 不唯一。

即：执行 20 要求的“移出 `accounting.go` + 消除重复”与执行 23 要求的“移回 `accounting.go` + 不要复用可见范围”互相排斥。按用户执行 21 的补充（“如结论仍互相矛盾，留精确版本、规则和原证据，勿以移动文件反复碰运气”），本轮不再移动规则、读模型或可见范围类型，避免在两个审查结论之间来回摆动。

## 4. 本轮实际执行的核对

- `python3 -I .harness/archcheck/inspect_project.py`：`status=conformant`，snapshot `ac10e6ce…`（与审查候选快照一致）。
- `go test -race -count=1 -v -run '^TestConsoleSummariesExport' ./internal/relay`：7/7 PASS（13.236s）。
- `git diff --quiet -- architecture.json tests/change-rules.json`：通过（两者均未改动）。

## 5. 下游所需

- 固定增量回归：执行 22 回执 `20261202T132249Z-1995827976` 对同一快照有效；如需复跑，保持该快照不变。
- 架构复审：若仍以“必须新增 Go 包/不得复用 `reportVisibility`/规则必须回到 `accounting.go`”为结论，请同时给出与 `architecture.json`、`design.md` 第 174 行冲突的裁决，或由用户决定是否扩大架构范围；在同一 `relay` 模块内继续移动文件无法同时满足执行 20 与执行 23 的相反要求。
- 独立 QA：按原 AC 复核行为即可；本轮无行为变化，列/转义/上限/权限/空结果与失败反馈均沿用候选快照。
