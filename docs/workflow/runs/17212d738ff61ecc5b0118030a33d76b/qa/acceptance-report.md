# 需求 07 独立验收报告：读取上游模型列表并勾选导入渠道

> 日期：2026-12-02
> 仓库/分支：`big91987/model-relay` / `workflow/17212d738ff61ecc5b0118030a33d76b`
> 基线：main `64521eca144d3cadd4f9c0d07d1d09e81009ed6a`（schema 6）
> 候选内容：`working_tree_sha256=d26c62624654ad0e2e30b49519e79b554445fa9c1be21d0c44c1513ffc97e599`；架构审查快照 `20569dd6352d2fdb0395f7a2e942231b44f119d1`
> 部署制品与环境：项目固定增量回归的真实宿主监听环境（tests 执行 19）；QA 会话使用项目浏览器工具的受控回环上游、进程内生产 handler、临时 SQLite 与临时端口
> 验收模式：本需求全量验收（固定回归与架构审查复用同版回执；关键旅程与定向接口测试独立执行）
> 结论：**Go**（受控测试上游范围内）；真实供应商集成 **Blocked**（未提供真实凭据，不声称通过）

## 1. 结论摘要

需求 07 的正式产品入口已可用：平台管理员在「模型托管」页通过「从服务导入」读取服务端私有凭据对应的上游模型列表，勾选、改别名、选择能力类型后一次批量导入，逐项得到中文结果；失败读取零写入且可直接重试，重复导入收敛为跳过，导入不写任何租户/Key 授权。

固定增量回归（执行 19，原日志 1,024,075 字节、未截断）全部 6 个自动选组通过：core、go-relay（uncapped）、go-tests-browser、node-frontend（70/70）、node-react-components（91/91）、browser-console-quick（1280/1440/390 真实 Go 服务旅程全部 passed）。架构审查（执行 20）在最终候选上 `no_findings`，`baseline_findings=0`、`regressions=0`、`unresolved=0`，上一轮 `business_rule_ownership` 返工已闭环。

QA 独立复跑 1280/1440/390 真实服务旅程全部通过，独立执行 12 个定向 Go 验收用例（读取成功/五类失败零写入/重试、权限、去重与别名冲突、100 项重放、kind 写入与拒绝、授权表逐行不变）全部通过，并用真实 `ModelsPage` 组件验证了非平台成员看不到导入入口、平台管理员可见。未发现产品缺陷。仅剩一项低风险证据边界（快速连点仅静态复核客户端忙态，最终事实由服务端幂等覆盖）与真实供应商 Blocked 一并列明，不阻塞本需求验收。

## 2. 本轮覆盖

### 2.1 核心旅程（同一管理员、同一浏览器会话连续完成）

| Journey ID | AC | 起始状态 | UI 步骤（真实页面） | 预期与最终事实 | 结果 | 证据 |
| --- | --- | --- | --- | --- | --- | --- |
| J1 读取成功 | AC-1 | 平台管理员已登录；存在已启用且已配置凭据的受控服务 | 模型托管 →「从服务导入」→ 选服务/能力类型 →「读取模型列表」 | 展示 4 个远端模型 ID；响应与页面不含凭据；列表排序去重、可勾选 | Pass（UI-E2E） | `qa-browser-{1280,1440,390}.log`；`qa-model-import-panel-1280.png` |
| J2 批量导入 | AC-2/AC-11 | J1 后勾选 4 项、选 embeddings | 勾选/改别名 → 一次「导入所选模型」 | 3 项生成启用公共模型 + 单候选 + embeddings kind；1 项因非法默认别名由服务端逐项拒绝；结果逐项中文 | Pass（UI-E2E） | `qa-model-import-results-1280.png`、`qa-model-import-results-390.png` |
| J3 修正后重试 | AC-4/AC-9 | J2 失败项仍在结果中 | 把 `vendor/model:beta-1` 改为合法别名 → 重新勾选 → 导入 | 失败项导入成功；非法别名零写入 | Pass（UI-E2E） | `qa-browser-1280.log` 对应 journey 断言 |
| J4 重复导入 | AC-3/AC-8 | 同批已导入 | 再次勾选已导入模型并提交 | 返回 skipped 并显示「已通过别名 X 导入」，不产生重复路由 | Pass（UI-E2E） | `qa-browser-1280.log` |
| J5 读取失败与恢复 | AC-5 | 错误凭据服务 | 读取 → 中文 401 → 关闭面板 → 正式服务编辑修正凭据 → 重试 | 失败时中文「上游拒绝请求」、模型数不变、按钮可重试；修正后读取成功 | Pass（UI-E2E） | `qa-browser-1280.log` |
| J6 列表与显示一致性 | AC-2/AC-9/AC-11 | 导入完成 | 回读模型页 | 表格出现导入模型，「协议能力」按 kind 显示 Embeddings，而非 Chat Completions | Pass（UI-E2E） | `qa-after-model-protocol-1280.png` |
| J7 390px 可用性 | AC-9 | 390 视口 | 打开导入面板、搜索、勾选、查看结果 | 页面级无横向滚动；长模型名可在既有 `table-wrap` 内滚动查看；勾选与导入可用 | Pass（UI-E2E） | `qa-model-import-panel-390.png`、`qa-model-import-results-390.png`；390 旅程含全页无横向滚动断言 |

