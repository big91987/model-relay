# Issue #142 设计：控制台浅色 / 深色 / 跟随系统主题

- Run：`5cc01461cf5ea4dd247ec30ba63b0811`；节点 design；执行 7；日期 2026-12-02
- 输入：`requirements.md`（AC-1～AC-8，main `56cb2f2`）、Issue #142、现有 `web/`、`tests/browser/`、`internal/relay/web.go`、`docs/engineering/console-architecture.md`
- 结论：**设计就绪**。纯前端新增；解析后的主题只在文档根级表达，颜色由 `web/src/styles/theme.css` 的两套语义 token 提供。不新增 Go API、schema、表、权限、日志或服务端主题偏好。`architecture.json` 已核对，无需修改。
- 执行 14 架构返工：首帧脚本改由 `web/src/app/theme-preflight.ts` 打包生成（单一作者源，dist 产物）；React 主题状态收敛到壳层 `app/theme.tsx` 的唯一 Provider，选择控件改为纯展示 props。产品行为与验收不变。

## 1. 影响范围与模块归属

| 改动 | 位置 | 模块（architecture.json） |
|---|---|---|
| 首帧主题初始化（绘制前） | `web/src/app/theme-preflight.ts`（新增，打包为 `dist/assets/theme-init.js`）、`web/index.html` | `console-shell`（源）；生成物在忽略的 dist |
| 模式解析 / 持久化 / 系统偏好 / 应用根主题规则 | `web/src/shared/theme.ts`（新增） | `console-shared`（不依赖 app/features） |
| 主题状态唯一 owner（Provider/useTheme） | `web/src/app/theme.tsx`（新增） | `console-shell` |
| 主题选择控件 | `web/src/shared/ui.tsx` 增加 props-only `ThemePicker` | `console-shared` |
| 外壳挂载入口 | `web/src/app/App.tsx`、`web/src/main.tsx` | `console-shell` |
| 主题 token 与色值替换 | `web/src/styles/theme.css`（新增）、`web/src/styles/app.css` | `console-styles`（非 archcheck 模块） |
| 首帧 bundle 生成与摘要 | `web/scripts/theme-init-build.mjs`、`web/scripts/source-digest.mjs`、`web/scripts/asset-manifest.mjs`、`internal/relay/console_assets_test.go` | `console-build` / relay 测试 |
| 测试与选测 | `web/tests/theme.test.tsx`、`web/tests/artifact.test.ts`、`tests/browser/console.mjs`、`tests/browser/journeys.mjs`、`tests/change-rules.json` | 测试 |
| 契约文档 | `docs/engineering/console-architecture.md` 新增“主题契约”一节 | 文档 |

`web/src/features/**` 不新增任何主题代码，只消费共享 token；满足 AC-8.2/AC-8.4。影响到的共享组件与旅程：壳层（App/header/login/invite/loading）、`web/src/shared/ui.tsx`、`tests/browser/console.mjs` 的 `console-real-go-ui`（三视口）与 `journeys.mjs`（continuous）。

## 2. 主题契约（AC-8、R5/R6）

### 2.1 根级表达

HTML 根元素同时带三个可验证事实，仅此一处表达主题：

| 载体 | 取值 | 用途 |
|---|---|---|
| `data-theme` | `light` \| `dark` | 已解析结果；CSS 选择器 `:root[data-theme="dark"]` |
| `data-theme-mode` | `light` \| `dark` \| `system` | 用户保存的模式；壳层初始化与验收读取 |
| `style.color-scheme`（CSSOM） | `light` \| `dark` | 原生控件/滚动条/UA 画布，先于任何样式表生效 |

CSS 侧同时写 `:root{color-scheme:light}` 与 `:root[data-theme="dark"]{color-scheme:dark; accent-color:var(--accent)}` 作为兜底；`accent-color: var(--accent)` 让原生 radio/progress 在两主题下使用品牌蓝。解析值不从组件读取，组件只渲染模式并调用共享 `setMode`。

### 2.2 模式、默认值与持久化（R1/R2/R3、AC-2/AC-3）

