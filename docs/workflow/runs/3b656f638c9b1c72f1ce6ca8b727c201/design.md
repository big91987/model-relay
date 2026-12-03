# 设计：MiniMax 文本转语音与系统音色（Issue #174）

- Run：`3b656f638c9b1c72f1ce6ca8b727c201`；节点 design；执行 4；日期 2026-12-03
- 上游需求：[requirements.md](requirements.md)（结论 Ready for Design，AC-1～AC-11 编号稳定）
- 基线：main `4fa636bc54aedffe5795f421e320f30bda75dde1`；`make architecture-check` 在本设计开始时为 conformant
- 结论：**设计就绪，可进入研发**。本文件冻结实现边界、接口、数据与失败语义；不实现、不运行产品回归、不声明任何 AC 通过。
- 范围纪律：公共 `/v1/audio/speech` 不在本期；真实 MiniMax 账号、模型、系统音色与计费仍未验证（需求 §7，设计不改变其 Blocked/Not Run 状态）。

## 1. 目标状态

控制台新增第十二个稳定页面「语音合成」（`#/speech`）。平台管理员沿用现有上游、模型别名、路由候选、租户/Key 授权与价格配置接入 MiniMax T2A v2；租户成员选择自己可用的 Key 与语音模型，服务端用该上游的私有凭据查询系统音色，用户选择音色、输入文本、调整 `speed`/`vol`/`pitch` 后同步生成 MP3，在同一页面试听和下载。

一次生成对应一个 `requests` 行与一个 `speech_syntheses` 行：字符用量、字符单价费用、音色、音频状态与请求日志使用同一请求 ID。音频默认保留 24 小时（运营可配置），到期删除字节但保留请求/账务元数据。失败分为本地拒绝、权限/限额拒绝、上游 HTTP 失败、上游业务失败、超时与无效音频；失败没有音频、不记成功、不计平台费用，错误响应始终是 JSON。

语音是**管理面能力**（与 video 同类）：只从控制台受权入口调用，不新增公共网关协议，不改变 `/v1/models`、`/v1/chat/completions`、`/v1/embeddings` 的既有行为；语音模型经对话/向量端点仍按能力错配拒绝，chat/embeddings/video 模型经语音入口拒绝。

本期只做 MiniMax 同步 T2A v2 + 系统音色。声音克隆、自定义/设计音色、多说话人、情感/方言增强、流式/WebSocket、字幕、ASR、音频编辑与公共音频协议均不在本期；后续第 20–23 项复用本项的 provider 接口、系统音色、音频产物与字符计量，但各自按新 Issue 扩展，不在本期预置未使用状态。

## 2. 能力模型与请求流

### 2.1 能力类型

- 新增内部常量 `endpointSpeech = "speech"`，`models.kind` 域扩展为 `chat|embeddings|video|speech`（schema 8）。
- `speechKindSchema = 8` 是语音能力的唯一门槛常量；配置写入、控制台路由、清理 worker 都读它。
- `kindCapabilities("speech")` 返回协议 `minimax.speech.v2`、`stream=false`、计量单位 `micro_usd_per_million_characters`。控制台目录、模型页与计价页按 kind 投影，不在页面内联协议字面量。
- 语音模型沿用现有“上游 + 模型别名 + 路由候选 + 租户授权 + Key 授权 + 启停”配置；远端模型名由管理员按账号实际可用模型填写，不硬编码 `speech-2.8-hd`。第一期通过模型编辑入口手动创建/编辑语音模型；模型导入面板维持现有 chat/embeddings/video 范围（MiniMax 不保证提供可枚举的模型列表），不把导入当作语音接入前置条件。

### 2.2 请求流

```text
浏览器（#/speech，会话 + 所选 Key ID）
  → POST /admin/api/speech/syntheses
      1 会话/Origin/CSRF 已由 admin() 校验
      2 consoleKeyAccess：Key 属于本租户、未撤销/停用/过期、开发者已被指派
      3 模型/Key 双层授权 + kind=speech + 确定性候选
      4 本地校验（文本、参数、音色标识、幂等标识）
      5 写 requests(started, usage_unit=characters)
      6 受理事务：复核身份/租户/授权、字符价格、限额、幂等、admissions、request_prices、speech_syntheses
      7 唯一一次上游 POST {base}/t2a_v2（Bearer 来自加密私有配置）
      8 校验 HTTP/业务状态/hex/MP3 → 单事务落成功：音频 BLOB、字符用量、charge_entries、admissions、requests
  浏览器 ← JSON（请求 ID、音色、字符用量、费用、音频状态、保留期）
  → GET /admin/api/speech/syntheses/{id}/audio[?download=1] → 同一份 MP3 字节
```

