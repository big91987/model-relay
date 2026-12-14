# 【产品功能】用量分析与调用日志支持快捷填写最近 1 小时 / 24 小时时间范围

运维人员在用量分析页和调用日志页排查近期费用时，需要手算 UTC 起止时间并分别填写两次；现在两页共用的筛选表单新增「最近 1 小时」「最近 24 小时」快捷项，点击即可按当前时刻填入合法的 UTC 起止时间，确认或手工调整后再点击「筛选」，避免跨午夜漏记和日期输错。

Closes #213

## 改了什么

- `web/src/shared/ui.tsx`：在共享 `FilterForm` 的截止时间输入框与「筛选」按钮之间加入 `role="group" aria-label="最近时间范围"` 快捷区，含 `type="button"` 的「最近 1 小时」「最近 24 小时」。每次点击只取一次当前时刻，按精确 `3600_000` / `86_400_000` ms 计算起点，统一格式化为 UTC 秒级 `YYYY-MM-DDTHH:mm:ssZ`，以函数式更新仅覆盖 `from`/`to` 草稿；不调用 `console.setFilters`，不触发查询或导出。
- `web/src/styles/app.css`：新增 `.filter-quick{display:flex;flex-wrap:wrap;gap:8px}`，快捷区随现有 `.filters` 换行，390px 下不产生横向滚动。
- 未改动 Go 后端、查询与导出接口、权限、`scope.ts`、导出地址或 `architecture.json`；沿用现有提交裁剪、已应用筛选、#208「清除筛选」和非法时间提示与恢复逻辑。
- 新增/扩展测试：`web/tests/filter-time-quick.test.tsx`（10 例，受控时钟）、`tests/browser/focus/usage.mjs`（新增）、`tests/browser/focus/records.mjs`（扩展，1280/390 真实服务旅程与截图）、`tests/browser/console.mjs`（三视口 `recent-range-${width}` stage）。

## 改动前后

截图均由项目浏览器工具在隔离临时目录的真实 Go 控制台（schema 13，SQLite，`provider=controlled_http_not_supplier`，非真实供应商）上生成，浅色「跟随系统」主题，视口 1280×900 / 390×900。测试数据：用量页租户「全部租户」、调用日志页租户 `Focus Records 1280` / `Focus Records 390`，两页均先填写其他草稿字段（`keep-draft-model`、`draft-keep`、`success`）再进入截图场景。基线版本为 main `f05c1d8d21a7384096c6d3630f41141a72e6300e`；候选版本为本次改动（候选控制台构建 JS `94ea508ccb65`，CSS `index-JB4KVcJb.css`）。

- `initial`：进入页面并填写其他草稿字段后、点击快捷项前；`after-click`：点击「最近 1 小时」后。

| 页面 | 视口 | 场景 | 改动前（基线 f05c1d8d） | 改动后（候选 94ea508ccb65） |
| --- | --- | --- | --- | --- |
| 用量分析 | 1280 | 填写其他草稿后（initial） | ![改动前 用量分析 1280 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-usage-1280-initial.png?raw=true) | ![改动后 用量分析 1280 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-usage-1280-initial.png?raw=true) |
| 用量分析 | 1280 | 点击「最近 1 小时」后（after-click） | ![改动前 用量分析 1280 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-usage-1280-after-click.png?raw=true) | ![改动后 用量分析 1280 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-usage-1280-after-click.png?raw=true) |
| 用量分析 | 390 | 填写其他草稿后（initial） | ![改动前 用量分析 390 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-usage-390-initial.png?raw=true) | ![改动后 用量分析 390 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-usage-390-initial.png?raw=true) |
| 用量分析 | 390 | 点击「最近 1 小时」后（after-click） | ![改动前 用量分析 390 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-usage-390-after-click.png?raw=true) | ![改动后 用量分析 390 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-usage-390-after-click.png?raw=true) |
| 调用日志 | 1280 | 填写其他草稿后（initial） | ![改动前 调用日志 1280 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-records-1280-initial.png?raw=true) | ![改动后 调用日志 1280 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-records-1280-initial.png?raw=true) |
| 调用日志 | 1280 | 点击「最近 1 小时」后（after-click） | ![改动前 调用日志 1280 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-records-1280-after-click.png?raw=true) | ![改动后 调用日志 1280 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-records-1280-after-click.png?raw=true) |
| 调用日志 | 390 | 填写其他草稿后（initial） | ![改动前 调用日志 390 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-records-390-initial.png?raw=true) | ![改动后 调用日志 390 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-records-390-initial.png?raw=true) |
| 调用日志 | 390 | 点击「最近 1 小时」后（after-click） | ![改动前 调用日志 390 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-records-390-after-click.png?raw=true) | ![改动后 调用日志 390 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-records-390-after-click.png?raw=true) |

基线两页仅有「筛选」按钮，无快捷项；候选在相同页面、视口、主题与操作场景下显示「最近 1 小时」「最近 24 小时」，点击后起止输入框写入同一 UTC 秒级格式且相差整小时，其他草稿字段保留，结果区仍保持未应用状态；390px 下按钮随表单换行且位于视口内，无横向溢出。

## 如何验证

### 用户可复现步骤

