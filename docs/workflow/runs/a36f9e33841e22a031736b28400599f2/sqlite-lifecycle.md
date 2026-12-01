# SQLite 独立运行入口与生命周期契约

- Run：`a36f9e33841e22a031736b28400599f2`；节点 design
- 目标：`SQLITE_PATH` 为 `init/serve/upgrade/backup/restore/reset-password` 六条命令提供一致、可验证的数据库坐标；首次初始化、升级、备份恢复与重启保留数据有明确安全规则。
- 本文是实现与测试契约，不声明当前代码已满足。

## 1. 坐标模型

```go
type Location struct {
    Database string // 绝对路径，指向 SQLite 数据库文件
    KeyFile  string // 绝对路径，独立主密钥文件
    DataDir  string // 默认布局为安装目录；自定义布局为数据库父目录
    Custom   bool   // true 表示由 SQLITE_PATH 选择数据库文件
}
```

- 命令层在解析参数后读取一次环境：`sqlitePath, present := os.LookupEnv("SQLITE_PATH")`，并记录 `--data-dir` 是否被显式传入（`flag.Visit`）。
- `relay` 包不直接读环境变量；解析函数接收参数，便于单测与 CLI 注入。
- 默认布局（`SQLITE_PATH` 未设置）：
  - `Database = <abs(--data-dir)>/relay.db`
  - `DataDir = <abs(--data-dir)>`
  - `KeyFile = <abs(--key-file)>`（默认 `relay.key`，按工作目录解析）
  - `Custom = false`
- 自定义布局（`SQLITE_PATH` 设置）：
  - `Database = <abs(SQLITE_PATH)>`（相对路径按当前工作目录解析；父目录符号链接解析后取真实路径）
  - `DataDir = filepath.Dir(Database)`
  - `KeyFile = <abs(--key-file)>`
  - `Custom = true`
- 六条命令在任何文件系统副作用之前完成同一解析与冲突检查。

## 2. 路径解析与拒绝规则

| 条件 | 结果 |
|---|---|
| `SQLITE_PATH` 设置且显式传 `--data-dir` | 错误：`--data-dir cannot be combined with SQLITE_PATH` |
| `SQLITE_PATH` 存在但为空/全空白/含 NUL、CR、LF | 错误：空白或非法路径 |
| 相对路径 | `filepath.Abs` 按当前工作目录解析；不同命令从同一工作目录执行得到同一目标 |
| 父目录不存在或不是目录 | 错误；`init` 不创建自定义布局父目录 |
| 父目录是符号链接 | 解析为真实父目录后继续；目标与锁使用真实路径 |
| 目标已存在且是普通文件 | `init`/`restore` 拒绝（只接受新目标）；`serve`/`upgrade`/`backup`/`reset-password` 接受（必须是普通文件） |
| 目标是目录、符号链接、设备、FIFO 等 | 一律拒绝 |
| 目标不存在 | `init`/`restore` 允许；`serve`/`upgrade`/`backup`/`reset-password` 报安装缺失，绝不自动创建 |
| 密钥路径与数据库规范化后相同 | 错误：密钥必须分离 |
| 密钥路径等于 `<database>-wal`、`<database>-shm`、`<database>.lock` | 错误：密钥必须与 WAL/锁分离 |
| 密钥与数据库已存在且是同一 inode（硬链接） | 使用 `os.SameFile` 判定并拒绝 |
| 备份输出与数据库/密钥/WAL/锁同一路径 | 拒绝；备份输出必须新文件 |
| 目标位于网络文件系统 | 不支持；文档说明必须使用本地磁盘。工具不做不可移植的自动探测，不能把 NFS/SMB 上的成功或失败外推为受支持行为 |

规范化辅助：父目录 `EvalSymlinks` 后与 basename 拼接；密钥与数据库比较使用“解析父目录 + 文件名”；两侧都存在时再做 `os.SameFile`。

## 3. 文件权限

- 进程启动即 `syscall.Umask(0077)`，作为防御层。
- 新建数据库、密钥、锁、备份一律 0600；默认布局数据目录 0700。
- `-wal`/`-shm` 由 SQLite 创建，继承 umask；打开安装后对已存在的数据库、密钥、WAL/SHM、锁执行收紧到 0600；无法收紧则报错退出，不以更宽权限继续。
- 打开既有安装时若发现密钥/数据库权限过宽，收紧后继续；不得静默保留 0644/0666。
- 备份归档 0600，且以 `O_CREATE|O_EXCL` 创建；已存在即失败，不覆盖。
- 不得把密钥、数据库、WAL、备份写入源码目录、仓库、日志或标准输出（`init` 只输出一次性管理员密码）。

## 4. 单实例锁

- 每个数据库使用 `<database>.lock`，以 `flock(LOCK_EX|LOCK_NB)` 持有；锁绑定数据库文件，因此：
  - 同一数据库第二个实例（serve/upgrade/backup/restore/reset-password/init）失败并提示安装正在使用；
  - 不同数据库可并行运行，即使父目录相同。
