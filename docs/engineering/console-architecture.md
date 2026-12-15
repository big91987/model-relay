# 控制台架构（React + Go 嵌入）

本文说明本仓生产控制台的构建方式、运行时边界与前端模块职责。它是 `architecture.json` 的 `console-shell` / `console-shared` / `console-request-read` / `console-features` / `console-build` 模块声明的配套说明，也是 `internal/relay/web.go` 资产服务与 `web/` 源码的事实来源。

## 1. 唯一产品入口

- Go 二进制通过 `//go:embed all:web/dist` 嵌入 React 构建产物（`internal/relay/web.go`），运行时不需要 Node。
- `/`、`/admin`、`/admin/`、`/admin/accept` 返回同一 React 外壳 `index.html`；`/admin/assets/<hash>` 返回清单中的静态资产；其余 `/admin/*` 一律 404。没有 SPA 服务端回退，hash 路由不需要 rewrite。
- schema 1/2 安装不提供任何控制台 HTML（404）。生产 `serve` 本就要求 schema 3，兼容安装只保留 API 与旧凭据能力。
- 旧原生控制台 `internal/relay/web/{index.html,app.js,style.css,workspace.html,workspace.js}` 已删除，不存在第二演示入口。

## 2. 构建与源码摘要

```text
make console-deps     npm ci --ignore-scripts（保留 optional 平台二进制）
make console-build    console-deps → node web/scripts/console-build.mjs
                      → 计算 web 源码摘要并与 .cache/console-build.json 比较
                      → 变化时执行 vite build → theme-init-build.mjs 生成首帧 bundle
                      → asset-manifest.mjs 写 asset-manifest.json
make console-test     tests/errorcodes → tsc --noEmit → vitest run
```

- `web/vite.config.ts`：`root=web`、`base=/admin/`、`outDir=../internal/relay/web/dist`、`emptyOutDir=true`、`assetsInlineLimit=0`、`sourcemap=false`。
- 摘要覆盖 `web/src/**`（排除 `*.test.*`）、`web/index.html`、`web/tsconfig.json`、`web/vite.config.ts`、`web/scripts/*`（含 `theme-init-build.mjs`）、根 `package.json` 与 `package-lock.json`，实现于 `web/scripts/source-digest.mjs`。首帧 `dist/assets/theme-init.js` 由 `web/src/app/theme-preflight.ts` 打包生成（源已包含在 `web/src/**`），进入构建陈旧检测与 `asset-manifest.files`，但清单入口选择显式排除它。
- `internal/relay/console_assets_test.go` 用同一算法重算摘要；源码改动但未重建时 `go test` 失败（`embedded console assets are stale`）。`dist` 缺失时 Go 编译失败，不提交占位产物、不回退旧页面。
- `dist`、`web/dist`、`.console-deps.stamp` 在 `.gitignore` 中；产品运行不需要 Node，构建宿主需要 Node 22.12+、npm 与 Playwright Chromium（仅测试）。

## 3. 模块职责

| 模块 | 路径 | 允许依赖 | 职责 |
|---|---|---|---|
| `console-shell` | `web/src/app/**`、`web/src/main.tsx` | `console-shared`、`console-features` | 会话、租户、hash 路由、页面组装、全局失效与对话框栈、唯一主题状态（`app/theme.tsx`）与首帧启动源（`app/theme-preflight.ts`） |
| `console-shared` | `web/src/shared/**` | 无 | 业务中立传输（`api.ts`）、路由、格式化、错误分类、通用 UI |
| `console-request-read` | `web/src/requests/**` | `console-shared` | 请求详情与导出；唯一公开入口 `index.ts` |
| `console-features` | `web/src/features/**` | `console-shared`、`console-request-read` | 十二页业务 UI、页面内状态、业务 API 调用与清理 |
| `console-build` | `web/vite.config.ts`、`web/scripts/**` | 无 | 构建、资产清单、源码摘要 |

任何页面不得直接 `fetch`，统一走 `ApiClient`；`shared` 不得引用 `app`/`features`；`app` 只做组装。调用测试页的两个网关来源也遵守这条规则：流式读取、逐帧渲染与本地中止经 `ApiClient.stream` 打开响应（`shared/api.ts` 的共享传输方法），不直接调用 `fetch`，也不走 `request()` 的 JSON 包装。

控制台媒体元素（语音试听 `<audio>` 与视频成品 `<video>`）只使用 `ApiClient.url` 生成的同源授权路径，例如 `/admin/api/video-tasks/{id}/artifact?tenant=…`；媒体请求天然携带会话 Cookie，服务端仍按会话与租户范围校验。控制台 CSP 不放宽 `media-src`、不接受 `blob:`、`data:` 或外部媒体来源，`default-src 'self'` 即可覆盖这些同源播放地址。需要用户点击才开始播放的媒体不得自动播放，卸载媒体组件时移除 `src` 中止请求。

## 4. 路由、会话与失效链

- 路由为 `#/<page>?tenant=<id>`，十二个稳定页面 id：`overview`、`models`、`services`、`playground`、`videos`、`speech`、`keys`、`tenants`、`limits`、`usage`、`billing`、`records`。
- `hashchange` 是唯一路由事件源；未知 hash 用 `history.replaceState` 回 `#/overview`；刷新与前进/后退原生可用。
- 调用测试页 `#/playground` 在整页加载后回退 `overview`，因为应用 Key 只存在于当前会话输入；会话内切页仍可进入。
- 邀请令牌只在启动时从 `/admin/accept#<token>` 读取一次，随后 `replaceState('/admin')` 去掉，不进入查询、日志或存储。
- 租户切换的统一失效：epoch 递增 → 中止在途请求与导出 → 关闭对话框 → 清空敏感输入、筛选与分页 → 重新读取租户与页面。迟到响应由 epoch + 当前用户 + `AbortController` 丢弃。

## 5. 账单双路径

- 列表与结账：`GET/POST /admin/api/tenants/{tenant}/bills`（当前租户）。
- 详情、更正、导出：`GET /admin/api/bills/{bill_id}`、`POST /admin/api/bills/{bill_id}/corrections`、`GET /admin/api/bills/{bill_id}/export`；服务端从账单行解析租户并复核角色。
- 前端只用 `web/src/features/billing.tsx` 的 `billPath(billID, suffix)` 生成账单 ID 路径，禁止用 `tenantPath` 拼 ID；切换租户关闭详情并中止导出。

