# Issue #178 独立验收报告（流式朗读与停止，执行 22）

- Run：`520bd7d8afccb2c83dce6a50cf97afea`；节点 qa；执行 22；日期 2026-12-04
- 候选：HEAD `23fb64177dd790ca5be7a3e7b2cd74172ebc28c9` + 工作树改动；`go run ./tests/evidence` 复算 `working_tree_sha256=369c2140459199da4079d2a46ada891e5eca5a5ca37133f8e72db1fb4348e27a`（277 文件），与固定回归执行 20 的 `source_before/source_after` 一致（`evidence/qa-exec22-source-evidence.json`）
- 需求/设计：同目录 `../requirements.md`（AC-1～AC-10）、`../design.md`（D-1～D-10）
- **结论：通过（Passed）**。AC-1～AC-10 全部有同候选证据；上一轮缺陷 QA-178-16-01 已在本候选修复并由独立探针复验关闭；本轮补充的 2344（TTL 墙钟回拨）、2354（结算写失败保留已派发事实）、2355（登记前竞态）、2357（D-7 已知回执停止结算）全部经独立实测通过。没有需要退回研发的新问题。

---

## 1. 同候选与回执核对

| 项 | 事实 |
|---|---|
| 固定增量（tests 执行 20） | 回执 `test-results/verification/20261203T153743Z-676735208`：`exit_code=0`、`gate_exit=0`、`failed_commands=0`、`source_unchanged=true`、`candidate_unchanged=true`、`log_sha256=e20d5fba…43fb`（1,131,026 字节，实测复算一致）。选测 4 组：`full-quick` 378.9s、`go-tests-browser` 21.1s、`go-tests-realprovider`、`go-relay` 全包 `-race` 853.5s，全部 exit 0；回执内三视口 `first_play_before_terminal=true`；`real-speech-private` 与 `real-speech-stream-private` 均 `status=ran exit=0`；`real-seedance-private not_run/private_config_absent`（不属本需求）。摘要见 `evidence/fixed-regression-exec20.txt`。 |
| 架构审查（code_review 执行 21） | `exit_code=0`、`architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`unresolved=0`、`advisories=0`、`source_unchanged=true`、`changed_paths=15`、模型评审 1/1 批完成；`harness-output/architecture-disposition.json` 记录 15 个改动路径、`findings=[]`、`model_called=true`。基线盘点已完成，无“基线盘点未完成”的保留项。 |
| 同候选 | 审查候选 `ff351ea` 与本工作树逐文件核对：`git diff ff351ea` 的全部 65 项均为工作树未跟踪文件且物理存在；跟踪文件差异为空，`git status` 与执行 20 一致。执行 20 的 `working_tree_sha256` 与本次复算相同，因此固定回归、架构审查与本次独立 QA 针对同一内容。审查的 `candidate_snapshot=7d1f1000…`、`source_inventory_sha256=47f57251…` 与其工具口径一致，不与 `tests/evidence` 的摘要混用。 |
| 真实供应商（同一回执） | `real-speech-stream.md`（已归档为 `evidence/real-speech-stream-exec20.md`）：真实 MiniMax `stream=true` 成功；模型 `speech-2.8-hd`、音色 `male-qn-qingse`、回执 36 字符、耗时 3895ms、接收 65709 字节、首字节早于处理器返回、终端 `success`、费用 36 微美元/成本 18 微美元。同步真实用例也成功（`real-speech-exec20.md`）。QA 未新增付费外呼。 |

## 2. AC 逐条结果

| AC | 结果 | 证据（独立实测 / 同版回执复核 / 未验） |
|---|---|---|
| **AC-1 正式入口与授权边界** | **通过** | 独立实测 `go test -run Speech ./internal/relay` 39 项 PASS（15.1s，`evidence/qa-exec22-speech-suite.log`），含 `TestSpeechAuthorizationAndPricingGates`、`TestSpeechInputValidationNeverCallsProvider`、`TestSpeechPermissionDenialMatrix`、`TestSpeechStreamTenantIsolationAndStopBeforeFetch`；非法场景在触达上游前拒绝、上游命中 0 的断言保留。独立浏览器三视口真实服务旅程通过（授权/模型/Key/音色视图）。 |
| **AC-2 边生成边播放与首播时序** | **通过** | 独立实测本项目浏览器工具 390/1280/1440：三视口 `first_play_before_terminal=true`，首段 138240 字节，浏览器 `playing` + 非零 `currentTime`（0.090/0.115/0.096s）发生在受控上游终止之前 204/249/237ms；终止被暂扣到播放确认之后（`evidence/qa-exec22-browser-timelines.md`）。独立 Relay `TestSpeechStreamForwardsFirstAudioBeforeTerminal` PASS（首块先于终止、终止聚合不重复、BLOB 一致）；固定回归三视口同断言复核。完成后页面显示 request id、16 字符、`0.000016 USD`、下载与日志入口（独立截图 `evidence/qa-exec22-speech-result-1280.png`）。 |
| **AC-3 停止、资源清理与立即续接** | **通过** | 独立浏览器三视口：先到达实际播放再点「停止朗读」→ 页面 `stopped`、媒体元素移除、上游取消计数增加、未知费用；随后立即重新生成得到新 request id 并成功。Relay `TestSpeechStreamStopCancelsUpstreamAndAllowsNextGeneration`、`TestSpeechStreamClientDisconnectSettlesStopped`、`TestSpeechStreamIdempotentReplayDoesNotOpenSecondStream` PASS；独立 overlay `TestQAExec22StopBetweenCheckAndFetch` 3 轮 PASS（停止在最后状态读取后、登记前完成：409 JSON、上游 0 次、无费用、意图清理）；连续停止/双击上游命中 1 由浏览器与用例断言。三视口停止/再生成控件可见可操作。 |
| **AC-4 自动播放限制与重复提交** | **通过** | 独立 `web/tests/speech.test.tsx` 11/11 PASS（`evidence/qa-exec22-web-speech.log`）；独立浏览器注入首次 `play()` 拒绝 → 中文提示与「开始播放」→ 显式播放成功且上游合成次数不增加；同步双 `click()` 只产生一次上游合成（三视口）。 |
| **AC-5 断流、格式错误与失败恢复** | **通过** | 独立 `TestSpeechStreamFailureMatrix`（reject/http/incomplete/bad_hex/not_mp3/bad_status）PASS；独立浏览器截断→`failed` 可读原因→恢复成功；独立 overlay `TestQASpeechStreamIdleTimeoutStaysUnknown` 在当前候选 PASS（30.3s 后 504 JSON、`timeout/provider_timeout`、`pending=1`、无音频、上游命中 1，`evidence/qa-exec22-stream-timeout.log`）。 |
| **AC-6 费用、用量与日志一致性** | **通过（QA-178-16-01 已关闭）** | 独立 overlay 三类受控场景全部 PASS（`evidence/qa-exec22-overlay.log`）：① 已知回执停止先提交——`stopped`、`pending=0`、恰 1 条 `speech_stopped` 计费、字符 5、cost/fee 按快照费率、无音频、迟到成功结算失守、无重派发；② 未知回执停止——`pending=1`、`charges=0`、页面投影 `fee_status=pending`；③ 真实 SQLite 触发器注入结算写失败——请求保持 `started` 且墓碑保留，故障解除后 stop 得 `pending=1`，补录 7 字符后 `pending=0`、1 条计费、上游仍 1 次。浏览器完成态 usage 16/fee 16/cost 8 与日志/charge_entries 一致；停止显式显示未知，不显示 0。 |
| **AC-7 租户隔离、隐私与保留** | **通过** | 独立 `TestSpeechStreamTenantIsolationAndStopBeforeFetch`、`TestSpeechRetentionExpiryAndTenantIsolation`、`TestSpeechRestartInterruptsStartedRequest` PASS；跨租户取流/停止/回读统一 404、不泄漏。浏览器页面/URL/日志未出现凭据、上游地址或文本；完成后可从日志回听。 |
| **AC-8 真实与受控证据分离** | **通过** | 受控证据显式标注 `provider=controlled_http_not_supplier`（浏览器与 Relay 夹具）；真实证据来自执行 20 的 `real-speech-stream-exec20.md` / `real-speech-exec20.md`（脱敏、无凭据/原文/音频/本机路径），真实流式成功且记录首字节早于处理器返回。QA 未重复付费外呼，未用受控结果替代真实能力。 |
| **AC-9 相邻行为与数据安全不回归** | **通过** | 同版回执复核执行 20：`full-quick`（go-tests-verify、node-frontend、node-react-components、browser-console-quick）exit 0；`go-relay` 全包 `-race` exit 0；`go-tests-browser`、`go-tests-realprovider` exit 0；同步语音保留（`TestSpeechStreamSyncEntryStillReturnsCompleteAudio` PASS）；`TestSpeechStreamOwnershipContract` 等契约测试 PASS；未改 `Makefile`，未发现改库或弱化断言。 |
| **AC-10 固定增量、架构审查与独立 QA** | **通过** | 固定增量、架构审查、独立 QA 均为同候选回执；本报告逐条记录 AC、用户补充项与证据边界；PR 证据沿用研发实现记录中的实际阶段与返工。 |

## 3. 用户补充项（2344 / 2354 / 2355 / 2357）

| 项 | 独立实测 | 结果 |
|---|---|---|
| **2344 TTL 墙钟回拨** | `TestQAExec22TTLWallClockRollback`：生产默认 15s，真实等待 15.5s，期间 Store 墙钟回拨 1 小时；清理后 `canceled/stream_not_opened`、`pending=running=charges=0`；迟到取流 0 次外呼/0 计费；随后新生成受理成功（`evidence/qa-exec22-overlay.log`）。 | **通过** |
| **2354 结算写失败保留已派发事实** | `TestQAExec22SettlementFailureKeepsDispatchedPending`：真实 SQLite 触发器让成功结算失败，音频仍交付、请求保持 `started`、墓碑 `sessions=1`；解除故障后 `POST stop` → `stopped/stream_stopped/pending=1`、无计费、会话清零、上游仍 1 次；补录 7 字符 → `pending=0`、1 条计费。 | **通过** |
| **2355 停止在状态读取后、登记前完成** | `TestQAExec22StopBetweenCheckAndFetch`：使用项目测试 seam 暂停取流，完整停止后恢复；3 轮均为 JSON 409、上游合成 0 次、`stopped/pending=0`、无费用、停止意图清理。已派发后的尽力取消与未知费用义务未被削弱（对应既有停止用例 PASS）。 | **通过** |
| **2357 D-7 已知终止回执** | `TestQAExec22KnownReceiptStopChargesOnce`：`endWithReceipt(5 字符)` 后 stop 先提交 → `stopped/stream_stopped/confirmed`、`usage_characters=5`、无音频、`pending=0`、恰 1 条 `speech_stopped`/`provider_usage_characters`，cost/fee 与快照费率一致；迟到成功结算返回 `errSettlementLost`，无重派发、无双扣、会话清零。未知回执类仍 `pending=1`（`TestQAExec22UnknownReceiptStopStaysPending`）。 | **通过** |

## 4. 缺陷

- **无新增缺陷**。
- **QA-178-16-01（上一轮 AC-6 并发结算）已关闭**：本候选的墓碑/回执保留与停止结算在独立探针中复现不再出现；已知回执与未知回执两类语义同时通过。
- 未发现需要退回研发的阻断或证据缺口。

## 5. 本轮独立执行

| 命令/工具 | 结果 |
|---|---|
| `go test -race -count=1 -run TestSpeechStream -v ./internal/relay` | PASS，20 项，65.6s（`evidence/qa-exec22-stream-race.log`） |
| `go test -count=1 -run Speech -v ./internal/relay` | PASS，39 项，15.1s（`evidence/qa-exec22-speech-suite.log`） |
| `go test -race -overlay … -run TestQAExec22 ./internal/relay` | PASS，5 项（已知回执/结算失败/登记前竞态 3 轮/TTL 15.5s/未知回执），30.7s（`evidence/qa-exec22-overlay.log`，探针归档 [附录中的夹具](#qa-exec22-fixture)，重放时复制到临时目录并以 overlay 映射为 `internal/relay/qa_exec22_test.go`） |
| `go test -overlay … -run TestQASpeechStreamIdleTimeoutStaysUnknown ./internal/relay` | PASS，30.3s（`evidence/qa-exec22-stream-timeout.log`） |
| `npx vitest run --config web/vite.config.ts web/tests/speech.test.tsx` | 11/11 PASS（`evidence/qa-exec22-web-speech.log`） |
| 项目浏览器测试 scope 390/1280/1440 | 三视口 `exit 0`、`result=passed`，`first_play_before_terminal=true`（`evidence/qa-exec22-browser-timelines.md`、独立截图） |
| `go run ./tests/evidence` | `369c2140…`，277 文件，与执行 20 一致（`evidence/qa-exec22-source-evidence.json`） |
| `go test ./tests/verify` | 本会话失败仅因沙箱禁止 `git init` 复制模板（`Operation not permitted`），非产品失败；宿主执行 20 的 `full-quick` 已覆盖并 exit 0（`evidence/qa-exec22-tests-verify-sandbox.log`） |

## 6. 证据边界与未验

- **无头浏览器无音频输出**：首播证据是媒体元素实际 `playing`、非零 `currentTime`、非空可解码缓冲，且上游终止被暂扣到播放确认之后；不是“收到首字节”或“下载完成”。仅 Chromium 主路径，Safari/Firefox 媒体与自动播放差异不在本次范围。
- **真实供应商**：真实结论引用同一候选执行 20 的脱敏报告；QA 未新增付费外呼。真实结果不归因于受控夹具。
- **已知回执停止的页面表现**：该竞态窗口未在浏览器中单独驱动；后端投影（`stopped`、实际字符/费用、无音频）由独立 overlay 断言，页面使用与完成态相同的字符/费用渲染分支，组件用例覆盖未知停止与完成态。列为残余验证限制，不构成 AC 缺口。
- **超限路径**：4 MiB 单事件 / 20 MiB 累积上限未独立构造超大上游（代码有界，非本次主路径）。
- **tests/verify 本地重跑**：仅沙箱 `git init` 模板复制限制；固定回归宿主回执已覆盖。

## 7. 本轮产物（仓库相对路径）

- 本报告：`docs/workflow/runs/520bd7d8afccb2c83dce6a50cf97afea/qa/report-exec22.md`
- 独立探针（非可编译归档，原字节）：[附录中的夹具](#qa-exec22-fixture)（sha256 `c6576a50…6e84d9`）；重放时从临时目录映射，不参与包扫描
- 日志：`qa-exec22-overlay.log`、`qa-exec22-stream-race.log`、`qa-exec22-speech-suite.log`、`qa-exec22-web-speech.log`、`qa-exec22-stream-timeout.log`、`qa-exec22-tests-verify-sandbox.log`、`fixed-regression-exec20.txt`（同上目录）
- 时间线：`qa-exec22-browser-timelines.md`；独立截图：`qa-exec22-speech-stream-390.png`、`qa-exec22-speech-stream-1280.png`、`qa-exec22-speech-result-1280.png`
- 源摘要：`qa-exec22-source-evidence.json`
- 真实报告（脱敏，执行 20）：`real-speech-stream-exec20.md`、`real-speech-exec20.md`


<a id="qa-exec22-fixture"></a>

### 附录 · 独立验收第 22 步复现夹具

将以下代码原样保存为 `qa_exec22_test.go` 供隔离 overlay 重放。原附件 SHA-256 为 `c6576a507afab079abc75dd00a76e14a031527b9423d17d7815d8436061e84d9`。此处是归档转换，原测试结果沿用第 22 步。

```go
package relay

