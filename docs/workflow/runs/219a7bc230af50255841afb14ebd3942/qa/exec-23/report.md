# Issue #213 独立验收报告（执行 23，主干整合后复验）：用量分析与调用日志快捷填写最近时间范围

> 日期：2026-12-14 UTC / 2026-12-15 本地（UTC+8）
> 仓库/分支：`model-relay`，`workflow/219a7bc230af50255841afb14ebd3942`
> 被验候选：`HEAD=51dfb9d96e5852b34af2fa0b2daa923d425b8c9c` + 已解决并暂存的合并 `MERGE_HEAD=485efbd63e1bed01ca1a2f8210321d7dd3efd93d`（本地合并未提交，由平台提交）
> 基线：整合基线 `485efbd63e1bed01ca1a2f8210321d7dd3efd93d`（main，含 #216 租户名称搜索）；功能原基线 `f05c1d8d21a7384096c6d3630f41141a72e6300e`（含 #208）
> 环境：项目浏览器工具 host-only 启动的真实 Go 控制台（schema 13，SQLite custom，in-process production handler，受控 loopback 上游，`provider=controlled_http_not_supplier`）；Chromium 147.0.7727.15 / Playwright 1.59.1；Go 1.27.4；Node 26.13.0；Vitest 5.1.2；候选控制台构建 `0594579b7414`
> 验收模式：整合后增量复验（完整 AC-1～AC-3 + #216 共存回归；复用同版固定回归与代码/架构评审回执，独立实测关键行为与覆盖缺口）
> 结论：**Go（验收通过）**

## 1. 结论摘要

- 研发已在 `51dfb9d` 上整合主干 `485efbd`（#216 租户名称搜索），唯一冲突 `web/src/styles/app.css` 已正确解决：独立对账确认两侧规则均完整保留（相对 `485efbd` 仅新增 `.filter-quick` 一行；相对 `51dfb9d` 仅新增 `.tenant-search` 两规则），`git diff 485efbd` 变更面仅 6 个功能/测试文件，`#216` 文件相对 `485efbd` 无差异，`architecture.json` 未改，`git diff --check` exit 0。
- 在当前合并候选上，独立真实浏览器旅程（1280/390）覆盖 AC-1～AC-3 全部关键行为：两页快捷项可见可点无遮挡、UTC 秒级格式、起止严格相差 3600/86400 秒、保留其他草稿字段（含首尾空白）、只填草稿不查询/不导出、手工改写按裁剪后实际输入提交、导出使用已应用范围、重复点击从当下重算、非法时间 400 提示与快捷恢复、#208 清除筛选语义与切页保留正常；81 checks × 2 视口全部通过（exit 0）。
- 固定回归回执未包含 `tests/browser/focus/tenants.mjs`（相对基线 `485efbd` 未改动，选测未匹配）；本轮独立使用项目 `focus` 入口在 1280/390 真实 Go 服务复跑 `tenants.mjs`（47 checks × 2）全部通过，#216 租户搜索与本次快捷项共存无回归。
- 同版固定回归回执 `test-results/verification/20261214T164235Z-3979595324`（`make verify-change`，base `485efbd`，exit 0）五组全部通过：`core`、`node-frontend`、`node-react-components`（35 文件 / 243 用例）、三视口 `browser-console-quick`（含 `recent-range-${width}` 与全站旅程）、`browser-focus-matched`（records 35×2、usage 12×2）；`source_unchanged=true`、`candidate_unchanged=true`。独立复核时确认固定回执完成后 product/test 源文件未被修改。
- 同版独立组件测试 4 文件 32 用例（`filter-time-quick`、`tenants`、`records-clear-filters`、`usage-summary`）在当前候选全部通过。
- 架构/代码评审回执（执行 22）无发现/无回归（baseline_findings 0、regressions 0、advisories 0、unresolved 0、archcheck exit 0、model_called true）；本轮独立执行 `make architecture-check` 结果为 `conformant`。
- 研发交付的 16 张前后截图逐张核对，与基线/候选构建、视口与场景相符。无 P0～P3 产品缺陷；无未验 AC；外部真实供应商调用按需求不在本期范围。

