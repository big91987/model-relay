# 架构审查返工证据（第 1 轮）

- Run：`3b656f638c9b1c72f1ce6ca8b727c201`；节点 development；执行 8；日期 2026-12-03
- 触发：节点 `code_review` 执行 7 返回非零（架构模型审查有发现）
- 基线：main `4fa636bc54aedffe5795f421e320f30bda75dde1`
- 候选（审查时）：`08b93cf39f0932086407887e4a4f5b4ea26cf52e`

## 1. 审查回执与报告核对

| 项 | 实际值 |
|---|---|
| exit_code | 10 |
| architecture_model_status | findings |
| review_mode | incremental |
| baseline_findings | 0 |
| regressions | 3 |
| advisories / unresolved | 0 / 0 |
| static rules（archcheck） | exit 0，无规则违规 |
| source_unchanged | true |
| model_called | true（1/1 batch，deepseek-flash） |
| report_files.archcheck | `harness-output/architecture/latest-report.json` |
| report_files.comparison | `harness-output/architecture-disposition.json` |

已核对上述两份报告（`latest-report.json` 20.4 万字节级内容中 3 条 model finding；`architecture-disposition.json` 与 `harness-output/review.json` 的计数一致）。3 条发现均为 `disposition=new_or_extended`；因基线为 0，它们全部由本需求新增文档/代码引入，没有“主干既有”发现。`unresolved=0`，无阻塞项。

## 2. 逐项说明与处置

### F1 `business_rule_ownership`（C93/C95/C97/C101/C108/C113/C116）

- 性质：本轮新增。`manageModelFinance` 的语音分支把“字符费率非空、Token 费率为零、候选间租户字符费率一致、费率范围”写在 HTTP handler 内；读取侧 `speechPriceFor` 又复制了一份字符费率有效性判断，规则归属偏离 policy 模块。
- 处置：语音价格行规则移入 `internal/relay/speech_policy.go`：
  - `speechPricePublishError(price, first)` 统一发布侧形态/一致性/范围判定；
  - `speechCharacterRateValid` / `speechCharacterRatesValid` / `speechStoredCharacterRates` 作为范围与有效性的唯一定义，发布侧与 `speechPriceFor` 读取侧共用；
  - `speechPriceRowView` 作为读取/发布投影的同一规则（语音行只暴露字符费率、Token 行只暴露 Token 费率）；
  - `console_api.go` 只映射公开错误码与调用投影函数，不再持有语音价格规则；
  - catalog 的“按 kind 只发布一组租户费率”与价格单位移入 `video_policy.go` 的共享能力表 `kindTenantRateProjection`/`kindRateUnit`，与 `kindCapabilities` 同处。
- 邻近行为：Token 模型的既有价格发布规则未改；错误码优先级保持（`invalid_prices` → `tenant_rates_must_match` → `invalid_rate`）。

### F2 `standards_alignment`（C17，console-architecture）

- 性质：本轮新增文档与实现边界不一致。文档声明 `speech_accounting.go` 只做字符预留/结算，但价格解析、受理写入、幂等与 charge 读取 SQL 实际在 `speech_accounting.go`；另文档把 `kindCapabilities` 的 speech 分支误归到 `speech_policy.go`（实际在共享的 `video_policy.go`）。
- 处置：
  - 运行期 SQL 全部集中到 `internal/relay/speech_store.go`（价格解析、`admissions`/`request_prices` 写入、`generation_operations` 幂等、`charge_entries` 读取、`requests` 生命周期读取）；`speech_api.go` 不再直接查询语音状态/生命周期行；
  - `speech_accounting.go` 只保留字符预留/结算规则、限制判定与响应投影，文件内无 SQL；
  - `docs/engineering/console-architecture.md` 按实际文件归属重写模块说明，并更正 `kindCapabilities` 归属。

### F3 `standards_alignment`（C30，sqlite-lifecycle）

- 性质：本轮新增。失效文档未说明语音表 SQL 与字符计费规则分别由哪个文件持有（`speech_schema.go`/`speech_store.go`/`speech_accounting.go`/`store.go` 的关系）。
- 处置：`docs/engineering/sqlite-lifecycle.md` 的 schema 8 段落补充“语音 SQL 的单一归属”：DDL/重建/探针在 `speech_schema.go`，`store.go` 与 `upgrade.go` 只编排；运行期 SQL 全部在 `speech_store.go`；`speech_accounting.go` 不持有 SQL。`store.go` 安装点加注释标明仅做编排。

## 3. 持久回归

- `TestSpeechPricePublishRuleIsOneOwner`（`internal/relay/speech_test.go`）：覆盖发布侧六种形态/一致性/范围结果，以及读取侧同一有效性函数对合法、缺失、越界存储值的判定。
- `TestSpeechStorageOwnershipContract`（`internal/relay/speech_test.go`）：语音表语句只允许出现在 `speech_store.go`/`speech_schema.go`，且 `speech_accounting.go` 不得出现事务 SQL 调用。该用例在修改前会因 `speech_accounting.go` 持有 SQL 而失败。
- 既有 `TestSpeechAuthorizationAndPricingGates` 继续覆盖 HTTP 入口的“语音模型拒绝 Token 价、Token 模型拒绝字符价”。

## 4. 本轮实际执行

| 命令 | 结果 |
|---|---|
| `gofmt -l`（改动文件） | 无输出 |
| `go build ./...` | 通过 |
| `go vet ./internal/relay ./tests/...` | 通过 |
| `go test ./internal/relay -run '^TestSpeech' -count=1` | 通过（9 个顶层用例） |
| `go test ./internal/relay -run 'TestSpeech\|TestConsoleGovernanceInProcess\|TestConsoleResourceDimensionsInProcess\|TestConsolePeopleScopeInProcess\|TestConsolePauseUsageInProcess\|TestModelFavorites\|TestModelKind' -count=1` | 通过（覆盖 catalog/价格投影与既有管理面） |
| `go test ./internal/relay -skip 'ActualHTTP\|RealHTTP' -count=1` | 仅 44 处 `127.0.0.1:0` 监听被沙箱拒绝（19 个用例），无断言失败、无 panic；与返工前同环境的已知限制一致 |
| `go test ./tests/verify ./tests/realprovider -count=1` | 通过 |
| `python3 -I .harness/archcheck/inspect_project.py` | `conformant`，snapshot `c593de5e9f06e76a30044e16a3db95dfadddb1a60ba6a7e06c77746b7b3c4b5a` |
| `make verify-change` | 本轮未在开发沙箱执行；受控 HTTP/browser 阶段仍需宿主固定 Connector，交自动化回归节点 |

## 5. 尚缺证据与后续

- 模型复审：本地无 `CODE_REVIEW_*` 私有配置，无法在本节点重跑模型审查；需由平台 `code_review` 在本次候选上重跑，确认 3 条 `new_or_extended` 归零。
- 固定回归与真实语音：交 `tests` 节点在宿主重跑 `make verify-change`；真实语音用例与脱敏报告沿用执行 5/6 的 `real-speech-private` 机制，本次返工未改该路径。
- 本轮为后端结构与文档返工，无界面视觉/交互变化；沿用既有 before/after 截图（`development/evidence/speech-*.png`）。
