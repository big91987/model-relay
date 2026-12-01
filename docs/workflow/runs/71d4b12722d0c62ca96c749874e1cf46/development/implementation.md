# Issue #110 接续：研发实现说明

- Run：`71d4b12722d0c62ca96c749874e1cf46`；节点 development；日期 2026-12-01
- 基线：main `f5e082d517ffa0e4e82dd6d6ee27d56e6e26becf`；候选 `refs/handoff/issue-110`（`9cfde2dc`）
- 设计依据：本 Run `design.md` §3–§7；旧设计 `refs/handoff/issue-110:docs/workflow/runs/a36f9e33841e22a031736b28400599f2/` 全套沿用
- 整合方式：`git merge --no-commit refs/handoff/issue-110`，16 条内容冲突 + 2 条 modify/delete 按 design.md §7 逐文件解决，未整文件选边、未覆盖新版 main。合并状态已清除（工作树保留全部变更，提交由平台负责）

## 1. 冲突解决结果（design.md §7 清单逐项）

| 文件 | 实际处置 |
|---|---|
| `Makefile` | 保留 main 的 `verify-quick`/`verify-quick-gates`/`quick-go-test`/`browser-quick`/`browser-recheck-gate`；并入候选 `console-deps`/`console-build`/`console-test` 与 `verify-gates` 中 console-build 嵌入顺序 |
| `README.md` | 两段并留：main 的 verify-quick 说明 + 候选更新后的全量 verify/React 旅程说明 |
| `cmd/model-relay/main.go` | deployment-contract 合并为 main 的 schema 4 字段 + 候选 `sqlite_path:true`；serve 门禁保持 `Schema != 4`（main 现状） |
| `cmd/model-relay/deployment_test.go` | 契约断言合并：schema 4 + `SQLitePath` 必填 |
| `internal/relay/store.go` | 取候选 `ResolveLocation`/`initSchemaAt`/`Location` 坐标与原子发布结构；版本目标按 main 改为 4（`InitConsole`/`InitConsoleAt` 建 schema 4）；`>=3`/`>=4` 与 `createFavorites` 已随自动合并保留 |
| `internal/relay/upgrade.go` | 候选坐标结构 + **目标版本修正为 4**（`UpgradeConsole` 与 `UpgradeConsoleAt` 均到 4）；3→4 收藏迁移与 "favorites migration failed; source retained" 保留 |
| `internal/relay/backup.go` | main 的版本 1–4 校验 + 候选的 `(string,int,error)` 签名 |
| `internal/relay/server.go` | 控制台门槛合并为 `Schema < 3 → 404`，`>= 3` 服务候选 React 外壳（design §4，不收紧） |
| `internal/relay/web.go` | 整体取候选嵌入资产服务（`web/dist`、hash 路由无 SPA 回退）；main 的 workspace/workspace-favorites 资产条目随删除移除 |
| `internal/relay/web/workspace.html`/`workspace.js`（modify/delete） | 接受候选删除；`workspace-favorites.js` 一并删除（React 承接）；`workspace.css` 按候选保留但不再被引用 |
| `tests/browser/main.go` | main 的 `-quick`/`-console-width` 门禁结构 + 候选旅程集合（migration→console→full-console）；旧 `journey()`（schema 2 原生 UI 旅程）随原生工作台退役，candidate 已删除且无任何引用 |
| `tests/browser/console.go` | 取候选真实二进制 init/serve + 进程内生产 handler 结构，重引入 main 的 `consoleJourneyAtWidth(width)` 供 recheck 按视口复跑；schema 修正为 4 |
| `tests/browser/console.mjs` | 自动合并保留 main 的收藏旅程、诊断上下文、D3 样式断言与候选的 React 选择器改造；宽度循环取 main 的 `selectedWidth/consoleWidths` 版本 |
| `tests/browser/workspace.test.mjs` | 按 design §3.3 删除，逐条映射见第 4 节 |
| `tests/verify/main_test.go` | 6 处冲突全部取 main 侧（harness 闸门加固更新）；候选新增的 WorkingTreeFiles/探针夹具断言随自动合并保留 |

无冲突文件（`architecture.json`、docs/engineering 两份、`web/` 全套、`location.go` 等 112 路径其余部分）自动合并后逐一复核，见第 2、5 节。

## 2. 整合中发现并修复的合并缺陷（修前可复现 → 修后通过）

