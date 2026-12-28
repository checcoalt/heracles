import { describe, expect, it } from 'vitest';
import {
  GRID,
  assignLanes,
  canTapPoints,
  edgeCapacity,
  edgeSlots,
  linkPath,
  orthogonalPoints,
  roundedPath,
  signalPoints,
  visiblePins,
  type LinkEnd,
  middleOf,
} from './geometry';

describe('visiblePins', () => {
  it('folds the pins past the edge capacity into the last slot', () => {
    expect(visiblePins([1, 2, 3], 'symbol')).toEqual({ shown: [1, 2, 3], more: 0 });
    expect(visiblePins([1, 2, 3, 4, 5, 6], 'symbol').more).toBe(0);
    expect(visiblePins([1, 2, 3, 4, 5, 6, 7], 'symbol')).toEqual({ shown: [1, 2, 3, 4, 5], more: 2 });
    expect(edgeCapacity('left', 'symbol')).toBe(6);
    expect(edgeCapacity('left', 'symbol', true)).toBe(2);
    expect(visiblePins([1, 2, 3, 4, 5, 6, 7], 'card')).toEqual({ shown: [1, 2, 3, 4, 5, 6, 7], more: 0 });
    expect(visiblePins([1, 2, 3, 4, 5, 6, 7, 8], 'card').more).toBe(2);
    expect(edgeCapacity('left', 'card')).toBe(3);
    expect(edgeCapacity('left', 'card', true)).toBe(2);
    expect(visiblePins([1, 2, 3], 'card', 0)).toEqual({ shown: [], more: 3 });
  });
});

describe('signalPoints', () => {
  it('runs in the gap between two rows, also when the reader is behind the writer', () => {
    const wire = signalPoints({ x: 240, y: 40, edge: 'right' }, { x: 100, y: 200, edge: 'left' });
    expect(wire).toEqual([
      [240, 40],
      [260, 40],
      [260, 120],
      [80, 120],
      [80, 200],
      [100, 200],
    ]);
  });
});

describe('edgeSlots', () => {
  it('spreads the pins of a symbol evenly over its edge', () => {
    expect(edgeSlots(1, 'top', 'symbol').map((s) => s.x)).toEqual([40]);
    expect(edgeSlots(3, 'bottom', 'symbol').map((s) => s.x)).toEqual([20, 40, 60]);
    expect(edgeSlots(6, 'bottom', 'symbol').map((s) => s.x)).toEqual([11, 23, 34, 46, 57, 69]);
    expect(edgeSlots(2, 'left', 'symbol').map((s) => s.y)).toEqual([27, 53]);
  });

  it('spreads the pins of a card evenly over its edge, however many', () => {
    expect(edgeSlots(1, 'top', 'card').map((s) => s.x)).toEqual([120]);
    expect(edgeSlots(2, 'bottom', 'card').map((s) => s.x)).toEqual([80, 160]);
    expect(edgeSlots(3, 'top', 'card').map((s) => s.x)).toEqual([60, 120, 180]);
    expect(edgeSlots(7, 'top', 'card').map((s) => s.x)).toEqual([30, 60, 90, 120, 150, 180, 210]);
    expect(edgeSlots(1, 'left', 'card')).toEqual([{ x: 0, y: 40 }]);
    expect(edgeSlots(2, 'right', 'card')).toEqual([
      { x: 240, y: 27 },
      { x: 240, y: 53 },
    ]);
    expect(edgeSlots(3, 'left', 'card').map((s) => s.y)).toEqual([20, 40, 60]);
  });

  it('leaves the middle of a side to its signal group', () => {
    expect(edgeSlots(1, 'left', 'card', true)).toEqual([{ x: 0, y: 20 }]);
    expect(edgeSlots(2, 'right', 'card', true)).toEqual([
      { x: 240, y: 20 },
      { x: 240, y: 60 },
    ]);
    expect(edgeSlots(3, 'right', 'symbol', true)).toHaveLength(3);
    expect(edgeSlots(Number.POSITIVE_INFINITY, 'top', 'card')).toEqual([]);
  });
});

