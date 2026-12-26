import type { Edge, NodeZoom } from './types';

/** The canvas grid step, in px: nodes, pins and link lanes sit on its multiples. */
export const GRID = 20;

/** The box of a CAN bus: its bar, with its label under it. */
export function busBox(bus: { x: number; y: number; width: number }) {
  return { x: bus.x, y: bus.y, width: bus.width, height: 2 * GRID };
}

/** Node sizes per zoom; the height never changes, so rows keep their rhythm when zooming. */
export const NODE_SIZE: Record<NodeZoom, { width: number; height: number }> = {
  symbol: { width: 80, height: 80 },
  card: { width: 240, height: 80 },
};

/**
 * Where a form sits relative to the stored position, which is the card's top-left corner: every
 * form is centered on the card's center, so a node keeps its place when the zoom changes its form.
 */
export function formOffset(zoom: NodeZoom): { dx: number; dy: number } {
  return {
    dx: (NODE_SIZE.card.width - NODE_SIZE[zoom].width) / 2,
    dy: (NODE_SIZE.card.height - NODE_SIZE[zoom].height) / 2,
  };
}

/** Pins each horizontal edge shows before the last slot turns into "+N". */
export const MAX_PINS: Record<NodeZoom, number> = { symbol: 6, card: 7 };

/** Pins a card's side edge (left or right) shows: three on an 80 px height, two beside a signal group. */
const MAX_SIDE_PINS = 3;

/** The corner radius of an orthogonal link. */
export const LINK_RADIUS = 10;

/** How many pins an edge can hold before the last slot turns into "+N". */
export function edgeCapacity(edge: Edge, zoom: NodeZoom, hasSignal = false): number {
  const side = edge === 'left' || edge === 'right';
  if (side && hasSignal) return MAX_SIDE_PINS - 1;
  return side && zoom === 'card' ? MAX_SIDE_PINS : MAX_PINS[zoom];
}

/** The pins an edge draws: the first ones, and how many fold into "+N" in the last slot. */
export function visiblePins<T>(
  pins: readonly T[],
  zoom: NodeZoom,
  max = MAX_PINS[zoom],
): { shown: readonly T[]; more: number } {
  const limit = Number.isFinite(max) ? Math.max(0, Math.floor(max)) : MAX_PINS[zoom];
  if (limit === 0) return { shown: [], more: pins.length };
  if (pins.length <= limit) return { shown: pins, more: 0 };
  return { shown: pins.slice(0, limit - 1), more: pins.length - (limit - 1) };
}

/**
 * The x of each of `count` slots on an edge `width` px wide: one grid step apart, centered on
 * the edge, and on grid multiples so pins of aligned nodes line up.
 */
export function slotXs(count: number, width: number): number[] {
  if (count <= 0) return [];
  const span = (count - 1) * GRID;
  // An even count cannot center on the grid: it leans one half step to the start.
  const start = Math.floor((width - span) / 2 / GRID) * GRID;
  return Array.from({ length: count }, (_, i) => start + i * GRID);
}

/** Where each of `count` slots sits on an edge `length` px long, with equal space between and around them. */
function evenly(count: number, length: number): number[] {
  return Array.from({ length: count }, (_, i) => Math.round((length * (i + 1)) / (count + 1)));
}

/**
 * The position of each of `count` pin slots on `edge` inside a node of `zoom`. A symbol spreads
 * its pins over the whole edge; a card keeps them on the grid. Side edges of a card place two pins
 * symmetrically around the middle (20 and 60 px), and any side skips the middle when a signal
 * diamond already sits there.
 */
export function edgeSlots(
  count: number,
  edge: Edge,
  zoom: NodeZoom,
  hasSignal = false,
): { x: number; y: number }[] {
  if (!Number.isFinite(count) || count <= 0) return [];
  const n = Math.floor(count);
  const { width, height } = NODE_SIZE[zoom];
  if (edge === 'top' || edge === 'bottom') {
    const y = edge === 'top' ? 0 : height;
    return (zoom === 'symbol' ? evenly : slotXs)(n, width).map((x) => ({ x, y }));
  }
  const x = edge === 'left' ? 0 : width;
  const ys =
    hasSignal && n <= 2
      ? [GRID, height - GRID].slice(0, n)
      : zoom === 'symbol'
        ? evenly(n, height)
        : n === 1
          ? [height / 2]
          : n === 2
            ? [GRID, height - GRID]
            : slotXs(n, height);
  return ys.map((y) => ({ x, y }));
}

