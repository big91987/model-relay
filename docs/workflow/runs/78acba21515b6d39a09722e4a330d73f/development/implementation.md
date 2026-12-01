# Issue #153 实现记录（研发节点）

- Run `78acba21515b6d39a09722e4a330d73f`；节点 development；日期 2026-12-02
- 基线 main `7a07045`；设计 `../design.md`（Ready for Development）；需求 `../requirements.md`
- 结论：**实现完成，本地定向检查通过，交固定增量回归（make verify-change）与独立 QA**。验收执行口径按用户更正：固定增量入口 + 项目选测规则；本说明区分「沙箱已验」「宿主浏览器已验」「环境受限未验（非产品失败）」三类。

## 1. 改动清单（相对 main 7a07045）

| 位置 | 变更 |
|---|---|
| `internal/relay/video_schema.go`（新） | schema 6 DDL（video_tasks/video_images/局部索引）、`videoKindUpgrade` 官方十二步表重建（建新→复制→删旧→改名；重建期外键关闭、提交后恢复；逐表计数守恒）、`validateVideoSchema`、`recoverVideoTasks`（creating→create_unknown） |
| `internal/relay/video_provider.go`（新） | MiniMax v2 适配器：创建 `POST {base}/video_generation`（content[]，首帧 base64 Data URL role=first_frame，response_format=flat）、查询 `GET {base}/query/video_generation/{id}`（content.url/usage.total_seconds/error.code）、产物下载（预签名链接无 Authorization，120s 超时）；错误码映射表 1026/1027→内容拒绝、1008→余额、1004→鉴权、1002/429→限流、2013→参数、其余 provider_error；类型化 `errVideoTaskUnqueryable`（超窗哨兵，decision D-7） |
| `internal/relay/video_api.go`（新） | 五条管理路由（提交/列表/详情/产物/上传），独立于 consoleAPI 事务+全局锁（D-3）；operationStart/Finish 幂等（action=video_task.create，指纹含规范 params）；冻结限值（prompt≤7000、duration 4–15、resolution 枚举、ratio W:H、图≤30MiB/封套 31MiB、单边 256–5760、比率 0.4–2.5）；scopedRole 租户复核；`?tenant=` 沿 catalog 模式；列表不携带 prompt（R9）；产物仅 artifact_state=ready 且授权后返回，`?download=1` 附件文件名 `<alias>-<id8>.mp4` |
| `internal/relay/video_worker.go`（新） | 进程首个常驻 goroutine：StartVideoWorker(ctx)/StopVideoWorker（显式取消+Wait）；节拍 10s（Config.VideoPollInterval 仅受控夹具加速）；每拍先 advanceClock（D-4）；due 查询 queued/running（polled_at 节流）+succeeded/pending 产物重试；create_unknown/终态不轮询；轮询失败只写 last_poll_error 保持状态（AC-6.3）；超窗 query_expired=1 停轮（AC-5.3）；成功即下载入 BLOB（同事务 sha256）；multipart 魔数嗅探 jpeg/png/webp（x/image@v0.33.0，D-6） |
| `internal/relay/store.go` | 版本白名单 +6；InitConsole(At)→6；init 事务前连接级关外键（v6 重建需要）、提交后恢复 + foreign_key_check；openLocation 接入 recoverVideoTasks |
| `internal/relay/upgrade.go` | UpgradeConsole(At)→6；`target>=5 && from<5` 守卫（修复 5→6 重跑 ALTER）；`target>=6 && from<6` 重建+视频表；失败消息带 %w 根因 |
| `internal/relay/{configuration,protocol,console_api,backup,server}.go` | kind 域 +video（schema≥6 门）；endpointVideo 常量；catalog 按 kind 分支（video → protocol=minimax.video.v2、stream=false、unit=null）；backup/restore 版本白名单 6；admin() 旁路接入 videoAPI（不取 server.mu） |
| `cmd/model-relay/main.go` | deployment-contract `init_schema:6, serve_schemas:[6], upgrade_from:[1..5], backup/restore:[1..6]`；serve 门槛 6 + worker 显式启停（cancel 先于 Wait，先于 store.Close） |
| `web/src/shared/{copy,api,error-codes}.ts` | Page `videos` 注册；ApiClient.upload（FormData）原语；21 个新错误码中文词条 + invalid_model_kind 文案扩三域 |
| `web/src/features/videos.tsx`（新） | 提交表单（模型过滤 kind=video、字符计数、参数留空=随厂商默认、首帧上传+摘要、同内容重放复用同一操作标识、忙锁防双击）；任务列表（新→旧、状态/输入类型/费用恒未知/用量秒数、非终态 10s 轮询、卸载清理）；详情抽屉（厂商任务 ID、失败原因+纠正方向、query_expired/last_poll_error 如实标注、create_unknown 安全读回指引、`<video>` blob 预览+下载、按失败任务回填=经授权 GET 详情） |
| `web/src/features/editors.tsx`、`web/src/app/App.tsx`、`web/src/styles/app.css` | 模型编辑器能力类型下拉（chat/embeddings/video，默认 chat）；页注册；`#video-form` 网格布局 |
| `web/tests/videos.test.tsx`（新） | 11 个组件用例：目录过滤/空态/目录失败重试、本地校验不触网、幂等键与同内容重放、参数最小携带、上传预检、列表呈现（费用未知不伪造 0）、失败详情+纠正、create_unknown/超窗标注、轮询注册与卸载清理 |
| `tests/browser/console.go` | 夹具上游新增受控 MiniMax v2 面（创建计数、确定性状态序列 queued→running→succeeded、422(1026) 拒绝、超窗 invalid task_id、预签名产物固定字节）；schema=6；VideoPollInterval=1s（仅夹具）；**worker 用专用可取消 ctx，ui.stop 先 cancel 再 Wait 再关库**（修复本次挂起缺陷，见 §4） |
| `tests/browser/console.mjs` | 视频旅程段（每视口）：管理 API 建 video 模型+授权→空态→文生提交→同操作重放（video_creates==1）→费用未知→成功→详情（厂商任务 ID）→预览 blob 源→下载字节 sha256 断言→首帧上传（320×300 PNG 确定性构造）+提交→输入类型可区分→非法图片（100×100）拒绝且不触厂商→失败映射（敏感内容词典文案+纠正方向）→按任务回填（授权 GET 回执断言）→纠正重提（creates==4）→刷新查回 4 行；编辑器能力类型断言（默认 chat）；all-pages 加视频任务；allowedPages+coverage 更新 |
| `tests/change-rules.json` | relay-go-shared match 增 `internal/relay/video*.go`（AGENTS 约定的模块边界登记；该登记本身按 toolchain 规则扩 full-quick） |
| `tests/realprovider/realprovider_test.go` | TestRealProviderVideo：env 注入（PROVIDER_VIDEO_BASE_URL/TOKEN/T2V_MODEL/I2V_MODEL）；缺失 → 写 Blocked 报告 + Skipf（AC-12.2 当前无凭据）；有凭据时两种模式各一次真实生成（自绘真实 JPEG 首帧），报告脱敏 |
| `internal/relay/video_test.go`（新） | 11 个 Go 用例（见 §2） |
| `docs/engineering/{console-architecture,sqlite-lifecycle}.md` | 十一页路由表；schema 6 契约、升级链、重建与恢复语义、上传/下载边界 |
| `go.mod/go.sum` | 新锁定依赖 `golang.org/x/image v0.33.0`（webp 解码，D-6；toolchain 规则扩 full-quick） |

