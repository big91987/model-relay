# Issue #167 设计方案：用量页按稳定模型标识展示所选时段费用明细

- Run：`21d8c2031f5a206e3772bd6c545480d9`；节点 design；执行 4；日期 2026-12-02
- 基线：`main` `57cf53f1dda6421146aefa717009503946ae8f48`（prepare 回执一致）；需求见同目录 `requirements.md`
- 结论：**Ready for Development**。复用既有「用量分析」页、范围合计、`feeStatus`、可见范围谓词、25 项客户端分页与 CSV 导出；只补稳定模型身份、受理时快照、按稳定标识的单一分组读模型和组级状态字段。涉及一次 schema 6→7 迁移（新增模型标识与请求快照列，一次性回溯既有请求），同步 CLI/备份契约与 `docs/engineering/sqlite-lifecycle.md`。AC-1～AC-6 仍全部落在既有 `relay` 模块内，`architecture.json` 不变。

## 1. 方案总览与改动位置

| 层 | 文件 | 改动 | 规模 |
|---|---|---|---|
| 存储迁移 | `internal/relay/model_identity_schema.go`（新增，仍在 `relay` 包） | schema 7：重建 `models` 表加入 `model_id`、`display_name`；给 `requests` 加 `model_id`、`model_display_name`；一次性、幂等回溯既有请求；迁移计数守恒与结构校验。 | 新增 ~120 行 |
| 启动/升级 | `internal/relay/store.go`、`internal/relay/upgrade.go`、`internal/relay/backup.go` | `InitConsole`/`UpgradeConsole`/`serve` 目标 schema 7；升级链 6→7；备份/恢复接受 schema 7；`validateStorage` 覆盖新列。 | 局部 |
| 受理快照 | `internal/relay/store.go`（`Store.Start`） | schema ≥7 时在写入请求的同一条 INSERT 中按 `alias` 解析并快照 `model_id` 与当时的 `display_name`。 | ~10 行 |
| 分组读模型 | `internal/relay/ledger_export.go` | 用一次逐请求扫描替代按 `r.alias` 的相关子查询分组；同一批行同时累计组指标与范围合计，按 `model_id` 归组，产出名称历史、模型状态、组级状态计数和未知身份汇总；累计后做逐项对账。 | 主体改动 |
| HTTP 适配器 | `internal/relay/console_reports.go` | `usage` 分支原样调用 `requestLedgerUsage`，响应追加 `unknown_identity`；不新增 SQL/分类。 | ~5 行 |
| 用量页 | `web/src/features/usage.tsx` | 汇总区增加「模型身份未知」说明；明细列展示当前/历史名称、稳定标识、模型状态、组级状态计数；待确认组标注金额非最终。`DataTable`/`money()` 行为不变。 | 主体改动 |
| 契约文档 | `docs/engineering/console-architecture.md` §7.2、`docs/engineering/sqlite-lifecycle.md` | 记录 `usage` 响应新增字段与 schema 7 语义。 | 局部 |
| Go 回归 | `internal/relay/console_summaries_test.go`、迁移/配置测试 | 新增用例覆盖 AC-1～AC-5；更新 schema 7 期望与夹具快照；扩展归属契约测试。 | 新增/调整 |
| React 回归 | `web/tests/usage-summary.test.tsx`（扩展） | 分组渲染、同名区分、名称历史、未知组、状态计数、待确认标注、翻页/搜索金额不变。 | 新增用例 |
| 真实旅程 | `tests/browser/console.go`、`tests/browser/console.mjs` | 扩展仅 harness 的用量夹具（稳定标识、双历史名称、同名不同标识、停用、记录缺失、身份未知、>2^53），旅程走真实 Go 服务断言。 | 新增阶段内容 |

明确不改：网关/计量/账本写入、`feeStatus` 规则、可见范围规则、`usage/export` 的 CSV 列与 10,000 行上限、调用日志/账单页面、模型改名/删除入口、服务端分页协议、`architecture.json` 的模块边界。

## 2. 目标设计

### 2.1 身份模型：三个概念分开

