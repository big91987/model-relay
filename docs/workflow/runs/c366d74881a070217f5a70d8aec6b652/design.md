# 设计方案：请求 ID 精确查询复验与补缺（Issue #92）

基线：main `0a6874c`（任务分支起点，含 2026-12-01 合入的「按 Relay 模块选测」规则 #161；前置 01/#110/PR #140 已合入）。需求基线见同目录 `requirements.md`（AC-1～AC-6、G1～G6 编号沿用，本设计不改变其含义）。节点 design，执行 9。

结论：后端契约与权限模型不动；产品改动只有四处小点（服务端筛选值 trim、FilterForm 提交 trim、DataTable 空态文案参数化、RecordsPage 按激活筛选选择空态），其余全部是测试证据补齐。候选改动已在工作区存在且与本设计一致；研发节点只需合并 `tests/browser/console.mjs` 的两处冲突、局部验证后走 `make verify-change`。`architecture.json` 已核对，模块边界与依赖方向不变，无需更新；当前树 `make architecture-check` 为 conformant（snapshot `3f2d7ca4…`）。

## 1. 已确认基线（复验结论，设计依据）

- 列表 `request_id` 为 `r.id=?` 精确等值（`internal/relay/console_reports.go:57` 的筛选循环，列 `r.id`），非 LIKE；按 ID 详情同路径 `r.id=?`（`console_reports.go:75`），未命中/越权统一 404，不泄露存在性。
- 查询与详情共用 `reportScope`（`internal/relay/console_collection.go:38`）：平台管理员给定 `tenant` 参数时同样按 `c.tenant_id=?` 收窄，租户角色按 `key_controls.tenant_id`，开发者另加 `key_diagnostic_members`；usage 分析与 CSV 导出共用同一 `where`，口径一致。
- 时间筛选非法 400 `invalid_time_filter`；前端 `setFilters` 提交后页码回 1（`web/src/app/App.tsx:391`）；`pageKey` 含 `JSON.stringify(filters)`（`App.tsx:456`）→ 换筛选整页重挂载、`usePageData` 回到 loading，旧行结构上不可能残留（AC-2「无残留旧行」已有机理，只需回归固定）。
- 行级「详情 / 核对」→ `requestDetail`（`web/src/features/editors.tsx:283`）用 `c.scoped(...)` + `encodeURIComponent(id)`，详情标题 `请求详情 · ${id}`（`editors.tsx:336`），与列表同 scope 同一条记录。「直达详情」沿用此路径，不加新端点/深链。
- 受控测试模式可产出本任务全部记录形态：SSE 与 429 拒绝（`internal/relay/console_http_test.go`）、上游临时失败 failover 多尝试与持续失败最终失败（`internal/relay/routing_test.go`）、超时（`internal/relay/metering_regression_test.go` 既有模式）。
- 浏览器旅程 main 侧：调用测试的「公共模型名」已是下拉，必须 `selectOption('model-'+width)`；旅程尾部有 `themeJourney(width)` 与登录页主题组断言，coverage 文案为 `eleven-pages + video … + playground multi-turn …`。合并冲突时以 main 侧为准并叠加本任务断言（见 §5）。

## 2. 改动点（候选实现已存在，研发核对而非重做）

### D1 筛选值 trim（补 G2，服务 AC-2）

- 服务端（行为保证，HTTP 可测）：`console_reports.go` 两个筛选循环（exact-match 循环、时间循环）取参后 `strings.TrimSpace`；trim 后为空按「未填写该筛选」处理（纯空白 request_id → 不过滤，返回全量）；带空白的有效 ID/时间 trim 后正常命中/解析。`strings` 已导入。usage 分析与导出共用此 `where`，口径自动一致。按 ID 详情的 URL 路径段不动（UI 传的是服务端返回的干净 ID）。
- 前端（状态卫生，组件可测）：`FilterForm`（`web/src/shared/ui.tsx:326`）onSubmit 对各字段 trim 后再 `setFilters`。空串照旧随 filters 传递（服务端忽略，现状行为不变）。程序化导航（如「查看同Request ID日志」）不走此提交点，不受影响。
- 非法时间筛选错误分支不变：trim 后仍非法 → 现有 400 `invalid_time_filter` + 既有中文映射。

### D2 空态语义（补 G3，服务 AC-2/AC-5）

- `DataTable`（`web/src/shared/ui.tsx`）空态行改为可选参数：`empty?: string`，缺省仍为「当前范围暂无数据」。所有现存调用方不传参数 → 行为零变化（usage、keys 等页不受影响）。表内客户端搜索无命中的空态维持缺省文案（相邻行为，不在 G3 范围）。
- `RecordsPage`（`web/src/features/records.tsx`）在 `report.total === 0` 时按激活筛选（trim 后非空字段）选择：
  - 仅 `request_id` 激活 → 「未找到该 Request ID 对应的请求，请确认 ID 完整无误」；
  - 其他/多筛选激活 → 「当前筛选条件下无匹配请求，请调整或清空筛选后重试」；
  - 无激活筛选 → 缺省文案（范围确实无数据）。
  文案落在现有中文文案体系，无新错误码。