// QA-owned acceptance probes for Issue #178 (independent QA execution 22). The
// file is injected into internal/relay with `go test -overlay`; it is not part
// of the candidate source. It re-checks the user-reported concurrency and
// settlement branches on the current candidate with the project's controlled
// stream fixture and the existing SQLite trigger fault style:
//   - D-7 known receipt: stop that wins before the success commit charges the
//     actual characters exactly once and leaves no audio;
//   - 2354: a failed settlement write retains the dispatched fact, a later stop
//     keeps the unknown fee pending and the operator can reconcile it;
//   - 2355: a stop completed after the fetch's last state read and before its
//     session registration must never start the provider;
//   - 2344: the production 15s input TTL follows elapsed time across a wall
//     clock rollback (real 15.5s wait, no shortened test TTL).

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

// TestQAExec22KnownReceiptStopChargesOnce performs the stop-before-commit branch
// with a provider receipt already recorded by the stream goroutine.
func TestQAExec22KnownReceiptStopChargesOnce(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("qa22-known-receipt")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)
	if _, state := fixture.server.speech.streams.consume(requestID, fixture.principal().ID); state != "ok" {
		t.Fatalf("consume accepted input: %s", state)
	}
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	fixture.server.speech.streams.begin(requestID, cancel, time.Now())
	fixture.server.speech.streams.markBilled(requestID)
	characters := int64(5)
	receipt := speechStreamReceipt{Usage: &characters, Trace: "qa22-controlled-trace", DurationMS: 11}
	if billed, stopped := fixture.server.speech.streams.endWithReceipt(requestID, receipt); !billed || stopped {
		t.Fatalf("provider receipt must be observed as billed=%v stopped=%v", billed, stopped)
	}

	stopStatus, stopped := fixture.stopStream(requestID)
	if stopStatus != 200 || stopped["state"] != "stopped" || stopped["error_code"] != "stream_stopped" {
		t.Fatalf("stop in the known-receipt window: %d %v", stopStatus, stopped)
	}
	if stopped["usage_characters"] != float64(characters) {
		t.Fatalf("known-receipt stop must report the actual usage: %v", stopped["usage_characters"])
	}
	if stopped["audio_state"] != "none" {
		t.Fatalf("known-receipt stop must not expose partial audio: %v", stopped["audio_state"])
	}
	state, code, audioState, pending, running, charges := fixture.requestState(requestID)
	t.Logf("QA22_KNOWN_RECEIPT state=%s code=%s audio=%s pending=%d running=%d charges=%d fee_status=%v", state, code, audioState, pending, running, charges, stopped["fee_status"])
	if state != "stopped" || code != "stream_stopped" || audioState != "none" || pending != 0 || running != 0 || charges != 1 {
		t.Fatalf("known-receipt stop ledger: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, code, audioState, pending, running, charges)
	}
	var reason, evidence string
	var charged, cost, fee int64
	if err := fixture.server.Store.DB.QueryRow("SELECT reason,evidence,characters,cost,fee FROM charge_entries WHERE request_id=?", requestID).Scan(&reason, &evidence, &charged, &cost, &fee); err != nil {
		t.Fatal(err)
	}
	wantCost, _ := microCharge(characters, 0, 500000, 0)
	wantFee, _ := microCharge(characters, 0, 1000000, 0)
	if reason != "speech_stopped" || evidence != "provider_usage_characters" || charged != characters || cost != wantCost || fee != wantFee {
		t.Fatalf("known-receipt charge: reason=%s evidence=%s characters=%d cost=%d want=%d fee=%d want=%d", reason, evidence, charged, cost, wantCost, fee, wantFee)
	}

	// The late success settlement must lose the guard and never double charge.
	late := int64(5)
	if _, err := fixture.server.settleSpeechSynthesis(requestID, "speech-2.8-hd", 11, speechSynthesisResult{UsageCharacters: &late, Billed: true, TraceID: "qa22-controlled-trace"}, nil, fixture.now()); !errors.Is(err, errSettlementLost) {
		t.Fatalf("late success settlement must lose the guard: %v", err)
	}
	if state, _, _, pending, _, charges := fixture.requestState(requestID); state != "stopped" || pending != 0 || charges != 1 {
		t.Fatalf("late settlement rewrote the known-receipt stop: state=%s pending=%d charges=%d", state, pending, charges)
	}

	// A late fetch of the stopped request must not reach the provider again.
	capture := newStreamCapture()
	fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), requestID))
	if code, header, _ := capture.result(); code == 200 && header.Get("Content-Type") == "audio/mpeg" {
		t.Fatalf("stopped request streamed again: %d %q", code, header.Get("Content-Type"))
	}
	upstream.mu.Lock()
	hits := upstream.synthHits
	upstream.mu.Unlock()
	if hits != 0 {
		t.Fatalf("known-receipt stop re-dispatched the provider: %d", hits)
	}
	if remaining := trackedSessions(fixture); remaining != 0 {
		t.Fatalf("a settled stop must clear the tombstone: sessions=%d", remaining)
	}
}

