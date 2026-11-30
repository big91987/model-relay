# 【产品功能】交付模型收藏与「仅看收藏」

用户此前无法在工作台模型列表中标记常用模型，每次都要在全量列表里反复查找。现在可以在「模型托管」列表逐行收藏/取消收藏模型，并用「仅看收藏」开关只看本人收藏的模型；刷新或重新登录后收藏保留，收藏严格按用户隔离且永不扩大可见范围。关联 Issue：#133（brief #81 第 10 项，接续 #132 同一候选的正式续交付）。

## 改动内容

- 持久化：数据库 schema 3→4 版本迁移（备份 + 事务），新增 `model_favorites(user_id, alias)` 表，收藏按用户 × 模型别名存储、与租户无关；旧 schema 1/2/3 数据目录可无损升级。
- 后端接口：新增控制台接口 `/admin/api/model-favorites`（GET/PUT/DELETE），遵循既有控制台 API 契约——会话 Cookie、写操作校验 Origin + `X-CSRF-Token`、`failure(...)` 错误格式、`storage_unavailable` 处理；写入幂等，服务端按用户持久化并与当前可见目录求交。
- 前端：工作台 models 页每行操作区新增收藏入口，列表级新增「仅看收藏」开关；过滤在传入 `table()` 之前完成，保证与搜索、25 项/组分页组合计数、翻页正确；空收藏提供明确空状态与返回途径；读取/保存失败提示可理解原因并支持重试，不伪装已保存；写入进行中禁用按钮防连点。收藏模块为独立工厂（`createWorkspaceFavorites`），依赖显式注入，未扩大 workspace.js 既有共享状态耦合。
- 边界（无变化项）：纯查看偏好，不改动 `/v1/models`、调用路由、计费、授权或任何上游行为；调用测试页、概览卡片等其他列表不新增收藏入口。
- 撤权语义：撤权、停用或删除后各视图不再显示无权模型；恢复授权后收藏仍有效并自动重现。

## 验证结果（同版证据）

被验版本锁定：主干基线 `08db89d2d23db811c3499f9a29e0e0e1381b2295`，候选 = 基线 + 收藏功能单提交 `26dc12618deffa020f9588405f3197c565d120dc`，工作区内容经逐文件 hash-object 核对 ≡ 受审候选 `499c799a1da5776a1836b42b8dc46fb454c19360`。固定阶段环境：go1.27.4、node v26.13.0、npm 11.20.0、playwright 1.59.1、Chromium 147.0.7727.15。

- 固定全量回归（make verify，测试范围：全量）：tests 执行 31 以 mode=reused 正式复用执行 28；已读取执行 28 原始完整日志（1.1 MB 未截断），GATE_END exit=0、source_unchanged=true。覆盖 go build / vet / format-check / frontend-test / go test 全量，以及真实服务浏览器：收藏迁移/幂等/隔离/重启、schema 1→4 升级链、console-real-go-ui 在 1280/1440/390 三档宽度全程（含收藏 inflight、过滤+搜索、刷新持久、双账号隔离、撤权/恢复、失败态与清理断言）、full-console 三宽、构建与部署契约。日志中 `TestHealthMethodsHTTP` 21 条 FAIL 为门禁自认的 expected historical red 夹具，非产品失败。
- 架构审查：code_review 执行 36 exit 0，regressions 0 / unresolved 0；5 条候选发现逐条判为 existing（主干存量，严重度 medium 同版不变），其中 frontend_features 判词明确收藏模块的注入模式是减少而非扩大耦合。上一轮 seq25 的 1 项归因问题经本轮正式复判消除。
- 主机浏览器复验：browser_recheck 执行 18（console-real-go-ui 1280 诊断）通过，作支持性证据。
- 独立 QA（执行 37）：Go。验收条件 1–9 全部 Pass，无缺陷；另在本机独立补验 `node --test tests/browser/workspace.test.mjs` 46/46（含 3 条收藏用例）、`go test -run TestModelFavorites` 4/4。报告与脱敏证据见 `docs/workflow/runs/8eee68b32bd723ddbb78d9b4eeda797a/qa/`。
- 人工确认：approval 执行 38，操作者核对同版全量回归、增量架构审查与独立 QA 结果后确认交付。
- 上游说明：浏览器证据使用受控 HTTP 上游（`controlled_http_not_supplier`），符合项目规则；本需求为纯查看偏好，真实供应商联调明确不在范围。

## 待确认事项

- 精确 PR 合入：由平台连接器执行，本 PR 的创建不代表已合入。
- 观察项（P3，不阻塞）：O-1 复用回执与原始回执的 fixed_test_input 指纹值因命令版本升级口径不同，已用内容 hash 链补偿核对，建议平台复用时引用原始指纹；O-2 「仅看收藏 + >25 项翻页」组合仅有单元层证据（受控夹具仅 2 模型），过滤在 table() 之前的不变量已证，既有分页机制由全量回归覆盖。
- 存量架构发现 5 项（主干已存在、本轮未加重）按既定口径留作后续独立需求。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
