# Issue #163 设计：导出全筛选范围的调用明细用于财务对账

- Run：`a8f9b56a67b9bdb3eff4ddedbc2e9e99`；节点 design；执行 4；日期 2026-12-02。
- 基线：main `562c6e24f2a978a6479404e1b99c04161ca21a41`（prepare 回执）。
- 输入：同目录 `requirements.md`（AC-1～AC-8、规则 R1～R8、缺口 G1～G7）。
- 结论：**Ready for Development**。复用现有 `workspace/requests/export` 入口，只补「费用状态列、未知费用口径、空结果/失败反馈、导出查询性能与验证证据」；不改路由、筛选语义、权限模型、账本写入、数据库 schema 或账单导出格式。`architecture.json` 与 `tests/change-rules.json` 无需更新。
- 责任边界：本节点只给出改动位置、列/状态契约、失败处理与验证落点；实现、用例编写、`make verify-change`、架构审查与独立 QA 由后续节点完成。本文件不声明任何 AC 通过。

## 1. 目标与不变量

目标（对应 AC-1～AC-8）：

1. 导出始终是「当前筛选范围内的全部匹配行」，与页码无关，最多 10,000 行；超过上限整体拒绝。
2. 每行可追溯请求 ID、时间、租户、安全 Key ID、公共模型别名、状态、原始用量、账本已确认用量、账期、待确认与费用状态。
3. 未知费用不再被数字 0 或部分和冒充：以稳定字段 `fee_status=confirmed|pending|not_charged` 显式表达；金额列沿用现有名称，明确为「账本已确认金额」。
4. 空结果、超上限、非法筛选、未登录/越权、存储与网络失败给出可理解的中文反馈；失败不产生 CSV/部分文件。
5. 导出查询在 10,000 行内不做逐行 N+1；CSV 生成保持防公式注入且不含秘密。

必须保持不变（AC-8 / 需求第 6 节）：

- 路由 `GET /admin/api/workspace/requests/export`、页面按钮「导出筛选」、下载文件名 `relay-export.csv`、10,000 行上限。
- 筛选条件构造：`model=r.alias`、`key=r.key_id`、`state`、`request_id` 精确等值、`from/to` RFC3339 闭区间、粘贴值去首尾空白、AND 组合；导出与列表同源（R1）。
- `reportScope` 的平台/租户/开发者范围与 400/404 语义。
- 列表分页（默认 25）、详情、请求 ID 查询、已确认 Token 列、账单/账本导出（含合法负数调整）。
- 账本 `charge_entries`、`admissions.pending/fee_reserved`、`legacy_pending` 的写入与核对语义；导出只读。

## 2. 基线核对结论（复用，不重写）

| 能力 | 现状 | 本次处理 |
| --- | --- | --- |
| 入口与筛选 | `console_reports.go:11-73` 共用 `reportScope` 与筛选构造；导出忽略页码 | 复用，不改 |
| 全量/上限 | `:160-167` 先 `count(*)`，>10000 返回 413 与 `export_requires_narrower_filter`，不写 CSV | 复用；补「无部分文件」证明 |
| 字段 | `:169,179` 19 列，含 `key_id`、账本金额、`pending`、`fee_reserved`、`legacy_pending` | 保留并追加 `fee_status` |
| 未知用量 | 原始 `prompt/completion/total` 为 NULL 时 CSV 输出空白；`confirmed_*` 为账本汇总 | 保留；补「空 vs 真实 0」断言 |
| 金额口径 | `charge_entries` 整数微美元汇总，`coalesce(...,0)` 使无分录行为 0 | 保留；由 `fee_status` 标明是否定稿 |
| CSV 安全 | `console_collection.go:95-122` 危险前缀加 `'`，金额负数不转义 | 复用；补敌对值与哨兵秘密证明 |
| 权限 | `console_collection.go:38-56` 平台/租户/开发者范围 | 复用；补导出正反矩阵 |
| 空结果 | 0 行仍返回仅表头 CSV，页面无提示 | **改**：响应头标记 0 行，前端不下载并提示 |
| 失败反馈 | `web/src/shared/api.ts:122-128` 所有非 2xx 只抛一句笼统提示，未解析错误码 | **改**：解析 JSON 错误码、接入中文词典与 401/403 处理 |
| 性能 | `addConfirmedTokens`（`:189-198`）对每行再查一次 | **改**：导出改为单条查询内聚合，移除导出路径 N+1 |

