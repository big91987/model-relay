# 设计方案：隔离同租户不同 Key 的待核实费用与硬预算（Issue #186）

- Run：`0ee37e3ab60924a4d3bcaf35260bfa7f`；节点 design；执行 4；日期 2026-12-05
- 基线：main `0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853`（prepare 回执 head）
- 上游：`requirements.md`（节点 requirements，执行 3，Ready for Design）
- 结论：**Ready for Development**。本项是局部行为修复：改准入的待确认阻断范围与错误码，不新增 schema、包、接口或页面。
- 证据边界：工作区未提供 G112 原始 `budget-and-failure.json`，以 Issue #186 正文与基线源码为事实输入；本项真实供应商验证 Not Run / 不适用，受控上游只证明产品行为。

## 1. 目标与范围

同一租户下，Key A 的调用结束后费用未定稿（`admissions.pending>0` 且价格快照无可信 token 上界），不得让拥有独立硬费用预算且余额充足的 Key B 收到 503。阻断只跟随“这笔未知费用可能突破的硬费用预算”：

- 租户配置硬费用预算 → 租户范围阻断（保留共享预算保护）；
- 否则请求所属 Key 配置硬费用预算 → 只阻断该 Key；
- 两者都没有硬费用预算 → 待确认费用不阻断（软预算仍只告警）。

保留可信上界/价格前置、预留、结算、取消后的在途名额释放、核对 revision/幂等去重、账单关闭与更正语义。未知费用保持待确认，不归零、不删除受理、不伪造结算。

**不在本期**：多实例共享预算、计费/价格/上界/TPM 规则重定义、真实供应商核验、语音/视频/Playground 功能重做、页面布局重做。语音字符计量的受理流程本身不改（见 §3.6）。

## 2. 缺陷定位（基线 `0b1e810`）

| 位置 | 基线行为 | 本项处理 |
|---|---|---|
| `internal/relay/accounting.go:344-359` | `bounded` 同时决定“要求可信上界”和“待确认阻断”；后者用 `a.tenant_id=?` 整租户查询 `admissions JOIN request_prices WHERE pending>0 AND (max_input=0 OR max_output=0)`，历史待确认用 `legacy_pending.tenant_id=?` 整租户查询，命中即 503 `unbounded_usage_pending` / `historical_usage_pending`。 | 拆开两个概念：`bounded` 继续只服务可信上界/`boundedPayload`/legacy 未定价兼容；待确认阻断改由 `feeBudgetScope` 选范围、`pendingFeeBlock` 按同一归属查询。 |
| `internal/relay/accounting.go:93-121`（`usageFor`） | 展示层已按实际所有者归属：admissions 按 `tenant_id`/`key_id` 汇总 pending、reserved、fee；历史待确认按 `requests.key_id` 经 `key_controls` 的当前租户/Key 归属。 | 准入查询复用同一归属口径，消除“展示按 Key、阻断按整租户”的不一致（R1）。 |
| `internal/relay/speech_store.go:61` | 字符计量请求的 `request_prices.max_input/max_output` 写 0，待确认语音受理会命中上述整租户查询。 | 不需要按端点白名单过滤：范围化查询天然按产生该受理的 `key_id`/`tenant_id` 归属，语音待确认不再误伤其他 Key（D4）。 |
| `web/src/shared/error-codes.ts:86-87` | 只有笼统两码，操作者无法判断责任层。 | 新增四个范围化码并登记中文，旧码保留可读（§3.4）。 |

关键事实：只有“准入时未被 `bounded` 要求上界”的请求才会写入 `max_input=0/max_output=0` 的价格快照；一旦租户/Key 配了硬预算或有限 TPM，之后的准入必带可信上界，快照 `>0`。因此待确认无上界记录是“配置硬预算/TPM 之前产生、或由字符计量产生”的存量，正是跨 Key 误伤的来源。

## 3. 设计

### 3.1 预算范围判定（唯一规则）

