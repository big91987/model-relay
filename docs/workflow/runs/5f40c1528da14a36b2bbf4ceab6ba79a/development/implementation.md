# 研发实现记录 — 最近 7 天时间快捷项（Issue #233）

## 改动

- `web/src/shared/ui.tsx`：仅在私有常量 `QUICK_RANGES` 追加第三项 `['最近 7 天', 7 * 24 * 3600 * 1000]`。复用既有 `utcSecond` 与点击时单次取时刻的草稿逻辑，未改样式、后端、导出/统计语义或架构边界。
- `web/tests/filter-time-quick.test.tsx`：扩展三档快捷项的两页可见性与 `type="button"`、UTC 秒级格式、精确 604800 秒跨度（跨午夜/跨年、跨月、闰年 2 月）、保留未裁剪其他草稿、点击不查询/不导出、未提交草稿不进入导出、按显示或手工改写值提交、非法时间后快捷恢复（两页均覆盖 7 天）、清除筛选恢复无筛选（两页均覆盖 7 天）。
- `tests/browser/focus/records.mjs`：新增「最近 7 天」按钮可见/视口内/`type=button`、UTC 格式与 604800 秒差、保留其他草稿、不请求/不显示清除筛选、未提交草稿不进入导出、按显示时间查询并进入导出、清除后清空并恢复无筛选；保留 1 小时/24 小时断言。
- `tests/browser/focus/usage.mjs`：同样新增 7 天可见/视口内、精确 168 小时、保留草稿、不请求、未提交草稿不缩小导出明细（`X-Export-Rows=27`）、提交按显示时间查询并进入导出、清除后恢复 27 条与无筛选；保留 1 小时/24 小时断言。
- 未修改 `tests/browser/console.mjs`，保留既有 1h/24h/三视口完整回归。

## AC 与验证对应用例

| AC | 持久用例 |
| --- | --- |
| AC-1 两页 7 天、UTC 秒级、精确 168 小时、跨月/跨年/闰年 | `web/tests/filter-time-quick.test.tsx`（三档可见性、跨午夜/跨年、跨月、闰年用例）+ `tests/browser/focus/records.mjs`、`tests/browser/focus/usage.mjs`（真实页面按钮与差值断言） |
| AC-2 草稿保留、不立即查询/导出、提交按显示或改写值、清除筛恢复 | `filter-time-quick.test.tsx`（草稿保留、未提交不查询/导出、手工改写提交、显示值提交、非法时间恢复、两页清除筛选）+ 两页 focus 旅程（未提交草稿导出、提交查询与导出、清除恢复） |
| AC-3 保留 1h/24h、1280/390 可见可用无溢出 | 两页 focus 旅程（三按钮视口内、无横向滚动、1h/24h 仍精确可用）+ 既有 `console.mjs` 三视口回归（交固定回归） |

## 定向验证结果

- 实现前：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/filter-time-quick.test.tsx` → 13/13 失败（缺少「最近 7 天」按钮），确认新用例能捕捉原错误。
- 实现后：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/filter-time-quick.test.tsx web/tests/records-clear-filters.test.tsx web/tests/usage-clear-filters.test.tsx` → 3 个文件 26/26 通过。
- 改前取证：`make browser-focus-before`（scope `before`，基线 `11471f9fce5b9fa7a34b04547c2c8d8fd1167d25`）→ 两页旅程在「显示最近 7 天快捷项」断言失败（符合预期，旧页面无新按钮），并保留 4 张（records 两宽度各 1-4）与 3 张（usage 两宽度各 1-3）改前截图。
- 实现后：`make browser-focus`（scope `focus`）→ exit_code 0；records 1280/390 各 51 checks、4 shots 通过；usage 1280/390 各 86 checks、6 shots 通过。

## 视觉证据

目录：`docs/workflow/runs/5f40c1528da14a36b2bbf4ceab6ba79a/development/evidence/`。

- 调用日志（1280/390）：`before-records-{1280,390}-{1..4}.png` 与 `after-records-{1280,390}-{1..4}.png`（同序列：清除后空表单、填入其他草稿、点击 1 小时、点击 7 天）。桌面与 390 均可见新按钮，390 换行后仍位于视口内且无横向滚动。
- 用量分析（1280/390）：`before-usage-{1280,390}-{1..3}.png` 与 `after-usage-{1280,390}-{1..3}.png`（同序列：空草稿、点击 1 小时、点击 7 天）。修改后第三张显示 7 天范围 `2026-12-08T01:00:28Z`–`2026-12-15T01:00:28Z`。

## 复现方法

1. `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/filter-time-quick.test.tsx web/tests/records-clear-filters.test.tsx web/tests/usage-clear-filters.test.tsx`
2. `make browser-focus`（浏览器工具 scope `focus`）；改前证据可用 `make browser-focus-before`（scope `before`）。

## 待固定检查项

- 交自动化回归节点运行 `make verify-change`：组件测试、构建、`shared-ui-impact` 对 `ui.tsx` 私有常量与两页 focus 旅程的收窄判定（预期按 records/usage 两页各跑 1280/1440/390）及既有 `console.mjs` 公共旅程回归。
