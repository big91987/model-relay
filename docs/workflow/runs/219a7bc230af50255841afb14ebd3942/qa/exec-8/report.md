# Issue #213 独立验收报告：用量分析与调用日志快捷填写最近时间范围

> 日期：2026-12-15（本地）/ 2026-12-14 UTC
> 仓库/分支/Commit：`model-relay`，`workflow/219a7bc230af50255841afb14ebd3942`，HEAD `f05c1d8d21a7384096c6d3630f41141a72e6300e`（含候选未提交改动）
> 部署制品与环境：由项目浏览器工具在隔离临时目录启动的真实 Go 控制台（schema 13，SQLite custom，in-process production handler，controlled loopback 上游，`provider=controlled_http_not_supplier`）；Chromium 147.0.7727.15 / Playwright 1.59.1；Go 1.27.4；Node 26.13.0；React 19.3.1；Vite 7.3.8；候选控制台构建 `94ea508ccb65`
> 验收模式：短轮复验（单一共享组件增量；核对完整 AC-1～AC-3 及相邻回归）
> 结论：**Go（验收通过）**

## 1. 结论摘要

- 用量分析与调用日志两页的快捷时间范围行为均已在当前候选上由真实 Go 控制台、独立浏览器旅程复验通过；两页在 1280px 与 390px 下均显示可操作且无遮挡的「最近 1 小时」「最近 24 小时」，填入相同 UTC 秒级格式并精确相差 3600/86400 秒。
- 快捷项只修改本地草稿：不发起查询或导出、不改变结果区/已应用筛选/页码；手工改写后提交按裁剪后的实际输入生效；导出始终使用已应用范围；非法时间错误提示、表单保持可编辑及快捷恢复均正常，#208「清除筛选」语义未被草稿污染。
- 同版固定回归回执（`make verify-change`，增量选测，exit 0）覆盖 `core`、`node-frontend`、`node-react-components`（34 文件 / 236 用例）、三视口 `browser-console-quick` 与改动 focus 旅程；架构评审回执无发现（baseline findings 0、regressions 0、advisories 0、unresolved 0）。
- 未发现 P0～P3 产品缺陷；研发交付的 16 张前后截图逐张核对，与基线/候选、视口、场景一致。无未验 AC；外部真实供应商调用按需求不在本期范围。
- 质量趋势：本 Issue 首轮增量验收，无上一轮基线可比；新增自动化资产（组件 10 例、独立探针 1 例、focus 与三视口旅程）均真实执行并通过，固定门禁与独立实测证据一致。

## 2. 被验快照与范围

| 项 | 记录 |
| --- | --- |
| 基线 | `f05c1d8d21a7384096c6d3630f41141a72e6300e`（main，含 #208） |
| 候选改动 | `web/src/shared/ui.tsx`（共享 `FilterForm`）、`web/src/styles/app.css`、`tests/browser/console.mjs`、`tests/browser/focus/records.mjs`、新增 `tests/browser/focus/usage.mjs`、新增 `web/tests/filter-time-quick.test.tsx` |
| 未提交改动 | 工作区候选（已确认与固定回归快照一致；固定回执 `source_unchanged=true`、`candidate_unchanged=true`，源码 SHA-256 `e8af9b01…0e0ae` 前后相同；本轮 QA 未修改产品实现） |
| 角色/范围 | 平台管理员 `admin · 平台管理员`，租户「全部租户」/ `Focus Records 1280` / `Focus Records 390`，主题「跟随系统」（浅色） |
| 数据 | 隔离临时数据库；空数据及受控夹具页面（无真实供应商调用、无敏感数据） |
| 环境限制 | 本地 Bash 沙箱禁止 loopback 绑定，直接 `go run` 启动服务会被沙箱拒绝；全部真实浏览器验证通过项目配置的浏览器工具（host-only）执行，符合项目测试入口约定 |

## 3. 验收矩阵（保留 AC 原文）

### AC-1 原句

> 两处均使用相同的 UTC 格式。以同一时刻为终点，起点严格相差 1 小时或 24 小时，跨日时正确。保留模型、Key、状态与 Request ID 等其他条件。