- 默认布局为兼容旧安装，同时持有 `<data-dir>/.lock` 与 `<data-dir>/relay.db.lock`；自定义布局只持有 `<database>.lock`。
- 锁文件 0600；正常退出只释放 `flock`，不要求删除锁文件。
- 失败清理只删除“本次运行创建且未被其他进程持有”的锁文件；不得删除既有安装的锁文件。
- `serve` 运行期间，`backup`/`upgrade`/`reset-password`/`restore` 因锁冲突失败；`upgrade` 内部先持有同一锁再备份和迁移。

## 5. 六命令行为矩阵

| 命令 | 前置 | `SQLITE_PATH` 行为 | 成功结果 | 失败与清理 |
|---|---|---|---|---|
| `init` | 目标不存在；密钥不存在；默认布局数据目录为空 | 在目标父目录内创建临时数据库，完整建 schema 3、管理员、身份/计费/路由扩展；原子发布到目标；不创建父目录 | 打印一次性管理员密码；数据库/密钥/锁 0600；返回 0 | 只清理本次创建的临时数据库、密钥、空数据目录与锁；不覆盖既有数据库或密钥 |
| `serve` | 数据库存在且为普通文件；密钥匹配；schema 必须为 3 | 同一解析目标；不自动初始化、不迁移 | 监听 loopback；`/healthz` 报告实际 schema | 缺失/非普通文件/密钥不匹配/非 schema 3/锁冲突/监听失败均非零退出，安装保留 |
| `upgrade` | 数据库存在；`--output` 必须提供且为新文件 | 同一解析目标 | schema 1/2→3 或 2→3；返回 JSON `migrated` 或 `already_current` | 先备份；迁移单事务；失败回滚、源数据保留、备份保留；`already_current` 不重复备份 |
| `backup` | 数据库存在；`--output` 新文件 | 同一解析目标 | 先 WAL checkpoint(TRUNCATE)，再生成含 manifest+sha256 的 tar；0600 | 锁冲突/输出已存在/checkpoint 未完成即失败；失败删除本次输出 |
| `restore` | `--input` 归档有效；目标不存在/默认目录为空；密钥匹配归档 | 自定义目标只接受新文件；默认布局只接受空目录 | 校验归档条目、大小、checksum、schema 1/2/3；校验密钥与管理员；原子发布；保留管理员/Key/历史/账单 | 校验失败不发布；临时目录清理；绝不覆盖既有目标；不改密钥 |
| `reset-password` | `--password-stdin`；数据库存在；密钥匹配 | 同一解析目标 | 事务内替换管理员密码盐/哈希；旧密码失效；其他账号/数据不变 | 输入为空/超长/锁冲突/密钥不匹配即失败；不写日志、不回显密码 |

补充：

- `init`/`restore` 的默认布局仍要求数据目录为空；自定义布局只看目标文件是否存在，不要求父目录为空。
- `restore` 必须使用原安装密钥；错误或缺失密钥在发布前失败。恢复不生成新密钥、不重置密码、不修改账单事实。
- `deployment-contract` 增加只读字段 `storage.sqlite_path: true`（附加字段，`contract_version` 保持 1）；断言六命令共享该坐标。该命令仍不得创建任何文件。
- 所有命令的相对路径都按“当前工作目录”解析；同一数据库用绝对路径从不同目录执行得到同一目标。测试覆盖两种调用方式。

## 6. 初始化原子性与首次失败

1. 解析坐标并完成冲突/分离检查。
2. `init`：目标已存在（自定义）或默认目录非空 → 立即失败，不创建密钥。
3. 获取锁。
4. 以 0600 独占创建密钥；若已存在失败。
5. 在数据库同目录创建 `<database>.init-<random>.tmp`，以 `journal_mode=DELETE` 建库并写入完整 schema 3。
6. 事务提交后 `fsync` 数据库与目录，使用 `os.Link(temp, target)` 原子独占发布（目标已存在则失败），随后删除临时文件。
7. 任一步失败：回滚事务、关闭数据库、删除临时文件、删除本次创建的密钥与锁；默认布局若本次创建了空数据目录则删除。不得留下半初始化数据库。

自定义布局的父目录必须事先存在；`init` 不创建它，避免在错误位置生成数据库。

## 7. 升级原子性与失败恢复

```text
解析坐标 → 取锁 → 打开并校验当前 schema/material
  → 若已是目标 schema：只做 integrity_check，返回 already_current（不写备份）
  → 若需要迁移：要求 --output 新文件 → 先 backup（archive+manifest+sha256）
  → 单事务执行 schema 1→2→3 或 2→3（SQLite 事务 DDL）
  → 迁移后 validateConsole/routing/integrity
  → 提交；失败回滚并保留源数据库与已生成备份
```

