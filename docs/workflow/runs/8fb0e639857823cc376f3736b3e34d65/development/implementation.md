# Issue #239 研发实现记录：`verify-backup`

- Run：`8fb0e639857823cc376f3736b3e34d65`；节点 development；执行 5
- 依据：`design.md`、`requirements.md`（AC-1 至 AC-4）
- 基线：`daab198f0fecd8c3d9cd1dbd41640a3b78b7b35a`
- 视觉证据：不适用（纯 CLI/文档改动，无页面改动）

## 改动摘要

- `internal/relay/backup.go`
  - 新增稳定原因码常量（`VerifyReason*`）、`BackupVerifyError`（按 `Code()` 分类）与 `BackupVerification`/`VerifyBackup(input, keyFile)`。
  - 将归档提取拆为 `extractArchiveVerified`，沿用条目白名单、重复条目、普通文件类型、大小上限、清单解析、tar 截断、清单条目存在性、版本范围与摘要规则；分别映射为 `archive_invalid`、`version_unsupported`、`integrity_mismatch`、`input_unavailable`、`workspace_failed`。`extractArchive` 保持原有签名与恢复可见错误文本。
  - 数据库与密钥检查复用 `validateRestoredDatabase`/`openLocation(..., true)`；仅在 `internal/relay/store.go` 的密钥解封失败点改用不导出哨兵 `errIncorrectEncryptionKey`（文本仍为 `incorrect encryption key`），以 `errors.Is` 区分 `key_mismatch` 与 `database_invalid`。
  - `VerifyBackup` 先做参数与非空校验，仅在 `os.MkdirTemp("", "model-relay-verify-")` 私有 0700 目录解包；读取密钥文件只读且校验 32 字节，写入临时副本供 `openLocation` 使用，避免 `tightenInstallation` 修改调用方密钥权限；不解析 `SQLITE_PATH`、不接触安装目录/安装锁/恢复目标；成功前确认 `RemoveAll` 完成，失败路径 defer 清理；`cleanup_failed` 不输出成功。
- `internal/relay/store.go`：新增不导出哨兵 `errIncorrectEncryptionKey` 并在原失败点返回，错误文本与检查顺序不变。
- `cmd/model-relay/main.go`
  - 在共享 FlagSet 与安装位置解析之前独立处理 `verify-backup`，只接受 `--input`、`--key-file`（及单独 `--help`/`-h`）；flag 错误输出丢弃以免回显参数值；未知参数、缺失/空参数、多余位置参数均为 `invalid_arguments`。
  - stdout 成功一条 JSON `{"ok":true,"storage_version":N,"database_bytes":N}` 退出 0；失败一条 JSON `{"ok":false,"error_code":"...","message":"..."}` 退出 1，`message` 按原因码固定且不含底层错误/路径/密钥/业务值；stderr 仅 `Model Relay operation failed: <error_code>`。
  - 新增 `verify-backup --help` 纯文本帮助（调用方式、JSON 字段、退出码、全部 `error_code`、仅代表恢复前材料校验），顶层命令列表与空参数 usage 同步加入 `verify-backup`。
- `README.md`：备份/恢复章节补充 `verify-backup` 调用示例、成功/失败 JSON 判读、原因码与边界说明；注明不读取 `SQLITE_PATH`/安装目录。
- 未改备份归档格式、`manifest.json`、其他命令行为、`architecture.json`、`tests/change-rules.json`。

## AC 对应用例

| AC | 持久用例 |
| --- | --- |
| AC-1 | `cmd/model-relay/verify_backup_test.go`：`TestVerifyBackupCLIValidAndRestoreAgreement`（真实 init→非空 backup→verify，核对退出码、`ok`、`storage_version`、`database_bytes` 等于归档内 `relay.db` 字节数、无额外字段）；`TestVerifyBackupCLIHelp`；`cmd/model-relay/help_test.go`：`TestTopLevelHelpEntriesAgree`。`internal/relay/backup_test.go`：`TestBackupVerifyAcceptsMatchingBackup`。 |
| AC-2 | `internal/relay/backup_test.go`：`TestBackupVerifyMaterialFailureClassification`（有效/错误密钥/短密钥/缺失密钥/缺失输入/垃圾归档/截断归档/截断数据库条目/缺清单/多余条目/摘要不符/不支持版本/版本 0/元数据版本不符/无效数据库/坏归档优先于缺密钥）、`TestBackupVerifyInvalidArguments`、`TestBackupVerifyWorkspaceFailureAndCleanupFailure`（含 `workspace_failed`、`cleanup_failed`）。`cmd/model-relay/verify_backup_test.go`：`TestVerifyBackupCLIArgumentErrors`、`TestVerifyBackupCLIMaterialFailuresMatchRestore`、`TestVerifyBackupCLIWorkspaceFailure`，并断言输出不含管理员口令、密钥路径/内容、路径与业务/归档哨兵。 |
| AC-3 | `TestVerifyBackupCLIValidAndRestoreAgreement` 与 `TestVerifyBackupCLIMaterialFailuresMatchRestore`：独立 `TMPDIR` 每次运行前后为空；哨兵工作目录 + `SQLITE_PATH` 指向哨兵安装，运行前后整棵目录树（内容摘要/模式/条目/锁文件）不变；输入备份与密钥（0644）内容与权限不变；`TestBackupVerifyAcceptsMatchingBackup` 额外覆盖密钥 0644 不被收紧。 |
| AC-4 | `TestVerifyBackupCLIMaterialFailuresMatchRestore` 与 `TestVerifyBackupCLIValidAndRestoreAgreement`：使用真实 CLI 生成的隔离临时安装（临时密钥、测试数据）与非空备份，对有效及全部无效材料分别运行 `verify-backup` 与实际 `restore` 到独立空目标，核对退出码与结论一致、失败恢复不留下目标目录与 `.restore-*` 临时目录；`TestBackupVerifyRestoreLegacyErrorsPreserved` 验证 `restore` 失败文本与发布行为保持。 |

## 定向验证结果（2026-12-15，本地沙箱）

- `make dev-go-test PKG=./internal/relay RUN='TestBackupVerify'`：PASS（6 个顶层用例及全部子用例；含 16 个材料分类子用例、workspace/cleanup 子用例、restore 兼容用例）。
- `make dev-go-test PKG=./cmd/model-relay RUN='TestVerifyBackup|TestTopLevelHelp|TestTopLevelUnknownCommand'`：PASS（全部新增 CLI 用例与顶层帮助/未知命令回归）。
- `make format-check`：通过。
- 说明：完整 `./cmd/model-relay` 包中既有 `TestCLIInstallationCommands` 在当前沙箱因 `listen tcp 127.0.0.1:0: operation not permitted` 无法运行（与本改动无关，留给固定 host-only 回归）。
- `cleanup_failed` 通过 `internal/relay` 包内测试钩子 `verifyRemoveAll` 验证；外部 CLI 无法在不并发篡改权限的情况下稳定注入该故障，已由单测覆盖且失败不输出成功。

## 复现方法

```sh
make dev-go-test PKG=./internal/relay RUN='TestBackupVerify'
make dev-go-test PKG=./cmd/model-relay RUN='TestVerifyBackup|TestTopLevelHelp|TestTopLevelUnknownCommand'
```

## 待固定检查项

- 固定回归：`go-cli`（`./cmd/model-relay` 全包，含 host-only 监听用例）、`go-relay-backup`（`make verify-relay-module MODULE=backup`）、因修改 `internal/relay/store.go` 触发的 relay 整包回归与构建/vet/格式检查。
- 无浏览器旅程与页面视觉证据需求。
