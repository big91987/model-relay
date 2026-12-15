# 【产品功能】调用测试支持一键清空待发消息

调用测试里粘贴了较长的待发消息后，想换问题时此前只能手动全选删除，而「清空对话」会清掉已经生成的内容、误操作会丢失需要比较的历史。现在消息输入框下方新增独立「清空消息」按钮，只清空当前未发送草稿，回收输入焦点，系统提示词、模型与发送选项、已完成对话和导出等行为保持不变。

Closes #227

## 改了什么

- `web/src/features/playground.tsx`：新增消息框引用；在消息字符数旁加入原生「清空消息」按钮（`type="button"`、`aria-controls="call-message"`、空草稿时 `disabled`），点击仅清空本地消息草稿并把焦点放回消息框，不触碰其他状态。
- `web/src/styles/app.css`：新增 `.call-message-meta` 弹性行布局，使计数与「清空消息」在桌面和窄屏下对齐、换行且沿用现有按钮与计数样式。
- `web/tests/playground.test.tsx`：新增「清空消息」两组组件用例，覆盖混合草稿清空、计数归零与焦点恢复、空草稿禁用与重新输入恢复、状态保留、无提交/请求/存储写入。
- `tests/browser/focus/playground.mjs`：追加调用测试页 1280 与 390 的「清空消息」鼠标/键盘旅程，以及入口可见、未被遮挡、与计数和原有操作不重叠的布局断言。
- 服务端 Go 代码与 `architecture.json` 无改动。

## 改动前后

改动前为基线 `main` `6f790a4`；改动后为当前候选（`6f790a4` + 本次 4 个文件改动，源摘要 `1d3c351b31978094da0feb5a1571608baf0b53743b9d3fe28c5c5ce914170af5`）。同一旅程与状态：系统提示词「系统😀」，消息「中😀A\n 」（含换行与尾随空白，消息字符数 5），主题为跟随系统（浅色），应用 API Key 字段在截图中已脱敏。