describe('orthogonalPoints', () => {
  it('is straight between aligned pins that face each other', () => {
    expect(orthogonalPoints({ x: 430, y: 140, edge: 'bottom' }, { x: 430, y: 260, edge: 'top' })).toEqual([
      [430, 140],
      [430, 260],
    ]);
  });

  it('goes around its own node when a pin sits a few pixels off the lane of the other end', () => {
    // Out of the right side of a card, to the top of a card behind it: the lane at 20 is 7 px away.
    const route = orthogonalPoints({ x: 240, y: 27, edge: 'right' }, { x: 100, y: 40, edge: 'top' });
    const back = route.filter(([, y], i) => i > 0 && route[i - 1]?.[1] === y).map(([, y]) => y);
    expect(back.slice(1).every((y) => y <= 0 || y >= 80)).toBe(true);
    for (const y of back.slice(1)) expect(Math.abs(y % GRID)).toBe(0);
  });

  it('runs on a grid lane halfway between facing pins', () => {
    expect(orthogonalPoints({ x: 390, y: 140, edge: 'bottom' }, { x: 140, y: 260, edge: 'top' })).toEqual([
      [390, 140],
      [390, 200],
      [140, 200],
      [140, 260],
    ]);
  });

  it('goes over both nodes when two top pins link, and under both for two bottom pins', () => {
    const over = orthogonalPoints({ x: 100, y: 200, edge: 'top' }, { x: 300, y: 240, edge: 'top' });
    expect(over[1]?.[1]).toBe(180);
    const under = orthogonalPoints({ x: 100, y: 200, edge: 'bottom' }, { x: 300, y: 240, edge: 'bottom' });
    expect(under[1]?.[1]).toBe(260);
  });

  it('leaves each pin for at least a grid step when the pins face away', () => {
    const pts = orthogonalPoints({ x: 100, y: 300, edge: 'top' }, { x: 300, y: 100, edge: 'bottom' });
    expect(pts).toHaveLength(4);
    expect(pts[1]?.[1]).toBe(200);
  });

  it('routes horizontal pins straight when aligned and facing, or via a vertical lane', () => {
    expect(orthogonalPoints({ x: 340, y: 140, edge: 'right' }, { x: 460, y: 140, edge: 'left' })).toEqual([
      [340, 140],
      [460, 140],
    ]);
    expect(orthogonalPoints({ x: 340, y: 140, edge: 'right' }, { x: 460, y: 260, edge: 'left' })).toEqual([
      [340, 140],
      [400, 140],
      [400, 260],
      [460, 260],
    ]);
    // Same-side right pins loop past the rightmost x.
    const sameSide = orthogonalPoints({ x: 340, y: 140, edge: 'right' }, { x: 380, y: 260, edge: 'right' });
    expect(sameSide[1]?.[0]).toBe(400);
    // Horizontal pins facing away step out first and route around instead of cutting through the nodes.
    const away = orthogonalPoints({ x: 100, y: 140, edge: 'left' }, { x: 700, y: 140, edge: 'right' });
    expect(away[1]).toEqual([80, 140]);
    expect(away[4]).toEqual([720, 140]);
    expect(away[2]?.[1]).toBeLessThan(100);
  });

  it('routes mixed horizontal and vertical pins with one corner when facing, or stepped out otherwise', () => {
    expect(orthogonalPoints({ x: 340, y: 140, edge: 'right' }, { x: 520, y: 240, edge: 'top' })).toEqual([
      [340, 140],
      [520, 140],
      [520, 240],
    ]);
    expect(orthogonalPoints({ x: 340, y: 260, edge: 'right' }, { x: 520, y: 240, edge: 'top' })).toEqual([
      [340, 260],
      [360, 260],
      [360, 220],
      [520, 220],
      [520, 240],
    ]);
  });
  it('routes vertically facing-away pins around the nodes instead of backwards through them', () => {
    const pts = orthogonalPoints({ x: 100, y: 100, edge: 'top' }, { x: 300, y: 300, edge: 'bottom' });
    expect(pts).toHaveLength(6);
    expect(pts[1]).toEqual([100, 80]);
    expect(pts[4]).toEqual([300, 320]);
  });

  it('detours around collinear same-side pins without 180-degree reversals', () => {
    const horiz = linkPath({ x: 240, y: 140, edge: 'right' }, { x: 540, y: 140, edge: 'right' });
    expect(horiz).toContain('L250 140');
    expect(horiz).toContain('L560 130');
    const vert = linkPath({ x: 400, y: 400, edge: 'top' }, { x: 400, y: 100, edge: 'top' });
    expect(vert).toContain('L400 390');
    expect(vert).toContain('L390 80');
  });

  it('keeps lower side pins and staggered nodes clear when horizontal pins face away', () => {
    // Lower side pins (+60 px from node top at y=100) must route strictly above y=100.
    const lower = orthogonalPoints({ x: 100, y: 160, edge: 'left' }, { x: 700, y: 160, edge: 'right' });
    expect(lower[2]?.[1]).toBeLessThan(100);
    // Staggered nodes (y=100..180 upper pin +20 vs y=160..240 lower pin +60) must also detour above.
    const staggered = orthogonalPoints({ x: 100, y: 120, edge: 'left' }, { x: 700, y: 220, edge: 'right' });
    expect(staggered[2]?.[1]).toBeLessThan(100);
  });

  it('avoids collinear reversals in mixedPoints when h.y === vy or v.x === hx', () => {
    const sameY = linkPath({ x: 540, y: 140, edge: 'right' }, { x: 120, y: 160, edge: 'top' });
    expect(sameY).toMatch(/^M540 140 L550 140/);
    const sameX = linkPath({ x: 240, y: 140, edge: 'right' }, { x: 260, y: 340, edge: 'bottom' });
    expect(sameX).toMatch(/^M240 140 L270 140/);
    expect(sameX).toMatch(/L260 340$/);
  });

  it('leaves every pin outward across all 16 edge combinations', () => {
    const edges = ['top', 'right', 'bottom', 'left'] as const;
    const outVec = { top: [0, -1], right: [1, 0], bottom: [0, 1], left: [-1, 0] } as const;
    for (const ea of edges)
      for (const eb of edges)
        for (const [dx, dy] of [
          [0, 160],
          [300, 0],
          [300, 160],
          [-300, -160],
          [20, 160],
          [160, 20],
        ] as const) {
          const a: LinkEnd = { x: 400, y: 400, edge: ea };
          const b: LinkEnd = { x: 400 + dx, y: 400 + dy, edge: eb };
          const pts = orthogonalPoints(a, b);
          const p1 = pts[1];
          const pPrev = pts[pts.length - 2];
          expect(p1).toBeDefined();
          expect(pPrev).toBeDefined();
          if (!p1 || !pPrev) continue;
          const [ax, ay] = outVec[ea];
          const [bx, by] = outVec[eb];
          expect((p1[0] - a.x) * ax + (p1[1] - a.y) * ay).toBeGreaterThan(0);
          expect((pPrev[0] - b.x) * bx + (pPrev[1] - b.y) * by).toBeGreaterThan(0);
        }
  });
});

