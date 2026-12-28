import { GRID, snap } from '../topology/geometry';
import type { Box, Drawing, DrawingKind, DrawTool, FlowDrawing, FlowEnd, NodeBox, Side } from './types';

export type Point = readonly [number, number];

/** The band a drawing paints in, relative to the topology: under the links, over them, or on top. */
export type Band = 'under' | 'flows' | 'over';

/**
 * The fixed layers, bottom to top: images, areas, boundaries, (links), flows, (nodes), notes and
 * labels. A drawing never covers a node; reordering only moves a drawing among its own kind.
 */
export const LAYER: Record<DrawingKind, number> = {
  image: 0,
  area: 1,
  boundary: 2,
  flow: 4,
  note: 6,
  label: 6,
};

/** Where each kind paints. */
export const BAND: Record<DrawingKind, Band> = {
  image: 'under',
  area: 'under',
  boundary: 'under',
  flow: 'flows',
  note: 'over',
  label: 'over',
};

/** The smallest box a resize leaves: two grid steps a side. */
export const MIN_SIZE = GRID * 2;

/** How close, in px, an edge or a center must come to another before it snaps to it. */
export const ALIGN_TOLERANCE = 6;

/** The size a tool places on a click. */
export const DEFAULT_SIZE: Record<DrawTool, { width: number; height: number }> = {
  area: { width: 320, height: 200 },
  boundary: { width: 320, height: 0 },
  flow: { width: 160, height: 0 },
  note: { width: 200, height: 100 },
  label: { width: 120, height: 40 },
  image: { width: 240, height: 160 },
};

/** How many other areas wholly contain an area: a nested area paints over its container. */
function depth(d: Drawing, drawings: readonly Drawing[]): number {
  if (d.kind !== 'area') return 0;
  return drawings.filter((o) => o !== d && o.kind === 'area' && inside(d, o)).length;
}

/**
 * The drawings in paint order: by layer, a nested area over the areas around it, otherwise in
 * the order given (which Bring forward and Send back change).
 */
export function paintOrder(drawings: readonly Drawing[]): Drawing[] {
  return drawings
    .map((d, i) => ({ d, i, depth: depth(d, drawings) }))
    .sort((a, b) => LAYER[a.d.kind] - LAYER[b.d.kind] || a.depth - b.depth || a.i - b.i)
    .map(({ d }) => d);
}

/**
 * The drawings with `id` swapped with the next (`step` 1) or previous (`step` -1) drawing of its
 * own kind; unchanged when there is none.
 */
export function reorder(drawings: readonly Drawing[], id: string, step: 1 | -1): Drawing[] {
  const at = drawings.findIndex((d) => d.id === id);
  const self = drawings[at];
  if (!self) return [...drawings];
  let to = at + step;
  while (to >= 0 && to < drawings.length && drawings[to]?.kind !== self.kind) to += step;
  const other = drawings[to];
  if (!other) return [...drawings];
  const next = [...drawings];
  next[at] = other;
  next[to] = self;
  return next;
}

/** Whether `reorder` can move a drawing that way. */
export function canReorder(drawings: readonly Drawing[], id: string, step: 1 | -1): boolean {
  return reorder(drawings, id, step).some((d, i) => d !== drawings[i]);
}

/** Where a flow end is: the middle of its node side, or its free point. */
export function endPoint(end: FlowEnd, nodes: readonly NodeBox[]): Point | undefined {
  if ('x' in end) return [end.x, end.y];
  const n = nodes.find((b) => b.name === end.node);
  return n ? anchorOf(n, end.side) : undefined;
}

/** The middle of one side of a box. */
export function anchorOf(b: Box, side: Side): Point {
  switch (side) {
    case 'top':
      return [b.x + b.width / 2, b.y];
    case 'bottom':
      return [b.x + b.width / 2, b.y + b.height];
    case 'left':
      return [b.x, b.y + b.height / 2];
    case 'right':
      return [b.x + b.width, b.y + b.height / 2];
  }
}

/** The side of `b` whose middle is closest to `p`. */
export function nearestSide(b: Box, p: Point): Side {
  const sides: Side[] = ['top', 'right', 'bottom', 'left'];
  let best: Side = 'top';
  let bestD = Infinity;
  for (const s of sides) {
    const [x, y] = anchorOf(b, s);
    const d = Math.hypot(x - p[0], y - p[1]);
    if (d < bestD) {
      bestD = d;
      best = s;
    }
  }
  return best;
}

