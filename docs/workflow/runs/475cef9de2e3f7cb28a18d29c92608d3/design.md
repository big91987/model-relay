# Issue #180 设计方案：支持可恢复进度的长文本后台配音

- Run：`475cef9de2e3f7cb28a18d29c92608d3`；节点 design；执行 4；日期 2026-12-04
- 基线：main `3e84df2115483f09f2402797c82e3713808e70d7`（第 18 项语音合成、第 20 项流式朗读已合入；当前 schema 9）
- 需求：同目录 `requirements.md`（执行 3）。AC-1～AC-11、R1～R12 原样引用，本文不重写验收标准；本文只给落点、契约、状态与失败语义，实际用例编写与执行留给研发。
- 协议依据：MiniMax 公开异步长语音指南 <https://platform.minimax.io/docs/guides/speech-t2a-async>（需求节点已核对；本轮未向 MiniMax 发起真实付费请求）。账号/模型/额度/回执字段仍未验证，属独立证据项。
- 结论：**Ready for Development**。这是既有语音能力上的新增后台路径：不新增公共 `/v1` 协议、不新增进程或存储引擎；schema 9→10 增加两张语音异步表。即时朗读（同步与流式）语义不变，`#/speech` 页新增显式「后台长文本配音」模式。

## 1. 设计结论

1. **D-1 同页显式模式，不按长度自动切换。** `#/speech` 页顶部增加提交方式单选：`即时朗读`（默认，保持既有表单与流式行为）与 `后台长文本配音`（本期仅直接文本）。切换只改变校验口径、提交端点与结果区，不自动提交、不自动切换；超长即时文本只提示「可改用后台长文本」，不触发提交（R1、AC-1、AC-2）。
2. **D-2 先落任务，再触达上游，提交与查询分离。** `POST /admin/api/speech/async-syntheses` 在一个事务内写 `requests`、`speech_async_tasks`、共享受理、价格快照与 Key 级幂等声明并提交；提交成功后、事务外执行一次上游异步提交（客户端断连不取消，独立超时），再以守卫事务落 `task_id`/明确失败/未知。任务在触达上游前即可被列表与详情读到（R3、AC-3）。
3. **D-3 原文默认不落库。** 长文本只在受理请求的内存中用于一次上游提交；不写日志、审计、导出、URL、浏览器存储或 SQLite。任务只保存计数字符、参数、音色标识与哈希指纹。因此不存在「失败后自动重试原文」；失败/未知任务明确提示用户重新输入并以新的操作标识提交（R3、R10）。
4. **D-4 提交结果三分法，未知绝不重发。** 只有「明确确认的 `task_id`」落 `queued`，「明确的业务/HTTP 拒绝」落 `failed`；超时、断连、响应丢失、无法判断的 5xx、缺 `task_id` 的成功响应、以及进程在出站提交与落库之间重启，一律落 `submit_unknown` 并持久化，刷新/重启后仍可见；后台不自动重发，只有用户以新操作标识提交新任务才可能产生第二次上游调用（R5、AC-4）。
5. **D-5 专用有界后台 worker 推进查询与取回。** 新增 `speechAsyncPollWorker`：默认 10 秒节拍（测试可注入），每轮取有界批次，批次内最多 3 个任务并行（网络调用并行、每次 DB 写仍走单连接短事务），每个上游调用独立超时。只处理 `queued/running/fetching`；`submit_unknown` 与终态不轮询；没有到期任务时每轮只做一次索引查询，不建立任何上游连接。任务不占用交互请求并发，提交结束即释放 `admissions.running`（R9、AC-3）。
6. **D-6 结果由产品取回并落库，不暴露供应商链接。** 查询得到成功与 `file_id` 后，调用 `GET /v1/files/retrieve_content` 取得临时下载地址并在同一次流程内下载字节、校验 MP3 结构后写入 `speech_async_tasks.audio` BLOB；供应商链接只在内存中使用，不落库、不出接口。取回失败保留「结果获取中」并按节拍重试；从首次观察到上游成功起超过 9 小时仍未取回，落「结果无法取回」，保留用量与费用（R6、R8、AC-5、AC-6）。
7. **D-7 官方异步协议按公开指南冻结，字段不确定时诚实降级。** 提交 `POST /v1/t2a_async_v2`、按 `task_id` 查询 `GET /v1/query/t2a_async_query_v2`、按 `file_id` 取内容 `GET /v1/files/retrieve_content`。适配器解析 `base_resp`、任务状态字符串、`file_id` 与 `extra_info.usage_characters`；未知状态/缺失 `task_id` 不猜测、不伪造，按临时失败或未知处理（§7）。
8. **D-8 计费沿用字符口径，未知不写 0。** 受理按输入计数字符与快照租户字符费率预留预算；成功且取回字节后按上游 `usage_characters` 写唯一字符计费。已受理在途、成功无回执、已受理后的失败、未知提交与结果无法取回（无回执）保持 `admissions.pending=1`、费用「未知/待确认」；明确提交拒绝释放预留且不写费用。补录沿用既有 `speech_reconciliations` 与「必须有依据、不得手工改库」规则，门槛扩到异步待确认状态（R7、AC-7）。
9. **D-9 模型级能力配置独立成表。** 新增 `speech_async_profiles`（alias 主键、enabled、character_limit、revision）与平台管理端点 `GET/PUT /admin/api/models/{alias}/speech-async`；未建行或 `enabled=0` 的模型不进入后台长文本可选集合，服务端在触达上游前拒绝。上限在开启时必须显式（UI 默认填 100,000），运行期不做隐式回退；公开默认 100,000 只作为表单初值（R1、R2、AC-1）。
10. **D-10 状态与时间真实可恢复。** 任务状态 `submitting / submit_unknown / queued / running / fetching / succeeded / failed / unavailable`；音频过期是产物状态（`audio_state=expired`）而不是成功撤销。记录创建、上游受理、开始合成、上游完成、结果取回、终态时间；页面只展示状态与真实时间/已用时长，不展示伪造百分比（R3、R9、AC-3）。
11. **D-11 证据分离。** 受控异步夹具（显式测试上游）覆盖提交/查询/取文件、延迟、断连、未知、失败、查询暂时失败、链接过期、并发、重启与幂等；真实 MiniMax 异步用授权私有引用单独运行并写脱敏报告，账号/模型不支持时逐项 Blocked；受控结果不冒充真实能力（R11、AC-9）。

