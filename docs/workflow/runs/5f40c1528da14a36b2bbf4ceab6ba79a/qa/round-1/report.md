# 独立验收报告 — 最近 7 天时间快捷项（Issue #233）

结论：**通过（可交付）**。AC-1、AC-2、AC-3 均有独立实测与同版固定回执证据，未发现验收缺口或产品缺陷。

## 版本与环境

- 基线：`11471f9fce5b9fa7a34b04547c2c8d8fd1167d25`（main）。
- 候选：同基线 + 工作区改动 4 个文件（`web/src/shared/ui.tsx`、`web/tests/filter-time-quick.test.tsx`、`tests/browser/focus/records.mjs`、`tests/browser/focus/usage.mjs`）；独立 `make dev-evidence` 得到 `working_tree_sha256=4b4d1abc061654907efe2718459400d202b5feee43df6888a3f75ac3abfd6b30`，与固定回归回执 `source_before/source_after` 完全一致，确认验收对象即固定回归所跑版本。
- 工具环境：Go 1.27.4，Node 26.13.0 / npm 11.20.0，vitest 5.1.2，Chromium（Chrome for Testing 147.0.7727.15，依赖由固定回执 dependency-probe 记录）。
- 固定回归回执：`test-results/verification/20261215T010109Z-4210207847`（exit 0，`source_unchanged=true`，`candidate_unchanged=true`）。
- 限制：`real-*-private` 供应商组因 `private_config_absent` 未运行；本次改动不涉及供应商调用，与验收无关。

## 固定回归（同版回执复核）

- `change-selection` 选中 3 组：`core`（`make format-check`、`make vet`、`make build`）、`node-react-components`（`make console-test`：tsc + 全部 36 个测试文件 255 tests 通过）、`browser-focus-matched`（`go run ./tests/browser -focus -all-widths records.mjs usage.mjs`）。
- `shared-ui-impact` 输出 `["records","usage"]`，选择理由为「shared UI option data only; unchanged shell; changed page builds covered at all widths: records, usage」，与 `tests/change-rules.json` 的 `react-shared` 收窄说明一致。
- 浏览器阶段：records 在 390/1440/1280 各 51 checks、4 shots 通过；usage 在 390/1440/1280 各 86 checks、6 shots 通过（`GATE_END exit=0`）。
- `node-lint` 未包含在 `react-shared` 规则组中（既有规则，本次未改规则文件）；`console.mjs` 由按页两旅程替代执行，1h/24h 与三视口布局断言已包含在两页 focus 旅程中（见下）。

## 独立实测（QA 本轮亲自执行，针对当前候选）

