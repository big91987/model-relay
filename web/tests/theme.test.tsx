import { act, render, screen } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  applyTheme,
  browserStorage,
  browserSystemQuery,
  normalizeThemeMode,
  persistThemeMode,
  preferredDark,
  readStoredThemeMode,
  resolveTheme,
  THEME_MODES,
  THEME_MODE_LABELS,
  THEME_STORAGE_KEY,
  type ThemeEnvironment,
} from '../src/shared/theme';
import { ThemePicker } from '../src/shared/ui';
import { ThemeProvider, useTheme } from '../src/app/theme';

type Listener = (event: { matches: boolean }) => void;

function installMatchMedia(initial: boolean) {
  const listeners = new Set<Listener>();
  const media = {
    matches: initial,
    media: '(prefers-color-scheme: dark)',
    onchange: null,
    addEventListener: (_: string, listener: Listener) => listeners.add(listener),
    removeEventListener: (_: string, listener: Listener) => listeners.delete(listener),
    addListener: (listener: Listener) => listeners.add(listener),
    removeListener: (listener: Listener) => listeners.delete(listener),
    dispatchEvent: () => true,
  };
  vi.stubGlobal('matchMedia', vi.fn(() => media));
  return {
    listeners,
    set(matches: boolean) {
      media.matches = matches;
      act(() => {
        for (const listener of [...listeners]) listener({ matches });
      });
    },
  };
}

// Injected environment seam: no global stub or live browser required.
function fakeQuery(initial: boolean) {
  const listeners = new Set<() => void>();
  const query = {
    matches: initial,
    addEventListener: (_: string, listener: () => void) => listeners.add(listener),
    removeEventListener: (_: string, listener: () => void) => listeners.delete(listener),
    dispatch(matches: boolean) {
      query.matches = matches;
      act(() => {
        for (const listener of [...listeners]) listener();
      });
    },
    listenerCount: () => listeners.size,
  };
  return query;
}

function asMediaQuery(query: ReturnType<typeof fakeQuery>): MediaQueryList {
  return query as unknown as MediaQueryList;
}

function Harness({ environment }: { environment?: ThemeEnvironment }) {
  const { mode, setMode } = useTheme();
  return <ThemePicker mode={mode} onChange={setMode} />;
}

function renderPicker(environment?: ThemeEnvironment) {
  return render(
    <ThemeProvider environment={environment}>
      <Harness />
    </ThemeProvider>,
  );
}

function rootTheme() {
  return {
    theme: document.documentElement.getAttribute('data-theme'),
    mode: document.documentElement.getAttribute('data-theme-mode'),
    colorScheme: document.documentElement.style.colorScheme,
  };
}

