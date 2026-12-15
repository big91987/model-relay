# Issue #238 独立 QA 验收报告：调用测试重新生成最后一轮并切换版本

> 日期：2026-12-15
> 仓库 / 分支 / Commit：`model-relay`，`workflow/907a2a3509c26e6d8763bcc53da289a8`，HEAD `daab198f0fecd8c3d9cd1dbd41640a3b78b7b35a` + 候选工作树改动
> 候选源码摘要：`working_tree_sha256=3c89a45bf3341db93f6d97295bc9ddb4fb69705b6d71506e5cc9a7243ef80375`（`files=378`，`go=go1.27.4`，与本轮固定回归回执 `source_before`/`source_after` 一致；QA 临时旅程移除后复算仍一致）
> 固定回归回执：`test-results/verification/20261215T123815Z-2155546581/`（副本 `qa/8/evidence/fixed-gate-state.json`、`qa/8/evidence/fixed-gate-verify.log`）
> 验收模式：增量 / 单页局部验收（调用测试页；仅新增前端页面行为、样式尾部追加与测试夹具，不改服务端、API、权限、导出模块、`change-rules.json`、`architecture.json`）
> 结论：**Go / 通过（可进入交付确认）**

## 1. 结论摘要

调用测试页的最后一轮重新生成、版本保留与切换、追问锁定、Markdown 导出、失败/中断/停止保护与隔离行为均在当前候选上独立亲验通过，未发现产品缺陷（P0–P3 均无）。独立 QA 用补充定向网页旅程补上了研发主旅程没有亲验的「多轮追问后对后续轮重新生成」请求内容（AC-1「此前选定的对话」），实际发出的请求体逐字符合预期，各轮旧选择固定且后续追问/导出只含所选版本。独立 QA 亲验部分（1280/390）均以真实 Go 控制台 + 受控 loopback 上游运行并通过；固定回归（同版源码摘要）`make verify-change` exit 0，覆盖格式、vet、构建、`tests/browser` 竞态测试、前端/组件测试、lint、三宽度公共控制台旅程（含既有调用测试页回归）与聚焦旅程。研发交接中提到的本地沙箱限制在固定回归中已通过可写环境复跑 `go test -race -count=1 ./tests/browser` 得到 `ok`。

## 2. 冻结版本与环境

| 项 | 值 |
|---|---|
| 基线 / HEAD | `daab198f0fecd8c3d9cd1dbd41640a3b78b7b35a`（`main` 快照，#150/#169/#171/#227 已有） |
| 候选改动 | `web/src/features/playground.tsx`、`web/src/styles/app.css`、`web/tests/playground.test.tsx`、`tests/browser/focus.go`、`tests/browser/focused.mjs`、`tests/browser/focus/playground.mjs`（修改）；`tests/browser/focus_upstream.go`、`tests/browser/playground-fixture.mjs`（新增，仅测试二进制/测试夹具） |
| 依赖版本（固定回执 `dependency-probe`） | Playwright 1.59.1、React 19.3.1、Vite 7.3.8、TypeScript 5.9.3、Chromium 147.0.7727.15、Go 1.27.4、Node v26.13.0 |
| 运行入口 | 项目浏览器工具（`scope=focus`，1280/390，独立临时 SQLite + 真实 Go 控制台 + 受控 loopback 上游）；`make dev-evidence`；`vitest`；`tsc`；同版固定回归回执复核 |
| 真实供应商 | 全程未调用，无外部费用；受控上游仅为测试夹具（`TestAuthority` 准入） |

## 3. 验收矩阵（关键 AC 原文、断言/反例、结果与证据）

类型说明：`UI-E2E`=真实浏览器连续操作；`Contract`=组件/单元断言；`Receipt`=同版固定回归回执复核；`Static`=源码核对。

