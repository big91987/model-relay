# 架构审查返工证据（执行 13）

- Run：`520bd7d8afccb2c83dce6a50cf97afea`；节点 `development`；执行 13
- 触发：节点 `code_review` 执行 12 失败回执（exit 10，`model_called=true`）
- 候选/基线：candidate `9db41cc434ae4c41ca0ea0e60440f7f0b0fb6051`，base `23fb64177dd790ca5be7a3e7b2cd74172ebc28c9`
- 回执摘要：`architecture_model_status=findings`、`static_regressions=0`、`baseline_findings=0`、`regressions=1`、`advisories=0`、`unresolved=0`、`tool_exit_codes.archcheck=0`、`source_unchanged=true`、`changed_paths=15`
- 当次报告：`harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`（`harness-output/` 为忽略目录，不列为交付产物；finding 原文引用于下）
- 前次返工记录：`review-evidence-exec10.md`

## 1. 当次 finding 原文（唯一）

`check=saas_responsibilities`，`disposition=new_or_extended`：

> On main the speech settlement owner did not decide whether an unknown stop fee stays pending; settleSpeechStop is new. In the candidate the lifecycle passes a pre-decided speechStopSettlement.Pending (C231/C283 via speechStopFeePending), but settleSpeechStop in speech_store.go also branches on settlement.Usage, derives charge amounts through speechChargeAmountsFor, reads admission rates, inserts the charge_entries row (reason 'speech_stopped') and releases admissions. That makes the storage file re-own the stop-billing decision the rework evidence says moved to speech_policy/speech_lifecycle, so two owners can differ on what a stop charges or whether it stays pending.

分类：**本需求引入**（`settleSpeechStop` 为流式新增；主干无停止结算）。

## 2. 处置

上一轮（执行 10）只把「无回执是否 pending」的布尔规则移入策略 owner，存储仍保留「按 usage 决定是否计费 + 读费率 + 推导金额」三件事，评审指出的双重 owner 成立。本次把**完整停止结算计划**前移到用例/账务 owner：

- `speech_lifecycle.go`
  - 新增 `speechStopSettlement`（`Charge *speechStopCharge; Pending int; Trace string; DurationMS int64`），类型从存储移入用例文件；
  - 新增唯一决策入口 `speechStopSettlementFor(requestID, usage, billed, trace, durationMS)`：有回执时调用账务规则生成计费计划；无回执时调用策略规则决定 pending；金额推导与 pending 判断都不在存储。
- `speech_accounting.go`
  - 新增 `speechStopCharge` 与 `speechStopChargeFor(usage, costRate, feeRate)`：一次性回执 + 受理快照费率 → 精确字符、cost、fee、`reason=speech_stopped`、`evidence=provider_usage_characters`；无回执返回 nil，费用保持未知而不是 0。
- `speech_store.go`
  - 新增只读原语 `speechAdmissionRatesFor`（受理时快照的费率不可变，供用例在守卫写入前读取）；
  - `settleSpeechStop` 只写入计划：守卫更新请求终态与 speech 行，`Charge != nil` 时写该计费条目并释放 pending，否则写计划给定的 pending；删除 `settlement.Usage` 分支、`speechChargeAmountsFor` 调用与费率读取。
  - 保留的 `period` 读取与「写计费条目或写 pending 标记」属于 `design.md §5.2` 与 `architecture.json` 声明的操作级原子存储（写入形态），不再包含任何计费决定。

行为不变：两条停止路径（POST stop 与流式路径的停止/断连/写失败）在相同输入下产生相同的 `stopped` 终态、`pending` 值、计费条目与投影；前端与 API 契约未改。

## 3. 契约与回归钉死

- `TestSpeechStreamOwnershipContract`（`internal/relay/speech_test.go`）扩展：
  - 存储保留 `settleSpeechStop`、`speechAdmissionRatesFor` 等操作级原语；
  - 截取 `settleSpeechStop` 函数体，断言不得出现 `speechChargeAmountsFor(`、`speechAdmissionRates(`、`settlement.Usage`；
  - 用例文件必须持有 `speechStopSettlement` 类型、`speechStopSettlementFor` 与 `speechStopFeePending` 调用；账务文件必须持有 `speechStopChargeFor`。
  - 修前判别力：旧 `settleSpeechStop` 函数体同时包含上述三个被禁标记，断言必然失败；修后通过。
- 新增 `TestSpeechStreamStopSettlementOwnsBillingDecision`（`internal/relay/speech_stream_test.go`）：
  - 无回执：`Charge=nil`、`Pending=1`；未派发停止 `Pending=0`；
  - 有回执（停止与终止竞争）：恰好一条 `speech_stopped` 计费、`pending=0`、投影 `fee_status=confirmed` 与未知 0 的区分、金额与快照费率一致；
  - 重复/并发结算：守卫返回既有投影、计费条目仍为 1，不重播旧任务。

## 4. 本节点实际执行

| 检查 | 结果 |
|---|---|
| `gofmt -l`（改动 Go 文件） | 无输出 |
| `go build ./internal/relay/ ./cmd/model-relay/`（GOCACHE=$TMPDIR） | exit 0 |
| `go vet ./internal/relay ./tests/realprovider ./tests/verify` | 通过 |
| `go test -count=1 -run 'TestSpeechStreamStopSettlementOwnsBillingDecision\|TestSpeechStreamOwnershipContract' ./internal/relay` | PASS |
| `go test -count=1 -run 'Speech' ./internal/relay` | ok（12.6 s） |
| `go test -race -count=1 -run 'TestSpeechStream' ./internal/relay` | ok（40.1 s） |
| `go test -count=1 ./tests/verify` | ok（39.1 s） |
| `go test -race -count=1 ./tests/realprovider`（无私有配置） | ok（3.2 s） |
| 项目浏览器 scope `1280` | `result=passed`，`first_play_before_terminal=true` |
| 项目浏览器 scope `390` | `result=passed`，`first_play_before_terminal=true` |
| `python3 -I .harness/archcheck/inspect_project.py` | `status=conformant`，最终工作树 snapshot `276b5b5e91f78e00d6feb66ed4fa790aafdb2c8edbc83ab360bfc10e2cf68788`（代码改动后、文档更新前为 `a86e5c00…`，`status=conformant`） |

未在本会话执行：完整 `go test -race ./internal/relay`（约 766 s）、`make verify-change`、真实供应商调用；由固定回归节点在宿主执行。真实 MiniMax 状态沿用执行 7 的分层结论，本次未新增付费外呼、未改真实调用预算。

## 5. 视觉证据

本轮无界面可见变化（仅 Go 内部职责调整）。沿用执行 5 同场景、同视口、同主题、同测试数据的前后截图：

- before：`evidence/speech-before-main-form-1280.png`、`evidence/speech-before-main-result-1280.png`（main 同步语音页表单与完成态）
- after：`evidence/speech-after-stream-form-1280.png`、`evidence/speech-after-generating-1280.png`（候选流式页表单与首播/生成中）

## 6. 未决与下游

- 模型架构评审是否接受本次收敛由下一次 `code_review` 判定。若仍判定「写计费条目/pending 标记」本身必须离开存储，需交回设计节点修订 `design.md §5.2`（停止结算归属）与语音契约测试；这属于设计变更，不在实现节点继续漂移。
- 产品行为、前端、AC-1～AC-9 受控断言均未改动或放宽。
