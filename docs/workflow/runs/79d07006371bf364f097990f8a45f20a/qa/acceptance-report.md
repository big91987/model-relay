# Issue #184 独立验收报告：支持文字描述设计音色并选用朗读

- 日期：2026-12-04
- Run：`79d07006371bf364f097990f8a45f20a`；节点 qa；执行 14
- 仓库/分支：`model-relay` @ `workflow/79d07006371bf364f097990f8a45f20a`；基线 `f4a9f8cc`（main 合入点）
- 候选：工作区 `working_tree_sha256=975b5d11565951c45af733ed6bb445f0495a73fe2940f21391be0ee71fe3342b`；与架构审查候选 `cb5c52bb` 内容一致（19 个未跟踪文件逐文件 `git hash-object` 与候选提交一致）
- 部署制品与环境：项目浏览器运行时启动真实 Go 生产处理器 + 隔离临时 SQLite，schema 12；受控回环上游（`controlled_http_not_supplier`），非真实供应商
- 验收模式：全量验收（本候选首次 QA，跨后端、前端、schema、计费与三视口）
- 结论：**No-Go（暂不通过）**。已验行为未见产品缺陷；阻塞原因是**强制 AC-3/AC-7/AC-9 所需的受控失败、额度恢复与费用证据只在 QA 临时探针中验证，未沉淀为持久回归**，另有多项 AC-1/AC-2/AC-4/AC-5 覆盖缺口。交回研发补测试后重跑固定门禁与同版 QA。

## 1. 结论摘要

- 固定回归（tests 执行 12）与架构审查（code_review 执行 13）均针对**同一候选**通过：固定门禁 exit 0，整包 Relay race 849s 全绿，三视口真实服务旅程全绿，架构 0 回归、0 基线发现、0 未决。
- 我独立重跑了 11 个语音设计/seam 用例、React 语音设计组件用例、三视口真实 Go 浏览器旅程，均通过；关键成功旅程“设计 → 试听 → 显式选定 → 用该音色朗读另一段文本 → 删除”在 1280/1440/390 三视口由同一会话连续完成。
- 我另用临时 QA 探针验证了持久套件未覆盖的分支：明确拒绝落 `failed`、`fee_source=not_charged`、预占释放后新标识可重试成功；传输未知不重试；两个候选可改选。行为符合设计与需求，所以**这不是产品修复请求，而是持久回归缺口**。
- 真实 MiniMax 设计/试听/合成/删除仍为 **Blocked / Not Run**：无授权私有配置，本轮未向任何真实供应商发起请求；受控夹具不冒充真实账号能力。
- 质量趋势：核心成功链与相邻能力稳定；失败/费用/授权分支的自动化证据不足，是本轮主要剩余风险。

## 2. 本轮覆盖

### 2.1 版本与门禁对账

| 项 | 结果 | 证据 |
|---|---|---|
| 固定回归 `make verify-change`（tests 执行 12） | **Pass** exit 0；full-quick 445s、go-tests-browser 28s、go-tests-realprovider 6.5s、go-relay 850.8s；`GATE_END exit=0 failed_commands=0`；无 `--- FAIL`；唯一 skip 为设计内的隔离子进程用例 | `evidence/candidate-and-gates.log`；原始回执 `test-results/verification/20261204T104504Z-2768944009/` |
| 固定回执与当前工作区同版 | **Pass** 回执 `source_before/source_after` 与本轮 `go run ./tests/evidence` 均为 `975b5d11…`；`candidate_unchanged=true` | 同上 |
| 架构审查（code_review 执行 13） | **Pass** candidate `cb5c52bb`、base `f4a9f8c`、`regressions=0`、`baseline_findings=0`、`advisories=0`、`unresolved=0`、模型 1/1、`source_unchanged=true` | `harness-output/review.json`；`evidence/candidate-and-gates.log` |
| 上轮架构发现处置 | **已关闭** 执行 10 的 `saas_responsibilities`/`testability` 两条；`speech_clone_store.go` 对 base 无代码差异；设计/seam 各自持有查询与 schema 门槛 | `development/review-evidence-11.md`；`evidence/candidate-and-gates.log` |
| 真实私有组 | **Blocked / Not Run** 六个 post 组均 `private_config_absent` | 固定回执 `post_groups` |

