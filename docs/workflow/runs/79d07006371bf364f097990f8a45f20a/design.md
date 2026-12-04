# Issue #184 设计方案：支持文字描述设计音色并选用朗读

- Run：`79d07006371bf364f097990f8a45f20a`；节点 design；执行 4；日期 2026-12-04
- 基线：main `f4a9f8cc2646fb91a7349b071ce1d4f8cabeede2`（prepare 回执 head，已含第 22 项声音复刻）
- 需求：同目录 `requirements.md`（执行 3）。AC-1～AC-10、R1～R13 原样引用，本文不重写验收标准；本文只给落点、契约、状态与失败语义，实际用例编写与执行留给研发。
- 协议依据：MiniMax `POST /v1/voice_design`、`POST /v1/get_voice`（`voice_type=voice_generation`）、`POST /v1/delete_voice`（`voice_type=voice_generation`）的公开合同，已由用户在需求 §2.1 核对并引用：<https://platform.minimax.io/docs/api-reference/voice-design-design>、<https://platform.minimax.io/docs/api-reference/voice-management-get>、<https://platform.minimax.io/docs/api-reference/voice-management-delete>。本轮未读取真实凭据、未向 MiniMax 发起请求。
- 结论：**Ready for Development**。这是既有语音能力上的新增“文字设计音色”来源：不新增公共 `/v1` 协议、不新增进程或存储引擎；schema 11→12 增加四张语音设计表。系统音色、复刻音色、即时/流式/后台长文本语音的既有语义不变。
- 证据边界：本文不声明任何 AC 通过。真实账号权限、实际费率、`trial_audio` 格式/大小、删除“未找到”语义与真实回执字段仍未验证；由研发/QA 用授权私有配置单独运行并按 Blocked/Not Run 记录，受控夹具不替代真实能力。

## 1. 设计结论

1. **D-1 同页独立区域 + 第三种音色来源。** `#/speech` 页新增独立“文字设计音色”卡片（描述/试听文本表单、可用候选、设计记录、详情），与系统音色、复刻专属音色分组明确。合成表单的“音色来源”增加 `我的设计音色`；该来源只使用**当前显式选定**的候选。设计、复刻、系统三者在页面、请求、日志与费用上可区分（R1、R7、AC-1、AC-4）。
2. **D-2 先受理、再由有界 worker 触达上游。** `POST /admin/api/speech/designs` 在一个事务内写 `requests`、`speech_designs`（state=`accepted`，`voice_id=NULL`）、共享受理、价格快照、加密的描述/试听文本与 Key 级幂等声明并提交；事务外由 worker 解密一次、调用一次 `POST /v1/voice_design`。受理后即可在列表/详情读到真实阶段；页面不等待长请求（R4、AC-3）。
3. **D-3 描述与试听文本默认不落明文。** 两者只在受理事务中以 `seal` 加密保存，供一次 worker 调用；调用开始后立即清空密文，任何终态/重启恢复也清空。记录只保留码位数与 SHA-256 摘要用于本地幂等；不写日志、审计、导出、URL、浏览器存储或证据（R3、R10、R11）。
4. **D-4 设计结果三分法，未知绝不自动重发。** 只有 HTTP 2xx、`base_resp` 存在且业务成功、返回非空 `voice_id` 才算成功；明确业务/HTTP 拒绝落 `failed`；超时、断连、不可判断 5xx、2xx 但响应不可读、缺 `base_resp`、缺/非法 `voice_id`、以及出站调用与落库之间重启，一律落 `creation_unknown` 并持久化。未知候选不可选定/合成，只有用户以新操作标识重新提交才会产生新调用（R5、AC-2、AC-3）。
5. **D-5 试听由服务端解码为受控音频。** `trial_audio` 只作为十六进制字符串在服务端内存解码；按内容识别为可播放的 MP3/WAV/M4A 且不超过 20 MiB 后写入 `speech_designs.demo_audio` BLOB。浏览器只访问产品音频端点，不接触十六进制、厂商原始响应或地址。解码失败/超大/缺失**不改变设计成功**，只把试听标为暂不可用，候选仍可选定并通过合成试听（R4、AC-3）。
6. **D-6 显式选定是独立、免费的产品操作。** 每个创建者+模型只有一行 `speech_design_selections`；选定/改选只写该行与一条 `console_audit`，不调用厂商、不生成音频、不产生请求或费用。只有创建者可选定；可用候选目录与全部设计记录分开展示（R7、AC-4）。
7. **D-7 合成必须由用户另行提交，并固定绑定候选原上游。** 合成 admit 在触达厂商前复核“当前创建者+当前模型+显式选定+候选可用+绑定上游/模型一致+能力/候选/授权/定价”，然后把上游与远端模型固定为设计行绑定值，不参与通用候选路由/权重/故障切换。本期设计音色只支持即时同步生成；流式/后台长文本在页面禁用并在服务端触达上游前拒绝（R8、AC-4）。
8. **D-8 能力登记独立于复刻。** 新增 `speech_design_profiles`（默认关闭）、`speech_design_candidates`（运营者声明的已核对上游）与平台端点 `GET/PUT /admin/api/models/{alias}/speech-design`；可空每音色设计单价，`0` 是显式免费。与 `speech_clone_profiles` 分别开关、分别候选（R1、AC-1）。
9. **D-9 删除使用实际 `voice_type=voice_generation`。** 仅创建者可删除；删除固定使用候选绑定的上游、确切 `voice_id` 与实际类型 `voice_generation`，不按复刻类型推断。只有明确成功才进入 `deleted`；明确失败保留 `delete_failed`（仍可用）；未知进入 `delete_unknown`（禁止选定/合成），`voice_id` 永不复用。删除不删除历史请求、费用与未过期试听音频（R9、AC-6）。
10. **D-10 费用按“试听字符回执 + 可选每音色单价”分开呈现。** 设计受理按试听文本码位数与受理时租户字符费率预占，若配置单价则加入预占；成功有字符回执写 `speech_design_preview`，配置单价写 `speech_design_voice_fee`；无字符回执时保持 `pending=1`，投影同时给出“设计单价已配置（X）”与“试听字符费未知/待确认”，不写 0、不用输入字符数冒充。后续合成沿用既有字符计费（R10、AC-7）。
11. **D-11 状态与恢复真实可查。** 状态 `accepted / generating / previewing / ready / failed / creation_unknown / deleting / delete_failed / delete_unknown / deleted`；试听状态 `pending / ready / unavailable / expired`。启动恢复：`accepted→failed(interrupted)`、`generating→creation_unknown`、`previewing→ready(试听不可用)`、`deleting→delete_unknown`；未知不自动重试、不自动删除厂商音色（R5、R6、AC-3、AC-6）。
12. **D-12 受控与真实证据分离。** 受控设计夹具显式标注为测试上游，覆盖成功/试听坏/业务拒绝/鉴权/限额/超时/缺字段/幂等/并发/选定/合成/删除三态/保留/额度；真实 MiniMax 设计用独立私有组运行并写脱敏报告，账号/模型/权限缺失时逐项 Blocked/Not Run（R12、AC-8、AC-9）。

### 1.1 主要取舍