## 2. 范围、复用与不变量

| 需求差距 | 设计落点 | 复用/改动 |
|---|---|---|
| 无后台提交与可恢复任务 | §4 提交/列表/详情/音频端点 + §5 schema 10 + §6 worker | 新增；复用共享受理、幂等、租户可见性、日志与保留 |
| 无模型级长文本开关/上限 | §3 `speech_async_profiles` + 配置端点 + 模型页编辑器 | 复用模型行操作与审计；不改 `models` 表 |
| 无异步厂商协议 | §7 `t2a_async_v2` / `t2a_async_query_v2` / `files/retrieve_content` | 新增适配器，沿用 `minimaxSpeech` 构造点与出站策略 |
| 输入上限/计数口径不同 | §3.3 计数字符规则（汉字 2、其他 1） | 新增规则；即时模式 10,000 码位不变 |
| 长文本超出 64 KiB 请求体 | §4.2 端点专用 JSON 读取上限 | `jsonInput` 增加限额变体，默认行为不变 |
| 未知费用/补录 | §8 投影与补录 | 扩展 `speech_reconciliations` 使用方与 UI 条件 |
| 日志页只认 `speech_syntheses` | §8.3 账本 enrichment 分支 | 扩展 `enrichSpeechRows` 与详情音频路径 |
| 重启恢复 | §5.3 启动恢复顺序 | 复用现有 sweep/recover 顺序，新增异步恢复步骤 |

已确认复用、本次不重做：租户/角色/Key 生命周期/开发者指派、双层模型授权、`kind=speech` 能力元数据、系统音色查询与缓存、确定性候选、字符单价与整数微美元、共享受理（calls/RPM/并发/预算）、`generation_operations` 幂等、请求日志/导出/用量/账单、24 小时保留与启动/周期清理、错误码词典机制、React 控制台骨架与 390px 导航、`architecture.json` 模块声明。即时/流式朗读、chat/SSE、embeddings、视频任务不改变语义。

## 3. 信息架构与模型配置

### 3.1 `#/speech` 页面

- 顶部 `fieldset` + 原生 radio（`name="speech-mode"`）：`即时朗读（同步/流式）` 与 `后台长文本配音`。默认「即时朗读」，保留既有表单、按钮与结果区。
- 两种模式共享：Key、语音模型、系统音色、语速/音量/音调、文本输入。模式切换只切换：字符计数口径与上限、提交端点、结果区（即时为朗读/流式卡，后台为任务卡+任务列表）。切换时重新过滤可选模型；若当前模型在新模式下不可用则改选首个可用模型并重查音色，同时停止即时播放并清空上一模式的结果，但不自动提交，也不删除已存在的后台任务。
- 后台模式在文本下方显示「输入方式：直接文本」「已用 N / 上限 M 计数字符（汉字计 2，其他字符计 1）」；服务端是最终边界。超限时文本下方持续显示可读警告；提交按钮保持可用，点击只做本地拒绝并保留输入、不发请求，绝不截断、自动分段或改写文本。
- 后台任务列表在表单下方：时间、模型、音色、计数字符、状态、费用、用量、详情。仅在存在非终态行时每 10 秒轮询（与视频页一致）；无数据时显示真实空态。
- 详情使用既有原生 `<dialog>` 抽屉：请求标识、上游任务标识（仅详情）、状态、模型、音色、计数字符与生效上限、参数摘要、字符用量/费用/费用来源、创建/受理/开始合成/完成/取回/保留至时间、最近查询异常、失败原因与纠正方向；`succeeded` 且音频可读时提供试听与下载；提供「在调用日志中核对」（带 `request_id` 筛选跳转 `#/records`）。失败/未知/不可取回的详情明确提示：原文不保存，重新生成需重新输入文本并以新的操作标识提交（页面重填操作标识，不自动重试）。

- 390px：radio 纵向排列，任务表放入 `role="region" aria-label` 的横向滚动容器（沿用视频页模式），详情对话框沿用既有滚动锁与焦点处理；关键控件有可聚焦标签。
- 切换租户/Key/模型：沿用现有 epoch 失效，清空任务列表、详情、表单结果与迟到的轮询响应；后台任务本身不因切换或离开页面被取消。
- 数据属性供旅程与组件测试使用：`data-speech-mode`、`data-speech-async-char-count`、`data-speech-async-limit`、`data-speech-async-submit`、`data-speech-async-task` / `data-speech-async-task-id`、`data-speech-async-state`、`data-speech-async-audio`、`data-speech-async-detail`。

### 3.2 模型级配置

- 表 `speech_async_profiles(alias TEXT PRIMARY KEY REFERENCES models(alias), enabled INTEGER NOT NULL CHECK(enabled IN(0,1)), character_limit INTEGER NOT NULL CHECK(character_limit BETWEEN 1 AND 1000000), revision INTEGER NOT NULL DEFAULT 1, updated_at TEXT NOT NULL, updated_by TEXT NOT NULL REFERENCES users(id))`。
- `GET /admin/api/models/{alias}/speech-async`（平台管理员）返回 `{alias, kind, enabled, character_limit, revision}`；无行时返回 `enabled=false, character_limit=null, revision=0`。`PUT` 要求 `enabled`；`enabled=true` 时 `character_limit` 必填（1–1,000,000），`enabled=false` 时保留旧上限；已有行要求 `expected_revision`，冲突 409 `configuration_conflict`。仅 `kind=speech` 的模型可写，其它 400 `model_not_speech`；写成功记 `auditIdentity(..., "model.speech_async", alias)`。
- 读取规则：无行或 `enabled=0` → 不可用；`character_limit` 永远取存储值，服务端运行期不做隐式默认。公开的 100,000 只作为编辑表单初值，并提示「以当前账号/模型的正式限制与回执为准，超限由厂商拒绝时不截断」。
- 模型页对 `kind=speech` 行增加「长文本配置」操作：先读配置再打开编辑器（启用/停用、上限），沿用 `editorAction` 的依赖读取失败提示与 `expected_revision` 冲突处理。配置端点同样以 schema 10 为门槛，低版本返回 `410 storage_schema_required`。
- 目录投影：`GET /admin/api/catalog` 对 `kind=speech` 增加 `async_speech_enabled`（bool）与 `async_speech_character_limit`（number|null），非语音模型为 `false/null`。页面只把 `enabled && limit != null` 的已授权语音模型列为后台可选；未配置模型显示真实空态与管理员操作指引，不注入演示任务。

