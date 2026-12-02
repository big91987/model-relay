# 设计方案：读取上游模型列表并勾选导入渠道（Issue #143，需求 07）

基线：main `64521eca144d3cadd4f9c0d07d1d09e81009ed6a`（schema 6，2026-12-02；上一版基于 `917bf6b`）。
需求输入：同目录 `requirements.md`（AC-1–AC-11、C1–C9，2026-12-02 复核版）。本文只定改动位置、接口契约、关键行为与失败处理；用例编写与执行归研发。

本轮按用户要求只并入最新主干带来的实质变化，**原 D1–D9 与既有结论逐条保留**。实质变化：公共模型能力类型 `models.kind`（C9/AC-11）、控制台 11 页口径、固定测试编排（真实服务工作台旅程在 `tests/browser/console.mjs`）。原「无 schema/授权/architecture.json 变更」的结论仍成立。

## 方案概述

在既有「服务核验」出站探测路径之上新增两个平台管理员接口：`读取模型列表`（复用核验的解封/校验/超时/1MiB 参数，结果瞬态不落库）与 `批量导入`（逐项事务走既有 models / model_route_policies / route_candidates 写入路径，事务内去重与别名检查，并按本批显式选择的能力类型写入 `models.kind`）。前端在模型托管页新增「从服务导入」流程（选服务 → 选能力类型 → 读取 → 勾选/改别名 → 一次提交 → 逐项中文结果），同时把模型列表「协议能力」列由硬编码改为按 kind 显示。无 schema 变更（只写既有 kind 列），无授权链变化，无 architecture.json 边界变化。

## 改动位置

| 文件 | 改动 |
| --- | --- |
| `internal/relay/configuration.go` | ① 从 `checkUpstream`（main configuration.go:611）提取共享出站探测助手 `probeModels`：解封 → GET `{URL}/models` → 读 ≤1MiB（:672）→ 协议校验（:680，`object=="list"`、`data[].id` 非空），保留 10s 超时（:659）、401/403 → `upstream_rejected`（:692）、超时分类（:705）。`checkUpstream` 改为调用助手，落库行为与返回体逐字节不变。② 新增读取处理器与导入处理器（见下）。③ `upstreams()` 路径分发（:86）扩展已知后缀 `/models`、`/import-models`；未知后缀维持 404。两个处理器不新建 Go 文件（configuration.go 已在 `relay-go-local` 选测组内）。④ 导入写入按请求的能力类型写 `models.kind`（schema 5+），校验与 `routeModels`（configuration.go:488-496）同口径。 |
| `web/src/features/model-import.tsx`（新） | 导入流程组件：服务选择、批次能力类型选择、读取、可选项（搜索 + 25 项/组）、逐项别名编辑、勾选、批量导入、逐项结果（含 kind）。 |
| `web/src/features/models.tsx` | 工具栏新增「从服务导入」按钮（仅 `c.user.platform`）；把导入面板的打开状态提升到 `ModelsPage`，面板渲染为 `AsyncBody` 的兄弟节点（D7）；「协议能力」列（models.tsx:116）由硬编码改为按 `row.kind` 显示（D11）。 |
| `web/src/shared/error-codes.ts` | 登记新增码 `already_imported`（词典注释要求新增 Go 错误码必须同步登记）；`invalid_model_kind` 已由最新主干预先登记（error-codes.ts:25），不重复添加。 |
| `tests/browser/console.go` | 受控上游夹具扩展 `/v1/models` 多模型列表（含长模型名、含 `._-` 的合法名、与既有候选重复的项），供真实服务旅程读取与导入；错误形态复用现有受控 bearer 校验（错误凭据 → 401），夹具继续明确标注为测试上游、不代表真实供应商。 |
| `tests/browser/console.mjs` | 既有真实服务工作台旅程扩展「读取 → 勾选 → 改别名 → 选能力类型 → 导入 → 重复导入 skip → 失败（无权限/错误凭据）→ 修正后重试成功」，并断言导入后模型行「协议能力」与所选 kind 一致（至少覆盖 embeddings）；三视口默认 1280/1440/390；全页清单保持 11 项（console.mjs:827，页面顺序见 copy.ts:17）。 |
| 测试文件 | `internal/relay/model_import_test.go`（Go 接口/隔离/幂等/kind/授权表逐行不变）、`web/tests/model-import.test.tsx`（组件状态机与显示一致性）。均落在既有选测分组内，无需改 `tests/change-rules.json`。 |

