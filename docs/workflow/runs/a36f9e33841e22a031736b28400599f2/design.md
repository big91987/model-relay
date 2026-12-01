# Issue #110 设计：Go + React 控制台迁移与独立 SQLite 运行入口

- Run：`a36f9e33841e22a031736b28400599f2`；节点 design；日期 2026-11-27
- 最新 main 冻结点：`70a4f55b5cfd737e0882936ab8f65bbd66fcaed2`
- 前序需求：本 Run `requirements.md`（Ready for Design，6 项可观察 AC）
- 状态：**Design Ready for Development**。本节点只做设计，不实现、不运行 `make verify`、不声明任何 AC 通过。
- 私有前序候选（版本、摘要、本机位置）由平台私有补充提供；本文件不复制其路径或摘要，研发阶段在本机核对后决定复用。

## 1. 目标与稳定不变量

目标结果：现有 Go 网关、管理 API、SQLite schema 与数据不变；生产控制台由 React + TypeScript 覆盖现有十页主操作、路由与对话框；`SQLITE_PATH` 为六条生命周期命令提供一致的独立数据库坐标；简体中文；1280/390 完整旅程与原固定回归在同一候选上通过。

稳定不变量（来自需求，不在设计中重新讨论）：

1. Go 提供唯一产品入口 `/admin/`，Node 只用于构建与测试，不是运行时后端。
2. 服务端身份、租户、角色边界不变；客户端只呈现，不能扩大授权。
3. 数据库 schema 3 与既有业务数据格式不变；React 复用现有管理 API。
4. 受控 loopback 上游只存在于测试并明确标注；生产无假供应商。
5. 真实供应商、#80 代理出口、合并与正式部署不在本期。

## 2. 现状核对（设计所依据的已确认事实）

| 事实 | 证据 |
|---|---|
| 生产控制台是 Go embed 的原生 JS：`workspace.html/css/js`，schema 3 时由 `serveConsoleWeb` 提供 | `internal/relay/web.go:38-64`、`internal/relay/server.go:164-170` |
| 旧 `index.html/app.js/style.css` 只在 schema 1/2 由 `serveWeb` 提供；生产 `serve` 已拒绝非 schema 3 | `internal/relay/web.go:12-36`、`cmd/model-relay/main.go:103-110` |
| 十页由 `workspace.js` 的 `pages`/`renderPage` 驱动，已有租户范围、账单双路径、对话框、一次性秘密、未知写入读回等行为 | `internal/relay/web/workspace.js:3-14, 238-275` |
| 当前坐标只有 `--data-dir`，数据库固定为 `<data-dir>/relay.db`，锁固定为 `<data-dir>/.lock` | `internal/relay/store.go:37-99`、`cmd/model-relay/main.go:27-30` |
| 六条命令已存在，`createConsole`/`UpgradeConsole`/`backup`/`restore` 已有 schema 1/2/3 与备份恢复逻辑 | `cmd/model-relay/main.go:41-146`、`internal/relay/upgrade.go`、`internal/relay/backup.go` |
| 固定验证入口 `make verify` → `go run ./tests/verify` → 隔离副本内 `make verify-gates`；当前前端测试只覆盖原生 JS | `Makefile`、`tests/verify/main.go` |
| 架构检查源根为 `cmd`、`internal`，模块 `console` 指向 `internal/relay/web/**`，语言声明 `go` + `typescript` | `architecture.json` |
| 旧迁移旅程断言 schema 2 兼容安装可继续用旧界面新增对象 | `tests/browser/migration.go:278-295` |
| 当前 main 与本任务前序候选基线之间只多了 #108 的 `.harness/agent-platform` 变更，不触及产品源码 | `4f929ee`、`70a4f55` |

## 3. 目标架构

### 3.1 运行时与入口

```text
浏览器
  └─ GET /, /admin, /admin/, /admin/accept        → Go 返回嵌入的 React 外壳 index.html
  └─ GET /admin/assets/<hashed files>             → Go 返回嵌入的构建静态资产
  └─ /admin/api/*、/v1/*                          → 既有 Go API / 网关（不变）
Go 二进制
  └─ //go:embed all:internal/relay/web/dist       → 构建产物，运行时不读文件系统、不需要 Node
  └─ cmd/model-relay init|serve|upgrade|backup|restore|reset-password
       └─ relay.Location（数据库、密钥、数据目录、是否自定义）
```

