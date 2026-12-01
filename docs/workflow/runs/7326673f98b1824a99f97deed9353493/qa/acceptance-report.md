# 独立验收报告：聊天与向量 Key 速率限制核对与补齐

- Run：`7326673f98b1824a99f97deed9353493`；节点 qa（执行 8）；日期 2026-12-02
- 被验候选：基线 main `e7ff735921551a3bd224b880b222e4750b84116b` 之上的工作区改动（未提交，Issue #146）
- 改动范围核验：`git diff` 仅两个测试文件、+671 行纯增（`internal/relay/embeddings_test.go` +616、`internal/relay/metering_regression_test.go` +55）；**产品代码零改动**，与研发交接一致
- 改动文件指纹（本验收时点）：
  - `embeddings_test.go` sha256 `005fabd00b98c18f52296732efc3351f220bd9bf670313da98e49cb4642d1f25`
  - `metering_regression_test.go` sha256 `80c6c26e081a78a2c0150fcbd1f1aed0604b783ba13a0b12450b3333eed9cc45`
  - 两文件最后修改时间 2026-12-01 15:40/15:43 UTC，早于固定回归启动 15:56 UTC → 回执与候选同版

## 1. 回执核对（同版链）

| 回执 | 结果 | 核对结论 |
| --- | --- | --- |
| tests 固定增量回归（执行 6，`go run ./tests/verify -change`，exit 0） | change-diff 恰为上述两文件；选测 core（format-check/vet/build 全过）+ go-relay（`relay-go-tests` 规则命中 `internal/relay/embeddings_test.go`）；`go test -race -count=1 ./internal/relay -parallel=4` → **ok 497.1s，exit 0**（宿主，含全部 ActualHTTP 入口与既有 150 项监听受限回归的宿主对应版本）；source_unchanged=true | 与研发选测预期一致；选测规则实测核对（`tests/change-rules.json` relay-go-tests → go-relay 组，无需登记新边界） |
| code_review / 架构审查（执行 7，exit 0） | archcheck exit 0；architecture_model_status=no_findings；advisories/regressions/unresolved 均 0；review_mode=incremental | 无架构发现。说明：changed_paths=0 系候选改动未提交（工作区 diff），且改动全为 `*_test.go`（archcheck 排除范围），结论与改动性质相符 |

## 2. 独立验证（本节点实测）

QA 沙箱禁端口绑定（既有已知限制），ActualHTTP 入口由宿主回执覆盖；QA 独立执行全部新增 **InProcess** 入口（含 -race）：

```
go test -race -count=1 -parallel=4 -run '^(TestEmbeddingsRateDimensionsInProcess|
TestEmbeddingsWindowRecoveryInProcess|TestEmbeddingsCompetitionInProcess|
TestEmbeddingsKeyIsolationInProcess|TestEmbeddingsRotationNonResetInProcess|
TestEmbeddingsFailureAccountingInProcess|TestEmbeddingsLimitsMixedInProcess|
TestMeteringMonthWindowInProcess)$' -v ./internal/relay
→ ok model-relay/internal/relay 19.9s；20 项 PASS，0 FAIL，0 DATA RACE
```

证据日志（14.5 KB，无凭据）：`docs/workflow/runs/7326673f98b1824a99f97deed9353493/qa/independent-inprocess-verification.log`

## 3. AC 逐条结论

