# 独立验收报告：/v1/embeddings 功能与用量追踪

- Run：`15455cba439f46c63c8806c22164a21a`；节点 qa 执行 12；日期 2026-12-01
- 被验版本：分支 `workflow/15455cba439f46c63c8806c22164a21a`，HEAD `917bf6b`（=基线 main），候选为工作树未提交改动；产品代码（protocol/accounting/proxy/routed_proxy 等）最后修改先于固定回归起跑 12 分钟，三方（研发、固定回归、架构审查）同版，两份 connector 回执均 `source_unchanged=true`
- 结论：**Go with known issues**（无 P0/P1；1 条 P3 测试工程发现 + 按契约保留的 Not Run 项）→ 交人工确认
- 证据：`qa/evidence/qa-independent-checks.log`（本报告全部独立执行与静态复核的原始记录）

## 1. 回执核对（研发 AC→用例交接 vs 回执实际执行）

| 回执 | 版本 | 结果 | 与候选关系 |
|---|---|---|---|
| tests 执行 10（命令版本 42，exit 0） | base `917bf6b`，working_tree `6db7adea…` | `make verify-change` → 选测 widened 至 full-quick：format/vet/build/errorcodes/tsc/vitest/node--test(70)/tests-verify/浏览器三视口 console 旅程全绿 | **`TestEmbeddings` 在回执日志出现 0 次**：18 个新增用例、全量 relay 包、迁移旅程、cmd 测试宿主均未执行（widening 以"full-quick subsumes go-relay"为由用 5 个冒烟用例替代 go-relay 全量，前提不成立） |
| code_review 执行 11（命令版本 42，exit 0） | candidate `eb5a6e9…`，base `917bf6b` | findings=0、baseline=0、static_regressions=0、advisories=0、unresolved=0、archcheck exit 0 | 落盘 `harness-output/architecture/latest-report.json` 与 disposition 同 candidate 快照、0 findings，与回执一致；研发 §5 所述 2 条发现已修复并复验 |

研发交接中"待宿主执行"的四项（ActualHTTP 用例、TestCLIInstallationCommands、迁移旅程、make verify）**均未出现在固定回归回执中**。该缺口由 QA 亲自补验弥合（见 §2），弥合后无任何 AC 缺证据。

## 2. AC 验收矩阵

证据类型：`独立实测`=本节点在当前工作树亲自执行；`同版回执`=宿主/审查回执复核；`Not Run`=未执行。

| AC | 结果 | 证据 |
|---|---|---|
| AC-1.1 单条 200、透传原文、X-Request-ID、usage 记录 | Pass | 独立实测：`TestEmbeddingsContractInProcess` PASS（-race，响应字节与上游逐字节相等断言）；同版回执：研发沙箱同组 PASS |
| AC-1.2 批量条数一致、`data[i].index==i` 顺序 | Pass | 独立实测：`TestEmbeddingsContractInProcess`（批量构造）+ `TestEmbeddingsLedgerInProcess`（batch order 断言 `entry.Index==i`）PASS |
| AC-1.3 非法输入 13 例本地拒绝、信封+request_id、上游零触达、rejected 留痕 | Pass | 独立实测：`TestEmbeddingsRejectsInProcess` PASS（坏 JSON/缺 model/input/空串/空数组/非字符串/token 数组/null/dimensions/encoding_format/user/chat 字段/stream；断言 `state=rejected`、`attempts=0`） |
| AC-1.4 能力/参数错误可诊断、三码互异 | Pass | 独立实测：`TestEmbeddingsCapabilityInProcess` PASS（`model_not_embeddings`/`model_not_chat`/`unsupported_field` 互异，上游零触达） |
| AC-1.5 聊天与 `/v1/models` 契约不变 | Pass | 独立实测：全量 relay 包 -race 97 PASS（含 `TestMeteringUndispatchedInProcess` 新签名 chat 路径）；静态复核 `server.go:524` listModels 仅查 alias 不暴露 kind；同版回执：宿主 chat ActualHTTP 冒烟 5 例全绿（含 SSE 与计费） |
| AC-2.1 401/403 拒绝路径留痕 | Pass | 独立实测：`TestEmbeddingsAuthorizationInProcess` PASS（unknown key/model_forbidden/tenant_paused） |
| AC-2.2 限额共用同一账户、429 前缀码、混合计数 | Pass | 独立实测：`TestEmbeddingsLimitsMixedInProcess` PASS（聊天+embeddings 交错共用 tenant RPM，第 3 发 429） |
| AC-2.3 拒绝与结算落库证据 | Pass | 独立实测：拒绝断言（embeddings_test.go:235）+ Ledger/Bounded 结算断言 PASS；admissions/charge_entries 经 `workspace/requests/{id}` 核对 |
| AC-2.4 bounded embeddings 预留/结算（D5 闭合） | Pass | 独立实测：`TestEmbeddingsBoundedInProcess` PASS（在途预留=3×40 输入界；并发 429；结算后 Calls1/RPM1/TPM7/Fee7/预留0） |
| AC-2.5 聊天同限额行为不变 | Pass | 独立实测：metering 既有回归 InProcess 全绿；同版回执：宿主 `TestMeteringWindowsActualHTTP` PASS |
| AC-3.1 同请求 ID 关联 attempts/prices/charge_entries/admissions | Pass | 独立实测：`TestEmbeddingsLedgerInProcess` PASS（3 price_snapshots+1 attempt+1 charge_entry 关联同一请求 ID） |
| AC-3.2 已知用量计费、契约内零输出不误记未知（D6 闭合） | Pass | 独立实测：known 路径 `pending=0`、`completion_tokens=0`（已知零）全结算 PASS；静态复核 `embeddingsUsageFrom`（protocol.go:520） |
| AC-3.3 未知费用不记已结算零元 | Pass | 独立实测：unknown 路径 `pending=1`、`fee_reserved="48"`、`unknown_is_not_zero=true` PASS |
| AC-3.4 聊天关联查询与账单汇总不变 | Pass | 独立实测：既有 console/metering InProcess 回归全绿；同版回执：宿主 console ActualHTTP 冒烟 PASS |
| AC-4.1 真实供应商 `embedding-3` 调用 | **Not Run（按 AC-4.2 阻塞口径）** | 独立实测：`tests/realprovider` 无三项引用即 SKIP（跳过契约行为正确）；缺 `PROVIDER_BASE_URL`/`PROVIDER_TOKEN`/`PROVIDER_EMBEDDING_MODEL` + 宿主出网/监听许可；`real-provider-report.md` 保持 Not Run 口径 |
| AC-4.2 缺引用时明确标记阻塞并列出输入 | Pass | 同版复核：real-provider-report.md §1 逐项列出缺失输入与注入方式（env、不入库不入仓），核验程序已落仓就绪 |
| AC-4.3 受控结果不充当真实厂商通过 | Pass | 独立复核：报告与 implementation 全部受控结论均标注 `controlled_http_not_supplier`（宿主浏览器回执同口径）；未发现任何受控结果被表述为真实通过 |

