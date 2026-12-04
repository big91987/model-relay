# Issue #182 设计方案：支持授权样音创建专属音色并朗读新文本

- Run：`eaf5894eafeacd6ad87b72e1f8ddf73f`；节点 design；执行 4；日期 2026-12-04
- 基线：main `8225e731f254a95f3c1d8fb085190cead59033c0`（第 18 项同步语音、第 20 项流式朗读、第 21 项后台长文本均已合入；当前 schema 10）
- 需求：同目录 `requirements.md`（执行 3）。AC-1～AC-10、R1～R13 原样引用，本文不重写验收标准；本文给出落点、契约、状态、失败与证据边界，用例编写与执行留给研发。
- 协议依据：需求 §2.1 已由用户核对官方公开合同；本轮用户补充确认：文件删除为 `POST /v1/files/delete` 的 JSON（`file_id` 整数、`purpose=voice_clone`，须同时核对 HTTP 与 `base_resp` 业务状态）；音色删除为 `POST /v1/delete_voice`（`voice_type=voice_cloning`，删除后标识不可复用）；`POST /v1/get_voice` 可用 `voice_type=voice_cloning` 查询，但新音色在成功用于合成前可能不出现，**查无不能证明创建未发生**，且厂商可能回收长期未使用的复刻音色。上述均为公开合同，不是账号授权或真实回执证据。
- 结论：**Ready for Development**。本期是既有语音管理面能力的明确新增路径：不新增公共 `/v1` API、不新增进程或存储引擎；schema 10→11 增加音色复刻配置、候选登记、创建尝试/音色与清理状态。即时朗读、流式朗读、后台长文本、系统音色与视频等既有语义不变。
- 证据边界：本节点未向任何厂商发起请求、未读取业务凭据或真实样音。真实上传→复刻→试听→用同一 `voice_id` 合成不同文本→删除，必须由实施/QA 用授权私有配置与已授权样音单独运行；缺失时如实记录 Blocked/Not Run，受控夹具不能替代真实能力。

## 1. 设计结论

1. **D-1 同页独立“专属音色”区域，不改既有提交方式。** `#/speech` 页保留“即时朗读（同步/流式）”与“后台长文本配音”两个提交方式；在表单上方新增独立“我的专属音色”区域，内含创建表单、创建记录列表与详情。语音表单新增“音色来源：系统音色 / 我的专属音色”，专属音色只用于**即时同步生成**（页面以 `stream=false` 提交，完成后用产品音频端点播放/下载）；流式与后台长文本组合在页面禁用、服务端在触达上游前拒绝。系统音色的即时/流式行为不变（R1、R6、AC-1、AC-4）。
2. **D-2 一次提交、两个可观察阶段、服务端持久推进。** `POST /admin/api/speech/clones` 用 multipart 接收并本地校验样音与元数据，在**受理事务**内写 `requests`、`speech_clone_jobs`、费率快照、预占与 Key 级幂等声明并提交，返回 `202` 的创建记录（状态 `accepted`）。独立的有界 worker 负责“上传厂商样音 → 复刻 → 服务端取回试听 → 可用”，每阶段先写状态再发请求；页面轮询创建记录看到真实阶段与时间，不显示虚构百分比（R3、R4、AC-2、AC-3）。
3. **D-3 样音本体不长期保存、不进日志。** 样音流式写入 `DataDir/speech-clone-tmp` 下的 0600 临时文件（目录 0700），服务端按内容识别格式并解析真实时长；上传厂商调用结束后立即删除本地字节；启动时清空该目录。仓库、SQLite、日志、审计、导出、浏览器存储、URL 与截图都不保存样音本体或文件名；创建记录只保留格式、时长、字节数、SHA-256（哈希不对外投影）与授权声明（R3、R9、R11、AC-2、AC-5）。
4. **D-4 授权声明在受理事务内固化。** 表单必须显式确认“已获得该样音中说话人的使用授权”（版本 `voice_clone_v1`）。服务端要求确认属于当前会话、当前租户与所选模型，缺少或不匹配在受理前拒绝；记录确认人、租户、时间与声明版本，不保存样音内容用于证明（R3、AC-2）。
5. **D-5 模型级能力登记默认关闭，候选逐个核对。** 新增 `speech_clone_profiles`（alias 主键、enabled、可选每音色单价、revision）与 `speech_clone_candidates`（alias+upstream 是否已核对支持复刻）。目录只把“模型已开启 + 至少一个已登记且当前可用候选 + Key 已授权 + 字符单价已发布”的模型列为可创建；创建只使用已登记候选，按 `priority DESC, weight DESC, upstream_id ASC` 确定性绑定，失败不切换候选、上游或账号（R1、R2、AC-1）。
6. **D-6 创建绑定上游与模型快照，后续不重选。** 创建记录保存 `upstream_id`、`provider_model`、生成的 `voice_id` 与 Key 标识。本次尝试内上传、复刻、试听取回、删除与后续合成只使用这条绑定；合成遇到绑定上游停用/凭据失效/不可达时明确失败，不参与通用候选路由或故障切换（R1、R6、R8）。
7. **D-7 生成的 `voice_id` 永不复用。** 产品生成 `mrvc` + 24 位小写十六进制（共 28 位，英文字母开头，仅字母/数字），满足公开格式约束；创建记录保留后 `voice_id` 在本地唯一，删除后仍保留记录，后续新尝试一律生成新标识。产品不接受用户自定义 `voice_id`，显示名仅作展示（R5、R8、AC-6）。
8. **D-8 三分法结算：成功 / 明确失败 / 结果未知。** 只有厂商明确成功（上传返回整数 `file_id`、复刻成功返回 `demo_audio`、删除 `base_resp.status_code=0`）或明确业务/HTTP 拒绝才落为成功/失败；超时、断连、响应缺失、无法判断的 5xx、2xx 但缺关键字段、出站调用与落库之间重启，一律落为“创建结果未知”或“删除结果未知”，持久化并禁止自动重发。用户必须以**新操作标识**才能再次创建；旧未知记录保留（R5、R7、R8、AC-3、AC-6）。
9. **D-9 试听 URL 只由服务端即时取回。** 复刻成功响应中的 `demo_audio` 只在内存中使用：经既有 `Policy.SupplierLink` 判定（HTTPS；受控/私有 HTTP 只允许与绑定上游同源）、复用不接受重定向的 provider client、30 秒超时、上限 20 MB，字节校验为 MP3 后写入创建记录的受控 BLOB；厂商 URL 不落库、不进浏览器、日志、导出、证据或错误文案。取回失败仍保留“音色已创建、试听暂不可用”，音色可用于合成，不自动重新复刻（R4、R11、AC-3）。
10. **D-10 删除三态、试听/合成音频独立保留。** 只有创建者能删除自己的音色；删除使用绑定上游，成功才落“已删除”，失败保留“可用但删除失败”，结果未知落“删除结果未知”并在核对前禁止合成。创建试听音频与后续合成音频分别存入创建记录与 `speech_syntheses`，都按 `--speech-retention`（默认 24 小时）过期；删除音色不删除历史请求、费用或未过期音频（R8、R9、AC-6）。
11. **D-11 账务分两条可分辨请求。** 创建（含试听）是一条 `usage_unit=characters` 的请求：试听字符费按厂商回执与受理时费率快照结算；可选的每音色单价作为单独费用条目，来源可辨。后续合成是另一条请求，使用同一 `voice_id` 但独立请求标识、字符依据与回执。未取得回执且无配置单价时显示“未知/待确认”，不写 0、不用输入字符或估算冒充；token 字段不适用（R10、AC-7）。
12. **D-12 只读核对不改变“未知不重发”原则。** 对 `creation_unknown` 提供创建者触发的只读“核对”：调用 `get_voice(voice_type=voice_cloning)` 仅检查本产品生成的 `voice_id` 是否出现。出现则可确认音色已创建并转为可用（试听暂不可用）；未出现**不能**证明失败，保持未知；核对失败不改变状态。任何核对都不自动重发复刻、不复用旧 `voice_id`（R5、AC-3）。
13. **D-13 受控与真实证据分离。** 受控复刻夹具显式标注为测试上游，覆盖上传、复刻、试听、失败、未知、幂等/并发、删除三态、清理、重启与跨租户；真实 MiniMax 使用 `real-speech-clone-private` 私有组与已授权样音单独运行，缺失即 Blocked。受控结果不冒充真实账号能力；公开产物不含样音本体/文件名、厂商 URL、原始响应、凭据、试听或合成原文（R12、AC-8）。

