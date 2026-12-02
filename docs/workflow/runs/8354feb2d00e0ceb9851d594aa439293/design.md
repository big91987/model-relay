# 设计方案：将当前 Playground 对话导出为 Markdown（Issue #169）

- Run：`8354feb2d00e0ceb9851d594aa439293`；节点 design；执行 4；日期 2026-12-03。
- 基线：`main` `ff6fa47e778b8d8851ff3a1791a6784644e1f069`（第 14 项 PR #168 已合入；第 04 项多轮 Playground PR #152 已在基线内）。
- 上游需求：`docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/requirements.md`（Ready for Design）。
- 结论：**Ready for Development**。纯前端增量：在现有 Playground 页增加「导出 Markdown」入口，新增一个功能内纯序列化/下载模块，把点击瞬间的 `rounds` 按页面顺序写成 UTF-8 Markdown 并触发浏览器下载；不新增服务端接口、存储、权限或依赖，不改网关/计量/日志/CSV 导出/视频下载。

## 1. 改动范围

| 层 | 文件 | 改动 | 规模 |
|---|---|---|---|
| 功能模块（新增） | `web/src/features/playground-export.ts` | Markdown 序列化、文件名生成、本地 Blob + anchor 下载（含失败抛出） | 新增，约 70 行 |
| 页面 | `web/src/features/playground.tsx` | 增加 `导出 Markdown` 按钮与点击处理；空会话/失败经 `c.notice` 提示 | 约 25 行 |
| 组件测试 | `web/tests/playground.test.tsx` | 新增导出用例组，覆盖 AC-1～AC-5 | 新增用例 |
| 浏览器旅程 | `tests/browser/console.mjs` | Playground 阶段增加真实下载、流中/停止/失败状态、空态、受控下载失败与恢复、隐私断言 | 扩展既有阶段 |

不改动：`tests/browser/console.go`（现有受控上游已能产生完成、挂起、停止、中断四类状态，无需新夹具分支）、`internal/**`、`web/src/shared/**`、`web/src/app/**`、`web/src/styles/**`、`architecture.json`、CSV/账单导出（`editors.tsx`/`api.ts`）与视频下载（`videos.tsx`）。

## 2. 入口与交互

- 在现有 `#call-form` 的 `.actions` 行（发送/停止/重发/清空之后）新增：

  ```tsx
  <button type="button" id="call-export" onClick={exportMarkdown}>导出 Markdown</button>
  ```

  - 必须 `type="button"`，避免在表单内触发提交。
  - 不设 `disabled`：空会话、流式进行中、失败后都必须可点击（AC-5、AC-3）；`.actions` 已 `display:flex; flex-wrap:wrap`，390px 自动换行，不需要新增 CSS，也不引入横向溢出。
- 点击处理顺序：
  1. 先 `c.notice('')` 清掉上一条导出提示；
  2. `rounds.length === 0` → `c.notice('当前会话没有可导出的对话')`，直接返回，不创建 Blob/URL、不触发下载；
  3. 否则 `savePlaygroundMarkdown(rounds, playgroundMarkdownFilename(new Date()))`；
  4. `catch` 任意异常（序列化、`Blob`、`URL.createObjectURL`、`anchor.click`）→ `c.notice('导出失败，请重试')`。不记录原始异常文本，避免把内部细节带到界面。
- 导出完全同步、不碰 `busy`/`busyRef`/`controllerRef`/`rounds`/`key`/`model`/`system`/参数状态；失败后会话、Key、输入和按钮状态原样保留，可继续发送/停止/清空并重试（AC-5、R8）。
- 成功下载即反馈，不额外弹成功提示（`c.notice('')` 保持空）。

## 3. Markdown 输出契约

### 3.1 模板

以两轮为例，文件为 UTF-8、`\n` 换行、以换行结尾；空行固定为两个换行符：

