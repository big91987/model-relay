# 实现说明：恢复 MiniMax 与 Seedance 成品视频的浏览器预览（Issue #187）

- Run：`5f42fc81a8468160ca3e6bbb001a143f`；节点 development；执行 5；日期 2026-12-05
- 基线：`0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853`；设计：[design.md](../design.md)
- 结论：预览改为同源授权成品地址（`/admin/api/video-tasks/{id}/artifact?tenant=…`）；生产 CSP 未改动；下载、生成、状态与授权路径未改动。两家受控成品均已在真实 Go 服务与 390/1280/1440 三视口真实解码并观察到播放时间前进，`securitypolicyviolation` 为空。

## 1. 改动

| 文件 | 改动 |
|---|---|
| `web/src/features/videos.tsx` | 新增同文件局部组件 `VideoArtifactPreview`：`src` 由 `ApiClient.url(c.scoped(...))` 生成同源成品地址；不再调用 `ApiClient.download` 取 Blob、不再创建 `blob:`；媒体 `error` 时隐藏播放器并提示「预览不可用…」；卸载时 `pause()`、移除 `src`、`load()` 中止请求；保留 `id=video-artifact-player`、`data-video-preview`、`data-video-download`、按钮文案与 `key={task id}`；下载仍走 Blob+anchor，文件名 `${alias}-${id 前 8 位}.mp4`；未就绪仍不渲染预览/下载。 |
| `web/tests/videos.test.tsx` | 桩补 `api.url`；新增三条用例：同源授权预览地址且预览不取 Blob、媒体错误提示并隐藏、未就绪（pending/unavailable）无预览/下载。 |
| `tests/browser/console.go` | `videoArtifactPayload` 从文本占位替换为真实可解码 AV1-in-MP4（4 s、160×120、10 fps、无音轨、faststart，6607 字节，SHA-256 `2ad9c8ad…d3ecb`），显式注释为隔离受控测试上游；两家产物路由返回同一字节；新增只读夹具路由 `GET /test/video-artifact` 供旅程取样本哈希。 |
| `tests/browser/console.mjs` | 新增 CSP 头基线断言与 `securitypolicyviolation` 采集；新增 `expectVideoPlayback`：同源响应 200、`src` 仅指向成品端点、`readyState≥2`/160×120/4 s、点击播放器后 `currentTime` 前进 ≥0.5 s、无媒体错误；MiniMax 与 Seedance 各执行一次并截图；下载哈希改为与 `/test/video-artifact` 样本比对；新增无会话 401 与不存在任务 404 且不返回 `ftyp` 的负例；每个宽度写 `test-results/video-playback-${width}.json`。 |
| `docs/engineering/console-architecture.md` | 补控制台媒体元素同源授权约定（只使用 `ApiClient.url` 同源路径，不放宽 `media-src`，不用 `blob:`/外部媒体源，卸载移除 `src`）。 |

未改动：`internal/relay/server.go` 的 CSP、`video_api.go` 的授权/下载语义、厂商创建/状态映射、数据库记录与 `architecture.json`（`make architecture-check` 为 conformant）。

## 2. AC → 持久测试/旅程 → 实际结果

| AC | 持久覆盖 | 实际结果 |
|---|---|---|
| **AC-1 MiniMax 真实播放** | `tests/browser/console.mjs` 的 `expectVideoPlayback`（MiniMax 阶段）；证据 `evidence/video-playback-*.json` 的 `samples[0]` | 三视口均通过：`readyState=4`、160×120、duration=4、点击后 `currentTime` 前进 1.602–1.603 s、`paused=false`、无媒体错误、CSP 违规为空。 |
| **AC-2 Seedance 真实播放** | 同一函数 Seedance 阶段；`samples[1]` | 三视口均通过：`readyState=4`、160×120、duration=4、时间前进 1.603–1.608 s；详情仍显示 `Seedance（方舟）` 与实际远端模型 `doubao-seedance-2-0-260128`。 |
| **AC-3 下载保持可用** | 旅程两处下载：文件名、非空字节、SHA-256 等于 `/test/video-artifact` 样本；组件测试保持既有下载路径 | 三视口通过；下载字节哈希等于样本 `2ad9c8ad8629…d3ecb`。 |
| **AC-4 CSP 与授权保持** | 旅程 `page.goto` 响应头逐项断言基线 CSP、无 `unsafe-*`/`media-src *`/`data:`/`blob:`；`addInitScript` 采集 `securitypolicyviolation` 并在每次预览后断言为空；`src` pathname 必须等于成品端点；无 Cookie 上下文 401、未知任务 404 且响应不含 `ftyp` | CSP 头与基线逐项一致；两次预览违规为空；匿名 401（128 字节）、未知任务 404（144 字节）均无产物字节。他租户 404 与未就绪 409 由既有 `internal/relay/video_test.go` 覆盖，需 QA 在宿主显式运行（见 §4）。 |
| **AC-5 失败与非就绪保持** | 既有失败/纠正旅程阶段未改动；组件用例「媒体加载失败给出明确提示…」「产物未就绪时不显示预览与下载入口」 | 三视口失败/纠正旅程通过；组件测试 17/17 通过。 |
| **AC-6 固定回归、证据与独立 QA** | 下方 §3 本地定向检查 + 平台浏览器工具三视口旅程；`make verify-change` 由自动化回归节点在宿主运行 | 本地定向检查通过；浏览器旅程三视口 exit 0。`make verify-change` 未在本沙箱执行（原因见 §4）。 |

