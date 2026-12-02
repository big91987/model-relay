// The single theme source: mode parsing, persistence, system preference and
// root attributes live here. The pre-paint bundle (app/theme-preflight.ts) and
// the shell theme provider (app/theme.tsx) both consume this module, so a
// storage-key or mode change is made in exactly one place. Persistence and
// system-preference accessors take injected collaborators; only the thin
// browser adapters below touch `localStorage`/`matchMedia`.
export const THEME_STORAGE_KEY = 'model-relay.theme';

export type ThemeMode = 'light' | 'dark' | 'system';
export type ResolvedTheme = 'light' | 'dark';

export const THEME_MODES: readonly ThemeMode[] = ['light', 'dark', 'system'];
export const THEME_MODE_LABELS: Record<ThemeMode, string> = {
  light: '浅色',
  dark: '深色',
  system: '跟随系统',
};

export const THEME_DARK_QUERY = '(prefers-color-scheme: dark)';

export type ThemeStorage = Pick<Storage, 'getItem' | 'setItem'>;
export type ThemeStorageReader = Pick<Storage, 'getItem'>;
export type ThemeStorageWriter = Pick<Storage, 'setItem'>;

export interface ThemeEnvironment {
  storage: ThemeStorage | null;
  systemQuery: MediaQueryList | null;
}

export function normalizeThemeMode(value: unknown): ThemeMode | null {
  return typeof value === 'string' && (THEME_MODES as readonly string[]).includes(value) ? (value as ThemeMode) : null;
}

export function resolveTheme(mode: ThemeMode, prefersDark: boolean): ResolvedTheme {
  if (mode === 'dark') return 'dark';
  if (mode === 'light') return 'light';
  return prefersDark ? 'dark' : 'light';
}

export function readStoredThemeMode(storage: ThemeStorageReader | null): ThemeMode {
  if (!storage) return 'system';
  try {
    return normalizeThemeMode(storage.getItem(THEME_STORAGE_KEY)) ?? 'system';
  } catch {
    return 'system';
  }
}

export function persistThemeMode(storage: ThemeStorageWriter | null, mode: ThemeMode): void {
  if (!storage) return;
  try {
    storage.setItem(THEME_STORAGE_KEY, mode);
  } catch {
    // Storage is unavailable; the choice still applies for this session.
  }
}

export function preferredDark(query: Pick<MediaQueryList, 'matches'> | null): boolean {
  if (!query) return false;
  try {
    return query.matches === true;
  } catch {
    return false;
  }
}

export function applyTheme(root: HTMLElement, mode: ThemeMode, prefersDark: boolean): ResolvedTheme {
  const resolved = resolveTheme(mode, prefersDark);
  root.setAttribute('data-theme', resolved);
  root.setAttribute('data-theme-mode', mode);
  root.style.colorScheme = resolved;
  return resolved;
}

// The blocking pre-paint entry point: same rules as the shell provider, run
// before the module bundle so a stored dark mode never flashes light.
export function applyBootTheme(
  root: HTMLElement,
  storage: ThemeStorageReader | null,
  query: Pick<MediaQueryList, 'matches'> | null,
): ResolvedTheme {
  try {
    return applyTheme(root, readStoredThemeMode(storage), preferredDark(query));
  } catch {
    try {
      root.setAttribute('data-theme', 'light');
      root.setAttribute('data-theme-mode', 'system');
      root.style.colorScheme = 'light';
    } catch {
      // No document surface available; nothing to paint.
    }
    return 'light';
  }
}

// Browser adapters: the only place the module reaches the ambient document
// environment. Callers that need a seam (tests, alternate hosts) construct a
// ThemeEnvironment directly instead.
export function browserStorage(): ThemeStorage | null {
  try {
    return typeof window === 'undefined' ? null : window.localStorage;
  } catch {
    return null;
  }
}

export function browserSystemQuery(): MediaQueryList | null {
  if (typeof window === 'undefined' || typeof window.matchMedia !== 'function') return null;
  try {
    return window.matchMedia(THEME_DARK_QUERY);
  } catch {
    return null;
  }
}

export function browserThemeEnvironment(): ThemeEnvironment {
  return { storage: browserStorage(), systemQuery: browserSystemQuery() };
}

export function subscribeSystemQuery(query: MediaQueryList | null, listener: () => void): () => void {
  if (!query) return () => {};
  if (typeof query.addEventListener === 'function') {
    query.addEventListener('change', listener);
    return () => query.removeEventListener('change', listener);
  }
  if (typeof query.addListener === 'function') {
    query.addListener(listener);
    return () => query.removeListener(listener);
  }
  return () => {};
}
