# Issue #163 研发实现：导出全筛选范围的调用明细用于财务对账

- Run：`a8f9b56a67b9bdb3eff4ddedbc2e9e99`；节点 development；执行 5 首次实现，执行 12 修复独立 QA 执行 11 退回的 AC-8 账单导出回归，执行 15 按架构审查退回把账本读取与费用状态归位到会计能力并解耦 CSV 响应头，执行 18 修复架构审查执行 17 指出的账本导出 SQL 片段耦合与 `X-Export-Rows` 隐式跨层契约，执行 21 修复架构审查执行 20 指出的导出能力归属与可见范围重复；日期 2026-12-02。
- 起点：main `562c6e24f2a978a6479404e1b99c04161ca21a41`（prepare 回执），工作分支 `workflow/a8f9b56a67b9bdb3eff4ddedbc2e9e99`。
- 设计输入：`../requirements.md`（AC-1～AC-8）、`../design.md`（执行 4）。复用现有 `workspace/requests/export` 入口，未改路由、筛选语义、权限模型、账本写入、schema 或账单导出格式。
- 结论：**实现完成**。费用状态列、未知费用口径、空结果/失败反馈、导出聚合查询与验证用例均已落地；执行 12 已把标识列豁免收窄为调用明细导出显式选项，账单导出恢复基线转义并新增 HTTP 级回归。组件/前端测试、Relay 报告模块 in-process 回归、三视口真实控制台旅程与本地构建检查通过；`make verify-change` 的固定回归由自动化测试节点在可监听本机端口的宿主执行（本沙箱禁止 `listen`，见 §5.3）。

## 1. 改动清单

| 文件 | 改动 |
|---|---|
| `internal/relay/console_reports.go` | 导出分支只做参数解析与序列化：调用会计能力的 `requestLedgerExportRows`，由该函数在同一查询内取回 `confirmed_*`、`cost/fee`、`legacy_pending`、受理输入并计算 `fee_status`，移除导出路径 `addConfirmedTokens` 逐行查询；CSV 末尾追加 `fee_status`；成功响应由 handler 写 `X-Export-Rows`。列表/详情/用量分析路径 SQL 未改。 |
| `internal/relay/accounting.go` | 账本能力新增导出读模型 `requestLedgerExportRows` 与费用状态规则 `feeStatus`/`requestFeeStatus`/`int64Value`（执行 15，原在 HTTP handler）；读模型与结算分类同处会计能力，HTTP 适配器不能绕过分类直接发布金额。 |
| `internal/relay/console_collection.go` | `writeCSV` 改为先在内存完整生成并检查 `csv.Writer` 错误，失败返回 503 JSON，不再可能产生「表头 + 错误」或截断文件。保留危险前缀中和与负数金额原值。执行 12：标识列豁免改为显式参数 `identifierColumns`，`writeCSV` 传 `nil` 恢复基线转义。执行 15：去掉响应头 metadata 参数，序列化器不再接触 HTTP 头，`X-Export-Rows` 由调用方设置（见 §2.3、§7、§8）。 |
| `internal/relay/console_reports.go` | 调用明细导出显式传入 `{id,key_id,tenant_id}` 豁免集合；账单导出经 `writeCSV` 不再继承该例外。 |
| `web/src/shared/api.ts` | 新增私有 `downloadResponse`：捕获网络失败并给出中文重试提示；非 2xx 解析 `error.code`，401/403 走既有会话/权限处理，抛 `ConsoleError` 复用 `error-codes.ts`。`download` 签名不变；新增 `downloadReport` 返回 `{blob, rows}`。 |
| `web/src/features/editors.tsx` | `exportData` 改用 `downloadReport`：`rows===0` 提示「当前筛选条件下无匹配记录，未导出数据」且不下载；失败忽略 stale scope，其余展示中文原因。 |
| `web/src/features/records.tsx` | 调用日志说明补充金额列语义：`cost_micro_usd`/`fee_micro_usd` 为账本已确认金额（整数微美元），`fee_status=pending` 时费用未定稿，`fee_reserved` 为保守预留。 |
| `internal/relay/console_summaries_test.go` | 新增 `TestConsoleSummariesExportFullRange/FeeStatus/SafetyAndScope/Feedback`，覆盖 AC-1～AC-7 的服务端行为；文件名与 `TestConsoleSummaries…` 前缀保持在 `relay-reports` 选测组内。 |
| `web/tests/records-export.test.tsx`（新增） | 6 个用例固定空结果提示、413/400/503/网络错误中文映射、筛选保留与正常下载。 |