## 6. 对话框、秘密与读回

- 原生 `<dialog>`：焦点进入首个字段，忙时拒绝 Escape，关闭后回到触发点；`web/src/shared/modal-scroll.ts` 维护滚动锁栈与精确滚动位置恢复。
- 写操作同步防双提交，每次提交生成 `Idempotency-Key`；成功后关闭并读回当前范围，读回失败提示“不要重复写入”；结果未知时保留操作标识并走 `operations/{id}` 安全读回，不自动重试写。
- 一次性 API Key / 邀请链接只在秘密对话框显示，关闭、切租户、退出、刷新或 `pagehide` 后不可恢复；密码与秘密不写入 URL、`localStorage`、`sessionStorage`、日志或通知。

## 7. 服务端边界

管理 API 与 schema 3 不变，React 复用既有接口；身份、租户与角色仍由服务端校验，客户端只呈现。React 侧新增能力受现有 API 约束，不在客户端伪造授权或数据。

视频任务（issue #153）新增管理面：`/admin/api/video-tasks`（提交/列表/详情/产物）与 `/admin/api/video-images`（首帧上传）独立于 `consoleAPI` 的事务+全局锁包装——秒级厂商调用与 MB 级传输不占 `server.mu`；前端经 `ApiClient` 的新 `upload`（FormData）与既有 `download`（blob）原语访问，产物预览/下载只引用本产品相对路径，厂商带签名链接不出现在浏览器。

视频厂商（issue #159）把协议归属放在服务（`upstream.provider`，minimax|seedance），任务在提交时绑定 `provider` 与 `usage_tokens`；目录只向页面投影「可用候选同厂商、Seedance 远端模型恰为固定值」的视频模型，混配或错模型投影为空且不可选。`video_provider.go` 保留 `videoProvider`/`videoArtifactFetcher` seam，在同一构造点按厂商返回 MiniMax v2 或 Ark Seedance 适配器；查询与产物取回只用任务保存的厂商，不用上游当前值。视频页在同一表单内选择厂商并按厂商渲染分辨率、比例、提示词上限与图片约束；上传接口接受可选 `provider` 参数并在提交时按最终模型厂商复核。

视频能力的模块归属（架构返工后的落点）：`video_store.go` 是 `video_tasks`/`video_images` 全部存储语句的唯一归属，并持有解析视频路由所需的可用候选读取（API 只做传输与事务编排、worker 只做调度与厂商 seam、policy 只做冻结规则，契约测试 `TestVideoStorageOwnershipContract` 钉死）；`upstream_store.go` 是 `upstream` 行的唯一存储归属（含 schema 9 前后的写入分支），配置 handler 不再内联备用 SQL。`video_configuration.go` 是视频模型写入的应用用例归属：`videoModelWriteGate` 一次完成「经存储 owner 读取各候选上游声明厂商 + 调用 `videoConfiguredRouteCode` 判定写入形状」，模型编辑与从服务导入都只调用这一操作，configuration handler 只做传输映射；契约测试 `TestVideoRouteGateOwnership` 钉死 handler 不得自行编排 provider 读取与规则。`video_policy.go` 只含纯规则：每 kind 能力元数据表（catalog 投影引用）、厂商/固定模型规则的唯一所有者 `videoCandidateCode`、同厂商判定的共享规则 `videoAgreeOnProvider`、提交期路由解析 `videoRouteFor`（对存储层加载的可用候选）与写入期路由形状 `videoConfiguredRouteCode`（对本次提交的配置，不读取启用/凭据等可用性事实）各自独立的入口、创建上下文解耦规则 `videoCreateContext`（客户端断连不决定创建结果，任务落真实厂商结论，刷新可查回）与轮询停机中断语义 `videoShutdownInterrupt`（停机不是厂商裁决，标注原因并保持状态）；该文件不含存储调用。存储里程碑在 `video_schema.go` 分开声明：`videoKindSchemaLevel=6` 表示视频表与模型 kind 域的引入，`videoProviderSchemaLevel=9` 表示厂商归属与 Seedance 用量（schema 8 的语音与字符账本已先行发布）；视频运行面（提交、worker、目录投影、视频模型写入）因需解析厂商路由而以 9 为门槛，`currentSchema`（store.go）独立表示本二进制写出的最新级别。轮询 worker 生命周期由 `videoPollWorker` 组件完整持有——stop 自取消派生 loop context 后等待在途轮询，`serve` 在启动点以 `defer` 注册 stop，任何返回路径（含 Serve 错误）先于 defer 的 store 关闭解开 worker（`cmd` 源码契约 + `TestVideoWorkerLifecycle` 运行时契约双重钉死）。

