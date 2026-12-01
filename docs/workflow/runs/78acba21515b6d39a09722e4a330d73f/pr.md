# 【产品功能】控制台支持 MiniMax 文生视频与首帧图生视频

此前管理控制台只有 chat/embeddings 能力，无法发起视频生成。本次交付后，管理员与租户成员可以在控制台发起 MiniMax 文生视频或首帧图生视频任务：提交后回到任务列表查看排队/处理进度，完成后直接预览与下载；刷新页面或重启服务都能查回原任务并继续推进，同一次操作重复提交不会重复创建厂商任务或重复计费；费用无法核验时一律如实显示「未知」。

Closes #153

- 分支 `workflow/78acba21515b6d39a09722e4a330d73f`，基线 main `7a07045781d0452a6b8311f4a88ee51f14b44e3a`（批次 #81 第 05 项，承接 #86）。
- 任务产物：[需求](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/requirements.md) ｜ [设计](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/design.md) ｜ [实现记录](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/implementation.md) ｜ [QA 验收报告](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/qa/qa-report.md)。

## 改了什么

### 后端（Go）

**视频任务实体与存储（schema 5 → 6）**
- 新增 `video_tasks`/`video_images` 表与局部索引（`internal/relay/video_schema.go`）。升级走 SQLite 官方十二步表重建（重建期关外键、提交后恢复并 `foreign_key_check`、逐表计数守恒）；迁移链 1/2/3/4/5→6 全部带数据守恒测试，先备份、失败保留源数据；新安装直接初始化 schema 6，`serve` 不自动建库。
- 部署契约同步：`init_schema:6, serve_schemas:[6], upgrade_from:[1..5], backup/restore:[1..6]`；存储版本白名单、backup/restore、healthz `storage_schema` 均到 6。
- `internal/relay/video_store.go` 是视频表全部 SQL 语句的唯一归属层（源码契约测试钉住）；服务在任务进行中重启时 `recoverVideoTasks` 把中断的 creating 任务如实标为 `create_unknown`，界面给出安全读回路径，不重复创建厂商任务。

**MiniMax v2 适配器**
- `internal/relay/video_provider.go`：创建 `POST {base}/video_generation`（`content[]`，首帧以 base64 Data URL 携带 `role: first_frame`）、查询 `GET {base}/query/video_generation/{task_id}`（`content.url`、`usage.total_seconds`、`error.code`）、成品下载。错误码映射：1026/1027→内容拒绝、1008→余额不足、1004→上游鉴权、1002/429→限流、2013→参数无效，其余 provider_error；「任务超出可查询窗口」为类型化哨兵。协议契约以 MiniMax 公开官方文档核对（video-generation 指南、v2 create/query），实际账号权限不在本期验证范围（见「说明与限制」）。

**管理 API 与业务规则**
- `internal/relay/video_api.go`：提交/列表/详情/产物/上传五条管理路由，沿用控制台会话鉴权；`console_operations` 指纹幂等（同一次操作的双击、网络重试、安全读回至多对应一个厂商任务，受控断言创建调用计数为 1）。冻结限值：提示词 ≤7000 字符、时长 4–15 秒、分辨率/画幅枚举、首帧图片 ≤30MiB、单边 256–5760px、宽高比 0.4–2.5；本地与服务端双重校验，字段级中文错误不触达供应商。
- 租户复核 `scopedRole`：他租户任务与产物一律 404、未登录 401、字节不泄漏；产物仅在 `artifact_state=ready` 且授权通过后返回；API 投影不含任何厂商下载链接（预览走服务端授权后的本地 blob，链接过期由服务端重新获取）；下载文件名 `<模型别名>-<任务短id>.mp4`。
- `internal/relay/video_policy.go`：视频业务规则唯一归属（冻结限值、输入校验、每 kind 能力元数据、schema 门槛）。厂商创建调用与请求取消解耦（`context.WithoutCancel`）：客户端断连不再把在途提交误标 `create_unknown`，任务落真实厂商结论、刷新可查回。

**轮询 worker（进程内单 goroutine）**
- `internal/relay/video_worker.go`：10 秒节拍（官方建议；仅受控夹具可加速）推进 queued/running 任务并重试在途产物下载；轮询失败只记 `last_poll_error` 并保持最后已知状态；超出供应商查询窗口标 `query_expired` 并停轮；成功即在同事务下载成品入 SQLite BLOB 并记录 sha256。
- 停机收尾契约「先 cancel 再 Wait 再关库」由 CLI 源码契约测试与运行时用例双面钉住（修复了开发期发现的 worker 无退出信号挂起缺陷）。