## 3. 目标设计

### 3.1 导出契约（目标状态）

- 路由、方法与权限不变；成功响应 `text/csv; charset=utf-8`，附件名 `relay-export.csv`。
- 成功响应新增头 `X-Export-Rows: <int>`：本次筛选匹配并写入的数据行数（不含表头），与 `count(*)` 同事务快照一致。0 表示空结果；仅 200 响应携带。
- CSV 列顺序：现有 19 列不变，末尾追加 `fee_status`：

```
id,time,tenant_id,key_id,alias,state,error_code,duration_ms,
prompt_tokens,completion_tokens,total_tokens,
confirmed_input_tokens,confirmed_output_tokens,
period,pending,fee_reserved,cost_micro_usd,fee_micro_usd,legacy_pending,
fee_status
```

- 金额列命名决策（D2）：**保留 `cost_micro_usd` / `fee_micro_usd`**，语义固定为「该请求 `charge_entries` 成本/费用的精确整数微美元汇总（已确认部分）」。不改为 `confirmed_*`，避免破坏既有导出契约（AC-8）；「是否可作为实际总费用」由 `fee_status` 表达。`fee_reserved` 明确为保守预留，不是实际费用。
- 不新增 `currency`、`tokens_reserved` 等辅助列（需求 §8 允许不补）。

### 3.2 `fee_status` 推导（D1）

取值稳定为 `confirmed` / `pending` / `not_charged`。在导出事务内取 `requests.state`、是否存在受理记录、`admissions.running`、`admissions.pending`、未核对 `legacy_pending` 计数、`fee_reserved`，再按以下优先级在 Go 内计算（一次内存遍历，不额外查库）：

| 优先级 | 条件 | `fee_status` | 含义 |
| --- | --- | --- | --- |
| 1 | 存在 `legacy_pending.resolved=0` 记录 | `pending` | 历史用量未核对，金额未定稿 |
| 2 | 无受理记录且 `state='rejected'` | `not_charged` | 拒绝且无受理/派发，实际费用 0，用量不适用 |
| 3 | 无受理记录（非 rejected 终态，如崩溃恢复的可计费终态） | `pending` | 缺少受理/结算证据，保守视为未定稿 |
| 4 | 存在受理记录，且 `state='started'` 或 `running=1` | `pending` | 在途/未完成，金额未定稿 |
| 5 | 存在受理记录，且 `pending>0` 或 `fee_reserved>0` | `pending` | 部分用量未知，仍有待确认/预留 |
| 6 | 其余（终态、有受理、未运行、无待确认、无历史待核对） | `confirmed` | 金额为最终实际值 |

说明：

- 优先级 1 高于 2：被历史迁移标记为未核对的拒绝/失败请求不能因「无受理」被误报为 `not_charged`。
- 拒绝请求若存在受理记录且已结算（`running=0,pending=0,legacy=0,fee_reserved=0`）判为 `confirmed`、金额 0；AC-3 只约束「`not_charged` 只用于拒绝且无派发」，不要求所有拒绝行都必须是 `not_charged`。
- `confirmed` 不要求存在费用分录；无分录的已结算请求就是「实际费用 0」。
- 部分未知示例（既有夹具）：一次尝试未知时 `fee_status=pending`、`confirmed` 费用 14、成本 44、`pending=1`；核对补齐后 `pending=0` 且金额按追加差额精确变化，状态转 `confirmed`。
- 推导封装为纯函数（建议 `feeStatus(state string, admission bool, running, pending, legacyPending, feeReserved int64) string`），便于表驱动测试；`state='started'` 与 `running` 双条件覆盖在途与恢复窗口。

### 3.3 用量与金额口径

