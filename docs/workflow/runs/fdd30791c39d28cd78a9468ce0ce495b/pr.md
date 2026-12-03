# 【产品功能】视频任务页支持 Seedance 2.0 文生视频与首帧图生视频

此前视频任务页只有 MiniMax 一条路径，想用已获准的方舟账号生成视频的用户没有入口。现在可以在同一页选择「MiniMax」或「Seedance（方舟）」，按所选厂商看到并填写各自适用的参数与约束，提交文生视频或首帧图生视频，并在原任务列表查看厂商、实际模型、进度、失败原因、用量、预览与下载；MiniMax 原有的文生与首帧两条旅程保持可用。

本 PR 承接批次 #81 第 09 项，对应 Issue #159 与原 #90（第 05 项视频任务页已由 #154 合入，本项从 main `e2993ea` 启动）。合并后同时关闭 #159 与 #90。

## 改了什么

### 用户可见

- **厂商选择**：视频页新增「厂商」选择器，模型下拉按所选厂商过滤；同时存在获准的 MiniMax 与 Seedance 模型时可切换。切换会清空上一厂商的专属参数（时长、分辨率、比例、音频），提示词与首帧保留并在提交时按新厂商复核，避免把一方的非法参数发给另一方。
- **按厂商的参数与提示**：Seedance 显示 `480p/720p/1080p/4k`、比例枚举（含 `adaptive`）、生成音频、时长 4–15；提示词显示 12000 码点传输上限并提示官方建议约 500 汉字/1000 英文词（仅建议，不做硬拒绝）。MiniMax 保持 `480P/768P/2K`、自由 `W:H` 与 7000 字符上限。首帧图片按厂商显示边界：MiniMax 256–5760px，Seedance 300–6000px、≤30MiB、宽高比 0.4–2.5，并说明 Ark 的 BMP/TIFF/GIF/HEIC/HEIF 不在本地上传范围。
- **任务列表与详情**：新增厂商列；详情显示厂商、实际远端模型（如 `doubao-seedance-2-0-260128`）、厂商任务 ID、厂商原始状态、最近状态变更与操作标识。用量按厂商原始单位展示：Seedance 为 token，MiniMax 为秒，未知显示「未知」，不做跨单位换算；费用两厂商均显示「未知」。
- **失败与不可用提示**：新增中文原因「供应商任务已超时」（`expired` 映射为终态失败并停止轮询）与「供应商模型不可用」；内容拒绝、鉴权失败、限流、参数无效等沿用既有中文纠正路径。厂商混配、未配置或远端模型不符合固定值的视频模型不进入可选项，页面提示到「模型托管」修正，不注入演示任务。
- **MiniMax 与相邻能力保留**：MiniMax 文生/首帧旅程、语音合成、Playground 仅 chat 等既有断言与三视口行为不变。

### 后端、协议与存储

- **厂商归属**：上游（服务）新增 `provider` 声明（`minimax` / `seedance`）；视频模型要求所有候选同厂商，混配在写入与提交两处拒绝；Seedance 路由的远端模型必须精确为 `doubao-seedance-2-0-260128`，不做静默改写。目录只投影厂商明确的视频模型，空厂商按不可用呈现。
- **schema 9**：新增 `upstream.provider`、`video_tasks.provider`、`video_tasks.usage_tokens`。`init` 直接建 9；`upgrade` 支持 schema 1–8 → 9（9 只做 ALTER，不重建 `models`；5–8 仍按原规则重建），迁移先备份、失败保留源数据；`serve` 只接受恰好 9；备份/恢复白名单为 1–9。旧上游与旧视频任务默认 MiniMax，既有模型稳定标识、语音/字符账本与计费路径不受影响。
- **方舟适配器**：新增第二套 `videoProvider` 实现，创建 `POST {base}/contents/generations/tasks`（文生为 text 项，首帧追加 `role=first_frame` 的 `image_url` 项），查询 `GET .../tasks/{id}`；保存厂商任务 ID，状态 `queued/running/succeeded/failed/cancelled/expired` 映射到统一产品状态；成功后尽快取回产物字节入库，不持久化带签名链接。MiniMax v2 协议保持独立。
- **复用既有任务口径**：幂等操作标识（同一操作至多一个厂商任务）、`create_unknown` 安全读回、服务端轮询、刷新/重启恢复、失败后原任务回填、预览/下载权限与租户隔离均沿用，并对两厂商成立。
- **写入门禁**：架构审查后，模型编辑与「从服务导入」的视频模型写入收敛到单一应用操作 `videoModelWriteGate`（`internal/relay/video_configuration.go`），handler 只做传输映射；行为与错误码不变。