语音合成（issue #174）新增管理面：`/admin/api/speech/voices`（系统音色）、`/admin/api/speech/syntheses`（同步合成）、`/admin/api/speech/syntheses/{id}/audio`（同源试听/下载）与平台补录 `.../reconciliation`，同样独立于 `consoleAPI` 的事务+全局锁包装，秒级厂商调用不占 `server.mu`。模块归属：`speech_lifecycle.go` 是应用用例 owner，只负责授权顺序、本地校验调度、单次厂商调用（严格在事务外）与把结果映射为公开结果，不打开事务、不编排计费写入；`speech_store.go` 是操作级原子存储 owner，持有全部运行期 SQL 以及 `admitSpeechSynthesis`（请求行、共享受理、费率快照、Key 级幂等声明与并发竞争回读同一原子操作）、`settleSpeechSynthesis`（成功/失败结算与响应投影同一事务）、`reconcileSpeechSynthesis`、`loadSpeechAudio` 与 `speechReplay`；`speech_api.go` 只做传输（路由、解码、错误码→状态、响应字节），不持有 SQL 或事务编排。`speech_policy.go` 持有 speech schema 门槛谓词 `speechSchemaReady`、字符计数唯一规则 `speechCharacterCount`、文本/参数/音色校验、确定性候选、授权链 `speechAuthorizedModel` 与其集合形式 `speechCallableModels`（语音授权投影与授权判定同处一所）、语音价格行形态（字符费率非空且 Token 费率为零、各候选租户字符费率一致、费率范围与读取侧同一判定）、MiniMax 业务码映射、幂等指纹与补录输入形态；`kindCapabilities` 是每 kind 能力元数据的唯一表，`kindRateUnit` 从该表派生而不再重复分支。`speech_provider.go` 是 MiniMax v2 `get_voice`/`t2a_v2` 适配器与唯一构造点；`speech_schema.go` 持有 schema 8 的单一步骤 `applySpeechSchema`（经共享 `rebuildModelsKind` 扩 kind 域、安装 DDL、执行结构/域探针），新装与升级路径都只调用这一入口；`speech_accounting.go` 只做字符计费金额与响应投影，不持有 SQL、不实现受理或预留金额推导、不写 `request_attempts`、不调用 token 结算。受理、预留金额与幂等由 `accounting.go` 统一持有：`admitReservation`（tenant/key 激活、calls/RPM/TPM/并发/硬预算与 `admissions` 行）、`reservationFee`（token 与字符共用的预留金额规则）与字符适配 `admitCharacterReservation`，以及 `generationOperation`/`claimGenerationOperation`（`generation_operations`）同时服务 token 网关与语音；请求级可见性由 `ledger_export.go` 的 `requestLedgerTenant`/`requestLedgerVisible`（复用账本 join 与 `reportVisibility` 谓词）持有；已出账期检查由 `billing.go` 的 `billPeriodClosed` 持有，token/legacy/speech 补录共用。`speech_runtime.go` 的 `speechRuntime` 是 Server 上唯一的语音可变运行时组件，同时持有 5 分钟音色缓存（键为 upstream + execution_revision，鉴权失败即失效）与保留清理 worker 生命周期，与主干的 `videoPollWorker` 同构，不再向 Server 添加散落字段。音频只以 SQLite BLOB 保存，列表/详情/导出投影从不选择 `audio` 列。调用日志列表/详情/导出新增 `usage_unit`、`usage_characters`、`confirmed_characters`、`voice_id`、`voice_name`、`audio_state`、`retained_until` 与 `operation_type`；`usage_unit=characters` 时 token 列投影为 NULL（页面显示“不适用”），字符数只进入字符列。`operation_type` 由 `speech_store.go` 的 `enrichSpeechRows` 这一唯一组合点从持久事实派生：先按 `requests.usage_unit` 取单位，非 `characters` 行得到非语音稳定值 `token_request`（界面“Token 请求”，不携带语音专属字段、不以 0 冒充确认字符），随后只有命中 `speech_syntheses`/`speech_async_tasks`/`speech_clone_jobs`/`speech_designs` 的行才被覆写为对应 `speech_*` 类型；`usage_unit=characters` 却无任何语音能力表的异常行不写类型（界面“未知”、CSV 留空），不回落 Token 也不猜语音类型。分类不读取当前 `models` 配置，因此历史聊天行无需回填即可显示为非语音；精确区分 chat/embeddings 需在受理时持久化能力，属独立变更。`web/src/features/speech.tsx` 只提交 Key ID、不接触密钥：试听与下载经共享 `ApiClient.url` 生成同源管理路径，选中 Key 标识经 `ApiClient.request` 的类型化 `keyID` 选项变成声明头，头名由共享传输持有；字符计数使用共享 `characterCount`（Unicode 码点，仅作展示，服务端 `speechCharacterCount` 为权威并复校验）。流式朗读（issue #178）在同一语音页面补齐「受理 → 同源渐进音频 → 停止/终态回读」：`POST /admin/api/speech/syntheses` 的 `stream=true` 沿用同一授权、校验、字符定价、共享受理与 Key 级幂等声明，但只完成受理并返回 `stream_url`/`expires_at`，文本仅按请求标识驻留 `speech_runtime.go` 的 `speechStreamRuntime` 内存表（15 秒 TTL、单次消费、绑定创建者、上限 256），不落库不写日志；`GET .../syntheses/{id}/stream` 只做一次上游 SSE 调用，首段音频就绪后才写 `audio/mpeg` 头并逐段 `Flush`，终止缺失/非法 SSE/非法 hex/非 MP3 首段等失败按 `provider_stream_incomplete`/`provider_stream_invalid`/`provider_audio_invalid` 分类且不落 BLOB；只有 `data.status=2` 且业务成功的完整音频写入 BLOB 与 24 小时保留，终止事件的聚合音频在已发送分段后一律忽略。`POST .../syntheses/{id}/stop` 是幂等停止意图：取消已注册的上游上下文、关闭上游响应体，页面同时 `pause` 并移除 `<audio>` 的 `src` 立即断流；成功、停止、失败三条结算路径都以 `WHERE state='started'` 守卫（`errSettlementLost` 丢弃败者结果），保证唯一终态与至多一个计费条目。已取流会话在流协程观察到上游回执后保留为已结束墓碑，直到其终态结算提交才移除（`speech_runtime.go` 的 `endWithReceipt`/`complete`）；因此与成功/失败结算并发的停止仍能读到 `billed` 与流协程已记录的终止回执：有有效 `usage_characters` 时按 D-7 以既有字符费率写入一条 `charge_entries`（终态 `stopped`、无音频、不重派发、不双扣），无有效用量时保持 `pending=1` 可补录；两类都不会把已派发请求落成 `pending=0/confirmed`。结算事务本身失败时墓碑不会删除，而是标记为未结算（`retain`），由 5 秒清理 worker 以停止语义重试（`settleRetainedSpeechStream`，billed 决定 pending），成功后移除；超过 1 小时保留上限（`speechStreamSettlementRetention`）即丢弃，避免永久失败的存储在内存中无界增长。取流在登记会话时通过 `beginIfStarted` 在同一运行时锁内复核请求仍为 `started`，并尊重停止端点已记录的停止意图；停止若在最后一次状态读取之后、会话登记之前完成，恢复的取流直接返回 `409 stream_stopped`，不会发起上游合成或产生费用，已派发后的停止仍走尽力取消并保持未知费用 pending。`speech_provider.go` 仍是唯一 wire 所有者（`stream=true`、`output_format=hex`、`stream_options.exclude_aggregated_audio=true`、`Billed` 标志）。流式归属延续同一拆分：`speech_store.go` 以唯一的租户隔离读取原语 `speechVisibleTenant` 服务音频、终态回读、取流与停止，并持有操作级原子结算 `settleSpeechStop`/`abandonSpeechStream` 与终态回读 `loadSpeechSynthesis`（`fee_status` 复用 `ledger_export.go` 的 `feeStatus`）；终态选择、取流前的可见性/租户/状态复核 `prepareSpeechStream` 与完整停止结算计划（是否写计费条目、字符数、金额与原因）由 `speech_lifecycle.go` 的 `speechStopSettlementFor` 决定：字符金额经 `speech_accounting.go` 的 `speechStopChargeFor` 从一次性回执与受理快照费率推导，「无回执停付保持 pending」由 `speech_policy.go` 的 `speechStopFeePending` 决定；`speech_store.go` 的 `settleSpeechStop` 只按计划写入（守卫更新终态、写 `charge_entries` 或 pending 标记并释放受理），不读费率、不推导金额；内存输入的 15 秒 TTL 以单调时钟的实际经过时间计（不是持久计费窗口；不受系统墙钟回拨/前跳影响，`speech_runtime.go` 的 `expiredAt` 是唯一判定），清理 worker 因此既不推进权威存储时钟、也不读取可调墙钟（`Config.SpeechStreamTTL` 仅供测试缩短等待）；已派发后停止/中断且无回执保持 `admissions.pending=1`，补录门槛扩到 `success|stopped|upstream_failed`，停止前未取流由 `speechStreamCleanupWorker`（5 秒默认，可注入）结算为 `canceled/stream_not_opened` 并释放受理。`web/src/features/speech.tsx` 以 `idle/preparing/connecting/generating/blocked/stopping/completed/stopped/failed` 状态机驱动原生 `<audio>` 渐进播放：自动播放被拒时保留同一 `src` 与缓冲并显示显式「开始播放」，停止/切换作用域/卸载先断流再由服务端取消兜底，生成中与停止无回执的用量/费用显示「未知」而不显示 0。

