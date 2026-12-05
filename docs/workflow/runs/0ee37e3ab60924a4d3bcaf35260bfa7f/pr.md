# 【产品修复】隔离同租户不同 Key 的待核实费用和硬预算

同一租户里，Key A 的一笔调用费用待核实，曾会让余额充足、配置了独立硬预算的 Key B 也收到 503 `unbounded_usage_pending`。现在准入只按这笔未知费用真正可能突破的硬预算判断：租户没有共享硬预算时只阻断责任 Key，B 可以继续调用；A 的待确认费用仍保持可见，只有正式核对后才转为已知费用。租户确实配置共享硬预算时，整租户保护保留，并提示由租户共享预算负责。

本 PR 承接复评基线 [0b1e810](https://github.com/big91987/model-relay/commit/0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853)（2026-12-04《Agent Workflow 模型网关复评》第 08 题 / G112 `budget-and-failure.json`）对应的 Issue #186。合并后关闭 #186。

## 改了什么

### 准入范围与错误码

- **按硬费用预算收敛阻断范围**（`internal/relay/accounting.go`）：新增 `feeBudgetScope`，租户 `hard=true` 且配置 `budget` 时返回 `tenant`；否则请求所属 Key 满足同样条件时返回 `key`；两者都没有时返回空，不因待确认未知费用阻断。软预算只告警、TPM 不承担费用阻断，语义不变。
- **归属查询与用量视图同口径**（`pendingFeeBlock`）：租户范围按受理行的 `tenant_id` 与 Key 的当前租户归属；Key 范围按受理行的 `key_id` 与请求 Key 的当前归属。历史待确认经 `requests` → `key_controls` 归属，不再使用迁移占位 `legacy_pending.tenant_id='legacy'`；无上界待确认仍按价格快照 `max_input=0` 或 `max_output=0` 判断，不按端点白名单过滤，chat、embeddings 与语音字符计量来源走同一查询。
- **四个可区分责任层的 503 错误码**（`web/src/shared/error-codes.ts`）：`tenant_unbounded_usage_pending`、`key_unbounded_usage_pending`、`tenant_historical_usage_pending`、`key_historical_usage_pending`，中文提示分别说明「租户共享预算」或「当前 Key」以及「核对」的下一步；旧码 `unbounded_usage_pending`、`historical_usage_pending` 保留映射，历史记录仍可读。
- **明确保留**：`bounded` 仍只决定可信收费上界与价格前置；可信上界注入、embeddings 字段白名单、在途预留、结算、取消释放、核对 revision/幂等去重、账单关闭与更正均未改；未知费用保持 `pending>0`、不写零、不删除记录。无 schema、接口、页面或包边界变化，`architecture.json` 未改。
- **一处显式行为收窄**：仅配置有限 TPM 时，待确认未知费用不再升级为跨 Key 503；但无可信上界的请求仍在派发前以 `trusted_bound_required` 拒绝。

### 测试与回归修复

- 新增 `TestPendingBudgetScope`（范围判定 7 子例）、`TestMeteringPendingScopeInProcess/ActualHTTP`（`key_isolation`、`key_self_block`、`tenant_shared_and_reconcile`、`soft_budget_no_block`、`tpm_only_no_pending_block`）、`TestEmbeddingsPendingScopeInProcess/ActualHTTP`、`TestMeteringHistoricalPendingScopeInProcess/ActualHTTP`（schema2 安装 → 正式 HTTP 调用 → `UpgradeConsole` 迁移构造历史待确认）。
- `web/tests/errors.test.ts` 覆盖四个新码的责任层与「核对」关键词，并保留旧码断言；`web/tests/model-import.test.tsx` 修复固定回归暴露的测试抢跑：等待上游服务列表加载、按钮可用后再点击「读取模型列表」，只增加就绪等待，未改产品代码、断言或用例数量。

## 如何验证

### 复现步骤

以下步骤均由固定回归与 QA 在受控上游、隔离临时目录/随机端口/SQLite 下执行，受控上游显式标注 `controlled_http_not_supplier`，不是真实供应商。

1. **构造 A 的待确认费用**：租户不配硬费用预算（或仅软预算）；使用未登记 `model_bounds` 的 chat 别名，受控上游返回成功但不报 usage。Key A 调用后，`request_prices.max_input=max_output=0`，请求详情 `pending=1`、`fee_status=pending`。
2. **验证 B 的独立硬预算**：为 Key B 配置充足硬预算，调用有可信上界的别名。预期 200、上游派发 +1，B 按已知用量结算；A 的 `pending=1`、预留与记录不变。
3. **验证 A 自己的阻断**：给 Key A 配置硬预算后再调用。预期 503 `key_unbounded_usage_pending`、上游派发 0、拒绝记录归属于 A；同场景 B 仍 200。
4. **验证共享租户预算**：租户改为硬费用预算后，B 调用预期 503 `tenant_unbounded_usage_pending`、派发 0。正式核对 A（含同幂等键重放、过期 revision）后 pending 归零、费用只确认一次，B 恢复 200。
5. **验证相邻入口**：embeddings 复用同一准入规则；历史待确认在仅 Key 硬预算时不阻断 B，在租户硬预算时整租户阻断，正式核对后恢复。软预算下 A/B 均 200；TPM-only 下 B 200，无上界别名仍为 `trusted_bound_required`。

### 实际执行结果

| 检查 | 版本 / 回执 | 实际结果 | 证据 |
| --- | --- | --- | --- |
| 固定回归 `make verify-change` | 基线 `0b1e8109…`；tests 执行 8，命令修订 54，`test_scope=incremental`，`source_unchanged=true` | 选中 `core`、`node-react-components`、`browser-console-quick`、`go-relay` 四组，全部 exit 0，`failed_commands=0`。`console-test` 28 文件 / 194 用例通过；浏览器 1280 / 1440 / 390 三视口 `result=passed`；`go-relay`（`-race`，`./internal/relay`）1529.7s 通过，原始 `-v` 日志含 836 条 `=== RUN`（352 顶层 / 484 子用例）、835 条 `--- PASS`（351 顶层 / 484 子用例）、1 条显式 SKIP（`TestConsoleClockRecoveryWorker`，源码自述仅用于隔离子进程）、0 条 `--- FAIL`、0 条重复错误行 | [固定回归脱敏摘录](https://github.com/big91987/model-relay/blob/workflow/0ee37e3ab60924a4d3bcaf35260bfa7f/docs/workflow/runs/0ee37e3ab60924a4d3bcaf35260bfa7f/qa/regression-receipt-extract.log) |
| 正式 HTTP 入口（同版宿主回执） | 执行 8；`TestMeteringPendingScopeActualHTTP`、`TestEmbeddingsPendingScopeActualHTTP`、`TestMeteringHistoricalPendingScopeActualHTTP` | 真实 listener 证据行 `real_http=true`：`key_isolation` B 200、派发 1、A pending 1 且记录不变；`key_self_block` 503 `key_unbounded_usage_pending`、派发 0；`tenant_shared_and_reconcile` 503 `tenant_unbounded_usage_pending`、派发 0、其他租户 200、核对后 fee=7 且重放不翻倍、过期 revision 冲突、B 恢复 200；embeddings 与 historical 同规则（历史核对 fee=11、B 恢复） | [固定回归脱敏摘录](https://github.com/big91987/model-relay/blob/workflow/0ee37e3ab60924a4d3bcaf35260bfa7f/docs/workflow/runs/0ee37e3ab60924a4d3bcaf35260bfa7f/qa/regression-receipt-extract.log) |
| 独立 QA 验收 | qa 执行 10；候选 = HEAD `0b1e8109…` + 6 个工作树改动文件，与代码审查候选 `4eca921f…` 内容一致 | **验收通过**。独立复跑：`TestPendingBudgetScope` 7 子例、`TestMeteringPendingScopeInProcess` 5 子例、`TestEmbeddingsPendingScopeInProcess`、`TestMeteringHistoricalPendingScopeInProcess`、既有 `TestMeteringBudgetInFlightInProcess`、`TestMeteringBudgetTerminalInProcess` 全部 PASS；补充用例 `TestQAPendingScopeVisibility` 确认账本导出 `fee_status=pending`、Key/租户额度均 `pending=1`（补齐 AC-1.3/3.2）；定向 vitest 2 文件 / 10 用例 PASS | [QA 验收报告](https://github.com/big91987/model-relay/blob/workflow/0ee37e3ab60924a4d3bcaf35260bfa7f/docs/workflow/runs/0ee37e3ab60924a4d3bcaf35260bfa7f/qa/acceptance.md) · [QA InProcess 复跑](https://github.com/big91987/model-relay/blob/workflow/0ee37e3ab60924a4d3bcaf35260bfa7f/docs/workflow/runs/0ee37e3ab60924a4d3bcaf35260bfa7f/qa/inprocess-pending-scope.log) · [可见性补充证据](https://github.com/big91987/model-relay/blob/workflow/0ee37e3ab60924a4d3bcaf35260bfa7f/docs/workflow/runs/0ee37e3ab60924a4d3bcaf35260bfa7f/qa/qa-pending-visibility.log) · [前端定向复跑](https://github.com/big91987/model-relay/blob/workflow/0ee37e3ab60924a4d3bcaf35260bfa7f/docs/workflow/runs/0ee37e3ab60924a4d3bcaf35260bfa7f/qa/vitest-errors-modelimport.log) |
| 修复前基线复现（独立 QA） | qa 执行 10；临时还原 HEAD 准入块后恢复候选，`accounting.go` sha256 与备份一致 | 同一组用例退出 1，与 Issue 症状一致：`key_isolation` B 503 `unbounded_usage_pending`、派发 0；`key_self_block`/`tenant_shared_and_reconcile` 得到旧码；embeddings B 503 `unbounded_usage_pending`；历史 B 503 `historical_usage_pending`；TPM-only B 503 `unbounded_usage_pending`；软预算按预期不阻断 | [基线复现日志](https://github.com/big91987/model-relay/blob/workflow/0ee37e3ab60924a4d3bcaf35260bfa7f/docs/workflow/runs/0ee37e3ab60924a4d3bcaf35260bfa7f/qa/baseline-reproduction.log) |
| 正式架构审查 | code_review 执行 9；候选 `4eca921f…`，base `0b1e8109…` | `changed_paths=2`；findings / regressions / advisories / unresolved / baseline_findings 均 0；`architecture_model_status=no_findings`；model 1/1；archcheck exit 0；`source_unchanged=true` | [QA 验收报告 §1](https://github.com/big91987/model-relay/blob/workflow/0ee37e3ab60924a4d3bcaf35260bfa7f/docs/workflow/runs/0ee37e3ab60924a4d3bcaf35260bfa7f/qa/acceptance.md) |

### 改动前后（准入行为）

本项没有页面结构、布局或交互变化，`visual_evidence=not_applicable`，因此不以截图替代 HTTP 回执；同场景行为对比如下（“前”为独立基线复现，“后”为同版固定回归）：

| 场景 | 改动前（`0b1e810` 语义） | 改动后 |
| --- | --- | --- |
| 租户无硬预算；B 有独立硬预算；A 有待确认无上界费用 | B 503 `unbounded_usage_pending`，上游派发 0 | B 200、派发 1 并按已知用量结算；A 仍 `pending=1` |
| A 自己配置硬预算且有自己的待确认费用 | A 503 旧码，无法区分责任层 | A 503 `key_unbounded_usage_pending`、派发 0；B 同时 200 |
| 租户配置共享硬预算 | B 503 旧码 `unbounded_usage_pending` | B 503 `tenant_unbounded_usage_pending`、派发 0，提示指向租户共享预算 |
| 仅有限 TPM | B 503 `unbounded_usage_pending` | B 200；无上界别名仍 503 `trusted_bound_required`、派发 0 |
| 仅软预算（`hard=false`） | A/B 均 200 | A/B 均 200，A pending 保留（保留语义） |
| 历史待确认 | B 503 `historical_usage_pending` | 仅 Key 硬预算时 B 200；租户硬预算时 `tenant_historical_usage_pending`；核对后恢复 |

## 说明与限制

- **证据层级**：受控上游 `controlled_http_not_supplier` 只证明产品行为，不是真实供应商联调。本项真实供应商验证 **Not Run / 不适用**，不把受控结果表述为真实供应商通过。
- **输入边界**：工作区未提供 G112 原始 `budget-and-failure.json`，本单以 Issue #186 正文所述故障（Key B 收到 503 `unbounded_usage_pending`）与基线源码为事实输入；不影响本单验收方向。
- **监听证据来源**：QA、开发沙箱禁止本地监听（`bind: operation not permitted`），未在 QA 侧重复 `*ActualHTTP`；真实 listener/HTTP 入口证据采用执行 8 的同版宿主固定回归回执，QA 已核对候选版本与回执一致（`source_unchanged=true`），并独立复跑 InProcess 与基线复现，未申请提权。
- **显式 SKIP**：`go-relay` 中 `TestConsoleClockRecoveryWorker` 由源码主动跳过（`isolated recovery subprocess only`），不是本项删除或静默跳过；无 `--- FAIL` 行。
- **测试抢跑修复范围**：`web/tests/model-import.test.tsx` 的改动仅修复固定回归中“服务列表异步加载前点击禁用按钮”的测试就绪问题，产品代码未改，断言、选择器与用例数量未减少；同一文件 6/6 通过，全量 `console-test` 28 文件 / 194 用例通过。
- **未执行项**：真实供应商调用；多实例/跨实例共享预算；语音、视频、Playground 功能重做。语音字符受理不新增阻断，其待确认行仅按责任 Key/租户参与 token 网关准入。
- **待处理**：提交、推送、PR 与 Issue 回写由平台执行；本 PR 需完成正式合并，PR 的创建不代表验证通过或已合入。

Closes #186

🤖 Generated with [Claude Code](https://claude.com/claude-code)
