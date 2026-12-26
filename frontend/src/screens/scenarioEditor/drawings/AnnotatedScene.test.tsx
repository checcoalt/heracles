import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it, vi } from 'vitest';
import { NEAR_NODES } from '../topology/sampleTopology';
import type { AnnotatedSceneProps } from './AnnotatedScene';
import { StatefulScene } from './StatefulScene';
import { SAMPLE_DRAWINGS, SAMPLE_PICTURES } from './sampleDrawings';
import type { Drawing } from './types';

/** The scene over the sample nodes, with the sample drawings unless told otherwise. */
function renderScene(props: Partial<AnnotatedSceneProps> = {}) {
  const onChange = vi.fn<(d: Drawing[]) => void>();
  const view = render(
    <StatefulScene
      label="Topology"
      zoom="card"
      width={880}
      height={620}
      nodes={NEAR_NODES.map((n) => ({ ...n, selected: false }))}
      drawings={SAMPLE_DRAWINGS}
      images={Object.keys(SAMPLE_PICTURES)}
      pictures={SAMPLE_PICTURES}
      onChange={onChange}
      {...props}
    />,
  );
  return { ...view, onChange, last: () => onChange.mock.calls.at(-1)?.[0] ?? [] };
}

/** A drawing's button by the start of its accessible name. */
function drawing(name: RegExp) {
  return screen.getByRole('button', { name });
}

/** Presses the first element `selector` finds at (30, 490), and releases it at `to`. */
function press(selector: string, to: readonly [number, number]) {
  const el = document.querySelector(selector);
  if (!el) throw new Error(`no ${selector}`);
  fireEvent.pointerDown(el, { button: 0, clientX: 30, clientY: 490 });
  fireEvent.pointerMove(window, { clientX: to[0], clientY: to[1] });
  fireEvent.pointerUp(window, { clientX: to[0], clientY: to[1] });
}

/** Waits for the focus that moves after a render. */
async function settle() {
  await act(async () => {
    await new Promise((r) => setTimeout(r, 0));
  });
}