1. **`UpgradeConsoleAt` 目标版本错误（真实缺陷）**：自动合并遗留候选的 `upgradeToAt(...,3)`，CLI `upgrade` 从 schema 2 只到 3。修前复现：手工二进制输出 `{"from_schema":2,"result":"migrated","schema":3}`；`TestMigrationUpgradeTargetContracts/production_cli` 红。修为 4 后输出 `schema:4`，该测试通过。
2. **`location_test.go:124` schema 断言**：候选断言自定义安装为 schema 3，改为 4（`tests/browser/console_ui_test.go` 重开断言同步改 4）。
3. **`server.go` 冲突区多余 `}`**：编译错误，已修（`go build`/`go vet` 通过）。
4. **模型页搜索框缺失（收藏旅程超时）**：候选 `DataTable filtered` prop 语义为「跳过搜索输入」，main 的 favorites-filter 断言需要「搜索当前列表」。模型页移除该 prop（其余页面维持候选原状）。修前证据：console-real-go-ui 在 `favorites-filter-1440` TimeoutError；修后 1440 通过。
5. **窄屏菜单按钮被打开侧栏遮挡（390 超时）**：候选 app.css 缺 main 的 `#nav-toggle` `position:relative;z-index:5`（main 的 18ce22d 提示行为）。补回后 390 的 `nav-toggle` 阶段通过。

## 3. AC → 用例/旅程 → 已执行结果

| AC | 覆盖 | 本节点已执行结果 |
|---|---|---|
| AC1 React 对等（含 D2 收藏、D3 交互） | `web/tests/*`（43 个组件/契约测试，新增 `models-favorites.test.tsx` 4 个用例）；`tests/browser/console.mjs` 全旅程（收藏读取/空态/在途/悬停/过滤/持久化/按用户隔离/授权撤销恢复/清理 + logout/refresh/detail-close/nav-toggle/nav-marker 样式断言） | 前端 43/43 通过；node 套件 70/70 通过；**浏览器工具实测 console-real-go-ui 在 1280/1440/390 全部 passed**，含编辑中断与故障双写套件 |
| AC2 SQLite 生命周期 | `internal/relay` store/upgrade/location/backup 测试、`TestMigrationUpgradeTargetContracts`、console.go 重启读回、`console_ui_test.go` 锁释放重开 | 本地可运行子集全部通过（见第 5 节）；CLI init→4、2→4 升级实测输出核验 |
| AC3 中文与隔离 | 候选沿用；受控上游只在测试 Policy | 浏览器回执 `provider=controlled_http_not_supplier` |
| AC4 双屏旅程 + 固定回归 | 三视口 console 旅程已通过；**全量 `make verify` 为唯一门槛，留固定阶段执行**（本沙箱不可 bind 监听端口，quick-go-test/browser-quick 按项目规则交固定阶段） | 待固定阶段 |
| AC5 账单与角色 | 候选 React 双路径 + main 服务端复核未动；`billing-routes.test.tsx`、`limits-role.test.tsx` 通过 | 已验（组件层） |
| AC6 构建嵌入与架构 | `console-build` 摘要门禁、`console_assets_test.go`（含旧资产 404）、`make architecture-check` | **architecture-check: conformant**；构建摘要 `c781ac1c678b`→`42061340334f` 随源码变化重建 |

## 4. 退役测试映射表（design §3.3，交独立 QA 判定）

### 4.1 `tests/browser/workspace.test.mjs`（837 行，41 个用例 → 替代）

