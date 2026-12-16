import { snap } from '../drawings/drawGeometry';
import type { Box } from '../drawings/types';

export type AlignHow = 'left' | 'center' | 'right' | 'top' | 'middle' | 'bottom';
export type Axis = 'horizontal' | 'vertical';

/** A box to move, by id. */
export interface Placed {
  id: string;
  box: Box;
}

/**
 * New top-left corners that align the boxes on one edge or center of the group: left and top on the
 * smallest, right and bottom on the largest, center and middle on the group's center, on the grid.
 */
export function align(items: readonly Placed[], how: AlignHow): Map<string, [number, number]> {
  const out = new Map<string, [number, number]>();
  if (items.length < 2) return out;
  const lefts = items.map((i) => i.box.x);
  const rights = items.map((i) => i.box.x + i.box.width);
  const tops = items.map((i) => i.box.y);
  const bottoms = items.map((i) => i.box.y + i.box.height);
  const minX = Math.min(...lefts);
  const maxX = Math.max(...rights);
  const minY = Math.min(...tops);
  const maxY = Math.max(...bottoms);
  for (const { id, box } of items) {
    let { x, y } = box;
    if (how === 'left') x = minX;
    else if (how === 'right') x = maxX - box.width;
    else if (how === 'center') x = snap((minX + maxX) / 2 - box.width / 2);
    else if (how === 'top') y = minY;
    else if (how === 'bottom') y = maxY - box.height;
    else y = snap((minY + maxY) / 2 - box.height / 2);
    out.set(id, [x, y]);
  }
  return out;
}

/**
 * New top-left corners that space three or more boxes evenly along an axis: the first and the last
 * stay, the others take equal gaps between them, on the grid.
 */
export function distribute(items: readonly Placed[], axis: Axis): Map<string, [number, number]> {
  const out = new Map<string, [number, number]>();
  if (items.length < 3) return out;
  const horizontal = axis === 'horizontal';
  const pos = (b: Box) => (horizontal ? b.x : b.y);
  const len = (b: Box) => (horizontal ? b.width : b.height);
  const sorted = [...items].sort((a, b) => pos(a.box) - pos(b.box));
  const first = sorted[0];
  const last = sorted.at(-1);
  if (!first || !last) return out;
  const span = pos(last.box) + len(last.box) - pos(first.box);
  const used = sorted.reduce((sum, i) => sum + len(i.box), 0);
  const gap = (span - used) / (sorted.length - 1);
  let at = pos(first.box);
  for (const { id, box } of sorted) {
    const p = snap(at);
    out.set(id, horizontal ? [p, box.y] : [box.x, p]);
    at += len(box) + gap;
  }
  return out;
}
