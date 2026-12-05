# Issue #189 研发实现记录：明确 Embeddings 空输入字段与 RPM 重试时点

- Run：`a7507b0b7bf69eec2774c5784394f579`；节点 development；执行 5；日期 2026-12-05
- 设计：同目录 `design.md`（执行 4，Ready for Development）；需求：同目录 `requirements.md`（执行 3，AC-1～AC-5）
- 分支 head 起点：`1a7dce999829f6f65160acab1fd07d1e927a753e`（main）
- 结论：**实现完成**。两处可忽略增量字段已落地，未改状态码、错误码、`error.type`、`request_id`/`X-Request-ID`、权限、计费、限额结构、数据库或前端。本地定向用例（含 `-race`）与 `tests/errorcodes` 通过；真实 HTTP 监听变体在本沙箱因 `bind: operation not permitted` 跳过，由固定主机回归执行。`make verify-change` 由自动化回归节点运行。

## 1. 改动

### 1.1 Embeddings `error.param`（AC-1）

- `internal/relay/protocol.go`
  - `endpointContract.validateRequestBody` 增加第 5 个返回值 `param`（拒绝字段定位，空串表示不由单一字段引起）。
  - 新增 `chatRequestBody` 薄适配器：Chat 仍调用原四返回值的 `validateRequest`，`param` 恒为空，Chat 合法集合与错误码不变。
  - `validateEmbeddingsRequest` 增加第 4 个返回值 `param`；`input` 缺失、`null`、空串、空数组、数组含非字符串元素、嵌套 token 数组、数字/对象等非字符串非数组输入统一返回 `invalid_request` + `param="input"`；`model`、白名单外字段、坏 JSON、`dimensions`/`encoding_format`/`user` 不返回 `param`。
- `internal/relay/server.go`
  - `failure` 委托到新增 `failureFields(writer,status,code,id,extra)`；基础键 `message`/`type`/`code` 与 `request_id` 的取值和类型不变。
  - 新增 `paramFailure`（`error.param`）与 `retryFailure`（`Retry-After` 头 + `error.retry_after_seconds`）。
- `internal/relay/proxy.go`
  - 两处 `validateRequestBody` 调用适配 5 返回值；校验拒绝在 `param` 非空时经 `rejectWith`（仍写 `rejected` 记录、零派发）输出 `paramFailure`，否则走原 `failure`。

### 1.2 RPM 恢复等待（AC-3/AC-4）

- `internal/relay/accounting.go`
  - 新增 `rpmRetryAfter(accepted, wall)`：窗口结束取受理所用有效时钟 `accepted` 的下一整分钟，剩余时长用服务器实际时钟 `store.wallTime()` 计算，向上取整、最小 1 秒；实际时钟已过窗口时返回 1 秒防御值。
  - `admitWith`/`admit` 增加第 4 个返回值 `retryAfter int`；仅在 `tenant_rpm_exceeded`/`key_rpm_exceeded` 时计算，其余拒绝为 0。`admitReservation` 签名、判定顺序、限额与计量、语音路径均不变。
- `internal/relay/proxy.go`：受理拒绝分支在 `retryAfter > 0` 时调用 `retryFailure`（先写头再写体）；`prior`（幂等重放）与其他拒绝保持原信封。上游 429 走既有重试/耗尽映射，不经过该分支。

### 1.3 文档（README）

- 协议入口改为 `GET /v1/models`、`POST /v1/chat/completions`（普通与 SSE）、`POST /v1/embeddings`。
- 新增错误信封增量契约：仅新增 `error.param` 与 `Retry-After`/`error.retry_after_seconds`，不改变既有状态码、错误码、`error.type` 或 `request_id`，不新增错误码。
- 并发限额一节收窄：并发拒绝不返回 `Retry-After`；仅 tenant/key RPM 429 携带等待信息（上取整、最小 1 秒，时钟回拨保护时可能超过 60 秒）；calls/TPM/预算/上游 429 仍不返回。
- 重写“向量 / Embeddings”小节：入口存在、字段白名单、与聊天共享 tenant/key 额度、`input` 拒绝带 `error.param="input"`、合法单条/批量透传、RPM 等待字段同样适用。

### 1.4 测试（均在既有分组内）

- `internal/relay/embeddings_test.go`
  - `embeddingsRejects` 拒绝矩阵新增 `param` 期望；`input` 的八类输入（缺、null、空串、空数组、非字符串元素、token 数组、数字、对象）断言 `param=="input"`，其他拒绝断言键不存在；同时断言 `error.type=relay_error`、`request_id` 与 `X-Request-ID` 一致、`rejected` 记录零尝试、上游零派发、两个 scope 的用量不变。
  - `embeddingsContract` 成功路径断言响应头无 `Retry-After` 且体无 `param`/`retry_after_seconds`。
  - `vectorReject` 改为读取响应头与体，统一调用 `rejectWaitAssert`；`embeddingsLimitsMixed` 的 tenant RPM 拒绝同样校验等待字段。
  - 新增 `gatewayHeaders`/`embedHeaders`，原 `gateway`/`embed` 保留为包装。
