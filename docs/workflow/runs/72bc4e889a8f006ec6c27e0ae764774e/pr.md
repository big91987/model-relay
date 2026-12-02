# 【产品功能】按 API Key 限制在途请求并在结束后释放名额

用户为一把 API Key 设置“在途请求上限”后，同一把 Key 的并发调用共享这份额度：刚好达到上限时已有请求正常使用，再多一个请求在触达上游前收到 429；请求成功、响应前失败、超时、主动取消或连接中断后名额归还，其他 Key 的请求独立继续。管理台可设置、查看和清空额度，Playground 对并发拒绝显示中文原因、机器错误码与 Request ID。

Closes #112（批次 #81 需求 17，接替 #111，沿用其验收范围）。

## 交付内容

本次不重建网关受理链路：现有 Go 受理/结算代码（Key/租户 `concurrency` 限额、在途计数、受理前 429、终态结算、启动回收）已经覆盖需求，本候选的生产 Go 与基线字节一致。实际交付集中在管理台展示、Playground 错误呈现、文档口径和真实 HTTP/SSE 回归：

| 范围 | 改动 |
|---|---|
| 限额编辑与摘要 | “配额与预算”与 Key 编辑器把并发字段明确为“在途请求上限”（留空不限、0 拒绝新请求、正整数为同时受理上限；只影响后续受理）；摘要追加“在途请求上限 N / 当前在途 M”，行名改为“当前在途请求”；仅 `null` 显示“不限”，缺字段显示“未知” |
| Key 列表 | 新增“在途请求（当前 / 上限）”列，复用页面已读取的 `GET .../limits`，不新增请求 |
| Playground | 只对 `key_concurrency_exceeded` / `tenant_concurrency_exceeded` 精确匹配显示并发专属原因与“未触达上游、不计 RPM/TPM/费用、不自动重试”；其他错误码、非 JSON、空体、JSON 语法错误、缺 `error.code` 保留 HTTP 状态；正文读取中途取消或网络错误保留原提示与状态；200 已开始流的错误帧使用真实中断语义，不冒充入站并发拒绝、不宣称无费用；失败轮详情按钮只跟随最新轮 |
| 文档 | README 补“在途请求上限”口径、两个 429 错误码、零上游尝试、不排队/不自动重试，以及向量 / Embeddings 入口未实现、不在本版额度保护范围内 |
| 回归 | 新增真实 HTTP `TestKeyConcurrencyLifecycle`（8 个子测试）与真实子进程重启 `TestKeyConcurrencyRealProcessCrashRecovery`；React 单测、浏览器三视口旅程与浏览器辅助套件同步覆盖 |

改动文件：`web/src/features/{editors,keys,playground}.tsx`、`web/src/shared/{copy,error-codes,ui}.tsx`、`README.md`、`web/tests/{playground,limits-concurrency}.test.tsx`、`internal/relay/key_concurrency{,_process}_test.go`、`tests/browser/{console,console-faults,console-visual}.mjs`、`tests/browser/console.go`、`tests/verify/main_test.go`。

## 验收覆盖

| AC | 覆盖与同版证据 |
|---|---|
| AC-1 设置并查看在途上限 | React `limits-concurrency.test.tsx`（摘要、行名、`null→不限`、缺字段`未知`、专属帮助、清空提交显式 `null`）；浏览器 `key-concurrency-limits/zero/clear` 三视口读回 Key 卡片与 Key 列表 `0 / 2`、`0 / 0`、`0 / 不限` |
| AC-2 同 Key 额度内并发（普通 + SSE） | `plain_requests_share_the_key_limit`、`streaming_requests_hold_their_slot_until_the_stream_ends`：在途 2 时第三个 429，流结束前持续占用，逐个释放后归 0 |
| AC-3 超限明确拒绝、零上游 | 429 `key_concurrency_exceeded`、头/体 Request ID 一致、受控上游仅 2 次派发、记录 `rejected`/attempts 0、Key 与租户 usage 不变；浏览器手工与“选择已有 Key”SSE 各断言单次请求、dispatch 不增、可打开同 ID“已拒绝”记录 |
| AC-4 成功/响应前失败/取消/真实断连/超时后归还 | `failure_before_response`、`client_cancel`、`real_tcp_reset`、`timeout`（尝试级 502 `upstream_attempts_exhausted`、尝试记录 `timeout`，冷却后后续 200） |
| AC-5 在途期间修改限额 | `limit_changes_take_effect_without_clearing_usage`（2→3 受理、3→1 第 4 个 429、设 0 拒绝、清空恢复、calls 守恒） |
| AC-6 服务重启 | `TestKeyConcurrencyRealProcessCrashRecovery`（重启后上限仍 1、在途 0、原请求 `process_interrupted`、客户端可见非 2xx、同 Key 200 与再并发 429） |
| AC-7 不同 Key 独立 + 租户上限 | `keys_stay_independent_while_the_tenant_cap_still_applies`（A/B 各限 1 互不影响；租户并发 1 时 B 仍 `tenant_concurrency_exceeded`，释放后 200） |
| AC-8 Playground 共享额度与可读拒绝 | React 7 例错误边界；浏览器普通与 SSE 429、单次请求、外部 SSE 占用 1 → Playground 429 → 中止后归 0 → 200 |
| AC-9 同版证据与门禁 | 见下节同版门禁与审查 |

