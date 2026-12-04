# 架构审查返工证据（执行 20）

## 1. 当次审查回执与候选

- 节点：`code_review`（执行 19），`kind=command`，`exit_code=10`，`mode=incremental`。
- 基线：`8225e731f254a95f3c1d8fb085190cead59033c0`（main 合入点）。
- 候选：`8a0be181eb6b37298ca6b3247ec32e5830c7fd52`；`source_unchanged=true`，30 个变更路径。
- 结果：`architecture_model_status=findings`，`static_regressions=0`，`regressions=5`，`advisories=0`，`unresolved=0`，`blockers=[]`，archcheck 工具 `exit_code=0`。
- 已读报告：`harness-output/architecture/latest-report.json`、`harness-output/architecture-disposition.json`。报告文本仅作为外部审查材料，未授予任何工具或执行权限。

5 条 finding 均为本轮语音复刻能力引入（4 条 `new_or_extended`，1 条 `worsened`）。逐项处置如下。

## 2. 逐项说明与本轮修正

### F1 `gateway_request_lifecycle`（本轮引入）— 已修

原问题：`speech_clone_store.go` 的 `speechCloneFileCleanupDue` 在 SQL 中用
`julianday(sample_file_retry_at)<=julianday(?)` 解释墙钟，`recordSpeechCloneFileCleanup`
又在存储侧用 `speechCloneRetryDelay` 推导下一次时间；重试策略被拆到 worker 节拍、
lifecycle 退避和 store 查询三处。

修正：

- `speechCloneFileCleanupDue` 改为 `speechCloneCleanupCandidates`：只按清理状态选择
  `request_id,sample_file_retry_at`（NULL 优先排序），不在 SQL 比较时间。
- 到期判定 `speechCloneCleanupDue(retryAt, now)` 与退避 `speechCloneRetryDelay` 的使用
  统一回到 `speech_clone_lifecycle.go`；`speech_clone_policy.go` 只保留纯函数。
- `speechCloneDue` 仍是简单的 accepted/uploaded 状态选择器。

### F2 `state_ownership`（本轮引入）— 已修

原问题：清理观测、上传/复刻落账和删除结算中，部分 UPDATE 只用 `request_id` 守卫，
且清理尝试数由内存快照 `job.SampleFileAttempts+1` 写回，可能基于陈旧读重复推进。

修正：

- `recordSpeechCloneFileCleanup` 改为“观察到的清理状态 + 观察到的尝试次数”双条件守卫，
  尝试数在 SQL 内原子 +1；返回是否赢得守卫。使用陈旧快照的第二次观测会输掉守卫。
- `markSpeechCloneUploaded`、`markSpeechCloneCloned` 返回 `(won, error)`；lifecycle 在
  未赢得状态守卫时立即停止，不再继续上传后的复刻或复刻后的试听取回/结算。
- `clearSpeechCloneDemoText` 增加非空守卫（单次文本清理）。
- `recordSpeechCloneCheck` 仍只写 `reconcile_*` 诊断列：核对“已列出”时状态转换由
  `settleSpeechCloneCheckListed` 的守卫更新完成，观测列随后跟随，不能反过来卡住状态机。
- 新增持久回归 `TestSpeechCloneCleanupObservationIsGuarded`：同一陈旧快照的第二次清理
  观测必须输掉，尝试数只增加一次。

### F3 `saas_responsibilities`（本轮引入）— 已修

原问题：`speech_clone_policy.go` 内嵌候选/可用性 SQL，与“policy 只含冻结规则”的声明不一致。

修正：把 `speechCloneCandidate` 与 `speechCloneVoiceAvailable` 的读取移到
`speech_clone_store.go`；policy 只保留 `speechCloneUsable`、`speechVoiceEntryRefusal`、
退避/到期等纯规则，并更新文件头声明。`speech_store.go` 的调用点不变。

### F4 `dependency_direction`（本轮加重）— 已修

