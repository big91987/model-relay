# Issue #110 接续：独立验收报告（QA 执行 28）

- Run：`71d4b12722d0c62ca96c749874e1cf46`；节点 qa；执行 28；日期 2026-12-01
- 验收性质：D-QA-1 红转绿原层复核 + 架构处置复核 + 全 AC 复确认（同候选，自执行 19 起源码未变）
- 结论：**Go（验收通过，交人工确认）**

## 1. 版本锁定（先锁版本再测试）

| 项 | 值 | 核对方式 |
|---|---|---|
| 分支 / 基线 | `workflow/71d4b12722d0c62ca96c749874e1cf46`，HEAD=`f5e082d517ffa0e4e82dd6d6ee27d56e6e26becf` + 未提交候选工作树（124 变更路径） | git 实测 |
| 候选一致性 | 执行 19 回执 source_before==source_after（217 文件，`cb7c7028…`，source_unchanged=true）；QA 实测 14:22（本地）后无产品文件改动；构建摘要 `internal/relay/web/dist` source_sha256=`7b8bb8df059f…` 与回执 "console build up to date (7b8bb8df059f)" 一致；QA 独立复跑 `make architecture-check` conformant、快照 `c5f57c87…` 与架构回执 candidate_snapshot 及研发交接一致 | 回执 + mtime + asset-manifest + archcheck 独立复跑 |
| 修复轮影响面 | development 执行 18（13:46–14:16）仅改 10 个前端文件 + dist 重建 + `console.mjs`；Go 源码最后改动 11:50，修复零 Go 改动 | mtime 实测 |
| 回执版本对应 | 本轮固定回归 tests 执行 25 为 reuse（original_seq=19，fixed_test_input `a4801073…` 与 seq 19 原始回执逐字一致）；架构审查 code_review 执行 27（revision 40）source_unchanged=true、no_findings，均落在同一候选 | read_command_output 19/27 + tests 回执 |
| 依赖版本 | go1.27.4 / node v26.13.0 / npm 11.20.0；react 19.3.1、vite 7.3.8、typescript 5.9.3、playwright 1.59.1、chromium 147.0.7727.15（解析自候选 node_modules，锁定依赖） | 执行 19 回执 dependency-probe |

无 Baseline Mismatch。本轮无新源码改动：QA 未修改任何产品或测试文件（仅新增 qa 文档与证据）。

## 2. D-QA-1 红转绿复核（P1，原层关闭）

上一轮（执行 17）No-Go 缺陷：React 控制台除模型页外全部列表页缺失「搜索当前列表」。处置核对：

| 修复要求（执行 17） | 研发落实（执行 18，§11） | QA 复核结果 |
|---|---|---|
| 移除原生启用搜索页面的 `filtered` prop | 11 处页面调用 + `shared/ui.tsx` LimitSummary 全部移除；`ui.tsx:111` 内部递归（搜索实现本身）保留 | `独立实测` grep：12 处 feature 页 `<DataTable>`（keys1/tenants3/records1/models1/services1/overview2/usage1/billing2）0 处 `filtered`；`ui.tsx:93` 默认 `filtered=false` 即启用搜索 |
| 补真实浏览器断言（Keys 页搜索过滤 + 清空恢复） | `console.mjs:271` `key-search-${width}`：无匹配→空态 0 行；命中→恰 1 行；清空→原行恢复 | `独立实测` 本会话项目浏览器 1440/390 两视口 `console-real-go-ui` passed，coverage 串含 "keys list search filter and clear recovery"；截图 Keys 页搜索框可见 |
| 修正 implementation.md §4.1 映射行 | 已修正（组件级≠页面级，注明 `filtered` 曾显式禁用） | `静态审查` §4.1 现文与产品行为一致 |
| `make console-build` 重建 dist | dist 重建，摘要 `7b8bb8df059f…` 与执行 19 回执一致 | `独立实测` asset-manifest 对照 |
| 按流程重过固定回归与架构审查 | 执行 19 `make verify-quick`（隔离候选）gate_exit=0；架构审查执行 27 no_findings | `同版回执复核` |
| 同根因排查 | 执行 18 主动扩出第 12 处：`shared/ui.tsx` LimitSummary 详情弹窗限额表同样传 `filtered`，一并修复 | `静态审查` |

