# Issue #159 设计方案：视频页接入 Seedance 2.0 文生视频与首帧图生视频

- Run：`fdd30791c39d28cd78a9468ce0ce495b`；节点 design；执行 21（原设计执行 4；执行 16–20 用户人工回退与需求复核后，按当前主干重新基线）；日期 2026-12-03
- 基线：main `e2993eaf02d033fa2aab982c3f6abfb5f1efc558`（含视频任务页 PR #154、并发预算 PR #158、MiniMax TTS/系统音色 PR #175；当前 schema 8）
- 需求：同目录 `requirements.md`（执行 20；AC-1～AC-10、R1～R11 原样引用；本文不重写验收标准）
- 结论：**Ready for Development**。这是局部变更设计：不新增进程、存储引擎、网关协议或消息队列。视频任务仍是 SQLite 管理对象，提交/轮询在同一 Go 服务内完成，控制台复用既有视频页。**需要一次 schema 演进（8→9）**承载厂商归属与 Seedance token 用量；schema 7（稳定模型标识）与 schema 8（语音与字符账本）已由主干占用，不得复用或改写。既有 MiniMax 任务、配置、产物在升级后保留并按原协议继续。没有需要用户裁决的产品边界冲突，不需要回退需求节点。

## 1. 设计结论

1. **厂商归属放在服务（upstream）上**（REC-1）：`upstream.provider ∈ {minimax, seedance}`，默认 `minimax`；一个上游的地址、凭据与视频协议一一对应。模型目录按候选上游投影厂商。
2. **任务保留提交时的厂商绑定**：`video_tasks.provider` 在提交时落库；后续上游配置变更不改变既有任务的协议与展示单位（AC-4.3）。
3. **方舟适配器作为 `videoProvider` 的第二实现**：创建/查询/取回按方舟公开契约实现，和 MiniMax 适配器互不串用；适配器构造点按任务/候选的厂商选择实现。
4. **厂商化输入校验**：提示词、时长、分辨率、宽高比、图片约束按所选厂商分别冻结；本地/服务端都按厂商校验，服务端是最终边界（R4、AC-3.1、AC-7.1/7.2）。
5. **版本分配**：目标 schema 9，紧随主干 schema 8；schema 6 的视频表、schema 7 的模型稳定标识、schema 8 的语音与字符账本全部原样保留。视频能力运行时门槛常量指向 9，不再引用 6 或 7（§3）。
6. **状态与用量映射**：Seedance `expired` → 产品 `failed` + `provider_task_expired` 并停止轮询；Seedance 用量落 `usage_tokens`，MiniMax 保持 `usage_seconds`；费用仍为「未知」（R6、R7、AC-5、AC-6.2）。
7. **控制台增加厂商选择**：同一页选择 MiniMax 或 Seedance，模型下拉按厂商过滤并显示当前厂商；参数与提示随厂商切换，既有 MiniMax 行为与旅程不弱化（AC-1、AC-7、AC-10）。
8. **受控测试与真实核验分离**：新增显式标注的方舟协议受控上游与浏览器旅程；真实方舟核验使用独立环境引用，缺失时按 AC-8.2 记 Blocked，不用受控结果回填（R9、R10）。
9. `architecture.json` 与模块边界无需变更：新 Go 文件仍属 `internal/relay`，前端仍属 `console-features`，既有 allow 关系不变（§11）。

## 2. 范围与既有实现复用

| 需求差距 | 设计落点 | 复用/改动 |
|---|---|---|
| D1 视频无厂商维度 | §4.1 上游 `provider`、§4.2 模型可行性、§4.3 目录投影 | 改 `upstream` 配置/投影；沿用模型别名 + 候选 |
| D2 只有 MiniMax v2 协议 | §5 方舟适配器 | 新增第二适配器；`videoProvider`/`videoArtifactFetcher` 接口保留 |
| D3 参数/图片契约是 MiniMax 常量 | §6 厂商化冻结表 | 把单套常量拆成按厂商 profile；MiniMax 值不变 |
| D4 任务表无厂商/token 用量/expired 语义 | §3 schema 9、§7 状态映射 | 增列 + worker 映射；`expired` 复用既有 `failed` 状态域，不新增状态 |
| D5 视频页单套表单 | §8 控制台 | 增厂商选择与按厂商字段；复用列表/详情/预览/下载 |
| D6 测试与真实核验只有 MiniMax | §9 | 新增方舟受控夹具/旅程/真实入口；既有 MiniMax 夹具与断言保留 |
| D7 存储版本基线前移（schema 7/8 已占用） | §3 schema 9、§3.1 版本门与迁移 | 从 8 之后分配 9；覆盖 schema 1–8 旧库升级与新装，不改写 7/8 |

已确认复用、本次不重做：视频任务实体、幂等 `console_operations`、列表/详情/产物 API、租户范围与模型授权复核、审计、轮询 worker、失败保持最后已知状态、查询窗口标注、BLOB 产物与下载、错误码词典机制、React 控制台骨架与 390px 布局（需求 §4.1）。

## 3. 数据设计（schema 9）

主干基线为 schema 8（schema 6 视频域、schema 7 稳定模型标识、schema 8 语音与字符账本）。本项从 8 之后分配 **schema 9**，只补齐厂商归属与 Seedance 用量。全部为 `ALTER TABLE ADD COLUMN`，**不重建任何表**：

```sql
ALTER TABLE upstream ADD COLUMN provider TEXT NOT NULL DEFAULT 'minimax'
  CHECK(provider IN('minimax','seedance'));
ALTER TABLE video_tasks ADD COLUMN provider TEXT NOT NULL DEFAULT 'minimax'
  CHECK(provider IN('minimax','seedance'));
ALTER TABLE video_tasks ADD COLUMN usage_tokens INTEGER;
```

