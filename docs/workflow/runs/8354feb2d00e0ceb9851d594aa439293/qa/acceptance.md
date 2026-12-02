# Issue #169 验收报告：将当前 Playground 对话导出为 Markdown

> 日期：2026-12-03
> 仓库/分支：big91987/model-relay / `workflow/8354feb2d00e0ceb9851d594aa439293`
> 基线：`main` `ff6fa47e778b8d8851ff3a1791a6784644e1f069`
> 候选：review candidate `6ae3b22`（工作区实现；4 个产品/测试文件与候选逐字节一致）
> 部署制品/环境：项目验证入口在隔离候选目录内构建并运行；浏览器旅程使用真实 Go 服务（in-process production handler）+ 受控 HTTP 上游（`controlled_http_not_supplier`，非真实供应商证据）
> 依赖：Go 1.27.4、Node 26.13.0、Playwright 1.59.1、Chromium 147（回执 dependency-probe）
> 验收模式：功能候选验收（增量范围 + 固定公共门禁）
> 结论：**Go**

## 1. 结论摘要

导出入口、Markdown 序列化、四类状态标注、隐私裁剪、空态与受控下载失败恢复均按 AC-1～AC-5 成立；真实 Go 服务 + 受控上游的浏览器旅程在 1280/1440/390 三视口通过，实际触发 Playwright `download` 并读取文件字节，导出期间无新增网关/管理 API 请求、上游派发数不变。固定增量回归 `make verify-change` 实际执行 `core`、`node-frontend`、`node-react-components`、`browser-console-quick` 四组并全部通过；架构审查对 2 个生产文件无发现、无回归、无未决项。本轮未发现 P0～P3 缺陷；无阻塞项。唯一证据边界是受沙箱限制未在本机另起 Chromium 重放 Unicode 下载，Unicode 保真由组件测试、候选模块独立 UTF-8 字节检查和同一函数的真实浏览器下载路径共同覆盖（见 §5）。

## 2. 本轮覆盖

### 2.1 验收矩阵

| ID | 基线要求 | 角色/范围 | 起始状态 | 连续用户步骤 | 最终事实 | 证据类型 | 结果 | 证据位置 |
|---|---|---|---|---|---|---|---|---|
| AC-1 | 按页面顺序导出并标明角色；不新增请求；重复导出一致 | 平台管理员，当前租户 | 已有两轮/三轮完成会话 | 进入「调用测试」→ 完成对话 → 点「导出 Markdown」→ 接收下载 → 重复导出 | 文件为 A、A'、B、B'、C、C' 顺序，角色标注正确；无网络请求/新调用记录；页面状态不变 | UI-E2E（三视口真实下载字节）+ Unit + 独立模块检查 | Pass | `qa/evidence/qa-browser-run.log`、`qa/evidence/verification-receipt-excerpt.txt`、本报告 §4 |
| AC-2 | 中文、Unicode、代码块、原有 Markdown 逐字保留 | 同上 | 受控多行正文 | 完成含 Unicode/围栏/Markdown 的对话 → 导出 → UTF-8 解码 | 原文连续片段逐字出现；无 HTML 转义、无空白压缩、无 BOM；围栏闭合 | Unit + 独立模块 UTF-8 字节检查（候选渲染器） | Pass | `qa/evidence/qa-export-sample.md`、`qa/evidence/independent-check.log` |
| AC-3 | 生成中/已停止/失败状态真实，保留可见片段 | 同上 | 流挂起 / 已停止 / 失败 / 完成 | 流中导出 → 停止再导出 → 失败后导出 → 查看各文件 | pending 含片段与「生成中」且无后续增量/占位；stopped 含片段与「已停止」；failed 含片段、原因与提示；complete 无状态标注 | UI-E2E + Unit + 独立模块检查 | Pass | `qa/evidence/qa-browser-run.log`、`qa/evidence/independent-check.log` |
| AC-4 | 只写可见正文、角色、状态；配置/调试元数据与文件名不含秘密 | 同上，脱敏受控夹具 | 已填 Key/系统提示词/模型/参数，消息已产生 requestId/usage/耗时 | 完成会话 → 导出 → 检查全部字节与文件名 | Key、系统提示词、模型别名、request ID、tokens/用量/耗时、租户标识均不出现；无新增请求、无存储写入 | UI-E2E（真实下载字节 + 请求/派发对账）+ Unit + 独立模块额外字段检查 | Pass | `qa/evidence/qa-browser-run.log`、`qa/evidence/independent-check.log` |
| AC-5 | 空会话与下载失败可理解、可恢复 | 同上 | 空会话；受控 `URL.createObjectURL` 抛错 | 空会话导出 → 完成一轮 → 注入失败导出 → 恢复后重试 → 继续会话 | 空态提示、无文件；失败提示、无半截文件、会话/Key/轮次保留；恢复后内容一致，仍可继续查看日志 | UI-E2E + Unit | Pass | `qa/evidence/qa-browser-run.log`、`qa/evidence/verification-receipt-excerpt.txt` |
| AC-6 | 固定回归、架构审查、独立 QA、同候选证据 | 工程门禁 | 同一候选 | 运行 `make verify-change`；架构审查；QA 复核 | 四组通过；架构无发现；截图/下载样本/回执同候选 | Contract + Static Review + UI-E2E | Pass | §4、§5 |