### 3.3 计数字符规则

- 唯一服务端规则 `speechAsyncCharacterCount(text)`：逐 Unicode 码点，`unicode.Is(unicode.Han, r)` 计 2，其余计 1；前后空白沿用 `strings.TrimSpace` 后计数（与即时模式一致）。空文本 0。组合字符按码点分别计数（不按字素簇），与既有语音规则同一判定方式。
- 浏览器镜像 `speechCountedCharacters(text)`（`web/src/shared/format.ts`）使用同一 Han 范围并标注「仅展示，服务端权威」。两侧用同一组边界语料各自测试（ASCII、汉字、50,000/50,001 汉字、emoji、astral、组合字符、零宽字符），防口径漂移。
- 即时模式继续使用 `speechCharacterCount`（码位）与 10,000 上限，不改成计数字符。

## 4. 接口契约（管理面，`/admin/api/speech/` 下，不占 `server.mu`）

### 4.1 路由

| 方法与路径 | 用途 | 成功 | 主要失败 |
|---|---|---|---|
| `POST /async-syntheses?tenant=`，头 `Idempotency-Key`、`X-Console-Key-ID` | 受理并提交一次异步任务 | `200` 任务投影（提交结算后的状态；并发重复提交可能读到 `submitting`） | 见 §4.3 |
| `GET /async-syntheses?tenant=&limit=&cursor=` | 任务列表（紧凑行，无参数详情、无 BLOB） | `200 {data, next_cursor}` | 400 `invalid_cursor`；不可见 404 |
| `GET /async-syntheses/{id}` | 任务详情 | `200` 投影 | 不可见/不存在统一 404 `not_found` |
| `GET /async-syntheses/{id}/audio`（`?download=1`） | 试听/下载产品保存的 MP3 | `200 audio/mpeg`，`Cache-Control: no-store` | 410 `speech_audio_expired`；409 `speech_audio_unavailable`；不可见 404 |
| `GET/PUT /admin/api/models/{alias}/speech-async` | 能力配置 | 见 §3.2 | 403/404/409/400 |
| 既有 `GET /speech/voices` | 后台模式复用系统音色查询 | 不变 | 不变 |

- 全部异步端点要求 schema ≥ 10，否则 `410 storage_schema_required`（与语音/视频相同）。平台管理员可省略 `tenant` 做跨租户列表；租户成员必须带本租户，他租户统一 `404 not_found`。
- 提交请求体：`{alias, voice_id, input_mode:"text", text, speed?, vol?, pitch?}`。`input_mode` 缺失或非 `text` → 400 `speech_async_input_mode_unsupported`（本期只承诺直接文本）。
- 列表游标按插入序（rowid）降序，`limit` 1–100，默认 50；列表不返回 `operation`、`provider_task_id`、`params`、`provider_message`、`last_poll_error`，详情返回完整投影。

### 4.2 请求体边界

- 现有 `jsonInput` 的 64 KiB 上限不足以容纳 100,000 计数字符长文本（汉字约 150 KB UTF-8）。新增 `jsonInputLimit(writer, request, target, maxBytes, readDeadline)`；`jsonInput` 保持 64 KiB / 10s 调用它，异步提交用 8 MiB / 30s。超限映射 `413 invalid_request`（JSON），不得静默截断。默认路径行为不变，属于受影响的共享传输组件。

### 4.3 任务投影与错误

- 投影字段：`request_id, state, error_code, alias, voice_id, voice_name, input_mode, text_characters, character_limit, params, usage_characters, confirmed_characters, fee_status, fee_source, cost_micro_usd, fee_micro_usd, audio_state, audio_format, audio_bytes, retained_until, created_at, submitted_at, provider_started_at, provider_completed_at, results_fetched_at, state_changed_at`；详情另含 `provider_task_id, provider_state, provider_message, last_poll_error, operation, fetch_deadline`。不含文本、上游地址、凭据、供应商下载链接或原始响应体。
- 新增产品码：`speech_async_disabled`（409）、`speech_async_too_long`（400）、`speech_async_input_mode_unsupported`（400）、`speech_async_submit_unknown`（任务/请求诊断码）、`provider_result_unavailable`（终态结果不可取回）、`provider_result_missing`（截止时仍无可用文件）。全部登记 `web/src/shared/error-codes.ts`。音频不可用/过期复用既有 `speech_audio_unavailable`（409）与 `speech_audio_expired`（410），文案与语义一致；跨租户与不存在统一 `not_found`。
- 上游失败码沿用 `speechProviderCode`/`speechHTTPCode` 的既有映射；新增查询/取回专用分类见 §7。
- 超限响应只返回码；页面以本地同规则计数 + 目录上限显示「当前 N / 上限 M，请缩短或手动分段后重新提交」，并保留输入。若两侧计数分歧，服务端拒绝为最终结果。

### 4.4 幂等与并发

- 复用 `generation_operations`（Key + 操作标识，指纹命名空间 `speech.async:`，包含 alias、voice_id、文本摘要、规范化参数；不含可变的模型配置）。同一 Key + 操作标识 + 相同输入：返回既有任务投影，不再触达上游；输入不同：409 `idempotency_conflict`。并发双击由事务内主键竞争收敛为一个任务，败者回读既有任务。
- 页面沿用视频页的 `submitted {operation, fingerprint}`：内容不变重复点击复用同一操作标识；内容变化即新标识。提交响应丢失（网络错误）时提示「先刷新任务列表确认是否已创建；不要直接重复提交」，不做自动重试；同一页面再次点击仍复用同一标识。
- 成功后保留期内重放返回同一任务与音频；保留期外返回同一任务、`audio_state=expired`，不新建上游调用、不新增费用。异步任务无取消/撤销端点：查询不是撤销，产品不承诺停止上游生成。

## 5. 存储与 schema 10

### 5.1 迁移

