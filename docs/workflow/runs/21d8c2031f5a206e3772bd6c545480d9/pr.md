# 【产品功能】用量页按稳定模型标识展示所选时段费用明细

此前「用量分析」在费用合计下按可变的公共模型别名分组：模型改名或更换别名后，同一模型的历史费用会被拆到多个名称下；不同模型使用相同显示名时无法区分；模型停用、删除或历史别名无法解析时，这些请求的归属无法解释。现在在同一页面的合计下方，按稳定模型标识 `model_id` 展示所选租户、UTC 时间窗、筛选与角色可见范围内的模型明细，包括请求数、已确认费用/成本/Token、待确认与保守预留、已定稿/待确认/未计费/真实零费用计数。同一模型的历史名称合并为一行并保留名称历史；同名不同模型分行，可凭稳定标识（`mdl_…`）区分；停用、记录缺失、身份未知分别标注，身份未知组单列且计入合计；各组金额、计数与顶部合计逐项对账，超过 2^53 的金额保持精确。

Closes #167

关联 [#167](https://github.com/big91987/model-relay/issues/167)，承接 [#95](https://github.com/big91987/model-relay/issues/95)、批次 #81 第 14 项；前置 [#165](https://github.com/big91987/model-relay/issues/165) / PR #166 已合入基线 `57cf53f`。本 PR 完整交付 #167。需求、设计与实现依据：[requirements.md](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/requirements.md)、[design.md](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/design.md)、[implementation.md](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/development/implementation.md)。

> **状态：QA 执行 14 验收通过（Go）；本 Run 的人工确认按任务选项自动继续；PR 由平台创建，创建不代表已合并或已部署。**

## 改了什么

### 稳定模型身份与历史解释

- 新增 schema 7（`internal/relay/model_identity_schema.go`）：`models` 增加不可变、安装内唯一的 `model_id`（`mdl_` + 24 位十六进制）与可变的 `display_name`；`requests` 增加受理时的 `model_id` / `model_display_name` 快照。升级 6→7 在事务内一次性、幂等地回溯：只回填能由请求时别名精确解析到模型的记录，已删除模型、空别名等未证明唯一的历史保持“未知”，不猜测、不改写账本；子表与请求行计数守恒，结构/唯一性/格式由 `validateModelIdentity` 校验。
- 请求受理在 `Store.Start` 的同一事务内先解析别名、再写入请求行，快照与请求行来自同一数据库快照；别名无法解析时写入 NULL 表示“未确定”，后续改名、停用或删除不回写历史。
- schema 7 的 `serve`、`upgrade`（1..6→7）和备份/恢复（1..7）版本契约同步；`architecture.json` 未改。

### 单一分组读模型与对账

- `internal/relay/usage_report.go` 的 `requestLedgerUsage` 用一次逐请求扫描（同一事务快照、同一 `requestLedgerExportScope` 谓词）按 `r.model_id` 归组，同时累计各组与顶部 `totals`；组与合计逐项对账，不一致时返回读取失败（503），不发布看似合理的部分分组。
- `internal/relay/ledger_export.go` 只保留结算投影、`feeStatus` 定稿规则、导出与合计，以及行流 seam `scanRequestLedger`；账本/用量读取不再 `JOIN models`。当前模型状态由 `internal/relay/model_identity.go` 按身份读取一次，四态 `active/disabled/missing/unknown` 与别名解析规则集中在该模块，受理写入和迁移回溯复用同一函数。
- `usage` 响应只做向后兼容扩展：`items` 增加稳定标识、当前/历史名称、模型状态与组级状态计数，响应级新增 `unknown_identity`（复用 totals 字段集合）；既有字段、`_micro_usd` 字符串约定、`model` 精确别名筛选、`usage/export` 列与 10,000 行上限均不变。

### 用量页展示

- `web/src/features/usage.tsx` 在「筛选范围费用合计」下新增「稳定标识」列、模型状态（启用/已停用/记录缺失（已删除））、当前显示名与历史名称（如“历史名称：显示模型 01 旧名”），以及组级已定稿/待确认/未计费/真实零费用计数；待确认组金额标注“非最终，含待确认”；汇总卡在存在未知身份时显示“模型身份未知”的请求数与已确认金额，并说明已计入上方合计。
- 复用既有 `DataTable`（25 项/组、表内搜索）、`TechnicalValue`、`money`（BigInt 6 位小数）与 `AsyncBody` 加载/错误/重试，未改共享组件、导出或权限规则。

### 测试与文档

- Go：新增 `TestConsoleSummariesUsageModelIdentityReconciliation`（按身份分组、组与 totals 逐项对账、四态、未知组计入、>2^53）、`UsageModelIdentitySnapshot`（受理快照、未知别名 NULL、改名不回写）、`TestModelIdentityMigrationBackfill`（6→7 仅精确回溯、行数守恒、幂等），并扩展归属契约测试钉死模块边界。
- React：`web/tests/usage-summary.test.tsx` 新增身份列、历史名称、同名两行、组级状态、未知说明与 26 组翻页/搜索金额不变的断言。
- 浏览器 harness：`tests/browser/console.go` 的 `seedUsageFixture` 扩展为 26 个稳定身份组 + 1 条同模型历史请求（同模型双名称/别名、同名双身份、停用、记录缺失、未知、>2^53），`tests/browser/console.mjs` 用量阶段断言身份列、历史、状态、未知说明、翻页/搜索金额不变与 390px；夹具仅经 harness 专用 `/test/seed-usage` 写入隔离测试库。
- 文档：`docs/engineering/sqlite-lifecycle.md`、`docs/engineering/console-architecture.md` §7.2 同步 schema 7 与用量响应契约。

未改：网关/计量/账本写入、`feeStatus` 分类规则、可见范围规则、导出列与上限、`model` 筛选语义（仍为请求时别名精确等值）、`architecture.json`。

## 如何验证

### 复现步骤

1. 在候选分支启动真实 Go 服务（新建安装为 schema 7；既有安装执行 `upgrade` 从 1..6 升到 7），以平台管理员登录，进入「用量分析」。
2. 选择租户与覆盖全部记录的 UTC 时间窗，读取顶部「筛选范围费用合计」与下方按模型明细：每组应有稳定标识、模型状态、显示名/历史名称，以及已定稿/待确认/未计费/真实零费用计数。
3. 核对各组请求数、已确认租户费/供应商成本、待确认尝试数、保守预留、三类状态计数与真实零费用之和分别等于顶部对应值；存在“模型身份未知”组时其金额与计数也计入合计。
4. 清除模型筛选后确认同一 `model_id` 的多个历史名称合并为一行、两个同名但不同 `model_id` 的模型分行并各自可识别；再用 `model=<请求时别名>` 筛选，确认只显示该别名子集且组与合计仍一致。
5. 翻到下一组、在表内搜索请求时别名/历史名称/稳定标识并清除，确认顶部合计、组金额、组计数与「共 N 条请求」不变；在 390px 视口确认合计与明细可读、无页面级横向溢出。
6. 触发非法时间、空范围、存储失败与跨租户/未登录访问，确认分别给出 400/空态/503/404/401，失败不返回部分分组或旧合计；修正后重试恢复。
7. 运行项目固定入口 `make verify-change`，并核对架构审查与独立 QA 报告。

### 实际执行结果（同版候选）

被验版本：基线 main `57cf53f1dda6421146aefa717009503946ae8f48`，候选为同一工作树未提交改动（24 个修改文件 + 新增 `model_identity.go`、`model_identity_schema.go`、`usage_report.go` 与测试）；候选源码最后一次修改早于 tests 节点开始，此后未再变化；`working_tree_sha256=19c1e69dea1c0d6e79e1304fb02ede770b7a4b1c574f55e899e246f29e76394f`（files=253，Go 1.27.4，Chromium 147）。

| 门禁 | 回执 / 证据 | 结果 |
| --- | --- | --- |
| 固定增量回归（tests 执行 12） | `make verify-change`，回执 `test-results/verification/20261202T162350Z-2057979815`；摘要见 [upstream-receipts.md](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/qa/evidence/upstream-receipts.md) | **exit 0**，`GATE_END failed_commands=0`，`source_unchanged=true`、`candidate_unchanged=true`；选中 `full-quick`、`go-tests-browser`、`go-relay` |
| 选测组 full-quick | format-check、go mod verify、vet、quick-go-test、build、frontend-test、browser-quick | 全部通过；browser-quick 为真实 Go 服务 1280/1440/390 三视口 `console-real-go-ui` |
| 选测组 go-relay | `go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4` | exit 0，`ok model-relay/internal/relay 521.652s` |
| 选测组 go-tests-browser | `go test -race -count=1 ./tests/browser` | exit 0 |
| 架构审查（code_review 执行 13） | 基线 `57cf53f`，候选 `f948b794`；`archcheck` exit 0 | **exit 0**，`architecture_model_status=no_findings`、`regressions=0`、`baseline_findings=0`、`advisories=0`、`unresolved=0`、`model_called=true`（1/1）、`source_unchanged=true` |
| 独立 QA（qa 执行 14） | [验收报告](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/qa/report.md) | **Go**，AC-1～AC-6 全部通过，无缺陷、无返工 |

独立 QA 在同一工作树上的复跑结果：

- 定向 Go：6 个顶层用例全 PASS——`TestConsoleSummariesUsageTotalsScope`、`UsageTotalsFailures`、`ExportOwnershipContract`、`UsageModelIdentityReconciliation`、`UsageModelIdentitySnapshot`、`TestModelIdentityMigrationBackfill`（[日志](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/qa/evidence/go-tests-identity-scope.log)）。
- React：`web/tests/usage-summary.test.tsx` 8 个用例通过（[日志](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/qa/evidence/react-usage-summary.log)）。
- 真实 Go 服务旅程：1280/1440/390 三视口 `console-real-go-ui` 全部 passed，覆盖用量合计、稳定标识/状态/历史名称、同名两行、停用/缺失/未知、翻组与搜索金额不变、>2^53 精确、非法时间恢复与 390px 无页面级溢出（[日志](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/qa/evidence/browser-real-go-ui.log)）。
- `gofmt` 无差异、`go build ./...` 通过（[日志](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/qa/evidence/gofmt-build.log)）；`inspect_project.py` 返回 `conformant`（[日志](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/qa/evidence/architecture-check.log)）。

测试数量口径：以上只计回执中明确列出的顶层用例与测试文件；`go test -v` 的子用例与重复日志行不重复计入，日志未截断部分以原始回执为准。

## 改动前后

截图均为真实 Go 服务 + 明确标注的受控测试上游（`controlled_http_not_supplier`，临时 SQLite，非真实供应商），主题「跟随系统」实际渲染浅色，平台管理员、租户「用量夹具租户」、UTC 2026-09 时间窗；1280 视口为 1280×900、整页截图高 2643px，390 视口整页高 2816px。测试数据：候选夹具为 26 个稳定身份组 + 1 条同模型历史请求，共 27 条请求、24 已定稿 / 1 待确认 / 2 未计费、真实零费用 4，含同名双身份、停用、记录缺失、身份未知与超过 2^53 的金额。改动前为基线 `57cf53f`（schema 6）用当时夹具 26 个别名分组，因此请求数 26、真实零费用 3 的差异来自夹具扩展，不是同一数据集；两版同一场景、同一租户/时间口径。

| 场景 | 改动前（基线 `57cf53f`，schema 6，1280） | 改动后（候选，schema 7，1280） | 独立 QA 同场景复核（候选，schema 7，1280） |
| --- | --- | --- | --- |
| 用量分析：合计 + 按模型明细 | ![改动前：按别名分组的 8 列表格，无稳定标识、状态与未知说明](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/development/evidence/before-usage-summary-1280.png?raw=true) | ![改动后：稳定标识、模型状态、名称历史、组级状态计数与未知身份说明](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/development/evidence/after-usage-summary-1280.png?raw=true) | ![独立 QA：同一候选与场景的 1280 截图](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/qa/evidence/after-usage-summary-1280.png?raw=true) |

候选在 1440 与 390 视口的独立 QA 复核：

| 视口 | 截图 | 说明 |
| --- | --- | --- |
| 1440 | ![独立 QA 1440：合计、稳定标识与分组明细](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/qa/evidence/after-usage-summary-1440.png?raw=true) | 真实 Go 服务，同一 27 条受控夹具；表格在宽屏完整展示 |
| 390 | ![独立 QA 390：合计与明细可读、无页面级横向溢出](https://github.com/big91987/model-relay/blob/workflow/21d8c2031f5a206e3772bd6c545480d9/docs/workflow/runs/21d8c2031f5a206e3772bd6c545480d9/qa/evidence/after-usage-summary-390.png?raw=true) | 真实 Go 服务，390×2816 整页；侧栏收起，身份列与状态可读 |

## 说明与限制

- **沙箱监听限制**：本 Agent 沙箱禁止本地端口绑定，固定回归中的真实监听用例由固定项目 Connector 在宿主执行；QA 以同版回执与未变源码为准，并在沙箱内独立复跑了非监听用例与 in-process 真实服务旅程。该限制单独保留，不冒充已执行。
- **受控测试上游，不是真实供应商**：所有 HTTP/浏览器成功证据来自隔离回环测试上游（`provider=controlled_http_not_supplier`），只证明产品行为与账务口径；真实供应商响应、生产部署、吞吐/SLA 未验证。
- **不改写历史**：6→7 迁移只回溯能精确解析的别名，未证明唯一的历史保持“模型身份未知”；不重算费用、不回填未知用量、不把预留当实际费用。
- **后续维护观察（QA 已接受的 P3）**：(1) `design.md` §2.2 写“同一条 INSERT 解析”，实现为同一事务内先解析再 INSERT，语义一致，已在 `implementation.md` §7 记录，可交设计节点同步措辞；(2) 页面展示显示名历史，请求时别名历史需通过整行搜索定位，已满足 AC-2 映射路径，可作体验改进；(3) 用量报告对同范围去重身份使用 `IN (...)`，极端 >999 个不同身份的安装可能触及 SQLite 变量上限并返回 503（读取失败，不会给出错误分组），当前范围无影响。
- **范围边界**：不新增模型改名/删除入口、请求级列表、服务端分页/排序协议、时区换算或导出格式；模型停用沿用现有操作，改名/删除后的历史解释由同版受控数据验证。

## 待确认事项

当前状态：功能实现、固定增量回归、架构审查与独立 QA 已完成；**QA 执行 14 判定 AC-1～AC-6 通过**；本 Run 的人工确认按任务选项自动继续，PR 创建与合并仍需人工审阅。

- **PR 与合并**：本 PR 由平台连接器创建，创建不代表已合入或已部署。合并前需核对最新 `main`；若 `main` 前移，需重新执行 `make verify-change` 与架构审查。
- **P3 观察项**：上述三项为已接受的维护观察，不阻塞交付；其中设计文档措辞可由设计节点后续同步。
- **范围外未验**：真实供应商响应、生产部署、吞吐/SLA、模型改名/删除管理入口。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
