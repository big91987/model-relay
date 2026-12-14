# 独立验收报告：按租户名称快速找到可管理的租户（Issue #212）

- Run：`b4f52948efbeb4ffced6693ed0aa7b0e`；节点 `qa`；执行 8；冻结工作流版本 37
- 需求基线：`docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/requirements.md`（AC-1～AC-3）
- 设计基线：`docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/design.md`
- 研发交接：`docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/development/implementation.md`（执行 5）
- 验收结论：**通过（验收通过，无阻塞缺陷，进入人工确认）**。AC-1～AC-3 全部满足；无 P0/P1/P2/P3 级产品缺陷。

## 1. 版本与环境锁定

| 项 | 值 |
| --- | --- |
| 基线 / HEAD | `f05c1d8d21a7384096c6d3630f41141a72e6300e`（main） |
| 候选 | 工作区改动（未提交）：`M web/src/features/tenants.tsx`、`M web/src/styles/app.css`；新增 `web/tests/tenants.test.tsx`、`tests/browser/focus/tenants.mjs`、本任务文档目录 |
| 候选源码 SHA-256 | tenants.tsx `71c1667e32f536b160a166a4c3aa112712c516cd60900a0cd4ebdaec9cfa6f47`；app.css `f6968aab338a66ea445ee19cf61b914bf6da56c0fb0fac37e07728cffb5c4a8a`；tenants.test.tsx `adcfacf0eb045e8492e30e8f0d1dfef5700f0a30560b14b30ed7749589b9ba2c`；focus/tenants.mjs `bbc180bdcc6367d212e50663bef79c100710854dc434738a0b2fadc3c25fde51`（`evidence/candidate-sha256.txt`） |
| 前端构建清单 | `86e4bb5ddd1b`（QA `scope=focus` 输出 `console build up to date`） |
| 固定回归回执（复用，执行 6） | `test-results/verification/20261214T162646Z-2974253065`，`make verify-change`，`exit_code=0`，`gate_exit=0`，`source_unchanged=true`，`candidate_unchanged=true`；`source_before/after.working_tree_sha256` 均为 `792f9eed0ba06f3e12192daacdf7606ea532e8c7986fa9d28574651badb61db1`（2026-12-14T16:26:46Z～16:29:47Z） |
| 代码审查回执（执行 7） | `exit_code=0`，`review_mode=incremental`，candidate `c85115d7c33c49675bc9ad715e9ff67a3eaae041`，`source_unchanged=true`，`advisories=0`，`regressions=0`，`unresolved=0`，`architecture_model_status=no_findings`，`baseline_findings=0`，`tool_exit_codes.archcheck=0` |
| 版本一致性 | 候选 4 个源码/测试文件 mtime（00:25:15～00:26:06）早于固定回归开始（00:26:46）；QA 仅运行验证入口、未改动产品源码或测试文件，运行前后 `git status --short` 一致（另新增本报告所在 `qa/exec-8/` 目录） |
| 浏览器/工具 | 项目浏览器工具（scope=focus，独立运行）；vitest 5.1.2；Go 1.27.4；Chromium 147（回执 dependency-probe） |

## 2. 独立验证执行记录（QA 本轮实测）

