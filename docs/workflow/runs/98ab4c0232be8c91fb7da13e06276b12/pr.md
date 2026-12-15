# 【产品功能】用量分析支持一键清除筛选并恢复当前租户可导出结果

运营人员在用量分析页按请求 ID 或时间范围排查后，此前需要逐项删除筛选再提交才能回到当前租户的完整报表，零结果或时间非法报错时尤其容易漏掉旧条件。现在存在已应用筛选时可直接点击「清除筛选」：一次清空全部已应用条件与当前草稿，停留在当前租户并重新读取未筛选的合计、明细与导出结果。

## 改了什么

- 产品实现仅修改 `web/src/features/usage.tsx`：
  - 新增页面内 `appliedFilters`，只读取已应用的 `c.filters` 并按 `trim()` 后非空判定；未提交草稿、空提交或仅空白提交不构成已应用条件，不显示清除按钮，也不触发查询。
  - 在 `FilterForm` 内、`AsyncBody` 之外渲染 `type="button"` 的「清除筛选」按钮，仅当存在已应用条件时出现；零结果与非法时间导致读取失败时仍位于错误区外、可见可点。
  - 点击后调用既有 `c.setFilters({})`，经 `scopeReducer.filtersSet` 清空筛选并重置页码；`App.tsx` 的 `pageKey` 随筛选变化重挂载 `UsagePage`，一并清掉表单本地草稿（含未提交输入与非法时间值）与旧数据/旧错误，以当前租户、空筛选重新读取；导出 query 随之为空且 `c.scoped` 保留当前租户。
  - 未修改 `FilterForm`、调用日志、时间快捷项、后端统计/导出与权限。
- 测试与夹具：
  - 新增 `web/tests/usage-clear-filters.test.tsx`（6 用例，先于实现运行 6/6 失败，确认可捕捉缺失行为）；更新 `web/tests/usage-summary.test.tsx` 原先“用量页不渲染清除筛选”的冲突断言。
  - 扩展 `tests/browser/focus/usage.mjs`：双隔离租户（各 27 条请求）、按请求 ID 筛选后真实 CSV 导出 1 行、清除后恢复 27 行且不串租户，以及零结果与非法时间 400 下清除。
  - 支撑双租户隔离与稳定回归：`tests/browser/console.go` 为每个 seed token 生成唯一 alias/历史请求 ID，`tests/browser/console.mjs` 由租户 token 派生搜索字面量，`tests/browser/console_ui_test.go` 增加二次 seed 隔离断言。
  - `tests/browser/focus_test.go` 在临时夹具执行前清除全部继承的 `GIT_*` 环境变量并在测试结束恢复，防止隔离验证器注入的 `GIT_DIR`/`GIT_WORK_TREE` 使夹具误写真实仓库；原三项 `TestFocusedJourney*` 断言未改动。

## 如何验证

**复现步骤**
1. 在管理控制台进入「用量分析」，确认当前租户有多条请求（隔离种子每租户 27 条）。
2. 仅输入筛选草稿或提交空白：不出现「清除筛选」，不发起新查询。
3. 按请求 ID 筛选（如 `usage-fixture-…-01`）并点击「导出当前筛选」：导出仅含命中的 1 行且属于当前租户。
4. 点击「清除筛选」：输入清空、合计恢复 27 条、明细恢复、租户与页面不变；再次导出为 27 行、全部属于当前租户且不含另一隔离租户。
5. 在零结果（不存在的请求 ID）或非法时间报错下重复清除，按钮始终位于筛选区且在视口内可点，清除后旧错误/空结果消失；1280 与 390 视口均无横向滚动。

**实际执行结果（当前候选，基线 `3ded15a`，源摘要 `a4ae6423…`，368 files）**

- 固定回归 `make verify-change` 回执 `test-results/verification/20261214T235951Z-2522770402`：`gate_exit=0`、`failed_commands=0`、`source_unchanged=true`；选中组全部通过：
  - `core`：`make format-check` / `make vet` / `make build`。
  - `go-tests-browser`：`go test -race -count=1 ./tests/browser` → `ok 20.057s`。
  - `node-frontend`、`node-lint`。
  - `node-react-components`：`make console-test` → 36 files / 250 tests passed（含 `usage-clear-filters.test.tsx` 6、`usage-summary.test.tsx` 8、`filter-time-quick.test.tsx` 10、`records-clear-filters.test.tsx` 7）。
  - `browser-console-quick`：1440 / 390 / 1280 三视口 passed。
  - `browser-focus-matched`：`usage.mjs` 在 1280 与 390 各 66 checks / 5 shots passed。
  - `REAL_*` 私有供应商组因 `private_config_absent` 未运行；本期使用隔离确定性数据，不要求真实供应商。
