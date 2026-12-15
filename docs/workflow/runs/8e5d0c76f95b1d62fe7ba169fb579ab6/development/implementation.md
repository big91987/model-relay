# Issue #227 研发实现记录

- Run：`8e5d0c76f95b1d62fe7ba169fb579ab6`；节点 development；执行 5；日期 2026-12-15
- 基线：main `6f790a4`；设计：`docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/design.md`
- 服务端零改动，`architecture.json` 不变。

## 改动

- `web/src/features/playground.tsx`
  - 新增消息输入框 `messageRef`，清空后恢复焦点。
  - `#call-message-count` 与新增原生按钮「清空消息」放入 `.call-message-meta` 行；按钮 `type="button"`、`aria-controls="call-message"`、`disabled={message === ''}`，点击仅 `setMessage('')` 并 `messageRef.current?.focus()`。
  - 未触碰系统提示词、模型与选项、轮次、发送校验、清空对话、重发/停止、导出。
- `web/src/styles/app.css`
  - 新增 `.call-message-meta{display:flex;flex-wrap:wrap;justify-content:space-between;align-items:center;gap:8px}`，沿用现有按钮与 `<small>` 样式。
- `web/tests/playground.test.tsx`
  - 新增 `Playground 清空消息` 两组用例。
- `tests/browser/focus/playground.mjs`
  - 追加清空消息桌面/窄屏旅程与布局断言，保留既有计数、布局与导出断言。

## AC → 测试映射与定向结果

| AC | 用例 | 结果 |
|---|---|---|
| AC-1 | 组件：`Playground 清空消息 > 清空混合草稿、计数归零并恢复焦点，空草稿禁用、重新输入恢复`（混合 `中😀A\n `、纯空白、`aria-controls`、Enter/Space 键盘激活、计数 0、焦点回 `#call-message`、禁用与恢复）；浏览器：`playground.mjs` 初始禁用、鼠标清空、Enter/Space 清空、焦点回框、重新输入恢复 | 组件 46/46 通过；浏览器 1280/390 各 100 项 checks 通过 |
| AC-2 | 组件：`Playground 清空消息 > 只清空当前草稿，保留系统提示词、参数与已完成轮次，不提交也不发请求`（系统提示词、模型、温度、最大输出、SSE、已完成轮次、导出内容、空草稿本地校验、清空对话仍只清轮次、无新 fetch/提交、无 storage 写入）；浏览器：`requests` 为空、系统提示词与发送按钮保持、导出提示与既有断言保留 | 同上 |
| AC-3 | 浏览器 `playground.mjs`：两种宽度下「清空消息」可见、可用、视口内、未被遮挡、与计数/消息框/相邻标签及发送、清空对话、导出按钮不重叠；既有 `#call-message-count` 位置与不遮挡断言保留 | 同上 |

回归前在未实现基线上确认新用例失败：组件测试因找不到「清空消息」按钮失败 2 项；`before` 浏览器旅程因等待该按钮超时失败（预期基线缺失）。

## 截图与复现

- 证据目录：`docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/development/evidence/`
- 同一旅程、状态（系统提示词「系统😀」、消息「中😀A\n 」、跟随系统主题）与视口配对：
  - `before-notice-1280.png` ↔ `after-notice-1280.png`
  - `before-notice-390.png` ↔ `after-notice-390.png`
  - 已将 gitignored `test-results/` 中的图片复制到任务目录。
- 定向复现：
  - `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/playground.test.tsx`
  - `npm run typecheck:console`
  - 浏览器工具 scope `focus`（`make browser-focus`）覆盖 1280 与 390。
- 待固定回归 `make verify-change` 复核构建、lint、组件全量与调用测试页公共浏览器回归。
