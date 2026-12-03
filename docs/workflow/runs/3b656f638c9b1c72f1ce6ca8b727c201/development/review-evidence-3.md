# 架构审查返工证据（第 3 轮）

- Run：`3b656f638c9b1c72f1ce6ca8b727c201`；节点 development；执行 18；日期 2026-12-03
- 触发：节点 `code_review` 执行 17 返回非零（架构模型审查有发现）
- 基线：main `4fa636bc54aedffe5795f421e320f30bda75dde1`
- 审查候选：`2f96d6fe3df2a30f98eaf8b152699f6898553a0c`（本地不可变审查快照 "Local immutable review candidate"）
- 本轮结论：3 条 finding 均为本需求候选新增/扩展；已在候选上完成结构返工并新增持久回归。模型复审仍需平台 `code_review` 在返工后的候选上重跑。

## 1. 审查回执与报告核对

| 项 | 实际值 |
|---|---|
| exit_code | 10 |
| architecture_model_status | findings |
| review_mode | incremental |
| changed_paths | 38 |
| baseline_findings | 0（主干无同类既有 finding） |
| regressions | 3（均为 `new_or_extended`） |
| advisories / unresolved | 0 / 0 |
| static rules（archcheck） | exit 0，`static_regressions=0` |
| source_unchanged | true |
| model_called | true（1/1 batch） |
| source_inventory_sha256 | `7affc9d4bda1c319637ee6cc4ce7d8a8e651c10fd1c7b085954c384b3a69ec5f` |
| report_files.archcheck | `harness-output/architecture/latest-report.json` |
| report_files.comparison | `harness-output/architecture-disposition.json` |

已核对两份报告：`latest-report.json` 与 `architecture-disposition.json` 字节一致（各 23,500 字节，`diff` 无输出）；`base_snapshot=916c906c…`、`candidate_snapshot=44c037ce…`、38 个 changed paths、`static_regressions=0`，`findings` 3 条与回执计数一致。`unresolved=0`，无阻塞项。`review.json` 的 `candidate` 是平台不可变快照提交 `2f96d6f`，`candidate_snapshot` 是源码清单摘要，两者指向同一候选工作树。

## 2. 逐项说明与处置

### F1 `business_rule_ownership`（new_or_extended）

- 审查要点：`admitReservation` 抽出为共享门后，喂给它的预留金额规则仍分裂——token 路径在 `admitWith` 内计算 fee bounds，语音在 `speech_accounting.go` 的 `admitSpeech` 里用 `microReserve` 自算字符费用。字符会计模块因此承担了受理费用推导，两个能力各自的费用算法必须保持一致。
- 归属：本需求新增代码引入（主干 `baseline_findings=0`）；不是主干既有缺陷。
- 处置：
  - `accounting.go` 新增唯一的预留金额规则 `reservationFee`，token 的 `admitWith` 与语音的字符适配都只调用它，预留金额公式只有一处定义。
  - 字符适配 `admitCharacterReservation` 从 `speech_accounting.go` 移入受理 owner `accounting.go`，与 `admitReservation`/`generationOperation` 同层；`speech_accounting.go` 只保留字符计费金额与响应投影，不再推导受理费用、不引用 `admitReservation`/`microReserve`。
  - `admitReservation` 仍是 tenant/key 限额与 `admissions` 行的唯一 owner；语音通过 `Tokens=nil` 表达 TPM 不适用。
- 邻近行为：token 的三候选 fee bounds 排序/取前三求和逻辑未变，`reservationFee` 与原 `microReserve` 逐字节等价；语音预留金额与字符费率快照语义未变。
- 持久回归：`internal/relay/speech_test.go::TestSpeechAdmissionReusesGatewayGate`（扩展）要求 `accounting.go` 暴露 `reservationFee`/`admitCharacterReservation`，且 `speech_accounting.go` 不得出现 `admitReservation(`、`admitCharacterReservation(`、`microReserve(`、`reservationFee(`。
- 修前复验：临时把审查候选中的 `admitSpeech` 放回 `speech_accounting.go` 后，该用例报 `speech accounting must leave admission and fee derivation to the gateway owner: found "admitReservation("`；恢复返工代码后 PASS。

