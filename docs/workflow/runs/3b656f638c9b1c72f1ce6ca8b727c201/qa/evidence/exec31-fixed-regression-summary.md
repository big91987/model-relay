# 同版固定 Change 回归回执复核（QA 执行 31）

- 回执目录（仅本地，`test-results/` 被 Git 忽略）：`test-results/verification/20261203T015444Z-3273275145/`
- 命令：`make verify-change`（tests 节点执行 29；`go run ./tests/verify -change`）
- 基线 HEAD：`4fa636bc54aedffe5795f421e320f30bda75dde1`；项目改动全部在工作树（本 Run 的候选方式）
- 候选工作树摘要：`source_before` = `source_after` = `working_tree_sha256=bdb38e385ae3d4b159f4f1bbe06833ef1c0a973498ffe5c713ad0e486d9f494a`
  （273 files；QA 本轮重跑 `go run ./tests/evidence` 得到同一摘要，见本文件末节）
- `gate_exit=0`、`exit_code=0`、`GATE_END exit=0 failed_commands=0`、`source_unchanged=true`、`candidate_unchanged=true`
- `verify.log` 1,111,380 字节，`log_sha256=e39a396fb5b5a10f4e0e0a405708ea5b1413a69f760694a91c1f5c59bb2dae99`，未截断
- 依赖回执：playwright 1.59.1 / react 19.3.1 / vite 7.3.8 / typescript 5.9.3 / Chromium 147.0.7727.15（candidate/node_modules）

## 执行组

| 组 | 退出码 | 实际耗时 | 备注 |
|---|---|---|---|
| `full-quick: make verify-quick-gates` | 0 | 243.9s | format / go mod verify / vet / quick-go-test / build / frontend / browser-quick |
| `go-tests-browser: go test -race ./tests/browser` | 0 | 21.4s | |
| `go-tests-realprovider: go test -race ./tests/realprovider` | 0 | 2.9s | 受控断言；无私有配置时真实用例 Skip |
| `go-relay: go test -race -v ./internal/relay -parallel=4` | 0 | 704.6s | 含全部 20 个 `TestSpeech*` 顶层用例（11 子例权限矩阵、9 子例故障矩阵等） |
| `real-speech-private`（post） | 0 | 8.4s | 私有配置存在时在受控回归成功后执行一次系统音色查询与一次短文本合成；`REAL_SPEECH status=ran exit=0 config_source=workspace report=real-speech.md` |

## 日志扫描（`verify.log`）

- 顶层 `--- PASS` 261 行；`--- FAIL` 0；`panic:` 0；日志未截断
- 唯一 `--- SKIP: TestConsoleClockRecoveryWorker`——源码注明仅隔离恢复子进程运行，不是语音覆盖缺口
- 20 个 `TestSpeech*` 顶层用例全部 PASS，含本轮架构返工新增的结构契约：
  `TestSpeechLifecycleDelegatesAtomicOperations`、`TestSpeechRuntimeHasOneOwner`、
  `TestSpeechCharacterCountHasOneOwner`、`TestSpeechGrantProjectionLivesWithPolicy`
- 关键相邻/迁移用例 PASS：`TestConsoleMigrationConservation`、`TestVideoSchemaSixMigrationConservesData`、
  `TestExplicitUpgradeConservation`、`TestInstallationRecovery`
- 真实语音：`TestRealProviderSpeechPrivateReference` PASS（5.95s）
- 日志中 `MINIMAX_API_KEY` 与私有文件名出现 0 次；无凭据原文
- 说明（P3，沿用上轮观察，不阻塞）：`full-quick` 的 `cmd-entry` 规则不执行 `cmd/model-relay` 包测试；QA 本轮已独立执行该包的关键部署契约用例（4/4 PASS，见 `exec31-cmd-tests.log`）

## 真实语音脱敏结果（同回执 `real-speech.md`，已复制为 `exec31-real-speech.md`）

- 系统音色查询成功：327 个系统音色，选用 `male-qn-qingse`（青涩青年音色）
- 合成成功：模型 `speech-2.8-hd`，32 字符，MP3 65,652 字节，`audio/mpeg`，`audio_state=ready`
- 平台费用 32 微美元 / 成本 16 微美元（测试费率 1,000,000 / 500,000 微美元/百万字符），`fee_status=confirmed`
- 请求记录：`success`、`usage_unit=characters`；响应 usage=32 / 详情 usage=32 / confirmed=32 /
  `charge_entries` 1 条字符=32、fee=32、cost=16；token 字段 NULL（不适用）；一致性=一致
- 报告不含凭据、上游地址、文本或厂商原文；QA 未新增计费调用（沿用同版固定回归回执）

## QA 同版核对

- QA 重跑 `go run ./tests/evidence`：`working_tree_sha256=bdb38e38…`（273 files），与回执 `source_before/after` 完全一致
- 候选 commit `e950281675faf5f35b087c383bdca373084ff21a`（code_review 执行 30）的 6,381 个文件 blob 与当前工作树逐字节一致（0 不一致、0 缺失）
- 因此本次固定回归回执可作为当前候选的同版证据复用；QA 未重新发起真实计费调用