- `upstream.provider`：该上游的视频生成协议。默认 `minimax` 使旧视频上游升级后按 REC-1 继续解释为 MiniMax，无需重建或重新授权（AC-1.1）。chat/embeddings/speech 行为不受该列影响。
- `video_tasks.provider`：提交时解析到的厂商，任务生命周期内不可变；旧行由默认值成为 MiniMax（AC-1.1、AC-4.3）。
- `video_tasks.usage_tokens`：Seedance 实报输出 token；`usage_seconds` 保留给 MiniMax。两列互斥使用，不做单位换算（R6、AC-6.2）。
- **`expired` 不需要新列或新状态**：Seedance `expired` 落 `provider_state='expired'`、`state='failed'`、`error_code='provider_task_expired'`；既有 `state` CHECK 已包含 `failed`，终态使轮询 due 集合自然排除该任务（AC-5.1）。`query_expired` 仍专用于「任务已不可查询」，不用于供应商超时。

### 3.1 生命周期与版本门

- **版本常量单一归属**：沿用候选实现的 `video_schema.go` 常量组 `videoKindSchemaLevel = 6` / `videoProviderSchemaLevel = 9`（后者从候选的 7 改为 **9**），以及 `store.go` 的 `currentSchema = 9`（新装、升级与 CLI 契约的唯一目标版本来源）。视频 API、上传、worker、视频模型写入与导入在 `schema < 9` 时分别以 `410 storage_schema_required` / `400 invalid_model_kind` 拒绝，不启动轮询。`videoKindSchemaLevel = 6` 只说明 kind 域自 schema 6 起存在，不作为运行时门槛；kind 域校验仍由 `validateModelKinds` 的既有分支负责。
- **旧安装行为与主干一致**：当前主干的 `serve` 只接受恰好等于目标 schema 的安装；新二进制的 `deployment-contract` 为 `init_schema=9`、`serve_schemas=[9]`、`upgrade_from=[1..8]`、`backup_schemas=[1..9]`、`restore_schemas=[1..9]`。schema 1–8 安装必须先 `upgrade`（先备份）；`serve` 不自动初始化或升级（AC-9.1）。
- 新安装 `InitConsoleAt` 目标 9；`UpgradeConsole`/`UpgradeConsoleAt` 目标 9；`openLocation`（`store.go`）与 `backup.go` 的两处版本白名单扩到 9。
- 升级步骤（`upgradeToAt`，`from < 9 && target >= 9`）：执行三条 `ALTER` → `UPDATE meta SET version=9` → `validateVideoProviderSchema`。升级仍在既有单事务中；备份先于迁移，任何失败回滚并保留源库/备份（AC-9.1）。schema 8 的 speech 步骤与 schema 9 步骤可在同一次 1→9 升级中顺序执行。
- 新安装路径（`initSchemaAt`，`version >= 9`）：先按既有顺序执行 schema 6/7/8 步骤，再调用与升级相同的 `applyVideoProviderSchema(transaction)`；DDL 单一来源，避免新装与升级分叉（与 `applySpeechSchema` 同构）。
- `validateVideoProviderSchema`：`LIMIT 0` 探测 `upstream.provider`、`video_tasks.provider`、`video_tasks.usage_tokens`；数据域检查两处 `provider` 只含 `minimax|seedance`；`usage_tokens` 允许 NULL 且非负。`validateVideoSchema`（schema 6 契约）与 `validateModelIdentity`（schema 7）、`validateSpeechSchema`（schema 8）保持原样，供 `validateStorage` 按版本逐级调用。
- `modelsRebuilt(from,target)` **保持 5–8 的判定不变**：schema 9 不重建 `models` 表，因此 8→9 不需要关闭外键 pragma；不要把 9 加入 `modelsRebuilt`。
- 既有 `recoverVideoTasks`（`creating → create_unknown`）不变；queued/running 继续由 worker 推进，BLOB 与厂商任务关联保留（AC-9.2）。

### 3.2 与主干 schema 7/8 的兼容边界

- **稳定模型标识（schema 7）不动**：`models.model_id`/`display_name`、`requests.model_id`/`model_display_name` 快照、别名与候选结构全部保持；视频模型新增的厂商约束只读取候选上游的 `provider`，不改变模型 ID 语义。混配拒绝只作用于视频模型的写入与提交，不波及 chat/embeddings/speech 模型。
- **语音与字符账本（schema 8）不动**：`speech_syntheses`、`speech_reconciliations`、`prices/request_prices/charge_entries` 的字符列、`requests.usage_unit/usage_characters` 一律不改写。视频任务仍不产生 token/字符计费条目；schema 9 的三条 `ALTER` 不触及这些表。
- **在途请求名额与计量不动**：`admissions`、`generation_operations`、API Key 在途限额与计费路径不因本项改变；视频提交继续走既有管理面路径（AC-6.3、R11）。
- **旧上游/旧任务默认 MiniMax**：`upstream.provider` 与 `video_tasks.provider` 的列默认值让 schema 1–8 的所有历史行在升级后按 MiniMax 解释；不需要重建服务、重新授权或回填任务（AC-1.1、AC-9.1）。
- **视频与语音互不授予能力**：video kind 经语音/对话/向量入口仍按能力错配拒绝，speech kind 经视频入口仍拒绝（AC-7.3、R11）。

### 3.3 基线核对事实（main `e2993ea`，设计落点依据）

