import { useCallback, useEffect, useState } from 'react';
import { STORAGE_KEYS } from '../storage/keys';

const KEY = STORAGE_KEYS.keepNotifications;
/** Fired on window when the choice changes, so the toast provider follows without a reload. */
export const KEEP_NOTIFICATIONS_EVENT = 'heracles:keep-notifications';

/** The saved choice: true keeps every notification until the user closes it. */
export function savedKeepNotifications(): boolean {
  return localStorage.getItem(KEY) === 'true';
}

/** "Keep notifications until I close them", saved in this browser across visits. */
export function useKeepNotifications(): [boolean, (keep: boolean) => void] {
  const [keep, setKeep] = useState(savedKeepNotifications);
  useEffect(() => {
    const sync = () => {
      setKeep(savedKeepNotifications());
    };
    window.addEventListener(KEEP_NOTIFICATIONS_EVENT, sync);
    return () => {
      window.removeEventListener(KEEP_NOTIFICATIONS_EVENT, sync);
    };
  }, []);
  const set = useCallback((next: boolean) => {
    localStorage.setItem(KEY, String(next));
    setKeep(next);
    window.dispatchEvent(new Event(KEEP_NOTIFICATIONS_EVENT));
  }, []);
  return [keep, set];
}