### 2.2 核心用户旅程（独立执行）

本次 QA 使用项目浏览器工具在本会话重新执行 `console-real-go-ui`（默认范围即 1280/1440/390 三视口，真实 Go 服务 + 受控上游），而不是只引用研发的本地结果：

| Journey | AC | Actor | Start State | UI Steps | Expected UI Result | Final Fact | Result |
|---|---|---|---|---|---|---|---|
| J1 完整会话导出 | AC-1/2/4 | 平台管理员 | 空会话，页面可进入 | 空态点导出 → 发送两轮 SSE 对话 → 点导出 → 读取下载字节 → 再次导出 | 提示可见；文件按轮次与角色排列、正文保真、无秘密；两次内容一致 | 真实 `download` 事件；字节断言通过；导出期间无 `/v1`/`/admin/api` 请求、上游 dispatches 不变 | Pass |
| J2 流中与停止导出 | AC-3/5 | 平台管理员 | SSE 首帧已到、流挂起 | 点导出 → 点停止 → 再导出 | 首份含已到片段与「生成中」；次份含片段与「已停止」；均无占位/后续内容 | 两份真实下载字节断言通过；会话可继续 | Pass |
| J3 失败导出 | AC-3 | 平台管理员 | 已显示部分回复后上游中断 | 点导出 → 读取字节 → 重发 | 文件含片段与「失败（上游响应不符合协议；费用可能待确认）」；无 request ID/用量/耗时 | 下载字节断言通过；重发成功 | Pass |
| J4 空态与受控失败恢复 | AC-5 | 平台管理员 | 空会话 / 已完成会话 | 空态导出 → 注入 createObjectURL 失败导出 → 恢复 → 重试 | 空态与失败提示可理解；无下载；会话、Key、轮次保留；恢复后内容一致 | 页面提示与轮次数断言通过；随后「查看同 Request ID 日志」仍可用 | Pass |
| J5 390px 可用性 | AC-5/R10 | 平台管理员 | 390 视口 | 完成两轮 → 导出 | 按钮可见可点，操作区换行、无横向溢出 | 390 视口旅程通过；截图见证据 | Pass |

## 3. 缺陷及进展

| ID | 等级 | 用户能看到的问题 | 复现步骤 | 影响 | 定位信息 | 当前状态 | 回归资产 |
|---|---|---|---|---|---|---|---|
| — | — | 本轮未发现 P0～P3 缺陷 | — | — | — | — | — |

无新增、无复发、无接受风险项。

## 4. 证据

### 4.1 固定增量回归（复核节点 tests 执行 6 的同版回执）

- 回执：`test-results/verification/20261202T172200Z-4218379182`；`exit_code=0`；`GATE_END exit=0 failed_commands=0`；`source_unchanged=true`、`candidate_unchanged=true`。
- 选测：`core`、`node-frontend`、`node-react-components`、`browser-console-quick`（未改 Go 夹具，未触发 `go-tests-browser`；`browser-console-quick` 已覆盖 390/1280/1440，故未单独命中 `browser-console-one-width`）。
- 结果：`make format-check`/`vet`/`build` exit 0；`node --test tests/browser/*.test.mjs` exit 0（70 用例）；`make console-test` 22 文件 / 123 用例通过（`playground.test.tsx` 22 个，含新增 9 个导出用例）；三视口 `console-real-go-ui` 均 `passed`，coverage 含 `markdown export order/privacy/pending-stopped-failed states and empty-failure-recovery`。
- 摘录：`qa/evidence/verification-receipt-excerpt.txt`（原始 `verify.log` 736153 字节未截断）。

### 4.2 架构审查（复核节点 code_review 执行 7 的同版回执）

