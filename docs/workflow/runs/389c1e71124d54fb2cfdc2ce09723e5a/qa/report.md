# Issue #188 独立验收报告（终版）

> 日期：2026-12-05（Run `389c1e71124d54fb2cfdc2ce09723e5a`，QA 节点执行 8）
> 仓库/分支/Commit：`big91987/model-relay`，`workflow/389c1e71124d54fb2cfdc2ce09723e5a`，基线 `0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853` + 未提交候选改动
> 部署制品与环境：本地 Go 构建（Go 1.27.4 darwin/arm64）、Node v26.13.0、Chromium 147；固定回归在隔离候选目录执行，完整浏览器套件与浏览器工具在宿主受控 loopback 执行
> 验收模式：短轮复验（定向修复；复用固定回归回执 + 宿主完整浏览器回执 + QA 独立补验）
> 结论：**Go** —— 本单验收条件全部满足，未发现产品缺陷。

## 1. 结论摘要

lint “短路径绿、完整门禁红”的两项根因均已消除并有同版证据：同一规则集在基线文件上复现 2 errors + 1 warning、退出 1，候选文件退出 0；`make lint` 在固定回归与本会话均退出 0，规则未放宽、范围未缩小。升级旅程不再写死旧目标，而是消费候选二进制声明的 schema 12；宿主在原候选工作区执行 `make browser`，exit 0、417.02 秒，`migration`/`console`/`full-console` 三阶段均实际结束且 `ok=true`。

迁移日志显示两条真实旧库链 `schema=1->12` 与 `schema=2->12` 的三视口、历史/身份/映射保留、首次备份、二次升级幂等与升级后新建 Key 全部 PASS，schema 2 兼容与旧二进制回滚路径也保持通过。console 与 full-console 在 1280/1440/390 全部通过；源清单 713 件前后一致，未改产品源码。发布方现在可以依赖短门禁与完整浏览器门禁判断升级与数据保留。

## 2. 本轮覆盖

- **lint 门禁**：`make lint`（eslint 10.16.0 / typescript-eslint 8.74.0 / eslint-plugin-react-hooks 7.1.1）红/绿独立复现；配置与代码 diff 审阅；`speech-design` 组件测试 11/11 通过。
- **声明目标单一来源**：`deployment-contract` 解析、`init_schema ∈ serve_schemas` 校验、与 `relay.CurrentSchema` 同源核对；Node 契约单测 19/19、Go 契约表驱动 8+2 子用例通过。
- **旧库升级与数据保留（完整套件）**：schema 1→12、2→12 两条链；管理员/Key/请求历史/模型映射逐行保留；首次备份非空；升级后旧 Key 受控生成 200；控制台登录与 `/healthz` 等于声明目标。
- **幂等**：两条链二次正式升级 `already_current`、快照与目录摘要不变、无新备份、服务仍可读历史并生成；另有独立 schema 2→12 CLI 用例复核同一不变量。
- **控制台与视口**：迁移后 1280/1440/390 三视口、`legacy` 租户、两条迁移 Key、`legacy_pending_requests>0`、390 菜单/无横向溢出、升级后新建 Key 201；full-console 三视口 J01–J07、视觉、管理摘要、首自托管等全部通过。
- **门禁**：短门禁 `make verify-change` 固定回执 exit 0；完整浏览器套件 `make browser` exit 0、三阶段 `ok=true`。
- **证据与隔离**：受控 loopback、非真实供应商；全部临时目录/端口隔离；证据脱敏。

## 3. 缺陷及进展

本轮未发现产品缺陷，无需整改项。

| ID | 等级 | 用户能看到的问题 | 复现步骤 | 影响 | 定位信息 | 当前状态 | 回归资产 |
|---|---|---|---|---|---|---|---|
| — | — | 无 | — | — | — | — | — |

说明（非缺陷）：

- AC-3.2 的“契约/健康值不一致”端到端注入未执行（QA 与研发沙箱均禁止 loopback 监听）。同一 `verifyStorageSchema` 的失败断言已由 Node 单测覆盖（`actual=13 expected=12`、缺失为 `actual=undefined`），且 `migration-console.mjs` 启动即消费该值、缺失即失败；不影响 AC-3.1/3.3/3.4 的已验证结论。
- 代码审阅同版候选 `f48ab548…`：`architecture_model_status=no_findings`，`baseline_findings=0`、`regressions=0`、`advisories=0`、`unresolved=0`、`source_unchanged=true`。

## 4. 证据

