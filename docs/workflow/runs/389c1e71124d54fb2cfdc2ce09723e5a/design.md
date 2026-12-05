# 设计方案：恢复音色页面 lint 与旧库迁移的完整浏览器门禁（Issue #188）

- Run：`389c1e71124d54fb2cfdc2ce09723e5a`；节点 design；执行 4；日期 2026-12-05
- 基线：`0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853`（prepare 回执 head；分支 `workflow/389c1e71124d54fb2cfdc2ce09723e5a`）
- 需求：同目录 `requirements.md`（执行 3；AC-1～AC-8、R1～R9）。本文直接引用原验收条件编号，只补设计引入的验证风险，不重写验收标准。
- 结论：**Ready for Development**。局部变更：不新增进程、接口、权限域或存储 schema（保持 12），不改变升级/备份/回滚语义。改动集中在两处门禁契约（lint 入口、升级旅程目标取值）、幂等检查与对应测试；产品功能不变。

## 1. 设计结论

1. **固定 lint 入口 = 项目自有 `make lint`**：锁定 `eslint@10.16.0`、`typescript-eslint@8.74.0`、`eslint-plugin-react-hooks@7.1.1`，配置在根 `eslint.config.mjs`，检查范围明确为 `web/src/features/speech-design.tsx`。复评包原始入口（`eslint.log`）未随材料交付、当前维护源也没有对应实现；按需求 §7.1 建立“锁定版本、范围最小可复现”的固定入口，并在实施记录中注明替代关系与版本差异（R8、AC-1）。
2. **两项真实错误按代码修复**：`listError` 被赋值但从未渲染 → 在设计记录区渲染列表读取错误；`no-control-regex` → 用按 Unicode 码点扫描的辅助函数替代 `/[\u0000-\u001f\u007f]/`。不关闭规则、不缩小规则集、不整文件禁用。
3. **lint 纳入固定门禁**：`make lint` 加入 `verify-gates` 与 `verify-quick-gates`；`tests/change-rules.json` 新增 `node-lint` 组并加入 `react-features` 规则，使音色页改动在短门禁也会跑 lint。`--max-warnings 0`，警告不能冒充通过。
4. **升级旅程的期望 schema 只有一个来源**：由候选二进制自己的 `deployment-contract` 输出读取 `storage.init_schema`，校验它被 `storage.serve_schemas` 包含，再经环境变量交给 `migration-console.mjs`。旅程断言 `/healthz.storage_schema` 等于该声明值，错误信息同时给出实际值与期望值；旅程中不再出现独立写死的 7/8/12（R1、AC-3）。
5. **幂等检查放在首次升级之后、控制台新建 Key 之前**：用同一正式 `upgrade` CLI 对已升级安装再执行一次（新的 `--output` 路径），断言 `already_current`、`from_schema == schema == 声明目标`、逐行快照不变、`relay.db` 内容摘要不变、未生成新备份；随后才启动服务并跑控制台旅程。schema 1→12 与 2→12 两条链都覆盖（R5、AC-5）。
6. **保留既有真实服务、三视口与历史断言不变**：只替换目标取值与陈旧文案，不删除 `migration`/`console`/`full-console` 任一阶段、不削弱 `migration-console.mjs` 的 Key/历史/溢出断言（R3、R4、R6、R7、AC-2、AC-6）。
7. **同步清理陈旧回执文案**：`schema7`、`schema 7`、`schema3`、`schema=%d->8` 改为实际 `from -> 声明目标`，回执不再误导发布方（AC-3.3）。
8. **架构边界无变化**：`architecture.json` 已存在且与项目一致；新增文件不进入 `cmd`/`internal`/`web/src` 的模块边界，无需修改（§11）。

## 2. 基线核对事实（`0b1e810`，设计落点依据）