- 新级别 `speechAsyncSchemaLevel = 10`；`currentSchema` 改为 10；`Open`/备份/恢复的版本白名单加 10；`serve` 的 schema 门槛改为「必须等于当前 schema」（实现时用共享常量，不再硬编码 9）。
- 单一步骤 `applySpeechAsyncSchema`（`speech_async_schema.go`）：纯 `CREATE TABLE`/`CREATE INDEX` + 结构/域探针，不重建 `models`，因此 `modelsRebuilt` 不变。新装路径与 `upgrade.go` 的 9→10 步骤都只调用该入口。升级仍先备份、单事务、失败保留源数据；`backup`/`restore` 接受含 10 的归档。
- 文档同步：`docs/engineering/sqlite-lifecycle.md`（schema 10、六命令与恢复顺序）、`docs/engineering/console-architecture.md` §7。

### 5.2 表

```sql
CREATE TABLE speech_async_profiles(
  alias TEXT PRIMARY KEY REFERENCES models(alias),
  enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),
  character_limit INTEGER NOT NULL CHECK(character_limit BETWEEN 1 AND 1000000),
  revision INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL,
  updated_by TEXT NOT NULL REFERENCES users(id));

CREATE TABLE speech_async_tasks(
  request_id TEXT PRIMARY KEY REFERENCES requests(id),
  tenant_id TEXT NOT NULL REFERENCES tenants(id),
  created_by TEXT NOT NULL REFERENCES users(id),
  alias TEXT NOT NULL,
  upstream_id INTEGER NOT NULL REFERENCES upstream(id),
  provider_model TEXT NOT NULL DEFAULT '',
  voice_id TEXT NOT NULL,
  voice_name TEXT NOT NULL DEFAULT '',
  params TEXT NOT NULL,
  input_mode TEXT NOT NULL DEFAULT 'text' CHECK(input_mode IN('text')),
  text_characters INTEGER NOT NULL,
  character_limit INTEGER NOT NULL,
  operation TEXT NOT NULL DEFAULT '',
  provider_task_id TEXT NOT NULL DEFAULT '',
  state TEXT NOT NULL CHECK(state IN('submitting','submit_unknown','queued','running','fetching','succeeded','failed','unavailable')),
  error_code TEXT NOT NULL DEFAULT '',
  provider_state TEXT NOT NULL DEFAULT '',
  provider_message TEXT NOT NULL DEFAULT '',
  provider_trace_id TEXT NOT NULL DEFAULT '',
  file_id TEXT NOT NULL DEFAULT '',
  usage_characters INTEGER,
  poll_failures INTEGER NOT NULL DEFAULT 0,
  audio_state TEXT NOT NULL DEFAULT 'none' CHECK(audio_state IN('none','ready','expired')),
  audio_format TEXT NOT NULL DEFAULT 'mp3',
  audio_bytes INTEGER NOT NULL DEFAULT 0,
  audio_sha256 TEXT NOT NULL DEFAULT '',
  audio BLOB,
  last_poll_error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  submitted_at TEXT,
  provider_started_at TEXT,
  provider_completed_at TEXT,
  fetch_deadline TEXT,
  results_fetched_at TEXT,
  state_changed_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  polled_at TEXT,
  retained_until TEXT);
CREATE INDEX speech_async_tasks_tenant ON speech_async_tasks(tenant_id,created_at);
CREATE INDEX speech_async_tasks_due ON speech_async_tasks(polled_at) WHERE state IN('queued','running','fetching');
CREATE INDEX speech_async_tasks_retention ON speech_async_tasks(retained_until) WHERE audio_state='ready';
```

- 所有列表/详情/导出投影不选择 `audio` 列；只有音频端点读取 BLOB。音频字节存于 0600 的 SQLite 文件内，不额外落盘。
- 任务按 `upstream_id` 绑定受理时选定的上游；查询与取文件只用该 ID（凭据轮换沿用当前行，候选不重选）。`provider_model` 只作诊断，不用于查询路由。模型/Key/租户的启停只约束新提交；已受理任务按原任务继续查询与取回，但列表/详情/音频读取仍按当前租户角色与账本可见性校验（被移出租户的用户立即失去读取权）。
- 原文不落库；`text_characters`、`character_limit` 为受理时快照，供详情与证据使用。

### 5.3 启动恢复与清理

- 恢复顺序：既有 `requests state='started' → process_interrupted` 扫描 → `recoverConsole`（释放 `running=1` 的受理）→ `recoverVideoTasks` → 新增 `recoverSpeechAsyncTasks`。最后一步在一个事务内：`submitting` 且无 `provider_task_id` 的任务 → `submit_unknown`；对应 `requests.state='submit_unknown'`、`error_code='speech_async_submit_unknown'`、`attempts_complete=1`；对应 `admissions` 置 `running=0, fee_reserved=0, pending=1`（覆盖 `recoverConsole` 可能写下的 0，未知费用绝不落成已确认零）。`queued/running/fetching` 保持原状，worker 继续按原 `task_id` 查询；不重置 `polled_at`。
- 既有 `cleanupSpeechAudio` 每轮同时调用 `expireSpeechAudio` 与 `expireSpeechAsyncAudio`：`audio_state='ready'` 且 `retained_until` 到期 → 清空 BLOB、置 `expired`，不触碰 requests/费用/受理；幂等，启动先跑一轮。读时到期同样立即置 `expired`。
- 保留期从 `results_fetched_at`（产品确认成功）起算，沿用 `--speech-retention`（默认 24 小时）；慢任务在上游侧的完成时间不影响保留起算。

## 6. 任务状态机与后台队列

### 6.1 状态与终态

| 任务状态 | 触发 | 用户可见文案 | 是否轮询 |
|---|---|---|---|
| `submitting` | 受理事务已提交，上游提交调用进行中 | 提交中 | 否（请求内完成） |
| `submit_unknown` | 超时/断连/响应丢失/缺 `task_id`/提交窗口内重启 | 提交结果未知（可能已受理、可能已产生费用；未自动重试） | 否（终态） |
| `queued` | 上游明确返回 `task_id`；查询报告排队 | 已受理/排队中 | 是 |
| `running` | 查询报告合成中 | 合成中 | 是 |
| `fetching` | 查询报告成功（可能尚无 `file_id`） | 结果获取中 | 是 |
| `succeeded` | 字节已取回、MP3 结构通过、BLOB 已落库 | 成功 | 否 |
| `failed` | 明确提交拒绝或上游任务明确失败/过期 | 失败（附原因与纠正方向） | 否 |
| `unavailable` | 成功但截止前无法取回或文件过期 | 结果无法取回（保留用量/费用元数据） | 否 |

