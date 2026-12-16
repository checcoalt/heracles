import { describe, expect, it } from 'vitest';
import {
  MIN_SIZE,
  carriedBy,
  fitAround,
  flowRoute,
  labelWidth,
  moveDrawing,
  nearestSide,
  nodeAt,
  canReorder,
  paintOrder,
  reorder,
  resizeBox,
  settle,
  stepResize,
  midpointAlong,
} from './drawGeometry';
import type { AreaDrawing, Drawing, FlowDrawing, NodeBox } from './types';

const area = (id: string, x: number, y: number, width: number, height: number): AreaDrawing => ({
  id,
  kind: 'area',
  color: 'blue',
  label: id,
  x,
  y,
  width,
  height,
});

const PLC_BOX: NodeBox = { name: 'plc-1', x: 40, y: 60, width: 240, height: 80 };
const NODES: NodeBox[] = [PLC_BOX, { name: 'hmi-1', x: 400, y: 60, width: 240, height: 80 }];

describe('paintOrder', () => {
  it('paints by layer, smaller areas over larger ones, otherwise in the given order', () => {
    const drawings: Drawing[] = [
      { id: 'n', kind: 'note', color: 'neutral', text: '', x: 0, y: 0, width: 40, height: 40 },
      area('big', 0, 0, 400, 400),
      { id: 'f', kind: 'flow', color: 'red', label: '', from: { x: 0, y: 0 }, to: { x: 40, y: 0 } },
      area('small', 0, 0, 100, 100),
      {
        id: 'i',
        kind: 'image',
        color: 'neutral',
        path: 'p.png',
        src: '',
        alt: '',
        x: 0,
        y: 0,
        width: 40,
        height: 40,
      },
      { id: 'l', kind: 'label', color: 'neutral', text: 'x', x: 0, y: 0, width: 80, height: 40 },
    ];
    expect(paintOrder(drawings).map((d) => d.id)).toEqual(['i', 'big', 'small', 'f', 'n', 'l']);
  });
});

describe('reorder', () => {
  const notes: Drawing[] = [
    { id: 'n1', kind: 'note', color: 'neutral', text: '', x: 0, y: 0, width: 40, height: 40 },
    area('a', 0, 0, 40, 40),
    { id: 'n2', kind: 'note', color: 'neutral', text: '', x: 0, y: 0, width: 40, height: 40 },
  ];

  it('swaps only with the next or previous drawing of the same kind', () => {
    expect(reorder(notes, 'n1', 1).map((d) => d.id)).toEqual(['n2', 'a', 'n1']);
    expect(canReorder(notes, 'n2', 1)).toBe(false);
    expect(canReorder(notes, 'a', 1)).toBe(false);
  });
});

describe('flowRoute', () => {
  it('leaves a node side and runs its middle segment on the grid lane halfway', () => {
    const flow: FlowDrawing = {
      id: 'f',
      kind: 'flow',
      color: 'red',
      label: '',
      from: { node: 'plc-1', side: 'right' },
      to: { node: 'hmi-1', side: 'left' },
    };
    expect(flowRoute(flow, NODES)).toEqual({
      axis: 'x',
      points: [
        [280, 100],
        [340, 100],
        [340, 100],
        [400, 100],
      ],
    });
  });

  it('runs vertically from a top or bottom side and honors a dragged middle', () => {
    const flow: FlowDrawing = {
      id: 'f',
      kind: 'flow',
      color: 'red',
      label: '',
      from: { node: 'plc-1', side: 'bottom' },
      to: { x: 520, y: 300 },
      mid: 220,
    };
    expect(flowRoute(flow, NODES)?.points).toEqual([
      [160, 140],
      [160, 220],
      [520, 220],
      [520, 300],
    ]);
  });

  it('has no route when an attached node is gone', () => {
    const flow: FlowDrawing = {
      id: 'f',
      kind: 'flow',
      color: 'red',
      label: '',
      from: { node: 'gone', side: 'top' },
      to: { x: 0, y: 0 },
    };
    expect(flowRoute(flow, NODES)).toBeUndefined();
  });
});

describe('anchors', () => {
  it('finds the node under a point and the side whose middle is nearest', () => {
    expect(nodeAt(NODES, [420, 70])?.name).toBe('hmi-1');
    expect(nodeAt(NODES, [300, 70])).toBeUndefined();
    expect(nearestSide(PLC_BOX, [270, 100])).toBe('right');
    expect(nearestSide(PLC_BOX, [150, 62])).toBe('top');
  });
});

