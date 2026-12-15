# 独立验收报告：用量分析一键清除筛选并恢复当前租户可导出结果（Issue #222）

- Run：`98ab4c0232be8c91fb7da13e06276b12`；节点 `qa`；执行 10；冻结工作流版本 39
- 候选基线：`3ded15a3310748de6e21f6c709a3fd2c0511bb9a` + 工作区未提交候选（7 个修改文件 + 2 个未跟踪文件）
- 候选源摘要：`a4ae642309a068f2eb72afb4ae00cbc53fd2142627ceee1b19dcf5b91d410eb5`（368 files），与固定回归回执 `source_before` / `source_after` 完全一致（`evidence/source-evidence.json`）
- 结论：**通过**。AC-1～AC-3 全部有当前候选的独立实测或同版回执证据，无阻塞项、无未验 AC；临时 Git 夹具误写属框架层问题，已由 #224 独立修复，不属本次产品验收条件，本节点定向复现仅作关联风险佐证并保留本机嵌套 Git 初始化受限结果；工作区历史与候选文件未被改动。建议交人工确认（`qa_check`）。

## 0. 环境事实与验收范围

- 官方第 8 步（节点 tests，执行 8）已在原任务基线完成浏览器工具包竞态测试 `go test -race -count=1 ./tests/browser`（同版固定回归回执 `20261214T235951Z-2522770402`，exit 0、`source_unchanged=true`）；本节点未重跑整套测试。
- Git 夹具误写任务目录的框架问题另由 #224 独立修复，**不属于本需求的产品验收条件**。第 5 节定向复现仅供关联风险核对，不作为 AC-1～AC-3 通过的必要条件，也不影响产品验收结论。
- 本机沙箱对工作区内嵌套 Git 初始化（写 `.git/config`、`.git/hooks`）存在限制；按要求保留该实测限制结果，不再探测文件权限或更改临时仓库元数据。本节点临时受害仓库与探测目录已清理。

## 1. 验证口径与依据

| 材料 | 路径/回执 | 用途 |
| --- | --- | --- |
| 需求基线 | `docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/requirements.md` | AC-1～AC-3 原文与范围 |
| 设计 | `docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/design.md` | 实现边界、验证设计与已知离线分支 |
| 研发实施记录 | `docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/implementation.md` | 改动摘要、AC 用例映射、夹具修复说明 |
| 固定回归回执（同版） | `test-results/verification/20261214T235951Z-2522770402` | 全部选中回归组通过、源未变化；`evidence/fixed-regression-summary.txt` |
| 修前失败回执 | `test-results/verification/20261214T234909Z-4007266263` | 仅 `go-tests-browser` 失败且源变化，确认夹具根因 |
| 代码审查回执（执行 9） | `architecture_model_status=no_findings`，`baseline_findings=0`，`regressions=0`，`advisories=0`，`unresolved=0`，`source_unchanged=true`，`changed_paths=1` | 架构结论与零回归发现 |
| 独立实测 | 本报告 `evidence/` 下日志与截图 | 当前候选的组件定向测试、真实 Go 浏览器聚焦旅程、Git 夹具隔离定向复现 |

固定回归选中并全部通过：`core`（format-check / vet / build）、`go-tests-browser`（`go test -race -count=1 ./tests/browser` → ok 20.057s）、`node-frontend`、`node-lint`、`node-react-components`（`make console-test` → 36 files / 250 tests passed）、`browser-console-quick`（1440/390/1280 三视口 passed）、`browser-focus-matched`（`usage.mjs` 1280/390 各 66 checks / 5 shots passed）；`GATE_END exit=0 failed_commands=0`，`source_unchanged=true`。`REAL_*` 私有供应商组因 `private_config_absent` 未运行，本期不要求真实供应商，不构成缺口。

## 2. 逐项 AC 核验

### AC-1 原文
> 存在已应用的非空条件时可清除。只有未提交输入或仅有空白时不出现可清除的已应用条件。