### 测试与核验入口

- 新增 `internal/relay/video_seedance_test.go`：schema 8 → 9 迁移守恒（旧上游/旧任务默认 MiniMax、MiniMax 秒用量保留、稳定标识与语音账本不变）、Seedance 文生/首帧旅程、图片边界、创建结果未知与载荷契约、`expired`/失败映射、厂商绑定在编辑上游后仍保留。
- `tests/browser/console.mjs` 扩展现有 `console-real-go-ui`：厂商选择与参数域、Seedance 文生/首帧→轮询→成功→预览→下载（断言固定模型、创建计数、下载字节 sha256）、280px 图片本地拒绝、防重、内容拒绝/模型不可用/`expired`、刷新查回；同时保留 MiniMax 文生/首帧与语音旅程。
- `tests/realprovider`：真实入口 `TestRealProviderSeedanceVideo`（模型固定，缺引用时 Skip + Blocked 报告），并修复二进制构建目录与登录 `Origin` 两个入口问题；`tests/change-rules.json` 新增受控组通过后才执行的 `real-seedance-private` post 组。
- `web/tests/videos.test.tsx` 覆盖厂商切换、参数域、空态与用量展示；`tests/errorcodes` 覆盖 129 个返回码。

## 如何验证

### 复现步骤

1. **管理员配置**：在「供应商与服务」新增一个显式声明 `provider=seedance` 的服务（地址指向方舟 API，凭据只存服务端）；在「模型托管」创建 `kind=video` 模型，候选远端模型填 `doubao-seedance-2-0-260128`，并授权目标租户。MiniMax 视频模型按原方式保留。
2. **提交文生视频**：进入「视频任务」→ 厂商选「Seedance（方舟）」→ 选择已授权模型 → 输入提示词，按需选择时长/分辨率/比例/音频 → 提交。列表出现 Seedance 行，创建调用恰好一次；详情显示厂商、实际模型、厂商任务 ID 与原始状态。
3. **提交首帧图生视频**：上传合法首帧图片（Seedance 边界内）后提交，详情显示「首帧图生视频」；替换为 280px 等越界图片时本地拒绝且不触达供应商。
4. **查看结果**：等待轮询到成功 → 预览 → 下载；核对下载字节与入库产物摘要一致。刷新页面或重启服务后任务与产物仍可查回；重复提交同一操作不会产生第二个厂商任务。
5. **仓库验证**：宿主执行 `make verify-change`（本 Run 的自动化回归节点入口）；研发/QA 的定向命令与浏览器旅程见下方结果表。

### 实际执行结果