describe('carriedBy', () => {
  it('carries what lies wholly inside, but not flows attached to nodes', () => {
    const outer = area('outer', 20, 20, 300, 200);
    const inner = area('inner', 40, 40, 100, 60);
    const across = area('across', 200, 40, 300, 60);
    const attached: FlowDrawing = {
      id: 'att',
      kind: 'flow',
      color: 'red',
      label: '',
      from: { node: 'plc-1', side: 'bottom' },
      to: { x: 160, y: 200 },
    };
    const free: FlowDrawing = { ...attached, id: 'free', from: { x: 60, y: 180 } };
    const carried = carriedBy(outer, [outer, inner, across, attached, free], NODES);
    expect(carried).toEqual({ drawings: ['inner', 'free'], nodes: ['plc-1'] });
  });
});

describe('moveDrawing', () => {
  it('moves boxes, line ends and a free flow with its middle, but not attached ends', () => {
    expect(moveDrawing(area('a', 0, 0, 40, 40), 20, 40)).toMatchObject({ x: 20, y: 40 });
    const flow: FlowDrawing = {
      id: 'f',
      kind: 'flow',
      color: 'red',
      label: '',
      from: { node: 'plc-1', side: 'right' },
      to: { x: 600, y: 300 },
      mid: 340,
    };
    expect(moveDrawing(flow, 20, 20)).toMatchObject({
      from: { node: 'plc-1', side: 'right' },
      to: { x: 620, y: 320 },
      mid: 360,
    });
  });
});

describe('resizeBox', () => {
  const start = { x: 100, y: 100, width: 200, height: 100 };

  it('moves only the dragged edges, snapped to the grid', () => {
    expect(resizeBox(start, 'se', 47, 13)).toEqual({ x: 100, y: 100, width: 240, height: 120 });
    expect(resizeBox(start, 'nw', 40, -20)).toEqual({ x: 140, y: 80, width: 160, height: 120 });
  });

  it('never shrinks below two grid steps', () => {
    expect(resizeBox(start, 'e', -500, 0).width).toBe(MIN_SIZE);
  });

  it('keeps the proportions with Shift and the center with Alt', () => {
    expect(resizeBox(start, 'e', 200, 0, { keepRatio: true })).toMatchObject({ width: 400, height: 200 });
    expect(resizeBox(start, 'e', 40, 0, { fromCenter: true })).toEqual({
      x: 60,
      y: 100,
      width: 280,
      height: 100,
    });
  });

  it('grows by grid steps from the keyboard', () => {
    expect(stepResize(start, 1, -10)).toEqual({ ...start, width: 220, height: MIN_SIZE });
  });
});

describe('fitAround', () => {
  it('wraps the boxes with a grid step of margin and room for the label on top', () => {
    expect(fitAround(NODES)).toEqual({ x: 20, y: 20, width: 640, height: 140 });
    expect(fitAround([])).toBeUndefined();
  });
});

describe('settle', () => {
  it('aligns to an edge within the tolerance and says where the guide runs', () => {
    const r = settle({ x: 404, y: 233, width: 240, height: 80 }, NODES);
    expect(r.x).toBe(400);
    expect(r.y).toBe(240);
    expect(r.guides).toContainEqual({ kind: 'align', axis: 'x', at: 400, from: 60, to: 313 });
  });

  it('snaps to the grid when nothing is near', () => {
    expect(settle({ x: 1009, y: 991, width: 40, height: 40 }, NODES)).toEqual({
      x: 1000,
      y: 1000,
      guides: [],
    });
  });

  it('evens the gaps between two neighbors in the row', () => {
    const left = { x: 0, y: 0, width: 100, height: 40 };
    const right = { x: 400, y: 0, width: 100, height: 40 };
    const r = settle({ x: 197, y: 0, width: 100, height: 40 }, [left, right]);
    expect(r.x).toBe(200);
    expect(r.guides.filter((g) => g.kind === 'gap')).toHaveLength(2);
  });
});

describe('labelWidth', () => {
  it('follows the longer line, on the grid, never narrower than four grid steps', () => {
    expect(labelWidth('10.10.0.0/24', 'VLAN 10')).toBe(120);
    expect(labelWidth('A')).toBe(80);
  });
});

describe('midpointAlong', () => {
  it('finds the point halfway along a bent line', () => {
    expect(
      midpointAlong([
        [0, 0],
        [100, 0],
      ]),
    ).toEqual([50, 0]);
    // 100 across then 100 down: halfway is the corner.
    expect(
      midpointAlong([
        [0, 0],
        [100, 0],
        [100, 100],
      ]),
    ).toEqual([100, 0]);
    // 40 across, 120 down, 40 across: halfway is 60 down the middle run.
    expect(
      midpointAlong([
        [0, 0],
        [40, 0],
        [40, 120],
        [80, 120],
      ]),
    ).toEqual([40, 60]);
    expect(midpointAlong([[5, 5]])).toEqual([5, 5]);
  });
});
