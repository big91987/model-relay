# 构建、固定回归与证据计划

- Run：`a36f9e33841e22a031736b28400599f2`；节点 design
- 目标：同一候选上可复算地证明 AC1–AC6；构建/嵌入/摘要/隔离/文档引用/宿主前提全部有明确红灯。
- 本文不声明任何门禁已运行或通过。

## 1. 固定入口与顺序

```text
make verify
  └─ go run ./tests/verify
       1. 记录 HEAD、源码摘要、工具版本
       2. 按 git tracked + untracked/unignored 复制候选到全新临时目录
       3. 清除 NODE_PATH/NODE_OPTIONS、继承的 npm 配置、Make 控制参数
       4. 确认副本无 node_modules、无 .cache/npm（冷启动）
       5. 原工作区只读；副本内执行 make verify-gates
       6. 保存 state.json、verify.log、退出码、摘要、浏览器结果
  └─ make verify-gates
       architecture-check
       evidence
       review-history
       health-history
       format-check
       go mod verify
       console-build
       vet
       frontend-test
       test
       build
       latency-experiment
       browser
```

要求：

- 任何一步非零退出 → `make verify` 非零；不得跳过、不得把缺失工具/浏览器/监听失败记为通过。
- `verify-gates` 不是独立验收替代入口；独立 QA 只认 `make verify` 的完整回执。
- 顺序保持既有语义；新增 console-build 必须位于 `vet/test/build` 之前，`browser` 依赖 `build`。
- 原有 Go 安全/协议/身份/预算/账单/迁移/崩溃恢复回归全部保留。

## 2. 构建与嵌入

### 2.1 依赖

- `package.json` 锁定：React/React DOM、Vite、`@vitejs/plugin-react`、TypeScript、Vitest、Testing Library、jsdom、Playwright。
- 安装：`npm ci --ignore-scripts --no-audit --no-fund --cache .cache/npm`。
- 不省略 optional：Vite/Rollup 的平台原生二进制是 `optionalDependencies`；`--omit=optional` 会使构建失败。
- 禁用生命周期脚本；不使用全局模块、`NODE_PATH` 或用户 npm 配置。
- `console-deps` 用副本内 stamp 避免重复安装；stamp 位于 `.cache`，被 `.gitignore` 忽略，不进入隔离副本。

### 2.2 构建与摘要

```text
make console-build
  → node web/scripts/console-build.mjs
      → 计算 web 源码摘要
      → 与 .cache/console-build.json 比较；变化则 vite build
      → asset-manifest.mjs 写 internal/relay/web/dist/asset-manifest.json
```

- 摘要覆盖：`web/src/**`（排除 `*.test.*`）、`web/index.html`、`web/tsconfig.json`、`web/vite.config.ts`、`web/scripts/*`、根 `package.json`、`package-lock.json`。
- 清单包含 `source_sha256`、入口 JS、CSS、文件列表、构建工具版本。
- Go 测试重算同一摘要并与清单比对；源码改了未重建 → 测试失败。
- `//go:embed all:web/dist`：dist 缺失 → Go 编译失败（红灯），不得提交占位 dist 或回退旧页面。
- `dist`、`web/dist`、`.console-deps.stamp` 不提交；`tests/evidence` 与 `tests/verify` 的源码清单排除构建产物、依赖、缓存与运行数据，避免验证自身改变摘要。

### 2.3 嵌入资产红灯

- 摘要不一致测试失败（`embedded console assets are stale; run make console-build`）。
- 清单入口/CSS 在 dist 中缺失测试失败。
- 入口 HTML 含内联脚本/样式、外部 http(s) 引用、`eval`/`new Function` 测试失败（CSP 契约）。
- `/admin/assets/` 路径穿越、未知资产、非规范路径必须 404。
- `/`、`/admin`、`/admin/`、`/admin/accept` 返回 `text/html`；`/admin/assets/*.js` 返回 JS；未知 `/admin/*` 404（无 SPA 回退）。

## 3. 前端测试组成

`make frontend-test`：

```text
console-deps
console-test
  → go run ./tests/errorcodes        # 错误码与中文文案一致性
  → tsc --noEmit -p web/tsconfig.json
  → vitest run --config web/vite.config.ts
node --test tests/browser/*.test.mjs
```

- Vitest 覆盖：router、api/epoch/abort、dialogs/readback、modal-scroll、format、table、billing-routes、records-navigation、login/session。
- `node --test` 保留现有 Node 侧断言（迁移后指向 React 源码或真实浏览器辅助）。
- 真实浏览器由 `make browser` 启动实际 Go 服务；`browser.check` 静态原型工具不作为后端验收。
- 视口：1280×800、390×844、1440×900（原回归保留）；断言无整页横向溢出、关键对话框可用、中文文案完整。

## 4. 测试隔离

| 层 | 隔离方式 |
|---|---|
| 单测 | `t.TempDir()`；不读用户安装/上游/凭据；网络用 `httptest` 或显式禁止 |
| CLI 进程 | 每用例独立临时目录、`t.Setenv("SQLITE_PATH", ...)`、随机 0600 密钥；不触碰默认配置 |
| Go HTTP 集成 | 随机 loopback 端口、临时 schema 3 安装；受控上游为显式 loopback 夹具 |
| 浏览器 | `go run ./tests/browser` 启动真实 Go 服务（临时库/随机端口）+ Playwright Chromium；受控上游明确标注 |
| 固定门禁 | `tests/verify` 在全新副本、空 node_modules/npm cache、无 NODE_PATH 下执行 |

