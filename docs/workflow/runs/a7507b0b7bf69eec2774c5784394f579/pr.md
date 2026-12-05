# 【产品修复】Embeddings 空输入定位 `input` 字段，RPM 429 给出可计算的重试等待

调用 `POST /v1/embeddings` 时，空或类型不合法的 `input` 只能得到通用 `invalid_request`，调用方看不出该改哪个字段；同一租户/API Key 的 RPM 达到上限时，客户端虽收到 429，却无法判断何时可以安全重试。现在 Embeddings 的 `input` 拒绝稳定返回 `error.param="input"`（仍为 400），tenant/key 两级 RPM 429 同时返回 `Retry-After` 头和同值 `error.retry_after_seconds`，按该秒数等待不会提前，窗口恢复后同一请求成功；合法对话与向量调用、共享速率口径、权限和计费均保持不变。

Closes #189

## 改了什么

- **Embeddings 输入定位**（`internal/relay/protocol.go`）：Embeddings 校验器增加被拒字段返回值。`input` 缺失、`null`、空字符串、空数组、数组含非字符串元素、token 数组、数字、对象均返回 HTTP 400、`error.code=invalid_request`、`error.type=relay_error`，并新增 `error.param="input"`。`model`、白名单外字段、坏 JSON、`dimensions`/`encoding_format`/`user` 非法保持原错误码且不带 `param`。Chat 通过薄适配器复用原校验逻辑，合法集合与错误码不变。
- **RPM 恢复等待**（`internal/relay/accounting.go`）：新增 `rpmRetryAfter`，仅对 `tenant_rpm_exceeded` / `key_rpm_exceeded` 计算等待秒数。窗口结束取受理所用有效时钟的下一整分钟，剩余时长用服务器实际时钟计算、向上取整且最小 1 秒；回拨保护使有效时钟领先实际时钟时等待相应变长，客户端不会提前落入旧窗口。
- **响应注入**（`internal/relay/server.go`、`internal/relay/proxy.go`）：新增可忽略增量字段的共享信封 `failureFields`、`paramFailure`、`retryFailure`；基础键 `error.message`、`error.type`、`error.code`、`request_id` 与 `X-Request-ID` 语义不变，状态码和错误码不变，不新增错误码。只在带 `param` 的校验拒绝或 RPM 等待秒数非零时写入增量字段，`rejected` 记录与零上游派发保持，幂等重放保持原信封。
- **与主线 #186 整合**：在 `f1b4105` 上解决 `internal/relay/accounting.go` 与 `README.md` 两处冲突。`admitWith` 保留 #186 的 `feeBudgetScope`/`pendingFeeBlock` 按层待核实判定与既有 503 错误码，两个返回补第 4 个 `0`；`rpmRetryAfter` 只在两个 RPM 分支计算。README 保留三档说明：并发拒绝无等待承诺、上游冷却 503 的既有 `Retry-After`、仅 tenant/key RPM 429 携带等待字段。
- **回归**：扩展既有拒绝/计量矩阵（`embeddings_test.go`、`metering_regression_test.go`），新增 `internal/relay/rpm_retry_test.go`，覆盖等待边界、窗口恢复、回拨不提前、第二把 Key 隔离、共享聊天/向量窗口、非 RPM 429 无等待字段、旧式客户端解析，以及 #186 待核实 503 与预算 429 的“无 param/等待字段”负断言。未改 `tests/change-rules.json`、`architecture.json`、`cmd/**`、`web/**`、数据库 schema 或前端。

响应字段改动前后（本期无界面变化，故无截图）：

| 场景 | 改动前 | 改动后 |
|---|---|---|
| Embeddings 的 `input` 缺失/`null`/空串/空数组/元素类型不合法 | 400、`invalid_request`、无字段定位 | 400、`invalid_request`、新增 `error.param="input"` |
| tenant/key RPM 超限 | 429、`*_rpm_exceeded`、无恢复信息 | 429、`*_rpm_exceeded`、新增 `Retry-After` 与同值 `error.retry_after_seconds` |
| calls/TPM/并发/预算/上游 429、待核实 503 | 既有信封 | 保持原样，无新增字段 |

## 如何验证

### 复现步骤

使用已授权 Key 与合法 `model`，服务由项目入口启动：

```sh
# 1. 空 input：期望 HTTP 400，error.code=invalid_request，error.param=input
curl -i -X POST http://127.0.0.1:<port>/v1/embeddings \
  -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"<alias>","input":[]}'

# 2. 合法单条/批量：期望 HTTP 200，data 条数与输入一致，且无 param/等待字段
curl -i -X POST http://127.0.0.1:<port>/v1/embeddings \
  -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"<alias>","input":["a","b"]}'

# 3. RPM：把 tenant/key RPM 设为 1，填满当前分钟窗口后重试
#    期望 HTTP 429、error.code=*_rpm_exceeded、Retry-After 与 error.retry_after_seconds 相等；
#    按该秒数等待后同一请求成功
curl -i -X POST http://127.0.0.1:<port>/v1/chat/completions \
  -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"<alias>","messages":[{"role":"user","content":"hi"}]}'
```

