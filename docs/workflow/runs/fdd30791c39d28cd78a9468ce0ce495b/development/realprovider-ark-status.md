# 真实方舟 Seedance 2.0 账号核验（AC-8）状态

- 记录时间：2026-12-03（执行 22；执行 29 更新真实结果；执行 31 架构返工，执行 32 补充证据归属）
- 结论：**宿主固定回归（执行 29）真实通过**——文生与首帧图生各一次，固定模型 `doubao-seedance-2-0-260128`。该回执归属受审候选 `f869c0da38a242b2a54275e2f7465f2c11c5af78`，**不是**执行 31 返工后候选的同版真实通过；本轮未改供应商路径，但不能据此标为新候选同版真实结果，是否补发真实请求由使用者决定。研发节点不读取、不复制、不回显真实凭据。
- 原层证据：`test-results/verification/20261203T041055Z-2234906492/real-seedance.md`，SHA256 `a4a01ec142a1b6d9b17a757a606aa6cb59919b29416111c5faaa9ab4fbd5aedb`；脱敏副本 `development/evidence/real-seedance-29.md`（字节一致）。
- 私有引用：工作区已提供 Git 忽略的 `test-results/private/ark-seedance.env`（仅 `PROVIDER_ARK_VIDEO_BASE_URL` / `PROVIDER_ARK_VIDEO_TOKEN` 两个变量名）。该文件不在仓库、不进入浏览器，研发未读取其内容。
- 执行入口：`TestRealProviderSeedanceVideo`（`tests/realprovider`），模型固定 `doubao-seedance-2-0-260128`，不设模型环境变量。
- 入口修复（执行 26）：真实二进制构建改为从模块根解析 `./cmd/model-relay`，不再依赖测试二进制的工作目录；`TestRealProviderBinaryBuildResolvesModuleRoot` 钉死该回归。
- 登录修复（执行 28）：宿主固定回归（执行 27）在登录阶段失败（`admin login failed: <nil>`，早于上游配置，无厂商请求/计费）。原因是登录 POST 未带 `Origin`，控制台管理面对写请求返回 403 `untrusted_origin`。已改为复用 `loginRequest` 携带服务自身 `Origin`，失败信息附 HTTP 状态与截断错误码；`TestAdminLoginRequestCarriesTrustedOrigin` 钉死回归（修前失败、修后通过）。
- 固定回归接线：`tests/change-rules.json` 的 post 组 `real-seedance-private` 在受控组全部通过后，用 `REALPROVIDER_ARK_VIDEO_ENV_FILE`（默认工作区文件 `test-results/private/ark-seedance.env`）运行该用例，报告经 `REALPROVIDER_ARK_VIDEO_REPORT` 写入回执目录的 `real-seedance.md`。
- 执行方式：受控回归通过后，由宿主对**文生视频**与**首帧图生视频**各执行一次；研发环境禁止 loopback 监听，本会话未发起真实请求、未计费。
- 执行 32 状态：使用者已安全归档私有引用（工作区 `test-results/private` 为空），自动重跑不会产生重复付费任务；固定回归 post 组 `real-seedance-private` 预期以 `not_run/private_config_absent` 留痕，受控组照常执行。如需新候选同版真实回执，须由使用者重新提供引用并明确授权，复验范围为 `TestRealProviderSeedanceVideo` 文生、首帧各一次。
- 真实结果（执行 29，宿主 `make verify-change` post 组 `real-seedance-private`，报告 `real-seedance.md`）：
  - 文生视频：HTTP 提交成功，本地任务 `jJcY-9lj…`，厂商任务 ID 已落库；厂商 `seedance`、实际模型 `doubao-seedance-2-0-260128`、终态 `succeeded`、厂商原始状态 `"succeeded"`、产物 `ready`、实报用量 108900 token；端到端约 3m30s；artifact 端点取回 2237111 字节视频，sha256 已入库核对（预览/下载可用）。
  - 首帧图生视频：本地任务 `1a2Ptk_y…`，其余状态同上；实报用量 108900 token；端到端约 4m40s；artifact 取回 1634363 字节视频并核对 sha256。
  - 报告不含凭据、完整提示词、图片原文与带签名链接；受控旅程结论与此分开陈述。
- 判定口径：
  - 真实调用成功：记录本地任务 ID、厂商任务 ID、实际模型、厂商原始状态、进度、预览/下载事实、实报 token 用量与费用「未知」，脱敏输出。
  - 引用缺失、账号无模型权限或调用不可用：报告明确「真实方舟部分未验证 / Blocked」，列出缺失输入与补齐入口（AC-8.2）。
  - 受控旅程（`controlled_http_not_supplier`）结果在任何情况下都不充当真实供应商结论（AC-8.3）。
