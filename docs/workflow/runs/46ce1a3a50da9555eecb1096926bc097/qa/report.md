# 独立验收报告：模型列表「已收藏」按钮悬停反馈（Issue #136）

- Run：`46ce1a3a50da9555eecb1096926bc097`，节点 qa，执行 8。
- 需求/设计：`docs/workflow/runs/46ce1a3a50da9555eecb1096926bc097/requirements.md`、`design.md`。
- 实现交接：`development/implementation.md`（执行 5）。
- 验收模式：增量短轮复验（纯 CSS 视觉修复，沿用同版增量回归证据 + QA 补验）。

## 1. 版本冻结

| 项 | 值 |
| --- | --- |
| 仓库分支 | `workflow/46ce1a3a50da9555eecb1096926bc097` |
| HEAD | `19eebbc7f4ed7a0b37819c7574e03fed162f5a8b`（与固定回归回执的 head 一致） |
| 未提交改动 | `internal/relay/web/workspace.css`、`tests/browser/console.mjs`、`tests/browser/workspace.test.mjs`（+22/-0，与设计/实现交接一致） |
| 固定测试输入哈希 | `abb5281a0edbaca5433911959efc79cd2a9957f29a8fd51dab61daba0063526f`（回执：mode=executed, scope=incremental） |
| 源码证据哈希 | `working_tree_sha256=1ee7e172713166f453958448d6084ced14d185196bc6737e7b5234dd826e4085`（回执两次记录一致，files=173） |
| 依赖 | go1.27.4；playwright 1.59.1；Google Chrome for Testing 147.0.7727.15 |
| 验收时间 | 2026-12-01 |

版本一致性：固定回归（执行 6）与架构审查（执行 7）回执的 base/head 均指向同一主干 `19eebbc7`，`source_unchanged=true`，未发现基线失配。

## 2. 验收清单与结果

| # | 验收项（来源：验收条件） | 证据类型 | 结果 |
| --- | --- | --- | --- |
| AC1 | 桌面模型列表未悬停的「已收藏」仍与「收藏」区分；hover 出现可辨样式变化，移开恢复 | UI-E2E（真实 Go 服务 + 真实 Chromium，console-real-go-ui 新增 `favorites-hover-{width}` 阶段，1280/1440 两桌面视口） | Pass |
| AC2 | 键盘焦点提示、收藏/取消收藏行为保留；未收藏按钮及其他控件样式不变 | UI-E2E（旅程内 focus 断言 `:focus-visible=true`、outline solid、背景仍为静态色）+ 静态审查（CSS 仅追加一条 hover 规则）+ 单元（收藏模块状态/失败不落库用例） | Pass |
| AC3 | QA 用同版增量回归证据核对并补验缺口的本需求证据 | 回执核对（执行 6/7 同版）+ QA 本机重跑 `node --test tests/browser/workspace.test.mjs` | Pass |
| 窄屏 | 390px 无样式回归、无新增横向滚动；hover 断言同规则在 390 视口亦执行 | UI-E2E（console-real-go-ui width=390 result=passed） | Pass |

### AC1 细节（同版证据，执行 6 回执）

- `BROWSER_PHASE name=console state=end ... ok=true`，`GATE_END exit=0`，`CLEAN_END gate_exit=0 source_unchanged=true`。
- console-real-go-ui 在 1280/1440/390 三视口均 `result:"passed"`；该旅程在 `favorites-inflight` 之后硬断言：静态 `rgb(234, 240, 251)` → hover `rgb(221, 232, 249)` + 边框 `rgb(162, 185, 227)` → 移开恢复 `rgb(234, 240, 251)`。断言为硬失败语义，旅程通过即证明三个视口悬停前/中/后样式均符合。
- 色值核对（QA 静态审查 `internal/relay/web/workspace.css:11-12`）：静态 `#eaf0fb`=rgb(234,240,251)，hover `#dde8f9`=rgb(221,232,249)、边框 `#a2b9e3`=rgb(162,185,227)，与旅程断言一致；文字色 `#315ea8` 不被 hover 规则覆盖，未悬停时与白底「收藏」清晰区分。

