import type { Status } from '../../../components';
import type { TopologyNodeData } from './types';

/** Whether a node's container runs, neither stopped nor frozen, so that what is in it answers. */
export function isLive(status: Status | undefined): boolean {
  return status === 'running' || status === 'degraded';
}

/** Whether a node's display opens now: a vm that runs and has a graphical one. */
export function displayOpens(node: TopologyNodeData, status: Status | undefined): boolean {
  return isLive(status) && node.wire.runtime === 'vm' && node.wire.vm?.display === 'graphical';
}
