# Issue #204 实现说明：调用测试输入区字符数

- Run：`630477647d8c986667872e2c5e4308de`；节点 development；执行 5；日期 2026-12-14
- 基线：main `3e94c263aa3ed90ccdd161bae7bf88b7decf135f`
- 设计：`docs/workflow/runs/630477647d8c986667872e2c5e4308de/design.md`

## 改动

- `web/src/features/playground.tsx`
  - 新增模块内纯函数 `characterCount(value) = Array.from(value).length`，按 Unicode 码点计数，不裁剪空白/换行、不做字素簇合并。
  - 在 `#call-system` 与 `#call-message` 两个 textarea 下方各增加 `<small id="call-system-count">系统提示词字符数：{...}</small>`、`<small id="call-message-count">消息字符数：{...}</small>`，并以 `aria-describedby` 关联；计数直接由现有 `system`/`message` 状态渲染派生，无新增 state、effect、请求或长度限制。
  - 既有 label 文案、字段顺序、id、`data-sensitive`、`required`、`onChange`、发送校验、清空/重发/停止与导出逻辑均未改动；未改样式文件、`playground-export.ts`、后端或 `architecture.json`。
- `web/tests/playground.test.tsx`
  - 新增 `describe('Playground 输入字符数')` 三个用例：
    - `初始为 0，输入、粘贴、删除、清空各自更新且两区互不影响`
    - `按 Unicode 码点计数：中😀A 为 3，追加换行和空格为 5，单换行为 1`
    - `编辑草稿保留既有发送校验、正文与导出行为`
- `tests/browser/focus/playground.mjs`
  - 新增同名真实 Go 控制台聚焦旅程，在 1280/390 视口运行，覆盖初始 0、输入/粘贴/删除/清空、两区独立、`中😀A`→3、追加 `\n `→5、单换行→1、无模型调用或后端写入、发送约束与导出提示保留，以及计数文案可见/可读/不遮挡输入框和相邻标签、不横向溢出。

## AC → 测试用例 → 结果

| AC | 持久用例 | 本地执行结果 |
| --- | --- | --- |
| AC-1 输入/粘贴/删除更新、清空回 0、两区互不影响 | `web/tests/playground.test.tsx` 用例 1；`tests/browser/focus/playground.mjs` 输入/粘贴/删除/清空断言 | 组件 3 用例先以 `null` 失败复现修前缺失，修后 44/44 通过；focus 1280/390 各 59 checks 通过 |
| AC-2 `中😀A`→3、追加换行空格→5、无需 Key/发送 | `web/tests/playground.test.tsx` 用例 2；`tests/browser/focus/playground.mjs` 同场景断言 | 组件通过；focus 1280/390 各 59 checks 通过，旅程未填 Key、未发送且请求记录为 0 |
| AC-3 桌面与窄屏可读、不触发调用、不改正文/发送条件/导出 | `web/tests/playground.test.tsx` 用例 1、3；`tests/browser/focus/playground.mjs` 布局、请求、required/maxLength、导出断言 | 组件通过；focus 1280/390 通过（字号、颜色、未裁切、无重叠、视口内、空会话导出提示且无下载） |

必须保留的邻近行为（已有用例继续通过）：`Playground 多轮上下文与参数`、`Playground 导出 Markdown`、`Playground 选择已有 Key`、错误呈现与恢复；整套 `make console-test` 219/219 通过。

## 已执行验证

- 修前复现：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/playground.test.tsx` → 新增 3 用例失败（计数元素缺失，`null`）。
- 修后定向：同一命令 → 44 passed。
- `make console-test` → 32 test files / 219 tests 通过，包含 `tests/errorcodes` 与 `tsc --noEmit`。
- `make lint` → 通过。
- `make architecture-check` → `status: conformant`。
- 浏览器聚焦（项目浏览器测试工具 scope=`focus`）：`tests/browser/focus/playground.mjs` 在 1280 与 390 均 `result=passed`、59 checks、2 shots、退出码 0。
- `git diff --check` → 通过。

## 待宿主执行

- 正式固定回归 `make verify-change` 由自动化回归/独立 QA 节点执行，核对 `react-features` 选组与 focus 双视口回执及实际覆盖。

## 视觉证据

- 版本：前 = main `3e94c263aa3ed90ccdd161bae7bf88b7decf135f` 基线构建；后 = 当前工作区候选构建。
- 场景：调用测试页，未填 Key/未发送，系统提示词输入 `系统😀`（码点 3），消息输入 `中😀A\n `（码点 5）；浅色主题；视口 1280×900 与 390×900；系统提示词输入区与消息输入区下方可见字符数（基线图无计数元素）。
- 复现：`tests/browser/focus/playground.mjs`（候选）在聚焦工具中于同一状态调用 `capture()`；基线用仅捕获同场景的临时聚焦脚本对基线源码构建后截图，未留入仓库。
- 文件（同序配对）：
  - `docs/workflow/runs/630477647d8c986667872e2c5e4308de/development/evidence/before-1280.png`
  - `docs/workflow/runs/630477647d8c986667872e2c5e4308de/development/evidence/after-1280.png`
  - `docs/workflow/runs/630477647d8c986667872e2c5e4308de/development/evidence/before-390.png`
  - `docs/workflow/runs/630477647d8c986667872e2c5e4308de/development/evidence/after-390.png`
