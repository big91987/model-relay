# 研发实现记录：顶层只读帮助（Issue #230）

- Run：`4ecf12564adce8c0ee3511ac983a817b`；节点 development；执行 5
- 基线：`890131c`；分支 `workflow/4ecf12564adce8c0ee3511ac983a817b`
- 设计依据：[design.md](../design.md)

## 改动

1. `cmd/model-relay/main.go`
   - 新增共享常量 `topLevelHelp`，内容与设计稿 2.2 一致，以单个换行结束。
   - 在 `len(args) == 0` 之后、`version` 分支之前处理顶层帮助：`args[0]` 精确匹配 `--help`、`-h`、`help` 时，仅 `len(args) == 1` 写同一常量到 stdout 并成功返回 0；附加参数返回固定错误 `help accepts no arguments`，不写帮助、不解析参数。
   - 在共享 `flag` 解析之前校验顶层命令是否属于 `init`、`serve`、`backup`、`restore`、`upgrade`、`deployment-contract`、`reset-password`；其余返回固定错误 `unknown command`（不再经过 flag 默认输出回显原始参数）。
   - 未改动无参数 usage 错误文本、版本分支顺序与文本、已识别子命令的 flag 定义、校验和业务行为。
2. `cmd/model-relay/help_test.go`（新增）
   - `TestTopLevelHelpEntriesAgree`：AC-1，三入口真实二进制退出码 0、stderr 为空、stdout 与完整预期文本逐字节一致并含全部命令。
   - `TestTopLevelHelpIndependentOfLocalState`：AC-2，无效/空白 `SQLITE_PATH`、0500 只读空目录、已有哨兵数据库与密钥文件不被读取或改写，哨兵不出现在输出中。
   - `TestTopLevelHelpRejectsExtraArguments`：AC-3，三入口附加参数/其他命令/敏感哨兵路径均非零失败，stdout 为空，stderr 仅含固定错误且不回显参数或环境哨兵，工作目录为空。
   - `TestTopLevelUnknownCommandDoesNotEchoArguments`：AC-3，未知命令、非帮助变体（`-help`、`--h`、`--help=true`、`help=true`）及带哨兵参数均非零失败、无回显、无副作用。

## AC 对应用例

| AC | 持久用例 |
|---|---|
| AC-1 | `TestTopLevelHelpEntriesAgree` |
| AC-2 | `TestTopLevelHelpIndependentOfLocalState` |
| AC-3 | `TestTopLevelHelpRejectsExtraArguments`、`TestTopLevelUnknownCommandDoesNotEchoArguments`、既有 `TestCLIUsageAdvertisesVersion`、`TestVersionCLI*` |

## 定向验证

- 改动前基线确认：临时恢复 `HEAD` 版 `cmd/model-relay/main.go` 后运行 `make dev-go-test PKG=./cmd/model-relay RUN='TestTopLevelHelpEntriesAgree'`，退出码 2（新用例失败），随后恢复改动文件。
- 候选定向检查：`make dev-go-test PKG=./cmd/model-relay RUN='TestTopLevelHelp|TestVersionCLI|TestCLIUsageAdvertisesVersion'`，全部 PASS（含 `TestTopLevelHelpEntriesAgree`、`TestTopLevelHelpIndependentOfLocalState`、`TestTopLevelHelpRejectsExtraArguments`、`TestTopLevelUnknownCommandDoesNotEchoArguments`、`TestVersionCLIEntriesAndContractAgreement`、`TestVersionCLIIndependentOfLocalState`、`TestVersionCLIRejectsExtraArguments`、`TestCLIUsageAdvertisesVersion`）。
- `gofmt -l` 无输出。

## 视觉证据

无界面变化，`visual_evidence=not_applicable`。未运行浏览器或前端检查。

## 待固定回归检查项

- `go-cli`：`./cmd/model-relay` 全部测试（含新增帮助用例）；
- `go-relay-smoke`：因非测试源码 `cmd/model-relay/main.go` 变更将自动触发；
- 其余已识别子命令参数、安装、备份恢复、升级、部署契约和启动行为交由固定回归覆盖，未在本次定向范围重复运行。
