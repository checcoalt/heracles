import type { LogLine } from '../../components';
import { pretend } from '../../api/pretend';
import { logTime, type LiveSignal, type NodeState, type RunCalls } from '../../api/run';
import { create } from '@bufbuild/protobuf';
import { NodeMetricsSchema } from '../../api/generated/heracles/v1/control_pb';
import { sampleReader } from '../../features/conversation/sampleConversation';
import type { Snapshot } from './dialogs/snapshots';
import { BUILD_TAB, SAMPLE_DEPLOY_NODES, sampleLogs } from './terminal/sampleTerminal';
import { isDeployed } from '../../features/scenarios/phase';
import type { LiveLink } from '../../api/conditioning';
import type { Problem, RunPhase } from './types';

/** A record of the stand-in, stamped now, in the words the backend's deploy uses. */
function line(level: LogLine['level'], message: string, attrs: Record<string, string> = {}): LogLine {
  return { time: logTime(new Date()), level, component: 'orchestration', message, attrs };
}

/** Signals of a small plant, one of them never written. */
export const SAMPLE_SIGNALS: readonly LiveSignal[] = [
  { id: 'alarm', value: 0, writes: 0, writer: 'plc-1' },
  { id: 'inflow', value: 2.5, writes: 1204, writer: 'plc-1' },
  { id: 'level', value: 0.812345678, writes: 12041, writer: 'plant-1' },
  { id: 'spare', value: 0, writes: 0, writer: '' },
];

/** What the stand-in backend holds, for a test to read or set. */
export interface SampleRunState {
  phase: RunPhase;
  failure?: string;
  pauseReason?: string;
  runId?: string;
  /** Nodes stopped one by one. */
  stopped: Set<string>;
  snapshots: Map<string, Snapshot[]>;
  /** The wired links of the deployed scenario. */
  links: LiveLink[];
  problems: Problem[];
  /** The records of the current run, or of the last one. */
  events: LogLine[];
}

/**
 * An in-memory stand-in for the backend's run calls, for stories and tests: Deploy starts the
 * sample nodes one by one, Stop tears them down, Pause and Resume flip the phase, nodes stop and
 * start or are reset, VM snapshots are kept, and logs are the sample lines. `stepMs` paces every step.
 */
export function sampleRunCalls(
  stepMs = 0,
  nodes: readonly string[] = SAMPLE_DEPLOY_NODES,
): RunCalls & { held: SampleRunState } {
  const s: SampleRunState = {
    phase: 'stopped',
    stopped: new Set(),
    snapshots: new Map(),
    links: [],
    problems: [],
    events: [],
  };
  let reads = 0;
  /** Adds one record to the run's, and gives it back. */
  const say = (message: string): LogLine => {
    const l = line('info', message);
    s.events.push(l);
    return l;
  };
  /** The nodes as Status reports them. */
  const nodeStates = (): NodeState[] =>
    s.phase === 'stopped' || s.phase === 'failed'
      ? []
      : nodes.map((name, i) => ({
          name,
          image: 'node-runner:3.14',
          state: s.stopped.has(name) ? 'exited' : s.phase === 'paused' ? 'paused' : 'running',
          exitCode: s.stopped.has(name) ? 137 : 0,
          ip: `10.10.0.${String(20 + i)}`,
          health: '',
          uptimeSeconds: s.stopped.has(name) || s.phase === 'paused' ? 0 : 185,
        }));
  return {
    held: s,
    state: async () => {
      await pretend(stepMs);
      return {
        phase: s.phase,
        ...(s.failure && { failure: s.failure }),
        ...(s.pauseReason && { pauseReason: s.pauseReason }),
        ...(s.runId && { runId: s.runId }),
        nodes: nodeStates(),
        links: isDeployed(s.phase) ? [...s.links] : [],
      };
    },
    build: async function* () {
      for (const l of BUILD_TAB.lines) {
        await pretend(stepMs);
        yield { ...l, time: logTime(new Date()) };
      }
    },
    deploy: async function* (_scenario, _revision, record, signal) {
      s.phase = 'starting';
      delete s.failure;
      delete s.runId;
      if (record) s.runId = '20261213T101455Z';
      s.events = [];
      // Read through a call: a Stop meanwhile changes the phase behind this loop's back.
      const stopped = () => signal.aborted || s.phase !== 'starting';
      yield say('deploying nodes');
      for (const n of nodes) {
        await pretend(stepMs);
        if (stopped()) {
          // The stream of a deploy that is stopped goes on to the end of the teardown
          while (isDeployed(s.phase)) await pretend(stepMs);
          yield* s.events.slice(-1);
          return;
        }
        yield say(`node ${n} started`);
      }
      s.phase = 'running';
    },
    destroy: async () => {
      s.phase = 'stopping';
      await pretend(stepMs);
      say('stopped');
      s.phase = 'stopped';
      s.stopped.clear();
      s.links = s.links.map(({ deployed }) => ({ deployed, current: deployed }));
    },
    events: async function* (_scenario, signal) {
      for (let i = 0; !signal.aborted;) {
        for (; i < s.events.length; i++) yield s.events[i] ?? line('info', '');
        if (!isDeployed(s.phase)) return;
        await pretend(stepMs);
      }
    },
    pause: async () => {
      await pretend(stepMs);
      s.phase = 'paused';
    },
    resume: async () => {
      await pretend(stepMs);
      s.phase = 'running';
    },
    readRunFile: (_scenario, _runId, path, offset) => sampleReader(path.split('/')[1] ?? '')(path, offset),
    check: async () => {
      await pretend(stepMs);
      return [...s.problems];
    },
    stopNode: async (_scenario, node) => {
      await pretend(stepMs);
      s.stopped.add(node);
    },
    restartNode: async (_scenario, node) => {
      await pretend(stepMs);
      s.stopped.delete(node);
    },
    resetNode: async (_scenario, node) => {
      await pretend(stepMs);
      s.stopped.delete(node);
    },
    conditionLink: async (_scenario, a, change) => {
      await pretend(stepMs);
      s.links = s.links.map((l) =>
        l.deployed.a.node === a.node && l.deployed.a.iface === a.iface
          ? { ...l, current: { ...l.current, ...change } }
          : l,
      );
    },
    readSignals: async () => {
      await pretend(stepMs);
      reads += 1;
      return SAMPLE_SIGNALS.map((x) => (x.writes > 0 ? { ...x, writes: x.writes + 10 * reads } : x));
    },
    listSnapshots: async (_scenario, node) => {
      await pretend(stepMs);
      return [...(s.snapshots.get(node) ?? [])];
    },
    takeSnapshot: async (_scenario, node, name) => {
      await pretend(stepMs);
      const kept = (s.snapshots.get(node) ?? []).filter((x) => x.name !== name);
      s.snapshots.set(node, [{ name, taken: new Date(), sizeBytes: 1_400_000_000 }, ...kept]);
    },
    restoreSnapshot: () => pretend(stepMs),
    metrics: async () => {
      await pretend(stepMs);
      return create(NodeMetricsSchema, {
        cpuPercent: 4.2,
        onlineCpus: 8,
        memBytes: 96n * 1024n * 1024n,
        memLimitBytes: 512n * 1024n * 1024n,
      });
    },
    logs: async function* (_scenario, node) {
      for (const l of sampleLogs(node)) {
        await pretend(stepMs);
        yield l;
      }
    },
    downloadLogs: () => pretend(stepMs),
  };
}
