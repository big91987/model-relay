# 【产品功能】无需初始化即可查看网关顶层帮助

首次拿到网关二进制的运维人员原先无法直接查看程序用法和支持的命令，需要另外翻阅仓库。现在在干净目录、没有数据目录或密钥的环境中执行 `model-relay --help`、`model-relay -h` 或 `model-relay help`，即可从标准输出看到同一份用法说明和当前全部顶层命令及其简短用途（版本、初始化、启动、备份、恢复、升级、部署契约、重置口令与帮助）。

Closes #230

## 改了什么

- `cmd/model-relay/main.go`
  - 新增共享常量 `topLevelHelp`，包含程序名、Usage 与 8 个业务命令加 `help` 的用途说明（`version` 标注 `--version` 入口）。
  - 在无参数检查之后、版本分支之前处理顶层帮助：`--help`、`-h`、`help` 三者精确匹配且无附加参数时，仅把同一常量写入 stdout 并返回成功；附带任何参数返回固定错误 `help accepts no arguments`，不输出帮助、不解析参数。
  - 帮助分支位于 `flag.NewFlagSet`、`SQLITE_PATH` 读取、路径解析和 `relay` 调用之前，不读写文件、不访问环境、不监听端口、不发起网络请求，也不回显环境变量或参数值。
  - 在共享 flag 解析之前校验顶层命令白名单（`init`、`serve`、`backup`、`restore`、`upgrade`、`deployment-contract`、`reset-password`），其余返回固定错误 `unknown command`，避免 flag 错误回显原始参数或敏感哨兵。
  - 无参数 usage 错误文本、版本分支顺序与文本、已有子命令的参数解析、校验和业务行为均未改动。
- `cmd/model-relay/help_test.go`（新增）
  - 通过真实二进制子进程覆盖 AC-1～AC-3：三入口输出逐字节一致、无效/空白 `SQLITE_PATH` 与 0500 只读空目录、已有哨兵安装数据不被读写、附加参数与未知命令非零失败且不回显哨兵。
- 范围仅限顶层帮助与紧邻的命令行验证；未新增子命令选项、后台接口、存储、前端或部署契约变更，无界面变化，因此没有改动前后截图。

## 如何验证

复现步骤（使用当前分支源码构建，在空目录中执行）：

```bash
go build -o "$TMPDIR/model-relay" ./cmd/model-relay
cd "$(mktemp -d)"
"$TMPDIR/model-relay" --help
"$TMPDIR/model-relay" -h
"$TMPDIR/model-relay" help
"$TMPDIR/model-relay" --help extra   # 应非零失败且 stdout 为空
"$TMPDIR/model-relay" unknown-command # 应非零失败且 stdout 为空
"$TMPDIR/model-relay"                # 应非零失败并保留原 usage 提示
```

实际执行结果（候选源码摘要 `working_tree_sha256=d7f8a47c9f8fa8ef8561a568313606245dc6b569512fe063f06348cfaa29f9a7`，基线 `890131cc45b2426bfe5bfeb6fd5ea2cd18240671`，370 files，go1.27.4）：

- **独立 QA 验收**：AC-1、AC-2、AC-3 全部 PASS，无缺陷、无未验项。
  - 真实子进程：三入口退出码 0、stderr 为空、stdout 逐字节相同（692 字节，sha256 `9c594ebdfbabae22ed46e3d66ed91db900f7fb94c9f7bdc46410c18f6c73cd05`）；空目录与 0500 只读目录下成功且目录保持为空；哨兵 `SQLITE_PATH`/密钥/管理员口令注入后输出不变且无回显，已有哨兵数据目录文件树哈希运行前后一致；`--help` 独立计时约 6.1 ms 正常退出。
  - 失败路径：无参数、未知命令及 8 组非帮助变体、12 组帮助附加参数、版本附加参数均非零失败、stdout 为空、错误信息固定且不含哨兵；现有子命令校验（`deployment-contract`、`backup`、`restore`、`reset-password`、`serve`、`init`、`upgrade`）行为保持。
- **定向 Go 用例**：`make dev-go-test PKG=./cmd/model-relay RUN='TestTopLevel|TestVersionCLI|TestCLIUsageAdvertisesVersion'`，8 个顶层用例全部 PASS。
- **固定回归 `make verify-change`**（回执 `test-results/verification/20261215T003007Z-1388974634`）：`exit_code=0`、`gate_exit=0`、`source_unchanged=true`。
  - `core`：`make format-check`、`make vet`、`make build` 均 exit 0。
  - `go-cli`：`go test -race -count=1 -v -timeout=0 ./cmd/model-relay` exit 0，14 个顶层测试（含 4 个新增 `TestTopLevel*` 及其子用例、既有 CLI/版本/安装/升级/部署契约用例）全部 PASS。
  - `go-relay-smoke`：`make quick-relay-test` exit 0，`internal/relay` 5 个顶层测试全部 PASS。
- **代码审查/架构回执**：`exit_code=0`、`architecture_model_status=no_findings`、`regressions=0`、`unresolved=0`、`advisories=0`。

证据与交付文档：

- 独立验收报告：<https://github.com/big91987/model-relay/blob/workflow/4ecf12564adce8c0ee3511ac983a817b/docs/workflow/runs/4ecf12564adce8c0ee3511ac983a817b/qa/report.md>
- 独立行为脚本日志：<https://github.com/big91987/model-relay/blob/workflow/4ecf12564adce8c0ee3511ac983a817b/docs/workflow/runs/4ecf12564adce8c0ee3511ac983a817b/qa/independent-cli-verify.log>
- 定向 Go 测试日志：<https://github.com/big91987/model-relay/blob/workflow/4ecf12564adce8c0ee3511ac983a817b/docs/workflow/runs/4ecf12564adce8c0ee3511ac983a817b/qa/dev-go-test.log>
- 源码摘要：<https://github.com/big91987/model-relay/blob/workflow/4ecf12564adce8c0ee3511ac983a817b/docs/workflow/runs/4ecf12564adce8c0ee3511ac983a817b/qa/source-evidence.json>
- 验收脚本归档：<https://github.com/big91987/model-relay/blob/workflow/4ecf12564adce8c0ee3511ac983a817b/docs/workflow/runs/4ecf12564adce8c0ee3511ac983a817b/qa/verify.sh.txt>

## 说明与限制

- 本次为纯本机 CLI 改动，无界面变化，未运行浏览器测试或截图。
- 未执行操作系统级系统调用跟踪；“不访问外网/不监听端口/不写文件”由帮助分支在配置解析与 `relay` 调用前直接返回、无 `init()`、6.1 ms 正常退出、只读目录和文件树哈希证据共同确认。
- 固定回归中 6 个 `real-*-private` 真实供应商组因 `private_config_absent` 未运行，不属本次范围。
- 未扩展已有子命令的 `--help` 行为，也未增加子命令选项或逐命令帮助页；如后续新增或移除顶层命令，需同步更新帮助常量和快照测试。
