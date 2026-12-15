# Issue #239 独立验收报告：离线备份校验命令 `verify-backup`

- Run：`8fb0e639857823cc376f3736b3e34d65`；节点 `qa`；执行 8；日期 2026-12-15
- 对象：`workflow/8fb0e639857823cc376f3736b3e34d65` 当前候选（基线 `daab198f0fecd8c3d9cd1dbd41640a3b78b7b35a`，候选工作树差异 `e77796000c7c9d3fe15d358445de9cd59ceec2663ed7bb24d36ed9c3d5ec282f`）
- 范围：AC-1 至 AC-4，以及相邻 `backup`/`restore` 兼容与只读/隔离边界。无前端或页面改动，`visual_evidence=not_applicable`，不涉及浏览器旅程与截图基线。
- 结论：**验收通过**。无阻塞性开放问题；未发现产品缺陷。

## 环境与限制（仅记一次）

- 宿主：macOS Darwin 25.6.0 arm64；Go `go1.27.4`；固定回归环境 Node `v26.13.0`、npm `11.20.0`。固定回归中 Chromium/Playwright 用于既有浏览器套件，本改动无 UI 影响。
- 所有独立验证使用当前候选源码在本地构建的真实 CLI 二进制（`test-results/qa-round8/bin/model-relay`）与临时目录、临时密钥、临时 SQLite 数据；未使用用户安装、真实供应商或预置产品数据；不启动服务、不监听端口、不访问网络。
- 固定回归回执：`test-results/verification/20261215T123126Z-3024785797`（`make verify-change`，`gate_exit=0`，`failed_commands=0`，`source_unchanged=true`，前后工作树摘要均为 `d884f152bdab67971e66ca3603b70f9190b64aefffa086305d9af45049833900`）。摘要见本地证据 `fixed-receipt-summary.txt`。
- 架构审查回执（节点 `code_review`，执行 7）：`architecture_model_status=no_findings`，`baseline_findings=0`，`regressions=0`，`unresolved=0`，`advisories=0`，`tool_exit_codes.archcheck=0`，`model_called=true`，`source_unchanged=true`。不存在“无架构差异依据与主干盘点失败混记”的情况。
- 限制：`real-*-private` 六个私有供应商回归组按配置缺失标记 `not_run`（与本功能无关）；`cleanup_failed` 分支只能由包内测试钩子 `verifyRemoveAll` 触发，外部 CLI 无法稳定注入，本轮以同版固定回执用例与源码核对确认，未做外部独立触发；其失败不输出成功 JSON 的行为见下。
- 沙箱限制：本地直接运行既有监听类用例会受端口绑定限制，故 CLI 监听用例以固定 host-only 回执 `TestCLIInstallationCommands` 为准；本功能与独立旅程不需要监听端口。

## 逐项验收

