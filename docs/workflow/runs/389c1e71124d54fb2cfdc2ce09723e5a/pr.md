# 【Harness修复】恢复音色页 lint 与旧库迁移的完整浏览器门禁

此前固定候选上「文字设计音色」页面有 2 个 ESLint 错误，而完整浏览器升级旅程仍断言旧目标 schema 7，导致短门禁绿、完整浏览器门禁在真实旧库升级旅程的 health 阶段失败，发布方无法用项目固定入口判断升级与数据保留。现在音色页在项目固定 lint 入口上 0 error/0 warning，升级旅程改为核对该版本二进制声明的目标 schema 12；`make verify-change` 与完整 `make browser`（migration → console → full-console）在同一候选上均退出 0，schema 1/2 旧库升级后的身份、历史与映射保留及二次迁移幂等都有真实执行记录。

Closes #188

关联 #110、#184。基线 `0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853`，分支 `workflow/389c1e71124d54fb2cfdc2ce09723e5a`。本单只改项目维护源内的 lint 契约与浏览器升级测试契约，产品 schema 仍为 12，未改变升级、备份、恢复与代理计费语义。

## 改了什么

### 1. 恢复音色页 lint 门禁（AC-1）

- 新增根 `eslint.config.mjs`：flat config，范围仅 `web/src/features/speech-design.tsx`；保留 `no-control-regex` 与 `@typescript-eslint/no-unused-vars` 为 error，并注册 `react-hooks` 以解析既有内联指令；`reportUnusedDisableDirectives: 'warn'`。未关闭规则、未缩小检查范围、无整文件禁用。
- `package.json` / `package-lock.json`：精确锁定 `eslint@10.16.0`、`typescript-eslint@8.74.0`、`eslint-plugin-react-hooks@7.1.1`。
- `Makefile`：新增 `make lint`，打印 Node/ESLint/typescript-eslint/react-hooks 实际版本后执行 `eslint --max-warnings 0`（警告同样失败）；纳入 `verify-gates` 与 `verify-quick-gates`。`console-deps` 的 stamp 改为以 `package-lock.json` 为前置，锁文件变化会强制重新 `npm ci`。
- `web/src/features/speech-design.tsx`：
  - 在设计记录表格上方渲染已捕获的 `listError`（`data-speech-design-list-error`），不再静默显示空表；
  - 用按 Unicode 码点扫描的 `hasControlCharacter` 替代含控制字符的正则，语义保持 C0 + DEL；
  - 删除一条未抑制任何问题的 `react-hooks/exhaustive-deps` 内联禁用指令。
- `web/tests/speech-design.test.tsx`：新增「记录读取失败展示错误」与「显示名含控制字符/超长本地拒绝提交」两条持久用例。
- `tests/change-rules.json`、`tests/verify/change.go`、`tests/verify/change_test.go`：新增 `node-lint` 组并挂到 React 特性选测；`full-quick` 吸收该组避免重复执行；`toolchain` 匹配新增 `eslint.config.mjs`。
- `tests/evidence/main.go`：门禁前后文件摘要显式纳入 `eslint.config.mjs`。

**入口替代关系**：复评包 G112 引用的原始 `eslint.log` 及其入口未随材料交付，基线维护源也没有 ESLint 实现，因此 `make lint` 是项目固定入口替代原始入口；锁定版本与最小范围已写入 [tests/README.md](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/tests/README.md)，不声称与原始规则集等价。

### 2. 升级旅程核对“该版本声明的目标”（AC-3）

- `tests/browser/migration.go`：构建候选二进制后执行 `deployment-contract`，用 `declaredUpgradeTarget` 校验 `storage.init_schema` 为正整数且属于 `storage.serve_schemas`，并与同一次构建的 `relay.CurrentSchema` 做同源一致性核对；旅程不再硬编码 7/8/12 作为期望值。
- `tests/browser/migration-console.mjs`：删除 `assert.equal(diagnostic.schema, 7)`，改为消费注入的 `RELAY_EXPECTED_SCHEMA` 并调用 `verifyStorageSchema(expected, health)`；失败消息同时给出 `actual` 与 `expected`。
- `tests/browser/migration-contract.mjs`：新增 `declaredSchema`（拒绝缺失、空、0、负数、小数、非数字）与 `verifyStorageSchema`；Key 集合契约注释去掉版本号。
- 清理陈旧文案：`schema7`、`schema 7`、`schema3`、`schema=%d->8` 改为实际 `from -> 声明目标`。
- 相邻行为保持：schema 2 兼容夹具仍按自身声明目标 2 工作，旧二进制「备份 → 恢复 → 回滚」路径断言未改。

