# 实现说明：/v1/embeddings 与用量追踪（Run `15455cba439f46c63c8806c22164a21a`，节点 development，2026-12-01）

- 基线：main `917bf6b`；设计：同目录 `design.md`（方案与 §9 验证计划照执行）；验收输入：`requirements.md`。
- 结论：D1–D7 全部闭合，embeddings 复用聊天入口完整生命周期（识别→校验→授权→快照→记录→admit→路由→上游→响应校验→结算），差异只在设计的四个接缝 + 能力检查。`architecture.json` 边界零改动；`tests/change-rules.json` 零改动（改动全部落在既有规则覆盖路径，新增 `tests/realprovider/**` 按声明走 fallback 全量快测）。

## 1. 改动清单（与设计 §2 对应）

| 差距 | 实现 | 文件 |
|---|---|---|
| D1 路由 | `POST /v1/embeddings` → `generate(writer, request, endpointEmbeddings)`；错误信封/X-Request-ID/413 读体路径全部复用 | `internal/relay/server.go`、`proxy.go` |
| D2 上游路径 | 转发路径由端点契约 `contractFor(endpoint).path` 提供（`/chat/completions` ↔ `/embeddings`），传输循环不持任何端点名；Accept 恒 application/json（embeddings 无流式，`record.Stream` 恒 false） | `internal/relay/protocol.go`、`routed_proxy.go` |
| D3 响应校验/用量 | `validateEmbeddingsResponse`（data 条数==input 条数、`index==i` 整数、embedding 非空数字数组、无 error 键；其余键宽松）→ 违例 `upstream_protocol_error`；非 200 错误体同样按端点用量解析器处理；响应原文透传不改写 | `protocol.go`、`routed_proxy.go` |
| D4 请求校验 | `validateEmbeddingsRequest` 白名单 = 单一常量 `embeddingsRequestFields`（model,input,dimensions,encoding_format(仅 float),user），请求校验与有界准入共用；未知键 `unsupported_field`，其余 400 `invalid_request`；401 记录补全路径同用契约的 `validateRequestBody` | `protocol.go`、`proxy.go` |
| D5 bounded | admit 经契约 `boundedInput`/`reserveOutput` 缝隙执行：embeddings = 字段集断言（`onlyKeys(payload, embeddingsRequestFields)`）+ 输出预留 0（`microReserve(Input,0)`），不注入 max_tokens；chat = 既有 `boundedPayload` + 输出预留原值，逐字不动；`endpointContract`/`contractFor` 是唯一归属 | `protocol.go`、`internal/relay/accounting.go` |
| D6 已知零输出 | `embeddingsUsageFrom`：usage 对象存在而 completion 缺失/不可解析 → 已知 0（指针非 nil）；usage 整体缺失 → 全未知走 pending/对账；`settleAdmission` 零改动 | `protocol.go` |
| D7 能力标记 | schema 5：`models.kind TEXT NOT NULL DEFAULT 'chat' CHECK(kind IN('chat','embeddings'))`；`/v1/embeddings` 调 chat 别名 → 400 `model_not_embeddings`，聊天调 embeddings 别名 → 400 `model_not_chat`（授权后、Start 前，留 rejected 记录）；管理端 POST/PATCH `kind` 可选、缺省 chat、值域校验 400 `invalid_model_kind`；管理 API 响应新增 `kind` 字段 | `store.go`、`upgrade.go`、`backup.go`、`configuration.go`、`cmd/model-relay/main.go` |

schema 5 迁移链：`openLocation` 接受 5；`validateStorage` v5 探测 `models.kind` 列 + `validateModelKinds` 域校验；`UpgradeConsoleAt` 目标 5，`from∈{1,2,3,4}` 统一执行同一 ALTER（`modelsKindUpgrade` 常量单一来源）；**favorites 步骤加 `from<4` 守卫**（4→5 时收藏表已存在，重复 CREATE 会让升级失败——设计未列此点，实现时补上）；`backup/restore` 接受 5；deployment-contract `init_schema:5, serve_schemas:[5], upgrade_from:[1,2,3,4], backup/restore_schemas:[1,2,3,4,5]`；serve 门槛 `Schema != 5` 拒启。