describe('canTapPoints', () => {
  it('steps out horizontally before dropping to the bus from a left or right pin', () => {
    expect(canTapPoints({ x: 340, y: 140, edge: 'right' }, { x: 100, width: 400 }, 260)).toEqual([
      [340, 140],
      [360, 140],
      [360, 260],
    ]);
    expect(canTapPoints({ x: 100, y: 140, edge: 'left' }, { x: 100, width: 400 }, 260)).toEqual([
      [100, 140],
      [80, 140],
      [80, 260],
      [100, 260],
    ]);
  });

  it('exits outward and lands on the bus bar for vertical pins outside or facing away from the bus', () => {
    const bus = { x: 200, width: 400 };
    const topOutside = canTapPoints({ x: 100, y: 100, edge: 'top' }, bus, 260);
    expect(topOutside[1]?.[1]).toBe(80);
    expect(topOutside.at(-1)?.[1]).toBe(260);
    expect(topOutside.at(-1)?.[0]).toBeGreaterThanOrEqual(200);
    expect(topOutside.at(-1)?.[0]).toBeLessThanOrEqual(600);

    const bottomOutside = canTapPoints({ x: 100, y: 180, edge: 'bottom' }, bus, 260);
    expect(bottomOutside[1]?.[1]).toBe(200);
    expect(bottomOutside.at(-1)).toEqual([200, 260]);
  });
});