- 单一正式入口：schema 3 之外不提供任何 HTML 控制台；`/admin/*` 在 schema 1/2 返回 404，不保留旧兼容页。
- 无 SPA 服务端回退：hash 路由不需要 rewrite；未知 `/admin/...` 保持 404，不伪造页面。
- `index.html` 只加载 `/admin/assets/` 下的构建产物；严格 CSP 下不得内联脚本/样式，不得引用外部源。

### 3.2 React 模块边界

```text
web/src/main.tsx                 启动、挂载
web/src/app/App.tsx              会话、租户、hash 路由、页面组装、全局失效
web/src/app/dialogs.tsx          编辑/详情/一次性秘密/邀请对话框生命周期
web/src/features/<page>.tsx      十页业务 UI、页面内状态、业务 API 调用
web/src/shared/api.ts            唯一管理 API 传输；epoch/用户绑定、Abort、CSRF、幂等键
web/src/shared/context.ts        页面与对话框可用的控制台上下文
web/src/shared/router.ts         hash 解析/生成、未知回退、冷启动规则
web/src/shared/copy.ts           页面标题、说明、中文文案
web/src/shared/format.ts         金额/枚举/表格格式化
web/src/shared/errors.ts         错误分类、迟到响应、作用域失效
web/src/shared/modal-scroll.ts   <dialog> 滚动锁与位置恢复
web/src/shared/ui.tsx            表格、异步体、动作组、事实树等无业务组件
web/scripts/                     Vite 构建、资产清单、源码摘要
```

依赖方向（由 `architecture.json` 强制）：

```text
console-shell  → console-shared, console-features
console-features → console-shared
console-shared → （无）
console-build  → （无）
```

规则：`features` 拥有页面业务 UI、交互状态与清理；`shared` 只提供业务中立的传输、格式化、路由与 UI 原语；`app` 只做组装与会话/租户/路由协调。任何页面不得直接 `fetch`，统一走 `ApiClient`。

### 3.3 路由与会话状态

- 路由格式：`#/<page>?tenant=<id>`；十页稳定 id：`overview`、`models`、`services`、`playground`、`keys`、`tenants`、`limits`、`usage`、`billing`、`records`。
- 服务端入口：`/`、`/admin`、`/admin/`、`/admin/accept` 返回同一 React 外壳；其余 `/admin/*` 404。
- 未知 hash 页面：`history.replaceState` 回 `#/overview`，不渲染死页。
- 刷新、前进/后退：以 `hashchange` 为唯一路由事件源；刷新恢复页面与租户；同页变更保留筛选与分页，页面切换重置分页；租户切换清空筛选、分页、详情与导出。
- 调用测试页冷启动：`#/playground` 在整页加载后回 `overview`。原因：应用 Key 只存在于当前会话输入，刷新后不能把空表单伪装成已恢复的调用页；会话内切页仍可进入 `playground`。
- 邀请令牌：`/admin/accept#<token>` 只在启动时读取一次，读取后 `history.replaceState('/admin')` 去掉令牌；令牌不进入 URL 查询、日志或存储。已有会话接受邀请后按服务端结果继续登录/刷新成员。
- 页面标题、面包屑、侧栏 `aria-current`、租户选择器都与路由同步。

### 3.4 租户、角色与账单契约

- 默认租户：
  - 平台管理员默认“全部租户”（`tenant=""`），可显式选择某租户；
  - 非平台成员默认 `tenants[0]`，只看到服务端返回的成员租户；
  - 当前租户从列表消失时清空；租户为空时，需要租户范围的页面显示“请先选择一个租户”，不发跨租户请求。
