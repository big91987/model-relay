# 实现说明：将当前 Playground 对话导出为 Markdown（Issue #169）

- Run：`8354feb2d00e0ceb9851d594aa439293`；节点 development；执行 5；日期 2026-12-03。
- 基线：`main` `ff6fa47e778b8d8851ff3a1791a6784644e1f069`（第 14 项 PR #168 已合入）。
- 设计输入：`docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/design.md`。
- 结论：实现完成，可进入自动化回归。纯前端增量，无 Go、接口、存储、权限或依赖变化。

## 1. 改动文件

| 文件 | 改动 |
|---|---|
| `web/src/features/playground-export.ts` | 新增功能内模块：`renderPlaygroundMarkdown`（纯序列化，只读 user/assistant/status/errorText/errorHint）、`playgroundMarkdownFilename`（`playground-YYYYMMDD-HHmmss.md`）、`savePlaygroundMarkdown`（Blob + anchor，失败抛给页面）。 |
| `web/src/features/playground.tsx` | `#call-form .actions` 新增 `type="button" id="call-export"`「导出 Markdown」；点击先清提示，空会话提示「当前会话没有可导出的对话」，否则本地下载，异常提示「导出失败，请重试」；不读写 busy/controller/rounds 以外的配置。 |
| `web/tests/playground.test.tsx` | 新增「Playground 导出 Markdown」9 个用例：顺序/角色/文件名、Unicode 与 Markdown 保真、流中快照、停止、失败、待首帧 pending、隐私、空态、受控下载失败与恢复。 |
| `tests/browser/console.mjs` | `console-real-go-ui` 旅程扩展：真实下载事件读字节；空态无下载；两轮顺序与隐私；重复导出一致；注入 `URL.createObjectURL` 失败再恢复；pending/stopped/failed 状态导出；断言导出不新增 `/v1` 或 `/admin/api` 请求、上游 `dispatches` 不变。 |

未改动：Go 代码、`tests/browser/console.go` 夹具、`architecture.json`、CSV 导出与视频下载、`web/src/shared/**`。

## 2. 关键实现决定

- Markdown 契约按设计 §3：`# Playground 对话`、`## 第 N 轮`、`**用户**`/`**模型**` 紧邻原文字节；`complete` 无状态块，`pending`/`stopped`/`failed` 分别写 `> 状态：生成中`、`> 状态：已停止（费用可能待确认）`、`> 状态：失败（errorText[；errorHint]）`。
- 空 assistant 不写正文，也不写「正在调用…」「（无文本输出）」；序列化零转义、零 trim、零解析，空行与代码围栏原样保留。
- 序列化输入类型只含五个可见字段，不 spread、不读取 requestId/usage/durationMs/model/key/system，从类型上固化隐私白名单。
- 导出同步、纯本地：不调用 fetch/管理 API、不写浏览器存储、不改变发送状态；失败只提示，会话、Key、输入与草稿保留。

## 3. 验收条件 → 测试与结果

| AC | 持久测试/旅程 | 本地结果 |
|---|---|---|
| AC-1 页面顺序 + 角色 | `web/tests/playground.test.tsx`「按页面可见顺序导出完成轮…」；`tests/browser/console.mjs` `playground-export-two-turns-*`（真实下载字节，轮次顺序与角色标注） | 通过（组件 22/22；浏览器 390/1280/1440） |
| AC-2 Unicode/Markdown 保真 | 组件「中文、emoji、代码块与原有 Markdown 内容逐字保留」（含 emoji、空行、行内代码、含反引号围栏、`<tag>`、`&`，断言无 HTML 转义/压缩） | 通过 |
| AC-3 生成中/已停止/失败状态 | 组件「流式进行中导出…」「停止的回复…」「失败的回复…」「待首帧的生成中轮…」；浏览器 `playground-export-pending-*`、`playground-export-stopped-*`、`playground-export-failed-*` | 通过 |
| AC-4 隐私与元数据排除 | 组件「只导出可见对话…」（Key/系统提示词/模型/请求 ID/用量/耗时/存储写入均不出现）；浏览器同场景断言 Key、系统提示词、模型别名、两个 request ID、tokens/请求/耗时缺失 | 通过 |
| AC-5 空会话与失败可恢复 | 组件「空会话提示…」「受控下载失败…可重试、继续对话」；浏览器空态无下载、注入 createObjectURL 失败后无文件且会话保留、恢复后重试内容一致并继续查看同 ID 日志 | 通过 |
| AC-6 固定回归 + 架构审查 + 独立 QA | `make console-test`、`node --test tests/browser/*.test.mjs`、`make format-check/vet/build`、`make architecture-check`；`make verify-change` 由自动化回归节点在宿主执行 | 本地定向检查通过；`make verify-change` 待宿主 |

修复前验证：把 `web/src/features/playground.tsx` 临时还原为基线版本后运行新增用例，9 个导出用例全部失败（无导出入口/接口），恢复实现后 22/22 通过；断言不是只随实现同义反复。

## 4. 本地已执行检查

| 命令 | 结果 |
|---|---|
| `./node_modules/.bin/vitest run --config web/vite.config.ts web/tests/playground.test.tsx` | 22 passed |
| `make console-test`（console-build + errorcodes + tsc + 全量 vitest） | 22 files / 123 tests passed |
| `./node_modules/.bin/tsc --noEmit -p web/tsconfig.json` | exit 0 |
| `node --test tests/browser/*.test.mjs` | 70 passed |
| `make format-check` / `make vet` / `make build` | 通过 |
| `make architecture-check` | `status: conformant`（snapshot `79169b0c…`） |
| 项目浏览器工具 390 / 1280 / 1440（`console-real-go-ui`） | 三个视口均 passed；输出含新增 coverage「markdown export order/privacy/pending-stopped-failed states and empty-failure-recovery」 |

说明：本会话沙箱禁止本地端口监听（`listen tcp 127.0.0.1:0: bind: operation not permitted`），因此 `go run ./tests/browser` 与 `make verify-change` 的浏览器组改由项目已配置的浏览器工具在宿主执行；上述三视口回执即为该入口的实际结果。`make verify-change` 本身仍由自动化回归节点在宿主运行并核对选测覆盖。

## 5. 视觉证据

同一场景（`console-real-go-ui` 完成两轮受控流式对话后的「调用测试」页，1440×900，浅色主题，「跟随系统」）、同一夹具与数据，仅候选差异为新增按钮：

| 版本 | 文件 |
|---|---|
| 基线 `ff6fa47` | `docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/development/evidence/playground-export-before-1440.png` |
| 当前候选（工作区实现） | `docs/workflow/runs/8354feb2d00e0ceb9851d594aa439293/development/evidence/playground-export-after-1440.png` |

复现方式：基线检出后 `make build` 并运行项目浏览器工具 1440 视口，取 `test-results/playground-two-turns-1440.png`；恢复候选后同样构建与运行，取同名截图。截图内 Key 为密码框脱敏显示，系统提示词与正文均为受控测试文本，无真实凭据。

## 6. 待验/后续

- 自动化回归节点执行 `make verify-change`，确认选测命中 `core`、`node-react-components`、`browser-console-one-width`/`browser-console-quick`、`node-frontend`，预期不触发 `go-tests-browser`（未改 Go 夹具）。
- 独立 QA 按同一候选核对真实下载字节、失败恢复与隐私断言，并复核视觉证据。
- 无设计变更需求，无阻塞。
