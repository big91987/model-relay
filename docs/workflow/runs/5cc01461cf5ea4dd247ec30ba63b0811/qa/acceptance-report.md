# Issue #142 独立验收报告：控制台浅色 / 深色 / 跟随系统主题

> 日期：2026-12-02（执行 17）
> 仓库/分支：`big91987/model-relay` @ `workflow/5cc01461cf5ea4dd247ec30ba63b0811`
> 基线：main `56cb2f23f69f4255138275aeffb18dcf01c347a8`；候选工作树 `working_tree_sha256=fb11221615c9db26ba0b0a7f96e95d7d4adb3c4247bf9a3d593786d0ee74b96b`（files=240，HEAD 相同，改动未提交）
> 环境：真实 Go 服务（in-process production handler）、临时 SQLite、受控 loopback 测试上游；Chromium 147 / Playwright 1.59.1 / Node 26.13.0 / Go 1.27.4
> 验收模式：本次候选独立验收（复用同版固定增量回归与架构审查回执，独立补验关键用户旅程、对比度与证据缺口）
> 结论：**Go**

## 1. 结论摘要

三种模式（浅色 / 深色 / 跟随系统）在登录页、邀请页与登录后工作台均可切换并即时生效，显式选择只写 `model-relay.theme=light|dark|system`，刷新与同源新标签保持；系统主题变化仅在跟随模式生效，固定模式隔离。首帧脚本在 module 入口与 React 挂载前完成根属性与 `color-scheme`，四种组合实测无错误主题闪回。登录、业务页面、表格、弹窗、视频播放器、代码与错误状态在深色下无白底残留，焦点可见，390px 入口可用且无新增横向溢出。独立对比度计算覆盖浅/深两套 token 全部达标，并用运行期深色样本反向校验了计算方法。未发现 P0–P3 缺陷；两处证据边界（浏览器进程级重启、原生视频控件内部像素）已在下文明确，不影响验收结论。

## 2. 被验版本与同版证据

| 项目 | 值 |
|---|---|
| 候选指纹 | `fb112216…`（QA 在写文档前独立计算；写文档后复跑一致） |
| 固定增量回归 | tests 执行 15，`make verify-change` exit 0，base `56cb2f2`，source/candidate unchanged，`full-quick` + `go-relay` 全部通过（见 `qa/evidence/fixed-test-receipt.md`） |
| 架构审查 | code_review 执行 16，exit 0，candidate `ff2387bb…`，`architecture_model_status=no_findings`，baseline findings 0，archcheck exit 0，source unchanged；执行 13 的 4 条模型发现已由执行 14 关闭（见 `qa/evidence/architecture-review-receipt.md`） |
| 变更范围 | 20 个已跟踪文件（含 1 个 Go 测试文件与 2 个工程文档）+ 7 个新增前端/测试文件；无 Go 生产代码、无 API/schema/权限/日志变更 |

## 3. 验收矩阵

结果类型：`UI-E2E` 为真实 Go 服务浏览器旅程；`Contract` 为组件/构建/Go 资产契约；`Static` 为代码或 token 核对；`Calc` 为 QA 独立计算。

