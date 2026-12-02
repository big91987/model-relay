# 按 API Key 在途请求上限：研发实现记录

状态：Implemented — 待宿主固定回归、双工具审查与独立 QA。日期：2026-12-03（§13 当前基线）。Run：`72bc4e889a8f006ec6c27e0ae764774e`。设计输入：[design.md](design.md)。

当前交付基线：`main@58f6dcb111345f1d5043fd651f534fd7bed126ae`（控制台已迁移 React）。**§1–§12 记录的是旧基线（`70a4f55`，`workspace.js`）上的历史轮次**，其文件落点已被 §13 取代；业务结论与错误契约仍然有效。§13 是当前候选的权威实现记录。

本记录只陈述本节点实际完成与验证的内容，不表示 `make verify` / `make verify-change`、真实浏览器、双工具审查或独立 QA 已通过。

## 1. 结论

现有 Go 受理/结算链路（Key/租户 `concurrency` 限额、`admissions.running` 在途计数、受理前 429、终态 `settleAdmission`、启动回收）已满足需求，无需重建；本轮未修改 `internal/relay/*.go` 生产代码。生产改动只有管理台静态资源与 README，另新增真实 HTTP 生命周期回归和 Key 级真实子进程重启回归。

| 项目 | 结果 |
|---|---|
| 数据模型 / 管理 API / 采样逻辑 | 未改 |
| `internal/relay` 生产 Go 代码 | 未改（新增测试触发后未发现释放/超发/拒绝计费缺陷） |
| `internal/relay/web/workspace.js` | 文案、Key 列、Playground 并发失败提示 |
| `README.md` | 在途口径、429 错误码族、向量未实现说明 |
| `package.json` | 新增 `"scripts": {"test": "make verify"}`，接通固定 `npm test` 入口到完整 `make verify`（原先 `Missing script`） |
| `architecture.json` | 未改；`inspect_project.py` 返回 `status=conformant`（快照 `f7f5b700…`） |

## 2. 代码改动

### 2.1 `internal/relay/web/workspace.js`

1. “配额与预算”“API Keys”页说明改为“在途请求”措辞。
2. 限额编辑器并发字段标签改为“在途请求上限”，仅该字段使用专门帮助文本；其余字段帮助不变。
3. 限额摘要首段合并追加“在途请求上限 N / 当前在途 M”（`null` 显示“不限”），表格行改为“当前在途请求”；未新增段落，保持既有 DOM 子节点顺序。
4. Key 列表新增“在途请求（当前 / 上限）”列，复用页面已逐 Key 读取的 `GET .../limits`。
5. Playground 新增 `concurrencyFailure` 映射：
   - `key_concurrency_exceeded` → “在途请求已达上限（该 API Key）。”；
   - `tenant_concurrency_exceeded` → “在途请求已达租户上限（该租户全部 Key 合计）。”；
   - 两者都显示机器错误码与 Request ID，并说明未触达上游、不计 RPM/TPM/费用、不自动重试；
   - 非并发错误保留机器错误码；非 2xx、非 JSON、网络失败均给出明确本地失败文案；
   - Request ID 优先取 `X-Request-ID` 响应头，回退响应体 `request_id`；SSE 中途 `error` 帧优先取帧内 `request_id`，并保留已接收的部分输出。

### 2.2 `README.md`

- 能力清单、“配额与预算”/“调用测试”安装步骤、低延迟一节措辞改用“在途请求上限”。
- 新增“并发限额拒绝”小节（两个 429 错误码、Request ID、0 上游尝试、不计 RPM/TPM/费用、不排队、不返回 `Retry-After`、以当前在途为口径）。
- 新增“向量 / Embeddings”小节：入口未实现，列为待集成，不声称受本版额度保护。

## 3. 新增回归

### 3.1 `internal/relay/key_concurrency_test.go`

`TestKeyConcurrencyLifecycle`，全部使用真实监听 HTTP 与明确标注的受控上游（非供应商）：

| 子测试 | 覆盖 |
|---|---|
| plain requests share the key limit | 上限 2，两个普通请求同时占用、在途 2；第三个 429、`error.code=key_concurrency_exceeded`、头/体 Request ID 一致、0 上游尝试、记录 `rejected`/attempts 0、Key 与租户 usage 在拒绝前后不变；逐个释放后 200，在途归 0，后续请求 200 |
| streaming requests hold their slot until the stream ends | 两条 SSE 各收到首帧、在途 2、流未结束时第三个 429；逐个释放后两条流均收到 `[DONE]`，在途归 0 |
| failure before response releases the slot | 受控上游 hijack 后 RST 关闭、不写响应；客户端 502，在途归 0，下一次 200 |
| client cancel releases the slot | SSE 首帧后取消客户端 context，在途归 0，下一次 200 |
| real tcp reset releases the slot | 原始 `net.Dial` + `Content-Length` 手工请求，读首帧后 `SetLinger(0)`+Close（RST），5 秒内轮询在途归 0，下一次 200 |
| timeout releases the slot | 独立夹具短 `TotalTimeout`/`AttemptTimeout` + `kc slow`，客户端 504，在途归 0，下一次 200 |
| limit changes take effect without clearing usage | 2→3 第三个受理；3→1 第四请求 429 且已受理继续；逐个释放到 0；设 0 后新请求 429 且 calls 不清零；清空后恢复受理、calls 累计 |
| keys stay independent while the tenant cap still applies | Key A/B 各限 1 互不影响，A2/B2 均 `key_concurrency_exceeded`；租户并发 1 时 A 在途、Key 槽位空闲的 B 仍 `tenant_concurrency_exceeded`，释放后 B 200 |

夹具按 `messages[0].content` 选择 `kc hold` / `kc sse hold` / `kc fail before response` / `kc slow`；事件与释放令牌使用 channel，等待上限 5 秒。测试只用 `t.TempDir()` 与随机端口。

### 3.2 `internal/relay/key_concurrency_process_test.go`

`TestKeyConcurrencyRealProcessCrashRecovery`：真实子进程（复用 `TestConsoleRecoveryWorker` 的 `RECOVERY_READY` 就绪行与 10 秒启动上限）、同一隔离安装、受控上游；仅给 Key 设置 `concurrency=1`。父测试发起阻塞请求后 `Kill` 子进程，再启动新子进程，断言：

- 重启后 Key 上限仍为 1、`usage.concurrency==0`；
- 原请求详情为 `process_interrupted`，不是成功；
- 同 Key 新请求 200；再保持一个在途请求时，第二个请求 429 且 `key_concurrency_exceeded`；释放后在途归 0。

## 4. 浏览器回归

- `tests/browser/console-visual.mjs`：Key 列表新增列；Key 详情与限额页断言“当前在途请求”；限额编辑器断言“在途请求上限”。
- `tests/browser/console.mjs`：新增 `key-concurrency-*` 阶段（签发后、轮换前）：
  1. 保存上限 2 并读回“在途请求上限 2 / 当前在途 0”，Key 列表 `0 / 2`；
  2. 设 0 后读回“在途请求上限 0 / 当前在途 0”，Key 列表 `0 / 0`；
  3. Playground 普通与 SSE 均 429，输出含中文原因、`key_concurrency_exceeded`、`Request ID：`，记录按钮可打开同 ID“已拒绝”详情，受控上游 dispatch 计数不增加；
  4. 上限 1，Node `fetch` 发起外部 SSE 并读首帧，管理接口轮询到在途 1、Key 列表 `1 / 1`；Playground 再 429；`AbortController` 关闭外部流后轮询归 0，Playground 200；
  5. 清空上限并读回“在途请求上限 不限 / 当前在途 0”。
- `tests/browser/console.go`：受控上游对 `controlled cancel input` 的挂起上限从 5 秒放宽到 15 秒，给 `key-concurrency-release` 阶段（读首帧→核对在途→Playground 429→中止）留足余量；既有 `cancel` 阶段立即中止，不受影响。外部 SSE 若未被中止也会在 15 秒后自行结束，不会悬挂测试。
- `tests/browser/workspace.test.mjs`：新增限额摘要“在途请求上限 / 当前在途”文案、Key 在途额度行与 Playground 并发失败文本（含 Request ID、机器错误码、不自动重试）的 VM 断言。

## 4.1 固定验证入口接线

`package.json` 原本没有任何 `scripts`，`npm test` 直接报 `Missing script: "test"`。本轮新增 `"scripts": {"test": "make verify"}`，使固定入口 `npm test` 实际接入完整 `make verify`（隔离执行器 `go run ./tests/verify` → `make verify-gates`，含架构检查、格式、`go mod verify`、vet、前端测试、`-race` 全量测试、构建与真实浏览器旅程）。已用 `npm run` 列表与一次 `npm test` 调用确认 npm 实际进入 `make verify`；完整执行受沙箱端口限制，交宿主 Connector。