- 独立 QA（执行 10）实测：组件 4 文件 / 31 用例通过；真实 Go 浏览器聚焦旅程 1280/390 各 66 checks passed，双租户各 27 条，筛选 CSV 1 行、清除后 27 行且不含 `other` 租户；代码审查 `architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`。
- 详见：[QA 报告](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/qa/exec-10/report.md)、[浏览器聚焦证据](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/qa/exec-10/evidence/browser-focus.txt)、[组件定向测试日志](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/qa/exec-10/evidence/vitest-focused.log)。

### 改动前后

截图由研发在基线 `3ded15a3310748de6e21f6c709a3fd2c0511bb9a`（改动前）与当前候选（改动后）采集，经独立 QA 逐张核对。统一条件：浅色界面（主题「跟随系统」）、当前租户为隔离种子租户「用量夹具租户」（每次随机 token，各 27 条请求 / 26 组稳定标识）、场景 3 按请求 ID `…-01` 筛选得 1 条请求。

| 场景 | 视口 | 改动前（`3ded15a`） | 改动后（当前候选） |
| --- | --- | --- | --- |
| 时间快捷项仅填草稿 | 1280 | ![改动前 1280 快捷项草稿](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/before-1280-1-quick-draft.png?raw=true) | ![改动后 1280 快捷项草稿](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/after-1280-1-quick-draft.png?raw=true) |
| 时间快捷项仅填草稿 | 390 | ![改动前 390 快捷项草稿](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/before-390-1-quick-draft.png?raw=true) | ![改动后 390 快捷项草稿](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/after-390-1-quick-draft.png?raw=true) |
| 快捷项已填草稿（未提交） | 1280 | ![改动前 1280 快捷项已填](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/before-1280-2-quick-filled.png?raw=true) | ![改动后 1280 快捷项已填](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/after-1280-2-quick-filled.png?raw=true) |
| 快捷项已填草稿（未提交） | 390 | ![改动前 390 快捷项已填](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/before-390-2-quick-filled.png?raw=true) | ![改动后 390 快捷项已填](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/after-390-2-quick-filled.png?raw=true) |
| 已应用请求 ID 筛选（1 条） | 1280 | ![改动前 1280 已筛选](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/before-1280-3-filtered.png?raw=true) | ![改动后 1280 已筛选](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/after-1280-3-filtered.png?raw=true) |
| 已应用请求 ID 筛选（1 条） | 390 | ![改动前 390 已筛选](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/before-390-3-filtered.png?raw=true) | ![改动后 390 已筛选](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/after-390-3-filtered.png?raw=true) |
| 零结果（不存在的请求 ID） | 1280 | —（仅改动后新增状态） | ![改动后 1280 零结果](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/after-1280-4-zero-result.png?raw=true) |
| 零结果（不存在的请求 ID） | 390 | —（仅改动后新增状态） | ![改动后 390 零结果](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/after-390-4-zero-result.png?raw=true) |
| 非法时间 400 + 额外草稿 | 1280 | —（仅改动后新增状态） | ![改动后 1280 非法时间](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/after-1280-5-invalid-time.png?raw=true) |
| 非法时间 400 + 额外草稿 | 390 | —（仅改动后新增状态） | ![改动后 390 非法时间](https://github.com/big91987/model-relay/blob/workflow/98ab4c0232be8c91fb7da13e06276b12/docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/after-390-5-invalid-time.png?raw=true) |

## 说明与限制

- 覆盖边界：真实浏览器未自然触发“清除后无筛选读取返回 503”的分支，按设计由离线组件测试 `shows only the new unfiltered read failure after clearing and recovers on retry` 断言只显示新错误且「重试读取」可恢复；其余 AC-1～AC-3 均有真实 Go 服务浏览器与组件实测覆盖。
- 关联修复：`tests/browser/focus_test.go` 的临时 Git 夹具环境隔离已包含在本次候选并通过固定回归；框架层同类夹具问题由 #224 独立跟踪，不属于本需求产品验收条件。独立 QA 记录的本机沙箱对嵌套 Git 初始化的路径限制仅影响其定向复现方式，不影响产品验收结论。
- 费用口径、CSV 导出格式、权限规则、调用日志与时间快捷项既有行为均未改动。

Closes #222
