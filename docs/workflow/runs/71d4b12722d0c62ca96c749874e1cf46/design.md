# Issue #110 接续：整合设计（沿用确认 + D1–D5 修订）

- Run：`71d4b12722d0c62ca96c749874e1cf46`；节点 design；日期 2026-12-01
- 当前基线：main `f5e082d517ffa0e4e82dd6d6ee27d56e6e26becf`
- 候选：`refs/handoff/issue-110`（`9cfde2dc424d4e88b069b7de24a69d9de8831e4f`，历史基线 `70a4f55b…`），112 个变更路径，+10905/−4546
- 前序需求：本 Run `requirements.md`（Ready for Design，AC1–AC6 沿用并标注本期解释，差距 D1–D5）
- 状态：**Design Ready for Development**。本节点只做整合设计，不实现、不改 `architecture.json`、不运行产品验证、不声明任何 AC 通过。

## 1. 沿用确认

旧 Run `a36f9e33841e22a031736b28400599f2` 的设计文档**全部沿用**，可从 `refs/handoff/issue-110:docs/workflow/runs/a36f9e33841e22a031736b28400599f2/` 读取。逐份结论：

| 旧文档 | 沿用结论 | 本期修订 |
|---|---|---|
| `design.md` | 目标与稳定不变量、React 模块边界（shell/features/shared/build 及依赖方向）、hash 路由与会话规则、租户失效链、账单双路径、对话框/秘密/未知结果契约、嵌入构建与摘要红灯、实施顺序——**全部沿用** | 不变量 3"schema 3 不变"→"以 schema 4 为准，不再新增 schema 变更"；§2 现状核对以当前 main 为准（见本文第 2 节）；§6 旧资源删除清单追加 `workspace-favorites.js`；§7.3 `architecture.json` 目标由候选自带，见本文第 5 节 |
| `console-parity.md` | 全局交互 12 项与十页矩阵**沿用为最低对等基线** | 模型页（§2.2）补收藏/仅看收藏/空态；全局交互补 D3 四项；测试映射表补 `workspace-favorites.js`、`workspace.test.mjs` 处置（本文第 3 节） |
| `sqlite-lifecycle.md` | 坐标模型、路径/权限/锁/原子发布/六命令矩阵——**全部沿用** | 所有"schema 3"目标改为 schema 4；升级链与命令门禁按当前 main 实际（本文第 4 节） |
| `verification-plan.md` | 固定入口、隔离、证据边界——**沿用** | 入口角色更新为三者：全量 `make verify`（唯一门槛）、`make verify-quick`（聚焦诊断）、`browser_recheck`（失败后宿主复跑）；迁移断言以 schema 4 为准（本文第 6 节） |
| `development.md` | 复用流程与核对步骤沿用 | 冲突面按当前基线实测清单执行（本文第 7 节） |

旧设计的实质架构决策（React 嵌入单二进制、hash 路由无 SPA 回退、账单 ID 权威路径、`SQLITE_PATH` 与 `--data-dir` 互斥、锁绑数据库文件、原子发布、锁定依赖、唯一门禁）**无一因 D1–D5 失效**，不重开方案比较。

## 2. 现状核对修订（设计依据的当前 main 事实）

