# Issue #178 研发实现记录（流式朗读与停止）

- Run：`520bd7d8afccb2c83dce6a50cf97afea`；节点 development；执行 5 初版、执行 7 返工、执行 10 与执行 13 架构返工、执行 17 QA 缺陷返工；日期 2026-12-03
- 执行 7 的固定回归失败归因与分类修复见 §8；§1–§7 保留执行 5 的原始记录
- 基线：main `23fb64177dd790ca5be7a3e7b2cd74172ebc28c9`（schema 9；第 18 项同步语音已合入）
- 设计：同目录 `design.md`（执行 4，Ready for Development）；需求：`requirements.md`（AC-1～AC-10）
- 范围：既有语音能力内补齐流式朗读；**无 schema 变更**，同步 `stream=false` 入口保留且语义不变

## 1. 改动摘要

| 层 | 文件 | 内容 |
|---|---|---|
| 传输 | `internal/relay/speech_api.go` | `POST /syntheses` 接受 `stream:true`；新增 `GET /syntheses/{id}/stream`（首段音频就绪后才写 `audio/mpeg` 头并逐段 Flush）、`POST /syntheses/{id}/stop`、`GET /syntheses/{id}` 终态回读。 |
| 用例 | `internal/relay/speech_lifecycle.go` | 流式受理后把规范化输入登记到内存并返回 `stream_url`/`expires_at`；`streamSpeechSynthesis` 单次上游调用、取消/断连/停止与失败分类；`stopSpeechSynthesis` 幂等停止。 |
| 适配器 | `internal/relay/speech_provider.go` | `SynthesizeStream`：`stream=true`、`output_format=hex`、`stream_options.exclude_aggregated_audio=true`；SSE 解析（status 1/2、base_resp、`usage_characters`、非法 hex/JSON、终止缺失、30s 事件空闲、5m 总超时）；终止聚合音频在已发送分段后忽略；`Billed` 标记是否建立 SSE 体。 |
| 存储 | `internal/relay/speech_store.go` | 流式受理写 `requests.stream=1` 与独立幂等命名空间；成功/失败/停止结算全部 `WHERE state='started'` 守卫（`errSettlementLost`）；新增 `settleSpeechStop`、`abandonSpeechStream`、`prepareSpeechStream`、`speechStreamRequest`、`loadSpeechSynthesis`；`fee_status` 复用 `ledger_export.go` 的 `feeStatus`；补录门槛扩到 `success|stopped|upstream_failed`。 |
| 运行时 | `internal/relay/speech_runtime.go`、`speech_worker.go`、`server.go`、`cmd/model-relay/main.go` | `speechStreamRuntime` 持有待取流输入（15s TTL、单次消费、绑定创建者、上限 256）与活动会话；5s 清理协程结算未取流为 `canceled/stream_not_opened` 并释放受理；serve 启动/停止与保留 worker 同点注册。 |
| 策略 | `internal/relay/speech_policy.go`、`speech_accounting.go` | 流式常量与 `errSpeechAudioTooLarge`；hex 分段解码；流式指纹命名空间；投影新增 `error_code`。 |
| 前端 | `web/src/features/speech.tsx` | `idle/preparing/connecting/generating/blocked/stopping/completed/stopped/failed` 状态机；原生 `<audio>` 渐进播放；自动播放被拒显示显式「开始播放」且复用同一 src；停止先 `pause`+移除 src 再调用停止端点；生成中每 2s 回读终态；未知用量/费用显示「未知」；切换作用域/卸载断流清理（epoch 丢弃迟到响应）。 |
| 共享 | `web/src/shared/error-codes.ts`、`format.ts`、`web/src/features/editors.tsx` | 新增错码文案；`stopped: 已停止`；补录条件改为 `pending>0 && usage==null`。 |
| 测试 | `internal/relay/speech_stream_test.go`、`web/tests/speech.test.tsx`、`tests/browser/console.go`、`console.mjs`、`tests/realprovider/realprovider_test.go`、`tests/change-rules.json`、`tests/README.md` | 见 §2/§3。 |
| 文档 | `docs/engineering/console-architecture.md` §7 | 流式端点、内存输入/会话、停止/结算、媒体传输与模块归属。 |

架构边界：全部 Go 改动仍在 `internal/relay`（`relay` 模块，allow 为空），前端仍在 `console-features`/`console-shared`；`architecture.json` 无需更新。`make architecture-check` 本地通过（`status=conformant`）。

## 2. AC → 持久测试与结果

| AC | 测试（持久用例） | 本地结果 |
|---|---|---|
| AC-1 正式入口与授权边界 | 既有 `TestSpeechVoicesCacheAndSynthesisJourney`、`TestSpeechInputValidationNeverCallsProvider`、`TestSpeechStreamTenantIsolationAndStopBeforeFetch`；浏览器旅程授权视图 | `go test ./internal/relay -run 'Speech'` 通过；浏览器三视口通过 |
| AC-2 边生成边播放与首播时序 | `TestSpeechStreamForwardsFirstAudioBeforeTerminal`（首块在终止前转发、字节等于分段拼接、终止聚合不重复、终端成功与 BLOB 一致）；浏览器 `console-real-go-ui` 在同一请求上记录上游首段、浏览器可解码缓冲、实际 `playing`/非零进度、测试释放与上游终止，断言终止被暂扣到播放确认之后且 `t_first_play < t_terminal` | Relay 通过；浏览器 390/1280/1440 通过（见 §4 四时点时间线） |
| AC-3 停止、资源清理与立即续接 | `TestSpeechStreamStopCancelsUpstreamAndAllowsNextGeneration`、`TestSpeechStreamClientDisconnectSettlesStopped`（上游取消观察、唯一终态、重复停止幂等、立即再生成成功、无部分音频）；浏览器停止→立即再生成 | 通过 |
| AC-4 自动播放限制与重复提交 | `web/tests/speech.test.tsx` 播放拒绝桩/显式播放不新建请求/双击一次 POST/双击停止一次；浏览器注入 `play()` 拒绝并点击「开始播放」，上游命中不增加；双击用同步两次 `click()` 断言一次上游合成 | 组件 11 项通过；浏览器通过 |
| AC-5 断流、格式错误与失败恢复 | `TestSpeechStreamFailureMatrix`（reject/http/incomplete/bad_hex/not_mp3/bad_status；首段前 JSON、首段后结束流、可区分码、无成功音频、费用不伪装、可重试）；浏览器 truncated→失败→恢复 | 通过 |
| AC-6 费用、用量与日志一致性 | `TestSpeechStreamStop…`（停止无回执 `pending=1`、无 0）、`TestSpeechUnknownUsageStaysPendingUntilReconciliation`；浏览器完成后字符/费用与账本/charge_entries 对比 | 通过 |
| AC-7 租户隔离、隐私与保留 | `TestSpeechStreamTenantIsolationAndStopBeforeFetch`（流/停止/回读跨租户 404）、`TestSpeechRetentionExpiryAndTenantIsolation`、`TestSpeechStreamTTLReleasesAdmissionWithoutFetch` | 通过 |
| AC-8 真实与受控证据分离 | 受控：上述 Relay/浏览器用例；真实：`TestRealProviderSpeechStreamPrivateReference`（独立 post 组 `real-speech-stream-private`，报告 `real-speech-stream.md`），本次本地为 Blocked（见 §5） | 受控通过；真实 Blocked（环境出口） |
| AC-9 相邻行为与数据安全不回归 | `TestSpeechStreamSyncEntryStillReturnsCompleteAudio`、既有同步 Speech 全部用例、视频/账本契约邻接用例；`go test ./tests/verify`；浏览器既有 12 页旅程 | 通过（固定 `make verify-change` 由自动化回归在宿主执行） |
| AC-10 固定增量、架构审查与独立 QA | 本文件 §2/§3 + `make architecture-check`；`make verify-change` 与独立 QA 由后续节点执行 | 架构 conformant；固定增量待回归节点 |