| 概念 | 载体 | 语义 |
|---|---|---|
| 稳定模型标识 | `models.model_id`（`mdl_` + 24 位小写十六进制） | 安装内唯一、不可变、不复用；账本分组的唯一键；与显示名/别名/路由/价格解耦。 |
| 显示名 | `models.display_name` | 人读标签；空串表示等同当前公共别名；可变化（本 Issue 不提供改名入口，受控数据构造历史）。 |
| 公共模型别名 | `models.alias`（既有主键） | 路由、授权、价格和 `model` 筛选的稳定公共键；本项继续作为 `r.alias` 精确等值筛选依据，不改成按 `model_id` 查询。 |

请求记录新增两列，均为受理时快照：`requests.model_id`、`requests.model_display_name`。归属只由快照决定，读取时不按当前 `models.alias`、当前路由或当前价格重新推断。历史名称来自同一 `model_id` 下不同 `model_display_name` 的去重集合；请求时别名来自 `r.alias` 的去重集合，用于把 CSV 的 `alias` 对回分组。

模型状态取值（`model_status`，外部稳定契约）：

- `active`：`models` 行存在且 `enabled=1`。
- `disabled`：`models` 行存在且 `enabled=0`（既有停用语义，文案「已停用」）。
- `missing`：请求快照有 `model_id`，但 `models` 行不存在（删除/记录缺失），金额仍归组。
- `unknown`：请求快照没有 `model_id`（历史无法确定身份），显式未知组。

`model_id` 生成规则：SQLite 列默认表达式 `'mdl_'||lower(hex(randomblob(12)))`，在创建/导入/迁移复制行时求值；不依赖别名、顺序值或时间，删除后新模型获得新值。`UNIQUE` 约束保证安装内唯一，`NOT NULL` 保证每个当前模型都有身份。选择数据库默认表达式而不是 Go 侧逐行生成，是因为迁移中的 `INSERT ... SELECT`、产品创建和导入、测试夹具都自动获得标识，只有这一个生成点；碰撞由唯一约束兜底，冲突时迁移安全失败。

### 2.2 受理时快照（AC-2、AC-3 的写入侧）

`Store.Start` 在 schema ≥7 时把解析放进同一条 INSERT，保证快照与请求行原子形成：

```sql
INSERT INTO requests(id,time,key_id,alias,model,stream,revision,state,error_code,
                     evidence_version,config_revision,model_revision,
                     model_id,model_display_name)
VALUES(?,?,?,?,?,?,?,'started','',2,?,?,
       (SELECT m.model_id FROM models m WHERE m.alias=?),
       (SELECT CASE WHEN m.display_name='' THEN m.alias ELSE m.display_name END
          FROM models m WHERE m.alias=?))
```

`alias` 为空或模型不存在时两个子查询为 NULL，即「身份未确定」；不伪造标识。后续改名/停用/删除不更新已写请求行。`Finish`、账本写入、代理路由和拒绝路径不变。schema <7 的旧 INSERT 分支保留，供显式旧版本测试使用。

### 2.3 单一分组读模型（AC-1、AC-3、AC-4 与 R7 一致性）

`requestLedgerUsage(transaction, scope)` 改为一次逐请求扫描，在同一事务快照、同一 `scope.predicate()` 下同时累计组指标和范围合计：

```sql
SELECT r.id, r.time, r.model_id, r.alias, r.model_display_name,
       (SELECT coalesce(sum(e.input_tokens),0)  FROM charge_entries e WHERE e.request_id=r.id) AS confirmed_input_tokens,
       (SELECT coalesce(sum(e.output_tokens),0) FROM charge_entries e WHERE e.request_id=r.id) AS confirmed_output_tokens,
       m.alias AS current_alias, m.display_name AS current_display_name, m.enabled AS model_enabled,
       <既有 requestLedgerSettlementProjection>
FROM requests r
LEFT JOIN key_controls c ON c.key_id=r.key_id
LEFT JOIN admissions a ON a.request_id=r.id
LEFT JOIN models m ON m.model_id=r.model_id
WHERE <scope.predicate()>
ORDER BY r.time, r.id
```