后台长文本配音（issue #180，schema 10）在 `#/speech` 页以显式 radio 与即时朗读并列，默认即时且不按长度自动切换。新增管理面：`POST/GET /admin/api/speech/async-syntheses`（受理/列表）、`GET .../async-syntheses/{id}`（详情）、`GET .../{id}/audio`（产品自存 MP3 的试听/下载）与平台级 `GET/PUT /admin/api/models/{alias}/speech-async`（能力开关与计数字符上限）。模块归属：`speech_async_policy.go` 只含冻结规则（汉字计 2、其他计 1 的 `speechAsyncCharacterCount`、输入方式、上限、上游状态词表、9 小时取回窗口、轮询/退避常量、配置形状）；`speech_async_schema.go` 持有 schema 10 单一步骤；`speech_async_store.go` 持有两张表的全部运行期 SQL 与操作级原子序列（受理、提交确认/明确拒绝/未知三分类结算、查询推进、成功/失败/不可取回终局、重启恢复、保留清理、列表/详情/音频读取与账本 enrichment）；`speech_async_lifecycle.go` 只排序一次受理、一次脱离请求上下文的上游提交与分类；`speech_async_provider.go` 只做 `t2a_async_v2`/`t2a_async_query_v2`/`files/retrieve_content` 的 wire（下载链接只在内存使用，其准入由 `security.go` 的 `Policy.SupplierLink` 判定：默认仅 HTTPS，明文 HTTP 仅限本任务绑定的同一个 HTTP 上游且该主机已被策略允许，不扩到其他私有目标；产品只保存自身字节）；`speech_async_api.go` 只做传输；`speech_async_worker.go` 只做有界调度（默认 10 秒、批量 20、批次内最多 3 个网络并行、查询/取内容/下载独立超时、失败退避上限 5 分钟），网络阶段不持有数据库事务。没有确认到 `task_id` 的提交一律持久化为 `submit_unknown` 且永不自动重发；重启时 `submitting` 恢复为 `submit_unknown`，`queued/running/fetching` 按原任务继续查询。结果字节由产品取回并通过 MP3 结构校验后才 `succeeded`；保留期从产品取回时刻起算 24 小时，音频过期只清 BLOB、不改请求/费用/受理。计费沿用字符口径：受理时按输入计数字符预留，成功或不可取回有回执时写唯一 `charge_entries`（`speech_async`），无回执保持 `pending=1`，未知提交/不可取回可经既有补录端点以 `speech_async_reconciliation` 落定。`web/src/features/speech-async.tsx` 提供任务列表（仅非终态每 10 秒轮询）、详情抽屉、试听/下载与「在调用日志核对」；切换租户/Key/模型清空页面状态但不取消已持久任务。

调用明细账本与模型用量的归属：`internal/relay/ledger_export.go` 是调用明细导出与同范围合计的唯一归属模块，持有显式 `requestLedgerExportScope`（嵌入 `reportVisibility` 并复用同一可见范围谓词）、费用定稿规则 `feeStatus`、唯一的结算投影 `requestLedgerSettlementProjection`（导出、合计与用量行流共同选取，避免二次 SQL 副本）、导出读模型、同范围合计读模型 `requestLedgerTotals`，以及逐请求流式扫描 seam `scanRequestLedger`（逐行处理，不把范围全量载入内存）；它只读账本表，不 join `models`，因此模型改名、换别名或删除都不能影响范围与金额。`internal/relay/usage_report.go` 是模型用量报表的唯一归属模块，只消费 `scanRequestLedger` 的行流，负责按稳定标识归组、排序、组与合计逐项对账以及未知/缺失组落定。`internal/relay/model_identity.go` 是稳定模型身份的唯一归属模块，持有别名解析规则 `modelIdentityForAlias`（Go 函数，受理快照与迁移回溯共用同一次类型化解析，不再拼接 SQL 片段）、受理时快照决策 `startRequest`、一次性历史回溯 `backfillModelIdentity` 与报表状态分类 `modelIdentityStates`/`modelIdentityViewFor`；`store.go` 只保留纯参数化请求 INSERT `insertRequestStart`，接收已解析的 `model_id`/显示名，语句本身不读取 `models`，因此持久化写入不依赖配置表结构。`console_reports.go` 只把查询参数映射为 scope、检查 10,000 行上限、设置 `X-Export-Rows` 并序列化返回行与合计，`accounting.go` 只保留结算与受理规则。契约测试 `TestConsoleSummariesExportOwnershipContract` 禁止其他文件复制这些规则、投影或分类，钉死账本与用量读取不 join 当前模型配置、请求身份写入只经身份 seam、迁移回溯复用同一别名规则。本能力仍在既有 `relay` 模块内，未新增包或跨模块依赖，`architecture.json` 不变。

### 7.1 调用明细导出响应契约

