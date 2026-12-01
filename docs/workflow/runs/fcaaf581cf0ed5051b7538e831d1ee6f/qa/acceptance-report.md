# Issue #150 独立验收报告：控制台多轮流式聊天 Playground

> 日期：2026-12-02（QA 节点执行 10）
> 仓库/分支/Commit：model-relay；候选分支 `workflow/fcaaf581cf0ed5051b7538e831d1ee6f`；HEAD `7bba96c674c9b8e8aeef2bed32661ca79e64be89`（main 快进后，含选测修复 PR #148/#151）；候选改动为工作区未提交变更（9 个修改文件 + 新增 `web/tests/playground.test.tsx`），与固定门 change-diff 完全一致
> 部署制品与环境：真实 Go 服务 in-process production handler（运行版本 `console-controlled-verification · schema 5`）+ 受控回环上游（`controlled_http_not_supplier`，非真实供应商）；go1.27.4、react 19.3.1、vite 7.3.8、typescript 5.9.3、playwright 1.59.1、Chrome for Testing 147.0.7727.15；测试均使用隔离临时目录与临时端口，未触碰用户配置上游或数据
> 验收模式：短轮复验 + 关键旅程独立核证（固定增量回归复用 tests 节点同版回执；QA 独立实跑三视口真实服务旅程与真实联调 Skip 口径；截图与跨层一致性逐项目视核对）
> 结论：**Go**（无未关闭 P0/P1；真实供应商联调按 AC-6.2 规格口径标记「未验证」；1 项测试适配遗留项待全量 `make verify` 门复核，不阻塞）

## 1. 结论摘要

候选在受控环境下完成并全部通过本次 AC 范围的验收：三视口（1280/1440/390）真实 Go 服务旅程由 QA 独立实跑全部通过（含新增 playground 五阶段与全部既有阶段、faults 四用例）；第二轮请求上下文、每轮独立请求 ID、页内用量与同请求详情（3/4/7）的跨层一致性在 QA 自己的运行收据中直接证实；刷新清空 Key、无效 Key 纠正、受控中断与重发的用户可见行为均与词典文案和「费用可能待确认」语义相符。固定增量回归（tests 节点执行 8，同版同树，source/candidate unchanged）三组全部 exit 0：full-quick（含 vitest 16 文件 59 用例 1.85s、journey 静态单测 70、三视口旅程）、go-relay -race（491s）、go-tests-browser -race。架构审查同版回执 no_findings / 0 回归 / 0 未决，候选为其「Local immutable review candidate」快照提交 `8b33581`，与工作区同源。运行侧指出的首轮 Vitest 420 秒挂起已按「先隔离定位再修」完成闭环（根因唯一：SSE 帧解析旧循环不重算帧边界的同步死循环；有界复现 2 秒空转 49,260,046 次卡在 boundary=49），修复后门内 vitest 1.85s 正常完成，原始调查材料完整归档。无新增缺陷；真实联调因缺少已授权私有配置按 AC-6.2 明确标记未验证，所需 env 已列明。

## 2. 本轮覆盖与 AC 验收矩阵

证据类型：`UI-E2E`（QA 独立实跑真实服务旅程）/ `Receipt`（固定门/旅程结构化收据复核）/ `Component`（组件测试，门内执行）/ `Static`（静态核对）/ `External`（真实供应商，本轮 Not Run）。「同版回执」指 tests 节点执行 8（`test-results/verification/20261201T180753Z-4118118712`，HEAD 7bba96c + 候选工作区，gate_exit=0、source_unchanged/candidate_unchanged=true）。

