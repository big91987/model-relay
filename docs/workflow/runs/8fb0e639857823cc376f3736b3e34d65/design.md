# Issue #239 设计：离线备份校验命令 `verify-backup`

- Run：`8fb0e639857823cc376f3736b3e34d65`；节点 design；执行 4；日期 2026-12-15
- 基线：main `daab198f0fecd8c3d9cd1dbd41640a3b78b7b35a`
- 输入：[requirements.md](requirements.md)（AC-1 至 AC-4）；沿用 #230 的命令行与备份恢复约定，不改备份格式和恢复流程。
- 结论：可直接进入研发。无阻塞性开放问题；`architecture.json` 无需修改。

## 1. 目标结构

`verify-backup` 是 `cmd/model-relay` 下的本地只读查询命令。它不解析安装位置、不读取 `SQLITE_PATH`、不取得安装锁；只把显式传入的备份和密钥交给 `internal/relay` 中与 `restore` 共用的材料校验，在进程私有的系统临时目录里完成需要落盘的数据库检查，然后输出一条 JSON 结论。

责任归属不变：`internal/relay` 拥有备份归档、清单、摘要、版本、密钥和数据库结构的校验规则；`cmd/model-relay` 拥有参数解析、退出码和面向脚本的输出/帮助文本。两者之间传递结构化校验结果和稳定原因码，不通过解析错误字符串判断原因。

## 2. 共用决策

### D1 独立参数解析，不进入安装路径解析

- `cmd/model-relay/main.go` 在共享 FlagSet 之前处理 `verify-backup`。它只识别 `--input`、`--key-file` 和命令帮助 `--help`/`-h`；不注册 `--data-dir`、`--listen`、`--output` 等安装参数。未知参数、重复后多出的位置参数、缺失任一必需参数都是参数错误。
- 不调用 `ResolveLocation`/`ResolveConfiguredLocation`，不读取 `SQLITE_PATH`。因此当前目录、环境中的安装位置、是否已有安装和安装锁都不影响命令。
- 将 `verify-backup` 加入顶层命令白名单、顶层帮助和空参数 usage 文本；其他命令的解析和输出路径不动。
- 反例：传入 `--data-dir` 或 `SQLITE_PATH` 不应被当作安装上下文接受；`verify-backup --input x --key-file y extra` 不能忽略 `extra`。

### D2 从 `backup.go` 拆出共用材料校验，不在 CLI 重写规则

在 `internal/relay/backup.go` 内提取一条供 `restore` 与 `verify-backup` 共用的材料校验路径，不新增包或模块：

1. 归档读取：沿用 `extractArchive` 的条目白名单、重复条目、普通文件类型、负/超限大小、清单大小、tar 截断和摘要规则，把当前“摘要或版本非法”的合并判断拆成先判断清单与归档完整性，再判断支持版本和摘要。返回提取出的数据库路径、清单版本和实际读取的数据库字节数。
2. 数据库检查：沿用 `validateRestoredDatabase` 调用的 `openLocation(..., true)` 路径，保持现有版本范围、密钥解封、material 和 storage 校验同一实现。只在私有临时目录内完成它需要的锁和打开动作。
3. 结果类型：新增 `VerifyBackup(input, keyFile string) (BackupVerification, error)`，返回存储版本和数据库字节数。校验失败返回带稳定原因码的错误类型；原因码集中定义在 `backup.go`，CLI 只做映射和文案输出。
4. `RestoreAt` 继续调用同一提取与数据库检查，并把共用校验错误映射回现有可见错误文本（如 `corrupt backup`、`invalid backup entry`、`backup checksum or version invalid`、`backup schema mismatch`），保持现有恢复的失败语义和输出兼容。恢复目标是否存在、为空、父目录和发布方式等检查仍只属于 `restore`。
5. 为准确区分数据库阶段的两个安全原因，在 `internal/relay/store.go` 的现有密钥解封失败点使用一个不导出的哨兵错误，文本仍为 `incorrect encryption key`，校验路径用 `errors.Is` 判断密钥不匹配；不改变 `openLocation` 的检查顺序或文本。

稳定原因码与含义：

