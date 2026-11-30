# 研发实现：模型收藏与「仅看收藏」（Issue #133，续交付）

日期：2026-11-30。性质：#132 同一候选的正式续交付；本节点不新增产品改动，将已全量验证候选接到本任务分支并复核证据链。完整实现说明见候选自带文档 `docs/workflow/runs/edff4e102c4ed9117234022bd38ca628/development/implementation.md`。

## 1. 候选接入方式

- 候选：`26dc12618deffa020f9588405f3197c565d120dc`（本仓 `codex/issue132-tested-candidate`），内容 = 基线 `08db89d` + 单提交（29 文件，+1023/−128）。
- 接入前本分支 HEAD 为 `08db89d2d23db811c3499f9a29e0e0e1381b2295`，与候选基线逐字节一致，与设计节点核对结论相符。
- 执行 `git merge --ff-only 26dc126`，快进后分支 HEAD 即精确候选本身，无拣选改写、无额外合并提交，保证本轮回归、架构审查、QA 与 PR 合入对象与已验证候选完全一致。
- 本分支在候选之上新增本 Run 文档（requirements.md / design.md / 本文件）；第 5 节审查修复为候选之上唯一产品改动。

## 2. 候选内容复核（对照 design.md 第 5 节验证风险）

1. **迁移链泛化**：`internal/relay/upgrade.go` `UpgradeConsole` → `upgradeTo(..., 4)`；链式分支 `from==1` → v2、`from<=2 && target>=3` → v3、`target>=4` → 建 `model_favorites` 并 `UPDATE meta SET version=4`，各步带校验；`store.Schema >= target` 返回 `already_current` 幂等。`TestModelFavoritesMigrationFromConsoleSchemas`、`TestExplicitUpgradeConservation` 等覆盖（交固定阶段执行）。
2. **外键级联**：`console_storage.go:46` `model_favorites(user_id REFERENCES users(id) ON DELETE CASCADE, alias REFERENCES models(alias) ON DELETE CASCADE, PRIMARY KEY(user_id,alias))`，主键即幂等边界。
3. **可见性求交**：`console_api.go` 收藏 GET/PUT 复用 `catalog` 可见性规则；`TestModelFavoritesScopeIsolationAndRevocation` 覆盖隔离与撤权后 404/不可见。
4. **契约同步**：`cmd/model-relay/main.go` deployment-contract `init_schema:4, serve_schemas:[4], upgrade_from:[1,2,3]`，与 `deployment_test.go` 单一事实一致；`tests/browser/migration-contract.test.mjs` 同步更新。
5. **连点双层防护**：前端在飞禁用（`tests/browser/console.mjs` favorites-inflight 断言 `isDisabled`）+ 服务端 `INSERT OR IGNORE` 主键幂等；`TestModelFavoritesContractAndIdempotency` 覆盖。
6. **重登保留**：`TestModelFavoritesRestart` 覆盖重启后保留；前端「仅看收藏」开关仅存内存、刷新重置，符合验收 3 允许项。

架构边界：全部改动落在 `relay` 与 `console` 既有模块及测试内，`architecture.json` 未变；存量与新增/加重问题由正式架构审查判定。

## 3. 本轮实际验证（研发环境）

| 检查 | 结果 |
| --- | --- |
| `git merge --ff-only 26dc126` 后 HEAD == 精确候选 | 通过 |
| `go build ./...`（沙箱可写 GOCACHE） | 通过 |
| `go vet ./...` | 通过 |
| `gofmt -l cmd internal tests` 无输出 | 通过 |
| `node --test tests/browser/workspace.test.mjs` | 46/46 通过（含 3 项收藏工作台用例：作用域与幂等接线、过滤先于 table 且写失败不伪装已保存、仅看收藏空状态与返回途径） |

环境限制：本沙箱不可绑定端口，`go test`（含真实 HTTP 集成）、`make quick-go-test`、`make browser-quick`、真实浏览器旅程及 `make verify` 全量按项目约定交固定测试阶段执行。

## 4. 固定回归状态

