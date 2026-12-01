# Issue #110 接续：独立验收报告（QA）

- Run：`71d4b12722d0c62ca96c749874e1cf46`；节点 qa；执行 17；日期 2026-12-01
- 验收模式：短轮复验（同一候选已完成需求沿用、整合设计、研发实现、固定回归与架构审查；QA 独立复核回执 + 亲自补验关键旅程与缺口）
- 结论：**No-Go（1 个未关闭 P1，交研发处理）**；其余 AC1–AC6 覆盖项全部通过，详见逐条矩阵与缺陷表

## 1. 版本锁定（先锁版本再测试）

| 项 | 值 | 核对方式 |
|---|---|---|
| 分支 / 基线 | `workflow/71d4b12722d0c62ca96c749874e1cf46`，HEAD=`f5e082d517ffa0e4e82dd6d6ee27d56e6e26becf` + 未提交候选工作树（124 路径，+11453/−4820） | git 实测 |
| 构建摘要 | `internal/relay/web/dist` 摘要 `2a99414c8d3b…`，与固定回执 "console build up to date (2a99414c8d3b)" 一致 | asset-manifest.json 实测 vs 回执 |
| 候选一致性 | 固定回执 source_before==source_after（217 文件，working_tree_sha256 `8a114176…`，source_unchanged=true）；QA 实测 14:03 后无产品文件改动；审查回执 candidate_snapshot `d5501dfc…` 与 QA 独立复跑 `make architecture-check` 快照一致 | state.json + find + archcheck 实测 |
| 依赖版本 | go1.27.4 / node v26.13.0 / npm 11.20.0；react 19.3.1、vite 7.3.8、typescript 5.9.3、playwright 1.59.1、chromium 147.0.7727.15（全部解析自候选 node_modules，锁定依赖） | 回执 dependency-probe |
| 回执版本对应 | 固定回归 tests 执行 15（receipt `20261201T055953Z-3806917026`）与架构审查 code_review 执行 16 均在本候选上、架构审查在其后执行，期间无源码变化 | 回执时序 + mtime 实测 |

无 Baseline Mismatch。

## 2. AC1–AC6 逐条结果

证据类型：`独立实测`＝本 QA 会话亲自执行；`同版回执复核`＝固定回归/架构审查回执（已核对实际执行内容与版本）；`静态审查`＝代码/截图/文档比对。

