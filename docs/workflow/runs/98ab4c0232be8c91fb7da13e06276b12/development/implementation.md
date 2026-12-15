# 实施记录：用量分析一键清除筛选（Issue #222）

- Run：`98ab4c0232be8c91fb7da13e06276b12`；节点 development
- 设计依据：`docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/design.md`

## 改动摘要

1. `web/src/features/usage.tsx`
   - 新增文件内 `appliedFilters`（与 `records.tsx` 同语义）：只读取已应用 `c.filters`，按 `trim()` 后非空判定。
   - `UsagePage` 在 `hasFilters` 时向 `<FilterForm>` 传入 `<button type="button" onClick={() => c.setFilters({})}>清除筛选</button>`，位于 `AsyncBody` 之外。复用 `scopeReducer.filtersSet` 与 `App.tsx` pageKey 重挂载：一次清空已应用条件与 `FilterForm` 本地草稿（含未提交输入/非法时间），重置旧数据/错误，以空筛选重读当前租户；导出 query 随之为空且 `c.scoped` 保留当前租户。
   - 未修改 `ui.tsx`、`records.tsx`、`app/**`、styles、requests 或任何 Go 产品后端。

2. `web/tests/usage-clear-filters.test.tsx`（新增）
   - 先于实现运行：6/6 失败（未找到清除按钮），确认可捕捉原错误；实现后通过。
   - 覆盖 AC-1（初始/草稿/空提交/空白提交/快捷草稿不显示，应用后出现并裁剪空白）、AC-2（零结果、非法时间 400 + 额外草稿、清除后 503 只显示新错误并可重试）、AC-3（筛选导出带条件与租户、清除后无筛选且保留租户、从调用日志同租户带入筛选后可清除）。

3. `web/tests/usage-summary.test.tsx`
   - 更新原“用量页不渲染清除筛选”断言：非法时间报错与已应用时间条件时清除按钮可见（错误区外），清除后条件与时间显示恢复未设置；保留合计、错误恢复与租户切换断言。`usageByTenant` 桩改为接收 URL 以便回显 `applied_time`。

4. `tests/browser/focus/usage.mjs`
   - 两次 `seedUsage()` 准备两个各 27 条请求的隔离租户 `primary`/`other`，选中 `primary`。
   - 保留并扩展快捷项断言；新增 AC-1 草稿/空白检查，AC-3 按 `${primary.tenant}-01` 筛选→真实下载解析 CSV（仅 1 行且属于 primary）→清除→恢复 27 条/输入清空/无旧条件/租户不变→完整导出 27 行全部属于 primary 且不串入 other；AC-2 零结果与非法时间 400 + 额外草稿下清除在错误区外、视口内、不横向溢出，清除后旧错误/输入清空并恢复未筛选合计。1280/390 各 66 项断言通过。
   - 修前基线夹具只支持单租户，`seedUsage` 第二次 500 时仅允许无清除操作的旧页面继续取证；新页面一旦出现清除操作则要求第二个隔离租户必须准备成功。

5. 直接相关夹具修复（支撑聚焦旅程的双租户隔离断言）
   - `tests/browser/console.go`：`seedUsageFixture` 的 models alias 与 history request id 按本次随机 token 区分，允许同一安装连续注入多个隔离租户；展示名、27 条请求、26 组身份、金额与窗口数据语义不变。
   - `tests/browser/console.mjs`：公共旅程中按 alias 搜索大额模型的字面量改为由 `usageFixture.tenant` 派生。
   - `tests/browser/console_ui_test.go`：`TestConsoleUsageSeededFixture` 增加第二次 seed 断言（两个租户各 27 条且互不影响）。
   - `tests/browser/focus_test.go`（固定回归失败后修复）：`focusFixture` 在 `t.Chdir(t.TempDir())` 前清除继承的 Git 重定向环境变量（`GIT_DIR`、`GIT_WORK_TREE`、`GIT_INDEX_FILE` 等），避免隔离验证器注入的 `GIT_DIR`/`GIT_WORK_TREE` 使临时夹具的 `git init/commit` 和 `focus-plan.mjs` 误操作真实仓库。

## 固定回归失败分析与修复（执行 7）

- 回执：`test-results/verification/20261214T234909Z-4007266263`。其余选中组（core、node-frontend、node-lint、node-react-components、browser-console-quick、browser-focus-matched）全部通过；仅 `go-tests-browser` 失败并连带报 `candidate source changed during gates` / `source changed during verification`。
- 根因：`tests/verify` 的 `candidateEnv` 为隔离候选注入 `GIT_DIR`/`GIT_WORK_TREE`。`tests/browser/focus_test.go` 的 `focusFixture` 在临时目录后未清理这些变量，导致 `git init -q` 将 `core.worktree` 写回真实 `.git/config`，随后 `git add .` / `git commit -qm fixture` 在真实分支生成 `db1810a fixture`，删改 5609 个文件索引并移动 HEAD，三个 `TestFocusedJourney*` 失败；同时候选源校验检测到 HEAD 变化。
- 修复与状态恢复：
  - 现场恢复后工作区 HEAD/索引为基线 `3ded15a3310748de6e21f6c709a3fd2c0511bb9a`，`.git/config` 无失效 `core.worktree`；工作区保留原候选改动（6 个修改、2 个未跟踪文件），未改动任何产品内容。
  - `focusFixture` 调用 `isolateGitEnvironment(t)`，用 `t.Setenv` 记录并在测试结束恢复，同时 `os.Unsetenv` 清除所有继承的 `GIT_*` 变量（覆盖 `GIT_DIR`、`GIT_WORK_TREE`、`GIT_INDEX_FILE`、`GIT_OBJECT_DIRECTORY`、`GIT_COMMON_DIR` 等同类重定向风险）；三项原断言保持不变。
