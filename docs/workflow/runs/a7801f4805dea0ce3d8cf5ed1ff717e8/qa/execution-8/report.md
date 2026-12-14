# Issue #207 独立验收报告：不启动网关时查询本机程序版本

- Run：`a7801f4805dea0ce3d8cf5ed1ff717e8`；节点 qa；执行 8；冻结工作流版本 36；日期 2026-12-15
- 分支：`workflow/a7801f4805dea0ce3d8cf5ed1ff717e8`；基线/提交：`6613e6c182024f7de21390bc8ae6798680fc4384`
- 验收对象：工作区改动 `cmd/model-relay/main.go`（M，+11/-1）与新增 `cmd/model-relay/version_test.go`（未跟踪），以及任务文档 `requirements.md`、`design.md`、`development/implementation.md`
- 验收模式：增量验收（首轮，范围限定于 Issue #207 AC-1～AC-3 与相邻 CLI 回归；无界面改动）
- 结论：**Go（验收通过）**。AC-1、AC-2、AC-3 均通过独立黑盒实测与同版自动化回归复核；无缺陷、无未验项。

## 1. 结论摘要

`model-relay version` 与 `model-relay --version` 在当前候选上均以退出码 0 输出恰好一行版本号：开发构建为 `dev`，构建注入版本为注入值，且与 `deployment-contract` 的 `binary_version` 字节级一致。两个入口在无数据库/密钥、无效 `SQLITE_PATH`、只读工作目录以及含损坏数据库文件和不可读密钥文件的工作目录下均成功且不产生任何文件变化。多余参数一律非零退出、标准输出为空、错误文本固定且不回显参数；无参数用法提示可见 `version` 与 `--version`；`deployment-contract` 输出与基线二进制逐字节一致。

## 2. 验收矩阵

关键 AC 原文引自 `docs/workflow/runs/a7801f4805dea0ce3d8cf5ed1ff717e8/requirements.md`。