`architecture.json` 无需变更：新文件均落入既有模块声明（`internal/relay/*.go`、`web/src/features/**`）。

## 2. AC → 持久用例 → 本地执行结果

| AC | 用例/旅程 | 结果 |
|---|---|---|
| AC-1.1 kind 配置/目录暴露 | `TestVideoFreshInstallAndKindGates`（video 模型创建、catalog protocol/stream/unit）；journey `video-model-setup`+`video-page-empty` | ✅ 本沙箱实跑通过；✅ 宿主浏览器 3 视口 |
| AC-1.2 能力错配 | 同上（chat/embeddings 网关调用 → 400 model_not_chat/model_not_embeddings、留 rejected 记录、厂商零调用）；组件测试（playground 既有断言保持，videos 页只含 video 模型） | ✅ |
| AC-1.3 空态不注入 | `TestVideoSchemaFiveGates`、videos 页空态（「待配置…」+提交禁用）、journey 空列表断言 | ✅ |
| AC-2.1 字段级校验不触网 | `TestVideoFirstFrameJourneyAndInputValidation` 校验矩阵（10 例）+ 组件测试；journey 非法图片 | ✅ |
| AC-2.2 提交→列表→厂商关联→成功可预览下载 | `TestVideoTextJourneyIdempotencyArtifactAndFees`；journey 全段 | ✅（下载字节 sha256 实测一致） |
| AC-2.3/AC-4 操作标识与防重 | 同上（同操作重放同任务、指纹冲突 409、creates==1）；组件测试「同内容重放复用同一操作标识」；journey video_creates 断言 | ✅ |
| AC-3 首帧旅程/去重/输入类型可区分 | `TestVideoFirstFrameJourneyAndInputValidation`（去重同 id、content[] first_frame Data URL、列表 mode）；journey 首帧段 | ✅ |
| AC-5.1 刷新查回 | `TestVideoRestartConservation` + journey reload 断言 4 行 | ✅ |
| AC-5.2 服务重启恢复 | `TestVideoRestartConservation`（真实 Close/Open + worker 续推到 succeeded+ready）；journey 由 console.go 的重启持久化检查覆盖既有行为 | ✅（Go 层） |
| AC-5.3 超窗如实标注 | `TestVideoFailureMappingRestartAndPollSemantics`（invalid task_id → query_expired=1、状态保持、停轮）；组件测试超窗文案；journey 不含（Go 层覆盖） | ✅ |
| AC-6 状态语义/失败映射/轮询失败 | 同上（422(1026)→video_content_rejected、1008→余额、500→last_poll_error 保态）；journey 失败+纠正段 | ✅ |
| AC-7 产物权限/链接边界/字节一致 | `TestVideoTenantIsolation`（他租户 404、匿名 401、字节不泄漏）；journey 预览 blob 源+下载 sha256 | ✅ |
| AC-8 费用未知/计量零改动 | `TestVideoTextJourneyIdempotencyArtifactAndFees`（requests/charge_entries 计数 0、详情无 fee 字段）；UI 恒显未知；组件测试 queryByText('0') 为空 | ✅ |
| AC-9 租户隔离/授权变化 | `TestVideoTenantIsolation`（正/反、grant 后可提交、跨租户全拒绝） | ✅ |
| AC-10.1 schema 演进契约 | `TestVideoSchemaSixMigrationConservesData`（5→6 带数据守恒、左残留表注入失败→源保留 5、备份先行、already_current 幂等）；既有迁移链测试全绿（1/2/3/4→6） | ✅ |
| AC-10.2 重启守恒 | `TestVideoRestartConservation`（任务行/厂商关联/BLOB 跨重启） | ✅ |
| AC-10.3 验证入口 | 按 §9 用户更正：`make verify-change`（go run ./tests/verify -change）+ change-rules；本地已跑可运行分量（gofmt/vet/mod verify/build/console-test/node tests/video+迁移定向 go test）；**完整所选范围交固定回归节点**（本沙箱禁本地 bind，见 §3） | ⏳ 待固定节点 |
| AC-11 受控浏览器旅程/双视口 | journey 视频段（1280/390/1440 全部 passed，正常退出）；既有断言未弱化未删除（ten-pages 旅程在基线前端还原运行全绿） | ✅ 宿主浏览器 |
| AC-12 真实供应商 | `TestRealProviderVideo` 无凭据 → Blocked 报告 + Skip（实测 Skip 输出：missing PROVIDER_VIDEO_*）；受控证据不回填 | ✅（Blocked 口径，符合 AC-12.2 当前已知状态） |

相邻回归（本地定向实跑）：既有迁移链（1/2→6、3→6、4→6 守恒与 favorites/kind 迁移）✅；console-test 全量 17 文件 70 用例 ✅；node --test 70/70 ✅；errorcodes 111 码全覆盖 ✅；deployment-contract 实测输出与单一事实一致 ✅。

## 3. 环境受限证据（非产品失败；不写为通过）

- 本执行环境的原生 Bash 沙箱禁止本地端口绑定（`listen tcp 127.0.0.1:0` → `bind: operation not permitted`）。03:23 前后两次未过滤的 Relay/CLI 包检查因此出现 `TestMeteringTerminalActualHTTP` 等 Real/Actual HTTP 与进程类用例失败——失败输出均携带同一 bind 错误，已保留于 `development/evidence/dev-focused-checks.log` §三，未删改；这些用例在宿主（固定回归/独立 QA）执行。按用户指示，本环境不再重复跑未过滤的 Relay/CLI 包。
- 既有严格断言全部保留：未删除/未弱化任何既有用例；`tests/browser/console.mjs` 基线段在「还原 main 前端」的对照运行中全绿（ten-pages），候选在十一页覆盖下全绿。

## 4. 本次发现并修复的真实缺陷

