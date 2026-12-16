import { useEffect, useState } from 'react';

/** How long a wait may last before it deserves a placeholder: shorter ones would only flash. */
export const SLOW_MS = 1000;

/** True once `waiting` has lasted `ms`; false again as soon as the wait ends. */
export function useSlow(waiting: boolean, ms: number = SLOW_MS): boolean {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    if (!waiting) return;
    const t = window.setTimeout(() => {
      setSlow(true);
    }, ms);
    return () => {
      window.clearTimeout(t);
      setSlow(false);
    };
  }, [waiting, ms]);
  return slow;
}
