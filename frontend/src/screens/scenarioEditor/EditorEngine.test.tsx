import { fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { ActivityIcon } from '../../icons';
import { SAMPLE_MODEL } from './canvas/sampleModel';
import { useCanvas } from './canvas/useCanvas';
import { useViewport } from './canvas/viewportStore';
import { NODE_TYPE_DRAG } from './NodeLibrary';
import { NO_ACTIONS, SAMPLE_HOST, SAMPLE_LIBRARY } from './sampleEditor';
import { SAMPLE_CHECK, SAMPLE_WARNING } from './problems/sampleProblems';
import { ScenarioEditor, type ScenarioEditorProps } from './ScenarioEditor';
import { sampleType } from './config/sampleConfig';
import type { LibraryType } from './types';

/** The editor on a canvas whose content and view are printed, so tests read them. */
function Frame({ zoom = 1, ...props }: Partial<ScenarioEditorProps> & { zoom?: number }) {
  const engine = useCanvas(SAMPLE_MODEL, 'swat-s1', zoom);
  const { model, viewSize } = engine;
  const viewport = useViewport(engine.viewport, (v) => v);
  return (
    <>
      <ScenarioEditor
        scenario={{ id: 'swat-s1', name: 'Water treatment, stage 1' }}
        save="saved"
        run={{ phase: 'stopped', record: false }}
        actions={NO_ACTIONS}
        library={SAMPLE_LIBRARY}
        terminalTabs={[]}
        sampleHost={SAMPLE_HOST}
        engine={engine}
        {...props}
      />
      <output data-testid="names">{model.nodes.map((n) => n.node.name).join(',')}</output>
      <output data-testid="buses">{model.buses.map((b) => b.name).join(',')}</output>
      <output data-testid="links">{JSON.stringify(model.links)}</output>
      <output data-testid="rates">{JSON.stringify(model.buses.map((b) => b.bitrate ?? null))}</output>
      <output data-testid="places">{JSON.stringify(model.nodes.map((n) => [n.x, n.y]))}</output>
      <output data-testid="drawings">{JSON.stringify(model.drawings)}</output>
      <output data-testid="middle">
        {JSON.stringify([
          viewport.x + viewSize[0] / 2 / viewport.zoom,
          viewport.y + viewSize[1] / 2 / viewport.zoom,
        ])}
      </output>
    </>
  );
}

function renderFrame(props: Parameters<typeof Frame>[0] = {}) {
  const frame = (more: Parameters<typeof Frame>[0]) => (
    <MemoryRouter>
      <ToastProvider>
        <Frame {...props} {...more} />
      </ToastProvider>
    </MemoryRouter>
  );
  const view = render(frame({}));
  return {
    rerenderWith: (more: Parameters<typeof Frame>[0]) => {
      view.rerender(frame(more));
    },
  };
}

const names = () => screen.getByTestId('names').textContent.split(',');
/** A printed value of the canvas. */
const printed = (id: string): unknown => JSON.parse(screen.getByTestId(id).textContent);
const buses = () => screen.getByTestId('buses').textContent.split(',');

/** A CAN bus type: placing it adds a bus bar, not a node. */
const CAN_BUS: LibraryType = sampleType({
  id: 'can-bus',
  name: 'CAN Bus (ISO 11898)',
  category: 'field',
  icon: ActivityIcon,
  runtime: 'bus',
});

beforeEach(() => {
  localStorage.clear();
});

// It mounts the whole editor: slow under a loaded test run.
describe('ScenarioEditor with the canvas engine', { timeout: 15_000 }, () => {
  it('adds a node from a type card as one undo step', async () => {
    const user = userEvent.setup();
    renderFrame();
    await user.click(screen.getByRole('button', { name: 'OpenPLC' }));
    // jsdom does not name a closed popover: find the card by its label.
    const card = screen
      .getAllByRole('dialog', { hidden: true })
      .find((d) => d.getAttribute('aria-label') === 'OpenPLC');
    if (!card) throw new Error('no OpenPLC card');
    await user.click(within(card).getByRole('button', { name: 'Add to canvas', hidden: true }));
    expect(names()).toContain('openplc-1');
    await user.click(screen.getByRole('button', { name: 'Undo add of openplc-1' }));
    expect(names()).not.toContain('openplc-1');
  });

  it('places a type dropped from the library', () => {
    renderFrame();
    const data = new Map([[NODE_TYPE_DRAG, 'openplc']]);
    const dataTransfer = { types: [NODE_TYPE_DRAG], getData: (t: string) => data.get(t) ?? '' };
    const region = screen.getByRole('region', { name: 'Topology canvas' });
    fireEvent.dragOver(region, { dataTransfer });
    fireEvent.drop(region, { dataTransfer, clientX: 400, clientY: 300 });
    expect(names()).toContain('openplc-1');
  });

  it('places a bus type as a bus, not a node, named apart from both, as one undo step', async () => {
    const user = userEvent.setup();
    renderFrame({ library: [...SAMPLE_LIBRARY, CAN_BUS] });
    const data = new Map([[NODE_TYPE_DRAG, 'can-bus']]);
    const dataTransfer = { types: [NODE_TYPE_DRAG], getData: (t: string) => data.get(t) ?? '' };
    const region = screen.getByRole('region', { name: 'Topology canvas' });
    fireEvent.drop(region, { dataTransfer, clientX: 400, clientY: 300 });
    fireEvent.drop(region, { dataTransfer, clientX: 400, clientY: 500 });
    expect(buses()).toEqual(['can-a', 'can-bus-1', 'can-bus-2']);
    expect(names().some((n) => n.startsWith('can-bus'))).toBe(false);
    // The new bus is drawn as a bar with a label that opens its dialog.
    expect(screen.getByRole('button', { name: /^can-bus-1, CAN bus/ })).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Undo add of can-bus-2' }));
    expect(buses()).toEqual(['can-a', 'can-bus-1']);
  });

  it('takes back from its toast that addition only, whatever came after', async () => {
    const user = userEvent.setup();
    renderFrame();
    const data = new Map([[NODE_TYPE_DRAG, 'openplc']]);
    const dataTransfer = { types: [NODE_TYPE_DRAG], getData: (t: string) => data.get(t) ?? '' };
    const region = screen.getByRole('region', { name: 'Topology canvas' });
    fireEvent.drop(region, { dataTransfer, clientX: 400, clientY: 300 });
    fireEvent.drop(region, { dataTransfer, clientX: 400, clientY: 500 });
    // The toasts, oldest first: their buttons are in the order of the additions.
    const [first, second] = screen.getAllByRole('button', { name: 'Undo', hidden: true });
    if (!first || !second) throw new Error('no two toasts');
    await user.click(first);
    expect(names()).not.toContain('openplc-1');
    expect(names()).toContain('openplc-2');
    await user.click(screen.getByRole('button', { name: 'Undo delete of openplc-1' }));
    await user.click(second);
    expect(names()).toContain('openplc-1');
    expect(names()).not.toContain('openplc-2');
    expect(screen.getByRole('button', { name: 'Redo add of openplc-2' })).toBeTruthy();
  });

  it('renames a bus without writing a bitrate nobody chose, and writes the one chosen', async () => {
    const user = userEvent.setup();
    renderFrame({ library: [...SAMPLE_LIBRARY, CAN_BUS] });
    const data = new Map([[NODE_TYPE_DRAG, 'can-bus']]);
    const dataTransfer = { types: [NODE_TYPE_DRAG], getData: (t: string) => data.get(t) ?? '' };
    fireEvent.drop(screen.getByRole('region', { name: 'Topology canvas' }), {
      dataTransfer,
      clientX: 400,
      clientY: 300,
    });
    await user.click(screen.getByRole('button', { name: /^can-bus-1, CAN bus/ }));
    expect(screen.getByRole<HTMLInputElement>('radio', { name: '500k' }).checked).toBe(true);
    const name = screen.getByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'can-b');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(buses()).toEqual(['can-a', 'can-b']);
    expect(printed('rates')).toEqual([500_000, null]);
    await user.click(screen.getByRole('button', { name: /^can-b, CAN bus/ }));
    await user.click(screen.getByRole('radio', { name: '250k' }));
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(printed('rates')).toEqual([500_000, 250_000]);
  });

  it('undoes in one step a node saved with the conditioning of its link', async () => {
    const user = userEvent.setup();
    renderFrame({ initial: { libraryOpen: false } });
    const state = () => [names(), printed('links')];
    const before = state();
    fireEvent.doubleClick(screen.getByRole('button', { name: 'eth1, Ethernet, linked to sw-1 eth1' }));
    await user.click(screen.getByRole('button', { name: 'Configure link' }));
    const [delay] = screen.getAllByLabelText(/^Delay/);
    if (!delay) throw new Error('no delay');
    await user.type(delay, '20');
    await user.click(screen.getByRole('button', { name: 'Save' }));
    expect(printed('links')).toContainEqual(expect.objectContaining({ aToB: { delayMs: 20 } }));
    await user.click(screen.getByRole('button', { name: 'Undo changes to plc-1' }));
    expect(state()).toEqual(before);
    expect(screen.getByRole('button', { name: 'Nothing to undo' })).toBeTruthy();
  });

  it('deletes a bus from its dialog', async () => {
    const user = userEvent.setup();
    renderFrame();
    await user.click(screen.getByRole('button', { name: /^can-a, CAN bus/ }));
    await user.click(screen.getByRole('button', { name: 'Delete bus' }));
    expect(buses()).toEqual(['']);
  });

  it('zooms the canvas from the bar', async () => {
    const user = userEvent.setup();
    renderFrame();
    await user.click(screen.getByRole('button', { name: 'Zoom in' }));
    expect(screen.getByRole('button', { name: 'Zoom 150%, reset to 100%' })).toBeTruthy();
  });

  it('counts the problems, and Deploy opens them instead of starting', async () => {
    const user = userEvent.setup();
    const onDeploy = vi.fn();
    renderFrame({ problems: SAMPLE_CHECK, actions: { ...NO_ACTIONS, onDeploy } });
    await user.click(screen.getByRole('button', { name: 'Deploy scenario' }));
    expect(onDeploy).not.toHaveBeenCalled();
    expect(screen.getByText('Fix these to deploy.')).toBeTruthy();
    expect(screen.getByRole('button', { name: '4 problems block the deploy, show them' })).toBeTruthy();
  });

  it('opens the bus dialog from a bus problem', async () => {
    const user = userEvent.setup();
    renderFrame({ problems: SAMPLE_CHECK });
    await user.click(screen.getByRole('button', { name: '4 problems block the deploy, show them' }));
    await user.click(screen.getByRole('button', { name: 'Configure can-a' }));
    expect(screen.getByRole('textbox', { name: 'Name', hidden: true })).toBeTruthy();
  });

  it('deploys when the check found nothing', async () => {
    const user = userEvent.setup();
    const onDeploy = vi.fn();
    renderFrame({ problems: { status: 'done', problems: [] }, actions: { ...NO_ACTIONS, onDeploy } });
    await user.click(screen.getByRole('button', { name: 'Deploy scenario' }));
    expect(onDeploy).toHaveBeenCalledOnce();
  });

  it('deploys with warnings only, and counts them apart from the problems', async () => {
    const user = userEvent.setup();
    const onDeploy = vi.fn();
    const actions = { ...NO_ACTIONS, onDeploy };
    const { rerenderWith } = renderFrame({
      problems: { status: 'done', problems: [SAMPLE_WARNING] },
      actions,
    });
    expect(
      screen.getByRole('button', { name: '1 warning does not block the deploy, show them' }),
    ).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Deploy scenario' }));
    expect(onDeploy).toHaveBeenCalledOnce();
    rerenderWith({ problems: { ...SAMPLE_CHECK, problems: [...SAMPLE_CHECK.problems, SAMPLE_WARNING] } });
    const both = screen.getByRole('button', {
      name: '4 problems block the deploy, 1 warning does not block the deploy, show them',
    });
    expect(both.textContent).toBe('4 problems, 1 warning');
  });

  it('marks the tab of an error in the node dialog, not the tab of a warning', async () => {
    const user = userEvent.setup();
    const of = (severity: 'error' | 'warning', section: string) => ({
      ...SAMPLE_WARNING,
      target: { kind: 'node' as const, name: 'plc-1' },
      severity,
      section,
    });
    renderFrame({
      problems: { status: 'done', problems: [of('error', 'Interfaces'), of('warning', 'Signals')] },
      initial: { panel: 'problems' },
    });
    await user.click(screen.getAllByRole('button', { name: 'Configure plc-1' })[1] ?? document.body);
    expect(screen.getByRole('tab', { name: /^Interfaces/, hidden: true }).textContent).toBe('Interfaces1');
    expect(screen.getByRole('tab', { name: /^Signals/, hidden: true }).textContent).toBe('Signals');
  });

  it('brings the target of a problem to the middle of the view', async () => {
    const user = userEvent.setup();
    renderFrame({
      problems: {
        status: 'done',
        problems: [
          {
            code: 'x',
            target: { kind: 'node', name: 'flow-3' },
            problem: 'It has no address.',
            remedy: 'Set one.',
            severity: 'error',
          },
        ],
      },
      initial: { panel: 'problems' },
    });
    await user.click(screen.getByText('It has no address.'));
    // flow-3 is a 240 x 80 card at (580, 480).
    expect(printed('middle')).toEqual([700, 520]);
  });

  it('aligns nodes drawn as symbols on the column they share, without shifting it', async () => {
    const user = userEvent.setup();
    renderFrame({ zoom: 0.5 });
    const [plc, hmi] = ['plc-1', 'hmi-1'].map((n) =>
      document.querySelector(`[data-node="${n}"] .sc-topo-node__body`),
    );
    if (!plc || !hmi) throw new Error('no nodes');
    fireEvent.pointerDown(plc, { button: 0 });
    fireEvent.pointerUp(window);
    fireEvent.pointerDown(hmi, { button: 0, shiftKey: true });
    fireEvent.pointerUp(window);
    await user.click(screen.getByRole('button', { name: 'Align' }));
    await user.click(screen.getByRole('menuitem', { name: 'Align left', hidden: true }));
    // sw-1, plc-1 and hmi-1: hmi-1 joins plc-1, which stays.
    expect((printed('places') as number[][]).slice(0, 3)).toEqual([
      [300, 60],
      [20, 260],
      [20, 260],
    ]);
  });

  it.each([
    ['deployed', { run: { phase: 'running', record: false } }, 'Stop the scenario to change the topology.'],
    [
      'locked from the View menu',
      { initial: { view: { locked: true } } },
      'Turn off Lock canvas in the View menu to change the topology.',
    ],
  ] as const)('changes nothing while %s, and says why', async (_, props, reason) => {
    const user = userEvent.setup();
    const { rerenderWith } = renderFrame('initial' in props ? props : {});
    if ('run' in props) {
      // An edit to undo, made before the deploy.
      const node = document.querySelector<HTMLElement>('[data-node="ecu-1"] .sc-topo-node__body');
      node?.focus();
      await user.keyboard('{Delete}');
      expect(names()).not.toContain('ecu-1');
      rerenderWith(props);
    }
    const before = [names(), printed('places'), printed('drawings')];
    const body = document.querySelector<HTMLElement>('[data-node="plc-1"] .sc-topo-node__body');
    body?.focus();
    await user.keyboard('{ArrowRight}{Delete}{Control>}z{/Control}');
    document.querySelector<HTMLElement>('[data-draw-id="note-scan"]')?.focus();
    await user.keyboard('{ArrowRight}{Delete}');
    await user.click(screen.getByRole('button', { name: `Undo is off. ${reason}` }));
    expect([names(), printed('places'), printed('drawings')]).toEqual(before);
    expect(screen.getAllByText(reason).length).toBeGreaterThan(0);
    await user.click(screen.getByRole('button', { name: 'Draw' }));
    expect(screen.getByRole('menuitem', { name: /^Area/, hidden: true }).getAttribute('aria-disabled')).toBe(
      'true',
    );
  });

  it('opens the node, link and bus dialogs read only while locked, and says why', async () => {
    const user = userEvent.setup();
    const reason = 'Turn off Lock canvas in the View menu to change the topology.';
    renderFrame({ initial: { view: { locked: true }, libraryOpen: false } });
    const button = (name: RegExp) => screen.getByRole('button', { name });
    const open = [
      () => fireEvent.doubleClick(button(/^plc-1\s*,/)),
      () => {
        fireEvent.keyDown(button(/^eth1, Ethernet, linked to sw-1 eth1/), { key: 'ContextMenu' });
        fireEvent.click(screen.getByRole('menuitem', { name: /^Configure link/, hidden: true }));
      },
      () => fireEvent.click(button(/^can-a, CAN bus/)),
    ];
    for (const show of open) {
      show();
      const dialog = within(screen.getByRole('dialog'));
      expect(dialog.getAllByText(reason).length).toBeGreaterThan(0);
      expect(dialog.queryByRole('button', { name: 'Save' })).toBeNull();
      expect(dialog.queryByRole('button', { name: 'Stop' })).toBeNull();
      const [close] = dialog.getAllByRole('button', { name: 'Close' }).slice(-1);
      if (!close) throw new Error('no Close');
      await user.click(close);
    }
  });

  /** Clears the canvas from the More menu. */
  const clearCanvas = async (user: ReturnType<typeof userEvent.setup>) => {
    await user.click(screen.getByRole('button', { name: 'More actions' }));
    await user.click(screen.getByRole('menuitem', { name: 'Clear canvas', hidden: true }));
    await user.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Clear canvas', hidden: true }),
    );
  };

  /** Drops a new OpenPLC on the canvas. */
  const dropPlc = () => {
    fireEvent.drop(screen.getByRole('region', { name: 'Topology canvas' }), {
      dataTransfer: { types: [NODE_TYPE_DRAG], getData: () => 'openplc' },
      clientX: 400,
      clientY: 300,
    });
  };

  it('undoes the clearing from its toast', async () => {
    const user = userEvent.setup();
    renderFrame();
    const before = names();
    await clearCanvas(user);
    expect(names()).toEqual(['']);
    await user.click(screen.getByRole('button', { name: 'Undo', hidden: true }));
    expect(names()).toEqual(before);
    expect(screen.getByRole('button', { name: 'Redo clear of the canvas' })).toBeTruthy();
  });

  it('does not clear an empty canvas, and says why', async () => {
    const user = userEvent.setup();
    renderFrame();
    await clearCanvas(user);
    await user.click(screen.getByRole('button', { name: 'More actions' }));
    const clear = screen.getByRole('menuitem', { name: /^Clear canvas/, hidden: true });
    expect(clear.getAttribute('aria-disabled')).toBe('true');
    expect(clear.textContent).toContain('The canvas is empty.');
  });

  it('closes the toast of the clearing at the next change', async () => {
    const user = userEvent.setup();
    renderFrame();
    await clearCanvas(user);
    expect(screen.getByText('Canvas cleared.', { selector: 'p' })).toBeTruthy();
    dropPlc();
    await waitFor(() => {
      expect(screen.queryByText('Canvas cleared.', { selector: 'p' })).toBeNull();
    });
    expect(names()).toEqual(['openplc-1']);
  });

  it('changes nothing from the Undo of a toast on a canvas deployed since, and says why', async () => {
    const user = userEvent.setup();
    const { rerenderWith } = renderFrame();
    dropPlc();
    await clearCanvas(user);
    const undos = screen.getAllByRole('button', { name: 'Undo', hidden: true });
    expect(undos).toHaveLength(2);
    rerenderWith({ run: { phase: 'running', record: false } });
    const reason = 'Stop the scenario to change the topology.';
    const said = screen.getAllByText(reason).length;
    for (const undo of undos) await user.click(undo);
    expect(names()).toEqual(['']);
    expect(screen.getAllByText(reason).length).toBeGreaterThan(said);
  });

  it('places an image of src/files, and shows its picture', async () => {
    const user = userEvent.setup();
    const src = 'data:image/png;base64,AA==';
    renderFrame({
      files: ['files/plc/main.st', 'files/docs/panel.png'],
      pictures: { 'files/docs/panel.png': src },
    });
    await user.click(screen.getByRole('button', { name: 'Draw' }));
    await user.click(screen.getByRole('menuitem', { name: /^Image/, hidden: true }));
    document.querySelector<HTMLElement>('.sc-draw-root')?.focus();
    await user.keyboard('{Enter}');
    expect(printed('drawings')).toContainEqual(
      expect.objectContaining({ kind: 'image', path: 'files/docs/panel.png', alt: 'files/docs/panel.png' }),
    );
    expect(document.querySelector('.sc-draw-image__img')?.getAttribute('src')).toBe(src);
  });
});