## 3. 缺陷与发现

**无产品缺陷**（P0–P3 均无）。发现 1 条测试工程项：

- **F1（P3，非阻塞，测试工程/覆盖风险）**：固定回归选测将 go-relay 全量组"subsume"进 full-quick，但 `quick-go-test` 只跑 5 个冒烟用例——本候选 18 个新增测试、全量 relay 回归、浏览器迁移旅程、`cmd/model-relay` 测试未获任何宿主执行；`embeddings_test.go:243` skip 文案假设的宿主执行未发生。用户影响：无（所有可运行断言面已被研发沙箱+本节点沙箱独立复核全绿；共享传输环由宿主 chat ActualHTTP 冒烟同版覆盖）。建议（维护源渠道，Owner 裁决）：修正 `tests/verify` 的 subsumption 判定（quick-go-test ⊉ go-relay），或将新增 ActualHTTP 用例登记进 `QUICK_RELAY_TESTS`。

**AC-4 阻塞项（非缺陷）**：需用户提供已授权私有配置引用三项（env 注入，不入库不入仓）+ 宿主出网/监听许可后，无需改代码即可复验（`go test ./tests/realprovider -v`）。

## 4. 未验项清单（透明保留）

| # | 项 | 状态 | 缓解证据 |
|---|---|---|---|
| N1 | 8 个 embeddings ActualHTTP 变体（真实 TCP 双端监听） | 任何环境均未执行 | InProcess 等价断言全绿（QA+研发双沙箱独立复核）；共享传输环宿主 chat ActualHTTP 冒烟同版绿 |
| N2 | 浏览器迁移旅程（schema 5 控制台升级 UX） | 未执行 | InProcess 升级链 1→5/2→5/3→5/4→5 + 备份恢复 + 保存校验全绿（QA 独立复核）；宿主三视口 console 旅程同版绿；deployment-contract 实测比对 PASS |
| N3 | `TestCLIInstallationCommands`（CLI serve 全旅程） | 未执行（宿主未选、沙箱 bind 禁用） | deployment-contract 输出实测 PASS；schema 5 断言在 InProcess 链覆盖 |
| N4 | 宿主全量 `make verify` | 未执行（任务门槛为 `make verify-change`，已绿） | 沙箱可运行面 97 PASS 独立复核；架构审查 conformant |
| N5 | AC-4 真实供应商联调 | Not Run（阻塞口径，见 §3） | — |

## 5. 质量趋势与结论

- 相对上轮（架构审查处置前）：产品代码为行为等价重构，2 条审查发现闭合，聚焦面与全量 InProcess 失败面均无新增；本节点独立复核与研发基线逐项一致（97/50/9）。
- 自动化沉淀：18 个新增用例入既有 go-relay 分组 + realprovider fallback 组，可复用于后续候选。
- 剩余风险：N1–N3 属传输层/控制台 UX 面的宿主证据缺口，由选测 widening 造成（F1），不构成对本候选 AC 的反证。
- **判定：Go with known issues。** 强制 AC（AC-1～AC-3）全部有同版独立实测证据；AC-4 按任务材料口径保持未验并已如实报告。移交人工确认。