`GET /admin/api/workspace/requests/export` 是调用日志页「导出筛选」的唯一入口，响应契约由本节声明，前后端不得各自解释：

- 成功且匹配至少一行：`200`，`Content-Type: text/csv; charset=utf-8`，`Content-Disposition` 指向 `relay-export.csv`；响应头 `X-Export-Rows` 为 CSV 数据行数（不含表头），与本次导出行集同一事务快照，CSV 列见导出实现；语音行额外提供 `usage_unit`、`usage_characters`、`confirmed_characters`、`voice_id`、`voice_name`、`audio_state`、`retained_until`，token 列对语音行为空。所有数据行都有稳定机器值 `operation_type`（`token_request` 或四个 `speech_*` 类型；异常字符行留空），与列表项/详情 JSON 逐字一致，中文标签只在界面显示。新增列插在 `retained_until` 与 `fee_status` 之间，既有列名、语义与顺序不变，`fee_status` 仍是最后一列；按列名解析的消费者不受影响。
- 成功但当前筛选匹配 0 行：仍返回 `200` 与仅表头 CSV，`X-Export-Rows: 0`；前端据此提示「当前筛选条件下无匹配记录，未导出数据」且不保存文件。
- 超过 10,000 行：`413` JSON `export_requires_narrower_filter`，不产生 CSV 或部分文件；非法时间 `400`；范围不可用 `400/404`；存储失败 `503`。错误响应均为 JSON，不带 `X-Export-Rows`。
- 账单导出 `GET /admin/api/bills/{bill_id}/export` 不设置 `X-Export-Rows`，保持其既有列与转义契约，不因本契约改变。
- 传输归属：`X-Export-Rows` 由 relay 适配器在调用账本导出能力后设置；`web/src/shared/api.ts` 的 `downloadReport` 是前端唯一解析该头的实现，返回声明的 `ReportDownload` 变体（`file` / `empty`），features 只消费变体，不直接读取响应头。

### 7.2 用量分析范围合计响应契约

`GET /admin/api/usage`（`workspace/usage` 归一后同路由）在既有 `items` 分组之外，以同一事务快照、同一筛选谓词返回整个筛选范围的合计。前端页面不得自行累加 `items`、也不得按当前可见分组或页码估算合计：

- `totals.requests` 为范围内请求总数；`fee_micro_usd`、`cost_micro_usd`、`reserved_micro_usd` 汇总与导出同名金额列完全同口径（整数微美元，以十进制字符串返回，保证超过 2^53 仍精确）；`pending` 为待确认尝试数。
- `totals.confirmed_requests`、`pending_requests`、`not_charged_requests` 来自与导出相同的 `feeStatus` 单次分类，三者之和等于 `requests`。`zero_fee_requests` 为 `not_charged` 加上已定稿且 `charge_entries.fee` 合计为 0 的请求，是跨状态子集，待确认请求不计为真实零费用。
- `applied_time.from` / `applied_time.to` 回显去首尾空白后的实际起止，空串表示未设置；时间口径为 UTC、起止均包含（`julianday(r.time) >= / <=`）。非法时间整次读取返回 `400 invalid_time_filter`，存储失败返回 `503 storage_unavailable`，不返回部分响应。
- `totals` 与 `page`、`page_size`、分组及页面内搜索无关；同一时间、租户与筛选下翻页前后合计不变。范围与角色沿用 `resolveReportVisibility`，合计不会宽于明细行或导出。
- `items` 每个元素是一个**稳定模型标识**分组（`model_id`），不是别名分组：`model_id` 为受理时快照；`model_status` 为 `active|disabled|missing|unknown`（`missing` = 快照有标识但当前 `models` 行不存在；`unknown` = 快照无标识）；`display_name` 为当前显示名（`missing` 用最近一条请求时显示名，`unknown` 固定「模型身份未知」）；`names`/`aliases` 为请求时显示名与别名的去重历史；另含组级 `confirmed_input_tokens`、`confirmed_output_tokens`、`confirmed_requests`、`pending_requests`、`not_charged_requests`、`zero_fee_requests`。`alias` 保留为兼容字段（已知组为当前公共别名，缺失/未知组为最近请求时别名）。
- 身份未知组始终存在并固定排最后，`unknown_identity` 复用 `totals` 的字段集合，即使表内 25 项分页不可见也能解释其金额；其计数与金额已计入 `totals`。
- 组与 `totals` 由同一次逐请求扫描（`ledger_export.go` 的 `scanRequestLedger`）、同一 `feeStatus` 分类累计并逐项对账；不一致时返回 `503 storage_unavailable`，不发布部分分组。当前身份状态由 `model_identity.go` 每身份读取一次，账本与用量读取不 join `models`。`model` 筛选仍是请求时公共别名的精确等值。
- 传输归属：分组与合计由 `usage_report.go` 的单一能力调用 `requestLedgerUsage` 在同一事务快照内、从同一批扫描行累计，relay 适配器只序列化；前端 `web/src/features/usage.tsx` 只渲染服务端分组与合计，金额用共享 `money()`（BigInt，6 位小数）展示，不做客户端求和。

按应用 Key 对账（Issue #237）在同一已应用范围上新增 `group_by` 展示维度：