- 生成是同步调用，不使用 `routedGenerate` 的多候选尝试循环：语音只调用一次上游，不自动重试。这样不会在“上游已生成并计费、响应丢失”时重复生成。
- 语音入口不占 `server.mu`（与 video 一致）：短事务 + 秒级上游调用 + 音频写入；会话与网关路径不被阻塞。
- 请求 ID 由服务端生成并同时写入 `requests.id`、`speech_syntheses.request_id`、`generation_operations.request_id`；页面展示该 ID，可带 `request_id` 筛选跳转调用日志。
- 页面操作标识生命周期：提交前生成并记住 `(operation, 规范输入指纹)`；成功或收到明确失败响应后，下一次用户主动重试（同输入或修改后）使用新的操作标识；网络中断/无响应等**结果未知**场景保留原标识，重试同一输入时复用该标识做安全读回，服务端命中幂等记录后返回既有请求，不再调用上游。修改文本、音色或任一参数使指纹变化，必然使用新标识。

### 2.3 系统音色

- `GET /admin/api/speech/voices`：服务端以所选模型、所选 Key 复核授权后，用**确定性候选**对应的上游凭据调用 `POST {base}/get_voice`，请求体 `{"voice_type":"system"}`。
- 确定性候选规则（`speechCandidate`，音色查询与合成共用）：在 `models.enabled`、候选启用、上游启用且凭据非空的候选中，按 `priority DESC, weight DESC, upstream_id ASC` 取第一个。没有候选时 409 `route_candidate_required`；不切换到其他上游，不回退，不把 A 上游音色用于 B 上游。
- 音色缓存：进程内、按 `(upstream_id, upstream.execution_revision)` 缓存成功响应，TTL 5 分钟；响应带 `fetched_at`。缓存不是账号权限仍然有效的证明：生成仍由上游对 `voice_id` 做最终校验；上游鉴权失败时使该上游缓存失效，页面下一次刷新必须重新查询。`refresh=1` 跳过缓存。失败不缓存。重启后缓存为空。
- 空列表返回 200 `{"voices":[],"fetched_at":...}`，页面显示“上游未返回系统音色”并可重试；不注入占位音色。查询失败按 §6 映射为可区分错误。

### 2.4 文本与参数（冻结）

- 文本：去首尾空白后不得为空；上限 **10,000 个 Unicode 码点**。前端 `[...text].length`、服务端 `utf8.RuneCountInString`，同一算法；页面实时显示 `当前/10000`。超限本地拒绝，服务端为最终边界；不截断、不改写文本。
- 音色标识：非空、≤128 字符、无控制字符；页面只提交服务端返回的系统音色，服务端不硬编码白名单，最终以该上游对 `voice_id` 的校验为准（无效即上游失败，不自动换音色）。
- `speed` 0.5–2.0（默认 1.0）、`vol` 0.1–10（默认 1.0）、`pitch` -12–12（默认 0）。缺省字段用默认值；越界、非数字、`NaN`/`Inf` 本地拒绝（400 `invalid_speech_parameter`）。
- 输出固定 MP3：请求 `audio_setting.format=mp3`、`sample_rate=32000`、`bitrate=128000`、`channel=1`；`stream=false`、`output_format=hex`。hex 解码、音频校验全部在服务端，浏览器只收到 `audio/mpeg` 字节。上游合成响应体读取上限 32 MiB，解码后音频上限 20 MiB；超限按 `provider_audio_invalid`/`provider_error` 失败，不落库。
- 文本只以字符数进入存储；不保存原文到数据库、日志、审计、导出或浏览器存储。

### 2.5 页面行为

- 导航新增稳定页 id `speech`（「语音合成」），放在媒体类页面 `videos` 之后；`PAGES`、`PAGE_ORDER`、`PAGE_COMPONENTS`、`bootRoute` 与浏览器 harness 的允许页列表同步。
- 页面读取租户目录中 `kind=speech` 且启用的模型，以及 `GET tenants/{tenant}/keys` 返回的 `usable`/`speech_models`；Key 或模型为空时显示“待配置/无可用 Key”并禁用生成，说明下一步（配置上游与模型、授权租户/Key、发布字符单价）。目录中 `tenant_character_rate` 为 null 的语音模型显示“未定价”，同样禁用生成；服务端仍以 §5 的检查为最终边界。
- 选择 Key + 模型后请求音色；音色下拉显示 `voice_name`（`voice_id` 作为辅助标识）与 `fetched_at`；空列表、查询失败分别显示原因与“重新查询音色”（`refresh=1`）。切换租户、Key 或模型立即清空旧音色、旧结果与在途请求；迟到响应由 epoch/Abort 丢弃，不回填。
- 文本计数使用 `[...text].length`，显示 `当前/10000`；空白、超限、参数越界给出字段级中文错误，且不发请求。参数输入显示默认值与官方范围。
- 提交同步防双提交；成功后显示请求 ID、音色、字符用量/费用（未知显示“未知/待确认”）与 `<audio controls>` 播放器。播放器 `src` 直接指向 §3.3 的同源相对路径（会话 Cookie 鉴权，`default-src 'self'` 允许，不需要 `blob:` 或放宽 CSP）；下载经 `ApiClient.download` 取同一 BLOB 并生成可识别文件名。提供“在调用日志核对”按钮（带 `request_id` 筛选跳转）。失败按 §6 显示原因与纠正方向，纠正后使用新操作标识重试。
- 页面卸载、刷新、切租户或退出时停止播放、释放下载产生的 `URL.createObjectURL`、清空文本/结果/错误；不写 `localStorage`/`sessionStorage`/URL，不记录文本或音频。切页后旧结果不可恢复，用户可从调用日志详情重新试听/下载（保留期内）。

