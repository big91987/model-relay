# Issue #188 研发实现记录：恢复音色页面 lint 与旧库迁移的完整浏览器门禁

- Run：`389c1e71124d54fb2cfdc2ce09723e5a`；节点 development；执行 5；日期 2026-12-05
- 基线：`0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853`（prepare 回执 head；分支 `workflow/389c1e71124d54fb2cfdc2ce09723e5a`）
- 设计：同目录 `design.md`（执行 4）；需求：同目录 `requirements.md`（执行 3，AC-1～AC-8）
- 结论：**实现完成，定向检查通过；固定回归入口 `make verify-change` 与完整入口 `make verify` 交宿主自动化回归/独立 QA 执行**。本机沙箱禁止 loopback 监听，无法在本工作区跑通旧库升级旅程；已用平台项目浏览器工具在宿主完成 390/1280/1440 真实 Go 服务控制台旅程（schema=12，三视口 passed）。
- 未声明任何 AC 已通过；本记录逐项写明本地已执行与待宿主执行的部分。

## 1. 改动内容

### 1.1 lint 固定入口与音色页修复（AC-1、R8）

- 新增根 `eslint.config.mjs`（flat config）：范围仅 `web/src/features/speech-design.tsx`；启用 `no-control-regex`、`@typescript-eslint/no-unused-vars`（等价于两项原始错误）与 `react-hooks/exhaustive-deps`（注册插件以解析既有内联指令），`reportUnusedDisableDirectives: 'warn'`。
- `package.json`/`package-lock.json`：精确新增 `eslint@10.16.0`、`typescript-eslint@8.74.0`、`eslint-plugin-react-hooks@7.1.1`（`npm install --save-dev --save-exact --ignore-scripts`，新增 93 个包）。
- `Makefile`：新增 `make lint`（打印 node/eslint/typescript-eslint/react-hooks 实际版本后执行 `eslint --max-warnings 0 web/src/features/speech-design.tsx`），加入 `verify-gates` 与 `verify-quick-gates`；`console-deps` 改为 `.console-deps.stamp: package-lock.json` 文件目标，锁文件更新后强制 `npm ci`。
- `web/src/features/speech-design.tsx`：
  - 设计记录表格上方渲染 `listError`（`data-speech-design-list-error`），把已捕获的读取错误真正呈现给用户；
  - 用按 Unicode 码点扫描的 `hasControlCharacter` 替代 `\u0000-\u001f\u007f` 控制字符正则，语义保持 C0 + DEL；
  - 删除 `reload` 上未抑制任何问题的 `eslint-disable-next-line react-hooks/exhaustive-deps`（不关闭规则，只删无用指令）。
- `web/tests/speech-design.test.tsx`：新增“记录读取失败展示错误”和“显示名含控制字符/超长在本地拒绝提交”两条持久组件用例。
- `tests/change-rules.json`：新增 `node-lint` 组（`make lint`，`needs_node_deps`，180s 预算），挂到 `react-features`；`toolchain` 匹配新增 `eslint.config.mjs`。
- `tests/verify/change.go`：`full-quick` 吸收 `node-lint`（避免重复执行，`verify-quick-gates` 已含 lint）；`tests/verify/change_test.go` 的 `react_feature` 期望同步为 `core + node-lint + node-react-components + browser-console-one-width`（3 组）。
- `tests/evidence/main.go`：门禁前后文件摘要显式纳入 `eslint.config.mjs`。
- `tests/README.md`：记录固定 lint 入口、锁定版本、范围与替代关系。

**替代关系与版本差异（必须保留的说明）**：G112 复评包引用的 `eslint.log` 及其原始入口未随材料交付，当前维护源在基线也没有 ESLint 入口。因此 `make lint` 是**项目固定入口替代复评原始入口**，锁定版本为 eslint 10.16.0 / typescript-eslint 8.74.0 / eslint-plugin-react-hooks 7.1.1，Node v26.13.0；原始入口的版本与规则集不可得，不能声称二者等价。入口范围有意保持最小可复现（仅音色页），不修复本单之外的其他页面。

### 1.2 升级旅程核对“该版本声明的目标”（AC-3、R1）

- `tests/browser/migration.go`
  - 候选二进制构建后执行 `deployment-contract`，用纯函数 `declaredUpgradeTarget` 解析 `storage.init_schema`，要求为正整数且被 `storage.serve_schemas` 包含；再与同一次构建的 `relay.CurrentSchema` 做同源一致性核对，不一致立即失败。
  - 首次正式升级断言 `result=migrated`、`from_schema=fromSchema`、`schema=declared`，并断言首次备份存在且非空。
  - 升级日志由写死 `schema=%d->8` 改为实际 `schema=%d->%d`（`fromSchema -> declared`）。
  - 控制台旅程注入 `RELAY_EXPECTED_SCHEMA=<declared>` 与 `RELAY_MIGRATION_FROM=<fromSchema>`。