| 旧断言组 | 替代 | 说明 |
|---|---|---|
| logout/refresh/favorited/detail-close 悬停与调色、nav-toggle 窄屏提示与层叠、当前页 ::before 标记（6 例） | `console.mjs` 的 `logout-style`/`refresh-style`/`favorites-hover`/`detail-close-style`/`nav-toggle`/`nav-marker` 阶段 + `web/src/styles/app.css` 对等规则 | 原源码断言升级为真实浏览器 computed-style 断言，值域不变 |
| 模态滚动锁（7 例） | `web/src/shared/modal-scroll.ts` + `web/tests/modal-scroll.test.ts` | React 对话框沿用同一锁语义 |
| 编辑中断/保存锁（4 例） | `console.mjs` `console-editor-interruption` 套件（真实服务，三视口通过） | 语义不弱化 |
| 一次性 Key 转移/关闭清理（4 例） | `console.mjs` key-secret 系列阶段 + React editor/playground handoff | 真实旅程覆盖 |
| 详情/限额/标签/预算卡（4 例） | `web/tests/limits-role.test.tsx`、`dialogs.test.tsx`、`billing-routes.test.tsx`、React `FactTree`/`LimitSummary` | 组件层同语义 |
| 本地列表搜索跨组恢复（1 例） | `web/tests/table.test.tsx`（:24 仅搜当前列表、:31 跨组「共30项」可达，组件层）+ `console.mjs` `key-search` 阶段（Keys 页真实浏览器：无匹配→空态 0 行、命中→正确单行、清空→恢复） | DataTable 组件同语义；页面级承接在 QA D-QA-1 后补齐（§11）：全部列表页与原生一致默认启用搜索，此前仅组件层覆盖、页面层被 `filtered` prop 显式禁用，映射表述已修正 |
| 服务核验 revision（2 例） | `console.mjs` `service-check-*` 阶段（diagnostics 断言 revision/状态） | 保留 |
| 模型驱动唯一标签、故障快照安全投影、响应诊断、键盘驱动、延迟诊断（10 例） | `console.mjs` 诊断上下文（`consoleSnapshot`/diagnostics）、`candidate-keyboard.mjs`、`console-summary`/`console-faults` 测试、latency 旅程 | 对应断言均在合并后 console.mjs/配套文件中保留 |
| 收藏模块三例（自有状态/scoped 读取/空态恢复） | React `models.tsx` 收藏实现 + `web/tests/models-favorites.test.tsx`（读取失败降级/写入 aria-pressed/空态恢复/过滤）+ `console.mjs` 收藏全旅程 | 语义逐条承接 |

### 4.2 候选删除、自动合并静默移除的 6 个 `.test.mjs`（均为旧原生资源源码断言）

`journeys.test.mjs`（workspace.html/js 旅程源码断言）、`readability.test.mjs`（workspace.css/js）、`readback.test.mjs`（workspace.js）、`save-lifecycle.test.mjs`（workspace.js）、`ui.test.mjs`（app.js）——断言对象已随原生工作台删除，行为由 React 组件测试与真实服务 console 旅程承接；`migration-after.mjs`（旧 UI 迁移后旅程脚本）由候选 `migration-console.mjs`（schema 4 目标）替代。删除理由：断言对象不存在，无映射保留价值；非「换框架」式无替代删除。

## 5. 本节点已执行的验证（原生沙箱）

- `go build ./...`、`go vet ./...`：通过
- `gofmt -l cmd internal tests`：干净
- `make architecture-check`：**conformant**（`web/` 落地后执行）
- `make console-build` / `make build`：通过，产物 `bin/model-relay` + 嵌入 `web/dist`
- `tsc --noEmit`、`vitest run`：43/43 通过（含新增收藏 4 例）
- `node --test tests/browser/*.test.mjs`：70/70 通过
- Go 测试非监听子集：`internal/relay`（favorites/init/upgrade/location/open/backup/restore/console migration/assets）、`cmd/model-relay`（deployment 契约/location）、`tests/browser`（migration contract、console UI、journeys、progress）、`tests/verify`、`tests/errorcodes`、`tests/evidence`、`tests/health-history`、`tests/latency-experiment`、`tests/review-history`、`tests/verification`：全部通过
- 浏览器工具（真实服务旅程）：1280/1440/390 三视口 console-real-go-ui + editor-interruption + console-faults 全 passed；**前后截图同场景留存**（before=main 原生工作台，after=React 控制台）

## 6. 沙箱限制与待固定阶段

- 本环境 `listen tcp 127.0.0.1:0` EPERM，`make quick-go-test` 的 ActualHTTP 用例、`tests/latencyfixture`、部分 `tests/browser` 用例在沙箱内只能以 bind 失败告终——**这是平台记录的环境限制，不是产品缺陷**；一次并行全量跑中出现过 `installation is in use` 级联信息，单独 verbose 复跑未复现，判定为 bind 失败级联。全部监听类检查按项目规则交固定阶段：`make verify-quick`（quick-go-test + frontend-test + browser-quick）与全量 `make verify`（唯一门槛，含 migration/full-console 旅程与 race 全套）。
- 旧 Run 回执不作为本候选证据；本候选需固定阶段全量通过后由独立 QA 复核。

## 7. 用户可见变化与前后截图（同场景：真实 init/serve 安装、受控上游、journey 结束态 API Keys 页全页截图）

