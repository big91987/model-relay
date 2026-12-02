# 请求 ID 精确查询 验收报告（Issue #92）

> 日期：2026-12-02（QA 执行 13）
> 仓库/分支：`model-relay` / `workflow/c366d74881a070217f5a70d8aec6b652`，基线 `0a6874c`（main），候选为工作区改动（无提交）
> 部署制品与环境：Go 生产 handler（in-process 与受控 loopback HTTP）、配置的项目浏览器 run（受控测试上游 `controlled_http_not_supplier`）；宿主固定回归回执
> 验收模式：短轮/增量（单需求 6 条 AC；复用同版固定回归与架构审查，独立补验关键旅程和缺口）
> 结论：**No-Go（回研发处理 AC-2 错误恢复路径）**

## 1. 结论摘要

- 版本已锁定：QA 启动时 `go run ./tests/evidence` 的工作树指纹 `e3269a9c…` 与固定回归回执（执行 11）的 `source_before`/`source_after` 完全一致；架构审查（执行 12）候选与当前跟踪内容一致，`baseline_findings=0`、`regressions=0`、`unresolved=0`、模型审查完成且 `no_findings`。
- AC-1（完整 ID 精确命中并直达详情）、AC-3（列表与详情同权限）、AC-4（多尝试/流式/失败不混记录）、AC-5（时间窗/AND/分页）与 AC-6（导出、导航、分析口径等相邻行为）均已在本版取证通过；AC-2 的“无结果空态”“带空白仍命中”“非法时间可读错误且无旧行”通过。
- 但 AC-2 的“改回合法值后查询恢复”未满足：非法时间导致页面进入错误态后，**整个筛选表单被移除**，用户只能“重试读取”同一非法查询；无法在页面上改正时间值。已用独立组件探针确定性复现（P1，见 §3 D1）。
- 由于该子句属于本任务强制 P0 AC-2，按验收规则不能以“核心查询正常、有刷新/切租户绕行”判通过；将其交回研发修复后复验。

## 2. 本轮覆盖

### 2.1 版本与证据一致性

| 项 | 结果 |
| --- | --- |
| 工作树指纹（QA 启动，`go run ./tests/evidence`） | `e3269a9c43d676c60837d27cfcf82a81156957805748aedbc3fc2fa97df35204`，与固定回归回执一致 |
| 固定回归回执（执行 11） | `gate_exit=0`、`exit_code=0`、`source_unchanged=true`；`core`、`go-relay-reports`、`node-frontend`（70/70）、`node-react-components`（99/99）、`browser-console-quick`（1280/1440/390）全部 exit 0；`TestConsoleRequestIDQueryActualHTTP` 与 `InProcess` 均 PASS（宿主环境） |
| 架构审查回执（执行 12） | `exit_code=0`、`architecture_model_status=no_findings`、`model_called=true`（1/1）、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`archcheck=0` |
| QA 后工作树 | 删除 QA 临时探针后重新计算仍为 `e3269a9c…`；QA 未改产品/测试源码 |

### 2.2 AC 验收矩阵

