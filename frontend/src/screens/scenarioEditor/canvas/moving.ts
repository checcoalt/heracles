import { boxOf, carriedBy, moveDrawings } from '../drawings/drawGeometry';
import type { NodeBox } from '../drawings/types';
import type { CanvasModel } from './model';
import type { Selection } from './selection';

/**
 * What moves with a selection: what it holds, but the drawings locked in place, and what lies wholly
 * inside each of its areas. `boxes` are the nodes and buses as drawn.
 */
export function movedWith(
  { drawings, buses }: CanvasModel,
  sel: Selection,
  boxes: readonly NodeBox[],
): Selection {
  const own = drawings.filter((d) => sel.drawings.includes(d.id) && !d.locked);
  const carried = own.flatMap((d) => (d.kind === 'area' ? [carriedBy(d, drawings, boxes)] : []));
  const isBus = (name: string) => buses.some((b) => b.name === name);
  const names = carried.flatMap((c) => c.nodes);
  return {
    nodes: [...new Set([...sel.nodes, ...names.filter((n) => !isBus(n))])],
    buses: [...new Set([...sel.buses, ...names.filter(isBus)])],
    drawings: [...new Set([...own.map((d) => d.id), ...carried.flatMap((c) => c.drawings)])],
  };
}

/** The model with these nodes, buses and drawings moved by (dx, dy). */
export function moveBy(m: CanvasModel, what: Selection, dx: number, dy: number): CanvasModel {
  return {
    ...m,
    nodes: m.nodes.map((n) => (what.nodes.includes(n.node.name) ? { ...n, x: n.x + dx, y: n.y + dy } : n)),
    buses: m.buses.map((b) => (what.buses.includes(b.name) ? { ...b, x: b.x + dx, y: b.y + dy } : b)),
    drawings: moveDrawings(m.drawings, what, dx, dy),
  };
}

/** The top-left corners of these nodes and drawings; an attached flow, which follows its nodes, has none. */
export function cornersOf({ nodes, drawings }: Pick<CanvasModel, 'nodes' | 'drawings'>): [number, number][] {
  return [
    ...nodes.map((n): [number, number] => [n.x, n.y]),
    ...drawings.flatMap((d): [number, number][] => {
      const b = boxOf(d, []);
      return b ? [[b.x, b.y]] : [];
    }),
  ];
}
