import { count as counted } from '../../../format/plural';
import { inside } from '../drawings/drawGeometry';
import type { Box } from '../drawings/types';
import type { CanvasModel } from './model';

/** Something the canvas can select and focus: a node or a CAN bus by name, a drawing by id, with its world box. */
export interface Item {
  id: string;
  kind: 'node' | 'bus' | 'drawing';
  box: Box;
}

/** The selection: node names, bus names and drawing ids. */
export interface Selection {
  nodes: readonly string[];
  buses: readonly string[];
  drawings: readonly string[];
}

export const EMPTY: Selection = { nodes: [], buses: [], drawings: [] };

/** One item as a selection. */
export function only({ kind, id }: Pick<Item, 'id' | 'kind'>): Selection {
  return { ...EMPTY, [LIST[kind]]: [id] };
}

/** The selection without what is no longer in the content, as after an undo. */
export function present(sel: Selection, m: CanvasModel): Selection {
  return {
    nodes: sel.nodes.filter((name) => m.nodes.some((n) => n.node.name === name)),
    buses: sel.buses.filter((name) => m.buses.some((b) => b.name === name)),
    drawings: sel.drawings.filter((id) => m.drawings.some((d) => d.id === id)),
  };
}

/** Which list of a selection holds each kind. */
const LIST = { node: 'nodes', bus: 'buses', drawing: 'drawings' } as const;

/** Two items are in one reading row when their tops are closer than this, in world px. */
const ROW_TOLERANCE = 40;

/** The rectangle between two drag points, whichever corner they start from. */
export function rectBetween(a: readonly [number, number], b: readonly [number, number]): Box {
  return {
    x: Math.min(a[0], b[0]),
    y: Math.min(a[1], b[1]),
    width: Math.abs(b[0] - a[0]),
    height: Math.abs(b[1] - a[1]),
  };
}

/** What a selection box takes: the items wholly inside it. */
export function boxSelect(items: readonly Item[], rect: Box): Selection {
  const hit = items.filter((i) => inside(i.box, rect));
  const ids = (kind: Item['kind']) => hit.filter((i) => i.kind === kind).map((i) => i.id);
  return { nodes: ids('node'), buses: ids('bus'), drawings: ids('drawing') };
}

/** A box selection with Shift adds to the current one; with Ctrl it toggles what it takes. */
export function combine(current: Selection, taken: Selection, mode: 'replace' | 'add' | 'toggle'): Selection {
  if (mode === 'replace') return taken;
  const merge = (cur: readonly string[], got: readonly string[]) => {
    if (mode === 'add') return [...new Set([...cur, ...got])];
    const set = new Set(cur);
    for (const id of got) {
      if (set.has(id)) set.delete(id);
      else set.add(id);
    }
    return [...set];
  };
  return {
    nodes: merge(current.nodes, taken.nodes),
    buses: merge(current.buses, taken.buses),
    drawings: merge(current.drawings, taken.drawings),
  };
}

/** Whether an item is in the selection. */
export function isSelected(sel: Selection, item: Pick<Item, 'id' | 'kind'>): boolean {
  return sel[LIST[item.kind]].includes(item.id);
}

/** How many things are selected. */
export function count(sel: Selection): number {
  return sel.nodes.length + sel.buses.length + sel.drawings.length;
}

/** "4 nodes selected", "1 node and 2 drawings selected". */
export function selectionLabel(sel: Selection): string {
  const parts = [
    ...(sel.nodes.length > 0 ? [counted(sel.nodes.length, 'node')] : []),
    ...(sel.buses.length > 0 ? [counted(sel.buses.length, 'bus', 'buses')] : []),
    ...(sel.drawings.length > 0 ? [counted(sel.drawings.length, 'drawing')] : []),
  ];
  return `${parts.join(', ').replace(/, (?=[^,]*$)/, ' and ')} selected`;
}

/** What an edit of a selection is called in the undo history: "plc-1", "3 nodes", "2 drawings", "5 items". */
export function itemsWord(sel: Selection): string {
  const [name] = [...sel.nodes, ...sel.buses];
  const all = count(sel);
  if (all === 1 && name) return name;
  if (all === sel.nodes.length) return counted(all, 'node');
  return counted(all, all === sel.drawings.length ? 'drawing' : 'item');
}

/**
 * Items in reading order, as Page Down goes through them: rows from the top, an item joining a row when
 * its top is within ROW_TOLERANCE of the row's first, then left to right in each row.
 */
export function readingOrder<T extends { box: Box }>(items: readonly T[]): T[] {
  const byTop = [...items].sort((a, b) => a.box.y - b.box.y || a.box.x - b.box.x);
  const rows: T[][] = [];
  for (const item of byTop) {
    const row = rows.at(-1);
    const first = row?.[0];
    if (row && first && item.box.y - first.box.y <= ROW_TOLERANCE) row.push(item);
    else rows.push([item]);
  }
  return rows.flatMap((row) => row.sort((a, b) => a.box.x - b.box.x));
}

/** The center of a box. */
function center(b: Box): [number, number] {
  return [b.x + b.width / 2, b.y + b.height / 2];
}

/**
 * The nearest item that way from `from` (Alt and an arrow): its center lies within 45 degrees of
 * the direction; the closest by distance, with a penalty for drifting off the axis.
 */
export function nearestInDirection(
  from: Box,
  items: readonly Item[],
  dir: 'left' | 'right' | 'up' | 'down',
): Item | undefined {
  const [cx, cy] = center(from);
  let best: Item | undefined;
  let bestScore = Infinity;
  for (const item of items) {
    const [x, y] = center(item.box);
    const dx = x - cx;
    const dy = y - cy;
    const along = dir === 'left' ? -dx : dir === 'right' ? dx : dir === 'up' ? -dy : dy;
    const across = dir === 'left' || dir === 'right' ? Math.abs(dy) : Math.abs(dx);
    if (along <= 0 || across > along) continue;
    const score = along + across * 2;
    if (score < bestScore) {
      bestScore = score;
      best = item;
    }
  }
  return best;
}
