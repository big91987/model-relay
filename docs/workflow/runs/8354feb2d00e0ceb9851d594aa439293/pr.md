# 【产品功能】Playground 当前会话可导出为 Markdown

在「调用测试」（Playground）试跑多轮对话后，用户此前只能看着页面内容，无法把当前对话保存下来复盘或分享。现在操作区新增「导出 Markdown」按钮：点击即把当前页面显示的轮次按可见顺序下载为 `.md` 文件，逐条标注「用户」「模型」，中文、Unicode、代码块和原有 Markdown 逐字保留；流式生成中、已停止和失败的回复按真实状态标注并保留已有片段；空会话和下载失败会给出可理解提示，失败后会话、Key 与输入保持，可继续对话或重试。文件只包含可见对话正文、角色与状态，不含应用 API Key、系统提示词、模型别名、请求 ID、用量或耗时。

Closes #169

关联 [#169](https://github.com/big91987/model-relay/issues/169)，承接 [#96](https://github.com/big91987/model-relay/issues/96)、批次 #81 第 15 项；依赖第 04 项多轮流式 Playground（[PR #152](https://github.com/big91987/model-relay/pull/152)），已在基线 `ff6fa47` 内。本 PR 完整交付 #169，无剩余范围。需求、设计与实现依据：[requirements.md](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/requirements.md)、[design.md](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/design.md)、[implementation.md](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/development/implementation.md)。

> **状态：独立 QA（执行 8）判定 Go，AC-1～AC-6 通过、无 P0～P3 缺陷；本 Run 的人工确认按任务选项自动继续；PR 由平台创建，创建不代表已合并或已部署。**

## 改了什么

| 文件 | 改动 |
|---|---|
| `web/src/features/playground-export.ts`（新增，52 行） | 功能内纯序列化/下载模块：`renderPlaygroundMarkdown` 只读取 `user`、`assistant`、`status`、`errorText`、`errorHint` 五个可见字段，零转义、零 trim、不压缩空行；`playgroundMarkdownFilename` 生成 `playground-YYYYMMDD-HHmmss.md`；`savePlaygroundMarkdown` 用 Blob + anchor 本地下载，失败向上抛出。 |
| `web/src/features/playground.tsx`（+17 行） | `#call-form .actions` 在「清空对话」后新增 `type="button" id="call-export"`「导出 Markdown」；点击先清提示，空会话提示「当前会话没有可导出的对话」，否则下载当前 `rounds` 快照，异常提示「导出失败，请重试」。不设 `disabled`，流式期间也可导出。 |
| `web/tests/playground.test.tsx`（+293 行） | 新增「Playground 导出 Markdown」9 个用例：顺序/角色/文件名与重复导出一致、Unicode 与 Markdown 保真、流中快照、待首帧 pending、已停止、失败、隐私与元数据排除、空会话、受控下载失败与恢复。 |
| `tests/browser/console.mjs`（+104/−4 行） | `console-real-go-ui` 的 Playground 阶段扩展：真实 Playwright `download` 事件并读取文件字节；空态无下载；两轮顺序、角色与隐私；重复导出一致；注入 `URL.createObjectURL` 失败再恢复；pending/stopped/failed 状态导出；断言导出期间无新增 `/v1` 或 `/admin/api` 请求、上游 `dispatches` 不变。 |
| `docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/` | 需求、设计、实现记录，以及独立 QA 报告与脱敏证据（真实下载日志、回执摘录、导出样本、三视口截图）。 |

Markdown 契约：文件标题 `# Playground 对话`，按 `rounds` 顺序输出 `## 第 N 轮` 与紧邻正文的 `**用户**` / `**模型**`；`complete` 不写状态块，`pending`、`stopped`、`failed` 分别写 `> 状态：生成中`、`> 状态：已停止（费用可能待确认）`、`> 状态：失败（原因；提示）`。空回复不写正文，也不把「正在调用…」「（无文本输出）」等页面占位当作模型输出。导出同步、纯本地，不调用管理 API/网关、不写浏览器存储、不记录对话内容。

未改动：Go 代码、`tests/browser/console.go` 夹具、`architecture.json`、CSV/账单导出、视频下载、`web/src/shared/**`；不新增服务端会话历史、导出接口、表字段、权限或依赖。

## 如何验证

### 复现步骤

1. 在候选分支构建并启动真实 Go 服务：`make build`，`./bin/model-relay init -data-dir <临时目录>`，`./bin/model-relay serve -data-dir <临时目录> -listen 127.0.0.1:5544`，浏览器打开 `http://127.0.0.1:5544/admin/` 并以平台管理员登录（受控环境由项目 browser harness 提供 `controlled_http_not_supplier` 上游）。
2. 进入「调用测试」，填写应用 API Key、模型与系统提示词（受控环境用测试夹具），完成至少两轮 SSE 对话；点击「导出 Markdown」，接收浏览器下载并用 UTF-8 打开 `.md`，核对轮次顺序、角色标注、正文保真与文件名。
3. 在流式首帧到达但未结束时导出一次，再点「停止本地接收」后导出；查看上游中断的失败轮次后导出；分别核对「生成中」「已停止」「失败」标注与已到片段。
4. 清空后空会话点击导出，确认提示「当前会话没有可导出的对话」且无文件；在浏览器页面上下文注入一次 `URL.createObjectURL` 失败，确认提示「导出失败，请重试」、无下载、会话/Key/输入保留，恢复后重试内容一致。
5. 分别以 1440、1280 和 390 视口确认按钮可见可点、操作区换行且无页面级横向溢出。

自动化复现：`make verify-change`（固定增量回归），或 `make browser-quick`（真实 Go 服务 + 受控上游三视口旅程）。两者均需本地可绑定回环端口与 Node 依赖。

### 实际执行结果（同版候选）

被验版本：基线 `main` `ff6fa47e778b8d8851ff3a1791a6784644e1f069`；候选 review candidate `6ae3b22ea2e2379c6bf9b79324a2634fce2944df`，与工作区 4 个产品/测试文件逐字节一致；`working_tree_sha256=ff52283c821e6931aa07a4bd929fbba4f57260a0b568733aaba1d9b29642897f`（files=254，Go 1.27.4、Node 26.13.0、Playwright 1.59.1、Chromium 147.0.7727.15）。tests 节点回执 `source_unchanged=true`、`candidate_unchanged=true`。

| 门禁 | 回执 / 证据 | 结果 |
|---|---|---|
| 固定增量回归（tests 执行 6） | `make verify-change`，回执 `test-results/verification/20261202T172200Z-4218379182`；摘要见 [verification-receipt-excerpt.txt](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/qa/evidence/verification-receipt-excerpt.txt) | **exit 0**，`GATE_END exit=0 failed_commands=0`；选中 `core`、`node-frontend`、`node-react-components`、`browser-console-quick` |
| `core` | `make format-check` / `vet` / `build` | 各命令 exit 0 |
| `node-frontend` | `node --test tests/browser/*.test.mjs` | exit 0，70 个顶层用例通过 |
| `node-react-components` | `make console-test`（build + errorcodes + tsc + 全量 vitest） | exit 0，22 个测试文件 / 123 个顶层用例通过；`playground.test.tsx` 22 个（含新增 9 个导出用例） |
| `browser-console-quick` | `go run ./tests/browser -quick` | 1280/1440/390 三视口全部 `passed`；真实 Go 服务（in-process production handler）+ 受控上游；真实 `download` 事件与文件字节断言覆盖顺序、隐私、pending/stopped/failed、空态与失败恢复 |
| 架构审查（code_review 执行 7） | 基线 `ff6fa47`，候选 `6ae3b22`；[回执摘要](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/qa/acceptance.md) | `archcheck` exit 0；2 个生产改动文件，`architecture_model_status=no_findings`、`regressions=0`、`baseline_findings=0`、`advisories=0`、`unresolved=0`、`model_called=true`（1/1）、`source_unchanged=true` |
| 独立 QA（qa 执行 8） | [验收报告](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/qa/acceptance.md) | **Go**，AC-1～AC-6 全部通过，无 P0～P3 缺陷、无阻塞 |

独立 QA 在同一候选上的补充实测：

- 项目浏览器工具重新执行 `console-real-go-ui`，1280/1440/390 三视口全部通过；导出诊断 `empty_notice/two_turns/privacy/pending/stopped/failed/failure_recovery=true`（[日志](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/qa/evidence/qa-browser-run.log)）。
- 用 esbuild 直接打包候选 `playground-export.ts`，以脱敏受控夹具调用渲染器，9 项断言全部通过：顺序/角色、Unicode/emoji/围栏/Markdown 保真、三种非完成状态、空回复无占位、额外配置/调试字段被忽略、文件名模式（[日志](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/qa/evidence/independent-check.log)）。样本 [qa-export-sample.md](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/qa/evidence/qa-export-sample.md) 为 714 字节、UTF-8 无 BOM，sha256 `a2097bc264d05655212905428c169c7a73f80bfd1bc1e12d16551dc066e1516b`。

测试数量口径：只计回执中的顶层测试与测试文件；`node --test` 的 70 个顶层用例、vitest 的 123 个顶层用例（22 文件）不重复计入子用例；浏览器套件按视口计，`console-faults` 的 4 个子用例与重复日志行不另计为顶层用例。

## 改动前后

截图均来自真实 Go 服务 + 明确标注的受控测试上游（`controlled_http_not_supplier`，临时 SQLite，非真实供应商）：1440 视口，整页 1440×1652，主题「跟随系统」实际渲染浅色，平台管理员 / 租户 `Team 1440` / 模型 `model-1440`，系统提示词 `controlled system prompt`；测试数据为两轮受控 SSE 对话，用户消息 `controlled playground turn one` / `controlled playground turn two`，模型回复均为 `controlled SSE response`。改动前为基线 `ff6fa47`，改动后为候选 `6ae3b22`；除新增按钮外场景与消息数据一致（每次运行生成的 Request ID 不同，属运行标识，不是数据差异）。

| 场景 | 改动前（基线 `ff6fa47`，1440） | 改动后（候选 `6ae3b22`，1440） | 独立 QA 同场景复核（候选，1440） |
|---|---|---|---|
| 调用测试操作区与两轮对话 | ![改动前：发送、停止、重发、清空四个按钮，无导出入口](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/development/evidence/playground-export-before-1440.png?raw=true) | ![改动后：清空对话右侧新增「导出 Markdown」按钮，其余布局与消息区不变](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/development/evidence/playground-export-after-1440.png?raw=true) | ![独立 QA 1440：同一候选与受控两轮场景下的「导出 Markdown」按钮](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/qa/evidence/qa-playground-export-1440.png?raw=true) |

390 视口独立 QA 复核（候选，390×1813 整页，同一受控两轮场景；操作区自动换行，「导出 Markdown」可见可点，页面无横向溢出）：

| 视口 | 截图 | 说明 |
|---|---|---|
| 390 | ![独立 QA 390：操作区两行排列，导出按钮可见，消息与日志完整](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/qa/evidence/qa-playground-export-390.png?raw=true) | 真实 Go 服务 + 受控上游，临时 SQLite；侧栏收起，按钮与两轮对话可读 |

## 说明与限制

- **受控测试上游，不是真实供应商证据**：浏览器旅程与截图使用隔离回环测试上游（`provider=controlled_http_not_supplier`），只证明页面、下载与状态标注行为；真实供应商响应与生产部署未验证，也不在本项范围。
- **QA 环境限制（不影响结论）**：QA 本机另起 Chromium 重放 Unicode 下载被沙箱拒绝（Mach port `Permission denied`），未在 QA 会话内二次重放；Unicode 保真由组件测试、候选渲染器独立 UTF-8 字节断言、以及同一导出函数在真实 Chromium 下载路径（ASCII 正文）共同覆盖，风险低且已记录在 [验收报告](https://github.com/big91987/model-relay/blob/workflow/8354feb2d00e0ceb9851d594aa439293/docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/qa/acceptance.md) §5。
- **选测解释**：实际命中 `browser-console-quick` 而非单独的 `browser-console-one-width`，前者已覆盖 390/1280/1440 三视口，属等价且更广的覆盖；未改 `tests/browser/**/*.go`，故未触发 `go-tests-browser`，本次也无 Go 行为变化。
- **纯前端、无持久化**：导出只读取当前页面内存中的 `rounds`；刷新或切页即清空，不恢复、不新增服务端聊天历史或导出接口；不支持格式选择、部分轮次、剪贴板或分享链接。
- **隐私边界**：文件仅含消息正文、角色与固定结构文本；配置侧 Key、系统提示词、模型别名与参数、上游凭据、请求 ID、用量/耗时、租户/用户标识一律不写入。用户主动输入正文的敏感文本按原样保留，这是可见对话内容而非配置泄漏。
- **失败语义**：空回复不写正文，也不写「正在调用…」「（无文本输出）」占位；失败原因取页面已显示文本（如「上游响应不符合协议」），不含请求元数据。

## 待确认事项

- **PR 与合并**：本 PR 由平台连接器创建，创建不代表已合入或已部署；合并由平台/人工按流程执行。合并前若 `main` 前移，应以最新基线重新执行 `make verify-change` 与架构审查。
- **Issue 回写**：本 PR 完整交付 #169，正文含 `Closes #169`；#96 与批次 #81 的总体验收不在本 PR 声明完成。
- **范围外未验**：真实供应商调用、生产部署、跨刷新会话恢复、导出格式选择与部分轮次导出均未实现、未验收，不构成当前阻塞。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