未改 `architecture.json`、`tests/change-rules.json`、数据库 schema、账单导出列或错误码词典。

## 2. 契约落点

### 2.1 `fee_status` 推导（导出内一次内存遍历）

优先级（高到低）：

1. 未解决 `legacy_pending` → `pending`（历史未核对不能被误报为未收费）；
2. 无受理记录且 `state='rejected'` → `not_charged`；
3. 无受理记录的其他终态 → `pending`（缺少受理/结算证据）；
4. 有受理且 `state='started'` 或 `running=1` → `pending`；
5. 有受理且 `pending>0` 或 `fee_reserved>0` → `pending`；
6. 其余 → `confirmed`。

`queryMaps` 会把 `fee_reserved` 及 `*_micro_usd` 转成十进制字符串，而 `pending`/`running`/`legacy_pending` 为 `int64`；`requestFeeStatus` 对每个输入显式归一化，避免字符串比较误判。执行 15 起该规则与读模型位于 `accounting.go`（账本能力），不在 HTTP handler。

### 2.2 全量与空结果

- 导出仍与页码无关，`LIMIT 10000`；匹配数 >10,000 返回 413 `export_requires_narrower_filter`，不生成 CSV。
- 成功响应新增 `X-Export-Rows: <数据行数>`，与行集同事务快照；0 行仍为 200 + 仅表头 CSV，前端据此提示且不下载。
- 行顺序与列表一致（`time DESC, id DESC`）。

### 2.3 CSV 安全决策

- 继续对所有文本单元格按 `= + - @ Tab CR` 危险前缀加 `'`；合法负数金额保持原值；别名 `-A1` 导出为 `'-A1`，仍可读。
- **调用明细例外（opt-in）**：仅 `workspace/requests/export` 显式传入 `id`/`key_id`/`tenant_id`，这三个服务端生成的 base64url/固定标识不做前缀转义。原因：base64url 允许前导 `-`，若加 `'` 会改变请求 ID/Key 标识，违反 AC-2「值与列表/详情一致」和财务逐行对账；这些值不受操作者控制，无法构造公式。操作者可写的 `alias` 等字段仍完整中和。
- **账单导出恢复基线**：`writeCSV` 默认不豁免任何列，`bills/{id}/export` 的 `id`（`charge_entries.id`/`bill_corrections.id`）与 `request_id` 继续按基线加 `'`。共享写入函数不再按列名全局豁免（执行 12 修复 QA 执行 11 的 AC-8 回归）。
- 导出只含 `key_id`，不含完整 Key、hint、摘要、上游凭据、会话、提示词/补全内容。

### 2.4 失败反馈

| 触发 | 服务端 | 前端 |
|---|---|---|
| >10,000 | 413 JSON，无 CSV | 「数据过多，请缩小筛选范围后再导出」，筛选保留 |
| 非法时间 | 400 `invalid_time_filter` | 「时间筛选无效」 |
| 未登录 / 越权 | 401 / 403 / 404 JSON | 既有会话/权限处理或中文错误码 |
| 存储失败 | 503 `storage_unavailable`，无 CSV/部分文件 | 「存储暂时不可用，请稍后重试」 |
| 网络失败 | 无响应 | 「下载失败，请检查网络连接后重试」 |
| 0 匹配 | 200 仅表头 + `X-Export-Rows: 0` | 「当前筛选条件下无匹配记录，未导出数据」，不下载 |

## 3. AC → 持久用例与已执行结果

