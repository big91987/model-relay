# Issue #178 设计方案：支持边生成边播放的流式朗读及停止

- Run：`520bd7d8afccb2c83dce6a50cf97afea`；节点 design；执行 4；日期 2026-12-03
- 基线：main `23fb64177dd790ca5be7a3e7b2cd74172ebc28c9`（第 18 项语音合成已合入 `4fa636b`；当前 schema 9）
- 需求：同目录 `requirements.md`（执行 3；AC-1～AC-10、R1～R12 原样引用，本文不重写验收标准）
- 结论：**Ready for Development**。这是既有语音能力内的局部补齐：不新增进程、供应商、公共音频协议、存储引擎或 schema 演进。同步入口保留且语义不变，正式 `#/speech` 页改为「受理 → 同源渐进音频流 → 停止/终态回读」。没有需要用户裁决的产品边界冲突，不回退需求节点。

## 1. 设计结论

1. **D-1 浏览器传输：同源 chunked `audio/mpeg` + 原生 `<audio>` 渐进播放。** 正式的 `#/speech` 页把 `<audio>` 的 `src` 指向产品自己的流端点（GET，会话 Cookie 鉴权，无 `Content-Length`，每块 `Flush`），浏览器媒体栈在响应结束前自行缓冲并开始播放。不引入 MediaSource/Web Audio：MP3-in-MSE 的编解码与分片边界语义随浏览器而异，而原生渐进媒体的 MP3 播放是长期稳定能力；本仓真实浏览器旅程为 Chromium，原方案可跨浏览器降级为「缓冲中的已到达部分可播」。首播证据用 `playing` 事件/`currentTime` 推进，不用接口返回 200 或收到字节冒充（AC-2，需求 §7 风险）。
2. **D-2 两段式请求：POST 受理 + GET 取流。** `POST /admin/api/speech/syntheses` 新增 `stream=true`：沿用既有授权链、本地校验、确定性候选、字符定价、共享受理、`generation_operations` 幂等声明与 `requests`/`speech_syntheses` 行，返回 `request_id`、`stream_url` 与 `expires_at`；随后 `GET .../syntheses/{id}/stream` 只做一次上游 SSE 调用并向浏览器转发。受理只发生一次（POST），GET 不重复受理。
3. **D-3 输入文本只驻留内存、短时效。** 文本继续不落库、不落日志；POST 受理成功后在 `speechRuntime` 内按 `request_id` 保存规范化输入（TTL 15s、单次消费、绑定创建者），GET 消费后即移除。未在 TTL 内被消费的输入由小型清理协程结算为 `canceled`/`stream_not_opened` 并释放受理名额，保证崩溃/断电后下一次朗读不被残留名额阻塞（AC-3）。
4. **D-4 停止 = 显式端点 + 客户端断开，两者都收敛到唯一终态。** 页面点击停止时先本地 `pause` 并移除 `<audio>` 的 `src`（立即静音、终止读流），同时 `POST .../syntheses/{id}/stop` 作为权威、幂等的停止意图；服务端取消该请求已注册的上游上下文并关闭上游响应体（尽力取消）。浏览器断开（关页、切租户、崩溃）由请求上下文取消触发同一停止结算。并发完成与停止用「仅 `state='started'` 可结算」守卫，只有一个终态（AC-3、R4）。
5. **D-5 MiniMax 流式协议按公开文档冻结。** 上游请求 `stream=true`、`output_format=hex`、`stream_options.exclude_aggregated_audio=true`；逐事件解析 `data.audio`(hex)、`data.status`（1 合成中 / 2 结束）、`base_resp`、终止事件 `extra_info.usage_characters`。即使显式排除了聚合音频，**终止事件里的 `audio` 在已收到分段音频后一律忽略**；只有从未收到任何分段音频时才把终止事件音频当作完整音频（防重复播放/字节翻倍，AC-2）。只有 `data.status=2` 且业务成功才提交完整成功（R2）。
6. **D-6 完整成功才落 BLOB。** 流式音频在内存累积（上限沿用 `speechAudioMaxBytes` 20 MiB），成功终态一次性写 BLOB 并进入既有 24 小时保留；停止/断流/格式错误/超限丢弃部分字节，`audio_state='none'`，不得作为完整结果试听或下载（R8、AC-7）。存储 schema 不变。
7. **D-7 费用按回执、未知不伪装。** 生成中与停止后未取得终止回执时 `usage_characters=NULL`、`fee_status=pending`，页面显示「未知（待回执/待确认）」，不显示 0、不承诺停止免费；取得终止回执（正常完成或停止竞争前已拿到）则按 `extra_info.usage_characters` 与既有字符费率写入 `charge_entries`。已派发上游后停止/中断且无回执的请求保持 `admissions.pending=1`，沿用平台补录；补录门槛从「仅 success」扩到 `success|stopped|upstream_failed`（AC-6、R7）。
8. **D-8 自动播放与重复提交。** `play()` 被拒（`NotAllowedError` 或任一拒绝）时停止自动播放尝试，显示中文提示与显式「开始播放」，媒体元素保留同一 `src` 与已缓冲数据，点击从缓冲继续，不重新请求上游、不新建请求（AC-4、R5）。生成中提交按钮禁用 + `busyRef` 同步防抖；服务端操作标识保证一次用户生成至多一次上游请求。
9. **D-9 页面状态机与资源清理。** 明确定义 `idle/preparing/connecting/generating/blocked/stopping/completed/stopped/failed` 与对应操作；切换租户/Key/模型或离开页面时暂停并移除 `src`（触发服务端取消）、清理监听器/计时器/对象 URL 与旧状态，迟到响应按 epoch 丢弃（AC-3、R3）。
10. **D-10 证据分离。** 受控 MiniMax SSE 上游（显式测试夹具，含延迟首块/延迟终止/断流/非法 hex/非法 MP3/终止缺失/业务失败/取消观察）覆盖首播、停止续接、失败恢复；真实 MiniMax 流式用授权私有引用单独运行并写脱敏 `real-speech-stream.md`，账号/模型不支持时记 Blocked，不用受控结果替代（AC-8）。

