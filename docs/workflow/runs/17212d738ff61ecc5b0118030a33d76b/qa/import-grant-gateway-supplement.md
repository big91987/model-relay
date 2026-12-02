# 需求 07 验收补证：导入模型的授权与网关实际调用（AC-6 / AC-11）

> 日期：2026-12-02
> 仓库/分支：`big91987/model-relay` / `workflow/17212d738ff61ecc5b0118030a33d76b`
> 基线：main `64521eca144d3cadd4f9c0d07d1d09e81009ed6a`（schema 6）
> 候选摘要：`working_tree_sha256=d26c62624654ad0e2e30b49519e79b554445fa9c1be21d0c44c1513ffc97e599`（补证前后一致，未改被审源码）
> 性质：独立 QA 的**补充证据**。不重复执行 19 固定回归、执行 20 架构复审、执行 21 独立验收已通过的门禁与旅程；原验收报告与原始截图/日志保持原字节。

## 1. 本轮只补一件事

原验收报告对 AC-6/AC-11 的授权与网关证据主要是：授权表逐行不变、`/v1/models` 为空、显式授权后可见，以及既有能力错配用例复跑；**没有一条独立回执把「通过正式导入得到 chat/embeddings/video → 未授权不可调 → 显式授权 → 正确端点实际调用到上游」串成同一条链**。本轮补齐该链，并记录错配调用与新导入 video 在两个生成端点被拒且无上游请求。

## 2. 方法与环境

- 临时 Go 验收探针 `TestQAImportGrantGatewayChain`，使用 `t.TempDir()` 临时库、临时密钥、进程内生产 handler（`Server.ServeHTTP`），受控上游是隔离的 `http.Handler`，不是产品默认、不是真实供应商。运行后探针文件已删除，工作树摘要复算仍为 `d26c6262…`。
- 本会话沙箱禁止本地 TCP 监听（`bind: operation not permitted`，EPERM），因此没有新建监听端口；请求仍是真实 HTTP 请求对象并走完整生产处理链（管理 API、鉴权、CSRF、授权求交、admission、转发、上游处理）。宿主真实监听回归沿用执行 19（固定增量回归，1280/1440/390 真实 Go 服务旅程全部通过），本轮不重复、不替代。
- 受控上游行为：`GET /v1/models` 返回 3 个远端模型；`POST /v1/chat/completions` 与 `POST /v1/embeddings` 各返回协议合法响应，并按路径与请求 `model` 计数；只接受该服务私有存储凭据 unseal 后的 Bearer，其他凭据即断言失败。
- 命令：`GOCACHE=<临时目录> go test -race -count=1 -v -timeout 300s -run '^TestQAImportGrantGatewayChain$' ./internal/relay`
- 原始回执：`qa/evidence/qa-import-grant-gateway.log`（exit 0，`--- PASS`，无截断）。

## 3. 补证链路与结果

| 步骤 | 操作（正式产品入口） | 观察结果 | 结果 |
| --- | --- | --- | --- |
| S1 正式读取 | 管理员对已启用、已配置私有凭据的受控服务调用 `POST /admin/api/upstreams/{id}/models` | 返回 `chat-remote / embed-remote / video-remote`；上游命中 1 次且使用服务私有存储凭据；响应无凭据 | Pass |
| S2 正式导入 | 分三批调用 `POST .../import-models`，`kind` 分别为 chat、embeddings、video | 三项均 `status=imported`；模型 API 的 `kind` 与所选一致、均为单候选 | Pass |
| S3 导入不写授权 | 读取 `tenant_model_grants`、`key_model_grants` 全表行 | 导入前 0 行、导入后 0 行 | Pass |
| S4 未授权租户/Key | 新建租户与未授权 Key；看租户 catalog、`/v1/models`，并调用两个生成端点 | catalog=0、`/v1/models`=0；chat 403 `model_forbidden`、embeddings 403 `model_forbidden`；上游 chat/embeddings 命中均为 0 | Pass |
| S5 显式授权 | 只用既有入口：`PUT models/{alias}/tenant-grants` ×3、`PATCH tenants/{t}/keys/{k}` 写入 3 个别名；另用既有价格入口为 chat/embeddings 配价格（导入按设计不填价格，手动建模型同样需要） | 授权后 `/v1/models` 恰为 `[imported-chat imported-embed imported-video]` | Pass |
| S6 正确端点实际调用 | chat 模型调 `/v1/chat/completions`；embeddings 模型调 `/v1/embeddings` | 均 200；上游分别实际收到 `model=chat-remote`、`model=embed-remote`，各命中 1 次 | Pass |
| S7 错配与 video 拒绝 | chat 模型调 embeddings、embeddings 模型调 chat、video 模型分别调两个端点 | 4 次均 400：`model_not_embeddings`、`model_not_chat`、`model_not_chat`、`model_not_embeddings`；上游命中数保持不变（1/1），意外路径 0 次；授权行逐行不变 | Pass |