| 事实 | 证据（当前 main `f5e082d`） |
|---|---|
| schema 当前版本为 4：`InitConsole` 直接建 schema 4；`upgrade` 链 1/2→3→4，含 `validateFavorites` 与"favorites migration failed; source retained"；`serve` 要求 `store.Schema == 4`；HTTP 层 `ServeHTTP` 在 `Schema >= 3` 提供控制台；`deployment-contract` 为 `init_schema:4, serve_schemas:[4], upgrade_from:[1,2,3], backup/restore_schemas:[1,2,3,4]` | `internal/relay/store.go:107-114`、`internal/relay/upgrade.go:89-95,189-195`、`cmd/model-relay/main.go:46,108`、`internal/relay/console.go:153` |
| 收藏 API：`model-favorites` GET（按当前用户、按可见目录过滤）/PUT/DELETE，失败 503；`model_favorites` 表仅存在于 schema 4 | `internal/relay/console_api.go:82-83,434-470` |
| 收藏前端：原生工作台由 `workspace-favorites.js`（43 行）+ `workspace.html` 引用实现；收藏旅程断言读 200、空态、PUT 在途按钮禁用、`aria-pressed` | `internal/relay/web/workspace-favorites.js`、`tests/browser/console.mjs:272-296` |
| D3 交互：窄屏菜单提示、侧栏当前页竖线、关闭详情/刷新/退出/已收藏悬停反馈、退出按钮配色 | `18ce22d`、`f586533`、`a4f802d`、`ff8594b`、`04ec074`、`325288f` |
| 验证入口：`Makefile` 有 `verify`、`verify-gates`、`verify-quick`（`quick-go-test` + `frontend-test` + `browser-quick`）、`browser-recheck-gate`；`workspace.test.mjs` 当前 837 行（requirements 中"211 行"以实际为准） | `Makefile:7-67`、`tests/browser/workspace.test.mjs` |
| 合并冲突面实测：16 条内容冲突 + 2 条 modify/delete（`workspace.html`、`workspace.js`），与 requirements §2 清单一致；`architecture.json` 与 `docs/engineering/{console-architecture,sqlite-lifecycle}.md` 由候选携带且**无冲突自动合并** | `git merge-tree --write-tree f5e082d refs/handoff/issue-110` |

## 3. 对等矩阵补充（AC1 解释）

对等基线是**当前 main 的原生工作台**。在旧 `console-parity.md` 之上追加：

### 3.1 模型页 `#/models` 增补（D2）

| 能力 | 现行行为（main） | React 迁移要求 |
|---|---|---|
| 收藏读取 | 进入模型页 `GET /admin/api/model-favorites` 按当前用户返回别名集合 | 同 API；读取失败按既有忙/失败语义展示，不阻塞模型列表主体 |
| 收藏切换 | 每行"收藏"/"已收藏"按钮，`aria-pressed` 反映状态；PUT/DELETE 在途期间按钮禁用，完成后恢复 | 同；在途禁用与 `aria-pressed` 断言必须保留 |
| 仅看收藏 | 过滤开关只显示已收藏模型 | 同；与既有筛选/分页交互一致 |
| 收藏空态 | 仅看收藏且无收藏时显示"暂无收藏模型" | 同文案 |
| 悬停反馈 | 收藏/已收藏按钮有明确悬停反馈（`04ec074`） | 同；属 D3 视觉对等 |
| 维度说明 | 收藏按用户，不属于租户范围；切租户不清空收藏本身 | React 侧同；收藏状态不进入租户失效链的清除集合 |

### 3.2 全局交互增补（D3）

| 能力 | 现行行为（main） | React 迁移要求 |
|---|---|---|
| 窄屏菜单提示 | 390px 下侧栏已展开时菜单按钮有明确提示（`18ce22d`） | 同；`console.mjs` 既有断言保留 |
| 侧栏当前页标记 | 竖线标出当前页，与 `aria-current` 并存（`f586533`） | 同 |
| 悬停反馈 | 关闭详情、刷新、退出、已收藏按钮悬停有明确反馈（`a4f802d`、`ff8594b`、`04ec074`） | 同 |
| 退出按钮 | 配色与原退出交互（`325288f`） | 同 |

### 3.3 旧文件与测试处置（更新旧设计 §6 删除清单与对等矩阵 §3）

- **删除**清单追加 `internal/relay/web/workspace-favorites.js`：其收藏读取/切换/过滤逻辑由 React 模型页 feature 承接，无独立保留价值。
- `tests/browser/workspace.test.mjs`（837 行，断言 `workspace.js` 源码与行为）：随旧工作台退役整体处置——其中语义仍有效的断言迁移为 `web/tests/*` 组件测试或真实浏览器断言，逐条列出旧断言、替代与原因交独立 QA；不得以"换框架"为由直接删除而不给映射。研发在 `development.md`/提交说明中记录该映射表。
- `tests/browser/console.mjs` 收藏旅程（`favorites-read/empty/inflight` 等 stage）在 React 实现下**必须原样通过**，选择器若因 DOM 变化微调需记录理由，语义不得弱化。

## 4. SQLite/升级对齐 schema 4（AC2 解释）