## 3. 执行过的本地命令

| 命令 | 结果 |
|---|---|
| `go test -count=1 -run 'Speech' ./internal/relay` | ok（11.9s） |
| `go test -count=1 -run 'TestSpeechStream' -race ./internal/relay` | ok（37.4s） |
| `go test -count=1 -run 'TestSpeech\|TestKindRateUnit\|TestModelKindRebuild\|TestLedger\|TestRequestLedger' ./internal/relay` | ok（11.7s） |
| `make console-test` | 166 个组件/契约用例通过；`errorcodes` 覆盖 129 个码 |
| `make format-check`、`make vet` | 通过 |
| `go test -count=1 ./tests/verify` | ok（40.9s） |
| `make architecture-check` | `status=conformant` |
| 项目浏览器测试（scope 390/1280/1440） | 三个视口 `result=passed provider=controlled_http_not_supplier`；每次生成输出 `speech-stream-timeline`（上游首段→可解码缓冲→实际播放→释放→终止，同一请求） |
| 真实流式私有引用（宿主网络） | Blocked：`invalid_destination`（本测试进程 DNS/出口不可用；同步私有用例同样失败，见 §5） |

> 固定入口 `make verify-change` 由自动化回归节点在宿主执行；本沙箱禁止本地监听，`httptest.NewServer` 类用例（既有与新增）无法在本会话内跑全部包级回归，浏览器旅程改用项目浏览器工具在宿主运行时通过。

## 4. 浏览器旅程的首播证据（受控，非真实供应商）

### 4.1 首个失败与根因诊断（保留）

- 首个失败：20:02–20:12 多轮 390 受控旅程 `exit 1`，最新一条为 `first playback must precede the upstream terminal event`；更早还有一次 `acceptance returns the one-shot stream url`（定位器/契约断言）——两者是不同故障，后者已单独修正。
- 最小同版诊断（同一请求、同一进程时钟）：
  1. 受控上游首段写出时间与浏览器 `response` 头到达时间可对齐（媒体 GET 约 30ms 发出，响应头约 33ms 到达）。
  2. 页面内探针显示媒体元素在约 2s 内 `readyState=0`、`buffered=0`，直到响应结束才跳到 `readyState=1/4` 并开始播放；即首播前没有任何可解码字节被媒体栈消费。
  3. 对同构 chunked MP3 响应的同源 `fetch` 读流探针在约 1ms 收到首块、约 2002ms 收到第二块，证明产品 HTTP 首批与 `Flush` 是及时的，问题不在服务端“攒到终止才发”。
  4. 当时的夹具是 2s 音频 + 固定 2s 延迟；短音频在 Chromium 的 chunked 媒体路径上会缓冲到响应结束才起播，固定延迟与浏览器缓冲启动之间是竞态。因此该失败是**夹具/浏览器缓冲观测**造成的时序不可判定，不是产品把首段压到终止之后；用“加大延迟”重跑只是掩盖竞态，不能作为证据。
- 修复原则：让终止由**播放确认**因果触发，而不是由时间猜；同时保证首段本身足够大且可解码，使媒体栈能真正起播。首播断言未放宽：仍要求实际 `playing`（并追加非零 `currentTime` 采样）早于上游终止。

### 4.2 受控夹具的暂扣释放协议

- `tests/browser/console.go` 的 `stream:true` 夹具立即写出首段（真实可解码静音 MP3，按完整 MPEG 帧重复到约 43s；首段为前 80%，约 34s / 138240 字节），记录 `speech_stream_first_chunk_ms` 与 `speech_stream_first_chunk_bytes`。
- 之后按模式处理：`normal`（0）**暂扣**剩余帧与终止事件；`stop`（1）一直持有直到客户端取消并记录取消；`truncated`（2）直接结束；`bad_hex`（3）发送非法 hex 事件。暂扣上限 20s（超过即结束，测试会失败，不会提前放行）。
- 旅程在同一请求上采集四个页面/夹具时点：上游首段写出、浏览器可解码缓冲（`readyState>=2` 或 `buffered.end(0)>0`）、实际播放（`playing` 事件 + 150ms 后 `currentTime>0`）、上游终止；在确认播放且进度非零后调用 `POST /test/speech-stream-release`，夹具才发送剩余帧与终止并记录终止时间。`/test/facts` 暴露全部时点与首段字节数；成功旅程还输出 `speech-stream-timeline` 一行。
- 断言：`first_chunk_ms <= first_buffered_ms <= first_play_ms`，播放前 `terminal_ms == 0` 且 `release_ms == 0`，`release_ms` 在播放与非零进度之后，`terminal_ms` 在释放之后，最终 `first_play_ms < terminal_ms`。停止路径不释放、由停止取消上游；重启/双击/恢复/自动播放的生成也各自消费一次显式释放，避免遗留令牌。

### 4.3 最终时间线（同一请求，epoch 毫秒）

| 视口 | 上游首段 | 浏览器可解码 | 实际播放 | 非零进度采样 | 测试释放 | 上游终止 | 结论 |
|---|---|---|---|---|---|---|---|
| 390 | 1796302043702（138240 字节） | 1796302043801 | 1796302043801 | 1796302044029，`currentTime=0.151s` | 1796302044066 | 1796302044068 | 播放早于终止 267ms |
| 1280 | 1796302128309（138240 字节） | 1796302128411 | 1796302128411 | 1796302128605，`currentTime=0.110s` | 1796302128656 | 1796302128657 | 播放早于终止 246ms |
| 1440 | 1796302212907（138240 字节） | 1796302213058 | 1796302213058 | 1796302213285，`currentTime=0.149s` | 1796302213339 | 1796302213341 | 播放早于终止 283ms |

