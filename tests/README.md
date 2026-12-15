# Model Relay 测试

开发时可用 `make verify-change` 按改动选测试，`make verify-quick` 跑整套快测，`make verify` 跑完整回归。

## 本地复现与独立复核

Go 用例先用 `make dev-go-test PKG=./tests/browser RUN=TestBrowserPhasePreservesResult`。把包路径和正则换成本次目标，单次只选一个包。该命令在工作区准备嵌入的前端资源，复用已安装且依赖清单未变的环境，缺依赖或清单变化时走原构建入口。编译缓存沿用工作区的 `.cache/go-build`，临时文件在 `test-results/dev-go`。每次都执行实际测试，没有匹配通过的用例会失败。独立核实当前源码摘要用 `make dev-evidence`，直接输出同一证据工具的 JSON，避免每个角色重新编译 Go 依赖。该命令仅用于定向复验，固定节点继续独立执行 `make verify-change`。

浏览器工具应使用项目入口，避免只启动浏览器而没有可运行的当前候选。安装时给 `--development-browser-command-json` 传下面的映射。`focus` 用于当前页面，`before` 对照原始版本。某宽度公共旅程失败时指定该宽度复验，工具会先构建必需的资源和程序。固定回归在单独的干净副本内仍由项目统一准备。

以下映射适用于支持范围说明的工作流模板（Agent Platform 提交 `f8c0cab7b` 起）。旧模板可继续使用各项的 `command` 数组。升级时传入带说明的映射，研发和 QA 都能在调用工具前看到范围。

```json
{
  "focus": {"command": ["make", "browser-focus"], "description": "验证本次改动的页面。一次覆盖 1280 和 390，可用 seedUsage 准备独立的非空用量数据。"},
  "before": {"command": ["make", "browser-focus-before"], "description": "用相同旅程取改前证据，已有有效对照时无需再取。"},
  "390": {"command": ["make", "dev-browser", "BROWSER_RECHECK_WIDTH=390"], "description": "整个控制台 390 宽度，仅复验此宽度的公共旅程失败或补充未覆盖的跨页行为。"},
  "1280": {"command": ["make", "dev-browser", "BROWSER_RECHECK_WIDTH=1280"], "description": "整个控制台 1280 宽度，仅复验此宽度的公共旅程失败或补充未覆盖的跨页行为。"},
  "1440": {"command": ["make", "dev-browser", "BROWSER_RECHECK_WIDTH=1440"], "description": "整个控制台 1440 宽度，仅复验此宽度的公共旅程失败或补充未覆盖的跨页行为。"},
  "default": {"command": ["make", "dev-browser"], "description": "整个控制台三个宽度。只在需要三宽度公共旅程时选用。"}
}
```

快测选中全部三个视口时，每四个可用的 Go 并行执行槽分配一个浏览器进程，最多三个。`GOMAXPROCS=4` 可在低资源机器上顺序运行。每个并行进程使用独立的受控上游、数据库、浏览器和按宽度命名的截图。任一失败会保留该宽度的错误，等待所有宽度完成后整组失败。显式单宽度与完整回归保留原执行方式。

## 按改动选测

Harness 建任务分支时记录起点，并通过 `HARNESS_BASE_COMMIT` 交给测试命令。本机可以用 `VERIFY_CHANGE_BASE=origin/main make verify-change`，把 `origin/main` 换成实际比较起点。

```mermaid
flowchart TD
    A["Harness 建任务分支并记下起点"] --> B["比较起点和当前代码，列出改动文件"]
    B --> C["按项目规则选测试<br/>有规则之外的改动时，额外跑整套快测"]
    C --> D["在隔离目录运行其他选中的检查"]
    D --> F{"其他检查均通过"}
    F -->|是| I{"Relay 改动属于哪一类"}
    I -->|普通测试或可分离的报表读取| J["改动文件内的测试、关联用例和 5 个 HTTP 冒烟"]
    I -->|共享逻辑或影响无法确定| K["跑整个 Relay 包"]
    I -->|已有模块规则或无需 Relay| L["保持原来选中的检查"]
    J --> G{"选中的检查均通过"}
    K --> G
    L --> G
    F -->|否| H["返回失败并保留回执"]
    G -->|通过| E["按验收条件核对回执<br/>独立 QA 补验关键操作和覆盖缺口"]
    G -->|失败| H
```

