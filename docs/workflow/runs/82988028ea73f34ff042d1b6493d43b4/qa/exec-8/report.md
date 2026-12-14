# 独立验收报告：调用日志一键清除已应用筛选（Issue #208）

- Run：`82988028ea73f34ff042d1b6493d43b4`；节点 `qa`；执行 8；冻结工作流版本 36
- 需求基线：`docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/requirements.md`（AC-1～AC-3）
- 设计基线：`docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/design.md`
- 研发交接：`docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/development/implementation.md`（执行 5）
- 验收结论：**通过（验收通过，无阻塞缺陷，进入人工确认）**。AC-1～AC-3 全部满足；无 P0/P1/P2 级发现。

## 1. 版本与环境锁定

| 项 | 值 |
| --- | --- |
| 基线 / HEAD | `6613e6c182024f7de21390bc8ae6798680fc4384`（main） |
| 候选 | 工作区改动（未提交）：`M web/src/features/records.tsx`、`M web/src/shared/ui.tsx`、`M web/tests/usage-summary.test.tsx`、`M tests/browser/console.mjs`；新增 `web/tests/records-clear-filters.test.tsx`、`tests/browser/focus/records.mjs`、本任务文档目录 |
| 候选源码 SHA-256 | records.tsx `eb958ace2c1b23d74dff0bec2c59406667acdfea08cd89445c6cd5e840b26106`；ui.tsx `3d8910c207f5c47ed394631a5a57b3f1d378d55ff5f2aec630bf2509de508ac1`；records-clear-filters.test.tsx `f28469f900de6d94aff2bd1910e8985b27b97b056ad4720cd4de79876f580b27`；usage-summary.test.tsx `f93ded46844016f92682f5ac96c7a74dc22f54d5d2f25bc5b1f822ca31df89c0`；console.mjs `df583eeb54b99f50da3ae72c9de03f221d8b5af5446fec2e92872379b859e08a`；focus/records.mjs `a20d8804baced446c3c466a36bf7603346b130b94653f2a1bf295f4c650c6e13` |
| 前端构建清单 | `307e250ebc7b`（QA `scope=focus` 输出，与研发 after 证据所用构建一致） |
| 固定回归回执（复用，执行 6） | `test-results/verification/20261214T160524Z-1358975214`，`make verify-change`，`exit_code=0`，`gate_exit=0`，`source_unchanged=true`，`candidate_unchanged=true`；`source_before/after.working_tree_sha256` 均为 `da4d7d0fdae5ac3b257cfb71a2db1599211f204c00a99e5279b288774c576294`（生成时间 2026-12-14T16:05:24Z～16:11:53Z） |
| 代码审查回执（执行 7） | `exit_code=0`，candidate `30d7e5991159ed6d4d3f1bd02c3486da9a28aeb0`，`changed_paths=2`，`source_unchanged=true`，`advisories=0`，`regressions=0`，`unresolved=0`，`architecture_model_status=no_findings`，`baseline_findings=0`，`tool_exit_codes.archcheck=0` |
| 版本一致性 | QA 未改动源码/测试；QA 全部运行前后 `git status --short` 一致（仅上述 4 个修改 + 3 个未跟踪路径）。固定回归回执源哈希与研发交付一致，且回执内运行前后哈希相同 |
| 浏览器/工具 | 项目浏览器工具（scope=before/focus/1280，独立运行）；vitest 5.1.2；Go 1.27.4；Chromium 147（回执 dependency-probe） |

## 2. 独立验证执行记录（QA 本轮实测）