- `make verify` 全量已于本 Run 固定测试阶段（回执 seq 6，receipt `test-results/verification/20261130T133721Z-1307310010`）通过：go test（含 `console_favorites_test.go` 四项与升级链）、`console-real-go-ui` 1280px/390px、full-console 三档宽度、构建与部署契约，工作区 SHA256 `394cd927…`。
- 第 5 节审查修复改动前端资产与路由，需固定阶段重新执行回归（含真实服务旅程确认新脚本加载）。

## 5. 审查发现处理（review seq 9，候选 4b2f6aef）

审查回执：`harness-output/review.json`（exit 10，regressions=1，unresolved=6，baseline_model_incomplete=false），两份报告为 `harness-output/architecture/latest-report.json` 与 `harness-output/architecture-disposition.json`。逐项核对：

1. **唯一回归项（本轮加重，已修）**：「workspace.js 以全局 state 和单一 renderPage 承载全部控制台功能」（frontend_features，new_or_extended）。主干基线评审已有同主题发现（baseline 第 5 条「前端单文件页面函数与全局 state 兼管所有功能」），但本候选把 `favoritesOnly` 加进全局 `state` 并在 `renderPage` 模型分支内联收藏逻辑，被判定加重。修复：新增 `internal/relay/web/workspace-favorites.js` 功能模块，自有 `favoritesOnly` 状态与 `reset()` 清理，经 `workspaceFavorites` 窄接口（load/filter/toggle/toolbar/empty/active/reset）接入模型页；`workspace.js` 全局 `state` 与基线逐字节一致，`signedOut` 改调 `workspaceFavorites.reset()`；`web.go` 增加 `/admin/workspace-favorites.js` 路由，`workspace.html` 先载模块（IIFE 加载期无外部引用，消除 TDZ 风险）。行为不变，DOM 结构与接口路径不变。
2. **六项 unresolved（主干已有，本轮不处理）**：relay 单包职责集中、HTTP handler 直接编排 SQL/规则、routing 依赖 HTTP/SQL、Server 聚合可变状态、规则缺少独立验证接缝、architecture.json 粗粒度声明。均在基线模型评审（`harness-output/architecture-baseline.json`，5 条）中有对应发现，属 v0.1.0 既有集中式结构；按任务说明「只有新的测试或审查发现需要改动时才改产品」，整体包拆分超出本需求范围，留正式架构审查与后续里程碑判定。
3. **仍缺证据**：无（报告引用校验通过，规则扫描无违规）。

### 本轮改动文件

- 新增 `internal/relay/web/workspace-favorites.js`；修改 `internal/relay/web/workspace.js`（移除内联收藏逻辑与全局 favoritesOnly）、`internal/relay/web/workspace.html`（脚本引入）、`internal/relay/web.go`（资产路由）。
- `tests/browser/workspace.test.mjs`：3 项收藏用例改为经模块接口驱动（点击真实 toolbar 按钮翻转仅看收藏），新增全局 state 不再含 favoritesOnly、脚本载入顺序、登出 reset 接线的断言。

### 本轮验证（研发环境）

| 检查 | 结果 |
| --- | --- |
| `go build ./...` / `go vet` / `gofmt -l`（沙箱可写 GOCACHE） | 通过 |
| `node --test tests/browser/workspace.test.mjs` | 46/46 通过 |
| `node --test` readback / readability / save-lifecycle / journeys / console-visual / migration-contract | 4/4、20/20、8/8、25/25、13/13、8/8 通过 |

真实服务浏览器旅程（console-real-go-ui 收藏断言、console-faults 资产替换用例）与 `make verify` 全量仍按约定交固定回归阶段：本轮新增了一个静态资产路由，需宿主确认真实服务下两脚本加载无 pageerror。

## 6. 未决问题

无。

## 7. 审查发现处理（review seq 13，候选 685635eb）

审查回执：`harness-output/review.json` 与 code_review 执行 13 回执（exit 10，regressions=1，unresolved=4，baseline_model_incomplete=false，archcheck 规则 exit 1 无违规），两份报告为 `harness-output/architecture/latest-report.json` 与 `harness-output/architecture-disposition.json`。逐项核对：

