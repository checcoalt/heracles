import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { LogLine, ToastInput } from '../../components';
import { startedNode, type NodeState, type RunCalls, type ScenarioRun } from '../../api/run';
import { oneAtATime } from '../../api/oneAtATime';
import { errorMessage } from '../../format/errorMessage';
import type { EditorActions, ProblemCheck, RunPhase, RunState, TerminalTab } from './types';

/** How often the run is read again while nothing happens here, so another client's changes show. */
export const RUN_POLL_MS = 5000;

/** The calls the run takes; the backend's are runApi, stories and tests pass stand-ins. */
export type EditorRunCalls = Pick<
  RunCalls,
  'state' | 'build' | 'deploy' | 'destroy' | 'pause' | 'resume' | 'check'
>;

export interface EditorRunOptions {
  scenario: string;
  calls: EditorRunCalls;
  /** The phase and failure read when the editor opened, shown until the next read of the run. */
  initial: { phase: RunPhase; failure?: string };
  /** The source revision a deploy or build runs: what is on screen, once it is saved. Rejects when it cannot be. */
  revision: () => Promise<string>;
  /** How many nodes a deploy starts, for its progress. */
  nodeCount: number;
  /** The name of an actor node, when the scenario has one: the backend records its every run. */
  actorNode: string | undefined;
  /** The scenario's sources are saved: the problems are checked again each time this turns true. */
  saved: boolean;
  /** Tells the user what failed. */
  notify: (toast: ToastInput) => void;
  pollMs?: number;
}

export interface EditorRun {
  run: RunState;
  /** The Deploy and Build tabs, once there is something to show. */
  tabs: readonly TerminalTab[];
  actions: Omit<EditorActions, 'onRetryConnection'>;
  /** The nodes of the deployed scenario, as the backend last reported them. */
  nodes: readonly NodeState[];
  problems: ProblemCheck;
  onRetryCheck: () => void;
  /** Reads the run again now, after an operation on one of its nodes. */
  refresh: () => Promise<void>;
}

/** The failure of a run the backend remembers, as the banner over the canvas shows it. */
function failureOf(r: Pick<ScenarioRun, 'phase' | 'failure'>): RunState['failure'] {
  return r.phase === 'failed'
    ? { title: 'The last deploy failed.', detail: r.failure ?? 'The backend gave no reason.' }
    : undefined;
}

/** A run state with the phase and failure of `r` and the record switch kept. */
function stateOf(r: Pick<ScenarioRun, 'phase' | 'failure'>, record: boolean): RunState {
  const failure = failureOf(r);
  return { phase: r.phase, record, ...(failure && { failure }) };
}

/** A log tab with one more line, and failed once a line is an error. */
function withLine(tab: TerminalTab, line: LogLine): TerminalTab {
  return { ...tab, lines: [...tab.lines, line], ...(line.level === 'error' && { failed: true }) };
}

/** A fresh Deploy or Build tab, its process running. */
function logTab(kind: 'deploy' | 'build'): TerminalTab {
  return { id: kind, label: kind === 'deploy' ? 'Deploy' : 'Build', kind, busy: true, lines: [] };
}

/**
 * The run of the scenario open in the editor, through the backend: Deploy, Build, Pause, Resume,
 * Stop and Cancel, their logs as the Deploy and Build tabs, the problems that block a deploy, and
 * the phase read again every `pollMs`. While an operation of this tab runs, its own phase shows
 * and the reads wait; when it ends the backend's phase is read at once.
 */
