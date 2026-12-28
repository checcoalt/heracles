import { describe, expect, it } from 'vitest';
import type { Drawing } from '../drawings/types';
import { moveBy, movedWith } from './moving';
import { SAMPLE_MODEL } from './sampleModel';
import { EMPTY } from './selection';

const AREA: Drawing = {
  id: 'area',
  kind: 'area',
  color: 'blue',
  label: '',
  x: 0,
  y: 0,
  width: 400,
  height: 400,
};
const PINNED: Drawing = {
  id: 'pinned',
  kind: 'note',
  color: 'red',
  text: '',
  x: 900,
  y: 0,
  width: 40,
  height: 40,
  locked: true,
};
const model = { ...SAMPLE_MODEL, drawings: [AREA, PINNED] };
const boxes = [
  { name: 'plc-1', x: 40, y: 40, width: 240, height: 80 },
  { name: 'can-a', x: 40, y: 200, width: 100, height: 40 },
  { name: 'hmi-1', x: 390, y: 40, width: 240, height: 80 },
];

describe('movedWith', () => {
  it('takes along what lies wholly inside a selected area, and leaves a locked drawing', () => {
    expect(movedWith(model, { ...EMPTY, drawings: ['area', 'pinned'] }, boxes)).toEqual({
      nodes: ['plc-1'],
      buses: ['can-a'],
      drawings: ['area'],
    });
    expect(movedWith(model, { ...EMPTY, nodes: ['hmi-1'] }, boxes)).toEqual({ ...EMPTY, nodes: ['hmi-1'] });
  });
});

describe('a flow with a middle of its own', () => {
  const flow = (over: object = {}): Drawing => ({
    id: 'flow',
    kind: 'flow',
    color: 'red',
    label: '',
    from: { node: 'plc-1', side: 'right' },
    to: { node: 'hmi-1', side: 'left' },
    mid: 300,
    ...over,
  });
  it('leaves the free end of a flow not selected where it is, as its node moves', () => {
    const loose = flow({ to: { x: 500, y: 0 } });
    expect(moveBy({ ...model, drawings: [loose] }, { ...EMPTY, nodes: ['plc-1'] }, 20, 60).drawings).toEqual([
      loose,
    ]);
  });

  const midAfter = (d: Drawing, what: Partial<typeof EMPTY>) => {
    const [moved] = moveBy({ ...model, drawings: [d] }, { ...EMPTY, ...what }, 20, 60).drawings;
    return moved?.kind === 'flow' ? moved.mid : undefined;
  };

  it('keeps its shape when both ends move, selected or not, and its middle when one does', () => {
    const both = ['plc-1', 'hmi-1'];
    expect(midAfter(flow(), { nodes: both })).toBe(320);
    expect(midAfter(flow(), { nodes: both, drawings: ['flow'] })).toBe(320);
    expect(midAfter(flow(), { nodes: ['plc-1'] })).toBe(300);
    expect(midAfter(flow(), { drawings: ['flow'] })).toBe(300);
    expect(midAfter(flow({ to: { x: 500, y: 0 } }), { nodes: ['plc-1'], drawings: ['flow'] })).toBe(320);
    expect(midAfter(flow({ mid: undefined }), { nodes: both })).toBeUndefined();
  });
});

describe('moveBy', () => {
  it('moves only what it is given', () => {
    const moved = moveBy(model, { nodes: ['plc-1'], buses: ['can-a'], drawings: ['area'] }, 20, -40);
    const at = (m: typeof model, name: string) => {
      const n = m.nodes.find((x) => x.node.name === name) ?? m.buses.find((b) => b.name === name);
      return [n?.x ?? NaN, n?.y ?? NaN];
    };
    const [x = 0, y = 0] = at(model, 'plc-1');
    expect(at(moved as typeof model, 'plc-1')).toEqual([x + 20, y - 40]);
    expect(at(moved as typeof model, 'hmi-1')).toEqual(at(model, 'hmi-1'));
    expect(moved.buses.find((b) => b.name === 'can-a')?.x).toBe(
      (model.buses.find((b) => b.name === 'can-a')?.x ?? 0) + 20,
    );
    expect(moved.drawings).toEqual([{ ...AREA, x: 20, y: -40 }, PINNED]);
  });
});