1. **受控浏览器 harness 的 worker 生命周期缺陷**（用户 03:45 反馈的挂起；保留故障证据为准——期间一度以旧候选重试，已按用户指示停止）：`openConsoleHandler` 用 `context.Background()` 启动视频 worker，`StopVideoWorker` 只 Wait → 无退出信号 → journey 结束后 `ui.stop()` 永久阻塞。修复：harness 用专用可取消 ctx，stop 先 cancel 再 Wait 再关库（`tests/browser/console.go`）；同时把 worker tick 的 provider 调用改为以 worker ctx 为父（`internal/relay/video_worker.go`），取消能中止在途调用；新增 `TestVideoWorkerLifecycle`（cancel→Stop 返回→store 可关，`-race` 实跑）。生产 serve 路径复核：worker 挂 root ctx，`Serve` 返回后显式 `cancel()` → `StopVideoWorker()` → `defer store.Close()`。修复后复验：1280/390/1440 全部 exit 0 正常退出；按用户「修复后只复验一次」指示，最终对当前候选仅再跑一次 1280（20:14:43Z，21.4s，ok=true，单次复验记录见 evidence §四）。
2. **5→6 升级会重跑 schema-5 ALTER**（本地迁移测试暴露）：`target>=5` 缺 `from<5` 守卫 → 5→6 失败。修复并用带数据迁移测试覆盖。
3. **models 表重建顺序**：现代 SQLite 在 RENAME 时会改写子表 REFERENCES（与 foreign_keys pragma 无关），「先改名再建新」会把子表指向废弃名；改为官方十二步顺序（建新→复制→删旧→改名）+ 事务外关外键 + 提交后 foreign_key_check，以 1/2/3/4/5→6 全链迁移测试验证。
4. **视频表单布局**：`#video-form` 缺 grid 规则导致字段内联；补 `#video-form{display:grid;gap:10px}`（styles 变更命中 react-styles 规则 → 390 旅程复跑通过）。
5. **纠正回填需要详情数据**：列表行不携带 prompt（R9），回填改为经授权 GET 详情（journey 加回执断言）。

## 5. 截图证据（脱敏，development/evidence/，复现：`go run ./tests/browser -quick -console-width=<w>`，截图落 test-results/）

- `before-console-1280.png` / `before-console-390.png`：固定基线（main 7a07045 前端，经平台浏览器工具实跑；十页导航、无视频任务入口）。
- `after-console-1280.png` / `after-console-390.png`：候选十一页导航（新增「视频任务」）。
- `after-videos-queued-<w>.png`：提交后任务列表（排队/失败/成功并存、输入类型区分、费用恒「未知」）。
- `after-videos-first-frame-form-<w>.png`：首帧上传后的表单摘要（image_id、尺寸、字节）。
- `after-videos-<w>.png`：旅程收尾（刷新查回后 4 行任务全量）。
- 所有截图密码输入为掩码、无凭据/用户数据；同场景（受控上游、同一旅程数据）、同视口（1280/390/1440）。

## 6. 待固定回归与独立 QA 执行

1. `make verify-change`（`VERIFY_CHANGE_BASE`/`HARNESS_BASE_COMMIT`=7a07045）。命中组：relay-go-shared（video*.go 已登记）、relay-go-local（configuration/upgrade）、relay-go-tests、react-shared、react-features、react-tests、browser-harness-go、browser-harness-mjs、node-test-files、docs；go.mod/go.sum 与 change-rules.json 登记按 toolchain 规则扩 full-quick；tests/realprovider 无规则 → fallback full-quick（复测 verify-change 自身）。
2. 宿主执行 `go test -race ./internal/relay`、`go test ./tests/browser`、`make verify-quick-gates` 全量分量（本沙箱禁 bind）。
3. 真实供应商视频核验：注入 `PROVIDER_VIDEO_BASE_URL`/`PROVIDER_VIDEO_TOKEN`/`PROVIDER_VIDEO_T2V_MODEL`/`PROVIDER_VIDEO_I2V_MODEL` 后 `go test ./tests/realprovider -run TestRealProviderVideo`，报告写 `REALPROVIDER_VIDEO_REPORT`；缺授权凭据维持 Blocked（AC-12.2 当前状态）。
4. 架构审查关注点：videoAPI 旁路 server.mu 的一致性论证、worker 单 goroutine 纪律、表重建外键处理。

## 7. 固定回归回执（执行 6）→ 两缺陷修复（执行 7）

### 7.1 回执与根因

固定回归（`make verify-change`，基线 7a07045，回执 20261201T201559Z-2653280963）返回两个真实失败，完整日志留存 `development/evidence/verify-change-failed-receipt-20261201.log`（744554 字节未删改，摘录 `verify-change-failures-excerpt.log`）：

1. **full-quick：1440 视口 `video-duplicate` 断言 `5 !== 1`**。根因不在产品：`tests/browser/console.go` 的受控上游计数器 `videoCreates` 是进程级全局，一次 `go run ./tests/browser -quick` 在同一进程内顺序跑 1280→1440→390 共用一个上游 fixture；每视口旅程恰有 4 次厂商创建（断言 559/611/638 要求 1/2/4），1440 首次提交后读到 4+1=5。快照字段 `video_task_count:1` 佐证幂等去重本身正常、失败的是计数断言。此前「390/1440 全绿」来自按宽度分进程的诊断运行，计数每进程从零，掩盖了泄漏。
2. **`TestMigrationUpgradeTargetContracts/production_cli`（go-tests-browser 组）**：场景仍钉上一里程碑的升级目标 schema 5，而本候选 CLI 升级目标已是 6（`cmd/model-relay/main.go:62` 部署契约 init_schema:6/upgrade_from:[1..5]；`relay.Init` 仍建 schema 2，FromSchema 断言不受影响）。

### 7.2 修复

| 文件 | 改动 |
|---|---|
| `tests/browser/console.go` | 新增 `resetVideoFixture()`（turnMutex 下重置任务表 + 原子计数清零），每视口循环开始时调用；绝对计数严格断言全部保留 |
| `tests/browser/journeys_test.go` | 新增 `TestVideoFixtureResetsBetweenWidths`：计数/任务表必须不跨视口边界存活；变异校验（去掉 `videoCreates.Store(0)`）实跑 FAIL 后恢复，证明能捕捉该缺陷。全宽度调用点本身由 browser-quick 固定覆盖 |
| `tests/browser/migration_test.go` | `production_cli` 场景期望 5→6，migrated 处置判定同步 |
| `tests/browser/migration-console.mjs` | 生产升级后 healthz `storage_schema` 期望 5→6（`migration.go:352` 已断言升级目标 6，本文件此前漏改）；PASS 文案与「schema 3」过时注释同步更正 |