| ID | 关键 AC 原文 | 实际断言与独立实测 | 证据 | 结论 |
| --- | --- | --- | --- | --- |
| AC-1 | 「两个入口均成功退出（退出码 0）；标准输出仅有一行版本号（含行尾换行），无其他字段或提示文本。」「开发构建（未注入版本）输出 `dev`；注入版本的构建输出注入值，且与同一二进制 `deployment-contract` 输出的 `binary_version` 相同。」 | 独立构建候选默认二进制与 `-ldflags "-X main.buildVersion=qa207-4.2.1"` 注入二进制，从全新空目录分别执行 `version`、`--version`：8 项检查全部 PASS——退出码 0、stdout 精确等于 `b"dev\n"` / `b"qa207-4.2.1\n"`、stderr 为空、目录未新增文件。两个二进制 `deployment-contract` 均为单一 JSON，`binary_version` 分别为 `dev` / `qa207-4.2.1`。 | `qa/execution-8/evidence-blackbox.log`（AC-1 段）；本地用例 `evidence-targeted-tests.log` | Pass |
| AC-2 | 「在未初始化数据库/密钥、无可用本地数据路径的条件下执行两个版本入口；包括通过参数或环境变量（如 `--data-dir`、`SQLITE_PATH`）指向不存在、不可用或无效路径，以及默认工作目录下没有数据文件。」「仍按 AC-1 输出版本并成功退出。过程不创建任何文件或目录、不打开或初始化数据库、不读取密钥、不监听任何端口、不发起服务启动；查询结束后工作目录与数据路径保持调用前状态。」 | 两个入口 × 五种条件（空目录且未设 `SQLITE_PATH`、`SQLITE_PATH` 指向不存在路径、`SQLITE_PATH` 为空、不可写/不存在父目录路径、只读 0500 空目录）以及陷阱目录（含垃圾 `relay.db` 与 mode 000 的 `relay.key`）：全部退出 0、输出 `dev\n`、stderr 空；目录前后快照（条目、类型、权限、大小、SHA-256）完全一致且空目录仍为空；哨兵父目录未被创建；注入构建在无效 `SQLITE_PATH` 下输出注入值。不监听端口由代码位置核对佐证：`cmd/model-relay/main.go:31-37` 在任何 flag 解析、`relay.*` 与 `net.Listen`（`main.go:166`）之前直接返回；包内无 `init()`；`main()` 仅调用 `run` 并在出错时写 stderr 退出。 | `qa/execution-8/evidence-blackbox.log`（AC-2 段）；`cmd/model-relay/main.go:24-37,166,269-276` 静态核对 | Pass |
| AC-3（参数错误） | 「传入多余参数时命令失败（非零退出码），标准输出不出现版本号或任何可被误认成功的输出；错误信息不包含凭据或本机敏感路径。」 | 两个入口 × 8 类多余参数（位置参数 `extra`、`--unknown`、`--help`、`--data-dir <哨兵>`、`--key-file <哨兵>`、`--data-dir=<哨兵>`、空字符串参数、`--listen 127.0.0.1:5544`）以及 `version --version`：全部退出码 1、stdout 为空、stderr 为固定文本 `Model Relay operation failed: version accepts no arguments`，不含哨兵路径或运行目录路径，目录未新增文件。`-version` 与 `--version=true` 按未知命令失败且 stdout 为空。 | `qa/execution-8/evidence-blackbox.log`（AC-3 段） | Pass |
| AC-3（可发现性） | 「无参数执行时仍失败并输出用法提示；提示中可发现 `version` 命令（`--version` 作为等价入口也应被暗示或列出，便于用户发现）。」 | 候选无参数执行退出码 1、stdout 为空、stderr 为 `Model Relay operation failed: usage: model-relay version\|init\|serve\|backup\|restore\|upgrade\|deployment-contract\|reset-password (or --version)`；基线为不含 `version` 的旧 usage 文本。 | `qa/execution-8/evidence-blackbox.log`（USAGE_BASELINE / USAGE_CANDIDATE 行） | Pass |
| AC-3（部署契约不变） | 「`deployment-contract` 输出格式、字段与既有内容保持不变，其 `binary_version` 与版本命令输出一致。」 | 候选与从 `git archive HEAD`（基线 main.go）独立构建的基线二进制在默认构建和注入构建下，`deployment-contract` stdout 逐字节相同；均为单一 JSON，含 `binary_version`、`contract_version=1` 及既有 `storage` 全部字段；`deployment-contract extra` 候选与基线同为退出码 1、stdout 空、stderr `unexpected arguments`。 | `qa/execution-8/evidence-blackbox.log`；同版回归执行 6 | Pass |

## 3. 独立实测与同版回执

1. **独立黑盒实测（本轮）**：在 `test-results/qa-207-exec8/`（Git 忽略目录，`TMPDIR`、`GOCACHE` 指向其内）从当前工作区构建候选二进制，并从 `HEAD` 导出基线源码（补入 Git 忽略的嵌入前端产物 `internal/relay/web/dist`）构建基线二进制；运行独立脚本 `verify.py`，共 125 项断言全部 PASS。日志：`evidence-blackbox.log`。
2. **项目用例定向复跑（本轮）**：`go test -count=1 -run 'TestVersionCLI|TestCLIUsageAdvertisesVersion' ./cmd/model-relay` 在当前候选通过（`ok model-relay/cmd/model-relay`）；将 `version_test.go` 放入基线 `main.go` 代码树复跑，四组用例全部失败（`unknown command`、旧 usage 缺 `version`、多余参数返回 flag/未知命令错误而非固定错误），证明新增用例具备红转绿判别力。日志：`evidence-targeted-tests.log`、`evidence-baseline-red.log`。
3. **同版自动化回归（复用执行 6，未重复运行）**：`make verify-change` 回执 `test-results/verification/20261214T155649Z-1595537308`（`state.json` 与 `verify.log`）：`exit_code=0`、`gate_exit=0`、`failed_commands=0`、`source_unchanged=true`、`candidate_unchanged=true`；选中 `core`（format-check / vet / build）、`go-cli`（`go test -race -count=1 -v -timeout=0 ./cmd/model-relay`）、`go-relay-smoke`（`make quick-relay-test`），三组均 exit 0；`go-cli` 中 `TestVersionCLIEntriesAndContractAgreement`、`TestVersionCLIIndependentOfLocalState`、`TestVersionCLIRejectsExtraArguments`、`TestCLIUsageAdvertisesVersion` 与既有 `TestDeploymentContractAndIdempotentUpgradeCLI`、`TestCLISQLitePathLifecycle` 等全部 PASS。真实供应商分组 `REAL_*` 为 `not_run reason=private_config_absent`，不属于本次范围。
4. **架构与代码评审回执（执行 7）**：`exit_code=0`、`advisories=0`、`regressions=0`、`unresolved=0`、`baseline_findings=0`、`architecture_model_status=no_findings`、`tool_exit_codes.archcheck=0`、`source_unchanged=true`，`base=6613e6c182024f7de21390bc8ae6798680fc4384`。基线与候选均无架构发现，无待处置基线项，不存在“无架构差异依据”与“主干盘点失败”的分项情形。改动仅在既有 `startup` 模块 `cmd/model-relay/main.go` 增加提前返回分支，无新增 import、包边界或 `architecture.json` 变更。