/** A link end: a point on a node edge and the direction the link leaves it. */
export interface LinkEnd {
  x: number;
  y: number;
  edge: Edge;
}

type Point = readonly [number, number];

/** Whether a link leaves an edge horizontally (left or right). */
function isHorizontal(edge: Edge): boolean {
  return edge === 'left' || edge === 'right';
}

/** The direction a link leaves an edge along its exit axis: -1 for top/left, +1 for bottom/right. */
function out(edge: Edge): -1 | 1 {
  return edge === 'top' || edge === 'left' ? -1 : 1;
}

/** Snaps `v` to the grid. */
export function snap(v: number): number {
  return Math.round(v / GRID) * GRID;
}

/** Orthogonal route between a horizontal-exit pin `h` and a vertical-exit pin `v`. */
function mixedPoints(h: LinkEnd, v: LinkEnd): Point[] {
  const dx = out(h.edge);
  const dy = out(v.edge);
  if ((v.x - h.x) * dx >= GRID && (h.y - v.y) * dy >= GRID)
    return [
      [h.x, h.y],
      [v.x, h.y],
      [v.x, v.y],
    ];
  const hx = h.x + dx * GRID;
  const vy = v.y + dy * GRID;
  // When `h.y` coincides with `vy`, running straight back to `v.x` would reverse through `h`'s node.
  if (h.y === vy) {
    const midY = h.y + dy * NODE_SIZE.card.height;
    return [
      [h.x, h.y],
      [hx, h.y],
      [hx, midY],
      [v.x, midY],
      [v.x, v.y],
    ];
  }
  // When `hx` coincides with `v.x`, dropping directly to `vy` would pass through `v`'s node.
  const turnX = v.x === hx ? hx + dx * GRID : hx;
  return [
    [h.x, h.y],
    [turnX, h.y],
    [turnX, vy],
    [v.x, vy],
    [v.x, v.y],
  ];
}

/**
 * The corner points of an orthogonal route from `a` to `b`. Each end leaves its edge
 * perpendicular for at least one grid step; parallel ends share a grid lane between them (or
 * beyond both when they face the same way), while perpendicular ends take a single corner when
 * they face each other. `laneAt` moves the middle run to another grid lane (see `assignLanes`).
 */