// TestQAExec22SettlementFailureKeepsDispatchedPending injects a real SQLite
// write fault into the success settlement, then stops after the fault clears.
func TestQAExec22SettlementFailureKeepsDispatchedPending(t *testing.T) {
	upstream := newStreamUpstream()
	upstream.noUsage = true // unknown-fee class: no valid terminal usage
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("qa22-settlement-failure")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)
	close(upstream.release)
	injectSettlementFault(t, fixture)
	capture := newStreamCapture()
	fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), requestID))
	if code, header, body := capture.result(); code != 200 || header.Get("Content-Type") != "audio/mpeg" || len(body) == 0 {
		t.Fatalf("audio delivery survived a settlement-only fault: %d %q %d", code, header.Get("Content-Type"), len(body))
	}
	if state, _, _, pending, running, charges := fixture.requestState(requestID); state != "started" || pending != 0 || running != 1 || charges != 0 {
		t.Fatalf("failed settlement must leave the request started: state=%s pending=%d running=%d charges=%d", state, pending, running, charges)
	}
	if remaining := trackedSessions(fixture); remaining != 1 {
		t.Fatalf("the dispatched fact must be retained after a failed settlement: sessions=%d", remaining)
	}

	clearSettlementFault(t, fixture)
	stopStatus, stopped := fixture.stopStream(requestID)
	if stopStatus != 200 || stopped["state"] != "stopped" || stopped["fee_status"] != "pending" {
		t.Fatalf("stop after fault cleared: %d %v", stopStatus, stopped)
	}
	state, code, audioState, pending, running, charges := fixture.requestState(requestID)
	t.Logf("QA22_SETTLEMENT_FAULT state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, code, audioState, pending, running, charges)
	if state != "stopped" || code != "stream_stopped" || audioState != "none" || pending != 1 || running != 0 || charges != 0 {
		t.Fatalf("retained stop ledger: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, code, audioState, pending, running, charges)
	}
	if remaining := trackedSessions(fixture); remaining != 0 {
		t.Fatalf("a terminal stop must clear the retained session: sessions=%d", remaining)
	}
	upstream.mu.Lock()
	hits := upstream.synthHits
	upstream.mu.Unlock()
	if hits != 1 {
		t.Fatalf("retaining the settlement must not call the provider again: %d", hits)
	}
	reconcileStatus, reconciled := fixture.admin.call("POST", "speech/syntheses/"+requestID+"/reconciliation", map[string]any{"characters": 7, "reason": "qa22 operator receipt", "evidence": "qa22-controlled-not-supplier", "expected_revision": 0}, "qa22-reconcile-retained")
	if reconcileStatus != 200 || reconciled["revision"] != float64(1) {
		t.Fatalf("reconcile retained stop: %d %v", reconcileStatus, reconciled)
	}
	if state, _, _, pending, _, charges := fixture.requestState(requestID); state != "stopped" || pending != 0 || charges != 1 {
		t.Fatalf("reconciled retained stop: state=%s pending=%d charges=%d", state, pending, charges)
	}
}

// TestQAExec22StopBetweenCheckAndFetch pauses the fetch at the existing
// pre-dispatch seam, completes the stop, then resumes it.
func TestQAExec22StopBetweenCheckAndFetch(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	defer func() { fixture.server.Config.SpeechStreamPreDispatch = nil }()
	for round := 0; round < 3; round++ {
		status, accepted := fixture.startStream(fmt.Sprintf("qa22-stop-before-begin-%d", round))
		if status != 200 {
			t.Fatalf("round %d accept: %d %v", round, status, accepted)
		}
		requestID := accepted["request_id"].(string)
		reached, resume := make(chan struct{}), make(chan struct{})
		fixture.server.Config.SpeechStreamPreDispatch = func() {
			close(reached)
			<-resume
		}
		capture := newStreamCapture()
		done := make(chan struct{})
		go func() {
			defer close(done)
			fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), requestID))
		}()
		select {
		case <-reached:
		case <-time.After(3 * time.Second):
			t.Fatalf("round %d fetch never reached the pre-registration window", round)
		}
		stopStatus, stopped := fixture.stopStream(requestID)
		// Release the controlled upstream so a regression becomes an observable
		// provider hit instead of a hung fetch.
		upstream.mu.Lock()
		upstream.release = make(chan struct{})
		release := upstream.release
		upstream.mu.Unlock()
		close(release)
		close(resume)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d fetch did not resume", round)
		}
		if stopStatus != 200 || stopped["state"] != "stopped" {
			t.Fatalf("round %d stop: %d %v", round, stopStatus, stopped)
		}
		if code, header, body := capture.result(); code != 409 || header.Get("Content-Type") == "audio/mpeg" || len(body) == 0 {
			t.Fatalf("round %d stopped fetch must answer JSON 409: %d %q %d", round, code, header.Get("Content-Type"), len(body))
		}
		upstream.mu.Lock()
		hits := upstream.synthHits
		upstream.mu.Unlock()
		if hits != 0 {
			t.Fatalf("round %d stopped request started upstream synthesis: %d", round, hits)
		}
		state, code, audioState, pending, running, charges := fixture.requestState(requestID)
		t.Logf("QA22_PRE_BEGIN round=%d state=%s code=%s audio=%s pending=%d running=%d charges=%d", round, state, code, audioState, pending, running, charges)
		if state != "stopped" || code != "stream_stopped" || audioState != "none" || pending != 0 || running != 0 || charges != 0 {
			t.Fatalf("round %d stopped ledger: state=%s code=%s audio=%s pending=%d running=%d charges=%d", round, state, code, audioState, pending, running, charges)
		}
		if remaining := trackedSessions(fixture); remaining != 0 {
			t.Fatalf("round %d stop intent must be cleared: sessions=%d", round, remaining)
		}
	}
}

