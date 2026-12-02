# Issue #142 研发实现：控制台浅色 / 深色 / 跟随系统主题

- Run：`5cc01461cf5ea4dd247ec30ba63b0811`；节点 development；执行 8（实现）、11（模块归属返工）与 14（架构模型返工）；日期 2026-12-02
- 起点：main `56cb2f23f69f4255138275aeffb18dcf01c347a8`（工作分支 `workflow/5cc01461cf5ea4dd247ec30ba63b0811`）
- 设计输入：`../design.md`（执行 7，执行 14 同步实现结构）。纯前端新增：未新增 Go API、schema、表、权限、日志或服务端主题偏好。执行 11 曾把首帧脚本路径补入 `architecture.json`；执行 14 把首帧改为由 `web/src/app/theme-preflight.ts` 打包生成，`architecture.json` 回到主干版本（见 §9）。
- 结论：**实现完成**。三种模式、持久化、系统监听边界、首帧应用、全表面 token 与 390px 可用均已落地；主题规则单一作者源，React 状态由壳层唯一 Provider 持有。组件测试、构建、Go 资产契约与本机 `make architecture-check` 均通过；`make verify-change` 的宿主固定回归待测试节点执行（本沙箱禁止本地监听，见 §5.7）。

## 1. 改动清单

| 文件 | 改动 |
|---|---|
| `web/src/app/theme-preflight.ts`（新增） | 首帧阻塞脚本作者源：接线浏览器环境并调用 `shared/theme.ts` 的 `applyBootTheme`；由构建打包为 `dist/assets/theme-init.js` |
| `web/scripts/theme-init-build.mjs`（新增） | 用 esbuild 把 preflight 入口打成 IIFE，写 `internal/relay/web/dist/assets/theme-init.js`（Vite 清空 dist 之后、资产清单之前） |
| `web/index.html` | `<head>` 最前引用 `/admin/assets/theme-init.js`（CSP 保持 `script-src 'self'`，无内联脚本） |
| `web/src/shared/theme.ts`（新增） | 唯一模式解析/存储键/系统偏好/根属性规则实现；持久化与媒体查询为注入参数，仅浏览器适配器接触 `localStorage`/`matchMedia` |
| `web/src/app/theme.tsx`（新增） | 唯一主题状态 owner：`ThemeProvider`（可注入 `ThemeEnvironment`）与 `useTheme`；`main.tsx` 挂载一次 |
| `web/src/shared/ui.tsx` | 新增纯展示 `ThemePicker`（接收 `mode`/`onChange`，原生三 radio + label，`role=radiogroup aria-label=主题`） |
| `web/src/app/App.tsx` | 读取一次 `useTheme`；loading / 登录 / 邀请页在卡片后渲染 `auth-theme` 选择器；工作台 header 在退出前渲染唯一 `header-theme` 选择器 |
| `web/src/styles/theme.css`（新增） | 浅/深两套语义 token；浅色保留基线，6 项 WCAG AA 调整按设计 §4.1 |
| `web/src/styles/app.css` | 全部颜色字面量替换为 `var(...)`；`dialog` 显式 `background/color`；新增选择器样式 |
| `web/src/main.tsx` | 以唯一 `ThemeProvider` 包裹 `App`；先导入 `theme.css` 再 `app.css` |
| `web/scripts/source-digest.mjs` | 摘要覆盖 `web/src/**` 与 `theme-init-build.mjs`（首帧作者源在 `web/src/**` 内） |
| `web/scripts/asset-manifest.mjs` | 入口选择显式排除 `assets/theme-init.js`；该文件仍列入 `files` |
| `internal/relay/console_assets_test.go` | Go 侧摘要与 JS 侧一致；保留首帧脚本先于 module 入口、构建产物存在、200/JS 类型与 manifest 归属断言 |
| `tests/change-rules.json` | `react-shared` 覆盖 `web/src/app/**`（含 preflight）与 `web/src/shared/**` |
| `web/tests/artifact.test.ts` | 精确放开唯一存储文件；保留首帧脚本先于入口的构建契约 |
| `web/tests/theme.test.tsx`（新增/增强） | 主题契约/控件/降级/监听/首帧 bundle 单测；新增注入 `ThemeEnvironment` 的持久化失败与偏好变化用例 |
| `web/tests/app-harness.tsx`（新增） | App 级测试共享唯一 `ThemeProvider` 包装 |
| `tests/browser/console.mjs` | 既有 context 显式 `colorScheme:'light'`；新增 `console-theme` 旅程；主线新增深色表面采样、邀请页/退出后选择器断言与登录页截图 |
| `tests/browser/journeys.mjs` | continuous context 显式浅色基线 |
| `docs/engineering/console-architecture.md` | 主题契约与模块表同步单源/单 owner/首帧生成方式 |
| `docs/engineering/architecture-checks.md` | 模块说明同步首帧作者源归属与生成物边界 |
| `architecture.json` | 执行 11 曾加入首帧脚本路径；执行 14 因改为 dist 生成物而回到主干版本（无 ignore/放宽） |

