# 【产品功能】支持文字描述设计音色并选用朗读新文本

此前语音页只能使用系统音色或授权样音复刻的音色，无法用一段文字描述生成新音色。现在已获授权的租户用户可以在正式语音入口输入描述与试听文本、提交一次明确的设计生成，查看真实状态并在产品内试听，显式选定候选后再另行提交一段新文本用该音色朗读；设计、试听与新合成各自留下独立请求与费用记录，浏览、刷新、试听、选定都不会触发额外生成或计费。

Closes #184

承接关系：这是批次 #81 的第 23 项，接续原需求 #104，复用已合入的 MiniMax 文本转语音及既有系统/流式/后台长文本/授权样音能力；本 PR 完整交付 Issue #184。

## 改了什么

### 能力登记与正式入口（AC-1）

- 新增模型级“文字设计音色”能力登记，默认关闭，与声音复刻分别开关；可登记运营者已核对的上游候选，并配置可空的“每音色设计单价”（`0` 为显式免费，与空值不同）。接口为 `GET/PUT /admin/api/models/{alias}/speech-design`，模型托管界面新增配置编辑器。
- 控制台只在当前租户 Key 可用且已授权、模型为 `kind=speech`、能力开启、候选可用、字符价已发布时允许提交；不满足时显示具体中文原因与恢复入口，不注入演示候选、不自动回退系统/复刻音色。

### 设计与试听（AC-2、AC-3）

- 语音页新增独立「文字设计音色」卡片：描述（产品上限 2,000 码位）、试听文本（厂商公开上限 500 码位，实时计数）、可选显示名；超限在本地提示，服务端重算码位后于触达厂商前拒绝，不截断。
- 先受理、再由有界 worker 触达上游：受理事务写请求、设计记录（`accepted`）、共享受理/预算预占、价格快照与加密文本；worker 每轮单次调用 `POST /v1/voice_design`。描述与试听文本在调用开始前清空密文，不进入页面、日志、导出或证据。
- 结果三分法：仅 HTTP 2xx + `base_resp` 业务成功 + 非空合法 `voice_id` 为成功；明确拒绝为失败；超时、断连、不可判断 5xx、缺字段、出站与落库之间重启为「设计结果未知」，持久化且不自动重发。
- `trial_audio` 只在服务端按十六进制解码，校验为可播放 MP3/WAV/M4A 且 ≤20 MiB 后保存为受控 BLOB；浏览器只访问产品音频端点。解码失败/缺失/超大时设计仍成功，只把试听标为暂不可用，候选仍可选定并通过合成试听。

### 显式选定、合成与删除（AC-4、AC-6）

- 每个创建者+模型只有一条当前选定；选定/改选是独立产品操作，不调用厂商、不生成音频、不写请求或费用，并记录操作者与时间。未选定、已删除、删除未知、失败、未知候选不得合成。
- 合成必须由用户另行提交：固定使用候选绑定的上游/模型与确切 `voice_id`，不参与通用候选路由或故障切换；本期设计音色只开放即时同步生成，流式/后台长文本在服务端触达上游前以 `voice_mode_unsupported` 拒绝。
- 删除仅创建者可发起，固定 `voice_type=voice_generation` 与确切 `voice_id`；成功、明确失败（仍可用）、结果未知（禁止选定/合成）三态可观察；删除“未找到”不自动等同未创建或已删除；`voice_id` 不复用。

### 费用、隔离与存储（AC-5、AC-7、AC-10）

- 设计请求按试听字符回执写 `speech_design_preview`，配置的每音色单价写独立 `speech_design_voice_fee`；无回执保持待确认，同时展示“单价已配置”与“试听字符费未知”，不写 0、不用输入字符数冒充。后续合成沿用既有字符计费。
- 设计候选、选定、使用与删除按“租户 + 创建者”隔离；同租户其他用户与他租户统一拒绝，厂商命中为 0；请求/费用沿用既有账本可见性。
- schema 11→12 新增四张语音设计表，沿用显式升级、备份、失败保留与六个生命周期命令，迁移不回填演示数据；设计试听与合成音频各自默认保留 24 小时。
- 新增 `internal/relay/speech_design_*.go`、`speech_private_voice.go` 与前端 `web/src/features/speech-design.tsx`；私有音色目录只做编排，设计与复刻各自持有查找、归属、删除类型、标识占用与补录规则。

## 改动前后

