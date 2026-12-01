# Issue #110 接续：需求与验收标准（沿用确认 + 与当前 main 的差距）

- Run：`71d4b12722d0c62ca96c749874e1cf46`；节点 requirements；日期 2026-12-01
- 当前基线：main `f5e082d517ffa0e4e82dd6d6ee27d56e6e26becf`
- 沿用来源：旧 Run `a36f9e33841e22a031736b28400599f2` 的 `requirements.md`（Ready for Design，AC1–AC6）、`design.md`、`console-parity.md`、`sqlite-lifecycle.md`、`verification-plan.md`、`development.md`，均存于本工作区 Git 对象 `refs/handoff/issue-110`（`9cfde2dc424d4e88b069b7de24a69d9de8831e4f`，历史基线 `70a4f55b…`）下 `docs/workflow/runs/a36f9e33841e22a031736b28400599f2/`
- 结论：**Ready for Design**。本节点只做沿用确认与差距核对，不重新调研、不实现、不运行验证、不声明任何 AC 通过。

## 1. 沿用确认

旧需求的目标、范围、业务规则 1–8 与验收标准 AC1–AC6 **全部沿用，不重新打开**。要点复述：

- React + TypeScript 覆盖现有控制台十页与对话框，Go 二进制在 `/admin/` 提供唯一正式入口；Node 只用于构建和测试。
- `SQLITE_PATH` 对 `init/serve/upgrade/backup/restore/reset-password` 六命令一致生效，含路径合法性、权限、锁、升级先备份与失败保留源数据、重启守恒。
- 简体中文；测试只用临时库、随机端口、隔离账号与明确标注的受控上游。
- 不在本期：真实供应商联调、#80 代理出口、支付、外部身份、合并与部署（平台 Connector 负责）。

本期工作性质是**整合**：把旧候选（112 个变更路径）合到当前 main，优先复用已实装的 React 与 SQLite 代码，保留主干后来合入的功能与回归。不重做需求与设计。

## 2. 与当前 main 的差距（需求层面的事实更新）

旧候选基于 main `70a4f55b`；此后主干合入约 26 个提交。影响验收解释的产品与验证变化：

| # | 差距 | 证据（当前 main） | 对验收的影响 |
|---|---|---|---|
| D1 | **数据库 schema 已从 3 升到 4**：新增 `model_favorites` 表，`upgrade` 增加 3→4 迁移（失败报 "favorites migration failed; source retained"），新建安装直接为 schema 4，`serve`/proxy 门槛由 `== 3` 改为 `>= 3` | `internal/relay/store.go:107-114`、`internal/relay/upgrade.go`、`internal/relay/console.go` | 旧规则"schema 3 不变"更新为：**以当前 schema 4 为准，本任务不再引入新的 schema 变更**；AC2 的升级链须覆盖 3→4 收藏迁移与失败保留 |
| D2 | **模型收藏/仅看收藏**已上线：新 API `model-favorites`（GET/PUT/DELETE，按用户），模型页收藏按钮（`aria-pressed`、悬停反馈）、仅看收藏过滤与"暂无收藏模型"空态；浏览器旅程断言读收藏 200、过滤、写入在途行为 | `internal/relay/console_api.go`（modelFavorites）、`internal/relay/web/workspace-favorites.js`、`tests/browser/console.mjs` 收藏旅程 | AC1 对等基线**必须包含收藏功能**：React 模型页须实现收藏/仅看收藏/空态，既有收藏旅程断言不得弱化或删除 |
| D3 | 工作台交互小改进：窄屏菜单按钮提示侧栏已展开（390px）、侧栏竖线标出当前页、关闭详情/刷新/退出/已收藏按钮悬停反馈 | `18ce22d`、`f586533`、`a4f802d`、`ff8594b`、`04ec074` | AC1 对等矩阵逐条覆盖；这些是"必须保留的相邻行为" |
| D4 | 新增 Node 工作台组件测试 `tests/browser/workspace.test.mjs`（211 行）与聚焦检查入口；`Makefile` 新增 `make verify-quick`；固定阶段增加 **Host browser recheck**（`browser_recheck`，按回执视口复跑控制台旅程） | `tests/browser/workspace.test.mjs`、`Makefile`、`tests/verify/main.go` | AC4 解释更新：`make verify` 全量仍为最终门槛；`verify-quick`/recheck 是聚焦诊断入口，不替代全量；迁移/替换原生前工作台时，`workspace.test.mjs` 的处置（改写为 React 组件测试或删除）须有理由并交 QA |
| D5 | 浏览器旅程诊断上下文（失败序列化、视口重跑）与迁移回归更新到 schema 4 | `tests/browser/console.mjs`、`tests/browser/migration*.mjs/go` | AC4 证据沿用真实服务旅程；迁移断言以 schema 4 为准 |