## 2. 范围与复用

| 需求差距 | 设计落点 | 复用/改动 |
|---|---|---|
| D-1 无流式请求、无增量播放 | §3 POST `stream=true` + §4 SSE 适配器 + §6 `<audio>` 渐进播放 | 新增流式分支；同步 `Synthesize` 与响应契约保留 |
| D-2 无停止终态 | §3.4 `stop` 端点 + 上下文取消 + 守卫结算 | 复用 `requests` 状态与 `admissions` 释放；新增 `stopped` 状态值（TEXT 列，无约束变更） |
| D-3 无生成中状态/停止控件 | §6 前端状态机 | 复用表单、音色查询、Key 授权、日志跳转；新增停止/重试与费用未知文案 |
| D-4 费用只在完整响应后出现 | §5 投影 `pending` + 补录扩展 | 复用 `ledger_export.go` 的 `feeStatus` 单一规则与 `charge_entries` |
| D-5 自动播放/断流/格式错误未覆盖 | §4.3 分类 + §6.3 回读 + §7 故障矩阵 | 复用错误码词典机制与本地纠正文案 |
| D-6 只有同步真实验证 | §7.4 真实流式私有引用 + 独立 post 组 | 复用 `tests/realprovider` 私有引用与脱敏报告机制 |
| D-7 旅程断言绑定同步响应 | §7.2 旅程改为流式旅程 | 同步语义仍由 Relay 包用例与真实同步用例覆盖，不放宽断言 |

已确认复用、本次不重做：租户/Key/模型/系统音色授权链与凭据边界、`kind=speech` 能力元数据、字符计价与整数微美元、共享受理（calls/RPM/并发/预算）、`generation_operations` 幂等、请求日志/导出/用量、24 小时保留与过期清理、错码词典、React 控制台骨架与 390px 布局、`architecture.json` 模块边界。

## 3. 接口、状态机与归属

### 3.1 路由与契约（均在既有 `/admin/api/speech/` 下，`speechAPI` 分发，不占 `server.mu`）

