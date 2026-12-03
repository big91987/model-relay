# 【产品功能】控制台语音合成支持边生成边播放与随时停止

此前在控制台 `#/speech` 页提交朗读后，必须等整段音频生成完才能试听，也不能中途停止。现在选择有权限的音色提交后，第一段可播放音频到达即开始播放，可随时停止并立刻发起下一次朗读；费用在回执前显示「未知」，停止只尽力取消上游，不承诺免收费。

Closes #178

## 改了什么

- **两段式流式入口**：`POST /admin/api/speech/syntheses` 新增 `stream=true`，沿用既有租户、Key、`kind=speech` 模型、系统音色、字符定价与幂等受理，返回 `request_id`、一次性 `stream_url` 与 `expires_at`；`GET .../syntheses/{id}/stream` 同源 chunked `audio/mpeg` 渐进转发，首段音频就绪后才写响应头，因此此前失败仍以 JSON 返回，不会被当成音频播放。
- **MiniMax 流式适配**：请求使用 `stream=true`、`output_format=hex`、`stream_options.exclude_aggregated_audio=true`，逐事件解析 `data.status`（1 生成中 / 2 终止）、`base_resp` 与终止 `extra_info.usage_characters`；终止聚合音频在已发送分段后忽略，避免重复字节/重复播放；30s 事件空闲、5m 总超时、4 MiB 单事件与 20 MiB 累积上限；单次上游调用，不自动重试。
- **停止与唯一终态**：新增幂等 `POST .../syntheses/{id}/stop`；页面先本地暂停并移除媒体源，再请求停止；客户端断开走同一结算路径。成功/失败/停止结算统一以 `WHERE state='started'` 守卫，停止与完成竞争只有一个终态、至多一条计费。已派发会话的墓碑保留到结算提交之后；结算写失败可在清理任务中重试并保留待确认费用；未取流输入 15 秒后按单调时钟实际经过时间清理为 `canceled/stream_not_opened`；停止若发生在最后一次状态复核后、上游调用登记前，取流返回 409 且不产生外呼。
- **费用不伪装**：生成中和无回执停止显示「未知（待回执/待确认）」而非 0；已知终止回执后停止按实际字符与快照费率结算一次；补录门槛扩到 `success|stopped|upstream_failed`，日志/导出/账本继续使用字符口径，token 不适用。
- **前端状态机**：`idle/preparing/connecting/generating/blocked/stopping/completed/stopped/failed`；自动播放被拒时给出中文提示与显式「开始播放」，复用已缓冲媒体、不新建请求；截断/格式错误/超时给出可区分原因与重试入口；切换租户/Key/模型或离开页面时断流、清理监听器/计时器并丢弃迟到响应；生成中禁用重复提交、停止点击幂等。
- **不改 schema、不破坏同步入口**：`architecture.json` 与数据库 schema 均未变（仍为 9）；同步 `stream=false` 的授权、音频 BLOB、24 小时保留与试听/下载语义保留。

## 如何验证

### 复现步骤

1. 构建并启动真实服务：`make build`，`bin/model-relay init --data-dir <数据目录> --key-file <密钥文件>`，`bin/model-relay serve --data-dir <数据目录> --key-file <密钥文件> --listen 127.0.0.1:5544`，打开 `http://127.0.0.1:5544/admin/#/speech`（Host 用 `127.0.0.1`，不要用 `localhost`）。
2. 选择当前租户可用的 Key、已授权 `kind=speech` 模型与系统音色，填写文本后点「生成并朗读」：页面应在生成完成前出现播放器并实际播放，状态为「正在生成并播放…」，字符/费用显示「未知」，可点「停止朗读」。
3. 点停止后声音与读流终止，页面显示「已停止」及未知费用；立即再次提交应生成新的 Request ID 并成功完成。
4. 在浏览器阻止自动播放、受控上游截断/格式错误时，分别确认提示、「开始播放」与失败原因/重试入口。
5. 受控真实服务旅程：`go run ./tests/browser -quick -console-width=1280`（宿主环境；需要 `make build`）。

### 实际执行结果