上一轮工作区草稿已含 `probeModels` 提取与两个处理器，但 `importOneModel` 的 `INSERT models(alias,enabled,revision)` 仍是旧形态、缺 kind，测试也未覆盖 kind（requirements 已指出）。研发在同一草稿上补 kind 与测试即可，不推翻既有实现。

不改动：`architecture.json`（新前端文件落在 `console-features` 既有模块内且只依赖 `console-shared`；Go 同包内调用，`relay` 模块 allow=[] 不受影响）、数据库 schema（`models.kind` 自 schema 5 已存在）、`server.go` 平台管理员门槛（server.go:270-273）与 POST 的 Origin+CSRF 校验、`/v1/*`、核验动作语义。模型 API（`RouteModel.kind`）与模型编辑器「能力类型」（`editors.tsx:50`）已能展示/修改 kind，无需改动。

## 新接口契约

### 1. 读取模型列表：`POST /admin/api/upstreams/{id}/models`

请求体：`{"expected_execution_revision": <int64>}`（与核验同构，防陈旧读取）。

前置与冲突（在 `server.mu` 下判定，语义与 main configuration.go:623-641 一致）：

| 条件 | 响应 |
| --- | --- |
| 服务不存在 | 404 `not_found` |
| `expected_execution_revision` 不匹配 | 409 `configuration_conflict` |
| 同一服务已有核验或读取在途（共享 `server.checking[id]`） | 409 `check_in_progress` |
| 服务停用或未配置凭据 | 400 `upstream_unavailable` |
| 存储读失败 | 503 `storage_unavailable` |

出站失败（零写入：不写 `upstream_checks`、不写任何表，服务端无任何状态残留，`checking[id]` 由 defer 释放）：

| 上游形态 | 响应 |
| --- | --- |
| 连接失败 / 解封失败 | 502 `upstream_connection_failed` |
| 上游 401 / 403 | 502 `upstream_rejected` |
| 超时（10s，与核验同参数） | 504 `upstream_timeout` |
| 协议不符（同核验校验标准）或超 1MiB | 502 `upstream_protocol_error` |
| 其他非 2xx | 502 `upstream_http_error` |

成功响应（200）：

```json
{
  "upstream_id": 3,
  "execution_revision": 2,
  "fetched_at": "2026-12-01T00:00:00Z",
  "duration_ms": 320,
  "data": ["model-a", "model-b"]
}
```

`data` 为按字符串升序去重后的远端模型 ID（展示稳定性与分页确定性）；不裁剪空白、不做别名预判、不推断能力类型，如实返回上游内容。响应不含任何凭据字段（C1）。读取在途期间持有 `server.checking[id]`，与核验互斥。

### 2. 批量导入：`POST /admin/api/upstreams/{id}/import-models`

请求体：`{"kind": "chat|embeddings|video", "items": [{"remote_model": "...", "alias": "..."}]}`。

- `kind` 可省略，省略即 `chat`（与既有模型的默认能力类型一致）；前端始终显式发送用户所选值。
- 校验与 `routeModels` 同口径：取值不在三者内 → 400 `invalid_model_kind`；`embeddings` 需 schema ≥5、`video` 需 schema ≥6（`videoKindSchema`，video_policy.go:35）→ 否则 400 `invalid_model_kind`，**整批零写入**（在任何事务/共享锁写入之前拒绝，C9/AC-11）。
- `items` 为空或 >100 → 400 `invalid_request`（单批上限 100，沿用既有候选 ≤100 的量级约定；超出的选择分批提交，UI 明示）。
- 服务只需存在（与 `POST /admin/api/models` 的候选校验同口径，不要求启用——停用服务允许按既有手动路径建候选）。无需 `expected_*` 乐观锁：幂等性由事务内去重与别名冲突保证。

处理：整个批次在 `server.mu.Lock()` 下逐项处理（与 `routeModels` 同一互斥面）；每项一个独立事务，事务内依次执行：