- 局限：无头 Chromium 没有可听输出设备；证据是媒体元素实际进入 `playing`/`currentTime` 推进、可解码缓冲非空且终止尚未发送，不是“收到首字节”或“下载完成”的替代。产品 HTTP 首字节早于浏览器可解码缓冲的差值包含媒体栈解析/解码时间，不能当作网络时延。

## 5. 真实与受控证据分离

- 受控证据：受控 SSE 夹具（显式测试上游）与真实 Go 服务浏览器旅程，覆盖首播、停止续接、失败恢复、双点/双停、自动播放拒绝；这些**不证明**真实 MiniMax 流式能力。
- 真实证据：`tests/realprovider/TestRealProviderSpeechStreamPrivateReference` 使用授权私有引用，单次短文本 `stream=true`，报告只含结构化事实。本次执行在 `upstream_configuration` 阶段得到产品码 `invalid_destination`（URL 出口策略/DNS 解析未通过，未触达供应商，未产生计费）；同一沙箱内既有的同步真实用例也以相同错误失败，说明这是执行环境出口限制而非本次改动或账号结论。脱敏报告：`test-results/private/real-speech-stream.md`。真实结果记为 **Blocked（环境出口限制，待宿主/回归重跑）**，不用受控结果替代。
- 若宿主环境中上游对 `stream=true` 返回业务拒绝（`base_resp≠0`/HTTP 4xx/5xx，未建立 SSE 体）或账号/模型不支持，测试按设计记为 Blocked（skip）；SSE 体建立后的协议/传输失败记为 Failed（非 0 退出）。
- `tests/change-rules.json` 新增独立 post 组 `real-speech-stream-private`（`requires_env=REALPROVIDER_SPEECH_ENV_FILE`，`report_env=REALPROVIDER_SPEECH_STREAM_REPORT`，`report_name=real-speech-stream.md`，默认同一私有文件），与同步组独立判定。

## 6. 界面视觉证据（研发自测）

目录：`docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/development/evidence/`

| 文件 | 说明 |
|---|---|
| `speech-before-main-form-1280.png` | 固定基线：main `23fb641` 的同步语音页表单（临时还原 `web/src/features/speech.tsx` 后经同一浏览器旅程截取；浅色主题、1280px、同一受控夹具与文本） |
| `speech-before-main-result-1280.png` | 基线完成态：同步提交后立即出现的完整结果/试听/下载 |
| `speech-after-stream-form-1280.png` | 候选表单：文案与「生成并朗读」按钮 |
| `speech-after-generating-1280.png` | 候选首播时刻：状态「正在生成并播放…」、用量/费用「未知（待上游回执）」、停止按钮、音频 0:00 播放中（`t_first_play < terminal`） |
| `speech-after-completed-1280.png` | 候选完成态：字符/费用已确认、从头试听/下载/日志 |
| `speech-after-completed-390.png`、`speech-after-completed-1440.png` | 390/1440 完成态（三视口旅程通过） |

复现：`go run ./tests/browser -quick -console-width=1280`（宿主；需要 `make build`），截图写入 `test-results/speech-*.png`。行内工具：本会话使用项目浏览器测试 scope 390/1280/1440。

## 7. 已知限制与待宿主执行

- 沙箱禁止本地端口监听：本会话内未运行完整 `go test ./internal/relay`、`go test ./tests/browser` 与 `make verify-change`；这些由自动化回归在宿主执行。本会话已跑与本次改动直接相关的保留用例、`-race` 流式用例、组件测试、`tests/verify`、format/vet、架构检查与三视口浏览器旅程。
- 真实 MiniMax 流式验证在本会话因出口/DNS 受限记为 Blocked；回归节点在宿主重跑 post 组 `real-speech-stream-private`，报告落 `real-speech-stream.md`。
- 跨浏览器：验收主路径为 Chromium；Safari/Firefox 的 Range/自动播放差异按设计记录为已知限制，不在本次证据范围。
- 停止的权威语义是“本地立即停止 + 尽力取消上游”，不保证供应商停止计费；页面与日志按回执显示已知/未知费用。


## 8. 执行 7 返工：固定回归的私有真实组分类（按传输证据）

### 8.1 固定回归实际结果（执行 6）

`make verify-change`（回执 `test-results/verification/20261203T125339Z-4189811167`，`exit=2`）的控制组全部通过：`full-quick` 390 s、`go-tests-browser` 20 s、`go-tests-realprovider` 4 s、`go-relay` 754 s（含全部 Speech 用例）。固定回归内的受控浏览器旅程在同一请求上记录 390/1280/1440 三视口 `first_play_before_terminal=true`，非零 `currentTime` 分别为 0.109891 / 0.084831 / 0.082241 s；首段 138,240 字节，播放时 `readyState=4`。该证据与执行 5 的研发浏览器证据独立，均来自同一候选。

唯一失败是 `real-speech-private`：`get_voice` 阶段 `provider_timeout`，DNS 成功，用例 6.58 s；报告 `real-speech.md`。因为 post 组在前一组失败后不再启动，`real-speech-stream-private` 被记为 `controlled_regression_failed`，本需求的真实流式证据没机会采集。

### 8.2 为什么不能用错误码单独判 Blocked

产品码不足以证明“没有供应商响应”：

- `provider_timeout` 只来自传输超时（拨号/TLS/响应头/上下文），不会由 HTTP 5xx 或凭据装配产生。
- `provider_unavailable` 同时覆盖：实际收到的供应商 HTTP 5xx（`speechHTTPCode`）、传输失败（`speechTransportFailure`）、凭据装配失败（`speech_voices.go` / `speech_lifecycle.go`）以及通用 provider 调用失败。单看该码无法区分“无响应”“有响应的 5xx”“凭据/候选失败”。

因此只有当 `provider_timeout` **且**测试进程的直连传输探测（DNS → TCP → TLS，不发送 HTTP 请求与凭据）也失败时，才记为外部 Blocked；其余一律按真实失败保留。

宿主直连实测（2026-12-03 21:19:20 CST，运行 8797 的本机）：`curl --noproxy "*" --proto "=https"` 访问 MiniMax 同一公开域名首页（无鉴权、无产品/付费 API）返回 HTTP 404，DNS 0.275 s、TCP 0.751 s、TLS 3.535 s、总 5.273 s。由此撤回“固定回归宿主只有代理出口”的推断——宿主当时能直连并收到 HTTP 响应；研发沙箱直连 DNS 失败只是本会话限制。但首页成功也不能证明 21:13 的 `get_voice`/流式调用成功：当次仍是 5 s 上限内的传输超时，TLS 实测 3.535 s 与 5 s 余量很小，可能是瞬时抖动。是否 Blocked 由固定回归**当次**的探测决定，不能沿用研发沙箱结论。