- `internal/relay/metering_regression_test.go`：`meteringReject` 改为读取头与体并调用 `rejectWaitAssert`——RPM 码要求头/体同值正整数，calls/TPM/并发/预算/400/503 断言无等待字段。新增 `generateHeaders`（位于 `console_contract_test.go`），原 `generate` 保留为包装。
- `internal/relay/rpm_retry_test.go`（新增，同包）
  - `TestRPMRetryAfterBoundary`：60/30/1/亚秒上取整/窗口前 1ns/窗口已过/实际时钟超前/回拨 90 秒；并校验“按秒等待到达或越过窗口结束、未越过整秒”。
  - `TestRPMRetryWindowInProcess`/`...ActualHTTP`：chat、embeddings × tenant、key 四组；RPM=1 填满后 429，`Retry-After ≥ 1` 且等于体字段，等于“有效窗口结束−实际时钟”的上取整（固定 08:00:30 → 30 秒）；拒绝零派发、用量不变；推进该秒数后同一请求成功，新分钟 RPM=1、月 calls=2、费用=14。
  - `TestRPMRetryRollbackInProcess`/`...ActualHTTP`：先前进到 08:00:30 并回拨实际时钟到 07:59:30，得到 90 秒；`秒数−1`（08:00:59）仍 429 且等待为 1 秒，`秒数`（08:01:00）成功；同租户第二把 Key（Key 级额度留空）在第一把被拒期间成功且只增加自身用量；聊天预热 + 向量读取证明共享窗口。
  - `TestRPMUpstreamRateLimitNoWaitInProcess`/`...ActualHTTP`：受控上游恒返 429 → 既有 502 `upstream_attempts_exhausted`，无 `Retry-After`/`retry_after_seconds`。
  - `assertLegacyEnvelope`：用仅含 `message`/`type`/`code`/`request_id` 的旧式结构解析本期 400 与 429，验证增量键不破坏旧解析。
- `internal/relay/console_process_test.go`、`metering_regression_test.go`：两处直接调用 `store.admit` 适配新增返回值（仅编译适配，断言不变）。

## 2. AC → 持久用例与运行证据

| AC | 持久用例/断言 | 本地执行结果 |
|---|---|---|
| AC-1 | `TestEmbeddingsRejectsInProcess`（15 个拒绝场景含 `param` 矩阵与用量不变）；`TestEmbeddingsRejectsActualHTTP` | InProcess 通过；ActualHTTP 本沙箱跳过（见 §3） |
| AC-2 | `TestEmbeddingsContractInProcess`（单条/批量透传、`data[i].index`、成功无新增字段）；既有 `TestMetering*`/`TestConsoleGovernanceInProcess` 聊天成功 | 通过 |
| AC-3 | `TestRPMRetryWindowInProcess`（chat/embeddings × tenant/key）；`TestRPMRetryWindowActualHTTP`；`TestMeteringWindowsInProcess/*/rpm`、`TestEmbeddingsRateDimensionsInProcess/key_rpm`、`TestEmbeddingsWindowRecoveryInProcess`（经 `rejectWaitAssert` 增强） | InProcess 通过；ActualHTTP 本沙箱跳过 |
| AC-4 | `TestRPMRetryRollbackInProcess`；`TestRPMRetryAfterBoundary/hold_forward_rollback` | 通过（90 秒、早 1 秒仍 429、满额成功、第二 Key 隔离） |
| AC-5 | `TestRPMUpstreamRateLimitNoWaitInProcess`；`assertLegacyEnvelope`（400/429）；`meteringReject`/`vectorReject` 的非 RPM 无等待断言；`go run ./tests/errorcodes`；README diff | 通过；错误码覆盖 133 个、无新增必需条目 |

## 3. 实际执行的命令与结果

