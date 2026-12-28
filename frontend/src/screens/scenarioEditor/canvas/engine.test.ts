import { describe, expect, it } from 'vitest';
import { align, distribute } from './align';
import {
  HISTORY_LIMIT,
  commit,
  live,
  redo,
  redoLabel,
  replace,
  settle,
  start,
  undo,
  undoLabel,
} from './history';
import {
  EMPTY,
  boxSelect,
  combine,
  count,
  isSelected,
  nearestInDirection,
  readingOrder,
  rectBetween,
  itemsWord,
  selectionLabel,
  type Item,
} from './selection';

const node = (id: string, x: number, y: number): Item => ({
  id,
  kind: 'node',
  box: { x, y, width: 240, height: 80 },
});

describe('selection', () => {
  const items: Item[] = [
    node('plc-1', 40, 60),
    node('hmi-1', 300, 60),
    node('lit-101', 40, 260),
    { id: 'note', kind: 'drawing', box: { x: 600, y: 60, width: 200, height: 100 } },
  ];

  it('takes what lies wholly inside the box, from any starting corner', () => {
    expect(boxSelect(items, rectBetween([560, 360], [20, 40]))).toEqual({
      nodes: ['plc-1', 'hmi-1', 'lit-101'],
      buses: [],
      drawings: [],
    });
    expect(boxSelect(items, rectBetween([20, 40], [500, 160]))).toEqual({
      nodes: ['plc-1'],
      buses: [],
      drawings: [],
    });
  });

  it('adds with Shift and toggles with Ctrl', () => {
    const cur = { nodes: ['plc-1'], buses: [], drawings: [] };
    expect(combine(cur, { nodes: ['plc-1', 'hmi-1'], buses: [], drawings: [] }, 'add').nodes).toEqual([
      'plc-1',
      'hmi-1',
    ]);
    expect(combine(cur, { nodes: ['plc-1', 'hmi-1'], buses: [], drawings: [] }, 'toggle').nodes).toEqual([
      'hmi-1',
    ]);
    expect(combine(cur, EMPTY, 'replace')).toBe(EMPTY);
  });

  it('counts and names the selection in words', () => {
    const sel = { nodes: ['plc-1', 'hmi-1'], buses: [], drawings: ['note'] };
    expect(count(sel)).toBe(3);
    expect(isSelected(sel, { id: 'note', kind: 'drawing' })).toBe(true);
    expect(selectionLabel(sel)).toBe('2 nodes and 1 drawing selected');
    expect(selectionLabel({ nodes: ['a'], buses: [], drawings: [] })).toBe('1 node selected');
  });

  it('names a selection with buses in it, and what the history calls it', () => {
    const sel = { nodes: ['plc-1', 'hmi-1'], buses: ['can-a'], drawings: ['note'] };
    expect(selectionLabel(sel)).toBe('2 nodes, 1 bus and 1 drawing selected');
    expect(itemsWord(sel)).toBe('4 items');
    expect(itemsWord({ ...EMPTY, buses: ['can-a'] })).toBe('can-a');
    expect(itemsWord({ ...EMPTY, nodes: ['a', 'b'] })).toBe('2 nodes');
    expect(itemsWord({ ...EMPTY, drawings: ['x'] })).toBe('1 drawing');
  });

  it('orders items as a page is read: rows from the top, left to right in a row', () => {
    const note: Item = { id: 'note', kind: 'drawing', box: { x: 600, y: 90, width: 200, height: 100 } };
    const skewed = [node('b', 300, 70), node('c', 40, 260), node('a', 40, 60), note];
    expect(readingOrder(skewed).map((i) => i.id)).toEqual(['a', 'b', 'note', 'c']);
  });

  it('finds the nearest item that way, ignoring those off to the side', () => {
    const from = { x: 40, y: 60, width: 240, height: 80 };
    expect(nearestInDirection(from, items.slice(1), 'right')?.id).toBe('hmi-1');
    expect(nearestInDirection(from, items.slice(1), 'down')?.id).toBe('lit-101');
    expect(nearestInDirection(from, items.slice(1), 'left')).toBeUndefined();
  });
});

describe('align and distribute', () => {
  const boxes = [
    { id: 'a', box: { x: 40, y: 60, width: 240, height: 80 } },
    { id: 'b', box: { x: 400, y: 120, width: 240, height: 80 } },
    { id: 'c', box: { x: 860, y: 80, width: 240, height: 80 } },
  ];

  it('aligns edges and centers on the group, on the grid', () => {
    expect(align(boxes, 'top').get('b')).toEqual([400, 60]);
    expect(align(boxes, 'bottom').get('a')).toEqual([40, 120]);
    expect(align(boxes, 'left').get('c')).toEqual([40, 80]);
    expect(align(boxes, 'right').get('a')).toEqual([860, 60]);
    expect(align(boxes, 'middle').get('a')).toEqual([40, 100]);
    expect(align(boxes, 'center').get('a')).toEqual([460, 60]);
    expect(align(boxes.slice(0, 1), 'left').size).toBe(0);
  });

  it('spaces three or more evenly, keeping the ends', () => {
    const d = distribute(boxes, 'horizontal');
    expect(d.get('a')).toEqual([40, 60]);
    expect(d.get('b')).toEqual([460, 120]);
    expect(d.get('c')).toEqual([860, 80]);
    expect(distribute(boxes.slice(0, 2), 'vertical').size).toBe(0);
  });
});

describe('history', () => {
  it('undoes and redoes with labels, and drops the redo steps on a new edit', () => {
    let h = start(0);
    h = commit(h, 1, 'move of plc-1');
    h = commit(h, 2, 'paste of 2 nodes');
    expect(undoLabel(h)).toBe('Undo paste of 2 nodes');
    h = undo(h);
    expect(h.present).toBe(1);
    expect(redoLabel(h)).toBe('Redo paste of 2 nodes');
    h = redo(h);
    expect(h.present).toBe(2);
    h = undo(h);
    h = commit(h, 5, 'delete of hmi-1');
    expect(h.future).toEqual([]);
    expect(redoLabel(h)).toBeUndefined();
  });

  it('settles the live changes of a gesture into one step from where it began', () => {
    let h = start(0);
    h = live(h, 1);
    h = live(h, 2);
    expect(h.past).toEqual([]);
    h = settle(h, 'move of note');
    expect(h.past).toEqual([{ state: 0, label: 'move of note' }]);
    expect(h.base).toBeUndefined();
    expect(settle(h, 'nothing')).toBe(h);
    expect(undo(h).present).toBe(0);
  });

  it('makes no step of a gesture that ends where it began', () => {
    const before = { at: [0, 0] };
    const h = settle(live(live(start(before), { at: [20, 0] }), { at: [0, 0] }), 'move of note');
    expect(h).toEqual(start(before));
    expect(h.present).toBe(before);
  });

  it('keeps the last 100 steps, ignores no-op edits and live replacements', () => {
    let h = start(0);
    for (let i = 1; i <= HISTORY_LIMIT + 5; i++) h = commit(h, i, `step ${String(i)}`);
    expect(h.past).toHaveLength(HISTORY_LIMIT);
    expect(commit(h, h.present, 'nothing')).toBe(h);
    expect(replace(h, 999).past).toBe(h.past);
    expect(undo(start(0))).toEqual(start(0));
  });
});
