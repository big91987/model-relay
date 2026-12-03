# Issue #159 研发实现记录：视频页接入 Seedance 2.0

- Run：`fdd30791c39d28cd78a9468ce0ce495b`；节点 development；执行 22；日期 2026-12-03
- 返工：执行 8（架构审查交回；见 §6）；执行 11（架构审查第 4 轮 finding；见 §7）；执行 22（main 前进到 `e2993ea` 后重新基线、处理 22 个冲突；见 §8）；执行 31（架构审查 `saas_responsibilities` finding；见 §11）
- 基线：main `e2993eaf02d033fa2aab982c3f6abfb5f1efc558`（schema 8：视频任务页 PR #154、并发预算 PR #158、MiniMax TTS/字符账本 PR #175）
- 设计：同目录 `design.md`（执行 21；目标 schema 9、上游 provider、Seedance 适配器、厂商化输入契约、状态/用量映射、受控与真实核验分离）
- 需求：同目录 `requirements.md`（执行 20；AC-1～AC-10）
- 结论：**实现完成（schema 9），受控证据通过**：视频/迁移/CLI/前端定向用例、`make architecture-check` 与 390/1280/1440 真实 Go 服务浏览器旅程均通过。真实方舟核验**未在研发执行**：私有引用已由权属人放入 Git 忽略的 `test-results/private/ark-seedance.env`，按设计由宿主在受控回归通过后用 `TestRealProviderSeedanceVideo` 对文生与首帧各执行一次（见 `development/realprovider-ark-status.md`）。固定回归 `make verify-change` 由宿主自动化回归节点执行。

## 1. 本轮改动（历史：执行 5 的首次实现，schema 7 基线）

### 1.1 存储（schema 6→7）

- `internal/relay/video_schema.go`：新增 `videoProviderSchema`（三条 `ALTER TABLE ADD COLUMN`）与 `validateVideoProviderSchema`。
  - `upstream.provider TEXT NOT NULL DEFAULT 'minimax' CHECK(provider IN('minimax','seedance'))`
  - `video_tasks.provider TEXT NOT NULL DEFAULT 'minimax' CHECK(...)`
  - `video_tasks.usage_tokens INTEGER`
- `internal/relay/store.go`：`init` 目标 7；新装先建 schema 6 视频表再执行同一组 ALTER；打开版本白名单扩到 7。
- `internal/relay/upgrade.go`：`upgrade` 目标 7；`from < 7 && target >= 7` 在既有备份后的单事务内执行 ALTER、`meta.version=7` 与契约探针；5→6 的表重建逻辑保留。
- `internal/relay/backup.go`：备份/恢复版本白名单扩到 7。
- `cmd/model-relay/main.go`：`init_schema=7`、`serve_schemas=[6,7]`、`upgrade_from=[1..6]`、备份/恢复 `[1..7]`；`serve` 接受 6 或 7。schema 6 保留 chat/embeddings，视频 API/worker/模型写入按 `videoSchemaLevel=7` 拒绝。
- 旧上游/旧任务默认成为 MiniMax，不需要重建或重新授权（AC-1.1、AC-9.1）。

### 1.2 厂商归属、模型可行性与目录投影

- `internal/relay/configuration.go`
  - `Upstream` 增加 `provider`；创建省略默认 minimax，修改省略保持原值；非法值 `invalid_video_provider`；schema<7 声明 seedance 返回 `storage_schema_required`。
  - 厂商变更递增 `execution_revision` 并触发配置变更通知。
  - 视频模型写入要求全部候选同厂商（`mixed_video_providers`），Seedance 远端模型必须精确为 `doubao-seedance-2-0-260128`（`invalid_seedance_model`）。
  - 从服务导入视频模型同样执行厂商/固定模型校验。
- `internal/relay/video_policy.go`
  - `videoSchemaLevel=7`、厂商常量、`videoCandidate`（提交时二次复核同厂商/固定模型）、`videoCatalogProvider`（catalog 投影；混配/错模型/无可用候选投影空串）。
  - 厂商化输入契约：MiniMax 7000 码点 / `480P|768P|2K` / `W:H`；Seedance 12000 码点传输上限 / `480p|720p|1080p|4k` / 比例枚举；图片单边 MiniMax 256–5760、Seedance 300–6000；宽高比 0.4–2.5；格式仍为 JPEG/PNG/WebP。
  - `kindCapabilities(kind, provider)`：MiniMax→`minimax.video.v2`，Seedance→`seedance.video.v2`。
- `internal/relay/console_api.go`：catalog 条目新增 `provider`，视频协议按厂商投影。
- `internal/relay/video_api.go`
  - 任务投影新增 `provider`、`usage_tokens`；提交在输入校验前解析候选厂商，用厂商 profile 复核；任务落提交时厂商。
  - `POST /admin/api/video-images` 新增可选 `provider`（默认 minimax），按厂商单边边界校验；提交时仍按最终模型厂商复核。
- `internal/relay/video_store.go`：读写 `provider`/`usage_tokens`；成功用量按厂商单位落列，不换算；失败同时保留产品状态与厂商原始状态。
- `internal/relay/video_provider.go`
  - `videoAdapterFor(upstreamID, provider)` 按厂商返回 MiniMax 或新增 `seedanceVideo`；查询/取回使用任务保存的厂商。
  - Seedance：`POST {base}/contents/generations/tasks`（固定模型、text + 可选 `role=first_frame` 图片、duration/resolution/ratio/generate_audio，不发送 `response_format`）、`GET .../tasks/{id}`（`content.video_url`、`usage.total_tokens` 回退 `completion_tokens`）。
  - Ark 失败码按 code 子串 + HTTP 状态映射；403/404/权限类→`provider_model_unavailable`；`expired`→`failed + provider_task_expired` 并停止轮询；查询 404→`errVideoTaskUnqueryable`；两厂商共用受控下载助手。
- `internal/relay/video_worker.go`：按任务厂商构造适配器；`expired` 映射终态失败；成功写入秒或 token。

### 1.3 控制台

- `web/src/features/videos.tsx`
  - 新增厂商下拉，模型下拉按厂商过滤并显示当前厂商；切换厂商重置模型、时长、分辨率、比例、音频，保留提示词与首帧。
  - 分辨率/比例控件、提示词计数与图片约束文案按厂商渲染；上传携带 `provider`。
  - 列表新增「厂商」「用量」列（MiniMax 秒 / Seedance token / 未知），详情显示厂商、实际远端模型与带单位用量；费用恒「未知」。
  - 错误纠正文案新增 `provider_model_unavailable`、`provider_task_expired`。
- `web/src/features/editors.tsx`：服务编辑新增「视频生成协议」；模型编辑提示 Seedance 固定远端模型。
- `web/src/features/services.tsx`：服务列表显示视频协议。
- `web/src/shared/error-codes.ts`：新增 `provider_model_unavailable`、`provider_task_expired`、`invalid_video_provider`、`mixed_video_providers`、`invalid_seedance_model`；提示词/分辨率/比例/尺寸文案改为厂商中性。

### 1.4 测试与真实核验

- `internal/relay/video_seedance_test.go`（新增）：受控方舟夹具与 Seedance 旅程（文生/首帧、固定模型、创建计数、token 用量、产物摘要、重复提交、`expired`、失败码、provider 绑定、混配/错模型、图片边界、schema 6 门、create_unknown）。
- `internal/relay/video_seedance_test.go`、`video_test.go`：既有 MiniMax 夹具与断言保留；schema 迁移测试更新到 7 并增加旧上游默认 MiniMax 断言。
- `tests/browser/console.go` + `console.mjs`：同一受控进程新增 `/ark/api/v3` 方舟面；Seedance 管理配置、厂商切换、文生/首帧、防重、成功预览下载、图片边界、内容拒绝、模型无权限、`expired`、刷新查回；三视口断言保留。
- `tests/realprovider/realprovider_test.go`：新增 `TestRealProviderSeedanceVideo`，环境引用 `PROVIDER_ARK_VIDEO_BASE_URL` / `PROVIDER_ARK_VIDEO_TOKEN` / `REALPROVIDER_ARK_VIDEO_REPORT`，模型固定、不设环境变量；报告新增厂商、实际模型、token 用量。
- `tests/errorcodes/main.go`：把 `validateVideoInput`、`videoCandidate`、`validateVideoCandidates`、`arkCodeFor`、`providerCodeFor` 登记为返回码来源。覆盖 127 个码（架构返工后随新函数登记为 128，见 §6）。