## 5. 本节点实际执行的验证

| 入口 | 结果 |
|---|---|
| `gofmt -l cmd internal tests` | 无输出（exit 0） |
| `go vet ./...` | exit 0（含两个新增测试文件的类型检查） |
| `go build -trimpath -ldflags='-s -w' -o bin/model-relay ./cmd/model-relay` | exit 0（沙箱内 `xcrun_db` 缓存告警为环境噪音；`-s -w` 规避沙箱拒绝的 dsymutil） |
| `npm run` / `npm test` 接线核对 | `npm test` 实际进入 `make verify`；完整执行交宿主 |
| `node --test tests/browser/*.test.mjs` | 288 passed / 0 failed |
| `node --check tests/browser/console.mjs console-visual.mjs` | 语法通过 |
| `python3 -I .harness/archcheck/inspect_project.py` | `status=conformant`，快照 `f7f5b700243e2be59da25dbf2c621f443dd62f056ea89e5d54e9c8c73b8408e1` |
| `go test ./internal/relay -run 'TestKeyConcurrencyLifecycle/plain' -count=1` | **沙箱限制未通过**：`real HTTP listener unavailable: listen tcp 127.0.0.1:0: bind: operation not permitted`——代码编译通过，监听被沙箱拒绝，真实执行交宿主 |

新增真实 HTTP/子进程用例在本沙箱同样无法监听端口，故本节点只完成编译、静态与前端 VM 检查；这不构成真实 HTTP 通过证据。

## 6. 交宿主固定回归执行

必须由主机 Connector 在同一候选上实际执行并留存回执：

```sh
go test ./internal/relay -run 'TestKeyConcurrency' -count=1 -v
make frontend-test
make browser
make verify
make architecture-check
```

重点核对：

- `TestKeyConcurrencyLifecycle` 八个子测试与 `TestKeyConcurrencyRealProcessCrashRecovery` 的真实退出码和日志；
- 浏览器 1280/1440/390px 三个宽度下的 `key-concurrency-*` 阶段；
- `make verify` 实际 exit 0 的 `verify.log` / `state.json`；
- 若真实 HTTP 暴露释放/超发/拒绝计费缺陷，按设计 3.4 节最小修复并补回归，不扩大契约。

## 7. 未验与边界

- 真实供应商并发：**Not Run**（无凭据、无供应商响应）；受控上游不是供应商集成证据。
- 向量 / Embeddings：**Not Run / 待集成**（入口不存在）。
- 多实例/分布式额度：非目标，不作通过条件。
- 双工具审查、独立 QA、PR、合并与部署：由后续节点/平台 Connector 负责，本记录不宣称通过。
- 本轮未新增表、排队器、管理端点或第二套计数器；未修改 `architecture.json`。

## 8. 返工轮次（执行 7）：宿主固定回归失败的两处修复

### 8.1 回归证据（tests 节点执行 6，宿主真实执行 `npm test` → `make verify`）

宿主回执 exit 2。完整日志逐条核对后仅两处失败，其余门禁（architecture-check、evidence、review-history、health-history、format-check、`go mod verify`、vet、frontend-test）均已通过；`build`、`latency-experiment`、`browser` 因 make 在 `test` 阶段中止而未执行（非失败，待下轮）：

1. `TestKeyConcurrencyLifecycle/failure_before_response_releases_the_slot`（internal/relay，真实 HTTP）：
   `slot must be released after a pre-response failure: status=503`。
2. `TestFixedRunnerReceipts/timeout_gate`（tests/verify 自身夹具）：
   `open <temp>.../cancel-ready: no such file or directory`。

其余七个生命周期子测试与 `TestKeyConcurrencyRealProcessCrashRecovery` 在宿主真实 HTTP 下全部 PASS（首次真实运行），`tests/browser` Go 编译亦通过。

### 8.2 根因与修复

**失败 1（测试未建模既有产品行为，非产品缺陷）**：调用前失败属于暂时性故障，路由层按既有设计对唯一候选施加被动冷却（`routing.go:366`，默认 `Config.Cooldown=30s`）；名额确已按时释放（前置 `keyConcurrencyWait(...,0,...)` 通过），但后续请求在冷却窗内无候选可路由，`accounting.go:240` 返回 503 `upstream_unavailable`。同文件的取消/断连/超时子测试不触发冷却（请求上下文已取消时不记录），故只有本场景暴露。修复 `internal/relay/key_concurrency_test.go`：该子测试开头将 `fixture.server.Config.Cooldown` 缩至 100ms，确认名额归零后再等待 `Cooldown+50ms` 冷却届满，然后断言后续请求 200。与 `routing_http_test.go:122` 既有模式一致；只改测试，不改产品冷却语义。

**失败 2（验证器夹具超时预算过紧，main 既有抖动）**：`timeout_gate` 给 gate 仅 200ms 墙钟预算，宿主全量回归并行编译/测试负载下，`/bin/sh` 夹具进程从 `GATE_START` 到被杀恰好 200.5ms 且未产出任何输出——进程启动本身耗尽预算，`cancel-ready` 无从写入。`tests/verify` 本地无改动，属 main 既有夹具在负载下的确定性过紧。修复 `tests/verify/main_test.go`：gate 预算 200ms→2s（10 倍余量，父上下文 8s 不变，`GateTimeoutMilliseconds` 期望同步改为 2000）。

**连带发现的同文件竞态（本地复验暴露）**：8 次重复运行中出现一次 `cancel_prerequisite/cancel_probe` 的 `invalid auxiliary child receipt`——夹具脚本 `printf ... > "$CANCEL_READY"` 先截断创建文件再写内容，测试的 watcher 轮询到“文件已存在但尚为空”即取消并读取，解析空内容失败。修复：写入 `"$CANCEL_READY.part"` 后 `mv` 原子就位，存在即完整。

### 8.3 本轮回补验证（沙箱内，真实执行）

| 入口 | 结果 |
|---|---|
| `go test ./tests/verify -run TestFixedRunnerReceipts -count=1` ×8 | 8/8 通过（含新 2s 预算的 timeout_gate） |
| `go test ./tests/verify -count=1` 全包 | `ok model-relay/tests/verify 18.57s` |
| `gofmt -l cmd internal tests` | 无输出 |
| `go vet ./internal/relay ./tests/verify` | exit 0 |
| `go test -c`（internal/relay、tests/verify） | 两个测试二进制均编译通过 |
| `go build -trimpath ./cmd/model-relay` | exit 0 |
| `node --test tests/browser/*.test.mjs` | 288 passed / 0 failed |
| `go test ./internal/relay -run TestKeyConcurrency...` | 沙箱仍拒监听（`bind: operation not permitted`），真实 HTTP 断言交宿主 |

### 8.4 下轮宿主回归重点

- `go test -race ./internal/relay -run 'TestKeyConcurrency' -count=1 -v`：确认 `failure_before_response_releases_the_slot` 修复后 200（且 `-race` 下 `Config.Cooldown` 测试写入无告警，同 `timeout` 子测试既有写法）。
- `make verify` 全链路 exit 0；上轮未执行的 `build`、`latency-experiment`、`browser`（含 `key-concurrency-*` 三宽度阶段）本轮实际出结果。
- `tests/verify` 全包在宿主负载下不再出现 cancel-ready 类竞态。

## 9. 返工轮次（执行 10）：双审查 exit 10 的 OCR 修复与 archcheck 逐项分类

宿主固定回归（tests 节点执行 8）exit 0、源未变；随后 code_review 节点执行 9 对候选 `266d928efe980146f6b23f8a0bcac13b8b881947` 返回 exit 10（`ocr=10`、`archcheck=1`）。本节记录逐项核对结果与本轮最小改动。**Go 生产代码仍未改**；改动全部落在前端提示查表与测试/验证器夹具。

### 9.1 OCR 六条发现的处置