export function orthogonalPoints(a: LinkEnd, b: LinkEnd, laneAt?: number): Point[] {
  const ha = isHorizontal(a.edge);
  const hb = isHorizontal(b.edge);
  if (ha && !hb) return mixedPoints(a, b);
  if (!ha && hb) return mixedPoints(b, a).reverse();

  const da = out(a.edge);
  const db = out(b.edge);
  if (ha && hb) {
    const xa = a.x + da * GRID;
    const xb = b.x + db * GRID;
    const facing = da !== db && (b.x - a.x) * da >= GRID;
    const between = da > 0 ? xa <= xb : xa >= xb;
    if (a.y === b.y && facing)
      return [
        [a.x, a.y],
        [b.x, b.y],
      ];
    // Facing away, or same-side pins aligned on the same row: step out and detour vertically.
    if ((da !== db && !facing) || (da === db && a.y === b.y && a.x !== b.x)) {
      const clear = da !== db && Math.abs(a.y - b.y) >= NODE_SIZE.card.height + 3 * GRID;
      const midY = clear ? snap((a.y + b.y) / 2) : snap(Math.min(a.y, b.y) - NODE_SIZE.card.height);
      return [
        [a.x, a.y],
        [xa, a.y],
        [xa, midY],
        [xb, midY],
        [xb, b.y],
        [b.x, b.y],
      ];
    }
    let lane: number;
    if (da !== db && between)
      lane = Math.min(Math.max(snap((a.x + b.x) / 2), Math.min(xa, xb)), Math.max(xa, xb));
    else if (da !== db) lane = (a.x + b.x) / 2;
    else if (da < 0) lane = Math.min(xa, xb);
    else lane = Math.max(xa, xb);
    if (laneAt !== undefined) lane = laneAt;
    return [
      [a.x, a.y],
      [lane, a.y],
      [lane, b.y],
      [b.x, b.y],
    ];
  }

  const ya = a.y + da * GRID;
  const yb = b.y + db * GRID;
  const facing = da !== db && (b.y - a.y) * da >= GRID;
  const between = da > 0 ? ya <= yb : ya >= yb;
  if (a.x === b.x && facing)
    return [
      [a.x, a.y],
      [b.x, b.y],
    ];
  // Facing away, or same-side pins aligned in one column: step out and detour laterally.
  if ((da !== db && !facing) || (da === db && a.x === b.x && a.y !== b.y)) {
    const clear = da !== db && Math.abs(a.x - b.x) >= NODE_SIZE.card.width + GRID;
    const midX = clear ? snap((a.x + b.x) / 2) : snap(Math.min(a.x, b.x) - NODE_SIZE.card.width);
    return [
      [a.x, a.y],
      [a.x, ya],
      [midX, ya],
      [midX, yb],
      [b.x, yb],
      [b.x, b.y],
    ];
  }
  let lane: number;
  if (da !== db && between)
    lane = Math.min(Math.max(snap((a.y + b.y) / 2), Math.min(ya, yb)), Math.max(ya, yb));
  else if (da !== db) lane = (a.y + b.y) / 2;
  else if (da < 0) lane = Math.min(ya, yb);
  else lane = Math.max(ya, yb);
  if (laneAt !== undefined) lane = laneAt;
  return [
    [a.x, a.y],
    [a.x, lane],
    [b.x, lane],
    [b.x, b.y],
  ];
}

/** The orthogonal route of a CAN tap from `end` onto a horizontal bus bar at `targetY`. */
export function canTapPoints(end: LinkEnd, bus: { x: number; width: number }, targetY: number): Point[] {
  const clampBusX = (x: number) => Math.min(Math.max(x, bus.x), bus.x + bus.width);
  if (!isHorizontal(end.edge)) {
    const dy = out(end.edge);
    const onBus = end.x >= bus.x && end.x <= bus.x + bus.width;
    const facing = (targetY - end.y) * dy >= GRID;
    if (facing && onBus)
      return [
        [end.x, end.y],
        [end.x, targetY],
      ];
    const ey = end.y + dy * GRID;
    if (facing) {
      const bx = clampBusX(end.x);
      return [
        [end.x, end.y],
        [end.x, ey],
        [bx, ey],
        [bx, targetY],
      ];
    }
    const goRight = end.x < bus.x + bus.width / 2;
    const sideX = snap(end.x + (goRight ? NODE_SIZE.card.width : -NODE_SIZE.card.width));
    const bx = clampBusX(sideX);
    if (bx === sideX)
      return [
        [end.x, end.y],
        [end.x, ey],
        [sideX, ey],
        [sideX, targetY],
      ];
    return [
      [end.x, end.y],
      [end.x, ey],
      [sideX, ey],
      [sideX, targetY],
      [bx, targetY],
    ];
  }
  const dx = out(end.edge);
  const ex = end.x + dx * GRID;
  const bx = clampBusX(ex);
  if (end.y === targetY && (bx - ex) * dx < 0) {
    const midY = end.y - NODE_SIZE.card.height;
    return [
      [end.x, end.y],
      [ex, end.y],
      [ex, midY],
      [bx, midY],
      [bx, targetY],
    ];
  }
  if (bx === ex)
    return [
      [end.x, end.y],
      [ex, end.y],
      [ex, targetY],
    ];
  return [
    [end.x, end.y],
    [ex, end.y],
    [ex, targetY],
    [bx, targetY],
  ];
}

/** Whether `b` continues a straight run from `a` to `c` without reversing direction. */
function inLine(a: Point, b: Point, c: Point): boolean {
  if (a[0] === b[0] && b[0] === c[0]) return (b[1] - a[1]) * (c[1] - b[1]) >= 0;
  if (a[1] === b[1] && b[1] === c[1]) return (b[0] - a[0]) * (c[0] - b[0]) >= 0;
  return false;
}