| AC | 关键 AC 原文 | 实际断言与反例检查（AC 失败时断言是否会失败） | 结果 | 证据 |
|---|---|---|---|---|
| AC-1 | 仅当最后一轮完整成功且当前可发起请求时提供重新生成。明确提示会产生新的独立调用并按实际请求计量。使用原问题、此前选定的对话和本轮原系统提示，不把待替换的答案或未发送草稿放进请求。保留原有 Key 和模型授权规则，当前配置已不适用时明确阻止误发。 | ① 入口显隐：首轮未完成/清空后无重新生成按钮；完整成功后才出现并带 `aria-describedby` 提示（含“新的独立调用”“实际请求计量”“不会自动重试”）；失败/中断/停止尝试后版本数仍为 1，不出现可用的第二版（若半成品成为版本，版本标签与失败断言失败）。② 普通与 SSE 首轮/重新生成的网关请求体与受控上游实际收到的 `messages` 逐字 JSON 比较：重新生成=本轮原系统提示快照 + 目标轮原问题（第 1 轮无前置历史）；第 2 轮追问已完成后再重新生成时=第 2 轮自身系统快照 + 第 1 轮当时所选版本恰好一次 + 第 2 轮原问题；修改后的系统输入、未发送消息草稿、待替换原回答、未选备选均不在请求内（若泄漏任一字段，逐字相等或负向断言失败）。③ 每次新 `Idempotency-Key`（与首轮及追问均不同；若复用，不等式断言失败）。④ Key/模型/授权：选择已有 Key 路径重新生成前重读 Key 列表；受控撤销 Key 后本地阻止并显示“所选 Key 已不可用，请重新选择”，网关请求数与上游派发数均不增（若误发，计数断言失败）；撤销模型授权组件用例同样零网关调用；手工无效 Key 由网关 401 拒绝且上游零派发；非法温度时按钮禁用并显示“无法重新生成：温度必须是 0–2 之间的数值”，强制点击无网关请求；已有发送前校验与选择来源头（CSRF + Key ID、不带原始密钥）保持。 | **Pass** | 独立实测：`qa-focus-output.log`（1280/390 各 276 checks）、`qa-gap-journey-output.log`（1280/390 各 68 checks，含多轮重新生成精确请求体）、`component-tests.log`（55 passed）；源码核对 `playground.tsx` 共享 `basicConfigIssue/paramsConfigIssue/parseRequestConfig/requestBody/requestHeaders` |
| AC-2 | 普通响应和 SSE 都能使用。原回答保留，新版完整成功后选中，显示版本位置并能来回切换和核对对应的请求标识。切换版本本身不发起推理。发送期间不能重复触发。 | ① 普通响应与 SSE 各自完成首轮 → 重新生成 → 版本行显示 `第 2 版 / 共 2 版` 且新版自动选中；原版正文、请求 ID、用量仍可切回；发送/重新生成期间保留原版并可显示“正在重新生成…”（流式半成品不渲染进版本；若半成品提前成为版本，版本标签/正文断言失败）。② 上一版/下一版切换后正文、meta 中请求 ID、`data-request-id` 与“查看同Request ID日志”请求路径均对应所选版本；切换与查看日志期间网关调用与上游派发计数不变（若切换触发推理，计数断言失败）。③ 延迟首轮发送期间重复点击、延迟重新生成期间重复点击，以及重新生成进行中点击全部输出区按钮/重复点击重新生成按钮，均只产生 1 次网关请求与 1 次上游派发（若重复触发，计数断言失败）。④ 重新生成进行中上一版/下一版按钮禁用，标签保持所选版本。⑤ SSE 流式选项 `stream_options.include_usage=true` 保持。 | **Pass** | 独立实测：`qa-focus-output.log`、`qa-gap-journey-output.log`、`qa/8/evidence/qa-focus-1280-versions.png`、`qa/8/evidence/qa-focus-390-versions.png`、`qa/8/evidence/qa-gap-1280-multiround.png`；组件用例（SSE 重生成双点击、普通响应切换不请求）见 `component-tests.log` |
| AC-3 | 继续追问时该轮只带所选回答一次，旧轮选择随之固定。Markdown 导出与当前可见对话一致，不导出未选中的备选、密钥或失败片段。 | ① 第 1 轮选第 1 版后追问：实际请求体逐字为 `[system(当前输入), user(q1), assistant(所选第 1 版), user(q2)]`，第 2 版不出现（若带入未选版本或多带一次，逐字相等断言失败）；第 2 轮两版后选第 1 版再追问：请求体按各轮所选版本各出现一次；旧轮显示 `（已固定）` 且无上一版/下一版按钮，正文仍为所选版本（若仍可切换，按钮计数断言失败）。② 追问轮创建即锁定，即使追问轮失败也不解锁（组件用例断言）。③ Markdown 导出：组件用例对导出文本逐字比较；网页旅程核对导出含当前可见各轮所选正文，不含未选备选、密钥、系统提示词、请求 ID/耗时/tokens/重新生成/错误码，且导出不触发任何网关或上游调用；失败/中断后导出只含原版完整回答，不含失败片段与失败 Request ID。 | **Pass** | 独立实测：`qa-focus-output.log`、`qa-gap-journey-output.log`、`qa/8/evidence/qa-gap-1280-multiround.png`；组件用例见 `component-tests.log`；源码核对导出映射只传 `playground-export.ts` 五字段 |
| AC-4 | 受控上游失败、流中断或主动停止时保住原版与输入草稿，不把不完整回答混入上下文，不自动重发。清空、退出和切换租户时沿用原隔离规则，晚到结果不能串入新会话。通过连续网页操作和实际请求内容核对。 | ① 受控上游非 2xx（502）、SSE 无 `[DONE]` 中断、挂起流主动停止：原版本标签/正文/`data-request-id` 与选中不变，失败/停止不创建版本，消息/系统草稿保留，失败片段不出现在可见版本、导出或下一次追问上下文，失败提示含本次 Request ID/错误码；等待后网关与上游派发计数均只 +1（若自动重试或重复发送，计数断言失败）。② 手动再次点击重新生成恢复成功，追加为新版本并选中；失败提示清除。③ 清空对话重置轮次/版本/入口；切换租户与离开再返回调用测试页后为“尚未调用”，无版本控件，旧会话内容不出现，挂起请求不继续派发；独立 QA 额外用 `[focus delay]` 延迟响应覆盖“晚到结果”：重新生成未完成时切换租户，等待 900ms（超过延迟）后新会话仍严格为“尚未调用”；组件用例在卸载后主动放行挂起流验证晚到完成不进入新实例。④ 首轮无版本时的既有失败/停止片段展示与导出、重发行为保留（组件与固定公共旅程回归）。 | **Pass** | 独立实测：`qa-focus-output.log`、`qa-gap-journey-output.log`、`qa/8/evidence/qa-focus-1280-failure.png`、`qa/8/evidence/qa-focus-390-failure.png`、`qa/8/evidence/qa-gap-390-multiround.png`；同版固定回归公共控制台旅程（三宽度）见 `qa/8/evidence/fixed-gate-verify.log` |