| 发现 | 处置 |
|---|---|
| low · `workspace.js:265` 原型链查表（`constructor`/`toString` 等网络错误码会解析为 `Object.prototype` 成员，误显示“未触达上游”的并发专属文案） | **已修**。`concurrencyFailure` 改用 `Map` 查表（`internal/relay/web/workspace.js:264` 起），只有显式列出的两个并发码才带“未触达上游”声明；其余码走通用分支。新增 VM 回归 `playground unknown error codes render the generic failure without the concurrency claim`：普通 HTTP 非 2xx 分支（`constructor`）与 SSE 错误帧分支（`toString`）各自断言输出为“调用失败：<码>。”+ Request ID，不含并发专属文案、不含 `function Object`，记录按钮仍拿到同 ID；直接映射测试补 `constructor`/`toString`/`valueOf`/`hasOwnProperty` 四个原型碰撞码 |
| medium · `key_concurrency_test.go` 断言失败后挂住的受控 handler 拖住 `httptest.Server.Close`（ relay `TotalTimeout` 默认 300s，单断言失败变成分钟级挂起）；拒绝探针用阻塞内容，错误受理时同步调用方也被挂 | **已修**。`keyConcurrencyInstallation` 末尾注册 `test.Cleanup(func() { close(fixture.release) })`（`key_concurrency_test.go:114`）：注册时机在 `governedInstallationWithHandler`（其内部经 `localServer` 注册 `server.Close`）之后，Cleanup LIFO 保证先无条件放行、后关服务器。三处同步拒绝探针（plain、streaming、limit-changes 子测试）由 `keyConcurrencyHold` 改为 `keyConcurrencyPlain`，错误受理时探针立即拿到 200 并由既有断言干净失败；保持在途请求仍用 `kc hold` |
| low · `tests/verify/main_test.go` `TestRunnerSIGTERMPersistsCleanup` 同类非原子 cancel-ready 写入 | **已修**。夹具脚本改为写 `$CANCEL_READY.part` 后 `mv` 就位（`main_test.go:239`），与执行 7 在 `TestFixedRunnerReceipts` 引入的模式一致；全文件再无非原子 `$CANCEL_READY` 写入 |
| low · `tests/verify/main_test.go` gate 2s 吃掉父期限 8s 的余量，父期限可能先于 gate 超时而给出误导失败 | **已修**。`TestFixedRunnerReceipts` 父期限 8s→30s（`main_test.go:459`），gate 预算仍 2s、`GateTimeoutMilliseconds` 期望仍 2000、“gate timeout must precede parent timeout” 断言原样保留——门禁验证语义不变，只扩大父/gate 余量 |
| low · `console-visual.mjs:15` 新增 `'当前在途'` 期望永不独立失败（表格行名“当前在途请求”已包含该子串） | **已修**。改为摘要行专属片段 `' / 当前在途 '`（只存在于 `limitSummary` 的“在途请求上限 N / 当前在途 M”首段）；表格行名“当前在途请求”断言保留 |
| low · `console.mjs:189` 对一次性渲染的 `usage.concurrency` 做 DOM 断言，而上一阶段浏览器取消的 SSE 要等服务端感知断连才归还名额，可能烧满 30s 超时并给出误导失败 | **已修**。在 DOM 断言前用既有 `waitForKeyConcurrency(page,tenant,issued.id,0)` 先轮询管理接口的权威在途数（`console.mjs` `key-concurrency-limits` 阶段），归零后再核对渲染文本“在途请求上限 2 / 当前在途 0” |

### 9.2 archcheck 五项模型发现的逐项分类（对照已验 base `70a4f55`）

候选 diff 的**生产 Go 代码与 base 字节一致**（`git diff 70a4f55 266d928 -- internal/relay/` 仅 `web/workspace.js`），逐项证据：

| 发现 | 涉及对象与 base 对照 | 分类 |
|---|---|---|
| 1. relay 单包混合 HTTP/计费/身份/路由/存储（`billing.go tenantBills`、`console_api.go manageLimits`） | 两文件与 base 字节一致（`git diff --quiet` 验证） | 历史存量，非本次新增 |
| 2. 路由依赖 `*http.Request`/SQL/`http.Client`（`routing.go`、`routed_proxy.go`） | 同上，字节一致 | 历史存量 |
| 3. 模型授权 SQL 三处重复（`accounting.go admit`、`console_keys.go authorizeModel`、`server.go listModels`） | 同上，字节一致（含本需求的并发准入代码，也早在 base） | 历史存量 |
| 4. `Server` 集中持有会话/路由/健康/延迟/配置状态（`server.go`、`console.go configurationChanged`） | 同上，字节一致 | 历史存量 |
| 5. `workspace.js` 单文件全局 state + `renderPage` if 链 + `api` 混入会话清理 | 文件本次有改动（+23 行功能），但被引用的 `state`（:15）、`renderPage`、`api` 副作用三处结构均未在本 diff 中触碰；功能行沿用既有结构 | 历史存量（本需求未加重耦合，仅按既有模式追加功能行） |

结论：五项均为独立历史结构债务，不属于本次需求引入或加重的回归，本轮不做拆包重构（超出本需求边界，且会危及已验基线）。后续建议：按能力拆分 relay 包（计费/身份/路由/存储）、为路由引入授权与决策端口及上游适配器接口、抽取单一模型授权策略对象、按页面拆分 workspace.js 控制器——均为独立债务项，建议在路线图中单列，不与本需求合并交付。架构工具规则扫描本轮“未发现规则违规”，与 base 判定路径一致；首个审查回执（exit 10）按原样保留于 `harness-output/code-review/`。

### 9.3 本轮回补验证（沙箱内，真实执行；`GOCACHE` 指向沙箱可写目录，属环境适配非代码改动）

| 入口 | 结果 |
|---|---|
| `node --test tests/browser/*.test.mjs` | 289 passed / 0 failed（含新增 Playground 未知码回归 1 项） |
| `node --check` console.mjs / console-visual.mjs / workspace.test.mjs | 语法通过 |
| `gofmt -l internal/relay tests/verify` | 无输出 |
| `go vet ./internal/relay ./tests/verify` | exit 0 |
| `go test -count=1 ./tests/verify` 全包 | `ok model-relay/tests/verify 19.96s`（含新 30s 父期限的 timeout_gate 与原子化 SIGTERM 夹具） |
| `go test -run TestFixedRunnerReceipts ./tests/verify` ×5 | 5/5 通过 |
| `go test -run TestRunnerSIGTERMPersistsCleanup ./tests/verify` ×3 | 3/3 通过 |
| `go test -c`（internal/relay、tests/verify）与 `go build ./...` | 编译通过 |
| `go test -run 'TestKeyConcurrencyLifecycle/plain' ./internal/relay` | 沙箱仍拒监听（`bind: operation not permitted`），真实 HTTP 断言交宿主固定回归 |

### 9.4 交宿主固定回归重点（本轮）

- `npm test`（即 `make verify` 全链路）在同一候选上 exit 0；重点看 `go test -race ./internal/relay` 的 `TestKeyConcurrencyLifecycle` 八子测试（含改探针后的 plain/streaming/limit-changes 拒绝断言与 `close(fixture.release)` 清理不干扰通过路径）与 `TestKeyConcurrencyRealProcessCrashRecovery`。
- `tests/verify` 在宿主负载下无 cancel-ready 类竞态；`timeout_gate` 的 gate 2s/父 30s 余量下仍先 gate 超时。
- `browser` 三宽度阶段的 `key-concurrency-*`：确认 `waitForKeyConcurrency` 预轮询后 DOM 摘要断言稳定；`console-visual` 的 `' / 当前在途 '` 片段通过。
- 未验项不变：真实供应商并发 **Not Run**（无凭据），向量/Embeddings **Not Run / 待集成**（入口不存在），多实例额度非目标。

## 10. 返工轮次（执行 13）：双审查 exit 20 的 OCR 修复；archcheck 属平台侧引用校验

执行 12 双审查 exit 20（候选 `780e5d0`，源码未变）：OCR exit 10 六条实质发现；archcheck exit 2 为平台侧校验——模型已返回结果，但引用校验器要求 `internal/relay/server.go` 的一处引用精确唯一定位而未通过（`harness-output/architecture/latest-report.md`：“检查未完成：evidence quotation must match one exact unique span: internal/relay/server.go”）。本候选 diff 不含 `server.go`（产品代码仅 `workspace.js`，见 `git diff --stat`），规则扫描本身“未发现规则违规”。按用户指示：不更改项目架构配置、引用校验器或放松门禁，该项留平台侧处理；首个审查回执与 `harness-output/` 原样保留。

### 10.1 OCR 六条发现的处置（生产 Go 代码仍未改）