| AC 原文（要点） | 独立断言与反例 | 独立结果 | 证据路径 |
| --- | --- | --- | --- |
| **AC-1** 有效备份搭配原密钥时退出 0，stdout 为可解析 JSON，含成功标记、存储版本、数据库字节数；无需服务、目标数据库或安装目录；帮助与说明写清调用、成功读法、失败判断及“通过仅代表恢复前材料校验”。 | 真实 CLI `init → 非空 backup → verify-backup`（输入 0444、密钥 0400/0644、输入目录 0500）：退出 0、stderr 空、stdout 恰好一行三字段 JSON `ok=true`、`storage_version=13`、`database_bytes=659456`，与归档清单版本及 `relay.db` 实际字节数相等。反例：若字段值取自错误来源或输出夹带日志/密码，等式、单行 JSON 与敏感串检查会失败；若命令解析安装上下文， poisoned 默认安装与 `SQLITE_PATH` 哨兵场景会失败。`--help`/`-h` 退出 0、纯文本非 JSON，覆盖调用方式、两个字段、退出码、全部原因码和“pre-restore / does not create a restore target”；README 与帮助一致。 | 通过（独立实测） | `independent-journey.log`、`independent-supplement.log` |
| **AC-2** 沿用 `restore` 材料校验：条目/边界、大小上限、清单与摘要、支持版本、密钥匹配、数据库结构；截断/损坏、摘要/版本/结构、错误密钥、缺失/多余参数、文件不存在/不可读均非零且不输出成功 JSON；原因可区分且不泄露密钥、口令、凭据或业务内容。 | 独立构造并逐一实跑：垃圾归档、截半、仅截尾 20 字节、目录条目、多余条目、重复条目、缺 `manifest.json`、缺 `relay.db`、清单 >4096、`relay.db` 声明 >1 GiB 头 → `archive_invalid`；摘要不符 → `integrity_mismatch`；清单版本 14/0/-1 → `version_unsupported`；清单版本 12 与库 meta 13 不符、非 SQLite 库 → `database_invalid`；错误 32 字节密钥 → `key_mismatch`；16/33 字节密钥 → `key_invalid`；缺失/目录密钥 → `key_unavailable`；缺失输入 → `input_unavailable`；11 组缺参/未知参数/多余位置参数/`--data-dir`/`--listen`/空值 → `invalid_arguments`；坏归档+缺密钥先报 `archive_invalid`，与 restore 顺序一致。全部退出 1、stdout 仅失败 JSON（3 字段、`ok=false`、固定安全文案）、无 `"ok":true`、stderr 仅原因码；输出逐项比对未含管理员口令、密钥字节、输入路径、哨兵内容及原始错误文本。反例：若失败仍打印成功 JSON、把敏感值/路径带入诊断、或类别合并，断言会失败。 | 通过（独立实测） | `independent-journey.log`、`independent-supplement.log` |
| **AC-3** 只读指定输入，不修改输入（内容/大小/摘要/权限）、不读/建/改当前安装、数据库或安装锁；不发布恢复目录、不连上游；解包用私有临时空间，成功和失败后清理。 | 每次运行前后对整个 case 树做递归摘要+权限快照：输入 0444/密钥 0400（及 0644）、输入目录 0500 均不变；独立 `TMPDIR` 在成功与全部材料失败、参数错误及 workspace 失败场景后均为空；空工作目录始终为空；真实初始化安装树不变。反例：把默认布局 `data/`、`.lock`、`relay.db.lock` 做成目录的健康哨兵放在 cwd，并从该 cwd 不带 `SQLITE_PATH` 运行，仍成功且树不变；持有默认安装两处锁文件的排他 `flock` 时校验仍成功、锁文件不变；`SQLITE_PATH` 指向外部哨兵库/锁时成功且外部树不变。源码核对：仅 `os.MkdirTemp("", "model-relay-verify-")` 私有目录解包（Go 标准库 0700），`openLocation` 的锁/WAL/权限收紧只作用于临时目录内副本，删除成功后才写成功 JSON；无网络/监听/发布目录路径。 | 通过（独立实测 + 源码核对；临时目录权限模式由标准库语义与源码核对，未在运行中抓取瞬时 mode；`cleanup_failed` 见限制） | `independent-journey.log`、`independent-supplement.log` |
| **AC-4** 真实 CLI 隔离环境生成非空备份；对有效、损坏（含截断）、版本/摘要不符、密钥不匹配材料比较 `verify-backup` 与实际 `restore` 到隔离空目标的退出码、诊断和原文件/目标目录状态；验证清理、输入不变、安装锁不受影响；只用临时数据和临时密钥。 | 当前候选二进制在隔离目录执行 `init → backup` 生成 662,016 字节归档，其中 `relay.db` 为 659,456 字节非空。有效材料：verify 退出 0 且真实 `restore --data-dir` 到隔离空目标退出 0 并产出 `relay.db`。全部 18 个材料失败场景（错误/短/长/缺失/目录密钥、缺失输入、垃圾/截断/截尾/多余/重复/缺清单归档、摘要不符、版本超前/0、元数据不符、无效库、坏归档优先于缺密钥）：verify 退出 1，真实 `restore` 同样退出 1 且不留下目标目录、`.restore-*` 或临时残留（含 `TMPDIR` 与工作目录空检查）；有效与无效材料结论一致。只使用临时密钥与测试数据，未触碰用户配置。既有 `backup`/`restore` 兼容由固定回执全包回归复核。 | 通过（独立实测；既有回归同版回执复核） | `independent-journey.log`、`fixed-receipt-summary.txt` |

## 证据分类汇总

1. **独立实测（当前候选）**
   - 真实 CLI 定向旅程：343 项断言全部 PASS，0 失败（有效/失败/参数矩阵、restore 对照、输入与安装哨兵树、`TMPDIR` 清理、敏感输出检查、帮助与 README 一致性）。
   - 边界与隔离补充：43 项断言全部 PASS，0 失败（目录条目、清单超限、缺 `relay.db`、负版本、>1 GiB 条目头、默认安装投毒、持有排他锁、相对路径、密钥权限保持、README 关键约定）。
   - 定向 Go 测试亲自复跑通过：`make dev-go-test PKG=./internal/relay RUN='TestBackupVerify'`（5 个顶层用例及全部子用例）；`make dev-go-test PKG=./cmd/model-relay RUN='TestVerifyBackup|TestTopLevelHelp|TestTopLevelUnknownCommand'`（9 个顶层用例及全部子用例）。见 `focused-relay-tests.log`、`focused-cli-tests.log`。
2. **同版固定回执复核**
   - `make verify-change`：`core`（format-check/vet/build）、`go-cli`、`browser-console-quick`、`go-relay` 全部 exit 0；`go-cli` 含 `TestCLIInstallationCommands` 及全部新增 `TestVerifyBackupCLI*`；`go-relay` 整包含全部 `TestBackupVerify*`（含 `TestBackupVerifyRestoreLegacyErrorsPreserved`、`TestBackupVerifyWorkspaceFailureAndCleanupFailure`）与既有备份/恢复回归（`TestBackupRefusesProtectedDestinations`、`TestHTTPRestartAndBackup`、`TestInstallationRecovery`）。回执 `source_unchanged=true`、`failed_commands=0`。
   - 架构审查回执无发现、无回归、基线发现 0；本次未改动模块边界/`architecture.json`。
3. **失败与未验**
   - 关键 AC 无失败项、无未验项。
   - 非关键限制如上：`cleanup_failed` 仅同版单测钩子覆盖（源码核对确认其失败路径不输出成功 JSON 且 defer 会再次尝试清理）；`real-*-private` 组按配置缺失未运行，与本功能无关；无界面变化，无截图需求。

## 结论

AC-1 至 AC-4 均通过独立实测与同版固定回执复核，相邻备份/恢复行为保持兼容，未发现需要交回研发的问题。建议进入交付确认。