- 定向复验（模拟验证器环境注入 `GIT_DIR`、`GIT_WORK_TREE`、`GIT_INDEX_FILE`、`GIT_OBJECT_DIRECTORY`、`GIT_COMMON_DIR`、`GIT_CEILING_DIRECTORIES`、`GIT_CONFIG_PARAMETERS`）：
  - 在临时目录创建一次性 Git 仓库作为注入目标，工作区不参与写入；`GOCACHE=$PWD/.cache/go-build go test -race -count=1 -run 'TestFocusedJourney' ./tests/browser` -> `ok`，一次性仓库的 HEAD/config/index/tracked.txt 哈希前后一致（`VICTIM_UNCHANGED`），当前工作区 HEAD/config/index 也一致（`WORKSPACE_UNCHANGED`）。
  - 同环境下运行 `go test -race -count=1 ./tests/browser`：焦点用例通过，仅因本地沙箱禁止端口绑定在 `TestContinuousUpstreamRelayHTTP` 失败（`listen tcp6 [::1]:0: bind: operation not permitted`，属沙箱限制，非产品/夹具失败）；需由固定回归在主机环境完整执行。

## AC 与用例对应

| AC | 自动化证据 |
| --- | --- |
| AC-1 | `web/tests/usage-clear-filters.test.tsx`「does not offer clearing without applied conditions」；`tests/browser/focus/usage.mjs` 草稿/空白/快捷项检查；`web/tests/filter-time-quick.test.tsx`（既有） |
| AC-2 | `usage-clear-filters.test.tsx` 零结果、非法时间 + 额外草稿、清除后 503 重试三个用例；`usage.mjs` 零结果与非法时间 400 清除；`web/tests/usage-summary.test.tsx` 更新后的错误恢复用例 |
| AC-3 | `usage-clear-filters.test.tsx` 导出 URL 与跨页带入筛选用例；`usage.mjs` 真实 CSV 下载（筛选 1 行 / 清除后 27 行 / 不串租户，1280 与 390） |

## 定向验证与结果

```text
web/tests/usage-clear-filters.test.tsx  实现前：6 failed（原代码无清除按钮）
./node_modules/.bin/vitest run --config web/vite.config.ts \
  web/tests/usage-clear-filters.test.tsx web/tests/usage-summary.test.tsx \
  web/tests/filter-time-quick.test.tsx web/tests/records-clear-filters.test.tsx
  -> Test Files 4 passed (4), Tests 31 passed (31)

TMPDIR=$PWD/test-results/dev-go GOCACHE=$PWD/test-results/dev-go/gocache \
  go test -v -count=1 -run TestConsoleUsageSeededFixture ./tests/browser
  -> PASS (0.45s)

browser before（FOCUS_BASE 3ded15a，旧 UI）：在捕获第 3 张图后按预期失败于
  「已应用筛选后出现清除筛选」，证明修前无清除按钮。
browser focus（当前候选）：1280 / 390 各 66 checks、5 shots，exit 0，passed。
```

未本地运行 `make verify-change` 与三视口公共控制台旅程；由固定自动化回归节点执行（夹具改动会选中 `go-tests-browser` 与 `browser-console-quick`）。

## 截图证据

脱敏 PNG 位于 `docs/workflow/runs/98ab4c0232be8c91fb7da13e06276b12/development/evidence/`：

- 配对（同序列、同视口）：
  - `before-1280-{1-quick-draft,2-quick-filled,3-filtered}.png` ↔ `after-1280-{1-quick-draft,2-quick-filled,3-filtered}.png`
  - `before-390-{1-quick-draft,2-quick-filled,3-filtered}.png` ↔ `after-390-{1-quick-draft,2-quick-filled,3-filtered}.png`
- 仅改动后新增状态（不参与配对）：`after-{1280,390}-4-zero-result.png`、`after-{1280,390}-5-invalid-time.png`。
- 取证版本：before 为 HEAD `3ded15a3310748de6e21f6c709a3fd2c0511bb9a`；after 为当前候选（manifest `1ca33aedc8a8`）。旧版筛选态无「清除筛选」，候选筛选态/零结果/非法时间错误区外均可见按钮，390 下换行不溢出。

## 复现

- 组件定向：`./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/usage-clear-filters.test.tsx web/tests/usage-summary.test.tsx web/tests/filter-time-quick.test.tsx web/tests/records-clear-filters.test.tsx`
- 浏览器聚焦：`make browser-focus`（修前对照 `make browser-focus-before`）
- 正式回归：`make verify-change`

## 固定回归关注项

- `tests/browser/console.go` 触发的 `go-tests-browser` 与三视口 `browser-console-quick`。
- `web/src/features/usage.tsx` 触发的 `node-react-components`、`node-lint`、`browser-console-one-width` 及 `browser-focus`。
- 浏览器中未自然触发清除后无筛选读取 503；该分支由离线组件测试覆盖。