| 方法与路径 | 用途 | 成功响应 | 主要失败 |
|---|---|---|---|
| `POST /syntheses?tenant=`，体新增 `"stream": true`，头 `Idempotency-Key`、`X-Console-Key-ID` | 授权、校验、受理并返回取流地址 | `200` 投影 + `stream_url="speech/syntheses/{id}/stream"` + `expires_at`；`state="started"`、`usage_characters=null`、`fee_status="pending"`、`audio_state="none"` | 既有 400/401/403/404/409/429/503 |
| 同上，同一操作标识命中既有请求 | 幂等回放，**不返回 `stream_url`、不触发上游** | `200` 既有投影（任意状态） | 输入不同 → `409 idempotency_conflict` |
| `GET /syntheses/{id}/stream` | 一次性取流 | `200 audio/mpeg`，chunked、无 `Content-Length`、`X-Request-ID` | 无会话 401；不可见 404；已终态/已取流/输入过期 409/410 `stream_unavailable`（JSON） |
| `GET /syntheses/{id}` | 终态与费用回读 | `200` 投影 + `error_code` | 不可见 404 |
| `POST /syntheses/{id}/stop` | 幂等停止 | `200` 投影（`stopped` 或既有终态） | 不可见 404；非流式请求 409 `stream_unavailable` |
| 既有 `GET .../audio`、`POST .../reconciliation`、同步 `POST /syntheses`（`stream=false`） | 保留 | 语义不变 | 语义不变 |

- `stream_url` 只含产品路径与 `request_id`（非秘密），不含文本、租户、上游地址或厂商链接；页面经共享 `ApiClient.url` 补 `/admin/api/` 前缀。
- 流响应在**首段音频就绪后才写头**：此前的失败（校验、授权、上游 HTTP/业务错误、非法响应）一律 JSON，避免把错误当音频播放（AC-5）。首段之后失败只能结束流，原因由 `GET /syntheses/{id}` 的 `state`/`error_code` 回读呈现。
- 流端点不宣告 `Accept-Ranges`、忽略 `Range`；浏览器重复请求同一流地址时因子单次消费返回 409/410 JSON，页面按失败回读处理，不产生第二条上游流。

### 3.2 状态与唯一终态

- 请求状态沿用 `requests.state`（TEXT，无 CHECK）：`started → success | stopped | upstream_failed | timeout | canceled`；新增 `stopped`（用户停止/连接断开）与用 `error_code='stream_not_opened'` 表达的未取流取消。
- 结算守卫：`settleSpeechSynthesis`（成功/失败）与新增的停止结算都执行 `UPDATE requests SET ... WHERE id=? AND state='started'`；影响 0 行返回 `errSettlementLost`，调用方丢弃本路径结果，不写 BLOB、不写计费、不覆盖已终态。**一条请求最多一个终态与至多一个计费条目**（停止与完成竞争、重复停止、迟到片段）。
- 生成中停止且无回执：`state='stopped'`、`error_code='stream_stopped'`、`audio_state='none'`、`admissions.running=0` 且 `pending=1`（未知费用待补录）。停止发生在取流会话建立前（尚未进入上游调用路径）：`pending=0`（确未触达上游）。
- 终止缺失/中途断流/非法 SSE/非法 hex/非 MP3/超限/上游超时：`state='upstream_failed'` 或 `timeout`，`error_code` 为对应分类码，部分音频丢弃；已派发且无回执时 `pending=1`，业务拒绝（`base_resp≠0` 或 HTTP 4xx/5xx，未建立 SSE 体）`pending=0`。
- 取流前 TTL 过期：`state='canceled'`、`error_code='stream_not_opened'`、`pending=0`。
- 进程重启中断：沿用既有启动扫描 `started → process_interrupted` 并释放受理（不产生成功音频、不重复计费）；不新增迁移。

### 3.3 幂等、回放与重复提交

- 指纹沿用 `speechOperationFingerprint`，流式分支加固定命名空间前缀（如 `speech.stream:`），与同步请求互不混用；同一 Key + 操作标识 + 同一指纹的重复 POST 返回既有请求投影且不返回 `stream_url`，因此**不会开启第二条上游流**（R2、AC-4）。
- 页面在一次明确的 POST 响应后清除当前操作标识；下一次用户生成（含失败后重试）使用新 UUID。网络层未得到明确响应时仍以同一标识安全读回，不自动重试写。
- 双点提交由按钮禁用 + `busyRef` 抑制，并由服务端幂等兜底；连续停止由 `stopping` 状态 + `stop` 端点幂等兜底。

### 3.4 授权与可见性