1. **`key_concurrency_process_test.go` 子进程日志排空（low）**：`command.Stderr` 由 `io.Discard` 改为并入已排空的 stdout 管道（testing 输出、panic、race 报告不再丢失）；扫描协程见到 `RECOVERY_READY` 后不再返回，持续排空并把非标记行追加到互斥保护的缓冲；新增 `test.Cleanup` 转储缓冲（先注册转储、后注册 kill，LIFO 下先杀进程再转储，避免向已结束的测试 Log）。标记与 EOF 通知改为非阻塞发送，start() 超时返回后协程不泄漏。scanner 缓冲上限提到 1 MiB 防长行。
2. **`key_concurrency_test.go` 超时探针自带期限（medium）**：探针改用 `context.WithTimeout(10s)`，超时强制回归时探针以干净的 `context deadline exceeded` 失败而非挂到 `-test.timeout`；`keyConcurrencySlow` 处理器补 `select { case <-fixture.release: ... }` 安全阀，夹具清理可放行该分支。
3. **取消路径补 `defer cancel()`（low）**：`client cancel releases the slot` 子测试在 `WithCancel` 后立即 `defer cancel()`，前序断言失败时流与其名额随测试清理释放，失败报告不再被残留占用误导。
4. **`console.mjs` 轮询后有效刷新再断言摘要（medium）**：`key-concurrency-limits` 阶段把 `waitForKeyConcurrency(...,0)` 移到 `save()` 之前——`edit()` 成功路径（workspace.js:128-129）只做一次性 `syncTenants()+renderPage()` 快照，现保证该渲染发生在权威在途数归零之后，DOM 摘要断言（`在途请求上限 2 / 当前在途 0`）检查的即是已释放状态；原端到端断言文本与覆盖不变。
5. **删除死分支 guard（low）**：`pressNav('调用测试')` 重渲染后 `callForm()`（workspace.js:277）总是新建未勾选复选框，`if(await streaming.isChecked())await streaming.uncheck();` 恒假，已删。
6. **响应等待与点击合并（low）**：三处 `deniedCall` 及 `allowed` 的“先建 waitForResponse、再 click、再自赋值 await”改为 `Promise.all([waitForResponse, click])[0]`，点击抛错立即以真实错误失败，不再遗留悬空 waitForResponse 在 `browser.close()` 时产生掩盖性 unhandled rejection。

### 10.2 本轮回补验证（沙箱内，真实执行；`GOCACHE` 指向沙箱可写目录，属环境适配非代码改动）

| 入口 | 结果 |
|---|---|
| `node --test tests/browser/*.test.mjs` | 289 passed / 0 failed |
| `node --check tests/browser/console.mjs` | 语法通过 |
| `gofmt -l internal/relay tests/verify` | 无输出 |
| `go vet ./internal/relay ./tests/verify` | exit 0 |
| `go test -c ./internal/relay`、`go build ./...` | 编译通过 |
| `go test -count=1 ./tests/verify` 全包 | `ok model-relay/tests/verify 20.712s` |
| `go test -run 'TestKeyConcurrencyLifecycle\|TestKeyConcurrencyRealProcessCrashRecovery' ./internal/relay` | 沙箱拒绝本地监听（`bind: operation not permitted`），真实 HTTP 断言交宿主固定回归；与既往轮次相同的环境限制，非代码失败 |

### 10.3 交宿主固定回归重点（本轮）

- `npm test`（即 `make verify` 全链路）在新候选上 exit 0；重点：`go test -race ./internal/relay` 的 `TestKeyConcurrencyLifecycle` 八子测试（有界超时探针 504 契约、slow 释放阀与 `defer cancel()` 不干扰通过路径）与 `TestKeyConcurrencyRealProcessCrashRecovery`（合并 stderr 后 worker 就绪与重启语义不变）。
- `browser` 三宽度 `key-concurrency-*` 阶段：保存前预轮询后的一次性渲染稳定显示 `当前在途 0`；Promise.all 改写的四处发送断言（两处 429 + SSE 429 + 释放后 200）通过；删除 guard 后非流式拒绝路径不变。
- 合同不变：`key_concurrency_exceeded` / `tenant_concurrency_exceeded` 错误码、429 状态、Request ID 头体一致、零 attempts 记录、固定套件与独立 QA 判定路径均未动。
- 未验项不变：真实供应商并发 **Not Run**（无凭据），向量/Embeddings **Not Run / 待集成**（入口不存在），多实例额度非目标；archcheck 引用定位项为平台侧待处理。

## 11. 返工轮次（执行 16）：双审查 exit 20 的三条 OCR 发现修复；archcheck 仍为平台侧引用校验

执行 15 双审查 exit 20（候选 `d0a2898`，源码未变）：OCR exit 10 三条实质发现（`harness-output/code-review/report.md`）；archcheck exit 2 仍是平台侧校验——模型已返回结果，但 `internal/relay/server.go` 的 `map[string]session` 引用在源码中出现 2 处，引用校验器无法精确唯一定位。按用户指示：不修改模型、工具、门禁、架构约定或业务代码来迁就引用，留平台侧处理；首个审查回执与 `harness-output/` 原样保留。本轮仍只改测试与浏览器脚本，生产 Go 与 `workspace.js` 未动。

### 11.1 OCR 三条发现的处置

1. **`key_concurrency_process_test.go` 转储竞态（low）**：扫描协程新增 `drained` 通道（`defer close(drained)`），循环在管道 EOF（进程退出后）时关闭它；证据转储 Cleanup 在读 `outputLines` 前先 `<-drained`。kill Cleanup 后注册、LIFO 下先杀进程并 `Wait()`，管道随即 EOF，因此等待永落在已退出的进程上，不为诊断本身引入等待；崩溃尾部（panic/race 报告）在转储前必定收齐。
2. **`console.mjs` 清除限额断言错配租户卡（medium）**：`key-concurrency-clear` 阶段原断言 `page.locator('#content').getByText('在途请求上限 不限 / 当前在途 0').first()` 实际命中限额页顶部恒为“不限”的租户摘要，PUT 未生效也会通过。现限定到本次被编辑 Key 的卡片（`keyCard().getByText(...)`，与其他卡片内断言一致），并加服务端权威回读：`keyConcurrencyLimits()` 返回的 `limits.concurrency` 必须为 null（已清除）、`usage.concurrency` 为 0，结果记入 `diagnostics.key_cap_cleared` 供失败快照定位。相邻 195/204/240 三处断言值（2/0、0/0、1/0）与租户“不限”文本天然不同，OCR 已核实安全，未动。
3. **`workspace.test.mjs` “不重试”承诺无行为断言（low）**：`playgroundFailureOutput()` 现在统计 fetch 桩调用次数并返回 `fetches`。新增 `playground concurrency denials issue exactly one request per submission`：普通 HTTP（429 + `key_concurrency_exceeded`）与 SSE（200 流内错误帧 `tenant_concurrency_exceeded`）各经真实 `callForm` 提交一次，断言 `fetches === 1`、拒绝文案与“本页不会自动重试”提示、Request ID 落记录按钮——静默重发（双重上游派发、双重计费）回归会以 2 次调用失败。既有未知错误码测试（普通 + SSE）同步补 `fetches === 1` 断言。

### 11.2 本轮回补验证（沙箱内，真实执行；`GOCACHE` 指向沙箱可写目录，属环境适配非代码改动）

| 入口 | 结果 |
|---|---|
| `node --test tests/browser/*.test.mjs` | 290 passed / 0 failed（含新增 1 例） |
| `node --check tests/browser/console.mjs` | 语法通过 |
| `gofmt -l internal/relay tests/verify` | 无输出 |
| `go vet ./internal/relay ./tests/verify` | exit 0 |
| `go test -c ./internal/relay`、`go build ./...` | 编译通过 |
| `go test -count=1 ./tests/verify` 全包 | `ok model-relay/tests/verify 21.912s` |
| `go test -run 'TestKeyConcurrencyRealProcessCrashRecovery' ./internal/relay` | 沙箱拒绝本地监听（`listen tcp 127.0.0.1:0: bind: operation not permitted`），真实 HTTP 断言交宿主固定回归；与既往轮次相同的环境限制，非代码失败 |

### 11.3 交宿主固定回归重点（本轮）

- `npm test`（即 `make verify` 全链路）在新候选上 exit 0；重点：`go test -race ./internal/relay` 的 `TestKeyConcurrencyRealProcessCrashRecovery`（drained 通道后 worker 就绪/重启语义不变、无新增挂起）与 `TestKeyConcurrencyLifecycle` 全部子测试。
- `browser` 三宽度 `key-concurrency-clear` 阶段：卡片限定断言命中 Key 卡而非租户摘要；`keyConcurrencyLimits` 服务端回读确认 `concurrency` 已清除为 null；其余 `key-concurrency-*` 阶段与 console-visual 片段不变。
- 合同不变：`key_concurrency_exceeded` / `tenant_concurrency_exceeded` 错误码、429 状态、Request ID 头体一致、零 attempts 记录、固定套件与独立 QA 判定路径均未动。
- 未验项不变：真实供应商并发 **Not Run**（无凭据），向量/Embeddings **Not Run / 待集成**（入口不存在）；archcheck 引用定位项为平台侧待处理，本候选不改 `server.go`。

## 12. 返工轮次（执行 19）：双审查 exit 10 的六条 OCR 发现修复；archcheck 增量核对