| 命令 | 结果 |
|---|---|
| `make format-check` | 通过 |
| `make vet` | 通过 |
| `make build` | 通过（`bin/model-relay`） |
| `go test -count=1 ./internal/relay -run 'TestEmbeddingsRejects\|TestEmbeddingsContract\|TestRPM'` | `ok`（全部通过） |
| `go test -count=1 ./internal/relay -run 'TestEmbeddings.*InProcess\|TestMetering.*InProcess\|TestConsoleGovernanceInProcess'` | `ok` |
| `go test -race -count=1 ./internal/relay -run 'TestEmbeddings.*InProcess\|TestMetering.*InProcess\|TestRPM.*'` | `ok 135.988s`（退出 0） |
| `go run ./tests/errorcodes` | 退出 0，`error code coverage: 133 codes` |
| 项目浏览器测试 `run scope=default`（console，1280/1440/390） | 退出 0；`BROWSER_CONSOLE ... result=passed` 三视口均通过，`elapsed_ms=331213`（in-process production handler） |
| `go test -count=1 -timeout=15m ./internal/relay`（全包诊断） | 仅真实 HTTP/真实进程用例失败，全部为 `listen tcp 127.0.0.1:0: bind: operation not permitted`；无其他断言失败 |

受控时钟回执（`-v` 日志摘录，脱敏）：

```text
RPM_RETRY endpoint=chat scope=tenant code=tenant_rpm_exceeded wall=2026-10-15T08:00:30Z effective=2026-10-15T08:00:30Z window_end=2026-10-15T08:01:00Z seconds=30 retry_succeeded=true real_http=false
RPM_RETRY endpoint=chat scope=key code=key_rpm_exceeded ... seconds=30 retry_succeeded=true
RPM_RETRY endpoint=embeddings scope=tenant code=tenant_rpm_exceeded ... seconds=30 retry_succeeded=true
RPM_RETRY endpoint=embeddings scope=key code=key_rpm_exceeded ... seconds=30 retry_succeeded=true
RPM_RETRY_ROLLBACK code=key_rpm_exceeded seconds=90 early_retry=429 full_wait=200 second_key_isolated=true real_http=false
RPM_UPSTREAM_429 status=502 code=upstream_attempts_exhausted wait_fields=absent real_http=false
```

## 4. 沙箱限制与待宿主执行

- 本会话不能监听本地端口（`bind: operation not permitted`），`*ActualHTTP` 与真实进程用例被 `skipWithoutListener` 跳过或按其既有方式失败。真实 HTTP 监听变体、`make verify-change`（预期选中 `core`、`go-relay`、`browser-console-quick`）由固定的宿主回归 Connector 执行；不能把本地的跳过当作真实 HTTP 通过。
- 设计预期命中 `core`、`go-relay`、`browser-console-quick`；未改动 `tests/change-rules.json`、`architecture.json`、`cmd/**`、`web/**`。
- 待验：AC-1/AC-3/AC-4 的真实 HTTP 变体（响应头与体在真实监听下一致）由固定回归给出回执；`browser-console-quick` 已由本会话的项目浏览器测试在 1280/1440/390 通过，固定回归仍会再跑一次。
- 视觉证据：本任务无界面视觉或交互变化，`visual_evidence=not_applicable`。

## 5. 未决与后续范围

- 其他请求字段的 `error.param`、calls 月窗口的恢复时点、语音入口的 RPM 等待字段均为后续独立范围，本期未实现也不承诺。
- 上游供应商 429 仍按既有“临时失败→换候选→耗尽”映射（最终 502 `upstream_attempts_exhausted`），本期不附加等待字段。

## 6. 整合基线 f1b4105（执行 21，人工回退重入）

- 合并状态：`MERGE_HEAD=f1b4105b6cadadb0f68eb8758dd300a6d46fb79c`，任务分支 head `cdb4442e19f72e6482f5f3852e60e2ca6edca74f`；仅 `README.md` 与 `internal/relay/accounting.go` 冲突。
- 结论：**实现完成**。两处冲突按设计 §10.2/§10.3 以并集方式解决，工作树无冲突标记；#186 分层预算隔离、既有协议/错误码与本期 `error.param`、RPM 等待字段同时保留。未改权限、计费、共享速率口径、状态码或错误码。

### 6.1 冲突解决（实际代码）

- `internal/relay/accounting.go`：冲突段整段取 f1b4105 的 `feeBudgetScope`/`pendingFeeBlock` 按层待核实判定，两个返回补第 4 个 `0`；删除 HEAD 侧旧的 `historical_usage_pending`/`unbounded_usage_pending` 租户级整体阻塞。`bounded` 保留，后续价格/边界逻辑仍使用；`admitWith`/`admit` 全部返回为 4 值，RPM 分支仍仅在 `tenant_rpm_exceeded`/`key_rpm_exceeded` 计算 `rpmRetryAfter`。
- `README.md`：冲突段合并为三档并存——并发限额无 `Retry-After`；上游冷却 503 按既有说明返回 `Retry-After`；仅 tenant/key RPM 429 返回 `Retry-After` + 同值 `error.retry_after_seconds`，calls/TPM/预算与上游 429 不带等待字段。

### 6.2 AC-6 增量负断言（不改既有断言）