新增包内纯函数（`internal/relay/accounting.go`，不新包）：

```go
// feeBudgetScope reports the one scope whose hard fee budget the unresolved
// unknown fees can actually exhaust: the shared tenant budget first, then this
// key's own budget. Soft budgets and TPM never own the pending block.
func feeBudgetScope(tenant, key ResourceLimits) string {
	switch {
	case tenant.Hard && tenant.Budget != nil:
		return "tenant"
	case key.Hard && key.Budget != nil:
		return "key"
	default:
		return ""
	}
}
```

判定表（与需求 R2 一致）：

| 租户硬费用预算 | Key 硬费用预算 | 阻断范围 | 理由 |
|---|---|---|---|
| 有 | 任意 | `tenant` | 任一 Key 的未知费用都可能消耗共享租户预算 |
| 无 | 有 | `key` | 只有该 Key 自己的未知费用可能消耗该 Key 预算 |
| 无 | 无 | 不阻断 | 没有可被突破的硬费用承诺；软预算只告警 |
| 仅有限 TPM | 仅有限 TPM | 不阻断待确认 | TPM 不是费用预算（REC-1，显式行为变化，见 §3.6） |

租户硬预算优先于 Key 硬预算：共享预算的保护不能被 Key 级隔离削弱。`Budget != nil` 且 `Hard == true` 才算硬费用预算；`Budget == nil` 或 `Hard == false` 不进入本阻断（软预算语义不变）。

### 3.2 归属查询（与 `usageFor` 同口径）

新增 `pendingFeeBlock`，返回 `(code string, err error)`；`scope` 只来自 `feeBudgetScope`，列名由 scope 在代码内选择（常量拼接，不接受外部输入）：

```go
func pendingFeeBlock(tx *sql.Tx, scope, tenantID, keyID string) (string, error) {
	if scope == "" {
		return "", nil
	}
	legacyColumn, admissionColumn, id := "c.key_id", "a.key_id", keyID
	if scope == "tenant" {
		legacyColumn, admissionColumn, id = "c.tenant_id", "a.tenant_id", tenantID
	}
	var pending int
	// 历史待确认：按请求的 Key 及该 Key 当前所属租户归属，与 usageFor 一致
	// （legacy_pending.tenant_id 在迁移数据里是 'legacy'，不能作为当前租户归属）。
	if err := tx.QueryRow("SELECT count(*) FROM legacy_pending l JOIN requests r ON r.id=l.request_id JOIN key_controls c ON c.key_id=r.key_id WHERE l.resolved=0 AND "+legacyColumn+"=?", id).Scan(&pending); err != nil {
		return "", err
	}
	if pending > 0 {
		return scope + "_historical_usage_pending", nil
	}
	// 无上界待确认：价格快照缺可信 token 上界，与计量类型/端点无关。
	if err := tx.QueryRow("SELECT count(*) FROM admissions a JOIN request_prices p ON p.request_id=a.request_id WHERE "+admissionColumn+"=? AND a.pending>0 AND (p.max_input=0 OR p.max_output=0)", id).Scan(&pending); err != nil {
		return "", err
	}
	if pending > 0 {
		return scope + "_unbounded_usage_pending", nil
	}
	return "", nil
}
```

- tenant 范围：admissions 用 `a.tenant_id`（与 `usageFor` 的 admissions 汇总一致）；历史用 `c.tenant_id`（当前归属，与 `usageFor` 一致）。迁移数据中的 `legacy_pending.tenant_id='legacy'` 不再导致租户范围漏检或错检。
- key 范围：admissions 用 `a.key_id`，历史用 `c.key_id`，与 `usageFor` 的 Key 汇总一致。
- 已有可信上界、仅保留在途预留的待确认记录（`max_*>0`）不进入本查询，继续通过“已确认费用 + 在途预留”参与预算判断（R2 末条，语义不变）。
- 同一范围同时存在历史与无上界记录时，沿用基线顺序先报历史码；范围确定后不再有跨层歧义。

