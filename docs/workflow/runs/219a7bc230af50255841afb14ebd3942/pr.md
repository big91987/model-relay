# 【产品功能】在用量分析和调用日志快速填写最近一小时或一天的时间范围

运维人员在用量分析页和调用日志页排查近期费用时，需要手算 UTC 起止时间并分别填写两次，容易输错日期或漏掉跨午夜的记录；现在两页共用的筛选表单新增「最近 1 小时」「最近 24 小时」快捷项，点击即可按当下填入合法的 UTC 起止时间，手工调整后再点「筛选」提交，导出仍使用已应用范围。

Closes #213

## 改了什么

- `web/src/shared/ui.tsx`：在共享 `FilterForm` 的截止时间输入框与「筛选」按钮之间加入 `role="group" aria-label="最近时间范围"` 快捷区，含 `type="button"` 的「最近 1 小时」「最近 24 小时」。每次点击只取一次当前时刻，按精确 3600 / 86400 秒计算起点，统一格式化为 UTC 秒级 `YYYY-MM-DDTHH:mm:ssZ`，以函数式更新仅覆盖 `from`/`to` 草稿；不调用 `console.setFilters`，不触发查询或导出，模型、Key、状态、Request ID 等其他条件保持不变。
- `web/src/styles/app.css`：新增 `.filter-quick{display:flex;flex-wrap:wrap;gap:8px}`，快捷区随现有 `.filters` 换行，390px 下不产生横向溢出。已在功能提交 `51dfb9d` 上整合主干 `485efbd`（#216 租户名称搜索），解决唯一冲突 `web/src/styles/app.css`，两侧 `.filter-quick` 与 `.tenant-search` 规则均完整保留，未改动 #216 文件。
- 未改动 Go 后端、查询与导出接口、权限、`scope.ts`、导出地址或 `architecture.json`；沿用现有提交裁剪、已应用筛选、#208「清除筛选」和非法时间提示与恢复逻辑。
- 新增/扩展测试：`web/tests/filter-time-quick.test.tsx`（10 例，受控时钟）、`tests/browser/focus/usage.mjs`（新增）、`tests/browser/focus/records.mjs`（扩展）、`tests/browser/console.mjs`（三视口 `recent-range-${width}` stage）。

## 改动前后

截图均由项目浏览器工具在隔离临时目录的真实 Go 控制台（schema 13，SQLite，`provider=controlled_http_not_supplier`，受控测试上游，非真实供应商）上生成，浅色「跟随系统」主题，视口 1280×900 / 390×900。测试数据：用量页租户「全部租户」、调用日志页租户 `Focus Records 1280` / `Focus Records 390`；两页均先填写其他草稿字段（`keep-draft-model`、`draft-keep`、`success`）再进入截图场景。改动前基线版本为 `f05c1d8d`（main，含 #208）；改动后候选版本为整合主干 `485efbd`（#216）后的工作区构建，控制台 JS `0594579b7414`。

- `initial`：进入页面并填写其他草稿字段后、点击快捷项前；`after-click`：点击「最近 1 小时」后。

