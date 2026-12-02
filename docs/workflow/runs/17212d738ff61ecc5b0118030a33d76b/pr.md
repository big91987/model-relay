# 【产品功能】支持读取上游模型列表并勾选导入渠道

此前模型只能逐个手动填写，管理员无法使用已配置服务凭据直接查看上游提供哪些模型，也无法批量建模型。现在平台管理员可在「模型托管」页通过「从服务导入」，用服务端保存的私有凭据读取上游模型列表，勾选、逐项改别名、选择能力类型后一次批量导入，并得到逐项中文结果；读取失败零写入且可重试，重复导入收敛为跳过，导入不写任何租户或 Key 授权。关联 Issue：[#143](https://github.com/big91987/model-relay/issues/143)（接续原 [#88](https://github.com/big91987/model-relay/issues/88)，沿用原验收条件；依赖需求 01 已由 #110 / PR #140 合入）。

## 改了什么

### 后端（Go）

- 新增 `POST /admin/api/upstreams/{id}/models`：在服务端解封该服务的私有凭据并请求上游 `/models`，把远端模型 ID 返回给管理端；列表为瞬态数据，不落库、不写 `upstream_checks`。复用服务核验的 10 秒超时、1 MiB 响应上限、OpenAI 兼容协议校验与 `checking[id]` 防重入，失败按连接失败 / 401/403 / 超时 / 协议错误 / 其他 HTTP 错误区分，任何失败不写任何表。
- 新增 `POST /admin/api/upstreams/{id}/import-models`：批量导入（单批 1–100 项），可选 `kind`（`chat` 默认 / `embeddings` / `video`），校验口径与手动建模型的 `routeModels` 一致；非法类型或当前 schema 不支持的类型在任何写入前整批 400 `invalid_model_kind`。
- 逐项独立事务：按 `(upstream_id, remote_model)` 在事务前判定去重（重复项 `skipped` + `already_imported` + 既有别名）；目标别名已存在则 `alias_conflict` 且不动既有模型；成功项写入模型、`weighted` 路由策略、单候选、`model.write` 审计，`models.kind` 按本批显式写入。单项失败不回滚已成功项，响应逐项返回状态、别名、能力类型与原因。
- 路由分发显式识别 `check` / `models` / `import-models` 后缀，未知后缀仍为 404；未改拦截与鉴权（平台管理员、会话 Cookie、写操作 Origin + CSRF）。
- 无数据库 schema 变更（`models.kind` 自 schema 5 已存在）；不写 `tenant_model_grants` / `key_model_grants`；无 `architecture.json` 边界变更。

### 前端（React 控制台）

- `web/src/features/model-import.tsx`（新）：从服务导入面板——服务选择、批次能力类型（chat 默认 / embeddings / video）、读取、搜索与 25 项/组分页、全选当前筛选、跨页保留勾选、逐项别名编辑、100 项上限、忙态防连点、逐项中文结果（含别名、能力类型与既有别名）。命名规则只由服务端权威校验，面板不复述规则、不预禁用；失败项回显服务端中文原因，改别名后可重试。
- `web/src/features/models.tsx`：工具栏新增仅平台管理员可见的「从服务导入」；「协议能力」列由硬编码改为按 `row.kind` 显示聊天 / 文本向量 / 视频生成，未知值原样展示便于诊断。
- `web/src/shared/error-codes.ts`：登记 `already_imported`。

### 测试与测试设施

- `internal/relay/model_import_test.go`（新）：读取排序/去重/瞬态零写入、五类失败与 10 秒超时零写入、权限与 CSRF、去重与别名冲突及部分失败、100 项重放幂等、kind 写入与非法/不支持 kind 零写入、授权表逐行不变、读取防重入。
- `web/tests/model-import.test.tsx`（新）：默认 chat、读取与提交 kind、跨搜索结果保留选择、分页计数、任意别名可提交并由服务端返回中文原因、>100 禁用、回读期间结果保留、协议列按 kind 渲染。
- `tests/browser/console.go` / `console.mjs`：受控测试上游扩展为 4 个候选（含 100 字符长名、含 `._-` 合法名、需改别名的 `vendor/model:beta-1`）；真实 Go 服务工作台旅程新增「错误凭据读取 401 → 零写入 → 通过正式服务编辑修正凭据 → 读取 4 项 → 勾选并选 embeddings → 3 项导入 + 1 项服务端中文拒绝 → 改别名重试成功 → 协议列校验 → 重复导入 skip」，并保存面板与结果截图。
- 测试设施修复（H-1，非产品行为）：固定回归曾因视频列表读回时序在详情中取到旧任务行；旅程改为按任务身份等待新行落地后再打开详情，原「首帧图生视频」、任务身份与后续断言全部保留。

## 改动前后

界面证据均为真实 Go 服务 + 受控测试上游，1280 视口，主题「跟随系统」实际渲染为浅色，同一管理员会话。改动前为 main `64521eca144d3cadd4f9c0d07d1d09e81009ed6a`，改动后为候选 `working_tree_sha256=d26c62624654ad0e2e30b49519e79b554445fa9c1be21d0c44c1513ffc97e599`。协议列场景测试数据：服务 `Controlled 1280 · 供应商 API`，模型别名 `embeddings-1280`，搜索框 `embeddings-1280`。

| 场景 | 改动前（main `64521ec`） | 改动后（候选，研发交接） | 独立 QA 同场景复核 |
| --- | --- | --- | --- |
| 模型页工具栏与「协议能力」列 | ![改动前：无「从服务导入」，该模型显示 Chat Completions](https://github.com/big91987/model-relay/blob/workflow/17212d738ff61ecc5b0118030a33d76b/docs/workflow/runs/17212d738ff61ecc5b0118030a33d76b/development/evidence/before-model-protocol-1280.png?raw=true) | ![改动后：「从服务导入」出现，同一模型显示 Embeddings 文本向量](https://github.com/big91987/model-relay/blob/workflow/17212d738ff61ecc5b0118030a33d76b/docs/workflow/runs/17212d738ff61ecc5b0118030a33d76b/development/evidence/after-model-protocol-1280.png?raw=true) | ![QA 独立复核同场景](https://github.com/big91987/model-relay/blob/workflow/17212d738ff61ecc5b0118030a33d76b/docs/workflow/runs/17212d738ff61ecc5b0118030a33d76b/qa/evidence/qa-after-model-protocol-1280.png?raw=true) |

从服务导入面板为新增界面，改动前不存在该面板；读取、勾选与结果场景：服务 `Import fail 1280`（凭据已通过正式编辑入口修正），能力类型 embeddings，候选 4 项：`controlled-embedding-very-long-name-abcdefgh`、`controlled-model`、`controlled.embedding_v2-alpha`、`vendor/model:beta-1`。结果态为导入 3 项、失败 1 项（`vendor/model:beta-1` 默认别名非法，服务端中文原因）；随后改别名重试成功。

| 场景 | 改动后（候选，研发交接，1280） | 独立 QA 复核（1280） | 独立 QA 复核（390） |
| --- | --- | --- | --- |
| 读取后勾选、别名编辑与能力类型 | ![研发交接：面板勾选 4 项、embeddings](https://github.com/big91987/model-relay/blob/workflow/17212d738ff61ecc5b0118030a33d76b/docs/workflow/runs/17212d738ff61ecc5b0118030a33d76b/development/evidence/after-model-import-panel-1280.png?raw=true) | ![QA 1280：导入面板与选择态](https://github.com/big91987/model-relay/blob/workflow/17212d738ff61ecc5b0118030a33d76b/docs/workflow/runs/17212d738ff61ecc5b0118030a33d76b/qa/evidence/qa-model-import-panel-1280.png?raw=true) | ![QA 390：导入面板与选择态](https://github.com/big91987/model-relay/blob/workflow/17212d738ff61ecc5b0118030a33d76b/docs/workflow/runs/17212d738ff61ecc5b0118030a33d76b/qa/evidence/qa-model-import-panel-390.png?raw=true) |
| 逐项中文结果 | ![研发交接：3 项已导入、1 项中文原因](https://github.com/big91987/model-relay/blob/workflow/17212d738ff61ecc5b0118030a33d76b/docs/workflow/runs/17212d738ff61ecc5b0118030a33d76b/development/evidence/after-model-import-results-1280.png?raw=true) | ![QA 1280：逐项中文结果](https://github.com/big91987/model-relay/blob/workflow/17212d738ff61ecc5b0118030a33d76b/docs/workflow/runs/17212d738ff61ecc5b0118030a33d76b/qa/evidence/qa-model-import-results-1280.png?raw=true) | ![QA 390：逐项中文结果，页面级无横向滚动](https://github.com/big91987/model-relay/blob/workflow/17212d738ff61ecc5b0118030a33d76b/docs/workflow/runs/17212d738ff61ecc5b0118030a33d76b/qa/evidence/qa-model-import-results-390.png?raw=true) |

## 如何验证

### 复现步骤（真实 Go 服务）

1. 在候选分支执行项目固定回归入口 `make verify-change`（按 `tests/change-rules.json` 自动选组；本次为 core、go-relay、go-tests-browser、node-frontend、node-react-components、browser-console-quick），保留完整未截断日志。
2. 以平台管理员登录真实 Go 服务控制台，进入「模型托管」→「从服务导入」。
3. 选择已启用且已配置凭据的服务，选择能力类型（默认对话，可改文本向量 / 视频生成），点「读取模型列表」。
4. 在返回列表中搜索、翻页、勾选多项，逐项确认或修改公共模型别名，点「导入所选模型」；查看逐项中文结果。
5. 失败路径：对错误凭据服务读取，确认中文 401、模型数不增加、按钮仍可重试；通过「供应商与服务」正式编辑入口修正凭据后重试。
6. 重复路径：再次勾选同一模型并导入，确认返回「已通过别名 X 导入」，无重复模型或候选。
7. 授权隔离：导入后不新增授权，未授权租户/Key 看不到也调不到新模型；经既有授权入口显式授权后，按既有端点与能力类型语义调用。

### 实际执行结果（同版证据）

候选内容 `working_tree_sha256=d26c62624654ad0e2e30b49519e79b554445fa9c1be21d0c44c1513ffc97e599`，基线 `64521eca144d3cadd4f9c0d07d1d09e81009ed6a`。QA 独立用 `tests/evidence` 复算摘要一致，`source_unchanged=true`。

| 门禁 | 回执 | 结果 |
| --- | --- | --- |
| 固定增量回归 | tests 执行 19，命令修订 49，真实宿主监听，日志 1,024,075 字节、未截断 | **exit 0**；6/6 组通过：core（format-check/vet/build）、go-relay（`-race -timeout=0`，`ok internal/relay 502.839s`）、go-tests-browser、node-frontend（70/70）、node-react-components（19 文件 91/91，含新增 6 个导入用例）、browser-console-quick（1280/1440/390 真实 Go 服务旅程全部 `result=passed`，`provider=controlled_http_not_supplier`） |
| 架构审查 | code_review 执行 20，命令修订 47，候选快照 `20569dd6352d2fdb0395f7a2e942231b44f119d1` | **exit 0**；`architecture_model_status=no_findings`，`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`model_called=true`、`source_unchanged=true`；上一轮 `business_rule_ownership` 返工在最终候选上闭环 |
| 独立 QA | qa 执行 21，报告 `qa/acceptance-report.md` | **Go（受控测试上游范围）**；1280/1440/390 真实服务旅程独立通过；12 个定向 Go 用例全部 PASS（读取排序/瞬态、五类失败与 10.57s 超时零写入、重试、权限、去重/别名冲突/部分失败、100 项重放、kind 写入/拒绝、授权表逐行不变、并发读守卫）；真实 `ModelsPage` 组件验证非平台成员无导入入口、平台管理员可见（2/2） |
| 授权与网关补证 | qa 执行 23，报告 `qa/import-grant-gateway-supplement.md`，原始日志 `qa/evidence/qa-import-grant-gateway.log` | 同一条回执串起：正式读取 3 个远端模型 → 正式分批导入 chat/embeddings/video 均 `imported` → 授权表导入前后均 0 行 → 未授权租户/Key catalog 与 `/v1/models` 为 0、调用 403 `model_forbidden` 且上游命中 0 → 经既有入口显式授权后 `/v1/models` 恰为 3 项 → chat/embeddings 在正确端点均 200 且上游实收对应远端模型；4 次错配与 video 调用均 400（`model_not_chat` / `model_not_embeddings`），无意外上游请求，授权行不变 |
| 人工确认 | approval 执行 24 | 已核对同版固定回归、架构审查与独立 QA，按既有授权确认交付 |

## 说明与限制

- **受控测试上游，不是真实供应商。** 所有读取、导入与网关成功证据来自明确标注为测试上游的隔离 HTTP 夹具（`provider=controlled_http_not_supplier`），不代表真实供应商集成。真实上游模型列表与真实 401/超时/协议错误证据需用户通过受支持私有配置提供凭据；当前未提供，按 **Blocked** 记录，不冒称通过。
- **真实监听回归以执行 19 为准。** 研发会话所在的沙箱禁止本地 TCP 监听（bind EPERM），因此研发会话没有把固定入口当作通过证据；宿主执行 19 的完整未截断日志才是固定回归依据。QA 补证执行 23 使用进程内生产 `ServeHTTP` 全链与真实 HTTP 请求对象，不新建监听端口，也不替代执行 19。
- **快速连点的客户端防护为静态复核。** 服务端幂等已实测（100 项重放全部 skip、浏览器重复导入 skip）；即使客户端忙态防护失效，服务端也不会产生重复模型或候选。
- **非平台管理员入口隐藏**已在真实 `ModelsPage` 组件上独立验证（非平台成员不可见、平台管理员可见），服务端权限另由 Go 用例覆盖；未额外增加租户成员的整条浏览器旅程。
- **视频首帧旧竞态属测试设施**（H-1）：执行 17 的唯一失败为 1440 视频旅程在列表读回前取到旧任务行；产品详情正确渲染被点击的行。已用任务身份确定性等待修复并保留原断言，执行 19 与 QA 三视口均通过。
- **导入不填价格。** 与手动建模型同口径，导入后仍需经既有价格入口配置调用价格，才可在网关按既有计费语义调用；授权同理只走既有入口。
- **非阻塞观察（未要求本轮返工）**：新增 Go 用例 `TestUpstreamModelImportBatchLimitIdempotentReplayAndGrants` 读取租户 catalog 时断言 `data` 字段，而接口实际返回 `items`/`total`，该断言实际为空断言；产品行为已由 QA 补证的 `items`+`total` 核验、`/v1/models` 与浏览器证据支撑，建议后续单独硬化该用例时修正，不影响本需求结论。
- 未新增或放宽任何权限：平台管理员门槛、会话 + CSRF、租户/Key 授权求交、`/v1/*` 路由与能力错配拒绝语义均未改。

## 待确认事项

- **PR 与合并**：本 PR 由平台连接器创建，创建不代表已合入；合并与部署分别记录。合入前需核对同版证据与最新 main 无冲突。
- **真实供应商集成**：待用户提供受支持私有配置与凭据后，补真实上游只读模型列表及失败分类证据，单独留档；在此之前维持 Blocked。
- **后续测试硬化（非阻塞）**：上述 catalog 断言可在独立维护任务中修正为 `items`/`total`，修正后需重新取同版回归证据；本次候选已冻结，不在此 PR 内改动。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