测试账号与种子：

- `init` 生成随机管理员密码，只在测试进程内使用；不复用、不写入日志。
- 隔离租户、成员、Key、模型、预算、账单均由测试通过 API 创建；不重置既有账号、不读取用户数据。
- 生产二进制无默认账号、无测试种子、无共享密码、无跳过鉴权开关。
- 受控 loopback 上游只存在于测试进程；正式产品无假供应商。
- 测试数据库、WAL、密钥、备份、浏览器结果只写临时目录或忽略的 `test-results/`。

## 5. 证据与失败边界

一次完整回执至少包含：

- 候选 HEAD、源码摘要、文件数、Go/Node/npm 版本；
- `make verify` 退出码 0；`state.json` 的 `gate_exit`/`exit_code`；
- 完整日志（脱敏绝对路径）与 `log_sha256`/`log_bytes`；
- 构建摘要与 asset manifest；
- Playwright 三视口结果；
- 失败历史与修复记录（不得只保留最终成功）。

不构成通过：

- 只跑组件/Vitest/静态页面；只构建成功；
- 只读核对前序候选；日志截断、缺退出码；
- 缺 Node/Chromium、监听失败、依赖安装失败仍声称通过；
- 用测试夹具或手工改数据库代替业务结果；
- 仅平台管理员视图检查账单；仅桌面视口；
- 文档完整但无可复算证据。

真实供应商：缺凭据/模型权限 → Not Run/Blocked；受控 loopback 证据单列，不冒充真实集成。#80 出口不在本期。

## 6. 文档引用完整性

- 提交材料只引用仓库内实际存在的路径；不引用私有候选路径、本机绝对路径、`file://`、临时目录或内部环境信息。
- 更新：`README.md`（React、Node 22.12+、`SQLITE_PATH`、六命令、构建前提）、`docs/local-deployment.md`（Node 前置与 Blocked）、`docs/engineering/architecture-checks.md`（React 边界、web 源根、TS 解析器）、新增 `docs/engineering/console-architecture.md` 与 `docs/engineering/sqlite-lifecycle.md`。
- 更新 `.trellis/spec/frontend/*`：从原生 JS 规范改为 React 规范，保留既有生命周期契约（读回、秘密、模态、epoch、验证）。
- 新增文档链接检查（建议 `tests/docs`，进入 `verify-gates`）：扫描仓库 Markdown 的相对链接，目标不存在即失败；外部 http(s)、页内锚点、代码块除外。
- 搜索并清理对已删除 `app.js`/`workspace.*`/`style.css` 的引用；历史 Run 文档保持原样，不追改历史证据。

## 7. 宿主前提与 Blocked

- 固定门禁需要：Go/C 工具链、Node 22.12+、npm、Playwright Chromium。
- 构建需要 Node；**产品运行时不需要 Node**（二进制已嵌入 dist）。
- 部署准备宿主缺少 Node/npm/Chromium：记 **Blocked**，不跳过控制台构建、不复用旧 dist、不用静态原型替代。
- 原生 Agent 沙箱不能监听端口：由宿主固定项目 Connector 执行完整门禁；沙箱定向单测/构建不作为完整通过。
- 合并、正式部署、Actions/Deployment/`/healthz` 版本一致性由平台后续节点记录；本设计不声称。

## 8. 前序候选复用流程（本机私有）

前序候选的版本、摘要与本机位置只由平台私有补充提供；不得写入仓库、Issue、PR 或公共报告。研发按以下步骤复用：

1. 在当前分支/独立临时 worktree 确认当前 main 与候选基线；比较两者差异（当前差异应主要是不触及产品源码的 harness 变更）。
2. 将候选补丁应用到临时副本，记录实际应用结果；不要直接覆盖当前产品分支。
3. 逐文件核对候选与设计：React 兼容、当前租户账单双路径、`SQLITE_PATH`/升级/恢复、构建摘要与验证入口。
4. 以当前 main 的产品代码为准解决冲突；保留候选已实现的合理部分，删除与设计冲突或未验证的部分。
5. 在合并后的候选上重新执行完整 `make verify`、双工具审查与独立 QA；不把前序回归当作本候选证据。
6. 交付文档只写“复用私有候选并复核”，不写私有路径/摘要；私有版本与摘要仅在本机研发会话交接中保留。

## 9. 独立 QA 检查清单

- 候选 SHA/源码摘要与完整 `make verify` 回执同版；退出码 0、无跳过、日志未截断。
- 十页对等矩阵逐项核对；旧测试断言的替代证据逐条判定，特别是 schema 2 旧页面退役与 `ui.test.mjs` 处置。
- 当前租户账单：列表/详情/更正/导出路径、角色 403、跨租户 404、切租户无残留。
- `SQLITE_PATH`：六命令一致、冲突/非法路径、权限、锁、初始化/升级/恢复失败、重启守恒。
- 构建：dist 不提交、摘要失效红灯、缺 dist 编译失败、Node 运行时无依赖。
- 中文与隔离：无英文占位；测试账号仅测试环境；生产无种子。
- 1280/390/1440 真实 Go 服务旅程；受控与真实供应商证据分列。
- 文档链接存在；无私有路径/凭据/内部信息。

## 10. 停点与交接

研发完成后交独立 QA 与双工具审查；任何门禁失败不得以“已知问题”“稍后修复”跳过。真实供应商、部署宿主 Node 缺失、#80 出口按 Blocked/Not Run 单列。设计节点未实现、未运行验证、未声明 AC 通过。
