import type { TopologyNodeData } from '../topology/types';
import { alignRadios } from './linking';
import { mapPeers } from './links';
import type { CanvasModel } from './model';

/** The model with a node renamed everywhere it is named: links, signal peers and flows. */
export function renameNode(model: CanvasModel, from: string, to: string): CanvasModel {
  if (from === to) return model;
  const end = <T extends { node: string }>(e: T): T => (e.node === from ? { ...e, node: to } : e);
  return {
    ...model,
    nodes: model.nodes.map((n) => ({
      ...n,
      node: {
        ...mapPeers(n.node, (p) => (p === from ? to : p)),
        name: n.node.name === from ? to : n.node.name,
      },
    })),
    links: model.links.map((l) => ({ ...l, a: end(l.a), b: end(l.b) })),
    drawings: model.drawings.map((d) =>
      d.kind === 'flow'
        ? { ...d, from: 'node' in d.from ? end(d.from) : d.from, to: 'node' in d.to ? end(d.to) : d.to }
        : d,
    ),
  };
}

/**
 * The model with a node's data replaced (renamed first when its name changed); its place stays, and
 * the radios linked to it follow its networks.
 */
export function saveNodeData(model: CanvasModel, name: string, next: TopologyNodeData): CanvasModel {
  const renamed = renameNode(model, name, next.name);
  const nodes = renamed.nodes.map((n) => (n.node.name === next.name ? { ...n, node: next } : n));
  return alignRadios({ ...renamed, nodes }, next.name);
}
