# 同版固定 Change 回归回执复核（QA 执行 21）

- 回执目录（仅本地，`test-results/` 被 Git 忽略）：`test-results/verification/20261203T005503Z-751167844/`
- 命令：`make verify-change`（`go run ./tests/verify -change`，tests 节点执行 19）
- 基线/候选 HEAD：`4fa636bc54aedffe5795f421e320f30bda75dde1`
- 候选工作树摘要：`source_before` 与 `source_after` 均为
  `working_tree_sha256=cafce2f483eaa41b1b65753c8016b0965df2cfa70ae045408a2429708e720145`（272 files，未变化）
- `gate_exit=0`；`GATE_END exit=0 failed_commands=0`；`verify.log` 1,106,221 字节，未截断
- 依赖回执：playwright 1.59.1 / react 19.3.1 / vite 7.3.8 / typescript 5.9.3 / Chromium 147.0.7727.15（candidate/node_modules）

## 执行组

| 组 | 退出码 | 备注 |
|---|---|---|
| `full-quick: make verify-quick-gates` | 0 | format / go mod verify / vet / quick-go-test / build / frontend / browser-quick |
| `go-tests-browser: go test -race ./tests/browser` | 0 | |
| `go-tests-realprovider: go test -race ./tests/realprovider` | 0 | 受控断言；无私有配置时真实用例 Skip |
| `go-relay: go test -race -v ./internal/relay -parallel=4` | 0 | 702.7s，含全部 17 个 `TestSpeech*` 顶层用例 |
| `real-speech-private`（post） | 0 | 私有配置存在时在受控回归成功后执行一次系统音色查询与一次短文本合成；`REAL_SPEECH status=ran exit=0 config_source=workspace report=real-speech.md` |

## 日志扫描

- `--- PASS` 714 行；`--- FAIL` 0；`panic:` 0
- 唯一 `--- SKIP: TestConsoleClockRecoveryWorker`——源码注明仅隔离恢复子进程运行，不是语音覆盖缺口
- 本回执中 17 个 `TestSpeech*` 顶层用例全部 PASS（含 11 个子例权限矩阵、9 个子例故障矩阵）
- 日志中 `MINIMAX_API_KEY` / 工作区私有文件名出现 0 次；无 `Bearer <长串>` 或 `sk-` 形态凭据

## 真实语音脱敏结果（同回执 `real-speech.md`）

- 系统音色查询成功：327 个系统音色，选用 `male-qn-qingse`（青涩青年音色）
- 合成成功：模型 `speech-2.8-hd`，32 字符，MP3 64,500 字节，`audio/mpeg`
- 平台费用 32 微美元 / 成本 16 微美元（测试费率 1,000,000 / 500,000 微美元/百万字符），`fee_status=confirmed`
- 请求记录：成功、`usage_unit=characters`；响应 usage=32 / 详情 usage=32 / confirmed=32 / `charge_entries` 1 条字符=32；token 字段 NULL（不适用）
- 一致性：一致；总结论“真实供应商路径成功”；报告不含凭据、上游地址、文本或厂商原文

## QA 同版核对

- QA 本轮重算 `go run ./tests/evidence`：`working_tree_sha256=cafce2f4…`，与回执 `source_before/after` 完全一致
- 候选 commit `5ba41d19d8f168dc9cc5b8882410c5f61e1e3a03`（code_review 执行 20）的 6,360 个文件 blob 与当前工作树逐字节一致（0 不一致、0 缺失）
- 本回执可作为当前候选的固定回归证据复用；QA 未重新发起真实计费调用