## 2. 契约落点

- 根级唯一表达：`data-theme`（解析结果）、`data-theme-mode`（保存模式）、`style.colorScheme`（原生控件/滚动条/画布）。组件只渲染模式并调用 `setMode`。
- 存储键 `model-relay.theme`，只存 `light`/`dark`/`system`。无值/非法值按 `system` 且加载不回写；只有显式选择写存储；读写异常 `try/catch` 降级，当前会话仍生效。
- `system` 才挂 `matchMedia('(prefers-color-scheme: dark)')` 监听，离开该模式在 effect cleanup 移除；迟到事件被根 `data-theme-mode` 守卫拒绝。
- 选择器：未登录/邀请/加载态固定右上 `auth-theme`，置于卡片之后以保持既有 Tab 顺序；登录后仅在 header 渲染一个实例。390px 下 `flex-wrap`，无横向溢出。

## 3. 契约演进（不弱化既有保护）

1. **存储契约放宽**：`web/tests/artifact.test.ts` 原禁止 `web/src/**` 出现任何 `localStorage|sessionStorage|indexedDB`。主题持久化是 AC-2 的必要能力，现仅放行 `web/src/shared/theme.ts`，并新增正向断言：键字面量为 `model-relay.theme`、不得出现 `sessionStorage|indexedDB|document.cookie`；其余文件仍全禁。`login.test.tsx` 的“登录后存储为空/不含密码”与旅程的 `secret-free-screenshot` 断言保持通过（默认不写，仅显式选择写）。
2. **CSP 内联脚本正则演进**：原正则 `<script…>…</script>` 在出现第二个同源外部脚本后会把两个标签误判为内联脚本。现按标签逐个性解析：**无 `src` 的脚本仍判失败**；两个同源外部脚本（首帧脚本 + module 入口）合法。CSP 头未改。
3. **构建摘要**：`web/src/**`（含首帧作者源 `app/theme-preflight.ts`）与 `web/scripts/theme-init-build.mjs` 纳入 `source-digest.mjs` 与 Go `consoleSourceDigest`；入口选择排除生成物 `theme-init.js`，避免固定名 bundle 被误判为 module 入口。
4. **选测**：`react-shared` 覆盖 `web/src/app/**`（含 preflight）与 `web/src/shared/**`；生成脚本命中 `toolchain`，改动会跑组件测试与三视口旅程。
5. 现有浅色精确 `rgb()` 断言未删除/未弱化：所用 token 值与原值一致；6 项 AA 调整的 token 不在这些断言覆盖范围内。

## 4. AC → 测试与已执行结果

