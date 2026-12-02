# 需求与验收标准：读取上游模型列表并勾选导入渠道（Issue #143，批次 #81 需求 07）

来源：https://github.com/big91987/model-relay/issues/143 （接续已由旧入口受理的 #88，沿用原验收条件）
批次：#81 需求 07；依赖需求 01（React 控制台，已由 #110 / PR #140 合入）
基线：main `64521eca144d3cadd4f9c0d07d1d09e81009ed6a`（schema 6，2026-12-02 复核）
上一版需求/设计基于 `917bf6b6ee2745da04a5d8a9b995c3c1d4f61985`；本轮按用户要求逐条核对原产物与 Issue #143、最新主干的一致性，**保留原有范围、规则与 AC-1–AC-10，只并入最新主干的实质变化**（模型能力类型、11 页控制台、固定测试编排），新增 C9 与 AC-11。
日期：2026-12-02
术语对应：任务材料中的「渠道 / 来源」即产品当前「服务」页（upstream）；「公共模型」即 models 别名；「能力类型」即 models.kind（chat / embeddings / video）。

## 本轮复核结论

**Ready for Design。** Issue #143 的验收条件与本文件一致，依赖 01 已合入，无需要用户澄清的产品边界冲突。本节点只做现状核对、范围裁剪与验收标准定义，不实现、不运行验证、不声明任何 AC 通过。

最新 main 带来的实质变化与处理：

| 变化 | 证据（main `64521ec`） | 本次处理 |
| --- | --- | --- |
| 公共模型新增能力类型 `models.kind`（schema 5），视频能力与视频任务页随后落在 schema 6 | `routeModels` 接受 `kind` 并写入（`configuration.go:369,467-474,532`）；手动编辑器新增「能力类型」（`web/src/features/editors.tsx:50`）；网关按 kind 拒绝端点错配（`internal/relay/proxy.go:150-155`，`model_not_chat` / `model_not_embeddings`） | 新增 C9、AC-11：导入必须显式写入能力类型，不得默认把远端模型一律当 chat；原设计「INSERT 不带 kind」与当前主干不一致，设计须同步修订 |
| 控制台由十页增至十一页（视频任务页，PR #154） | `web/src/shared/copy.ts:17` 的 `PAGE_ORDER` 含 `videos`；`tests/browser/console.mjs:827` 全页清单已为 11 项 | 原文「十页对等」口径更新为「全部控制台页面（现 11 页）」；其余页面断言不得弱化 |
| 固定测试编排更新（#147–#156）：`go-relay` 组改为 uncapped、`-v -timeout=0`；真实服务工作台旅程仍在 `tests/browser/console.mjs`（1280/1440/390），受控上游夹具在 `tests/browser/console.go` | `tests/change-rules.json`、`tests/browser/console.mjs`、`tests/browser/console.go` | `make verify-change` 口径不变；设计中的旅程落点须改为既有真实服务旅程，静态页 mjs 不能作为后端证据（见「验证与交付要求」） |
| 网关已有 `/v1/embeddings`、视频任务与 Playground 多轮旅程（PR #145/#152/#154），并有 `embeddings_test.go`、`video_test.go` 等全量断言 | `internal/relay/server.go:172`、`web/src/features/videos.tsx`、`tests/browser/console.mjs` | 列入「必须保留的相邻行为」；导入不得削弱或绕过这些断言 |

原产物中未受主干影响的选择（入口在模型页工具栏、读取复用核验出站路径与 `checking[id]` 防重入、服务端事务内权威去重、别名内联编辑、结果面板与回读共存等）全部保留，由设计在新基线复核后沿用或细化。

## 现状基线与实际缺口（基于当前 main 核对）

已有且直接复用的部分：

