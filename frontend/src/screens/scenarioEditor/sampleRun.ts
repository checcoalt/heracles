import type { LogLine } from '../../components';
import { pretend } from '../../api/pretend';
import { logTime, type NodeState, type RunCalls } from '../../api/run';
import { create } from '@bufbuild/protobuf';
import { NodeMetricsSchema } from '../../api/generated/heracles/v1/control_pb';
import type { Snapshot } from './dialogs/snapshots';
import { BUILD_TAB, SAMPLE_DEPLOY_NODES, sampleLogs } from './terminal/sampleTerminal';
import type { Problem, RunPhase } from './types';

/** A record of the stand-in, stamped now, in the words the backend's deploy uses. */
function line(level: LogLine['level'], message: string, attrs: Record<string, string> = {}): LogLine {
  return { time: logTime(new Date()), level, component: 'orchestration', message, attrs };
}

/** What the stand-in backend holds, for a test to read or set. */
export interface SampleRunState {
  phase: RunPhase;
  failure?: string;
  /** Nodes stopped one by one. */
  stopped: Set<string>;
  snapshots: Map<string, Snapshot[]>;
  problems: Problem[];
}

/**
 * An in-memory stand-in for the backend's run calls, for stories and tests: Deploy starts the
 * sample nodes one by one, Stop tears them down, Pause and Resume flip the phase, nodes stop and
 * start, VM snapshots are kept, and logs are the sample lines. `stepMs` paces every step.
 */
export function sampleRunCalls(
  stepMs = 0,
  nodes: readonly string[] = SAMPLE_DEPLOY_NODES,
): RunCalls & { held: SampleRunState } {
  const s: SampleRunState = { phase: 'stopped', stopped: new Set(), snapshots: new Map(), problems: [] };
  /** The nodes as Status reports them. */
  const nodeStates = (): NodeState[] =>
    s.phase === 'stopped' || s.phase === 'failed'
      ? []
      : nodes.map((name, i) => ({
          name,
          image: 'node-runner:3.14',
          state: s.stopped.has(name) ? 'exited' : 'running',
          exitCode: s.stopped.has(name) ? 137 : 0,
          ip: `10.10.0.${String(20 + i)}`,
          health: '',
        }));
  return {
    held: s,
    state: async () => {
      await pretend(stepMs);
      return { phase: s.phase, ...(s.failure && { failure: s.failure }), nodes: nodeStates() };
    },
    build: async function* () {
      for (const l of BUILD_TAB.lines) {
        await pretend(stepMs);
        yield { ...l, time: logTime(new Date()) };
      }
    },
    deploy: async function* (_scenario, _revision, _record, signal) {
      s.phase = 'starting';
      delete s.failure;
      // Read through a call: a Stop meanwhile changes the phase behind this loop's back.
      const stopped = () => signal.aborted || s.phase !== 'starting';
      yield line('info', 'deploying nodes');
      for (const n of nodes) {
        await pretend(stepMs);
        if (stopped()) return;
        yield line('info', `node ${n} started`);
      }
      s.phase = 'running';
    },
    destroy: async function* () {
      s.phase = 'stopping';
      await pretend(stepMs);
      yield line('info', 'scenario destroyed');
      s.phase = 'stopped';
      s.stopped.clear();
    },
    pause: async () => {
      await pretend(stepMs);
      s.phase = 'paused';
    },
    resume: async () => {
      await pretend(stepMs);
      s.phase = 'running';
    },
    check: async () => {
      await pretend(stepMs);
      return [...s.problems];
    },
    stopNode: async (_scenario, node) => {
      await pretend(stepMs);
      s.stopped.add(node);
    },
    startNode: async (_scenario, node) => {
      await pretend(stepMs);
      s.stopped.delete(node);
    },
    listSnapshots: async (_scenario, node) => {
      await pretend(stepMs);
      return [...(s.snapshots.get(node) ?? [])];
    },
    takeSnapshot: async (_scenario, node, name) => {
      await pretend(stepMs);
      const kept = (s.snapshots.get(node) ?? []).filter((x) => x.name !== name);
      s.snapshots.set(node, [...kept, { name, taken: new Date(), sizeBytes: 1_400_000_000 }]);
    },
    restoreSnapshot: () => pretend(stepMs),
    metrics: async (_scenario, node) => {
      await pretend(stepMs);
      return create(NodeMetricsSchema, {
        node,
        cpuPercent: 4.2,
        memBytes: 96n * 1024n * 1024n,
        memLimitBytes: 512n * 1024n * 1024n,
        uptimeSeconds: 185n,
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