describe('AnnotatedScene', () => {
  it('names each drawing by kind, text and color, and says when it is locked', () => {
    renderScene({
      drawings: SAMPLE_DRAWINGS.map((d) => (d.id === 'note-scan' ? { ...d, locked: true } : d)),
    });
    expect(drawing(/^Area Purdue level 1, blue$/)).toBeTruthy();
    expect(drawing(/^Flow Modbus\/TCP writes, red$/)).toBeTruthy();
    expect(drawing(/^Label 10\.10\.0\.0\/24( VLAN 10)?, neutral$/)).toBeTruthy();
    expect(drawing(/^Note PLC scan .*, amber, locked$/)).toBeTruthy();
  });

  it('paints a nested area over the area around it, and notes over the nodes', () => {
    renderScene({
      drawings: [
        { id: 'inner', kind: 'area', color: 'green', label: 'Cell', x: 40, y: 40, width: 100, height: 100 },
        { id: 'outer', kind: 'area', color: 'blue', label: 'Site', x: 0, y: 0, width: 400, height: 400 },
      ],
    });
    const names = screen.getAllByRole('button', { name: /^Area/ }).map((el) => el.getAttribute('aria-label'));
    expect(names).toEqual(['Area Site, blue', 'Area Cell, green']);
  });

  it('picks a tool by its key, places it with Enter, and edits its label in place', async () => {
    const user = userEvent.setup();
    const { container, last } = renderScene({ drawings: [] });
    const root = container.querySelector<HTMLElement>('.sc-draw-root');
    root?.focus();
    await user.keyboard('a');
    expect(screen.getByRole('status').textContent).toMatch(/^Area: drag to draw it/);
    await user.keyboard('{Enter}');
    const field = screen.getByRole('textbox', { name: 'Area text' });
    expect(document.activeElement).toBe(field);
    await user.type(field, 'DMZ{Enter}');
    expect(last()).toEqual([
      expect.objectContaining({
        kind: 'area',
        label: 'DMZ',
        color: 'blue',
        x: 280,
        y: 220,
        width: 320,
        height: 200,
      }),
    ]);
    await settle();
    expect(document.activeElement).toBe(drawing(/^Area DMZ, blue$/));
  });

  it('turns a tool off with Esc and offers Image only when src/files has an image', async () => {
    const user = userEvent.setup();
    const { container } = renderScene({ images: [] });
    container.querySelector<HTMLElement>('.sc-draw-root')?.focus();
    await user.keyboard('i');
    expect(screen.queryByText(/^Image:/)).toBeNull();
    await user.keyboard('f');
    expect(screen.getByText(/^Flow: drag from one end to the other/)).toBeTruthy();
    await user.keyboard('{Escape}');
    expect(screen.queryByText(/^Flow:/)).toBeNull();
  });

  it('moves a drawing a grid step with the arrows, five with Shift, and resizes it with Alt', async () => {
    const user = userEvent.setup();
    const { last } = renderScene();
    const note = drawing(/^Note PLC scan/);
    note.focus();
    await user.keyboard('{ArrowRight}');
    expect(last().find((d) => d.id === 'note-scan')).toMatchObject({ x: 40, y: 480 });
    await user.keyboard('{Shift>}{ArrowUp}{/Shift}');
    expect(last().find((d) => d.id === 'note-scan')).toMatchObject({ x: 40, y: 380 });
    await user.keyboard('{Alt>}{ArrowRight}{ArrowDown}{/Alt}');
    expect(last().find((d) => d.id === 'note-scan')).toMatchObject({ width: 260, height: 100 });
  });

  it('carries the drawings and nodes wholly inside an area when the area moves', async () => {
    const user = userEvent.setup();
    const { last, container } = renderScene({
      drawings: [
        { id: 'site', kind: 'area', color: 'blue', label: 'Site', x: 0, y: 240, width: 300, height: 120 },
        { id: 'tag', kind: 'label', color: 'neutral', text: 'x', x: 180, y: 300, width: 80, height: 40 },
      ],
    });
    drawing(/^Area Site/).focus();
    await user.keyboard('{ArrowDown}');
    expect(last()).toEqual([
      expect.objectContaining({ id: 'site', y: 260 }),
      expect.objectContaining({ id: 'tag', y: 320 }),
    ]);
    // plc-1 (20, 260) lies wholly inside the area and moves with it.
    const plc = within(container).getByText('plc-1').closest<HTMLElement>('.sc-topo-scene__node');
    expect(plc?.style.top).toBe('280px');
  });

  it('deletes with Delete, but keeps a locked drawing and says why in its bar', async () => {
    const user = userEvent.setup();
    const { last } = renderScene({
      drawings: SAMPLE_DRAWINGS.map((d) => (d.id === 'label-lan' ? { ...d, locked: true } : d)),
    });
    drawing(/^Label 10\.10/).focus();
    await user.keyboard('{Delete}');
    expect(screen.getByText('Locked: unlock to move, resize or delete it.')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Delete' })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Unlock' }));
    drawing(/^Label 10\.10/).focus();
    await user.keyboard('{Delete}');
    expect(last().some((d) => d.id === 'label-lan')).toBe(false);
  });

  it('changes the color from the bar, and the next drawing of that kind starts in it', async () => {
    const user = userEvent.setup();
    const { last, container } = renderScene({ selected: 'area-l1' });
    const colors = screen.getByRole('radiogroup', { name: 'Color' });
    await user.click(within(colors).getByRole('radio', { name: 'Green' }));
    expect(last().find((d) => d.id === 'area-l1')).toMatchObject({ color: 'green' });
    container.querySelector<HTMLElement>('.sc-draw-root')?.focus();
    await user.keyboard('{Escape}a{Enter}');
    await user.keyboard('{Escape}');
    expect(last().at(-1)).toMatchObject({ kind: 'area', color: 'green' });
  });

  it('moves the color choice with the arrow keys, one tab stop for the group', async () => {
    const user = userEvent.setup();
    const { last } = renderScene({ selected: 'note-scan' });
    const checked = screen.getByRole('radio', { name: 'Amber' });
    expect(checked.tabIndex).toBe(0);
    checked.focus();
    await user.keyboard('{ArrowRight}');
    expect(last().find((d) => d.id === 'note-scan')).toMatchObject({ color: 'red' });
    expect(document.activeElement).toBe(screen.getByRole('radio', { name: 'Red' }));
  });

  it('fits an area around the nodes it touches', async () => {
    const user = userEvent.setup();
    const { last } = renderScene({
      selected: 'loose',
      drawings: [
        { id: 'loose', kind: 'area', color: 'blue', label: 'L1', x: 0, y: 300, width: 400, height: 40 },
      ],
    });
    await user.click(screen.getByRole('button', { name: 'Fit to nodes' }));
    // plc-1 (20, 260) and hmi-1 (300, 260), 240 x 80 each.
    expect(last()[0]).toMatchObject({ x: 0, y: 220, width: 560, height: 140 });
  });

  it('reorders only among its own kind, and says when it cannot', async () => {
    const user = userEvent.setup();
    const notes: Drawing[] = [
      { id: 'n1', kind: 'note', color: 'neutral', text: 'one', x: 0, y: 0, width: 100, height: 60 },
      { id: 'n2', kind: 'note', color: 'neutral', text: 'two', x: 40, y: 20, width: 100, height: 60 },
    ];
    const { last } = renderScene({ drawings: notes, nodes: [] });
    drawing(/^Note one/).focus();
    await user.keyboard(']');
    expect(last().map((d) => d.id)).toEqual(['n2', 'n1']);
    await user.click(screen.getByRole('button', { name: 'More' }));
    const forward = screen.getByRole('menuitem', { name: /Bring forward/, hidden: true });
    expect(forward.getAttribute('aria-disabled')).toBe('true');
    expect(screen.getByText('Already in front of the other notes.')).toBeTruthy();
  });

  it('cancels an in-place edit with Esc and keeps the old text', async () => {
    const user = userEvent.setup();
    const onChange = vi.fn();
    renderScene({ onChange });
    drawing(/^Area Purdue level 1/).focus();
    await user.keyboard('{Enter}');
    await user.type(screen.getByRole('textbox', { name: 'Area text' }), ' changed{Escape}');
    expect(onChange).not.toHaveBeenCalled();
    expect(drawing(/^Area Purdue level 1, blue$/)).toBeTruthy();
  });

  it('splits a label into its text and a second detail line', async () => {
    const user = userEvent.setup();
    const { last } = renderScene();
    drawing(/^Label 10\.10/).focus();
    await user.keyboard('{Enter}');
    const field = screen.getByRole('textbox', { name: 'Label text' });
    await user.clear(field);
    await user.type(field, '10.20.0.0/16{Enter}Plant network{Control>}{Enter}{/Control}');
    expect(last().find((d) => d.id === 'label-lan')).toMatchObject({
      text: '10.20.0.0/16',
      detail: 'Plant network',
      width: 120,
    });
  });

  it('moves a drawing by pointer, snapped to the grid, and attaches a dragged flow end to a node', () => {
    const { last, container } = renderScene();
    const note = drawing(/^Note PLC scan/);
    fireEvent.pointerDown(note, { button: 0, clientX: 30, clientY: 490 });
    fireEvent.pointerMove(window, { clientX: 77, clientY: 512 });
    fireEvent.pointerUp(window, { clientX: 77, clientY: 512 });
    expect(last().find((d) => d.id === 'note-scan')).toMatchObject({ x: 60, y: 500 });

    // Select the flow, then drag its free end onto hmi-1, near its top side.
    press('[data-draw-id="flow-attack"] .sc-draw__hit', [30, 490]);
    const ends = container.querySelectorAll<HTMLElement>('.sc-draw-handle--end');
    const from = ends[0];
    if (!from) throw new Error('no end handle');
    fireEvent.pointerDown(from, { button: 0, clientX: 860, clientY: 60 });
    fireEvent.pointerMove(window, { clientX: 420, clientY: 266 });
    fireEvent.pointerUp(window, { clientX: 420, clientY: 266 });
    expect(last().find((d) => d.id === 'flow-attack')).toMatchObject({
      from: { node: 'hmi-1', side: 'top' },
    });
  });

  it.each([
    ['a drawing', 'note-scan', '[data-draw-id="note-scan"]'],
    ['a resize handle', 'note-scan', '.sc-draw-handle--se'],
    ['the end of a flow', 'flow-attack', '.sc-draw-handle--end'],
    ['the middle of a flow', 'flow-attack', '.sc-draw-handle.is-mid'],
    ['a flow attached to a node', 'flow-attack', '[data-draw-id="flow-attack"] .sc-draw__hit'],
  ])('changes nothing when a press on %s moves by one pixel', (_, selected, selector) => {
    const { onChange } = renderScene({ selected });
    press(selector, [31, 491]);
    expect(onChange).not.toHaveBeenCalled();
    press(selector, [90, 550]);
    expect(onChange).toHaveBeenCalled();
  });

  it('draws a box by dragging with a tool, and places the default size on a click', () => {
    const { last, container } = renderScene({ drawings: [], tool: 'note' });
    const surface = container.querySelector<HTMLElement>('.sc-draw-create');
    if (!surface) throw new Error('no surface');
    fireEvent.pointerDown(surface, { button: 0, clientX: 100, clientY: 100 });
    fireEvent.pointerMove(window, { clientX: 300, clientY: 180 });
    fireEvent.pointerUp(window, { clientX: 300, clientY: 180 });
    expect(last()[0]).toMatchObject({ kind: 'note', x: 100, y: 100, width: 200, height: 80 });
  });
});
