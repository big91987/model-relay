# 【产品修复】Embeddings 空输入错误定位 input 字段，RPM 429 返回可计算重试等待

调用 `POST /v1/embeddings` 时，空或类型不合法的 `input` 只返回通用 `invalid_request`，调用方无法判断该改哪个字段；同一租户/API Key 的 RPM 达到上限时，客户端虽收到 429，却不知道何时可以安全重试。现在 Embeddings 的 `input` 拒绝会稳定返回 `error.param="input"`（仍为 400），tenant/key 两级 RPM 429 会同时返回 `Retry-After` 头与同值 `error.retry_after_seconds`，按该秒数等待不会提前；合法对话与向量调用、共享速率口径、权限和计费均保持不变。

Closes #189

## 改了什么

- **Embeddings 输入定位**：`internal/relay/protocol.go` 让 Embeddings 校验器返回被拒字段；`input` 缺失、`null`、空字符串、空数组、数组含非字符串元素、token 数组、数字或对象均返回 HTTP 400、`error.code=invalid_request`、`error.type=relay_error`，并新增 `error.param="input"`。`model`、白名单外字段、坏 JSON、`dimensions`/`encoding_format`/`user` 非法保持原错误码且不带 `param`。Chat 通过薄适配器继续使用原校验逻辑，合法集合与错误码不变。
- **RPM 恢复等待**：`internal/relay/accounting.go` 新增 `rpmRetryAfter`，仅对 `tenant_rpm_exceeded` / `key_rpm_exceeded` 计算等待秒数。窗口结束取受理所用有效时钟的下一整分钟，剩余时长用服务器实际时钟计算、向上取整且最小 1 秒；回拨保护导致有效时钟领先实际时钟时，等待会相应变长，不会让客户端提前落入旧窗口。
- **响应注入**：`internal/relay/server.go` 新增可忽略增量字段的共享信封 `failureFields`、`paramFailure` 与 `retryFailure`；基础键 `error.message`、`error.type`、`error.code`、`request_id` 与 `X-Request-ID` 语义不变，状态码和错误码不变，不新增错误码。`internal/relay/proxy.go` 只在校验拒绝带 `param` 或受理返回 RPM 等待秒数时写入增量字段，其他拒绝与幂等重放保持原信封。
- **文档**：`README.md` 修正 Embeddings 入口的过时说明，公开 `error.param` 与 RPM 等待契约，并收窄“所有 429 不返回 `Retry-After`”的表述——仅 tenant/key RPM 携带等待字段，calls、TPM、预算、并发与上游 429 维持现状。
- **回归**：扩展既有拒绝/计量矩阵，新增 `internal/relay/rpm_retry_test.go`，覆盖等待边界、窗口恢复、回拨不提前、第二把 Key 隔离、共享聊天/向量窗口、非 RPM 429 无等待字段，以及仅含既有键的旧式客户端解析。未修改 `tests/change-rules.json`、`architecture.json`、`cmd/**`、`web/**`、数据库 schema 或前端。

## 如何验证

可复现步骤（使用已授权 Key 与合法 `model`）：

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
#    等待该秒数后同一请求成功
curl -i -X POST http://127.0.0.1:<port>/v1/chat/completions \
  -H "Authorization: Bearer $KEY" -H 'Content-Type: application/json' \
  -d '{"model":"<alias>","messages":[{"role":"user","content":"hi"}]}'
