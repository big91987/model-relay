# Issue #178 独立验收报告（流式朗读与停止）

- Run：`520bd7d8afccb2c83dce6a50cf97afea`；节点 qa；执行 16；日期 2026-12-03
- 候选：HEAD `23fb64177dd790ca5be7a3e7b2cd74172ebc28c9` + 工作树改动；`tests/evidence` 复算 `working_tree_sha256=c1217e7bd39e4713ffdfea0eb9c4cc84c8d2535e5b1a1e208004de30b87c9713`（277 文件），与固定回归执行 14 的 `source_before/source_after` 完全一致
- 需求/设计：同目录 `../requirements.md`（AC-1～AC-10）、`../design.md`（D-1～D-10）
- **结论：不通过（Failed）**。AC-1～AC-5、AC-7～AC-10 通过；**AC-6 存在一个并发结算缺陷需研发修复**：停止请求落在“供应商调用已返回、成功/失败结算尚未提交”的窗口时，会以 `stopped` + `pending=0` + `fee_status=confirmed` 结算，丢弃流协程已拿到（或已知可能计费）的回执事实，使未知费用变成账本上的零费用/已确认。复现证据见 `evidence/qa-stop-completion-race.log`。

---

## 1. 同候选与回执核对

| 项 | 事实 |
|---|---|
| 固定增量（tests 执行 14） | 回执 `test-results/verification/20261203T142842Z-3704554731`，`exit_code=0`，`gate_exit=0`，`source_unchanged=true`，`candidate_unchanged=true`，`log_sha256=4127b24c…b715b4`。`full-quick` 376.8s、`go-tests-browser` 19.7s、`go-tests-realprovider` 3.4s、`go-relay`（-race，全包）775.7s 全部 exit 0。 |
| 真实 post 组（同一回执） | `real-speech-private status=ran exit=0`、`real-speech-stream-private status=ran exit=0`；`real-seedance-private not_run/private_config_absent`（不属本需求）。 |
| 架构审查（code_review 执行 15） | `exit_code=0`、`architecture_model_status=no_findings`、`regressions=0`、`baseline_findings=0`、`unresolved=0`、`advisories=0`、`source_unchanged=true`、`changed_paths=15`、模型评审 1/1 批完成；`harness-output/architecture-disposition.json` 覆盖全部 15 个改动路径，无 finding。 |
| 同候选 | 我在本节点重新运行 `go run ./tests/evidence`，得到与执行 14 的 `source_before`/`source_after` 相同的 `working_tree_sha256=c1217e7b…`；固定回归、架构审查与本次独立 QA 针对同一工作树。架构审查的 `candidate_snapshot=b7b61740…` 是其自身的快照口径，与 `source_inventory_sha256` 属不同作用域；以 `source_unchanged=true`、15 个改动路径与我方 digest 一致为准。 |
| 真实供应商 | 执行 14 的 `real-speech-stream.md`：实际 MiniMax `stream=true` 成功；模型 `speech-2.8-hd`、音色 `male-qn-qingse`、回执 36 字符、耗时 6326ms、接收 68589 字节、首字节早于处理器返回、终端 `success`、费用 36 微美元/成本 18 微美元。同步真实用例也成功。QA 未新增付费外呼，未重复真实调用。 |

## 2. AC 逐条结果

