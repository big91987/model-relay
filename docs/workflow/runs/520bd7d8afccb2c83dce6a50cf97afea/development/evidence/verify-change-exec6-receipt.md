# 固定增量回归回执（自动化回归节点执行 6）分析

- 回执：`test-results/verification/20261203T125339Z-4189811167`（`make verify-change`，`exit=2`）
- 候选：base `23fb64177dd790ca5be7a3e7b2cd74172ebc28c9` + 工作区改动；`working_tree_sha256=c4edc7151c98314733ffcdb084b0d7622a9a3d1b6bac6f425eb7aa0154b49a9c`
- 日志：`command-6.log`（1,117,986 字节，未截断）

## 控制组：全部通过

| 组 | 命令 | 结果 |
|---|---|---|
| `full-quick` | `make verify-quick-gates` | `exit=0`，390,377 ms |
| `go-tests-browser` | `go test -race -count=1 ./tests/browser` | `exit=0`，20,462 ms |
| `go-tests-realprovider` | `go test -race -count=1 ./tests/realprovider` | `exit=0`，4,032 ms |
| `go-relay` | `go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4` | `exit=0`，754,447 ms |

受控浏览器旅程在固定回归内实际跑到语音流式阶段，同一请求的四时点（epoch ms）：

| 视口 | 上游首段 | 浏览器可解码/实际播放 | 非零进度采样 | 测试释放 | 上游终止 | 首播早于终止 |
|---|---|---|---|---|---|---|
| 390 | 1796302779982 | 1796302780106 | 1796302780299，`currentTime=0.109891` | 1796302780338 | 1796302780340 | `true` |
| 1280 | 1796302614092 | 1796302614198 | 1796302614360，`currentTime=0.084831` | 1796302614412 | 1796302614413 | `true` |
| 1440 | 1796302696709 | 1796302696880 | 1796302697036，`currentTime=0.082241` | 1796302697095 | 1796302697097 | `true` |

首段均为 138,240 字节；`ready_state_at_play=4`；`buffered_end_at_play` 分别为 0.792 / 0.792 / 0.648 秒。该证据与执行 5 的研发浏览器证据相互独立，均由同一候选产生。

## 唯一失败：私有真实语音组（非产品控制行为）

```
COMMAND_START stage=real-speech-private: go test -count=1 -v ./tests/realprovider -run TestRealProviderSpeechPrivateReference
=== RUN   TestRealProviderSpeechPrivateReference
    realprovider_test.go:1410: real speech verification failed at system_voice; report contains the desensitized reason
--- FAIL: TestRealProviderSpeechPrivateReference (6.58s)
COMMAND_END stage=real-speech-private ... exit=1
REAL_SPEECH status=failed exit=1 config_source=workspace report=real-speech.md group=real-speech-private
REAL_SPEECH_STREAM status=not_run reason=controlled_regression_failed group=real-speech-stream-private
```

`test-results/verification/20261203T125339Z-4189811167/real-speech.md` 的脱敏事实：

- 目标域名解析（本进程）：成功
- 阶段：`get_voice`；产品错误码：`provider_timeout`；处置：停止，未进行合成调用与重试
- 用例总耗时 6.58 s（与产品出站拨号/TLS 的 5 s 上限一致）

## 影响

`tests/verify` 的 post 组按顺序执行，任一组失败后其余 post 组记为 `controlled_regression_failed` 且不启动。因此同步真实语音组在**建立供应商响应前**的超时，直接阻止了本需求新增的 `real-speech-stream-private` 运行，AC-8 的真实流式证据完全无法采集；同时固定门禁被一个非产品行为（宿主网络出口）判红。

根因与修复见 `realprovider-unreachable-diagnosis.md`。
