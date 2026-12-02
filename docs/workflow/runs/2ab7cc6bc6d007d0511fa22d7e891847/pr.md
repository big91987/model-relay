# 【产品功能】用量页显示所选时段全部请求的费用合计

此前「用量分析」只有按公共模型分组的明细，运营和财务要核对一个租户、UTC 时间窗及筛选范围内的总费用，只能手工跨行跨组相加，费用未知的请求还可能被读成 0。现在明细上方直接显示该筛选范围**全部请求**的合计：请求总数、已确认租户费与供应商成本、已定稿/待确认/未计费计数、真实零费用条数和保守预留，并明示 UTC 口径与起止边界；翻页和表内搜索只改变明细，合计保持不变，可与同范围调用明细 CSV 及持久账本逐项对上。

Closes #165

关联 [#165](https://github.com/big91987/model-relay/issues/165)，承接 [#94](https://github.com/big91987/model-relay/issues/94) 与批次 #81 第 13 项；#94 早于旧入口退役线、原 Run 不可达，本 PR 作为替代交付完整覆盖 #165。需求与设计依据：[requirements.md](https://github.com/big91987/model-relay/blob/workflow/2ab7cc6bc6d007d0511fa22d7e891847/docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/requirements.md)、[design.md](https://github.com/big91987/model-relay/blob/workflow/2ab7cc6bc6d007d0511fa22d7e891847/docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/design.md)。

## 改了什么

### 服务端：范围级合计复用同一账本规则

- `GET /admin/api/usage` 响应新增 `totals` 与 `applied_time`；`items`、按 `alias` 分组、`currency`、`unknown_is_not_zero`、25 项客户端分组、路由、查询参数与权限契约不变。
- `totals` 覆盖完整筛选范围，字段为 `requests`、`fee_micro_usd`、`cost_micro_usd`、`reserved_micro_usd`、`pending`、`confirmed_requests`、`pending_requests`、`not_charged_requests`、`zero_fee_requests`。金额保持 int64 微美元并按既有十进制字符串输出，超过 2^53 不经过浮点。
- 合计与调用明细导出选择同一个结算投影 `requestLedgerSettlementProjection`，并对每条请求调用同一个 `feeStatus` 分类；导出、按模型分组和合计通过 `requestLedgerUsage` 在同一事务快照内一次读取，不另立第二套 SQL 或前端分类。
- 合计逐行扫描累加，内存占用与范围大小无关；`page`/`page_size`、表内搜索、别名分组和 10,000 行导出上限都不影响合计。
- 真实零费用 = `not_charged` 行 + 已定稿且 `charge_entries.fee` 合计为 0 的行；待确认/未知不计作零费用，金额只代表已确认部分。
- 筛选解析收敛为一次 `requestLedgerExportScope`：列表/详情、用量分组、合计与 `usage/export` 共用同一谓词；可见范围仍由 `reportVisibility` 决定，未新增或放宽角色。

### 前端：汇总卡与可恢复的读取失败

- 明细上方新增「筛选范围费用合计」卡：UTC 口径与「起止均包含」、本次应用的起止（未填显示「未设置」）、租户与其余筛选回显、请求总数、已确认租户费/供应商成本合计、保守预留、三类状态计数、真实零费用，以及存在待确认记录时的「上述已确认合计不是最终总额」提示。
- 0 条匹配显示「当前筛选范围无请求，无法计算合计」，不显示 0 金额；有请求、无待确认且费用为 0 时明确显示「本范围已确认真实零费用」。
- 响应缺少 `totals` 时显示「读取失败：用量合计缺失」，不猜测为 0。
- `FilterForm` 移到 `AsyncBody` 外：非法时间或读取失败时筛选表单仍可见可编辑，修正后可重试恢复；切换租户后旧合计不再显示。
- 明细表格列、分页与搜索行为未改。

### 文档与测试

- `docs/engineering/console-architecture.md` 更新账本能力归属，并补充 §7.2 `usage` 范围合计与 `applied_time` 响应契约。
- `internal/relay/console_summaries_test.go` 新增 4 个顶层用例并扩展 `TestConsoleSummariesExportOwnershipContract`，覆盖时间边界、全量聚合、状态分类与账本/CSV 对账、角色隔离、空范围、非法时间和存储失败。
- `web/tests/usage-summary.test.tsx` 新增 5 个用例，覆盖汇总渲染、翻页/搜索稳定、无数据与真实零费用、待确认提示、读取失败后筛选保留与租户切换。
- `tests/browser/*` 增加仅测试使用的隔离夹具预置（独立临时库、随机 capability 保护、不进入产品路由）与真实 Go 服务用量旅程；未新增产品写接口、schema 或对用户数据的修改。

## 如何验证

### 复现步骤

1. `make build`，用独立临时数据目录执行 `bin/model-relay init` 与 `bin/model-relay serve --listen 127.0.0.1:5544`，登录控制台进入「用量分析」。
2. 选择租户并填入 UTC 起止，确认顶部「筛选范围费用合计」出现；翻到第 2 组或输入表内搜索，确认合计与「共 N 条请求」不变。
3. 用同一起止的前后 1 秒验证边界：起止相等计入，窗口外排除；带 `+08:00` 的等价时刻结果相同；只填一端时页面显示另一端「未设置」。
4. 构造已定稿零费用、`not_charged` 与待确认记录，确认三类计数、真实零费用条数与待确认提示；用 0 条匹配筛选，确认显示空态而不是 `0.000000 USD`。
5. 输入非法时间，确认显示读取失败、筛选表单保留，修正后恢复；分别以平台管理员、租户管理员、财务观察者、开发者读取，确认跨租户 404、非平台缺租户 400、未登录 401，拒绝响应不含其他租户数字。
6. 用同一筛选点击「导出当前筛选」，将 CSV 逐行 `fee_micro_usd`/`cost_micro_usd` 求和，与顶部合计及隔离库 `charge_entries` 对账；最后运行项目固定入口 `make verify-change`。

### 实际执行结果（同版候选）

被验版本：基线 main `774f9783903440e7bae13901cb8ee05dad7e31c5`，架构审查候选 `48b69e405393d76e10aa7ecdd872c03ac1c6e2ff`，固定回归源码指纹 `working_tree_sha256=c8950fe9bd0aad9a2fcf19f55cfdc2dcf716b0199c63d75559f40b841f3efd06`（files=249，Go 1.27.4）。QA 已逐文件核对受审/改动文件 blob 与当前工作区相同。

| 门禁 | 回执 / 证据 | 结果 |
| --- | --- | --- |
| 固定增量回归 | tests 执行 9，回执 `20261202T145003Z-2024401858`，`mode=executed`、`base_commit=774f978…` | **exit 0**，`GATE_END exit=0 failed_commands=0`，`CLEAN_END gate_exit=0 source_unchanged=true`；选测 6 组 |
| 选测组 core | `make format-check`、`make vet`、`make build` | 3 项均 exit 0 |
| 选测组 go-tests-browser | `go test -race -count=1 ./tests/browser` | exit 0 |
| 选测组 node-frontend | `node --test tests/browser/*.test.mjs` | exit 0 |
| 选测组 node-react-components | `make console-test` | exit 0 |
| 选测组 browser-console-quick | `go run ./tests/browser -quick` | exit 0 |
| 选测组 go-relay（全量） | `go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4` | exit 0，`ok model-relay/internal/relay 498.483s`；4 个新增合计用例各 `--- PASS` 1 次，归属契约用例 PASS |
| 架构审查 | code_review 执行 10，候选 `48b69e4`，基线 `774f978` | **exit 0**；`architecture_model_status=no_findings`、`regressions=0`、`advisories=0`、`baseline_findings=0`、`unresolved=0`、`archcheck exit=0`、`model_called=true`、`model_batches 1/1`、`source_unchanged=true` |
| 独立 QA | qa 执行 11，[验收报告](https://github.com/big91987/model-relay/blob/workflow/2ab7cc6bc6d007d0511fa22d7e891847/docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/qa/report.md) | **AC-1～AC-6 通过**，未发现需研发处理的缺陷 |

QA 本轮独立实测：

- Go 定向 5 个顶层用例 PASS（4 个新增合计用例 + 扩展后的归属契约），[日志](https://github.com/big91987/model-relay/blob/workflow/2ab7cc6bc6d007d0511fa22d7e891847/docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/qa/evidence/go-usage-totals.log)。
- 以 overlay 临时用例（不改候选源码）独立验证逐 `alias` 行与 CSV 分组聚合、`sum(items)` 与 `totals` 五项、三类状态计数、零费用定义、`totals = CSV = charge_entries`、窗口外排除与超过 2^53 的精确值，`TestQAUsagePerAliasReconciliation` PASS；[日志](https://github.com/big91987/model-relay/blob/workflow/2ab7cc6bc6d007d0511fa22d7e891847/docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/qa/evidence/go-per-alias-reconciliation.log) / [用例](https://github.com/big91987/model-relay/blob/workflow/2ab7cc6bc6d007d0511fa22d7e891847/docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/qa/evidence/qa-per-alias-reconciliation_test.go.txt)。
- React `usage-summary.test.tsx` **5/5 PASS**（1 个测试文件），[日志](https://github.com/big91987/model-relay/blob/workflow/2ab7cc6bc6d007d0511fa22d7e891847/docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/qa/evidence/vitest-usage-summary.log)。
- 真实 Go 服务浏览器 1440 与 390 均 `result=passed`（`console-real-go-ui`、`console-theme`、`console-faults`、`console-editor-interruption`），含 `usage-summary` 合计、翻页/搜索稳定、时间窗、单端与非法时间恢复阶段；390 无横向溢出。证据 [1440 日志](https://github.com/big91987/model-relay/blob/workflow/2ab7cc6bc6d007d0511fa22d7e891847/docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/qa/evidence/browser-1440.log)、[390 日志](https://github.com/big91987/model-relay/blob/workflow/2ab7cc6bc6d007d0511fa22d7e891847/docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/qa/evidence/browser-390.log)；`provider=controlled_http_not_supplier`。
- QA 独立运行产物与研发 `before/after-usage-summary-390.png` 的 sha256 相同（`156d51d5…` / `2b000aa6…`），同租户、同夹具、同视口，差异仅为新增汇总卡。

测试数量口径：以上按回执与独立日志明确列出的顶层用例、测试文件和视口计数；`go test -v` 的子测试与重复日志行不重复计入。固定回归回执与 QA 日志均未截断。

## 改动前后

截图均为真实 Go 服务 + 明确标注的受控测试上游（临时 SQLite，旅程自建租户、模型与 Key），主题「跟随系统」实际渲染浅色，390 视口，租户「用量夹具租户」，夹具为 26 个模型分组（`usage-alias-01`～`26`，含 1 条待确认、2 条未计费、3 条真实零费用，页面合计显示 `9007199254.762203 USD` 的超安全整数金额）。改动前为基线 `774f978`，改动后为候选 `48b69e4`，图片为 390×2153 与 390×2580。

| 场景 | 改动前（基线 `774f978`） | 改动后（候选 `48b69e4`） |
| --- | --- | --- |
| 用量分析页，筛选与明细之间 | ![改动前：只有筛选与按模型分组的明细，没有范围合计](https://github.com/big91987/model-relay/blob/workflow/2ab7cc6bc6d007d0511fa22d7e891847/docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/development/evidence/before-usage-summary-390.png?raw=true) | ![改动后：新增「筛选范围费用合计」卡，明细与分页未变](https://github.com/big91987/model-relay/blob/workflow/2ab7cc6bc6d007d0511fa22d7e891847/docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/development/evidence/after-usage-summary-390.png?raw=true) |

独立 QA 在同一租户与夹具、1440×2210 视口复核候选页（宽屏下汇总卡、明细列与分页同时可见）：

![独立 QA 1440：筛选范围费用合计与明细](https://github.com/big91987/model-relay/blob/workflow/2ab7cc6bc6d007d0511fa22d7e891847/docs/workflow/runs/2ab7cc6bc6d007d0511fa22d7e891847/qa/evidence/after-usage-summary-1440.png?raw=true)

## 说明与限制

- **受控测试上游，不是真实供应商**：所有浏览器与 HTTP 成功证据来自隔离回环测试上游，只证明协议与账务口径；真实供应商联调、生产部署与吞吐不在本项证据范围（需求 R11），未验证。
- **越权契约沿用既有设计**：用量路由跨租户为 404、非平台缺租户为 400、未登录为 401，本路径不存在独立的 403 分支；与需求 R9 的错误码集合一致，本次未改变。
- **导出失败与页面合计**：导出失败只影响导出提示，不重置已加载的合计（`exportData` 仅提示，页面数据状态独立）；本次未新增专门的浏览器用例，依据 React 用例与既有导出失败/空结果用例核对。
- **测试夹具预置不是产品入口**：`tests/browser` 的用量夹具仅由独立临时库、随机 capability 保护的测试预置提供，不进入产品路由，不修改用户数据。
- **性能与兼容**：合计按行流式累加，未定义新的吞吐/SLA 承诺；未改账本计算、受理/核对规则、账单、CSV 列与 10,000 行上限、数据库 schema 或权限模型。
- **精度**：金额全程使用 int64 微美元与十进制字符串，前端沿用既有 `money()` 的 BigInt 展示，未改用浮点求和。

## 待确认事项

- 功能实现、固定增量回归、架构审查与独立 QA 均已完成，QA 执行 11 判定 **AC-1～AC-6 通过**；本 Run 的人工确认按任务选项自动继续，PR 为草稿交付，创建不代表已合入或已部署，合并前仍需人工审阅。
- 若 `main` 在审阅期间前移，需基于新基线重新执行 `make verify-change` 与架构审查后再合并。
- 真实供应商联调、部署与吞吐/SLA 未执行，按范围边界留待后续独立任务。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
