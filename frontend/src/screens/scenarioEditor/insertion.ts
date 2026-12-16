import { GRID } from './topology/geometry';

/** A point on the canvas, in canvas px. */
export interface Point {
  x: number;
  y: number;
}

/** The size of a node box, in px. */
export interface Size {
  width: number;
  height: number;
}

/** A node box on the canvas: its top-left corner and its size. */
export type Rect = Point & Size;

/** The rings searched around the wanted place before giving up and going below everything. */
const MAX_RINGS = 200;

/**
 * The name of a new node of a type: the type id and the first free number from 1, so the first
 * OpenPLC is "openplc-1" and a gap left by a deleted node is filled again.
 */
export function nextNodeName(typeId: string, existing: Iterable<string>): string {
  const taken = new Set(existing);
  let n = 1;
  while (taken.has(`${typeId}-${String(n)}`)) n++;
  return `${typeId}-${String(n)}`;
}

/** Snaps a point to the nearest grid multiple on both axes. */
export function snapToGrid(p: Point, grid = GRID): Point {
  // Adding 0 turns -0 into 0, so positions compare and print plainly.
  return { x: Math.round(p.x / grid) * grid + 0, y: Math.round(p.y / grid) * grid + 0 };
}

/** Whether a box at `p` comes closer than `gap` to `r`; boxes that only touch the gap are fine. */
function collides(p: Point, size: Size, r: Rect, gap: number): boolean {
  return (
    p.x < r.x + r.width + gap &&
    r.x < p.x + size.width + gap &&
    p.y < r.y + r.height + gap &&
    r.y < p.y + size.height + gap
  );
}

/** The grid offsets, in steps, at Chebyshev distance `r` from the center: one square ring. */
function ring(r: number): [number, number][] {
  if (r === 0) return [[0, 0]];
  const out: [number, number][] = [];
  for (let i = -r; i <= r; i++) {
    out.push([i, -r], [i, r]);
  }
  for (let j = -r + 1; j <= r - 1; j++) {
    out.push([-r, j], [r, j]);
  }
  return out;
}

/**
 * The free place on the grid nearest to `desired` for a box of `size`, keeping at least `gap`
 * px from every occupied box so pins and labels do not touch. It searches square rings of grid
 * steps outward and keeps the candidate nearest in straight-line distance, so a ring's corner
 * never wins over a closer edge of the next ring.
 */
export function nearestFreeSlot(
  desired: Point,
  occupied: readonly Rect[],
  size: Size,
  grid = GRID,
  gap = grid,
): Point {
  const start = snapToGrid(desired, grid);
  const free = (p: Point) => occupied.every((r) => !collides(p, size, r, gap));
  let best: Point | undefined;
  let bestDist = Infinity;
  for (let r = 0; r <= MAX_RINGS; r++) {
    // No point of this ring or beyond can be nearer than what is already found.
    if (best && r * grid > bestDist) break;
    for (const [i, j] of ring(r)) {
      const p = { x: start.x + i * grid, y: start.y + j * grid };
      const d = Math.hypot(p.x - start.x, p.y - start.y);
      if (d < bestDist && free(p)) {
        best = p;
        bestDist = d;
      }
    }
  }
  if (best) return best;
  // A canvas packed beyond the search: one row below the lowest box.
  const bottom = Math.max(...occupied.map((r) => r.y + r.height));
  return { x: start.x, y: Math.ceil((bottom + gap) / grid) * grid };
}