- **提交形态：同步调用 vs 先受理 + worker。** 选后者。同步实现更少状态，但进程在出站调用与落库之间重启时无法留下可查记录，也难稳定显示“生成中/试听准备”；worker 的代价是多一张状态表与 2 秒节拍，但能持久化未知、真实阶段与重启恢复。
- **试听音频：保存十六进制 / 浏览器直连厂商 / 服务端解码为 BLOB。** 选 BLOB。十六进制会把隐私与解析责任推给浏览器；直连厂商会暴露地址、凭据边界与可用性耦合；BLOB 让回放只读产品端点且可统一 24 小时清理。
- **选定：显式产品行 vs 仅记录最近使用的 `voice_id`。** 选显式行。R7 要求每个创建者+模型一个当前选定、改选有操作者与时间、删除/未知时失效；仅记最近使用无法表达“未选定不得合成”，也无法在删除未知时整体撤销。
- **标识：产品生成设计 `voice_id` vs 厂商生成。** 选厂商生成、产品不发送 `voice_id`。公开合同把 `voice_id` 设为可选；不引入自定义标识可以减少校验与冲突面，同时保留“非空、唯一、不复用”的本地约束。

## 2. 范围、复用与不变量

| 需求差距 | 设计落点 | 复用/新增 |
|---|---|---|
| 无文字设计能力与候选登记 | §3.4 配置端点 + §5 `speech_design_profiles` / `speech_design_candidates` | 新增；复用模型编辑器、`expected_revision` 与 `auditIdentity` |
| 无设计提交/状态/恢复 | §4 端点 + §5 表 + §5.3 受理/恢复 + §6 状态机 | 新增；复用共享受理、`generation_operations`、`requests` 生命周期 |
| 无 `voice_design` 适配 | §7 `voice_design`、`get_voice(voice_generation)`、`delete_voice(voice_generation)` | 新增窄接口；复用 `minimaxSpeech` 构造点、出站策略、错误分类函数 |
| 无十六进制试听音频 | §7.2 解码 + 内容识别 + BLOB | 复用 `speechAudioMaxBytes` 与纯函数 `speechCloneProbe`（历史命名，内容识别器） |
| 无候选/选定产品状态 | §5 `speech_design_selections` + §6.3 | 新增；复用 `console_audit` 记录操作者/时间 |
| 无设计音色合成解析 | §6.4 扩展 `speechVoiceOwnership` 窄接口 | 复用 `admitSpeechSynthesis`、`speechPriceFor`、确定性绑定上游 |
| 日志只认合成/复刻 | §8.5 扩展 `enrichSpeechRows` | 复用字符列、`feeStatus`、`voice_source` 约定 |
| 未知费用补录 | §8.4 扩展 `reconcileSpeechSynthesis` / `writeSpeechReconciliation` | 复用既有平台管理员、依据与账期规则 |
| 无 schema 12 | §5 迁移 | 复用显式升级、备份、失败保留、六命令 |
| 无试听保留/清理 | §9 启动+周期清理 | 复用 `Config.SpeechRetention` 与 worker 节拍 |

已确认复用、本次不重做：租户/角色/Key 生命周期/开发者指派、双层模型授权、`kind=speech` 能力元数据、系统音色查询与缓存、确定性候选、字符单价与整数微美元、共享 calls/RPM/并发/预算受理、`generation_operations` 幂等、请求日志/导出/用量/账单、24 小时音频保留、错误码词典、React 控制台骨架与 390px 导航、`architecture.json` 现有模块声明。即时/流式/后台长文本、复刻、chat/SSE、embeddings、视频任务不改变语义。

## 3. 信息架构与管理配置

### 3.1 `#/speech` 页面

- 在合成表单之前新增 `SpeechDesignSection` 卡片，标题「文字设计音色」；现有 `SpeechCloneSection`（我的专属音色）保持独立卡片。两者都在系统音色选择之外，互不注入演示数据。
- 合成表单「音色来源」增加第三项 `我的设计音色`（`data-speech-source="designed"`）。选中时只显示**当前选定**的候选（显示名 + `voice_id` + 状态）；没有有效选定时显示具体原因与跳回设计卡的入口，不自动选定、不自动改用系统/复刻音色。父页面持有 `designedSelection`（由设计卡在加载/选定后通过 `onSelectionChanged` 上报），合成只使用该 `voice_id`；选中/改选不自动提交，也不自动切换提交方式。
- 设计卡内含三组，视觉与语义分开：
  1. **提交表单**：描述 `textarea`（产品上限 2,000 码位，显示计数）、试听文本 `textarea`（≤500 码位，显示计数）、可选显示名（≤64 字符）、提交按钮。两段文本标注 `data-sensitive="true"`，只驻留组件内存；默认不打开也不提交；切换租户/Key/模型后清空并重新读取。
  2. **可用候选**：只列当前租户+创建者+当前模型下 `ready`/`delete_failed` 候选，按创建时间倒序；每项显示显示名、`voice_id`、试听状态、费用摘要、当前是否选定；提供「试听」「选定」「用此音色朗读」「删除」。试听不可用的候选仍可选定与合成。
  3. **设计记录**：包含进行中、失败、未知、删除中、删除失败、删除未知、已删除，与可用候选不混排，按创建时间倒序；提供详情、只读核对（仅未知）、删除、在调用日志核对。
- 失败/不可用空态：能力未开启、未登记候选、上游不可用、未发布字符价、Key 未授权、存储版本过低分别显示具体中文原因与可执行恢复动作（联系管理员、换模型/Key、刷新、升级存储）；不显示演示候选。`creation_unknown` 记录明确提示“可能已在厂商侧生成音色并产生费用，产品不会自动重试”；描述/试听文本不落库，刷新后无法回填，用户如确需重试须重新输入并以新的操作标识显式重新提交（未刷新时页面保留内存输入），旧未知记录保留。
- 页面不根据描述/试听文本的长度自动提交、自动切换模式或自动选定；超限只在本地提示并保留输入，服务端是最终边界（R3、AC-2）。切到后台长文本时若音色来源为设计或复刻，自动回到系统音色并保留输入，不自动提交。
- 数据属性：`data-speech-design-section`、`data-speech-design-enabled`、`data-speech-design-prompt`、`data-speech-design-prompt-count`、`data-speech-design-preview`、`data-speech-design-preview-count`、`data-speech-design-name`、`data-speech-design-submit`、`data-speech-design-submit-busy`、`data-speech-design-available`、`data-speech-design-available-item`、`data-speech-design-record`、`data-speech-design-id`、`data-speech-design-state`、`data-speech-design-demo-state`、`data-speech-design-select`、`data-speech-design-selected`、`data-speech-design-demo-audio`、`data-speech-design-delete`、`data-speech-design-check`、`data-speech-design-detail`、`data-speech-design-form-error`、`data-speech-design-voice-select`、`data-speech-design-use-voice`。

### 3.2 表单与清理

- 描述去首尾空白后非空且 ≤2,000 Unicode 码位；试听文本去首尾空白后非空且 ≤500；显示名可选，填写时 1–64 字符且不含控制字符；留空使用服务端中性标签（不包含用户文本）。
- 页面以 `[...text].length` 展示码位数（与既有 `characterCount` 一致，仅展示）；服务端用 `speechCharacterCount` 复算，超限不截断、不触达厂商。
- 提交沿用既有 `busyRef` + `submittedOperation {operation, fingerprint}`：内容不变重复点击复用同一 `Idempotency-Key`；收到 202/200 后清空；网络错误（结果未知）保留同一标识并提示先刷新记录确认，不自动重试。
- 切换租户/Key/模型：递增 epoch，清空描述、试听文本、显示名、候选列表、选定、试听媒体、详情与在途状态；迟到的读取/轮询/媒体回调按 epoch 丢弃。切换不取消服务端已受理的设计，也不删除既有记录（R3）。
- 运行中记录每 2 秒读取一次列表；终态停止轮询。试听回放只读产品端点，不触达厂商、不产生请求或费用。

### 3.3 390px 与键盘

