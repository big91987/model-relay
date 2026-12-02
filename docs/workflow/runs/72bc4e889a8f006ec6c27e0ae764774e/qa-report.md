# 按 API Key 在途请求上限：独立 QA 验收报告

状态：**验收通过（Go，附非阻塞观察项与一项主机侧待办）**。日期：2026-12-03。Run：`72bc4e889a8f006ec6c27e0ae764774e`，节点 `qa`，执行 41；本版在执行 44 仅修订门禁表述，使档案与操作者本轮授权采用的现行门禁一致，候选、源快照、执行 41 的行为证据与 AC 结论均未变化。输入：[需求基线](product-definition.md)（AC-1～AC-9）、[设计方案](design.md)、[研发记录](development.md)。

本报告只陈述本轮独立核对的事实，不替代人工确认、PR 合并或真实供应商证据。

## 1. 被验版本（冻结）

| 项目 | 值 |
|---|---|
| 仓库分支 | `workflow/72bc4e889a8f006ec6c27e0ae764774e` |
| 基线 `base` | `58f6dcb111345f1d5043fd651f534fd7bed126ae`（main） |
| 候选 `candidate` | `34740518c748c03a1c14db83ae4f8ceadb878732`（本地不可变审查候选，05:19:54 +0800） |
| 工作树与候选一致性 | 已核对：13 个已跟踪改动 + 8 个未跟踪新增文件逐一哈希与候选一致（`git diff 34740518 -- README.md tests web/src web/tests/playground.test.tsx package.json architecture.json` 为空；未跟踪文件 `git hash-object` 与提交对象一致） |
| 源快照 | `working_tree_sha256=cf312627bb6c19a754bcd888f2e9193546c5f5f125bd1e43337dcf981fc20836`（我本地重算 `go run ./tests/evidence` 与固定回归回执一致） |
| 工具链 | go1.27.4 darwin/arm64；node v26.13.0；Chromium 147.0.7727.15（取自固定回归依赖回执） |
| 生产 Go 代码 | 与 base 字节一致（本次仅 React/README/测试与浏览器脚本；`git diff base -- 'internal/**' '!**/*_test.go' cmd/**` 为空） |

## 2. 独立验收方式

- 全程沙箱**不能**本地监听（`listen tcp 127.0.0.1:0: operation not permitted`，已用最小 Node 探针复核 `EPERM`）。真实 HTTP/SSE、Key 级子进程重启、三视口浏览器只能复用主机固定回归回执；不以进程内或构建通过冒充真实 HTTP。
- 复核同版固定增量回归回执、增量架构审查回执与架构快照；在沙箱内亲自复跑了不依赖监听的门禁（React 组件、浏览器摘要单测、格式、vet、构建、`tests/verify` 自检、`go mod verify`、证据快照、架构规则扫描）。
- 逐条比对实现与 AC，并对关键负面断言（单次请求、零上游派发、清空 `concurrency:null`、200 流中断语义、超时释放）做静态+回执双向核对。

## 3. 同版门禁回执核对

| 门禁 | 回执 | 结论 |
|---|---|---|
| 登记固定回归 | `test-results/verification/20261202T210645Z-1581349299`（`make verify-change`，base `58f6dcb`，源 `cf312627`） | `gate_exit=0`，7 组全 `exit=0`，`source_unchanged=true` |
| 增量架构审查（archcheck，command_revision=50） | `harness-output/review.json` | 候选 `34740518`、`exit_code=0`、`tool_exit_codes.archcheck=0`、`model_called=true`、`model_batches=1/1`、`architecture_model_status=no_findings`、`baseline_findings/regressions/advisories/unresolved` 均 0、`source_unchanged=true`；**本轮没有同版 OCR 双工具放行** |
| 架构规则扫描 | `harness-output/architecture/e079d1e9…` | `status=conformant`，快照 `916c906c…`（与我独立运行 `inspect_project.py` 的结果及 `architecture-disposition.json` 的 candidate_snapshot 一致） |