| AC | 持久用例 | 已执行结果 |
|---|---|---|
| AC-1.1 入口/三选项/可访问 | `web/tests/theme.test.tsx`「offers three labelled, keyboard-operable radios…」；`console.mjs`：登录页/header/邀请页/退出后各恰有 1 个 `radiogroup`「主题」，三 radio 可点 | 单测通过；三视口旅程通过 |
| AC-1.2 首次默认 | 单测「switches immediately…」初始 system+OS 深；浏览器 `theme-*.json` `default_system_light`、`system_os_dark` 首帧 | 通过 |
| AC-1.3 即时切换 | 单测三模式即时根属性/checked/存储；浏览器切换后立即断言 | 通过 |
| AC-1.4 非法值 | 单测「treats a missing, corrupt or unreadable value…」；浏览器 `invalid_value`，存储仍为 `sepia` 且无 pageerror | 通过 |
| AC-2.1 刷新/重开 | 浏览器 `reload_and_reopen`（reload + 同 context 新标签） | 通过 |
| AC-2.2 生命周期无关 | 主旅程登录→业务→退出后主题不变且选择器仍在；成员/观察者 context 独立 | 通过 |
| AC-2.3 存储降级 | 单测 setItem/getItem 抛错；浏览器重写 `Storage.prototype` 后选择仍生效、刷新回默认 | 通过 |
| AC-2.4 清除即默认 | 浏览器主题旅程结束移除键并回 system；单测无值时 system | 通过 |
| AC-3.1/3.2/3.4 | 单测「follows live system changes only in system mode…」；浏览器 `emulateMedia` 实时切换、固定模式隔离、监听清理 | 通过 |
| AC-3.3 保存模式 | 浏览器断言存储为枚举；首帧 `stored_dark/dark`、`stored_light/light` | 通过 |
| AC-4.1/4.2 | 登录/邀请/十一页全部经 token；主旅程 `all-pages` 浅色与深色均无溢出 | 通过 |
| AC-4.3 表格 | 深色采样 `th` 8.11:1、`td` 13.09:1；`.table-wrap` 背景 `rgb(23,29,39)` 非白 | 通过 |
| AC-4.4 弹窗/遮罩 | 深色 `dialog` 背景 `rgb(23,29,39)`、`::backdrop rgba(0,0,0,.6)`；标题/标签 13.09:1 | 通过 |
| AC-4.5 视频 | 视频详情/预览在深色下采样，播放器 `color-scheme: dark` | 通过（像素外观由 Chromium 决定，见 §7） |
| AC-4.6 代码/等宽 | 深色 Playground `pre` 13.89:1 | 通过 |
| AC-4.7 错误/状态 | 深色 `.error` 8.88:1；空态/徽标 token 覆盖 | 通过 |
| AC-4.8 原生控件 | 根 `color-scheme` + `accent-color` + `--border-control`；深色输入/选择/滚动条继承 | 通过 |
| AC-4.9 无内联主题色 | `app.css` 全量 `var(...)`；全仓 `features/**` 未新增主题代码 | 通过 |
| AC-5.1/5.2 首帧 | `theme-*.json` 四组合：`goto commit` 后根属性/`color-scheme` 已就绪且 `#root` 子节点 0，再放行入口 | 通过（三视口） |
| AC-5.3/5.4 | SPA 切页/弹窗/登录退出复用同一根属性，无重置路径；Go 测试钉死脚本先于入口 | 通过 |
| AC-6.1 对比度 | 深色采样全部 ≥8.11:1（正文/表格/弹窗/错误/代码） | 通过 |
| AC-6.2 焦点 | 深色 `:focus-visible` 为 `solid`、`rgb(156,192,255)`；既有浅色焦点断言继续通过 | 通过 |
| AC-6.3/6.5 状态 | 选中态 = `checked` + 背景/字重 + 文本标签；非文本边界用 `--border-control` | 通过 |
| AC-6.4 390px | 主题旅程与主线在 390 无 `scrollWidth > innerWidth`，三模式可点，弹窗不超视口 | 通过 |
| AC-7.1 浅色基线 | 既有 logout/nav/refresh/detail/favorites 精确颜色与焦点断言在 1280/1440/390 全通过 | 通过 |
| AC-7.2 业务回归 | `console-real-go-ui` 全业务旅程（认证、租户、Key、Playground、视频、表格、弹窗、秘密清理）三视口通过 | 通过 |
| AC-7.3 无服务端变更 | 无 Go 生产代码/接口/schema 改动 | 通过（代码核对） |
| AC-7.4 证据边界 | 旅程 provider 标记 `controlled_http_not_supplier` | 通过 |
| AC-8.1/8.4 集中实现 | 只有 `web/src/shared/theme.ts` 触存储/媒体查询（artifact 契约钉死）；解析只在根级表达 | 通过 |
| AC-8.2/8.3 新页面/文档 | token + primitives 自动适配；`docs/engineering/console-architecture.md` §8 主题契约 | 通过 |