## 2. AC → 持久用例与运行证据

| AC | 持久用例/旅程 | 本地执行结果 |
|---|---|---|
| AC-1.1 | `TestVideoSchemaSixMigrationConservesData`（旧上游默认 minimax）；`TestVideoSchemaSixRequiresProviderUpgrade`；`TestDeploymentContractAndIdempotentUpgradeCLI`；`internal/relay/configuration` 上游 provider 读写 | 通过 |
| AC-1.2 | `web/tests/videos.test.tsx`「厂商选择与按厂商参数」；`console.mjs` `seedance-provider-*`（三视口） | 通过 |
| AC-1.3 | catalog 投影空 provider（`videoCatalogProvider`）；`TestVideoFreshInstallAndKindGates`；页面按 provider 过滤与「待配置」 | 通过 |
| AC-1.4 | `TestVideoProviderConfigurationAndFeasibility`（mixed/invalid seedance）；提交二次复核 `videoCandidate` | 通过 |
| AC-2.1 | `TestVideoSeedanceTextAndFirstFrameJourney`（路径/模型/载荷，无 `response_format`）；`console.mjs` `seedance-text-submit-*` | 通过 |
| AC-2.2 | 同上：厂商任务 ID、创建计数 1、详情厂商/实际模型、预览下载字节摘要；`videos-seedance-*.png` | 通过 |
| AC-2.3 | 操作标识重放同一任务（Go + 浏览器）；详情显示厂商任务 ID/操作标识 | 通过 |
| AC-3.1 | `TestVideoSeedanceImageBoundsAndProviderScopedUpload`（5800px 对 Seedance 合法、MiniMax 拒绝；提交复核）；`web/tests/videos` 图片预检 | 通过 |
| AC-3.2 | `TestVideoSeedanceTextAndFirstFrameJourney`（`role=first_frame`、data URL）；`console.mjs` `seedance-first-frame-*` | 通过 |
| AC-3.3 | 既有 `TestVideoFirstFrameJourneyAndInputValidation` + Seedance 首帧用例；列表/详情输入类型 | 通过 |
| AC-4.1 | 两厂商重复提交用例；浏览器 `video-duplicate-*`、`seedance-duplicate-*` | 通过 |
| AC-4.2 | `TestVideoSeedanceCreateUnknownAndProviderInputContract`（缺 id→create_unknown）；既有 `TestVideoFailureMappingRestartAndPollSemantics` | 通过 |
| AC-4.3 | `TestVideoTaskProviderBindingSurvivesUpstreamEdit`（上游改协议后任务仍按 Seedance 查询）；既有重启守恒测试；浏览器刷新查回 | 通过 |
| AC-5.1 | `TestVideoSeedanceExpiredAndFailureMapping`（expired 终态并停轮询；403/422 映射）；worker 状态映射 | 通过 |
| AC-5.2 | 任务列表/详情状态与时间；浏览器 queued→succeeded | 通过 |
| AC-5.3 | Ark 失败码单测（内容/权限）；既有查询异常保持状态测试；错误词典扫描 | 通过 |
| AC-6.1 | `TestVideoTenantIsolation`（任务/产物/列表跨租户拒绝，并新增首帧图片跨租户引用拒绝）；Seedance 使用同一授权路径 | 通过 |
| AC-6.2 | `TestVideoSeedanceTextAndFirstFrameJourney`（usage_tokens 4321、usage_seconds 空）；MiniMax 既有秒用例；浏览器费用未知 | 通过 |
| AC-6.3 | 既有 `TestVideoTextJourneyIdempotencyArtifactAndFees`（无 requests/charge_entries） | 通过 |
| AC-7.1 | `TestVideoSeedanceCreateUnknownAndProviderInputContract`；`web/tests/videos` 两厂商参数域 | 通过 |
| AC-7.2 | 同文件 7001/12000/12001 码点断言；前端提示词计数 | 通过 |
| AC-7.3 | 既有 `TestVideoFreshInstallAndKindGates`（chat/embeddings 能力错配）与 Playground 组件测试 | 通过 |
| AC-8.1 | `TestRealProviderSeedanceVideo`（真实入口已实现，未执行） | **Blocked：缺少方舟私有引用** |
| AC-8.2 | `development/realprovider-ark-blocked.md`（跳过报告，列出缺失输入） | Blocked 证据已生成 |
| AC-8.3 | 同场景脱敏前后截图（1280/390，见 §3） | 已生成 |
| AC-9.1 | 6→7 带数据迁移、失败保留源数据、新装直接 schema 7、`serve` 不自动升级 | 通过 |
| AC-9.2 | 既有重启守恒测试（schema 7 读回新增列）；任务 provider 绑定测试 | 通过 |
| AC-9.3 | `make verify-change` 固定入口 | **交宿主自动化回归执行** |
| AC-10.1 | `console.mjs` Seedance 文生/首帧提交→轮询→成功→预览→下载，断言固定模型/创建次数 | 390/1280/1440 通过 |
| AC-10.2 | 厂商切换、参数、非法图片、防重、刷新、失败/expired、模型无权限、费用未知 | 390/1280/1440 通过 |
| AC-10.3 | 三视口旅程 + 既有 MiniMax 两条视频旅程保留 | 390/1280/1440 通过 |

## 3. 运行证据（本地）

| 检查 | 命令/来源 | 结果 |
|---|---|---|
| Go 视频域（含新 Seedance/schema 7） | `go test ./internal/relay -run 'TestVideo' -count=1` | ok |
| CLI 契约（schema 7 与升级） | `go test ./cmd/model-relay -run 'TestDeploymentContractAndIdempotentUpgradeCLI|TestCLIServeRejectsLegacySchema|TestCLIManagementConfigurationContract'` | ok |
| 前端组件 + 类型 + 错误词典 | `make console-test` | 94 passed；error code coverage 127 |
| 格式 | `make format-check` | 通过 |
| 构建与 vet | `make build`、`make vet` | 通过 |
| 真实 Go 服务浏览器旅程 | 项目浏览器工具 `run`，scope 390 / 1280 / 1440 | 三视口 `console-real-go-ui result=passed` |
| 真实方舟账号核验 | `REALPROVIDER_ARK_VIDEO_REPORT=… go test ./tests/realprovider -run TestRealProviderSeedanceVideo` | SKIP；Blocked 报告已生成 |

本地沙箱限制（不影响宿主回归）：

- `internal/relay` 中大量 `*ActualHTTP`/`RealHTTP` 用例需要绑定 loopback 临时端口，沙箱返回 `bind: operation not permitted`；这些用例与本次改动无关，宿主 `make verify-change` 覆盖。研发用项目浏览器工具完成了对应的真实服务旅程（三视口通过）。
- `make architecture-check` 因本机 `~/.npm` 缓存含 root 属主文件而无法执行 `npm ci`；`architecture.json` 未改动，新增文件均在既有 `relay`/`console-features` 边界内，交宿主复核。

## 4. 可见变化与截图