- 模式枚举 `light` / `dark` / `system`；存储键 `model-relay.theme`，只存枚举字面量，不存解析色、账号、租户、页面数据或秘密。
- 无有效值 → `system`；非法/损坏值 → 按 `system` 处理，**不回写**（避免加载即写）。
- **加载与初始化从不写存储**；只有用户显式选择才 `setItem`。这同时保护现有“登录后 localStorage 为空”的断言（`web/tests/login.test.tsx`、`journeys.mjs` 截图前检查）。
- `system` 在运行时用 `matchMedia('(prefers-color-scheme: dark)')` 解析；窗口不存在则安全回退浅色。
- 系统监听只在 `mode === 'system'` 时挂载；离开跟随模式时在 effect cleanup 中移除。监听回调先检查当前模式 ref（唯一 owner 内），再重新解析，避免切换瞬间的迟到事件。
- `setMode` 同步应用根属性后更新 React 状态并持久化；因此切换即时（AC-1.3），且“先改状态后生效”的窗口不存在。Provider 接收可选 `ThemeEnvironment`（storage + matchMedia），测试可注入桩，无需真实浏览器。
- 写入失败/存储不可用：`try/catch` 吞掉，DOM 与本会话选择仍生效；下次打开因无键回到 `system`（AC-2.3）。不弹额外错误（A7）。
- 不监听 `storage` 事件：同 origin 新标签在打开时读取同一保存值即可，不做跨标签实时同步（R3 明确边界）。

### 2.3 共享 API（`web/src/shared/theme.ts`）

```ts
export const THEME_STORAGE_KEY = 'model-relay.theme';
export type ThemeMode = 'light' | 'dark' | 'system';
export type ResolvedTheme = 'light' | 'dark';
export const THEME_MODES: readonly ThemeMode[];
export const THEME_MODE_LABELS: Record<ThemeMode, string>; // 浅色 / 深色 / 跟随系统

export function normalizeThemeMode(value: unknown): ThemeMode | null;
export function resolveTheme(mode: ThemeMode, prefersDark: boolean): ResolvedTheme;
export function readStoredThemeMode(storage: Pick<Storage, 'getItem'> | null): ThemeMode;
export function persistThemeMode(storage: Pick<Storage, 'setItem'> | null, mode: ThemeMode): void;
export function applyTheme(root: HTMLElement, mode: ThemeMode, prefersDark: boolean): ResolvedTheme;
export function applyBootTheme(root: HTMLElement, storage: ThemeStorageReader | null, query: Pick<MediaQueryList, 'matches'> | null): ResolvedTheme;
export function preferredDark(query: Pick<MediaQueryList, 'matches'> | null): boolean;
export function browserThemeEnvironment(): ThemeEnvironment;
export function subscribeSystemQuery(query: MediaQueryList | null, listener: () => void): () => void;
```

壳层 `web/src/app/theme.tsx` 导出 `ThemeProvider` 与 `useTheme`：初始模式读存储（不回读根属性，避免 DOM 成为隐式状态通道），挂载 effect 幂等重放 `applyTheme`，并承担监听挂载/清理。`localStorage`、`matchMedia` 只出现在 `shared/theme.ts` 的浏览器适配器（满足 AC-8.4）。

## 3. 首帧方案（AC-5、R6）

现有 `TestConsoleIndexCSP`（`internal/relay/console_assets_test.go`）**明确禁止 inline script**，且 CSP 为 `script-src 'self'`。因此不能用内联脚本，也不改 CSP：

1. 首帧逻辑唯一作者源是 `web/src/shared/theme.ts` 的 `applyBootTheme`；`web/src/app/theme-preflight.ts` 只接线浏览器环境并调用它。`web/scripts/theme-init-build.mjs` 用 esbuild 把该入口打包为 IIFE 到 `internal/relay/web/dist/assets/theme-init.js`（在 Vite 清空 dist 之后、资产清单之前），首帧不再手写第二份解析/枚举/存储键实现。
2. `web/index.html` 在 `<head>` 最前部加 `<script src="/admin/assets/theme-init.js"></script>`。普通同源阻塞脚本，执行早于 Vite 注入的 module 入口与 React 挂载；`color-scheme` 由 CSSOM 设置，不受 `style-src 'self'` 限制，UA 深色画布避免白底首帧。
3. 现有 `/admin/assets/*` 路由直接服务 dist 中的文件（`.js` → `text/javascript`），无需改 Go 运行时代码。
4. `/admin/` base 下该固定绝对路径与打包产物一致。
5. 摘要覆盖首帧作者源（`web/src/app/theme-preflight.ts` 与 `web/src/shared/theme.ts` 均属 `web/src/**`）与生成脚本 `web/scripts/theme-init-build.mjs`，由 `web/scripts/source-digest.mjs` 与 Go 侧 `consoleSourceDigest` 同步；Go 测试钉死 dist `index.html` 包含该脚本引用且先于 module 入口，`/admin/assets/theme-init.js` 返回 200 与 JS 类型。

