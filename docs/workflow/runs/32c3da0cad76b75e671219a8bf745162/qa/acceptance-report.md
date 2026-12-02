# 独立验收报告：在 Playground 安全选择已有网关 Key（Issue #171）

- Run：`32c3da0cad76b75e671219a8bf745162`；节点 qa；执行 14；日期 2026-12-03
- 被验候选：分支 `workflow/32c3da0cad76b75e671219a8bf745162`，基线 `main` `7c0e0b970f1860367d393465df2ce32c395446df`，候选为该基线之上的工作树改动（`worktree_diff_sha256=bb9e38306846d3f9654c2fe9a2fc8b7346feb589047b87635639bde9dae3022e`）
- 结论：**验收问题需处理**。产品行为、权限负例、生命周期恢复与三视口旅程均独立复核通过；AC-8 明确要求的 React「无 Key / 列表读取失败」回归用例缺失，交回研发补齐后复审。
- 证据目录：`qa/evidence/`（独立 Go 日志、三视口浏览器 JSON/截图、回执摘要）；同版回执保留在 `test-results/verification/20261202T185505Z-1035040873/` 与 `harness-output/`。

## 1. 回执与版本核对

| 回执 | 版本/范围 | 结果 | 核对结论 |
|---|---|---|---|
| tests 执行 12（命令版本 50，exit 0） | base `7c0e0b9`，worktree `bb9e3830…`，`source_unchanged=true`，`candidate_unchanged=true` | `make verify-change` 选中并实际执行 `core`、`node-frontend`、`node-react-components`、`browser-console-quick`、`go-relay`，全部 exit 0；GATE_END exit 0、failed_commands 0 | 与研发交接一致；回执日志实际包含 `TestPlaygroundSelectedKeyInProcess`、`TestPlaygroundSelectedKeyActualHTTP`（宿主真实监听）、`TestConsoleKeyCollectionContract`、`TestConsoleIdentityAndKeys`、`TestMeteringUndispatchedInProcess`，均 PASS；React 22 文件 132 项通过；浏览器 1280/1440/390 通过。详见 `qa/evidence/qa-receipt-summary.txt` |
| code_review 执行 13（命令版本 48，exit 0） | candidate `44f1b5b0…`，`source_unchanged=true` | `architecture_model_status=no_findings`，`model_called=true`（1/1 批次），`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、archcheck exit 0 | 研发执行 11 的架构返工（服务端派生 `usable`/`chat_models`、唯一授权谓词、身份复核归身份 seam）在本候选收敛；架构处置报告 `harness-output/architecture-disposition.json` 同快照 `d96eae3d…`、findings 为空 |
| 研发交接 AC→用例（执行 11） | 同候选 | AC-1～AC-7 有 Go/React/浏览器用例；AC-8 声称"待宿主" | 回执已覆盖 Go/React/浏览器；但 React 用例清单与 AC-8 枚举不一致（见 §3 F1） |

版本一致性：本节点开始时工作树与 prepare 基线一致；研发执行 11、固定回归 12、架构审查 13 之间无产品代码改动；QA 只写 `docs/workflow/runs/.../qa/` 与 Git 忽略的 `test-results/`。

## 2. AC 验收矩阵

证据类型：`独立实测`=本节点在当前候选亲自执行；`同版回执`=固定回归/架构回执复核；`静态复核`=代码路径核对。

| AC | 结果 | 证据 |
|---|---|---|
| AC-1 安全 Key 列表与作用域 | **通过**（列表只读性见 F2） | 独立实测：`TestPlaygroundSelectedKeyInProcess` PASS，覆盖平台管理员/租户管理员/被指派与未指派开发者/财务观察者/跨租户/未知 Key/平台未选租户 400；列表投影断言 `usable` 与 `chat_models`、租户暂停/撤销/过期不可用、停用模型与 embeddings 不进 `chat_models`、响应不含 digest/原 Key。独立浏览器：列表只含当前租户 Key、不含跨租户 Key；URL/存储/Cookie 无原 Key；无模型 Key 禁用；「全部租户」提示先选租户。静态复核：GET 列表仅 SELECT（`internal/relay/console_keys.go:230-260`）。 |
| AC-2 选择路径原 Key 不出浏览器 | **通过** | 独立实测浏览器三视口：选择路径请求无 `Authorization`、含 `X-Console-Key-ID` 与 CSRF；URL/`localStorage`/`sessionStorage`/Cookie/页面文本均无原 Key。独立 Go：选择路径不读取 Bearer、上游只收到受控上游凭据且无 `X-Console-Key-ID`；手工 Bearer 直连仍 200 且公共 `/v1` 忽略该头。React：请求形状与 `credentials=same-origin`。 |
| AC-3 可调用模型严格服从所选 Key | **通过** | 独立实测浏览器：Key A 模型下拉不含 model2；伪造 Key A + model2 → 403 `model_forbidden` 且上游派发不变；Key B 可调用 model2。独立 Go：Key B + m2 成功、移除租户授权后 Key A/B 立即 403 且投影同步收窄、停用模型 404、embeddings 400 `model_not_chat`、拒绝零上游派发。 |
| AC-4 额度、限流、计量与日志归属 | **通过**（复用共享受理路径） | 独立 Go：记录/admissions/charge_entries 的 `key_id` 均为所选 Key；Key 级 `calls=1` 第二次 429；同 `Idempotency-Key` 重放 409 带原请求 ID 且不二次派发；不同体复用操作标识 `idempotency_conflict`。独立浏览器：同请求日志 `key_id`=Key B、3/4/7 tokens。租户级限额、并发释放与预算由既有 `admit`/metering 回归（同版 go-relay 全量通过）覆盖，本项未新建旁路。 |
| AC-5 生命周期、跨租户与重新选择恢复 | **通过** | 独立 Go：选中后撤销/过期下一次 401、撤销记录仍归属该 Key；轮换后同一 Key ID 仍 200 且列表 hint 更新；跨租户/未知 Key 401 且 `key_id` 留空；财务/未指派开发者 401、指派后 200、撤指派后再 401；租户暂停 403 `tenant_paused`。独立浏览器：撤销后 401 +「所选 Key 已失效，请重新选择」，重读后 A 消失，选 B 重发成功且已完成轮保留。 |
| AC-6 真实 Go 服务与浏览器完整旅程 | **通过**（受控上游） | 独立实测项目浏览器工具三视口（390/1280/1440），各起真实生产 handler + 受控 loopback 上游：选择 → 按 Key 授权 → SSE → 用量/请求 ID → 同请求日志 → 伪造无权模型 403 → 撤销 401 → 重选恢复 → 跨租户 401 → 全部租户提示；JSON `recovered=true`、`no_secret_in_url_or_storage=true`、无横向溢出。截图见 `qa/evidence/qa-playground-select-key-*.png`；研发前后截图与基线/候选场景相符（before 仅手工表单，after 含来源与 Key 选择）。 |
| AC-7 手工路径、一次性展示与相邻行为保持 | **通过** | 独立浏览器旅程保留手工 Key 两轮/流式/停止/无效 Key/中断/刷新清空/导出及额度拒绝断言并全部通过；React 既有 Playground 用例保留（132 项中）。一次性展示/交接代码未改。 |
| AC-8 固定回归、架构审查、独立 QA 与同候选证据 | **不通过（覆盖缺口）** | 固定回归、架构审查、同候选回执均核对通过（§1）；独立 QA 权限负例与三视口旅程已复核。但 React 组件测试未覆盖 AC-8 明确枚举的「无 Key / 列表失败」，Go 侧列表只读性无自动化断言（F1、F2）。 |

## 3. 发现（需研发处理）

### F1（AC-8，需处理）React 组件测试缺「列表读取失败」与「无 Key（空列表）」覆盖

- 位置：`web/tests/playground.test.tsx:708-916`（`Playground 选择已有 Key` 组）共 7 个用例，覆盖默认手工、服务端派生字段、按 Key 过滤模型、请求形状、失效重选、无请求 ID 的 401、财务/平台未选租户；**没有** Key 列表读取失败或空列表用例。
- 复核命令：`grep -rn "读取 Key 与模型失败\|读取失败，请重试" web/tests` → 0 命中；固定回归 `make console-test` 132 项通过，但同样不含该覆盖。
- 影响：`playground.tsx:471-513` 新增的 `keyChoicesError`、错误文案、`重新读取 Key 与模型` 重试与空列表不可发送是本次新增的失败路径，仅有浏览器成功路径证据，没有持久回归；AC-8 要求「无 Key/无模型/列表失败」，设计 §6.13/§8.2 也要求显式错误 + 重试且不降级。
- 修复建议（无需改产品代码；行为已实现）：在既有 describe 内让 `collection('tenants/tenant-1/keys')` reject，断言显示「读取 Key 与模型失败」与重试按钮、来源仍为「选择已有 Key」不回落手工、点击重试后恢复列表；再以 `keys=[]` 渲染，断言无可用项、发送给出「请先选择可用的 Key」且不发起网关请求。

### F2（AC-1/AC-8，建议同轮补）列表读取只读性缺自动化断言

- AC-1 要求「读取列表不产生调用记录、不改变 Key 用量」；设计 §8.1 计划「读取前后请求数/用量不变」。当前 `TestPlaygroundSelectedKeyInProcess` 只断言列表字段/隐藏 Key，没有比较读取前后的 `requests`/`admissions`/用量。
- 静态复核：GET 列表事务只执行 SELECT（`internal/relay/console_keys.go:230-260`、`fillKeyAvailability`），未发现写入；但缺少可回归的证据。
- 建议：在既有场景中读取列表前后对比 `SELECT count(*) FROM requests`、Key/租户用量（或 `admissions`），断言不变，并确认响应不含摘要/原 Key（后者已覆盖）。

## 4. 未验项与边界

| # | 项 | 状态 | 说明 |
|---|---|---|---|
| N1 | 真实供应商联调 | Not Run | 未配置私有授权引用；本项按任务口径记录为未验证，受控 loopback 上游只证明产品行为，不冒充供应商通过 |
| N2 | `TestPlaygroundSelectedKeyActualHTTP`（本沙箱） | 未在本沙箱执行 | 本沙箱禁止本地监听（`bind: operation not permitted`）；宿主固定回归执行 12 已实际运行并 PASS（12.88s），回执保留 |
| N3 | 研发截图未包含错误/恢复瞬间画面 | 已用断言补齐 | 研发 after 截图覆盖选择与按 Key 授权状态；撤销 401、重选恢复由同一旅程的可见性断言与 JSON `revoked_status=401/recovered=true` 证明，QA 独立复跑一致 |

## 5. 结论与后续

- 产品行为层面未发现缺陷；权限负例、生命周期、恢复、跨租户、日志归属与三视口旅程独立复核通过，架构回执无遗留 finding。
- 阻塞点仅 **F1**（AC-8 明确要求的 React 失败/空列表回归缺失），建议同轮补 **F2**。
- 交回研发补齐测试后，重跑 `make verify-change` 并由独立 QA 复审同一候选；F1/F2 关闭且 AC-8 有对应回执后移交人工确认。
