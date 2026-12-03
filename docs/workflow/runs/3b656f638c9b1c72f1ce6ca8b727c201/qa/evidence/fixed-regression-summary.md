# 同版固定回归与真实语音回执摘要（QA 复核）

- 回执目录：`test-results/verification/20261202T235102Z-1818552047/`
- 命令：`make verify-change -> isolated change selection`（`go run ./tests/verify -change`）
- 基线/候选 HEAD：`4fa636bc54aedffe5795f421e320f30bda75dde1`
- source_before/after `working_tree_sha256`：`8df0988775a197816b7848d62a26c925ac3ed6f837862b02c6918e629f62684c`（272 files，未变化）
- gate_exit：0；GATE_END failed_commands=0；verify.log 1,101,234 字节，未截断
- 选择结果：widened；组 full-quick、go-tests-browser、go-tests-realprovider、go-relay 全部 exit=0
- 日志扫描：`--- FAIL` 0；`panic:` 0；`--- SKIP` 只有 `TestConsoleClockRecoveryWorker`（仅隔离恢复子进程运行，源码注释 `isolated recovery subprocess only`，非本次语音覆盖缺口）
- 真实语音 post 组：`real-speech-private` exit=0，`TestRealProviderSpeechPrivateReference` PASS（5.04s）；
  `REAL_SPEECH status=ran exit=0 config_source=workspace report=real-speech.md`
- 真实语音脱敏结果（`real-speech.md`）：目标域名解析成功；系统音色查询成功（327 个系统音色，选用 male-qn-qingse / 青涩青年音色）；合成成功（speech-2.8-hd，32 字符，MP3，音频 63,348 字节）；请求记录 usage=32/confirmed=32、charge_entries=1 条字符=32、响应 fee=32/cost=16 微美元，按测试费率（1,000,000 / 500,000 微美元/百万字符）一致；Token 字段 NULL（不适用）；总结论“真实供应商路径成功”。
- 真实性边界：该回执由固定 Connector 使用工作区私有引用（0600、Git 忽略）在受控回归成功后执行；报告未包含凭据、上游地址、文本或厂商原文。独立 QA 未重复发起真实计费调用，复核同版回执与报告数字。
