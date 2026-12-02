# 实现说明：在 Playground 安全选择已有网关 Key（Issue #171）

- Run：`32c3da0cad76b75e671219a8bf745162`；节点 development；执行 11（架构返工）；日期 2026-12-03
- 基线：`main` `7c0e0b970f1860367d393465df2ce32c395446df`（与 prepare 回执一致）
- 设计：同目录 `design.md`；无 schema/表/字段/错误码变更，`architecture.json` 未改。

## 1. 改动

| 文件 | 改动 |
|---|---|
| `internal/relay/console_keys.go` | Key 列表/详情增加两个服务端派生字段：`usable`（`keyAccess.usable` + 租户 active，与网关复核同一判定）与 `chat_models`（`models.enabled && kind='chat'` 且同时被租户与 Key 授权）。新增 `fillKeyAvailability`/`callableChatModels` 与唯一授权谓词常量 `modelGrantJoin`；`authorizeModel` 与受理事务的授权检查共用该谓词。 |
| `internal/relay/accounting.go` | 受理事务的 Key∧租户模型授权检查改用 `modelGrantJoin`，不再内联第二份 join。 |
| `internal/relay/proxy.go` | 入口 seam 把 `gatewayIdentity` 装入请求上下文；新增 `refreshGatewayIdentity(request)`（形状同公共路由原有的 `appID(request)`）。Start 前 `Refresh` 与受理事务内 `Confirm` 仍在 seam 内接线。 |
| `internal/relay/routing.go` / `routed_proxy.go` | `routedGenerate`/`beginAttempt` 恢复 `main` 的请求参数签名；每次尝试前的身份复核经 `refreshGatewayIdentity(request)`，路由循环不再接收注入的鉴权回调。 |
| `internal/relay/console_playground.go` | 入口适配与 `playgroundIdentity` 解析器不变；身份组装与两次复核继续由 `gatewayIdentityFor` 唯一负责。 |
| `web/src/features/playground.tsx` | 删除本地 `keyUsable` 生命周期判定与租户目录交集；Key 选项按 `usable`、模型下拉按 `chat_models` 渲染，选择来源只读取 Key 列表，不再请求租户目录。发送、错误文案、恢复与手工路径不变。 |
| `web/tests/playground.test.tsx` | 选择来源用例改用服务端派生字段；新增「可用性/可调用模型只取服务端字段」回归（生命周期字段与服务端结论相反时以服务端为准）。 |
| `internal/relay/console_playground_test.go` | 完整场景新增 Key 列表投影断言：可用性/模型交集、租户授权移除收窄、停用模型与 embeddings 排除、租户暂停全部不可用、撤销与过期不可用。 |
| `internal/relay/metering_regression_test.go` | 直接调用 `routedGenerate` 的计量用例改为在请求上下文安装身份，匹配恢复后的生命周期签名。 |
| `docs/engineering/console-architecture.md` | §7.3 记录 `usable`/`chat_models` 的服务端派生与单一规则归属，以及每次尝试前复核由身份 seam 持有。 |
| `design.md`（本次运行） | 同步 §5.2 为服务端派生字段；记录执行 8/11 架构返工，产品行为与验收不变。 |

不改：`/v1/*` 契约、`protocol.go`、限额/结算/账单算法、Key 创建/编辑/轮换/撤销、一次性展示、`error-codes.ts`、`architecture.json`。

## 2. 架构返工（执行 11，回应 code_review 三项 findings）

当次失败回执：`harness-output/review.json`（候选 `f3bd1443d7ea05752e27ac0e965975508630449c`，`regressions=3`，`exit_code=10`）；两份报告 `harness-output/architecture/latest-report.json` 与 `harness-output/architecture-disposition.json` 内容一致，均为 3 项 `new_or_extended`：

1. **business_rule_ownership（C366）**：前端 `keyUsable` 用 `enabled/revoked/expires_at` 重新实现生命周期规则，与后端 `keyAccess.usable` 平行。
   - 修复：删除前端判定；Key 列表/详情由服务端返回 `usable`，计算只调用 `keyAccess.usable` 并叠加租户 active（网关 `tenant_paused` 的同一事实）。页面 `filter(key => key.usable === true)`。
   - 回归：React「可用性与可调用模型只取服务端派生字段」用相反的生命周期字段证明以服务端字段为准；Go 场景断言撤销/过期/租户暂停后 `usable=false`。