- `GET /admin/api/usage` 接受 `group_by=model|key`，空值与 `model` 等同（并回显 `group_by:"model"`，保持既有按模型字段不变）；其他值在读任何数据前返回 `400 invalid_group_by`。`usage/export` 不读取 `group_by`，导出集合只由当前租户与已应用筛选决定；筛选去空白、草稿/提交分离与导出上限都不变。
- `group_by=key` 时 `items` 按请求账本事实 `requests.key_id` 归组：同名不同 Key ID 分行；同一 Key ID 的轮换前后请求（不同 `key_generations`）归入同一行；停用、撤销、过期或轮换不删除历史。空/缺失 `key_id` 的可见历史归入唯一未知行（`key_id=""`、`name=""`、`key_status:"unknown"`），固定排最后并计入合计，不猜归属。
- 每行字段固定为 `key_id`、`name`、`key_status` 与 `totals` 同字段集合，不含密钥正文、`digest`、`hint` 或代次凭据。`key_status` 由 `key_identity.go` 在扫描结束后按去重非空 Key ID 各读一次当前配置：复用 `console_keys.go` 的 `loadKeyAccess` 与 `keyAvailabilityState` 判定 `active|rotation_grace|disabled|revoked|expired|no_live_generation|tenant_paused`；`app_keys`/`key_controls` 任一记录缺失为 `missing` 且 `name=""`，不借用旁证猜名称。未知行摘要放在 `unknown_key`（同 `totals` 字段集合）。响应顶层为 `group_by`、`items`、`totals`、`unknown_key`、`applied_time`、`currency`、`unknown_is_not_zero`。
- 分组、排序与逐项对账仍只由 `usage_report.go` 持有：同一 `scanRequestLedger` 行流（补 `r.key_id`）每请求只经 `feeStatus` 分类一次，同时计入所在 Key 行与范围合计；未知行固定最后，已知行按名称小写再按 Key ID 排序；各行逐项 `add` 后必须等于 `totals`，否则整次读取失败返回 `503 storage_unavailable`，不发布部分行。账本扫描与分组不 join `app_keys`/`key_generations`，配置改名、停用或删除不能影响归组或金额；可见范围沿用 `resolveReportVisibility` 与导出同一谓词，因此缺失配置与无 Key ID 行只在平台管理员「全部租户」等原本可见范围出现。
- 前端分组选择（`model|key`）与行筛选的一步撤销快照是 `web/src/features/usage.tsx` 自己的页面状态，不进入共享 `ConsoleContext` 或 shell 的 `scope.ts`；类型也只定义在用量功能页内。shell 仅在身份变化（页面、租户、revision：导航、切换租户、刷新、签出）时重新挂载页面并重置两者；已应用筛选与页码变化不再重新挂载页面，由功能页的数据依赖重新读取、共享 `FilterForm` 同步草稿到已应用条件。普通筛选提交与清除筛选保留分组并清撤销，分组切换不提交、不清空草稿。`usePageData` 以分组+已应用查询为依赖键并在依赖变化的首帧即视为加载中、丢弃迟到响应；读取失败或响应字段缺失时结果区只显示错误与重试，不显示旧范围合计或行。行筛选把已应用 Key ID 设为该行值并保留其他已应用条件，撤销恢复点击前条件（含原有 Key 条件）；未知行不提供按 Key 筛选。

### 7.3 调用测试页选择已有 Key 的网关入口

`POST /admin/api/workspace/playground/chat/completions?tenant=<tenant_id>` 是调用测试页「选择已有 Key」的唯一调用入口，响应包与公共网关一致（`X-Request-ID`、SSE 帧、`{"error":{"code",...},"request_id"}`）。

- **认证材料**：现有 `mr_session` HttpOnly Cookie、写请求 `Origin` 与 `X-CSRF-Token`；`X-Console-Key-ID` 只携带 Key ID（非秘密，不是摘要）。该路由不读取 `Authorization`，因此浏览器不接触、不传输原 Key；公共 `/v1/*` 路由忽略 `X-Console-Key-ID`，不存在用该头绕过 Bearer 的路径。
- **前置失败不产生网关记录**：方法不符 `405 method_not_allowed`；无会话 `401 unauthorized`（无 `X-Request-ID`）；缺/非法 CSRF 或来源 `403 invalid_csrf`/`untrusted_origin`；未指定租户 `400 tenant_required`；`X-Console-Key-ID` 缺失或格式非法 `400 invalid_request`。
- **身份归属**：网关身份 seam（`proxy.go` 的 `gatewayIdentity`/`gatewayIdentityFor`）是唯一组装点：它决定 `key_id` 的归属（作用域外的 Key 留空，已知但不可用的 Key 保留归属）并统一接线 Start 前 `Refresh` 与受理事务内 `Confirm`。两个入口只实现 `gatewayResolver`——Bearer 入口用 `bearerIdentity`（凭据摘要），控制台入口用 `playgroundIdentity`（会话 + Key ID）；`console_playground.go` 是入口适配器，不重复组装身份或复核链路。Key 可用性规则（`enabled`/未撤销/未过期/存在未 retired 且未过期的代际）由 `console_keys.go` 的 `keyAccess`/`loadKeyAccess` 单一持有，Bearer `generationIdentity` 与控制台入口共用同一次判定。
- **身份复核**：入口 seam 把 `gatewayIdentity` 装入请求上下文；共享生命周期每次尝试前经 `refreshGatewayIdentity(request)` 复核，调用形状与公共路由原有的 `appID(request)` 一致，路由循环不再接收注入的鉴权回调。服务端按 Key ID 在受理事务内复核租户归属、Key 生命周期与调用者在该租户为管理员或被指派的开发者。Key 不在本租户与不存在同样返回 `401`，拒绝记录不写入该 Key 的 `key_id`，不泄露其他租户信息。管理员会话不扩大所选 Key 的模型、额度、限流或日志归属。
- **生命周期**：撤销、停用、过期、角色/诊断指派变更在下一次调用立即生效；轮换按既有规则保持同一 Key ID 可用；租户暂停沿用 `403 tenant_paused`。
- **复用而非旁路**：请求白名单、能力检查、模型与租户授权、`admit` 受理、Key/租户两级限额、幂等、请求记录、SSE、取消、尝试与结算全部复用公共网关实现；上游只使用既有上游凭据，不转发 Cookie、CSRF 或 `X-Console-Key-ID`。
- **前端**：`web/src/features/playground.tsx` 读取现有只读 `GET /admin/api/tenants/{tenant}/keys`（服务端已按角色裁剪）。Key 列表额外返回服务端派生字段：`usable`（当前是否可用，取 `keyAccess.usable` 与租户 active 的同一判定）`chat_models`（该 Key 可调用的 chat 模型）与 `speech_models`（kind=speech，同一授权 join）。三者都按 `models.enabled` 与租户∧Key 授权判定。页面只按这些字段渲染 Key 选项与模型下拉，不在浏览器重算 Key 生命周期或模型授权；`chat_models`/`usable` 都是管理安全字段，不含摘要或原 Key。两个来源的网关调用都经共享 `ApiClient.stream` 打开响应（不直接 `fetch`，见 §3）。页面不请求或展示摘要/原 Key；来源与所选 Key 只存组件内存，不写 URL、`localStorage`、`sessionStorage` 或 Cookie。手工输入 Key 的默认路径、一次性展示与「显式用于调用测试」交接保持不变。

## 8. 主题契约

