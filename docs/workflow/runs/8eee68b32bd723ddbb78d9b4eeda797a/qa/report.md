# 独立验收报告：模型收藏与「仅看收藏」（Issue #133）

- 日期：2026-12-01
- Run：`8eee68b32bd723ddbb78d9b4eeda797a`，节点 qa（执行 37）
- 验收模式：全量验收（任务声明测试范围：全量；涉及持久化、用户隔离与迁移）
- 结论：**Go**。核心旅程、权限边界、迁移链、失败态与双宽度真实页面均有同版证据；无未关闭缺陷。剩余事项：人工确认与精确 PR 合入（平台连接器负责）。

## 1. 被验版本（先锁版本）

| 项 | 值 |
| --- | --- |
| 仓库/分支 | model-relay，`workflow/8eee68b32bd723ddbb78d9b4eeda797a` |
| 主干基线 | `08db89d2d23db811c3499f9a29e0e0e1381b2295`（main，回执与 review.json 一致） |
| 候选 | 工作区 HEAD `26dc126` + 未提交的 4 个受控改动与 5 个未跟踪文件，内容 ≡ 受审候选 `499c799a1da5776a1836b42b8dc46fb454c19360`（逐文件 hash-object 相等，见证据 qa-local-recheck.log 第 3/4 节） |
| 依赖版本（固定阶段） | go1.27.4 darwin/arm64、node v26.13.0、npm 11.20.0、playwright 1.59.1、Chromium 147.0.7727.15 |
| 需求/设计基线 | `../requirements.md`、`../design.md`（继承 #132 验收条件 1–10，无规格冲突） |

内容链核对：seq28 固定全量回执的 source-evidence（head `26dc126`，173 文件，working_tree_sha256 `ea720ace…`）文件清单与当前工作区一致（含 design/requirements/implementation/review-evidence 4 文档与 workspace-favorites.js）；code_review seq36 的 source_inventory_sha256 `27846d1e…`、source_unchanged=true 进一步确认同版。候选 = 主干 + 收藏功能单提交，主干基线未变。

## 2. 门禁回执核对

| 门禁 | 回执 | 结果 | 核对 |
| --- | --- | --- | --- |
| 固定全量回归 | tests 执行 31（exit 0，mode=reused，original_seq 28，test_scope=full） | 通过 | 已按原执行号读取 seq28 原始完整日志（command-28.log，1.1 MB 未截断）：`go run ./tests/verify`（make verify → isolated verify-gates），GATE_END exit=0，CLEAN_END gate_exit=0、source_unchanged=true；覆盖 go build/vet/format-check/frontend-test/go test 全量 + 真实服务浏览器各阶段 |
| 架构审查 | code_review 执行 36（exit 0，candidate `499c799a`，base `08db89d`，regressions 0，unresolved 0，baseline_findings 5，baseline_model_incomplete=false） | 通过 | 5 条候选模型发现逐条 disposition=existing（delta-review），含 frontend_features：判词明确「createWorkspaceFavorites 注入与 reset 调用是减少而非扩大共享状态耦合」；archcheck exit 1 为扫描存在发现的信号码，门禁 exit_code=0。此前 seq25 的 1 项回归归因问题（标题/锚点措辞差异导致误配）由本次正式复判消除，development/review-evidence-seq25.md 作为定位归档保留 |
| 主机浏览器复验 | browser_recheck 执行 18（console-real-go-ui 1280 诊断） | 通过 | 支持性证据；seq28 全量已含 1280/1440/390 全程 |

**指纹观察（不阻塞，已补偿核对）**：seq31 复用回执声明 `fixed_test_input=9470735b…`，而 seq28 原始回执头部为 `90fa965a…`。两次执行之间命令版本被管理员升级（22→24 等），指纹算法/口径可能不同；平台日志无法直接比对两者语义等同。补偿验证：我独立核对了内容等同性——seq28 测试时的文件清单与当前工作区一致，9 个候选相关文件 hash-object 与受审候选 499c799a 逐字节一致，受控树与 seq28 source-evidence 的 head/sha 口径吻合。复用证据因此可信。

**期望红说明**：seq28 日志中 `TestHealthMethodsHTTP` 21 条 FAIL 为「expected historical HTTP red」夹具（日志紧随打印 `PASS expected historical HTTP red: 21 method failures…`），是门禁有意复现的历史红诊断，非产品失败；门禁最终 exit=0。

## 3. 验收矩阵（验收条件 1–10）

证据文件：`evidence/seq28-full-verify-excerpt.log`（固定阶段，同版）、`evidence/qa-local-recheck.log`（本机独立补验）、`evidence/seq36-architecture-review.txt`。

