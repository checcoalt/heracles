import { act, renderHook } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { linkKey } from './links';
import type { CanvasModel } from './model';
import { SAMPLE_MODEL } from './sampleModel';
import { clearClipboard, hasClip, useCanvas } from './useCanvas';

const EMPTY: CanvasModel = { nodes: [], links: [], buses: [], drawings: [] };
const [first, second] = SAMPLE_MODEL.nodes;
if (!first || !second) throw new Error('the sample has no nodes');

const canvasOf = (model: CanvasModel, zoom?: number) =>
  renderHook(() => useCanvas(model, 'swat-s1', zoom)).result;

/** A new node of the first one's kind. */
const added = (id: string, name: string) => ({ ...first, node: { ...first.node, id, name } });

describe('the opening view', () => {
  it('shows the whole content once the size of the view is known, and stays as it is after', () => {
    const canvas = canvasOf({ ...EMPTY, nodes: [{ ...first, x: 3000, y: 2000 }] });
    act(() => {
      canvas.current.setViewSize([1000, 600]);
    });
    // The 240 x 80 card in the middle, never larger than 100 percent.
    expect(canvas.current.viewport.get()).toEqual({ zoom: 1, x: 2620, y: 1740 });
    act(() => {
      canvas.current.setViewSize([500, 600]);
    });
    expect(canvas.current.viewport.get()).toEqual({ zoom: 1, x: 2620, y: 1740 });
  });

  it('zooms out for a content larger than the view', () => {
    const canvas = canvasOf({ ...EMPTY, nodes: [first, { ...second, x: first.x + 3000 }] });
    act(() => {
      canvas.current.setViewSize([1000, 600]);
    });
    expect(canvas.current.viewport.get().zoom).toBeLessThan(0.5);
  });

  it('counts the CAN buses, with their labels, as Fit does', () => {
    const bus = { id: 'b1', name: 'can-9', x: 3000, y: 2000, width: 240, members: [] };
    const canvas = canvasOf({ ...EMPTY, buses: [bus] });
    act(() => {
      canvas.current.setViewSize([1000, 600]);
    });
    const shown = { zoom: 1, x: 2620, y: 1720 };
    expect(canvas.current.viewport.get()).toEqual(shown);
    act(() => {
      canvas.current.zoomTo(2);
      canvas.current.fit();
    });
    expect(canvas.current.viewport.get()).toEqual(shown);
  });

  it('is 100 percent from the origin for an empty scenario, and the start zoom when one is given', () => {
    const empty = canvasOf(EMPTY);
    const zoomed = canvasOf(SAMPLE_MODEL, 0.5);
    act(() => {
      empty.current.setViewSize([1000, 600]);
      zoomed.current.setViewSize([300, 200]);
    });
    expect(empty.current.viewport.get()).toEqual({ zoom: 1, x: 0, y: 0 });
    expect(zoomed.current.viewport.get()).toEqual({ zoom: 0.5, x: 0, y: 0 });
  });
});

describe('the selection', () => {
  it('drops what an undo took away, and has it again after a redo', () => {
    const canvas = canvasOf(SAMPLE_MODEL);
    act(() => {
      canvas.current.select({ nodes: [first.node.name] });
    });
    act(() => {
      canvas.current.duplicate();
    });
    const pasted = canvas.current.selection;
    expect(pasted.nodes).toHaveLength(1);
    act(() => {
      canvas.current.undo();
    });
    expect(canvas.current.selection.nodes).toEqual([]);
    act(() => {
      canvas.current.redo();
    });
    expect(canvas.current.selection).toEqual(pasted);
  });

  it('takes the buses too, and deletes them with the rest', () => {
    const canvas = canvasOf(SAMPLE_MODEL);
    act(() => {
      canvas.current.selectAll();
    });
    expect(canvas.current.selection.buses).toEqual(SAMPLE_MODEL.buses.map((b) => b.name));
    act(() => {
      canvas.current.deleteSelection();
    });
    expect(canvas.current.model.buses).toEqual([]);
  });
});

describe('paste', () => {
  it('puts each paste past the one before', () => {
    clearClipboard();
    const canvas = canvasOf({ ...EMPTY, nodes: [first] });
    act(() => {
      canvas.current.selectAll();
    });
    act(() => {
      canvas.current.copy();
    });
    for (let i = 0; i < 2; i++)
      act(() => {
        canvas.current.paste();
      });
    expect(canvas.current.model.nodes.map((n) => [n.x - first.x, n.y - first.y])).toEqual([
      [0, 0],
      [40, 40],
      [80, 80],
    ]);
  });

  it('says in the history what was duplicated, drawings alone included', () => {
    const canvas = canvasOf(SAMPLE_MODEL);
    const [drawing] = SAMPLE_MODEL.drawings;
    act(() => {
      canvas.current.duplicate({ nodes: [], buses: [], drawings: [drawing?.id ?? ''] });
    });
    expect(canvas.current.undoLabel).toBe('Undo duplicate of 1 drawing');
    act(() => {
      canvas.current.duplicate({ nodes: ['plc-1', 'ecu-1'], buses: ['can-a'], drawings: [] });
    });
    expect(canvas.current.undoLabel).toBe('Undo duplicate of 2 nodes');
  });

  it('keeps what was copied when only a bus is', () => {
    clearClipboard();
    const canvas = canvasOf(SAMPLE_MODEL);
    act(() => {
      canvas.current.copy({ nodes: [first.node.name], buses: [], drawings: [] });
    });
    act(() => {
      canvas.current.copy({ nodes: [], buses: ['can-a'], drawings: [] });
    });
    expect(hasClip()).toBe(true);
  });
});