### 8.3 改动

| 文件 | 改动 |
|---|---|
| `tests/realprovider/realprovider_test.go` | 新增 `speechReachability` 与 `probeSpeechReachability`（只做 DNS/TCP/TLS，不发送 HTTP 请求或凭据，5 s 上限）；`classifySpeechPreResponse` 仅在 `provider_timeout` + 探测失败时返回 Blocked。同步真实用例（主干断言保留）与流式真实用例在 `get_voice`、`stream_acceptance`、`stream_open` 建体前失败时按该规则分类：Blocked 写脱敏报告并 `t.Skip`；`provider_unavailable`、传输可达但超时、`invalid_destination`、音色解析错误、建体后协议/传输失败均写 Failed 并退出非 0。Blocked 时向 stdout 打印 `REALPROVIDER_STATUS=blocked`。新增 `TestSpeechProviderFailureClassification` 固定分类表。 |
| `tests/verify/change.go`、`change_test.go` | post 组成功退出的命令若输出 `REALPROVIDER_STATUS=blocked`，回执 `status=blocked`（exit 0），与 `ran`/`failed` 区分；非零退出仍为 `failed`。新增 `TestChangePostGroupBlockedReceipt`（含“marker 不能覆盖非零退出”）。 |
| `tests/README.md` | 记录“Blocked 需传输证据”、`provider_unavailable` 保持 failed、`status=blocked` 回执语义。 |

产品代码、受控 Relay/浏览器断言、AC-1～AC-9 的验证范围均未改动或放宽；同步真实用例原本的失败断言保留（仅 `provider_timeout`+探测失败这一有证据的外部不可达被单独标记）。

### 8.4 本地复验

| 命令 | 结果 |
|---|---|
| `gofmt -l tests/realprovider/ tests/verify/`、`go vet ./tests/realprovider ./tests/verify` | 无输出/通过 |
| `go test -count=1 -run 'TestSpeechProviderFailureClassification\|TestSpeechProbeInvalidBaseFailsBeforeNetwork' -v ./tests/realprovider` | PASS（覆盖 timeout+探测失败=blocked、timeout+可达=failed、无探测=failed、`provider_unavailable`=failed、策略/解析失败=failed；非法 base 在 DNS 阶段失败且不联系任何主机） |
| `go test -count=1 -run 'TestChangePostGroupBlockedReceipt\|TestChangePostGroupExecutionGate' -v ./tests/verify` | PASS |
| `go test -race -count=1 ./tests/realprovider`（无私有配置） | ok |
| `go test -count=1 ./tests/verify` | ok |
| 伪造不可达私有端点（`https://8.8.8.8`，假键，未触达供应商、无 HTTP 请求） | 产品返回 `provider_unavailable`（非 `provider_timeout`），按新规则记 **Failed**（不记 Blocked），证明歧义码不再被当成外部不可达；报告见 `evidence/realprovider-classification-diagnostic-*.md` |
| `make architecture-check` | `status=conformant` |

> `provider_timeout` + 探测失败的 Blocked 分支无法在本研发沙箱构造（本沙箱直连一律 EPERM，得到 `provider_unavailable`；宿主执行 6 的实际码是 `provider_timeout`）。分类表由单元测试固定，端到端由下一次固定回归在宿主验证。

### 8.5 仍未验证（Blocked，不能替代）

- 真实 MiniMax 系统音色、同步合成与 `stream=true` 增量音频均**未验证**：没有供应商响应、没有合成受理、没有计费回执。
- 21:19 宿主直连首页成功（TLS 3.535 s）说明硬性外部阻断不成立，但不能证明 21:13 的 `get_voice` 或流式调用成功；当次仍是无供应商 HTTP 响应的传输超时，可能是瞬时抖动或 timeout 余量过小。
- 下一次固定回归原样重跑：真实调用成功则记录真实结果；仍 `provider_timeout` 且同次探测失败 → `status=blocked`；仍超时但同次探测成功 → **Failed**（不得记 Blocked），届时再按证据评估产品/传输超时余量，本次不预先修改产品 timeout。
- 本次没有对真实供应商发起新的付费外呼，未改真实调用预算，原回执保留；伪造端点是受控分类夹具，不是真实调用结果。

## 9. 执行 10 返工：架构审查（code_review 执行 9）

- 失败回执：candidate `3118a40`、base `23fb641`、exit 10、`regressions=3`、`static_regressions=0`、`archcheck` 工具 exit 0；逐项证据见 `review-evidence-exec10.md`。
- 需求行为未变（AC-1～AC-8 的受控断言未改动、未放宽），本条只调整模块职责与时钟边界：

| 文件 | 改动 | 对应 finding |
|---|---|---|
| `internal/relay/speech_lifecycle.go` | 派发前复核 `prepareSpeechStream` 从存储迁入用例 owner；停止结算传入用例已决定的 `speechStopSettlement`；内存输入 TTL 使用墙钟 | state_ownership |
| `internal/relay/speech_store.go` | 新增唯一租户隔离读取原语 `speechVisibleTenant` 并用于音频/终态回读/取流三条路径；`settleSpeechStop` 只写用例给定的 pending，不再推导计费状态；`loadSpeechSynthesis` 不再自带可见性规则 | state_ownership、module_responsibilities |
| `internal/relay/speech_policy.go` | 新增 `speechStopFeePending`（无回执停付是否 pending 的冻结规则） | state_ownership |
| `internal/relay/speech_worker.go` | `cleanupSpeechStreams` 不再推进权威存储时钟，按墙钟清扫内存输入 | necessary_abstractions |
| `internal/relay/speech_test.go` | 新增 `TestSpeechStreamOwnershipContract` 钉死上述拆分 | 回归固定 |
| `docs/engineering/console-architecture.md` | 流式归属段落更新为「用例决定终态、存储原子写入、唯一可见性原语、墙钟 TTL」 | 文档一致 |

- 定向验证：`gofmt`/`go vet`/`go build` 通过；`go test -run 'Speech' ./internal/relay` ok（11.6 s）；流式 `-race` ok（37.6 s）；`tests/verify` ok（38.4 s）；`tests/realprovider`（无私有配置）`-race` ok；`inspect_project.py` `status=conformant`。
- 未在本会话执行完整包级回归与 `make verify-change`（宿主固定回归执行）；真实 MiniMax 证据状态不变（执行 7 结论，未新增付费外呼）。
- 若下一次模型评审仍要求更强的领域层拆分，需交回设计节点修订 `design.md §5.2` 与语音契约，而不是在实现内继续漂移。

## 10. 执行 13 返工：架构审查（code_review 执行 12）

