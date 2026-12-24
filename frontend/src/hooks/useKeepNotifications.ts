import { STORAGE_KEYS } from '../storage/keys';
import { useStoredFlag } from './useStoredFlag';

/** "Keep notifications until I close them", saved in this browser across visits. */
export function useKeepNotifications(): [boolean, (keep: boolean) => void] {
  return useStoredFlag(STORAGE_KEYS.keepNotifications, false);
}