1. 校验：`alias` 过 `validAlias`（server.go:123）否则该项 `failed / invalid_model`；`remote_model` 过 `validName`（server.go:120）否则 `failed / invalid_route_candidate`。校验失败项零写入（C8）。
2. 去重：事务内查 `(upstream_id, remote_model)` 已存在于任何 `route_candidates`（JOIN `models` 取既有别名）→ `skipped / already_imported` + `existing_alias`，不产生第二条相同路由（C3）。
3. 别名冲突：`routeModel(alias)` 已存在 → `failed / alias_conflict`，既有模型的别名、候选、能力类型、价格、授权、收藏全部不动（C4，对齐既有 409 语义）。
4. 写入：schema ≥5 时 `INSERT models(alias,enabled,revision,kind) VALUES(?,true,1,?)`，kind 为本批所选；schema <5 时只有 `chat` 可达（其余已在开头拒绝），按既有 `INSERT models(alias,enabled,revision)` 写入，读回默认 chat。随后 `model_route_policies` 写 `weighted`；`route_candidates` 写单候选 `(upstream_id, remote_model, enabled=true, priority=0, weight=1, execution_revision=1)`——默认值与手动 `modelEditor` 一致；schema≥3 时写 `model.write` 审计；`configChanged`；提交。单项失败只回滚该项，不影响已成功项（逐项事务）。

成功响应（200，永远逐项给结果，不伪造成功）：

```json
{
  "upstream_id": 3,
  "kind": "embeddings",
  "results": [
    {"remote_model": "gpt-4o", "alias": "gpt-4o", "kind": "embeddings", "status": "imported", "code": ""},
    {"remote_model": "gpt-4o", "alias": "gpt-4o", "kind": "embeddings", "status": "skipped", "code": "already_imported", "existing_alias": "gpt-4o"},
    {"remote_model": "o1", "alias": "o1", "kind": "embeddings", "status": "failed", "code": "alias_conflict"}
  ],
  "imported": 1, "skipped": 1, "failed": 1
}
```

`kind` 在批级与每个逐项结果中都回显，便于核对（默认条款：结果逐项标明别名与能力类型）；`skipped` 项的 `kind` 表示本次请求类型，不表示既有模型被改型，UI 以 `existing_alias` 说明既有归属。批次完成后（有 ≥1 项 imported）调用一次 `server.configurationChanged()`。不写 `tenant_model_grants`、`key_model_grants`，不改任何既有授权行（C6；AC-6 以导入前后两表逐行比对为验收）。批次内顺序处理，后项撞前项新别名自然得到 `alias_conflict`。并发重复导入由进程内互斥 + 事务内复查收敛为 skip/conflict，不产生重复行，也不以 `storage_unavailable` 形态暴露（唯一约束冲突按 `alias_conflict` 呈现）。

## 设计决定（对需求默认中「由设计决定」项的落定）

- **D1 入口位置**：模型托管页工具栏「从服务导入」按钮（与「仅看收藏」同排，仅平台管理员可见）。导入产物是公共模型，用户在模型页管理模型；`usePageAction` 每页仅支持一个动作（已被「接入模型」占用），故用工具栏按钮。服务页保持只读展示，不加重导入入口。
- **D2 读取防重入**：复用 `server.checking[id]` 与 409 `check_in_progress`，不新增状态。核验与读取互斥：同一服务同一时刻只有一个出站探测。词典文案不变。
- **D3 去重位置**：服务端事务内权威去重（C3 是不可翻转结论，不能依赖客户端陈旧列表）；客户端对已加载模型列表做的「已导入」标记仅为提示，与服务端结果不一致时以服务端为准。
- **D4 别名交互**：每行内联别名输入框，默认 = 远端模型 ID；客户端按与 `validAlias` 相同规则（≤128 字符、仅 `[A-Za-z0-9._-]`）即时校验。远端 ID 不满足别名规则的行仍如实列出，但勾选框禁用并显示原因「远端模型名不符合公共模型命名规则，需修改别名后才能导入」；用户改出合法别名后可勾选。远端模型本身过不了 `validName` 的行不可导入（别名无法补救）。服务端为最终防线。
- **D5 勾选状态**：按远端模型 ID 为键存于组件状态，跨搜索、跨页保留；页头提供「全选（当前筛选 N 项）」。导入提交后清空勾选、展示逐项结果；重复提交同一批会得到逐项 skip（AC-8 幂等）。
- **D6 单批上限**：100 项。选中超限时导入按钮禁用并提示「单次最多导入 100 项，请分批提交」。
- **D7 结果展示与页面刷新**：面板挂在 `ModelsPage`（`AsyncBody` 兄弟节点），导入成功后走既有写后回读（`reloadPageAndWait` / `readbackPending` 约定）刷新背后表格，面板与其结果不受回读卸载影响。若把面板放在 `AsyncBody` 子树内，回读会把整棵子树替换成 loading 并丢失结果展示——这是本设计规避的坑。结果表列：远端模型 / 结果（已导入 / 已跳过 / 失败）/ 别名 / 能力类型 / 中文原因（`errorCodes` 映射 + `existing_alias` 插值「已通过别名 X 导入」）。
- **D8 无 schema 变更**：读取瞬态不落库；导入只写既有表与既有 kind 列；不新增「导入操作记录」表（逐项 `model.write` 审计已满足追溯）。
- **D9 前端传输**：经 `ApiClient.request`（会话 Cookie + CSRF + epoch 绑定），错误经 `ConsoleError` → `errorCodes` 中文映射；无新增共享层能力，`model-import.tsx` 只依赖 `console-shared` 与同目录模块（架构约束 `frontend_features` 保持成立）。
- **D10 能力类型按批次显式选择**：导入面板在「服务」旁提供「能力类型」单选（对话 chat（默认）/ 文本向量 embeddings / 视频生成 video），一次导入只取一个类型；帮助文案与 `modelEditor` 一致（video 仅经视频任务页管理 API 提交，网关对话/向量端点会被能力错配拒绝）。不按远端名称推断；不探测上游能力。服务端写入 schema ≥5 的 `models.kind`，非法或当前 schema 不支持的类型整批 400 `invalid_model_kind` 零写入；导入后在既有模型编辑入口用 PATCH 调整。选择逐项能力类型被否决：会放大交互与契约而无验收收益。
- **D11 模型列表显示一致性（最小修正）**：`models.tsx:116`「协议能力」列不再对所有行硬编码 Chat Completions，而是按 `row.kind`（RouteModel 已返回，schema ≥5；旧库缺省 chat）显示：`chat` → 保留现文案「Chat Completions · 普通 / SSE（以服务核验和调用证据为准）」；`embeddings` → 「Embeddings 文本向量（以服务核验和调用证据为准）」；`video` → 「视频生成（管理 API 提交，网关对话/向量端点拒绝）」；未知值原样附带「能力类型」前缀。只修正该列，不扩展模型页其他能力（不改编辑器、价格、授权、收藏等）。

