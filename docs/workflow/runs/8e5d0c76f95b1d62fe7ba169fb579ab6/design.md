# Issue #227 设计：调用测试页「清空消息」

- Run：`8e5d0c76f95b1d62fe7ba169fb579ab6`；节点 design；执行 4；日期 2026-12-15
- 基线：main `6f790a4`；需求基线：`docs/workflow/runs/8e5d0c76f95b1d62fe7ba169fb579ab6/requirements.md`（Ready for Design，AC-1～AC-3 不变）
- 改动性质：`console-features` 单页局部增量（`web/src/features/playground.tsx` + `web/src/styles/app.css` 一条布局类）。不改服务端、共享组件、API、权限、数据或包边界；`architecture.json` 约束不变，无需更新。

## 1. 架构与影响分析

- 入口：`web/src/features/playground.tsx` 的 `PlaygroundPage`，消息状态 `message`（`setMessage`）与消息 `textarea#call-message`、计数 `small#call-message-count` 均在现有 `<form id="call-form">` 内；样式在 `web/src/styles/app.css` 的 `#call-form` 邻域。
- 新增状态：无。复用现有 `message` 与 `characterCount(message)`，仅新增一个消息输入框 `ref` 用于清空后恢复焦点。不写浏览器存储，不发请求，不调用 `send`。
- 不触碰：`system`、`key`/`model`/选项、`rounds`、`busy`/`controllerRef`、「清空对话」、`resend`、导出 `exportMarkdown`、发送校验与上下文组装；服务端零改动。
- 共享面：仅调用测试页使用，不抽公共组件；表单内新按钮为 `type="button"`，不参与提交语义。

## 2. 交互与视觉决策

- **入口形式**：消息计数下方的元信息行 `.call-message-meta`（flex、`flex-wrap: wrap`、`justify-content: space-between`、`align-items: center`、`gap: 8px`）左侧保持 `#call-message-count` 原文案与 id，右侧放普通按钮「清空消息」（`type="button"`，`aria-controls="call-message"`）。原生按钮可 Tab 聚焦、Enter/Space 触发，名称即可见文本「清空消息」，与「清空对话」可区分；鼠标点击同路径。**不添加全局或输入框内快捷键**，避免与输入法/编辑快捷键冲突及误触。
- **空草稿策略**：按钮始终渲染，`disabled={message === ''}`。空草稿时禁用（视觉变淡、不可聚焦/触发，符合浏览器原生禁用语义），避免显隐造成的布局抖动；输入任意字符（含空白、换行、emoji）即恢复可用；清空后回到禁用。
- **清空动作**：`onClick` 中仅 `setMessage('')` 并 `messageRef.current?.focus()`（用户主动点击/按键，同步聚焦即可），计数由 `characterCount('')` 派生为 0，`aria-describedby` 关联不变。不重置系统提示词、不触碰轮次、不触发表单校验/提交或模型调用。
- **桌面与 390px**：元信息行可换行，计数与按钮并排或上下排布均不重叠；计数仍位于输入框下方、温度标签上方。按钮沿用全局按钮样式（36px 最小高度、现有圆角/颜色），与页面风格一致。不改动原有 `.actions` 按钮组位置。

## 3. AC 覆盖清单（设计 → 验证）

| AC | 用户可见行为 | 研发定向检查（组件 `web/tests/playground.test.tsx`） | 浏览器聚焦旅程（`tests/browser/focus/playground.mjs`） |
|---|---|---|---|
| AC-1 | 非空草稿可用鼠标与键盘清空整段（含换行、空白、emoji）；计数归零；焦点回到 `#call-message`；空草稿禁用且重新输入后恢复；系统提示词与计数不受影响 | 扩展「Playground 输入字符数」或新增 describe：混合内容（`中😀A\n `）点击清除后 `value=''`、计数 `消息字符数：0`、`document.activeElement === messageInput`；空草稿按钮 `disabled`，输入后恢复；用键盘触发（聚焦按钮后 `fireEvent.click`/Enter 等价激活）验证；系统提示词与计数不变 | 扩展 `playground.mjs`：初始禁用；输入混合内容后按钮可见可用；鼠标点击后正文空、计数 0、`#call-message` 获焦；再输入后用键盘聚焦按钮并 Enter/Space 清空，同样断言焦点与计数；空后禁用、重新输入恢复 |
| AC-2 | 仅清空消息草稿；系统提示词、模型/选项、已完成轮次、清空对话、重发/停止/导出不变；无表单提交、模型调用或写请求 | 组件测试：设置系统提示词、模型/温度/最大输出/流式、存在已完成轮次（复用现有 stub 流程）后清空消息，断言各状态与轮次文本不变、`fetchMock` 调用次数不增、不新增轮次；清空后直接提交仍按空消息/缺 Key 既有校验；「清空对话」仍只清轮次；导出行为沿用既有用例不回归 | 旅程既有断言保留：`requests` 收集器在清空前后均为空；清空后系统提示词正文与计数、导出按钮与空会话导出提示保持；发送按钮状态不变 |
| AC-3 | 桌面与 390px 下入口清楚、可操作，不遮挡计数与原有按钮 | 组件层检查按钮名称与禁用态；布局由浏览器旅程承担 | 旅程在两种宽度断言「清空消息」可见、可用、位于视口内、与 `#call-message-count` 及相邻标签不重叠，计数既有不遮挡断言保持；「发送」「清空对话」「导出 Markdown」仍可见不被覆盖 |

固定回归已覆盖：`make verify-change` 的项目构建、lint、`playground.test.tsx` 全量与浏览器回归宽度的调用测试页旅程；本任务无需新增测试组或修改 `tests/change-rules.json`。

## 4. 关键反例与边界

- 草稿只含空白/单个换行/emoji：按 `message !== ''` 判定非空，可清空；计数按既有 Unicode 码点归零。
- 清空按钮位于 `<form>` 内：必须 `type="button"`，否则会触发表单提交（触发 `send` 的本地校验或模型调用）。
- 清空时 `busy` 进行中：只清当前草稿，不中止请求、不影响进行中的轮次与停止/重发按钮状态；清空后可继续编辑并在结束后发送。
- 浏览器旅程需用 `exact: true` 或 `#` 定位，避免「清空消息」与「清空对话」名称混淆。
- 既有旅程中计数纵向位置断言（位于下一个标签上方）在新增元信息行后仍须成立；若按钮换行导致计数行高变化应以 flex 布局保证计数本身不被遮挡。