| 检查 | 命令/入口 | 结果 |
|---|---|---|
| 固定增量回归（tests 执行 20） | `make verify-change`（回执 `test-results/verification/20261203T153743Z-676735208`） | `exit_code=0`、`gate_exit=0`、`failed_commands=0`；`full-quick` 378.9s、`go-tests-browser` 21.1s、`go-tests-realprovider` exit 0、`go-relay` 全包 `-race` 853.5s exit 0；回执摘要见 [fixed-regression-exec20.txt](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/fixed-regression-exec20.txt) |
| 首次播放早于上游终止 | 项目浏览器测试（真实 Go 服务 + 受控上游，390/1280/1440） | 三视口 `first_play_before_terminal=true`；独立 QA 实测播放早于终止 204/249/237ms，播放时 `currentTime` 0.090/0.115/0.096s，首段 138240 字节；见 [qa-exec22-browser-timelines.md](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/qa-exec22-browser-timelines.md) |
| Relay Speech 用例 | `go test -count=1 -run Speech -v ./internal/relay`（QA 执行 22） | 39 个顶层用例 PASS（另有 34 个子用例，共 73 条 PASS；15.1s）；[日志](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/qa-exec22-speech-suite.log) |
| 流式并发用例 | `go test -race -count=1 -run TestSpeechStream -v ./internal/relay`（QA 执行 22） | 19 个顶层用例 PASS（另有 8 个子用例，共 27 条 PASS；65.6s）；固定回归执行 20 的 `go-relay` 全包 `-race` 亦 exit 0；[日志](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/qa-exec22-stream-race.log) |
| 停止、续接、截断、自动播放、双击 | 浏览器真实服务旅程（三视口） | 停止→立即再生成成功、双击只触发 1 次上游、截断失败可恢复、自动播放拒绝后显式播放不新增上游请求；见 [QA 报告](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/report-exec22.md) |
| React 组件 | `npx vitest run --config web/vite.config.ts web/tests/speech.test.tsx`（QA 执行 22） | 11/11 顶层用例 PASS；[日志](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/qa-exec22-web-speech.log) |
| 停止/完成并发与账务（独立探针） | `go test -race -overlay ... -run TestQAExec22 ./internal/relay`（QA 执行 22） | 5 项探针 PASS（30.7s）：已知回执停止恰 1 条按费率计费、未知回执保持 pending、结算写失败保留已派发事实并可补录、登记前停止 3 轮均 409 且上游 0 次、TTL 墙钟回拨 15.5s 后仍清理；[日志](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/qa-exec22-overlay.log) |
| 流式空闲超时 | `go test -overlay ... -run TestQASpeechStreamIdleTimeoutStaysUnknown ./internal/relay` | 30.3s 后 504 JSON、`timeout/provider_timeout`、`pending=1`、无音频、上游命中 1；[日志](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/qa-exec22-stream-timeout.log) |
| 架构审查（code_review 执行 21） | 项目架构审查 | exit 0、`no_findings`、`baseline_findings=0`、`regressions=0`、`unresolved=0`、`advisories=0`，候选 `ff351ea` 与工作树逐文件一致 |
| 独立 QA（执行 22） | 按 AC-1～AC-10 核对同一候选 | **Passed**，无新增缺陷；上一轮 QA-178-16-01 已关闭；报告见 [qa/report-exec22.md](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/report-exec22.md) |

> 计数口径：上表按 QA 执行 22 的原始日志复核——Speech 为 39 个顶层用例 + 34 个子用例（73 条 PASS），流式为 19 个顶层用例 + 8 个子用例（27 条 PASS），React 为 11 个顶层用例；固定回归执行 20 是全包执行，回执只记录包级 `ok` 与耗时，不拆分用例数。QA 报告摘要中的流式“20 项”按顶层函数复核为 19 项，以原始日志为准。QA overlay 的 5 项与超时 1 项是独立验收探针，不重复计入产品测试数量。

### 真实供应商验证（与受控结果分开）

- 固定回归执行 20 中两个私有真实组均实际运行：`REAL_SPEECH status=ran exit=0`、`REAL_SPEECH_STREAM status=ran exit=0`。
- 流式真实结果（脱敏）：模型 `speech-2.8-hd`、音色 `male-qn-qingse`、回执 36 字符、耗时 3895ms、接收 65709 字节、首字节早于处理器返回、终端 `success`、音频 `ready`、平台费用 36 微美元/成本 18 微美元；见 [real-speech-stream-exec20.md](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/real-speech-stream-exec20.md)。
- 同步真实结果（同一回执）：32 字符、70260 字节、`success`、日志/`charge_entries` 一致；见 [real-speech-exec20.md](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/real-speech-exec20.md)。
- 上述金额是平台按测试费率计算的结果，不是供应商实收账单；真实报告不含凭据、原文、音频或本机路径。受控上游（`provider=controlled_http_not_supplier`）只证明产品协议、时序与失败处理，不证明真实供应商能力。

### 界面改动前后

