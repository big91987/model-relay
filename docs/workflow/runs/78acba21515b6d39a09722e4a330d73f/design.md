# Issue #153 设计方案：控制台 MiniMax 文生视频与首帧图生视频

- Run：`78acba21515b6d39a09722e4a330d73f`；节点 design；日期 2026-12-02
- 基线：main `7a07045781d0452a6b8311f4a88ee51f14b44e3a`；需求基线同版（`requirements.md`，AC-1～AC-12 编号原样引用）
- 结论：**Ready for Development**。本方案是局部变更设计：不引入新进程、新存储引擎、新网关协议或消息队列；视频任务是 SQLite 中的一等管理对象，提交与轮询全部走既有 Go 服务进程，产物字节入 SQLite BLOB，控制台新增一页。AC 编号、R1–R10、第 5 节供应商契约均引自需求文档；本文只补设计决策与设计引入的验证风险。**口径更正（用户 2026-12-02）**：AC-10.3 的验证执行入口按 §9「验收执行口径」收窄为固定增量 `make verify-change` + 项目选测规则，用例与断言不弱化。

## 1. 设计结论

1. 新增 schema 6：`models.kind` 域扩展 `video`（表重建）+ `video_tasks` + `video_images` 两张表；既有 schema 1–5 语义与迁移契约不变。
2. 新增 MiniMax **v2 代**视频适配器（提交/查询/取回），产品本期只实现 v2；适配器收敛在一个内部接口后，v1 是后续局部新增。
3. 新增管理端视频 API（会话 + CSRF + 租户范围复核），**不经过** `consoleAPI` 的事务 + 全局锁包装（原因见 §4.2）；网关三路由与计量账单零改动。
4. 新增服务端轮询工作线程（进程内唯一常驻 goroutine，10 秒级），按官方建议轮询推进状态，不开放公网回调（REC-2）。
5. 产物（成品视频与首帧图字节）存 SQLite BLOB：备份/恢复/升级/锁/权限六命令契约零改动（决策 D-2）。
6. 控制台新增 `videos` 页（提交表单 + 任务列表 + 详情/预览/下载），复用 catalog、错误码词典、幂等读回与双视口旅程框架。
7. 真实供应商核验沿用第 02 项 realprovider 模式：env 注入、无凭据 Skip + 报告 Blocked（AC-12.2 当前已知状态）。

## 2. 目标架构（责任归属）

| 领域 | 责任 | 事实源 | 本期变化 |
|---|---|---|---|
| 模型与上游配置 | 模型别名、kind 能力域、路由候选、上游凭据 | `models`/`route_candidates`/`upstream` | kind 域加 `video`；配置结构不变，视频模型沿用别名 + 候选上游 |
| 视频任务 | 任务生命周期、提交幂等、厂商关联、轮询推进、失败映射 | `video_tasks` | 新领域，属管理控制面（非网关数据面） |
| 产物 | 首帧图与成品视频字节、字节一致性、访问授权 | `video_images`/`video_tasks` BLOB | 新领域；字节随任务行生命周期保留 |
| 计量与账单 | token 计量、费用、账单 | `requests`/`charge_entries`/`bills` | 零改动；视频不产生任何计量条目（AC-8.2，R8） |
| 控制台 | 页面、会话、租户范围、失效链 | React 外壳 + 管理端 API | 新增 videos 页与 ApiClient 上传/下载原语 |

视频提交入口只有控制台（管理 API），不新增网关公有权（R1/REC-1）。租户成员经本租户获准且启用的 `kind=video` 模型提交；平台管理员按现有租户范围语义操作。服务端复核授权，客户端过滤不是边界。

## 3. 数据设计（schema 6）

### 3.1 `models.kind` 域扩展

- SQLite 不能 ALTER CHECK 约束：schema 6 通过**表重建**把 `models` 的 CHECK 从 `('chat','embeddings')` 扩为 `('chat','embeddings','video')`。
- 单一来源常量（沿 `modelsKindUpgrade` 先例，store.go:179-184 注释契约）：新增 `videoKindUpgrade` 持有重建 DDL；`configurationSchema` 本体不动（schema 1→2 转换按位置插入依赖它）。
- 应用点：`initSchemaAt` version≥6 执行重建；`upgradeToAt` from<6 且 target≥6 执行；`validateModelKinds` 域查询同步扩为三值（upgrade.go:121）；`configuration.go` 模型 API kind 校验（configuration.go:467）同步；`openLocation`/`backupLockedAt`/`extractArchive` 的版本白名单 5→6。
- **失败处理**：重建在 upgrade 事务内；备份先于迁移（既有 `backupLockedAt` 先行，失败即「no migration performed」）；重建失败回滚保留源库。SQLite `PRAGMA foreign_keys` 不能在事务内切换——重建步骤须在开启迁移事务前以连接级 pragma 关闭外键、事务提交后恢复（或按 SQLite 官方 12 步 ALTER 法排序），实现必须配 5→6 带数据迁移测试（AC-10.1）。
- `models` 被 `route_candidates`/`tenant_model_grants`/`key_model_grants`/`model_bounds`/`prices`/`model_favorites` 外键引用；重建后逐表计数守恒断言（沿 1→2 升级的 conservation 模式，upgrade.go:211-214）。

