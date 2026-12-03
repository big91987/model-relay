# 私有真实语音组失败：最小复现、证据分级与分类修复

执行：development 执行 7（2026-12-03）；候选同执行 6/5。真实供应商调用未成功，未取得供应商响应，不构成账号/模型或产品行为结论。修复只改私有真实用例的证据分类与门禁回执，不改产品代码或受控断言。

## 1. 首个失败与已有证据（未重复付费外呼）

自动化回归执行 6 的回执（`test-results/verification/20261203T125339Z-4189811167`，原样保留）：

```
=== RUN   TestRealProviderSpeechPrivateReference
    realprovider_test.go:1410: real speech verification failed at system_voice; report contains the desensitized reason
--- FAIL: TestRealProviderSpeechPrivateReference (6.58s)
REAL_SPEECH status=failed exit=1 config_source=workspace report=real-speech.md
REAL_SPEECH_STREAM status=not_run reason=controlled_regression_failed
```

脱敏报告：DNS 解析成功；阶段 `get_voice`；产品码 `provider_timeout`；未发起合成；用例总耗时 6.58 s。

`provider_timeout` 只来自传输超时（拨号 / TLS / 响应头 / 上下文），不会由供应商 HTTP 5xx 或凭据装配产生。产品上游 Transport 显式 `Proxy: nil`，`Policy.Dial` 先本地解析并校验公网 IP，再以 5 s 拨号，`TLSHandshakeTimeout` 同为 5 s；6.58 s 与“拨号/TLS 未在 5 s 上限内完成”一致。

### 1.1 宿主直连实测（2026-12-03 21:19:20 CST，运行 8797 的本机）

同一台宿主在不使用代理的情况下直连 MiniMax 同一公开域名首页（`curl --noproxy "*" --proto "=https"`，无鉴权、无产品/付费 API）：

```
HTTP 404；DNS 0.275 s、TCP 建立 0.751 s、TLS 完成 3.535 s、总耗时 5.273 s
```

因此**撤回**“固定回归宿主只有代理出口”的推断：该宿主当时能够直连建立传输并收到 HTTP 响应。研发沙箱直连 DNS 失败只是本会话的限制，不能代表宿主。

但首页成功也不能证明 21:13 的 `get_voice` 或流式调用成功：当时的产品失败仍是传输超时；实测 TLS 3.535 s 与产品 5 s 的 TLS 上限余量很小，负载或瞬时抖动即可越界。它既不能证明存在硬性外部阻断，也不能证明供应商 API 可用。判定必须回到固定入口当次的回执与同次传输探测。

## 2. 为什么不能用错误码单独判 Blocked

`provider_unavailable` 在本产品中被多处复用，单看该码不能证明“没有供应商响应”：

| 来源 | 代码位置 | 语义 |
|---|---|---|
| 供应商实际返回 5xx | `speechHTTPCode`（`speech_policy.go`） | 已收到供应商 HTTP 响应 |
| 传输失败（非超时） | `speechTransportFailure`（`speech_provider.go`） | 无供应商 HTTP 响应 |
| 凭据装配失败 | `speech_voices.go` / `speech_lifecycle.go` | 未发起网络调用 |
| 通用 provider 调用失败 | `speech_lifecycle.go` | 可能是候选自身失败 |

因此执行 7 首版把 `provider_unavailable` 当作“无供应商响应”是过粗的：它会把真实 5xx、凭据装配或候选回归误记为外部 Blocked。执行 7 复核后改为“只有传输证据支持时才 Blocked”。

## 3. 修复后的分类规则

新增 `speechReachability` 与 `probeSpeechReachability`：测试进程从同一宿主做直连探测，只完成 DNS → TCP → TLS 握手，**不发送 HTTP 请求，也不发送凭据**，每段 5 s 上限；探测只记录阶段、类别与耗时，不记录主机、地址或载荷。

`classifySpeechPreResponse(code, reach)`：

- `provider_timeout` **且** 探测未完成（`stage=dns|dial|tls`）→ **Blocked**（外部不可达）：有实际传输证据表明供应商 HTTP 响应不可能到达。
- `provider_timeout` 且探测成功（`stage=ok`）→ **Failed**：传输可达，产品仍超时，按真实失败记录。
- `provider_unavailable`（任何探测结果）→ **Failed**：该码无法区分供应商 5xx、传输失败、凭据装配与候选失败；报告逐项写明歧义。
- `invalid_destination`、`provider_voice_invalid` 等 → **Failed**。
- 账号/模型业务拒绝（`provider_auth_failed` 等，仅流式用例按设计）→ **Blocked（账号/模型不支持）**，不变。

同步真实用例保留主干的失败断言：除“`provider_timeout` + 探测失败”这一有证据的外部不可达外，任何非 200 仍在 `system_voice` 失败。流式用例同样区分 `system_voice` / `stream_acceptance` / `stream_open` 三个建体前阶段；已建立流式响应体后的协议/传输失败仍为 Failed。

## 4. 门禁回执区分 Failed / Blocked / Passed

Blocked 用例仍 `exit=0`（没有受控断言失败），但会向 stdout 打印一行：

```
REALPROVIDER_STATUS=blocked stage=<stage> code=<code> reachability=<dns|dial|tls|not_run>
```

`tests/verify/change.go` 将该命令的回执 `post_groups[].status` 记为 `blocked`，不再与 `ran` 混同；非零退出仍为 `failed`（marker 不能覆盖失败）。报告文件仍写明 `结论：Blocked（外部不可达，未验证）` 或 `Blocked（账号/模型不支持，未验证）`，不会把 Skip/exit 0 写成真实联调成功。

## 5. 本地验证（不触达真实供应商）

- `TestSpeechProviderFailureClassification`：固定上述分类表（timeout+探测失败=blocked；timeout+可达=failed；无探测=failed；`provider_unavailable`=failed；策略/解析失败=failed）。
- `TestChangePostGroupBlockedReceipt`：marker→`status=blocked/exit=0`；marker+非零退出→`status=failed/exit=1`。
- 受控分类夹具（`https://8.8.8.8`，假键，不发送 HTTP 请求，**不是真实调用结果**）：产品返回 `provider_unavailable`，新规则记 **Failed**（exit 1），报告写明“该码同时覆盖 5xx/传输/凭据装配，缺少无响应证据”。这证明歧义码不再被当成外部不可达。输出见 `realprovider-classification-diagnostic.md`。
- 本研发沙箱无法构造 `provider_timeout` + 探测失败（直连一律 EPERM，得到 `provider_unavailable`）；该端到端分支由下一次固定回归在宿主用当次探测判定。

## 6. 仍未验证与下一步

- 真实 MiniMax 系统音色、同步合成与 `stream=true` 增量音频**均未验证**：没有供应商响应、没有合成受理、没有计费回执。
- 21:19 宿主直连首页成功（TLS 3.535 s）说明硬性外部阻断不成立，但也**不能**证明 21:13 的 `get_voice` 或流式调用成功；产品当次失败仍是 5 s 上限内的传输超时，属于“无供应商 HTTP 响应”的传输层失败，可能是瞬时抖动或 timeout 余量过小。
- 下一次固定回归应原样重跑：若产品真实调用成功，报告记录真实结果；若仍 `provider_timeout` 且同次探测失败 → `status=blocked`；若仍超时但同次探测成功 → **Failed**（不得记 Blocked），届时再评估是否为产品/传输超时余量问题（需要证据，不在本次预先修改产品 timeout）。
- 本次未对真实供应商发起新的付费外呼，未改真实调用预算，原回执保留。