## 受影响共享组件、接口与旅程

- 共享 UI：`AsyncBody` / `usePageData` / `usePageAction` 的既有回读约定（D7），不新增共享导出。
- 接口：`POST /admin/api/models` 的 kind 语义被导入复用（同校验、同写入），但该接口行为不变；读模型接口 `GET /admin/api/models[/alias]` 已在返回体含 `kind`，无契约变更。
- 旅程：真实服务工作台旅程 `tests/browser/console.mjs`（1280/1440/390，11 页全清单）与受控夹具 `tests/browser/console.go`；模型页组件旅程由 `node-react-components` 覆盖。

## 不变式（实现与测试都不得翻转）

- C1：凭据只出现在服务端内存；读取/导入响应、UI、日志均无凭据。
- C5 / AC-5：读取阶段任何失败零写入——`upstream_checks`、`models`、`route_candidates`、服务配置全部不变；反馈按连接失败 / 无权限（401/403）/ 超时三类起可区分，且可直接重试。
- C6 / AC-6：导入不写授权表；新模型在显式授权前对租户 catalog、Key 模型列表、`/v1/models` 不可见。
- C9 / AC-11：导入项 `kind` 与用户所选一致并在模型 API/编辑入口可见；非法或不支持（embeddings 需 schema ≥5、video 需 schema ≥6）类型整批 400 `invalid_model_kind` 且零写入；不按名称猜类型；模型列表不得把导入模型显示为与 kind 矛盾的协议能力。
- 核验动作行为、错误码、`upstream_checks` 记录不变（共享助手只做提取，不改观测行为）；`alias_conflict`、候选 ≤100、`execution_revision` 语义、`model.write` 审计、凭据不回显、`new_credential_required`、上游分页、`check_in_progress` 409 全部维持现状。

## 设计引入的验证风险（QA/研发关注点）