### 3. 再次迁移幂等与首次备份（AC-4、AC-5）

- 首次正式升级断言 `result=migrated`、`from_schema=fromSchema`、`schema=declared`，并断言备份文件存在且非空。
- 首次升级与逐行快照之后、控制台新建 Key 之前，对同一安装再执行正式 `upgrade`：断言 `already_current`、`from_schema == schema == declared`、管理员/应用 Key/请求历史/模型映射逐行不变、`directoryDigest` 不变（仅忽略 SQLite 瞬时 `-wal`/`-shm`）、新 `--output` 路径不存在（未产生新备份）。
- schema 1→12 与 schema 2→12 两条链都覆盖。

### 4. 保留的真实服务与视口断言（AC-2、AC-6）

`migration`/`console`/`full-console` 三阶段与 `-quick` 语义未改；`migration-console.mjs` 的 1280/1440/390 视口、登录、`legacy` 租户、两条迁移 Key 的启用/停用契约、`legacy_pending_requests > 0`、390 菜单与无横向溢出、升级后新建 Key（201、一次性密钥密码框、3 条含 `upgrade-new-key`）全部保留，仅替换目标取值与文案。

## 如何验证

在同一候选工作区依次执行项目固定入口：

```bash
make lint           # 音色页 lint，期望 exit 0，0 error/0 warning
make verify-change  # 短门禁，期望 exit 0
make browser        # 完整浏览器套件，期望 migration/console/full-console 均 ok=true
```

实际执行结果（本候选）：

| 入口 | 命令/回执 | 关键结果 |
|---|---|---|
| lint（红） | 同一规则集检查基线 `0b1e810` 的 `speech-design.tsx` | 2 errors + 1 warning，exit 1：`:107` 未使用 `listError`、`:197` `no-control-regex`、`:162` 未使用禁用指令 |
| lint（绿） | `make lint`（eslint 10.16.0 / typescript-eslint 8.74.0 / react-hooks 7.1.1，Node v26.13.0） | exit 0，0 error/0 warning；固定回归 `full-quick` 内同入口亦 exit 0 |
| 短门禁 | `go run ./tests/verify -change` → `test-results/verification/20261205T070209Z-561078214` | exit 0；选测 `full-quick` 434232 ms + `go-tests-browser` 20087 ms；`GATE_END exit=0 failed_commands=0`；源摘要前后一致 `b0dd1602…` |
| 完整浏览器 | 宿主原候选工作区 `make browser` → `test-results/issue188-full-browser-20261205T074848705679Z` | exit 0，417.017807 s；`migration` 14975 ms、`console` 305745 ms、`full-console` 95374 ms 均 `ok=true`；前后 713 件源文件 sha256 一致 `b4ff5a20…` |
| 代码审阅 | 同版候选 `f48ab548…`（增量） | `architecture_model_status=no_findings`，regressions/advisories/unresolved 均为 0，`source_unchanged=true` |

版本：Go `go1.27.4 darwin/arm64`、Node `v26.13.0`、npm `11.20.0`、Chromium `Google Chrome for Testing 147.0.7727.15`；所有浏览器旅程使用隔离临时目录/端口与受控 loopback 上游，标注 `controlled_http_not_supplier`（非真实供应商）。

迁移阶段实际通过行（两条旧库链）：

```text
PASS migrated schema=1->12 native identity/keys/pending-history viewport=1280/1440/390
PASS migrated schema=1->12 React console created a new Key after upgrade
PASS production CLI migration schema=1->12 exact legacy UI seed, identity/history/mapping conservation, idempotent re-upgrade and native console
PASS migrated schema=2->12 native identity/keys/pending-history viewport=1280/1440/390
PASS migrated schema=2->12 React console created a new Key after upgrade
PASS production CLI migration schema=2->12 exact legacy UI seed, identity/history/mapping conservation, idempotent re-upgrade and native console
PASS exact legacy UI compatibility migration baseline=85f6d17c… schema=1->2 aliases=2 keys=2 historical_requests=2 controlled_posts=4; schema2 test-only entry, old-binary rollback retains pre-upgrade identities
```