- 设计卡与复刻卡纵向堆叠；候选/记录表放入 `role="region" aria-label` 的横向滚动容器（沿用视频/复刻页模式）；表单在窄屏单列显示，计数与长文本可换行。
- 所有输入有可聚焦标签；详情使用既有原生 `<dialog>` 抽屉与滚动锁；选定/删除/核对按钮有明确文本，不依赖颜色区分状态。
- 侧边栏 390px 行为沿用现有控制台外壳，不为本功能改动导航。

### 3.4 模型级文字设计配置

- `GET /admin/api/models/{alias}/speech-design`（平台管理员）返回 `{alias, kind, enabled, voice_price_micro_usd, revision, candidates:[{upstream_id, name, remote_model, route_enabled, enabled}]}`；无行时 `enabled=false, voice_price_micro_usd=null, revision=0`。
- `PUT` 输入 `{enabled, candidates:[upstream_id], voice_price_micro_usd, expected_revision}`：`enabled` 必填；单价空表示未配置、`0` 表示显式免费、范围 0–1,000,000,000,000；候选必须是该 alias 下仍启用的 route candidate；已有行要求 `expected_revision`，冲突 409 `configuration_conflict`；仅 `kind=speech` 可写，否则 400 `model_not_speech`。写成功记 `auditIdentity(..., "model.speech_design", alias)`。
- 与复刻配置**分别**读写、分别开关；文字设计开关不为复刻提供入口，反之亦然。帮助文案说明“勾选是运营者的能力声明，不证明账号永久授权；设计只使用勾选候选，失败不切换上游”。
- 模型页对 `kind=speech` 行增加「文字设计配置」操作（`speechDesignEditor`），先读后写，沿用既有编辑器错误与 revision 冲突处理；未建行/关闭时不显示可提交入口，不注入演示候选。
- 配置端点以 schema 12 为门槛，低版本返回 `410 storage_schema_required`。

## 4. 管理面接口契约（`/admin/api/speech/` 与模型配置）

### 4.1 路由

| 方法与路径 | 用途 | 权限/可见性 | 成功 | 主要失败 |
|---|---|---|---|---|
| `POST /designs?tenant=`，头 `Idempotency-Key`、`X-Console-Key-ID` | 受理一次设计 | 创建者角色 + Key 授权链 | `202` 设计投影（重放 `200`） | 见 §4.7 |
| `GET /designs?tenant=&alias=&limit=` | 设计记录（全部状态，无密文/BLOB） | 仅当前租户+创建者 | `200 {data}` | 400/404 |
| `GET /designs/available?tenant=&alias=&key=` | 可用候选 + 当前选定 + 可提交原因 | 仅当前租户+创建者 | `200 {can_design, reason, voices, selection}` | 400/404 |
| `GET /designs/{id}?tenant=` | 设计详情（创建者视图） | 仅创建者 | `200` 详情投影 | 统一 404 |
| `GET /designs/{id}/trial?tenant=`（`?download=1`） | 产品保存的试听音频 | 既有请求账本可见性（跨租户拒绝） | `200 audio/*`，`Cache-Control: no-store` | 410 `speech_audio_expired`；409 `speech_audio_unavailable`；404 |
| `POST /designs/{id}/selection?tenant=`，头 `X-Console-Key-ID` | 显式选定/改选 | 仅创建者 | `200` 选定投影 | 409/404/403 |
| `POST /designs/{id}/deletion?tenant=`，头 `X-Console-Key-ID`、`Idempotency-Key` | 删除候选 | 仅创建者 | `200` 投影 | 409/404 |
| `POST /designs/{id}/check?tenant=` | 未知设计的只读核对 | 仅创建者 | `200` 投影 | 409/404 |
| `GET/PUT /admin/api/models/{alias}/speech-design` | 能力/候选/单价 | 平台管理员 | 见 §3.4 | 403/404/409/400 |

- 所有设计端点要求 schema ≥12，否则 `410 storage_schema_required`（与语音/复刻一致）。路由分派在 `speechAPI` 内、复刻之前；`designs/available`、`designs/{id}/trial`、`designs/{id}/selection|deletion|check` 必须先于 `designs/{id}` 匹配。
- 除试听音频外，候选相关端点一律按“租户+创建者”在返回内容前复核；他租户/同租户其他用户/平台管理员按标识访问统一 `404 not_found`，不泄漏存在性、显示名、描述或费用细节。试听与合成音频、请求、字符用量与费用沿用既有账本可见性（R11、AC-5）。
- `GET /designs/available` 对 Key/模型授权失败返回 `200 {can_design:false, reason:<code>, voices, selection}`（记录与选定仍可见），不把“当前 Key 不可用”变成看不到自己的候选；只有会话/租户越权返回 401/404。`can_design` 按 R1 的完整入口条件计算，`reason` 给出第一个不满足项。
- 平台管理员不因平台角色获得他人候选的目录、选定、合成或删除权；平台范围仅用于请求/费用/音频的既有可见性与补录。

### 4.2 提交输入与本地校验

请求体：`{alias, prompt, preview_text, display_name?}`；不提供自定义 `voice_id` 字段，适配器默认不发送厂商 `voice_id`。

- `prompt`：`strings.TrimSpace` 后非空、≤2,000 码位 → `speech_design_prompt_required` / `speech_design_prompt_too_long`。
- `preview_text`：`TrimSpace` 后非空、≤500 码位（公开合同上限）→ `speech_design_preview_required` / `speech_design_preview_too_long`。
- `display_name`：空或 `TrimSpace` 后 1–64 码位且无 `<0x20`/`0x7f` 控制字符 → `speech_design_display_name_invalid`；空串存储，投影时生成只含系统标识的中性标签（形如 `设计音色 · <request_id 前 8 位>`），不包含描述或试听文本。
- 任何不满足项在触达厂商前拒绝，不产生厂商请求、成功记录、音频或费用；响应为字段级中文提示，输入由页面保留，不在错误中回显描述/试听文本。2,000 码位是产品保护边界，不是已核对的厂商上限；厂商更严格时按上游错误映射，不截断。
- 请求体沿用默认 `jsonInput` 64 KiB 上限（2,000+500 码位的 UTF-8 文本远低于该值）；不新增共享传输变体。

### 4.3 投影字段

- 列表/详情（创建者视图）：`request_id, alias, display_name, voice_id, voice_source:"designed", state, error_code, provider_model, upstream_id, prompt_characters, preview_characters, usage_characters, demo_state, demo_error, demo_bytes, demo_retained_until, demo_audio_path, fee_status, fee_source, preview_fee_status, preview_fee_micro_usd, voice_fee_micro_usd, fee_micro_usd, cost_micro_usd, selected, created_at, generating_at, generated_at, state_changed_at, selected_at`；详情另含 `selected_by, operation, provider_trace_id, reconcile_state, reconciled_at, reconcile_error, delete_operation, delete_error_code, selection_invalidated_reason`。
- 试听可用时 `demo_audio_path = speech/designs/{id}/trial`；`demo_bytes`、`demo_retained_until` 只在可用时有值。投影从不选择 `prompt_encrypted`、`preview_encrypted`、`demo_audio` 或任何原始响应。
- 日志/导出/账本投影（共享账本）**不包含** `display_name`、描述、试听文本或十六进制；只含 `voice_id`、`voice_source=designed`、`operation_type=speech_design_create`、试听字符、状态、费用与保留状态（R10）。

### 4.4 选定