describe('deleteSelection', () => {
  const area = { kind: 'area', color: 'blue', label: '', x: 0, y: 0, width: 80, height: 80 } as const;
  const model: CanvasModel = {
    ...SAMPLE_MODEL,
    drawings: [
      { ...area, id: 'free' },
      { ...area, id: 'kept', locked: true },
    ],
  };

  it('keeps the locked drawings', () => {
    const canvas = canvasOf(model);
    act(() => {
      canvas.current.selectAll();
    });
    act(() => {
      canvas.current.deleteSelection();
    });
    expect(canvas.current.model.nodes).toEqual([]);
    expect(canvas.current.model.drawings.map((d) => d.id)).toEqual(['kept']);
  });

  it('makes no undo step when nothing selected can go', () => {
    const canvas = canvasOf(model);
    act(() => {
      canvas.current.deleteSelection({ nodes: ['gone'], buses: [], drawings: ['kept'] });
    });
    expect(canvas.current.undoLabel).toBeUndefined();
  });
});

describe('paste', () => {
  it('takes back the bus it brought with its nodes in one step', () => {
    const canvas = canvasOf(SAMPLE_MODEL);
    act(() => {
      canvas.current.copy({ nodes: ['plc-1', 'ecu-1'], buses: [], drawings: [] });
    });
    act(() => {
      canvas.current.paste();
    });
    expect(canvas.current.model.buses.map((b) => b.name)).toEqual(['can-a', 'can-a-2']);
    expect(canvas.current.undoLabel).toBe('Undo paste of 2 nodes');
    act(() => {
      canvas.current.undo();
    });
    expect(canvas.current.model).toEqual(SAMPLE_MODEL);
    act(() => {
      canvas.current.redo();
    });
    expect(canvas.current.model.buses[1]?.members.map((m) => m.node)).toEqual(['plc-2', 'ecu-2']);
  });
});

describe('undoAdd', () => {
  it('undoes the addition while it is the latest step, and can be redone', () => {
    const canvas = canvasOf(SAMPLE_MODEL);
    const node = added('n1', 'plc-9');
    act(() => {
      canvas.current.addNode(node);
    });
    act(() => {
      canvas.current.undoAdd(node);
    });
    expect(canvas.current.model).toBe(SAMPLE_MODEL);
    expect(canvas.current.undoLabel).toBeUndefined();
    expect(canvas.current.redoLabel).toBe('Redo add of plc-9');
  });

  it('takes out only what it added after other edits, by its new name', () => {
    const canvas = canvasOf(SAMPLE_MODEL);
    const node = added('n1', 'plc-9');
    act(() => {
      canvas.current.addNode(node);
      canvas.current.saveNode('plc-9', { ...node.node, name: 'pump' });
      canvas.current.addNode(added('n2', 'plc-9'));
    });
    act(() => {
      canvas.current.undoAdd(node);
    });
    expect(canvas.current.model.nodes.map((n) => n.node.id).slice(-1)).toEqual(['n2']);
    expect(canvas.current.model.nodes).toHaveLength(SAMPLE_MODEL.nodes.length + 1);
    expect(canvas.current.undoLabel).toBe('Undo delete of pump');
  });

  it('takes back a bus by its new name, and does nothing once the addition is gone', () => {
    const canvas = canvasOf(SAMPLE_MODEL);
    const bus = { id: 'b1', name: 'can-9', x: 0, y: 0, width: 240, members: [] };
    act(() => {
      canvas.current.addBus(bus);
      canvas.current.saveBus('can-9', { name: 'can-b', bitrate: undefined, members: [] });
      canvas.current.addBus({ ...bus, id: 'b2' });
    });
    act(() => {
      canvas.current.undoAdd(bus);
    });
    expect(canvas.current.model.buses).toEqual([...SAMPLE_MODEL.buses, { ...bus, id: 'b2' }]);
    act(() => {
      canvas.current.undoAdd(bus);
    });
    expect(canvas.current.undoLabel).toBe('Undo delete of can-b');
  });
});

describe('saveNode', () => {
  it('saves a node with the conditioning of its links as one undo step', () => {
    const canvas = canvasOf(SAMPLE_MODEL);
    const links = SAMPLE_MODEL.links.filter((l) => l.a.node === first.node.name).slice(0, 2);
    expect(links.length).toBeGreaterThan(0);
    act(() => {
      canvas.current.saveNode(
        first.node.name,
        { ...first.node, name: 'renamed' },
        links.map((l) => ({ key: linkKey(l), aToB: { delayMs: 20 }, bToA: {} })),
      );
    });
    expect(
      canvas.current.model.links.filter((l) => l.a.node === 'renamed' && l.aToB?.delayMs === 20),
    ).toHaveLength(links.length);
    act(() => {
      canvas.current.undo();
    });
    expect(canvas.current.model).toBe(SAMPLE_MODEL);
  });
});

describe('link', () => {
  it('creates the ports both ends lack, all in one undo step', () => {
    const bare = (name: string, x: number) => ({ node: { ...first.node, name, interfaces: [] }, x, y: 0 });
    const model = { ...EMPTY, nodes: [bare('a', 0), bare('b', 600)] };
    const canvas = canvasOf(model);
    act(() => {
      canvas.current.link({ node: 'a', iface: 'eth1', medium: 'ethernet' }, 'b');
    });
    expect(canvas.current.model.nodes.map((n) => n.node.interfaces)).toEqual([
      [{ name: 'eth1', medium: 'ethernet', edge: 'right' }],
      [{ name: 'eth1', medium: 'ethernet', edge: 'left' }],
    ]);
    expect(canvas.current.model.links).toEqual([
      { a: { node: 'a', iface: 'eth1' }, b: { node: 'b', iface: 'eth1' } },
    ]);
    act(() => {
      canvas.current.undo();
    });
    expect(canvas.current.model).toBe(model);
  });
});