说明：`harness-output/code-review/report.md` 与 `review-pair.json`（候选 `607c9174`，第 35 步，exit 20）是**历史候选**审查回执，不构成本候选的放行证据；本轮采用的门禁是登记的增量 `verify-change`（command_revision=51）与增量 `archcheck`（command_revision=50），未修改审查器、配置或原始产物。

## 4. AC 逐条核对

| AC | 证据（同版） | 结果 |
|---|---|---|
| AC-1 设置并查看在途上限 | React：`limits-concurrency.test.tsx`（摘要“在途请求上限 2 / 当前在途 0”、行名“当前在途请求”、`null→不限`、缺字段`未知`、编辑器标签与专属帮助、清空提交显式 `null`）+ 浏览器 `key-concurrency-limits/zero/clear`（三视口读回 Key 卡片与 Key 列表 `0 / 2`、`0 / 0`、`0 / 不限`，清空服务端回读显式 `concurrency:null`） | Pass |
| AC-2 同 Key 额度内并发（普通+SSE） | 宿主 `TestKeyConcurrencyLifecycle/plain_requests_share_the_key_limit`、`streaming_requests_hold_their_slot_until_the_stream_ends`（真实 HTTP：在途 2、第 3 个 429、流未结束前持续占用、逐个释放后归 0） | Pass |
| AC-3 超限明确拒绝、零上游 | 宿主 `plain…` 子测试：429、`key_concurrency_exceeded`、头/体 Request ID 一致、受控上游仅 2 次派发、记录 `rejected`/attempts 0、Key 与租户 usage 前后不变；浏览器 `key-concurrency-denied(-sse)` 单次请求计数、dispatch 不增、打开同 ID“已拒绝”记录 | Pass |
| AC-4 成功/响应前失败/取消/真实断连/超时后归还 | 宿主 `failure_before_response`、`client_cancel`、`real_tcp_reset`、`timeout`（本轮回执中 `timeout_releases_the_slot` 已 PASS：尝试级 502 `upstream_attempts_exhausted`、尝试记录 `timeout/upstream_timeout`、缩短冷却后后续 200） | Pass |
| AC-5 在途期间修改限额 | 宿主 `limit_changes_take_effect_without_clearing_usage`（2→3 受理、3→1 第 4 个 429、设 0 拒绝、清空恢复、calls 守恒）；React + 浏览器读回 | Pass |
| AC-6 服务重启 | 宿主 `TestKeyConcurrencyRealProcessCrashRecovery`（重启后上限仍 1、在途 0、原请求 `process_interrupted`、客户端可见非 2xx、同 Key 200 与再并发 429） | Pass |
| AC-7 不同 Key 独立 + 租户上限 | 宿主 `keys_stay_independent_while_the_tenant_cap_still_applies`（A/B 各限 1 互不影响，A2/B2 均 429；租户并发 1 时 B 仍 `tenant_concurrency_exceeded`，释放后 200） | Pass |
| AC-8 Playground 共享额度与可读拒绝 | React `playground.test.tsx` 新增 7 例（并发专属文案+错误码+Request ID；租户专属；非 JSON/空/语法错误/缺字段保留 HTTP 状态；未知码不冒充并发；读取中断保留状态；200 流中断不宣称无费用；失败轮无 ID 时不指旧记录）+ 浏览器三视口手工 429 与“选择已有 Key”SSE 429（限定新增轮与该响应 ID、单次请求、dispatch 不增）、外部 SSE 占用 1 → Playground 429 → 中止后轮询归 0 → 200 | Pass |
| AC-9 同版证据与门禁 | 登记固定增量回归 `verify-change` 同版 `exit 0`；增量架构审查同版 `exit 0`（command_revision=50，模型 1/1 批次）；本轮无同版 OCR 双工具放行，历史 OCR 未放行及已修意见保留为历史口径；独立 QA（本报告）；真实供应商 **Not Run**、向量/Embeddings **Not Run/待集成** 已标注 | Pass（见 §6 待办：完整 `make verify` 未在本候选执行） |

## 5. 我在沙箱内亲自执行的验证

