# 真实供应商文字设计音色核验（Issue #184）

- 执行时间：2026-12-04（development 执行 5）
- 结论：**Blocked — Not Run / 未验证**
- 模式：真实 Go 产品处理器（进程内）+ 隔离临时 SQLite；本节点没有授权私有配置，也没有向 MiniMax 发起任何设计、查询、删除或合成请求。
- 私有配置缺失：`REALPROVIDER_SPEECH_DESIGN_ENV_FILE`（需要 `MINIMAX_API_BASE`、`MINIMAX_API_KEY`，可选 `MINIMAX_SPEECH_MODEL`、`MINIMAX_DESIGN_PROMPT`、`MINIMAX_DESIGN_PREVIEW_TEXT`、`MINIMAX_DESIGN_SYNTH_TEXT`、`MINIMAX_DESIGN_DELETE`）。
- 本地执行 `go test -count=1 ./tests/realprovider -run TestRealProviderSpeechDesignPrivateReference`：输出 Blocked 报告并 `SKIP`（缺少 `MINIMAX_API_BASE`, `MINIMAX_API_KEY`），未进入只读预检，更未发起付费请求。
- 受控夹具（`internal/relay/speech_design_test.go`、`tests/browser/console.go` 的 `/v1/voice_design`、`get_voice(voice_type=voice_generation)`、`delete_voice(voice_type=voice_generation)`）只证明产品协议、状态、试听解码、选定、合成与删除三态，**不冒充**真实账号/模型能力。

## 未验证项

- 当前 MiniMax 账号是否开通 `voice_design`、所选模型是否支持该接口。
- 真实费率与计费口径；真实 `usage_characters`/`trace_id`/`base_resp` 字段形状。
- `trial_audio` 的实际音频容器与大小；真实账号下试听能否被产品端点取回与播放。
- `delete_voice(voice_type=voice_generation)` 的“未找到”语义与实际删除结果。
- 设计音色是否可用于流式/后台长文本（本期按未验证组合禁用，服务端在触达上游前拒绝）。

## 需要宿主/授权环境执行

1. 提供上述私有 env 文件后运行 `real-speech-design-private` 组；报告写入 `REALPROVIDER_SPEECH_DESIGN_REPORT`（默认报告名 `real-speech-design.md`）。
2. 流程：只读 `get_voice(voice_type=voice_generation)` 核对账号/模型能力 → 真实描述与 ≤500 字符试听文本设计 → 轮询终态 → 产品内试听并记录字节 → 显式选定 → 用同一 `voice_id` 合成一段不同文本 →（授权允许时）删除并核对不可复用。
3. 报告只允许脱敏模型、描述/试听长度（不附原文）、脱敏 `voice_id`、设计与合成请求标识/状态/字符用量/费用或未知、耗时、试听字节数与可取回状态、删除结果；不得包含凭据、原文、十六进制或本机路径。