- `POST /designs/{id}/selection`：复核会话、租户成员、创建者（财务只读被拒）、Key 生命周期/指派/模型授权、模型 `kind=speech` 且启用、文字设计能力开启、候选登记与路由/上游/凭据可用、候选属于当前创建者且状态为 `ready`/`delete_failed`、alias 一致。价格/预算不适用于该免费操作，因为不建立受理、不调用厂商、不生成音频、不写请求或费用行。
- 同一候选重复选定是幂等：返回当前行、`selected_at` 不变、不重复写审计。改选另一候选在同一事务内替换该行（保留唯一主键），写 `console_audit(action="speech_design.selected", object_id=request_id)`，保留操作者与时间。
- 当前选定候选进入 `delete_unknown`/`deleted` 时，同一结算事务删除选定行并在投影给出 `selection_invalidated_reason`；`deleting` 期间候选不可用，选定暂不可用于合成；`delete_failed` 不删除选定且仍可用。
- `GET /designs/available` 只返回 `ready`/`delete_failed` 候选；`selection.valid` 由与合成相同的可用性检查计算，失效时给出具体原因（能力关闭、上游不可用、模型/Key 未授权等），页面提示改选。

### 4.5 删除与核对

- 删除在服务端复核创建者、角色、Key 与绑定上游后，把状态从 `ready`/`delete_failed`/`delete_unknown` 守卫为 `deleting` 并提交；事务外调用 `POST /v1/delete_voice`（`voice_type="voice_generation"`、确切 `voice_id`、绑定上游凭据），再以守卫事务落 `deleted` / `delete_failed` / `delete_unknown`。调用使用脱离请求取消的上下文与独立超时，避免客户端断连把已派发的删除留成未知；删除与只读核对都不建立受理、不占预算/限流、不写费用；同一 `Idempotency-Key` 的删除重放返回当前删除状态，不重复调用；不同标识才允许对失败/未知再次调用。
- 只有 HTTP 2xx 且 `base_resp` 存在且业务成功才 `deleted`；明确非零业务码/4xx 为 `delete_failed`（保留可用、可重试、显示原因）；超时/断连/不可判断 5xx/缺 `base_resp` 为 `delete_unknown`（禁止选定/合成、显示刷新/重试）。
- “未找到/查无”不自动等同“未创建/已删除”：产品只按真实回执归类为失败或未知，并提示“若厂商表示音色不存在，该候选可能已不可用，建议重新设计；产品保留记录且不复用 `voice_id`”。删除不删除历史请求、费用或未过期试听/合成音频，不取消已开始的合成。
- `POST /designs/{id}/check` 只允许 `creation_unknown`：调用 `POST /v1/get_voice`（`voice_type="voice_generation"`）并只解析 `voice_generation` 数组；命中本产品 `voice_id` → 确认厂商侧存在，转 `ready`（试听不可用；配置单价按快照写 `speech_design_voice_fee`，字符费用仍待确认/补录）；未命中 → 仅记录 `reconcile_state=absent`，**状态不变**；调用失败/不可读 → 记录 `failed`，状态不变。核对本身不生成、不激活音色、不计费、不自动重试或删除。

### 4.6 幂等与并发

- 复用 `generation_operations`（Key + 操作标识），指纹命名空间 `speech.design:`，包含 tenant、creator、alias、显示名、描述摘要、试听文本摘要；不包含可变配置。同 Key + 同标识 + 同输入返回同一记录与当前状态；同标识不同输入 409 `idempotency_conflict`，不触达厂商。
- `speech_designs` 的在途部分唯一索引 `(tenant_id,created_by,key_id,alias,display_name,prompt_sha256,preview_sha256)` 覆盖 `accepted/generating/previewing`；不同操作标识但同内容在途时收敛到同一候选，败者读回。终态后同内容提交需要新操作标识并产生独立记录。
- 并发双击、双标签、网络读回至多一次厂商设计调用、一个候选、一笔费用。描述/试听文本不进入日志，是否相同只由摘要判断。
- 页面在 202/200 后清除操作标识；网络错误保持同一标识安全读回，提示刷新记录，不自动重试。

### 4.7 错误码与状态映射

新增产品码（登记 `web/src/shared/error-codes.ts` 与前端纠正文案）：

- 入口/输入：`speech_design_disabled`、`speech_design_candidate_required`、`speech_design_prompt_required`、`speech_design_prompt_too_long`、`speech_design_preview_required`、`speech_design_preview_too_long`、`speech_design_display_name_invalid`。
- 状态/并发：`speech_design_conflict`、`speech_design_not_selected`、`speech_design_check_unavailable`、`idempotency_conflict`。
- 结果：`speech_design_creation_unknown`、`speech_design_interrupted`、`speech_design_demo_unavailable`、`speech_design_trial_invalid`、`speech_design_trial_too_large`、`speech_design_delete_unknown`。
- 复用：`voice_unavailable`、`voice_model_mismatch`、`voice_upstream_unavailable`、`voice_mode_unsupported`、`speech_price_required`、`delete_in_progress`、`speech_audio_expired`、`speech_audio_unavailable`、`not_found`、`forbidden`、`unauthorized`、`storage_unavailable`、`storage_schema_required` 与既有 provider 码。

状态映射沿用 `speechCloneStatusForCode` 的形态：404（not_found/model_unavailable）、401（unauthorized）、403（forbidden/model_forbidden/tenant_paused）、409（能力/输入/状态/幂等/定价/音频不可用）、503（storage_unavailable）、其余 400。

## 5. 存储与 schema 12

### 5.1 迁移

- 新级别 `speechDesignSchemaLevel = 12`；`store.go` 的 `CurrentSchema` 改为 12；`Open`/备份/恢复的版本白名单随 `CurrentSchema` 接受 12；`cmd/model-relay/main.go` 的 `deployment-contract` 把 `upgrade_from` 扩为 1–11，`backup_schemas`/`restore_schemas` 扩为 1–12；`cmd/model-relay/deployment_test.go` 的 `len(Upgrade)==11`、`len(Backup)==12`、`len(Restore)==12` 同步更新。
- 单一步骤 `applySpeechDesignSchema`（`speech_design_schema.go`）：纯 `CREATE TABLE`/`CREATE INDEX` + 结构/域探针，不重建 `models`，`modelsRebuilt` 不变。新装路径与 `upgrade.go` 的 11→12 步骤都只调用该入口；升级仍先备份、单事务、失败回滚并保留源数据。
- `store.go` 的启动恢复顺序在 `recoverSpeechClones` 之后增加 `recoverSpeechDesigns`；`serve` 仍要求 schema 等于 `CurrentSchema`；`backup`/`restore` 接受含 12 的归档。
- 文档同步：`docs/engineering/sqlite-lifecycle.md`（schema 12、六命令、升级/恢复/重启守恒）、`docs/engineering/console-architecture.md` §7（新增设计能力归属）。
- 迁移不回填演示数据、不创建默认候选、不自动开启能力。

### 5.2 表