- `internal/relay/upgrade.go`：`validateStorage` 已有 `version >= 6/7/8` 三级探测（`validateVideoSchema`/`validateModelIdentity`/`validateSpeechSchema`）；`upgradeToAt` 已有 `target >= 6/7/8` 三步；`modelsRebuilt` 固定 5–8；`UpgradeConsole`/`UpgradeConsoleAt` 目标 8。
- `internal/relay/store.go`：`InitConsoleAt` 目标 8；`initSchemaAt` 已有 `version >= 6/7/8` 分支；`openLocation` 版本白名单 1–8。
- `internal/relay/backup.go`：备份/恢复两处版本白名单 1–8。
- `cmd/model-relay/main.go`：`deployment-contract` 为 `init_schema=8`、`serve_schemas=[8]`、`upgrade_from=[1..7]`、`backup_schemas=[1..8]`、`restore_schemas=[1..8]`；`serve` 仅接受 `store.Schema == 8`。
- 版本期望还散布在 `internal/relay/{video_test,console_migration_test,console_favorites_test,embeddings_test,location_test,console_usage_identity_test}.go`、`tests/browser/{console.go,console_ui_test.go,migration.go,migration_test.go}` 与 `docs/engineering/sqlite-lifecycle.md`；研发按 §10 风险 10 全仓收敛到 9。
- `internal/relay/video_policy.go` 当前 `videoKindSchema = 6`、输入契约与 `kindCapabilities(kind)` 均为 MiniMax 单厂商；`video_schema.go` 的 `validateVideoSchema` 是 schema 6 契约探针，可原样保留。
- `architecture.json` 已存在且与项目一致：`relay` 覆盖 `internal/relay/*.go`，`console-features` 覆盖 `web/src/features/**`；本项新增文件不越界，无需修改。

## 4. 厂商归属、模型可行性与目录投影

### 4.1 上游配置声明厂商

- `Upstream` API 增加 `provider`；服务编辑/接入增加「视频生成协议」选择（MiniMax / Seedance），`source_kind` 保留其既有含义。
- 创建时省略 `provider` 默认 `minimax`（兼容旧客户端/测试）；修改时省略保持原值；非法值 `invalid_video_provider`。
- schema < 9 时：省略或 `minimax` 照常保存（不写列，保持既有行为）；`seedance` 返回 `storage_schema_required`，不静默丢弃声明。
- 厂商变更视为配置变更：递增 `execution_revision`（使既有核验证据不再适用）并触发既有 `config_revision`/配置变更通知。既有任务保留 `video_tasks.provider`，不受影响。

### 4.2 视频模型可行性（R1、R2、AC-1.4）

在既有模型写入路径（`configuration.go` 的候选校验循环）增加视频模型校验；返回 400 与字段级错误码，零写入：

1. 取每个候选上游的 `provider`；取不到或非法 → `invalid_video_provider`。
2. 一个视频模型的所有候选必须同一厂商；不同 → `mixed_video_providers`。
3. 厂商为 Seedance 时，每个候选 `remote_model` 必须精确等于 `doubao-seedance-2-0-260128`；否则 `invalid_seedance_model`（R2，不允许静默改写）。
4. 允许零候选的既有行为不变（提交时 `route_candidate_required`）。

运行时二次复核（服务端最终边界）：提交前重新解析候选与厂商，混配/Seedance 错模型同样拒绝，不触达供应商。目录侧对历史/手工数据库中的混配模型投影为空厂商，使其不可选（AC-1.4）。

### 4.3 目录投影

`catalog` 为每个条目增加 `provider` 字段（非视频为空串）：

- 视频模型：取「启用候选 + 启用上游 + 有凭据」的 distinct `provider`。恰好一个合法厂商才投影该值；为空或混配投影空串。Seedance 还要求启用候选的 `remote_model` 全为固定模型，否则投影空串。
- 视频页只把 `kind=='video'` 且 `provider` 非空的条目视为可用；不可用模型不进入可选列表，页面显示「待配置/模型不可用」提示（AC-1.3）。
- `kindCapabilities` 按 kind + provider 返回协议：视频 MiniMax → `minimax.video.v2`，Seedance → `seedance.video.v2`；chat/embeddings 不变。
- schema < 9 时目录不查询新列，视频条目 `provider` 为空；视频页由存储版本门提示升级。

## 5. 适配器边界（方舟协议）

### 5.1 接口与构造

保留既有 seam：`videoProvider.Create/Query`、`videoArtifactFetcher.download`。调整构造：

- `videoAdapterFor(upstreamID int64, provider string)`：读取上游 → 解封凭据 → 按 provider 构造 `minimaxVideo` 或新增 `seedanceVideo`。未知 provider 返回明确错误（轮询注解，不伪造状态）。
- 提交：厂商来自候选解析结果，随任务落库并传给适配器。
- 查询/取回：使用 `video_tasks.provider`（任务绑定），不使用上游当前 provider，保证配置变更后旧任务仍按原协议推进。
- 取回下载链接使用两厂商共用的受控下载助手（超时、限长、非空校验）；适配器仍各自拥有创建/查询协议。

`videoQueryResult` 扩展为厂商原始状态 + `UsageSeconds` / `UsageTokens`（二选一由适配器填）。未知原始状态由适配器报错，worker 注解 `last_poll_error` 并保持非终态（AC-5.1）。

### 5.2 方舟 Seedance 2.0 线协议（以需求 §5 与官方公开文档为准）

- 创建：`POST {base}/contents/generations/tasks`，`Authorization: Bearer <token>`。
  - `model` 固定 `doubao-seedance-2-0-260128`。
  - `content`：文本项 `{"type":"text","text":prompt}`；首帧时追加 `{"type":"image_url","image_url":{"url":"data:image/<fmt>;base64,..."},"role":"first_frame"}`（显式角色）。
  - 可选顶层参数：`duration`（整数）、`resolution`（`480p|720p|1080p|4k`）、`ratio`（枚举）、`generate_audio`（布尔）。不发送 MiniMax 的 `response_format`。
  - 响应解析 `id` 作为厂商任务 ID；缺少可解析 ID → 创建结果未知（`create_unknown`），不伪造失败。