与设计文本的两处偏差（等价或必要，均记录）：
1. 设计写"schema 常量在 configurationSchema 后追加 ALTER"；实际在 `initSchemaAt` 以 `version>=5` 条件执行同一 `modelsKindUpgrade` 常量。原因：`schema` 常量也被 legacy `Init`（schema 2，测试夹具路径）复用，常量追加会使 2→5 升级再 ALTER 时撞重复列。条件执行产出完全相同的列定义，且 1→2 按位 INSERT 不受影响。
2. 设计 §6 的输入界预留写在 bounded 分支；实际对 embeddings 的所有受理（bounded 与 unbounded）统一按输入界预留。理由：embeddings 契约输出恒零，原则一致；unbounded 下预留不参与任何限额判定，仅影响 admissions 行可见值，行为安全。

错误词典同步：新增网关/管理错误码 `model_not_embeddings`、`model_not_chat`、`invalid_model_kind` 已登记 `web/src/shared/error-codes.ts`（`tests/errorcodes` 门禁 fail-closed，必须同步；属数据文件，非工作台功能扩展）。

## 2. AC → 用例 → 结果

新增用例全部在 `internal/relay/embeddings_test.go`（既有 go-relay 分组）与 `tests/realprovider/realprovider_test.go`（fallback 全量快测组）。本机沙箱禁本地监听（EPERM），InProcess 变体已全绿；ActualHTTP 变体本机 SKIP（代码含真实监听路径），由固定回归在宿主执行——这是唯一待验项。

