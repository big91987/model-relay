# Issue #189 独立验收报告：明确 Embeddings 空输入字段与 RPM 重试时点

> 日期：2026-12-05（QA 节点执行 8）
> 仓库/分支：`github.com/big91987/model-relay` / `workflow/a7507b0b7bf69eec2774c5784394f579`
> 候选：head `1a7dce999829f6f65160acab1fd07d1e927a753e` + 未提交工作树改动（README、`internal/relay/{accounting,protocol,proxy,server}.go`、4 个既有测试文件、新增 `internal/relay/rpm_retry_test.go`）
> 验收模式：本期范围全量验收；固定回归与架构审查回执复用同版主机执行结果
> 结论：**Go**（无 P0/P1/P2/P3 缺陷；真实 HTTP 监听变体由同候选取样回执覆盖，本沙箱监听受限已单独记录）

## 1. 结论摘要

本期两条可观察契约均已按需求落地并在候选快照上验证：Embeddings 由 `input` 引起的本地 400 在保持状态码、错误码与 `request_id` 语义不变的前提下稳定返回 `error.param="input"`；tenant/key RPM 429 返回 `Retry-After` 头与同值 `error.retry_after_seconds`，值按服务器实际时钟到有效分钟窗口结束向上取整，回拨保护下不会提前，窗口恢复后同一请求成功，另一把 Key 不受影响。合法对话与向量调用、共享速率口径、权限与计费路径无回归。

固定回归 `make verify-change`（tests 执行 6）在主机以退出码 0 完成 `core`、`browser-console-quick`、`go-relay` 三组，真实 HTTP 用例（含本期新增 `*ActualHTTP`）实际执行并通过；架构审查（执行 7）对同一候选无新增发现、无未决项。本节点独立复跑了定向进程内用例、错误码覆盖与响应信封探针，并在沙箱允许范围内核对代码与回执；本沙箱不能监听本地端口，真实监听证据引用同候选的主机回执，不把跳过写成通过。

## 2. 被验版本与回执一致性

