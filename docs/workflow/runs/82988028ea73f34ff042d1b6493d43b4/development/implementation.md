# 实现记录：调用日志一键清除已应用筛选（Issue #208）

- Run：`82988028ea73f34ff042d1b6493d43b4`；节点 development；执行 5
- 依据：同目录 `requirements.md`、`design.md`；基线 `6613e6c182024f7de21390bc8ae6798680fc4384`
- 范围：仅前端调用日志与共享筛选表单的只读展示插槽；未改后端、导出契约、样式、`architecture.json` 或持久化。

## 1. 改动

| 文件 | 改动 |
|---|---|
| `web/src/shared/ui.tsx` | `FilterForm` 增加可选 `children?: ReactNode`，渲染在「筛选」提交按钮之后、`<form className="filters">` 内；不读取也不管理已应用条件，不放按钮文案或清除逻辑。用量分析页仍以 `<FilterForm />` 调用，DOM 不变。 |
| `web/src/features/records.tsx` | 新增文件内 `appliedFilters(filters)`，以 `(value ?? '').trim() !== ''` 判定已应用条件，同时供「清除筛选」按钮与 `RecordsTable` 的零结果文案使用，避免两处规则漂移。存在已应用条件时向 `FilterForm` 传入 `type="button"` 的「清除筛选」按钮，点击执行 `c.setFilters({})`；不存在时不渲染按钮。 |
| `web/tests/records-clear-filters.test.tsx` | 新增离线持久回归（7 个用例）。 |
| `web/tests/usage-summary.test.tsx` | 补充断言：用量分析页在筛选报错与已应用筛选状态下均不渲染「清除筛选」。 |
| `tests/browser/focus/records.mjs` | 新增真实 Go 服务聚焦旅程（1280/390）：无筛选/未提交输入/空白提交无清除按钮；零结果与非法时间报错下清除、请求参数、页码、租户、输入框、旧错误/文案清理与无横向滚动（24 项断言/视口）。 |
| `tests/browser/console.mjs` | 扩展 records 阶段：初始/未提交输入无清除按钮；已应用筛选按钮可见且在视口内且无横向溢出；零结果清除与非法时间报错清除后请求均无任何旧筛选参数、`page=1`、租户不变、旧零结果/错误消失、无筛选行恢复、清除按钮隐藏；清除后导出携带租户且无旧筛选条件。保留原有 Request ID 裁剪、操作类型、详情与手动修正非法时间断言不变。 |

未新增筛选状态副本，未改动 `pageKey` 重挂载机制；清除筛选复用现有 `filtersSet`（清空 `filters` 并把 `pageNumber` 置 1），表单清空与旧错误清除由 `App` 的 `pageKey`（含 `JSON.stringify(filters)`）重挂载保证。

## 2. AC → 测试 → 结果

| AC | 持久测试 | 本地结果 |
|---|---|---|
| AC-1.1 已应用条件出现清除操作 | `records-clear-filters.test.tsx`（多字段、Key「历史」、详情「在当前范围查看日志」）；`focus/records.mjs`；`console.mjs` records 阶段 | 通过 |
| AC-1.2 一次清除清空输入框、无筛选重读与导出 | `records-clear-filters.test.tsx`（多字段清除请求无筛选参数且 `page=1`，导出仅剩租户）；`console.mjs` records 阶段（真实 Go 导出请求） | 通过 |
| AC-1.3 保持租户与页面、页码回 1、无已应用条件不提供操作 | `records-clear-filters.test.tsx`（第 2 页清除回第 1 页、租户/页面标题不变；初始/未提交/空表单/空白提交无按钮；Key 历史清除）；`focus/records.mjs`；`console.mjs` records 阶段 | 通过 |
| AC-2.1 零结果可清除恢复 | `records-clear-filters.test.tsx`（Request ID 未命中专用文案与通用零结果文案，清除后无筛选行恢复且旧文案消失）；`focus/records.mjs`；`console.mjs` records 阶段 | 通过 |
| AC-2.2 非法时间报错时清除不受错误区影响 | `records-clear-filters.test.tsx`（清除按钮不在 `.error` 内且可点）；`focus/records.mjs`；`console.mjs` records 阶段 | 通过 |
| AC-2.3 报错清除后无旧错误、字段清空、导出无旧条件；清除后无筛选读取失败显示新错误并可重试 | `records-clear-filters.test.tsx`（非法时间清除重读、导出无旧参数；清除后 503 只显示新读取失败，重试恢复；空白/空表单无按钮） | 通过 |
| AC-3.1 1280/390 可见可点、无需横向滚动、不新增横向滚动 | `focus/records.mjs`（两视口 24 项断言含 boundingBox 与 `scrollWidth <= innerWidth`）；`console.mjs` 1280/390 真实 Go 服务旅程 | 通过 |
| AC-3.2 手动筛选、页码、去空白、分页与导出保持 | `records-request-id.test.tsx`、`records-navigation.test.tsx` 原样通过；`console.mjs` 原 records 断言保留 | 通过 |
| AC-3.3 详情、租户与路由行为保持；未提交输入不出现操作 | `records-navigation.test.tsx`、`records-operation-type.test.tsx`、`records-export.test.tsx`、新增用例未提交/空白断言；`focus/records.mjs` | 通过 |
| AC-3.4 用量分析页无清除入口且行为不变 | `usage-summary.test.tsx`（新增两处无「清除筛选」断言，原筛选/报错恢复断言不变）；全量 vitest 33 文件通过 | 通过 |