版本与条件：改动前为 main `23fb641`（第 18 项已合入）；改动后与独立 QA 为同一候选（HEAD `23fb641` + 本 PR 工作树，`working_tree_sha256=369c2140…`，277 文件）。视口为 390/1280/1440 CSS px，浏览器 Chromium（Chrome for Testing 147）。主题均为「跟随系统」（浅色）。测试数据为受控测试上游、对应租户 `Team 1280`/`Team 390`、模型 `voice-1280`/`voice-390`、系统音色 `male-qn-qingse`、文本「你好，这是一段受控语音合成文本。」（16 字符），首段 138240 字节。

| 场景 | 改动前 | 改动后（研发） | 独立 QA（执行 22） |
|---|---|---|---|
| 提交前表单（1280） | ![改动前表单](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/development/evidence/speech-before-main-form-1280.png?raw=true) | ![改动后表单](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/development/evidence/speech-after-stream-form-1280.png?raw=true) | ![QA 1280 生成中](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/qa-exec22-speech-stream-1280.png?raw=true) |
| 生成中/首播（1280） | 基线无此状态：提交后等待整段同步结果，期间无播放器与停止操作 | ![改动后生成中](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/development/evidence/speech-after-generating-1280.png?raw=true) | ![QA 1280 生成中](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/qa-exec22-speech-stream-1280.png?raw=true) |
| 完成态（1280） | ![改动前完成态](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/development/evidence/speech-before-main-result-1280.png?raw=true) | ![改动后完成态](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/development/evidence/speech-after-completed-1280.png?raw=true) | ![QA 1280 完成态](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/qa-exec22-speech-result-1280.png?raw=true) |
| 完成态（390 窄屏） | 本 Run 未提供 390 的改动前截图；基线同一同步表单在窄屏可用（前后对照以 1280 为准） | ![改动后 390](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/development/evidence/speech-after-completed-390.png?raw=true) | ![QA 390 生成中](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/qa-exec22-speech-stream-390.png?raw=true) |
| 完成态（1440） | 本 Run 未提供 1440 的改动前截图；前后对照以 1280 为准 | ![改动后 1440](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/development/evidence/speech-after-completed-1440.png?raw=true) | 1440 旅程 `result=passed`、`first_play_before_terminal=true`；未单独留存 1440 截图，时间线见 [browser-timelines](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/qa-exec22-browser-timelines.md) |

可见变化：按钮由「生成语音」改为「生成并朗读」；结果卡由「本次生成」改为「本次朗读」；新增生成中的 Request ID、音色、「未知（待上游回执）」用量/费用、停止按钮与「停止会尽力取消上游，但不保证供应商停止计费」提示；完成态显示字符/费用、保留截止、从头试听/下载 MP3/调用日志核对。

## 说明与限制

- **停止的语义**：本地播放与读流立即终止，服务端尽力取消上游并关闭响应体；不保证供应商立即停止生成或停止计费，页面与日志按实际回执显示已知/未知费用，不使用 0 冒充未知。
- **首播证据是播放代理**：无头 Chromium 没有音频输出设备，证据是媒体元素实际进入 `playing`、`currentTime` 非零、可解码缓冲非空，且受控上游终止被暂扣到播放确认之后才释放；不以“收到首字节”或“下载完成”替代。仅 Chromium 主路径，Safari/Firefox 的媒体与自动播放差异不在本次证据范围。
- **已知回执停止的页面表现**：该并发窗口未单独做浏览器驱动；后端投影（`stopped`、实际字符/费用、无音频）由独立探针断言，页面与完成态共用字符/费用渲染分支，组件用例覆盖未知停止与完成态。
- **未单独构造的边界**：4 MiB 单事件 / 20 MiB 累积超限路径未构造超大上游（代码有界）；真实供应商中途停止的退款/减免不属于产品承诺，也未作为验证项。
- **QA 会话限制**：`go test ./tests/verify` 在 QA 沙箱因禁止 `git init` 复制模板失败（非产品失败）；宿主固定回归执行 20 的 `full-quick` 已覆盖并通过。
- **受控与真实分开**：受控夹具固定标注 `provider=controlled_http_not_supplier`；真实结论只引用执行 20 的脱敏报告，未新增付费外呼。`real-seedance-private` 的 `not_run` 与本次需求无关。

## 关联与剩余范围

- 本 PR 完成批次 #81 第 20 项，接续原需求 #101；依赖已合入的第 18 项（Issue #174 / PR #175）。后续批次项不在本次交付范围。
- 研发实现与返工记录：[implementation.md](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/development/implementation.md)；需求与设计：[requirements.md](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/requirements.md)、[design.md](https://github.com/big91987/model-relay/blob/workflow/520bd7d8afccb2c83dce6a50cf97afea/docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/design.md)。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