## 2. 被验快照与范围

| 项 | 记录 |
| --- | --- |
| 分支 HEAD | `51dfb9d96e5852b34af2fa0b2daa923d425b8c9c`（功能实现提交） |
| MERGE_HEAD | `485efbd63e1bed01ca1a2f8210321d7dd3efd93d`（已暂存合并，无未合并路径，未提交） |
| 候选改动（相对 `485efbd`，排除 `docs/workflow`） | `web/src/shared/ui.tsx`、`web/src/styles/app.css`、`web/tests/filter-time-quick.test.tsx`（新增）、`tests/browser/console.mjs`、`tests/browser/focus/records.mjs`、`tests/browser/focus/usage.mjs`（新增），共 6 文件 +610/−1 |
| 源码快照一致性 | 固定回归回执 `source_before=source_after=9f7a20f7…6f972f`、`source_unchanged=true`、`candidate_unchanged=true`；本轮独立核对 133 个 `web/src`、`web/tests`、`tests/browser` 文件 mtime 均早于回执完成时刻（16:45:33Z），QA 全程未修改产品/测试源文件 |
| 本轮 QA 新增文件 | 仅 `docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-23/`（报告与脱敏证据）；临时独立旅程 `tests/browser/focus/qa213.mjs` 运行后已归档为 `.txt` 并移除 |
| 角色/范围 | 平台管理员 `admin · 平台管理员`，租户「全部租户」/ `Focus Records 1280` / `Focus Records 390`，主题「跟随系统」（浅色） |
| 数据 | 隔离临时数据库；空数据及受控夹具（无真实供应商调用、无敏感数据） |
| 环境限制 | 本地 Bash 沙箱禁止 loopback 绑定，直接 `go run` 启动服务会被拒绝；真实浏览器验证全部通过项目配置的浏览器工具（host-only）执行，符合项目测试入口约定 |

## 3. 验收矩阵（保留 AC 原文）

### AC-1 原句

> 两处均使用相同的 UTC 格式。以同一时刻为终点，起点严格相差 1 小时或 24 小时，跨日时正确。保留模型、Key、状态与 Request ID 等其他条件。

| AC | 关键断言（实际验证） | 证据与类型 | 结论 |
| --- | --- | --- | --- |
| AC-1.1 两页显示快捷项 | 两页共用 `FilterForm` 暴露唯一 `role=group`「最近时间范围」，内含「最近 1 小时」「最近 24 小时」两个 `type=button` 按钮；按钮可见、enabled、`boundingBox` 位于视口内且中心 `elementFromPoint` 命中自身。 | **独立实测**：`evidence/browser-focus-receipt.txt`（`qa213.mjs` 1280/390 各 81 checks，含遮挡检查；`tenants.mjs` 47×2）；**同版回执复核**：`evidence/verification-receipt-summary.txt`（focus usage 12×2、records 35×2、三视口 console recent-range stage、`filter-time-quick` 10 例随固定回归通过）。 | Pass |
| AC-1.2 同 UTC 格式、严格 1h/24h、跨日正确 | 真实浏览器两页：1h/24h 输入均匹配 `^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$`；`Date.parse(to)-Date.parse(from)` 精确为 3600000/86400000 ms；终点距点击时刻 `<120000ms`（本机 UTC+8，可捕捉误用本地时间）。受控时钟组件测试：`2026-01-01T00:30:45.789Z` → 1h `2025-12-31T23:30:45Z`/`2026-01-01T00:30:45Z`（跨午夜/年末）、24h 跨年 `2025-12-31T00:30:45Z`/`2026-01-01T00:30:45Z`；闰年 `2028-03-01T00:10:00Z` → 24h `2028-02-29T00:10:00Z`/`2028-03-01T00:10:00Z`。实现仅取一次 `new Date()`，整毫秒相减，`toISOString().slice(0,19)+'Z'` 统一格式化。 | **独立实测**：`evidence/browser-focus-receipt.txt`、`evidence/vitest-quick-and-regression.log`（`filter-time-quick` 受控时钟用例 10/10 通过）；**同版回执复核**：`evidence/verification-receipt-summary.txt`。 | Pass |
| AC-1.3 保留其他筛选条件 | 真实浏览器在填写带首尾空白的公共模型、Key ID、终态、Request ID 后点击 1h 与 24h，四个字段原值（含空白）逐字保留；提交后查询携带裁剪后的值。组件测试同样验证含空白草稿原样保留。 | **独立实测**：`evidence/browser-focus-receipt.txt`（81 checks/视口）；`evidence/vitest-quick-and-regression.log`；**同版回执复核**：`evidence/verification-receipt-summary.txt`。 | Pass |

