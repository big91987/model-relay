# Issue #187 独立验收报告：恢复 MiniMax 与 Seedance 成品视频的浏览器预览

- Run：`5f42fc81a8468160ca3e6bbb001a143f`；节点 qa；执行 8；日期 2026-12-05
- 验收模式：定向验收（本轮为该候选首次独立验收，范围为本 Issue 的 AC-1～AC-6；不改业务实现）
- 结论：**通过（Go）**。两家受控成品在真实 Go 服务与生产 CSP 下均真实解码、播放时间前进、无媒体安全策略拦截；下载、失败/纠正、授权与相邻旅程未回归。无 P0/P1/P2 缺陷；一条 P3 测试资产建议不阻塞。

## 1. 冻结的被验版本与环境

| 项目 | 值 |
|---|---|
| 仓库 / 分支 | `model-relay` / `workflow/5f42fc81a8468160ca3e6bbb001a143f` |
| 基线 Commit | `0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853`（prepare 回执 head，main） |
| 工作区改动 | `web/src/features/videos.tsx`、`web/tests/videos.test.tsx`、`tests/browser/console.go`、`tests/browser/console.mjs`、`docs/engineering/console-architecture.md`；另有本 Run 文档（未跟踪）。无服务端生产代码、CSP、授权、schema 或厂商协议改动 |
| working_tree_sha256 | `5069fb94e3e383f945d2b86aace725f609bfe01035d4296cc567ee929171bafd`（固定回归前后一致；code_review `source_unchanged=true`） |
| 工具链 | go1.27.4 darwin/arm64；node v26.13.0（回归回执）；Chromium 147.0.7727.15（Playwright 1.59.1） |
| 受控样本 | AV1-in-MP4，160×120，10 fps，4.000 s，无音轨，6607 字节，SHA-256 `2ad9c8ad86299e39c035bc2b5fbca268d4c286e5b2c4a93bad6695b2170d3ecb`；显式标注为隔离测试上游，非真实供应商集成 |
| 版本一致性 | 5 个改动文件 mtime（14:51:58）早于宿主固定回归开始（14:58）与本轮独立实跑（15:07–15:12）；期间候选内容未变，QA 临时探针用后已删除 |

## 2. 送审回执核对

### 2.1 自动化回归（tests 节点，执行 6）

- 回执：`test-results/verification/20261205T065829Z-1705385051/`（`state.json`、`verify.log`、`browser/video-playback-*.json`）；脱敏副本见 `qa/evidence/host-verification-state.json`、`qa/evidence/host-verify-change.log`、`qa/evidence/host-video-playback-*.json`
- 命令：`make verify-change`（增量选组），base=`0b1e810`，`test_scope=incremental`，`fixed_test_input=c847ad0a…`
- 选组与结果：`core`（format-check/vet/build）、`go-tests-browser`（`go test -race ./tests/browser`）、`node-frontend`（`node --test tests/browser/*.test.mjs`）、`node-react-components`（`make console-test`，195 用例）、`browser-console-quick`（`go run ./tests/browser -quick`，390/1280/1440），五组均 `exit=0`
- 门禁：`GATE_END exit=0 failed_commands=0`、日志未截断（receipt `log.truncated=false`），`source_unchanged=true`、`candidate_unchanged=true`
- 关键新证据：固定入口内实际写出 `browser/video-playback-{390,1280,1440}.json`，两家各 `readyState=4`、160×120、duration=4、`currentTime` 前进 1.602–1.604 s、`securitypolicyviolation=[]`
- 说明：`REAL_SEEDANCE` 等真实供应商私有组 `not_run/private_config_absent`，不计通过；本单 AC 以受控样本为准，未主张真实供应商联调

### 2.2 架构审查（code_review 节点，执行 7）