- `requestLedgerSettlementProjection` 与合计/导出共用，不复制；每一行只调用一次既有 `feeStatus`（通过 `requestLedgerTotalsResult.accumulate`）计入所属组与全局合计，因此状态分类和金额口径不新增第二套规则。
- 组键为 `r.model_id`；空/ NULL 统一落入一个显式未知组。组的金额来自该组每一条请求的 `charge_entries` 汇总（`request_id` 关联），不再按别名 join，天然避免多历史名称或 NULL 别名造成的重复/漏计。
- 组内累计字段：`requests`、`pending`（待确认尝试数）、`reserved_micro_usd`、`fee_micro_usd`、`cost_micro_usd`、`confirmed_input_tokens`、`confirmed_output_tokens`、`confirmed_requests`、`pending_requests`、`not_charged_requests`、`zero_fee_requests`。`zero_fee_requests` 沿用合计定义：`not_charged` 加已定稿且费用和为 0；待确认不算真实零费用。
- 名称：每个组收集去重的请求时显示名（`model_display_name`，空则回退 `r.alias`）与去重的请求时别名（`r.alias`）。当前展示名优先取 `models` 行（`display_name` 空回退 `alias`）；`missing` 用最近一条请求的显示名并标注缺失；`unknown` 固定展示「模型身份未知」。同时返回 `names`（显示名历史）与 `aliases`（请求时别名历史），使 CSV 的 `alias` 可映射回稳定标识。
- 排序：已知组按 `display_name`（不区分大小写）再按 `model_id` 升序；未知组固定最后。排序只影响展示顺序，不影响任何金额或计数。
- 一致性：组构建完成后，把所有组的 `requests / fee / cost / reserved / pending / 三类状态计数 / zero_fee_requests` 与同一次扫描得到的 `requestLedgerTotalsResult` 逐项比较；不相等则返回错误，适配器按既有 `503 storage_unavailable` 呈现，不发布部分分组。
- 未知组始终存在（无未知请求时计数为 0），其汇总作为响应级 `unknown_identity`（复用 totals 的字段集合与字符串金额格式），页面据此显示「模型身份未知」说明，不受 25 项分页影响。
- 金额继续在 Go 内以 `int64` 微美元累计并输出十进制字符串；超过 2^53 精确。计数为整数。

`requestLedgerFrom` 拆成「FROM/JOIN 片段」+ 调用处追加 `WHERE`，让 usage 查询能在同一 join 边界上追加 `LEFT JOIN models`；合计与导出语义不变。所有新读模型与分组规则仍只放在 `ledger_export.go`，并把它加入归属契约测试的受保护标记，防止适配器或前端复制范围/费用规则。

### 2.4 `usage` 响应契约（向后兼容扩展）

`GET /admin/api/usage`（`workspace/usage` 归一后同路由）保留既有字段，新增：

```json
{
  "items": [{
    "alias": "current-name",
    "model_id": "mdl_1a2b3c4d5e6f7a8b9c0d1e2f",
    "display_name": "当前名称",
    "model_status": "active|disabled|missing|unknown",
    "names": ["legacy-name", "current-name"],
    "aliases": ["legacy-name", "current-name"],
    "requests": 3,
    "pending": 1,
    "reserved_micro_usd": "48",
    "fee_micro_usd": "28",
    "cost_micro_usd": "8",
    "confirmed_input_tokens": 10,
    "confirmed_output_tokens": 20,
    "confirmed_requests": 1,
    "pending_requests": 1,
    "not_charged_requests": 1,
    "zero_fee_requests": 2
  }],
  "totals": { "…既有字段不变…" },
  "unknown_identity": { "requests": 2, "fee_micro_usd": "14", "cost_micro_usd": "3",
                        "reserved_micro_usd": "0", "pending": 0,
                        "confirmed_requests": 1, "pending_requests": 0,
                        "not_charged_requests": 1, "zero_fee_requests": 1 },
  "applied_time": { "from": "", "to": "" },
  "currency": "USD",
  "unknown_is_not_zero": true
}
```