| AC | 持久用例 | 已执行结果 |
|---|---|---|
| AC-1 全量且与筛选一致 | Go `TestConsoleSummariesExportFullRange`：26 条真实请求，传 `page=2&page_size=5` 仍导出 26 行；CSV 请求 ID 顺序 = 列表逐页并集（`time DESC,id DESC`）；非法时间 400 且无 CSV | 通过（in-process） |
| AC-2 请求/时间/模型/Key 可追溯 | 同上：`time`/`key_id`/`alias`/`state`/`error_code`/`duration_ms` 与详情一致；`tenant_id` 与范围一致；标识列不转义 | 通过 |
| AC-3 用量与费用状态 | Go `TestConsoleSummariesExportFeeStatus`：9 项表驱动 + 真实部分未知请求（初始 `pending=1`、`fee_status=pending`；核对后 `pending=0`、`confirmed`）；真实 0 输出 `0`、未知输出空白；负数金额原值 | 通过 |
| AC-4 防注入且不含秘密 | Go `TestConsoleSummariesExportSafetyAndScope`：`-A1`→`'-A1`、`=1+1`→`'=1+1`；全文不含应用 Key/上游 token；`text/csv; charset=utf-8` 附件；`writeCSV` 缓冲化失败返回 503 | 通过 |
| AC-5 角色与租户隔离 | 同上：平台未选租户=全量、选租户=单租户；租户管理员/财务仅本租户；开发者未分配 Key 导出 0 行；跨租户 404、非平台缺租户 400、未登录 401，拒绝均为 JSON 无 CSV | 通过 |
| AC-6 空结果反馈 | Go `TestConsoleSummariesExportFeedback`（200、仅表头、`X-Export-Rows: 0`）；React `records-export.test.tsx`「reports an empty filtered export…」不创建 blob | 通过 |
| AC-7 大范围与失败反馈 | Go：10001 行→413 且无 CSV/无行数头；`DROP TABLE charge_entries`→503 且无 CSV。React：413/400/503/网络四类中文提示、413 后筛选保留 | 通过 |
| AC-8 复用入口与相邻行为 | 路由/按钮/文件名未变；`TestConsoleSummariesInProcess`、`TestConsoleRequestIDQueryInProcess`、`TestConsoleGovernanceInProcess`、`TestConsolePeopleScopeInProcess`、`TestConsoleAccountingInProcess`（含账单导出）通过；真实控制台旅程 J06/J07 三视口通过。执行 12 新增 `TestConsoleSummariesExportBillingNeutralization`：账单导出 `id`/`request_id` 恢复 `'-…`，明细导出 `id`/`key_id` 原值 | 通过（修复后本地；固定回归待测试节点） |

红测确认：临时还原 `web/src/**` 生产改动后运行新增前端用例，6 项中 5 项失败（空结果仍下载、错误码未映射、网络提示缺失），证明用例能捕捉修前行为；恢复后全绿。Go 用例引用 `feeStatus`/`fee_status`/`X-Export-Rows`，修前代码不具备这些符号与字段。

## 4. 保留的相邻行为

- 列表默认页大小 25、筛选 AND 组合、粘贴值去首尾空白、`request_id` 精确等值、时间闭区间与 400 语义未改。
- `reportScope` 平台/租户/开发者范围与 400/404 语义未改。
- 列表、详情、请求 ID 查询、已确认 Token 列 SQL 未改。
- 账单导出 `bills/{id}/export` 列、负数调整与 `writeCSV` 转义规则不变，且不携带 `X-Export-Rows`。
- `ApiClient.download` 签名不变（视频产物/账单导出继续使用）；0 行分支仅对带 `X-Export-Rows` 的响应生效。

## 5. 本地验证记录

### 5.1 通过

- `go test -race -count=1 ./internal/relay -run '^(TestConsoleSummariesExport.*|TestConsoleSummariesInProcess|TestConsoleRequestIDQueryInProcess|TestConsoleGovernanceInProcess|TestConsolePeopleScopeInProcess)$'`：全部 PASS（约 18.7s）。
- `go test -race -count=1 ./internal/relay -run '^TestConsoleAccountingInProcess$'`：PASS（账单导出路径）。
- `make console-test`：`tests/errorcodes`（112 codes）、`tsc --noEmit`、Vitest 21 文件 / 106 用例全部通过（新增 6 例）。
- `make format-check`、`go vet ./...`、`go build ./...`、`make build`：通过。
- 项目浏览器测试（候选代码，真实 Go 服务 in-process handler）：1280、390、1440 三视口 `console-real-go-ui` 等套件全部 passed；180°侧栏与调用日志场景正常。

### 5.2 视觉证据

