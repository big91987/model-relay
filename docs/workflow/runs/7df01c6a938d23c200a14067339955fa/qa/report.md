# 独立验收报告：工作台侧栏当前页竖线标记（Issue #124）

- Run：`7df01c6a938d23c200a14067339955fa`，QA 节点执行 10
- 需求/验收：docs/workflow/runs/7df01c6a938d23c200a14067339955fa/requirements.md
- 设计：docs/workflow/runs/7df01c6a938d23c200a14067339955fa/design.md
- 实现记录：docs/workflow/runs/7df01c6a938d23c200a14067339955fa/development/implementation.md（含执行 7 返工记录）
- 测试范围：快速（quick）
- 结论：**通过，建议交付人工确认**

## 版本与一致性核对

| 项 | 值 | 结果 |
| --- | --- | --- |
| prepare 基线 head | `5024666dbb284b5c5e23a8d026b74a65a60d2fde` | 一致 |
| tests（执行 8）源码 head | `5024666…`（source_before/after 相同） | 一致 |
| code_review（执行 9）base | `5024666…` | 一致 |
| tests 工作树哈希 | `1c815caad9cb9d37343b03dc76eefff406b813d0030478f3566b5ebb0260d14b`，执行前后不变（`source_unchanged: true`） | 通过 |
| 固定测试输入 | `fixed_test_input=5377cbcd…5 31a4ca…`，`mode=executed`，`test_scope=quick` | 实跑，非复用 |
| 本地工作树改动 | 仅 `internal/relay/web/workspace.css`、`tests/browser/console.mjs`、`tests/browser/workspace.test.mjs` 三个文件，与实现记录一致；无源码外漂移 | 通过 |

## 自动化回归回执核对（tests 节点执行 8，`make verify-quick`）

- `exit_code=0`，回执 `test-results/verification/20261129T124929Z-259810926`（`state.json`：`gate_exit=0`、`exit_code=0`、`source_unchanged=true`、`candidate_unchanged=true`、`log_sha256=6347e2b6…`）。已核对本地留存 receipt 与日志，非截断。
- 前端静态测试 289/289 通过（含新增守卫「workspace current-page marker is a layout-free ::before bound to the aria-current page selector…」）。
- 浏览器快速套件 9/9 通过：`console-editor-interruption` / `console-faults` / `console-real-go-ui` × 1280/1440/390 全部 `result:"passed"`；`BROWSER_PHASE … ok=true`。`console-real-go-ui` 内含本轮新增 `nav-marker-{1280,1440,390}` 与 `nav-marker-switch-{1280,1440,390}` 阶段（阶段失败会以阶段名抛错并使套件失败），含 390 窄屏开菜单场景——即执行 6 失败的 `nav-marker-switch-390` 在返工后已通过。
- 依赖回执：playwright 1.59.1 / Chromium 147.0.7727.15，候选私有目录解析；Go 1.27.4。

## 架构审查回执核对（code_review 节点执行 9）

- `exit_code=0`，`regressions=0`，`unresolved=0`，`baseline_input_identical=true`，`baseline_model_incomplete=false`。
- `archcheck` 退出码 1、`baseline_findings=5` 为主干既有基线发现，送审输入与主干一致，本候选无新增架构差异；`architecture.json` 未改动（git status 确认）。
- 改动范围符合设计：全部落在 `internal/relay/web/**` 与 `tests/browser/**` 内部。

## 独立复验（本 QA 节点亲自执行/核对）

1. **代码与设计一致性（亲验）**：`workspace.css` diff 与设计逐字一致——`nav button` 追加 `position:relative`；新增 `nav button[aria-current=page]::before{content:"";position:absolute;left:0;top:8px;bottom:8px;width:3px;border-radius:2px;background:var(--blue)}`；无其他规则重排。`workspace.js:276` 确认 `navigate()` 对所有导航按钮统一设置 `aria-current=page/false`（唯一性来源，零 JS 改动）；`workspace.js:283` 确认 `nav-toggle` 为开关，与执行 7 返工根因描述吻合。执行 7 的修复仅为 `console.mjs` 中 `pressNav` 状态感知一行，产品代码零改动。
2. **前端静态守卫（亲跑）**：`make frontend-test` 本机执行 289/289 通过（无需端口绑定）。
3. **真实浏览器视觉证据（亲验截图）**：receipt 内 `console-1280.png`（1280×956，sha256 `5a4706a4…`）桌面侧栏当前页「API Keys」左侧可见蓝色竖线，浅蓝背景与加粗文字的既有「悦目」状态保留，其余菜单项无标记；`console-390.png`（390×1038，sha256 `95dc10c8…`）为窄屏导航后侧栏按既有行为收起的结束态，开菜单下的竖线存在性/唯一性/切换移动/焦点描边由 `nav-marker-390` 阶段计算样式断言覆盖（`content:'""'`、`backgroundColor:rgb(62, 103, 178)`、`width:3px`、其余项 `content:'none'`、切换前后各导航项 `x/width` 逐一相等、`:focus-visible` outline solid）。两张截图已脱敏复制至 `qa/evidence/`。
4. **沙箱限制复核（亲验）**：本 Agent 沙箱 `node` 绑定 `127.0.0.1:0` 仍 `EPERM`，`quick-go-test`/`browser-quick` 无法在沙箱内重跑；与 #121 相同限制，故真实浏览器证据采用主机环境 tests 节点回执 + 本地留存 receipt 核对，符合「独立 QA 复用可信测试证据并亲自补验关键路径」的要求。

## 验收条件逐项结论

| # | 验收条件 | 证据 | 结论 |
| --- | --- | --- | --- |
| 1 | 桌面当前页左侧清楚可见蓝色系竖线，其余项无 | `nav-marker-{1280,1440}` 断言通过 + `nav-marker-desktop-1280.png` 目视确认（`--blue #3e67b2`，3px） | 通过 |
| 2 | 390px 开菜单后同一标记可见 | `nav-marker-390`（先点「菜单」开侧栏再断言）通过 | 通过 |
| 3 | 切换后标记仅在新当前页；宽度/文字位置/焦点稳定；既有状态与路由不变 | `nav-marker-switch-{1280,1440,390}`：标记移动到 `tenants`、工作台项 `::before` 消失、切换前后 `x/width` 全等、`:focus-visible` outline solid；CSS 伪元素脱离文档流、JS/路由零改动 | 通过 |
| 4 | 真实浏览器（含 390px）证据交独立 QA | tests 执行 8 回执 + 本地 receipt + 截图，本报告核对 | 通过 |
| 5 | 研发局部检查 + 快速套件 + 标准流程 | 研发本机 format/vet/build/frontend-test；tests 执行 8 quick 套件 exit 0；code_review 执行 9 无回归 | 通过 |

## 缺陷与未验项

- 缺陷：无（执行 6 的 `nav-marker-switch-390` 失败为测试驱动缺陷，执行 7 已修复并经执行 8 回归确认）。
- 未验项：无阻塞项。沙箱端口限制（EPERM）仅影响本 QA 节点重跑主机测试，不改变证据效力；是否放开由维护方决定（`sandbox.network.allowLocalBinding: true`）。

## 产物

- 本报告：docs/workflow/runs/7df01c6a938d23c200a14067339955fa/qa/report.md
- 脱敏证据：docs/workflow/runs/7df01c6a938d23c200a14067339955fa/qa/evidence/nav-marker-desktop-1280.png、qa/evidence/nav-marker-collapsed-390.png
- 引用（非本节点产物）：tests 执行 8 回执 test-results/verification/20261129T124929Z-259810926；code_review 执行 9 回执
