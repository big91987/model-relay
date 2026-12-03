# 架构审查回执复核（QA 执行 21）

## 本次回执（code_review 执行 20）

- `harness-output/review.json`：exit 0
- base：`4fa636bc54aedffe5795f421e320f30bda75dde1`
- candidate：`5ba41d19d8f168dc9cc5b8882410c5f61e1e3a03`（Local immutable review candidate，父提交为基线）
- `review_mode=incremental`，`changed_paths=38`，`source_unchanged=true`
- `architecture_model_status=no_findings`；`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`
- `model_called=true`，`model_batches=1/1`；`tool_exit_codes.archcheck=0`
- `architecture-disposition.json`：`findings=[]`、`static_regressions=0`、`candidate_snapshot=321eb65858dc2d6bf3f57c362b386620baa22234af020ac26c1a075d9570c877`

## QA 同版与基线处置核对

- QA 对候选 commit 的全部 6,360 个文件执行 `git hash-object` 与工作树逐字节比较：0 不一致、0 缺失；候选即当前候选
- QA 重跑 `python3 -I .harness/archcheck/inspect_project.py`：`conformant`，snapshot
  `321eb65858dc2d6bf3f57c362b386620baa22234af020ac26c1a075d9570c877`，与回执 `candidate_snapshot` 相同
- 执行 17 提出的 3 条 finding 已据原始报告处置并各自补了持久回归，本轮复审 0 findings：
  - F1 业务规则归属：`accounting.go::reservationFee` 为唯一预留金额规则，token `admitWith` 与字符 `admitCharacterReservation` 共用（`TestSpeechAdmissionReusesGatewayGate`）
  - F2 状态归属：清理周期默认唯一 owner 为 `speechRetentionWorker.cadence()`，`New()` 不再归一化（`TestSpeechRetentionDefaultHasOneOwner`）
  - F3 网关请求生命周期：重放投影收敛为 `speechReplay`，成功结算在结算事务内返回投影（`TestSpeechLifecycleOwnsReplayPolicy`）
- 结论：本候选架构审查同版通过，无未处置 finding 或 regression