- POST 受理复用 `speechAuthorizedModel`：租户角色、Key 生命周期/指派、模型 `kind=speech`、双层授权、确定性候选、字符价格全部在触达上游前复核；非法场景上游命中数为 0（AC-1）。
- 实时取流绑定**创建者用户**（内存输入只对创建者可取），并在取流前复核请求租户可见性；终态回读、停止与既有音频端点沿用 `requestLedgerTenant`/`resolveReportVisibility`/`requestLedgerVisible`，他租户/不可见统一 404、不泄漏存在性（AC-7）。实时流不是保留期回听入口：回听/下载走既有 `/audio`（BLOB，Ledger 可见性）。
- 上游凭据、上游地址、trace/厂商链接不进入投影、流响应头、错误或页面；文本与音频不写日志/URL/浏览器存储。

### 3.5 运行时归属

- `speech_runtime.go` 的 `speechRuntime` 增加 `streams speechStreamRuntime`，作为**唯一**可变运行时所有者：待取流输入表（`request_id → 规范化输入 + 创建者 + 过期时间`，上限 256，插入时清理过期）与活动会话表（`request_id → cancel + 最近回执用量 + 派发标记`）。二者都在组件内加锁，不外泄到 `Server` 字段。
- `speech_worker.go`（或同角色兄弟文件）增加取流过期清理循环，节奏与启停契约照既有 `speechRetentionWorker`：默认 5s，`Config.SpeechStreamInterval` 仅供测试注入；`cmd/model-relay/main.go` 在 `StartSpeechRetention` 旁注册启动与 `defer` 停止。只处理未被消费的输入，结算 `canceled/stream_not_opened`。

## 4. MiniMax 流式适配器

### 4.1 请求

- 在 `speech_provider.go` 的 `speechProvider` 接口增加 `SynthesizeStream(ctx, input, emit func(delta []byte) error) (speechSynthesisResult, error)`；`minimaxSpeech` 为唯一实现，仍是所有 wire 细节的所有者（API/账务只看到类型化结果）。
- 请求体：`model`、`text`、`voice_setting`、`audio_setting`（mp3/32000/128000/mono）与同步一致，另加 `stream:true`、`output_format:"hex"`、`stream_options:{"exclude_aggregated_audio":true}`；请求头 `Accept: text/event-stream`、`Accept-Encoding: identity`、既有 Bearer/User-Agent。
- 超时与取消：整体上限 `speechStreamTimeout=5m`；事件级空闲上限 `speechStreamIdleTimeout=30s`（读协程 + 事件通道 + 定时器，超时取消上游并关闭响应体）；客户端连接断开/停止端点的取消经 `request.Context()` 传播到上游 `http.Client.Do`，即尽力取消。单事件上限 4 MiB，累积音频沿用 20 MiB 上限（超限分类 `speech_audio_too_large`）。

### 4.2 SSE 解析

- 先判 HTTP 状态与非 2xx 错误体；要求 `Content-Type` 为 `text/event-stream`；200 但为 JSON 时按 `base_resp` 分类（业务错误 → 既有 provider 码；无业务错误 → `provider_stream_invalid`）。
- 按 SSE 规范读 `data:` 行（忽略注释/`event:`/`id:`/`retry:`，空行分发，多行 data 以换行拼接），逐事件 JSON 解码 `base_resp`、`data.audio/status`、`trace_id`、`extra_info.usage_characters`。
- `base_resp.status_code≠0` → 按 `speechProviderCode` 分类；`data.status==1` → hex 解码、首段做 `speechMP3` 结构校验后 `emit`；`data.status==2` → 终止：记录 `usage_characters`（可缺省）、`trace_id`，忽略其聚合 `audio`（除“此前从未收到任何音频”的兼容分支）；其他 `status` → `provider_stream_invalid`；EOF 无终止 → `provider_stream_incomplete`。
- 终止聚合不造成重复：实现同时使用 `exclude_aggregated_audio=true` 与终止音频忽略，双重保证。

### 4.3 失败分类与「是否可能已计费」