| AC | 用例（文件 :: 用例名） | 本机结果（沙箱） | 待宿主 |
|---|---|---|---|
| AC-1.1/1.2 单条+批量、顺序、透传原文、X-Request-ID、usage 记录 | `embeddings_test.go :: TestEmbeddingsContractInProcess/ActualHTTP`（响应字节与上游逐字节相等断言、`data[i].index==i`） | InProcess PASS；ActualHTTP SKIP | ActualHTTP |
| AC-1.3 非法输入本地拒绝（13 例：坏 JSON/缺 model/input/空串/空数组/非字符串/token 数组/null/dimensions/encoding_format/user/chat 字段/stream） | `TestEmbeddingsRejectsInProcess/ActualHTTP`（断言信封+request_id+上游计数不变+rejected 记录） | InProcess PASS（13/13）；SKIP | ActualHTTP |
| AC-1.4 可诊断能力/参数错误 | `TestEmbeddingsCapabilityInProcess/ActualHTTP`（model_not_embeddings / model_not_chat / unsupported_field 三码互异、上游零触达、rejected 记录） | InProcess PASS；SKIP | ActualHTTP |
| AC-1.5 聊天与 /v1/models 契约不变 | `TestEmbeddingsCapability*` 尾段 + 既有全量回归（relay 包全绿，含 TestHTTPManagementAndOrdinary 等宿主组） | InProcess PASS | 既有宿主组 |
| AC-2.1 未授权/停用/暂停留痕 | `TestEmbeddingsAuthorizationInProcess/ActualHTTP`（401 unknown、403 model_forbidden、403 tenant_paused，均 rejected 记录、上游零触达） | InProcess PASS；SKIP | ActualHTTP |
| AC-2.2 限额共用同一账户 | `TestEmbeddingsLimitsMixedInProcess/ActualHTTP`（聊天+embeddings 交错共用 tenant RPM，第 3 发 429 tenant_rpm_exceeded；tenant/key 两侧计数断言） | InProcess PASS；SKIP | ActualHTTP |
| AC-2.3 拒绝与结算落库证据 | 上述各用例均断言 `workspace/requests/{id}`（error_code/state/attempts=0）与 `resourceUsage` 快照 | PASS | — |
| AC-2.4 bounded embeddings 预留/结算 | `TestEmbeddingsBoundedInProcess/ActualHTTP`（在途观测预留=3×40 输入界 tokens/micro——chat 同形应为 3×200；并发 429；结算后 Calls1/RPM1/TPM7/Fee7/预留0） | InProcess PASS；SKIP | ActualHTTP |
| AC-3.1–3.4 请求 ID 关联与已知/未知区分 | `TestEmbeddingsLedgerInProcess/ActualHTTP`：已知（attempts/prices×3/charge_entries、completion=0、pending=0、fee"7"/cost"14"）；未知（pending=1、fee_reserved"48"、unknown_is_not_zero、对账两轮幂等解 pending）；**prompt 未知+completion 已知零组合只压输入界**（tokens_reserved=40/fee"40"——设计风险点 (b) 显式覆盖） | InProcess PASS；SKIP | ActualHTTP |
| 上游协议违例（条数/顺序/非数字/error 体/媒体类型/小数 index → 502 upstream_protocol_error + attempt 证据） | `TestEmbeddingsUpstreamViolationsInProcess/ActualHTTP`（6 子例） | InProcess PASS；SKIP | ActualHTTP |
| schema 5 升级链 | `TestModelKindUpgradeFromSchemaFour`（真 4 库 initSchemaAt(4) → 4→5 保数据、kind 默认 chat、CHECK 域拒 bogus、幂等 already_current）；`TestModelKindSchemaFiveRoundTrip`（fresh5、管理端 kind 读写/校验/PATCH 切换、备份/恢复保 5 保 kind）；既有 `TestModelFavoritesMigrationFromConsoleSchemas`/`TestConsoleMigrationConservation` 已改断言 5 且全绿（覆盖 1→5、2→5、3→5 全链） | PASS | — |
| 契约数同步 | `cmd/model-relay/deployment_test.go`（实测 deployment-contract 输出比对，本机 PASS）；`tests/browser/migration_test.go`、`migration.go`、`migration-console.mjs`、`tests/browser/console.go` 门槛同步 | PASS（静态部分） | `TestCLIInstallationCommands`（含 healthz storage_schema=5 断言）与浏览器迁移旅程 |
| AC-4 真实核验 | `tests/realprovider/realprovider_test.go`（env 三引用注入才执行；临时目录+真实二进制+标准 init/serve/admin API+单条/批量+脱敏摘要报告） | 无引用 → 按契约 SKIP（保留日志） | 引用注入后宿主执行并回写报告 |

**必须保留的邻近行为**：聊天 `boundedPayload` 注入 max_tokens 逐字不动；`settleAdmission`、幂等键、`unbounded_usage_pending`/`historical_usage_pending` 语义零改动；`/v1/models` 查询与响应形状不变（不暴露 kind）；存量别名全默认 chat，聊天入口对存量数据零行为变化（`metering_*`、`governance`、`routing_*` 既有回归全绿佐证）。

## 3. 已执行验证（本机沙箱，详见 evidence/dev-focused-checks.log）

- `gofmt` OK；`go vet ./...` exit 0；`go build -trimpath -o bin/model-relay` OK。
- `go test -race -count=1 ./internal/relay -parallel=4`（除监听依赖组）：**ok 191s**。
- 新增用例 `-race`：10 InProcess PASS + 8 ActualHTTP SKIP；`cmd/model-relay`（除 TestCLIInstallationCommands）ok；`tests/verify` ok；`tests/realprovider` skip 契约符合。
- `deployment-contract` 实测输出：`init_schema:5, serve_schemas:[5], upgrade_from:[1,2,3,4], backup/restore_schemas:[1,2,3,4,5]`。
- `make console-test`：errorcodes 104 码全覆盖 + tsc + vitest 46/46；`node --test tests/browser/*.test.mjs` 70/70。

## 4. 待宿主执行（固定回归 `make verify-change`）