| # | 入口 | 结果 | 证据 |
| --- | --- | --- | --- |
| I1 | `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/records-clear-filters.test.tsx web/tests/records-request-id.test.tsx web/tests/records-navigation.test.tsx web/tests/records-operation-type.test.tsx web/tests/records-export.test.tsx web/tests/usage-summary.test.tsx` | **exit 0**；6 文件 34 用例全部通过（含新增 7 个清除筛选用例、原有调用日志与用量分析用例） | `evidence/vitest-records-usage.log` |
| I2 | 项目浏览器工具 `scope=focus`（`go run ./tests/browser -focus`，隔离真实 Go 控制台，已登录，1280 与 390） | **exit 0**；1280 与 390 各 `checks=24, shots=1, result=passed`；`BROWSER_PHASE focused ... ok=true` | `evidence/browser-focus-receipt.txt`、`evidence/qa-focus-records-zero-result-1280.png`、`evidence/qa-focus-records-zero-result-390.png` |
| I3 | 项目浏览器工具 `scope=1280`（真实 Go 服务完整 `console.mjs` 旅程，含扩展的 records 清除/导出阶段） | **exit 0**；`BROWSER_CONSOLE width=1280 result=passed`；`console-real-go-ui`、`console-editor-interruption`、`console-faults`、`console-speech-stream`/主题等全部 passed（110.4s） | `evidence/browser-console-1280-receipt.txt`、`evidence/qa-console-records-clear-zero-1280.png`、`evidence/qa-console-records-clear-invalid-time-1280.png` |
| I4 | 项目浏览器工具 `scope=before`（从 HEAD `6613e6c` 独立构建原始前端，运行新聚焦旅程） | **exit 2（预期基线失败）**；`FOCUS_BASE 6613e6c...`；1280 与 390 均在 `tests/browser/focus/records.mjs:54` 失败：`AssertionError: 已应用筛选后出现清除筛选 (false !== true)`；保留基线截图 | `evidence/browser-before-receipt.txt`、`evidence/qa-before-records-clear-1280.png`、`evidence/qa-before-records-clear-390.png` |
| R1 | 复用固定回归回执 `test-results/verification/20261214T160524Z-1358975214`（执行 6，同候选） | `GATE_END exit=0 cancelled=false failed_commands=0`；`core: make format-check / vet / build`、`node-frontend: node --test tests/browser/*.test.mjs`、`node-lint: make lint`、`node-react-components: make console-test`（`tsc --noEmit` + `vitest` 33 文件 226 用例通过）、`browser-console-quick`（1280/1440/390 全部 `passed`）、`browser-focus-matched`（1280/390 各 24 checks 通过）全部 exit 0 | `evidence/verification-receipt-summary.txt`（摘要）；原件 `test-results/verification/20261214T160524Z-1358975214/{state.json,verify.log}` |
| R2 | 代码审查回执（执行 7） | 无架构/回归发现；`source_unchanged=true`；`archcheck=0`；基线发现 0 | 上游交接回执（见本报告第 1 节） |

独立实测与回执复核的区分：I1～I4 为 QA 本轮独立执行；R1/R2 为同版候选回执复核；研发截图仅作视觉对照，不作为行为通过的唯一证据。

## 3. 逐项 AC 验收

图例：断言来源标明 `[独立]`（QA 本轮实测）或 `[回执]`（同候选固定回归/代码审查回执）。结论均为 **通过**。

### AC-1 一次清除全部已应用条件

