# 独立验收报告：纠正聊天请求在调用日志中的操作类型（Issue #191）

> 日期：2026-12-05
> 仓库/分支/Commit：`big91987/model-relay` / `workflow/caa8d57084ffe42b617a39ba6360b64b` / HEAD `1a7dce999829f6f65160acab1fd07d1e927a753e`（候选改动位于工作树）
> 被验候选：工作树 + 审查候选提交 `e331cae0799b44fbd2672447184fdf062c6184cc`（内容一致，见 §2）
> 部署制品与环境：本机构建的 Go 服务（in-process production handler，schema 12，console build `d8330d209456`），受控回环上游（controlled_http_not_supplier，非供应商联调）；Chromium 147；go1.27.4；node v26.13.0
> 验收模式：短轮复验（针对已知缺陷的局部读取投影修复，按全部 6 项 AC 复核）
> 结论：**Go**

## 1. 结论摘要

缺陷根因（共享投影对所有请求行无条件写 `speech_synthesis` 与 `confirmed_characters=0`）已在唯一组合点 `enrichSpeechRows` 修正：无语音能力事实的 Token 行得到 `token_request`，命中语音能力表的行保留各自类型。列表、详情与 CSV 同一 Request ID 的操作类型、计量单位、用量与费用逐笔一致；聊天行不再出现语音类型或语音专属字段，语音行类型、来源与字符口径保持。已知零费用（`confirmed`/`not_charged`）与待核实（`pending`，保留 `pending`/`fee_reserved`）继续区分；本次改动无写路径、无 schema/迁移/回填。自动化固定回归 `make verify-change` 同候选退出 0，架构审查 0 发现、0 未决；独立复核未发现新缺陷。

## 2. 被验版本与输入一致性

| 项 | 事实 |
|---|---|
| 基线 | `main` 的 `1a7dce9`（复评基线 `0b1e810` 的后继）；prepare 回执 head `1a7dce9` |
| 工作树改动 | 11 个已跟踪文件修改 + `internal/relay/console_operation_type_test.go`、`web/tests/records-operation-type.test.tsx` 两个新测试 + 本轮 run 文档 |
| 审查候选 | `e331cae`（Local immutable review candidate）。已逐项核对：11 个已跟踪文件的 `git diff e331cae` 为空；两个新测试与候选内容 `cmp` 完全一致 |
| 自动化回归回执（节点 tests，执行 6） | `make verify-change`，gate exit 0，`source_unchanged=true`、`candidate_unchanged=true`，314 个输入文件 `working_tree_sha256=ec1f63e7…`，前后一致 |
| 架构审查回执（节点 code_review，执行 7） | exit 0，`baseline_findings=0`、`regressions=0`、`unresolved=0`、`advisories=0`，`architecture_model_status=no_findings`，`model_called=true`，`source_unchanged=true`，候选 `e331cae` |
| 结论 | 三份回执与独立验收针对同一候选内容；哈希算法范围不同（输入清单 vs 工作树），不构成版本差异 |

## 3. 本轮覆盖

- 角色/范围：管理员视角（列表/详情/导出）；既有回归覆盖开发者已分配/未分配 Key、跨租户不可见。
- 核心旅程：调用日志按完整 Request ID 精确查询 → 列表行 → 详情 → 导出 CSV（真实 Go 服务、同一会话、1280）。
- 对象/数据：聊天（非流式 + SSE）、同步语音合成、后台长文本、声音复刻创建、设计音色创建、手工历史聊天行（无语音能力表）、异常字符行（无能力表）。
- 横切：同一 ID 三视图对账（类型/单位/用量/`cost_micro_usd`/`fee_micro_usd`/`fee_status`/`pending`/`fee_reserved`）、精确 ID/空白/前缀/未知/跨租户、零费用与待核实、账本行数与金额不变。
- 工程门禁：`make verify-change` 五组（core、node-frontend、node-react-components、browser-console-quick、go-relay），架构审查。
- 真实供应商：本轮不涉及（非目标）。

## 4. 逐项 AC 验收

### AC-1 聊天请求在列表、详情、导出显示真实类型 — **Pass**

> AC 原文：受控上游完成一笔普通聊天（建议同时覆盖非流式与 SSE 流式），取得完整 Request ID；以该 ID 精确筛选列表、打开详情、导出同一筛选。三处 `operation_type` 为非空、非 `speech_*` 的同一稳定值；列表显示对应中文标签，详情不再显示语音操作，导出 `operation_type` 列等于同一机器值；`usage_unit=tokens` 且 token 列适用；不出现语音专属 `voice_id`/`voice_source`/`audio_state`/语音参数；费用与账本一致。

