import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { NodeSchema } from '../../../api/generated/heracles/v1/topology_pb';
import { HMI, LINKS, NEAR_BUSES, NEAR_NODES } from '../topology/sampleTopology';
import type { Drawing } from '../drawings/types';
import type { TopologyCanvasProps } from './canvasProps';
import type { Selection } from './selection';
import { TopologyCanvas } from './TopologyCanvas';
import { useViewport } from './viewportStore';
import { clearClipboard, useCanvas, type CanvasModel } from './useCanvas';

const MODEL: CanvasModel = {
  nodes: NEAR_NODES.map((n) => ({ ...n, selected: false })),
  links: LINKS,
  buses: NEAR_BUSES,
  drawings: [],
};

/** A note beside the nodes. */
const NOTE: Drawing = {
  id: 'note',
  kind: 'note',
  color: 'neutral',
  text: 'Read me',
  x: 600,
  y: 20,
  width: 200,
  height: 100,
};

/** The canvas with its state printed, so tests read positions, selection and history. */
function Harness({
  locked,
  model = MODEL,
  ...rest
}: Partial<Pick<TopologyCanvasProps, 'locked' | 'nodeStates' | 'nodeActions' | 'onNotice' | 'onOpenBus'>> & {
  model?: typeof MODEL;
}) {
  const canvas = useCanvas(model, 'swat-s1');
  return (
    <>
      <TopologyCanvas canvas={canvas} label="Topology" locked={locked} {...rest} />
      <output data-testid="state">
        {JSON.stringify({
          sel: canvas.selection.nodes,
          all: canvas.selection,
          drawn: canvas.model.drawings,
          tool: canvas.tool ?? '',
          at: Object.fromEntries([
            ...canvas.model.nodes.map((n) => [n.node.name, [n.x, n.y]] as const),
            ...canvas.model.buses.map((b) => [b.name, [b.x, b.y]] as const),
          ]),
          links: canvas.model.links.length,
          names: canvas.model.nodes.map((n) => n.node.name),
          zoom: useViewport(canvas.viewport, (v) => v.zoom),
          undo: canvas.undoLabel ?? '',
          link: canvas.selectedLink ?? '',
          gesturing: canvas.gesturing,
        })}
      </output>
      <button
        type="button"
        onClick={() => {
          canvas.adopt({ ...canvas.model, drawings: [{ ...NOTE, id: 'theirs' }] }, true);
        }}
      >
        Merge
      </button>
    </>
  );
}

interface State {
  sel: string[];
  all: Selection;
  drawn: Drawing[];
  tool: string;
  at: Record<string, [number, number]>;
  links: number;
  names: string[];
  zoom: number;
  undo: string;
  link: string;
  gesturing: boolean;
}

/** The harness's printed state. */
function state(): State {
  return JSON.parse(screen.getByTestId('state').textContent) as State;
}

/** The first element a selector finds, for what the canvas draws with no role of its own. */
function element(selector: string): HTMLElement {
  const el = document.querySelector<HTMLElement>(selector);
  if (!el) throw new Error(`no ${selector}`);
  return el;
}

/** A node's body button. */
const body = (name: string) => element(`[data-node="${name}"] .sc-topo-node__body`);

/** An open menu by its label; jsdom never shows a popover, so its accessible name is not computed. */
function menuNamed(label: string): HTMLElement {
  const el = document.querySelector<HTMLElement>(`[role="menu"][aria-label="${label}"]`);
  if (!el) throw new Error(`no menu ${label}`);
  return el;
}

/** A pointer gesture from one view point to another; the view sits at the page origin in jsdom. */
function drag(target: Element, from: [number, number], to: [number, number], init: PointerEventInit = {}) {
  fireEvent.pointerDown(target, { button: 0, clientX: from[0], clientY: from[1], ...init });
  fireEvent.pointerMove(window, { clientX: (from[0] + to[0]) / 2, clientY: (from[1] + to[1]) / 2, ...init });
  fireEvent.pointerMove(window, { clientX: to[0], clientY: to[1], ...init });
  fireEvent.pointerUp(window, { clientX: to[0], clientY: to[1] });
}