### 2.2 独立执行（非复用回执）

| 检查 | 结果 | 证据 |
|---|---|---|
| `TestSpeechDesign*` + `TestSpeechPrivateVoiceSeamsStayPerCapability`（11 个顶层） | **Pass** 4.4s | `evidence/go-test-speech-design.log` |
| React `web/tests/speech-design.test.tsx`（6 用例） | **Pass** 3.3s | `evidence/vitest-speech-design.log` |
| 项目浏览器三视口（1280/1440/390，真实 Go 处理器 schema 12） | **Pass** 106.6s / 103.4s / 104.7s；控制台全旅程、设计创建/试听/选定/合成/删除断言均通过 | `evidence/browser-runs.log`；`evidence/qa-screenshot-speech-design-{1280,1440,390}.png` |
| 相邻：schema 升级/备份恢复/安装恢复、复刻授权与后台拒绝、语音权限矩阵 | **Pass**（`TestHTTPRestartAndBackup` 在本轮沙箱因禁止本地监听未启动，见 §5；固定回执同版已通过） | `evidence/go-test-adjacent.log` |
| 部署契约 `TestDeploymentContractAndIdempotentUpgradeCLI`（12 张表/1–11 升级/1–12 备份恢复） | **Pass**（同包 `TestCLIInstallationCommands` 因沙箱禁止监听失败，非产品结论） | `evidence/go-test-cmd-model-relay.log` |
| 前后截图核对 | **Pass** 基线 `f4a9f8c`（schema 11）无“文字设计音色”卡；候选（schema 12）有独立卡片与第三种音色来源；我的 1280 截图与研发 after 图一致，390 记录在带标签的横向滚动区 | `development/evidence/before-speech-page-1280.png`、`after-speech-design-{1280,1440,390}.png`；`evidence/qa-screenshot-*` |

### 2.3 QA 临时探针（只补证据缺口，未改产品）

临时测试 `zz_qa_design_probe_test.go` 在执行后已删除，源码副本见 `evidence/qa-design-probe_test.go.txt`，运行日志见 `evidence/qa-design-probe.log`：

- 明确拒绝（受控 401/业务拒绝）→ 设计 `failed`、`error_code=provider_auth_failed`、`fee_micro_usd=null`、`fee_source=not_charged`；清除拒绝后以新操作标识重试 → `202` 并到 `ready`（预占已释放）。
- 传输断连 → `creation_unknown`、`fee_status=pending`；再次驱动 worker 不增加厂商调用。
- 两个不同 `voice_id` 候选 → 先选 A 再选 B，可用目录的当前选定变为 B，A 的 `selected=false`，选定不调用厂商。

### 2.4 AC 逐条结果

