# 独立验收报告：租户名称搜索显示匹配数与可见总数（Issue #219）

- Run：`6bb90dec28aa9ea93eb966f166ff5cf3`；节点 qa；执行 8（round-8）
- 验收对象：基线 `f7019fedfdb68d234af2096a6362f1d311d81e76` + 工作区改动
  - `web/src/features/tenants.tsx`（搜索区内新增计数文本）
  - `web/src/styles/app.css`（`.tenant-search-count` 局部样式）
  - `web/tests/tenants.test.tsx`、`tests/browser/focus/tenants.mjs`（测试）
- 结论：**通过（AC-1～AC-3 全部验证）**，无阻塞项。

## 1. AC 逐项核对

| AC（Issue 原文要点） | 实际断言（源码/测试） | 证据出处 | 结论 |
|---|---|---|---|
| **AC-1** 在可见租户中，输入关键词后显示“匹配 X / Y 个租户”或等义提示。X 与过滤后的行数一致，Y 只统计本次加载的可见租户。 | 实现：`visibleTenants = filterTenantsByName(tenants, tenantQuery)`，计数渲染 `匹配 ${visibleTenants.length} / ${tenants.length} 个租户`，与传给 `DataTable` 的 `values={visibleTenants}` 同一渲染快照。组件测试断言初始 `4/4`，`  ALPHA  `→`2/4`，`客户`/`星`/`studio`→`1/4`，仅名称匹配无结果 `0/4`；角色受限列表初始 `2/2`、`two`→`1/2`、`Alpha`→`0/2`（Y 只计服务端返回的可见租户）；所有用例 `adminCalls()` 不变。浏览器旅程在真实 Go 服务上断言初始 `total/total`，英文大小写+首尾空白筛选、中文「星河」筛选后 X 等于实际过滤行数（`expectFiltered` 逐行比对）、Y 保持 `total`，且 `apiCalls` 全程不变。 | 独立运行 `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/tenants.test.tsx`：8 passed（`evidence/independent-checks.log` §1）。独立运行项目浏览器工具 `scope=focus`：1280/390 各 94 checks passed，exit 0（§2）；独立截图 `evidence/qa-tenants-1280-initial.png`（匹配 2 / 2）、`qa-tenants-1280-filtered.png`（匹配 1 / 2，仅剩星河物流行）。 | 通过 |
| **AC-2** 无匹配时显示 0 和原总数，并保留空结果引导。清除搜索或只输入空格后恢复全部数量。没有租户时沿用原空状态。 | 无匹配：`visibleTenants.length=0` → `匹配 0 / Y 个租户`，`DataTable` 原有空结果文案「没有名称匹配的租户，可修改关键词或清除搜索」与可用「清除搜索」保留。组件测试断言 `0/4`、空结果文案、清除按钮可用，点击清除、纯空白、清空输入均恢复 `4/4` 与完整列表；`tenants=[]` 用例断言显示「当前范围暂无数据」、无 `role="search"`、无计数文本、无搜索空结果文案。浏览器旅程断言无匹配 `0/total` + 空结果文案 + 清除按钮在视口内可用，清除/纯空白/清空输入恢复 `total/total` 与原始顺序，且当前租户/成员表/邀请记录不变、无 API 请求。 | 独立组件测试 8 passed；独立浏览器 `scope=focus` 1280/390 通过；独立截图 `evidence/qa-tenants-{1280,390}-empty.png`（显示「匹配 0 / 2 个租户」与引导文案）。无可见租户状态由组件测试覆盖（浏览器旅程无独立空租户夹具，属设计已说明的可接受缺口：该分支由 `tenants.length > 0` 门控，离线组件测试直接验证渲染结果）。 | 通过 |
| **AC-3** 桌面和窄屏都能看清数字。搜索不产生额外请求，不更改选择、成员列表、行操作或原排序。 | 浏览器旅程对 1280/390 均在初始、英文筛选、无匹配、清空输入时断言计数：`isVisible`、`boundingBox` 在视口内、宽高 >0、`scrollWidth/scrollHeight` 未截断、`fontSize >= 12`、不在 button/label 内、无 tabindex/role（非交互）；断言 `documentElement.scrollWidth <= innerWidth` 无页面横向滚动；搜索框/清除按钮可访问名称不变。原顺序、选择、成员表、邀请记录、行操作绑定、无额外 `/admin/api/` 请求断言均在旅程中保留并由独立运行通过。组件测试保留成员表/邀请记录隔离、顺序与行操作断言及计数不变断言。 | 独立浏览器 `scope=focus` exit 0（1280/390 各 94 checks）；独立截图 `qa-tenants-390-initial.png`/`-filtered.png`/`-empty.png` 显示 390 宽下计数换行完整可读、无截断无横向滚动；固定回归回执 `test-results/verification/20261214T233100Z-290605146`（exit 0，含 lint、console-test 35 文件/244 用例、390 公共控制台旅程、focus 旅程）。 | 通过 |

