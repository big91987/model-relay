# 独立验收报告（第二轮复审）：在 Playground 安全选择已有网关 Key（Issue #171）

- Run：`32c3da0cad76b75e671219a8bf745162`；节点 qa；执行 18；日期 2026-12-03
- 被验候选：分支 `workflow/32c3da0cad76b75e671219a8bf745162`，基线 `main` `7c0e0b970f1860367d393465df2ce32c395446df`，候选为该基线之上的工作树改动（`worktree_diff_sha256=d32f39d79c0ac588d54d0d10e2ad31f85b8baab869266c368e55adc1d16127f8`）
- 上一轮报告：`qa/acceptance-report.md`（执行 14，结论「验收问题需处理」，阻塞项 F1、建议 F2）
- 结论：**验收通过**。研发执行 15 只补测试、未改产品代码；F1（React 列表读取失败/空列表）与 F2（Go 列表只读性）已关闭。固定回归、架构审查同版回执均通过；本轮独立复跑 React 定向、Go 定向与三视口真实 Go 服务浏览器旅程全部通过。交人工确认。
- 证据目录：`qa/evidence/round2/`（本轮独立日志、三视口浏览器 JSON/截图、回执摘要）；同版回执保留在 `test-results/verification/20261202T191437Z-3208378588/`。

## 1. 回执与候选一致性

