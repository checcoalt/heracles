import { createContext, useContext } from 'react';
import type { Drafts } from './drafts';
import type { ConfigSnapshot, ConfigValue } from './types';

/** What every part of the page reads and edits. */
export interface SettingsContextValue {
  snapshot: ConfigSnapshot;
  drafts: Drafts;
  /** The draft when there is one, else the saved value. */
  value: (key: string) => ConfigValue | undefined;
  /** Sets a draft; a value equal to the saved one drops it. null removes an entry key. */
  set: (key: string, value: ConfigValue | null) => void;
  /** Drops drafts by key, or by prefix when the key ends in a dot. */
  reset: (keys: readonly string[]) => void;
  /** The error to show for a key: after blur or a save attempt, or the backend's refusal. */
  error: (key: string) => string | undefined;
  /** Shows a key's error from now on (on blur). */
  touch: (key: string) => void;
}

export const SettingsContext = createContext<SettingsContextValue | null>(null);

/** The page's state; only inside SettingsPage. */
export function useSettings(): SettingsContextValue {
  const ctx = useContext(SettingsContext);
  if (!ctx) throw new Error('useSettings outside SettingsPage');
  return ctx;
}

/** The DOM id of a setting's row, for focusing the first invalid one and the search links. */
export function rowId(key: string): string {
  return `setting-${key.replace(/[^a-zA-Z0-9_-]/g, '-')}`;
}