**执行事故与恢复（如实记录）**：变异校验后用 `git checkout` 恢复 `console.go` 时误将文件整体回退到主干基线，抹掉执行 5 在该文件的全部改动。已按上下文中对执行 5 全文的两段完整 Read（1–200、200–408 行）精确重建，尾部两函数（`startConsoleUI`/`verifyConsolePersistence`）以执行 5 编译产物（工作区 go 构建缓存中的包归档）为证据核验：全部包函数符号清单一致、`startConsoleUI.func1/func2` 与 `verifyConsolePersistence.deferwrap1/2` 闭包形状与 HEAD 逐一对应、两函数全部字符串字面量与 HEAD 零差异且无新增 restart 相关字面量，故按 HEAD 原文补回。复核：`git diff` 中两函数仅以未变更上下文行出现；`go build ./...`、`gofmt -l`、`go vet ./tests/browser` 全绿。

### 7.3 本轮已执行验证

- 沙箱定向（workspace 本地 GOCACHE，均实跑）：`go test -race ./tests/browser -run 'TestVideoFixtureResetsBetweenWidths|TestMigrationUpgradeTargetContracts'` → ok（production_cli 现按 schema 6 通过）；`go build ./...`；`gofmt -l`；`go vet ./tests/browser`；`node --check tests/browser/migration-console.mjs`。
- 宿主复验（平台浏览器工具 default 范围，单次）：一次进程顺序 1280→1440→390 全旅程 passed（20:39:48–20:40:54Z，65.3s，exit 0）——正是此前 `5 !== 1` 的失败场景，1440/390 计数断言在重置修复后成立。既有断言未删除未弱化。
- 环境限制不变：本沙箱禁本地 bind，`make browser` 非快速阶段（迁移旅程）与全量 `go test ./tests/browser` 仍需宿主。

### 7.4 交回固定回归 / 独立 QA

1. `make verify-change`（基线 7a07045）重跑：上轮失败的 full-quick（browser-quick 多视口）与 go-tests-browser 两组应转绿；其余组本轮无相关改动。
2. `migration-console.mjs` 的端到端覆盖在 `make browser` 非快速阶段（宿主），不在 verify-quick-gates 范围；如 QA 覆盖迁移旅程请一并核对 healthz schema=6 断言。
3. 真实供应商视频（AC-12）仍按 §6.3：无授权凭据维持 Blocked，不回填。
4. 截图证据与 §5 相同且未变更（本轮无用户可见界面变化）。

## 8. 架构审查响应（执行 10）

### 8.1 回执核对（外部材料，仅事实输入）

- 审查回执：节点 code_review 执行 9，exit 10；`architecture_model_status=findings`；`review_mode=incremental`；基线 `7a07045` → 候选快照 `efdf2336751b7e837bb4b0177df7bbd9d13ede5f`（即本工作区候选）；`source_unchanged=true`；`static_regressions=0`、`baseline_findings=0`、`advisories=0`、`unresolved=0`、`blockers=[]`。
- 两份报告已读并留存：`harness-output/architecture/latest-report.json`（archcheck 0.4.1，规则全过）与 `harness-output/architecture-disposition.json`（模型评审 4 条 findings，全部 `disposition=new_or_extended`）。
- **逐项定性：4 条均为本次候选引入（主干无视频能力，baseline_findings=0 佐证），无一条属于主干已有问题被本次加重。**

### 8.2 逐项处置与修复（行为保持重构，不改任何 AC 行为、不删弱断言）

| # | 检查 | 定性 | 处置 |
|---|---|---|---|
| 1 | `gateway_upstream_separation` | 本次引入，接受并修复 | 修复前 3 处直接构造 `&minimaxVideo{...}`（`video_api.go` dispatchVideoCreate、`video_worker.go` pollVideoTask/videoDownloadProvider），凭据解封与 URL 归一内联在策略代码。修复后：**唯一构造点** `videoAdapterFor`（`video_provider.go`），向下只暴露接口缝——生成 `videoProviderFor`→`videoProvider`、产物传输 `videoFetcherFor`→新增 `videoArtifactFetcher` 接口；api/worker 只持接口。三处错误文案逐字保留。**残留（如实记录）**：适配器仍在 package relay 内——`architecture.json` 声明 relay 为单平面模块（`internal/relay/*.go`，allow:[]），本期拆新 Go 包需改声明边界，超出本里程碑范围（设计 D-1 已把 v1/多供应商列为后续局部新增）；接口缝就绪后该拆分是局部改动。 |
| 2 | `business_rule_ownership` | 本次引入，接受并修复 | 新增 `internal/relay/video_policy.go` 作为视频业务规则唯一归属：冻结限值常量、`VideoTaskInput`、`canonicalVideoParams`、`validateVideoInput`（含 validResolution/validVideoRatio）、`videoAuthorizedModel`、`videoCandidate`、`videoTaskMode`（原 videoCreate 内联的 mode 派生提取为函数）、`sniffVideoImage`（原误放 video_worker.go）、`videoDigest`；全部不触碰 `http.Request/ResponseWriter`。`video_api.go` 现在只剩传输适配（解码/路由/事务编排/响应投影），文件头注释声明分层。粒度说明：架构自检的 review_checks 本身拒绝强迫多层（「do not require four business layers」）；在声明的 relay 单包模块内，文件级归属 + 函数缝是恰当层。 |
| 3 | `state_ownership` | 本次引入，接受并修复 | Server 上两个裸可变字段（`videoWorker sync.WaitGroup` + `videoPollInterval`）收进专用组件 `videoPollWorker`（`video_worker.go`：interval + WaitGroup + `cadence()/start(ctx,server)/stop()`）。Server 只持一个值类型字段 `videoPolls`（零值可用——既有 `&Server{}` 字面量构造的测试不受影响）；`New()` 以 `Config.VideoPollInterval` 播种。`StartVideoWorker/StopVideoWorker` 保留为委托，`cmd/main.go` 与 `tests/browser/console.go` 接线零改动。 |
| 4 | `testability` | 本次引入（reviewer 自评 modest），接受并修复 | (a) `TestVideoWorkerLifecycle` 增补组件 cadence 契约断言（零值→官方 10s、覆盖生效），不依赖 cmd 接线；(b) 新增 `cmd/model-relay` `TestCLIServeVideoWorkerShutdownContract`：钉死生产 serve 接线——worker 必须挂在可取消 root ctx（禁止 `StartVideoWorker(context.Background())` 这一实际挂起缺陷形态）、`cancel()` 紧邻 `StopVideoWorker()` 先取消后等待。运行时对面为既有 cancel→Stop 返回→store 可关用例；源码契约模式沿 `tests/health-history` 先例，为可捕捉该缺陷的最小测试层。 |