**能力域与相邻行为**
- 模型 kind 域新增 `video`（schema≥6 门）：video 别名经 `/v1/chat/completions`、`/v1/embeddings` 被显式拒绝（能力错配码，不触达上游、不留成功记录）；目录对 video 模型投影 `protocol=minimax.video.v2`、`stream=false`、无 token 计量单位；Playground 可选列表仍只含 chat 模型；未配置视频模型时视频页如实显示待配置空态，不注入演示任务。
- 账单/计量管道零改动：视频任务不产生任何 token 计量或费用条目。

### 管理控制台（React）

- 新增第十一页「视频任务」（`web/src/features/videos.tsx`）：
  - 提交表单：仅列本租户已获准且启用的 video 模型、字符计数、生成参数留空=随厂商默认、首帧上传与摘要（image_id/尺寸/字节）、同内容重放复用同一操作标识、忙锁防双击。
  - 任务列表：新→旧、状态与最近时间、输入类型（文生/首帧）可区分、费用恒「未知」、供应商实报用量秒数、非终态 10 秒轮询且卸载清理。
  - 详情抽屉：厂商任务 ID、失败中文原因+纠正方向（改提示词/换图重提、联系运营者、检查上游凭据、稍后重试）、超窗与轮询失败如实标注、`create_unknown` 安全读回指引、`<video>` 本地 blob 预览与下载、可从失败任务回填后纠正重提（新操作标识）。
- 模型编辑器能力类型下拉（chat/embeddings/video，默认 chat）；21 个新错误码中文词条；`ApiClient.upload`（FormData）原语；390px 移动布局随既有工作台约定。

### 测试与验证入口

- Go：`internal/relay/video_test.go` 13 个 `TestVideo*` 用例（幂等与防重复、租户隔离正/反、刷新与重启守恒、失败映射与轮询语义、产物权限、schema 迁移链、worker 生命周期与停机、断连生存、存储归属契约等）。
- 组件：`web/tests/videos.test.tsx` 11 用例（目录过滤/空态/目录失败重试、本地校验不触网、幂等键与重放、费用未知不伪造 0、超窗/create_unknown 标注、轮询注册与卸载清理等）。
- 受控浏览器旅程（`tests/browser/console.mjs`，1280/1440/390 每视口）：建 video 模型+授权→空态→文生提交→同操作重放（厂商创建计数==1）→费用未知→成功→详情（厂商任务 ID）→预览 blob→下载字节 sha256 断言→首帧上传（320×300 PNG）→输入类型可区分→非法图片（100×100）拒绝且不触厂商→失败映射（敏感内容→中文原因+纠正方向）→按任务回填（授权 GET 回执断言）→纠正重提→刷新查回 4 行。既有十页断言全部保留未弱化（all-pages 更新为十一页）。
- 测试夹具上游（`tests/browser/console.go`）为隔离、显式标注的 MiniMax v2 协议测试面（创建计数、确定性状态序列 queued→running→succeeded、422(1026) 拒绝、超窗、固定字节产物），并修复了 harness 的 worker 收尾缺陷（stop 先 cancel 再 Wait 再关库）；新增 `TestVideoFixtureResetsBetweenWidths` 防计数跨视口泄漏。
- 真实供应商入口：`tests/realprovider` `TestRealProviderVideo`——env 注入凭据后两种模式各一次真实生成并出脱敏报告；当前无凭据 → SKIP + Blocked 报告（AC-12.2 口径）。
- 验证器维护（维护授权，`tests/verify` + `tests/change-rules.json` + `tests/README.md`）：针对同一候选连续两轮在 go-relay 组 600 秒预算整点被取消（cancelled=true、无任何断言失败）的问题，将该组改为 uncapped（`budget_ms=0`）并加 `-v -timeout=0`，新增 `PROGRESS` 心跳，change 模式去除整门 25 分钟墙钟。原选测范围、全部 Go race 与浏览器断言、两轮失败证据均保留；新增 uncapped/心跳/显式取消/长组后后续组仍执行的持久回归。
- 工程文档：`docs/engineering/console-architecture.md`（十一页路由、视频 API 面）、`docs/engineering/sqlite-lifecycle.md`（schema 6 契约）；新锁定依赖 `golang.org/x/image v0.33.0`（上传图片魔数嗅探）。
- 开发过程中发现并修复 7 项真实缺陷（harness worker 收尾挂起、5→6 升级重跑 ALTER、models 表重建顺序、视频表单布局、纠正回填缺详情、视口计数泄漏、迁移契约场景钉 5），每项均有变异校验与持久回归，详见[实现记录](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/implementation.md) §4/§7。

## 改动前后