| AC | 结论 | 证据 |
| --- | --- | --- |
| AC-1.1 混合计数 + Key 级观察 | **通过（独立实测）** | `TestEmbeddingsLimitsMixedInProcess` PASS；`VECTOR_MIXED`（chat+vector 同账本，tenant/key 双级 `{Calls:2,RPM:2,TPM:14,Fee:14}`）+ 拒绝派发零增量（新增断言） |
| AC-1.2 向量 TPM 独立拒绝（input-only 等值） | **通过（独立实测）** | `RateDimensions/{tenant_tpm,key_tpm}` PASS；`VECTOR_TPM_EQUALITY`（warmup 7 + 预留 120 = 127 等值接纳，第 3 次 429，`output_bound_excluded=true`） |
| AC-1.3 向量 calls 独立拒绝（双侧） | **通过（独立实测）** | `RateDimensions/{tenant_calls,key_calls}` PASS（2 接纳 → 429 `*_calls_exceeded`） |
| AC-1.4 维度/级互不串扰 + 零派发 | **通过（独立实测）** | `vectorReject` 全量断言（双 scope 逐字段不变 + hits 零增量 + 同 id rejected 证据）；`VECTOR_REJECT` ×9（tenant/key × tpm/rpm/calls + isolation/rotation/mixed 场景） |
| AC-2.1 Key 级拒绝（rpm+tpm） | **通过（独立实测）** | `RateDimensions/{key_rpm,key_tpm}` PASS，429 + rejected 证据 + 零派发 |
| AC-2.2 并发接纳 | **通过（独立实测）** | `TestEmbeddingsCompetitionInProcess` PASS；`VECTOR_COMPETITION`（8 竞争恰 1 接纳、7 拒 id 互异、占用/终态快照精确、key 镜像 tenant） |
| AC-2.3 Key 隔离 | **通过（独立实测）** | `TestEmbeddingsKeyIsolationInProcess` PASS；`VECTOR_KEY_ISOLATION`（key1 耗尽不泄 key2；逐字段求和==租户池；独立租户第三把 key 不消费原池） |
| AC-2.4 轮换不重置 | **通过（独立实测）** | `TestEmbeddingsRotationNonResetInProcess` PASS；`VECTOR_ROTATION`（轮换后用量逐字段不变、新旧 secret 共窗同边界 429、revision=2/generations=2） |
| AC-3.1 向量分钟恢复 | **通过（独立实测）** | `WindowRecovery/{tenant,key}` PASS；`VECTOR_WINDOW_RECOVERY`（+1min 恢复接纳，`{Calls:3,RPM:1,TPM:7,Fee:21}`：月计数保留、RPM 仅新分钟） |
| AC-3.2 calls 月窗恢复（chat，双 scope，D8） | **通过（独立实测）** | `TestMeteringMonthWindowInProcess/{tenant,key}` PASS；`METERING_MONTH`（跨自然月后新 period 归零、限额重新武装、再等值再拒） |
| AC-4.1 聊天/SSE 既有错误/取消回归保持 | **通过（同版回执复核）** | 既有函数零改动（diff 核实仅文件尾新增）；宿主 go-relay 全量 ok 497s |
| AC-4.2 向量上游失败口径 | **通过（独立实测）** | `FailureAccounting/{reported_usage_failure,unknown_usage_failure}` PASS；`VECTOR_FAILURE` ×2（mode 9：3 attempts 各 7 token 已知结算、pending=0；mode 10：pending=3、held=144） |
| AC-4.3 向量客户端取消 | **通过（独立实测）** | `FailureAccounting/client_canceled` PASS；`VECTOR_CANCEL`（在飞 120 预留观察 → cancel → `canceled/client_canceled`、零重放、并发释放、+1min 后 Calls 保留） |
| AC-4.4 SSE 不适用向量 | **通过（同版回执复核）** | 既有覆盖 `embeddings_test.go:415`（`stream_field → unsupported_field`）未触碰，宿主全量 PASS |
| AC-5.1 聊天矩阵回归保持 | **通过（同版回执复核）** | metering/resource/clock 既有断言未改；宿主 go-relay 全量 ok |
| AC-5.2 在途/预算交互保持 | **通过（独立实测+复核）** | 既有 `embeddingsBounded` 未动；本轮 TPM 等值用例再次实证 input-only 预留（127 边界）；竞争用例含 Concurrency/Reserved 快照 |
| AC-5.3 错误码风格不变 | **通过（独立实测）** | 全部 429 断言沿用既有 `*_exceeded` 清单与 `X-Request-ID`/request_id 信封；无新增错误码（diff 核实） |
| AC-6.1 真实验证边界 | **通过（范围核对）** | 限流为网关本地行为，本项无新增真实供应商验证范围；`upstream_rate_limited` 映射未动（diff 核实）；受控结果未声明为真实厂商证据 |

## 4. 实现级修正的核对

研发声明的三处设计数字修正均已在 diff 与实测中核实、语义不变：

1. §4.3 竞争用 RPM=3（设计快照自洽值）：diff `RPM: ptrInt64(3)`，实测占用 `{Calls:3,RPM:3,TPM:247,…}`。
2. 占用断言含 `Pending:0`：在飞 admission 结算前置 pending=0，与 `meteringSafety` 既有口径一致。
3. §4.2 WindowRecovery Calls=3（被拒不产生 admission）：实测 `{Calls:3,RPM:1,TPM:7,Fee:21}`。
另两处实现选择（独立 fixture 子测试、rotated key 单 key 详情断言）已核实，理由成立（fixture 双 key、TPM 全窗累计语义）。

## 5. 缺陷

无。全部新增用例一次通过（研发与 QA 各自独立执行均零断言失败、零 race）。

## 6. 未验/受限项（不影响本期 AC 判定）

- **QA 沙箱 ActualHTTP**：本沙箱禁端口绑定，14 个 ActualHTTP 新入口未由 QA 直接执行；由同版宿主固定回执（go-relay ok 497s，exit 0）覆盖，且两文件 mtime 早于该回执启动，同版成立。
- **真实供应商限流**：按 AC-6.1 本即不在范围，无新增受限项。
- 在途上限与金额预留的验收主体仍归批次 17/08，本项仅交互语义（已核实保持）。

## 7. 结论

**验收通过**。D1–D8 验证缺口全部按需求补齐，AC-1.1–AC-6.1 全部有据（新增 14 个 InProcess 入口 QA 独立实测通过，ActualHTTP 入口由同版宿主固定回执覆盖），产品代码零改动，既有回归与错误码语义未弱化。交人工确认。
