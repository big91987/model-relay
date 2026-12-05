# 实现记录：隔离同租户不同 Key 的待核实费用与硬预算（Issue #186）

- Run：`0ee37e3ab60924a4d3bcaf35260bfa7f`；节点 development；执行 5、7（执行 7 为回归返工，见 §8）；日期 2026-12-05
- 基线：main `0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853`（prepare 回执 head）
- 设计：`docs/workflow/runs/0ee37e3ab60924a4d3bcaf35260bfa7f/design.md`（执行 4）
- 结论：按冻结设计实现准入范围化。无 schema、接口、页面或包边界变化；`architecture.json` 未改。
- 真实供应商：**Not Run / 不适用**。以下受控上游结果只证明产品行为，不是供应商联调证据。

## 1. 改动

| 文件 | 改动 |
|---|---|
| `internal/relay/accounting.go:126` | 新增 `feeBudgetScope`：租户 `Hard && Budget != nil` 优先，否则 Key `Hard && Budget != nil`，否则空。纯函数，无 I/O。 |
| `internal/relay/accounting.go:143` | 新增 `pendingFeeBlock`：按 scope 选列（tenant 用 `a.tenant_id`/`c.tenant_id`，key 用 `a.key_id`/`c.key_id`），先查未解决 `legacy_pending`（JOIN `requests`/`key_controls` 当前归属），再查 `admissions.pending>0` 且价格快照 `max_input=0 OR max_output=0`。列名只来自代码内常量。 |
| `internal/relay/accounting.go:392` | `admitWith` 中把原 `if bounded` 待确认块替换为 `feeBudgetScope` + `pendingFeeBlock`。`bounded` 定义及其余全部用途（可信上界、`boundedPayload`、embeddings 白名单、`legacy && !bounded` 兼容）逐字保留。 |
| `web/src/shared/error-codes.ts:88-91` | 新增四个范围化中文码；旧 `historical_usage_pending`/`unbounded_usage_pending` 保留。 |
| `web/tests/errors.test.ts` | 覆盖四个新码的“租户共享/当前 Key”“核对”关键词，并保留旧码断言。 |
| `internal/relay/metering_regression_test.go` | 新增 `TestPendingBudgetScope`、`TestMeteringPendingScopeInProcess/ActualHTTP`、`TestMeteringHistoricalPendingScopeInProcess/ActualHTTP` 及辅助夹具。 |
| `internal/relay/embeddings_test.go` | 新增 `TestEmbeddingsPendingScopeInProcess/ActualHTTP`。 |

行为要点：

- 租户硬费用预算存在时仍整租户阻断；租户无硬费用预算、Key 有硬费用预算时只阻断该 Key；两者都无硬费用预算时不因待确认未知费用阻断（软预算仍只告警）。
- TPM-only 不再把待确认未知费用升级为 503（REC-1）；有限 TPM/硬预算下的可信上界与价格前置不变。
- 历史待确认改按请求 Key 的当前 `key_controls` 归属，与 `usageFor` 展示口径一致；迁移占位 `legacy_pending.tenant_id='legacy'` 不再决定归属。
- 待确认费用保持 `pending>0`、费用不写零、记录/预留/受理不删除；只有正式核对改变账务。
- 拒绝记录保留实际 `key_id`，四个错误码均为 503。

## 2. AC → 持久用例 → 运行证据