- 查询：`GET {base}/contents/generations/tasks/{id}`；状态 `queued|running|succeeded|failed|cancelled|expired`；成功读 `content.video_url`；用量读 `usage.total_tokens`，缺省回退 `usage.completion_tokens`；失败读 `error.code`/`error.message`。
- 产物：`content.video_url` 24 小时有效；成功当拍即下载入 BLOB，失败保持 `succeeded + pending` 并在下一拍重新查询取新链接；带签名链接不入日志、审计或浏览器（R8、REC-6）。
- 查询窗口：普通任务 ID 7 天；适配器把方舟「任务不可查」响应归为既有 `errVideoTaskUnqueryable`，worker 标注 `query_expired=1` 并停止轮询（R7）。

## 6. 厂商化输入契约（设计冻结）

| 输入 | MiniMax（不变） | Seedance 2.0 |
|---|---|---|
| 提示词 | 非空，≤7000 码点 | 非空；页面提示官方建议约 500 汉字/1000 英文词（建议值，不硬拒绝）；服务端传输安全上限 12000 码点（64 KiB JSON 请求体的安全边界），超出 `invalid_prompt` |
| duration | 可选整数 4–15 | 可选整数 4–15；不暴露 `-1`（REC-4） |
| resolution | `480P` / `768P` / `2K` | `480p` / `720p` / `1080p` / `4k` |
| ratio | `W:H` 数字形状（既有） | 枚举 `16:9` / `4:3` / `1:1` / `3:4` / `9:16` / `21:9` / `adaptive` |
| generate_audio | 可选布尔 | 可选布尔 |
| 图片格式 | jpeg/png/webp（魔数嗅探） | 同样只支持 jpeg/png/webp 本地上传；页面明确说明 Ark 的 BMP/TIFF/GIF/HEIC/HEIF 不在本地上传范围（REC-3） |
| 图片大小 | ≤30 MiB，封套 31 MiB | 相同 |
| 图片单边 | 256–5760 px | 300–6000 px |
| 图片宽高比 | 0.4–2.5 | 0.4–2.5 |
| 首帧数量 | 1 | 1，显式 `role=first_frame` |

- 服务端 `validateVideoInput(input, referenced, provider)` 按厂商执行提示词/时长/分辨率/比例/图片复核；上传端点按 `provider` 复核格式/大小/单边/比例。两处使用同一套 profile 常量，避免漂移。
- 首帧上传成功不代表对另一厂商合法：切换厂商后提交时按新厂商复核（R4、AC-1.2）。
- 非法值返回字段级错误码（`invalid_prompt`/`invalid_duration`/`invalid_resolution`/`invalid_ratio`/`invalid_image_reference`/`image_dimensions_invalid`/`image_ratio_invalid`），不落任务、不触达供应商（AC-2.1、AC-3.1）。提交复核时：缺失/跨租户/格式或大小不符 → `invalid_image_reference`；已存宽高违反当前厂商单边边界 → `image_dimensions_invalid`；比例越界 → `image_ratio_invalid`。这使切换厂商后的拒绝能指明具体约束。

### 6.1 图片上传的厂商参数

- `POST /admin/api/video-images` 增加可选查询参数 `provider`，默认 `minimax`；非法值 `invalid_video_provider`。服务端按该厂商的单边边界校验并存储宽高/格式/摘要。
- 既有 MiniMax 旅程不传 `provider`，行为与错误码保持不变；Seedance 旅程传 `provider=seedance`，合法的大图不会被 MiniMax 的 5760 边界误拒（AC-3.1）。
- 提交时仍按最终所选模型的厂商复核已存图片，上传时的边界不是最终结论（R4）。

## 7. 提交、轮询、状态与用量

### 7.1 提交流程变化（其余沿用既有实现）

在既有「先落意图再调厂商」流程中插入厂商解析：

1. 解码、租户范围、授权、引用图片读取（既有）。
2. 解析候选 + 厂商：无可用候选 `route_candidate_required`、混配 `mixed_video_providers`、非法厂商 `invalid_video_provider`、Seedance 远端模型不符 `invalid_seedance_model`，均 400 且零写入。
3. 按厂商校验输入（§6）。
4. 幂等操作、指纹、插入任务（新增 `provider`）、提交事务（既有）。
5. 按厂商构造适配器调用创建；成功 `queued`、明确拒绝 `failed`、不确定 `create_unknown`（既有分类）。
6. 同一操作标识只创建一个厂商任务；重复提交返回同一任务（AC-4.1）。

### 7.2 状态映射（AC-5.1）

| 厂商原始状态 | 产品状态 | 说明 |
|---|---|---|
| `queued` / `running` | 非终态 | 更新 `provider_state`、`polled_at` |
| `succeeded` | `succeeded` | 记录用量；下载产物 |
| `failed` | `failed` | 映射错误码与简体中文纠正方向 |
| `cancelled` | `cancelled` | 忠实映射，无产品错误码 |
| `expired`（仅 Seedance） | `failed` | 固定 `error_code=provider_task_expired`，`provider_state=expired`；终态，due 集合不再轮询 |
| 未知原始状态 | 非终态 | 适配器报错，`last_poll_error` 注解，不伪造终态 |

### 7.3 用量与费用（R6、AC-6.2）

- MiniMax 成功：继续保存 `usage.total_seconds` → `usage_seconds`；无值显示「未知」。
- Seedance 成功：保存 `usage.total_tokens`（缺省 `completion_tokens`）→ `usage_tokens`；无值显示未知；单位固定 token。
- 展示按任务 `provider` 选单位，不换算、不混显；两厂商费用均恒为「未知」，视频任务不产生 token 计费条目或账单变化（复用既有口径）。

### 7.4 方舟错误码映射

适配器把方舟 `error.code` 字符串与 HTTP 状态归一到产品错误码（顺序：先匹配已知 code 子串，再匹配 HTTP 状态，最后 `provider_error`；原始消息脱敏截断 ≤512 字符）：

