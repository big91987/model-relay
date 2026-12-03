# 独立验收报告：视频页接入 Seedance 2.0 文生视频与首帧图生视频（Issue #159）

- 日期：2026-12-03
- Run：`fdd30791c39d28cd78a9468ce0ce495b`，节点 qa（执行 25）
- 验收模式：全量验收（按当前主干 `e2993ea` 重新基线、schema 9 的候选；跨 Go 后端、SQLite 迁移、React 控制台与三视口浏览器旅程）
- 需求/设计：同目录 `../requirements.md`（AC-1～AC-10）、`../design.md`
- 固定回归：tests 执行 23，回执 `test-results/verification/20261203T031451Z-3455193623`
- 架构审查：code_review 执行 24，candidate `17703962898e1c6adc28303d67791431a9d0e4f9`
- 结论：**受控范围 AC-1～AC-7、AC-9、AC-10 通过；AC-8.1 真实方舟核验未验证**。原因两层：候选的真实方舟入口存在可复现的构建路径缺陷（D-1，需研发修复）；本会话沙箱禁止本地端口监听，修复后也需宿主允许本地绑定才能启动真实服务。未用受控结果回填真实结论。**交回研发处理 D-1，随后由宿主完成真实方舟文生/首帧各一次。**

## 1. 被验版本（先锁版本）

| 项 | 值 |
| --- | --- |
| 仓库/分支 | model-relay，`workflow/fdd30791c39d28cd78a9468ce0ce495b` |
| 主干基线 | `e2993eaf02d033fa2aab982c3f6abfb5f1efc558`（main；固定回归与架构审查 base 一致） |
| 候选 | 工作区工作树（含本次全部改动）；实现目标 schema 9 |
| 候选/工作区同版 | `go run ./tests/evidence` 复算 `working_tree_sha256=20a90c14de7b5810065540188b79c4af51664c027a6651cfbe3249d59b4389be`、275 文件、head `e2993ea`，与固定回归 `source_before`/`source_after` 逐字节相同 |
| 架构审查同版 | `git write-tree` = `749be599d2aebef4f8fbc8f4641d144d22611656`；审查候选提交 `1770396…` 的 tree 同为 `749be59…`，parent 为 `e2993ea` |
| 固定回归结果 | tests 执行 23：`GATE_END exit=0 failed_commands=0`、`CLEAN_END gate_exit=0 source_unchanged=true`、`candidate_unchanged=true`；4 组（full-quick 334.8s、go-tests-browser 20.3s、go-tests-realprovider 2.9s、go-relay 708.0s）全部 exit 0；`--- PASS 728`、`--- FAIL 0` |
| 架构审查结果 | code_review 执行 24：mode incremental、changed_paths 20、regressions 0、advisories 0、unresolved 0、baseline_findings 0、`architecture_model_status=no_findings`、model_batches 1/1、exit 0；无基线 finding 需处置 |
| 依赖版本（固定阶段） | go1.27.4 darwin/arm64、node v26.13.0、npm 11.20.0、playwright 1.59.1、Chromium 147.0.7727.15、react 19.3.1、vite 7.3.8 |

## 2. 门禁回执核对

| 门禁 | 回执 | 结果 | 核对 |
| --- | --- | --- | --- |
| 自动化回归（本 Run 正式入口） | tests 执行 23 | 通过 | 选组 `full-quick`、`go-tests-browser`、`go-tests-realprovider`、`go-relay`；`full-quick` 含格式/vet/构建/`console-test`/Node 测试与三视口真实服务旅程；`go-relay` 全包 race 通过；`tests/errorcodes` 因规则外改动触发整套快测；`real_speech.status=not_run reason=private_config_absent`（未注入语音私有配置，不影响本项） |
| 架构审查 | code_review 执行 24 | 通过 | 0 findings、0 regressions、0 baseline findings；上一轮 finding 已关闭（实现记录 §6/§7）；`architecture.json` 未改动；本轮只核对，无新发现需处置 |
| 真实供应商核验 | `tests/realprovider` 方舟入口 | **未验证（Blocked）** | 私有引用已存在，但入口在构建阶段失败（D-1），且本会话禁止本地监听；未发出真实创建请求、未计费。见 `evidence/ark-seedance-unverified.md` |

## 3. 验收矩阵（按 AC）

结果含义：**实测** = QA 本轮亲自运行/操作；**复核** = 同版固定回执/代码与持久用例核对；**未验** = 未执行。