/** Drops points that do not turn: repeated ones and the middle of straight runs. */
function corners(points: readonly Point[]): Point[] {
  const out: Point[] = [];
  for (const p of points) {
    const last = out.at(-1);
    if (last?.[0] === p[0] && last[1] === p[1]) continue;
    const prev = out.at(-2);
    // A point in line with the two before it extends their run instead of turning.
    const straight = prev !== undefined && last !== undefined && inLine(prev, last, p);
    if (straight) {
      out[out.length - 1] = p;
      continue;
    }
    out.push(p);
  }
  return out;
}

/**
 * The SVG path of an orthogonal route through `points`, each corner rounded with `radius`, or
 * less where a segment is too short for it.
 */
export function roundedPath(points: readonly Point[], radius = LINK_RADIUS): string {
  if (points.some((p) => !Number.isFinite(p[0]) || !Number.isFinite(p[1]))) return '';
  const safeRadius = Number.isFinite(radius) ? Math.max(0, radius) : 0;
  const pts = corners(points);
  const first = pts[0];
  if (!first) return '';
  let d = `M${String(first[0])} ${String(first[1])}`;
  for (let i = 1; i < pts.length; i++) {
    const p = pts[i];
    const prev = pts[i - 1];
    const next = pts[i + 1];
    if (!p || !prev) continue;
    if (!next) {
      d += ` L${String(p[0])} ${String(p[1])}`;
      continue;
    }
    const lenIn = Math.abs(p[0] - prev[0]) + Math.abs(p[1] - prev[1]);
    const lenOut = Math.abs(next[0] - p[0]) + Math.abs(next[1] - p[1]);
    const reversal = (p[0] - prev[0]) * (next[0] - p[0]) + (p[1] - prev[1]) * (next[1] - p[1]) < 0;
    const r = reversal ? 0 : Math.min(safeRadius, lenIn / 2, lenOut / 2);
    if (r === 0) {
      d += ` L${String(p[0])} ${String(p[1])}`;
      continue;
    }
    const inX = p[0] - Math.sign(p[0] - prev[0]) * r;
    const inY = p[1] - Math.sign(p[1] - prev[1]) * r;
    const outX = p[0] + Math.sign(next[0] - p[0]) * r;
    const outY = p[1] + Math.sign(next[1] - p[1]) * r;
    d += ` L${String(inX)} ${String(inY)} Q${String(p[0])} ${String(p[1])} ${String(outX)} ${String(outY)}`;
  }
  return d;
}

/** The middle of a route's longest run, where a mark of the link sits. */
export function middleOf(points: readonly Point[]): Point {
  let middle: Point = points[0] ?? [0, 0];
  let longest = -1;
  points.slice(1).forEach(([x, y], i) => {
    const [px, py] = points[i] ?? [x, y];
    const length = Math.abs(x - px) + Math.abs(y - py);
    if (length > longest) {
      longest = length;
      middle = [(x + px) / 2, (y + py) / 2];
    }
  });
  return middle;
}

/** The SVG path of the orthogonal link between two ends, its horizontal run on `laneAt` if given. */
export function linkPath(a: LinkEnd, b: LinkEnd, laneAt?: number): string {
  return roundedPath(orthogonalPoints(a, b, laneAt));
}

/** Two ends of one link. */
export type LinkEnds = readonly [LinkEnd, LinkEnd];

/** A link's middle run: its axis ('y' for a horizontal run, 'x' for a vertical one), its lane and its span. */
interface Run {
  index: number;
  axis: 'x' | 'y';
  lane: number;
  from: number;
  to: number;
  /** The first lane it may take and the direction further lanes go: 0 spreads around `lane`. */
  grow: -1 | 0 | 1;
  /** The lanes it must stay within, when it runs between two facing ends. */
  low: number;
  high: number;
}