| AC 原文 | 实际断言与证据 | 反例检查（若承诺未实现，断言是否失败） | 结论 |
| --- | --- | --- | --- |
| **AC-1.1** 在调用日志页应用一个或多个筛选条件（含手动填写的模型、Key ID、终态、Request ID、时间，以及从 Key 历史、日志详情、语音日志链接带入的 `key` / `request_id` 条件）后，页面上存在可点击的「清除筛选」操作。 | `[独立]` `records-clear-filters.test.tsx › clears all applied conditions...` 一次提交 6 个字段（公共模型/Key ID/终态/Request ID/起止时间）后 `findByRole('button',{name:'清除筛选'})` 成功；`clears a programmatic Key history filter` 从 API Keys「历史」进入后按钮存在且 `latestQuery().get('key')===key.id`；`clears a filter set from request detail "在当前范围查看日志"` 按钮存在且查询带 `request_id`。`[独立]` 聚焦旅程 1280/390 在 Request ID 零结果时 `clear.isVisible()` 为真并实际点击成功。`[独立]` console 1280 在应用 Request ID 后 `recordClear.waitFor()`、`boundingBox` 在视口内并点击成功。`[独立]` 基线 scope=before 在同一断言真实失败。`[回执]` console 1440/390 与聚焦 1280/390 同断言通过。语音链接：既有 `web/tests/speech.test.tsx:194-195` 断言「在调用日志核对」执行 `setFilters({request_id})` + `navigate('records')`，与已实测的 Key「历史」跨页写入路径完全相同；`records.tsx:16` 的 `hasFilters` 只读 `c.filters` 任一非空字段。 | 若已应用条件不出现按钮，`findByRole`/`isVisible`/`waitFor` 直接失败（基线实测失败即证）；若按钮不可点，Playwright `click()` 失败。若未提交草稿也触发按钮，`clear.count()===0` 断言失败。 | 通过 |
| **AC-1.2** 点击一次后，所有已填写的筛选输入框清空，列表以空筛选条件重新请求并展示当前租户的无筛选结果；CSV 导出随后请求的地址不再携带任何旧筛选条件。 | `[独立]` 离线用例点击一次后 `allInputs().every(input => input.value === '')`、最新 `workspace/requests` 请求 `page=1` 且 6 个筛选参数均为空、页面显示无筛选 2 行、`导出筛选` 请求参数仅剩 `tenant=tenant-alpha`（`noAppliedFilters===true`）。`[独立]` 聚焦 1280/390 清除后 `requestId.inputValue()===''`、请求 6 个筛选参数均不带值。`[独立]` console 1280 清除零结果后响应 200、6 个参数 `=== null`、旧零结果文案计数为 0、无筛选行 `recordRow` 恢复、导出响应 200 且 6 个参数 `=== null`、`tenant` 保持。`[回执]` console 1440/390 相同阶段通过。 | 若表单状态未随 `c.filters` 重挂载清空，输入框值断言失败；若列表未重读，`recordRow.waitFor()`/无筛选行断言失败；若导出仍带旧条件，console 对每个参数断言 `=== null` 失败（离线 `noAppliedFilters` 只判真值，空串不报错，但真实浏览器阶段补强为 `=== null`）。 | 通过 |
| **AC-1.3** 清除后保持当前租户不变、仍停留在调用日志页，页码回到第 1 页（即使清除前处于第 2 页及以后）；进入调用日志页时没有已应用条件（含未填写或仅提交空白），不显示可点击的清除操作。 | `[独立]` 离线用例在筛选后翻到 `第2页 · 26条`（请求 `page=2`），点击当前挂载的「清除筛选」后最新请求 `page=1`、无筛选、`tenant=tenant-alpha`、显示 `第1页 · 2条`、`#page-title` 为「调用日志」、当前租户选择值不变。`[独立]` 离线 `does not offer clearing without applied conditions` 覆盖初始、仅输入未提交、提交空表单、提交空白（整体/字段）均无按钮。`[独立]` 聚焦 1280/390 进入页面、未提交草稿、仅提交空白均 `clear.count()===0`；清除后停留在调用日志、当前租户不变、请求 `page=1`。`[独立]` console 1280 清除后 `page=1`、`tenant=tenant`、页面标题与租户选择值不变；初始/草稿无按钮。`[回执]` 聚焦与 console 在 1280/1440/390 通过。 | 若清除未重置页码，`page=1` 与 `第1页` 断言失败；若切换租户或跳页，选择值/标题/tenant 参数断言失败；若进入页面即渲染按钮，`count()===0` 失败；若 `trim` 未用于按钮判定，空白提交后 `count()===0` 失败。第 2 页清除由离线组件测试（真实 App + 真实 reducer/重挂载）验证；真实 Go 浏览器旅程验证从第 1 页清除时请求 `page=1`。 | 通过 |

### AC-2 空结果与非法时间报错后可清除恢复