- `alias` 保留：已知组为当前公共别名；缺失/未知组为最近一条请求的别名（可能为空串）。它只是兼容字段，跨名称的权威历史看 `aliases`。
- 金额仍为 `_micro_usd` 十进制字符串；`confirmed_*_tokens` 沿用既有整数形态。`items` 仍是完整分组列表（无服务端分页），25 项分页/表内搜索继续由 `DataTable` 客户端完成。
- `totals`、`page`、`page_size`、导出行为完全不变；`model` 筛选仍是请求时别名精确等值。

### 2.5 用量页（AC-1、AC-2、AC-3、AC-4、AC-5）

- 汇总卡保留既有文案与顺序，在待确认提示之后追加（仅当 `unknown_identity.requests > 0`）：
  `模型身份未知：{n} 条请求，已确认租户费 {money(fee_micro_usd)}（已计入上方合计）`。
- 表格列（在既有列基础上扩展，390px 由既有 `.table-wrap` 横向滚动，不产生页面级横向溢出）：
  - 模型：`display_name`；副行显示状态文案（`启用中/已停用/记录缺失（已删除）/模型身份未知`）与名称历史（去重后排除当前名，文本「历史名称：…」）。缺字段时回退 `alias`，兼容旧夹具。
  - 稳定标识：`TechnicalValue(model_id)`，完整值可横向滚动/聚焦读取；未知组显示 `—`。
  - 请求、已确认输入Tokens、已确认输出Tokens、已确认租户费、已确认供应商成本、待确认尝试、保守预留。
  - 已定稿、待确认/未知、未计费、真实零费用（组级状态计数）。
- 待确认组：`pending_requests > 0` 时在已确认租户费单元格追加「（非最终，含待确认）」。
- 同名不同模型：两行 `display_name` 可相同，靠「稳定标识」列与各自状态区分。
- 未知组固定排最后；汇总卡的未知说明保证它在翻页之外仍可见。空范围仍显示「当前筛选范围无请求」且不出现 0 金额；读取失败仍由 `AsyncBody` 展示、筛选表单保留可编辑。
- 翻组、表内搜索（`DataTable` 对整行 JSON 搜索，天然命中 `display_name/names/aliases/model_id`）、排序均只改可见行；金额与计数全部来自服务端。
- 不新增 CSS 类；`TechnicalValue`、`DataTable`、`money()`、`AsyncBody` 全部复用，不改共享行为。

## 3. 迁移与兼容（schema 6→7）

### 3.1 schema 7 结构

```sql
-- models 按既有「新建同形表→复制→删旧→改名」十二步重建；外键在事务外关闭、提交后恢复。
CREATE TABLE models_identity_upgrade(
  alias TEXT PRIMARY KEY,
  enabled INTEGER NOT NULL CHECK(enabled IN(0,1)),
  revision INTEGER NOT NULL,
  legacy_remote_model TEXT,
  kind TEXT NOT NULL DEFAULT 'chat' CHECK(kind IN('chat','embeddings','video')),
  model_id TEXT NOT NULL UNIQUE DEFAULT ('mdl_'||lower(hex(randomblob(12)))),
  display_name TEXT NOT NULL DEFAULT ''
);
INSERT INTO models_identity_upgrade(alias,enabled,revision,legacy_remote_model,kind)
  SELECT alias,enabled,revision,legacy_remote_model,kind FROM models;
DROP TABLE models;
ALTER TABLE models_identity_upgrade RENAME TO models;
UPDATE models SET display_name=alias WHERE display_name='';

ALTER TABLE requests ADD COLUMN model_id TEXT;
ALTER TABLE requests ADD COLUMN model_display_name TEXT;
```

- `configurationSchema` 保持 schema 1→2 的原样（位置插入仍成立）；schema 7 只在此基础上重建，沿用 schema 6 的 FK-off 重建模式。
- 重建前后对 `models` 及全部现存子表（`route_candidates`、`tenant_model_grants`、`key_model_grants`、`model_bounds`、`prices`、`model_favorites`、`model_route_policies`、`video_tasks`）计数守恒；提交后恢复 `PRAGMA foreign_keys=ON` 并跑 `foreign_key_check`/`integrity_check`。
- 迁移先把既有来源备份到 `--output`（现有 `backupLockedAt`），全程单事务；失败回滚并保留源数据与备份。

