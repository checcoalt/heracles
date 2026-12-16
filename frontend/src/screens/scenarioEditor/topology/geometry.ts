import type { Edge, NodeZoom } from './types';

/** The canvas grid step, in px: nodes, pins and link lanes sit on its multiples. */
export const GRID = 20;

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

/** Pins each edge shows before the last slot turns into "+N". */
export const MAX_PINS: Record<NodeZoom, number> = { symbol: 3, card: 7 };

/** The corner radius of an orthogonal link. */
export const LINK_RADIUS = 10;

/** The pins an edge draws: the first ones, and how many fold into "+N" in the last slot. */
export function visiblePins<T>(pins: readonly T[], zoom: NodeZoom): { shown: readonly T[]; more: number } {
  const max = MAX_PINS[zoom];
  if (pins.length <= max) return { shown: pins, more: 0 };
  return { shown: pins.slice(0, max - 1), more: pins.length - (max - 1) };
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

/** A link end: a point on a node edge and the direction the link leaves it. */
export interface LinkEnd {
  x: number;
  y: number;
  edge: Edge;
}

type Point = readonly [number, number];

/** The direction a link leaves an edge: up from the top, down from the bottom. */
function out(edge: Edge): number {
  return edge === 'top' ? -1 : 1;
}

/** Snaps `v` to the grid. */
function snap(v: number): number {
  return Math.round(v / GRID) * GRID;
}

/**
 * The corner points of an orthogonal route from `a` to `b`. Each end leaves its edge
 * perpendicular for at least one grid step; the horizontal run sits on a grid lane between them,
 * or beyond both when they face away from each other. `laneAt` moves that run to another grid
 * lane, for a link that shares its natural lane with another (see `assignLanes`).
 */
export function orthogonalPoints(a: LinkEnd, b: LinkEnd, laneAt?: number): Point[] {
  const da = out(a.edge);
  const db = out(b.edge);
  const ya = a.y + da * GRID;
  const yb = b.y + db * GRID;
  // Facing each other (a goes down to b above it going up, or the reverse): one lane between.
  const between = da > 0 ? ya <= yb : ya >= yb;
  if (a.x === b.x && da !== db && between)
    return [
      [a.x, a.y],
      [b.x, b.y],
    ];
  let lane: number;
  if (da !== db && between) lane = snap((a.y + b.y) / 2);
  else if (da < 0 && db < 0) lane = Math.min(ya, yb);
  else if (da > 0 && db > 0) lane = Math.max(ya, yb);
  else lane = snap((ya + yb) / 2);
  if (laneAt !== undefined) lane = laneAt;
  return [
    [a.x, a.y],
    [a.x, lane],
    [b.x, lane],
    [b.x, b.y],
  ];
}

/** Whether `b` lies on the straight run from `a` to `c`. */
function inLine(a: Point, b: Point, c: Point): boolean {
  return (a[0] === b[0] && b[0] === c[0]) || (a[1] === b[1] && b[1] === c[1]);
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
    const r = Math.min(radius, lenIn / 2, lenOut / 2);
    const inX = p[0] - Math.sign(p[0] - prev[0]) * r;
    const inY = p[1] - Math.sign(p[1] - prev[1]) * r;
    const outX = p[0] + Math.sign(next[0] - p[0]) * r;
    const outY = p[1] + Math.sign(next[1] - p[1]) * r;
    d += ` L${String(inX)} ${String(inY)} Q${String(p[0])} ${String(p[1])} ${String(outX)} ${String(outY)}`;
  }
  return d;
}

/** The SVG path of the orthogonal link between two ends, its horizontal run on `laneAt` if given. */
export function linkPath(a: LinkEnd, b: LinkEnd, laneAt?: number): string {
  return roundedPath(orthogonalPoints(a, b, laneAt));
}

/** Two ends of one link. */
export type LinkEnds = readonly [LinkEnd, LinkEnd];

/** A link's horizontal run: its lane, its span, and the lanes it may move to. */
interface Run {
  index: number;
  lane: number;
  from: number;
  to: number;
  /** The first lane it may take and the direction further lanes go: 0 spreads around `lane`. */
  grow: -1 | 0 | 1;
  /** The lanes it must stay within, when it runs between two facing ends. */
  low: number;
  high: number;
}

/** The horizontal run of a link's route, or undefined when the route is a straight drop. */
function runOf(index: number, [a, b]: LinkEnds): Run | undefined {
  const points = orthogonalPoints(a, b);
  const [, p1, p2] = points;
  if (points.length < 4 || !p1 || !p2) return undefined;
  const da = out(a.edge);
  const db = out(b.edge);
  const ya = a.y + da * GRID;
  const yb = b.y + db * GRID;
  // Same side: the run sits beyond both ends and further lanes go further out.
  const grow = da === db ? (da < 0 ? -1 : 1) : 0;
  return {
    index,
    lane: p1[1],
    from: Math.min(p1[0], p2[0]),
    to: Math.max(p1[0], p2[0]),
    grow,
    low: grow === 0 ? Math.min(ya, yb) : -Infinity,
    high: grow === 0 ? Math.max(ya, yb) : Infinity,
  };
}

/** Whether a vertical segment at `x` from `y1` to `y2` crosses a horizontal one at `y`. */
function crosses(x: number, y1: number, y2: number, y: number, x1: number, x2: number): boolean {
  return x > Math.min(x1, x2) && x < Math.max(x1, x2) && y > Math.min(y1, y2) && y < Math.max(y1, y2);
}

/** How many times the routes of two links cross, each on its own lane. */
function crossings(p: LinkEnds, pLane: number, q: LinkEnds, qLane: number): number {
  let n = 0;
  for (const [v, vLane, h, hLane] of [
    [p, pLane, q, qLane],
    [q, qLane, p, pLane],
  ] as const) {
    for (const end of v) if (crosses(end.x, end.y, vLane, hLane, h[0].x, h[1].x)) n += 1;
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
 * The lane of each link's horizontal run, so that two links never draw one over the other.
 *
 * Each link is first routed alone. Links whose runs share a lane and overlap along it form a group;
 * the group spreads over neighboring grid lanes, in the order that crosses the fewest lines.
 * A link that runs alone keeps its lane, and one with no run (a straight drop) has none.
 */
export function assignLanes(links: readonly LinkEnds[]): (number | undefined)[] {
  const lanes: (number | undefined)[] = links.map(() => undefined);
  const runs = links.flatMap((ends, i) => runOf(i, ends) ?? []);
  for (const run of runs) lanes[run.index] = run.lane;

  // Group the runs that overlap on one lane (a chain of overlaps is one group).
  const groups: Run[][] = [];
  for (const run of runs) {
    const touching = groups.filter((g) =>
      g.some((r) => r.lane === run.lane && r.grow === run.grow && r.from < run.to && run.from < r.to),
    );
    const merged = [run, ...touching.flat()];
    for (const g of touching) groups.splice(groups.indexOf(g), 1);
    groups.push(merged);
  }

  for (const group of groups) {
    if (group.length < 2) continue;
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
          if (pe && qe) n += crossings(pe, slots[i] ?? base, qe, slots[j] ?? base);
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
  return lanes;
}