```sql
CREATE TABLE speech_design_profiles(
  alias TEXT PRIMARY KEY REFERENCES models(alias),
  enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),
  voice_price_micro_usd INTEGER CHECK(voice_price_micro_usd IS NULL OR voice_price_micro_usd BETWEEN 0 AND 1000000000000),
  revision INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL,
  updated_by TEXT NOT NULL REFERENCES users(id));

CREATE TABLE speech_design_candidates(
  alias TEXT NOT NULL REFERENCES models(alias),
  upstream_id INTEGER NOT NULL REFERENCES upstream(id),
  enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),
  updated_at TEXT NOT NULL,
  updated_by TEXT NOT NULL REFERENCES users(id),
  PRIMARY KEY(alias,upstream_id));

CREATE TABLE speech_designs(
  request_id TEXT PRIMARY KEY REFERENCES requests(id),
  tenant_id TEXT NOT NULL REFERENCES tenants(id),
  created_by TEXT NOT NULL REFERENCES users(id),
  key_id TEXT NOT NULL,
  alias TEXT NOT NULL,
  upstream_id INTEGER NOT NULL REFERENCES upstream(id),
  provider_model TEXT NOT NULL DEFAULT '',
  voice_id TEXT UNIQUE CHECK(voice_id IS NULL OR (length(voice_id) BETWEEN 1 AND 256)),
  display_name TEXT NOT NULL DEFAULT '' CHECK(length(display_name) BETWEEN 0 AND 64),
  state TEXT NOT NULL CHECK(state IN('accepted','generating','previewing','ready','failed','creation_unknown','deleting','delete_failed','delete_unknown','deleted')),
  error_code TEXT NOT NULL DEFAULT '',
  provider_message TEXT NOT NULL DEFAULT '',
  operation TEXT NOT NULL,
  prompt_characters INTEGER NOT NULL CHECK(prompt_characters BETWEEN 1 AND 2000),
  prompt_sha256 TEXT NOT NULL,
  prompt_encrypted BLOB,
  preview_characters INTEGER NOT NULL CHECK(preview_characters BETWEEN 1 AND 500),
  preview_sha256 TEXT NOT NULL,
  preview_encrypted BLOB,
  provider_trace_id TEXT NOT NULL DEFAULT '',
  usage_characters INTEGER CHECK(usage_characters IS NULL OR usage_characters>=0),
  voice_price_micro_usd INTEGER CHECK(voice_price_micro_usd IS NULL OR voice_price_micro_usd BETWEEN 0 AND 1000000000000),
  demo_state TEXT NOT NULL DEFAULT 'pending' CHECK(demo_state IN('pending','ready','unavailable','expired')),
  demo_error TEXT NOT NULL DEFAULT '',
  demo_format TEXT NOT NULL DEFAULT '' CHECK(demo_format IN('','mp3','wav','m4a')),
  demo_bytes INTEGER NOT NULL DEFAULT 0 CHECK(demo_bytes BETWEEN 0 AND 20971520),
  demo_sha256 TEXT NOT NULL DEFAULT '',
  demo_audio BLOB,
  demo_retained_until TEXT,
  reconcile_state TEXT NOT NULL DEFAULT 'none' CHECK(reconcile_state IN('none','listed','absent','failed')),
  reconciled_at TEXT,
  reconcile_error TEXT NOT NULL DEFAULT '',
  delete_operation TEXT NOT NULL DEFAULT '',
  delete_error_code TEXT NOT NULL DEFAULT '',
  delete_attempts INTEGER NOT NULL DEFAULT 0,
  deleted_at TEXT,
  created_at TEXT NOT NULL,
  generating_at TEXT,
  generated_at TEXT,
  state_changed_at TEXT NOT NULL,
  updated_at TEXT NOT NULL);

CREATE INDEX speech_designs_owner ON speech_designs(tenant_id,created_by,alias,created_at);
CREATE INDEX speech_designs_due ON speech_designs(state) WHERE state='accepted';
CREATE INDEX speech_designs_demo_retention ON speech_designs(demo_retained_until) WHERE demo_state='ready';
CREATE UNIQUE INDEX speech_designs_inflight ON speech_designs(tenant_id,created_by,key_id,alias,display_name,prompt_sha256,preview_sha256) WHERE state IN('accepted','generating','previewing');

CREATE TABLE speech_design_selections(
  tenant_id TEXT NOT NULL REFERENCES tenants(id),
  created_by TEXT NOT NULL REFERENCES users(id),
  alias TEXT NOT NULL REFERENCES models(alias),
  request_id TEXT NOT NULL REFERENCES speech_designs(request_id),
  selected_at TEXT NOT NULL,
  selected_by TEXT NOT NULL REFERENCES users(id),
  PRIMARY KEY(tenant_id,created_by,alias));
CREATE INDEX speech_design_selections_request ON speech_design_selections(request_id);
```

- `voice_id` 在受理时为 `NULL`（厂商生成后回填）；SQLite 的 `UNIQUE` 允许多个 `NULL`，不会阻止多个在途受理。回填前还与 `speech_clone_jobs.voice_id` 交叉检查，冲突按未知处理，避免本地绑定歧义。厂商若在共享账号内返回已被本地其他租户/创建者绑定的 `voice_id`，同样按未知处理并记录冲突；产品不猜测跨租户共享厂商命名空间，也不让一处删除静默影响他人的候选绑定（R11 风险项）。
- 描述/试听文本只以 `prompt_encrypted`/`preview_encrypted` 暂存；`*_sha256` 与码位数用于幂等与展示。`demo_audio` 与密文列不出现在任何列表/详情/导出投影中。

### 5.3 受理事务与恢复

- 受理事务顺序：授权链 → 本地校验 → 设计能力/候选 → 生效字符价 → 幂等读回 → 生成 requestID → `seal` 两段文本 → `startCharacterRequest` → 插入设计行（`accepted`）→ 预占（试听字符 + 可选单价）→ 价格快照 → Key 级幂等声明 → 提交。任一步失败回滚，不触达厂商、不产生成功记录/音频/费用。
- `speechDesignWorker` 默认 2 秒节拍、每轮有界批次（沿用复刻 worker 的可注入节拍），只领取 `accepted` 行，网络调用严格在事务外；单次设计调用超时 120 秒，试听解码在内存完成。worker 不持有跨重启的在途内存状态，请求行 + 加密文本是唯一依据。
- 重启：`accepted→failed(speech_design_interrupted)` 并释放受理；`generating→creation_unknown`（请求 `submit_unknown`、`pending=1`）；`previewing→ready`（试听不可用，按已保存的 `usage_characters` 与单价结算费用并保持 `pending` 仅在无回执时）；`deleting→delete_unknown`；所有终态清空密文。恢复不自动重发、不自动删除厂商音色。
- 未派发的本地失败：worker 在出站前发现绑定上游停用/凭据不可用，落 `failed(provider_unavailable)` 并释放预占，不写费用；删除在出站前同样落 `delete_failed(provider_unavailable)`，候选保留但后续合成会在触达上游前因绑定上游不可用而拒绝。两者都不按“结果未知”计费。

## 6. 候选、选定与合成

### 6.1 状态机

```text
accepted ──worker──> generating ──明确成功──> previewing ──试听就绪/不可用──> ready
    │                     │
    │                     ├──明确拒绝──> failed
    │                     └──未知──────> creation_unknown ──check 命中──> ready
    └──重启/中断──────────> failed(interrupted)

ready/delete_failed/delete_unknown ──显式删除──> deleting ──> deleted | delete_failed | delete_unknown
```

- `ready` 与 `delete_failed` 可用于选定/合成；`accepted/generating/previewing/failed/creation_unknown/deleting/delete_unknown/deleted` 不可用。
- `creation_unknown` 只能由显式只读核对（命中→`ready`）或用户以新操作标识提交新设计来改变；旧记录保留。
- 删除未知后再次删除必须使用新操作标识；`voice_id` 一旦写入永不复用（表内唯一 + 厂商返回重复 ID 按未知处理）。

### 6.2 阶段与展示

- `accepted`：已受理，等待生成；`generating`：正在调用上游设计；`previewing`：已返回 `voice_id`，正在解码/校验试听；`ready`：可用。页面显示真实状态与已用时间（`created_at/generating_at/generated_at/state_changed_at`），不伪造百分比。
- 试听状态独立：`pending`（处理中）、`ready`（可回放）、`unavailable`（已生成但试听暂不可用，可选定/合成）、`expired`（过期，可合成）。

### 6.3 可用候选与选定