- 判断以服务端 `report.total` 为准，不以当页 `items` 长度为准，避免分页尾页误报空态。

### D3 不改项（明确边界）

- 权限模型、`reportScope`、详情响应字段、错误码集合、导出格式、审计入口：不动。
- 「直达详情」不加新路径：筛选 → 行「详情 / 核对」→ 弹层，即 AC-1 的可达路径。
- 模糊/通配符搜索、新端点、新页面：非目标，不引入。

### D4 架构与共享组件影响

- 模块边界：改动全部落在既有 `relay`（console_reports.go）、`console-shared`（ui.tsx）、`console-features`（records.tsx）模块内，依赖方向不变（features→shared 既有许可）。`architecture.json` 不更新。
- 受影响共享组件：`FilterForm`（records + usage 两页共用，trim 对两页行为一致）、`DataTable`（全部列表页共用，新增可选参数向后兼容）。触发的测面见 §4。

## 3. 测试映射（AC → 补法 → 落点）

后端回归：`internal/relay/console_request_id_query_test.go`，提供 `actualHTTP` 双模式（真实 Go 服务 HTTP + in-process 各一轮），受控上游程序化编排失败/重试，自建隔离临时存储，不触用户上游：

| AC / 缺口 | 断言 |
| --- | --- |
| AC-1 + G1 | 完整 ID 列表 total=1 且为该请求；详情 200 且标题字段含该 ID；**部分前缀列表 total=0、前缀作详情路径 404、中间子串 total=0** |
| AC-4 + G5 | 成功/SSE/失败（上游持续拒绝→终态 `upstream_failed`+错误码）/多尝试（首上游临时失败→failover 成功，attempts=3）各按完整 ID 查询只返回自身；多尝试详情 attempts 序号连续且不混他请求；SSE `stream=true`；失败请求 state/error_code 如实 |
| AC-3 + G4 | 平台管理员以租户 A scope 查租户 B 请求 ID：列表 total=0、详情 404；租户管理员正例 200、邻租户 0/404；开发者有诊断分配正例 200、无分配列表 total=0 + 详情 404（成员用既有 fixture 助手创建，每人走自己的会话） |
| AC-5 + G6 | 受控时钟定请求时刻 T0：ID+窗外（from>T0）total=0，ID+窗内 total=1；ID×state/model 叠加不匹配 total=0（AND） |
| AC-2 + G2（服务端） | `request_id="完整ID带首尾空白"` total=1；纯空白 request_id = 未过滤全量；`from` 非法 400 `invalid_time_filter`；padded ID × 时间窗组合正常 |
| AC-6（服务端） | usage 分析按 ID 过滤口径不变；CSV 导出按 ID 1 行且含表头（含 padded ID） |

前端组件回归：`web/tests/records-request-id.test.tsx`（既有 vitest 组）：

| AC / 缺口 | 断言 |
| --- | --- |
| AC-2 + G2（前端） | 提交 `" abc "` → 请求参数 `request_id=abc`；纯空白 → 该字段按未填写（参数为空）；提交后输入框显示已应用值 |
| AC-2 + G3 | mock total=0 且仅 request_id 激活 → 显示 ID 专属空态，非「当前范围暂无数据」，且无旧行残留；多筛选激活 → 通用筛选空态；无筛选空范围 → 缺省文案 |
| AC-5（前端） | 第 2 页状态下提交筛选 → 后续请求 URL `page=1`，分页 total 如实 |
| AC-6（前端） | 导出请求继续携带当前筛选（含 request_id）；读取失败重试按钮行为不变 |

浏览器真实服务旅程：扩展 `tests/browser/console.mjs` 既有记录页段落——用旅程内受控生成的请求 ID：填完整 ID → 恰 1 行 → 打开「详情 / 核对」→ 弹层含该 ID；带首尾空格仍 1 行；填前缀 → 0 行且出现 ID 专属空态。旅程在 `browser-console-quick` 三视口与 `browser-console-one-width`（390px）各跑一轮，390px 约束由此覆盖，不加专项 CSS。

## 4. 验证与选测预期

按当前 `tests/change-rules.json` 从改动集推导（正式入口 `make verify-change`）：

| 触发规则 | 改动 | 选中组 |
| --- | --- | --- |
| relay-reports | `internal/relay/console_reports.go`、`internal/relay/console_request_id_query_test.go` | `go-relay-reports`（`make verify-relay-module MODULE=reports`）、`browser-console-quick` |
| react-shared | `web/src/shared/ui.tsx` | `node-react-components`、`browser-console-quick` |
| react-features | `web/src/features/records.tsx` | `node-react-components`、`browser-console-one-width` |
| react-tests | `web/tests/records-request-id.test.tsx` | `node-react-components` |
| browser-harness-mjs | `tests/browser/console.mjs` | `browser-console-quick`、`node-frontend` |
| 固定核心 | — | `core`（format-check / vet / build） |

