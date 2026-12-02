# 【产品功能】在 Playground 安全选择已有网关 Key

此前在「调用测试」（Playground）试跑模型必须手工粘贴网关 Key 原文。现在可以直接从当前租户内自己有权使用的 Key 列表中选择一个，由服务端以该 Key 的身份发起调用：可调用模型、额度、限流、用量与日志归属全部服从这个 Key，原 Key 不回到浏览器；手工粘贴 Key 的路径、一次性展示与交接约定保持不变。

Closes #171

批次 #81 第 16 项，承接 #97，依赖第 04 项 [PR #152](https://github.com/big91987/model-relay/pull/152) 的多轮流式 Playground。基线 `main` `7c0e0b970f1860367d393465df2ce32c395446df`（第 15 项 PR #170 已合入）；本候选为产品代码 10 个文件（含新增 `internal/relay/console_playground.go`）、架构文档 1 个、测试 5 个文件（含新增 `internal/relay/console_playground_test.go`），无 schema、表、字段或 `architecture.json` 变更。

## 改了什么

**用户界面（`web/src/features/playground.tsx`）**

- 调用表单顶部新增「调用来源」单选：`手工输入 Key`（默认，与基线一致）与 `选择已有 Key`，并显示「本次调用来源」摘要，不会静默回退。
- 选择来源只读取当前租户的 `GET /admin/api/tenants/{tenant}/keys`：只列出服务端判定当前可用的 Key，展示名称、应用、安全标识（`hint`）与可用 chat 模型数量；无可用 chat 模型的 Key 明确标注「无可用 chat 模型」并不可发送。列表读取失败显示显式错误和「重新读取」按钮，不降级为手输；空列表不提供部分选择。
- 模型下拉严格取自所选 Key 的 `chat_models`，并在下方显示「该 Key 可用 chat 模型：…」；切换 Key 时无权模型被清空。平台管理员未选租户时提示「请先选择租户后再选择 Key」。
- 发送时选择路径只带控制台会话 Cookie、CSRF 与 `X-Console-Key-ID`（纯 Key ID，非秘密），**不带 `Authorization`**；手工路径仍带原 Key 直连 `/v1/chat/completions`。两个来源都经共享 `ApiClient.stream` 打开响应（页面不直接 `fetch`），流式中止随作用域切换生效。
- 失效提示区分来源：选择路径的 401 且带网关请求 ID 时显示「所选 Key 已失效，请重新选择」；无请求 ID 时提示管理会话失效。跨租户、无权模型、Key 限额等拒绝沿用既有中文原因与纠正方向。
- 来源与所选 Key 只存组件内存，不写 URL、`localStorage`、`sessionStorage` 或 Cookie；切租户、刷新、退出即清空，与基线刷新清空行为一致。

**服务端（Go）**

- 新增 `internal/relay/console_playground.go`：`POST /admin/api/workspace/playground/chat/completions?tenant=<id>` 是选择路径唯一入口。它不读取 `Authorization`，只用现有控制台会话、`Origin`、`X-CSRF-Token` 与 `X-Console-Key-ID` 解析身份，然后进入与公共网关完全相同的 `serveGeneration` 生命周期（记录、受理事务、模型/租户授权、Key/租户两级限额、幂等、SSE、取消、尝试与结算），上游仍只使用既有上游凭据，不转发 Cookie、CSRF 或 `X-Console-Key-ID`。
- `internal/relay/console_keys.go`：Key 列表/详情新增两个服务端派生字段——`usable`（取共享 `keyAccess.usable` 生命周期判定并叠加租户 active，与网关复核同一事实）与 `chat_models`（`models.enabled && kind='chat'` 且同时被租户与 Key 授权）。新增唯一授权谓词常量 `modelGrantJoin` 与 `developerAssigned`；`internal/relay/accounting.go` 的受理事务、`authorizeModel` 与列表投影共用同一谓词，浏览器不再重算生命周期或授权规则。
- `internal/relay/proxy.go`、`routing.go`、`identity.go`、`server.go`：入口 seam 把网关身份装入请求上下文，共享路由每次尝试前经 `refreshGatewayIdentity(request)` 复核，受理事务内 `Confirm` 再按 Key ID 复核租户归属、生命周期、角色与诊断指派；`roleFor` 让控制台与控制台网关入口共用同一角色规则；`admin()` 在控制台处理器之前分派该流式入口且不持有 `server.mu`。管理员会话不能扩大所选 Key 的模型、额度、限流或日志归属。
- 撤销、停用、过期、角色/诊断指派变更在下一次调用立即生效；轮换按既有规则保持同一 Key ID 可用，重新读取后 `hint` 更新；租户暂停沿用 `403 tenant_paused`；跨租户或不存在的 Key 统一 `401`，不写入该 Key 的 `key_id`，不泄露其名称/hint/id。
- 文档：`docs/engineering/console-architecture.md` 新增 §7.3，记录该入口的认证材料、前置失败语义、身份归属与复核、生命周期和「复用而非旁路」原则。

