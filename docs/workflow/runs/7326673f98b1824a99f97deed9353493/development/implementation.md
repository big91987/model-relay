# 实现记录：聊天与向量 Key 速率限制核对与补齐（Issue #146，Run 7326673f98b1824a99f97deed9353493）

- 日期 2026-12-01；基线 main `e7ff735921551a3bd224b880b222e4750b84116b`
- 改动性质：**纯验证覆盖补齐（D1–D8），产品代码零改动**。改动文件仅两个：
  - `internal/relay/embeddings_test.go`：`vectorUpstream` 增 mode 9/10（500 已报 usage / 500 无 usage）；新增 `vectorReject`、`vectorContend`、`embedContext` 三个文件内辅助；新增 5 组测试函数（InProcess + ActualHTTP 双入口）；`embeddingsLimitsMixed` 三处纯增扩展（零派发断言、key 级窗口观察、日志）。
  - `internal/relay/metering_regression_test.go`：文件尾新增 `TestMeteringMonthWindow{InProcess,ActualHTTP}`（既有函数零改动）。
- 架构：全部为 `internal/relay/*_test.go`（archcheck 排除清单内，无新包/边界）→ architecture.json 不需更新。选测：verify-change 实测命中 `relay-go-tests` 规则 → `core` + `go-relay` 组，与设计 §1 预期一致，`tests/change-rules.json` 未改。

## AC → 用例 → 已执行结果

| AC | 用例（同文件函数 → subtest） | 本地已执行结果 | 待宿主执行 |
| --- | --- | --- | --- |
| AC-1.2 向量 TPM 独立拒绝（input-only 等值） | `TestEmbeddingsRateDimensionsInProcess/tenant_tpm`、`/key_tpm`（warmup 7 + 预留 120 = 127 等值接纳，第 3 次 429 `*_tpm_exceeded`） | ✅ PASS（含 `VECTOR_TPM_EQUALITY` 证据行） | ActualHTTP 同名入口 |
| AC-1.3 calls 独立拒绝（两侧） | `…RateDimensions…/tenant_calls`、`/key_calls`（2 接纳 → 第 3 次 429 `*_calls_exceeded`） | ✅ PASS | 同上 |
| AC-2.1 Key 级拒绝 | `…RateDimensions…/key_rpm`、`/key_tpm` | ✅ PASS | 同上 |
| AC-1.4 维度/级互不串扰 + 派发零增量 | `vectorReject` 全量断言（双 scope 逐字段不变 + hits 零增量 + 同 id rejected 证据），全部新拒绝用例复用 | ✅ PASS | 同上 |
| AC-2.2 并发接纳 | `TestEmbeddingsCompetitionInProcess`（8 竞争恰 1 接纳、7 拒 id 互异、占用 `{Calls:3,RPM:3,TPM:247,Concurrency:2,Reserved:240}`、终态 `{Calls:3,RPM:3,TPM:21,Fee:21}`、key 镜像 tenant） | ✅ PASS（`VECTOR_COMPETITION`） | 同上 |
| AC-2.3 Key 隔离 | `TestEmbeddingsKeyIsolationInProcess`（key1 耗尽不泄漏 key2；key1+key2 逐字段之和 == tenant 池；独立租户第三把 key 不消费原池） | ✅ PASS（`VECTOR_KEY_ISOLATION`） | 同上 |
| AC-2.4 轮换不重置 | `TestEmbeddingsRotationNonResetInProcess`（轮换后用量逐字段不变；新 secret 接纳至等值；旧/新 secret 同边界 429；rotated key 详情 revision=2、generations=2） | ✅ PASS（`VECTOR_ROTATION`） | 同上 |
| AC-3.1 向量分钟恢复 | `TestEmbeddingsWindowRecoveryInProcess/{tenant,key}`（RPM 拒 → +1min 恢复；恢复后 `{Calls:3,RPM:1,TPM:7,Fee:21}`：calls/fee 月计数保留、RPM 仅新分钟） | ✅ PASS（`VECTOR_WINDOW_RECOVERY`） | 同上 |
| AC-3.2 calls 月窗恢复（chat，双 scope） | `TestMeteringMonthWindow{InProcess,ActualHTTP}/{tenant,key}`（等值 2 → 拒 → Store 至 2026-11 → 同 body 接纳 `{Calls:1,RPM:1,TPM:7,Fee:7}` → 再等值 2 → 再拒；新月窗口重新武装） | ✅ PASS（`METERING_MONTH` + `METERING_SNAPSHOT`/`METERING_REJECT` 既有证据行） | ActualHTTP 同名入口 |
| AC-4.2 向量上游失败口径 | `TestEmbeddingsFailureAccountingInProcess/reported_usage_failure`（mode 9：attempts=3 每 attempt usage 7/0/7、pending=0、预留 0、`{Calls:1,RPM:1,TPM:21,Fee:21}`）、`/unknown_usage_failure`（mode 10：pending=3、tokens_reserved=144、fee_reserved=144、`{Calls:1,RPM:1,TPM:144,Reserved:144,Pending:3}`） | ✅ PASS（`VECTOR_FAILURE`） | 同上 |
| AC-4.3 向量客户端取消 | `…FailureAccounting…/client_canceled`（在飞 120 预留观察 → cancel → `state=canceled`/`client_canceled`、attempts=1、零重放 hits=1、并发释放、预留按取消结算保持 `{TPM:48,Reserved:48,Pending:1}`；+1min 后 `RPM=0`、`Calls` 保留） | ✅ PASS（`VECTOR_CANCEL`） | 同上 |
| AC-1.1 混合计数 Key 级观察 | `embeddingsLimitsMixed` 扩展：key 级 `{Calls:2,RPM:2,TPM:14,Fee:14}` 共窗观察 + 拒绝派发零增量 | ✅ PASS | 同上 |
| AC-4.1/4.4/5.1/5.2/5.3/6.1 既有回归保持 | 既有函数一字未改（`metering_regression_test.go` 仅文件尾新增；embeddings 既有函数仅 §4.8 三处纯增）；`upstream_rate_limited` 映射未动；无新增错误码/状态码 | ✅ 全量套件通过（见下） | — |

