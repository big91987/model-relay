# 实现记录：纠正调用日志操作类型投影（Issue #191）

- Run：`caa8d57084ffe42b617a39ba6360b64b`；节点 development；执行 5；日期 2026-12-05
- 依据：同目录 `requirements.md`、`design.md`；基线 `1a7dce9`（复评基线 `0b1e810`）
- 范围：仅调用日志读取投影、展示与 CSV 序列化；未改存储写入、schema、迁移、金额或语音来源架构。

## 1. 改动

| 文件 | 改动 |
|---|---|
| `internal/relay/speech_store.go` | `enrichSpeechRows` 改为唯一组合点：`requests.usage_unit != characters` 的行写 `operation_type=token_request` 且不再写 `confirmed_characters=0`；`characters` 行保留确认字符缺省；命中 `speech_syntheses` 的行显式写 `speech_synthesis`。命中能力表的行仍由各自 enricher 覆写类型。更新函数注释说明派生顺序与未知保护。 |
| `internal/relay/ledger_export.go` | `requestLedgerExportColumns` 在 `retained_until` 与 `fee_status` 之间新增 `operation_type`；`fee_status` 仍为末列。 |
| `web/src/shared/format.ts` | `labels` 新增 `operation_type`（`token_request` + 四个 `speech_*`）与 `usage_unit`（`tokens`/`characters`）中文映射；未知值走既有“未知（原值）”、缺失显示“未知”。 |
| `web/src/shared/ui.tsx` | `FACT_LABELS` 新增 `operation_type: 操作类型`、`usage_unit: 计量单位`。 |
| `web/src/features/records.tsx` | 列表在“状态”后新增“操作类型”列。 |
| `docs/engineering/console-architecture.md` | 调用日志投影段补充 `operation_type` 派生规则、中性值、未知保护；§7.1 CSV 契约补充新列位置、机器值与 `fee_status` 末列。 |
| `tests/browser/console-visual.mjs` | 调用日志列清单新增“操作类型”，详情期望文本新增“操作类型”。 |
| `tests/browser/console.mjs` | records 旅程断言聊天行显示“Token 请求”、详情显示“操作类型=Token 请求”且无 `voice_id`/`voice_source`/`audio_state`/`speech_params`；截图前把操作类型事实滚入可视区。 |
| `tests/browser/journeys.mjs` | CSV 断言 `operation_type` 存在且聊天行为 `token_request`、`fee_status` 仍为末列。 |

新增持久回归：

- `internal/relay/console_operation_type_test.go`：`TestConsoleOperationTypeProjection`。同一安装内用真实产品入口产生聊天（非流式 + SSE）、同步合成、后台长文本、声音复刻创建、设计音色创建，并手工插入一条无语音表的历史聊天行与一条无能力表的异常字符行；对每个精确 ID 对照列表、详情、CSV 的类型/单位/用量/金额/pending/预留，断言聊天行无语音字段、无确认字符，语音行保留类型与来源；读取前后账本行数与金额汇总逐字不变。
- `internal/relay/console_request_id_query_test.go`：扩展 `requestIDQueryScenario`，四个真实网关请求（普通/SSE/多尝试/最终失败）在列表与详情均为 `token_request`/`tokens`、无语音字段；单 ID 导出的 `operation_type=token_request` 且 `fee_status` 为末列；保留精确 ID、空白、未知、跨租户与时间/状态/模型组合断言。
- `web/tests/format.test.ts`：操作类型与计量单位标签映射、未知值保留。
- `web/tests/records-operation-type.test.tsx`：列表显示“Token 请求/语音合成/未知/未知（原值）”；聊天详情显示“操作类型=Token 请求”且无语音字段。

未改：`console_reports.go`、`usage_report.go`、`accounting.go`、schema/迁移、`architecture.json`。

## 2. AC → 测试 → 结果

