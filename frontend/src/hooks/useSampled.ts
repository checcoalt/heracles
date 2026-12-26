import { useEffect, useState, useSyncExternalStore } from 'react';

/** The shortest gap between two samples, so a fast answer never spins. */
const SAMPLE_GAP_MS = 1000;
/** The wait before sampling again after a failed sample. */
const RETRY_MS = 3000;
/** How long an answer may take before the sample counts as failed. */
const ANSWER_MS = 5000;

/** Calls `onChange` when the page shows or hides. */
function onVisibility(onChange: () => void): () => void {
  document.addEventListener('visibilitychange', onChange);
  return () => {
    document.removeEventListener('visibilitychange', onChange);
  };
}

/** Reads the value once; `signal` ends a read that takes too long, or that nobody waits for. */
export type Sample<T> = (signal: AbortSignal) => Promise<T>;

/** A sampled value: the last one read and when, and how the reading goes. */
export interface Sampled<T> {
  value: T | null;
  readAt: Date | undefined;
  /** "reading" until the first answer since the sampling began, or began again: the value is of before. */
  state: 'reading' | 'current' | 'failed';
}

/** A value read again and again, about once a second, while `active` and the page is visible. */
export function useSampled<T>(sample: Sample<T>, active = true): Sampled<T> {
  const visible = useSyncExternalStore(onVisibility, () => !document.hidden);
  const [sampled, setSampled] = useState<Sampled<T>>({ value: null, readAt: undefined, state: 'reading' });
  useEffect(() => {
    if (!active || !visible) return;
    const live = { cancelled: false };
    const stopped = () => live.cancelled;
    let timer: number | undefined;
    let reading: AbortController | undefined;
    const tick = async () => {
      const started = Date.now();
      let wait = RETRY_MS;
      const mine = new AbortController();
      reading = mine;
      const late = window.setTimeout(() => {
        mine.abort();
      }, ANSWER_MS);
      try {
        const value = await sample(mine.signal);
        if (stopped()) return;
        setSampled({ value, readAt: new Date(), state: 'current' });
        wait = Math.max(0, SAMPLE_GAP_MS - (Date.now() - started));
      } catch {
        if (stopped()) return;
        setSampled((s) => ({ ...s, state: 'failed' }));
      } finally {
        window.clearTimeout(late);
      }
      timer = window.setTimeout(() => void tick(), wait);
    };
    void tick();
    return () => {
      live.cancelled = true;
      window.clearTimeout(timer);
      reading?.abort();
      setSampled((s) => ({ ...s, state: 'reading' }));
    };
  }, [sample, active, visible]);
  return sampled;
}
