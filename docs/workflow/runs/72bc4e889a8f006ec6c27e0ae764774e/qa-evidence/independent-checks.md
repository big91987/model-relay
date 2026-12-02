# 独立 QA 证据（脱敏）

Run `72bc4e889a8f006ec6c27e0ae764774e` / 执行 41（执行 44 仅修订门禁表述，行为证据与 AC 结论未变化）。候选 `34740518`，base `58f6dcb1`。以下均为实际执行或实际回执摘录，不含凭据、会话、消息正文或本机绝对路径。

## A. 版本一致性

```
candidate=34740518c748c03a1c14db83ae4f8ceadb878732
base=58f6dcb111345f1d5043fd651f534fd7bed126ae
branch=workflow/72bc4e889a8f006ec6c27e0ae764774e
tracked_diff_vs_candidate: (empty for README.md tests web/src web/tests/playground.test.tsx package.json architecture.json)
untracked_hash_check: MATCH (key_concurrency_test.go, key_concurrency_process_test.go, limits-concurrency.test.tsx, development.md, baseline-audit.md, design.md, g1-review.md, product-definition.md)
production_go_vs_base: (empty)  # no internal/**/*.go or cmd/** production changes
evidence_run: working_tree_sha256=cf312627bb6c19a754bcd888f2e9193546c5f5f125bd1e43337dcf981fc20836
```

## B. 固定回归回执 `test-results/verification/20261202T210645Z-1581349299`

```
command=make verify-change -> isolated change selection
base=58f6dcb111345f1d5043fd651f534fd7bed126ae
source_before=source_after=cf312627bb6c19a754bcd888f2e9193546c5f5f125bd1e43337dcf981fc20836
source_unchanged=true candidate_unchanged=true
gate_exit=0 exit_code=0
groups(exit=0): core, go-tests-browser, go-tests-verify, node-frontend, node-react-components, browser-console-quick, go-relay
```

Go 生命周期（`-race`，真实 HTTP + 受控上游）：

```
--- PASS: TestKeyConcurrencyRealProcessCrashRecovery (5.12s)
    --- PASS: TestKeyConcurrencyLifecycle/plain_requests_share_the_key_limit (2.61s)
    --- PASS: TestKeyConcurrencyLifecycle/streaming_requests_hold_their_slot_until_the_stream_ends (2.57s)
    --- PASS: TestKeyConcurrencyLifecycle/failure_before_response_releases_the_slot (2.72s)
    --- PASS: TestKeyConcurrencyLifecycle/client_cancel_releases_the_slot (2.65s)
    --- PASS: TestKeyConcurrencyLifecycle/real_tcp_reset_releases_the_slot (2.55s)
    --- PASS: TestKeyConcurrencyLifecycle/timeout_releases_the_slot (2.83s)
    --- PASS: TestKeyConcurrencyLifecycle/limit_changes_take_effect_without_clearing_usage (2.60s)
    --- PASS: TestKeyConcurrencyLifecycle/keys_stay_independent_while_the_tenant_cap_still_applies (2.58s)
ok  model-relay/internal/relay 537.164s
DATA RACE occurrences: 0; FAIL lines: 0
```

浏览器（`go run ./tests/browser -quick`，实际 Go 服务 + 受控上游 + Playwright Chromium）：

```
BROWSER_PHASE name=console state=end ok=true elapsed_ms=107553
"suite":"console-real-go-ui","width":1280,"result":"passed"
"suite":"console-real-go-ui","width":1440,"result":"passed"
"suite":"console-real-go-ui","width":390,"result":"passed"
"result":"failed" occurrences: 0
```

## C. 增量架构审查回执 `harness-output/review.json`

```
gate=incremental archcheck (command_revision=50)
candidate=34740518c748c03a1c14db83ae4f8ceadb878732
base=58f6dcb111345f1d5043fd651f534fd7bed126ae
review_mode=incremental changed_paths=6
exit_code=0
tool_exit_codes.archcheck=0
architecture_model_status=no_findings
baseline_findings=0 regressions=0 advisories=0 unresolved=0
model_called=true model_batches=1/1
source_unchanged=true
ocr_pair_clearance=not_run (this candidate)
```