同场景：真实 Go 生产处理器 + 隔离 SQLite（改动前 schema 11，改动后 schema 12）、`#/speech` 语音页、浅色主题、简体中文、管理员 `admin`、受控环回测试上游 `controlled_http_not_supplier`（显式测试替身，非真实供应商）；改动后已生成 1 个 `ready` 设计候选并可取回试听。截图不含描述/试听原文、十六进制音频、凭据或本机路径。

| 视口 | 改动前：main `f4a9f8c`（schema 11，仅系统/复刻音色） | 改动后：候选（schema 12，独立设计卡片与第三种音色来源） | 独立 QA 同场景复核（执行 31） |
|---|---|---|---|
| 1280 桌面 | ![改动前-1280](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/development/evidence/before-speech-page-1280.png?raw=true) | ![改动后-1280](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/development/evidence/after-speech-design-1280.png?raw=true) | ![QA-1280](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/qa/round-31/evidence/qa-screenshot-speech-design-1280.png?raw=true) |
| 1440 桌面 | 未采集同基线截图（基线只用 1280 记录页面状态） | ![改动后-1440](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/development/evidence/after-speech-design-1440.png?raw=true) | ![QA-1440](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/qa/round-31/evidence/qa-screenshot-speech-design-1440.png?raw=true) |
| 390 窄屏 | 未采集同基线截图（基线只用 1280 记录页面状态） | ![改动后-390](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/development/evidence/after-speech-design-390.png?raw=true) | ![QA-390](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/qa/round-31/evidence/qa-screenshot-speech-design-390.png?raw=true) |

研发交付与独立 QA 的 1280 前后图同场景同布局；1440/390 为补充视口证据。独立 QA 另核对基线无设计区、候选有候选/记录/费用与“我的设计音色”来源。

## 如何验证

候选工作区 `working_tree_sha256=7d7e2ba31b9e00949f8968d76d8151e823e0403ad3d3c897f46c2cb13b93b521`，与固定回归回执 `source_before/after`、架构审查候选及独立 QA 逐文件核对一致（28 个变更路径无差异；12 个新增产品/测试文件 `git hash-object` 相同）。

1. **项目固定回归**（tests 执行 29，`mode=reused original_seq=22`，`fixed_test_input=c9f46e4d…`，基线 `f4a9f8c`）：`make verify-change` 实际执行，`exit_code=0`、`gate_exit=0`、`failed_commands=0`，`candidate_unchanged/source_unchanged=true`；日志 0 条 `--- FAIL`，1 条既有隔离子进程 `TestConsoleClockRecoveryWorker` SKIP。分组全部通过：`full-quick` 7m47s、`go-tests-browser` 23s、`go-tests-realprovider` 4.5s、`go-relay`（整包 `go test -race ./internal/relay`）17m55s，总 gate 26m15s。回执 `test-results/verification/20261204T124828Z-588585410`；核对摘要见 [candidate-and-gates.log](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/qa/round-31/evidence/candidate-and-gates.log)。
2. **架构审查**（code_review 执行 30，复用执行 23 的模型结论，候选 `c1bf205c11fa7df9cbe4f37db9bf0974ca4a736c`）：`architecture_model_status=no_findings`、`regressions=0`、`baseline_findings=0`、`advisories=0`、`unresolved=0`、`changed_paths=28`、`source_unchanged=true`、`model_called=false`、`model_reused_from=23`，archcheck exit 0。独立 QA 本机复跑 `make architecture-check` 得到 `status=conformant`、`snapshot=816a974c…`，与模型审查快照相同；执行 20 的两条 finding 已由执行 21 修复关闭（[review-evidence-21.md](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/development/review-evidence-21.md)）。
3. **独立验收**（qa 执行 31，同一候选）：结论 **通过（Go）**，AC-1～AC-10 在受控范围通过，无未关闭 P0/P1/P2；报告 [acceptance-report.md](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/qa/round-31/acceptance-report.md)。QA 独立执行：
   - 22 个设计/私有音色/reconciliation Go 顶层用例及全部子用例 PASS（13.9s），覆盖拒绝矩阵、幂等/在途收敛、失败与未知矩阵、试听失效、删除三态、费用/额度释放、隔离与敏感文本：[go-test-design.log](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/qa/round-31/evidence/go-test-design.log)。
   - React 3 个测试文件 26 个用例通过（其中 `speech-design` 9 个；3.1s），含切换 Key/模型/租户清理、迟到响应丢弃与费用三态文案：[vitest-speech.log](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/qa/round-31/evidence/vitest-speech.log)。
   - 真实 Go 服务浏览器三视口 1280/1440/390 全部通过（105.3s / 104.9s / 105.7s），完成设计配置→创建→试听→显式选定→不同文本合成→删除，并断言试听/选定不增加设计或合成调用：[browser-runs.log](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/qa/round-31/evidence/browser-runs.log)。
   - 三个临时边界探针（源码留证后已删除）：同租户其他开发者读/选定/删除/试听/目录全部拒绝且厂商 0 次，浏览/列表/详情/试听不触发生成，设计音色流式与后台提交均在触达上游前返回 409 `voice_mode_unsupported`；`generating→creation_unknown`、`previewing→ready`、`deleting→delete_unknown` 重启分支不伪造成功、不自动重发、不重复计费。证据：[qa31-probe.log](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/qa/round-31/evidence/qa31-probe.log)、[qa31-restart-probe.log](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/qa/round-31/evidence/qa31-restart-probe.log)、[qa31-async-probe.log](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/qa/round-31/evidence/qa31-async-probe.log)。