- 切换租户的统一失效链：递增 epoch → 中止所有在途请求（含导出）→ 关闭编辑/详情对话框 → 清空敏感输入与详情内容 → 清空筛选与分页 → 重新读取租户列表与当前页。任何迟到响应不得写入新租户视图。
- 角色呈现：平台管理员可管理全局模型/服务/价格/租户；租户管理员可管理本租户 Key、成员、限额；财务观察者只读账单/用量；开发者只看被分配 Key 的限额与用量，租户账单和整租户用量不可见。所有写操作仍由服务端复核。
- 账单双路径是设计约束，不是实现细节：
  - 列表与结账：`GET/POST /admin/api/tenants/{tenant}/bills`，按当前租户。
  - 详情、更正、导出：`GET /admin/api/bills/{bill_id}`、`POST /admin/api/bills/{bill_id}/corrections`、`GET /admin/api/bills/{bill_id}/export`；服务端从账单行解析租户并复核角色，不读取浏览器附带的 `tenant` 查询参数。
  - 前端只用同一个 `billPath(billID, suffix)` 生成账单 ID 路径，禁止用 `tenantPath` 拼 ID 路径；跨租户账单返回 404，开发者访问返回 403。
  - 切换租户时关闭账单详情、中止导出 Blob；旧列表、旧详情、旧导出不得残留。

### 3.5 对话框、秘密与未知结果

- 使用原生 `<dialog>`：打开时焦点进入第一个字段；Escape 在忙时被阻止；关闭后焦点回到触发点；多个对话框按栈维护滚动锁，最后一个关闭时恢复精确滚动位置。
- 编辑对话框：
  - 同步防双提交；每次提交生成 `Idempotency-Key`（`crypto.randomUUID()`）；
  - 成功后关闭对话框并读回当前范围，状态为“写入已确认；正在读取当前事实”；读回失败提示“不要重复写入”；
  - 网络错误/结果未知时，保留操作标识并提供 `operations/{id}` 安全读回；不得自动重试写操作；
  - 迟到响应由 epoch + 当前用户 + AbortController 丢弃。
- 敏感值：一次性 API Key/邀请链接只在秘密对话框显示，关闭、切租户、退出、刷新或 `pagehide` 后不可恢复；输入框使用 `type=password` + 显式显示/隐藏；不写 `localStorage`、`sessionStorage`、URL、日志或通知。
- 403 时清空敏感内容；401 时完整退出并回到登录；登录密码输入在提交后清空。

### 3.6 SQLite 运行入口

新增 `relay.Location` 与解析函数，命令层读取 `SQLITE_PATH`，`relay` 包不读环境变量，保证单测可注入：

```text
Location{ Database, KeyFile, DataDir, Custom }
--data-dir 默认布局：Database=<data-dir>/relay.db，DataDir=<data-dir>，Custom=false
SQLITE_PATH 自定义：Database=解析后的绝对文件，KeyFile=--key-file，DataDir=数据库父目录，Custom=true
```

六条生命周期命令（`init/serve/upgrade/backup/restore/reset-password`）共用同一解析与锁定逻辑；详细路径、权限、锁、原子发布与失败清理见 [sqlite-lifecycle.md](sqlite-lifecycle.md)。

## 4. 关键设计决策

| 决策 | 备选 | 理由 | 后果 |
|---|---|---|---|
| React 构建产物嵌入 Go 二进制，`dist` 不提交 | 运行时读目录；提交 dist | 单一二进制、无 Node 运行时、无陈旧文件 | Go 构建/test 前必须 `make console-build` |
| hash 路由，服务端无 SPA 回退 | History API + rewrite | 不扩大 Go 路由面；刷新/后退天然可用；未知路径 404 | URL 带 `#`；深链只到页面+租户 |
| 旧生产控制台与 schema1/2 兼容页从产品入口退役 | 保留旧页作为备份入口 | 需求要求唯一正式入口；旧页只曾用于 schema<3 | 旧资源删除；迁移旅程断言需改写并由 QA 判定 |
| 管理 API 不新增/不改业务语义，React 复用 | 为新 UI 做新 API | 保持服务端边界与既有回归 | UI 受现有 API 能力约束 |
| 账单列表走租户路径，详情/更正/导出走账单 ID | 全部走租户路径 | 账单 ID 是服务端可复核的权威定位；避免浏览器提供租户 | 两类路径契约必须分别测试 |
| `SQLITE_PATH` 与显式 `--data-dir` 互斥 | 后者覆盖前者 | 避免“以为用了专属库实际没有” | 同时出现即失败，错误信息明确 |
| 自定义数据库锁为 `<database>.lock`；默认布局另保留 `<data-dir>/.lock` | 只用目录锁 | 锁绑定数据库文件；不同库可并行 | 同库第二实例拒绝；默认布局兼容旧锁 |
| `init`/`restore` 用同目录临时文件 + 原子独占发布 | 直接写目标 | 失败不留下半成品，不覆盖 | 目标已存在即拒绝；失败清理本次产物 |
| 构建依赖用 `npm ci --ignore-scripts`（保留 optional 平台二进制） | `--omit=optional` | Vite/Rollup 平台二进制是 optionalDependencies，省略会构建失败 | 依赖锁定、禁用生命周期脚本；需 Node 22.12+ |
| `make verify` 是唯一固定门禁 | 单独 node/go 命令 | 防止跳过构建或浏览器 | 缺 Node/Chromium 即失败/Blocked，不算通过 |