- `development/evidence/before-records-full-id-1280.png`：基线 `562c6e24` 构建，调用日志页固定场景（1280 视口、跟随系统浅色、受控租户 1280 与 Request ID 精确筛选）。
- `development/evidence/after-records-full-id-1280.png`：候选代码同场景。可见差异为说明区新增「CSV 的 cost_micro_usd / fee_micro_usd 为账本已确认金额…fee_reserved 为保守预留」。
- `development/evidence/after-records-empty-1280.png`：候选代码真实控制台空筛选场景（无伪造行）。
- 复现：先以基线提交构建控制台/二进制运行 `tests/browser` 的 1280 旅程取 before，再以候选构建运行同一旅程取 after；截图均由项目浏览器工具在隔离临时目录与受控上游中生成，无密钥与本机路径。

### 5.3 待宿主执行

- 本沙箱禁止本机监听：直接运行报告模块用例中的 `*ActualHTTP` 变体均以 `listen tcp 127.0.0.1:0: bind: operation not permitted` 失败（仅环境限制，非断言失败）；同批 in-process 用例全部通过。
- `make verify-change` 的固定回归由自动化测试节点在宿主运行。按选测规则，本次改动会命中 `relay-reports`、`relay-go-shared`（`console_collection.go` → `go-relay` 整包 + `browser-console-quick`）、`react-shared`、`react-features`、`react-tests`；架构审查与独立 QA 按 AC 原编号核对。

## 6. 风险与说明

- **状态误判风险**：`feeStatus` 优先级由表驱动与真实 partial-pending 场景固定；`legacy_pending` 高于 `rejected`。
- **性能**：导出为单条聚合查询，4 个相关子查询命中 `charge_entries(request_id,…)`、`legacy_pending` 主键、`admissions` 主键；10,000 行内无逐行查询。
- **标识列例外**：仅调用明细导出通过显式参数对服务端生成的 `id/key_id/tenant_id` 豁免公式前缀，已在 §2.3 说明理由；账单导出与操作者输入列仍全部中和。
- 未新增包边界或跨模块依赖；`architecture.json` 无需更新。

## 7. 执行 12：AC-8 账单导出兼容修复

- 退回依据：`../qa/report.md`、`../qa/billing-export-recheck.md`（QA 执行 11）。共享 `writeCSVWithMetadata` 曾按列名豁免 `id/key_id/tenant_id`，`billing.go` 的 `writeCSV` 继承该豁免，使 `charge_entries.id`/`bill_corrections.id` 以 `-` 开头时账单 CSV 从 `'-…` 变为原值；生产 ID 为 `randomSecret(16)` base64url，前导 `-` 合法。
- 修复：`writeCSVWithMetadata` 新增 `identifierColumns map[string]bool` 参数；`writeCSV` 传 `nil`；仅 `console_reports.go` 的调用明细导出传 `{id,key_id,tenant_id}`。账单导出的列、顺序、文件名、负数金额规则未改。
- 新增持久用例 `TestConsoleSummariesExportBillingNeutralization`（`internal/relay/console_summaries_test.go`）：
  - 在临时库构造 `charge_entries.id=-bill-request-charge-0`、`bill_corrections.id=-bill-correction`、账单 `request_id=-bill-request`、负数调整 `-10`；
  - 断言 `bills/{id}/export` 表头与列序不变，`id` 为 `'-…`、`request_id` 为 `'-…`、金额 `5`/`-10` 原值；
  - 断言 `workspace/requests/export` 对 `id=-detail-request`、`key_id=-controlled-key` 输出原值。
- 因果验证：临时把豁免改回按列名全局生效，该用例失败（账单 `id` 输出 `-bill-correction`/`-bill-request-charge-0`），恢复修复后通过。未改产品其他行为。
- 本地复验：`go vet ./internal/relay`、`go build ./...`、`make format-check` 通过；定向导出用例与 `-race` 子集全部通过。按 Makefile 的 reports 选测正则直接运行 `./internal/relay`：17 个 in-process 用例 PASS（含新用例），9 个 `*ActualHTTP`/真实监听用例仅因本沙箱 `listen tcp 127.0.0.1:0: bind: operation not permitted` 失败（§5.3 同因）。`make verify-change` 固定回归与独立 QA 由后续节点在新候选上执行；上一轮回执 `20261202T103804Z-1905028467` 与架构审查旧候选均不可复用。

