# 实现记录：读取上游模型列表并勾选导入渠道（Issue #143，需求 07）

基线：main `64521eca144d3cadd4f9c0d07d1d09e81009ed6a`（schema 6）。设计与需求见同目录 `design.md`、`requirements.md`。
本轮沿用上一轮草稿（读取/导入处理器与 `probeModels` 提取），只补实际缺口：**能力类型落库**、前端导入面板与协议能力列、kind/授权/失败用例、真实服务工作台旅程与证据。执行 16 为架构审查返工：按 `code_review` 执行 15 的 `business_rule_ownership` finding，移除面板对别名/远端名规则的客户端复述，改为服务端逐项判定 + 中文原因 + 改别名重试；服务端实现与既有 AC 不变，详见下文「架构审查返工」。

## 改动

| 文件 | 内容 |
| --- | --- |
| `internal/relay/configuration.go` | ① `import-models` 新增可选 `kind`（默认 chat），与 `routeModels` 同口径校验：非法值、embeddings 在 schema<5、video 在 schema<6 → 整批 400 `invalid_model_kind`，在任何事务/共享锁写入前拒绝。② schema≥5 写 `INSERT models(alias,enabled,revision,kind)`；schema<5 只有 chat 可达，走既有旧 INSERT。③ 批级与逐项结果回显 `kind`。④ 读取处理器复用 `probeModels`，保持核验的 10s 超时、1MiB、协议校验、401/403、`checking[id]` 防重入与零写入。 |
| `web/src/features/model-import.tsx`（新） | 从服务导入面板：服务选择、批次能力类型（chat 默认 / embeddings / video）、读取、25 项/组分页与搜索、全选当前筛选、勾选跨页保留、逐项别名编辑、100 项上限、忙态防连点、逐项中文结果（含 alias/kind/existing_alias）。命名规则（别名/远端模型名）只由服务端校验，面板不复述规则、不预禁用；失败项回显服务端 `invalid_model` / `invalid_route_candidate` 的中文原因，改别名后可重试。 |
| `web/src/features/models.tsx` | 工具栏新增仅平台管理员可见的「从服务导入」；面板挂在 `AsyncBody` 兄弟节点；「协议能力」列按 `row.kind` 显示 chat/embeddings/video，未知值原样可诊断。 |
| `web/src/shared/error-codes.ts` | 登记 `already_imported`（`invalid_model_kind` 已在主干登记）。 |
| `internal/relay/model_import_test.go` | 读取五类失败/前置冲突/权限/CSRF/瞬态；导入建模型+单候选+审计、kind 逐行与 API 回显、非法/不支持 kind 零写入（含 schema 4）、去重/别名冲突/批内顺序/100 项/幂等、授权表逐行不变。 |
| `web/tests/model-import.test.tsx`（新） | 面板状态机：默认 chat、读取与提交 kind、跨搜索结果保留选择、分页计数、任意别名可提交并回显服务端 `invalid_model` 中文原因、>100 禁用、回读期间结果保留、协议能力列按 kind 渲染；不再断言客户端禁用命名规则。 |
| `tests/browser/console.go` | 受控上游 `/v1/models` 扩展：已存在候选、100 字符长名、含 `._-` 合法名、需改别名的 `vendor/model:beta-1`；夹具明确为测试上游。 |
| `tests/browser/console.mjs` | 真实服务工作台旅程新增「错误凭据读取 401 → 零写入 → 正式服务编辑修正凭据 → 重试成功 → 勾选 4 项（含默认非法别名 `vendor/model:beta-1`）→ 服务端逐项判定：3 项导入、1 项 `invalid_model` 中文原因 → 改别名重试成功 → 协议列校验 → 重复导入 skip」，并保存前后/面板/结果截图。 |

无数据库 schema 变更；无 `architecture.json` 边界变更；未写 `tenant_model_grants` / `key_model_grants`；凭据不回显。

## AC → 测试落点 → 实际结果

