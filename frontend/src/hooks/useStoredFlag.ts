import { useCallback, useSyncExternalStore } from 'react';

/** Fired on window when a stored flag changes, so every reader follows without a reload. */
const CHANGED = 'heracles:stored-flag';

function subscribe(listener: () => void): () => void {
  window.addEventListener(CHANGED, listener);
  return () => {
    window.removeEventListener(CHANGED, listener);
  };
}

/** A choice saved in this browser under `key`; `fallback` until the user makes it. */
export function storedFlag(key: string, fallback: boolean): boolean {
  const saved = localStorage.getItem(key);
  return saved === null ? fallback : saved === 'true';
}

/** A stored flag and its setter, the same everywhere in the page. */
export function useStoredFlag(key: string, fallback: boolean): [boolean, (on: boolean) => void] {
  const on = useSyncExternalStore(subscribe, () => storedFlag(key, fallback));
  const set = useCallback(
    (next: boolean) => {
      localStorage.setItem(key, String(next));
      window.dispatchEvent(new Event(CHANGED));
    },
    [key],
  );
  return [on, set];
}