/** The node under `p`, topmost last in the list. */
export function nodeAt(nodes: readonly NodeBox[], p: Point): NodeBox | undefined {
  return nodes.findLast((n) => p[0] >= n.x && p[0] <= n.x + n.width && p[1] >= n.y && p[1] <= n.y + n.height);
}

/** Whether a flow runs horizontally: from a left or right side, or wider than tall when free. */
function horizontal(end: FlowEnd, a: Point, b: Point): boolean {
  if (!('x' in end)) return end.side === 'left' || end.side === 'right';
  return Math.abs(b[0] - a[0]) >= Math.abs(b[1] - a[1]);
}

/**
 * The corners of a flow: three orthogonal runs, the middle one at `flow.mid` when set, otherwise
 * on the grid lane halfway between the ends. Undefined when an end's node is gone.
 */
export function flowRoute(
  flow: FlowDrawing,
  nodes: readonly NodeBox[],
): { points: Point[]; axis: 'x' | 'y' } | undefined {
  const a = endPoint(flow.from, nodes);
  const b = endPoint(flow.to, nodes);
  if (!a || !b) return undefined;
  if (horizontal(flow.from, a, b)) {
    const m = flow.mid ?? snap((a[0] + b[0]) / 2);
    return {
      axis: 'x',
      points: [a, [m, a[1]], [m, b[1]], b],
    };
  }
  const m = flow.mid ?? snap((a[1] + b[1]) / 2);
  return {
    axis: 'y',
    points: [a, [a[0], m], [b[0], m], b],
  };
}

/** The point halfway along a polyline's length: where an arrow's label sits. */
export function midpointAlong(points: readonly Point[]): Point {
  const lengths = points.slice(1).map((b, i) => {
    const a = points[i] ?? b;
    return Math.hypot(b[0] - a[0], b[1] - a[1]);
  });
  let left = lengths.reduce((t, l) => t + l, 0) / 2;
  for (let i = 0; i < lengths.length; i++) {
    const a = points[i];
    const b = points[i + 1];
    const l = lengths[i] ?? 0;
    if (!a || !b) break;
    if (left <= l) {
      const t = l === 0 ? 0 : left / l;
      return [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t];
    }
    left -= l;
  }
  return points[0] ?? [0, 0];
}

/** The box around some points. */
export function boxAround(points: readonly Point[]): Box {
  const xs = points.map((p) => p[0]);
  const ys = points.map((p) => p[1]);
  const x = Math.min(...xs);
  const y = Math.min(...ys);
  return { x, y, width: Math.max(...xs) - x, height: Math.max(...ys) - y };
}

/** A drawing's box; a line's box is the box around its points. */
export function boxOf(d: Drawing, nodes: readonly NodeBox[]): Box | undefined {
  switch (d.kind) {
    case 'boundary':
      return boxAround([
        [d.x1, d.y1],
        [d.x2, d.y2],
      ]);
    case 'flow': {
      const r = flowRoute(d, nodes);
      return r && boxAround(r.points);
    }
    default:
      return { x: d.x, y: d.y, width: d.width, height: d.height };
  }
}

/** Whether `inner` lies wholly inside `outer`. */
export function inside(inner: Box, outer: Box): boolean {
  return (
    inner.x >= outer.x &&
    inner.y >= outer.y &&
    inner.x + inner.width <= outer.x + outer.width &&
    inner.y + inner.height <= outer.y + outer.height
  );
}

/** Whether two boxes overlap. */
export function overlaps(a: Box, b: Box): boolean {
  return a.x < b.x + b.width && b.x < a.x + a.width && a.y < b.y + b.height && b.y < a.y + a.height;
}

/**
 * What moving an area carries: the `nodes`, buses among them, and the drawings wholly inside it. Flows attached to a
 * node follow it on their own, so only free flows are carried.
 */
export function carriedBy(
  area: Box & { id: string },
  drawings: readonly Drawing[],
  nodes: readonly NodeBox[],
): { drawings: string[]; nodes: string[] } {
  const ids = drawings.flatMap((d) => {
    if (d.id === area.id) return [];
    if (d.kind === 'flow' && (!('x' in d.from) || !('x' in d.to))) return [];
    const b = boxOf(d, nodes);
    return b && inside(b, area) ? [d.id] : [];
  });
  return { drawings: ids, nodes: nodes.filter((n) => inside(n, area)).map((n) => n.name) };
}