| 条件 | 产品错误码 | 纠正方向 |
|---|---|---|
| 401 或 code 含 `Authentication` | `provider_auth_failed` | 检查上游凭据 |
| 403/404 或 code 含 `AccessDenied`/`ModelNotFound`/`ModelNotOpen`/`Permission` | `provider_model_unavailable` | 检查账号模型权限/服务配置 |
| 429 或 code 含 `RateLimit`/`Quota` | `provider_rate_limited` | 稍后重试 |
| 402 或 code 含 `Balance`/`Arrears`/`Overdue` | `provider_balance_insufficient` | 联系运营者处理余额 |
| 422 或 code 含 `Content`/`Sensitive`/`Risk` | `video_content_rejected` | 修改提示词/图片后重提 |
| 400 或 code 含 `InvalidParameter` | `provider_invalid_params` | 按提示修正参数 |
| 其它 | `provider_error` | 查看原始原因后纠正重提 |

查询网络错误/5xx 保持最后已知状态并可重试，不写终态（既有 `last_poll_error` 语义）。本地校验错误码与厂商失败码在词典中保持可区分（AC-5.3）。

## 8. 控制台设计（AC-1、AC-3、AC-7、AC-10）

- **厂商选择**：新增「厂商」下拉，选项来自当前可见视频模型的 distinct `provider`（MiniMax、Seedance）；模型下拉只列该厂商可用模型。初始选择保持目录顺序中的第一个模型，因此只有 MiniMax 的租户旅程不变。切换厂商时重置模型为该厂商首个模型，并清空时长/分辨率/宽高比/音频，避免把上一厂商非法值直接发送；提示词与首帧保留，提交时按厂商复核（AC-1.2）。
- **按厂商参数**：分辨率/比例控件按 §6 渲染（MiniMax 三档分辨率 + `W:H` 输入；Seedance 四档小写分辨率 + 比例枚举）。提示词计数与提示、图片约束文案随厂商切换；Seedance 显示建议长度与「Ark 其它格式本地上传不支持」说明。
- **首帧上传**：上传请求携带当前厂商 `provider`；上传后记录宽高，提交前按当前厂商做本地复核；服务端仍是最终边界。
- **列表**：列增加「厂商」；「用量」按 `provider` 显示 `N 秒` / `N token` / 未知；费用恒「未知」。既有非终态轮询逻辑不变。
- **详情**：显示厂商、公共模型、实际远端模型、厂商任务 ID、厂商原始状态、费用未知、带单位用量、`expired` 失败原因与纠正方向、`query_expired`/`last_poll_error`、安全读回/回填（既有）。`provider_task_expired` 映射为「供应商任务超时，可修改后重新提交（新操作标识）」。
- **空态/不可用**：无可用视频模型或厂商未配置时显示「待配置/模型不可用」，不注入演示任务（AC-1.3）；schema < 9 时沿用存储版本提示。
- **错误词典**：新增 `provider_task_expired`、`provider_model_unavailable`、`mixed_video_providers`、`invalid_seedance_model`、`invalid_video_provider`；把 `invalid_prompt`/`invalid_resolution`/`invalid_ratio`/`image_dimensions_invalid` 的文案改为厂商中性表述（保留「图片尺寸无效」等既有可识别子串）。
- **管理端配置**：服务编辑增加「视频生成协议」，服务列表显示厂商；模型编辑对 Seedance 提示远端模型必须是固定值。
- **390px**：新增控件沿用现有响应式布局，浏览器旅程在三视口下执行新增断言（AC-10.3）。

## 9. 受控夹具、旅程与真实核验

### 9.1 Go 受控夹具（`internal/relay`，隔离临时库/临时目录）

- 新增显式标注的方舟协议夹具：创建 `POST /contents/generations/tasks`（断言 Bearer、模型固定、`content` 文本/首帧角色、参数域）、查询 `GET /contents/generations/tasks/{id}`（确定性状态序列、token 用量、失败码、`expired`、不可查窗口）、产物固定字节；创建调用计数用于防重断言。
- MiniMax 夹具与既有断言保留；两者按上游/路径区分，测试进程不接触真实供应商。

### 9.2 浏览器真实 Go 服务旅程（`tests/browser`）

- 同一受控上游同时提供 MiniMax 与方舟路径（方舟使用 `/ark/api/v3` 前缀）；旅程经标准管理 API 创建第二个上游（`provider=seedance`）、Seedance 模型（`doubao-seedance-2-0-260128`）与租户授权。
- 新增断言：厂商切换与适用参数；Seedance 文生视频提交→轮询→成功→预览→下载（字节摘要一致）；首帧图生视频（`role=first_frame`）；创建计数与请求模型固定；重复提交不增加创建计数；刷新查回；`expired` 映射；失败映射与纠正重提；图片边界按厂商区分（例如 5900px 单边对 Seedance 合法、对 MiniMax 拒绝）；模型不可用/空态；费用未知与 token 用量展示；390px 下关键操作可用。
- 既有 MiniMax 两条旅程、三视口断言、`console.mjs` 既有断言不删除、不弱化（AC-9.3、AC-10.3）。
- 测试上游只暴露脱敏事实（创建计数、实际模型、角色），不把提示词/图片/凭据写入报告。

### 9.3 真实方舟核验（单独留证，AC-8）

- `tests/realprovider` 新增独立入口，沿用既有模式构建真实二进制、隔离安装、经管理 API 配置：
  - `PROVIDER_ARK_VIDEO_BASE_URL`（HTTPS 方舟 API 基址，如 `https://ark.cn-beijing.volces.com/api/v3`）
  - `PROVIDER_ARK_VIDEO_TOKEN`
  - `REALPROVIDER_ARK_VIDEO_REPORT`（可选报告路径）
  - 模型不设环境变量，固定 `doubao-seedance-2-0-260128`。
