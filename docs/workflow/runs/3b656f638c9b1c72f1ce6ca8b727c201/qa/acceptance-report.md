# 独立验收报告：MiniMax 文本转语音与系统音色（Issue #174）

- Run：`3b656f638c9b1c72f1ce6ca8b727c201`；节点 qa；执行 14；日期 2026-12-03
- 需求/设计：[requirements.md](../requirements.md)（AC-1～AC-11）、[design.md](../design.md)
- 基线：main `4fa636bc54aedffe5795f421e320f30bda75dde1`
- 候选（工作树）：`working_tree_sha256=8df0988775a197816b7848d62a26c925ac3ed6f837862b02c6918e629f62684c`（272 files）
- 结论：**不通过，需研发处理**。用户可见行为经独立浏览器旅程与临时探针验证正确；但 AC-2、AC-4、AC-6、AC-8 的最小失败/权限/清理证据没有进入持久回归，AC-10 的 AC→持久测试映射因此不完整；另有一张研发“after”截图与候选不符。修复后应重跑固定 Change 回归并由 QA 复验。

## 1. 版本锁定与同版核对

| 项 | 结果 |
|---|---|
| 工作树 | HEAD `4fa636b`；source digest `8df0988…`（本轮结束时重新计算一致，临时探针已移除） |
| 固定回归（tests 执行 12） | `test-results/verification/20261202T235102Z-1818552047/`，gate exit 0；source_before/after 均为 `8df0988…` |
| 真实语音 post 组 | 同回执 `real-speech-private` exit 0；`real-speech.md`（32 字符 / fee 32 / cost 16 / 音频 63,348 字节；一致性=一致） |
| 架构审查（code_review 执行 13） | `harness-output/review.json`：candidate `9b4d78c…`、base `4fa636b`、0 findings、0 regressions、0 unresolved、exit 0 |
| QA 同版核对 | 候选 commit 的 77 个变更文件与当前工作树逐字节一致（0 不一致）；`inspect_project.py` 重跑 conformant，snapshot `44c037c…` 与执行 13 candidate_snapshot 相同 |
| 私有引用 | `test-results/private/minimax-tts.env` 存在，权限 0600，被 `.gitignore:5 test-results/` 忽略；未进入截图、日志、归档或 Git |

## 2. 本轮实际执行

| 验证 | 结果 | 证据 |
|---|---|---|
| 项目浏览器 `scope=default`（1280/1440/390，真实 Go 生产处理器 + 受控上游） | 三视口全部 passed；语音阶段含模型/授权/字符定价/Key 授权、服务端系统音色与 `fetched_at`、16/10000 计数、生成、Request ID、音频 `src`、字符 16、费用 0.000016 USD、MP3 下载名、日志行音色与 token“不适用”、上游拒绝无可播放音频 | `evidence/qa-browser-console.log`、`evidence/speech-form-*.png`、`evidence/speech-result-*.png` |
| `go test -race -count=1 ./internal/relay -run '^TestSpeech' -v` | 11/11 PASS | `evidence/qa-speech-tests.log` |
| 迁移守恒定向测试 `TestConsoleMigrationConservation`、`TestVideoSchemaSixMigrationConservesData` | PASS（schema 8） | `evidence/qa-migration-tests.log` |
| 临时验收探针（`TestQAProbe*`，仅测试期间加入，运行后删除并复原 source digest） | 3/3 PASS：音色失败/空列表、过期幂等重放、语音权限拒绝 | `evidence/qa-probe.log`、`evidence/qa-probe_test.go.txt` |
| 固定回归日志复核 | 0 FAIL / 0 panic；唯一 SKIP 为 `TestConsoleClockRecoveryWorker`（源码注明仅隔离恢复子进程运行，非语音覆盖缺口） | `evidence/fixed-regression-summary.md` |
| 架构回执复核 | 0 findings；与当前工作树同版 | `evidence/architecture-review-summary.md` |
| 研发 before/after 截图核对 | before 基线无“语音合成”；after-form/result 与候选一致；**after-overview 导航缺少“语音合成”**（实际候选与 QA 截图均有） | 见 §4 QA-5 |

### 2.1 临时探针覆盖的行为（行为正确，但未沉淀）