- 可用候选只包含 `ready`/`delete_failed`，按创建时间倒序；失败/未知/删除中/删除未知/已删除只出现在设计记录。
- 每个创建者+模型一个选定；选定/改选免费、不触达厂商、不写请求/费用；改选保留操作者与时间（选定行 + `console_audit`）。
- 选定候选进入 `delete_unknown`/`deleted` 时失效；没有有效选定不得合成。

### 6.4 合成解析

- 扩展 `speechVoiceOwnership` 窄接口为“私有音色解析”组合：先查设计能力、再查复刻能力；返回 `{source: cloned|designed, alias, upstream_id, provider_model}`、`system/owned/foreign` 分类与可用性。两个合成入口（同步/异步）继续只调用这一处，不直接读设计/复刻表。
- 设计音色的可用性检查：`tenant/creator` 归属、alias 一致、状态可用、存在有效选定、模型 `kind=speech` 且启用、文字设计能力开启、候选登记、路由/上游/凭据可用、Key 授权链通过。任何不满足在触达厂商前拒绝；他人音色统一 `not_found`；未选定返回 `speech_design_not_selected`。
- 通过后把 `admission.UpstreamID/RemoteModel` 固定为设计行绑定值；价格按该绑定上游的生效字符价；不静默改用其他候选/账号/音色。合成文本沿用既有语音文本上限（10,000 Unicode 码位）与字符计量；试听文本只用于设计，不因合成文本不同而重新设计。
- 流式与后台长文本对设计音色返回 `voice_mode_unsupported`（页面禁用）；至少同步即时朗读可用。系统音色查询失败不影响设计候选的选定与合成。厂商明确拒绝（如音色已不存在或已被厂商清理）按真实合成失败记录并提示重新设计/改选，不静默改变本地候选状态，也不承诺永久可用。
- 合成成功后账本与详情带 `voice_source=designed`；`voice_name` 保持空，不把显示名写入共享日志。

## 7. MiniMax 适配

### 7.1 `POST /v1/voice_design`

- 窄接口 `speechDesignProvider { designVoice(ctx, prompt, previewText) (speechDesignResult, speechDesignOutcome); deleteVoice(...); listDesignVoices(...) }`，由 `minimaxSpeech` 实现，构造点复用 `speechAdapterFor(upstreamID)`；绑定远端模型由生命周期用于记录与候选核对，不擅自加入厂商请求。
- 请求 JSON 只发送公开合同字段 `prompt`、`preview_text`；本产品本期不提供自定义 `voice_id`，默认不发送。绑定远端模型仅记录用于追溯与候选核对；若真实验证发现厂商要求 `model` 字段，按真实合同补充并更新设计，不预置猜测。
- 响应解析 `base_resp`、`voice_id`、`trial_audio`、`extra_info.usage_characters`、`trace_id`（存在时）。为满足 R5，`base_resp` **缺失**按未知处理（不能因 JSON 零值误判业务成功）；`voice_id` 去空白后非空、≤256 字节、无控制字符，否则未知。
- 超时 120 秒；响应体上限 `speechDesignResponseMaxBytes = 48 MiB`（20 MiB 音频的十六进制约 40 MiB 加信封）；超出按未知处理（可能已产生音色/费用）。
- 错误分类把复刻适配器中通用的“明确成功/明确拒绝/未知”HTTP 与传输判定提升为 `speech_policy.go` 的共享纯函数，复刻与设计共用，避免两份漂移；复刻现有分类行为不变。规则：4xx/明确非零业务码→明确拒绝；5xx、超时、断连、读错误、2xx 不可读→未知。`base_resp` 存在性要求由各能力决定：设计按 R5 要求存在（缺失→未知），复刻保持现状。厂商 `status_msg` 不存储、不投影。

### 7.2 `trial_audio` 解码与校验

- 去空白后按十六进制解码；拒绝奇数长度/非法字符；解码后 > `speechAudioMaxBytes`（20 MiB）为 `speech_design_trial_too_large`。
- 用既有纯函数 `speechCloneProbe`（同包内容识别、无 SQL/HTTP；如架构审查要求，可无行为变化地提取为共享 `speech_audio_probe.go`）识别 MP3/WAV/M4A 并要求正时长；不应用复刻样音的 10 秒–5 分钟时长边界。识别失败为 `speech_design_trial_invalid`。
- 成功则保存 BLOB、`demo_format`、`demo_bytes`、`demo_sha256`、`demo_retained_until = now + SpeechRetention`、`demo_state=ready`；失败/缺失则 `demo_state=unavailable` + 具体 `demo_error`，候选仍 `ready` 且可选定。不得因此重新设计或把候选标为失败。
- 试听端点按存储格式返回 `audio/mpeg`/`audio/wav`/`audio/mp4`，`Cache-Control: no-store`，回放不触达厂商；页面下载名使用同一格式扩展名（`.mp3/.wav/.m4a`），不强制 `.mp3`。

### 7.3 查询与删除

- `listDesignVoices`：`POST /get_voice`，body `{"voice_type":"voice_generation"}`；只解析 `voice_generation` 数组内的 `voice_id`。数组缺失/不可读 → 核对失败（状态不变），不得当作“为空/不存在”。
- `deleteDesignVoice`：`POST /delete_voice`，body `{"voice_id":<确切值>,"voice_type":"voice_generation"}`；成功必须 HTTP 2xx + `base_resp` 存在 + 业务成功。不得按 `voice_cloning` 或其他类型推断。
- 删除“未找到”语义未验证：任何明确非零业务码落 `delete_failed`，产品不据此判定“未创建/已删除”，不复用标识；UI 给出可读提示与重新设计建议。

## 8. 费用、额度与日志

### 8.1 受理与预占

- 设计请求 `usage_unit=characters`；共享 `admitReservation` 继续负责 tenant/key 激活、calls/RPM/并发/TPM（语音不适用）/硬软预算。预占金额 = 试听文本码位数 × 受理时租户字符费率 + 可选的每音色设计单价；超额在触达厂商前拒绝。
- 描述码位数（`prompt_characters`）只作记录与本地幂等，不进入计费口径；token 字段不适用。
- 明确失败释放预占且不写成功费用；额度恢复后下一次显式提交可成功；未知保持 `pending=1`，不伪造 0。

### 8.2 结算矩阵

| 厂商结果 | 请求状态 | 设计状态 | 费用条目 | pending |
|---|---|---|---|---|
| 成功 + 试听字符回执 | `success` | `ready` | `speech_design_preview`（字符，快照费率） | 0 |
| 成功 + 回执 + 配置单价 | `success` | `ready` | 上条 + `speech_design_voice_fee` | 0 |
| 成功 + 无回执 + 配置单价 | `success` | `ready` | 仅 `speech_design_voice_fee` | 1（试听字符费未知） |
| 成功 + 无回执 + 无单价 | `success` | `ready` | 无 | 1（未知/待确认） |
| 单价为 0 | `success` | `ready` | `speech_design_voice_fee` fee=0，来源可辨 | 按回执 |
| 明确拒绝 | `upstream_failed` | `failed` | 无 | 0（释放） |
| 未知 | `submit_unknown` | `creation_unknown` | 无 | 1 |
| 受理中断（未派发） | `canceled` | `failed` | 无 | 0（释放） |
| 核对命中未知候选 | `success` | `ready` | 配置单价时写 `speech_design_voice_fee`；字符回执仍未知 | 1（字符费待补录） |
| 试听解码失败/缺失 | `success` | `ready` | 按回执/单价规则 | 按回执 |

