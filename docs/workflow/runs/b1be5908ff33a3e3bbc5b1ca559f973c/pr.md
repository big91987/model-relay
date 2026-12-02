# 【验证补齐】并发聊天与向量请求的 Key 预算预留、结算与恢复回归

多个请求共用同一个有余额上限的 API Key 时，过去无法证明网关是否会在调用上游前为在途请求预留预算。本 PR 用真实并发、真实监听端口和真实子进程重启把这些行为固化为回归：同一 Key 的 5 个并发请求只允许 1 个进入上游，其余在派发前以 429 `key_budget_exceeded` 拒绝；重启后的在途预留保留到正式对账，既不清零也不永久占用，已结算费用始终保留。关联 Issue #139（接续 #81 需求 08、原 #89 的聊天部分；本 PR 只关闭本任务）。

## 改了什么

只改测试与过程文档，**未改动任何 Go 生产代码、schema、路由、价格、错误码或外部 API**。准入、结算、恢复继续走现有 `admit` / `settleAdmission` / `recoverConsole`。

| 文件 | 改动 |
|---|---|
| `internal/relay/metering_regression_test.go` | 新增 AC-1.1/1.2、AC-2.1/2.2、AC-2.5、AC-3.1/3.2、AC-3.4 的 InProcess 与 ActualHTTP 用例；受控上游新增首字节后 EOF、首字节后错误事件、候选预提交 503 三种模式 |
| `internal/relay/embeddings_test.go` | 新增 AC-2.3/2.4/3.3 用例；受控上游聊天分支支持合法 SSE，供混合竞争覆盖流式聊天 |
| `internal/relay/console_process_test.go` | 抽取真实子进程启停与恢复断言助手；扩展聊天恢复（Key 预算、重启后拒绝）；新增 Embeddings 恢复、聊天+向量混合恢复、未派发准入恢复 |
| `docs/workflow/runs/b1be5908ff33a3e3bbc5b1ca559f973c/` | 需求、设计、实现记录（按 AC 编号对应用例与回执）与独立 QA 报告、证据摘录 |

按验收标准的关键断言：

| AC | 实际用例 | 实测结果 |
|---|---|---|
| AC-1.1 | `TestMeteringBudgetInFlight/{key_scope}` | 在途 `Reserved=200`、剩余额度 7；第二个请求 429 `key_budget_exceeded`、attempts 为空、上游派发不增；结算后 `Fee=7`、`Reserved=0`、剩余 200 可再次准入 |
| AC-1.2 | `TestMeteringBudgetInFlight/tenant_scope` | 租户预算 207、Key 不设限；在途租户剩余 7，另一 Key 请求 429 `tenant_budget_exceeded`、零派发；结算后另一 Key 恰好准入 |
| AC-1.3 | `TestMeteringBoundViolation/{...}` | 无可信上界时 503 `trusted_bound_required`、派发增量 0；请求自带 `max_tokens:100` 不被当作可信上界 |
| AC-2.1 | `TestMeteringBudgetChatCompetition/ordinary` | 同一 Key 5 并发恰好 1 个 200、4 个 429，ID 互异且零 attempt； `hits=1`、`Fee=7`、剩余 193 |
| AC-2.2 | `TestMeteringBudgetChatCompetition/stream` | 5 个 `stream:true` 请求只 1 个进入上游并正常返回 `data:`/`[DONE]`，只结算一次，无第二次上游请求 |
| AC-2.3 | `TestEmbeddingsBudgetCompetition` | Key 预算 120；5 并发 1 进入、4 拒绝；在途 `Reserved=120`、`Concurrency=1`；成功后 `Fee=7`、剩余 113 |
| AC-2.4 | `TestEmbeddingsBudgetMixedCompetition` | 同一 Key 下普通聊天、流式聊天、Embeddings 混合 5 并发，恰好 1 个进入；在途预留按胜者类型为 200 或 120，`Concurrency=1`，未出现两类端点同时占用同一笔不足余额 |
| AC-2.5 | `TestMeteringBudgetKeyIsolation` | Key A 预算 207、Key B 无限：A 第二个请求 429；B 两个请求同时在途；最终 A `Fee=7`、B `Fee=14`，无跨 Key 全局串行化 |
| AC-3.1 | `TestMeteringBudgetTerminal/ordinary_cancel` + 既有终态用例 | 已派发取消后 `canceled/client_canceled`、attempts=1、未知持有 200、并发槽 0、`hits=1`；对账后 `Fee=7`、`Reserved=0`、剩余 200；对账重放不追加 |
| AC-3.2 | `TestMeteringBudgetTerminal` 的 `stream_timeout`、`stream_eof_after_first_byte`、`stream_error_after_first_byte` | 超时 504 `request_timeout`；首字节后 EOF/错误事件为 `stream_interrupted/upstream_protocol_error`；均 attempts=1、预留保留、并发槽释放、不重放 |
| AC-3.3 | `TestEmbeddingsBudgetTimeout` + 既有失败用例 | 整体超时 504、未知持有 48、剩余 79；对账 7/0 后 `Fee=7`、`Reserved=0`、剩余 120 可再次准入 |
| AC-3.4 | `TestMeteringBudgetFailover` | 预提交 503 后切换候选并成功；`charge_entries` 两条（0/7）；对账首尝试后 `Fee=14`、`Reserved=0`、剩余 400，重放不追加 |
| AC-3.5 | 既有 `TestMeteringTerminal*`、`TestMeteringUndispatched*` + 新用例内重放 | 迟到完成与重复对账不改变终态、不追加账本、不重复释放 |
| AC-4.1 | `TestConsoleRealProcessCrashRecovery`（扩展） | 真实进程 kill 后重启：请求 `process_interrupted`、`fee_reserved=200`、并发槽 0、Key 剩余 7；新请求 429 零派发；正式对账后 `Fee=7`、剩余 200，再调用成功 |
| AC-4.2 | `TestConsoleRealProcessEmbeddingsRecovery`（新增） | Embeddings 在途被杀后重启：`pending=1`、`fee_reserved=48`、剩余 -1；新请求 429；对账后 `Fee=7`、`Reserved=0`、剩余 40 |
| AC-4.3 | `TestConsoleRealProcessMixedRecovery` + `TestConsoleUnsettledAdmissionRecovery` | 聊天+向量同时在途、重启后预留 248；对账聊天只释放聊天预留（已结算 fee 7 保留、embeddings 仍 pending/48、剩余 185）；全部对账后 `Reserved=0`、已结算 fee 14 保留、剩余 226；未派发准入恢复后 reserved=0、pending=0，无永久占用 |

