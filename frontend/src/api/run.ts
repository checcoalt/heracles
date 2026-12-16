import { timestampDate } from '@bufbuild/protobuf/wkt';
import type { LogLevel, LogLine } from '../components';
import type { NodeRuntimeInfo } from '../screens/scenarioEditor/config/MoreTabs';
import type { Snapshot } from '../screens/scenarioEditor/dialogs/snapshots';
import type { Problem, RunPhase } from '../screens/scenarioEditor/types';
import { controlClient } from './client';
import { dockerIsDown } from './docker';
import { saveBlob } from './download';
import { ApiError, toApiError } from './errors';
import {
  EventKind,
  EventLevel,
  ProblemTargetKind,
  type Event,
  type NodeMetrics,
  type NodeStatus,
  type ScenarioProblem,
  type SnapshotInfo,
} from './generated/heracles/v1/control_pb';

const PHASES: readonly RunPhase[] = [
  'starting',
  'running',
  'pausing',
  'paused',
  'stopping',
  'stopped',
  'failed',
];

/** A phase word of the wire; one this client does not know reads as stopped, so Deploy is offered. */
export function phaseFromWire(phase: string): RunPhase {
  return PHASES.find((p) => p === phase) ?? 'stopped';
}

const LEVELS: Partial<Record<EventLevel, LogLevel>> = {
  [EventLevel.TRACE]: 'trace',
  [EventLevel.DEBUG]: 'debug',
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

/**
 * One event of a build, deploy or teardown stream as a log record. An event no log record produced
 * has no level: its kind gives the severity instead (docs/modules/backend/orchestration/events.md).
 */
export function lineFromEvent(e: Event): LogLine {
  const level =
    LEVELS[e.level] ??
    (e.kind === EventKind.ERROR ? 'error' : e.kind === EventKind.WARNING ? 'warn' : 'info');
  return {
    time: e.time ? logTime(timestampDate(e.time)) : '',
    level,
    ...(e.component && { component: e.component }),
    message: e.message,
    attrs: Object.fromEntries(e.attrs.map((a) => [a.key, a.value])),
  };
}

/** The node a deploy line reports started ("node plc-1 started"); undefined for any other line. */
export function startedNode(line: LogLine): string | undefined {
  return /^node (\S+) started$/.exec(line.message)?.[1];
}

const TARGETS: Partial<Record<ProblemTargetKind, Problem['target']['kind']>> = {
  [ProblemTargetKind.NODE]: 'node',
  [ProblemTargetKind.BUS]: 'bus',
  [ProblemTargetKind.IMAGE]: 'image',
  [ProblemTargetKind.SCENARIO]: 'scenario',
};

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

/** One deploy-blocking problem as the Problems panel reads it. */
export function problemFromWire(p: ScenarioProblem): Problem {
  const place: { section?: string | undefined; iface?: string } =
    p.section === 'secrets' ? secretPlace(p.target?.field ?? '') : { section: SECTIONS[p.section] };
  return {
    code: p.code,
    target: { kind: (p.target && TARGETS[p.target.kind]) ?? 'scenario', name: p.target?.name ?? '' },
    ...(place.section && { section: place.section }),
    ...(place.iface && { iface: place.iface }),
    problem: p.message,
    remedy: p.remedy,
  };
}

/** One VM snapshot; one QEMU gave no time for sorts as the oldest. */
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
  /** The container's lifecycle word ("running", "exited", "gone"), empty before the nodes are up. */
  state: string;
  exitCode: number;
  ip: string;
  health: string;
}

/** One node of a Status answer. */
export function nodeStateFromWire(n: NodeStatus): NodeState {
  return { name: n.name, image: n.image, state: n.state, exitCode: n.exitCode, ip: n.ip, health: n.health };
}

/** The scenario's run as the backend reports it: its phase, why it failed, and its nodes. */
export interface ScenarioRun {
  phase: RunPhase;
  /** Why the last deploy failed, while the phase is "failed". */
  failure?: string;
  /** Empty unless the scenario is deployed. */
  nodes: NodeState[];
}

/** "Up 42s", "Up 3 min", "Up 2 h 05 min". */
export function uptime(seconds: number): string {
  if (seconds < 60) return `Up ${String(seconds)}s`;
  const min = Math.floor(seconds / 60);
  if (min < 60) return `Up ${String(min)} min`;
  return `Up ${String(Math.floor(min / 60))} h ${pad(min % 60)} min`;
}

const MIB = 1024 * 1024;

