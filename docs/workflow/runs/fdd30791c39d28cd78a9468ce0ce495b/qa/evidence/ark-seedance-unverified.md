# 真实方舟 Seedance 2.0 核验状态（AC-8.1）：未验证

- Run：fdd30791c39d28cd78a9468ce0ce495b；节点 qa；执行 25；日期 2026-12-03
- 结论：**真实方舟部分未验证（Blocked）**。未用受控结果回填。
- 私有引用：已由权属人提供在 Git 忽略的 `test-results/private/ark-seedance.env`；本次只确认两个变量存在（`PROVIDER_ARK_VIDEO_BASE_URL`、`PROVIDER_ARK_VIDEO_TOKEN`），未读出、未复制、未回显。
- 固定模型：`doubao-seedance-2-0-260128`（测试内固定，不由环境改写）。
- 端点连通性：未鉴权 GET 返回 HTTP 401，说明 HTTPS 端点可达；未发出创建请求。

## 未完成原因

1. **候选入口缺陷（需研发修复）**：按实现文档与既有入口执行
   `REALPROVIDER_ARK_VIDEO_REPORT=… go test ./tests/realprovider -run TestRealProviderSeedanceVideo`
   在发出任何厂商请求之前失败：
   `real binary build failed: stat …/tests/realprovider/cmd/model-relay: directory not found`。
   复现：在 `tests/realprovider` 目录执行 `go build ./cmd/model-relay` 同样失败，在仓库根执行成功。原因是 `startRealService` 用相对路径 `./cmd/model-relay` 构建，而 Go 测试二进制的工作目录是包目录。修复方向：以模块根（如 `go list -m -f '{{.Dir}}'`）拼绝对包路径，或把 `cmd.Dir` 设为模块根。
2. **本会话环境限制**：QA 沙箱禁止本地端口监听。用仓库根工作目录直接运行编译后的测试二进制时，`startRealService` 在 `net.Listen("tcp","127.0.0.1:0")` 处返回 `bind: operation not permitted`，真实请求未发出。需宿主允许本地端口绑定（`sandbox.network.allowLocalBinding: true`）或在宿主测试环境执行。

## 已产生的费用

无。两次尝试均在创建视频任务之前失败；未重复付费。

## 修补后应执行的入口

修复入口后，在允许本地监听的宿主环境执行一次（测试内部完成一次真实文生、一次真实首帧图生，每个模式恰好一次）：

```
set -a; . test-results/private/ark-seedance.env; set +a
REALPROVIDER_ARK_VIDEO_REPORT=<脱敏报告路径> go test ./tests/realprovider -run '^TestRealProviderSeedanceVideo$' -count=1 -v
```

报告需记录：实际模型、厂商原始状态、任务回执（本地任务 ID 前缀、厂商任务 ID 是否落库）、进度、产物取回字节/预览下载、实报 token 用量、费用「未知」；凭据、完整提示词、图片原文与带签名链接不入报告。