本地复现：

```sh
make build          # 锁定安装 + 控制台构建 + Go 二进制
make console-test   # 前端类型、错误码与 vitest
go test -count=1 ./internal/relay -run 'TestSpeechDesign|TestSpeechPrivateVoice'
make verify-change  # 项目固定增量回归（需宿主允许本地监听）
```

真实供应商组需在授权环境提供 `REALPROVIDER_SPEECH_DESIGN_ENV_FILE`（`MINIMAX_API_BASE`、`MINIMAX_API_KEY` 等）后运行 `real-speech-design-private`。

## 说明与限制

- **真实 MiniMax 设计与合成：Blocked / Not Run。** 本轮未读取任何真实凭据，未向 MiniMax 发起设计、查询、删除或合成请求。`voice_design` 账号/模型权限、真实费率与回执字段、`trial_audio` 实际容器/大小、`get_voice(voice_type=voice_generation)` 查询语义、`delete_voice` 的“未找到”语义与 ID 不复用仍需授权环境联调；固定回归的 6 个真实私有组均为 `not_run / private_config_absent`。受控夹具只证明产品协议与状态处理，不冒充真实账号能力。逐项记录见 [real-speech-design.md](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/development/real-speech-design.md)。
- **设计音色的流式/后台长文本本期禁用**：组合能力未经真实账号验证，页面禁用并在服务端触达上游前拒绝；若真实账号确认支持需另立变更。
- **三条 P3 建议（非阻塞）**：同租户其他开发者隔离、设计音色流式/后台拒绝、重启三分支目前由本轮临时探针通过，建议后续沉淀为持久用例。
- **截图宽度观察项**：全页截图像素宽度随内容 `scrollWidth` 变化（1280 视口下为 1296/1297，改动前为 1280；390 视口约 1035），同场景独立复现，三视口旅程均通过滚动区域断言，不计缺陷。
- **发布前核验记录**：此前发布前核验曾因研发交接的前后截图配对元数据不一致被拦截（前图 1 张、后图 3 张）；development 执行 28 已按同场景 1280 前后各 1 张校正交接，产品源码、测试与候选均未改动，随后固定回归、架构审查与独立 QA 在同一候选上完成。
- **沙箱限制**：研发会话禁止本地监听，整包 race 在研发环境曾因命令超时未获得套件结论；该覆盖由固定回归 `go-relay` 组在宿主允许监听的运行时完成（17m55s，exit 0），不作为产品结论替代。
- 设计文档 §6.4 与实现（能力自持 + 目录编排）存在表述差异，已在 [review-evidence-11.md](https://github.com/big91987/model-relay/blob/workflow/79d07006371bf364f097990f8a45f20a/docs/workflow/runs/79d07006371bf364f097990f8a45f20a/development/review-evidence-11.md) 记录，不影响产品验收。
- **待确认事项**：本 PR 完成受控范围内的产品行为与回归，真实 MiniMax 联调需授权环境补充；三条 P3 建议待后续沉淀为持久用例；分支合入待项目维护者确认，本 PR 创建本身不代表已验证或已合入。
- **阶段与等待**：固定回归 gate 26m15s（其中 `go-relay` race 17m55s、`full-quick` 7m47s）；架构审查执行 23 完成模型审查、执行 30 在相同快照上复用；独立 QA 约 19 分钟（Go 定向 13.9s、React 3.1s、三视口各约 105s、探针合计约 4.8s）；真实供应商阶段未启动，等待授权配置。合入时间待平台执行。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
