# 架构检查

本仓安装架构检查工具 0.4.1，唯一维护源为 Agent Platform 的 `examples/arch-template`，来源提交 `0540677ca693896b58ecf8afdad0eceda033a6f1`（包含维护源 PR #8 的工具及安装清单修复）。工具通过标准 `scaffold.py --update-tool PROJECT` 升级，`SOURCE.json` 保存版本与逐文件摘要；不在本仓手工修改已分发的工具。

## 执行与报告

运行 `make architecture-check`。完整 `make verify` 的 `verify-gates` 包含同一检查；GitHub Architecture checks 在 PR 和主线执行，并展示及保留同版 JSON、Markdown 报告。

默认只运行确定规则，不隐式调用外部模型。报告位于忽略的 `harness-output/architecture/`，每次独立保留，`latest-report` 文件用于固定归档入口。退出码 0 为声明规则通过，1 为违规或需复核，2 为检查未完成；未完成不当作通过。

`architecture.json` 声明 `cmd`、`internal` 中的 Go 与 `web/src` 中的控制台生产代码；`web/tests`、`*.test.ts(x)` 与 Go 测试从依赖规则排除。启动包依赖 `relay`；`relay` 可依赖纯选路包 `routing-policy`（`internal/routingpolicy/**`，禁止 `database/sql*`、`net/http*`，自身另有导入守卫）。控制台分为 `console-shell`（`web/src/app/**`、`web/src/main.tsx`：组装、唯一主题状态与首帧启动源 `app/theme-preflight.ts`）、`console-shared`（shared，不得依赖其他前端模块；含主题规则与展示控件）、`console-request-read`（`web/src/requests/**`：请求详情与导出，只依赖 shared，公开入口 `web/src/requests/index.ts`）与 `console-features`（features，可依赖 shared 与 request-read），`console-build` 覆盖 Vite 配置与构建脚本。首帧阻塞脚本 `/admin/assets/theme-init.js` 是构建产物：`web/scripts/theme-init-build.mjs` 把 `app/theme-preflight.ts` 打包进 `internal/relay/web/dist/assets/`，因此其作者源随 `console-shell` 归属，生成物无需（也不应）在 `architecture.json` 中单列路径。`internal/relay/web/dist` 是构建产物并被固定忽略。通过当前规则不代表已经符合目标职责划分，也不代表产品验收通过。

## 模型架构评审

需要模型评审时，按已安装工具 README 显式配置服务 URL、模型和私有凭据，运行 `inspect_project.py --review-command`。密钥不写入仓库或命令参数。材料发送范围和提供商使用由调用方明确授权。

内置 7 项及本仓声明的 8 项场景要求，共 15 项检查；新增四项为 `gateway_routing_storage_separation`、`speech_admission_facts_ownership`、`price_publish_operation_ownership`、`console_availability_and_readback_ownership`。规则结果与模型判断分别报告；模型只能提出候选架构问题，不能清除规则违规。工具检查职责、依赖、规则归属、状态和抽象，不判定产品业务计算结果。报告列出具体位置、解析器识别的函数或类型、依据及调整建议，保留模型原文。旧版历史报告保持原样，不作为当前工具已执行的证据。

模型格式、引用及语义仍有波动，不能把一次接受报告当成稳定性证明。0.4.1 的真实复验有结构和歧义引用拒收记录，见维护源[治理范围核对](https://github.com/big91987/agent_platform/blob/9fa9f7a/docs/03-delivery/architecture-tool-governance-review-2026-11-06.md)。

## 安装升级

首次采用维护源的 `scaffold.py --install-tool PROJECT`，后续使用 `--update-tool PROJECT`；本地工具源码漂移和运行中的检查会阻止升级。升级后重新安装锁定 npm 依赖并运行项目检查入口。模型评审、产品测试和平台工作流执行分别验收，本次接入不包含产品模块重构或产品 QA。

## 职责边界的可执行守卫

规则依赖窗口之外，以下检查与生产源码同提交维护：

- `internal/relay/ownership_contract_test.go` 用 `go/ast` 解析 `routing.go`、`routed_proxy.go`、`routing_latency.go`、`speech_policy.go`、`console_api.go` 与 `pricing_publish.go`，拒绝选路路径的写事务与决策 SQL、语音策略的 SQL、日志对 `speech_clone_jobs` 的直接读取以及 HTTP 入口的发布规则；合成源码夹具证明每条规则能在违规实现上失败。
- `internal/routingpolicy/policy_test.go` 覆盖禁用/冷却/优先级/权重/低延迟/探索/无候选，并读取本包导入，拒绝 `database/sql`、`net/http` 与 `internal/relay`。
- `web/tests/architecture.test.ts` 检查 `console-features` 不导出请求详情/导出、不重算 Key 可用性或来源延迟文案，页面参与读回结算，`console-request-read` 不反向依赖 features/shell；合成文件逐条验证规则可失败。
- `tests/architecture/` 用同版本 archcheck 运行违规与合规 Go 夹具（`go-tests-architecture` 组），并守卫 `architecture.json` 中路由、request-read 模块与四项 `review_checks` 不被删除。
