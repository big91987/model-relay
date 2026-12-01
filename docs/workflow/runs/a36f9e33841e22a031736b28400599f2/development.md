# Issue #110 研发实现记录

- Run：`a36f9e33841e22a031736b28400599f2`；节点 development；日期 2026-11-27
- 基线：`main` `70a4f55b5cfd737e0882936ab8f65bbd66fcaed2`
- 结论：实现完成，交固定回归。本机可执行的门禁通过；依赖本地监听的门禁被原生沙箱拒绝，需宿主固定 Connector 复跑，详见第 4 节。

## 1. 候选复用

按平台私有补充在本机核对前序候选基线、提交与补丁摘要后在当前分支应用；产品代码与当前 `main` 无冲突（基线到 `main` 只多 #108 的 `.harness` 变更）。私有路径、提交与摘要只保留在本机研发会话，不写入仓库、Issue、PR 或公共报告。

应用后逐项复核并以当前 `main` 产品代码为准：React 控制台与既有管理 API 的兼容、当前租户账单双路径（`tenants/{tenant}/bills` 列表/结账，`bills/{bill_id}` 详情/更正/导出）、`SQLITE_PATH` 六命令与升级/恢复。旧候选的完整回归不作为本次证据，本次结果见第 3、4 节。

## 2. 实现内容

### 2.1 React 控制台（Go 嵌入）

- `web/` 为 Vite + React 19 + TypeScript；`web/src/{app,shared,features}` 十页（工作台、模型托管、供应商与服务、调用测试、API Keys、租户与成员、配额与预算、用量分析、定价与账单、调用日志），`web/src/styles/app.css`。
- 构建：`make console-build` → `web/scripts/console-build.mjs` → Vite → `asset-manifest.mjs`（源码摘要）；产物嵌入 `internal/relay/web/dist`，`dist` 不提交，缺失时 Go 编译失败。
- 服务端：`internal/relay/web.go` 只服务 React 外壳与 `/admin/assets/*`；`/`、`/admin`、`/admin/`、`/admin/accept` 返回 `text/html`；无 SPA 回退；schema 1/2 的 `/admin/*` 返回 404。旧 `index.html/app.js/style.css/workspace.*` 删除。
- 路由与状态：`#/<page>?tenant=<id>`，`hashchange` 为唯一路由事件；未知 hash 回概览；`playground` 冷启动回概览；邀请令牌启动读取一次后 `replaceState`。切租户统一失效 epoch、在途请求、对话框、敏感输入、筛选与分页；本次补上 hash/前进后退触发租户变化时同样清空筛选与分页。
- 账单：列表/结账走 `tenantPath('bills')`，详情/更正/导出统一 `billPath(billID, suffix)`；切换租户关闭详情并中止导出。
- 对话框：原生 `<dialog>`、焦点/滚动锁、防双提交、`Idempotency-Key`、写后读回、未知结果安全读回、一次性秘密清理。
- 本次修正：编辑器依赖读取失败显示“读取编辑依赖失败：…”而不是静默丢弃；开发者配额页仍显示分配给自己的 Key 限额（只跳过租户级限额）；非平台成员访问供应商页不再探测平台专属接口；管理审计/请求详情/导出等异步动作统一经错误边界提示。

### 2.2 SQLite 独立运行入口

- 新增 `internal/relay/location.go`：`Location` 与 `ResolveLocation`/`ResolveConfiguredLocation`；命令层用 `os.LookupEnv("SQLITE_PATH")` 区分“未设置”与“设置但为空/空白”，后者报错。
- 六命令（`init/serve/upgrade/backup/restore/reset-password`）共用坐标解析；`SQLITE_PATH` 与显式 `--data-dir` 互斥；相对路径按工作目录；父目录必须存在；目标必须是普通文件，目录/符号链接/空白拒绝；`init`/`restore` 只接受新目标；`serve` 不自动初始化。
- 密钥分离：规范化路径比较加 `os.SameFile` 硬链接判定；禁止密钥等于数据库、`-wal`、`-shm`、`.lock`。
- 锁：自定义布局 `<database>.lock`，默认布局同时持有 `<data-dir>/.lock` 与 `<data-dir>/relay.db.lock`；同库第二实例失败，不同库可并行。
- 权限：`main` 启动 `umask 0077`；新建数据库/密钥/锁/备份 0600、默认数据目录 0700；打开既有安装时把过宽权限收紧到 0600/0700，无法收紧即失败。
- 原子性：`init` 同目录临时库 + `os.Link` 独占发布；`restore` 临时目录校验后硬链接/目录重命名发布；`upgrade` 先备份、单事务迁移、失败保留源；备份输出拒绝数据库/密钥/WAL/lock 同路径且不覆盖。
- `deployment-contract` 增加只读字段 `storage.sqlite_path: true`，`contract_version` 保持 1，不创建文件。

### 2.3 测试与文档