**实际断言与证据**
- 独立组件测试（当前候选，`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/usage-clear-filters.test.tsx web/tests/usage-summary.test.tsx web/tests/filter-time-quick.test.tsx web/tests/records-clear-filters.test.tsx`）：4 文件 / 31 用例通过（`evidence/vitest-focused.log`）。用例 `does not offer clearing without applied conditions` 断言：初始不显示清除；仅输入未提交 `request_id` 不显示且不发起查询；空提交、纯空白（`'   '` / `'  '`）提交不显示；点击「最近 1 小时」仅填草稿、不查询、不显示清除；提交 `  <knownID>  ` 裁剪后查询 `request_id=knownID` 且出现「清除筛选」。`usage-summary.test.tsx` 断言时间条件应用后与非法时间报错时出现清除。
- 独立真实浏览器旅程（平台项目浏览器 `scope=focus`，当前候选真实 Go 服务，`evidence/browser-focus.txt`）：1280 与 390 各 66 项断言 passed。断言进入无已应用条件时 `clear.count()===0`；输入 `draft-request-id` 不显示且不增加用量请求；提交纯空白后不显示且仍按空 `request_id`、当前租户查询；最近 1/24 小时快捷项仅填草稿、保留其他草稿、不查询、不显示清除；按 `request_id=${primary}-01` 筛选后出现唯一「清除筛选」，位于视口内、`type=button`、页面无横向滚动。
- 跨页带入：组件用例 `clears applied filters carried from the records page within the same tenant` 断言调用日志页应用 `request_id` 后切到用量分析页显示已应用条件与清除按钮，点击后以空筛选重查当前租户。

**反例检查**：若未提交草稿或空白值被误当成已应用条件，`clear.count()===0` / `clearButton()===null` 立即失败；若已应用条件仍不显示按钮，正例断言失败。**通过。**

### AC-2 原文
> 即使当前无结果或时间条件导致读取失败，也能一次清空所有已应用条件和当前草稿，原租户不变，重新显示未筛选合计与明细。

**实际断言与证据**
- 零结果：浏览器旅程按 `missing-request-id` 进入「当前筛选范围无请求，无法计算合计。」后，断言清除按钮可见、可点、`type=button`、视口内、无横向滚动；点击一次后等待「共 27 条请求」，断言旧空结果文案不再存在、明细行「显示模型 01」恢复出现、6 个筛选输入全部为空、清除按钮消失、页面标题仍为「用量分析」、当前租户仍为 `primary.tenant`、最新 `/admin/api/usage` 带 `tenant=primary.tenant` 且无任何旧筛选参数。独立组件用例 `clears zero-result filters back to the unfiltered totals and rows` 复用同一路径。
- 非法时间 400：浏览器旅程应用 `request_id` + `from=not-a-time` 触发「读取失败：时间筛选无效」，再输入未提交草稿 `extra-draft`；断言清除按钮位于 `.error` 之外且视口内可点、非法时间值仍在可编辑表单；点击后等待 27 条合计，断言旧「读取失败：」消失、含额外草稿的 6 个输入全部清空、清除按钮消失、标题与租户不变、最新用量请求无旧条件且限定当前租户。组件用例 `clears an invalid-time error, its draft values and reloads without old conditions or export filters` 同断言并核对清除后导出 URL 无旧条件且保留租户。
- 清除后无筛选读取失败：组件用例 `shows only the new unfiltered read failure after clearing and recovers on retry` 在非法时间 400 状态下令清除后的无筛选读取返回 503，断言只显示新的「读取失败：」、旧「时间筛选无效」消失、输入清空、清除按钮消失；恢复后点击「重试读取」显示 27 条合计且无错误。该分支按设计由离线组件测试覆盖（真实后端在固定数据下无法自然产生 503，不造假）。

**反例检查**：若只清已应用条件而残留草稿/非法时间值，`allInputsEmpty()` 失败；若旧零结果或旧报错未替换，旧文案断言或新合计断言失败；若租户/页面变化，租户下拉值、标题与查询 `tenant` 断言失败；若清除后错误未正确展示或无法重试，503 用例失败。零结果与非法时间两个状态分别覆盖，草稿清空由非法时间+额外草稿用例覆盖，清除机制同一实现。**通过。**

### AC-3 原文
> 用当前租户中确有多条请求的数据核对，按请求 ID 缩小范围时导出只含筛选结果，清除后恢复该租户完整结果，不串入其他租户。桌面、窄屏均可操作。