### 3.2 `video_tasks`

```sql
CREATE TABLE video_tasks(
  id TEXT PRIMARY KEY,                        -- 本地任务 ID（randomSecret 风格）
  tenant_id TEXT NOT NULL REFERENCES tenants(id),
  created_by TEXT NOT NULL REFERENCES users(id),
  alias TEXT NOT NULL REFERENCES models(alias),
  upstream_id INTEGER NOT NULL REFERENCES upstream(id),   -- 提交时绑定的候选上游
  provider_model TEXT NOT NULL DEFAULT '',    -- 提交时解析到的 route_candidates.remote_model（证据）
  mode TEXT NOT NULL CHECK(mode IN('text_to_video','first_frame')),
  prompt TEXT NOT NULL,                       -- 任务元数据，R9 口径：不进日志/审计文本
  params TEXT NOT NULL,                       -- 规范 JSON：duration/resolution/ratio/generate_audio
  image_id TEXT REFERENCES video_images(id),  -- NULL = 纯文生视频
  operation TEXT NOT NULL DEFAULT '',         -- console_operations.actor+operation 反查快捷列
  provider_task_id TEXT NOT NULL DEFAULT '',  -- 厂商任务关联（AC-2.2/AC-4）
  state TEXT NOT NULL CHECK(state IN('creating','create_unknown','queued','running','succeeded','failed','cancelled')),
  error_code TEXT NOT NULL DEFAULT '',        -- 本产品错误码（词典键），非厂商原始码
  provider_state TEXT NOT NULL DEFAULT '',    -- 最近已知厂商原始状态（R5）
  provider_message TEXT NOT NULL DEFAULT '',  -- 厂商失败消息摘要（截断 ≤512 字符）
  artifact_state TEXT NOT NULL DEFAULT 'none' CHECK(artifact_state IN('none','pending','ready','unavailable')),
  artifact_sha256 TEXT NOT NULL DEFAULT '',   -- AC-7.3 字节一致性断言
  usage_seconds INTEGER,                      -- 供应商实报秒数（v2 usage.total_seconds），NULL=未报
  query_expired INTEGER NOT NULL DEFAULT 0,   -- 厂商查询窗口过期标注（AC-5.3），非状态
  last_poll_error TEXT NOT NULL DEFAULT '',   -- AC-6.3 轮询失败保留最后已知状态
  created_at TEXT NOT NULL, state_changed_at TEXT NOT NULL, updated_at TEXT NOT NULL, polled_at TEXT,
  video BLOB                                  -- 成品视频字节（仅 artifact 端点按列读取，列表/详情查询不得选取）
);
CREATE INDEX video_tasks_tenant ON video_tasks(tenant_id,id);
CREATE INDEX video_tasks_due ON video_tasks(polled_at) WHERE state IN('queued','running');
```

状态机（R5）：

| 状态 | 含义 | 进入途径 |
|---|---|---|
| `creating` | 任务行已落库，厂商创建调用在途 | 提交（同步调用期间） |
| `create_unknown` | 厂商创建结果未知（超时/网络/崩溃），无 provider_task_id，不可自动重试 | 创建调用失败/重启恢复 |
| `queued`/`running` | 厂商受理/处理中（非终态） | 查询推进 |
| `succeeded` | 厂商成功；artifact_state 独立推进 pending→ready，或超窗后 unavailable | 查询推进 |
| `failed` | 厂商明确失败，error_code 映射 + 纠正路径 | 创建被拒 / 查询返回失败 |
| `cancelled` | 厂商侧取消（产品无取消入口，仅为忠实映射厂商状态） | 查询推进 |

不变式：终态与 `query_expired`、`last_poll_error` 独立；轮询失败从不改写状态；无厂商依据不伪造终态（R5/AC-6.3）。

### 3.3 `video_images`

