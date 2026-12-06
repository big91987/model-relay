import { useEffect, useRef } from 'react';
import { useConsole } from './context';

// usePageReadback completes the shell's acknowledged-write readback once the
// page's own primary reads have finished. Pages that load through usePageData
// get this for free; pages with several independent reads (video, speech,
// playground) aggregate their loading/error state and call this hook. The
// shell's settlePage owns revision matching, so a stale page cannot settle a
// newer readback.
export function usePageReadback(loading: boolean, error?: Error | null): void {
  const console = useConsole();
  const settled = useRef(false);
  useEffect(() => {
    if (settled.current || loading) return;
    settled.current = true;
    if (typeof console.settlePage === 'function') console.settlePage(!error);
    // settlePage is re-created per rendered revision; this hook settles once
    // per mounted page, exactly like usePageData.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loading, error]);
}