| AC | 验收点 | 证据 | 类型 | 结果 |
|---|---|---|---|---|
| AC-1.1 | 登录/邀请/登录后均有主题入口；恰三选项；可访问名称、键盘可操作、选中态可识别 | 三视口 `console-theme`：登录页恰 1 个「主题」radiogroup、三个 radio；主旅程 header 与邀请页各恰 1 个；`theme.test.tsx` 三 radio/键盘/checked | UI-E2E + Contract | Pass |
| AC-1.2 | 无保存值默认跟随系统（OS 浅→浅，深→深） | 全新 context colorScheme=light→light/system、dark→dark/system；首帧 `system_os_*` | UI-E2E | Pass |
| AC-1.3 | 选择后即时切换、选中态同步 | 选深色后立即断言 `data-theme=dark`、`data-theme-mode=dark`、`color-scheme=dark`、radio checked、存储 `dark` | UI-E2E | Pass |
| AC-1.4 | 缺失/损坏/不可识别值回退 system 且不崩溃 | 预置 `sepia`：回退 light/system、页面正常、值未被回写、无 pageerror | UI-E2E | Pass |
| AC-2.1 | 刷新/关闭重开/重启浏览器保持（同一配置） | 刷新后保持深色；同 context 新标签继承深色；全新 context 无值回默认。浏览器进程级重启未单独执行（见 §5） | UI-E2E | Pass |
| AC-2.2 | 登录、退出、路由、弹窗、播放不重置；同源新标签继承 | 主旅程登录→十一页→退出后登录页仍有主题入口；同源新标签继承保存模式；壳层 Provider 位于 App 之上且无重置路径（静态） | UI-E2E + Static | Pass |
| AC-2.3 | 存储不可用/写入失败时本会话生效、下次默认、不崩溃 | 重写 `Storage.prototype` 抛错：选深色即时生效，刷新回 system，无 pageerror；单测注入失败 storage | UI-E2E + Contract | Pass |
| AC-2.4 | 清除站点数据回到默认 | 旅程结束移除键并回 system；单测无值=system | UI-E2E + Contract | Pass |
| AC-3.1 | 跟随模式下系统切换即时生效 | `emulateMedia` 切浅/深，无需刷新即更新根属性 | UI-E2E | Pass |
| AC-3.2 | 固定模式隔离系统变化 | 选定深色后切换系统主题，界面保持 dark；存储 `dark` 首帧在 OS 浅色下仍 dark | UI-E2E | Pass |
| AC-3.3 | 保存模式枚举而非解析色 | 存储值始终为 `light|dark|system`；首帧 `stored_dark/dark`、`stored_light/light` | UI-E2E | Pass |
| AC-3.4 | 离开跟随后不再受系统变化影响、监听清理 | 浏览器固定模式隔离；单测断言监听移除与迟到事件被拒 | UI-E2E + Contract | Pass |
| AC-4.1 | 登录/邀请/加载态两主题可读 | 登录页与邀请页两主题旅程；加载态由壳层渲染同一 picker；登录错误复用全局 `.error` token | UI-E2E + Static | Pass |
| AC-4.2 | 十一业务页、页头、卡片、指标、徽标、空态、侧栏、header 两主题一致 | 主旅程十一页浅色全通过；深色在表格/弹窗/Playground/视频页实跑；全部表面经共享 token | UI-E2E + Static | Pass |
| AC-4.3 | 表格深色无浅色残留、滚动与键盘行为不变 | 深色采样 table-wrap 背景 `rgb(23,29,39)`、表头 8.11、单元格 13.09；390 仍横向滚动 | UI-E2E | Pass |
| AC-4.4 | 弹窗/抽屉/遮罩/表单两主题一致，焦点与滚动锁不变 | 深色 dialog 背景 `rgb(23,29,39)`、遮罩 `rgba(0,0,0,.6)`、标题/标签 13.09；焦点 `solid rgb(156,192,255)`；截图 1280/390 | UI-E2E | Pass |
| AC-4.5 | 视频播放器深色无白底/不可读控件 | 深色详情与播放器 `color-scheme:dark`、容器深色、截图；原生控件像素由 Chromium 决定（见 §5） | UI-E2E + Static | Pass |
| AC-4.6 | `<pre>`/对话/技术值/等宽值两主题一致 | 深色 Playground `pre` 13.89、代码块背景 `rgb(17,23,34)`；截图 | UI-E2E | Pass |
| AC-4.7 | 错误、notice、字段错误、空态、徽标语义清楚 | 深色错误块 8.88、notice/badge token 计算达标；截图确认错误语义未丢失 | UI-E2E + Calc | Pass |
| AC-4.8 | 原生控件与滚动条跟随主题 | 根 `color-scheme` 与 `accent-color`；深色 input/select/textarea/checkbox/滚动条截图；`--border-control` 3.13 | UI-E2E + Calc | Pass |
| AC-4.9 | 无页面内联主题色/页面级覆盖 | `app.css` 全量 `var(...)`；features/app 无十六进制内联色；无页面级主题分支 | Static | Pass |
| AC-5.1 | 冷加载固定模式首帧正确（深存/OS 浅、浅存/OS 深） | module 入口被路由挂起时采样：根属性与 `color-scheme` 已就绪、`#root` 子节点 0；随后放行仍正确 | UI-E2E | Pass |
| AC-5.2 | 冷加载跟随模式首帧正确（OS 深/浅） | 同上，`system_os_dark` / `system_os_light` 两组合 | UI-E2E | Pass |
| AC-5.3 | SPA 内不闪回 | 主题只由根属性表达，刷新/路由/登录退出无重置路径；刷新与首帧组合实测 | UI-E2E + Static | Pass |
| AC-5.4 | 初始化先于绘制，采样时点可记录 | 采样时点=`goto waitUntil:commit`、首帧脚本已执行、module entry 被挂起、`#root` 为空；证据含 observed 与 `sampled_at` | UI-E2E | Pass |
| AC-6.1 | 两主题文本对比度达标 | QA 独立计算 40 组：浅色最低正文 4.77、深色最低正文 8.11；运行期深色采样被同一算法精确复现 | Calc + UI-E2E | Pass |
| AC-6.2 | 键盘可达、焦点可见 | 单测键盘单选；深色焦点 `solid rgb(156,192,255)`（对背景 10.02，对表面 9.18）；既有浅色焦点断言通过 | UI-E2E + Contract + Calc | Pass |
| AC-6.3 | 非文本对比与状态可辨 | 控件边界 3.49（浅）/3.13（深）；强调色 5.54/3.05；选中态 radio + 背景 + 字重 | Calc + UI-E2E | Pass |
| AC-6.4 | 390px 入口可用、三模式可切、无溢出；1280/1440 无回归 | 390 主题旅程三模式可点、`scrollWidth<=innerWidth`、弹窗 355px 在视口内；三视口全部通过 | UI-E2E | Pass |
| AC-6.5 | 当前模式不只靠颜色 | 三个文本标签 + 原生 checked + `.selected` 背景/字重 | UI-E2E + Contract | Pass |
| AC-7.1 | 浅色精确颜色/焦点/布局断言继续通过 | 固定回归与 QA 三视口运行中既有 `console.mjs` 断言全部通过；6 项 AA 调整均有设计记录且不在既有精确断言覆盖内 | UI-E2E | Pass |
| AC-7.2 | 业务回归不弱化 | `console-real-go-ui` 三视口通过（认证、租户、Key、秘密清理、Playground、视频、表格、弹窗）；`go test -race ./internal/relay` 通过 | UI-E2E + Contract | Pass |
| AC-7.3 | 无服务端变更 | 唯一 Go 改动是 `internal/relay/console_assets_test.go`；无 API/schema/权限/日志字段 | Static | Pass |
| AC-7.4 | 证据边界标注 | 全部旅程 `provider=controlled_http_not_supplier`；报告不表述为真实厂商结果 | UI-E2E | Pass |
| AC-8.1 | 单一主题源、根级表达、组件不自行判断 system | `data-theme`/`data-theme-mode`/`color-scheme` 仅根级；规则唯一实现 `shared/theme.ts`；组件只渲染 mode/onChange | Static + Contract | Pass |
| AC-8.2 | 新增页面用共享 token/primitives 自动适配 | token + 既有 primitives 规则已文档化；features 无主题代码；架构审查无发现 | Static + Review | Pass |
| AC-8.3 | 契约文档化 | `docs/engineering/console-architecture.md` §8 记录根属性、存储键、首帧生成、token 类别、新增页面规则、验证入口 | Static | Pass |
| AC-8.4 | 解析/持久化/监听集中一处，features 不直接读写 | 全仓 grep：仅有 `shared/theme.ts`（适配器）与 `app/theme.tsx`（注入使用）接触存储/媒体查询；artifact 契约精确放行唯一文件 | Static + Contract | Pass |

