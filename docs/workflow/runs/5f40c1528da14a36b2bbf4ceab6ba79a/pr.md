# 【产品功能】在调用日志和用量分析中一键填写最近 7 天的查询区间

每周核查调用量时，运营人员需要在「调用日志」和「用量分析」各手算一次一周前的日期，容易算错起止时间。现在两页共用的时间快捷区新增「最近 7 天」：点击后按现有 UTC 秒级格式填入起止时间草稿，截止为点击时刻、起始向前 168 小时，点击「筛选」后才按显示的时间查询。

## 改了什么

- `web/src/shared/ui.tsx`：在私有常量 `QUICK_RANGES` 追加第三项 `['最近 7 天', 7 * 24 * 3600 * 1000]`。复用既有 `utcSecond` 与点击时单次取时刻的草稿逻辑，未改提交、导出、清除筛选、后端查询、计费与统计定义。
- `web/tests/filter-time-quick.test.tsx`：扩展三档快捷项的两页可见性、UTC 秒级格式、精确 604800 秒跨度（跨午夜/跨年、跨月、闰年 2 月）、保留未裁剪其他草稿、点击不查询/不导出、未提交草稿不进入导出、按显示或手工改写值提交、非法时间后快捷恢复、清除筛选恢复原行为。
- `tests/browser/focus/records.mjs`、`tests/browser/focus/usage.mjs`：两页 focus 旅程新增「最近 7 天」的可见/视口内/`type=button`、604800 秒差、保留其他草稿、不立即请求/不显示清除筛选、未提交草稿不进入导出（usage 明细仍为 27 条）、提交按显示时间查询并进入导出、清除后恢复无筛选；保留 1 小时/24 小时断言。

Closes #233

## 如何验证

复现步骤（候选版本，基于 `11471f9fce5b9fa7a34b04547c2c8d8fd1167d25` 的工作树改动）：