用例由项目的 [选测规则](change-rules.json) 管理。规则按目录或模块维护：

| 改动示例 | 执行范围 |
| --- | --- |
| `cmd/model-relay/*.go` | 执行命令行包的全部测试，覆盖安装、启动、恢复与部署契约。非测试源码再跑既有 Relay HTTP 冒烟组。共享服务或界面同时变化时合并各自范围。其他命令目录保留整套快测。 |
| `web/src/styles/app.css` | 跑 390px 的真实控制台浏览器旅程。 |
| `web/src/features/models.tsx` | 跑项目固定 lint 入口、React 组件测试和 390px 的真实控制台旅程。 |
| `web/src/shared/ui.tsx` | 保留 React 组件测试。默认跑三视口控制台旅程。符合下方共享选项条件时，只跑受影响页面的三视口旅程。 |
| `internal/relay/backup.go` | 跑备份、恢复、归档和相关迁移用例。 |
| `internal/relay/console_reports.go` | 跑请求列表、详情、权限、导出和关联账本用例，并复验控制台。 |
| `internal/relay/key_concurrency_process_test.go` | 跑并发槽位进程恢复用例、引用其测试助手的用例和 5 个 HTTP 冒烟。 |
| `internal/relay/ledger_export.go` | 只改报表读取或导出列时跑报表、账单和语音相关用例。改到共享可见范围时跑整包。两种情况均复验控制台。 |
| `internal/relay/model_import_test.go` | 跑上游模型读取和导入用例。 |
| `internal/relay/server.go` | 跑 Relay 包测试和三视口控制台旅程。 |
| `internal/routingpolicy/**` | 跑选路包 `-race` 单测、完整 Relay 回归和架构负向夹具。 |
| `web/src/requests/**` | 跑固定 lint、React 组件测试和三视口控制台旅程。 |
| `tests/architecture/**`、`architecture.json` | 跑 `go-tests-architecture`（archcheck 违规/合规夹具与契约守卫）。 |

固定 lint 入口是 `make lint`：配置在根 `eslint.config.mjs`，依赖版本锁定在 `package.json`/`package-lock.json`，当前范围是 `web/src/features/speech-design.tsx`，`--max-warnings 0`。它用于替代 G112 复评包未随材料交付的原始 ESLint 入口，覆盖音色设计页的两类真实问题（未使用状态与含控制字符的正则），不关闭规则、不缩小范围内联禁用；警告同样失败。新增依赖命中 `toolchain` 规则，因此改动 lint 配置或依赖时 `make verify-change` 会拓宽到整套快测，其中已包含该入口。

固定回归在临时副本中建立独立的 Git 配置、分支和索引，只通过本地对象库读取历史版本。测试进程不继承任务的 `GIT_DIR` 或 `GIT_WORK_TREE`。需要临时仓库的测试应在自己的临时目录中初始化。此隔离避免 Git 默认操作误写任务目录，执行权限仍由运行环境控制。

只改浏览器工具的 Go 测试文件时，执行工具包的竞态测试。改实际驱动仍需跑公共浏览器旅程。增量回归中，前置检查失败会把未开始的公共控制台遍历和排在最后的 Relay 回归标记为 `COMMAND_SKIPPED`，保留独立的定向诊断。整轮保持失败，下一轮通过前仍须完成全部选中的检查。

增量回归只在隔离副本中省去历次交付目录 `docs/workflow/runs/` 内未变更的 PNG、日志和 JSON/JSONL 附件。本次改动、产品源码、测试与契约文件仍复制并核对，历史原件留在仓库。未指定 `GOFLAGS` 时，副本内的检查与生产构建共用 `-trimpath`，复用同一候选的编译缓存。每次固定回归仍从干净副本开始。