- **来源核验路径**：`POST /admin/api/upstreams/{id}/check`（`configuration.go:611`）已实现「解封服务端私有凭据 → GET `{URL}/models` → 校验 OpenAI 兼容列表」：10 秒超时（`configuration.go:659`）、1 MiB 响应上限（`configuration.go:672`）、协议校验（`configuration.go:680`，`object=list` 且 `data[].id` 非空）、401/403 → `upstream_rejected`（`configuration.go:692`）、超时 → `upstream_timeout`（`configuration.go:705`）、连接失败 → `upstream_connection_failed`。
- **模型写入路径**：`POST /admin/api/models` 创建公共模型 + 候选（`configuration.go:369` 起）：别名冲突 409 `alias_conflict`（`configuration.go:488`）、候选 ≤100 且同模型内服务唯一、别名规则 ≤128 字符且仅 `[A-Za-z0-9._-]`（`server.go:123`）、名称规则（`server.go:120`）、写入带 `model.write` 审计、事务 + `storage_unavailable`。当前 main 的同一路径还接受并校验 `kind`（`chat | embeddings | video`，`configuration.go:467-474`），创建时写入 `models.kind`（`configuration.go:532`）；视频类型仅在 schema 6 可用。
- **权限链（本项不得触碰）**：管理 API 平台管理员门槛（`server.go:270-273`）；控制台会话 Cookie 鉴权、写操作 Origin + CSRF 校验（`server.go:201,218`）；租户 catalog 与授权求交（`console_api.go:418-440`）；Key 授权要求同时存在租户授权（`console_keys.go:135`）；`/v1/models` 按 Key + 租户授权过滤（`server.go:532`）。
- **控制台契约**：React 控制台十一页（需求 01 交付 + 后续页）、模型页收藏/仅看收藏（`web/src/features/models.tsx`）、列表搜索 + 25 项/组分页惯例、`failure(...)` 中文错误码映射。模型编辑入口已含「能力类型」字段（`editors.tsx:50`），本次导入须与之一致。
- **凭据保护**：上游凭据加密存储、查询与错误不回显，编辑留空保留原值（`configuration.go:211,247-254`）。

实际缺口（本项全部新增内容）：

1. 核验拉到的模型 ID **只用于校验即丢弃**，没有任何接口把模型列表返回给用户。
2. 模型页唯一建模型入口是手动填写 `modelEditor`（`editors.tsx:42` 起），无「从服务读取 → 勾选 → 批量导入」旅程。
3. 无导入语义：去重、别名冲突处理、失败保留原配置、导入后授权零扩大、能力类型写入，均无对应接口与交互。

## 范围

- 平台管理员通过正式管理入口，对一个已配置凭据的服务发起「读取模型列表」：服务端用该服务私有凭据调用上游 `/models`，把可选项（远端模型 ID 列表）返回并在 UI 展示。
- 用户批量勾选后一次导入：每个勾选项生成一个公共模型（默认别名 = 远端模型 ID，单候选 = 该服务 + 该远端模型，能力类型 = 用户为本次导入显式选择的类型），与既有路由重复的项去重跳过；已有别名与手动填写内容不被改写。
- 失败（连接失败 / 401 / 403 / 超时 / 协议不符）时零写入、原配置不变、中文反馈可区分并可重试。
- 入口仅平台管理员；导入不创建任何租户授权或 Key 授权，`/v1/models` 与调用路径零变化。
- 全程简体中文；重复操作安全（重复点击不产生重复记录）；结果列表可搜索/分页，长模型名在桌面与 390px 可用。
- 前端落在 React 控制台（需求 01 基线）；入口放「模型托管」页工具栏（带服务选择）还是「服务」页行内动作，由设计决定。

范围外（本项不做）：

- 不自动填充价格、收费 Token 上界、租户授权、Key 授权；这些维持既有手动入口。
- 不做定时/后台同步、自动发现目录变更、持续对账；导入是一次性用户动作。
- 不改 `/v1/models`、`/v1/chat/completions`、`/v1/embeddings` 与路由选择逻辑；不引入多候选批量编排（每导入项单候选）。
- 不改核验动作本身的行为与语义（核验仍不返回、不存储模型列表）。
- 不按远端模型名称推断能力类型；不探测上游端点能力；不校验所选上游是否为受支持的视频供应商（与手动建模型同口径），不自动配置视频参数或计价。
- 真实供应商联调不在验收门槛内；需要真实凭据而未提供时按 Blocked 如实标注，不冒称真实集成。