- `tests/browser/migration-console.mjs`：删除 `assert.equal(diagnostic.schema, 7)`；先记录实际 `storage_schema`，再调用 `verifyStorageSchema(expected, health)` 与声明目标比较；`schema7`/`schema3`/“current schema (7)” 文案改为 `schema=${from}->${expected}`。
- `tests/browser/migration-contract.mjs`：新增 `declaredSchema(raw)`（拒绝 undefined/空/0/负数/小数/非数字）与 `verifyStorageSchema(declared, health)`（失败消息同时含 `actual` 与 `expected`）；Key 集合契约注释去掉版本号。
- `tests/browser/migration-contract.test.mjs`：新增声明目标解析、健康值一致/不一致/缺失用例（19 条全部通过）。
- `tests/browser/migration_test.go`：新增 `TestDeclaredUpgradeTargetContracts` 表驱动用例（合法、缺 init、init=0/负数、init 不在 serve、缺 serve、JSON 损坏）；`TestMigrationUpgradeTargetContracts` 的 schema 2 兼容路径保持期望 2，生产路径期望 `relay.CurrentSchema`。

### 1.3 再次迁移幂等（AC-5、R5）

- `tests/browser/migration.go` 在首次升级、逐行快照与模型映射比较之后、启动服务/控制台新建 Key 之前，对同一安装目录再执行正式 `upgrade`（新的 `--output`）：
  - 断言 `result=already_current`、`from_schema == schema == declared`；
  - 管理员、Key、请求历史、模型/候选映射逐行快照与升级前一致；
  - `directoryDigest`（相对路径 + 大小 + SHA-256，仅忽略 SQLite 瞬时 `-wal`/`-shm`）前后一致；
  - 新的 `--output` 路径不存在（不产生新备份）。
  - schema 1→12 与 2→12 两条链都覆盖；首次升级仍断言 `migrated` 且备份非空。
- `tests/browser/migration_test.go` 在真实 2→12 升级安装上直接复验同一不变量：再次执行 `upgrade` 返回 `already_current`、目录摘要不变、未生成备份（本机通过，见 §3）。

### 1.4 保留的既有断言（AC-2、AC-4、AC-6、R3/R4/R6/R7）

- `migration`/`console`/`full-console` 三阶段与 `-quick` 语义未改；`migration-console.mjs` 的 1280/1440/390、登录、租户 `legacy`、两条迁移 Key 的启用/停用契约、`legacy_pending_requests > 0`、390 菜单与横向溢出、升级后新建 Key（201、一次性密钥密码框、3 条含 `upgrade-new-key`）全部保留。
- 旧二进制“备份 → 恢复 → 回滚”、schema 2 兼容路径、受控 loopback 上游与调用计数未改。
- 产品 schema 仍为 12；未改升级/备份/恢复/`serve` 语义；`architecture.json` 未改。

## 2. AC → 持久用例与本地结果

| AC | 持久用例/入口 | 本地结果 |
|---|---|---|
| AC-1 lint 修复前 2 error、修复后 0/0 | `make lint`；`web/tests/speech-design.test.tsx`（11 条） | 修复前 2 errors + 1 warning 退出 1；修复后 0 error/0 warning 退出 0；组件用例通过 |
| AC-2 完整浏览器套件退出 0 | `make browser`（migration + console + full-console） | **待宿主**（本机 loopback 监听被沙箱拒绝）；控制台三视口已由项目浏览器工具在宿主通过 |
| AC-3 旅程核对声明目标 | `TestDeclaredUpgradeTargetContracts`、`migration-contract.test.mjs`、`migration` 阶段日志 | 契约解析 8 个 Go 子用例 + 19 条 Node 用例通过；升级旅程本身**待宿主** |
| AC-4 旧库升级后记录保留 | `migrationJourney` 既有逐行快照 + 首次备份存在性 + 旧 Key 生成 200 | 逻辑保留，**待宿主完整 `make browser` 执行** |
| AC-5 再次迁移幂等 | `TestMigrationUpgradeTargetContracts`（生产 CLI 二次升级）；`migrationJourney` 幂等段 | 定向用例通过（`already_current`、摘要不变、无新备份）；两条链的完整旅程**待宿主** |
| AC-6 控制台/三视口/历史断言保留 | `migration-console.mjs` 原断言 | 断言未删除/未弱化；真实服务三视口控制台旅程经项目浏览器工具通过 |
| AC-7 短门禁与完整门禁分别记录 | `make verify-change`、`make verify` | **待宿主**；本候选因 `Makefile`/`package.json`/`package-lock.json`/`eslint.config.mjs` 命中 `toolchain`，短门禁会拓宽到 `full-quick`，另因 `tests/browser/*.go` 命中 `browser-harness-go` 保留 `go-tests-browser`；不以 `-quick` 替代 |
| AC-8 证据、隔离与范围 | 本目录 `development/evidence/` | 版本、lint 前后日志、定向测试日志已脱敏；测试均用隔离临时目录/端口与受控 loopback 上游（非真实供应商） |