执行 18 双审查综合 exit 10（候选 `3940840`，源码未变）：OCR exit 10 共六条实质发现（2 medium、4 low，见 `harness-output/code-review/report.md`，首个审查回执原样保留）；archcheck exit 1 模型返回 findings，但其 5 组引文经与冻结 base `70a4f55` 对照均早已存在、且多个涉及文件本候选完全未改，按用户指示不放松门禁、不为本需求引入网关级重构，仅对本候选增量负责（见 12.3）。本轮生产代码仅改 `internal/relay/web/workspace.js` 一处错误处理；其余为测试与浏览器脚本。

### 12.1 OCR 六条发现的处置

1. **`workspace.js` 错误体读取 blanket catch（medium，唯一生产代码改动）**：`if(!response.ok)` 分支原来 `try{value=await response.json();}catch{value=null;}` 吞掉一切读取失败——网关/WAF 返回 502/504 HTML 页或空体时用户只见“未知错误”且丢失 HTTP 状态；响应头到达后点击“停止本地接收”或网络中断时 AbortError/TypeError 被误报为“未知错误”。现仅把 `SyntaxError` 视为“正文不是 JSON”并降级到状态回退（`value?.error?.code ?? 'HTTP '+response.status`），AbortError/网络 TypeError 原样重抛，由既有 catch 分支保持“已停止本地接收；上游用量可能待确认。”/“网络请求失败”提示；无 `error.code` 的合法 JSON 也同样落到 HTTP 状态而非“未知错误”。
2. **`workspace.test.mjs` 200 流内并发拒绝场景不可产生（low）**：并发拒绝发生在 `admit()` 受理前（`accounting.go:290`），经 `failure()` 以 429 JSON 返回（`proxy.go:158-166`）；200 流只能携带 `stream_interrupted`/`upstream_protocol_error` 等中断码，且上游含 `error` 的帧会被 `validResponse` 拒绝（`protocol.go:333-335`）。原 SSE 用例用 200 流内 `tenant_concurrency_exceeded` 帧，既不可能由本网关产生，又把“未触达上游、不计费”声明固化到已开始流上。现：并发拒绝用例的 SSE 分支改为勾选 SSE 后仍收到前置 429 JSON（与 `console.mjs` `key-concurrency-denied-sse` 端到端路径一致），保留单次发送断言；另新增 `playground mid-stream interrupt renders real interrupt semantics without the no-fee claim`——200 流先渲染 `partial` delta，再收到真实 `stream_interrupted` 错误帧，断言已渲染 delta 保留、按通用失败显示 Request ID、且**不**出现“未触达上游/本页不会自动重试”声明。
3. **`key_concurrency_process_test.go` 重复收割（low）**：`start()` 改为返回 `wait(kill bool) error` 闭包，`waited` 标志保证每个 worker 只被 `Wait()` 一次；测试体内对首个 worker 的故意 kill 改经 `workerWait(true)`，被信号杀死的预期退出错误记为日志证据而不是丢弃；清理函数对未收割的 worker（第二个）kill 并记录真实退出错误，对已收割的不再二次 `Wait()`/`Kill()`。同时 `command.Start()` 的错误不再丢弃（`test.Fatalf("worker process start: %v", err)`），失败路径上关闭 `StdoutPipe` 留下的读端。
4. **`key_concurrency_process_test.go` crash 前请求结果被丢弃（low）**：结果（状态/Request ID/body/err）经容量 1 的缓冲 channel 传回，由主协程在 `<-callEnded` 之后 `test.Logf` 记录；协程本身不再触碰 `*testing.T`，提前失败路径不会因迟到的 goroutine 日志 panic，受理前失败（如 401/配置错误）不再被笼统的“dispatch 未到达受控上游”超时掩盖。
5. **`tests/verify/main_test.go` 门禁预算双写（low）**：新增共享变量 `gateBudget := 2 * time.Second` 同时喂给 `runWithGateTimeout(ctx, gateBudget)` 与回执断言 `expectedTimeout = gateBudget.Milliseconds()`，两处不会再静默失步。
6. **`console.mjs` 清除限额回读可假通过（medium）**：`limits` 载荷中 `Concurrency *int64` 无 `omitempty`，真实清除必定回读显式 `"concurrency": null`；原 `cleared.limits?.concurrency == null` 在 `limits` 缺失或字段被丢弃时同样为真且用了宽松 `==`。现改为 `typeof cleared.limits==='object' && cleared.limits!==null && Object.hasOwn(cleared.limits,'concurrency') && cleared.limits.concurrency===null`，响应形态变化会在 `key-concurrency-clear` 阶段直接失败。

### 12.2 本轮回补验证（沙箱内，真实执行；`GOCACHE` 指向沙箱可写目录，属环境适配非代码改动）

| 入口 | 结果 |
|---|---|
| `node --test tests/browser/*.test.mjs` | 292 passed / 0 failed（较上轮 +2：中流中断语义、非 JSON/中止/网络错误体处理） |
| `node --check tests/browser/console.mjs`、`node --check internal/relay/web/workspace.js` | 语法通过 |
| `gofmt -l internal/relay tests/verify` | 无输出 |
| `go vet ./internal/relay ./tests/verify` | exit 0 |
| `go build ./...`、`go test -c ./internal/relay` | 编译通过 |
| `go test -count=1 ./tests/verify` 全包 | `ok model-relay/tests/verify 22.273s`（含 `timeout_gate` 共享预算断言） |
| `go test -run TestKeyConcurrency ./internal/relay` | 沙箱拒绝本地监听（`listen tcp 127.0.0.1:0: bind: operation not permitted`），真实 HTTP 断言交宿主固定回归；与既往轮次相同的环境限制，非代码失败 |

### 12.3 archcheck 发现的增量核对（对照已验 base `70a4f55`）

- archcheck 的 5 组引文（包职责、路由耦合、授权 SQL、`Server` 状态、控制台代码组织）在冻结 base 中均已存在，多个涉及文件（含 `internal/relay/server.go`）本候选 diff 完全未触及，属历史存量，留维护方另处理。
- 本候选 diff 中唯一触及 archcheck 关注域的增量是 `internal/relay/web/workspace.js`（控制台静态资产）：本轮改动为 `callForm` 错误处理单行的局部细化与既有 `concurrencyFailure` 回退码，未新增函数、未改变模块边界，未加重“控制台代码组织”存量；其余改动均为测试/浏览器脚本与文档，不在架构规则范围。
- 未修改审查器、架构配置、引用校验器或门禁；`harness-output/` 首个审查回执原样保留。

### 12.4 交宿主固定回归重点（本轮）

- `npm test`（即 `make verify` 全链路）在新候选上 exit 0；重点：`go test -race ./internal/relay` 的 `TestKeyConcurrencyRealProcessCrashRecovery`（`wait` 闭包单次收割后就绪/崩溃/重启语义不变、崩溃退出与 crash 前请求结果进入日志、无新增挂起）与 `TestKeyConcurrencyLifecycle` 全部子测试。
- `browser` 三宽度 `key-concurrency-clear` 阶段：卡片限定断言 + 服务端回读必须是显式 `concurrency:null`；Playground 拒绝文案因回退码改动保持原样（真实 429 带 `key_concurrency_exceeded`，走并发专属分支，不受 `HTTP <status>` 回退影响）。
- 合同不变：`key_concurrency_exceeded` / `tenant_concurrency_exceeded` 错误码、429、Request ID 头体一致、零 attempts、固定套件与独立 QA 判定路径均未动；`workspace.js` 行为变化仅限非 JSON/中止/网络错误体与无 code 响应的提示细化。
- 未验项不变：真实供应商并发 **Not Run**（无凭据），向量/Embeddings **Not Run / 待集成**（入口不存在）；archcheck 存量项与引用定位由维护方/平台侧处理。

## 13. 返工轮次（执行 27）：main 58f6dcb1 基线对齐、React 落点实现与冲突消解

本轮在独立工作区、同一 Issue #112 上以 `main@58f6dcb1` 为基线继续。旧 `workspace.js` 侧改动按迁移后的 React 组件重新实现；工作树遗留的 `tests/browser/console.mjs`、`tests/verify/main_test.go` 冲突标记与 `package.json` 重复 `scripts` 已消解。**Go 生产代码未改**；Go 改动只在新增长期回归的夹具。

### 13.1 冲突消解（不丢失主干旅程）

