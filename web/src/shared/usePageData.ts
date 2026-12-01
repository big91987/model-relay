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
// stale response can never be attributed to a newer scope.
export function usePageData<T>(load: () => Promise<T>): PageData<T> {
  const console = useConsole();
  const [nonce, setNonce] = useState(0);
  const [state, setState] = useState<{ data?: T; error?: Error; loading: boolean }>({ loading: true });
  useEffect(() => {
    let active = true;
    setState({ loading: true });
    load()
      .then(data => {
        if (!active) return;
        setState({ data, loading: false });
        console.settlePage(true);
      })
      .catch((error: unknown) => {
        if (!active || isStale(error)) return;
        setState({ error: error instanceof Error ? error : new Error(String(error)), loading: false });
        console.settlePage(false);
      });
    return () => {
      active = false;
    };
    // The loader closes over the current scope; nonce is the only input that
    // should trigger a refetch inside one mounted page.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [nonce]);
  return { ...state, retry: () => setNonce(value => value + 1) };
}