| AC | 持久用例（`internal/relay`） | 关键断言 | 本次运行证据 |
|---|---|---|---|
| AC-1.1 | `TestMeteringPendingScope*/key_isolation` | 租户无硬预算；B（独立硬预算）200、上游派发 +1、B 按已知用量结算 `{Calls:1,RPM:1,TPM:7,Fee:7}`；A 的 `{Calls:1,RPM:1,Pending:1}` 不变 | 修复后 InProcess PASS；基线同用例 B 503 `unbounded_usage_pending`、派发 0（见 §3） |
| AC-1.2 | `TestMeteringPendingScope*/key_self_block` | A 配硬预算后 A 503 `key_unbounded_usage_pending`、派发 +0、拒绝记录 `key_id=A`、attempts 0；B 同时 200 | 修复后 PASS；基线返回旧码 `unbounded_usage_pending` |
| AC-1.3 | 以上两子用例的 `workspace/requests/{id}` 与 Key/租户 `limits` 读数 | A 请求 `pending=1`、`fee_reserved=0`、价格快照 `max_input=max_output=0`、charge entry `fee=0`；B 成功后 A 逐字段不变 | 修复后 PASS |
| AC-1.4 | `TestEmbeddingsPendingScope*`；`TestMeteringHistoricalPendingScope*` | embeddings 无上界 pending 不阻断 B（200、派发 +1）；历史 pending 仅 Key 硬预算时不阻断 B，租户硬预算时整租户阻断 | 修复后 InProcess PASS；基线 embeddings B 503 `unbounded_usage_pending`、历史 B 503 `historical_usage_pending` |
| AC-2.1 | `TestMeteringPendingScope*/tenant_shared_and_reconcile`；`TestEmbeddingsPendingScope*`；`TestMeteringHistoricalPendingScope*` | 租户硬预算下 B 503 `tenant_unbounded_usage_pending` / `tenant_historical_usage_pending`、派发 +0；拒绝记录 `key_id=B`；同租户阻断不外溢：独立租户硬预算 Key 200、派发 +1 | 修复后 PASS；基线为旧码，无法区分责任层 |
| AC-2.2 | 既有 `TestMeteringBudgetInFlight*/tenant_scope`（未改断言） | 已结算 + 在途预留 + 本次预留超预算 → `tenant_budget_exceeded`；结算后释放并恢复 | 既有用例保留，本次相邻回归 InProcess PASS |
| AC-2.3 | 既有 `TestMeteringBudgetTerminal*`（未改断言） | 取消释放并发名额、不重复派发、未知费用保持 pending；核对后只确认一次 | 既有用例保留，本次相邻回归 InProcess PASS |
| AC-2.4 | `TestMeteringPendingScope*/tenant_shared_and_reconcile` + 既有核对用例 | 核对后 `pending=0`、`fee_reserved=0`、fee=7；同幂等键重放 200 且账本不翻倍；过期 revision 409；随后 B 200 | 修复后 PASS |
| AC-2.5 | `TestMeteringPendingScope*/soft_budget_no_block` | 租户 `hard=false` + budget，A/B 均 200；`limits.hard=false`；A pending 仍为 1 | 修复后 PASS（基线同样不阻断，属保留语义） |
| AC-3.1 | `web/tests/errors.test.ts`；各拒绝子用例 | 四码映射中文且含责任层与“核对”关键词；旧两码保留 | `make console-test`：28 文件 / 194 用例全过 |
| AC-3.2 | 各拒绝子用例的详情与 `limits` 读数 | 拒绝记录 `key_id` 为实际 Key；Key 视图显示各自 pending/reserved；租户视图汇总 | 修复后 PASS |
| AC-3.3 | 既有 `console-real-go-ui` / React 套件；本项无布局变化 | 既有旅程与组件断言不删不弱化 | `make console-test` 全过；实际视觉零变化，见 §6 |
| AC-4.1 | `TestMeteringPendingScopeActualHTTP` 等成对用例 | 真实 listener、隔离目录/端口/SQLite、显式受控上游；基线复现与修复后对照 | 本沙箱禁止监听：三个 ActualHTTP 用例本地 `SKIP`（`bind: operation not permitted`）；须由固定 Connector 在宿主执行，见 §4 |
| AC-4.2 | `make verify-change` 选组 | `go-relay`、`node-react-components`、`browser-console-quick` 退出 0 | 本地定向检查通过；固定入口按流程在自动化回归节点执行 |
| AC-4.3 | 独立 QA | 版本/分支、实际选组、拒绝码/派发/账本/额度/账单；真实供应商 Not Run | 交给回归与 QA |
| AC-5.1 | `TestMeteringPendingScope*/tpm_only_no_pending_block`；既有 `TestMeteringSafety`、`TestMeteringBoundViolation` | TPM-only 不再阻断待确认；B 调无上界别名仍 503 `trusted_bound_required`、派发 0；封顶注入不变 | 修复后 PASS；基线 B 503 `unbounded_usage_pending` |
| AC-5.2 | 既有 `go-relay` 全包 | calls/RPM/TPM/并发、停用/轮换/暂停/授权/幂等、账单、历史核对、语音、视频不回归 | 本次 `TestMetering*|TestEmbeddings*|TestConsoleMigrationConservation` InProcess 全部通过；全包由固定回归执行 |
| AC-5.3 | 既有 React/浏览器组 | 既有断言不弱化 | `make console-test` 全过 |

## 3. 修复前基线复现（本地受控）

由于本沙箱禁止绑定本地端口，基线复现使用 `InProcess` 成对用例：真实 `Server.ServeHTTP` 请求入口、隔离临时目录/SQLite、受控上游；未使用真实 socket。做法是**只用 HEAD 的 `admitWith` 待确认块替换当前块**（新函数保留以保持编译），运行新用例后恢复修复版本：

