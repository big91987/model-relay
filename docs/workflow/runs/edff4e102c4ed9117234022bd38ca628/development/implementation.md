# 实现记录：模型列表收藏与「仅看收藏」（Issue #132，brief #81 需求 10）

上游：同目录 `requirements.md`、`design.md`（执行 4 就绪）。本轮按设计落地，无设计偏差，无未决问题。

## 改动清单

### 存储与迁移（schema 3 → 4）

- `internal/relay/console_storage.go`：新增 `favoritesSchema`（`model_favorites(user_id, alias)`，PK 即幂等边界，FK 对 `users`/`models` `ON DELETE CASCADE`）、`createFavorites`、`validateFavorites`。连接 DSN 已带 `_foreign_keys=on`（store.go:64），级联由测试实证。
- `internal/relay/store.go`：`InitConsole` → `initSchema(..., 4)`（新装库直接建 v4：console 表 + legacy 租户清理 + favorites 表）；`openInstallation` 接受版本 1–4；`now()`、`recoverConsole` 调用、`ResetAdminPassword`、`Finish` 的 `Schema == 3` 泛化为 `>= 3`（schema 4 与 3 共享全部 console 行为）。
- `internal/relay/upgrade.go`：`UpgradeConsole` 目标 4；`upgradeTo` 泛化为按来源链式迁移——`from==1` 走原有 1→2 证据迁移；`from<=2 && target>=3` 建 console（3）；`target>=4` 建 `model_favorites`（4），每步同事务、失败回滚、备份先行语义不变；`already_current` 幂等保留。`validateStorage` 增加 v4 的 `model_favorites` 列校验。
- `internal/relay/backup.go`：备份/恢复接受 schema 4。
- `internal/relay/server.go`、`configuration.go`、`console.go`、`proxy.go`、`routed_proxy.go`、`routing.go`、`console_clock.go`：console 行为门禁 `== 3` → `>= 3`、`!= 3` → `< 3`，schema 1/2 行为不变。
- `cmd/model-relay/main.go`：`deployment-contract` → `init_schema:4, serve_schemas:[4], upgrade_from:[1,2,3], backup/restore_schemas:[1,2,3,4]`；`serve` 要求 schema 4（v3 数据目录继续走显式 upgrade 拒绝路径）。

### API（`/admin/api/model-favorites`）

`internal/relay/console_api.go`：

- catalog 可见性规则抽取为 `catalogAliases`（tenant 校验、`tenant_model_grants` 求交、`include_ungranted` 仅平台管理员），`catalog` 与收藏读写共用同一实现，不建第二套权限判断。
- `GET /admin/api/model-favorites`：本人收藏 ∩ 当前可见集合（服务端求交），`replyCollection` 分页兼容。
- `PUT /admin/api/model-favorites/{alias}`：先按同一可见性校验（不可见 → 404，不暴露存在性），`INSERT OR IGNORE`，返回 `{alias, favorite:true, already_present}`；幂等。
- `DELETE /admin/api/model-favorites/{alias}`：按用户删除，行不存在同样 200；幂等。
- 挂在 `consoleAPI` 既有白名单内：自动获得会话 401、写操作 Origin + CSRF 403、`server.mu` 串行化、事务与 `storage_unavailable`。不触达 `/v1/models`、路由、计费、上游（验收 8）。

### 前端（`internal/relay/web/workspace.js` models 页）

- 进入页面与 catalog 并行按同一 scope 读取收藏集（`Set`）；行内「收藏 / 已收藏」按钮为操作区首位，`aria-pressed` 表达状态，`favorite-toggle` 按下态样式（workspace.css）。
- 点击即在飞禁用（防连点）；成功后更新本地 Set 与按钮；失败不伪装已保存，`notice('收藏保存失败：…显示状态未变，请重试')`；导航中止（AbortError）不提示失败。
- 「仅看收藏」工具条开关：过滤在 `table()` 之前，与现有搜索、25 项/组分页天然组合正确；开关仅存内存（`state.favoritesOnly`），刷新/退出登录重置为关闭，收藏数据由服务端持久化。
- 空收藏 + 开关开启：「暂无收藏模型」空态 +「查看全部模型」返回途径；收藏读取失败走整页「读取失败 + 重试读取」既有模式。
- 范围外确认：概览卡片、调用测试页未加入口。

### 测试

- 新增 `internal/relay/console_favorites_test.go`：
  - `TestModelFavoritesContractAndIdempotency`：未登录 401；写缺 Origin / 错 CSRF 403；PUT 幂等（`already_present`、DB 无重复行）；DELETE 幂等；不可见别名 404；集合写 405；成员读 404。
  - `TestModelFavoritesScopeIsolationAndRevocation`：租户成员缺 tenant 400、`include_ungranted` 403、外部租户 404；双账号互不泄漏；撤权后 GET 求交为空、PUT 404、行保留；恢复授权后收藏重现。
  - `TestModelFavoritesRestart`：重启后收藏保留；删除模型后收藏行级联消失、视图不含、PUT 404。
  - `TestModelFavoritesMigrationFromConsoleSchemas`：schema 1/2/3 → 4 链式迁移、v3 旧数据不丢且收藏可用、`already_current` 幂等。