决策状态：以上为实现层设计决策，按用户已授权的自动推荐采用；不改变需求中的产品边界。若研发发现与现有 API 能力冲突，应回到设计/需求而不是在客户端伪造。

## 5. 十页对等与迁移

十页对等矩阵、每页 API/主操作/对话框/空态失败忙态、旧测试到新测试的映射见 [console-parity.md](console-parity.md)。要点：

- 十页全部由 React feature 组件实现，侧栏、hash URL、未知回退、刷新、前进/后退、租户选择均可用。
- 保留人员/租户/成员、Key、预算/限额、模型路由、供应商、用量、定价账单、调用日志的真实功能，不以静态页或演示数据替代。
- 原有行为断言不得静默删除：因技术栈替换而改写时，必须逐条列出旧断言、替代断言/证据与原因，交独立 QA 判定。

## 6. 旧控制台与 schema 2 测试专用界面的处置

**删除**：`internal/relay/web/index.html`、`app.js`、`style.css`、`workspace.html`、`workspace.css`、`workspace.js`。生产入口不再提供旧原生控制台，也不存在第二演示入口。

**保留（仅测试）**：

- `tests/browser/legacy/main.go`：测试夹具，用 `relay.New` 直接承载 schema 2 安装，验证迁移前 API/旧凭据；不是产品入口。
- `tests/browser/schema2/main.go`：测试夹具，执行 schema 2→3 兼容升级。

**服务端行为**：`ServeHTTP` 对 `/`、`/admin*` 仅在 schema 3 提供 React 外壳；schema 1/2 返回 404。生产 `serve` 本已拒绝非 schema 3，因此不改变生产可用路径，只关闭测试夹具中的旧页面旁路。

**必须改写的既有断言及替代证据**（交独立 QA 判定）：

| 旧断言 | 处置 | 替代证据 |
|---|---|---|
| `tests/browser/migration.go`：schema 2 兼容安装用旧页面新增对象 | 改为：schema 2 安装 `/admin/` 返回 404 且旧凭据仍能完成真实 `/v1/chat/completions`；新增对象在显式 `upgrade` 到 schema 3 后由 React 旅程验证 | 该文件的 404 状态断言；`migration-console.mjs` 的升级后 React 旅程；Go CLI/行快照迁移测试 |
| `tests/browser/migration-after.mjs` 旧页面新对象旅程 | 退役/替换为升级后 React 旅程 | `migration-console.mjs`、真实 Go 服务浏览器回执 |
| `tests/browser/ui.test.mjs` 基于 `app.js` 的密码可见性断言 | 旧界面仅 schema<3；生产 schema 3 无此控件 | React 登录测试：密码不出现在 URL/存储/日志；提交后清空；401 退出；QA 确认不减少生产行为 |
| `tests/browser/*.test.mjs` 读取 `workspace.js/html` 的源码级断言 | 迁移到 `web/tests/*` 组件测试 + React 源码扫描 + 真实浏览器 | 见对等矩阵的测试映射；语义断言保留，选择器更新 |
| `tests/browser/console-faults.mjs` 拦截 `workspace.js` | 改为拦截 `/admin/assets/*.js` 或按响应类型拦截 | 故障注入仍覆盖 401/403/超时/迟到响应/中断 |
| `tests/browser/console-visual.test.mjs` 读取 `workspace.html` | 改为 React 渲染后的 DOM/截图断言 | 1280/390/1440 无整页横向溢出、对话框完整、中文文案 |