| AC 原文 | 实际断言与证据 | 反例检查 | 结论 |
| --- | --- | --- | --- |
| **AC-2.1** 已应用筛选产生零结果（包括 Request ID 未命中、通用筛选无匹配）时，清除操作仍可见可点击；点击后重新加载无筛选结果，零结果筛选文案被正常无筛选列表替代或按无筛选数据如实呈现。 | `[独立]` 离线用例同时覆盖 Request ID 未命中专用文案「未找到该 Request ID 对应的请求…」与通用零结果文案「当前筛选条件下无匹配请求…」，两种状态下按钮存在并可点击；清除后普通行 `plainID` 出现、对应旧文案 `queryByText(...)===null`、最新请求无筛选 `page=1`，输入框清空。`[独立]` 聚焦 1280/390 在 Request ID 零结果下按钮可见并在视口内，点击后页面转为「当前范围暂无数据」、请求无旧条件、输入框清空、按钮消失。`[独立]` console 1280 在 Request ID 零结果下按钮可点，清除后旧专用文案计数为 0、无筛选行恢复、按钮消失。`[回执]` console 1440/390 同阶段通过。 | 若零结果时按钮被结果区替换或隐藏，`isVisible`/`findByRole` 失败；若旧文案残留，`count()===0`/`queryByText` 失败；若未重新加载，`plainID`/`recordRow` 不会出现。Offline 种子数据与真实服务行数据均验证最终事实。 | 通过 |
| **AC-2.2** 起始或截止时间非法导致查询报错（结果区显示错误并提供重试）时，清除操作不受结果区错误影响，仍可点击。 | `[独立]` 离线用例提交 `from=not-a-time` 后出现「读取失败：时间筛选无效」，按钮存在且 `clear.closest('.error')===null`，点击后以空筛选重读（200）。`[独立]` 聚焦 1280/390 填入 `not-a-time` 后结果显示错误，`clear.isVisible()` 与 `clear.isEnabled()` 均为真并实际点击成功。`[独立]` console 1280 在真实 Go 服务错误态按钮 `isEnabled()` 为真、点击触发 200 响应；QA 验收截图 `qa-console-records-clear-invalid-time-1280.png` 显示表单与「清除筛选」位于错误块之外且未被遮挡。`[回执]` console 1440/390 同阶段通过。截止时间字段：未单独造例，但按钮判定基于 `c.filters` 任一非空字段、不区分字段，提交/清除路径与起始时间完全一致（`records.tsx:10-16,31-35`、`ui.tsx:349-370`），无独立分支风险。 | 若按钮被放进 `AsyncBody` 或错误块内，`closest('.error')` 非空 / `isEnabled` 为假 / 截图位置不符；若错误态隐藏表单，`isVisible` 失败。 | 通过 |
| **AC-2.3** 在报错状态下点击清除后，以空筛选条件重新请求并刷新列表；旧的时间非法错误不再显示，表单字段已清空，导出不再带旧条件。仅提交空白或空表单后，不出现可点击的清除操作。 | `[独立]` 离线用例清除后最新请求 `page=1` 且无筛选、`plainID` 恢复、`queryByText(/读取失败：/)===null`、所有输入为空、`导出筛选` 请求仅剩租户无旧参数；专门用例验证清除后无筛选读取返回 503 时只显示新的「读取失败：」（不含「时间筛选无效」）、无清除按钮、点「重试读取」恢复。空白/空表单无按钮见该文件用例 1 与聚焦 1280/390、console 1280。`[独立]` 聚焦 1280/390 报错清除后错误文本计数 0、起始时间输入为空、请求无筛选/`page=1`/租户不变、按钮消失。`[独立]` console 1280 报错清除后 `.error` 计数 0、起始时间清空、无筛选行恢复、清除后导出 6 个旧参数均为 `null` 且租户保持。`[回执]` console 1440/390 同阶段通过。 | 若旧错误状态未随重挂载重置，`queryByText(/读取失败：/)`/`.error` 计数/错误隐藏等待失败；若字段未清空，输入值断言失败；若导出沿用旧筛选，导出参数断言失败；若清除后无筛选 503 仍显示旧时间错误，新错误专用用例失败。 | 通过 |

### AC-3 桌面与窄屏可用并保持相邻行为