| AC | 结果 | 证据 |
| --- | --- | --- |
| AC-1.1 厂商声明与旧配置兼容 | Pass | `TestVideoProviderMigrationFromSchemaEight`（QA 实测：真实 schema 8 → 9，旧上游/旧任务默认 MiniMax，MiniMax `usage_seconds` 保留、`usage_tokens` 为 NULL）；`TestVideoSchemaSixMigrationConservesData`（5→9）；`TestDeploymentContractAndIdempotentUpgradeCLI`（QA 实测）；固定回执迁移链 |
| AC-1.2 厂商选择与按厂商参数 | Pass | 三视口旅程 `seedance-provider-*`：厂商下拉、模型过滤、`4k`、`adaptive`、300–6000px（实测）；`web/tests/videos.test.tsx`（复核）；截图 `evidence/qa-video-form-seedance-{1280,390,1440}.png` |
| AC-1.3 不可用模型不显示 | Pass | `TestVideoFreshInstallAndKindGates`、catalog 空 provider 投影（固定回执）；组件测试空态/「待配置」；旅程模型无权限显示「供应商模型不可用」 |
| AC-1.4 混配候选拒绝 | Pass | `TestVideoProviderConfigurationAndFeasibility`（混配/Seedance 错模型 400，含“第二个候选禁用仍按混配拒绝”）、`TestVideoProviderRuleOwner`、`TestVideoRouteGateOwnership`；QA 实测 `TestVideo` 全组通过 |
| AC-2.1 Seedance 文生提交 | Pass | `TestVideoSeedanceTextAndFirstFrameJourney`（QA 实测：`/contents/generations/tasks`、模型精确 `doubao-seedance-2-0-260128`、文本项、无 `response_format`）；三视口旅程文生提交成功 |
| AC-2.2 回执、进度、预览、下载 | Pass | 同用例：厂商任务 ID、创建计数 1、详情厂商/实际模型/厂商原始状态、轮询成功、下载字节摘要；截图任务列表显示 Seedance 成功 + `4321 token`，旅程断言下载 sha256 与入库产物一致（实测） |
| AC-2.3 操作标识与拒绝证据 | Pass | 幂等重放返回同一任务（Go + 旅程）；受控拒绝留下 `failed` 任务与脱敏厂商信息；本地拒绝不触达供应商（旅程图片边界） |
| AC-3.1 首帧图片厂商化校验 | Pass | `TestVideoSeedanceImageBoundsAndProviderScopedUpload`（QA 实测：5800px 对 Seedance 合法、对 MiniMax 拒绝；≤30MB、300–6000px、0.4–2.5）；上传携带 `provider`；旅程 280px 图片被拒且未触达供应商 |
| AC-3.2 首帧旅程与隐私 | Pass | 同用例：`role=first_frame` + data URL、防重/状态/恢复/预览下载同口径；代码无提示词/图片/链接日志；旅程首帧成功并可下载（实测） |
| AC-3.3 文生/首帧可区分、MiniMax 保留 | Pass | 列表「输入类型」/详情；既有 `TestVideoFirstFrameJourneyAndInputValidation` 与 MiniMax 两条旅程保留（复核 + 实测） |
| AC-4.1 重复提交至多一个厂商任务 | Pass | 两厂商同操作重放；旅程 `seedance-duplicate-*` 断言创建计数不增（实测） |
| AC-4.2 结果未知与安全读回 | Pass | `TestVideoSeedanceCreateUnknownAndProviderInputContract`（缺 id → `create_unknown`）；`TestVideoFailureMappingRestartAndPollSemantics`；组件测试「提交结果未知」；刷新查回（实测） |
| AC-4.3 重启恢复与厂商绑定 | Pass | `TestVideoTaskProviderBindingSurvivesUpstreamEdit`（上游改协议后任务仍按 Seedance 查询）、`TestVideoRestartConservation`、worker 生命周期用例（固定回执 + QA `TestVideo` 实测） |
| AC-5.1 状态映射与 expired | Pass | `TestVideoSeedanceExpiredAndFailureMapping`（QA 实测：`queued/running/succeeded/failed/cancelled/expired`；`expired`→`failed`+`provider_task_expired` 并停止轮询）；旅程 expired 详情可见 |
| AC-5.2 状态/时间展示与推进 | Pass | 列表状态、详情厂商原始状态/最近状态变更；截图与旅程 queued→succeeded、刷新继续推进（实测） |
| AC-5.3 失败原因与纠正方向 | Pass | `arkCodeFor`/`providerCodeFor` 映射（403 权限、422 内容、402 余额、429 限流、400 参数）；5xx 轮询保持最后状态（固定回执）；旅程中文原因「供应商判定内容敏感」「供应商模型不可用」「供应商任务已超时」 |
| AC-6.1 租户隔离与授权 | Pass | `TestVideoTenantIsolation`（QA 实测：跨租户列表/详情/产物 404、字节不泄漏、未授权提交、跨租户首帧图片拒绝） |
| AC-6.2 费用未知与用量单位 | Pass | Seedance `usage_tokens=4321`、`usage_seconds` 空；MiniMax 秒不变（Go 实测）；截图同时显示 `4321 token`、`6 秒`、费用「未知」 |
| AC-6.3 不产生 token 计费条目 | Pass | 既有 `TestVideoTextJourneyIdempotencyArtifactAndFees`（无 requests/charge_entries，QA `TestVideo` 实测）；本次未改计量/账单路径 |
| AC-7.1 参数域互不串用 | Pass | `TestVideoSeedanceCreateUnknownAndProviderInputContract`（`768P` 对 Seedance 拒绝、`4k`/`adaptive` 对 MiniMax 拒绝）；组件测试两厂商参数域；旅程选项断言 |
| AC-7.2 提示词边界 | Pass | Go：Seedance 7001 码点接受、12001 拒绝；MiniMax 7000 不变；页面「0/12000 字符（传输上限）」+ 官方建议长度提示（截图实测） |
| AC-7.3 相邻能力保护 | Pass | `TestVideoFreshInstallAndKindGates`（video 经 chat/embeddings 能力错配拒绝）；语音旅程保留；Playground 仅 chat（固定回执 + 三视口旅程） |
| AC-8.1 真实方舟文生/首帧 | **未验（Blocked）** | 私有引用存在；入口 `go test ./tests/realprovider -run TestRealProviderSeedanceVideo` 在 `go build ./cmd/model-relay` 处失败（D-1）；绕过入口后本会话 `bind: operation not permitted`。未发出真实请求、未计费、未用受控结果回填 |
| AC-8.2 未验原因与补齐入口 | Pass | `evidence/ark-seedance-unverified.md` 列明缺失条件（入口缺陷 + 本地监听）与修复后入口；未伪造通过 |
| AC-8.3 前后截图与分开记录 | Pass | 研发同场景 1280/390 前后截图已核对（仅 MiniMax：7000/256–5760/W:H → Seedance：12000/300–6000/adaptive/Ark 格式说明），无凭据/完整提示词/图片原文；QA 用本次独立旅程截图另存；本报告分开记录受控通过与真实 Blocked |
| AC-9.1 schema 8→9 迁移 | Pass | `TestVideoProviderMigrationFromSchemaEight`（QA 实测，保留语音记录/字符用量/稳定模型标识/字符价）、`TestConsoleMigrationConservation`、`TestModelFavoritesMigrationFromConsoleSchemas`（1/2/3→9）、`TestModelKindUpgradeFromSchemaFour`（4→9）、`TestModelIdentityMigrationBackfill`（6→9）；失败保留源数据；新装直接 9；`serve` 不自动升级（`TestCLIServeRejectsLegacySchema`，QA 实测） |
| AC-9.2 重启守恒 | Pass | `TestVideoRestartConservation`（配置/密钥/任务/关联/产物保留）；provider 绑定；语音/字符/模型标识回归在固定回执通过 |
| AC-9.3 固定入口与用例落组 | Pass（附 O-1） | `make verify-change` exit 0；新用例进入 `internal/relay`、`tests/browser`、`web/tests` 既有分组；`console.mjs` 既有断言保留；`tests/errorcodes` 129 码；`cmd` 包测试未由固定选组直接执行（QA 已独立复跑，见 O-1） |
| AC-10.1 受控浏览器完整旅程 | Pass | 三视口（QA 实测）：Seedance 文生/首帧提交→轮询→成功→预览→下载，断言固定模型与创建调用次数 |
| AC-10.2 旅程覆盖面 | Pass | 厂商切换/参数、非法图片、防重、刷新查回、内容拒绝/模型无权限/expired、费用未知、纠正重提；服务重启恢复由 Go 集成测试等价验证（O-2） |
| AC-10.3 桌面与 390px | Pass | QA 独立三视口 exit 0、`schema=9`、页面无横向溢出；既有 MiniMax 两条旅程与三视口断言保留 |

