# Model Relay 测试

开发时可用 `make verify-change` 按改动选测试，`make verify-quick` 跑整套快测，`make verify` 跑完整回归。

## 按改动选测

Harness 建任务分支时记录起点，并通过 `HARNESS_BASE_COMMIT` 交给测试命令。本机可以用 `VERIFY_CHANGE_BASE=origin/main make verify-change`，把 `origin/main` 换成实际比较起点。

```mermaid
flowchart TD
    A["Harness 建任务分支并记下起点"] --> B["比较起点和当前代码，列出改动文件"]
    B --> C["按项目规则选测试<br/>有规则之外的改动时，额外跑整套快测"]
    C --> D["在隔离目录执行并记录结果"]
    D --> E["按验收条件核对回执<br/>独立 QA 补验关键操作和覆盖缺口"]
```

用例由项目的 [选测规则](change-rules.json) 管理。规则按目录或模块维护：

| 改动示例 | 执行范围 |
| --- | --- |
| `web/src/styles/app.css` | 跑 390px 的真实控制台浏览器旅程。 |
| `web/src/features/models.tsx` | 跑 React 组件测试和 390px 的真实控制台旅程。 |
| `web/src/shared/ui.tsx` | 跑 React 组件测试和三视口控制台旅程。 |
| `internal/relay/backup.go` | 跑 Relay 包测试。 |
| `internal/relay/server.go` | 跑 Relay 包测试和三视口控制台旅程。 |

各组去重，格式检查、`go vet` 和构建保留。规则之外的改动会触发整套快测，仍保留快测未覆盖的已命中检查，例如 Relay 包回归和浏览器工具的 Go 测试。整套快测先构建控制台，后续 Go 测试引用本次构建生成的前端产物。回执会列出规则之外的文件和实际执行的测试组。Git 无法比较起点或没有检测到改动时，程序给出失败原因。纯文档改动只跑基础检查，回执注明产品用例数为 0。

新增用例放到已有分组，例如 `internal/relay/*_test.go`、`web/tests/` 或 `tests/browser/*.test.mjs`。新模块和跨模块依赖在规则表登记。合入前可用 `make verify-change-selftest` 在临时检出中验证样式和 Go 两类真实改动。

在输出的 `verification_receipt` 目录打开 `state.json` 和 `verify.log`，查看比较起点、改动文件、选测原因、实际执行命令、退出码和耗时。选测结果覆盖回执里实际执行的检查。
