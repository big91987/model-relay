# QA 独立执行记录（执行 17，2026-12-02）

工作目录：仓库根目录；HEAD `56cb2f23f69f4255138275aeffb18dcf01c347a8`，分支 `workflow/5cc01461cf5ea4dd247ec30ba63b0811`。
候选指纹：`go run ./tests/evidence` → files=240，`working_tree_sha256=fb11221615c9db26ba0b0a7f96e95d7d4adb3c4247bf9a3d593786d0ee74b96b`（与固定回归回执相同）。

## 1. 版本冻结

```
GOCACHE=$PWD/.cache/go-build GOTOOLCHAIN=local go run ./tests/evidence
{"files":240,"go":"go1.27.4","head":"56cb2f23f69f4255138275aeffb18dcf01c347a8",
 "working_tree_sha256":"fb11221615c9db26ba0b0a7f96e95d7d4adb3c4247bf9a3d593786d0ee74b96b", ...}
```
写入 QA 文档后复跑，digest 与文件数不变（QA 文档不在该摘要范围）。

## 2. 真实 Go 服务浏览器旅程（项目浏览器工具，QA 独立实跑）

受控 loopback 测试上游、临时 SQLite、in-process production handler；`provider=controlled_http_not_supplier`，不构成真实厂商验证。

| scope | 起止（UTC） | 耗时 | 结果 |
|---|---|---|---|
| 1280 | 01:03:58 → 01:04:22 | 23.5 s | `console-theme`、`console-real-go-ui`、`console-editor-interruption`、`console-faults` 全部 passed |
| 390 | 01:04:25 → 01:04:48 | 22.3 s | 同上全部 passed |
| 1440 | 01:04:54 → 01:05:15 | 20.9 s | 同上全部 passed |

`console-theme` 实际断言：登录页唯一主题组与三个可命名 radio、默认跟随浅色系统且加载不写存储、显式深色即时生效并只写 `model-relay.theme=dark`、刷新与同源新标签保持、全新 context 跟随深色系统并实时响应系统切换、固定模式隔离系统变化、非法值 `sepia` 回退 system 且不回写、存储读写抛错时本会话生效且刷新回默认、四种首帧组合在 module 入口被挂起时根属性/`color-scheme` 已就绪且 `#root` 子节点为 0、全程无 pageerror。

深色表面采样（`qa-theme-surfaces-<width>.json`）：页面文本 8.69、表头 8.11、单元格 13.09、弹窗标题/标签 13.09、错误块 8.88、代码块 13.89；弹窗背景 `rgb(23,29,39)`、遮罩 `rgba(0,0,0,0.6)`、焦点 `solid rgb(156,192,255)`、播放器 `color-scheme:dark`。

## 3. 独立组件/契约检查

```
./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/theme.test.tsx web/tests/artifact.test.ts web/tests/login.test.tsx
→ Test Files 3 passed, Tests 20 passed

go test -count=1 -run 'TestConsoleAssetsMatchSources|TestConsoleIndexCSP|TestConsoleServesOnlyReactAssets' ./internal/relay
→ ok model-relay/internal/relay 1.172s

node --test tests/browser/*.test.mjs
→ tests 70, pass 70, fail 0
```

## 4. 主题契约静态核对

```
grep -rn "localStorage|matchMedia|sessionStorage|indexedDB" web/src
→ 仅 web/src/shared/theme.ts 与 web/src/app/theme.tsx（浏览器适配器/注入使用），features 无命中
grep -rn "#rrggbb" web/src/features web/src/app --include='*.tsx'
→ 仅一处注释中的 issue 编号，无内联主题色
```

`web/tests/artifact.test.ts` 仅放行 `web/src/shared/theme.ts` 使用存储，并断言其键为 `model-relay.theme`、不得出现 sessionStorage/indexedDB/cookie；其余 `web/src/**` 仍全禁。`TestConsoleIndexCSP` 仍拒绝无 `src` 的内联脚本，并新增首帧脚本先于 module 入口、构建产物存在、`/admin/assets/theme-init.js` 以 `text/javascript` 服务的断言。

## 5. 对比度独立计算（QA 自建脚本）

使用一次性 QA 脚本在仓库外计算 → `contrast-report.json`，`result=passed`。脚本未进入仓库/交付目录（已在私有临时目录执行），完整源码、输入文件与复现命令见 `contrast-method.md`；结果 JSON 保留全部样本、阈值与运行期交叉校验。

- 浅色 20 组、深色 20 组全部达到阈值：正文文本 ≥4.5:1（最低浅色 `--text-muted` 4.77）；非文本/焦点 ≥3:1（最低浅色 `--border-control` 3.49）。
- 计算方法与浏览器执行时的测量定义一致：用同一 WCAG 公式复算运行期深色样本，`page_text 8.69`、`table_head 8.11`、`table_cell 13.09`、`error_block 8.88`、`code_block 13.89` 与 `theme-surfaces-*.json` 完全一致，说明静态计算可直接补足浅色运行时未采样的缺口。

## 6. 截图核对（原生 Read 打开）

- QA 本轮实跑：`qa-login-1280.png`（浅色登录 + 右上三模式，跟随系统选中）、`qa-dark-table-1280.png`、`qa-dark-dialog-1280.png`、`qa-dark-playground-error-1280.png`、`qa-dark-video-1280.png`、`qa-dark-table-390.png`、`qa-dark-dialog-390.png`。深色表面无白底残留，表格仍横向滚动，390 弹窗在视口内，焦点环可见。
- 研发交付前后对比：`before/after-login-1280`、`-keys-table-1280`、`-playground-code-1280`、`-detail-dialog-1280`、`-video-list-1280` 逐对核对。浅色布局与配色一致，唯一差异是新增主题选择器与旅程新生成的 ID/时间；`auto` 表格布局随 ID 字形宽度有数像素列宽变化，非主题样式导致。场景与基线/候选相符。

## 7. 未执行项

- 完整关闭并重启浏览器进程（保留同一浏览器配置）未单独执行；已执行刷新、同 context 新标签、全新 context。持久化机制为 localStorage，无会话级存储分支。
- 深色模式下的租户切换未单独在浏览器中断言；壳层状态位于 App 之上且无重置路径（静态核对），主旅程的登录/退出/路由/弹窗/播放均通过。
- 原生 `<video>` 控件内部像素外观未断言（Chromium 按 `color-scheme` 渲染）；已断言 `color-scheme:dark`、深色容器与截图。
