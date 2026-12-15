import { useEffect, useState } from 'react';
import { useConsole } from './context';
import { isStale } from './errors';

export interface PageData<T> {
  data?: T;
  error?: Error;
  loading: boolean;
  retry: () => void;
}

// usePageData loads the current page's facts once per mounted scope. The page
// host remounts on navigation, tenant changes and explicit reloads, so a
// stale response can never be attributed to a newer scope. An optional
// dependency key covers in-page scope changes without a remount (for example
// the usage page's grouping dimension): state is tagged with the key it was
// loaded for, so the first render after a change is already loading and a
// late response from the previous dependency is discarded.
export function usePageData<T>(load: () => Promise<T>, dependency?: string): PageData<T> {
  const console = useConsole();
  const key = dependency ?? '';
  const [nonce, setNonce] = useState(0);
  const [state, setState] = useState<{ key: string; nonce: number; data?: T; error?: Error; loading: boolean }>({
    key,
    nonce: 0,
    loading: true,
  });
  useEffect(() => {
    let active = true;
    setState({ key, nonce, loading: true });
    load()
      .then(data => {
        if (!active) return;
        setState({ key, nonce, data, loading: false });
        console.settlePage(true);
      })
      .catch((error: unknown) => {
        if (!active || isStale(error)) return;
        setState({ key, nonce, error: error instanceof Error ? error : new Error(String(error)), loading: false });
        console.settlePage(false);
      });
    return () => {
      active = false;
    };
    // The loader closes over the current scope; the nonce and dependency key
    // are the only inputs that should trigger a refetch inside one mounted
    // page.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [nonce, key]);
  const retry = () => setNonce(value => value + 1);
  if (state.key !== key || state.nonce !== nonce) return { loading: true, retry };
  return { data: state.data, error: state.error, loading: state.loading, retry };
}