```sql
CREATE TABLE video_images(
  id TEXT PRIMARY KEY,
  tenant_id TEXT NOT NULL REFERENCES tenants(id),
  created_by TEXT NOT NULL REFERENCES users(id),
  sha256 TEXT NOT NULL,
  bytes INTEGER NOT NULL,
  format TEXT NOT NULL CHECK(format IN('jpeg','png','webp')),
  width INTEGER NOT NULL, height INTEGER NOT NULL,
  created_at TEXT NOT NULL,
  data BLOB NOT NULL,                         -- 原始图片字节
  UNIQUE(tenant_id,sha256)                    -- 同租户同字节去重：重试/重复上传复用同一行
);
```

保留期（R9/REC-3）：图片与任务同生命周期——随任务库保留，无独立图片库、无独立删除入口（任务删除本就不在本期）；不同任务经 digest 去重共享一行，不为孤立上传扩库（重传同字节不增行）。

### 3.4 生命周期契约（AC-10）

- `InitConsole`/`InitConsoleAt` 初始化目标 5→6；`UpgradeConsole`/`UpgradeConsoleAt` 目标 5→6；六命令契约文本（sqlite-lifecycle.md）随之更新，`upgrade` 先备份失败保留源数据语义不变。
- `openLocation` 重启恢复（沿 store.go:499 请求恢复模式）新增：`UPDATE video_tasks SET state='create_unknown' WHERE state='creating'`；`queued/running` 不动，worker 启动后续推；`artifact_state='pending'` 由 worker 重试下载。
- schema 5 安装运行新二进制：视频端点与 worker 不启动（`Schema>=6` 门），端点返回 `410 storage_schema_required`，控制台 videos 页如实显示需升级存储（沿 kind 在 schema<5 的 400 门先例，configuration.go:471-473）。`serve` 仍不自动升级（AC-10.1）。
- 重启守恒（AC-10.2）：任务行、状态、厂商关联、BLOB 全部在库内，正常停止/重启零损失；孤立 BLOB 不存在（字节与行同事务写入）。

## 4. 后端设计

### 4.1 管理端 API 面（新前缀，独立于 consoleAPI）

全部在 `/admin/api/` 下，继承 admin() 已有的 Host/Origin/会话/CSRF 检查（server.go:189-211）；`admin()` 分派处 `consoleAPI` 旁并列接入 `videoAPI`。租户选择沿 catalog 模式：`?tenant=` 参数，成员必填（缺省 `tenant_required`）、他租户 `not_found`（scopedRole），平台管理员可指定任意租户；列表不传 tenant 时平台管理员得全租户列表。

| 路由 | 方法 | 语义 |
|---|---|---|
| `/admin/api/video-tasks` | POST | 提交任务（JSON + `Idempotency-Key`），见 §4.3 |
| `/admin/api/video-tasks` | GET | 列表（新→旧，limit/cursor 沿 records 模式），含 state/mode/alias/usage_seconds/artifact_state |
| `/admin/api/video-tasks/{id}` | GET | 详情：状态、provider_task_id、provider_state、错误映射、纠正路径字段、用量、query_expired、operation |
| `/admin/api/video-tasks/{id}/artifact` | GET | 成品字节：`artifact_state=ready` 且授权通过才返回；`?download=1` 为 `Content-Disposition: attachment`（文件名 `<alias>-<id 前 8 位>.mp4`），默认 inline 供 `<video>` 预览；无 Range 支持（见风险 §8.9） |
| `/admin/api/video-images` | POST | multipart 上传首帧图（字段 `image`），见 §4.5 |

模型列表不新增端点：catalog 已返回 `kind` 并按租户授权过滤（console_api.go:364-433），videos 页客户端过滤 `kind=='video'`。**catalog 元数据修正**：kind=video 的条目 `protocol:"minimax.video.v2"`、`stream:false`、token 费率字段为 null（现状硬编码 `chat.completions`/`stream:true`，catalog 需按 kind 分支）。

不本期设计：网关视频转发、公网回调、任务取消/删除、重生成、多供应商。

### 4.2 为什么视频端点绕开 consoleAPI 包装（关键约束）

`consoleAPI` 对每请求持有全局 `server.mu` 并开事务（console_api.go:29-39）；该锁同时保护网关 `generate`。视频写路径包含**秒级供应商网络调用**（创建任务）与 **MB 级体传输/解码**（上传、产物下载）；若走 consoleAPI，单次提交/上传会阻塞整个控制台与网关。因此：

- 视频 5 条路由自带鉴权助手（session→principal→scopedRole，复用现有函数）与自己的短事务；
- 全局锁只保护既有路径，视频路径以 SQLite 单连接串行 + 短事务保证一致性；
- 产物/上传为纯读/单行写，各用独立连接级查询，不开长事务（`MaxOpenConns(1)` 下 MB 级 BLOB 读写串行化毫秒级，见风险 §8.3）。

