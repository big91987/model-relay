// Entry bundled by web/scripts/theme-init-build.mjs into the blocking
// pre-paint script served as /admin/assets/theme-init.js. The rules live in
// shared/theme.ts; this file only wires the browser environment.
import { applyBootTheme, browserStorage, browserSystemQuery } from '../shared/theme';

applyBootTheme(document.documentElement, browserStorage(), browserSystemQuery());
