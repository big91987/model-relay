# 实现说明：请求 ID 精确查询核对与补齐（Issue #92）

- Run：`c366d74881a070217f5a70d8aec6b652`；节点 development；本轮执行 14（返工修订）；基线 `0a6874c`（main，含 #161 按 Relay 模块选测）。
- 承接：QA 执行 13 判 P1 缺陷 D1（AC-2d 错误恢复）。本轮只修该缺陷并补持久回归，未改后端契约、权限、导出或分页口径。
- 历史：执行 5 会话超时后按用户回退指令继续；执行 10 完成请求 ID 精确查询缺口；执行 11 固定回归、执行 12 架构审查均通过；QA 独立复验 AC-1～AC-6 通过，仅 D1 未过。
- 结论：D1 已修复——非法时间读取失败时保留筛选表单，用户可改正并恢复查询；错误信息与「不展示旧行」行为不变。
- 真实供应商不在本任务范围：失败/多尝试/流式记录全部来自明确标注的受控测试上游（`provider=controlled_http_not_supplier`），不作为真实厂商集成证据。

## 1. D1 修复（本轮）

QA 复现：调用日志 → 起始 UTC 时间填 `not-a-time` → 筛选 → 页面只剩「读取失败：时间筛选无效…」与「重试读取」，筛选输入框与「筛选」按钮消失；重试仍发同一非法值。

根因：`RecordsPage` 把 `<FilterForm />` 放在 `AsyncBody` 的 children 内；`AsyncBody` 的错误分支整体替换 children，只渲染错误与重试。

修复：`web/src/features/records.tsx` 把 `<FilterForm />` 移到 `AsyncBody` 之外（与结果区同级），结果说明、管理审计、表格与分页仍留在 `AsyncBody` 内。错误分支因此只替换结果区，表单保留被拒绝的值可编辑；旧行仍不会作为当前事实展示。查询/分页/时间筛选的提交路径不变（`setFilters` 仍会重置到第 1 页并触发页面重挂载）。

配套回归：
- `web/tests/records-request-id.test.tsx` 新增用例「keeps the filter form editable after an invalid time read fails, so a corrected value recovers」：先有可见行 → 提交 `request_id` + `from=not-a-time` → 断言可读错误、无旧行/无表格、表单仍在且保留 `not-a-time` → 改正时间为空后再次筛选 → 恢复 1 行，最后一次查询携带正确的 `request_id` 与空 `from`。
- `tests/browser/console.mjs` 的 records 旅程新增 `records-invalid-time-${width}`：真实 Go 服务 + 受控上游下提交非法时间，断言可读错误、0 行、输入框仍为 `not-a-time`，改正后恢复 1 行；截图 `records-invalid-time-${width}.png` 作为前后对照的 after 证据。coverage 字符串同步追加 `invalid-time recovery`。

没有改动的边界（保留邻近行为）：`AsyncBody` 共享组件契约（`web/tests/async-body.test.tsx` 3 用例仍要求错误分支不显示旧行）、`internal/relay` 的 `invalid_time_filter` 400、空态文案、trim、分页、导出。

## 2. 累计改动（执行 10 + 14）

| 文件 | 改动 | 目的 |
| --- | --- | --- |
| `internal/relay/console_reports.go` | 四个等值筛选（model/key/state/request_id）与 from/to 取值后 `strings.TrimSpace`；trim 后为空视为未填写 | 粘贴带空白不再静默 0 行；usage/导出共用同一 `where` |
| `web/src/shared/ui.tsx` | `DataTable` 新增可选 `empty` 文案（缺省仍为「当前范围暂无数据」）；`FilterForm` 提交前 trim | 支持按筛选解释空态；提交值与服务端口径一致 |
| `web/src/features/records.tsx` | 抽出 `RecordsTable` 按激活筛选选空态；本轮把 `FilterForm` 移出 `AsyncBody` | AC-2/AC-5 可理解空态；AC-2d 错误后可改正恢复 |
| `tests/browser/console.mjs` | 合并 main 的 sse/cancel、主题组、eleven-pages coverage；records 断言块 + 本轮非法时间恢复块与截图 | 双方旅程均保留，并覆盖本次交互 |
| `internal/relay/console_request_id_query_test.go`（新增） | `TestConsoleRequestIDQueryInProcess` / `TestConsoleRequestIDQueryActualHTTP`；受控上游编排成功/SSE/failover/持续失败；隔离临时存储与受控时钟 | AC-1/2/3/4/5/6 服务端回归（含 400 `invalid_time_filter`） |
| `web/tests/records-request-id.test.tsx`（新增，本轮 9 用例） | trim、纯空白、ID 空态、通用筛选空态、缺省空态、筛选回第 1 页、导出携带筛选、读取失败重试、**非法时间后可改正恢复** | AC-2/5/6 前端回归，D1 持久用例 |

未改动：后端契约、`reportScope`、详情字段、错误码、导出格式、`architecture.json`。

## 3. AC → 持久用例 → 结果