| AC | 结果 | 证据（类型 → 事实） |
|---|---|---|
| AC1 React 对等（十页+对话框+空态/失败/忙；旧原生控制台下线；D2 收藏；D3 交互） | **部分失败（D-QA-1，见 §4）**，其余对等项通过 | `独立实测` 项目浏览器三视口 console-real-go-ui passed（ten-pages + scoped issuance/call/ledger/limit rejection + dialog keyboard + secret cleanup）；`独立实测` 截图：侧栏十页、Keys 表格列/行操作、租户选择器、schema 4 徽注、390 菜单布局与 main 前后图对等（development/evidence 前后图经 QA 逐张核对，场景一致：真实 init/serve 安装 + 受控上游 + 旅程结束态 Keys 页）；`独立实测` 故障态视觉：创建 Key 模态「写入结果未知，请安全读回」+ 操作标识 + 安全读回按钮（qa-fault-issuance-unknown-1280.png）；`同版回执复核` vitest 46/46（models-favorites 4、limits-role、billing-routes、dialogs、modal-scroll、paths 等 15 文件）、node 70/70；`静态审查` console.mjs 收藏 10 阶段 + logout/refresh/detail-close 样式、nav-toggle、nav-marker 断言全保留（140–370 行），favorites-hover/在途禁用经旅程三视口通过；`静态审查` 旧资产 404：`TestConsoleServesOnlyReactAssets`、`TestConsoleUnavailableBeforeSchemaThree` 独立复跑 ok；`独立实测` `internal/relay/web/` 仅含 dist，workspace.css 遗留已删除（研发执行 14 声明核实） |
| AC2 SQLite 生命周期（六命令一致、init 不覆盖、upgrade 失败保留、restore 不覆盖、重启守恒、serve 拒绝旧 schema） | 通过 | `独立实测` 聚焦测试 ok：InitConsole/UpgradeConsole/ResolveLocation/OpenConsole/Backup/Restore/Migration（internal/relay）、DeploymentContract/ServeRejectsLegacySchema/SQLitePath（cmd）、Migration/ConsoleUI/Journeys/Progress（tests/browser）；`静态审查` 六命令全部经 `ResolveConfiguredLocation`（main.go:64–139）；upgrade 目标 4 + "favorites migration failed; source retained"（upgrade.go:120,125,215）；serve 拒绝 Schema≠4（main.go:148）；`同版回执复核` ActualHTTP race 套件 45 通过 0 失败（含 TestConsoleActualHTTPQuotaBillingAndSSE 真实 HTTP）、浏览器旅程用真实二进制 init/serve + 自定义临时 sqlite 三视口通过（重启读回、编辑中断、故障双写） |
| AC3 中文与测试隔离 | 通过 | `独立实测` 截图全简体中文；`同版回执复核` 浏览器回执 `provider=controlled_http_not_supplier`（受控上游仅测试 Policy）；生产默认上游非假供应商（架构审查 0 findings + 47 路径全审） |
| AC4 双屏旅程与固定回归（1280/390 旅程 + 1440 回归；无跳过无弱化） | 通过（按执行 5 用户修正口径） | `独立实测` 本 QA 会话项目浏览器 1280/1440/390 三视口全部 passed（qa-browser-console-run.log）；`同版回执复核` 固定阶段 `make verify-quick` 隔离候选 exit 0：vet 清洁、quick-go-test race 45/0、tests/verify race ok、build ok、errorcodes 101 覆盖、tsc 清洁、vitest 15 文件 46 用例、node 70、browser-quick 三视口 passed、gate_exit=0、日志无 FAIL 无 SKIP。口径说明：requirements 原文以全量 `make verify` 为唯一门槛；本 Run 执行 5 用户修正改为固定阶段执行 verify-quick（增量范围）+ 浏览器工具补旅程，QA 按该口径验收并如实记录；全量 make verify 本轮未执行 |
| AC5 当前租户账单与角色 | 通过 | `静态审查` 服务端复核保留：scopedRole、developer+tenant 限额拒绝、PUT 需 administrator（console_api.go:65,93,129）；`同版回执复核` billing-routes/limits-role 组件测试通过；`独立实测` 旅程含 scoped issuance/call/ledger/limit rejection；收藏按用户维度、不进租户失效链（favorites-isolation/revoke/restore 阶段通过） |
| AC6 构建、嵌入与架构 | 通过 | `独立实测` dist 不提交（.gitignore + git ls-files 空）；`独立实测` make architecture-check conformant（快照 d5501dfc 与审查回执一致）；`静态审查` 摘要门禁：TestConsoleAssetsMatchSources/TestConsoleIndexCSP 独立复跑 ok（源码摘要不一致即红灯）；`同版回执复核` npm ci 锁定安装 + 运行时单二进制（浏览器旅程跑真实 Go 二进制，无 Node）；`静态审查` 架构审查 47 路径全审 0 findings/0 静态回归/0 未决 |

研发退役映射复核（design §3.3 交 QA 判定项）：`workspace.test.mjs` 41 例映射逐组核对——悬停/菜单/侧栏标记、模态滚动锁、编辑中断、一次性秘密、限额/账单卡、收藏三例、诊断上下文等组的替代断言均在 console.mjs / web/tests / vitest 中实际存在且通过；**仅「本地列表搜索跨组恢复」一组映射不合格**（见 D-QA-1）。候选静默删除的 6 个旧 `.test.mjs` 断言对象（journeys/readability/readback/save-lifecycle/ui/migration-after）确为已删除的旧原生资源源码断言，无保留价值，处置成立。

## 3. 复用与独立验证边界

- 复用（同版回执复核）：固定回归 verify-quick 全量内容、架构审查 47 路径模型审查。两回执均在当前候选上且时序连续，无版本漂移（§1）。
- 独立实测：三视口真实服务浏览器旅程（含故障与中断套件）、聚焦 Go 测试三个包、gofmt/vet/architecture-check、前后截图逐张核对、关键契约静态核对。沙箱不可监听端口按项目规则未在 QA 侧重跑监听类测试，由固定回执覆盖（记录为环境边界，非产品缺陷）。
- 未执行：全量 `make verify`（执行 5 修正口径，见 AC4）；真实供应商联调（本轮明确不在范围）。

## 4. 缺陷表

### D-QA-1（P1，阻塞）：React 控制台除模型页外，全部列表页缺失原生工作台的「搜索当前列表」本地搜索（AC1 对等缺口 + 退役映射失实）

