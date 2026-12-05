# 【产品修复】恢复 MiniMax 与 Seedance 成品视频的浏览器预览

用户在正式控制台的视频任务页点「预览」时，MiniMax 与 Seedance 已完成的成品都因生产页面安全策略不认识 `blob:` 播放地址而无法播放，但同一任务的下载一直正常。本次把两家共用的预览链路改为同源授权成品地址，现在两类成品都能在真实 Go 服务与现行 CSP 下解码播放、播放时间真实前进；生产安全策略、租户授权以及两家的生成、状态和下载行为均保持不变。

## 改了什么

- **共用预览链路**（`web/src/features/videos.tsx`）：新增同文件局部组件 `VideoArtifactPreview`。预览时把 `ApiClient.url(c.scoped('video-tasks/{id}/artifact'))` 生成的同源授权地址直接交给 `<video id="video-artifact-player">`，不再调用 `ApiClient.download` 取 Blob，也不再创建 `blob:` 地址；媒体 `error` 时隐藏播放器并提示「预览不可用…」；关闭详情或切换任务时 `pause()`、移除 `src` 并 `load()` 中止请求。MiniMax 与 Seedance 走同一组件、同一端点，无厂商分支。
- **下载与就绪门控不变**：下载仍为 `artifact?download=1` + Blob + `<a download>`，文件名仍是 `${alias}-${id 前 8 位}.mp4`；仅 `artifact_state=ready` 渲染预览/下载，`pending`/`unavailable` 继续显示原有状态且不提供可点击预览。
- **服务端未改**：CSP（`internal/relay/server.go:186`）、成品端点授权与下载语义、两家厂商的创建/轮询/状态映射、数据库记录均未改动，`architecture.json` 无需调整。
- **受控样本与回归**（`tests/browser/console.go`、`tests/browser/console.mjs`）：把原先不可解码的文本占位替换为真实可解码的 AV1-in-MP4 受控样本（160×120、4.000 s、10 fps、无音轨、6607 B、SHA-256 `2ad9c8ad…d3ecb`），并在源码中显式标注为隔离的测试上游、非真实供应商集成；新增只读哈希源 `GET /test/video-artifact`；旅程新增 CSP 头基线断言与 `securitypolicyviolation` 采集、真实播放采样（`readyState`、尺寸、时长、指针手势播放、`currentTime` 前进）、匿名 401/未知任务 404 且不返回 `ftyp`、下载字节哈希等于受控样本；删除原先只检查 `blob:` 地址与元素可见的弱断言。
- **组件测试**（`web/tests/videos.test.tsx`）：补 `api.url` 桩，新增同源授权预览地址且预览不取 Blob、媒体错误提示并隐藏、未就绪无预览/下载入口三条用例。
- **文档**（`docs/engineering/console-architecture.md`）：补充控制台媒体元素只使用同源授权路径、依赖 `default-src 'self'`、不使用 `blob:`/外部媒体源的约定。

## 如何验证

复现步骤（真实 Go 服务 + 隔离、显式标注的受控测试上游）：

1. `make build` 后启动控制台，以管理员登录。
2. 在视频任务页分别提交一条 MiniMax 文生视频任务与一条 Seedance 任务，推进到 `succeeded` 且产物 `ready`。
3. 打开已完成任务详情，点「预览」，在播放器画面内点击（真实指针手势，不使用脚本 `play()`）开始播放，观察约 1.6 秒。
4. 点「下载视频」，核对下载文件名与字节。

实际执行结果：

- **固定回归**：`make verify-change` 实际执行，回执 `test-results/verification/20261205T065829Z-1705385051`；`core`（format-check/vet/build）、`go-tests-browser`（`go test -race -count=1 ./tests/browser`）、`node-frontend`（`node --test tests/browser/*.test.mjs`，70 个顶层用例）、`node-react-components`（`make console-test`，28 个文件/195 个用例）、`browser-console-quick`（390/1280/1440 真实 Go 服务旅程）五组均 `exit=0`；`GATE_END exit=0 failed_commands=0`，日志未截断，`source_unchanged=true`。
- **固定入口内的播放证据**：三个视口下两家均 `readyState=4`、160×120、`duration=4`、`currentTime` 前进 1.602–1.604 s、`paused=false`、无媒体错误、`securitypolicyviolation=[]`；预览 `src` 的 pathname 精确等于 `/admin/api/video-tasks/{id}/artifact`。
- **独立 QA 实跑**：项目浏览器工具在 390/1280/1440 三视口均 `exit_code=0`；MiniMax 与 Seedance 的 `currentTime` 各前进 1.603–1.606 s，`paused=false`，无媒体错误、无 CSP 违规；`src` 只指向同源成品端点。
- **下载**：两条任务的文件名符合既有规则，下载字节 SHA-256 等于受控样本 `2ad9c8ad…d3ecb`；样本经 `ffprobe` 确认为可解码 AV1-MP4、4.000 s。
- **授权与安全策略**：CSP 与基线 `internal/relay/server.go:186` 逐字一致，无 `media-src`、通配符、`unsafe-*`、`data:` 或 `blob:`；匿名 401、未知任务 404（均无 `ftyp`）、他租户 404 无字节、未就绪 409 `video_artifact_unavailable` 无字节。
- **未回归**：失败/纠正旅程、未就绪无预览、语音等同源媒体播放、其余控制台页面与视频提交/防重/轮询/刷新均通过；架构审查 `no_findings`、`regressions=0`。