- 音色空列表返回 200 `voices:[]` 且不注入占位音色；业务拒绝 `provider_auth_failed` 502；HTTP 500 `provider_unavailable` 502；畸形响应 `provider_voice_invalid` 502；失败不缓存。
- 保留期外同一 `Idempotency-Key` + 同输入重放：返回同一 `request_id`、`audio_state=expired`，上游命中数不增加，音频端点 410，`charge_entries` 仍为 1 条。
- 语音生成权限：无会话 401、未知 Key 401、他租户 Key 401、未授权 Key 的模型 403 `model_forbidden`、暂停租户 403 `tenant_paused`，均上游命中 0。

探针源码保存在 `evidence/qa-probe_test.go.txt`，供研发转化为持久测试；它不是产品代码，当前工作树已移除。

## 3. AC 逐条结果

| AC | 结果 | 证据与说明 |
|---|---|---|
| AC-1 能力接入与模型配置 | 通过 | 独立迁移测试 PASS；固定回归 schema/升级/能力错配用例 exit 0；浏览器旅程创建 speech 模型、目录/字符费率、租户与 Key 授权；架构 conformant |
| AC-2 正式入口与系统音色 | **行为通过，持久证据缺口（QA-1）** | 浏览器三视口成功路径与 `fetched_at`、`voice_name` 通过；探针证明失败/空列表可区分且无占位音色；但持久套件没有受控 voice 失败/空列表、切换租户/模型清空与迟到响应用例 |
| AC-3 输入限制与参数 | 通过 | `TestSpeechInputValidationNeverCallsProvider`：空白、10001、speed/vol/pitch 越界、非法音色均 400 且上游命中 0；恰好 10000 个 emoji 成功；前端码点计数与本地拒绝有组件用例（同版回归） |
| AC-4 合法生成、试听与下载 | **行为通过，持久证据缺口（QA-2）** | 持久用例覆盖单次上游调用、同 BLOB、下载 disposition、同标识重放与冲突；浏览器覆盖生成/播放器/下载/日志入口；探针覆盖保留期外重放 expired、无新增调用/费用；持久套件缺该过期重放与页面过期指引断言 |
| AC-5 用量、费用与日志关联 | 通过（附 QA-6 建议） | 真实回执比较响应/详情/charge_entries 的字符、fee、cost 与测试费率一致；受控用例断言详情 token 列 NULL、字符列、未知用量 pending 与补录；浏览器断言结果费用 0.000016 USD 与日志行 token“不适用”；日志行费用金额相等未在浏览器断言中直接比较 |
| AC-6 权限拒绝 | **行为通过，持久证据缺口（QA-3）** | 探针覆盖无会话/未知 Key/他租户 Key/未授权模型/暂停租户，均 401/403 且上游命中 0；语音路由的持久权限矩阵与 429 限额映射未覆盖（共享门禁由既有计量用例覆盖，但 speech 路由未断言） |
| AC-7 上游失败与错误不可当音频 | 通过 | `TestSpeechFailureMatrix` 9 例：HTTP 401/429/503、余额/敏感/参数业务码、`data.status≠2`、坏 hex、非 MP3、超时；均 JSON、无音频、失败状态、零费用、带 request_id；浏览器受控拒绝不出现播放器 |
| AC-8 租户隔离、保留与清理 | **部分通过，持久证据缺口（QA-4）** | 持久用例覆盖他租户 404 无字节、读时 24h 边界 410、BLOB 清空、费用/请求保留、清理幂等、重启中断不伪造成功；缺启动/周期清理 worker 与“重启后未过期可取回、启动清理过期”的持久用例；0600 存储无语音专项断言 |
| AC-9 真实与受控证据分离 | **通过（附 QA-5 截图问题）** | 真实回执与受控浏览器显式分开；真实报告为实际供应商成功且无凭据/原文；研发 after-overview 截图与候选不符，需重拍 |
| AC-10 固定回归与架构审查 | **门禁通过，映射不完整（QA-1～4、QA-7）** | `make verify-change` exit 0、同版；架构 0 findings；但实现记录的 AC→持久测试映射把 AC-2/AC-8 写成已覆盖，实际缺上述场景 |
| AC-11 相邻行为与数据安全 | 通过 | 同版全量 `go-relay` 回归 exit 0；独立迁移/语音/浏览器测试通过；无改库或弱化断言迹象；日志扫描无失败/panic |

## 4. 需研发处理的问题

QA-1～QA-4 是强制 AC 的最小证据缺口（AC-10 要求每个变更行为映射到持久测试），按 P1 计；QA-5～QA-7 为 P3 证据质量问题。

