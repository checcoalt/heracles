import { STORAGE_KEYS } from '../storage/keys';
import { useStored } from './useStored';

/** The sizes a log's text can take, in rem; the third is that of code everywhere else. */
export const LOG_TEXT_SIZES = [0.625, 0.75, 0.875, 1, 1.125, 1.25, 1.5];
const DEFAULT = 2;

/** The place in LOG_TEXT_SIZES of the size the user chose, and the font size that draws it. */
export function useLogTextSize(): { step: number; style: { fontSize: string } } {
  const chosen = LOG_TEXT_SIZES.indexOf(Number(useStored(STORAGE_KEYS.logText)));
  const step = chosen < 0 ? DEFAULT : chosen;
  return { step, style: { fontSize: `${String(LOG_TEXT_SIZES[step])}rem` } };
}