历史口径：`harness-output/code-review/report.md` 与 `review-pair.json`（候选 `607c9174`，第 35 步，exit 20）是历史候选审查回执，不构成本候选的放行证据；本轮采用的门禁是登记的增量 `verify-change`（command_revision=51）与增量 `archcheck`（command_revision=50），**本轮没有同版 OCR 双工具放行**。

架构规则扫描（独立重跑）：

```
python3 -I .harness/archcheck/inspect_project.py
{"status":"conformant","snapshot":"916c906c7bf45e2e3dbba4b7a17ef821f24e6b2e76026feb07ab44afbb3ba910"}
# 与 harness-output/architecture-disposition.json candidate_snapshot 一致
```

## D. 沙箱内独立复跑（不依赖监听）

```
node --test tests/browser/*.test.mjs
  tests 70 / pass 70 / fail 0

make console-test
  error code coverage: 103 codes
  tsc --noEmit: exit 0
  vitest: Test Files 23 passed, Tests 149 passed

gofmt -l cmd internal tests      -> (no output)
go vet ./...                     -> exit 0
go build -trimpath ./cmd/model-relay -> ok
go test -count=1 ./tests/verify  -> ok model-relay/tests/verify 40.069s
go mod verify                    -> all modules verified
go run ./tests/evidence          -> working_tree_sha256=cf312627...
go test -run '^$' ./internal/relay -> ok [no tests to run]
```

沙箱监听限制（真实 HTTP 交宿主回执）：

```
node listen probe -> LISTEN_ERR EPERM 127.0.0.1
go test -run 'TestKeyConcurrencyLifecycle/plain' ./internal/relay
  -> real HTTP listener unavailable: listen tcp 127.0.0.1:0: bind: operation not permitted
go run ./tests/review-history  -> "historical listener unavailable; not business red"
go run ./tests/health-history  -> "real HTTP listener unavailable: ... bind: operation not permitted"
# 均为环境限制，不是产品失败；对应门禁由主机固定回归执行。
```

## E. 与需求对照的关键实现点（静态核对）

- 受理/结算：生产 Go 与 base 字节一致；未新增第二套计数、表、端点或排队器。
- Playground 仅对 `key_concurrency_exceeded` / `tenant_concurrency_exceeded` 精确匹配显示“未触达上游”声明；未知/非 JSON/空/语法错误/缺字段保留 HTTP 状态；200 已开始流的错误帧走真实中断文案，不含“未触达上游/不计入 RPM”。
- 单次请求：浏览器按 `gatewayRequests` 增量断言 1；React 按 `fetchMock` 调用次数断言 1。
- 清空限额：服务端回读要求 `limits` 为对象且 `Object.hasOwn(limits,'concurrency') && limits.concurrency===null`，再断言该 Key 行 `0 / 不限`。
- 零上游派发：`upstreamDispatches` 先断言 `dispatches` 为非负整数，再做前后相等比较。
- 超时释放：`AttemptTimeout=100ms < TotalTimeout=10s`，缩短 `Cooldown` 并在在途归零后等待冷却届满再断言 200；探针自带 10s `context.WithTimeout`。
- 子进程：stderr 并入排空管道，`drained` 后 `Wait()`，单次收割，崩溃前请求结果经缓冲 channel 回主协程并断言非 2xx。

## F. 未验项

- 真实供应商并发：Not Run（无凭据/无真实响应）；受控上游非供应商集成证据。
- 向量 / Embeddings：Not Run / 待集成（入口不存在）。
- 完整 `make verify` 未在本候选执行（登记固定回归 `verify-change` 已 exit 0；其余项为主机监听或未改模块）；建议合并/PR CI 主机补齐。
- 同版 OCR 双工具审查：Not Run / 未放行（历史第 35 步 `review-pair.json` 属候选 `607c9174`，不适用本候选）。
- 多实例/分布式额度：非目标。
