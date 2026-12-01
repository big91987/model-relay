# Issue #153 独立验收报告（节点 qa）

- Run `78acba21515b6d39a09722e4a330d73f`；节点 qa；执行 21；日期 2026-12-02
- 候选：工作区基线 main `7a07045781d0452a6b8311f4a88ee51f14b44e3a` + 未提交视频功能改动
- 结论：**验收通过（PASS，附 2 项记录在案的非阻塞未验项）**。固定增量回归、架构审查、组件测试、13 个视频 Go 用例、三视口真实服务旅程全部有同版通过证据；独立复验关键用户旅程成立；真实供应商按 AC-12.2 如实 Blocked。

## 1. 同版核对（回执 ↔ 当前候选）

| 回执 | 内容 | 与本候选一致性 |
|---|---|---|
| tests 执行 19（固定增量回归，回执 `20261201T224119Z-53304254`） | `go run ./tests/verify -change`，基线 7a07045（HARNESS_BASE_COMMIT），GATE_END exit=0、cancelled=false、failed_commands=0；GATE_START `timeout_ms=0 groups=3 uncapped=1` | 本地复算 `go run ./tests/evidence`：`working_tree_sha256=80a80d1a…` 与回执 source_before/source_after 完全一致（files=233，source_unchanged=true，candidate_unchanged=true） |
| code_review 执行 20（架构复审） | exit 0；`architecture_model_status=no_findings`；regressions=0、advisories=0、baseline_findings=0、unresolved=0；review_mode=incremental；base=7a07045；changed_paths=24（产品面：cmd、2 docs、go.mod/go.sum、internal/relay 14、web 6——与产品 diff 一致，tests/任务文档按口径排除） | 本地 `harness-output/architecture/latest-report.json`：findings=[]、static_regressions=0、model_called=true；与回执一致。该节点在 tests 执行 19 之后顺序执行且 source_unchanged=true，同一候选 |
| 用户执行 10 卫生要求 | 根目录不得残留 `browser` 构建产物 | `ls browser` 不存在；未跟踪集合仅任务文档、视频功能源码/测试与平台 workflow-output |

## 2. 固定增量回归回执复核（同版回执，非重跑）

回执 `20261201T224119Z-53304254`（verify.log sha256 `9c4033c6…1055cbc`，本地副本见 evidence/）：

- **full-quick**（`make verify-quick-gates`，223s 级）：frontend-test 17 文件 **70/70 通过**（含 `web/tests/videos.test.tsx` 11 用例）；错误码词典校验含全部新视频码（model_not_video、video_content_rejected、provider_* 系列等）；browser-quick 一进程 1280→1440→390 三视口三套件全部 passed，coverage「eleven-pages + video text/first-frame submit idempotent-success-preview-download-failure-correction-refresh」。
- **go-relay**（uncapped 修复后首次宿主全绿）：`go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4`，COMMAND_START `budget_ms=0 uncapped=true`，17 条 PROGRESS 心跳，**583 个顶层用例、0 FAIL、ok 520.293s**——此前两轮 600s 预算取消问题按维护裁定以 uncapped+`-v`+去整门墙钟解决，验证了第 11 节维护改动的真实效果；13 个 `TestVideo*` 用例全部 PASS。
- **go-tests-browser**：ok 18.4s（含 TestVideoFixtureResetsBetweenWidths、TestMigrationUpgradeTargetContracts/production_cli schema 2→6 契约）。
- 执行 18 维护核对的两条隐藏截止均已按裁定去除且留痕：`-timeout=0`（命令显式）、`GATE_START timeout_ms=0`（无整门墙钟）；后续组（go-tests-browser 在 go-relay 520s 之后）真实执行并绿——即用户要求的「长组完成后后续组仍真实执行」的宿主实证。

## 3. QA 独立验证（本节点实测，无监听依赖；沙箱 bind 限制另行记录）

