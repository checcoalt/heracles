import { timestampDate } from '@bufbuild/protobuf/wkt';
import type { LogLevel, LogLine } from '../components';
import type { NodeRuntimeInfo } from '../screens/scenarioEditor/config/MoreTabs';
import type { Snapshot } from '../screens/scenarioEditor/dialogs/snapshots';
import type { Problem, RunPhase } from '../screens/scenarioEditor/types';
import {
  conditioningToWire,
  linkFromWire,
  type ConditionedLink,
  type Directions,
  type LiveLink,
} from './conditioning';
import { controlClient } from './client';
import { dockerIsDown } from './docker';
import { collect, drain, saveBlob } from './download';
import { ApiError, toApiError } from './errors';
import { logLines } from './logLines';
import { observedRunsApi } from './observedRuns';
import {
  EventLevel,
  Phase,
  ProblemSeverity,
  ProblemTargetKind,
  type Event,
  type NodeMetrics,
  type NodeStatus,
  type ScenarioProblem,
  type SnapshotInfo,
} from './generated/heracles/v1/control_pb';
import { compareNames } from '../format/names';

/** The phases of the wire by the words the interface uses; the unspecified one is never sent. */
export const PHASES: Readonly<Record<Phase, RunPhase>> = {
  [Phase.UNSPECIFIED]: 'stopped',
  [Phase.STARTING]: 'starting',
  [Phase.RUNNING]: 'running',
  [Phase.PAUSED]: 'paused',
  [Phase.STOPPING]: 'stopping',
  [Phase.STOPPED]: 'stopped',
  [Phase.FAILED]: 'failed',
};

/** The severities of the wire as the log views read them; the unspecified one is never sent. */
const LEVELS: Readonly<Record<EventLevel, LogLevel>> = {
  [EventLevel.UNSPECIFIED]: 'info',
  [EventLevel.INFO]: 'info',
  [EventLevel.WARN]: 'warn',
  [EventLevel.ERROR]: 'error',
};

/** Two or three digits of a time field. */
const pad = (n: number, width = 2) => String(n).padStart(width, '0');