| 页面 | 视口 | 场景 | 改动前（基线 f05c1d8d） | 改动后（候选 0594579b7414） |
| --- | --- | --- | --- | --- |
| 用量分析 | 1280 | 填写其他草稿后（initial） | ![改动前 用量分析 1280 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-usage-1280-initial.png?raw=true) | ![改动后 用量分析 1280 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-usage-1280-initial.png?raw=true) |
| 用量分析 | 1280 | 点击「最近 1 小时」后（after-click） | ![改动前 用量分析 1280 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-usage-1280-after-click.png?raw=true) | ![改动后 用量分析 1280 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-usage-1280-after-click.png?raw=true) |
| 用量分析 | 390 | 填写其他草稿后（initial） | ![改动前 用量分析 390 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-usage-390-initial.png?raw=true) | ![改动后 用量分析 390 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-usage-390-initial.png?raw=true) |
| 用量分析 | 390 | 点击「最近 1 小时」后（after-click） | ![改动前 用量分析 390 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-usage-390-after-click.png?raw=true) | ![改动后 用量分析 390 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-usage-390-after-click.png?raw=true) |
| 调用日志 | 1280 | 填写其他草稿后（initial） | ![改动前 调用日志 1280 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-records-1280-initial.png?raw=true) | ![改动后 调用日志 1280 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-records-1280-initial.png?raw=true) |
| 调用日志 | 1280 | 点击「最近 1 小时」后（after-click） | ![改动前 调用日志 1280 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-records-1280-after-click.png?raw=true) | ![改动后 调用日志 1280 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-records-1280-after-click.png?raw=true) |
| 调用日志 | 390 | 填写其他草稿后（initial） | ![改动前 调用日志 390 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-records-390-initial.png?raw=true) | ![改动后 调用日志 390 initial](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-records-390-initial.png?raw=true) |
| 调用日志 | 390 | 点击「最近 1 小时」后（after-click） | ![改动前 调用日志 390 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/before-records-390-after-click.png?raw=true) | ![改动后 调用日志 390 after-click](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/development/evidence/after-records-390-after-click.png?raw=true) |

基线两页仅有「筛选」按钮，无快捷项；候选在相同页面、视口、主题与操作场景下显示「最近 1 小时」「最近 24 小时」，点击后起止输入框写入同一 UTC 秒级格式且相差整小时，其他草稿字段保留，结果区仍保持未应用状态；390px 下按钮随表单换行且位于视口内，无横向溢出。研发 16 张前后截图已逐张核对，与版本、视口、主题和场景相符；独立 QA 的 6 张独立实测截图与研发截图页面结构、字段、格式和状态一致。

## 如何验证

### 用户可复现步骤

1. 启动控制台，进入「用量分析」或「调用日志」，保留已有筛选条件不填。
2. 点击「最近 1 小时」：起始/截止输入框填入 `YYYY-MM-DDTHH:mm:ssZ` 格式的 UTC 时间，截止为点击时刻，起点早 1 小时；模型、Key、状态、Request ID 等其他条件（含首尾空白）不变，不发起查询，也不出现「清除筛选」。
3. 点击「最近 24 小时」：起止严格相差 24 小时，同样只填写草稿；再次点击快捷项会按当下重新计算。
4. 手工改写时间或其他条件后点击「筛选」，查询按裁剪后的实际输入执行；导出仍使用已应用范围，不包含未提交的快捷草稿。
5. 在起止时间输入 `not-a-time` 并筛选：结果区显示已有非法时间错误且表单可编辑；再次点击快捷项并筛选即可恢复。
6. 在调用日志应用筛选后，验证 #208「清除筛选」仍按已应用条件显示与生效，未被快捷草稿干扰；切页保留已应用筛选。

### 实际执行结果

