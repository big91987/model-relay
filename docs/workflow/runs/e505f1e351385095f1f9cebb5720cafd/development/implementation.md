# 实现记录：让工作台的关闭详情按钮悬停反馈更清晰（Issue #130）

来源设计：docs/workflow/runs/e505f1e351385095f1f9cebb5720cafd/design.md
测试范围：快速

## 改动

1. `internal/relay/web/workspace.css`：在 `#refresh:hover` 之后新增唯一生产代码改动 `#detail-close:hover{background:#e7efff}`。id 作用域，优先级高于全局 `button:hover{#edf3fc}`，仅命中「关闭详情」按钮；移出后浏览器自动恢复白底。HTML/JS/Go 零改动，焦点描边、关闭逻辑、其他按钮样式不变。
2. `tests/browser/workspace.test.mjs`：按既有 logout/refresh 模式新增静态断言——新规则存在于无条件区、`#detail-close` 选择器仅出现一次、`button:hover{#edf3fc}` 与 `:focus-visible` 全局规则原样保留、`detail-close` 的 closeModal 接线不变。
3. `tests/browser/console.mjs`（console-real-go-ui 旅程）：在 service-check 详情抽屉打开阶段内（原 `service-check-dialog` 关闭点击之前）新增 `detail-close-style-${width}` 阶段——默认白底、hover 后 `rgb(231, 239, 255)`、`mouse.move(0,0)` 移出恢复白底，并按既有模式补 Tab+focus 的 `:focus-visible` 描边断言；之后沿用原「关闭详情」点击回归关闭行为。旅程按 width 循环，桌面（1280/1440）与 390px 均覆盖。

## 实际验证

- `node --test tests/browser/workspace.test.mjs`：43 通过 / 0 失败（含新增 detail-close 断言用例）。

## 待验项（交固定测试阶段）

- `make verify-quick`：Go 构建、go vet、go test 与真实浏览器 console-real-go-ui 旅程（本开发环境无法绑定所需端口，按项目规范交固定阶段）。
- 浏览器旅程失败时走已合入的 browser_recheck 宿主机返工入口。

## 架构

模块内单文件样式增量（console 模块），architecture.json 无需更新。
