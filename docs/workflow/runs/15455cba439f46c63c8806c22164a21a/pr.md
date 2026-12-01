# 【产品功能】/v1/embeddings 文本向量入口与用量追踪

使用已有网关 API Key 的调用方现在可以调用 `POST /v1/embeddings` 单条或批量获取文本向量，并像聊天一样按请求 ID 查到本次调用的用量与费用；授权、Key 隔离、五类限额与账本语义与聊天完全共用。真实供应商（`embedding-3`）联调因缺少已授权私有配置引用保持未验（Not Run），详见「说明与限制」。

Closes #144（批次 #81 第 02 项，接续 #83 同一需求，旧入口运行记录保留历史；前置需求 01 已由 PR #140 合入）

## 改了什么

基线 main `917bf6b`，候选为该基线上的工作树改动；产品代码先于固定回归与架构审查完成，三方同版。全部改动落在既有模块边界，`architecture.json` 与 `tests/change-rules.json` 零改动。

**新增 embeddings 网关入口（需求差距 D1–D6 闭合）**

- 路由 `POST /v1/embeddings`，复用聊天入口完整生命周期（识别→校验→授权→价格快照→记录→admit→路由→上游→响应校验→结算）；错误信封、`X-Request-ID`、413 读体路径均复用。
- 新增端点契约 `endpointContract`/`contractFor`（`internal/relay/protocol.go`）作为唯一归属，七处缝隙按端点分派：请求校验、有界准入、输出预留、上游路径（`/chat/completions` ↔ `/embeddings`）、响应校验、usage 解析、能力不匹配码；`snapshot.Model.Kind` 分支从传输循环中清除。
- 请求白名单：`model`、`input`（单个字符串或非空字符串数组）、`dimensions`、`encoding_format`（仅 float）、`user`；未知键 400 `unsupported_field`，其余非法输入 400 `invalid_request`，本地拒绝不触达上游并留 rejected 记录。
- 响应校验：`data` 条数与输入一致、`data[i].index == i`、向量为非空数字数组、无 error 键；响应原文逐字节透传不改写，embeddings 无流式语义（`record.Stream` 恒 false）。
- 用量语义：embeddings 契约内 usage 缺 `completion_tokens` 识别为已知零（不再被误记为未知而永久占用预留）；usage 整体缺失仍走未知/pending 对账路径，未知费用不记为已结算零元。

**模型能力标记（差距 D7 闭合，schema 4→5）**

- `models.kind TEXT NOT NULL DEFAULT 'chat' CHECK(kind IN('chat','embeddings'))`；显式升级链 `from∈{1,2,3,4}` 统一执行，备份/恢复接受 schema 5，serve 门槛拒绝非 5；favorites 迁移步骤加 `from<4` 守卫，避免 4→5 时重复建表导致升级失败。
- 能力不匹配可诊断：embeddings 入口调 chat 别名 → 400 `model_not_embeddings`，聊天调 embeddings 别名 → 400 `model_not_chat`（授权后、Start 前，留 rejected 记录）；管理端 POST/PATCH `kind` 可选、缺省 chat、值域校验 400 `invalid_model_kind`，管理 API 响应新增 `kind` 字段。
- 新错误码同步登记 `web/src/shared/error-codes.ts`（errorcodes 门禁 fail-closed 强制同步）。

**bounded 与限额沿用（差距 D5 闭合）**

- TPM/硬预算受限的租户与密钥可正常发起 embeddings：按输入界预留（输出预留 0），不注入 `max_tokens`；聊天 `boundedPayload` 本体逐字不动，`settleAdmission` 零改动。
- calls/RPM/TPM/在途/金额五类限额与聊天共用同一账户，超限 429 `tenant_`/`key_` 前缀码语义不变，混合计数可观察。

**测试与验证资产**

- `internal/relay/embeddings_test.go`：18 个新用例（契约透传/批量顺序/13 例拒绝/能力三码互异/授权/混合限额/bounded 预留结算/账本已知未知区分/上游协议违例 6 子例），InProcess + ActualHTTP 双变体。
- `tests/realprovider/realprovider_test.go`：真实供应商核验程序（env 三引用注入、测试自有临时目录、真实二进制标准 init/serve、经产品路径配置后单条+批量调用并产出脱敏摘要报告）。
- 浏览器控制台与迁移测试同步 schema 5 口径（`tests/browser/*`）。