/**
 * What the Runtime summary of a deployed node shows: the container's state, its address, image and
 * health, and its usage when sampled. A scenario that is paused shows its nodes paused, whatever
 * the container reports.
 */
export function runtimeInfo(node: NodeState, paused: boolean, metrics?: NodeMetrics): NodeRuntimeInfo {
  const word = paused ? 'paused' : node.state || 'starting';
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
    ...(metrics && metrics.uptimeSeconds > 0n && !paused && { since: uptime(Number(metrics.uptimeSeconds)) }),
    facts,
    ...(metrics && {
      cpuPercent: metrics.cpuPercent,
      memoryMib: Number(metrics.memBytes) / MIB,
      ...(metrics.memLimitBytes > 0n && { memoryLimitMib: Number(metrics.memLimitBytes) / MIB }),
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
  /** The scenario's phase, its failure, and its nodes while deployed. */
  state: (scenario: string) => Promise<ScenarioRun>;
  /** Builds the images; the records stream in, and Docker down or a conflict throw as ConnectError. */
  build: (scenario: string, revision: string, signal: AbortSignal) => AsyncIterable<LogLine>;
  /** Deploys exactly `revision`; the records stream in until the scenario is up or failed. */
  deploy: (
    scenario: string,
    revision: string,
    record: boolean,
    signal: AbortSignal,
  ) => AsyncIterable<LogLine>;
  /** Stops the scenario, or cancels its deploy; the teardown records stream in. */
  destroy: (scenario: string) => AsyncIterable<LogLine>;
  pause: (scenario: string) => Promise<void>;
  resume: (scenario: string) => Promise<void>;
  /** Every problem that blocks a deploy; empty when it may deploy. */
  check: (scenario: string) => Promise<Problem[]>;
  stopNode: (scenario: string, node: string) => Promise<void>;
  /** Starts a stopped node again: RestartNode restarts its container. */
  startNode: (scenario: string, node: string) => Promise<void>;
  listSnapshots: (scenario: string, node: string) => Promise<Snapshot[]>;
  takeSnapshot: (scenario: string, node: string, name: string) => Promise<void>;
  restoreSnapshot: (scenario: string, node: string, name: string) => Promise<void>;
  metrics: (scenario: string, node: string) => Promise<NodeMetrics>;
  /** A node's container log lines; `follow` keeps the stream open until `signal` aborts it. */
  logs: (scenario: string, node: string, follow: boolean, signal: AbortSignal) => AsyncIterable<string>;
  /** Saves a node's log, all of it or its last `tail` lines, as `<node>.log`. */
  downloadLogs: (scenario: string, node: string, tail: number | undefined) => Promise<void>;
}

/** The backend's answers to RunCalls, over ControlService. */
export const runApi: RunCalls = {
  state: (scenario) =>
    run(async () => {
      const status = await controlClient.status({ scenarioId: scenario });
      if (status.phase !== '')
        return { phase: phaseFromWire(status.phase), nodes: status.nodes.map(nodeStateFromWire) };
      // No session: the list remembers a failed deploy and why, which Status never reports.
      const summary = (await controlClient.list({})).summaries.find((s) => s.id === scenario);
      return {
        phase: phaseFromWire(summary?.phase ?? 'stopped'),
        ...(summary?.failure && { failure: summary.failure }),
        nodes: [],
      };
    }),
  build: (scenario, revision, signal) =>
    lines(controlClient.build({ scenarioId: scenario, expectedRevision: revision }, { signal })),
  deploy: (scenario, revision, record, signal) =>
    lines(controlClient.deploy({ scenarioId: scenario, expectedRevision: revision, record }, { signal })),
  destroy: (scenario) => lines(controlClient.destroy({ scenarioId: scenario })),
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
  startNode: (scenario, node) =>
    run(async () => {
      await controlClient.restartNode({ scenarioId: scenario, node });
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
  logs: async function* (scenario, node, follow, signal) {
    try {
      for await (const l of controlClient.logs({ scenarioId: scenario, node, follow }, { signal }))
        yield l.text;
    } catch (e) {
      throw runError(e);
    }
  },
  downloadLogs: (scenario, node, tail) =>
    run(async () => {
      const text: string[] = [];
      for await (const l of controlClient.logs({ scenarioId: scenario, node, tail: tail ?? 0 }))
        text.push(l.text);
      saveBlob(new Blob([text.map((t) => `${t}\n`).join('')], { type: 'text/plain' }), `${node}.log`);
    }),
};