## 4. 本轮独立实测（QA 自证）

| 检查 | 结果 | 证据 |
| --- | --- | --- |
| 项目浏览器工具 scope 1280 / 390 / 1440 | 三次均 `console-real-go-ui result=passed`、exit 0、`schema=9` | `evidence/qa-browser-{1280,390,1440}.log`；截图 `qa-video-form-seedance-*`、`qa-video-page-seedance-*` |
| `go test ./internal/relay -run TestVideo -count=1` | ok | `evidence/qa-independent-checks.log` §2 |
| Seedance 文生/首帧、迁移、租户隔离、expired、图片边界（`-v`） | 5 用例 PASS | 同上 |
| `cmd/model-relay` 三个契约测试 | PASS | 同上 |
| `tests/browser` 生产二进制迁移契约（schema2→9） | PASS | 同上 |
| `go run ./tests/errorcodes` | 129 codes | 同上 |
| 候选/固定回执/架构审查同版核对 | 摘要与 tree 一致 | 同上 §1 |
| 真实方舟入口 | 未验证（入口缺陷 + 沙箱监听限制） | `evidence/ark-seedance-unverified.md` |

## 5. 缺陷

### D-1（P2，阻塞 AC-8.1）真实方舟入口无法构建产品二进制
- 位置：`tests/realprovider/realprovider_test.go` 的 `startRealService`（第 73–79 行）。
- 现象：按设计/实现记录给出的入口执行 `go test ./tests/realprovider -run TestRealProviderSeedanceVideo` 时，在发出任何厂商请求前失败：
  `real binary build failed: stat …/tests/realprovider/cmd/model-relay: directory not found`。
