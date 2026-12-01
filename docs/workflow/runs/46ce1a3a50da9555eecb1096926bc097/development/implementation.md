# 研发实现：模型列表「已收藏」按钮悬停反馈（Issue #136）

来源设计：docs/workflow/runs/46ce1a3a50da9555eecb1096926bc097/design.md
性质：纯 CSS 选择器层修复；无后端、API、持久化、权限或架构边界变化。

## 改动清单

1. `internal/relay/web/workspace.css`：在 pressed 静态规则后追加
   `.favorite-toggle[aria-pressed=true]:hover{background:#dde8f9;border-color:#a2b9e3}`（优先级 0-3-0，仅在 hover 覆盖静态底色/边框；文字色不变，未悬停仍与「收藏」区分）。
2. `tests/browser/workspace.test.mjs`：新增 CSS 断言用例「workspace favorited toggle keeps a pressed-scoped hover fill…」，断言无条件区 hover 规则紧随静态规则、静态规则仅出现一次、通用 `button:hover` 与 `:focus-visible` 不变。实现中将静态+悬停两条规则之间的匹配放宽为 `\s*`（两条规则分行书写），其余与设计一致。
3. `tests/browser/console.mjs`：console-real-go-ui 旅程在 `favorites-inflight` 之后、`favorites-filter` 之前新增 `favorites-hover-{width}` 阶段（双视口均执行）：先 `mouse.move(0,0)` 排除上一次点击残留悬停 → 断言静态 rgb(234, 240, 251) → `hover()` 断言背景 rgb(221, 232, 249) + 边框 rgb(162, 185, 227) → 移开恢复 rgb(234, 240, 251) → `focus()` 断言 `:focus-visible` true、outline solid、背景仍为静态色。

## 实际验证（本机）

- `node --test tests/browser/workspace.test.mjs`：47 项全部通过（含新增用例）。
- 首次运行因断言假设两条规则同行而失败，改为 `\s*` 后通过；CSS 行为不受影响。

## 待验项（交固定回归阶段）

- `make verify-quick`（Go build + 真实 HTTP + console-real-go-ui 双视口真实浏览器旅程，含新增 favorites-hover 断言）。本机环境无法绑定相关服务/浏览器端口，按项目约定交由固定测试阶段执行。
- 若 console 旅程失败，按流程交 Host browser recheck（browser_recheck）定向复验。

## 范围外确认

未改 JS、API、持久化；未收藏按钮及其他控件规则未动；architecture.json 无需更新。