- 实际断言（独立执行 `TestConsoleOperationTypeProjection`，含非流式与 SSE）：聊天与流式聊天在列表、详情、CSV 均为 `token_request`；`usage_unit=tokens`；详情/列表无 `voice_id`、`voice_source`、`audio_state`、`speech_params`，无 `confirmed_characters`；导出 `fee_status` 非空且为末列。
- `TestConsoleRequestIDQueryInProcess`：真实网关普通/SSE/多尝试/最终失败请求在列表与详情均为 `token_request`/`tokens`，无语音字段；单 ID 导出同上。
- 界面（独立 1280 真实 Go 服务）：列表“操作类型”列显示“Token 请求”；详情显示“操作类型 = Token 请求”，无语音字段；同场景修复前详情显示原始 `operation_type=speech_synthesis`（见开发证据）。
- 证据：`evidence/go-projection-race.log`、`evidence/records-full-id-1280.png`、`evidence/records-detail-1280.png`、`evidence/browser-mcp-1280.log`。
- 反例检查：若投影恢复无条件 `speech_synthesis`，三处精确等值断言立即失败，浏览器 `Token 请求` 单元格计数为 0 也失败；断言不能在同一失败结果下通过。

### AC-2 语音请求的类型、来源、单位与费用保持 — **Pass**

> AC 原文：各取得一笔语音合成（至少同步；可含流式/后台长文本）与一笔语音创建/设计请求的完整 ID；同样执行列表、详情、导出。语音合成仍为 `speech_synthesis`（后台为 `speech_async_synthesis`，创建为 `speech_clone_create`/`speech_design_create`）；`usage_unit=characters`，字符用量与确认字符正确，token 列“不适用”；详情来源仍可辨（如 `voice_source=cloned/designed` 与 `voice_id`）；CSV 类型/单位/费用与列表、详情一致；金额与修复前账本相同。

- 实际断言：同一夹具中同步合成 `speech_synthesis`、后台 `speech_async_synthesis`、复刻 `speech_clone_create`（`voice_source=cloned`）、设计 `speech_design_create`（`voice_source=designed`）；均 `usage_unit=characters`；确认字符同步为 5、后台为 7；三视图类型/单位/金额/pending/预留一致。
- 界面：后台长文本行显示“后台长文本配音”，Token 总量“不适用”；既有语音旅程（即时/流式/后台/复刻/设计）在同候选回归与浏览器旅程通过。
- 证据：`evidence/go-projection-race.log`（混合夹具）、`evidence/speech-async-ledger-1280.png`、回归回执中的 `TestSpeech*`（同候选 go-relay 组全通过）。
- 反例检查：类型、`usage_unit`、确认字符、`voice_source` 均为精确等值；若任一语音 enricher 被共享投影覆盖或来源丢失，断言失败。

### AC-3 同一 Request ID 三视图逐笔一致 — **Pass**

> AC 原文：对 AC-1 的聊天 ID 与 AC-2 的语音 ID，分别比较列表行、详情 JSON/渲染值、导出行；导出按单 ID 筛选。每个 ID 在三处的操作类型、`usage_unit`、适用用量列、`cost_micro_usd`/`fee_micro_usd`、`fee_status`、`pending` 完全一致；聊天行不含语音字段，语音行不声称 Token 适用；两请求互不串行，导出各 1 行数据。

- 实际断言：对 8 个精确 ID（聊天、流式聊天、四种语音、历史聊天、异常字符行）逐一执行列表过滤、详情、单 ID 导出；CSV 仅 2 行（表头 + 1 条数据），按列名取值；三视图 `operation_type`/`usage_unit`/`cost_micro_usd`/`fee_micro_usd` 相等，详情 `charge_entries` 汇总与 CSV 金额相等，`pending`/`fee_reserved` 相等；`fee_status` 为末列且非空。
- 浏览器：CSV 按列名解析断言 `operation_type=token_request` 且 `fee_status` 为最后一列。
- 证据：`evidence/go-projection-race.log`、`evidence/browser-mcp-1280.log`。
- 反例检查：一致性为逐字段等值比较；任一视图偏离（含导出 2 行以上或串行）都会失败。

### AC-4 已知零费用与待核实费用继续区分 — **Pass（一项替代证据已披露）**

> AC 原文：在同一范围放入已确认零费用/`not_charged` 与仍待核实的请求（含 `pending>0` 或 `fee_reserved>0`），分别查看列表、详情、导出。确认零费用仍为确认终态且不显示为未知；待核实仍为 `pending`，保留 `pending`/`fee_reserved`，金额不被 0 或部分和替代；修复前后 `charge_entries`、`admissions`、金额与 `fee_status` 不变；未发生迁移/回填。

