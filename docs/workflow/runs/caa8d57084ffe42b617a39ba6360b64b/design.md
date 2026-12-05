# 设计：纠正调用日志的操作类型投影（Issue #191）

- Run：`caa8d57084ffe42b617a39ba6360b64b`；节点 design；执行 4；日期 2026-12-05
- 需求：同目录 `requirements.md`（Ready for Design）；来源 [Issue #191](https://github.com/big91987/model-relay/issues/191)，关联 #163
- 基线：prepare 回执 head `1a7dce999829f6f65160acab1fd07d1e927a753e`，复评基线 `0b1e810`
- 结论：**Ready for Development**。只改调用日志的读取投影与展示/导出序列化，不改存储写入、schema、账务口径或语音来源架构。

## 1. 方案摘要

共享投影 `enrichSpeechRows` 目前对本次查询到的**所有**请求行无条件写 `operation_type="speech_synthesis"`（`internal/relay/speech_store.go:403`）和 `confirmed_characters=0`（`:402`），随后只有命中 `speech_syntheses` 的行才被语音字段覆盖，所以普通聊天行被标成语音合成。

修复保持“一个分类权威、一处组合点”的现有形状，只调整派生顺序：

1. 请求行先按**持久事实**取 `usage_unit`（`requests.usage_unit`，默认 `tokens`）；不存在任何语音能力记录的非字符行得到非语音稳定值 `token_request`，并**不再**写 `confirmed_characters=0`。
2. 只有命中 `speech_syntheses` 的行才写 `operation_type=speech_synthesis` 与确认字符/音色/音频字段。
3. 既有 `enrichSpeechAsyncRows` / `enrichSpeechCloneRows` / `enrichSpeechDesignRows` 仍按各自能力表覆写为 `speech_async_synthesis` / `speech_clone_create` / `speech_design_create`；它们不受共享投影污染，也不被本期改动。
4. 列表新增“操作类型”列（中文标签），详情通过共享标签表显示同一可读标签，CSV 在 `fee_status` 之前新增稳定机器列 `operation_type`。

金额、`fee_status`、`pending`/`fee_reserved`、精确 ID 查询、可见范围、导出上限和公式注入防护均不变；不写库、不迁移、不回填。

## 2. 决策记录

### D-1 非语音请求的机器值与标签：`token_request` / “Token 请求”

- **决定**：所有没有语音能力事实、`usage_unit` 不是 `characters` 的请求统一为 `token_request`，界面标签“Token 请求”。
- **理由**：`requests` 只持久化计量单位、别名与请求时模型身份，不持久化请求时的端点能力（chat / embeddings）。`models.kind` 是**当前配置**，账本读取按既有契约不 join `models`；用当前 `kind` 反推历史请求会违反 R2“禁止用当前配置猜测历史能力”，也会让账本读取受模型改名/改类型影响。`completion_tokens=0`、费率形态等只是启发式，聊天失败请求同样可能为 0，不能作为分类依据。
- **后果**：聊天行稳定显示“Token 请求”，不再显示任何语音操作；历史 embeddings 行不会被冒充为聊天。若后续产品要求逐笔区分 chat/embeddings，应在**受理时**持久化请求时能力（新增字段/迁移，独立变更），而不是在读取时猜；本期的稳定值可被后续值平滑扩展。
- **替代方案（未选）**：`chat_completion`——对聊天更具体，但会把历史嵌入请求标成错误类型，不满足“不伪装”。

### D-2 分类权威与派生顺序

- **唯一组合点**：`speech_store.go` 的 `enrichSpeechRows`（保留函数名以缩小改动面，更新注释说明它现在组合“请求公共投影 + 各语音能力投影 + 非语音缺省类型”）。列表、详情、导出三处继续只调用这一个入口，不在适配器、SQL 投影或前端各自判定。
- **派生顺序**（后者只在命中自己能力表时覆写前者）：
  1. `requests.usage_unit` → 计量单位；同时决定 token 列是否“不适用”。
  2. `usage_unit != "characters"` → `token_request`（缺省非语音类型）。
  3. `speech_syntheses` 命中 → `speech_synthesis` + 确认字符 + 音色/音频/供应商字段。
  4. `speech_async_tasks` 命中 → `speech_async_synthesis`。
  5. `speech_clone_jobs` 命中 → `speech_clone_create`。
  6. `speech_designs` 命中 → `speech_design_create`。
- **未知保护**：`usage_unit=characters` 但没有命中任何语音能力表（数据异常/损坏）时**不写** `operation_type`，JSON 缺失该字段、界面显示“未知”、CSV 留空；绝不回落成 `token_request`（否则会给字符行声称 Token 适用），也不猜测某个语音类型。
- **已命中能力表但 `usage_unit` 异常为 `tokens`**：能力类型仍按表事实写入（R1“存在对应语音能力记录才可为该语音类型”），token 列的清空仍按既有 `usage_unit=characters` 规则，不扩大行为变化；正常写入路径始终把语音行置为 `characters`。

### D-3 历史行与“无需回填”的证明

`operation_type` 完全由读取时已存在的事实派生：`requests.usage_unit` 与四张语音能力表。修复前后 `requests`、`admissions`、`charge_entries`、`legacy_pending`、账单均不新增/修改任何行。因此：

- 修复前已存在、无语音表的聊天历史行，重新读取即得到 `token_request`；
- 既有语音历史行仍由各自能力表得到原类型；
- 不需要新增持久化字段、迁移或回填，符合 R4/R8 与 AC-5。

### D-4 展示与导出契约

| 位置 | 契约 |
|---|---|
| 列表项 JSON | 每行都有 `operation_type`（`token_request` 或四个 `speech_*`；异常字符行为缺失）；`usage_unit` 与既有一致 |
| 列表界面 | 新增“操作类型”列，位置在“状态”之后、“Token总量”之前；显示中文标签，未知值显示“未知（原值）”，缺失显示“未知” |
| 详情 JSON/渲染 | 通用事实树新增 `operation_type` 字段，字段名“操作类型”，值走同一中文标签表；聊天详情不出现 `voice_id`/`voice_source`/`audio_state`/`speech_params` 等语音字段 |
| CSV | 在 `retained_until` 与 `fee_status` 之间插入 `operation_type`；既有列名、语义、顺序不变，`fee_status` 仍是末列。按列名解析的消费者不受影响，按位置解析的消费者只看到新增列与末列后移 |
| 单位呈现 | 保持现有规则：`usage_unit=characters` 时 token 列“不适用”，否则字符/音色/音频列“不适用”；导出对不适用列保持空白，不以 0 冒充 |

CSV 单元格是机器值（与列表项/详情 JSON 逐字一致）；中文只用于界面标签。

### D-5 确认字符字段

- 第一遍投影只为 `usage_unit=characters` 的行保留既有 `confirmed_characters=0` 缺省（克隆/设计行维持现状），再由合成/后台 enricher 覆盖为权威合计；
- 非字符行不再获得 `confirmed_characters`，与 AC-1“聊天行不出现语音专属字段”、R3“不以 0 冒充”一致；
- 不改任何 `charge_entries` 或金额。

### D-6 失败处理

- 不新增外部调用、写路径或异步任务；读取失败语义完全沿用现状：任一步 enrichment SQL 失败由列表/详情/导出调用点返回 `503 storage_unavailable`，不发布部分行。
- 能力表缺失（旧 schema）沿用既有 `speechDesignInstalled` 门槛；不因本期分类逻辑报错。
- 异常数据只降级为“未知”，不发明类型、不写 0、不回填。

## 3. 改动位置

| 文件 | 改动 |
|---|---|
| `internal/relay/speech_store.go` | `enrichSpeechRows`：把无条件 `operation_type=speech_synthesis` 与 `confirmed_characters=0` 改为“非字符行写 `token_request`；字符行保留确认字符缺省”；合成行分支写 `speech_synthesis` 与既有字段；更新函数注释；其余 enricher 编排不变 |
| `internal/relay/ledger_export.go` | `requestLedgerExportColumns` 在 `retained_until` 后、`fee_status` 前加入 `operation_type`；其余投影/规则不变 |
| `web/src/shared/format.ts` | `labels` 增加 `operation_type`（`token_request` + 四个语音类型）与 `usage_unit`（`tokens`/`characters`）中文映射；未知值继续显示“未知（原值）” |
| `web/src/shared/ui.tsx` | `FACT_LABELS` 增加 `operation_type: '操作类型'`、`usage_unit: '计量单位'`（可选 `confirmed_characters`） |
| `web/src/features/records.tsx` | 列表在“状态”后新增 `col('操作类型','operation_type')`；既有列与“不适用”规则不变 |
| `docs/engineering/console-architecture.md` | 在调用日志投影与 §7.1 导出契约补充 `operation_type` 的派生规则、中性值和“`fee_status` 仍为末列” |
| `tests/browser/console-visual.mjs` | `records.columns` 增加“操作类型”，detail 期望文本增加“操作类型” |
| 测试（研发补） | 见 §5；全部放入既有分组，不改 `tests/change-rules.json`、`architecture.json` |

`internal/relay/console_reports.go` 的查询与序列化**不需要**改动（字段由共享 enrichment 写入）；`usage_report.go`、`accounting.go`、schema 与迁移均不涉及。

## 4. 受影响的共享组件、接口与旅程

- **共享投影**：`enrichSpeechRows` 是列表（`console_reports.go:226`）、详情（`:132`）、导出（`:200`）共用的唯一入口；改一处即三处一致。这是本次最关键的共享组件。
- **管理 API**：`GET /admin/api/workspace/requests`、`GET .../requests/{id}` 的行对象新增 `operation_type`；`GET .../requests/export` 的 CSV 新增列。其余字段、筛选、分页、状态码不变。
- **前端共享层**：`shared/format.ts` 的标签表被列表列、详情事实树和其他 `enumLabel` 调用共享；新增键只影响该字段。
- **旅程**：调用日志“列表 → 详情 → 导出”（真实 Go 服务）；现有语音合成/后台/克隆/设计旅程继续验证各自类型与来源。
- **不受影响**：结账/账单导出、用量分析合计、网关数据面、语音来源解析与路由。

## 5. 验收映射与验证风险

### 5.1 原验收条件的落点

| AC | 设计落点 | 建议持久证据（研发实现） |
|---|---|---|
| AC-1 聊天三处显示真实类型 | D-1/D-2/D-4：`token_request`、`usage_unit=tokens`、无语音字段；列表列、详情标签、CSV 列 | Go 集成：同一聊天 ID（非流式 + SSE）的列表/详情/CSV 断言；React 列表/详情组件测试；真实 Go 服务浏览器旅程 |
| AC-2 语音类型、来源、单位与费用保持 | D-2/D-4：四个语音类型与 `voice_source` 原样；`characters` | 既有语音回归 + 混合夹具；修复前后 `charge_entries` 快照 |
| AC-3 同一 ID 三视图逐笔一致 | D-2 单一组合点 + D-4 列契约 | 同一夹具按 ID 比较列表行、详情 JSON、CSV 单元格（类型/单位/用量/`cost_micro_usd`/`fee_micro_usd`/`fee_status`/`pending`） |
| AC-4 零费用与待核实区分 | 未改 `feeStatus`/金额/`pending` | 既有费用状态回归 + 修复前后账本逐字段快照 |
| AC-5 精确 ID、历史、可见范围 | D-3 + 未改查询/可见范围 | 既有精确 ID/空白/未知/跨租户回归扩展；无语音表的历史行夹具；读取前后账本行数/金额计数不变 |
| AC-6 固定回归、真实旅程与 QA | 只改读取投影，可由 `make verify-change` 覆盖 | `make verify-change` 回执；真实服务旅程 JSON/截图；独立 QA |

### 5.2 建议的具体用例（放入既有分组）

- `internal/relay`（既有 `go-relay` 组）：新增混合账本用例，覆盖聊天（含流式）、同步合成、后台长文本、克隆创建、设计创建各一笔 + 一笔手工插入的无语音表历史聊天行；对每个 ID 执行列表过滤、详情、单 ID 导出，断言三处类型/单位/费用一致；聊天行断言无 `voice_id`/`voice_source`/`audio_state`/`speech_params`，语音行断言类型与来源；CSV 断言表头含 `operation_type`、`fee_status` 为最后一列、行值等于机器值；读取前后 `requests`/`charge_entries`/`admissions` 行数与金额汇总不变。
- `internal/relay`：扩展 `requestIDQueryScenario`（已有非流式/流式/失败/跨租户矩阵），断言聊天命中行的 `operation_type=token_request`、空白 ID 仍精确命中、未知 ID 仍为空/404/0 行。
- 前端 `web/tests`（既有 `node-react-components` 组）：列表渲染“操作类型”中文标签（`token_request` 与四个语音值）、未知值显示“未知（原值）”、详情出现“操作类型”且聊天无语音面板。
- 浏览器 `tests/browser`：`console.mjs` 的 records 段断言列表与详情显示“Token 请求”；`journeys.mjs` 现有 CSV 按列名解析处增加 `operation_type`（聊天行 = `token_request`）与末列 = `fee_status` 断言；`console-visual.mjs` 列清单增加“操作类型”。

### 5.3 设计引入的风险与对策

| 风险 | 对策 / 验证 |
|---|---|
| 列表新增列影响 390px 布局 | 表格已在横向滚动容器内；`browser-console-one-width` 的根级无横向溢出断言覆盖；如需可调整列间距，不放宽断言 |
| CSV 插入列导致按位置解析的消费者错位 | 只把新列放在倒数第二，`fee_status` 保持末列；其余列位置不变；契约测试与新断言都按列名校验 |
| `token_request` 被视为“不是聊天” | 决策记录中明确历史行无法可靠区分 chat/embeddings；界面显示“Token 请求”是诚实的非语音分类；后续要做精确区分需请求时持久化，属独立变更 |
| 聊天行去掉 `confirmed_characters=0` 改变导出空白/0 | 这是 R3“不以 0 冒充不适用”的要求；列表对非字符行显示“不适用”，CSV 空白；仅影响非语音行 |
| 历史字符行缺能力表时无类型 | 显示“未知”，不回落到 Token，也不猜语音类型；测试覆盖异常行不伪装 |
| 只修详情、列表/导出仍不一致 | 三处都经同一 `enrichSpeechRows`，且断言用同一夹具与同一 ID 对照 |
| 为修历史而回填/改 schema | 本期无任何写路径；AC-4/AC-5 的快照与行数断言证明 |

## 6. 文档与既有断言同步

1. `docs/engineering/console-architecture.md`：调用日志投影段列出现有语音字段处补 `operation_type` 与非语音缺省规则；§7.1 明确 CSV 列位置、机器值与 `fee_status` 末列契约。
2. `tests/browser/console-visual.mjs`：`records.columns` 与 detail 文本期望同步新增“操作类型”；不放宽其他断言。
3. 既有 Go 导出契约测试 `TestConsoleSummariesExportOwnershipContract` 只钉 owner/投影常量，无需改动；`requestLedgerExportColumns` 仍在 `ledger_export.go`，归属不变。
4. 前端既有“不适用”与语音标签断言保持，新增标签映射测试而不是替换。

## 7. architecture.json 核对

已核对 `architecture.json`：`relay` 模块覆盖 `internal/relay/*.go`，`console-features` / `console-shared` 分别覆盖本次前端文件，依赖方向（features → shared）不变。本设计不新增包、不跨模块依赖、不改变任何已声明边界，因此 **`architecture.json` 无需更新**。架构检查仍由管线独立步骤运行；本节点不运行测试或 `make verify-change`，不声明任何 AC 通过。

## 8. 范围外

- 语音来源架构调整（克隆/设计/系统音色的绑定、解析、目录、路由与 provider 适配）按任务要求单独复核。
- 新增请求时能力持久化、chat/embeddings 精确区分、迁移或回填。
- 操作类型配置、统计报表、按类型筛选或导出范围变化。
- 账单/结账导出列与用量分析合计口径。