| AC | 基线要求 | 证据 | 结果 |
|---|---|---|---|
| AC-1.1 | 目录选择仅启用 chat 模型；embeddings 不出现；入口交接保持 | Receipt+UI-E2E：旅程 playground-catalog（管理 API 建 embeddings 后下拉仅 `model-390`）；QA 收据 `playground_chat_options=["","model-390"]`；Component：目录过滤 3 用例；既有交接阶段原样通过 | Pass |
| AC-1.2 | Key 仅页面会话内使用，无浏览器存储/管理端持久化 | Static：QA grep `playground.tsx` 无 localStorage/sessionStorage/cookie/indexedDB；Component：Storage spy 未调用；密码输入全程掩码 | Pass |
| AC-1.3 | 刷新/退出不恢复；无服务端聊天历史 | UI-E2E：QA 三视口 playground-refresh 通过（整页 reload 后 Key/对话/参数为空且保持登录态）；截图 `after-playground-refreshed-390.png` 核对相符；服务端零新增存储（diff 仅 catalog 只读 `kind`） | Pass |
| AC-2.1 | 两轮上下文 + 每轮独立请求 ID | UI-E2E+Receipt：QA 收据 `second_turn_messages=[system,user₁,assistant₁,user₂]`（上游 facts 断言），6 个请求 ID 互不相同 | Pass |
| AC-2.2/2.3 | 系统提示词/温度/最大输出长度，留空不带字段 | Component：组装与参数白名单、数值携带/留空不携带/`stream_options.include_usage`/每次新 Idempotency-Key；截图系统提示词在表单与上下文首条一致 | Pass |
| AC-2.4 | 参数按能力校验；非 chat 不可选；本地校验不发请求 | Component：非法温度/长度本地拒绝 fetch 未调用；Static：403/429/400/404 走未改动的 `web/src/shared/error-codes.ts` 词典 | Pass |
| AC-2.5 | SSE 增量渲染 + 普通模式可用 | Component：逐帧渲染先于 usage 帧；UI-E2E：sse 阶段（流式）与 faults 阶段（普通）双视口路径通过 | Pass |
| AC-2.6 | 停止保持「费用可能待确认」，停止轮不进上下文 | Receipt：QA 收据 `interrupt_turn_messages=[user]`（失败/停止轮整轮排除）；Component：停止用例；既有 cancel 阶段原样通过 | Pass |
| AC-2.7/2.8 | 清空保留 Key/参数；重发新请求 ID 不重复入上下文 | UI-E2E+Receipt：QA 收据 `resent`、`resent_after_interrupt` 为新 ID；无效 Key 纠正后上下文完整（`retry_turn_messages` 6 条含前两轮）；截图按钮与文案核对相符 | Pass |
| AC-3.1 | 每轮请求 ID/实际用量/耗时 | UI-E2E：QA 截图两轮各显 `请求 <ID> · 耗时 ms · 用量 输入3·输出4·共7`；与 QA 收据 ID 逐字一致 | Pass |
| AC-3.2 | 同请求日志一致性 | UI-E2E+截图：详情对话框 `原始上游总Token 7`/输入 3/输出 4/状态成功，与页内一致（固定 3/4/7 精确断言） | Pass |
| AC-3.3 | 用量未知不伪造 | UI-E2E：中断轮显示「用量未知」+「费用可能待确认」；Component：缺用量如实标注未知 | Pass |
| AC-4.1 | 401 指向「应用 Key 无效」，就地纠正后上下文不丢 | UI-E2E+Receipt：旅程 401→就地改 Key→重发成功，文案「应用API Key 无效或已停用…」不出现会话失效文案；`playground_context_survives_key_fix` | Pass |
| AC-4.2 | 无权限类可读原因 + 纠正方向 | Static+Component：403 分支 `errorMessage('model_forbidden')` + 提示「请改用已授权模型，或联系管理员调整授权」；词典零改动；授权边界未改动，网关 403 语义由既有 go-relay 回归覆盖 | Pass（无专属旅程阶段，按改动边界判定不构成缺口） |
| AC-4.3 | 429 按原因展示可纠正 | UI-E2E+Component：quota 阶段真实 UI 断言「本周期调用次数已用尽」；组件用例 `tenant_calls_exceeded` | Pass |
| AC-4.4/4.5 | 流中断明确原因+费用待确认；失败轮不伪装 | UI-E2E+截图：受控中断显示「上游响应不符合协议」+费用待确认，重发成功；`interrupt_turn_messages=[user]` 证实失败轮不入上下文 | Pass |
| AC-5.1–5.3 | 受控旅程三视口真实 UI 留证 | UI-E2E：QA 独立实跑 1280/1440/390 全部 passed（18:23Z，最终候选源码），收据 `qa/evidence/playground-{390,1280,1440}.json`；同版固定门回执一致 | Pass |
| AC-5.4 | 既有旅程不弱化 | UI-E2E：faults 四用例、editor-interruption、全部既有 console.mjs 阶段在候选上通过；唯一适配 `fill→selectOption` 同值断言 | Pass |
| AC-6 | 真实供应商 chat 联调（单独留证） | External：QA 独立复跑 `go test ./tests/realprovider -run TestRealProvider -v`，两用例均 Skipf（Not Run），所需 env `PROVIDER_BASE_URL`/`PROVIDER_TOKEN`/`PROVIDER_CHAT_MODEL` 如实列出；受控结果未被声明为真实厂商通过 | **Not Run（按 AC-6.2 口径，不阻塞）** |
| AC-7 | 网关契约/限额计量/工作台基线保持 | Static：diff 仅 `console_api.go` catalog 只读 +5 行与前端/测试；`proxy.go` 等零改动；Receipt：go-relay -race 491.480s ok、go-tests-browser -race 15.506s ok、faults/quota 断言全过 | Pass |

