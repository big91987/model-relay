# 架构审查返工证据（第 2 轮）

- Run：`3b656f638c9b1c72f1ce6ca8b727c201`；节点 development；执行 11；日期 2026-12-03
- 触发：节点 `code_review` 执行 10 返回非零（架构模型审查有发现）
- 基线：main `4fa636bc54aedffe5795f421e320f30bda75dde1`
- 审查候选：`746bb3c8f3487f4c38f36c4116ffd7c3c46b1f00`（本地不可变审查快照）
- 本轮结论：5 条发现已逐项返工；模型复审仍需平台 `code_review` 在本次候选上重跑。

## 1. 审查回执与报告核对

| 项 | 实际值 |
|---|---|
| exit_code | 10 |
| architecture_model_status | findings |
| review_mode | incremental |
| baseline_findings | 0 |
| regressions | 5（4 条 `new_or_extended`，1 条 `worsened`） |
| advisories / unresolved | 0 / 0 |
| static rules（archcheck） | exit 0，`static_regressions=0` |
| source_unchanged | true |
| model_called | true（1/1 batch） |
| report_files.archcheck | `harness-output/architecture/latest-report.json` |
| report_files.comparison | `harness-output/architecture-disposition.json` |

已核对两份报告：`latest-report.json`（base snapshot `916c906…`、candidate `c593de5e…`、34 个 changed paths、`static_regressions=0`）与 `architecture-disposition.json` 的 findings 计数一致（5 条 model finding）。基线为 0，5 条均由本需求新增代码/文档引入或加重，没有主干既有问题。`unresolved=0`，无阻塞项。

## 2. 逐项说明与处置

### F1 `business_rule_ownership`（new_or_extended）

- 性质：`speech_api.go` 在传输层内联受理调用，`speech_accounting.go` 维护了第二套 tenant/key 受理循环（tenant active、calls、RPM、concurrency、budget 直接调用 `limitsFor`/`usageFor`/`overLimit`）；`speech_api.go` 自行做 schema 门槛判断；音频路由内联 tenant/可见性 SQL。
- 处置：
  - `accounting.go` 新增唯一受理解 `admitReservation`（tenant 激活、calls/RPM/TPM/并发/硬预算、`admissions` 行写入）。token 网关与语音都调用它；语音通过 `admissionRequest.Tokens=nil` 表达“TPM 不适用”，不再复制限额循环。
  - `speech_accounting.go` 的 `admitSpeech` 只把字符数换算为预留费用并委托 `admitReservation`；文件仍不持有 SQL。
  - schema 门槛谓词移入 `speech_policy.go` 的 `speechSchemaReady`；授权链 `speechAuthorizedModel` 也移入 policy（与 `videoAuthorizedModel` 同层），传输只映射状态。
  - 请求级可见性移入 ledger owner：`ledger_export.go` 的 `requestLedgerTenant` 与 `requestLedgerVisible`（复用 `requestLedgerFrom` 与 `reportVisibility.predicate()`）。
- 邻近行为：token 网关的受理错误顺序与限制语义保持不变（`admissionTenant` 早检查保留）；语音价格发布规则不变。

### F2 `gateway_request_lifecycle`（new_or_extended）

- 性质：合成流程的事务顺序、受理、幂等声明、厂商调用后的两个 finish helper 都放在 HTTP adapter，形成“传输层拥有 attempt 生命周期”的观感。
- 处置：新增 `internal/relay/speech_lifecycle.go` 作为语音能力的应用用例 owner，集中持有：授权顺序、校验、价格解析、Key 级幂等声明、单次厂商调用（严格在事务外）、`settleSpeechSynthesis` 单次结算事务、补录事务与音频读取用例。两个 finish helper 合并为一个 `settleSpeechSynthesis`，内部按成功/失败分发到存储写入函数。
- `speech_api.go` 只剩路由、解码、错误码→HTTP 状态与响应字节写出，无事务、无 SQL。
- 邻近行为：厂商调用仍脱离客户端 context（`context.WithoutCancel` + 超时）；幂等重放与并发首提交读回逻辑保持。

### F3 `gateway_upstream_separation`（new_or_extended）