/** Moves a drawing by a delta; attached flow ends stay with their nodes. */
export function moveDrawing<T extends Drawing>(d: T, dx: number, dy: number): T {
  switch (d.kind) {
    case 'boundary':
      return { ...d, x1: d.x1 + dx, y1: d.y1 + dy, x2: d.x2 + dx, y2: d.y2 + dy };
    case 'flow': {
      const shift = (e: FlowEnd): FlowEnd => ('x' in e ? { x: e.x + dx, y: e.y + dy } : e);
      const mid = d.mid;
      return {
        ...d,
        from: shift(d.from),
        to: shift(d.to),
        ...(mid === undefined ? {} : { mid: mid + (horizontalFlow(d) ? dx : dy) }),
      };
    }
    default:
      return { ...d, x: d.x + dx, y: d.y + dy };
  }
}

/**
 * The drawings with those of `what` moved by (dx, dy). A flow follows the nodes it is attached to, and
 * keeps its shape when both of its ends move: its middle goes with them, whether it is in `what` or not.
 */
export function moveDrawings(
  drawings: readonly Drawing[],
  what: { nodes: readonly string[]; drawings: readonly string[] },
  dx: number,
  dy: number,
): Drawing[] {
  return drawings.map((d) => {
    const own = what.drawings.includes(d.id);
    if (d.kind !== 'flow') return own ? moveDrawing(d, dx, dy) : d;
    const moves = (e: FlowEnd) => ('x' in e ? own : what.nodes.includes(e.node));
    const ends = [d.from, d.to].filter(moves).length;
    if (ends === 0 || (!own && ends === 1)) return d;
    const moved = moveDrawing(d, dx, dy);
    return ends === 2 || d.mid === undefined ? moved : { ...moved, mid: d.mid };
  });
}

/** A free flow's axis, judged from its ends alone. */
function horizontalFlow(d: FlowDrawing): boolean {
  if (!('x' in d.from)) return d.from.side === 'left' || d.from.side === 'right';
  if (!('x' in d.to)) return true;
  return Math.abs(d.to.x - d.from.x) >= Math.abs(d.to.y - d.from.y);
}

/** A resize handle: a side or a corner, by compass point. */
export type Handle = 'n' | 'ne' | 'e' | 'se' | 's' | 'sw' | 'w' | 'nw';

export const HANDLES: readonly Handle[] = ['nw', 'n', 'ne', 'e', 'se', 's', 'sw', 'w'];

/**
 * A box resized by dragging `handle` by (dx, dy): edges snap to the grid and never shrink it
 * below MIN_SIZE. `keepRatio` (Shift) keeps its proportions; `fromCenter` (Alt) moves the
 * opposite edges the other way, so the center stays.
 */
export function resizeBox(
  start: Box,
  handle: Handle,
  dx: number,
  dy: number,
  opts: { keepRatio?: boolean; fromCenter?: boolean } = {},
): Box {
  const west = handle.includes('w');
  const east = handle.includes('e');
  const north = handle.startsWith('n');
  const south = handle.startsWith('s');
  const k = opts.fromCenter ? 2 : 1;
  let w = start.width + (east ? dx : west ? -dx : 0) * k;
  let h = start.height + (south ? dy : north ? -dy : 0) * k;
  if (opts.keepRatio && start.height > 0) {
    const ratio = start.width / start.height;
    // The handle's own axis leads; a corner follows the larger change.
    const byWidth =
      (east || west) && (!(north || south) || Math.abs(w / start.width) >= Math.abs(h / start.height));
    if (byWidth) h = w / ratio;
    else w = h * ratio;
  }
  w = Math.max(MIN_SIZE, snap(w));
  h = Math.max(MIN_SIZE, snap(h));
  let x = start.x;
  let y = start.y;
  if (opts.fromCenter) {
    x = snap(start.x + (start.width - w) / 2);
    y = snap(start.y + (start.height - h) / 2);
  } else {
    if (west) x = start.x + start.width - w;
    if (north) y = start.y + start.height - h;
  }
  return { x, y, width: w, height: h };
}

/** A box grown or shrunk by a number of grid steps from its bottom-right corner (Alt+arrows). */
export function stepResize(b: Box, dw: number, dh: number): Box {
  return {
    ...b,
    width: Math.max(MIN_SIZE, b.width + dw * GRID),
    height: Math.max(MIN_SIZE, b.height + dh * GRID),
  };
}

