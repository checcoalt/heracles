import { act, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import {
  markOpened,
  PROGRESS_KEY,
  progressFrom,
  resetProgress,
  setDone,
  setOpenSections,
  useTutorialProgress,
} from './progress';
import { blockStorage, keepProgress } from './testData';

const saved = () => progressFrom(JSON.parse(localStorage.getItem(PROGRESS_KEY) ?? '{}'));

afterEach(() => {
  keepProgress({ chapters: {} });
  localStorage.clear();
});

describe('progress', () => {
  it('keeps opened and done per chapter, and the open sections', () => {
    const { result } = renderHook(() => useTutorialProgress());
    act(() => {
      markOpened('tour');
      setDone('tour', true);
      setOpenSections(['basics']);
    });
    expect(result.current.chapters.tour?.done).toBeTypeOf('number');
    expect(result.current.saved).toBe(true);
    expect(saved().openSections).toEqual(['basics']);
    expect(saved().chapters.tour?.opened).toBeTypeOf('number');
    act(() => {
      setDone('tour', false);
    });
    expect(result.current.chapters.tour).toEqual({ opened: expect.any(Number) as number });
    act(() => {
      resetProgress();
    });
    expect(result.current.chapters).toEqual({});
  });

  it('adds to what another tab saved meanwhile', () => {
    renderHook(() => useTutorialProgress());
    localStorage.setItem(PROGRESS_KEY, JSON.stringify({ chapters: { elsewhere: { opened: 1, done: 2 } } }));
    act(() => {
      setDone('tour', true);
    });
    expect(Object.keys(saved().chapters).sort()).toEqual(['elsewhere', 'tour']);
  });

  it('starts over from a value that cannot be read, and saves again', () => {
    localStorage.setItem(PROGRESS_KEY, '{not json');
    const { result } = renderHook(() => useTutorialProgress());
    expect(result.current).toMatchObject({ chapters: {}, saved: true });
    act(() => {
      markOpened('tour');
    });
    expect(saved().chapters.tour?.opened).toBeTypeOf('number');
  });

  it('lasts for the visit, from page to page, when the browser refuses its storage', () => {
    const unblock = blockStorage();
    try {
      const first = renderHook(() => useTutorialProgress());
      act(() => {
        setDone('tour', true);
      });
      expect(first.result.current.saved).toBe(false);
      first.unmount();
      const next = renderHook(() => useTutorialProgress());
      expect(next.result.current.chapters.tour?.done).toBeTypeOf('number');
      expect(next.result.current.saved).toBe(false);
    } finally {
      unblock();
    }
  });

  it('drops entries of the wrong shape', () => {
    expect(progressFrom({ chapters: { a: { opened: 'x', done: 3 }, b: 7 }, openSections: ['s', 1] })).toEqual(
      { chapters: { a: { done: 3 } }, openSections: ['s'] },
    );
    for (const wrong of [undefined, null, 7, 'x']) expect(progressFrom(wrong)).toEqual({ chapters: {} });
  });
});
