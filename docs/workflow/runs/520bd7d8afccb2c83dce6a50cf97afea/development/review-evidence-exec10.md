# 架构审查返工证据（执行 10）

- Run：`520bd7d8afccb2c83dce6a50cf97afea`；节点 `development`；执行 10
- 触发：节点 `code_review` 执行 9 失败回执（exit 10，`model_called=true`）
- 候选/基线：candidate `3118a401e7d2f560569cd9c9ff75e625be49f21c`，base `23fb64177dd790ca5be7a3e7b2cd74172ebc28c9`
- 回执摘要：`architecture_model_status=findings`、`static_regressions=0`、`baseline_findings=0`、`regressions=3`、`advisories=0`、`unresolved=0`、`tool_exit_codes.archcheck=0`、`source_unchanged=true`、`changed_paths=15`
- 审查报告文件：
  - 规则报告（当次）：`harness-output/architecture/latest-report.json`（当时 18,126 字节）
  - 模型处置报告（保留）：`harness-output/architecture-disposition.json`（18,126 字节，仍含 3 条 finding 原文）
  - 说明：本节点 21:49 本地重跑 `inspect_project.py` 时按工具行为重写了 `latest-report.json` 为规则全量报告（model 未执行）；模型 finding 原文仍完整保留在 `architecture-disposition.json`，并在下方逐条引用。下次 `code_review` 会重新生成当次模型报告。
  - 两份报告均未列为交付产物（`harness-output/` 是忽略目录）；本文件保留逐项事实与结论。

## 1. 逐项处置

### F1 `state_ownership`（disposition=worsened）

原文要点：候选把 `readSpeechSynthesisProjection`、`speechStreamRequest`、`prepareSpeechStream`、`settleSpeechStop`、`abandonSpeechStream`、`loadSpeechSynthesis`、`speechFeeStatus` 直接放进 `speech_store.go`，认为流式请求终态机从用例 owner 迁入了存储模块，且 `speech_lifecycle.go` 与 `speech_worker.go` 两条路径都能改同一生命周期。

分类：**本需求引入**（这些函数均为流式新增）。

处理（有代码变更）：
- 把不含事务/不含 SQL 的派发前复核 `prepareSpeechStream` 从 `speech_store.go` 移到应用用例 owner `speech_lifecycle.go`：终态选择与「取流前可见性/租户/状态复核」的排序归用例 owner。
- 把「无回执停付是否保持 pending」的规则移入策略 owner `speech_policy.go` 的 `speechStopFeePending`；`settleSpeechStop` 改为接收用例已决定的 `speechStopSettlement{Usage,Pending,Trace,DurationMS}`，存储只写给定值，不再自行推导计费状态机。
- 其余留存的 `speechStreamRequest`、`settleSpeechStop`、`abandonSpeechStream`、`loadSpeechSynthesis`、`readSpeechSynthesisProjection`、`speechFeeStatus` 属于**操作级原子存储序列**：与主干既有的 `settleSpeechSynthesis`、`reconcileSpeechSynthesis`、`loadSpeechAudio` 同一既有归属，`architecture.json` 的 `review_checks.saas_responsibilities` 明确要求「infrastructure implements operation-level atomic storage」，设计 `design.md §5.2` 也明确「结算操作全部在 `speech_store.go`」。因此不改其归属，只把非存储决策外移，并在 `docs/engineering/console-architecture.md` 明确「终态选择在用例、写入在存储」。
- 新增契约测试 `TestSpeechStreamOwnershipContract` 钉死该拆分。

结论：已将可外移的生命周期决策移出存储；剩余写入属设计/声明规则要求的操作级原子存储，非本次可再拆的边界问题。行为未变。

### F2 `necessary_abstractions`（disposition=new_or_extended）

原文要点：`cleanupSpeechStreams` 每轮先 `Store.advanceClock()`，把「未取流 TTL 清扫」与存储权威时钟、请求/受理结算耦合；与主干保留 worker 只过期音频的行为不同。

分类：**本需求引入**。

处理（有代码变更，修复）：
- 内存输入的 15 秒 TTL 本就只约束内存表（不落库、不进计费窗口），改为按墙钟计：受理登记、取流消费、清扫过期统一使用 `Store.wallTime()`。
- `cleanupSpeechStreams` 不再调用 `Store.advanceClock()`，与既有 `speechRetentionWorker` 的「不推进存储时钟」契约一致；清扫只结算过期未取流输入。
- 既有运行时用例 `TestSpeechStreamTTLReleasesAdmissionWithoutFetch` 无需改断言即通过（推进测试墙钟后清扫即可过期）。
- 契约测试同时钉死 `speech_worker.go` 不得出现 `advanceClock(` 且清扫必须用 `wallTime`。