各组去重，格式检查、`go vet` 和构建保留。规则之外的改动会触发整套快测，仍保留快测未覆盖的已命中检查，例如 Relay 包回归和浏览器工具的 Go 测试。整套快测先构建控制台，后续 Go 测试引用本次构建生成的前端产物。回执会列出规则之外的文件和实际执行的测试组。Git 无法比较起点或没有检测到改动时，程序给出失败原因。纯文档改动只跑基础检查，回执注明产品用例数为 0。

Change 模式先运行已选中的其他检查，再运行耗时较长的 Relay 包回归。其他检查失败时，当前回归保持失败，日志会写明本轮未启动 Relay 包。修正后的候选需要让所有选中的检查通过才进入下一阶段。

Relay 模块组使用 `make verify-relay-module MODULE=<模块>`，在同一 Go 包里只运行对应的用例。新增模块用例沿用对应的 Test 名称前缀。没有用例执行成功时该组失败。共享的分页、查询转换和权限边界仍运行整包。整包已选中时会覆盖模块组。

如果同时改到工具链和 Relay 公共逻辑，`make verify-change` 会选中整套快测和 Relay 整包并发检查。后者已经包含 5 个冒烟用例，因此快测只跑其余检查。回执会列出 `verify-quick-except-relay` 和单独的 `go-relay`。只有全部通过才能交付。前序失败时，尚未运行的整包会标为跳过。单独跑 `make verify-quick`、仅命中快测或将整包改为按名称筛选时，仍先跑 5 个冒烟用例。

组命令默认带固定预算（`budget_ms`）；`"uncapped": true`（且 `budget_ms` 为 0）表示不设固定总时长上限。`go-relay` 组为 uncapped：Relay race 全量回归按实际时长跑完，不在固定上限处切断正常运行。它只受显式取消（Ctrl-C、平台停止）约束；定位能力由两层保留证据承担——组命令带 `-v` 输出用例级进度（`=== RUN`/`--- PASS`/`--- FAIL`），超过 30 秒的组命令由选测器每 30 秒写入一条 `PROGRESS`（`elapsed_ms`/`quiet_ms`），取消或失败时可在 `verify.log` 定位到最后开始的用例并保留完整日志。go-relay 组命令显式 `-timeout=0`：Go 测试二进制默认 10 分钟包级超时（`go help testflag`）在高负载窗口会再次切断正常运行，该组去除包级超时，真实挂住时由显式取消终止。

其余组保持各自固定预算，并按每组自己的预算计时：`make verify-change` 流程没有整门固定墙钟（回执 `gate_timeout_ms=0`、`GATE_START timeout_ms=0`），长 uncapped 组耗时不影响后续组执行。显式取消是 uncapped 组唯一的提前终止方式，取消时保留已完成组的回执与未完成组的部分日志。`make verify`、`make verify-quick` 与浏览器重检入口仍保留 25 分钟门级超时（2026-10-25 授权）。此语义源自 2026-12-01 两轮回执（`20261201T214243Z`、`20261201T221005Z`）：同一候选在 600s 整点 `cancelled=true` 且无断言失败，同命令常态负载下 504–521s 正常绿。

### Go 改动如何选用例

原本要跑完整 `internal/relay` 的改动，由[选测程序](verify/relay_impact.go)比较起点和当前版本。只有能确定影响范围时才缩小。已有的模块选测、其他包、前端检查、独立 QA 和 `make verify` 均保持原有范围。

- **改测试**　改动的 `*_test.go` 内的测试全跑。测试助手跨文件复用时，沿函数、测试类型和方法的引用关系反向找出所有调用它的测试。助手改名也查旧名称。同步修改网页时还会检查嵌入的资源。
- **改报表**　保留请求详情、汇总、导出、用量和语音等相关测试，并加上直接使用账单读取函数的测试。语音存储文件只有单独改动 `enrichSpeechRows` 这个读取函数才允许缩小。结算写入、权限范围、共享路由和迁移仍跑整包。
- **保留整包的其他情况**　删除测试、改测试入口或包级状态、助手找不到调用方、无法解析文件或取得旧声明，以及与未识别的服务逻辑混改。这样仍能看到原来的编译和运行错误。