- 新增 `speechProviderFailure.Billed bool`：仅在 SSE 响应体已建立（HTTP 2xx + `text/event-stream` 已读头）或已开始转发音频后置真。生命周期据此决定停止/失败是否 `pending=1`。
- 传输错误沿用 `speechTransportFailure`（超时/不可用）；客户端上下文取消返回 `context.Canceled`，生命周期按停止而非上游失败处理。
- 产品码与纠正：保留 `provider_audio_invalid`、`provider_timeout`、`provider_unavailable`、`provider_auth_failed`、`provider_rate_limited`、`provider_balance_insufficient`、`provider_content_rejected`、`provider_invalid_params`；新增 `provider_stream_invalid`、`provider_stream_incomplete`、`speech_audio_too_large`、`stream_stopped`、`stream_not_opened`、`stream_unavailable`。同步路径行为不变；`provider_audio_invalid` 的字典文案去掉“本次未计费”的绝对承诺，改为“以调用日志回执为准”。

## 5. 存储、账务与保留

### 5.1 无 schema 变更

- 不新增表/列：`requests.stream` 置 1（流式），`requests.state` 可写 `stopped`（TEXT 无 CHECK），`speech_syntheses.audio_state` 只用既有 `none/ready/expired`。schema 仍为 9，新装/升级/备份/恢复契约不变（AC-9）。

### 5.2 结算操作（全部在 `speech_store.go`）

- `admitSpeechSynthesis` 增加流式模式参数：写 `requests.stream`，使用流式指纹命名空间；其余受理、预留、幂等、回读逻辑不变。
- `settleSpeechSynthesis`/`writeSpeechSuccess`/`writeSpeechFailure` 改为**守卫结算**（`WHERE state='started'`）；成功写 BLOB/用量/计费/释放受理，失败丢弃音频并按 §3.2 设置 pending，零行则返回 `errSettlementLost`。
- 新增 `settleSpeechStop`：守卫更新 `stopped`，写 `speech_syntheses`（无音频、trace、`completed_at`）、按是否已有回执用量决定计费条目与 `pending`，释放 `running`。
- 新增 `abandonSpeechStream`（TTL 未取流）：守卫 `started → canceled`，释放受理，无音频无计费。
- 新增 `loadSpeechSynthesis`（终态回读）：复用请求租户解析与账本可见性，返回投影 + `error_code`；不改写账本。

### 5.3 费用投影、补录与日志一致性

- `speechExistingProjection` 的 `fee_status` 改为调用 `ledger_export.go` 的 `feeStatus(...)`（同事务读取 `admissions.running/pending/fee_reserved` 与 `charge_entries`），使页面、导出与用量合计使用同一分类；`started/running/pending` → `pending`，否则 `confirmed`。流式生成中必然 `pending`，成功有回执 `confirmed`，停止无回执 `pending`。
- `speechProjection` 增加 `error_code`；`usage_unit='characters'`、Token 列不适用、金额为十进制微美元字符串的既有契约不变。
- 补录：`speechReconciliationFacts` 与门禁改为 `pending>0` 且 `state ∈ {success, stopped, upstream_failed}`；`writeSpeechReconciliation` 复用既有写入。控制台调用日志详情的「补录字符用量」条件从 `state==='success' && usage==null` 放宽为 `pending>0 && usage==null`（`web/src/features/editors.tsx`），使停止/中断的未知用量可被平台补录。
- 计费条目 `reason`：正常完成 `speech`，停止 `speech_stopped`，补录 `speech_reconciliation`；`evidence` 记录 `provider_usage_characters`。账本口径与既有字符列一致，不产生 token 计费（AC-6）。

### 5.4 保留、重启与删除

- 只有完整成功写 `audio` BLOB 与 `retained_until`；保留清理 worker、读时过期、`audio_state='expired'`、账务元数据保留全部沿用（AC-7）。
- 进程重启：未完成流式请求由既有启动扫描记为 `process_interrupted` 并释放受理（不产生音频/重复计费）；若优雅停机使处理器先结算，则可能是 `stopped`。两者都如实标为中断，不伪造成功。
- 部分音频不落库，内存缓冲在结算/退出时释放。

## 6. 前端（`web/src/features/speech.tsx`，可拆 `speech-stream.ts` 承载媒体状态机）

### 6.1 状态机

`idle → preparing（POST） → connecting（已受理/媒体加载中） → generating（首播后） → completed | stopped | failed`；`generating/connecting` 可进入 `blocked`（自动播放被拒）或 `stopping`。提交按钮仅在 `idle/completed/stopped/failed` 可用；停止按钮仅在 `connecting/generating/blocked` 可用；`stopping` 后禁用停止。任一阶段都显示当前状态、请求标识（受理后）、音色与费用状态。