## 同版门禁与审查

被验版本：候选 `34740518c748c03a1c14db83ae4f8ceadb878732`，基线 `58f6dcb111345f1d5043fd651f534fd7bed126ae`，源快照 `cf312627bb6c19a754bcd888f2e9193546c5f5f125bd1e43337dcf981fc20836`。QA 已逐文件核对工作树与候选一致，生产 Go 与基线字节一致。

- **登记固定增量回归**：`make verify-change`（command_revision=51），回执 `test-results/verification/20261202T210645Z-1581349299`，`gate_exit=0`，core、go-tests-browser、go-tests-verify、node-frontend、node-react-components、browser-console-quick、go-relay 七组全部 `exit=0`，`source_unchanged=true`。`TestKeyConcurrencyLifecycle` 八个子测试（含 `timeout_releases_the_slot`）与 `TestKeyConcurrencyRealProcessCrashRecovery` 在 `-race` 下 PASS，0 DATA RACE / 0 FAIL；浏览器 `console-real-go-ui` 在 1280/1440/390 三个视口 passed，回执标注 `provider=controlled_http_not_supplier`。
- **增量架构审查**：第 40 步正式回执 `harness-output/review.json`（command_revision=50），候选 `34740518`，增量范围为 6 个改动 React 文件，`exit_code=0`、`tool_exit_codes.archcheck=0`、`architecture_model_status=no_findings`、`baseline_findings/regressions/advisories/unresolved` 均 0、`source_unchanged=true`，实际调用模型且批次 1/1 完整。架构规则扫描独立重跑为 conformant。
- **独立 QA**：执行 41，结论 Go。QA 在沙箱复跑了不依赖监听的门禁：`node --test` 70 passed、`make console-test` 23 文件/149 例通过、gofmt/vet/build/`go mod verify`/`tests/verify`/证据快照全绿；真实 HTTP/SSE 与三视口旅程以其同版固定回归回执为准。

审查口径说明：本轮授权采用的现行审查门禁是登记增量 archcheck；本候选**没有**同版 OCR 双工具放行。历史第 35 步 OCR 未放行及其已修意见保留为历史记录，不作为本候选的放行依据，也不改写为“双工具通过”。

## 未执行与待确认

- **完整 `make verify` 未在本候选执行**。本 Run 登记的固定回归是 `make verify-change` 且同版通过；完整 `make verify` 的其余项依赖主机监听或涉及与本改动无关的未改模块。建议合并/PR CI 前由主机 Connector 对同一候选补跑并留回执。
- **真实供应商并发：Not Run**（无凭据、无真实供应商响应）。测试中的受控上游只证明确定性 HTTP/SSE 与错误路径，不是供应商集成证据。
- **向量 / Embeddings：Not Run / 待集成**（当前主线没有该入口，不受本版在途额度保护；README 已写明）。
- 多实例/分布式额度为非目标，不作通过条件。
- 本 Run 的宿主浏览器截图保存在被忽略的 `test-results/` 运行目录，未提交到仓库，因此正文不附截图链接。截图覆盖的是本轮 1280/1440/390 三视口控制台既有页面旅程（登录、主题、编辑器、Playground 选项、调用日志等），**没有**本次在途请求上限界面的同版前后对照图；并发相关的卡片、Key 列表与 Playground 拒绝状态以同版旅程断言为准（读回 `0 / 2`、`0 / 0`、`0 / 不限`、429 轮次与 Request ID 等），回执见上。

## 已知非阻塞观察

- React 有“普通 HTTP 未知错误码”回归，尚未为 SSE 错误帧未知码单独补一例（产品路径已统一处理，建议后续补强）。
- `web/src/shared/errors.ts` 普通对象字典对 `constructor`/`toString` 等原型键返回函数，与基线字节一致、非本次改动；并发专属声明由精确错误码相等隔离，不会误报“未触达上游”，留作存量观察。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