- 原始 `prompt_tokens` / `completion_tokens` / `total_tokens`：NULL → CSV 空白；上游真实返回 0 → `0`。沿用现有 `queryMaps` + `writeCSV` 行为，只补测试。
- `confirmed_input_tokens` / `confirmed_output_tokens`：`charge_entries` 的 `sum(input_tokens)` / `sum(output_tokens)`，无分录为 `0`；未知部分由 `pending` / `legacy_pending` / `fee_status=pending` 表达。
- `cost_micro_usd` / `fee_micro_usd`：整数微美元直加，不用浮点、不做展示四舍五入；与账本 `charge_entries` 逐请求相等。
- 历史缺失的 `tenant_id` / `key_id` / `alias` 保持空白，不补造。

### 3.4 服务端改动（`internal/relay/console_reports.go`，必要时 `console_collection.go`）

导出分支使用独立查询（列表查询保持原样，降低相邻行为风险）：

```sql
SELECT r.id,r.time,c.tenant_id,r.key_id,r.alias,r.state,r.error_code,r.duration_ms,
       r.prompt_tokens,r.completion_tokens,r.total_tokens,
       a.period,a.pending,a.fee_reserved,
       (SELECT coalesce(sum(e.input_tokens),0)  FROM charge_entries e WHERE e.request_id=r.id) AS confirmed_input_tokens,
       (SELECT coalesce(sum(e.output_tokens),0) FROM charge_entries e WHERE e.request_id=r.id) AS confirmed_output_tokens,
       (SELECT coalesce(sum(e.cost),0) FROM charge_entries e WHERE e.request_id=r.id) AS cost_micro_usd,
       (SELECT coalesce(sum(e.fee),0)  FROM charge_entries e WHERE e.request_id=r.id) AS fee_micro_usd,
       (SELECT count(*) FROM legacy_pending l WHERE l.request_id=r.id AND l.resolved=0) AS legacy_pending,
       a.request_id AS admission_id,
       coalesce(a.running,0) AS admission_running
<base> ORDER BY r.time DESC,r.id DESC LIMIT 10000 OFFSET 0
```

- 复用已构造的 `where`/`args` 与 `base`；`count(*)` 与本次 SELECT 在同一只读事务内，保证 `X-Export-Rows` 与行集一致。
- 性能（D5）：删除导出路径的 `addConfirmedTokens` 逐行查询；4 个相关子查询均命中索引（`charge_entries` 的 `UNIQUE(request_id,ordinal,revision)` 前缀、`legacy_pending` 主键、`admissions` 主键），10,000 行内为有限次索引查找。列表路径（25 行）与详情路径保持现有实现。
- 取数后遍历一次计算 `fee_status`；`admission_id` / `admission_running` 仅作为推导输入，不在 CSV 列中输出。
- 注意 `queryMaps` 会把 `fee_reserved` 等金额列格式化为字符串，而 `pending`/`running`/`legacy_pending` 为 `int64`；`feeStatus` 调用前按 map 实际类型做显式转换，避免字符串比较误判。
- 列追加在末尾，保持既有列位置。

### 3.5 CSV 生成与空结果（D3 / D4）

- `writeCSV` 改为：先在内存 `csv.Writer` 生成完整内容并检查 `Writer.Error()`，成功后一次性写入响应；编码失败返回 503 `storage_unavailable`，不产生「表头 + JSON」或截断内容。`console_reports.go` 与 `billing.go` 共用该函数，账单导出口径不变。
- 新增带响应头的包装（如 `writeCSVWithMetadata(writer, columns, values, map[string]string{"X-Export-Rows": ...})`），仅调用日志导出传入；账单导出不携带该头。
- 0 行仍返回 200 + 仅表头 CSV（满足 AC-6 的服务端断言），同时 `X-Export-Rows: 0`；前端据此不生成下载。
- 413 / 400 / 401 / 403 / 404 / 503 仍为 JSON 错误；因为全部查询与 CSV 生成在写响应前完成，失败不会留下 CSV 或部分文件（`adminResponse` 亦整体缓冲）。

### 3.6 前端改动（`web/src/shared/api.ts`、`web/src/features/editors.tsx`、`web/src/features/records.tsx`）

统一下载路径（D6）：

