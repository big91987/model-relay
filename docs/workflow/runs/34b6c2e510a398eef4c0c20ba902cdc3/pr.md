# 【产品功能】用量分析按应用 Key 对账，轮换前后费用归入同一行

此前财务在「用量分析」只能按模型查看总费用，无法直接按应用 Key 对账。现在页面保留默认「按模型」并新增「按应用 Key」查看：同一应用 Key 轮换前后的请求与费用归入同一行，同名不同 Key 分开，停用/撤销后的历史保留，缺失归属的可见历史单列未知；可按行筛选某把 Key 并撤销筛选，导出仍沿用原请求明细口径。

## 改了什么

- **后端查询（`internal/relay/console_reports.go`、`usage_report.go`、`ledger_export.go`、新增 `key_identity.go`）**
  - `GET /admin/api/usage` 支持 `group_by=model|key`，默认/空为 `model` 并保持原有按模型响应；非法值在读取前返回 `400 invalid_group_by`；`usage/export` 不读取 `group_by`。
  - 按 Key 分组以账本稳定标识 `requests.key_id` 为唯一分组键，复用既有单次扫描、`feeStatus` 分类、`accumulate/add` 累计与微美元精度；各行（含未知行）逐项相加必须等于范围合计，否则整次读取失败（503），不发布部分结果。
  - Key 名称与生命周期状态在扫描结束后由 `key_identity.go` 按去重 Key ID 解析，复用 `loadKeyAccess`/`keyAvailabilityState`；配置缺失行标注 `missing` 且不猜名称，空 Key ID 归入唯一未知行并排最后；只选显式安全列并返回固定字段白名单，不读取或返回密钥正文、摘要、hint。
- **前端界面（`web/src/features/usage.tsx`、`web/src/shared/usePageData.ts`、`web/src/shared/ui.tsx`、`web/src/shared/format.ts`、`web/src/shared/error-codes.ts`、`web/src/features/records.tsx`、`web/src/app/App.tsx`）**
  - 新增「按模型 / 按应用 Key」分组切换（切换不触碰筛选草稿、不改变导出集合）与「撤销按 Key 筛选」；Key 表展示名称+状态、稳定 Key ID、请求数、已确认租户费（待确认时标「非最终，含待确认」）、待确认请求数、保守预留、已定稿、未计费、真实零费用及行筛选操作；未知行无 Key ID/无筛选按钮，无请求范围与真实零费用分开显示。
  - 分组与撤销快照由用量功能页本地持有；页面按身份（页面/租户/刷新版本）重挂载复位，筛选提交保留分组并清除撤销；`usePageData` 增加可选依赖键，依赖变化首帧即视为加载中并丢弃迟到响应，失败时只显示错误与重试、不保留旧范围结果。
- **浏览器夹具与文档（`tests/browser/console.go`、`tests/browser/usage-fixture.mjs`、`tests/browser/focus/usage.mjs`、`tests/browser/console_ui_test.go`、`docs/engineering/console-architecture.md`）**
  - 新增隔离路由 `/test/seed-usage-keys`，每次生成独立租户的多 Key 定向数据（同名不同 Key、轮换、停用/撤销/过期、缺失配置、未知归属、待确认/未计费/真实零费用、超 2^53、33 行分页）；既有 `/test/seed-usage` 契约不变。
  - 测试数据准备收在 `usage-fixture.mjs` 与 `focus/usage.mjs` 内；通用入口 `tests/browser/focused.mjs` 保持 HEAD 原状与旧用法，不向页面透传私密令牌。
- 范围外未改：扣费、预算、Key 生命周期、权限/租户可见范围、CSV 列与格式、数据库 schema、`architecture.json`、`tests/change-rules.json`。

## 如何验证

**界面复现步骤**（浅色主题、1280×900 与 390×900 视口，使用 `seed-usage-keys` 隔离夹具数据，真实 Go 服务）：

1. 打开「用量分析」，默认按模型；切换「按应用 Key」查看按 Key 分组与顶部合计。
2. 提交筛选条件后切换分组，确认沿用同一已提交条件、未提交草稿不生效；从确定归属的行点击「按此 Key 筛选」并撤销。
3. 翻页/表内搜索，确认顶部合计不变；导出当前筛选，确认切换分组不改变导出集合。
4. 切换两个隔离租户、制造非法时间读取失败后修正重试，确认失败时不显示旧结果、切换后无旧租户残留。

**自动化与独立验收结果**（候选版本基于 main `daab198f0fecd8c3d9cd1dbd41640a3b78b7b35a` 的工作区改动，候选 console 资产 `index-DeSl8C73.js`）：