| AC 原文 | 实际断言与证据 | 反例检查 | 结论 |
| --- | --- | --- | --- |
| **AC-3.1** 在项目既有桌面（1280px）与窄屏（390px）视口下，存在已应用条件时均能定位并点击「清除筛选」完成 AC-1/AC-2 的结果；控件可见、不被遮挡、不要求横向滚动才能操作，且不新增页面横向滚动。 | `[独立]` 聚焦 1280/390 各 24 项断言通过：`clear.isVisible()`、`boundingBox` 的 `x>=0 && x+width<=width`、`document.documentElement.scrollWidth <= innerWidth`，并在零结果与非法时间两种状态下实际点击完成清除。`[独立]` console 1280 同样断言按钮 `boundingBox` 在视口内、页面无横向溢出，并完成零结果/非法时间清除与导出。`[回执]` 固定回归 console 1280/1440/390 与聚焦 1280/390 全部通过。QA 用原生图片查看核验 1280/390 独立截图与研发截图：按钮紧邻「筛选」、自然换行、无裁切。 | 若按钮在视口外、被横向裁切或页面溢出，`boundingBox`/`scrollWidth` 断言失败；若被遮挡或不可点，Playwright `click()` 与 `isEnabled()` 失败；若窄屏下无法操作，390 聚焦/console 断言失败。 | 通过 |
| **AC-3.2** 原有手动筛选行为不变：提交筛选后页码回到第 1 页、去除首尾空白、空白值视为未填写、筛选结果与零结果文案规则一致；筛选状态下的分页与导出仍携带当前条件。 | `[独立]` 本轮定向 vitest 运行 `records-request-id.test.tsx`（首尾空白裁剪、纯空白视为未填写、Request ID/通用/无筛选三种空态文案、新筛选回第 1 页、导出保留筛选、非法时间可修正恢复、带筛选重试）与 `records-navigation.test.tsx`（Key 历史保留条件到第 2 页、筛选导出单一管理 API 前缀）、`records-export.test.tsx` 全部通过。`[独立]` console 1280 完整 records 阶段（含原有 Request ID 裁剪/精确查询、操作类型、详情、非法时间手动修正、空结果与导出）通过。`[回执]` 固定回归 `make console-test` 全量 33 文件 226 用例通过，console 1440/390 通过。 | 实现未改 `FilterForm` 提交逻辑与查询/导出构造；若回归，上述既有用例会失败（本轮均通过）。 | 通过 |
| **AC-3.3** 日志详情（「详情 / 核对」与「管理审计」）、租户切换与登出重置筛选、路由切换保留筛选等既有行为不变；未应用筛选时（含表单中仅输入未提交）不会出现可点击的清除操作。 | `[独立]` `records-operation-type.test.tsx`（聊天/语音详情内容与 Token 请求判定）、`records-navigation.test.tsx`（路由到调用日志保留 Key 条件并显示服务端第 2 页）、`records-export.test.tsx` 通过；新增离线用例覆盖详情抽屉「在当前范围查看日志」设置 `request_id` 后可清除；未提交/空白/初始无按钮见 AC-1.3 证据。`[回执]` 固定回归全量组件测试通过，console 1280/1440/390 的调用日志详情、管理审计与既有交互阶段通过（console 1280 QA 独立复跑）。租户切换/登出重置与路由保留逻辑位于 `web/src/app/scope.ts`，本轮未修改，固定回归全量通过。 | 未改 `scope.ts`、详情/导出实现；若共享 `FilterForm` 插槽影响其他页面，`usage-summary` 与全量 vitest 会失败（均通过）。未应用筛选时若按钮仍可渲染，初始/草稿/空白断言失败。 | 通过 |
| **AC-3.4** 用量分析页的筛选表单、查询与展示行为保持原样；本项不要求在用量分析页增加清除筛选，共用筛选表单的实现调整不得改变用量页既有交互与查询结果。 | `[独立]` `usage-summary.test.tsx` 全部 8 个用例通过（筛选查询、分页/搜索、无请求与零值区分、非法时间报错保留输入并可重试恢复、稳定身份行/历史/未知组、租户切换丢弃旧总计）；新增两处断言在非法时间错误态与已应用筛选态 `queryByRole('button',{name:'清除筛选'})===null`。代码复核：`web/src/features/usage.tsx:150` 仍为 `<FilterForm />` 不传 children，`FilterForm` 仅在提交按钮后追加 `{children}`（`web/src/shared/ui.tsx:335,371`），无子节点时 DOM 与基线一致。`[回执]` 固定回归全量 vitest 33/226 通过，console 1280/1440/390 用量分析阶段通过。 | 若用量页出现清除按钮，`queryByRole(...)` 为 null 断言失败；若 DOM/交互被改变，用量既有 8 个用例或全量回归失败。 | 通过 |

## 4. 界面与视觉证据核对

