# 墙钟回拨下的未取流 TTL 复核（修前证据）

- Run：`520bd7d8afccb2c83dce6a50cf97afea`；节点 development；执行 13（用户前置复核）
- 候选：执行 13 工作树（`Store.wallTime()` 计 TTL，`speech_stream_test.go` 诊断用例）
- 目的：判断系统墙钟回拨后，受理后未取流的文本是否仍在 15 秒实际时间后清理、释放受理，且迟到取流不产生外呼或费用。

## 1. 诊断方式

受控上游 `streamUpstream`（显式测试夹具，非真实供应商）+ 项目既有可注入时钟：

- 受理（`startStream`）时记录到期值 `wallTime()+15s`；
- 受理后把注入墙钟回拨 1 小时（`fixture.advance(-time.Hour)`）；
- 等待 **15.5 秒真实时间**（`time.Sleep(speechStreamInputTTL + 500ms)`）；
- 手动执行清理 `cleanupSpeechStreams`，读取请求/受理/计费事实；
- 再发起迟到取流，观察受控上游命中与计费。

## 2. 实际输出（修前）

```
=== RUN   TestSpeechStreamTTLWallClockRollbackDiagnostic
    speech_stream_test.go:576: ttl settlement after wall-clock rollback: state=started code= audio=none pending=0 running=1 charges=0
2026/12/03 22:21:48 effective_clock_rollback: UTC high water retained; verify host time synchronization; do not reset database windows
    speech_stream_test.go:590: late fetch after rollback must not call the provider: 1
    speech_stream_test.go:593: late fetch after elapsed TTL must not charge
--- FAIL: TestSpeechStreamTTLWallClockRollbackDiagnostic (15.77s)
```

## 3. 结论

缺陷成立，属本需求引入（执行 10 为清理职责把 TTL 从权威时钟改成 `Store.wallTime()`，`wallTime()` 返回 `UTC()` 且是绝对墙钟比较）：

1. 墙钟回拨 1 小时后，即使真实经过 15.5 秒，清理仍不生效：请求保持 `started`、`admissions.running=1`，受理槽位未释放；内存输入继续保留，可能长期占满 256 上限并阻塞后续生成。
2. 迟到取流被当作未过期正常消费，实际向受控上游发起 1 次合成并产生计费，违反 D-3「到期后不能再向供应商发起合成」。
3. 根因：`Store.wallTime()` 返回 `time.Now().UTC()`，`UTC()` 丢弃单调时钟读数；`now.Before(expiry)` 退化为可被系统墙钟调整影响的绝对时间比较。现有 `TestSpeechStreamTTLReleasesAdmissionWithoutFetch` 只推进注入墙钟，无法区分「墙钟变化」与「真实已过时间」。

## 4. 处置

见 `ttl-clock-review.md` 与 `implementation.md §11`：TTL 改为单调时钟的实际经过时间（`time.Now()` 携带的 monotonic reading），清理与计费时钟职责继续分离（不使用 `Store.now()`）；新增可注入 TTL 仅用于测试加速；保留取流、跨租户与计费断言。