| AC | 持久测试 | 本地结果 |
|---|---|---|
| AC-1 聊天三处真实类型 | `TestConsoleOperationTypeProjection`（列表/详情/CSV 同 ID）；`requestIDQueryScenario`（真实网关普通+SSE）；`records-operation-type.test.tsx`；`console.mjs` records 旅程 | Go 定向通过；React 通过；1280 真实 Go 服务旅程通过 |
| AC-2 语音类型/来源/单位/费用保持 | `TestConsoleOperationTypeProjection` 四个语音类型；既有 `TestSpeech*` 回归 | 全部 `TestSpeech*` 通过（44.6s） |
| AC-3 同一 ID 三视图一致 | `TestConsoleOperationTypeProjection` 逐 ID 比较类型/单位/用量/金额（详情 charge_entries 汇总）/pending/预留与 CSV；`journeys.mjs` CSV 列名断言 | 定向通过；浏览器旅程通过 |
| AC-4 零费用与待核实区分 | 未改 `feeStatus`、金额与 pending；既有费用状态回归（`ConsoleSummaries*`、`Speech*Reconciliation`） | reports 组与 speech 组通过；账本快照不变由新用例断言 |
| AC-5 精确 ID/历史/可见范围 | `requestIDQueryScenario` 原有矩阵 + 新类型断言；新用例手工历史聊天行（无回填即 `token_request`） | 进程内变体通过 |
| AC-6 固定回归/真实旅程/QA | 由自动化回归运行 `make verify-change`；独立 QA 复核 | 待宿主执行（见第 4 节） |

## 3. 本地实际执行

| 命令 | 结果 |
|---|---|
| `make format-check` | 通过 |
| `make vet` | 通过 |
| `make console-build` / `make build` | 通过 |
| `go test ./internal/relay -run 'TestConsoleOperationTypeProjection|TestConsoleRequestIDQueryInProcess|TestSpeech*'` | 通过（TestSpeech* 44.6s） |
| reports 组（`Console*`/`Routing*`/`Metering*`/`Embeddings*`，`-race`，跳过 host-only `ActualHTTP`/`RealHTTP`） | 通过（104s） |
| `go test ./tests/verify` | 通过（43.8s） |
| `make frontend-test`（errorcodes + tsc + vitest + `node --test tests/browser/*.test.mjs`） | 通过 |
| 浏览器工具 1280（真实 Go 服务、受控上游）基线与候选各 1 次 | 均通过 |

修前可捕捉性：临时恢复“无条件写 `speech_synthesis` + `confirmed_characters=0`”后，`TestConsoleOperationTypeProjection` 立即失败（`token row ... must not report confirmed characters`），恢复修复后通过。前端标签测试在缺少映射时会得到原始值而非“Token 请求”。既有断言未被放宽或删除。

## 4. 待宿主执行 / 沙箱限制

- 本会话沙箱禁止绑定本地端口，所有 `ActualHTTP`/`RealHTTP` 用例返回 `listen tcp 127.0.0.1:0: bind: operation not permitted`；这些检查（含 `TestConsoleRequestIDQueryActualHTTP`）需由自动化回归在宿主运行 `make verify-change`。
- `make verify-relay-module` 的 `mktemp` 在本沙箱不可写系统临时目录，已用等价 `go test` 命令执行同一 reports 正则。
- 独立 QA 需在宿主复核同一候选的列表/详情/CSV 一致、历史行无回填、零费用与 pending 区分及真实 Go 服务旅程。
- 任务材料提到的 G112 `ledger-sample.json` 未随材料提供，不影响本次 AC。

## 5. 视觉证据（1280、浅色/跟随系统、受控数据）

固定基线（`1a7dce9`，暂存本轮改动后构建）与当前候选、同一 records 场景：

- before：`development/evidence/before-records-list-1280.png`、`development/evidence/before-records-detail-1280.png`
- after：`development/evidence/after-records-list-1280.png`、`development/evidence/after-records-detail-1280.png`

before 列表无“操作类型”列；before 详情显示原始 `operation_type = speech_synthesis`（缺陷）。after 列表在“状态”后显示“操作类型 = Token 请求”；after 详情显示“操作类型 = Token 请求”。

复现方式：在候选工作区执行 `make build`，再运行项目浏览器 1280 旅程；截图由 `tests/browser/console.mjs` 的 records 阶段写入 `test-results/records-full-id-1280.png` 与 `records-detail-1280.png`，随后复制到上述证据目录。基线截图以同一脚本（仅保留基线断言）在暂存本轮改动后生成。