### F2 `state_ownership`（new_or_extended）

- 审查要点：`SpeechRetention`/`SpeechCleanupInterval` 的“零值即产品默认”规则被定义在两个 owner：`New()` 归一化写入 `config.SpeechCleanupInterval`，而工作组件 `cadence()` 在 interval 为 0 时又回退 `speechCleanupDefault`；两处可漂移。
- 归属：本需求新增代码引入；主干视频工作组件只有一个默认 owner，语音没有沿用该单点。核对确认审查成立且更严重：`New()` 归一化后的 `SpeechCleanupInterval` 当时并未传入工作组件，实际生效的只有 `cadence()` 回退——归一化值是死配置，正是漂移风险的实证。
- 处置：
  - `New()` 不再归一化清理周期，只把 `config.SpeechCleanupInterval` 原样传给 `speechRetentionWorker{interval: …}`（与 `videoPolls` 的构造方式一致）。
  - `speech_worker.go` 的 `cadence()` 是清理周期产品默认的唯一解析点；`Config.SpeechCleanupInterval` 注释改为“零值由工作组件解析”。
  - 音频保留窗口 `speechRetentionDefault`（24h）仍只由 `New()` 解析一次，`writeSpeechSuccess` 只消费归一化后的值，无第二回退。
- 邻近行为：`main.go` 仍只注入正向 `--speech-retention`；测试注入 `server.speechRetention.interval` 的 5ms 快跑路径不变；视频工作组件行为未动。
- 持久回归：`internal/relay/speech_test.go::TestSpeechRetentionDefaultHasOneOwner` 要求 `server.go` 不出现清理默认归一化、且把配置透传给工作组件，`speech_worker.go` 保留唯一回退。
- 修前复验：临时恢复 `New()` 中的 `config.SpeechCleanupInterval = speechCleanupDefault` 后，用例报 `server construction must not normalize the cleanup default`；恢复返工代码后 PASS。

### F3 `gateway_request_lifecycle`（new_or_extended）

- 审查要点：`synthesizeSpeech` 自己编排“受理提交 → 厂商调用 → 结算 → 幂等回读（重开独立事务）”，在语音用例内形成第二个请求生命周期实例。
- 归属：本需求新增代码引入；主干 token/embeddings 走 `routedGenerate`/`finish` 的路由+attempt 生命周期，语音没有该路由扇出。
- 事实核对：语音无法复用 `routedGenerate`/`finish`——那条链路绑定候选路由、多次 attempt、SSE 与重试语义，而语音是对单一绑定候选的一次同步厂商调用；主干已有同类先例 `video_api.go` 的创建用例，局部持有厂商调用与终态结算，同时复用共享受理/幂等。审查指出的“第二实例”确实来自本需求，且局部回读政策当时有两处重复。
- 处置（收敛而非另起管线）：
  - 重放投影政策收敛为唯一 owner `speechReplay`，幂等命中与并发首提交竞争共用同一渲染/冲突判定。
  - 成功结算 `settleSpeechSynthesis` 在结算事务内直接渲染响应投影并返回，删除结算后重开事务的独立回读；失败路径行为不变。
  - 生命周期显式复用网关既有 owner：`startSpeechRequest`（请求行形态）、`admitCharacterReservation`/`reservationFee`、`generationOperation`/`claimGenerationOperation`、`requestLedgerVisible`；`speech_lifecycle.go` 不持有 SQL、不写 `request_attempts`、不调用 `routedGenerate`。