- before：main 原生工作台 `development/evidence/before-console-{1440,390}.png`
- after：React 控制台 `development/evidence/after-console-{1440,390}.png`
- 复现：固定浏览器工具按视口跑 console 旅程，截取 `test-results/console-<width>.png`

## 8. 必须保留的邻近行为

- schema 4 门禁与迁移链、`>=3` HTTP 控制台门槛；收藏按用户不进租户失效链；schema 3 夹具收藏 503 时模型页降级展示不阻塞（组件测试覆盖）
- main 的收藏旅程、D3 样式断言、诊断上下文、视口 recheck 入口全部保留并通过
- 浏览器依赖仅测试用；受控上游仅在测试 Policy

## 9. 架构审查回执处置（code_review 执行 10 → development 执行 11）

回执：候选 `aced31d1`、46 变更路径、静态规则 0 违规（archcheck 退出码 0）、baseline findings 0、模型 findings 5（exit 10 来源）。逐项核实（grep 取证：`shared` 无任何 app/features 导入、`features` 无任何 app 导入）：

| finding | 核实结论 | 处置 |
|---|---|---|
| frontend_features | 声明规则全部满足：features 仅 import shared + 同模块 `./editors`，shared 不 import app/features，shell 组装路由；审查理由文本自己写明 shell 导入 features "is consistent"。其担忧是 context 契约类型在 shared 暴露 shell 回调——这是唯一合规放置：features 只能 import shared，故契约类型必须在 shared；shared→app 无静态依赖。main 的 workspace.js 单个模块级全局 `state` 携带同等且更多的耦合面，本候选不是加重 | 声明合规，保留；见下方修正 1 收窄密钥面 |
| state_ownership | 具体证据 `handoff`（一次性 Key）挂在整个 features 可读的 context value 上，且核实无任何代码读取 `c.handoff`——纯广播面，属本次引入的可收窄缺陷。其余「单 context 对象混合路由/会话/业务回调」为 React context 反转惯用法，与 main 全局 state 对象同级，非加重 | **修正 1**：从 `ConsoleContextValue` 移除 `handoff` 字段，密钥只存 shell 内部 `handoffRef`，playground 挂载时 `consumeHandoff()` 一次性消费（语义不变，context-architecture §6 一致） |
| module_responsibilities | `editors.tsx` 在 console-features 模块内部；模块声明是目录级（architecture.json），console-architecture.md 把十页业务 UI 归属整个 console-features 模块，无「每页一个文件」契约。main 是全部十页+全部编辑器在单个 workspace.js，候选拆成 10 页 + 1 编辑器声明模块是**严格变细**；每个编辑器函数只被提供该操作的页面调用 | 基线相对改进，保留不改（拆分属无契约约束的重排 churn） |
| dependency_direction | 证据分两半：(a) `ApiClient` 统一前缀 `/admin/api/` 在 shared——业务中立传输，符合 frontend_features 要求本身；(b) 路径**构造**（`scoped`/`tenantPath` 闭包）确实定义在 shell App.tsx，features 消费 shell 提供的构造器——责任放错层，属本次引入 | **修正 2**：新建 `web/src/shared/paths.ts`（`scopedPath`/`tenantPath` 纯函数，字节级保持原输出含空租户尾分隔符），App 只绑定当前租户；链路变为 shared 构造路径 → shared 传输加前缀，features 只依赖 shared。新增 `web/tests/paths.test.ts` 3 例回归 |
| gateway_upstream_separation | 审查理由自己结论 "No action"，仅陈述嵌入资产接线，无边界问题 | 无需处理（审查原文） |

### 本次修正文件

- `web/src/shared/context.ts`：接口移除 `handoff`，注明密钥仅经 `consumeHandoff` 一次性消费
- `web/src/app/App.tsx`：删除 `handoff` state 与 contextValue 广播（`handoffRef` 保留）；`scoped`/`tenantPath` 改绑 shared 纯函数
- `web/src/shared/paths.ts`（新增）、`web/tests/paths.test.ts`（新增 3 例）、`web/tests/models-favorites.test.tsx`（mock 移除失效字段）
- 行为不变：纯等价重构 + 收窄；无用户可见 UI 变化（本轮不产生新前后截图）

### 修正后已执行验证（原生沙箱，GOCACHE=工作区 .cache/go-build）

