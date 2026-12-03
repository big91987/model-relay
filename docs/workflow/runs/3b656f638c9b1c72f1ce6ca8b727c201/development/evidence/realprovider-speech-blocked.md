# 真实供应商语音核验（Issue #174）

- 执行时间：2026-12-02T22:24:33Z
- 结论：**Blocked — 真实供应商部分未验证**
- 缺少的受支持私有配置：PROVIDER_SPEECH_BASE_URL, PROVIDER_SPEECH_TOKEN, PROVIDER_SPEECH_MODEL
- 说明：受控 MiniMax 夹具只证明产品协议处理；真实 T2A v2/get_voice 授权、系统音色、模型名、额度与供应商计费未验证。获授权凭据经上述环境变量注入后本核验可完整执行。