查看回执 `state.json` 的 `change.selection.groups` 或日志中的 `CHANGE_SELECTION`。`go-relay` 表示整包。`go-relay-affected` 的 `RELAY_CASES` 列出具体名称，`RELAY_REPORTS=1` 会再加入 [Makefile](../Makefile) 的报表相关测试。选测与五个 HTTP 冒烟合并为一条 `go test -race -count=1` 命令，重叠用例只跑一次，顶层用例的子测试照常执行。明确点名的测试或冒烟缺失、跳过或失败，整组失败。两种模式都保留逐项执行日志和显式取消，不新增固定时限。

新增跨模块调用时，需要检查间接访问同一数据的 HTTP 测试是否在模块范围内。无法判定时保留整包。可用 `VERIFY_CHANGE_E2E=1 go test -count=1 -timeout=0 -run '^TestChangeEndToEnd$/^relay_test_impact$' ./tests/verify` 单独复验这个选测入口。

### 只复验一个现有页面

**共享选项怎样选页面**　只修改一个共享 TSX 模块中已有的私有常量数组时，选测工具用 TypeScript 检查只改了静态数据，再用已锁定的 Vite 对比改动前后的应用入口与各页面构建结果。主界面不变、受影响页面和本次更新的定向旅程逐一对应时，保留基础检查、组件测试，逐页运行 1280、1440、390 三个宽度。可同时补充组件测试。日志中查看 `shared-ui-impact` 和 `CHANGE_SELECTION`。

例如两页共用的筛选选项有改动，就要更新这两页各自的真实旅程。只更新一页、涉及交互代码、共享样式、测试环境、动态入口或影响分析出错时，保留原有检查。不要为缩小范围修改无关用例。公共旅程本身有独有断言时，应保留相关验证，独立 QA 仍需按验收条件检查。

在 `tests/browser/focus/<页面名>.mjs` 维护真实网页旅程，文件名和 `web/src/features/<页面名>.tsx` 对应。新增行为同时检查正常操作、边界和恢复。研发环境已预装依赖，本机首次使用先执行 `make console-deps`。每次 `make browser-focus` 运行相对 HEAD 新增或修改的旅程（含未跟踪文件），也可用工作流浏览器工具的 `focus` 范围。无变更旅程会报错。要重放已有旅程，先 `make console-build` 再执行 `go run ./tests/browser -focus tests/browser/focus/<页面名>.mjs`。

开发和独立 QA 可以分别通过 `focus` 验证一个页面或多个相关页面。不同页面按序执行，并行视口各自启动独立的驱动进程、Go 服务、数据库和浏览器，验证 1280 与 390 两个宽度。与公共旅程共用并发规则，每四个可用 Go 处理器分配一个执行位，少于八个时串行。即使一个宽度失败，另一个也会执行并分别保留结果。

数字范围（如 `390`）会执行该宽度下的整套控制台旅程。固定回归已负责共享文件的公共旅程。定向用例缺少本次行为所需的场景或固定回归报告了失败时，再选对应宽度复验。

若已修改页面，可调用浏览器工具的 `before`（本机 `make browser-focus-before`）。此命令从任务 HEAD 单独构建原始前端与 Go 服务，复用当前已锁定的开发依赖，从工作区运行同一组新用例。依赖清单变化时拒绝复用。日志 `FOCUS_BASE` 给出实际版本；用例捕捉到旧行为时会真实失败，只有断言对应本次差异且有匹配截图时才是有效的修前证据。修后仍须用 `focus` 检查新源码。

默认导出异步函数，参数为 `{page, nav, width, capture, check}`。每个视口都有独立临时库、真实 Go 控制台与已登录的 Chromium。用 `await nav('左侧菜单标题')` 导航，用 Playwright 等待具体控件或结果就绪。在相同状态下调用 `await capture()`，然后用 `check(布尔值, 描述)` 断言。先跑修前版本，再跑修后版本。每次截图写入独立的 `test-results/focus/` 子目录，日志中的 `FOCUS_IMAGE` 会给出路径。发布前核对图像、版本和脱敏结果。没有断言、页面异常、外部页面请求、页面根部溢出或任一视口失败，命令都会失败。需要外部上游或本用例无法覆盖的跨页协作时，沿用集成旅程。