- 既有契约同步：`deployment_test.go`（契约 JSON + `already_current` 4）、`main_test.go`（health storage_schema 4）、`console_migration_test.go`（升级目标 4）、`tests/browser/migration.go` / `migration_test.go`（生产 CLI 升级目标 4）。
- 工作台局部：`tests/browser/workspace.test.mjs` 新增 3 例——源码接线断言；scoped 读取 + 过滤先于 `table()` + 在飞禁用 + PUT/DELETE 路径 + 失败不伪装；空态返回途径。
- 真实服务旅程：`tests/browser/console.mjs` 的 `console-real-go-ui` 每视口（1280/1440/390）新增 `favorites-read/empty/inflight/filter/persist/isolation/revoke/restore/cleanup` 阶段——进入页面 favorites GET 200；空态与返回；拦截 PUT 断言在飞禁用后放行 200；「仅看收藏」+ 搜索组合（行数断言）；刷新后已收藏保留且开关复位；成员账号隔离（互不可见）；撤权后普通列表与「仅看收藏」均不显示；恢复授权后收藏重现；成员取消不影响管理员；收尾取消保持跨视口幂等。响应诊断增加 `favorites_*_status`。

## 实际验证（本环境）

- `gofmt -l internal/ cmd/ tests/` 无输出；`go build ./...`、`go vet ./internal/... ./cmd/... ./tests/...` 通过（GOCACHE 指向沙箱可写目录）。
- `go test ./internal/relay/ -run 'TestConsoleMigrationConservation|TestExplicitUpgradeConservation|TestUpgradeRefusalIsNonMigrating|TestUpgradeAtomicFailureAndSchemaValidation|TestModelFavorites*|TestConsoleFreshInstallationEmptyCollections|TestHealthVersionContract|TestInterruptedAndVersion'` 全部 PASS。
- `go test ./cmd/model-relay/ -run TestDeploymentContract` PASS。
- `go test ./internal/relay/ ./cmd/...` 全量：唯一失败均为 `listen tcp 127.0.0.1:0: bind: operation not permitted`（本环境禁止绑定端口，AGENTS.md 已声明交固定测试阶段）；所有 in-process 用例通过，无逻辑回归。
- `node --test tests/browser/workspace.test.mjs`：46/46 PASS（含新增 3 例）；`node --test tests/browser/*.test.mjs` 共 293 例 292 PASS，唯一失败 `route-cleanup.test.mjs` 为 `MODULE_NOT_FOUND`（本机缺依赖），在未改动 main 上同样失败，与本次无关。
- `make architecture-check`：conformant（未改边界，architecture.json 无需更新，与设计一致）。

## 待固定阶段验证

- `make verify` 全量（Go 绑定端口的 HTTP 用例、构建、真实浏览器 `console-real-go-ui` 三视口含新收藏阶段、迁移宿主旅程 migration.go 的 1/2→4 断言）。
- 本环境不可绑定端口、不安装 Chromium，真实浏览器证据由固定阶段产出。

## 风险与说明

- `model_favorites` 对 `models(alias)` 的级联只在模型行实际可删时触发（`route_candidates` 等引用无级联，产品内模型只停用不删除）；可见性收缩由 GET/PUT 服务端求交保证，级联为冗余兜底（验收 5 已双向覆盖）。
- 撤权/停用不删收藏行，恢复授权后重现（验收 5）；用户删除经 `users(id)` 级联清理。
- 收藏开关不持久化是设计决定（验收 3 允许），避免重新登录后面对意外收窄的列表。

## 返工记录（执行 7，修复固定回归失败）

- 固定回归回执（执行 6）：`production-migration-console` 在 `health-1280` 失败，诊断 `health_status=200, schema=4`。根因：上一轮把 schema 3→4 迁移与 CLI/契约断言全部同步，但漏改 `tests/browser/migration-console.mjs` 的真实浏览器旅程断言——该文件第 20 行仍硬编码迁移后 `storage_schema == 3`，而服务端已按新链式迁移升级到 4，断言在首个视口即失败。
- 修复（仅测试脚本，无产品代码改动）：
  - `tests/browser/migration-console.mjs`：迁移后 schema 断言 3→4，PASS 文案 `schema3`→`schema4`。
  - `tests/browser/migration-contract.mjs` / `migration-contract.test.mjs`：Key 集合契约断言与用例名文案 `schema3`→`schema4`（契约形状本身未变）。
- 已全仓复查：tests 下不再有指向迁移终态 3 的硬编码断言（`migration.go` CLI 升级目标此前已是 4）。
- 本环境验证：`node --test tests/browser/migration-contract.test.mjs` 8/8 PASS；`node --test tests/browser/*.test.mjs` 293 例 292 PASS，唯一失败仍为 `route-cleanup.test.mjs` 的 `MODULE_NOT_FOUND`（本机缺依赖，未改动 main 同样失败，与本次无关）。
- 待固定阶段：重跑 `make verify` 全量，重点为 migration 宿主旅程（`migration-console.mjs` 三视口 schema=4 断言 + 迁移后身份/Key/历史守恒）。

## 宿主复验回执（执行 8）

- 宿主浏览器复验入口返回 exit 1：`no supported failed console viewport in fixed regression receipt; keep the original failure and use the formal gate for other suites`——宿主复验不支持本次失败场景（migration 旅程非 console 视口），按流程沿用正式回归。
- 复验前本地核对：修复断言已在工作区（`migration-console.mjs:20` 断言 `storage_schema == 4`；`migration-contract.mjs:4` 为 schema4 Key 集合契约）；`node --test tests/browser/migration-contract.test.mjs` 8/8 PASS。
- 无新增改动；migration 宿主旅程证据交由固定回归（`make verify` 全量）产出。
