import { act, renderHook, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../../../api/errors';
import type { RunCalls } from '../../../api/run';
import type { TerminalTab } from '../types';
import { newTab } from './layout';
import { MAX_LOG_LINES, appendCapped, useNodeTerminal } from './useNodeTerminal';

const DEPLOY: TerminalTab = { id: 'deploy', label: 'Deploy', kind: 'deploy', lines: [] };

/** A log stream of `lines`, then open until aborted when `follow` stays on. */
function logsOf(lines: string[], end?: Error): RunCalls['logs'] {
  return async function* (_scenario, _node, _follow, signal) {
    await Promise.resolve();
    for (const l of lines) yield l;
    if (end) throw end;
    await new Promise<void>((resolve) => {
      signal.addEventListener('abort', () => {
        resolve();
      });
    });
  };
}

describe('appendCapped', () => {
  it('keeps the last lines past the cap', () => {
    expect(appendCapped(['a', 'b'], ['c'], 5)).toEqual(['a', 'b', 'c']);
    expect(appendCapped(['a', 'b'], ['c', 'd'], 3)).toEqual(['b', 'c', 'd']);
  });
});

/** The hook with a logs tab of plc-1 open and on screen. */
function following(logs: RunCalls['logs'], running: (node: string) => boolean = () => true) {
  const view = renderHook(() => useNodeTerminal('swat', [DEPLOY], logs, running));
  act(() => {
    view.result.current.onOpenTab(newTab([], 'plc-1', 'logs'));
    view.result.current.onShowTabs(['plc-1-logs']);
  });
  return view;
}

describe('useNodeTerminal', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('follows a node log into its tab, after the base tabs', async () => {
    const logs = vi.fn(logsOf(['one', 'two']));
    const { result } = following(logs);
    expect(logs).toHaveBeenCalledWith('swat', 'plc-1', MAX_LOG_LINES, expect.any(AbortSignal));
    expect(result.current.tabs.map((t) => t.id)).toEqual(['deploy', 'plc-1-logs']);
    await waitFor(() => {
      expect(result.current.tabs[1]?.text).toEqual(['one', 'two']);
    });
    expect(result.current.tabs[1]).toMatchObject({
      kind: 'logs',
      node: 'plc-1',
      label: 'plc-1 logs',
      busy: true,
    });
  });

  it('opens a tab once, and stops following when it closes', () => {
    const logs = vi.fn(logsOf([]));
    const { result } = following(logs);
    act(() => {
      result.current.onOpenTab(newTab([], 'plc-1', 'logs'));
    });
    expect(result.current.tabs).toHaveLength(2);
    expect(logs).toHaveBeenCalledTimes(1);
    act(() => {
      result.current.onCloseTab('plc-1-logs');
    });
    expect(logs.mock.calls[0]?.[3].aborted).toBe(true);
    expect(result.current.tabs).toHaveLength(1);
  });

  it('follows only the tab on screen, and reads the log anew when it shows again', async () => {
    let lines = ['one'];
    const logs = vi.fn<RunCalls['logs']>((...args) => logsOf(lines)(...args));
    const { result } = following(logs);
    await waitFor(() => {
      expect(result.current.tabs[1]?.text).toEqual(['one']);
    });
    act(() => {
      result.current.onShowTabs(['deploy']);
    });
    expect(logs.mock.calls[0]?.[3].aborted).toBe(true);
    expect(result.current.tabs[1]?.text).toEqual(['one']);
    lines = ['one', 'two'];
    act(() => {
      result.current.onShowTabs(['plc-1-logs']);
    });
    await waitFor(() => {
      expect(result.current.tabs[1]?.text).toEqual(['one', 'two']);
    });
    expect(logs).toHaveBeenCalledTimes(2);
  });

  it('gives its log back while the page is hidden, and reads it anew when it shows', async () => {
    const logs = vi.fn(logsOf(['one']));
    const { result } = following(logs);
    const visibility = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('hidden');
    document.dispatchEvent(new Event('visibilitychange'));
    expect(logs.mock.calls[0]?.[3].aborted).toBe(true);
    visibility.mockRestore();
    document.dispatchEvent(new Event('visibilitychange'));
    expect(logs).toHaveBeenCalledTimes(2);
    await waitFor(() => {
      expect(result.current.tabs[1]?.text).toEqual(['one']);
    });
  });

  it('notes a stream that ended with an error, and resumes once the node runs again', async () => {
    vi.useFakeTimers();
    let up = false;
    const logs = vi
      .fn<RunCalls['logs']>()
      .mockImplementationOnce(logsOf(['last'], new ApiError('container gone', 'failed')))
      .mockImplementation(logsOf(['last', 'back']));
    const { result } = following(logs, () => up);
    const elapse = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
    await elapse(10);
    expect(result.current.tabs[1]).toMatchObject({
      busy: false,
      stopped: true,
      text: ['last', '[The log stream ended: container gone]'],
    });
    await elapse(10_000);
    expect(logs).toHaveBeenCalledTimes(1);
    up = true;
    await elapse(4000);
    expect(logs).toHaveBeenCalledTimes(2);
    expect(result.current.tabs[1]?.text).toEqual(['last', 'back']);
  });

  it('keeps two shells of one node side by side, each closed on its own', () => {
    const { result } = renderHook(() => useNodeTerminal('swat', [DEPLOY], logsOf([]), () => true));
    for (let i = 0; i < 2; i += 1)
      act(() => {
        result.current.onOpenTab(newTab(result.current.tabs, 'plc-1', 'shell'));
      });
    expect(result.current.tabs.map((t) => t.label)).toEqual(['Deploy', 'plc-1 shell', 'plc-1 shell 2']);
    act(() => {
      result.current.onCloseTab('plc-1-shell');
    });
    expect(result.current.tabs.map((t) => t.id)).toEqual(['deploy', 'plc-1-shell-2']);
  });

  it('opens a shell tab without a log stream, and marks the tabs of a node that stopped', () => {
    const logs = vi.fn(logsOf([]));
    const { result, rerender } = renderHook(({ up }) => useNodeTerminal('swat', [DEPLOY], logs, () => up), {
      initialProps: { up: true },
    });
    act(() => {
      result.current.onOpenTab(newTab([], 'plc-1', 'shell'));
    });
    expect(logs).not.toHaveBeenCalled();
    expect(result.current.tabs[1]).toMatchObject({ id: 'plc-1-shell', kind: 'shell', text: [] });
    expect(result.current.tabs[1]?.stopped).toBeUndefined();
    rerender({ up: false });
    expect(result.current.tabs[1]?.stopped).toBe(true);
    // The Deploy tab belongs to no node.
    expect(result.current.tabs[0]?.stopped).toBeUndefined();
  });
});
