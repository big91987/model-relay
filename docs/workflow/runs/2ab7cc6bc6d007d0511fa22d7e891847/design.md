# Issue #165 设计方案：用量页显示所选时段全部请求的费用合计

- Run：`2ab7cc6bc6d007d0511fa22d7e891847`；节点 design；执行 4；日期 2026-12-02
- 基线：`main` `774f9783903440e7bae13901cb8ee05dad7e31c5`（与 prepare 回执一致）；需求见同目录 `requirements.md`
- 结论：**Ready for Development**。只补范围级合计的服务端读模型、`usage` 响应字段、用量页汇总区与筛选表单位置；不新增页面、写接口、schema、分页协议或第二套范围/费用状态规则。AC-1～AC-6 全部落在既有 `relay` 报表/账本归属内，`architecture.json` 不变。

## 1. 方案总览与改动位置

| 层 | 文件 | 改动 | 规模 |
|---|---|---|---|
| 账本读模型 | `internal/relay/ledger_export.go` | 新增 `requestLedgerTotals(transaction, scope)`：复用 `requestLedgerExportScope`、`predicate()`、`requestFeeStatus`/`feeStatus`，在完整筛选范围上逐个请求分类并累计。这是费用状态与范围规则的唯一归属，仍是既有模块。 | ~70 行 |
| HTTP 适配器 | `internal/relay/console_reports.go` | 让 `usage` 分支用同一个 `requestLedgerExportScope` 生成谓词，并把 totals 与 `applied_time` 放进响应；筛选参数解析/去空白/时间校验沿用现有代码。 | ~30 行 |
| 用量页 | `web/src/features/usage.tsx` | `FilterForm` 移到 `AsyncBody` 外；明细上方新增汇总区（时间口径、租户/筛选、合计、状态计数、零费用、待确认提示、无数据空态）。`DataTable` 本身不改。 | 主体改动 |
| 契约文档 | `docs/engineering/console-architecture.md` | 在 §7 增加 `usage` 范围合计与 `applied_time` 响应契约，并更新账本能力归属说明。 | 局部 |
| Go 回归 | `internal/relay/console_summaries_test.go` | 新增 `TestConsoleSummariesUsageTotals...` 用例组；扩展归属契约测试。 | 新增用例 |
| React 回归 | `web/tests/usage-summary.test.tsx`（新增） | 汇总渲染、26 组翻页/搜索稳定、无数据 vs 真实零费用、待确认标注、读取失败保留筛选、租户切换清理。 | 新增 |
| 真实旅程 | `tests/browser/console.go`、`tests/browser/console.mjs` | 在隔离临时库预置一个夹具租户（26+ 分组、边界时间、三类状态、>2^53 金额），旅程走真实 Go 服务的用量页。预置只存在于测试 harness，不是产品端点。 | 新增阶段 |

明确不改：网关/计量/账本写入、`fee_status` 规则、可见范围规则、`usage/export` 的 CSV 列与 10,000 行上限、调用日志/账单页面、`architecture.json`、数据库结构、任何产品写接口或服务端分页。

## 2. 服务端读模型（AC-1、AC-2、AC-3、AC-4）

### 2.1 单一范围来源

- 把 `console_reports.go` 中 filters → SQL 的重复映射收敛到既有 `requestLedgerExportScope`：先解析并去首尾空白的 `model/key/state/request_id/from/to`，保留现有 RFC3339(Nano) 校验（失败 `400 invalid_time_filter`），再构造 `requestLedgerExportScope{reportVisibility: visibility, ...}`，用 `scope.predicate()` 得到 `where,args`。
- `requests` 列表/详情、`usage` 分组、`usage/export` 从此共用同一谓词；`usage` 的按 alias 账本子查询继续用现有的 `c.→ec.`、`r.→er.` 别名改写，不改语义。
- 权限仍由 `resolveReportVisibility` 在分支前解析；开发者诊断 Key 的 `EXISTS` 条件随之进入 totals，无需新代码。

### 2.2 `requestLedgerTotals`（放在 `ledger_export.go`）

在同一事务快照内、与分组查询并列执行（分查询，非单条 SQL，但同一 `*sql.Tx`）：

```sql
SELECT r.state, a.request_id AS admission_id, coalesce(a.running,0) AS admission_running,
       coalesce(a.pending,0) AS pending, coalesce(a.fee_reserved,0) AS fee_reserved,
       (SELECT count(*) FROM legacy_pending l WHERE l.request_id=r.id AND l.resolved=0) AS legacy_pending,
       (SELECT coalesce(sum(e.fee),0)   FROM charge_entries e WHERE e.request_id=r.id) AS fee_micro_usd,
       (SELECT coalesce(sum(e.cost),0)  FROM charge_entries e WHERE e.request_id=r.id) AS cost_micro_usd
FROM requests r LEFT JOIN key_controls c ON c.key_id=r.key_id
LEFT JOIN admissions a ON a.request_id=r.id
WHERE <scope.predicate()>
```

