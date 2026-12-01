# 【测试补齐】聊天与向量 Key 速率限制验证覆盖补齐（Issue #146）

用户用同一把 API Key 调用普通聊天与文本向量时，需要看到一致的 Key 限流行为（次数/RPM/TPM）与用量口径，但向量路径此前缺少对应的受控验证，次数自然月窗口恢复更是两端点都无用例。本 PR 先核对已合入的 main `e7ff735`（PR #145 之后）实现：聊天、SSE 与向量共用同一条 `Store.admit` 限额路径，三维语义无行为分歧，差距全部是验证覆盖缺口（D1–D7 向量路径 + D8 月窗恢复）。本 PR 只补这些测试，**产品代码零改动**——同一把 Key 的限流行为与用量口径保持不变，但现在聊天与向量两侧都有完整受控证据。

关联 Issue：#146（批次 #81 第 03 项，承接 #84）<https://github.com/big91987/model-relay/issues/146>；基线 main `e7ff735921551a3bd224b880b222e4750b84116b`，分支 `workflow/7326673f98b1824a99f97deed9353493`。

## 改了什么

纯测试新增：两个文件 +671 行、零删改（`git diff` 核实既有函数一字未改）：

- `internal/relay/embeddings_test.go`（+616），6 组新测试函数，均沿用既有 InProcess/ActualHTTP 双入口：
  - `RateDimensions`（D1–D3）：向量 tenant/key 两级 × tpm/rpm/calls 六例拒绝；TPM 用 input-only 等值边界 127（warmup 7 + 预留 120，chat 形状 144 预留在此边界会拒绝，即向量预留不含输出 bound 的实证）。
  - `WindowRecovery`（D4）：向量 RPM 拒后时钟 +1min 恢复接纳，`{Calls:3,RPM:1,TPM:7,Fee:21}`——月计数保留、旧分钟释放。
  - `Competition`（D5）：8 路并发竞争同一限额账户恰 1 接纳、7 拒 request_id 互异、零派发，对齐既有 metering 竞争断言。
  - `KeyIsolation`（D6）：key1 耗尽不泄 key2，两级逐字段之和等于租户池，独立租户第三把 Key 不消费原池。
  - `RotationNonReset`（D6）：轮换后用量逐字段不变，新旧 secret 共享同窗同拒绝边界，revision=2 / generations=2。
  - `FailureAccounting`（D7）：上游 500 已报 usage → 已知结算 pending=0；未报 usage → pending/预留保持（`{TPM:144,Reserved:144,Pending:3}`）；客户端取消 → `canceled/client_canceled`、零重放、并发释放、calls 月计数保留。
  - 另：`vectorUpstream` 增 mode 9/10（500 已报/未报 usage）；新增文件内辅助 `vectorReject`/`vectorContend`/`embedContext`；既有 `embeddingsLimitsMixed` 三处纯增（拒绝派发零增量断言、key 级共窗观察）。
- `internal/relay/metering_regression_test.go`（+55）：文件尾新增 `TestMeteringMonthWindow{InProcess,ActualHTTP}`（D8，chat 双 scope）：等值 2 → 拒 → 时钟跨自然月 → 同 body 接纳 `{Calls:1,RPM:1,TPM:7,Fee:7}` → 再等值再拒，新 period 归零、限额重新武装。

每个拒绝用例均断言 429 `*_exceeded` 信封（`error.code` + `X-Request-ID`）+ 同 id rejected 证据（attempts=0）+ 受控上游派发零增量 + 双 scope 用量逐字段不变（复用 #34 / PR #36 的 `meteringReject` 断言模式）。无新增错误码、状态码、schema、限额类别或 UI 变化（无界面改动，无截图对比）。

## 如何验证

可复现步骤（InProcess 定向复跑任何环境可用；ActualHTTP 需可绑定端口的宿主）：

```bash
# 定向：本轮新增/扩展的进程内顶层用例（-race，约 20s）
go test -race -count=1 -parallel=4 -run '^(TestEmbeddingsRateDimensionsInProcess|TestEmbeddingsWindowRecoveryInProcess|TestEmbeddingsCompetitionInProcess|TestEmbeddingsKeyIsolationInProcess|TestEmbeddingsRotationNonResetInProcess|TestEmbeddingsFailureAccountingInProcess|TestEmbeddingsLimitsMixedInProcess|TestMeteringMonthWindowInProcess)$' -v ./internal/relay

# 项目固定增量回归（按改动选测 core + go-relay 组）
make verify-change
```

实际执行结果（时间序，均 exit 0 为通过）：