| ID | 验收要求 | 证据类型 | 结果 | 证据位置 |
| --- | --- | --- | --- | --- |
| AC-1 | 完整 ID 恰好 1 行并直达详情；前缀/子串 0 行 | API-E2E（独立 in-process 重跑）+ UI-E2E（独立浏览器 390/1280） | Pass | `evidence/qa-runs.log` [2][6]；`independent-records-full-id-1280.png`、`independent-records-detail-1280.png`、`independent-records-prefix-empty-1280.png` |
| AC-2a | 合法但不存在 ID → 明确无结果空态、无旧行 | UI 组件（同版回执复核）+ UI-E2E | Pass | 同版 `records-request-id.test.tsx` 8/8；`independent-records-prefix-empty-1280.png` |
| AC-2b | 带首尾空白完整 ID → 去空白后命中 | API-E2E + UI 组件（独立重跑）+ UI-E2E | Pass | `qa-runs.log` [2][4][6]；`independent-records-padded-1280.png` |
| AC-2c | 非法时间 → 可读错误、不显示旧数据 | API-E2E（400 `invalid_time_filter`）+ 独立探针 | Pass | `qa-runs.log` [2][5]；`qa-invalid-time-probe.test.tsx` |
| AC-2d | 非法时间改回合法值后查询恢复 | UI 组件（独立探针） | **Fail** | `qa-invalid-time-probe.test.tsx`；缺陷 D1 |
| AC-3 | 列表与详情权限一致；跨租户/开发者正反例不泄露存在性 | API-E2E（独立 in-process 重跑；同版宿主 ActualHTTP 复核） | Pass | `qa-runs.log` [2][7] |
| AC-4 | 成功/SSE/多尝试/失败逐 ID 只返回自身，尝试序号与状态如实 | API-E2E（独立 in-process 重跑，受控上游） | Pass | `qa-runs.log` [2][7] |
| AC-5 | ID×时间窗 0/1、ID×状态/模型 AND、分页回第 1 页且总数如实 | API-E2E + UI 组件（独立重跑）+ UI-E2E | Pass | `qa-runs.log` [2][4][6]；`independent-records-prefix-empty-390.png` |
| AC-6 | 导出/导航回跳/分析口径/分页/读取失败重试不回归 | 同版固定回执复核 + 组件定向重跑 | Pass | `qa-runs.log` [4][7]；`verify-change-state.json` |

### 2.3 核心用户旅程（UI-E2E）

- Actor：平台管理员（`admin · 平台管理员`），当前租户 `Team 1280`/`Team 390`；受控数据由浏览器旅程内的一次真实代理请求生成。
- Steps：登录 → 「调用日志」→ 输入完整 Request ID → 「筛选」→ 行内「详情 / 核对」→ 关闭 → 带首尾空格重查 → 输入 8 字符前缀重查。
- 结果：完整 ID 与带空格 ID 均恰 1 行；详情标题含该 ID、尝试序号从 1 开始、状态“成功”；前缀 0 行且显示“未找到该 Request ID 对应的请求，请确认 ID 完整无误”，分页显示“第1页 · 0条”。1280 与 390 两视口连续完成，同一角色/同一会话。
- 限制：该旅程使用明确标注的受控测试上游，不是真实供应商集成证据；本需求不要求真实供应商。

### 2.4 视觉基线核对

- 研发交付的 before/after（1280、390）与本次独立 run 的同场景截图均逐张打开核对：页面、场景、视口、主题一致，仅空态文案由“当前范围暂无数据”变为 ID 专属说明；无 `.secret`/密码残留。截图中的随机 Request ID 每次运行不同，属受控数据预期差异。

## 3. 缺陷及进展

| ID | 等级 | 用户能看到的问题 | 复现步骤 | 影响 | 定位信息 | 当前状态 | 回归资产 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| D1 | **P1**（强制 AC-2 子句未满足） | 在「调用日志」的“起始UTC时间/截止UTC时间”输入非法值并筛选后，页面只显示“读取失败：时间筛选无效。旧数据未作为当前事实展示。”和“重试读取”，**筛选输入框与“筛选”按钮消失**。用户无法在页面上改正时间值；点“重试读取”只会再次发送同一个非法值，错误重复。 | 1) 进入「调用日志」；2) 起始UTC时间填 `not-a-time`（Request ID 可填任意完整 ID）；3) 点“筛选”；4) 观察错误态 DOM 中不存在 Request ID/时间输入框和“筛选”按钮；5) 点“重试读取”，网络请求仍为 `from=not-a-time`。 | 违反 AC-2“改回合法值后查询恢复”。核心精确查询与列表/详情不受影响；用户需整页刷新（清空筛选）或切换租户才能继续，属明显绕行。 | `web/src/features/records.tsx:18-37`（`FilterForm` 位于 `AsyncBody` 的 children 内）；`web/src/shared/ui.tsx:310-324`（`AsyncBody` 错误分支整体替换 children，仅渲染错误与重试） | Open | 建议新增组件用例：非法时间 → 错误可读、无旧行、筛选表单仍可编辑，改正为合法值后恢复 1 行；保留 Go 侧 400 `invalid_time_filter` 断言。QA 探针 `evidence/qa-invalid-time-probe.test.tsx` 可作为红灯基线。 |

