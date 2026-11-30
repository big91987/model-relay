# 设计方案：模型列表收藏与「仅看收藏」（Issue #132，brief #81 需求 10）

上游：同目录 `requirements.md`（验收条件 1–10）。本方案只决定交互形态、API 形状、迁移方案与失败表现；可见性、会话、CSRF、错误格式等既有契约不变。

## 1. 结论

局部组合变更，无新架构边界：

- **存储**：schema 3 → 4，新增 `model_favorites(user_id, alias)` 表；经现有 `upgradeTo` 备份 + 事务迁移路径，新装库直接建 v4。
- **API**：`console_api.go` 新增 `model-favorites` 分支，GET（读取，与可见目录求交）+ PUT/DELETE（幂等写）。复用 `catalog` 的可见性规则，不建第二套权限判断。
- **前端**：`workspace.js` 的 `models` 页加行内收藏按钮与「仅看收藏」开关；过滤发生在传入 `table()` 之前，天然与现有搜索、25 项/组分页组合正确。
- 收藏不触达 `/v1/models`、路由、计费、授权、上游（验收 8）。

`architecture.json` 核对：改动全部落在既有 `relay`（`internal/relay/*.go`）与 `console`（`internal/relay/web/**`）模块内，无新增包、无跨模块依赖变化，**architecture.json 不需要更新**。

## 2. 数据模型与迁移

新表（加入 `consoleSchema` 尾部，`createConsole` 随之建表；新装库 `initSchema(..., 4)`）：

```sql
CREATE TABLE model_favorites(
  user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  alias TEXT NOT NULL REFERENCES models(alias) ON DELETE CASCADE,
  PRIMARY KEY(user_id, alias)
);
```

- 键为 `(user_id, alias)`，与租户无关（需求「普通默认」）。主键即幂等边界：`INSERT OR IGNORE` / `DELETE` 天然防重复记录（验收 1）。
- `ON DELETE CASCADE`：删除用户或删除模型时残留行物理清除；撤权/停用不删行（恢复授权后收藏重新出现，验收 5）。`PRAGMA foreign_keys` 现状须由研发确认开启，未开启则在迁移与打开路径按既有外键检查（`integrity()` 的 `foreign_key_check`）补齐。
- **迁移路径**：`upgrade.go` 增加 3→4 分支（备份 → 单事务 `CREATE TABLE` + `UPDATE meta SET version=4` + 校验 + `integrity()`，失败回滚源库不动）。`upgradeTo` 目前按 `Schema==2 && target==3` 分支硬编码，研发需将其泛化为支持 target 4 的最小改动；1→4、2→4 走既有链路到 3 后再建本表。
- **版本契约同步更新**：`store.go` `openInstallation` 接受版本 4、`initSchema` 目标 4、`validateStorage` 增加 `model_favorites` 列校验；`cmd/model-relay/main.go` 的 `deployment-contract` 改为 `init_schema:4, serve_schemas:[4], upgrade_from:[1,2,3], backup/restore_schemas:[1,2,3,4]`；`deployment_test.go` 同步。serve 对 v3 数据目录继续走「显式 upgrade」拒绝路径，不自动迁移（保持现有运维契约）。

## 3. API 契约（`/admin/api/model-favorites`）

挂在 `consoleAPI` 的 `known` 白名单内，自动获得会话 401、写操作 Origin + CSRF 403、`server.mu` 串行化、事务与 `storage_unavailable` 处理（server.go:187–209、console_api.go:12–39）。所有已登录用户（平台管理员与各租户角色）可用——收藏是查看偏好，不按角色限制；隔离完全由 `principal.ID` 保证。

| 端点 | 行为 | 响应 |
| --- | --- | --- |
| `GET /admin/api/model-favorites` | 返回本人收藏 ∩ 当前可见集合。可见性规则逐条复制 `catalog`（console_api.go:362）：`tenant` 参数校验 `scopedRole`；非平台用户缺 `tenant` → 400 `tenant_required`；`tenant` + 无 `include_ungranted` → 与 `tenant_model_grants` 求交；`include_ungranted=true` 仅平台管理员（否则 403）；平台管理员无参数 → 全部模型 | 200，别名集合（`replyCollection`，前端 `collection()` 分页读取兼容） |
| `PUT /admin/api/model-favorites/{alias}` | 收藏。先按 GET 同一可见性规则校验该 alias 当前可见，不可见 → 404 `not_found`（不暴露无权模型存在性）；可见则 `INSERT OR IGNORE` | 200 `{alias, favorite:true, already_present?}`；幂等，重复 PUT 不产生重复记录 |
| `DELETE /admin/api/model-favorites/{alias}` | 取消收藏。`DELETE WHERE user_id=? AND alias=?`；行不存在同样 200（幂等） | 200 `{alias, favorite:false}` |

- 错误一律走 `failure(...)`：401/403 由外层契约产生，存储错误 503 `storage_unavailable`，方法不符 405。
- 无需 `console_operations` 幂等键机制：写操作本身以主键幂等，双击/重试安全（区别于计费类写）。
- 可见性求交在服务端完成（不是前端过滤裸收藏集），保证撤权后连 API 响应都不含无权别名（验收 5、8）。
- 停用模型：按现有 `catalog` 行为仍在可见集合内（列表显示「停用」），收藏照常显示——与验收 5「停用按现有列表可见性规则处理」一致。