J1–J7 均由浏览器在同一真实 Go 服务会话内完成，未用 API/SQL/脚本替代任何用户步骤。受控夹具仅作为 J1 的上游数据来源，明确标注为测试上游（`provider=controlled_http_not_supplier`），不代表真实供应商。

### 2.2 验收矩阵（逐条 AC）

| ID | 验收要求 | 角色/范围 | 证据类型 | 结果 | 说明与证据位置 |
| --- | --- | --- | --- | --- | --- |
| AC-1 | 服务端私有凭据读取并展示可选项；无凭据泄漏；协议错误中文反馈 | 平台管理员 | QA 独立 API-E2E + UI-E2E + 同版回执复核 | Pass | 定向 Go：排序/去重/保留原样、响应无凭据、瞬态零写入；浏览器读取 4 项、错误凭据 401 中文。协议错由 Go 五类断言与 `upstream_protocol_error` 中文词典复核 |
| AC-2 | 批量勾选一次导入；每项启用模型 + 单候选 + 所选 kind | 平台管理员 | QA 独立 API-E2E + UI-E2E | Pass | Go 断言 enabled/revision/weighted/单候选/默认值/审计；浏览器 4 选 3 导入，模型 API 与列表 kind/别名一致 |
| AC-3 | 同服务同远端模型去重跳过并明示既有别名 | 平台管理员 | QA 独立 API-E2E + UI-E2E | Pass | Go 断言 `already_imported` + `existing_alias`、无第二条候选；浏览器重放 skip 文案 |
| AC-4 | 别名冲突不导入；既有模型与手动配置不变 | 平台管理员 | QA 独立 API-E2E + 同版回执复核 | Pass | Go 断言冲突项零写入、既有 revision/候选 priority/weight 不变；`editors.tsx` 未改，手动建模型旅程随固定回归通过 |
| AC-5 | 连接失败/401/403/超时/协议错误零写入、可区分、可重试 | 平台管理员 | QA 独立 API-E2E + UI-E2E | Pass | Go 逐类断言状态码/错误码/表行与服务行不变，超时 10.57s 且随后直接重试成功；浏览器错误凭据修复后重试成功 |
| AC-6 | 导入不写租户/Key 授权；未授权不可见不可调 | 平台管理员 → 租户/Key | QA 独立 API-E2E + 同版回执复核 | Pass | Go：两张授权表逐行快照不变；新租户 catalog 为空、`/v1/models` 为空；显式租户+Key 授权后才可见单个模型。能力错配沿用既有 `model_not_chat`/`model_not_embeddings` 用例（定向复跑通过） |
| AC-7 | 非平台管理员/未登录/缺 CSRF 被拒；入口对非管理员不可见 | 匿名 / 租户成员 / 管理员 | QA 独立 API-E2E + QA 独立组件测试 | Pass | Go：匿名 401 `unauthorized`、错误 CSRF 403 `invalid_csrf`、租户成员 403 `forbidden`。真实 `ModelsPage` 组件测试：`platform=false` 时无「从服务导入」，`platform=true` 时可见（临时验证文件运行后移除，候选摘要复算仍为 `d26c6262…`）；见 `qa-nonplatform-ui.log` |
| AC-8 | 重复提交与快速连点不产生重复记录；页面与服务端一致 | 平台管理员 | QA 独立 API-E2E + UI-E2E + Static Review | Pass | Go 100 项重放全部 skip、批内冲突/重复顺序正确；浏览器重复提交 skip；客户端 `busy` ref + `importing` 禁用为静态复核，最终事实由服务端幂等保证；见 §5 |
| AC-9 | 中文反馈、搜索/分页/计数、长名与 `._-`、1280/390 可用 | 平台管理员 | QA 独立组件测试 + UI-E2E + 截图 | Pass | 组件测试：30 项跨搜索保留选择、第 1/2 组计数、101 项禁用提交、服务端命名拒绝中文原因；浏览器含 100 字符长名与 `controlled.embedding_v2-alpha`；390 全页无横向滚动、表格内部滚动。见 §5 关于客户端命名规则归属 |
| AC-10 | 固定回归、扩测、既有断言不弱化、架构审查、独立 QA | 工程门禁 | 同版回执复核 + QA 独立实测 | Pass | 执行 19 六组全绿且日志未截断；自动选组覆盖全部改动；执行 20 `no_findings`；QA 独立三视口与定向 Go。未用手动整套 `make verify` 作为门槛 |
| AC-11 | 显式能力类型：chat 默认/embeddings/video；非法/不支持零写入；显示一致 | 平台管理员 | QA 独立 API-E2E + UI-E2E + 同版回执复核 | Pass | Go：三种 kind 落库与 API 回显、skip 不改型、schema 4 上 embeddings/video 400 `invalid_model_kind` 零写入、chat 走旧 INSERT；组件测试三种协议列；浏览器 embeddings 导入后协议列正确；网关错配既有用例复跑通过 |