### 被验候选

- 分支 `workflow/a7507b0b7bf69eec2774c5784394f579`，任务 head `cdb4442e19f72e6482f5f3852e60e2ca6edca74f`（父 `1a7dce9`），已暂存合入主线 `f1b4105b6cadadb0f68eb8758dd300a6d46fb79c`；工作树索引 tree `ad179900a1c109c469036559cae499fd6c5d3eb0`，与架构审查候选 `e9d6c8f88153daa08381ea59c7ace11557474043` 的 tree 相同，无冲突标记。固定回归、架构审查、独立 QA 为同一内容（QA 从当前树重算 `worktree_diff_sha256=22911e2e…`，与固定回执相同）。
- 环境：go1.27.4、node v26.13.0、npm 11.20.0、playwright 1.59.1、chromium 147；项目固定入口 `make verify-change`。

### 实际执行结果

- **固定回归（tests 执行 22）**：回执 `test-results/verification/20261205T102110Z-2983677027`，`make verify-change` 退出 0，选中 `core`、`browser-console-quick`、`go-relay`，`failed_commands=0`，`GATE_END exit=0`；运行前后 `working_tree_sha256` 同为 `45628fb6…`，`source_unchanged=true`。`go-relay` 组 `ok model-relay/internal/relay 1142.306s`：367 个顶层测试实际运行，366 PASS、0 FAIL、1 个与本单无关的既有 SKIP（`TestConsoleClockRecoveryWorker`），另有 504 个子用例 PASS；日志 1,141,666 字节且未截断。
- **AC-1 空输入定位**：QA 探针逐类读取原始响应，8 类 `input` 情形全部 `400 / invalid_request / relay_error / param="input"`，`request_id` 与 `X-Request-ID` 一致、上游派发增量为 0、tenant/key 用量为零；`missing_model` 为 400 `invalid_request`、白名单外字段为 400 `unsupported_field`，两者均不带 `param`。固定回执中 `TestEmbeddingsRejectsActualHTTP` 实际执行 PASS，覆盖 15 个拒绝子用例并断言 `rejected` 记录与零尝试。
- **AC-2 合法调用**：探针单条 `200 / data_count=1 / indexes=[0]`，批量 `200 / data_count=2 / indexes=[0 1]`，响应头无 `Retry-After`、体内无 `param`/`retry_after_seconds`；tenant/key 用量同为 `Calls:2 RPM:2 TPM:21 Fee:21`。持久用例逐字节比对受控上游成功体，`TestEmbeddingsContractActualHTTP` 实际执行 PASS，既有聊天成功回归通过。
- **AC-3 RPM 等待与恢复**：chat/embeddings × tenant/key 四组在受控时钟 `2026-10-15T08:00:30Z`、窗口结束 `08:01:00Z` 均返回对应 `*_rpm_exceeded` 429，`Retry-After=30` 与体内字段相等，`wall+30s==window_end`，`retry_succeeded=true`、`real_http=true`；拒绝零派发、用量不变；推进 30 秒后同一请求 200，`Calls:2 RPM:1 TPM:7 Fee:14`，月 calls 与已结算费用保留。`TestRPMRetryAfterBoundary` 8 个子用例覆盖 60/30/1 秒、亚秒上取整、窗口前 1ns、窗口已过、实际时钟超前与回拨 90 秒。
- **AC-4 回拨不提前与 Key 隔离**：回拨场景返回 `key_rpm_exceeded` 与 `Retry-After=90`（`wall=07:59:30Z`、`effective=08:00:30Z`、`window_end=08:01:00Z`）；等待 89 秒（秒数−1）重试仍为 429 且新等待 1 秒，第一把 Key 用量不变；满 90 秒后 200。同租户第二把 Key 在拒绝期间 200，仅增加自身 `Calls:1 RPM:1 TPM:7 Fee:7`；恢复后第一把 Key `Calls:2 Fee:14`、租户 `Calls:3 Fee:21`，聊天预热加向量读取证明共用分钟账户。主机真实 HTTP 变体 `real_http=true` PASS。
- **AC-5 错误映射与 SDK 兼容**：全包回归退出 0；`go run ./tests/errorcodes` 退出 0，覆盖 134 个错误码且无新增必需条目；仅含 `message`/`type`/`code`/`request_id` 的旧式结构可解析本期 400 与 429；calls、TPM、并发、预算、待核实 503 均断言无 `param`/`Retry-After`/`retry_after_seconds`；上游 429 仍映射 502 `upstream_attempts_exhausted` 且 `wait_fields=absent`；README 三档说明与实现一致。
- **AC-6 与 #186 分层预算隔离共存**：独立执行既有 #186 分层回归及增量负断言，`PENDING_SCOPE key_self_block=key_unbounded_usage_pending`、`tenant_shared=tenant_unbounded_usage_pending`，同租户两把 Key 互不影响，软预算/TPM 不触发待核实阻塞；`key_budget_exceeded`/`tenant_budget_exceeded` 429 与待核实 503 均无等待字段；同一候选上 RPM 等待字段仍成立；未修改数据库记录。
- **架构审查（执行 24）**：`base=f1b4105`、`candidate=e9d6c8f`、`review_mode=incremental`、`changed_paths=4`，`architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`model_batches 1/1`、`archcheck` 退出 0、`source_unchanged=true`。QA 独立 `make architecture-check` 为 `conformant`、退出 0。
- **独立 QA（执行 25）**：结论 **Go**，AC-1～AC-6 全部通过，无 P0–P3 产品缺陷；固定回归、架构审查与 QA 的版本/内容一致性已核对。

### 证据

- [QA 报告（执行 25）](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/execution-25/report-qa25.md)
- [固定回归回执关键字段](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/execution-25/qa25-regression-receipt.json)、[脱敏摘录](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/execution-25/qa25-regression-excerpt.log)
- [候选同一性与回执核对](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/execution-25/qa25-source-identity.txt)
- [AC-1～AC-4 响应探针](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/execution-25/qa25-probe.log)、[AC-1～AC-5 独立复跑](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/execution-25/qa25-inprocess-ac1-5.log)、[AC-6 分层隔离复跑](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/execution-25/qa25-inprocess-ac6.log)
- [错误码覆盖](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/execution-25/qa25-errorcodes.log)、[架构审查回执](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/execution-25/qa25-code-review-receipt.json)、[独立架构检查](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/execution-25/qa25-architecture-check.log)
- [QA 真实监听沙箱限制](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/execution-25/qa25-actualhttp-sandbox.log)
- 需求、设计与实现记录：[requirements.md](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/requirements.md)、[design.md](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/design.md)、[implementation.md](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/development/implementation.md)

## 说明与限制

- **与旧版 PR 的关系**：本 PR（#197）的早期候选已完成固定回归与独立 QA；主线合入 #186「分层预算隔离」后，本分支按 `f1b4105` 重新整合，`accounting.go` 与 `README.md` 两处冲突以并集方式解决，#186 的按层待核实 503 与本期的 `param`/RPM 等待字段同时保留。整合后固定回归、架构审查与独立 QA 在同一候选上全部重跑，原验收范围未变，无剩余功能范围。
- **范围边界**：只承诺 tenant/key 两级 RPM 的等待信息。calls、TPM、concurrency、budget 与上游返回 429 的恢复条件不是单一自然分钟窗口，保持既有信封与映射，不新增等待字段。等待秒数只承诺“不会提前”，不承诺窗口结束后必定成功（其他维度仍可能拒绝）；服务器时钟大幅回拨时等待可能超过 60 秒，属正确行为。
- **界面**：本期无前端、管理台或文案变化，`visual_evidence=not_applicable`，无改动前后截图；`browser-console-quick` 在 1280/1440/390 三视口对同一候选通过（`provider=controlled_http_not_supplier`），仅证明控制台旅程未回归。
- **真实供应商**：未执行真实供应商联调，也不作为本期通过依据。本修复是网关本地行为，真实 HTTP 证据均针对受控测试上游；固定回执中 `REAL_*` 私有组为 `not_run reason=private_config_absent`，不冒充厂商证据。
- **QA 沙箱限制**：QA 节点沙箱不能监听本地端口（`bind: operation not permitted`），5 个 `*ActualHTTP` 变体在 QA 节点跳过，未写成通过；替代证据是同一内容的主机固定回执，上述真实 HTTP 用例在固定回归中实际执行并 PASS。限制记录见上方“QA 真实监听沙箱限制”。
- **非阻塞文档观察（P3）**：`development/implementation.md` 文件头仍写“执行 5”，而 §6 已记录执行 21 的整合实现；属文档头部编号整洁问题，不影响产品、AC 与回执。为保持被验候选内容一致，本轮未改动该文件。
- **待处理**：整合结果尚未提交/推送，PR #197 正文与分支由平台更新；合并动作不在本工作流内，本说明不替代合入。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
