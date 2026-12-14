# Issue #207 研发实现记录

- Run：`a7801f4805dea0ce3d8cf5ed1ff717e8`；节点 development；执行 5；日期 2026-12-14
- 基线：main `6613e6c182024f7de21390bc8ae6798680fc4384`
- 上游设计：`docs/workflow/runs/a7801f4805dea0ce3d8cf5ed1ff717e8/design.md`

## 改动

1. `cmd/model-relay/main.go`
   - 在 `run(args)` 的 `len(args)==0` 检查之后、`flag.NewFlagSet`/`flags.Parse` 与 `SQLITE_PATH` 读取之前新增版本分支：`args[0]` 为 `version` 或 `--version`。
   - `len(args) != 1` 时返回固定错误 `version accepts no arguments`（不回显参数或路径），`main` 写 stderr 并退出 1，stdout 为空。
   - 无多余参数时 `fmt.Fprintln(os.Stdout, buildVersion)` 返回 `nil`，退出 0，stdout 仅一行版本号；复用现有 `buildVersion`（默认 `dev`，`-ldflags "-X main.buildVersion=..."` 注入），与 `deployment-contract` 的 `binary_version` 同源。
   - 无参数 usage 文本加入 `version` 并提示 `(or --version)`。
   - 无新增 import、无架构边界变化，`architecture.json` 未改动；`deployment-contract` 分支与输出不变。
2. `cmd/model-relay/version_test.go`（新增）
   - 沿用 `go build`（真实进程 `exec.Command`、独立捕获 stdout/stderr/退出码）模式。

## AC 与用例映射

| AC | 用例 | 覆盖要点 |
| --- | --- | --- |
| AC-1 | `TestVersionCLIEntriesAndContractAgreement` | 默认构建两个入口退出 0、stdout 恰为 `dev\n`、stderr 为空；`-X main.buildVersion=9.9.9-test` 注入构建输出注入值；同一二进制 `deployment-contract` 为单一 JSON 且 `binary_version` 与版本命令一致、既有 storage 字段保留 |
| AC-2 | `TestVersionCLIIndependentOfLocalState` | 空临时工作目录 + 无效 `SQLITE_PATH`（不存在路径）、空值 `SQLITE_PATH=`、只读空工作目录三种条件下，两个入口均成功输出版本，且工作目录保持为空（不创建文件/目录） |
| AC-3 | `TestVersionCLIRejectsExtraArguments`、`TestCLIUsageAdvertisesVersion` | 两个入口带多余位置参数、`--unknown`、`--help`、`--data-dir`/`--key-file`（含哨兵路径与 `=` 形式）均非零退出、stdout 为空、stderr 为固定错误且不泄露哨兵路径；`-version`、`--version=true` 不被识别为版本入口且失败无 stdout；无参数执行失败且 stderr 含 `version` 与 `--version`；`deployment-contract extra` 被拒绝且 stdout 为空 |

相邻回归：`TestDeploymentContractAndIdempotentUpgradeCLI`（既有，未改动）保持通过；`TestCLISQLitePathLifecycle` 中 `deployment-contract` 断言保留。

## 定向运行结果

先写用例并在未改 `main.go` 的基线上确认失败（真实捕捉原错误）：

- `go test -count=1 -run 'TestVersionCLI|TestCLIUsageAdvertisesVersion' ./cmd/model-relay`
  - 基线失败：`version`/`--version` 均返回 `unknown command` 退出 1；usage 提示不含 `version`/`--version`；多余参数测试因错误文本非固定错误而失败。
- 实现后复跑（相同命令）：
  - `TestVersionCLIEntriesAndContractAgreement` PASS（dev 与注入版本两子用例）
  - `TestVersionCLIIndependentOfLocalState` PASS（两个入口 × 三种本地状态，共 6 子用例）
  - `TestVersionCLIRejectsExtraArguments` PASS（12 个多余参数用例 + 2 个非入口用例）
  - `TestCLIUsageAdvertisesVersion` PASS
  - `PASS ok model-relay/cmd/model-relay`
- `go vet ./cmd/model-relay` 通过；`gofmt -l` 无输出。
- `go test -count=1 -run '^TestDeploymentContractAndIdempotentUpgradeCLI$' -v ./cmd/model-relay` PASS。

复现方法（需先生成嵌入前端产物，如 `make console-build`）：

```sh
go test -count=1 -run 'TestVersionCLI|TestCLIUsageAdvertisesVersion' ./cmd/model-relay
go test -count=1 -run '^TestDeploymentContractAndIdempotentUpgradeCLI$' ./cmd/model-relay
```

## 证据边界与待固定检查

- 不监听端口的验证边界：版本分支位于任何 `flag` 解析、`resolve`/`relay.*` 与 `net.Listen` 调用之前并直接返回，代码位置保证不进入服务启动路径；命令测试以进程立即退出、不依赖数据库/密钥/监听配置、只读目录无写入作为佐证。测试未直接探测端口占用。
- 本地运行使用临时 `GOCACHE` 以避开沙箱对默认缓存目录的写入限制；不影响仓库产物。
- 无界面/交互改动，不适用截图证据（`visual_evidence=not_applicable`）。
- 待自动化回归节点运行 `make verify-change`（预期选中 `go-cli` 与 `go-relay-smoke`）及独立 QA 核对。