1. go-relay 组全量（含全部 ActualHTTP/RealHTTP 用例与 8 个新增 ActualHTTP embeddings 变体——本机仅能 SKIP）。
2. browser-console-quick（`internal/relay` 共享路径 + `web/src/shared` 变更触发；真实服务旅程）。
3. `TestCLIInstallationCommands`（CLI 全旅程，含 healthz storage_schema=5）与浏览器迁移旅程（schema5 口径已同步）。
4. 全量 `make verify` 作为最终门槛。

真实供应商核验保持 Not Run（`real-provider-report.md` 已按 AC-4.2 列明缺失输入与就绪程序）；受控结果不作真实厂商通过。

## 5. 架构审查处置（2026-12-01，code_review 执行 8 回执，命令版本 42）

回执：candidate `25ab0d0`（=本工作树）、base `917bf6b`；baseline_findings=0、static_regressions=0（archcheck exit 0）、advisories=0、unresolved=0、exit_code=10；报告 `harness-output/architecture/latest-report.json` 与 `harness-output/architecture-disposition.json`。两条模型发现 disposition 均为 new_or_extended——全部由本次改动引入，无主干既有问题指控，无仍缺证据项。

| 发现 | 归属判定 | 处置 |
|---|---|---|
| ① business_rule_ownership：embeddings 字段白名单在 accounting.go（`boundedEmbeddingsInput` 字面量）与 protocol.go（`onlyKeys`）双份，可发散 | 本次改动引入，需修 | **已修**：白名单收敛为 protocol.go 单一常量 `embeddingsRequestFields`，`validateEmbeddingsRequest` 与契约的 boundedInput 共用；`boundedEmbeddingsInput` 删除 |
| ② gateway_upstream_separation：上游路径/usage 解析/响应校验按 `snapshot.Model.Kind` 散在 routed_proxy.go 传输循环与 proxy.go 各自推导 | 本次改动引入，需修 | **已修**：protocol.go 新增唯一归属 `endpointContract` 描述符 + `contractFor(endpoint)`（请求校验、有界准入、输出预留、上游路径、响应校验、usage 解析、kind 不匹配码七缝隙）；generate 入口选一次契约显式传递，admit/routedGenerate 改收契约参数，`snapshot.Model.Kind` 分支在两者中清零；能力检查改用 `contract.kindMismatch` |

行为等价性：契约各字段逐一映射原分支字面值（chat：`validateRequest`/`boundedPayload`/预留原值/`/chat/completions`/`validResponse(false)`/`usageFrom`/`model_not_chat`；embeddings：原 embeddings 校验/白名单断言/预留 0/`/embeddings`/`validateEmbeddingsResponse`/`embeddingsUsageFrom`/`model_not_embeddings`）；未知端点仍归 chat 契约（原分派行为）。`settleAdmission`、`boundedPayload` 本体、错误码与响应语义零改动。

修复后验证（evidence/review-disposition-checks.log）：gofmt/vet/build 过；`make architecture-check` → `conformant`；聚焦组（embeddings 10 InProcess + MeteringUndispatched + schema5 两例）`-race` 全 PASS——其中 `TestMeteringUndispatchedInProcess` 直接覆盖 admit/routedGenerate 新签名 chat 路径，`TestEmbeddingsRejectsInProcess` 13/13 含 chat_only_field/stream_field 白名单拒绝；internal/relay 全量 `-race` 97 PASS / 50 FAIL，50 个失败逐一核对均为沙箱禁监听（bind EPERM）既有依赖组，InProcess 失败 0，与修复前同沙箱基线失败面一致；cmd/model-relay（除 TestCLIInstallationCommands）ok。`make verify`（隔离模式需 git worktree）沙箱 EPERM 不可执行，仍由宿主 `make verify-change` 执行——待宿主范围与 §4 相同，新增 ActualHTTP 用例同样在宿主首跑（沙箱从未跑过它们，无"此前通过"记录可比对）。