- 音频过期不改变任务/请求终态：`succeeded` + `audio_state=expired`，页面文案「音频已过期，请重新生成」，账本元数据保留。
- `requests.state` 映射：`submitting` → `started`；`queued/running/fetching` → `accepted`；终态 → `success` / `upstream_failed` / `submit_unknown` / `result_unavailable`。`requests.error_code` 保存产品码，`duration_ms` 在终态写「受理→终态」实际时长。新增请求状态在 `web/src/shared/format.ts` 的 `calls` 表登记（`accepted: 后台合成中`、`submit_unknown: 提交结果未知`、`result_unavailable: 结果无法取回`）。
- 每个任务同一时刻至多一个查询/取回流程：worker 的到期集合按任务去重，批次内每个任务只出现一次；所有状态迁移使用 `WHERE state IN (...)` 守卫并检查影响行数，败者不写。

### 6.2 提交结算（一次，守卫式）

在一个事务内按分类写：
- 确认接受：任务 `submitting → queued`（写 `provider_task_id`、`submitted_at`、`state_changed_at`、`polled_at=now`，清 `last_poll_error`）；请求 `started → accepted`；受理 `running=0`，保留 `fee_reserved`（保守预算占用到终态），并置 `pending=1`（在途费用尚未取得回执；即使租户字符费率为 0，也不会被 `feeStatus` 误判为已确认）。
- 明确拒绝：任务 `failed` + 产品码/短消息；请求 `upstream_failed`、`duration_ms`、`attempts_complete=1`；受理 `running=0, fee_reserved=0, pending=0`（明确未受理，不产生费用）。
- 未知：任务 `submit_unknown`（消息为分类原因，不含原始响应）；请求 `submit_unknown`；受理 `running=0, fee_reserved=0, pending=1`。
- 守卫条件 `WHERE state='submitting'`；影响 0 行说明恢复或其它路径已结算，直接回读投影，不重复写。

### 6.3 Worker

- `speechAsyncPollWorker`（`speech_async_worker.go`）作为 `speechRuntime.async` 的唯一生命周期所有者（cadence、派生取消、WaitGroup、启停契约与 `videoPollWorker` 同构）；`Config.SpeechAsyncPollInterval` 仅供测试；`cmd/model-relay/main.go` 在语音 worker 旁启动并以 `defer` 停止，任何返回路径先于 store 关闭解开。
- 每轮：检查 schema ≥ 10 与 ctx；先 `advanceClock` 再取 `Store.now()`（与视频轮询同一高水位纪律，注入时钟可驱动 `polled_at`、截止与过期判定）；取到期批次（`state IN('queued','running','fetching')` 且 `polled_at` 为空或早于 `now - cadence`，按 `polled_at` 升序，批量 20）；用至多 3 个 goroutine 并行处理，等待整批结束后再等下一 tick，避免重入。每个任务的上游调用有独立超时（查询 20s、取内容 20s、下载 60s），网络阶段不持有 DB 事务。
- 查询流程：`queued/running` → `QueryAsync`。临时失败（网络/超时/5xx/响应异常）只写 `last_poll_error`、增加 `poll_failures`，并按 `polled_at = now + min(cadence·2^poll_failures, 5m)` 退避（把 `polled_at` 当“下次可尝试时间”，到期集合沿用同一列），保持最后已知状态；成功后清零。等待页显示「查询暂时失败，稍后自动重试」。持续失败不自动转失败，也不清空任务；退避上限 5 分钟，避免上游长期不可用时高频重试，也不永久放弃。
- 成功流程：查询成功 → `fetching`（首次写 `provider_completed_at`、`fetch_deadline = now + 9h`、`file_id` 与已知用量，清错误）；同轮若已有 `file_id` 立即 `retrieve_content` + 下载 + 校验 + 落库；失败则保留 `fetching`、记录原因、等下一轮。`fetching` 且无 `file_id` 时每轮重新查询获取文件标识，直到截止。
- 截止：`now >= fetch_deadline` 仍未取回 → `unavailable`、`error_code=provider_result_unavailable`（或 `provider_result_missing`），写已知用量与费用（有回执则计费；无回执 pending=1）。
- 失败流程：查询明确 `Failed` → `failed`（`providerCodeFor` 映射；已受理，`pending=1` 保持未知费用）；明确过期/不存在 → `failed` + `provider_task_expired`。
- 每个任务的阶段时间（受理、开始合成、上游完成、取回、终态）写入任务行；页面与证据按真实时间展示已用时长，不计算百分比。

## 7. MiniMax 异步适配器

### 7.1 Seam 与构造

- 在 `speech_async_provider.go` 定义 `speechAsyncProvider`：`Submit(ctx, input) (taskID, trace string, err)`、`Query(ctx, taskID) (speechAsyncQuery, err)`、`Retrieve(ctx, fileID) ([]byte, err)`。`minimaxSpeech` 增加实现，构造仍走 `speechAdapterFor(upstreamID)`：同一上游行、同一解封凭据、同一受控 `http.Client`（不关闭出站策略、不加自定义 IP）。查询与取文件只用任务保存的 `upstream_id`。

### 7.2 Wire