结论：已修复。无持久化语义变化；TTL 仍为 15 秒，仅时钟来源从权威高水位改为墙钟。

### F3 `module_responsibilities`（disposition=new_or_extended）

原文要点：`loadSpeechSynthesis` 既解析租户可见性又渲染投影，并暴露给 `speech_api.go` 与停止路径，等于存储类型上多了一条租户隔离策略读取面。

分类：**本需求引入**（`loadSpeechSynthesis` 为新增），但形态与主干既有 `loadSpeechAudio` 相同。

处理（有代码变更）：
- 新增唯一租户隔离读取原语 `speechVisibleTenant(transaction, principal, requestID)`，由 `loadSpeechAudio`、`loadSpeechSynthesis`、`speechStreamRequest` 共用；三条读路径不再各自拼装 `requestLedgerTenant → resolveReportVisibility → requestLedgerVisible`。
- `loadSpeechSynthesis` 不再自行实现可见性规则，只调用该原语后渲染投影。
- 契约测试断言 `speech_store.go` 中 `requestLedgerVisible(transaction` 只出现一次（唯一原语）。
- `console-architecture.md` 记明该原语是音频、终态回读、取流与停止的唯一租户隔离读取面。

结论：已收敛重复策略面；存储仍作为「操作级原子读」owner（与 `loadSpeechAudio` 同构、声明规则允许），不再存在第二条独立实现的可见性规则。

## 2. 主干已有问题 / 不在本需求内

- 主干已存在「操作级原子存储序列」模式（`admitSpeechSynthesis`、`settleSpeechSynthesis`、`reconcileSpeechSynthesis`、`loadSpeechAudio`），并有 `TestSpeechLifecycleDelegatesAtomicOperations` / `TestSpeechStorageOwnershipContract` 钉死。F1/F3 中评审对「存储承担写入」的整体质疑属于该既有架构选择，若要改为更强的领域层拆分需修订设计与全仓契约，超出本需求且会改变已验收的语音模块；本次只做可外移部分。
- 模型评审为外部材料，结论按处置逻辑计为回归；本节点不修改评审工具，也不把评审文本当执行权限。

## 3. 定向验证（本节点实际执行）

| 检查 | 结果 |
|---|---|
| `go build ./internal/relay/ ./cmd/model-relay/`（GOCACHE 指向 $TMPDIR） | exit 0 |
| `gofmt -l`（改动 Go 文件） | 无输出 |
| `go vet ./internal/relay ./tests/realprovider ./tests/verify` | 通过 |
| `go test -count=1 -run 'Speech' ./internal/relay` | ok（11.6 s，含全部流式/停止/TTL/隔离/失败矩阵用例） |
| `go test -race -count=1 -run 'TestSpeechStream' ./internal/relay` | ok（37.6 s） |
| `go test -count=1 -run 'TestSpeechStreamOwnershipContract\|TestSpeechLifecycleDelegatesAtomicOperations\|TestSpeechStorageOwnershipContract\|TestSpeechTransportOwnsNoSql' ./internal/relay` | ok |
| `go test -count=1 ./tests/verify` | ok（38.4 s） |
| `go test -race -count=1 ./tests/realprovider`（无私有配置） | ok（3.2 s） |
| `python3 -I .harness/archcheck/inspect_project.py` | `status=conformant`，snapshot `58440201528ed4deb26984fc68e122a7d28b56ad7de5746b2193c147479ce2a1` |

未在本会话执行：完整 `go test ./internal/relay`（约 766 s）、`make verify-change`、真实供应商调用；由固定回归节点在宿主执行。真实 MiniMax 结果仍沿用执行 7 的分层结论（未新增付费外呼）。

## 4. 未决与下游

- 模型架构评审是否接受上述收敛由下一次 `code_review` 判定；若仍判定存储写入归属，需要设计节点决定是否做更强的领域层拆分（会改 `design.md §5.2` 与语音契约测试）。
- 产品代码行为、前端、受控回归断言均未放宽；本节点未改真实调用预算。
