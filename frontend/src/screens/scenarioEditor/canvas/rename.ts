import { namesOf, withInterfaces, withReferences } from '../../../api/references';
import type { TopologyNodeData } from '../topology/types';
import { alignRadios } from './linking';
import type { CanvasModel } from './model';

/** The model with a node renamed everywhere it is named: links, buses, other nodes' settings and flows. */
export function renameNode(model: CanvasModel, from: string, to: string): CanvasModel {
  if (from === to) return model;
  const names = namesOf(model.nodes, new Map([[from, to]]));
  const end = <T extends { node: string }>(e: T): T => (e.node === from ? { ...e, node: to } : e);
  return {
    ...model,
    nodes: model.nodes.map((n) => ({
      ...n,
      node: {
        ...n.node,
        name: n.node.name === from ? to : n.node.name,
        wire: withReferences(n.node.wire, names),
      },
    })),
    links: model.links.map((l) => ({ ...l, a: end(l.a), b: end(l.b) })),
    buses: model.buses.map((b) => ({ ...b, members: b.members.map(end) })),
    drawings: model.drawings.map((d) =>
      d.kind === 'flow'
        ? { ...d, from: 'node' in d.from ? end(d.from) : d.from, to: 'node' in d.to ? end(d.to) : d.to }
        : d,
    ),
  };
}

/**
 * The model with a node's data replaced (then renamed, when its name changed); its place stays, and
 * the radios linked to it follow its networks.
 */
export function saveNodeData(model: CanvasModel, name: string, next: TopologyNodeData): CanvasModel {
  const nodes = model.nodes.map((n) => {
    if (n.node.name !== name) return n;
    // The node's own rules follow its renamed interfaces.
    const wire = withInterfaces(next.wire, n.node.interfaces, next.interfaces);
    return { ...n, node: { ...next, name, wire } };
  });
  return alignRadios(renameNode({ ...model, nodes }, name, next.name), next.name);
}
