import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { LogLine, ToastInput } from '../../components';
import { startedNode, type NodeState, type RunCalls, type ScenarioRun } from '../../api/run';
import { follow } from '../../api/follow';
import { oneAtATime } from '../../api/oneAtATime';
import { errorMessage, NO_REASON } from '../../format/errorMessage';
import { isDeployed, isRunning } from '../../features/scenarios/phase';
import { useStoredFlag } from '../../hooks/useStoredFlag';
import { STORAGE_KEYS } from '../../storage/keys';
import type { LiveLink } from '../../api/conditioning';
import type { EditorActions, ProblemCheck, RunPhase, RunState, TerminalTab } from './types';

/** How often the run is read again while nothing happens here, so another client's changes show. */
export const RUN_POLL_MS = 5000;

/** The calls the run takes; the backend's are runApi, stories and tests pass stand-ins. */
export type EditorRunCalls = Pick<
  RunCalls,
  'state' | 'build' | 'deploy' | 'destroy' | 'events' | 'pause' | 'resume' | 'check'
>;

export interface EditorRunOptions {
  scenario: string;
  calls: EditorRunCalls;
  /** The phase and failure read when the editor opened, shown until the next read of the run. */
  initial: { phase: RunPhase; failure?: string };
  /** Saves what is on screen and gives its source revision, which a deploy runs. Rejects when it cannot be saved. */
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
  /** The run being recorded, or the last one recorded since the editor opened. */
  runId: string | undefined;
  /** The Deploy and Build tabs, once there is something to show, and Signals while the scenario runs. */
  tabs: readonly TerminalTab[];
  actions: Omit<EditorActions, 'onRetryConnection'>;
  /** The nodes of the deployed scenario, as the backend last reported them. */
  nodes: readonly NodeState[];
  /** The wired links of the deployed scenario, as the backend last reported them. */
  links: readonly LiveLink[];
  problems: ProblemCheck;
  onRetryCheck: () => void;
  /** Reads the run again now, after an operation on one of its nodes. */
  refresh: () => Promise<void>;
}

/** The tab of the live signals, there while the scenario runs. */
const SIGNALS_TAB: TerminalTab = { id: 'signals', label: 'Signals', kind: 'signals', lines: [] };

/** The failure of a run the backend remembers, as the banner over the canvas shows it. */
function failureOf(r: Pick<ScenarioRun, 'phase' | 'failure'>): RunState['failure'] {
  return r.phase === 'failed' ? { title: 'The last run failed.', detail: r.failure ?? NO_REASON } : undefined;
}

/** The phase of a run and what goes with it; whether it is recorded is kept apart. */
type PhaseState = Omit<RunState, 'record'>;

/** The phase of `r`, and why it failed or was paused. */
function stateOf(r: Pick<ScenarioRun, 'phase' | 'failure' | 'pauseReason'>): PhaseState {
  const failure = failureOf(r);
  return {
    phase: r.phase,
    ...(failure && { failure }),
    ...(r.pauseReason && { pauseReason: r.pauseReason }),
  };
}

/** A Deploy or Build tab with these records, failed once one is an error. */
function logTab(kind: 'deploy' | 'build', busy: boolean, lines: readonly LogLine[] = []): TerminalTab {
  return {
    id: kind,
    label: kind === 'deploy' ? 'Deploy' : 'Build',
    kind,
    busy,
    lines: [...lines],
    ...(lines.some((l) => l.level === 'error') && { failed: true }),
  };
}

/**
 * The Deploy tab with the records a stream has given so far. Every stream of a run starts from the
 * run's first record, so one opened again changes nothing until it is past what the tab shows.
 */
function replayed(tab: TerminalTab | undefined, got: readonly LogLine[], busy: boolean): TerminalTab {
  const same = tab?.lines[0]?.time === got[0]?.time;
  return tab && same && tab.lines.length > got.length ? tab : logTab('deploy', busy, got);
}

/**
 * Reads `lines` to their end, adding each to `got`, and hands `got` to `show` once for all those that
 * arrive together: a run opened again gives thousands at once. After `stopped` it reads and shows no more.
 */
async function readLines(
  lines: AsyncIterable<LogLine>,
  got: LogLine[],
  show: (got: readonly LogLine[]) => void,
  stopped: () => boolean,
): Promise<void> {
  let timer: number | undefined;
  const flush = () => {
    timer = undefined;
    if (!stopped()) show(got);
  };
  try {
    for await (const line of lines) {
      if (stopped()) return;
      got.push(line);
      timer ??= window.setTimeout(flush, 0);
    }
  } finally {
    // What waits is shown before the end is told
    window.clearTimeout(timer);
    if (timer !== undefined) flush();
  }
}