1. **唯一回归项「工作台前端单文件集中全局状态、传输与所有页面业务」（frontend_features，new_or_extended）**：逐项比对后认定为**主干基线已有结构，非本轮引入或加重**：
   - 发现引用的 `workspace.js:15` 全局 `state` 与 `workspace.js:238` `renderPage` 在基线提交 `08db89d` 中逐字节存在（同文同行号），本轮 diff 不含这两行；
   - 两轮基线模型评审均含同主题发现（seq 9 基线第 5 条、seq 13 基线第 5 条「控制台前端缺少按功能拆分的业务 UI、交互状态与清理边界」），候选发现被判 new_or_extended 是措辞与证据锚点（新增 workspace-favorites.js:1）未匹配所致；
   - 本需求新增的收藏职责已按审查建议的模式落在 `workspace-favorites.js` 功能模块（自有状态、reset、窄接口），候选报告亦确认「除 workspaceFavorites 外」；
   - 处理经过：本轮曾尝试按建议对旧页面九个功能做整体模块化拆分，用户明确指示**旧页面的宽泛重构不属于本条需求**，已撤销该拆分并恢复执行 11 已验证候选（workspace.js 全局 state 与基线一致、收藏经窄接口接入）。存量单文件结构留正式架构审查与独立 QA 按既有基线判定。
2. **四项 unresolved（主干已有，本轮不处理）**：relay 单包混合 HTTP/SQL/规则、计费限额规则分散重复、网关与上游适配未分离、Server 集中承载可变状态。均在 seq 13 基线评审（`harness-output/architecture-baseline.json`）有对应发现，与第 5/6 节结论一致，留正式架构审查判定。
3. **仍缺证据**：无（报告引用校验通过，archcheck 规则扫描无违规）。

### 本轮改动文件

无产品代码净变更：恢复执行 11 候选（`internal/relay/web/workspace.js`、`workspace.html`、`workspace-favorites.js`、`internal/relay/web.go`、`tests/browser/workspace.test.mjs`），撤销拆分中新增的全部模块文件。

### 本轮验证（研发环境）

| 检查 | 结果 |
| --- | --- |
| `node --check` workspace.js / workspace-favorites.js | 通过 |
| `node --test tests/browser/workspace.test.mjs` | 46/46 通过 |
| `node --test` readback / readability / save-lifecycle / journeys | 57/57 通过 |
| `node --test` console-visual / migration-contract | 21/21 通过 |
| `gofmt -l internal/relay/` / `go vet` / `go build ./...`（沙箱可写 GOCACHE） | 通过 |

真实服务浏览器旅程与 `make verify` 全量按约定交固定回归阶段；工作区与 seq 12 全量通过时的候选（26dc126 + 第 5 节修复）一致，无新增资产路由。

## 8. 固定回归浏览器失败修复（tests seq 16，exit 2）

固定全量回归 seq 16（receipt `test-results/verification/20261130T152134Z-3841846805`）在 `console-real-go-ui` 的 `key-call-fields-1280` 阶段超时失败：快照 `call_invalid_controls:1`、`call_key_present:true`、`call_key_nonempty:true`，error_kind=timeout。

### 根因

对照基线 `08db89d` 与已验证候选 `26dc126` 逐行比对：两者 `workspace.js` 的调用测试表单均为 `label.htmlFor=message.id` 与 `streamLabel.htmlFor=streaming.id`（正确关联控件 id）。测试时工作区这两行被写成了 `label.htmlFor=message` 与 `streamLabel.htmlFor=streaming`——`htmlFor` 是 DOMString 反射属性，赋值为元素对象会被字符串化为 `[object HTMLTextAreaElement]` / `[object HTMLInputElement]`，label 与控件关联失效。`console.mjs:262` 的 `getByLabel('消息')` 因此定位不到控件超时；后续 `getByLabel('SSE流式')`（console.mjs:268-269）亦必失败。这是相对已通过候选的意外回归，非本需求行为变更。

### 修复

恢复 `label.htmlFor=message.id`、`streamLabel.htmlFor=streaming.id`（与基线及 26dc126 逐字节一致）。收藏功能模块（workspace-favorites.js）、路由、测试断言均无改动；`git diff` 相对 26dc126 现仅剩第 5 节收藏模块提取（含 `htmlFor` 的 hunk 已消失）。

### 本轮验证（研发环境）

