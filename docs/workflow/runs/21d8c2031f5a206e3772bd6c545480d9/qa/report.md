# Issue #167 验收报告：用量页按稳定模型标识展示所选时段费用明细

> 日期：2026-12-03
> 仓库/分支/Commit：`model-relay` / `workflow/21d8c2031f5a206e3772bd6c545480d9` / 基线 `57cf53f1dda6421146aefa717009503946ae8f48`（候选改动未提交，工作树即送审产物）
> 部署制品与环境：本轮为源码候选验收；真实 Go 服务（schema 7、隔离临时 SQLite、受控 HTTP 上游）由项目验证入口在临时目录启动，非生产部署
> 验收模式：短轮复验（同一候选的自动化增量回归与架构审查已完成，QA 独立复核关键用户旅程）
> 结论：**Go**

## 1. 结论摘要

同一候选上，`make verify-change` 增量回归全部选中组通过、架构审查无发现无回归；QA 独立复跑了稳定身份对账、快照、迁移、角色范围与失败分支用例，并以真实 Go 服务在 1280/1440/390 三个视口重跑控制台旅程，用量页按稳定标识分组、状态与历史解释、翻组/搜索金额不变、390px 可读均符合 AC。账本金额以整数微美元逐请求汇总，各组与同范围合计逐项对账，未知身份单列且计入合计。未发现功能或证据缺陷；真实供应商、生产部署与吞吐不在本项范围，保持未验。质量趋势相对上一节点（研发执行 11）为**持平并完成闭环**：架构发现已关闭，无新增回归。

## 2. 本轮覆盖

- **角色/作用域**：平台管理员（全部租户/指定租户）、租户管理员、财务观察者、开发者（已分配/未分配诊断 Key）、未登录；跨租户 404、非平台缺租户 400、未登录 401。
- **核心用户旅程**：选择租户与 UTC 时间窗 → 读取顶部范围合计 → 按稳定模型标识查看分组明细（名称、稳定标识、状态、历史名称、组级状态计数）→ 翻组/表内搜索后金额不变 → 停用/记录缺失/身份未知历史可解释 → 非法时间失败后修正恢复 → 390px 可读。
- **生命周期与历史**：同一模型改名/换别名后历史合并；同名不同标识分行；停用、记录缺失、身份未知；schema 6→7 迁移回溯与幂等；升级前已删除/空别名保持未知。
- **接口/数据契约**：`GET /admin/api/usage` 向后兼容新增 `model_id/display_name/model_status/names/aliases/组状态计数/unknown_identity`；`totals`、`model` 精确别名筛选、`usage/export` 列与 10,000 行上限保持不变。
- **并发/恢复**：逐请求单事务快照扫描；组与合计不一致时返回 503 不发布部分结果；读取失败保留筛选并可重试。
- **界面**：1280/1440/390 真实服务旅程与截图；基线（schema 6）与候选（schema 7）前后对比。
- **工程门禁**：`make verify-change` 选中组、`gofmt`、`go build`、定向 `go test -race`、`vitest`、架构检查。

## 3. 版本冻结与同版回执

| 项目 | 值 |
|---|---|
| 基线 Commit | `57cf53f1dda6421146aefa717009503946ae8f48`（`main`） |
| 候选 | 工作树未提交改动（24 个修改文件 + 新增 Relay Go 文件与任务文档；以回执 `changed_files` 为准） |
| 源码冻结 | 候选源码最后一次修改 `internal/relay/console_summaries_test.go` 早于 tests 节点开始；此后源文件未再变化 |
| Schema | 7（`serve` 仅接受 7；`upgrade` 1..6→7；备份/恢复 1..7） |
| Go / Node | go1.27.4 / node v26.13.0，依赖由候选 `node_modules` 解析 |
| 测试数据 | 隔离临时 SQLite；浏览器用量夹具经 harness-only `/test/seed-usage` 预置，仅存在于测试 harness |

- **自动化回归（tests，执行 12）**：`make verify-change` exit 0、`failed_commands=0`；命中 `full-quick`（format-check、go mod verify、vet、quick-go-test、build、frontend-test、browser-quick）、`go-tests-browser`、`go-relay`；`source_unchanged=true`、`candidate_unchanged=true`。回执：`test-results/verification/20261202T162350Z-2057979815/`。
- **架构审查（code_review，执行 13）**：exit 0，`architecture_model_status=no_findings`、`regressions=0`、`baseline_findings=0`、`unresolved=0`，模型审查实际调用 1/1，`archcheck` exit 0，`source_unchanged=true`。执行 10 的两项发现（SQL 片段归属、请求写入耦合配置 schema）已在执行 11 返工并由本次审查复核。
- 摘要见 `evidence/upstream-receipts.md`。

## 4. 验收矩阵

证据类型：`UI-E2E`（真实页面操作）、`API-E2E`（真实 HTTP 入口）、`Contract`（契约/单元）、`Data Reconciliation`（账本/合计对账）、`Static Review`。结果：`Pass / Fail / Blocked / Not Run`。