## 已确认规则

| # | 规则 | 落点 |
| --- | --- | --- |
| C1 | 读取必须发生在服务端，使用该服务的私有凭据；凭据不出现在响应、UI、日志中 | 复用 `unseal` + 上游 `/models` 核验路径 |
| C2 | 展示可选项后由用户勾选，批量导入；每个可导入项经既有模型写入路径落库 | 复用 `POST /admin/api/models` 契约（含 kind 写入） |
| C3 | 去重键 = `(upstream_id, remote_model)` 已存在于任何路由候选；重复项跳过并明示，不产生重复路由 | 新增导入语义 |
| C4 | 已有别名、候选、手动填写内容永不被导入改写；目标别名冲突的项不导入并给出中文原因 | 对齐 409 `alias_conflict` |
| C5 | 读取阶段任何失败（失败/无权限/超时/协议错误）零写入，原配置不变，反馈可区分且可重试 | 对齐核验错误码 |
| C6 | 导入不隐式扩大租户或 Key 授权：不写 `tenant_model_grants`、`key_model_grants`，既有授权行不变；新模型在未授权前对租户/Key 不可见不可调 | 权限链零变化 |
| C7 | 中文反馈；重复操作幂等；结果列表分页/搜索可用，长模型名（含 128 字符及含 `._-` 的合法名）在 1280/390px 可用 | UI 契约 |
| C8 | 远端模型 ID 不满足别名规则（含 `:`、`/` 等字符或超长）的项不得以非法别名落库：给中文原因跳过，或由用户显式提供合法别名（交互形态设计定） | 对齐 `validAlias` |
| C9 | 能力类型显式确定：上游 `/models` 不携带能力信息，用户须为导入显式选择能力类型（默认 chat，可选 embeddings、video），服务端按所选写入 `models.kind`；不得按名称猜测。非法类型或当前 schema 不支持的类型（video 需 schema 6）零写入并返回既有 `invalid_model_kind`；导入后可在既有模型编辑入口调整 | 对齐 `routeModels` kind 校验与 `modelEditor` |

## 普通默认（沿用现状，非用户逐条指定；设计可细化形态，不可翻转结论）

- 读取前置条件与核验一致：服务已启用且凭据已配置（`configuration.go:625` 现状），禁用/无凭据服务给出中文说明；同一服务并发读取的防重入由设计决定（可参照 `checking[id]` + 409 `check_in_progress`）。
- 读取结果为瞬态数据，不落库、不进 `upstream_checks`；导入审计沿用既有 `model.write`。
- 别名默认 = 远端模型 ID；用户可逐项改别名（合法校验同现有）。同一批内两服务提供同一远端 ID 时按别名冲突处理并明示，不静默合并；设计可提供显式合并候选操作。
- 能力类型按批次选择（一次导入一个类型，默认 chat）是本次的推荐默认；设计如改为逐项选择，也必须保留默认值、显式确认与同样的可验证结果。单批 ≤100（沿用候选 ≤100 的量级约定），超出的选择分批提交并明示。
- 导入结果逐项标明别名与能力类型，便于核对；导入后模型的能力类型须在模型 API 与编辑入口可见，模型列表不得把导入模型显示为与 kind 矛盾的协议能力（可在本次做最小修正，不扩展其他模型页能力）。
- 导入阶段逐项事务：单项失败不影响已成功项，逐项结果（成功/跳过/失败 + 原因）中文展示，不伪造成功、不回滚已成功项。
- 大列表（百级可选项）沿用列表搜索 + 25 项/组分页惯例；勾选状态跨页是否保留、导入在途忙态与重复点击防护的具体形态由设计决定，但不得出现状态与保存结果不一致。
- 新接口遵循控制台 API 契约：会话鉴权、写操作 Origin + CSRF、`failure(...)` 错误格式、`storage_unavailable` 处理；新增错误码（如 `already_imported`）须同步登记前端词典。
- 预计无数据库 schema 变更；如设计确需（例如记录导入操作本身），必须走既有版本化迁移路径并覆盖旧库升级测试，且在设计中说明理由。