- `metering_regression_test.go`：`meteringReceipt` 增加 `header http.Header`，由 `meteringContend` 与 `meteringContextChat` 的进程内/真实 HTTP 两条返回路径填充（既有字段与断言不变）。
- `rpm_retry_test.go` 的 `assertNoWait` 增补“`error.param` 必须不存在”；该 helper 现有调用点均为 RPM/上游 429、并发、TPM、calls、预算与非字段 400/503，扩展后仍成立。
- 负断言接入：`pendingReject`（`key_unbounded_usage_pending`、`tenant_unbounded_usage_pending`、`trusted_bound_required` 503）、`meteringHistoricalPendingScope` 的两条 503（其 `call` 闭包改为返回响应头）、`meteringBudgetKeyIsolation`/`BudgetTerminal`/`BudgetInFlight`/`BudgetChatCompetition` 的 `key_budget_exceeded`/`tenant_budget_exceeded` 429。断言这些拒绝不带 `Retry-After`、`error.retry_after_seconds`、`error.param`。
- 未修改数据库记录、未直接写 `legacy_pending`；历史待核实仍经 schema2 + 控制台升级入口构造。

### 6.3 实际执行的命令与结果

| 命令 | 结果 |
|---|---|
| `gofmt -l internal/relay/accounting.go internal/relay/metering_regression_test.go internal/relay/rpm_retry_test.go` | 无输出（已格式化） |
| `make format-check && make vet && make build` | 退出 0（见 `development/evidence/merge-fixed-checks.log`） |
| `go run ./tests/errorcodes` | 退出 0，`error code coverage: 134 codes`（见 `development/evidence/merge-errorcodes.log`） |
| `go test -race -count=1 -v -run '...' ./internal/relay`（AC-1/AC-3/AC-4/AC-6 定向，见 6.4） | 退出 0，83 个 PASS、0 FAIL（47.066s，见 `development/evidence/merge-targeted-tests.log`） |

说明：工作区存在旧 QA 遗留的 Git 忽略探针目录 `test-results/qa8-tmp/probe`（引用已被整合基线改签名的 `embeddingsInstallation`，使 `go vet ./...` 失败）。已将整个 `test-results/qa8-tmp` 移出仓库到 `$TMPDIR` 隔离后重跑，`make vet` 与 `make build` 通过；产品源码与测试未因此改动。`make verify-change` 由自动化回归节点在宿主执行。

### 6.4 AC → 用例 → 本次结果

| AC | 持久用例 | 本次结果 |
|---|---|---|
| AC-1 | `TestEmbeddingsRejectsInProcess`、`TestEmbeddingsContractInProcess` | PASS |
| AC-2 | `TestEmbeddingsContractInProcess`（合法单条/批量）、`TestEmbeddingsLedgerInProcess`、`TestConsoleGovernanceInProcess` | PASS |
| AC-3 | `TestRPMRetryWindowInProcess`（chat/embeddings × tenant/key）、`TestEmbeddingsLimitsMixedInProcess`、`TestEmbeddingsRateDimensionsInProcess`、`TestEmbeddingsWindowRecoveryInProcess`、`TestMeteringWindowsInProcess` | PASS；`RPM_RETRY ... seconds=30 retry_succeeded=true` |
| AC-4 | `TestRPMRetryRollbackInProcess`、`TestEmbeddingsKeyIsolationInProcess` | PASS；`RPM_RETRY_ROLLBACK seconds=90 early_retry=429 full_wait=200 second_key_isolated=true` |
| AC-5 | `TestRPMUpstreamRateLimitNoWaitInProcess`、`assertLegacyEnvelope`、`tests/errorcodes` | PASS；`RPM_UPSTREAM_429 status=502 code=upstream_attempts_exhausted wait_fields=absent`，错误码覆盖 134 |
| AC-6 | `TestPendingBudgetScope`、`TestMeteringPendingScopeInProcess`、`TestMeteringHistoricalPendingScopeInProcess`、`TestMeteringBudgetKeyIsolationInProcess`、`TestMeteringBudgetTerminalInProcess`、`TestMeteringBudgetInFlightInProcess`、`TestMeteringBudgetChatCompetitionInProcess` | PASS；`PENDING_REJECT ... status=503`、`METERING_BUDGET_KEY_ISOLATION ... rejected_consumed=0`、`PENDING_SCOPE historical ...` |

### 6.5 待宿主执行与范围

- 真实 HTTP 监听变体（`*ActualHTTP`）与正式 `make verify-change`（预期 `core`、`go-relay`、`browser-console-quick`）由固定宿主回归 Connector 执行；本会话沙箱不能监听本地端口，跳过不算通过。
- 本任务整体无界面视觉或交互变化，`visual_evidence=not_applicable`。
- 无产品侧未决问题；不新建 PR、不合并，按平台更新原 PR #197。