- before：`development/evidence/video-page-minimax-only-1280.png` / `-390.png` —— 同一视频页仅 MiniMax 可选的已配置状态，既有 4 条 MiniMax 任务。
- after：`development/evidence/video-page-seedance-1280.png` / `-390.png` —— 同一页新增 Seedance 服务与模型后，厂商选择为 Seedance，展示 12000 码点提示、`480p/720p/1080p/4k` 分辨率、比例枚举与 300–6000px 图片约束。
- 任务证据：`development/evidence/video-tasks-seedance-1280.png`（Seedance 任务行与 token 用量）。
- 复现：项目浏览器工具运行 `console` 旅程（三视口），截图为 `test-results/videos-*.png`、`videos-seedance-form-*.png`、`videos-seedance-*.png`；受控上游显式标注 `controlled_http_not_supplier`，截图不含凭据、完整提示词或图片原文。

## 5. 未决/风险

1. **AC-8 真实方舟部分 Blocked**：未提供 `PROVIDER_ARK_VIDEO_BASE_URL` 与 `PROVIDER_ARK_VIDEO_TOKEN`；不得用受控结果回填。补齐后运行 `TestRealProviderSeedanceVideo`（模型固定 `doubao-seedance-2-0-260128`）即可生成真实文生/首帧报告。
2. 方舟错误码/不可查判定的真实形态可能比文档子串更丰富；映射集中在 `arkCodeFor`，真实核验若发现差异只需调整该表与夹具契约。
3. 现有服务「核验」探针仍请求 `{url}/models`；方舟可能不提供 OpenAI 兼容列表，该探针失败不阻塞视频提交，也不作为视频能力证据。
4. `tests/realprovider` 改动不在现有选测规则内，`make verify-change` 按 fallback 触发整套快测；未新增测试组。
5. 完整验收与合并前不关闭原 #90。

## 6. 架构审查返工（执行 8）

- 审查回执：candidate `23b9c8c6952cc338b35995166bdcde3dde560b98`，base `d694e56`，`regressions=6`、`exit_code=10`、`architecture_model_status=findings`；报告 `harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。
- 本轮只修与本次变更相关的问题；未改 `architecture.json`，未触碰无关模块。

| 审查项 | 结论与处理 | 证据 |
|---|---|---|
| business_rule_ownership（新增/加重） | 厂商+固定模型规则收敛到唯一所有者 `videoCandidateCode`，别名内同厂商判定收敛到 `videoRouteFor`；模型写入 `validateVideoCandidates`、服务导入 `importOneModel`、提交 `videoRouteFor`、目录投影 `videoCatalogProviderOf` 全部复用，删除三处重复比较。导入按单一上游逐行校验，别名冲突仍先拒绝，故不存在跨厂商混配写入路径。 | `internal/relay/video_policy.go`、`internal/relay/configuration.go`、`internal/relay/video_store.go`；`TestVideoProviderRuleOwner` |
| dependency_direction（新增） | `video_policy.go` 不再包含任何存储调用（已无 `database/sql` 导入）：候选读取移到 `video_store.go` 的 `videoUsableCandidates`，授权事实读取移到 `videoAuthorizationFactsFor`，策略只对事实做判定；`validateVideoCandidates` 通过 `Store.upstreamProvider` 读厂商，不再内联 SQL。 | 同上；新增 `TestVideoPolicyHasNoStorageCalls`（扫描 policy 文件无 `.Query/.QueryRow/.Exec`） |
| standards_alignment（新增） | 拆分存储里程碑：`videoKindSchemaLevel=6`（视频表与 kind 域）、`videoProviderSchemaLevel=7`（厂商归属，视频运行面门槛）、`currentSchema=7`（本二进制写出的最新级别，位于 store.go）。schema 6 仍可运行 chat/embeddings 且视频拒绝，产品行为未变，但两个契约不再共用一个常量；文档同步声明。 | `internal/relay/video_schema.go`、`store.go`、`upgrade.go`、`docs/engineering/{console-architecture,sqlite-lifecycle}.md`；`TestVideoSchemaSixRequiresProviderUpgrade` |
| saas_responsibilities（worsened） | `upstream` 行的读与写移入唯一存储归属 `internal/relay/upstream_store.go`：`upstreamByID`、`upstreamProvider`、`insertUpstream`、`updateUpstream` 各自在存储层处理 schema 7 前后分支；配置 handler 只保留传输、校验与事务编排，不再内联备用 SQL。 | `internal/relay/upstream_store.go`、`internal/relay/configuration.go`；上游/导入/模型/目录回归通过 |
| frontend_features（新增，未列为问题） | 报告明确 “Not raising as a finding”，无代码动作。 | 报告原文 |
| necessary_abstractions（新增） | 构造点改为返回同时满足 `videoProvider` 与 `videoArtifactFetcher` 的 `videoAdapter`，两个适配器加编译期断言；`videoFetcherFor` 不再运行时类型断言，缺少下载能力的适配器会在编译期失败。 | `internal/relay/video_provider.go`；Seedance/MiniMax 旅程用例 |

### 6.1 本轮新增/更新的持久用例

- `internal/relay/video_seedance_test.go::TestVideoProviderRuleOwner`：钉死单一行厂商/固定模型规则与同厂商路由判定（混合、空路由、目录投影）。
- `internal/relay/video_test.go::TestVideoPolicyHasNoStorageCalls`：钉死 policy 文件无存储调用，防止依赖方向回退。
- `tests/errorcodes/main.go`：返回码来源登记改为 `videoCandidateCode`、`videoRouteFor`、`videoAuthorizationFactsFor`、`videoAuthorizedModel`；覆盖 128 个码。

### 6.2 本轮定向执行结果

| 检查 | 命令 | 结果 |
|---|---|---|
| 视频域（含新增架构用例） | `go test ./internal/relay -run 'TestVideo' -count=1` | ok |
| 上游导入/模型/授权相关回归 | `go test ./internal/relay -run 'TestUpstreamModelImport|TestModelFavorites|TestModelKind|TestVideo|TestConsole(...)'` | ok（仅 `*ActualHTTP` 因沙箱禁止 loopback bind 未执行） |
| CLI 部署/升级契约 | `go test ./cmd/model-relay -run 'TestDeploymentContractAndIdempotentUpgradeCLI|TestCLIServeRejectsLegacySchema|TestCLIManagementConfigurationContract'` | ok |
| 错误码词典 | `go run ./tests/errorcodes` | 128 codes，无缺失 |
| 格式 / vet / 构建 | `make format-check`、`go vet ./...`、`go build -trimpath ./cmd/model-relay` | 通过 |
| 真实 Go 服务浏览器旅程 | 项目浏览器工具 `run`，scope 1280、390 | 两视口 `console-real-go-ui result=passed`（受控上游，`controlled_http_not_supplier`） |

沙箱限制与上一轮相同：loopback 监听用例（`*ActualHTTP`/`*RealHTTP`、浏览器迁移二进制用例）本地返回 `bind: operation not permitted`，交宿主 `make verify-change` 覆盖；`make architecture-check` 仍受本机 npm 缓存权限限制，交宿主正式架构审查重跑。

### 6.3 未决

- AC-8 真实方舟核验仍未验证：缺少 `PROVIDER_ARK_VIDEO_BASE_URL` / `PROVIDER_ARK_VIDEO_TOKEN` 私有引用，保留 `development/realprovider-ark-blocked.md`；未用受控结果回填。
- 可见变化截图沿用同一实现的前后对比（§4）；本轮为内部架构返工，页面视觉无新增变化。

## 7. 架构审查返工（执行 11）

- 审查回执：candidate `b6646d0d9087aa94c5b003ac4b4990039d142797`，base `d694e56ec10d2cffa6a7989409866ffb406f722d`，`regressions=1`、`exit_code=10`、`architecture_model_status=findings`、`static_regressions=0`；报告 `harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。
- 本轮 finding 只有 1 条（`necessary_abstractions`，C122），无其它新增/加重项；`architecture.json` 未改动，未触碰无关模块。