| # | 入口 | 结果 | 证据 |
| --- | --- | --- | --- |
| I1 | 项目浏览器工具 `scope=focus`（`make browser-focus` → `go run ./tests/browser -focus`，隔离真实 Go 控制台，1280 与 390） | **exit 0**；1280 与 390 各 `checks=47, shots=3, result=passed`；`BROWSER_PHASE focused ... ok=true` | `evidence/browser-focus-receipt.txt`、`evidence/qa-focus-tenants-{initial,filtered,empty}-{1280,390}.png` |
| I2 | `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/tenants.test.tsx web/tests/table.test.tsx` | **exit 0**；2 文件 10 用例通过（新增 7 个租户搜索用例 + 共享 DataTable 回归 3 用例） | `evidence/vitest-tenants-table.log` |
| R1 | 复用固定回归回执 `test-results/verification/20261214T162646Z-2974253065`（执行 6，同候选） | `GATE_END exit=0 cancelled=false failed_commands=0`；`core: make format-check / vet / build`、`node-lint: make lint`、`node-react-components: make console-test`（`tsc --noEmit` + vitest 34 文件 233 用例通过，含 `tests/tenants.test.tsx (7 tests)`）、`browser-console-one-width`（`go run ./tests/browser -quick -console-width=390`，`BROWSER_CONSOLE width=390 result=passed`）、`browser-focus-matched`（`go run ./tests/browser -focus tests/browser/focus/tenants.mjs`，1280/390 各 47 checks passed）全部 exit 0；选测 `outside_rules=[]` | `evidence/verification-receipt-summary.txt`；原件 `test-results/verification/20261214T162646Z-2974253065/{state.json,verify.log}` |
| R2 | 代码审查回执（执行 7） | 无架构/回归发现；`source_unchanged=true`；`archcheck=0`；基线发现 0 | 上游交接回执（见本报告第 1 节） |

独立实测与回执复核的区分：I1～I2 为 QA 本轮独立执行；R1/R2 为同版候选回执复核；研发截图与 QA 独立截图逐张核对，仅作视觉对照，不作为行为通过的唯一证据。

## 3. 逐项 AC 验收

图例：断言来源标明 `[独立]`（QA 本轮实测）或 `[回执]`（同候选固定回归/代码审查回执）。结论均为 **通过**。

### AC-1 按名称部分匹配缩小结果

| AC 原文 | 实际断言与证据 | 反例检查（若承诺未实现，断言是否失败） | 结论 |
| --- | --- | --- | --- |
| **AC-1.1** 在「租户与成员」页租户列表旁提供按名称搜索的可见输入控件；输入某个租户名称的全部或一部分即可缩小租户列表，命中该租户并排除名称不含关键词的其他租户（以至少两个不同名称的隔离测试租户验证）。 | `[独立]` 聚焦旅程在真实 Go 服务创建两个隔离租户 `StarLight 客户 <width>`、`星河物流 <width>`，断言 `page.getByRole('search').count()===1`、`searchInput().count()===1`、输入框可见可用；输入 `  STARLIGHT  ` 后列表恰为 `[StarLight 客户 <width>]` 且 `!includes(secondName)`；输入 `星河` 后恰为 `[星河物流 <width>]` 且排除另一租户。`[独立]` 组件用例 `tenantNames()` 初始 4 行（Alpha Studio/Beta 客户/星河科技/alpha Labs），输入 `ALPHA`、`客户`、`星`、`studio` 分别得到预期子集。`[回执]` 固定回归 `console-test` 含该校验、聚焦 1280/390 各 47 checks 通过。 | 若控件不可见/缺失，`getByRole('search')`、`count()===1`、`fill` 失败；若未筛选，实际仍为两行而期望由 `initialNames.filter(...)` 求得的单行，`JSON.stringify` 断言失败；若两租户都命中，排除断言失败。 | 通过 |
| **AC-1.2** 匹配忽略关键词首尾空白（如「 客户A 」等价于「客户A」），英文名称大小写不敏感（如输入小写命中混合大小写名称），中文关键词正常命中。 | `[独立]` 聚焦旅程 `fill('  STARLIGHT  ')` 命中混合大小写 `StarLight 客户`（同时验证 trim 与大小写），`fill('星河')` 命中中文名称。`[独立]` 组件用例 `  ALPHA  ` 命中 `Alpha Studio`/`alpha Labs`，`客户`、`星`、`studio` 命中对应租户。`[回执]` 聚焦与 console-test 同断言通过。 | 若未 trim，`'  starlight  '` 不匹配 `starlight 客户…`，结果为空而断言失败；若区分大小写，`STARLIGHT` 不匹配 `StarLight` 而失败；若中文匹配失效，`星河` 结果为空而失败。 | 通过 |
| **AC-1.3** 命中结果只包含名称匹配的租户，保持原始相对顺序；命中行的「选择」「应用Key」及其他原有操作仍可正常使用且作用于对应租户。 | `[独立]` 组件用例 `matches only tenant names, not other row fields or ids`：关键词 `owner-mark`（负责人列可见）与 `tenant-beta`（行 id）均显示搜索空结果，不按其他列/id 命中；`matches part...` 断言 `  ALPHA  ` 结果为 `['Alpha Studio','alpha Labs']`（保持服务端返回顺序）；`keeps row actions tied to the filtered tenant` 筛选 `labs` 后点击唯一行「选择」，当前租户变为 `tenant-delta`、hash 含 `tenant=tenant-delta`、页面仍为「租户与成员」。`[独立]` 聚焦旅程筛选 `星河` 后点击该行「选择」，`#tenant` 变为 `secondID`，当前租户值等于 `secondID`。`[回执]` 同旅程 1280/390 通过。代码复核：`rows` 仍为服务端原数组经 `filter` 的子序列（保持相对顺序）；行操作 handlers 与 `Actions` 渲染未改，接收过滤后的原始 row 对象，`应用Key`/`预算详情`/`模型授权`/`暂停 / 恢复` 均以 `row.id` 为目标，与「选择」共享同一 row。 | 若按整行 JSON 匹配，`owner-mark`/`tenant-beta` 会命中行而非空结果，断言失败；若排序改变，顺序数组断言失败；若操作绑定错行，点击筛选后唯一行「选择」不会切换到对应租户 id，断言失败；`应用Key` 等沿用同一 row 与未改动的 handler 构造，无独立分支。 | 通过 |
| **AC-1 补充：无可见租户时** | `[独立]` 组件用例 `keeps the default empty table when no tenant is visible`：租户数组为空时显示默认「当前范围暂无数据」，不显示搜索框与搜索专用空结果（符合设计：工具栏仅在 `tenants.length > 0` 时渲染）。 | 若搜索空结果覆盖服务端空表，`当前范围暂无数据`/文案为 null 断言失败；若控件误显示，`queryByLabelText` 非 null 失败。 | 通过 |

