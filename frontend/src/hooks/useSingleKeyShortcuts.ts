import { useCallback, useEffect, useState } from 'react';
import { STORAGE_KEYS } from '../storage/keys';

const KEY = STORAGE_KEYS.singleKeyShortcuts;
/** Fired on window when the choice changes so open editors and docs follow without a reload. */
export const SINGLE_KEY_SHORTCUTS_EVENT = 'heracles:single-key-shortcuts';

/** Saved preference: enabled by default, can be turned off for speech/AT users (WCAG 2.1.4). */
export function savedSingleKeyShortcuts(): boolean {
  return localStorage.getItem(KEY) !== 'false';
}

/** "Single-key shortcuts", persisted in this browser across visits. */
export function useSingleKeyShortcuts(): [boolean, (enabled: boolean) => void] {
  const [enabled, setEnabled] = useState(savedSingleKeyShortcuts);
  useEffect(() => {
    const sync = () => {
      setEnabled(savedSingleKeyShortcuts());
    };
    window.addEventListener(SINGLE_KEY_SHORTCUTS_EVENT, sync);
    return () => {
      window.removeEventListener(SINGLE_KEY_SHORTCUTS_EVENT, sync);
    };
  }, []);
  const set = useCallback((next: boolean) => {
    localStorage.setItem(KEY, String(next));
    setEnabled(next);
    window.dispatchEvent(new Event(SINGLE_KEY_SHORTCUTS_EVENT));
  }, []);
  return [enabled, set];
}