### AC-2 原句

> 点快捷项只填表，不立即发起查询。允许手工改写，再提交时以实际输入为准，导出使用已应用范围。

| AC | 关键断言（实际验证） | 证据与类型 | 结论 |
| --- | --- | --- | --- |
| AC-2.1 只填表不查询、不改结果/页码/已应用筛选 | 真实浏览器监听 GET `/admin/api/usage`、`/admin/api/workspace/requests` 及导出：点击 1h/24h 后请求数不增；用量结果区保持「起始 未设置 · 截止 未设置」；未提交草稿不出现「清除筛选」；已应用后再点快捷项仍不查询且结果区保持旧已应用范围。固定回归 `console.mjs` recent-range 与组件测试同样断言点击前后 fetch 计数不变。 | **独立实测**：`evidence/browser-focus-receipt.txt`；**同版回执复核**：`evidence/verification-receipt-summary.txt`（browser-console-quick 三视口、browser-focus-matched、`filter-time-quick`）。 | Pass |
| AC-2.2 手工改写后按实际输入提交；非法时间提示 | 真实浏览器两页把填入值改为带首尾空白的 `2026-09-01T00:00:00Z`/`2026-09-02T00:00:00Z`（用量）与 `2026-10-01T00:00:00Z`/`2026-10-01T01:00:00Z`（日志）后提交：实际 GET 参数为裁剪后的这些值，其他筛选同样裁剪，日志查询 `page=1`。两页提交 `from=not-a-time` 时真实 Go 服务返回 400、显示「读取失败：时间筛选无效」、输入框保留 `not-a-time` 且可编辑；点击快捷项再提交返回 200、错误消失。 | **独立实测**：`evidence/browser-focus-receipt.txt`、`evidence/qa-independent-records-{1280,390}-recovered.png`；**同版回执复核**：`evidence/verification-receipt-summary.txt`（console recent-range、`filter-time-quick`）。 | Pass |
| AC-2.3 导出使用已应用范围 | 真实浏览器：用量页未提交时导出请求无 `from/to`；提交后导出携带新已应用范围；提交后再点 24h 草稿，导出仍为旧已应用范围。日志页应用手工范围后点 24h 草稿再导出，实际导出参数 `from/to` 与 `request_id` 仍为已应用值。 | **独立实测**：`evidence/browser-focus-receipt.txt`；**同版回执复核**：`evidence/verification-receipt-summary.txt`（`filter-time-quick`、console recent-range、`browser-focus-matched`）。 | Pass |

### AC-3 原句

> 再次选择快捷项时从当下重新计算。桌面、窄屏操作可用，保留已有的非法时间提示与恢复行为。