- 有引用时：创建上游 `provider=seedance`、两个 video 模型（同一固定远端模型）、授权，完成一次真实文生视频与一次真实首帧图生视频；记录本地任务 ID、厂商任务 ID、实际模型、厂商原始状态、进度、预览/下载事实、token 用量与费用「未知」；报告脱敏（不含凭据、完整提示词、图片原文、带签名链接）。
- 缺引用、账号无模型权限或调用不可用：Skip/报告明确「真实方舟部分未验证 / Blocked」，列出缺失输入与受支持补齐入口，不用受控结果回填（AC-8.2）。真实核验是独立步骤，不进入 `make verify-change` 的默认组；工作区已提供 Git 忽略的 `test-results/private/ark-seedance.env`，由宿主在受控回归通过后对文生与首帧各执行一次，研发不读出、不复制、不回显凭据。
- 研发交付同场景、同视口的脱敏前后截图（仅 MiniMax 的视频页 → 可选择 Seedance 的视频页）；独立 QA 分别记录受控与真实结果（AC-8.3）。

## 10. 设计引入的验证风险（AC 之外的补充）

1. **schema 9 是视频能力的硬门**：新二进制在 schema 1–8 安装上先返回明确的 `upgrade` 要求（`serve` 只接受恰好 schema 9），视频 API/worker/写入同样以 `storage_schema_required` 拒绝；升级必须先备份。迁移测试必须覆盖 schema 1–8 各受支持版本 → 9 带数据（配置、密钥、模型含稳定标识、授权、语音记录与字符用量、视频任务与产物、旧上游/旧任务默认 MiniMax）与失败保留源数据（AC-9.1）。
2. **方舟错误码/不可查判定的精确值未公开枚举**：映射按 code 子串 + HTTP 状态冻结，受控夹具以固定字符串为契约；真实核验确认前按 `provider_error`/`errVideoTaskUnqueryable` 兜底。若真实返回形态不同，只需调整适配器映射，不影响任务/UI 层。
3. **服务核验探针仍请求 `{url}/models`**：方舟可能不提供 OpenAI 兼容的 `/models`，服务「核验」对 Seedance 上游可能显示失败，但不阻塞视频提交（提交只用创建/查询接口）。不把该探针结果作为视频能力证据。
4. **上传边界与提交边界分属两次校验**：上传按所选厂商拒绝明显越界，切换厂商后靠提交复核；旅程需覆盖「Seedance 合法、MiniMax 拒绝」的同一图片，避免回归成单一全局边界。
5. **前端/后端各持一套厂商常量**：沿用既有模式（服务端为最终边界），以组件测试 + 受控旅程断言两侧取值一致；新增枚举若不一致会以字段级拒绝暴露。
6. **既有组件断言随文案/列变化**：用量列增加单位、详情增加厂商/实际模型、错误词典改为厂商中性表述，需要同步更新 `web/tests/videos.test.tsx` 等断言（保留数值与单位、失败原因等实质断言，不降低覆盖）。
7. **上游 `provider` 变更影响面**：只影响新提交与目录投影，旧任务保留绑定；服务编辑需明确提示该语义，避免管理员误以为会重写历史任务。
8. **Seedance create 响应形态**：公开示例可能返回完整任务对象而非仅 `id`；适配器只提取 `id`，缺 ID 按结果未知处理，避免把已受理任务误判失败。
9. **真实视频生成耗时**：真实核验轮询窗口需显著长于受控夹具；超时按未完成记录，不伪造成功。
10. **迁移目标版本扩散**：schema 期望值散布在 `store.go`/`backup.go`/`upgrade.go`/`cmd/model-relay/main.go`/迁移测试/浏览器夹具与文档中，漏改会使新装/升级/恢复/迁移旅程不一致；以版本白名单与迁移测试统一收敛。人工回退清单之外还有 `internal/relay/console_usage_identity_test.go`（断言 6→8 与 `already_current=8`）等断言，必须全仓检索版本字面量一并更新到 9。
11. **schema 9 不得触发 models 重建**：新增步骤只 ALTER `upstream`/`video_tasks`；若误把 9 加入 `modelsRebuilt` 或重建 `models`，会扩大外键/计数守恒风险并触碰 schema 7/8 的稳定标识与语音列。以契约探针和迁移测试断言 models 行/列不变。
12. **CLI 契约测试不在固定选组内**：当前 `cmd/**` 规则只扩到 `full-quick`，而 `make verify-quick-gates` 不执行 `go test ./cmd/model-relay`。研发需在本地定向运行 CLI 契约测试；固定回归由 `tests/browser` 的生产二进制迁移旅程覆盖同一边界，QA 需分别记录该层级差异。

## 11. 受影响共享组件、接口与旅程