**D-QA-1 关闭（原层红转绿：after 截图无搜索框 → fixed 截图恢复 → QA 独立运行截图确认）。**

## 3. 架构审查处置复核（§12/§13）

- 执行 23 两条 model findings（frontend_features allow-list、state_ownership 单一 ConsoleContextValue）已在 implementation.md §13 逐项处置：均判定「非本次引入或加重，保留」，取证 features→app/main 0 条、shared→app/features 0 条、App.tsx 组合 10 feature 页、logout 占位被真实 POST 覆盖且 features 0 处消费；与 §12 行 3/4 同主题再现。
- 处置为「零产品代码改动」：QA mtime 实测执行 24 前后（14:22 之后）无产品文件改动；`make architecture-check` 独立复跑 conformant，快照 `c5f57c87…` 与执行 23 被审候选逐字一致。
- 复审回执（执行 27，revision 40）：`architecture_model_status=no_findings`、baseline_findings=0、regressions=0、advisories=0、unresolved=0、archcheck exit 0、1/1 批次完整覆盖 47 变更路径、model_called=true。**架构审查闭环。**

## 4. AC1–AC6 逐条结果（执行 17 通过项复确认 + 缺陷关闭）

证据类型：`独立实测`＝本 QA 会话亲自执行；`同版回执复核`＝固定回归/架构审查回执（已核对实际执行内容与版本）；`静态审查`＝代码/截图/文档比对。执行 17 已通过且源码未变（无 Go 改动、前端仅搜索修复）的项，以执行 19 回执在本候选上复确认。

| AC | 结果 | 证据（类型 → 事实） |
|---|---|---|
| AC1 React 对等（十页+对话框+空态/失败/忙；旧原生控制台下线；D2 收藏；D3 交互；**列表搜索对等**） | **通过（D-QA-1 已关闭）** | `独立实测` 项目浏览器 1440/390 真实服务旅程 passed：十页 + Keys 搜索过滤/清空恢复 + scoped issuance/call/ledger/limit rejection + dialog keyboard + secret cleanup；`独立实测` 截图：Keys 页「搜索当前列表」输入框可见（qa-exec28-console-{1440,390}.png），与 before（main 原生）对等；研发 before/after/fixed 三组截图场景一致、红→绿链完整（§2）；`同版回执复核` 执行 19 三视口 console-real-go-ui/editor-interruption/console-faults 全 passed、vitest 46/46、node 70/70；`静态审查` 收藏 10 阶段与悬停/菜单/侧栏标记断言保留（执行 17 已核，源码未变） |
| AC2 SQLite 生命周期（schema 4 六命令、init 不覆盖、upgrade 失败保留、restore 不覆盖、重启守恒、serve 拒旧 schema） | 通过 | `同版回执复核` 执行 19 race HTTP 套件与浏览器旅程（真实二进制 init/serve + 自定义临时 sqlite 三视口）全 passed；修复轮零 Go 改动（mtime 实测），执行 17 聚焦 Go 契约测试结论在同 Go 源上继续有效；`静态审查` serve 拒绝 Schema≠4、upgrade "favorites migration failed; source retained"（执行 17 已核，未变） |
| AC3 中文与测试隔离 | 通过 | `独立实测` 本轮截图全简体中文；`独立实测`+`同版回执复核` 浏览器 `provider=controlled_http_not_supplier`（QA 本轮亲测与执行 19 回执同值）；生产默认上游非假供应商由架构审查 47 路径全审覆盖 |
| AC4 双屏旅程与固定回归（1280/390 旅程 + 1440 回归；无跳过无弱化） | 通过（按执行 5 用户修正口径） | `独立实测` 本会话 1440/390 passed；`同版回执复核` 执行 19（=执行 25 reuse 同版）`make verify-quick` gate_exit=0：format/mod verify/vet、quick-go-test race、build、前端 vitest 46、node 70、browser-quick 1280/1440/390 全 passed、无 FAIL 无 SKIP。全量 `make verify` 未执行（口径如实记录，差异项 migration/console UI 契约 QA 已在执行 17 独立复跑且 Go 源未变） |
| AC5 当前租户账单与角色 | 通过 | `独立实测` 本轮旅程含 scoped issuance/call/ledger/limit rejection；`同版回执复核`+`静态审查` 服务端复核与收藏按用户维度（执行 17 已核，源码未变） |
| AC6 构建、嵌入与架构 | 通过 | `独立实测` dist 未提交（git ls-files 空）且摘要与回执一致；`独立实测` `make architecture-check` conformant（快照 c5f57c87 一致）；`同版回执复核` 执行 27 架构审查 no_findings、archcheck 0；运行时单二进制（浏览器旅程跑真实 Go 二进制，无 Node） |