- 实际断言（独立执行 `TestConsoleSummariesExportFeeStatus`、`TestConsoleSummariesInProcess`）：`export-zero` 为 `confirmed`；`not_charged` 保持 `not_charged`；`legacy`/`no-admission`/`started`/`partial`（`pending=1, fee_reserved=5`）均为 `pending`；真实部分未知请求导出为 `pending`，核对后转为 `confirmed` 且金额精度保持。
- 账表不变：新用例在读取前后对 `requests`/`admissions`/`charge_entries` 行数与 `cost`/`fee` 汇总做等值快照；代码 diff 仅含读取投影与 CSV 列，无 INSERT/UPDATE/DELETE、无迁移。
- 替代证据说明：任务材料未提供 G112 `ledger-sample.json`，无法做外部“修复前 DB 快照”逐字段对照（原证据项记为 Not Run）；以“写路径 diff 为零 + 读取前后账本不变量 + 既有费用状态回归”作为同轮等价证据，结论不变。
- 反例检查：若零费用被写成未知或 `pending`，或待核实被 0 替代，上述 `fee_status`/`pending` 精确断言失败。

### AC-5 精确 ID 查询、历史行与可见范围不变 — **Pass**

> AC 原文：分别用完整 ID、带首尾空白的同一 ID、未知 ID、跨租户 ID、开发者未分配 Key 执行列表/详情/导出。完整/带空白 ID 命中且仅命中同一条；未知 ID 为空/404/0 行；跨租户与未分配 Key 按原规则拒绝或不可见；修复前已存在、无语音表的聊天历史行显示真实非语音类型，旧语音行类型不变；无数据回填即可得到正确结果。

- 实际断言（独立执行）：完整 ID 命中 1 行；带空白 ID 去空白后仍命中 1 行；前缀/子串/未知 ID 列表 0 行、详情 404、导出 0 数据行；跨租户列表 0 行、详情 404；已分配开发者仅见本租户，未分配 Key 不可见；手工插入的无语音表历史聊天行直接读取为 `token_request`，未写库。
- 证据：`evidence/go-projection-race.log`、`evidence/records-padded-1280.png`、`evidence/records-prefix-empty-1280.png`。
- 反例检查：若改成模糊/前缀匹配，命中数断言失败；若靠回填历史行，账本快照与“无写路径”diff 矛盾。

### AC-6 固定回归、真实旅程与独立 QA — **Pass**

> AC 原文：在同一候选上运行项目固定入口 `make verify-change`、真实 Go 服务浏览器旅程和独立 QA；检查 AC→测试映射。`make verify-change` 实际执行并通过（退出 0，无跳过/截断/弱化断言）；本次每项变更行为映射到持久测试；列表、详情、导出三处类型/单位/费用断言使用同一夹具；真实服务旅程经真实会话、真实 Go 进程与临时数据完成；独立 QA 核对同一候选的代码/版本/回执与失败覆盖；无供应商调用、无账表写入、无 schema 变化。

- 固定回归（同候选回执）：`make verify-change` exit 0；5 组全 exit 0；go-relay 组 `-race` 全包 812 个 PASS；`TestConsoleOperationTypeProjection` 6.16s PASS；`TestConsoleRequestIDQueryActualHTTP` 15.56s PASS；前端 29 文件/198 测试通过；浏览器 quick 在 1280/1440/390 通过。唯一 SKIP 为 `TestConsoleClockRecoveryWorker`（子进程专用入口，父用例已执行并通过），与本次 AC 无关。
- 独立 QA：本报告 + 独立 Go 定向回归（`-race`）、独立 `make console-test`、独立 1280 真实服务浏览器旅程与截图。
- 真实供应商组 `REAL_*` 均 `not_run/private_config_absent`：本轮非目标，且不构成供应商验证结论。
- 证据：`evidence/verify-change-receipt-excerpt.log`、`evidence/console-test.log`、`evidence/go-projection-race.log`、`evidence/browser-mcp-1280.log`。

## 5. 核对架构审查基线处置

- 回执 `baseline_findings=0`、`regressions=0`、`unresolved=0`、`advisories=0`，模型盘点 `model_called=true`/`no_findings`；无基线架构发现需要处置，也没有本轮引入的架构回归。
- 代码 diff 未改 `architecture.json`、包边界或依赖方向；架构说明文档同步了 `operation_type` 派生规则与 CSV 末列契约。
- 语音来源架构调整按任务要求不在本期，未在本报告下结论。

## 6. 独立执行记录

