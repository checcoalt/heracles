import { isPort } from '../../../features/nodeTypes/nodeTypeForm';

/**
 * Where the browser opens a node's web interface: the host this page was opened from, at the node's
 * first published TCP port, given its `ports` as "hostPort:containerPort[/proto]"; undefined for a node without one.
 */
export function webAddress(ports: readonly string[]): string | undefined {
  const port = ports.find((p) => !p.endsWith('/udp'))?.split(':')[0];
  return isPort(port) ? `http://${window.location.hostname}:${port}` : undefined;
}