- `make console-test`：console-build 重建（新摘要与 asset manifest）→ errorcodes 覆盖 101 → `tsc --noEmit` 干净 → **vitest 46/46**（43 + 新增 3）
- `node --test tests/browser/*.test.mjs`：70/70
- `go build`/`go vet`/`gofmt -l`：干净
- 非监听 Go 子集：`internal/relay`（ConsoleAssets 摘要门禁/Favorites/Init/Upgrade/Migration/Location/Open/Backup/Restore/ConsoleUI）、`cmd/model-relay`（DeploymentContract/ServeRejectsLegacySchema/SQLitePathLifecycle）、`tests/errorcodes`、`tests/browser`（Migration/ConsoleUI/Journeys/Progress）：全部 ok
- `make architecture-check`：**conformant**（snapshot d5501dfc）
- 沙箱内唯一失败：`cmd/model-relay TestCLIInstallationCommands`（`listen tcp 127.0.0.1:0: bind: operation not permitted`，已知环境限制），随 verify-quick 交固定阶段

## 10. 架构审查回执处置（code_review 执行 13 → development 执行 14）

回执：候选 `5872d3df`、基线 `f5e082d`、47 变更路径、静态规则 0 违规（archcheck 退出码 0）、baseline findings 0、模型 findings 1（regressions=1，exit 10 来源）、unresolved 0、advisories 0。报告：`harness-output/architecture-disposition.json`。

| finding（唯一） | 逐项核实 | 处置 |
|---|---|---|
| gateway_upstream_separation（C566–C572，证据 `internal/relay/server.go` 路由分支：schema>=3 分发控制台，schema<3 由 serveWeb 改为 404） | ① 审查理由**自身结论**即 "the diff shows no new boundary leak between the gateway and upstream adapters, so this is not reportable here"——该检查针对网关/上游适配器边界，证据却是控制台资产路由，未触边界；与执行 10 同类自反 finding。② 路由变更是设计行为：旧设计删除清单（a36f9e33/design.md「删除」节）整体移除旧原生控制台，`serveWeb` 已删除，schema<3 分支必须改。③ 新行为（schema 2 兼容安装保留 API、浏览器入口 404 直至显式升级）有持久回归 `TestConsoleUnavailableBeforeSchemaThree`（console_assets_test.go:163）与 `TestConsoleServesOnlyReactAssets`（:115）锁定。④ serve 命令在 schema≠4 时拒绝启动（main.go:148），404 为库内使用的纵深防御。⑤ 主干原本就是「双 UI 二路分支」，候选拿掉 legacy 路径属设计内收敛，非新问题类 | 无需改代码；本次仅清理下述遗留文件 |

### 本次唯一改动

- 删除 `internal/relay/web/workspace.css`（git rm）：设计删除清单（6 文件）中唯一仍留在工作树的遗留。该文件已不被 embed（`all:web/dist`）、不被任何产品源引用（仅旧 run 文档与 404 URL 断言提及）。删除后 `internal/relay/web/` 仅含 `dist/`，与设计一致。无用户可见变化（文件从未被嵌入或下发），不产生新前后截图。

### 本次已执行验证（原生沙箱，GOCACHE=工作区 .cache/go-build）

- `go build ./...`、`go vet ./internal/relay/... ./cmd/...`、`gofmt -l`：干净
- 聚焦 Go 测试（无监听）：`TestConsoleServesOnlyReactAssets`、`TestConsoleUnavailableBeforeSchemaThree`、`TestConsoleAssetsMatchSources`、`TestConsoleIndexCSP` 全 ok
- `make architecture-check`：**conformant**，快照不变（`d5501dfc`，与被审候选一致）
- 待固定阶段：`make verify-quick`（增量范围）；无新工具范围缺口

## 11. QA D-QA-1 处置（qa 执行 17 → development 执行 18）：列表页本地搜索对等修复

QA 独立验收结论 No-Go，P1（AC1）：React 控制台除模型页外全部列表页缺失原生工作台「搜索当前列表」。逐项核实成立：原生基线（main `f5e082d`）`table(columns,values,filtered=false)` 默认启用搜索且 13 处调用均未传 `filtered`（grep 取证：函数签名外 0 处）；候选 `web/src/features/*` 11 处 `<DataTable filtered>` 显式禁用（billing×2、keys、overview×2、records、services、tenants×3、usage），仅 models.tsx 在上轮 §2.4 修复。另核实同根因第 12 处：原生 `limitSummary` 的表格调用同样未禁用搜索，`shared/ui.tsx` LimitSummary 却传了 `filtered`（详情弹窗内限额表），一并修复。