| AC | 关键断言（实际验证） | 证据与类型 | 结论 |
| --- | --- | --- | --- |
| AC-3.1 再次选择从当下重算并覆盖手工改写 | 真实浏览器：手工改为 2020 年范围后点 1h 被当前范围覆盖；等待 1.1s 后再点 1h，终点至少前进 1000ms 且差值仍 3600s；1h 后点 24h 差值严格 86400s。组件测试以受控时钟推进 00:30:45 → 05:15:20 → 06:45:10 验证重复点击与手工改写覆盖。 | **独立实测**：`evidence/browser-focus-receipt.txt`、`evidence/vitest-quick-and-regression.log`；**同版回执复核**：`evidence/verification-receipt-summary.txt`。 | Pass |
| AC-3.2 桌面/窄屏可见可点、无遮挡、无横向滚动 | 1280px 与 390px 两页：按钮可见且 enabled、`boundingBox` 完全位于 1280×900 / 390×900 视口内、按钮中心 `elementFromPoint` 命中按钮自身、`document.documentElement.scrollWidth <= innerWidth`；截图确认填入值正常显示且其他草稿保留。合并后新增样式（`.filter-quick` 与 `.tenant-search` 共存）在 1280/390 无溢出，三视口完整控制台旅程同样通过。 | **独立实测**：`evidence/browser-focus-receipt.txt`、`evidence/qa-independent-usage-{1280,390}-after-click.png`、`evidence/qa-independent-records-{1280,390}-after-click.png`、`evidence/qa-independent-records-{1280,390}-recovered.png`；**同版回执复核**：`evidence/verification-receipt-summary.txt`。 | Pass |
| AC-3.3 非法时间恢复与 #208 清除筛选兼容 | 真实浏览器：两页非法时间 400 后表单仍可编辑，快捷填充并提交 200 恢复；调用日志未提交快捷草稿不显示「清除筛选」，已应用条件时即使存在 24h 草稿「清除筛选」仍显示，点击后请求无任何筛选参数、`page=1`、草稿清空、按钮消失；用量→日志切页保留已应用筛选并可清除。 | **独立实测**：`evidence/browser-focus-receipt.txt`、`evidence/qa-independent-records-{1280,390}-recovered.png`；**同版回执复核**：`evidence/verification-receipt-summary.txt`（`records-clear-filters` 随固定回归通过）。 | Pass |
| AC-3.4 原有行为不变（含 #216 共存） | 相对 `485efbd` 仅 6 个功能/测试文件变化，未改 `scope.ts`、Go 后端、查询/导出地址、权限、`architecture.json`；`#216` 租户文件相对 `485efbd` 无差异。独立实测覆盖手工筛选提交回第 1 页、切页保留筛选；独立复跑 `tenants.mjs`（47×2）验证租户搜索/清除/空结果/视口可用与快捷项共存；同版固定回归 35 文件 243 用例（含 `tenants`、`records-clear-filters`、`usage-summary`、`app-scope` 等）与三视口控制台旅程全绿；`tenants.mjs` 的 47 checks 覆盖筛选不产生 API 请求、成员/邀请表不受影响、清除恢复原顺序、390 无横向滚动。 | **独立实测**：`evidence/browser-focus-receipt.txt`、`evidence/vitest-quick-and-regression.log`（含 `tenants.test.tsx`）；**同版回执复核**：`evidence/verification-receipt-summary.txt`、`evidence/browser-focus-receipt.txt`（架构/代码评审节）。 | Pass |

## 4. 本轮核心验证