| 入口 | 结果 |
|---|---|
| `node --test tests/browser/*.test.mjs` | 70 passed / 0 failed |
| `make console-test`（console-build + 错误码 103 + `tsc --noEmit` + 全量 vitest） | 23 文件 / 149 例全通过，exit 0 |
| `gofmt -l cmd internal tests` | 无输出 |
| `go vet ./...` | exit 0 |
| `go build -trimpath -o bin/model-relay ./cmd/model-relay` | 成功 |
| `go test -count=1 ./tests/verify` | `ok model-relay/tests/verify 40.069s`（含冲突消解后的固定夹具与共享门禁预算） |
| `go mod verify` | `all modules verified` |
| `go run ./tests/evidence` | `working_tree_sha256=cf312627…`（与固定回归回执一致） |
| `python3 -I .harness/archcheck/inspect_project.py` | `status=conformant`，快照 `916c906c…` |
| `go test -run '^$' ./internal/relay` | 测试包编译通过 |
| `go test -run 'TestKeyConcurrencyLifecycle/plain' ./internal/relay` | **沙箱限制**：`listen tcp 127.0.0.1:0: bind: operation not permitted`；由宿主固定回归回执覆盖，不以本地失败记为产品失败 |

## 6. 缺陷与观察项

未发现 P0/P1/P2 缺陷。两项非阻塞观察（均不改变本需求验收结论）：

1. **P3 · 测试覆盖**：React `playground.test.tsx` 有“普通 HTTP 未知码”回归，但没有再移植旧 `workspace.test.mjs` 的“SSE 错误帧未知码”单测。产品行为正确（流内错误帧统一经 `errorMessage()`，未知码回显 `未知错误（<code>）` 并采用真实中断提示，已由已知码/并发码流中断用例与代码路径确认），仅缺该变体的定向断言。建议后续在 `web/tests/playground.test.tsx` 增补一例，不影响本轮通过。
2. **P3 · 历史存量**：`web/src/shared/errors.ts` 用普通对象字典查表，`constructor`/`toString` 等原型键会返回函数而非 `未知错误（<code>）`。该文件与 base 字节一致、非本次改动；并发专属声明已由精确错误码相等判断隔离，不会误报“未触达上游”。仅记录为存量体验问题，不在本需求修复。

## 7. 未验项与边界

- 真实供应商并发：**Not Run**（无凭据、无真实供应商响应）；受控上游只证明确定性 HTTP/SSE 与错误路径，不是供应商集成证据。
- 向量 / Embeddings：**Not Run / 待集成**（当前主线无该入口，不受本版在途额度保护）。
- 多实例 / 分布式额度：非目标，不作通过条件。
- **完整 `make verify` 未在本候选执行**：本 Run 登记的固定回归是 `make verify-change` 且同版 `exit 0`；完整 `make verify` 的其余项（`review-history`/`health-history` 的真实 HTTP 复盘、`latency-experiment`、migration/full-console 连续旅程、跨包 `go test -race ./...`）均为主机监听或与本改动无关的未改模块，我的沙箱不能监听，无法本地补齐。建议在合并/PR CI 由主机 Connector 对同一候选完成 `make verify` 并留回执。该项是 AC-9 的完整口径待办，非产品行为缺陷。
- 架构审查提到的既有包职责、路由耦合、授权 SQL、`Server` 状态与控制台组织属冻结基线历史债；本候选生产 Go 未改，architecture 增量模型评审对 6 个改动 React 文件无发现，未在本需求扩大重构。

## 8. 环境恢复

- 我未修改产品源码、测试、`architecture.json`、门禁或架构工具；仅运行构建与测试（console 构建产物为被忽略的生成物）。
- 结束后 `go run ./tests/evidence` 仍为 `cf312627…`，与固定回归回执同源，说明工作树源快照未被我的操作改变。

## 9. 结论

候选 `34740518`（base `58f6dcb`）在登记固定增量回归、同版增量架构审查与独立 QA 下通过；AC-1～AC-9 的产品行为已按同版回执与独立复跑核对，未发现阻塞缺陷。结论：**Go（验收通过）**，附三项非阻塞事项：完整 `make verify` 待主机/CI 补齐、SSE 未知码单测建议后续补强、`errors.ts` 原型键查表为历史存量。