日志和用量页需要非空数据时，可从同一参数对象取出 `seedUsage`。在填写表单和监听请求之前调用一次 `const {tenant} = await seedUsage()`。它使用公共旅程的同一组 27 条请求和 26 组模型身份，在当前视口独立的临时库中准备租户并重新加载页面。用 `await page.locator('#tenant').selectOption(tenant)` 切到该租户，等当前范围的结果就绪，再验证筛选、非空导出等业务行为。需要空库就不要调用。此入口只准备受控数据，不调用厂商。

`make verify-change` 总是运行改动的旅程。页面有改动时也会重放同名的已有旅程。仅当改动集中在一个现有页面和同名旅程（可附文档与组件测试）时，用 1280 和 390 两个视口的该旅程替代遍历控制台的单视口检查。工具链、构建和组件检查保持。共享文件、跨页面、删除或缺少匹配旅程时保留原有选测范围。完整 `make verify` 也会发现所有页面旅程。

单页改动若同时改了样式表，只有下面三项都成立才按单页验。

1. 样式表保留全部原规则，只在末尾追加简单的单类选择器，例如 `.report-badge{margin:0}`。原规则修改、组合选择器、嵌套规则或媒体查询均保持公共检查。
2. 新类名在该页显式写作 `className="report-badge"`，在其余前端代码、入口或样式中没有相同名字。跨页面复用的类应直接写明引用，不能动态拼接局部类名。
3. 同次新增或修改了同名双视口旅程。回执中的 `local_style_for` 说明样式归属，实际检查范围看 `selection.groups`。只有样式改动、沿用旧旅程或归属无法确认时，仍会检查公共控制台。

新增用例放到已有分组，例如 `internal/relay/*_test.go`、`web/tests/` 或 `tests/browser/*.test.mjs`。新模块和跨模块依赖在规则表登记。合入前可用 `make verify-change-selftest` 在临时检出中验证样式和 Go 两类真实改动。

开发与独立 QA 使用 `make browser-focus` 验证候选，使用 `make browser-focus-before` 采集改前证据。两者使用同一份选测结果。平时对比当前分支的 `HEAD`，原 PR 正在整合主干时对比本轮已拉取的主干提交（`MERGE_HEAD`），不会把刚从主干带来的旅程当作本次改动。工具打印的 `FOCUS_BASE` 是实际对比提交。新写的未跟踪旅程也参与选择。选不到旅程或同时整合多个提交时会报错，请核实任务范围。

在输出的 `verification_receipt` 目录打开 `state.json` 和 `verify.log`，查看比较起点、改动文件、选测原因、实际执行命令、退出码和耗时。选测结果覆盖回执里实际执行的检查。

## 私有真实供应商用例（语音与 Seedance 视频）

`tests/change-rules.json` 中带 `post` 标记的组（`real-speech-private`、`real-speech-stream-private`、`real-speech-async-private`、`real-speech-clone-private`、`real-speech-design-private`、`real-seedance-private`）不参与普通选测：只在所有已选受控检查成功后运行，并且只在提供私有配置时运行。每个 post 组独立判定，互不抑制。