/** The middle run of a parallel-exit link's route, or undefined for straight, mixed or detour routes. */
function runOf(index: number, [a, b]: LinkEnds): Run | undefined {
  const ha = isHorizontal(a.edge);
  const hb = isHorizontal(b.edge);
  if (ha !== hb) return undefined;
  const points = orthogonalPoints(a, b);
  const [, p1, p2] = points;
  if (points.length !== 4 || !p1 || !p2) return undefined;
  const da = out(a.edge);
  const db = out(b.edge);
  // Same side: the run sits beyond both ends and further lanes go further out.
  const grow = da === db ? (da < 0 ? -1 : 1) : 0;
  if (ha) {
    if (grow === 0 && Math.abs(b.x - a.x) < 2 * GRID) return undefined;
    const xa = a.x + da * GRID;
    const xb = b.x + db * GRID;
    return {
      index,
      axis: 'x',
      lane: p1[0],
      from: Math.min(p1[1], p2[1]),
      to: Math.max(p1[1], p2[1]),
      grow,
      low: grow === 0 ? Math.min(xa, xb) : grow > 0 ? p1[0] : -Infinity,
      high: grow === 0 ? Math.max(xa, xb) : grow < 0 ? p1[0] : Infinity,
    };
  }
  if (grow === 0 && Math.abs(b.y - a.y) < 2 * GRID) return undefined;
  const ya = a.y + da * GRID;
  const yb = b.y + db * GRID;
  return {
    index,
    axis: 'y',
    lane: p1[1],
    from: Math.min(p1[0], p2[0]),
    to: Math.max(p1[0], p2[0]),
    grow,
    low: grow === 0 ? Math.min(ya, yb) : grow > 0 ? p1[1] : -Infinity,
    high: grow === 0 ? Math.max(ya, yb) : grow < 0 ? p1[1] : Infinity,
  };
}

/** Whether a perpendicular segment at `c` from `a1` to `a2` crosses a run at `r` from `b1` to `b2`. */
function crosses(c: number, a1: number, a2: number, r: number, b1: number, b2: number): boolean {
  return c > Math.min(b1, b2) && c < Math.max(b1, b2) && r > Math.min(a1, a2) && r < Math.max(a1, a2);
}

/** How many times the routes of two parallel-exit links cross, each on its own lane. */
function crossings(axis: 'x' | 'y', p: LinkEnds, pLane: number, q: LinkEnds, qLane: number): number {
  let n = 0;
  for (const [v, vLane, h, hLane] of [
    [p, pLane, q, qLane],
    [q, qLane, p, pLane],
  ] as const) {
    for (const end of v) {
      if (axis === 'y' && crosses(end.x, end.y, vLane, hLane, h[0].x, h[1].x)) n += 1;
      else if (axis === 'x' && crosses(end.y, end.x, vLane, hLane, h[0].y, h[1].y)) n += 1;
    }
  }
  return n;
}

/** Every order of `items`; small groups only. */
function permutations<T>(items: readonly T[]): T[][] {
  if (items.length <= 1) return [[...items]];
  return items.flatMap((item, i) =>
    permutations([...items.slice(0, i), ...items.slice(i + 1)]).map((rest) => [item, ...rest]),
  );
}

/** Above this many links in one lane the orders are too many to try: the longest run goes first. */
const MAX_TRIED = 5;

/**
 * The lane of each link's middle run, so that two links never draw one over the other.
 *
 * Each link is first routed alone. Parallel-exit links whose middle runs share a lane and overlap
 * along it form a group; the group spreads over neighboring grid lanes, in the order that crosses
 * the fewest lines. A link that runs alone keeps its lane, and one with no middle run has none.
 */
