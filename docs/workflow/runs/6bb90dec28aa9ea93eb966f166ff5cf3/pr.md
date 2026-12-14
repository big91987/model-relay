# 【产品功能】搜索租户时显示匹配数量和当前可见总数

管理员在「租户与成员」页按名称搜索时，过去只能看到过滤后的行，名称相近的租户较多时需要滚动确认是否找全。现在名称搜索区会同步显示「匹配 X / Y 个租户」：X 与当前过滤后的列表行数一致，Y 只统计本次已加载、当前账号可见的租户总数；无匹配、清除搜索、纯空白与清空输入时计数同步更新，且不产生额外请求。

本 PR 延续 #212 的租户名称搜索，范围限于「租户与成员」页名称搜索区及直接相关的回归，沿用当前列表与可见性规则。

Closes #219

## 改了什么

- `web/src/features/tenants.tsx`：在现有 `role="search"` 的名称搜索区内、清除按钮之后新增非交互文本「匹配 X / Y 个租户」。X 取当前快照的过滤结果 `visibleTenants.length`，Y 取本次加载的可见租户 `tenants.length`，与列表行同源同步；不新增状态、请求或副作用。保留 `tenants.length > 0` 门控，无可见租户时不显示搜索区与计数，沿用原空状态；搜索输入框与清除按钮的可访问名称、选择与成员/邀请逻辑、行操作及排序均未改动。
- `web/src/styles/app.css`：新增 `.tenant-search-count` 局部样式（不收缩、不换行、主题弱化色、13px）。复用现有搜索区 flex-wrap，390px 下计数自然换到下一行、数字完整可读且不引入页面横向滚动。
- 测试：`web/tests/tenants.test.tsx` 扩充至 8 个用例，覆盖初始、英文/中文/部分匹配、无匹配 `0/Y`、清除/空白/清空恢复 `Y/Y`、无可见租户无计数、角色受限列表只统计可见租户、搜索控件可访问名称与成员表通用搜索隔离；`tests/browser/focus/tenants.mjs` 真实 Go 服务聚焦旅程在 1280 与 390 各 94 项检查，覆盖计数与过滤行数同步、无额外 API 请求、选择/成员/邀请/顺序/行操作不变、窄屏计数可读且无横向滚动。
- 未改后端、接口、可见性、共享组件、持久化或 `architecture.json`。

## 如何验证

复现步骤（隔离真实 Go 服务控制台，`make browser-focus` / `go run ./tests/browser -focus tests/browser/focus/tenants.mjs`）：

1. 进入「租户与成员」，确认存在至少两个当前账号可见的租户；初始搜索区显示「匹配 Y / Y 个租户」。
2. 输入名称关键词（含英文大小写、首尾空白与中文部分匹配），确认 X 等于过滤后实际行数、Y 保持已加载可见总数，列表顺序与行操作不变，且无新增 `/admin/api/` 请求。
3. 输入无匹配关键词，确认显示「匹配 0 / Y 个租户」并保留空结果引导与可用「清除搜索」；点击清除、清空输入或仅输入空格后恢复「匹配 Y / Y 个租户」与完整列表，当前租户、成员表与邀请记录不变。
4. 在 1280 与 390 视口重复，确认计数完整可读、无截断、页面无横向滚动。
5. 无可见租户分支：离线组件测试验证不渲染搜索区与计数，沿用「当前范围暂无数据」（浏览器旅程无独立零租户夹具）。

实际执行结果（基线 `f7019fedfdb68d234af2096a6362f1d311d81e76`，候选工作树哈希 `2eec6f954a624f5f334d820af00989648c979a1b9ddb6ea464f5d0689fe6d0ca`，前端构建清单 `a16fa6fd5806`）：