| 场景 | 改动前 | 改动后 | 版本 / 视口 / 主题 / 测试数据 |
| --- | --- | --- | --- |
| 桌面（调用测试页消息输入区） | ![改动前 1280](https://github.com/big91987/model-relay/blob/workflow/8e5d0c76f95b1d62fe7ba169fb579ab6/docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/development/evidence/before-notice-1280.png?raw=true) | ![改动后 1280](https://github.com/big91987/model-relay/blob/workflow/8e5d0c76f95b1d62fe7ba169fb579ab6/docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/development/evidence/after-notice-1280.png?raw=true) | 宽 1280；跟随系统（浅色）；系统提示词「系统😀」，消息「中😀A\n 」，计数 5 |
| 窄屏（调用测试页消息输入区） | ![改动前 390](https://github.com/big91987/model-relay/blob/workflow/8e5d0c76f95b1d62fe7ba169fb579ab6/docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/development/evidence/before-notice-390.png?raw=true) | ![改动后 390](https://github.com/big91987/model-relay/blob/workflow/8e5d0c76f95b1d62fe7ba169fb579ab6/docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/development/evidence/after-notice-390.png?raw=true) | 宽 390；跟随系统（浅色）；系统提示词「系统😀」，消息「中😀A\n 」，计数 5 |

## 如何验证

可复现步骤（仓库根目录，候选代码）：

1. 组件定向测试：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/playground.test.tsx`。
2. 调用测试页浏览器定向旅程：`go run ./tests/browser -focus tests/browser/focus/playground.mjs`（覆盖 1280 与 390）。
3. 项目固定回归入口：`make verify-change`（本轮节点 tests 执行回执 `test-results/verification/20261215T001744Z-1364282607`）。

实际结果：

- **组件定向测试**：`playground.test.tsx` 1 个文件 46 项测试全部通过（研发与独立 QA 分别运行一致，其中 252 项全量组件测试已包含这 46 项）。新增用例断言：混合草稿 `中😀A\n `、纯空白清空；鼠标 `click` 与键盘 `Enter`/`Space` 清空；清空后计数「消息字符数：0」且 `activeElement` 回到消息框；空草稿按钮禁用、重新输入恢复可用；系统提示词、模型、温度、最大输出、SSE 与已完成轮次保留；无表单提交、无新增 `fetch`、无浏览器存储写入；「清空对话」与导出行为不变。
- **浏览器定向旅程**：当前候选真实 Go 服务下，1280 与 390 各 100 项 checks 通过（各 2 张截图）。断言入口在空草稿禁用、有值可用；鼠标与键盘可清空并恢复焦点；清空全程无任何请求；入口可见、在视口内、`elementFromPoint` 命中自身，且与计数、消息框、温度标签及发送/清空对话/导出按钮无重叠。
- **固定回归（`make verify-change`）**：4 个选中组全部通过——`core`（`make format-check` / `make vet` / `make build`）、`node-lint`（`make lint`）、`node-react-components`（`make console-test`，36 个文件 / 252 项测试通过）、`browser-focus-matched`（`playground.mjs`，1280/390 各 100 checks）；`gate_exit=0`、`failed_commands=0`、`source_unchanged=true`。
- **独立 QA**：独立复算源摘要 `1d3c351b31978094da0feb5a1571608baf0b53743b9d3fe28c5c5ce914170af5`（368 files）与固定回归回执 `source_before`/`source_after` 一致；独立组件测试 46/46 通过，另以 2 项临时缺口补验覆盖从消息框按 Tab 可达按钮并键盘清空、流式轮次进行中清空草稿不中止请求且保留 API Key/不写浏览器存储；独立浏览器聚焦旅程 1280/390 各 100 checks 通过；代码审查回执 `architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`source_unchanged=true`。QA 结论为通过，无阻塞项、无未验 AC。

证据（分支 `workflow/8e5d0c76f95b1d62fe7ba169fb579ab6`）：

- [独立验收报告](https://github.com/big91987/model-relay/blob/workflow/8e5d0c76f95b1d62fe7ba169fb579ab6/docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/qa/exec-8/report.md)
- [固定回归摘要](https://github.com/big91987/model-relay/blob/workflow/8e5d0c76f95b1d62fe7ba169fb579ab6/docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/qa/exec-8/evidence/fixed-regression-summary.txt)
- [源摘要与候选一致性](https://github.com/big91987/model-relay/blob/workflow/8e5d0c76f95b1d62fe7ba169fb579ab6/docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/qa/exec-8/evidence/source-evidence.json)
- [独立组件测试日志](https://github.com/big91987/model-relay/blob/workflow/8e5d0c76f95b1d62fe7ba169fb579ab6/docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/qa/exec-8/evidence/vitest-playground.log)
- [缺口补验日志](https://github.com/big91987/model-relay/blob/workflow/8e5d0c76f95b1d62fe7ba169fb579ab6/docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/qa/exec-8/evidence/vitest-gap.log)
- [浏览器聚焦旅程回执](https://github.com/big91987/model-relay/blob/workflow/8e5d0c76f95b1d62fe7ba169fb579ab6/docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/qa/exec-8/evidence/browser-focus.txt)
- [研发实现记录](https://github.com/big91987/model-relay/blob/workflow/8e5d0c76f95b1d62fe7ba169fb579ab6/docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/development/implementation.md)

## 说明与限制

- 本期不涉及服务端改动，也无需真实供应商；固定回归中 `REAL_*` 私有供应商组因 `private_config_absent` 未运行，不在本任务范围。
- 浏览器旅程在无真实模型调用的会话中验证入口、布局与清空交互；已完成轮次、导出快照、在途流式轮次、API Key 保留与浏览器存储隔离按需求由组件层用例独立覆盖。
- 浏览器聚焦旅程按项目定向口径覆盖 1280 与 390 两个宽度。

## 待确认事项

- 无阻塞项、无未验 AC；PR 合并由仓库维护者按流程处理。