- `exit_code=0`，`review_mode=incremental`，base=`0b1e810`
- `architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`unresolved=0`、`advisories=0`
- `tool_exit_codes.archcheck=0`，`source_unchanged=true`，`model_called=true`（1/1 批次完成）
- 无基线发现需处置；未发现与本次前端预览/测试夹具改动相关的架构差异

## 3. 独立验收执行（QA 本会话）

| 执行 | 命令/入口 | 结果 |
|---|---|---|
| 真实控制台播放旅程 1440 | 项目浏览器工具 scope `1440` | `exit_code=0`；`console-real-go-ui result=passed`，播放采样通过 |
| 真实控制台播放旅程 390 | 项目浏览器工具 scope `390` | `exit_code=0`；含 390 侧栏路径，播放采样通过 |
| 真实控制台播放旅程 1280 | 项目浏览器工具 scope `1280` | `exit_code=0`；播放采样通过 |
| 授权与下载既有用例 | `go test ./internal/relay -run 'TestVideoTenantIsolation|TestVideoTextJourneyIdempotencyArtifactAndFees|TestVideoStorageOwnershipContract' -count=1 -v` | 3 个用例全部 PASS |
| 未就绪 409 + 下载附件补验 | 临时 Go 探针（复用既有受控视频夹具，跑后删除；源码存 `.go.txt`） | PASS：pending 产物 inline/download 均 409 `video_artifact_unavailable` 且无字节；恢复后 inline 原文、download `attachment; filename="video-model-…"` |
| 样本可解码性 | 从 Go 常量解码后 `ffprobe` | `codec_name=av1`、160×120、duration=4.000000、40 帧；SHA-256 与常量一致 |
| 视觉证据核对 | 原生查看研发 before/after PNG | 同场景（1440/light/MiniMax 已完成任务）：before 为被策略拦截的 0:00 黑屏播放器；after 为实际解码的受控测试画面且进度前进 |

QA 独立三视口采样（`qa/evidence/qa-video-playback-*.json`）：

| 宽度 | MiniMax `currentTime` 前进 | Seedance 前进 | 加载 | CSP 违规 | 授权负例 |
|---|---|---|---|---|---|
| 390 | 1.605 s | 1.603 s | rs=4，160×120，4 s，error=null | `[]` | 匿名 401（128 B）、未知 404（144 B），无 `ftyp` |
| 1280 | 1.603 s | 1.606 s | 同上 | `[]` | 同上 |
| 1440 | 1.605 s | 1.605 s | 同上 | `[]` | 同上 |

播放均由真实指针手势在播放器画面内触发（测试失败不回退脚本 `play()`），证据含播放器元素截图。

## 4. AC 验收矩阵

| AC | 场景 | 证据类型 | 结果 | 证据位置 |
|---|---|---|---|---|
| AC-1 MiniMax 真实播放 | 真实 Go 服务 + 受控上游完成任务，点「预览」并播放 ≥1.5 s | Host-Exec + QA-Exec（三视口）+ 截图 | **Pass**：两家均 `readyState=4`、160×120、duration=4、时间前进约 1.60 s、`paused=false`、无媒体错误；`securitypolicyviolation=[]` | `qa/evidence/qa-video-playback-*.json`、`qa-video-preview-minimax-1440.png`/`-390.png`；宿主回执脱敏副本 `qa/evidence/host-video-playback-*.json` |
| AC-2 Seedance 真实播放 | 同上，Seedance 模型与方舟受控上游 | 同上 | **Pass**：同口径成立；详情仍显示 `Seedance（方舟）` 与实际远端模型、provider token 用量（旅程断言） | `qa/evidence/qa-video-playback-*.json`、`qa-video-preview-seedance-1440.png` |
| AC-3 下载保持可用 | 两条完成任务点「下载视频」 | Host-Exec + QA-Exec | **Pass**：文件名 `${alias}-${id 前 8 位}.mp4`；下载字节 SHA-256 = 样本 `2ad9c8ad…d3ecb`；样本经 ffprobe 确认可解码；预览改动未触碰下载（仍 Blob+anchor） | 回执 `browser/video-playback-*.json` 的 `sample`；`qa/evidence/ffprobe-controlled-sample.json`、`qa-artifact-409-and-download.log` |
| AC-4 授权与 CSP 保持 | 无会话/他租户/未知任务/未就绪请求成品端点；核对 CSP 与安全事件 | Host-Exec + QA-Exec + 代码只读 | **Pass**：CSP 与基线 `internal/relay/server.go:186` 逐字一致（无 `media-src`/通配符/`unsafe-*`/`data:`/`blob:`）；预览 `src` pathname 精确等于 `/admin/api/video-tasks/{id}/artifact`（同源，页面无厂商地址/凭据）；匿名 401、未知 404 均无产物字节；他租户 404 无字节；未就绪 409 `video_artifact_unavailable` 无字节 | `qa/evidence/relay-authorization.log`、`qa-artifact-409-and-download.log`、`qa_artifact_probe_test.go.txt`、回执 `browser/video-playback-*.json` |
| AC-5 失败与非就绪保持 | 受控失败任务 + 纠正重提；pending/unavailable 详情 | UI-E2E + 组件测试 | **Pass**：失败详情显示「供应商判定内容敏感」与纠正方向，「按此任务重新填写」可回填并产生新操作；未就绪不渲染预览/下载；媒体错误时隐藏播放器并提示「预览不可用」，不伪造成功 | 回执 `browser-console-quick` 日志；`node-react-components` 195 用例通过 |
| AC-6 固定回归、证据与独立 QA | 同一候选 `make verify-change` + 独立 QA 实跑 | Host-Exec + QA-Exec | **Pass**：固定入口退出 0、无跳过/截断/弱化；两家断言均检查解码与时间前进；样本为可解码 MP4 且标注受控上游；implementation.md 有 AC→测试映射；QA 在同一候选三视口独立实测 | 本文 §2、§3；`test-results/verification/20261205T065829Z-1705385051/` |

补充：预览组件卸载时 `pause()` + 移除 `src` + `load()`，无对象 URL 泄漏；下载仍为独立的 Blob 路径；语音 `<audio>` 同源播放与其余十一页旅程在同一次回归与 QA 实跑中通过。

## 5. 缺陷与建议

无 P0/P1/P2 缺陷。

| ID | 等级 | 事项 | 状态 | 建议 |
|---|---|---|---|---|
| QA-187-1 | P3（测试资产） | design.md / implementation.md 称「未就绪 409 由既有 `internal/relay/video_test.go` 覆盖」，实际既有用例只覆盖他租户 404、匿名 401 与下载附件，未直接断言 409；本轮已由 QA 临时探针实测通过 | 已知，非阻塞 | 研发后续把未就绪 409 `video_artifact_unavailable`（inline 与 download、无产物字节）沉淀为 relay 持久用例，避免文档结论与测试资产不一致 |

## 6. 未执行与环境限制

- 真实供应商（MiniMax / Seedance 私有配置）组：`REAL_SEEDANCE`、`REAL_SPEECH*` 均 `not_run/private_config_absent`，不计通过；本单验收以显式标注的受控上游为准，未主张真实供应商集成。
- 本轮未重跑整套 `make verify-change`；按平台分工复用 tests 节点执行 6 的同版本回执，QA 只独立实跑受影响的真实控制台旅程与授权定向用例。
- QA 的 409 探针为临时文件，运行后已从 `internal/relay/` 删除，不进入候选；可复跑源码见 `qa/evidence/qa_artifact_probe_test.go.txt`（复跑时恢复为 `internal/relay/zz_qa_artifact_probe_test.go` 后执行同名测试，结束删除）。

## 7. 环境恢复

- 浏览器旅程由项目工具启动隔离的 in-process 生产处理器与临时 SQLite，运行结束自行释放；未触碰任何已配置上游或共享数据。
- 临时 QA 目录 `test-results/qa-video-187/` 仅为本轮运行产物（Git 忽略）；候选源码与研发证据未被覆盖或移动（研发 evidence 文件哈希/时间保持 14:51–14:57 原状）。
- 未修改数据库记录、未改 CSP、未新增权限或外部依赖。

## 8. 质量趋势

- 本 Issue 首轮验收：原缺陷（`blob:` 预览被 CSP 拦截）已由真实播放证据关闭；原先「元素/地址存在即通过」的弱断言被解码 + 时间前进 + CSP 事件断言替代，属自动化沉淀。
- 相邻能力（下载、失败/纠正、租户隔离、语音同源播放、其余页面）在同候选回归与 QA 实跑中未见回归。
- 剩余风险：真实供应商链路未在本轮验证（按任务边界）；未就绪 409 的持久测试尚缺（P3 建议）。

## 9. 结论

当前候选在受控上游与生产安全配置下满足 AC-1～AC-6，无阻塞缺陷：**Go**，交人工确认。P3 测试资产建议不阻塞发布。