## 3. 接口契约

全部路由位于 `/admin/api/speech/`，由 `speechAPI` 在 `consoleAPI` 之前分派，使用既有会话、`Origin`、`X-CSRF-Token` 校验；响应错误统一为既有 `{"error":{"code","message","type"},"request_id"?}` JSON 结构。

### 3.1 `GET /admin/api/speech/voices?tenant=&alias=&key=[&refresh=1]`

- 权限：`tenant` 必填；`scopedRole` 通过；`consoleKeyAccess` 确认 Key 在本租户且当前可用；`modelGrantJoin` 确认 Key 与租户都授权该模型；模型 `enabled` 且 `kind=speech`。`key` 只携带公开的 Key ID（非秘密，与 Keys/Playground 页面已展示的标识同类）；摘要、原 Key、上游凭据均不出现在请求或响应中。
- 200：`{"alias","voices":[{"voice_id","voice_name"}],"fetched_at","cached":bool}`；不含上游地址、名称、凭据或厂商签名链接。
- 失败：401 `unauthorized`（无会话 / Key 不在本租户或不可用）、403 `forbidden`/`model_forbidden`、400 `model_not_speech`、404 `model_unavailable`、409 `route_candidate_required`、§6 的上游错误码。

### 3.2 `POST /admin/api/speech/syntheses?tenant=`

请求头：`X-Console-Key-ID`（只含 Key ID，不携带秘密）、`Idempotency-Key`（必填，1–128 字符；缺失或非法 400 `invalid_idempotency_key`）。

请求体：`{"alias","voice_id","text","speed"?,"vol"?,"pitch"?}`；未知字段拒绝。

成功 200：

```json
{
  "request_id": "<服务端 ID>",
  "state": "success",
  "voice_id": "…",
  "voice_name": "…或空",
  "usage_unit": "characters",
  "usage_characters": 123,
  "audio_state": "ready",
  "retained_until": "2026-12-04T…Z",
  "audio_format": "mp3",
  "audio_bytes": 24576,
  "fee_micro_usd": "12",
  "cost_micro_usd": "8",
  "fee_status": "confirmed"
}
```

- `usage_characters`、`fee_micro_usd`、`cost_micro_usd` 在上游未返回字符用量时为 `null`，`fee_status` 为 `pending`；页面显示“未知”，不得显示 0。
- 响应不包含音频字节、上游地址、凭据、厂商完整响应或 hex；音频只从 §3.3 取得。
- 同 `Idempotency-Key` + 相同规范输入：返回既有请求的同一投影，不新建请求、不再调用上游、不再计费。`audio_state` 按读取时刻计算：保留期内 `ready`；`retained_until<=now` 时即使清理未运行也返回 `expired` 且不提供音频，页面提示使用新操作标识重新生成。不同输入复用同一标识：409 `idempotency_conflict`。
- 本地校验失败、权限拒绝、限额拒绝、上游失败都返回 JSON 错误；有请求记录的响应携带 `request_id` 与可查错误码。

### 3.3 `GET /admin/api/speech/syntheses/{request_id}/audio?tenant=&download=1`

- 授权：先按请求 ID 解析 `key_controls.tenant_id`，再用 `resolveReportVisibility` + 同一 `reportVisibility.predicate()` 复核该请求在调用者范围内（平台管理员跨租户、租户角色本租户、开发者仅已指派诊断 Key）；不可见与不存在统一 404，不泄漏存在性。
- 成功：`200`、`Content-Type: audio/mpeg`、`Content-Length`、`Cache-Control: no-store`；`download=1` 时 `Content-Disposition: attachment; filename="{alias}-{id前8位}.mp3"`，否则 `inline`。字节与试听使用同一 BLOB，重复播放/下载不触达上游。
- 过期判定以读取时刻为准：`store.now() >= retained_until` 即返回 410，即使周期清理尚未运行；读路径可顺手把该行置为 expired/清空字节，但不改变任何账务。
- 过期：410 `speech_audio_expired`（JSON，无音频）；无音频/失败请求：409 `speech_audio_unavailable`；非语音或不存在：404。

### 3.4 `POST /admin/api/speech/syntheses/{request_id}/reconciliation?tenant=`

平台管理员专用。请求体 `{"characters":非负整数,"reason","evidence","expected_revision"}`。仅当该语音请求为成功且 `admissions.pending>0`（上游未返回字符用量）、账期未关账时接受；写入 `speech_reconciliations`，补写 `charge_entries`（字符数、费用/成本），清空 pending 与预留。返回 `{"request_id","revision"}`。它不是用户入口；用于让“未知用量”可按平台既有账本规则定稿，避免账单永久无法关闭。非 pending 409 `speech_reconciliation_not_pending`，已关账 409 `closed_bill_requires_correction`。