### 3.2 既有请求的一次性回溯

```sql
UPDATE requests
   SET model_id=(SELECT m.model_id FROM models m WHERE m.alias=requests.alias),
       model_display_name=requests.alias
 WHERE (model_id IS NULL OR model_id='')
   AND alias IS NOT NULL AND alias<>''
   AND EXISTS(SELECT 1 FROM models m WHERE m.alias=requests.alias);
```

- 仅在 `models.alias` 精确存在且唯一时回溯（别名是主键）；这是需求允许的一次性、可证明唯一、幂等迁移，不在每次读取时按当前名称推断。
- 别名为空/NULL、或模型记录已不存在的历史行保持无 `model_id`，进入显式未知组，不猜测、不丢弃；金额仍计入合计。
- 升级前已删除的模型无法由 alias 证明历史归属，故成为未知组；升级后创建并删除的模型保留请求快照，归入 `missing` 组。两者都可解释且不改变账本。

### 3.3 版本、CLI 与备份契约

- `InitConsole`/`InitConsoleAt`、`UpgradeConsole`/`UpgradeConsoleAt` 目标版本 7；`serve` 只接受 schema 7（沿用「从不隐式升级」）；`openLocation` 接受 1～7。
- `upgradeToAt` 增加 6→7 步骤；`foreignKeysOff = from < 7 && target >= 7`（覆盖 1→7 连续升级中两次 models 重建）。
- `version` 命令 JSON：`init_schema: 7`、`serve_schemas: [7]`、`upgrade_from: [1,2,3,4,5,6]`、`backup_schemas`/`restore_schemas: [1..7]`；`backup.go` 两处版本白名单加 7。
- 回退沿用既有升级契约：停止新服务，用旧 binary `restore` 升级前备份到空目标；不回写合并后新增数据。
- 需要同步的 schema 期望（实现时必须一起改，否则会大面积误报）：`cmd/model-relay/main.go` 的 `serve` 门与版本契约、`cmd/model-relay/{main,deployment}_test.go`、`internal/relay/{store,upgrade,backup}.go`、`console_migration_test.go`、`console_favorites_test.go`、`video_test.go`、`embeddings_test.go`、`location_test.go`、`tests/browser/{console.go,console_ui_test.go,migration.go,migration_test.go}`、以及 `docs/engineering/sqlite-lifecycle.md`。`video_api.go`/`video_worker.go` 的 `Schema < 6` 能力门槛保持 6 不变。

## 4. 决策记录

| 编号 | 决定 | 替代方案与否决理由 |
|---|---|---|
| D1 | `models.model_id` 为随机不透明值，列默认表达式生成；`UNIQUE NOT NULL`。 | 用别名/顺序号做标识会随改名或复用失效，违反 R1；Go 侧逐行生成会让迁移 `INSERT...SELECT` 与全部插入点重复生成逻辑。 |
| D2 | 新增 `display_name` 列（空=别名），与 `alias` 解耦。 | 直接拿 `alias` 当显示名时，主键唯一使「两个当前同名模型」不可能成立，AC-2 无法验证；改 `alias` 又会牵动路由/授权/价格外键。 |
| D3 | 快照写在 `Store.Start` 的单条 INSERT 子查询中。 | 在代理层显式查询再传值会多一次读并留下竞态窗口；`Start` 是所有请求行形成的唯一入口。 |
| D4 | usage 分组改为单次逐请求扫描，组与合计同一批行累计并显式对账。 | 继续 `GROUP BY` + 按别名相关子查询会在多历史名称/NULL 别名下重复或漏计；SQL `CASE` 重写 `feeStatus` 会成为第二套分类。 |
| D5 | 身份未知只建一个显式组，附别名历史；不按别名再拆行。 | 按别名拆分会增加分页噪音且不增加解释力；响应字段已支持未来拆分，不影响本次契约。 |
| D6 | 历史回溯只做一次 `UPDATE`，其余留未知。 | 读取时按当前名称动态回溯会把已删除/复用别名的记录错误归属，违反 R5。 |
| D7 | 排序：已知按展示名→`model_id`，未知最后；组排序固定，搜索/分页仅客户端。 | 按金额排序会让页面在金额变化时跳动且无业务意义；需求只要求确定性。 |
| D8 | 响应保留 `alias`，新增 `model_id/display_name/model_status/names/aliases/组状态计数/unknown_identity`。 | 删除或重命名既有字段违反 R13；只给 `model_id` 无法让财务把历史 CSV 别名映射回分组。 |