- 自动化回归节点固定回归 `make verify-change`：回执 `test-results/verification/20261214T233100Z-290605146`，`exit 0`、`source_unchanged=true`。`core`（format-check、vet、build）、`node-lint`、`node-react-components`（`make console-test`，35 个测试文件 / 244 个顶层用例全部通过）、`browser-console-one-width`（390 公共控制台旅程 `passed`，受控 HTTP 上游 `controlled_http_not_supplier`，非真实供应商）、`browser-focus-matched`（`tests/browser/focus/tenants.mjs` 1280/390 各 94 项检查、3 张截图，`result=passed`）全部通过。
- 独立 QA 实测：定向 `vitest web/tests/tenants.test.tsx` 8 个用例通过；项目浏览器工具 `scope=focus` 退出码 0，1280/390 各 94 项检查通过；独立生成的 6 张截图已原生打开核对，与研发交付一致。详见[独立验收报告](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/qa/round-8/report.md)与[独立检查日志](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/qa/round-8/evidence/independent-checks.log)。
- 代码/架构审查回执（执行 7）：`exit 0`、`advisories=0`、`architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`unresolved=0`、`source_unchanged=true`、`archcheck exit 0`。
- 改前反例：实现前运行定向组件测试为 `7 failed | 1 passed (8)`（均因搜索区缺少计数）；基线浏览器 `scope=before` 退出码 2（预期失败于初始计数断言），确认新增断言可捕捉原缺失行为。

详见[需求](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/requirements.md)、[设计](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/design.md)、[实现与 AC 映射](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/development/implementation.md)。

### 改动前后

同一场景（「租户与成员」页，隔离真实 Go 服务与临时数据，新建并选中 `StarLight 客户 <视口>`、另一可见租户 `星河物流 <视口>`，保留一条待接受邀请记录；浅色主题，高度 900，搜索前滚动到顶部）。版本：改动前基线 `f7019fe`（无计数），改动后候选前端清单 `a16fa6fd5806`；截图为研发交付并经独立 QA 核对。

| 场景 / 测试数据 | 视口 | 主题 | 改动前（`f7019fe`） | 改动后（`a16fa6fd5806`） |
| --- | --- | --- | --- | --- |
| 初始，2 个可见租户，无关键词 | 1280 | 跟随系统（浅色） | ![改动前 1280](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/development/evidence/before-tenant-search-1280.png?raw=true) | ![改动后 1280](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/development/evidence/after-tenant-search-1280.png?raw=true) |
| 初始，2 个可见租户，无关键词 | 390 | 跟随系统（浅色） | ![改动前 390](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/development/evidence/before-tenant-search-390.png?raw=true) | ![改动后 390](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/development/evidence/after-tenant-search-390.png?raw=true) |
| 筛选「星河」，显示「匹配 1 / 2 个租户」（仅改动后补充证据） | 1280 | 跟随系统（浅色） | — | ![筛选 1280](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/development/evidence/after-tenant-search-filtered-1280.png?raw=true) |
| 筛选「星河」，显示「匹配 1 / 2 个租户」（仅改动后补充证据） | 390 | 跟随系统（浅色） | — | ![筛选 390](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/development/evidence/after-tenant-search-filtered-390.png?raw=true) |
| 无匹配 `no-such-tenant-name`，显示「匹配 0 / 2 个租户」与空结果引导（仅改动后补充证据） | 1280 | 跟随系统（浅色） | — | ![无匹配 1280](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/development/evidence/after-tenant-search-empty-1280.png?raw=true) |
| 无匹配 `no-such-tenant-name`，显示「匹配 0 / 2 个租户」与空结果引导（仅改动后补充证据） | 390 | 跟随系统（浅色） | — | ![无匹配 390](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/development/evidence/after-tenant-search-empty-390.png?raw=true) |

差异：改动前搜索区只有输入框与「清除搜索」按钮；改动后在按钮后显示「匹配 X / Y 个租户」，1280 下与搜索控件同排，390 下自然换行并完整显示，无截断、无页面横向滚动，其余区域与数据未变。

独立 QA 另存的同候选截图（真实 Go 服务）：

| 场景 | 截图 |
| --- | --- |
| 初始，1280（匹配 2 / 2） | ![QA 初始 1280](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/qa/round-8/evidence/qa-tenants-1280-initial.png?raw=true) |
| 筛选，1280（匹配 1 / 2） | ![QA 筛选 1280](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/qa/round-8/evidence/qa-tenants-1280-filtered.png?raw=true) |
| 无匹配，1280（匹配 0 / 2） | ![QA 无匹配 1280](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/qa/round-8/evidence/qa-tenants-1280-empty.png?raw=true) |
| 初始，390（匹配 2 / 2） | ![QA 初始 390](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/qa/round-8/evidence/qa-tenants-390-initial.png?raw=true) |
| 筛选，390（匹配 1 / 2） | ![QA 筛选 390](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/qa/round-8/evidence/qa-tenants-390-filtered.png?raw=true) |
| 无匹配，390（匹配 0 / 2） | ![QA 无匹配 390](https://github.com/big91987/model-relay/blob/workflow/6bb90dec28aa9ea93eb966f166ff5cf3/docs/workflow/runs/6bb90dec28aa9ea93eb966f166ff5cf3/qa/round-8/evidence/qa-tenants-390-empty.png?raw=true) |

## 说明与限制

- 无可见租户分支未在浏览器旅程中单独构造服务夹具，由离线组件测试覆盖（与设计一致）：`tenants=[]` 时断言无 `role="search"`、无计数文本并保留「当前范围暂无数据」；该门控由 `tenants.length > 0` 直接保证。
- 计数 X 为过滤后租户总数，不是 `DataTable` 每 25 行分组当前页行数；分组、排序与行操作行为未改。
- 浏览器验证使用隔离真实 Go 控制台与受控 HTTP 上游（`controlled_http_not_supplier`），仅用于非供应商控制台旅程，不构成真实供应商集成证据；本功能不调用上游。私有真实供应商组（`real-*-private`）因缺少私有配置未运行，本任务不要求，无可执行项。
- 固定回归与架构审查回执由本 Run 宿主节点执行，不是 GitHub CI；独立 QA 已复核同版回执与截图。未验项：无。待人工确认与合并。
