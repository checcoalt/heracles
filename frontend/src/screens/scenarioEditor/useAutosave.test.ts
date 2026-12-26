import { act, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../../api/errors';
import { RETRY_MS, useAutosave } from './useAutosave';

/** Runs the timers and lets the save's promise settle. */
async function tick(ms: number): Promise<void> {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

const noMerge = () => Promise.resolve();

describe('useAutosave', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('saves once the value stops changing, not on every change', async () => {
    const write = vi.fn(() => Promise.resolve());
    const { result, rerender } = renderHook(({ v }) => useAutosave(v, write, noMerge, 100), {
      initialProps: { v: 1 },
    });
    expect(result.current.save).toBe('saved');
    rerender({ v: 2 });
    expect(result.current.save).toBe('unsaved');
    await tick(50);
    rerender({ v: 3 });
    await tick(100);
    expect(write).toHaveBeenCalledTimes(1);
    expect(write).toHaveBeenCalledWith(3);
    expect(result.current.save).toBe('saved');
  });

  it('saves a change made during a save right after it', async () => {
    let finish: () => void = () => undefined;
    const write = vi.fn(() => new Promise<void>((r) => (finish = r)));
    const { result, rerender } = renderHook(({ v }) => useAutosave(v, write, noMerge, 100), {
      initialProps: { v: 1 },
    });
    rerender({ v: 2 });
    await tick(100);
    expect(result.current.save).toBe('saving');
    rerender({ v: 3 });
    await tick(100);
    expect(write).toHaveBeenCalledTimes(1);
    await act(async () => {
      finish();
      await Promise.resolve();
    });
    await tick(0);
    expect(write).toHaveBeenLastCalledWith(3);
  });

  it('merges on a conflict and saves the merge, with no question asked', async () => {
    const write = vi
      .fn<(v: number) => Promise<void>>()
      .mockRejectedValueOnce(new ApiError('changed', 'conflict'))
      .mockResolvedValue(undefined);
    let setValue: (v: number) => void = () => undefined;
    // The merge brings the other side's work into the value: here, 2 becomes 20.
    const merge = vi.fn(() => {
      setValue(20);
      return Promise.resolve();
    });
    const { result, rerender } = renderHook(({ v }) => useAutosave(v, write, merge, 100), {
      initialProps: { v: 1 },
    });
    setValue = (v) => {
      rerender({ v });
    };
    rerender({ v: 2 });
    await tick(100);
    expect(merge).toHaveBeenCalledOnce();
    expect(result.current.problem).toBeUndefined();
    await tick(100);
    expect(write).toHaveBeenLastCalledWith(20);
    expect(result.current.save).toBe('saved');
  });

  it('takes an accepted value as saved, so it is not saved again', async () => {
    const write = vi.fn(() => Promise.resolve());
    const { result, rerender } = renderHook(({ v }) => useAutosave(v, write, noMerge, 100), {
      initialProps: { v: 1 },
    });
    act(() => {
      result.current.accept(5);
    });
    rerender({ v: 5 });
    await tick(200);
    expect(write).not.toHaveBeenCalled();
    expect(result.current.save).toBe('saved');
  });

  it('saves on its own once an unreachable backend answers again', async () => {
    const write = vi
      .fn<(v: number) => Promise<void>>()
      .mockRejectedValueOnce(new ApiError('down', 'unreachable'))
      .mockRejectedValueOnce(new ApiError('down', 'unreachable'))
      .mockResolvedValue(undefined);
    const { result, rerender } = renderHook(({ v }) => useAutosave(v, write, noMerge, 100), {
      initialProps: { v: 1 },
    });
    rerender({ v: 2 });
    await tick(100);
    await tick(RETRY_MS);
    expect(result.current.problem).toEqual({ kind: 'offline' });
    await tick(RETRY_MS);
    expect(result.current.problem).toBeUndefined();
    expect(result.current.save).toBe('saved');
    await tick(3 * RETRY_MS);
    expect(write).toHaveBeenCalledTimes(3);
  });

  it('tells an unreachable backend from a refused save, and waits for Retry', async () => {
    const write = vi
      .fn<(v: number) => Promise<void>>()
      .mockRejectedValueOnce(new ApiError('down', 'unreachable'))
      .mockRejectedValueOnce(new ApiError('node name taken', 'invalid'));
    const { result, rerender } = renderHook(({ v }) => useAutosave(v, write, noMerge, 100), {
      initialProps: { v: 1 },
    });
    rerender({ v: 2 });
    await tick(100);
    expect(result.current.problem).toEqual({ kind: 'offline' });
    rerender({ v: 3 });
    await tick(500);
    expect(write).toHaveBeenCalledTimes(1);
    act(() => {
      result.current.retry();
    });
    await tick(0);
    expect(result.current.problem).toEqual({ kind: 'refused', reason: 'node name taken' });
    expect(result.current.save).toBe('unsaved');
  });

  it('saves the next change after a refused one, made during the save or later', async () => {
    let refuse: () => void = () => undefined;
    const no = () =>
      new Promise<void>((_, reject) => {
        refuse = () => {
          reject(new ApiError('half done', 'invalid'));
        };
      });
    const write = vi
      .fn<(v: number) => Promise<void>>()
      .mockImplementationOnce(no)
      .mockImplementationOnce(no)
      .mockResolvedValue(undefined);
    const { result, rerender } = renderHook(({ v }) => useAutosave(v, write, noMerge, 100), {
      initialProps: { v: 1 },
    });
    rerender({ v: 2 });
    await tick(100);
    rerender({ v: 3 });
    await tick(200);
    refuse();
    await tick(0);
    expect(write).toHaveBeenLastCalledWith(3);
    refuse();
    await tick(5 * RETRY_MS);
    // The refused value is not sent again on its own.
    expect(write).toHaveBeenCalledTimes(2);
    expect(result.current.problem).toEqual({ kind: 'refused', reason: 'half done' });
    rerender({ v: 4 });
    await tick(100);
    expect(write).toHaveBeenLastCalledWith(4);
    expect(result.current.problem).toBeUndefined();
    expect(result.current.save).toBe('saved');
  });

  it('has nothing to save once an edit is undone, before its save or after it was refused', async () => {
    const write = vi.fn(() => Promise.reject(new ApiError('Name taken.', 'refused')));
    const { result, rerender } = renderHook(({ v }) => useAutosave(v, write, () => Promise.resolve()), {
      initialProps: { v: 'saved' },
    });
    rerender({ v: 'edited' });
    expect(result.current.save).toBe('unsaved');
    rerender({ v: 'saved' });
    expect(result.current.save).toBe('saved');

    rerender({ v: 'edited' });
    await act(async () => {
      await result.current.settle();
    });
    expect(result.current.problem).toEqual({ kind: 'refused', reason: 'Name taken.' });
    rerender({ v: 'saved' });
    expect(result.current).toMatchObject({ save: 'saved' });
    expect(result.current.problem).toBeUndefined();
    expect(await result.current.settle()).toBeUndefined();
  });

  it('settles at once with nothing to save, and else saves without waiting', async () => {
    const write = vi.fn(() => Promise.resolve());
    const { result, rerender } = renderHook(({ v }) => useAutosave(v, write, noMerge, 100), {
      initialProps: { v: 1 },
    });
    await expect(result.current.settle()).resolves.toBeUndefined();
    expect(write).not.toHaveBeenCalled();
    rerender({ v: 2 });
    await act(async () => {
      await expect(result.current.settle()).resolves.toBeUndefined();
    });
    expect(write).toHaveBeenCalledExactlyOnceWith(2);
  });

  it('settles with the reason when the save is refused, or a merge still waits for its own', async () => {
    const write = vi.fn<(v: number) => Promise<void>>(() =>
      Promise.reject(new ApiError('No image.', 'invalid')),
    );
    const { result, rerender } = renderHook(({ v }) => useAutosave(v, write, noMerge, 100), {
      initialProps: { v: 1 },
    });
    rerender({ v: 2 });
    await act(async () => {
      await expect(result.current.settle()).resolves.toBe('No image.');
    });
    // Settling again does not hide it
    await act(async () => {
      await expect(result.current.settle()).resolves.toBe('No image.');
    });
    write.mockImplementation(() => Promise.reject(new ApiError('changed', 'conflict')));
    act(() => {
      result.current.retry();
    });
    await act(async () => {
      await expect(result.current.settle()).resolves.toMatch(/changed elsewhere/);
    });
  });

  it('settles a value corrected after a refusal by saving it, not with the old reason', async () => {
    const write = vi
      .fn<(v: number) => Promise<void>>()
      .mockRejectedValueOnce(new ApiError('No image.', 'invalid'))
      .mockResolvedValue(undefined);
    const { result, rerender } = renderHook(({ v }) => useAutosave(v, write, noMerge, 100), {
      initialProps: { v: 1 },
    });
    rerender({ v: 2 });
    await tick(100);
    rerender({ v: 3 });
    let reason: string | undefined = 'not settled';
    await act(async () => {
      reason = await result.current.settle();
    });
    expect(reason).toBeUndefined();
    expect(write).toHaveBeenLastCalledWith(3);
  });

  it('saves a merge drawn while the conflict still reads the other copy', async () => {
    const write = vi
      .fn<(v: number) => Promise<void>>()
      .mockRejectedValueOnce(new ApiError('changed', 'conflict'))
      .mockResolvedValue(undefined);
    let read: () => void = () => undefined;
    const merge = () => new Promise<void>((r) => (read = r));
    const { result, rerender } = renderHook(({ v }) => useAutosave(v, write, merge, 100), {
      initialProps: { v: 1 },
    });
    rerender({ v: 2 });
    await tick(100);
    // Another read brought the merge in, and its delay passes before the conflict's own read ends.
    rerender({ v: 20 });
    await tick(100);
    read();
    await tick(100);
    expect(write).toHaveBeenLastCalledWith(20);
    expect(result.current.save).toBe('saved');
  });
});