### 6.2 媒体生命周期

- 受理成功后设置 `<audio data-speech-audio data-speech-stream="1" preload="auto" src={streamUrl}>` 并显式 `play()`。`playing`/首个 `currentTime>0` 的 `timeupdate` 置 `generating`；`error` 事件触发终态回读并在服务端仍 `started` 时调用停止（本地播放失败也取消上游）；`pause` 由用户经原生控件触发时不改变服务端请求。
- `play()` 拒绝：置 `blocked`，显示「浏览器已阻止自动播放：点击“开始播放”继续（音频已缓冲，不会重新生成）」与 `[data-speech-autoplay]` 按钮；按钮再次 `play()`，不新建请求、不改 `src`。
- 停止：先 `pause()`、移除 `src`、`load()`（立即静音并断流），再调用 `stop` 端点；以响应投影更新为 `stopped`，显示「已停止」、费用已知/未知、以及「停止会尽力取消上游，但不保证供应商停止计费；费用以调用日志回执为准」。
- 完成：同一元素保留已播放的缓冲，不立即换源（避免重头播放）；结果卡提供「从头试听」（把同一元素切到既有 `/audio` 端点）与「下载 MP3」（既有 `/audio?download=1`）。

### 6.3 终态回读

- `connecting/generating/blocked` 期间每 2s 读取 `GET speech/syntheses/{id}`：`success` → 显示字符/费用/保留至/日志入口；`stopped/failed/timeout` → 显示对应原因与纠正方向；持续 `started` 则继续；连续失败显示「状态未知，请在调用日志核对」。
- 停止端点响应即权威终态，不再轮询。生成中的费用与用量显示「未知（待上游回执）」；停止后无回执显示「未知（待确认）」，不显示 0。

### 6.4 清理与作用域

- 切换租户/Key/模型或卸载：暂停并移除 `src`（媒体请求中止 → 服务端上下文取消并结算停止）、清理监听器/轮询计时器/对象 URL、清空旧结果与操作标识；迟到响应按 epoch/`voiceEpoch` 丢弃。租户切换会让共享 `ApiClient.bumpEpoch` 中止在途 JSON 请求，因此清理不依赖停止端点的 POST 成功，媒体断流是兜底。
- 文本、音频、请求标识不写 URL/localStorage/sessionStorage；页面不接触密钥。

## 7. 验证设计（实际用例与执行留给研发，独立 QA 复核）

### 7.1 受控 Relay 用例（`internal/relay/speech_stream_test.go`，归入既有 `go-relay` 组）

- 真实 loopback 服务（`net.Listen` + `http.Serve`，沿用 `crash_test.go` 模式）：受控上游以 SSE 先发首块、延迟终止，客户端逐块读取；断言首个音频字节早于终止写出、字节等于非终止分块拼接（无聚合重复）。
- 停止：`stop` 端点 + 客户端断开两路径都观察到上游 `request.Context().Done()`；结算 `stopped`、无 BLOB、受理释放、`pending` 按回执/派发；停止后立即再生成成功；重复停止幂等；停止与终止并发（两种顺序）只有一个终态、至多一个计费条目、上游命中 1。
- 故障矩阵：首块前断连、播放中断连、非法 SSE/JSON、非法 hex、非 MP3 首字节、终止缺失、`data.status≠2`、`base_resp≠0`、HTTP 5xx、超时、超限；断言可区分码/状态、无成功音频、费用不伪装、可再次生成。
- 幂等回放不开启第二条上游；TTL 未取流结算并释放名额；取流/停止/回读的跨租户拒绝；重启中断；授权与定价门禁上游命中 0；同步路径回归不变。
- 架构契约测试扩展：`speechRuntime` 持有 `streams`；新增流式文件无存储 SQL；结算守卫与单终态的所有权；`fee_status` 复用 `feeStatus`。

### 7.2 受控真实服务浏览器旅程（`tests/browser/console.mjs` 的 `console-real-go-ui` 语音阶段）