- 失败回执：candidate `9db41cc4`、base `23fb641`、exit 10、`regressions=1`、`static_regressions=0`、`baseline_findings=0`、`unresolved=0`、`source_unchanged=true`；逐项证据见 `review-evidence-exec13.md`。
- 唯一 finding（`saas_responsibilities`）：上一次返工只把「无回执是否 pending」移到策略 owner，但 `settleSpeechStop` 仍按 `settlement.Usage` 分支、读取受理费率、经 `speechChargeAmountsFor` 推导金额并写 `speech_stopped` 计费条目，等于存储重新持有停止计费决定。
- 本次把完整停止结算计划移到用例/账务 owner，产品行为不变（AC-1～AC-9 的受控断言未改动、未放宽）：

| 文件 | 改动 | 对应 finding |
|---|---|---|
| `internal/relay/speech_lifecycle.go` | 新增 `speechStopSettlement`（含 `Charge *speechStopCharge`）与唯一决策入口 `speechStopSettlementFor`：有回执时经账务规则生成计费计划，无回执时用 `speechStopFeePending` 决定 pending；两条停止路径都只把该计划交给存储 | saas_responsibilities |
| `internal/relay/speech_accounting.go` | 新增 `speechStopCharge` 与 `speechStopChargeFor`：从一次性回执与快照费率推导停止计费条目（字符、cost、fee、reason/evidence） | saas_responsibilities |
| `internal/relay/speech_store.go` | `speechStopSettlement` 类型移出；新增只读原语 `speechAdmissionRatesFor`（受理快照费率不可变）；`settleSpeechStop` 不再按 usage 分支、不读费率、不推导金额，只按计划写终态/计费条目或 pending 标记并释放受理 | saas_responsibilities |
| `internal/relay/speech_stream_test.go` | 新增 `TestSpeechStreamStopSettlementOwnsBillingDecision`：回执停止恰好一条 `speech_stopped` 计费、pending=0、金额与快照费率一致、重复/并发结算不再计费；无回执 pending=1、未派发 pending=0 | 回归固定 |
| `internal/relay/speech_test.go` | `TestSpeechStreamOwnershipContract` 扩展：断言存储停止结算体内不得出现 `speechChargeAmountsFor(`、`speechAdmissionRates(`、`settlement.Usage`，计划入口与账务规则分别在 lifecycle/accounting | 回归固定 |
| `docs/engineering/console-architecture.md` | 语音归属段落改为「用例决定完整停止计划、账务推导金额、策略决定未知 pending、存储只写计划」 | 文档一致 |

- 定向验证：`gofmt`/`go build`/`go vet` 通过；`go test -run 'Speech' ./internal/relay` ok（12.6 s）；`go test -race -run 'TestSpeechStream' ./internal/relay` ok（40.1 s）；`go test ./tests/verify` ok（39.1 s）；`go test -race ./tests/realprovider`（无私有配置）ok（3.2 s）；项目浏览器 scope 1280/390 均 `passed`（同一受控请求 `first_play_before_terminal=true`）；`inspect_project.py` `status=conformant`（最终工作树 snapshot `276b5b5e…`）。
- 未在本会话执行完整包级 `go test ./internal/relay` 与 `make verify-change`（宿主固定回归执行）；真实 MiniMax 证据状态不变（执行 7 结论，未新增付费外呼）。
- 视觉：本轮无界面可见变化，沿用执行 5 同场景/视口/主题的前后截图。
- 仍存边界：`settleSpeechStop` 作为操作级原子写入仍会「按计划写计费条目或 pending」并读取 period，这是 `design.md §5.2` 与 `architecture.json` 声明的存储职责；它不再决定是否计费或金额。若模型评审要求连写入形态也拆出存储，需要设计节点修订 §5.2 与语音契约，不在实现内继续漂移。

## 11. 执行 13：未取流 TTL 墙钟回拨前置复核

- 触发：用户要求把「系统墙钟回拨后 15 秒未取流输入仍清理、受理释放、迟到取流不外呼/不计费」并入 #178 验收；详细证据见 `ttl-clock-review.md` 与 `evidence/ttl-wallclock-before-fix.md`。
- 修前实测（受控上游 + 15.5 秒真实等待）：墙钟回拨 1 小时后，请求保持 `started`、`running=1`，清理不生效；迟到取流实际向上游发起 1 次合成并计费。缺陷成立，属本需求引入（执行 10 的 `Store.wallTime()` 绝对墙钟比较，`UTC()` 丢弃单调时钟）。
- 修复：

| 文件 | 改动 |
|---|---|
| `internal/relay/speech_runtime.go` | `speechStreamInput` 以 `Registered`（`time.Now()` 的单调时刻）替代墙钟 `Expires`；新增 `lifetime`/`expiredAt` 唯一 TTL 判定，`register`/`consume`/`expired` 均按实际经过时间；运行时持有可注入 `ttl` |
| `internal/relay/speech_lifecycle.go` | 登记不再传入墙钟到期值；`expires_at` 投影仍用墙钟仅供展示；取流消费使用运行时判定 |
| `internal/relay/speech_worker.go` | 清理改用 `streams.expired()`，函数体内不读 `Store.now()`/`wallTime()`，不推进权威时钟；音频保留 worker 的持久保留期仍用 `Store.now()`，职责分离不变 |
| `internal/relay/server.go` | 新增 `Config.SpeechStreamTTL`（仅测试注入；零值解析为产品默认 15 秒） |
| `internal/relay/speech_stream_test.go` | 改写 TTL 用例为真实等待 200ms + 注入 TTL；新增 `TestSpeechStreamTTLFollowsElapsedTimeNotWallClock`（回拨不延长、前跳不提前，覆盖迟到取流/正常取流） |
| `internal/relay/speech_test.go` | 契约测试改为只检查 `cleanupSpeechStreams` 函数体，并钉死 `Registered`/`expiredAt`/`expired()` |
| `docs/engineering/console-architecture.md` | TTL 描述改为单调时钟实际经过时间，清理不读可调墙钟/权威计费时钟 |

- 修后定向验证：build/gofmt/vet 通过；`go test -run 'Speech' ./internal/relay` ok（13.0 s）；`-race` 流式 ok（45.5 s）；`tests/verify` ok（39.1 s）；`tests/realprovider`（无私有配置）`-race` ok（3.1 s）；项目浏览器 1280/390 `passed`（`first_play_before_terminal=true`）；`inspect_project.py` `status=conformant`。
- 既有取流、跨租户、停止、失败恢复和计费断言保留；停止计费决定仍由用例/账务/策略 owner 持有，存储只写计划（§10）。
- 真实 MiniMax：前序固定回归（tests 执行 11）已有 `REAL_SPEECH`/`REAL_SPEECH_STREAM status=ran exit=0`；本次未新增付费外呼，本候选真实结果以本轮固定回归新回执为准，独立 QA 另行核对，不用受控结果替代。

