# 独立 QA 验收报告：用量分析按应用 Key 对账（Issue #237）

- Run：`34b6c2e510a398eef4c0c20ba902cdc3`；节点 `qa`；执行 16；日期 2026-12-15
- 基线：main `daab198f0fecd8c3d9cd1dbd41640a3b78b7b35a`
- 候选：工作区相对基线的 diff（固定门禁回执 `working_tree_diff_sha256=e048464e35e919f9953a2a0452dca97fc3c3fe703da19b43cd71f8d11590e962`，`working_tree_sha256=e86bcc3594f10ff45a17177d06ce9e9fd6e7a63b8d67731964393d7d24ad2e18`；架构模型审查候选 `4ec3023d824d8a05fd4d5561f6d9a714c9052c05`；本地静态架构快照 `d0465070d7b7059deca6b198116301f529255e857c02f7f49450ba3e79e1227b`）
- 结论：**验收通过**。AC-1～AC-4 均有服务端、组件与真实 Go 服务浏览器证据，独立复验无失败项；无阻断缺陷，可交交付确认。

## 证据来源与复核方式

| 类别 | 来源/命令 | 结果 | 证据路径 |
| --- | --- | --- | --- |
| 固定回归（同版回执复核） | 自动化回归执行 14 `make verify-change` | `exit=0`，`source_unchanged=true`，`candidate_unchanged=true`，`GATE_END exit=0 failed_commands=0`；覆盖 `make format-check`、`make vet`、`make build`、`go test -race ./tests/browser`、`node --test tests/browser/*.test.mjs`、`make lint`、`make console-test`（37 文件 261 用例）、`browser-console-quick`、`browser-focus-matched`（`records.mjs`+`usage.mjs`，usage 1280/390 各 880 checks 通过）、`go test -race ./internal/relay`（`PASS ok model-relay/internal/relay 1053.897s`） | `test-results/verification/20261215T133221Z-1448003345/state.json`、`verify.log` |
| 架构模型审查（同版回执复核） | 代码审查执行 15 | `architecture_model_status=no_findings`，`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`tool_exit_codes.archcheck=0`，`source_unchanged=true` | `harness-output/review.json` |
| 静态架构（独立实测） | `make architecture-check` | `status=conformant`（零 findings） | `qa/16/evidence/qa-architecture-check.log`、`harness-output/architecture/26fd98a3642d4fd1a996f9692a4e618b/report.json` |
| Go 定向（独立实测） | `make dev-go-test PKG=./internal/relay RUN='TestConsoleSummariesUsageKey|TestConsoleSummariesExportOwnershipContract'`；`make dev-go-test PKG=./tests/browser RUN='TestConsoleUsageKeysSeededFixture|TestConsoleUsageSeededFixture'` | 4 个 Relay 用例与 2 个夹具用例全部 PASS | `qa/16/evidence/qa-go-focused.log` |
| 前端组件（独立实测） | `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/usage-key-groups.test.tsx web/tests/usage-summary.test.tsx web/tests/usage-clear-filters.test.tsx web/tests/records-clear-filters.test.tsx web/tests/tenants.test.tsx web/tests/app-scope.test.ts` | 6 文件 41 用例全部通过 | `qa/16/evidence/qa-vitest.log` |
| 浏览器定向（独立实测） | 项目浏览器工具 `run(scope=focus)`（真实 Go 服务、独立租户、`tests/browser/focus/usage.mjs`） | `exit_code=0`；1280 与 390 各 880 checks、11 张截图、`result:"passed"`；候选 console 资产 `index-DeSl8C73.js`（`13e400faccfc`） | `qa/16/evidence/qa-browser-focus.log`、`qa/16/evidence/qa-*.png` |
| 研发截图（复核） | `development/evidence/` 前后配对与候选图 | before/after 同序列配对与基线、候选、操作场景相符（详见下文） | `docs/workflow/runs/34b6c2e510a398eef4c0c20ba902cdc3/development/evidence/` |

## 逐项 AC 验收

### AC-1 按稳定的应用 Key 标识分组并展示可区分的名称和 ID（同名分行、轮换合并、停用保留历史、未知单列、不泄露密钥）

- AC 原文要点：分组键为稳定应用 Key 标识；同名不同 Key 分开；轮换前后归入同一行；停用/撤销保留历史；缺少归属的可见历史单列未知、不猜归属；页面与响应不带出密钥正文。
- 断言与反例：Go `TestConsoleSummariesUsageKeyGroups` 用两租户夹具核对同名不同 Key（`key-shared-a`/`key-shared-b` 同为 `Shared Name` 分两行）、轮换同 Key ID 两代请求合并一行且状态 `rotation_grace`、disabled/revoked/expired 历史与费用保留、缺失配置行 `name=""`/`key_status=missing` 不猜名称、空 Key ID 唯一未知行 `key_id=""`/`name=""` 固定排最后且计入合计；逐行字段白名单固定 12 个安全字段，原始响应体不含测试密钥、`digest-key-`、`usage-hint-`、`gen-hint`。归属契约测试禁止账本与用量分组读取/连接 `app_keys`/`key_generations`，并验证 `key_identity.go` 复用 `loadKeyAccess`/`keyAvailabilityState` 且不读取摘要/hint。组件 `usage-key-groups` 验证同名两行、各生命周期标签、缺失行只显示 Key ID 与「记录缺失」、未知行无 Key ID/无筛选按钮；浏览器旅程在真实服务上核对每行字段与夹具完全一致、响应字段白名单、无 `mr_`/digest/hint/secret，并验证轮换行合并费用、停用/撤销/过期历史、缺失与未知行。
- 反例检查：若用名称而非 Key ID 分组，同名两行断言会失败；若猜名称或合并配置缺失行，`name=""`/`key_status=missing` 与搜索不到名称的断言会失败；若响应多出凭据字段，字段数与顶层/行字段精确集合断言会失败；若扫描 join 当前配置，归属契约测试会失败。
- 独立结果：**通过**（Go 定向 PASS、vitest PASS、独立焦点浏览器 1280/390 各 880 checks 通过）。
- 证据：`qa/16/evidence/qa-go-focused.log`、`qa/16/evidence/qa-vitest.log`、`qa/16/evidence/qa-1280-07-key-groups.png`、`qa/16/evidence/qa-1280-11-all-tenants.png`、`qa/16/evidence/qa-390-07-key-groups.png`、`qa/16/evidence/qa-390-11-all-tenants.png`。

### AC-2 服务端全量汇总请求数、已确认租户费、待确认请求数和保守预留，分组相加与总计一致，翻页不变，状态可分辨

- AC 原文要点：服务端按全部符合条件记录汇总；与既有合计同计费状态与微美元精度；分组相加等于总计；翻页不改变合计；待确认、真实零费用、无请求可分辨。
- 断言与反例：Go `TestConsoleSummariesUsageKeyGroups` 验证每行 9 项计数/金额及超 2^53 十进制字符串精确值（`9007199254741018` 等），逐行相加等于 `totals`（`requests=14`、`fee=9007199254741138` 等），`page=2&page_size=1` 与默认响应 JSON 完全相同；`TestConsoleSummariesUsageKeyFailures` 验证 `requestLedgerUsageKeys` 分组不相加时返回错误、真实 HTTP 存储/身份解析失败返回 503 且不发布 `items`/`totals`。浏览器旅程在每个按 Key 响应上用 BigInt 对 9 个字段逐项求和要求等于合计，核对主租户 35 请求/合计与夹具一致，33 行分两页翻页与搜索前后顶部合计文本一致；演示待确认行标「非最终，含待确认」与保守预留 0.000777 USD、真实零费用行显示 0 且无「非最终」；组件测试覆盖无请求范围显示「当前筛选范围无请求，无法计算合计。」且不出现「本范围已确认真实零费用」，未知行待确认/未计费/真实零费用字段分别渲染。
- 反例检查：若客户端自行累加或翻页影响服务端结果，响应逐字段对账与翻页后响应/合计一致断言会失败；若把待确认当作最终 0，则待确认行费用文本与非最终标记断言会失败；若无请求被显示为真实零费用，组件的无请求断言会失败；若对账不匹配仍发布，单测与 503 断言会失败。
- 独立结果：**通过**。
- 证据：`qa/16/evidence/qa-go-focused.log`、`qa/16/evidence/qa-vitest.log`、`qa/16/evidence/qa-1280-08-key-page2.png`、`qa/16/evidence/qa-1280-07-key-groups.png`、`qa/16/evidence/qa-1280-10-key-error.png`。

### AC-3 切换分组沿用已提交条件、草稿不生效、可按 Key 行筛选并撤销，导出集合不变

- AC 原文要点：切换分组沿用同一批已提交条件；未提交草稿不生效；行筛选把已应用 Key ID 设为该行值并保留其他条件，撤销恢复点击前条件（含原有 Key 条件）；切换分组本身不改变导出集合与格式，行筛选生效后导出缩小。
- 断言与反例：Go 验证 `usage/export` 对 `group_by=key` 与 `group_by=bogus` 与无参数输出逐字节一致，`key=key-shared-a` 过滤后按 Key 分组与导出均为 3 条且合计对账。组件测试验证切换分组请求带 `group_by=key`、不带未提交 `model` 草稿、草稿输入框保留；提交后查询带 `group_by=key&model=...`；导出 URL 只带已应用条件、不含 `group_by`；从行筛选写入 `key` 并保留其他条件，原有 `key=old-key` 时行筛选覆盖、撤销恢复 `old-key`，再次行筛选后撤销恢复空、隐藏撤销按钮；清除筛选保留分组。浏览器旅程在真实服务上下载 CSV，核对按 Key 与按模型导出逐字一致且均 27 行、导出请求不含 `group_by`；行筛选后合计与行更新为该 Key 且导出缩为 1 行；撤销恢复 35 请求合计；`model=governed` 已应用时行筛选并撤销后保留 `model` 并恢复完整合计；清除筛选清空草稿与条件。
- 反例检查：若 `group_by` 进入导出或改变行集，字节一致与行数断言会失败；若切换分组重挂载导致草稿丢失或自动提交，草稿值保留与请求不含草稿断言会失败；若撤销恢复成空而非点击前条件，原有 `old-key` 场景断言会失败。
- 独立结果：**通过**。
- 证据：`qa/16/evidence/qa-go-focused.log`、`qa/16/evidence/qa-vitest.log`、`qa/16/evidence/qa-1280-09-key-row-filter.png`、`qa/16/evidence/qa-390-09-key-row-filter.png`。

### AC-4 角色与租户可见范围不变，两租户多 Key 界面/响应/合计一致，覆盖轮换、待确认/未计费、无结果、切换租户与失败恢复

- AC 原文要点：界面、响应与持久记录/合计一致且只含当前权限与租户范围；平台管理员全部/选租户、租户管理员、财务观察者、开发者、未登录或跨租户主体覆盖；切换租户无旧租户残留；失败时不把旧结果显示为本次结果，修正后恢复。
- 断言与反例：Go `TestConsoleSummariesUsageKeyScopeAndRoles` 验证租户管理员与财务观察者仅见本租户 10 请求/合计、不含 `key-missing`/空 Key ID/他租户行，跨租户 404、缺租户 400；开发者仅见被分配 `key-shared-a` 1 行 3 请求；平台管理员全部租户 14 请求、选定 `otherTenant` 仅 `key-other` 1 行；未登录 401、非法时间 400 `invalid_time_filter`。`TestConsoleSummariesUsageKeyFailures` 覆盖非法时间 400 后修正恢复、身份解析与存储失败 503 无部分结果。组件测试覆盖迟到响应丢弃、失败清空旧合计与旧行并保留撤销、重试恢复、租户切换重置分组与清除 Key/撤销、响应缺字段判读取失败。浏览器旅程在真实服务上用两个独立 `seed-usage-keys` 租户切换：只含新租户 Key 行、搜索不到旧租户 Key；非法时间 400 时合计与表行为空、表单与分组控件仍可修正，清除后恢复 35 行与完整合计；全部租户视图展示配置缺失行（记录缺失 + Key ID、不猜名称）与未知归属行（无 Key ID、无筛选按钮），摘要解释「应用 Key 归属未知」。
- 反例检查：若分组/行筛选扩大范围，角色用例会看到他租户或未分配 Key；若失败保留旧结果，组件与浏览器对合计/表行不存在的断言会失败；若切换租户残留，浏览器对旧 Key ID 搜索「当前范围暂无数据」的断言会失败。
- 独立结果：**通过**。
- 证据：`qa/16/evidence/qa-go-focused.log`、`qa/16/evidence/qa-vitest.log`、`qa/16/evidence/qa-browser-focus.log`、`qa/16/evidence/qa-1280-10-key-error.png`、`qa/16/evidence/qa-1280-11-all-tenants.png`。

## 并行任务协调与通用入口核对（用户补充 2878）

- `tests/browser/focused.mjs` 与 HEAD 完全一致（`git diff --exit-code tests/browser/focused.mjs` 通过，无状态项），保留原导入与 `exercise` 旧参数用法。
- 测试数据准备收在 `tests/browser/usage-fixture.mjs` 与 `tests/browser/focus/usage.mjs` 内：`seedUsage` 在 Node 模块内记录本视口私有 `origin`/`token`，新增 `seedUsageKeys()` 仅由用量旅程调用，不通过 `page.evaluate`/页面存储透传令牌；`focused.mjs` 未向页面透传私密参数。
- 独立实测 `browser.run(scope=focus)` 在该结构下 1280/390 均通过；固定回归 `browser-focus-matched`（`records.mjs`+`usage.mjs`）同版通过。无需修改公共入口。

## 界面与截图核对

- 独立实测截图（1280 与 390）：按 Key 首屏（分组开关、合计区「分组方式：按应用 Key…」、Key 表 25 行/33 项分页）、翻页、行筛选与「撤销按 Key 筛选」、非法时间错误态（仅错误与重试、无旧合计/旧行、筛选表单与分组控件可修正）、全部租户（缺失行「记录缺失」+ Key ID 不猜名称、合计含未知归属说明）。浅色主题，无页面级横向溢出；390 宽度表格在内容容器内滚动。
- 研发证据复核：`before-usage-1280-01-draft.png` 与 `after-usage-1280-01-draft.png` 同场景配对，差异为新增「按模型/按应用 Key」分组开关；`before/after-usage-1280-04-filtered.png` 同场景配对（1 条请求的模型筛选结果），差异同为分组开关；`after-usage-1280-07-key-groups.png`、`after-usage-390-11-all-tenants.png` 等与独立实测页面、数据形态、操作序列一致；before 基线图无分组开关、为新旧版本真实差异，不属于图片错配。
- QA 独立截图：`qa/16/evidence/qa-1280-07-key-groups.png`、`qa-1280-08-key-page2.png`、`qa-1280-09-key-row-filter.png`、`qa-1280-10-key-error.png`、`qa-1280-11-all-tenants.png`、`qa-390-07-key-groups.png`、`qa-390-09-key-row-filter.png`、`qa-390-11-all-tenants.png`。

## 断言缺口与反例评估（不阻断）

- 行筛选「撤销或清除后导出恢复」：Go 验证导出忽略 `group_by` 且未筛选导出 10 行、按 Key 过滤导出 3 行；组件验证导出 URL 只取已应用条件；浏览器验证按 Key/按模型导出逐字一致、行筛选后导出缩小 1 行。浏览器在撤销后未重复点击导出，但撤销本身恢复已应用条件由查询断言与 Go/组件导出断言组合覆盖，未发现可绕过路径。
- 时间条件在分组切换时的保留：组件与浏览器明确断言 `model` 已应用条件随切换与撤销保留；查询由同一 `c.filters` 通用构造，`from/to` 走同一代码路径，由既有时间筛选用例覆盖其生效与清除，未见单独时间断言但无独立风险路径。
- 「账本金额不受当前配置影响」：由架构归属契约禁止账本/分组读取或连接 `app_keys`/`key_generations`、`key_identity.go` 仅扫描后补充名称/状态，以及缺失配置与同名分行用例共同保证；未显式做“改名/删除后金额不变”的变异断言，但分组键与金额累计均不经过身份解析结果。

## 环境、版本与限制

- 固定回归同版回执 `test-results/verification/20261215T133221Z-1448003345`：`gate_exit=0`、`source_unchanged=true`、`candidate_unchanged=true`、`failed_commands=0`；`real-*` 私密配置组 `not_run reason=private_config_absent`，与本次受控上游/账本对账范围无关。
- 独立浏览器验证覆盖 1280 与 390 定向旅程；1440 与其余公共控制台旅程由固定回执 `browser-console-quick` 覆盖（同版通过）。
- 租户管理员、财务观察者、开发者及全部/选定租户权限语义以同版 Go HTTP 集成测试（真实 SQLite 与真实 HTTP）为独立证据（执行 16 独立重跑 PASS）；现有公共角色旅程在固定回执中通过，未新增按 Key 的角色 UI 专属浏览器旅程。
- 测试命令临时目录使用 `test-results/qa-16/tmp`（`TMPDIR` 指向该目录，已被 Git 忽略）；未修改工作区受追踪源码与测试。

## 交接

- 结论：验收通过，无未决产品缺陷与关键未验项。
- 后续：交交付确认/平台回写；无需研发返工。