### 3.3 准入流程改动

只改 `admitWith`（`accounting.go` 中 `bounded` 定义之后、价格快照解析之前）：

```go
bounded := tenantLimit.TPM != nil || keyLimit.TPM != nil ||
	tenantLimit.Hard && tenantLimit.Budget != nil || keyLimit.Hard && keyLimit.Budget != nil // 原样保留
if scope := feeBudgetScope(tenantLimit, keyLimit); scope != "" {
	code, err := pendingFeeBlock(transaction, scope, tenantID, record.KeyID)
	if err != nil {
		return "storage_unavailable", 503, ""
	}
	if code != "" {
		return code, 503, ""
	}
}
```

- 位置不变（仍在解析价格/上界与派发之前），因此待确认拒绝发生在调用上游之前，上游派发计数为 0；拒绝记录沿用现有 `finish("rejected", code)` 路径，保留 `requests.key_id`。
- `bounded` 的定义和后续所有使用（可信上界、`boundedPayload` 输出封顶、embeddings 字段白名单、legacy 未定价兼容 `legacy && !bounded`）逐字不变（AC-5.1）。
- 查询错误仍映射 `storage_unavailable` 503；不改事务边界、不加写操作、不引入并发窗口。
- `admitReservation`（租户/Key 的 calls/RPM/TPM/并发/硬预算检查与 `admissions` 写入）不改；`admitCharacterReservation` 与语音各能力的受理调用不改（§3.6）。

### 3.4 错误码与中文提示（本 Run 稳定契约）

四个新码均为 503，替换原先由本阻断产生的两个笼统码；旧码保留映射以读取历史记录：

| 机器码 | 责任层 | HTTP | 中文提示（`web/src/shared/error-codes.ts`） |
|---|---|---|---|
| `tenant_unbounded_usage_pending` | 租户共享硬预算 | 503 | 租户共享预算下存在待确认的未知用量，请管理员核对后再调用 |
| `key_unbounded_usage_pending` | 当前 Key 独立硬预算 | 503 | 当前 Key 存在待确认的未知用量，请核对该 Key 的待确认费用后再调用 |
| `tenant_historical_usage_pending` | 租户共享硬预算 | 503 | 租户共享预算下存在待确认的历史用量，请管理员核对后再调用 |
| `key_historical_usage_pending` | 当前 Key 独立硬预算 | 503 | 当前 Key 存在待确认的历史用量，请核对该 Key 的历史用量后再调用 |
| `unbounded_usage_pending`（旧） | 兼容读取 | — | 用量上界待确认（原样保留） |
| `historical_usage_pending`（旧） | 兼容读取 | — | 历史用量待确认（原样保留） |

- 服务端 `failure()` 的 JSON `message` 仍为既有 `Request could not be completed: <code>` 形态；中文按项目惯例由 Web 词典映射，不在网关响应里新增本地化字段（AC-3.1）。
- 提示必须同时说明“责任层（租户共享/当前 Key）”与“待核对”的下一步；四个字符串冻结，开发/测试/QA 引用同一组。

### 3.5 明确保留的语义

- **可信上界与价格前置**：有限 TPM 或有限硬费用预算下，无当前执行配置的可信上界/价格仍在派发前拒绝（`trusted_bound_required` / `price_not_ready`）；`boundedPayload` 的 chat 输出封顶注入、embeddings 字段白名单与输入上界预留不变。
- **预留/结算/取消**：`admitReservation`、`settleAdmission`、`reservationFee` 不改；取消释放并发名额、未知用量保留预留与 `pending=1`、核对后释放并确认一次、`expected_revision` 冲突、幂等重放不追加账本，均沿用既有实现。
- **未知不归零**：本项不改 `settleAdmission`/`usage_reconciliations`/`legacy.reconcile`，也不触碰任何历史行；隔离只改变“谁被阻断”，不改变记录内容。
- **共享租户预算**：已知费用、在途预留、取消后的名额释放、核对去重、账单关闭/更正全部沿用；租户硬预算命中时 `tenant_budget_exceeded` 边界不变。
- **软预算**：`hard=false` 只告警，不进入待确认阻断；额度接口继续返回 `soft_budget_exceeded`。
- **可见性**：`usageFor`/额度接口已按 Key/租户返回 `usage.pending`/`reserved_micro_usd`；拒绝记录保留 `key_id`。本项不新增页面或接口（REC-3）。

