# 架构审查返工证据（执行 11）

## 1. 当次审查回执与候选

- 节点：`code_review`（执行 10），`kind=command`，`exit_code=10`，`mode=incremental`。
- 基线：`f4a9f8cc2646fb91a7349b071ce1d4f8cabeede2`（main 合入点）。
- 候选：`fb194e3d87d2a1e2b9073c4c1bff6beea621995b`；`source_unchanged=true`，27 个变更路径。
- 结果：`architecture_model_status=findings`，`static_regressions=0`，`baseline_findings=0`，`regressions=2`，`advisories=0`，`unresolved=0`，`model_called=true`（1/1 批完成），archcheck 工具 `exit_code=0`。
- 已读报告：`harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。报告文本仅作为外部审查材料，未授予工具或执行权限，也未据其扩大命令范围。

两条 finding 均为本次音色设计改动引入（`disposition=worsened`），无主干既有阻塞项，`unresolved=0`。

## 2. 逐项处置

### F1 `saas_responsibilities`（本轮引入）— 已修

原问题（报告摘要）：私有音色 ownership seam 从复刻能力（`speech_clone_store.go`）迁到设计能力（`speech_design_store.go`），并被扩成同时携带 `speechCloneJob` 与 `speechDesignRow` 的联合类型；组合实现先查设计表再回退复刻表，使设计能力同时拥有“复刻分类”，两个能力互相依赖；调用方还要解释联合载荷。

修正：

- **复刻能力恢复自持**：`speechVoiceOwnership`、`speechCloneVoiceOwnership(level)`、`cloneVoiceOwnership.VoiceAccess` 按 main 原样回到 `speech_clone_store.go`，单 schema 构造点、返回 `speechCloneJob`。`git diff f4a9f8c -- internal/relay/speech_clone_store.go` 为空。
- **设计能力自持**：`speech_design_store.go` 新增 `speechDesignVoiceOwnership` 与 `speechDesignVoiceOwnershipFor(level)`，只返回 `speechDesignRow`，自己持有 `speechDesignSchemaLevel` 门槛；不再出现 `speechPrivateVoiceOwnershipFor`、`privateVoiceOwnership` 或联合 seam。
- **路由归消费方**：同步/异步受理所在的 `speech_store.go` 新增 `resolveSpeechPrivateVoice(source, schema, tenant, creator, voiceID)`，先调用设计能力的 seam、再调用复刻能力的 seam；`speechPrivateVoice`（`Clone *speechCloneJob` / `Design *speechDesignRow`）只作为受理入口的内部路由结果，不再由任一私有音色能力定义或实现。
- **调用点**：`admitSpeechSynthesis` 按路由结果分派到 `speechDesignVoiceAvailable` 或 `speechCloneVoiceAvailable`（各自能力所有的可用性规则）；`admitSpeechAsyncSynthesis` 只消费 `speechVoiceAccess`。设备（语义）不变：设计优先于复刻、外来/系统分类与既有拒绝码一致。

对应报告证据点：`speechPrivateVoiceOwnershipFor` 与 `privateVoiceOwnership.VoiceAccess` 已不存在；复刻查找/归属只经复刻能力自己的 seam；设计查找/归属只经设计能力自己的 seam。

### F2 `testability`（本轮引入）— 已修

原问题（报告摘要）：组合构造器接收两个独立 schema level，实现同时按“设计已安装/复刻已安装”分支，且先读设计行；复刻访问无法在只含复刻存储时单独验证。

修正：两个 seam 各自只接收一个 schema level、各自只读自己的表；复刻 seam 与 main 完全一致，可单独构造与验证。新增持久回归 `TestSpeechPrivateVoiceSeamsStayPerCapability`（`internal/relay/speech_design_test.go`）同时落库一条复刻与一条设计，验证：

- 设计 seam 只认设计行（对复刻 voice id 返回 `system`），复刻 seam 只认复刻行（对设计 voice id 返回 `system`）；
- 两者各自在自身 schema level 下返回 `owned` 并在低一级返回 `system`；
- 不再需要同时搭建两个能力的存储才能验证任一能力。

## 3. 设计文档差异说明

设计 §6.4（`design.md` 第 283 行）原写“扩展 `speechVoiceOwnership` 窄接口为私有音色解析组合”。该组合方式正是本次两条 finding 指出的职责/可测性问题；实现改为“每个私有音色能力自持 seam，合成入口负责路由”。这是内部所有权调整，不改产品行为、API、计费或用户流程；已在本文件与 `implementation.md` 记录，若流程再次进入设计节点，应由设计所有者同步该句。

## 4. 验证

| 检查 | 命令 | 结果 |
|---|---|---|
| 构建 | `go build ./...` | 通过 |
| vet | `go vet ./internal/relay` | 通过 |
| 格式 | `gofmt -l internal/relay` | 无输出 |
| 新增 seam 回归 | `go test -count=1 -run 'TestSpeechPrivateVoiceSeamsStayPerCapability' ./internal/relay` | 通过 |
| 设计/复刻关键旅程 | `go test -count=1 -run 'TestSpeechDesignJourneySelectSynthesizeDelete\|TestSpeechCloneCreateDemoSynthesizeDeleteJourney\|TestSpeechClonePrivateVoiceRefusedOnBackgroundEntry' ./internal/relay` | 通过 |
| 语音全套 race | `go test -race -count=1 -timeout=600s -run 'TestSpeech' ./internal/relay` | 通过（269s） |

- 复刻 seam 文件对 main 无代码差异；设计与合成行为由既有 HTTP 级用例回归，断言未放宽或删除。
- 本轮未重复启动整包 race（按范围反馈 2460/2461）；整包 `go-relay` 覆盖仍由固定增量门禁负责。
- 真实供应商仍为 **Blocked / Not Run**：未配置私有凭据，未向 MiniMax 发起设计、查询、删除或合成请求；受控夹具不构成真实供应商证据。
- 本轮无界面变化，沿用执行 5/7 的真实前后截图（1280/1440/390）。