/** The area that wraps some boxes with one grid step of margin; undefined for none. */
export function fitAround(boxes: readonly Box[], margin = GRID): Box | undefined {
  if (boxes.length === 0) return undefined;
  const x = Math.min(...boxes.map((b) => b.x)) - margin;
  const y = Math.min(...boxes.map((b) => b.y)) - margin;
  const right = Math.max(...boxes.map((b) => b.x + b.width)) + margin;
  const bottom = Math.max(...boxes.map((b) => b.y + b.height)) + margin;
  // A label sits on the area's top edge: one more step keeps it clear of the nodes.
  return { x: snap(x), y: snap(y - GRID), width: snap(right - x), height: snap(bottom - y + GRID) };
}

/** A guide line shown while dragging: an alignment at `at`, or an equal gap. */
export interface Guide {
  kind: 'align' | 'gap';
  axis: 'x' | 'y';
  /** For an alignment, the x (axis x) or y (axis y) of the line. */
  at: number;
  /** The span of the line along the other axis. */
  from: number;
  to: number;
}

/** The left, center and right (or top, middle and bottom) of a box on one axis. */
function stops(b: Box, axis: 'x' | 'y'): number[] {
  return axis === 'x' ? [b.x, b.x + b.width / 2, b.x + b.width] : [b.y, b.y + b.height / 2, b.y + b.height];
}

/** The closest alignment on one axis within the tolerance, with the line it draws. */
function alignAxis(moving: Box, others: readonly Box[], axis: 'x' | 'y'): { d: number; guides: Guide[] } {
  let best: { d: number; guides: Guide[] } = { d: 0, guides: [] };
  let bestAbs = ALIGN_TOLERANCE + 1;
  for (const o of others) {
    for (const m of stops(moving, axis)) {
      for (const s of stops(o, axis)) {
        const d = s - m;
        if (Math.abs(d) > ALIGN_TOLERANCE) continue;
        const span =
          axis === 'x'
            ? [Math.min(moving.y, o.y), Math.max(moving.y + moving.height, o.y + o.height)]
            : [Math.min(moving.x, o.x), Math.max(moving.x + moving.width, o.x + o.width)];
        const guide: Guide = { kind: 'align', axis, at: s, from: span[0] ?? 0, to: span[1] ?? 0 };
        if (Math.abs(d) < bestAbs) {
          bestAbs = Math.abs(d);
          best = { d, guides: [guide] };
        } else if (Math.abs(d) === bestAbs && d === best.d) {
          best.guides.push(guide);
        }
      }
    }
  }
  return best;
}

/**
 * Equal gaps on the x axis: when the moving box sits between two boxes in its row, the shift
 * that makes the gaps on both sides equal, if it is within the tolerance.
 */
function equalGap(moving: Box, others: readonly Box[]): { d: number; guides: Guide[] } | undefined {
  const row = others.filter((o) => o.y < moving.y + moving.height && moving.y < o.y + o.height);
  const left = row
    .filter((o) => o.x + o.width <= moving.x)
    .sort((a, b) => b.x + b.width - (a.x + a.width))[0];
  const right = row.filter((o) => o.x >= moving.x + moving.width).sort((a, b) => a.x - b.x)[0];
  if (!left || !right) return undefined;
  const gapL = moving.x - (left.x + left.width);
  const gapR = right.x - (moving.x + moving.width);
  const d = (gapR - gapL) / 2;
  if (Math.abs(d) > ALIGN_TOLERANCE) return undefined;
  const y = moving.y + moving.height / 2;
  const x = moving.x + d;
  return {
    d,
    guides: [
      { kind: 'gap', axis: 'y', at: y, from: left.x + left.width, to: x },
      { kind: 'gap', axis: 'y', at: y, from: x + moving.width, to: right.x },
    ],
  };
}

/**
 * Where a dragged box settles: aligned to the closest edge or center of another box (or an
 * equal gap between two) within the tolerance, else snapped to the grid; with the guides to show.
 */
export function settle(moving: Box, others: readonly Box[]): { x: number; y: number; guides: Guide[] } {
  const ax = alignAxis(moving, others, 'x');
  const ay = alignAxis(moving, others, 'y');
  const gap = ax.guides.length === 0 ? equalGap(moving, others) : undefined;
  const x = ax.guides.length > 0 ? moving.x + ax.d : gap ? moving.x + gap.d : snap(moving.x);
  const y = ay.guides.length > 0 ? moving.y + ay.d : snap(moving.y);
  return { x, y, guides: [...ax.guides, ...ay.guides, ...(gap?.guides ?? [])] };
}

/** A label's width for its text: about one character of the label font per 7 px, on the grid. */
export function labelWidth(text: string, detail?: string): number {
  const chars = Math.max(text.length, detail?.length ?? 0, 4);
  return Math.max(MIN_SIZE * 2, snap(chars * 7 + 28));
}