**保持不动**：`/v1/*` 契约、错误码词典、Key 创建/编辑/轮换/撤销、一次性展示与「显式用于调用测试」交接、Playground 多轮/停止/重发/清空/导出/刷新清空、目录 `kind` 过滤、390px 布局；无数据库迁移。

## 改动前后

统一条件：平台管理员；租户 `Team 390` / `Team 1280`；「跟随系统」主题且系统为浅色；视口 390×900 与 1280×900；真实 Go 服务 in-process 生产 handler，页脚运行版本 `console-controlled-verification · schema 7`；受控 loopback HTTP 上游（**不是真实供应商**，页脚如实标注「真实供应商 / 外部支付：未联调」）；固定用量输入 3 / 输出 4 / 共 7 tokens。候选场景数据：Key B（`Selected B 390` / `Selected B 1280`，应用 `Controlled browser`，hint `mr_fXTo…` / `mr_jOe_X3Hv…`），已授权模型 `model-390` 与 `model2-390`；消息 `controlled selected key stream`。改动前 = 基线 `main` `7c0e0b9`（隐藏本轮改动后重建），改动后 = 本候选；均为同一账户、租户与场景。

| 场景 | 改动前（基线 `7c0e0b9`） | 改动后（本候选） |
|---|---|---|
| 390×900 · Team 390：新增「调用来源」单选、已有 Key 下拉、按 Key 授权的模型下拉与来源说明；Key 输入框禁用且为空 | ![改动前·390](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/development/evidence/before-playground-select-key-390.png?raw=true) | ![改动后·390](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/development/evidence/after-playground-select-key-390.png?raw=true) |
| 1280×900 · Team 1280：同一场景，桌面侧栏展开；下拉显示「2 个可用 chat 模型」，模型为 `model2-1280` | ![改动前·1280](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/development/evidence/before-playground-select-key-1280.png?raw=true) | ![改动后·1280](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/development/evidence/after-playground-select-key-1280.png?raw=true) |

独立 QA 在同一候选、同一场景下另行复验 390 / 1280 / 1440 三视口，控件、文案与状态与上述研发截图一致，页面与存储均无原 Key：[390](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/qa/evidence/round2/qa-playground-select-key-390.png?raw=true) · [1280](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/qa/evidence/round2/qa-playground-select-key-1280.png?raw=true) · [1440](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/qa/evidence/round2/qa-playground-select-key-1440.png?raw=true)。

## 如何验证

**复现步骤（真实 Go 服务 + 浏览器）**

1. 检出本分支构建并启动真实 Go 服务（隔离数据目录、临时端口）；创建 Key A（仅授权 `model-390`）、Key B（授权 `model-390`、`model2-390`）和另一租户的 Key C。打开「调用测试」。
2. 选「选择已有 Key」并选 Key A：模型下拉只有 `model-390`，不出现 `model2-390`、embeddings 或停用模型；伪造 `X-Console-Key-ID: A` 直接请求 `model2-390` → `403 model_forbidden`，上游派发计数不变。
3. 改选 Key B 与 `model2-390`，开启 SSE 发送：流式渲染完成，显示 `X-Request-ID`、耗时与「输入 3 · 输出 4 · 共 7 tokens」；点「查看同Request ID日志」，`key_id` 为 Key B、Token 为 7。
4. 撤销 Key A 后再发送 → `401` 并提示「所选 Key 已失效，请重新选择」；点「重新读取 Key 与模型」→ A 从列表消失；改选 Key B 点「重发最后一轮」成功，已完成轮次与上下文保留。
5. 用 Key C（另一租户）请求 → `401`，响应不含其名称/hint/id；平台管理员不选租户时提示先选租户。
6. 切回「手工输入 Key」粘贴原 Key → 仍直连 `/v1/chat/completions` 成功；一次性展示与「显式用于调用测试」交接不变。
7. 运行项目固定入口 `make verify-change`。

**实际结果**