| 检查 | 结果 |
| --- | --- |
| `node --check` workspace.js / workspace-favorites.js | 通过 |
| `node --test tests/browser/workspace.test.mjs` | 46/46 通过 |
| `node --test` readback / readability / save-lifecycle / journeys / console-visual / migration-contract | 78/78 通过 |
| `go vet ./...` / `go build ./...`（沙箱可写 GOCACHE） | 通过 |
| `gofmt -l internal/ cmd/ tests/` 无输出 | 通过 |

真实服务浏览器旅程（console-real-go-ui 1280px/390px 全程，含收藏断言与调用测试 label 定位）按项目约定交宿主浏览器复验执行；研发沙箱不可绑定端口、不安装浏览器。

### 未决问题

无。失败用例为 `console-real-go-ui`（宽度 1280，失败阶段 `key-call-fields-1280`），供宿主复验选用。

## 9. 宿主浏览器复验结果（browser_recheck seq 18，通过）

宿主复验回执：`BROWSER_RECHECK suite=console-real-go-ui width=1280 scope=diagnostic`，receipt `test-results/verification/20261130T154008Z-2523152549`，GATE_END exit=0，`source_unchanged=true`。

- `console-real-go-ui` 1280px（即 seq 16 失败视口）**通过**，含此前超时的 `key-call-fields-1280` 阶段（`getByLabel('消息')` / `getByLabel('SSE流式')` label 关联已恢复）；
- `console-editor-interruption` 1280px 通过；`console-faults` 1280px 五例全通过（含历史资产重建、issuance/rotation 丢失响应、双发 normal/SSE）；
- 复验在隔离私有候选检出上执行，前后源码证据 SHA256 一致（`c2415b70…`），确认修复未引入其他变更。

### 复验后研发环境复核

| 检查 | 结果 |
| --- | --- |
| `git diff internal/relay/web/workspace.js` 相对 26dc126 不含 `htmlFor` 行 | 通过（修复与候选逐字节一致，diff 仅剩第 5 节模块提取） |
| `node --check` workspace.js / workspace-favorites.js | 通过 |
| `node --test tests/browser/workspace.test.mjs` | 46/46 通过 |
| `node --test` readback / readability / save-lifecycle / journeys / console-visual / migration-contract | 78/78 通过 |
| `go vet ./...` / `go build ./...`（沙箱可写 GOCACHE） | 通过 |
| `gofmt -l internal cmd tests` 无输出 | 通过 |

诊断性复验仅覆盖 1280px 失败视口；按复验交接约定，现将候选提交正式全量回归（`make verify` 全量：go test 含收藏迁移/幂等/隔离/重启用例、console-real-go-ui 1280px 与 390px 全程、full-console 三档宽度、构建与部署契约）。

### 未决问题

无。候选内容 = 26dc126 + 第 5 节收藏模块提取（含第 8 节 htmlFor 修复，与候选逐字节一致）。

## 10. 架构审查发现处理（code_review seq 21 → review_feedback seq 22，候选 62b7e655）

正式全量回归（tests seq 20，exit 0）通过后，架构审查回执 exit_code=10：`regressions: 1`、`unresolved: 4`、`baseline_findings: 0`、`baseline_model_incomplete: false`，报告 `harness-output/architecture/latest-report.json` 与 `harness-output/architecture-disposition.json`。

### 逐项判定

| 发现 | disposition | 判定 |
| --- | --- | --- |
| `internal/relay` 包同时承载 HTTP 适配、SQL 持久化与计费/限额规则（billing.go / console_api.go） | unresolved | 主干存量问题。证据行（tenantBills、manageLimits 处理器内联 SQL）在基线 08db89d 已存在，非本轮新增或加重。按用户执行 15 指示「旧页面的宽泛重构不属于本条需求」，超出本需求边界，留交接记录。 |
| routing.go 直接依赖 net/http 与 database/sql（beginAttempt 持有请求对象） | unresolved | 主干存量问题。routing.go 未在本轮 diff 中，证据行为基线既有。不在本需求内处理。 |
| Server 聚合多域状态共享一把锁 | unresolved | 主干存量问题。server.go/console_api.go 锁结构未在本轮 diff 中。不在本需求内处理。 |
| 工作台前端：workspace-favorites.js 经全局原语隐式依赖 | new_or_extended | **本次改动引入的问题（regressions: 1），本轮已修复。** 见下。 |
| console_api.go 无调用方的 marshalSafe helper | unresolved（low） | 主干存量问题，属既有代码清理，与本功能无关，不在本需求内处理。 |

