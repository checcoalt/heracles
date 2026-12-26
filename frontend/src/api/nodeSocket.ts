/** The WebSockets of a node (backend/api/socket.go): its shell, or the screen of a vm. */
export type NodeSocketKind = 'shell' | 'display';

/** The close codes of a node socket: its session ended by itself, or may open later. */
export const SESSION_ENDED = 1000;
export const TRY_AGAIN_LATER = 1013;

/** The address of a node's WebSocket, on the page's own origin. */
export function nodeSocketUrl(origin: string, scenario: string, node: string, kind: NodeSocketKind): string {
  const url = new URL(
    `/ws/scenarios/${encodeURIComponent(scenario)}/nodes/${encodeURIComponent(node)}/${kind}`,
    origin,
  );
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  return url.toString();
}