| 检查 | 版本 / 回执 | 实际结果 | 证据 |
| --- | --- | --- | --- |
| 固定回归 `make verify-change` | 基线 `e2993ea`；候选工作树 `9db010d2…c037c0d`，tree `f815292d…`；tests 执行 32，回执 `20261203T044601Z-1487083989` | 4 组全部 exit 0（full-quick 338s、tests/browser 20s、tests/realprovider 4s、internal/relay 670s）；`./internal/relay` 的 `-v` 原始日志含 728 条 `--- PASS`（271 条顶层 + 457 条子用例/嵌套）、0 条 `--- FAIL`（无重复失败或错误行）、1 条显式 SKIP（`TestConsoleClockRecoveryWorker`，自述仅用于隔离子进程）；`source_unchanged=true`；post 组 `real-seedance-private`、`real-speech-private` 均为 `not_run/private_config_absent`，未产生真实付费任务 | [固定回归摘录](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/qa/evidence/qa34-fixed-regression-excerpt.log) |
| 正式架构审查 | code_review 执行 33，候选 `2820fddd…`（tree 与当前工作树一致），base `e2993ea` | `changed_paths=21`；findings / regressions / advisories / unresolved / baseline_findings 均 0；`architecture_model_status=no_findings`；model 1/1；archcheck exit 0；上一轮 `saas_responsibilities` finding 已收敛 | [QA 报告 §2](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/qa/report-qa34.md) |
| QA 独立浏览器旅程（项目浏览器工具，scope=default） | qa 执行 34；真实 Go 服务、schema 9、隔离临时库/临时目录/随机端口、受控上游 `controlled_http_not_supplier` | 1280 / 1440 / 390 三视口全部 `result=passed`；`console-real-go-ui` 覆盖 Seedance 文生与首帧 → 轮询 → 成功 → 预览 → 下载（固定模型、创建计数、下载 sha256）、参数域、280px 图片本地拒绝、防重、内容拒绝/模型不可用/`expired` 中文原因、刷新查回；既有 MiniMax 两条旅程与语音旅程通过；390 无横向溢出 | [浏览器日志](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/qa/evidence/qa34-browser-controlled-default.log) |
| QA 定向 Go 检查 | 同候选 | 视频域 6 个契约/迁移用例 PASS；`cmd/model-relay` 5 个契约用例 PASS（`TestCLIInstallationCommands` 因沙箱禁止 loopback 监听未执行）；`tests/realprovider` 3 个入口/引用回归 PASS；错误码 129 | [独立检查日志](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/qa/evidence/qa34-independent-checks.log) |
| 真实方舟账号核验（AC-8.1） | tests 执行 29 post 组；报告 SHA256 `a4a01ec142a1b6d9b17a757a606aa6cb59919b29416111c5faaa9ab4fbd5aedb`；归属候选 `f869c0da…` | 文生与首帧图生各发起一次，模型均为 `doubao-seedance-2-0-260128`，两次终态 `succeeded`；实报用量各 108900 token；产物分别 2,237,111 / 1,634,363 字节，sha256 已入库核对，预览/下载可用；费用按产品口径「未知」。**该回执属于前候选，不是当前候选的同版真实通过**（边界见下） | [脱敏真实报告](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/development/evidence/real-seedance-29.md) · [QA 归属核对](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/qa/evidence/qa34-real-evidence-attribution.md) |

说明：固定回归与架构审查是本 Run 宿主节点执行的回执，不是 GitHub CI；QA 的 Bash 会话同样禁止 loopback 监听，监听型 Go 用例由宿主固定回归执行，浏览器旅程由项目浏览器工具在隔离服务外执行，均不属于产品缺陷。

### 改动前后

同场景、同视口的前后截图（研发交付、QA 已核对）：

| 场景 | 改动前：仅 MiniMax 可用 | 改动后：同页选择 Seedance |
| --- | --- | --- |
| 视频页 1280px | ![改动前 1280](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/development/evidence/video-page-minimax-only-1280.png?raw=true) | ![改动后 1280](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/development/evidence/video-page-seedance-1280.png?raw=true) |
| 视频页 390px | ![改动前 390](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/development/evidence/video-page-minimax-only-390.png?raw=true) | ![改动后 390](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/development/evidence/video-page-seedance-390.png?raw=true) |
| 任务列表 1280px | — | ![Seedance 任务列表](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/development/evidence/video-tasks-seedance-1280.png?raw=true) |

- **版本**：候选工作树 `9db010d201f83e1b39b0b38ebf25d8e5717df44394e5985bff16b2b43c037c0d`（tree `f815292d8189f2ff47afc68289e144fb3f1a803b`，基线/HEAD `e2993eaf02d033fa2aab982c3f6abfb5f1efc558`），schema 9。
- **视口与主题**：1280px、390px；控制台浅色主题（页头「跟随系统」，Chromium 解析为 light）。
- **测试数据**：受控上游 `controlled_http_not_supplier`（显式标注，非真实供应商）；隔离临时库/临时目录/随机端口；租户 Team 1280 / Team 390；MiniMax 模型 `video-1280`，Seedance 模型 `seedance-1280` 且固定远端模型 `doubao-seedance-2-0-260128`；提示词为受控测试字符串，首帧为受控生成的 PNG；截图不含凭据、完整提示词或图片原文。
- 改动前为同候选同一旅程、仅授予 MiniMax 模型阶段；改动后为同页添加并选择 Seedance 模型阶段，因此对比的是厂商能力与按厂商参数，而不是整站重做。

