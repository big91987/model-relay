# QA 对比度计算方法与复现

- 结果文件：`contrast-report.json`（脱敏，保留全部样本、阈值与运行期交叉校验）。
- 临时可执行脚本未进入仓库或交付目录：它属于一次性 QA 工具，已移到工作区之外的私有临时目录。以下为等价的完整方法与源码，可复制到私有临时目录后复现。
- 输入：`web/src/styles/theme.css` 的两套 token；不读取产品运行时状态，不修改任何源码。
- 输出：浅色 20 组、深色 20 组 WCAG 2.1 相对亮度比；文本阈值 4.5:1，焦点/非文本/强调 3:1。
- 交叉校验：用同一函数复算浏览器旅程记录的深色样本（页面文本 8.69、表头 8.11、单元格 13.09、错误块 8.88、代码块 13.89），结果必须逐项相等，以证明静态计算与页面 `getComputedStyle` 测量口径一致。

复现步骤（在仓库根目录之外创建一个私有临时目录，把下面代码保存为 `contrast-check.mjs`，然后执行；脚本通过 `THEME_CSS` 指向仓库的 token 文件）：

```bash
THEME_CSS="/absolute/path/to/repository/web/src/styles/theme.css" node contrast-check.mjs > contrast-report.json
```

```js
// QA-only independent contrast check. Parses the two token blocks in
// web/src/styles/theme.css and computes WCAG 2.1 relative-luminance ratios for
// representative text/non-text pairs. It does not modify product sources.
import { readFile } from 'node:fs/promises';

const css = await readFile(process.env.THEME_CSS, 'utf8');

function block(selector) {
  const start = css.indexOf(selector);
  if (start < 0) throw new Error(`missing block ${selector}`);
  const open = css.indexOf('{', start);
  const close = css.indexOf('}', open);
  const tokens = {};
  for (const match of css.slice(open + 1, close).matchAll(/--([\w-]+)\s*:\s*(#[0-9a-fA-F]{6})/g)) {
    tokens[match[1]] = match[2].toLowerCase();
  }
  return tokens;
}

const light = block(':root {');
const dark = block(':root[data-theme="dark"]');

function rgb(hex) {
  return [1, 3, 5].map(index => parseInt(hex.slice(index, index + 2), 16));
}

function luminance(hex) {
  const channel = value => {
    const v = value / 255;
    return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
  };
  const [r, g, b] = rgb(hex).map(channel);
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function ratio(foreground, background) {
  const first = luminance(foreground);
  const second = luminance(background);
  const high = Math.max(first, second);
  const low = Math.min(first, second);
  return Number(((high + 0.05) / (low + 0.05)).toFixed(2));
}

const pairs = [
  ['body_text_on_bg', 'text', 'bg', 4.5],
  ['body_text_on_surface', 'text', 'surface', 4.5],
  ['muted_text_on_bg', 'text-muted', 'bg', 4.5],
  ['strong_text_on_surface', 'text-strong', 'surface', 4.5],
  ['table_head_on_muted', 'text-table-head', 'surface-muted', 4.5],
  ['label_on_surface', 'text-label', 'surface', 4.5],
  ['footer_on_bg', 'text-faint', 'bg', 4.5],
  ['sidebar_meta_on_surface', 'text-sidebar-meta', 'surface', 4.5],
  ['nav_text_on_surface', 'nav-text', 'surface', 4.5],
  ['badge_text_on_badge_bg', 'badge-text', 'badge-bg', 4.5],
  ['error_text_on_danger_bg', 'danger-text', 'danger-bg', 4.5],
  ['notice_text_on_notice_bg', 'text', 'notice-bg', 4.5],
  ['logout_text_on_logout_bg', 'logout-text', 'logout-bg', 4.5],
  ['active_nav_on_accent_soft', 'accent-soft-text', 'accent-soft', 4.5],
  ['code_text_on_code_bg', 'text', 'code-bg', 4.5],
  ['focus_ring_on_bg', 'focus-ring', 'bg', 3],
  ['focus_ring_on_surface', 'focus-ring', 'surface', 3],
  ['control_border_on_surface', 'border-control', 'surface', 3],
  ['accent_on_surface', 'accent', 'surface', 3],
  ['on_accent_on_accent', 'on-accent', 'accent', 4.5],
];

function measure(tokens) {
  return pairs.map(([name, fg, bg, threshold]) => {
    const value = ratio(tokens[fg], tokens[bg]);
    return {
      name,
      foreground: `${tokens[fg]} (--${fg})`,
      background: `${tokens[bg]} (--${bg})`,
      threshold,
      ratio: value,
      pass: value >= threshold,
    };
  });
}

const lightRows = measure(light);
const darkRows = measure(dark);

// Runtime cross-check: the browser journey sampled these exact pairs in dark
// mode; the same math must reproduce them.
const runtime = { page_text: 8.69, table_head: 8.11, table_cell: 13.09, error_block: 8.88, code_block: 13.89 };
const observed = {
  page_text: ratio(dark['text-muted'], dark.bg),
  table_head: ratio(dark['text-table-head'], dark['surface-muted']),
  table_cell: ratio(dark.text, dark.surface),
  error_block: ratio(dark['danger-text'], dark['danger-bg']),
  code_block: ratio(dark.text, dark['code-bg']),
};
const crossCheck = Object.fromEntries(
  Object.keys(runtime).map(key => [key, { runtime: runtime[key], computed: observed[key], match: runtime[key] === observed[key] }]),
);

const report = {
  suite: 'qa-theme-contrast',
  method: 'WCAG 2.1 relative luminance over token pairs parsed from web/src/styles/theme.css; non-text thresholds 3:1',
  light: { failures: lightRows.filter(row => !row.pass).map(row => row.name), rows: lightRows },
  dark: { failures: darkRows.filter(row => !row.pass).map(row => row.name), rows: darkRows },
  runtime_cross_check: crossCheck,
  result: lightRows.every(row => row.pass) && darkRows.every(row => row.pass) && Object.values(crossCheck).every(row => row.match) ? 'passed' : 'failed',
};
console.log(JSON.stringify(report, null, 2));
```