/**
 * The run of the scenario open in the editor, through the backend: Deploy, Build, Pause, Resume,
 * Stop and Cancel, the run's events as the Deploy tab for as long as it is deployed, whoever
 * deployed it, and the build's as the Build tab, the problems of the scenario, and the phase
 * read again every `pollMs`. While an operation of this tab runs, its own phase shows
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
  const [run, setRun] = useState<PhaseState>(() => stateOf(initial));
  // The record switch, remembered in this browser, and whether the run that is deployed is recorded.
  const [record, setRecord] = useStoredFlag(STORAGE_KEYS.recordRun, false);
  const [recorded, setRecorded] = useState(false);
  const [nodes, setNodes] = useState<readonly NodeState[]>([]);
  const [links, setLinks] = useState<readonly LiveLink[]>([]);
  const [runId, setRunId] = useState<string>();
  const [deployTab, setDeployTab] = useState<TerminalTab>();
  const [buildTab, setBuildTab] = useState<TerminalTab>();
  const [problems, setProblems] = useState<ProblemCheck>({ status: 'checking', problems: [] });
  // The operation of this tab that owns the phase, if any; reads wait while it runs.
  const op = useRef<'deploy' | 'stop' | 'pause' | 'resume'>(undefined);
  // The deploy that waits for the canvas to be saved, not sent yet; Stop drops it.
  const saving = useRef<object>(undefined);
  // Whether a deploy of this tab streams the run's events: the run is not followed meanwhile.
  const [deploying, setDeploying] = useState(false);
  // The stream of the run's events that fills the Deploy tab, while one is read.
  const reading = useRef(Promise.resolve());
  const newestCheck = useRef(0);
  const live = useRef(true);
  const building = useRef(false);
  const streams = useRef(new Set<AbortController>());
  const latest = useRef({ calls, revision, notify });
  useEffect(() => {
    latest.current = { calls, revision, notify };
  });
  useEffect(() => {
    live.current = true;
    const open = streams.current;
    return () => {
      // A stream of a page that is gone is dropped; a deploy goes on without it.
      live.current = false;
      for (const c of open) c.abort();
    };
  }, []);

  /** Reads the run and shows it, unless an operation of this tab owns the phase; gives the phase read. */
  const readRun = useCallback(async (): Promise<RunPhase | undefined> => {
    try {
      const r = await latest.current.calls.state(scenario);
      if (!live.current || op.current) return undefined;
      setRun(stateOf(r));
      setRecorded(r.runId !== undefined);
      setNodes(r.nodes);
      setLinks(r.links);
      // A run stays readable after its end
      if (r.runId) setRunId(r.runId);
      return r.phase;
    } catch {
      // A read that fails keeps what is shown; the next one tries again.
      return undefined;
    }
  }, [scenario]);
  const refresh = useCallback(async () => {
    await readRun();
  }, [readRun]);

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

  const following = isDeployed(run.phase) && !deploying;
  useEffect(() => {
    if (!following) return;
    const ctl = new AbortController();
    /** Reads the run's events until it has stopped, then reads how it ended. */
    const read = async (signal: AbortSignal) => {
      const show = (got: readonly LogLine[]) => {
        setDeployTab((t) => replayed(t, got, false));
      };
      try {
        await readLines(latest.current.calls.events(scenario, signal), [], show, () => signal.aborted);
      } catch {
        // The run ended before the stream opened, or the backend is away: the next read of the run tells.
      }
      if (!signal.aborted) void readRun();
    };
    follow((signal) => {
      reading.current = read(signal);
      return reading.current;
    }, ctl.signal);
    return () => {
      ctl.abort();
    };
  }, [following, scenario, readRun]);

  /** Ends an operation of this tab, if it still owns the phase, and reads the backend's. */
  const settle = async (mine: NonNullable<typeof op.current>) => {
    if (op.current === mine) op.current = undefined;
    return readRun();
  };

  /** Says that an operation failed, with the backend's reason. */
  const failed = (what: string, e: unknown) => {
    if (live.current)
      latest.current.notify({ tone: 'danger', text: `Could not ${what}.`, detail: errorMessage(e) });
  };

  /**
   * Reads the records of a deploy or a build to the end of the stream, handing each time those read
   * so far to `show`, and gives whether any came and what cut the stream, if anything did.
   */
  const stream = async (
    lines: (signal: AbortSignal) => Promise<AsyncIterable<LogLine>>,
    show: (got: readonly LogLine[]) => void,
  ): Promise<{ begun: boolean; cut?: unknown }> => {
    const ctl = new AbortController();
    streams.current.add(ctl);
    const got: LogLine[] = [];
    try {
      await readLines(await lines(ctl.signal), got, show, () => !live.current);
      return { begun: got.length > 0 };
    } catch (e) {
      return { begun: got.length > 0, cut: e };
    } finally {
      streams.current.delete(ctl);
    }
  };

  const deploy = () => {
    if (op.current) return;
    op.current = 'deploy';
    const { calls: c, revision: rev } = latest.current;
    const total = nodeCount;
    setRun({ phase: 'starting', progress: { done: 0, total } });
    setRecorded(record);
    setDeployTab(logTab('deploy', true));
    setDeploying(true);
    const waiting = {};
    saving.current = waiting;
    void (async () => {
      const at = rev();
      await at.catch(() => undefined);
      // Stop came while the canvas was being saved: nothing was deployed.
      if (saving.current !== waiting) return;
      saving.current = undefined;
      const read = stream(
        async (signal) => c.deploy(scenario, await at, record, signal),
        (got) => {
          setDeployTab((t) => replayed(t, got, true));
          const done = new Set(got.map(startedNode).filter((n) => n !== undefined)).size;
          setRun((r) => (r.phase === 'starting' ? { ...r, progress: { done, total } } : r));
        },
      );
      reading.current = read.then(() => undefined);
      const { begun, cut } = await read;
      if (!live.current) return;
      setDeployTab((t) => t && { ...t, busy: false, ...(cut !== undefined && { failed: true }) });
      const phase = await settle('deploy');
      setDeploying(false);
      // The banner says why a deploy that had begun failed.
      if (cut !== undefined && !(begun && phase === 'failed')) failed(`deploy ${scenario}`, cut);
      // A failed deploy may be about a problem a check names.
      void check();
    })();
  };

  const stop = () => {
    if (op.current === 'stop') return;
    if (saving.current) {
      saving.current = undefined;
      setDeployTab(undefined);
      setDeploying(false);
      setRun({ phase: 'stopped' });
      void settle('deploy');
      return;
    }
    op.current = 'stop';
    const c = latest.current.calls;
    setRun({ phase: 'stopping' });
    void (async () => {
      let cut: unknown;
      try {
        await c.destroy(scenario);
      } catch (e) {
        cut = e;
      }
      // The teardown's records come with the run's others: the tab shows the last before the run ends.
      await reading.current;
      const phase = await settle('stop');
      // The banner says what a teardown left on the host.
      if (cut !== undefined && phase !== 'failed') failed(`stop ${scenario}`, cut);
    })();
  };

  const build = () => {
    const { calls: c, revision: rev, notify: tell } = latest.current;
    if (building.current) {
      tell({ tone: 'info', text: `The images of ${scenario} are being built already.` });
      return;
    }
    building.current = true;
    setBuildTab(logTab('build', true));
    void (async () => {
      const { cut } = await stream(
        async (signal) => {
          // A build takes the sources as they are saved: what is on screen is saved first.
          await rev();
          return c.build(scenario, signal);
        },
        (got) => {
          setBuildTab(logTab('build', true, got));
        },
      );
      building.current = false;
      setBuildTab((t) => t && { ...t, busy: false, ...(cut !== undefined && { failed: true }) });
      if (cut !== undefined) failed(`build the images of ${scenario}`, cut);
      else if (live.current)
        latest.current.notify({ tone: 'success', text: `Built the images of ${scenario}.` });
    })();
  };

  /** Pause or Resume: a unary call, whose failure is told unless a Stop cut it short. */
  const toggle = (mine: 'pause' | 'resume') => {
    if (op.current) return;
    op.current = mine;
    const c = latest.current.calls;
    void (async () => {
      try {
        await (mine === 'pause' ? c.pause(scenario) : c.resume(scenario));
      } catch (e) {
        if (op.current === mine) failed(`${mine} ${scenario}`, e);
      }
      await settle(mine);
    })();
  };

  return {
    runId,
    run:
      actorNode === undefined
        ? { ...run, record: isDeployed(run.phase) ? recorded : record }
        : { ...run, record: true, actorNode },
    tabs: [
      deployTab && run.phase === 'stopping' ? { ...deployTab, busy: true } : deployTab,
      buildTab,
      isRunning(run.phase) ? SIGNALS_TAB : undefined,
    ].filter((t) => t !== undefined),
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
      onRecordChange: setRecord,
    },
    nodes,
    links,
    problems,
    onRetryCheck: () => void check(),
    refresh,
  };
}
