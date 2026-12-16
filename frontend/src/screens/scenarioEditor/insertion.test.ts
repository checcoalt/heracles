import { describe, expect, it } from 'vitest';
import { nearestFreeSlot, nextNodeName, snapToGrid, type Rect } from './insertion';

const CARD = { width: 240, height: 80 };

/** Whether two boxes overlap or come closer than `gap`. */
function tooClose(a: Rect, b: Rect, gap: number): boolean {
  return (
    a.x < b.x + b.width + gap &&
    b.x < a.x + a.width + gap &&
    a.y < b.y + b.height + gap &&
    b.y < a.y + a.height + gap
  );
}

describe('nextNodeName', () => {
  it('starts at 1', () => {
    expect(nextNodeName('plc', [])).toBe('plc-1');
  });

  it('takes the next free number', () => {
    expect(nextNodeName('plc', ['plc-1'])).toBe('plc-2');
  });

  it('fills a gap left by a deleted node', () => {
    expect(nextNodeName('plc', ['plc-1', 'plc-3'])).toBe('plc-2');
  });

  it('ignores names of other types that share a prefix', () => {
    expect(nextNodeName('plc', ['plc-10', 'plcx-1', 'modbus-plc-1'])).toBe('plc-1');
  });
});

describe('snapToGrid', () => {
  it('rounds both axes to the nearest grid multiple', () => {
    expect(snapToGrid({ x: 29, y: 31 })).toEqual({ x: 20, y: 40 });
    expect(snapToGrid({ x: -9, y: -11 })).toEqual({ x: 0, y: -20 });
  });

  it('takes another grid step', () => {
    expect(snapToGrid({ x: 26, y: 24 }, 10)).toEqual({ x: 30, y: 20 });
  });
});

describe('nearestFreeSlot', () => {
  it('keeps the wanted place, snapped, on an empty canvas', () => {
    expect(nearestFreeSlot({ x: 103, y: 47 }, [], CARD)).toEqual({ x: 100, y: 40 });
  });

  it('moves off a node in the way by the smallest step that clears it with a gap', () => {
    const taken: Rect = { x: 0, y: 0, ...CARD };
    const p = nearestFreeSlot({ x: 0, y: 0 }, [taken], CARD);
    // Above or below by height plus one grid step is the nearest free place.
    expect(Math.abs(p.y)).toBe(100);
    expect(p.x).toBe(0);
    expect(tooClose({ ...p, ...CARD }, taken, 20)).toBe(false);
  });

  it('never overlaps any of several nodes, and stays on the grid', () => {
    const taken: Rect[] = [];
    for (let i = 0; i < 12; i++) {
      const p = nearestFreeSlot({ x: 500, y: 300 }, taken, CARD);
      expect(p.x % 20).toBe(0);
      expect(p.y % 20).toBe(0);
      for (const r of taken) expect(tooClose({ ...p, ...CARD }, r, 20)).toBe(false);
      taken.push({ ...p, ...CARD });
    }
  });

  it('honors a gap of zero, so boxes may touch', () => {
    const taken: Rect = { x: 0, y: 0, ...CARD };
    const p = nearestFreeSlot({ x: 0, y: 0 }, [taken], CARD, 20, 0);
    expect(Math.abs(p.y)).toBe(80);
  });

  it('prefers a closer place on the next ring to a corner of this one', () => {
    // Every cell up to three steps away is taken except one corner, 85 px off; the fourth ring
    // has places 80 px off.
    const cells: Rect[] = [];
    for (let i = -3; i <= 3; i++)
      for (let j = -3; j <= 3; j++)
        if (i !== 3 || j !== 3) cells.push({ x: i * 20, y: j * 20, width: 20, height: 20 });
    const p = nearestFreeSlot({ x: 0, y: 0 }, cells, { width: 20, height: 20 }, 20, 0);
    expect(Math.hypot(p.x, p.y)).toBe(80);
  });

  it('goes below everything when the search finds no room', () => {
    const huge: Rect = { x: -100_000, y: -100_000, width: 200_000, height: 150_000 };
    const p = nearestFreeSlot({ x: 0, y: 0 }, [huge], CARD);
    expect(p).toEqual({ x: 0, y: 50_020 });
  });
});