合计：`core` + `go-relay-reports` + `node-react-components` + `browser-console-quick` + `browser-console-one-width` + `node-frontend`；无规则外改动，不落 `full-quick` fallback。`RELAY_TESTS_reports` 的 pattern 已包含 `^Test(Console(RequestIDQuery|…))`，新增用例使用 `TestConsoleRequestIDQuery*` 前缀可被 `MODULE=reports` 选中。该组合覆盖 AC-6 全部相邻面（导出、导航回跳、分析口径、分页/迟到隔离、390px）。

## 5. `tests/browser/console.mjs` 两处冲突的合并规则（研发执行）

**冲突 1（约 `:500`，sse/cancel 两行旅程 vs records 旅程块）**

- 保留 main 侧：调用测试「公共模型名」用 `selectOption('model-'+width)`（控件已是下拉，写回 `fill` 会失败），以及流式表单/输出处 main 的截图。
- 保留本任务侧：新增的 `records-request-id-${width}` 整块（完整 ID→1 行；带空格→仍 1 行；行内「详情 / 核对」→ `#detail-title` 含 ID；8 字符前缀→0 行 + ID 专属空态文案），块内自带的 `recordShot` 截图保留。
- 结果顺序：main 的 sse 行 → main 的 cancel 行 → 本任务 records 块 → 原有 rotate 段。

**冲突 2（约 `:963`，secret-free 收尾与 coverage 文案）**

- 保留 main 侧代码：登录页主题组断言、`await themeJourney(width)`、secret 清理断言。
- coverage 文案取 main 的 `eleven-pages + … + playground multi-turn …`，末尾追加 ` + records request-id exact query with empty state`；页数不退回 `ten-pages`。
- 不得整段取舍任一方：main 的主题旅程与本任务的 records 断言都必须存在。

合并后先做局部检查（语法/定向用例/一次 `go run ./tests/browser -quick`），再由研发节点执行完整 `make verify-change` 并留回执。

## 6. 失败处理与验证风险（设计引入，研发/QA 关注）

1. 服务端 trim 波及 usage/导出服务路径：仅 padded 输入行为变化（原为静默 0 行或时间 400），既有套件均用未 padded 值，回归应全绿；若不全绿即实现错误。
2. FilterForm trim 影响 usage 页筛选：行为一致性由 `node-react-components` + 三视口旅程覆盖；若 usage 页出现「提交后筛选框内容与 applied 不一致」类缺陷，trim 落点回退为仅服务端（前端不 trim），AC-2 服务端断言仍成立。
3. DataTable `empty` 参数为可选新增：任何调用方不传即零变化；组件回归覆盖缺省文案不变。
4. 空态判断以 `report.total` 为准（见 D2），避免分页尾页误报。
5. 浏览器冲突若误保留 #92 侧旧的 `fill('model-…')`，main 旅程会在下拉控件上失败——视为合并错误，不是产品缺陷。
6. 新测试使用独立受控上游与临时存储；失败/多尝试/流式记录全部来自明确标注的受控测试上游，不作为真实供应商证据。

## 7. 架构核对

- `architecture.json` 存在且与项目一致；本次改动文件分别归入 `relay`、`console-shared`、`console-features`，`console-features → console-shared` 为既有允许方向，未新增模块、未改 `allow` 列表，因此**不更新** `architecture.json`。
- 当前工作树（含本任务候选改动）用 `make architecture-check` 的同一步骤（`inspect_project.py`，本机 npm 缓存权限异常时换可写缓存安装依赖）实跑：`status: conformant`，snapshot `3f2d7ca492c454a3d8b88d274ac21a01bd2de55ccf5828e90aefa3b2f15ec4ba`。规则通过只说明边界未被破坏，不替代产品验收。
- 本节点未运行 `make verify-change`，未声明任何 AC 通过；实现、固定测试、真实服务旅程与独立 QA 证据由后续节点提供。

## 8. 交接给研发

1. 按 §5 合并 `tests/browser/console.mjs` 两处冲突（保留双方内容）。
2. 核对 D1～D3 候选实现与 §3 断言；缺口只补实际差异，不改 AC、不加端点/权限模型。
3. 局部验证：`node --check tests/browser/console.mjs`、`go test ./internal/relay -run 'TestConsoleRequestIDQuery' -count=1`、前端定向 vitest、一次 `go run ./tests/browser -quick`。
4. 执行 `make verify-change`（host-only）并记录真实回执；失败按 §6 定位，不以改测试或改数据绕过。
5. 真实供应商不在本任务范围；Issue/证据只留脱敏内容，不提交凭据、样音、用户数据或本机路径。
