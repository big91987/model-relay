# 现状核对与缺口：按 API Key 在途请求上限

基线：main `70a4f55b5cfd737e0882936ab8f65bbd66fcaed2`（工作区 HEAD，开始核对时工作树干净）。范围：Issue #112 接替 #111，沿用验收范围。本文记录代码事实与本地执行结果，不把未执行项写成通过。

## 1. 生产实现事实

### 1.1 每把 Key 的在途限额已存在

- `internal/relay/accounting.go:16-24`：`ResourceLimits.Concurrency *int64`，与 `Calls/RPM/TPM/Budget` 并列，JSON 字段为 `concurrency`。
- `internal/relay/console_storage.go:24`：`resource_limits` 表以 `(owner_type, owner_id)` 存储 `concurrency`，`owner_type` 允许 `tenant` 与 `key`。
- `internal/relay/console_api.go:90-124`：`GET .../limits` 返回 `limits`、`usage`、`period`；`internal/relay/console_keys.go:174-180` 将 `tenants/{tenant}/keys/{id}/limits` 映射到 Key 所有者的限额接口。
- `internal/relay/console_api.go:127-172`：保存限额要求管理员角色，校验非负并写 `resource_limits`，保留版本号与审计。
- `internal/relay/console_keys.go:237`：新建 Key 时写入 `concurrency=NULL` 等默认值，即初始不限。

### 1.2 受理前检查与超限拒绝已存在

- `internal/relay/accounting.go:82-110`：`usageFor` 以 `admissions.running=1` 的行数计算 `Concurrency`，Key 维度按 `key_id` 聚合。
- `internal/relay/accounting.go:290-295`：在租户与 Key 两个 owner 上依次检查 `Concurrency`，超限返回 `{owner.kind}_concurrency_exceeded`，HTTP 429。
- `internal/relay/proxy.go:154-168`：`Store.admit` 返回错误时不转发上游，直接写拒绝响应并携带 Request ID。
- `internal/relay/accounting.go:297`：只有全部检查通过才插入 `admissions` 且 `running=1`，因此拒绝请求不占用名额。
- `internal/relay/proxy.go:129-157`：受理在 `server.mu` 锁内执行；同进程并发受理被串行化，避免瞬时超发。

### 1.3 终态释放与重启回收已存在

- `internal/relay/accounting.go:343-449`：`settleAdmission` 计算结算后执行 `UPDATE admissions SET running=0`，按 `request_id` 幂等。
- `internal/relay/store.go:343-369`：`Finish` 在 Schema 3 下调用 `settleAdmission`，覆盖成功、失败、取消、超时等终态。
- `internal/relay/proxy.go:38-62`：`finish` 在客户端取消时把状态覆盖为 `canceled/client_canceled`，随后调用 `Store.Finish`。
- `internal/relay/routed_proxy.go:15-67,86-107,145-170`：受理后的各失败路径（无候选、请求构造失败、上游连接失败、存储失败）都经 `respond` 调用 `finish`，不会把名额留在运行态。
- `internal/relay/console_storage.go:103-129`：启动时扫描 `admissions.running=1`，逐条 `settleAdmission` 并写 `request.recover` 审计；已有进程级测试确认重启后 `usage.concurrency=0`、原请求为 `process_interrupted` 且未知用量保留（`internal/relay/console_process_test.go:175-190`）。

### 1.4 请求入口

- `internal/relay/server.go:158-161`：仅注册 `GET /v1/models` 与 `POST /v1/chat/completions`；仓库中不存在 `/v1/embeddings` 或向量路由。
- `internal/relay/web/workspace.js:264` 起：Playground 用浏览器 `fetch('/v1/chat/completions')`，普通与 SSE 都走同一入口，使用用户输入的应用 Key。
- 因此 Playground 已天然共享同一把 Key 的受理与在途计数；向量 / Embeddings 尚未具备入口。

## 2. 管理台现状

| 位置 | 现状 | 与本轮要求的差距 |
|---|---|---|
| 限额页 Key 级编辑 | `internal/relay/web/workspace.js:206` 字段名为“本地并发”；帮助文案“留空无限；0为禁止；调整不会清零已用量” | 措辞未使用“在途请求”，用户容易与 RPM/TPM/金额混淆 |
| 限额页用量表 | `workspace.js:218` 显示“本地活跃并发”及 `usage.concurrency` | 计数已可用，但标签不可读 |
| Key 列表 | `workspace.js:255` 仅显示费用“已用 / 预留 / 上限”，未显示在途上限或当前在途 | 管理员无法在 Key 列表直接核对每把 Key 的在途状态 |
| Playground 失败 | `workspace.js:264-283` 失败时显示 `调用失败：<机器错误码>`；Request ID 只写入记录按钮的 `data-id`，未在错误文本中展示 | 并发 429 没有中文原因，也没有显式 Request ID；用户需猜测 `key_concurrency_exceeded` 的含义 |
| 文档 | `README.md:11,64` 提到“并发”与资源限额，但未记录 429 并发错误码族，也未说明向量入口不存在 | 调用方缺少稳定错误码与能力边界说明 |