- 提交 `POST {base}/t2a_async_v2`：`model`、`text`、`voice_setting{voice_id,speed,vol,pitch}`、`audio_setting{format:"mp3",sample_rate:32000,bitrate:128000,channel:1}`；Bearer/User-Agent 与既有适配器一致；本轮只发已核对字段，不添加未验证参数。响应必须是 2xx + 业务 `base_resp.status_code=0` + 非空 `task_id` 才是确认受理。
- 查询 `GET {base}/query/t2a_async_query_v2?task_id=...`：解析 `base_resp`、状态字符串（大小写不敏感；`Processing` → 合成中、`Success` → 成功、`Failed` → 失败、`Expired` → 过期）、`file_id`、`extra_info.usage_characters`、`trace_id`。未知状态码/缺失状态 → typed `provider_response_invalid`，按临时失败处理（保持状态、记录诊断），不猜测映射。
- 取内容 `GET {base}/files/retrieve_content?file_id=...`：解析下载地址（`file.download_url` 或 `download_url`，实现以公开指南与实际回执为准），只接受 https；随后用同一受控 client 下载（禁用重定向跟随或显式拒绝跨主机重定向按现有出站策略），`Content-Length`/读取上限 20 MiB，校验 MP3 结构（`speechMP3`）后返回字节。下载地址只在内存中使用，不写库、不进错误、不进日志。

### 7.3 失败分类（只影响本次选择，不猜测上游事实）

| 场景 | 分类 | 结果 |
|---|---|---|
| 提交 2xx + `base_resp=0` + `task_id` | 接受 | `queued` |
| 提交 2xx 但无 `task_id` / 无法解析 | 未知（`provider_response_invalid`） | `submit_unknown` |
| 提交 4xx 且业务明确拒绝（鉴权/余额/限流/内容/参数/超长） | 明确拒绝 | `failed`，`pending=0` |
| 提交 5xx / 超时 / 连接中断 / 响应读取失败 / 上下文取消 | 未知 | `submit_unknown`，`pending=1` |
| 查询传输失败 / 5xx / 超时 / 非法响应 | 临时失败 | 保持状态，记录 `last_poll_error` |
| 查询明确任务不存在/过期 | 终态失败 | `failed` + `provider_task_expired` |
| 取内容/下载失败 | 临时失败 | 保持 `fetching`，截止前重试 |
| 取内容明确文件过期/不可用 | 终态不可取回 | `unavailable` + `provider_result_unavailable` |

- 提交上下文使用 `context.WithoutCancel(request.Context())` + 30s 超时：客户端断开不决定提交结果，服务端按上游真实结论落库，刷新后可见。
- 查询/取回不重试消息投递，只按节拍重新观察；不把查询当撤销或幂等担保。
- 若提交回执明确为文本超限（厂商更严格限制），优先映射为 `speech_async_too_long` 并提示修改输入，不截断、不自动重试；映射以真实回执为准，未确认的业务码保持通用 `provider_invalid_params`，不臆造。

## 8. 计费、日志与未知/补录

### 8.1 受理与结算

- 受理事务（`speech_async_store.go` 的操作级原子步骤）：授权链与 `kind=speech`、模型异步配置、字符价格（沿用 `speechPriceFor`）、输入校验与计数字符、字符速率快照、`requests`/任务行、`admitCharacterReservation`（以输入计数字符预留预算）、`claimGenerationOperation`。处理顺序与既有语音一致：配置/授权/定价/校验先于任何上游调用。
- 成功取回：一次性事务完成 任务 → `succeeded`、BLOB/哈希/字节数/格式、`usage_characters`（上游回执）、`retained_until`、`results_fetched_at`、请求 → `success`、`usage_unit='characters'`、`usage_characters`、`duration_ms`、`successful_upstream_id`、`committed_at`、`attempts_complete=1`；有回执时按快照费率写唯一 `charge_entries`（`characters`、`reason='speech_async'`、`evidence='provider_usage_characters'`），受理 `running=0, fee_reserved=0, pending=0`；无回执则不写计费、`pending=1`。受理接受后在途期间保持 `pending=1` 与 `fee_reserved`，终态再按回执落定。
- 失败/未知/不可取回：不写成功费用。已受理后的失败与未知保持 `pending=1`；明确提交拒绝 `pending=0`；不可取回但有上游用量时按实际用量写计费（供应商已完成合成），无用量保持 `pending=1`。
- 计费周期取受理时的 `admissions.period`，与既有语音/账单一致；跨月长任务不改变账期归属。token 列为不适用，字符不进入 token 字段。

### 8.2 费用来源与投影

- `fee_source` 由「是否存在计费条目 + 受理 pending」单一推导：有 `charge_entries.reason='speech_async'` → `provider_receipt`；`reason='speech_async_reconciliation'` → `reconciliation`；无条目且 `pending=1` → `unknown`；无条目且 `pending=0` → `not_charged`。`fee_status` 继续调用 `ledger_export.go` 的 `feeStatus`，不复制规则。
- `requests.usage_characters` 只写上游回执或运营补录值；在途/未知为 NULL。已知金额按既有 `speechChargeAmountsFor`（整数微美元）计算，页面/日志/导出/用量/账单同一请求标识与同一金额。

### 8.3 补录与调用日志

- 补录沿用 `POST /admin/api/speech/syntheses/{id}/reconciliation` 与 `speech_reconciliations`：处理器按请求识别能力（存在 `speech_async_tasks` 行即异步），更新对应任务的 `usage_characters`；门槛从 `{success, stopped, upstream_failed}` 扩到并包含 `{submit_unknown, result_unavailable}` 且 `pending>0`，仍要求 `reason`/`evidence`/`expected_revision`、已出账期拒绝。只有平台管理员可调用。
- `enrichSpeechRows`（`speech_store.go`）扩展：对 `requests.usage_unit='characters'` 的异步行，从 `speech_async_tasks` 补充 `voice_id/voice_name/audio_state/retained_until/text_characters/confirmed_characters` 与 `audio_path="speech/async-syntheses/{id}/audio"`；既有语音行行为不变。导出列契约不新增、不改变语义。
- 控制台请求详情：字符类请求若带 `audio_path` 用它试听/下载；补录动作条件改为 `pending>0 && usage==null`（当前为 `state==='success' && usage==null`），使未知提交与不可取回可补录。

## 9. 结果取回、保留、下载与隔离

- 只有字节落库且 MP3 结构通过才 `succeeded`；供应商 9 小时链接只是取回手段，不是产品保留期。未取回前页面显示「结果获取中」，截止后显示「结果无法取回」，绝不伪造成功。
- 音频端点先经 `speechVisibleTenant` 复用账本可见性（租户/角色/请求可见性），再做 `retained_until` 读时判断；过期立即置 `expired` 并返回 410 JSON；非 ready 返回 409。他租户/无权统一 404，不泄漏字节、任务存在性或费用；探测不触发上游调用。
- 试听与下载读同一 BLOB；下载文件名 `<sanitized alias>-<id8>.mp3`，`audio/mpeg`，`no-store`；重复试听/下载不触达上游、不新增费用。平台管理员跨租户查看沿用其平台范围，不扩大所选 Key 的模型/额度/数据归属。
- 清理只删过期 BLOB，不改账务；重启后未过期音频仍可读；权限由安装文件 0600 继承，不新建宽权限文件。