| AC | 结果 | 证据（独立实测 / 同版回执复核 / 未验） |
|---|---|---|
| **AC-1 正式入口与授权边界** | **通过** | 独立实测 `go test -race -run TestSpeechStream ./internal/relay` 全部 PASS（45.3s，`evidence/qa-go-stream.log`）；`go test -run Speech ./internal/relay` PASS（12.6s）。授权/定价/能力错配矩阵（`TestSpeechAuthorizationAndPricingGates`、`TestSpeechInputValidationNeverCallsProvider`）保留并全包通过；浏览器 1280/390/1440 真实服务旅程的授权视图通过。上游命中 0 的断言在既有矩阵用例中保留。 |
| **AC-2 边生成边播放与首播时序** | **通过** | 独立实测浏览器三视口 `first_play_before_terminal=true`：1280 首块 138240 字节，可解码/播放 1796309672137，释放/终止 1796309672361/1796309672363；390 播放 1796309757355、终止 1796309757563；1440 播放 1796309841323、终止 1796309841538；播放后 `currentTime` 分别 0.086968/0.091451/0.083526s，`readyState=4`（`evidence/browser-timelines.md`）。Relay 用例断言首块在终止前转发、字节等于两段拼接（聚合块不重复）、BLOB 一致；完成后页面显示 request id/16 字符/`0.000016 USD`/下载/日志。同版回执复核：执行 14 三视口同断言（`evidence/fixed-regression-exec14.txt`）。 |
| **AC-3 停止、资源清理与立即续接** | **通过（终态/资源语义）** | 独立实测 `TestSpeechStreamStopCancelsUpstreamAndAllowsNextGeneration`（上游取消观察、stopped、无部分音频、立即再生成 success）、`TestSpeechStreamClientDisconnectSettlesStopped`、`TestSpeechStreamIdempotentReplayDoesNotOpenSecondStream` 全部 PASS。浏览器三视口：停止后媒体元素移除、停止→新 request id→立即再生成成功；双击提交只 1 次上游合成；停止控件在 390/1280/1440 可见可操作。并发完成窗口的**计费子情形**归入 AC-6 并判失败（未重播、无重复请求本身成立）。 |
| **AC-4 自动播放限制与重复提交** | **通过** | 独立实测 `web/tests/speech.test.tsx` 11/11 通过（2.59s，`evidence/qa-web-speech.log`）；浏览器注入 `play()` 拒绝→中文提示→显式「开始播放」→实际播放，且上游合成次数不增加；双击一次 POST/一次上游。 |
| **AC-5 断流、格式错误与失败恢复** | **通过** | 独立实测 `TestSpeechStreamFailureMatrix`（reject/http/incomplete/bad_hex/not_mp3/bad_status）PASS；浏览器 truncated→失败原因→恢复成功。独立补验超时分支：受控 SSE 上游静默，30.3s 后产品以 504 JSON（非音频）结束，`state=timeout`、`error_code=provider_timeout`、`audio_state=none`、`pending=1`、`running=0`、`charges=0`、上游命中 1（`evidence/qa-stream-timeout.log`）。 |
| **AC-6 费用、用量与日志一致性** | **失败（并发结算缺陷）** | 正常路径通过：完成后回执字符/费用与日志/charge_entries 一致（浏览器 1280 实测：16 字符、16 微美元、cost 8；执行 14 真实回执 36 字符/36 费用）；停止无回执显示“未知”且 `pending=1`，不显示 0；停止前未取流 `pending=0`（确未触达上游）；独立补验“停止后未知用量可补录”：`stopped`+`pending=1` 经平台补录 7 字符后 `pending=0`、1 条 `speech_stopped` 计费、金额 7（`evidence/qa-stopped-reconciliation.log`）。**缺陷**：停止与完成并发时，若停止在流协程 `end()` 之后、成功结算提交之前进入，`requestStop` 找不到会话而返回 `billed=false`，停止端点以 `pending=0` 结算；成功结算被守卫丢弃，已派发且已建立 SSE 体的请求变成 `stopped`+`fee_status=confirmed`+无计费条目，违反 R7/AC-6“未知不得变成零费用、已派发无回执应 pending”。复现见 §3 与 `evidence/qa-stop-completion-race.log`。 |
| **AC-7 租户隔离、隐私与保留** | **通过** | 独立实测 `TestSpeechStreamTenantIsolationAndStopBeforeFetch`：跨租户取流/停止/回读均 404、不泄漏；流/停止/音频复用唯一可见性原语。既有保留/过期/重启用例全包通过；浏览器完成后从日志回听、charge 明细一致；页面/URL/日志未出现凭据、上游地址或文本。 |
| **AC-8 真实与受控证据分离** | **通过** | 受控夹具显式标注 `provider=controlled_http_not_supplier`，覆盖首播/停止续接/失败恢复/并发/双击。真实证据来自执行 14 的 `real-speech-stream.md` 与 `real-speech.md`（已复制到 `evidence/`，脱敏，无凭据/原文/音频/本机路径）：MiniMax 流式真实成功，且记录首字节早于处理器返回；分类规则保持 `ran/blocked/failed` 可辨。QA 未重跑真实调用（避免重复付费外呼）。 |
| **AC-9 相邻行为与数据安全不回归** | **通过** | 同版回执复核执行 14：`full-quick`（含 go-tests-verify、node-frontend、node-react-components、browser-console-quick）exit 0；`go-relay` 全包 `-race` 775s exit 0；`go-tests-browser`、`go-tests-realprovider` exit 0。同步语音入口保留（`TestSpeechStreamSyncEntryStillReturnsCompleteAudio` PASS）；语音字符不污染 token（浏览器日志断言“不适用”）；升级/恢复/重启用例随全包通过；未发现改库或弱化断言。 |
| **AC-10 固定增量、架构审查与独立 QA** | **流程通过，但总验收不通过** | 固定增量、架构审查、独立 QA 均有同候选回执；本报告按 AC 逐条记录。因 AC-6 缺陷，本轮不能进入人工确认。 |

