# 设计方案：恢复 MiniMax 与 Seedance 成品视频的浏览器预览（Issue #187）

- Run：`5f42fc81a8468160ca3e6bbb001a143f`；节点 design；执行 4；日期 2026-12-05
- 来源：[Issue #187](https://github.com/big91987/model-relay/issues/187)；需求基线 [requirements.md](requirements.md)；基线代码 `0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853`
- 结论：**Ready for Development**。采用同源授权成品地址播放，保持基线与生产 CSP 不变；不新增/修改服务端接口与授权语义。验证以真实解码与 `currentTime` 前进为准，替换不可解码的文本夹具为显式标注的受控可解码 MP4。
- 本节点只给方案、失败处理与验证边界，不实现、不运行回归、不声明任何 AC 通过。

## 1. 根因与设计边界

| 事实 | 设计含义 |
|---|---|
| 预览把 `ApiClient.download` 取得的 Blob 经 `URL.createObjectURL` 赋给 `<video id="video-artifact-player">`（`web/src/features/videos.tsx:331-368`），`src` 为 `blob:` | 缺陷在预览地址，不在厂商协议或成品字节 |
| 控制台响应 CSP 为 `default-src 'self'; script-src 'self'; style-src 'self'; connect-src 'self'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'self'`（`internal/relay/server.go:186`），未声明 `media-src` | 媒体元素受 `default-src 'self'` 约束；`blob:` 不属于 `'self'`，被拦截 |
| 成品端点 `GET /admin/api/video-tasks/{id}/artifact` 经会话与租户范围复核后返回 `video/mp4`，`download=1` 转附件（`internal/relay/video_api.go:412-445`） | 内容与授权链本身可用；修复只需让媒体元素通过该同源端点取内容 |
| 语音播放器已用同源相对地址 `<audio src>` 在现行 CSP 下工作（`web/src/features/speech.tsx:506,612`、`web/src/shared/api.ts:84-89`） | 同一模式可直接复用，不需要改 CSP |
| 浏览器夹具对所有成功任务返回固定文本字节（`tests/browser/console.go:35`） | 文本字节不可解码，必须换成真实可解码 MP4 才能证明播放 |
| 现有旅程只断言预览 `src` 以 `blob:` 开头且元素可见（`tests/browser/console.mjs:1188-1199`，另见 `2013`、`2269-2271`） | 必须改为断言解码、尺寸/时长、播放进度与无 CSP 拦截 |

**范围**：只改两家共用的预览链路、受控样本与检查断言，并补一处控制台架构说明。不改变 MiniMax/Seedance 的创建、轮询、状态映射、产物存储、字节校验、下载响应语义，不改变鉴权模型、数据库记录与 CSP。

## 2. 方案选择

| 方案 | 结果 | 判断 |
|---|---|---|
| A. 媒体元素直接指向同源授权成品地址 | `/admin/api/video-tasks/{id}/artifact?tenant=…` 与页面同源；同源媒体请求自动带会话 Cookie；`media-src` 回退 `default-src 'self'` 即允许；与语音播放器一致 | **采用**。无新端点、无 CSP 变更、无 blob，授权仍在服务端 |
| B. 保留 `blob:` 并把 `media-src` 扩为 `'self' blob:` | 能播放，但把任意脚本生成的 blob 媒体纳入策略，且与 R3“优先保持基线指令集合”冲突 | 拒绝。无可证明的必要性 |
| C. 使用厂商签名直链或匿名公开地址 | 绕过成品端点授权，违反 R2/R3，泄露时间受限链接 | 拒绝 |

方案 A 的代价：一次预览仍会像现有 blob 方案一样取回整段成品；端点不承诺 Range/seek，本期不新增（需求非目标）。浏览器需先下载完成或足够数据后才进入可播状态，与真实成品大小无关地保持既有行为。

## 3. 前端设计（`web/src/features/videos.tsx`）

在 `videos.tsx` 内抽出一个局部组件（同文件，不新增模块边界）承载预览状态与清理。组件不读取 React context，只接收父级 `openDetail` 闭包传入的已声明地址与回调，因此现有 `attachDetailHost` 详情宿主测试无需额外 Provider：

```tsx
<VideoArtifactPreview
  key={value.id}
  previewUrl={c.api.url(c.scoped(`video-tasks/${encodeURIComponent(value.id)}/artifact`))}
  downloadName={`${value.alias}-${String(value.id).slice(0, 8)}.mp4`}
  onDownload={() => c.api.download(c.scoped(`video-tasks/${encodeURIComponent(value.id)}/artifact?download=1`))}
  notice={c.notice}
/>
```

组件职责与关键行为：

1. **地址**：`previewUrl` 在渲染 ready 任务时由共享传输生成，不等于发起请求；点击「预览」时设置 `src = previewUrl`，得到 `/admin/api/video-tasks/{id}/artifact?tenant=…`。不使用 `ApiClient.download`、不创建 `blob:`、不请求厂商链接。同源媒体元素请求自动携带现有会话 Cookie，服务端仍按会话 + 租户范围校验；不新增任何授权参数。
2. **可见性**：`src` 为空时 `<video id="video-artifact-player" controls hidden />`；点击预览后仅在设置地址后取消 `hidden`。不设置 `autoplay`，由用户通过播放器控件开始播放（AC-1/AC-2 的操作口径）。
3. **错误处理**：`<video onError>` 时隐藏播放器并调用 `notice('预览不可用：成品可能已失效或会话已过期，请刷新任务详情后重试。')`。媒体元素无法读取 401/404/409 的 JSON 错误体，因此不假装区分错误码；精确的 HTTP 授权语义仍由服务端及既有 Relay 测试保证（见 §6）。
4. **生命周期**：组件卸载（关闭详情、切页、切租户、退出）时 `pause()`、`removeAttribute('src')`、`load()`，中止媒体请求；不再产生 `URL.createObjectURL`，因此没有需要 revoke 的对象地址与泄漏。`key={taskId}` 保证同一详情抽屉切换到另一任务时重挂载并清空上一条产物的地址；同一任务内「刷新详情」保留当前播放状态。
5. **下载保持原样**：继续 `ApiClient.download(.../artifact?download=1)` + `blob:` + `<a download>`，文件名仍为 `${alias}-${id 前 8 位}.mp4`；下载不经过媒体元素，不受 `media-src` 回退影响。预览改动不触碰下载代码。
6. **就绪门控保持**：仅在 `artifact_state === 'ready'` 时渲染预览/下载操作；`pending`/`unavailable` 继续显示既有产物状态文案且没有可点击预览（R7）。
7. **无厂商分支**：MiniMax 与 Seedance 走同一组件、同一端点、同一断言；不按 `provider` 分支（R1）。
8. **既有定位契约**：保留 `id="video-artifact-player"`、`data-video-preview`、`data-video-download` 与「预览」「下载视频」按钮文案，既有旅程定位不变。

受影响面：`videos.tsx`（改）；`ApiClient.url`（复用，不改）；`DetailDialog` 的关闭即卸载语义（依赖，不改）；成品 HTTP 端点与授权（不改）；`console-real-go-ui` 旅程（扩展）；`docs/engineering/console-architecture.md`（补媒体约定）。无共享传输接口、权限模型或数据边界变化。

## 4. 安全与授权不变式

- CSP **保持不变**（与基线指令集合逐项一致），不新增 `media-src`、通配符、`data:`、外部来源或 `unsafe-*`，不删除 CSP。预览地址为同源相对路径，因此由 `default-src 'self'` 覆盖。
- 成品端点行为不变：无会话 401；他租户/不存在按既有 404；产物未就绪 409 `video_artifact_unavailable`；均在返回任何产物字节前拒绝；返回 `Content-Type: video/mp4`，非下载请求 `Content-Disposition: inline`，下载请求附件与既有文件名。
- 页面、网络与存储中只出现同源授权路径；不出现厂商凭据、签名下载链接或匿名公开地址。

## 5. 受控可解码样本与浏览器夹具

### 5.1 受控样本

- 内容：**AV1-in-MP4**（`codec_name=av1`），160×120，10 fps，4.000 秒，无音轨，`+faststart`；参考文件 6607 字节，SHA-256 `2ad9c8ad86299e39c035bc2b5fbca268d4c286e5b2c4a93bad6695b2170d3ecb`。
- 选择依据：本机固定的 Playwright Chromium 媒体管线包含 dav1d AV1 解码器（`media/filters/dav1d_video_decoder.cc`）与 FFmpeg MP4 解复用，但未包含媒体 H.264 解码器（无 `media/video/h264_decoder.cc`；H.264 相关实现来自 WebRTC/openh264 编码路径）。因此不能假定 H.264 MP4 可解码；AV1-in-MP4 与产品现有 `video/mp4` 内容类型一致，无需改端点。
- 参考生成命令（只生成一次，提交编码后的常量；测试不得在运行时重新生成）：

```sh
ffmpeg -y -f lavfi -i "testsrc=size=160x120:rate=10:duration=4" \
  -c:v libsvtav1 -preset 12 -crf 50 -pix_fmt yuv420p \
  -movflags +faststart -an -map_metadata -1 controlled-video.mp4
```

- 附录 A 给出参考 base64（标准编码，忽略换行）。实现可将该值作为 Go 常量解码为 `[]byte`，并在注释中显式标注“隔离、显式标注的受控测试上游样本，不是真实供应商集成”。
- 样本时长 4 秒，为 AC-1/AC-2 的约 1.5 秒观察窗口留出余量，避免采样时恰好播完导致 `paused` 歧义。

### 5.2 `tests/browser/console.go`

- 用可解码 MP4 字节替换 `videoArtifactPayload` 文本常量；MiniMax `/v1/artifact/` 与 Seedance `/ark/api/v3/artifact/` 两条受控产物路由返回同一字节，`Content-Type` 继续 `video/mp4`，不改变下载到产品存储的路径。
- 新增受控夹具只读路由 `GET /test/video-artifact`（沿用既有 Bearer 夹具鉴权），返回同一样本字节，供旅程计算 SHA-256，避免在 Go 与 mjs 各写一份大常量造成漂移。
- 既有创建次数、任务状态推进、`resetVideoFixture` 语义不变。

### 5.3 `tests/browser/console.mjs`

1. **CSP 头快照**：主旅程 `page.goto(origin+'/admin/')` 改为接收响应，读取 `content-security-policy`，断言包含基线的 `default-src 'self'`、`script-src 'self'`、`style-src 'self'`、`connect-src 'self'`、`frame-ancestors 'none'`、`object-src 'none'`、`base-uri 'none'`、`form-action 'self'`，且不含 `unsafe-inline`、`unsafe-eval`、`media-src *`、外部 `media-src`、`data:`/`blob:` 媒体来源；头快照写入证据 JSON。
2. **CSP 事件**：页面创建后通过 `addInitScript` 安装 `securitypolicyviolation` 收集器（记录 `violatedDirective`、`blockedURI`、`disposition`）；每次预览前清空，播放采样后断言为空。
3. **真实播放采样** `expectVideoPlayback(page, {provider, taskId, width})`：
   - 点击「预览」，等待同源 `GET /admin/api/video-tasks/{id}/artifact` 响应且状态 200；读取 `src`，断言与页面同源；断言 `pathname` 精确等于该成品端点（只经授权端点，不出现厂商地址）。
   - 等待 `readyState >= 2`、`videoWidth/videoHeight > 0`、`duration` 为有限正数（3.5–4.5 秒），并断言 `video.error` 为空；超时即失败。
   - 单击播放器画面（元素内 `(20,20)` 偏移，避开原生控件条）作为真实用户手势开始播放；**不**用脚本调用 `play()` 兜底——控件路径失败必须暴露。
   - 轮询到 `!paused && currentTime > 0` 记 `t0`；等待 1600 ms 记 `t1`；断言 `t1.currentTime - t0.currentTime >= 0.5`、未重置、`readyState >= 2`、`video.error` 为空。
   - 断言该阶段 `securitypolicyviolation` 为空；播放中截图 `test-results/videos-preview-${provider}-${width}.png`；返回证据对象（provider、`readyState`、尺寸、时长、`t0/t1`、`paused`、`error`、`csp_violations`）。
4. **应用位置**：MiniMax 旅程阶段（现 `tests/browser/console.mjs:1184` 附近）与 Seedance 旅程阶段（现 `2005` 附近）分别调用；删除 `src` 以 `blob:` 开头的旧断言（`1191-1196`）；主题旅程（`2269`）只保留播放器可见断言，地址改为同源路径后仍成立。
5. **下载哈希**：提交视频前先 `GET /test/video-artifact` 取样本字节，`videoHash = sha256(sampleBytes)`；保留两条任务下载文件名、非空字节与 SHA-256 等于 `videoHash` 的断言，并记录字节数（证明下载文件可打开且与预览解码的受控样本一致）。
6. **证据文件**：每个宽度写 `test-results/video-playback-${width}.json`，含 `csp_header`、两条 provider 的采样、`csp_violations`（应为空）、截图列表、`sample_bytes` 与授权负例状态；报告只含脱敏事实。
7. **授权负例（固定入口内）**：用无 Cookie 的独立 `browser.newContext()` 请求同一成品端点，断言 401 且响应体不含 MP4 头 `ftyp`；用当前会话请求不存在的任务 ID，断言 404 且不返回产物字节。他租户成员 404 与未就绪 409 `video_artifact_unavailable`（在返回字节前拒绝）继续由既有 Relay 用例覆盖，见 §6.3。

## 6. 持久测试、选测与独立 QA

### 6.1 组件测试（`web/tests/videos.test.tsx`）

- 共享桩补 `api.url: vi.fn(path => '/admin/api/' + path)`（现有桩在 `web/tests/videos.test.tsx:31`）。
- 新增用例：
  1. **同源预览地址**：打开 `artifact_state=ready` 任务详情点「预览」，断言 `<video>` 的 `src` 由 `api.url(scopedPath)` 得到、指向 `video-tasks/{id}/artifact`，元素取消 `hidden`；断言预览未调用 `api.download`（不再取 Blob）。
  2. **媒体错误不伪造成功**：设置 `src` 后触发 `error` 事件，断言播放器重新隐藏且出现「预览不可用」类提示。
  3. **未就绪无预览**：`artifact_state` 为 `pending`/`unavailable` 的详情显示既有产物状态文案，且没有「预览」「下载视频」按钮。
- 既有目录过滤、参数域、幂等提交、失败纠正、轮询清理用例保持原样。

### 6.2 选测分组

按 `tests/change-rules.json` 现有规则，改动文件与预期组：

| 改动 | 命中组 |
|---|---|
| `web/src/features/videos.tsx` | `node-react-components`、`browser-console-one-width` |
| `web/tests/videos.test.tsx` | `node-react-components` |
| `tests/browser/console.go` | `go-tests-browser`、`browser-console-quick` |
| `tests/browser/console.mjs` | `browser-console-quick`、`node-frontend` |
| `docs/**` | 只有基础检查 |

合并后 `make verify-change` 实际应执行 `core`、`node-react-components`、`browser-console-one-width`、`go-tests-browser`、`browser-console-quick`、`node-frontend`。`browser-console-quick` 覆盖 1280/1440/390 三视口，两家预览与下载断言都在这条真实 Go 服务旅程内。**不需要修改选测规则**，不新增分组。

### 6.3 独立 QA

- 在**同一候选**、产品正常安全配置（真实 Go 服务、实际 CSP、会话鉴权）下实跑项目固定入口与浏览器旅程，核对 `test-results/video-playback-*.json` 的 `currentTime` 前后值与 `csp_violations` 为空；不以播放器元素、`src` 非空、HTTP 200 或截图外观判定通过。
- 成品端点授权矩阵：固定入口的浏览器旅程覆盖无会话 401 与不存在任务 404（且不返回 `ftyp` 字节）；他租户成员 404、未就绪 409 `video_artifact_unavailable` 与下载附件语义由既有 `internal/relay/video_test.go` 的 `TestVideoTenantIsolation` 及相关匿名/下载断言覆盖。本次是前端 + 浏览器夹具改动，`make verify-change` 不会选中 `go-relay`；QA 需在同一候选上显式运行这些既有 Relay 用例（例如 `go test ./internal/relay -run 'TestVideoTenantIsolation'`）并记录回执，作为 AC-4 的补充证据。
- QA 同时核对代码/版本/回执一致、失败任务状态与纠正旅程未回归、下载字节与文件名未变。

## 7. 验收条件与 AC 映射（设计覆盖，不代签）

任务验收条件原文：

> - 从已完成任务的真实控制台点预览，MiniMax 与 Seedance 各一条受控样本可解码，播放器时间真实前进，浏览器无该媒体拦截。
> - 两条成品下载仍可打开，失败任务继续显示明确状态。回归实际检查播放进度，保存浏览器证据。
> - 独立 QA 在产品正常安全配置下实跑，不以播放器元素或地址存在作为通过。

| AC | 设计对应验证（研发落地、回归/QA 取证） |
|---|---|
| **AC-1 MiniMax 成品预览真实播放** | `expectVideoPlayback` 的 MiniMax 阶段：`readyState>=2`、尺寸/时长有效、点击播放器后 `currentTime` 前进 ≥0.5 秒、`paused=false`、`video.error` 为空、`securitypolicyviolation` 为空；JSON 采样 + 播放截图 |
| **AC-2 Seedance 成品预览真实播放** | 同一函数在 Seedance 阶段执行，口径相同；详情仍显示 Seedance 厂商与实际远端模型 |
| **AC-3 下载保持可用** | 两条任务分别触发下载事件；文件名 `${alias}-${id 前 8 位}.mp4`；字节非空且 SHA-256 等于 `/test/video-artifact` 样本哈希（可打开）；预览前后预览实现不影响下载 |
| **AC-4 授权与安全策略保持** | 文档响应 CSP 头快照与基线逐项对照且无通配符/外部媒体源/`unsafe-*`；每个预览阶段 `securitypolicyviolation` 为空；预览地址只出现同源成品端点；旅程覆盖无会话 401 与不存在任务 404 且不返回字节；无凭据/签名链接；他租户 404 与未就绪 409 由既有 Relay 用例在 QA 阶段显式执行 |
| **AC-5 失败与非就绪状态保持** | 既有失败/纠正旅程阶段不变；组件用例断言未就绪不显示预览/下载；媒体错误显示明确提示、不伪造成功 |
| **AC-6 固定回归、证据与独立 QA** | `make verify-change` 实际执行上述组并通过；每个变更行为在 `implementation.md` 有 AC→测试映射；两家断言均检查实际解码与时间前进；样本为可解码 MP4 并标注测试上游；QA 在同一候选实跑并核对回执 |

## 8. 设计引入的验证风险与失败处理

1. **浏览器编解码**：受控样本必须能在项目固定的 Playwright Chromium 中解码。选择 AV1-in-MP4 的依据是媒体管线含 dav1d 解码器且无 H.264 媒体解码器；最终以旅程的 `readyState`/尺寸/时长断言为准。若断言失败，应更换为另一可解码的 Chromium 原生编码（如 VP9-in-MP4）或修正样本参数，**不得**删除解码断言、改为只查元素/地址或跳过阶段。
2. **原生控件点击**：无头 Chromium 中点击播放器画面是真实用户手势；若点击后未开始播放，测试失败。若点击画面在无头环境不稳定，可改为聚焦播放器后按空格键（仍是用户手势），但不得改为脚本 `play()` 掩盖控件路径问题。
3. **CSP 回归**：如果后续有人加入不允许的 `media-src` 或移除指令，旅程的 CSP 头断言或播放断言会失败；这能锁定“不放宽生产策略”的约束。
4. **会话过期/产物失效**：媒体元素只能得到笼统错误。UI 给出可操作提示；服务端与既有 Relay 测试继续保证 401/404/409 语义。下一次管理请求仍按既有会话失效链处理。
5. **无 Range/seek**：保持非目标；Chrome 的 Range 请求会得到整段 200 响应，从头播放可解码；不新增断点续传或播放器增强。
6. **资源生命周期**：移除 `blob:` 后不再需要 revoke；卸载清理中止媒体请求，避免详情关闭后继续下载。

## 9. 交付给研发的改动清单

1. `web/src/features/videos.tsx`：同源预览地址、`VideoArtifactPreview` 状态/清理/错误提示；下载保持不变。
2. `web/tests/videos.test.tsx`：补 `api.url` 桩与三条预览/未就绪用例。
3. `tests/browser/console.go`：可解码 MP4 受控样本、`/test/video-artifact` 只读夹具路由、显式测试上游注释。
4. `tests/browser/console.mjs`：CSP 头与 `securitypolicyviolation` 断言、两家真实播放采样、样本哈希下载断言、证据 JSON 与截图；删除 blob 预览断言。
5. `docs/engineering/console-architecture.md`：补一句控制台媒体元素约定（只使用同源授权路径，依赖 `default-src 'self'`，不使用 `blob:`/外部媒体源）。
6. `architecture.json`：**无需修改**。`videos.tsx` 仍在 `console-features`，只依赖 `console-shared` 的 `ApiClient.url`；无模块、依赖方向或接口边界变化，`make architecture-check` 预期仍通过。
7. 运行 `make verify-change` 并保留回执/日志；在 `implementation.md` 写 AC→测试与执行证据映射。不得改动 `internal/relay/server.go` 的 CSP、`video_api.go` 的授权/下载语义，也不得改动厂商生成/状态路径。

## 附录 A：受控样本 base64（标准编码，忽略换行）

生成一次后提交；测试只读取常量，不重新编码或下载替换。

```text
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
AZ8AAAB/ng==
```