| 审查项 | 结论与处理 | 证据 |
|---|---|---|
| necessary_abstractions（新增） | 报告指出模型写入校验 `validateVideoCandidates` 把本次提交的候选伪造成 `videoCandidateRow` 后复用提交期解析器 `videoRouteFor`，而该解析器的契约是“存储层加载的可用候选（启用 + 上游启用 + 有凭据）”，写入门槛因此在用另一问题的事实集作答，可能在可用状态与提交列表不同时与提交判断漂移。处理：把“候选集必须同一厂商”抽成唯一共享规则 `videoAgreeOnProvider`，两个入口各自组合冻结规则——提交期 `videoRouteFor` 对存储层可用候选解析赢家，写入期新增 `videoConfiguredRouteCode` 对本次提交的 `videoConfiguredCandidate`（独立事实类型，不读取启用/凭据）判定配置形状；`validateVideoCandidates` 只调用写入期规则，不再构造伪候选集。禁用标志、上游状态、凭据只在提交/运行时决定候选是否可用，配置写入不据此改写“全部候同一厂商”（R1、设计 §4.2）。行为保持：混配 `mixed_video_providers`、Seedance 错模型 `invalid_seedance_model`、零候选仍可保存、提交仍 `route_candidate_required`。 | `internal/relay/video_policy.go`（`videoAgreeOnProvider`、`videoConfiguredCandidate`、`videoConfiguredRouteCode`）、`internal/relay/configuration.go`（`validateVideoCandidates`）；新增 `TestVideoRouteGateOwnership`（源码契约：写入门禁不得调用 `videoRouteFor`，两个门禁都必须共享 `videoCandidateCode`/`videoAgreeOnProvider`）与 `TestVideoProviderRuleOwner` 的写入门禁用例 |

### 7.1 本轮新增/更新的持久用例

- `internal/relay/video_test.go::TestVideoRouteGateOwnership`：钉死写入期与提交期两个门禁的规则归属与事实集分离；对返工前实现（审查候选 `b6646d0` 的 `validateVideoCandidates` 调用 `videoRouteFor(rows)`）会失败，已用 `git show b6646d0…:internal/relay/configuration.go` 核对旧函数体。
- `internal/relay/video_seedance_test.go::TestVideoProviderRuleOwner`：新增 `videoConfiguredRouteCode` 的混配、Seedance 错模型、空集与合法单厂商断言。
- `internal/relay/video_seedance_test.go::TestVideoProviderConfigurationAndFeasibility`：新增“第二个候选被禁用仍按混配拒绝”的 HTTP 用例，钉死写入期不看可用性事实。
- `tests/errorcodes/main.go`：登记 `videoAgreeOnProvider`、`videoConfiguredRouteCode` 返回码来源；覆盖 128 个码。

### 7.2 本轮定向执行结果

| 检查 | 命令 | 结果 |
|---|---|---|
| 新增/相关契约用例 | `go test ./internal/relay -run 'TestVideoProviderRuleOwner|TestVideoProviderConfigurationAndFeasibility|TestVideoRouteGateOwnership|TestVideoPolicyHasNoStorageCalls' -count=1` | ok |
| 视频域全量 | `go test ./internal/relay -run 'TestVideo' -count=1` | ok |
| 上游导入/模型/迁移相关回归 | `go test ./internal/relay -run 'TestUpstreamModelImport|TestModelFavorites|TestModelKind|TestVideo|TestConsoleMigration|TestMigration' -count=1` | ok |
| CLI 部署/升级契约 | `go test ./cmd/model-relay -run 'TestDeploymentContractAndIdempotentUpgradeCLI|TestCLIServeRejectsLegacySchema|TestCLIManagementConfigurationContract' -count=1` | ok |
| 错误码词典 | `go run ./tests/errorcodes` | 128 codes，无缺失 |
| 格式 / vet / 构建 | `gofmt -l`（无输出）、`go vet ./...`、`go build ./cmd/model-relay` | 通过 |
| 真实 Go 服务浏览器旅程 | 项目浏览器工具 `run`，scope 1280、390 | 两视口 `console-real-go-ui result=passed`（受控上游，`controlled_http_not_supplier`） |

沙箱限制与前几轮相同：loopback 监听用例（`*ActualHTTP`/`*RealHTTP`、浏览器迁移二进制用例）本地返回 `bind: operation not permitted`，交宿主 `make verify-change` 覆盖；`make architecture-check` 受本机 npm 缓存权限限制，交宿主正式架构审查重跑。

### 7.3 未决

- AC-8 真实方舟核验仍未验证：缺少 `PROVIDER_ARK_VIDEO_BASE_URL` / `PROVIDER_ARK_VIDEO_TOKEN` 私有引用，保留 `development/realprovider-ark-blocked.md`；未用受控结果回填。
- 本轮为内部规则归属返工，页面视觉无新增变化；可见变化沿用 §4 同场景 1280/390 前后截图。

## 8. 执行 22：按 main `e2993ea` 重新基线（schema 9）

### 8.1 冲突处理（22 个文件）

原候选基于 `d694e56`（目标 schema 7），主干已到 schema 8。本轮逐文件保留主干 TTS/稳定模型标识/字符账本，再叠加 Seedance 改动，全部目标版本从 7 前移到当前空闲的 **9**；没有整侧覆盖。

| 文件组 | 处理 |
|---|---|
| `internal/relay/video_schema.go` | `videoKindSchemaLevel=6` 不变；`videoProviderSchemaLevel` 7→**9**；`createVideoProviderSchema` 更名为单一入口 `applyVideoProviderSchema`（新装/升级共用）；schema 注释与探针改为 9。 |
| `internal/relay/store.go` | `currentSchema=9`；`InitConsole`/`InitConsoleAt` 用 `currentSchema`；新装顺序保留 7（模型标识）、8（语音）、追加 9（`applyVideoProviderSchema`）；`openLocation` 白名单 1–9。 |
| `internal/relay/upgrade.go` | `validateStorage` 保留 7/8 探针并追加 9；`UpgradeConsole*` 目标 `currentSchema`；8→9 步骤只做三条 ALTER + `meta.version=9`；`foreignKeysOff` 继续由 `modelsRebuilt`（5–8）决定，9 不重建 `models`。 |
| `internal/relay/backup.go` | 备份/恢复版本白名单 1–9。 |
| `internal/relay/configuration.go` | 模型写入门槛：video 用 `videoProviderSchemaLevel`，**speech 分支原样保留**；上游 provider 声明、混配/固定模型校验保留；导入门同样以 9 为视频门槛。 |
| `internal/relay/console_api.go` | 合并目录投影：`provider` 字段 + 按厂商 `kindCapabilities(kind, provider)` + 保留 `kindTenantRateProjection`（语音字符费率）。 |
| `internal/relay/video_policy.go` | `kindCapabilities(kind, provider)`：Seedance→`seedance.video.v2`，MiniMax→`minimax.video.v2`，speech→`minimax.speech.v2`；`kindRateUnit` 用空 provider 读取 video 分支（video 无费率单位）。 |
| `cmd/model-relay/main.go` | `deployment-contract`：`init_schema=9`、`serve_schemas=[9]`、`upgrade_from=[1..8]`、备份/恢复 `[1..9]`；`serve` 只接受恰好 9（与主干“serve 只接受当前 schema”契约一致）。 |
| `cmd/model-relay/{deployment_test,main_test}.go`、`tests/browser/{migration.go,migration_test.go,console_ui_test.go}` | 版本断言 8→9（迁移目标、healthz、生产二进制 schema）。 |
| `internal/relay/{video_test,console_migration_test,console_favorites_test,embeddings_test,location_test,console_usage_identity_test}.go` | 迁移/恢复目标 8→9；保留主干语音/模型标识守恒断言。`console_usage_identity_test.go` 虽不在冲突清单，也按设计 §10 风险 10 更新到 9。 |
| `tests/browser/console.go` | 合并两侧受控面：保留 MiniMax 语音 `get_voice`/`t2a_v2`、`speechAudioPayload`、`speechVoiceMode` 与 `/test/facts` 语音计数；叠加 `/ark/api/v3` Seedance 面、`seedance_*` 计数与事实；`/test/facts` 同时返回语音与 Seedance 事实；schema 日志与门槛改 9。 |
| `tests/browser/console.mjs` | 同一旅程按顺序保留**语音合成**旅程（主对话内容）与**Seedance 受控旅程**（文生/首帧/参数域/防重/失败/expired/刷新）；两段都执行，删除任一都会失败。 |
| `tests/errorcodes/main.go` | 合并主干的 speech 返回码来源与候选的视频/方舟返回码来源；覆盖 129 个码。 |
| `tests/realprovider/realprovider_test.go` | 合并 MiniMax 视频/语音与方舟 Seedance 环境说明；`TestRealProviderSeedanceVideo` 保留（模型固定，缺引用时 Skip + Blocked 报告）。 |
| `docs/engineering/sqlite-lifecycle.md` | 基线前移到 8，追加 schema 9 契约、1–8→9 升级、`init` 写 9、`serve` 需 9；新装/升级共用 `applyVideoProviderSchema`、`modelsRebuilt` 仍 5–8。 |
| `docs/engineering/console-architecture.md` | 保留语音模块归属，视频厂商段与 `upstream_store.go` 说明改为 schema 9 门槛。 |

