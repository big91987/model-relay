# 固定增量回归回执复核（tests 节点，执行 15）

- 回执运行目录：`test-results/verification/20261202T003852Z-2197847645/`
- 命令：`make verify-change`（隔离候选副本，`go run ./tests/verify -change`）
- exit_code：0；gate 2026-12-02T00:39:04Z → 2026-12-02T00:59:26Z
- base_commit：`56cb2f23f69f4255138275aeffb18dcf01c347a8`；head 相同（改动为工作区未提交内容）
- 选测：`full-quick`（toolchain 触发，含 `make verify-quick-gates`）+ `go-relay`（`internal/relay/console_assets_test.go` 触发）
- source_before/source_after `working_tree_sha256`：`fb11221615c9db26ba0b0a7f96e95d7d4adb3c4247bf9a3d593786d0ee74b96b`（files=240），`source_unchanged=true`，`candidate_unchanged=true`
- go-relay：`go test -race -count=1 -v -timeout=0 ./internal/relay -parallel=4` exit 0，execute_ms=757886
- 浏览器组（真实 Go 服务、受控 loopback 测试上游、临时 SQLite、in-process production handler）三视口全部 passed：
  - `console-theme` 1280 / 1440 / 390
  - `console-real-go-ui` 1280 / 1440 / 390
  - `console-editor-interruption` 1280 / 1440 / 390
  - `console-faults` 1280 / 1440 / 390
- 浏览器证据（运行目录 `browser/`）：`theme-<width>.json`、`theme-surfaces-<width>.json`、`theme-dark-*.png` 等
- 日志：`verify.log`，1,047,534 bytes，sha256 `e1b92b78a503f8c20948f77ab66c226a75912be0316797b58258044a0d917ba8`；未复制到交付目录（含本机运行路径与运行期数据），以本摘要与保留回执为准
- 版本一致性：QA 在写任何 QA 文档前独立运行 `go run ./tests/evidence`，得到同一 head 与同一 `working_tree_sha256=fb11221…`；写入 QA 文档后复跑仍相同（见 `version-fingerprint.json`）。因此该固定回归回执对应当前被验候选。