- 受控夹具（显式测试上游）支持 `/v1/t2a_v2` 的 `stream:true`：真实可解码的短静音 MP3（自生成、base64 常量，按帧重复），分两块发送并延迟终止；记录首块/终止的 epoch 毫秒与取消计数，经 `/test/facts` 暴露；新增 `/test/speech-stream-mode` 切换正常/长延迟/截断/非法 hex。
- 旅程：提交 → 等待 `[data-speech-audio]` 的 `playing`/`currentTime>0`，记录 `t_first_play=Date.now()`；结束后与夹具 `terminal_ms` 比较并断言 `t_first_play < terminal_ms`，同时断言首播时页面仍显示生成中；完成后断言请求标识、字符/费用、下载与日志一致；停止→立即再生成；截断/拒绝失败恢复；双点提交只产生一次上游合成；390px/1280/1440 停止与再生成可见可操作。
- 自动播放拒绝用注入脚本让首次 `play()` 以 `NotAllowedError` 拒绝，断言提示、显式播放成功且无额外 POST/上游命中；注明无头浏览器无音频输出，`playing`/`currentTime` 只是代理指标（AC-2/AC-4 的局限说明）。
- 既有同步响应断言改为流式断言；同步语义由 Relay 用例与真实同步用例继续覆盖，不放宽。

### 7.3 React 组件用例（`web/tests/speech.test.tsx`）

- 状态机与文案：生成中费用未知、停止后待确认、失败原因与纠正、重试使用新操作标识；自动播放拒绝（桩 `HTMLMediaElement.prototype.play`）→ 提示 → 显式播放不新建请求；双点提交一次 POST；停止双点一次 stop；切换 Key/租户/卸载清理媒体与轮询。
- 保留既有断言意图：Key/模型过滤、字符计数、跨租户与失效选择丢弃、音色失败恢复。

### 7.4 真实 MiniMax 流式私有引用（`tests/realprovider`）

- 新增 `TestRealProviderSpeechStreamPrivateReference`：读同一私有引用（`REALPROVIDER_SPEECH_ENV_FILE` / 默认 `test-results/private/minimax-tts.env`），一次短文本 `stream=true` 经产品流端点；报告 `real-speech-stream.md` 记录模型、音色、字符数、是否观察到增量分块与终止状态、耗时、字节数、用量/费用与账本一致性；不记录文本、音频、凭据、上游原始响应或本机路径。
- `tests/change-rules.json` 新增独立 post 组 `real-speech-stream-private`（`requires_env` 同文件，`report_env=REALPROVIDER_SPEECH_STREAM_REPORT`，`report_name=real-speech-stream.md`），与同步组独立判定；无配置 `not_run/private_config_absent`，受控失败不启动。
- Blocked 判定：上游对 `stream=true` 返回业务拒绝（`base_resp≠0`/HTTP 4xx/5xx，未建立 SSE 体）或账号/模型不支持时写 Blocked 报告并 `t.Skip`（不失败）；已建立 SSE 体后的协议/传输失败记 Failed（退出非 0）。两类都在报告中标注，不互相替代。

### 7.5 AC → 证据映射

| 原 AC | 主要证据 |
|---|---|
| AC-1 正式入口与授权边界 | Relay 授权/定价矩阵（上游命中 0）；浏览器旅程授权视图与脱敏断言 |
| AC-2 边生成边播放与首播时序 | Relay 首块/终止时序与字节拼接；浏览器 `t_first_play < terminal_ms`、播放进度、完整字节下载 |
| AC-3 停止、资源清理与立即续接 | 取消/命中计数、并发竞争、重复停止、浏览器停止→再生成双视口 |
| AC-4 自动播放限制与重复提交 | 组件播放拒绝桩、浏览器显式播放无额外请求、双点上游命中 1 |
| AC-5 断流、格式错误与失败恢复 | Relay 故障矩阵与内容类型；浏览器失败→重试 |
| AC-6 费用、用量与日志一致性 | 字符/费率/pending/补录用例；页面与日志/账本金额对比 |
| AC-7 租户隔离、隐私与保留 | 跨租户流/回读/停止、过期与重启、日志/存储脱敏 |
| AC-8 真实与受控证据分离 | 受控回执与时间戳、`real-speech-stream.md` 或 Blocked |
| AC-9 相邻行为与数据安全不回归 | 选测相邻分组、同步语音、升级/恢复/重启、账本口径 |
| AC-10 固定增量、架构审查与独立 QA | `make verify-change` 回执、架构审查、独立 QA、PR 证据中的阶段/返工记录 |