- `ApiClient` 内部抽出一个私有「取文件响应」方法：捕获网络异常并转换为中文失败提示（`下载失败，请检查网络连接后重试`）；保留 epoch + 当前用户校验；非 2xx 时读取 JSON 体、取 `error.code`，按既有规则触发 `onUnauthorized()`（401）/`onForbidden()`（403），抛 `ConsoleError(code, status)` 复用 `error-codes.ts` 中文映射。
- `download(path): Promise<Blob>` 签名与行为保留（视频产物、账单导出继续使用）。
- 新增 `downloadReport(path): Promise<{blob: Blob; rows: number | null}>`：读取 `X-Export-Rows`，缺失或非数字时为 `null`（兼容账单导出与旧服务端）。
- `exportData` 改用 `downloadReport`：`rows === 0` 时提示「当前筛选条件下无匹配记录，未导出数据」且不创建/点击下载；`rows === null` 或 `>0` 时按原方式下载。错误分支忽略 `StaleScopeError`，其余直接展示中文消息。已应用筛选不因失败被清空（现有行为）。
- 调用日志页在现有 Token 说明旁补充一句列语义：「CSV 的 cost_micro_usd / fee_micro_usd 为账本已确认金额（整数微美元）；fee_status=pending 时费用未定稿，fee_reserved 为保守预留。」作为需求 §8「在说明中明确已确认口径」的落点。

### 3.7 失败处理矩阵（AC-7）

| 触发 | 服务端 | 前端可观察结果 |
| --- | --- | --- |
| 匹配 >10,000 | 413 `export_requires_narrower_filter`，无 CSV | 「数据过多，请缩小筛选范围后再导出」；筛选保留，缩小后可再导出 |
| 非法 `from`/`to` | 400 `invalid_time_filter`，无 CSV | 「时间筛选无效」；筛选值保留可修改 |
| 未登录 | 401 `unauthorized` | 走既有会话失效处理 |
| 越权/缺少租户 | 403 / 400 `scope_unavailable` | 既有权限处理或中文范围提示 |
| 跨租户 | 404 `scope_unavailable` | 「当前范围不可用」；不含他人数据 |
| 存储失败 | 503 `storage_unavailable` | 「存储暂时不可用，请稍后重试」 |
| 网络失败/中断 | 无响应 | 「下载失败，请检查网络连接后重试」 |
| 0 匹配 | 200 仅表头 + `X-Export-Rows: 0` | 「当前筛选条件下无匹配记录，未导出数据」，不下载文件 |

任何失败都不产生空/截断 CSV 冒充成功。

## 4. 共享组件与兼容影响

| 共享件 | 使用方 | 本次约束 |
| --- | --- | --- |
| `writeCSV` | 调用日志导出、账单导出 | 追加缓冲与错误检查；列与转义规则不变；账单导出不加 `X-Export-Rows` |
| `reportScope` / 筛选构造 | 列表、详情、用量分析、导出 | 不改语义 |
| `ApiClient.download` | 视频产物、账单导出 | 签名不变；错误提示改为中文映射（改善，不改变成功路径） |
| `error-codes.ts` | 全控制台 | 不新增错误码；若研发引入新码必须同步词典并由 `tests/errorcodes` 校验 |
| `records.tsx` 导出按钮 | 调用日志页 | 继续携带 `c.filters`，不新增页面或格式 |

## 5. 验证设计（按 AC 原编号）

正式回归由自动化节点运行 `make verify-change`；独立 QA 对照实际覆盖。新增用例放入现有分组，避免新建模块。为让导出用例落在现有 `go-relay-reports` 选测组，建议新增 Go 测试函数使用 `TestConsoleSummariesExport…` 前缀并放入 `internal/relay/console_summaries_test.go`（该文件已在 `relay-reports` 规则内）；若另建 `internal/relay/console_export_test.go`，仍属 `internal/relay/*_test.go`，会额外选中 `go-relay` 整包，属可接受的更宽验证。前端用例放 `web/tests/`。

