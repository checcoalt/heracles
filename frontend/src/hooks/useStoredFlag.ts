import { useCallback, useSyncExternalStore } from 'react';
import { readStored, writeStored } from '../storage/local';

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
  const saved = readStored(key);
  return saved === null ? fallback : saved === 'true';
}

/** A stored flag and its setter, the same everywhere in the page. */
export function useStoredFlag(key: string, fallback: boolean): [boolean, (on: boolean) => void] {
  const on = useSyncExternalStore(subscribe, () => storedFlag(key, fallback));
  const set = useCallback(
    (next: boolean) => {
      writeStored(key, String(next));
      window.dispatchEvent(new Event(CHANGED));
    },
    [key],
  );
  return [on, set];
}
