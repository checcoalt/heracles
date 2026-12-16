import { useEffect } from 'react';

/**
 * Asks the browser to confirm closing or reloading the tab while `dirty`. Moves inside the app are
 * the router's blocker and LeaveDialog; this covers what the router never sees.
 */
export function useUnloadWarning(dirty: boolean): void {
  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => {
      e.preventDefault();
    };
    window.addEventListener('beforeunload', warn);
    return () => {
      window.removeEventListener('beforeunload', warn);
    };
  }, [dirty]);
}
