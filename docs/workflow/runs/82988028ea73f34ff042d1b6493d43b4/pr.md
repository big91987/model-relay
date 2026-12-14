# 【产品功能】调用日志一键清除已应用的筛选条件

排查请求后，使用者不再需要逐个删除公共模型、Key ID、终态、Request ID 和起止时间才能回到全部日志；在调用日志页点击一次「清除筛选」即可清空所有已应用条件并回到当前租户无筛选的第 1 页，筛选产生零结果或时间非法报错时也可以直接清除恢复。

Closes #208

## 改了什么

- `web/src/features/records.tsx`：新增文件内 `appliedFilters()`，以去除首尾空白后是否非空判定已应用条件，并同时供「清除筛选」按钮与零结果文案使用。存在已应用条件时在筛选栏渲染 `type="button"` 的「清除筛选」，点击执行 `c.setFilters({})`（清空筛选、页码归 1，租户与页面不变）；不存在时不渲染该按钮。程序化入口（Key「历史」、日志详情「在当前范围查看日志」、语音日志链接）写入的筛选同样视为已应用条件。
- `web/src/shared/ui.tsx`：`FilterForm` 增加可选 `children` 插槽，渲染在「筛选」按钮之后、表单容器内；不引入清除逻辑，用量分析页 `<FilterForm />` 的 DOM 与行为不变。
- 复用现有 `pageKey` 重挂载机制与 `filtersSet`：清除后输入框随重挂载清空，`usePageData` 以空筛选重新请求，旧非法时间错误不再残留；导出使用 `c.filters` 构造地址，清除后自动不带旧条件。未改后端、导出契约、样式或 `architecture.json`。
- 测试：新增 `web/tests/records-clear-filters.test.tsx`（7 个离线组件用例），扩展 `web/tests/usage-summary.test.tsx`、`tests/browser/focus/records.mjs`（1280/390 聚焦旅程）与 `tests/browser/console.mjs`（真实 Go 服务流程）。

## 如何验证

复现步骤（项目既有隔离真实 Go 控制台，`make browser-focus` / `go run ./tests/browser -focus tests/browser/focus/records.mjs`）：

1. 进入「调用日志」，确认无已应用条件时不显示「清除筛选」。
2. 应用一个或多个筛选（可包含 Request ID 未命中的零结果，或起始时间填 `not-a-time` 产生 400 报错），点击「清除筛选」。
3. 确认所有输入框清空、列表以无筛选条件重新加载（`page=1`）、零结果文案或旧错误消失、当前租户不变、导出不再携带旧筛选参数。
4. 在 1280 与 390 视口重复，确认按钮可见可点、页面无横向滚动；在用量分析页确认不出现「清除筛选」且原有筛选与报错恢复不变。

实际执行结果（同一候选，基线 `6613e6c`，前端构建清单 `307e250ebc7b`）：

- 自动化回归节点固定回归 `make verify-change`：回执 `test-results/verification/20261214T160524Z-1358975214`，`exit 0`、`GATE_END exit=0`、`source_unchanged=true`。`format-check`/`vet`/`build`、`node-frontend`、`node-lint` 通过；`make console-test`（`tsc --noEmit` + vitest）33 个测试文件 226 个用例全部通过；真实 Go 控制台 `browser-console-quick` 在 1280/1440/390 全部 `passed`（受控上游 `controlled_http_not_supplier`，非真实供应商）；聚焦旅程 1280/390 各 24 项断言通过。
- 独立 QA 实测：定向 vitest 6 个文件 34 个用例通过（含新增 7 个清除用例）；项目浏览器工具 `scope=focus` 1280/390 各 24 checks、1 shot、`result=passed`；`scope=1280` 真实 Go 完整 console 旅程（含零结果清除、非法时间清除、清除后导出无旧参数且租户保持、行恢复、无横向溢出）`passed`；`scope=before` 在基线 `6613e6c` 退出码 2，1280/390 均失败于「已应用筛选后出现清除筛选」，确认新旅程能捕捉原缺失行为。
- 代码审查回执（执行 7）：`exit 0`，`advisories=0`、`regressions=0`、`unresolved=0`、`archcheck=0`、`architecture_model_status=no_findings`、`source_unchanged=true`。

详见 [需求](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/requirements.md)、[设计](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/design.md)、[实现与 AC 映射](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/development/implementation.md)、[独立验收报告](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/report.md)、[固定回归回执摘要](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/verification-receipt-summary.txt)、[定向 vitest 日志](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/vitest-records-usage.log)、[聚焦浏览器回执](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/browser-focus-receipt.txt)、[真实 Go 1280 回执](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/browser-console-1280-receipt.txt)、[基线 before 回执](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/qa/exec-8/evidence/browser-before-receipt.txt)。

### 改动前后

同一场景（调用日志页以 Request ID `missing-request-id` 筛选得到零结果）、同一测试数据与操作时刻；主题为跟随系统（浅色），版本与视口如下。改动前基线 `6613e6c`，改动后候选构建清单 `307e250ebc7b`；截图经独立 QA 逐张打开核对并与 QA 独立截图对照一致。

| 场景 / 测试数据 | 视口 | 主题 | 改动前（`6613e6c`） | 改动后（`307e250ebc7b`） |
| --- | --- | --- | --- | --- |
| 零结果筛选，租户 `Focus Records 1280`，Request ID `missing-request-id` | 1280 | 跟随系统（浅色） | ![改动前 1280](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/development/evidence/before-records-clear-1280.png?raw=true) | ![改动后 1280](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/development/evidence/after-records-clear-1280.png?raw=true) |
| 零结果筛选，租户 `Focus Records 390`，Request ID `missing-request-id` | 390 | 跟随系统（浅色） | ![改动前 390](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/development/evidence/before-records-clear-390.png?raw=true) | ![改动后 390](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/development/evidence/after-records-clear-390.png?raw=true) |
| 零结果筛选，租户 `Team 1280`（真实 Go 服务补充证据，仅改动后） | 1280 | 跟随系统（浅色） | — | ![真实 Go 零结果清除 1280](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/development/evidence/after-records-zero-result-1280.png?raw=true) |
| 起始时间 `not-a-time` 报错，租户 `Team 390`（真实 Go 服务补充证据，仅改动后） | 390 | 跟随系统（浅色） | — | ![真实 Go 非法时间清除 390](https://github.com/big91987/model-relay/blob/workflow/82988028ea73f34ff042d1b6493d43b4/docs/workflow/runs/82988028ea73f34ff042d1b6493d43b4/development/evidence/after-records-invalid-time-390.png?raw=true) |

差异：基线筛选栏在「筛选」后没有操作；候选新增「清除筛选」，1280 与 390 均自然换行不产生横向滚动，非法时间报错时按钮位于结果区错误块之外，其余布局与零结果文案未变。

## 说明与限制

- 清除前位于第 2 页时回到第 1 页由离线组件用例（真实 App、reducer 与重挂载）验证；真实 Go 浏览器旅程验证筛选后第 1 页清除请求 `page=1`。截止时间非法未单独造例，与起始时间共用同一 `from`/`to` 查询与报错路径。语音「在调用日志核对」入口由既有组件测试证明与已实测 Key 历史使用相同 `setFilters` + 导航路径。
- 1440/390 完整 console 旅程与真实供应商私有组（`real-*-private`，`private_config_absent`）未由 QA 单独重跑，前者由同候选固定回归回执覆盖，后者本项不要求且未执行；所有浏览器验证使用隔离控制台与受控 HTTP 上游，不是真实供应商集成证据。
- 本 PR 为草稿，待人工确认与合并；尚未执行发布或生产部署。
