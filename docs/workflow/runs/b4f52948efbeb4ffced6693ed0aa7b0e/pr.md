# 【产品功能】按租户名称快速找到可管理的租户

平台管理员此前在「租户与成员」页只能靠逐行查找或通用表格搜索定位客户，名称相近时容易误选，窄屏下尤其不便。现在租户列表上方提供按名称搜索：输入名称的一部分即可筛选已加载的可见租户，无匹配时可一键清除，且不会切换当前租户或影响成员表与权限。

## 改了什么

- `web/src/features/tenants.tsx`：在租户列表上方新增本地名称搜索工具栏（`role="search"`，输入框「按名称搜索租户」，按钮「清除搜索」）。关键词经 `trim().toLocaleLowerCase()` 归一化后只匹配租户名称，支持中文与英文大小写不敏感，保持服务端原始顺序；无匹配时显示专属空结果文案「没有名称匹配的租户，可修改关键词或清除搜索」，清除或纯空白恢复完整列表。复用 `DataTable` 既有的 `filtered` / `empty` 入口，未改动共享组件、行操作、成员/邀请表、`selectTenant` 或任何 API 调用。
- `web/src/styles/app.css`：追加 `.tenant-search` 弹性换行样式与输入框 `min-width:0`，保证 390px 窄屏不溢出、1280px 单行排列。
- `web/tests/tenants.test.tsx`（新增）：7 个离线组件用例，覆盖部分匹配、大小写/首尾空白/中文/纯空白、仅匹配名称、空结果与清除、原始顺序、已选租户与成员/邀请表不变、无额外请求、筛选后行操作绑定对应租户、非平台角色可见范围与权限不变。
- `tests/browser/focus/tenants.mjs`（新增）：真实 Go 隔离服务聚焦旅程（1280/390），创建 `StarLight 客户 <width>` 与 `星河物流 <width>` 两个测试租户并验证筛选、空结果、清除、行操作与成员/邀请区域不变、无新增 API 请求。

## 改动前后

同一场景：租户页已创建两个隔离测试租户，选中 `StarLight 客户 <width>` 并存在一条测试邀请；浅色主题（跟随系统），视口 1280×900 与 390×900。基线 `f05c1d8`，候选为本次工作区改动。

| 场景 | 1280 | 390 |
| --- | --- | --- |
| 改动前（基线 `f05c1d8`） | ![改动前 1280](https://github.com/big91987/model-relay/blob/workflow/b4f52948efbeb4ffced6693ed0aa7b0e/docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/development/evidence/tenants-search-before-1280.png?raw=true) | ![改动前 390](https://github.com/big91987/model-relay/blob/workflow/b4f52948efbeb4ffced6693ed0aa7b0e/docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/development/evidence/tenants-search-before-390.png?raw=true) |
| 改动后（初始搜索态） | ![改动后 1280](https://github.com/big91987/model-relay/blob/workflow/b4f52948efbeb4ffced6693ed0aa7b0e/docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/development/evidence/tenants-search-after-1280.png?raw=true) | ![改动后 390](https://github.com/big91987/model-relay/blob/workflow/b4f52948efbeb4ffced6693ed0aa7b0e/docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/development/evidence/tenants-search-after-390.png?raw=true) |
| 改动后（筛选「星河」） | ![筛选态 1280](https://github.com/big91987/model-relay/blob/workflow/b4f52948efbeb4ffced6693ed0aa7b0e/docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/development/evidence/tenants-search-filtered-1280.png?raw=true) | ![筛选态 390](https://github.com/big91987/model-relay/blob/workflow/b4f52948efbeb4ffced6693ed0aa7b0e/docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/development/evidence/tenants-search-filtered-390.png?raw=true) |
| 改动后（空结果） | ![空结果 1280](https://github.com/big91987/model-relay/blob/workflow/b4f52948efbeb4ffced6693ed0aa7b0e/docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/development/evidence/tenants-search-empty-1280.png?raw=true) | ![空结果 390](https://github.com/big91987/model-relay/blob/workflow/b4f52948efbeb4ffced6693ed0aa7b0e/docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/development/evidence/tenants-search-empty-390.png?raw=true) |

## 如何验证

1. 在隔离环境启动 Go 控制台（真实服务，勿连接真实租户数据），以平台管理员登录并进入「租户与成员」页。
2. 创建至少两个名称不同的测试租户（如 `StarLight 客户`、`星河物流`），选中其中一个并确认成员表/邀请记录有内容。
3. 在租户列表上方「按名称搜索租户」输入 `  STARLIGHT  ` 或 `星河`，应只剩匹配租户且顺序不变；点击筛选行「选择」仍切换到该租户。
4. 输入不存在的名称，应显示「没有名称匹配的租户，可修改关键词或清除搜索」；点击「清除搜索」或清空/仅输入空白，应恢复完整列表。
5. 全过程中顶部「当前租户」、成员表与邀请记录保持不变，无新增管理 API 请求；在 390px 窄屏下控件可见、可操作且页面无横向滚动。

实际执行结果：

- **固定回归回执（执行 6）** `test-results/verification/20261214T162646Z-2974253065`：`make verify-change` exit 0，`source_unchanged=true`，`outside_rules=[]`。包含 `core`（format-check / vet / build）、`node-lint`、`node-react-components`（tsc + 34 个测试文件、233 个顶层用例通过，其中 `tests/tenants.test.tsx` 7 个用例）、`browser-console-one-width`（390px 真实 Go 控制台旅程通过）、`browser-focus-matched`（1280 与 390 各 47 项检查、3 张截图通过）。
- **独立 QA（执行 8）实测**：项目浏览器工具 `scope=focus` exit 0，1280/390 各 47 checks passed；独立运行 `vitest tenants.test.tsx + table.test.tsx` 2 文件 10 用例通过；AC-1～AC-3 全部通过，无 P0～P3 缺陷。报告见 `docs/workflow/runs/b4f52948efbeb4ffced6693ed0aa7b0e/qa/exec-8/report.md`，QA 独立截图 `qa/exec-8/evidence/qa-focus-tenants-{initial,filtered,empty}-{1280,390}.png` 与研发截图逐张核对一致。
- **代码审查回执（执行 7）**：`architecture_model_status=no_findings`，`baseline_findings=0`，`regressions=0`，`advisories=0`，`archcheck` 退出 0，`source_unchanged=true`。
- 受控上游说明：浏览器验证使用隔离的真实 Go 服务与受控测试上游，不代表真实供应商集成；`real-*-private` 私有供应商组因无私有配置未运行，本项不涉及。

## 说明与限制

- 筛选后的行操作在真实浏览器旅程与组件用例中直接验证了「选择」；「应用Key」「预算详情」「模型授权」「暂停 / 恢复」沿用同一未改动的行对象与 handler（本次 diff 未触及行操作）。
- 成员行与角色不变、非平台角色可见范围由真实 App 离线组件用例与未改后端的静态复核覆盖；真实 Go 旅程使用平台管理员隔离租户。
- QA 未重跑完整 390px 控制台旅程，该项由同候选固定回归回执覆盖；QA 独立运行了聚焦旅程与组件测试。

Closes #212
