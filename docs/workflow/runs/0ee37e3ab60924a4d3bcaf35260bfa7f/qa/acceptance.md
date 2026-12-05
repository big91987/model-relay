# 独立验收报告：隔离同租户不同 Key 的待核实费用与硬预算（Issue #186）

- Run：`0ee37e3ab60924a4d3bcaf35260bfa7f`；节点 qa；执行 10；日期 2026-12-05
- 候选：分支 `workflow/0ee37e3ab60924a4d3bcaf35260bfa7f`，HEAD `0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853` + 6 个工作树改动文件（准入与错误码 2，持久测试 3，既有 UI 测试抢跑修复 1）
- 依据：`requirements.md`（执行 3）、`design.md`（执行 4）、`development/implementation.md`（执行 5/7）
- 结论：**验收通过**。AC-1～AC-5 均有受控上游下的正式入口证据；真实供应商 Not Run / 不适用。未发现需研发返工的缺陷。
- 证据边界：G112 原始 `budget-and-failure.json` 未随工作区提供，以 Issue #186 正文与基线源码为事实输入；受控上游只证明产品行为，不冒充真实供应商联调。

## 1. 版本与回执一致性

| 核对项 | 事实 | 结论 |
|---|---|---|
| 候选与分支 head | 测试回执（执行 8）`base_commit=0b1e8109…`、`test_scope=incremental`、`source_unchanged=true`；代码审查回执（执行 9）`candidate=4eca921f…`、`source_unchanged=true` | 同版 |
| 送审内容与回执候选 | 本地 `git diff 4eca921 -- internal web` 为空；`design.md`/`requirements.md`/`development/implementation.md` 与 4eca921 中版本 sha256 完全一致 | 同版 |
| 回执后是否再改候选 | 6 个改动文件 mtime 均早于测试开始 `2026-12-05T16:31:38+08:00`；测试与审查回执均声明源码未变 | 未被覆盖 |
| 变更范围 | 产品：`internal/relay/accounting.go`、`web/src/shared/error-codes.ts`；测试：`internal/relay/{metering_regression_test.go,embeddings_test.go}`、`web/tests/{errors.test.ts,model-import.test.tsx}`；无 schema、接口、页面、包边界变化 | 与设计一致 |
| 固定回归选组 | `core`（format-check/vet/build）、`node-react-components`（console-test）、`browser-console-quick`（3 视口）、`go-relay`（`-race` 全包）；四组 `exit=0`，`failed_commands=0` | 实际执行 |
| 架构审查 | `architecture_model_status=no_findings`，`baseline_findings=0`，`regressions=0`，`advisories=0`，`unresolved=0`，`archcheck=0`，`model_called=true`（1/1 批次） | 无架构问题 |

候选文件 sha256（供复核）：

```
b6da1707ebe599b3a1dd8223a3e18087cd9758e143700679c61d0143c027a0ea  internal/relay/accounting.go
b7846af77480f7575e00b37a24d5990c346694eb3c0b75dc86a0291a07e16dd5  internal/relay/embeddings_test.go
d04684a81ee0e65784944de27d802847e4f5528a5026a4e100f7a8867dbb9887  internal/relay/metering_regression_test.go
25b88ce9a92b83cdb8a66cd7b517f82dfbf23d4438d12a52e20cf21cf00e61a1  web/src/shared/error-codes.ts
d6fa8e40b616c45b9004034c95290d5d8e4ce23bb2196efca3289e9dd6b80594  web/tests/errors.test.ts
a4f51efb33290d4a86a3e2c7d795c37796f9a9e1dbef81456af1ea1e80a9b080  web/tests/model-import.test.tsx
```

## 2. 按 AC 的验收结果

证据类型：**独立实测**＝本轮在候选上亲自运行；**同版回执复核**＝执行 8 固定回归回执中同版本的真实执行；**未验**＝本轮未取得证据。

