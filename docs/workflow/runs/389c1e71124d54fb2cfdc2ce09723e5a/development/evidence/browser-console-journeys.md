# 项目浏览器工具回执摘要（宿主运行，受控非真实供应商）

工具：`mcp__model-relay-cc-development-browser__run`（项目浏览器测试）
候选：工作区当前改动（基线 0b1e810 + Issue #188 修复）
setup 行均报告 `schema=12 sqlite=custom serve=in-process-production-handler policy=controlled-loopback`。

| scope | 实际视口 | 结果 | elapsed_ms |
| --- | --- | --- | --- |
| 390 | 390 | `BROWSER_CONSOLE width=390 result=passed`；`BROWSER_PHASE name=console ... ok=true` | 105635 |
| default | 1280、1440、390 | 三次 `BROWSER_CONSOLE width=<w> result=passed`；`BROWSER_PHASE name=console ... ok=true` | 311713 |

覆盖串（三次相同）：`twelve-pages + ... + speech text-design description create trial select synthesise delete and recovery + records request-id exact query with empty state and invalid-time recovery`，`provider=controlled_http_not_supplier`。