// TestQAExec22TTLWallClockRollback repeats the production-default TTL scenario
// with a real 15.5s wait and an injected one-hour wall-clock rollback.
func TestQAExec22TTLWallClockRollback(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixtureTTL(t, upstream, 0)
	if got := fixture.server.speech.streams.lifetime(); got != 15*time.Second {
		t.Fatalf("product default TTL must be 15s, got %s", got)
	}
	status, accepted := fixture.startStream("qa22-ttl-rollback")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)
	fixture.advance(-time.Hour)
	time.Sleep(15500 * time.Millisecond)
	fixture.server.cleanupSpeechStreams(context.Background())
	state, code, audioState, pending, running, charges := fixture.requestState(requestID)
	t.Logf("QA22_TTL state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, code, audioState, pending, running, charges)
	if state != "canceled" || code != "stream_not_opened" || audioState != "none" || pending != 0 || running != 0 || charges != 0 {
		t.Fatalf("ttl settlement after wall-clock rollback: state=%s code=%s audio=%s pending=%d running=%d charges=%d", state, code, audioState, pending, running, charges)
	}
	capture := newStreamCapture()
	fixture.server.ServeHTTP(capture, fixture.streamRequest(context.Background(), requestID))
	upstream.mu.Lock()
	hits := upstream.synthHits
	upstream.mu.Unlock()
	if hits != 0 {
		t.Fatalf("late fetch after the elapsed TTL called the provider: %d", hits)
	}
	if _, _, _, _, _, lateCharges := fixture.requestState(requestID); lateCharges != 0 {
		t.Fatalf("late fetch after the elapsed TTL charged: %d", lateCharges)
	}
	close(upstream.release)
	if next, projection := fixture.startStream("qa22-after-ttl"); next != 200 {
		t.Fatalf("generation after ttl: %d %v", next, projection)
	}
}