## 12. 执行 17 返工：QA-178-16-01（停止/完成并发结算窗口，AC-6/R7）

- 触发：独立 QA 执行 16 结论 Failed，唯一缺陷 QA-178-16-01；其余 AC 已在同一候选（`working_tree_sha256=c1217e7b…`）核对通过，本轮不放宽任何既有断言。
- 根因：流协程 `end(requestID)` 在观察到上游回执后立即删除会话，而其 `settleSpeechSynthesis` 事务尚未提交；`POST .../stop` 在此期间 `requestStop` 找不到会话，误判为「从未派发」→ `billed=false` → 停止结算 `pending=0/charges=0/fee_status=confirmed`，并可能先赢得 `WHERE state='started'` 守卫，把已取得回执的成功结算丢弃（`errSettlementLost`）。已派发但无回执的请求因此被记成已确认零费用，关闭补录入口。
- 修复（保留已派发事实到结算提交）：

| 文件 | 改动 |
|---|---|
| `internal/relay/speech_runtime.go` | `end` 只置 `finished=true` 并返回 `billed/stopped`，不再删除会话（已结束墓碑）；新增 `complete` 仅在 `finished` 后删除，由流协程在终态结算之后调用；`requestStop` 对已结束墓碑不取消上游，但仍返回其 `billed` 事实 |
| `internal/relay/speech_lifecycle.go` | `streamSpeechSynthesis` 在 `end` 后 `defer complete(requestID)`，保证墓碑存活到成功/失败/停止结算提交之后 |
| `docs/engineering/console-architecture.md` | §7 补充「已结束会话墓碑保留至结算提交，窗口内停止读到 billed 并保持 pending」 |
| `internal/relay/speech_stream_test.go` | 新增 `TestSpeechStreamStopAfterProviderReturnKeepsReceiptPending`、`TestSpeechStreamSuccessWinsBeforeStop`、`TestSpeechStreamFailureWinsBeforeStop`（共享 `settleWindow` 建模「上游已返回、结算未提交」的精确内部状态） |

- 修前/修后（同一测试，先证可捕捉）：
  - 修前 `TestSpeechStreamStopAfterProviderReturnKeepsReceiptPending` FAIL：`state=stopped fee_status=confirmed`（`pending=0`），与 QA 复现一致。
  - 修后 PASS：`state=stopped code=stream_stopped pending=1 running=0 charges=0 fee_status=pending`；迟到的成功结算返回 `errSettlementLost`，不重开请求、不计费；补录仍可把 pending 归零并写一条 `speech_stopped`。
  - 反序：成功结算先提交时停止返回 `success/confirmed`、恰好 1 条计费；失败结算先提交时停止返回 `upstream_failed/pending=1`、无计费。
- QA 覆盖测试（`qa/evidence/_qa_ttl_wallclock_test.go`，`go test -overlay` 注入，不改候选源码）复跑：`TestQASpeechStreamStopAfterProviderReturnKeepsReceiptUnknown` PASS，`QA_RACE_RESULT state=stopped code=stream_stopped pending=1 running=0 charges=0 projection_fee_status=pending`。

### 12.1 本轮实际执行

| 命令 | 结果 |
|---|---|
| `go test -count=1 -run 'TestSpeechStreamStopAfterProviderReturnKeepsReceiptPending\|TestSpeechStreamSuccessWinsBeforeStop\|TestSpeechStreamFailureWinsBeforeStop' -v ./internal/relay` | PASS（见 `evidence/stop-race-fix-focused.log`） |
| `go test -overlay … -run TestQASpeechStreamStopAfterProviderReturnKeepsReceiptUnknown -v ./internal/relay` | PASS，pending=1（`evidence/qa-overlay-repro-after-fix.log`） |
| `go test -race -count=1 -run 'TestSpeechStream' -v ./internal/relay` | PASS，22 项，53.1s（`evidence/stop-race-after-fix-race.log`） |
| `go test -count=1 -run 'Speech' -v ./internal/relay` | PASS（`evidence/speech-suite-after-fix.log`） |
| `gofmt -l`、`go vet ./internal/relay` | 无输出/通过 |
| `make architecture-check` | `status=conformant`（snapshot `247604b3…`） |

- 环境说明：本会话沙箱拒绝对 `~/Library/Caches/go-build` 写入新构建缓存条目，上述 `go test` 使用 `GOCACHE=$TMPDIR/go-build-cache` 执行；这是会话限制，不是产品失败，宿主固定回归使用项目默认缓存。
- 未在本会话执行：完整 `go test ./internal/relay` 全包与 `make verify-change`（由自动化回归在宿主执行）；浏览器真实服务旅程（本轮后端改动，无界面可见变化，执行 14/16 的三视口 `first_play_before_terminal=true` 与研发前后截图仍对应同一候选 UI）；真实 MiniMax（未新增付费外呼，沿用执行 14 的 `real-speech-stream-private` 成功回执，最终以本轮固定回归新回执为准）。
- 既有取流、跨租户、停止、失败恢复、计费、TTL 与清理时钟职责分离断言均未改动，流式 `-race` 全量通过。

## 13. 执行 17 补充返工：结算写入失败不得丢失已派发事实

- 问题（用户复核）：§12 在 `end` 后无条件 `defer complete`，即使成功/失败结算的事务没有提交也会删除墓碑；`storageFailure` 只标记 degraded，停止路由随后仍读到 `started`，按 `billed=false` 写 `pending=0/confirmed`，与“终态已提交才删除”的注释不一致，且残留会话没有回收路径。
- 修复（最小改动）：

| 文件 | 改动 |
|---|---|
| `internal/relay/speech_lifecycle.go` | 用 `terminal` 标记结算是否已提交或已被终态守卫赢得：仅此时 `complete`；否则 `retain` 保留墓碑。停止结算成功后也调用 `complete`（仅删除 finished 会话，不影响仍在运行的流）。新增 `settleRetainedSpeechStream`：以停止语义（`usage=nil`，billed 决定 pending）重试结算并释放受理 |
| `internal/relay/speech_runtime.go` | 会话新增 `unsettledAt`；新增 `retain`（标记未结算）与 `unsettled(now, retention)`（返回待重试项与超限项，超限项在此删除） |
| `internal/relay/speech_worker.go` | 既有 5 秒清理 worker 在未取流清扫后重试未结算会话；超过 `speechStreamSettlementRetention`（1 小时）的墓碑记录 `speech_stream_settlement_abandoned` 后丢弃，避免永久失败的存储造成无界增长 |
| `internal/relay/speech_policy.go` | 新增 `speechStreamSettlementRetention` 常量 |
| `internal/relay/speech_stream_test.go` | 新增 `TestSpeechStreamSettlementFailureRetainsDispatchedReceiptPending`（真实 SQLite 触发器注入结算写失败→故障解除→stop→pending=1→补录；1 次上游调用）；`TestSpeechStreamSettlementRetrySettlesRetainedStream`（故障期间清理重试失败保留墓碑，解除后下一轮结算为 stopped/pending=1 并清理）；`TestSpeechStreamRetainedSessionRetentionBound`（在途结算不被清扫、retained 可重试、超限丢弃）；成功/失败先提交用例补充“会话清零”断言 |
| `docs/engineering/console-architecture.md` | §7 补记未结算墓碑的重试与保留上限 |