其余差距为 harness/平台侧（Issue 入口、部署触发、文档），不触及产品验收。

合并冲突面（`git merge-tree f5e082d refs/handoff/issue-110`，base 为 `70a4f55b`）共 16 条内容冲突 + 2 条 modify/delete：`Makefile`、`README.md`、`cmd/model-relay/main.go`、`cmd/model-relay/deployment_test.go`、`internal/relay/{backup,server,store,upgrade,web}.go`、`tests/browser/{console.go,console.mjs,main.go,workspace.test.mjs}`、`tests/verify/main_test.go`；候选删除而主干修改的 `internal/relay/web/workspace.html`、`workspace.js`。冲突解决属研发职责，原则：**不整体覆盖新版 main**，主干新增行为（D1–D5）必须保留或由其 React 对等实现承接。

## 3. 验收标准（沿用原编号，标注本期解释）

| ID | 沿用内容 | 本期解释与新增条件 |
|---|---|---|
| AC1 React 对等 | 四入口返回 React 外壳；十页路由/对话框/空态/失败/忙对等；旧原生控制台不再由正式入口提供 | 对等基线为**当前 main** 的原生工作台：十页之外包含收藏/仅看收藏/空态（D2）与 D3 全部交互；既有 `console.mjs` 收藏旅程与悬停断言保留通过；旧 `workspace.*` 退役时同步处置 `workspace.test.mjs` |
| AC2 SQLite 生命周期 | `SQLITE_PATH` 六命令一致、路径/权限/锁规则、init 不覆盖、upgrade 先备份失败保留源、restore 不覆盖、重启守恒、serve 不自动初始化 | schema 以 4 为准；升级链覆盖 1/2→3→4 与 3→4 收藏迁移的失败保留；`serve` 拒绝条件按 `>= 3` 现状核对 |
| AC3 中文与测试隔离 | 简体 `zh-CN`；生产无测试种子/假供应商；测试全隔离 | 不变 |
| AC4 双屏旅程与固定回归 | 1280/390 完整旅程 + 1440 原回归；同一候选完整 `make verify` 退出 0、无跳过无弱化 | 全量 `make verify` 为唯一通过门槛；`verify-quick` 与 host recheck 仅作聚焦诊断，不记为通过；新增收藏/菜单/侧栏标记的浏览器断言不得回退 |
| AC5 当前租户账单与角色 | 账单列表按当前租户、详情/更正/导出按账单 ID 且服务端复核角色；切租户不串数据 | 不变；收藏为按用户维度，不影响租户账单契约 |
| AC6 构建、嵌入与架构 | 锁定依赖构建、`dist` 不提交、源码摘要不一致即红灯、架构检查含 `web` 边界、运行不需要 Node | 不变；`make architecture-check` 边界以当前 `architecture.json` 为准核对 |

不构成通过的标准沿用旧需求第 4 节末尾（组件/静态页不算、跳过浏览器不算、日志截断不算等），并补充：**以删除或弱化主干新增断言（收藏旅程、`workspace.test.mjs`、悬停/窄屏断言）换取通过，不构成通过**。

## 4. 未决问题

无需要用户决定的产品边界冲突。冲突解决方式、对等矩阵逐条映射、旧测试文件处置理由均属设计/研发职责，按既有授权自主决策并记录。

## 5. 交设计的输入

设计节点不重做设计，只输出**整合设计**：

1. 确认沿用旧 `design.md` 的架构（React 模块边界、hash 路由、租户失效链、SQLite 契约、嵌入构建），标注哪些结论因 D1–D5 需要修订。
2. 对等矩阵以当前 main 原生工作台为准，显式列入收藏/仅看收藏（D2）与 D3 交互，说明 `workspace-favorites.js`、`workspace.test.mjs` 的承接或退役方案及理由。
3. SQLite/升级设计对齐 schema 4 与 3→4 迁移（D1），核对候选的 `store/upgrade/web.go` 改动与主干 `>= 3` 门槛的合并方式。
4. 验证计划对齐当前验证入口：`verify-quick`（聚焦）、全量 `make verify`（门槛）、`browser_recheck`（失败后复跑）三者的角色；研发整合后须重新跑全量而非沿用旧 Run 回执。
5. 冲突解决原则交研发：16 条内容冲突逐文件处理，保留主干新增行为；modify/delete 的 `workspace.html/js` 由 React 对等实现承接后删除。

设计不实现代码、不运行产品验证、不声称 AC 通过。
