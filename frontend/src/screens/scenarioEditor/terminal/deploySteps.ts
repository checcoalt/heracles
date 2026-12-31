import { startedNode } from '../../../api/run';
import type { LogLine } from '../../../components';
import { NETWORKS_STEP, lineNode } from './logFilter';
import type { DeployStep } from './types';

/**
 * The steps of a deploy, from the backend's events: the networks, then the planned nodes and any
 * other a line names. Nodes start together, so one is waiting until its "node X started". An error
 * that names a node, or the network, is why that step failed. When the run failed because of one, the
 * backend stopped the nodes that had started, and started no other; else it is of an action on that
 * node, and the others go on.
 */
export function deriveSteps(
  lines: readonly LogLine[],
  opts: { nodes?: readonly string[]; busy: boolean; failed: boolean },
): DeployStep[] {
  const errors = lines.filter((l) => l.level === 'error');
  const step = (
    id: string,
    about: (l: LogLine) => boolean,
    reached: DeployStep['state'] | undefined,
  ): DeployStep => {
    const error = errors.find(about);
    if (error) return { id, state: 'failed', cause: error.message };
    if (reached) return { id, state: reached };
    return { id, state: 'waiting', ...(opts.failed && { notStarted: true }) };
  };

  const ready = lines.some((l) => /^network \S+ ready\b/.test(l.message));
  const creating = opts.busy && lines.length > 0;
  const started = new Set(lines.map(startedNode));
  const stopped = opts.failed && errors.length > 0;
  const named = lines.map(lineNode).filter((n) => n !== undefined);
  return [
    step(
      NETWORKS_STEP,
      (l) => lineNode(l) === undefined && /\bnetwork\b/i.test(l.message),
      ready ? 'done' : creating ? 'running' : undefined,
    ),
    ...[...new Set([...(opts.nodes ?? []), ...named])].map((node) =>
      step(node, (l) => lineNode(l) === node, !started.has(node) ? undefined : stopped ? 'stopped' : 'done'),
    ),
  ];
}