| 验证项 | 结果与回执 |
| --- | --- |
| 同版固定回归 `make verify-change`（节点 tests，执行 21，整合候选，baseline `485efbd`，`source_unchanged=true` / `candidate_unchanged=true`；回执 `test-results/verification/20261214T164235Z-3979595324`） | exit 0，五组全部通过：`core`（format-check / vet / build）、`node-frontend`（`node --test tests/browser/*.test.mjs`）、`node-react-components`（`make console-test`：35 文件 / 243 顶层用例通过）、`browser-console-quick`（三视口 1280/1440/390 `console-real-go-ui` 通过，含 `recent-range-${width}` stage，`provider=controlled_http_not_supplier`）、`browser-focus-matched`（`records.mjs` 1280/390 各 35 checks，`usage.mjs` 1280/390 各 12 checks）。详见[固定回归回执摘要](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-23/evidence/verification-receipt-summary.txt)。 |
| 独立 QA 真实 Go 浏览器旅程（执行 23，项目浏览器工具 `scope=focus`，host-only，候选构建 `0594579b7414`，1280/390 各一轮，每旅程独立临时服务与数据库） | exit 0：独立旅程 `qa213.mjs` 每视口 81 checks 通过，覆盖 AC-1～AC-3 全链路（两页快捷项可见可点无遮挡、UTC 秒级格式与精确 3600/86400 秒差值、保留含空白草稿、不触发查询/导出、手工改写裁剪提交、导出仅用已应用范围、重复点击从当下重算、非法时间 400→可编辑→快捷填充恢复、#208 清除筛选与草稿互不干扰、切页保留筛选）；补跑 `tenants.mjs` 1280/390 各 47 checks 通过，确认与 #216 租户名称搜索共存无回归。详见[独立验收报告](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-23/report.md) 与[独立实测回执](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-23/evidence/browser-focus-receipt.txt)。 |
| 独立 QA 组件测试复跑（当前候选） | `filter-time-quick`（10 例，受控时钟覆盖跨午夜/年末/闰年）、`tenants`、`records-clear-filters`、`usage-summary` 共 4 文件 / 32 顶层用例通过；`filter-time-quick` 在基线代码上为 10 failed，确认用例能捕捉原缺失。详见[组件复跑日志](https://github.com/big91987/model-relay/blob/workflow/219a7bc230af50255841afb14ebd3942/docs/workflow/runs/219a7bc230af50255841afb14ebd3942/qa/exec-23/evidence/vitest-quick-and-regression.log)。 |
| 架构与代码评审（节点 code_review，执行 22，incremental，base `485efbd`） | exit 0，`architecture_model_status=no_findings`，`model_called=true`，baseline findings 0 / regressions 0 / advisories 0 / unresolved 0，`archcheck` exit 0；独立 QA 复核 `make architecture-check` 为 `conformant`。 |
| 合并对账（独立 QA 执行 23） | `HEAD=51dfb9d` + 已解决合并 `MERGE_HEAD=485efbd`，无未合并路径，`git diff --check` exit 0；相对 `485efbd` 仅 6 个功能/测试文件（`ui.tsx`、`app.css`、`filter-time-quick.test.tsx`、`console.mjs`、`records.mjs`、`usage.mjs`），`.filter-quick` 与 `.tenant-search` 两侧样式规则均完整保留，#216 文件与 `architecture.json` 相对 `485efbd` 无差异。 |

## 说明与限制

- **合并与交付状态**：功能提交 `51dfb9d` 已在本地整合主干 `485efbd`（#216），唯一冲突 `web/src/styles/app.css` 已解决并经固定回归与独立 QA 复验；合并提交的提交、推送与 PR 更新由平台发布流程完成。全部 AC 已验证，无待处理的产品阻塞项。
- **受控测试上游**：浏览器旅程使用隔离临时目录启动的真实 Go 控制台与受控 loopback 上游（`provider=controlled_http_not_supplier`），不代表真实供应商集成。
- **真实供应商调用未执行**：`real-*` post 组因 `private_config_absent` 为 `not_run`；本需求为控制台本地状态操作，不要求真实供应商调用。
- **跨年/月末/闰年瞬时**：真实浏览器无法拨动系统时钟，跨 UTC 午夜/年末/闰年的精确性由受控时钟组件测试覆盖；真实浏览器验证同一实现的实际请求与页面结果。
- **租户切换/登出重置**：未单独重建浏览器步骤，由未修改的 `scope.ts` 与同版回归（含 `app-scope`）覆盖；切页保留筛选已由独立浏览器实测。
- **非阻塞观察**：`tests/browser/console.mjs` 的 `console-real-go-ui` coverage 摘要字符串未追加 `recent-range` 字样；该 stage 位于连续执行路径中且三视口固定回归通过，仅影响日志摘要可读性。