### 8.3 本轮已执行验证（实录 `development/evidence/arch-review-response-checks.log`）

1. `gofmt -l`（relay/cmd/tests-browser/web）空；`go build ./...` 通过；`go vet ./internal/relay ./cmd/model-relay ./tests/browser` 通过。
2. `go test -race -count=1 ./internal/relay -run 'TestVideo'` → ok（17.2s，含 lifecycle/幂等/租户隔离/迁移门/轮询语义）。
3. `go test -race -count=1 ./internal/relay -run 'TestVideo|TestMigration|TestSchema|TestUpgrade'` → ok（迁移链/升级契约全绿）。
4. `go test ./cmd/model-relay -run 'TestCLIServeVideoWorkerShutdownContract|TestDeploymentContractAndIdempotentUpgradeCLI|TestCLIManagementConfigurationContract'` → ok（含新增接线契约）。
5. **变异校验（先证可捕捉缺陷，再证修复通过）**：变异 1（删 main.go 的 StopVideoWorker 收尾）→ 新契约测试 FAIL；恢复 → PASS。变异 2（cadence 忽略 interval 覆盖）→ `TestVideoWorkerLifecycle` FAIL；恢复 → PASS。恢复后 grep 复核无残留、gofmt 干净。
6. **宿主复验（平台浏览器工具 default 范围，单次，21:03:26–21:04:29Z，63.2s，ok=true，exit 0）**：一进程顺序 1280→1440→390 全旅程 passed，视频段覆盖提交幂等/成功预览/下载/失败纠正/刷新查回——重构后的 worker 生命周期与接口缝在真实服务旅程正常退出。本轮无用户可见界面变化，截图证据沿用执行 5 成对产物。
7. 环境限制不变：本沙箱禁本地 bind，全量 `go test ./internal/relay` 与 browser 非快速阶段交固定回归/宿主（不重复本地未过滤包）。

### 8.4 交回固定回归 / 独立 QA

1. `make verify-change`（基线 7a07045）重跑：本轮改动命中 `internal/relay/{video_api,video_policy,video_provider,video_worker,server,video_test}.go` 与 `cmd/model-relay/main_test.go` → `relay-go-shared`、`go-relay`、`go-tests-browser` 组照常应绿；前端零改动。
2. 真实供应商视频（AC-12）仍无授权凭据，维持 Blocked，不回填。
3. 架构残留（适配器物理位置在 package relay）已在本节 8.2 #1 如实记录，属后续里程碑的局部拆分项，不在本期验收范围。

### 8.5 发布候选卫生（用户补充指令，交接前执行）

- 工作区根目录未跟踪文件 `browser`（16,078,354 字节 arm64 Mach-O 可执行，Dec 2 04:38，上轮 `go build ./tests/browser` 的可再生副产物）已被旧审查候选 `efdf2336` 误收为待发布文件。已核实项目无任何构建/消费入口指向根目录 `browser` 二进制（Makefile 只构建 `bin/model-relay`）后删除；`git status` 复核该文件不再出现。
- 本轮为沙箱创建的 `.gocache/` 本地构建缓存一并删除；后续本地临时构建统一用 `$TMPDIR` 缓存与编译检查命令（不产生根目录二进制），已实测 `GOCACHE=$TMPDIR/... go build ./internal/relay ./cmd/model-relay ./tests/browser` 通过且无产物落盘。
- 未跟踪集合现仅含：任务文档（`docs/workflow/runs/78ac…/`）、视频功能源码与测试（`internal/relay/video*.go`、`web/src/features/videos.tsx`、`web/tests/videos.test.tsx`）、平台 `workflow-output/` 命令日志。原代码、测试与正式证据零改动；`browser` 从 verify-change 的规则外触发清单消失，属候选净化，不改任何门禁口径。

## 9. 架构审查第二轮响应（执行 14）

### 9.1 回执核对（外部材料，仅事实输入）