export function assignLanes(links: readonly LinkEnds[]): (number | undefined)[] {
  const lanes: (number | undefined)[] = links.map(() => undefined);
  const runs = links.flatMap((ends, i) => runOf(i, ends) ?? []);
  for (const run of runs) lanes[run.index] = run.lane;

  // Group the runs that overlap on one lane (a chain of overlaps is one group).
  const groups: Run[][] = [];
  for (const run of runs) {
    const touching = groups.filter((g) =>
      g.some(
        (r) =>
          r.axis === run.axis &&
          r.lane === run.lane &&
          r.grow === run.grow &&
          r.from < run.to &&
          run.from < r.to,
      ),
    );
    const merged = [run, ...touching.flat()];
    for (const g of touching) groups.splice(groups.indexOf(g), 1);
    groups.push(merged);
  }

  for (const group of groups) {
    if (group.length < 2) continue;
    const axis = group[0]?.axis ?? 'y';
    const base = group[0]?.lane ?? 0;
    const grow = group[0]?.grow ?? 0;
    const low = Math.max(...group.map((r) => r.low));
    const high = Math.min(...group.map((r) => r.high));
    // As many distinct lanes as fit, centered on the shared one or growing away from the nodes.
    const first = grow === 0 ? base - Math.floor((group.length - 1) / 2) * GRID : base;
    const step = grow === 0 ? GRID : grow * GRID;
    const start =
      grow === 0 ? Math.min(Math.max(first, low), Math.max(low, high - (group.length - 1) * GRID)) : first;
    const slots = group.map((_, k) => Math.min(Math.max(start + k * step, low), high));

    const cost = (order: readonly Run[]): number => {
      let n = 0;
      for (let i = 0; i < order.length; i++)
        for (let j = i + 1; j < order.length; j++) {
          const p = order[i];
          const q = order[j];
          const pe = p && links[p.index];
          const qe = q && links[q.index];
          if (pe && qe) n += crossings(axis, pe, slots[i] ?? base, qe, slots[j] ?? base);
        }
      return n;
    };
    const byLength = [...group].sort((p, q) => q.to - q.from - (p.to - p.from) || p.index - q.index);
    let best = byLength;
    if (group.length <= MAX_TRIED) {
      let bestCost = cost(best);
      for (const order of permutations(byLength)) {
        const c = cost(order);
        if (c < bestCost) {
          best = order;
          bestCost = c;
        }
      }
    }
    best.forEach((run, k) => {
      lanes[run.index] = slots[k];
    });
  }

  // Resolve any remaining collisions across mixed `grow` directions or adjacent-lane spillover.
  const placed: { axis: 'x' | 'y'; lane: number; from: number; to: number }[] = [];
  const collides = (axis: 'x' | 'y', lane: number, from: number, to: number) =>
    placed.some((p) => p.axis === axis && p.lane === lane && p.from < to && from < p.to);
  const grouped = new Set(groups.filter((g) => g.length >= 2).flatMap((g) => g.map((r) => r.index)));
  // Place already-optimized multi-link bundles first so single links step around spillover cleanly.
  const ordered = [...runs].sort((p, q) => {
    const gp = grouped.has(p.index) ? 0 : 1;
    const gq = grouped.has(q.index) ? 0 : 1;
    return gp - gq || p.index - q.index;
  });
  for (const run of ordered) {
    const current = lanes[run.index] ?? run.lane;
    if (!collides(run.axis, current, run.from, run.to)) {
      placed.push({ axis: run.axis, lane: current, from: run.from, to: run.to });
      continue;
    }
    let chosen = current;
    const maxSteps = runs.length + 4;
    for (let k = 1; k <= maxSteps; k++) {
      const candidates =
        run.grow === 0 ? [current - k * GRID, current + k * GRID] : [current + run.grow * k * GRID];
      const free = candidates.find(
        (c) => c >= run.low && c <= run.high && !collides(run.axis, c, run.from, run.to),
      );
      if (free !== undefined) {
        chosen = free;
        break;
      }
    }
    lanes[run.index] = chosen;
    placed.push({ axis: run.axis, lane: chosen, from: run.from, to: run.to });
  }
  return lanes;
}

/**
 * The corner points of a grouped signal wire, from an output on a right edge to an input on a left
 * one. Between two rows of nodes it runs along the gap halfway, so it passes no node on the way.
 */
export function signalPoints(a: LinkEnd, b: LinkEnd): Point[] {
  if (Math.abs(a.y - b.y) < NODE_SIZE.card.height + 3 * GRID) return orthogonalPoints(a, b);
  const midY = snap((a.y + b.y) / 2);
  return [
    [a.x, a.y],
    [a.x + GRID, a.y],
    [a.x + GRID, midY],
    [b.x - GRID, midY],
    [b.x - GRID, b.y],
    [b.x, b.y],
  ];
}