需求正文五条验收条件均被覆盖：三模式可切换并保存（AC-1/2）、系统变化仅跟随模式生效（AC-3）、刷新与重开保持（AC-2）、登录/业务页/表格/弹窗/播放器/代码/错误状态覆盖（AC-4）、对比度/焦点/窄屏与首帧无闪回（AC-5/6）。

## 4. 缺陷及进展

| ID | 等级 | 问题 | 状态 |
|---|---|---|---|
| — | — | 本轮未发现 P0–P3 产品缺陷 | — |

- 本轮关闭：执行 13 报告的 4 条架构模型发现（business_rule_ownership、dependency_direction、state_ownership、testability），研发执行 14 修复，执行 16 复审 `no_findings`。
- 新增：0；复发：0。

## 5. 未执行项与证据边界

1. **浏览器进程级重启**（关闭浏览器后重开同一配置）未单独执行。已执行刷新、同 context 新标签与全新 context；持久化仅使用 localStorage，无 sessionStorage/indexedDB 分支。判定为同义证据，不影响 AC-2.1。
2. **深色下的租户切换**未单独在浏览器中断言。主题状态位于 App 之上且无重置路径（静态核对），主旅程的登录、退出、路由、弹窗与播放均通过。
3. **原生 `<video>` 控件内部像素**未断言（Chromium 按 `color-scheme` 渲染）；已断言 `color-scheme:dark`、深色容器与截图，属设计记录的原生控件限制（A5）。
4. 登录错误提示未单独截图；其样式与其他 `.error` 共用同一 `--danger-*` token，且深色错误块已在 Playground 实测 8.88。
5. 未复跑完整 `make verify`：固定入口 `make verify-change` 已 exit 0（含 `full-quick` 与 `relay` race 套件），QA 另独立执行主题相关组件测试、Go 资产契约与三视口旅程。完整门禁属宿主流程，不构成本次 AC 缺口。

