# 宿主完整浏览器回执摘要（本单专用）

- 原始目录：`test-results/issue188-full-browser-20261205T074848705679Z`
- 归档：`evidence/full-browser.log`（16,778 字节，sha256 `58ba5b68acc66e8206e1773f9cd78d73e393f7aba3f35f4423905b2178f165c0`，与 receipt 记录一致）、`evidence/full-browser-receipt.json`
- 命令：`make browser`；`base_head=0b1e8109…`；开始 `2026-12-05T07:48:48.705908Z`，结束 `07:55:45.723715Z`
- 结果：`exit_code=0`，`elapsed=417.017807s`
- 候选一致性：`before` 与 `after` 均为 713 个来源文件、sha256 `b4ff5a20f578b9bebb8cf13a99c4b2393d2284e8b342c7e1f53eb2938d8a2d94`，`source_unchanged=true`。日志含仅候选版本才有的 `schema=1->12`/`schema=2->12` 与 `idempotent re-upgrade` 文案，证明执行的是本候选而非基线。
- 脱敏：日志无本机绝对路径、密码、密钥或供应商凭据；全部旅程标注 `controlled_http_not_supplier`。

## 阶段结果

| 阶段 | 耗时 | 结果 |
|---|---|---|
| `migration` | 14,975 ms | `ok=true` |
| `console` | 305,745 ms | `ok=true` |
| `full-console` | 95,374 ms | `ok=true` |

## 迁移（旧库 → 声明目标 12）

```text
PASS exact legacy UI compatibility migration baseline=85f6d17c07c5fddeb2d6a39a5a067769a11bb4cc schema=1->2 aliases=2 keys=2 historical_requests=2 controlled_posts=4; schema2 test-only entry, old-binary rollback retains pre-upgrade identities
PASS migrated schema=1->12 native identity/keys/pending-history viewport=1280
PASS migrated schema=1->12 native identity/keys/pending-history viewport=1440
PASS migrated schema=1->12 native identity/keys/pending-history viewport=390
PASS migrated schema=1->12 React console created a new Key after upgrade
PASS production CLI migration schema=1->12 exact legacy UI seed, identity/history/mapping conservation, idempotent re-upgrade and native console
PASS migrated schema=2->12 native identity/keys/pending-history viewport=1280
PASS migrated schema=2->12 native identity/keys/pending-history viewport=1440
PASS migrated schema=2->12 native identity/keys/pending-history viewport=390
PASS migrated schema=2->12 React console created a new Key after upgrade
PASS production CLI migration schema=2->12 exact legacy UI seed, identity/history/mapping conservation, idempotent re-upgrade and native console
```

- 上述 PASS 在旅程内以断言为前提：首次升级 `migrated` + `from_schema` + 声明目标、备份存在且非空、管理员/应用 Key/请求历史/模型映射逐行一致、二次升级 `already_current` + 目录摘要不变 + 无新备份、升级后旧 Key 受控生成 200、控制台健康值等于声明目标。
- schema 2 兼容路径仍按自身目标 2，并保留旧二进制“备份 → 恢复 → 回滚”身份保留断言。

## console 三视口

- 1280/1440/390：`console-editor-interruption`、`console-faults`（4 用例）、`speech-stream-timeline`、`console-theme`、`console-real-go-ui` 全部 `passed`；`BROWSER_CONSOLE width=<w> result=passed`。
- `console-real-go-ui` 覆盖 `speech text-design description create trial select synthesise delete and recovery`（本单改动页面正常态）。

## full-console 三视口

- 1280/1440/390：`continuous-console` J01–J07、`visual-current-period`、`management-summary`、`console-visual`（10 页）、`latency-native-ui`（1280/390）、`first-self-hosted` 全部 `passed`；`provider=controlled_http_not_supplier`。
