# 【产品功能】控制台支持浅色、深色与跟随系统主题

此前控制台只有一套硬编码的浅色外观，夜间使用刺眼，也没有任何主题入口或记忆能力。现在登录页、邀请页与全部业务页面都可以在「浅色 / 深色 / 跟随系统」之间即时切换，选择会保存在本机并在刷新、重开标签、重启浏览器后保持；跟随系统时随操作系统主题实时变化，固定模式不受系统变化影响。

关联 Issue：https://github.com/big91987/model-relay/issues/142（批次 #81 第 06 项，承接原 #87；前置需求 01 已由 #110 / PR #140 合入）。

## 改了什么

- **三模式与入口**：新增 `ThemePicker`（`role="radiogroup"` + 三个原生 radio），未登录的加载态 / 登录页 / 邀请页固定渲染在右上角，登录后在 header 渲染唯一实例；选中态同时用文字标签、原生 `checked` 与背景/字重表达，键盘可达。
- **单一主题契约**：解析后的主题只在文档根级表达一次——`data-theme`（`light|dark`）、`data-theme-mode`（`light|dark|system`）与 CSSOM `color-scheme`；两套语义 token 在 `web/src/styles/theme.css`，`app.css` 的颜色字面量全部替换为 `var(...)`，页面组件不再各自定义主题色。
- **持久化与系统监听**：只写 `localStorage["model-relay.theme"]` 的枚举值，不存账号、租户、页面数据或秘密；无值/非法值按 `system` 且不回写；仅 `system` 模式挂 `matchMedia('(prefers-color-scheme: dark)')`，离开跟随模式即清理。读写异常被 `try/catch` 降级，当前会话仍生效。
- **首帧无闪回**：新增 `web/src/app/theme-preflight.ts` 作为唯一首帧作者源（复用 `shared/theme.ts` 规则），由 `web/scripts/theme-init-build.mjs` 打包为 `dist/assets/theme-init.js`，在 `web/index.html` 的 `<head>` 最前以同源阻塞脚本加载，先于 module 入口与 React 挂载；不引入内联脚本，CSP `script-src 'self'` 保持不变。
- **全表面覆盖**：登录卡片、十一页工作台、表格、原生 `<dialog>` 与遮罩、Playground `pre`/对话、错误与空态、徽标、原生表单控件与滚动条、视频任务预览与原生 `<video controls>` 均改用共享 token 或由根 `color-scheme` 驱动。
- **测试与文档**：新增 `web/tests/theme.test.tsx`（三模式、持久化、非法值、存储失败、监听清理、首帧 bundle 契约）与 App 测试 harness；扩展 `tests/browser/console.mjs` 的 `console-theme` 旅程与深色表面采样，既有 context 显式锁定浅色基线；`docs/engineering/console-architecture.md` 增加主题契约章节。
- **范围**：纯前端，无 Go API、schema、表、权限、日志或服务端偏好变更；唯一 Go 改动是 `internal/relay/console_assets_test.go` 的资产/首帧契约断言。`architecture.json` 未修改。

## 如何验证

在仓库根目录按顺序执行：

```bash
make console-build          # Vite 构建 + 生成 dist/assets/theme-init.js
make verify-change          # 项目固定增量回归（含 full-quick 与 relay race）
node --test tests/browser/*.test.mjs
```

浏览器旅程由项目浏览器工具在真实 Go 服务（in-process production handler）、临时 SQLite 与受控 loopback 测试上游上执行，覆盖 390 / 1280 / 1440 三个视口；也可单独运行 `console-theme`、`console-real-go-ui`、`console-faults`、`console-editor-interruption`。手工复验：打开 `/admin/` → 右上角切换三种模式 → 刷新、关闭重开标签、重启浏览器；在「跟随系统」下改动操作系统主题，页面应即时跟随，固定模式下不变。

### 实际执行结果（同版候选）

被验版本：head `56cb2f23f69f4255138275aeffb18dcf01c347a8` + 工作树候选，`working_tree_sha256=fb11221615c9db26ba0b0a7f96e95d7d4adb3c4247bf9a3d593786d0ee74b96b`（files=240）。