## 2. 范围、复用与不变量

| 需求差距 | 设计落点 | 复用/改动 |
|---|---|---|
| 无声音复刻能力登记 | §4.1、§5.2、§6 `speech_clone_profiles` / `speech_clone_candidates` + 管理端点 + 模型页编辑器 | 新增；复用平台管理员权限、`models.kind=speech`、审计 |
| 无样音上传、时长/格式/大小校验 | §4.2、§5.1、§6 临时目录 + 纯 Go 探测 + 前端同规则预检 | 新增；复用 `Config`、`DataDir`、0600/0700 权限纪律 |
| 无创建尝试/专属音色状态 | §4.3、§4.4、§6 `speech_clone_jobs` + worker + 启动恢复 | 新增；复用受理/`generation_operations`/请求日志/保留 worker |
| 无复刻厂商协议 | §7 `files/upload`、`voice_clone`、`demo_audio` 取回、`delete_voice`、`files/delete`、`get_voice` | 新增 `speech_clone_provider.go`；沿用 `speechAdapterFor`、出站策略、`speechMP3` |
| 无专属音色目录与合成解析 | §4.5、§5.1 `voices` 端点 + 合成受理分支 | 修改 `speech_store.go` 的受理路径；系统音色路径不变 |
| 无创建/合成费用区分 | §4.6、§5.2 创建请求 + 合成请求、费用条目、日志 enrichment | 扩展 `accounting.go` 预留适配与 `console_summaries` 投影；不改 token 计量 |
| 无样音/厂商文件清理 | §4.7、§6.1、§6.3 worker 清理 + 启动清扫 | 新增；复用保留 worker 节拍 |
| 无真实/受控复刻证据 | §9 受控夹具、`real-speech-clone-private`、变更选测登记 | 扩展 `tests/browser`、`tests/realprovider`、`tests/change-rules.json`、`tests/README.md` |

已确认复用、本次不重做：租户/角色/Key 生命周期/开发者指派、双层模型授权、`kind=speech` 能力元数据、系统音色查询与缓存、确定性候选、字符单价与整数微美元、共享受理（calls/RPM/并发/预算）、`generation_operations` 幂等、请求日志/导出/用量/账单、24 小时保留、启动/周期清理、React 控制台骨架与 390px 导航、`architecture.json` 现有模块声明。

本次不新增公共协议、独立进程、消息队列或第二套存储；不改变即时/流式/后台长文本、chat/SSE、embeddings、视频任务、系统音色与既有账务语义。

## 3. 信息架构与界面

### 3.1 `#/speech` 页面

- 顶部保留现有“提交方式”单选（即时朗读 / 后台长文本配音）。在其上方新增“我的专属音色”卡片，包含：
  - **创建表单**（默认折叠，按钮“创建专属音色”展开）：语音模型、本次 Key、显示名、样音文件、试听文本、授权声明复选框、提交按钮。模型只列 `kind=speech`、当前租户已授权、Key 可用、目录 `speech_clone_enabled=true` 且字符单价已发布者；Key 只列对该模型可用者。空态写明具体原因（未开启复刻 / 未登记候选 / 未授权 / 未定价 / 上游不可用），不注入演示音色。
  - **创建记录列表**：时间、显示名、`voice_id`（技术标识）、模型、状态、试听、费用、操作（详情 / 试听 / 删除 / 只读核对）。列表只含当前租户 + 当前创建者的记录；无数据时显示真实空态。
  - **详情抽屉**（复用原生 `<dialog>`）：请求标识、状态、阶段时间线、模型/绑定上游（按既有脱敏口径）、显示名、`voice_id`、样音格式/时长/字节数、试听字符、字符用量、平台费用与来源（含复刻单价）、试听可取回状态、样音文件清理状态、失败原因与恢复操作、“在调用日志中核对”。
- 语音表单新增“音色来源”单选：`系统音色`（默认）与 `我的专属音色`。选择专属音色时：
  - 独立加载 `GET /speech/clones/voices?tenant=&key=&alias=`，只列当前创建者、当前模型、状态可用的音色；显示名 + `voice_id`，不混入系统音色目录。
  - 系统音色查询失败只影响系统音色区；专属音色仍可选并合成。
  - 后台长文本模式与专属音色组合禁用，并显示“后台长文本暂不支持专属音色；请改用即时朗读”。切换到后台模式时若当前来源为专属音色，自动切回系统音色并清空专属音色选择，不自动提交。
  - 选择专属音色时，即时朗读改用同步生成：`POST /speech/syntheses` 带 `stream=false`，页面显示“同步生成中”与已用时间，成功后用 `GET /speech/syntheses/{id}/audio` 播放/下载；不提供流式停止语义（同步请求不可中途停止）。流式与后台长文本组合被禁用并说明原因，服务端同样在受理前拒绝。这样只启用已由真实私有测试覆盖的同步路径；流式专属音色留待后续真实验证。
  - 系统音色继续使用既有流式/停止行为；专属音色的结果卡与系统音色结果卡区分来源，并给出独立的合成请求标识。
- 文本、参数、音色、Key、模型沿用现有校验；专属音色选择不同文本无需服务端额外比较（试听原文不长期保存），页面提示“建议朗读与试听不同的文本”，不伪造差异校验。
- 创建表单校验失败时保留已填写的显示名、试听文本、模型与 Key，并保留内存中的已选文件供修正后重试；本地错误为字段级中文。提交成功后清空原生文件输入与本地对象 URL，只显示“已选择样音（格式/时长/字节数）”，不长期展示文件名。
- 切换租户/Key/模型时：清空文件选择与本地对象 URL、创建表单、创建记录列表、详情、专属音色列表与选择、在途轮询/查询，递增 epoch 使迟到响应不回填；切换不取消服务端创建或删除，也不删除既有记录。迟到响应、旧异常与旧 finally 不得修改新范围的状态。
- 390px：创建表单标签与控件纵向排列，文件输入占满宽度；记录表放入 `role="region" aria-label="专属音色创建记录"` 的横向滚动容器（沿用视频页模式）；详情对话框沿用现有滚动锁与焦点处理；状态、按钮和错误均有可聚焦标签，不以颜色单独表达。
- 可访问性与数据属性：`data-speech-clone-section`、`data-speech-clone-form`、`data-speech-clone-model`、`data-speech-clone-key`、`data-speech-clone-name`、`data-speech-clone-file`、`data-speech-clone-demo-text`、`data-speech-clone-consent`、`data-speech-clone-submit`、`data-speech-clone-record` / `data-speech-clone-id`、`data-speech-clone-state`、`data-speech-clone-demo-audio`、`data-speech-clone-detail`、`data-speech-clone-delete`、`data-speech-clone-check`、`data-speech-source`、`data-speech-clone-voice-select`。

### 3.2 创建阶段与用户可见文案

| 记录状态 | 页面文案 | 可执行操作 |
|---|---|---|
| `accepted` | 已受理，等待上传样音 | 取消创建（仅受理未被 worker 取走时有效）；刷新 |
| `uploading` | 正在上传样音到上游 | 刷新；不可取消（可能已产生厂商文件） |
| `uploaded` | 样音已上传，准备复刻 | 刷新 |
| `cloning` | 正在复刻音色 | 刷新；不可取消（可能已产生音色） |
| `fetching_demo` | 复刻成功，正在取回试听音频 | 刷新 |
| `ready` | 可用（试听就绪 / 试听暂不可用） | 试听、用此音色同步朗读、删除、查看日志 |
| `failed` | 失败（原因 + 纠正） | 用新操作标识重试、换模型/Key、缩短试听文本、联系管理员 |
| `creation_unknown` | 创建结果未知（可能已产生文件/音色，可能计费；未自动重试） | 刷新、只读核对、以新操作标识重新创建（会生成新 `voice_id`） |
| `deleting` | 正在删除音色 | 刷新 |
| `delete_failed` | 删除失败；音色仍可用 | 重试删除（新操作标识）、继续使用 |
| `delete_unknown` | 删除结果未知；已禁止合成 | 刷新、重试删除（新操作标识）、联系运营者 |
| `deleted` | 已删除；标识不再可用 | 查看历史请求/费用/未过期音频 |

- 阶段时间线只显示服务端记录的真实时间与已用时长（受理、上传完成、复刻开始/完成、试听取回、状态变更）；没有真实进度百分比。
- `ready` + `demo_state=unavailable` 时试听按钮禁用并显示“试听暂不可用（音色已创建）”，提供“用此音色同步朗读一段文本试听”；不重新拉取厂商 URL、不自动重新复刻。
- 失败按 R7 分类给出简体中文原因与可执行操作；错误不含上游地址、厂商 URL、原始响应、样音或原文。
- 详情中的样音清理状态单独展示：`未上传 / 待清理 / 已清理 / 清理失败 / 清理结果未知 / 保留待核对`；音色删除状态与样音文件清理状态互不替代。