- 修前/修后（同一真实故障注入用例）：把 `defer` 临时还原为无条件 `complete` 后运行，`TestSpeechStreamSettlementFailureRetainsDispatchedReceiptPending` FAIL：`the dispatched fact must be retained after the failed settlement: sessions=0`（证据 `evidence/settlement-failure-prefix-probe.log`）；恢复修复后 PASS。
- 修后行为：结算事务失败 → 请求保持 `started`、墓碑 `unsettled`；故障解除后 `POST stop` 得到 `stopped/stream_stopped/pending=1`、`fee_status=pending`、无计费、上游仅 1 次调用，补录 7 字符后 `pending=0`、1 条 `speech_stopped`；成功或失败结算先提交时停止返回既有终态且会话清零、无双扣；清理重试在故障持续时保留墓碑、恢复后结算并清理；超过保留上限的墓碑被丢弃（有日志）。
- 本轮实际执行：上述 6 条定向用例 PASS（`evidence/settlement-failure-focused.log`）；QA overlay 复现 PASS（`evidence/qa-overlay-repro-after-settlement-fix.log`，pending=1）；`go test -race -run TestSpeechStream` 25 项 PASS 58.0s（`evidence/settlement-fix-stream-race.log`）；`go test -run Speech` PASS（`evidence/settlement-fix-speech-suite.log`）；`gofmt`/`go build ./...`/`go vet` 通过；`make architecture-check status=conformant`。
- 未在本会话执行：完整包级测试、`make verify-change`、真实供应商调用（不新增付费外呼）、浏览器复验（本轮无界面变化；上一轮 1280 回执仍对应同一 UI 路径，固定回归会重跑）。保留既有取流、跨租户、停止、失败恢复、计费、TTL 与清理时钟职责分离断言。

## 14. 执行 17 补充返工：停止在“状态读取后、会话登记前”完成

- 问题（用户补充 2354）：`streamSpeechSynthesis` 的顺序是 `prepareSpeechStream` 读 `started` → 准备凭据 → `streams.begin`。停止若在最后一次状态读取后、会话登记前完成，会以“无运行会话”按 billed=false 结算 `stopped/pending=0/confirmed`，而恢复的 GET 仍会登记会话并开始上游合成，产生不该有的外呼（费用虽可能被守卫丢弃，但上游调用已发生）。
- 修复（最小收敛，未改公开 API）：

| 文件 | 改动 |
|---|---|
| `internal/relay/speech_runtime.go` | 新增 `beginIfStarted`：在运行时锁内先拒绝已存在的停止意图/会话，再调用注入的 `started` 谓词复核账本状态后才登记；`begin` 保持三参数签名并委托（nil 谓词），不影响外部 QA overlay 用例。`requestStop` 在无会话时记录 finished 的停止意图（`stopped=true`，`unsettledAt` 供清理重试），使并发恢复的取流在锁内看到并拒绝 |
| `internal/relay/speech_lifecycle.go` | 取流改用 `beginIfStarted`，谓词在同一锁内重读账本 `state='started'`；停止意图/已停止时返回 `409 stream_stopped`，复核本身遇到存储错误则按原码（如 503）返回；两种情况都不发起上游调用、不写费用 |
| `internal/relay/server.go` | `Config.SpeechStreamPreDispatch` 测试专用 seam（生产为 nil）：在最后一次状态复核后、会话登记前调用，供受控并发用例在该窗口完成停止 |
| `internal/relay/speech_stream_test.go` | 新增 `TestSpeechStreamStopBetweenCheckAndFetchNeverStartsUpstream`：重复 5 轮，用 seam 暂停取流 → 完整停止 → 恢复取流；断言 JSON 409、上游 0 次、无费用、意图清理 |
| `docs/engineering/console-architecture.md` | §7 补记登记前复核与停止意图 |

- 修前/修后：修前同一用例 FAIL：`stopped fetch must answer JSON 409: 200 "audio/mpeg" 16`（恢复的取流实际外呼；证据 `evidence/preregistration-race-prefix-failure.log`）；修后 PASS（5 轮）。
- 语义边界：停止在登记前完成 → 不登记、不调用上游、按未派发结算 pending=0；停止在登记后完成 → 保留既有尽力取消，已建立 SSE 体时按未知费用 pending=1；两层不互相替代。
- 本轮实际执行：8 条定向用例 PASS（`evidence/preregistration-race-focused.log`）；QA overlay 复现仍 PASS（`evidence/qa-overlay-repro-after-preregistration-fix.log`）；`go test -race -run TestSpeechStream` 26 项 PASS 60.8s（`evidence/preregistration-fix-stream-race.log`）；`go test -run Speech` PASS；`gofmt`/`go build ./...`/`go vet` 通过；`make architecture-check status=conformant`。
- 浏览器在最终工作树上复验（项目浏览器 scope 1280）：`result=passed`，`first_play_before_terminal=true`（request `rCFn5bat2D5xewUhmumn-w`，首块 138240 字节，播放后 `currentTime=0.09513`），停止/续接旅程与其余套件均 passed（`evidence/browser-1280-after-stop-race-fix.md` 第四节）。
- 未在本会话执行：完整包级测试、`make verify-change`（宿主固定回归）；未新增真实供应商付费外呼；真实 MiniMax 证据沿用执行 14，最终以固定回归新回执为准。

## 15. 执行 17 补充返工：D-7/R7 已知终止回执的停止结算

- 问题（用户补充）：上一轮的 pending 修复只覆盖“仅有已派发事实、无有效终止用量”一类；`end` 只保留 billed/stopped、停止固定传 `nil`、迟到成功结算被丢弃，因此“SynthesizeStream 已返回有效字符用量且 end 已发生、stop 抢在终态提交前”的回执没有按 D-7 结算实际用量，而是落成 pending。两类必须分开。
- 修复（沿既有运行会话/结算结构，最小改动）：