### 4.3 提交流程与防重复（R3/AC-4）

复用 `operationStart`/`operationFinish`（console_keys.go:35-65），action=`video_task.create`，指纹 = 规范化输入（alias、prompt、params 规范 JSON、image_id）：

1. 本地校验（模型 `kind=video` + 已启用 + 本租户获准 `tenant_model_grants`；prompt/params 按 §6 冻结限值；image_id 属本租户且复核存储的格式/尺寸约束）→ 违规 400 字段级错误码，**不落任何行、不触达供应商**（与控制台既有本地拒绝一致）。
2. 操作查询：同 (actor, operation) 命中且指纹一致 → 直接返回既有任务 JSON（安全读回/网络重试路径，不产生第二次厂商调用）；指纹不一致 → `idempotency_conflict`。
3. 新操作：事务内插入 task(`creating`) + console_operations + auditIdentity(`video_task.create`)，提交事务。
4. 锁外发起厂商创建调用（超时 30 秒）：
   - 成功 → 事务更新 `queued` + provider_task_id + provider_model + polled_at → 响应 200 任务 JSON；
   - 厂商明确错误（HTTP 完成 + 可解析错误码）→ `failed` + 映射 error_code + provider_message → 响应 200 任务 JSON（任务对象已存在，列表可见失败，AC-6.2）；
   - 超时/网络未知 → `create_unknown` → 响应 200 任务 JSON。
   同一操作标识在任何步骤重放都返回步骤 3/4 产出的同一任务；**同操作永不重复调用厂商**（AC-4.1/4.2）。`create_unknown` 的纠正路径是用户发起新操作重提（AC-6.2「重新提交产生新操作标识」），界面明确不自动重试。
5. 提交防重复不依赖上游幂等（MiniMax 无客户端幂等键）：防重边界在本产品 `console_operations` 持久层，先落意图再调厂商。

提交绑定**单个候选上游**：取该别名启用候选中 priority 最高（并列取 upstream_id 最小），无自动故障转移（决策 D-5）——创建失败的用户路径是纠正后新操作重提，自动换候选重试有重复创建风险。

### 4.4 轮询工作线程（R2/REC-2）

- 进程内唯一常驻 goroutine（本仓首个）：`server.StartVideoWorker(ctx)` 显式启停，`serve` 在 `Schema>=6` 时启动；单实例由安装 flock 保证，无分布式协调。
- 节拍 10 秒（可配置，测试注入）：先 `advanceClock()` 再取 `store.now()`——保持控制台时钟高水位纪律（时钟回拨保护），时间戳单调（决策 D-4，风险 §8.6）。
- 每拍取 `video_tasks_due` 命中行（≤20），串行处理：调厂商查询 → 状态推进/保持：
  - `queued/running` → 更新 provider_state、polled_at；
  - `succeeded` → 取 `content.url` 下载（独立超时 120 秒）→ 校验非空与 sha256 → BLOB 落库 + `artifact_state=ready`（同一事务）；下载失败保持 `succeeded`+`pending` 下拍重试（每次重查获取新链接，规避厂商链接时效）；
  - `failed`/`cancelled` → error_code 映射 + provider_message；
  - 查询网络错误/5xx → `last_poll_error` + 状态保持（AC-6.3），下拍重试；
  - 厂商判定任务不可查（超出查询窗口）→ `query_expired=1`，停止轮询，状态保持最后已知（AC-5.3）。厂商「不可查」的具体错误码公开文档未枚举——适配器以类型化哨兵分类，fixture 以固定码为契约，真实核验确认（风险 §8.7）。
  - 终态与 `create_unknown` 不轮询。
- 写失败沿 `storageFailure()` 语义（degraded + healthz 503）；终态推进不写审计行（时间戳 + provider_state 即证据，审计只在创建时一次）。

### 4.5 图片上传（R4/AC-3）

- `POST /admin/api/video-images?tenant=`，multipart/form-data，字段 `image`；`http.MaxBytesReader` 冻结 31 MiB 封套（30 MiB 图 + 表单余量），超限 `413 upload_too_large`；读期限 60 秒。
- 校验链（上传时一次，提交时复核存储值）：内容嗅探限 jpeg/png/webp（魔数，不信任客户端 MIME）→ 大小 ≤30 MiB → 解码得宽高（jpeg/png 用标准库，webp 用 `golang.org/x/image/webp`，**新锁定依赖**，决策 D-6）→ 单边 256–5760 px、宽高比 0.4–2.5 → 违规 400 指明约束（`image_format_invalid`/`image_dimensions_invalid`/`image_ratio_invalid`/`image_too_large`）。图片字节不进日志与审计文本（R4/R9）。
- 同租户 sha256 去重（UNIQUE 冲突→读取既有行返回），重复上传幂等且不触达供应商。
- 客户端预检（格式/大小/`createImageBitmap` 尺寸）只做可读性，服务端是最终边界（AC-3.1）。