## 5. 已执行检查（本机当前候选）

1. `make console-build`（执行 14 当前候选）：成功；`vite build` 后 `theme-init-build.mjs` 生成 `dist/assets/theme-init.js`（2,125 B，含生成头，无 `setItem`），manifest `entry=assets/index-v0EQkKA6.js`，`files` 含 `assets/theme-init.js`，构建摘要 `12401510647f`。
2. 组件与构建契约：`tsc --noEmit -p web/tsconfig.json` 通过；`vitest run` **18 文件 / 85 用例全通过**（含 `theme.test.tsx` 新增注入环境用例与 artifact 契约）；`go run ./tests/errorcodes` 通过（112 codes）；`node --test tests/browser/*.test.mjs` **70 passed**。
3. `make format-check`：通过；`make vet`：通过；`make build`：通过。
4. Go 非监听用例：`TestConsoleAssetsMatchSources`、`TestConsoleIndexCSP`、`TestConsoleServesOnlyReactAssets` 通过（摘要、首帧先于入口、200/JS 断言保留）。
5. 真实 Go 服务浏览器旅程（执行 14 当前候选，项目浏览器工具，受控 loopback 测试上游、临时 SQLite、in-process production handler）：
   - scope 390：`console-theme` passed，`console-real-go-ui` passed，`console-editor-interruption`/`console-faults` passed（2026-12-02T00:37Z）
   - scope 1280：同上全部 passed（00:36Z）
   - scope 1440：同上全部 passed（00:37Z）
   - 每视口主题证据写入 `test-results/theme-<width>.json` 与 `test-results/theme-surfaces-<width>.json`（运行产物，不提交）。执行 14 只改变模块/状态归属与生成方式，DOM、样式、存储键与首帧脚本路径/顺序未变，三视口复验通过；宿主固定回归仍将按 `make verify-change` 复跑。
6. **架构检查（执行 14）**：`npm_config_cache="$TMPDIR/npm-cache" make architecture-check` 成功（工具 0.4.1），`status=conformant`，`rules.findings=[]`，snapshot `2c9b0776…`；`coverage.scanned` 含 `app/theme.tsx`、`app/theme-preflight.ts`、`shared/theme.ts`，不含已删除的 `web/public/**`。报告见 `development/evidence/architecture-check-report.{json,md}`（执行 14 覆盖写入）。
7. **未在本沙箱执行**：`make verify-change` / `make verify`。本沙箱禁止本地监听（`listen tcp 127.0.0.1:0: operation not permitted`），而 `verify-change` 的 `quick-go-test` 与浏览器组需要真实监听；按工作流交宿主固定测试节点执行。另 `make browser` 非 quick 的 migration 与 `full-console` continuous 旅程也属宿主固定回归。

## 6. 视觉证据

- 基线与候选用**同一真实 Go 旅程、同一 1280×900 视口、同一受控测试数据**（旅程自建租户/模型/Key/视频任务，临时 SQLite）。执行 14 只调整模块/状态归属与首帧生成方式，无视觉变化，故沿用执行 8 的同场景基线与候选截图；执行 14 的三视口旅程另行复验通过：
  - before：任务起点 `56cb2f2` 源码构建（临时加一行登录页截图），`go run ./tests/browser -quick -console-width=1280`。
  - after：当前候选同命令。