### 关键邻近行为

- 预览地址变化不触碰下载：下载仍由 `ApiClient.download(...?download=1)` + Blob + `<a download>` 完成，文件名与字节保持不变。
- 未就绪（`pending`/`unavailable`）不渲染预览/下载；失败任务仍显示原因、纠正方向与回填入口。
- 切换任务（`key={value.id}`）或关闭详情会卸载播放器组件并移除 `src`；没有对象 URL 需要回收。
- 语音 `<audio>` 同源播放路径与既有测试未改动。

## 3. 实际执行的验证

| 检查 | 命令/入口 | 结果 |
|---|---|---|
| 组件测试（全量） | `./node_modules/.bin/vitest run --config web/vite.config.ts` | 28 文件 / 195 用例通过 |
| 浏览器辅助 Node 测试 | `node --test tests/browser/*.test.mjs` | 70 用例通过 |
| 格式 | `make format-check` | 通过 |
| 静态检查 | `make vet` | 通过 |
| 构建 | `make build` | 通过 |
| 架构边界 | `make architecture-check` | `status=conformant` |
| 错误码覆盖 | `go run ./tests/errorcodes` | 133 codes |
| 真实 Go 服务控制台旅程 | 平台浏览器工具 scope `390` / `1280` / `1440`，各自 `exit_code=0` | 三视口 `console-real-go-ui result=passed`，含新增播放采样与授权负例 |

浏览器证据（脱敏，工作区相对路径）：

- `evidence/video-playback-390.json`、`evidence/video-playback-1280.json`、`evidence/video-playback-1440.json`
- `test-results/videos-preview-{minimax,seedance}-{390,1280,1440}.png`（本地产物，未提交）

## 4. 待宿主执行与限制

- 本开发沙箱禁止 Chromium 启动与本地端口监听：直接运行 `go test ./tests/browser` 或 `make verify-change` 会在启动阶段失败（`bootstrap_check_in ... Permission denied` / `httptest` 监听失败），不是产品失败。固定入口 `make verify-change` 由自动化回归节点在宿主执行；同一候选的浏览器旅程已用平台浏览器工具在宿主侧三视口实跑通过。
- QA 需在同一候选显式补跑既有 Relay 授权用例（`go test ./internal/relay -run 'TestVideoTenantIsolation'` 等），覆盖他租户 404、未就绪 409 `video_artifact_unavailable` 与下载附件语义；本次 `make verify-change` 预期不会选中 `go-relay`。
- 受控样本为显式标注的测试上游，不证明真实 MiniMax/Seedance 供应商集成。

## 5. 视觉证据

同一场景（真实控制台 → Video 1440 视口 → MiniMax 已完成任务详情 → 点击「预览」）、同一主题（light）、同一受控任务数据：

| 版本 | 截图 |
|---|---|
| 基线 `0b1e810`（预览为 `blob:`，被生产 CSP 拦截） | `development/evidence/video-preview-before-minimax-1440.png` |
| 当前候选（同源授权成品地址真实播放） | `development/evidence/video-preview-after-minimax-1440.png` |

复现：基线检出后 `make build`，在基线 `tests/browser/console.mjs` 的预览点击后追加元素截图并运行平台浏览器工具 1440 视口；恢复候选后同样构建并运行同一旅程，取 `test-results/videos-preview-minimax-1440.png`。基线画面为 0:00 黑色播放器（媒体被策略拦截），候选画面为正在播放的受控测试图与前进的进度条。