以下截图均为研发交付、独立 QA 逐项核对（场景/候选/视口一致）的脱敏实拍。

- **版本**：改动前=main `7a07045` 原始前端（平台浏览器工具实拍）；改动后=本候选（与固定回归同版，源码树哈希 `80a80d1a…`，files=233）。
- **视口**：1280/1440 桌面、390 移动。
- **主题**：默认浅色（未切换主题）。
- **测试数据**：隔离受控 MiniMax v2 协议上游（显式 `controlled_http_not_supplier`，非真实供应商）+ 确定性旅程数据（文生成功任务实报用量 6 秒、首帧 320×300 PNG、非法图片 100×100、收尾列表共 4 行任务）；所有截图凭据均为掩码，无真实用户数据。
- **复现**：`go run ./tests/browser -quick -console-width=<1280|1440|390>`（截图落 `test-results/`）。

**控制台导航（十页 → 十一页，新增「视频任务」入口）**

| 场景 | 改动前（main 7a07045） | 改动后（本候选） |
|---|---|---|
| 桌面 1280 | ![改动前：控制台 1280，十页导航](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/before-console-1280.png?raw=true) | ![改动后：控制台 1280，十一页导航](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/after-console-1280.png?raw=true) |
| 移动 390 | ![改动前：控制台 390，十页导航](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/before-console-390.png?raw=true) | ![改动后：控制台 390，十一页导航](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/after-console-390.png?raw=true) |

**视频任务页旅程（main 无此页；同一旅程数据，三视口）**

| 场景 | 1280 | 1440 | 390 |
|---|---|---|---|
| 提交后列表：排队/失败/成功并存、输入类型可区分、费用恒「未知」 | ![提交后列表 1280](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/after-videos-queued-1280.png?raw=true) | ![提交后列表 1440](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/after-videos-queued-1440.png?raw=true) | ![提交后列表 390](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/after-videos-queued-390.png?raw=true) |
| 首帧上传后表单摘要（image_id、320×300、字节数） | ![首帧表单 1280](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/after-videos-first-frame-form-1280.png?raw=true) | ![首帧表单 1440](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/after-videos-first-frame-form-1440.png?raw=true) | ![首帧表单 390](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/after-videos-first-frame-form-390.png?raw=true) |
| 刷新查回后任务全量（4 行） | ![刷新查回 1280](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/after-videos-1280.png?raw=true) | ![刷新查回 1440](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/after-videos-1440.png?raw=true) | ![刷新查回 390](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/development/evidence/after-videos-390.png?raw=true) |

## 如何验证

### 复现步骤

```bash
# 1) 固定增量回归（项目验证入口；基线 main 7a07045）
make verify-change

# 2) Relay 包全量 race（与 go-relay 组同命令，uncapped）
go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4

# 3) 浏览器 harness Go 测试
go test -race -count=1 ./tests/browser

# 4) 三视口受控浏览器旅程（截图落 test-results/）
go run ./tests/browser -quick -console-width=1280
go run ./tests/browser -quick -console-width=1440
go run ./tests/browser -quick -console-width=390

# 5) 真实供应商核验（仅当持有获授权凭据时；当前无凭据 → SKIP + Blocked 报告）
PROVIDER_VIDEO_BASE_URL=<…> PROVIDER_VIDEO_TOKEN=<…> \
PROVIDER_VIDEO_T2V_MODEL=<…> PROVIDER_VIDEO_I2V_MODEL=<…> \
  go test ./tests/realprovider -run TestRealProviderVideo
```

### 实际执行结果

**固定增量回归**（项目入口 `make verify-change`，回执 `20261201T224119Z-53304254`，基线 `7a07045`）：GATE_END exit=0、cancelled=false、failed_commands=0，三组全绿；本地复算源码树哈希 `80a80d1a…` 与回执 source_before/after 完全一致。[verify.log 完整副本（1.0 MiB，sha256 `9c4033c6…`）](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/qa/evidence/verify-change-receipt-20261201T224119Z.log)

- **full-quick**（`make verify-quick-gates`）：199.011 秒——node 组件测试 70/70（17 个文件，含 videos 11 用例）、错误码词典校验（含全部新视频错误码）、browser-quick 一进程三视口（1280→1440→390）真实 Go 服务全旅程 passed（coverage：eleven-pages + 视频文生/首帧提交、幂等、成功预览下载、失败纠正、刷新查回）。
- **go-relay**：uncapped（COMMAND_START `budget_ms=0 uncapped=true`）+ `-v -timeout=0`，17 条 PROGRESS 心跳；538 条 RUN 记录对应 183 个顶层用例——182 通过、1 个已知 ClockRecoveryWorker 顶层跳过、0 失败（子用例证据在 -v 流中分开计数）；包结果 `ok 520.293s`，13 个 `TestVideo*` 用例全部 PASS。uncapped 修复后长组完成后 go-tests-browser 仍真实执行并绿（`GATE_START timeout_ms=0` 留痕）——此前两轮 600 秒取消路径按维护裁定解决。
- **go-tests-browser**：`ok 15.421s`（阶段 18.4s），含 `TestVideoFixtureResetsBetweenWidths` 与 migration `production_cli` schema 2→6 契约。