| QA 要求 | 处置 |
|---|---|
| 1) 原生启用搜索的页面移除 `filtered` | 11 处页面调用 + `shared/ui.tsx` LimitSummary 1 处全部移除；`ui.tsx:111` 的内部递归 `filtered` 是搜索实现本身，保留。纯 prop 变更，DataTable 已实现同语义 |
| 2) Keys 页真实浏览器断言（过滤+清空恢复，对齐旧 workspace.test.mjs:407） | `tests/browser/console.mjs` 新增 `key-search` 阶段（rotate 后仍在 API Keys 页）：填「没有此Key」→ 空态文案 + 0 行；填 `Application <width>` → 1 行且为正确应用列；清空 → 行恢复。跨组（25 行分页）语义仍由 `table.test.tsx:31` 组件层锁定 |
| 3) 修正 §4.1 映射行 | 已改：组件级 ≠ 页面级承接，注明 `filtered` 曾显式禁用页面级搜索 |
| 4) console-build 重建 dist | 见下方验证；`TestConsoleAssetsMatchSources` 摘要门禁随之刷新 |
| 5) 重跑固定回归 → 架构审查 → QA 复核 | 本节点只交 `tests` 固定阶段 verify-quick（含三视口 console 旅程，将执行新 `key-search` 断言）；架构审查与 QA 红转绿复核由流程后续节点执行 |

本轮无模型/文案变化以外的行为改动：搜索为纯客户端过滤（`JSON.stringify` 包含匹配，不出 invent 服务未返回的行），与原生 `workspace.js` 逐字对齐。

### 本轮已执行验证（原生沙箱，GOCACHE=工作区 .cache/go-build）

- `make console-build`：通过（dist 摘要与 asset-manifest 随源码刷新）
- `tsc --noEmit` + `vitest run`：46/46；`node --test tests/browser/*.test.mjs`：70/70
- `go build ./...`、`go vet ./internal/relay/... ./cmd/...`、`gofmt -l`：干净；聚焦 Go：`TestConsoleAssetsMatchSources`（新摘要一致）ok
- 浏览器工具真实服务复验：三视口 console 旅程 passed（exit 0，1280/1440/390），含新 `key-search` 阶段；修复后同场景截图 `development/evidence/fixed-console-{1440,390}.png`（Keys 页搜索框在位），对照 QA 缺陷态同旅程同场景截图 `qa/evidence/qa-console-{1440,390}.png`（无搜索框）
- 待固定阶段：`make verify-quick`（增量范围，含 quick-go-test/browser-quick）

## 12. 架构审查回执处置（code_review 执行 20 → development 执行 21）

回执：候选 `d6e74dbe`、基线 `f5e082d`、47 变更路径、静态规则 0 违规（archcheck 退出码 0，`make architecture-check` 本轮复跑仍 conformant，快照 `c5f57c87` 与被审候选一致）、baseline findings 0、模型 findings 5（exit 10 来源）、unresolved 0、advisories 0、本轮已批批次 1/1。报告：`harness-output/architecture-disposition.json`、`harness-output/architecture/latest-report.json`。

逐项对照主干基线 `f5e082d`（取证命令：`git show f5e082d:internal/relay/web/workspace.js`、`grep -rn "from '\.\./" web/src/shared/`、`git check-ignore internal/relay/web/dist`）。**5 条均非本次引入或加重**：3 条是把主干既有行为对等移植后按新文件行再次描述，1 条与执行 10 已处置主题重合且整改仍保留，1 条前提失实。零产品代码改动，仅追加本节记录。