### AC-2 空结果、清除与恢复完整列表

| AC 原文 | 实际断言与证据 | 反例检查 | 结论 |
| --- | --- | --- | --- |
| **AC-2.1** 输入无法匹配任何可见租户名称的关键词时，租户列表区域显示清晰的空结果提示（不与「没有可见租户」混淆），并提供可直接点击的清除关键词操作。 | `[独立]` 聚焦旅程输入 `no-such-tenant-name` 后等待并断言精确文案「没有名称匹配的租户，可修改关键词或清除搜索」出现、租户表数量为 0（无残留行）、「清除搜索」可见且 `isEnabled()`、位于视口内；随后实际点击清除成功。`[独立]` 组件用例断言同一专属文案、`tenantNames()=[]`、清除按钮 `toBeEnabled()` 并点击。文案与服务端无可见租户的「当前范围暂无数据」不同且后者在无可见租户时仍单独成立（见 AC-1 补充）。`[回执]` 固定回归聚焦 1280/390 同流程通过。 | 若沿用默认空表文案，精确文案断言失败；若无清除按钮或禁用，`isVisible/isEnabled` 与点击失败；若过滤后残留行，表计数断言失败。 | 通过 |
| **AC-2.2** 点击清除后关键词被清空，租户列表恢复完整可见租户集合与原始顺序；清空输入框或把关键词改为纯空白同样恢复完整列表。 | `[独立]` 聚焦旅程点击「清除搜索」后断言输入值 `''`、行名数组严格等于筛选前 `initialNames`（含原始顺序）、空结果文案计数 0；随后 `fill('   ')` 与 `fill('')` 均恢复 `initialNames` 且无空结果文案。`[独立]` 组件用例同样断言清除后 `searchInput().value===''`、4 行原始顺序恢复，纯空白与清空输入均恢复 4 行且空结果提示消失。`[回执]` 固定回归聚焦 1280/390 与 console-test 同断言通过。 | 若清除按钮无效，输入值与行数组断言失败；若顺序变化，严格数组相等失败；若纯空白被当作关键词，列表为空且空结果文案出现，断言失败。 | 通过 |
| **AC-2.3** 关键词为空或仅空白时不出现搜索空结果，列表显示全部当前账号可见租户。 | `[独立]` 组件与聚焦旅程均断言 `fill('   ')`、`fill('')` 后行名等于完整可见列表且搜索空结果文案计数 0；初始状态完整列表见 AC-1 断言。`[回执]` 同候选固定回归通过。 | 若 `trim` 未生效，纯空白产生空结果并使列表断言与「文案计数 0」失败；若全量列表缺失，完整行数组断言失败。 | 通过 |