### 3.3 模型页配置

- 对 `kind=speech` 的模型行新增“音色复刻配置”操作（与“长文本配置”并列）。先读取 `GET /admin/api/models/{alias}/speech-clone`，再打开编辑器：
  - 开关“开启声音复刻”（默认关闭）；
  - 可选“每音色复刻单价（微美元，留空表示未配置）”，`0` 表示显式免费，与空值不同；
  - 候选多选：列出该模型全部路由候选（服务名 + `upstream_id` + 远端模型），只勾选“已用真实账号/合同核对支持复刻”的候选；至少勾选一个才能开启。
- 保存发送 `expected_revision`；冲突按共享编辑器路径提示。帮助文案明确：勾选是运营者的能力声明，不证明账号永久授权；创建只用勾选候选，失败不切换；关闭后新创建和既有音色的合成都会在触达上游前拒绝，但创建者仍可删除自己的音色。
- 目录投影只供页面筛选，配置端点才是权威；低版本 schema 返回 `410 storage_schema_required`。

## 4. 领域规则

### 4.1 能力登记、候选与创建入口

- 无 `speech_clone_profiles` 行或 `enabled=0` → 未开启。候选行 `enabled=1` 且该 alias 的路由候选存在、上游启用且凭据非空，才算“当前可用候选”。
- 角色：创建、取消、只读核对、删除必须由租户 `administrator` 或 `developer` 发起，且开发者必须持有被指派且可用的 Key；`finance` 只读，任何变更收到 `403 forbidden`，不能上传、创建、使用或删除音色。读取自己的创建记录/音色目录允许所有租户角色，但财务通常没有记录；试听/合成请求与音频仍按既有账本可见性。
- 创建候选选择（纯规则，单一入口 `speechCloneCandidate`）：
  `profile.enabled=1 AND candidate.enabled=1 AND models.enabled=1 AND models.kind='speech' AND route_candidates.enabled=1 AND upstream.enabled=1 AND length(upstream.token)>0`，按 `route_candidates.priority DESC, weight DESC, upstream_id ASC` 取第一条；没有候选返回 `speech_clone_candidate_required`，不触达厂商。**不跨候选重试。**
- 合成时必须复核：音色属于当前租户与创建者、状态可用（`ready` 或 `delete_failed`）、模型 alias 与音色绑定 alias 一致、`profile.enabled=1`、该 `upstream_id` 的 clone 候选仍登记且启用、该 alias 的 `route_candidates` 仍包含该上游且启用、绑定上游行仍启用且凭据可解封、Key 可用且已授权该模型、该 alias+`upstream_id` 有生效字符价。任一不满足在触达厂商前拒绝，错误为可读中文；不静默换模型/上游/音色。
- 删除不要求 clone 开关仍开启，但要求创建者身份、租户成员、当前可用 Key、绑定上游行存在且凭据可解封；这样管理员关闭能力不会让用户无法清理自己的音色。

### 4.2 样音上传、校验与临时存储

- 客户端与服务端都校验：
  - 格式：按内容识别 MP3 / M4A / WAV；扩展名与 MIME 仅作提示，不作为依据。其他格式、空文件、无法解析、伪装扩展名一律拒绝。
  - 时长：**10.000 秒 ≤ 时长 ≤ 300.000 秒**；9.999 秒或 300.001 秒拒绝。按文件真实容器/帧计算，不用文件大小估算。
  - 大小：**1 ≤ 字节 ≤ 20,000,000**（10 进制 MB）；0 字节或 20,000,001 字节拒绝。请求体上限为样音上限 + 256 KiB 元数据，超出返回 `413`。
- 服务端探测（新增纯规则/解析文件 `speech_clone_audio.go`，不依赖外部进程或新模块）：
  - WAV：校验 `RIFF....WAVE`，遍历 `fmt ` / `data` chunk；按时长 = data 字节 / 每秒字节数（支持 PCM 与常见未压缩格式；不支持的编码拒绝）。
  - MP3：跳过 ID3v2/ID3v1，逐帧解析 MPEG 版本/层/采样率/比特率与帧长，按采样数累计时长；遇到无法解释的非尾部数据即判损坏；支持 CBR/VBR 逐帧累计，不做码率估算。
  - M4A：校验 `ftyp` 且 major/compatible brand 体现 M4A/M4B 音频容器（普通 MP4 视频 brand 拒绝），解析 `moov/trak/mdia`，要求存在 `soun` handler 的音频轨，用 `mdhd` 的 timescale/duration 计算时长；缺轨、零时长或结构损坏拒绝。
  - 所有解析都有长度与迭代上界，失败映射为字段级中文原因（`speech_clone_sample_format_invalid`、`speech_clone_sample_too_short`、`speech_clone_sample_too_long`、`speech_clone_sample_too_large`、`speech_clone_sample_corrupt`）。
- 前端 `web/src/shared/speech-audio.ts` 镜像同一格式/时长/大小规则（与现有 `speechCountedCharacters` 的服务端权威、前端展示模式一致），用同一组边界语料测试；无法识别时本地阻止提交并提示，不把文件传给任何第三方。
- 服务端把样音流式写入 `Config.SpeechCloneTempDir`（由 `serve` 设为 `<DataDir>/speech-clone-tmp`，0700；文件 0600、`O_CREATE|O_EXCL`）。使用 `multipart.Reader` 逐部分读取，不使用会外溢到系统临时目录的 `ParseMultipartForm`；只接受一个样音文件部分，元数据字段有独立长度上限。
- 本地临时文件在以下路径删除：上传厂商调用结束（成功/失败/未知）后立即删除；受理失败、幂等冲突、取消、客户端断开都删除；`serve` 启动时清空该目录。数据库只保存样音格式、时长、字节数、SHA-256（内部指纹，不投影）与厂商文件标识，不保存路径或文件名。

### 4.3 授权声明、显示名与 `voice_id`

- 授权声明版本固定 `voice_clone_v1`；表单复选框为必选。服务端要求表单 `consent=voice_clone_v1`，并在受理事务内记录 `consent_version`、`consent_at`、`created_by`、`tenant_id`、所选模型/Key；不保存样音内容或文件名作为证明。
- 显示名：去首尾空白后 1–64 个 Unicode 字符，拒绝 NUL/CR/LF 与其他控制字符；仅用于创建者自己的目录与详情，不写入共享账本（日志只显示 `voice_id`，避免向租户范围观察者泄漏显示名）。
- `voice_id`：服务端生成 `"mrvc" + hex(12 随机字节)`，共 28 位，满足公开的 8–256 位、英文开头、字母/数字/连字符/下划线、尾部非连字符/下划线规则。本地表对 `voice_id` 建唯一约束；生成时检查历史行（含已删除），冲突则重新生成（有限次）；**不接受客户端自定义**。
- 厂商若返回标识冲突等业务拒绝，映射为失败并提示换一次创建（新 `voice_id`）；不复用旧标识。

### 4.4 创建状态机、幂等与恢复

状态：

```text
accepted → uploading → uploaded → cloning → fetching_demo → ready
     │          │           │          │
     │          ├→ failed   ├→ failed  ├→ failed（明确拒绝）
     │          └→ creation_unknown   └→ creation_unknown
ready → deleting → deleted | delete_failed | delete_unknown
delete_failed / delete_unknown → deleting（用户以新操作标识重试）
```