### 3.5 请求日志与导出投影

- `GET /admin/api/workspace/requests`（列表）新增字段：`usage_unit`、`usage_characters`、`confirmed_characters`、`voice_id`、`voice_name`、`audio_state`、`retained_until`，由 `speech_syntheses` LEFT JOIN 提供；`audio_state` 按读取时刻与 `retained_until` 计算（`ready` 但已到期显示 `expired`），不依赖清理是否已运行。`usage_unit=characters` 时，列表/详情的 `prompt_tokens`、`completion_tokens`、`total_tokens`、`confirmed_input_tokens`、`confirmed_output_tokens` 投影为 `NULL`（不是 0），页面渲染“不适用”；语音字符数只出现在 `usage_characters`/`confirmed_characters`。
- 模型摘要 `summary.sources[]` 增加可空 `tenant_character_rate`/`cost_character_rate`，模型页按 kind 显示“微美元/百万字符”；token 模型这些字段为 null。目录 `catalog` 返回 `tenant_character_rate`、`rate_unit`，且对当前 kind 不适用的费率组返回 `null`（语音不返回 token 费率，token 模型不返回字符费率）；价格历史接口返回两类费率与 `unit`，页面不自行推断单位。
- `GET /admin/api/workspace/requests/{id}`（详情）另含 `request_prices.cost_characters/tenant_characters` 快照、`audio_bytes`、`provider_trace_id`（仅诊断；不含上游完整响应）。失败请求显示 `error_code`、音色标识与“无音频”。`audio_state=ready` 时详情提供试听（同源 §3.3 URL 的 `<audio>`）与下载（`ApiClient.download` 取同一 BLOB）；`expired` 显示“音频已过期，请重新生成”且不提供字节。平台管理员在成功但 `pending>0` 的语音详情中看到“补录字符用量”操作（§3.4）；其他角色只读。语音详情不显示 token 的“核对尝试用量/历史价格”操作，避免对不存在的 `request_attempts` 发起 token 核对。
- 调用明细 CSV 导出新增 `usage_unit`、`confirmed_characters` 列并更新 `docs/engineering/console-architecture.md` §7.1；既有列与费用口径不变。token 列对语音行为空，`usage_unit` 说明原因。
- `confirmed_characters` 是已确认计费字符数；上游用量未知且尚未补录时它为 0，但页面必须同时显示 `usage_characters=未知`/待确认状态，不得把 0 当作上游用量。
- 账单继续由 `charge_entries.cost/fee` 汇总；字符数不进入任何 token 列。用量报表的 token 汇总不含语音字符（语音行贡献 0 token 与真实费用），不新增第二套计费口径。

## 4. 数据与 schema 8

### 4.1 变更

| 对象 | 变更 |
|---|---|
| `models.kind` | 重建表，CHECK 域加入 `speech`；沿用 video 的十二步重建、子表行数守恒与 `foreign_key_check` |
| `prices` | 新增可空 `cost_characters`、`tenant_characters`（整数微美元/百万字符，`>=0`）；Token 行保持 NULL，语音行 Token 费率固定 0 |
| `request_prices` | 新增可空 `cost_characters`、`tenant_characters`，保存受理时快照 |
| `charge_entries` | 新增 `characters INTEGER NOT NULL DEFAULT 0`；语音行 token 列为 0，字符列 >0 |
| `requests` | 新增 `usage_unit TEXT NOT NULL DEFAULT 'tokens' CHECK(usage_unit IN('tokens','characters'))`、`usage_characters INTEGER`（可空） |
| 新表 `speech_syntheses` | `request_id PK/FK requests`、`tenant_id`、`created_by`、`alias`、`upstream_id`、`voice_id`、`voice_name`、`params`（规范化 JSON：speed/vol/pitch）、`text_characters`、`audio_format`、`audio_bytes`、`audio_sha256`、`audio_state(none|ready|expired)`、`audio BLOB`、`usage_characters`、`provider_trace_id`、`provider_code`、`provider_message`（只存映射后的短类别/状态码，≤512；不存上游原始响应或可能回显文本的原文）、`created_at`、`completed_at`、`retained_until` |
| 新表 `speech_reconciliations` | `request_id REFERENCES requests(id)`、`revision`、`characters`、`reason`、`evidence`、`created`，主键 `(request_id,revision)` |

索引：`speech_syntheses(tenant_id,created_at)`；清理查询使用 `audio_state='ready' AND retained_until<=now`（可加部分索引）。`audio` 列只被音频端点读取，任何列表/详情/导出投影都不选择它。

### 4.2 迁移与生命周期

