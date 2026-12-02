# 请求 ID 精确查询 复验报告（Issue #92，QA 执行 17）

> 日期：2026-12-02（UTC 07:41–07:48）；节点 qa；执行 17；冻结工作流版本 25。
> 仓库/分支：`model-relay` / `workflow/c366d74881a070217f5a70d8aec6b652`，基线 `0a6874c`（main），候选为工作区改动 + 6 个新增/修改文件（无提交）。
> 环境：Go 生产 handler（in-process 与受控 loopback HTTP）、项目配置浏览器 run（受控测试上游 `controlled_http_not_supplier`）、宿主固定回归回执。
> 验收模式：短轮复验（仅修复 QA 上一轮 P1 D1；复用同版固定回归与架构审查，独立补验原始缺陷路径与关键用户旅程）。
> 结论：**Go**（AC-1～AC-6 全部通过；D1 已关闭；无未关闭 P0/P1；建议交人工确认）。

## 1. 版本锁定与同版一致性

| 项 | 结果 |
| --- | --- |
| 当前工作树指纹（QA 启动，`go run ./tests/evidence`） | `c0d1ffe0e182d8a2a5da234265008be3878224d389a747a317f609c7c1fa3c8d`，246 文件，head `0a6874c` |
| 固定回归回执（执行 15）`source_before`/`source_after` | 同为 `c0d1ffe0…`；`source_unchanged=true`、`candidate_unchanged=true`、`gate_exit=0`、`exit_code=0` |
| 固定回归执行时间 | 2026-12-02T07:36:43Z–07:40:54Z；回执目录 `test-results/verification/20261202T073643Z-3153027430` |
| 架构审查回执（执行 16） | `exit_code=0`、`review_mode=incremental`、`architecture_model_status=no_findings`、`model_called=true`（1/1）、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`archcheck=0`、`source_unchanged=true` |
| 架构审查候选 | commit `1dd227bf99ee97f288713eafcc71f477d9f16d53`；QA 逐文件 sha256 核对 6 个项目文件（4 个修改 + 2 个新增）与当前工作区完全一致 |
| 结论 | 固定回归、架构审查、独立 QA 三份证据对应同一工作树，无基线失配 |

## 2. 本轮范围与方法

- 上一轮（执行 13）判定 P1 D1：非法时间查询失败后筛选表单被错误态整体替换，用户无法改正，违反 AC-2“改回合法值后查询恢复”。
- 研发执行 14 的修复：把 `<FilterForm />` 移出 `AsyncBody`，错误分支只替换结果区；表单保留被拒绝值可编辑；结果区旧行仍不展示。未改后端契约、权限、导出与分页口径。
- 本轮按短轮复验执行顺序：① 原始缺陷路径红转绿（组件 + 真实 Go 服务浏览器）；② 同根/相邻边界（空态、trim、分页、导出、重试）；③ 受影响用户旅程；④ 公共门禁（复用同版宿主回执）；⑤ 架构审查同版复核。

## 3. AC 验收矩阵