beforeEach(() => {
  window.localStorage.clear();
  document.documentElement.removeAttribute('data-theme');
  document.documentElement.removeAttribute('data-theme-mode');
  document.documentElement.style.colorScheme = '';
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe('theme contract', () => {
  it('normalizes only the three documented modes', () => {
    expect(THEME_MODES).toEqual(['light', 'dark', 'system']);
    expect(THEME_MODE_LABELS).toEqual({ light: '浅色', dark: '深色', system: '跟随系统' });
    for (const mode of THEME_MODES) expect(normalizeThemeMode(mode)).toBe(mode);
    for (const value of ['', 'sepia', null, undefined, 1, {}]) expect(normalizeThemeMode(value)).toBeNull();
  });

  it('resolves system from the preference and keeps fixed modes fixed', () => {
    expect(resolveTheme('system', true)).toBe('dark');
    expect(resolveTheme('system', false)).toBe('light');
    expect(resolveTheme('dark', false)).toBe('dark');
    expect(resolveTheme('light', true)).toBe('light');
  });

  it('writes only the mode enum under the documented key', () => {
    const storage = { setItem: vi.fn() };
    persistThemeMode(storage, 'dark');
    expect(storage.setItem).toHaveBeenCalledTimes(1);
    expect(storage.setItem).toHaveBeenCalledWith(THEME_STORAGE_KEY, 'dark');
    expect(THEME_STORAGE_KEY).toBe('model-relay.theme');
    expect(() => persistThemeMode(null, 'light')).not.toThrow();
    expect(() => persistThemeMode({ setItem: () => { throw new Error('blocked'); } }, 'light')).not.toThrow();
  });

  it('treats a missing, corrupt or unreadable value as system without rewriting it', async () => {
    expect(readStoredThemeMode(null)).toBe('system');
    expect(readStoredThemeMode({ getItem: () => 'sepia' })).toBe('system');
    expect(readStoredThemeMode({ getItem: () => { throw new Error('blocked'); } })).toBe('system');
    window.localStorage.setItem(THEME_STORAGE_KEY, 'sepia');
    renderPicker();
    expect(rootTheme()).toEqual({ theme: 'light', mode: 'system', colorScheme: 'light' });
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe('sepia');
  });

  it('applies resolved theme and colour-scheme together', () => {
    expect(applyTheme(document.documentElement, 'dark', false)).toBe('dark');
    expect(rootTheme()).toEqual({ theme: 'dark', mode: 'dark', colorScheme: 'dark' });
    expect(applyTheme(document.documentElement, 'system', true)).toBe('dark');
    expect(rootTheme()).toEqual({ theme: 'dark', mode: 'system', colorScheme: 'dark' });
    expect(applyTheme(document.documentElement, 'system', false)).toBe('light');
    expect(rootTheme()).toEqual({ theme: 'light', mode: 'system', colorScheme: 'light' });
  });

  it('reads the OS preference through an injected query and the browser adapter', () => {
    expect(preferredDark({ matches: true })).toBe(true);
    expect(preferredDark({ matches: false })).toBe(false);
    expect(preferredDark(null)).toBe(false);
    installMatchMedia(true);
    expect(preferredDark(browserSystemQuery())).toBe(true);
    expect(browserStorage()).toBe(window.localStorage);
  });
});

describe('theme picker', () => {
  it('offers three labelled, keyboard-operable radios with a visible checked state', async () => {
    installMatchMedia(false);
    const user = userEvent.setup();
    renderPicker();
    const group = screen.getByRole('radiogroup', { name: '主题' });
    expect(group).toBeInTheDocument();
    for (const mode of THEME_MODES) {
      const radio = screen.getByRole('radio', { name: THEME_MODE_LABELS[mode] });
      expect(radio).toHaveAttribute('value', mode);
      expect(radio).toHaveAttribute('name', 'theme-mode');
    }
    expect(screen.getByRole('radio', { name: '跟随系统' })).toBeChecked();
    // Only the checked radio is in the tab order; the group is reachable.
    await user.tab();
    expect(screen.getByRole('radio', { name: '跟随系统' })).toHaveFocus();
  });

  it('switches immediately and persists only an explicit choice', async () => {
    installMatchMedia(true);
    const user = userEvent.setup();
    renderPicker();
    expect(rootTheme()).toEqual({ theme: 'dark', mode: 'system', colorScheme: 'dark' });
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBeNull();

    await user.click(screen.getByRole('radio', { name: '浅色' }));
    expect(rootTheme()).toEqual({ theme: 'light', mode: 'light', colorScheme: 'light' });
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe('light');
    expect(screen.getByRole('radio', { name: '浅色' })).toBeChecked();

    await user.click(screen.getByRole('radio', { name: '深色' }));
    expect(rootTheme()).toEqual({ theme: 'dark', mode: 'dark', colorScheme: 'dark' });
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe('dark');

    await user.click(screen.getByRole('radio', { name: '跟随系统' }));
    expect(rootTheme()).toEqual({ theme: 'dark', mode: 'system', colorScheme: 'dark' });
    expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe('system');
  });

  it('follows live system changes only in system mode and removes the listener on leaving', async () => {
    const media = installMatchMedia(true);
    const user = userEvent.setup();
    renderPicker();
    expect(media.listeners.size).toBe(1);
    media.set(false);
    expect(rootTheme()).toEqual({ theme: 'light', mode: 'system', colorScheme: 'light' });

    await user.click(screen.getByRole('radio', { name: '深色' }));
    expect(media.listeners.size).toBe(0);
    media.set(true);
    expect(rootTheme()).toEqual({ theme: 'dark', mode: 'dark', colorScheme: 'dark' });

    await user.click(screen.getByRole('radio', { name: '跟随系统' }));
    expect(media.listeners.size).toBe(1);
    media.set(false);
    expect(rootTheme()).toEqual({ theme: 'light', mode: 'system', colorScheme: 'light' });
  });

  it('keeps the session choice when storage writes fail and reopens at the default', async () => {
    installMatchMedia(false);
    vi.spyOn(Storage.prototype, 'setItem').mockImplementation(() => {
      throw new Error('storage blocked');
    });
    const user = userEvent.setup();
    const first = renderPicker();
    await user.click(screen.getByRole('radio', { name: '深色' }));
    expect(rootTheme()).toEqual({ theme: 'dark', mode: 'dark', colorScheme: 'dark' });
    expect(screen.getByRole('radio', { name: '深色' })).toBeChecked();
    first.unmount();
    document.documentElement.removeAttribute('data-theme');
    document.documentElement.removeAttribute('data-theme-mode');
    document.documentElement.style.colorScheme = '';
    renderPicker();
    expect(rootTheme()).toEqual({ theme: 'light', mode: 'system', colorScheme: 'light' });
  });

  it('falls back to system when storage reads fail', () => {
    installMatchMedia(true);
    vi.spyOn(Storage.prototype, 'getItem').mockImplementation(() => {
      throw new Error('storage blocked');
    });
    renderPicker();
    expect(rootTheme()).toEqual({ theme: 'dark', mode: 'system', colorScheme: 'dark' });
    expect(screen.getByRole('radio', { name: '跟随系统' })).toBeChecked();
  });

  it('applies persistence and system changes through an injected environment', async () => {
    const query = fakeQuery(true);
    const writes: Array<[string, string]> = [];
    const environment: ThemeEnvironment = {
      storage: { getItem: () => 'dark', setItem: (key, value) => { writes.push([key, value]); } },
      systemQuery: asMediaQuery(query),
    };
    const user = userEvent.setup();
    renderPicker(environment);
    expect(rootTheme()).toEqual({ theme: 'dark', mode: 'dark', colorScheme: 'dark' });
    expect(query.listenerCount()).toBe(0);

    await user.click(screen.getByRole('radio', { name: '跟随系统' }));
    expect(rootTheme()).toEqual({ theme: 'dark', mode: 'system', colorScheme: 'dark' });
    expect(writes).toEqual([[THEME_STORAGE_KEY, 'system']]);
    expect(query.listenerCount()).toBe(1);
    query.dispatch(false);
    expect(rootTheme()).toEqual({ theme: 'light', mode: 'system', colorScheme: 'light' });

    await user.click(screen.getByRole('radio', { name: '浅色' }));
    expect(rootTheme()).toEqual({ theme: 'light', mode: 'light', colorScheme: 'light' });
    expect(query.listenerCount()).toBe(0);
    query.dispatch(true);
    expect(rootTheme()).toEqual({ theme: 'light', mode: 'light', colorScheme: 'light' });
  });

  it('degrades through an injected failing storage without a live browser', async () => {
    const query = fakeQuery(false);
    const environment: ThemeEnvironment = {
      storage: {
        getItem: () => { throw new Error('storage blocked'); },
        setItem: () => { throw new Error('storage blocked'); },
      },
      systemQuery: asMediaQuery(query),
    };
    const user = userEvent.setup();
    const first = renderPicker(environment);
    expect(rootTheme()).toEqual({ theme: 'light', mode: 'system', colorScheme: 'light' });
    await user.click(screen.getByRole('radio', { name: '深色' }));
    expect(rootTheme()).toEqual({ theme: 'dark', mode: 'dark', colorScheme: 'dark' });
    expect(screen.getByRole('radio', { name: '深色' })).toBeChecked();
    first.unmount();
    renderPicker(environment);
    expect(rootTheme()).toEqual({ theme: 'light', mode: 'system', colorScheme: 'light' });
  });
});

describe('pre-paint bundle', () => {
  it('shares the storage key, modes and colour-scheme contract without writing storage', async () => {
    const script = await readFile(join(process.cwd(), 'internal/relay/web/dist/assets/theme-init.js'), 'utf8');
    expect(script).toContain('Generated by web/scripts/theme-init-build.mjs');
    expect(script).toContain('model-relay.theme');
    for (const mode of THEME_MODES) expect(script).toMatch(new RegExp(`["']${mode}["']`));
    expect(script).toContain('prefers-color-scheme');
    expect(script).toContain('data-theme');
    expect(script).toContain('data-theme-mode');
    expect(script).toContain('colorScheme');
    expect(script).not.toMatch(/setItem\s*\(/);
  });
});