- 性质：结算/补录路径在存储层内直接做字符金额计算与已出账期判断，存储边界被当作 policy 接口使用；音频可见性 SQL 还在传输层。
- 处置：
  - 字符金额规则移到 `speech_accounting.go` 的 `speechChargeAmountsFor`；存储 `writeSpeechSuccess`/`writeSpeechReconciliation` 只写调用方给定量。
  - 已出账期判断移到 `billing.go` 的 `billPeriodClosed`，token、legacy 与 speech 补录共用；`speech_store.go` 不再查询 `bills`。
  - 价格解析/费率快照/生命周期读取仍在声明的存储 owner `speech_store.go`；补录的 pending/state/revision 决策移到 lifecycle，存储只做写入。
  - 传输层不再包含任何 SQL（含可见性）。
- 邻近行为：补录拒绝码与顺序（`revision_conflict` → `not_found` → `speech_reconciliation_not_pending` → `closed_bill_requires_correction`）保持。

### F4 `frontend_features`（new_or_extended）

- 性质：`shared/api.ts` 新增 `requestWithHeaders`，注释直接写明“speech page uses it”，把具体页面/头名写进业务中立传输层。
- 处置：删除 `requestWithHeaders`；`ApiClient.request` 增加可选的调用方声明非秘密头参数（与既有 `stream(path, init)` 的调用方头模式一致）。`X-Console-Key-ID` 名称由 `features/speech.tsx` 自己持有，shared 文件不再出现该头名或语音字样。
- 持久回归：`web/tests/api.test.ts` 新增“caller-declared headers pass through neutral transport”。

### F5 `state_ownership`（worsened）

- 性质：speech 新增了第二份 `models.kind` 重建序列（count → exec → count → validate），且升级的 `foreign_keys_off` 被放宽为 `from < target`。
- 处置：
  - `model_identity_schema.go` 新增唯一重建 seam `rebuildModelsKind(transaction, ddl)`（计数守恒 + `validateModelKinds`）；`video_schema.go` 与 `speech_schema.go` 只提供各自冻结 DDL，不再各自实现序列。
  - `speech_schema.go` 提供单一 schema-8 步骤 `applySpeechSchema`（重建 + DDL + 探针）；`store.go` 新装路径与 `upgrade.go` 1–7→8 路径都只调用这一入口。
  - `upgrade.go` 的外键 pragma 由 `model_identity_schema.go` 的 `modelsRebuilt(from,target)` 按真实重建步骤（schema 5–8）判定，删除 `from < target` 的笼统条件。
- 邻近行为：schema 5/6/7 的既有迁移 DDL 与守恒断言不变；新装 schema 8 与升级后 `model_id`/`display_name` 保留不变（既有迁移用例通过）。

## 3. 持久回归（均已进入既有 go-relay / node-react-components 组）

| 用例 | 覆盖 | 修前行为 |
|---|---|---|
| `TestSpeechTransportOwnsNoSql` | `speech_api.go` 不含 SQL；可见性 SQL 只在 ledger owner；ledger 暴露两个函数 | 修前 `speech_api.go` 内联 `QueryRow` → 失败 |
| `TestSpeechAdmissionReusesGatewayGate` | 共享 `admitReservation`/`generationOperation`/`claimGenerationOperation` 存在；`speech_accounting.go` 无限额循环与 SQL；`speech_store.go` 不持有第二个幂等表 | 修前 `speech_accounting.go` 含 `limitsFor/usageFor/overLimit` → 失败 |
| `TestModelKindRebuildHasOneOwner` | 单一 `rebuildModelsKind`/`modelsRebuilt`；video/speech schema 不再自建序列；store/upgrade 都调用 `applySpeechSchema`；upgrade 无 `from < target` | 修前 speech_schema 自建序列、upgrade 用 `from < target` → 失败 |
| `web/tests/api.test.ts` 新增用例 | `request` 透传调用方声明的非秘密头 | 修前 `request` 无该参数/不透传 → 失败 |
| 既有 `TestSpeech*`（9 个顶层用例） | 生成/试听/下载/幂等/失败矩阵/租户隔离/保留/补录/重启恢复/价格归属 | 继续通过 |

## 4. 本轮实际执行