| AC | 结果 | 证据与说明 |
|---|---|---|
| AC-1.1 B 的合法调用不被 A 的待确认费用阻断 | 通过 | 独立实测 `TestMeteringPendingScopeInProcess/key_isolation`：B（独立硬预算 207）200、上游派发 +1、B 结算 `{Calls:1,RPM:1,TPM:7,Fee:7}`、A `pending=1` 不变。同版回执 `.../ActualHTTP/key_isolation` 真实 listener：`key_b_status=200 key_b_dispatch=1 key_a_pending=1 key_a_unchanged=true real_http=true` |
| AC-1.2 自己的待确认仍阻断自己的 Key | 通过 | 独立实测 `key_self_block`：A 503 `key_unbounded_usage_pending`、派发 0、拒绝记录 `key_id=A`、attempts 0；同一场景 B 200。ActualHTTP 同码同派发数（`real_http=true`） |
| AC-1.3 A 的未知费用保持可见、不归零 | 通过 | 独立实测：请求详情 `pending=1`、`fee_reserved=0`、价格快照 `max_input=max_output=0`、charge entry `fee=0`；本轮补充用例 `TestQAPendingScopeVisibility` 额外确认账本导出 `fee_status=pending`、`pending=1`，且 Key/租户额度读数均为 `pending=1`、`fee=0`；核对后才转为 known（`tenant_shared_and_reconcile` 核对后 fee=7、pending=0） |
| AC-1.4 embeddings 与历史待确认同规则 | 通过 | 独立实测 `TestEmbeddingsPendingScopeInProcess`：B 200、派发 +1、A pending 保留；`key_self_block=key_unbounded_usage_pending`、`tenant_shared=tenant_unbounded_usage_pending`。独立实测 `TestMeteringHistoricalPendingScopeInProcess`：经 schema2 安装→正式 HTTP 调用→`UpgradeConsole` 迁移构造 `legacy_pending`，仅 Key 硬预算时 B 200，A 得 `key_historical_usage_pending`，租户硬预算后 B 得 `tenant_historical_usage_pending`，核对后 B 恢复 200。两条 ActualHTTP 同版回执均 `real_http=true` |
| AC-2.1 租户共享硬预算仍整租户阻断且不外溢 | 通过 | 独立实测 `tenant_shared_and_reconcile`：B 503 `tenant_unbounded_usage_pending`、派发 0、拒绝记录 `key_id=B`；另一租户硬预算 Key 200、派发 +1。ActualHTTP 同证据 `real_http=true`；历史场景同版回执 `tenant_historical_usage_pending` |
| AC-2.2 已知费与在途预留继续计入租户预算 | 通过 | 独立实测既有 `TestMeteringBudgetInFlightInProcess/tenant_scope`（断言未改）：在途 `{TPM:200,Concurrency:1,Reserved:200}`、剩余 7、竞争者 429 `tenant_budget_exceeded`、上游派发不增；结算后 `{TPM:7,Fee:7}`、剩余 200、后续准入 200。同版回执 `real_http=true` |
| AC-2.3 取消释放既有语义 | 通过 | 独立实测既有 `TestMeteringBudgetTerminalInProcess`（断言未改）全部子例 PASS：`concurrency_released=true`、未知用量 `reserved_until_reconcile=200`、核对后只确认一次；未重复派发。同版回执 go-relay 全包通过 |
| AC-2.4 核对去重与恢复准入 | 通过 | 独立实测 `tenant_shared_and_reconcile`：同幂等键重放 200 且费用仅确认一次（usage Fee=7）、过期 revision 409 且账本不变、核对后 B 200。历史场景同版回执 `reconciled_fee=11 replay_no_double_fee=true stale_conflict=true` |
| AC-2.5 软预算不阻断 | 通过 | 独立实测 `soft_budget_no_block`：租户 `hard=false`+budget 时 A、B（含有界/无界别名）均 200，`limits.hard=false`，A pending 保留。ActualHTTP 同证据 |
| AC-3.1 错误码可区分责任层 | 通过 | 服务端四码均由准入返回 503（上表各拒绝记录）；独立实测 vitest `errors.test.ts`（4 用例）：四码中文含“租户共享预算/当前 Key”与“核对”，旧两码仍映射。同版回执 `console-test` 28 文件 / 194 用例通过 |
| AC-3.2 操作者能定位受影响 Key 与预算层 | 通过 | 拒绝记录 `key_id` 与范围化错误码由测试显式断言；补充用例确认 Key 与租户额度视图均显示 `pending=1`、预留金额；未新增任何跨 Key 数据暴露 |
| AC-3.3 控制台相邻体验不变 | 通过 | 仅新增词典与提示，无布局/交互变化；同版回执 `console-test` 全过、`browser-console-quick` 1280/1440/390 三视口 `result=passed`。`model-import.test.tsx` 仅新增“等待按钮就绪”，断言与用例数未减（6/6 通过，本轮独立复跑） |
| AC-4.1 正式 HTTP 入口复现与验证 | 通过 | 同版回执 `TestMeteringPendingScopeActualHTTP`、`TestEmbeddingsPendingScopeActualHTTP`、`TestMeteringHistoricalPendingScopeActualHTTP` 均 PASS 且证据行 `real_http=true`（真实 listener、隔离目录/端口/SQLite、受控上游）。修复前行为由本轮独立基线复现证明（见 §3） |
| AC-4.2 固定入口与持久用例 | 通过 | `make verify-change` 选中并执行 core/node-react-components/browser-console-quick/go-relay，四组 exit 0；`implementation.md` 有 AC→用例→证据映射 |
| AC-4.3 独立 QA 核对准入与账单 | 通过 | 本报告；准入、拒绝码、派发计数、账本、额度、核对去重均已核对 |
| AC-5.1 可信上界与价格前置不变 | 通过 | 独立实测 `tpm_only_no_pending_block`：TPM-only 下 B 200，B 调无上界别名仍 503 `trusted_bound_required`、派发 0；`bounded` 其余使用未改。同版回执 go-relay 中既有 `TestMeteringSafety`/`TestMeteringBoundViolation` 通过 |
| AC-5.2 其它限额与账务不变 | 通过 | 同版回执 go-relay 全包（`-race`，1529.7 s）exit 0，含 calls/RPM/TPM/并发、轮换/停用/暂停/授权/幂等、账单、历史核对、语音、视频；本轮复跑预算与取消相邻用例通过 |
| AC-5.3 既有测试与旅程不弱化 | 通过 | 既有断言未删除、未放宽；`console-test` 194 用例、三视口浏览器旅程通过；UI 抢跑修复只增加就绪等待 |