| 位置 | 变更 | 回归保护 |
|---|---|---|
| `internal/relay/video_policy.go` | 厂商解析、厂商化校验、模型可行性、图片 profile | `video_test.go` 扩展；`go-relay` |
| `internal/relay/video_provider.go` | 适配器构造按厂商、Seedance 适配器、共用下载、用量字段 | 适配器契约/失败映射测试 |
| `internal/relay/video_schema.go` | **schema 9** 三条 ALTER、`applyVideoProviderSchema`、`validateVideoProviderSchema`、版本常量组（`videoProviderSchemaLevel = 9`） | 迁移/契约探针测试 |
| `internal/relay/upstream_store.go`（候选已新增） | `upstream` 行的唯一存储归属：schema 8/9 分支读写 `provider`，`upstreamByID`/`upstreamProvider`/插入与更新 | 配置回归；确认无第二处 provider SQL |
| `internal/relay/video_store.go`/`video_api.go` | provider/usage_tokens 读写与投影、上传 provider、提交解析 | 新用例 + 既有视频回归 |
| `internal/relay/video_worker.go` | 任务厂商构造、`expired`、token 用量、失败参数 | 轮询/恢复/超窗测试 |
| `internal/relay/store.go`/`upgrade.go`/`backup.go` | 版本白名单扩到 9、初始化/升级目标 9、8→9 步骤 | 迁移链与备份恢复测试 |
| `internal/relay/configuration.go` | 上游 provider 声明、模型视频候选校验、导入门 schema 9 | 配置/导入回归 |
| `internal/relay/console_api.go` | 目录 provider 投影与能力协议 | catalog/收藏/Playground 回归 |
| `cmd/model-relay/main.go`/`deployment_test.go`/`main_test.go` | `init_schema=9`、`serve_schemas=[9]`、`upgrade_from=[1..8]`、备份/恢复 `[1..9]`、`serve` 与 `/healthz` 的 schema 期望 | CLI 契约；本地 `go test ./cmd/model-relay` |
| `web/src/features/videos.tsx` | 厂商选择、按厂商字段/校验/用量/详情 | `web/tests/videos.test.tsx`、390px 旅程 |
| `web/src/features/editors.tsx`/`services.tsx` | 服务厂商配置与展示 | 组件测试 |
| `web/src/shared/error-codes.ts`；`tests/errorcodes/main.go` | 新码与厂商中性文案；把 `validateVideoInput`、`videoCandidate`/`videoModelWriteGate`（架构返工时由 `validateVideoCandidates` 收敛为单一写入门操作）、`arkCodeFor`/`providerCodeFor` 登记进扫描器，保持 Go↔词典同步 | `tests/errorcodes`、组件测试 |
| `tests/browser/console.go`/`console.mjs`/`migration.go`/`migration_test.go`/`console_ui_test.go` | 方舟受控面、Seedance 旅程、**schema 9** 夹具与生产二进制迁移断言 | `go-tests-browser`、`browser-console-quick`、`node-frontend` |
| `tests/realprovider/realprovider_test.go` | 方舟真实核验入口与报告 | `go-tests-realprovider`（无引用时 Skip），不进私有默认组 |
| `docs/engineering/{console-architecture,sqlite-lifecycle}.md` | 视频厂商、**schema 9** 契约与升级路径 | 文档一致性 |
| `tests/change-rules.json` | 无需新增规则：`internal/relay/**`、`cmd/**`、`web/src/features/**`、`web/tests/**`、`tests/browser/**`、`tests/realprovider/**` 已命中既有组 | 改动落规则内 |

### 11.1 人工回退 22 个冲突文件的处理指引

冲突的根因是原候选基于 `d694e56`（schema 7 目标）而主干已到 schema 8。逐文件按「保留主干 + 追加本设计」处理，不以任一整侧覆盖：

| 冲突文件 | 处理 |
|---|---|
| `cmd/model-relay/main.go`、`deployment_test.go`、`main_test.go` | 保留主干 TTS/语音与命令结构；把版本字面量从 8 改为 9，契约列表按 §3.1；保留 `serve` 恰好目标 schema 的语义 |
| `internal/relay/store.go`、`upgrade.go`、`backup.go` | 保留 schema 7/8 步骤与 `modelsRebuilt` 5–8；新增 9 步骤与目标 9；白名单扩到 9；不重建 models |
| `internal/relay/video_schema.go` | 候选的三条 ALTER 直接复用，改为单一 `applyVideoProviderSchema` 供新装/升级共用；`videoProviderSchemaLevel` 7→9；版本注释与探针改 9 |
| `internal/relay/video_policy.go` | 候选的厂商 profile/`videoCandidate`/目录投影保留；运行时门槛改读 `videoProviderSchemaLevel`（=9） |
| `internal/relay/configuration.go`、`console_api.go` | 候选的上游 provider、视频候选校验、目录投影保留；schema 门槛与导入门改 9；不触碰 speech 分支 |
| `internal/relay/video_test.go`、`console_migration_test.go`、`console_favorites_test.go`、`embeddings_test.go`、`location_test.go` | 保留主干与 TTS 的迁移/守恒断言，目标 schema 改 9；补 schema 1–8→9 与语音/字符/模型标识保留断言；`console_usage_identity_test.go` 同样更新（不在冲突清单） |
| `tests/browser/console.go`、`console.mjs`、`console_ui_test.go`、`migration.go`、`migration_test.go` | 保留 TTS/语音旅程与三视口断言；新增方舟受控面与 Seedance 旅程；schema 断言改 9；既有 MiniMax 断言不删除不弱化 |
| `tests/errorcodes/main.go` | 保留 speech 返回码登记；追加视频校验/厂商映射返回码来源 |
| `tests/realprovider/realprovider_test.go` | 保留 MiniMax 视频与语音真实入口；追加 `TestRealProviderSeedanceVideo`（模型固定、无私有引用 Skip/Blocked） |
| `docs/engineering/sqlite-lifecycle.md` | 把 schema 8 描述前移为基线，追加 schema 9 契约、1–8→9 升级与 `serve` 需 9 |
| `docs/engineering/console-architecture.md`（已在候选侧 staging） | 保留 TTS/语音模块归属，追加视频厂商、`upstream_store.go` 与 schema 9 门槛说明 |

`architecture.json` **无需变更**：新 Go 文件在既有 `relay` 平面模块内，前端在 `console-features` 内且只依赖 shared；四条 review_checks 的职责边界不变。实现完成后以 `make architecture-check` 复核。

## 12. 验收条件落点（供实现/QA 引用）