### 修复：收藏模块依赖由全局作用域改为显式注入（frontend_features 回归）

- `internal/relay/web/workspace-favorites.js`：模块由隐式读取脚本全局的 IIFE 改为工厂 `createWorkspaceFavorites({node, button, api, collection, scoped, notice})`，依赖清单即参数列表，模块内不再出现自由全局标识符，也不引用工作台 `state`。
- `internal/relay/web/workspace.js`：装配处 `const workspaceFavorites = createWorkspaceFavorites({node, button, api, collection, scoped, notice})`，模块边界显式可读；页面侧仍只通过窄接口（active/reset/load/filter/toggle/toolbar/empty）接入。
- `tests/browser/workspace.test.mjs`：两个运行时用例改为与生产一致的显式装配（vm 上下文中调用工厂注入替身原语）；静态用例新增断言：工厂签名、模块内不出现 `const workspaceFavorites =`（无隐式装配）、不引用 `state.`、workspace.js 显式装配行。
- 收藏行为逻辑（加载、过滤、幂等开关、失败提示与状态保持、空态回退）逐行未变，保持已通过的收藏、迁移与权限行为；未做旧页面拆分等宽泛重构（finding 建议中的传输模块独立导出、pages 逐页拆分属后续工作，非本需求最小改动）。

### 修复后研发环境验证

| 检查 | 结果 |
| --- | --- |
| `node --check` workspace.js / workspace-favorites.js | 通过 |
| `node --test tests/browser/workspace.test.mjs` | 46/46 通过（含收藏三项用例按新装配方式通过） |
| `go vet ./...` / `go build ./...`（沙箱可写 GOCACHE） | 通过 |
| `gofmt -l .`（排除 .harness）无输出 | 通过 |

### 待验

固定全量回归（`make verify`）：go test 含收藏迁移/幂等/隔离/重启用例、console-real-go-ui 1280px 与 390px 全程、full-console 三档宽度、构建与部署契约；随后由正式架构审查复判 frontend_features 发现是否解除。

### 仍缺证据 / 留交接事项

- 四项主干存量架构发现（relay 包规则与存储混合、routing.go 的 HTTP/SQL 依赖、Server 共享锁、marshalSafe 死代码）不属本需求改动范围，未处理；证据见 `harness-output/architecture-disposition.json` seq 21 报告，建议纳入后续独立需求。

## 11. 架构审查发现处理（code_review seq 25 → review_feedback seq 26，候选 88115084）

前置回归状态：第 10 节修复后的正式全量回归（tests seq 24，exit 0，receipt `test-results/verification/20261130T160641Z-182998027`）通过，含 console-real-go-ui 与 full-console 三档宽度。随后架构审查回执（review_feedback seq 26）：review_seq=25，review_exit_code=10，`regressions: 1`、`unresolved: 5`，base `08db89d`，candidate `881150842b6f5c3e0c59769fc5d97098a5ca97e2`，`baseline_findings: 0`，`baseline_model_incomplete: false`，报告 `harness-output/architecture/latest-report.json`（rules: conformant，无规则违规）与 `harness-output/architecture-disposition.json`。审查候选内容与本工作区产品源码一致，本轮无产品代码净变更。

### 逐项判定

| 发现 | disposition | 判定 |
| --- | --- | --- |
| relay 包缺少内聚职责边界（module_responsibilities） | unresolved | 主干存量。证据（architecture.json 粗粒度声明、Server 字段、admit）均为基线既有结构；不在本需求内。 |
| 模型授权和租户启用规则在多个 SQL 查询中重复（business_rule_ownership） | unresolved | 主干存量。三处证据 SQL 均在基线既有文件，非本轮新增。 |
| 路由选择与上游调用缺少 HTTP/SQL 适配边界（dependency_direction / gateway_upstream_separation） | unresolved | 主干存量。routing.go / routed_proxy.go 证据行为基线既有。 |
| Server 集中持有无关的可变状态（state_ownership） | unresolved | 主干存量。Server 字段块与基线一致。 |
| 账单和限额规则直接写在 HTTP handler 与事务 SQL 中（saas_responsibilities） | unresolved | 主干存量。tenantBills / manageLimits 证据为基线既有。 |
| workspace.js 以全局 state 和单一 renderPage 承载全部业务页面（frontend_features，medium） | new_or_extended | **判定：主干基线已有结构（seq 25 主干报告同 severity 同发现），本轮未引入且实际缩小，未做改动；宽重构按用户指示出范围。** 见下及证据归档 `development/review-evidence-seq25.md`。 |