| 检查 | 命令 / 执行 | 结果 |
|---|---|---|
| 固定增量回归 | tests 执行 15：`make verify-change`（base `56cb2f2`） | exit 0；`full-quick` + `go-relay`（`go test -race ./internal/relay`）通过；source/candidate unchanged |
| 架构审查 | code_review 执行 16（candidate `ff2387bb…`） | exit 0；`archcheck=0`；`architecture_model_status=no_findings`；regressions/unresolved/advisories 均为 0 |
| 独立 QA | QA 执行 17，报告 [acceptance-report.md](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/acceptance-report.md) | **Go**，无 P0–P3；AC-1～AC-8 全部 Pass |
| 独立 QA 补充 | QA 执行 19，报告 [acceptance-supplement.md](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/acceptance-supplement.md) | **Go（维持）**；浏览器进程级重启与深色下切换租户两项缺口已实测关闭 |
| 浏览器旅程 | 项目浏览器工具，390 / 1280 / 1440 | `console-theme`、`console-real-go-ui`、`console-editor-interruption`、`console-faults` 全部 passed，无 `pageerror` |
| 对比度 | QA 独立计算 40 组 token 对 + 运行期反向校验 | 全部达标；浅色正文最低 4.77:1，深色正文最低 8.11:1 |
| 组件/契约 | `vitest`（theme/artifact/login）20 用例；Go 资产契约；`node --test tests/browser/*.test.mjs` 70 passed | 全部通过 |

首帧四组合（`stored_dark_os_light`、`stored_light_os_dark`、`system_os_dark`、`system_os_light`）在挂起 module 入口、`#root` 子节点为 0 时采样，根属性与 `color-scheme` 已就绪，见 `qa/evidence/qa-theme-{390,1280,1440}.json`。

## 改动前后

截图均来自候选真实 Go 服务旅程（临时 SQLite、旅程自建租户 / 模型 / Key、受控 loopback 测试上游），视口 1280×900；浅色基线图在任务起点 `56cb2f2` 上以同一命令重建，测试数据与场景一致。Key 输入框为密码掩码，无真实供应商数据。

| 场景 | 改动前（基线 `56cb2f2`，浅色） | 改动后（候选，浅色 / 跟随系统解析浅色） |
|---|---|---|
| 登录页与主题入口 | ![改动前登录页](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/before-login-1280.png?raw=true) | ![改动后登录页](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/after-login-1280.png?raw=true) |
| API Keys 表格 | ![改动前表格](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/before-keys-table-1280.png?raw=true) | ![改动后表格](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/after-keys-table-1280.png?raw=true) |
| 调用测试 Playground 代码/对话 | ![改动前代码输出](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/before-playground-code-1280.png?raw=true) | ![改动后代码输出](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/after-playground-code-1280.png?raw=true) |
| 请求详情弹窗 | ![改动前详情弹窗](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/before-detail-dialog-1280.png?raw=true) | ![改动后详情弹窗](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/after-detail-dialog-1280.png?raw=true) |
| 视频任务列表 | ![改动前视频列表](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/before-video-list-1280.png?raw=true) | ![改动后视频列表](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/after-video-list-1280.png?raw=true) |

浅色外观保持既有基线；设计有意调整了 6 个不满足 WCAG AA 的辅助色 token（`--text-muted`、`--text-table-head`、`--text-label`、`--text-faint`/`--text-sidebar-meta`、`--border-control`、`--focus-ring`），均不在既有精确 `rgb()` 断言覆盖范围内，未删除或弱化任何断言，逐项理由见 `design.md` §4.1。

深色表面（该能力此前不存在，故无“改动前”；均由候选旅程在深色下实跑）：

| 场景 | 视口 | 截图 |
|---|---|---|
| API Keys 表格 | 1280 | ![深色表格 1280](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/after-dark-table-1280.png?raw=true) |
| API Keys 表格（横向滚动） | 390 | ![深色表格 390](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/after-dark-table-390.png?raw=true) |
| 创建 Key 弹窗与遮罩 | 1280 | ![深色弹窗 1280](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/after-dark-dialog-1280.png?raw=true) |
| 创建 Key 弹窗（窄屏） | 390 | ![深色弹窗 390](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/after-dark-dialog-390.png?raw=true) |
| Playground 429 错误状态 | 1280 | ![深色错误状态](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/after-dark-error-1280.png?raw=true) |
| 视频任务详情与原生播放器 | 1280 | ![深色视频播放器](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/development/evidence/after-dark-video-player-1280.png?raw=true) |