### 3.6 显式行为变化与证据边界

1. **REC-1（TPM-only 不再把待确认升级为跨 Key 503）**：这是本次唯一的行为收窄。有限 TPM 仍要求可信上界与预留，但待确认阻断只跟随硬费用预算。理由：需求要求按“实际负责的 Key 或租户预算范围”判断，TPM 不是费用预算。由 `tpm_only_no_pending_block` 子用例（TPM 下 B 成功、无上界请求仍 `trusted_bound_required`）与既有 `TestMeteringSafety`/`TestMeteringBoundViolation` 共同固定。
2. **历史归属口径**：从 `legacy_pending.tenant_id` 改为 `key_controls` 的当前归属，与 `usageFor` 展示一致。对非迁移数据无变化；对迁移数据（`tenant_id='legacy'`）现在会正确归属到 Key 当前租户，仅在租户硬预算存在时整租户阻断。
3. **语音受理不新增阻断**：基线只在 token 网关（chat/embeddings）做待确认阻断，语音字符计量受理直接走 `admitReservation`，本项不改变该边界（不把阻断扩到语音，避免超范围行为变化）；语音待确认记录现在只按责任 Key/租户影响 token 网关准入。
4. **历史待确认夹具**：`legacy_pending` 只由 schema 1/2→current 的迁移写入（`console_storage.go:44` `legacyPendingMigration`），没有“在线创建历史待确认”的正式入口。因此用**迁移入口**构造：schema2 安装 → 旧管理 API 创建上游/模型/Key → 正式 HTTP 完成一次调用 → `UpgradeConsole` → 重新打开。该路径不直接 `INSERT legacy_pending`，满足“不靠改库制造结果”。若迁移夹具因环境无法运行，替代证据是同一 `pendingFeeBlock` 的 key/tenant 分支单元测试 + 无上界 admissions 的 HTTP 用例；但仍须在 `implementation.md` 明写该替代边界，不得静默跳过（REC-5）。

### 3.7 边界与架构核对

- **无 schema 变更**：`admissions`/`request_prices`/`legacy_pending` 的列和写入都不变；无迁移。
- **无新接口/页面**：错误码字符串是既有网关错误契约的取值扩展；额度/Key/记录页面结构不变。
- **包边界不变**：仅改 `internal/relay/accounting.go`、`web/src/shared/error-codes.ts` 与测试；`architecture.json` 的模块/路径/依赖声明与当前代码一致，无需更新；`make architecture-check` 预期通过。
- **性能与并发**：查询仍是两条只读 `count(*)`，key 范围比基线更小；tenant 范围与基线等价。不新增索引（REC-4）。准入与核对并发时，最坏是“读到刚被核对的 pending 而被保守拒绝一次”，随后即可准入，无重复计费。
- **失败处理**：查询错误 → `storage_unavailable` 503；scope 为空 → 零查询、零行为变化。

## 4. AC → 持久用例 → 证据映射

