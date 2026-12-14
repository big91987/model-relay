# Issue #204 设计方案：调用测试输入区字符数

- Run：`630477647d8c986667872e2c5e4308de`；节点 design；执行 4；日期 2026-12-14
- 基线：main `3e94c263aa3ed90ccdd161bae7bf88b7decf135f`
- 需求：`docs/workflow/runs/630477647d8c986667872e2c5e4308de/requirements.md`（沿用 AC-1～AC-3）
- 结论：局部增量设计就绪，无需变更架构边界。

## 1. 改动位置与影响范围

仅修改 `web/src/features/playground.tsx` 的调用测试表单：
- 在 `call-system` 与 `call-message` 两个 textarea 各自下方增加一个计数展示元素。
- 新增一个模块内纯函数 `characterCount(value: string): number`，返回 `Array.from(value).length`。`Array.from` 按 Unicode 码点迭代，代理对（如 😀）计 1；不做空白裁剪、不做字素簇合并。
- 计数在渲染时直接从既有状态 `system` / `message` 派生，不新增 state、effect、事件处理、定时器或请求。

不改动：后端、接口、权限、持久化、路由、构建配置、`playground-export.ts`、样式文件与 `architecture.json`。属于 `console-features` 既有模块内行为，`console-features` 依赖（`console-shared`、`console-request-read`）不变。

## 2. 展示位置、文案与 DOM

保持现有 `label` 文本、字段顺序、`id`、`data-sensitive`、`required` 与 `onChange` 不变；计数位于对应输入框与下一个标签之间：

```tsx
<label htmlFor="call-system">系统提示词（可留空）</label>
<textarea id="call-system" data-sensitive="true" aria-describedby="call-system-count"
  value={system} onChange={event => setSystem(event.target.value)} />
<small id="call-system-count">系统提示词字符数：{characterCount(system)}</small>

<label htmlFor="call-message">消息</label>
<textarea id="call-message" data-sensitive="true" required aria-describedby="call-message-count"
  value={message} onChange={event => setMessage(event.target.value)} />
<small id="call-message-count">消息字符数：{characterCount(message)}</small>
```

要点：
- 文案含归属名称（`系统提示词字符数：N` / `消息字符数：N`），两个数字可区分；数字为无千分位的十进制整数，直接显示 `0` 等原值，不加单位后缀。
- 用 `<small>` 承接现有全局样式（`small{color:var(--text-label)}`），作为表单网格的直接子项独占一行并自然换行；不新增 CSS 文件改动，不遮挡输入框与操作按钮，1280 与 390 视口均可读。
- 不修改 `label` 文本，`getByLabelText('消息', { exact: true })` 与 `'系统提示词（可留空）'` 等既有查询继续有效；`aria-describedby` 只补充描述，不改变控件名称。
- 不使用 `aria-live`，避免每次按键重复播报；不添加 `maxLength` / `minLength` 或任何输入拦截。
- 不新增服务端或前端配置项，计数器唯一来源是输入框当前草稿值。

## 3. 关键行为与反例

- 纯计数规则：`''` → `0`；`'中😀A'` → `3`（不能用 `String.prototype.length`，它会得到 4）；`'中😀A\n '` → `5`；`'\n'` → `1`；仅空格/制表符按码点各计 1；`'é'`（e + 组合重音）计 2。
- 两区独立：系统提示词计数只依赖 `system`，消息计数只依赖 `message`；编辑任一区不改变另一区数字与正文。
- 初始进入页面两计数均为 `0`；清空任一输入区（包括全选删除或程序设为空串）后回到 `0`。粘贴、删除走同一 `onChange` 路径，无需额外处理。
- 无副作用：计数计算不调用 `fetch` 或任何 `console`/`requestDetail` 入口；不触碰 `rounds`、`formError`、`busy`、发送按钮 `disabled`、`required` 原生约束、停止/重发/清空/导出逻辑。编辑草稿不改变「导出 Markdown」基于已发送轮次的输出。
- 失败与边界：无异步过程与失败路径；计数器不截断超长文本计数，不因文本很长而改变布局溢出（`small` 在表单网格中换行）。

## 4. 验证入口与用例映射

- 组件测试（`web/tests/playground.test.tsx`，沿用 `consoleStub` + `stubFetch`）：
  - AC-1：初始两计数为 `0`；用 `fireEvent.change` 分别键入、粘贴、删除、清空系统提示词与消息，断言对应数字更新、清空回 `0`、另一区计数不变；断言 textarea 正文与既有字段/按钮仍在。
  - AC-2：未填 Key、未发送时输入 `中😀A` 断言 `3`，追加 `\n ` 断言 `5`；单换行断言 `1`；两输入区同一规则且互不串扰；断言 `fetch` 未被调用。
  - 回归：既有发送校验（消息必填、模型/Key 条件）、表单错误提示与导出 Markdown 用例保持通过；断言两个 textarea 无 `maxLength`、系统提示词与草稿不进入导出。
- 真实服务浏览器旅程：新增 `tests/browser/focus/playground.mjs`（与 `playground.tsx` 同名，`focus` 自动在 1280 与 390 两个视口、隔离真实 Go 控制台与已登录页面上运行）。覆盖 AC-1～AC-3：不选 Key 进入调用测试，记录初始 `0`；在 `#call-system`、`#call-message` 输入/粘贴/删除/清空并断言两计数文案与独立性、`中😀A`→`3`、追加换行和空格→`5`；在相同状态 `capture()` 截图后再 `check()`；断言计数元素可见且不遮挡输入框/按钮、页面无横向溢出；监听请求断言未出现 `/v1/chat/completions` 或 `/admin/api/workspace/playground/chat/completions` 调用且无管理写入；确认发送按钮/必填约束与 `#call-export` 导出 Markdown 行为不变。
- 正式回归：由自动化回归节点运行 `make verify-change`（`react-features` 规则选择 `node-lint`、`node-react-components`、`browser-console-one-width`，并运行改动的 `browser-focus` 旅程；仅单页改动且存在同名旅程时按测试说明以双视口 focus 旅程替代单视口遍历，实际以回执为准）。独立 QA 核对覆盖与真实验证证据。
- 架构检查：包边界无变化，无需更新 `architecture.json`；在开发中运行 `make architecture-check` 即可确认无新增违规。