研发退役映射中执行 17 唯一不合格组（本地列表搜索跨组恢复）已按 §2 关闭；其余映射组维持执行 17 通过结论（源码未变）。

## 5. 复用与独立验证边界

- 复用（同版回执复核）：执行 19 固定回归全量内容（执行 25 显式 reuse，input 哈希一致）、执行 27 架构模型审查、执行 17 的聚焦 Go 契约测试结论（Go 源其后零改动）与不受修复影响的视觉证据（dialogs.tsx 未变，且执行 19 回执在最终候选三视口复验故障套件）。
- 独立实测（本轮亲自执行）：项目浏览器 1440/390 真实服务旅程、`make architecture-check`、版本一致性（mtime/dist 摘要/回执链）、D-QA-1 代码级与截图级红→绿核对。
- 未执行：全量 `make verify`（执行 5 修正口径）；真实供应商联调（范围外）；沙箱监听类检查 QA 侧重跑（环境边界，由固定回执覆盖）。

## 6. 缺陷表

无未关闭缺陷。D-QA-1（P1）已于本轮回归其原发现层（真实网页路径）确认关闭；无复发、无新缺陷、无遗漏历史已知问题。

## 7. 未执行 / 受阻项

| 项 | 状态 | 说明 |
|---|---|---|
| 全量 `make verify` | Not Run（口径调整） | 执行 5 用户修正：固定阶段执行 verify-quick（本轮 gate_exit=0）；差异项已在执行 17 独立补验且 Go 源未变 |
| 真实供应商联调 | Not Run（范围外） | 本轮明确不需要；产品默认非假供应商由架构审查覆盖 |
| 沙箱监听类检查 QA 侧重跑 | Blocked（环境） | 原生沙箱禁 bind；由执行 19 隔离候选回执覆盖，浏览器旅程由 QA 独立双跑补足 |

## 8. 结论

- 候选自执行 19 起源码逐字节未变（QA 独立核实），其上：固定回归通过（reuse 同版）、架构审查 no_findings 闭环、D-QA-1 原层红转绿、AC1–AC6 全部有据。
- **判定：Go**。按流程交人工确认；建议人工确认后走既有交付与 PR 路径合入 main。

## 9. 证据清单（本目录，本轮新增）

- `qa/acceptance-exec28.md`（本报告）
- `qa/evidence/qa-exec28-recheck.log`：本轮独立复核全文（版本锁定、回执链、代码核对、双视口旅程、archcheck、截图时间线；脱敏无凭据）
- `qa/evidence/qa-exec28-console-1440.png`、`qa-exec28-console-390.png`：QA 独立运行截图（旅程结束态 Keys 页，搜索框可见）
- 引用（未复制）：研发证据 `development/evidence/before/after/fixed-console-{1440,390}.png`；固定回归回执 `test-results/verification/20261201T061942Z-3193208147/`；架构处置 `harness-output/architecture-disposition.json`；上一轮报告 `qa/acceptance.md`（执行 17，No-Go 与缺陷定义）