| AC | 持久用例（`internal/relay`，InProcess/ActualHTTP 成对） | 关键断言 |
|---|---|---|
| AC-1.1 | `TestMeteringPendingScope*/key_isolation` | B（独立硬预算）200、上游派发 `+1`、B 记录按已知用量结算；不返回任何 pending 类 503 |
| AC-1.2 | `TestMeteringPendingScope*/key_self_block` | A（自己硬预算、有自己的无上界 pending）503 `key_unbounded_usage_pending`，派发 `+0`；B 同时 200 |
| AC-1.3 | `key_isolation` + `key_self_block` 的额度/详情断言 | A 的 `usage.pending=1`、`fee_status=pending`、预留按快照显示（无上界时 reserved=0 也可见 pending）；B 成功前后 A 的记录逐字段不变 |
| AC-1.4 | `TestEmbeddingsPendingScope*`；`TestMeteringHistoricalPendingScope*` | A 的 embeddings 无上界 pending 不阻断 B 的 `/v1/embeddings`（200、派发）；历史待确认仅 Key 硬预算时不阻断 B，租户硬预算时整租户阻断 |
| AC-2.1 | `TestMeteringPendingScope*/tenant_shared_and_reconcile` | 租户硬预算下 B 503 `tenant_unbounded_usage_pending`、派发 `+0`；错误码指向租户共享；其他租户不受影响 |
| AC-2.2 | 既有 `TestMeteringBudgetInFlight/tenant_scope`（保留，不改断言） | 已确认费 + 在途预留 + 本次预留超预算 → `tenant_budget_exceeded`；结算后预留释放、剩余额度恢复 |
| AC-2.3 | 既有 `TestMeteringBudgetTerminal`（保留，不改断言） | 取消释放并发名额、不重复派发、未知费用 pending；核对后确认一次 |
| AC-2.4 | `tenant_shared_and_reconcile` + 既有核对用例 | 正式核对后 A pending 归零、预留释放、只确认一次；幂等重放不追加账本；过期 revision 冲突；随后 B 准入 200 |
| AC-2.5 | `TestMeteringPendingScope*/soft_budget_no_block` | 软预算（`hard=false`）下 A/B 均 200；额度接口显示 `hard=false` 与既有软预算提示 |
| AC-3.1 | `web/tests/errors.test.ts` + 各拒绝子用例 | 四个新码映射中文且含“租户共享/当前 Key”与“核对”；旧两码仍映射 |
| AC-3.2 | 各子用例的 `GET .../limits` 与 `workspace/requests/{id}` | 拒绝记录 `key_id` 为实际 Key；Key 视图显示各自 pending/reserved，租户视图显示汇总 |
| AC-3.3 | `web/tests/errors.test.ts`；既有 `browser-console-quick`/`console.mjs` 旅程不变 | 无布局/文案位置变化；既有旅程断言不删不弱化 |
| AC-4.1 | 上述 ActualHTTP 用例（真实 listener、隔离临时目录/端口/SQLite、显式受控上游） | 修复前基线复现（见 §5.3）；修复后同一用例通过 |
| AC-4.2 | `make verify-change`（预期 `go-relay` + `node-react-components` + `browser-console-quick`） | 所有选中组退出 0；`implementation.md` 建立本表到运行证据的映射 |
| AC-4.3 | 独立 QA | 版本/分支一致、实际选组、拒绝码/派发/账本/额度/账单；真实供应商 Not Run |
| AC-5.1 | `tpm_only_no_pending_block` + 既有 `TestMeteringSafety`、`TestMeteringBoundViolation` | TPM-only 不再阻断 pending，但无上界请求仍 `trusted_bound_required`；封顶注入与字段白名单不变 |
| AC-5.2 | 既有 `go-relay` 全包 | calls/RPM/TPM/并发、停用/轮换/暂停/授权/幂等、账单、历史核对、语音、视频不回归 |
| AC-5.3 | 既有 React/浏览器组 | 既有断言不弱化；新增码更新词典测试而非放宽断言 |

## 5. 测试设计细节

### 5.1 无上界 admissions（chat 与 embeddings）

在 `internal/relay/metering_regression_test.go` 增加成对入口：