- 新安装直接建到 schema 8：按现有顺序在 schema 6 后执行 schema 8 步骤（加列 → 重建 models → 建语音表），同样执行 `foreign_key_check`。
- 7→8 升级在既有显式 `upgrade` 事务内完成：先备份（既有机制），失败保留源数据；不回溯历史行（`usage_unit` 默认 `tokens`，`characters` 默认 0）。`serve` 仅接受 schema 8；`InitConsole`/`InitConsoleAt`、`validateStorage`、备份/恢复探针同步到 8。
- `validateModelKinds` 域更新为四种；新增语音表与列的结构探针、`audio_state`/`usage_unit` 域检查。
- 不改数据库记录来制造测试通过；升级测试用同一迁移函数并在隔离临时目录验证。
- **位置式 INSERT 必须同步改写**：`prices`、`request_prices`、`charge_entries` 现有写入使用 `INSERT ... VALUES(...)` 且未列列名；新增列后这些语句必须改为显式列清单（并保持 token 路径写入 NULL/0），否则既有 chat/embeddings/video 的计价/结算会在运行时失败。该改动必须由既有全量回归证明未被破坏。

### 4.3 音频存储与保留

- 音频以 SQLite BLOB 存在 `speech_syntheses.audio`，与视频产物同一策略：单文件安装、备份/恢复天然包含未过期音频、数据库文件已由 `tightenInstallation` 保持 0600，不产生独立音频文件或路径泄漏。
- `Config.SpeechRetention` 默认 24 小时，由 `serve --speech-retention` 注入（必须 >0）；完成时写 `retained_until = completed_at + retention`。测试通过 `Config` 与现有可注入 `Store.now()` 时钟验证边界，不缩短生产默认。
- `speechRetentionWorker`（仿 `videoPollWorker` 的生命周期组件）在 `serve` 启动点 `StartSpeechRetention(root)`，`defer StopSpeechRetention()`；启动立即清理一次，之后按 `Config.SpeechCleanupInterval`（默认 10 分钟，测试可设短）周期执行。每轮清理前读取注入时钟（与既有 worker 一致），使测试可用注入时钟推进保留边界而不改生产默认。
- 清理事务：`UPDATE speech_syntheses SET audio=NULL,audio_state='expired' WHERE audio_state='ready' AND retained_until<=now`；幂等，不触碰 `requests`、`charge_entries`、`admissions` 与账单。读路径同样按 §3.3 的读取时刻判定过期，因此周期清理延迟不会导致过期音频仍可下载。重启后未过期音频仍可读；启动清理删除已过期字节；`store.Open` 既有恢复把 `started` 请求标为 `process_interrupted` 并结算受理，不伪造成功或重复计费。

## 5. 计量、费用与幂等

- 价格发布规则按模型 kind 校验：token 模型（chat/embeddings/video）只能提交 token 费率，字符费率必须为空；语音模型必须提交 `cost_character_rate`/`tenant_character_rate`（≥0、≤10^12）、token 费率固定为 0，且同一候选的租户字符费率一致。违反返回既有 `invalid_prices`/`tenant_rates_must_match`，不产生价格版本。
- 生效价格：候选对应的 `prices` 行须 `upstream_execution`/`candidate_execution` 与当前一致、`effective<=now`，且两个字符费率均非 NULL。否则 409 `speech_price_required`，在触达上游前拒绝，页面显示“未定价”。
- 受理：`tokens_reserved=0`（TPM/Token 不适用于语音），`fee_reserved=ceil(本地字符数 × 租户字符费率 / 1,000,000)`；照常检查租户/Key 的 calls、RPM、concurrency 与硬预算。TPM 限额不约束语音，文档与页面说明不得把字符当 token。
- 计费：优先 `extra_info.usage_characters`；缺省/非法则用量与费用为未知。费用/成本 = `round(字符数 × 费率 / 1,000,000)`，沿用 `microAmount(...,500000)` 的整数微美元舍入口径；预留用 `microReserve`（向上取整）。平台费用与上游成本分别计算，明确不是供应商实收账单。
- 成功且用量已知：单事务写 `requests(success)`、`speech_syntheses` 音频/用量、`charge_entries`（characters=N、tokens=0、cost/fee）、`admissions(running=0,pending=0,fee_reserved=0)`。
- 成功但用量未知：请求为 success、音频可用；`usage_characters=NULL`、无 charge entry、`admissions.pending=1` 且保留保守预留；日志显示“未知/待确认”，账单不能被视为已定稿零费用。平台可用 §3.4 补录权威字符数。
- 失败（上游 HTTP/业务错误、超时、无效音频）：请求状态 `upstream_failed`/`timeout`，`admissions` 释放预留、无 charge entry、无音频；不计平台费用。
- 幂等：`generation_operations(key_id, operation)` 保存规范输入摘要与请求 ID；摘要包含 `speech.synthesis` 能力命名空间与规范化字段（alias、voice_id、text 的摘要、speed/vol/pitch），不保存文本原文。受理前先读同 Key 同操作；命中且摘要一致直接返回既有请求投影，命中但摘要不同 409；并发首次提交的插入冲突回读既有请求。修改文本、音色或任一参数是新的规范输入，必须使用新的操作标识；页面同步防双提交。
- 进程在生成中重启：请求落 `process_interrupted`，无音频、无费用；同一操作标识读回该状态并提示使用新操作标识，不自动重试。