说明：该行为在本次改动前已存在（`FilterForm` 原本就在 `AsyncBody` 内），但 AC-2 是本任务明确的 P0 验收条件，且需求要求“前端组件回归 + HTTP 回归，覆盖各输入分支”；研发实现说明中“AC-2 通过”的结论未覆盖该子句。

## 4. 证据

| 证据 | 位置 |
| --- | --- |
| 独立执行日志（版本锁定、Go/vitest/浏览器、回执摘要） | `evidence/qa-runs.log` |
| 固定回归回执原文 | `evidence/verify-change-state.json`（来自 `test-results/verification/20261202T071530Z-2301343782/state.json`） |
| 架构审查回执 | `evidence/code-review-receipt.json` |
| AC-2 恢复路径探针源码（已从 `web/tests/` 移除，指纹已恢复） | `evidence/qa-invalid-time-probe.test.tsx` |
| 独立浏览器证据（完整 ID / 详情 / 带空格 / 前缀空态 / 390 空态 / 390 完整 ID） | `evidence/independent-records-*.png` |
| 研发 before/after 视觉证据（已逐张核对） | `../development/evidence/{before,after}/records-prefix-empty-{1280,390}.png` |

## 5. 未执行与环境限制

- **独立 ActualHTTP 重跑 Blocked（环境）**：QA 沙箱禁用本地端口绑定，`TestConsoleRequestIDQueryActualHTTP` 在 `listen tcp 127.0.0.1:0` 报 `operation not permitted`。同版宿主固定回归回执中该用例 PASS（`12.53s`），仅作同版复核，不冒充 QA 独立实测。
- 独立浏览器 run 覆盖 390/1280；1440 由同版固定回执覆盖（三视口全绿），本次未单独重跑，不影响结论。
- 真实供应商不在本任务范围；多尝试/流式/失败记录均来自明确标注的受控测试上游，未冒充真实厂商集成。
- 未使用隐藏 API/SQL/脚本完成 UI 旅程；QA 探针只用于复现 UI 状态，已披露。

## 6. 阶段边界

- 当前版本：请求 ID 精确查询（完整匹配、直达详情、空态、空白容错、权限一致、多形态请求、时间/分页组合、相邻行为）整体成立；错误恢复路径 D1 未闭环。
- 下一轮：修复 D1 并补组件回归后，按受影响组重跑固定回归（至少 `node-react-components` + `core`；若改动触及共享组件/页面结构，按 `tests/change-rules.json` 扩大到 `browser-console-quick`）并交 QA 复验。
- 非目标：部分 ID/模糊搜索、新端点/新权限模型、真实供应商验证。

## 7. 环境恢复

- 浏览器 run 使用隔离临时目录与受控 loopback，运行结束由工具清理；未触碰用户配置的上游或数据。
- QA 临时探针已从 `web/tests/` 删除；工作树指纹恢复为 `e3269a9c…`，与固定回归回执一致。仅新增 `qa/` 文档与证据。

## 8. 质量趋势

- 本候选首轮独立 QA：研发的持久用例（Go 双模式 + 8 个组件用例 + 浏览器断言）覆盖面好，修复前对照有效；固定回归与架构审查同版、真实通过。
- 新增发现 1 个 P1（AC-2 恢复路径），属研发用例未覆盖的分支；无复发、无权限/数据一致性问题、无用例造假迹象。
- 自动化沉淀：D1 修复时应新增持久组件用例（见 §3），QA 探针可作为红转绿基线。

## 9. Go / No-Go

- 存在未关闭 P1（强制 AC-2 子句未满足）→ **No-Go**，交回研发处理。
- 修复完成并以同版证据复验 AC-2d 及受影响相邻面后，方可进入人工确认。
