# 独立验收报告：无需初始化即可查看网关顶层帮助（Issue #230）

- Run：`4ecf12564adce8c0ee3511ac983a817b`；节点 `qa`；执行 8；冻结工作流版本 41
- 验收对象：基线 `890131cc45b2426bfe5bfeb6fd5ea2cd18240671`（main），候选改动 `cmd/model-relay/main.go`（修改）与 `cmd/model-relay/help_test.go`（新增）；未提交工作树
- 独立源码摘要：`make dev-evidence` 输出 `working_tree_sha256=d7f8a47c9f8fa8ef8561a568313606245dc6b569512fe063f06348cfaa29f9a7`（370 files，go1.27.4），与固定回归回执 `state.json` 的 `source_before`/`source_after` 及 `source-evidence` 阶段输出完全一致
- 设计/需求依据：`requirements.md`、`design.md`、`development/implementation.md`
- 结论：**通过**。AC-1～AC-3 均有独立实测与固定回执佐证，未发现缺陷或未验项

## 环境、版本与限制（仅列一次）

- 平台：macOS（Darwin 25.6.0）arm64；Go `go1.27.4`；Node `v26.13.0` / npm `11.20.0`（来自固定回执，仅 Go 相关组实际运行）
- 独立实测使用当前工作区候选源码重新编译的二进制：
  `test-results/qa/issue-230/bin/model-relay`（`go build -trimpath`，sha256 `81f4fe4f203c60e517218c9cb40c2d9785b8c7e793aa9e75371e957659cdebba`）
- 定向用例入口：`make dev-go-test PKG=./cmd/model-relay RUN='TestTopLevel|TestVersionCLI|TestCLIUsageAdvertisesVersion'`（非 race；完整包 race 由固定回执承担）
- 独立行为脚本：`test-results/qa/issue-230/verify.sh`（归档为 `qa/verify.sh.txt`，在工作区根目录执行；全部目录、环境变量和 stdout/stderr 断言见 `qa/independent-cli-verify.log`）
- 界面/浏览器：本次无任何前端或界面变化（`visual_evidence=not_applicable`），未运行浏览器工具，无截图缺口
- 私有真实供应商组：固定回执中 6 个 `real-*-private` 组为 `not_run (private_config_absent)`；本次为纯本机 CLI 改动，不涉及真实供应商，不属于验收范围
- 网络/端口/进程限制的取证方式：未运行系统调用跟踪工具；该承诺由帮助分支的直接返回结构与 6.1 ms 内正常退出、无 `init()` 副作用共同确认（见 AC-2 证据）。未测“宿主机外部审计”类结论

## AC 逐项核对