| AC | 结果 | 证据与说明 |
|---|---|---|
| AC-1 能力登记、正式入口与授权边界 | **部分通过（缺口 G2）** | 配置读写/`can_design`/三来源区分/财务与跨租户拒绝/浏览器真实配置旅程均通过；但设计端点缺少“未开启、未登记候选、未定价、非语音模型、未授权/停用 Key、暂停租户、限额”矩阵的持久用例。 |
| AC-2 输入校验、显式提交、幂等与无隐式生成 | **通过（缺口 G4 为组件补充）** | 边界/超限/控制字符命中 0、同标识重放、同内容在途收敛、不同输入冲突、终态后新标识、试听/选定/合成计数均通过；切换租户/Key/模型清空与迟到响应未在 React 用例中覆盖。 |
| AC-3 设计状态、试听与失败/未知恢复 | **部分通过（缺口 G1）** | 成功、试听可回放且不触达厂商、试听损坏/缺失仍可选定合成、缺 `base_resp` 未知、过期 410、重启恢复均通过；业务拒绝/4xx/5xx/超时/缺 `voice_id`/超大试听的持久覆盖缺失，QA 探针已验证拒绝与传输未知行为正确。 |
| AC-4 显式选定并用设计音色朗读不同文本 | **部分通过（缺口 G3）** | 选定免费、重复选定幂等、合成独立请求与 `voice_source=designed`、删除后拒绝、未验证模式在共享入口拒绝（复刻用例覆盖同一 owned 分支）均通过；**改选另一候选**只有 QA 探针验证，持久用例缺失。 |
| AC-5 隔离、隐私与私有内容 | **部分通过（缺口 G4/G5）** | 财务同租户 403/404、他租户管理员按标识 404、投影显式选列不含描述/试听/十六进制、截图无原文与凭据；持久测试未断言“响应/日志/导出不含描述/试听/十六进制”，且同租户其他非财务用户与切换清理未覆盖。 |
| AC-6 删除、未知与保留清理 | **通过** | 删除使用 `voice_id` + `voice_type=voice_generation`、失败仍可用、未知撤销选定并禁止合成、同标识重放不重复调用、新标识重试成功、试听 24h 过期且记录/账务保留、重启恢复均通过。 |
| AC-7 额度、费用与日志一致性 | **部分通过（缺口 G1）** | 成功字符费、显式 0 单价、仅单价无回执、无回执无单价、硬预算 429 命中 0、设计/合成各一条可区分记录均通过；**明确失败的费用记录与额度恢复**、未知设计补录未形成持久用例；QA 探针已验证失败不收费且释放后可重试。 |
| AC-8 受控与真实证据分离 | **通过（真实部分 Blocked）** | 受控夹具显式标注测试上游；真实设计私有组未运行（无私钥配置），报告 `development/real-speech-design.md` 如实 Blocked；未用受控结果冒充真实能力。 |
| AC-9 固定回归、架构审查、独立 QA 与阶段记录 | **部分通过（缺口 G1–G5）** | 固定回归、架构、独立 QA 均同版执行；但实施说明声称的若干断言（隐私、失败矩阵、改选）在持久测试中不存在，AC→测试映射偏粗。 |
| AC-10 相邻能力与数据安全不回归 | **通过** | 固定回执整包 Relay race 全绿；我独立复跑 schema 升级/备份恢复/安装恢复、复刻授权与后台拒绝、语音权限矩阵通过；三视口旅程含 chat/SSE、视频、Playground、Keys、日志、语音/复刻/长文本。 |

## 3. 缺陷及进展

| ID | 等级 | 用户/发布影响 | 复现 | 定位 | 状态 |
|---|---|---|---|---|---|
| **G1** | **P1（阻塞）** | 发布证据不足：明确拒绝、超时/断连、5xx、缺 `voice_id`、超大试听、失败费用与额度恢复没有持久回归；未来改动可能无声破坏“失败不收费/未知不重发”。行为本身经 QA 探针验证正确。 | `go test -run 'TestSpeechDesign' ./internal/relay`：无任何用例设置 `designCode`/`designUnknown`；`TestSpeechDesignFeeMatrixAndQuota` 只覆盖硬预算拒绝，无失败后恢复。 | `internal/relay/speech_design_test.go`、`speech_design_lifecycle.go` 失败分支 | Open |
| **G2** | P2 | AC-1 授权矩阵缺少设计端点持久证据（未开启/未登记候选/未定价/非语音/未授权 Key/模型/限额/暂停租户）。 | 设计端点无对应矩阵用例；现有 `TestSpeechPermissionDenialMatrix` 只打 `/speech/syntheses`。 | `speech_design_api.go`、`speech_design_store.go` | Open |
| **G3** | P2 | AC-4“改选另一候选”仅 QA 探针验证，持久回归缺失。 | 现有用例只重复选定同一候选；`TestSpeechDesignIdempotency…` 的两个候选未用于改选。 | `speech_design_test.go`、`speech_design_store.go` 选定 upsert | Open |
| **G4** | P2 | AC-2/AC-5 要求的“切换租户/Key/模型清空旧表单、候选、选定、试听、在途状态并丢弃迟到响应”无组件用例。 | `web/tests/speech-design.test.tsx` 无 switch/epoch/迟到响应场景。 | `web/tests/speech-design.test.tsx`、`web/src/features/speech-design.tsx` | Open |
| **G5** | P3 | 实施说明声称“账本断言不含显示名/描述/试听文本；受控用例断言响应不含十六进制”，但设计测试中不存在这些断言；浏览器 journey 的静态 `coverage` 文本未列出设计阶段，截图只捕获 `ready`。 | 检索 `speech_design_test.go` 无 hex/描述/试听断言；`console.mjs` 末尾 coverage 字符串未更新。 | 交付证据与测试资产 | Open |