## 10. 前端实现落点

- `web/src/features/speech.tsx`：模式状态与共享输入；后台面板拆为 `web/src/features/speech-async.tsx`（表单、计数、提交、任务列表、详情、轮询、清理），仅依赖 `console-shared`。
- 状态机：`idle → counting/invalid → submitting → submitted（列表可见）`；列表轮询与详情手动刷新；提交失败按 §4.4 提示先确认列表，不自动重试。离开页面不取消任务；仅清理计时器与详情状态。多标签页各自持有内存中的操作标识、各自轮询，不共享状态；同一标识的并发由服务端幂等收敛，重复的用户意图才产生新标识。
- 组件测试（`web/tests/speech-async.test.tsx` + 既有 `speech.test.tsx`）：模式切换不自动提交、计数边界（100,000/100,001、汉字 50,000/50,001、emoji）、超限保留输入、双点一次 POST、网络错误后的提示与列表确认、任务状态/费用未知/过期文案、详情下载字节、切租户清理与迟到响应丢弃、390px 表格可滚动。
- 模型页与编辑器（`models.tsx`、`editors.tsx`）：语音行「长文本配置」、读取失败提示、revision 冲突、审计由服务端负责。

## 11. 验证设计（用例与执行留给研发，独立 QA 复核）

### 11.1 受控 Relay 用例（`internal/relay/speech_async_test.go` 等，归入既有 `go-relay`）

- 受控上游（显式测试夹具）实现三个协议端点：提交（接受、缺 `task_id`、延迟、断连、4xx 业务拒绝、5xx、超时）、查询（脚本化状态序列、失败/过期、临时 5xx/断连）、取内容与下载（成功、失败 N 次后成功、文件过期、截断/非 MP3），并记录提交/查询/取回命中计数。
- 覆盖：提交只命中一次；`submit_unknown` 不重发；重启后按原 `task_id` 继续查询、提交计数仍为 1；查询临时失败保留最后状态；取回重试与注入时钟的 9 小时截止；并发双击一任务一提交；不同输入复用标识 409；成功/失败/未知/不可取回的计费行数与金额；补录；跨租户任务/详情/音频/日志全拒绝；24 小时保留、重启、清理与 0600；schema 10 新装/升级/备份/恢复/失败保留；授权、未定价、未开启、非语音模型上游命中 0。
- 规则测试：`speechAsyncCharacterCount` 边界语料；输入方式与上限；状态映射与 `feeStatus` 复用；契约测试钉死新文件不重复实现授权/限额/账本投影、存储 SQL 只在 `speech_async_store.go`、worker 只调度。

### 11.2 真实服务浏览器旅程（`tests/browser/console.mjs` 的语音阶段）

- 控制台夹具加入异步端点与测试控制（状态推进、故障切换、计数），旅程切换后台模式、输入超限与边界、提交后离开页面、刷新/重新进入看到任务、推进到成功、试听与下载字节与夹具一致、详情费用与日志跳转、跨租户视图拒绝、390px 任务表与详情。重启语义由 Relay 用例覆盖；浏览器只证明真实 Go 服务 + 真实页面刷新可恢复。
- 既有即时/流式旅程保持；模式切换断言不会自动提交，即时上限仍为 10,000 码位。

### 11.3 真实 MiniMax 异步私有引用（`tests/realprovider`）

- 新增 `TestRealProviderSpeechAsyncPrivateReference`：读取私有 `KEY=VALUE` 文件（`REALPROVIDER_SPEECH_ASYNC_ENV_FILE`，默认 `test-results/private/minimax-tts-async.env`），用直接短文本做一次 `t2a_async_v2` 提交、按 `task_id` 轮询到终态、按 `file_id` 取回；报告 `real-speech-async.md` 记录模型、音色、计数字符、提交/查询/取回各阶段耗时与次数、观察到的状态序列、`usage_characters`（如有）、取回字节数与 MP3 结构结果；不含文本、音频、凭据、供应商链接/完整响应或本机路径。
- `tests/change-rules.json` 新增独立 post 组 `real-speech-async-private`（`requires_env=REALPROVIDER_SPEECH_ASYNC_ENV_FILE`、`report_env=REALPROVIDER_SPEECH_ASYNC_REPORT`、`report_name=real-speech-async.md`、`default_path` 同上）；无配置 `not_run/private_config_absent`，受控失败不启动。`tests/verify/change_test.go` 的 post 组契约补充本组断言；`tests/README.md` 增补。
- Blocked 判定：账号/模型不支持异步、提交返回明确的业务拒绝或鉴权/余额错误时写 Blocked 报告并 `t.Skip`；传输可达后的超时/协议错误/取回失败记 Failed（非零），两类可辨；受控结果不冒充真实。
- 真实证据只证明供应商协议与账号能力；产品流程（持久任务、重启、幂等、隔离、计费）由受控 Relay 与浏览器旅程证明。两者分别报告。

研发与独立 QA 在实现/验收记录中写入实际阶段耗时与真实等待（固定回归、浏览器旅程、真实用例、QA 排队），不以计划时间或静态原型替代。

### 11.4 AC → 证据映射