| AC | 关键断言（实际验证） | 证据与类型 | 结论 |
| --- | --- | --- | --- |
| AC-1.1 两页显示快捷项 | 两页均存在 1 个 `role=group`「最近时间范围」，内含「最近 1 小时」「最近 24 小时」两个 `type=button` 的可点击按钮。 | **独立实测**：`qa-independent-focus-journey.mjs.txt` 在 1280/390 各 81 checks（含 `elementFromPoint` 遮挡检查）；同版固定回执 `focus` records 35×2、usage 12×2、`filter-time-quick` 10 例、`browser-console-quick` 三视口。 | Pass |
| AC-1.2 同 UTC 格式、严格 1h/24h、跨日正确 | 真实浏览器：两页 1h/24h 输入值均匹配 `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$`；`Date.parse(to)-Date.parse(from)` 精确为 3600000/86400000 ms；终点距点击时刻 `<120000ms`（本机为 UTC+8，可捕捉误用本地时间的实现）。受控时钟探针：`2026-03-01T00:00:30.999Z` → 1h `2026-02-28T23:00:30Z`/`2026-03-01T00:00:30Z`，24h `2026-02-28T00:00:30Z`/`2026-03-01T00:00:30Z`（闰年月末跨日）。代码仅取一次 `new Date()` 并整毫秒相减，用 `toISOString().slice(0,19)+'Z'` 格式化。 | **独立实测**：`qa-independent-focus-receipt.txt`、`vitest-qa-probe.log`、`qa-filter-time-probe.test.tsx.txt`；**同版回执复核**：`filter-time-quick` 覆盖跨午夜/年末/闰年并随固定回归通过；`vitest-quick-and-regression.log` 中该文件独立复跑通过。 | Pass |
| AC-1.3 保留其他筛选条件 | 真实浏览器在填写带首尾空白的公共模型、Key ID、终态、Request ID 后点击 1h 与 24h，四个字段原值（含空白）逐字保留；提交后查询携带裁剪后的值。 | **独立实测**：`qa-independent-focus-receipt.txt`（81 checks/视口）；**同版回执复核**：`filter-time-quick` 保留未裁剪空白用例随固定回归通过。 | Pass |

### AC-2 原句

> 点快捷项只填表，不立即发起查询。允许手工改写，再提交时以实际输入为准，导出使用已应用范围。

| AC | 关键断言（实际验证） | 证据与类型 | 结论 |
| --- | --- | --- | --- |
| AC-2.1 只填表不查询、不改结果/页码/已应用筛选 | 真实浏览器监听 GET `/admin/api/usage`、`/admin/api/workspace/requests` 及其 `/export`：点击 1h/24h 后请求数不增；用量结果区保持「起始 未设置 · 截止 未设置」；未提交草稿不出现「清除筛选」；已应用后再点快捷项仍不查询、结果区保持旧已应用范围。独立组件探针在调用日志第 2 页（26 条/每页 20）点击快捷项后请求数不变、仍为「第2页 · 26条」、最后请求仍含 `page=2` 与已应用 `request_id`、「清除筛选」仍在、其他草稿保留。 | **独立实测**：`qa-independent-focus-receipt.txt`、`vitest-qa-probe.log`、`qa-filter-time-probe.test.tsx.txt`；**同版回执复核**：`browser-console-quick` 与 `browser-focus-matched`、`filter-time-quick`。 | Pass |
| AC-2.2 手工改写后按实际输入提交；非法时间提示 | 真实浏览器两页分别把填入值改为带首尾空白的 `2026-09-01T00:00:00Z`/`2026-09-02T00:00:00Z` 与 `2026-10-01T00:00:00Z`/`2026-10-01T01:00:00Z` 后提交：实际 GET 查询参数为裁剪后的这些值，其他筛选同样裁剪，调用日志查询 `page=1`。两页在提交 `from=not-a-time` 时真实 Go 服务返回 400、显示「读取失败：时间筛选无效」、输入框仍为 `not-a-time` 且可编辑；点击快捷项再提交返回 200、错误消失。 | **独立实测**：`qa-independent-focus-receipt.txt`（含错误态与恢复截图）；**同版回执复核**：`console.mjs` recent-range stage 覆盖用量手工改写与日志非法时间恢复，随 `browser-console-quick` 通过。 | Pass |
| AC-2.3 导出使用已应用范围 | 真实浏览器：用量页未提交时导出请求无 `from/to`；提交后导出携带新已应用范围；提交后再点 24h 草稿，导出仍为旧已应用范围。调用日志页应用手工范围后点击 24h 草稿再导出，实际导出请求的 `from/to` 与 `request_id` 仍为已应用值。 | **独立实测**：`qa-independent-focus-receipt.txt`；**同版回执复核**：`filter-time-quick`（日志页未应用/已应用旧范围草稿导出）、`console.mjs` 日志页导出、固定回归通过。 | Pass |

### AC-3 原句

> 再次选择快捷项时从当下重新计算。桌面、窄屏操作可用，保留已有的非法时间提示与恢复行为。