- `TestMeteringPendingScopeInProcess` → `meteringPendingScope(test, false)`
- `TestMeteringPendingScopeActualHTTP` → `meteringPendingScope(test, true)`
- `TestMeteringHistoricalPendingScopeInProcess/ActualHTTP` → `meteringHistoricalPendingScope(test, actual)`
- `TestPendingBudgetScope`：`feeBudgetScope` 表驱动单元测试（租户硬优先、Key 硬、无、TPM-only、软预算、`Budget=nil`）。

`meteringPendingScope` 用 `meteringInstallation`（受控上游支持“不报 usage”模式，且已收敛为单候选）构造 A 的无上界 pending：

1. 清空租户限额（`PUT tenants/{t}/limits` `{revision:1, hard:true}`，无 budget/tpm）。
2. 新建 chat 别名（如 `unbounded`）指向受控候选并发布价格；**不登记 `model_bounds`**，并把该别名授权给租户。新建 Key A（授权 `unbounded`）与 Key B（授权 `governed`），用 `meteringContend(..., secret)` 以显式 Key 发起请求；复用 `fixture.key` 时则用 `PATCH tenants/{t}/keys/{A}` 补授权。这是得到 `request_prices.max_input=0/max_output=0` 的正式配置路径（不删库、不改行）。
3. 受控上游切到“200 但不报 usage”模式，Key A 调 `unbounded` → 200；随后 `usage.pending=1`、`fee_status=pending`（`GET workspace/requests/{id}` 或导出列），已确认费用不写成真实零。
4. 子用例：
   - `key_isolation`：创建 Key B（可用 `governed` 别名，已有可信上界），`PUT .../keys/{B}/limits` 硬预算充足；B 调 `governed` → 200、派发 `+1`、B `usage` 为已知 `fee`；A 的 pending/reserved 不变。
   - `key_self_block`：给 A 也配硬预算；A 调 `unbounded` → 503 `key_unbounded_usage_pending`、派发 `+0`、拒绝记录 `key_id=A`；B 仍 200。
   - `tenant_shared_and_reconcile`：把租户改成硬预算；B → 503 `tenant_unbounded_usage_pending`、派发 `+0`；核对 A（`POST workspace/requests/{A}/reconciliations/1`，`expected_revision:1`）后 pending 归零、预留释放、费用只确认一次；以同幂等键重放返回已应用且账本不翻倍；过期 revision 冲突；随后 B → 200。
   - `soft_budget_no_block`：租户 `{hard:false, budget:...}`、无 Key 硬预算；A/B 均 200；额度接口 `limits.hard=false`。
   - `tpm_only_no_pending_block`：租户仅有限 TPM；B 调 `governed` → 200；把 `unbounded` 授权给 B 后 B 调它 → 503 `trusted_bound_required`（AC-5.1）。
   - 其他租户的 Key 不受本租户租户级阻断影响（沿用既有跨租户断言方式）。
5. 每个拒绝都用 `meteringReject`/`rejectEvidence` 口径：同 ID 拒绝记录、`attempts` 为 0、拒绝前后两个 scope 的 `ResourceUsage` 不变。

`TestEmbeddingsPendingScope*` 放在 `internal/relay/embeddings_test.go`，复用 `embeddingsInstallation`：

- 新建 embeddings 别名（如 `vector-unbounded`）指向受控候选、发布价格、**不登记 bounds**，授权给租户；并把该模型收敛为单候选，避免一次未知调用产生多尝试。
- 受控上游切到“HTTP 500 且不带 usage”（既有 mode 10 语义）→ A 的 `/v1/embeddings` 产生 `max_input=0/max_output=0` 的待确认受理。
- 再切回成功模式；Key B 配硬预算后调 `/v1/embeddings`（`vector` 别名有 bounds）→ 200、派发 `+1`；A 自己配预算后 embeddings → 503 `key_unbounded_usage_pending`；租户硬预算后 B → 503 `tenant_unbounded_usage_pending`。这证明同一门覆盖 embeddings（AC-1.4）。