## 3. 本轮独立验证（候选上亲自运行）

1. 单元：`TestPendingBudgetScope` 7 个子例 PASS（租户硬预算优先、Key 硬预算、软预算、TPM-only、`Budget=nil`）。
2. 成对 InProcess：`TestMeteringPendingScopeInProcess`（5 子例）、`TestEmbeddingsPendingScopeInProcess`、`TestMeteringHistoricalPendingScopeInProcess`、既有 `TestMeteringBudgetInFlightInProcess`、`TestMeteringBudgetTerminalInProcess` 全部 PASS。
3. 补充证据（本轮临时夹具，验收后已从候选移除）：`TestQAPendingScopeVisibility` 断言待确认请求在账本导出为 `fee_status=pending`、`pending=1`，且 Key/租户额度视图均含 `pending=1`，补齐 AC-1.3/AC-3.2 的直接证据。
4. 前端：定向 vitest `errors.test.ts` + `model-import.test.tsx` 共 10 用例 PASS（4+6），覆盖新码中文与上次回归的抢跑修复。
5. 修复前基线复现（独立）：临时把 `admitWith` 的待确认块换回 HEAD 语义（保留新纯函数以维持编译），运行同一组 InProcess 用例，退出码 1，失败与 Issue 症状一致：
   - `key_isolation`：B `503 unbounded_usage_pending`、派发 0；
   - `key_self_block`：得到旧码而非 `key_unbounded_usage_pending`；
   - `tenant_shared_and_reconcile`：旧码而非 `tenant_unbounded_usage_pending`；
   - embeddings：B `503 unbounded_usage_pending`、派发 0；
   - historical：B `503 historical_usage_pending`、派发 0；
   - TPM-only：B `503 unbounded_usage_pending`（REC-1 收窄点）；软预算按预期仍不阻断。
   随后恢复候选文件，sha256 与备份一致（`b6da1707…`），工作树回到送审状态。

## 4. 未验与沙箱边界

- 本沙箱禁止本地监听（`bind: Operation not permitted`），故未在 QA 侧重复三个 `*ActualHTTP`；真实 socket/HTTP 入口证据采用执行 8 的同版宿主回执，未申请提权。
- 基线复现为 InProcess（真实 `ServeHTTP` 入口、隔离目录/SQLite、受控上游），未在宿主用真实 socket 重放基线；修复后的真实 socket 证据已由同版回执覆盖。
- 无界面结构变化，`visual_evidence=not_applicable`；未重复运行三视口浏览器旅程，采用同版回执 + 定向组件测试。
- 真实供应商：Not Run / 不适用；受控上游不作为供应商联调证据。
- G112 原始回执文件未在工作区，使用 Issue 正文与基线源码；不影响本单验收方向。

## 5. 缺陷与结论

- 本轮未发现缺陷，未发现理由不足或与实现不符的断言；无需交回研发。
- 结论：**验收通过**，可交给人工确认。

## 6. 本轮产物

- `qa/acceptance.md`（本报告）
- `qa/inprocess-pending-scope.log`（独立 InProcess 复跑，脱敏）
- `qa/qa-pending-visibility.log`（补充可见性用例输出）
- `qa/qa_pending_scope_visibility_test.go.txt`（补充夹具原文；复跑时恢复为 `internal/relay/qa_pending_scope_visibility_test.go`）
- `qa/baseline-reproduction.log`（基线复现失败输出）
- `qa/regression-receipt-extract.log`（执行 8 回执脱敏摘录：选组、四组退出码、关键证据行、真实供应商 Not Run）
- `qa/vitest-errors-modelimport.log`（定向前端复跑）
- 完整固定回执：`workflow-output/0ee37e3ab60924a4d3bcaf35260bfa7f/command-8.log`（sha256 `0d66dc9d909d514c3b361dbe878a41997227f57ebdfd39381f1c7eb547ca492d`，工作区忽略目录，未复制）