/** "14:02:11.204", in local time, as the log views and the deploy steps read times. */
export function logTime(d: Date): string {
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`;
}

/** One event of a build, a run or the deploy log as a log record. */
export function lineFromEvent(e: Event): LogLine {
  return {
    time: e.time ? logTime(timestampDate(e.time)) : '',
    level: LEVELS[e.level],
    ...(e.component && { component: e.component }),
    message: e.message,
    attrs: Object.fromEntries(e.attrs.map((a) => [a.key, a.value])),
  };
}

/** The node a deploy line reports started ("node plc-1 started"); undefined for any other line. */
export function startedNode(line: LogLine): string | undefined {
  return /^node (\S+) started$/.exec(line.message)?.[1];
}

/**
 * The configuration tab of each backend section (tabLabel in config/nodeConfig.ts). A secret's tab
 * comes from its path (secretPlace); a bus has no tab: its problems open the dialog where it starts.
 */
const SECTIONS: Readonly<Record<string, string>> = {
  general: 'Overview',
  interfaces: 'Interfaces',
  signals: 'Signals',
  plant: 'Plant',
  protocols: 'Protocols',
  container: 'Container',
  actor: 'AI actor',
  dns: 'DNS',
  network: 'Network',
};

/**
 * The tab, and the interface card, that hold a secret of a node, from its path within the node
 * (schema.UnsetSecrets): "Interfaces[Name=wlan0].Radio.Security.Passphrase" is wlan0's card on
 * Interfaces, "Env[TOKEN#0]" is on Container. A path no tab edits gives none.
 */
export function secretPlace(field: string): { section?: string; iface?: string } {
  const iface = /^Interfaces\[Name=([^\]]+)\]/.exec(field)?.[1];
  if (iface !== undefined) return { section: 'Interfaces', iface };
  if (field.startsWith('NetworkDevice.')) return { section: 'Network' };
  if (field.startsWith('Env[')) return { section: 'Container' };
  if (field.startsWith('ModelProviders[')) return { section: 'AI actor' };
  if (field.startsWith('Protocols[')) return { section: 'Protocols' };
  return {};
}

/** One problem of a scenario as the Problems panel reads it. */
export function problemFromWire(p: ScenarioProblem): Problem {
  const place: { section?: string | undefined; iface?: string } =
    p.section === 'secrets' ? secretPlace(p.target?.field ?? '') : { section: SECTIONS[p.section] };
  return {
    code: p.code,
    target: { kind: p.target?.kind === ProblemTargetKind.BUS ? 'bus' : 'node', name: p.target?.name ?? '' },
    ...(place.section && { section: place.section }),
    ...(place.iface && { iface: place.iface }),
    problem: p.message,
    remedy: p.remedy,
    severity: p.severity === ProblemSeverity.WARNING ? 'warning' : 'error',
  };
}

/** One VM snapshot; the backend always gives its time, which the wire's type leaves optional. */
export function snapshotFromWire(s: SnapshotInfo): Snapshot {
  return {
    name: s.name,
    taken: s.taken ? timestampDate(s.taken) : new Date(0),
    sizeBytes: Number(s.sizeBytes),
  };
}

/** A node of a deployed scenario, as the backend's Status sees it. */
export interface NodeState {
  name: string;
  image: string;
  /** The container's lifecycle word ("running", "paused", "exited", "gone"), empty before the nodes are up. */
  state: string;
  exitCode: number;
  ip: string;
  health: string;
  /** How long the container has been running, 0 in any other state. */
  uptimeSeconds: number;
}

/** One node of a Status answer. */
export function nodeStateFromWire(n: NodeStatus): NodeState {
  return {
    name: n.name,
    image: n.image,
    state: n.state,
    exitCode: n.exitCode,
    ip: n.ip,
    health: n.health,
    uptimeSeconds: Number(n.uptimeSeconds),
  };
}

/** The scenario's run as the backend reports it: its phase, why it failed, and its nodes. */
export interface ScenarioRun {
  phase: RunPhase;
  /** Why the last run failed, while the phase is "failed". */
  failure?: string;
  /** Why the observer paused the scenario, while the phase is "paused". */
  pauseReason?: string;
  /** The run being recorded, while the scenario is deployed and recorded. */
  runId?: string;
  /** Empty unless the scenario is deployed. */
  nodes: NodeState[];
  /** Its wired links, as they were deployed and as they are now; empty before the nodes are up. */
  links: LiveLink[];
}

/** A signal of a deployed scenario as it is on the field bus. */
export interface LiveSignal {
  id: string;
  value: number;
  /** How many times it was written; 0 before the first. */
  writes: number;
  /** The node that writes it; empty when none does. */
  writer: string;
}

/** "Up 42s", "Up 3 min", "Up 2 h 05 min". */
export function uptime(seconds: number): string {
  if (seconds < 60) return `Up ${String(seconds)}s`;
  const min = Math.floor(seconds / 60);
  if (min < 60) return `Up ${String(min)} min`;
  return `Up ${String(Math.floor(min / 60))} h ${pad(min % 60)} min`;
}

/**
 * What the Runtime summary of a deployed node shows: the container's state, its address, image and
 * health, and its usage when sampled; the sample of a stopped node is empty.
 */
export function runtimeInfo(node: NodeState, metrics?: NodeMetrics): NodeRuntimeInfo {
  const word = node.state || 'starting';
  const state =
    word === 'exited'
      ? `Exited with code ${String(node.exitCode)}`
      : word.charAt(0).toUpperCase() + word.slice(1);
  const facts: (readonly [string, string])[] = [];
  if (node.ip) facts.push(['Address', node.ip]);
  if (node.image) facts.push(['Image', node.image]);
  if (node.health) facts.push(['Health', node.health]);
  return {
    state,
    ...(node.uptimeSeconds > 0 && { since: uptime(node.uptimeSeconds) }),
    facts,
    ...(metrics &&
      metrics.onlineCpus > 0 && {
        usage: {
          cpuPercent: metrics.cpuPercent,
          cores: metrics.onlineCpus,
          memoryBytes: Number(metrics.memBytes),
          memoryLimitBytes: Number(metrics.memLimitBytes),
        },
      }),
  };
}

/**
 * A failed run call as the editor tells it: Docker that does not answer gets its own sentence, so
 * it is not mistaken for a backend that is down; anything else keeps the backend's reason.
 */
export function runError(e: unknown): ApiError {
  if (dockerIsDown(e))
    return new ApiError(
      `Docker is not reachable: ${e.rawMessage} Start the Docker daemon, then try again.`,
      'unreachable',
    );
  return toApiError(e);
}

/** Runs a call and rethrows its failure as runError reads it. */
async function run<T>(op: () => Promise<T>): Promise<T> {
  try {
    return await op();
  } catch (e) {
    throw runError(e);
  }
}

/** The records of an event stream, as they arrive; the stream's own error is thrown as runError reads it. */
async function* lines(stream: AsyncIterable<Event>): AsyncGenerator<LogLine> {
  try {
    for await (const e of stream) yield lineFromEvent(e);
  } catch (e) {
    throw runError(e);
  }
}

/** The calls of the scenario editor's run and node operations, as useEditorRun and useNodeOps take them. */
export interface RunCalls {
  /** The scenario's phase, why it failed or was paused, and its run and nodes while deployed. */
  state: (scenario: string) => Promise<ScenarioRun>;
  /** Builds the images of the scenario as it is saved; the records stream in, and a failure throws. */
  build: (scenario: string, signal: AbortSignal) => AsyncIterable<LogLine>;
  /**
   * Deploys exactly `revision`; the records stream in until the scenario is up or was stopped, and
   * a failure throws once what had started is gone.
   */
  deploy: (
    scenario: string,
    revision: string,
    record: boolean,
    signal: AbortSignal,
  ) => AsyncIterable<LogLine>;
  /** Stops the scenario, or cancels its deploy, and waits; rejects when something was left on the host. */
  destroy: (scenario: string) => Promise<void>;
  /** The records of the deployed scenario from its deploy's first, then as they come, until it has stopped. */
  events: (scenario: string, signal: AbortSignal) => AsyncIterable<LogLine>;
  pause: (scenario: string) => Promise<void>;
  resume: (scenario: string) => Promise<void>;
  /** Every problem of the scenario, the errors first; it may deploy when none is an error. */
  check: (scenario: string) => Promise<Problem[]>;
  stopNode: (scenario: string, node: string) => Promise<void>;
  /**
   * Starts a node's container again, stopping it first when it runs: with the files it wrote, but for a
   * VM, whose disk starts again from its image.
   */
  restartNode: (scenario: string, node: string) => Promise<void>;
  /** Starts a node again from its image, without what it wrote. */
  resetNode: (scenario: string, node: string) => Promise<void>;
  /**
   * Puts these directions in force on the running link that starts at `a`, until Stop; one left out
   * stays as it is, an empty one is lifted.
   */
  conditionLink: (scenario: string, a: ConditionedLink['a'], change: Directions) => Promise<void>;
  /** Every signal of the deployed scenario, by id, all as they are at one instant. */
  readSignals: (scenario: string, signal?: AbortSignal) => Promise<LiveSignal[]>;
  listSnapshots: (scenario: string, node: string) => Promise<Snapshot[]>;
  takeSnapshot: (scenario: string, node: string, name: string) => Promise<void>;
  restoreSnapshot: (scenario: string, node: string, name: string) => Promise<void>;
  metrics: (scenario: string, node: string) => Promise<NodeMetrics>;
  /** Follows a node's container log from its last `tail` lines, until `signal` aborts it. */
  logs: (scenario: string, node: string, tail: number, signal: AbortSignal) => AsyncIterable<string>;
  /** Reads a file of a recorded run from its byte `offset` on. */
  readRunFile: (scenario: string, runId: string, path: string, offset: number) => Promise<Uint8Array>;
  /** Saves a node's log, all of it or its last `tail` lines, as `<node>.log`. */
  downloadLogs: (scenario: string, node: string, tail: number | undefined) => Promise<void>;
}

/** The backend's answers to RunCalls, over ControlService. */
export const runApi: RunCalls = {
  state: (scenario) =>
    run(async () => {
      const status = await controlClient.status({ scenarioId: scenario });
      return {
        phase: PHASES[status.phase],
        ...(status.failure && { failure: status.failure }),
        ...(status.pauseReason && { pauseReason: status.pauseReason }),
        ...(status.runId && { runId: status.runId }),
        nodes: status.nodes.map(nodeStateFromWire),
        links: status.links.flatMap((l) => {
          const [deployed] = l.deployed ? linkFromWire(l.deployed) : [];
          const [current] = l.current ? linkFromWire(l.current) : [];
          return deployed && current ? [{ deployed, current }] : [];
        }),
      };
    }),
  build: (scenario, signal) => lines(controlClient.build({ scenarioId: scenario }, { signal })),
  deploy: (scenario, revision, record, signal) =>
    lines(controlClient.deploy({ scenarioId: scenario, expectedRevision: revision, record }, { signal })),
  destroy: (scenario) => run(() => drain(controlClient.destroy({ scenarioId: scenario }))),
  events: (scenario, signal) => lines(controlClient.events({ scenarioId: scenario }, { signal })),
  pause: (scenario) =>
    run(async () => {
      await controlClient.pause({ scenarioId: scenario });
    }),
  resume: (scenario) =>
    run(async () => {
      await controlClient.resume({ scenarioId: scenario });
    }),
  check: (scenario) =>
    run(async () =>
      (await controlClient.checkScenario({ scenarioId: scenario })).problems.map(problemFromWire),
    ),
  stopNode: (scenario, node) =>
    run(async () => {
      await controlClient.stopNode({ scenarioId: scenario, node });
    }),
  restartNode: (scenario, node) =>
    run(async () => {
      await controlClient.restartNode({ scenarioId: scenario, node });
    }),
  resetNode: (scenario, node) =>
    run(async () => {
      await controlClient.resetNode({ scenarioId: scenario, node });
    }),
  conditionLink: (scenario, a, { aToB, bToA }) =>
    run(async () => {
      const [outbound, inbound] = [conditioningToWire(aToB), conditioningToWire(bToA)];
      await controlClient.conditionLink({
        scenarioId: scenario,
        node: a.node,
        iface: a.iface,
        ...(outbound && { outbound }),
        ...(inbound && { inbound }),
      });
    }),
  readSignals: (scenario, signal) =>
    run(async () => {
      const { signals } = await controlClient.readSignals({ scenarioId: scenario }, signal && { signal });
      return Object.entries(signals)
        .map(([id, s]) => ({ id, value: s.value, writes: Number(s.seq), writer: s.writer }))
        .sort((x, y) => compareNames(x.id, y.id));
    }),
  listSnapshots: (scenario, node) =>
    run(async () =>
      (await controlClient.listSnapshots({ scenarioId: scenario, node })).snapshots.map(snapshotFromWire),
    ),
  takeSnapshot: (scenario, node, name) =>
    run(async () => {
      await controlClient.snapshot({ scenarioId: scenario, node, name });
    }),
  restoreSnapshot: (scenario, node, name) =>
    run(async () => {
      await controlClient.restoreSnapshot({ scenarioId: scenario, node, name });
    }),
  metrics: (scenario, node) => run(() => controlClient.metrics({ scenarioId: scenario, node })),
  logs: async function* (scenario, node, tail, signal) {
    try {
      yield* logLines(controlClient.logs({ scenarioId: scenario, node, follow: true, tail }, { signal }));
    } catch (e) {
      throw runError(e);
    }
  },
  readRunFile: (scenario, runId, path, offset) =>
    observedRunsApi.readFrom({ scenarioId: scenario, runId }, path, offset),
  downloadLogs: (scenario, node, tail) =>
    run(async () => {
      const log = await collect(controlClient.logs({ scenarioId: scenario, node, tail: tail ?? 0 }));
      saveBlob(log, `${node}.log`);
    }),
};