日志对应行：`READ`、`IMPORT kind=…`、`IMPORT_GRANTS`、`UNAUTHORIZED`、`GRANTED`、`CALL chat`、`CALL embeddings`、`MISMATCH …`、`MISMATCH_NO_UPSTREAM`。

## 4. AC 结论（仅本轮补证部分）

| AC | 本轮补证覆盖 | 结论 |
| --- | --- | --- |
| AC-6 | 导入不写授权表；未授权租户/Key 不可见不可调且不触达上游；经既有入口显式授权后按既有语义可见可调；能力错配不产生/放宽授权 | Pass（受控上游范围） |
| AC-11 | 经正式导入得到 chat/embeddings/video；chat/embeddings 在对应端点实际调用成功；新导入 video 经两个生成端点均被既有能力错配拒绝且无上游请求；错配调用不改授权行 | Pass（受控上游范围） |

本轮未发现产品缺陷，未新增 P0–P3 产品问题；不改变原验收报告 `Go`（受控测试上游范围内）的结论。真实供应商集成仍为 **Blocked**（未提供真实凭据，不冒称通过）。

## 5. 非本次范围观察（不计缺陷、不要求本轮返工）

原 Go 用例 `TestUpstreamModelImportBatchLimitIdempotentReplayAndGrants` 读取租户 catalog 时断言的是 `catalog["data"].([]any)`，而当前 `replyCollection` 返回字段为 `items`/`total`；该断言带 comma-ok，实际为空断言。原报告“catalog 为空”的结论另有 `/v1/models` 为空与浏览器旅程支撑；本轮探针改用 `items`+`total` 直接核验为 0。属测试工程观察，不影响产品行为与本次结论，建议后续单独硬化用例时可一并修正。

## 6. 原证据保留与完整性

本轮未改写原验收报告、摘要、浏览器日志或截图。补证前后候选摘要一致：

- 现有文件摘要（补证后复算，未参与本轮写入）：
  - `qa/acceptance-report.md` `9ed15c19a2c2b008afdb8bd2e403ca3e02e30d91de56bcf9b12965ecfcf8b7fe`
  - `qa/evidence/qa-after-model-protocol-1280.png` `5d4dbbe267584352307510ce30a1893d742b0a5ef9d1a95bc83575d1fee5f08c`
  - `qa/evidence/qa-model-import-panel-1280.png` `810bcd7796650df4f93b6da534d2f78182bb30b23076356aa4f61dddf63cd994`
  - `qa/evidence/qa-model-import-panel-390.png` `3d0a7f501043713b4427c3ca1aa0fdb051d2e59dcdee017203cb667bdbf2dfd9`
  - `qa/evidence/qa-model-import-results-1280.png` `bb2e01326fa3de3fb58dc32904cb254283d5a42ab11e7fdd04a1d6a979fa4916`
  - `qa/evidence/qa-model-import-results-390.png` `cd66fdc3c856bc455311f3035101160986e89f2c3f1149b57e0d2348e01b97d1`
  - `qa/evidence/qa-browser-1280.log` `8c757f826392c30c45511e86a564c4430b626e44853052d3a1263e3dac37fe37`
- 候选 `working_tree_sha256` 补证前后均为 `d26c62624654ad0e2e30b49519e79b554445fa9c1be21d0c44c1513ffc97e599`；临时探针已移除，未提交任何测试夹具或凭据。

## 7. 边界

- 本轮为受控上游的进程内生产 handler 证据；不声称真实供应商集成、也不替代执行 19 的宿主监听回归。
- 临时夹具用后移除；运行期临时库与密钥在 `t.TempDir()` 内，随进程清理，未触碰用户配置或数据。

## 8. 结论

AC-6 / AC-11 的“正式导入 → 未授权不可调且不触达上游 → 既有入口授权 → 正确端点实际调用 → 错配与 video 被拒且零上游请求”链已在受控上游范围内独立验证通过。原 `Go` 结论与原始证据保持不变，交人工确认与后续合并/部署记录。