- `before_after` 成对顺序（浅色）：登录页、API Keys 表格、Playground 代码输出、详情弹窗、视频列表。
- 新增深色表面证据：表格（含 390px）、编辑 dialog、Playground 429 错误块、视频详情原生播放器（均来自候选真实旅程）。
- 文件在 `development/evidence/`；截图无秘密值（Key 输入框为密码掩码，一次性 Key 对话框关闭后才截图），无真实供应商数据。
- 复现：`make build` 后运行项目浏览器工具 scope 1280/390；截图写入 `test-results/`，再按上述场景归档。基线图需在任务起点源码上重建。

## 7. 已知限制与待验

1. 原生 `<video>` 控件、`select` 弹层与滚动条的具体像素由 Chromium 按 `color-scheme` 渲染；旅程只断言 `color-scheme: dark`、页面底色与截图，不承诺跨浏览器像素一致（A5）。
2. `make verify-change`、`make verify`、非 quick 的 migration/continuous 旅程待宿主固定测试与 QA 复验。
3. 不做跨标签实时同步；同 origin 新标签在打开时继承保存值（R3 边界）。
4. 首帧脚本请求失败时解析继续，React 挂载后按存储补应用（仅在本地静态资产异常时短暂浅色）。

## 8. 架构审查返工（执行 11，已被 §9 取代）

> 执行 14 把首帧脚本改为 dist 构建产物，`architecture.json` 已回到主干版本；本节保留执行 11 的历史记录，当前归属与验证以 §9 为准。


- **失败回执**：架构审查 seq10 `exit_code=20`，候选 `60a92d89d5e280942eb559a812cc53a53e4bca6b`，`archcheck` 退出 2：`source must belong to exactly one module: web/public/assets/theme-init.js ([])`，`model_review=not_run`。原因是 `web/public/**` 是新纳入的源码根内文件（`.js` 由 TypeScript 分析器识别），但 `architecture.json` 的所有 `modules[].paths` 都未覆盖它。
- **修复**：仅把 `web/public/assets/theme-init.js` 精确加入既有 `console-shell.paths`。归属理由：它是 `web/index.html` 文档外壳在 module 入口前执行的阻塞启动逻辑，不参与构建流水线（不是 `console-build`），不承载业务页面（不是 `console-features`），也不 import 任何模块；与 `web/src/app/**`、`web/src/main.tsx` 同属文档外壳启动面。
- **未改变**：`source_roots`、`languages`、`exclude`、`documents`、`review_checks` 与其他模块路径/依赖均未动；没有新增 ignore/exclude、没有放宽依赖或公开入口规则，也没有改脚本加载顺序、CSP、首帧逻辑或既有测试断言。`web/public/**` 仍由 Vite 复制、摘要与资产清单覆盖。
- **归属唯一性核对**（直接调用 0.4.1 的 `load_config`/`collect`）：`web/public/assets/theme-init.js -> console-shell`，各模块源文件数为 `console-shell=5`、`console-shared=13`、`console-features=12`、`console-build=4`、`relay=33`、`startup=1`，每文件恰好 1 个模块。对照基线 `56cb2f2` 的模块归属：共有路径 0 处归属变化；新增源码仅 `web/public/assets/theme-init.js`（console-shell）与 `web/src/shared/theme.ts`（console-shared）。
- **当前工具结果**：`make architecture-check` → `{"status":"conformant", ...}`，`snapshot=bacf81b0…`，`rules.findings=[]`；同样的 `archcheck.py bundle --root .`（seq10 失败的命令形态）退出 0 且 `rules.status=conformant`，`coverage.scanned` 含首帧脚本；`git diff --check` 与 `make format-check` 通过。完整报告见 `development/evidence/architecture-check-report.json` / `.md`。
- **文档同步**：`docs/engineering/console-architecture.md` 的模块表与 §8 首帧条目、`docs/engineering/architecture-checks.md` 的模块说明均记录该归属与理由。
- **尚未在本沙箱执行**：`make verify-change`（需宿主监听）。archcheck 的 npm 依赖用 `npm_config_cache="$TMPDIR/npm-cache"` 安装；默认 `~/.npm` 在本沙箱 EPERM，属宿主缓存权限而非项目问题。