**实际断言与证据**
- 浏览器旅程连续两次 `seedUsage()` 准备两个各 27 条请求的隔离租户（`primary` / `other`），选中 `primary`；若第二个租户缺失而新页面出现清除操作，断言会失败（`if (!other) check(await clear.count() === 0, ...)`），不会静默跳过隔离检查。
- 按 `request_id=${primary.tenant}-01` 筛选：页面合计「共 1 条请求」；点击「导出当前筛选」读取真实下载 CSV，断言导出请求带 `request_id` 与当前租户、CSV 恰 1 行、`id` 为该请求 ID、`tenant_id` 为 `primary.tenant`。
- 点击清除：等待「共 27 条请求」，断言输入清空、清除按钮消失、页面/租户不变、最新用量请求带当前租户且无旧条件；再次真实下载 CSV，断言导出请求无旧筛选且保留当前租户、CSV 恰 27 行、每行 `tenant_id` 均为 `primary.tenant`、包含命中的请求 ID、且完整 CSV 不含 `other.tenant`（筛选行亦不含其他租户）。
- 桌面/窄屏：上述筛选、清除、导出、零结果、非法时间均在 1280 与 390 两个独立宽度运行（各 66 checks passed）；`assertClearOperable` 在筛选结果、零结果、非法时间三状态下断言按钮可见、可点击、`type=button`、`boundingBox` 完全在视口宽度内、`document.documentElement.scrollWidth <= innerWidth`。
- 独立组件测试同时核对筛选导出 URL 含已应用 `request_id` 与当前租户、清除后导出 URL 无任何筛选参数且保留当前租户。

**反例检查**：若筛选导出未带条件、清除后仍带旧条件、导出行数不等于实际范围、混入其他租户、或窄屏按钮被裁切/产生横向滚动，对应 URL 参数、CSV 行数/`tenant_id`、`other.tenant` 缺席、视口与 `scrollWidth` 断言均失败。**通过。**

## 3. 相邻行为、回归与架构