```markdown
# Playground 对话

## 第 1 轮

**用户**

第一轮用户原文

**模型**

第一轮模型原文

## 第 2 轮

**用户**

第二轮用户原文

**模型**

第二轮模型原文
```

- `# Playground 对话` 是文件标题；`## 第 N 轮`（从 1 开始，按 `rounds` 数组顺序）是轮次边界；`**用户**` / `**模型**` 是角色标注，紧邻对应正文。
- 轮次之间不插入 `---`、引用块或缩进；正文块前后各保留一个空行，正文内部字节不再加工。
- 页面可见顺序即 `rounds` 顺序（`#call-output` 也用同一数组渲染），不排序、不去重、不合并轮次。

### 3.2 状态映射

| `round.status` | 页面可见 | 导出正文 | 状态块（置于该轮模型正文之后） |
|---|---|---|---|
| `complete` | 回复或「（无文本输出）」 | `assistant` 原样；为空则不写正文，也不写占位 | 无 |
| `pending` | 已到片段或「正在调用…」 | `assistant` 原样；为空则不写正文，不写「正在调用…」 | `> 状态：生成中` |
| `stopped` | 已到片段或「（无文本输出）」 | `assistant` 原样；为空则不写正文 | `> 状态：已停止（费用可能待确认）` |
| `failed` | 已到片段或「（无文本输出）」+ 失败原因 | `assistant` 原样；为空则不写正文 | `> 状态：失败（{errorText}）`；`errorHint` 非空时为 `> 状态：失败（{errorText}；{errorHint}）` |

- 状态只来自 `round.status`，不根据正文是否为空猜测；「正在调用…」「（无文本输出）」是 UI 占位，绝不写入模型正文（R3、AC-3）。
- `failed` 的 `errorText`/`errorHint` 取页面已展示的文本（如「上游响应不符合协议」「费用可能待确认」），不含请求 ID、用量、耗时。
- `complete` 不出现任何「生成中/已停止/失败」字样。

### 3.3 正文保真

- 序列化只做字符串拼接，不 HTML 转义、不做 Markdown 转义、不压缩空行、不 trim 模型回复、不包裹代码围栏、不统一换行。
- 用户消息是发送时已 `trim` 的字符串；模型回复按页面状态原值写入。中文、emoji、其它 Unicode、行内代码、含反引号的代码围栏、标题、列表、链接、`<tag>`、`&`、空行逐字保留（AC-2）。
- 导出器从不解析正文，因此正文里出现 `##`、`用户`、`模型`、代码围栏等字样不会造成切割或丢失；引用/标题只由导出器在固定位置生成。
- 编码：`new Blob([content], { type: 'text/markdown;charset=utf-8' })`，无 BOM，浏览器按 UTF-8 写出。

### 3.4 文件名

`playground-YYYYMMDD-HHmmss.md`（点击时刻的本地时间，月日时分秒补零，例如 `playground-20261203-143005.md`），不含 Key、模型别名、租户、用户或请求标识。同一秒内重复导出由浏览器自动改名，不额外处理。

## 4. 实现结构

新增 `web/src/features/playground-export.ts`，只被 `playground.tsx` 使用：

```ts
export interface ExportableRound {
  user: string;
  assistant: string;
  status: 'pending' | 'complete' | 'stopped' | 'failed';
  errorText: string;
  errorHint: string;
}

export function renderPlaygroundMarkdown(rounds: readonly ExportableRound[]): string;
export function playgroundMarkdownFilename(at: Date): string;
export function savePlaygroundMarkdown(rounds: readonly ExportableRound[], filename: string): void; // 失败时抛错
```