| AC | 持久用例 | 结果 |
| --- | --- | --- |
| AC-1 完整 ID 1 行且可直达详情；前缀 0 行 | Go：`TestConsoleRequestIDQuery*`（full ID list/detail、前缀 0 行+详情 404、中间子串 0 行）；浏览器：full-id → 行内「详情 / 核对」→ `#detail-title` 含 ID | 通过（Go in-process；浏览器本轮 390/1280/1440 复跑） |
| AC-2 无结果/带空白/非法时间可理解，**且错误后可改正恢复** | Go：padded 命中、纯空白=未填写、padded 未知 ID 0 行、`from` 非法 400 `invalid_time_filter`；组件：trim/纯空白/ID 专属空态无旧行/通用空态/缺省空态/**非法时间后表单可编辑并恢复**；浏览器：padded 仍 1 行、8 字符前缀 0 行 + ID 专属空态、**非法时间错误后改正恢复** | 通过（D1 已修） |
| AC-3 查询与详情权限一致 | Go：平台管理员跨租户 0/404；租户管理员正例 200、邻租户 0/404；有诊断分配开发者正例、无分配 0/404（各自会话） | 通过（in-process） |
| AC-4 多尝试/流式/失败不混记录 | Go：成功/SSE/首上游失败后 failover（attempts=3）/持续失败（`upstream_failed` + `upstream_attempts_exhausted`，attempts=3）逐 ID 只返回自身；attempts 序号连续 | 通过（in-process） |
| AC-5 ID × 时间/状态/模型 AND；分页交互 | Go：窗外 0/窗内 1、state/model 不匹配 0；组件：第 2 页提交筛选后 `page=1`、总数如实；浏览器：筛选后 `第1页 · 0条` | 通过 |
| AC-6 相邻行为不回归 | Go：usage 分析按 ID（含 padded）口径、CSV 导出 1 行；组件：导出携带 request_id、读取失败重试；`node-frontend` 70 用例 | 通过 |

修前对照（确认新用例能捕捉 D1）：临时把 `FilterForm` 放回 `AsyncBody` children 后
- 组件定向：新用例在 `records-request-id.test.tsx:245` 找不到「起始UTC时间」输入框而失败（`findByLabelText` 超时），其余 8 用例仍通过；
- 浏览器旅程：`stage=records-invalid-time-390/1280` 失败于 `locator.inputValue` 等待「起始UTC时间」超时（30s），截图已先落盘作为 before。
恢复修复后两者均通过。

## 4. 实际执行与回执（执行 14）

| 检查 | 结果 |
| --- | --- |
| `make console-test`（= console-build + tsc + vitest） | 20 文件 / **100 用例**通过（新增 D1 用例） |
| 项目浏览器 run（配置入口，390 / 1280 / 1440） | 三视口全部 passed；`provider=controlled_http_not_supplier`；coverage 含 `records request-id exact query with empty state and invalid-time recovery`；新增 `records-invalid-time-*` 截图 |
| `make console-test` 内 `tsc --noEmit` | 通过 |
| `node --test tests/browser/*.test.mjs`（verify-change 内） | 70/70 通过 |
| `core`（format-check / vet / build，verify-change 内） | 通过 |
| `go-relay-reports`（verify-change 内） | 本会话沙箱失败：`mktemp: mkstemp failed on /var/folders/...: Operation not permitted`（非断言失败） |
| `browser-console-quick`（verify-change 内） | 本会话沙箱失败：`listen tcp 127.0.0.1:0: bind: operation not permitted`（非断言失败）；同候选已用平台浏览器 run 在宿主侧三视口复跑通过 |
| `VERIFY_CHANGE_BASE=0a6874c… make verify-change` | exit 1；`core`、`node-frontend`、`node-react-components` 通过，上述两组因沙箱限制中断；`source_unchanged=true`，工作树指纹 `c0d1ffe0…` |

真实回执：`test-results/verification/20261202T073410Z-1236508020/state.json` 与 `verify.log`（`test-results/` 已被 .gitignore，不提交）。

待宿主执行：固定测试节点用同一 `make verify-change` 在可绑定本地端口、可写临时目录的宿主环境重跑，重点确认 `go-relay-reports`（含 ActualHTTP）与 `browser-console-quick`；随后 QA 复验 D1 与相邻面（空态、trim、分页、导出）。

## 5. 视觉证据（before / after，D1）

用户可见变化：非法时间读取失败时，页面由「只剩错误 + 重试」变为「保留筛选表单 + 错误 + 重试」，可改正后恢复。同场景（调用日志 → Request ID 精确值 + 起始UTC时间 `not-a-time` → 筛选错误态）、同 viewport、同主题（浅色/跟随系统）、同受控数据（浏览器旅程当次成功请求）对照：

- before：`development/evidence/before/records-invalid-time-1280.png`、`development/evidence/before/records-invalid-time-390.png`
- after：`development/evidence/after/records-invalid-time-1280.png`、`development/evidence/after/records-invalid-time-390.png`

复现方式：before 在候选上临时把 `FilterForm` 放回 `AsyncBody` children，`make console-build` 后用平台浏览器 run 执行 1280 与 390；旅程在错误态截图后于「表单应仍存在」断言处超时失败（红）。恢复修复、重建后同一 run 三视口全绿，截取 after。截图由旅程 `recordShot` 生成，截图前断言无 `.secret`/密码输入残留；无凭据、本机路径或用户数据。两次运行的 Request ID 为受控 fixture 随机值，查询形态、视口与主题一致。

（上一轮 AC-2 空态变化的证据仍保留：`development/evidence/{before,after}/records-prefix-empty-{1280,390}.png`。）