| `error_code` | 触发条件 |
| --- | --- |
| `invalid_arguments` | 缺少 `--input`/`--key-file`、未知参数、多余参数、参数解析失败 |
| `input_unavailable` | 备份文件不能以只读方式打开 |
| `key_unavailable` | 密钥文件不存在或不可读 |
| `key_invalid` | 密钥文件可读但长度不是 32 字节 |
| `archive_invalid` | tar 结构/条目/边界/大小非法、截断、缺少或多余条目、清单不可解析 |
| `integrity_mismatch` | `relay.db` 摘要与清单不一致 |
| `version_unsupported` | 清单存储版本不在当前二进制支持的恢复范围内 |
| `database_invalid` | 提取出的数据库不能正常打开，或元数据版本与清单不符、结构校验失败 |
| `key_mismatch` | 数据库不能被给定主密钥解封（密钥与备份不配套） |
| `workspace_failed` | 无法创建或使用私有临时空间 |
| `cleanup_failed` | 校验通过但私有临时空间未能删除；不得输出成功结果 |

- 检查顺序固定为：参数 → 只读打开/解包备份 → 清单、版本、摘要 → 密钥文件可读性与长度 → 数据库打开、版本、结构与密钥匹配 → 清理临时空间 → 输出成功。这个顺序与现有 `restore` 的材料检查一致；同一材料同时有多个问题时报告最先触发的类别，不尝试汇总。
- 反例：密钥文件不可读和归档损坏同时存在时仍先报 `archive_invalid`，与恢复先解包的行为一致；不能为了提前报密钥错误而改变顺序。
- 诊断消息按原因码固定，不拼接底层 `os`/SQLite/flag 错误，不包含参数值、路径、密钥、管理员口令、凭据、表内容或业务数据。flag 解析器的错误输出被丢弃，避免回显未知参数值。

### D3 输出契约：stdout 单条 JSON，退出码表达通过与否

成功（退出码 0，stdout 一行 JSON）：

```json
{"ok":true,"storage_version":13,"database_bytes":20480}
```

- `ok`：布尔成功标记；脚本必须同时检查退出码和 `ok`。
- `storage_version`：备份清单中并通过支持的存储版本。
- `database_bytes`：从归档实际读出并写入私有临时目录的 `relay.db` 字节数，取解包计数，不取数据库打开后可能变化的临时文件大小。
- 不输出输入路径、密钥路径、时间或主机信息。

失败（退出码 1，stdout 一行 JSON，stderr 仅保留现有命令失败摘要）：

```json
{"ok":false,"error_code":"archive_invalid","message":"backup archive is malformed or outside allowed bounds"}
```

- 失败时 stdout 只有这一种失败 JSON，不输出成功形状；`error_code` 用上表作为自动化判断依据，`message` 是固定安全说明。
- `verify-backup --help`/`-h` 是例外：向 stdout 打印纯文本用法并以 0 结束，不要求参数，不产生 JSON。
- 实现方式：命令写失败 JSON 后返回现有错误机制使进程退出 1；错误文本只含原因码，不触发额外的 stdout 输出。成功 JSON 只在材料校验和临时目录清理都成功后写出。

### D4 私有临时空间与只读边界

- 临时根目录由 `os.MkdirTemp("", "model-relay-verify-")` 创建，使用系统临时目录（遵循 `TMPDIR`），权限 0700。不得创建在备份或密钥所在目录、当前工作目录、任何安装目录或恢复目标位置。
- 解包和数据库检查只写这个临时目录；备份和密钥只用只读操作打开，不 `chmod`、不改权限位、不重命名、不生成同目录文件。校验不改安装目录、不创建/打开安装锁、不发布恢复目录、不监听端口、不访问网络或上游。
- 所有退出路径在返回前关闭已打开的文件和数据库并删除临时目录；成功结果在确认删除成功后返回。失败路径若删除失败仍尽量保留原校验原因，不报告成功；成功路径删除失败返回 `cleanup_failed`。不通过“下次启动清理”掩盖残留。
- 反例：解包出的数据库在 `validateRestoredDatabase` 中会短暂产生临时锁/WAL；这些必须在临时目录内并随目录一起删除，不能成为当前安装锁或遗留文件。

### D5 帮助与 README

