import type { LogLine } from '../../../components';
import { NETWORKS_STEP, lineNode } from './logFilter';
import type { DeployStep } from './types';

/** Milliseconds since midnight of a "14:02:11.204" time; undefined when it does not parse. */
export function timeMs(time: string): number | undefined {
  const m = /^(\d{1,2}):(\d{2}):(\d{2})(?:\.(\d{1,3}))?$/.exec(time);
  if (!m) return undefined;
  const [, h, min, s, frac = '0'] = m;
  return ((Number(h) * 60 + Number(min)) * 60 + Number(s)) * 1000 + Number(frac.padEnd(3, '0'));
}

/** "0.6s", "12.4s", "1m 05s". */
export function formatElapsed(ms: number): string {
  if (ms < 60_000) return `${(Math.max(ms, 0) / 1000).toFixed(1)}s`;
  const s = Math.round(ms / 1000);
  return `${String(Math.floor(s / 60))}m ${String(s % 60).padStart(2, '0')}s`;
}

/** The time between two log times, formatted; undefined when either does not parse. */
function took(from: string | undefined, to: string): string | undefined {
  const a = from === undefined ? undefined : timeMs(from);
  const b = timeMs(to);
  return a === undefined || b === undefined ? undefined : formatElapsed(b - a);
}

const STARTED = /\bstarted$/i;
const NETWORK_DONE = /network(s)? (created|ready)/i;

/**
 * The steps of a deploy, from its events: "networks" first, then each node in the order its lines
 * appear (a `node` attribute), then the planned nodes not reached yet. A node is done at "node
 * started" and failed at its first error, whose `err` attribute is the cause. Once the deploy ends,
 * a node still starting was stopped, and after a rollback the started ones were stopped too.
 */
export function deriveSteps(
  lines: readonly LogLine[],
  opts: { nodes?: readonly string[]; busy: boolean; failed: boolean },
): DeployStep[] {
  const first = lines[0]?.time;
  const rolledBack = lines.some((l) => /rollback/i.test(l.message));

  const netDone = lines.find((l) => lineNode(l) === undefined && NETWORK_DONE.test(l.message));
  const netError = lines.find(
    (l) => lineNode(l) === undefined && l.level === 'error' && /network/i.test(l.message),
  );
  const networks: DeployStep = { id: NETWORKS_STEP, state: 'waiting' };
  if (netError) {
    networks.state = 'failed';
    networks.cause = netError.attrs?.err ?? netError.message;
  } else if (netDone) {
    networks.state = 'done';
    const t = took(first, netDone.time);
    if (t) networks.took = t;
  } else if (opts.busy && lines.length > 0) networks.state = 'running';

  const order: string[] = [];
  const byNode = new Map<string, LogLine[]>();
  for (const l of lines) {
    const node = lineNode(l);
    if (node === undefined) continue;
    let own = byNode.get(node);
    if (!own) {
      own = [];
      byNode.set(node, own);
      order.push(node);
    }
    own.push(l);
  }
  for (const n of opts.nodes ?? []) if (!byNode.has(n)) order.push(n);

  const steps = order.map((node): DeployStep => {
    const own = byNode.get(node);
    const step: DeployStep = { id: node, node, state: 'waiting' };
    if (!own) {
      if (opts.failed) step.notStarted = true;
      return step;
    }
    const start = own[0]?.time;
    const error = own.find((l) => l.level === 'error');
    const done = own.find((l) => STARTED.test(l.message));
    if (error) {
      step.state = 'failed';
      step.cause = error.attrs?.err ?? error.message;
      const t = took(start, error.time);
      if (t) step.took = t;
    } else if (done) {
      step.state = opts.failed && rolledBack ? 'stopped' : 'done';
      const t = took(start, done.time);
      if (t) step.took = t;
    } else step.state = opts.busy ? 'running' : 'stopped';
    return step;
  });
  return [networks, ...steps];
}