### 4.6 产物访问（R7/AC-7）

- 授权序：session → principal → 任务行读取 → `scopedRole(task.tenant_id)` → `artifact_state=='ready'` 才开 BLOB；越权按现有 403/404 风格拒绝，不返回任何字节（AC-7.1/9.1）。
- 厂商带签名链接只存在于 worker 内存与服务端出站请求；控制台永远只拿到本产品 `/admin/api/video-tasks/{id}/artifact` 相对路径（无签名、无过期语义）；预览用 `<video>`/下载用 blob fetch，均不产生浏览器历史或持久存储条目；全局 `Cache-Control: no-store` 已覆盖（AC-7.2）。厂商凭据仅在服务端出站请求头。
- 字节一致性（AC-7.3）：`artifact_sha256` 在下载时计算；受控旅程下载字节重算比对；真实核验记录可播放事实。

### 4.7 能力错配保护（AC-1.2）

`video` 进入 kind 域后，网关能力检查（proxy.go:154 `snapshot.Model.Kind != endpoint` → `contract.kindMismatch`）**天然**拒绝：video 别名经 `/v1/chat/completions` → `model_not_chat`、经 `/v1/embeddings` → `model_not_embeddings`，本地 400、留 rejected 记录、不触达上游——零网关代码改动，测试补断言即可。反向（chat 别名进视频提交）由 §4.3 本地校验 `model_not_video` 拒绝。Playground 可选列表仍只含 chat（回归断言补强）。

### 4.8 错误码与中文映射（R6/AC-6.2）

新错误码（Go ↔ `web/src/shared/error-codes.ts` 经 tests/errorcodes 同步校验）：`storage_schema_required`、`model_not_video`、`invalid_prompt`、`invalid_duration`、`invalid_resolution`、`invalid_ratio`、`invalid_image_reference`、`image_too_large`、`upload_too_large`、`upload_invalid`、`image_format_invalid`、`image_dimensions_invalid`、`image_ratio_invalid`、`video_task_not_found`、`video_artifact_unavailable`、`video_content_rejected`、`provider_balance_insufficient`、`provider_auth_failed`、`provider_rate_limited`、`provider_invalid_params`、`provider_error`。

厂商码→产品码映射表（创建与查询共用）：1026/1027→`video_content_rejected`（改提示词/换图重提）；1008→`provider_balance_insufficient`（联系运营者）；1004→`provider_auth_failed`（检查上游凭据）；1002/429→`provider_rate_limited`（稍后重试）；2013→`provider_invalid_params`（按提示修正）；其余→`provider_error`。厂商原始消息截断存 `provider_message` 供诊断；本地校验错误码与供应商失败码在词典中分列（AC-6.3 来源可区分）。

## 5. 控制台前端设计（D8/AC-2/3/11）

- 路由页 id `videos`，标题「视频任务」，注册点：`shared/copy.ts` PAGES + Page 类型、`shared/router.ts` 页校验、`app/App.tsx` PAGE_COMPONENTS/导入；导航按钮由 PAGES 键自动生成。位置排在 playground 之后。
- 新特性文件 `web/src/features/videos.tsx`（沿十页平面文件先例），三段：
  1. **提交表单**：模型下拉（catalog `kind=='video'` 且可见）、提示词（字符计数 + 冻结上限）、可选参数（duration 4–15 整数、resolution 枚举 480P/768P/2K、ratio `W:H` 格式、generate_audio 开关；留空 = 随厂商默认）、首帧图选择器（客户端预检 → ApiClient 上传 → 显示 image_id 摘要；无图 = 文生视频）、提交（Idempotency-Key + 忙锁防双击）。
  2. **任务列表**：新→旧；列：时间/模型/输入类型（文生｜首帧，AC-3.3）/状态（中文）/费用（恒显「未知」，R8/AC-8.1）/用量秒数（有则显）；存在非终态行时页面 10 秒轮询刷新，卸载清理。
  3. **详情抽屉**（沿 DetailDialog）：完整状态、厂商任务 ID、最近状态时间、失败原因中文 + 纠正方向（AC-6.2）、`query_expired` 与 `last_poll_error` 如实标注、`create_unknown` 呈现「提交结果未知」+ 安全读回 + 「发起新提交」指引、`<video>` 预览 + 下载按钮（字节重算 sha256 由旅程断言）。
