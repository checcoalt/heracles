import { useCallback, useState } from 'react';
import { clampSize } from './resize';
import { STORAGE_KEYS } from '../../storage/keys';
import { readStored, writeStored } from '../../storage/local';

/** Where panel sizes are kept, one key per panel. */
const PREFIX = STORAGE_KEYS.panelSize;

/** The size saved for a panel, within its bounds, or its default when none is saved. */
function read(key: string, initial: number, min: number, max: number): number {
  const saved = Number(readStored(PREFIX + key));
  return Number.isFinite(saved) && saved > 0 ? clampSize(saved, min, max) : initial;
}

/**
 * A resizable panel's size in pixels, remembered in this browser between visits. Pass the
 * result to the panel's style and to its ResizeHandle.
 */
export function usePanelSize(
  key: string,
  initial: number,
  min: number,
  max: number,
): [number, (size: number) => void] {
  const [size, setSize] = useState(() => read(key, initial, min, max));
  const set = useCallback(
    (next: number) => {
      const v = clampSize(next, min, max);
      setSize(v);
      writeStored(PREFIX + key, String(v));
    },
    [key, min, max],
  );
  return [size, set];
}