| finding | 逐项核实 | 处置 |
|---|---|---|
| business_rule_ownership（C6539/C6296：LimitsPage 每 Key「调整Key限额」按钮调 limitsEditor） | 主干 workspace.js:266 同一行即有两处调用点：`mainAction('调整租户限额',()=>limitsEditor(tenantPath('limits'),tenantLimits.limits))` 与 `card.append(button('调整Key限额',()=>limitsEditor(tenantPath('keys')+'/'+key.id+'/limits',value.limits)))`。候选结构不变：limit 构造与 PUT 规则仍在 `editors.tsx:244` 单一 limitsEditor 内（一处所有权），limits.tsx:11/:42 仅是同主干同数的两处调用点。finding 前提「duplicating the limit-body construction and PUT rule at another call site」不成立——构造/PUT 未被复制，调用点数与主干差为 0 | 对等移植，保留。移除按钮将破坏 AC1 对等与 QA 已通过旅程 |
| frontend_features（limits 角色分支进 feature loader） | finding 文本自认「On main this developer/tenant authorization branching lived in the same console script」。主干 workspace.js:266 `if(role()!=='developer'){const tenantLimits=await api(tenantPath('limits'));...}` 与候选 limits.tsx:20 `if (role === 'developer') return { tenantLimits: null, keys: values }` 为同一条件、同一控制台 UI 层；服务端仍是执行点（Key 列表由服务端按分配收窄，limits.tsx:15-17 注释）。placement 从全局脚本改为 feature hook 正是设计强制的 React 模块化（design.md AC1） | 非新增，保留 |
| module_responsibilities（shared 同时携带传输与会话/壳状态契约） | 取证：`web/src/shared/` 零条 `../`（app/features）导入，shared/api.ts=纯传输（ApiClient），context.ts 仅接口声明+React context，值由 app 组装——`shared 不得引用 app/features`（console-architecture.md:36）满足。主干为传输+会话+壳全部在单个 workspace.js 全局作用域，耦合面严格更大。执行 10 同主题已处置（§9 行 1），其可收窄缺陷（handoff 密钥广播）已在执行 11 修正且本 finding 未再出现 | 耦合较主干收敛，保留 |
| frontend_features（editors.tsx 跨 feature 共享编辑器） | 主干全部编辑器与十页同在单个 workspace.js；候选拆 10 页模块+1 编辑器声明模块，模块归属目录级（architecture.json console-features），无「每页一文件」契约。各编辑器调用页集合与主干一致（billing→priceEditor、keys→keyEditor、limits→limitsEditor、models→4 个、records→exportData/requestDetail、services→serviceEditor、usage→exportData、playground→requestDetail）。按页拆分将迫使 keyEditor（需 catalog）与 priceEditor（需 models 列表）跨 feature 互引，更差。执行 10 同主题已处置（§9 行 3） | 较主干更细或同级，保留 |
| testability（vite.config.ts 合并构建与测试配置；outDir 指向嵌入目录） | 前提失实：`internal/relay/web/dist/` 被 .gitignore:34-35 忽略（`git check-ignore` 确认），构建产物非仓库跟踪对象；跟踪的 Go embed 目录由 `TestConsoleAssetsMatchSources` 摘要门禁锁定 dist==sources。主干本无控制台构建/测试配置（finding 自认），React 生产构建嵌入+组件测试正是本需求 AC4 设计授权产物；vitest 经 `vitest/config` 同文件读取是官方惯用法，`test` 块从不触发 build（构建仅由 `make console-build` 驱动） | 前提失实+设计授权文件，保留 |

### 本轮改动与验证

- 产品代码零改动（工作树与被审候选一致，快照 `c5f57c87`）；仅追加本节。
- `make architecture-check`：conformant（本轮复跑取证）。
- 既有已通过固定回归继续有效：执行 19 回执 exit 0（quick-go-test + 三视口 console 旅程，含 key-search 断言，source_unchanged=true）。
- 待固定阶段：`make verify-quick`（增量范围）例行复验后交架构审查复验；5 条 findings 的本表处置与基线证据供审查与独立 QA 直接引用，无新工具范围缺口，无新前后截图（无用户可见变化）。

## 13. 架构审查回执处置（code_review 执行 23 → development 执行 24）

回执：候选 `e19ef110`（源快照 `c5f57c87`，与执行 19 已通过回归及执行 21 被审候选逐字节一致，source_unchanged=true）、基线 `f5e082d`、47 变更路径、静态规则 0 违规（archcheck 退出码 0）、baseline findings 0、模型 findings 2（exit 10 来源，单批 1/1 完成，reviewer deepseek-flash）、unresolved 0、advisories 0。报告：`harness-output/architecture-disposition.json`、`harness-output/architecture/latest-report.json`。