- 空态（AC-1.3）：无可见 video 模型 →「待配置：尚无你获准的视频模型」；schema<6 → 需升级存储；不注入演示任务。
- **shared 变更**：`api.ts` 增加业务中立的 `upload`（FormData）与 `download`（blob）原语（页面禁直接 fetch 的模块契约不变）；`error-codes.ts` 增补 §4.8 词条。
- 390px：新页沿用现有响应式与 390px 侧栏行为，旅程补双视口断言（AC-11.3）。

## 6. 冻结的接口限值（设计冻结，受控测试与实现用同一限值）

依据需求 §5 v2 契约（用户已确认的官方文档链接），目标代际 v2（决策 D-1）：

| 约束 | 冻结值 | 校验点 |
|---|---|---|
| 提示词 | 非空，≤7000 字符（Unicode 码点） | 本地预检 + 服务端（AC-2.1） |
| duration | 整数 4–15，可缺省 | 本地 + 服务端 |
| resolution | 枚举 480P/768P/2K，可缺省（按模型可用性由厂商裁决，走失败映射） | 本地 + 服务端 |
| ratio | `W:H` 格式（公开契约未枚举取值集，合法性由厂商裁决并映射） | 本地格式 + 服务端 |
| 图片格式 | jpeg/png/webp（服务端魔数嗅探） | 上传时 + 提交复核 |
| 图片大小 | ≤30 MiB（封套 31 MiB） | 上传 + 提交复核 |
| 图片单边 | 256–5760 px | 上传 + 提交复核 |
| 图片宽高比 | max/min ∈ 0.4–2.5 | 上传 + 提交复核 |
| 首帧传递 | base64 Data URL 进 v2 `content[]`（`role: first_frame`）；文生仅 `text` | 适配器 |
| 轮询节拍 | 10 秒（官方建议级） | worker |
| 厂商链接时效 | 不依赖：成功即下载入 BLOB，过期重查再下载 | worker |
| 查询窗口 | 7 天（超窗 `query_expired=1`，fixture 契约码） | worker |

## 7. 受控测试上游、旅程与真实核验

