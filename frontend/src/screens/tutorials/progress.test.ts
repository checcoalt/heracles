import { act, renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { PROGRESS_KEY, parseProgress, useTutorialProgress } from './progress';
import { blockedStorage, memoryStorage } from './testData';

describe('progress', { timeout: 20_000 }, () => {
  it('keeps opened and done per chapter, and the open sections', () => {
    const storage = memoryStorage();
    const { result } = renderHook(() => useTutorialProgress(storage));
    act(() => {
      result.current.markOpened('tour');
    });
    act(() => {
      result.current.setDone('tour', true);
      result.current.setOpenSections(['basics']);
    });
    expect(result.current.chapters.tour?.done).toBeTypeOf('number');
    const saved = parseProgress(storage.data.get(PROGRESS_KEY) ?? null);
    expect(saved.openSections).toEqual(['basics']);
    expect(saved.chapters.tour?.opened).toBeTypeOf('number');
    act(() => {
      result.current.setDone('tour', false);
    });
    expect(result.current.chapters.tour).toEqual({ opened: expect.any(Number) as number });
    act(() => {
      result.current.reset();
    });
    expect(result.current.chapters).toEqual({});
  });

  it('works for the visit when storage is blocked or corrupt', () => {
    for (const storage of [blockedStorage, memoryStorage({ [PROGRESS_KEY]: '{not json' })]) {
      const { result } = renderHook(() => useTutorialProgress(storage));
      expect(result.current.available).toBe(false);
      act(() => {
        result.current.markOpened('tour');
      });
      expect(result.current.chapters.tour?.opened).toBeTypeOf('number');
    }
  });

  it('drops entries of the wrong shape', () => {
    const p = parseProgress(
      JSON.stringify({ chapters: { a: { opened: 'x', done: 3 }, b: 7 }, openSections: ['s', 1] }),
    );
    expect(p).toEqual({ chapters: { a: { done: 3 } }, openSections: ['s'] });
    expect(() => parseProgress('7')).toThrow();
  });
});