## 9. 架构模型返工（执行 14）

- **输入**：代码评审 seq13 `exit_code=10`，候选 `72d2bad1faa6974c52e904d8396be9bfb16894c8`，`architecture_model_status=findings`，4 条 `new_or_extended`（基线 findings=0）：`business_rule_ownership`、`dependency_direction`、`state_ownership`、`testability`。静态规则 `static_regressions=0`，`source_unchanged=true`。
- **逐项结论与修复**：
  1. `business_rule_ownership`（theme-init.js 与 theme.ts 两套解析/持久化；theme.ts 回读 DOM）：删除手写 `web/public/assets/theme-init.js`；规则只保留在 `web/src/shared/theme.ts`。新增 `web/src/app/theme-preflight.ts` 仅接线浏览器环境，由 `web/scripts/theme-init-build.mjs` 用 esbuild 打包为 `dist/assets/theme-init.js`（`dist` 固定忽略）。Provider 初始模式改为直接读存储，不再把 `data-theme-mode` 当状态通道。
  2. `dependency_direction`（shared UI 内嵌有副作用 hook）：`web/src/shared/ui.tsx` 的 `ThemePicker` 改为 props-only（`mode`/`onChange`），只导入纯常量/类型；有状态实现移到壳层 `web/src/app/theme.tsx`。
  3. `state_ownership`（多个 picker 各自 useState）：`ThemeProvider` 在 `main.tsx` 挂载一次，是唯一状态 owner；`App` 读取一次 `useTheme`，三个位置的 picker 共享同一 `mode`/`setMode`。
  4. `testability`（默认闭包无法从接口注入）：`readStoredThemeMode`/`persistThemeMode`/`preferredDark` 必填注入参数；新增 `ThemeEnvironment`（storage + matchMedia）与 `browserThemeEnvironment()` 适配器；`ThemeProvider` 接收可选 `environment`。`theme.test.tsx` 新增两条注入环境用例（持久化失败降级、偏好变化仅跟随模式生效并清理监听），无需真实浏览器。
- **保留**：首帧脚本路径 `/admin/assets/theme-init.js`、`<head>` 中的加载顺序、CSP、`data-theme`/`data-theme-mode`/`color-scheme` 契约、存储键与三模式、首帧四组合行为、既有颜色/焦点断言均未变；未新增 Go 生产代码。既有测试只更新了 import/Provider 包装（`web/tests/app-harness.tsx`），断言未弱化。
- **`architecture.json`**：移除执行 11 添加的 `web/public/assets/theme-init.js`（该文件已不存在），其余规则、路径、依赖与 `documents` 未动；无 ignore/exclude、无规则放宽。当前 `make architecture-check` → `status=conformant`，`rules.findings=[]`，snapshot `2c9b0776…`。
- **已执行（本机当前候选，2026-12-02）**：`make console-build`（生成首帧 bundle 2,125 B，无 `setItem`）、`tsc --noEmit`、`vitest` 18 文件/85 用例、`go run ./tests/errorcodes`、`node --test tests/browser/*.test.mjs`（70 passed）、`make format-check`、`make vet`、`make build`、Go 资产契约（`TestConsoleAssetsMatchSources`/`TestConsoleIndexCSP`/`TestConsoleServesOnlyReactAssets`）、`make architecture-check`。
- **待宿主执行**：`make verify-change`（本沙箱禁止监听）；三视口真实旅程与固定回归由测试节点复验。视觉证据沿用 §6 同场景基线/候选（本轮无视觉变化）。
