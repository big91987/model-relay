# Issue #207 设计：不启动网关查询本机程序版本

- Run：`a7801f4805dea0ce3d8cf5ed1ff717e8`；节点 design；执行 4；日期 2026-12-14
- 基线：main `6613e6c182024f7de21390bc8ae6798680fc4384`；关联 Issue #207
- 输入：`docs/workflow/runs/a7801f4805dea0ce3d8cf5ed1ff717e8/requirements.md`（AC-1～AC-3）
- 结论：**设计就绪**。改动完全落在既有 `startup` 模块（`cmd/model-relay`）内，是纯本地 CLI 分支；不需要新增包、接口、存储或架构边界调整。需求无缺口，无需回退需求节点。

## 1. 架构评估

- 现有边界：`architecture.json` 中 `cmd/**` 属 `startup` 模块，仅允许依赖 `relay`；本次只在 `cmd/model-relay/main.go` 的 `run` 中新增提前返回分支，不新增 import、不调用 `relay` 的数据库/密钥/网络入口，架构约束不变，`architecture.json` 无需修改。
- 信任与状态边界：版本查询是只读、无状态的本地计算，答案只来自进程内 `buildVersion`，不涉及本地安装事实源。失败路径只向 stderr 输出固定错误文本，不回显参数值或路径，避免泄露凭据或本机路径。
- 未引入抽象：不新增版本服务、接口或独立版本包；`buildVersion` 已是 `deployment-contract`（`binary_version`）、`upgrade`、`/healthz` 的唯一版本源，直接复用。

## 2. 目标行为

- `model-relay version` 与 `model-relay --version`：在 `run` 入口最前（`len(args) == 0` 检查之后、创建/解析 `FlagSet` 与读取 `SQLITE_PATH` 之前）识别并处理；无条件参数时向 stdout 写一行 `buildVersion`（`fmt.Fprintln(os.Stdout, buildVersion)`）并返回 `nil`，由 `main` 正常退出 0。
- 版本值：继续使用 `cmd/model-relay/main.go:22` 的 `var buildVersion = "dev"`，构建注入方式仍为 `-ldflags "-X main.buildVersion=<值>"`（与 `.harness/agent-platform/examples/github/model-relay-preview/controller.py` 一致）。`deployment-contract` 分支不改，天然与版本命令同源。
- 多余参数：当 `args[0]` 为 `version` 或 `--version` 且 `len(args) != 1` 时，直接返回固定错误（如 `version accepts no arguments`），不写 stdout、不打印参数内容；`main` 将其写入 stderr 并退出 1。
- 无参数用法：`run` 的 usage 错误文本加入 `version`，并提示 `--version` 等价入口（例如 `usage: model-relay version|init|serve|backup|restore|upgrade|deployment-contract|reset-password (or --version)`），仍返回错误、退出 1。
- 其余命令路径保持不变；`deployment-contract` 分支继续保留其 `len(args) != 1` 拒绝逻辑和 JSON 输出。

需求歧义处理（按 AC-3 优先）：`version --data-dir <p>`、`--version --key-file <p>` 属于“多余参数”，必须失败且 stdout 为空；AC-2 中“无效数据路径不受影响”通过环境变量 `SQLITE_PATH` 指向无效路径、以及工作目录无数据文件/不可写来验证，而不是通过给版本命令传 `--data-dir` 验证。版本命令的提前返回发生在读取 `SQLITE_PATH` 之前，因此环境变量值不会被解析或校验。

## 3. 研发实现清单

1. **入口与分支**（`cmd/model-relay/main.go`）
   - `run(args []string)`：在 `len(args) == 0` 之后加入 `if args[0] == "version" || args[0] == "--version" { ... }`。
     - `len(args) != 1` → `return errors.New("version accepts no arguments")`。
     - 否则 `fmt.Fprintln(os.Stdout, buildVersion)`；`return nil`。
   - 该分支必须位于 `flag.NewFlagSet`/`flags.Parse`、`os.LookupEnv("SQLITE_PATH")` 和 `switch` 之前；不得调用 `resolve`、`relay.*`、`os` 文件操作或 `net.*`。
   - 更新第 26 行无参数 usage 文本，使 `version` 可见并暗示 `--version`。
   - 复用已有 `buildVersion`、`os.Stdout`、`fmt`，不新增 import。