| AC 原文（requirements.md 摘要） | 实际断言与反例检查 | 独立结果 | 证据出处 |
|---|---|---|---|
| **AC-1** 分别单独执行 `model-relay --help`、`model-relay -h`、`model-relay help`：三者都以退出码 0 结束，标准输出为同一份非空帮助内容（三个入口的输出一致），标准错误为空。帮助给出程序名、基本用法，以及当前全部可执行的顶层命令和每项简短用途；至少能明确找到 `version`（含 `--version` 入口）、`init`、`serve`、`backup`、`restore`、`upgrade`，并同样列出当前已有的 `deployment-contract` 与 `reset-password`。列出的每个命令都真实可用，不提示不存在的命令、选项或功能。 | 真实子进程在各自干净目录分别运行三个入口：退出码 0、stderr 为空；三者 stdout 逐字节相同且等于设计稿 2.2 的完整帮助文本（692 字节，sha256 `9c594ebdfbabae22ed46e3d66ed91db900f7fb94c9f7bdc46410c18f6c73cd05`，单个末尾换行）；输出含程序名 `Model Relay`、三行 Usage；`Commands:` 块解析出的命令集合与 `main.go` 顶层分发集合完全相等（`version`、`init`、`serve`、`backup`、`restore`、`upgrade`、`deployment-contract`、`reset-password`、`help`），8 个业务命令均有非空用途说明，`version` 行含 `(also: --version)`。反例检查：若任入口退出码非 0、stderr 非空、输出不是同一份文本或缺少/虚构命令，`assert_zero`/`assert_empty`/`cmp`/命令集合比较都会失败。命令真实可用性由固定回执中现有 CLI 用例通过佐证（`TestCLIInstallationCommands`、`TestDeploymentContractAndIdempotentUpgradeCLI`、`TestCLISQLitePathLifecycle`、`TestCLIServeRejectsLegacySchema`）。 | **PASS**（独立脚本 `AC-1` 全部通过；独立 `make dev-go-test` 中 `TestTopLevelHelpEntriesAgree` PASS；固定回执 `go-cli` 同用例 PASS） | `qa/independent-cli-verify.log`（第 1 节，含完整 stdout 文本与哈希）；`qa/dev-go-test.log`；`qa/verify.sh.txt`；`cmd/model-relay/main.go:24-56,67-73,105-276` |
| **AC-2** 在空目录、只读目录以及没有数据目录、密钥、数据库或备份的机器上，上述三个帮助入口都成功并给出相同内容。执行帮助不读取或改动安装数据（默认或指定数据目录、密钥文件、数据库、备份），不创建、修改或删除任何文件，不读取或输出 `SQLITE_PATH` 等环境变量的值及任何密钥、管理员口令或其他敏感值；即使 `SQLITE_PATH` 为空或指向不存在/不可用位置，帮助也不受影响。命令不监听端口、不启动服务或后台进程，不发起外部网络访问，并在输出后直接结束。帮助与失败提示均不得回显环境变量值、参数中的敏感路径或密钥内容。 | 三入口分别覆盖：(1) 空目录 + `env -i PATH=...` 最小环境，退出 0、精确帮助输出、目录仍为空；(2) `chmod 0500` 只读空目录，退出 0、输出精确一致、目录为空；(3) 注入哨兵环境变量 `SQLITE_PATH=/nonexistent/help-env-secret-sentinel/relay.db`、`RELAY_KEY=key-secret-sentinel-xyz`、`MODEL_RELAY_ADMIN_PASSWORD=admin-secret-sentinel-xyz`，输出仍与预期逐字节一致，stdout/stderr 均无哨兵字符串；(4) `SQLITE_PATH=""` 空白值，三入口输出不变；(5) 预置哨兵安装数据 `data/relay.db`、`relay.key`、`data/backups/backup-1.json` 并指定 `SQLITE_PATH` 指向该库，三入口输出精确且不含内容/路径；运行前后整棵目录树文件哈希一致，条目列表不变（无新增/修改/删除）。结构与退出：帮助分支 `main.go:50-56` 仅 `fmt.Fprint(os.Stdout, topLevelHelp)` 后 `return nil`，位于 `flag.NewFlagSet`（74 行）、`os.LookupEnv("SQLITE_PATH")`（97 行）、`relay.ResolveConfiguredLocation`（102-104 行）及任何 `net.Listen`/relay 调用之前；`cmd/model-relay` 与 `internal/relay` 中无 `func init()`；独立计时 `--help` 墙钟约 6.1 ms、退出 0、stdout 692 字节、stderr 0 字节。反例检查：若帮助读取空白/无效 `SQLITE_PATH` 会失败或改输出；若写文件会被目录空检查/树哈希捕获；若回显环境变量会被哨兵泄漏断言捕获；失败路径回显也在 AC-3 用例中验证。 | **PASS**（独立脚本 `AC-2` 全部通过；独立 `TestTopLevelHelpIndependentOfLocalState` PASS；固定回执同用例 PASS；`internal/relay` 冒烟组全部 PASS） | `qa/independent-cli-verify.log`（第 2 节与 `TIMING` 行）；`qa/dev-go-test.log`；`qa/verify.sh.txt`；`cmd/model-relay/main.go:43-104`；`test-results/verification/20261215T003007Z-1388974634/verify.log` |
| **AC-3** 无参数执行 `model-relay`、执行未知命令（如 `model-relay unknown-command`）、以及在三类顶层帮助入口后附加不受支持的参数（如 `--help extra`、`-h extra`、`help extra`，或伴随未知选项/其他命令名）均以非零退出码失败；失败不把帮助当作成功结果输出到标准输出，不执行其他命令，也不产生数据或网络副作用。错误信息输出到标准错误。保留当前无参数失败时标准输出为空、错误信息仍可发现 `version` 与 `--version` 的行为。现有全部子命令的参数、校验与错误行为保持不变；`version` 与 `--version` 仍仅输出构建版本，拒绝任何附加参数（包括 `--help`、数据目录或密钥参数）；不把已有子命令的 `--help` 行为扩成新的承诺。 | 真实子进程覆盖：(1) 无参数：非零退出（1）、stdout 空、stderr 保留原文 `Model Relay operation failed: usage: model-relay version|init|serve|backup|restore|upgrade|deployment-contract|reset-password (or --version)`，含 `version` 与 `--version`；(2) 未知命令/非帮助变体 8 组（`unknown-command`、带哨兵参数、`--data-dir <哨兵>`、`-help`、`--h`、`--help=true`、`help=true`）：非零、stdout 空、stderr 固定 `unknown command`、不回显命令名/哨兵/环境哨兵、无文件产生；(3) 帮助入口附加参数 12 组（三入口 + `extra`、`help init`、`help --version`、`--help --version`、`--help --data-dir <哨兵>`、`-h --key-file <哨兵>`、`help --key-file <哨兵>`、`help --data-dir=<哨兵>`、`help --unknown=<哨兵>`、`help ""`）：非零、stdout 空、stderr 固定 `Model Relay operation failed: help accepts no arguments`、不回显参数/环境哨兵、不初始化/不产生文件；(4) `version`/`--version`：退出 0、stdout `dev\n`、stderr 空；8 组附加参数（`extra`、`--help`、`--data-dir/--key-file <哨兵>`）非零、stdout 空、stderr `version accepts no arguments`、不回显哨兵、无文件；(5) 现有子命令校验保持：`deployment-contract` 输出合法 JSON（`contract_version=1`），`deployment-contract extra` 报 `unexpected arguments`，`backup` 缺 `--output` 报 `--output required`、未知 flag 报 `flag provided but not defined: -bogus`，`restore` 缺 `--input` 报 `--input required`，`reset-password` 缺 flag 报 `--password-stdin required`，`serve` 非回环/非法监听分别报原固定错误，`init`/`upgrade` 未知 flag 保持 flag 解析错误，`init --help` 仍为原有 `flag: help requested` 失败（未扩成帮助承诺）；上述失败均 stdout 空且工作目录为空。源码 diff 仅新增帮助分支与已识别命令白名单，已识别子命令从 `main.go:74` 起代码未改。反例检查：若 `help extra` 打印帮助或返回 0，stdout/非零断言失败；若未知命令回显哨兵，泄漏断言失败；若现有子命令校验被改动，错误文本/JSON/空目录断言失败。 | **PASS**（独立脚本 `AC-3` 全部通过；独立 `make dev-go-test` 中 8 个定向用例全部 PASS；固定回执 `go-cli` 全包 `-race` PASS） | `qa/independent-cli-verify.log`（第 3 节）；`qa/dev-go-test.log`；`qa/verify.sh.txt`；`git diff cmd/model-relay/main.go`；`cmd/model-relay/main.go:43-110` |