- 新/改 Go 测试：`internal/relay/location_test.go`（坐标、空白、父目录、符号链接/硬链接、权限收紧、备份保护目标、六命令生命周期）、`cmd/model-relay/main_test.go`（`SQLITE_PATH` CLI 生命周期、空值拒绝、`deployment-contract`、schema<3 `serve` 拒绝）、`internal/relay/console_assets_test.go`（摘要、CSP、资产与 schema<3 404）。
- 浏览器：`tests/browser/console.go` 用真实 `bin/model-relay` 的 `init/serve` 与独立 `SQLITE_PATH` 逐视口（1280/1440/390）运行 React 旅程并在重启后读回；`tests/browser/journeys.go` 保留连续旅程；迁移旅程改为 schema2 `/admin/` 404 + 旧凭据真实调用成功，升级后由 `migration-console.mjs` 验证 React 旅程。
- 前端：Vitest/jsdom 覆盖 router、api/epoch、dialog/读回、表、格式化、账单双路径、日志导航、登录密码清理、开发者限额。新增 `web/tests/login.test.tsx`、`web/tests/limits-role.test.tsx`。
- 构建/门禁：`Makefile` 增加 `console-deps/console-build/console-test`，`verify-gates` 在 `vet/test/build` 前构建；`console-test` 依赖 `console-build`；`npm ci --ignore-scripts`（保留 optional 平台二进制）。
- 架构：`architecture.json` 增加 `web` 源根与 `console-shell/shared/features/build` 模块，`web/tests` 排除，文档引用新增 `docs/engineering/console-architecture.md` 与 `docs/engineering/sqlite-lifecycle.md`。
- 文档：README、`docs/local-deployment.md`、`docs/engineering/architecture-checks.md`、`.trellis/spec/frontend/*` 与后端 spec 更新为 React/SQLite 现状；旧原生界面相关驱动与断言标注为退役，替代证据写入 `verification.md` 顶部。

## 3. 本机可执行验证（同一工作树，非最终门禁）

| 项目 | 结果 |
|---|---|
| `make format-check` | 通过 |
| `go mod verify` | 通过 |
| `make architecture-check` | `conformant` |
| `go run ./tests/evidence` | 通过（214 文件摘要） |
| `make console-build` | 通过，`asset-manifest.json` 摘要与 `console_assets_test` 一致 |
| `make console-test`（errorcodes + tsc + vitest） | 通过，13 个测试文件 / 39 项 |
| `node --test tests/browser/*.test.mjs` | 通过，70 项 |
| `make vet` / `make build` | 通过 |
| 定向 `go test -race`（location/console 资产/CLI SQLite/serve 拒绝/deployment contract/upgrade 拒绝/console in-process 合同） | 通过 |
| `go test ./...` 全量 | 53 个用例失败，逐条核对均为 `bind: operation not permitted` / `real HTTP listener unavailable`，无业务断言失败 |

## 4. 沙箱限制与待宿主复核（Blocked，本地不可判定）

原生 Agent 沙箱禁止本地端口监听与 `httptest`。以下门禁在本机只得到“环境不可用”，不记为通过：

- `make verify` 在隔离副本中执行到 `go run ./tests/review-history` 即因监听失败退出（`exit status 2`），因此 `health-history`、`latency-experiment`、真实 HTTP 集成、`make browser` 未在本机完成。
- 需要在宿主固定项目 Connector 上重跑完整 `make verify`：architecture-check、evidence、review-history、health-history、format、module、console-build、vet、frontend-test、`go test -race`、build、latency-experiment、browser（1280/1440/390 真实 Go 服务）。
- 真实供应商联调未配置凭据与模型权限：记为 Not Run，受控 loopback 夹具不冒充供应商证据。#80 出口能力不在本期。

## 5. 交独立 QA 的断言替代（不静默弱化）

| 旧断言/驱动 | 处置 | 替代证据 |
|---|---|---|
| `tests/browser/migration.go`：schema2 兼容安装用旧页面新增对象 | 改为 schema2 `/admin/` 404 + 旧凭据真实 `/v1/chat/completions` 成功；新增对象在显式 `upgrade` 后由 React 旅程验证 | `migration.go` 404 断言、`migration-console.mjs`、升级后 React 读取 |
| `tests/browser/migration-after.mjs` | 退役 | `migration-console.mjs` 与真实 Go 服务浏览器回执 |
| `tests/browser/ui.test.mjs` 密码可见性 | 旧界面已不存在 | `web/tests/login.test.tsx`（提交清空、URL/存储/DOM 不含密码）、`web/tests/dialogs.test.tsx`、`tests/browser/console.mjs` 秘密清理 |
| `tests/browser/*.test.mjs` 源码级断言 | 迁移 | `web/tests/*`、React 源码扫描、真实浏览器旅程 |
| `tests/browser/console-faults.mjs` 拦截 `workspace.js` | 改为拦截管理 API/响应 | 401/403/超时/迟到响应/中断故障注入 |
| `tests/browser/console-visual.test.mjs` 读取 `workspace.html` | 改为读取 React 源码与真实 DOM | 1280/390/1440 无整页横向溢出、对话框与中文文案 |

## 6. 未决

- 完整 `make verify`、双工具审查与独立 QA 未在研发节点完成，需宿主执行并同版复核。
- 前端源码摘要在源码改动后必须重建；本机已重建且资产测试通过。
- 部署宿主缺少 Node 22.12+/npm/Chromium 时由部署阶段记 Blocked，不跳过构建、不复用旧 `dist`。
