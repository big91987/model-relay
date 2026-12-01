import { useEffect, useRef } from 'react';
import { useConsole } from './context';

// usePageAction publishes the page-level primary button into the shell.
export function usePageAction(label: string | null, handler: () => void | Promise<void>): void {
  const { setPageAction } = useConsole();
  const handlerRef = useRef(handler);
  const setterRef = useRef(setPageAction);
  handlerRef.current = handler;
  setterRef.current = setPageAction;
  useEffect(() => {
    if (!label) {
      setterRef.current(null);
      return;
    }
    setterRef.current({ label, onClick: () => handlerRef.current() });
    return () => setterRef.current(null);
  }, [label]);
}