任何一项若无法提供等价替代，应保留原断言或回到设计，不能以“已换框架”为由弱化。独立 QA 对本表逐项判定。

## 7. 构建、嵌入与架构检查

### 7.1 依赖与构建

- `web/` 为 Vite + React 19 + TypeScript 工程；所有版本锁定在 `package-lock.json`（React、React DOM、Vite、@vitejs/plugin-react、TypeScript、Vitest、Testing Library、jsdom、Playwright）。
- `npm ci --ignore-scripts --no-audit --no-fund`，不省略 optional（Vite/Rollup 平台二进制需要）；生命周期脚本禁用；不使用全局模块或 `NODE_PATH`。
- 构建：`node web/scripts/console-build.mjs` → `vite build --config web/vite.config.ts` → `asset-manifest.mjs` 写 `internal/relay/web/dist/asset-manifest.json`。
- `web/vite.config.ts`：`root=web`、`base=/admin/`、`outDir=../internal/relay/web/dist`、`emptyOutDir=true`、`assetsInlineLimit=0`、`sourcemap=false`、`target=es2020`。
- `dist`、`web/dist`、`.console-deps.stamp` 加入 `.gitignore`；仓库不提交构建产物。
- 源码摘要：`web/scripts/source-digest.mjs` 对 `web/src/**`（排除测试）、`web/index.html`、`web/tsconfig.json`、`web/vite.config.ts`、构建脚本、根 `package.json`/`package-lock.json` 计算 SHA-256；清单写入 dist。Go 测试重算同一摘要，不一致即失败（源码变化未重建 → 红灯）。

### 7.2 Go 嵌入与资产服务

```go
//go:embed all:web/dist
var assets embed.FS
```

- `dist` 缺失时 Go 编译失败，这是有意的红灯；不得提交占位 dist 或回退到旧页面。
- `/admin/assets/` 只服务清单中的普通文件；拒绝 `..`、绝对路径、非规范路径；未知资产 404。
- Content-Type 显式映射 html/js/css/svg/font/png/json；入口必须 `text/html`，避免浏览器下载。
- 保持现有 CSP：`default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self'`。

### 7.3 目标 `architecture.json`

`source_roots` 必须指向实际存在的目录，因此**本设计节点不提前修改** `architecture.json`；研发在 `web/` 源码同批落地时应用以下声明，并立即运行 `make architecture-check`：

```json
{
  "source_roots": ["cmd", "internal", "web"],
  "languages": ["go", "typescript"],
  "exclude": [
    "**/*_test.go",
    "web/tests/**",
    "web/**/*.test.ts",
    "web/**/*.test.tsx",
    "web/**/*.test.mjs"
  ],
  "documents": [
    "AGENTS.md",
    "docs/roadmap.md",
    "docs/engineering/architecture-checks.md",
    "docs/engineering/console-architecture.md",
    "docs/engineering/sqlite-lifecycle.md"
  ],
  "modules": [
    {"name": "startup", "paths": ["cmd/**"], "allow": ["relay"]},
    {"name": "relay", "paths": ["internal/relay/*.go"], "allow": []},
    {"name": "console-shell", "paths": ["web/src/app/**", "web/src/main.tsx"], "allow": ["console-shared", "console-features"]},
    {"name": "console-shared", "paths": ["web/src/shared/**"], "allow": []},
    {"name": "console-features", "paths": ["web/src/features/**"], "allow": ["console-shared"]},
    {"name": "console-build", "paths": ["web/vite.config.ts", "web/scripts/**"], "allow": []}
  ]
}
```

保留现有四项 `review_checks`，把 `frontend_features` 的要求改为 React 边界语义：features 只依赖 shared，shared 不依赖 app/features，shell 负责路由组装。`web/index.html`、`web/src/styles/**` 由工具识别为 assets；`web/tests/**` 排除依赖规则但仍可进入模型评审上下文。

### 7.4 `make verify` 组成

最终门禁顺序（详见 [verification-plan.md](verification-plan.md)）：

```text
make verify
  └─ go run ./tests/verify
       隔离复制候选 → 清空 NODE_PATH/npm 配置 → 核对源码摘要
       → make verify-gates
            architecture-check → evidence → review-history → health-history
            → format-check → go mod verify
            → console-build（npm ci + vite + asset manifest）
            → vet → frontend-test（errorcodes + tsc + vitest + node --test）
            → test（go test -race）→ build → latency-experiment → browser
```