## 3. 缺陷 QA-178-16-01（AC-6 / 并发完成计费）

- **现象**：停止请求与上游完成并发时，存在一个窗口：流协程已从 `SynthesizeStream` 拿到终止回执并调用 `speech.streams.end(requestID)`（该方法删除活动会话并返回 `billed=true`），但 `settleSpeechSynthesis` 的成功事务尚未提交。此时 `POST .../stop` 执行到 `requestStop`，找不到会话，按“停止发生在取流会话建立前”处理为 `billed=false`；若它的 `settleSpeechStop` 先赢得 `WHERE state='started'` 守卫，则请求变为 `stopped`、`pending=0`、无计费条目、`fee_status=confirmed`，成功回执（含 `usage_characters`）被丢弃。
- **影响**：AC-6/R7 要求“已派发上游后停止/中断且无回执保持 pending”“未知不得当零”；该窗口会少记平台费用且关闭补录入口（`pending=0`），页面虽显示“未知（待确认）”，账本却是已确认零费用。
- **复现**（QA 覆盖测试，经 `go test -overlay` 注入，不改候选源码）：
  `evidence/_qa_ttl_wallclock_test.go`（归档副本，`_` 前缀使 go 工具忽略该证据文件；内容与运行时的 `-overlay` 源一致）的 `TestQASpeechStreamStopAfterProviderReturnKeepsReceiptUnknown` 以真实夹具构造该内部状态（accept → `begin`/`markBilled` → `end` 返回 billed=true → 公共 `stop` 端点）。
  实际输出：`state=stopped code=stream_stopped pending=0 running=0 charges=0 projection_fee_status=confirmed`，测试按期望 `pending=1` 失败。日志：`evidence/qa-stop-completion-race.log`。
- **相关代码**：`internal/relay/speech_runtime.go` 的 `end`/`requestStop`（会话删除后无法区分“从未派发”与“已派发已结束”）、`internal/relay/speech_lifecycle.go` 的 `stopSpeechSynthesis`/`speechStopSettlementFor`。会话结构里的 `finished` 字段被置位但从未被读取，可考虑作为修复落点。
- **建议方向（交研发决定）**：在成功/失败结算提交前保留“已派发且 billed”的会话事实（墓碑或延迟删除），让窗口内的停止结算至少保持 `pending=1`；或让流协程在拿不到守卫时按自身已观察到的回执结算；或让停止端点在此窗口不抢先结算而等待/回读流协程的终态。无论哪种，避免 `billed=true` 的已派发请求以 `pending=0/confirmed` 落账。
- **返工后需重验**：该并发窗口（停止/成功/失败三种顺序）、既有停止/重试/取流/跨租户/计费断言不放宽；随后重新执行固定回归、架构审查与独立 QA。