- `tests/browser/console.mjs`：保留 main 的 `downloadMarkdown`/`noDownload` 辅助、SSE（含 `selectOption` 与截图）、cancel（含导出“生成中/已停止”断言与停止按钮）、`records-request-id`、`rotate`、`search`、`invitation` 等阶段与 `selectOption` 用法。并发阶段插入到 cancel 之后、`records-request-id` 之前；模型字段按当前 React 的 `<select>` 使用 `selectOption`。选择已有 Key 的 SSE 拒绝走 `/admin/api/workspace/playground/chat/completions` 路径。
- `tests/verify/main_test.go`：冲突块采用 main 的原子 ready 回执（`.tmp`+rename）、`timeout_gate` 场景发布顺序、`timeoutGateFixtureBudget` 与父期限；删除因采用 main 常量而不再使用的 `gateBudget`。保留 Issue #112 侧 `TestRunnerSIGTERMPersistsCleanup` 的 `.part`+rename 原子化修复（与 cancel-ready 同类竞态），未改变门禁判定语义（`gate timeout must precede parent timeout` 等断言原样）。
- `package.json`：回到 main 的单一 `scripts` 对象（`build:console`、`typecheck:console`、`test:console`、`test`=`make verify`、`verify`、`console-build`），无重复键；`npm test` 仍指向完整 `make verify`。
- 已删除的 `internal/relay/web/workspace.js` / `tests/browser/workspace.test.mjs` 保持删除，未恢复。

### 13.2 React 实现（当前落点）

| 文件 | 改动 |
|---|---|
| `web/src/shared/copy.ts` | `keys` 说明改为“在途请求额度”；`limits` 说明改为“在途请求独立生效；留空不限、0 拒绝新请求” |
| `web/src/features/editors.tsx` | `limitsEditor` 字段标签“本地并发”→“在途请求上限”；仅 `concurrency` 使用专属帮助文本（留空不限/0 拒绝/正整数为同时受理上限；只影响后续受理），其余字段帮助不变；提交仍把空值转 `null` |
| `web/src/shared/ui.tsx` | `LimitSummary` 首段追加“ · 在途请求上限 N / 当前在途 M”（`null`→“不限”）；行名“本地活跃并发”→“当前在途请求”；`concurrency` 空上限的“有效上限/剩余”显示“不限”，其他维度仍“无限” |
| `web/src/features/keys.tsx` | 新增“在途请求（当前 / 上限）”列（`usage.concurrency` / `limits.concurrency`，`null`→“不限”），复用页面已逐 Key 读取的 `GET .../limits`，不新增请求 |
| `web/src/shared/error-codes.ts` | 两个并发码通用文案“并发已满”→“在途请求已达上限”/“在途请求已达租户上限” |
| `web/src/features/playground.tsx` | `gatewayFailure` 只对 `key_concurrency_exceeded`/`tenant_concurrency_exceeded` 精确匹配并给出专属原因与“未触达上游、不计 RPM/TPM/费用、名额结束归还、不自动重试”；删除“限额窗口”前缀匹配。非 2xx 只读一次正文并分流：空体/非 JSON/JSON 语法错误/缺 `error.code` 各自保留 HTTP 状态，`X-Request-ID` 优先、body `request_id` 回退，两者皆缺显示“未知”；正文读取中途非 Abort 错误保留状态并提示费用可能待确认，AbortError 仍按“已停止”。失败轮新增“错误码：/Request ID：”行；200 已开始流式后的错误帧改用“流已开始，费用可能待确认；本页不会自动重试”，不显示入站并发版式、不宣称无费用 |

`playground-export` 只读取 `errorText`/`errorHint`，流中失败导出相应显示真实中断提示；`web/tests/playground.test.tsx` 的旧“限额窗口”断言与流失败导出断言同步更新。

### 13.3 Go 回归夹具修正（`internal/relay/key_concurrency_process_test.go`）

按设计第 5 节与首份 OCR 回执：

1. **先排空再收割**：`start()` 的 `wait(kill)` 在 `Wait()` 前等待扫描协程读到管道 EOF（上限 5 秒）；单一 Cleanup 负责“kill → 等 drain → Wait → 转储”，不再先 `Wait()` 关闭读端而丢 panic/race 尾部。测试体内故意的首 worker kill 也经同一 `wait(true)`，`waited` 保证只收割一次。
2. **goroutine 不写 `testing.T`**：重启后保持中的请求结果经容量 1 的缓冲 channel 交回主协程断言，提前 `Fatalf` 不会产生 “Log in goroutine after test has completed”。
3. **客户端可见非成功**：crash 前请求结果现在断言非 2xx（`err != nil` 或状态不在 200–299），不再只记日志；持久记录仍须为 `process_interrupted`。

`internal/relay/key_concurrency_test.go` 复核后无需再改：夹具已有无条件 `close(fixture.release)` 清理（注册在 `localServer` 关闭之后，LIFO 先放行）、拒绝探针用非阻塞 `kc plain`、超时探针自带 10s `context.WithTimeout`、`kc slow`/`kc sse hold` 均可被释放令牌或请求 context 放行、取消子测试 `defer cancel()`。

### 13.4 浏览器 `key-concurrency` 阶段（三视口）

1. `/limits` 读回辅助先校验响应形状（`limits`/`usage` 对象且 `usage.concurrency` 为数字），失败给出可归因错误；`waitForKeyConcurrency` 5 秒上限轮询。
2. 上限 2：保存前先轮询服务端在途为 0，再保存并读回 Key 卡片“在途请求上限 2 / 当前在途 0”，Key 列表 `0 / 2`。
3. 上限 0：卡片“在途请求上限 0 / 当前在途 0”，Key 列表 `0 / 0`。
4. Playground 手工普通调用单次 429：断言实际只发出 1 个网关请求、`X-Request-ID`、`#call-output` 含中文原因/错误码/Request ID，受控上游 dispatch 计数不增；打开同 ID“已拒绝”记录。
5. “选择已有 Key”SSE 单次 429：同一把 Key 的额度不被选择路径绕过；同样断言单次请求、错误码与 dispatch 不增；之后取消勾选并切回手工来源。
6. 上限 1：Node `fetch` 占用外部 SSE 并读首帧，轮询在途 1、Key 列表 `1 / 1`；Playground 429；`AbortController` 中止后轮询归 0，重新填入消息（`send()` 会清空输入）后 Playground 200。
7. 清空：卡片限定断言“在途请求上限 不限 / 当前在途 0”；服务端读回显式 `concurrency:null`（缺字段/缺 `limits` 失败）；再回 Key 列表断言本次编辑行的 `0 / 不限`。
8. `dispatches` 与 `console-faults.mjs` 共用导出的 `upstreamDispatches`，不再复制受控上游契约。

`tests/browser/console.go` 保留 `controlled cancel input` 的 15 秒挂起上限，给外部 SSE 阶段（读首帧→核对在途→Playground 429→中止）留出余量；既有 cancel 阶段立即中止，不受影响。

### 13.5 本节点实际执行的验证（沙箱内）

| 入口 | 结果 |
|---|---|
| `node web/scripts/console-build.mjs` | 构建通过（嵌入资源更新，产物被忽略不入库） |
| `make console-test`（构建 + 错误码覆盖 + `tsc --noEmit` + 全量 vitest） | exit 0；23 个测试文件 146 例全通过（含新增 `limits-concurrency.test.tsx` 与 Playground 错误边界/单次请求用例） |
| `node --test tests/browser/*.test.mjs` | 70 passed / 0 failed |
| `node --check tests/browser/console.mjs`、`console-faults.mjs` | 语法通过 |
| `gofmt -l cmd internal tests` | 无输出 |
| `go vet ./internal/relay ./tests/verify` | exit 0 |
| `go test ./internal/relay -run '^$' -count=1` | 编译通过（无测试执行） |
| `go test -count=1 ./tests/verify` | `ok model-relay/tests/verify 39.764s`（含冲突消解后的固定夹具语义） |
| `go test ./internal/relay -run 'TestKeyConcurrencyLifecycle' -count=1 -v` | **沙箱限制未通过**：`listen tcp 127.0.0.1:0: bind: operation not permitted`；代码已编译，真实 HTTP 断言交宿主 |
| `python3 -I .harness/archcheck/inspect_project.py` | `status=conformant`，快照 `2dab6f1b5c892668ae7a7662cd159a9aa295bfe85180d9ece6a97406a31e617c` |

本节点沙箱不能监听本地端口，故真实 HTTP/SSE、Key 级子进程重启与 Playwright 三视口旅程**未在本节点执行**，不构成本地通过证据。

### 13.6 交固定回归与后续

宿主 Connector 在同一候选上执行并留存回执：

```sh
go test -race ./internal/relay -run 'TestKeyConcurrency' -count=1 -v
make frontend-test
make browser
make verify-change
make verify
make architecture-check
```

重点：