## 3. 本地执行记录（研发环境）

版本：Go `go1.27.4 darwin/arm64`；Node `v26.13.0`；ESLint `v10.16.0`；typescript-eslint `8.74.0`；eslint-plugin-react-hooks `7.1.1`。

| 检查 | 命令 | 结果 | 日志 |
|---|---|---|---|
| lint 修复前 | `make lint` | 退出 1：`speech-design.tsx:107` unused `listError`、`:197` `no-control-regex`、`:162` unused disable warning（2 errors, 1 warning） | `evidence/lint-before.log` |
| lint 修复后 | `make lint` | 退出 0，0 error/0 warning | `evidence/lint-after.log` |
| 契约与目标解析 | `go test ./tests/browser -run 'TestDeclaredUpgradeTargetContracts|TestMigrationUpgradeTargetContracts'` | ok；含 2→12 二次升级幂等（摘要不变、无备份） | `evidence/go-tests-browser-contract.log` |
| Node 迁移契约 | `node --test tests/browser/migration-contract.test.mjs` | 19 passed | `evidence/node-migration-contract.log` |
| CLI 部署契约/幂等 | `go test ./cmd/model-relay -run TestDeploymentContractAndIdempotentUpgradeCLI` | ok | `evidence/go-deployment-contract.log` |
| 选测规则 | `go test ./tests/verify -count=1` | ok（39s） | — |
| 组件与类型 | `make console-test` | 28 个文件、194 条用例通过；错误码与类型检查通过 | `evidence/console-test.log` |
| Node 浏览器工具测试 | `make frontend-test` | 81 passed | `evidence/frontend-test.log` |
| 格式 / vet / 构建 | `make format-check`、`make vet`、`make build` | 均退出 0 | `evidence/vet.log`、`evidence/build.log` |
| 证据清单 | `go run ./tests/evidence` | 313 files，退出 0 | — |
| 模块校验 | `go mod verify` | all modules verified | — |
| 架构边界 | `make architecture-check` | `status: conformant` | `evidence/architecture-check.log` |
| 真实 Go 服务控制台（宿主） | 项目浏览器工具 `run`，scope 390 / default | 390/1280/1440 均 `BROWSER_CONSOLE ... result=passed`，setup `schema=12`，`ok=true` | `evidence/browser-console-journeys.md` |

沙箱限制（非产品失败，详见 `evidence/sandbox-limitations.md`）：研发沙箱禁止绑定 `127.0.0.1:0`，因此 `go run ./tests/browser`、`make verify-change`、`make verify` 中的真实服务/旧库升级旅程在本机无法执行；`go test ./tests/browser` 整包也因 `httptest` 监听被拒而 panic。该限制与本次改动无关，留待宿主固定回归与独立 QA。

## 4. 视觉证据

`visual_evidence=not_applicable`。本单是 Harness/门禁修复：产品布局、样式、主题与正常交互未变；`listError` 仅在设计记录读取失败时显示一条既有错误文案，属于错误路径补充，不改变任何正常态页面。需求与设计未定义视觉验收项，既有浏览器旅程也没有强制该失败态的截图场景。若后续要求该错误态截图，应在真实服务旅程中新增“记录读取失败”的受控场景后再补前后配对。

## 5. 待宿主固定回归/QA 事项

1. 运行 `make verify-change`（预期选测：`full-quick` + `go-tests-browser`；`toolchain` 拓宽到整套快测，`node-lint` 被 `full-quick` 吸收），保留回执；确认 `make lint` 在隔离候选内退出 0。
2. 运行完整 `make verify`（含 `make browser` 完整套件），确认 `BROWSER_PHASE migration/console/full-console` 三阶段 `ok=true`，`migration` 日志为实际 `schema=1->12`、`schema=2->12`，并保留首次备份、幂等与三视口断言。
3. 独立 QA 复验失败覆盖：对已迁移安装以错误 `RELAY_EXPECTED_SCHEMA` 重跑 `node tests/browser/migration-console.mjs`，确认诊断含 `actual`/`expected`。
4. 记录两入口的原始回执、commit、Go/Node/浏览器/ESLint 版本与耗时；不得以短门禁绿色代替完整套件结果。