- 计费规则归属 `speech_accounting.go`：新增 `speechDesignChargesFor(usage, voicePrice, costRate, feeRate)`，序号/原因/依据只在该处决定，存储按计划写入。原因字面量：`speech_design_preview`、`speech_design_voice_fee`、`speech_design_reconciliation`。
- 结算事务原子写：request 终态、设计状态、费用条目、`admissions.pending/fee_reserved` 与响应投影，避免二次读回。

### 8.3 费用投影

- 设计投影必须同时给出：`preview_fee_status`（`confirmed|unknown`）、`preview_fee_micro_usd`（无回执为 `null`）、`voice_fee_micro_usd`（未配置为 `null`、`0` 为显式免费）、`fee_micro_usd`（已知条目合计，无条目为 `null`）、`fee_source`（`provider_receipt`、`provider_receipt+configured_voice_price`、`configured_voice_price`、`reconciliation`、`unknown`、`not_charged`）与 `fee_status`。
- 页面文案：两者都无 → “未知/待确认”；仅单价 → “试听字符费未知/待确认；设计单价已配置（X）”；仅字符回执 → 字符费；两者都有 → 合计与来源；单价 0 → “显式免费（0）”。不得把部分已知呈现为完整最终费用。

### 8.4 补录

- `reconcileSpeechSynthesis` 增加 design 判别（按 `speech_designs.request_id` 存在），允许态沿用 `success/upstream_failed/stopped` 与 `pending=1`；`writeSpeechReconciliation` 增加 design 分支，写 `speech_design_reconciliation` 并更新设计行 `usage_characters`。平台管理员、依据、账期关闭与 revision 规则不变；未知设计在补录前不伪装成功。

### 8.5 日志与账本

- `enrichSpeechRows` 增加 `enrichSpeechDesignRows`：对设计请求行写 `operation_type=speech_design_create`、`voice_source=designed`、`design_state`、`preview_characters`、`demo_state`、`demo_retained_until`、`provider_model`，以及可用时的 `audio_path=speech/designs/{id}/trial` 与 `audio_state/retained_until`；账本详情另带 `fee_source`/`preview_fee_status`/`voice_fee_micro_usd`，供从日志进入时核对。对使用设计音色的合成行写 `voice_source=designed`。不投影显示名、描述、试听文本、密文或 BLOB。请求详情继续使用既有 `request_prices` 费率快照（字符成本/租户字符价）与 `charge_entries` 来源；设计行按试听字符、合成行按合成字符展示。
- 列表/详情/导出/账单不改字符口径：设计请求与合成请求各恰好一条 `requests` 行，`usage_unit=characters`，token 列显示“不适用”；设计、合成、复刻的 `operation_type`/`voice_source` 可区分。共享账本详情的试听/下载按 `audio_format` 选择扩展名（设计试听可为 mp3/wav/m4a，合成固定 mp3），不把设计试听强制标成 mp3。
- 浏览、刷新、轮询、试听回放、选定/改选、查看失败均不产生请求行或费用行；只有显式删除/核对会触达厂商（核对为只读且不计费）。

## 9. 音频保留、隐私与证据

- 设计试听与后续合成音频分别写各自 BLOB、分别按 `Config.SpeechRetention`（默认 24 小时）保留；启动与周期清理把 `ready` 且到期的 `demo_audio` 置空、`demo_state='expired'`，只改 BLOB/状态，不改请求/费用/受理；读取到期返回 `410 speech_audio_expired`。候选与删除记录不因音频过期消失；设计记录（成功/失败/未知/删除）不因删除或清理被物理删除。
- 删除候选不删除未过期试听/合成音频、历史请求与费用；不自动删除厂商侧可能存在的设计音色；只由创建者显式删除。
- 隐私：描述、试听文本、显示名不进入日志/审计/导出/URL/浏览器持久存储/证据；描述/试听文本只在受理到调用之间加密保存，调用开始即清空；十六进制、厂商原始响应、凭据、上游地址不出现在页面、错误、日志、证据或公开产物。测试只用授权素材、隔离临时目录与随机端口。
- 受控夹具显式标注为测试上游；真实私有组只由测试进程读取授权配置，报告只含脱敏模型、账号能力核对方式、描述/试听长度（不附原文）、脱敏 `voice_id`、两次请求标识/状态/字符用量/费用或未知/耗时、试听字节数与可取回状态、删除结果；缺失时逐项 Blocked/Not Run。

## 10. 架构边界与 `architecture.json`

- 新增 Go 文件全部位于既有 `internal/relay/*.go`（`speech_design_policy.go`、`speech_design_schema.go`、`speech_design_provider.go`、`speech_design_store.go`、`speech_design_lifecycle.go`、`speech_design_worker.go`、`speech_design_api.go`），归属现有 `relay` 模块；新增前端文件 `web/src/features/speech-design.tsx` 归属 `console-features`。没有新增顶层包、构建入口或跨模块目录，因此 `architecture.json` 的 `source_roots`、`modules`、`exclude` 不需新增条目；架构审查核对这些声明仍成立即可（AC-9）。若实现过程中确实新增了模块目录或包边界，必须先在 `architecture.json` 登记并运行 `make architecture-check`，不得先合入未登记边界。
- 职责划分沿用第 18/22 项：`speech_design_policy.go` 冻结规则（输入边界、状态词表、可用/可删除判定、错误映射、指纹、费用待确认判定），不含 SQL；`speech_design_schema.go` 单一 schema 12 步骤；`speech_design_store.go` 持有四张表全部运行期 SQL、操作级原子受理/结算/恢复/清理/投影；`speech_design_lifecycle.go` 只通过窄 provider 接口排序授权、一次设计、试听解码、删除与只读核对，不含 SQL；`speech_design_worker.go` 只做有界节拍；`speech_design_provider.go` 只做 wire；`speech_design_api.go` 只做传输。
- 受影响共享组件/接口（研发需重点回归）：
  - `speechVoiceOwnership` 私有音色解析窄接口（扩展设计来源，两个合成入口共用）。
  - `admitSpeechSynthesis` / `speechPriceFor` / 共享受理与 `generation_operations`（新增设计分支，不改变既有 token/语音路径）。
  - `enrichSpeechRows`、`reconcileSpeechSynthesis`、`writeSpeechReconciliation`（新增 design 判别）。
  - `console_api.go` 的已知资源表与 `manageModelFinance`（新增 `speech-design`）。
  - schema 初始化/升级/备份/恢复/`deploy-contract` 与 `cmd/model-relay/deployment_test.go`。
  - `#/speech` 页面、模型页编辑器、`web/src/shared/error-codes.ts`。
- 受影响旅程：语音页三来源（系统/复刻/设计）、模型托管配置、请求日志/用量/账单、真实私有语音组、390px 侧边栏。既有 chat/SSE、embeddings、视频、Playground、Keys、租户/角色、预算/限流、日志/导出、系统音色、复刻、即时/流式/长文本语音与 schema 生命周期不得回归。
- 本轮只核对 `architecture.json` 文件内容与改动落点；本地 `python3 -I .harness/archcheck/inspect_project.py` 因 `.harness/archcheck` 依赖未安装（缺少 `@vue/compiler-sfc`）返回 `incomplete`，不作为通过证据。流水线架构审查使用安装后的工具执行，研发在改动边界后运行 `make architecture-check`。

## 11. 测试与验证设计（不改变 AC 编号）

### 11.1 受控回归