### frontend_features 回归项核对（regressions: 1）

- 发现引用的三处 workspace.js 证据全部为主干既有结构：基线 `08db89d` 中 `state` 同在第 15 行、`api` 同在第 70 行逐字节一致，`renderPage` 在基线第 238 行（候选第 240 行，仅因收藏装配行下移 2 行），函数体结构未变。
- 第四处证据 `workspace-favorites.js:6`（`createWorkspaceFavorites` 工厂）被报告作为**正面示例**引用（「workspace-favorites.js 已展示可复用的注入模式」），即第 10 节修复已获采纳。
- 本候选相对基线的前端差异是**缩小**而非加重该发现：全局 `state` 删除 `favoritesOnly` 字段；renderPage 模型分支内的收藏编排（favoriteButton / onlyFavorites / favoriteBar / 内联过滤与空态）全部移入功能模块；workspace.js 中 favorite 相关引用仅 5 处，均为窄接口装配（reset / 工厂注入 / load / toolbar / filter / empty / toggle），无新增全局状态、无新增页面级编排。
- 发现的完整验证标准（workspace.js 不再暴露单一全局 state 与全页 renderPage switch、按页面拆分 models/keys/tenants/billing/records/playground 模块）属旧页面整体重构，用户执行 15 明确指示「旧页面的宽泛重构不属于本条需求」，与第 7 节既有结论一致，不在本需求内处理。
- new_or_extended 归因说明（按用户补充范围复核，证据归档 `development/review-evidence-seq25.md`）：seq 25 主干报告（`harness-output/architecture-baseline.json`，main `08db89d`）本身含同一 frontend_features 发现，severity 同为 medium，证据为主干 workspace.js:15/:76/:238 的同一 state/api/renderPage；候选发现的引文与主干逐字节同一（state 引文相同、renderPage 为同一函数、api 未触碰），唯一新增锚点 workspace-favorites.js:6 是报告自述的正面示例。基于实际 diff 的逐条耦合复核无任何可举证的新引入或加重（该结构上候选为净缩小）；new_or_extended 系两份报告标题措辞与证据锚点不同导致比对未匹配，非本轮改动引入。按用户指示不为消除旧发现重构其他页面，正式门禁结果（exit 10，regressions 1 / unresolved 5）保留原样，该存量结构与五项 unresolved 一并留正式架构审查与独立 QA 判定。

### 本轮改动文件

无产品代码净变更（候选产品源码与 seq 25 审查对象逐字节一致）；仅更新本文件并新增证据归档 `development/review-evidence-seq25.md`。

### 本轮验证（研发环境）

| 检查 | 结果 |
| --- | --- |
| `node --check` workspace.js / workspace-favorites.js | 通过 |
| `node --test tests/browser/workspace.test.mjs` | 46/46 通过（含收藏三项用例与工厂显式装配、无隐式全局依赖静态断言） |
| `gofmt -l internal/relay cmd tests` 无输出 | 通过 |
| `go vet ./...`（沙箱可写 GOCACHE） | 通过 |
| `go build ./...`（沙箱可写 GOCACHE） | 通过 |

### 待验与留交接事项

- 固定全量回归（`make verify`，测试范围：全量）：go test 含收藏迁移/幂等/隔离/重启与升级链、console-real-go-ui 1280px 与 390px 全程（含收藏断言）、full-console 三档宽度、构建与部署契约；随后由正式架构审查复判 frontend_features 归因。
- 六项主干存量结构发现（本节表格前五项 + frontend_features 单文件结构）不属本需求改动范围，证据见 `harness-output/architecture-disposition.json`（seq 25），建议纳入后续独立需求。

### 未决问题

无。