| 事实 | 证据 | 设计含义 |
|---|---|---|
| 当前存储目标是 12 | `internal/relay/store.go:209` `const CurrentSchema = 12`；`currentSchema = CurrentSchema` | 声明目标由候选二进制输出，不再有第二个字面量 |
| 部署契约从常量生成 | `cmd/model-relay/main.go:64`：`init_schema=CurrentSchema`、`serve_schemas=[CurrentSchema]`、`upgrade_from=[1..11]` | 可执行 `deployment-contract` 取得单一来源 |
| 旅程仍断言 7 | `tests/browser/migration-console.mjs:26` `assert.equal(diagnostic.schema, 7)`；65/71/74 行 `schema7`/`schema 7` | 新夹具以 12 打开，`make browser` 必在 `health-1280` 失败 |
| 迁移日志写死 `->8` | `tests/browser/migration.go:394` `schema=%d->8` | 改为输出实际目标 |
| 正式升级已支持 1/2→12 并逐行比较 | `tests/browser/migration.go:340-366`，`relay.CurrentSchema` 断言、`queries` 快照、模型映射比较 | 复用；补备份存在性、`from_schema` 与幂等 |
| 幂等语义已实现 | `internal/relay/upgrade.go:202` `already_current`（同一事务做完整性检查，返回前不备份） | 直接以正式 CLI 验证，不改升级实现 |
| 短门禁不跑旧库旅程 | `tests/change-rules.json` `react-features` → `node-react-components` + `browser-console-one-width`（`-quick`） | 新增 lint 组；旧库旅程仍只在完整门禁 |
| 项目无 ESLint 入口 | 根 `package.json`/`Makefile`/工作流无 ESLint；仅历史 `eslint-disable` 注释 | 需建立锁定入口；原始复评入口不可得（需求 §7.1） |
| 两项 lint 错误可复现（设计期只读探针） | 临时目录 ESLint 10.16.0 + typescript-eslint 8.74.0：`listError`（`:107`）与 `no-control-regex`（`:197`） | 规则集与版本按此锁定 |
| 插件接管后内联指令需可解析 | 同一探针：未注册 `react-hooks` 时 5 条内联 `eslint-disable` 报“Definition for rule … was not found” | 配置注册插件并启用 `exhaustive-deps`；清理唯一未使用的禁用指令 |
| 依赖安装入口已存在 | `Makefile console-deps`：`npm ci --ignore-scripts --no-audit --no-fund --cache .cache/npm`，stamp 文件 `.console-deps.stamp` 被 gitignore | lint 依赖走锁定 `package-lock.json`；stamp 需随锁文件失效 |
| 测试隔离资产已存在 | `migrationJourney` 使用临时根目录、旧二进制 `git archive`、loopback 受控上游、`isolatedService` | 幂等检查复用同一安装目录与受控上游，不新增供应商调用 |

## 3. 变更落点

| 文件 | 变更 | 对应 |
|---|---|---|
| `web/src/features/speech-design.tsx` | 渲染 `listError`；控制字符判定改为码点扫描 | AC-1、R8 |
| `eslint.config.mjs`（新增，仓库根） | 锁定解析器/插件与规则，范围 `web/src/features/speech-design.tsx` | AC-1 |
| `package.json`、`package-lock.json` | 精确版本新增 3 个 devDependency | AC-1、R8 |
| `Makefile` | 新增 `lint` 目标；加入 `verify-gates`、`verify-quick-gates`；`console-deps` stamp 以 `package-lock.json` 为前置 | AC-1、AC-7 |
| `tests/change-rules.json` | 新增 `node-lint` 组；`react-features` 加入该组；`toolchain` 匹配新增 `eslint.config.mjs` | AC-7 |
| `tests/verify/change.go`、`change_test.go` | `node-lint` 被 `full-quick` 吸收；更新 `react_feature` 选测期望 | AC-7 |
| `tests/evidence/main.go` | 把 `eslint.config.mjs` 纳入门禁前后不变的文件摘要 | AC-8 |
| `tests/browser/migration.go` | 读取部署契约、传声明目标、幂等与备份检查、日志目标 | AC-3、AC-4、AC-5 |
| `tests/browser/migration-console.mjs` | 用声明目标断言健康值；清理陈旧文案 | AC-3、AC-6 |
| `tests/browser/migration-contract.mjs`、`migration-contract.test.mjs` | 声明目标解析、健康值核对与失败用例 | AC-3 |
| `tests/browser/migration_test.go` | 契约解析单测 | AC-3 |
| `web/tests/speech-design.test.tsx` | 列表读取错误展示与显示名校验回归 | AC-1 相邻行为 |
| `tests/README.md` | 记录固定 lint 入口、范围与选测变化 | AC-1、AC-7 |

## 4. Lint 门禁设计（AC-1、R8）

### 4.1 入口、版本与范围