1. `go test -race -count=1 ./tests/verify` → **ok 43.190s**（选测器 uncapped/PROGRESS/显式取消回归全绿）。
2. `go test -race -count=1 ./internal/relay -run TestVideo -parallel=4` → **13/13 PASS，ok 18.052s**。
3. `go test ./tests/realprovider -run TestRealProviderVideo` → **SKIP + Blocked 报告落盘**（AC-12.2 口径，报告见 evidence/real-provider-video-blocked.md）。
4. 平台浏览器工具 default 范围独立单次运行：**exit 0，66.3s 正常退出**，三视口全部 passed（真实 Go 服务 + 隔离受控上游，`provider=controlled_http_not_supplier` 显式标注）。执行 5 记录的 worker 挂起缺陷修复（harness stop 先 cancel 再 Wait 再关库；worker 组件自派生可取消 ctx，`tests/browser/console.go:416-422`、`video_worker.go:46-77` 源码复核一致）在真实旅程复验成立。
5. 安全边界源码抽查：`videoArtifact` 授权序为 principal → 任务行读取 → `scopedRole(task.tenant_id)`（他租户 404）→ `artifact_state=ready` 才读 BLOB（`video_api.go:386-416`）；API 投影无厂商下载链接字段；下载文件名经 `sanitizeVideoFilename` 白名单；`storage_schema<6` 全端点 410 门。与 AC-7.1/7.2/AC-1.3 设计一致。
6. 截图核对（研发 evidence/ 成对产物，与回执 browser/ 证据同场景同视口）：before=十页无视频入口，after=十一页含「视频任务」；视频页三阶段（提交后操作标识+排队、首帧上传摘要 320×300/字节、刷新查回 4 行：首帧排队/失败/文生成功+用量 6 秒）与旅程叙事、AC-3.3 输入类型区分、AC-8.1 费用恒「未知」逐项相符，密码/凭据均掩码。

## 4. 逐条 AC 结论（证据类型：独立实测 / 回执复核）

| AC | 结论 | 证据（类型） |
|---|---|---|
| AC-1.1 kind 配置/目录/授权提交 | ✅ | TestVideoFreshInstallAndKindGates（回执复核+本地 -race 实测）；journey video-model-setup（回执复核+浏览器工具实测） |
| AC-1.2 能力错配保护 | ✅ | 同上用例（网关 400 错配码、留 rejected 记录、厂商零调用）；错误码词典三域扩码经 node 校验（回执复核） |
| AC-1.3 空态不注入 | ✅ | TestVideoSchemaFiveGates（实测）+ journey video-page-empty（实测）+ 组件空态用例（回执复核） |
| AC-2.1 字段级校验不触网 | ✅ | 校验矩阵 10 例（实测）+ journey 非法图片拒绝（实测） |
| AC-2.2 提交→关联→成功→预览下载 | ✅ | TestVideoTextJourneyIdempotencyArtifactAndFees（实测）+ journey 全段含下载 sha256 一致（实测） |
| AC-2.3/AC-4 操作标识与防重 | ✅ | journey `video_creates` 计数断言 1/2/4（实测）；同内容重放复用操作标识（组件+用例，回执复核）；断连恢复 `TestVideoCreateSurvivesClientDisconnect`（实测）；create_unknown 安全读回指引（组件用例） |
| AC-3 首帧旅程/校验/类型可区分 | ✅ | TestVideoFirstFrameJourneyAndInputValidation（实测）；截图输入类型文生/首帧分列（核对）；图片不进日志（源码抽查+架构审查 0 findings） |
| AC-5.1 刷新查回 | ✅ | journey 刷新 4 行断言（实测）+ TestVideoRestartConservation（实测） |
| AC-5.2 服务重启恢复 | ✅ | TestVideoRestartConservation 真实 Close/Open + worker 续推至 succeeded+ready（实测）；生产 serve 收尾契约由 cmd 源码契约测试钉住（回执复核） |
| AC-5.3 超窗如实标注 | ✅ | TestVideoFailureMappingRestartAndPollSemantics：invalid task_id → query_expired=1、状态保持、停轮（实测）；组件超窗文案（回执复核） |
| AC-6 状态/失败映射/纠正/轮询失败 | ✅ | 同上用例（1026→中文原因+纠正方向、1008、500→last_poll_error 保态）实测；journey 失败→纠正重提 creates==4（实测） |
| AC-7.1 产物越权拒绝 | ✅ | TestVideoTenantIsolation：他租户 404、匿名 401、字节不泄漏（实测）；源码授权序抽查一致（独立抽查） |
| AC-7.2 链接不出现在客户端/日志 | ✅ | API 投影无厂商 URL 字段（源码抽查）；架构审查 no_findings（回执复核） |
| AC-7.3 下载字节一致 | ✅ | journey 下载重算 sha256 == 受控产物哈希（实测，三视口） |
| AC-8 费用未知/计量零改动 | ✅ | journey `data-video-fee` 恒「未知」（实测）+ 截图核对；requests/charge_entries 零视频条目断言（回执复核）；计量回归全量在 go-relay 回执 0 FAIL |
| AC-9.1/9.2 租户隔离/授权变化 | ✅ | TestVideoTenantIsolation 正/反/grant 后可提交（实测） |
| AC-9.3 四类场景 durable 用例 | ✅ | 隔离/重复提交/刷新查询/失败恢复各有具名持久用例且本回执全绿（回执复核+实测） |
| AC-10.1 schema 演进契约 | ✅（含记录项） | TestVideoSchemaSixMigrationConservesData + 迁移链 + TestMigrationUpgradeTargetContracts/production_cli（CLI 真实二进制升级 2→6）全 PASS（回执复核+迁移/5→6 用例实测）；**migration-console.mjs 端到端旅程本候选未执行**，见 §6 记录项 |
| AC-10.2 重启守恒 | ✅ | TestVideoRestartConservation（实测）+ 既有守恒回归（回执复核） |
| AC-10.3 验证入口（按用户更正口径） | ✅ | `make verify-change` 固定增量回执 GATE_END exit=0、三组全绿、无跳过无弱化（同版回执复核；AC-10.3 原文「全量 make verify」按执行 4 用户更正收窄为固定增量口径，需求文档已正式记录） |
| AC-11 受控浏览器旅程/双视口 | ✅ | 回执 browser-quick 三视口 + QA 独立浏览器工具三视口（双证据）；严格断言未弱化（all-pages 十一页、计数与 sha256 断言逐条在 `console.mjs:534-649` 核对）；正常退出复验 worker 生命周期修复 |
| AC-12 真实供应商 | ◑ Blocked（符合口径） | AC-12.1 未执行——无获授权凭据（当前已知状态）；AC-12.2 QA 实测 SKIP + Blocked 报告落盘；AC-12.3 受控证据全部显式 `controlled_http_not_supplier` 标注，未回填 |