- 逐行调用既有 `requestFeeStatus(row)` 分类（它复用 `feeStatus`，输入别名与导出一致，`queryMaps` 的微美元字符串归一化行为完全相同），每个请求只计入一个状态；累计：
  - `requests`、`fee_micro_usd`、`cost_micro_usd`、`reserved_micro_usd`、`pending`（待确认尝试数）；
  - `confirmed_requests` / `pending_requests` / `not_charged_requests`；
  - `zero_fee_requests` = `not_charged` 行数 + `confirmed` 且该请求全部 `charge_entries.fee` 之和为 0 的行数。待确认请求不算零费用。
- 金额以 `int64` 微美元累计，输出为十进制字符串（`strconv.FormatInt`），沿用 `_micro_usd` 约定；不使用浮点、不四舍五入。追加计费（多 revision）按 `sum(charge_entries)` 计，与导出 `fee_micro_usd` 同口径。
- 不把状态分类下沉成 SQL `CASE`：那会成为第二套规则，违反 R5 与归属契约。
- 同步更新该文件顶部注释：它现在同时持有「显式范围 + 费用状态 + 导出投影 + 同范围合计读模型」，适配器只映射与序列化。

响应（`GET /admin/api/workspace/usage`，路径前缀经 `workspace/` 归一）：

```json
{
  "items": [ ... 原样 ... ],
  "totals": {
    "requests": 5,
    "fee_micro_usd": "28",
    "cost_micro_usd": "8",
    "reserved_micro_usd": "48",
    "pending": 1,
    "confirmed_requests": 2,
    "pending_requests": 2,
    "not_charged_requests": 1,
    "zero_fee_requests": 2
  },
  "applied_time": { "from": "2026-09-01T00:00:00Z", "to": "2026-09-01T23:59:59Z" },
  "currency": "USD",
  "unknown_is_not_zero": true
}
```

- `totals` 覆盖完整筛选范围，与分组、页码、表内搜索无关；`page`/`page_size` 继续被忽略（AC-2）。
- `applied_time` 回显去空白后的实际起止，空串表示未设置；页面据此显示，避免客户端与服务端对空白/边界理解不一致。
- 任一查询失败返回既有 `503 storage_unavailable`，不返回部分响应。
- `items` 形状、分组、25 项客户端分页、`usage/export` 行为全部保持不变；`usage/export` 仍由 `requestLedgerExport` 处理请求级 CSV。

### 2.3 一致性与成本

- 分组行与 totals 来自同一事务、同一 `where`：`sum(items.fee_micro_usd) == totals.fee_micro_usd`，`sum(items.requests) == totals.requests`，状态计数之和 == `totals.requests`。
- `totals` 新增一次覆盖范围内请求的扫描（每行两个 `request_id` 索引子查询）。不新增吞吐/SLA 承诺；与现有导出投影同量级。若实测退化，允许把 `fee/cost` 改成两条覆盖同 `where` 的标量 `SUM`，但状态计数仍必须逐请求复用 `feeStatus`，不得改写为 SQL 规则。

## 3. 用量页（AC-1、AC-2、AC-3、AC-6）

### 3.1 结构

```tsx
<section>
  <FilterForm />
  <AsyncBody state={state}>
    {({ values }) => (
      <>
        <div className="card" aria-label="筛选范围费用合计">
          {/* 时间口径、租户/筛选、totals 指标、待确认/零费用/无数据文案 */}
        </div>
        <DataTable columns={...原列...} values={values.items ?? values.data ?? values}
                   empty="当前筛选范围无请求" />
      </>
    )}
  </AsyncBody>
</section>
```

- `FilterForm` 移到 `AsyncBody` 外部（与 `records.tsx` 一致）：非法时间/存储失败时只替换结果区，表单仍可编辑并重试（AC-6）。
- 加载中/读取失败由 `AsyncBody` 既有语义处理：旧 totals 不留在屏幕上，迟到响应由页面挂载作用域与 `usePageData` 的 `active` 标记丢弃。
- 不引入新 CSS 类；使用既有 `.card`/`<h2>`/`<p>`，390px 自然换行，复用现有 `money()`（BigInt，6 位小数）。

### 3.2 文案（固定词表）

