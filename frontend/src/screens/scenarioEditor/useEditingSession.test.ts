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
    expect(calls.update).toHaveBeenLastCalledWith('demo', expect.any(String), 1n, DIRTY);
    await vi.advanceTimersByTimeAsync(HEARTBEAT_MS);
    expect(calls.touch).toHaveBeenCalledOnce();
  });

  it('closes with the editor, but a tab closed with unsaved work leaves it open', async () => {
    const calls = fakeCalls();
    const { rerender, unmount } = renderHook(
      ({ work }) => {
        useEditingSession(calls, 'demo', work);
      },
      { initialProps: { work: DIRTY } },
    );
    await vi.advanceTimersByTimeAsync(0);
    window.dispatchEvent(new Event('pagehide'));
    expect(calls.close).not.toHaveBeenCalled();
    rerender({ work: CLEAN });
    window.dispatchEvent(new Event('pagehide'));
    expect(calls.close).toHaveBeenLastCalledWith('demo', expect.any(String), true);
    unmount();
    expect(calls.close).toHaveBeenCalledTimes(2);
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
    calls.update.mockRejectedValueOnce(new ApiError('unknown session', 'refused'));
    rerender({ work: DIRTY });
    await vi.advanceTimersByTimeAsync(0);
    expect(calls.open).toHaveBeenCalledTimes(2);
    expect(calls.open).toHaveBeenLastCalledWith('demo', expect.any(String), expect.any(String), DIRTY);
  });

  it('registers again from the heartbeat, after a lost session or a backend that was down', async () => {
    const calls = fakeCalls();
    calls.open.mockRejectedValueOnce(new ApiError('down', 'unreachable'));
    renderHook(() => {
      useEditingSession(calls, 'demo', DIRTY);
    });
    await vi.advanceTimersByTimeAsync(HEARTBEAT_MS);
    expect(calls.open).toHaveBeenCalledTimes(2);
    calls.touch.mockRejectedValueOnce(new ApiError('unknown session', 'refused'));
    await vi.advanceTimersByTimeAsync(HEARTBEAT_MS);
    expect(calls.open).toHaveBeenCalledTimes(3);
  });
});
