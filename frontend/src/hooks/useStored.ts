import { useSyncExternalStore } from 'react';
import { readStored, writeStored } from '../storage/local';

/** Fired on window when a stored value changes, so every reader follows without a reload. */
const CHANGED = 'heracles:stored';

function subscribe(listener: () => void): () => void {
  window.addEventListener(CHANGED, listener);
  return () => {
    window.removeEventListener(CHANGED, listener);
  };
}

/** The text kept under `key` in this browser, or null; it follows every `saveStored`. */
export function useStored(key: string): string | null {
  return useSyncExternalStore(subscribe, () => readStored(key));
}

/** Keeps `value` under `key` and tells the page's readers. */
export function saveStored(key: string, value: string): void {
  writeStored(key, value);
  window.dispatchEvent(new Event(CHANGED));
}