### 核心用户旅程（QA 独立实跑，同一会话连续完成）

| Journey | AC | Actor | Start State | UI Steps（全部浏览器完成） | Expected UI Result | Final Fact | Result |
|---|---|---|---|---|---|---|---|
| J1 两轮流式 | AC-5.1/2.1/3.1/3.2 | admin·平台管理员（Team 390/1280/1440） | 登录态，页面会话无 Key | 管理API 建模型→进入调用测试→目录选模型→输入 Key→系统提示词→轮流输入两轮→按第二轮 ID 打开同请求详情 | 每轮流式渲染+请求 ID/耗时/用量行；详情与页内一致 | 上游收到的第二轮 `messages=[system,user₁,assistant₁,user₂]`；两轮独立 ID；用量 3/4/7 | Pass（UI-E2E） |
| J2 无效 Key 纠正 | AC-4.1/2.8 | 同上 | 已有完整两轮上下文 | 输入无效 Key 发送→读 401 文案→就地改 Key→重发 | 明确「应用 Key 无效」文案；重发成功且上下文保留 | `retry_turn_messages` 含前两轮完整内容，新请求 ID | Pass（UI-E2E） |
| J3 受控中断恢复 | AC-4.4/4.5/3.3/2.6 | 同上 | 清空后新会话 | 发送 interrupt 输入→读失败原因→重发 | 词典原因+费用可能待确认+用量未知；重发成功 | `interrupt_turn_messages=[user]`（失败轮不入上下文） | Pass（UI-E2E） |
| J4 刷新清空 | AC-1.3/5.2 | 同上 | 会话含 Key 与对话 | 整页刷新→重进调用测试 | Key/对话/参数为空，登录态保持 | 无浏览器存储访问（Static 双证） | Pass（UI-E2E） |

## 3. 缺陷及进展

本轮无新增 Open 缺陷，无 P0/P1。

| 主题 | 等级 | 状态 | 说明 |
|---|---|---|---|
| 首轮 Vitest 420s 挂起（运行侧执行 5 指出） | — | Closed（回归资产已沉淀） | 研发按要求保留原始结果并先隔离单用例定位，根因唯一：候选 SSE 帧解析旧循环不重算帧边界（同步死循环，2 秒空转 49,260,046 次、卡 boundary=49；有界复现 `frame-loop-repro.mjs` + 输出）。修复后同一范围：13 用例 verbose 总计 651ms、单用例隔离 527ms；本轮固定门内 vitest 16 文件 59 用例 1.85s 正常完成（复跑证据）。原始调查日志完整归档于 `development/evidence/vitest-hang-investigation/`，符合「保留原始结果、先定位再修、不对未变化候选重跑」的要求 |
| tests/verify 系 Go 测试此前编译失败（执行 7 回退点） | — | Closed | 选测修复 PR #151 精确合入 main `7bba96c`，本轮固定门 change-head=7bba96c、go-tests-verify（full-quick 内）与 go-relay、go-tests-browser 三组全部 exit 0 |

## 4. 证据索引（脱敏）

QA 独立证据（本轮留存 `qa/evidence/`）：
- `playground-390.json` / `playground-1280.json` / `playground-1440.json`：QA 实跑收据（请求 ID、用量 3/4/7、第二轮/重发/中断上下文消息）
- `playground-{form,called,two-turns,detail,interrupt,refreshed}-390.png`、`playground-two-turns-1280.png`：QA 实跑截图（Key 全程掩码，controlled 标注）
- `fixed-gate-state.json` / `fixed-gate-verify.log`：同版固定门回执存档（gate_exit=0、head 前后一致、source/candidate unchanged；门内 vitest 59 用例 1.85s、node --test 70、三视口旅程 passed）