| ID | 基线要求 | 角色/范围 | 证据类型 | 结果 | 证据位置 |
|---|---|---|---|---|---|
| AC1-UI | 顶部合计与按模型明细同页可读，分组金额可解释总额 | 平台管理员/指定租户 | UI-E2E | Pass | `evidence/after-usage-summary-{1280,1440,390}.png`、`evidence/browser-real-go-ui.log` |
| AC1-DATA | 每 `model_id` 一行；组请求/费用/成本/预留/三类计数/真实零费用之和逐项等于 totals；>2^53 精确；未知组计入 | 指定租户 | Data Reconciliation | Pass | 独立复跑 `TestConsoleSummariesUsageModelIdentityReconciliation`（`evidence/go-tests-identity-scope.log`） |
| AC1-CONTRACT | `usage` 响应字段与金额字符串约定；组与合计同一扫描同一 `feeStatus` | 指定租户 | Contract | Pass | 同版回执 + 独立复跑 `TestConsoleSummariesExportOwnershipContract` |
| AC2-UI | 改名/别名轮换合并一行并显示历史名称；同名不同标识分行；稳定标识可见；可按历史名称/别名/标识搜索 | 平台管理员 | UI-E2E | Pass | 浏览器阶段断言与截图（`显示模型 01` 历史名称、两个 `显示模型 21`、完整 `mdl_…`） |
| AC2-DATA | 同一标识多名称合并；同名不同标识分别计数；`model` 筛选为请求时别名精确子集且组与合计一致 | 指定租户 | Data Reconciliation | Pass | 独立复跑 `TestConsoleSummariesUsageModelIdentityReconciliation` |
| AC2-SNAPSHOT | 受理时快照标识与当时显示名；改名不回写历史；未知别名不伪造 | 指定租户 | Contract | Pass | 独立复跑 `TestConsoleSummariesUsageModelIdentitySnapshot` |
| AC3-UI | 停用标注「已停用」；记录缺失标注「记录缺失（已删除）」；未知组有汇总说明 | 平台管理员 | UI-E2E | Pass | 浏览器断言与截图 |
| AC3-DATA | `active/disabled/missing/unknown` 四态；缺失保留请求时名称；未知组不并入已知组且计入合计 | 指定租户 | Data Reconciliation | Pass | 独立复跑 `TestConsoleSummariesUsageModelIdentityReconciliation` |
| AC3-MIGRATION | schema 6→7 仅精确别名回溯；已删除/空别名留未知；行数守恒；幂等 | 安装级 | Contract | Pass | 独立复跑 `TestModelIdentityMigrationBackfill` |
| AC4-UI | 翻组、搜索（别名/历史名称/稳定标识）不改合计；390px 无页面级溢出、明细可读 | 平台管理员 | UI-E2E | Pass | 浏览器断言与 `after-usage-summary-390.png` |
| AC4-REACT | 26 组翻页/搜索前后摘要不变 | 组件层 | Contract | Pass | 独立复跑 `usage-summary.test.tsx`（8 用例）`evidence/react-usage-summary.log` |
| AC5-API | 平台全租户/指定租户、租户管理员/财务本租户、开发者仅分配 Key；跨租户 404、缺租户 400、未登录 401 | 多角色 | API-E2E | Pass | 同版回执 + 独立复跑 `TestConsoleSummariesUsageTotalsScope` |
| AC5-FAIL | 空范围无 0 金额；非法时间 400；存储失败 503 不返回部分；404 体不含他租户数据 | 多角色 | API-E2E + Static Review | Pass | 独立复跑 `TestConsoleSummariesUsageTotalsFailures`；代码核对通用错误结构 |
| AC5-UI | 非法时间失败后筛选保留可编辑、修正后恢复；租户切换清理；导出失败只影响提示 | 平台管理员 | UI-E2E | Pass | 浏览器阶段断言（`读取失败：时间筛选无效` → 修正恢复） |
| AC6-GATE | `make verify-change` 选中组全部真实执行并通过 | — | Contract/API-E2E | Pass | tests 执行 12 回执（exit 0） |
| AC6-ARCH | 架构审查保留；边界归属契约成立 | — | Static Review | Pass | code_review 执行 13 + 独立 `archcheck` `conformant`（`evidence/architecture-check.log`） |
| AC6-VISUAL | 真实 Go 服务旅程与前后截图，受控夹具不进入产品路由 | — | UI-E2E | Pass | 研发 before/after、固定回执与 QA 独立三视口截图 |

## 5. 核心用户旅程（UI-E2E）