- `candidate=6ae3b22`、`base=ff6fa47`、`source_unchanged=true`、`review_mode=incremental`。
- 生产改动路径 2 个：`web/src/features/playground-export.ts`、`web/src/features/playground.tsx`；`architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`archcheck exit=0`、`model_called=true`（1/1 批次完成）。
- 基线处置：无基线架构发现，无需处置；本次未新增 Go 包边界、接口、存储或权限。

### 4.3 候选一致性

- review candidate `6ae3b22` 与工作区的 4 个产品/测试文件 SHA-256 逐一相同：
  `playground-export.ts d8fade95…`、`playground.tsx 0fa56040…`、`playground.test.tsx 38e9dfe4…`、`console.mjs 6f810bd3…`。
- verify-change 的 `worktree_diff_sha256` 覆盖同一批改动；`source_before == source_after`（`working_tree_sha256=ff52283c…`）。

### 4.4 独立 QA 实测

- 浏览器：本会话项目浏览器工具三视口全部通过；三视口 `export` 诊断均为 `empty_notice/two_turns/privacy/pending/stopped/failed/failure_recovery=true`；日志 `qa/evidence/qa-browser-run.log`；截图 `qa/evidence/qa-playground-export-1440.png`、`qa/evidence/qa-playground-export-390.png`。
- 序列化器独立复核：用 esbuild 直接打包候选 `playground-export.ts`，以受控夹具调用 `renderPlaygroundMarkdown`/`playgroundMarkdownFilename`，9 项断言全部通过（顺序/角色、Unicode/emoji/围栏/Markdown 保真、三种非完成状态、空回复无占位、额外配置/调试字段被忽略、文件名模式）；样本 `qa/evidence/qa-export-sample.md`（sha256 `a2097bc2…`，714 字节，UTF-8 无 BOM）；日志 `qa/evidence/independent-check.log`。
- 视觉：研发交付的基线 `ff6fa47` 与候选同场景 1440 浅色截图与本次实测一致，仅差异为新增「导出 Markdown」按钮；页面未出现横向溢出；截图含密码框脱敏与受控文本，无真实凭据。

## 5. 未执行、环境限制与替代证据

| 项 | 状态 | 说明与替代证据 |
|---|---|---|
| QA 本机另起 Playwright/Chromium 重放 Unicode 下载 | Blocked（环境） | 沙箱禁止本机浏览器进程（`bootstrap_check_in … Permission denied (1100)`）。改用项目浏览器工具（宿主入口）执行真实下载旅程；Unicode 保真改由组件测试 + 候选模块独立 UTF-8 字节断言覆盖，且同一函数已由真实 Chromium 下载路径以 ASCII 正文验证。 |
| 单独命中 `browser-console-one-width` 组 | Not Run | 选测实际为 `browser-console-quick`，其回执已覆盖 390/1280/1440 三视口，属等价且更广的替代证据；不是漏跑。 |
| `go-tests-browser` | Not Run（预期） | 未改 `tests/browser/**/*.go`，选测规则不命中；本次无 Go 行为变化。 |
| 真实供应商调用 | Not Run（范围外） | 本项为纯前端导出；受控上游仅证明页面与下载行为，明确标注非供应商证据。 |
| 首次使用/角色矩阵 | Not Run（范围裁剪） | 导出不新增权限；沿用现有 Playground 页面可见性，本轮只验证管理员当前范围，未扩大到其他角色。 |

未发现 AC 范围内的关键用例缺口；以上均不构成发布阻塞。

## 6. 阶段边界

- 当前版本正确性：本轮已验证导出入口、序列化、状态、隐私、空态/失败恢复、真实下载与非真实浏览器下载证据。
- 下一版本/未来能力：服务端会话历史、跨刷新恢复、分享链接、格式选择、部分轮次导出均不在本项范围，未实现也未验收。
- 未改变：发送/停止/重发/清空、SSE 渲染、同请求日志、Key 生命周期、CSV/视频下载、Go 服务与包边界。

## 7. 环境恢复

项目浏览器工具在宿主使用隔离候选与临时 SQLite/端口，结束后关闭；固定回归在隔离私有候选目录运行，结束后移除候选（`cleanup: candidate_removed`）。QA 临时文件仅保留在 Git 忽略的 `test-results/qa-8354feb2d00e0ceb9851d594aa439293/`；未修改用户数据、共享上游或现有记录。交付材料已脱敏（密码框掩码、受控文本、无凭据）。

## 8. 质量趋势

- 本轮为该项首次验收，无上一轮缺陷可直接对比。
- 自动化沉淀：新增 9 个 React 组件用例（22/22 通过）、真实 Go 服务旅程新增真实下载/空态/隐私/重复一致/受控失败恢复/pending/stopped/failed 断言，并纳入三视口固定旅程。
- 回归：固定门禁四组全绿，既有 Playground 两轮/流式/中断/刷新断言未弱化；架构审查 0 发现。
- 剩余风险：Unicode 的真实浏览器下载未在 QA 本机二次重放（环境限制），但已有组件测试、UTF-8 字节断言和真实下载链路的多重证据；风险低。
- 质量趋势：**提高**（新增用户旅程自动化，覆盖隐私与失败恢复；无回归）。

## 9. Go / No-Go

- P0/P1：0。
- P2/P3：0。
- 必跑门禁：已由同版回执执行并通过；架构审查同版通过。
- **判定：Go**。建议进入人工确认与合并流程；合并与 PR 由平台负责。受控上游结果不得表述为真实供应商证据。