1. 定向组件测试：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/filter-time-quick.test.tsx web/tests/records-clear-filters.test.tsx web/tests/usage-clear-filters.test.tsx`
2. 定向浏览器旅程：`make browser-focus`（或 `go run ./tests/browser -focus -all-widths tests/browser/focus/records.mjs tests/browser/focus/usage.mjs`）
3. 完整变更门禁：`make verify-change`

实际执行结果：

| 检查 | 版本 / 回执 | 结果 |
| --- | --- | --- |
| 自动化变更门禁 `make verify-change` | 固定回归回执 `test-results/verification/20261215T010109Z-4210207847`（exit 0，`source_unchanged=true`） | `core`（format-check/vet/build）通过；`node-react-components` 36 文件 255 tests 通过；`browser-focus-matched` records 390/1440/1280 各 51 checks、usage 各 86 checks 全部通过 |
| 独立 QA 组件测试 | 同版候选 `working_tree_sha256=4b4d1abc061654907efe2718459400d202b5feee43df6888a3f75ac3abfd6b30` | 3 文件 26/26 通过（[日志](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/qa/round-1/qa-vitest.log)） |
| 独立 QA 浏览器旅程 | 同上，`run(scope=focus)` exit 0 | records 1280/390 各 51 checks、usage 1280/390 各 86 checks 通过（[日志](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/qa/round-1/qa-browser-focus.log)） |
| 代码与架构审查 | 候选 `48d7acb3d03997b584169fc298fe8ce1fcdc0436` | `architecture_model_status=no_findings`、`regressions=0`、`unresolved=0` |

独立 QA 结论与证据：[qa/round-1/report.md](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/qa/round-1/report.md)。

AC 对照：

- AC-1：两页均可选「最近 7 天」，起止为 `YYYY-MM-DDTHH:mm:ssZ`，差值精确 604800 秒，跨月、跨年、闰年用例均通过。
- AC-2：点击只更新 `from`/`to` 草稿并保留其他条件，不发起查询、不改变列表和导出范围；提交后按界面显示值查询/导出；清除筛选后恢复无筛选。
- AC-3：1 小时与 24 小时仍可用；1280 与 390 视口下三按钮均在视口内、无横向滚动，390 换行后完整可见。

### 改动前后

测试环境：浅色界面（主题「跟随系统」），无真实供应商调用，使用隔离测试租户与本地夹具数据（records：租户 `Focus Records 1280` / `Focus Records 390`，当前范围 0 条；usage：租户 `用量夹具租户`，共 27 条）。改前为基线 `11471f9fce5b9fa7a34b04547c2c8d8fd1167d25`，改后为候选工作树；两页 focus 旅程均通过、独立 QA 截图场景与下表一致。

**调用日志 · 1280 视口**（序列：清除后空表单 → 填入其他草稿 → 点击 1 小时 → 点击 7 天，第 4 张显示 `2026-12-08T01:00:28Z`–`2026-12-15T01:00:28Z`）

| 场景 | 改前 | 改后 |
| --- | --- | --- |
| 清除后空表单 | ![改前records1280-1](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-records-1280-1.png?raw=true) | ![改后records1280-1](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-records-1280-1.png?raw=true) |
| 填入其他草稿 | ![改前records1280-2](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-records-1280-2.png?raw=true) | ![改后records1280-2](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-records-1280-2.png?raw=true) |
| 点击 1 小时 | ![改前records1280-3](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-records-1280-3.png?raw=true) | ![改后records1280-3](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-records-1280-3.png?raw=true) |
| 点击 7 天 | ![改前records1280-4](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-records-1280-4.png?raw=true) | ![改后records1280-4](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-records-1280-4.png?raw=true) |

**调用日志 · 390 视口**（同上序列）

| 场景 | 改前 | 改后 |
| --- | --- | --- |
| 清除后空表单 | ![改前records390-1](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-records-390-1.png?raw=true) | ![改后records390-1](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-records-390-1.png?raw=true) |
| 填入其他草稿 | ![改前records390-2](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-records-390-2.png?raw=true) | ![改后records390-2](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-records-390-2.png?raw=true) |
| 点击 1 小时 | ![改前records390-3](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-records-390-3.png?raw=true) | ![改后records390-3](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-records-390-3.png?raw=true) |
| 点击 7 天 | ![改前records390-4](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-records-390-4.png?raw=true) | ![改后records390-4](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-records-390-4.png?raw=true) |

**用量分析 · 1280 视口**（序列：空草稿 → 点击 1 小时 → 点击 7 天，第 3 张显示 `2026-12-08T01:00:30Z`–`2026-12-15T01:00:30Z`，汇总仍为「起始 未设置 / 截止 未设置」，27 条未变）

| 场景 | 改前 | 改后 |
| --- | --- | --- |
| 空草稿 | ![改前usage1280-1](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-usage-1280-1.png?raw=true) | ![改后usage1280-1](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-usage-1280-1.png?raw=true) |
| 点击 1 小时 | ![改前usage1280-2](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-usage-1280-2.png?raw=true) | ![改后usage1280-2](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-usage-1280-2.png?raw=true) |
| 点击 7 天 | ![改前usage1280-3](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-usage-1280-3.png?raw=true) | ![改后usage1280-3](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-usage-1280-3.png?raw=true) |

**用量分析 · 390 视口**（同上序列，7 天按钮换行后完整位于视口内）

| 场景 | 改前 | 改后 |
| --- | --- | --- |
| 空草稿 | ![改前usage390-1](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-usage-390-1.png?raw=true) | ![改后usage390-1](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-usage-390-1.png?raw=true) |
| 点击 1 小时 | ![改前usage390-2](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-usage-390-2.png?raw=true) | ![改后usage390-2](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-usage-390-2.png?raw=true) |
| 点击 7 天 | ![改前usage390-3](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/before-usage-390-3.png?raw=true) | ![改后usage390-3](https://github.com/big91987/model-relay/blob/workflow/5f40c1528da14a36b2bbf4ceab6ba79a/docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/after-usage-390-3.png?raw=true) |

## 说明与限制

- 门禁按 `shared-ui-impact` 规则（`react-shared`）将控制台通用旅程收窄为 records/usage 两页三视口的 focus 旅程，未单独运行 `console.mjs`；与本次相关的 1 小时/24 小时、提交、非法时间与布局能力已由两页 focus 旅程在 390/1440/1280 覆盖，其余页面不受共享常量追加影响。
- `real-*-private` 供应商组因私有配置缺失未运行，与本次改动无关。
- 改动仅涉及前端共享快捷选项及其测试，未修改后端查询、导出、计费与统计定义；无其他待确认事项。
