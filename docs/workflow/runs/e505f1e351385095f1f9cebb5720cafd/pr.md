# 【产品功能】工作台「关闭详情」按钮悬停底色增强为清晰浅蓝

管理工作台详情抽屉的「关闭详情」按钮此前只有全局通用悬停色（#edf3fc），对比过淡，用户难以确认自己正指向关闭按钮。本变更将悬停底色增强为工作台既有浅蓝系中更清晰的 #e7efff：鼠标移入即可明显看出底色变化，移出后恢复默认白底；键盘焦点描边、关闭行为及其他按钮样式全部不变。

关联 Issue：#130

## 改动

- `internal/relay/web/workspace.css`：在 `#refresh:hover` 之后新增单行规则 `#detail-close:hover{background:#e7efff}`。id 作用域优先级高于全局 `button:hover{#edf3fc}`，仅命中「关闭详情」按钮；鼠标移出后浏览器自动恢复默认白底，无需额外规则。
- `tests/browser/console.mjs`（console-real-go-ui 真实服务旅程）：在详情抽屉打开阶段新增 `detail-close-style-{width}` 断言——默认白底 → hover 后 `rgb(231,239,255)` → 鼠标移出恢复白底，并断言 Tab 聚焦后 `:focus-visible` 描边仍为 solid 且背景为白底；之后沿用原点击「关闭详情」步骤回归关闭行为。1280/1440/390 三档宽度均覆盖。
- `tests/browser/workspace.test.mjs`：按既有 logout/refresh 模式新增静态断言用例——新规则存在于无条件区且 `#detail-close` 选择器仅出现一次、全局 `button:hover` 与 `:focus-visible` 规则原样保留、`detail-close` 的 closeModal 接线不变。

生产代码改动仅一行 CSS；HTML/JS/Go 零改动，无架构边界变化（console 模块内样式增量）。

## 验证结果

- 快速回归（`make verify-quick`，tests 执行 6，回执 `test-results/verification/20261130T071237Z-804920742`，GATE_END exit=0）：format-check、go mod verify、go vet、quick-go-test（-race HTTP 集成）、go build、frontend-test（291 用例 0 失败）、browser-quick（console-editor-interruption / console-faults / console-real-go-ui × 1280/1440/390 全部 passed）均通过；门禁前后 working_tree_sha256 一致（`b1c5c2dc…`，171 文件），`source_unchanged=true`。node 套件含仅存在于候选树的 detail-close 用例，证明被测树即本候选。
- 浏览器旅程使用受控测试上游（controlled_http_not_supplier），非真实供应商——本变更为纯前端样式，不涉及供应商集成。
- 架构审查（执行 7）：基线输入一致、基线模型完整，`regressions=0`、`unresolved=0`；archcheck 退出码 1 仅对应 6 项既有基线发现，本候选未引入新架构发现。
- 独立 QA（执行 8–12，[qa/report.md](docs/workflow/runs/e505f1e351385095f1f9cebb5720cafd/qa/report.md)）：验收条件 1–6 全部 Pass，结论 **Go**；独立补验 `node --test tests/browser/workspace.test.mjs` 43 通过 0 失败（证据 qa/local-workspace-test.txt，执行 12 仅补正交付扩展名，内容逐字节一致），逐行核对候选 diff 与研发交接一致。
- 验收要点：悬停两态（白底→浅蓝→恢复）三档宽度实测通过；`:focus-visible` 描边断言保留；closeModal 接线与其他按钮样式零改动；390px 无新增横向滚动。

## 待确认事项

- 已获人工确认（approval 执行 9，路由 next），待合并本 PR。
- 已知边界（QA 已评估为等价覆盖，不阻塞）：「Enter 关闭」未在浏览器旅程单独按键回归，由 onclick 接线静态断言 + 原点击回归 + JS 零改动覆盖。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