| Journey | AC | Actor / 范围 | 起始状态 | 步骤与最终事实 | 结果 |
| --- | --- | --- | --- | --- | --- |
| J-MERGE 合并冲突对账 | 不变项 / #216 共存 | 当前工作区 | `51dfb9d` + 暂存合并 `485efbd` | `git diff 51dfb9d -- web/src/styles/app.css` 仅新增 `.tenant-search` 2 规则；`git diff 485efbd -- web/src/styles/app.css` 仅新增 `.filter-quick`（原共享行拆出 `.tenant-search`，规则内容不变）；`git diff --name-status 485efbd -- . ':(exclude)docs/workflow'` 仅 6 个功能/测试文件；无未合并路径；`git diff --check` exit 0 | Pass |
| J-UI-IND 独立真实浏览器旅程（用量 + 调用日志） | AC-1、AC-2、AC-3 | 平台管理员，全部租户，1280/390 各一次 | 隔离空数据真实 Go 服务，用量分析页 | 填其他草稿（含空白）→ 1h/24h（请求数不增、其他草稿保留）→ 手工改 2020 范围再点 1h → 等 1.1s 重点 1h → 未提交导出无时间 → `not-a-time` 提交 400/错误/可编辑 → 快捷填充重提 200 恢复（请求携带精确 1h 与裁剪后其他条件）→ 手工改 2026-09-01..02 加空格提交 → 导出为新范围 → 点 24h 草稿导出仍为旧范围 → 切调用日志（保留已应用、可清除）→ 清除重置草稿 → 填草稿 1h/24h（不查询/不导出/不出清除按钮）→ 手工改 2026-10-01 范围加空格提交（`page=1`）→ 点 24h 草稿导出仍为已应用值 → `not-a-time` 400 → 点 1h 重提 200 恢复 → 清除筛选清空全部条件与草稿 | Pass（81 checks/视口，1280 与 390 均 exit 0） |
| J-TENANT #216 租户名称搜索回归 | AC-3.4 / 共存 | 平台管理员，租户与成员页，1280/390 | 隔离真实 Go 服务 | 创建两个测试租户、选择当前租户、创建邀请 → 断言搜索区域/清除禁用 → 英文大小写+空白/中文部分匹配、保持顺序、成员/邀请及已选租户不受影响、不产生 API 请求 → 空结果文案与直接清除 → 纯空白/清空恢复完整列表 → 筛选后行操作绑定对应租户 → 视口与无横向滚动 | Pass（47 checks/视口，1280 与 390 均 exit 0） |
| J-COMP 独立组件测试复跑 | AC-1～AC-3 / #208 / #216 | 隔离 Vitest/jsdom | 当前候选源码 | `filter-time-quick`（10）、`tenants`、`records-clear-filters`、`usage-summary` | Pass（4 文件 / 32 用例，exit 0） |
| J-REG 同版固定回归复核 | 全部 AC + 不变项 | 隔离副本，执行 21 | 与当前候选同一源码快照（`9f7a20f7…`） | `make verify-change`（base `485efbd`）5 组全部 exit 0：core、node-frontend、node-react-components 35/243、三视口 console-real-go-ui（含 recent-range）、focus records 35×2 + usage 12×2 | Pass（同版回执） |
| J-ARCH 架构与代码评审 | 不变项 | 执行 22 回执 + 本地独立检查 | 增量评审（base `485efbd`） | 回执：model_called true、no_findings、baseline/regressions/advisories/unresolved 均 0、archcheck exit 0、source_unchanged true；本地 `make architecture-check` → `conformant`（snapshot `eca5d410…`） | Pass |

说明：J-UI-IND 与 J-TENANT 的全部用户步骤在真实浏览器完成，无脚本/API 代填；仅登录使用隔离库管理员凭据。隔离服务与临时库随进程退出清理。

## 5. 反例检查（关键断言能否漏掉错误结果）