不采用内联脚本的原因记录于此：与既有 CSP 契约和测试直接冲突，且需在 Go 维护哈希；外部同源阻塞脚本改动面更小、可缓存、可由同一摘要校验。

首帧失败处理：初始化脚本请求失败时解析器继续，React effect 会按保存值补应用；这只会在本地静态资产异常时出现短暂浅色，属可接受的降级，不在正常路径。

## 4. Token 设计（AC-4/AC-7/AC-8）

新增 `web/src/styles/theme.css`，在 `main.tsx` 中先于 `app.css` 导入；`app.css` 只做字面量→`var(...)`替换。`--blue`、`--border` 保留原名迁移到 token 文件，避免大范围改名。

### 4.1 浅色原值（除标注外与现状完全一致）

```css
:root{
  color-scheme:light; accent-color:var(--accent);
  --bg:#f3f6fa; --surface:#ffffff; --surface-muted:#f8fafd; --code-bg:#f6f8fb;
  --text:#25334b; --text-strong:#334766; --text-muted:#5f6e86; /* 原 #68778f */
  --text-meta:#65758e; --text-table-head:#5c6b83; /* 原 #65758d */
  --text-label:#5f6e85; /* 原 #74849b */ --text-faint:#5f6c80; /* 原 #7b8799 */
  --text-sidebar-meta:#5f6c80; /* 原 #7c899d */ --nav-text:#5b6b83;
  --border:#e3e9f1; --border-control:#7d8aa1; /* 原 #cbd5e4 */ --border-row:#edf0f5;
  --border-badge:#dbe4f4; --border-dashed:#d6deea;
  --accent:#3e67b2; --accent-hover:#345b9e; --on-accent:#ffffff;
  --accent-soft:#eaf0fb; --accent-soft-text:#315ea8;
  --button-hover:#edf3fc; --control-hover:#e7efff;
  --badge-bg:#f1f5fb; --badge-text:#4f678c;
  --notice-bg:#eef3fc;
  --danger-bg:#fff2f0; --danger-text:#a93c38;
  --logout-bg:#fff1f2; --logout-text:#9f1239; --logout-hover:#ffe4e6;
  --favorite-border:#b9cdec; --favorite-border-hover:#a2b9e3; --favorite-hover-bg:#dde8f9;
  --focus-ring:#2f6bdd; /* 原 #8caeee */
  --backdrop:#14233b66; --dialog-shadow:#1b335333; --sidebar-shadow:#20355325;
}
```

浅色有意调整 6 项（均未被现有 24 处精确 `rgb()` 断言覆盖，不删除/弱化任何断言）：

| token | 原值 | 新值 | 理由 |
|---|---|---|---|
| `--text-muted` | `#68778f` | `#5f6e86` | 页面背景上是 4.19:1，达不到正文 4.5:1；新值 4.77:1 |
| `--text-table-head` | `#65758d` | `#5c6b83` | 表头 4.48:1 → 5.17:1 |
| `--text-label` | `#74849b` | `#5f6e85` | 辅助文本 3.81:1 → 5.18:1 |
| `--text-faint` / `--text-sidebar-meta` | `#7b8799` / `#7c899d` | `#5f6c80` | 页脚/侧栏脚注 3.64/3.55:1 → 5.33:1 |
| `--border-control` | `#cbd5e4` | `#7d8aa1` | 输入/按钮边界 1.48:1 → 3.22～3.49:1（非文本 3:1） |
| `--focus-ring` | `#8caeee` | `#2f6bdd` | 焦点环 2.06～2.23:1 → ≥4.26:1（非文本 3:1） |

卡片/表格分隔线（`--border`、`--border-row`）、徽标与虚线边框属装饰性分隔，保持原值；控件识别依赖文字、形状与已调整的 `--border-control`/焦点环。

### 4.2 深色值