- 复现：`(cd tests/realprovider && go build -o <tmp> ./cmd/model-relay)` 失败；在仓库根执行同一命令成功。Go 测试二进制的工作目录是包目录，相对路径 `./cmd/model-relay` 解析错误。
- 影响：AC-8.1 的真实文生/首帧核验无法经既有正式入口完成；`make verify-change` 的 `go-tests-realprovider` 组因未注入引用直接 Skip，不会暴露该问题。
- 期望：以模块根（如 `go list -m -f '{{.Dir}}'`）拼绝对包路径，或把构建命令的 `Dir` 设为模块根；修复后保持“缺引用 Skip + Blocked 报告”行为不变。
- 备注：该模式在 `startRealService` 的既有调用者中同样存在，但本项新增的方舟入口必须可用。

## 6. 观察项（不阻塞）

- **O-1（P3，测试选择）**：`cmd/**` 规则只扩到 `full-quick`，而 `make verify-quick-gates` 不执行 `go test ./cmd/model-relay`；QA 已独立复跑三个契约测试通过。生产二进制迁移边界另由 `tests/browser` 的 `TestMigrationUpgradeTargetContracts` 覆盖。
- **O-2（P3，证据层级）**：浏览器旅程覆盖刷新查回，未在旅程内重启服务；服务重启恢复由 Go 用例验证同一不变量。
- **O-3（P3，测试深度）**：Seedance 未知原始状态分支无独立夹具，共享注解路径由 5xx 轮询用例覆盖。
- **O-4（P3，标识）**：固定回执的浏览器 `coverage` 是通用文案，未逐项列出 Seedance/语音断言；断言实际执行，失败会使 run 非零退出（已核对 `console.mjs`）。
- **O-5（P3，措辞）**：“before”截图是同一候选仅配置 MiniMax 的状态，不是改动前 main 的界面；符合 AC-8.3 的同场景示例，但不应理解为改动前基线。
- **O-6（P3，入口编排）**：`tests/change-rules.json` 只有语音的 `real-speech-private` post 组，方舟真实视频没有对应的私有 post 组；宿主需在受控回归后手动执行一次（修复 D-1 后），否则固定回归永远只 Skip。

## 7. 真实方舟后续（交宿主）

1. 研发修复 D-1 后，在允许本地端口绑定的宿主环境注入私有引用（`test-results/private/ark-seedance.env`，Git 忽略），执行一次：
   `REALPROVIDER_ARK_VIDEO_REPORT=<脱敏报告路径> go test ./tests/realprovider -run '^TestRealProviderSeedanceVideo$' -count=1 -v`
2. 测试内部完成一次真实文生、一次真实首帧图生，模型固定 `doubao-seedance-2-0-260128`；不重复调用、不重复计费。
3. 报告记录实际模型、厂商原始状态、本地任务 ID 前缀、厂商任务 ID 是否落库、进度、产物取回/预览下载、实报 token 用量与费用「未知」；凭据、完整提示词、图片原文、带签名链接不入报告。
4. 失败/无权限按 AC-8.2 记 Blocked；完成前保持 #159 与原 #90 打开。

## 8. 质量趋势与环境

- 新增/回归：Seedance 厂商、schema 9 迁移、厂商化参数与用量、受控方舟夹具、三视口旅程、真实入口（入口缺陷见 D-1）。
- 回归：固定入口 4 组 0 失败（728 PASS / 0 FAIL）；架构审查 0 finding、0 regression。
- 环境限制（不影响受控结论）：本会话 Bash 沙箱禁止本地端口监听；固定回归与架构审查在宿主环境完成，不受影响。
- QA 只新增/更新 `qa/` 报告与证据，未修改产品源码、配置或数据；三视口旅程由项目浏览器工具在隔离临时库上运行。

## 9. 结论

**受控范围建议通过**：AC-1～AC-7、AC-9、AC-10 均有同版固化证据并经 QA 独立复验（Go、CLI/迁移契约、三视口真实服务旅程、截图），无产品缺陷。**AC-8.1 真实方舟核验未验证**，原因是本项新增的真实入口存在构建路径缺陷（D-1），需研发修复；修复后由宿主在允许本地监听的环境完成文生/首帧各一次并补充脱敏报告。在此之前不关闭 #159 / #90。