## 4. 独立验证与同版回执复核

### 4.1 独立 QA 实测（当前候选）

| 检查 | 命令 / 入口 | 结果 | 证据 |
|---|---|---|---|
| 源码摘要 | `make dev-evidence` | `working_tree_sha256=3c89a45b…`，与固定回执一致 | `qa/8/source-evidence.json` |
| 类型检查 | `./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` | exit 0 | `qa/8/typecheck.log` |
| 调用测试页组件测试 | `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/playground.test.tsx` | 1 文件 / 55 用例通过 | `qa/8/component-tests.log` |
| 项目浏览器工具 `scope=focus`（研发聚焦旅程，独立复跑） | 1280 与 390，独立 Go 控制台 + 独立受控上游 | 两宽度各 276 checks、4 shots、exit 0 | `qa/8/qa-focus-output.log`；QA 截图 `qa/8/evidence/qa-focus-*.png` |
| 独立 QA 补充定向旅程（仅 QA 临时文件，原件归档后已从工作树移除） | 同一项目浏览器入口 `scope=focus`，1280 与 390；覆盖多轮重新生成精确请求体、两重追问锁定、多轮导出、忙碌时切换禁用/重复触发、非法温度阻止、延迟晚到结果与租户切换 | 两宽度各 68 checks、1 shot、exit 0 | `qa/8/qa-gap-journey-output.log`、`qa/8/qa_verify.mjs.txt`（原名 `tests/browser/focus/qa_verify.mjs`，已删除；删除后 `focus-plan.mjs` 仅列研发旅程，源码摘要复算不变） |

### 4.2 同版固定回归回执复核（未逐项重跑）

- 回执：`test-results/verification/20261215T123815Z-2155546581/`；`state.json`：`gate_exit=0`、`exit_code=0`、`source_unchanged=true`、`candidate_unchanged=true`、`clean_start_measured=true`；`source_before`/`source_after` 摘要与 QA 独立摘要一致，属于当前候选。
- 实际执行组（`verify.log`）：`format-check` exit 0；`vet` exit 0；`build` exit 0；`go.test -race -count=1 ./tests/browser` exit 0（`ok model-relay/tests/browser 22.271s`，已覆盖研发交接中因本地沙箱权限未跑通的 git 模板/监听用例）；`node --test tests/browser/*.test.mjs` exit 0；`make lint` exit 0；`make console-test` exit 0（36 文件 / 264 用例通过，含调用测试页 55 用例）；`browser-console-quick` 1280/1440/390 全部 `passed`（含 `console-real-go-ui` 的调用测试页既有回归：多轮流式上下文、用量刷新清空恢复、Markdown 导出顺序/隐私/pending-stopped-failed、空失败恢复等）；`browser-focus-matched`（playground.mjs）1280/390 各 276 checks、4 shots、通过；`GATE_END exit=0 failed_commands=0`。私有真实供应商组按预期 `not_run(private_config_absent)`，不在本任务范围且未产生费用。

### 4.3 架构与代码审查回执复核

- `code_review`（执行 7）：exit 0；`advisories=0`、`regressions=0`、`unresolved=0`、`baseline_findings=0`、`architecture_model_status=no_findings`、`model_called=true`（1/1 batch）、`tool_exit_codes.archcheck=0`、`source_unchanged=true`、`review_mode=incremental`。
- 设计（`design.md`）明确不新增服务端对象、路由、权限、包边界，`architecture.json` 不变；QA 源码核对与回执一致，无架构差异需返工。

## 5. 界面与截图核对