```css
:root[data-theme="dark"]{
  color-scheme:dark;
  --bg:#0f141c; --surface:#171d27; --surface-muted:#1b2230; --code-bg:#111722;
  --text:#dbe3ef; --text-strong:#dbe3ef; --text-muted:#a6b3c6; --text-meta:#a6b3c6;
  --text-table-head:#aebacc; --text-label:#93a1b5; --text-faint:#8b99ad;
  --text-sidebar-meta:#8b99ad; --nav-text:#9fb0c6;
  --border:#2a3444; --border-control:#5b6b84; --border-row:#232c3a;
  --border-badge:#38475c; --border-dashed:#354155;
  --accent:#3e67b2; --accent-hover:#345b9e; --on-accent:#ffffff;
  --accent-soft:#1c2a44; --accent-soft-text:#b6cdf7;
  --button-hover:#22304a; --control-hover:#243350;
  --badge-bg:#1d2635; --badge-text:#bccbe0;
  --notice-bg:#16233a;
  --danger-bg:#3a1f1f; --danger-text:#ffb4ae;
  --logout-bg:#3a1f24; --logout-text:#ffb4be; --logout-hover:#4a2830;
  --favorite-border:#3c568c; --favorite-border-hover:#4d68a0; --favorite-hover-bg:#25345a;
  --focus-ring:#9cc0ff;
  --backdrop:#00000099; --dialog-shadow:#00000080; --sidebar-shadow:#00000066;
}
```

`app.css` 中所有 `white` 背景（button/input/sidebar/header/card/table-wrap/login-card）→ `var(--surface)`；`color:white` → `var(--on-accent)`；`dialog` 显式 `background:var(--surface); color:var(--text)`，避免 UA 默认色与卡片不一致。其余按同名语义替换。

### 4.3 覆盖清单（AC-4 逐项）

| AC | 表面 | 实现/采样点 |
|---|---|---|
| AC-4.1 | 登录卡片、登录错误、邀请页、启动加载 | `.login-card`/`p`/input/button；`#login-error`、`#invite-error` 复用文本 token |
| AC-4.2 | 十一页、页头、卡片、指标、徽标、筛选、空态、页脚、侧栏、header、移动侧栏 | 全部经 token；`#sidebar`/`header`/`.card`/`.metric`/`.badge`/`.empty`/`footer`/`nav` |
| AC-4.3 | 表头、行、分隔线、横向滚动容器、技术值 | `th`、`td`、`--border-row`、`.table-wrap`、`.technical-value` |
| AC-4.4 | `<dialog>`/抽屉/遮罩/表单/滚动条 | `dialog`、`::backdrop`、`.drawer`、内部控件；`color-scheme` 驱动滚动条 |
| AC-4.5 | 原生 `<video controls>`、预览区、加载/失败提示 | `color-scheme` + 截图；控件像素外观由 Chromium 决定，见风险 |
| AC-4.6 | `pre`/Playground 轮次/技术值/等宽值 | `--code-bg`、继承 `--text`、`.technical-value`、`.secret` |
| AC-4.7 | `.error`、`#notice`、表单错误、登录错误、视频中断/未知、空态、徽标 | `--danger-*`、`--notice-bg`、`--badge-*` |
| AC-4.8 | input/select/option/textarea/button/滚动条/视频控件 | 根 `color-scheme` + `--surface`/`--border-control`/`accent-color` |
| AC-4.9 | 无页面内联主题色 | 现状无 `style={{color...}}`；新代码同样禁止 |

## 5. 选择入口（AC-1、AC-6）

- 组件 `ThemePicker`：`<div role="radiogroup" aria-label="主题">` 内三个原生 radio（同名 `theme-mode`）+ `<label>` 文本「浅色 / 深色 / 跟随系统」。
  - 可访问名称来自 label；组名来自 `aria-label`；选中态由原生 checked（形状+位置）与 `.selected` 背景/字重共同表达，不只靠颜色（AC-6.5）。
  - 原生 radio 提供 Tab 进入、方向键切换；焦点环用全局 `:focus-visible`（新 token），可见（AC-6.2）。
  - `accent-color:var(--accent)` 让 radio 点跟随主题；`color-scheme` 处理原生外观。
- 放置：
  - 未登录：`boot === 'loading'`、登录页、邀请页统一在**卡片之后的 DOM 兄弟节点** `.auth-theme`（`position:fixed; top:12px; right:16px; z-index:6`）渲染。放在卡片之后是为了不改变既有“密码可见性切换 → Tab → 登录按钮”的键盘顺序（`journey.mjs` 的既有断言）。
  - 已登录：header 内、`#logout` 之前，只渲染一个实例。
- 390px：控件 `flex:0 0 auto`、`white-space:nowrap`、小号内边距；header 已 `flex-wrap`，不会产生横向溢出。验收检查三模式可点、无 `scrollWidth > innerWidth`。

## 6. 失败处理汇总