- 研发交付图逐张用原生 Read 打开检查：
  - `development/evidence/before-records-clear-1280.png` / `before-records-clear-390.png`：候选前基线场景，租户 `Focus Records 1280/390`、Request ID `missing-request-id` 零结果、显示专用零结果文案，筛选栏只有「筛选」，无「清除筛选」；与 QA 独立 `scope=before` 产出图（本目录 `evidence/qa-before-records-clear-{1280,390}.png`）场景、布局一致。
  - `development/evidence/after-records-clear-1280.png` / `after-records-clear-390.png`：同场景同租户同文案，「筛选」后出现「清除筛选」，1280 同行/390 紧邻同行无溢出；与 QA 独立 `scope=focus` 产出图（`evidence/qa-focus-records-zero-result-{1280,390}.png`）一致，构建清单 `307e250ebc7b` 匹配。
  - `development/evidence/after-records-zero-result-1280.png`：真实 Go 服务租户 `Team 1280`、零结果文案与「清除筛选」可见（研发截图请求 ID `XeAGY9bw`）；与 QA 独立 console 运行产出图 `evidence/qa-console-records-clear-zero-1280.png` 场景、布局、文案一致（当次运行的随机请求 ID 为 `cpapfRFl`）。
  - `development/evidence/after-records-invalid-time-390.png`：租户 `Team 390`、起始时间 `not-a-time`、结果区红色「读取失败：时间筛选无效…」+「重试读取」，「清除筛选」位于错误块之外的筛选栏内；布局与 AC-2.2 一致。
- 结论：前后截图与基线、候选、场景相符，无缺失或与实际操作矛盾。

## 5. 架构与范围核对

- 改动文件仅前端调用日志页、共享筛选表单插槽、对应组件测试与浏览器旅程；未改后端、导出契约、样式、持久化、`architecture.json`。
- 代码审查回执（执行 7）：基线架构发现 0、本轮架构模型状态 `no_findings`、`archcheck` 退出 0、`regressions=0`、`unresolved=0`、`source_unchanged=true`，无架构差异需处置；不存在“送审输入相同但主干盘点失败”的情形。
- 固定回归选测：`node-lint`、`node-react-components`（tsc + 全量 vitest）、三视口 `browser-console-quick`、`browser-focus-matched` 及核心 format/vet/build/node-frontend 均实际执行且 exit 0。

## 6. 未验/边界与残余风险

以下为证据边界，均不构成 AC 失败或阻塞：

1. 页码回 1 的“清除前位于第 2 页”由离线组件用例（真实 App、真实 `scopeReducer`/`pageKey` 重挂载、桩 HTTP）验证；真实 Go 浏览器旅程在筛选后（第 1 页）清除并断言请求 `page=1`，未在真实浏览器中构造 26 条筛选结果翻页后清除。两者共用 `filtersSet` 置 `pageNumber:1` 的同一代码路径。
2. 非法时间用例只输入 `起始UTC时间=not-a-time`；`截止UTC时间` 非法共享同一 `from/to` 查询参数与错误码路径，`hasFilters` 不区分字段，未单独造例。
3. 语音「在调用日志核对」入口未在浏览器中单独点击；既有 `web/tests/speech.test.tsx:194-195` 证明其写入 `{request_id}` 并导航到 `records`，与已实测的 Key「历史」跨页路径一致。
4. 真实供应商调用（私有组 `real-*-private`）按固定回归回执 `private_config_absent` 未运行，本项不要求真实供应商调用。
5. QA 未独立重跑 `scope=1440` / `scope=390` 的完整 console 旅程；同候选固定回归回执执行 6 已覆盖三视口 `browser-console-quick` 与聚焦 1280/390，QA 另独立运行了聚焦 1280/390、console 1280 与基线 before。

## 7. 本轮证据清单（均为实际产物）

- `docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/report.md`（本报告）
- `docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/vitest-records-usage.log`
- `docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/browser-focus-receipt.txt`
- `docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/browser-console-1280-receipt.txt`
- `docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/browser-before-receipt.txt`
- `docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/verification-receipt-summary.txt`
- `docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/qa-focus-records-zero-result-1280.png`
- `docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/qa-focus-records-zero-result-390.png`
- `docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/qa-console-records-clear-zero-1280.png`
- `docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/qa-console-records-clear-invalid-time-1280.png`
- `docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/qa-before-records-clear-1280.png`
- `docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/qa-before-records-clear-390.png`

复用的同候选回执原件（不在本节点文档目录内，按原执行号引用）：`test-results/verification/20261214T160524Z-1358975214/state.json`、`verify.log`。