## 6. 失败语义（新增错误码）

| 场景 | HTTP | code | 行为 |
|---|---|---|---|
| 文本空白 / 超 10,000 / 参数越界 / 音色标识非法 | 400 | `text_required`、`text_too_long`、`invalid_speech_parameter`、`invalid_voice` | 本地拒绝，不触达上游；有身份时落 rejected |
| 非语音模型走语音入口 | 400 | `model_not_speech` | 不触达上游 |
| 语音模型走对话/向量 | 400 | 既有 `model_not_chat`/`model_not_embeddings` | 行为不变 |
| 无会话 | 401 | `unauthorized` | 无请求记录 |
| Key 不在租户/不可用/未指派 | 401 | `unauthorized` | 不触达上游 |
| 未授权模型 / 租户暂停 / 角色不足 | 403 | `model_forbidden`、`tenant_paused`、`forbidden` | 不触达上游 |
| 未配置有效字符价格 | 409 | `speech_price_required` | 不触达上游 |
| 幂等冲突 | 409 | `idempotency_conflict` | 不触达上游 |
| calls/RPM/并发/预算拒绝 | 429 | 既有 `tenant_*`/`key_*` | 不触达上游 |
| 上游 401/403 | 502 | `provider_auth_failed` | 记失败，不返回我方 401，避免误登出；使音色缓存失效 |
| 上游余额不足 | 502 | `provider_balance_insufficient` | 记失败 |
| 上游限流 | 502 | `provider_rate_limited` | 记失败，提示稍后重试 |
| 上游敏感内容/参数拒绝 | 502 | `provider_content_rejected`、`provider_invalid_params` | 记失败，提示修改文本/音色/参数 |
| 上游 5xx/连接失败 | 502 | `provider_unavailable` | 记失败 |
| 超时/断连 | 504 | `provider_timeout` | 记失败 |
| `base_resp.status_code≠0` 未归类 | 502 | `provider_error` | 记失败，仅存截断诊断 |
| `data.status≠2`、hex 缺失/非法、解码为空、非 MP3 | 502 | `provider_audio_invalid` | 不写音频、不计费 |
| 音色查询业务拒绝/无效响应 | 502 | `provider_voice_invalid` | 音色页可重试 |
| 音频已过期 | 410 | `speech_audio_expired` | JSON，不返回字节 |
| 音频不可用 | 409 | `speech_audio_unavailable` | JSON |

所有错误响应 `Content-Type: application/json`，绝不返回音频内容类型；页面按 code 显示简体中文原因与纠正方向（改文本/参数/音色、换 Key、联系管理员配置授权或价格、稍后重试）。不自动重放。

## 7. 关键决策

- **D-1 仅控制台入口，不开公共 `/v1/audio/speech`。** 本期承诺的唯一入口复用会话 + Key ID + 既有授权/限额/账本，避免新增外部协议与公共兼容承诺。后续如开公共端点，必须复用同一身份、计量与失败语义并保持既有公共契约不变。
- **D-2 单候选、单次调用、不自动重试。** 音色与合成使用同一确定性候选（priority→weight→upstream_id）；不同账号音色集合不同，绝不跨上游回退。代价是多候选部署下只有首选上游承载语音；配置变化或首选不可用表现为真实错误，由运营修正配置。
- **D-3 音频存 SQLite BLOB，不落独立文件。** 复用 0600 数据库、单文件备份/恢复与重启保留；避免新增路径、清理与备份契约。代价是数据库体积随保留期内音频增长；用 20 MiB 音频上限、24 小时保留与周期清理约束。
- **D-4 字符费率作为 `prices`/`request_prices` 的可空列，而不新建第二套价格表。** 复用既有价格版本、生效时间、执行版本校验、快照与账本；kind 决定哪组费率有效，服务端拒绝混用。代价是 `prices` 同时存在两种单位，必须由 kind 校验与目录投影约束。
- **D-5 未知用量保持 pending，并提供平台补录。** 满足“不得以 0/估算冒充”；代价是未知用量请求会阻止账期关闭，直到平台按 §3.4 补录，这与既有 token 未知用量的运营语义一致。
- **D-6 音色缓存 5 分钟且不作为授权证明。** 降低重复查询，保留“获取时间”；生成以上游校验为准，鉴权失败即失效。替代方案“每次查询”会放大大页面延迟，故不采用。
- **D-7 受理与结算独立于 token 路径。** 语音不写 `request_attempts`，不调用 `admitWith` 的 token 价格/上界分支，也不调用 `Store.Finish`/`settleAdmission` 的 token 结算；由 `speech_accounting.go` 复用既有身份复核、`limitsFor`/`usageFor`/`overLimit`/`admissionClock`、`generation_operations` 与账本表，实现字符预留与结算。请求启动经 `speech_store.go` 的 `startSpeechRequest`，复用 `modelIdentityForAlias` 写入同一身份快照、`usage_unit=characters`，不复制别名解析规则。启动恢复仍复用既有 `process_interrupted` + `settleAdmission` 清理预留，不产生费用。
- **D-8 生成结果同步返回，页面不轮询。** T2A v2 是同步协议；一次请求一次响应。刷新页面按需求清理结果，用户可从调用日志详情再次试听/下载（保留期内）。
- **D-9 `/v1/models` 的过滤规则不变。** 该端点继续按“启用 + 授权 + 有可用候选”列出公共别名，不按 kind 隐藏；因此被授权的语音模型会出现在列表中（与现有 video 模型一致），但对话/向量端点会以能力错配拒绝，语音也没有公共协议。这是保留既有语义的最小选择；若未来要隐藏管理面能力，需单独变更并回归既有模型列表契约。