| 情况 | 行为 |
|---|---|
| 存储读取抛错 | 视作无值 → `system`，页面正常 |
| 存储写入抛错 | 当前会话仍应用所选模式，不提示、不崩溃；下次打开回 `system` |
| 存储值非法 | 视作无值；不回写、不崩溃 |
| `matchMedia` 不存在/异常 | 解析为 `light`，不挂监听 |
| 初始化脚本加载失败 | 解析继续；React effect 按保存值补应用（仅异常路径短暂浅色） |
| 系统主题在固定模式变化 | 无监听；界面不变；重开仍按保存模式 |
| 离开跟随模式 | effect cleanup 移除监听；迟到事件被根属性守卫拒绝 |

## 7. 测试与验证方案

### 7.1 React 组件/单元测试（新增 `web/tests/theme.test.tsx`）

用可控 `matchMedia` 桩与 `Storage` 桩，覆盖：默认跟随系统（OS 深/浅）、三模式即时切换、根属性/`color-scheme` 同步、存储只写 `model-relay.theme=枚举`、非法值回退且不重写、`getItem`/`setItem` 抛错降级、跟随模式监听生效、离开跟随模式后系统变化无影响且监听被移除、`ThemePicker` 三个可访问 radio 与 checked 状态。另加契约测试：读取打包生成的 `dist/assets/theme-init.js`，断言其包含同一存储键、三模式字面量、`prefers-color-scheme`、`data-theme`、`color-scheme` 且不写存储；并通过注入 `ThemeEnvironment` 验证持久化失败与偏好变化。

### 7.2 既有测试契约的必要演进（不弱化）

- `web/tests/artifact.test.ts` 目前禁止 `web/src/**` 出现 `localStorage|sessionStorage|indexedDB`。主题持久化是 AC-2 的明确要求，需精确放开**唯一**文件 `web/src/shared/theme.ts`：
  - 其余 `web/src/**` 仍禁止三种存储；
  - `theme.ts` 仍禁止 `sessionStorage`/`indexedDB`/`document.cookie`；
  - 断言其键字面量为 `model-relay.theme`，并有单测证明只写该键与枚举值；
  - `login.test.tsx` 的“登录后存储为空 / 不含密码”继续保留（默认不写，因此仍成立）。
- `internal/relay/console_assets_test.go`：摘要纳入首帧作者源与 `web/scripts/theme-init-build.mjs`；dist index 包含 `/admin/assets/theme-init.js` 且先于 module 入口、该资产 200/JS 的断言。
- `tests/change-rules.json`：`react-shared` 覆盖 `web/src/app/**`（含 `theme-preflight.ts`）与 `web/src/shared/**`；生成脚本命中 `toolchain`。

### 7.3 真实 Go 服务浏览器旅程（`tests/browser/console.mjs`）

- 既有主 context、成员 context、观察者 context 显式加 `colorScheme:'light'`，固定浅色基线（D8）；`journeys.mjs` 的 continuous context 同样显式浅色。
- 每视口新增一个**独立主题 context**（不影响既有 storage 断言）：
  1. 登录页默认 `system` + OS 浅 → `data-theme=light`，选择控件可见、无存储写入；选择深色 → 根属性/`colorScheme`/存储值/checked 即时更新。
  2. 刷新、关闭重开同一 context、同 origin 新 page：深色保持；新 context：无值跟随 OS。
  3. `page.emulateMedia({colorScheme})`：固定深/浅不随系统变化；`system` 下无需刷新即时切换。
  4. 非法存储值刷新 → `system` 解析、无 pageerror；override `Storage.prototype.getItem/setItem` 抛错 → 选择仍生效，刷新回默认（AC-2.3）。
  5. 首帧证据：路由延迟 `**/admin/assets/index-*.js`（不匹配 `theme-init.js`），`goto(...,{waitUntil:'commit'})` 后断言根 `data-theme`/`colorScheme` 已是期望值且 `#root` 仍为空、React 未挂载；随后放行并确认应用完成。覆盖“已存深色 + OS 浅”“已存浅色 + OS 深”“system + OS 深/浅”。记录期望值、观察时点与 `#root` 为空的事实（不以最终状态代替首帧）。
  6. 深色表面采样（在既有业务流程已有的真实表面上）：Playground 429 轮次的 `pre` 与 `.error`、表格页 `th/td/.table-wrap/.technical-value/.badge`、编辑器 `<dialog>` + `::backdrop` + 内部 input/select、视频任务详情已加载的 `<video controls>` 与预览；各记录 `getComputedStyle` 值与非白底证据，并截图。轮次/预览若已被后续刷新清空，沿用既有 UI 操作重新生成（调限额后受控调用、打开已有产物预览），不新增 API/schema。
  7. 390px：三模式可操作、无新增横向溢出、表格仍横向滚动、弹窗不超视口；1280/1440 既有断言保持。
  8. 结束时恢复 `system` 并清除键，避免污染后续阶段。
