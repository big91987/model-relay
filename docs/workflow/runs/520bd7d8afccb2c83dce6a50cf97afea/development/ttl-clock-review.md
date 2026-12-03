# 前置复核：未取流 15 秒 TTL 与系统墙钟回拨

- Run：`520bd7d8afccb2c83dce6a50cf97afea`；节点 development；执行 13（用户前置复核）
- 范围：设计 D-3 / §3.2 的「已受理未取流输入只在内存保留 15 秒，到期清理并释放受理，不能再向供应商发起合成」
- 相关实现：`speech_lifecycle.go`（登记/取流）、`speech_runtime.go`（内存表与 TTL）、`speech_worker.go`（清理）、`speech_store.go`（`abandonSpeechStream`）
- 修前证据原文：`evidence/ttl-wallclock-before-fix.md`

## 1. 修前实际判断（受控上游 + 真实经过时间）

诊断步骤：

1. 受控 `streamUpstream` 夹具受理一次流式生成（`stream=true`），记录到期值 `wallTime()+15s`；
2. 受理后把注入墙钟回拨 1 小时；
3. 等待 15.5 秒真实时间；
4. 手动执行 `cleanupSpeechStreams`，再发起迟到取流。

修前实际输出：

```
ttl settlement after wall-clock rollback: state=started code= audio=none pending=0 running=1 charges=0
effective_clock_rollback: UTC high water retained; verify host time synchronization; do not reset database windows
late fetch after rollback must not call the provider: 1
late fetch after elapsed TTL must not charge
--- FAIL: TestSpeechStreamTTLWallClockRollbackDiagnostic (15.77s)
```

结论：**缺陷成立**。

- 墙钟回拨后，真实经过 15.5 秒仍未清理：请求保持 `started`、`admissions.running=1`，受理槽位未释放，内存输入继续占用（上限 256）。
- 迟到取流被当作未过期消费，向受控上游发起 1 次合成并产生计费，违反 D-3。
- 根因：`Store.wallTime()` 返回 `time.Now().UTC()`；`UTC()` 丢弃单调时钟读数，`now.Before(Expires)` 退化为绝对墙钟比较。现有 TTL 用例只推进注入墙钟，无法区分墙钟变化与真实已过时间。

## 2. 修复

- TTL 改用**单调时钟的实际经过时间**：`speechStreamInput.Registered` 由 `speechStreamRuntime.register` 以 `time.Now()` 写入（携带 monotonic reading），唯一判定 `expiredAt(now, input)` 比较 `now.Before(input.Registered.Add(lifetime))`；取流 `consume`、登记清扫、清理 worker 的 `expired()` 都用同一判定。
- **职责分离保留**：TTL 不使用 `Store.now()`（权威计费时钟），也不读取 `Store.wallTime()`（可调墙钟）；清理 worker 只调用 `expired()` 与既有 `abandonSpeechStream`。音频保留 worker 仍用 `Store.now()` 管理持久保留期，两者互不替代。
- 对外 `expires_at` 投影仍给出墙钟绝对时间（纯展示）；如墙钟被调整，展示值可能偏离，但到期执行不受影响。
- `Config.SpeechStreamTTL` 仅用于测试缩短等待；生产默认仍是 `speechStreamInputTTL = 15s`，产品行为与端点契约未变。

## 3. 区分墙钟变化与真实已过时间的持久回归

- `TestSpeechStreamTTLFollowsElapsedTimeNotWallClock/rollback_does_not_extend_the_TTL`
  - TTL 注入 80ms；受理后墙钟回拨 1 小时；真实等待 200ms；清理后断言 `canceled/stream_not_opened`、`pending=0`、`running=0`、`charges=0`、上游命中 0；迟到取流仍 0 命中、0 计费。
- `TestSpeechStreamTTLFollowsElapsedTimeNotWallClock/forward_jump_alone_does_not_expire_a_fresh_input`
  - TTL 5s；受理后墙钟前跳 1 小时但**不等待真实时间**；清理后断言请求仍 `started`、`running=1`、无计费；随后正常取流成功且上游仅命中 1 次（正常取流未退化）。
- `TestSpeechStreamTTLReleasesAdmissionWithoutFetch`（改写原用例，保留原断言）
  - 真实等待 200ms 后清理，断言 `canceled/stream_not_opened`、无音频/无费用、上游 0 命中、受理释放、下一次生成仍可受理。
- `TestSpeechStreamOwnershipContract` 扩展
  - `cleanupSpeechStreams` 函数体不得出现 `advanceClock(`/`wallTime(`/`Store.now(`，必须调用 `expired()`；
  - `speech_runtime.go` 必须持有 `Registered`、`expiredAt`、`input.Registered.Add(runtime.lifetime())` 与 `time.Now()`。
- 既有取流、跨租户、停止、失败恢复与计费断言均保留未改；`TestSpeechStreamStopSettlementOwnsBillingDecision` 等停止计费断言继续通过。

## 4. 修后实际执行（本节点）

| 检查 | 结果 |
|---|---|
| `go build ./internal/relay/ ./cmd/model-relay/` | exit 0 |
| `gofmt -l`（改动 Go 文件） | 无输出 |
| `go vet ./internal/relay ./tests/realprovider ./tests/verify` | 通过 |
| `go test -run 'TestSpeechStreamTTLFollowsElapsedTimeNotWallClock\|TestSpeechStreamTTLReleasesAdmissionWithoutFetch\|TestSpeechStreamOwnershipContract' ./internal/relay` | PASS（含 rollback/forward 两个子场景） |
| `go test -count=1 -run 'Speech' ./internal/relay` | ok（13.0 s） |
| `go test -race -count=1 -run 'TestSpeechStream' ./internal/relay` | ok（45.5 s） |
| `go test -count=1 ./tests/verify` | ok（39.1 s） |
| `go test -race -count=1 ./tests/realprovider`（无私有配置） | ok（3.1 s） |
| 项目浏览器 1280 / 390 | `passed`（受控上游；同一请求 `first_play_before_terminal=true`，流式取流/停止/再生成未退化） |
| `inspect_project.py` | `status=conformant`（最终工作树，快照哈希见交接回执） |

## 5. 证据边界

- 真实 MiniMax 的通过记录属于前序固定回归（tests 执行 11 回执：`REAL_SPEECH status=ran exit=0`、`REAL_SPEECH_STREAM status=ran exit=0`）。本次未新增付费外呼；本候选的真实结果必须以本轮固定回归的新回执为准，不能把旧回执当作新证据，也不以受控夹具替代真实供应商结论。
- 独立 QA 对本候选与实际覆盖另行核对；本文件只报告研发侧的诊断、修复和定向验证。