### 8.2 新增/更新的持久用例

- 新增 `internal/relay/video_seedance_test.go::TestVideoProviderMigrationFromSchemaEight`：以真实 schema 8 安装（含 seeded 上游、视频任务、稳定模型标识、语音合成与字符用量、字符价）升级到 9，断言旧上游/旧任务默认 MiniMax、MiniMax `usage_seconds` 保留且 `usage_tokens` 为 NULL，`model_id`、`request.usage_unit/usage_characters`、`speech_syntheses` 与字符价不变；失败保留源数据沿用既有 `TestVideoSchemaSixMigrationConservesData`。
- 更新 `TestVideoSchemaSixRequiresProviderUpgrade`（6→9）、`TestVideoSchemaFiveGates`/`TestVideoSchemaSixMigrationConservesData`（5→9）、`TestModelFavoritesMigrationFromConsoleSchemas`（1/2/3→9）、`TestConsoleMigrationConservation`、`TestModelIdentityMigrationBackfill`（6→9）、`TestModelKindUpgradeFromSchemaFour`（4→9）、`TestConsoleUsageIdentity*`（6→9）。
- 更新 `TestKindRateUnitDerivesFromCapabilities` 的源码契约标记为 `kindCapabilities(kind, "")`，仍钉死费率单位只能来自唯一能力表。
- 原有 Seedance 用例保持不变：`TestVideoSeedanceTextAndFirstFrameJourney`、`TestVideoSeedanceImageBoundsAndProviderScopedUpload`、`TestVideoSeedanceCreateUnknownAndProviderInputContract`、`TestVideoSeedanceExpiredAndFailureMapping`、`TestVideoProviderConfigurationAndFeasibility`、`TestVideoProviderRuleOwner`、`TestVideoTaskProviderBindingSurvivesUpstreamEdit`、`TestVideoTenantIsolation` 等。

### 8.3 AC → 持久用例（当前基线）

| AC | 持久用例/旅程 | 本轮结果 |
|---|---|---|
| AC-1.1 | `TestVideoSchemaSixMigrationConservesData`、`TestVideoProviderMigrationFromSchemaEight`（旧上游/旧任务默认 MiniMax）、`TestDeploymentContractAndIdempotentUpgradeCLI` | 通过 |
| AC-1.2/1.3/1.4 | `web/tests/videos.test.tsx` 厂商选择/参数/空态；`TestVideoProviderConfigurationAndFeasibility`（混配/错模型）；catalog 投影空 provider | 通过 |
| AC-2.1/2.2/2.3 | `TestVideoSeedanceTextAndFirstFrameJourney`（路径/固定模型/载荷/创建计数/预览下载摘要/操作标识）；`console.mjs` `seedance-text-*` | 通过（Go + 1280/390/1440） |
| AC-3.1/3.2/3.3 | `TestVideoSeedanceImageBoundsAndProviderScopedUpload`（5800px：Seedance 合法、MiniMax 拒绝）；`role=first_frame` 断言；`console.mjs` `seedance-first-frame-*`、既有 MiniMax 首帧旅程 | 通过 |
| AC-4.1/4.2/4.3 | 两厂商重复提交用例；`TestVideoSeedanceCreateUnknownAndProviderInputContract`；`TestVideoTaskProviderBindingSurvivesUpstreamEdit`；浏览器 `seedance-duplicate-*`、刷新查回 | 通过 |
| AC-5.1/5.2/5.3 | `TestVideoSeedanceExpiredAndFailureMapping`（expired 终态停轮询、403/422 映射）；浏览器失败/expired 详情；既有查询异常保持状态 | 通过 |
| AC-6.1/6.2/6.3 | `TestVideoTenantIsolation`；`TestVideoSeedanceTextAndFirstFrameJourney`（4321 token、秒为空）；既有费用未知/无计费条目用例 | 通过 |
| AC-7.1/7.2/7.3 | `TestVideoSeedanceCreateUnknownAndProviderInputContract`（7001/12000/12001、参数域）；`web/tests/videos` 两厂商参数；`TestVideoFreshInstallAndKindGates`（能力错配） | 通过 |
| AC-8.1/8.2 | `TestRealProviderSeedanceVideo`（入口就绪） | **待宿主执行**；私有引用已在工作区 Git 忽略文件中，研发未读取 |
| AC-8.3 | 同场景脱敏前后截图（§8.5） | 已生成 |
| AC-9.1 | 1–8→9 迁移链（`TestConsoleMigrationConservation`、`TestModelFavoritesMigrationFromConsoleSchemas`、`TestModelKindUpgradeFromSchemaFour`、`TestVideoSchemaSixMigrationConservesData`、`TestVideoSchemaSixRequiresProviderUpgrade`、`TestModelIdentityMigrationBackfill`、`TestVideoProviderMigrationFromSchemaEight`）；失败保留源数据；新装 9 | 通过 |
| AC-9.2 | 既有重启守恒/迁移用例；任务 provider 绑定；骨架保留语音/模型标识 | 通过 |
| AC-9.3 | 本节点定向命令（§8.4）；整条 `make verify-change` | 交宿主自动化回归 |
| AC-10.1/10.2/10.3 | `console.mjs` Seedance 文生/首帧、参数、图片边界、失败/expired、防重、刷新；三视口 + 既有 MiniMax 旅程 | 1280/390/1440 通过 |

### 8.4 本轮定向执行结果

| 检查 | 命令 | 结果 |
|---|---|---|
| 视频域（含新增 8→9 迁移用例） | `go test ./internal/relay -run 'TestVideo' -count=1` | ok |
| 语音/迁移/模型标识/收藏/导入等非网络子集 | `go test ./internal/relay -run 'TestSpeech\|TestKindRateUnit\|TestModelKind\|TestUpstream\|TestConsoleMigration\|TestModelFavorites\|TestModelIdentity\|TestVideo\|TestBackup\|TestUpgrade\|TestSQLite\|TestResolveLocation\|TestDefaultInit\|TestConsoleSummariesUsageModelIdentity' -skip 'ActualHTTP\|RealHTTP\|TestUpstreamFailures\|TestHTTPRestartAndBackup'` | ok |
| CLI 契约（无监听用例） | `go test ./cmd/model-relay -run 'TestDeploymentContractAndIdempotentUpgradeCLI\|TestCLIServeRejectsLegacySchema\|TestCLIManagementConfigurationContract'` | 通过 |
| 全仓编译/vet/格式 | `go build ./...`、`go vet ./...`、`gofmt -l cmd internal tests` | 通过（无输出） |
| 错误码词典 | `go run ./tests/errorcodes` | 129 codes |
| 前端组件/类型/词典 | `make console-test` | 24 文件、163 用例通过 |
| 架构检查 | `make architecture-check` | `conformant`（snapshot `68e9a6ae…`） |
| 真实 Go 服务浏览器旅程 | 项目浏览器工具 `run`，scope 390 / 1280 / 1440 | 三视口 `console-real-go-ui result=passed`；含语音与 Seedance 受控旅程 |