- `cmd/model-relay` 顶层列表加入 `verify-backup`，并新增命令级帮助文本，包含：用法、两个参数必需、成功 JSON 字段与示例、失败退出码与 `error_code` 表、解析方式、只代表恢复前材料校验通过，不创建目标目录也不保证恢复目标和发布条件满足。
- `README.md` 的备份/恢复约定段落加入相同调用方式和判断方法，说明无需安装目录、服务或目标数据库；区分 `verify-backup` 与 `restore` 的检查范围，不把通过描述为恢复完成。
- 其他命令的帮助和 README 现有示例不改语义。

## 3. 按 AC 的增量决策

| AC | 改动入口 | 复用点 | 关键反例 | 验证入口 |
| --- | --- | --- | --- | --- |
| AC-1 | `cmd/model-relay/main.go` 接入命令并输出成功 JSON；`backup.go` 的 `VerifyBackup` 返回版本和字节数 | 共用材料校验与成功结果字段；帮助/README 来自 D3、D5 | 打开数据库后临时文件大小变化不应改变 `database_bytes`；通过 `<TMPDIR>` 设为空目录运行，成功声明不依赖安装目录或服务 | `cmd/model-relay` 真实 CLI 用例：临时数据 init→非空 backup→verify，解析 JSON 并核对版本、字节数；帮助测试核对文字与命令列表 |
| AC-2 | `backup.go` 共用校验和原因码；`store.go` 密钥解封哨兵；`main.go` 参数解析与失败 JSON | D2 的提取/数据库校验与现有恢复规则同源；D3 固定安全文案 | 同时坏归档和坏密钥按恢复顺序报归档；缺参数、未知/多余参数和不可读文件必须非零且 stdout 无 `ok:true`；错误文本不得含测试密钥、生成口令或业务哨兵 | `internal/relay` 的 `TestBackupVerify...` 覆盖提取分类和数据库/密钥阶段；CLI 表驱动用例覆盖每个原因码与输出不含敏感哨兵 |
| AC-3 | `backup.go` 只在系统临时目录解包并统一清理；`main.go` 不解析安装位置和锁 | D1 的独立参数路径；D4 私有临时目录 | 校验运行期间/之后安装目录及其锁项不变、当前目录为空、输入字节与权限不变；成功和每类失败后临时根目录均为空 | CLI 子进程设置独立 `TMPDIR`、工作目录和安装哨兵目录，运行前后比较文件摘要/模式/目录项；设置已有锁文件或其缺失状态均不被触碰 |
| AC-4 | `cmd/model-relay` 真实二进制隔离用例；`internal/relay/backup_test.go` 的 `TestBackupVerify...` 规则用例 | 同一真实 CLI 生成备份，分别调用 verify 与 restore 到独立空目标；只用临时密钥和测试数据 | 目标目录非空/已有文件是 restore 专有前置条件，不属于材料校验一致性；比较时恢复目标必须隔离为空，不用恢复目标差异推断校验结论；测试不得使用用户安装或真实供应商 | `make dev-go-test PKG=./cmd/model-relay RUN='TestVerifyBackup'`、`make dev-go-test PKG=./internal/relay RUN='TestBackupVerify'`；固定回归选中 `go-cli`、`go-relay-backup` 以及因测试改动触发的 relay 整包 |

## 4. 兼容性与验证边界

- 归档格式、`manifest.json` 和 `relay.db` 不改；`backup`/`restore` 的参数、目标检查、发布结果和可见错误文本保持。`verify-backup` 不增加安装参数，其他 CLI 命令输出不变。
- 模块边界不变：`cmd` 只依赖 `relay` 的公开校验结果，`relay` 不依赖 CLI、临时目录位置或 JSON 字段名；无需更新 `architecture.json` 或 `tests/change-rules.json`。
- 固定回归已覆盖编译、帮助、CLI 包测试、备份模块用例和 relay 包测试。研发定向检查用上述两个 `make dev-go-test`；不新增浏览器旅程（无页面改动），不把命令行验证记为真实供应商或现网恢复证据。
- 未决问题：无。若实现中发现现有 `restore` 的数据库检查无法在不改变其行为的前提下返回分类，应保留 `restore` 文本和顺序，并在 `backup.go` 内用现有校验函数拆分失败阶段，而非复制校验规则。
