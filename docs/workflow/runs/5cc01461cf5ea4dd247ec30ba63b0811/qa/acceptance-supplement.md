# Issue #142 独立验收补充证据（执行 19）

> 日期：2026-12-02
> 被验版本：main `56cb2f23f69f4255138275aeffb18dcf01c347a8` + 工作区候选，复查 `working_tree_sha256=fb11221615c9db26ba0b0a7f96e95d7d4adb3c4247bf9a3d593786d0ee74b96b`（files=240）
> 关系：本文件补充 `qa/acceptance-report.md`（执行 17）§5 第 1、2 项证据缺口。原报告及其声明的全部产物、执行 15 固定回归回执与执行 16 架构审查回执均保留不变。
> 结论：**Go（维持）**。两项缺口已独立实测关闭，未发现 P0–P3 缺陷。

## 1. 本轮范围

按回退要求只补两项同版证据，不重跑三视口、固定增量回归或架构审查：

1. **AC-2.1**：同一浏览器配置在 Chromium 进程关闭并重启后仍保持所选固定主题。
2. **AC-2.2**：深色状态下实际切换租户后主题不被重置。

两项均由本轮新写的仓库外 QA 脚本执行；脚本、临时配置和依赖安装均在任务工作区之外，交付目录只保留脱敏 JSON、纯文本日志与截图。候选源码、构建、门禁与 `architecture.json` 未改动。

## 2. AC-2.1 浏览器进程关闭/重启后的保持

### 方法

- 浏览器：Chromium `147.0.7727.15`（Playwright `1.59.1`），临时持久配置目录位于工作区外，仅保留目录哈希 `profile_id=bd518ebb03a69d00`；未记录本机路径。
- 页面：候选构建的真实控制台资源 `internal/relay/web/dist`（入口 `index-v0EQkKA6.js`），原址 `http://127.0.0.1:5544`。QA 沙箱禁止监听（`bind` 返回 `EPERM`），因此由 Playwright 路由按真实响应头（含产品 CSP、`X-Content-Type-Options: nosniff`、`Cache-Control: no-store`）供给静态字节；主题持久化完全发生在浏览器侧。
- 启动：`chromium.launchPersistentContext`，参数为沙箱内可运行的 `--single-process --no-zygote --no-sandbox --disable-crashpad --disable-breakpad`。每次启动通过 CDP `SystemInfo.getProcessInfo` 记录浏览器进程 PID，用 `context.close()` 关闭整个浏览器进程，确认 PID 消失后再以**同一目录**启动下一次。
- 重启后的首帧采样：挂起入口 module，在 `goto(..., waitUntil:'commit')` 后等待根属性出现，记录 `data-theme`、`data-theme-mode`、`color-scheme` 与 `#root` 子节点数，再放行 module。

### 结果

| 启动 | PID | 动作 | 根 `data-theme` | `data-theme-mode` | `color-scheme` | `localStorage` | 结果 |
|---|---|---|---|---|---|---|---|
| #1 | 19556 | 初始加载（OS 浅色、无存储） | light | system | light | null | 默认跟随系统 |
| #1 | 19556 | 选择深色 | dark | dark | dark | dark | 即时生效 |
| #1 关闭 | — | `context.close()` 后 `pid_alive=no` | — | — | — | 持久配置已写入（`Local Storage/leveldb` 存在，51 文件 / 1797683 字节） | 进程已退出 |
| #2 | 19654 | 同一配置、新进程，首帧（module 挂起，`#root` 子节点 0） | dark | dark | dark | — | 重启首帧正确、无错误主题 |
| #2 | 19654 | 同一配置完整加载 | dark | dark | dark | dark | **深色跨进程重启保持** |
| #2 | 19654 | 选择浅色，随后关进程 | light | light | light | light | 即时生效、进程退出 |
| #3 | 19669 | 同一配置、第三个进程 | light | light | light | light | **浅色跨进程重启保持** |

- 三次浏览器 PID（19556 / 19654 / 19669）互异，前后两次启动读取到同一 `profile_id` 与已存在的 `Local Storage/leveldb`，证明是**真实关闭并重启浏览器进程后复用同一配置**，而非同进程新标签或新 context。
- 首帧采样点 `#root` 子节点为 0，说明重启后深色由预绘制脚本在 React 挂载前完成，不存在错误主题闪回。
- 截图（已用原生方式逐张检查）：
  - `qa/evidence/qa-restart-before-dark.png`：关闭前深色登录页，深色为选中态。
  - `qa/evidence/qa-restart-after-dark.png`：重启后深色登录页，深色仍为选中态。
  - `qa/evidence/qa-restart-after-light.png`：第二次重启后浅色登录页。
- 机读回执：`qa/evidence/qa-theme-restart.json`；执行日志：`qa/evidence/qa-restart-run.log`。

## 3. AC-2.2 深色下实际切换租户

### 方法

