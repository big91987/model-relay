# 同版本回执摘要（QA 复核用）

## 自动化回归（节点 tests，执行 12）

- 命令：`make verify-change`（增量选测，`go run ./tests/verify -change`）
- exit_code：0；gate_exit：0；failed_commands：0
- 选测组：`full-quick`（含 format-check、go mod verify、vet、quick-go-test、build、frontend-test、browser-quick）、`go-tests-browser`、`go-relay`
- `full-quick` 内的 `browser-quick` 以真实 Go 服务在 1280/1440/390 运行 `console-real-go-ui`，产出 `after-usage-summary-{1280,1440,390}.png`
- source_unchanged：true；candidate_unchanged：true
- working_tree_sha256：`19c1e69dea1c0d6e79e1304fb02ede770b7a4b1c574f55e899e246f29e76394f`
- 回执目录：`test-results/verification/20261202T162350Z-2057979815/`（`state.json`、`verify.log`、`browser/`）
- 关键用例实际通过：`TestConsoleSummariesUsageModelIdentityReconciliation`、`TestConsoleSummariesUsageModelIdentitySnapshot`、`TestModelIdentityMigrationBackfill`、`TestConsoleSummariesUsageTotalsScope`、`TestConsoleSummariesUsageTotalsFailures`、`TestConsoleSummariesExportOwnershipContract`

## 架构审查（节点 code_review，执行 13）

- exit_code：0；review_mode：incremental
- architecture_model_status：no_findings；regressions：0；baseline_findings：0；unresolved：0；advisories：0
- model_called：true；model_batches：1/1
- source_unchanged：true
- tool_exit_codes.archcheck：0
- base：`57cf53f1dda6421146aefa717009503946ae8f48`

## 版本一致性（QA 核对）

- 候选源码最后一次修改为 `internal/relay/console_summaries_test.go`（本地 2026-12-03 00:23），早于 tests 节点开始（00:23:50）；此后源文件未再变化。
- 本节点独立复跑针对同一工作树的 gofmt/build、定向 Go 用例与 archcheck，结果一致（见同目录日志）。