1. 组件定向：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/filter-time-quick.test.tsx web/tests/records-clear-filters.test.tsx web/tests/usage-clear-filters.test.tsx` → 3 文件 26/26 通过，exit 0。日志：`qa-vitest.log`。
2. 浏览器定向：项目浏览器工具 `run(scope=focus)` → exit_code 0，`FOCUS_BASE=11471f9…`；records 1280/390 各 51 checks 通过；usage 1280/390 各 86 checks 通过。日志：`qa-browser-focus.log`。
3. QA 自留截图（独立运行的产出，已复制入本目录）：`qa-records-1280-WADP7t.png`、`qa-records-390-hvPWVy.png`、`qa-usage-1280-jGK556.png`、`qa-usage-390-e4k5j2.png`；原始目录 `test-results/focus/{records-1280-WADP7t,records-390-hvPWVy,usage-1280-jGK556,usage-390-e4k5j2}`。
4. 代码审阅：`QUICK_RANGES` 仅追加 `['最近 7 天', 7 * 24 * 3600 * 1000]`；点击处理捕获单次 `end = new Date()`，`from = utcSecond(new Date(end.getTime() - span))`，`to = utcSecond(end)`，仅 `setValues(prev => ...)` 更新 `from/to` 草稿，无提交、无后端/导出/计费改动。

## AC 逐项结论

| AC 原文 | 实际断言与反例检查 | 独立结果 | 证据 |
| --- | --- | --- | --- |
| AC-1 两个页面都能选择最近 7 天。按现有时间精度，结束时间为当前时刻，开始时间向前 168 小时，跨月或跨年仍成立。 | 组件：两页均渲染「最近 7 天」`type=button` 且位于快捷组；假时钟 `2026-01-01T00:30:45.789Z` → `2025-12-25T00:30:45Z`–`2026-01-01T00:30:45Z`，跨月 `2026-11-02T08:00:00Z` → `2026-10-26T08:00:00Z`，闰年 `2028-03-01T00:10:00Z` → `2028-02-23T00:10:00Z`；全部断言 `YYYY-MM-DDTHH:mm:ssZ` 且差值精确 604800 秒。浏览器：两页真实点击后正则校验格式、差 604800 秒、终点距 `Date.now()` < 120s。反例：若按日历日/本地时区/错误天数计算，具体日期或精确秒差断言失败；若起止分别取时刻产生漂移，终点邻近与固定秒差断言失败。 | 通过 | `web/tests/filter-time-quick.test.tsx`；`tests/browser/focus/records.mjs`、`usage.mjs`；`qa-vitest.log`、`qa-browser-focus.log`；固定回执三宽度通过 |
| AC-2 选择快捷项保留其他输入条件，不立即查询，不提前影响当前列表和导出范围。主动提交后按界面显示的时间查询，清除筛选后恢复原行为。 | 组件：保留未裁剪字段（含首尾空格 `'  journey-one  '`、`' ' + key.id`、`'success '`、`' ' + plainID + '  '`）；点击前后请求数不变；未提交草稿导出无 `from/to`（records 沿用旧已应用范围、usage 仍无筛选）；提交查询与导出均等于界面显示值；手工改写为带空格时间后按裁剪后改写值提交并导出；非法时间报错后两页均可用 7 天快捷恢复并提交；两页清除筛选后输入清空、请求不带筛选、清除按钮消失。浏览器：records/usage 在 7 天草稿下断言无新增查询、无清除按钮、导出响应 URL 不含 `from/to`（usage 另断言 `X-Export-Rows=27` 未缩小）；提交后查询与导出参数等于界面显示值；清除后恢复空时间与无筛选请求。切页保留已应用筛选继续由既有 `web/tests/app-scope.test.ts`、`web/tests/usage-clear-filters.test.tsx` 覆盖，并包含在固定回执 255 项全量组件测试中通过。反例：若点击即提交、草稿进入导出、提交使用旧值或清除不重置草稿，上述请求计数/参数/输入值断言失败。 | 通过 | `web/tests/filter-time-quick.test.tsx`、`web/tests/app-scope.test.ts`、`web/tests/usage-clear-filters.test.tsx`；两页 focus 旅程；`qa-vitest.log`、`qa-browser-focus.log`；固定回执 |
| AC-3 保留现有一小时和一天操作。桌面和窄屏都能找到并使用新选项。 | 浏览器：断言三按钮 `type=button`；点击 1h 差 3600 秒、24h 差 86400 秒、7d 差 604800 秒仍可用；三按钮 `boundingBox` 位于视口宽度内（`x>=0` 且 `x+width<=width`）；`documentElement.scrollWidth <= innerWidth` 无横向滚动；两页 1280 与 390 均点击操作并走完导出/清除链路；固定回执额外在 1440 通过。截图：dev 改前/改后配对与 QA 独立截图均显示桌面一行、390 换行且完整可见。反例：若新按钮挤压导致横向滚动或超出视口、或旧按钮移除/失效，布局断言或 1h/24h 差值断言失败。 | 通过 | 两页 focus 旅程；固定回执 records/usage × 390/1440/1280；dev 截图 `development/evidence/`；QA 截图见上 |

## 视觉证据核对

- 研发 `development/evidence/` 改前/改后配对与实际页面一致：records 1280/390 第 4 张、usage 1280/390 第 3 张中，改前无「最近 7 天」，改后出现；显示时间 `2026-12-08T01:00:28Z`–`2026-12-15T01:00:28Z`（records）与 `2026-12-08T01:00:30Z`–`2026-12-15T01:00:30Z`（usage）精确 168 小时；其他草稿字段（usage `keep-draft-model`、records `success`/`draft-keep`）保留；用量汇总仍显示「起始 未设置 / 截止 未设置」，证明未提交前不影响已应用范围；390 宽度新按钮换行后完整位于视口内，无语义变化或遮挡。
- QA 独立截图与研发改后截图场景、按钮位置和取值形态一致（QA 运行时刻不同故时间为 `01:03:08Z`/`01:03:09Z` 对应的一组）。

## 架构与边界

- 代码审查回执（节点 code_review，执行 7）：`architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、changed_paths=1（`web/src/shared/ui.tsx`），候选 `48d7acb3…`。无需架构差异处置。
- 改动仅共享私有常量数据，不新增模块/依赖/状态，符合 `architecture.json`；未触及后端查询、导出、计费与统计定义。

## 未验/缺口说明

- 无与本次 AC 相关的未验项或缺口。
- 固定回归按 `shared-ui-impact` 规则将公共控制台旅程收窄为 records/usage 两页三视口 focus 旅程，未运行 `console.mjs`；其与本次相关的 1h/24h、提交、非法时间、布局能力已由两页 focus 旅程三视口覆盖，其余页面不受共享常量追加影响。
- `real-*-private` 组因私有配置缺失未运行（既有环境限制，与本次范围无关）。