## 固定回归与上游回执复核（同版）

- `make verify-change` 固定回归（节点 tests，执行 6）：回执 `test-results/verification/20261215T003007Z-1388974634`，`exit_code=0`、`gate_exit=0`、`source_unchanged=true`、`candidate_unchanged=true`；源码摘要 `d7f8a47c…` 与独立 `make dev-evidence` 一致（`qa/source-evidence.json`）。
  - `core`：`make format-check`、`make vet`、`make build` 均 exit 0
  - `go-cli`：`go test -race -count=1 -v -timeout=0 ./cmd/model-relay` exit 0，包含新增的 4 个 `TestTopLevel*` 用例与全部既有 CLI 用例（`TestCLIInstallationCommands`、`TestDeploymentContractAndIdempotentUpgradeCLI`、`TestCLISQLitePathLifecycle`、`TestCLIServeRejectsLegacySchema`、`TestVersionCLI*`、`TestCLIUsageAdvertisesVersion` 等）全部 PASS
  - `go-relay-smoke`：`make quick-relay-test` exit 0；`real-*-private` 组 `not_run` 原因为 `private_config_absent`，不属本次范围
- 代码审查/架构回执（节点 code_review，执行 7）：`exit_code=0`、`architecture_model_status=no_findings`、`baseline_findings=0`、`regressions=0`、`unresolved=0`、`advisories=0`、`changed_paths=1`（`cmd/model-relay/main.go`）、`source_unchanged=true`、`candidate=6a163814114b0065d0068615ec6e7f46a1797009`。基线与候选无架构差异；无盘点失败记录。
- 未改动文件核对：`git diff --name-only` 仅 `cmd/model-relay/main.go`；未跟踪 `cmd/model-relay/help_test.go` 与本任务文档目录。无前端、依赖、路由、持久化、部署契约实现变更。

## 缺陷与未验项

- 缺陷：无
- 未验/限制：未执行操作系统级网络/文件访问跟踪（以代码路径结构、无 `init()`、6.1 ms 正常退出、只读/空目录与树哈希证据覆盖）；私有真实供应商组按设计不适用；无界面变化，无需浏览器验证。
- 结论：满足 AC-1～AC-3，可通过 `qa_check` 进入人工确认。