| AC（原文要点） | 必须断言 | 建议落点 |
| --- | --- | --- |
| AC-1 全量与页面筛选一致 | 26+ 条、第 2 页/传 `page`/`page_size` 仍导出全部；CSV 行数 = 列表 `total`，请求 ID 集合 = 逐页并集；顺序 `time DESC,id DESC`；精确 ID、空白裁剪、时间闭区间；非法时间 400 无 CSV | `TestConsoleSummariesExportFullRange*`（Go HTTP 集成，含列表逐页对照）；现有 React 筛选保留用例补「导出 URL 不带 page」 |
| AC-2 请求/时间/模型/Key 可追溯 | 各列与列表/详情一致；时间保持 RFC3339 原值；`key_id` 轮换前后不变；历史空值保持空白；不含 hint/密钥 | 同文件 Go CSV 断言（含 key 轮换） |
| AC-3 用量与费用状态 | 未知原始用量空白、真实 0 为 `0`；`pending=1` 行 `fee_status=pending`、费用 14/成本 44；核对后 `pending=0`、状态 `confirmed`、金额精确变化；在途、无受理、未核对历史、真实 0 的三种状态；整数微美元 | `TestConsoleSummariesExportFeeStatus*` + `feeStatus` 表驱动单测；可复用现有 pending 场景 |
| AC-4 防注入且不含秘密 | `= + - @ Tab CR` 前缀中和；别名 `-A1` 可读非公式；负数金额原值；哨兵密钥/hint/凭据/提示词不出现；`text/csv` 附件 | `writeCSV` 单测 + 真实 HTTP 导出全文断言 |
| AC-5 角色与租户隔离 | 平台全量/指定租户；租户管理员/财务仅本租户；开发者仅已分配 Key；跨租户 404、缺租户 400、未登录 401；拒绝为 JSON 且无他人行 | `TestConsoleSummariesExportScope*`（复用现有角色夹具） |
| AC-6 空结果反馈 | Go：200、仅表头、`X-Export-Rows: 0`；前端：提示文案、无下载、无伪造行、筛选保留 | Go 断言 + 新 React 用例（mock `X-Export-Rows: 0`） |
| AC-7 大范围与失败反馈 | >10000 → 413 且无 CSV；400/401/403/404/503 中文映射；网络失败提示；失败后筛选保留并可重试 | Go 边界/故障用例 + React 下载错误映射用例（413/400/401/403/503/网络） |
| AC-8 复用入口与相邻行为 | 原按钮/路由；列表、详情、请求 ID 查询、已确认 Token、账单导出（负数）回归；`relay-export.csv` | 既有套件 + `make verify-change` 选中的 `go-relay-reports`、`node-react-components`、`browser-console-quick` |

补充：

- 大范围/多行夹具在隔离临时目录与临时端口内构造，不修改用户数据。
- 真实服务浏览器旅程（`tests/browser/journeys.mjs` 的 J06/J07 导出断言）继续通过；可按需在其中断言新增 `fee_status` 列（该文件变更会选中 `browser-console-quick` 与 `node-frontend`，不新增模块）。
- 架构：改动都在既有 `relay` / `console-shared` / `console-features` 模块内，不新增包或跨模块依赖，`architecture.json` 无需更新；架构审查节点仍独立核对。
- 证据脱敏：测试只使用受控上游与哨兵字符串，不写本机路径、真实密钥或用户数据。

## 6. 实施顺序与风险

建议顺序：

1. Go：导出独立查询（含聚合列与 `admission_id`/`admission_running`）+ `feeStatus` 纯函数 + 列追加 + `X-Export-Rows`；`writeCSV` 缓冲化/错误处理。
2. 前端：`ApiClient` 统一下载响应处理与 `downloadReport`；`exportData` 空结果与错误提示；records 页列语义说明。
3. 测试：`console_summaries_test.go` 扩展 AC-1～AC-7；`web/tests/` 补 AC-6/AC-7；跑 `make verify-change`。

风险与缓解：

- **状态误判**：优先级顺序（历史待核对 > 拒绝无受理 > 无受理终态 > 在途 > 待确认/预留 > confirmed）用表驱动单测固定，避免把未定稿金额标成 confirmed。
- **性能**：导出单查询 + 相关子查询，不逐行查库；10,000 行上限本身即压力上界。若实测慢，仍不得改成逐行查询或静默截断。
- **失败残留**：JSON 错误在写 CSV 前返回，CSV 先完整生成再写响应。
- **兼容**：列表/详情/账单导出不改 SQL 与列；`download` 签名不变；空结果仅对带 `X-Export-Rows` 的响应生效。

无阻塞用户的问题；需求已确认的默认（10,000 上限、公共模型别名、未知用量空白、整数微美元）继续沿用。