## 8. 执行 15：架构审查退回修复

- 审查回执（执行 14）：候选 `bbbb3f1e8b5ed3d7e5bc8217f1bd067afd6d570a`，base `562c6e24`，`exit_code=10`，`static_regressions=0`、`baseline_findings=0`、`blockers=[]`，模型新增 2 项 `new_or_extended`；报告 `harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。两项均属本次改动引入，不是主干已有问题。

### 8.1 逐项处理

| 审查项 | 审查指出的问题 | 本次处理 |
|---|---|---|
| `saas_responsibilities` | 费用状态规则（含 `pending` 优先于 `not_charged`）与导出专用聚合 SQL、`int64` 归一化都放在 HTTP console handler，账本/计费能力无法独立校验。 | 将 `feeStatus`、`requestFeeStatus`、`int64Value`、`feeStatusConfirmed/Pending/NotCharged` 常量与聚合读模型 `requestLedgerExportRows` 移入 `internal/relay/accounting.go`（账本能力）；handler 只解析筛选并调用该函数、序列化结果，不再持有金额定稿规则或聚合 SQL。 |
| `dependency_direction` | 共享 CSV 序列化器 `writeCSVWithMetadata` 接受任意响应头 map 并写入 HTTP 响应，把导出信号耦合进业务中立的序列化器，且行数在 HTTP 边界计算后传入。 | 删除 metadata 参数，序列化器改名 `writeCSVWithIdentifiers`，只负责列/值编码与公式中和；`X-Export-Rows` 由 `consoleReports` 在调用前设置。账单导出仍走 `writeCSV`，无该头。 |

### 8.2 改动文件

- `internal/relay/accounting.go`：新增账本导出读模型与费用状态规则（+76 行）。
- `internal/relay/console_reports.go`：导出分支改调用 `requestLedgerExportRows` 并设置响应头；删除 handler 内的聚合 SQL 与费用状态函数。
- `internal/relay/console_collection.go`：`writeCSVWithMetadata` → `writeCSVWithIdentifiers`，去掉 metadata/HTTP 头写入。

行为不变：列顺序、`fee_status` 取值、`X-Export-Rows`、10,000 行上限、标识列原值与账单导出转义口径均未改；无新包/新依赖，`architecture.json` 不变。

### 8.3 实际验证

- `gofmt -l` 以上三个文件无输出；`make format-check` 通过。
- `go vet ./internal/relay`、`go build ./...` 通过（本地以 `GOCACHE=$TMPDIR` 运行，避开沙箱外缓存目录限制）。
- `go test -count=1 -run 'TestConsoleSummariesExport' ./internal/relay`：5 个用例全部 PASS；`-race` 同集全部 PASS（12.8s）。覆盖全范围导出、费用状态表驱动 + 真实 partial→confirmed、安全与角色/租户矩阵、账单/明细转义边界、空结果/413/503 反馈。
- `python3 -I .harness/archcheck/inspect_project.py`：规则 `status=conformant`，snapshot `8deabac1…`；`make architecture-check` 的模型评审需由架构审查节点在新候选重跑（本沙箱 npm 默认缓存不可写，已用仓库内缓存执行同一脚本）。
- 未重跑 `make verify-change`：固定回归由自动化测试节点在宿主执行；上一轮回执 `20261202T122259Z-17340092` 对应重构前代码，不能复用于本次候选。

### 8.4 未决

- 架构审查需对本次候选重新出具结论；独立 QA 需复核账单导出 `'-…` 与明细原值例外同时成立，以及金额/费用状态口径。
- 视觉证据沿用本 Run 已产出的基线/候选截图（本轮仅后端职责归位，界面与交互未变）。

## 9. 执行 18：架构审查（执行 17）两项新增回归修复