## 8. 模块归属与影响面

新增文件都在既有 `internal/relay` 包内，`architecture.json` 无需新增包边界；`web/src/features/speech.tsx` 落在既有 `console-features`，`web/src/styles/app.css` 落在既有构建面。

| 归属 | 内容 |
|---|---|
| `speech_policy.go` | 冻结规则：语音 kind/协议/计量常量、文本与参数范围、候选确定性、响应分类与错误映射、音频校验、保留常量；不碰 HTTP/SQL。现有每-kind 能力元数据表 `kindCapabilities`（当前在 `video_policy.go`）增加 speech 分支，仍是目录投影的唯一来源，不复制协议字面量 |
| `speech_provider.go` | MiniMax v2 适配器：`get_voice`、`t2a_v2`、Bearer 解封、路径拼接、响应上限、typed failure；唯一构造点 |
| `speech_store.go` | `speech_syntheses`/`speech_reconciliations` 的全部 SQL、请求启动、成功/失败落库、音频读取、保留清理；`audio` 列只在此读取。语音日志字段的 JOIN/投影 SQL 片段也由此文件提供，`console_reports.go` 只组合并序列化，不重写语音字段规则 |
| `speech_accounting.go` | 字符价格查询、受理（预留/限额/幂等）、成功/失败/补录结算；复用 `limitsFor`/`usageFor`/`overLimit`/`admissionClock` |
| `speech_voices.go` | 音色缓存的单一 owner（TTL、键、失效、强制刷新）与查询用例编排 |
| `speech_api.go` | 传输适配：路由、解码、事务顺序、响应投影；不复制业务规则，不持 `server.mu` |
| `speech_worker.go` | 保留清理组件生命周期（启动清理 + ticker + stop），恢复模式仿 `videoPollWorker` |
| `server.go` / `store.go` / `upgrade.go` / `console_storage.go` / `console_keys.go` / `console_api.go` / `console_reports.go` / `ledger_export.go` | schema 8、路由分派、模型 kind/价格/目录投影、Key 的 `speech_models`、日志与导出字段、`serve` schema 门槛与保留参数 |
| `cmd/model-relay/main.go` | `--speech-retention` 与 `StartSpeechRetention`/`StopSpeechRetention` 接线 |
| `web/src/features/speech.tsx`、`shared/copy.ts`、`features/editors.tsx`、`features/models.tsx`、`features/billing.tsx`、`features/records.tsx`、`shared/error-codes.ts`、`styles/app.css` | 新页面、模型 kind/价格编辑、日志投影与试听/下载、错误词典、页面样式 |
| `tests/browser/console.go` / `console.mjs`、`tests/realprovider/realprovider_test.go`、`tests/change-rules.json` | 受控 MiniMax 夹具与三视口旅程、真实供应商入口；新增 `internal/relay/*_test.go`、`web/src/features/**`、`web/tests/**`、`tests/browser/**` 已被现有规则覆盖，`tests/realprovider/**` 暂无专门规则，按 fallback 跑整套快测即可，除非研发新增独立分组 |
| `tests/errorcodes/main.go` | 新错误码生产者（如 `admitSpeech`、语音失败映射函数）登记 `returnCodeIndex`/扫描约定，保证每个可达 code 都有中文词典 |
| `docs/engineering/console-architecture.md`、`docs/engineering/sqlite-lifecycle.md` | 更新第十二页、语音路由/投影、schema 8 与保留清理契约 |

受影响的共享接口/旅程：

- 模型配置与计价（kind、费率单位、价格发布校验）——现有模型页/账单页回归。
- Key 列表投影新增 `speech_models`——既有 Keys 页与 Playground/视频调用不变。
- 请求日志列表/详情/导出——新增字段；token 列表语义与账本费用口径不变。
- schema 7→8 升级、备份/恢复、`serve` 门槛——相邻生命周期回归。
- 控制台导航、租户切换失效、390px 侧栏、错误词典与 `tests/browser/console.mjs` 的 `allowedPages`/页面旅程。

## 9. 验证设计

研发负责把每个变更行为映射到持久测试与实现记录；本节只冻结覆盖面与设计引入的风险。AC 编号直接引用需求 §6。