- **「按钮存在」不等于能正确使用**：独立旅程直接读取输入框值、真实 GET 查询参数、导出 URL 参数与页面结果区/错误区文本；只显示按钮未填值或误发查询都会失败。
- **本地时间误写成 UTC**：正则强制 `Z` 截秒格式，并断言终点距 `Date.now()` < 120s（本机 UTC+8，误用本地时间会偏差数小时）；受控时钟再断言跨午夜/年末/闰年精确字符串。
- **分别两次取时导致差值漂移**：实现仅取一次 `new Date()` 并整毫秒相减；组件测试断言秒级截断后差值仍精确 3600/86400。
- **只测草稿不测已应用范围**：同时断言未提交导出无时间、提交后导出新范围、提交后再填 24h 草稿导出仍为旧已应用范围；结果区「起始/截止」与已应用值一致。
- **非法时间仅检查提示文案**：提交 400 后继续点击快捷项并真实提交，要求 200、错误消失、恢复后的请求携带精确 1h 与其他已填条件。
- **#208 清除只检查按钮可见性**：分别断言未提交草稿无按钮、已应用后按钮存在且草稿不干扰、点击清除后的真实请求无筛选参数、`page=1`、表单草稿清空、按钮消失。
- **合并冲突解决丢规则**：若冲突解决丢失 `.tenant-search` 或破坏共享 `#speech-form` 行，完整三视口控制台旅程（含语音各页、主题对比度、全站页面横向滚动检查）会失败；若丢失 `.filter-quick`，快捷区在 390 窄屏的布局检查与 1280 页面旅程仍要求按钮位于视口内。本轮 `tenants.mjs` 单独覆盖租户搜索的筛选顺序、空结果与 390 无溢出。
- **固定回执选测缺口**：`tenants.mjs` 相对新基线 `485efbd` 未改动，固定回执 `browser-focus-matched` 未包含它；本轮不把「固定回执通过」当作租户页已验，而是独立补跑 `tenants.mjs` 1280/390（47×2）并留证。
- **窄屏只看截图**：除 `scrollWidth <= innerWidth` 与视口边界外，用 `elementFromPoint` 确认按钮中心实际命中按钮，未被侧栏/容器遮挡。

## 6. 研发截图与视觉核对

逐张打开核对 `development/evidence/` 全部 16 张截图（`before-{usage,records}-{1280,390}-{initial,after-click}.png`、`after-{usage,records}-{1280,390}-{initial,after-click}.png`）：

- 基线（before，原基线 `f05c1d8`，`scope=before` 生成）：用量「全部租户」、日志租户 `Focus Records 1280/390`、浅色跟随系统、其他草稿已填（`keep-draft-model` / `draft-keep` + `success`）；两页 1280/390 均仅有「筛选」按钮，无快捷项；`initial` 与 `after-click` 一致（基线无按钮可点）。
- 候选（after，整合后工作区构建 `0594579b7414`，执行 20 的 `focus` 重放刷新）：相同页面/视口/主题/场景下显示「最近 1 小时」「最近 24 小时」；`initial` 为点击前（其他草稿已填、时间为空），`after-click` 为点击「最近 1 小时」后（UTC 秒级时间已填：用量 `15:41:46Z`/`16:41:46Z`，日志 `15:41:43Z`/`16:41:43Z`，起止相差整小时，其他草稿保留，结果区仍为未应用状态、无清除按钮）。
- 390px 候选表单正常换行，操作按钮位于视口内，无横向溢出；1280px 同卡片内对齐正常。
- 本轮 QA 独立截图（`evidence/qa-independent-*.png`）与研发截图页面结构、字段、格式、状态一致，时间戳为各自实际操作时刻；未发现缺图、错页、错视口、错构建或与操作不符。

## 7. 缺陷与非阻塞观察

- **P0/P1/P2/P3 产品缺陷：0 项**。未发现需交回研发处理的问题。
- **非阻塞观察（沿用执行 8）**：`tests/browser/console.mjs` 的 `console-real-go-ui` coverage 摘要字符串未追加 `recent-range` 字样；但 `recent-range-${width}` stage 位于连续执行路径中，三视口 `browser-console-quick` exit 0 证明其实际执行通过（若失败会中断旅程）。仅影响日志摘要可读性，不阻塞。
- **合并样式行折分观察（非缺陷）**：解决冲突时将主干共享行中的 `.tenant-search` 拆到独立行，规则内容逐字保留；完整控制台旅程与租户 focus 旅程验证样式行为一致。

## 8. 未执行与环境限制