- 标题：`筛选范围费用合计`
- 时间口径：`时间口径：UTC，起止均包含 · 起始 {from || '未设置'} · 截止 {to || '未设置'}`（取 `applied_time`，缺失时回退 `c.filters`）。
- 范围：`租户：{租户名 | '全部租户'}`，以及非空的 `公共模型/Key ID/终态/Request ID`；未填的筛选不显示。
- 有请求：
  - `共 {requests} 条请求`
  - `已确认租户费合计 {money(fee_micro_usd)}`
  - `已确认供应商成本合计 {money(cost_micro_usd)}`
  - `保守预留（非实际费用）{money(reserved_micro_usd)}`
  - `已定稿 {confirmed_requests} · 待确认/未知 {pending_requests} · 未计费 {not_charged_requests}`
  - `其中真实零费用 {zero_fee_requests} 条`（是跨状态子集，不参与三类之和）
  - `pending_requests > 0` 时追加：`存在待确认记录：上述已确认合计不是最终总额。`
  - `pending_requests === 0 && fee_micro_usd === '0'` 时追加：`本范围已确认真实零费用。`
- `requests === 0`：只显示时间口径/范围与 `当前筛选范围无请求，无法计算合计。`，不显示 `0.000000 USD`；`DataTable` 用 `empty="当前筛选范围无请求"`。
- 计数字段缺失或 `totals` 缺失时按读取失败处理（不猜测为 0）；正常同版本部署不会出现。

### 3.3 交互边界

- 翻页/表内搜索只作用于 `DataTable` 内部状态，汇总区在任何重渲染中都读同一份 `totals`（AC-2）。
- 切换租户沿用外壳失效链：epoch 递增、中止在途请求、清空筛选/页码、页面重挂载，旧 totals 不会闪现（AC-6）。
- 导出按钮与 `usage/export` 不变；导出失败只影响导出提示，不改已加载 totals。

## 4. 验收条件映射

| 验收条件 | 设计落点 | 可观察证据 |
|---|---|---|
| AC-1 时间口径/边界/UTC | `scope.predicate()` 的 `julianday >= / <=` 不变；`applied_time` 回显去空白值；页面固定文案与起止展示 | Go：边界 ±1 秒、只填一端、带偏移等价、非法时间 400；React：无本地时区换算、起止显示；旅程：表单填 UTC 值后汇总与明细变化 |
| AC-2 全量合计/翻页稳定 | 服务端 totals 独立于分组与页码；筛选项全进入同一 `where` | Go：`sum(items) == totals`、带 `page/page_size` 不变、组合筛选；React：26 组翻页/搜索前后合计不变；旅程：下一页后合计不变 |
| AC-3 已确认/真实零/待确认可辨 | `requestFeeStatus` 单一分类；`zero_fee_requests` 定义；待确认/零费用文案 | Go：三类计数之和=请求数、零费用集合；React：文案与无数据/真实零分支；旅程：三类标签可见 |
| AC-4 账本/导出一致与精度 | totals 与导出共用谓词与 `fee_status`；金额字符串/BigInt | Go：totals == CSV 行和 == 直接 `charge_entries` 汇总；>2^53 精确；`usage/export` 直接覆盖（空/413/400/503） |
| AC-5 角色与租户隔离 | 沿用 `resolveReportVisibility`/`predicate`，totals 无独立范围 | Go：平台/租户/财务/开发者正反例；totals 不宽于明细与导出 |
| AC-6 失败与恢复 | 表单外置、`AsyncBody` 错误/重试、外壳失效链、导出独立 | Go：0 行/400/404/401/503；React：失败后表单保留并可重试、切租户清理；旅程：非法时间→修正→恢复 |

受影响共享组件/接口：`AsyncBody`、`FilterForm`、`DataTable`、`money()` 仅被组合或复用，不改行为；`usage` 响应为向后兼容的只读字段扩展；`usage/export` 契约不变；新增浏览器阶段只使用真实 Go 服务 + 隔离临时库。

## 5. 测试落点（执行与用例关联留给研发）

### 5.1 Go（`internal/relay/console_summaries_test.go`）

- `TestConsoleSummariesUsageTotalsBoundaries`（AC-1/AC-2）：用 `fixture.clock` 控制请求时间，覆盖 `to`、`from`、窗口内外 ±1s；只填一端；`2026-09-01T08:00:00+08:00` 等价；`from=not-a-time` → 400；带 `page=2&page_size=5` 时 totals 不变；`sum(items)` 与 totals 逐项相等。
- `TestConsoleSummariesUsageTotalsStatusAndReconciliation`（AC-3/AC-4）：同一范围构造已定稿、真实零、`not_charged`、`pending+reserved`、`legacy_pending`；断言语义、计数之和、零费用集合；再用同一筛选取 `usage/export` CSV，用 `csv` 求和并与 totals 及直接 `charge_entries` 汇总比对；`usage/export` 空结果/413/非法时间/存储失败直接覆盖（不改 CSV 契约）。>2^53 精度用隔离临时库预置一条 `fee_micro_usd=9007199254740993` 的已定稿记录（fixture 数据准备，不是修改用户数据）。
- `TestConsoleSummariesUsageTotalsScope`（AC-5）：平台管理员全部/选定租户、租户管理员、财务观察者、开发者已分配/未分配 Key；跨租户 404、缺租户 400、未登录 401；拒绝体不含其他租户数字。
- `TestConsoleSummariesUsageTotalsFailures`（AC-6）：0 行、非法时间、`DROP TABLE charge_entries` 后 503 JSON。
- 扩展 `TestConsoleSummariesExportOwnershipContract`：把 `func requestLedgerTotals(` 加入受保护标记，并断言 `console_reports.go` 调用它且不含 totals 的 SQL 投影，防止分类/范围规则复制。

