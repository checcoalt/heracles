import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { useSlow } from './useSlow';

describe('useSlow', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('turns true only after the wait has lasted, and false when it ends', () => {
    const { result, rerender } = renderHook(({ waiting }) => useSlow(waiting, 1000), {
      initialProps: { waiting: true },
    });
    expect(result.current).toBe(false);
    act(() => {
      vi.advanceTimersByTime(999);
    });
    expect(result.current).toBe(false);
    act(() => {
      vi.advanceTimersByTime(1);
    });
    expect(result.current).toBe(true);
    rerender({ waiting: false });
    expect(result.current).toBe(false);
  });

  it('stays false for a wait that ends early', () => {
    const { result, rerender } = renderHook(({ waiting }) => useSlow(waiting, 1000), {
      initialProps: { waiting: true },
    });
    rerender({ waiting: false });
    act(() => {
      vi.advanceTimersByTime(2000);
    });
    expect(result.current).toBe(false);
  });
});
