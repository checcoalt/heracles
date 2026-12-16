import { renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { EditingCalls, EditingWork } from '../../api/editing';
import { ApiError } from '../../api/errors';
import { EditingBufferState } from '../../api/generated/heracles/v1/editing_pb';
import { HEARTBEAT_MS, useEditingSession } from './useEditingSession';

const CLEAN: EditingWork = { canvasSaved: true, buffers: [] };
const DIRTY: EditingWork = {
  canvasSaved: false,
  buffers: [{ path: 'src/files/a.py', state: EditingBufferState.DIRTY }],
};

/** Calls that answer at once, recorded. */
function fakeCalls(): EditingCalls & { [K in keyof EditingCalls]: ReturnType<typeof vi.fn> } {
  return {
    open: vi.fn(() => Promise.resolve()),
    update: vi.fn(() => Promise.resolve()),
    touch: vi.fn(() => Promise.resolve()),
    close: vi.fn(() => Promise.resolve()),
  };
}

describe('useEditingSession', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('opens with the work, reports each change in order, and keeps alive', async () => {
    const calls = fakeCalls();
    const { rerender } = renderHook(
      ({ work }) => {
        useEditingSession(calls, 'demo', work);
      },
      { initialProps: { work: CLEAN } },
    );
    await vi.advanceTimersByTimeAsync(0);
    expect(calls.open).toHaveBeenCalledWith('demo', expect.any(String), expect.any(String), CLEAN);
    rerender({ work: DIRTY });
    await vi.advanceTimersByTimeAsync(0);
    expect(calls.update).toHaveBeenLastCalledWith('demo', expect.any(String), 2n, DIRTY);
    await vi.advanceTimersByTimeAsync(HEARTBEAT_MS);
    expect(calls.touch).toHaveBeenCalledOnce();
  });

  it('closes on leaving only when everything is saved', async () => {
    const calls = fakeCalls();
    const dirty = renderHook(() => {
      useEditingSession(calls, 'demo', DIRTY);
    });
    await vi.advanceTimersByTimeAsync(0);
    dirty.unmount();
    expect(calls.close).not.toHaveBeenCalled();
    const clean = renderHook(() => {
      useEditingSession(calls, 'demo', CLEAN);
    });
    await vi.advanceTimersByTimeAsync(0);
    clean.unmount();
    expect(calls.close).toHaveBeenCalledOnce();
  });

  it('reopens a session the backend no longer knows', async () => {
    const calls = fakeCalls();
    const { rerender } = renderHook(
      ({ work }) => {
        useEditingSession(calls, 'demo', work);
      },
      { initialProps: { work: CLEAN } },
    );
    await vi.advanceTimersByTimeAsync(0);
    // The backend forgot the session (it was released, or restarted without it).
    calls.update.mockRejectedValueOnce(new ApiError('unknown session', 'not-found'));
    rerender({ work: DIRTY });
    await vi.advanceTimersByTimeAsync(0);
    expect(calls.open).toHaveBeenCalledTimes(2);
    expect(calls.open).toHaveBeenLastCalledWith('demo', expect.any(String), expect.any(String), DIRTY);
  });
});