1. **研发早期定向检查（沙箱，有失败后修正）**：`make verify-change` 回执 `20261201T154348Z-2058981104`——core 组通过；go-relay 352s 中 **150 项失败，全部为 `real HTTP listener unavailable: bind: operation not permitted`**（该沙箱禁端口绑定，ActualHTTP 入口无法监听；零断言失败、零 race）。修正方式：补本地全量 `go test -race -count=1 ./internal/relay -parallel=4 -skip '<该回执失败清单的 150 项>'` → **ok 221.4s**，覆盖全部 InProcess 用例（含本轮全部新增 InProcess 入口）；skip 名单逐条来自回执，无手工挑选；ActualHTTP 全部交宿主固定回归执行。
2. **宿主固定增量回归**（Connector 执行 6，回执 `test-results/verification/20261201T155647Z-93725442`，go1.27.4）：`go run ./tests/verify -change` exit 0；选测 core（format-check / vet / build 全过，console build `4e97171bc3a1`，node v26.13.0）+ go-relay（`go test -race -count=1 ./internal/relay -parallel=4` → **ok 497.1s**，含全部新增 ActualHTTP 入口——RateDimensions/WindowRecovery/Competition/KeyIsolation/RotationNonReset/FailureAccounting/MonthWindow 的宿主入口——与全部既有 ActualHTTP 回归）；选测命中 `relay-go-tests` 规则，触发路径 `internal/relay/embeddings_test.go`；`source_unchanged=true`；工作树 SHA-256 `1d4e92ad544b01c3…09c98`。
3. **架构审查**（执行 7）：exit 0，`architecture_model_status=no_findings`，advisories/regressions/unresolved 均 0，review_mode=incremental（改动全为 `*_test.go`，属 archcheck 排除范围，无新包边界，architecture.json 不需更新）。
4. **独立 QA**（执行 8）：独立运行 8 个进程内顶层测试（7 组新增 InProcess + 扩展后的 mixed），含子用例共 **20 条 PASS、0 FAIL、0 DATA RACE**（-race，19.9s）；`VECTOR_*` / `METERING_*` 证据行齐备；AC-1.1–AC-6.1 逐条通过。QA 沙箱禁端口绑定，新增 ActualHTTP 入口由同版宿主回执覆盖、未由 QA 直接执行（已在报告声明）；同版链由文件指纹与 mtime 核实（改动文件 15:40/15:43 UTC 早于宿主回归启动 15:56 UTC）。报告：[qa/acceptance-report.md](qa/acceptance-report.md)，脱敏日志（14.5 KB，无凭据）：[qa/independent-inprocess-verification.log](qa/independent-inprocess-verification.log)。
5. **人工确认**（执行 9）：route=next，按既有授权确认交付。

实现级修正（语义不变，记录于[实现记录](development/implementation.md)并经 QA 在 diff 与实测中核实）：设计三处数字按实现自洽修正（竞争编排 RPM=3 与占用快照 `{Calls:3,RPM:3,TPM:247,…}` 自洽、在飞 admission `Pending:0` 与 `meteringSafety` 既有口径一致、恢复后 Calls=3 的算术修正——被拒不产生 admission）；两处 fixture 级实现选择（FailureAccounting 三 case 用独立 fixture 子测试防全窗累计污染、轮换尾部改 rotated key 单 key 详情断言）。

## 说明与限制

- **产品代码零改动**：`Store.admit` 五维检查循环、`overLimit` 等值语义（余量内接纳、等值后下一单位拒绝）、窗口口径（calls=自然月 / RPM·TPM=自然分钟）、错误码清单与全部既有断言未触碰、未弱化。
- **受控上游，不充当真实厂商证据**：全部用例使用明确标注的受控测试上游（#34 / PR #36 资产）。Key 速率限制属网关本地行为，真实供应商限流验证不在本项范围（AC-6.1，本 Run 无新增真实厂商验证）；上游自身 429 的既有映射 `upstream_rate_limited` 未动。
- **批次边界**：在途上限（批次 17）与金额预留（批次 08）的验收主体不变，本项仅保持交互语义——向量在途按 input-only 预留计入 TPM 观察与并发占用已再次实证（127 等值边界 + 竞争用例 Concurrency/Reserved 快照）。
- **本地监听限制**：端口绑定受限环境中 ActualHTTP 入口按既有 `skipWithoutListener` / `localServer` 约定跳过并在报告中注明，须在宿主执行；项目固定回归 `make verify-change` 已含该宿主执行。
- **阶段耗时与等待**：研发沙箱定向 352s + 本地补充 221.4s；宿主固定回归门禁 15:56:59–16:06:30 UTC（go-relay 497.1s）；QA 独立实测 19.9s。等待一项：上一轮研发启动前平台进程身份校验失败，按用户指示（执行 5）沿用既有需求/设计继续，无范围变化。
- **PR 与合入**：本文件为草稿 PR 正文，由发布 Connector 提交推送并创建；合入提交与合入证据以实际发生为准，本 Run 不提前声明合入事实。无待用户裁决事项。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