## 5. 验收条件映射

> 以下引用需求 §5 的验收条件原文要点；设计只补引入的验证风险。

**AC-1 按稳定标识分组且各组之和解释总额**
> 「每个稳定模型标识恰好一行……各组请求数之和等于顶部『共 N 条请求』；各组已确认租户费、供应商成本、待确认尝试数、保守预留之和分别等于顶部对应值……超过 2^53 的金额……保持精确……存在『模型身份未知』组时，其金额和计数同样计入顶部合计。」

设计落点：§2.3 单次扫描按 `model_id` 归组，`requestLedgerTotalsResult.accumulate` 逐请求分类，组与合计同源并显式对账；金额 `int64`/十进制字符串。证据：Go 用例断言组和逐项等于 totals、直接 `charge_entries` 汇总与 >2^53 精确；React/旅程断言金额与计数展示。设计引入的风险：客户端不得再对可见行求和（保留服务端 totals 的唯一来源）。

**AC-2 改名、别名轮换与同名模型**
> 「`M1` 只显示为一行……`M2` 与 `M1` 分别成行；即使显示名相同，两行都有可区分的稳定标识/稳定短码……`M1` 行能读到当前显示名和至少一个历史显示名……用旧别名筛选时只显示该别名子集……`model` 筛选仍是请求时别名的精确等值。」

设计落点：`model_id` 分组 + `display_name`/`names`/`aliases` 历史；`model` 谓词仍是 `r.alias=?`。证据：受控夹具同一 `model_id` 两个显示名/别名、两个 `model_id` 同名；Go/React/旅程分别断言合并、分行、筛选子集与合计一致。设计引入的风险：同名可辨识依赖稳定标识列的完整可见性，390px 需横向滚动而非截断丢失。

**AC-3 停用、删除与身份未知历史**
> 「`M3`……标注『已停用』……`M4`……显示请求时名称和『已删除/记录缺失』状态……无稳定标识的记录进入显式『模型身份未知』分组……不会被并入任何已知模型组，也不会从表格和合计中消失。」

设计落点：`model_status` 四值；`missing` 仍按快照 `model_id` 归组；`unknown` 单组并由 `unknown_identity` 在汇总区交代。证据：Go 断言四类状态、金额/计数仍入合计；迁移用例覆盖「升级前删除→未知」「升级后删除→missing」「空别名→未知」；React/旅程断言标签与未知说明。设计引入的风险：迁移回溯假设 schema 7 前别名不可复用；测试必须显式覆盖不可回溯行的未知归属。

**AC-4 分页、搜索与展示顺序不改变金额**
> 「翻组、搜索、清除搜索和展示排序只改变可见行或顺序；顶部合计、组金额、组计数和『共 N 条请求』保持不变……搜索命中历史名称、当前名称或稳定标识时，只过滤已返回分组。」

设计落点：服务端固定排序并返回完整分组；`DataTable` 客户端分页/搜索（整行 JSON，含新字段）。证据：React 26 组翻页/搜索前后摘要文本不变；旅程同断言。无新增风险。

**AC-5 角色、租户隔离与失败恢复**
> 「平台管理员未选租户时看到全部租户的模型分组……租户管理员/财务观察者只看到本租户……跨租户 404、非平台缺租户 400、未登录 401……0 条匹配显示明确的『无请求』空态……读取失败……不返回部分分组或旧合计。」

