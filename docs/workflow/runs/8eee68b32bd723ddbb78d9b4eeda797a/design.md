# 设计方案：模型收藏与「仅看收藏」（Issue #133，brief #81 需求 10 续交付）

上游：同目录 `requirements.md`（继承 #132 验收条件 1–10）。性质：#132 同一候选的正式续交付；已全量验证候选为 `26dc12618deffa020f9588405f3197c565d120dc`（本仓 `codex/issue132-tested-candidate`），其完整设计为 `docs/workflow/runs/edff4e102c4ed9117234022bd38ca628/design.md`（G2 已通过）。本方案不重新设计，核对候选设计与当前 main 的一致性并交接其约束。

## 1. 基线核对结论（2026-11-30）

- 当前 main 与工作分支 HEAD 均为 `08db89d2d23db811c3499f9a29e0e0e1381b2295`，与候选构建基线完全一致（候选 = 基线 + 单提交），无新合入差距，候选设计无需任何调整。
- 候选设计引用的 main 锚点逐一复核通过：
  - `internal/relay/upgrade.go:110` `upgradeTo` 仍按 `Schema==2 && target==3` 硬编码分支（upgrade.go:138、199），设计的「泛化为支持 target 4」要求与现状一致；
  - `internal/relay/console_api.go:373–386` `catalog` 可见性规则（`scopedRole`、`include_ungranted` 仅平台管理员、`tenant_model_grants` 求交）未变，作为收藏 API 可见性求交的唯一复用来源；
  - `internal/relay/web/workspace.js` models 页结构未变，行内入口与列表级开关方案仍适用。
- 候选提交 diff 复核：改动全部落在既有 `relay`（`internal/relay/*.go`）与 `console`（`internal/relay/web/**`）模块及测试内，无新增包、无跨模块依赖变化。

## 2. 方案结论（沿用候选设计，无变更）

局部组合变更，无新架构边界：

- **存储**：schema 3 → 4，新增 `model_favorites(user_id, alias)`，主键 `(user_id, alias)` 即幂等边界，`ON DELETE CASCADE` 清除用户/模型删除后的残留行；经现有 `upgradeTo` 备份 + 事务迁移路径，新装库直接建 v4；v3 数据目录走显式 upgrade，不自动迁移。
- **API**：`/admin/api/model-favorites` 挂 `console_api.go` `known` 白名单，自动获得会话 401、写操作 Origin + CSRF 403、`server.mu` 串行化与 `storage_unavailable` 处理。GET 返回本人收藏 ∩ 当前可见集合（可见性逐条复用 `catalog`）；PUT 先按同一可见性校验，不可见 404（不暴露无权模型存在性），可见则 `INSERT OR IGNORE`；DELETE 主键删除、行不存在同样 200。读写均以主键幂等，双击/重试安全。
- **前端**：`workspace.js` models 页行内收藏按钮（`aria-pressed`，窄屏不新增列）+ 列表级「仅看收藏」开关；过滤在传入 `table()` 之前完成，搜索与 25 项/组分页在过滤后集合上天然正确；开关仅存内存，刷新/重新登录后重置为关闭，收藏数据由服务端持久化。
- 收藏不触达 `/v1/models`、路由、计费、授权、上游（验收 8）。

## 3. 验收条件（引用需求原文，逐条由候选设计保证）

1. 收藏/取消即时反映且与服务端一致；重复点击、快速连点不产生重复记录或显示不一致。
2. 「仅看收藏」开启后仅显示本人收藏且当前可见的模型；与搜索、分页任意组合计数、翻页不丢不重；关闭后恢复完整列表。
3. 刷新、重新登录后收藏集合保留（开关本身重置允许）。
4. 两账号先后登录：收藏互不可见、互不污染；切换租户后收藏保留但仅显示当前范围可见模型。
5. 撤权、停用或删除已收藏模型后各视图不再显示（停用按现有列表可见性规则）；恢复授权后收藏仍有效并重新出现。
6. 空收藏有明确空状态与返回途径；读取/保存失败提示可理解原因并支持重试，未保存成功不得伪装已保存。
7. 重启服务后收藏保留；从既有 schema 3 数据目录升级后旧数据不丢、收藏可用。
8. 未登录 401；写操作缺 Origin/CSRF 403；用户只能读写自己的收藏；`/v1/models` 与应用 Key 调用路径零变化。
9. 1280px 桌面与 390px 窄屏真实服务旅程覆盖收藏/取消/仅看收藏/搜索分页组合，窄屏无新增横向滚动。
10. 交付以本轮固定全量回归（`make verify`）、正式架构审查、独立 QA 及精确 PR 合入为准；真实供应商联调不在本项。

关键行为 → 验收映射、失败处理清单与候选设计第 5、6 节一致，不重复抄录。

## 4. architecture.json 核对

`architecture.json` 模块为 `startup`（cmd/**）、`relay`（internal/relay/*.go）、`console`（internal/relay/web/**）。本变更全部落在 `relay` 与 `console` 既有路径内，无新包、无新模块、无依赖方向变化，**architecture.json 不需要更新**。`.harness/archcheck` 为平台版本化安装（SOURCE.json v0.4.1 完整），存量问题与新增/加重问题由正式架构审查判定。

## 5. 设计引入的验证风险（实现级追踪与验证交研发）

沿用候选设计第 7 节，全部已在候选实现中以测试覆盖，本轮研发接手时复核证据链：

1. **迁移链泛化**：`upgradeTo` 3→4 及 1/2→4 链；旧库升级测试覆盖、v4 `validateStorage` 通过、`already_current` 幂等。
2. **外键级联生效前提**：`ON DELETE CASCADE` 依赖连接外键开启；以「删除模型后收藏行消失」实证。
3. **可见性求交一致性**：GET 与 PUT 的可见性判断与 `catalog` 逐条一致；撤权后 GET 不含该别名、PUT 该别名 404。
4. **契约文件同步**：`deployment-contract` JSON（`init_schema:4, serve_schemas:[4], upgrade_from:[1,2,3]`）与 `deployment_test.go` 单一事实。
5. **连点/竞态**：前端按钮在飞禁用 + 服务端主键幂等两层；浏览器旅程含快速连点断言。
6. 本环境不可绑定端口：Go 测试与浏览器实跑交固定测试阶段（`make verify` 全量）；工作台局部检查 `node --test tests/browser/workspace.test.mjs`。

## 6. 本轮交接约定

- 研发将候选 `26dc126` 接到本任务分支 `workflow/8eee68b32bd723ddbb78d9b4eeda797a`（当前 = main 基线，直接快进或拣选单提交即可），保留已实现行为与旧回归；仅新的测试或审查发现需要改动时才改产品。
- 重点复核：旧数据升级（schema 3→4）、收藏幂等与重新登录后保留、用户隔离与撤权、搜索分页组合及失败恢复（验收 3、4、5、7）。
- 交付认定以本轮固定全量回归、正式架构审查、独立 QA 与精确 PR 合入为准；旧 Run 回执只作定位与候选来源记录。

## 7. 未决问题

无。
