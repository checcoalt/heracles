import { act, renderHook, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../../api/errors';
import type { NodeState } from '../../api/run';
import { sampleRunCalls } from './sampleRun';
import { useNodeOps, type NodeOpsOptions } from './useNodeOps';

const node = (name: string, state: string): NodeState => ({
  name,
  image: 'node-runner:3.14',
  state,
  exitCode: state === 'exited' ? 1 : 0,
  ip: '10.0.0.2',
  health: '',
  uptimeSeconds: state === 'running' ? 185 : 0,
});

/** The hook over the in-memory backend. */
function setup(over: Partial<NodeOpsOptions> = {}) {
  const calls = sampleRunCalls(0, ['plc-1', 'hmi-1']);
  calls.held.phase = 'running';
  const notify = vi.fn();
  const refresh = vi.fn(() => Promise.resolve());
  const view = renderHook((p: Partial<NodeOpsOptions>) =>
    useNodeOps({
      scenario: 'swat',
      calls,
      phase: 'running',
      nodes: [node('plc-1', 'running'), node('hmi-1', 'exited')],
      refresh,
      notify,
      metricsPollMs: 20,
      ...over,
      ...p,
    }),
  );
  return { ...view, calls, notify, refresh };
}

describe('useNodeOps', () => {
  it('says which nodes run: deployed and not down; a node not reported yet runs', () => {
    const { result, rerender } = setup();
    expect(result.current.running('plc-1')).toBe(true);
    expect(result.current.running('hmi-1')).toBe(false);
    expect(result.current.running('new-1')).toBe(true);
    rerender({ phase: 'stopped' });
    expect(result.current.running('plc-1')).toBe(false);
  });

  it('stops and starts a node, reads the run again and says so', async () => {
    const { result, calls, notify, refresh } = setup();
    act(() => {
      result.current.onStopNode('plc-1');
    });
    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith({
        tone: 'success',
        text: 'Stopped plc-1.',
        detail: 'The rest of the scenario keeps running.',
      });
    });
    expect(calls.held.stopped.has('plc-1')).toBe(true);
    expect(refresh).toHaveBeenCalledTimes(1);
    act(() => {
      result.current.onStartNode('plc-1');
    });
    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith({ tone: 'success', text: 'Started plc-1.' });
    });
    expect(calls.held.stopped.has('plc-1')).toBe(false);
  });

  it('restarts a running node in one call and says what it keeps', async () => {
    const { result, calls, notify, refresh } = setup();
    const restart = vi.spyOn(calls, 'restartNode');
    const stop = vi.spyOn(calls, 'stopNode');
    act(() => {
      result.current.onRestartNode('plc-1');
    });
    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith({
        tone: 'success',
        text: 'Restarted plc-1.',
        detail: 'It keeps the files it had written; a VM starts again from its image.',
      });
    });
    expect(restart).toHaveBeenCalledExactlyOnceWith('swat', 'plc-1');
    expect(stop).not.toHaveBeenCalled();
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it('says why a restart failed', async () => {
    const { result, calls, notify } = setup();
    calls.restartNode = () => Promise.reject(new ApiError('it holds host hardware', 'failed'));
    act(() => {
      result.current.onRestartNode('plc-1');
    });
    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith({
        tone: 'danger',
        text: 'Could not restart plc-1.',
        detail: 'it holds host hardware',
      });
    });
  });

  it('resets a node through its own call and says so', async () => {
    const { result, calls, notify, refresh } = setup();
    const reset = vi.spyOn(calls, 'resetNode');
    act(() => {
      result.current.onResetNode('hmi-1');
    });
    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith({
        tone: 'success',
        text: 'Reset hmi-1.',
        detail: 'It runs from its image, without what it had written.',
      });
    });
    expect(reset).toHaveBeenCalledWith('swat', 'hmi-1');
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it("says why a node operation failed, with the backend's reason, and reads the run again", async () => {
    const { result, calls, notify, refresh } = setup();
    calls.stopNode = () => Promise.reject(new ApiError('no such node', 'not-found'));
    act(() => {
      result.current.onStopNode('ghost');
    });
    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith({
        tone: 'danger',
        text: 'Could not stop ghost.',
        detail: 'no such node',
      });
    });
    // A start that failed may have left the node stopped.
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it('lists, takes and restores VM snapshots through the calls', async () => {
    const { result, calls } = setup();
    const restore = vi.spyOn(calls, 'restoreSnapshot');
    await result.current.snapshots.take('eng-ws', 'clean');
    const list = await result.current.snapshots.list('eng-ws');
    expect(list.map((s) => s.name)).toEqual(['clean']);
    await result.current.snapshots.restore('eng-ws', 'clean');
    expect(restore).toHaveBeenCalledWith('swat', 'eng-ws', 'clean');
  });

  it('downloads a log, and says why it could not', async () => {
    const { result, calls, notify } = setup();
    const download = vi.spyOn(calls, 'downloadLogs');
    result.current.onDownloadLogs('plc-1', 200);
    expect(download).toHaveBeenCalledWith('swat', 'plc-1', 200);
    calls.downloadLogs = () => Promise.reject(new ApiError('container gone', 'failed'));
    result.current.onDownloadLogs('plc-1', undefined);
    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith({
        tone: 'danger',
        text: 'Could not download the log of plc-1.',
        detail: 'container gone',
      });
    });
  });

  it('gives runtime facts only while deployed, sampling the usage of the node asked about', async () => {
    const { result, calls, rerender } = setup();
    const metrics = vi.spyOn(calls, 'metrics');
    expect(result.current.runtimeOf('nobody')).toBeUndefined();
    expect(result.current.runtimeOf('plc-1')).toMatchObject({
      state: 'Running',
      facts: [
        ['Address', '10.0.0.2'],
        ['Image', 'node-runner:3.14'],
      ],
    });
    await waitFor(() => {
      expect(result.current.runtimeOf('plc-1')?.usage?.cpuPercent).toBe(4.2);
    });
    expect(metrics).toHaveBeenCalledWith('swat', 'plc-1');
    expect(result.current.runtimeOf('plc-1')?.since).toBe('Up 3 min');
    // The poll samples again what was asked about since the last sample.
    await waitFor(() => {
      expect(metrics.mock.calls.length).toBeGreaterThan(1);
    });
    rerender({ phase: 'stopped' });
    expect(result.current.runtimeOf('plc-1')).toBeUndefined();
  });
});
