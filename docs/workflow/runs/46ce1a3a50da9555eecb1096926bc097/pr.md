# 【产品修复】模型列表「已收藏」按钮增加悬停反馈

Close #136

用户在模型列表里把鼠标移到「已收藏」按钮上时，按钮因静态规则优先级更高而压制了通用 `button:hover`，视觉上毫无变化，看起来不像可点击的取消收藏控件。本 PR 为该按钮追加一条 pressed 作用域的悬停规则：鼠标移入时底色加深为 `#dde8f9`、边框加深为 `#a2b9e3`，移开后恢复，用户现在可以明确识别「已收藏」仍可点击。

## 改动

- `internal/relay/web/workspace.css`：仅追加一条规则 `.favorite-toggle[aria-pressed=true]:hover{background:#dde8f9;border-color:#a2b9e3}`（优先级 0-3-0，仅 hover 时覆盖 pressed 静态规则 0-2-0 的背景与边框）。悬停色沿用现有 pressed 蓝系同族加深，文字色 `#315ea8` 不变，未悬停时仍与白底「收藏」清晰区分。未触碰通用 `button:hover`、`:focus-visible`、`button:disabled` 及任何其他控件规则；未改任何 JavaScript。
- `tests/browser/workspace.test.mjs`：新增一条 CSS 断言单测，锁定悬停规则紧随静态规则、静态规则唯一、通用 hover 与焦点提示规则不变。
- `tests/browser/console.mjs`：真实服务旅程 `console-real-go-ui` 新增 `favorites-hover-{width}` 阶段，在 1280/1440 桌面视口硬断言悬停前 `rgb(234,240,251)` → 悬停中 `rgb(221,232,249)` + 边框 `rgb(162,185,227)` → 移开恢复，并断言 `focus()` 后 `:focus-visible` 提示（outline solid、背景仍为静态色）未被破坏。

## 验证结果（同版证据，HEAD `19eebbc7f4ed7a0b37819c7574e03fed162f5a8b`）

- 固定增量回归（tests 节点，执行 6）：`go run ./tests/verify -quick` 通过，回执 `test-results/verification/20261201T003909Z-2925158597`；工作台单测 295/295（含新增悬停用例）；`console-real-go-ui` 在 1280/1440/390 三视口均 `result:"passed"`（受控 HTTP 上游，非真实供应商）；门控 `exit=0`、`source_unchanged=true`，工作树证据哈希两次记录一致。
- 增量架构审查（code_review 节点，执行 7）：`archcheck` exit=0、`no_findings`，baseline/regressions/advisories/unresolved 均为 0，基线/送审同版无失配。
- 独立 QA（qa 节点，执行 8，报告 `docs/workflow/runs/46ce1a3a50da9555eecb1096926bc097/qa/report.md`）：三条验收条件全部 Pass，含 QA 本机重跑 `node --test tests/browser/workspace.test.mjs` 47/47 与逐行 CSS 核对；判定 **Go**。QA 本机未重跑 verify-quick（沙箱无法绑定端口），以同版固定阶段回执作等价替代；Host browser recheck 未触发（旅程一次通过）。
- 操作者确认（approval 节点，执行 9）：已核同版回归、架构审查与 QA 正式结果，确认交付。

## 待确认事项

- 无未决依赖。待平台核对待发布源码后创建 PR 并合入 main；合入动作由平台流水线完成，不代表本 PR 已合入。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
