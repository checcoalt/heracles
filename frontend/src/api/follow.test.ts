import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { REOPEN_MS, follow } from './follow';

/** Hides or shows the page. */
function show(visible: boolean) {
  vi.spyOn(document, 'visibilityState', 'get').mockReturnValue(visible ? 'visible' : 'hidden');
  document.dispatchEvent(new Event('visibilitychange'));
}

/** Resolves once `signal` aborts, as a stream that stays open does. */
const untilAborted = (signal: AbortSignal) =>
  new Promise<void>((resolve) => {
    signal.addEventListener('abort', () => {
      resolve();
    });
  });

describe('follow', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.restoreAllMocks();
  });

  it('closes the stream while the page is hidden, and opens it again when it shows', async () => {
    const open = vi.fn(untilAborted);
    follow(open, new AbortController().signal);
    expect(open).toHaveBeenCalledTimes(1);
    show(false);
    expect(open.mock.calls[0]?.[0].aborted).toBe(true);
    await vi.advanceTimersByTimeAsync(10 * REOPEN_MS);
    expect(open).toHaveBeenCalledTimes(1);
    show(true);
    await vi.advanceTimersByTimeAsync(0);
    expect(open).toHaveBeenCalledTimes(2);
    expect(open.mock.calls[1]?.[0].aborted).toBe(false);
  });

  it('keeps one stream when the page shows again while it is open', async () => {
    const open = vi.fn(untilAborted);
    follow(open, new AbortController().signal);
    show(true);
    await vi.advanceTimersByTimeAsync(10 * REOPEN_MS);
    expect(open).toHaveBeenCalledOnce();
  });

  it('opens nothing for a page that starts hidden', async () => {
    show(false);
    const open = vi.fn(untilAborted);
    follow(open, new AbortController().signal);
    await vi.advanceTimersByTimeAsync(10 * REOPEN_MS);
    expect(open).not.toHaveBeenCalled();
    show(true);
    await vi.advanceTimersByTimeAsync(0);
    expect(open).toHaveBeenCalledOnce();
  });

  it('opens a stream that ended again after a pause, until it is stopped', async () => {
    const stop = new AbortController();
    const open = vi.fn(() => Promise.resolve());
    follow(open, stop.signal);
    await vi.advanceTimersByTimeAsync(REOPEN_MS - 1);
    expect(open).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1);
    expect(open).toHaveBeenCalledTimes(2);
    stop.abort();
    await vi.advanceTimersByTimeAsync(10 * REOPEN_MS);
    expect(open).toHaveBeenCalledTimes(2);
  });

  it('stops an open stream, and one waiting for the page to show', async () => {
    const stop = new AbortController();
    const open = vi.fn(untilAborted);
    follow(open, stop.signal);
    stop.abort();
    expect(open.mock.calls[0]?.[0].aborted).toBe(true);
    const later = new AbortController();
    show(false);
    follow(open, later.signal);
    later.abort();
    show(true);
    await vi.advanceTimersByTimeAsync(10 * REOPEN_MS);
    expect(open).toHaveBeenCalledTimes(1);
  });
});