| AC | 用例/旅程 | 本轮结果 |
| --- | --- | --- |
| AC-1 读取展示、凭据不外泄、协议错误中文 | `TestUpstreamModelsReadReturnsSortedListTransiently`（排序/去重/保留原样/响应无凭据/瞬态零写入）；`TestUpstreamModelsReadFailureTaxonomyPreservesState`（连接/401/403/http500/四种协议错/1MiB/超时 10s 预算，失败零写入且可直接重试）；旅程读取列表 | 通过 |
| AC-2 批量导入 | `TestUpstreamModelImportCreatesModelCandidatePolicyAudit`；`TestUpstreamModelImportWritesSelectedKind`；旅程导入 4 项 | 通过 |
| AC-3 去重 | `TestUpstreamModelImportDedupAliasConflictAndPartialFailure`（existing_alias、批内顺序）；`TestUpstreamModelImportBatchLimitIdempotentReplayAndGrants`（100 项重放全 skip）；旅程重复导入 skip | 通过 |
| AC-4 别名/手动配置保留 | 同上（别名冲突项不动既有模型）；`modelEditor` 既有逻辑未改 | 通过 |
| AC-5 读取失败零写入/可区分/可重试 | `TestUpstreamModelsReadFailureTaxonomyPreservesState`（含 timeout 13.4s）；旅程 401 → 零写入 → 修凭据重试成功 | 通过 |
| AC-6 不扩大授权 | `TestUpstreamModelImportLeavesGrantRowsUntouched`（两表逐行快照）；`TestUpstreamModelImportBatchLimitIdempotentReplayAndGrants`（租户 catalog、`/v1/models`、显式租户+Key 授权后才可见） | 通过 |
| AC-7 权限与会话 | `TestUpstreamModelImportRequiresPlatformSession`（401/403/CSRF/租户成员 403） | 通过 |
| AC-8 重复操作/幂等 | 100 项重放、批内重复、旅程重复提交；面板忙态与防连点 | 通过 |
| AC-9 中文/分页/长名/390px | `model-import.test.tsx`（搜索、第 N 组、101 项上限、服务端命名拒绝中文原因）；旅程：非法默认别名可提交，服务端返回 `invalid_model` 中文原因，改别名后重试成功；长名与 390px 通过 | 通过 |
| AC-10 回归与证据 | `make verify-change` 自动选组：core、node-frontend、node-react-components 通过；go-relay 中新用例全部通过；沙箱内 listener 类用例 EPERM（见下）；`make architecture-check` 通过；架构审查/独立 QA 由流水线执行 | 部分完成，待宿主回归 |
| AC-11 能力类型 | `TestUpstreamModelImportWritesSelectedKind`（chat 默认、embeddings、video、skip 不改型、模型 API 回显）；`TestUpstreamModelImportRejectsUnsupportedKindWithoutWrites`（非法 kind、schema 4 的 embeddings/video 零写入；schema 4 chat 走旧 INSERT 读回 chat）；`model-import.test.tsx`；旅程 embeddings 导入后协议能力列与结果一致 | 通过 |

必须保留的相邻行为：核验动作/错误码/`upstream_checks` 记录不变（`TestConnectionCheckDoesNotGenerateAndScopesLateResults`、`TestConsoleServiceCheckRevisionContract`、`TestQAConnectionCheck*` 通过）；`alias_conflict`、候选 ≤100、`execution_revision`、`model.write`、收藏/11 页导航/390px/视频与 Playground 旅程均未改并在三视口旅程通过。

## 架构审查返工（执行 16）

