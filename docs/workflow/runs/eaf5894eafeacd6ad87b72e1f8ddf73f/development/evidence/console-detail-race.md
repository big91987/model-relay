# 固定回归 390px 视频详情断言偶发失败：受控复现与修正

本文件只记录测试夹具（`tests/browser/console.mjs`）的竞态与修正，不改变产品行为、
验收范围或真实供应商结论。

## 1. 现象（红）

固定回归 `make verify-change` 的 `full-quick: make verify-quick-gates` 在 390px 失败：

```
{"suite":"console-real-go-ui","stage":"seedance-success-390","result":"failed",
 "error_name":"AssertionError","error_text":"detail shows the provider", ...}
```

- 本地固定回归回执：`test-results/verification/20261204T064347Z-1841047510/verify.log:417`。
- 同一次回归的 1280/1440 通过；失败前 390 的 `speech_clone_*` 与 `speech_async_*`
  诊断均为 true，失败点在既有的 Seedance 视频旅程，不在本需求的专属音色路径。
- 修复前用项目浏览器工具立即重跑 `scope=390` 通过，属间歇竞态而非稳定产品错误。

## 2. 根因

`console.mjs` 的 Seedance 文生视频提交只等待 POST 响应，然后直接取列表首行：

```js
assert.equal((await seedanceSubmitted).status(),200);
const seedanceRow=page.locator('[data-video-task-id]').first();
const seedanceTaskId=await seedanceRow.getAttribute('data-video-task-id');
```

产品提交成功后由页面 `readList()` 再取一次列表；该往返晚于测试收到 POST 响应。
在刷新落地前，首行仍是上一段 MiniMax 任务（已 succeeded）。于是：

1. `seedanceTaskId` 可能是旧的 MiniMax 任务标识；
2. `waitFor([data-video-task-id=<旧标识>] [data-video-state=succeeded])` 立即通过；
3. 点击该行“查看”打开的是 MiniMax 详情，缺少 `Seedance（方舟）`，断言失败。

这也解释了同一失败里行文本断言已通过：`getAttribute`（旧首行）与紧随其后的
`textContent`（刷新后的新首行）跨过了同一次列表刷新。首帧旅程此前已按“首行不再
是提交前旧任务”做就绪判断（见 `console.mjs` 首帧段注释），文生段遗漏了同样的判断。

## 3. 修正（测试夹具）

- 文生提交：任务标识改取提交回执 JSON 的 `id`，再等待该标识的行并入列表；
  行文本断言改为该行作用域。
- 打开详情：先等 `#detail-title` 含该任务标识，再读取 `#detail-content`，
  避免读到上一份抽屉内容。
- 首帧提交：同样以提交回执 `id` 等待目标行，替换“首行 + 上一标识”的就绪判断。
- 同轮 1440 复验又暴露既有朗读自动播放计数竞态：`speech_syntheses` 在受控上游
  异步计数，显式播放前的基线可能早于本次唯一流的回执。改为提交前取基线，
  等本次提交回执到达后再比较显式播放前后计数（若显式播放真的新建请求仍会失败）。

断言语义未放宽：提交后一次厂商创建、同操作重放不重复、详情展示绑定厂商与远端
模型、显式播放不产生第二条上游请求，全部保留。

## 4. 复验（绿）

| 检查 | 结果 |
|---|---|
| 项目浏览器工具 `run scope=390`（修正后） | exit 0；`console-real-go-ui` passed，含 Seedance 文生/首帧与专属音色旅程 |
| 项目浏览器工具 `run scope=1280` | exit 0 |
| 项目浏览器工具 `run scope=1440`（修正自动播放计数后） | exit 0；`speech_autoplay_recovery` 等 true |
| 项目浏览器工具 `run scope=390`（两项修正后再次） | exit 0 |
| `node --check tests/browser/console.mjs` | 通过 |

日期：2026-12-04。浏览器工具均运行真实 Go 服务 + 显式标注的受控回环上游；
不含真实样音、供应商凭据、访问 URL 或本机路径。