### AC2 细节

- CSS diff 仅追加一条规则 `.favorite-toggle[aria-pressed=true]:hover{...}`（优先级 0-3-0，仅 hover 时覆盖静态 pressed 规则 0-2-0 的背景与边框），未触碰通用 `button:hover{background:#edf3fc}`、`:focus-visible{outline:3px solid #8caeee;outline-offset:3px}`、`button:disabled{opacity:.6}` 及任何其他控件规则（QA 已逐行核对全文 12 条规则）。
- 未改 JS；收藏行为回归由收藏模块单测覆盖（state 归属/作用域/幂等/失败不落库、仅看收藏空态恢复），固定阶段 295/295、QA 本机 47/47 均通过。
- 旅程 focus 断言确认 `:focus-visible` 提示未被悬停规则破坏（outline solid、背景保持静态色）。

### AC3 / QA 补验（本轮亲自执行）

- 本机重跑 `node --test tests/browser/workspace.test.mjs`：47 项全部通过，含新增用例「workspace favorited toggle keeps a pressed-scoped hover fill…」（证据：`qa/evidence/qa-local-workspace-test.log`）。该用例断言 hover 规则紧随静态规则、静态规则唯一、通用 hover 与 focus 规则不变。
- 架构审查回执（执行 7）：incremental 模式，`archcheck` exit=0，`architecture_model_status=no_findings`，baseline_findings=0、regressions=0、advisories=0、unresolved=0。基线无历史架构发现需要处置。
- 本需求不触及配额/限流/角色边界（纯样式），无 MaaS/SaaS 维度补验项；受影响边界（模型列表收藏控件）已由上述证据覆盖。

## 3. 缺陷

无。未发现 P0–P3 缺陷；无复发主题。

## 4. 未执行项与替代关系

- QA 本机未重跑 `make verify-quick`（本机沙箱无法绑定真实服务/浏览器端口，按项目约定由固定阶段执行）；同版替代证据为执行 6 回执（同一 working tree 证据哈希、GATE exit=0），覆盖同一用户结果与关键不变量。记为「同轮等价证据替代」，非跳过转通过。
- Host browser recheck 未触发：console 旅程在固定阶段一次通过，无失败需要复验。

## 5. 环境恢复

QA 仅做只读核对与本机 `node --test`（无端口、无服务、无数据写入）；未改业务实现、未遗留临时文件，工作树与送审状态一致。

## 6. 质量趋势

- 相对上一轮（#133 收藏体验交付）：本轮为单点视觉反馈修复，新增 1 条 CSS 断言单测 + 真实浏览器双桌面视口 hover/focus 断言，悬停交互首次获得自动化回归资产（此前仅人工可感）。
- 新增缺陷 0、复发 0、遗漏发现 0；自动化沉淀 +1 单测 +1 旅程阶段；剩余风险：hover 加深幅度（234,240,251→221,232,249）为同族浅蓝加深，自动化已锁定计算值，人工观感属设计接受的普通默认。质量趋势：持平略升。

## 7. 最终判定

**Go**。全部强制验收条件已验证通过，无未关闭问题，必跑门禁（增量 verify-quick + 架构审查）为同版证据且通过。建议按正常流水线交付 PR 并合入 main。

## 8. 证据索引

- `qa/evidence/fixed-tests-seq6-excerpt.log`：固定测试阶段（执行 6）回执关键段摘录（门控结论、node 测试汇总含新增用例、三视口浏览器旅程结果、依赖探针、源码证据哈希）。
- `qa/evidence/qa-local-workspace-test.log`：QA 本机重跑 workspace 测试输出（47/47）。
- 原始回执：tests（执行 6）`verification_receipt=test-results/verification/20261201T003909Z-2925158597`；code_review（执行 7）exit=0。