**架构审查**（增量复审，与回归同一候选、source_unchanged）：exit 0；`no_findings`；regressions=0、advisories=0、baseline_findings=0；24 条产品差异路径。返工期两轮共 8 条 findings 已逐项修复并附变异校验（实现记录 §8/§9）。

**独立 QA**（[验收报告](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/qa/qa-report.md)）：

1. 同版核对：本地复算树哈希与回归回执一致；架构审查本地报告与回执一致。
2. 独立实测：`go test -race -count=1 ./tests/verify` ok 43.190s；13 个 `TestVideo*` -race 全 PASS（18.052s）；平台浏览器工具独立单次三视口全旅程 passed、66.3s 正常退出——worker 收尾「先 cancel 再 Wait 再关库」修复实测复验成立（[结论](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/qa/evidence/browser-independent-run.log)）。
3. 安全边界源码抽查：产物端点授权序 principal→任务行→scopedRole→artifact_state=ready 才出字节；API 投影无厂商链接；schema<6 全端点 410 门。
4. 截图与候选/场景/视口逐项核对一致（十页→十一页、首帧上传摘要、输入类型区分、费用恒「未知」+用量 6 秒）；旅程严格断言未弱化（video_creates 1/2/4、下载 sha256 重算、all-pages 十一页）。
5. `TestRealProviderVideo` 实测 SKIP + [Blocked 报告](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/qa/evidence/real-provider-video-blocked.md)落盘。

**逐条验收**：AC-1～AC-11 全部通过（[QA 报告 §4](https://github.com/big91987/model-relay/blob/workflow/78acba21515b6d39a09722e4a330d73f/docs/workflow/runs/78acba21515b6d39a09722e4a330d73f/qa/qa-report.md) 逐条标注独立实测/回执复核）；AC-10.3 按用户更正口径以固定增量入口 `make verify-change` + 项目选测规则执行（需求文档已正式记录），全部原用例与严格断言保留；AC-12 按 AC-12.2 显式 Blocked。人工发布核对已确认交付，并校正两个统计口径（full-quick 199.011 秒；go-relay 183 个顶层用例而非 583）——本说明全部按校正口径引用。

## 说明与限制

1. **真实供应商未验证（AC-12.1，Blocked）**：本轮无获授权视频凭据，未对真实 MiniMax 账号做任何调用。执行入口已就绪：注入 `PROVIDER_VIDEO_BASE_URL/TOKEN/T2V_MODEL/I2V_MODEL` 后运行同一用例即可补验两种模式并出脱敏报告。受控旅程证据全程显式标注 `controlled_http_not_supplier`，未回填真实结论。
2. **migration-console.mjs 端到端迁移旅程本候选未执行**（不在固定增量选测分组）：补偿证据为 CLI 真实二进制升级 2→6 契约（Open + 行校验）在 go-tests-browser 组绿、healthz `storage_schema` 为 `Store.Schema` 直接投影；建议维护方下次 `make browser` 全阶段运行时自然覆盖。
3. **已知限制**：视频预览无 HTTP Range 支持（Chromium 旅程验证通过，Safari 拖动播放可能受限）；「任务不可查」超窗错误码以受控契约码实现，真实账号行为待 AC-12 补验确认。
4. **费用口径**：列表与详情费用恒显「未知」（不以 0 或估算冒充），供应商实报用量（秒）如实展示（旅程任务 6 秒）；不新增计费类别，现有账单/计量回归全绿。
5. **go-relay 两轮 600 秒取消已按维护裁定解决**：取证确认属高负载窗口下固定预算切断（两轮均 cancelled=true 且无任何断言失败；本地 `-v` 实录 355.7 秒稳态推进、无单点停顿，其中 51 个失败均为沙箱禁 bind 的既知环境限制，宿主路径由固定回归覆盖），非测试挂起；uncapped 修复后首次宿主全绿。两轮原始失败证据保留于实现记录 §10 与 `development/evidence/`。
6. **候选卫生**：工作区根目录无构建产物（旧候选曾误收的 16 MB `browser` 二进制已清理）；本地临时构建统一使用 `$TMPDIR` 缓存。
