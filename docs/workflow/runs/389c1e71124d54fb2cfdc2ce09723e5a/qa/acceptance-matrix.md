# Issue #188 独立验收矩阵（QA 执行 8，终版）

- 候选：基线 `0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853` + 本工作区未提交改动；与固定回归执行 6 的候选源摘要 `b0dd1602…` 一致；源文件 mtime 均早于固定回归开始（本机 14:59 前），QA 仅写 `docs/.../qa/` 与 `test-results/`。
- 固定回归回执：`test-results/verification/20261205T070209Z-561078214`（exit 0；full-quick + go-tests-browser）。
- 完整浏览器回执（宿主，本单专用）：`test-results/issue188-full-browser-20261205T074848705679Z`（`make browser` exit 0，417.017807s；日志 sha256 `58ba5b68…`，已归档为 `evidence/full-browser.log`）。
- 证据缩写：R=固定回归回执；F=宿主完整浏览器回执；L=QA 独立命令；B=项目浏览器工具；S=源码/配置审阅；U=单测/契约。

| ID | 基线要求 | 角色/范围 | 起始状态 | 连续步骤/命令 | 最终事实 | 证据类型 | 结果 | 证据位置 |
|---|---|---|---|---|---|---|---|---|
| AC-1.1 | 修复前固定入口复现 2 个 error | 维护者/音色页 | 基线文件 `0b1e810` 内容 | 用与 `make lint` 相同规则集的复现配置检查基线文件 | 2 errors（`:107` unused `listError`、`:197` `no-control-regex`）+1 warning，退出 1 | Contract | Pass（独立复现） | `evidence/lint-red-green.log` |
| AC-1.2 | 修复后同一入口退出 0、0 error | 维护者/音色页 | 候选工作区 | `make lint`（eslint 10.16.0 / typescript-eslint 8.74.0 / react-hooks 7.1.1） | 退出 0，0 error/0 warning；固定回执 full-quick 内同入口亦退出 0 | L + R | Pass | `evidence/lint.log`；R |
| AC-1.3 | 规则未放宽、范围未缩小、无整文件禁用 | 维护者 | 候选 diff | 审阅 `eslint.config.mjs` 与 `speech-design.tsx` diff | 两项规则保持 error；范围仍仅该文件；仅删一条未抑制问题的行内 disable；`--max-warnings 0` | Static Review | Pass | `eslint.config.mjs`；diff |
| AC-1.4 | 相邻检查不被替换 | 维护者 | 固定门禁 | 审阅 `Makefile` 目标链 | lint 为新增步骤；format/vet/test/build/frontend-test/console-test 保留 | S + R | Pass | `Makefile`；R |
| AC-2.1 | `make browser` 完整套件退出 0，三阶段 ok=true | 维护者/真实服务 | 迁移后的安装 | 宿主原候选工作区 `make browser` | exit 0，417.017807s；`migration` 14975ms、`console` 305745ms、`full-console` 95374ms 均 `ok=true`；日志 sha256 与 receipt 一致；源清单 713 件前后 sha256 一致 | UI-E2E | Pass | `evidence/full-browser.log`、`evidence/full-browser-receipt.json` |
| AC-2.2 | console 阶段三视口通过 | 维护者/真实服务 | 新夹具 schema 12 | 宿主完整套件 + 项目浏览器工具 | 1280/1440/390 `BROWSER_CONSOLE ... result=passed`；`BROWSER_PHASE console ok=true` | UI-E2E | Pass | `evidence/full-browser.log` 第 18–39 行；`evidence/project-browser-console-3widths.log` |
| AC-3.1 | 旅程从声明取目标并核对 health=12 | 维护者/迁移夹具 | 旧库升级后 | `deployment-contract` → `RELAY_EXPECTED_SCHEMA` → `verifyStorageSchema` | 迁移日志实际输出 `schema=1->12`、`schema=2->12`，健康断言通过；契约声明 12 且属 serve；与 `relay.CurrentSchema` 同源核对 | Contract + UI-E2E | Pass | `evidence/full-browser.log` 第 6–15 行；`evidence/go-migration-contract.log` |
| AC-3.2 | 契约/健康不一致时失败且含 actual/expected | 维护者 | 已迁移安装 | 错误 `RELAY_EXPECTED_SCHEMA` 重跑控制台旅程 | 端到端注入未执行（无监听）；同一 `verifyStorageSchema` 单测给出 `actual=13 expected=12`，缺失为 `actual=undefined`；旅程启动即消费该值，缺失即失败 | Contract | Pass（函数级替代；端到端注入 Not Run） | `evidence/node-migration-contract.log` |
| AC-3.3 | 日志/文案写实际 `from -> target`，无陈旧字面量 | 维护者 | 候选 diff + 运行日志 | 全量检索 + 实际回执 | 非测试源码无 `schema 7`/`schema7`/`schema3`/`->8`；运行日志为 `schema=1->12`/`schema=2->12` | S + F | Pass | 检索见 §3；`evidence/full-browser.log` |
| AC-3.4 | 旅程中无独立写死的 7/12 作为期望值 | 维护者 | 候选 diff | 审阅 `migration-console.mjs`/`migration-contract.mjs` | 期望值仅来自环境注入的声明目标；schema 2 兼容路径保留自身目标 2 | Static Review | Pass | 同上 |
| AC-4 | 旧库升级后管理员/Key/历史/映射逐行保留，备份非空，旧 Key 生成 200 | 维护者/迁移夹具 | 基线旧二进制初始化 + 旧控制台种子 | 完整套件 `migration`：升级 → 逐行快照 → 备份 → 旧 Key 受控生成 | 两条链均 `PASS production CLI migration schema=1->12` / `schema=2->12 exact legacy UI seed, identity/history/mapping conservation …`；首次备份存在且非空、旧 Key 受控生成 200 在旅程内断言，失败会中止该 PASS | Data Reconciliation + UI-E2E | Pass | `evidence/full-browser.log` 第 10、15 行 |
| AC-5.1 | 再次升级 `already_current`、快照/摘要不变、无新备份 | 维护者 | 已升级的同一安装 | 正式 CLI 二次升级 + `directoryDigest` + 行快照 | 真实 schema 2→12 安装独立通过；完整套件两条链 PASS 行含 `idempotent re-upgrade` | Contract + Data Reconciliation | Pass | `evidence/go-migration-contract.log`；`evidence/full-browser.log` 第 10、15 行 |
| AC-5.2 | 1→12 与 2→12 两条旧库链均覆盖 | 维护者 | 旧库夹具 | `migrationJourney` 两条链 | 两条链均三视口 + 新建 Key + 生产 CLI 迁移 PASS；schema2 兼容夹具仍按自身目标 2 并通过回滚 | Data Reconciliation + UI-E2E | Pass | `evidence/full-browser.log` 第 5–15 行 |
| AC-6 | 迁移后控制台三视口、legacy 租户、两条 Key、`legacy_pending_requests>0`、新建 Key 201 | 维护者/迁移服务 | 旧库升级后的真实服务 | `migration-console.mjs` 三视口 + 新建 Key 旅程 | 两条链各三视口 `PASS migrated … native identity/keys/pending-history viewport=1280/1440/390`；`PASS … React console created a new Key after upgrade` | UI-E2E + Data Reconciliation | Pass | `evidence/full-browser.log` 第 6–9、11–14 行 |
| AC-7.1 | 短门禁 `make verify-change` 退出 0 并留原始回执 | 维护者 | 候选 | 固定回归执行 6 | exit 0；命令、版本、选测、耗时与日志齐全（full-quick + go-tests-browser） | R | Pass | `evidence/fixed-verify-change-receipt.md` |
| AC-7.2 | 完整门禁（含 `make browser`）退出 0 | 维护者 | 候选 | 宿主 `make browser`；`make verify` 包装入口未重跑 | 完整浏览器套件 exit 0、三阶段 ok=true；`make verify` 其余组不属于本单改动面，未执行 | Gate + UI-E2E | Pass（完整浏览器套件）；包装入口 Not Run（见报告 §5） | `evidence/full-browser.log`、`evidence/full-browser-receipt.json` |
| AC-8.1 | 隔离临时目录/端口、受控 loopback、非真实供应商 | 维护者 | 候选 | 审阅迁移/控制台夹具 + 回执标注 | `os.MkdirTemp`、`127.0.0.1:0`、受控 upstream；全日志 `controlled_http_not_supplier` | Static Review + F | Pass | `migration.go`；F |
| AC-8.2 | 证据不含密钥/密码/本机路径/凭据 | 维护者 | QA 证据 | 检查并脱敏本轮日志 | 无绝对本机路径、无密码/密钥；归档日志与原件 sha256 一致 | Static Review | Pass | `evidence/*` |
| AC-8.3 | 未改变产品功能/schema/代理计费；不依赖真实供应商 | 维护者 | 候选 diff + 回执 | diff 审阅 + 源清单 | 产品 schema 仍 12；改动限于音色页错误呈现/控制字符判定与门禁测试契约；宿主回执源清单 713 件前后一致；无真实供应商通过条件 | Static Review + F | Pass | `web/src/features/speech-design.tsx` diff；`full-browser-receipt.json` |

## 结论

- 全部 AC 已有同版证据；未发现 P0/P1（或任何）产品缺陷。
- 两项非阻塞说明：AC-3.2 的端到端故障注入由同一函数的单测替代（无可用监听环境）；`make verify` 包装入口未重跑，但本单要求的完整浏览器套件已由宿主实际执行并退出 0。
