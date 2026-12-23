import { act, renderHook, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../../../api/errors';
import type { RunCalls } from '../../../api/run';
import type { TerminalTab } from '../types';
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

describe('useNodeTerminal', () => {
  it('follows a node log into its tab, after the base tabs', async () => {
    const logs = vi.fn(logsOf(['one', 'two']));
    const { result } = renderHook(() => useNodeTerminal('swat', [DEPLOY], logs, () => true));
    act(() => {
      result.current.onOpenTab('plc-1', 'logs');
    });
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

  it('opens a tab once, and stops following when it closes', async () => {
    let signal: AbortSignal | undefined;
    const logs: RunCalls['logs'] = (scenario, node, tail, s) => {
      signal = s;
      expect(tail).toBe(MAX_LOG_LINES);
      return logsOf([])(scenario, node, tail, s);
    };
    const { result } = renderHook(() => useNodeTerminal('swat', [], logs, () => true));
    act(() => {
      result.current.onOpenTab('plc-1', 'logs');
    });
    act(() => {
      result.current.onOpenTab('plc-1', 'logs');
    });
    expect(result.current.tabs).toHaveLength(1);
    act(() => {
      result.current.onCloseTab('plc-1-logs');
    });
    expect(signal?.aborted).toBe(true);
    expect(result.current.tabs).toHaveLength(0);
    await Promise.resolve();
  });

  it('notes a stream that ended with an error, and is no longer busy', async () => {
    const logs = logsOf(['last'], new ApiError('container gone', 'failed'));
    const { result } = renderHook(() => useNodeTerminal('swat', [], logs, () => true));
    act(() => {
      result.current.onOpenTab('plc-1', 'logs');
    });
    await waitFor(() => {
      expect(result.current.tabs[0]?.busy).toBe(false);
    });
    expect(result.current.tabs[0]?.text).toEqual(['last', '[The log stream ended: container gone]']);
  });

  it('opens a shell tab without a log stream, and marks the tabs of a node that stopped', () => {
    const logs = vi.fn(logsOf([]));
    const { result, rerender } = renderHook(({ up }) => useNodeTerminal('swat', [DEPLOY], logs, () => up), {
      initialProps: { up: true },
    });
    act(() => {
      result.current.onOpenTab('plc-1', 'shell');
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