| Journey | Actor | Start State | UI Steps（全部浏览器完成） | Expected UI Result | Final Fact | Result |
|---|---|---|---|---|---|---|
| U1 用量费用明细 | 平台管理员 | 隔离租户，26 个稳定身份组 + 1 条同模型历史请求；UTC 2026-09 窗口 | 选择租户 → 进入「用量分析」→ 读取合计与明细 → 翻到第 2 组 → 依次搜索请求时别名、历史名称、稳定标识并清除 → 提交合法时间窗 → 输入非法时间 → 修正重试 | 27 条请求、24/1/2 状态、真实零费用 4、>2^53 金额精确；身份列/状态/历史名称/未知说明可见；翻组与搜索合计文本不变；非法时间报错且筛选保留，修正后恢复；390px 页面不横向溢出 | 合计与分组金额来自服务端同一次扫描；浏览器全程未用 API/SQL 替用户完成步骤（夹具预置属于 Start State，已披露） | Pass |

- 角色/租户边界与失败分支由 API-E2E（Go 用例）覆盖，未在浏览器旅程中逐角色重复；两者证据分别记录，不相互替代。
- 产品本项不新增写入入口；「首次使用」表现为既有安装升级 schema 6→7 与新建安装 schema 7，分别由迁移用例与真实 Go 服务旅程覆盖。

## 6. 缺陷及进展

本轮无缺陷。未关闭 P0/P1：0；新增：0；复发：0。

非阻塞观察（不影响验收结论，供后续维护）：

| ID | 等级 | 观察 | 影响/建议 | 状态 |
|---|---|---|---|---|
| O1 | P3 | `design.md` §2.2 仍写「同一条 INSERT 解析」，实现为同一事务内先解析再 INSERT | 语义（受理时快照、改名不回写、未知不猜测）一致；研发已在 `implementation.md` §7 记录，可交设计节点同步措辞 | Accepted Risk |
| O2 | P3 | 页面展示显示名历史，`aliases`（请求时别名）通过整行搜索可定位但未直接展示 | 已满足 AC-2 的搜索映射路径；若希望财务肉眼映射 CSV 别名，可作体验改进 | Accepted Risk |
| O3 | P3 | 用量报告按范围去重身份构造 `IN (...)` 查询 | 极端多模型安装（同一范围 >999 个不同身份）可能触及 SQLite 变量上限并返回 503（读取失败，不会给出错误分组）；当前范围无影响 | Accepted Risk |

## 7. 证据

- 独立 Go 用例：`evidence/go-tests-identity-scope.log`（6 个用例 PASS）。
- 独立 React 用例：`evidence/react-usage-summary.log`（8 个用例通过）。
- 独立真实 Go 服务旅程：`evidence/browser-real-go-ui.log`；截图 `evidence/after-usage-summary-1280.png`、`-1440.png`、`-390.png`。
- 格式/构建：`evidence/gofmt-build.log`；架构检查：`evidence/architecture-check.log`（`conformant`）。
- 同版回执摘要：`evidence/upstream-receipts.md`。
- 研发前后对比：`development/evidence/before-usage-summary-1280.png`、`development/evidence/after-usage-summary-1280.png`（与基线/候选场景相符）。
- 固定回执原始目录（只读引用）：`test-results/verification/20261202T162350Z-2057979815/`（`state.json`、`verify.log`、`browser/`）。

## 8. 未执行与环境限制

- **Blocked（沙箱）**：本 Agent 沙箱禁止本地端口绑定，真实监听类 Go 用例未在本节点重跑；由固定项目 Connector 在宿主执行，QA 以同版回执为准并核对了源码未变。该限制单独保留，不冒充已执行。
- **Not Run（范围外）**：真实供应商响应、生产部署、吞吐/SLA；浏览器与 Go 用例均使用受控 HTTP 上游/夹具，只证明产品行为与账务口径。
- **Not Run（范围外）**：模型改名/删除管理入口、新的导出格式、服务端分页/排序协议、时区换算（需求非目标）。

## 9. 阶段边界

- 当前版本正确性：稳定身份、受理快照、历史解释、组与合计对账、角色隔离与失败恢复均已验证。
- 下一版本/后续：若提供模型改名入口，复用 `display_name` 与快照即可；设计文档措辞与别名历史展示可作为后续维护项。

## 10. 环境恢复

- 所有 Go/React/浏览器验证使用隔离临时目录与临时 SQLite，进程结束即释放；未修改用户配置、数据库或账本记录。
- 未提交令牌、密钥、会话、SQLite 或含秘密的运行时证据；日志为脱敏纯文本。

## 11. 质量趋势

- 相对研发执行 11：架构审查两项发现已关闭（no_findings），无新增回归；固定增量回归全组通过；QA 独立复跑与三视口旅程通过。质量**持平并完成闭环**。
- 自动化沉淀：新增/扩展 `TestConsoleSummariesUsageModelIdentityReconciliation`、`UsageModelIdentitySnapshot`、`TestModelIdentityMigrationBackfill`、React 用量身份用例与浏览器用量阶段断言，均进入既有测试组并随 `make verify-change` 命中。

## 12. Go / No-Go

- 未关闭 P0/P1：无；强制门禁（固定增量回归、架构审查）均有同版通过回执；核心用户旅程由真实页面连续完成。
- 判定：**Go**。P3 观察项已记录并接受，不阻塞交付。