## 验收条件

| ID | 场景 | 操作 | 可观察结果 |
| --- | --- | --- | --- |
| AC-1 | 服务端读取 | 平台管理员在正式入口对一个已启用且已配置凭据的服务发起读取 | UI 展示该上游真实返回的远端模型 ID 可勾选列表；请求响应与页面任何位置均不含上游凭据；上游返回不符合协议时按 `upstream_protocol_error` 语义给中文反馈 |
| AC-2 | 批量勾选导入 | 勾选多个尚未导入的模型，选择能力类型后一次提交导入 | 每项生成一个启用公共模型：别名 = 远端模型 ID（或用户改写的合法别名），单候选 = 该服务 + 该远端模型，能力类型 = 本次所选；模型页可见、模型 API 返回的别名/候选/kind 与列表数据一致；全程一次确认、无逐项弹窗打断 |
| AC-3 | 去重 | 对已存在候选（同服务+同远端模型）的项再次勾选导入 | 该项被跳过并明示「已导入（别名 X）」；不产生第二条相同 `(upstream_id, remote_model)` 路由；其余选中项正常导入 |
| AC-4 | 别名与手动配置保留 | 目标别名与既有公共模型冲突（别名存在但候选不同）时导入 | 该项不导入，中文原因（别名冲突）；既有模型的别名、候选、能力类型、价格、授权、收藏全部不变；手动 modelEditor 流程（含能力类型字段）行为不变 |
| AC-5 | 读取失败保留原配置 | 分别构造连接失败、上游 401/403、超时、协议不符 | 均零写入：模型、候选、服务配置、检查记录不变；反馈中文且能区分失败类别（至少连接失败/无权限/超时三类）；可直接重试，重试成功后旅程正常 |
| AC-6 | 导入不扩大授权 | 导入后分别以未授权租户账号与未授权应用 Key 查看/调用 | 导入不写任何授权表；新模型不出现在租户 catalog、Key 模型列表与 `/v1/models`；既有租户/Key 授权集合逐项不变；显式走既有授权入口授权后按既有语义生效；能力类型不改变授权链，用错端点调用仍按既有 `model_not_chat` / `model_not_embeddings` 拒绝，且不因此产生或放宽任何授权 |
| AC-7 | 权限与会话契约 | 非平台管理员访问读取/导入接口；未登录；写操作缺 Origin/CSRF | 分别 403 `forbidden` / 401 / 403；控制台入口对非平台管理员不可见 |
| AC-8 | 重复操作 | 导入成功后重复提交同一批；快速连点导入按钮 | 不产生重复模型/候选；第二次提交按 AC-3 去重跳过或在途提示；页面状态与服务端保存结果一致 |
| AC-9 | 中文反馈与可用性 | 大列表（≥100 项）读取、搜索、翻页；含长模型名与合法特殊字符名（`._-`）；1280 与 390px | 列表可搜索、分页正确（计数、翻页不丢不重）；长名不破坏布局、完整可辨识（换行或省略+悬停）；窄屏无新增横向滚动；不满足别名规则的项按 AC-4/AC-8 同口径给出中文原因或提供合法别名编辑，绝不落库非法别名 |
| AC-10 | 回归与证据 | 固定回归与既有旅程 | `make verify-change`（项目固定回归入口，按 `tests/change-rules.json` 自动选组）通过；变更影响超出默认选组时按项目规则扩大测试；新增行为落入既有测试组（Go 接口/隔离/幂等测试、React 组件测试、真实服务浏览器旅程）；1280/390px 真实服务旅程覆盖「读取→勾选→导入→失败重试」关键步骤；不删除或弱化既有断言（核验、收藏、全部控制台页面导航对等（现 11 页，含视频任务页）、embeddings/视频/Playground 旅程、390px 约定）；架构审查与独立 QA 按流水线完成；不构成通过的标准沿用项目既有规则（静态页/跳过浏览器/截断日志不算）；不以手动整套 `make verify` 作为额外交付门槛 |
| AC-11 | 能力类型 | 分别选择 chat（默认）、embeddings、video 后导入；另提交非法类型或在不支持 video 的 schema 上选择 video | 导入项的 `kind` 与所选一致，模型 API 与编辑入口可见，导入结果标明该批类型；chat/embeddings 模型分别经对应网关端点调用按既有语义生效，视频模型不经 `/v1/chat/completions` 或 `/v1/embeddings` 调用（既有能力错配拒绝）；非法/不支持的类型 400 `invalid_model_kind` 且零写入；模型列表不显示与导入 kind 矛盾的协议能力 |