无界面变化（纯后端 API + 管理 API 数据字段），故无界面截图。

## 如何验证

三方同版：产品代码先于固定回归与架构审查起跑，两份回执 `source_unchanged=true`。

1. **固定回归 `make verify-change`**（命令版本 42，回执 `test-results/verification/20261201T143513Z-1540333016`，exit 0）：选测 widening 至 full-quick——format/vet/build/errorcodes 门禁、tsc、vitest 46/46、node --test 70/70、tests-verify、三视口（1280/1440/390）真实服务 console 旅程（`controlled_http_not_supplier` 口径）全绿。
2. **架构审查**（命令版本 42，exit 0）：findings=0、baseline_findings=0、static_regressions=0（archcheck exit 0）、advisories=0、unresolved=0、`make architecture-check` conformant。审查过程提出的 2 条模型发现（字段白名单双份可发散、kind 分支散落两处）已收敛为 `endpointContract` 单一归属并复验，行为等价性逐字段核对（`development/evidence/review-disposition-checks.log`）。
3. **独立 QA：Go with known issues**（无 P0–P3 产品缺陷）。QA 在当前工作树独立实测（-race）：10 个新增 InProcess 用例全绿；relay 包全量 97 PASS（50 个失败逐一归因为沙箱禁 bind 的既有依赖组，与宿主回执交叉印证：同组用例宿主 PASS）；schema 1→5 升级链（全链+备份恢复+保存校验）与 deployment-contract 实测全绿。报告：`docs/workflow/runs/15455cba439f46c63c8806c22164a21a/qa/acceptance-report.md`（AC 逐条矩阵），原始记录 `qa/evidence/qa-independent-checks.log`。人工已按既有授权确认交付。
4. **研发聚焦检查**（`development/evidence/dev-focused-checks.log`、`review-disposition-checks.log`）：gofmt/vet/build、`-race` InProcess 新用例、`make console-test`（errorcodes 104 码全覆盖、vitest 46/46）、node --test 70/70、deployment-contract 输出实测比对（`init_schema:5, serve_schemas:[5], upgrade_from:[1,2,3,4]`）。

AC-1～AC-3 全部 Pass；AC-4.2/4.3（阻塞标记与受控/真实边界）Pass；AC-4.1 真实联调保持 Not Run（见下）。

## 说明与限制

- **AC-4 真实供应商联调未验（Not Run，阻塞口径）**：缺 `PROVIDER_BASE_URL`/`PROVIDER_TOKEN`/`PROVIDER_EMBEDDING_MODEL` 三项已授权私有配置引用（env 注入、不入库不入仓）及宿主出网/本地监听许可。补齐后无需改代码即可复验：`go test ./tests/realprovider -v`。核验程序与缺失清单见 `docs/workflow/runs/15455cba439f46c63c8806c22164a21a/real-provider-report.md`；本轮全部受控结果均标注 `controlled_http_not_supplier`，不充当真实厂商通过。
- **宿主证据缺口（透明保留，均有等价缓解）**：embeddings ActualHTTP 双端 TCP 变体（8 例）、浏览器迁移旅程（schema 5 控制台升级 UX）、`TestCLIInstallationCommands`、宿主全量 `make verify` 未在任何环境执行；缓解证据为 InProcess 等价断言（QA+研发双沙箱独立复核全绿）、同版宿主 chat ActualHTTP/console 冒烟与 deployment-contract 实测，详见 QA 报告 §4。
- **1 条 P3（非阻塞，测试工程，非本候选产品代码问题）**：固定回归选测将 go-relay 组"subsume"进 full-quick 后，`quick-go-test` 仅跑 5 个冒烟用例，18 个新增测试、全量 relay 包、浏览器迁移旅程与 cmd 测试未获宿主执行；QA 已亲自补验全部可运行断言面弥合该缺口，故不阻塞。建议在 harness 维护源修正 subsumption 判定（quick-go-test ⊉ go-relay）或将新增 ActualHTTP 用例登记进 `QUICK_RELAY_TESTS`（平台维护渠道，Owner 裁决）。
- **相邻行为保留**：聊天入口、`/v1/models`、幂等键、限额与账本语义零改动；存量模型默认 `kind=chat`，对聊天零行为变化（`metering_*`、`governance`、`routing_*` 既有回归全绿佐证）。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
