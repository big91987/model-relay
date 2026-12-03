# 分类分支诊断（伪造端点，非真实供应商证据）

目的：验证“`provider_unavailable` 不得单独记为外部 Blocked”。使用显式伪造的私有文件：

```
MINIMAX_API_KEY=classification-diagnostic-not-a-secret
MINIMAX_API_BASE=https://8.8.8.8
MINIMAX_SPEECH_MODEL=speech-2.8-hd
```

该端点不是 MiniMax，未发送 HTTP 请求与凭据，不产生供应商计费。运行结果：

```
=== RUN   TestRealProviderSpeechPrivateReference
    realprovider_test.go:1423: real speech verification failed at system_voice; report contains the desensitized reason
--- FAIL: TestRealProviderSpeechPrivateReference (0.27s)
sync_exit=1

=== RUN   TestRealProviderSpeechStreamPrivateReference
    realprovider_test.go:1673: real streamed speech verification failed at system_voice (code=provider_unavailable)
--- FAIL: TestRealProviderSpeechStreamPrivateReference (0.28s)
stream_exit=1
```

同步报告（脱敏）：

```
## 系统音色：失败

- 阶段：get_voice
- 产品错误码：provider_unavailable
- 处置：停止，未进行合成调用与重试
- 传输探测：未运行
- 说明：该码同时覆盖供应商 HTTP 5xx、传输失败与凭据装配失败；缺少“无供应商 HTTP 响应”的传输证据，按真实失败记录

- 总结论：实际失败，已停止；阶段=system_voice
```

流式报告（脱敏）：

```
## system_voice：失败

- 阶段：system_voice
- 产品错误码：provider_unavailable
- HTTP 状态：502
- 传输探测：未运行
- 说明：该码同时覆盖供应商 HTTP 5xx、传输失败与凭据装配失败；缺少“无供应商 HTTP 响应”的传输证据，按真实失败记录
- 处置：未取得音频字节；不重试

- 总结论：实际失败，已停止
```

结论：`provider_unavailable` 在修复后保持 Failed（exit 1），不会被写成 Blocked。真正的外部 Blocked 需要 `provider_timeout` + 直连探测失败，由 `TestSpeechProviderFailureClassification` 固定，端到端在宿主固定回归中验证。