- `internal/relay/speech_design_test.go`（沿用既有 relay 测试分组）：受控 HTTP 上游显式标注为测试上游，覆盖设计成功（`voice_id` + 可解码 hex）、`trial_audio` 损坏/超大/缺失、`base_resp` 业务拒绝/缺失、鉴权/余额/限流/参数错误、超时/断连/不可判断 5xx/缺 `voice_id`、幂等/并发双击/双标签、选定/改选/重复选定、用选定候选合成不同文本、删除成功/明确失败/未知/未找到、只读核对命中/未命中/失败、试听到期/重启、跨租户/跨用户拒绝、正常额度/超额/额度恢复与成功/失败/未知费用。
- 断言厂商命中计数：设计提交、选定、回放、刷新、轮询、查看失败不增加设计调用；删除/核对只增加对应调用；未选定/跨上游/未开启/未授权/未定价组合在触达厂商前拒绝（命中数 0）。
- schema 12：`init` 新装、11→12 升级（先备份、失败保留源数据）、备份/恢复、`serve` 门槛、重启恢复；不复用演示数据。
- 字节与脱敏断言：日志/导出/详情不含描述、试听文本、十六进制、原始响应、凭据或本机路径；试听端点返回可播放字节且不再调用上游。

### 11.2 React 组件

- `web/tests/speech-design.test.tsx`：输入边界与计数、空/超限/控制字符本地拒绝并保留输入、提交 `Idempotency-Key` 复用、能力关闭/未定价/Key 未授权空态与原因、选定/改选只发选定请求、试听只发音频 GET、切换租户/Key/模型清空并丢弃迟到响应、设计来源替换合成音色、显示名中性标签、费用三态文案。
- 既有 `web/tests/speech.test.tsx`、`speech-clone.test.tsx`、`speech-audio.test.ts` 保持通过；新增断言不得放宽既有行为。

### 11.3 真实 Go 浏览器旅程

- 扩展 `tests/browser/console.mjs` 与受控上游 `tests/browser/console.go`：新增 `/v1/voice_design`（返回十六进制受控音频）、`/v1/get_voice` 的 `voice_generation` 分支、`/v1/delete_voice` 类型断言与计数器（`speech_design_creates/checks/deletes`）；`GET /v1/design-trial` 不需要（试听来自响应）。
- 旅程阶段：配置设计能力/候选/单价 → 输入描述与试听文本 → 提交并轮询到 `ready` → 回放试听（设计调用计数不变）→ 显式选定（无请求/费用行）→ 用选定音色合成另一段文本（独立请求）→ 日志区分设计/合成 → 删除并核对不可用 → 试听不可用仍可选定合成 → 未知状态与显式重试 → 1280/1440/390 三视口；保留既有侧边栏行为。
- 断言设计/合成各一条记录、`voice_source`/`operation_type` 正确、选定/回放无新增请求行或费用行、重复提交至多一次厂商调用。

### 11.4 真实 MiniMax 私有组

- `tests/realprovider/realprovider_test.go` 新增 `TestRealProviderSpeechDesignPrivateReference`；`tests/change-rules.json` 新增 post 组 `real-speech-design-private`（命令 `go test -count=1 -v ./tests/realprovider -run TestRealProviderSpeechDesignPrivateReference`，`requires_env=REALPROVIDER_SPEECH_DESIGN_ENV_FILE`，`report_env=REALPROVIDER_SPEECH_DESIGN_REPORT`，`report_name=real-speech-design.md`，`default_path=test-results/private/minimax-tts-design.env`）。
- 流程：只读 `get_voice(voice_type=voice_generation)` 核对账号/模型能力 → 真实描述 + ≤500 试听文本设计 → 轮询到终态 → 产品内试听并记录字节 → 显式选定 → 用同一 `voice_id` 合成一段**不同**文本 →（授权与合同允许时）删除并核对不可复用。无自动重试；账号/模型/权限不支持时逐项 Blocked/Not Run，传输不可达需有直连探测证据才记 Blocked；受控结果不冒充真实能力。真实产品入口的脱敏截图/记录与报告一并保存，截图不得出现描述/试听文本、十六进制、凭据或本机路径。
- 报告脱敏字段见 §9；`tests/README.md` 登记新组与默认配置路径。

### 11.5 选测与文档

- 新文件均落在既有选测规则：`internal/relay/*.go` → `go-relay` + `browser-console-quick`；`internal/relay/*_test.go` → `go-relay`；`web/src/features/**` → `node-react-components` + `browser-console-one-width`；`web/tests/**` → `node-react-components`；`tests/browser/**` 与 `tests/realprovider/**` 已有分组。新增 post 组登记到 `tests/change-rules.json`；无需新增受控模块规则。
- 文档：`docs/engineering/sqlite-lifecycle.md`（schema 12/六命令/升级恢复/重启守恒）、`docs/engineering/console-architecture.md` §7、`tests/README.md`（真实设计组）。
- `make verify-change` 由平台固定回归执行；本节点不运行、不声明通过。实现记录需把 AC-1～AC-10 映射到上述持久测试与实际回执。

### 11.6 AC 落点

| AC | 主要设计落点 |
|---|---|
| AC-1 | §3.1/§3.4、§4.1、§4.7、§6.4、§10 |
| AC-2 | §3.1/§3.2、§4.2、§4.6、§6.2 |
| AC-3 | §5.3、§6.1、§6.2、§7.1、§7.2、§9 |
| AC-4 | §3.1、§4.4、§6.3、§6.4、§8.5 |
| AC-5 | §4.1/§4.4/§4.5、§9、§11.1 |
| AC-6 | §4.5、§5.3、§6.1、§7.3、§9 |
| AC-7 | §8.1–§8.5、§11.1 |
| AC-8 | §9、§11.1、§11.4 |
| AC-9 | §10、§11.3–§11.5 |
| AC-10 | §5.1、§10、§11.2–§11.5、§12 |

## 12. 风险、未决与交接

- **真实能力未验证**：账号是否开通 `voice_design`、所选模型是否支持、真实费率、`trial_audio` 实际格式/大小、`base_resp`/`usage_characters`/`trace_id` 字段、删除“未找到”语义均无真实证据。真实运行缺失时按 Blocked/Not Run 记录；受控夹具不得替代。
- **试听格式风险**：产品只接受内容识别为 MP3/WAV/M4A 的试听；若真实 `trial_audio` 是其他容器，候选仍可用但试听会暂不可用，真实报告需如实记录，是否扩展格式以真实回执为据，不预置宽松猜测。
- **严格 `base_resp` 判定**：设计要求 `base_resp` 存在，比复刻更严格（避免 JSON 零值误判成功）；若厂商真实成功响应省略该字段，会落未知，需要真实验证确认并在报告说明。
- **选择审计可见性**：选定行的操作者/时间同时写 `console_audit`，租户管理员可在既有租户审计中看到设计请求标识（不含描述/试听文本/显示名）；这是既有审计可见性，不扩大候选内容权限。
- **schema 12 契约硬编码**：`cmd/model-relay/main.go` 的 `upgrade_from`/`backup_schemas`/`restore_schemas` 与 `deployment_test.go` 的数组长度必须同步更新，否则部署契约测试会失败；研发需在同一变更中处理。
- **未决**：真实账号/模型权限、真实费率与回执字段、`trial_audio` 容器、删除未找到语义、设计/删除是否支持自定义 `voice_id` 的真实合同。均不阻塞本设计；由研发/QA 用授权私有配置补充，缺失时如实 Blocked。
- **交接**：设计就绪，交研发实现。实现必须保持 AC-1～AC-10 编号与需求 §2.1 的公开合同事实；不得把选定当作生成、不得把查无当作未创建、不得把部分已知费用呈现为完整最终费用、不得在日志/证据出现描述/试听文本/十六进制/原始响应/凭据。本节点未实现、未运行回归、未发起真实厂商请求，不声明任何 AC 通过。
