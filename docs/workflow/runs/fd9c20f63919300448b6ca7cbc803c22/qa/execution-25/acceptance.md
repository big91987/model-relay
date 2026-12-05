# 独立验收交接修复（执行 25）：库增长后网关持续负载降速（Issue #192）

- Run：`fd9c20f63919300448b6ca7cbc803c22`；节点 qa；执行 25；日期 2026-12-05
- 候选：HEAD `5705dc909500756e73bc5f637fdf055c70631ba7` + 工作树改动；代码审查候选 `2a7298f`
- **结论：Go（验收通过），沿用执行 23 的独立验收判定。** 本轮只修复交接 artifacts 列表，不改变产品结论、不重跑浏览器、Go 或六臂。

## 1. 本轮变更范围

- 执行 24 的 `qa_check` 以 exit 10 拒绝上一次交接：artifacts 中的 `harness-output/…`、`test-results/…` 不在本任务文档目录。
- 本轮不改源码、不改原回执、不重跑测试；只把 artifacts 改为 `docs/workflow/runs/fd9c20f63919300448b6ca7cbc803c22/qa/` 下已存在、可发布的文件，并把 `harness-output/`、`test-results/`、原始 JSONL 改为**引用 + sha256**（见 `evidence/qa-reference-hashes.txt`），不复制大文件。

## 2. 引用的原判定（同版）

| 来源 | 事实 | 文件 |
|---|---|---|
| QA 执行 23 | 独立验收 **Go**；AC-1～AC-8 全部有一致证据，无 P0/P1/P2，无未验的强制 AC | `qa/execution-23/acceptance.md` |
| 固定回归（tests 执行 21） | `make verify-change`：base `5705dc9`、`source_unchanged=true`、exit 0、387 个顶层 PASS / 0 FAIL；`GATE_END exit=0 failed_commands=0`、`CLEAN_END gate_exit=0` | `test-results/verification/20261205T134109Z-811493136/`（引用，sha256 见哈希清单） |
| 架构审查（code_review 执行 22） | base `5705dc9`、candidate `2a7298f`、regressions/advisories/baseline_findings/unresolved 均 0、`no_findings`、`source_unchanged=true`、`archcheck=0` | `harness-output/review.json`、`architecture-disposition.json`（引用） |
| 版本绑定（QA 23 执行） | 宿主 perf snapshot 的 **726 个 source_files** 与当前工作树逐一 sha256 相同；代码审查候选 **6891 个 blob** 与工作树逐一相同；baseline/optimized 回执文件哈希与 snapshot 绑定全部匹配；5 个夹具哈希一致 | `qa/execution-23/evidence/qa-version-consistency.txt` |

## 3. 验收结论摘要（QA 23，原样引用）

- AC-2 同版宿主回执（`test-results/host-issue192-teobillz`，exit 0、398.311 s）：六臂成功率 100%；网关中位成功吞吐 **77.27%**（逐轮 77.27% / 82.28% / 77.02%，均 ≥70%）；P95 增量 **22.933 / 20.318 / 24.784 ms**（中位 22.933 ≤100）；第 3 轮较第 1 轮 −0.25pp、+1.85 ms；6 个原始 JSONL 复算 mean/P50/P95 与回执一致（全部 200、无重复 request_id）。改前基线同夹具 11.75%、461.69 ms、逐轮 66.22→45.90→36.97。详见 `qa/execution-23/evidence/qa-threshold-recompute.txt`、`qa-raw-sample-recompute.txt`。
- AC-1 阶段剖析与查询计划、AC-3 热路径计划、AC-4 万级精确查询/隔离/账务、AC-5 迁移守恒、AC-6 固定入口、AC-7 等待/降级、AC-8 精确时钟/分钟边界的逐项证据与结论见 `qa/execution-23/acceptance.md` §2 及其 evidence 目录。
- 界面无产品变化（`visual_evidence=not_applicable`）；QA 23 用项目浏览器工具在三视口跑通既有旅程（`qa/execution-23/evidence/qa-browser-3widths.txt`）。

## 4. 外部原始文件与哈希

`harness-output/`、`test-results/`（含两份宿主 snapshot/receipt/逐轮数据/阶段与 CPU 剖析/计划、固定回归 state 与 verify.log）以及 6 个原始 JSONL 只作引用，保留在原路径，未移动、未复制到任务文档。全部引用的 sha256 与字节数见 `evidence/qa-reference-hashes.txt`；原始 JSONL 的哈希同时记录在 `test-results/host-issue192-teobillz/raw-samples-sha256.json`（自身 sha256 `92f6b7e5…`）。

## 5. 边界

- QA 沙箱禁止本地监听，六臂由宿主真实执行，QA 读取原回执并复算门槛与逐请求分布；未申请提权。
- 真实供应商 **Not Run**（受控 50 ms 夹具只证明产品行为）。
- 无阻塞项；修复交接列表后按平台流程继续批准与发布。

## 6. 本轮产物

- `qa/execution-25/acceptance.md`（本说明）
- `qa/execution-25/evidence/qa-reference-hashes.txt`（外部原始文件引用与 sha256）
- `qa/execution-23/acceptance.md` 及 `qa/execution-23/evidence/` 下的原始验收证据（同版，原样保留）