| 命令 | 结果 |
|---|---|
| `gofmt -l cmd internal tests` | 无输出 |
| `go build ./...` | 通过 |
| `go vet ./...` | 通过 |
| `go test ./internal/relay -run '^TestSpeech\|^TestModelKindRebuild' -count=1` | 通过（12 个顶层用例） |
| `go test ./internal/relay -run 'TestMetering.*InProcess\|TestPlaygroundSelectedKeyInProcess\|TestConsoleResourceDimensionsInProcess\|TestConsoleSharedResourcesInProcess\|TestConsolePauseUsageInProcess\|TestConsoleAccountingInProcess\|TestConsoleGovernanceInProcess\|...'` | 通过（受理解/余额/并发相关定向回归） |
| `go test ./internal/relay -run 'TestConsoleMigration\|TestVideo\|TestSpeech\|TestModelIdentity\|TestConsoleFavorites\|TestConsoleGovernance\|TestConsoleSummaries\|TestMetering\|TestModelKind' -skip 'ActualHTTP\|RealHTTP'` | 通过 |
| `go test ./internal/relay -count=1 -skip 'ActualHTTP\|RealHTTP'` | 仅 44 处 `127.0.0.1:0` 监听被沙箱拒绝（19 个顶层用例），无断言失败、无 panic；与返工前同环境已知限制一致 |
| `go test ./tests/verify ./tests/realprovider -count=1` | 通过 |
| `go test ./tests/browser -count=1` | 沙箱禁止 `httptest` 监听（`TestContinuousUpstreamRelayHTTP` 的 `NewServer`）；断言未执行，交宿主固定 Connector |
| `./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` | 通过 |
| `./node_modules/.bin/vitest run --config web/vite.config.ts` | 通过：24 文件 / 154 测试 |
| `make console-build` | 通过（内嵌资产刷新，`TestConsoleAssetsMatchSources` 复跑通过） |
| 项目浏览器工具（scope=default，1280/1440/390） | 三个视口 `console-real-go-ui` 全部通过，含 speech 建模/授权/定价/音色/生成/下载/日志阶段；provider=controlled_http_not_supplier |
| `python3 -I .harness/archcheck/inspect_project.py` | `conformant`，snapshot `44c037cea8b62469a5f12a34efcdd8d749668d4117db5ffb8171d60a96b71968` |
| `make verify-change` | 本轮未在开发沙箱执行；受控 HTTP/browser 与真实语音阶段交宿主固定 Connector |

## 5. 尚缺证据与后续

- 模型复审：本地无 `CODE_REVIEW_*` 私有配置，需平台 `code_review` 在本次候选上重跑，确认 5 条 finding 归零。
- 固定回归与真实语音：交 `tests` 节点在宿主重跑 `make verify-change`；`real-speech-private` 入口与私有引用未改，成功回执沿用执行 6 的宿主证据，独立 QA 核对同版 `real_speech`。
- 本轮为后端结构/文档与前端传输签名返工，页面 DOM、文案、交互与截图场景未变；沿用执行 5/6 的 before/after 截图，并用本次三视口实跑确认旅程仍通过。
- 私有 MiniMax 引用未进入任何截图、日志、报告或归档；本轮所有命令未读取/回显该文件。

## 6. 同轮补充：AC-5 真实语音字符/金额一致性

- 用户补充指出执行 9 真实回执的两个取证缺口：`recordOK` 未比较合成响应与同 Request ID 详情的字符/金额，报告把 `*int64` 打成地址，详情顶层 `fee_status` 为空（详情接口不投影）。
- 处置（不改生产接口、不增加真实调用）：类型化读取响应/详情，逐项比较响应 `usage_characters`/`confirmed_characters`/`fee_micro_usd`/`cost_micro_usd` 与详情 `usage_characters`/`confirmed_characters`/`charge_entries.characters`/`fee`/`cost`，并按测试费率校验应计金额；报告输出脱敏实际数字与一致性；指针统一 `int64Text`。
- 受控证明：`TestSpeechBillingComparisonCatchesMismatches`（11 类偏差）与 `TestSpeechBillingComparisonReadsProductFields`（生产同形 JSON）；新增 `go-tests-realprovider` Change 组使受控断言进入固定回归；`real-speech-private` post 组与私有引用门槛不变。
- 证据与保留回执：`development/evidence/realprovider-speech-ac5.md`（原宿主回执 32 字符 / fee 32 / cost 16 保留）。
