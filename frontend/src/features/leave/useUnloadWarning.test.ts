import { renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { useUnloadWarning } from './useUnloadWarning';

/** Whether the browser would ask before unloading now. */
function asks(): boolean {
  const e = new Event('beforeunload', { cancelable: true });
  window.dispatchEvent(e);
  return e.defaultPrevented;
}

describe('useUnloadWarning', () => {
  it('asks only while there are unsaved changes', () => {
    const { rerender, unmount } = renderHook(
      ({ dirty }) => {
        useUnloadWarning(dirty);
      },
      { initialProps: { dirty: false } },
    );
    expect(asks()).toBe(false);
    rerender({ dirty: true });
    expect(asks()).toBe(true);
    rerender({ dirty: false });
    expect(asks()).toBe(false);
    rerender({ dirty: true });
    unmount();
    expect(asks()).toBe(false);
  });
});