2. **失败处理与反例**
   - 反例 `model-relay --version extra`、`model-relay version extra`、`model-relay version --data-dir /tmp/x`、`model-relay --version --help`：均非零退出、stdout 为空、stderr 只含固定错误。
   - 反例 `model-relay -version`（单横线）或 `model-relay --version=true`：不视为版本命令；前者落入 `unknown command`（保持现状即可），后者按 `--version` 之外的未知命令处理；不要把 `-version` 误当合法入口，也不要把未知 flag 值回显。
   - 反例构建注入值含空格或特殊字符时不做额外解析，原样单行输出即可；不要为版本输出追加 `v` 前缀或标签。
   - 不修改 `deployment-contract` 的 map 字段/顺序/类型；不要把它改成共享格式化函数从而改变输出。
3. **命令测试**（建议新增 `cmd/model-relay/version_test.go`，沿用 `deployment_test.go`/`main_test.go` 的 `go build` + `exec.Command` 真实进程模式；可复用构建辅助思路）
   - AC-1：默认构建两个入口退出 0，分别用独立 stdout/stderr 捕获，断言 stdout 恰为 `dev\n`、stderr 为空；用 `go build -ldflags "-X main.buildVersion=9.9.9-test"` 构建注入版本二进制，断言两个入口输出 `9.9.9-test\n`，且同一二进制 `deployment-contract` 的 `binary_version` 等于该值（同时断言 contract 输出仍是单一合法 JSON 且含既有字段，AC-3）。
   - AC-2：在全新空临时工作目录、`SQLITE_PATH=/nonexistent/path/relay.db`（及空白/不可用路径等至少一种无效值）下执行两个入口，断言仍成功输出版本且目录前后均为空；可将工作目录设为只读以证明不创建文件/不打开数据库。不监听端口由“分支在任何 `net`/`relay` 调用前返回”的代码位置保证，测试层面以进程快速退出且不依赖任何网络/数据库配置作为佐证，并在 `implementation.md` 说明该证据边界。
   - AC-3：对 `version`、`--version` 各传入未知参数、多余位置参数、`--data-dir`/`--key-file` 选项，断言非零退出、stdout 为空、stderr 不含参数值/敏感路径（如传入哨兵路径，断言 stderr 不包含它）；无参数执行断言非零退出、stderr 含 `version` 且提示 `--version`；`deployment-contract` 回归断言（现有 `TestDeploymentContractAndIdempotentUpgradeCLI` 保持通过，新测试补充版本一致性）。
   - 不为 `deployment_test.go`/`main_test.go` 的既有断言放宽条件。
4. **已有验证入口**
   - 本地命令测试：`go test -count=1 ./cmd/model-relay`（对应 `tests/change-rules.json` 的 `go-cli` 组，`make verify-change` 会自动选中；`cmd/model-relay/*.go` 非测试改动同时触发 `go-relay-smoke`）。
   - 正式回归由自动化回归节点运行 `make verify-change`；本节点不执行、不声明任何 AC 通过。
   - 涉及文件：`cmd/model-relay/main.go`、新增 `cmd/model-relay/version_test.go`。无前端、部署流程、数据库或 `architecture.json` 改动，无需浏览器检查或新增 change rule。

## 4. 风险与开放问题

- 风险：若把版本分支放在 `flags.Parse` 之后，`--version --data-dir x` 会被 flag 解析提前处理而改变错误语义或回显参数；实现必须放在最前。
- 风险：若错误文本拼接 `args`，可能泄露路径/凭据；固定文本即可。
- 无阻塞性开放问题。