- `renderPlaygroundMarkdown` 是纯函数，只读取上述五个字段；调用方直接传入 `Round[]`（结构类型兼容），序列化器**不 spread**、不读取 `requestId`/`usage`/`durationMs`，从类型层面固化白名单（R6、AC-4）。
- `savePlaygroundMarkdown` 负责 `Blob` → `URL.createObjectURL` → 创建 `<a download>` → `click()` → `window.setTimeout(revoke, 1000)`；任何一步抛错都向上传播，由页面统一提示。`createObjectURL` 在 `try` 之前调用，避免在未创建 URL 时误 revoke。
- `playgroundMarkdownFilename` 用 `Date` 的本地 getter 手工补零，输出稳定可断言。
- 不抽取共享下载工具、不改现有 `exportData`（CSV）与视频下载：它们各自带服务端接口语义，重构只会扩大回归面；本项只有一个消费者，功能内模块已满足测试与分层要求。若将来出现第二个本地内容导出消费者，再提升到 `web/src/shared/`。

页面处理（加入 `PlaygroundPage`）：

```tsx
const exportMarkdown = () => {
  c.notice('');
  if (rounds.length === 0) {
    c.notice('当前会话没有可导出的对话');
    return;
  }
  try {
    savePlaygroundMarkdown(rounds, playgroundMarkdownFilename(new Date()));
  } catch {
    c.notice('导出失败，请重试');
  }
};
```

- 时点快照：`rounds` 来自点击时的已提交渲染；后续 SSE 增量只更新组件状态，不会修改已生成字符串或其 `Blob`（AC-3、R5）。
- 导出不调用 `c.api`、`fetch`、存储或日志；不改变请求次数与后续上下文。

## 5. 空态、失败与恢复（AC-5）

| 场景 | 行为 | 页面结果 |
|---|---|---|
| 空会话点击导出 | 不建 Blob/URL、不下载 | `#notice`（`role="status"`）显示「当前会话没有可导出的对话」 |
| 下载链路受控失败 | `try/catch` 吞掉异常细节并提示 | `#notice` 显示「导出失败，请重试」；不产生文件 |
| 失败后恢复 | 再次点击重新走完整流程 | 下载成功、内容完整；会话/Key/模型/输入不变 |
| 失败后继续会话 | 导出不影响 `busy`/AbortController | 可继续发送、停止、清空、重发 |

提示复用外壳现有 `c.notice` / `#notice`，与页面其他提示一致；不新增页面级错误区域或样式。

## 6. 隐私与元数据边界（AC-4）

- 唯一输入是 `rounds` 中 `user`、`assistant`、`status`、`errorText`、`errorHint`；标题、轮次号和角色标签是导出器生成的固定结构文本。
- 不写入：应用 API Key（`key`）、系统提示词（`system`）、模型别名（`model`）、温度/最大输出长度、`requestId`、`usage`、`durationMs`、租户/用户身份、目录错误、任何 `data-*` 调试内容。
- 不读取也不发送任何管理 API/网关请求；不写 `localStorage`/`sessionStorage`/Cookie；不 `console.log` 会话内容。
- 若用户自己把敏感文本输入消息正文，它属于可见对话内容，按 §3.3 原样保留；验证夹具把「配置侧秘密」与「正文文本」分开构造（系统提示词标记、Key、模型别名只在配置，正文只用受控测试文本）。

## 7. 验证设计

### 7.1 React 组件测试（`web/tests/playground.test.tsx`）

复用现有 `consoleStub`、`stubFetch`、`abortableSse` 与 Blob/anchor 桩模式（参照 `records-export.test.tsx` 的 `URL.createObjectURL` + `HTMLAnchorElement.prototype.click` 桩）。新增用例组「Playground 导出 Markdown」：