### 三种模式实测（独立 QA）

| 模式 | 实测截图 | 观测 |
|---|---|---|
| 跟随系统 | ![跟随系统](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/evidence/qa-login-1280.png?raw=true) | OS 浅色 → `data-theme=light`、`data-theme-mode=system`、`color-scheme=light`；OS 深色 → dark（首帧 `system_os_dark`） |
| 浅色（固定） | ![浅色](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/evidence/qa-restart-after-light.png?raw=true) | 浏览器进程重启后仍为 light，存储 `light` |
| 深色（固定） | ![深色](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/evidence/qa-restart-after-dark.png?raw=true) | 浏览器进程重启后仍为 dark，重启首帧 `data-theme=dark`、`#root` 子节点 0，存储 `dark` |

QA 独立复验的代表性表面（1280 / 390）：

| 场景 | 1280 | 390 |
|---|---|---|
| 表格 | ![QA 深色表格 1280](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/evidence/qa-dark-table-1280.png?raw=true) | ![QA 深色表格 390](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/evidence/qa-dark-table-390.png?raw=true) |
| 弹窗 | ![QA 深色弹窗 1280](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/evidence/qa-dark-dialog-1280.png?raw=true) | ![QA 深色弹窗 390](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/evidence/qa-dark-dialog-390.png?raw=true) |
| Playground 错误 | ![QA 深色错误](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/evidence/qa-dark-playground-error-1280.png?raw=true) | — |
| 视频详情 | ![QA 深色视频](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/evidence/qa-dark-video-1280.png?raw=true) | — |
| 深色下切换租户 | ![QA 深色租户切换](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/evidence/qa-dark-tenant-switch-1280.png?raw=true) | — |

浏览器进程重启证据（关闭前 → 同一持久配置重启后）：![重启前深色](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/evidence/qa-restart-before-dark.png?raw=true) → ![重启后深色](https://github.com/big91987/model-relay/blob/workflow/5cc01461cf5ea4dd247ec30ba63b0811/docs/workflow/runs/5cc01461cf5ea4dd247ec30ba63b0811/qa/evidence/qa-restart-after-dark.png?raw=true)

## 说明与限制

- **原生控件像素**：`<video>` 控件、`select` 弹层与滚动条的具体外观由 Chromium 按根 `color-scheme` 渲染；已断言 `color-scheme: dark`、深色容器与截图，不承诺跨浏览器像素一致（设计假设 A5）。
- **QA 环境限制**：QA 沙箱禁止 TCP/IPv6/Unix `bind`（EPERM），Chromium 需 `--single-process --no-zygote --disable-crashpad --disable-breakpad`。因此 AC-2.1 的进程重启由 Playwright 路由供给候选真实构建资源（非 Go serve），AC-2.2 的租户切换经仓库外 stdio 桥传输，但后端是真实 `relay.New` handler、产品 `init` 创建的隔离 SQLite 与真实管理员登录/API；不是 mock 或静态推断。可执行脚本与临时持久配置均在仓库外，交付目录只保留脱敏 JSON、日志与截图。
- **重复验证边界**：QA 复用执行 15 固定增量回归与执行 16 架构审查的同版回执，按回退要求未重跑三视口/固定回归/架构；QA 另独立执行了主题组件测试、Go 资产契约与三视口 `console-theme` 旅程。完整 `make verify` 由宿主流程把关，本 PR 不替代该门禁。
- **真实供应商**：主题能力无供应商依赖，报告标注 N/A；浏览器旅程使用受控 loopback 测试上游（`provider=controlled_http_not_supplier`），不表述为真实厂商验证。
- **未执行**：原生 `<video>` 控件内部像素未断言；登录错误提示未单独截图（与其他 `.error` 共用 `--danger-*` token，深色错误块已实测 8.88:1）。

## 待确认事项

- 本 PR 仅提交候选与验收材料，**尚未合并、未部署**；合并与部署时间由平台与人工分别记录。
- 合入前需核对最新 main 与同版证据（head `56cb2f23…`、工作树 `fb112216…`）；若 main 有新提交，需重新执行 `make verify-change` 与架构审查。
- 既有回归与架构审查回执、独立 QA 报告均已随本交付目录留存，可直接引用。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