QA 在 1280 / 1440 / 390 三视口另存的独立截图：

| 场景 | 截图 |
| --- | --- |
| Seedance 表单 1280px | ![QA Seedance 1280](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/qa/evidence/qa34-video-form-seedance-1280.png?raw=true) |
| Seedance 表单 1440px | ![QA Seedance 1440](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/qa/evidence/qa34-video-form-seedance-1440.png?raw=true) |
| Seedance 表单 390px | ![QA Seedance 390](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/qa/evidence/qa34-video-form-seedance-390.png?raw=true) |
| Seedance 任务列表 1280px | ![QA 任务列表 1280](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/qa/evidence/qa34-video-tasks-seedance-1280.png?raw=true) |
| Seedance 任务列表 390px | ![QA 任务列表 390](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/qa/evidence/qa34-video-tasks-seedance-390.png?raw=true) |
| MiniMax 对照 1280px | ![QA MiniMax 1280](https://github.com/big91987/model-relay/blob/workflow/fdd30791c39d28cd78a9468ce0ce495b/docs/workflow/runs/fdd30791c39d28cd78a9468ce0ce495b/qa/evidence/qa34-video-minimax-1280.png?raw=true) |

## 说明与限制

- **真实方舟证据层级（AC-8.1）**：执行 29 的真实文生与首帧各一次确实成功，但该回执归属前候选 `f869c0da…`（275 文件，源码摘要 `0c340086…`）。当前候选相对它只有视频模型写入代码归属的调整（`configuration.go` → 新增 `video_configuration.go`），`video_provider.go`、`video_worker.go`、`video_api.go`、`video_store.go`、`video_schema.go`、`video_policy.go` 逐字节零差异；写入行为有同版受控用例与全量回归覆盖。按使用者口径「每模式仅一次真实付费请求」，私有引用已归档，本轮未补发、未重复计费，因此**不把该结果表述为当前候选的同版真实通过**；是否补发同版真实请求由使用者决定，QA 判定差异不实质影响真实覆盖、无新增待验 AC。
- **受控与真实分开**：受控上游 `controlled_http_not_supplier` 只证明产品行为，不充当真实供应商结论；真实账号结论只到「两条任务最终 succeeded」。
- **费用与进度口径**：原真实报告没有厂商金额，产品费用口径保持「未知」，不从 0 或估算补齐；报告只有两次终态，没有供应商中间状态序列、厂商任务 ID 原值或带签名链接。受控旅程覆盖的排队→处理中→成功、失败、`expired` 与 5xx 保持最后状态，单独作为受控证据陈述，不当作真实账号的中间进度。
- **未执行项**：当前候选的同版真实方舟请求；MiniMax 真实供应商重验（本项只要求 Seedance）；`TestCLIInstallationCommands`（Bash 沙箱禁止 loopback 监听）；真实路径未经过「模型编辑」（编辑与创建共用同一 `videoModelWriteGate`，见 O-7）。
- **P3 观察项（不阻塞）**：O-1 `cmd/**` 改动只拉入 full-quick，`cmd/model-relay` 包测试不在选组内，QA 已独立补跑；O-2 浏览器旅程不重启服务，重启不变量由 Go 用例覆盖；O-3 Seedance 未知原始状态共享 5xx 轮询夹具；O-7 视频模型编辑无单独持久用例。上一轮 D-1、O-6 已关闭。
- **待处理**：本 PR 需完成正式合并；合并前保持 #159 与原 #90 开放，合并后按 `Closes` 同时关闭。提交、推送、PR 与 Issue 回写由平台执行；本 PR 的创建不代表验证通过或已合入。

Closes #159
Closes #90

🤖 Generated with [Claude Code](https://claude.com/claude-code)