- **固定回归 `make verify-change`（执行 14，回执 `test-results/verification/20261215T133221Z-1448003345`）**：`exit=0`、`source_unchanged=true`、`failed_commands=0`；覆盖 `format-check`/`vet`/`build`、`go test -race ./tests/browser`、`node --test tests/browser/*.test.mjs`、`lint`、`console-test`（37 文件 261 用例）、`browser-console-quick`（含 1440/1280/390 公共旅程）、`browser-focus-matched`（`usage.mjs` 在 1280/390 各 880 checks 通过）、`go test -race ./internal/relay`（`PASS ok model-relay/internal/relay 1053.897s`）。
- **架构审查**：代码审查执行 15 `harness-output/review.json` 为 `architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`unresolved=0`；独立 `make architecture-check` 为 `conformant`（零 findings）。
- **独立 QA（执行 16，[验收报告](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/report.md)）**：AC-1～AC-4 逐项核对通过，无阻断缺陷或关键未验项。独立实测 Go 定向用例 `TestConsoleSummariesUsageKeyGroups`/`ScopeAndRoles`/`Failures`/`ExportOwnershipContract` 与夹具用例 `TestConsoleUsageKeysSeededFixture`/`TestConsoleUsageSeededFixture` 全部 PASS；vitest 6 文件 41 用例通过；项目浏览器 `run(scope=focus)` 退出码 0，1280/390 各 880 checks、11 张截图通过。证据：[Go 定向日志](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/evidence/qa-go-focused.log)、[vitest 日志](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/evidence/qa-vitest.log)、[架构日志](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/evidence/qa-architecture-check.log)、[浏览器焦点日志](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/evidence/qa-browser-focus.log)。
- **受控上游与未执行项**：全部验证使用项目受控测试上游/真实 Go 服务与隔离租户，不调用真实供应商；固定回执中 `real-*` 私密真实供应商组因 `private_config_absent` 为 `not_run`，与本次账本对账范围无关。

## 改动前后

研发交付并经独立 QA 核对的截图（浅色主题、1280×900 与 390×900 视口、同夹具数据与操作序列；基线 `daab198f` 无分组开关，候选 `index-DeSl8C73.js` 新增「按模型/按应用 Key」开关与随机夹具 ID，属真实版本差异）：

| 场景 | 改动前（基线 `daab198f`） | 改动后（候选） |
| --- | --- | --- |
| 1280×900 用量分析草稿态 | ![改动前 1280 草稿态](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/before-usage-1280-01-draft.png?raw=true) | ![改动后 1280 草稿态](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-1280-01-draft.png?raw=true) |
| 1280×900 用量分析筛选结果态 | ![改动前 1280 筛选结果](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/before-usage-1280-04-filtered.png?raw=true) | ![改动后 1280 筛选结果](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-1280-04-filtered.png?raw=true) |
| 390×900 用量分析草稿态 | ![改动前 390 草稿态](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/before-usage-390-01-draft.png?raw=true) | ![改动后 390 草稿态](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-390-01-draft.png?raw=true) |
| 390×900 用量分析筛选结果态 | ![改动前 390 筛选结果](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/before-usage-390-04-filtered.png?raw=true) | ![改动后 390 筛选结果](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-390-04-filtered.png?raw=true) |

新增按 Key 交互场景（仅候选有对应视图，基线与候选均无旧版本对应图）：

| 场景 | 1280×900 | 390×900 |
| --- | --- | --- |
| 按应用 Key 首屏与合计 | ![1280 按 Key 首屏](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-1280-07-key-groups.png?raw=true) | ![390 按 Key 首屏](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-390-07-key-groups.png?raw=true) |
| Key 表翻页 | ![1280 翻页](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-1280-08-key-page2.png?raw=true) | ![390 翻页](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-390-08-key-page2.png?raw=true) |
| 按 Key 行筛选与撤销 | ![1280 行筛选](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-1280-09-key-row-filter.png?raw=true) | ![390 行筛选](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-390-09-key-row-filter.png?raw=true) |
| 非法时间读取失败态 | ![1280 失败态](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-1280-10-key-error.png?raw=true) | ![390 失败态](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-390-10-key-error.png?raw=true) |
| 全部租户（含缺失配置/未知行） | ![1280 全部租户](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-1280-11-all-tenants.png?raw=true) | ![390 全部租户](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/after-usage-390-11-all-tenants.png?raw=true) |

独立 QA 在候选上复拍的确认截图：[1280 按 Key 首屏](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/evidence/qa-1280-07-key-groups.png?raw=true)、[1280 翻页](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/evidence/qa-1280-08-key-page2.png?raw=true)、[1280 行筛选](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/evidence/qa-1280-09-key-row-filter.png?raw=true)、[1280 失败态](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/evidence/qa-1280-10-key-error.png?raw=true)、[1280 全部租户](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/evidence/qa-1280-11-all-tenants.png?raw=true)、[390 按 Key 首屏](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/evidence/qa-390-07-key-groups.png?raw=true)、[390 行筛选](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/evidence/qa-390-09-key-row-filter.png?raw=true)、[390 全部租户](https://github.com/big91987/model-relay/blob/workflow/34b6c2e510a398eef4c0c20ba902cdc3/docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/qa/16/evidence/qa-390-11-all-tenants.png?raw=true)。

## 说明与限制

- 角色与租户可见范围沿用现有语义：平台管理员全部/选租户、租户管理员与财务观察者仅本租户、开发者仅被分配 Key；缺 Key ID 的未知归属行与配置缺失的非空 Key ID 行只在原本可见范围（如平台管理员「全部租户」）成行，租户范围不出现，不做回填或可见性变更。
- 独立浏览器验证覆盖 1280 与 390 定向旅程；1440 及公共控制台角色/导出行程由固定回执 `browser-console-quick` / `browser-focus-matched` 覆盖。真实供应商调用未执行（`private_config_absent`），不影响本次受控上游账本对账范围。
- 未决问题：无。

Closes #237
