# 【产品功能】新增离线备份校验命令 verify-backup，恢复前即可发现归档损坏或主密钥不匹配

值班人员交接或演练备份时，过去只能先尝试恢复到另一个安装目录才能确认归档和主密钥是否配套。现在可以直接运行 `model-relay verify-backup --input <备份> --key-file <主密钥文件>`，在不启动服务、不需要目标数据库或安装目录的情况下得到可脚本读取的校验结论，在恢复前筛出损坏归档、不支持的版本或错误密钥。

Closes #239

## 改了什么

- **新增只读校验命令**（`cmd/model-relay/main.go`）：在共享 FlagSet 和安装位置解析之前独立处理 `verify-backup`，只接受显式必需的 `--input` 与 `--key-file`（以及 `--help`/`-h`），不读取 `SQLITE_PATH`、不解析安装目录、不取安装锁、不监听端口、不连上游。未知参数、缺失/空参数、多余位置参数均按参数错误处理。
- **输出契约**：
  - 成功退出 0，stdout 为一行 JSON：`{"ok":true,"storage_version":N,"database_bytes":N}`，分别来自备份清单中受支持的存储版本和归档内实际解出的 `relay.db` 字节数。
  - 失败退出 1，stdout 为一行 `{"ok":false,"error_code":"...","message":"..."}`，不输出成功形状；`error_code` 可区分 `invalid_arguments`、`input_unavailable`、`key_unavailable`、`key_invalid`、`archive_invalid`、`integrity_mismatch`、`version_unsupported`、`database_invalid`、`key_mismatch`、`workspace_failed`、`cleanup_failed`，`message` 为固定安全文案，不含密钥、口令、凭据、路径或业务内容；stderr 仅输出原因码。
- **复用 restore 的材料校验**（`internal/relay/backup.go`）：从归档提取和数据库检查中提取共用校验路径，沿用条目白名单、重复/多余条目、普通文件类型、大小上限、清单解析、tar 截断、摘要、支持版本、密钥长度与匹配、数据库结构检查，检查顺序与现有 `restore` 一致。`restore` 的参数、失败文本、目标目录与发布行为保持兼容。
- **区分密钥不匹配与数据库无效**（`internal/relay/store.go`）：在密钥解封失败点改用不导出哨兵错误，文本仍为 `incorrect encryption key`，校验路径可据此返回 `key_mismatch` 而非 `database_invalid`，不改变现有恢复检查顺序和输出。
- **只读边界与私有临时空间**：输入备份和密钥只读打开，不修改内容、摘要或权限；需要落盘的数据库检查仅在 `os.MkdirTemp("", "model-relay-verify-")` 创建的私有临时目录内进行，成功和失败路径都清理临时目录；`cleanup_failed` 时不输出成功 JSON；不发布恢复目录。
- **帮助与说明**：`verify-backup --help` 与顶层命令列表加入该命令；`README.md` 备份/恢复章节补充调用示例、成功/失败 JSON 读法、原因码和边界说明，并明确通过仅代表恢复前材料校验通过，不创建恢复目标，也不保证恢复目标目录与发布条件满足。备份格式和其他 CLI 命令行为未变。

## 如何验证

复现示例：

```sh
bin/model-relay verify-backup --input ../relay.backup --key-file ../relay.key
bin/model-relay verify-backup --help
```

实际执行结果（当前候选，2026-12-15）：