- **入口**：`make lint`。目标先依赖 `console-deps`（`npm ci --ignore-scripts`），再执行 ESLint；同时打印 `node`、`eslint`、`typescript-eslint` 实际版本，供回执记录（AC-1 的“命令、配置、版本一并写入回执”）。
- **版本**（精确锁定，写入 `package.json`/`package-lock.json`）：`eslint@10.16.0`、`typescript-eslint@8.74.0`（含 parser/plugin）、`eslint-plugin-react-hooks@7.1.1`。三者与既有 `typescript@5.9.3` 的 peer 范围兼容（设计期已用同版本在临时目录复现）。
- **配置**：根 `eslint.config.mjs`（flat config），`files` 仅为 `web/src/features/speech-design.tsx`；不启用类型感知规则，不需要 `parserOptions.project`。
- **范围说明（替代关系）**：复评包 `eslint.log` 与其入口未交付，当前维护源无 ESLint。按需求 §7.1 建立最小可复现入口；实施记录写明“项目固定入口替代复评原始入口”、锁定版本与范围，不声称与原始规则集等价。入口范围不因追求全绿而扩大，也不修复本单之外的其他页面。

### 4.2 规则与失败语义

```js
// 摘要：仅列关键规则
rules: {
  'no-control-regex': 'error',
  'no-unused-vars': 'off',
  '@typescript-eslint/no-unused-vars': ['error', {argsIgnorePattern: '^_', varsIgnorePattern: '^_', caughtErrors: 'none'}],
  'react-hooks/exhaustive-deps': 'error', // 注册插件以解析既有内联指令；基线无未禁用告警
}
```

- 目标命令：`eslint --max-warnings 0 web/src/features/speech-design.tsx`；退出码非 0 即门禁失败，警告同样失败。
- 设计期探针结果（同版本、同规则）：修复前 **2 errors**（`:107` `listError`、`:197` `no-control-regex`）**+ 1 warning**（`:162` 未使用的 `eslint-disable-next-line react-hooks/exhaustive-deps`）；修复后 **0 error / 0 warning**。该 warning 来自内联指令本身，不属于被关闭的规则；实施时删除这条未抑制任何问题的指令（不是“整文件禁用”，也不放宽规则）。
- 不启用 `react-hooks/rules-of-hooks`：它会把页面内普通事件处理函数 `useVoice`（`:361`）误判为 Hook，产生与本次两项错误无关的命名冲突；本入口的目标是复现并防止原两项错误回归，额外规则不纳入本单规则集（记录于实施记录，避免被误读为关闭相关规则）。
- 相邻检查不被替换：`format-check`、`vet`、`build`、`console-test`、`frontend-test`、Go 测试保持原样；lint 只是新增一步。

### 4.3 代码修复（行为保持不变或只做补充）

1. `listError`：在设计记录表格上方渲染
   `{listError ? <div className="error" data-speech-design-list-error>{listError}</div> : null}`。
   这是把已捕获的列表读取错误真正呈现给用户，不改 API、状态机或提交路径。
2. 控制字符：新增模块级辅助函数并按码点判断，语义与 `/[\u0000-\u001f\u007f]/` 等价（C0 控制字符与 DEL）：
   ```ts
   function hasControlCharacter(value: string): boolean {
     return [...value].some(character => {
       const code = character.codePointAt(0) ?? 0;
       return code <= 0x1f || code === 0x7f;
     });
   }
   ```
   提交校验改为 `hasControlCharacter(displayName)`；服务端校验不变。

### 4.4 工具链一致性

- `Makefile`：`lint` 加入 `.PHONY`；`verify-gates` 与 `verify-quick-gates` 各增加 `$(MAKE) lint`（位于 `format-check` 之后、`build`/`vet` 之前），使完整与快测入口都覆盖 lint。
- `console-deps` 的 stamp 改为以 `package-lock.json` 为前置的文件目标：锁文件比 stamp 新时重新 `npm ci`，避免新增依赖后旧 stamp 跳过安装。
- `tests/change-rules.json`：新增
  `"node-lint": {"commands": [["make","lint"]], "needs_node_deps": true, "budget_ms": 180000}`；
  `react-features` 组加入 `node-lint`；`toolchain` 的 `match` 增加 `"eslint.config.mjs"`。
- `tests/verify/change.go`：`full-quick` 已通过 `verify-quick-gates` 覆盖 lint，选测时把 `node-lint` 加入被吸收组列表，避免重复执行。`tests/verify/change_test.go` 的 `react_feature` 期望加入 `node-lint`。
- `tests/evidence/main.go`：显式文件清单加入 `eslint.config.mjs`，使门禁前后摘要覆盖新增的 lint 契约（否则该文件变化不会被证据发现）。