```
go test ./internal/relay -run 'TestMeteringPendingScopeInProcess|TestEmbeddingsPendingScopeInProcess|TestMeteringHistoricalPendingScopeInProcess' -count=1 -v
```

脱敏摘要（完整日志在忽略目录 `test-results/development/baseline-pending-scope.log`）：

- `key_isolation`：`key B admission status=503 ... code="unbounded_usage_pending"`，上游 `dispatch_delta=0`；期望 200。
- `key_self_block`：拒绝码为旧码 `unbounded_usage_pending`，非 `key_unbounded_usage_pending`。
- `tenant_shared_and_reconcile`：拒绝码为旧码 `unbounded_usage_pending`，非 `tenant_unbounded_usage_pending`。
- `soft_budget_no_block`：基线同样 200（保留语义，无需修复即通过）。
- `tpm_only_no_pending_block`：B `status=503 code="unbounded_usage_pending"`，证明 REC-1 收窄点。
- `TestEmbeddingsPendingScopeInProcess`：B `status=503 code="unbounded_usage_pending"`、派发 0。
- `TestMeteringHistoricalPendingScopeInProcess`：B `status=503 code="historical_usage_pending"`、派发 0。
- 基线运行中所有 pending 记录均保持 `pending=1`、`max_input=max_output=0`，未改库、未删记录。

## 4. 修复后复验

- 同一组用例（InProcess）：全部 PASS（`test-results/development/fixed-pending-scope.log`），含 7 个 `TestPendingBudgetScope` 子用例、5 个 chat 子用例、1 个 embeddings、1 个历史迁移夹具。
- `-race` 复跑上述 InProcess 用例：`ok model-relay/internal/relay`。
- 相邻回归 `TestMetering*|TestEmbeddings*|TestPendingBudgetScope|TestConsoleMigrationConservation`：所有 InProcess 通过；仅既有 `*ActualHTTP` 因沙箱 `listen tcp 127.0.0.1:0: bind: operation not permitted` 失败（37 处均为监听限制，非断言失败）。
- 整包 `go test ./internal/relay -count=1`（未加 `-race`）本地复跑：65 个失败全部为真实 listener 不可用（`bind: operation not permitted`）；逐行核对无任何非监听类断言失败，所有 InProcess/迁移/账务用例通过（日志 `test-results/development/full-package.log`）。
- `make format-check`、`make vet`、`make build`：通过。
- `make architecture-check`：`{"status": "conformant"}`。
- `make console-test`：`tsc --noEmit` 通过；`vitest` 28 文件 / 194 用例全过；`go run ./tests/errorcodes` 将四个新码识别为动态/历史词典项，覆盖 133 码。

### 待宿主执行（固定 Connector）

- `TestMeteringPendingScopeActualHTTP`、`TestEmbeddingsPendingScopeActualHTTP`、`TestMeteringHistoricalPendingScopeActualHTTP`：真实 listener + 真实 HTTP 入口；本地仅因沙箱禁止监听而 `SKIP`，不是被删除或静默跳过。
- `make verify-change`：按选测规则预期 `go-relay`、`node-react-components`、`browser-console-quick`；由自动化回归节点在宿主执行并留完整回执。
- 既有三视口控制台旅程：本项无页面结构变化，预期零变化。

## 5. 保留行为与未改项

- `bounded` 的可信上界/价格前置、`boundedPayload` 输出封顶、embeddings 字段白名单、`legacy && !bounded` 兼容未改。
- `admitReservation`、`settleAdmission`、`reservationFee`、取消释放、核对 revision/幂等、账单关闭与更正未改。
- 未新增/修改 schema、迁移、接口、页面、配置或包边界；`architecture.json` 不变。
- 语音字符受理不新增阻断；其待确认行仅作为按责任 Key/租户归属的未知费用参与 token 网关准入。
- 未修改数据库记录、未删除待确认记录、未弱化既有断言。

## 6. 视觉证据

`visual_evidence=not_applicable`。本项只改网关准入范围、错误码契约与中文词典；无布局、交互、主题或视口变化。既有 React/浏览器旅程在 `make console-test` 中保持通过，前端构建产物重新生成且未改视图。

## 7. 证据边界

- 受控上游是显式测试上游，不是默认产品上游，也不是真实供应商证据；本项真实供应商 Not Run / 不适用。
- 本地基线复现与修复后复验为 InProcess 真实 HTTP handler 路径；ActualHTTP 同族用例待宿主固定回归补足真实 socket 证据。
- 本记录不包含凭据、密钥、本机绝对路径或数据库文件。

## 8. 执行 7：自动化回归失败返工

### 8.1 回执事实

