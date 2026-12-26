import { useCallback } from 'react';
import { readStored } from '../storage/local';
import { saveStored, useStored } from './useStored';

/** A stored flag's text as a choice; `fallback` when there is none. */
const flag = (saved: string | null, fallback: boolean) => (saved === null ? fallback : saved === 'true');

/** A choice saved in this browser under `key`; `fallback` until the user makes it. */
export function storedFlag(key: string, fallback: boolean): boolean {
  return flag(readStored(key), fallback);
}

/** A stored flag and its setter, the same everywhere in the page. */
export function useStoredFlag(key: string, fallback: boolean): [boolean, (on: boolean) => void] {
  const set = useCallback(
    (next: boolean) => {
      saveStored(key, String(next));
    },
    [key],
  );
  return [flag(useStored(key), fallback), set];
}