- 共用 `FilterForm`、调用日志、时间快捷项、作用域规则均未改产品代码；仅 `web/src/features/usage.tsx` 产品变更（+13 行内逻辑与按钮）。固定回归中 `filter-time-quick.test.tsx`（10）、`records-clear-filters.test.tsx`（7）、`usage-summary.test.tsx`（8）、`usage-clear-filters.test.tsx`（6）与全量 `make console-test`（36 files / 250 tests）通过；`node --test tests/browser/*.test.mjs` 通过。
- 测试夹具改动：`tests/browser/console.go` 的 alias 与 history request id 加入每次 seed 的随机 token，`console.mjs` 搜索字面量改为从 `usageFixture.tenant` 派生，`console_ui_test.go` 增加二次 seed 的隔离与 27 条合计断言；`go-tests-browser` 与三视口 `browser-console-quick` 在同版固定回归通过，无回归。
- 架构：设计确认只改 `console-features` 内页面、无新模块边界或 `architecture.json` 变更；代码审查回执 `architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`source_unchanged=true`。无架构差异，不存在主干盘点失败。

## 4. 界面证据核对

- 研发交付的前后截图（`development/evidence/`）经逐张打开核对：`before-1280-3-filtered.png` / `before-390-3-filtered.png` 为基线 `3ded15a` 筛选态，筛选区无「清除筛选」；`after-1280-3-filtered.png` / `after-390-3-filtered.png` 为当前候选同场景，筛选区出现「清除筛选」，1280 位于「筛选」右侧、390 换行位于表单下一行且无溢出，页面合计「共 1 条请求」一致。`after-390-4-zero-result.png` 零结果时按钮仍可见；`after-390-5-invalid-time.png` 非法时间报错区内无清除按钮，按钮在错误区外筛选区可见，且展示了 `extra-draft` / `not-a-time` 草稿。截图尺寸 1280×926/900 与 390×1244/1046/900 与场景一致；研发旧证据未被修改。
- 独立 QA 本次浏览器运行生成了新租户前缀（`usage-fixture-4fab9574...` / `usage-fixture-a22db36...` 等）的当前候选截图，已复制到 `evidence/qa-{1280,390}-{filtered,zero-result,invalid-time}.png` 并打开核对，与研发候选场景一致。

## 5. 关联风险核对：临时 Git 夹具隔离（框架层，另由 #224 跟踪）

> 本节为关联风险核对记录，不属于本需求产品验收条件；官方第 8 步浏览器工具包竞态测试已在原任务基线通过（见第 0 节与同版回执）。

- **修复内容**：`tests/browser/focus_test.go` 新增 `isolateGitEnvironment(t)`，在 `focusFixture` 的 `t.Chdir(t.TempDir())` 之前扫描全部 `os.Environ()`，对每个 `GIT_*` 变量用 `t.Setenv` 记录恢复并在当前进程 `os.Unsetenv`；覆盖 `GIT_DIR`、`GIT_WORK_TREE`、`GIT_INDEX_FILE`、`GIT_OBJECT_DIRECTORY`、`GIT_COMMON_DIR`、`GIT_CEILING_DIRECTORIES`、`GIT_CONFIG_*` 等所有同类重定向/配置注入；子进程 `git init/add/commit` 与 `node focus-plan.mjs` 继承清理后的环境。原有三个 `TestFocusedJourney*` 断言未改动（diff 仅新增 import、helper 与调用）。
- **同类风险排查**：项目 Go 测试中唯一自行 `git init` 临时仓库的同类夹具即 `focusFixture`；`tests/verify/change_test.go` 的临时 Git 仓库均通过 `changeGitEnv()` 剥离全部 `GIT_*`，其余 `git rev-parse/archive/diff/ls-files/apply` 为只读或已通过 `changeGitEnv()` 隔离，不构成同类写入风险。
- **根因对照**：修前失败回执 `20261214T234909Z-4007266263` 仅 `go-tests-browser` 失败，`TestFocusedJourney*` 因继承 `GIT_DIR/GIT_WORK_TREE` 操作真实仓库，且 `source_unchanged=false`；修复后同版固定回归 `go-tests-browser` 通过且 `source_unchanged=true`。
- **独立定向复现**（`evidence/git-isolation-repro.log`）：在工作区 `test-results/qa/exec-10/` 建一次性受害仓库（含初始 commit `victim-base`），注入 `GIT_DIR`、`GIT_WORK_TREE`、`GIT_INDEX_FILE`、`GIT_OBJECT_DIRECTORY`、`GIT_COMMON_DIR`、`GIT_CEILING_DIRECTORIES`、`GIT_CONFIG_PARAMETERS`、`GIT_SSH_COMMAND` 及继承的 `GIT_CONFIG_COUNT/KEY/VALUE` 后运行 `go test -v -race -count=1 -run 'TestFocusedJourney' ./tests/browser`：4 个用例全部 PASS（含原三项断言），`test_exit=0`。受害仓库 `HEAD/config/index/tracked.txt` 与工作区 `.git/HEAD`、`.git/config`、`.git/index`、`git status` 摘要前后完全一致，受害仓库日志仍仅 `victim-base`，`RESULT=VICTIM_AND_WORKSPACE_UNCHANGED`；当前工作区 HEAD 仍为 `3ded15a`，未提交候选文件未变。临时受害仓库与临时目录已清理。
- **沙箱说明**：本执行沙箱拒绝在工作区路径下写入 `.git/config` 与 `.git/hooks/*`，直接 `git init` 会被沙箱拦截；因此受害仓库采用 `--separate-git-dir` 将 gitdir 置于工作区 `test-results` 内（真实仓库数据仍在工作区），Go 定向用例的临时仓库通过工作区内 `TMPDIR` 符号链接运行于沙箱可写临时区（运行后已清理）。这是沙箱路径限制，不影响隔离断言结果；同版固定回归已在主机环境完整执行并通过。

## 6. 失败与未验项

- 失败：无。
- 未验 AC：无。
- 覆盖边界说明：真实浏览器未自然触发「清除后无筛选读取失败（503）」，按设计由离线组件测试断言覆盖；真实供应商调用不在本期范围。
- 关联风险说明：框架层 Git 夹具误写问题由 #224 独立处理，不作为本需求验收阻断；本节点定向复现已通过且保留本机嵌套 Git 初始化受限结果，无本需求具体阻断。

## 7. 交付产物

- 报告：`docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/qa/exec-10/report.md`
- 证据：同目录 `evidence/` 下 `browser-focus.txt`、`vitest-focused.log`、`git-isolation-repro.log`、`source-evidence.json`、`fixed-regression-summary.txt`、`qa-1280-*.png`、`qa-390-*.png`