## 必须保留的相邻行为

- 核验动作（`POST upstreams/{id}/check`）行为、错误码与既有断言不变；核验仍不返回/不存储模型列表。
- 模型收藏/仅看收藏（#132/#133 交付）、模型编辑/启停/租户授权/上界/价格入口与断言不变；模型编辑器的能力类型字段与既有 chat/embeddings/video 语义不变。
- `alias_conflict`、候选 ≤100、优先级/权重校验、执行版本 `execution_revision` 语义、`model.write` 审计不变。
- 凭据加密与不回显、编辑留空保留原值、`new_credential_required` 不变。
- `/v1/models`、`/v1/chat/completions`、`/v1/embeddings`、视频任务、租户/Key 授权链零变化；`model_not_chat` / `model_not_embeddings` 等既有拒绝语义不变。
- 上游分页（limit/cursor）、`check_in_progress` 409、URL 归一化与私网策略不变。
- 控制台全部页面（现 11 页，含视频任务页）导航、390px 无横向滚动、主题切换、Playground 多轮与 SSE、收藏过滤等既有旅程断言不弱化；真实服务工作台旅程仍是 `tests/browser/console.mjs` 的完整流程。

## 验证与交付要求

- 正式回归入口：`make verify-change`（项目固定入口，按当前 `tests/change-rules.json` 自动选组）；变更影响超出默认选组时按项目规则扩大测试。合并前核对同版证据与最新 main，但不把手动整套 `make verify` 作为额外交付门槛。
- 当前选测映射（本次预期无需改 `tests/change-rules.json`）：`internal/relay/configuration.go` → `relay-go-local` → `go-relay`；新前端功能文件 → `react-features` → `node-react-components` + `browser-console-one-width`（390px）；`web/src/shared/error-codes.ts` → `react-shared` → `node-react-components` + `browser-console-quick`；`tests/browser/console.go` 夹具 → `browser-harness-go` → `go-tests-browser` + `browser-console-quick`；`tests/browser/console.mjs` 旅程 → `browser-harness-mjs` → `browser-console-quick` + `node-frontend`。如设计新增 Go 文件或模块边界，按规则登记，不靠 fallback 掩盖。
- `go-relay` 组现为 uncapped（`go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4`）；留证须完整、可复验，截断日志不算通过证据。
- 受控测试上游（明确标注的本地 HTTP 夹具）覆盖成功/401/403/超时/协议错误与导入旅程；真实供应商结果如另行获取，单独留证，不与受控证据混同。
- 真实服务工作台旅程以既有 `tests/browser/console.mjs`（默认 1280/1440/390，全页清单 11 项）与其受控夹具（`tests/browser/console.go`）扩展；独立 `tests/browser/*.test.mjs` 只作组件/静态检查，不替代启动真实 Go 服务的旅程。静态页或 protoc 产物不能证明后端 API 可用。
- 禁止凭据、内部环境信息进入 Issue、提交与日志；交付证据脱敏。
- 流水线后续：架构审查（`make architecture-check` 边界以当前 `architecture.json` 为准，预计无新模块边界）、独立 QA、草稿 PR；合并与部署分别记录。

## 未决问题

无需要用户决定的产品边界冲突。入口位置、并发防重入形态、勾选跨页保留、别名编辑交互、能力类型按批次或逐项、导入结果展示形态均属设计细节，按已授权自动推荐交设计节点决定并记录；设计不得弱化 C9/AC-11 与既有 AC-1–AC-10。