候选的 `Location`/`ResolveLocation` 坐标层、路径拒绝规则、权限收紧、双锁兼容、原子发布、六命令矩阵**全部沿用**；与 schema 相关的目标值以当前 main 为准修订：

| 项 | 旧设计表述 | 本期目标 |
|---|---|---|
| `init` 建库版本 | "完整建 schema 3" | 建 **schema 4**（`InitConsole` 现状） |
| `serve` 前置 | "schema 必须为 3" | `store.Schema == 4`，错误信息沿用现状"explicit upgrade … required" |
| `upgrade` 链 | 1/2→3 | 1/2→3→4，含 3→4 收藏迁移；失败报 "favorites migration failed; source retained"；`upgrade_from:[1,2,3]` |
| `backup`/`restore` 接受版本 | 1/2/3 | 1/2/3/4 |
| HTTP 控制台门禁 | "schema 3 提供 React 外壳，1/2 返回 404" | `Schema >= 3` 提供 React 外壳，1/2 返回 404（采用 main 现有门槛，不收紧） |
| `deployment-contract` | 附加 `storage.sqlite_path: true` | 沿用；其余字段以 main 现状为准，附加字段不改变 `contract_version` |

合并方式（候选 × main 在这些文件的交集）：

- `internal/relay/store.go`/`upgrade.go`：候选加入坐标解析与 `SQLITE_PATH` 接入；main 加入 schema 4 与收藏迁移。两者正交，**schema 常数、迁移函数、校验（`validateFavorites`）以 main 为准**，坐标与锁定逻辑以候选为准。
- `cmd/model-relay/main.go`：六命令改为走 `ResolveLocation`；`serve` 的 `Schema != 4` 检查、`deployment-contract` 的 schema 字段保持 main 现状，仅追加 `sqlite_path` 只读字段。
- `internal/relay/web.go`/`server.go`/`console.go`：候选的嵌入资产服务与外壳路由替换原生 `workspace.*` 服务；main 的 `>= 3` 门槛与 `workspace-favorites.js` 资产条目随旧文件删除而移除。
- 已知边界：schema 3 兼容安装（仅迁移测试夹具）无 `model_favorites` 表，收藏 API 返回 503。React 模型页在收藏读取失败时按既有失败语义降级展示，不得让模型列表整体不可用；schema 3 夹具旅程不要求收藏可用。

## 5. `architecture.json` 处置

- 当前工作区（main）的 `architecture.json` 与 main 现状一致，**本设计节点不修改**：`source_roots` 必须指向实际存在目录，`web/` 尚未落地。
- 候选自带的 `architecture.json` 更新（新增 `web` source root、`console-shell/shared/features/build` 四模块、exclude 前端测试、documents 追加 `console-architecture.md`/`sqlite-lifecycle.md`）与 main **无冲突**，随整合自动进入；研发落地 `web/` 后立即运行 `make architecture-check`。
- `review_checks` 保留现有四项；`frontend_features` 语义按旧设计 §7.3 更新为 React 边界表述，其余三项不动。

## 6. 验证计划对齐（AC4/AC6 解释）

三者角色：

| 入口 | 角色 | 本期规则 |
|---|---|---|
| `make verify`（全量） | **唯一通过门槛** | 整合完成后在同一候选重新执行；旧 Run 的回执不作为本候选证据；退出 0、无跳过、无弱化 |
| `make verify-quick` | 聚焦诊断 | 供研发快速反馈（quick-go-test + frontend-test + browser-quick）；不计为通过 |
| `browser_recheck`（Host browser recheck） | 失败复跑 | 固定阶段控制台浏览器失败后，按回执视口在隔离检出复跑；结果为诊断证据，仍回正常门禁与独立 QA |

- 新增断言（收藏旅程、窄屏菜单、侧栏标记、悬停反馈）不得回退；`verify-quick`/`browser-quick` 的存在不得成为跳过全量的理由。
- 本环境（原生沙箱）不能绑定 `quick-go-test`/`browser-quick` 所需监听端口，这些检查按项目规则交固定阶段执行，本节点与研发均不以沙箱结果充当通过。
- 迁移断言以 schema 4 为准：schema 2/3 夹具升级后须到达 schema 4 并由 React 旅程验证；收藏迁移失败保留源数据须有用例覆盖。

