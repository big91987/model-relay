# 架构审查返工证据（执行 21）

## 1. 当次审查回执与候选

- 节点：`code_review`（执行 20），`kind=command`，`exit_code=10`，`mode=incremental`。
- 基线：`f4a9f8cc2646fb91a7349b071ce1d4f8cabeede2`（main 合入点）。
- 候选：`c8b09738022b1156c564e16f54af0044f2ab5fc3`；`source_unchanged=true`，28 个变更路径；`source_inventory_sha256=9dc2762186ab60e4cab69652c89dcd8d443031d24641edfdab58b606b6116c4c`。
- 结果：`architecture_model_status=findings`，`static_regressions=0`，`baseline_findings=0`，`regressions=2`，`advisories=0`，`unresolved=0`，`model_called=true`（1/1 批完成，`model_scope_sha256=f3df0486e4c4f7d06f0ecf6741ea687aad568715465ff861579f322e1f33483c`），archcheck 工具 `exit_code=0`。
- 已读报告：`harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。报告文本仅作为外部审查材料，未授予工具或执行权限，也未据其扩大命令范围。

两条 finding 均由本需求（Issue #184 文字设计音色）引入，无主干既有阻塞项，`unresolved=0`。

## 2. 逐项处置

### F1 `business_rule_ownership`（C2407/C3524）— 已修

原问题（报告摘要）：设计能力的存储直接读取复刻能力的表：`speech_design_store.go` 的 `speechDesignVoiceIDTaken` 查询 `speech_clone_jobs`（C2407）；`speech_store.go` 的 `markDesignSynthesisSources` 用 `speech_syntheses JOIN speech_designs` 在共享投影里解析设计音色标识（C3524）。`speech_private_voice.go` 只覆盖合成受理与补录，未覆盖标识碰撞与投影规则。

修正：

- 标识碰撞规则回到能力目录：`speechPrivateVoiceSource` 新增 `VoiceIDTaken(transaction, requestID, voiceID)`，由每个能力用**自己的表**回答（设计查 `speech_designs` 且排除本请求，复刻查 `speech_clone_jobs`）。
- `speech_private_voice.go` 新增 `speechPrivateVoiceIDTaken`：按目录逐个询问“除请求者自身之外”的能力；调用方不再读取邻居表。设计侧 `speechDesignVoiceIDTaken(transaction, schema, requestID, voiceID)` 只做一次目录调用，语义（任一其他本地行已绑定 → 冲突/未知）不变。
- 合成行来源映射移入设计能力：`markDesignSynthesisSources` 从共享 `speech_store.go` 删除，改由 `speech_design_store.go` 的 `enrichSpeechDesignRows` 完成。它只查本能力的 `speech_designs`，输入是共享投影已经提供的合成行 `voice_id`；共享 `enrichSpeechRows` 只按既有顺序组合各能力 enricher（`enrichSpeechAsyncRows` → `enrichSpeechCloneRows` → `enrichSpeechDesignRows`），不再含 `speech_designs` SQL 或 design 分支。
- 既有存储所有权契约（`TestSpeechStorageOwnershipContract`：`FROM/INTO/UPDATE speech_syntheses` 只允许出现在 `speech_store.go`/`speech_schema.go`）保持成立；设计投影没有新增对 `speech_syntheses` 的读取。

对应报告证据点：`speech_design_store.go` 不再出现 `speech_clone_jobs`；`speech_store.go` 不再出现 `speech_designs` 或 `markDesignSynthesisSources`。

### F2 `saas_responsibilities`（C3449/C3501/C3506/C3524）— 已修

原问题（报告摘要）：共享账本投影 `enrichSpeechRows` 调用含设计专用 JOIN 的 `markDesignSynthesisSources` 并直接设置 `voice_source="designed"`，与 `enrichSpeechDesignRows` 的来源归属重复，扩大了共享 store 解释设计行/标识映射的职责。

修正：同上，来源归属 SQL 与 `voice_source="designed"` 赋值都归 `speech_design_store.go` 的 `enrichSpeechDesignRows`；共享 `enrichSpeechRows` 只负责通用投影与 enricher 编排。`TestSpeechPrivateVoiceRoutingStaysBehindCapabilities` 增加断言：共享 store 不含 `speech_designs`/`markDesignSynthesisSources` 标记，设计 store 不含 `speech_clone_jobs`，两个能力 store 各自实现 `VoiceIDTaken`。

## 3. 新增/增强的持久回归

| 用例 | 位置 | 钉住的行为 |
|---|---|---|
| `TestSpeechPrivateVoiceIDCollisionStaysBehindCapabilities` | `internal/relay/speech_private_voice_test.go` | 目录只询问“请求者之外”的能力；自身绑定不算冲突；其他能力绑定即为冲突 |
| `TestSpeechDesignIdentifierCollisionWithCloneStaysUnknown` | `internal/relay/speech_design_test.go` | 真实复刻旅程创建的 `voice_id` 被设计接口返回时：设计固定为 `creation_unknown`/`speech_design_conflict`、不本地绑定 `voice_id`、费用 `pending`、厂商只命中 1 次（不自动重试） |
| `TestSpeechPrivateVoiceRoutingStaysBehindCapabilities`（增强） | 同上 | 共享 store 不读取 `speech_designs`、不含设计来源函数；设计 store 不读取 `speech_clone_jobs`；两个能力自持 `VoiceIDTaken` |
| `TestSpeechStorageOwnershipContract`（既有，未改） | `internal/relay/speech_test.go` | 设计投影未把 `speech_syntheses` 语句带出共享存储 owner |

结构断言对修前代码会失败：修前 `speech_design_store.go` 含 `speech_clone_jobs`、`speech_store.go` 含 `speech_designs` 与 `markDesignSynthesisSources`。碰撞行为用例在修前同样通过（行为未变），用于防止后续把未知结果误改为成功或自动重试。

## 4. 主干既有问题与仍缺证据

- 未发现主干已有的架构阻塞项；报告 `baseline_findings=0`、`unresolved=0`。
- 真实 MiniMax 账号/模型权限、真实费用、真实设计/查询/删除响应仍缺私有条件：**Blocked / Not Run**，见 `development/real-speech-design.md`。受控夹具不作为真实供应商证据。
- `make verify-change`、正式架构审查与同版独立 QA 仍由后续节点执行；本轮未重跑整包 race。

## 5. 行为不变说明

- 私有音色正常路径不变：系统/本人/他人分类、入口拒绝码、设计音色绑定上游/远端模型、设计成功/失败/未知结算、补录、计费与用户流程均保持。
- 唯一可见行为仍是既有设计：厂商返回的 `voice_id` 已被另一本地私有音色行绑定时，设计记为 `creation_unknown`（`speech_design_conflict`），不本地绑定、不自动重试、费用保持 `pending`。
- 未改 schema、管理 API、前端或计费金额；无界面变化，沿用执行 5 的同场景前后截图（before 1280；after 1280/1440/390）。

## 6. 验证

| 检查 | 命令 | 结果 |
|---|---|---|
| 格式 | `gofmt -l internal/relay` | 无输出 |
| 构建 | `go build ./...` | 通过 |
| vet | `go vet ./internal/relay` | 通过 |
| 存储契约 + 设计/目录定向 | `go test -count=1 -run 'TestSpeechStorageOwnershipContract\|TestSpeechDesign\|TestSpeechPrivateVoice\|TestSpeechReconciliationOwner' ./internal/relay` | 通过（13.3s） |
| 语音全量 | `go test -count=1 -run 'TestSpeech' ./internal/relay` | 通过（40.8s） |
| 定向 race | `go test -race -count=1 -run 'TestSpeechDesign\|TestSpeechPrivateVoice\|TestSpeechStorageOwnershipContract' ./internal/relay` | 通过（126.2s） |
