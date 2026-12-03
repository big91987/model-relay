# 真实语音 AC-5 字符/金额一致性证据（执行 11 补充）

- Run：`3b656f638c9b1c72f1ce6ca8b727c201`；节点 development；日期 2026-12-03
- 关联：冻结 AC-5（用量/费用/日志关联）、执行 9 的真实 MiniMax 成功回执
- 原则：不新增真实供应商调用、不覆盖原回执；真实核验仍只由固定回归的 `real-speech-private` post 组执行

## 1. 保留的原真实回执（宿主执行 6，执行 9 复核）

- 工作区回执：`test-results/verification/20261202T230456Z-1076818274/real-speech.md`（平台运行产物，未改写）
- 真实结果（脱敏）：系统音色 327 个；`speech-2.8-hd` + `male-qn-qingse`；合成成功；MP3 55,860 字节，`audio/mpeg`；供应商字符用量 32；平台费用 32 微美元、成本 16 微美元；请求状态 success、单位 characters、音频 ready、token 列 NULL。
- 该回执暴露的两个取证缺口（已在本轮修复，未改生产接口）：
  1. 请求记录的 `上游字符用量` 打印为 `0x59cf81bfb9b0`（`%v` 作用于 `*int64` 指针），不是数值 32；
  2. 详情顶层 `fee_status` 为空——该字段只在 CSV 导出与合成响应中投影，详情接口本就不返回；原核验没有改用 `charge_entries` 校验金额。

## 2. 本轮真实验证新增的实际比较

`TestRealProviderSpeechPrivateReference` 仍只做一次 `get_voice` 与一次短文本合成，不增加计费调用。成功路径现在按类型读取已返回的 JSON，并逐一比较：

| 事实 | 来源 | 断言 |
|---|---|---|
| 合成响应 `usage_characters` | 合成响应 | 非空且为正 |
| 响应 `confirmed_characters` | 合成响应 | 等于响应字符数 |
| 详情 `usage_characters` | 同 Request ID 详情 | 等于响应字符数 |
| 详情 `confirmed_characters` | 同 Request ID 详情 | 等于响应字符数 |
| `charge_entries` 数量 | 同 Request ID 详情 | 恰好 1 条 |
| `charge_entries[0].characters` | 同 Request ID 详情 | 等于响应字符数 |
| 响应 `fee_micro_usd` / `charge_entries[0].fee` | 响应 + 详情 | 两者相等，且等于按测试费率 `1000000/百万字符` 应计的金额 |
| 响应 `cost_micro_usd` / `charge_entries[0].cost` | 响应 + 详情 | 两者相等，且等于按测试费率 `500000/百万字符` 应计的金额 |

报告现在写出脱敏的实际数字与一致性，例如保留回执对应的期望格式：

```text
- 字符用量：响应 usage=32 / 详情 usage=32 / 详情 confirmed=32 / charge_entries 条数=1 字符=32
- 费用（微美元）：响应=32 / charge_entries=32（测试费率应为 32）
- 成本（微美元）：响应=16 / charge_entries=16（测试费率应为 16）
- 一致性：一致
```

- 详情顶层 `fee_status` 仍按生产接口原样（空），报告显式说明“详情接口不投影该字段；费用状态以合成响应与 charge_entries 为准”，不再把它当作失败或空值断言。
- 任一数字不一致时，测试以 `billing_consistency` 阶段失败，报告写入脱敏原因（仅字符数与微美元金额），不重试、不产生第二次供应商调用。

## 3. 受控证明（不调用供应商）

- `TestSpeechBillingComparisonCatchesMismatches`：构造一致证据通过；逐一证明 11 类偏差都会被发现——响应字符缺失、响应 confirmed 不一致、详情 usage 不一致、详情 confirmed 不一致、charge 条目缺失、charge 字符不一致、响应 fee 缺失、响应 fee 不一致、charge fee 不符合费率、响应 cost 缺失、charge cost 不一致。
- `TestSpeechBillingComparisonReadsProductFields`：用与生产响应/详情同形的 JSON（`fee_micro_usd`/`charge_entries.fee` 为十进制字符串、`usage_characters` 为数字、`charge_entries.characters` 为数字）解码同一组结构；一致样本通过，仅把详情 confirmed 改成 31 即被拒绝。
- 两个用例都进入固定 Change 回归：`tests/change-rules.json` 新增 `realprovider-harness` 规则 → `go-tests-realprovider` 组（`go test -race -count=1 ./tests/realprovider`），无私有配置时真实用例 Skip，受控断言照常执行；`real-speech-private` post 组保持原命令与私有引用门槛。

## 4. 本轮实际执行

| 命令 | 结果 |
|---|---|
| `go test ./tests/realprovider -run 'TestSpeechBillingComparison' -count=1 -v` | 通过（2 个顶层用例 + 11 个子用例） |
| `go test -race -count=1 ./tests/realprovider` | 通过；无私有配置时真实用例 Skip，未产生供应商调用 |
| `go test ./tests/verify -count=1` | 通过（含新增选择夹具 `realprovider_harness`） |
| `gofmt -l cmd internal tests` / `go build ./...` / `go vet ./...` | 干净/通过 |
| 真实 MiniMax | 本轮未调用：按用户要求只由固定回归 post 组执行；保留执行 6 的成功回执 |