## 7. 冲突解决原则（交研发逐文件执行）

实测冲突面 16 条内容冲突 + 2 条 modify/delete。总原则：**不整体覆盖新版 main**；主干 D1–D5 新增行为必须保留或由 React 对等承接；逐文件处理而非整文件选边。

| 文件 | 处理原则 |
|---|---|
| `Makefile` | 保留 main 的 `verify-quick`/`quick-go-test`/`browser-quick`/`browser-recheck-gate` 目标；并入候选的 `console-build`/`console-deps`/`console-test` 及 `verify-gates` 中的构建嵌入顺序 |
| `README.md`、`docs/local-deployment.md` | 文档语义合并：`SQLITE_PATH` 六命令 + React 控制台说明；保留 main 新增章节 |
| `cmd/model-relay/main.go` | 六命令接入 `ResolveLocation`；schema 门禁与 `deployment-contract` 按第 4 节 |
| `cmd/model-relay/deployment_test.go` | 契约断言合并：main 的 schema 4 字段 + 候选的 `sqlite_path` 字段 |
| `internal/relay/{store,upgrade,backup}.go` | schema 4/迁移/校验以 main 为准；坐标、锁、原子发布以候选为准 |
| `internal/relay/{server,web}.go`、`console.go` | 嵌入 React 外壳与资产服务替换原生页面服务；`>= 3` 门槛保留；`workspace-favorites.js` 资产条目随文件删除移除 |
| `internal/relay/web/workspace.html`、`workspace.js`（modify/delete） | 接受候选删除；其上 main 新增的收藏与 D3 行为由第 3 节 React 对等承接 |
| `tests/browser/{console.go,console.mjs,main.go}` | 保留 main 的收藏旅程、诊断上下文、视口重跑；并入候选对 React 旅程与资产拦截的改造（选择器更新须记录） |
| `tests/browser/workspace.test.mjs` | 按 3.3 处置：逐条映射后退役或改写 |
| `tests/verify/main_test.go` | 合并：main 的 quick/recheck 相关断言 + 候选的构建摘要/嵌入断言 |

`cmd/model-relay/main_test.go`、`docs/engineering/*`、`architecture.json` 等无冲突项自动合并，研发仍须在整合后全量复核。

## 8. 设计引入的验证风险（在旧设计 §9 之上追加）

| 风险 | 处置 |
|---|---|
| 冲突解决误删主干行为（收藏、D3、诊断上下文） | 合并后对照 requirements §2 D1–D5 逐条回归；`console.mjs` 收藏与窄屏断言全量通过是硬证据 |
| schema 3 夹具 + React 外壳下收藏 503 的降级展示未覆盖 | 研发补收藏读取失败的组件测试；迁移夹具旅程不依赖收藏 |
| `workspace.test.mjs` 837 行断言映射遗漏导致静默弱化 | 3.3 映射表交独立 QA 逐项判定；无映射不得删除 |
| 旧 Run 证据被误当本候选通过 | 本候选必须重跑全量 `make verify`；沙箱不可监听，固定阶段执行 |
| `deployment_test.go` 合并后契约字段自相矛盾 | 合并后以 `deployment-contract` 实测输出比对断言 |

## 9. 交研发

1. 按第 7 节原则将候选 112 路径整合到当前工作树；优先复用候选已实装的 React 与 SQLite 代码，保留主干收藏/诊断/浏览器用例。
2. React 模型页补第 3.1 收藏对等；全局补第 3.2 D3 交互；`workspace-favorites.js` 删除、`workspace.test.mjs` 按 3.3 映射处置。
3. SQLite/升级按第 4 节对齐 schema 4 与现有门禁；`architecture.json` 随 `web/` 落地由候选版本承接并运行 `make architecture-check`。
4. 整合完成后交固定阶段跑全量 `make verify`；`verify-quick`/recheck 仅作诊断；用户可见变化在同一场景交前后图。
5. 本设计未实现代码、未运行验证、未声明任何 AC 通过；旧 AC1–AC6 编号与验收口径以 requirements.md 第 3 节为准。