describe('middleOf', () => {
  it('is halfway along the longest run', () => {
    expect(
      middleOf([
        [0, 0],
        [0, 20],
        [100, 20],
        [100, 60],
      ]),
    ).toEqual([50, 20]);
    expect(
      middleOf([
        [10, 0],
        [10, 40],
      ]),
    ).toEqual([10, 20]);
  });
});

describe('roundedPath', () => {
  it('rounds each corner, shrinking the radius on short segments', () => {
    expect(
      roundedPath([
        [0, 0],
        [0, 40],
        [100, 40],
        [100, 80],
      ]),
    ).toBe('M0 0 L0 30 Q0 40 10 40 L90 40 Q100 40 100 50 L100 80');
    expect(
      roundedPath([
        [0, 0],
        [0, 6],
        [100, 6],
      ]),
    ).toBe('M0 0 L0 3 Q0 6 3 6 L100 6');
  });

  it('drops repeated points and straight middles', () => {
    expect(
      roundedPath([
        [0, 0],
        [0, 0],
        [0, 20],
        [0, 40],
      ]),
    ).toBe('M0 0 L0 40');
    expect(roundedPath([])).toBe('');
    expect(
      roundedPath([
        [0, 0],
        [100, 0],
        [50, 0],
      ]),
    ).toBe('M0 0 L100 0 L50 0');
    expect(
      roundedPath(
        [
          [0, 0],
          [0, 40],
          [40, 40],
        ],
        -10,
      ),
    ).toBe('M0 0 L0 40 L40 40');
    expect(
      roundedPath([
        [Number.NaN, 0],
        [40, 40],
      ]),
    ).toBe('');
  });

  it('draws a whole link', () => {
    expect(linkPath({ x: 430, y: 140, edge: 'bottom' }, { x: 430, y: 260, edge: 'top' })).toBe(
      'M430 140 L430 260',
    );
  });
});

