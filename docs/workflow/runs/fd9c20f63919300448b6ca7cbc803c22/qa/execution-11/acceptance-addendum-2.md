# 独立验收补充报告（No-Go）：同版宿主持续负载出现候选 503 存储失败

- Run：`fd9c20f63919300448b6ca7cbc803c22`；节点 qa；执行 11；日期 2026-12-05（UTC 11:41 左右观测）
- 关系：本文件更新 `acceptance.md` 的结论。原报告“证据缺口、暂不判定性能”的前提已因宿主回执改变；**最终结论为 No-Go**。原报告与开发旧证据保留原路径，未覆盖。
- 输入：宿主基线完整回执 `test-results/host-issue192-90iedc8b/baseline-seed-10000/`；宿主候选运行日志 `…/optimized-seed-10000/runner.log`（读取时仍在追加，round 3 进行中）；用户对原始样本持续 503 的确认；两端 snapshot 与文件指纹。
- 产物：本报告、`evidence/host-baseline-verified-extract.txt`、`host-optimized-failure-extract.txt`、`storage-failure-path-analysis.txt`。

## 1. AC-1.1 改前基线：已满足

宿主在 `f9c1860` + 同夹具哈希（与 `baseline-source.txt` 一致）上完整跑完六臂。QA 复核 receipt 中每个文件的大小与 sha256 全部一致，`snapshot.json` 的 sha256 与 receipt 的 `snapshot_sha256` 一致。

| 轮次 | 直连 RPS | 网关 RPS | 网关/直连 | 网关 P95 | 网关成功 | 行数（requests） |
|---|---|---|---|---|---|---|
| 1 | 390.67 | 66.22 | 16.9% | 379.48 ms | 3973/3973 | 14612 |
| 2 | 390.67 | 45.90 | 11.7% | 513.11 ms | 2754/2754 | 18005 |
| 3 | 390.92 | 36.97 | 9.5% | 628.44 ms | 2218/2218 | 20862 |

中位吞吐 45.90 vs 390.67（11.7%），P95 增量中位数 461.69 ms，逐轮继续变慢，`degraded_observed=true`。**AC-1.1 的“基线实际记录降速”成立**，基线文件与指纹可复核。

## 2. AC-2 候选持续负载：失败

候选 round 1 直连臂健康，网关臂出现存储失败后持续 503；round 2 网关 0 成功。原始日志摘录与快照 hash 见 `host-optimized-failure-extract.txt`。

| 轮次 | 臂 | 尝试数 | 成功 | 成功率 | 成功吞吐 | P50 / P95 | 上游 P50 |
|---|---|---|---|---|---|---|---|
| 1 | 直连 | 23,460 | 23,460 | 100% | 391.00 RPS | 51.21 / 51.40 ms | 50.99 ms |
| 1 | 网关 | 434,047 | 5,538 | **1.28%** | **92.30 RPS（直连的 23.61%）** | 1.51 / 3.25 ms | 50.04 ms |
| 2 | 直连 | 23,460 | 23,460 | 100% | 391.00 RPS | 51.20 / 51.39 ms | 50.99 ms |
| 2 | 网关 | 620,097 | 0 | **0%** | **0.00 RPS** | 1.56 / 3.18 ms | 0.00 ms |

逐项判定：

- **AC-2.1 成功率达到 99%**：失败。round 1 仅 1.28%，round 2 为 0%。
- **AC-2.2 每轮成功吞吐 ≥ 直连中位数 70%**：失败。round 1 为 23.61%，round 2 为 0%。按 AC-2.2“任一轮低于 70% 即不得通过”，无需等待剩余轮次即可判定。
- **AC-2.3 P95 增量 ≤100 ms**：**不可按报告的 3.25 ms 判通过**。该 P95 由约 1.5 ms 的失败 503 主导，不是成功请求的尾延迟；若机械相减会得到 −48.15 ms 的假“改善”。本轮不能给出有效的 P95 达标结论。
- **AC-2.4 库增长与逐轮稳定性**：不成立。round 2 已从部分失败恶化为完全不可用，谈不上第 3 轮相对第 1 轮的稳定；行数与轮后账务需以最终回执为准，但不会改变失败判定。

候选其余轮次与最终六臂、原始样本、文件指纹按用户说明随后附到同一 Run；当前结论不依赖它们，收到后用于根因与账务复核，而不是改判达标。

## 3. 功能失败与公开错误

- 原始运行日志在 19:37:02–19:37:03 出现 **18 行 `storage_write_failed`**，之后没有更多存储日志；round 1 网关共 428,509 次尝试未成功，round 2 全部 620,097 次未成功，P50 约 1.5 ms——符合“少量写失败后进入快速 503 短路”的形状。
- 代码路径复核（详见 `storage-failure-path-analysis.txt`）：
  - 每个非健康请求先执行 `advanceClock` 的时钟写；失败即 `storageFailure()`，把 `degraded` 置为**粘性 true**，返回 503。
  - `degraded=true` 后，`serveGeneration` 在准入与上游之前直接返回 503。
  - 公开错误结构（以代码为准）：HTTP 503，`type=relay_error`，`code=storage_unavailable`，
    `message="Request could not be completed: storage_unavailable"`；`advanceClock` 失败时 `request_id` 为空，`serveGeneration` 短路时带生成的 request_id。原始 JSONL 在宿主，需以最终回执确认逐请求字段。
