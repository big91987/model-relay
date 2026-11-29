# 设计方案：工作台侧栏当前页竖线标记（Issue #124）

来源：docs/workflow/runs/7df01c6a938d23c200a14067339955fa/requirements.md
测试范围：快速
变更性质：CSS-only 局部改动，不涉及接口、权限、数据或架构边界。

## 改动位置

唯一改动文件：`internal/relay/web/workspace.css`（单行压缩格式，改动为在现有规则内/后追加声明）。

1. 在现有 `nav button{border:0;text-align:left;color:#5b6b83;padding:10px 16px}` 规则中追加 `position:relative`（仅建立定位上下文，不参与布局计算，不改变任何渲染尺寸）。
2. 在现有 `nav button[aria-current=page]{background:#eaf0fb;color:#315ea8;font-weight:650}` 规则后追加一条规则：

```css
nav button[aria-current=page]::before{content:"";position:absolute;left:0;top:8px;bottom:8px;width:3px;border-radius:2px;background:var(--blue)}
```

## 关键行为

- 竖线用当前页按钮的 `::before` 伪元素实现：宽 3px、上下各留 8px（按钮高约 41px，竖线可视高度约 25px）、颜色 `var(--blue)`（`#3e67b2`，现有蓝色系主色，在 `#eaf0fb` 当前页背景上对比清楚），2px 圆角与整体圆角语言一致。
- 唯一性由现有语义保证：`navigate()`（`internal/relay/web/workspace.js:276`）已对所有导航按钮统一设置 `aria-current` 为 `page` 或 `false`；属性选择器 `[aria-current=page]` 精确匹配，非当前页不命中，同一时刻只有一个 `page`。切换页面即移动标记，零 JS 改动。
- 布局稳定：伪元素绝对定位脱离文档流；导航项的宽度、`padding:10px 16px`、文字位置均不变；未使用 border 或 inset box-shadow，不存在盒模型补偿问题。其他菜单项样式一行未动。
- 无障碍与焦点不变：`aria-current` 语义沿用原实现；全局 `:focus-visible{outline:3px solid #8caeee;outline-offset:3px}` 未被覆盖，伪元素不影响 outline 绘制。
- 桌面与窄屏共用同一规则，不含媒体查询；390px 下侧栏经 `#nav-toggle` 加 `.open` 打开后，同一竖线随当前页项渲染。
- 失败处理：纯样式改动无运行期失败路径；选择器误写（如误用 `[aria-current]` 不带值，会命中所有按钮）会被验收条件 1/3 的浏览器断言直接发现。

## 验收条件（引用 requirements.md，未作变更）

1. 桌面工作台中，当前页菜单项左侧有清楚可见的蓝色系竖线，其余菜单项无该标记。
2. 390px 窄屏通过「菜单」按钮打开侧栏后，同一标记同样清楚可见。
3. 切换至另一页后，标记仅出现在新当前页；导航项宽度、文字位置和键盘焦点描边保持稳定，现有背景色等状态与路由行为不变。
4. 用真实浏览器（含 390px 窄屏）针对上述行为补验或复用已有断言，证据交独立 QA。
5. 研发完成相关局部检查，自动化回归执行所选的快速套件；保留标准审查、独立 QA 及正式 PR 流程。

## 设计引入的验证风险（实现级追踪交研发）

- 伪元素断言方式：用 `getComputedStyle(btn,'::before')` 断言当前页项的 `backgroundColor` 为 `rgb(62, 103, 178)`（`#3e67b2`）、`width` 为 `3px`；对非当前页项断言其 `::before` 的 `content` 为 `none`（无伪元素即无竖线），不要断言 `backgroundColor`（无伪元素时返回值无意义）。
- 切换移动断言：点击另一导航项后，断言新当前页 `::before` 出现、旧当前页 `::before` 消失，覆盖「标记随切换移动」。
- 布局稳定断言：切换前后读取导航项的 `offsetWidth` 与文字基线位置（或 `getBoundingClientRect().x`），断言不变；对当前页项触发键盘焦点，断言 `:focus-visible` outline 仍渲染。
- 双视口覆盖：桌面（如 1440px）与 390px 均执行上述断言；390px 下先点击「菜单」打开侧栏再断言，可复用 `tests/browser/journeys.mjs:55-57` 的窄屏开菜单导航 helper。
- 编辑注意：`workspace.css` 为单行压缩文件，追加声明时保持压缩风格，不要重排无关规则，避免无关 diff 干扰审查。

## 架构影响

architecture.json 无需更新：改动全部落在 `internal/relay/web/**`（relay 模块的 web 资源）内部，不新增依赖、不跨越模块边界，`make architecture-check` 行为不变。