- 迁移不得部分提交；不得先删表再依赖失败回滚之外的补偿。
- 备份失败则不开始迁移（`upgrade backup failed; no migration performed`）。
- `serve` 从不隐式升级；schema≠3 明确要求 `upgrade --data-dir --key-file --output`。
- 升级后旧管理员、应用 Key、模型/路由、预算、日志、用量与账单保留；旧 Key 归入原有应用租户的规则不变。
- 升级失败测试必须能证明源 `meta.version` 未变、关键表行数未变、备份文件存在且可读。

## 8. 备份、恢复与中断

- 备份：checkpoint 后复制主数据库文件，manifest 记录 schema 版本与 sha256；不归档密钥；归档条目只允许 `manifest.json` 与 `relay.db`，限制条目大小与重复名。
- 恢复：
  1. 校验归档结构与 checksum；
  2. 解压到目标父目录内的临时目录（0600）；
  3. 用目标密钥打开临时库，校验 schema 与 sentinel/管理员；
  4. 自定义布局用同目录硬链接 `os.Link(tempDB, target)` 原子独占发布；默认布局用目录重命名发布；
  5. 发布前再次确认目标不存在/目录为空；发布失败不留下部分目标。
- 硬链接不受支持的文件系统（例如跨设备或某些网络文件系统）明确失败为“filesystem does not support atomic exclusive publish”，不降级为覆盖写。
- 中断（进程被杀）后：临时文件/目录可能残留，但目标要么不存在、要么是完整旧安装；不出现半写目标。下次运行不得把残留临时文件当作安装。

## 9. 重启守恒

同一 `SQLITE_PATH` 停止后重启：

- 不重新 `init`、不重建 schema、不重签 Key、不清空日志/用量/账单；
- 账号、租户、成员、邀请、Key（含轮换代际）、模型/路由、预算/限额、日志、账单与更正全部可读回；
- `serve` 只打开既有数据库并获取锁；
- 测试用真实进程：创建事实 → 停止 → 同路径重启 → 通过 API/页面读回；不得用直接改数据库制造通过。

## 10. 测试矩阵（研发必须落地）

### 10.1 路径单测（无进程）

| 用例 | 期望 |
|---|---|
| 默认布局 | `Database=<data-dir>/relay.db`，`Custom=false` |
| 自定义绝对路径 | `Custom=true`，父目录存在即可 |
| 自定义相对路径 | 按工作目录解析为绝对路径 |
| 空白/NUL/CRLF | 拒绝 |
| 父目录缺失/父路径是文件 | 拒绝 |
| 目标为目录/符号链接/FIFO | 拒绝 |
| 父目录含符号链接 | 解析真实路径 |
| 密钥=数据库 | 拒绝 |
| 密钥=`<db>-wal`/`<db>-shm`/`<db>.lock` | 拒绝 |
| 密钥与数据库硬链接 | 拒绝（`os.SameFile`） |
| `SQLITE_PATH` + 显式 `--data-dir` | 拒绝 |
| 备份输出=数据库/密钥/锁 | 拒绝 |

### 10.2 真实 CLI 进程测试（隔离临时目录/随机端口）

| 场景 | 断言 |
|---|---|
| `init` 自定义成功 | 目标/密钥/锁 0600；父目录其他内容不变；无 `<data-dir>` 侧产物 |
| 重复 `init` / 目标已存在 / 密钥已存在 | 失败且不覆盖；既有文件内容不变 |
| `init` 失败清理 | 无临时数据库、无本次密钥、无本次锁 |
| `serve` 缺库 | 失败且不创建任何文件 |
| `serve` schema 1/2 | 失败并提示显式 upgrade |
| 同库第二 `serve` | 失败；第一实例继续可用 |
| 不同库并行 `serve` | 两个实例都可用、互不影响 |
| `upgrade` 1→3、2→3 | 返回 `migrated`；备份 0600 且可恢复；数据保留 |
| `upgrade` 已最新 | `already_current`；不创建备份；缺 `--output` 失败 |
| `upgrade` 失败注入（预置冲突表/损坏材料） | 源版本与行数不变；备份存在；无部分提交 |
| `backup` | 输出新文件 0600；校验和正确；已存在输出失败 |
| `restore` 新目标 | 数据/账号/Key/账单保留；密钥匹配 |
| `restore` 目标已存在/校验和错/密钥错 | 失败；目标不存在；无覆盖 |
| `reset-password` | 新密码可登录、旧密码失败；数据不变；不回显 |
| 六命令 `SQLITE_PATH` 一致 | 同一数据库被六命令识别；冲突参数在所有命令都失败 |
| 重启守恒 | 同路径重启后账号/租户/Key/模型/预算/日志/账单读回 |
| 权限 | 数据库、密钥、WAL/SHM、锁、备份 0600；默认数据目录 0700 |

### 10.3 证据

- 单测与真实 CLI 测试进入 `go test -race ./...`，由 `make verify` 统一执行。
- 失败历史、完整日志、退出码与源码摘要由固定验证入口保留；定向单测或构建成功不等于 AC2 通过。
- 真实供应商与 #80 出口不在本矩阵；受控 loopback 夹具只证明协议处理，不证明供应商集成。