主题是客户端显示偏好，不进入服务端 API、schema、权限或日志。规则（模式解析、存储键、系统偏好解析、根属性应用）的单一实现位于 `web/src/shared/theme.ts`，只有它接触 `localStorage` 与 `matchMedia`。React 状态唯一 owner 是壳层 `web/src/app/theme.tsx` 的 `ThemeProvider`（`main.tsx` 挂载一次）；`web/src/shared/ui.tsx` 的 `ThemePicker` 只接收 `mode`/`onChange` props，不读取存储或媒体查询。`web/src/features/**` 只消费共享 token。

- **根级表达**：`document.documentElement` 同时带 `data-theme`（`light`/`dark`，已解析结果）、`data-theme-mode`（`light`/`dark`/`system`，保存的模式）与 CSSOM `style.colorScheme`（原生控件/滚动条/UA 画布）。CSS 侧 `:root{color-scheme:light}`、`:root[data-theme=dark]{color-scheme:dark}` 兜底，`accent-color:var(--accent)` 让原生 radio/progress 跟随品牌色。组件不自行判断 `system`，也不读取根属性以外的主题状态。
- **模式与持久化**：存储键 `model-relay.theme`，只存三个枚举字面量。无值或非法值按 `system` 处理且加载不回写；只有用户在 `ThemePicker` 显式选择才写入。存储不可用/写入失败时当前会话仍生效，下次打开回默认。`system` 用 `matchMedia('(prefers-color-scheme: dark)')` 解析，仅在该模式挂监听并在离开时清理。
- **首帧**：`web/index.html` 在 `<head>` 中以固定路径 `/admin/assets/theme-init.js` 引用同源阻塞脚本，先于 module 入口执行，按保存值/系统偏好写入上述三个根事实；CSP 仍为 `script-src 'self'`，不使用内联脚本。该脚本不是手写副本：`web/scripts/theme-init-build.mjs` 把 `web/src/app/theme-preflight.ts`（调用 `shared/theme.ts` 的 `applyBootTheme`）打包为 `internal/relay/web/dist/assets/theme-init.js`，在 Vite 清空 dist 之后、资产清单之前生成。`dist` 是固定忽略的构建产物，因此首帧逻辑只有一个作者源；启动源属于 `console-shell`（`web/src/app/**`），`architecture.json` 无需为生成物单列路径。现有 `/admin/assets/*` 路由直接服务该 bundle。
- **Token**：`web/src/styles/theme.css` 定义浅/深两套语义 token（背景、表面、文本层级、边框、强调、危险、控制、遮罩、焦点环）。`app.css` 只使用 `var(...)`，不得写页面级主题覆盖或内联主题色。浅色值保持交付基线；为达到 WCAG AA 有意调整的文本/边框/焦点 token 在 issue 与设计记录中逐项说明。
- **新增页面规则**：新页面/弹窗使用既有 `.card`、`.table-wrap`、`dialog`、`pre`、`.error`、`.badge` 等 primitives 与 token 即自动获得三模式、首帧和原生控件跟随；不得新增主题开关、持久化、系统监听或页面级颜色分支。
- **验证入口**：`web/tests/theme.test.tsx` 覆盖解析/持久化/系统监听/失败降级/选择控件，并通过注入的 `ThemeEnvironment`（storage + matchMedia 桩）验证持久化失败与偏好变化，无需真实浏览器；同时读取生成的 `dist/assets/theme-init.js` 钉死首帧契约。`tests/browser/console.mjs` 的 `console-theme` 旅程在 1280/1440/390 覆盖首帧、重开、系统变化边界、非法值与存储异常，并在真实页面/弹窗/表格/播放器/错误块上采样深色对比度与焦点；Go 资产测试钉死首帧脚本先于入口与可服务性。

## 9. 验证

- `make verify` 的 `verify-gates` 在 `architecture-check`、`format-check`、`go mod verify` 之后执行 `console-build`，再由 `frontend-test`（`tests/errorcodes` + `tsc` + `vitest` + `node --test`）、`vet`、`test`、`build`、`browser` 依次验证。
- `make browser` 启动真实 Go 服务，用受控 loopback 测试上游完成 1280/390/1440 三视口旅程；受控夹具只证明协议处理，不构成真实供应商证据。
- `browser.check` 等静态原型工具不作为后端接口或产品验收证据。

授权样音创建专属音色（Issue #182，schema 11）在 `#/speech` 页新增独立“我的专属音色”区域：创建表单、创建记录列表与详情抽屉；语音表单新增“音色来源：系统音色 / 我的专属音色”，专属音色只用于即时同步生成（`stream=false`，经产品音频端点播放），流式与后台长文本在页面禁用且服务端在触达上游前拒绝。管理面：`POST/GET /admin/api/speech/clones`、`GET .../clones/{id}`、`GET .../{id}/demo`、`POST .../{id}/deletion|check|abandon`、`GET .../clones/voices` 与平台级 `GET/PUT /admin/api/models/{alias}/speech-clone`。所有创建记录/音色目录/删除/核对严格限定创建者（含平台管理员也不能列出、使用或删除他人音色），试听音频按既有账本可见性。模块归属：`speech_clone_policy.go` 只含冻结规则（入口校验、状态词表、退避时长与到期判定、错误映射、音色入口拒绝规则），不含 SQL；`speech_clone_audio.go` 只做内容识别与时长解析；`speech_clone_schema.go` 持有 schema 11 单一步骤；`speech_clone_store.go` 持有三张表的全部运行期 SQL（含复刻候选与本人音色可用性读取）以及受理/状态守卫/结算/恢复/清理/投影，样音清理的状态转换以“观察到的清理状态 + 尝试次数”双条件守卫，过期/重试到期比较与退避时长只由 lifecycle 决定，store 只按状态选择行；`speech_accounting.go` 独占计费规则（试听字符回执与可选每音色单价分别成条，序号/原因/依据只在此处决定）；`speech_clone_provider.go` 定义 `speechCloneProvider` 窄接口并实现 `files/upload`、`voice_clone`、`delete_voice`、`files/delete`、`get_voice(voice_type=voice_cloning)` 与试听下载的 wire（链接准入复用 `Policy.SupplierLink`）；`speech_clone_lifecycle.go` 只通过该接口排序授权、一次上传、一次复刻、试听取回、删除与只读核对，不含 SQL；`speech_clone_worker.go` 只做有界节拍，私有样音路径由请求 ID 确定性推导（受理事务提交前已放置，行可见时字节已在位），worker 不持有在途状态；`speech_clone_api.go` 只做 multipart 与传输。样音私有目录 `DataDir/speech-clone-tmp` 由启动组件 `serve` 以 0700 创建并在启动时清空，relay 只消费显式注入的路径、不再自行推导默认目录。`speech_clone_store.go` 同时实现复刻能力自己的只读音色归属窄接口 `speechVoiceOwnership`、合成解析源 `speechClonePrivateVoiceSource` 与补录 owner `speechCloneReconciliationOwner`（schema 门槛由该实现持有）；`speech_private_voice.go` 的私有音色目录只负责编排各能力解析源/owner、把标识占用查询路由到各能力并拒绝同一标识被两个能力同时认领，`speech_store.go` 与 `speech_async_store.go` 只消费“系统/本人/他人”分类与绑定结果，不读取 clone 表；“本人音色仅同步入口可用、他人音色统一 not_found”由 `speech_clone_policy.go` 的 `speechVoiceEntryRefusal` 单点决定。未知（超时、断连、不可判断 5xx、2xx 缺关键字段、出站与落库间重启）一律持久化为 `creation_unknown`/`delete_unknown` 且绝不自动重发；只读核对查无不能证明失败。`web/src/shared/speech-audio.ts` 镜像同一组格式/时长/大小边界用于字段级提示，服务端保持权威。