| 证据 | 位置 | 结果 |
|---|---|---|
| 固定回归回执（执行 6） | `test-results/verification/20261205T070209Z-561078214` | exit 0；full-quick 434232ms、go-tests-browser 20087ms；`GATE_END exit=0 failed_commands=0` |
| 固定回归摘要 | `evidence/fixed-verify-change-receipt.md` | 版本、选测、lint、console 三视口 |
| 宿主完整浏览器回执 | `test-results/issue188-full-browser-20261205T074848705679Z`（归档 `evidence/full-browser.log` + `full-browser-receipt.json`） | `make browser` exit 0，417.017807s；migration/console/full-console 均 `ok=true`；日志 sha256 与 receipt 一致；源清单 713 件前后一致 |
| 完整浏览器关键行 | `evidence/full-browser-summary.md` | 两条链 `schema=1->12`/`2->12`、三视口、备份、幂等、旧 Key 200、新建 Key |
| 独立 lint 入口 | `evidence/lint.log` | exit 0；eslint v10.16.0 等版本已打印 |
| lint 红/绿复现 | `evidence/lint-red-green.log` | 基线 2 errors+1 warning exit 1；候选 0 exit 0 |
| Node 迁移契约 | `evidence/node-migration-contract.log` | 19/19 pass，含 `actual=13 expected=12` |
| Go 迁移契约 | `evidence/go-migration-contract.log` | 8+2 子用例 pass，含 2→12 二次升级幂等 |
| CLI 部署契约/幂等 | `evidence/go-deployment-contract.log` | PASS 1.99s |
| 音色页组件测试 | `evidence/speech-design-component.log` | 11/11 pass（项目 `web/vite.config.ts`） |
| 项目浏览器 console 三视口 | `evidence/project-browser-console-3widths.log` | 1280/1440/390 passed；`BROWSER_PHASE console ok=true` |
| 陈旧文案检索 | 候选 diff + 运行日志 | 非测试源码无 `schema 7`/`schema7`/`schema3`/`->8` |

候选一致性补充：宿主回执 `base_head` 与固定回归一致；源文件 mtime 均早于固定回归开始；日志只包含候选版本才有的 `schema=1->12`/`schema=2->12` 与 `idempotent re-upgrade` 文案；QA 仅写任务文档与 Git 忽略的 `test-results/`。

## 5. 未执行和环境限制

1. **QA 会话禁止 loopback 监听**（实测 Go/Node `bind: operation not permitted`）：本会话不能直接执行 `make browser`/`make verify`；由宿主在原候选工作区执行 `make browser` 提供原始回执。项目浏览器工具（scope default/390/1280/1440）仅覆盖 console 阶段，作为三视口补充证据。
2. **`make verify` 包装入口未重跑**：其唯一与本单相关的组成部分 `make browser` 已实际执行并退出 0；其余组（如全量 Relay race、架构检查等）不属于本单改动面，固定回归已覆盖受影响分组。若维护方要求，可在下一次完整发布门禁中自然覆盖，不影响本单结论。
3. **AC-3.2 端到端故障注入未执行**：以同一函数的单测替代（见 §3），不把未执行写成已执行。
4. 私有真实供应商组按固定回执为 `not_run`（`private_config_absent`），本单不要求真实供应商。

## 6. 阶段边界

- 当前版本正确性：lint 入口、完整浏览器升级/数据保留/幂等/控制台旅程已由真实执行证明；改动未触及产品 schema（仍 12）、升级/备份/回滚语义或代理/计费行为。
- 后续能力：不涉及新功能或架构闭环；`make verify` 包装入口的完全重跑可作为常规发布门禁继续观察。

## 7. 环境恢复

- 宿主完整浏览器与项目浏览器工具均使用各自的隔离临时安装/端口，运行结束已退出；未触碰用户已配置的上游或数据。
- 未修改产品源码；QA 新增文件仅位于 `docs/workflow/runs/389c1e71124d54fb2cfdc2ce09723e5a/qa/` 与 Git 忽略的 `test-results/`。
- 归档的 `full-browser.log` 与原件 sha256 一致（`58ba5b68…`），未覆盖、移动或删除已审候选中的旧证据。

## 8. 质量趋势

- 相较复评基线：lint“无入口”与升级目标“写死 7”两项根因消除；完整门禁由红转绿并被真实执行。
- 自动化沉淀：`make lint` 纳入快测与完整门禁；`node-lint` 进入 React 特性选测；迁移幂等与声明目标解析进入 Go/Node 持久用例。
- 剩余风险：仅剩 `make verify` 包装入口未重跑与故障注入的函数级替代，均有明确边界，无已知用户影响。

## 9. Go / No-Go

- 结论：**Go**。所有任务验收条件已有同版证据，未发现 P0/P1（或任何）缺陷。
- 发布方现在可以分别依赖：
  - 短门禁：`make verify-change` exit 0（固定回执）；
  - 完整浏览器门禁：`make browser` exit 0，三阶段 `ok=true`（宿主回执）；
  - 旧库升级：`schema=1->12`、`schema=2->12` 记录保留与再次升级幂等（同一完整套件日志）。