逐项取证命令：`grep -rEn "from '(\.\./)+(app|main)" web/src/features web/src/shared`（0 条）；`grep -rEn "from '(\.\./)+(app|features)" web/src/shared`（0 条）；`grep -rEhn "from '" web/src/features | 非shared 目标`（仅 `./editors` 8 条=console-features 模块内互引 + `react` 2 条=外部包）；`grep -cE "from '\.\./features/" web/src/app/App.tsx`（10，shell 组合全部页面）；`git show f5e082d:internal/relay/web/workspace.js`（主干全局状态）；`grep -rn "\.logout\|logout()" web/src/features web/src/shared | grep -v context.ts`（0 条）。`make architecture-check` 本轮复跑 conformant（快照 `c5f57c87` 与被审候选一致）。**2 条均非本次引入或加重**，是 §12 第 3/4 行（module_respondibilities/frontend_features「shared 携带会话契约」「跨页编辑器」）同一主题在新检查名下的再次描述；零产品代码改动，仅追加本节。

| finding | 逐项核实 | 处置 |
|---|---|---|
| frontend_features（C33-C39/C21-C23：features 经 shared 的 ConsoleContext 触达壳状态，声明 allow-list「未表达」此耦合） | 前提失实：architecture.json 自身的 review_checks.frontend_features 原文即「features may only import shared, shared must not import app or features, and the shell composes routes」——features 经 shared/context.ts 消费壳状态正是该声明的字面内容，allow-list 恰好表达了它。取证：features→app/main 0 条、shared→app/features 0 条、features 仅导入 `../shared`+`./editors`（同模块）+`react`（外部包）、App.tsx 组合 10 个 feature 页。静态检查 0 违规、本地 conformant。主干无任何模块边界（单文件全局作用域），耦合面严格更大。「要求更窄 feature 自有接口」超出声明检查文本，与 §12 行 3/4 同主题 | 声明与代码一致，保留 |
| state_ownership（C4799-C5188/C6381：一个 ConsoleContextValue 同时承载会话/路由/租户/筛选/弹窗栈/交接；pageKey 任一变化强制重挂载；主干无 React shell 故为「新增」） | 检查定义（.harness/archcheck review.py:15）要求「显式所有者；无关能力不依赖同一共享可变对象」。主干 workspace.js:15 本就有同一个全局可变 `state={user,csrf,tenant,tenants,page,epoch,controllers,busy,call,invitation,filters,pageNumber}`——能力集合与 ConsoleContextValue 逐项对应（csrf↔csrf、tenant↔tenant、page↔page、filters↔filters、pageNumber↔pageNumber），且全局 notice/detail/edit（:37/:95/:102）对所有页面渲染器可见：`detail` 自身改 `state.filters`/`state.pageNumber` 并调 `navigate`（弹窗驱动路由，即 finding 归给候选的同一形态），单文件 297 行 67 处 `state.` 零边界。候选为设计 AC1 对等迁移的同一控制台会话对象，但所有权从隐式（文件级全局）变为显式（typed 接口 context.ts:56-90、shell 单一构造点 App.tsx、交接密钥不再广播 context.ts:84-87=执行 11 修正、导入方向由 archcheck 机器校验）——共享能力集合未扩大，耦合收敛。pageKey 重挂载对应主干 renderPage 随 state 变更全页重绘（workspace.js:240），是 AC1 行为对等要求而非新增耦合。证据行 `logout: async () => {}` 为占位对象，同一同步函数体内 App.tsx:398-413 即以真实实现覆盖后才进入渲染：POST /admin/api/logout+CSRF 与主干 workspace.js:292 逐字对等；且 features/shared 中 0 处消费 context.logout（H=0），壳自身按钮 App.tsx:531 直调真实函数，无缺陷路径。拆分 context 属无声明违规下的重设计，引入 AC1 对等风险，非必要修正 | 主干既有形态的显式化收敛，保留 |

### 本轮改动与验证

- 产品代码零改动（源快照仍 `c5f57c87`，与执行 19 已通过固定回归及执行 21/23 被审候选一致）；仅追加本节。
- `make architecture-check`：conformant（本轮复跑取证，报告 harness-output/architecture/fcd4ff19…/report.json）。
- 导入方向与 logout 覆盖时序取证见上表命令，全部可复现。
- 既有已通过固定回归继续有效：执行 22 回执 exit 0（mode=reused，original_seq=19，incremental，source_unchanged=true）。
- 待固定阶段：`make verify-quick`（增量范围）例行复验后交架构审查复验，请审查引用 §12/§13 处置表与基线证据；再回 QA 做原层复核。无用户可见变化，无新前后截图；无新工具范围缺口，真实供应商联调仍范围外。