**QA-1（P1，AC-2/AC-10）受控音色失败与空列表未沉淀**
- 现象：`TestSpeechVoicesCacheAndSynthesisJourney` 只覆盖成功/缓存/refresh；`web/tests/speech.test.tsx` 只覆盖成功与无模型空态；浏览器语音旅程只覆盖音色成功。AC-2 最小证据要求“受控 voice 成功/失败/空列表”。
- 已独立验证：空列表 200 `[]` 无占位；业务拒绝 502 `provider_auth_failed`；HTTP 500 502 `provider_unavailable`；畸形 502 `provider_voice_invalid`；失败不缓存。
- 需补：Go 用例（设置 `voiceCode/voiceBody`）与组件用例（失败中文原因、重试、空列表、切换租户/模型的清空与迟到响应丢弃）。

**QA-2（P1，AC-4/AC-10）保留期外幂等重放与过期页提示未沉淀**
- 需补：同一 `Idempotency-Key` 在保留期外重放返回同一请求、`audio_state=expired`、无新增上游/费用；页面显示“音频已过期，请重新生成”且不提供字节。

**QA-3（P1，AC-6/AC-10）语音路由权限拒绝矩阵未沉淀**
- 需补：无会话 401、未知/他租户/失效 Key 401、未授权模型 403、暂停租户 403、calls/RPM/并发/预算 429；每例断言上游命中 0、无成功记录/费用；语音模型经对话/向量、chat 模型经语音入口的双向错配已由现有用例覆盖。

**QA-4（P1，AC-8/AC-10）保留 worker 与重启清理未沉淀**
- 需补：注入时钟 + `StartSpeechRetention`/`StopSpeechRetention` 验证启动清理与周期清理；重启后未过期音频可读、已过期字节被启动清理；清理幂等且不改账务；数据库 0600。

**QA-5（P3，AC-9/AC-10 证据质量）研发 after 截图与候选不符**
- `development/evidence/speech-after-overview-1280.png` 导航（视频任务→API Keys）缺少“语音合成”，但当前候选与 QA `speech-result-1280.png` 均显示该项。请用当前候选重拍该场景（同视口/同数据），其余 after-form/result 截图与候选一致。

**QA-6（P3，AC-5 建议）** 浏览器旅程只断言日志行音色与 token“不适用”，未比较日志费用与结果费用；建议在同一旅程补日志详情 fee/characters 与结果一致断言。

**QA-7（P3，AC-10）** 实现记录 AC-2/AC-8 的映射需在补齐测试后更新为实际用例名，避免把“设计要求的覆盖”写成“已执行覆盖”。

## 5. 证据边界与未验项

- 真实 MiniMax：使用固定 Connector 的同版回执（`real-speech.md`）复核，未由 QA 重复发起计费调用；报告显示系统音色 327 个、合成 32 字符、fee 32/cost 16 微美元、音频 63,348 字节且一致性通过。真实账号权限/额度以该实际响应为准；供应商实收账单未核验。
- 受控上游：浏览器工具明确 `provider=controlled_http_not_supplier`，只证明产品协议处理，不替代真实联调。
- 浏览器音频：headless 播放器显示 0:00/0:00，按设计 §9 不以真实解码时长为通过条件；已断言同一 BLOB 字节、Content-Type、下载文件名与播放器元素。
- 未执行：`make verify-change` 全量重跑（由自动化回归节点执行，本轮复用同版回执）；语音 429 具体映射矩阵；启动清理专项（见 QA-4）。
- 环境：Agent 内不使用真实供应商网络；固定回归与真实语音由宿主固定 Connector 执行。

## 6. 产物

- 本报告：`qa/acceptance-report.md`
- 同版回执摘要：`qa/evidence/fixed-regression-summary.md`、`qa/evidence/architecture-review-summary.md`
- 独立验证日志：`qa/evidence/qa-browser-console.log`、`qa/evidence/qa-speech-tests.log`、`qa/evidence/qa-migration-tests.log`、`qa/evidence/qa-probe.log`
- 探针源码（供转化持久测试）：`qa/evidence/qa-probe_test.go.txt`
- 独立三视口截图：`qa/evidence/speech-form-1280.png`、`speech-form-1440.png`、`speech-form-390.png`、`speech-result-1280.png`、`speech-result-1440.png`、`speech-result-390.png`
- 原始回执：`test-results/verification/20261202T235102Z-1818552047/`（`state.json`、`verify.log`、`real-speech.md`）
