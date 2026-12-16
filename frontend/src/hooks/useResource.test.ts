import { act, renderHook, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { useResource } from './useResource';

describe('useResource', () => {
  it('loads, then is ready with the data and the time it was read', async () => {
    const { result } = renderHook(() => useResource(() => Promise.resolve([1, 2])));
    expect(result.current.status).toBe('loading');
    await waitFor(() => {
      expect(result.current.status).toBe('ready');
    });
    expect(result.current.data).toEqual([1, 2]);
    expect(result.current.asOf).toBeInstanceOf(Date);
    expect(result.current.stale).toBeUndefined();
  });

  it('fails with the reason when the first read fails, and recovers on reload', async () => {
    const load = vi
      .fn<() => Promise<string>>()
      .mockRejectedValueOnce(new Error('Heracles is down.'))
      .mockResolvedValue('ok');
    const { result } = renderHook(() => useResource(load));
    await waitFor(() => {
      expect(result.current.status).toBe('failed');
    });
    expect(result.current.failure).toBe('Heracles is down.');
    act(() => {
      result.current.reload();
    });
    expect(result.current.status).toBe('loading');
    await waitFor(() => {
      expect(result.current.status).toBe('ready');
    });
    expect(result.current.data).toBe('ok');
  });

  it('keeps the data and marks it stale when a later read fails', async () => {
    const load = vi
      .fn<() => Promise<string>>()
      .mockResolvedValueOnce('first')
      .mockRejectedValueOnce(new Error('Timed out.'));
    const { result } = renderHook(() => useResource(load));
    await waitFor(() => {
      expect(result.current.status).toBe('ready');
    });
    act(() => {
      result.current.reload();
    });
    await waitFor(() => {
      expect(result.current.stale?.reason).toBe('Timed out.');
    });
    expect(result.current.status).toBe('ready');
    expect(result.current.data).toBe('first');
    expect(result.current.refreshing).toBe(false);
  });

  it('counts only the newest read when two overlap', async () => {
    let finishFirst: (v: string) => void = () => undefined;
    const load = vi
      .fn<() => Promise<string>>()
      .mockImplementationOnce(() => new Promise((resolve) => (finishFirst = resolve)))
      .mockResolvedValueOnce('second');
    const { result } = renderHook(() => useResource(load));
    act(() => {
      result.current.reload();
    });
    await waitFor(() => {
      expect(result.current.data).toBe('second');
    });
    act(() => {
      finishFirst('first, late');
    });
    expect(result.current.data).toBe('second');
  });

  it('changes the data in place for what an action just did', async () => {
    const { result } = renderHook(() => useResource(() => Promise.resolve([1])));
    await waitFor(() => {
      expect(result.current.status).toBe('ready');
    });
    act(() => {
      result.current.setData((d) => [...(d ?? []), 2]);
    });
    expect(result.current.data).toEqual([1, 2]);
  });
});