- `accepted`：受理事务已提交，worker 尚未取走；可被 `abandon` 置为 `failed`（`speech_clone_abandoned`，不触达厂商）。
- `uploading`/`cloning`：出站调用前先持久化该状态；超时、断连、响应缺失、无法判断的 5xx、2xx 缺关键字段 → `creation_unknown`，请求 `submit_unknown`，受理 `running=0, fee_reserved=0, pending=1`，**不自动重发**。
- `uploaded`：仅在上传明确成功并落库 `file_id` 后出现；重启后可安全地继续未派发的复刻（不是重发）。
- `fetching_demo`：复刻明确成功；试听 URL 只在本次流程内存中；重启后按“音色已创建、试听暂不可用”恢复。
- `ready`：试听状态另由 `demo_state` 表达（`pending/fetching/ready/unavailable/expired`）；`ready + demo_state=unavailable` 仍是可合成音色。
- 所有状态迁移使用 `WHERE state=...` 守卫并检查影响行数；败者回读，不重复写。
- 幂等：创建使用 `generation_operations`（Key + `Idempotency-Key`），命名空间 `speech.clone:`，指纹包含租户、创建者、alias、显示名、试听文本摘要、授权版本、样音 SHA-256、样音字节数。同 Key + 同标识 + 同输入返回同一记录；输入不同返回 `409 idempotency_conflict` 且不触达厂商；并发双击由主键竞争收敛，败者删除自己的临时样音并回读。指纹包含创建者，避免共享 Key 的其他用户回放他人私有记录。
- 跨标签页与读回兜底：受理事务内再按“租户 + 创建者 + Key + alias + 显示名 + 样音 SHA-256 + 试听文本 SHA-256”查询尚未终结（`accepted` 至 `fetching_demo`）的同内容记录；命中则返回该记录，不再上传/复刻。并由部分唯一索引在数据库层保证同内容至多一条在途记录（见 §6.2）；插入冲突时回读既有记录。这样即使两个标签页各自生成了不同的操作标识，也只有一个在途创建。终态失败/未知之后，同一内容可用新的操作标识发起新的尝试并生成新的 `voice_id`；旧记录保留。页面为一次表单内容复用同一操作标识，内容变化才换新标识；样音与试听文本只在请求内存与临时文件中出现，不写浏览器持久存储。
- 删除不使用 `generation_operations`（删除没有 `requests` 行）：创建记录保存 `delete_operation`。首次删除入口只允许 `ready` 与 `delete_failed`；`creation_unknown` 必须先做只读核对，确认音色存在（转 `ready`）后才能删除，避免对不确定的音色盲目调用删除。首次删除在事务内从未删除态置 `deleting` 并记录操作标识；同标识重复请求返回当前投影、不再次调用；不同标识在 `deleting` 中返回 `409 delete_in_progress`；`delete_failed` 与 `delete_unknown` 只允许通过“重试删除”（新操作标识）重新进入 `deleting`，一次只有一个在途删除。
- 重启恢复（`recoverSpeechClones`，在异步任务恢复之后）：
  - `accepted` → `failed`（`speech_clone_interrupted`），请求 `rejected`，释放预占，删除临时样音；
  - `uploading` / `cloning` → `creation_unknown`，请求 `submit_unknown`，`pending=1`；`cloning` 若已有 `file_id`，样音文件置“保留待核对”；
  - `uploaded` → 保留并等待 worker 继续复刻；试听文本无法解密则 `failed`（`speech_clone_interrupted`）并安排文件清理（复刻未派发，安全）；
  - `fetching_demo` → `ready` + `demo_state=unavailable`，用已保存的复刻回执结算请求（有字符回执则计费，否则 `pending=1`）；
  - `deleting` → `delete_unknown`；
  - 清空本地临时目录。

### 4.5 专属音色目录与合成解析

- `GET /speech/clones/voices` 只返回当前 `tenant_id` + `created_by` + 指定 alias 且状态为 `ready`/`delete_failed` 的音色，按创建时间倒序；每项含 `voice_id`、显示名、alias、绑定 `upstream_id`/上游名称（按既有脱敏口径）、创建时间、`demo_state`。Key 仅用于复核其可用且授权该 alias；不要求与创建时 Key 相同（同一创建者可换用自己的 Key）。
- 合成受理在 `speechAuthorizedModel` 之后先解析 `voice_id`：
  - 若 `voice_id` 不存在于 `speech_clone_jobs`：走既有系统音色路径，行为不变。
  - 若存在但租户/创建者不匹配：统一 `404 not_found`，不泄漏存在性。
  - 若存在且属于当前创建者：复核 alias 一致、状态可用、clone 配置与绑定候选仍启用、绑定上游可用、字符价存在；通过后使用记录的 `upstream_id` 与 `provider_model`，**不再走** `speechCandidate` 的通用候选路由。
- 专属音色只允许即时同步生成（`stream=false`）；后台长文本与流式入口在受理前拒绝（`voice_mode_unsupported`），页面同时禁用并给出改用同步的说明。同步生成沿用现有合成校验、字符计费、音频保存与 `GET /speech/syntheses/{id}/audio` 读取；不提供服务端停止。同步成功投影补 `audio_path`（`speech/syntheses/{id}/audio`，仅 `audio_state=ready` 时）供页面播放/下载，页面也可按请求标识构造同一路径。专属音色合成请求的 `voice_name` 记为固定中性值（不写显示名），显示名由创建者自己的目录在前端映射。
- 系统音色查询失败与专属音色目录加载互不阻塞；两类来源在 UI、投影和日志中可区分（`voice_source`/`operation_type`）。
- 官方说明长期未使用的复刻音色可能被厂商删除；产品不承诺音色永久可用。若厂商在合成时明确拒绝该音色，按真实失败记录并在页面提示“重新创建专属音色”，不根据未验证的错误码自动改写本地音色状态，也不静默回退到系统音色。

### 4.6 费用、日志与依据

- 创建请求：`requests.usage_unit=characters`，`requests.model` 为受理时绑定的远端模型；`request_prices` 快照该 alias+上游的字符成本/租户费率；创建记录另存受理时的每音色单价快照（可空，0 与空不同）。预占 = 试听字符租户费 + 复刻单价（如配置）。
- 复刻明确成功后：
  - 有厂商字符回执：写字符费用条目 `reason=speech_clone_demo`、`evidence=provider_usage_characters`，`characters=回执`，`cost/fee` 按快照费率计算；
  - 配置了每音色单价：写第二条费用条目 `reason=speech_clone_voice_fee`、`evidence=configured_voice_price`，`characters=0`、`cost=0`、`fee=快照单价`；
  - 无字符回执：不写字符条目；若配置了单价，仅写单价条目并保持 `pending=1`（字符费未知）；两者都没有则无费用条目、`pending=1`；
  - 失败明确未受理：不写费用，释放预占；未知：不写费用、`pending=1`。
- 合成使用既有字符计费与费率快照；专属音色不改变字符口径，不写 token。
- `fee_source` 可取 `unknown`、`provider_receipt`、`configured_voice_price`、`provider_receipt+configured_voice_price`、`reconciliation`（后者可叠加单价）；未知费用不显示为 0；显式 0 单价显示 0 且来源可辨。详情同时给出费用拆分与 `fee_status`：只有单价条目时显示“复刻单价已配置（X）；试听字符费未知/待确认”，不把它呈现为完整最终费用。
- 请求日志/详情/导出：
  - 新增 `operation_type`：`speech_synthesis`（即时/流式合成）、`speech_async_synthesis`（后台长文本）、`speech_clone_create`（创建含试听）；其他能力保持既有投影。
  - 创建行显示租户、Key、模型、绑定上游（按既有脱敏）、`voice_id`、样音格式/时长/字节数（不含本体/文件名）、试听字符、字符回执或未知、平台费用/来源、`demo_state`、`sample_file_state`、状态与阶段时间；**不显示显示名**。
  - 合成行显示 `voice_id`、`voice_source=cloned`、字符依据/回执、费用；不显示显示名。
  - 创建（含试听）与后续合成各恰好一条 `requests` 记录，请求标识不同、操作类型不同、字符依据不同；试听音频属于创建记录，合成音频属于合成记录。
- 未知字符费用的补录沿用 `POST /speech/syntheses/{id}/reconciliation`（平台管理员、有依据、不得手工改库）：创建请求仅在 `success` 且 `pending=1` 时可补录（含只读核对确认后的成功）；补录更新创建记录的字符用量并写字符费用条目，已存在的单价条目保留。`creation_unknown` 不接受补录。

### 4.7 清理生命周期

- 本地临时样音：上传调用结束立即删除；失败/取消/重启清扫；从不进入 SQLite、日志、导出、URL 或浏览器持久存储。
- 厂商样音文件（`sample_file_state`）：
  - 上传明确成功且复刻结束（成功/明确失败）后进入 `pending`，worker 调用 `POST /v1/files/delete`（JSON `file_id` 整数、`purpose=voice_clone`），只有 HTTP 2xx 且 `base_resp.status_code=0` 才落 `deleted`；明确拒绝落 `delete_failed`（显示“清理失败/待处理”），按指数退避重试（30 秒、2 分钟、10 分钟、1 小时封顶，之后按小时持续重试），保留可见失败状态，不伪装已清理。
  - 创建结果未知：有 `file_id` 时落 `retained_unknown`，**不自动删除**可能仍被引用的文件；只读核对确认音色已创建后转为 `pending`；核对未出现或失败则保持，供运营者核对。
  - 上传结果未知且没有 `file_id`：`unknown`，如实显示“样音清理结果未知”，保留审计，不伪造已清理。
  - 创建明确失败但上传成功：同样进入 `pending` 清理。
  - 上传成功但超过 1 小时仍无法进入复刻（worker 长期不可用、恢复后无法解密试听文本等），视为“未使用样音”：记录失败并安排文件清理，不长期占用厂商文件。