## 6. 阶段边界

- 当前版本正确性：本报告覆盖的三模式、持久化、系统监听、首帧、全表面、对比度、焦点与 390px 均已实测。
- 下一版本架构闭环：架构审查已无发现；`architecture.json` 未改动，首帧逻辑为单一作者源并打包为固定忽略的 dist 产物。
- 未来能力：账户级主题同步、跨设备同步、管理员统一策略、自定义配色、高对比度模式均属非目标，未实现也未验证。

## 7. 环境恢复

浏览器工具为每个 scope 启动独立临时 SQLite 与受控上游进程并在结束时关闭；测试租户、Key、视频任务与一次性的秘密未写入报告或截图。QA 未修改产品实现、数据库或共享上游；仅新增本任务文档目录下的报告与证据。`test-results/` 为运行产物，不纳入交付。

## 8. 质量趋势

本需求首次进入独立 QA（此前为研发自测与固定回归）。相对上一执行：关闭 4 条架构模型发现，新增 0，复发 0；自动化沉淀为 `console-theme`（三视口）、`theme.test.tsx`（14 个用例）、Go 资产契约与 artifact 存储 allowlist。剩余风险仅为原生控件像素差异与浏览器进程级重启未单独执行，均有同义证据与文档边界。质量趋势：**提高且稳定**。

## 9. Go / No-Go

无 P0/P1，无未关闭缺陷，强制门禁（固定增量回归、架构审查、真实 Go 服务浏览器旅程）均对应当前候选并通过。**判定：Go**，建议进入人工确认与合并流程；合并与部署由平台与人工分别记录。