// TestQAExec22UnknownReceiptStopStaysPending re-checks QA-178-16-01's unknown
// class on the current candidate: a dispatched stop without a valid receipt
// keeps pending=1 and never a confirmed zero.
func TestQAExec22UnknownReceiptStopStaysPending(t *testing.T) {
	upstream := newStreamUpstream()
	fixture := newSpeechStreamFixture(t, upstream)
	status, accepted := fixture.startStream("qa22-unknown-receipt")
	if status != 200 {
		t.Fatalf("accept: %d %v", status, accepted)
	}
	requestID := accepted["request_id"].(string)
	_, cancel := context.WithCancel(context.Background())
	defer cancel()
	fixture.server.speech.streams.begin(requestID, cancel, time.Now())
	fixture.server.speech.streams.markBilled(requestID)
	if billed, _ := fixture.server.speech.streams.end(requestID); !billed {
		t.Fatal("the established provider stream must be marked billed")
	}
	stopStatus, stopped := fixture.stopStream(requestID)
	if stopStatus != 200 || stopped["state"] != "stopped" {
		t.Fatalf("stop in the unknown-receipt window: %d %v", stopStatus, stopped)
	}
	state, code, _, pending, running, charges := fixture.requestState(requestID)
	t.Logf("QA22_UNKNOWN_RECEIPT state=%s code=%s pending=%d running=%d charges=%d fee_status=%v", state, code, pending, running, charges, stopped["fee_status"])
	if pending != 1 || charges != 0 || running != 0 || stopped["fee_status"] != "pending" {
		t.Fatalf("a dispatched stop without a receipt must stay pending: pending=%d charges=%d running=%d fee_status=%v", pending, charges, running, stopped["fee_status"])
	}
	if remaining := trackedSessions(fixture); remaining != 0 {
		t.Fatalf("a settled stop must clear the tombstone: sessions=%d", remaining)
	}
}
```