修前可捕捉性：
- 聚焦浏览器旅程在基线 `6613e6c` 上真实失败于 `已应用筛选后出现清除筛选`（`scope=before` 退出码 2），并保留基线截图。
- 临时将 `web/src/features/records.tsx` 恢复到基线后运行 `records-clear-filters.test.tsx`：`6 failed | 1 passed`（仅“无已应用条件不提供操作”通过），恢复候选后 `7 passed`，证明新用例能捕捉原缺失行为。

## 3. 本地实际执行

| 命令 / 入口 | 结果 |
|---|---|
| `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/records-clear-filters.test.tsx web/tests/records-request-id.test.tsx web/tests/records-navigation.test.tsx web/tests/usage-summary.test.tsx` | 4 文件 26 用例通过 |
| 同上扩展 records/operation-type/export/async-body | 7 文件 37 用例通过 |
| `./node_modules/.bin/vitest run --config web/vite.config.ts` | 33 文件 226 用例通过 |
| `./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` | 通过 |
| `make format-check` | 通过 |
| `make build` | 通过 |
| 项目浏览器工具 `scope=before` | 退出码 2（预期基线失败：`已应用筛选后出现清除筛选`），1280/390 各记录基线截图 |
| 项目浏览器工具 `scope=focus` | 退出码 0；`tests/browser/focus/records.mjs` 1280/390 各 24 checks、1 shot，`result=passed` |
| 项目浏览器工具 `scope=1280` | 退出码 0；`BROWSER_CONSOLE width=1280 result=passed`，`console-real-go-ui` 含 records 扩展阶段（116.4s） |
| 项目浏览器工具 `scope=390` | 退出码 0；`BROWSER_CONSOLE width=390 result=passed`，`console-real-go-ui` 含 records 扩展阶段（109.7s） |

## 4. 视觉证据（同一场景、视口、浅色/跟随系统、相同操作时刻）

状态：调用日志页以请求编号 `missing-request-id` 筛选得到零结果（输入框保留该条件、结果区显示「未找到该 Request ID 对应的请求，请确认 ID 完整无误」），并在断言前抓取；同一旅程同一数据由新建的 `Focus Records <width>` 租户产生。

- 基线（`6613e6c`，无改动 HEAD）：`development/evidence/before-records-clear-1280.png`、`development/evidence/before-records-clear-390.png`
- 候选（当前工作区，前端构建清单 `307e250ebc7b`）：`development/evidence/after-records-clear-1280.png`、`development/evidence/after-records-clear-390.png`
- 候选补充证据（仅改动后，真实 Go 服务 `console.mjs`）：`development/evidence/after-records-zero-result-1280.png`、`development/evidence/after-records-invalid-time-390.png`

差异：基线筛选栏在「筛选」后没有操作；候选在「筛选」后新增「清除筛选」按钮，1280 与 390 下均在同一行/下一行自然换行、不产生页面横向滚动，其余布局与零结果文案未变。

复现方式：
1. 基线截图：在候选工作区存在新旅程 `tests/browser/focus/records.mjs` 时执行项目浏览器工具 `scope=before`（即 `make browser-focus-before`，从 HEAD 独立构建原始前端与 Go 服务）；预期失败于清除按钮断言并输出 `FOCUS_IMAGE`。
2. 候选截图与聚焦结果：`scope=focus`（`make browser-focus`），输出 1280/390 各 1 张图与 24 项断言通过。
3. 真实 Go 服务集成：`make build` 后 `scope=1280` / `scope=390`（等价 `go run ./tests/browser -quick -console-width=<width>`），records 阶段输出 `records-clear-*.png` 并全部通过。

## 5. 待固定检查项

- 自动化回归节点执行 `make verify-change`：按改动会选中 `node-lint`、`node-react-components`、三视口 `browser-console-quick`（含新增聚焦旅程）以及 `browser-console-one-width`（390）等；本节点未在沙箱内重复整套固定回归与独立 QA。
- 架构边界未变；`make architecture-check` 可由固定流程按需复核。