### 7.6 设计引入的验证风险（交研发）

- 无头 Chromium 可能无音频设备：以 `playing`/`currentTime` 为代理并在证据中注明；不能以收到字节替代播放证据。
- 媒体元素可能先发 `Range` 探测或断线重取：流端点忽略 `Range` 且单次消费，重复取流按 `stream_unavailable` 处理；浏览器旅程验证 Chromium 主路径。
- 自动播放策略因浏览器而异：旅程覆盖「允许」与「显式播放」两径，组件用桩固定拒绝分支。
- 客户端暂停/自动播放被拒造成的背压：写超时 120s 将按停止结算；短/中文本通常已完整缓冲，长文本不承诺未开始播放时完整生成，证据需说明。
- 300s 上限与 20 MiB 上限：超限按 `timeout`/`speech_audio_too_large` 失败并保持费用未知，不静默截断。

## 8. 架构边界与选测

- **模块归属不变**：全部 Go 改动仍在 `internal/relay`（`architecture.json` 的 `relay` 模块，allow 为空）；前端仍在 `web/src/features/**`（`console-features`，只依赖 `console-shared`）；共享错误词典/状态标签在 `web/src/shared/**`（`console-shared`，不反向依赖）。不新增包、进程、存储或跨模块 allow 边，**`architecture.json` 无需更新**（已核对：`source_roots` 覆盖 `cmd/internal/web`，模块路径与当前目录一致）。
- **职责落点**：`speech_provider.go` 只做 wire；`speech_lifecycle.go` 只排序授权、单次上游调用与结果映射；`speech_store.go` 独占运行期 SQL 与操作级原子结算；`speech_runtime.go` 独占内存输入/会话与清理协程；`speech_policy.go` 只放冻结规则（超时/上限/失败分类/可补录状态）；`speech_accounting.go` 只做金额与投影；`speech_api.go` 只做传输。扩展既有契约测试钉死这些边界。
- **网关生命周期复核**：语音非路由能力，与视频一样自持请求生命周期（单次尝试、无自动重试、停止/超时即取消、仅 `data.status=2` 提交完整输出）；共享受理、幂等与可见性仍由 `accounting.go`/`ledger_export.go` 单一所有者提供，不复制限额或账本规则。
- **固定增量影响面**：`internal/relay/*.go` → `go-relay` + `browser-console-quick`；`web/src/features/**` → `node-react-components` + `browser-console-one-width`；`web/tests/**` → `node-react-components`；`web/src/shared/**` → `node-react-components` + `browser-console-quick`；`tests/browser/*.mjs` → `browser-console-quick` + `node-frontend`；`tests/realprovider/**` → `go-tests-realprovider`；`tests/change-rules.json`/`tests/README.md` 与 `cmd/**` 按既有 toolchain 规则触发 `full-quick`。新用例放进上述既有分组，不新增选测规则（仅新增真实 post 组）。
- **需同步更新的共享字典/文案**：`web/src/shared/error-codes.ts` 登记 §4.3 的全部新码；`web/src/shared/format.ts` 的请求状态标签增加 `stopped: '已停止'`；`tests/errorcodes/main.go` 的 `returnCodeIndex` 登记新增的返回错误码函数（若涉及），保持词典门禁有效。
- **需同步更新的文档**：`docs/engineering/console-architecture.md` §7 语音段落（流式端点、模块归属、内存输入/会话、停止与媒体传输）；`tests/README.md` 私有真实用例章节（新增流式 post 组与 Blocked 规则）。`architecture.json` 不变。

## 9. 风险与开放项

- MiniMax 账号/模型是否支持流式尚未验证：由真实私有引用单独运行，缺失或不支持如实 Blocked；受控夹具只证明产品协议与时序。
- 跨浏览器媒体行为（Safari/Firefox 的范围请求、自动播放策略）本次只以 Chromium 旅程为验收主路径，其余浏览器记录已知限制与降级说明。
- 已派发后停止但上游已生成/计费的字符数无法在无回执时获知：按 `pending` 待补录，不承诺免费、不以 0 冒充。
- “停止”的权威语义是尽力取消与本地立即停止，不保证供应商停止生成或退款；页面文案固定表达该边界。