- 试听音频：复刻成功后即时取回；`demo_state=ready` 且到达保留期 → 清空 BLOB、置 `expired`；读取时到期立即返回 `410 speech_audio_expired`。过期不改变音色状态。
- 合成音频：沿用 `speech_syntheses` 的 24 小时保留与启动/周期清理；删除音色不删除音频、请求或费用。
- 删除后的语义：`deleted` 后该音色不能用于新的试听/复刻或合成，`voice_id` 不复用；但按 R8，已生成的试听/合成音频、请求与费用作为历史记录保留到各自保留期，创建者（及按账本可见性的读者）仍可回放未过期音频。AC-6 的“不可再试听复现”按“不能用该音色再次生成音频”执行，不是删除历史请求结果；页面在删除前明确提示这一区别。
- 清理幂等：状态守卫 + 每次只影响目标记录；不改变账务与请求状态。
- 用户放弃：提交前放弃不会产生任何上传；`accepted` 可显式取消。一旦进入 `uploading/cloning`，产品不提供取消（可能已产生上游对象），由流程走到终态或未知；关闭页面不取消服务端流程。

## 5. 接口契约（管理面）

### 5.1 路由

| 方法与路径 | 用途 | 成功 | 主要失败 |
|---|---|---|---|
| `POST /admin/api/speech/clones?tenant=`（multipart；头 `Idempotency-Key`、`X-Console-Key-ID`） | 受理一次创建（样音 + 元数据 + 授权） | `202` 创建记录投影（`accepted`；幂等回放 `200`） | 400/401/403/404/409/413/429/503 |
| `GET /admin/api/speech/clones?tenant=&limit=&cursor=` | 当前创建者的创建记录列表 | `200 {data,next_cursor}` | 400/404 |
| `GET /admin/api/speech/clones/{id}` | 当前创建者的创建记录详情 | `200` | 统一 404 |
| `GET /admin/api/speech/clones/{id}/demo?download=1` | 产品保存的试听 MP3（按请求账本可见性） | `200 audio/mpeg`、`Cache-Control: no-store` | 404/409/410 |
| `POST /admin/api/speech/clones/{id}/deletion`（头 `Idempotency-Key`、`X-Console-Key-ID`） | 删除音色 | `200` 记录投影 | 404/409/502/504 |
| `POST /admin/api/speech/clones/{id}/check` | 对 `creation_unknown` 的只读核对 | `200` 记录投影 + `listed/absent/failed` | 404/409 |
| `POST /admin/api/speech/clones/{id}/abandon` | 仅 `accepted` 的取消 | `200` | 404/409 |
| `GET /admin/api/speech/clones/voices?tenant=&key=&alias=` | 当前创建者可用的专属音色 | `200 {voices}` | 400/401/403/404 |
| `GET/PUT /admin/api/models/{alias}/speech-clone` | 模型级能力与候选登记 | `200` 配置投影 | 400/403/404/409/410 |

- 全部端点要求 schema ≥ 11，否则 `410 storage_schema_required`；不占 `server.mu`（创建/删除/核对是秒级厂商调用）。
- 租户范围：创建/列表/详情/voices/删除/核对/取消要求 `scopedRole` 通过；所有读取/操作对象再按 `tenant_id + created_by` 过滤，非创建者（含租户管理员、平台管理员）统一 `404 not_found`。财务只读且没有创建记录；不能创建/使用/删除音色。
- 试听音频端点例外：它是创建请求的结果音频，按既有 `resolveReportVisibility`（跨租户拒绝；租户管理员/财务按租户范围；开发者按被指派 Key 诊断范围；平台管理员按平台范围）访问。该端点只返回音频字节，不返回显示名或样音元数据。

### 5.2 创建请求（multipart）

- 字段：`alias`、`display_name`、`demo_text`、`consent=voice_clone_v1`、样音文件部分（字段名 `sample`）。未知字段拒绝；只允许一个文件部分。
- 上限：样音 ≤ 20,000,000 字节；`alias` ≤ 128 字节；`display_name` 去空白后 1–64 Unicode 字符；`demo_text` 去空白后 1–10,000 Unicode 码位；请求体总上限 20,000,000 + 256 KiB，超限 `413 speech_clone_sample_too_large`。multipart 读取有总时限（120 秒）与单字段上限；客户端断开、超时或超限都停止读取并删除已写入的临时文件，返回可读错误，不触达厂商。
- 创建记录投影字段：`request_id, state, alias, display_name, voice_id, voice_source, upstream_id, provider_model, sample_format, sample_duration_ms, sample_bytes, demo_text_characters, demo_state, demo_bytes, demo_retained_until, usage_characters, confirmed_characters, cost_micro_usd, fee_micro_usd, fee_status, fee_source, sample_file_state, sample_file_error（固定分类）, delete_error_code, error_code, provider_message（固定分类，不含原文/响应体）, reconcile_state, created_at, uploaded_at, clone_started_at, cloned_at, demo_fetched_at, deleted_at, state_changed_at, operation`。列表行省略试听文本字符以外的参数详情与 BLOB；不返回样音哈希、临时路径、厂商 URL、原始响应。
- 配置投影：`{alias, kind, enabled, voice_price_micro_usd, revision, candidates:[{upstream_id,name,remote_model,route_enabled,enabled}]}`；PUT 体 `{enabled, voice_price_micro_usd (整数或 null), candidates:[upstream_id...], expected_revision}`。仅 `kind=speech`；`enabled=true` 要求至少一个候选；候选必须是该 alias 的现存路由候选；写成功记审计 `model.speech_clone`。

### 5.3 错误码（新增，登记 `web/src/shared/error-codes.ts`）

- 本地：`speech_clone_disabled`、`speech_clone_candidate_required`、`speech_clone_consent_required`、`speech_clone_sample_required`、`speech_clone_sample_format_invalid`、`speech_clone_sample_too_large`、`speech_clone_sample_too_short`、`speech_clone_sample_too_long`、`speech_clone_sample_corrupt`、`speech_clone_display_name_invalid`、`speech_clone_demo_text_required`、`speech_clone_demo_text_too_long`、`voice_unavailable`、`voice_model_mismatch`、`voice_upstream_unavailable`、`voice_mode_unsupported`、`delete_in_progress`、`speech_clone_abandon_unavailable`、`speech_clone_check_unavailable`。
- 状态/诊断：`speech_clone_creation_unknown`、`speech_clone_interrupted`、`speech_clone_abandoned`、`speech_clone_demo_unavailable`。试听音频不可用/过期复用 `speech_audio_unavailable`（409）与 `speech_audio_expired`（410）。
- 上游失败沿用 `speechProviderCode`/`speechHTTPCode`；无法判断的 5xx、传输超时/断连、缺关键字段不映射成普通失败，而是进入“未知”状态；错误文案不含 URL/原始响应。

## 6. 存储与 schema 11

### 6.1 迁移与生命周期契约

- 新级别 `speechCloneSchemaLevel = 11`；`CurrentSchema` 改为 11；`Open`/备份/恢复白名单、`serve` 门槛、`upgradeToAt`、`deployment-contract` 的 `upgrade_from`/`backup_schemas`/`restore_schemas` 同步。`deployment-contract` 输出变为 `init_schema:11, serve_schemas:[11], upgrade_from:[1..10], backup/restore_schemas:[1..11]`。
- 单一步骤 `applySpeechCloneSchema`（`speech_clone_schema.go`）：纯 `CREATE TABLE`/`CREATE INDEX` + 结构/域探针；不重建 `models`，`modelsRebuilt` 仍只覆盖 5–8；新装路径与 10→11 升级调用同一入口。升级仍先备份、单事务、失败保留源数据；不回填演示数据。
- 新增 `recoverSpeechClones`：在 `recoverSpeechAsyncTasks` 之后、返回 store 之前执行；恢复逻辑见 §4.4。`serve` 创建/收紧 `speech-clone-tmp`（0700）并启动 clone worker，`defer` 注册 stop；任何返回路径先停 worker 再关 store。
- 文档同步：`docs/engineering/sqlite-lifecycle.md`（schema 11、六命令、临时目录）、`docs/engineering/console-architecture.md`（新文件归属）、`tests/README.md`（新私有组）。