### 2.3 变更范围与固定选组

改动为 `internal/relay/configuration.go`、`tests/browser/console.go`、`tests/browser/console.mjs`、`web/src/features/models.tsx`、`web/src/shared/error-codes.ts`，新增 `internal/relay/model_import_test.go`、`web/src/features/model-import.tsx`、`web/tests/model-import.test.tsx`。执行 19 自动选组为 core、go-relay、go-tests-browser、node-frontend、node-react-components、browser-console-quick，`outside_rules=[]`；无需改 `tests/change-rules.json`，无需扩大选组。

## 3. 缺陷及进展

| ID | 等级 | 用户能看到的问题 | 复现/证据 | 影响 | 当前状态 | 回归资产 |
| --- | --- | --- | --- | --- | --- | --- |
| — | — | 本轮未发现产品缺陷（P0–P3 均无） | — | — | — | — |
| H-1 | 测试设施（非产品） | 无用户可见影响；固定回归 1440 视频首帧旅程曾因列表读回时序取到旧任务行 | 执行 17 的唯一失败；研发定向延迟探针证明读回前首行仍为旧任务、详情按真实输入类型渲染；执行 18 以任务身份 `waitForFunction` + 行数断言修复 | 仅测试稳定性 | Closed（执行 19 三视口通过；QA 三视口独立通过） | `tests/browser/console.mjs` 身份就绪等待；原「首帧图生视频」与任务身份断言保留未弱化 |

## 4. 证据

