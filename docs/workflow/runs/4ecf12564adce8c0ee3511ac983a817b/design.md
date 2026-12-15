# 设计方案：无需初始化即可查看网关顶层帮助（Issue #230）

- Run：`4ecf12564adce8c0ee3511ac983a817b`；节点 design；执行 4
- 基线：`890131c`；分支 `workflow/4ecf12564adce8c0ee3511ac983a817b`
- 依据：[requirements.md](requirements.md)、[Issue #230](https://github.com/big91987/model-relay/issues/230)
- 结论：**设计就绪，可交研发实现**。范围仅限 `cmd/model-relay` 的顶层只读帮助与紧邻的命令行验证；不新增子命令选项、配置、接口、持久化或前端变化。

## 1. 架构与影响评估

按架构 Skill 做最小必要评估：

- **受影响责任**：只有 `cmd/model-relay`（`architecture.json` 的 `startup` 模块）在解析命令参数和安装配置之前，识别顶层只读帮助入口并输出一份固定的本机文本。
- **依赖方向不变**：帮助分支只使用 Go 标准库写标准输出，不调用 `relay`、不读环境变量、不访问文件、网络或进程；`startup -> relay` 边界不变。
- **变化面**：`cmd/model-relay/main.go` 增加一个帮助文本常量和顶层帮助分支，并在公共参数解析之前拒绝未知顶层命令；新增 `cmd/model-relay/help_test.go`。不改 `internal/relay`、`web`、存储、安全策略或 `architecture.json`。
- **不引入抽象**：命令只有八个且为静态分发，不增加命令注册表、帮助接口、模板引擎或逐命令帮助框架。帮助文案是一个常量，三个入口共用同一输出路径。
- **可观察承诺**：AC-1～AC-3 定义的退出码、标准输出/错误、无本地状态依赖、无敏感回显和相邻行为保留。无需新增跨页面组件或浏览器旅程。

## 2. 命令行设计

### 2.1 入口顺序与无副作用边界

`run(args []string)` 按以下顺序处理，使帮助和顶层失败在 `flag.NewFlagSet`、`SQLITE_PATH` 读取、路径解析、`relay.ResolveConfiguredLocation`、`relay.OpenAt` 和任何监听之前结束：

1. `len(args) == 0`：保留现有失败，stdout 为空，stderr 仍由 `main` 输出 `Model Relay operation failed: usage: model-relay version|init|serve|backup|restore|upgrade|deployment-contract|reset-password (or --version)`。不改这条提示，现有测试和无参数行为不变。
2. `args[0]` 精确等于 `--help`、`-h` 或 `help`：
   - `len(args) == 1`：把同一个固定常量写入 stdout，返回 `nil`（退出码 0），stderr 为空。
   - `len(args) != 1`：返回固定错误 `help accepts no arguments`，不把帮助写入 stdout，不解析附加参数，不访问环境、文件或网络。
3. `args[0]` 精确等于 `version` 或 `--version`：保持现有分支和错误 `version accepts no arguments`，拒绝任何附加参数（含 `--help`、数据目录或密钥参数）。
4. 其余 `args[0]` 先检查是否是真实顶层命令：仅 `init`、`serve`、`backup`、`restore`、`upgrade`、`deployment-contract`、`reset-password` 通过；其他值立即返回固定错误 `unknown command`，不进入共享 flag 解析，避免 `flag` 把未知命令名或非法参数值写入其用法/错误文本，也避免读取环境。该检查不改变任何已识别子命令的参数解析、校验、错误文本和业务行为。
5. 已识别子命令沿用现有 flag 解析、环境读取、路径解析和分发逻辑，不修改。

精确匹配是必要的：`-help`、`--h`、`--help=true`、`help=true` 等不是帮助入口，走未知命令失败；`version --help`、`--version extra` 仍由版本分支拒绝；`init --help` 等已有子命令行为不在本次扩展范围。

### 2.2 单一帮助内容

三个入口共用以下固定英文文本（与现有英文 CLI 文案一致），以单个换行结束，不含环境变量、路径或运行时值的插值：

```text
Model Relay

Usage:
  model-relay <command> [arguments]
  model-relay --help | -h | help
  model-relay --version

Commands:
  version              Print the build version (also: --version)
  init                 Initialize an installation and print the administrator password once
  serve                Run the local gateway service
  backup               Back up an installation
  restore              Restore an installation from a backup
  upgrade              Upgrade an existing installation
  deployment-contract  Print the deployment contract as JSON
  reset-password       Reset the administrator password from standard input
  help                 Show this help (also: -h, --help)
```

文案约束：只列真实存在的顶层命令和入口；每个真实命令都有一个简短用途；不添加选项清单、示例或子命令专属帮助；不出现 `serve` 的启动行为、网络地址或任何安装/密钥细节。新增或移除顶层命令时必须同步更新该常量，测试锁定完整清单。

### 2.3 失败与敏感信息处理

- 新增错误只用固定字符串；不把 `args`、命令名、选项值、`SQLITE_PATH` 或其他环境变量拼入错误或帮助文本。
- 未知命令检查放在 flag 解析之前，防止 `flag` 默认用法信息回显未知命令名或参数中的敏感路径/密钥。
- 帮助路径只调用标准输出写入，不创建、修改或删除文件，不读取安装目录、密钥、数据库或备份，不监听端口、不启动 goroutine/子进程、不发起网络请求。
- `main` 的退出码与错误前缀保持不变；失败路径继续不向 stdout 写帮助或部分结果。

## 3. AC 覆盖清单与测试设计

固定回归 `go-cli` 已运行 `go test -race -count=1 -v -timeout=0 ./cmd/model-relay`，改动命中 `cmd/model-relay/*.go` 时自动选中；非测试源码再触发 `go-relay-smoke`。新增测试放在现有 `cmd/model-relay` 包中即可进入固定回归，无需修改 `tests/change-rules.json` 或 `architecture.json`。研发定向检查使用 `make dev-go-test PKG=./cmd/model-relay RUN='TestTopLevelHelp|TestVersionCLI|TestCLIUsageAdvertisesVersion'`，并复用包内 `buildCLIBinary`（同一构建参数只编译一次）、`runCLI`、`requireNonZeroExit`、`requireEmptyDirectory`。

新增 `cmd/model-relay/help_test.go`，测试真实二进制子进程，不调用内部辅助函数作为通过依据：

| AC | 必须覆盖的用户行为 | 新增定向用例要点 | 固定回归归属 |
|---|---|---|---|
| AC-1 | `--help`、`-h`、`help` 各以退出码 0 结束，stderr 为空，stdout 非空且三者逐字节相同；给出 `model-relay`、基本用法、全部真实命令及简短用途，明确包含 `version`/`--version`、`init`、`serve`、`backup`、`restore`、`upgrade`、`deployment-contract`、`reset-password`，没有虚构命令 | `TestTopLevelHelpEntriesAgree`：分别在独立空目录运行三个入口，与同一份完整预期文本比较；确认包含完整命令清单和帮助入口，且输出以单换行结束 | `go-cli` |
| AC-2 | 空目录、只读目录、无数据目录/密钥/数据库/备份时成功且内容相同；无效或空白 `SQLITE_PATH` 不影响；不创建/改动文件，不回显环境变量值或敏感内容；输出后直接结束 | `TestTopLevelHelpIndependentOfLocalState`：覆盖无效哨兵 `SQLITE_PATH`、空白 `SQLITE_PATH`、0500 只读空目录；每个入口输出等于预期帮助、stderr 为空、目录仍为空；另验证已有哨兵数据目录/密钥文件内容在帮助前后不变；`SQLITE_PATH` 哨兵不出现在任一输出流 | `go-cli` |
| AC-3 | 三个帮助入口附加额外参数、未知选项或其他命令名均非零失败，stdout 不出现帮助，不执行其他命令，stderr 有错误且不回显参数中的敏感哨兵；无参数、未知命令仍失败；现有子命令与版本查询不变 | `TestTopLevelHelpRejectsExtraArguments`：覆盖 `--help extra`、`-h extra`、`help extra`、`help init`、`help --version`、`--help --data-dir <哨兵>`、`help --key-file <哨兵>` 等；断言非零、stdout 为空、stderr 含 `help accepts no arguments`、不含哨兵路径或 `SQLITE_PATH` 哨兵、工作目录为空。`TestTopLevelUnknownCommandDoesNotEchoArguments`：未知命令及带哨兵参数/未知命令名本身时仅报 `unknown command`，无回显、无副作用。非帮助变体 `-help`、`--help=true` 等仍失败且不输出帮助 | `go-cli` / 现有 `TestCLIUsageAdvertisesVersion`、`TestVersionCLI*` |

需要保留并依赖的现有覆盖（不改断言）：

- `TestVersionCLIEntriesAndContractAgreement`、`TestVersionCLIIndependentOfLocalState`、`TestVersionCLIRejectsExtraArguments`：`version`/`--version` 的构建版本输出、无状态依赖和附加参数拒绝。
- `TestCLIUsageAdvertisesVersion`：无参数失败时 stdout 为空且 stderr 可发现 `version` 与 `--version`。
- `TestCLIInstallationCommands`、`TestDeploymentContractAndIdempotentUpgradeCLI`、`TestCLISQLitePathLifecycle`、`TestCLIServeRejectsLegacySchema` 等：现有子命令参数、安装、备份恢复、升级、部署契约和启动行为保持。

测试不把“HTTP 端口未监听”或“未访问外网”建造成依赖宿主沙箱/网络拒绝的断言；该保证由帮助分支在 flag、环境、路径和 `relay` 调用之前直接返回固定文本的结构与上述无状态/无副作用证据共同确认。无浏览器旅程、无前端组件测试、无条件私有供应商测试需要新增或运行。

## 4. 关键反例与研发注意点

- 不要在 `flag.Parse` 或 `os.LookupEnv("SQLITE_PATH")` 之后处理顶层帮助；不要用 `flag` 的 `-h` 默认机制，它写 stderr 并以错误结束，不能满足 `--help`/`-h` 成功且 stdout 一致。
- 不要按前缀或大小写宽松匹配帮助入口；`--help=true`、`-help`、`--h` 必须继续失败。
- 三个入口必须调用同一输出点，不能各自维护文案或换行；stdout 必须逐字节相同。
- `help extra` 不能被解析成 `help` 之后再忽略附加参数，也不能执行 `extra` 指向的命令（尤其 `help init`）。
- 帮助失败、未知命令失败不要把原始参数、未知命令名或环境变量插入错误文本；未知命令应在 flag 解析前拒绝。
- 不改无参数错误文本和版本分支顺序，不把子命令的 `--help` 行为扩展为新的承诺；子命令 flag 解析及错误文本保持原样。
- 帮助文案不得列出不存在的命令/选项；新增命令时同步更新常量与快照测试。

## 5. 未决问题

无。