| 项 | 值 | 核对结果 |
|---|---|---|
| 分支 / base | `workflow/a7507b0b...` / `1a7dce999829f6f65160acab1fd07d1e927a753e` | 与 prepare、tests、code_review 回执一致 |
| 候选内容 | 9 个修改 + 1 个新增测试文件（`git status` 与 diff stat 见 `qa8-source-identity.txt`） | 本节点逐一审阅；工作树自固定回归后未变化 |
| 固定回归 | `test-results/verification/20261205T083738Z-3498159305`，gate_exit 0，08:37:38Z–09:13:15Z | 313 文件、go1.27.4；`source_before`/`source_after` 工作树哈希同为 `e94fcc9e…`，`candidate_unchanged=true` |
| 选测 | `core`（format-check/vet/build）、`browser-console-quick`、`go-relay`（`go test -race … ./internal/relay`），无 outside_rules | 与设计预期一致；三组均 exit 0，`failed_commands=0` |
| 架构审查 | base `1a7dce9`、candidate `97ef2ed2…`、`changed_paths=4`、`model_called=true`、`archcheck` exit 0 | `baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`architecture_model_status=no_findings`，`source_unchanged=true`；基线无待处置发现 |
| 依赖 | playwright 1.59.1、chromium 147、node 26.13.0（候选内 node_modules） | 来自固定回归 dependency-probe |

本节点在本轮开始后重新计算了 10 个候选文件的 sha256（`qa8-source-identity.txt`），核对固定回归的源哈希前后一致且文件修改时间早于回归启动，未发现候选被替换或事后改写。

## 3. 验收矩阵（关键 AC 原文 · 实际断言 · 证据）

结果类型：`API-E2E`=真实 HTTP；`Contract`=生产 handler 契约断言；`Static`=代码/文档审阅；`Receipt`=复用同版固定回执。

| ID | 基线要求（AC 原文要点） | 实际断言 | 证据 | 结果 |
|---|---|---|---|---|
| **AC-1** | 经正式服务入口 `POST /v1/embeddings` 依次提交缺 `input`、`input:null`、`input:""`、`input:[]`、数组含非字符串元素、token 数组，每次使用已授权 Key 与合法 `model`；每次均为 HTTP 400，`error.code=invalid_request`、`error.type=relay_error`、`error.param="input"`；`request_id` 与 `X-Request-ID` 一致；留 `rejected` 记录且上游派发计数零增量；RPM/TPM/费用不变 | 15 个拒绝用例：`input` 八类（缺/null/空串/空数组/非字符串元素/token 数组/数字/对象）断言 `param=="input"`；`model`、坏 JSON、`dimensions`、`encoding_format`、`user`、白名单外字段断言 **无** `param`；全部 400、`invalid_request`/`unsupported_field` 不变；`assertLegacyEnvelope` 验证旧式结构可解析；`requestDetail` 断言 `state=rejected`、`error_code` 一致、`attempts` 为空；上游命中计数不变；tenant/key 用量为零 | 独立：`qa8-inprocess.log`（`TestEmbeddingsRejectsInProcess` 15 子用例 PASS）+ `qa8-response-evidence.log`（6 类输入逐条记录 400/`param:"input"`/ID 一致）；同版真实 HTTP：`qa8-fixed-regression-excerpt.log` 第 27 行（`TestEmbeddingsRejectsActualHTTP` PASS） | **Pass** |
| **AC-2** | 同一 Key 提交合法单条字符串与非空字符串数组（≥2 条）向量请求；另发合法聊天请求；向量 200、`data` 条数与输入一致且 `data[i].index==i`、上游透传；聊天仍 200；响应不含新增字段；用量与计费口径与基线一致 | `TestEmbeddingsContract` 断言单条/3 条批量响应逐字节等于受控上游成功体，`data[i].index==i`、维度数正确；成功响应无 `param`/`retry_after_seconds`/`Retry-After`；记录 prompt 7/21、fee 7；聊天成功用例由全包回归覆盖 | 独立：`qa8-inprocess.log`（`TestEmbeddingsContractInProcess` PASS）+ `qa8-response-evidence.log`（合法单条 200、`param_present=false`）；同版真实 HTTP：excerpt 第 28 行（`TestEmbeddingsContractActualHTTP` PASS） | **Pass** |
| **AC-3** | 对 `/v1/embeddings` 与 `/v1/chat/completions` 各覆盖 tenant/key 两级 RPM：RPM=1 填满后下一请求 429 为对应 `*_rpm_exceeded`；`Retry-After` ≥1 整数、体内字段与头相等、等于“有效窗口结束−服务器实际时钟”上取整；拒绝不派发、不增加 RPM/TPM/费用；按该秒数推进后同一请求成功，新分钟 RPM 从新窗口计数，月 calls 与已结算费用保留 | 四组（chat/embeddings × tenant/key）固定 08:00:30，断言 `Retry-After=30` 且 `wall+30s==08:01:00`、头体相等、legacy 可解析、rejected 记录零尝试、用量前后不变；推进 30 秒后 200，tenant/key 均 `Calls=2,RPM=1,TPM=7,Fee=14`；边界表覆盖 60/30/1、亚秒上取整、窗口前 1ns、窗口已过、实际时钟超前、回拨 90 秒，并验证等待落点不早于窗口结束且不越过整秒 | 独立：`qa8-inprocess.log`（`TestRPMRetryWindowInProcess` 4 子用例 PASS、`TestRPMRetryAfterBoundary` 8 子用例 PASS、`TestEmbeddingsLimitsMixedInProcess`/`TestEmbeddingsWindowRecoveryInProcess`/`TestMeteringWindowsInProcess` PASS）+ `qa8-response-evidence.log`（429 `error={"…retry_after_seconds":30}`、头 `"30"`、`ceiling_exact=true`）；同版真实 HTTP：`real_http=true` 四行 + excerpt 第 24 行（`TestRPMRetryWindowActualHTTP` PASS） | **Pass** |
| **AC-4** | 构造有效时钟领先实际时钟的回拨场景：填满 RPM 后回拨实际时钟取得 429 等待秒数；在“秒数−1”和“等于秒数”时重试；另备第二把 Key（Key 级额度充足、租户 RPM 仍有余量）在拒绝期间调用。秒数−1 仍 429；等于秒数成功；第一把 Key 拒绝不改变已用 RPM；第二把 Key 成功且只增加自身用量；共享聊天/向量窗口口径不变 | 回拨后 90 秒；`08:00:59` 重试仍 429（等待 1 秒），第一把 Key 用量不变；`08:01:00` 成功，key `Calls=2,RPM=1,TPM=7,Fee=14`；第二把 Key 在拒绝窗口内 200 且只计 `Calls=1,Fee=7`；tenant 共享窗口 `Calls=3,RPM=1,TPM=7,Fee=21`；聊天预热 + 向量拒绝证明共用分钟账户 | 独立：`qa8-inprocess.log`（`TestRPMRetryRollbackInProcess` PASS，日志 `seconds=90 early_retry=429 full_wait=200 second_key_isolated=true`）；同版真实 HTTP：excerpt 第 21 行（`real_http=true`）与第 25 行（`TestRPMRetryRollbackActualHTTP` PASS） | **Pass** |
| **AC-5** | 运行 `make verify-change`；代表性既有错误（401/403/404/400 `unsupported_field`/413/非 RPM 429/502/503）状态与错误码不变；旧式客户端结构解析本期 400/429；错误码词典覆盖通过且无新增条目；README 与 R3 一致；真实 HTTP 集成实际执行且无跳过/弱化断言；既有回归全部通过 | 全包 `go test -race` 退出 0（含数百个既有错误/计量/控制台用例）；新增断言只增不减：calls/TPM/budget/上游 429/并发 429 均断言无等待字段；`assertLegacyEnvelope` 用于 400、429、502 与并发 429；`go run ./tests/errorcodes` 退出 0、133 个错误码、无新增必需条目；README 明确仅 tenant/key RPM 携带等待字段，calls/TPM/预算/上游 429 不携带 | 固定回执：excerpt 第 1–11、22–23、32–33 行（`GATE_END exit=0`、`TestRPMUpstreamRateLimitNoWaitActualHTTP` PASS、`RPM_UPSTREAM_429 … wait_fields=absent`）；独立：`qa8-errorcodes.log`；独立探针：`qa8-probe-concurrency-nonrpm.log`（`tenant_concurrency_exceeded` 429 头/体均无等待字段、legacy 可解析）；README 审阅（`qa8-source-identity.txt` 中 README 哈希） | **Pass** |

补充的“非 RPM 429 无等待字段”直接证据由 QA 探针补齐（并发 429）；calls/TPM 由 `meteringReject`、budget 由 `vectorReject`、上游 429 由 `TestRPMUpstreamRateLimitNoWait*` 覆盖，均为新增/增强断言而非弱化。

## 4. 反例检查（断言在失败条件下是否仍会通过）

| AC 结论 | 若实现错误，现有断言是否失败 | 判定 |
|---|---|---|
| `input` 拒绝定位 `input` | 缺 `param`：`!hasParam` → `input rejection param` 失败；`param` 值为其他字段：`param != item.param` 失败；错误地给非 `input` 拒绝加 `param`：`unexpected param` 失败；状态码/错误码/`type`/ID 改变：对应断言失败 | 断言有效 |
| 合法调用无新增字段 | 成功体出现 `param`/`retry_after_seconds` 或头出现 `Retry-After` 即失败；`data` 条数/顺序错误失败 | 断言有效 |
| RPM 等待秒数正确且不提前 | 等待秒数用有效时钟而非实际时钟：回拨用例期望 90、实际会 ≤60 → 失败；未向上取整：窗口前 1ns/亚秒用例失败；窗口结束前放行：`status != 429` 失败；秒数−1 放行：`early retry admitted` 失败 | 断言有效 |
| 仅 RPM 429 带等待字段 | calls/TPM/budget/上游 429 与 QA 并发探针均断言头/体不存在等待字段；`retryAfter` 只由两个 RPM 码的 switch 产生 | 断言有效 |
| 旧式 SDK 兼容 | `assertLegacyEnvelope` 用仅含 `message/type/code/request_id` 的结构解析并校验字段，新增键存在不影响；若基础键缺失/类型改变则失败 | 断言有效 |
| 错误映射回归 | 全包既有用例与 `tests/errorcodes` 失败会直接令固定回执非 0；固定回执 `failed_commands=0` | 断言有效 |

未发现“AC 要求失败但断言仍通过”的项。

## 5. 缺陷

无新增 P0–P3 缺陷；无复发、无遗留待研发处理项。

## 6. 未执行、受限与替代证据

| 项 | 状态 | 原因与替代 |
|---|---|---|
| 本节点亲自执行真实 HTTP 监听变体（`TestEmbeddingsRejectsActualHTTP`、`TestRPMRetryWindowActualHTTP`、`TestRPMRetryRollbackActualHTTP`、`TestRPMUpstreamRateLimitNoWaitActualHTTP`） | **Not Run（Blocked）** | QA 沙箱不允许本地端口监听：`listen tcp 127.0.0.1:0: bind: operation not permitted`，用例按既有 `skipWithoutListener` 跳过（`qa8-actualhttp-sandbox.log`，14 行 SKIP）。替代证据为**同一候选**在主机 Connector 的固定回归：上述四个 `*ActualHTTP` 全部实际执行并 PASS（excerpt 第 16–21 行为 `real_http=true` 日志，第 24–27 行为 PASS 行）。不以本节点跳过充当通过。 |
| 真实供应商联调 | Not Run（非本期范围） | 本期为网关本地行为，受控上游足以证明；固定回执中 `REAL_*` 私有组 `not_run reason=private_config_absent`，不冒充厂商证据。 |
| 界面视觉/交互 | Not Applicable | 本期无前端、文案或管理台变化；`browser-console-quick` 已在主机 1280/1440/390 三视口通过（excerpt 第 5–8 行）。`visual_evidence=not_applicable`。 |
| 固定回执中的 `TestConsoleClockRecoveryWorker` SKIP | 与本单无关的既有跳过 | 唯一 SKIP；不涉及本期 AC，未发现其他跳过或 FAIL。 |

## 7. 阶段边界

- 本期承诺：Embeddings `input` 拒绝的 `error.param`；tenant/key RPM 429 的 `Retry-After` + `retry_after_seconds`；文档同步。
- 明确不在本期：其他字段的 `param`、calls/TPM/并发/预算/上游 429 的等待信息、语音入口等待字段、UI 展示等待秒数、真实供应商验证。均未作为通过依据。
- 未改变权限、计费、限额结构、共享速率口径、数据库 schema 与前端。

## 8. 环境恢复

- 本节点所有临时文件位于 Git 忽略的 `test-results/qa8-tmp/`（TMPDIR、GOCACHE、探针源码与日志）；探针通过 `go test -overlay` 注入，未写入 `internal/relay` 源目录，未修改产品候选。
- 事件性共享资源未使用：所有用例使用进程内/临时目录夹具与受控上游；无用户配置上游、数据库或端口残留。
- 本轮结束时 `git status` 仍为原本的 9 个修改 + 1 个新增测试 + 任务文档目录（见 `qa8-source-identity.txt`）。

## 9. 质量趋势

本单为 Issue #189 的首轮独立验收，无上轮 QA 基线可对照。相对基线 `0b1e810`/head `1a7dce9`：新增 1 个持久测试文件与多处增强断言（均进入既有 `go-relay` 组），无断言删除或弱化；固定回归全包退出 0；无新增缺陷。剩余风险仅为沙箱监听限制，已由同候选主机回执覆盖，不影响候选质量结论。

## 10. Go / No-Go

**Go。** 本期 5 条 AC 均有同候选的直接行为证据（独立进程内执行 + 同版主机真实 HTTP 回执），未发现未关闭缺陷；P2/P3 无。可进入下一阶段人工确认。

## 11. 证据索引

| 文件 | 内容 |
|---|---|
| `qa/evidence/qa8-fixed-regression-excerpt.log` | 固定回归选测、三组退出码、浏览器三视口、真实 HTTP PASS、`RPM_RETRY`/`RPM_UPSTREAM_429` 脱敏日志、`GATE_END` |
| `qa/evidence/qa8-inprocess.log` | 本节点独立定向进程内用例（AC-1～AC-5 映射用例）完整 `-v` 输出 |
| `qa/evidence/qa8-actualhttp-sandbox.log` | 本节点真实 HTTP 变体的沙箱跳过记录（EPERM） |
| `qa/evidence/qa8-response-evidence.log` | QA 探针：AC-1 逐类响应信封与 ID 一致性、AC-2 合法调用、AC-3 429 头/体/窗口换算 |
| `qa/evidence/qa8-probe-concurrency-nonrpm.log` | QA 探针：并发 429 无等待字段、legacy 可解析 |
| `qa/evidence/qa8-errorcodes.log` | `go run ./tests/errorcodes` 输出（133 codes，退出 0） |
| `qa/evidence/qa8-source-identity.txt` | 分支/head/diff stat/文件哈希与两份同版回执字段 |
| `qa/evidence/qa8-probe_test.go.txt` | QA 探针源码（复跑时恢复为 `internal/relay/zz_qa_probe_test.go`，用 `go test -overlay` 注入） |

复跑探针示例（文件恢复到上述路径后）：

```sh
# overlay.json: {"Replace":{"<repo>/internal/relay/zz_qa_probe_test.go":"<repo>/<此文件恢复路径>"}}
TMPDIR=$PWD/test-results/qa8-tmp GOCACHE=$PWD/test-results/qa8-tmp/gocache \
go test -overlay test-results/qa8-tmp/probe/overlay.json -count=1 -v \
  -run 'TestQAEvidenceEmbeddingsEnvelope|TestQAEvidenceRPMEnvelope|TestQANonRPMConcurrency429HasNoWait' ./internal/relay
```