- **根因尚未确定**：`storageFailure()` 丢弃底层错误，只打印固定字符串，现有回执没有 SQLite 错误码/信息，无法区分 `SQLITE_BUSY`、context deadline、I/O 错误或连接失效。代码中 `Start`/`Finish` 使用 2 s context 超时，数据库为单连接、`synchronous=FULL`+WAL；本候选在 `admissions` 上新增 9 个索引并新增 `requests_time`，写放大显著高于基线 schema 12。以上是待验证假设，不是结论。
- 直接臂 100% 成功、上游中位 50 ms，基线同夹具 100% 成功，说明不是夹具、直连或上游问题；失败位于候选网关的持久化路径，并由粘性 degraded 放大为持续不可用。

## 4. 候选范围与指纹

- 宿主 `snapshot.json`：`baseline=f9c1860`、`candidate_seq=9`、720 个源文件；基线夹具 5 个覆盖文件、前端 5 个产物、QA 抽查的 17 个关键源码 sha256 与当前工作树全部一致；基线 receipt 的文件 sha256/bytes 与 snapshot 全部复核通过。
- 候选 `runner.log` 为仍在追加的部分文件；本次摘录的 sha256/bytes 是快照，不是最终指纹；最终六臂与指纹由用户随后附入同一 Run。
- 未发现源码漂移或候选与回执不一致。

## 5. 其他 AC 状态（未因本次失败改判）

| AC | 状态 | 说明 |
|---|---|---|
| AC-1.2 | 部分 | 基线 phase profile 已产出；候选 CPU top 为失败窗口的诊断数据，不作为达标阶段剖析。 |
| AC-1.3 | 通过 | 改前/改后计划已独立复现且字节一致。 |
| AC-3.1/3.2 | 通过 | 计划测试与独立计划证据通过；但写放大问题需研发评估，不能以计划通过代替持续负载达标。 |
| AC-3.3 | 通过（范围） | 仍为索引/查询/夹具范围；若修复需改写入路径，需说明最小性与对语义的影响。 |
| AC-4.1 | 通过 | 万级精确查询与隔离（QA InProcess + 宿主 ActualHTTP 回执）。 |
| AC-4.2 | 既有语义通过；轮后断言**未验** | 持续负载失败，轮后账务断言未产出；修复后必须重跑。 |
| AC-4.3 | 通过 | 三视口与 QA 1280 旅程通过。 |
| AC-5 | 通过 | 迁移守恒与失败回滚用例通过。 |
| AC-6.1/6.2 | 部分/通过 | 固定入口回执通过；性能与轮后证据因本次失败不完整。 |
| AC-6.3 | 未完成 | 需修复后的同条件复测。 |

## 6. 缺陷分级

**P1（阻塞）**：候选网关在固定 50 ms、20 并发持续负载下出现 `storage_write_failed` 并进入粘性 degraded，随后对所有调用返回 503 `storage_unavailable`；round 1 成功率 1.28%、round 2 为 0%，核心调用旅程不可用，且强制 AC-2 失败。基线同条件 100% 成功，属候选引入/放大的功能与性能回归。修复前 No-Go。

## 7. 交研发的下一步

1. **先在现有隔离夹具复现第一个持久化失败**，取得底层 SQLite 错误（code/extended code/message）与失败操作（`advanceClock` 时钟写、`Start` 插入、`admitWith` 事务、`Finish` 更新+结算等）。用临时诊断包装 `storageFailure`/调用点记录 `err`、操作名、耗时与是否命中 2 s context deadline；不得永久记录凭据、提示词或本机路径。
2. 从原始 JSONL 提取失败边界前后的逐请求 status、`error.code`、`request_id`，确认公开字段与首次失败时刻；保留限额、记账、防重复和性能断言，不放宽门槛。
3. 量化单连接 + `synchronous=FULL` 下的写延迟/排队与写入放大，判断 schema 13 在 `admissions` 的 9 个索引（及 `requests_time`）是否把 `Start`/`Finish` 推到 2 s 超时；修复必须保留 AC-3 的计划收益与账务一致性。
4. 复核“一次瞬时写失败即永久 degraded”的语义：若属于预期，需说明恢复路径；若不应永久降级，应在不削弱健康/503 契约测试的前提下修正。
5. 修复后在可绑定端口的宿主重跑基线与候选各三轮，交付全部六臂、逐请求 JSONL、rounds/summary/phase/CPU、receipt 与文件指纹；QA 将独立核对成功率、吞吐、P95（仅成功请求）、行数增长、轮后账务与计划。
6. 不得用失败请求的低 P95、失败轮次的部分成功数或 SQL 计时替代 AC-2。

## 8. 产物

- `qa/execution-11/acceptance.md`（原报告，保留）
- `qa/execution-11/acceptance-addendum-2.md`（本报告，最终 No-Go）
- `qa/execution-11/evidence/host-baseline-verified-extract.txt`
- `qa/execution-11/evidence/host-optimized-failure-extract.txt`
- `qa/execution-11/evidence/storage-failure-path-analysis.txt`
- 既有独立复跑证据（plans/SQL/Go/浏览器/回归摘录）仍在 `qa/execution-11/evidence/` 原路径。