### 5.2 历史待确认（迁移入口）

`meteringHistoricalPendingScope` 构造（复用现有包内资产，不新增测试框架）：

1. `installation(test)` 得到 schema2 安装与旧管理员密码；用旧管理 API（`upstreams`/`models`/`keys`，与 `console_migration_test.go` 版本 2 分支相同）创建上游、模型 `alpha`、Key A，并用受控 transport 经正式 `/v1/chat/completions` 完成一次调用，记录 `X-Request-ID`。
2. `store.Close()`；`UpgradeConsole(directory, keyFile, archive)`；重新 `Open`；`New` 受控服务（ActualHTTP 用真实 listener）。
3. 控制台登录（同一密码）；确认 `legacy_pending` 未解决（`workspace/overview` 的 `legacy_pending_requests=1`）。
4. 为 `alpha` 发布价格与 `model_bounds`（供 B/A 的有界请求通过可信上界），租户限额先置为 `{hard:true}` 无预算。
5. 创建 Key B（授权 `alpha`），配硬预算：B 调 `alpha` → 200（修复后）/ 503 `historical_usage_pending`（基线复现），派发 `+0`（基线）。
6. 给 Key A 配硬预算：A 调 `alpha` → 503 `key_historical_usage_pending`、派发 `+0`（A 是历史待确认的责任 Key）。
7. 租户硬预算（revision 递增）：B → 503 `tenant_historical_usage_pending`、派发 `+0`。
8. 经 `POST workspace/requests/{历史ID}/legacy-reconciliations` 正式核对（含幂等重放）；随后 B → 200；核对后费用只确认一次，pending 归零。
9. 证据只记脱敏的请求标识、状态码、错误码、派发计数、额度与账本金额；不打印 secret、密钥或本机路径。

### 5.3 修复前基线复现（AC-4.1）

在同一测试文件、同一受控上游下，开发先不应用修复，运行新子用例并保留失败输出：

- `key_isolation`：B 收到 503 `unbounded_usage_pending`，受控上游派发计数增量为 0。
- `tpm_only_no_pending_block`：B 收到 503 `unbounded_usage_pending`（证明 REC-1 变化点）。
- `meteringHistoricalPendingScope` 第 5 步：B 收到 503 `historical_usage_pending`，派发增量 0。
- `tenant_shared_and_reconcile`：基线同样 503，但码为旧码、无法区分责任层。

把“基线命令 + 关键输出摘要”和“修复后同用例通过”的摘要写进 `implementation.md`；不得把基线失败输出当作通过证据，也不得用改库/删记录让用例变绿。

### 5.4 Web 词典

- `web/src/shared/error-codes.ts` 增加四个新码与两条旧码保留。
- `web/tests/errors.test.ts` 断言四个新码的中文与责任层关键词，并保留旧码断言。
- 无页面结构变化，不为本项新增浏览器断言；既有 `console.mjs`/390px 旅程保持。

## 6. 影响面

- **共享组件/接口**：`admitWith` 的准入顺序（所有 token 网关请求：chat 普通/SSE、embeddings、Playground 会话路径都经由它）；网关错误码契约（新增取值，旧值保留）。`admitReservation` 与语音受理不受影响。
- **账务组件**：`usageFor`、`settleAdmission`、`reconcileLegacy`、`billing` 均不改；测试通过既有读取口径验证。
- **旅程**：额度页、Key 限额、调用记录只多识别四个码，布局/交互不变；Playground 与浏览器旅程预期零变化。
- **配置/运维**：无新配置项、无迁移、无运维步骤。

## 7. 设计引入的验证风险