- 失败回执：`code_review` 执行 15，candidate `a1f3d17fe200b39c036824e5e80037e62b916dd0`，base `64521ec…`，exit 10；`regressions=1`、`architecture_model_status=findings`、`baseline_findings=0`、`unresolved=0`。报告：`harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。
- 唯一 finding：`business_rule_ownership`（C358/C362/C368/C369）——面板用 `IMPORT_ALIAS_PATTERN` / `importAliasValid` / `importRemoteUsable` 复述服务端 `validAlias` / `validName`，并据此禁用勾选与提交，形成两个可独立漂移的规则所有者。
- 处理：删除上述三个客户端规则符号及全部禁选/禁提交判断；读取到的每一项都允许勾选、改别名、提交；服务端保持唯一校验者，逐项返回 `invalid_model` / `invalid_route_candidate`，面板以中文原因展示，改别名后可再次提交。未改服务端校验、写入、去重、授权、kind 语义。结果表使用固定列宽，使中文原因在 1280 完整换行展示；长模型 ID 仍由 `TechnicalValue` 内部滚动。
- 用例调整：`web/tests/model-import.test.tsx` 原「blocks invalid aliases…」改为「submits any listed alias and relays the server naming verdict in Chinese」；真实旅程改为「3 项导入 + 1 项失败（中文原因）+ 改别名重试成功」。断言未弱化：非法别名零写入由服务端用例与旅程返回体 `imported`/`code` 断言保证。
- 本轮改动只涉及控制台与浏览器旅程，`internal/relay` 未改；Go 用例维持上一轮通过状态。

## 设计落点偏差（已处理，供架构审查/QA 复核）

- **D4（本轮）**：设计原定「客户端按 `validAlias` 同规则即时校验、非法别名禁选」。架构审查指出这是双规则所有者；实现改为服务端权威 + 逐项中文反馈 + 改别名重试（见上节）。产品边界不变：非法别名不落库（C8/AC-9），用户可显式提供合法别名，全程中文；`requirements.md` 明确允许「给中文原因跳过，或由用户显式提供合法别名（交互形态设计定）」。
- **D7（上一轮，保留）**：原写「导入成功后走 `reloadPageAndWait`/`readbackPending`」。实际宿主以 `pageKey = page|tenant|revision|...` 作为 `PageComponent` 的 key，`reloadPageAndWait` 递增 revision 会**卸载并重挂整个模型页**，连导入面板与结果一起销毁（设计风险 4）。实现改为面板通过 `onImported` 调用 `usePageData.retry()`：只重读 `AsyncBody` 子树，面板与其结果保持挂载，回读期间旧表格仍被 loading 替换；仅当批次有 ≥1 项导入时触发。行为目标（结果仍在且表格已刷新）不变；`model-import.test.tsx` 的「回读期间结果保留」与真实旅程均钉住该行为。

## 可视化证据

- `development/evidence/before-model-protocol-1280.png`（基线 `64521ec`，sha256 `4ea53b99…`）：模型页同一搜索范围 `embeddings-1280`，显示 `Chat Completions`，工具栏无「从服务导入」。
- `development/evidence/after-model-protocol-1280.png`（当前候选，sha256 `5d4dbbe2…`）：同场景/同数据/1280 浅色，显示 `Embeddings 文本向量` 与「从服务导入」。
- `development/evidence/after-model-import-panel-1280.png`（当前候选，sha256 `3670a5e3…`）：读取后勾选 4 项（含默认非法别名 `vendor/model:beta-1`，勾选框可用）、选 embeddings 的面板态；已无客户端命名规则提示列。
- `development/evidence/after-model-import-results-1280.png`（当前候选，sha256 `14ef6ccb…`）：同一批次逐项结果：3 项已导入，`vendor/model:beta-1` 失败并显示服务端 `invalid_model` 的中文原因（完整换行可见）；旅程随后改别名重试为已导入，并用模型列表「协议能力」列断言 embeddings。
- 复现：基线截图由 `git archive HEAD` 的 UI 代码在隔离目录构建后，用与候选相同的 `tests/browser/console.mjs` 场景（补充同位置截图语句）运行 1280 旅程获得；候选截图由当前 `make console-build` 后同一旅程产生（架构返工后重新生成，替换上一版）。三视口旅程均由项目浏览器工具执行，受控上游，非真实供应商；截图为 1280 单主题（跟随系统→浅色）同一场景。

## 实际验证

### 执行 16（架构返工后，最终候选）

- `make console-build`：通过（重生成 `internal/relay/web/dist`，供真实服务旅程）。
- `tsc --noEmit -p web/tsconfig.json`：通过。
- `vitest run web/tests/model-import.test.tsx web/tests/models-favorites.test.tsx`：10/10 通过（含改写后的服务端命名拒绝用例）。
- 项目浏览器工具：1280、390、1440 真实 Go 服务旅程全部 `result=passed`（最终候选，最终三次运行；覆盖导入 3 成 1 失败/中文原因/改别名重试、重复 skip、11 页、视频、Playground、收藏）。
- `architecture-check`：`status=conformant`（snapshot `67ca608a…`）。沙箱内 `make architecture-check` 的 `npm ci` 因 npm 缓存目录不可写报 EPERM，改用 `npm_config_cache=$TMPDIR/npm-cache` 安装已锁依赖后直接运行 `python3 -I .harness/archcheck/inspect_project.py`；这是本机缓存权限边界，不是检查失败。
- 中间一次 390 运行在既有视频旅程 `video-first-frame-390` 的即时 `textContent` 断言上失败（`input type visible in detail`）；随后 5 次运行均通过。该抖动在宿主固定回归 1440 复现，已定位并修复（见「固定回归返工（执行 18）」）。
- 未在研发会话重复 `make verify-change`（按用户要求）；宿主固定回归需在最终候选上重跑全部自动选组。

### 上一轮（架构返工前，历史记录）

- `go test -count=1 -run 'TestUpstreamModel…|TestConnectionCheck…|TestConsoleServiceCheck…|TestQAConnectionCheck…' ./internal/relay`：通过（含新增 12 个导入/读取用例）。
- `npx tsc --noEmit -p web/tsconfig.json`：通过。
- `npx vitest run --config web/vite.config.ts web/tests/model-import.test.tsx web/tests/models-favorites.test.tsx`：10/10 通过。
- 项目浏览器工具：390/1280/1440 真实 Go 服务旅程全部 `result=passed`（11 页、视频、Playground、收藏、导入/401/重试/skip）。
- `make verify-change`（`VERIFY_CHANGE_BASE=64521ec…`）在隔离检出执行一次，实际回执摘要（不重复运行）：`core: format-check/vet/build exit=0`；`go-relay exit=1 execute_ms=373973`，本次新增与相邻非监听用例全部 PASS，失败均为 `listen tcp 127.0.0.1:0: bind: operation not permitted`；`go-tests-browser exit=1`，`httptest` 启动即同一 EPERM panic；`node-frontend exit=0`（70/70）；`node-react-components exit=0`（91/91）；`browser-console-quick exit=1`，测试上游监听同一 EPERM；`source-evidence exit=0`，`working_tree_sha256=ca807a71c929abbe518c7d2871e929a479a49920adfcb808d2ecf34fa73a8a16`。这是当前本机权限边界，不是用例断言失败；按用户要求不在研发会话重复该固定入口，由宿主固定回归补齐真实监听组。
- `make architecture-check`：`status=conformant`（snapshot `8405c0c4…`，报告在 gitignored `harness-output/architecture/`）。

## 固定回归返工（执行 18）

- 失败回执：`tests` 执行 17，`make verify-change` exit 2，base `64521eca…`，唯一失败命令 `browser-console-quick`（日志 1.02 MB，未截断）。同次 `core`、`go-relay`（uncapped）、`go-tests-browser`、`node-frontend`（70/70）、`node-react-components`（91/91）均 exit 0。
- 失败点：1440 `console-real-go-ui` → `video-first-frame-1440`，断言 `input type visible in detail` 失败；诊断 `detail_open=true`、`video_task_count=2`、`video_first_succeeded=true`、`page_error_count=0`。该断言与基线主干相同，seq16 在 390 也出现过同一断言后通过。
- 根因（旧测试设施的页面就绪竞态，非产品回归）：首帧任务 POST 事件先到达旅程，而前端 `submit` 在 POST 返回后才 `await readList()` 把新行并入列表。旅程在 POST 后立即取列表首行并等它 succeeded；旧的文生视频行本就 succeeded，且在读回落地前仍是首行，于是 `frameTaskId` 取到旧任务，详情按其真实模式显示「文生视频」。这与 390 的中途抖动同一根因。
- 定向时序证据（临时探针，已移除，不在交付代码中）：在 1440 旅程中临时用 `page.route` 将 `GET /admin/api/video-tasks?limit=100` 延迟 2s，使读回在途状态可观察；POST 返回后立即探针得到 `{"probeBefore":{"count":1,"firstId":"hNy8…","firstState":"succeeded"},"oldDetailIsOldTask":true,"oldDetailHasFirstFrame":false,"oldDetailHasTextToVideo":true}`。即读回前首行仍是旧任务、其详情确实是「文生视频」。同一探针在身份就绪条件之后得到首行 `5K2J…`（≠ 旧任务）、详情 `newDetailHasFirstFrame:true`；整条 1440 旅程在该人为延迟下仍通过。
- 修复：`tests/browser/console.mjs` 取首行前新增 `waitForFunction`，按**任务身份**判定页面就绪——首行 `data-video-task-id` 已不再是提交前的旧任务；随后显式断言任务行数为 2，再按原断言等待首行 succeeded 并打开详情。`首帧图生视频` 断言、`frameTaskId` 身份、详情刷新 GET、后续失败/纠正/刷新断言均原样保留，未弱化。产品代码未改：详情抽屉正确渲染被点击的行，问题是旅程选了读回前的旧行。
- 验证（最终干净代码，探针已移除）：项目浏览器工具 1440 / 390 / 1280 真实 Go 服务旅程各运行一次，全部 `result=passed`（含 11 页、视频首帧/预览/下载/失败纠正、Playground、模型导入）；`node --test tests/browser/*.test.mjs` 70/70 通过；`node --check tests/browser/console.mjs` 通过。研发会话按既有边界不重复 `make verify-change`，由宿主固定回归在最终候选上复跑。

## 未决/待验

- 宿主固定回归 `make verify-change` 需在**最终候选**上重跑全部自动选组（core、go-relay uncapped、go-tests-browser、node 组、browser-console-quick），保留完整、不截断日志。本轮只改了测试等待逻辑（`tests/browser/console.mjs`），修复了执行 17 的唯一失败；三视口已在研发会话独立通过，但固定入口证据仍以宿主新回执为准。
- 视觉证据不变：执行 18 无产品/样式改动，before/after 仍为同一 1280 浅色场景的 `before-model-protocol-1280.png` / `after-model-protocol-1280.png` 及面板/结果图。
- 架构审查需在最终候选上重跑：本节点已删除重复命名规则并本地静态检查 conformant，但模型评审（business_rule_ownership）只能由流水线复核，返工是否消除 regression 以新回执为准。
- 真实供应商凭据未提供：真实上游模型列表与 401/超时/协议错误的真实厂商证据按 **Blocked** 记录；本轮只有明确标注的受控 HTTP 夹具证据，不声称真实集成通过。
- 独立 QA 按流水线执行。AC-9 的命名反馈现由服务端逐项结果驱动（客户端无规则复述），QA 复核时应以服务端 `invalid_model` 结果与中文原因、改别名重试为准。