| 文件 | 改动 |
|---|---|
| `internal/relay/speech_runtime.go` | 新增 `speechStreamReceipt{Usage,Trace,DurationMS}`；会话在 `endWithReceipt` 记录终止回执（`end` 保持两返回值、等价空回执，外部 QA overlay 用例不受影响）；`requestStop` 返回会话已记录的 receipt；`speechUnsettledStream` 携带 receipt，供清理重试同样按已知用量结算 |
| `internal/relay/speech_lifecycle.go` | 流协程把 `result.UsageCharacters`/trace/duration 记录到会话；停止端点把 receipt 交给既有 `speechStopSettlementFor`（usage 非空走账务 `speechStopChargeFor`，否则按 billed 保持 pending）；重试结算同样传入 receipt |
| `internal/relay/speech_stream_test.go` | 受控上游新增 `noUsage`（终止事件不带 `usage_characters`）；两个 2354 结算失败用例固定为“未知用量”类；新增 `TestSpeechStreamStopBeforeCommitChargesKnownReceiptOnce` |
| `docs/engineering/console-architecture.md` | §7 明确两类：有回执按实际字符计一条费用，无回执保持 pending |

- 新受控用例（`TestSpeechStreamStopBeforeCommitChargesKnownReceiptOnce`）：消费输入 → begin/markBilled → `endWithReceipt(5 字符, controlled-trace, 12ms)` → 公共 stop 先提交。断言：`stopped/stream_stopped/confirmed`、`usage_characters=5`、`audio_state=none`、pending=0、恰 1 条 `speech_stopped`/`provider_usage_characters` 费用，cost/fee 与快照费率（500000/1000000）一致；迟到成功结算返回 `errSettlementLost`，不双扣、不重开；迟到 GET 不外呼（上游 0 次）；会话清理为 0。
- 修前/修后：临时把停止结算还原为 `nil` usage 后同一用例 FAIL：`fee_status:pending`、`usage_characters:<nil>`、无费用（证据 `evidence/d7-receipt-prefix-probe.log`）；恢复后 PASS。
- 未知类保持：`TestSpeechStreamStopAfterProviderReturnKeepsReceiptPending` 与 QA overlay `TestQASpeechStreamStopAfterProviderReturnKeepsReceiptUnknown`（无 usage）仍为 `pending=1`、可补录；2354 的结算失败/重试用例改为无 usage 夹具，继续验证 pending 与补录；停止提交后才到的未知/无效回执仍走原 pending/分类规则。
- 本轮实际执行：流式 `-race` 27 项 PASS 65.0s（`evidence/d7-receipt-stream-race.log`）；`go test -run Speech` PASS 15.2s（`evidence/d7-receipt-speech-suite.log`）；QA overlay unknown 场景 PASS（pending=1，`evidence/qa-overlay-repro-after-d7-receipt.log`）；`gofmt`/`go vet`/`go build ./...` 通过；`make architecture-check status=conformant`；项目浏览器 1280 最终树 `passed`、`first_play_before_terminal=true`（request `ysLSj1c8b1_6KebEHJlBIg`，见 `evidence/browser-1280-after-stop-race-fix.md` 第五节）。

## 16. 执行 19 返工：固定增量回归被归档的证明文件阻断（go vet 包解析）

- 触发（自动化回归执行 18 回执）：`make verify-quick-gates` exit 2，`go vet ./...` 报 `docs/workflow/runs/…/qa/evidence/qa_ttl_wallclock_test.go:20:14: undefined: newStreamUpstream`。产品代码与 AC 行为没有失败；失败发生在固定增量门禁的静态检查阶段，后续 `go-relay` 与真实供应商分组因“先前检查失败”未执行。
- 根因：QA 覆盖探针以 `.go` 归档在 `docs/workflow/runs/…/qa/evidence/`。`docs/` 属于本模块，`go vet ./...` 会把该目录当 Go 包编译；文件内容是 `package relay` 的 overlay 测试，依赖仅在 `internal/relay` 测试构建中存在的符号，因此必然报未定义。另有同一探针的运行时副本 `test-results/qa-16/qa_ttl_wallclock_test.go`（被 gitignore 但物理上在模块内），修掉 docs 后同样报错。两者都只应作为 `go test -overlay` 的 backing 文件，不应成为模块包。
- 修复（不动产品源码与 AC 断言）：
  - 归档副本与运行时副本改名为 `_qa_ttl_wallclock_test.go`。Go 工具按约定忽略以 `_` 开头的文件，`-overlay` 仍可把其内容注入 `internal/relay`；文件内容逐字未改。
  - 按用户补充（执行 19 消息），不改变项目门禁：`Makefile` 的 `go vet ./...` 与 `go test -race -count=1 -v ./...` 保持模块级原样，本轮 `git diff` 无 `Makefile` 改动；由 `_` 前缀让归档/运行时探针不被 Go 工具当作包，未来新增的 Go 包仍会被模块级命令扫描。
  - 更新本文件与 `qa/report.md` 的路径引用；历史日志保留当时文件名，不改写运行记录。
- 验证（同一工作树）：
  - 修前复现：文档页包 `go vet` exit 1，`undefined: newStreamUpstream`（`evidence/fixed-regression-vet-prefix-failure.log`）。
  - 修后：`GOCACHE=$TMPDIR/gocache go vet ./...` exit 0；`make vet`（原样 `go vet ./...`，模块级）exit 0；`make format-check`、`make build` exit 0（`evidence/gate-vet-fix-exec19.log`）。`Makefile` 与执行 18 候选一致，未改变门禁范围。
  - overlay 以改名后的 backing 文件运行 QA 未知回执场景：`TestQASpeechStreamStopAfterProviderReturnKeepsReceiptUnknown` PASS，`pending=1`、`projection_fee_status=pending`；同候选 `TestSpeechStreamStopBeforeCommitChargesKnownReceiptOnce` PASS（`evidence/overlay-renamed-backing-exec19.log`）。
  - `make frontend-test` exit 0（tsc、vitest、70 项 node 测试）；`go test -count=1 -run Speech ./internal/relay` 与 `go test -race -count=1 ./tests/verify` exit 0（`evidence/focused-suites-exec19.log`）。
  - 归档文件与运行时 overlay 源 `diff` 完全一致（sha256 `2f28fa200f1e6e8762bb2e11789336fa6b24a527c5ecaa9ceaa90738387360b8`），改名未改内容。
  - 宿主专属检查：`make quick-go-test` 与 `make browser-quick` 在本会话沙箱均因 `listen tcp 127.0.0.1:0: bind: operation not permitted` 无法运行，失败全部是监听器不可用、无断言失败（`evidence/gate-host-only-sandbox-exec19.log`）；按项目约定由宿主固定回归执行，不用沙箱结果替代。
- 本轮没有修改产品源码；执行 17 的流式/停止/计费/并发/TTL 断言与执行 14 的真实 MiniMax 回执仍是同一候选结论。界面无视觉变化，`visual_evidence=not_applicable`。