## 已执行的验证

1. `make verify-change`（`VERIFY_CHANGE_BASE=e7ff735…`）：选测 `core`（format-check/vet/build 全 exit=0）+ `go-relay`（rule relay-go-tests，触发路径 `internal/relay/embeddings_test.go`）。`go-relay` 352s，150 个失败**全部**为 `real HTTP listener unavailable: bind: operation not permitted`（本沙箱禁端口绑定），零断言失败、零 race 失败（回执 `test-results/verification/20261201T154348Z-2058981104`）。
2. 补充本地全量：`go test -race -count=1 ./internal/relay -parallel=4 -skip '^(<go-relay 回执中 150 个监听受限顶层用例>)$'` → **ok 221.4s**，覆盖全部 InProcess 用例（含本轮 14 个新入口与全部既有回归）。skip 名单即宿主 ActualHTTP 待执行集合，逐条来自回执失败清单，无手工挑选。
3. ActualHTTP 双模式：embeddings 系在沙箱按既有 `skipWithoutListener` 跳过（既有惯例）；metering 系与其同文件兄弟一致（`localServer` Fatal）。**ActualHTTP 全部由固定 Connector 在宿主执行**，非本轮跳过判定的例外。

## 设计数字的三处实现级修正（语义不变，均记录）

1. **§4.3 "tenant RPM=2" 与其自身占用快照 `{RPM:3}` 矛盾**：编排含 warmup + 1 路在飞后竞争恰余 1 槽，实现取 **RPM=3**（快照自洽：`{Calls:3,RPM:3,TPM:247,…}` 实测复现）。
2. **§4.2/占用断言的 Pending**：设计快照省略了 Pending；在飞 admission `pending=0`（结算后才置 1，与 `meteringSafety` 既有断言一致），实现断言含 `Pending:0`。
3. **§4.2 "Calls 保留为 4" 算术修正**：被拒请求不产生 admission（R3），编排 2 填充 + 1 恢复 = **3** 次接纳，`{Calls:3,Fee:21}`；「calls 月计数跨分钟保留、不随分钟重置」语义由 Calls=3 ≠ 1 证明，design 笔误不影响 AC-3.1 判定。

另两处实现选择（§4 前言「每组独立 fixture，subtest 间零耦合」）：

- §4.6 三 case 以**独立 fixture 子测试**实现：设计表中 A `{Calls:1,TPM:21}`、C `{Calls:1,TPM:48}` 等数字仅在独立 fixture 下成立（TPM/Reserved/Pending 为全窗口累计，单 fixture 顺序叠加会污染数字）。
- §4.5 轮换尾部「keys 列表单条目」改为 **rotated key 单 key 详情断言**（revision=2、generations=2）：embeddings fixture 合法持有 governed+vector 两把应用 key，租户列表计数断言不适用（chat 侧 `sharedResourcesScenario` 是单 key fixture）。

## 设计风险点的实际处理（对应 design §6）

1. 月界耦合：`WindowRecovery`/`client_canceled` 先 `clock.Store(2026-10-15T08:00Z)` 再 +1min，跨月误判未发生；`MonthWindow` 直接 `Store(2026-11-01T00:02Z)` 完成跨月（调用 `D8` 复用 metering 起点贴月界）。
2. 500 重试放大：失败口径按 attempts=3 推导（`VECTOR_FAILURE` 两 mode 均实证 hits=3）。
3. PUT 全量替换：所有新 PUT 携带 `Hard:true` 与非目标维度既有值（tenant 保 `Budget:10000`、key 照 `meteringWindows` 保 `TPM:10000`）；revision 按实测约定（tenant 首行 rev=1、key 创建即 rev=1）。
4. 竞争确定性：warmup + 在飞先占满 N-1 槽再 gate 放行；`resourceWait`/`resourceFinish` 5s deadline，无 sleep 计步；defer 兜底 `releaseResources` + 收割（镜像 `meteringCompetition`）。
5. 取消结算时序：cancel 后 5s deadline 轮询 `workspace/requests/<id>` 至 `state=canceled`（镜像 `meteringCancellation`）；actual HTTP 下取消响应无头部，request_id 改从 workspace 列表回读。

## 必须保留的邻近行为（改动未触碰）

`Store.admit` 五维循环与 `overLimit` 等值语义、`usageFor` 窗口口径（calls=月/RPM·TPM·Fee=period、TPM/Reserved/Pending 全窗口累计）、embeddings input-only 预留与 `reserveOutput≡0`、取消/超时端点无关判定、`upstream_rate_limited` 映射、全部既有 metering/resource/clock/失败口径回归断言。

## 待宿主执行（固定增量回归 / 独立 QA）

- 固定 `go-relay` 组在宿主执行 `go test -race -count=1 ./internal/relay -parallel=4`：本轮 7 个新函数 × 14 个入口（InProcess + ActualHTTP）与全部既有 ActualHTTP 回归（本沙箱 150 项监听受限用例）。预期零失败；如失败以宿主日志为准。
- 独立 QA 核对：聊天/SSE/向量三维覆盖、`VECTOR_*`/`METERING_*` 证据行、受控结果不充当真实厂商证据（AC-6.1 无新增真实供应商验证范围）。