- `vet`、`test`、`build` 依赖 `console-build`；`browser` 依赖 `build`。
- `frontend-test` 先 `console-deps` 再执行 `console-test`，然后运行现有 Playwright Node 测试。
- 任何一步失败非零退出；缺 Node、缺 Chromium、监听失败、依赖安装失败都不得记为通过。

## 8. 实施顺序与停点

1. **基线核对与候选复用**：当前分支确认 `70a4f55`；在本机私有材料中核对前序候选版本/摘要，按 [verification-plan.md](verification-plan.md) 的复用流程比较当前分支差异；不把私有材料写入仓库。
2. **SQLite 坐标层**：`Location`/`ResolveLocation`/六命令接入/锁与原子发布；先补单测与真实 CLI 测试，保持默认 `--data-dir` 行为兼容。
3. **React 工程**：`web/` 源码、构建脚本、摘要、嵌入、资产服务；删除旧资源；schema<3 返回 404。
4. **十页迁移**：按对等矩阵逐页落地，先 `shared` 再页面；每页同时迁移对应测试断言。
5. **测试与文档**：更新 `tests/verify`、`tests/evidence`、`tests/browser`、`Makefile`、`.trellis` 前端规范、README/local-deployment/architecture-checks、新工程文档。
6. **门禁**：目标单测通过后在宿主固定 Connector 执行完整 `make verify`；双工具审查与独立 QA 同版复核；失败项修复后全量重跑。

每步以可运行证据结束；不得以“设计完成”“组件测试通过”代替完整门禁。

## 9. 风险、未决与 Blocked

| 项 | 类型 | 处置 |
|---|---|---|
| 前序候选基线早于当前 main | 实现风险 | 本机核对并 rebase；当前 main 差异仅在 `.harness`，预期无产品冲突；冲突时以当前 main 产品代码为准并重跑 |
| 迁移旅程旧页面断言改写 | QA 风险 | 见第 6 节逐条替代证据；独立 QA 判定，不能静默弱化 |
| 构建需要 Node 22.12+ | 环境前提 | 部署准备宿主缺失即 Blocked，不跳过构建、不复用旧 dist |
| 网络文件系统上的 SQLite/flock | 运行约束 | 不支持；不自动探测，文档明确要求本地磁盘；测试只覆盖本地临时目录 |
| 真实供应商 | 范围外 | 无凭据/模型权限即 Not Run/Blocked；受控 loopback 夹具不冒充 |
| #80 代理出口 | 范围外 | 不在本期 |
| 原生沙箱不能监听 | 证据边界 | 完整门禁交宿主固定 Connector；沙箱结果不作为通过 |

## 10. 设计输入闭合

| 需求 §6 要求 | 闭合位置 |
|---|---|
| 1 十页对等矩阵、旧界面处置、断言改写 | [console-parity.md](console-parity.md)、本文第 6 节 |
| 2 hash 路由/刷新/令牌/调用测试页/对话框 | 本文 3.3、3.5；对等矩阵“全局交互” |
| 3 默认租户、切换失效、账单双路径 | 本文 3.4 |
| 4 `SQLITE_PATH` 路径/权限/锁/六命令/升级恢复 | [sqlite-lifecycle.md](sqlite-lifecycle.md) |
| 5 版本锁定、dist 不提交、摘要、嵌入、架构边界、verify | 本文第 7 节；[verification-plan.md](verification-plan.md) |
| 6 测试隔离 | [verification-plan.md](verification-plan.md) |
| 7 文档引用完整性 | [verification-plan.md](verification-plan.md) 第 6 节 |
| 8 部署宿主 Node 前置 | [verification-plan.md](verification-plan.md) 第 7 节 |

## 11. 交研发

按本文件、对等矩阵、SQLite 契约与验证计划实施。优先核对并复用平台私有补充提供的前序候选，但必须对当前分支差异、React 兼容、当前租户账单与 SQLite 升级重新复核，并在同一候选上重新执行完整 `make verify`、双工具审查与独立 QA。设计未实现代码、未运行验证、未声明 AC 通过。