- 后端：候选代码的真实生产 handler（`relay.New`，schema 6）打开由产品 `init` 入口创建的隔离 SQLite；管理员登录、租户创建、租户范围读取全部走真实 `/admin/api/*` 与真实会话/CSRF，未使用 mock 数据。
- 传输：QA 沙箱禁止 `bind`（TCP 与 Unix 均为 `EPERM`），因此用一个仓库外 QA 桥把浏览器请求逐条交给真实 handler（JSON-lines over stdio），再把真实响应返回浏览器；产品 handler、数据库、认证与页面代码均未修改。
- 浏览器：Chromium 147，1280×900，真实控制台页面。

### 结果

| 步骤 | 选中租户 | `data-theme` / mode / `color-scheme` | `localStorage` |
|---|---|---|---|
| 选择深色 | 全部租户 | dark / dark / dark | dark |
| 切换到租户 A | `fmVkI0vt8BqKVdXf8aQYnQ` | dark / dark / dark | dark |
| 切换到租户 B | `qc3k2qSkIEnOiREdm_waNQ` | dark / dark / dark | dark |
| 切换到全部租户 | 空 | dark / dark / dark | dark |
| 再切回租户 A | `fmVkI0vt8BqKVdXf8aQYnQ` | dark / dark / dark | dark |

- 两次租户创建均返回 201；每次切换后选择器值与服务端范围一致，主题根属性与存储值保持不变。
- 切到 API Keys 页后页头背景为 `rgb(23, 29, 39)`，根 `color-scheme=dark`，全程无 `pageerror`。
- 截图（已原生检查）：`qa/evidence/qa-dark-tenant-switch-1280.png`，深色工作台、当前租户为租户 A、无白底残留。
- 机读回执：`qa/evidence/qa-dark-tenant-switch.json`；执行日志：`qa/evidence/qa-tenant-switch-run.log`。

## 4. 工具限制与证据边界

- **QA 沙箱限制（实测）**：Node 监听 `127.0.0.1`、IPv6 与 Unix socket 全部返回 `EPERM`；Chromium 默认启动因 macOS `bootstrap_check_in ... MachPortRendezvousServer: Permission denied` 失败，需 `--single-process --no-zygote --disable-crashpad --disable-breakpad` 才能在本沙箱运行。项目浏览器工具只暴露固定 scope（`default/390/1280/1440`），不接受自定义脚本，因此本轮两项检查由仓库外脚本执行。
- **AC-2.1 传输层**：页面字节是候选构建产物，但由 Playwright 路由供给，而非 Go `serve`；主题解析/持久化/首帧逻辑在浏览器侧，Go 服务不参与该 AC 的行为。浏览器进程重启与持久配置复用是真实执行。
- **AC-2.2 传输层**：HTTP 经 QA stdio 桥，但后端是真实产品 handler、真实 SQLite、真实认证/API/页面；不是静态推断或 mock。
- 原报告 §5 第 3 项（原生 `<video>` 控件内部像素）与第 4 项（登录错误单独截图）边界不变，均不影响结论。
- 未重跑完整套件、三视口、固定增量回归与架构审查：按回退指示复用同版执行 15/16 回执；本轮仅补充上述两项。

## 5. 同版与不变性

- 本轮写入证据前后及脚本移出工作区后，`go run ./tests/evidence` 均返回 `files=240`、`head=56cb2f23...`、`working_tree_sha256=fb112216...`，与执行 15 固定回归、执行 16 架构审查回执一致。
- 本轮只新增 `docs/workflow/.../qa/` 下的报告、JSON、日志与截图；无源码、构建、配置或门禁改动。可执行脚本与持久配置均未进入工作区。

## 6. 复现说明

1. 在工作区外准备 Playwright 运行环境（使用项目已锁定的 `playwright@1.59.1` 与预装 Chromium 147），脚本以工作区根目录与 QA evidence 目录为参数。
2. AC-2.1：创建临时持久配置目录；`launchPersistentContext(dir, {args:[--single-process,--no-zygote,--no-sandbox,--disable-crashpad,--disable-breakpad]})`；路由 `/admin/assets/*` 到 `internal/relay/web/dist`，`/admin/api/*` 返回 401；在登录页选深色后 `context.close()`，再用同一 `dir` 启动并读取根属性与 `localStorage['model-relay.theme']`；重复一次选择浅色。预期：深色与浅色均跨进程保持，重启首帧根属性已就绪且 `#root` 为空。
3. AC-2.2：用产品 `init` 创建隔离 SQLite；启动仓库外 QA 桥加载真实 `relay.New` handler（schema 6）；路由所有请求到桥；登录 admin，创建两个租户，选深色，依次切换租户 A/B/全部/A 并读取根属性、`localStorage` 与页头背景。预期：每次均 dark，无 `pageerror`。
4. 日志只含模式、状态、租户随机 ID 与进程号，不含密码、Cookie、凭据或本机路径。

## 7. 结论

AC-2.1 与 AC-2.2 的原证据缺口已用真实浏览器进程重启、真实持久配置复用与真实产品后端/API 关闭。原报告执行 17 的 Go 结论维持；无新增缺陷。合并与部署时间仍由平台与人工分别记录。