## 5. 升级旅程的“声明目标”设计（AC-3、R1）

### 5.1 单一来源与校验

- 在 `migrationJourney` 构建候选二进制后执行一次 `candidate deployment-contract`，解析：
  ```json
  {"storage":{"init_schema":12,"serve_schemas":[12],"upgrade_from":[1,2,...,11]}}
  ```
- Go 侧纯函数 `declaredUpgradeTarget([]byte) (int, error)`：要求 `init_schema` 为正整数且包含在 `serve_schemas` 中；否则失败并给出契约字段名（不含敏感数据）。再以 `declared == relay.CurrentSchema` 做同源一致性核对（二者都来自同一候选构建，不是新字面量），不一致时立即失败。
- 该值用于：首次升级结果断言（`result.Schema == declared`、`result.FromSchema == fromSchema`）、幂等断言、控制台健康值断言与日志。
- 保留 schema 2 兼容夹具的声明目标 2：它继续由 `tests/browser/schema2` 自己的 `Upgrade()` 语义决定，不被改成 12（AC-3 相邻行为）。

### 5.2 传递给控制台旅程与失败信息

- `migration.go` 启动 `migration-console.mjs` 时注入：
  - `RELAY_EXPECTED_SCHEMA=<declared>`（必需）
  - `RELAY_MIGRATION_FROM=<fromSchema>`（用于日志显示实际 `from -> target`）
- `migration-contract.mjs` 新增并复用：
  - `declaredSchema(raw)`：缺失/空/非正整数 → 抛出明确错误（旅程缺少声明目标即失败，防止静默跳过）。
  - `verifyStorageSchema(declared, health)`：`assert.equal(health?.storage_schema, declared)`，断言消息同时包含实际值与期望值；`migration-console.mjs` 与 `migration-contract.test.mjs` 执行同一函数。
- `migration-console.mjs` 不再出现 `assert.equal(diagnostic.schema, 7)`；健康值先写入 `diagnostic.schema`，再用声明目标核对，失败诊断包含 `schema` 与期望值，且不输出密码/密钥。

### 5.3 陈旧文案

- `migration-console.mjs`：`schema7` → ``schema=${expected}``；注释中的 “current schema (7)” 改为“候选声明的当前 schema”；`schema3` → `schema=${expected}`。
- `migration.go:394`：`schema=%d->8` → `schema=%d->%d`（`fromSchema` → `declared`）。
- `migration-contract.mjs` 的 “schema4 Key collection” 注释改为不带版本号的“当前 Key 集合契约”。

### 5.4 失败覆盖（AC-3.2）

- `migration-contract.test.mjs` 增加用例：一致通过；`declared=12` / `health=13` 失败且消息含 `12` 与 `13`；`storage_schema` 缺失失败；`declaredSchema` 拒绝 `undefined`、`''`、`'abc'`、`'0'`、`'12.5'`，接受 `'12'`。
- `migration_test.go` 增加 `declaredUpgradeTarget` 表驱动用例：合法契约、缺 `init_schema`、`init_schema` 不在 `serve_schemas`、JSON 损坏。
- 旅程本身严格消费该值：若契约/健康值不一致，`verifyStorageSchema` 抛错 → `migration` 阶段 `ok=false`、`make browser` 非 0。QA 可在已迁移安装上手动以错误 `RELAY_EXPECTED_SCHEMA` 重跑 `node tests/browser/migration-console.mjs` 复现失败诊断（不新增测试专用旁路）。

## 6. 幂等与备份检查设计（AC-4、AC-5）

### 6.1 落点与顺序（schema 1→12、2→12 每条链）

1. `restore` 回滚归档到独立 `production-schema<from>` 目录（schema 2 链先经兼容入口升到 2）。
2. 候选 `upgrade` → 断言 `migrated`、`FromSchema == fromSchema`、`Schema == declared`；断言首次备份文件存在且非空。
3. 逐行快照比较管理员凭据、应用 Key、请求历史与模型/候选映射（沿用既有 `queries` 与 `models`/`route_candidates` 查询）。
4. **幂等**：对同一目录再执行 `candidate upgrade --output <新路径>`，断言：
   - `result=already_current`，`from_schema == schema == declared`；
   - 上述逐行快照与第 3 步一致；
   - 数据目录内容摘要与第 3 步后一致（见 6.2）；
   - 新 `--output` 路径不存在（`os.IsNotExist`），即不产生新备份。