AC-4.3 按澄清口径实现：**在途/待对账预留归零，已结算费用保留**；余额始终按「预算 − 已结算 − 在途预留」计算，对账一个请求只释放该请求的预留。

## 如何验证

被验版本：基线 main `2be9169cca0eff71b9edb748eb74f0b1c237885f`，分支 `workflow/b1be5908ff33a3e3bbc5b1ca559f973c`，仅 3 个测试文件与本 Run 文档改动；`working_tree_sha256=9c607042d27ed5bd241fef95fad945a0d1927b45fa5fcd99b52e0aa24f0b5266`。

1. 固定宿主回归：`make verify-change`（项目选组 `core` + `go-relay`），回执 `test-results/verification/20261202T035749Z-640987196`。
   - 退出码 0，`source_unchanged=true`；213 个顶层 `--- PASS`、0 个 `--- FAIL`、0 处 `listener unavailable`；真实 HTTP 用例与 3 个真实子进程恢复用例均实际执行（`real_http=true`），未以沙箱跳过代替。
   - 摘录与关键证据行：[host-receipt-excerpt.log](https://github.com/big91987/model-relay/blob/workflow/b1be5908ff33a3e3bbc5b1ca559f973c/docs/workflow/runs/b1be5908ff33a3e3bbc5b1ca559f973c/qa/evidence/host-receipt-excerpt.log)。
2. 架构审查：`archcheck` 退出码 0，`baseline_findings=0`、`regressions=0`、`unresolved=0`、`advisories=0`、`source_unchanged=true`。
3. 独立 QA：无需监听的定向用例由 QA 亲测全部 PASS（AC-1.1/1.2/1.3、AC-2.1–2.5、AC-3.1–3.5 复用、AC-4.3 未派发恢复）；宿主回执覆盖同版本真实 HTTP 与真实进程用例。报告与日志：[qa-report.md](https://github.com/big91987/model-relay/blob/workflow/b1be5908ff33a3e3bbc5b1ca559f973c/docs/workflow/runs/b1be5908ff33a3e3bbc5b1ca559f973c/qa/qa-report.md)、[qa-inprocess-recheck.log](https://github.com/big91987/model-relay/blob/workflow/b1be5908ff33a3e3bbc5b1ca559f973c/docs/workflow/runs/b1be5908ff33a3e3bbc5b1ca559f973c/qa/evidence/qa-inprocess-recheck.log)。
4. 复现单个用例（需可绑定本地端口）：`go test -race -count=1 ./internal/relay -run 'TestMeteringBudgetChatCompetition|TestConsoleRealProcessMixedRecovery' -v`。

实现记录与逐条 AC 对应见 [implementation.md](https://github.com/big91987/model-relay/blob/workflow/b1be5908ff33a3e3bbc5b1ca559f973c/docs/workflow/runs/b1be5908ff33a3e3bbc5b1ca559f973c/development/implementation.md)。

## 说明与限制

- **无界面变化**：仅测试与文档改动，`visual_evidence=not_applicable`，不附截图；管理台行为未变。
- **受控上游，不是真实供应商证据**：所有上游均为显式标注的隔离 HTTP 测试服务，未使用真实厂商凭据，也不作为供应商集成验证。
- **未执行项**：独立 QA 会话的沙箱禁止本地监听（`bind: operation not permitted`），其 `ActualHTTP` 与真实进程用例未在 QA 会话内执行、不计通过，由同版本宿主固定回归回执覆盖；限制证据见 [qa-actualhttp-attempt.log](https://github.com/big91987/model-relay/blob/workflow/b1be5908ff33a3e3bbc5b1ca559f973c/docs/workflow/runs/b1be5908ff33a3e3bbc5b1ca559f973c/qa/evidence/qa-actualhttp-attempt.log) 与 [qa-process-recovery-attempt.log](https://github.com/big91987/model-relay/blob/workflow/b1be5908ff33a3e3bbc5b1ca559f973c/docs/workflow/runs/b1be5908ff33a3e3bbc5b1ca559f973c/qa/evidence/qa-process-recovery-attempt.log)。
- **范围**：本 PR 只关闭 Issue #139，即普通聊天、流式聊天与 Embeddings 的预算/恢复验证缺口；原 #89 仍保留 Embeddings 独立集成与需求 08 的总体验收，不在本 PR 声明完成。
- **合并状态**：人工确认已记录，PR 尚未合并；合并与 Issue 回写由平台执行。

Closes #139

🤖 Generated with [Claude Code](https://claude.com/claude-code)