| ID | 验收要求 | 证据类型与结果 | 结果 | 证据 |
| --- | --- | --- | --- | --- |
| AC-1 | 完整请求 ID 恰好 1 行并可直达详情；前缀/子串 0 行 | 独立 API-E2E（in-process 重跑）+ 独立 UI-E2E（390/1280/1440）：完整 ID 1 行、详情标题含 ID；8 字符前缀 0 行、详情 404；中间子串 0 行 | Pass | `qa-runs-exec17.log` [2][5]；`qa-r17-records-full-id-{1280,390,1440}.png`、`qa-r17-records-detail-{1280,390,1440}.png`、`qa-r17-records-prefix-empty-{1280,390,1440}.png` |
| AC-2a | 合法但不存在 ID → 明确无结果空态、无旧行残留 | 独立 UI 组件重跑（ID 专属空态、无表格、无旧行）+ UI-E2E 前缀空态 | Pass | `qa-runs-exec17.log` [4][5]；`qa-r17-records-prefix-empty-*.png` |
| AC-2b | 带首尾空白完整 ID → 去空白后命中 | 独立 API-E2E（padded 1 行、纯空白=未填写）+ 独立组件重跑 + UI-E2E（padded 仍 1 行） | Pass | `qa-runs-exec17.log` [2][4][5]；`qa-r17-records-padded-*.png` |
| AC-2c | 非法时间 → 可读错误、不显示旧数据 | 独立 API-E2E（400 `invalid_time_filter`）+ 独立 UI-E2E（可读错误、0 行） | Pass | `qa-runs-exec17.log` [2][5]；`qa-r17-records-invalid-time-*.png` |
| AC-2d | 非法时间改回合法值后查询恢复（D1） | **原始路径独立复验**：组件用例（错误后表单仍在、保留 `not-a-time`、改正后恢复 1 行、最后一次请求携带正确 request_id/空 from）+ 真实 Go 服务浏览器旅程（三视口：错误后输入框仍为 `not-a-time`，改正后恢复 1 行并继续详情/前缀断言） | Pass（D1 关闭） | `qa-runs-exec17.log` [4][5]；`qa-r17-records-invalid-time-*.png`；研发 before/after 已逐张核对 |
| AC-3 | 列表与详情权限一致；跨租户/开发者正反例不泄露存在性 | 独立 API-E2E（in-process）：平台管理员跨租户 0/404；租户管理员本租户 1/200、邻租户 0/404；有诊断分配开发者 1/200、无分配 0/404，均走各自会话 | Pass | `qa-runs-exec17.log` [2] |
| AC-4 | 成功/SSE/多尝试/失败逐 ID 只返回自身，尝试序号与状态如实 | 独立 API-E2E（in-process，受控上游）：成功、SSE、failover（attempts=3）、终态失败（`upstream_failed` + `upstream_attempts_exhausted`，attempts=3）；逐 ID total=1、attempt 序号 1..n 连续、状态如实 | Pass | `qa-runs-exec17.log` [2] |
| AC-5 | ID×时间窗 0/1、ID×状态/模型 AND、分页回第 1 页且总数如实 | 独立 API-E2E（窗外 0/窗内 1、to 边界、state/model AND）+ 独立组件重跑（第 2 页提交筛选 → `page=1`，显示“第1页 · 0条”）+ UI-E2E（筛选后“第1页 · 0条/1条”） | Pass | `qa-runs-exec17.log` [2][4][5] |
| AC-6 | 导出/导航回跳/分析口径/分页/读取失败重试不回归 | 独立 API-E2E（usage 分析按 ID 含 padded；CSV 导出按 ID 1 行含表头）+ 独立组件重跑（导出携带 request_id、读取失败重试）+ 同版固定回归（node-frontend 70/70、三视口旅程含导航回跳） | Pass | `qa-runs-exec17.log` [2][4][6]；`verify-change-state-exec15.json`、`verify-log-extract-exec15.log` |

## 4. 固定回归与架构审查复核（同版）

| 组 | 结果 | 说明 |
| --- | --- | --- |
| `core`（format-check / vet / build） | exit 0 | 宿主执行 |
| `go-relay-reports`（`MODULE=reports`） | exit 0，91.9s | 含 `TestConsoleRequestIDQueryInProcess` PASS 11.07s、`TestConsoleRequestIDQueryActualHTTP` PASS 11.08s |
| `node-frontend`（`node --test tests/browser/*.test.mjs`） | exit 0 | 70/70 |
| `node-react-components`（`make console-test`） | exit 0 | 20 文件 / 100 用例 |
| `browser-console-quick`（`go run ./tests/browser -quick`） | exit 0 | 1280/1440/390 全部 passed；coverage 含 records 精确查询、空态、非法时间恢复 |
| 总门禁 | `GATE_END exit=0 failed_commands=0`；`source_unchanged=true` | 见 `verify-log-extract-exec15.log` |

架构审查：`harness-output/review.json`（执行 16）无 findings、无 regressions、无未决项；`architecture-disposition.json` 显示静态回归 0、模型审查完成。规则通过不替代产品验收，本报告结论以产品行为证据为主。

## 5. 独立 UI 旅程（真实 Go 服务）

- Actor：平台管理员 `admin · 平台管理员`，租户 `Team 1280` / `Team 390` / `Team 1440`；受控数据由旅程内一次真实代理请求生成。
- 连续步骤（每个视口各一次）：登录 →「调用日志」→ 完整 Request ID →「筛选」→ 恰 1 行 →「详情 / 核对」→ 标题含该 ID → 关闭 → 带首尾空格重查 → 仍 1 行 → 起始 UTC 时间填 `not-a-time` →「筛选」→ 可读错误、0 行、表单仍在且值为 `not-a-time`（截图）→ 清空时间 →「筛选」→ 恢复 1 行 → 再次打开详情 → 关闭 → 输入 8 字符前缀 → 0 行 + “未找到该 Request ID 对应的请求，请确认 ID 完整无误”。
- 结果：390 / 1280 / 1440 三视口全部 passed，同一角色、同一会话、连续执行；`provider=controlled_http_not_supplier`。
- 限制：受控测试上游，不是真实供应商集成证据；本任务不要求真实供应商。

## 6. D1 关闭核对（原始路径红转绿）