| 检查 | 命令/工具 | 结果 | 证据 |
|---|---|---|---|
| 定向 Go 投影与费用回归（含 -race） | `go test ./internal/relay -race -count=1 -v -run '^(TestConsoleOperationTypeProjection|TestConsoleRequestIDQueryInProcess|TestConsoleSummariesExportFeeStatus|TestConsoleSummariesInProcess)$'` | PASS（ok 14.665s） | `evidence/go-projection-race.log` |
| 前端组件与静态检查 | `make console-test`（errorcodes + tsc + vitest） | exit 0；29 文件 / 198 测试通过 | `evidence/console-test.log` |
| 真实 Go 服务 1280 浏览器旅程 | 项目浏览器 run(scope=1280) | exit 0；`console-real-go-ui` passed；记录列表/详情新断言执行 | `evidence/browser-mcp-1280.log` |
| 同候选固定回归 | `make verify-change`（节点 tests 执行 6 回执） | exit 0；5 组全通过；source/candidate unchanged | `evidence/verify-change-receipt-excerpt.log` |
| 同候选架构审查 | 节点 code_review 执行 7 回执 | exit 0；0 发现/0 未决 | 回执字段见 §2 |

说明：QA 会话沙箱禁止本地监听（`listen EPERM`），因此未在 QA 会话重跑 `TestConsole*ActualHTTP`；该组已由自动化回归在宿主以同一候选实际执行并通过（含 `TestConsoleRequestIDQueryActualHTTP`）。QA 的 Go 定向检查均使用进程内 production handler，无需绑定端口。

## 7. 缺陷

无新增、复发或未关闭缺陷。P0/P1：0；P2/P3：0。

## 8. 未执行与环境限制

| 项 | 状态 | 说明 / 替代证据 |
|---|---|---|
| QA 会话重跑 ActualHTTP 用例 | Not Run | 沙箱禁止本地监听（EPERM）；同候选宿主回归已实际执行并通过（`TestConsoleRequestIDQueryActualHTTP` PASS） |
| 390/1440 独立重跑 | Not Run | 同候选回归 quick 已在 1280/1440/390 通过；本次新增列为表格横向滚动内列，root 无横向溢出断言由该回执覆盖 |
| 真实供应商 `REAL_*` | Not Run | `private_config_absent`；本轮非目标，不作为供应商验证 |
| G112 `ledger-sample.json` 外部快照对照 | Not Run | 材料未提供；以“无写路径 diff + 读取前后账本不变量 + 费用状态回归”替代（见 AC-4） |
| 语音来源架构调整 | 范围外 | 任务要求单独复核，本报告不覆盖 |

## 9. 阶段边界

- 本期正确性：聊天/语音操作类型在列表、详情、导出一致，费用与账务口径不变，精确 ID 与可见范围不变。
- 后续独立变更：历史 chat/embeddings 精确区分需在受理时持久化请求时能力（设计 D-1 已记录，不在本期）。
- 语音来源架构（克隆/设计/系统音色绑定、解析、路由、provider 适配）另行复核。

## 10. 环境恢复

- 测试与浏览器运行均使用隔离临时数据目录与临时端口策略；未接触用户配置的上游或数据。
- 临时文件位于 `test-results/`（已被 Git 忽略）：`test-results/qa-exec-8/` 与项目浏览器回执 `test-results/verification/20261205T085019Z-4112616035/`。
- 未修改、移动或删除开发节点证据；`development/evidence/` 四张前后截图保持原路径。
- 未提交、未推送、未合并；数据库/账本无写入。

## 11. 质量趋势

- 关闭：G1（聊天被标语音）、G2（列表/导出缺操作类型）、G3（缺少聊天行与三视图一致回归）均已由同候选回归与独立验证关闭。
- 新增：无。
- 复发：无。
- 自动化沉淀：混合夹具 `TestConsoleOperationTypeProjection`（8 个精确 ID、三视图对账、账本不变量）、精确 ID 场景扩展、React 组件用例、浏览器列表/详情/CSV 断言。
- 剩余风险：按位置解析 CSV 的消费者会看到末列后移（`fee_status` 仍为末列，契约已更新）；历史 embeddings 中性显示为“Token 请求”为设计已记录的诚实回退；G112 样例缺失（不影响 AC）。
- 相对上轮：该缺陷从“根因已定位、无三视图覆盖”提升为“根因修复 + 持久回归 + 真实服务旅程通过”；质量提高。

## 12. Go / No-Go

**Go。** AC-1～AC-6 全部验证通过；无 P0/P1；固定回归与架构审查同候选通过；无未决验收问题。已知限制与替代证据见 §8，均为非阻塞且已披露。

## 13. 证据清单（本目录）

- `acceptance-report.md`（本报告）
- `evidence/go-projection-race.log`
- `evidence/console-test.log`
- `evidence/browser-mcp-1280.log`
- `evidence/verify-change-receipt-excerpt.log`
- `evidence/records-full-id-1280.png`
- `evidence/records-detail-1280.png`
- `evidence/records-padded-1280.png`
- `evidence/records-prefix-empty-1280.png`
- `evidence/speech-async-ledger-1280.png`

所有金额、请求 ID、租户/Key 标识均为受控测试数据；不含凭据、完整 Key、提示词/补全内容或语音原文。