研发证据复核（`development/evidence/`）：before/after 成对截图 10 张逐一目视核对——before 为基线 `c569076` 单轮表单/单轮结果（390），after 同场景同视口对应目录下拉+参数表单/对话轮次+用量行，两轮、详情、中断、刷新场景与视口均相符，1280 佐证图相符。研发三视口收据与 QA 实跑同构。

外部回执：tests 节点执行 8（`go run ./tests/verify -change`，exit 0，full-quick + go-relay + go-tests-browser）；code_review 节点执行 9（archcheck exit 0，`no_findings`，regressions 0，baseline 未决 0，candidate=本地不可变快照提交 `8b33581`，base `c569076`，source_unchanged=true——生产代码改动路径 2 个：`internal/relay/console_api.go`、`web/src/features/playground.tsx`，与 diff 一致）。

## 5. 未执行和环境限制

| 项 | 状态 | 替代/计划 |
|---|---|---|
| AC-6 真实供应商 chat 联调 | Not Run（缺已授权私有配置；QA 独立复核 Skipf 口径） | 按 AC-6.2 规格口径交付；注入 `PROVIDER_BASE_URL`/`PROVIDER_TOKEN`/`PROVIDER_CHAT_MODEL` 后 `go test ./tests/realprovider -run TestRealProviderChat` 可随时补验（报告写 `REALPROVIDER_CHAT_REPORT`）。受控证据不充当真实供应商通过 |
| `tests/browser/journeys.mjs`、`latency-journey.mjs` 的 `fill→selectOption` 适配 | Not Run（仅全量 `make verify` 覆盖，不在本轮固定选测组） | 遗留验证项（非 AC 用例，属 harness 适配）：等价适配已在 console.mjs 三视口实跑验证同一交互；全量 `make verify` 门执行时复核。风险限于测试代码适配，产品路径不受影响 |
| QA 本地 `go build` 缓存写入 | Blocked（沙箱限制，非产品问题） | 以 `GOCACHE=$TMPDIR` 绕过后完成 realprovider Skip 复核；其余监听类验证均由宿主/平台浏览器工具执行，无残留限制 |

## 6. 阶段边界

本轮验收只判定当前候选（main `7bba96c` + 工作区候选改动）在受控环境下的正确性：Playground 多轮流式 UI、会话内 Key 生命周期、catalog 只读 `kind` 暴露、既有网关/计量行为不变。真实供应商集成（AC-6）、全量 `make verify` 门（含 console-visual 全页评审与 journeys 连续旅程）与合并/PR/部署属平台后续节点职责，不在本轮判定范围。

## 7. 环境恢复

全部测试使用隔离临时目录与临时端口（受控回环上游，`controlled_http_not_supplier`）；未触碰用户配置上游、用户数据或共享资源；无服务进程遗留（平台浏览器工具自管生命周期）；QA 未修改任何产品/测试源码（仅新增 `qa/` 文档与证据）；`test-results/` 产物按项目既有约定保留作证据。

## 8. 质量趋势

本功能首个验收轮。与上轮（执行 7 回退点）相比：两组此前编译失败的 Go 测试经 main 快进后在本轮门内红转绿；Vitest 挂起从「未知卡点」转为「根因唯一、有界复现、修复后 1.85s 正常完成」并沉淀组件回归 + 独立流探针 + 有界复现三类资产；三视口旅程从研发自跑扩展为 QA 独立复跑同结果（证据强度提升）。新增缺陷 0、复发 0。剩余风险集中在已声明的真实联调未验证与 journeys 全量门适配复核，均有明确触发条件与归属。

## 9. Go / No-Go

**Go。** 依据：无未关闭 P0/P1；AC-1～AC-5、AC-7 全部 Pass（UI-E2E 为 QA 独立实跑，非仅研发回执）；AC-6 按 AC-6.2 规格口径 Not Run 且所需输入列明，不构成强制 AC 违约；必跑门禁（固定增量回归三组 + 架构审查）均为当前候选同版回执且通过。附带两项非阻塞事项：真实联调待授权配置后补验（研发/运营侧）；journeys/latency 适配待全量 `make verify` 门复核（平台门禁侧）。无环境遗留。