| AC | 设计落点 |
|---|---|
| AC-1.1 | §3 schema 9 默认 MiniMax、§3.2 主干兼容边界、§4.1 上游 provider、§4.3 目录投影 |
| AC-1.2 | §8 厂商选择与切换、§6 按厂商参数 |
| AC-1.3 | §4.3 可用性投影、§8 空态 |
| AC-1.4 | §4.2 混配拒绝 + 运行时复核 |
| AC-2.1/2.2/2.3 | §5.2 方舟创建/查询、§7.1 提交与回执、§9 夹具断言 |
| AC-3.1/3.2/3.3 | §6 图片 profile、§6.1 上传 provider、§5.2 `first_frame`、§8 详情 |
| AC-4.1/4.2/4.3 | §7.1 幂等、既有 `create_unknown`/读回、§3 `video_tasks.provider` 绑定 |
| AC-5.1/5.2/5.3 | §7.2 状态表、§7.4 错误映射、既有 `provider_state`/注解 |
| AC-6.1/6.2/6.3 | 既有租户/授权复核不变；§7.3 单位与费用未知；计量零改动 |
| AC-7.1/7.2/7.3 | §6 冻结表；§4.3 能力协议；网关 kind 拒绝零改动（回归断言） |
| AC-8.1/8.2/8.3 | §9.3 真实入口、Blocked 口径、脱敏截图 |
| AC-9.1/9.2/9.3 | §3.1 schema 1–8→9 迁移/恢复；§3.2 相邻能力保留；§11.1 冲突处理；§9 旅程与既有断言保留；`make verify-change` + 选测规则 |
| AC-10.1/10.2/10.3 | §9.2 浏览器受控旅程与三视口 |

## 13. 决策记录

| # | 决策 | 备选 | 后果与退出路径 | 状态 |
|---|---|---|---|---|
| D-1 | 厂商声明在上游，schema 9 增 `upstream.provider` | 按 URL 猜测、按模型别名猜测、独立厂商表 | 协议与地址/凭据一一对应；旧上游默认 MiniMax；代价是一次显式存储升级 | 已接受（REC-1 授权内） |
| D-2 | 任务落 `provider` 与 `usage_tokens` | 查询时 join 上游推算 | 旧任务厂商绑定稳定；上游改 protocol 不重写历史；代价是各加一列 | 已接受 |
| D-3 | Seedance 用第二适配器实现 `videoProvider` | 在单适配器内按厂商分支 | 协议隔离、失败映射独立；接口已存在，新增实现是局部改动 | 已接受 |
| D-4 | Seedance 提示词硬上限取 12000 码点 | 无限依赖 64 KiB 请求体、沿用 7000 | 显式传输安全边界，不把官方建议当硬限；页面只做提示 | 已接受（REC-2 内冻结） |
| D-5 | 图片上传按所选厂商校验，提交再复核 | 全局取并集/交集边界 | 满足 AC-3.1 且不误拒 Seedance 合法图；切换厂商后提交兜底 | 已接受 |
| D-6 | `expired` 映射 `failed + provider_task_expired` | 新增独立产品状态 | 不扩状态域，终态停止轮询，UI 词典可解释 | 已接受（REC-5 内冻结） |
| D-7 | 现有服务 `/models` 探针不改 | 为 Seedance 定制探针 | 不扩大范围；探针失败不等于视频不可提交，真实结果由提交/查询证明 | 已接受（含 §10.3 风险） |
| D-8 | 目标 schema 取 9，`serve` 只接受恰好 9 | 允许 schema 6–8 serve 并仅门禁视频；把厂商列放到独立表 | 与主干既有的「serve 恰好当前 schema」契约一致，升级边界清晰；代价是旧安装需先 `upgrade`；不存在第二套存储形态 | 已接受（需求 AC-9.1 授权内） |
| D-9 | schema 9 只 ALTER，不重建 `models` | 借 schema 9 顺手重建以整理列 | 保护 schema 7 稳定标识与 schema 8 语音/字符账本；`modelsRebuilt` 保持 5–8；迁移失败面更小 | 已接受 |

## 14. 交接给研发

- 按本方案实现；在 `implementation.md` 建立 AC-1～AC-10 到持久用例与运行证据的映射（含 **schema 1–8→9 迁移**、两厂商旅程、真实核验 Blocked 状态）。原候选实现可复用，但所有 schema 7 假设必须改为 9，并逐文件按 §11.1 处理 22 个冲突。
- **验证分工**：研发用项目已有局部命令与预装浏览器做定向复验（`go test ./internal/relay -run 'TestVideo'`、`go test ./cmd/model-relay -run 'TestDeployment|TestCLI'`、`make console-test`、`go test ./tests/browser -run ...`、三视口真实服务旅程、`make architecture-check`）；**整条 `make verify-change` 由本 Run 自动化回归节点执行**，研发不反复启动宿主入口。当前 main 的选组：`internal/relay/**` → `go-relay`（共享文件含 `browser-console-quick`；`upgrade/configuration/admin_response` → `go-relay`），`web/src/features/**` → `node-react-components` + `browser-console-one-width`，`web/tests/**` → `node-react-components`，`tests/browser/**` → `go-tests-browser` + `browser-console-quick`/`node-frontend`，`tests/realprovider/**` → `go-tests-realprovider`，`cmd/**` 仅扩到 `full-quick`（见 §10 风险 12）。新增用例进入既有分组，不为本特性新增测试组，不改 `tests/change-rules.json`。
- 交付物包含：受控方舟夹具、Seedance 浏览器旅程、方舟真实核验入口、同场景脱敏前后截图；真实方舟部分在取得私有引用前按 AC-8.2 记「未验证 / Blocked」。
- 真实方舟：私有引用位于工作区 Git 忽略的 `test-results/private/ark-seedance.env`（仅 `PROVIDER_ARK_VIDEO_BASE_URL` / `PROVIDER_ARK_VIDEO_TOKEN`）。受控回归通过后由宿主用现有 `TestRealProviderSeedanceVideo` 对文生与首帧各执行一次，模型固定 `doubao-seedance-2-0-260128`，不重复付费、不读出/回显凭据；失败或权限不足按 AC-8.2 记 Blocked。
- 保留新的脱敏用量状态、下载、错误与费用口径；MiniMax 的独立配置边界保持不变（只有该供应商明确有自己的配置才执行）。
- 完整验收与合并前不关闭 #159 / #90；提交、推送、PR 与 Issue 回写由平台执行。