### AC-3 不影响选择、成员表与权限，且桌面与窄屏均可用

| AC 原文 | 实际断言与证据 | 反例检查 | 结论 |
| --- | --- | --- | --- |
| **AC-3.1** 在已有已选租户的前提下输入、修改、无匹配和清除关键词：顶部当前租户选择值、成员表内容（成员行与角色）以及邀请记录均保持不变；筛选过程中不触发切换租户。 | `[独立]` 组件用例在已选 `tenant-alpha`、成员表两行（`owner@example.test` 租户管理员 / `dev@example.test` 开发者）与一条邀请存在时，依次筛选 `星河`、无匹配 `missing`、清除，断言 `memberRows()`（含账号、角色、操作）与 `invitationRows()` 前后完全一致、`getByLabelText('当前租户').value==='tenant-alpha'`、页面标题仍为「租户与成员」、筛选期间 `adminCalls()` 无新增请求。`[独立]` 聚焦旅程在真实 Go 服务选中 `StarLight 客户 <width>` 并创建测试邀请后，记录成员区域文本、邀请记录区域文本与 `/admin/api/` 请求列表；在 `星河` 筛选、无匹配空结果、清除后分别断言当前租户值仍为 `firstID`、成员区域文本不变、邀请区域文本不变、无任何新增 API 请求；无匹配时成员标题与「邀请成员」按钮仍可见。`[回执]` 固定回归聚焦 1280/390 各 47 checks 通过。 | 若筛调用 `selectTenant` 或重新请求，`#tenant`/当前租户值或 API 请求列表断言失败；若成员/邀请表被重置或重新渲染为其他租户，区域文本/行数组断言失败。真实 Go 场景中成员表为空（管理员非该新租户成员），成员行与角色不变由组件真实 App 用例覆盖；邀请记录非空行由真实 Go 旅程覆盖。 | 通过 |
| **AC-3.2** 不同角色/可见范围的账号搜索时，可命中范围仍限定在该账号原本可见的租户集合内；搜索不改变权限、不暴露未授权租户，也不改变后端可见性规则。 | `[独立]` 组件用例 `does not widen a role-scoped visible tenant list or grant actions`：非平台管理员（developer）会话，服务端仅返回 `Scoped One`/`Scoped Two`；搜索 `two` 只命中 `Scoped Two`，搜索 `Alpha`（存在但不可见）显示搜索空结果、不出现未授权租户；筛选前后无「创建租户」「暂停 / 恢复」「当前租户成员」且 `adminCalls()` 无新增。代码复核：`filterTenantsByName` 仅对 `c.collection('tenants')` 已返回的 `tenants` 做本地过滤，不新增请求、不改变权限判定；`git diff` 未改任何 Go/后端/权限代码。`[回执]` 固定回归 `core: vet/build`、console-test 全量通过，未改后端契约。 | 若搜索发起服务端查询或扩展可见集合，`adminCalls()` 新增请求/出现未授权租户使断言失败；若为非平台角色渲染受限操作，`queryByRole` 为 null 断言失败。 | 通过 |
| **AC-3.3** 桌面（1280px）与窄屏（390px）视口下，输入关键词、看到筛选结果或空结果、点击清除均在无需横向滚动即可操作，新增控件不被遮挡，页面不出现新的横向滚动；窄屏下成员表与租户操作保持可用。 | `[独立]` 聚焦旅程在 1280 与 390 各通过 47 checks：筛选态、空结果态均断言输入框与「清除搜索」的 `boundingBox` 满足 `x>=0 && x+width<=innerWidth`、`document.documentElement.scrollWidth <= innerWidth`，并实际 `.fill()`、点击清除与筛选后行「选择」成功（Playwright 可操作性证明控件未被遮挡、可接收事件）；空结果态断言「邀请成员」可见。`[独立]` QA 独立截图 1280/390 显示新增工具栏在视口内、390 下输入框与清除按钮同行无溢出；成员表空态、邀请记录、行操作区域布局与基线一致。`[回执]` 固定回归 `browser-console-one-width` 390 完整旅程 `result=passed`（含所有页面 `scrollWidth<=innerWidth` 与租户页操作）、聚焦 1280/390 通过。 | 若控件超出视口或被横向裁切，`boundingBox` 断言失败；若页面新增根级溢出，`scrollWidth<=innerWidth` 失败；若被遮挡，`fill`/`click` 超时失败；若窄屏操作失效，390 旅程与共用同一旅程的点击断言失败。 | 通过 |
| **AC-3.4** 相邻行为不变：创建租户、选择/切换租户、跳转应用Key/预算详情/模型授权、暂停/恢复租户、邀请/改角色/移除成员、撤销邀请、成员表与邀请记录表自身的搜索行为，以及其他使用通用表格搜索的页面行为均与当前主干一致。 | `[独立]` 聚焦旅程真实 Go 服务创建两个租户（POST 201）、选择租户、创建邀请（201）、行「选择」切换均成功，且断言邀请记录表仍保留自身「搜索当前列表」；组件用例断言成员表自身通用搜索仍可筛选成员而不改变租户列表。`[独立]` `web/tests/table.test.tsx` 3 用例通过（共享 DataTable 回归）。代码复核：`web/src/shared/ui.tsx` 未改动，`tests/browser/console.mjs`、`console-visual.mjs` 未改动，`git diff --stat` 仅 `tenants.tsx` +37/-4 与 `app.css` 1 行追加。`[回执]` 固定回归 `console-test` 34 文件 233 用例通过，`browser-console-one-width` 390 的 `console-real-go-ui` 覆盖 12 页面及租户/邀请/成员/其他表格搜索阶段通过。 | 若改动共享 DataTable 或其他表格搜索，`table.test.tsx`、既有 233 用例或 console 390 旅程失败；若筛选破坏行操作，筛选后「选择」与创建/邀请断言失败。 | 通过 |