文字描述设计音色（Issue #184，schema 12）在 `#/speech` 页新增独立“文字设计音色”区域：描述/试听文本表单、可用候选、设计记录与详情抽屉；语音表单新增第三种音色来源“我的设计音色”，只使用当前显式选定且可用的候选，专属/设计音色均只用于即时同步生成（`stream=false`），流式与后台长文本在页面禁用且服务端在触达上游前拒绝。管理面：`POST/GET /admin/api/speech/designs`、`GET .../designs/available`、`GET .../designs/{id}`、`GET .../{id}/trial`、`POST .../{id}/selection|deletion|check` 与平台级 `GET/PUT /admin/api/models/{alias}/speech-design`（与复刻开关分开）。候选目录/详情/选定/删除严格限定创建者（平台管理员与同租户其他用户按标识访问均为 not_found）；试听与合成音频、请求、字符与费用沿用既有账本可见性，试听端点只返回产品保存的 BLOB。模块归属：`speech_design_policy.go` 只含冻结规则（输入边界、状态词表、可用/可删除判定、试听解码与错误映射、指纹），不含 SQL；`speech_design_schema.go` 持有 schema 12 单一步骤；`speech_design_store.go` 持有四张表的全部运行期 SQL 以及受理（先受理、`voice_id=NULL`、共享受理+价格快照+幂等声明）、结算、选定、删除、只读核对、重启恢复、保留清理与投影；`speech_design_provider.go` 只实现 `voice_design`、`get_voice(voice_type=voice_generation)`、`delete_voice(voice_type=voice_generation)` 的 wire 并复用共享的 provider verdict 分类；`speech_design_lifecycle.go` 只通过窄接口排序一次设计调用、试听解码、删除与只读核对，不含 SQL；`speech_design_worker.go` 只做有界节拍；`speech_design_api.go` 只做传输。描述与试听文本只在受理到调用之间加密保存，worker 取用一次、调用开始即清空；十六进制试听只在服务端解码并按内容识别为 MP3/WAV/M4A（≤20 MiB）后存 BLOB，解码失败不改变设计成功、只把试听标为暂不可用。未知（超时、断连、不可判断 5xx、2xx 缺 `base_resp`/`voice_id`、出站与落库间重启、厂商 `voice_id` 与本地已有绑定冲突）一律持久化为 `creation_unknown` 且绝不自动重发；`get_voice` 查无不能证明未创建（官方说明设计音色需成功用于一次合成才列出），只读核对命中才转可用，核对本身不计费。显式选定是免费独立操作：只写每创建者+模型一行选定与一条 `console_audit`，不建立受理、不调用厂商、不写请求或费用；候选进入删除未知/已删除时同一事务撤销选定。删除固定使用候选绑定上游、确切 `voice_id` 与 `voice_type=voice_generation`，成功/明确失败/未知三态可观察，未知时禁止选定与合成，标识不复用。`speech_store.go` 的合成受理通过 `speech_private_voice.go` 的私有音色目录调用各能力自有的解析源，并把上游与远端模型固定为候选绑定值；设计能力的解析、可用性、标识占用判定、补录原因、`usage_characters` 回写、合成行来源映射（`voice_source=designed`）与试听字符/保留状态投影都在 `speech_design_store.go` 的 `speechDesignPrivateVoiceSource`/`speechDesignReconciliationOwner`/`enrichSpeechDesignRows` 内，共享 `reconcileSpeechSynthesis`/`writeSpeechReconciliation` 只按 owner 接口调用、不再含 design 分支，`enrichSpeechRows` 只按顺序组合各能力 enricher、不含 design 判定 SQL 也不读取 `speech_designs`；设计投影不投影显示名、描述、试听文本、密文或 BLOB。`web/src/features/speech-design.tsx` 只提交 Key 标识、不接触密钥；描述与试听文本只驻留组件内存，切换租户/Key/模型清空并丢弃迟到响应；选定/改选、试听回放、刷新与轮询都不触发生成或计费。

## 状态与显示的唯一来源

- **scope reducer**：`web/src/app/scope.ts` 集中定义 boot、会话、租户、页面、筛选/页码、页面 revision 与写后读回。切换租户、退出、路由变化只经该 reducer 转场；功能页不保存第二份会话或租户状态。
- **写后读回**：`console.settlePage` 由 shell 按当前渲染 revision 闭包化，`usePageData` 与 `usePageReadback` 只调用它。旧页面持有的旧 revision 结算被丢弃，不会提前结束新读回；视频、语音与调用测试页用 `usePageReadback` 聚合主数据读取。
- **Key 可用性**：服务端 `ControlledKey.availability` 与 `usable` 由同一生命周期谓词产生（`active`、`rotation_grace`、`expired`、`revoked`、`disabled`、`no_live_generation`、`tenant_paused`）。浏览器只经 `shared/format.ts` 的 `keyAvailabilityText` 显示文案，缺字段显示“未知”，不再本地推导。
- **来源与延迟**：`shared/format.ts` 的 `modelSourcesText` / `modelLatencyText` 是概览与模型页共用的唯一显示规则；未知来源、`unspecified` 与无样本各有明确文案，不把缺省显示成正常值。
