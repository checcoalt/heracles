import { describe, expect, it } from 'vitest';
import {
  assignLanes,
  GRID,
  linkPath,
  orthogonalPoints,
  roundedPath,
  slotXs,
  visiblePins,
  type LinkEnd,
} from './geometry';

describe('slotXs', () => {
  it('centers the slots on the edge, one grid step apart, on grid multiples', () => {
    expect(slotXs(1, 240)).toEqual([120]);
    expect(slotXs(2, 240)).toEqual([100, 120]);
    expect(slotXs(4, 240)).toEqual([80, 100, 120, 140]);
    expect(slotXs(3, 80)).toEqual([20, 40, 60]);
    expect(slotXs(0, 240)).toEqual([]);
    for (const x of slotXs(7, 240)) expect(x % GRID).toBe(0);
  });
});

describe('visiblePins', () => {
  it('folds the pins past the edge capacity into the last slot', () => {
    expect(visiblePins([1, 2, 3], 'symbol')).toEqual({ shown: [1, 2, 3], more: 0 });
    expect(visiblePins([1, 2, 3, 4, 5], 'symbol')).toEqual({ shown: [1, 2], more: 3 });
    expect(visiblePins([1, 2, 3, 4, 5, 6, 7], 'card')).toEqual({ shown: [1, 2, 3, 4, 5, 6, 7], more: 0 });
    expect(visiblePins([1, 2, 3, 4, 5, 6, 7, 8], 'card').more).toBe(2);
  });
});

describe('orthogonalPoints', () => {
  it('is straight between aligned pins that face each other', () => {
    expect(orthogonalPoints({ x: 430, y: 140, edge: 'bottom' }, { x: 430, y: 260, edge: 'top' })).toEqual([
      [430, 140],
      [430, 260],
    ]);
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
        if (aH === bH) return false;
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
});