## 4. 界面与视觉证据核对

- 研发交付图逐张用原生 Read 打开检查：
  - `development/evidence/tenants-search-before-{1280,390}.png`：基线 `f05c1d8` 场景，租户页含 `StarLight 客户 1280/390`、`星河物流 1280/390` 两个隔离租户、顶部已选第一个租户、邀请记录一条，仅有通用「搜索当前列表」，无按名称搜索工具栏与清除按钮；与基线代码一致。
  - `development/evidence/tenants-search-after-{1280,390}.png`：同场景候选态，表格上方出现「按名称搜索租户」输入框与「清除搜索」按钮（无关键词时禁用态），两个租户与已选租户、邀请记录不变；390 下两控件在视口内不溢出。
  - `development/evidence/tenants-search-filtered-{1280,390}.png`：输入「星河」后仅显示「星河物流」一行，清除按钮可用，顶部当前租户仍为 `StarLight 客户`，成员/邀请区域不变。
  - `development/evidence/tenants-search-empty-{1280,390}.png`：输入 `no-such-tenant-name` 后租户表区显示「没有名称匹配的租户，可修改关键词或清除搜索」，清除按钮可用，成员/邀请区域保持。
- QA 独立 `scope=focus` 新截图（`evidence/qa-focus-tenants-{initial,filtered,empty}-{1280,390}.png`）与上述研发 after/filtered/empty 场景、布局、文案一致（仅隔离库运行时间戳不同），且与基线 before 图形成同场景前后对照。
- 结论：前后截图与基线、候选、场景相符，无缺失或与实际操作矛盾。