2. **business_rule_ownership（C436/C414）**：前端在 feature 组件内取租户目录并与 `key.models` 求交，复制网关的 `authorizeModel`/授权规则。
   - 修复：删除租户目录读取与交集；Key 列表返回 `chat_models`，其 SQL 使用唯一授权谓词常量 `modelGrantJoin`（`key_model_grants` ∧ 同名 `tenant_model_grants`），并加 `models.enabled=1 AND kind='chat'`。`authorizeModel` 与 `admitWith` 的授权检查也读同一常量。
   - 回归：Go 场景断言 Key A/B 的 `chat_models`、租户授权移除后 Key B 收窄、停用模型与 embeddings 不出现；React 用例断言 `chat_models` 覆盖本地 `models`。
3. **module_responsibilities（C322/C323/C325/C331/C335/C329）**：候选把 `refresh func() (string, bool)` 注入 `routedGenerate`/`beginAttempt`，让请求生命周期依赖外部鉴权接线。
   - 修复：恢复 `routedGenerate`/`beginAttempt` 的 `request` 参数（与 `main` 一致）；入口 seam 在 `serveGeneration` 把 `gatewayIdentity` 装入请求上下文，生命周期每次尝试前调用 seam 的 `refreshGatewayIdentity(request)`，不再接收回调参数。Start 前 `Refresh` 与事务内 `Confirm` 不变。
   - 回归：`TestMeteringUndispatchedInProcess` 与完整的 `TestPlaygroundSelectedKeyInProcess`（含流式、撤销后下一次 401、轮换保持、跨租户 401）继续通过；手工 Bearer 路径回归通过。

## 3. 验收条件 → 用例/旅程 → 结果

| AC | 用例/旅程 | 结果 |
|---|---|---|
| AC-1 安全列表与作用域 | Go：`consoleKeyAccess` 角色矩阵（平台管理员、租户管理员、被指派/未指派开发者、财务观察者、跨租户用户、未知 Key、平台无租户 400）；Key 列表只含安全字段与派生 `usable`/`chat_models`，不含 `digest`/原 Key。React：来源默认值、按 `usable` 过滤、无模型 Key 禁用、财务角色只留手工、平台未选租户提示且不读取 Key。浏览器：列表只含当前租户 Key、不含 Key C、URL/存储/Cookie 不含原 Key。 | Go PASS；React PASS；浏览器 390/1280/1440 PASS |
| AC-2 原 Key 不出浏览器 | Go：选择路径不读 `Authorization`，服务端不恢复/缓存原 Key；上游只收到自身凭据且无 `X-Console-Key-ID`。React：请求 URL/头/体无原 Key、有 Key ID/CSRF、`credentials=same-origin`、不写存储。浏览器：抓取请求头/体、页面、URL、localStorage/sessionStorage/Cookie 均无原 Key。手工路径回归：Bearer 直连仍 200，且公共 `/v1` 忽略 `X-Console-Key-ID`。 | Go PASS；React PASS；浏览器 PASS |
| AC-3 模型严格服从 Key | Go：Key A + m2 → 403 `model_forbidden` 且零上游派发；移除租户授权后同 Key 仍 403 且 `chat_models` 同步收窄；停用模型 → 404 `model_unavailable`；embeddings 走 chat 入口 → 400 `model_not_chat`；Key B + m2 成功。React：模型下拉只含 `chat_models`，切换 Key 清空无权模型。浏览器：Key A 不提供 m2，伪造 m2 → 403 且上游派发不变。 | Go PASS；React PASS；浏览器 PASS |
| AC-4 额度/限流/计量/归属 | Go：记录、`admissions`、`charge_entries` 的 `key_id` 均为所选 Key；Key 级 `calls=1` 第一次 200、第二次 429；同 `Idempotency-Key` 重放 409 + 原请求 ID 且不二次派发；不同体复用操作标识 → `idempotency_conflict`。浏览器：流式 3/4/7 tokens、同请求日志 `key_id`=Key B、Token=7。 | Go PASS；React PASS；浏览器 PASS |
| AC-5 生命周期、跨租户、恢复 | Go：撤销后下一次 401 且记录归属该 Key；过期后 401；轮换后同一 Key ID 仍 200 且列表 `hint` 更新；跨租户 Key/未知 Key 401 且 `key_id` 留空；角色/诊断指派撤销后下一次 401；租户暂停 403 `tenant_paused`。React：401 有请求 ID 显示「所选 Key 已失效」、无请求 ID 显示管理会话失效；重新读取后失效 Key 消失、换 Key 重发成功且保留已完成轮。浏览器：撤销后 401、重读后 A 消失、选 B 重发成功、上下文保留；Key C 跨租户 401 且不泄露。 | Go PASS；React PASS；浏览器 PASS |
| AC-6 真实 Go 服务浏览器旅程 | `tests/browser/console.mjs` 在真实 Go 服务 + 受控 loopback 上游执行选择 → 授权模型 → 两轮流式 → 用量/请求 ID → 同请求日志 → 无权模型 → 撤销 → 重选恢复 → 跨租户 → 全部租户提示，390/1280/1440 通过并断言无横向溢出。 | 三视口 PASS；证据见 §5 |
| AC-7 手工路径与一次性展示 | 既有 React 手工路径用例、既有浏览器手工/SSE/停止/无效 Key/中断/刷新/导出阶段全部保留并通过；Go 手工 Bearer 回归通过；一次性展示与交接代码未改。 | PASS |
| AC-8 固定回归/架构/QA | `make architecture-check`：`conformant`（报告见 §5）；`make verify-change` 由自动化回归节点在宿主执行。执行 15 按 QA F1/F2 补齐：React 覆盖「无可用 Key（空列表）」与「列表读取失败→显式错误→重试恢复、不降级手工」；Go 断言读取 Key 列表不产生 requests/admissions/charge/usage 行。 | React 2 项新增 PASS（31/31）；Go `TestPlaygroundSelectedKeyInProcess` PASS；固定回归待宿主 |