自动化回归执行 6（命令修订 54，`test_scope=incremental`，基线 `0b1e8109`）在 `node-react-components: make console-test` 退出 2，门禁随后跳过 `go-relay`：

```
FAIL tests/model-import.test.tsx > model import panel > reads the service listing, selects models and submits the chosen kind
TestingLibraryElementError: Unable to find a label with the text of: 选择 alpha
Test Files 1 failed | 27 passed (28)
Tests 1 failed | 193 passed (194)
```

失败点为既有用例 `web/tests/model-import.test.tsx:108`，等待默认 1000 ms 的 `findByLabelText` 超时；该用例在宿主耗时 1177 ms 后失败。失败用例与本次准入/错误码改动无逻辑关联（未引用新增错误码，未改该文件）；同批 `browser-console-quick` 三视口全部通过，源码在工作树内未变（回执 `source_unchanged=true`）。

### 8.2 根因与改动

- 根因：面板的服务列表由异步 `c.collection('upstreams')` 载入；在 `service` 就绪前，“读取模型列表”按钮是 `disabled`，`readModels` 也会在 `!service` 时直接返回。用例在 `findByRole('radio')` 一返回就点击按钮，未等服务列表就绪；宿主上 effect 的 Promise 续体晚于点击执行，点击落在禁用按钮上成为空操作，模型列表永远不会出现。宿主耗时 1177 ms ≈ 默认 1000 ms 查找超时，与“列表始终未加载”一致，而非单纯渲染慢。
- 复现：在 `makeContext` 的 `collection('upstreams')` 注入 100/150/200/300 ms 延迟并把读取点击还原为旧写法后，本文件 5 个读取用例全部失败（`Unable to find a label ... 选择 alpha`）；即使把异步查找超时放宽到 5 s 仍失败，证明增加超时不能修复，问题在就绪顺序。
- 改动：`web/tests/model-import.test.tsx` 新增 `clickReadModels()`：先 `findByRole` 找到按钮，再 `waitFor(() => expect(button).toBeEnabled())`，然后点击；5 个读取模型列表的用例统一走该入口。`makeContext` 的 `upstreams` 读取保留 100 ms 宏任务，使加载窗口成为每次运行的常态，旧写法可稳定复现失败。断言、选择器、用例数量、产品代码均未改；未隐藏、跳过或删除用例。产品侧的禁用态与 `!service` 守卫是正确的加载态行为，无需改动。
- 误判纠正：曾尝试在 `web/tests/setup.ts` 全局放宽 `asyncUtilTimeout`，经上述复现确认无效，已还原，未留在改动中。

### 8.3 本地复验（执行 7）

- 预检：用临时同内容副本把 5 处 `clickReadModels()` 还原为旧点击，在 100/150/200/300 ms 发现延迟下 5/5 失败，错误与宿主回执一致；临时副本已删除，未进入工作树。
- 正式用例：`vitest run --config web/vite.config.ts web/tests/model-import.test.tsx` → 6/6 通过。
- 全量 `make console-test`（console-build + errorcodes + tsc + vitest）：最终版本（100 ms 发现延迟）连跑 3 次，每次 28 文件 / 194 用例全过；含更早 300 ms 变体的全量复跑累计 9 次通过、1 次偶发失败。
- 一次全量复跑中既有 `speech-async.test.tsx > background speech mode > submits the boundary once...` 曾瞬时失败一次；该文件单独运行 8/8 通过、随后全量连跑 9 次均通过，未捕获到断言详情，未改动该用例，记录为环境瞬时抖动；宿主回执中该用例为通过。
- 待确认范围 Go 定向：`TestPendingBudgetScope`（7 子例）、`TestMeteringPendingScopeInProcess`（5 子例）、`TestEmbeddingsPendingScopeInProcess`、`TestMeteringHistoricalPendingScopeInProcess`、既有 `TestMeteringBudgetInFlightInProcess`、`TestMeteringBudgetTerminalInProcess` 全部 PASS；三个新增 `*ActualHTTP` 因沙箱 `bind: operation not permitted` SKIP（`skipWithoutListener` 在宿主可监听时会实际执行）；既有 `TestMeteringBudgetInFlightActualHTTP`/`TestMeteringBudgetTerminalActualHTTP` 同因监听限制失败，属沙箱限制。
- `make format-check`、`make vet`、`make build`、`make architecture-check`（`conformant`）通过。
- `make verify-change` 未在本地执行，仍须由固定 Connector 在宿主跑；重点仍是补足三个 `*ActualHTTP` 的真实 listener/HTTP 证据与拒绝码、派发计数、A pending 可见性、租户预算边界和核对账本。
- 真实供应商：Not Run / 不适用；受控上游不冒充供应商联调。