- 保留意见：让同步语音改走 token 路由生命周期不是本需求可做的等价替代（会引入不适用的候选路由/attempt 语义）；若架构 owner 要求抽新的跨能力生命周期 seam，属于设计层变更，需交回设计节点。当前实现与主干视频创建用例同构，并在文档中写明归属。
- 持久回归：`internal/relay/speech_test.go::TestSpeechLifecycleOwnsReplayPolicy` 要求 `speechReplay` 单一 owner、结算返回投影、无结算后 `defer readback.Rollback()`，并断言生命周期复用四个网关 owner、不出现 SQL/`routedGenerate`/`request_attempts`。审查报告引用的修前证据即 `settleSpeechSynthesis(...) error` 与结算后的独立回读事务（见 `architecture-disposition.json` 的 C857–C867/C901–C910 证据行）。

## 3. 持久回归与执行

| 用例 | 覆盖 | 本轮结果 |
|---|---|---|
| `TestSpeechAdmissionReusesGatewayGate` | 预留金额规则与字符受理适配的唯一 owner | 修前失败、修后 PASS |
| `TestSpeechRetentionDefaultHasOneOwner` | 清理周期默认的单 owner | 修前失败、修后 PASS |
| `TestSpeechLifecycleOwnsReplayPolicy` | 重放投影单 owner、结算同事务渲染、复用网关 owner | 修复后 PASS |
| 既有 `TestSpeech*`（共 17 个顶层用例，含 11 子例权限矩阵） | 生成/试听/下载/幂等/过期重放/失败矩阵/权限/隔离/保留/重启/补录/价格归属 | 全部 PASS |

| 命令/工具 | 结果 |
|---|---|
| `gofmt -l cmd internal tests` | 无输出 |
| `go build ./...` | 通过 |
| `go vet ./internal/relay ./tests/errorcodes ./tests/verify ./tests/realprovider` | 通过 |
| `go test ./internal/relay -run '^TestSpeech' -count=1` | 17 个顶层用例 PASS（8.77s） |
| `go test ./internal/relay -run '^(TestSpeech|TestMetering|TestConsoleAccounting|TestConsoleGovernance|TestConsoleMigration|TestVideo|TestModelIdentity|TestConfiguration|TestConsumption)' -skip 'ActualHTTP\|RealHTTP' -count=1` | 通过（14.14s） |
| `go test ./tests/errorcodes ./tests/verify ./tests/realprovider -count=1` | 通过（errorcodes/verify/realprovider 均 ok；真实用例无私有配置时仍 Skip，不计费） |
| `python3 -I .harness/archcheck/inspect_project.py` | `conformant`，snapshot `321eb65858dc2d6bf3f57c362b386620baa22234af020ac26c1a075d9570c877`（返工后候选；审查快照为 `44c037ce…`） |
| 项目浏览器工具 scope=1280 / 1440 / 390 | 三视口 `console-real-go-ui` 全部 passed（provider=controlled_http_not_supplier）；1280/390/1440 均重新生成 `speech-form-*`/`speech-result-*` 截图，语音页生成、试听、下载、日志入口可见 |

视觉证据按当前候选重拍（同场景、同视口、同主题、同受控数据）：`development/evidence/speech-after-overview-1280.png`、`speech-after-form-1280.png`、`speech-after-form-390.png`、`speech-after-result-1280.png`、`speech-after-result-1440.png`；基线 `speech-before-overview-1280.png` 不变。本轮无用户可见视觉/交互改动，截图仅刷新为同一返工候选。

## 4. 仍缺证据与后续

- 模型复审：本地无 `CODE_REVIEW_*` 私有配置，需平台 `code_review` 在返工后的候选上重跑，确认 3 条 finding 归零或仅剩已说明的设计层保留意见。
- 固定回归：交 `tests` 节点在宿主重跑 `make verify-change`（含 schema/迁移/全包与既有 `real-speech-private` post 组）。本轮未改 provider、`tests/realprovider` 或私有引用，未发起真实计费调用。
- 独立 QA：按同版回执复验 AC-1～AC-11；真实 MiniMax 仍由宿主固定 Connector 用工作区私有引用运行 `TestRealProviderSpeechPrivateReference`。
- 未决：无产品语义问题；F3 的跨能力生命周期 seam 若被架构 owner 坚持，需设计节点决策，不在本需求内自行扩张。