## 4. 前端交互（`workspace.js` `models` 页，行 253）

**读取**：进入 models 页时与 catalog 并行读取收藏集：`collection(scoped(state.user.platform?'model-favorites?include_ungranted=true':'model-favorites'))`，渲染为 `Set` 供行状态查询。

**行内入口**：每行「操作」区首位加收藏切换按钮（文案 `收藏` / `已收藏`，`aria-pressed` 表达状态，窄屏不新增列、不产生横向滚动，验收 9）。点击行为：

1. 点击即禁用该按钮（防连点），按当前状态发 PUT 或 DELETE；
2. 成功：更新本地 Set 与按钮状态；`already_present` 视为成功（幂等收敛）；
3. 失败：恢复按钮可用、**不改变显示状态**，`notice('收藏保存失败：…请重试')`——不得伪装已保存（验收 6）。

**「仅看收藏」开关**：models 页工具条（表格上方）加切换控件。开启时对 `values` 先按收藏 Set 过滤再交给 `table()`，因此搜索与 25 项/组分页在过滤后的集合上工作，计数、翻页天然正确（验收 2）。开关状态仅存于 `state`（内存），刷新/重新登录后重置为关闭——收藏数据保留由服务端保证（验收 3 允许此设计决定），避免用户重新登录后面对意外收窄的列表。

**状态与失败**：

- 空收藏 + 开关开启：显示空态文案「暂无收藏模型」，附「查看全部模型」按钮关闭开关（验收 6）。
- 收藏集读取失败：页面按现有 `renderPage` 失败模式处理——列表不渲染收藏状态，`读取失败…旧数据未作为当前事实展示` + `重试读取` 按钮；不得把「读不到」当作「无收藏」。
- 撤权/删除后重新进入或刷新：收藏集是服务端求交结果，无权模型不出现；普通列表与「仅看收藏」一致（验收 5）。

**范围外确认**：概览卡片、调用测试页等其他模型列表不加入口（需求范围外）。

## 5. 关键行为 → 验收条件映射

| 验收 | 设计保证 |
| --- | --- |
| 1 幂等、显示一致 | 主键 + `INSERT OR IGNORE`；按钮在飞期间禁用；显示状态仅以成功响应为准 |
| 2 与搜索分页组合 | 过滤在 `table()` 之前；搜索/分页复用现有客户端实现 |
| 3 刷新/重登保留 | 服务端按用户持久化；开关为会话内状态 |
| 4 用户隔离、跨租户 | 存储键 `user_id`；读取按 `principal.ID`；切换租户仅改变可见性求交，收藏集合不变 |
| 5 撤权/停用/删除 | 服务端读取求交；删除走 FK 级联；停用沿用现有可见性 |
| 6 空态与失败恢复 | 空态文案 + 返回途径；读写失败提示 + 重试；未保存不伪装 |
| 7 迁移 | schema 4 版本迁移；v3 数据目录 upgrade 后旧数据不丢、收藏可用 |
| 8 接口契约 | 外层 401/403 复用；与 `/v1/models`、应用 Key 路径零交集 |
| 9 双视口真实旅程 | 断言并入 `console-real-go-ui`（1280/390px，`pressNav` 约定） |
| 10 交付证据 | 固定阶段 `make verify` 全量 + 独立审查 + 独立 QA |

## 6. 失败处理清单（设计级）

- 迁移失败：备份先行、事务回滚，源库不动，错误信息指明未执行迁移（沿用 `upgradeTo` 现有语义）。
- 收藏写失败（网络/503）：行状态不变、按钮恢复、可重试；同一行重复重试幂等。
- 收藏读失败：整页走现有「读取失败 + 重试读取」，不渲染猜测状态。
- 会话失效：外层 `api()` 已对 401 走 `signedOut()`，无需特判。

## 7. 设计引入的验证风险（实现级追踪与验证交研发）

1. **迁移链泛化**：`upgradeTo` 目前只编码 1→2→3；3→4（及 1/2→4 链）需覆盖旧库升级测试（`upgrade_test.go` / `console_migration_test.go` 模式），并验证 v4 库 `validateStorage` 通过、`already_current` 幂等。
2. **外键级联生效前提**：`ON DELETE CASCADE` 依赖连接开启外键；研发须确认现状并在测试中以「删除模型后收藏行消失」实证。
3. **可见性求交一致性**：GET 与 PUT 的可见性判断必须与 `catalog` 逐条一致（含 `include_ungranted` 仅平台管理员、非平台缺 tenant 400）；测试覆盖撤权后 GET 不含该别名、PUT 该别名 404。
4. **契约文件同步**：`deployment-contract` JSON 与 `deployment_test.go` 是版本契约的单一事实，遗漏会造成 CLI 契约回归。
5. **连点/竞态**：前端禁用 + 服务端幂等两层防护；浏览器旅程需含快速连点断言（双击单次写入）。
6. 本环境不可绑定端口：Go 测试与浏览器实跑交固定测试阶段（`make verify` 全量），工作台局部检查 `node --test tests/browser/workspace.test.mjs` 先行。

## 8. 未决问题

无。范围、隔离、持久化、权限语义、失败态均由需求定死；交互形态、迁移与 API 形状已在本方案内决定，全部落在既有契约内。