## 4. 反例检查

- AC-1 若实现多输出一行、带 `v` 前缀或输出到错误流，`stdout == want+"\n" && stderr == ""` 会失败；注入构建独立选择值 `qa207-4.2.1`，排除了硬编码 `dev` 仍通过的可能。
- AC-2 若实现读取密钥或打开数据库，mode 000 的 `relay.key` 与垃圾 `relay.db` 陷阱目录（追加校验前后哈希/权限）或只读目录会暴露失败；若创建默认数据目录或文件，空目录快照与不存在 `SQLITE_PATH` 父目录断言会失败。端口不监听未做内核级端口探测，由在 `net.Listen` 之前的提前返回代码位置与无任何副作用佐证，已如实列为证据边界。
- AC-3 若错误路径仍打印版本号，stdout 为空断言会失败；若把参数拼入错误文本，哨兵路径泄露断言会失败；若 `deployment-contract` 格式变化，与基线逐字节比较会失败；若使用旧 usage，`version`/`--version` 可发现性断言会失败。

## 5. 缺陷

无。未发现 P0～P3 缺陷。

## 6. 未执行与环境边界

- 无界面变化（`visual_evidence=not_applicable`），不涉及浏览器/截图检查。
- `REAL_*` 私有供应商测试因 `private_config_absent` 未运行，与本增量和本次固定回归判定无关。
- 不监听端口未进行实时端口占用探测（进程毫秒级退出），采用代码路径静态核对 + 无文件/目录副作用实测。
- 未修改业务实现；候选源码与测试在验收前后保持原样（`git status` 仅显示既有的 `cmd/model-relay/main.go`、`cmd/model-relay/version_test.go` 与本节点新增的验收文档）。

## 7. 环境恢复

临时二进制、基线导出、缓存、临时工作目录与脚本仅位于 Git 忽略的 `test-results/qa-207-exec8/`，未写入业务目录、数据库或用户数据路径；本节点发布的脱敏日志仅写入 `docs/workflow/runs/a7801f4805dea0ce3d8cf5ed1ff717e8/qa/execution-8/`。

## 8. 质量趋势

Issue #207 首轮验收；无上一轮 QA 基线。改动附带真实进程级命令测试并在基线确认红灯、候选转绿，本轮无新增、复发或关闭缺陷；剩余风险仅限于“不监听端口”以代码位置而非端口探测佐证，以及私有供应商烟测按既有配置缺失跳过。

## 9. Go / No-Go

**Go**。AC-1～AC-3 全部通过独立实测与同版回归/架构回执复核，无 P0/P1/P2/P3 缺陷，无未验强制项；可交付人工确认与后续合并流程。