| AC | 关键断言（实际验证） | 证据与类型 | 结论 |
| --- | --- | --- | --- |
| AC-3.1 再次选择从当下重算并覆盖手工改写 | 真实浏览器：手工改为 2020 年范围后点 1h，被当前范围覆盖；等待 1.1s 后再点 1h，终点至少前进 1000ms 且差值仍 3600s；1h 后点 24h 差值严格 86400s。 | **独立实测**：`qa-independent-focus-receipt.txt`；**同版回执复核**：`filter-time-quick` 以受控时钟推进 00:30:45 → 05:15:20 → 06:45:10 验证重复点击及手工改写覆盖，随固定回归通过。 | Pass |
| AC-3.2 桌面/窄屏可见可点、无遮挡、无横向滚动 | 1280px 与 390px 两页：按钮可见且 enabled、`boundingBox` 完全位于 1280×900 / 390×900 视口内、按钮中心 `document.elementFromPoint` 命中按钮自身（未被抽屉/其他元素遮挡）、`document.documentElement.scrollWidth <= innerWidth`；截图确认填充值正常显示。 | **独立实测**：`qa-independent-focus-receipt.txt`、`qa-independent-usage-{1280,390}-after-click.png`、`qa-independent-records-{1280,390}-after-click.png`；**同版回执复核**：focus 1280/390 与 `browser-console-quick` 390/1280/1440 通过。 | Pass |
| AC-3.3 非法时间恢复与 #208 清除筛选兼容 | 真实浏览器：两页非法时间 400 后表单仍可编辑，快捷填充并提交 200 恢复；调用日志未提交快捷草稿不显示「清除筛选」，已应用条件时即使存在 24h 草稿「清除筛选」仍显示，点击后请求无任何筛选参数、`page=1`、表单草稿清空、按钮消失；用量→日志切页保留已应用筛选并可清除。 | **独立实测**：`qa-independent-focus-receipt.txt`、`qa-independent-records-390-recovered.png`；**同版回执复核**：`records-clear-filters` 随固定回归通过且独立复跑通过（`vitest-quick-and-regression.log`）；focus records 35 checks。 | Pass |
| AC-3.4 原有行为不变 | 代码差异仅共享 `FilterForm`、`.filter-quick` 样式与测试，未改 `scope.ts`、Go 后端、查询/导出地址、权限。独立实测覆盖手工筛选提交回第 1 页、切页保留筛选；独立复跑 `records-clear-filters`（含空白视为未填）、`usage-summary`；固定回执 34 文件 236 用例（含 `app-scope`、`records-export`、`records-navigation` 等）与三视口控制台旅程全绿；`core` format-check/vet/build 通过。 | **独立实测**：`qa-independent-focus-receipt.txt`、`vitest-quick-and-regression.log`；**同版回执复核**：`verification-receipt-summary.txt`、`architecture-review-receipt.txt`。租户切换/登出重置未单独重建浏览器步骤，由未变更的 `scope.ts` 与同版 `app-scope` 用例回执覆盖。 | Pass |

## 4. 核心用户旅程

| Journey | AC | Actor / 范围 | 起始状态 | 连续 UI 步骤（真实 Go 控制台，同一会话） | 预期/最终事实 | 结果 |
| --- | --- | --- | --- | --- | --- | --- |
| J-UI-1 用量快捷填写→手工改写→非法时间恢复→导出 | AC-1、AC-2、AC-3 | 平台管理员，全部租户，1280 与 390 各一次 | 空数据隔离库，用量分析页 | 填其他草稿（含空白）→ 点 1h → 点 24h → 手工改 2020 范围再点 1h → 等 1.1s 重点 1h → 未提交导出 → 填 `not-a-time` 提交（400/错误/表单可编辑）→ 点 1h 提交（200/错误消失）→ 手工改 2026-09-01..02 加空格提交 → 导出 → 点 24h 草稿再导出 | 草稿与请求均符合 UTC 精确差值；未提交导出无时间、提交后导出与应用结果为新范围；新草稿不入导出、不触达查询；最终以真实 GET 参数与页面状态核对 | Pass（81 checks/视口） |
| J-UI-2 调用日志快捷填写→提交→清除筛选→导出→非法恢复 | AC-1、AC-2、AC-3 | 平台管理员，全部租户，1280 与 390 各一次 | 从用量页切入（保留已应用筛选） | 清除筛选（草稿清空）→ 填其他草稿（含空白）→ 1h/24h → 手工改 2026-10-01 范围加空格提交 → 点 24h 草稿导出 → `not-a-time` 提交 400 → 点 1h 提交恢复 200 → 清除筛选 | 清除仅作用于已应用条件并重置草稿；未提交 24h 不影响导出；非法时间可恢复；清除后请求无筛选、回到第 1 页、草稿空；以真实请求参数与页面状态核对 | Pass（81 checks/视口） |
| J-COMP-1 第 2 页快捷填充保持页码 | AC-2.1、AC-1.2 | 组件级 mock 后端，调用日志页 | 26 条数据、已应用 Request ID、第 2 页 | 填其他草稿 → 点 1h → 点 24h | 请求数不增、仍第 2 页、已应用筛选与清除按钮保持、草稿保留；跨闰年 2 月末 UTC 值精确 | Pass（1/1） |
| J-REG-1 固定回归与架构 | 全部 AC + 不变项 | 隔离副本固定门禁 | 候选快照 | `make verify-change` 增量选测；架构评审 | 5 组全部 exit 0；架构无发现/无回归；`post` 真实供应商组因无私有配置 not_run（本期不要求） | Pass（同版回执） |