- 审查回执（执行 17）：候选 `a94b646c1cffa7bfe1ce855a1eedba0990f2632b`，base `562c6e24`，`exit_code=10`，`static_regressions=0`、`baseline_findings=0`、`blockers=[]`，模型 2 项 `new_or_extended`；报告 `harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。两项均为本次改动引入，主干无同类问题。

### 9.1 逐项处理

| 审查项 | 审查指出的问题 | 本次处理 | 保留证据 |
|---|---|---|---|
| `gateway_upstream_separation` | 账本能力 `requestLedgerExportRows` 接收 HTTP handler 预拼的 `where` 字符串与 args，账本能力因此依赖适配器的 SQL 片段格式。 | 改为显式类型化契约 `requestLedgerExportScope`（平台/租户/开发者范围 + model/key/state/request_id/from/to）；账本能力在 `predicate()` 内自行构造谓词，并新增 `requestLedgerExport` 返回匹配总数与限流行，413 判定前移。handler 只把 HTTP 参数映射为字段并序列化，不再向账本能力传 SQL。`reportScope` 抽出 `resolveReportVisibility`，原有列表/详情/用量调用方通过兼容包装保持行为。 | `TestConsoleSummariesExportFullRange/FeeStatus/SafetyAndScope/BillingNeutralization/Feedback` 全部保持通过；新增 `TestConsoleSummariesExportFilters` 钉死 model/key/state/from-to 与粘贴值去空白，并逐项对照列表 `total`。 |
| `standards_alignment` | `X-Export-Rows` 是 relay、shared、features 三处各自解释的隐式跨层契约，缺少共享类型或文档化响应 schema。 | 将该响应契约声明到 `architecture.json` 已登记的 `docs/engineering/console-architecture.md` §7.1（成功行数、0 行、413/400/404/503、账单导出不带头、传输归属）；`web/src/shared/api.ts` 新增导出类型 `ReportDownload`（`file`/`empty`）并让 `downloadReport` 成为唯一解析该头的实现；`editors.tsx` 只分支声明变体，不再接触行数/响应头。Go 侧以 `exportRowCountHeader` 常量单点声明头名。 | 前端 6 个导出用例（空结果、413/400/503/网络、正常下载）保持通过；服务端 `X-Export-Rows` 断言未改。 |

未改：CSV 列顺序、`fee_status` 取值、10,000 行上限、标识列原值/账单导出 `'-…` 转义、路由、权限、schema、错误码、错误文案。

### 9.2 实际验证（本沙箱，in-process）

- `gofmt -l` 四个 Go 文件无输出；`make format-check` 通过。
- `GOCACHE=$TMPDIR/go-build go vet ./internal/relay`、`go build ./...` 通过。
- `go test -race -count=1 -run 'TestConsoleSummariesExport' ./internal/relay`：6/6 PASS（12.7s，含新增 Filter 用例）。
- 相邻 in-process 回归：`TestConsoleOverviewAndExactRecords`、`TestConsoleSummariesInProcess`、`TestConsoleRequestIDQueryInProcess`、`TestConsoleAccountingInProcess`、`TestConsolePeopleScopeInProcess`、`TestConsoleGovernanceInProcess`、`TestConsoleAssetsMatchSources` 全部 PASS。
- `make console-test`：errorcodes 112 codes、`tsc --noEmit`、Vitest 21 文件 / 106 用例全部通过。
- 项目浏览器测试：1280、390、1440 三视口 `console-real-go-ui` 等套件全部 passed，账本/记录/空结果旅程正常。
- `python3 -I .harness/archcheck/inspect_project.py`：`status=conformant`，snapshot `4c4a80fe…`。
- 证据：`evidence/architecture-rework-execution18.log`。

### 9.3 待宿主执行 / 下游

- 本沙箱禁止本机监听，未运行 `make verify-change`；执行 16 的回执 `20261202T124024Z-372954090` 对应重构前候选，不可复用。固定回归由自动化测试节点在当前候选运行。
- 架构模型评审需由代码审查节点在新候选重跑；静态规则已 conformant，但不证明模型项已消除。
- 独立 QA 需复核：账单导出 `'-…` 与明细标识列原值例外仍同时成立、`X-Export-Rows` 契约与前端空结果提示、以及新 `requestLedgerExport` 过滤口径与列表一致。
- 视觉：本轮仅后端职责与前端类型收敛，界面/交互未变；沿用本 Run 基线/候选截图（`before-records-full-id-1280.png` / `after-records-full-id-1280.png`）。

## 10. 执行 21：架构审查（执行 20）导出能力归属修复