- `TestKeyConcurrencyLifecycle` 八子测试与 `TestKeyConcurrencyRealProcessCrashRecovery`（drain→Wait 顺序、崩溃前请求客户端可见非成功）；
- 三视口 `key-concurrency-*`：上限 2/0/1/清空、手工与“选择已有 Key”SSE 单次 429、外部 SSE 占用与释放后 200、Key 列表 `0/不限`；
- `make verify-change` 与完整 `make verify` 均 exit 0；同源双工具审查与独立 QA。

未验项：真实供应商并发 **Not Run**（无凭据/无真实响应）；向量 / Embeddings **Not Run / 待集成**（入口不存在）；多实例/分布式额度非目标。受控上游只是确定性测试上游，不是供应商集成证据。未新增表、管理端点或第二套限流器；未修改 `architecture.json`、审查器或门禁。

## 14. 固定回归首轮失败修复（本轮）

### 14.1 失败现象与归因

固定回归（`go run ./tests/verify -change`，候选 `58f6dcb1` + 本工作区改动）在
`browser-console-quick: go run ./tests/browser -quick` 失败，其余选中组
（core、go-tests-browser、go-tests-verify、node-frontend、node-react-components）
均 exit 0。失败阶段 `key-concurrency-denied-sse-1280`：

```
locator.selectOption: strict mode violation: getByLabel('已有 Key') resolved to 2 elements:
  <input type="radio" value="selected" name="call-source"/> aka getByRole('radio', { name: '选择已有 Key' })
  <select id="call-key-select">…</select> aka getByLabel('已有 Key', { exact: true })
```

原因是主干 #172 在 Playground 新增“选择已有 Key”单选项后，其可访问名包含
“已有 Key”，与既有 `<label htmlFor="call-key-select">已有 Key</label>` 在
非精确 `getByLabel` 下同时命中。产品行为本身正确（该阶段已成功得到 429），
只是测试定位器不再唯一。

### 14.2 最小修复

`tests/browser/console.mjs` 的“选择已有 Key”SSE 阶段改用
`page.getByLabel('已有 Key',{exact:true})`，与同文件其他字段（`公共模型名`、
`消息`、`在途请求上限`）一致。未改产品代码、断言、浏览器阶段顺序或其他定位器。

### 14.3 本轮实际执行

| 入口 | 结果 |
|---|---|
| `node --check tests/browser/console.mjs` | 通过 |
| `node --test tests/browser/*.test.mjs` | 70 passed / 0 failed |
| `make browser-quick` | **沙箱限制**：`listen tcp 127.0.0.1:0: bind: operation not permitted`，无法在研发沙箱执行；交固定回归宿主 |

真实 HTTP/SSE、三视口 Playwright 与 `make verify` 仍须由固定回归在宿主执行；
本节点只证明定位器修复与辅助套件保持通过。

## 15. 固定回归第二轮失败修复（本轮，执行 31）

### 15.1 失败现象与归因

宿主固定回归（`make verify-change`，候选为 `58f6dcb1` + 本工作区改动）在
`browser-console-quick: go run ./tests/browser -quick` 的
`key-concurrency-denied-sse-1280` 阶段失败：

```
page.waitForResponse: Timeout 30000ms exceeded while waiting for event "response"
call_invalid_controls: 1, call_key_disabled: true, call_round_count: 1,
call_output_text: "...在途请求已达上限（该 API Key）... Request ID：d7Td..."
```

失败快照显示 `#call-output` 仍只有手工调用一轮，且 `#call-form` 存在 1 个
`:invalid` 控件。归因：React Playground 的 `send()` 每次尝试后执行
`setMessage('')`（`web/src/features/playground.tsx`），而 `#call-message` 是
`required` 文本域。`key-concurrency-denied` 的手工 429 后消息已被清空，
`key-concurrency-denied-sse` 切换来源后直接点击“发送”，浏览器原生约束校验
阻止了表单提交，根本未发出网关请求；`waitForResponse` 因无响应事件而超时。
这不是服务端并发行为问题（前一阶段手工 429 已证明服务端正确）。

### 15.2 最小修复

`tests/browser/console.mjs` 的 `key-concurrency-denied-sse` 阶段在点击“发送”
前重新填入“消息”（与 `key-concurrency-release` 既有做法一致），使选择已有 Key
的 SSE 拒绝成为真实网关请求，从而继续断言单次请求、429、错误码、Request ID
与受控上游 dispatch 不增。未改产品代码、断言、阶段顺序、错误契约或其他定位器。

### 15.3 本轮实际执行的验证（沙箱内）

| 入口 | 结果 |
|---|---|
| `node --check tests/browser/console.mjs` | 通过 |
| `node --test tests/browser/*.test.mjs` | 70 passed / 0 failed |
| `make console-test`（构建 + 错误码覆盖 + `tsc --noEmit` + 全量 vitest） | exit 0；23 文件 146 例全通过 |
| `make format-check vet build` | exit 0（gofmt 无输出；vet、build 通过） |
| `GOCACHE=.cache/go-build go test -run '^$' ./internal/relay ./tests/browser ./tests/verify` | 三个测试包编译通过 |
| `make browser-quick` / `make verify-change` / `make verify` | **沙箱限制未执行**：`listen 127.0.0.1` 返回 `operation not permitted`（已用最小 Node 监听探针复核），真实 HTTP/SSE 与三视口 Playwright 交宿主固定回归 |

已复核上一份 OCR 回执中的各项（`keyConcurrencyLimits` 形状校验、
`upstreamDispatches` 共用、Key 列表 `0 / 不限` 回读、子进程 drain→Wait、
缓冲 channel 与 crash 前非 2xx 断言）在当前文件中均已落实，本轮无需再改。

### 15.4 交固定回归

仍须由宿主 Connector 在同一候选执行并留存回执：`make verify-change`、完整
`make verify`（含三视口 browser 与 `-race` Go 套件）、同源双工具审查与独立 QA。
真实供应商并发与向量入口保持 **Not Run**。

## 16. 固定回归第三轮失败修复（本轮，执行 33）

### 16.1 失败现象与归因

宿主固定回归（执行 32，`make verify-change`，候选 `58f6dcb1` + 本工作区改动）
中 core、go-tests-browser、go-tests-verify、node-frontend、node-react-components
五组 exit 0；`browser-console-quick` 在
`playground-export-failed-1280` 断言失败：

```
assert.ok(failedExport.text.includes('> 状态：失败（上游响应不符合协议；费用可能待确认）'))
```

失败快照的 `#call-output` 已显示新中断提示
`流已开始，费用可能待确认；本页不会自动重试。`。归因：执行 18 按验收要求把
200 已开始流的错误帧提示由 `费用可能待确认` 改为
`流已开始，费用可能待确认；本页不会自动重试。`（避免宣称无费用、采用真实中断
语义），产品与 Vitest（`playground.test.tsx:712` 已断言新整串）一致，但主干既有
浏览器阶段 `tests/browser/console.mjs` 的导出断言仍固定旧提示整串，属**测试断言
未随既定产品行为更新**，非服务端或产品缺陷。

### 16.2 最小修复

`tests/browser/console.mjs` 的 `playground-export-failed` 阶段：

1. 失败导出整串断言更新为新行为
   `> 状态：失败（上游响应不符合协议；流已开始，费用可能待确认；本页不会自动重试。）`；
2. 不降低覆盖，追加负向断言：导出不得包含入站并发拒绝专属声明
   `未触达上游` / `不计入 RPM`，把“200 已开始流不得冒用入站拒绝语义”固化到
   端到端导出产物上；
3. 原有“无生成中 / 无 Request ID、tokens、请求、耗时”的隐私与元数据断言、
   阶段顺序及后续 `重发最后一轮` 恢复断言均未改动。

未改产品代码、Go 代码、其他断言、三视口流程或错误契约。

### 16.3 本轮实际执行的验证（沙箱内）

| 入口 | 结果 |
|---|---|
| `node --check tests/browser/console.mjs` | 通过 |
| `node --test tests/browser/*.test.mjs` | 70 passed / 0 failed |
| `make console-test`（构建 + 错误码覆盖 + `tsc --noEmit` + 全量 vitest） | exit 0；23 文件 146 例全通过 |
| `make format-check vet build` | exit 0（gofmt 无输出；vet、build 通过） |
| `go test -run '^$' ./internal/relay ./tests/browser ./tests/verify` | 三个测试包编译通过 |
| `make browser-quick` / `make verify-change` / `make verify` | **沙箱限制未执行**：`net.createServer().listen` 返回 `EPERM`（本轮以最小 Node 监听探针复核），真实 HTTP/SSE 与三视口 Playwright 交宿主固定回归 |

### 16.4 交固定回归

仍须由宿主 Connector 在同一候选执行并留存回执：`make verify-change`、完整
`make verify`（含三视口 `key-concurrency-*` 与 `playground-export-*` 阶段、
`-race` Go 套件）、同源双工具审查与独立 QA。真实供应商并发与向量入口保持
**Not Run**；受控上游只是确定性测试上游，不是供应商集成证据。