describe('assignLanes', () => {
  const down = (x: number, y: number): LinkEnd => ({ x, y, edge: 'bottom' });
  const up = (x: number, y: number): LinkEnd => ({ x, y, edge: 'top' });

  /** The segments of a route as [x1, y1, x2, y2]. */
  const segments = (a: LinkEnd, b: LinkEnd, lane: number | undefined) => {
    const pts = orthogonalPoints(a, b, lane);
    return pts.slice(1).map((p, i) => [pts[i]?.[0] ?? 0, pts[i]?.[1] ?? 0, p[0], p[1]] as const);
  };

  /** Whether two routes share a stretch of line or cross each other. */
  const touch = (p: ReturnType<typeof segments>, q: ReturnType<typeof segments>) =>
    p.some(([ax1, ay1, ax2, ay2]) =>
      q.some(([bx1, by1, bx2, by2]) => {
        const aH = ay1 === ay2;
        const bH = by1 === by2;
        if (aH && bH)
          return (
            ay1 === by1 && Math.min(ax1, ax2) < Math.max(bx1, bx2) && Math.min(bx1, bx2) < Math.max(ax1, ax2)
          );
        if (!aH && !bH)
          return (
            ax1 === bx1 && Math.min(ay1, ay2) < Math.max(by1, by2) && Math.min(by1, by2) < Math.max(ay1, ay2)
          );
        const [hx1, hy, hx2] = aH ? [ax1, ay1, ax2] : [bx1, by1, bx2];
        const [vx, vy1, vy2] = aH ? [bx1, by1, by2] : [ax1, ay1, ay2];
        return (
          vx > Math.min(hx1, hx2) &&
          vx < Math.max(hx1, hx2) &&
          hy > Math.min(vy1, vy2) &&
          hy < Math.max(vy1, vy2)
        );
      }),
    );

  it('keeps the lane of a link that runs alone and gives none to a straight drop', () => {
    const lone: [LinkEnd, LinkEnd] = [down(400, 100), up(200, 300)];
    const straight: [LinkEnd, LinkEnd] = [down(600, 100), up(600, 300)];
    expect(assignLanes([lone, straight])).toEqual([200, undefined]);
  });

  it('gives two links from one node to two nodes on its lower left a lane each, without crossing', () => {
    // A node above, two pins; two nodes below and to the left, the far one and the near one.
    const far: [LinkEnd, LinkEnd] = [down(400, 100), up(100, 300)];
    const near: [LinkEnd, LinkEnd] = [down(420, 100), up(260, 300)];
    const [farLane, nearLane] = assignLanes([far, near]);
    expect(farLane).not.toBe(nearLane);
    expect(touch(segments(...far, farLane), segments(...near, nearLane))).toBe(false);
    // Routed alone they would share the run from x 260 to x 400.
    expect(touch(segments(...far, undefined), segments(...near, undefined))).toBe(true);
  });

  it('does not move links whose runs sit on one lane but never meet', () => {
    const left: [LinkEnd, LinkEnd] = [down(200, 100), up(100, 300)];
    const right: [LinkEnd, LinkEnd] = [down(600, 100), up(700, 300)];
    expect(assignLanes([left, right])).toEqual([200, 200]);
  });

  it('keeps every lane on the grid and between the two rows', () => {
    const links: [LinkEnd, LinkEnd][] = [
      [down(400, 100), up(100, 300)],
      [down(420, 100), up(200, 300)],
      [down(440, 100), up(300, 300)],
    ];
    const lanes = assignLanes(links);
    expect(new Set(lanes).size).toBe(3);
    for (const lane of lanes) {
      expect((lane ?? 0) % 20).toBe(0);
      expect(lane).toBeGreaterThanOrEqual(120);
      expect(lane).toBeLessThanOrEqual(280);
    }
  });

  it('spreads links that leave and arrive on the same side away from the nodes', () => {
    const a: [LinkEnd, LinkEnd] = [down(100, 100), down(400, 100)];
    const b: [LinkEnd, LinkEnd] = [down(140, 100), down(360, 100)];
    const lanes = assignLanes([a, b]);
    expect(new Set(lanes).size).toBe(2);
    for (const lane of lanes) expect(lane).toBeGreaterThanOrEqual(120);
  });

  it('spreads overlapping vertical lanes between left and right pins without crossing', () => {
    const right = (x: number, y: number): LinkEnd => ({ x, y, edge: 'right' });
    const left = (x: number, y: number): LinkEnd => ({ x, y, edge: 'left' });
    const upper: [LinkEnd, LinkEnd] = [right(240, 120), left(440, 260)];
    const lower: [LinkEnd, LinkEnd] = [right(240, 160), left(440, 340)];
    const [upperLane, lowerLane] = assignLanes([upper, lower]);
    expect(upperLane).not.toBe(lowerLane);
    expect(touch(segments(...upper, upperLane), segments(...lower, lowerLane))).toBe(false);
    // Routed alone they would share the vertical run at x 340 from y 160 to y 260.
    expect(touch(segments(...upper, undefined), segments(...lower, undefined))).toBe(true);
  });

  it('resolves collisions across mixed grow directions and adjacent-lane spillover', () => {
    const mixed = assignLanes([
      [up(100, 200), up(400, 200)],
      [down(120, 80), up(380, 280)],
    ]);
    expect(mixed[0]).not.toBe(mixed[1]);

    const spillover = assignLanes([
      [down(100, 100), up(400, 300)],
      [down(120, 100), up(380, 300)],
      [down(140, 100), up(360, 300)],
      [down(100, 80), up(400, 280)],
    ]);
    expect(new Set(spillover).size).toBe(4);
  });
});