设计落点：分组/合计/未知汇总共用 `resolveReportVisibility` 与同一 `scope.predicate()`；任何扫描或对账错误 → `503 storage_unavailable`，不返回部分；页面沿用 `AsyncBody`/表单外置/租户失效链。证据：Go 既有角色正反例扩展为按模型断言；React 失败/空态/切租户；旅程非法时间→修正恢复。设计引入的风险：新增 `LEFT JOIN models` 不得绕过可见范围——只 join 已由请求谓词过滤出的行。

**AC-6 固定回归、架构审查与受控证据**
> 「`make verify-change` 真实执行并通过回执中的全部选中组……浏览器旅程启动真实 Go 服务……架构审查保留……独立 QA 核对。」

设计落点：见 §7；不新增包边界，`architecture.json` 不变；若实现新增未分类 Relay Go 文件会自然触发 `go-relay` 全量。证据边界：受控夹具/HTTP 上游只证明产品行为，不冒充真实供应商。

## 6. 受影响共享组件、接口与旅程

- 共享组件：`DataTable`、`TechnicalValue`、`money()`、`AsyncBody`、`FilterForm` 仅复用，不改行为；`web/src/shared/**` 不需要改动（搜索已覆盖整行 JSON）。
- 接口：`GET /admin/api/usage` 仅做向后兼容字段扩展；`usage/export`、模型管理 API、账单/日志 API 不变；存储 schema 6→7 与 CLI/备份版本声明变化。
- 旅程：平台管理员/租户管理员/财务观察者/开发者的用量页读取与拒绝；租户切换；翻组/搜索；非法时间恢复；390px 明细与合计可读。
- 架构：全部能力仍在既有 `relay` 模块与 `console-features`，无跨模块依赖；`architecture.json` 无需修改。

## 7. 验证落点（执行与用例关联留给研发）

### 7.1 Go（`internal/relay/console_summaries_test.go`、迁移/配置测试）

- `TestConsoleSummariesUsageModelIdentityReconciliation`（AC-1/AC-2/AC-3）：受控写入 3 个模型（A 已定稿、B 已定稿+真实零、C 待确认+预留）及拒绝未计费行；同一 `model_id` 两条不同请求时名称/别名；两个 `model_id` 同名；停用模型；`model_id` 指向不存在行（missing）；无 `model_id` 行（unknown，含已确认/待确认/零费用）。断言：按 `model_id` 恰好一行、`names`/`aliases` 历史正确、四类状态、组和逐项等于 totals（请求数/费用/成本/预留/待确认/三类计数/零费用）、未知汇总一致、`items` 与 totals 来自同一筛选。
- 精度：夹具含 `fee=9007199254740993`，断言 JSON 字符串与组/合计精确；不通过展示值反推。
- 迁移：schema 6 安装（模型 + 请求，含空别名、已删除模型、>2^53）升级 7；断言行数守恒、`model_id` 回溯、空/缺失别名留未知、重复升级 `already_current`、`foreign_key_check` 通过、备份产生、失败路径保留源数据；`models` 子表（含 `video_tasks`）计数守恒。
- 快照：经代理的真实请求在 `requests` 得到当时的 `model_id/display_name`；模型 `display_name` 变更后旧请求快照不变。
- 权限/失败：沿用并扩展既有平台/租户/财务/开发者正反例；0 行、非法时间 400、`DROP TABLE` 后 503，拒绝体不含其他租户模型名/标识/金额。
- 归属契约：把 `requestLedgerUsageGroup`/对账函数/`unknown_identity` 组装加入 `TestConsoleSummariesExportOwnershipContract` 的受保护标记，断言适配器不含分组 SQL 或状态分类。

### 7.2 React（`web/tests/usage-summary.test.tsx` 扩展）

- 分组渲染：当前显示名、状态标签、完整稳定标识、名称历史、组级状态计数、待确认「非最终」标注。
- 同名两行可区分；未知组与汇总区未知说明；`unknown_identity.requests=0` 不显示说明。
- 26 组翻页/搜索（含用历史名称与稳定标识搜索）前后摘要与 `共 N 条请求` 不变。
- 无数据 vs 真实零费用；读取失败保留筛选并可重试；租户切换清理；旧夹具缺新字段时回退 `alias` 的兼容分支。