1. **共享探测助手提取**：`checkUpstream` 的观测行为（记录字段、canceled 优先于 timeout 的判定顺序、耗时写回、`upstream_http_error` 分支）必须逐字节不变；既有核验断言不得弱化，提取后必须先跑 `go-relay` 组全量再继续。
2. **路径后缀分发**：`upstreams()` 的 ID 解析需先剥离已知后缀再 ParseInt；`/upstreams/3/未知` 仍须 404；`/upstreams/3/import-models` 不得被 `/models` 后缀误吞（实现时以测试钉住）。
3. **批量互斥面**：导入持 `server.mu` 时间随批量增大（100 项 × 单项事务），与管理 API 串行；不涉及 `/v1` 数据路径。验证以 100 项批次导入的耗时与正确性为准，不需并发优化。
4. **回读与面板共存**：D7 的挂载位置若被实现偏移（面板进入 `AsyncBody` 子树），回读会吞掉结果展示——React 组件测试需钉住「导入成功后结果仍在且表格已刷新」。
5. **390px**：勾选列 + 别名输入 + 长名（`TechnicalValue` 横向滚动区）三列并存在窄屏不得产生页面级横向滚动；沿用 `table-wrap` 内滚约定。
6. **kind 写入路径（本轮新增风险）**：草稿 `importOneModel` 的 INSERT 仍不带 kind，若不修会令 embeddings/video 导入落为 chat，直接违反 C9/AC-11。实现须与 `routeModels` 同口径校验（含 schema 门槛）并整批先拒绝非法类型；测试逐行断言 `models.kind`、GET 模型/DTO `kind`、结果回显 kind，以及非法/不支持类型零写入（`models`、候选、审计、`config_changed` 均不变）。video 模型还须在浏览器旅程或 Go 断言中确认不经 `/v1/chat/completions`、`/v1/embeddings` 生效（既有 `model_not_chat` / `model_not_embeddings` 拒绝语义不变）。
7. **模型列表显示一致性（本轮新增风险）**：`models.tsx` 的「协议能力」列必须随 kind 变化，React 组件测试需覆盖 chat/embeddings/video 三种渲染，避免导入非 chat 模型后页面仍显示 Chat Completions。

## 测试落点（分组级映射；用例细节与执行归研发）

| 验收 | 落点 | 分组 |
| --- | --- | --- |
| AC-1/AC-5/AC-7 读取：成功列表、五类失败零写入（连接失败/401/403/超时/协议错均由隔离 httptest 上游驱动）、前置/冲突 409、凭据不回显、非管理员 403、CSRF | `internal/relay/model_import_test.go`（隔离 httptest 上游 + 临时库，`consoleInstallation` 为 schema 6 新装） | go-relay |
| AC-2/AC-3/AC-4/AC-6/AC-8/AC-11 导入：建模型+单候选+审计、kind 逐行正确、去重 skip 带既有别名、别名冲突零写入、授权表逐行不变、重复批次幂等、>100 上限、逐项事务部分失败、非法/不支持 kind 400 零写入 | 同上 | go-relay |
| 面板状态机、能力类型选择与默认值、勾选跨页、别名即时校验禁选、忙态防连点、错误中文映射、结果展示与回读共存（D7）、结果含 kind、「协议能力」列按 kind 显示（D11） | `web/tests/model-import.test.tsx`（必要时在既有 models 组件测试补断言） | node-react-components |
| 真实服务旅程「读取 → 勾选 → 改别名 → 选 kind → 导入 → 重复 skip → 401 失败 → 修正后重试成功」，1280/1440/390；夹具扩展 `/v1/models`（受控上游，明确标注测试上游）；超时/协议错等其余失败类别由上面的 Go 隔离上游覆盖，三视口不重复等待 | `tests/browser/console.mjs` + `tests/browser/console.go` | browser-console-quick / go-tests-browser（console.go 变更）；固定门槛全旅程 |
| 既有断言回归：核验、收藏、11 页对等、390px 约定、embeddings/视频/Playground 旅程 | 既有用例零改动跑通 | `make verify-change`（项目固定回归入口，按规则自动选组；变更影响超出默认选组时按项目规则扩大）；架构审查与独立 QA 按流水线完成；不以手动整套 `make verify` 作为额外交付门槛 |

`go-relay` 组现为 uncapped 的 `go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4`；留证须完整、不截断。当前选测映射预期无需改 `tests/change-rules.json`：`configuration.go` → `relay-go-local` → `go-relay`；新前端功能 → `react-features` → `node-react-components` + `browser-console-one-width`（390px）；`error-codes.ts` → `react-shared` → `node-react-components` + `browser-console-quick`；`tests/browser/console.go` → `browser-harness-go` → `go-tests-browser` + `browser-console-quick`；`tests/browser/console.mjs` → `browser-harness-mjs` → `browser-console-quick` + `node-frontend`。独立 `tests/browser/*.test.mjs` 只作组件/静态检查，不替代启动真实 Go 服务的旅程。

## 未决问题

无。入口、防重入、勾选、别名、结果展示、能力类型按批次选择均已由 D1–D11 落定，无需用户再决定。真实供应商凭据未提供，真实集成证据按 Blocked 如实标注；受控夹具证据单列，不冒称真实供应商通过。