## 5. 缺陷

本轮独立验收未发现新缺陷。研发过程中发现并修复的 7 项真实缺陷（worker 生命周期挂起、5→6 升级重跑 ALTER、models 重建顺序、表单布局、纠正回填、视口计数泄漏、production_cli 契约钉 5）均有修复+变异校验+持久回归记录，且相应回归在本回执全绿。

## 6. 记录在案的非阻塞未验项

1. **migration-console.mjs 端到端迁移旅程（`make browser` 非快速阶段）本候选未执行**：不在固定增量选测分组（verify-quick-gates 仅含 browser-console-quick），QA 沙箱禁本地 bind 无法本地执行，浏览器工具 scope 不含迁移旅程。补偿证据：CLI 升级契约（真实二进制 2→6 + Open + 行校验）在 go-tests-browser 回执绿；healthz `storage_schema` 为 `Store.Schema` 直接投影（server.go:165）；升级后控制台渲染逻辑与 schema 5 世代已验证版本一致（本候选控制台改动为增量页面）。建议维护方下次 `make browser` 全阶段运行时自然覆盖，不影响本候选发布判断。
2. **AC-12.1 真实供应商两种生成未验证**：无获授权凭据（当前已知状态）。已具备完整执行入口（env 注入即可跑通两种模式各一次真实生成并出报告）；待用户提供受支持私有配置后按同入口补验。此项按 AC-12.2 为显式 Blocked，不阻塞受控验收交付。

## 7. 已知限制（非缺陷，随发布材料）

- 视频预览无 Range 支持（设计 §8.9）：Chromium 旅程验证通过，Safari 拖动播放可能受限。
- 供应商「任务不可查」超窗错误码以 fixture 契约码实现（设计 D-7），真实账号行为待 AC-12 补验确认。

## 8. 证据清单（本目录）

- `qa-report.md`（本报告）
- `evidence/qa-local-checks.log`：QA 独立本地检查实录（树哈希 80a80d1a…、三项 go test、根目录卫生）
- `evidence/verify-change-receipt-20261201T224119Z.log`：固定增量回归完整 verify.log 副本（1.0 MiB，sha256 `9c4033c65671ad00029ec9b5e4984fa0a24c9cdcdb34fc735fd9a561a9055cbc`，与回执一致；含 go-relay -v 全用例流、PROGRESS 心跳、GATE 标记）
- `evidence/browser-independent-run.log`：QA 独立受控浏览器验证结论
- `evidence/real-provider-video-blocked.md`：AC-12.2 Blocked 报告（QA 实测生成，脱敏，无凭据）

研发侧截图与两轮失败原始证据仍在 `../development/evidence/`（未改动），本报告不复制。