沙箱限制（不影响宿主回归）：本机禁止 loopback 监听，`*ActualHTTP`/`*RealHTTP`、`TestUpstreamFailures`、`cmd/model-relay` 的监听用例和 `go test ./tests/browser` 返回 `bind: operation not permitted`；已用项目浏览器工具完成真实 Go 服务三视口旅程，固定回归由宿主执行。浏览器旅程依赖 `bin/model-relay`，本轮先以 `go build -trimpath -o bin/model-relay ./cmd/model-relay` 更新为 schema 9 二进制后再运行。

### 8.5 可见变化与截图

- before（仅 MiniMax 的同一视频页，1280/390）：`development/evidence/video-page-minimax-only-1280.png`、`-390.png`（取自同一旅程在添加 Seedance 之前的 `test-results/videos-*.png`）。
- after（选择 Seedance 后的同一页，1280/390）：`development/evidence/video-page-seedance-1280.png`、`-390.png`（`test-results/videos-seedance-form-*.png`），显示厂商、12000 码点传输提示、`480p/720p/1080p/4k`、比例枚举、300–6000px 图片约束与 Ark 格式说明。
- 任务证据：`development/evidence/video-tasks-seedance-1280.png`（Seedance 行、4321 token、失败/expired 行与 MiniMax 秒用量并存）。
- 复现：项目浏览器工具 `run`（1280/390/1440），受控上游显式标注 `controlled_http_not_supplier`；截图不含凭据、完整提示词或图片原文。

### 8.6 未决/待验

1. **AC-8 真实方舟**：研发不读取、不复制、不回显凭据；由宿主在固定回归通过后运行 `TestRealProviderSeedanceVideo`（文生、首帧各一次，模型固定 `doubao-seedance-2-0-260128`，报告经 `REALPROVIDER_ARK_VIDEO_REPORT`）；失败或权限不足按 AC-8.2 记 Blocked，不用受控结果回填。
2. **整条 `make verify-change`** 与网络型 Go 用例由本 Run 自动化回归节点在宿主执行；研发未重复启动宿主入口。
3. 方舟真实错误码形态可能比受控契约更丰富；映射集中在 `arkCodeFor`，真实核验若发现差异只需调整映射与夹具契约。
4. 服务“核验”探针仍请求 `{url}/models`；方舟不保证提供该列表，探针失败不阻塞视频提交，也不作为视频能力证据。
5. 合并前保持 #159 与 #90 开放；提交、推送、PR 由平台执行。

## 9. 执行 26：修复 AC-8.1 真实核验入口（D-1）并接入私有引用

独立 QA（执行 25）在受控范围内通过，唯一阻塞项是 D-1：`TestRealProviderSeedanceVideo` 在发出任何请求前失败，报 `stat …/tests/realprovider/cmd/model-relay: directory not found`。本轮只修该入口与固定回归接线，产品代码与页面未改。

### 9.1 缺陷原因与修复

- 原因：Go 测试二进制以包目录 `tests/realprovider` 为工作目录运行；`exec.Command("go","build","-o",…,"./cmd/model-relay")` 继承了该目录，把包路径解析成 `tests/realprovider/cmd/model-relay`。`make verify-change` 的受控组在缺引用时直接 Skip，所以固定回归没有暴露它。
- 修复（`tests/realprovider/realprovider_test.go`）：
  - 新增 `moduleRoot`：用 `go env GOMOD` 反推模块根，并确认其中存在 `cmd/model-relay`。
  - 新增 `buildRealBinary`：构建命令的 `Dir` 指向模块根，任何测试调用目录下都能编译真实二进制。
  - `startRealService` 改用 `buildRealBinary`；“缺引用 Skip + Blocked 报告”行为不变。
  - 私有引用文件路径为相对路径时按模块根解析（`arkVideoReferencePath`），与操作员从仓库根运行入口的习惯一致。
- 持久回归：
  - `TestRealProviderBinaryBuildResolvesModuleRoot`：只编译二进制，不启动服务、不访问厂商。对修前实现（不设 `Dir`）复现同一错误，修后通过。
  - `TestArkVideoPrivateReferenceFile`：钉死 `REALPROVIDER_ARK_VIDEO_ENV_FILE` 只消费 `PROVIDER_ARK_VIDEO_BASE_URL` / `PROVIDER_ARK_VIDEO_TOKEN` 两个键；用假值，不发厂商请求。

### 9.2 私有引用接入固定回归（不改默认 CI 行为）

- `tests/realprovider/realprovider_test.go`：新增 `loadArkVideoPrivateReference`，显式 `PROVIDER_ARK_VIDEO_*` 变量优先，其次读取 `REALPROVIDER_ARK_VIDEO_ENV_FILE` 指向的 Git 忽略文件；值只在测试进程内使用，不打印、不写入报告。
- `tests/change-rules.json`：
  - 新增 post 组 `real-seedance-private`：受控组全部通过后才运行 `TestRealProviderSeedanceVideo`（`-race -timeout=50m`，覆盖文生与首帧两段轮询），预算 55 分钟；`requires_env=REALPROVIDER_ARK_VIDEO_ENV_FILE`、`report_env=REALPROVIDER_ARK_VIDEO_REPORT`、未知报告名 `real-seedance.md`、`default_path=test-results/private/ark-seedance.env`。
  - 既有 `real-speech-private` 显式声明 `default_path=test-results/private/minimax-tts.env`。
- `tests/verify/change.go`：
  - post 组从“只执行第一个”改为逐组独立执行；每组使用自己的 `default_path`，互不覆盖。
  - 回执改为 `post_groups`（含 `group/status/reason/config_source/exit/report`），保留 `REAL_SPEECH` 日志标记并新增 `REAL_SEEDANCE`；验证器拒绝绝对或越界的 `default_path`。
- `tests/README.md`：说明两个私有 post 组、各自的配置来源与回执字段。

### 9.3 AC → 用例/入口（本轮涉及部分）

| AC | 用例/入口 | 本轮结果 |
|---|---|---|
| AC-8.1 | `TestRealProviderSeedanceVideo`（入口修复）；固定回归 post 组 `real-seedance-private` | 入口可用性本机验证；真实文生/首帧各一次**交宿主**执行（本机禁止 loopback 监听，见 9.4） |
| AC-8.2 | 缺引用时 Skip + `Blocked` 报告（`REALPROVIDER_ARK_VIDEO_REPORT`） | `TestRealProviderSeedanceVideo` 本机 SKIP，报告逻辑未变 |
| AC-8.3 | 受控旅程与真实结果分开陈述 | 不变 |
| AC-9.3 | `make verify-change` 固定入口 | 本节点不重复启动；交宿主自动化回归 |

### 9.4 本轮定向执行