## 2. 视觉证据核对

- 研发 before/after 配对：`before-tenant-search-1280.png` 与 `before-tenant-search-390.png` 为基线（搜索区仅输入框+清除按钮，无计数）；`after-tenant-search-1280.png` 与 `after-tenant-search-390.png` 为候选初始状态（显示「匹配 2 / 2 个租户」），同数据（StarLight 客户 / 星河物流）、同主题（浅色）、同视口，布局与其余区域一致。补充的 filtered（匹配 1 / 2）与 empty（匹配 0 / 2 + 引导）截图与候选实际行为一致。
- 独立运行生成的 6 张截图（`qa-tenants-{1280,390}-{initial,filtered,empty}.png`）已用原生 Read 打开检查，页面实际状态与断言、与研发交付截图一致。

## 3. 固定回归与架构回执复核

| 回执 | 关键字段 | 结论 |
|---|---|---|
| 自动化回归（节点 tests，执行 6）`test-results/verification/20261214T233100Z-290605146/state.json` | `exit_code=0`、`gate_exit=0`、`source_unchanged=true`、`candidate_unchanged=true`；`working_tree_sha256=2eec6f954a624f5f334d820af00989648c979a1b9ddb6ea464f5d0689fe6d0ca`（与 code_review 输入一致）；选中 `core`（format-check/vet/build）、`node-lint`、`node-react-components`（35 files / 244 tests passed）、`browser-console-one-width`（390 公共旅程 passed）、`browser-focus-matched`（tenants 1280/390 94 checks passed）全部 exit 0 | 同版固定回归通过 |
| 代码/架构审查（节点 code_review，执行 7） | `exit_code=0`、`advisories=0`、`architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`unresolved=0`、`source_unchanged=true`、`tool_exit_codes.archcheck=0`、`base=f7019fe` | 无架构发现或回归；变更仅 `web/src` 前端文件，`architecture.json` 边界未变 |

## 4. 反例检查（断言是否真的能失败）

- 若计数缺失、文案错误、Y 使用错误集合（如被过滤后长度或硬编码）：`expectCount` 文本精确比对、角色受限 `1/2`/`2/2` 断言与浏览器 `匹配 X / Y 个租户` 精确断言会失败（研发改前组件测试 7 failed、基线浏览器 before 退出码 2 已证明可捕捉）。
- 若 X 与过滤后列表行数不一致：浏览器旅程 `expectFiltered` 逐行比对预期名称并断言 X 等于匹配行数；组件测试对每个关键词同时断言 `tenantNames()` 与计数。
- 若无匹配清空引导/清除按钮，或清除/空白未恢复 Y/Y：对应文案、按钮可用性、列表与计数断言会失败。
- 若无可见租户仍渲染计数或搜索区：组件测试断言 `queryByRole('search')` 与计数文本均为 null。
- 若搜索触发请求或影响选择/成员/邀请/顺序/行操作：`apiCalls` 快照比对、`#tenant` 值、区域文本快照、行操作归属断言会失败。
- 若 390 下计数被截断/溢出或引入横向滚动：`countReadable` 的 boundingBox、scrollWidth/clientWidth、`documentElement.scrollWidth <= innerWidth` 断言会失败。
- 计数按 `visibleTenants.length`（过滤后总数）展示，不取 `DataTable` 每 25 行分组当前页行数；这与「匹配数量」语义及设计文档一致，并非缺口。

## 5. 未验/限制与结论

- 未验项：无。浏览器旅程未单独构造「零可见租户」服务场景，该分支由离线组件测试覆盖（设计已明确）；本轮无需重建基线版本，研发改前证据已复核。
- 结论：AC-1、AC-2、AC-3 均通过独立实测与同版回执复核，可交人工确认 / 合并。