### 5.2 React（`web/tests/usage-summary.test.tsx`）

- 汇总渲染：请求数、三项金额、三类计数、零费用、待确认提示；`money()` 精度。
- 26 个分组：翻到下一组、搜索子集、清除搜索，汇总文本不变；`共 N 条请求` 不变。
- 无数据：`totals.requests=0` 显示无请求且不出现 `0.000000 USD`；有请求且费用 0 显示真实零费用。
- 读取失败：mock 400 `invalid_time_filter`，筛选项仍在且可编辑；修正后重试恢复。
- 租户切换：外壳重挂载后 totals 不保留、请求携带新租户。

### 5.3 真实浏览器旅程（`tests/browser/console.mjs` + `tests/browser/console.go`）

- 在 `openConsoleHandler` 的测试包装层新增仅 harness 的预置动作（随机 capability 头保护），经同一隔离 temp SQLite 写入夹具租户：26+ 个 alias、边界时间、已定稿/零费用/未交费/待确认记录、一条 >2^53 金额。该动作不在 `internal/relay` 产品处理器或二进制中，不新增产品端点。
- `console.mjs` 在用量阶段前调用预置，选择夹具租户 → `用量分析`：
  - 断言顶部合计与 `共 N 条请求`；`下一组` 前后合计相同；表内搜索子集后相同。
  - 填 UTC 起止后合计变为窗口内值；只填一端；非法时间显示错误且表单保留，修正后恢复。
  - 390px 下汇总区可读、页面无横向溢出；三类状态与真实零费用文案可见。
- 旅程只经 UI/API 断言，不直接读数据库；不触碰用户配置或数据。

### 5.4 选测与门禁

- 预计命中：`core`、`go-relay`（`ledger_export.go`）、`go-relay-reports`、`node-react-components`、`browser-console-quick`、`browser-console-one-width`、`node-frontend`（`.mjs` 改动）。
- 仍以 `make verify-change` 回执为准；独立 QA 核对实际覆盖与失败/权限分支。若新增未被排除的 Relay Go 文件，按规则会触发 `go-relay` 全量。
- `architecture.json` 不新增包或跨模块依赖（全部仍在 `internal/relay`），无需修改；如后续实现把能力移出 `relay` 才需同步声明并跑 `make architecture-check`。

## 6. 设计引入的验证风险

- 适配器谓词收敛可能改变列表/详情 SQL 文本：由既有 reports 用例与 `go-relay` 全量兜底，提交前先跑 `go-relay-reports`。
- totals 的全范围扫描在超大数据集上变慢：不新增 SLA；保持单次扫描与索引子查询，必要时只改金额聚合方式，不得改分类规则。
- `applied_time` 与客户端 `c.filters` 可能不同（空白差异）：页面以响应回显为准，React 用例覆盖。
- 浏览器夹具预置若校验失败会污染其他阶段：预置放在独立租户、只在用量阶段使用，失败即该阶段失败，不影响既有断言；harness 仍是唯一写入者。
- 归属契约测试若遗漏新函数，规则可能被复制到适配器：已加入标记并在测试中钉死。

## 7. 交接研发的注意项

1. 先改 `ledger_export.go` 的 totals 能力与归属契约测试，再改 `console_reports.go` 的谓词收敛和响应拼装；保持 `usage/export` 分支原样。
2. 不要在适配器或前端复制 `feeStatus`/可见范围判断；不要在 totals 里按 alias 或当前可见分组求和。
3. `zero_fee_requests` 只统计 `not_charged` 与已定稿且全部计费明细费用和为 0 的请求，待确认不计入。
4. 页面文案使用本文 §3.2 词表；无数据不得展示 0 金额。
5. 浏览器预置只进 `tests/browser` harness，不得进入产品路由；不新增 schema、migration 或写接口。
6. 实现完成后在 `implementation.md` 记录 AC-1～AC-6 与实际用例、运行回执的对应关系。