- 私有配置来源：组声明的环境变量（可给相对工作区的路径），或该组 `post.default_path` 指向的本工作区 Git 忽略文件——语音同步与流式都读取 `REALPROVIDER_SPEECH_ENV_FILE` / `test-results/private/minimax-tts.env`（各自独立报告），异步长文本读取 `REALPROVIDER_SPEECH_ASYNC_ENV_FILE` / `test-results/private/minimax-tts-async.env`，Seedance 为 `REALPROVIDER_ARK_VIDEO_ENV_FILE` / `test-results/private/ark-seedance.env`。文件只由测试进程读取；选择器不读取、不打印、不复制其内容，也不把它写入回执。
- 没有私有配置（常规 CI、其他工作区）时，回执 `post_groups` 中该组为 `status=not_run`、`reason=private_config_absent`，固定回归照常通过。
- 受控检查失败时不启动任何真实用例（`reason=controlled_regression_failed`），避免无意义计费。
- 语音同步真实用例只做一次系统音色查询和一次短文本同步合成；语音流式真实用例单独做一次短文本流式合成，报告首字节是否早于处理器返回、接收字节数、终端状态与费用一致性，账户/模型不支持 `stream=true` 时记为 Blocked；异步长文本真实用例做一次直接短文本提交、按上游任务标识轮询到终态并在成功时取回可播放音频，报告真实状态序列、各阶段耗时、字节数与已知用量，账号/模型不支持异步或明确拒绝时记为 Blocked、传输可达后的失败与 12 分钟未到终态记 Failed；Seedance 真实用例对固定模型 `doubao-seedance-2-0-260128` 做一次文生视频和一次首帧图生视频，包级 `-timeout=50m` 覆盖两段轮询。以上用例都无自动重试；失败时回执该组 `status=failed`、`exit=1`，并在回执目录写脱敏报告 `real-speech.md` / `real-speech-stream.md` / `real-speech-async.md` / `real-speech-clone.md` / `real-seedance.md`。
- 外部不可达的 Blocked 需要传输证据：只有 `provider_timeout` 且测试进程的直连探测（DNS → TCP → TLS，不发送 HTTP 请求与凭据）同样失败时才记 Blocked 并 `t.Skip`。`provider_unavailable` 同时覆盖供应商 HTTP 5xx、传输失败与凭据装配失败，没有“无供应商响应”的证据，仍记 `failed`；传输可达但超时、音色解析错误、已建立流式响应体后的协议/传输失败也记 `failed`（退出非 0）。该分类由 `TestSpeechProviderFailureClassification` 固定，报告逐项写明产品码、传输探测阶段与原因，不允许把可复现的供应商或凭据回归归入 Blocked。
- Blocked 组仍 `exit=0`（没有受控断言失败），但会打印 `REALPROVIDER_STATUS=blocked`，回执 `post_groups[].status` 记 `blocked`；`ran` 表示真实用例成功执行/通过，非零退出一律记 `failed`。三者可辨，不使用退出 0 冒充真实联调成功。
- 安全边界：不关闭出站策略、不指定自定义 IP、不放宽重定向或私网规则；授权、余额、网络或协议错误直接留证并停止。

- 语音复刻真实用例（`real-speech-clone-private`，`REALPROVIDER_SPEECH_CLONE_ENV_FILE`，默认 `test-results/private/minimax-tts-clone.env`）需要用授权私有配置与已授权样音：先以只读方式核对账号/模型/复刻能力，再经产品入口上传真实样音、轮询创建到终态、取回试听、用同一 `voice_id` 同步朗读不同文本，授权时删除并核对；报告 `real-speech-clone.md` 只含脱敏模型、样音格式/时长/字节数、脱敏 `voice_id`、创建与合成两条请求标识/状态/字符用量/费用、删除结果。缺少配置或授权样音时记为 Blocked 并跳过，受控夹具结果不冒充真实账号能力。

- 文字设计音色真实用例（`real-speech-design-private`，`REALPROVIDER_SPEECH_DESIGN_ENV_FILE`，默认 `test-results/private/minimax-tts-design.env`）需要用授权私有配置：先以只读方式核对账号/模型的 `get_voice(voice_type=voice_generation)` 能力，再经产品入口提交真实描述与 ≤500 字符试听文本、轮询到终态、从产品端点取回试听字节、显式选定并用同一 `voice_id` 同步朗读一段不同文本，授权时删除并记录结果；报告 `real-speech-design.md` 只含脱敏模型、描述/试听长度（不附原文）、脱敏 `voice_id`、设计与合成两条请求标识/状态/字符用量/费用、试听字节数与取回状态、删除结果。缺少配置或账号能力时记为 Blocked 并跳过，受控夹具结果不冒充真实账号能力；`MINIMAX_DESIGN_DELETE=1` 才执行删除。