### 6.2 表

```sql
CREATE TABLE speech_clone_profiles(
  alias TEXT PRIMARY KEY REFERENCES models(alias),
  enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),
  voice_price_micro_usd INTEGER CHECK(voice_price_micro_usd IS NULL OR voice_price_micro_usd BETWEEN 0 AND 1000000000000),
  revision INTEGER NOT NULL DEFAULT 1,
  updated_at TEXT NOT NULL,
  updated_by TEXT NOT NULL REFERENCES users(id));

CREATE TABLE speech_clone_candidates(
  alias TEXT NOT NULL REFERENCES models(alias),
  upstream_id INTEGER NOT NULL REFERENCES upstream(id),
  enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),
  updated_at TEXT NOT NULL,
  updated_by TEXT NOT NULL REFERENCES users(id),
  PRIMARY KEY(alias,upstream_id));

CREATE TABLE speech_clone_jobs(
  request_id TEXT PRIMARY KEY REFERENCES requests(id),
  tenant_id TEXT NOT NULL REFERENCES tenants(id),
  created_by TEXT NOT NULL REFERENCES users(id),
  key_id TEXT NOT NULL,
  alias TEXT NOT NULL,
  upstream_id INTEGER NOT NULL REFERENCES upstream(id),
  provider_model TEXT NOT NULL DEFAULT '',
  voice_id TEXT NOT NULL UNIQUE,
  display_name TEXT NOT NULL CHECK(length(display_name) BETWEEN 1 AND 64),
  state TEXT NOT NULL CHECK(state IN('accepted','uploading','uploaded','cloning','fetching_demo','ready','failed','creation_unknown','deleting','delete_failed','delete_unknown','deleted')),
  error_code TEXT NOT NULL DEFAULT '',
  provider_message TEXT NOT NULL DEFAULT '',
  operation TEXT NOT NULL,
  consent_version TEXT NOT NULL,
  consent_at TEXT NOT NULL,
  demo_text_characters INTEGER NOT NULL CHECK(demo_text_characters BETWEEN 1 AND 10000),
  demo_text_sha256 TEXT NOT NULL,
  demo_text_encrypted BLOB,
  sample_format TEXT NOT NULL CHECK(sample_format IN('mp3','m4a','wav')),
  sample_duration_ms INTEGER NOT NULL CHECK(sample_duration_ms BETWEEN 10000 AND 300000),
  sample_bytes INTEGER NOT NULL CHECK(sample_bytes BETWEEN 1 AND 20000000),
  sample_sha256 TEXT NOT NULL,
  provider_file_id TEXT NOT NULL DEFAULT '',
  sample_file_state TEXT NOT NULL DEFAULT 'none' CHECK(sample_file_state IN('none','pending','deleted','delete_failed','unknown','retained_unknown')),
  sample_file_attempts INTEGER NOT NULL DEFAULT 0,
  sample_file_error TEXT NOT NULL DEFAULT '',
  sample_file_retry_at TEXT,
  provider_trace_id TEXT NOT NULL DEFAULT '',
  usage_characters INTEGER CHECK(usage_characters IS NULL OR usage_characters>=0),
  voice_price_micro_usd INTEGER CHECK(voice_price_micro_usd IS NULL OR voice_price_micro_usd BETWEEN 0 AND 1000000000000),
  demo_state TEXT NOT NULL DEFAULT 'pending' CHECK(demo_state IN('pending','fetching','ready','unavailable','expired')),
  demo_error TEXT NOT NULL DEFAULT '',
  demo_format TEXT NOT NULL DEFAULT 'mp3',
  demo_bytes INTEGER NOT NULL DEFAULT 0,
  demo_sha256 TEXT NOT NULL DEFAULT '',
  demo_audio BLOB,
  demo_fetched_at TEXT,
  demo_retained_until TEXT,
  reconcile_state TEXT NOT NULL DEFAULT 'none' CHECK(reconcile_state IN('none','listed','absent','failed')),
  reconciled_at TEXT,
  reconcile_error TEXT NOT NULL DEFAULT '',
  delete_operation TEXT NOT NULL DEFAULT '',
  delete_error_code TEXT NOT NULL DEFAULT '',
  delete_attempts INTEGER NOT NULL DEFAULT 0,
  deleted_at TEXT,
  created_at TEXT NOT NULL,
  uploaded_at TEXT,
  clone_started_at TEXT,
  cloned_at TEXT,
  state_changed_at TEXT NOT NULL,
  updated_at TEXT NOT NULL);
CREATE INDEX speech_clone_jobs_owner ON speech_clone_jobs(tenant_id,created_by,created_at);
CREATE INDEX speech_clone_jobs_due ON speech_clone_jobs(state) WHERE state IN('accepted','uploaded');
CREATE INDEX speech_clone_jobs_file_cleanup ON speech_clone_jobs(sample_file_retry_at) WHERE sample_file_state IN('pending','delete_failed');
CREATE INDEX speech_clone_jobs_demo_retention ON speech_clone_jobs(demo_retained_until) WHERE demo_state='ready';
CREATE UNIQUE INDEX speech_clone_jobs_inflight ON speech_clone_jobs(tenant_id,created_by,key_id,alias,display_name,sample_sha256,demo_text_sha256) WHERE state IN('accepted','uploading','uploaded','cloning','fetching_demo');
```

- 列表/详情/导出投影从不选择 `demo_audio`、`demo_text_encrypted`、`sample_sha256` 或任何路径；只有试听音频端点读取 BLOB。
- 试听文本在受理时用安装主密钥 `seal`（AAD 绑定 `speech-clone-demo:<request_id>`）保存，仅供 worker 在复刻调用前使用；复刻调用结束（成功/失败/未知）即清空。它不进入列表/详情/日志/导出/URL/浏览器存储。
- 旧数据无需回填：无 clone 行的既有请求投影保持原样；`operation_type` 由表存在性派生。

### 6.3 运行期 SQL 归属

- `speech_clone_store.go`：全部 clone 表 SQL、受理事务、状态守卫迁移、列表/详情/voices/试听读取、费用条目写入、恢复、清理与核对结算。
- `speech_clone_policy.go`：纯规则（状态迁移合法性、候选选择、输入边界、`voice_id` 生成/校验、未知分类、清理退避、可见性前置判断），不碰 HTTP/SQL。
- `speech_clone_audio.go`：纯内容识别与时长解析，不碰 SQL/HTTP。
- `speech_clone_provider.go`：厂商 wire 与试听下载，持有超时/大小/内容类型/链接准入；URL 只留在局部变量。
- `speech_clone_lifecycle.go`：删除、取消、只读核对等应用用例的编排；创建流程由 worker 编排。
- `speech_clone_worker.go`：只做节拍、认领、批次与调用顺序，不写业务 SQL。
- `speech_clone_api.go`：只做传输适配与 multipart 边界。
- `speech_clone_accounting.go`：费用组合/投影规则，不写 SQL；共享的 `accounting.go` 增加带额外费用的字符预留适配（现有入口以 0 复用，保持单一预留规则）。

以上划分对应 `architecture.json` 的 `relay`/`console-features` 模块边界与 `review_checks`：HTTP 只适配、policy 无 SQL/HTTP、store 持有操作级原子存储、worker 只调度、provider 只做 wire；新文件不新增包边界，因此不需要新增模块路径。

## 7. MiniMax 适配

### 7.1 请求