| 回执 | 版本/范围 | 结果 | 核对结论 |
|---|---|---|---|
| tests 执行 16（命令版本 50，exit 0） | base `7c0e0b9…`，worktree `d32f39d7…`，`source_unchanged=true`、`candidate_unchanged=true` | `make verify-change` 实际执行 `full-quick`（format-check、go mod verify、vet、quick-go-test、build、frontend-test、browser-quick）与 `go-relay` 全量 race，全部 exit 0；GATE_END exit 0、failed_commands 0、日志未截断 | 与研发交接口径一致。日志含 `TestPlaygroundSelectedKeyInProcess`（12.83s）、`TestPlaygroundSelectedKeyActualHTTP`（宿主真实监听，13.80s）、`TestConsoleKeyCollectionContract`、`TestConsoleIdentityAndKeys`、`TestMeteringUndispatchedInProcess` 均 PASS；前端 22 文件 134 项（playground.test.tsx 31 项）；browser-quick 1280/1440/390 全 passed。详见 `qa/evidence/round2/qa-receipt-summary-round2.txt` |
| code_review 执行 17（命令版本 48，exit 0） | candidate `36dc3687…`，base `7c0e0b9…`，`source_unchanged=true` | `architecture_model_status=no_findings`，`model_called=true`（1/1），`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、archcheck exit 0 | 无新增或遗留架构 finding；架构处置 `candidate_snapshot=d96eae3d…`，与上一轮已验产品快照相同（`harness-output/architecture-disposition.json`） |
| 候选一致性 | — | — | 架构快照覆盖 10 个产品代码/架构文档路径，与上一轮相同；测试文件不在架构快照内。文件时间也显示产品源停在 02:28–02:52、测试文件 03:13，固定回归在 03:14–03:27 对同一工作树执行。故本轮产品行为与上一轮独立验收通过的候选一致，本轮变化仅为测试覆盖 |

本节点未改产品代码，只写 `docs/workflow/runs/.../qa/` 与 Git 忽略的 `test-results/`。

## 2. 上一轮发现关闭情况

### F1（AC-8）React「列表读取失败」与「无可用 Key」覆盖 —— 已关闭

- 位置：`web/tests/playground.test.tsx:891-936`，位于既有「Playground 选择已有 Key」describe 内，进入 Vitest 自动发现。
- 用例 1「读取 Key 列表失败时显式报错并保持在选择来源，重新读取后恢复」：首次 `tenants/<tenant>/keys` 读取 reject → 断言错误「读取 Key 与模型失败」、占位「读取失败，请重试」；来源仍为「选择已有 Key」、手输框禁用、无部分列表；点击「重新读取 Key 与模型」后第二次读取成功、列表恢复（keyLoads=2）。
- 用例 2「没有可用 Key 时不提供部分选择，发送给出提示且不发起网关请求」：`keys=[]` → 仅占位选项；直接提交表单后显示「请先选择可用的 Key」，fetch 零调用、零调用轮。
- 独立复核：本轮执行 `vitest run --reporter=verbose web/tests/playground.test.tsx` → 31/31 PASS，verbose 日志逐条列出上述两项 PASS；`tsc --noEmit` 通过。日志 `qa/evidence/round2/qa-vitest-playground-round2.log`。

### F2（AC-1/AC-8）Go 列表读取只读性 —— 已关闭

- 位置：`internal/relay/console_playground_test.go:169-183、250-257、529-541`。`playgroundAccountingRows` 统计 `requests`、`admissions`、`charge_entries`、`usage_reconciliations`。
- 断言：首次读 Key 列表前四表均为 0、读后不变；已有成功/拒绝调用记录后再读列表，四表计数仍不变。
- 独立复核：本轮执行 `go test -race -count=1 -run TestPlaygroundSelectedKeyInProcess -v ./internal/relay` → PASS（12.22s）。日志 `qa/evidence/round2/qa-go-targeted-round2.log`。

## 3. AC 验收矩阵

证据类型：`独立实测`=本轮亲自执行；`同版回执`=固定回归/架构回执复核；`复用`=上一轮已独立验证且本轮产品快照未变。

| AC | 结果 | 证据 |
|---|---|---|
| AC-1 安全 Key 列表与作用域 | **通过** | 复用上一轮独立负例（平台管理员/租户管理员/被指派与未指派开发者/财务观察者/跨租户/未知 Key/平台未选租户；列表仅安全字段、无 digest/原 Key）；新增 F2 只读断言本轮独立 PASS；固定回归同版回执覆盖。 |
| AC-2 选择路径原 Key 不出浏览器 | **通过** | 本轮独立浏览器三视口：请求无 `Authorization`、含 `X-Console-Key-ID` 与 CSRF；URL/localStorage/sessionStorage/Cookie/页面文本无原 Key（JSON `no_secret_in_url_or_storage=true`）。上一轮 Go 断言（不读 Bearer、上游无该头、手工 Bearer 仍可用）复用。 |
| AC-3 可调用模型严格服从所选 Key | **通过** | 本轮独立浏览器：Key A 不提供 model2；伪造 Key A + model2 → 403 `model_forbidden` 且上游派发不变；Key B 可调 model2。Go 定向场景（Key A 403/Key B 200/租户授权移除收窄/停用模型/embeddings）本轮 PASS，上一轮扩展负例复用。 |
| AC-4 额度、限流、计量与日志归属 | **通过** | 本轮独立浏览器：同 Request ID 日志 `key_id`=Key B、输入 3/输出 4/共 7 tokens。同版 go-relay 全量（含 Key 级 calls=1 第二次 429、幂等重放 409、记录/admissions/charge 归属）exit 0；共享受理路径无改动。 |
| AC-5 生命周期、跨租户与重新选择恢复 | **通过** | 本轮独立浏览器：撤销 Key A 后下一次 401 且提示「所选 Key 已失效，请重新选择」；重新读取后 A 消失；改选 B 重发成功、已完成轮保留；跨租户 Key C 401 且响应不泄露其名称/hint/id；「全部租户」提示先选租户。三视口一致（`revoked_status=401`、`cross_tenant_status=401`、`recovered=true`）。 |
| AC-6 真实 Go 服务与浏览器完整旅程 | **通过**（受控上游） | 本轮独立执行项目浏览器工具 390/1280/1440：各起真实生产 handler + 受控 loopback 上游，覆盖选择 → 按 Key 授权 → SSE → 用量/请求 ID → 同请求日志 → 伪造无权模型 403 → 撤销 401 → 重选恢复 → 跨租户 401 → 全部租户提示；`BROWSER_CONSOLE result=passed`，无横向溢出。证据 `qa/evidence/round2/qa-browser-runs-round2.txt`、`qa-browser-select-key-*.json`、`qa-playground-select-key-*.png`。 |
| AC-7 手工路径、一次性展示与相邻行为保持 | **通过** | 本轮浏览器旅程内既有手工/多轮/停止/刷新清空/导出等阶段继续通过；React 既有 Playground 用例 31 项全 PASS。产品代码与上一轮相同，一次性展示/交接代码未改。 |
| AC-8 固定回归、架构审查、独立 QA 与同候选证据 | **通过** | tests 执行 16 与 code_review 执行 17 均为同一候选、exit 0、source_unchanged=true；F1/F2 覆盖缺口本轮关闭并由独立执行确认；独立 QA 三视口旅程与权限负例本轮复核通过。 |

## 4. 界面证据

- 研发前后截图：`development/evidence/before-playground-select-key-{390,1280}.png`（基线 `main`：仅手工 Key 表单）与 `after-playground-select-key-{390,1280}.png`（候选：调用来源单选、已有 Key 下拉、按 Key 授权的模型与来源说明）；本轮对照基线/候选/场景一致，after 无原 Key 显示。研发执行 15 只改测试，未产生新的可见变化，沿用同一场景截图合理。
- QA 独立截图：本轮三视口 `qa/evidence/round2/qa-playground-select-key-{390,1280,1440}.png`，与研发 after 截图控件、文案、状态一致；页面无原 Key。

## 5. 未验项与边界

| # | 项 | 状态 | 说明 |
|---|---|---|---|
| N1 | 真实供应商联调 | Not Run | 未配置私有授权引用；按任务口径记录为未验证。三视口旅程使用受控 loopback 上游，只证明产品行为，不冒充真实供应商通过。 |
| N2 | `TestPlaygroundSelectedKeyActualHTTP` | 同版回执 | 本沙箱可运行 in-process 用例，但监听型用例以宿主固定回归执行 16 实际 PASS（13.80s）为准，回执保留。 |

## 6. 结论与后续

- 产品行为与上一轮一致，未发现缺陷；F1/F2 已关闭。
- 固定回归、架构审查、独立 QA 旅程与同版证据齐备，全部 AC 通过。
- 移交人工确认；无研发返工项。