说明：J-UI-1/J-UI-2 的用户步骤全部在浏览器完成，无脚本/API 代填用户步骤；仅登录由测试框架使用隔离库管理员凭据。隔离服务与临时库在进程退出时自动清理，环境已恢复，未遗留在共享数据中。

## 5. 反例检查（关键断言能否漏掉错误结果）

- **「按钮存在」不等于能正确使用**：独立旅程不停留在可见性，直接读取输入框值、真实 GET 查询参数、导出 URL 参数与页面结果区/错误区文本；仅显示按钮但未填值或触发查询都会被断言捕捉。
- **仅测第 1 页可能漏掉页码变化**：J-COMP-1 主动切到第 2 页后点击快捷项，断言最后请求仍 `page=2` 且无新增请求；仅靠服务端固定第 1 页无法通过。
- **本地时间误写成 UTC 可能满足差值但终点错误**：正则强制 `Z` 格式，同时断言终点距 `Date.now()` 小于 120s；本机为 UTC+8，若误用本地时间拼 `Z` 会偏移数小时而失败；受控时钟又断言了跨年/闰年精确字符串。
- **只测草稿不测已应用范围**：同时断言未提交导出无时间、提交后导出新范围、提交后再填 24h 草稿导出仍为旧已应用范围；并检查结果区「起始/截止」与已应用值一致。
- **非法时间仅检查提示文案可能漏掉恢复失败**：提交 400 后继续点击快捷项并真实提交，要求返回 200、错误消失、恢复后的查询携带精确 1h 范围且其他条件保留。
- **#208 清除只检查按钮可见性不足**：分别检查未提交草稿无按钮、已应用后按钮存在且草稿不干扰、点击清除后的真实请求无筛选参数、`page=1`、草稿清空、按钮消失。
- **窄屏只看截图可能漏掉遮挡**：除 `scrollWidth <= innerWidth` 与视口边界外，用 `elementFromPoint` 确认按钮中心实际命中按钮，未被侧栏/容器遮挡。

## 6. 研发截图与视觉核对

逐张打开并核对 `development/evidence/` 下全部 16 张截图（`before-{usage,records}-{1280,390}-{initial,after-click}.png`、`after-{usage,records}-{1280,390}-{initial,after-click}.png`）：

- 基线（before）两页 1280/390 仅有「筛选」按钮，无快捷项；用量「全部租户」、日志租户 `Focus Records 1280/390`、主题跟随系统（浅色）、已填其他草稿字段（`keep-draft-model` / `draft-keep` + `success`）。
- 候选（after）相同页面/视口/主题/场景下显示「最近 1 小时」「最近 24 小时」；`initial` 为点击前（其他草稿已填、时间为空），`after-click` 为点击后（两个 UTC 秒级时间已填，起止相差整小时，其他草稿保留，结果区仍为未应用状态）。
- 390px 候选表单正常换行，三个操作按钮（1h/24h/筛选）位于视口内，无横向溢出；1280px 同卡片内对齐正常。
- 开发截图中的时间戳为研发截图时刻，本轮 QA 独立截图时间戳不同但布局、字段、格式、状态一致；未发现缺图、错页、错视口或与操作不符。独立 QA 截图见 `qa-focus-*-after-click.png` 与 `qa-independent-*-after-click/recovered.png`。

## 7. 缺陷与非阻塞观察