| 环节 | 证据 |
| --- | --- |
| 红灯基线（上一轮） | `qa-invalid-time-probe.test.tsx` 在旧实现上确定性复现“表单消失、只能重试同一非法值” |
| 修后持久回归（研发） | `records-request-id.test.tsx` 第 9 例；浏览器 `records-invalid-time-${width}` |
| 本轮独立复验 | 组件 9/9 独立通过（含恢复用例）；真实 Go 服务旅程三视口通过；研发 before/after（1280、390）逐张打开核对：同页面/视口/主题/场景，before 仅错误+重试，after 保留表单与 `not-a-time`，与独立 run 一致 |
| 相邻不回归 | `AsyncBody` 错误分支仍不展示旧行（组件用例与浏览器断言）；读取失败重试仍工作；空态/trim/分页/导出用例通过 |

## 7. 缺陷与剩余风险

| ID | 等级 | 状态 | 说明 |
| --- | --- | --- | --- |
| D1（上轮 P1） | P1 | **Closed** | AC-2d 已满足；原始 UI 路径红转绿并沉淀持久回归 |
| 本轮新增 | — | 无 | 未发现新的 P0/P1/P2 产品缺陷 |

剩余风险：

- 本会话 QA 沙箱禁止本地端口绑定，独立 `TestConsoleRequestIDQueryActualHTTP` 重跑报 `listen tcp 127.0.0.1:0: bind: operation not permitted`（Blocked，非断言失败）。已用两项独立证据替代同一不变量：in-process 同场景重跑通过 + 同版宿主回执中 ActualHTTP PASS（11.08s）。
- 真实供应商验证不在本任务范围；失败/流式/多尝试记录全部来自明确标注的受控测试上游，未冒充真实厂商集成。
- 未使用隐藏 API/SQL/脚本完成 UI 旅程；UI 证据均来自真实浏览器操作。

## 8. 未执行 / 环境限制

- `make verify-change` 本轮未由 QA 重跑：同版宿主回执（执行 15）与当前工作树指纹一致且 `source_unchanged=true`，按短轮复验规则复用；独立补验了 AC-2d 原始路径、三视口关键旅程、组件定向用例与 Go in-process 受控回归。
- 真实供应商、新端点/模糊搜索、导出格式变更：非目标，未验也不应验。

## 9. 时间记录（按实际回执，UTC）

| 事项 | 时间/说明 |
| --- | --- |
| Issue #92 创建 | 以 GitHub 时间为准；本节点未读取，不臆造 |
| 前置 01 合入 | #110 / PR #140（已合入，需求文档记录） |
| 本 Run 启动 / 会话超时回退 | 执行 5 会话超时后用户回退 prepare，保留原需求/设计/工作区改动；本节点按回退指令继续 |
| 研发修复完成（执行 14） | 本地会话记录 2026-12-02；实现说明见 `development/implementation.md` |
| 固定测试（执行 15） | 2026-12-02T07:36:43Z–07:40:54Z，exit 0，同版 |
| 架构审查（执行 16） | exit 0，no_findings，同版候选 `1dd227b` |
| 独立 QA（执行 17） | 2026-12-02T07:41Z–07:48Z：Go 组件/浏览器复验、回执核对、报告 |
| PR / 合并 / 部署 | 由平台与人工确认节点记录，本节点不预填 |

## 10. 质量趋势

- 相对上轮：关闭 1 个 P1（D1），无新增、无复发；AC-2 由“部分通过”转为全部通过。
- 测试真实性：研发为本缺陷新增了可红灯的组件用例与真实服务浏览器断言；QA 独立重跑确认红灯条件（表单缺失）已消失，恢复行为在真实页面上可复现。
- 自动化沉淀：组件 9 例 + 浏览器 `records-invalid-time-*` 已进入项目固定入口；Go 双模式覆盖 AC-1/2/3/4/5/6 服务端口径。
- 剩余风险：实际 HTTP 监听仅由宿主回执覆盖（本会话沙箱限制已披露）；受控上游不构成真实供应商证据。

## 11. 环境恢复

- 浏览器 run 使用隔离临时目录与受控 loopback，运行结束由工具清理；未触碰用户配置的上游或数据。
- QA 本轮仅新增文档与证据（`qa/qa-report-exec17.md`、`qa/evidence-exec17/`）；未修改产品/测试源码。QA 结束后重新计算工作树指纹仍为 `c0d1ffe0…`，与固定回归回执一致。

## 12. Go / No-Go

- 无未关闭 P0/P1；AC-1～AC-6 在当前快照均有独立实测或同版回执复核证据 → **Go**。
- 建议交人工确认；合并与部署按平台流程另行记录。
