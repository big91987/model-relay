# 【产品功能】请求 ID 精确查询复验补齐：精确命中、可理解空态与错误后恢复

此前「调用日志」已有 Request ID 筛选，但只有完整 ID 能返回 1 行这一条证据：没有证明部分 ID 不会模糊命中，粘贴带首尾空格的 ID 会静默 0 行，无匹配与「范围无数据」共用同一句文案，时间筛选非法时页面还会把筛选表单一起替换掉、用户只能重试同一个非法值。现在管理员在「调用日志」输入完整请求 ID 会且只会得到该请求的一行，可直接打开详情核对；前后空格被忽略；只输入前缀得到 0 行和 ID 专属说明；非法时间给出可读错误并保留表单，改正后查询恢复。关联 Issue：[#92](https://github.com/big91987/model-relay/issues/92)（批次 #81 需求 11；依赖需求 01 已由 #110 / PR #140 合入；本任务先复验 #25 既有能力，只补实际缺口）。

## 改了什么

### 后端（Go）

- `internal/relay/console_reports.go`：四个等值筛选（model / key / state / request_id）与 `from` / `to` 取值后 `strings.TrimSpace`；trim 后为空按「该筛选未填写」处理。查询仍为 `r.id=?` 精确等值，不是 `LIKE` 或子串匹配；时间仍按 RFC3339Nano 解析，trim 后非法仍返回既有 400 `invalid_time_filter`。用量分析与 CSV 导出共用同一 `where`，口径随之一致。按 ID 详情路径段不变（UI 回传服务端签发的干净 ID）。
- 未新增端点、未改权限模型（`reportScope` 不变）、未改详情字段、错误码集合、导出格式或数据库 schema；`architecture.json` 无需更新。

### 前端（React 控制台）

- `web/src/features/records.tsx`：把 `<FilterForm />` 移出 `AsyncBody`，错误分支只替换结果区；读取失败时筛选表单保留被拒绝的值并可编辑，旧行仍不会作为当前事实展示。新增 `RecordsTable`，以服务端 `report.total` 和 trim 后的激活筛选选择空态：仅 `request_id` 激活且 0 条 → 「未找到该 Request ID 对应的请求，请确认 ID 完整无误」；其他/多筛选 → 「当前筛选条件下无匹配请求，请调整或清空筛选后重试」；无筛选 → 沿用缺省文案。筛选提交仍回第 1 页。
- `web/src/shared/ui.tsx`：`DataTable` 新增可选 `empty` 文案参数，缺省仍为「当前范围暂无数据」，所有既有调用方行为不变（表内客户端搜索无命中仍用缺省文案）；`FilterForm` 提交前对字段 trim，纯空白按未填写传递。程序化导航（「查看同 Request ID 日志」）不经过该提交点，行为不变。

### 测试

- `internal/relay/console_request_id_query_test.go`（新增）：`TestConsoleRequestIDQueryInProcess` / `TestConsoleRequestIDQueryActualHTTP` 双模式，使用隔离临时存储、受控时钟与受控测试上游，覆盖精确命中、前缀/中间子串 0 行、详情 404、trim 与纯空白、非法时间 400、跨租户与开发者正反例、成功 / SSE / failover 多尝试 / 终态失败逐 ID 边界、ID × 时间窗与 state/model AND、用量分析与 CSV 导出。
- `web/tests/records-request-id.test.tsx`（新增，9 例）：trim、纯空白、ID 专属空态且无旧行、通用筛选空态、缺省空态、筛选回第 1 页、导出携带筛选、读取失败重试，以及非法时间错误后表单保留 `not-a-time`、改正后恢复 1 行。
- `tests/browser/console.mjs`：合并 main 侧既有旅程（SSE / 取消、`selectOption('model-'+width)`、主题组、`eleven-pages` coverage）与本任务 records 断言块，保留双方内容、无冲突标记；新增完整 ID → 1 行 → 详情标题含 ID、带空格仍 1 行、8 字符前缀 → 0 行 + ID 专属空态、非法时间 → 可读错误 + 表单可改正恢复，并截图。coverage 文案追加 `records request-id exact query with empty state and invalid-time recovery`。

## 改动前后

证据均为真实 Go 服务 + 明确标注的受控测试上游（`provider=controlled_http_not_supplier`），平台管理员 `admin · 平台管理员`，主题「跟随系统」（实际渲染浅色）。改动前为 main `0a6874c` 的交互（研发在候选上临时回退该修复取得，接口、数据、视口与场景不变），改动后为候选工作树；独立 QA 在同一场景另行复跑。测试数据：旅程内一次真实受控代理请求生成的完整 Request ID（每次运行随机，形态一致，截图中可见）；非法时间填入 `not-a-time`；前缀取该 ID 前 8 个字符。

### 场景一：非法时间筛选失败后的恢复（本轮 P1 D1）

| 视口 | 改动前（研发，main 交互） | 改动后（研发交接） | 独立 QA 同场景复核 |
| --- | --- | --- | --- |
| 1280px | ![改动前 1280：只剩错误与「重试读取」，筛选表单消失](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/development/evidence/before/records-invalid-time-1280.png?raw=true) | ![改动后 1280：保留 Request ID 与 not-a-time 表单，可改正](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/development/evidence/after/records-invalid-time-1280.png?raw=true) | ![QA 1280：错误后表单仍在且可编辑](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-invalid-time-1280.png?raw=true) |
| 390px | ![改动前 390：筛选表单消失，仅错误与重试](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/development/evidence/before/records-invalid-time-390.png?raw=true) | ![改动后 390：表单保留，页面无横向溢出](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/development/evidence/after/records-invalid-time-390.png?raw=true) | ![QA 390：错误后表单仍在且可编辑](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-invalid-time-390.png?raw=true) |

独立 QA 另有 1440px 同场景：[错误恢复 1440](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-invalid-time-1440.png?raw=true)。

### 场景二：部分 ID 无匹配时的空态

| 视口 | 改动前（研发，main 交互） | 改动后（研发交接） | 独立 QA 同场景复核 |
| --- | --- | --- | --- |
| 1280px | ![改动前 1280：8 字符前缀显示通用的「当前范围暂无数据」](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/development/evidence/before/records-prefix-empty-1280.png?raw=true) | ![改动后 1280：显示「未找到该 Request ID 对应的请求，请确认 ID 完整无误」](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/development/evidence/after/records-prefix-empty-1280.png?raw=true) | ![QA 1280：ID 专属空态，0 行](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-prefix-empty-1280.png?raw=true) |
| 390px | ![改动前 390：通用空态](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/development/evidence/before/records-prefix-empty-390.png?raw=true) | ![改动后 390：ID 专属空态](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/development/evidence/after/records-prefix-empty-390.png?raw=true) | ![QA 390：ID 专属空态，0 行](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-prefix-empty-390.png?raw=true) |

独立 QA 另有 1440px 同场景：[前缀空态 1440](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-prefix-empty-1440.png?raw=true)。

### 场景三：完整 ID 命中、带空格重查与详情直达（独立 QA 三视口）

| 场景 | 1280px | 390px | 1440px |
| --- | --- | --- | --- |
| 完整 Request ID → 恰好 1 行 | ![QA 1280：完整 ID 1 行](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-full-id-1280.png?raw=true) | ![QA 390：完整 ID 1 行](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-full-id-390.png?raw=true) | ![QA 1440：完整 ID 1 行](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-full-id-1440.png?raw=true) |
| 首尾带空格的完整 ID → 仍 1 行 | ![QA 1280：padded 仍 1 行](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-padded-1280.png?raw=true) | ![QA 390：padded 仍 1 行](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-padded-390.png?raw=true) | ![QA 1440：padded 仍 1 行](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-padded-1440.png?raw=true) |
| 行内「详情 / 核对」→ 标题含该 ID | ![QA 1280：详情标题含 ID](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-detail-1280.png?raw=true) | ![QA 390：详情标题含 ID](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-detail-390.png?raw=true) | ![QA 1440：详情标题含 ID](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-r17-records-detail-1440.png?raw=true) |

## 如何验证

### 复现步骤（真实 Go 服务）

1. 在候选分支（基线 main `0a6874c`）用可绑定本地端口的宿主机执行项目固定增量回归 `make verify-change`，保留完整未截断日志；本次选中的组为 `core`、`go-relay-reports`、`node-frontend`、`node-react-components`、`browser-console-quick`。
2. 以平台管理员登录真实 Go 服务控制台，进入「调用日志」。
3. 在 Request ID 输入框粘贴一条完整请求 ID →「筛选」：列表恰好 1 行且为同一 ID；点行内「详情 / 核对」，弹层标题「请求详情 · ID」含该 ID。
4. 在同一 ID 前后加空格重查：仍为 1 行。
5. 改填该 ID 前 8 个字符：0 行，并显示「未找到该 Request ID 对应的请求，请确认 ID 完整无误」。
6. 清空 Request ID、在「起始 UTC 时间」填 `not-a-time` →「筛选」：显示可读的「读取失败：时间筛选无效。旧数据未作为当前事实展示。」、0 行，筛选表单仍在且时间为 `not-a-time`；清空时间再「筛选」：恢复 1 行并可再次打开详情。
7. 相邻面：筛选状态下的「导出筛选」仍携带当前 Request ID；分页显示「第1页 · N条」；清除筛选后空范围回到缺省文案。

### 实际执行结果（同版证据）

候选内容为工作树指纹 `c0d1ffe0e182d8a2a5da234265008be3878224d389a747a317f609c7c1fa3c8d`（246 文件，head `0a6874c`，未提交）；架构审查候选快照为 `1dd227bf99ee97f288713eafcc71f477d9f16d53`，QA 已逐文件核对 4 个修改 + 2 个新增项目文件与该工作树 sha256 一致。

| 门禁 | 回执 | 结果 |
| --- | --- | --- |
| 固定增量回归 | tests 执行 15，命令修订 50，基线 `0a6874c`，增量范围，日志 826,873 字节、未截断，执行 2026-12-02T07:36:43Z–07:40:54Z | **exit 0**：`GATE_END exit=0 failed_commands=0`、`source_unchanged=true`、工作树指纹前后同为 `c0d1ffe0…`。5/5 组通过：`core`（format-check / vet / build）、`go-relay-reports`（`MODULE=reports`，91.9s，含 `TestConsoleRequestIDQueryInProcess` PASS 11.07s、`TestConsoleRequestIDQueryActualHTTP` PASS 11.08s）、`node-frontend`（70/70）、`node-react-components`（20 文件 / 100 用例，含新增 9 例）、`browser-console-quick`（1280 / 1440 / 390 全部 `result=passed`，`provider=controlled_http_not_supplier`） |
| 架构审查 | code_review 执行 16，命令修订 48，候选 `1dd227b` | **exit 0**：`architecture_model_status=no_findings`，`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`，`model_called=true`（1/1），`source_unchanged=true`，archcheck exit 0 |
| 独立 QA | qa 执行 17，[复验报告](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/qa-report-exec17.md)，[原始日志](https://github.com/big91987/model-relay/blob/workflow/c366d74881a070217f5a70d8aec6b652/docs/workflow/runs/c366d74881a070217f5a70d8aec6b652/qa/evidence-exec17/qa-runs-exec17.log) | **Go**：AC-1～AC-6 全部通过，上轮 P1 D1（AC-2d 非法时间错误恢复）关闭，无新增/复发缺陷。独立 Go in-process 受控 HTTP 回归 `TestConsoleRequestIDQueryInProcess` PASS（0.96s）；独立前端组件 9/9 PASS；独立真实 Go 服务浏览器旅程 390 / 1280 / 1440 三视口全部 passed。QA 启动与结束工作树指纹均为 `c0d1ffe0…`，与固定回归回执一致 |
| 人工确认 | approval 执行 18 | 已核对同版固定增量回归、架构审查与独立 QA 结论，按批次交付授权确认继续流程 |

历史说明：上一轮独立 QA 判定 D1/P1（非法时间读取失败后表单被错误态整体替换）；研发执行 14 修复并补 1 条组件持久用例与真实服务浏览器断言，本轮固定回归与独立 QA 均在同一候选上关闭该缺陷。

## 说明与限制

- **受控测试上游，不是真实供应商。** 所有成功、SSE、多尝试、失败与权限证据来自明确标注的隔离测试上游（`provider=controlled_http_not_supplier`），不代表真实厂商集成。真实供应商不在本任务范围；未使用或归档任何凭据、样音或用户数据。
- **精确性口径。** 列表筛选为 `r.id=?` 等值，不含 `LIKE`、通配符或子串；本 PR 未改变该语义，只补 trim 与证据。前缀/子串 0 行、前缀作为详情路径 404 均已实测。
- **空态范围。** 仅「仅 Request ID 激活」时使用 ID 专属文案；多筛选用通用文案；无筛选与表内客户端搜索无命中保持原文案，避免影响用量分析等其他列表页。
- **固定回归以宿主执行 15 为准。** 研发会话沙箱禁止本地端口绑定与部分临时目录写入（`mkstemp` / `bind: operation not permitted`），研发未把本会话失败当作断言失败；执行 15 的完整未截断日志是固定回归依据。QA 会话同样禁止本地绑定，其独立 `TestConsoleRequestIDQueryActualHTTP` 重跑报 bind EPERM（Blocked，非断言失败），已用同场景独立 in-process 重跑 + 同版宿主 ActualHTTP PASS 覆盖同一不变量。
- **报告范围。** 本轮真实供应商、模糊搜索、新端点、导出格式变更均为非目标，未执行也不应据此验收。PR 创建不代表已合并或已部署。
- **时间记录。** Issue 创建以 GitHub 时间为准；固定增量回归 2026-12-02T07:36:43Z–07:40:54Z；独立 QA 2026-12-02T07:41Z–07:48Z；PR 创建、合并与部署由平台流程按实际发生记录。

## 待确认事项

- **合入前核对**：需确认最新 main 与候选无冲突，并确认合并对象使用与上述回执同版的工作树内容。本 PR 由平台连接器创建，创建不等于合入。
- **合并与部署**：合并、部署分别记录；部署后按既有入口核对合并提交、制品与 `healthz` 版本，再复跑一次调用日志精确查询主链。真实供应商验证需用户通过受支持私有配置提供凭据，当前不在本任务范围。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