| 原 AC | 主要证据 |
|---|---|
| AC-1 能力配置、正式入口与授权边界 | 配置 API/UI 用例；授权/定价/非语音矩阵上游命中 0；浏览器授权视图与空态 |
| AC-2 输入限制、计数与厂商边界 | Go/TS 同语料计数用例；HTTP 拒绝与上游 0；浏览器边界文案与输入保留 |
| AC-3 持久化、离页与重启恢复 | 受控提交/查询计数、重启用例、刷新旅程、并发交互请求可用性 |
| AC-4 幂等、并发与未知提交 | 并发/延迟/断连矩阵；重启后未知；请求/费用行数；浏览器双点与未知文案 |
| AC-5 查询、失败与重试 | 故障矩阵、取回重试与截止、上游计数；失败→新标识重试旅程 |
| AC-6 成功结果、下载与保留 | 音频字节/类型/文件名/权限；跨租户；注入时钟保留/重启/清理；浏览器下载 |
| AC-7 费用、依据与日志一致性 | 字符金额/未知/补录用例；详情→日志→账本对比；未定价拒绝 |
| AC-8 租户隔离、隐私与凭据 | 跨租户矩阵与上游命中；脱敏检查；切租户与迟到响应；文件权限 |
| AC-9 受控与真实证据分离 | 受控回执与夹具标注；真实异步脱敏报告或 Blocked；配置读取范围 |
| AC-10 固定回归、架构审查、独立 QA 与耗时 | `make verify-change` 回执、架构审查、独立 QA、实现记录的 AC→测试映射与阶段耗时 |
| AC-11 相邻行为与数据安全不回归 | 选测相邻分组；即时/流式语音、chat/SSE、embeddings、视频、日志/账本；升级/恢复/重启 |

### 11.5 设计引入的验证风险

- 查询/取内容响应字段（状态字符串、`file_id` 位置、下载地址形状、用量字段）只由公开指南与真实回执确定；实现必须先按指南解析、由受控夹具固定，真实用例遇到不同形状时如实报告而非放宽产品语义。
- 9 小时取回窗口是产品对供应商公开链接有效期的保守边界；测试用注入时钟验证截止，不等待真实时间。若真实供应商的行为不同，以真实回执修正文档与常量。
- 计数字符与厂商实际计费口径可能不同（例如厂商对特定字符另有规则）：产品以自身计数字符做提交边界、以回执 `usage_characters` 计费；不把输入计数当费用。
- 长文本 8 MiB 请求体与内存文本只在提交请求内存在；大文本下需验证读取超时与内存上限不误伤正常请求。
- 单 SQLite 连接下单批并行只并行网络阶段；测试需验证并发状态迁移仍唯一、无重复计费。
- 无头浏览器无音频输出：试听断言用同源字节下载与 `<audio>` 可加载性，不以「已播放」冒充；即时/流式既有代理指标不改动。

## 12. 架构边界、共享影响与选测

- **模块归属不变**：Go 改动全部在 `internal/relay`（`architecture.json` 的 `relay` 模块，`allow` 为空）；前端在 `web/src/features/**`（`console-features`，仅依赖 `console-shared`）与 `web/src/shared/**`；不新增包、进程、allow 边，`architecture.json` 无需更新（已核对 `source_roots` 覆盖 `cmd/internal/web`）。
- **职责落点**：`speech_async_policy.go` 只放冻结规则（计数字符、输入模式、上限、状态映射、提交/查询/取回分类、9 小时与节拍常量）；`speech_async_schema.go` 持有 schema 10 单一步骤；`speech_async_store.go` 持有两张表的全部运行期 SQL 与操作级原子序列（受理、提交结算、查询推进、成功落库、不可取回、恢复、清理、列表/详情/音频读取）；`speech_async_lifecycle.go` 只排序授权、校验、一次上游提交与结果映射；`speech_async_provider.go` 只做 wire；`speech_async_api.go` 只做传输；`speech_async_worker.go` 只做调度与 seam 调用。共享受理、幂等、可见性、`feeStatus` 继续由 `accounting.go`/`ledger_export.go` 单一所有。
- **受影响的共享组件/接口**：`jsonInput`（限额变体）、`consoleAPI` 的 models 资源匹配（新增 `speech-async`）、`startSpeechRequest` 抽出共享字符请求起始、`enrichSpeechRows`、`speechReconciliationInput` 的使用方、`Config`（新增轮询间隔）、`Server`/`speechRuntime`（新增 worker 组件）、`Open`/`upgrade`/`backup`/`main.go` 的 schema 门槛、`web/src/shared/format.ts`/`error-codes.ts`、模型页与语音页、账本详情音频路径。
- **固定增量影响面**：`internal/relay/*.go` → `go-relay` + `browser-console-quick`；`internal/relay/backup.go` → `go-relay-backup`；`web/src/features/**` → `node-react-components` + `browser-console-one-width`；`web/src/shared/**` → `node-react-components` + `browser-console-quick`；`web/tests/**` → `node-react-components`；`tests/browser/*.mjs` → `browser-console-quick` + `node-frontend`；`tests/realprovider/**` → `go-tests-realprovider`；`tests/verify/**` → `go-tests-verify`；`cmd/**`、`tests/change-rules.json`、`architecture.json`、`Makefile`/toolchain → `full-quick`（或规则外回退）。新用例放入既有分组；唯一新增选测项是真实 post 组。
- **需同步更新的文档**：`docs/engineering/sqlite-lifecycle.md`（schema 10、六命令、恢复顺序）、`docs/engineering/console-architecture.md` §7（异步端点、模块归属、worker、保留与计费）、`tests/README.md`（新真实组与 Blocked 规则）。`architecture.json` 不变。

## 13. 风险与开放项

- 真实 MiniMax 异步账号/模型/额度未验证：由授权私有引用单独运行；不支持时逐项 Blocked/Not Run，受控结果不替代。真实回执若显示更严格的模型上限，按上游错误映射提示修改，不截断、不自动重试。
- 提交无厂商幂等保证：产品只能保证本地至多一次提交与持久未知；页面明确「可能已受理、可能已产生费用、未自动重试」，不承诺未扣费。
- 预算预留：任务在途期间保留受理时的字符费用预留（`fee_reserved`），防止并发提交越过预算；终态释放。长任务会让租户预算暂时显示为已占用，这是保守且诚实的表达，已在设计中固定。
- 长任务查询失败可能持续：产品保持最后已知状态并按节拍重试，不伪造终态；若上游长期不可达，任务会一直显示「查询暂时失败」，由运营者排查，不自动重提交。
- 供应商文件保留时间若短于 9 小时，产品会提前显示「结果无法取回」；真实回执可修正截止常量与文档。
- 无取消/撤销、无自动重试、无文件上传/zip；不新增公共异步音频协议。若未来开放，身份、授权、计量与失败语义沿用本设计同一套规则。