- 固定回归（tests 执行 16，命令版本 50，exit 0）：`make verify-change` 按增量选组实际执行 `full-quick`（format-check、go mod verify、vet、quick-go-test、build、frontend-test、browser-quick）与 `go-relay` 全量 race（`go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4`，包级 `ok` 508.4s），`GATE_END exit=0 failed_commands=0`、`source_unchanged=true`，日志未截断。关键用例：`TestPlaygroundSelectedKeyInProcess` PASS 12.83s、`TestPlaygroundSelectedKeyActualHTTP` PASS 13.80s（宿主真实监听）、`TestConsoleKeyCollectionContract` PASS 2.45s、`TestConsoleIdentityAndKeys` PASS 4.96s、`TestMeteringUndispatchedInProcess` PASS 2.67s。
- 前端：`tsc --noEmit` 与 103 个错误码覆盖通过；Vitest 22 个文件 134 项全通过（其中 `web/tests/playground.test.tsx` 31 项）；browser-quick 1280/1440/390 全部 passed。
- 选择路径浏览器旅程（`tests/browser/console.mjs` 新增 `console-playground-selected-key`，真实 Go 服务 + 受控 loopback 上游）三视口 390/1280/1440 全部 passed，记录：`forged_model_status=403`、`cross_tenant_status=401`、`revoked_status=401`、`recovered=true`、`no_secret_in_url_or_storage=true`、同请求日志 `key_id`=Key B、3/4/7 tokens，且无横向溢出；固定回归的 browser-quick 三视口同样通过。
- 架构审查（code_review 执行 17，命令版本 48，exit 0）：candidate `36dc3687…`、base `7c0e0b9…`，`architecture_model_status=no_findings`，模型评审 1/1 批次实际执行，`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、archcheck exit 0；架构快照 `d96eae3d…`。研发本地 `make architecture-check` 亦为 `conformant`（`development/evidence/architecture-check-report.{json,md}`）。
- 独立 QA（执行 18，结论 **验收通过**）：独立复跑 `vitest run web/tests/playground.test.tsx` 31/31、`tsc --noEmit` 通过、`go test -race -run TestPlaygroundSelectedKeyInProcess` PASS（12.22s）；独立三视口真实 Go 服务旅程全部 passed，覆盖伪造无权模型 403、跨租户 401、选中后撤销 401、重选恢复、日志归属同一 Key、URL/存储/页面无原 Key。首轮 QA 指出的 F1（React 空列表与列表读取失败/重试）与 F2（Go 断言读 Key 列表不产生 requests/admissions/charge/usage 行）已由执行 15 仅补测试关闭，产品代码未改，本轮 QA 复跑确认。
- 读列表只读：Go 场景断言读取 Key 列表前后 `requests`、`admissions`、`charge_entries`、`usage_reconciliations` 计数不变，列表是只读投影。

同版证据（仓库内）：[QA 第二轮验收报告](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/qa/acceptance-report-round2.md) · [回执核对摘要](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/qa/evidence/round2/qa-receipt-summary-round2.txt) · [固定回归状态副本](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/qa/evidence/round2/qa-fixed-regression-state-round2.json) · [代码/架构审查回执副本](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/qa/evidence/round2/qa-code-review-receipt-round2.json) · [三视口浏览器日志](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/qa/evidence/round2/qa-browser-runs-round2.txt) · [实现说明](https://github.com/big91987/model-relay/blob/workflow/32c3da0cad76b75e671219a8bf745162/docs/workflow/runs/32c3da0cad76b75e671219a8bf745162/development/implementation.md)。

## 说明与限制

- **真实供应商未验证**：未配置已授权的私有供应商引用，本项未执行真实供应商联调。三视口与 Go 场景使用明确标注的受控 loopback 上游（`provider=controlled_http_not_supplier`），只证明产品行为，不冒充真实供应商通过。如后续提供授权，只需替换测试夹具的上游凭据并按私有引用单独报告，不改产品代码。
- **监听型用例由宿主执行**：研发沙箱不允许本地端口绑定，`TestPlaygroundSelectedKeyActualHTTP` 未在研发本地运行，以上 13.80s PASS 来自宿主固定回归执行 16 的同版回执，不由研发自测冒充。
- **测试隔离**：验证进程使用隔离临时目录、临时端口与受控上游，未触碰用户配置、数据或真实上游；证据不含原 Key、摘要、凭据、完整对话或本机路径。
- **无 schema/契约变更**：未新增表、字段或错误码，`architecture.json` 未改；管理端 Key 契约只增加两个只读派生字段，现有消费者忽略。
- **待确认事项**：本 PR 由平台创建，尚未合并；任务配置为自动继续（approval 节点跳过），未产生人工批准记录，合并前请维护者按团队流程复核。真实供应商联调按上述口径保留为未验项。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
