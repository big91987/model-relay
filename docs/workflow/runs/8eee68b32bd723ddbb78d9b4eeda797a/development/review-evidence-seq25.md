# 架构审查 seq 25 证据归档：frontend_features 归因核对

日期：2026-12-01。用途：按用户补充范围，归档 seq 25 主干报告、候选报告与证据差异，支撑「报告无法证明本次引入或加重」的判定。正式门禁结果（review exit 10，regressions 1 / unresolved 5）保持原样，本归档不修改任何 harness-output 报告。

## 1. 报告标识

| 项 | 主干报告 | 候选报告 |
| --- | --- | --- |
| 文件 | `harness-output/architecture-baseline.json` | `harness-output/architecture/latest-report.json` |
| git_head / 候选 | `08db89d2d23db811c3499f9a29e0e0e1381b2295`（main 基线） | `881150842b6f5c3e0c59769fc5d97098a5ca97e2` |
| snapshot | `cbb69aad6630cdc9fb41da77eee01b2a2f251636484c021ac23e42a331b08882` | `e01e441963deb6163dfc043f90a74ed2ef40a2a475fc49be98f4a204695d15e9` |
| 工具版本 | 0.4.1 | 0.4.1 |
| checked_at | 2026-11-30T16:27:03Z | 同次审查（seq 25） |
| 规则扫描 | conformant | conformant |
| 模型发现数 | 5 | 6 |

disposition（`harness-output/architecture-disposition.json`）：5 项 unresolved + 1 项 new_or_extended（frontend_features）。回执字段 `baseline_findings: 0` 与主干报告实际含 5 条模型发现并存——该字段不是主干报告的发现计数；归因 mismatch 见第 4 节。

## 2. 两份报告中的同一发现（均为 medium，同一检查项 frontend_features）

### 主干报告（main 08db89d）

- 标题：「workspace.js 以单页全局状态和分支渲染承载全部业务功能」
- 影响：单一 state 和 renderPage 分支让租户、模型、密钥、计费、日志和调用测试共享可变状态、加载序列和错误处理；共享 api 在 401/403 时执行 signedOut/clearSensitive。
- 建议：按页面/功能拆为独立 feature 模块；共享 api 只负责传输，不执行 signedOut/clearSensitive。
- 证据：`workspace.js:15`（全局 state）、`workspace.js:238`（`async function renderPage() {`）、`workspace.js:76`（api 内 401/403 业务清理行）。

### 候选报告（88115084）

- 标题：「workspace.js 以全局 state 和单一 renderPage 承载全部业务页面」
- 影响与建议：同主题（共享 state/api、按页面拆分）；并写明「workspace-favorites.js 已展示可复用的注入模式」。
- 证据：`workspace.js:15`（全局 state，引文与主干逐字节相同）、`workspace.js:70`（api 函数签名行）、`workspace.js:240`（`async function renderPage() {`）、`workspace-favorites.js:6`（`createWorkspaceFavorites` 工厂签名，正面示例）。

## 3. 证据行同一性核对

| 结构 | 主干证据行 | 候选证据行 | 核对结果 |
| --- | --- | --- | --- |
| 全局 `state` | workspace.js:15 | workspace.js:15 | 引文逐字节相同；本候选未向 state 增加任何字段 |
| `renderPage` | workspace.js:238 | workspace.js:240 | 同一函数，仅因上方新增 2 行装配代码下移；函数体结构未变 |
| 共享 `api`（含 401/403 清理） | workspace.js:76（函数体内） | workspace.js:70（函数签名） | 同一函数，本候选未触碰；401/403 行在候选中逐字节保留 |

候选唯一新增锚点 `workspace-favorites.js:6` 为报告自述的正面示例（显式注入模式），非问题证据。

## 4. 基于实际 diff 的耦合复核（候选 vs 基线 08db89d）

本需求前端产品 diff 全部条目逐项复核：

| diff 条目 | 是否引入/加重耦合 | 依据 |
| --- | --- | --- |
| `signedOut` 增加 `workspaceFavorites.reset()` | 否 | 功能自有的清理入口，会话层经窄接口调用；两份报告均未引用为证据 |
| 装配行 `const workspaceFavorites = createWorkspaceFavorites({node, button, api, collection, scoped, notice})` | 否 | 两份报告推荐的显式注入模式本身；共享 api 仅作注入传输，模块未新增对全局作用域的读取 |
| 模型页分支改为 `load/filter/toolbar/empty/toggle` 窄接口调用 | 否 | 收藏状态（favoritesOnly）与编排逻辑移出 workspace.js；页面不再持有收藏状态 |
| 向模块传入 `renderPage` 作为 rerender 回调 | 否（未加重） | 主干各页面交互本就走同一渲染入口；以参数注入既有入口未新增共享可变依赖。模块自持局部刷新需先抽取模型页渲染，属用户明确排除的旧页面宽泛重构；两份报告均未引用为证据 |
| 全局 `state` | 缩小 | 相对中间候选删除 `favoritesOnly` 字段；相对基线逐字节一致 |
| renderPage 模型分支 | 缩小 | 内联收藏编排（favoriteButton/onlyFavorites/favoriteBar/过滤/空态）全部移出 |

结论：实际 diff 中不存在可举证的新引入或加重耦合；候选相对基线在该发现指认的结构上是净缩小。

## 5. 归因差异说明与处置

- 候选发现被判 new_or_extended 的直接原因：两份报告对同一结构的标题措辞不同（「单页全局状态和分支渲染」vs「全局 state 和单一 renderPage」）且证据锚点不同（:238/:76 → :240/:70），比对未匹配为同一发现；并非本候选引入了该结构。
- 处置：报告无法证明加重，按用户指示不做任何旧页面重构；本归档 + `implementation.md` 第 11 节记录证据差异，正式门禁结果（exit 10，regressions 1 / unresolved 5）保留原样，由后续正式架构审查与独立 QA 基于本归档复判。
- 其余 5 项 unresolved（relay 包内聚、授权 SQL 重复、routing HTTP/SQL 依赖、Server 共享锁、账单限额规则内联）证据见 disposition，均为主干存量，不在本需求内处理。
