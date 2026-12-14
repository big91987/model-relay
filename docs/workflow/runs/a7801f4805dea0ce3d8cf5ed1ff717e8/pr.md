# 【产品功能】不启动网关即可查询本机程序版本

运维人员更新网关后、服务尚未启动时，原本只能通过 `deployment-contract` 的整段 JSON 间接核对版本。现在执行 `model-relay version` 或 `model-relay --version` 即可直接得到一行纯版本号，且不依赖本地数据目录、数据库或密钥状态。

## 改了什么

- `cmd/model-relay/main.go`
  - 在 `run(args)` 入口（`flag` 解析、`SQLITE_PATH` 读取以及任何安装数据/网络访问之前）新增 `version` / `--version` 分支：无条件参数时向 stdout 输出一行 `buildVersion` 并退出 0。
  - 复用现有 `buildVersion`（默认 `dev`，构建时通过 `-ldflags "-X main.buildVersion=..."` 注入），与 `deployment-contract` 的 `binary_version` 同源。
  - `version` / `--version` 收到多余参数时返回固定错误 `version accepts no arguments`，退出 1、stdout 为空，错误文本不回显参数或路径。
  - 无参数用法提示加入 `version` 并提示 `(or --version)`；其余命令行为与 `deployment-contract` 输出格式/字段保持不变。
- `cmd/model-relay/version_test.go`（新增）
  - 沿用真实进程 `go build` + `exec.Command` 模式，新增 4 个顶层测试、22 个子用例，覆盖版本输出与注入一致性、本地状态无关性、多余参数拒绝、用法可发现性与部署契约回归。

Closes #207

## 如何验证

用户可复现步骤：

```sh
go build -o model-relay ./cmd/model-relay
./model-relay version              # 输出 dev
./model-relay --version            # 输出 dev
./model-relay version extra        # 退出 1，stdout 为空
./model-relay                      # 退出 1，stderr 用法提示含 version 与 --version
go build -ldflags "-X main.buildVersion=9.9.9-test" -o model-relay-injected ./cmd/model-relay
./model-relay-injected version     # 输出 9.9.9-test
./model-relay-injected deployment-contract   # binary_version 为 9.9.9-test
```

实际执行结果：

- 正式增量回归 `make verify-change`（回执 `test-results/verification/20261214T155649Z-1595537308`，Go 1.27.4）：`exit_code=0`、`gate_exit=0`、`failed_commands=0`、`source_unchanged=true`；选中 `core`（format-check / vet / build）、`go-cli`（`go test -race -count=1 -v -timeout=0 ./cmd/model-relay`，10 个顶层测试、共 32 条 `--- PASS` 含 22 个子用例，0 失败）、`go-relay-smoke`（`make quick-relay-test`），三组均通过。私有供应商分组 `REAL_*` 因 `private_config_absent` 未运行，不在本次范围。
- 独立 QA 黑盒实测 125/125 断言通过：默认构建与注入值 `qa207-4.2.1` 下两个入口均退出 0、stdout 恰为 `dev\n` / `qa207-4.2.1\n`、stderr 为空，且与同一二进制 `deployment-contract` 的 `binary_version` 一致；`deployment-contract` 输出与基线二进制逐字节相同；空目录、无效/空白 `SQLITE_PATH`、只读目录以及含损坏 `relay.db` 与不可读 `relay.key` 的目录下均成功且无文件变化；多余参数（含 `--data-dir`、`--key-file`、`--help`、未知选项）均退出 1、stdout 为空、不回显哨兵路径；无参数 usage 含 `version` 与 `--version`。
- 新增用例在基线 `main.go` 上红灯（`unknown command`、旧 usage 缺 `version`、错误文本非固定错误），在候选上绿灯。
- 代码/架构评审回执（执行 7）：`exit_code=0`、`advisories=0`、`regressions=0`、`unresolved=0`、`baseline_findings=0`、`architecture_model_status=no_findings`，无新增包边界或 `architecture.json` 变更。

独立验收证据：

- [验收报告](https://github.com/big91987/model-relay/blob/workflow/a7801f4805dea0ce3d8cf5ed1ff717e8/docs/workflow/runs/a7801f4805dea0ce3d8cf5ed1ff717e8/qa/execution-8/report.md)
- [黑盒实测日志](https://github.com/big91987/model-relay/blob/workflow/a7801f4805dea0ce3d8cf5ed1ff717e8/docs/workflow/runs/a7801f4805dea0ce3d8cf5ed1ff717e8/qa/execution-8/evidence-blackbox.log)
- [定向测试日志](https://github.com/big91987/model-relay/blob/workflow/a7801f4805dea0ce3d8cf5ed1ff717e8/docs/workflow/runs/a7801f4805dea0ce3d8cf5ed1ff717e8/qa/execution-8/evidence-targeted-tests.log)
- [基线红灯日志](https://github.com/big91987/model-relay/blob/workflow/a7801f4805dea0ce3d8cf5ed1ff717e8/docs/workflow/runs/a7801f4805dea0ce3d8cf5ed1ff717e8/qa/execution-8/evidence-baseline-red.log)

## 说明与限制

- 无界面改动，不涉及截图。
- “不监听端口”由代码位置佐证：版本分支在 `net.Listen` 与任何 `relay.*` 调用之前直接返回；同时实测无文件/目录副作用。由于进程毫秒级退出，未做实时端口占用探测。
- 不改变部署流程、`deployment-contract` 格式或数据库/密钥路径；私有供应商 `REAL_*` 烟测按既有配置缺失跳过，不属于本次范围。
- 本轮仅整理交付说明，变更尚待平台提交、推送与合并。

🤖 Generated with [Claude Code](https://claude.com/claude-code)
