import { describe, expect, it } from 'vitest';
import type { PlacedNode } from '../topology/TopologyScene';
import { SAMPLE_LIBRARY } from '../sampleEditor';
import { nodeFromType, signalWires, usageByType } from './editorData';
import type { CanvasModel } from './useCanvas';

/** A placed node with the given output peers, one signal each. */
function node(name: string, peers: (string | undefined)[]): PlacedNode {
  return {
    x: 0,
    y: 0,
    node: {
      name,
      type: 'PLC Controller',
      interfaces: [],
      outputs: {
        total: peers.length,
        signals: peers.map((peer, i) => ({ name: `s${String(i)}`, ...(peer && { peer }) })),
      },
    },
  } as unknown as PlacedNode;
}

describe('signalWires', () => {
  it('groups the signals between two nodes into one wire, from writer to reader', () => {
    const model = {
      nodes: [node('rio1', ['plant', 'plant', undefined]), node('plant', ['rio1']), node('rio2', [])],
      links: [],
      buses: [],
      drawings: [],
    } as unknown as CanvasModel;
    expect(signalWires(model)).toEqual([
      { from: 'rio1', to: 'plant', count: 2 },
      { from: 'plant', to: 'rio1', count: 1 },
    ]);
  });
});

describe('usageByType', () => {
  it('tells apart two types that show the same name', () => {
    const [first] = SAMPLE_LIBRARY;
    if (!first) throw new Error('no sample type');
    const mine = { ...first, id: 'my-sensor' };
    const model: CanvasModel = {
      nodes: [nodeFromType(first, 's-1', [0, 0]), nodeFromType(mine, 's-2', [0, 200])],
      links: [],
      buses: [],
      drawings: [],
    };
    expect(usageByType(model, [first, mine])).toEqual({ [first.id]: ['s-1'], 'my-sensor': ['s-2'] });
  });
});
