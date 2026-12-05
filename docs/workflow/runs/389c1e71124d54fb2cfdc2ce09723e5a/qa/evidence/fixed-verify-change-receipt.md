# 固定回归回执摘要（tests 节点，执行 6）

- 回执目录：`test-results/verification/20261205T070209Z-561078214`（`state.json` + `verify.log` 811,796 字节，`log.truncated=false`，sha256 `b3b4f853a65c8dab2008d9df92d02b7d7cc3ac62b4807a83d06709152d0d06c6`）
- 命令：`make verify-change -> isolated change selection`；`exit_code=0`，`gate_exit=0`，`source_unchanged=true`，`candidate_unchanged=true`
- 基线/候选：`0b1e8109d11fbd3cc0d2e77e5a62f8099d11a853` + 本工作区未提交改动；`source_before.working_tree_sha256 = source_after.working_tree_sha256 = b0dd160237fd89ed2ebc0fab13a3739978ff2f9fa99ea53e9f26adc76a154da2`
- 选测：`full-quick`（`make verify-quick-gates`）+ `go-tests-browser`（`go test -race -count=1 ./tests/browser`）
  - widenings：full quick 已包含 `go-tests-verify, node-frontend, node-react-components, node-lint, node-test-files-matched, browser-console-quick`
  - `CHANGE_SELECTION status=ok`，`outside_rules=[]`
- 实际耗时：full-quick `434232 ms` exit 0；go-tests-browser `20087 ms` exit 0；`GATE_END exit=0 failed_commands=0`
- 版本：Go `go1.27.4 darwin/arm64`；Node `v26.13.0`；npm `11.20.0`；Chromium `Google Chrome for Testing 147.0.7727.15`；依赖解析候选 `node_modules`
- lint 实际执行（full-quick 内）：
  - `v10.16.0`
  - `typescript-eslint 8.74.0`
  - `eslint-plugin-react-hooks 7.1.1`
  - 命令 `make lint` 所在组退出 0
- 浏览器实际执行：`go run ./tests/browser -quick`，`BROWSER_PHASE name=console ... ok=true`，1280/1440/390 三视口 `BROWSER_CONSOLE ... result=passed`（`provider=controlled_http_not_supplier`）
- 私有真实供应商组：全部 `not_run`（`private_config_absent`），本单不要求
- **未包含**：`make browser` 的 `migration` 与 `full-console` 阶段（`verify-change` 选测只跑 `-quick`）。完整套件结果不在本回执内。