```

实际执行结果（同一候选：分支 `workflow/a7507b0b7bf69eec2774c5784394f579`，head `1a7dce9` + 工作树改动）：

- **固定回归**：`make verify-change`（tests 执行 6，回执 `test-results/verification/20261205T083738Z-3498159305`）退出 0，选中 `core`、`browser-console-quick`、`go-relay`，`failed_commands=0`；运行前后源码哈希同为 `e94fcc9e…`，`candidate_unchanged=true`。`go-relay` 组执行 `go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4`，整组以 `ok` 结束，唯一 SKIP 为与本单无关的 `TestConsoleClockRecoveryWorker`。
- **真实 HTTP 用例**：同一固定回执中 `TestEmbeddingsRejectsActualHTTP`、`TestEmbeddingsContractActualHTTP`、`TestEmbeddingsLimitsMixedActualHTTP`、`TestEmbeddingsWindowRecoveryActualHTTP`、`TestRPMRetryWindowActualHTTP`、`TestRPMRetryRollbackActualHTTP`、`TestRPMUpstreamRateLimitNoWaitActualHTTP`、`TestMeteringWindowsActualHTTP` 均实际执行 PASS；其中 RPM 窗口、回拨与上游 429 的日志带 `real_http=true`。
- **AC-1/AC-2**：Embeddings 拒绝矩阵 15 个子用例通过；`input` 八类（缺、`null`、空串、空数组、非字符串元素、token 数组、数字、对象）均断言 `param=="input"`，其他拒绝断言无 `param`；保留 `rejected` 记录、零上游尝试、RPM/TPM/费用不变。合法单条与 3 条批量响应逐字节等于受控上游成功体，`data[i].index==i`，无新增 `param`/等待字段；聊天成功回归通过。
- **AC-3**：chat/embeddings × tenant/key 四组 RPM 场景在固定受控时钟 `08:00:30` 均返回 429，`Retry-After=30` 与体内字段相等，等于“有效窗口结束−实际时钟”的上取整；拒绝零派发、用量不变；推进 30 秒后同一请求成功，`Calls=2、RPM=1、TPM=7、Fee=14`，月 calls 与已结算费用保留。`TestRPMRetryAfterBoundary` 的 8 个子用例覆盖 60/30/1 秒、亚秒上取整、窗口前 1ns、窗口已过、实际时钟超前与回拨 90 秒。
- **AC-4**：回拨场景得到 90 秒；`08:00:59`（秒数−1）重试仍为 429 且等待 1 秒，第一把 Key 用量不变；`08:01:00` 成功；同租户第二把 Key 在拒绝期间 200，仅增加自身 `Calls=1、Fee=7`；共享窗口统计 `Calls=3、Fee=21`，聊天预热 + 向量拒绝证明共用分钟账户。
- **AC-5**：全包回归退出 0；`go run ./tests/errorcodes` 退出 0，覆盖 133 个错误码且无新增必需条目；旧式信封（仅 `message`/`type`/`code`/`request_id`）可解析本期 400 与 429；calls、TPM、预算、并发、上游 429 均断言无等待字段；架构审查（执行 7）对同一候选 `changed_paths=4`、`archcheck` 退出 0，基线发现、回归、建议与未决项均为 0。
- **独立 QA**：执行 8 结论 Go，无 P0–P3 缺陷、无待研发处理项；独立复跑定向进程内用例、错误码覆盖及响应信封/并发 429 探针均通过。完整报告与脱敏证据：[report-qa8.md](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/report-qa8.md)、[固定回归摘录](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/evidence/qa8-fixed-regression-excerpt.log)、[独立进程内复跑](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/evidence/qa8-inprocess.log)、[响应信封证据](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/evidence/qa8-response-evidence.log)、[错误码覆盖](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/evidence/qa8-errorcodes.log)、[源身份与回执核对](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/evidence/qa8-source-identity.txt)。

## 说明与限制

- 本期只承诺 tenant/key 两级 RPM 的等待信息。calls、TPM、concurrency、budget 与上游返回 429 的恢复条件不是单一自然分钟窗口，保持既有信封与映射，不新增等待字段；上游 429 仍按“临时失败→换候选→耗尽”处理，最终为既有 502 `upstream_attempts_exhausted`。
- 等待秒数只承诺“不会提前”，不承诺窗口结束后必定成功（其他维度仍可能拒绝）；服务器时钟大幅回拨时等待可能超过 60 秒，属于正确行为，已在 README 说明。
- 本期无前端、管理台或文案变化，`visual_evidence=not_applicable`，因此没有改动前后截图；`browser-console-quick` 在 1280/1440/390 三个视口对同一候选通过，仅证明控制台旅程未回归。
- 真实供应商联调未执行，也不作为本期通过依据：本修复是网关本地行为，以上真实 HTTP 证据均针对受控测试上游（`controlled_http_not_supplier`），固定回执中 `REAL_*` 私有组为 `not_run reason=private_config_absent`。
- QA 沙箱不能监听本地端口，四个 `*ActualHTTP` 用例在 QA 节点因 `bind: operation not permitted` 跳过；此处引用的真实 HTTP 证据来自同一候选在主机 Connector 的固定回执，不以跳过充当通过。该限制记录见 [qa8-actualhttp-sandbox.log](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/qa/evidence/qa8-actualhttp-sandbox.log)。
- 需求、设计与实现记录分别见 [requirements.md](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/requirements.md)、[design.md](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/design.md)、[implementation.md](https://github.com/big91987/model-relay/blob/workflow/a7507b0b7bf69eec2774c5784394f579/docs/workflow/runs/a7507b0b7bf69eec2774c5784394f579/development/implementation.md)。
- 后续范围（本期未实现、不构成验收）：其他请求字段的 `error.param`、calls 月窗口的恢复时点、语音入口的 RPM 等待字段、管理台展示等待秒数。PR 创建、评审与合入由平台流程完成；本说明不替代真实 HTTP 回执或合入动作。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