| 用例 | 覆盖 |
|---|---|
| 三轮完成会话导出：捕获 Blob 文本，断言用户/模型顺序、角色标注、轮次边界、文件名 `.md` 与时间戳模式、重复导出内容相同；`fetch` 次数不变 | AC-1、R1/R2 |
| Unicode/Markdown 保真：正文含中文、emoji、空行、行内代码、含反引号的代码围栏、`<tag>`、`&`，断言原始多行片段逐字出现、未被转义/压缩 | AC-2、R3 |
| 流中快照：流挂起时导出，断言含已到片段与「生成中」、不含后续增量与「正在调用…」；释放流后再次导出得到完成正文，先前 Blob 文本不变 | AC-3、R5 |
| 停止与失败：停止轮含片段 +「已停止」；失败轮含片段 +「失败」+ 页面失败原因；均不带完成标注 | AC-3、R4 |
| 隐私：填入 Key/系统提示词/模型/参数并完成一轮（有 requestId/usage/耗时），断言文件不含这些值与「用量」「耗时」「tokens」「请求 」；导出期间无新增 `fetch`、无存储写入 | AC-4、R6 |
| 空会话：点击导出显示「当前会话没有可导出的对话」，未调用 `createObjectURL`/`click` | AC-5、R7 |
| 受控失败与恢复：`createObjectURL` 一次性抛错 → 显示「导出失败，请重试」、无 anchor 点击、会话与 Key/输入保留；恢复后重试成功，且之后仍可发送 | AC-5、R8 |
| 待首帧的 `pending` 轮：断言不写「正在调用…」占位，只写「生成中」，不编造正文 | AC-3、R3 |

（最后一组可用永不发首帧的 `ReadableStream` + abort 构造，沿用现有闸门思路。）

### 7.2 真实 Go 服务浏览器旅程（`tests/browser/console.mjs`）

复用 `console-real-go-ui` 导航与受控上游（`provider: controlled_http_not_supplier`），现有 Playground 阶段不弱化、不删除：

1. **两轮完成导出（`playground-two-turns-<width>`）**
   - 进入页面、尚未发送时点击导出：断言 `#notice` 含「当前会话没有可导出的对话」，短窗口内无 `download` 事件；仍显示「尚未调用」。
   - 完成既有两轮流式对话后，在 `page.on('request')` 计数与 `/test/facts` 的 `dispatches` 数量前后对比下执行 `Promise.all([page.waitForEvent('download'), click])`；断言导出期间没有 `/v1/chat/completions` 或 `/admin/api/` 新请求、`dispatches` 不变。
   - 用 `download.path()` + `fs.readFile` 读取字节并按 UTF-8 解码：文件名匹配 `^playground-\d{8}-\d{6}\.md$`；用户/模型片段按页面顺序出现且各带角色标注；含两轮正文；不含 `issued.key`、`controlled system prompt`、`model-<width>`、`firstID`、`secondID`、`tokens`、`请求 `、`耗时`、「正在调用」、「（无文本输出）」。
   - 再次导出，断言两次文件正文完全相同。
   - **受控失败与恢复**：`page.evaluate` 保存并替换 `URL.createObjectURL` 为抛错实现 → 点击导出 → 断言 `#notice` 含「导出失败，请重试」、无 `download` 事件、轮次数/Key/输入未变 → `page.evaluate` 恢复原函数 → 再导出成功，正文与之前一致。随后继续既有「查看同Request ID日志」阶段，证明失败后会话仍可用。
2. **生成中与已停止（既有 `cancel-<width>` 阶段）**
   - 使用 `controlled cancel input`（夹具先发首个增量再挂起）：首个增量可见但流未结束时导出 → 断言文件含该片段与 `> 状态：生成中`，不含后续 usage/`[DONE]` 内容与占位文本。
   - 点击停止后再次导出 → 断言含片段与 `> 状态：已停止`，不含「生成中」。
3. **失败（既有 `playground-interrupt-<width>` 阶段）**
   - 中断轮显示「上游响应不符合协议」后导出 → 断言含片段、`> 状态：失败`、页面失败原因，不含请求 ID/用量；随后照常重发成功。
4. **390px**：以上按钮通过 `getByRole('button', { name: '导出 Markdown' })` 可见可点；既有 `all-pages` 的 `scrollWidth <= innerWidth` 断言继续覆盖无横向溢出。