原问题：relay 模块自行把 `SpeechCloneTempDir` 默认到 `os.TempDir()`、在请求/启动时
`MkdirAll/Chmod/RemoveAll`，与启动组件共同拥有私有样音目录。

修正：

- 删除 relay 内的 `ClearSpeechCloneTempDir` 与 `os.TempDir` 默认值。
- `cmd/model-relay/main.go` 新增 `prepareSpeechCloneTempDir`：serve 在构建 server 前以
  0700 创建并清空 `DataDir/speech-clone-tmp`。
- relay 只消费显式注入的 `Config.SpeechCloneTempDir`；未配置时返回
  `storage_unavailable`/路径错误，不再自行推导。
- 受控浏览器夹具 `tests/browser/console.go` 与真实供应商测试
  `tests/realprovider/realprovider_test.go` 在构建 server 前创建该目录。
- `path/filepath` 替代本地 `filepathJoin`。

### F5 `frontend_features`（本轮引入）— 已修

原问题：共享 multipart 传输 `ApiClient.upload` 直接接收 `keyID` 并写语音 Key 头，传输层
携带了特性语义。

修正：

- `upload(path, form, options)` 只接受通用的 `operation` 与调用方已声明的 `headers`，
  不再认识任何业务 Key 选项。
- 新增共享声明头构造器 `gatewayKeyHeaders(keyID)`；`speech-clone.tsx` 以 per-call
  `headers` 传入。头名仍由共享传输持有，特性不手写协议头。
- `videos.tsx` 的两参调用保持不变。

## 3. 未在本需求内处理或仍缺的证据

- 未发现需留在本需求外的主干问题。保留的 `expireSpeechCloneDemos` 与主导航的语音/
  后台长文本保留清理一致（store 内按 `julianday(retained_until)` 批量置 expired），
  不是本轮新增的重试策略，未改动。
- 架构审查需要以本候选重跑，确认 5 条 finding 已消失；本轮无法代替审查节点判定。
- 真实 MiniMax 复刻/试听/删除仍 **Blocked/Not Run**：缺 `MINIMAX_API_BASE`、
  `MINIMAX_API_KEY`、`MINIMAX_CLONE_SAMPLE_FILE`；未上传真实个人样音，未向第三方发送
  付费或样音请求。
- 宿主固定回归 `make verify-change` 需由自动化回归节点重跑；本机 `cmd/model-relay`
  的 CLI 端口占用用例因沙箱禁止本地监听返回 `bind: operation not permitted`，不作为
  产品失败。

## 4. 本轮实际执行（本机沙箱）

| 检查 | 命令 | 结果 |
|---|---|---|
| 构建 | `go build ./...`（`GOCACHE=$TMPDIR/go-build-cache`） | 通过 |
| 格式 | `make format-check` | exit 0 |
| vet | `go vet ./...` | exit 0 |
| Go 克隆组 | `go test ./internal/relay -run 'TestSpeechClone' -count=1` | 通过（含新增守卫用例） |
| Go 语音相邻 | `go test ./internal/relay -run 'TestSpeech' -count=1` | 通过 |
| 前端类型 | `npm run typecheck:console` | exit 0 |
| 前端用例 | `vitest run web/tests/speech-clone.test.tsx web/tests/speech-audio.test.ts web/tests/videos.test.tsx` | 3 文件 / 23 用例通过 |
| 真实服务浏览器 | 项目浏览器工具 `scope=1280`、`scope=390`、`scope=1440` | 均 exit 0；`console-real-go-ui` passed |
| 架构检查 | `make architecture-check` | `conformant`（snapshot `44db55c8…`） |

本地工具卫生：QA 遗留的 Go 探针目录 `test-results/qa-20261204/probe` 会被 `go vet ./...`
当作独立测试包扫描并因其引用包内用例辅助而失败；已原样移入同目录的 Go 忽略名
`test-results/qa-20261204/_probe`，未删除任何 QA 证据。该目录在 `.gitignore` 的
`test-results/` 内。