export function useEditorRun({
  scenario,
  calls,
  initial,
  revision,
  nodeCount,
  actorNode,
  saved,
  notify,
  pollMs = RUN_POLL_MS,
}: EditorRunOptions): EditorRun {
  const [run, setRun] = useState<RunState>(() => stateOf(initial, false));
  const [nodes, setNodes] = useState<readonly NodeState[]>([]);
  const [deployTab, setDeployTab] = useState<TerminalTab>();
  const [buildTab, setBuildTab] = useState<TerminalTab>();
  const [problems, setProblems] = useState<ProblemCheck>({ status: 'checking', problems: [] });
  // The operation of this tab that owns the phase, if any; reads wait while it runs.
  const op = useRef<'deploy' | 'stop' | 'pause' | 'resume'>(undefined);
  // The deploy that waits for the canvas to be saved, not sent yet; Stop drops it.
  const saving = useRef<object>(undefined);
  const newestCheck = useRef(0);
  const live = useRef(true);
  const streams = useRef(new Set<AbortController>());
  const latest = useRef({ calls, revision, notify, record: run.record });
  useEffect(() => {
    latest.current = { calls, revision, notify, record: run.record };
  });
  useEffect(() => {
    live.current = true;
    const open = streams.current;
    return () => {
      // A stream of a page that is gone is dropped; Destroy runs to its end on the backend anyway.
      live.current = false;
      for (const c of open) c.abort();
    };
  }, []);

  const refresh = useCallback(async () => {
    try {
      const r = await latest.current.calls.state(scenario);
      if (!live.current || op.current) return;
      setRun((cur) => stateOf(r, cur.record));
      setNodes(r.nodes);
    } catch {
      // A read that fails keeps what is shown; the next one tries again.
    }
  }, [scenario]);

  const runCheck = useMemo(() => oneAtATime(() => calls.check(scenario)), [calls, scenario]);
  const check = useCallback(async () => {
    // An answer with a later check waiting is about sources saved over since: only the newest counts.
    const mine = ++newestCheck.current;
    const current = () => live.current && mine === newestCheck.current;
    setProblems((p) => ({ ...p, status: 'checking' }));
    try {
      const found = await runCheck();
      if (current()) setProblems({ status: 'done', problems: found, checkedAt: new Date() });
    } catch {
      if (current()) setProblems((p) => ({ ...p, status: 'error' }));
    }
  }, [runCheck]);

  useEffect(() => {
    void refresh();
    const t = window.setInterval(() => {
      if (document.visibilityState === 'visible') void refresh();
    }, pollMs);
    return () => {
      window.clearInterval(t);
    };
  }, [refresh, pollMs]);

  useEffect(() => {
    // The check marks itself running so the panel keeps the last problems while it runs.
    // eslint-disable-next-line react-hooks/set-state-in-effect
    if (saved) void check();
  }, [saved, check]);

  /** Ends an operation of this tab, if it still owns the phase, and reads the backend's. */
  const settle = async (mine: NonNullable<typeof op.current>) => {
    if (op.current === mine) op.current = undefined;
    await refresh();
  };

  /** Says that an operation failed, with the backend's reason. */
  const failed = (what: string, e: unknown) => {
    if (live.current)
      latest.current.notify({ tone: 'danger', text: `Could not ${what}.`, detail: errorMessage(e) });
  };

  /** Streams records into the Deploy or Build tab until the stream ends; a cut stream marks it failed. */
  const stream = async (
    kind: 'deploy' | 'build',
    lines: (signal: AbortSignal) => AsyncIterable<LogLine> | Promise<AsyncIterable<LogLine>>,
    onLine: (line: LogLine) => void,
    what: string,
  ): Promise<void> => {
    const setTab = kind === 'deploy' ? setDeployTab : setBuildTab;
    const ctl = new AbortController();
    streams.current.add(ctl);
    let cut = false;
    try {
      for await (const line of await lines(ctl.signal)) {
        if (!live.current) return;
        setTab((t) => withLine(t ?? logTab(kind), line));
        onLine(line);
      }
    } catch (e) {
      cut = true;
      if (!ctl.signal.aborted) failed(what, e);
    } finally {
      streams.current.delete(ctl);
      if (live.current)
        setTab((t) => ({ ...(t ?? logTab(kind)), busy: false, ...(cut && { failed: true }) }));
    }
  };

  const deploy = () => {
    if (op.current) return;
    op.current = 'deploy';
    const { calls: c, revision: rev, record } = latest.current;
    const started = new Set<string>();
    const total = nodeCount;
    setRun((r) => ({ phase: 'starting', progress: { done: 0, total }, record: r.record }));
    setDeployTab(logTab('deploy'));
    const waiting = {};
    saving.current = waiting;
    void (async () => {
      const at = rev();
      await at.catch(() => undefined);
      // Stop came while the canvas was being saved: nothing was deployed.
      if (saving.current !== waiting) return;
      saving.current = undefined;
      await stream(
        'deploy',
        async (signal) => c.deploy(scenario, await at, record, signal),
        (line) => {
          const node = startedNode(line);
          if (node === undefined || started.has(node)) return;
          started.add(node);
          setRun((r) => (r.phase === 'starting' ? { ...r, progress: { done: started.size, total } } : r));
        },
        `deploy ${scenario}`,
      );
      await settle('deploy');
      // A failed deploy may be about a problem a check names.
      void check();
    })();
  };

  const stop = () => {
    if (op.current === 'stop') return;
    if (saving.current) {
      saving.current = undefined;
      setDeployTab(undefined);
      setRun((r) => ({ phase: 'stopped', record: r.record }));
      void settle('deploy');
      return;
    }
    // Destroy also cancels a deploy that is starting: its stream ends with the rollback.
    op.current = 'stop';
    const c = latest.current.calls;
    setRun((r) => ({ phase: 'stopping', record: r.record }));
    setDeployTab((t) => (t ? { ...t, busy: true } : logTab('deploy')));
    void (async () => {
      await stream(
        'deploy',
        () => c.destroy(scenario),
        () => undefined,
        `stop ${scenario}`,
      );
      await settle('stop');
    })();
  };

  const build = () => {
    const { calls: c, revision: rev } = latest.current;
    setBuildTab(logTab('build'));
    void stream(
      'build',
      async (signal) => c.build(scenario, await rev(), signal),
      () => undefined,
      `build the images of ${scenario}`,
    );
  };

  /** Pause or Resume: a unary call, its phase shown until the backend's is read. */
  const toggle = (mine: 'pause' | 'resume') => {
    if (op.current) return;
    op.current = mine;
    const c = latest.current.calls;
    if (mine === 'pause') setRun((r) => ({ phase: 'pausing', record: r.record }));
    void (async () => {
      try {
        await (mine === 'pause' ? c.pause(scenario) : c.resume(scenario));
      } catch (e) {
        failed(`${mine} ${scenario}`, e);
      }
      await settle(mine);
    })();
  };

  return {
    run: actorNode === undefined ? run : { ...run, record: true, actorNode },
    tabs: [deployTab, buildTab].filter((t): t is TerminalTab => t !== undefined),
    actions: {
      onBuild: build,
      onDeploy: deploy,
      onCancelDeploy: stop,
      onStop: stop,
      onPause: () => {
        toggle('pause');
      },
      onResume: () => {
        toggle('resume');
      },
      // A scenario-wide snapshot has no backend call; VM snapshots are taken per node.
      onRecordChange: (record) => {
        setRun((r) => ({ ...r, record }));
      },
    },
    nodes,
    problems,
    onRetryCheck: () => void check(),
    refresh,
  };
}