- **真实供应商调用**：`real-*` post 组因 `private_config_absent` 为 `not_run`；需求明确本期为控制台本地状态操作、不要求真实供应商调用，不影响 AC。
- **跨年/月末/闰年瞬时**：真实浏览器使用当前系统时钟（16:47 UTC，未跨午夜），跨日/月末/闰年精确性由受控时钟组件测试（本轮独立复跑 `filter-time-quick`）与单份 UTC 计算实现覆盖；真实浏览器验证同实现的 UTC 格式、精确差值与实际请求/页面结果。
- **租户切换/登出重置**：本轮未重建浏览器步骤，依据未修改的 `scope.ts` 与同版固定回归 `app-scope` 等 35 文件 243 用例及完整控制台旅程回执复核；切页保留筛选已由独立浏览器实测。
- **本地沙箱限制**：直接 Bash 启动 Go 监听被沙箱拒绝，属环境限制而非产品失败；全部真实浏览器验证由项目浏览器工具在 host-only 环境完成。

## 9. 阶段边界、环境恢复与质量趋势

- **阶段边界**：本期仅验收 #213 快捷时间范围及与 #216 主干整合的共存回归；未引入自动刷新、新后端参数/接口、CSV 契约或持久化上次选择（均不在本期）。
- **环境恢复**：全部浏览器/组件验证使用隔离临时目录、临时数据库与自动退出进程；QA 独立旅程已归档为 `qa-independent-focus-journey.mjs.txt` 并从候选测试树移除；候选产品/测试文件未被 QA 修改（`git diff 485efbd` 仍仅 6 个功能/测试文件，`git diff --check` exit 0）；共享环境未遗留测试数据或后台进程。
- **自动化沉淀**：研发已沉淀 `filter-time-quick.test.tsx`、`focus/usage.mjs`、`focus/records.mjs` 扩展、三视口 `console.mjs` recent-range stage；租户搜索由 #216 维护 `tenants.test.tsx` 与 `focus/tenants.mjs`；QA 独立旅程源码可恢复复跑。
- **质量趋势**：本 Issue 首轮机内复验（整合后）全部通过，无新增缺陷或回归；固定门禁与独立实测一致，剩余风险低。

## 10. Go / No-Go

**Go（验收通过）**：AC-1～AC-3 全部验证通过，主干 `485efbd` 整合后行为与 #216 共存无回归；同版固定回归 `make verify-change` 五组全部 exit 0，代码/架构评审无发现/无回归，独立架构检查 `conformant`。无 P0/P1/P2/P3 产品缺陷。可交回 `qa_check` 核对验收证据。

## 11. 证据索引（均位于 `docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-23/`）

- `report.md`（本报告）
- `evidence/vitest-quick-and-regression.log`：独立复跑 `filter-time-quick` + `tenants` + `records-clear-filters` + `usage-summary`（4 文件 / 32 用例通过，exit 0）
- `evidence/browser-focus-receipt.txt`：项目浏览器工具 `scope=focus` 独立实测回执（构建 `0594579b7414`，exit 0；`qa213.mjs` 81 checks×2、`tenants.mjs` 47 checks×2）＋合并对账与架构/代码评审事实
- `evidence/qa-independent-focus-journey.mjs.txt`：独立真实 Go 浏览器旅程源码（复跑时恢复到 `tests/browser/focus/qa213.mjs`，再执行浏览器工具 `scope=focus`）
- `evidence/qa-independent-usage-{1280,390}-after-click.png`、`evidence/qa-independent-records-{1280,390}-after-click.png`、`evidence/qa-independent-records-{1280,390}-recovered.png`：独立实测截图（已打开核对）
- `evidence/verification-receipt-summary.txt`：同版固定回归回执 `test-results/verification/20261214T164235Z-3979595324` 摘要（`make verify-change`，base `485efbd`，exit 0，5 组通过，35 文件 243 组件用例）