## 3. 现有测试覆盖

| 测试 | 覆盖 | 不足 |
|---|---|---|
| `internal/relay/console_resource_matrix_test.go:105-191` | Key/租户两个维度、calls/RPM/TPM/concurrency/budget 的 N=1 边界；进程内与 `ActualHTTP` 两套 | Key 维度只有一把 Key；没有 N=2 共享、跨 Key 独立、SSE 生命周期、限额在途变更或 Key 级重启 |
| `internal/relay/console_resource_matrix_test.go:202-305` | 租户级并发 N=2、多 Key 合计与独立租户 | 设置的是租户级 `concurrency`，不是“每把 Key 各自上限独立”场景 |
| `internal/relay/metering_regression_test.go:395-523` | 租户级 RPM/TPM 竞争、原子受理、拒绝不派发 | 未覆盖 Key 级并发竞争 |
| `internal/relay/metering_regression_test.go:545-590` | 受理后、派发前取消，结算归零，迟到终态不重复释放 | 进程内直接调用，不是真实 HTTP；未证明“下一次可再调用” |
| `internal/relay/metering_regression_test.go:634-720` | SSE 打开期间 `Concurrency=1`，取消后释放；`ActualHTTP` 版本存在 | 未设置 Key 并发上限，未验证上限下的拒绝与再次受理；未覆盖成功结束、连接中断、普通请求取消 |
| `internal/relay/console_process_test.go:70-200` | 真实子进程被 kill 后重启，租户级 `concurrency` 归零、原请求 `process_interrupted` | 租户级而非 Key 级；未验证重启后同一把 Key 的上限仍生效并可再次受理 |

## 4. 实际执行

本节点在沙箱内执行了以下命令（工作区 HEAD 为 `70a4f55`）：

```text
GOCACHE="$PWD/.cache/go-build" CGO_ENABLED=1 go test ./internal/relay \
  -run 'TestConsoleResourceMatrixInProcess/key/concurrency|TestConsoleSharedResourcesInProcess|TestMeteringCancellationInProcess|TestMeteringUndispatchedInProcess' \
  -count=1 -parallel=2 -timeout 240s
```

结果：`ok model-relay/internal/relay 1.240s`，退出码 0。以上为进程内路径，不作为真实 HTTP 证据。

同一命令替换为真实监听测试时：

```text
go test ./internal/relay -run 'TestConsoleResourceMatrixActualHTTP/key/concurrency|TestMeteringCancellationActualHTTP' ...
```

结果：`listen tcp 127.0.0.1:0: bind: operation not permitted`，退出码非 0。原因是本节点沙箱禁止监听本地端口，不是产品失败；真实 HTTP 必须由项目固定验证 Connector 在主机执行。

未执行：完整 `make verify`、浏览器 Playground 旅程、Key 级重启回归、真实供应商并发。均需后续节点在主机或提供凭据后完成。

## 5. 缺口结论

**机制已存在，不需要重建。** 实际缺口为：

1. **按 Key 的真实 HTTP 生命周期证据**：N=2 共享与 N+1 拒绝、两把 Key 的 Key 级额度独立、SSE 在流结束前持续占用、普通/SSE 成功、受理后响应前失败、主动取消、真实 TCP 断连、超时后的再次调用、在途期间增减/清零/留空限额、Key 级重启回收。现有测试分散且多为租户级或进程内，不能直接作为本 Issue 的验收证据。
2. **用户可见文案与可观察性**：限额页“本地并发 / 本地活跃并发”改为“在途请求上限 / 当前在途请求”；管理台对每把 Key 清晰呈现上限与当前在途（位置可由设计决定，Key 列表或限额页均可）；Playground 对 `key_concurrency_exceeded` 与 `tenant_concurrency_exceeded` 显示中文原因和 Request ID。
3. **文档**：补充 429 并发错误码族、在途数口径，以及向量 / Embeddings 未实现、当前不受该额度保护的事实。

未发现需要新增表结构、管理端点或第二套计数器的生产缺陷；若设计或实现阶段发现实际缺陷，应在保持现有语义的前提下修复并补回归，而不是另建机制。