- 固定回归：tests 执行 19，命令修订 49，`exit_code=0`，原日志 1,024,075 字节、未截断；摘要见 `docs/workflow/runs/17212d738ff61ecc5b0118030a33d76b/qa/evidence/qa-fixed-regression-summary.txt`。QA 用 `tests/evidence` 重算候选摘要为 `d26c6262…`，与回执一致。
- 架构审查：code_review 执行 20，命令修订 47，`exit_code=0`，候选 `20569dd…`，`architecture_model_status=no_findings`，`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`model_called=true`、`source_unchanged=true`。QA 逐字节比对审查快照与工作树（含 3 个新增文件）一致。
- QA 独立定向 Go：`qa/evidence/qa-targeted-go-tests.log`，两批共 12 个顶层用例及子用例全部 PASS（读取排序/瞬态、五类失败与 10.57s 超时、重试、权限、去重/别名冲突/部分失败、100 项重放、kind 写入/拒绝、授权表不变、并发读守卫）。
- QA 独立浏览器：`qa/evidence/qa-browser-1280.log`、`qa-browser-1440.log`、`qa-browser-390.log`，三视口均 `exit_code=0`、`BROWSER_CONSOLE … result=passed`。
- QA 独立入口可见性组件测试：`qa/evidence/qa-nonplatform-ui.log`，真实 `ModelsPage`，非平台成员隐藏、平台管理员显示，2/2 通过；临时测试文件已在运行后删除，候选摘要复算不变。
- QA 界面截图（本次会话）：`qa-after-model-protocol-1280.png`、`qa-model-import-panel-1280.png`、`qa-model-import-results-1280.png`、`qa-model-import-panel-390.png`、`qa-model-import-results-390.png`。
- 研发视觉证据核对：`development/evidence/before-model-protocol-1280.png`（基线 `64521ec`：无「从服务导入」、协议能力 Chat Completions）与 `after-model-protocol-1280.png`（候选：按钮出现、同数据显示 Embeddings）为同一 1280 浅色场景、同一搜索范围，基线/候选/场景相符；面板图显示 4 项勾选（含默认可提交的非法别名）与 embeddings；结果图为 3 成功 + 1 服务端中文原因。QA 独立截图与该描述一致，未发现图文不符。
- 真实供应商：**Blocked**。未提供真实上游凭据，本轮所有成功读取/导入证据来自明确标注的受控 HTTP 夹具，不作为真实供应商集成证据。

## 5. 未执行、Blocked 与证据边界

1. **真实供应商模型列表/401/超时/协议错误**：Blocked（无凭据）。受控夹具证据单列，未冒称真实集成通过。
2. **非平台管理员入口可见性**：已在真实 `ModelsPage` 组件上独立验证（非平台成员无按钮、平台管理员有按钮），服务端权限另由 Go 实测；未额外增加租户成员的整条浏览器 journey，但 AC-7 的入口隐藏行为已由组件层直接覆盖。
3. **快速连点导入按钮的客户端防重**：服务端幂等与重复提交落库事实已实测（100 项重放 skip、浏览器重复 skip）；客户端 `busy` ref/禁用状态为静态复核。即使客户端防护失效，服务端仍收敛为 skip，不产生重复模型/候选。
4. **AC-9 客户端命名规则归属**：本轮按架构审查意见改为服务端权威校验 + 逐项中文原因 + 改别名重试，客户端不再复述 `validAlias`/`validName`。验收采用服务端 `invalid_model`/`invalid_route_candidate` 结果与浏览器改别名重试证据，符合需求允许的交互形态。
5. **视频首帧旧竞态的人为延迟复现**：QA 未在会话内注入 2s 路由延迟复现原读回时序；以研发执行 18 的定向探针证据、当前确定性任务身份等待代码、以及 QA 三视口真实旅程全部通过共同确认。该问题属测试设施，不是产品 AC 失败。

## 6. 阶段边界

- 当前版本正确性：本需求 AC-1–AC-11 在受控上游与真实 Go 服务旅程范围内已覆盖并通过。
- 下一阶段/外部依赖：真实供应商集成需由用户提供受支持私有配置与凭据后另行取证；到期未提供则维持 Blocked。
- 未来能力：定时同步、自动发现目录变更、持续对账、多候选批量编排、价格/授权自动填充均不在本需求范围。

## 7. 环境恢复

- 浏览器旅程使用进程内生产 handler、临时 SQLite、临时端口与受控回环上游；每个视口独立初始化并随进程清理，未触碰用户已配置上游或数据。
- 定向 Go 测试使用 `t.TempDir()` 临时库与临时密钥，未写入共享环境；`GOCACHE` 使用临时目录。
- 验收后重算工作树摘要仍为 `d26c6262…`，`source_unchanged=true`；未修改候选源码。运行时截图/日志位于本任务文档目录与 gitignored `test-results/`。

## 8. 质量趋势

- 相对执行 17：关闭 1 个测试设施就绪竞态（H-1），无新增产品缺陷、无复发产品缺陷。
- 自动化沉淀：Go 新增 12 个读取/导入/权限/kind/授权用例；React 新增 6 个面板与协议列用例；真实服务旅程新增读取→失败→修正→导入→改别名→重放全链，并新增任务身份就绪等待。
- 剩余风险：真实供应商未验证（Blocked）；快速连点客户端防护为静态复核，最终事实由服务端幂等覆盖（§5）。总体质量较上一轮提高，强制门禁全绿且同版证据一致。

## 9. Go / No-Go

- 未关闭 P0/P1：无。
- 强制门禁：固定增量回归执行 19 全绿（未截断、真实监听）；架构审查执行 20 无发现；独立 QA 关键旅程与定向接口测试通过。
- 判定：**Go**（受控测试上游范围内的产品验收）；真实供应商集成 **Blocked**，不影响本需求在既有证据边界内通过，但不得对外表述为真实供应商集成已验证。
- 建议：交人工确认与后续合并/部署记录；获得真实凭据后补真实上游只读取证。