补充观察（不单列缺陷）：`speech_design_store.go` 的 `admitSpeechDesign` 有一段不可达的重复 `return`，不影响行为，建议随下次改动清理。

## 4. 证据

- `evidence/candidate-and-gates.log`：候选一致性、固定回执逐组结果、架构审查与上轮发现处置。
- `evidence/go-test-speech-design.log`：11 个设计/seam 用例独立通过。
- `evidence/go-test-adjacent.log`、`evidence/go-test-cmd-model-relay.log`：相邻能力与部署契约；含两条沙箱监听限制的原始失败行（见 §5）。
- `evidence/vitest-speech-design.log`：React 6 用例通过。
- `evidence/browser-runs.log`、`evidence/qa-screenshot-speech-design-{1280,1440,390}.png`：三视口真实 Go 旅程与我的截图。
- `evidence/qa-design-probe.log`、`evidence/qa-design-probe_test.go.txt`：失败/未知/改选分支的临时探针（已删除测试文件）。

## 5. 未执行与环境限制

- **真实 MiniMax**：设计、查询、删除、试听、真实合成均 **Blocked / Not Run**；`REALPROVIDER_SPEECH_DESIGN_ENV_FILE` 未提供，未向第三方发送请求。真实账号 `voice_design` 权限、费率、`trial_audio` 容器/大小、`base_resp`/usage/trace 字段、删除“未找到”语义仍未验证；需授权环境运行 `real-speech-design-private` 并保留脱敏报告。
- **沙箱本地监听限制**：本轮 QA 沙箱下 `TestHTTPRestartAndBackup` 与 `TestCLIInstallationCommands` 的真实 listener 用例报 `bind: operation not permitted`，属环境限制；同版固定回执中两用例均 PASS（固定门禁的整包 Relay 与 cmd 相关路径），产品结论不以此轮限制为准。
- **私有配置缺失**：六个真实供应商 post 组均 `not_run/private_config_absent`，不是失败。
- 未做手工改库；全部测试使用隔离临时目录/随机端口/受控上游；临时文件只落在 `test-results/qa-14/`（已忽略）。

## 6. 阶段边界

- 本轮验证的是当前候选的产品行为、schema 12、计费与 UI；不包含真实供应商能力与真实费率。
- 设计文档 §6.4 与实现（能力自持 + 入口路由）存在表述差异，已由研发在 `review-evidence-11.md` 记录；不影响本轮产品验收，但若再次进入设计节点应由设计所有者同步。
- 流式/后台长文本使用设计音色按未验证组合禁用，符合设计；真实账号是否支持需另立变更。

## 7. 环境恢复

- 临时 Go 探针测试已删除；工作区无 `zz_qa_*` 残留。
- 浏览器与 Go 测试使用隔离 SQLite/临时目录；未修改用户已有安装、上游、凭据或数据。
- QA 证据只写入本轮 `qa/` 目录；`test-results/qa-14/` 为本轮被 Git 忽略的临时目录。

## 8. 质量趋势

- 相对上一轮（研发修复架构回归后）：架构两条回归已关闭，固定门禁恢复全绿，成功旅程三视口稳定；无新增产品缺陷、无复发。
- 新发现的是**证据缺口而非行为错误**：失败/费用/额度恢复/改选/授权矩阵的持久覆盖不足。测试真实性方面，成功链较强，失败链偏弱。
- 自动化沉淀建议：把 §2.3 的探针场景转为 `speech_design_test.go` 的持久子用例，并补 React 切换/迟到响应与隐私断言。

## 9. Go / No-Go

**No-Go**：存在 1 项 P1 阻塞（G1：强制 AC-3/AC-7/AC-9 的失败、费用与额度恢复持久证据缺失）。G2–G5 为 P2/P3，不单独阻塞但应与 G1 同批补齐。

放行条件：研发在 `internal/relay/speech_design_test.go` 增加设计创建明确拒绝/传输未知/5xx/缺 `voice_id`/超大试听/失败费用与额度恢复、改选候选、设计授权矩阵用例；在 `web/tests/speech-design.test.tsx` 增加切换清理与迟到响应；补隐私脱敏断言；更新浏览器 coverage 文本（可选补选定/合成/删除截图）。随后重跑 `make verify-change`、架构审查与同版独立 QA。
