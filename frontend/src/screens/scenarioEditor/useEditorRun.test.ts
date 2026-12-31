import { act, renderHook, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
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
  beforeEach(() => {
    localStorage.clear();
  });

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
      title: 'The last run failed.',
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

  it('remembers the record switch for the next time an editor opens', () => {
    const first = setup();
    expect(first.result.current.run.record).toBe(false);
    act(() => {
      first.result.current.actions.onRecordChange(true);
    });
    first.unmount();
    expect(setup({ scenario: 'dam' }).result.current.run.record).toBe(true);
  });

  it('says while a deploy starts whether it records, as the switch was set for it', async () => {
    const { result } = setup();
    act(() => {
      result.current.actions.onRecordChange(true);
    });
    act(() => {
      result.current.actions.onDeploy();
    });
    expect(result.current.run).toMatchObject({ phase: 'starting', record: true });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('running');
    });
    act(() => {
      result.current.actions.onStop();
    });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('stopped');
    });
    act(() => {
      result.current.actions.onRecordChange(false);
    });
    act(() => {
      result.current.actions.onDeploy();
    });
    expect(result.current.run).toMatchObject({ phase: 'starting', record: false });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('running');
    });
  });

  it('says of a deployed run whether it is recorded, not what the switch is set to', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.held.phase = 'running';
    const { result } = setup({ initial: { phase: 'running' } }, calls);
    act(() => {
      result.current.actions.onRecordChange(true);
    });
    await waitFor(() => {
      expect(result.current.nodes).not.toEqual([]);
    });
    expect(result.current.run.record).toBe(false);
    calls.held.runId = '20261213T101455Z';
    localStorage.clear();
    await act(() => result.current.refresh());
    expect(result.current.run.record).toBe(true);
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

  it('says that a build is done', async () => {
    const { result, notify } = setup({}, sampleRunCalls(0, NODES));
    act(() => {
      result.current.actions.onBuild();
    });
    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith({ tone: 'success', text: 'Built the images of swat.' });
    });
    expect(result.current.tabs[0]).toMatchObject({ id: 'build', busy: false });
  });

  it('runs one build at a time', async () => {
    const calls = sampleRunCalls(0, NODES);
    const build = vi.spyOn(calls, 'build');
    const { result, notify } = setup({}, calls);
    act(() => {
      result.current.actions.onBuild();
      result.current.actions.onBuild();
    });
    expect(notify).toHaveBeenCalledWith({
      tone: 'info',
      text: 'The images of swat are being built already.',
    });
    await waitFor(() => {
      expect(result.current.tabs[0]).toMatchObject({ id: 'build', busy: false });
    });
    expect(build).toHaveBeenCalledOnce();
  });

  it('says why a build failed', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.build = () =>
      failing(
        [{ time: '', level: 'error', message: 'build failed' }],
        new ApiError('pull image "x": no such image', 'failed'),
      );
    const { result, notify } = setup({}, calls);
    act(() => {
      result.current.actions.onBuild();
    });
    await waitFor(() => {
      expect(result.current.tabs[0]).toMatchObject({ id: 'build', kind: 'build', busy: false, failed: true });
    });
    expect(notify).toHaveBeenCalledWith({
      tone: 'danger',
      text: 'Could not build the images of swat.',
      detail: 'pull image "x": no such image',
    });
  });

  it('leaves the reason of a failed deploy to the banner, without a second notice', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.deploy = () => {
      calls.held.phase = 'failed';
      calls.held.failure = 'node r2: port taken';
      return failing(
        [{ time: '', level: 'error', message: 'startup failed' }],
        new ApiError('node r2: port taken', 'failed'),
      );
    };
    const { result, notify } = setup({}, calls);
    act(() => {
      result.current.actions.onDeploy();
    });
    await waitFor(() => {
      expect(result.current.run).toMatchObject({
        phase: 'failed',
        failure: { title: 'The last run failed.', detail: 'node r2: port taken' },
      });
    });
    expect(result.current.tabs[0]).toMatchObject({ failed: true, busy: false });
    expect(notify).not.toHaveBeenCalled();
  });

  it('says why a deploy was refused before it began, whatever the last run ended with', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.held.phase = 'failed';
    calls.held.failure = 'an older reason';
    calls.deploy = () => failing([], new ApiError('revision is stale', 'conflict'));
    const { result, notify } = setup({}, calls);
    act(() => {
      result.current.actions.onDeploy();
    });
    await waitFor(() => {
      expect(notify).toHaveBeenCalledWith({
        tone: 'danger',
        text: 'Could not deploy swat.',
        detail: 'revision is stale',
      });
    });
    expect(result.current.run.phase).toBe('failed');
  });

  it('has the Deploy tab failed when a stop leaves the run failed', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.destroy = () => {
      calls.held.phase = 'failed';
      return Promise.reject(new ApiError('network in use', 'failed'));
    };
    const { result } = setup({}, calls);
    act(() => {
      result.current.actions.onDeploy();
    });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('running');
    });
    act(() => {
      result.current.actions.onStop();
    });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('failed');
    });
    expect(result.current.tabs[0]).toMatchObject({ failed: true, busy: false });
  });

  it('has the Deploy tab failed when the run ends failed, not when an action on a node fails', async () => {
    const calls = sampleRunCalls(0, NODES);
    const { result } = setup({}, calls);
    act(() => {
      result.current.actions.onDeploy();
    });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('running');
    });
    calls.held.events.push({ time: '', level: 'error', message: 'stop node "hmi-1": no answer' });
    await waitFor(() => {
      expect(result.current.tabs[0]?.lines.at(-1)?.level).toBe('error');
    });
    expect(result.current.tabs[0]?.failed).toBeUndefined();
    calls.held.phase = 'failed';
    await waitFor(() => {
      expect(result.current.run.phase).toBe('failed');
    });
    expect(result.current.tabs[0]?.failed).toBe(true);
  });

  it('shows what happens to a running scenario after its deploy, each record once', async () => {
    const calls = sampleRunCalls(0, NODES);
    const { result } = setup({}, calls);
    act(() => {
      result.current.actions.onDeploy();
    });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('running');
    });
    calls.held.events.push({ time: '', level: 'warn', message: 'node hmi-1 exited' });
    await waitFor(() => {
      expect(result.current.tabs[0]?.lines.at(-1)?.message).toBe('node hmi-1 exited');
    });
    act(() => {
      result.current.actions.onStop();
    });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('stopped');
    });
    expect(result.current.tabs[0]?.lines.map((l) => l.message)).toEqual([
      'deploying nodes',
      'node plc-1 started',
      'node hmi-1 started',
      'node historian started',
      'node hmi-1 exited',
      'stopped',
    ]);
  });

  it('shows the run of a scenario that was deployed before the editor opened', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.held.phase = 'running';
    calls.held.events = [{ time: '1', level: 'info', message: 'running' }];
    const { result } = setup({ initial: { phase: 'running' } }, calls);
    await waitFor(() => {
      expect(result.current.tabs[0]).toMatchObject({
        id: 'deploy',
        busy: false,
        lines: [{ message: 'running' }],
      });
    });
  });

  it('takes in the records that arrive together at once, not one by one', async () => {
    const calls = sampleRunCalls(0, NODES);
    let reads = 0;
    calls.held.phase = 'running';
    // Each update of the tab reads the time of its first record
    calls.held.events = Array.from({ length: 1000 }, (_, i) => ({
      get time() {
        reads += 1;
        return '1';
      },
      level: 'info',
      message: `line ${String(i)}`,
    }));
    const { result } = setup({ initial: { phase: 'running' } }, calls);
    await waitFor(() => {
      expect(result.current.tabs[0]?.lines).toHaveLength(1000);
    });
    expect(reads).toBeGreaterThan(0);
    expect(reads).toBeLessThan(50);
  });

  it('reads the run as soon as its events end', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.held.phase = 'running';
    const { result } = setup({ initial: { phase: 'running' } }, calls);
    await waitFor(() => {
      expect(result.current.nodes).toHaveLength(3);
    });
    calls.held.phase = 'failed';
    calls.held.failure = 'the signal bus closed';
    await waitFor(() => {
      expect(result.current.run.failure?.detail).toBe('the signal bus closed');
    });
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
    expect(result.current.tabs[0]?.lines.some((l) => l.message === 'stopped')).toBe(true);
  });

  it('pauses and resumes, and says when the backend refuses', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.held.phase = 'running';
    const { result, notify } = setup({ initial: { phase: 'running' } }, calls);
    act(() => {
      result.current.actions.onPause();
    });
    expect(result.current.run.phase).toBe('running');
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

  it('says nothing of a pause or a resume that a stop cut short', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.held.phase = 'running';
    let cut: (e: Error) => void = () => undefined;
    calls.pause = () => new Promise((_, reject) => (cut = reject));
    const { result, notify } = setup({ initial: { phase: 'running' } }, calls);
    act(() => {
      result.current.actions.onPause();
    });
    act(() => {
      result.current.actions.onStop();
    });
    act(() => {
      cut(new ApiError('context canceled', 'failed'));
    });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('stopped');
    });
    expect(notify).not.toHaveBeenCalled();
  });

  it('checks the problems when the sources are saved, and keeps the last ones while checking', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.held.problems = [
      {
        code: 'bus_too_few_members',
        target: { kind: 'bus', name: 'can-a' },
        problem: 'p',
        remedy: 'r',
        severity: 'error',
      },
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
      severity: 'error',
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

  it('has a Signals tab and the running links while the scenario is up, and neither once stopped', async () => {
    const calls = sampleRunCalls(0, NODES);
    const link = { a: { node: 'plc-1', iface: 'eth1' }, b: { node: 'r2', iface: 'eth1' } };
    calls.held.phase = 'paused';
    calls.held.links = [{ deployed: link, current: { ...link, aToB: { lossPercent: 5 } } }];
    const { result } = setup({}, calls);
    await waitFor(() => {
      expect(result.current.links).toEqual(calls.held.links);
    });
    expect(result.current.tabs.map((t) => t.id)).toContain('signals');
    act(() => {
      result.current.actions.onStop();
    });
    await waitFor(() => {
      expect(result.current.run.phase).toBe('stopped');
    });
    expect(result.current.links).toEqual([]);
    expect(result.current.tabs.map((t) => t.id)).not.toContain('signals');
  });

  it('tells why the observer paused the run, and keeps the id of the last run after its end', async () => {
    const calls = sampleRunCalls(0, NODES);
    calls.held.phase = 'paused';
    calls.held.pauseReason = 'the disk has 1.9 GiB free';
    calls.held.runId = '20261213T101455Z';
    const { result } = setup({ initial: { phase: 'paused' } }, calls);
    await waitFor(() => {
      expect(result.current.run.pauseReason).toBe('the disk has 1.9 GiB free');
    });
    expect(result.current.runId).toBe('20261213T101455Z');
    calls.held.phase = 'stopped';
    delete calls.held.pauseReason;
    delete calls.held.runId;
    await act(async () => {
      await result.current.refresh();
    });
    expect(result.current.run).not.toHaveProperty('pauseReason');
    expect(result.current.runId).toBe('20261213T101455Z');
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