5. 启动真实服务（in-process 生产 handler + 隔离 SQLite + 受控 loopback 上游），旧 Key 完成一次受控生成 200（因此“再升级后仍能读历史并生成”由第 4 步之后的断言覆盖）。
6. 运行 `migration-console.mjs`（注入声明目标），保留三视口与新建 Key 旅程。

### 6.2 数据目录摘要

- 遍历安装目录，对每个常规文件计算 `相对路径 + 大小 + SHA-256` 并排序汇总；忽略 SQLite 瞬时伴随文件 `-wal`、`-shm`（可由打开/关闭自动创建删除），`relay.db`、密钥文件与锁文件均参与。
- 依据：`already_current` 路径只打开只读连接并做 `integrity_check`，不写事务、不备份；打开 WAL 库不应改变 `relay.db` 内容。若摘要变化，说明第二次执行改写了数据目录，旅程失败。

### 6.3 覆盖与不削弱

- 两条链都执行幂等检查；首次升级仍返回 `migrated` 并产生备份（R5 相邻行为）。
- 既有旧二进制“备份 → 恢复 → 回滚”路径、schema 2 兼容路径、`calls` 计数断言保持原样。

## 7. 保留的既有断言（R3、R4、R6、R7、AC-2、AC-6）

- `tests/browser/main.go` 三个阶段 `migration` → `console` → `full-console` 不变；`-quick` 仍只跑 console。
- `migration-console.mjs` 的 1280/1440/390 视口、登录、租户 `legacy`、Key 集合契约（`verifyMigratedKeys`：2 条、enabled/disabled）、`legacy_pending_requests > 0`、390 菜单与横向溢出、升级后新建 Key（201、密码框、3 条含 `upgrade-new-key`）全部保留；仅目标取值与文案变化。
- `console.mjs` 与其他 journeys 不改动。
- 受控 loopback 上游继续显式标注“非真实供应商”；不新增真实厂商调用条件（AC-8）。

## 8. 失败处理、隔离与证据

- 所有迁移/服务/浏览器进程继续使用 `os.MkdirTemp` 独立目录与临时端口；不触碰用户配置的上游或数据。
- 部署契约缺失/非法、健康值不一致、幂等改写、未生成备份均为显式错误，阶段 `ok=false`。
- 回执与日志只含版本、schema 数字、阶段、计数；不含 Admin 密码、Key 明文、加密密钥与本机路径；诊断复用 `sanitized()` 脱敏。
- 实施记录（`implementation.md`）记录：lint 入口替代关系与版本、修复前后原始 lint 日志（脱敏）、`make verify-change` 与 `make verify` 的命令/退出码/耗时/版本、完整套件 `BROWSER_PHASE` 行、以及“短门禁因 toolchain 改动拓宽到 full-quick”的事实（不是把短门禁改造成完整门禁）。

## 9. 与验收条件的对应

| 验收 | 设计落点 | 持久化验证（研发执行，QA 复验） |
|---|---|---|
| AC-1 lint 入口退出 0，修复前复现 2 个 error | §4.1–4.3 | `make lint` 修复前/后原始日志；`web/tests/speech-design.test.tsx` 覆盖错误展示与显示名校验；配置/范围 diff |
| AC-2 完整浏览器套件退出 0 | §6、§7 | `make browser` 的 `BROWSER_PHASE migration/console/full-console ok=true` 原始日志 |
| AC-3 旅程核对声明目标 | §5 | `migration-contract.test.mjs`、`migration_test.go`、`migration` 阶段日志；`/healthz` 实际 12 |
| AC-4 旧库升级后记录保留 | §6.1 步骤 1–3、5 | 既有逐行快照 + 新增备份存在性；旧 Key 生成 200 |
| AC-5 再次迁移幂等 | §6.1 步骤 4 | `already_current`、快照/摘要不变、无新备份；两条链 |
| AC-6 控制台/三视口/历史断言保留 | §7 | `migration-console.mjs` 原断言全保留 |
| AC-7 短门禁与完整门禁分别记录 | §4.4、§8 | `make verify-change`、`make verify` 各自回执与版本 |
| AC-8 证据、隔离与范围 | §8 | 临时目录/端口、脱敏、无真实供应商依赖 |