- **上传样音**：`POST {base}/files/upload`，`multipart/form-data`，`purpose=voice_clone`，文件部分按官方示例使用 `file` 字段；上传使用固定通用文件名（如 `sample.<format>`），不使用用户文件名；流式发送临时文件，Bearer 上游凭据；超时 120 秒，响应体上限 32 MB。解析 `file.file_id` 为**整数**（`json.Number` → int64 > 0），保存为十进制文本供后续调用；缺失/非整数/非正 → 未知（可能已产生文件）。
- **声音复刻**：`POST {base}/voice_clone`，JSON `{file_id: <int>, voice_id, text, model}`；`file_id` 必须以 JSON 数字发送，不复用字符串；超时 120 秒。明确成功条件：HTTP 2xx 且 `base_resp.status_code=0`；保存 `demo_audio`（仅内存）、`extra_info.usage_characters`（可选）、`trace_id`。缺少 `demo_audio` 但业务成功 → 音色已创建、试听不可用。
- **删除音色**：`POST {base}/delete_voice`，JSON `{voice_id, voice_type:"voice_cloning"}`；超时 30 秒；只有 HTTP 2xx 且 `base_resp.status_code=0` 才是成功。删除后标识不复用。
- **删除样音文件**：`POST {base}/files/delete`，JSON `{file_id: <int>, purpose:"voice_clone"}`；超时 30 秒；成功必须 HTTP 2xx、`base_resp.status_code=0`；响应中的 `file_id` 如存在须与请求一致，否则按失败/未知处理并保留可见原因。
- **查询音色（只读核对）**：`POST {base}/get_voice`，JSON `{voice_type:"voice_cloning"}`；超时 30 秒。只匹配本记录的 `voice_id`，只返回 `listed/absent/failed` 三值；不列出其他音色、不写库中的列表原文。官方说明新音色在成功合成前可能不出现，**absent 不改变 `creation_unknown`**。
- **试听下载**：`demo_audio` 经 `Policy.SupplierLink(url, 绑定上游 baseURL)` 准入；复用 `provider.client`（不接受重定向、受出站 Dial 约束）；请求不带任何凭据；30 秒超时、20 MB 上限；`speechMP3` 校验后保存；URL 不落库、不投影、不记录。

### 7.2 结果分类

| 结果 | 上传/复刻 | 删除音色 | 删除样音文件 |
|---|---|---|---|
| 2xx + `base_resp=0` + 必需字段完整 | 成功/进入下一阶段 | `deleted` | `deleted` |
| HTTP 401/403 | 明确失败（鉴权） | `delete_failed` | `delete_failed` |
| HTTP 429 | 明确失败（限流） | `delete_failed` | `delete_failed` |
| 其他 4xx / 2xx + 非 0 `base_resp` | 明确失败 | `delete_failed`（若此前未知则保持 `delete_unknown`） | `delete_failed` |
| 5xx / 超时 / 断连 / 响应不可读 / 2xx 缺关键字段 | `creation_unknown` | `delete_unknown` | `delete_failed`（已知 `file_id` 可安全重试） |
| 试听下载失败/非 MP3/超上限 | `ready` + `demo_state=unavailable` | 不适用 | 不适用 |

- 上传/复刻/删除/文件清理的存储诊断只保存产品错误码、数字业务码与固定分类，不保存厂商自由文本、原始响应体、请求体或试听 URL；避免厂商状态消息回显样音文件名或试听/合成原文。试听 URL 永远不作为错误消息。
- 网络调用沿用既有共享出站 transport（`Policy.Dial`、无重定向）；若共享客户端的响应头超时早于本节的调用预算触发，按传输超时分类（创建/删除的未知语义见 §7.2），不放宽出站策略。
- 账号未开通复刻、模型不支持、额度/限流等真实业务拒绝按失败映射；营销文案不得把它写成产品缺陷。

## 8. 并发、未知与恢复边界

- 一个进程只运行一个 clone worker；`serve` 单实例锁已保证。worker 默认 2 秒一轮（`Config.SpeechCloneInterval` 可注入），每轮最多认领 2 个创建任务并行，每个厂商调用独立超时；批次内同一任务只出现一次。
- 创建受理、状态迁移、结算、删除状态迁移、核对结算全部在单连接短事务中完成，网络调用不持有事务或 `server.mu`。
- 同一任务同时只允许一个流程：`WHERE state=...` 守卫 + 受影响行数检查；败者回读。
- 用户以新操作标识重试时生成新记录、新 `voice_id`、新样音上传；旧记录（失败/未知/已删除）永远保留。
- 删除与合成并发：删除成功后新的合成在受理阶段拒绝；已受理的合成按既有状态完成或失败，费用按真实回执，删除不取消在途合成。
- 只读核对与 worker 并发：核对只允许 `creation_unknown`；若 worker 或其它路径先结算，核对回读当前状态，不覆盖。

## 9. 隐私、证据与真实/受控分离

- 公共产物（页面、API 错误、日志、审计、CSV、浏览器存储、URL、截图、报告）不得出现：样音本体/文件名、试听或合成原文、厂商试听 URL、厂商原始响应、凭据、上游地址、本机私有路径。允许出现：`voice_id`、显示名（仅创建者自己的页面/详情）、样音格式/时长/字节数、请求标识、状态、字符数、费用/来源、阶段时间。
- 显示名不写入共享账本/导出/请求日志；请求日志与导出只显示 `voice_id`。租户管理员/财务可按账本可见性看到创建请求、字符/费用与试听音频，但不能列出/使用/删除他人音色，也不能读取创建记录详情。
- 试听音频端点按账本可见性鉴权；跨租户统一 404。平台管理员可以按平台范围读取请求/音频，但不获得他人音色的使用/删除权，也不能列出他人创建记录。这里的“音频”是既有语音请求结果（创建请求的试听产物或合成产物），不是样音本体，也不代表获得音色控制权；显示名、音色目录、删除与只读核对仍严格限于创建者。
- 受控夹具（`internal/relay/speech_test.go` 扩展 + `tests/browser/console.go`）显式声明为测试上游，覆盖：上传成功/格式时长大小失败、复刻成功与试听、试听下载失败/非 MP3/超上限、业务/HTTP 失败、超时/断连/不可判断 5xx、2xx 缺字段、幂等/并发、取消、删除三态、文件清理三态、只读核对、完成后合成、跨租户/跨用户、重启恢复、保留过期。夹具暴露 `/test/...` 行为开关与 `/test/facts` 计数，断言厂商调用次数。浏览器旅程用内存生成的合成样音字节（如最小 WAV 或重复 MPEG 帧）与 Playwright `setInputFiles` buffer，不把样音文件、文件名或本地路径写入仓库、截图或证据。
- 真实私有组 `real-speech-clone-private`：
  - 环境：`REALPROVIDER_SPEECH_CLONE_ENV_FILE`，默认 `test-results/private/minimax-tts-clone.env`；仅测试进程读取，不打印、不复制、不写入回执。
  - 必填：`MINIMAX_API_KEY`、`MINIMAX_API_BASE`、`MINIMAX_SPEECH_MODEL`、`MINIMAX_CLONE_SAMPLE_FILE`（授权样音路径，不在仓库）；可选 `MINIMAX_CLONE_DEMO_TEXT`、`MINIMAX_CLONE_DELETE=1`（仅在有授权时）。
  - 流程：隔离安装 → 配置上游/语音模型/复刻开关/候选/Key/授权/字符价 → **先以只读方式核对并记录当前账号、所选模型与厂商复刻能力**（`get_voice(voice_type=voice_cloning)` 或授权厂商控制台；记录脱敏依据）→ 通过产品入口上传真实样音 → 轮询创建记录到终态 → 取回试听 → 用同一 `voice_id` 通过既有即时合成路径朗读**不同**文本 → 在授权允许时删除并核对不可再用。核对不通过或未获授权时不发起付费上传。
  - 真实合成用同步路径（`stream=false`）证明同一 `voice_id` 可用于后续朗读；这与页面实际使用的专属音色同步路径一致。受控浏览器旅程覆盖页面同步路径，并继续回归系统音色的既有流式路径；不把受控结果当作真实账号能力。
  - 报告 `real-speech-clone.md`：实际模型、账号能力核对方式（脱敏）、样音格式/时长/字节数（不附本体/文件名）、`voice_id` 脱敏形式（前 4 + 后 4）、创建与合成各自请求标识/状态/字符用量/费用或未知/耗时/取回字节数、删除结果；证明创建与后续合成是两次可区分调用。
  - 缺少配置/账号能力/授权样音/删除授权时逐项 `Blocked`/`Not Run` 并写原因；外部不可达只在 `provider_timeout` 且独立 DNS→TCP→TLS 探测同样失败时记 Blocked；HTTP 5xx、凭据失败、可达后超时与协议失败记 Failed。受控结果不冒充真实能力。
  - 真实证据由产品 handler 入口产生（与既有真实语音私有测试一致），报告记录产品请求标识、状态与回执；产品页面截图只来自受控浏览器旅程，不让真实样音、文件名或本机路径进入截图。真实样音只由测试进程从授权路径读取，报告不复制其内容。

## 10. 验证与交付

### 10.1 AC 到设计/测试层