补充定向检查（同一候选）：Node 迁移契约单测 19/19 通过（含 `actual=13 expected=12`、缺失为 `actual=undefined`）；Go `declaredUpgradeTarget` 表驱动 8 个子用例 + 升级目标 2 个用例通过（schema 2 兼容期望 2，生产期望 `relay.CurrentSchema`）；音色组件测试 11/11；前端工具测试 81 passed；`make console-test` 28 个文件、194 条用例通过；格式、vet、构建与架构检查均退出 0。

证据链接（分支 `workflow/389c1e71124d54fb2cfdc2ce09723e5a`）：

- 独立验收报告：[qa/report.md](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/report.md)
- 验收矩阵：[qa/acceptance-matrix.md](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/acceptance-matrix.md)
- lint 红/绿：[lint-red-green.log](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/evidence/lint-red-green.log)、[lint.log](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/evidence/lint.log)
- 短门禁回执摘要：[fixed-verify-change-receipt.md](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/evidence/fixed-verify-change-receipt.md)
- 完整浏览器原始日志（sha256 `58ba5b68…`）：[full-browser.log](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/evidence/full-browser.log)、[receipt.json](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/evidence/full-browser-receipt.json)、[摘要](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/evidence/full-browser-summary.md)
- 迁移契约：[Node 19/19](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/evidence/node-migration-contract.log)、[Go 8+2](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/evidence/go-migration-contract.log)、[CLI 契约/幂等](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/evidence/go-deployment-contract.log)
- 音色组件测试：[speech-design-component.log](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/evidence/speech-design-component.log)
- 研发实现记录：[development/implementation.md](https://github.com/big91987/model-relay/blob/workflow%2F389c1e71124d54fb2cfdc2ce09723e5a/docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/development/implementation.md)

## 说明与限制

- **lint 入口为项目固定替代入口**：G112 的原始 `eslint.log` 未随材料交付，`make lint` 使用锁定版本与最小可复现范围（仅音色页），可与原始入口比较的是“同样能看见并阻止这两项错误”，不是规则集等价。
- **短门禁范围被工具链规则拓宽**：本候选改动命中 `toolchain`，`make verify-change` 选测为 `full-quick` + `go-tests-browser`。这是选测规则的正常结果，不是把短门禁改造成完整门禁；`full-quick` 本身仍包含 go-tests-verify、node-frontend、node-react-components、node-lint、node-test-files-matched 与三视口 `browser-console-quick`，既有检查未被跳过。
- **`make verify` 包装入口未重跑**：其与本单直接相关的组成部分 `make browser` 已由宿主实际执行并退出 0；其余组不在本单改动面，固定回归已覆盖受影响分组。后续发布门禁会自然覆盖完整包装入口。
- **AC-3.2 端到端故障注入未执行**：QA 与研发环境均无 loopback 监听条件；同一 `verifyStorageSchema` 的失败分支已由 Node 单测覆盖（`actual=13 expected=12`、缺失为 `actual=undefined`），旅程启动即消费该声明值，缺失即失败。
- **真实供应商未验证**：私有真实供应商组按固定回执全部 `not_run`（`private_config_absent`）；本单只使用受控 loopback 夹具，不冒充供应商联调。
- **视觉证据不适用**：产品正常态布局、样式、主题与交互未变；唯一用户可见变化是设计记录读取失败时显示一条既有错误文案，属于错误路径补充，已由组件测试覆盖（11/11），没有正常态改动前后截图。
- **未改产品数据/升级语义**：产品 schema 仍为 12；完整浏览器运行前后源清单 713 件一致，运行没有改写候选文件，测试仅使用隔离临时目录/端口，未触碰用户已配置的上游或数据。

## 待确认事项

- 本 PR 目前为草稿，等待平台推送分支并创建/更新 PR；合并需维护方审核，本文不声称已合并或已发布。
- 如维护方要求，可在下一次完整发布门禁中重跑 `make verify` 包装入口，并补一次受控环境下的 `RELAY_EXPECTED_SCHEMA` 端到端失败注入；两者均为补充观察，不影响本单已完成的门禁修复结论。