## 5. 架构与范围核对

- 改动文件仅前端租户页、样式行追加、对应离线组件测试与浏览器聚焦旅程；未改 Go 后端、共享 `DataTable`、`tests/browser/console.mjs` 与视觉夹具、`architecture.json`、依赖或持久化。
- 代码审查回执（执行 7）：基线架构发现 0、本轮架构模型状态 `no_findings`、`archcheck` 退出 0、`regressions=0`、`unresolved=0`、`source_unchanged=true`，无架构差异需处置；不存在“送审输入相同但主干盘点失败”的情形。
- 固定回归选测：`core`（format-check/vet/build）、`node-lint`（make lint）、`node-react-components`（tsc + 全量 vitest）、`browser-console-one-width`（390 真实 Go 控制台旅程）、`browser-focus-matched`（聚焦 1280/390）均实际执行且 exit 0，`outside_rules=[]`。

## 6. 未验/边界与残余风险

以下为证据边界，均不构成 AC 失败或阻塞：

1. AC-1.3 中筛选后的行操作在真实 Go 浏览器直接点击验证了「选择」，组件用例同样验证「选择」；「应用Key」「预算详情」「模型授权」「暂停 / 恢复」未逐个在筛选后点击，但共用同一未改动的 row 对象与 handler 构造（本轮 diff 未触及行操作），且筛选前后的 `选择` 与相邻流程在真实服务/固定回归中通过。残余风险极低。
2. AC-3.1 的成员行与角色不变、AC-3.2 的非平台/受限可见范围在真实 Go 环境中未单独建号录制（真实 Go 旅程使用平台管理员隔离租户）；由真实 App 离线组件用例（真实 reducer/上下文、桩 HTTP，断言无新增请求）与未改后端的 diff/静态复核覆盖。后端可见性规则未变。
3. 真实供应商私有组（`real-*-private`）按固定回归回执 `status=not_run, reason=private_config_absent` 未运行；本项不要求真实供应商调用或修改真实账号/租户。
4. QA 未独立重跑 `scope=390` 完整 console 旅程；同候选固定回归回执执行 6 已执行并通过 `browser-console-one-width`（390），QA 独立运行了聚焦旅程 1280/390 与租户/共享表格组件测试。

## 7. 本轮证据清单（均为实际产物）

- `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/qa/exec-8/report.md`（本报告）
- `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/qa/exec-8/evidence/browser-focus-receipt.txt`
- `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/qa/exec-8/evidence/vitest-tenants-table.log`
- `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/qa/exec-8/evidence/verification-receipt-summary.txt`
- `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/qa/exec-8/evidence/candidate-sha256.txt`
- `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/qa/exec-8/evidence/qa-focus-tenants-initial-1280.png`
- `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/qa/exec-8/evidence/qa-focus-tenants-filtered-1280.png`
- `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/qa/exec-8/evidence/qa-focus-tenants-empty-1280.png`
- `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/qa/exec-8/evidence/qa-focus-tenants-initial-390.png`
- `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/qa/exec-8/evidence/qa-focus-tenants-filtered-390.png`
- `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/qa/exec-8/evidence/qa-focus-tenants-empty-390.png`

复用的同候选回执原件（不在本节点文档目录内，按原执行号引用）：`test-results/verification/20261214T162646Z-2974253065/state.json`、`verify.log`、`browser/focus/tenants-{1280-ZKYMyP,390-CMr0df}/`。