describe('TopologyCanvas', () => {
  beforeEach(() => {
    clearClipboard();
  });

  it('selects the nodes a box wholly covers, and offers the selection bar', () => {
    render(<Harness />);
    drag(element('.sc-topo-scene'), [10, 250], [560, 350]);
    expect(state().sel).toEqual(['plc-1', 'hmi-1']);
    expect(screen.getByRole('toolbar', { name: 'Selection' }).textContent).toContain('2 nodes selected');
  });

  it('deletes what a selection box took, with the focus on the canvas', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    drag(element('.sc-topo-scene'), [10, 250], [560, 350]);
    await user.keyboard('{Delete}');
    expect(state().names).not.toContain('plc-1');
    expect(state().names).not.toContain('hmi-1');
    expect(state().undo).toBe('Undo delete of 2 nodes');
  });

  it('selects on click, adds with Shift, and toggles with Ctrl', () => {
    render(<Harness />);
    fireEvent.pointerDown(body('plc-1'), { button: 0 });
    fireEvent.pointerUp(window);
    fireEvent.pointerDown(body('hmi-1'), { button: 0, shiftKey: true });
    fireEvent.pointerUp(window);
    expect(state().sel).toEqual(['plc-1', 'hmi-1']);
    fireEvent.pointerDown(body('plc-1'), { button: 0, ctrlKey: true });
    fireEvent.pointerUp(window);
    expect(state().sel).toEqual(['hmi-1']);
  });

  it('moves a dragged node on the grid as one undo step', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    drag(body('flow-3'), [600, 500], [737, 525]);
    expect(state().at['flow-3']).toEqual([720, 500]);
    expect(state().undo).toBe('Undo move of flow-3');
    body('flow-3').focus();
    await user.keyboard('{Control>}z{/Control}');
    expect(state().at['flow-3']).toEqual([580, 480]);
  });

  it('moves a bus by its bar or its name, and opens it only on a click', async () => {
    const user = userEvent.setup();
    const onOpenBus = vi.fn();
    render(<Harness onOpenBus={onOpenBus} />);
    const name = element('[data-bus="can-a"]');
    drag(name, [60, 440], [163, 545]);
    fireEvent.click(name, { detail: 1 });
    expect(state().at['can-a']).toEqual([140, 520]);
    expect(state().undo).toBe('Undo move of can-a');
    expect(onOpenBus).not.toHaveBeenCalled();
    drag(element('.sc-topo-bus'), [160, 520], [180, 520]);
    expect(state().at['can-a']).toEqual([160, 520]);
    await user.click(name);
    expect(onOpenBus).toHaveBeenCalledExactlyOnceWith('can-a');
  });

  it('moves the bus in focus with the arrows, and no bus while locked', async () => {
    const user = userEvent.setup();
    const { unmount } = render(<Harness onOpenBus={vi.fn()} />);
    element('[data-bus="can-a"]').focus();
    await user.keyboard('{ArrowRight}{Shift>}{ArrowUp}{/Shift}');
    expect(state().at['can-a']).toEqual([60, 320]);
    unmount();
    render(<Harness onOpenBus={vi.fn()} locked="Running" />);
    drag(element('[data-bus="can-a"]'), [60, 440], [160, 540]);
    element('[data-bus="can-a"]').focus();
    await user.keyboard('{ArrowRight}');
    expect(state().at['can-a']).toEqual([40, 420]);
  });

  const MIXED: CanvasModel = { ...MODEL, drawings: [NOTE] };
  const noteAt = () => state().drawn.map((d) => ('x' in d ? [d.x, d.y] : []));

  it.each(['a node', 'a bus', 'a drawing'])(
    'moves everything selected, buses and drawings included, by a drag of %s',
    async (what) => {
      const user = userEvent.setup();
      render(<Harness model={MIXED} onOpenBus={vi.fn()} />);
      body('flow-3').focus();
      await user.keyboard('{Control>}a{/Control}');
      const before = state();
      const target =
        what === 'a node'
          ? body('flow-3')
          : element(what === 'a bus' ? '.sc-topo-bus' : '[data-draw-id="note"]');
      drag(target, [600, 500], [700, 600]);
      const after = state();
      const [x = 0, y = 0] = after.at['flow-3'] ?? [];
      const [x0 = 0, y0 = 0] = before.at['flow-3'] ?? [];
      const by = [x - x0, y - y0];
      expect(by).not.toEqual([0, 0]);
      for (const [name, [bx, by0]] of Object.entries(before.at))
        expect(after.at[name], name).toEqual([bx + (by[0] ?? 0), by0 + (by[1] ?? 0)]);
      expect(noteAt()).toEqual([[600 + (by[0] ?? 0), 20 + (by[1] ?? 0)]]);
      expect(after.all).toEqual(before.all);
      await user.keyboard('{Control>}z{/Control}');
      expect(state().at).toEqual(before.at);
      expect(noteAt()).toEqual([[600, 20]]);
    },
  );

  it('keeps what another client saved between the press and the end of a move', () => {
    render(<Harness />);
    const at = { clientX: 600, clientY: 500 };
    fireEvent.pointerDown(body('flow-3'), { button: 0, ...at });
    fireEvent.click(screen.getByRole('button', { name: 'Merge' }));
    fireEvent.pointerMove(window, { clientX: 700, clientY: 500 });
    fireEvent.pointerMove(window, { clientX: 740, clientY: 500 });
    fireEvent.pointerUp(window);
    expect(state().drawn.map((d) => d.id)).toEqual(['theirs']);
    expect(state().at['flow-3']?.[0]).toBeGreaterThan(580);
  });

  it('moves and deletes the whole selection from a drawing in focus, and from the canvas', async () => {
    const user = userEvent.setup();
    render(<Harness model={MIXED} />);
    body('flow-3').focus();
    await user.keyboard('{Control>}a{/Control}');
    drag(element('[data-draw-id="note"]'), [600, 40], [601, 40]);
    const note = element('[data-draw-id="note"]');
    fireEvent.pointerDown(note, { button: 0, clientX: 600, clientY: 40 });
    act(() => {
      note.focus();
    });
    fireEvent.pointerUp(window);
    await user.keyboard('{ArrowRight}');
    expect(noteAt()).toEqual([[620, 20]]);
    expect(state().at['flow-3']).toEqual([600, 480]);
    act(() => {
      screen.getByRole('region', { name: 'Topology' }).focus();
    });
    await user.keyboard('{ArrowLeft}');
    expect(state().at['flow-3']).toEqual([580, 480]);
    act(() => {
      fireEvent.pointerDown(note, { button: 0 });
      element('[data-draw-id="note"]').focus();
      fireEvent.pointerUp(window);
    });
    await user.keyboard('{Delete}');
    expect(state().names).toEqual([]);
    expect(noteAt()).toEqual([]);
  });

  it('deletes the selection, not the drawing Ctrl took out of it, which has the focus', async () => {
    const user = userEvent.setup();
    render(<Harness model={MIXED} />);
    body('flow-3').focus();
    await user.keyboard('{Control>}a{/Control}');
    const note = element('[data-draw-id="note"]');
    fireEvent.pointerDown(note, { button: 0, ctrlKey: true });
    act(() => {
      note.focus();
    });
    fireEvent.pointerUp(window);
    expect(state().all.drawings).toEqual([]);
    await user.keyboard('{Delete}');
    expect(state().names).toEqual([]);
    expect(noteAt()).toEqual([[600, 20]]);
  });

  it('adds a drawing and a bus with Shift, opening nothing', () => {
    const onOpenBus = vi.fn();
    render(<Harness model={MIXED} onOpenBus={onOpenBus} />);
    fireEvent.pointerDown(body('plc-1'), { button: 0 });
    fireEvent.pointerUp(window);
    for (const target of ['[data-draw-id="note"]', '[data-bus="can-a"]']) {
      fireEvent.pointerDown(element(target), { button: 0, shiftKey: true });
      fireEvent.pointerUp(window);
      fireEvent.click(element(target), { detail: 1, shiftKey: true });
    }
    expect(state().all).toEqual({ nodes: ['plc-1'], buses: ['can-a'], drawings: ['note'] });
    expect(onOpenBus).not.toHaveBeenCalled();
  });

  it('moves everything selected with the arrows, but not a locked drawing', async () => {
    const user = userEvent.setup();
    render(<Harness model={{ ...MODEL, drawings: [NOTE, { ...NOTE, id: 'pinned', locked: true }] }} />);
    body('flow-3').focus();
    await user.keyboard('{Control>}a{/Control}{ArrowRight}');
    expect(noteAt()).toEqual([
      [620, 20],
      [600, 20],
    ]);
    expect(state().at['can-a']).toEqual([60, 420]);
    expect(state().undo).toMatch(/^Undo move of \d+ items$/);
  });

  it('selects the bus in focus, and deletes it', async () => {
    const user = userEvent.setup();
    render(<Harness onOpenBus={vi.fn()} />);
    act(() => {
      element('[data-bus="can-a"]').focus();
    });
    expect(state().all.buses).toEqual(['can-a']);
    await user.keyboard('{Delete}');
    expect(state().at['can-a']).toBeUndefined();
    expect(state().undo).toBe('Undo delete of can-a');
  });

  it('pans only while Space is held, wherever it is released', () => {
    render(<Harness />);
    const root = screen.getByRole('region', { name: 'Topology' });
    fireEvent.keyDown(root, { key: ' ' });
    expect(root.className).toContain('is-panning');
    fireEvent.keyUp(document.body, { key: ' ' });
    expect(root.className).not.toContain('is-panning');
    fireEvent.keyDown(root, { key: ' ' });
    fireEvent.blur(window);
    expect(root.className).not.toContain('is-panning');
  });

  it('takes a tool by its key on the empty canvas, and Enter places it in the middle of the view', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    drag(element('.sc-topo-scene'), [10, 10], [11, 10]);
    await user.keyboard('t');
    expect(state().tool).toBe('note');
    await user.keyboard('{Enter}');
    // The view is 960 by 640 at the origin; a note is 200 by 100.
    expect(noteAt()).toEqual([[380, 280]]);
    expect(state().tool).toBe('');
  });

  it('selects with the keys again after a press while locked', () => {
    render(<Harness locked="Running" />);
    fireEvent.pointerDown(body('plc-1'), { button: 0 });
    fireEvent.pointerUp(window);
    act(() => {
      body('hmi-1').focus();
    });
    expect(state().sel).toEqual(['hmi-1']);
  });

  it('leaves no gesture and no undo step after a press that moves by one pixel', () => {
    render(<Harness />);
    drag(body('flow-3'), [600, 500], [601, 500]);
    expect(state().gesturing).toBe(false);
    expect(state().undo).toBe('');
  });

  it('leaves a node off the grid where it is after a press that moves by one pixel', () => {
    const nodes = MODEL.nodes.map((n) => (n.node.name === 'flow-3' ? { ...n, x: n.x + 13 } : n));
    render(<Harness model={{ ...MODEL, nodes }} />);
    const before = state().at['flow-3'];
    drag(body('flow-3'), [600, 500], [601, 500]);
    expect(state().at['flow-3']).toEqual(before);
    expect(state().undo).toBe('');
  });

  it('moves the selection with the arrows, a grid step or five with Shift', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    body('ecu-1').focus();
    await user.keyboard('{ArrowRight}');
    expect(state().at['ecu-1']).toEqual([320, 480]);
    await user.keyboard('{Shift>}{ArrowDown}{/Shift}');
    expect(state().at['ecu-1']).toEqual([320, 580]);
  });

  it('goes through nodes in reading order with Page Down, selecting each, and jumps with Alt and an arrow', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    body('sw-1').focus();
    await user.keyboard('{PageDown}');
    expect(document.activeElement).toBe(body('plc-1'));
    expect(state().sel).toEqual(['plc-1']);
    await user.keyboard('{PageUp}');
    expect(body('sw-1').matches(':focus')).toBe(true);
    await user.keyboard('{End}{Home}{PageDown}');
    expect(body('plc-1').matches(':focus')).toBe(true);
    await user.keyboard('{Alt>}{ArrowRight}{/Alt}');
    expect(document.activeElement).toBe(body('hmi-1'));
    await user.keyboard('{Alt>}{ArrowDown}{/Alt}');
    expect(document.activeElement).toBe(body('ecu-1'));
  });

  it('deletes the selected node with its links', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    body('ap-1').focus();
    await user.keyboard('{Delete}');
    expect(state().names).not.toContain('ap-1');
    expect(state().links).toBe(LINKS.length - 2);
    expect(state().undo).toBe('Undo delete of ap-1');
  });

  it('copies and pastes with a free name and says what changed', async () => {
    const user = userEvent.setup();
    const onNotice = vi.fn();
    render(<Harness onNotice={onNotice} />);
    body('hmi-1').focus();
    await user.keyboard('{Control>}c{/Control}{Control>}v{/Control}');
    expect(state().names).toContain('hmi-2');
    expect(state().sel).toEqual(['hmi-2']);
    expect(onNotice).toHaveBeenCalledWith(expect.stringMatching(/^Pasted 1 node\./));
  });

  it('links from the keyboard: L lists the nodes that can take the link, Enter draws it', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    body('plc-1').focus();
    await user.keyboard('l');
    const picker = screen.getByRole('dialog', { name: 'Link plc-1' });
    expect(picker.textContent).toContain('ecu-1');
    // A press beside the field leaves it the focus, so the list stays.
    await user.click(within(picker).getByText(/^Link/));
    expect(picker.isConnected).toBe(true);
    await user.type(screen.getByRole('combobox', { name: 'Filter nodes' }), 'SW');
    await user.keyboard('{Enter}');
    expect(state().links).toBe(LINKS.length + 1);
    expect(state().undo).toMatch(/^Undo link of plc-1 eth2 to sw-1 /);
    expect(document.activeElement).toBe(body('plc-1'));
  });

  /** Two nodes just placed, with no port. */
  const BARE: CanvasModel = {
    ...MODEL,
    links: [],
    buses: [],
    nodes: ['device-1', 'device-2'].map((name, i) => ({
      node: { ...HMI, name, interfaces: [], wire: create(NodeSchema, { runtime: 'hardware' }) },
      x: 40 + 400 * i,
      y: 200,
    })),
  };

  it.each(['the menu', 'L with the focus on the canvas'])(
    'links two nodes with no port from %s',
    async (from) => {
      const user = userEvent.setup();
      render(<Harness model={BARE} />);
      if (from === 'the menu') {
        fireEvent.contextMenu(body('device-1'), { clientX: 60, clientY: 220 });
        await user.click(
          within(menuNamed('Actions for device-1')).getByRole('menuitem', { name: /Link to/, hidden: true }),
        );
      } else {
        drag(element('.sc-topo-scene'), [10, 150], [330, 330]);
        expect(state().sel).toEqual(['device-1']);
        await user.keyboard('l');
      }
      expect(screen.getByRole('dialog', { name: 'Link device-1' }).textContent).toContain(
        'new eth1 to new eth1',
      );
      await user.keyboard('{Enter}');
      expect(state().links).toBe(1);
      expect(body('device-1').matches(':focus')).toBe(true);
      expect(state().undo).toBe('Undo link of device-1 eth1 to device-2 eth1');
      await user.keyboard('{Control>}z{/Control}');
      expect(state().links).toBe(0);
      expect(screen.queryByRole('button', { name: /^eth1, / })).toBeNull();
    },
  );

  it('creates the port a cable is dropped on', () => {
    const [near, far] = [NEAR_NODES.find((n) => n.node.name === 'plc-1'), BARE.nodes[1]];
    if (!near || !far) throw new Error('no nodes');
    render(<Harness model={{ ...BARE, nodes: [near, far] }} />);
    document.elementFromPoint = () => element('[data-node="device-2"]');
    drag(element('[data-node="plc-1"] [data-pin="eth2"]'), [160, 260], [500, 240]);
    expect(state().undo).toBe('Undo link of plc-1 eth2 to device-2 eth1');
  });

  it('draws a link by dragging from a pin onto a node', () => {
    render(<Harness />);
    const pin = element('[data-node="plc-1"] [data-pin="eth2"]');
    const target = element('[data-node="hmi-1"]');
    document.elementFromPoint = () => target;
    drag(pin, [160, 260], [400, 300]);
    expect(state().links).toBe(LINKS.length + 1);
  });

  it('draws no link when the cable is released past the node it crossed', () => {
    render(<Harness />);
    const pin = element('[data-node="plc-1"] [data-pin="eth2"]');
    const crossed = element('[data-node="hmi-1"]');
    document.elementFromPoint = (x) => (x < 400 ? crossed : null);
    drag(pin, [160, 260], [600, 300]);
    expect(state().links).toBe(LINKS.length);
  });

  it('zooms with Ctrl and the wheel and pans with the wheel alone', () => {
    render(<Harness />);
    const root = screen.getByRole('region', { name: 'Topology' });
    act(() => {
      root.dispatchEvent(
        new WheelEvent('wheel', { deltaY: -400, ctrlKey: true, bubbles: true, cancelable: true }),
      );
    });
    expect(state().zoom).toBeGreaterThan(1);
    const world = root.querySelector<HTMLElement>('.sc-canvas__world');
    const before = world?.style.transform;
    act(() => {
      root.dispatchEvent(new WheelEvent('wheel', { deltaY: 100, bubbles: true, cancelable: true }));
    });
    expect(world?.style.transform).not.toBe(before);
  });

  it('keeps a deployed topology still: no moves, deletes or selection bar', async () => {
    const user = userEvent.setup();
    render(<Harness locked="Stop the scenario to change the topology." />);
    body('ecu-1').focus();
    await user.keyboard('{ArrowRight}{Delete}');
    expect(state().at['ecu-1']).toEqual([300, 480]);
    expect(state().names).toContain('ecu-1');
    fireEvent.pointerDown(body('ecu-1'), { button: 0 });
    fireEvent.pointerDown(body('flow-3'), { button: 0, shiftKey: true });
    fireEvent.pointerUp(window);
    expect(screen.queryByRole('toolbar', { name: 'Selection' })).toBeNull();
  });

  it('keeps keys pressed in a menu away from the canvas', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    fireEvent.contextMenu(body('ecu-1'), { clientX: 320, clientY: 500 });
    const before = state().at['ecu-1'];
    await user.keyboard('{ArrowDown}');
    expect(state().at['ecu-1']).toEqual(before);
  });

  it('opens a node menu on right click with the node selected, and acts on the selection', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    fireEvent.contextMenu(body('ecu-1'), { clientX: 320, clientY: 500 });
    const menu = menuNamed('Actions for ecu-1');
    expect(state().sel).toEqual(['ecu-1']);
    expect(within(menu).getByRole('menuitem', { name: /Configure/, hidden: true })).toBeTruthy();
    await user.click(within(menu).getByRole('menuitem', { name: /Delete/, hidden: true }));
    expect(state().names).not.toContain('ecu-1');
  });

  it('opens the canvas menu from the keyboard, with Paste here waiting for a copy', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    const root = screen.getByRole('region', { name: 'Topology' });
    root.focus();
    await user.keyboard('{Shift>}{F10}{/Shift}');
    const menu = menuNamed('Canvas actions');
    const paste = within(menu).getByRole('menuitem', { name: /Paste here/, hidden: true });
    expect(paste.getAttribute('aria-disabled')).toBe('true');
    expect(paste.textContent).toContain('Copy nodes or drawings first.');
  });

  it("offers the display of a running vm on the card's own actions", async () => {
    const onDisplay = vi.fn();
    const wire = create(NodeSchema, { runtime: 'vm', vm: { display: 'graphical' } });
    const model = {
      ...MODEL,
      nodes: [{ node: { ...HMI, wire }, x: 200, y: 200, selected: true }],
      links: [],
      buses: [],
    };
    function Deployed() {
      const canvas = useCanvas(model, 'swat-vm');
      const nodeStates = { [HMI.name]: 'running' as const };
      return (
        <TopologyCanvas
          canvas={canvas}
          label="Topology"
          nodeStates={nodeStates}
          nodeActions={{ onDisplay }}
        />
      );
    }
    render(<Deployed />);
    fireEvent.focus(body(HMI.name));
    await userEvent.click(screen.getByRole('button', { name: 'Open display' }));
    expect(onDisplay).toHaveBeenCalledWith(HMI.name);
  });

  it('shows the topology actions as unavailable in a deployed node menu', () => {
    render(<Harness locked="Stop the scenario to change the topology." />);
    fireEvent.contextMenu(body('ecu-1'), { clientX: 320, clientY: 500 });
    const menu = menuNamed('Actions for ecu-1');
    const del = within(menu).getByRole('menuitem', { name: /Delete/, hidden: true });
    expect(del.getAttribute('aria-disabled')).toBe('true');
    expect(del.textContent).toContain('Stop the scenario to change the topology.');
    const link = within(menu).getByRole('menuitem', { name: /Link to/, hidden: true });
    expect(link.getAttribute('aria-disabled')).toBe('true');
  });

  it('offers Reset node in the menu of a deployed node', async () => {
    const user = userEvent.setup();
    const onReset = vi.fn();
    render(<Harness nodeStates={{ 'ecu-1': 'stopped' }} nodeActions={{ onReset }} />);
    fireEvent.contextMenu(body('ecu-1'), { clientX: 320, clientY: 500 });
    const menu = menuNamed('Actions for ecu-1');
    await user.click(within(menu).getByRole('menuitem', { name: /Reset node/, hidden: true }));
    expect(onReset).toHaveBeenCalledWith('ecu-1');
  });

  it('selects a link by its line, deletes it with Delete, and offers it in a right-click menu', async () => {
    const user = userEvent.setup();
    render(<Harness />);
    const before = state().links;
    const hit = document.querySelector<SVGPathElement>('[data-link]');
    if (!hit) throw new Error('no link hit target');
    const key = hit.dataset.link ?? '';
    fireEvent.pointerDown(hit, { button: 0, pointerId: 1 });
    expect(state().link).toBe(key);
    fireEvent.contextMenu(hit, { clientX: 300, clientY: 200 });
    expect(menuNamed('Link actions').textContent).toContain('Delete link');
    // Esc closes the menu without reaching the canvas, so the link stays selected.
    await user.keyboard('{Escape}');
    expect(state().link).toBe(key);
    screen.getByRole('region', { name: 'Topology' }).focus();
    await user.keyboard('{Delete}');
    expect(state().links).toBe(before - 1);
    expect(state().undo).toMatch(/^Undo delete of link /);
  });

  it('opens an interface from its pin with a double click', () => {
    const onOpenInterface = vi.fn();
    function WithPins() {
      const canvas = useCanvas(MODEL, 'swat-s1');
      return <TopologyCanvas canvas={canvas} label="Topology" onOpenInterface={onOpenInterface} />;
    }
    render(<WithPins />);
    const pin = document.querySelector<HTMLElement>('[data-node="plc-1"] [data-pin="eth1"]');
    if (!pin) throw new Error('no eth1 pin on plc-1');
    fireEvent.doubleClick(pin);
    expect(onOpenInterface).toHaveBeenCalledWith('plc-1', 'eth1');
  });
});