| 检查 | 命令 | 结果 |
|---|---|---|
| D-1 修前复现 | `(cd tests/realprovider && go build -o "$TMPDIR/x" ./cmd/model-relay)` | 失败：`stat …/tests/realprovider/cmd/model-relay: directory not found`（与 QA 一致） |
| D-1 回归用例（修前） | 临时去掉 `command.Dir` 后 `go test -run TestRealProviderBinaryBuildResolvesModuleRoot ./tests/realprovider` | 失败：同一路径错误，证明用例可捕捉 |
| D-1 回归用例（修后） | 同上，恢复修复后 | PASS |
| 私有引用解析 | `go test -run TestArkVideoPrivateReferenceFile ./tests/realprovider` | PASS（假值，无厂商请求；含相对路径按模块根解析断言） |
| 真实入口推进到沙箱边界 | `REALPROVIDER_ARK_VIDEO_ENV_FILE=test-results/private/ark-seedance.env go test -run '^TestRealProviderSeedanceVideo$' ./tests/realprovider` | 构建、初始化、读取私有引用均通过，停在 `loopback listener unavailable: bind: operation not permitted`；**未发出厂商请求、未计费** |
| 固定回归选测/回执包 | `go test ./tests/verify` | ok（38.5s，含新增 post 组契约与多组执行） |
| 真实入口包（受控断言） | `go test -race ./tests/realprovider` | ok（Skip 真实部分） |
| 全仓构建 / vet / 格式 | `go build ./...`、`go vet ./tests/verify ./tests/realprovider`、`gofmt -l` | 通过 |
| 错误码词典 | `go run ./tests/errorcodes` | 129 codes |

沙箱限制：本机 `127.0.0.1` 绑定返回 `Operation not permitted`，无法在本会话启动真实服务，因此真实方舟文生/首帧各一次必须由宿主固定回归执行。本地运行 Go 构建时使用 `GOCACHE=$TMPDIR/gocache` 写入可写缓存；宿主缓存正常，无需该变量。

### 9.5 待验/未决

1. 宿主 `make verify-change` 先跑受控组；全部通过后 `real-seedance-private` 读取工作区 Git 忽略的 `test-results/private/ark-seedance.env`，对固定模型 `doubao-seedance-2-0-260128` 各发起一次真实文生与首帧图生，回执写入 `real-seedance.md`。失败、权限不足或网络不可用按 AC-8.2 留证，不重试、不用受控结果回填。
2. 本次未改产品代码与页面，可见变化沿用 §8.5 的前后截图；无新增视觉证据。
3. 提交、推送、PR 与 Issue 回写由平台执行；合并前保持 #159/#90 开放。

## 10. 执行 28：修复真实核验收到的登录 403（宿主固定回归执行 27 的失败）

### 10.1 失败事实

- 宿主自动化回归（执行 27）的受控组全部通过（含 `full-quick`、`go-tests-browser`、`go-tests-realprovider`、`go-relay` 707s），post 组 `real-seedance-private` 在 2.43s 失败：
  `realprovider_test.go:481: admin login failed: <nil>`（`TestRealProviderSeedanceVideo`）。
- 失败发生在管理员登录阶段，早于上游配置与视频提交，**没有发出任何厂商请求、没有计费**。
- 根因：`adminClient.login` 的登录 POST 未携带 `Origin`。控制台管理面（`internal/relay/server.go` 的 `admin`）对一切写请求要求 `Origin == "http://"+Authority`，否则 403 `untrusted_origin`。`admin.call` 一直带 `Origin`，只有登录助手漏了。
- 次要问题：旧断言只打印 `err`（此时为 nil），把 403 状态和错误码一起吞掉，导致回执无法直接定位。

### 10.2 修复（只改测试助手，不改产品代码与页面）

`tests/realprovider/realprovider_test.go`：

- 新增 `adminClient.loginRequest`：构造登录 POST 时设置 `Content-Type: application/json` 与 `Origin: <origin>`；`login` 复用它。
- 登录失败信息改为 `admin login returned HTTP %d: %s`，附带状态码与经 `boundedBody` 压平、截断（200 字符）的响应体；控制台错误体只有 code/message，不含凭据。
- 新增 `boundedBody`：压平空白、按 rune 截断，避免异常响应灌日志。

### 10.3 持久回归

- 新增 `TestAdminLoginRequestCarriesTrustedOrigin`：只检查登录请求构造，不建 socket；断言 `Origin` 等于服务自身 origin、`Content-Type` 为 JSON。
- 修前复现：临时移除 `request.Header.Set("Origin", …)` 后运行该用例，失败 `admin login must send the server's own Origin, got ""`；恢复后 PASS。
- 既有 `TestRealProviderBinaryBuildResolvesModuleRoot`、`TestArkVideoPrivateReferenceFile` 保持 PASS；测试组由 `tests/change-rules.json` 的 `go-tests-realprovider` 规则自动发现，不依赖交付报告里的临时命令。

### 10.4 本轮定向执行

| 检查 | 命令 | 结果 |
|---|---|---|
| 修前复现（回归用例） | 临时去掉 Origin 后 `go test -run '^TestAdminLoginRequestCarriesTrustedOrigin$' ./tests/realprovider` | FAIL `got ""`（可捕捉原缺陷） |
| 修后回归用例 | 恢复后同命令 | PASS |
| 真实入口包（无引用，真实部分 Skip） | `go test -race -count=1 ./tests/realprovider -v` | PASS/SKIP（`TestRealProviderSeedanceVideo` 因无引用 Skip） |
| 格式 / vet / 构建 | `gofmt -l cmd internal tests`（无输出）、`go vet ./tests/realprovider`、`go build ./...` | 通过 |
| 错误码词典 | `go run ./tests/errorcodes` | 129 codes |

沙箱限制：本机 `127.0.0.1` 绑定仍返回 `Operation not permitted`，研发无法启动真实服务，因此**没有**在本地执行真实方舟请求；真实文生/首帧各一次仍由宿主固定回归在修复后执行（预算 55 分钟，失败按 AC-8.2 留证、不重试）。

### 10.5 待验/未决

1. 宿主重跑 `make verify-change`：受控组通过后 `real-seedance-private` 应以已带 `Origin` 的登录继续，直到文生与首帧各一次真实生成并写入 `real-seedance.md`。若真实阶段仍有失败，回执会带 HTTP 状态与错误码，便于定位。
2. 本轮无产品/页面改动，视觉证据沿用 §8.5 的同场景前后截图（1280/390）。
3. 真实结果出来前，AC-8.1 仍为“未验证”；不得用受控结果回填。合并前保持 #159/#90 开放。

## 11. 架构审查返工（执行 31）：视频模型写入门收敛为单一应用操作