## 17. 双审查第七轮意见修复（本轮，执行 36）

### 17.1 输入与判定

同源双工具第 35 步未放行（综合 exit 20）：OCR `exit 10` 给出 7 条意见；
architecture 模型返回但引用唯一性校验拒绝 `internal/relay/routing_latency.go`
的一处引文（`architecture_model_status=incomplete`）。后者按平台约定由审查侧
恢复证据，本轮未修改架构配置、引用校验器、模型或门禁，也未做网关系统级重构。
以下逐条对照 `main`（`58f6dcb1`）区分本次新增/加重与历史存量：

| # | 意见 | 定位 | 处置 |
|---|---|---|---|
| 1 | selected-key SSE 429 断言按容器匹配，可被前一轮同文案满足 | 本次新增 | 修复：限定 `#call-output .round` 最后一轮，并断言该响应自己的 `X-Request-ID` |
| 2 | `upstreamDispatches` 只验状态，缺字段时零派发断言真空通过 | 本次新增 | 修复：返回前要求 `dispatches` 为非负整数 |
| 3 | 超时子测试 `TotalTimeout==AttemptTimeout`，尝试级超时分支从未触发 | 本次新增 | 修复：`AttemptTimeout=100ms`、`TotalTimeout=10s`，断言 502/`upstream_attempts_exhausted` 且尝试记录 `timeout`/`upstream_timeout` |
| 4 | `store.Close()` 错误被丢弃，子进程失败会伪装成 ready 超时 | 本次新增 | 修复：关闭失败直接 `Fatal` |
| 5 | `latestRequestId` 取历史轮最后一个非空 ID，失败轮会误指旧记录 | 本次新增（已核实风险） | 修复：只取最新轮；仅在该轮已结束且无 ID 时提示不可用 |
| 6 | `undefined` 与显式 `null` 都渲染“不限” | 本次新增文案/列 | 修复：仅 `null` 为“不限”，缺字段为“未知” |
| 7 | 错误体 JSON 解析保留 `any` | 本次新增 | 修复：`unknown` + 窄化 `{error:{code},request_id}` |

第 3、4、6、7 条按代码证据定级：均落在本需求新增的夹具/文案/解析路径上，
修复为最小改动，不改变既有产品能力与门禁语义。

### 17.2 改动清单

- `web/src/features/playground.tsx`：详情按钮只跟随最新轮；错误体解析改
  `unknown` 窄化。
- `web/src/features/keys.tsx`、`web/src/shared/ui.tsx`：在途列/摘要区分
  `null`（不限）与缺字段（未知）。
- `web/tests/playground.test.tsx`：新增“失败轮缺少 Request ID 时按钮禁用且
  不指向此前轮次”的真实回归。
- `web/tests/limits-concurrency.test.tsx`：新增“缺字段渲染未知、绝不显示不限”。
- `tests/browser/console.mjs`：selected-key SSE 429 限定到新增轮与该响应的
  Request ID。
- `tests/browser/console-faults.mjs`：派发计数先验数值再用于零派发比较。
- `internal/relay/key_concurrency_test.go`：超时子测试显式区分尝试级与请求级
  超时，并回读尝试记录。
- `internal/relay/key_concurrency_process_test.go`：父进程 `Close` 失败立即失败。

### 17.3 本轮实际执行的验证（研发沙箱）

| 入口 | 结果 |
|---|---|
| `./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` | exit 0 |
| `vitest run web/tests/playground.test.tsx web/tests/limits-concurrency.test.tsx` | 46 passed |
| `make console-test`（构建 + 错误码 + tsc + 全量 vitest） | exit 0；23 文件 149 例 |
| `node --check tests/browser/console.mjs` / `console-faults.mjs` | 通过 |
| `node --test tests/browser/*.test.mjs` | 70 passed / 0 failed |
| `make format-check vet build` | exit 0 |
| `go test -count=1 -run '^$' ./internal/relay ./tests/browser ./tests/verify` | 三个包编译通过 |
| `make verify-change` / `make verify` / `npm test`（= `make verify`） | **沙箱限制未执行**：本机限制 IPv4 本地监听（`bind: operation not permitted`），Go 真实 HTTP/SSE 与浏览器旅程须由宿主固定回归执行 |

`npm test` 在 `package.json` 中直接映射 `make verify`，即固定全量门禁；本轮
未在沙箱内伪造通过结论。真实供应商并发与向量/Embeddings 入口保持 **Not Run**；
受控上游不是供应商集成证据。

反例核验：临时把 `latestRequestId` 还原为旧的“历史轮最后一个非空 ID”逻辑后，
新增的 `失败轮缺少 Request ID 时详情按钮不指向此前轮次` 用例在按钮 `disabled`
断言处失败（1 failed）；恢复修复后 1 passed，证明该回归能捕获原缺陷，而不是
恒真断言。

### 17.4 后续

交固定回归在同一候选重跑 `make verify-change` 与完整 `make verify`（三视口
1280/1440/390），随后同源双工具审查与独立 QA。架构审查的引文唯一性
`incomplete` 属平台侧证据恢复事项，不在本需求代码内绕过。

## 18. 固定增量回归首轮失败修复（本轮，执行 38）

### 18.1 失败现象与归因

宿主固定增量回归（回执 `test-results/verification/20261202T205149Z-3308239841`，
base `58f6dcb1`）中 `core`、`go-tests-browser`、`go-tests-verify`、`node-frontend`、
`node-react-components`、`browser-console-quick` 六组全部 exit 0；仅 `go-relay`
组 exit 1，唯一失败为：

```
--- FAIL: TestKeyConcurrencyLifecycle/timeout_releases_the_slot
    key_concurrency_test.go:526: slot must be released after timeout: status=503 err=<nil>
```

根因是测试夹具的时序前提错误，不是产品缺陷：第 17 轮把该子测试改为真正的
尝试级超时（`AttemptTimeout=100ms`、`TotalTimeout=10s`）后，失败的上游尝试仍被
记为临时失败（`internal/relay/routed_proxy.go:280-303`），被动冷却
`server.Config.Cooldown`（默认 30s）随之写入单候选健康记录
（`internal/relay/routing.go:366`）。冷却期间下一次路由无可用候选，按
`routed_proxy.go:59-64`（`len(tried)==0`）返回 503 `upstream_unavailable`。
因此第 526 行观察到的是“候选冷却”，而非“名额未释放”；同文件
“failure before response”子测试早已用缩短 `Cooldown` + 等待的方式规避同一前提。

### 18.2 最小修复

仅改 `internal/relay/key_concurrency_test.go` 的超时子测试：

- 发起慢请求前设 `fixture.server.Config.Cooldown = 100 * time.Millisecond`；
- `keyConcurrencyWait(..., 0, ...)` 确认在途归零后，等待 `Cooldown + 50ms`，
  再恢复超时配置并发起普通请求，断言 200。

断言语义不变：前段仍验证尝试级超时路径（502 `upstream_attempts_exhausted`、
尝试记录 `state=timeout / error_code=upstream_timeout`），后段仍验证超时结束后
名额归还且可再次调用；只是让后续调用不再命中与名额无关的冷却 503。未改产品
代码、门禁、架构配置或审查工具。

### 18.3 本轮实际执行（研发沙箱）

| 入口 | 结果 |
|---|---|
| `gofmt -l internal/relay/key_concurrency_test.go` | 无输出（已格式化） |
| `go test -run '^$' ./internal/relay`（`GOCACHE` 指向沙箱可写目录） | exit 0，测试包编译通过 |
| 目标子测试 `-run 'TestKeyConcurrencyLifecycle/timeout_releases_the_slot'` | **沙箱限制未执行**：`listen tcp 127.0.0.1:0: bind: operation not permitted` |
| `make verify-change` / `make verify`（`npm test` 直连 `make verify`） | 须由宿主固定回归执行 |

根因证据来自宿主失败回执与 `routed_proxy.go`/`routing.go` 代码路径，本地未能
重放真实 HTTP；修复后的超时子测试待宿主固定增量回归确认。真实供应商并发与
向量/Embeddings 入口仍 **Not Run**；受控上游不是供应商集成证据。

### 18.4 后续

交固定回归在同一工作区重跑 `make verify-change` 与完整 `make verify`（含
1280/1440/390 三视口），重点确认 `TestKeyConcurrencyLifecycle` 八个子测试
（尤其 `timeout releases the slot`）与 `TestKeyConcurrencyRealProcessCrashRecovery`
在 `-race` 下通过。通过后再进入同源双工具审查与独立 QA。