必须保留的邻近行为：手工 Key 直连与错误文案、一次性展示/交接、目录 kind 过滤、多轮/停止/重发/清空/导出、刷新清空、Key 列表字段与角色可见性、`/v1` 契约与幂等语义。上述均有既有或新增断言覆盖。

## 4. 实际执行的验证（本沙箱）

- `gofmt -l cmd internal tests`：无输出。
- `go build ./...`：通过。
- `go vet ./internal/relay ./cmd/model-relay`：通过。
- Go 定向：`TestPlaygroundSelectedKeyInProcess`、`TestConsoleKeyCollectionContract`、`TestConsoleIdentityAndKeys`、`TestMeteringUndispatchedInProcess` PASS。
- Go 邻接 in-process：`go test -run 'InProcess|Contract|Assets|Identity|Migration|Upgrade|Schema' -skip 'ActualHTTP|RealHTTP' ./internal/relay` PASS。
- 定向 `-race`：`TestPlaygroundSelectedKeyInProcess|TestConsoleKeyCollectionContract|TestMeteringUndispatchedInProcess|TestConsoleIdentityAndKeys` PASS。
- 前端：`make console-test` 通过——`tsc --noEmit`、错误码覆盖（103 codes）、Vitest 22 个文件 134 项全部通过（含执行 15 新增的空列表与读取失败/重试 2 项）。
- 浏览器工具（真实 Go 服务、隔离 SQLite、受控上游）：`390`、`1280`、`1440` 全部 `passed`；`test-results/playground-select-key-{390,1280,1440}.json` 记录 `forged_model_status=403`、`cross_tenant_status=401`、`revoked_status=401`、`recovered=true`、`no_secret_in_url_or_storage=true`。
- 架构：`make architecture-check` → `{"status":"conformant","snapshot":"d96eae3d713b3a26db54a853391a368846a7c338c2f1850d79ca1c43a1b1981b"}`；报告复制到 `development/evidence/architecture-check-report.{json,md}`（本地静态检查，模型评审由流水线 code_review 节点执行）。

沙箱不允许本地端口绑定，因此 Go `*ActualHTTP` 用例未在本地执行；新增的 `TestPlaygroundSelectedKeyActualHTTP` 与全部监听型用例由自动化回归节点在宿主运行。

