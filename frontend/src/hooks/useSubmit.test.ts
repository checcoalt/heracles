import { act, renderHook } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { useSubmit } from './useSubmit';

it('is busy while the work runs, reports it done, and keeps a failure until the next run', async () => {
  const { result } = renderHook(() => useSubmit());
  const done = vi.fn();
  let fail: (e: Error) => void = () => undefined;
  let running: Promise<void> = Promise.resolve();
  act(() => {
    running = result.current.run(
      () =>
        new Promise<void>((_, reject) => {
          fail = reject;
        }),
      done,
    );
  });
  expect(result.current.busy).toBe(true);
  await act(async () => {
    fail(new Error('the disk is full'));
    await running;
  });
  expect(result.current).toMatchObject({ busy: false, failure: 'the disk is full' });
  expect(done).not.toHaveBeenCalled();

  await act(() => result.current.run(() => undefined, done));
  expect(result.current).toMatchObject({ busy: false, failure: undefined });
  expect(done).toHaveBeenCalledOnce();
});