1. 启动控制台，进入「用量分析」或「调用日志」，保留已有筛选条件不填。
2. 点击「最近 1 小时」：起始/截止输入框填入 `YYYY-MM-DDTHH:mm:ssZ` 格式的 UTC 时间，截止为点击时刻，起点早 1 小时；其他条件（模型、Key、状态、Request ID，含首尾空白）不变，不发起查询，也不出现「清除筛选」。
3. 点击「最近 24 小时」：起止严格相差 24 小时，同样只填写草稿；再次点击快捷项会按当下重新计算。
4. 手工改写时间或其他条件后点击「筛选」，查询按裁剪后的实际输入执行；导出仍使用已应用范围，不包含未提交的快捷草稿。
5. 在起止时间输入 `not-a-time` 并筛选：结果区显示已有非法时间错误且表单可编辑；再次点击快捷项并筛选即可恢复。
6. 在调用日志应用筛选后，验证 #208「清除筛选」仍按已应用条件显示与生效，未被快捷草稿干扰。

### 实际执行结果

| 验证项 | 结果与原始回执 |
| --- | --- |
| 正式回归 `make verify-change`（节点 tests，执行 6，候选工作区，基线 `f05c1d8d`，`source_unchanged=true`/`candidate_unchanged=true`） | exit 0，回执目录 `test-results/verification/20261214T162751Z-3697983216`，五组全过：`core`（format-check/vet/build）、`node-frontend`（`node --test tests/browser/*.test.mjs`）、`node-react-components`（`make console-test`：34 文件 / 236 顶层用例通过）、`browser-console-quick`（三视口 390/1280/1440 `console-real-go-ui` 通过，`provider=controlled_http_not_supplier`）、`browser-focus-matched`（`records.mjs` 1280/390 各 35 checks，`usage.mjs` 1280/390 各 12 checks）。详见[固定回归回执摘要](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-8/evidence/verification-receipt-summary.txt)。 |
| 架构评审（节点 code_review，执行 7，incremental） | exit 0，`architecture_model_status=no_findings`，baseline findings 0 / regressions 0 / advisories 0 / unresolved 0，`archcheck` exit 0。详见[架构评审回执](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-8/evidence/architecture-review-receipt.txt)。 |
| 独立 QA 真实 Go 浏览器旅程（1280/390，同一会话，候选构建 `94ea508ccb65`，受控上游） | 每视口 81 checks 通过，覆盖 AC-1～AC-3：两页快捷项可见/可点/无遮挡/无横向滚动、UTC 秒级格式与精确 3600/86400 秒差值、保留含空白其他草稿、不触发查询/导出、手工改写裁剪提交、非法时间 400→可编辑→快捷填充恢复、导出仅用已应用范围、再次点击从当下重算、#208 清除筛选与草稿互不干扰。详见[独立 QA 报告](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-8/report.md) 与[独立验收回执](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-8/evidence/qa-independent-focus-receipt.txt)。 |
| 独立 QA 组件复跑与探针 | `filter-time-quick` + `records-clear-filters` + `usage-summary` 共 3 文件 / 25 顶层用例通过（其中 `filter-time-quick` 10 例）；独立组件探针 1 例通过，验证调用日志第 2 页点击快捷项保持 `page=2`、请求数不变，以及闰年 2 月末跨日 UTC 值。详见[组件复跑日志](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-8/evidence/vitest-quick-and-regression.log) 与[探针日志](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-8/evidence/vitest-qa-probe.log)。 |
| 独立 QA 复跑项目浏览器 `scope=focus`（候选构建 `94ea508ccb65`） | exit 0，records 1280/390 各 35 checks，usage 1280/390 各 12 checks。详见[浏览器复跑回执](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-8/evidence/browser-focus-receipt.txt)。 |
| 研发 16 张前后截图与 QA 独立截图 | 逐张核对基线/候选、视口、主题与场景一致；QA 独立截图已另存于 `qa/exec-8/evidence/`。 |

## 说明与限制

- **受控测试上游**：浏览器旅程使用隔离临时目录启动的真实 Go 控制台与受控 loopback 上游（`provider=controlled_http_not_supplier`），不代表真实供应商集成。
- **真实供应商调用未执行**：`real-*` post 组因 `private_config_absent` 为 `not_run`；本需求为控制台本地状态操作，不要求真实供应商调用。
- **跨年/月末瞬时**：真实浏览器无法拨动系统时钟，跨 UTC 午夜/月末/年末/闰年的精确性由受控时钟组件测试（`filter-time-quick` 与独立探针）覆盖，真实浏览器验证同一实现的实际请求与页面结果。
- **租户切换/登出重置**：未单独重建浏览器步骤，由未修改的 `scope.ts` 与同版回归 `app-scope` 6 用例覆盖；页面切换保留筛选已由独立浏览器实测。
- **非阻塞观察**：`tests/browser/console.mjs` 的 `console-real-go-ui` coverage 摘要字符串未追加 `recent-range` 字样；该 stage 在连续执行路径中且三视口固定回归通过，仅影响日志摘要可读性，不阻塞本需求。
- **待处理**：无功能或验收阻塞项；合并后按仓库常规流程交付。