## 5. 视觉证据

- 场景：平台管理员、租户 `Team 390`/`Team 1280`，跟随系统浅色主题，视口 390×900 与 1280×900；同一账户与租户。
- 基线（`main` `7c0e0b9`，隐藏本轮改动后重建）：`before-playground-select-key-390.png`、`before-playground-select-key-1280.png` —— Playground 只有手工 Key 表单。
- 候选（本次执行 11 重新取图）：`after-playground-select-key-390.png`、`after-playground-select-key-1280.png` —— 新增「调用来源」单选、已有 Key 下拉（名称/应用/hint/可用 chat 模型数）、按 Key 授权的模型下拉与当前来源说明。
- 复现：候选运行项目浏览器工具，`console.mjs` 在 `playground-select-key-stream` 阶段写 `test-results/playground-select-key-<width>.png`；基线用 `git stash push -u` 回到 `7c0e0b9`、`make console-build && make build` 后运行同一工具，取既有 `playground-form-<width>.png`。截图不含原 Key、凭据、完整提示词/SQLite 或本机路径。
- 本轮为数据来源重构，界面文案、控件与布局无可见变化；候选截图与执行 8 同场景一致。

## 6. 待宿主验证 / 未决

- 运行 `make verify-change`，以回执为准覆盖 `core`、`go-relay`（含 `*ActualHTTP` 监听用例）、`browser-console-quick`、`node-react-components`、`node-frontend`。
- 流水线 code_review 重新做模型架构评审，确认三项 findings 收敛。
- 独立 QA 复核权限负例、撤销/重选恢复、跨租户与三视口实际旅程、同候选证据。
- 真实供应商未配置私有授权，本项**未执行真实供应商验证**，受控上游只证明产品行为；如后续提供授权，只需在浏览器/Go 夹具中把受控上游替换为真实供应商凭据并按私有引用报告，不改产品代码。
- 无设计阻塞项。

## 7. 执行 15 返工（QA F1/F2）

产品代码与接口未改，仅补齐 QA 指出的回归覆盖；同一候选的界面/交互与执行 11 截图一致，无新的视觉变化。

### 7.1 F1（AC-8）：React 选择来源的空列表与读取失败恢复

- `web/tests/playground.test.tsx` 新增 2 项：
  - 「读取 Key 列表失败时显式报错并保持在选择来源，重新读取后恢复」：令 `tenants/tenant-1/keys` 首次 reject → 断言「读取 Key 与模型失败」、占位「读取失败，请重试」；来源仍为「选择已有 Key」，手输框保持禁用，无部分列表；点击「重新读取 Key 与模型」后第二次读取成功、列表恢复。
  - 「没有可用 Key 时不提供部分选择，发送给出提示且不发起网关请求」：`keys=[]` → 仅有占位选项；提交后显示「请先选择可用的 Key」，fetch 零调用、零调用轮。
- 设计 §6.13/§8.2 的「显式错误 + 重试，不降级」与「空列表」由此进入既有 Vitest 自动发现（`make console-test`）。

### 7.2 F2（AC-1）：Go 断言 Key 列表只读

- `internal/relay/console_playground_test.go` 新增 `playgroundAccountingRows`，在 `TestPlaygroundSelectedKey(InProcess|ActualHTTP)` 场景中：
  - 首次读取列表前计数 `requests/admissions/charge_entries/usage_reconciliations` 必须为 0，读取后不变；
  - 已有调用记录后再次读取列表，四表计数不变。
- 证明 Playground 每次进入选择来源都会读取的列表是只读投影，不产生调用记录或用量。

### 7.3 本次实际执行

- `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/playground.test.tsx`：31/31 PASS（新增 2 项）。
- `make console-test`：`tsc --noEmit`、103 codes、Vitest 22 文件 134 项 PASS。
- `GOCACHE=$TMPDIR/gocache-relay go test -race -count=1 -run 'TestPlaygroundSelectedKeyInProcess' -v ./internal/relay`：PASS（12.15s）。
- `make format-check vet build`：PASS。
- 沙箱不允许本地监听，`TestPlaygroundSelectedKeyActualHTTP` 仍由自动化回归节点在宿主执行。