- 审查回执（执行 20）：候选 `add55dcb678f6b186a9e1498a5b352b1f9724a1e`，base `562c6e24`，`exit_code=10`，`static_regressions=0`、`baseline_findings=0`、`blockers=[]`、`unresolved=0`、`regressions=1`，模型 1 项 `module_responsibilities`；报告 `harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。
- 判定：该项由本批改动引入（执行 15/18 把导出读模型与 `feeStatus` 放进 `accounting.go`，且 `requestLedgerExportScope` 重复 `reportVisibility` 的字段与租户/开发者谓词）。主干无同类结构，不能按存量保留。

### 10.1 逐项处理

| 审查指出的问题 | 本次处理 |
| --- | --- |
| `fee_status` 业务规则（C21-C44）与整个导出读模型（C120-C145）位于 `accounting.go`，没有独立归属能力。 | 新建 `internal/relay/ledger_export.go` 作为调用明细导出的唯一归属模块：费用定稿规则 `feeStatus`/`requestFeeStatus`/`int64Value`、导出常量与 10,000 行上限、`requestLedgerExportScope`、谓词、导出读模型 `requestLedgerExport`、结果类型与 CSV 列清单 `requestLedgerExportColumns` 全部集中于此。`accounting.go` 只保留受理与结算规则（恢复到基线内容）。 |
| `reportVisibility`（`console_collection.go`）与导出 scope 重复同一组字段（C74-C84），可见范围谓词也有第二份。 | `requestLedgerExportScope` 直接嵌入 `reportVisibility`，谓词先调用 `reportVisibility.predicate()` 再追加导出筛选；字段与租户/开发者范围 SQL 均只有一份，导出与列表/详情/用量口径不会漂移。 |
| 新能力“inseparable from transport mapping”，缺少可复核的归属边界。 | `console_reports.go` 只把查询映射为 scope、检查上限、设置 `X-Export-Rows`、调用 `writeCSVWithIdentifiers` 序列化；不再持有费用规则、导出 SQL 或列清单。新增 `TestConsoleSummariesExportOwnershipContract`：上述声明若出现在 `ledger_export.go` 之外即失败，并断言适配器必须委托、不得重建 `admission_running` 投影。 |

未改：CSV 列顺序与列名、`fee_status` 取值、10,000 行上限、413/400/401/403/404/503、`X-Export-Rows`、明细标识列原值与账单 `'-…` 转义、路由、权限、schema、错误码、文案；未新增包、跨模块依赖或配置，`architecture.json` 与 `tests/change-rules.json` 不变，设计文档“不新增包”的边界仍成立。

### 10.2 实际验证（本沙箱，in-process）

- `gofmt -l internal/relay cmd tests` 无输出；`make format-check` exit 0；`make vet` exit 0；`go build ./...` 通过。
- `go test -race -count=1 -v` 定向：`TestConsoleSummariesExport*` 7 项（含新归属契约）与 Overview、Summaries、RequestIDQuery、Accounting、PeopleScope、Governance、AssetsMatchSources 共 14 项全部 PASS（19.998s），实录 `evidence/architecture-rework-execution21.log`。
- 契约红测：向 `accounting.go` 注入 `func feeStatus(` 标记后归属契约立即 FAIL 并指出文件与标记，恢复后重新 PASS；实录 `evidence/ownership-contract-mutation-execution21.log`。
- `make console-test`：errorcodes 112 codes、`tsc --noEmit`、Vitest 21 文件 / 106 用例全部通过（前端本轮零改动）。
- 项目浏览器：1280 / 390 / 1440 三视口 `console-editor-interruption`、`console-faults`、`console-theme`、`console-real-go-ui` 全部 passed；实录 `evidence/browser-execution21.log`。
- `python3 -I .harness/archcheck/inspect_project.py`：`status=conformant`，snapshot `ac10e6ce…`；实录 `evidence/architecture-static-execution21.log`。

### 10.3 待宿主执行 / 下游

- 本沙箱禁止本机监听，未运行 `make verify-change`；固定增量回归由自动化测试节点在宿主执行。上一轮回执 `20261202T130127Z-578483346` 对应重构前候选，不可复用。
- 架构模型评审需由代码审查节点在新候选重跑；静态规则 conformant 不证明模型项已消除。
- 独立 QA 需复核：归属契约与列/转义/上限行为未变；账单导出 `'-…` 与明细标识列原值同时成立；`X-Export-Rows` 契约与空结果提示；导出过滤口径与列表一致。
- 视觉：本轮仅后端职责归位，界面/交互未变；沿用本 Run 已产出的 `before-records-full-id-1280.png` / `after-records-full-id-1280.png`。

