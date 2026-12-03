# QA34：真实方舟核验证据的版本归属核对（AC-8）

- 日期：2026-12-03；节点 qa 执行 34
- 输入：使用者补充（执行 31 消息 2249）与研发执行 32 的归属说明

## 1. 已有真实回执（原始层证据）

| 项 | 值 |
| --- | --- |
| 固定回归回执 | tests 执行 29，`test-results/verification/20261203T041055Z-2234906492` |
| post 组 | `real-seedance-private` status=ran exit=0，config_source=workspace，report=real-seedance.md |
| 报告 | `test-results/verification/20261203T041055Z-2234906492/real-seedance.md`；SHA256 `a4a01ec142a1b6d9b17a757a606aa6cb59919b29416111c5faaa9ab4fbd5aedb`（QA 复算一致） |
| 留存副本 | `development/evidence/real-seedance-29.md`，与原件逐字节一致（同 SHA256） |
| 内容 | 文生与首帧图生各一次，模型 `doubao-seedance-2-0-260128`，两次均 succeeded；厂商任务 ID 已落库；用量 108900 token；产物字节 sha256 已入库核对、预览/下载可用；凭据/完整提示词/图片原文/签名链接未入报告 |

## 2. 该回执属于哪个版本

- 执行 29 回执 `source_before`/`source_after` 均为 `working_tree_sha256=0c3400863d1c3dd32d7a1753c812e84fd12d6cf94e793c7fceeed5ce863d4fb3`、275 文件、head `e2993ea`。
- QA 用 `git archive f869c0da…` 导出受审候选 `f869c0da38a242b2a54275e2f7465f2c11c5af78` 的树，按 `tests/evidence` 的清单与摘要算法复算：**275 文件，sha256 = 0c340086…4fb3**，与执行 29 逐字节一致。
- 结论：真实回执确实归属候选 `f869c0da`（架构审查执行 30 的受审候选）。

## 3. 与当前候选的差异（QA 独立复算）

| 项 | 值 |
| --- | --- |
| 当前工作树 | head `e2993ea`，276 文件，`working_tree_sha256=9db010d2…c037c0d`（与固定回归执行 32 的 source_before/after 相同） |
| 架构审查候选 | `2820fddd617f4bdcbbddc5a5842e00dc93831ce7`，tree `f815292d…803b`；QA 以临时索引 `git add -A && git write-tree` 复算工作树 tree 同为 `f815292d…` |
| 相对 f869c0da 的代码差异 | `internal/relay/configuration.go`（handler 删除本地校验、改调单一操作）、新增 `internal/relay/video_configuration.go`、`internal/relay/video_test.go`、`tests/errorcodes/main.go`；其余为文档/证据 |
| 供应商路径差异 | `video_provider.go`、`video_worker.go`、`video_api.go`、`video_store.go`、`video_schema.go`、`video_policy.go` 与 f869c0da **零差异**（`git diff --stat` 为空）。创建端点与载荷、轮询查询、产物取回、用量映射、配置持久化未改。 |
| 配置写入路径 | 有差异：视频模型写入的「读声明厂商 + 写入门禁」从 `configuration.go` 内联函数迁到 `video_configuration.go` 的 `videoModelWriteGate`；编辑与导入两个入口都调用它。真实核验脚本的初始化（建上游、建模型）会经过该路径。 |

## 4. 结论与层级

- 真实回执是**前候选 f869c0da 的原层证据**；按使用者口径，不标为当前候选的同版真实通过。
- 当前候选与真实回执的差异只在配置写入代码归属与契约测试，供应商交互路径逐字节相同；该配置行为由受控用例（`TestVideoProviderConfigurationAndFeasibility`、`TestVideoRouteGateOwnership`、全量 `./internal/relay` race 回归）与正式架构审查覆盖，均在执行 32/33 通过。
- 当前候选**未**发起真实请求：`test-results/private` 为空，执行 32 的 `real-seedance-private` 为 `not_run/private_config_absent`，本轮未产生付费任务。

## 5. 如需要同版真实归属，必要复验范围

1. 恢复受支持的私有引用（`PROVIDER_ARK_VIDEO_BASE_URL` / `PROVIDER_ARK_VIDEO_TOKEN`，Git 忽略的 `test-results/private/ark-seedance.env`）。
2. 在当前候选执行一次 `TestRealProviderSeedanceVideo`：该入口在同一次运行内完成文生与首帧图生各一次（共 2 个真实付费任务，固定模型 `doubao-seedance-2-0-260128`），回执写入新的 `test-results/verification/.../real-seedance.md`。
3. 是否补发由使用者决定；不补发时，应把真实结论标注为「归属 f869c0da，供应商路径零差异」。

> 2026-12-03 使用者补充：AC-8.1 每模式仅一次真实付费请求，执行 29 已完成，不补发；本文件的补发建议仅作历史范围记录。最终证据边界与判定以 `qa/report-qa34.md` §10 为准，原报告字节未改动。
