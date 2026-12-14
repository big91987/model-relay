# 实现记录：用量分析与调用日志快捷填写最近时间范围（Issue #213）

- Run：`219a7bc230af50255841afb14ebd3942`；节点 development；执行 5
- 设计输入：`docs/workflow/runs/219a7bc230af50255841afb14ebd3942/design.md`
- 基线：`f05c1d8d21a7384096c6d3630f41141a72e6300e`

## 改动

- `web/src/shared/ui.tsx`：在共享 `FilterForm` 的 `to` 输入后、`筛选` 按钮前增加 `role="group" aria-label="最近时间范围"` 快捷区，含 `type="button"` 的「最近 1 小时」「最近 24 小时」。每次点击只取一次 `new Date()`，按精确 `3600*1000` / `24*3600*1000` ms 计算起点，用 `toISOString().slice(0,19)+'Z'` 统一格式化为 UTC 秒级 `YYYY-MM-DDTHH:mm:ssZ`，通过函数式 `setValues(prev => ({...prev, from, to}))` 仅覆盖 `from`/`to`。不调用 `console.setFilters`、不触发查询/导出，其他字段（含空白）保持不变。
- `web/src/styles/app.css`：追加 `.filter-quick{display:flex;flex-wrap:wrap;gap:8px}`，快捷区随现有 `.filters` 换行，390px 不横向溢出。
- 未修改 Go、API、scope、导出地址、权限、`architecture.json`；复用既有提交裁剪、`c.filters` 导出、`appliedFilters`/清除筛选与 `pageKey` 重挂载。
- 测试：
  - 新增 `web/tests/filter-time-quick.test.tsx`（10 例，受控 `Date`）。
  - 新增 `tests/browser/focus/usage.mjs`，扩展 `tests/browser/focus/records.mjs`（1280/390 真实服务旅程与截图）。
  - 扩展 `tests/browser/console.mjs` 的 `recent-range-${width}` stage（三视口真实服务旅程）。

## AC 对应用例

| AC | 持久用例 | 定向结果 |
| --- | --- | --- |
| AC-1.1 两页显示快捷项（`type=button`） | `filter-time-quick` 前两例；`focus/usage.mjs`、`focus/records.mjs`；`console.mjs` `recent-range-${width}` 检查按钮组与 `type=button` | 组件 10/10 通过；focus 1280/390 通过；console 390/1280 通过 |
| AC-1.2 同 UTC 格式、精确 1h/24h、跨午夜/月末/年末/闰年 | `filter-time-quick`：午夜/年末（2026-01-01T00:30:45Z）、24h 跨年、2028-02-29 闰年；browser 旅程校验正则、秒差 3600/86400 与终点接近点击时刻 | 通过 |
| AC-1.3 保留其他字段含空白 | `filter-time-quick` 保留 `公共模型`/`Key ID`/`终态`/`Request ID` 原始空白；focus/console 校验草稿保留 | 通过 |
| AC-2.1 只填表不查询、不改结果/页码/已应用筛选 | `filter-time-quick` 点击前后 fetch 计数不变、未提交不出现清除筛选；browser 旅程监听 `/admin/api/usage` 与 `/admin/api/workspace/requests` 无新增请求 | 通过 |
| AC-2.2 手工改写后按实际输入提交、非法时间提示 | `filter-time-quick` 裁剪后提交改写值、非法时间报错恢复；`console.mjs` 用量页手工改写提交、日志页 `not-a-time` 报错后快捷填充重提恢复 | 通过 |
| AC-2.3 导出使用已应用范围 | `filter-time-quick` 未提交导出旧范围（无 from/to 或旧 from/to），提交后导出新实际范围；`console.mjs` 日志页提交后点击 24h 草稿再导出，导出参数仍为已应用 1h 范围 | 通过 |
| AC-3.1 重复点击从当下重算、覆盖手工改写 | `filter-time-quick` 推进受控时钟后重复点击及手工改写后再点击 | 通过 |
| AC-3.2 桌面/窄屏可见可点、无横向溢出 | focus 1280/390、console 1280/390 检查 boundingBox 在视口内与 `scrollWidth <= innerWidth` | 通过 |
| AC-3.3 非法时间恢复与 #208 清除筛选兼容 | `filter-time-quick` 非法时间恢复、快捷草稿不显示清除、已应用后清除并复位草稿；`records-clear-filters` 回归；console 复用/清除 | 通过 |
| AC-3.4 原有页码/空白/租户/切页语义 | 复用 `records-clear-filters` / `usage-summary` / `records-export` / `records-navigation` / `app-scope`；本次运行 `records-clear-filters` 与 `usage-summary` 回归通过 | 回归通过 |

## 定向运行结果

- 修前基线组件测试（新增用例对基线代码）：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/filter-time-quick.test.tsx` → 10 failed（缺少快捷按钮，确认用例捕捉原缺失）。
- 修后组件测试：同一命令 → 10 passed；再跑 `filter-time-quick` + `records-clear-filters` + `usage-summary` → 3 files / 25 tests passed。
- 修前基线浏览器旅程：`scope=before`（`make browser-focus-before`，FOCUS_BASE `f05c1d8d21a7384096c6d3630f41141a72e6300e`）→ records/usage 1280、390 均在新增快捷项检查失败，并已抓取基线图。
- 修后聚焦旅程：`scope=focus`（`make browser-focus`，候选构建 JS `94ea508ccb65` / CSS `index-JB4KVcJb.css`）→ records 1280/390 各 35 checks passed，usage 1280/390 各 12 checks passed。
- 真实控制台定向复验：`scope=390`（`make dev-browser BROWSER_RECHECK_WIDTH=390`）与 `scope=1280` → `console-real-go-ui` passed，含新增 `recent-range-${width}` stage。
- 待固定回归节点执行：`make verify-change`（包含 `node-react-components` 与三视口 `browser-console-quick`，以及新增/改动的 focus 旅程）。

## 截图版本与复现

- 基线截图：HEAD `f05c1d8d21a7384096c6d3630f41141a72e6300e`，`scope=before` 生成，存于 `development/evidence/before-{usage,records}-{1280,390}-{initial,after-click}.png`。
- 候选截图：当前工作区候选构建（JS `94ea508ccb65`），`scope=focus` 生成，存于 `development/evidence/after-{usage,records}-{1280,390}-{initial,after-click}.png`。
- 配对场景：`initial` 为进入页面并填写其他草稿字段后、点击快捷项前；`after-click` 为点击「最近 1 小时」后（基线因无按钮保持原样）。场景、视口、主题（浅色/跟随系统）与操作时刻一致。
- 复现：
  - `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/filter-time-quick.test.tsx`
  - 浏览器工具 `scope=before` → `scope=focus`（同序列截图）
  - 浏览器工具 `scope=390` / `scope=1280`（或完整 `make verify-change`）