code_review（执行 13）exit 10、regressions=4：命令版本 43→44 正式升级后复审**原候选**（candidate 6550f49，source_unchanged=true，即执行 10 交接树），4 条 finding 全部引用本批差异内 change ID（C5–C12、C41–C759、C943、C1720–C1824），不再是超出差异的引文——命令升级解决了上一轮误报，本轮为**新一批、范围真实的发现**，与执行 9 已修复的四项不重复。baseline_findings=0、static_regressions=0、blockers=[]、unresolved=0。报告：`harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。

### 9.2 逐项处置（与审查 check 名一一对应）

1. **state_ownership（main.go）**：`videoPollWorker.start` 自派生可取消 loop context 并持有 cancel；`stop()` 先取消后等待（自足收尾契约，零值组件 stop 立即返回）。`main.go` 在启动点 `relayServer.StartVideoWorker(root)` 紧跟 `defer relayServer.StopVideoWorker()`，删除 Serve 返回后的内联 `cancel(); StopVideoWorker()`——任何返回路径（含 Serve 错误、未来新分支）都按 LIFO 先于 listener/store 关闭解开 worker。
2. **module_responsibilities（video_api/video_worker 内联 SQL）**：新建 `internal/relay/video_store.go` 为 `video_tasks`/`video_images` 全部存储语句的唯一归属层：创建插入（加入调用方事务）、按 id 读、分页列表、产物字节、图片元数据/数据、上传 upsert+读回、到期集合、进度/标注/过期/失败/成功/产物落库（各自短事务）、create 结算、`recoverVideoTasks`（自 video_schema.go 迁入）。`video_api.go` 只剩传输+事务编排+投影（与其文件头声明的契约一致）；`video_worker.go` 只剩调度+seam 调用+薄委托；`video_policy.go` 的 `validateVideoInput` 改为纯函数（图片记录由存储层加载后传入）；`videoFetcherFor` 的 upstream 读取也走存储层。新增源码契约 `TestVideoStorageOwnershipContract` 钉死归属。
3. **business_rule_ownership（能力元数据/schema 级别）**：`video_policy.go` 新增 `kindCapabilities`（每 kind 的 protocol/stream/rateUnit 表，catalog 投影只引用）、`videoKindSchema=6`（configuration 写门槛、API 面 410 门、worker 启动/轮询门统一读取）。SQL 中的 kind 谓词本就引用 `endpointVideo` 常量，未改动。
4. **gateway_request_lifecycle（取消→结果语义）**：`video_policy.go` 新增 `videoCreateContext`——厂商创建调用用 `context.WithoutCancel(request.Context())` 与请求取消解耦：客户端断连不再把在途提交打成 `create_unknown`，任务落真实厂商结论、刷新可查回（适配器自有 30s 预算兜底）；`videoShutdownInterrupt` 统一归属轮询/下载的停机中断语义——取消不是厂商裁决，标注归属消息并保持任务与产物状态。`dispatchVideoCreate` 的 unknown 分类保持（真正的厂商超时/网络仍如实 unknown）。

### 9.3 持久回归（全部进入既有 `go test` 发现入口）

- `TestVideoWorkerLifecycle` 增强：零值组件 stop 立即返回；**调用方从不取消的 start context（context.Background，即 2026-12-02 挂起缺陷形态）也必须由 StopVideoWorker 释放**。
- `TestCLIServeVideoWorkerShutdownContract`（cmd 源码契约）改为钉新契约：启动行紧跟 defer stop、禁止 `StartVideoWorker(context.Background())`、stop 全程只此一处。
- 新增 `TestVideoCreateSurvivesClientDisconnect`：请求 context 先取消再进 handler（断连竞态最坏情形），用尊重取消的传输包装 fixture——任务必须落 `queued`+真实厂商任务号而非 `create_unknown`，且同操作幂等重放不二次创建。
- 新增 `TestVideoWorkerShutdownInterruptKeepsState`：轮询与产物下载在取消 context 下标注归属消息、保持 queued/pending 状态，不误判为存储退化。
- 新增 `TestVideoStorageOwnershipContract`：video 表语句只允许出现在 `video_store.go`（持久化）与 `video_schema.go`（DDL+schema 探针）。

### 9.4 已执行验证（实录 `development/evidence/arch-review-round2-checks.log`）

1. gofmt 空；`go build ./...` 绿；`go vet ./internal/relay ./cmd/model-relay ./tests/browser` 绿。
2. `go test -race ./internal/relay -run 'TestVideo' -parallel=4` → ok（18.1s）。
3. cmd 非 bind 用例全绿（含新契约测试）；`TestCLIInstallationCommands` 需真实端口占用验证（127.0.0.1:0 bind EPERM），属既知沙箱限制交宿主，非产品失败。
4. **变异校验 5 组（先 FAIL 后恢复 PASS，全部留档）**：①删 defer stop → cmd 契约 FAIL；②stop 去掉自取消 → lifecycle FAIL；③video_worker.go 内联 UPDATE → 归属契约 FAIL；④创建退回 request.Context() → 断连测试 FAIL（变异实跑确认落 create_unknown，即审查描述的缺陷形态；首版测试因 fixture 不检查取消而漏捕，已改用尊重取消的包装传输后重跑生效）；⑤shutdown interrupt 恒空 → 中断测试 FAIL。恢复后 grep 无残留。
5. 候选卫生：全部临时构建用 `$GOCACHE=$TMPDIR` 缓存，工作区根目录无 `browser` 等构建产物（ls 复核不存在）；源码零未跟踪新增（仅 video_store.go 属本批源码）。

### 9.5 交回固定回归 / 独立 QA

1. `make verify-change`（原入口原门禁）：本轮新增改动文件 `internal/relay/video_store.go`（新）、`video_api.go`、`video_worker.go`、`video_policy.go`、`video_provider.go`、`video_schema.go`、`console_api.go`、`configuration.go`、`video_test.go`、`cmd/model-relay/main.go`、`main_test.go`、两份工程文档 → relay-go-shared、go-relay、go-tests-browser 组应保持全绿；前端零改动。宿主需补验：cmd 包 `TestCLIInstallationCommands`（bind）与 browser 全阶段。
2. 真实供应商视频（AC-12）仍无授权凭据，维持 Blocked。
3. 无用户可见界面变化；截图沿用执行 5 成对产物。

## 10. go-relay 预算取消分析（执行 16，2026-12-02；零代码变更）

### 10.1 触发与现象

tests 执行 15（回执 `20261201T214243Z-1890428956`）：`full-quick`（188.5s，含三视口 console+video 旅程）与 `go-tests-browser`（23.3s）均绿；`go-relay`（`go test -race -count=1 ./internal/relay -parallel=4`）在 600s 预算处被取消（`execute_ms=600005`、`exit=-1`、**cancelled=true**、无任何 FAIL 输出）→ GATE_END exit=1。取消≠测试失败：该阶段没有产出任何用例级失败信息。

### 10.2 既有回执耗时基线（摘录 `development/evidence/go-relay-receipt-timings-20261202.log`）

| 固定回归回执 | 树 | go-relay 耗时 | gate 结果 |
| --- | --- | --- | --- |
| 20261201T201559Z | 232 文件（返工二轮前） | 521.2s exit=0 | 失败在 browser-quick/go-tests-browser（另因，已修） |
| 20261201T204237Z | 232 文件 | 504.4s exit=0 | **全绿** |
| 20261201T210813Z | 232 文件 | 513.1s exit=0 | **全绿** |
| 20261201T214243Z | **233 文件（当前候选，+video_store.go）** | ≥600s **cancelled** | go-relay 取消 |

基线 504–521s / 预算 600s → 原始利用率 84–87%，余量仅 ~80–95s。

### 10.3 本地最小复现（沙箱，21:59Z 起；实录 `go-relay-local-timing-20261202T0559Z.log`）

`GOCACHE=$TMPDIR/gocache go test -race -count=1 ./internal/relay -parallel=4 -v`：

- **355.706s 正常收官**：183 顶层用例 = 117 通过 + 51 失败 + 15 跳过；0 panic、0 超时、0 goroutine dump → **当前候选无挂起**。
- 51 个失败**全部**为 `real HTTP listener unavailable: listen tcp 127.0.0.1:0: bind: operation not permitted`——§3 已登记的沙箱 bind 限制（embeddings ActualHTTP 组自带沙箱自跳即 15 SKIP；其余用例监听不可用即 fatal，宿主固定节点实际执行该路径）；去重后无任何非 bind 的断言失败。
- 计时特征：最大单用例 5.35s，大量用例 1–2.7s（含 `-parallel=4` 信号量排队膨胀）——耗时均匀分摊，**无单点慢用例**；本批新增用例为毫秒级（§9.4：video 定向 -race 全量 18.1s；worker 仅 lifecycle 用例启动且 1ms 节奏即停）。

### 10.4 根因判定：环境性超时（宿主高负载窗口），非测试失败、非挂起

- 取消时刻负载：21:59Z（取消后 3 分钟）实测 `uptime` load **36.56 / 38.58 / 29.73**——15min 均值恰好覆盖 go-relay 窗口（21:46–21:56Z）。84–87% 的预算利用率在 load≈30 窗口下约 +15–20% 膨胀即触顶。
- 架构返工二轮对 go-relay 的增量成本为毫秒级（10.3），非根因；两轮候选仅差 video_store.go 抽取与少量新用例。

### 10.5 处置

1. **零代码变更**：无产品/测试缺陷可修；不触碰门禁与选测预算（600s 归 `tests/change-rules.json` 固定口径，研发不调整）。
2. 证据留存：`go-relay-local-timing-20261202T0559Z.log`（原始 -v 全量）、`go-relay-receipt-timings-20261202.log`（四回执耗时 + 树哈希 + 负载取样）。
3. 交回固定回归**重跑同一候选**（树零变更）；若再现同型预算取消（cancelled=true 且无 FAIL 输出），连同本节证据将「预算 vs 宿主负载」匹配问题按流程交维护方裁定，不本地复跑固定门户。

### 10.6 二次复跑再现同型取消（执行 18 记录，2026-12-02；候选零变更）

按 10.5.3 约定由固定回归重跑同一候选（tests 执行 17，回执 `20261201T221005Z-2267361643`，command_revision 45，exit_code=2）：

- **go-relay 再次在预算整点取消**：`exit=-1`、cancelled=true、`execute_ms=600006`；verify.log 第 403–405 行 START/END 之间无任何输出，全日志 0 条 `--- FAIL` 断言 → 同型取消，非测试失败。
- 其余两组均绿：`full-quick`（223.7s，exit=0，三视口 console+video 全旅程通过）与 `go-tests-browser`（21.4s，exit=0）。
- **同一棵候选树两次触顶**：本回执 source_before/after 的 working_tree_sha256 均为 `608ef113…`，与执行 15 被取消回执的树哈希完全一致；`source_unchanged=true`、`candidate_unchanged=true`。
- 取消后 22:25Z 负载取样 `30.29 / 28.93 / 26.40`（15min 均值覆盖 go-relay 窗口 22:14–22:24Z），与执行 15 的 21:59Z 取样（36.56/38.58/29.73）同处高负载窗口。
- 回执完整性：本地 verify.log 实算 sha256 `23c2c12a…` 与 Connector 回执 log_sha256 一致；原始摘录已追记入 `development/evidence/go-relay-receipt-timings-20261202.log`。

**判定升级**：连续两次、同一候选树（`608ef113…`）、均在 600s 预算整点 cancelled=true 且无 FAIL 输出，两次负载取样均为高负载窗口 → 「go-relay 预算（600s）vs 宿主负载」匹配问题成立。按 10.5 约定交维护方裁定；`tests/change-rules.json` 预算口径不在研发调整权限内，研发侧不再第三次复跑固定门户。

待维护方裁定的选项（仅列事实与候选，不替维护方决定）：① 提高 go-relay 组预算——基线 504–521s（84–87% 利用率），高负载窗口 +15–20% 膨胀即触顶；② 固定回归错峰或低负载窗口执行；③ 维持口径，接受「full-quick + go-tests-browser 绿 + §10.3 本地全量复现 355.7s 正常收官」的组合证据并显式记录风险。裁定后如需重跑，仍为同一候选零变更重跑；本节不变项：真实供应商视频（AC-12）仍无授权凭据，维持 Blocked。

## 11. 固定入口重复取消修复（执行 19，2026-12-02；维护方授权的选测器维护改动）

维护方裁定（执行 18 后用户指令）：问题已复现两轮，不再原样重跑；授权在正式项目验证入口（`tests/verify` + `tests/change-rules.json` + `tests/README.md`）内修复，保留原选测范围、全部 Go race 与浏览器断言、原两轮失败证据；不用本地监听受限诊断冒充宿主通过；经原固定回归、架构审查与独立 QA 后再发布。本节改动全部位于项目维护源，无协调者临时命令、无平台回执改写。

### 11.1 判定：整包正常运行到固定上限（非单例挂住）

按维护方要求先做区分，证据全部来自既有宿主回执与既有本地 `-v` 实录（§10）：

1. 同一命令 `go test -race -count=1 ./internal/relay -parallel=4` 在宿主常态负载下三次正常收官（504.4s / 513.1s / 521.2s，其中已含 video 用例集与真实监听路径）；两次取消均在 600s 预算整点、无任何断言失败。
2. 机制说明：非 `-v` 模式下 `go test` 在整包结束前不产生任何用例行——两次取消回执「阶段无输出」是输出机制使然，不构成挂住证据，也不排除挂住；因此按维护方要求为该路径补上可保留的用例级进度（§11.2）。
3. 本地 `-v` 全量实录（§10.3）：355.7s 稳态推进、最大单用例 5.35s、0 panic/0 超时/0 goroutine dump，无单点停顿。
4. 候选增量：相对绿基线树仅 `video_store.go` 抽取与少量新用例（毫秒级，§9.4）。

判定：**整包正常运行超过固定上限**。处置按裁定执行——去除该路径的固定总时长切断；若后续宿主 `PROGRESS`/`-v` 显示真实挂住（`quiet_ms` 持续增长且无新用例行），以最后开始的用例为线索修对应原因。

### 11.2 改动内容（全部为项目维护源）

| 文件 | 改动 |
| --- | --- |
| `tests/change-rules.json` | `go-relay` 组：命令加 `-v`（用例级进度），`"uncapped": true` 且 `budget_ms: 0`（去除 600s 固定切断）。其余组与全部规则、选测范围不动 |
| `tests/verify/change.go` | 组 schema 新增 `uncapped`；校验要求 uncapped⇒`budget_ms` 为 0、非 uncapped⇒正预算；选测管道透传 `uncapped`；执行循环对 uncapped 组使用运行级 context（只受显式取消 SIGINT/SIGTERM 约束，不受每组预算与门级 25 分钟超时切断），`GATE_START` 记录 `uncapped=<n>` |
| `tests/verify/main.go` | `captureCommandBudget`：`budget<=0` = uncapped（不再 `WithTimeout`，修复 0 预算即时取消路径），回执新增 `uncapped` 字段、`COMMAND_START` 追加 `uncapped=true` 标记；新增 `PROGRESS stage=… elapsed_ms=… quiet_ms=…` 心跳（默认 30s，`progressInterval` 可测），静默时长由子命令输出活动实时度量 |
| `tests/verify/change_test.go` | 更新组审计断言为 uncapped 感知契约；新增三个持久回归：项目规则钉住 go-relay uncapped+`-v` 命令（`TestProjectRulesKeepRelayUncappedWithProgress`）、选测透传（`TestUncappedRelaySelectionCarriesThrough`）、校验边界（`TestChangeRulesUncappedValidation`）；E2E 自测 `relay_go_local` 的 requiredCmds 同步 `-v` 阶段串 |
| `tests/verify/main_test.go` | 新增三个持久回归：uncapped 跑过 0 预算且回执/标记正确（`TestCaptureUncappedRunsPastZeroBudgetAndRecordsReceipt`）、显式取消仍及时终止并保留部分日志与进程组清理（`TestCaptureUncappedHonorsExplicitCancellationWithPartialLog`）、PROGRESS 心跳单调且不丢子命令输出（`TestProgressMarkersAnchorQuietCommandWithoutLosingOutput`） |
| `tests/README.md` | 记录 uncapped 语义、两层可定位证据（`-v` + `PROGRESS`）、其余组保持预算、门级保护与 uncapped 组的交互边界，以及该语义源自的两轮回执号 |

### 11.3 保留项（按裁定逐项核对）

- 原选测范围不变：本批仍触发 `full-quick`、`go-relay`、`go-tests-browser`；因改 `tests/verify/**` 按既有 `verify-harness` 规则新增应覆盖的 `go-tests-verify` 组，属规则内选跑而非扩权。
- 全部 Go race 与浏览器断言不变：产品/浏览器测试零改动；`go-relay` 仅增 `-v` 输出模式，用例、并行度与 `-race` 不变；固定预算组（含 full-quick、go-tests-browser）预算与断言不变。
- 原两轮失败证据保留：§10 与 `go-relay-receipt-timings-20261202.log`、`go-relay-local-timing-20261202T0559Z.log` 原样未动，本节为追加记录。
- 显式取消链路不变：`signal.NotifyContext`→进程组 SIGTERM→`WaitDelay`→SIGKILL 与 `ownedGroupAbsent` 检查全部保留并有新回归钉住（uncapped 显式取消路径）。
- 未以本地监听受限诊断冒充宿主通过：本地验证仅覆盖选测器自身（无监听依赖）；宿主结论待固定回归回执。

### 11.4 已执行本地验证（沙箱，`GOCACHE=$TMPDIR`）

- `gofmt -l tests/verify`：无输出。
- `go vet ./tests/verify`：通过。
- `go test -race -count=1 ./tests/verify`（= 既有 `go-tests-verify` 组命令）：**ok 31.427s**——含 14 个固定运行器场景（capped 语义不变）与全部新增回归。
- 聚焦实录：`development/evidence/verify-harness-uncapped-checks.log`（82 项 RUN/PASS、0 FAIL、exit 0，25.3s）。
- E2E 自测 `make verify-change-selftest`（`VERIFY_CHANGE_E2E=1`，含 uncapped go-relay 真实 `verify-change` 双夹具）需宿主监听，留固定回归/维护入口执行。

### 11.5 待宿主验证（固定回归与下游）

1. `make verify-change`（原入口、原门禁、原选测口径 + 本修复）：预期 go-relay 组以 uncapped+`-v` 跑完并绿（常态 504–521s；高负载窗口不再被 600s 切断）；verify.log 应出现 `COMMAND_START … budget_ms=0 uncapped=true`、`=== RUN/--- PASS` 用例流与 `PROGRESS` 心跳。
2. 若 go-relay 出现真实挂住（`quiet_ms` 持续增长、无新用例行）：按 §11.1 以最后用例为线索修因——此为维护方指定的分支路径。
3. ~~若 uncapped 组运行超过门级 25 分钟保护：其后固定预算组按取消记录、回执可辨，需人工显式介入裁定。~~ 已被 §11.6 取代：change 模式整门固定墙钟已去除，长 uncapped 组不再使后续组拿到已取消上下文（同流程短等价回归钉住）。
4. 架构审查与独立 QA 照常；本节改动不含任何用户可见界面变化，截图沿用执行 5/14 成对产物（交接 visual_evidence=not_applicable）。

### 11.6 维护方复核补充：去除剩余两个隐藏截止（用户核对反馈，同日续）

维护方核对指出两条仍会取消有效检查的路径，均已在正式项目验证入口内去除（无隐藏截止替换）：

1. **Go 测试二进制默认 10 分钟包级超时**（另一隐藏固定截止）：`go help testflag` 确认 `-timeout` 默认 10m；go-relay 基线 504–521s 距其仅 ~15%，高负载窗口会再次切断并以 panic 告终。处理：go-relay 命令显式 **`-timeout=0`**；实证同一 3s 用例 `-timeout=1ms` panic「test timed out after 1ms」、`-timeout=0` 正常通过（证据 ①②）。钉住测试与 E2E 阶段串同步该命令串。真实挂住时由 uncapped 显式取消终止，`-v`/`PROGRESS` 定位。
2. **整门 gateCtx 25 分钟墙钟**：若 uncapped 组耗尽它，之后的固定预算组会拿到已取消上下文、被误杀。处理：change 模式**去除整门固定墙钟**——`runChangeVerification` 不再有 timeout 参数（编译层防回潜），`gateCtx` 删除，全部组命令（含 `verification-deps`）都在运行级 context 上按**各自可见预算**计时；回执 `gate_timeout_ms=0`、`GATE_START timeout_ms=0` 显式记录。固定预算组的预算是既有可见口径而非新截止；uncapped 组仅受显式取消。`make verify` / `make verify-quick` / 浏览器重检入口的 25 分钟门级超时（2026-10-25 授权路径）不动。

**短等价回归**（用户要求，同流程 `TestChangeUncappedLongGroupThenCappedGroups`：最小真实 git 仓库 + 假 go/node/npm 前置，每组命令真实执行）：

- `long_uncapped_group_completes_and_capped_groups_execute`：uncapped 组 `sleep 1` 完整跑完（execute_ms≥900、exit 0、`budget_ms=0 uncapped=true` 标记正确），其后既有 capped 组**真实执行**（exit 0、execute_ms>0、预算>0、未取消）；`GATE_START timeout_ms=0` 与两条组输出 marker 均在 verify.log；选测回执透传 uncapped。
- `explicit_stop_cancels_and_preserves_receipt`：uncapped 组 `sleep 30` 被 8s 显式停止终止（cancelled=true、exit=-1、所属进程组清理、部分日志保留 stop marker），回执完整保存（GateCancelled=true、gate exit=1），后续 capped 组按取消记录可辨。

已执行本地验证：gofmt 清、`go vet` 过、`go test -race -count=1 ./tests/verify` **ok 42.0s**（全部既有场景 + 新增回归）；聚焦实录 `development/evidence/verify-harness-gate-clock-checks.log`（timeout 实证 + 聚焦回归 0 失败）。`tests/README.md` 已同步两组语义（`-timeout=0` 与 change 模式无整门墙钟、各组按自身预算计时）。