## 4. 本轮独立执行命令

| 命令 | 结果 |
|---|---|
| `go test -race -count=1 -run 'TestSpeechStream' -v ./internal/relay` | PASS，45.3s（`evidence/qa-go-stream.log`） |
| `go test -count=1 -run 'Speech' ./internal/relay` | PASS，12.6s（`evidence/qa-go-speech.log`） |
| `npx vitest run --config web/vite.config.ts web/tests/speech.test.tsx` | 11/11 PASS，2.59s（`evidence/qa-web-speech.log`） |
| 项目浏览器测试 scope 390/1280/1440 | 三视口 `result=passed`，首播早于终止（`evidence/browser-timelines.md`、截图） |
| `go run ./tests/evidence` | `c1217e7b…`，277 文件，与执行 14 一致（`evidence/qa-source-evidence.json`） |
| TTL 墙钟回拨（生产默认 15s，真实等待 15.5s + 受控上游 + 注入 Store 墙钟回拨 1h） | PASS：`canceled/stream_not_opened`、`pending=running=charges=0`、迟到取流 0 外呼/0 计费、可立即再生成（`evidence/qa-ttl-default-15s.log`） |
| 停后未知用量补录 | PASS：`pending=1`→补录→`pending=0`、1 条 `speech_stopped`、金额 7（`evidence/qa-stopped-reconciliation.log`） |
| 流式空闲超时 | PASS：30.3s 后 504 JSON、`timeout/provider_timeout`、`pending=1`、无音频（`evidence/qa-stream-timeout.log`） |
| 停止/完成并发窗口 | **FAIL**：见 §3（`evidence/qa-stop-completion-race.log`） |

## 5. 证据边界与未验/受限

- **tests/verify 独立重跑受沙箱限制**：本会话内 `go test ./tests/verify` 的 `git init` 在沙箱下被拒（模板/配置锁 `Operation not permitted`），不是产品失败；已保留失败日志 `evidence/qa-tests-verify.log`。宿主执行 14 的 `full-quick` 已包含并覆盖 `go-tests-verify`，且同候选 `source_unchanged=true`，据此复核而不冒充本轮独立通过。
- **无头浏览器无音频输出**：首播证据是 `playing` 事件 + `currentTime>0` + 可解码缓冲 + 上游终止被暂扣到播放确认后，不是“收到首字节”或“下载完成”；跨浏览器仅 Chromium 主路径。
- **真实供应商**：QA 未新增付费外呼；真实结论引用执行 14 的脱敏报告，受控结果未被当作真实能力。
- **研发截图核对**：`speech-before-main-form/result-1280.png` 为 main 基线的同步「生成语音/本次生成 success」；`speech-after-stream-form-1280.png`、`speech-after-generating-1280.png`、`speech-after-completed-{1280,390,1440}.png` 与候选实际页面、场景、主题、视口相符；我在 1280/390/1440 独立采集的截图与之一致，390 的「停止朗读」可见可操作。自动播放/已停止状态未提供静态截图，但由组件用例与真实服务浏览器断言覆盖。
- **未验**：跨浏览器（Safari/Firefox）媒体与自动播放差异；超过 4MiB/20MiB 的超限路径未独立构造（代码有界，非本次主路径）。

## 6. 产物

- 本报告：`docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/report.md`
- 证据目录：`docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/evidence/`（日志、复现测试、脱敏真实报告、独立截图、固定回归摘要与原始日志 sha256）