- **研发修前/修后截图**：`docs/workflow/runs/907a2a3509c26e6d8763bcc53da289a8/development/evidence/` 中 `before-*/after-*` 的 1、2 号截图对应同一“输入区字符数与清空消息”场景（1280 两对逐字节一致；390 第 2 张仅压缩/时序差异，画面一致），与基线无该功能页、修前旅程在第二张截图后因旧夹具无受控上游而失败（exit 2）的说明相符。`after-1280/390-versions.png`、`after-1280/390-failure.png` 为修后独有场景（修前无法完成模型轮次），画面与真实候选操作一致：版本行 `第 2 版 / 共 2 版`、上一版/下一版按钮、计量提示、原版正文与草稿保留、失败块显示错误码与 Request ID。未发现图文不符或缺失关键场景。
- **QA 自有截图**（本次候选）：`qa/8/evidence/qa-focus-1280-versions.png`、`qa-focus-1280-failure.png`、`qa-focus-390-versions.png`、`qa-focus-390-failure.png` 与浏览器实测一致；`qa-gap-1280-multiround.png` 显示三轮锁定/所选版本与固定标签；`qa-gap-390-multiround.png` 显示 390 宽度下多轮版本行与锁定标签、无横向溢出。说明：390 补充截图来自页面滚动后的全页截图，Playwright 密码输入框掩码层位置偏移，密码框仅显示圆点、未出现任何密钥明文；390 主要视觉证据以 QA focus 截图与研发修后截图为准。两次浏览器旅程均在结束时断言页面无横向溢出。

## 6. 覆盖缺口与残余风险

- **已发现并补验的测试覆盖缺口**：研发聚焦旅程与组件用例未覆盖“追问完成后再对第 2 轮重新生成”的实际请求内容，即 AC-1“此前选定的对话”在非首轮目标上的组合。独立 QA 临时旅程在 1280/390 以真实网关与受控上游逐字核对了该请求体、旧轮固定、再次追问与多轮导出，全部通过；属于可验证性补强，不是产品缺陷。临时旅程已从源码树移除并归档为 `qa/8/qa_verify.mjs.txt`，未改动业务实现或既有测试。
- **仅静态核对/组件覆盖的细节（低风险，不影响 AC 结论）**：选择已有 Key 路径重新生成前“Key 列表读取失败”的阻止分支仅经源码核对（`playground.tsx` 捕获后置空列表、写错误并 return，零网关请求），未单独在浏览器或组件中注入该读取失败；模型授权撤销由组件用例覆盖、Key 撤销由网页旅程覆盖。手工 Key 路径下模型授权失效的网关 403 未单独网页注入（沿用既有网关规则与前端配置校验）。退出登录本身未单独操作，离开页面/切租户卸载隔离已覆盖。
- **运行环境限制**：独立 QA 的 Bash 沙箱禁止本地监听（`bind: operation not permitted`），因此 Go 浏览器夹具不能在 QA 的 Bash 中直接启动；已改用项目浏览器工具（`scope=focus`）完成独立网页实测，Go 包级竞态测试以同版固定回归回执复核，未重复申请提权或修改仓库权限。

## 7. 缺陷表

无新增缺陷（P0/P1/P2/P3 均为 0；无回归）。研发交接中记录的本地沙箱失败项在固定回归可写环境已通过，不构成缺陷。

## 8. 阶段边界与环境恢复

- 当前版本正确性：AC-1～AC-4 在当前候选上通过独立 UI 实测与同版固定回归。
- 范围边界：仅当前页面会话内版本与重新生成；未增加服务端聊天历史、跨会话存储、路由、权限或真实供应商调用，符合设计。
- 环境恢复：所有浏览器旅程使用各自隔离临时 SQLite/端口并在结束关闭；QA 临时旅程文件已删除，`git status` 相对开始时仅多出本轮 QA 文档目录；未触碰共享数据、用户配置或真实上游；未产生真实供应商费用。

## 9. 质量趋势

- 本轮相对研发交付：未发现产品缺陷；关闭 0、新增 0、复发 0。
- 遗漏发现：发现 1 处测试覆盖缺口（多轮场景下的重新生成请求内容）并即时用独立真实网页旅程补验，未发现实现问题。
- 自动化沉淀：研发已归档 55 项组件用例与 276 项双视口聚焦旅程；QA 补充旅程归档为文本证据，如需长期回归可由开发方按需并入聚焦旅程（非本次阻塞项）。
- 剩余风险：低（读取失败分支等少数配置异常分支未浏览器注入；已由源码与相邻用例约束）。

## 10. Go / No-Go

**Go**。所有承诺范围（AC-1～AC-4 及相邻行为）在当前候选上已验证通过，无不阻塞项或未关闭 P0/P1，同版固定回归与架构审查回执一致，可进入交付确认。
