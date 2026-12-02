import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import {
  applyTheme,
  browserThemeEnvironment,
  persistThemeMode,
  preferredDark,
  readStoredThemeMode,
  subscribeSystemQuery,
  type ThemeEnvironment,
  type ThemeMode,
} from '../shared/theme';

interface ThemeContextValue {
  mode: ThemeMode;
  setMode: (mode: ThemeMode) => void;
}

const ThemeContext = createContext<ThemeContextValue | null>(null);

function paint(mode: ThemeMode, environment: ThemeEnvironment): void {
  if (typeof document === 'undefined') return;
  applyTheme(document.documentElement, mode, preferredDark(environment.systemQuery));
}

// The shell is the single owner of theme state. It is mounted once around the
// whole console; every ThemePicker renders passed-down mode/onChange props.
export function ThemeProvider({ children, environment }: { children: ReactNode; environment?: ThemeEnvironment }) {
  const env = useMemo(() => environment ?? browserThemeEnvironment(), [environment]);
  const [mode, setModeState] = useState<ThemeMode>(() => readStoredThemeMode(env.storage));
  const modeRef = useRef(mode);
  modeRef.current = mode;

  useEffect(() => {
    paint(mode, env);
    if (mode !== 'system') return;
    return subscribeSystemQuery(env.systemQuery, () => {
      // A late event that arrives while a fixed mode is being selected must
      // not repaint the document; the ref is updated before React commits.
      if (modeRef.current !== 'system') return;
      paint('system', env);
    });
  }, [mode, env]);

  const setMode = useCallback(
    (next: ThemeMode) => {
      modeRef.current = next;
      setModeState(next);
      paint(next, env);
      persistThemeMode(env.storage, next);
    },
    [env],
  );

  const value = useMemo(() => ({ mode, setMode }), [mode, setMode]);
  return <ThemeContext.Provider value={value}>{children}</ThemeContext.Provider>;
}

export function useTheme(): ThemeContextValue {
  const value = useContext(ThemeContext);
  if (!value) throw new Error('useTheme must be used inside ThemeProvider');
  return value;
}
