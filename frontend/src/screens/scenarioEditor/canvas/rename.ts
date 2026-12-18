import type { TopologyNodeData } from '../topology/types';
import { syncTaps } from './links';
import type { CanvasModel } from './model';

/** "sw-1 eth2" with the node part renamed when it is `from`. */
function peer(ref: string | undefined, from: string, to: string): string | undefined {
  if (!ref) return ref;
  const [node, iface] = ref.split(' ');
  return node === from && iface ? `${to} ${iface}` : ref;
}

/** The model with a node renamed everywhere it is named: links, peers, bus taps and flows. */
export function renameNode(model: CanvasModel, from: string, to: string): CanvasModel {
  if (from === to) return model;
  const end = <T extends { node: string }>(e: T): T => (e.node === from ? { ...e, node: to } : e);
  return {
    ...model,
    nodes: model.nodes.map((n) => ({
      ...n,
      node: {
        ...n.node,
        name: n.node.name === from ? to : n.node.name,
        interfaces: n.node.interfaces.map((i) => {
          const linkedTo = peer(i.linkedTo, from, to);
          return linkedTo === i.linkedTo ? i : { ...i, ...(linkedTo ? { linkedTo } : {}) };
        }),
      },
    })),
    links: model.links.map((l) => ({ ...l, a: end(l.a), b: end(l.b) })),
    buses: model.buses.map((b) => ({ ...b, taps: b.taps.map(end) })),
    drawings: model.drawings.map((d) =>
      d.kind === 'flow'
        ? { ...d, from: 'node' in d.from ? end(d.from) : d.from, to: 'node' in d.to ? end(d.to) : d.to }
        : d,
    ),
  };
}

/**
 * The model with a node's data replaced (renamed first when its name changed); its place stays, and
 * the buses' taps follow the buses its CAN interfaces name.
 */
export function saveNodeData(model: CanvasModel, name: string, next: TopologyNodeData): CanvasModel {
  const renamed = renameNode(model, name, next.name);
  return syncTaps(
    { ...renamed, nodes: renamed.nodes.map((n) => (n.node.name === next.name ? { ...n, node: next } : n)) },
    next.name,
  );
}
