import { act, renderHook, waitFor } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '../../api/errors';
import type { LogLine } from '../../components';
import { sampleRunCalls } from './sampleRun';
import type { Problem } from './types';
import { useEditorRun, type EditorRunCalls, type EditorRunOptions } from './useEditorRun';

const NODES = ['plc-1', 'hmi-1', 'historian'];

/** The hook over the in-memory backend, with a long poll so only the test's actions read it. */
function setup(over: Partial<EditorRunOptions> = {}, calls: EditorRunCalls = sampleRunCalls(0, NODES)) {
  const notify = vi.fn();
  const revision = vi.fn(() => Promise.resolve('r7'));
  const view = renderHook((p: Partial<EditorRunOptions>) =>
    useEditorRun({
      scenario: 'swat',
      calls,
      initial: { phase: 'stopped' },
      revision,
      nodeCount: NODES.length,
      actorNode: undefined,
      saved: true,
      notify,
      pollMs: 60_000,
      ...over,
      ...p,
    }),
  );
  return { ...view, notify, revision, calls };
}

/** A stream that throws `e` after `lines`. */
async function* failing(lines: LogLine[], e: unknown): AsyncGenerator<LogLine> {
  await Promise.resolve();
  for (const l of lines) yield l;
  throw e;
}

describe('useEditorRun', () => {
  it('shows the phase and failure the editor opened with, then the run the backend reports', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.held.phase = 'failed';
    calls.held.failure = 'Router r2 did not start.';
    const { result } = setup({ initial: { phase: 'stopped' } }, calls);
    expect(result.current.run.phase).toBe('stopped');
    await waitFor(() => {
      expect(result.current.run.phase).toBe('failed');
    });
    expect(result.current.run.failure).toEqual({
      title: 'The last deploy failed.',
      detail: 'Router r2 did not start.',
    });
  });

  it('deploys the revision with the record switch, counts started nodes, then reads the running phase', async () => {
    const calls = sampleRunCalls(0, NODES);
    const deploy = vi.spyOn(calls, 'deploy');
    const { result } = setup({}, calls);
    act(() => {
      result.current.actions.onRecordChange(true);
    });
    act(() => {
      result.current.actions.onDeploy();
    });
    expect(result.current.run.phase).toBe('starting');
    expect(result.current.run.progress).toEqual({ done: 0, total: 3 });
    expect(result.current.tabs[0]).toMatchObject({ id: 'deploy', kind: 'deploy', busy: true });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('running');
    });
    expect(deploy).toHaveBeenCalledWith('swat', 'r7', true, expect.any(AbortSignal));
    expect(result.current.run.record).toBe(true);
    const tab = result.current.tabs[0];
    expect(tab?.busy).toBe(false);
    expect(tab?.failed).toBeUndefined();
    expect(tab?.lines.map((l) => l.message)).toEqual([
      'deploying nodes',
      'node plc-1 started',
      'node hmi-1 started',
      'node historian started',
    ]);
    expect(result.current.nodes.map((n) => n.name)).toEqual(NODES);
  });

  it('says that the runs of a scenario with an actor node are recorded, in every phase', async () => {
    const { result, rerender } = setup({ actorNode: 'kali-agent' });
    expect(result.current.run).toMatchObject({ phase: 'stopped', record: true, actorNode: 'kali-agent' });
    act(() => {
      result.current.actions.onDeploy();
    });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('running');
    });
    expect(result.current.run).toMatchObject({ record: true, actorNode: 'kali-agent' });
    // Without the actor the switch is back as the user left it.
    rerender({ actorNode: undefined });
    expect(result.current.run.record).toBe(false);
    expect(result.current.run.actorNode).toBeUndefined();
  });

  it('marks the Deploy tab failed and says why when the stream is cut', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.deploy = () =>
      failing(
        [{ time: '', level: 'info', message: 'deploying nodes' }],
        new ApiError('Docker is not reachable: refused.', 'unreachable'),
      );
    const { result, notify } = setup({}, calls);
    act(() => {
      result.current.actions.onDeploy();
    });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('stopped');
    });
    expect(result.current.tabs[0]).toMatchObject({ failed: true, busy: false });
    expect(notify).toHaveBeenCalledWith({
      tone: 'danger',
      text: 'Could not deploy swat.',
      detail: 'Docker is not reachable: refused.',
    });
  });

  it('marks the tab failed on an error event of a stream that ends cleanly', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.build = async function* () {
      await Promise.resolve();
      yield { time: '', level: 'error', message: 'image build failed' };
    };
    const { result, notify } = setup({}, calls);
    act(() => {
      result.current.actions.onBuild();
    });
    await waitFor(() => {
      expect(result.current.tabs[0]).toMatchObject({ id: 'build', kind: 'build', busy: false, failed: true });
    });
    expect(notify).not.toHaveBeenCalled();
  });

  it('drops a deploy stopped while the canvas is being saved, and deploys the next one once', async () => {
    const saves: (() => void)[] = [];
    const calls = sampleRunCalls(0, NODES);
    const deploy = vi.spyOn(calls, 'deploy');
    const destroy = vi.spyOn(calls, 'destroy');
    const revision = () =>
      new Promise<string>((r) => {
        saves.push(() => {
          r('r7');
        });
      });
    const { result } = setup({ revision }, calls);
    act(() => {
      result.current.actions.onDeploy();
    });
    act(() => {
      result.current.actions.onCancelDeploy();
    });
    expect(result.current.run.phase).toBe('stopped');
    act(() => {
      result.current.actions.onDeploy();
    });
    act(() => {
      for (const saved of saves) saved();
    });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('running');
    });
    expect(deploy).toHaveBeenCalledTimes(1);
    expect(destroy).not.toHaveBeenCalled();
  });

  it('neither deploys nor builds a canvas that cannot be saved, and says why', async () => {
    const calls = sampleRunCalls(0, NODES);
    const deploy = vi.spyOn(calls, 'deploy');
    const build = vi.spyOn(calls, 'build');
    const { result, notify } = setup({ revision: () => Promise.reject(new Error('not saved')) }, calls);
    act(() => {
      result.current.actions.onDeploy();
    });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('stopped');
    });
    act(() => {
      result.current.actions.onBuild();
    });
    await waitFor(() => {
      expect(result.current.tabs.map((t) => [t.kind, t.busy, t.failed])).toEqual([
        ['deploy', false, true],
        ['build', false, true],
      ]);
    });
    expect(notify.mock.calls.map(([t]) => t as unknown)).toEqual([
      { tone: 'danger', text: 'Could not deploy swat.', detail: 'not saved' },
      { tone: 'danger', text: 'Could not build the images of swat.', detail: 'not saved' },
    ]);
    expect(deploy).not.toHaveBeenCalled();
    expect(build).not.toHaveBeenCalled();
  });

  it('stops, cancelling a deploy, and shows stopping until the teardown ends', async () => {
    const calls = sampleRunCalls(5, NODES);
    const { result } = setup({}, calls);
    // Past the save, so the deploy is under way
    await act(async () => {
      result.current.actions.onDeploy();
      await Promise.resolve();
    });
    act(() => {
      result.current.actions.onCancelDeploy();
    });
    expect(result.current.run.phase).toBe('stopping');
    await waitFor(() => {
      expect(result.current.run.phase).toBe('stopped');
    });
    expect(result.current.tabs[0]?.lines.some((l) => l.message === 'scenario destroyed')).toBe(true);
  });

  it('pauses and resumes, and says when the backend refuses', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.held.phase = 'running';
    const { result, notify } = setup({ initial: { phase: 'running' } }, calls);
    act(() => {
      result.current.actions.onPause();
    });
    expect(result.current.run.phase).toBe('pausing');
    await waitFor(() => {
      expect(result.current.run.phase).toBe('paused');
    });
    calls.resume = () => Promise.reject(new ApiError('container gone', 'failed'));
    act(() => {
      result.current.actions.onResume();
    });
    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith({
        tone: 'danger',
        text: 'Could not resume swat.',
        detail: 'container gone',
      });
    });
    expect(result.current.run.phase).toBe('paused');
  });

  it('checks the problems when the sources are saved, and keeps the last ones while checking', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.held.problems = [
      { code: 'bus_too_few_members', target: { kind: 'bus', name: 'can-a' }, problem: 'p', remedy: 'r' },
    ];
    const check = vi.spyOn(calls, 'check');
    const { result, rerender } = setup({ saved: true }, calls);
    await waitFor(() => {
      expect(result.current.problems.status).toBe('done');
    });
    expect(result.current.problems.problems).toHaveLength(1);
    rerender({ saved: false });
    rerender({ saved: true });
    expect(result.current.problems).toMatchObject({
      status: 'checking',
      problems: [{ code: 'bus_too_few_members' }],
    });
    await waitFor(() => {
      expect(result.current.problems.status).toBe('done');
    });
    expect(check).toHaveBeenCalledTimes(2);
  });

  it('runs one check at a time: saves made meanwhile get one more, whose answer counts', async () => {
    const calls = sampleRunCalls(0, NODES);
    const answers: ((found: Problem[]) => void)[] = [];
    calls.check = () => new Promise((r) => answers.push(r));
    const { result, rerender } = setup({ saved: true }, calls);
    for (const saved of [false, true, false, true]) rerender({ saved });
    expect(answers).toHaveLength(1);
    const problem = (name: string): Problem => ({
      code: 'openplc_program_unusable',
      target: { kind: 'node', name },
      problem: 'p',
      remedy: 'r',
    });
    act(() => {
      answers[0]?.([problem('old')]);
    });
    await waitFor(() => {
      expect(answers).toHaveLength(2);
    });
    // The answer is about sources saved over since: the check still runs.
    expect(result.current.problems).toMatchObject({ status: 'checking', problems: [] });
    act(() => {
      answers[1]?.([problem('new')]);
    });
    await waitFor(() => {
      expect(result.current.problems).toMatchObject({
        status: 'done',
        problems: [{ target: { name: 'new' } }],
      });
    });
    expect(answers).toHaveLength(2);
  });

  it('reports a check that could not run, and runs it again on retry', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.check = vi.fn(() => Promise.reject(new Error('down')));
    const { result } = setup({}, calls);
    await waitFor(() => {
      expect(result.current.problems.status).toBe('error');
    });
    act(() => {
      result.current.onRetryCheck();
    });
    expect(calls.check).toHaveBeenCalledTimes(2);
  });

  it('keeps what it shows when a read fails', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.state = () => Promise.reject(new Error('offline'));
    const { result } = setup({ initial: { phase: 'running' } }, calls);
    await act(async () => {
      await result.current.refresh();
    });
    expect(result.current.run.phase).toBe('running');
  });
});
