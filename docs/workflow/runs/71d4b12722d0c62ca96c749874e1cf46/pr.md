# 【产品功能】交付 React 控制台与独立 SQLite 运行入口（#110）

#110 要求把管理控制台从单文件原生工作台迁移到 React + TypeScript，并让 `SQLITE_PATH` 在全部运维命令一致生效。本分支已完成整合交付：React 控制台十页对等上线、旧原生工作台退役、SQLite 生命周期覆盖六个命令，并通过固定回归、架构复审与独立 QA 验收，可合入 main。

关联 Issue：Closes #110

## 改了什么

### React 控制台（AC1）

- 新增 `web/`（Vite + React 19 + TypeScript：`web/src/app` 壳、`web/src/features` 十页、`web/src/shared` 传输/组件），生产构建产物嵌入 `internal/relay/web/dist`，由 Go 二进制在 `/admin/` 提供唯一正式入口，运行时不需要 Node。
- 删除 `internal/relay/web/workspace.*` 原生工作台；主干已合入的模型收藏/仅看收藏（含空态、在途、按用户隔离）、按钮悬停反馈、390px 窄屏菜单提示、当前页侧栏标记全部由 React 对等承接，既有浏览器收藏旅程断言未弱化。
- 列表页「搜索当前列表」与原生对等：修复独立 QA 发现的 P1（D-QA-1，整合初版除模型页外列表页缺搜索），12 处 `DataTable` 误传的 `filtered` prop 全部移除（含同根因的详情弹窗限额表），并新增 `console.mjs` `key-search` 真实浏览器断言（过滤→空态→清空恢复）。

### 独立 SQLite 运行入口（AC2）

- 新增 `internal/relay/location.go`：`SQLITE_PATH` 对 `init/serve/upgrade/backup/restore/reset-password` 六命令一致生效；路径合法性、权限（0600/0700）、单实例锁校验与原子发布；`init`/`restore` 只接受不存在的新目标，不覆盖已有数据。
- 升级链覆盖 1/2→3→4，含 3→4 收藏迁移；迁移失败保留源数据（"favorites migration failed; source retained"）；`serve` 拒绝 schema≠4 的库，不自动初始化。

### 与当前 main 的冲突整合

- 旧候选基于 `70a4f55b`，与 main `f5e082d` 之间 16 条内容冲突 + 2 条 modify/delete 逐文件解决（`Makefile`、`cmd/model-relay/main.go`、`internal/relay/{server,store,upgrade,backup,web}.go`、`tests/browser/*` 等），未整体覆盖新版 main：保留 main 的 `verify-quick`/`browser-recheck` 门禁、schema 4 与收藏迁移、收藏旅程及诊断断言。
- 整合过程中发现并修复 5 处合并缺陷（修前可复现）：CLI `upgrade` 目标版本停在 3、`server.go` 冲突区编译错误、模型页搜索框缺失、390 菜单按钮被遮挡、schema 断言过期。

### 测试与架构

- 新增 `web/tests` 46 个 vitest 组件/契约用例；`tests/browser/console.mjs` 保留收藏全旅程并新增 `key-search` 阶段；`workspace.test.mjs` 按 `implementation.md` §4 映射表逐条退役到 React 组件测试与真实服务旅程；删除 6 个断言对象已随原生工作台移除的旧 `.test.mjs`；新增 `console_assets_test.go`（仅 React 资产、摘要门禁、schema<3 浏览器入口 404）。
- `architecture.json` 纳入 `web/` 边界；新增 `docs/engineering/console-architecture.md`、`sqlite-lifecycle.md`。按架构审查修正 2 处：一次性 Key 不再经 context 广播（shell 内 `handoffRef` 一次性消费）、路径构造下沉 `web/src/shared/paths.ts`。

## 改动前后

同场景对比：真实 Go 二进制 `init`/`serve` 安装（schema 4）、受控测试上游 `controlled_http_not_supplier`、租户 Team 1440、admin 账号，浏览器旅程结束态 API Keys 页全页截图；默认浅色主题、简体中文；视口 1440（桌面）/390（窄屏）。