## 10. 验证计划（研发执行；QA 独立复验）

1. **lint 修复前**：更新依赖与配置后运行 `make lint`，保存退出 1、2 errors（`speech-design.tsx:107`、`:197`）与 1 warning 的原始日志。
2. **lint 修复后**：完成 §4.3 修改与未使用禁用指令清理，`make lint` 退出 0、0 error/0 warning；保存原始日志与 diff（规则未放宽、范围未缩小）。
3. **单测**：`node --test tests/browser/migration-contract.test.mjs`、`go test ./tests/browser`（契约解析与迁移目标契约）、`make console-test`（含 speech-design 组件测试）。
4. **短门禁**：`make verify-change`（本候选因 `Makefile`/`package-lock.json`/`eslint.config.mjs` 命中 toolchain/fallback，会拓宽到 `full-quick`；如实记录，不替换为 `-quick`）。
5. **完整门禁**：`make verify`（含 `make browser` 完整套件），记录 `migration` 阶段实际 `from -> 12`、三阶段 `ok=true`、三视口与新建 Key 断言。
6. **失败覆盖抽查**：以错误 `RELAY_EXPECTED_SCHEMA` 对已迁移安装重跑控制台旅程，确认失败诊断含实际/期望值（不影响正式回执）。
7. 证据写入 `implementation.md`，脱敏；QA 用同一候选与固定入口复验。

## 11. 架构核对

- `architecture.json` 存在且与项目一致：`relay` 拥有 `internal/relay/*.go`，`console-features` 拥有 `web/src/features/**`，`console-build` 拥有 `web/scripts/**`。
- 本单不新增模块、不改变依赖方向：音色页仍是 `console-features`（只依赖 shared）；`tests/`、根 `eslint.config.mjs` 不在架构源码模块内；`Makefile`/依赖/选测规则属于工具链。**无需修改 `architecture.json`**。
- `make architecture-check` 仍由完整门禁执行；lint 是独立检查，不替代架构规则。

## 12. 风险与开放问题

1. **原始 lint 入口不可得**：以项目固定入口替代，实施记录必须写明替代关系与版本；不宣称规则集与原复评入口一致。
2. **新增依赖改变短门禁范围**：`package.json`/`package-lock.json` 命中 `toolchain`，`verify-change` 会拓宽到 `full-quick`；这是规则设计的结果，需在回执中说明并接受，不得据此删除既有检查或降低覆盖。
3. **依赖可用性**：`make lint` 需要 `npm ci` 能取得锁定包；与现有 console 构建/archcheck 相同的网络前提，失败即门禁失败，不静默跳过。
4. **幂等摘要的瞬时文件**：仅忽略 `-wal`/`-shm`；若实测出现其他瞬时文件被写入安装目录，按真实改写处理并记录，不扩大忽略范围来换绿。
5. **完整套件时长**：`make verify` 仍受既有 25 分钟门级预算；新增步骤（一次 CLI upgrade + 摘要）耗时可忽略。逼近上限时如实记录失败/取消，不视为通过。
6. **内联禁用指令清理**：删除的是未抑制任何问题的 `exhaustive-deps` 指令；若保留会产生 warning，`--max-warnings 0` 下必须处理，处理方式是删除该指令而非关闭规则。
7. **范围最小化的可评审性**：lint 配置只覆盖音色页是有意的最小可复现范围；若独立 QA 要求更广覆盖，应作为后续任务新增规则与真实修复，不在本单扩大范围或关闭规则。

## 13. 交研发执行顺序

1. 更新依赖与 `eslint.config.mjs`，新增 `make lint` 与 `console-deps` stamp 修正；运行并保存修复前日志。
2. 修复 `speech-design.tsx` 两处并清理未使用禁用指令；补充组件测试；确认 `make lint` 0/0。
3. 改 `migration.go`（契约读取、声明目标传递、`from_schema`、备份存在性、幂等与摘要、日志）与 `migration-console.mjs`/`migration-contract.mjs`；补 Go/Node 单测。
4. 更新 `tests/change-rules.json`、`tests/verify/change.go`/`change_test.go`、`tests/README.md`。
5. 运行 §10 的检查，`implementation.md` 记录命令、版本、退出码、耗时与脱敏原始日志；交回归与独立 QA。
