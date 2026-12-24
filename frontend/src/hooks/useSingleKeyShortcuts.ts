import { STORAGE_KEYS } from '../storage/keys';
import { storedFlag, useStoredFlag } from './useStoredFlag';

/** Saved preference: enabled by default, can be turned off for speech/AT users (WCAG 2.1.4). */
export function savedSingleKeyShortcuts(): boolean {
  return storedFlag(STORAGE_KEYS.singleKeyShortcuts, true);
}

/** "Single-key shortcuts", persisted in this browser across visits. */
export function useSingleKeyShortcuts(): [boolean, (enabled: boolean) => void] {
  return useStoredFlag(STORAGE_KEYS.singleKeyShortcuts, true);
}