- **独立验收（QA，执行 8，真实 CLI 二进制 + 隔离临时目录/密钥/测试数据）**：
  - 定向旅程 343 项断言全部 PASS、0 失败：真实 `init→非空 backup→verify-backup` 成功输出与归档版本/字节数逐项相等；18 个材料失败场景（错误/短/长/缺失/目录密钥、缺失输入、垃圾/截断/截尾/多余/重复/缺清单归档、摘要不符、版本超前/0、元数据不符、无效库、坏归档优先于缺密钥）均退出 1、输出固定失败 JSON 且无 `ok:true`，并与真实 `restore` 对照一致；11 组参数错误；`workspace_failed`；输入/密钥/工作目录/安装哨兵树前后摘要与权限不变；`TMPDIR` 清理；输出不含口令、密钥、路径或哨兵内容。
  - 边界与隔离补充 43 项断言全部 PASS：目录条目、清单 >4096、缺 `relay.db`、>1 GiB 条目头、负版本、默认安装布局投毒、持有默认安装锁排他 `flock` 时校验仍成功且不变、相对路径、密钥权限保持、README 约定齐全。
  - 定向 Go 测试复跑通过：`internal/relay` 的 `TestBackupVerify` 5 个顶层用例及子用例；`cmd/model-relay` 的 `TestVerifyBackup|TestTopLevelHelp|TestTopLevelUnknownCommand` 9 个顶层用例及子用例。详见 [QA 报告](https://github.com/big91987/model-relay/blob/workflow/8fb0e639857823cc376f3736b3e34d65/docs/workflow/runs/8fb0e639857823cc376f3736b3e34d65/qa/round-8/report.md)、[独立旅程日志](https://github.com/big91987/model-relay/blob/workflow/8fb0e639857823cc376f3736b3e34d65/docs/workflow/runs/8fb0e639857823cc376f3736b3e34d65/qa/round-8/independent-journey.log)、[补充边界日志](https://github.com/big91987/model-relay/blob/workflow/8fb0e639857823cc376f3736b3e34d65/docs/workflow/runs/8fb0e639857823cc376f3736b3e34d65/qa/round-8/independent-supplement.log)、[relay 定向测试](https://github.com/big91987/model-relay/blob/workflow/8fb0e639857823cc376f3736b3e34d65/docs/workflow/runs/8fb0e639857823cc376f3736b3e34d65/qa/round-8/focused-relay-tests.log)、[CLI 定向测试](https://github.com/big91987/model-relay/blob/workflow/8fb0e639857823cc376f3736b3e34d65/docs/workflow/runs/8fb0e639857823cc376f3736b3e34d65/qa/round-8/focused-cli-tests.log)。
- **固定回归 `make verify-change`**（回执 `test-results/verification/20261215T123126Z-3024785797`）：`gate_exit=0`、`failed_commands=0`、`source_unchanged=true`；`core`（格式/vet/构建）、`go-cli`（含 `TestCLIInstallationCommands` 与全部新增 `TestVerifyBackupCLI*`）、`browser-console-quick`、`go-relay` 全包（含全部 `TestBackupVerify*` 与既有备份/恢复回归）均 exit 0。摘要见 [fixed-receipt-summary.txt](https://github.com/big91987/model-relay/blob/workflow/8fb0e639857823cc376f3736b3e34d65/docs/workflow/runs/8fb0e639857823cc376f3736b3e34d65/qa/round-8/fixed-receipt-summary.txt)。
- **架构审查**（`code_review` 执行 7）：`architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`unresolved=0`、`advisories=0`、`archcheck` exit 0、`source_unchanged=true`，无架构差异。

## 说明与限制

- 本功能无界面变化，视觉证据不适用，不涉及浏览器旅程与截图。
- `cleanup_failed` 分支只能由 `internal/relay` 包内测试钩子 `verifyRemoveAll` 稳定触发，外部 CLI 无法可靠注入；已由同版固定回执单测与源码核对确认该失败路径不输出成功 JSON，未做外部 CLI 独立触发。
- 六个 `real-*-private` 真实供应商回归组因私有配置缺失未运行（`private_config_absent`），与本功能无关；本次验证只使用临时密钥、测试数据和隔离临时目录，未接触用户安装、现网部署或真实供应商。
- 校验通过只代表恢复前材料校验通过，不创建恢复目标，也不保证目标目录与发布条件满足；恢复目标目录问题（#76）不在本次范围内。
- 无未决依赖项，待评审通过后合并。