- **P0/P1/P2/P3 产品缺陷：0 项**。未发现需交回研发处理的问题。
- **测试摘要文案观察（非产品缺陷，不影响判定）**：`tests/browser/console.mjs` 的 `console-real-go-ui` coverage 摘要字符串未追加新 `recent-range` 字样；但 `recent-range-${width}` stage 位于连续执行路径中，固定回归 `browser-console-quick` 三视口 exit 0 证明其实际执行通过（若失败会中断旅程）。仅影响日志摘要可读性，建议后续顺手补充，不阻塞本 Issue。

## 8. 未执行与环境限制

- **真实供应商调用**：`real-*` post 组因 `private_config_absent` 为 `not_run`；需求明确本期为控制台本地状态操作、不要求真实供应商调用，不影响 AC。
- **跨年/月末瞬时**：真实浏览器使用当前系统时钟，无法把浏览器时钟拨到跨年瞬间；跨日/月末/闰年精确性由受控时钟组件测试（独立探针 + 同版 `filter-time-quick`）与单份 UTC 计算实现覆盖，真实浏览器验证同实现的实际请求与页面结果。已在 AC-1.2 明示证据层级。
- **租户切换/登出重置**：本轮未重建浏览器步骤，依据未修改 `scope.ts` 与同版固定回归 `app-scope` 6 用例及完整控制台旅程回执复核；页面切换保留筛选已由独立浏览器实测。
- **本地沙箱限制**：直接 Bash 启动 Go 监听被沙箱拒绝，属环境限制而非产品失败；项目配置的浏览器工具在 host-only 环境完成全部浏览器实测。

## 9. 阶段边界、环境恢复与质量趋势

- **阶段边界**：本期仅验收 #213 快捷时间范围；未引入自动刷新、新后端参数/接口、CSV 契约或持久化上次选择（均明确不在本期），后续新能力不纳入本轮判定。
- **环境恢复**：所有浏览器/组件验证使用隔离临时目录、临时数据库与自动退出进程；QA 临时 journey 与探针源码已归档为 `.txt` 并从候选测试树移除，候选产品文件未被 QA 修改；共享环境未遗留测试数据或后台进程。
- **自动化沉淀**：研发已沉淀组件测试 `filter-time-quick.test.tsx`、focus 旅程 `usage.mjs`/`records.mjs` 扩展、三视口 `console.mjs` stage；QA 独立旅程与探针源码已归档，可按报告路径恢复复跑。
- **质量趋势**：本 Issue 首轮增量验收；无上轮缺陷/回归对比。固定门禁和本轮独立实测全部通过，新增断言覆盖正常、边界、草稿/已应用边界、导出、非法恢复、清除兼容与双视口可操作性，剩余风险低。

## 10. Go / No-Go

**Go（验收通过）**：AC-1～AC-3 全部验证通过，无 P0/P1/P2/P3 产品缺陷；同版固定回归 `make verify-change` 五组全部 exit 0，架构评审无发现/无回归。可交回 `qa_check` 核对验收证据。

## 11. 证据索引（均位于 `docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-8/`）

- `report.md`（本报告）
- `evidence/vitest-quick-and-regression.log`：独立复跑 `filter-time-quick` + `records-clear-filters` + `usage-summary`（3 文件 / 25 用例通过）
- `evidence/vitest-qa-probe.log`、`evidence/qa-filter-time-probe.test.tsx.txt`：独立组件探针（第 2 页保持 + 闰年 2 月末跨日，1 用例通过；复跑时恢复到 `web/tests/qa-filter-time-probe.test.tsx`）
- `evidence/browser-focus-receipt.txt` + `evidence/qa-focus-*-after-click.png`：项目浏览器工具 `scope=focus` 独立实测（candidate build `94ea508ccb65`，exit 0；records 35 checks×2、usage 12 checks×2）
- `evidence/qa-independent-focus-receipt.txt`、`evidence/qa-independent-focus-journey.mjs.txt`：独立真实 Go 浏览器旅程（1280/390 各 81 checks，exit 0；复跑时恢复到 `tests/browser/focus/qa213.mjs` 后通过浏览器工具 `scope=focus` 运行）
- `evidence/qa-independent-{usage,records}-{1280,390}-after-click.png`、`evidence/qa-independent-records-{1280,390}-recovered.png`：独立实测截图（已打开核对）
- `evidence/verification-receipt-summary.txt`：同版固定回归回执 `test-results/verification/20261214T162751Z-3697983216` 摘要（`make verify-change` exit 0，5 组通过，236 组件用例）
- `evidence/architecture-review-receipt.txt`：架构/代码评审回执摘要（exit 0，no_findings，0 回归/0 未决）