- 对比度/焦点采样：页面内按 WCAG 相对亮度计算代表性文本/错误/表格/弹窗文本与其有效背景的比值，断言正文 ≥4.5、大文本/非文本/焦点 ≥3；焦点项实际 `focus()` 后读 `outlineColor` 与相邻背景。证据写入 `test-results/` 运行目录（不提交）。

### 7.4 选测与门禁

改动命中 `react-shared`（`web/index.html`、`web/src/shared/**`、`web/src/app/**`）、`react-styles`、`react-tests`、`browser-harness-mjs`、`relay-go-tests`；`web/scripts/**`、`package.json` 与 `tests/change-rules.json` 命中 `toolchain` → `full-quick`。因此 `make verify-change` 会显著扩大，最终以完整 `make verify`（含三视口 `make browser`）收口。主题阶段每视口只增加 1 个轻量 context 与既有页面采样，控制在浏览器组预算内。
真实供应商联调：**N/A**（主题无供应商依赖）；受控 loopback 上游结果不表述为厂商验证。

## 8. 风险与已知限制

1. **浅色可见变化**：上文 6 项为满足 AA 有意调整；现有 24 处精确颜色断言均不覆盖这些 token，需 QA 以等价替代说明复核，不得删除断言。
2. **原生控件像素外观**：`<video>` 控件、`select` 弹层、滚动条由 Chromium 的 `color-scheme` 渲染；旅程在 Chromium 验证，其他浏览器只承诺可用与可读（A5）。深色下以截图 + `colorScheme` 计算值留证，不断言控件内部像素。
3. **首帧证据方式**：以“延迟入口 bundle 时根属性已就绪且 React 未挂载”为可观察证据，而非像素截图；记录采样方法与时点，避免把最终状态当首帧。
4. **存储契约测试放宽**：从“全目录禁令”收敛为“唯一放行文件 + 正向键/枚举与秘密断言”，属必要演进；实现时必须在 PR/实现说明中单独列出，避免被误读为削弱秘密保护。
5. **多一次同源请求**：绘制前阻塞脚本增加一个本地静态请求；`Cache-Control:no-store` 下每页重取，体积很小，换取无闪回。
6. **不做跨标签实时同步**：同 origin 新标签在打开时继承保存值；不承诺已打开标签实时联动（R3 范围）。

## 9. 交研发的具体落点

1. 按 §2/§3 新增 `web/src/shared/theme.ts`、`web/src/app/theme.tsx`、`web/src/app/theme-preflight.ts`，接入 `App.tsx`（loading/login/invite/header 四个状态，只渲染一个 picker）与 `main.tsx`（先导入 `styles/theme.css`，并以唯一 `ThemeProvider` 包裹 App）。
2. 按 §4 新增 `theme.css`，将 `app.css` 全部颜色替换为 token；`dialog` 显式背景/文字；不新增页面级覆盖或内联主题色。
3. 更新 `web/scripts/theme-init-build.mjs`、`web/scripts/console-build.mjs`、`web/scripts/source-digest.mjs`、`internal/relay/console_assets_test.go`、`tests/change-rules.json`、`web/tests/artifact.test.ts`（按 §7.2 精确放开）；`web/scripts/asset-manifest.mjs` 的入口选择显式排除 `assets/theme-init.js`，避免非哈希生成资产被误判为入口。
4. 新增 `web/tests/theme.test.tsx`，扩展 `tests/browser/console.mjs`（显式 `colorScheme` + 主题 context + 首帧/表面/对比度采样），按需给 `journeys.mjs` 增加 `colorScheme:'light'`。
5. `docs/engineering/console-architecture.md` 增加“主题契约”一节：根属性/`color-scheme`、存储键与三模式、首帧生成 bundle 与 CSP 约束、token 类别与新增页面规则、验证入口；并说明首帧生成脚本与作者源纳入构建摘要。
6. 按验收条件在 `implementation.md` 留每项 AC 的用例与运行证据；`make verify-change` 起步，`make verify` 收口；不提交 `test-results/`、截图或任何凭据。