### 改动前后

同一场景、同一受控任务数据、1440×900 视口、light 主题；改动前为基线 `0b1e810`，改动后为本候选。截图为播放器元素本身（研发用于对比，QA 复核同场景）。

| 场景 | 改动前（基线 `0b1e810`） | 改动后（研发交付） | 独立 QA 核对（本候选） |
|---|---|---|---|
| MiniMax 已完成任务点「预览」并播放 | ![改动前：基线 MiniMax 预览为 0:00 黑屏，被 CSP 拦截](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/development/evidence/video-preview-before-minimax-1440.png?raw=true) | ![改动后：研发交付的 MiniMax 受控样本实际解码并播放](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/development/evidence/video-preview-after-minimax-1440.png?raw=true) | ![QA 核对：MiniMax 1440 宽实际解码画面](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/qa-video-preview-minimax-1440.png?raw=true) |
| Seedance 已完成任务点「预览」并播放 | 与 MiniMax 共用同一预览链路，基线同样被 `blob:` + CSP 拦截；基线未单独截取 Seedance | 同一组件、同一断言；研发未单独交付 Seedance PNG | ![QA 核对：Seedance 1440 宽实际解码画面](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/qa-video-preview-seedance-1440.png?raw=true) |
| MiniMax 窄屏 390 宽点「预览」并播放 | — | — | ![QA 核对：MiniMax 390 宽实际解码画面](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/qa-video-preview-minimax-390.png?raw=true) |

### 证据链接

- 独立验收报告：[qa/report.md](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/report.md)
- 固定回归（脱敏副本）：[host-verify-change.log](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/host-verify-change.log)、[host-verification-state.json](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/host-verification-state.json)
- 固定入口播放回执：[390](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/host-video-playback-390.json)、[1280](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/host-video-playback-1280.json)、[1440](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/host-video-playback-1440.json)
- QA 独立播放回执：[390](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/qa-video-playback-390.json)、[1280](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/qa-video-playback-1280.json)、[1440](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/qa-video-playback-1440.json)
- 授权与 409/下载核对：[relay-authorization.log](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/relay-authorization.log)、[qa-artifact-409-and-download.log](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/qa-artifact-409-and-download.log)、[ffprobe 受控样本](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/qa/evidence/ffprobe-controlled-sample.json)
- 研发实现与证据：[implementation.md](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/development/implementation.md)、[video-playback-1440.json](https://github.com/big91987/model-relay/blob/workflow/5f42fc81a8468160ca3e6bbb001a143f/docs/workflow/runs/5f42fc81a8468160ca3e6bbb001a143f/development/evidence/video-playback-1440.json)

## 说明与限制

- **受控上游，不是真实供应商集成**：本次播放证据来自隔离、显式标注的测试上游，证明产品播放行为；真实供应商私有组（MiniMax/Seedance）为 `not_run / private_config_absent`，不计通过，也不主张真实供应商联调。
- **受控样本固定**：AV1-in-MP4 样本以常量提交，测试运行时不重新编码或下载替换；选择 AV1 是因为项目固定的 Playwright Chromium 媒体管线可解码 AV1，而文本占位字节不能作为播放证据。
- **播放器范围**：预览端点不承诺 Range/seek，本期不新增断点续传或播放器增强；从头播放可解码、时间前进即满足本单验收。
- **P3 测试资产建议（非阻塞）**：设计与实现文档称未就绪 409 由既有 relay 用例覆盖，实际既有套件未直接断言 409；本轮由 QA 临时探针实测通过（`pending` 的 inline/download 均为 409 `video_artifact_unavailable` 且无字节），探针已删除。建议后续将该断言沉淀为持久 relay 用例，不影响本次交付与合并。
- **视觉证据范围**：上表截图为播放器元素截图，不是整页截图；版本、视口、主题与受控任务数据已在上方注明。
- 合并动作由平台按流程执行；本正文用于创建对应的草稿 PR。

## 关联

Closes #187

关联 #153（MiniMax 视频任务）与 #159（Seedance 第二厂商）：本单复用既有视频任务、成品端点、租户隔离与浏览器旅程，只修复两家共用的预览链路，不改变各自的生成、状态与下载行为。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