浏览器失败注入只存在于测试 harness 的页面上下文，不新增产品端点、不改夹具或数据；恢复在同一 SPA 会话内完成，不清空对话。

### 7.3 选测与预期分组

改动命中：

- `web/src/features/**` → `node-react-components`、`browser-console-one-width`；
- `web/tests/**` → `node-react-components`；
- `tests/browser/*.mjs` → `browser-console-quick`、`node-frontend`；
- 始终保留 `core`（format-check、vet、build）。

预计实际执行：`core`、`node-react-components`、`browser-console-one-width`、`browser-console-quick`、`node-frontend`；未改 `tests/browser/**/*.go`，预期不触发 `go-tests-browser`。实际以 `make verify-change` 回执为准。

## 8. 架构与边界核对

- `architecture.json` 存在且与当前生产模块一致；新增 `web/src/features/playground-export.ts` 落在 `console-features` 的 `web/src/features/**` glob 内，仅被同模块页面引用、不引入跨模块依赖，`console-shared` 无改动，因此**不修改 `architecture.json`**，预计 `make architecture-check` 保持通过。
- 无 Go 包、管理 API、权限、数据模型、schema 或持久化变化；`docs/engineering/console-architecture.md` 的模块职责与入口说明不变，无需同步修改。
- 受影响的共享组件/接口：仅复用外壳 `c.notice` / `#notice` 反馈通道与既有 `.actions` 布局；不改变其契约。
- 受影响旅程：`console-real-go-ui` 的 Playground 阶段（三视口），其余页面旅程不变。

## 9. 风险与对策

| 风险 | 对策 |
|---|---|
| 把「正在调用…」等占位当模型正文 | 序列化器只读 `assistant` 字段；空正文不写；组件测试专门覆盖待首帧 `pending` |
| 为美化转义/缩进/包裹代码，破坏原文 | 纯字符串拼接、零转义；AC-2 用例逐字断言 |
| 流式期间禁用导出 | 按钮不设 `disabled`；流中导出用例证明时点快照 |
| 导出失败清空会话或卡忙 | 导出不触碰发送状态；`try/catch` 只提示；浏览器失败恢复阶段验证 |
| 配置或调试元数据混入 | 序列化器类型只含五个字段、不 spread；浏览器与组件双层断言秘密和元数据缺失 |
| 只靠 jsdom 桩冒充下载 | 真实 Go 服务 + Playwright `download` 事件 + 文件字节校验 |
| 390px 按钮导致横向溢出 | 复用 `.actions` flex-wrap；旅程在 390 视口断言可见与 `scrollWidth` |

## 10. 验收条件追踪

| 验收条件 | 设计落点 |
|---|---|
| AC-1 页面顺序 + 角色 | §3.1 模板、§7.1 用例 1、§7.2 阶段 1 |
| AC-2 Unicode/Markdown 保真 | §3.3、§7.1 用例 2、§7.2 阶段 1 正文断言 |
| AC-3 生成中/已停止/失败真实状态 | §3.2、§7.1 用例 3–5/8、§7.2 阶段 2–3 |
| AC-4 隐私与元数据排除 | §4 白名单、§6、§7.1 用例 5、§7.2 阶段 1 |
| AC-5 空会话与下载失败可恢复 | §2、§5、§7.1 用例 6–7、§7.2 阶段 1 失败注入与空态 |
| AC-6 固定回归 + 架构审查 + 独立 QA | §7.3 选测、§8 边界核对；证据由 QA 按同一候选复核 |

无阻塞项；设计范围内无需用户补充业务规则。下游实现时若发现现有 `cancel`/`interrupt` 夹具时序不足以稳定截取「流中」时点，可在 `tests/browser/console.go` 增加等价的挂起分支（会额外命中 `go-tests-browser`），但不得改变产品路径或用测试专用产品端点。