| AC | 设计要求的覆盖 |
|---|---|
| AC-1 | 模型 kind=speech 的创建/编辑/停用、目录协议与费率单位、授权可见性、双入口能力错配、schema 8 升级与失败保留 |
| AC-2 | 控制台组件测试 + 真实 Go 服务浏览器旅程（1280/1440/390）；受控音色成功/空列表/HTTP 失败/业务失败；`fetched_at`；无占位音色；切换租户/模型清空且迟到响应不回填；凭据/地址/链接脱敏检查 |
| AC-3 | 前端计数与参数边界（中文、emoji）、服务端本地拒绝且合成上游命中数为 0、10,000 可提交与 10,001 拒绝、MP3 标注 |
| AC-4 | 受控上游调用计数=1、成功请求=1；音频字节/格式校验；试听与下载同字节；重复操作标识上游计数仍为 1；过期标识不返回音频且不新建调用/费用；页面→日志入口 |
| AC-5 | 日志列表/详情/导出字段、字符费用舍入、成本/租户费分离、未知用量 null+pending、未定价前置拒绝、token 字段 NULL/不适用、页面与日志金额一致 |
| AC-6 | 授权/角色/租户/Key 生命周期/暂停/限额矩阵；上游命中数=0；跨租户 404；能力错配双向 |
| AC-7 | 受控故障矩阵：HTTP 401/429/5xx、超时/断连、`base_resp.status_code≠0`、`data.status≠2`、audio 缺失/非 hex/空/损坏；响应内容类型与无音频断言；手动新请求可恢复；不自动重放 |
| AC-8 | 跨租户音频访问、注入时钟的保留边界/清理/重启用例、0600 数据库与无独立音频文件检查、日志不含文本/音频/凭据、清理幂等且不改账务 |
| AC-9 | 受控夹具显式标注；真实 MiniMax 用私有配置单独运行并单独报告；缺失时逐项 Blocked/Not Run；`make verify-change` 同版回执 + 三视口浏览器证据 + 独立 QA |
| AC-10 | 固定回归、架构审查、同版独立 QA；实现记录中的 AC→测试映射 |
| AC-11 | 既有 chat/SSE/embeddings/video/Playground/Keys/日志/用量/账单回归；升级/恢复/重启用例；账本口径对比；生成中重启不伪造成功/音频 |

设计引入的额外验证风险（研发/QA 需覆盖）：

1. **schema 8 重建 `models`** 与共享列变更同时触及 chat/embeddings/video；需在 6→8、7→8 与全新安装三条路径验证行数守恒、FK、kind 域和既有套件。
2. **两种费率单位共存**于 `prices`：必须证明 token 模型不能写入字符费率、语音模型不能按 token 计费，目录/账单/日志投影不混用。
3. **BLOB 删除语义**：清理后断言 `audio IS NULL`、`audio_state=expired`、请求/费用保留；不把 SQLite 空闲页取证作为范围。
4. **unknown 用量阻止账期关闭**：必须覆盖平台补录路径，否则这是设计引入的运营阻塞。
5. **音色缓存陈旧**：覆盖“缓存命中后上游鉴权失败使缓存失效”和 `refresh=1` 强制刷新。
6. **浏览器音频**：headless 环境不保证 MP3 解码；断言同一 BLOB 的字节、`Content-Type`、下载文件名与播放器元素，不把“真实播放时长”作为通过条件。
7. **幂等并发**：两个并发同操作标识只允许一次上游命中；一个可能留下 rejected 记录，需断言成功记录/费用/音频唯一。
8. **真实供应商**：`tests/realprovider` 新增语音入口，建议引用 `PROVIDER_SPEECH_BASE_URL`、`PROVIDER_SPEECH_TOKEN`、`PROVIDER_SPEECH_MODEL`、可选 `PROVIDER_SPEECH_VOICE` 与 `REALPROVIDER_SPEECH_REPORT`；缺少时明确 Skip/Not Run，报告只写脱敏的模型、音色、字符数、耗时、字节数与状态，受控夹具结果不得替代。

## 10. 未决与阻塞

- 真实 MiniMax 账号对 T2A v2 与 `get_voice` 的授权、可用模型名、系统音色集合、额度与供应商计费：本设计无法验证，实施/QA 必须用受支持私有配置引用单独核验；缺失时逐项记录 Blocked/Not Run。
- 官方参数/长度范围以需求提供的公开文档与默认值为准；账号实际限制更低时按上游失败处理，不放宽本地校验。
- 无产品方向性阻塞，无需回到需求节点补充。

## 11. architecture.json 核对

现有 `architecture.json` 的模块划分（`relay` 单 Go 包、`console-shell/shared/features/build`）与本设计一致：语音能力全部落在 `internal/relay` 与既有 `web/src/features`，没有新增包、跨模块依赖或公开协议边界，因此**不需要修改 architecture.json**。设计开始时 `make architecture-check` 为 conformant；实施后仍以同一规则复核新文件的归属（policy/provider/store/accounting/api/worker 的单一职责）。若研发引入新 Go 包或前端新模块，必须同步更新声明与 `docs/engineering/architecture-checks.md`，并交架构审查。