| AC | 结果 | 证据（类型） |
| --- | --- | --- |
| 1 收藏/取消即时一致、幂等、快速连点不产生重复或显示不一致 | Pass | Go `TestModelFavoritesContractAndIdempotency`（API-E2E，seq28 + 本机复跑）；node「favorites feature module … idempotent」（unit）；console-real-go-ui `favorites-inflight` 阶段：写入进行中按钮禁用、PUT 200、落定后 `已收藏` + aria-pressed=true（UI-E2E，1280/1440/390） |
| 2 仅看收藏 + 搜索/分页组合，关闭后恢复完整列表 | Pass（附深度说明） | UI-E2E `favorites-filter` 阶段含搜索组合（先搜「没有此模型」再恢复）；node「reads favorites scoped, filters before table」证明过滤在 table()/分页之前，分页计数正确性由该不变量保证。说明：受控环境仅 2 个模型，>25 项翻页的组合未做端到端，覆盖到单元层（列为观察项 O-2） |
| 3 刷新/重新登录后收藏保留（开关重置允许） | Pass | UI-E2E `favorites-persist`：reload 后 `已收藏` 仍在；Go `TestModelFavoritesRestart`（重启后保留） |
| 4 两账号隔离互不污染；跨租户保留但仅显示当前范围可见 | Pass | UI-E2E `favorites-isolation`：observer 账号对同一模型显示「收藏」而非「已收藏」，自行收藏互不影响；Go `TestModelFavoritesScopeIsolationAndRevocation` |
| 5 撤权/停用/删除后各视图不显示；恢复授权后收藏仍有效并重现 | Pass | UI-E2E `favorites-revoke`/`favorites-restore`：清空租户授权 → observer 列表与仅看收藏均消失（空态「暂无收藏模型」+「查看全部模型」返回途径），恢复授权 → 收藏自动重现；随后 DELETE 取消收藏正常 |
| 6 空收藏空态与返回途径；读取/保存失败可理解、可重试，不伪装已保存 | Pass | UI-E2E 空态断言（见 AC5）；node「favorites-only empty state offers a way back and failed writes keep the shown state」「honest about failures」（失败写入不落库、页面不伪装） |
| 7 重启保留；schema 3 旧库升级不丢数据、收藏可用 | Pass | Go `TestModelFavoritesMigrationFromConsoleSchemas`（schema1/2/3 升级链）+ `TestModelFavoritesRestart` |
| 8 未登录 401；写操作缺 Origin/CSRF 403；只能读写本人收藏；`/v1/models` 与调用路径零变化 | Pass | Go 契约与隔离测试覆盖 401/403/所有权；console.mjs 对 `/admin/api/model-favorites` 各方法状态码诊断；`/v1/models` 与代理路径由全量回归中既有 proxy/routing 契约套件回归（无差异属本需求设计约束，diff 未触碰） |
| 9 1280 桌面与 390 窄屏真实服务旅程覆盖收藏全流程，窄屏无新增横向滚动 | Pass | console-real-go-ui 在 1280/1440/390 全程含收藏阶段（收藏/取消/仅看收藏/搜索/持久/隔离/撤权/恢复/清理）全 passed；console-visual 三宽 passed（10 页视觉审查）；390px 含侧栏菜单开合处理 |
| 10 交付门禁（固定全量回归、架构审查、独立 QA、精确 PR 合入） | 进行中 | 固定全量回归（seq31 复用 seq28）通过；架构审查（seq36）通过；独立 QA 即本报告；PR 与合入待人工确认后由平台连接器执行 |

## 4. 缺陷

本轮未发现新缺陷。历史 seq25 的架构归因「回归」经 seq36 正式复判确认为主干存量（existing），不构成产品缺陷；存量 5 项架构发现（relay 包内聚、账单/限额内联、routing HTTP/SQL 依赖、Server 共享状态、workspace.js 全局 state）均在主干存在、严重度 medium 同版不变，按既定口径留作后续独立需求，不阻塞本次交付。

## 5. 观察项（不阻塞）

- O-1（P3，工程）：seq31 复用回执与 seq28 原始回执的 `fixed_test_input` 指纹值不同（命令版本升级后口径变化）；已用内容 hash 链补偿核对，建议平台在复用回执中直接引用原始指纹值以消除歧义。
- O-2（P3，测试深度）：「仅看收藏 + >25 项翻页」组合无端到端证据（受控夹具仅 2 模型）；不变量（过滤在 table() 之前）有单元证据，既有分页机制由全量回归覆盖。
- O-3（说明）：浏览器证据使用受控 HTTP 上游（`controlled_http_not_supplier`），符合项目规则；本需求为纯查看偏好，不触达真实供应商，真实供应商联调明确不在范围。

## 6. 环境恢复

固定阶段在隔离候选副本执行（new private candidate），gate 前后 source_unchanged=true、node_modules/npm cache 未残留；本机补验使用 `$TMPDIR` 内 GOCACHE，未改动工作区产品文件、未触达用户配置上游或数据。无需额外清理。

## 7. 质量趋势

相对 #132 中断轮：固定全量回归与正式架构审查本轮均完整通过（上次架构审查因 Harness 主干报告目录问题中断，已修复）；缺陷 0 新增、0 复发；收藏迁移/幂等/隔离/重启/升级链与双宽度真实旅程证据齐备；归因复核（review-evidence-seq25.md）使 seq36 回归归零。质量判断：提高。剩余风险：仅 O-1/O-2 两个 P3 工程与深度观察项。

## 8. 最终判定

**Go**。验收条件 1–9 全部 Pass（AC2 附深度说明），AC10 的剩余步骤为人工确认与 PR 合入。建议进入人工确认交付；无事项需要交回研发。