- **用户做什么**：在 API Keys、租户与成员（3 表）、供应商与服务、调用测试、配额与预算、用量分析、定价与账单（2 表）、调用日志、工作台任一列表页查看数据。
- **实际发生**：React 控制台这些页面没有「搜索当前列表」输入框，无法对当前列表做客户端过滤，只能逐组（25 行/组）翻页。
- **应该发生**：AC1 对等基线为当前 main 原生工作台（requirements §3）；原生端所有列表页默认启用该搜索（输入即过滤、跨组、清空恢复），迁移要求为同语义承接。
- **影响谁**：所有管理台用户的运营效率；对等基线被静默削弱，且研发 implementation.md §4.1 将旧断言映射为「DataTable 同语义」，实际页面级被 `filtered` prop 禁用，映射声明与产品行为不符。
- **稳定复现**：① 打开 `/admin/` Keys 页 → 无搜索框；同场景 main 前后图对照：before-console-1440.png（有）vs after-console-1440.png / qa-console-1440.png（无）；390 同。② 代码：`web/src/features/{keys,tenants,records,services,overview,usage,billing}.tsx` 共 11 处 `<DataTable filtered …>`；`web/src/shared/ui.tsx:95` filtered=true 跳过搜索；原生参照 `f5e082d:internal/relay/web/workspace.js:83`（默认启用，13 处页面调用均未禁用）。
- **定位信息**：models.tsx 已因收藏旅程修复移除该 prop（implementation §2.4），其余页面属同根遗漏未被旅程覆盖（主干旅程原本就只在模型页断言搜索，故回归静默通过）。
- **分级理由**：按用户影响（便捷功能、可绕行）本身为 P2；但 requirements §3 明确「以删除或弱化主干新增断言（含 `workspace.test.mjs`）换取通过，不构成通过」，design §3.3/§8 要求映射交 QA 逐项判定且不得静默弱化——本组映射经判定不合格，触及本次强制 AC1，按规则提为 P1。若 Owner 裁决按纯用户影响接受为 P2（Go with known issues），由 Owner 确认后可改级；验收报告在 Owner 裁决前维持 P1。
- **修复建议（交研发，QA 不改实现）**：在原生启用搜索的页面移除 `filtered` prop（DataTable 已实现同语义：当前列表过滤、重置分组、空态不变）；补一条真实浏览器断言（如 Keys 页搜索过滤 + 清空恢复，对齐旧断言语义）；修正 implementation.md §4.1 该映射行描述；`make console-build` 重建 dist 并按流程重跑固定回归与架构审查复验。
- **回归要求（缺陷在原发现层关闭）**：修复后须以真实网页路径验证（浏览器旅程断言），组件测试仅作补强。

无其他缺陷；无复发缺陷；无遗漏的历史已知问题。

## 5. 未执行 / 受阻项

| 项 | 状态 | 说明 |
|---|---|---|
| 全量 `make verify` | Not Run（口径调整） | 执行 5 用户修正：固定阶段执行 verify-quick；其内容已含构建/vet/race HTTP/前端/三视口浏览器；全量与 quick 的差异（migration/full-console 旅程等）中，migration 契约与 console UI 契约 QA 已独立复跑 ok，浏览器旅程已由固定阶段 + QA 双跑覆盖 |
| 真实供应商联调 | Not Run（范围外） | 本轮明确不需要；产品默认非假供应商由架构审查覆盖 |
| 沙箱监听类检查的 QA 侧重跑 | Blocked（环境） | 原生沙箱禁 bind；按项目规则由固定阶段执行并复核回执，不重复 |

## 6. 质量趋势与结论

- 相对旧候选（停在架构审查、未过 QA）：React 迁移整体质量良好——十页/对话框/空态/失败/忙、收藏全旅程、D3 交互、故障双写、编辑中断、SQLite 六命令与 schema 4 升级链均验证通过；本轮独立验收新增发现 1 个对等缺口（D-QA-1），无复发问题，自动化沉淀充分（旅程断言 + 组件测试 + Go 契约测试均可复用）。
- 剩余风险：D-QA-1 关闭前，AC1 对等不完整；其余无已知剩余风险。
- **判定：No-Go**（存在未关闭 P1）。带 AC1 编号与复现交回研发；修复后按流程重过固定回归与架构审查，QA 对该缺陷做原层（真实网页路径）红转绿复核，其余 AC 证据可复用。

## 7. 证据清单（本目录）

- `qa/acceptance.md`（本报告）
- `qa/evidence/qa-browser-console-run.log`：QA 独立浏览器旅程全文（三视口，脱敏，无凭据）
- `qa/evidence/qa-static-focused-checks.log`：版本一致性、gofmt/vet、聚焦 Go 测试、architecture-check、契约静态核对、D-QA-1 取证索引
- `qa/evidence/qa-console-1440.png`、`qa-console-390.png`：QA 独立运行截图（旅程结束态 Keys 页）
- `qa/evidence/qa-fault-issuance-unknown-1280.png`：未知写入结果模态（操作标识 + 安全读回）
- 引用（研发证据，未复制）：`development/evidence/before-console-{1440,390}.png`、`after-console-{1440,390}.png`；固定回归回执 `test-results/verification/20261201T055953Z-3806917026/`；架构处置 `harness-output/architecture-disposition.json`