### 7.3 真实浏览器旅程（`tests/browser/console.go` + `console.mjs`）

- 扩展 `seedUsageFixture`（仅 harness，隔离 temp SQLite）：26 个常规稳定模型组保持 >25 项分页；另加同一模型双历史名称/别名、同名不同 `model_id`、停用模型、记录缺失模型、身份未知行和 >2^53 金额。所有产品请求行显式写入 `model_id/model_display_name`，不再依赖迁移猜测。
- 用量阶段断言：费用页合计 → 按模型明细（名称、状态、稳定标识、名称历史）→ 翻组/搜索金额不变 → 别名筛选子集仍与合计一致 → 停用/缺失/未知行可解释 → 390px 无页面级横向溢出。截图与断言留在 `test-results/`。
- 同步浏览器 harness 的 schema 期望 6→7 与迁移场景（1/2/3/4/5/6→7）。

### 7.4 选测与门禁

- 预计命中：`core`、`go-relay`（`store.go`/`ledger_export.go`/`model_identity_schema.go`/`upgrade.go` 等）、`go-relay-reports`（`console_summaries_test.go`/`console_reports.go`）、`node-react-components`、`browser-console-quick`、`browser-console-one-width`、`go-tests-browser`、`node-frontend`（浏览器 harness/`.mjs`）。实际以 `make verify-change` 回执为准。
- 架构审查保留；若实现仍全部位于 `internal/relay` 与既有前端模块，则 `architecture.json` 不变。独立 QA 对同一候选核对实际回执、代码/版本一致性与失败/权限覆盖。

## 8. 风险与开放问题

- **迁移回溯的边界**：schema 7 前的模型删除/别名复用无法从当前数据证明归属，必须留未知组。测试需显式覆盖，不能为了「分组更漂亮」而扩大回溯条件。
- **schema 版本升级面**：`serve`、CLI 版本契约、备份/恢复、迁移测试和浏览器 harness 都硬编码 6，必须一次性同步，否则会误报或让旧安装未升级就运行。实现时按 §3.3 清单逐项改。
- **测试夹具兼容**：直接 `INSERT INTO requests` 的既有夹具不写快照会成为未知组；`addExportRequestAt`、浏览器 seed 和批量导出夹具必须补 `model_id/model_display_name` 子查询，否则既有分组断言漂移。
- **显示名解耦的语义**：`alias`（公共键/筛选）与 `display_name`（标签）是不同概念；实现和文案都不能把 `model` 筛选改成显示名匹配。
- **一致性守卫**：对账函数是结构保证的兜底；单测应直接构造不一致输入验证返回错误，避免守卫成为永不触发的死代码。
- 无需要用户补充的业务规则；无阻塞项。真实供应商、部署与吞吐不在本项证据范围。

## 9. 交接研发的注意项

1. 先实现 `model_identity_schema.go` 与 schema 7 升级/校验，再改 `Store.Start` 快照，最后改 `ledger_export.go` 分组读模型和 `usage.tsx`；保持 `usage/export`、`feeStatus`、`requestLedgerExportScope` 契约不变。
2. 不要按别名 join 计费记录或在 SQL 里重写状态分类；每个请求恰好进入一个组，组与 totals 必须来自同一批扫描行。
3. `unknown_identity` 与未知组必须计入 totals；`missing` 与 `unknown` 语义不要合并。
4. 迁移前备份、单事务、失败保留源数据；幂等回溯只填空值，不覆盖已有快照；不在读取时动态回溯。
5. 同步 `docs/engineering/console-architecture.md` §7.2（新增响应字段与身份语义）、`docs/engineering/sqlite-lifecycle.md`（schema 7、升级/备份清单）与 CLI/备份版本契约。
6. 实现完成后在 `implementation.md` 记录 AC-1～AC-6 与实际用例、`make verify-change` 回执的对应关系；浏览器证据只使用隔离夹具与真实 Go 服务。