- 审查回执（执行 30）：candidate `f869c0da38a242b2a54275e2f7465f2c11c5af78`，base `e2993eaf02d033fa2aab982c3f6abfb5f1efc558`，`regressions=1`、`exit_code=10`、`architecture_model_status=findings`、`static_regressions=0`、`baseline_findings=0`、`unresolved=0`、`advisories=0`；报告 `harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。
- 审查回执（执行 29，固定回归）：受控组全部通过；post 组 `real-seedance-private` 真实通过——文生与首帧图生各一次，固定模型 `doubao-seedance-2-0-260128`，两次均 `succeeded`、`usage total_tokens=108900`，产物字节可取回并核对 sha256（`real-seedance.md`）。该结果属于返工前候选，本轮改动后需宿主重跑固定回归确认未回归；不重复发起真实计费请求。

### 11.1 逐项处置

| 审查项 | 归属 | 结论与处理 | 证据 |
|---|---|---|---|
| `saas_responsibilities`（C101/C118/C121/C127，`new_or_extended`） | 本次改动引入 | 报告指出 `validateVideoCandidates` 在 `configuration.go` 的 HTTP handler 内把「逐候选读取上游 provider」与「写入期路由规则」串起来，导入路径再重复一遍同样编排，形成新的、不可复用的 handler 职责。处理：新增 `internal/relay/video_configuration.go` 作为视频模型写入的应用用例 owner，`videoModelWriteGate` 一次完成「经 `upstreamProvider` 读取声明厂商 + 调用 `videoConfiguredRouteCode` 判定写入形状」；模型编辑（`routeModels`）与从服务导入（`importOneModel`）都只调用该操作，`configuration.go` 仅做传输映射，不再出现 `upstreamProvider(` 或 `videoConfiguredRouteCode(`。行为不变：混配 `mixed_video_providers`、Seedance 错模型 `invalid_seedance_model`、非法 provider、读取失败 `storage_unavailable`、零候选仍可保存、提交期二次复核不变。 | `internal/relay/video_configuration.go`、`internal/relay/configuration.go`、`internal/relay/video_policy.go` |

无其它主干已有问题或未决项：`baseline_findings=0`、`static_regressions=0`、`unresolved=0`；`architecture.json` 未改，未触碰无关模块。

### 11.2 持久回归

- 更新 `internal/relay/video_test.go::TestVideoRouteGateOwnership`：
  - 钉死 `configuration.go` handler 不得自行读取 provider 或执行写入期路由规则（出现 `upstreamProvider(` 或 `videoConfiguredRouteCode(` 即失败）；
  - `routeModels` 与 `importOneModel` 都必须调用 `videoModelWriteGate(`；
  - `videoModelWriteGate` 必须组合 `upstreamProvider(` 与 `videoConfiguredRouteCode(` 且不得复用提交解析器 `videoRouteFor(`；
  - 保留提交路径 `videoRouteFor(candidates)` 与两个门禁共享 `videoCandidateCode`/`videoAgreeOnProvider` 的断言。
- 修前复现：用审查候选 `f869c0da…:internal/relay/configuration.go` 替换当前 handler 后运行该用例 → FAIL `configuration handler must delegate the write gate to the owning operation`；恢复后 PASS。
- `tests/errorcodes/main.go`：返回码来源登记由 `validateVideoCandidates` 改为 `videoModelWriteGate`；覆盖 129 个码。
- `docs/engineering/console-architecture.md`：模块归属段增加 `video_configuration.go` 与上述契约测试说明。
- `design.md` §14：扫描器登记名由 `validateVideoCandidates` 更正为 `videoModelWriteGate`（设计决策不变，仅同步实现落点）。

### 11.3 本轮定向执行结果

| 检查 | 命令 | 结果 |
|---|---|---|
| 门禁契约（修前） | 候选 `f869c0da…` 的 `configuration.go` + 新用例 | FAIL（可捕捉原 finding） |
| 门禁契约（修后） | `go test ./internal/relay -run 'TestVideoRouteGateOwnership\|TestVideoProviderRuleOwner\|TestVideoStorageOwnershipContract\|TestVideoPolicyHasNoStorageCalls\|TestVideoProviderConfigurationAndFeasibility' -count=1` | PASS |
| 视频域全量 | `go test ./internal/relay -run 'TestVideo' -count=1` | ok |
| 非网络回归子集 | `go test ./internal/relay -run 'TestUpstreamModelImport\|TestModelKind\|TestConsoleMigration\|TestModelFavorites\|TestModelIdentity\|TestSpeech\|TestKindRateUnit\|TestBackup\|TestUpgrade\|TestSQLite\|TestResolveLocation\|TestDefaultInit\|TestConsoleUsageIdentity' -skip 'ActualHTTP\|RealHTTP\|TestUpstreamFailures\|TestHTTPRestartAndBackup' -count=1` | ok |
| CLI 部署/升级契约 | `go test ./cmd/model-relay -run 'TestDeploymentContractAndIdempotentUpgradeCLI\|TestCLIServeRejectsLegacySchema\|TestCLIManagementConfigurationContract' -count=1` | ok |
| 格式 / vet / 构建 | `gofmt -l`（无输出）、`go vet ./internal/relay ./tests/errorcodes`、`go build ./...` | 通过 |
| 错误码词典 | `go run ./tests/errorcodes` | 129 codes |
| 静态架构检查 | `python3 -I .harness/archcheck/inspect_project.py` | `conformant`（snapshot `56f7e6b7…`）；模型审查由宿主正式架构审查重跑 |
| 真实 Go 服务浏览器旅程 | 项目浏览器工具 `run`，scope default | 1280/1440/390 三视口 `console-real-go-ui result=passed`（受控上游，`controlled_http_not_supplier`） |

沙箱限制同前：本机禁止 loopback 监听，网络型 Go 用例（`*ActualHTTP`/`*RealHTTP`、`go test ./tests/browser`）与整条 `make verify-change` 交宿主执行；研发未读取、未回显私有凭据，未发起真实方舟请求。

### 11.4 待验/未决

1. 宿主重跑 `make verify-change`：本轮只改后端写入门归属，行为保持；受控组与 `real-seedance-private` 应继续通过（真实请求是否有必要再发一次由宿主按预算决定，研发不重复计费）。
2. 正式架构审查重跑：确认 `saas_responsibilities` finding 已消除且无新增项。
3. 本轮无界面/交互变化，视觉证据沿用 §8.5 同场景前后截图（1280/390）。
4. 合并前保持 #159/#90 开放；提交、推送与 PR 由平台执行。

## 12. 执行 32：真实回执原层证据与候选归属说明

### 12.1 使用者补充反馈

- 正式回归（执行 29）真实方舟文生与首帧图生各一次均 `succeeded`；脱敏报告 `test-results/verification/20261203T041055Z-2234906492/real-seedance.md`，SHA256 `a4a01ec142a1b6d9b17a757a606aa6cb59919b29416111c5faaa9ab4fbd5aedb`；受审候选 `f869c0da38a242b2a54275e2f7465f2c11c5af78`。
- 私有引用已由使用者安全归档（工作区 `test-results/private` 为空），避免自动重跑发出重复付费任务。
- 新 QA 需逐版核对创建、轮询、产物、用量上游契约及配置路径，并区分已有真实回执与新候选受控回归。

### 12.2 证据留存与校验

- 原层报告按字节原样复制为 `development/evidence/real-seedance-29.md`；复算 SHA256 与使用者给出的值一致（`a4a01ec1…5aedb`）。
- 报告仅含脱敏摘要（任务 ID 截断、模型、状态、token、字节数与摘要核对事实），不含凭据、完整提示词、图片原文或带签名链接。

### 12.3 本轮代码边界（相对受审候选 `f869c0da`）

`git diff --stat f869c0da38a242b2a54275e2f7465f2c11c5af78` 的代码差异只有路由归属返工与其用例/文档：

- `internal/relay/configuration.go`：删除 handler 内的 `validateVideoCandidates`，两个入口改调单一操作。
- `internal/relay/video_configuration.go`（新增）：`videoModelWriteGate` 组合存储读取与写入期规则。
- `internal/relay/video_test.go`、`tests/errorcodes/main.go`：契约用例与返回码来源登记。
- `docs/engineering/console-architecture.md`、`design.md`、本目录文档与证据。

以下供应商/提交路径相对候选**零差异**（`git diff --stat` 为空）：`internal/relay/video_provider.go`、`video_worker.go`、`video_api.go`、`video_store.go`、`video_schema.go`、`video_policy.go`。即厂商端点、请求载荷、轮询、产物取回、用量映射与配置持久化均未改变。

### 12.4 归属结论（按使用者口径）

- 既有真实回执归属候选 `f869c0da`，**不能标为新候选同版真实通过**；新候选当前只有受控回归证据。
- 具体差异：仅视频模型写入期的校验代码归属（handler → 单一应用操作）与其契约测试、文档；不涉及真实供应商交互路径。
- 必要复验范围（如使用者要求同版真实归属）：在宿主用新候选重新执行 `TestRealProviderSeedanceVideo` 的文生与首帧各一次（固定模型 `doubao-seedance-2-0-260128`），并把回执写入新回执目录。
- 私有引用已归档，自动固定回归的 post 组 `real-seedance-private` 预期为 `not_run/private_config_absent`，不会产生重复计费；是否补发真实请求由使用者决定。
- 新 QA 复核创建/轮询/产物/用量上游契约与配置路径时，应分别引用执行 29 的真实回执与本次候选的受控回归结果，不混用层级。

### 12.5 本轮验证

本步只新增/更新交付证据与说明，未改产品代码；执行 31 的定向结果继续有效。复核：`go test ./internal/relay -run '^TestVideoRouteGateOwnership$'` 通过；证据副本 SHA256 与反馈一致。