| 版本 | 1440 桌面 | 390 窄屏 |
|---|---|---|
| 改动前：main `f5e082d` 原生工作台 | ![改动前-1440](https://github.com/big91987/model-relay/blob/workflow/71d4b12722d0c62ca96c749874e1cf46/docs/workflow/runs/71d4b12722d0c62ca96c749874e1cf46/development/evidence/before-console-1440.png?raw=true) | ![改动前-390](https://github.com/big91987/model-relay/blob/workflow/71d4b12722d0c62ca96c749874e1cf46/docs/workflow/runs/71d4b12722d0c62ca96c749874e1cf46/development/evidence/before-console-390.png?raw=true) |
| 整合初版：React 控制台（QA 发现 P1：列表页缺「搜索当前列表」） | ![初版-1440](https://github.com/big91987/model-relay/blob/workflow/71d4b12722d0c62ca96c749874e1cf46/docs/workflow/runs/71d4b12722d0c62ca96c749874e1cf46/development/evidence/after-console-1440.png?raw=true) | ![初版-390](https://github.com/big91987/model-relay/blob/workflow/71d4b12722d0c62ca96c749874e1cf46/docs/workflow/runs/71d4b12722d0c62ca96c749874e1cf46/development/evidence/after-console-390.png?raw=true) |
| 修复后：最终候选（D-QA-1 关闭） | ![修复后-1440](https://github.com/big91987/model-relay/blob/workflow/71d4b12722d0c62ca96c749874e1cf46/docs/workflow/runs/71d4b12722d0c62ca96c749874e1cf46/development/evidence/fixed-console-1440.png?raw=true) | ![修复后-390](https://github.com/big91987/model-relay/blob/workflow/71d4b12722d0c62ca96c749874e1cf46/docs/workflow/runs/71d4b12722d0c62ca96c749874e1cf46/development/evidence/fixed-console-390.png?raw=true) |
| 独立 QA 复核（执行 28，QA 独立运行截图，搜索框在位） | ![QA-1440](https://github.com/big91987/model-relay/blob/workflow/71d4b12722d0c62ca96c749874e1cf46/docs/workflow/runs/71d4b12722d0c62ca96c749874e1cf46/qa/evidence/qa-exec28-console-1440.png?raw=true) | ![QA-390](https://github.com/big91987/model-relay/blob/workflow/71d4b12722d0c62ca96c749874e1cf46/docs/workflow/runs/71d4b12722d0c62ca96c749874e1cf46/qa/evidence/qa-exec28-console-390.png?raw=true) |

红→绿链完整：改动前（原生，有搜索）→ 整合初版（无搜索，P1 缺陷态）→ 修复后（搜索恢复）→ 独立 QA 复核截图确认。

## 如何验证

候选源码自固定回归（执行 19）起逐字节未变（QA 独立核实：产品文件 mtime、dist 摘要 `7b8bb8df059f`、archcheck 快照 `c5f57c87` 三方一致）。

1. **固定回归**（tests 执行 19；执行 25 同版显式 reuse，`fixed_test_input a4801073…`）：`make verify-quick` gate_exit=0 —— gofmt/go vet、quick-go-test（`-race` + 真实 HTTP 集成）、`go build`、vitest 46/46、node 70/70、browser-quick 三视口（1280/1440/390）console-real-go-ui / editor-interruption / console-faults 全部 passed，无 FAIL 无 SKIP。
2. **架构审查**（code_review 执行 27，revision 40）：`no_findings`，baseline 0、regressions 0、advisories 0、unresolved 0，archcheck exit 0，47 个产品变更路径单批全覆盖。
3. **独立验收**（qa 执行 28）：结论 **Go**。AC1–AC6 逐条有据通过，D-QA-1（P1）原层红转绿关闭，无未关闭缺陷；报告 `docs/workflow/runs/71d4b12722d0c62ca96c749874e1cf46/qa/acceptance-exec28.md`（上一轮 No-Go 报告 `qa/acceptance.md` 保留作缺陷定义依据）。
4. **人工确认**（执行 29）：已批准按既有交付与 PR 路径合入 main。

本地复现：

```sh
make build          # 锁定安装 + Vite 构建 + 嵌入（直接 go build 不是受支持路径）
make verify-quick   # 固定回归同款：快速 Go/前端/浏览器门禁
SQLITE_PATH=../relay-store/relay.db bin/model-relay init --key-file ../relay-store/relay.key
SQLITE_PATH=../relay-store/relay.db bin/model-relay serve --key-file ../relay-store/relay.key --listen 127.0.0.1:5544
```

完整命令与约束见 `README.md` 与 `docs/local-deployment.md`。

## 说明与限制

- **全量 `make verify` 未执行**（如实记录）：按执行 5 用户修正口径，固定阶段执行 `verify-quick`（gate_exit=0）；AC4 差异项（migration、console UI 契约）由 QA 执行 17 独立补验且 Go 源其后零改动。全量仍是后续里程碑门槛。
- **真实供应商联调不在本轮范围**：控制台页脚如实标注「真实供应商/外部支付：未联调」；浏览器测试使用显式标注的受控上游（`controlled_http_not_supplier`），产品默认上游非假供应商由架构审查覆盖。
- **沙箱环境限制**：原生开发沙箱禁止监听端口，监听类检查（quick-go-test HTTP 用例、browser-quick）由固定阶段在隔离候选上执行；QA 侧独立双跑浏览器旅程补足。
- `internal/relay/web/dist` 构建产物不入库（`.gitignore` + `TestConsoleAssetsMatchSources` 源码摘要门禁，源码不一致即红灯）。

## 流程文档

需求沿用确认 `requirements.md`、整合设计 `design.md`、研发实现说明 `development/implementation.md`（含冲突清单、退役映射、各轮审查处置）均在 `docs/workflow/runs/71d4b12722d0c62ca96c749874e1cf46/`。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