1. **构造无上界 pending 必须走正式配置**：只能通过“无 bounds 的别名 + 不报 usage 的受控上游”产生 `max=0` 快照；不得直接改 `request_prices`/`admissions`。开发需在用例注释中写清这是受控协议行为，不是真实供应商证据。
2. **迁移夹具较重**：`meteringHistoricalPendingScope` 会各建一次 schema2 + 升级；必须使用 `t.TempDir()` 隔离目录与随机端口，避免并行用例共享数据库。`go-relay` 组已 uncapped，正常耗时不构成失败。
3. **REC-1 行为收窄**：若既有用例隐式依赖“TPM 下 pending 阻断”，会在 `go-relay` 暴露。基线已核对 `metering_*` 与 `console_summaries_test.go` 无此断言；仍以全包回归为准，不得通过放宽既有断言消除失败。
4. **错误码契约**：四个字符串一经合并即为对外契约；词典、测试、`implementation.md` 必须同组更新。旧码只用于读取历史记录，不再由准入产生。
5. **可观测性**：拒绝记录必须保留 `key_id`（现有 `finish("rejected", code)` 路径保证），测试显式断言；不得为提示新增跨 Key 数据暴露。
6. **真实供应商分离**：本项真实供应商 Not Run / 不适用；受控结论文档与 QA 回执必须分开标注，不得把受控结果写成真实供应商联调。

## 8. 决策记录

| 决策 | 选择 | 理由 / 备选 |
|---|---|---|
| D-1 阻断范围来源 | 只跟随硬费用预算，租户优先、否则 Key | 需求 R2；备选“同时跟随 TPM”会让 TPM 改变费用责任，已拒绝（REC-1） |
| D-2 归属口径 | 复制 `usageFor`：admissions 用受理行 `tenant_id`/`key_id`，历史用 `key_controls` 当前归属 | 展示与准入一致（R1）；备选保留 `legacy_pending.tenant_id`，会漏掉迁移数据的当前租户 |
| D-3 实现位置 | `accounting.go` 内的 `feeBudgetScope` + `pendingFeeBlock`，`admitWith` 调用 | 复用唯一准入门与现有事务；备选新增策略包/接口，当前无独立生命周期，违反最小必要 |
| D-4 错误码 | 冻结需求给出的四个字符串，503；旧两码保留 | 需求 AC-3.1 / REC-2；两维（Key/租户 × 无上界/历史）可区分 |
| D-5 语音受理 | 不新增待确认阻断，只作为待确认来源被正确归属 | 保持基线边界，AC 只要求 token 网关准入；避免超范围行为变化 |
| D-6 schema/页面/接口 | 均不新增 | REC-3/REC-4；现有额度/Key/记录视图已能定位责任 Key 与 pending |

## 9. 架构核对（architecture.json）

- `internal/relay/*.go` 属 `relay` 模块，`architecture.json` 已声明；本项不新增包、不新增跨模块依赖，模块图无需更新。
- 无新持久化边界、无新接口层；`saas_responsibilities`、`gateway_request_lifecycle`、`gateway_upstream_separation`、`frontend_features` 的现有划分不变（准入规则仍集中在 accounting.go，前端只加词典）。
- 结论：`architecture.json` 与项目一致，本项不修改；`make architecture-check` 作为开发自检。

## 10. 交付给研发的要点

1. 按 §3.1–§3.3 实现 `feeBudgetScope`/`pendingFeeBlock` 并替换 `admitWith` 的 `bounded` 待确认块；`bounded` 其余使用逐字保留。
2. 按 §3.4 更新词典与 `errors.test.ts`；不改 `failure()` 响应形状。
3. 按 §5 落四组成对用例 + 单元测试，按 §4 建 AC→用例→证据映射，按 §5.3 保留基线复现。
4. 在 `implementation.md` 记录：预期 `make verify-change` 选中 `go-relay`、`node-react-components`、`browser-console-quick`（`internal/relay/*.go` 触发 go-relay+browser-console-quick；`web/src/shared/**` 触发 node-react-components+browser-console-quick，组去重），并附实际回执与脱敏证据。
5. 若实现中发现必须 schema 演进或新增接口，停止并按 REC-3/REC-4 交回需求/设计，不在本单内自行扩大。