| AC | 设计覆盖 | 最小测试层 |
|---|---|---|
| AC-1 能力登记、正式入口与授权边界 | §3.3、§4.1、§5.1/5.2、§6.2 | 管理 API/UI 配置用例；授权矩阵（无会话、他租户、停用 Key、未指派开发者、未授权/停用/非语音模型、未开启、未登记候选、未定价）＋厂商命中数 0；目录/页面真实空态；schema 11 升级/失败恢复 |
| AC-2 样音上传校验与授权声明 | §3.1、§4.2、§4.3、§5.2 | 前端/服务端同一组 WAV/MP3/M4A 边界语料（10.0/300.0/9.9/300.1 秒、20,000,000/20,000,001 字节、空/损坏/伪装）；缺授权；临时目录 0600、上传后删除、日志/存储/URL 无本体；切换租户/模型与迟到响应；1280/390 旅程 |
| AC-3 创建、进度、试听与失败恢复 | §3.2、§4.4、§7 | 受控状态时间线；上传/复刻成功、试听 URL 取回、试听失败/非 MP3/超限、业务/HTTP/超时/断连/不可判断 5xx/2xx 缺字段；刷新/重启；未知不重发与调用计数；新操作标识重试；demo 回放不触达厂商 |
| AC-4 使用专属音色朗读不同文本 | §3.1、§4.1、§4.5 | 合成调用计数 1；专属音色同步一条、系统音色既有流式一条；系统音色查询失败时专属音色仍可用；跨用户/租户/状态/跨上游/未授权/未开启/绑定上游停用矩阵；流式/后台组合禁用并命中 0 次上游；创建 vs 合成请求/费用对比 |
| AC-5 隔离、隐私与私有内容 | §3、§4.5、§5.1、§9 | 跨租户/跨用户/角色矩阵（含平台管理员不能列/用/删他人音色；租户管理员/财务可按账本看请求与音频）；试听/合成可见性矩阵；显示名不进共享账本；响应/日志/导出/浏览器存储/URL/截图脱敏检查；切租户与迟到响应 |
| AC-6 删除、清理与可观察结果 | §3.2、§4.4、§4.7 | 删除成功/失败/未知；未知禁止合成；`voice_id` 不复用；重试删除；本地临时/0600/清扫；厂商文件清理成功/失败/未知/保留待核对与调用计数；重启恢复；历史音频/账务保留 |
| AC-7 费用、依据与日志一致性 | §4.6、§5.2、§6.3 | 有/无字符回执、有/无单价、未定价、失败/未知；费用条目与投影/日志/导出/账单一致；未知不写 0；补录只对有依据的成功；token 不适用；创建与合成各一条 |
| AC-8 受控与真实证据分离 | §9 | 受控夹具标注与覆盖；真实私有组回执/Blocked；产品入口脱敏截图；私有配置读取范围证明；创建与合成两次调用时间线 |
| AC-9 固定回归、架构审查、独立 QA | §10.2 | `make verify-change` 回执与日志；`make architecture-check`；独立 QA 报告；AC→测试映射；阶段/等待/合入时间 |
| AC-10 相邻能力与数据安全不回归 | §2、§6.1、§10.2 | chat/SSE、embeddings、视频、Playground、Keys、租户/角色、预算/限流、日志/导出、用量/账单、系统音色、即时/流式/长文本、升级/备份恢复/重启；无手工改库 |

### 10.2 固定回归与选测影响

- 预期 `make verify-change` 命中：`go-relay`、`browser-console-quick`、`node-react-components`、`browser-console-one-width`，以及因更新 `tests/change-rules.json` 触发的 `full-quick`；`real-speech-clone-private` 是带 `post` 的私有组，无配置时 `not_run/private_config_absent`。
- 浏览器旅程沿用 `tests/browser/console.mjs` 现有导航与 390px 侧栏折叠行为，不修改全局导航；新增断言只在语音页区域内，覆盖新区域在窄屏下可见、可聚焦、可横向滚动记录表，不破坏既有侧栏交互。
- 新增/修改测试归属现有分组：Go 用例放 `internal/relay/*_test.go`（可按既有模块前缀拆分），React 用例放 `web/tests/`，真实服务旅程放 `tests/browser/console.mjs` 与 Go harness，真实私人用例放 `tests/realprovider/realprovider_test.go`。`tests/change-rules.json` 增加 `real-speech-clone-private` 组（命令、`requires_env`、`report_env`、`report_name`、默认路径），`tests/README.md` 同步说明。
- 架构：已核对 `architecture.json`，新文件仍属于 `internal/relay`、`web/src/features` 等既有模块，无需新增模块路径；`make architecture-check` 应保持不变通过。若研发决定抽出新包，必须先登记 `architecture.json` 再交付。
- 文档同步：`docs/engineering/sqlite-lifecycle.md`、`docs/engineering/console-architecture.md`、`tests/README.md`；同步 `cmd/model-relay/deployment_test.go`、`tests/browser/migration*` 中的 schema 11 契约；实现记录列出 AC→测试映射与真实/受控分离，并记录实际执行阶段、每次失败/返工原因、真实等待（固定回归、浏览器旅程、真实复刻、QA 排队）与合入时间，不用计划时间或静态原型冒充阶段完成。

### 10.3 设计引入的验证风险

- 纯 Go 音频探测必须用真实容器/帧边界测试；若厂商接受而产品误拒，应优先修正探测规则而不是放宽边界。前端镜像规则要与服务端共享语料，防止漂移。
- `get_voice(voice_type=voice_cloning)` 的返回结构未在本次合同断言；实现只做“本记录 `voice_id` 是否出现”的三值核对，结构不符即 `failed`，不改状态。
- 厂商文件删除的示例可能展示字符串占位符；实现必须按整数 schema 发送并断言 JSON 类型，且同时检查 HTTP 与 `base_resp`，不能只看 HTTP 2xx。
- 删除“未找到”不等于已删除成功；产品只在明确成功回执时标记 `deleted`，其余保持失败/未知，避免冒充。
- 流式与异步长文本同专属音色的组合被禁用是设计决定：本期只启用已由真实私有测试覆盖的同步路径。若真实账号验证流式/异步也支持复刻音色，需另立变更放开，不在本期扩入。
- 显示名只存在于创建者私有记录；共享账本仅显示 `voice_id`，因此租户管理员能看到请求/费用/音频但看不到显示名，这是有意隔离，不是投影缺失。

## 11. 开放事项

- 真实 MiniMax 账号是否开通复刻、所用模型是否支持、试听 URL 实际有效期、真实回执字段与计费口径，均未验证；由实施/QA 用授权私有配置与样音运行，缺失即 Blocked。
- 厂商 `get_voice(voice_type=voice_cloning)` 的响应结构、删除“未找到”的业务码、文件删除的真实字段语义，以真实回执为准；产品不据此自动改变状态。
- 复刻创建是否另收厂商费用只有配置单价或明确回执时才展示；两者都没有时保持“未知/待确认”。
- 若未来支持异步/多段样音/用户自定义 `voice_id`，需另立需求与设计，不在本期。
- 隔离保证覆盖“通过本产品创建的专属音色”：产品对 `speech_clone_jobs` 中已知的 `voice_id` 一律按租户+创建者拦截。厂商账号里不是通过本产品创建、因而不在本地目录中的音色，在公开协议下与系统音色无法区分；产品不把它们当作可管理的专属音色，也不承诺对这类标识做跨租户识别。真实运营应以独立上游账号/凭据边界补足。

## 12. 需求 §9 待闭合事项对照

| §9 项 | 落点 |
|---|---|
| 1 页面信息架构、系统/专属音色分组、390px、切换清理 | §3.1、§3.2 |
| 2 模型级复刻登记与可选单价、空态/能力错配 | §3.3、§4.1、§5.2 |
| 3 schema 11 表/迁移/备份恢复/门槛、临时字节与厂商文件边界 | §4.2、§4.7、§6 |
| 4 上传受理事务、幂等、并发、两阶段形态、大小/超时/0600/清理 | §4.2、§4.4、§5.2、§6.2 |
| 5 MiniMax 适配、试听 URL 安全取回、MP3 校验、删除、错误分类、绑定上游 | §7 |
| 6 状态机、恢复操作、重启恢复、只读核对 | §3.2、§4.4、§8 |
| 7 音色选择/合成解析、多候选、固定上游、模式禁用、来源投影 | §4.1、§4.5、§6.3 |
| 8 费用投影：试听、合成、单价、未知/补录、日志/导出/用量/账单 | §4.6、§5.2 |
| 9 音频保留、样音/厂商文件清理时机/状态/重试、删除后历史保留 | §4.7 |
| 10 隐私/脱敏、URL 屏蔽、真实/受控报告、Blocked、夹具与新组登记 | §9、§10.2 |
| 11 新模块归属与 architecture.json、既有能力不回归 | §6.3、§10.2、§10.3 |
