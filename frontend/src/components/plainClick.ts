import type { MouseEvent } from 'react';

/** Whether a click on a link opens it here: with a modifier key it goes to a new tab or window. */
export function isPlainClick(e: MouseEvent): boolean {
  return e.button === 0 && !e.metaKey && !e.ctrlKey && !e.shiftKey && !e.altKey;
}
