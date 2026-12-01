# AC-4 真实供应商核验报告（embedding-3）

- Run：`15455cba439f46c63c8806c22164a21a`；节点 development；日期 2026-12-01
- 结论口径（独立陈述，不与受控 HTTP 结果混合）：**供应商联调 Not Run——真实联调阻塞（缺已授权私有配置引用）**
- 受控 HTTP 实现与验证：照常交付，见同目录 `development/implementation.md`；任何受控上游结果均不充当真实厂商通过（AC-4.3）

## 1. 当前状态：真实联调阻塞（AC-4.2）

本轮执行环境中不存在已授权的私有配置引用，真实核验未执行，未产生任何真实供应商调用记录。缺失输入逐项如下：

| # | 所需输入 | 注入方式（env，不入库不入仓） | 当前状态 |
|---|---|---|---|
| 1 | 真实提供方 HTTPS base URL（须公网可达且提供 embeddings 服务） | `PROVIDER_BASE_URL` | 未提供 |
| 2 | 该提供方的已授权 API token | `PROVIDER_TOKEN` | 未提供 |
| 3 | `embedding-3` 在该提供方的实际远端模型名 | `PROVIDER_EMBEDDING_MODEL` | 未提供 |
| 4 | 宿主出网许可与本地回环监听许可（本轮沙箱禁本地 bind、外网经代理过滤） | 由固定回归 Connector 在宿主执行 | 受限 |

任何一方补齐上述引用后，无需改代码即可复验（见 §2）；在引用注入前，本报告保持 Not Run 口径，不做任何真实通过声明。

## 2. 核验程序（已就绪，等待引用）

核验程序已按设计 §10 契约落仓：`tests/realprovider/realprovider_test.go`（`go test ./tests/realprovider -v`）。

执行契约：

1. 三项引用全部经环境变量注入；任一缺失即跳过（本轮沙箱实测 skip，日志：`real provider references not provided (missing PROVIDER_BASE_URL, PROVIDER_TOKEN, PROVIDER_EMBEDDING_MODEL); controlled HTTP evidence only, real integration stays Not Run`）。
2. 构建真实 `model-relay` 二进制 → 标准入口 `init` 建隔离临时安装（测试自有临时目录）→ 标准 `serve` 起真实服务（回环临时端口，healthz 就绪等待）。
3. 经产品路径 `/admin/api` 配置：upstream（真实 URL + token，`source_kind=provider`）→ 租户 → 模型别名 `embedding-3`（`kind=embeddings`，候选指向真实远端模型）→ 租户授权 → 价格 → 网关 Key（幂等键经 `Idempotency-Key` 头注入）。
4. 持网关 Key 自服务端调 `POST /v1/embeddings`：单条 + 批量（3 条），记录实际响应摘要——模型名、`data` 条数与 index 顺序、向量维度、usage（prompt/completion/total）、端到端耗时；凭据与完整向量原文不入报告。
5. 报告回写 `REALPROVIDER_REPORT` 指定路径，结尾按"供应商联调 Pass / Fail"单独给结论。

## 3. 与受控结果的边界

- 本轮全部功能回归（`internal/relay/embeddings_test.go` 等约 30 个用例，含 InProcess/ActualHTTP 双变体）均使用 `httptest` 受控上游，只证明网关实现行为（契约、授权、限额、结算、schema 5 升级链）。
- 受控上游不运行真实 `embedding-3` 供应商代码；其响应形状由测试固定。据此无法推断真实供应商的协议兼容性、维度、usage 口径或延迟。
- 真实核验执行后应替换本报告的阻塞结论，并保留当时的受控证据不变。