- **受控上游 fixture**（隔离、显式标注、绝不作产品默认，R10/AGENTS）：MiniMax v2 协议测试上游——`internal/relay` 进程内 httptest 夹具 + `tests/browser` loopback 夹具，固定行为：创建→task_id、查询状态序列、`content.url`→固定字节（sha256 可断言）、错误码路径（1026/1008/1004/1002/2013）、超窗「不可查」码、创建调用计数器（AC-4.1 断言恰好 1）。隔离目录 + 临时库 + 随机端口。
- **Go 测试面**（用例关联与执行留给研发）：适配器契约、任务状态机、幂等重放、`create_unknown` 恢复、租户隔离正反、重启恢复（关闭/重开 + worker 续推）、5→6 迁移带数据、能力错配、BLOB 字节一致、上传校验矩阵、schema<6 门。
- **浏览器旅程**（`tests/browser/console.mjs` 既有框架 + 导航助手，真实 Go 服务）：文生提交→轮询→成功→预览→下载（字节比对）；首帧合法/非法图片两条路径→成功→预览下载；重复提交防重；刷新查回；服务重启恢复；失败映射与纠正后重提；越权拒绝；费用「未知」展示；双视口。
- **组件测试**：`web/tests/videos.test.tsx`（表单校验、状态/费用/未知展示、错误映射、空态）。
- **真实核验**（AC-12，单独留证）：`tests/realprovider` 增视频入口，env 注入（如 `PROVIDER_VIDEO_BASE_URL`/`PROVIDER_VIDEO_TOKEN`/`PROVIDER_VIDEO_T2V_MODEL`/`PROVIDER_VIDEO_I2V_MODEL`，命名沿第 02 项家族），缺失 → Skipf 列明缺失项 + 报告 Blocked（AC-12.2 当前已知状态：无凭据）。有凭据时：两种模式各完成一次真实生成，记录实际 base URL/代际/**实际验证可用**模型名、任务状态、产物可取回事实、实报用量；报告脱敏，不含凭据/完整提示词/图片（AC-12.3）。受控结果任何场合不充当真实结论（R10）。本期 `tests/realprovider/**` 不在任何选测规则内（现状即回退 full-quick），规则不新增。

## 8. 设计引入的验证风险（验收条件之外的补充）

1. **models 表重建**：SQLite CHECK 不可 ALTER；外键 pragma 不能在事务内切换。必须以 5→6 带数据迁移测试验证守恒与失败保留源数据（AC-10.1 的最大实现风险点）。
2. **首个常驻 goroutine**：worker 需显式启停 API；测试不启停会污染 `-race` 与并行用例；`serve` 停机路径需覆盖（worker 不阻塞退出）。
3. **BLOB 串行化**：`MaxOpenConns(1)` 下 30 MB 级读写在毫秒–十毫秒级独占连接；旅程与并发回归需在真实规模（受控产物 ~MB 级）下通过，不引入第二连接。
4. **multipart 新解析面**：绕开 `jsonInput` 的独立输入路径（封套上限、字段白名单、类型嗅探、读期限）需专属校验测试；现有 64 KiB JSON 上限路径不变。
5. **新锁定依赖 `golang.org/x/image`**（webp 解码）：go.mod/go.sum 变更走 toolchain 选测规则（full-quick）；不引入其他依赖。
6. **时钟纪律变化**：worker 每拍 `advanceClock()` 使控制台有效时钟在无请求时段也前移（此前仅随请求推进）。语义影响：账单周期/时间戳仍单调，现有时钟回归 + `console_clock_recovery` 模式必须复跑确认无回归。
7. **超窗错误码未定义**：v2「任务不可查」具体错误码公开文档未枚举；fixture 以固定码为契约，真实核验（AC-12）确认前按 `provider_error`+消息兜底。
8. **MiniMax v2 鉴权形态**：Bearer 头按公开文档实现；GroupId 等账号级参数未在公开契约中确认——真实核验风险，不阻塞受控验收，缺凭据时按 AC-12.2 报告。
9. **预览无 Range**：完整字节响应在 Chromium（测试浏览器）验证；Safari 等拖动播放可能受限，记录为已知限制，不属验收断言。
10. **catalog 元数据分支**：kind=video 条目的 protocol/stream/费率字段修正会影响既有 catalog 消费方断言，需随 React 组件测试核对。

## 9. 受影响共享组件与回归面

### 验收执行口径（用户更正，2026-12-02，正式交接）

- Issue #153 原文指定**固定增量回归**。需求文档 AC-10.3 的「全量 `make verify` 退出 0」表述超出项目已确认的流水线口径，按用户更正收窄：本任务验收验证入口为既有固定增量入口 **`make verify-change`**（`go run ./tests/verify -change`，`HARNESS_BASE_COMMIT`/`VERIFY_CHANGE_BASE` 定比较起点）+ 项目选测规则 `tests/change-rules.json`。
- **不弱化不删减**：全部既有用例与严格断言原样保留；新用例进入既有分组（新增分组仅按 AGENTS 约定登记新模块边界）。
- **命中共享入口或影响面扩大时按既有规则选跑应覆盖分组**：本任务命中 `relay-go-shared`（server.go/store.go/console_api.go + 新 video*.go）、`react-shared`（copy/router/api/error-codes/App.tsx）、`react-features`、`browser-harness-mjs`、`react-tests` 等规则组；`tests/change-rules.json` 自身的登记改动按 toolchain 规则扩到 full-quick（`make verify-quick-gates`）；规则外改动按 fallback 跑整套快测。
- **验收范围不变**：存储升级（5→6 迁移带数据、失败保留源数据）、旧数据守恒、新增视频用户旅程（含浏览器真实服务旅程与双视口）全部保留在验收内；架构审查与独立 QA 照常执行。
- **执行方式**：研发开发期用 `make verify-change` 按改动选测自证，不在本地重复跑固定门户（`make verify`/完整 verify-gates）；流水线固定节点与独立 QA 的实际回执（`verification_receipt` 的 state.json/verify.log）为验收记录依据。

| 位置 | 变更 | 回归保护 |
|---|---|---|
| `internal/relay/store.go` | schema 6 常量、版本白名单、`videoKindUpgrade`、重启恢复行 | 迁移/恢复既有测试全量复跑（AC-10.1） |
| `internal/relay/upgrade.go` | 目标 6、validateModelKinds 三值域、validateStorage 视频校验 | upgrade_test 全量 |
| `internal/relay/server.go` | admin() 接入 `videoAPI`（一处分派）；其余不动 | 网关/会话回归（AC-10.3） |
| `internal/relay/console_api.go` | 仅 catalog 按 kind 分支元数据 | catalog/收藏/Playground 回归 |
| `internal/relay/configuration.go` | 模型 kind 校验三值 | 模型配置回归 |
| `internal/relay/video*.go`（新） | API/适配器/worker/存储 | 新测试面 + relay-go-shared 选测组 |
| `web/src/shared/{copy,router,api,error-codes}.ts(x)` | 页注册、上传/下载原语、错误词条 | react-shared 选测组（三视口旅程） |
| `web/src/app/App.tsx` | 页面注册 | 同上 |
| `web/src/features/videos.tsx`（新）、`web/src/features/models.tsx` | 新页；模型编辑器 kind 选项加 video | react-features 选测组 |
| `web/src/features/playground.tsx` | 零改动（回归断言补「video 不入列表」） | AC-1.2 |
| `tests/browser/console.mjs` | 视频旅程段 | 既有断言不弱化不删除（AC-11.3） |
| `tests/change-rules.json` | `relay-go-shared` match 增 `internal/relay/video*.go` | 选测规则（AGENTS 约定） |
| `tests/errorcodes`、`web/tests/videos.test.tsx`（新） | 码同步、组件测试 | node-react-components 组 |
| `tests/realprovider/realprovider_test.go` | 视频入口 + 报告 | 不在选测规则（现状 full-quick 回退） |
| `docs/engineering/{console-architecture.md,sqlite-lifecycle.md}` | 页面数、schema 6、上传/下载边界说明 | 文档一致性 |

`architecture.json` **无需变更**：新 Go 文件落入既有 `relay` 模块（`internal/relay/*.go` 平面声明），新页面落入 `console-features`（`web/src/features/**`），模块边界与 allow 关系不变；四条 review_checks 均不受影响（视频适配器即「upstream adapters own network/protocol implementation」的既有约定）。

## 10. 决策记录

| # | 决策 | 备选 | 后果与退出路径 | 状态 |
|---|---|---|---|---|
| D-1 | 本期只实现 **v2 代**适配器；适配器收敛于内部 `videoProvider` 接口 | 同时实现 v1/v2 | 最小必要：行为 AC 与代际解耦，用户补充以 v2 文档为准；账号若仅 v1 可用，真实核验如实报未验证，v1 是后续局部新增不触任务/UI 层 | 已接受（REC-4 授权内） |
| D-2 | 产物与图片字节存 **SQLite BLOB** | 数据目录文件 + 备份格式扩展 | 备份/恢复/升级/锁/权限契约零改动，无孤立文件与恢复缺口；代价：库体积随产物增长（约 ≤30MB/图 + 视频文件），删除 UI 本就不在本期；退出：未来改文件存储需同步扩备份归档 | 已接受 |
| D-3 | 视频端点独立于 consoleAPI 包装，自带鉴权与短事务 | 全部进 consoleAPI 白名单 | 避免 server.mu 被秒级网络调用/MB 级传输阻塞（网关+控制台共锁）；代价：少量鉴权助手复用代码 | 已接受 |
| D-4 | worker 每拍 `advanceClock()` 后取时 | worker 直用墙钟 | 保持时钟高水位纪律与回拨保护；代价：无请求时段时钟也前移（§8.6） | 已接受 |
| D-5 | 提交绑定单候选上游，无自动 failover | 候选间自动重试 | 厂商无幂等键，自动换上游重试有重复创建/计费风险（AC-4 优先）；纠正路径为用户重提 | 已接受 |
| D-6 | 引入 `golang.org/x/image`（webp） | 只支持 jpeg/png | AC-3.1 要求全格式尺寸校验；锁定模块、单一用途 | 已接受 |
| D-7 | 厂商「不可查」以类型化哨兵 + fixture 契约码实现 | 等真实核验后再定 | 不阻塞受控验收；真实核验确认后仅需改映射表 | 已接受（含 §8.7 风险） |

## 11. 验收条件落点对照（供实现/QA 引用）

| AC | 设计落点 |
|---|---|
| AC-1.1/1.3 | §3.1 kind 域、§4.1 catalog 复用、§5 空态 |
| AC-1.2 | §4.7（零网关改动 + 测试断言） |
| AC-2/AC-3 | §4.3 提交、§4.5 上传、§6 冻结限值、§5 表单 |
| AC-4 | §4.3 operationStart 防重、fixture 创建计数 |
| AC-5 | §3.4 恢复映射、§4.4 worker、§5 列表轮询 |
| AC-6 | §3.2 状态机、§4.8 映射词典、§5 详情 |
| AC-7 | §4.6 产物授权与链接边界 |
| AC-8 | §3.2 usage_seconds、§5 费用未知、计量管道零改动 |
| AC-9 | §4.1 scopedRole 矩阵、§3.2 tenant_id 外键 |
| AC-10 | §3.1/3.4 迁移与守恒、§9 回归面（AC-10.3 执行口径按 §9 用户更正：固定增量 `make verify-change` + 选测规则） |
| AC-11 | §7 旅程 |
| AC-12 | §7 真实核验入口、无凭据 Blocked 口径 |