### 10.4 架构声明核对与边界

- 事实：`architecture.json` 将 `internal/relay/*.go` 声明为同一个 `relay` 模块（`allow: []`）；`git diff --quiet -- architecture.json` 与 `tests/change-rules.json` 均通过，执行 21 未新增 Go 包、未改模块或选测配置。报告中的 `module_responsibilities` 是内置检查；`saas_responsibilities` 场景要求“独立领域包”与当前模块声明存在张力，但不能把“必须另拆包”当作已声明事实。
- 可验证问题（字段与谓词重复）已按复用处理：`requestLedgerExportScope` 嵌入 `reportVisibility`，谓词复用 `reportVisibility.predicate()`；这是本轮修复的实质内容。
- 同一 `relay` 模块内的职责归位采用仓库既有模式（`video_store.go` + `TestVideoStorageOwnershipContract`）：`ledger_export.go` 集中导出规则/读模型，`console_reports.go` 只做适配。归属契约测试只防止第二份规则/投影，不主张以文件名建立模块隔离。
- 原证据与精确版本见 `evidence/architecture-rule-evidence-execution21.md`。若后续复审仍以“必须新建 Go 包”为结论，应依据该文件与 `architecture.json` 原文记录冲突，不再移动文件反复尝试。

## 11. 执行 24：架构审查（执行 23）复核，记录相反结论，不移动文件

- 审查回执（执行 23）：候选 `16ff0ab34593fb3563f737bf4920af76ba7219ef`，base `562c6e24`，`exit_code=10`，`static_regressions=0`、`baseline_findings=0`、`unresolved=0`、`advisories=0`、`regressions=5`、`source_unchanged=true`；报告 `harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。候选快照 `ac10e6ce…`。
- 本轮工作区与审查候选一致：静态检查返回同一快照 `ac10e6ce…` 且 `status=conformant`；7 个 `TestConsoleSummariesExport*` 全部 PASS。未改产品代码、`architecture.json` 或 `tests/change-rules.json`。
- 5 项模型 finding 的去向：0/3 要求新增 Go 包；1 反对嵌入 `reportVisibility`；2 要求把 `feeStatus` 移回 `accounting.go`；4 认为共享可见范围对象使 owner 不唯一。这些与执行 20 的 `module_responsibilities`（规则+读模型在 `accounting.go` 没有独立边界、scope 重复 `reportVisibility` 字段）以及执行 21 的对应修复（集中到 `ledger_export.go`、嵌入 `reportVisibility`）直接相反；在同一 `relay` 模块内继续移动文件无法同时满足两轮结论。
- 裁决依据：`architecture.json` 声明 `internal/relay/*.go` 同属 `relay` 模块（`allow: []`）；已批准设计（`design.md` 第 174 行）明确“不新增包……`architecture.json` 无需更新”。按用户执行 21 的补充，保留精确版本、规则与原文证据，不据报告推断新增包或再次搬移规则。
- 原证据：`evidence/architecture-review-execution23-analysis.md`（含执行 20/23 原文逐字节引用与矛盾矩阵）、`evidence/architecture-disposition-execution20.json`、`evidence/architecture-disposition-execution23.json`、`evidence/architecture-review-execution23.json`、`evidence/architecture-static-execution24.log`、`evidence/export-focused-execution24.log`。
- 行为未变：CSV 列/顺序、`fee_status`、10,000 上限、413/400/401/403/404/503、`X-Export-Rows`、明细标识列原值与账单 `'-…` 转义、路由/权限/schema/文案均沿用候选快照；固定回归执行 22 回执 `20261202T132249Z-1995827976` 对同一快照有效。
- 视觉：仅审查核对，无界面/交互变化，沿用 `before-records-full-id-1280.png` / `after-records-full-id-1280.png`。
- 下游：架构复审若维持同组结论，需要平台/用户就“是否新增领域包”作出裁决；否则固定回归与独立 QA 可对同一快照继续。
