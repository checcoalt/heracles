import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createMemoryRouter, MemoryRouter, RouterProvider } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../../api/errors';
import { ToastProvider } from '../../components';
import { FAILED_TABS, NO_ACTIONS, RUNNING_TABS, SAMPLE_LIBRARY, SAMPLE_USAGE } from './sampleEditor';
import { ScenarioEditor, type ScenarioEditorProps } from './ScenarioEditor';
import { ScenarioEditorScreen, type ScenarioManageCalls } from './ScenarioEditorScreen';
import { sampleRunCalls } from './sampleRun';
import { fakeShell } from './terminal/sampleTerminal';
import { SAMPLE_EDITING, sampleOpened } from './sampleEditor';
import { sampleScenarioCalls } from '../../features/scenarios/sampleScenarios';

const BASE: ScenarioEditorProps = {
  scenario: { id: 'swat-s1', name: 'Water treatment, stage 1' },
  save: 'saved',
  branch: { name: 'main', changes: 2 },
  run: { phase: 'stopped', record: false },
  actions: NO_ACTIONS,
  library: SAMPLE_LIBRARY,
  terminalTabs: [],
  panels: { vcs: <p>vcs content</p>, files: <p>files content</p> },
};

function renderEditor(props: Partial<ScenarioEditorProps> = {}) {
  const all = { ...BASE, ...props };
  const view = render(
    <MemoryRouter>
      <ToastProvider>
        <ScenarioEditor {...all} />
      </ToastProvider>
    </MemoryRouter>,
  );
  return {
    ...view,
    rerenderWith: (next: Partial<ScenarioEditorProps>) => {
      view.rerender(
        <MemoryRouter>
          <ToastProvider>
            <ScenarioEditor {...all} {...next} />
          </ToastProvider>
        </MemoryRouter>,
      );
    },
  };
}

beforeEach(() => {
  localStorage.clear();
});

describe('ScenarioEditor header', () => {
  it('names the scenario as the page heading and offers the stopped actions', async () => {
    const onDeploy = vi.fn();
    const onRecordChange = vi.fn();
    renderEditor({ actions: { ...NO_ACTIONS, onDeploy, onRecordChange } });
    expect(screen.getByRole('heading', { level: 1, name: 'Water treatment, stage 1' })).toBeTruthy();
    expect(screen.getByRole('link', { name: 'Scenarios' })).toBeTruthy();
    await userEvent.click(screen.getByRole('switch', { name: 'Record run' }));
    expect(onRecordChange).toHaveBeenCalledWith(true);
    await userEvent.click(screen.getByRole('button', { name: 'Deploy scenario' }));
    expect(onDeploy).toHaveBeenCalledOnce();
    expect(screen.getByRole('button', { name: 'Build images' })).toBeTruthy();
  });

  it('replaces the switch with a fixed mark when an actor node records every run', () => {
    renderEditor({ run: { phase: 'stopped', record: true, actorNode: 'kali-agent' } });
    expect(screen.queryByRole('switch')).toBeNull();
    expect(screen.getByText('Always recorded')).toBeTruthy();
  });

  it('shows Recording during a recorded run, and Pause and Stop while running', () => {
    renderEditor({ run: { phase: 'running', record: true }, terminalTabs: RUNNING_TABS });
    expect(screen.getByText('Recording')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Pause' })).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Stop scenario' })).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Deploy scenario' })).toBeNull();
  });

  it('makes Resume the primary action when paused', () => {
    renderEditor({ run: { phase: 'paused', record: false } });
    expect(screen.getByRole('button', { name: 'Resume' }).className).toContain('hs-btn--primary');
  });

  it('opens Version control from the branch', async () => {
    renderEditor();
    await userEvent.click(screen.getByRole('button', { name: 'Version control: branch main, 2 changes' }));
    expect(screen.getByRole('complementary', { name: 'Version control' })).toBeTruthy();
  });
});

describe('ScenarioEditor panels', () => {
  it('toggles the library from Add node, which reports its state', async () => {
    renderEditor();
    const add = screen.getByRole('button', { name: 'Add node' });
    expect(add.getAttribute('aria-pressed')).toBe('true');
    expect(screen.getByRole('complementary', { name: 'Node library' })).toBeTruthy();
    await userEvent.click(add);
    expect(screen.queryByRole('complementary', { name: 'Node library' })).toBeNull();
    expect(add.getAttribute('aria-pressed')).toBe('false');
  });

  it('toggles the library with N and the terminal with Ctrl+J, but not while typing', async () => {
    renderEditor();
    const search = screen.getByRole('searchbox', { name: 'Search node types' });
    await userEvent.type(search, 'n');
    expect(screen.getByRole('complementary', { name: 'Node library' })).toBeTruthy();
    screen.getByRole('button', { name: 'Fit to content' }).focus();
    await userEvent.keyboard('n');
    expect(screen.queryByRole('complementary', { name: 'Node library' })).toBeNull();
    await userEvent.keyboard('{Control>}j{/Control}');
    // No tabs yet: the open dock still shows its bar with the summary.
    expect(screen.getByText(/No deployment yet/)).toBeTruthy();
  });

  it('opens one right-hand panel at a time from the activity bar', async () => {
    renderEditor();
    const bar = screen.getByRole('group', { name: 'Panels' });
    await userEvent.click(within(bar).getByRole('button', { name: 'Scenario files' }));
    expect(screen.getByRole('complementary', { name: 'Scenario files' })).toBeTruthy();
    await userEvent.click(within(bar).getByRole('button', { name: 'Version control' }));
    expect(screen.queryByRole('complementary', { name: 'Scenario files' })).toBeNull();
    expect(screen.getByText('vcs content')).toBeTruthy();
    await userEvent.click(within(bar).getByRole('button', { name: 'Version control' }));
    expect(screen.queryByRole('complementary', { name: 'Version control' })).toBeNull();
  });
});

describe('ScenarioEditor library', () => {
  it('groups types by category, with My nodes last, and remembers closed groups', async () => {
    const { unmount } = renderEditor();
    const library = screen.getByRole('complementary', { name: 'Node library' });
    const groups = [...library.querySelectorAll('summary')].map((g) => g.textContent);
    expect(groups[0]).toMatch(/^Field/);
    expect(groups[groups.length - 1]).toMatch(/^My nodes/);
    expect(within(library).getByRole('button', { name: 'OpenPLC' })).toBeTruthy();
    // Closing Control hides its types and survives a remount.
    const control = within(library).getByText('Control').closest('summary');
    if (!control) throw new Error('no Control summary');
    await userEvent.click(control);
    unmount();
    renderEditor();
    const details = screen.getByText('Control').closest('details');
    expect(details?.open).toBe(false);
  });

  it('searches every group, closed ones included, and offers to clear a search with no match', async () => {
    localStorage.setItem('heracles.editor.libraryClosedGroups', JSON.stringify(['control']));
    renderEditor();
    const search = screen.getByRole('searchbox', { name: 'Search node types' });
    await userEvent.type(search, 'openplc');
    expect(screen.getByText('Control').closest('details')?.open).toBe(true);
    await userEvent.clear(search);
    await userEvent.type(search, 'zzz');
    expect(screen.getByText('No node types match "zzz"')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Clear search' }));
    expect((search as HTMLInputElement).value).toBe('');
  });

  it('keeps rows readable while deployed, the reason said once over the canvas', () => {
    renderEditor({ run: { phase: 'running', record: false } });
    const row = screen.getByRole('button', { name: 'OpenPLC' });
    expect(row.getAttribute('aria-disabled')).toBeNull();
    expect(row.getAttribute('draggable')).toBe('false');
    expect(screen.getAllByText('Stop the scenario to add or remove nodes and links.')).toHaveLength(1);
  });

  it('carries the type id when a row is dragged', () => {
    renderEditor();
    const data = new Map<string, string>();
    const dataTransfer = {
      setData: (k: string, v: string) => data.set(k, v),
      effectAllowed: 'none',
    };
    fireEvent.dragStart(screen.getByRole('button', { name: 'OpenPLC' }), { dataTransfer });
    expect(data.get('application/x-heracles-node-type')).toBe('openplc');
  });
});

describe('ScenarioEditor type card', () => {
  /** The open card, found by its type's name. */
  // jsdom never shows a popover, so the card is hidden to role queries and has no computed name.
  const card = (name: string) => {
    const found = screen
      .getAllByRole('dialog', { hidden: true })
      .find((d) => d.getAttribute('aria-label') === name);
    if (!found) throw new Error(`no card for ${name}`);
    return found;
  };

  it('opens on click, beside the row, and shows only the fields the type sets', async () => {
    renderEditor({ usage: SAMPLE_USAGE });
    const row = screen.getByRole('button', { name: 'OpenPLC' });
    await userEvent.click(row);
    expect(row.getAttribute('aria-expanded')).toBe('true');
    const c = card('OpenPLC');
    expect(row.getAttribute('aria-controls')).toBe(c.id);
    expect(document.activeElement).toBe(c);
    expect(c.textContent).toContain('Built in');
    expect(c.textContent).toContain('Control');
    expect(within(c).getByText('Runtime').nextElementSibling?.textContent).toBe('Container');
    expect(within(c).getByText('openplc-runner:3.0').tagName).toBe('CODE');
    expect(within(c).queryByText('Needs')).toBeNull();
    expect(within(c).getByText(/Inputs, any/)).toBeTruthy();
    expect(c.textContent).toContain('2 nodes: openplc-1, openplc-2');
    expect(within(c).getByText('Or drag it onto the canvas.')).toBeTruthy();
  });

  it('opens on Enter, and Esc closes it and returns focus to the row', async () => {
    renderEditor();
    const row = screen.getByRole('button', { name: 'Access point' });
    row.focus();
    await userEvent.keyboard('{Enter}');
    const c = card('Access point');
    expect(c.textContent).toContain('wlan0, access point');
    expect(c.textContent).toContain('Not on the canvas yet.');
    expect(within(c).getByText('Runs as')).toBeTruthy();
    await userEvent.keyboard('{Escape}');
    expect(screen.queryByRole('dialog', { hidden: true })).toBeNull();
    expect(document.activeElement).toBe(row);
    // The library stays: the card took the Esc.
    expect(screen.getByRole('complementary', { name: 'Node library' })).toBeTruthy();
  });

  it('is replaced by another row, closed by its own row, and by a click elsewhere', async () => {
    renderEditor();
    await userEvent.click(screen.getByRole('button', { name: 'OpenPLC' }));
    await userEvent.click(screen.getByRole('button', { name: 'Engineering workstation' }));
    expect(screen.getAllByRole('dialog', { hidden: true })).toHaveLength(1);
    const vm = card('Engineering workstation');
    expect(vm.textContent).toContain('Virtual machine');
    expect(vm.textContent).toContain('KVM on an x86 host');
    expect(within(vm).getByText('Disk image')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Engineering workstation' }));
    expect(screen.queryByRole('dialog', { hidden: true })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'OpenPLC' }));
    await userEvent.click(screen.getByRole('region', { name: 'Topology canvas' }));
    expect(screen.queryByRole('dialog', { hidden: true })).toBeNull();
  });

  it('closes from its Close button, back on the row', async () => {
    renderEditor();
    const row = screen.getByRole('button', { name: 'OpenPLC' });
    await userEvent.click(row);
    await userEvent.click(within(card('OpenPLC')).getByRole('button', { name: 'Close', hidden: true }));
    expect(screen.queryByRole('dialog', { hidden: true })).toBeNull();
    expect(document.activeElement).toBe(row);
  });

  it('adds the next node in a free place and offers Undo', async () => {
    const onPlace = vi.fn();
    const onUndoPlace = vi.fn();
    renderEditor({
      usage: SAMPLE_USAGE,
      occupied: [{ x: -120, y: -40, width: 240, height: 80 }],
      onPlace,
      onUndoPlace,
    });
    await userEvent.click(screen.getByRole('button', { name: 'OpenPLC' }));
    await userEvent.click(
      within(card('OpenPLC')).getByRole('button', { name: 'Add to canvas', hidden: true }),
    );
    expect(onPlace).toHaveBeenCalledWith(expect.objectContaining({ id: 'openplc' }), {
      name: 'openplc-3',
      // jsdom has no layout: the middle is the origin, taken, so the node goes one row away.
      position: { x: -120, y: -140 },
    });
    expect(screen.queryByRole('dialog', { hidden: true })).toBeNull();
    // The toast, not the live region that repeats its text for screen readers.
    const added = screen.getByText('Added openplc-3', { ignore: '[aria-live]' }).closest('li');
    if (!added) throw new Error('no toast');
    await userEvent.click(within(added).getByRole('button', { name: 'Undo' }));
    expect(onUndoPlace).toHaveBeenCalledWith('openplc-3');
  });

  it('says why nothing can be added while deployed, and a type without a description', async () => {
    const onPlace = vi.fn();
    renderEditor({ run: { phase: 'running', record: false }, onPlace });
    await userEvent.click(screen.getByRole('button', { name: 'Caldera' }));
    const c = card('Caldera');
    expect(c.textContent).toContain('My nodes');
    expect(c.textContent).toContain('No description yet. Add one in My nodes.');
    expect(within(c).getByText('Stop the scenario to add nodes.')).toBeTruthy();
    expect(within(c).queryByRole('button', { name: 'Add to canvas', hidden: true })).toBeNull();
    expect(within(c).queryByText('Or drag it onto the canvas.')).toBeNull();
    expect(onPlace).not.toHaveBeenCalled();
  });
});

describe('ScenarioEditor run', () => {
  it('says why the topology is locked while deployed', () => {
    renderEditor({ run: { phase: 'running', record: false } });
    expect(screen.getByText('Stop the scenario to add or remove nodes and links.')).toBeTruthy();
  });

  it('opens the terminal on the deploy log when a deploy starts', () => {
    const { rerenderWith } = renderEditor({ terminalTabs: RUNNING_TABS });
    expect(screen.queryByRole('tablist')).toBeNull();
    rerenderWith({ run: { phase: 'starting', record: false }, terminalTabs: RUNNING_TABS });
    expect(screen.getByRole('tab', { name: 'Deploy', selected: true })).toBeTruthy();
  });

  it('shows the failure with its remedy, and Show log brings the log back', async () => {
    const onBuild = vi.fn();
    renderEditor({
      run: {
        phase: 'failed',
        record: false,
        failure: { title: 'Deploy failed at plc-1.', detail: 'Build the images.' },
      },
      terminalTabs: FAILED_TABS,
      actions: { ...NO_ACTIONS, onBuild },
    });
    expect(screen.getByText('Deploy failed at plc-1.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Hide the terminal' }));
    await userEvent.click(screen.getByRole('button', { name: 'Show log' }));
    expect(screen.getByRole('tab', { name: 'Deploy (failed)', selected: true })).toBeTruthy();
    const canvas = screen.getByRole('region', { name: 'Topology canvas' });
    await userEvent.click(within(canvas).getByRole('button', { name: 'Build images' }));
    expect(onBuild).toHaveBeenCalledOnce();
  });

  it('keeps edits locally when the backend is down, and retries on request', async () => {
    const onRetryConnection = vi.fn();
    renderEditor({ online: false, actions: { ...NO_ACTIONS, onRetryConnection } });
    // The toast region holds an alert of its own, empty until a toast is urgent.
    const alerts = screen
      .getAllByRole('alert')
      .map((a) => a.textContent)
      .join(' ');
    expect(alerts).toContain('Your edits are kept in this tab');
    expect(screen.getByText('Not saved')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Deploy scenario' })).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Retry now' }));
    expect(onRetryConnection).toHaveBeenCalledOnce();
  });

  it('shows how to start an empty scenario, and a loading state', () => {
    const { unmount } = renderEditor({ empty: true, onOpenTutorial: () => undefined });
    expect(screen.getByText('Start the topology')).toBeTruthy();
    unmount();
    renderEditor({ loading: true });
    expect(screen.getByRole('status').textContent).toBe('Loading scenario');
  });

  it('shows the keyboard shortcuts from the More menu and on ?', async () => {
    renderEditor();
    await userEvent.click(screen.getByRole('button', { name: 'More actions' }));
    await userEvent.click(screen.getByRole('menuitem', { name: /Keyboard shortcuts/, hidden: true }));
    const dialog = screen.getByRole('dialog', { name: 'Keyboard shortcuts' });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Done' }));
    expect(screen.queryByRole('dialog', { name: 'Keyboard shortcuts' })).toBeNull();
    fireEvent.keyDown(screen.getByRole('button', { name: 'More actions' }), { key: '?' });
    expect(screen.getByRole('dialog', { name: 'Keyboard shortcuts' })).toBeTruthy();
  });

  it('refuses Clear canvas while deployed, with the reason', async () => {
    renderEditor({ run: { phase: 'running', record: false } });
    await userEvent.click(screen.getByRole('button', { name: 'More actions' }));
    const clear = screen.getByRole('menuitem', { name: /Clear canvas/, hidden: true });
    expect(clear.getAttribute('aria-disabled')).toBe('true');
    expect(clear.textContent).toContain('Stop the scenario to clear the canvas.');
  });
});

describe('ScenarioEditor drawing and view', () => {
  it('offers the six drawing tools with their keys, and says why Image is not available', async () => {
    const onDraw = vi.fn();
    renderEditor({ onDraw, hasImages: false });
    await userEvent.click(screen.getByRole('button', { name: 'Draw' }));
    const menu = screen
      .getByRole('menuitem', { name: /^Area/, hidden: true })
      .closest<HTMLElement>('[role="menu"]');
    if (!menu) throw new Error('no Draw menu');
    const items = within(menu).getAllByRole('menuitem', { hidden: true });
    expect(items.map((i) => i.querySelector('kbd')?.textContent)).toEqual(['A', 'B', 'F', 'T', 'G', 'I']);
    const image = screen.getByRole('menuitem', { name: /Image/, hidden: true });
    expect(image.getAttribute('aria-disabled')).toBe('true');
    expect(image.textContent).toContain('Upload an image to src/files first.');
    await userEvent.click(screen.getByRole('menuitem', { name: /Flow/, hidden: true }));
    expect(onDraw).toHaveBeenCalledWith('flow');
  });

  it('shows the overlays the View menu turns on and remembers the choice in the browser', async () => {
    const first = renderEditor({ overlays: { legend: { media: ['ethernet'] } } });
    await userEvent.click(screen.getByRole('button', { name: 'View' }));
    await userEvent.click(screen.getByRole('menuitemcheckbox', { name: 'Link legend', hidden: true }));
    expect(screen.getByRole('region', { name: 'Legend' })).toBeTruthy();
    first.unmount();
    renderEditor({ overlays: { legend: { media: ['ethernet'] } } });
    expect(screen.getByRole('region', { name: 'Legend' })).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Close legend' }));
    expect(screen.queryByRole('region', { name: 'Legend' })).toBeNull();
    expect(JSON.parse(localStorage.getItem('heracles.editor.view') ?? '{}')).toMatchObject({ legend: false });
  });

  it('ignores a stored view it cannot read', () => {
    localStorage.setItem('heracles.editor.view', '{"legend": "yes", "grid": false, "other": true}');
    renderEditor();
    expect(screen.getByRole('region', { name: 'Topology canvas' }).className).not.toContain(
      'sc-ed__canvas--grid',
    );
    expect(screen.queryByRole('region', { name: 'Legend' })).toBeNull();
  });
});

describe('ScenarioEditorScreen', () => {
  const SCENARIO = {
    id: 'swat-s1',
    name: 'Water treatment, stage 1',
    nodeTypes: [],
    links: 0,
    revision: 'r1',
    phase: 'stopped' as const,
    updatedAt: '2026-12-14T10:00:00Z',
  };
  /** The screen on the sample canvas, with `manage` as its More menu calls. */
  const renderScreen = (
    manage: ScenarioManageCalls = sampleScenarioCalls(),
    at = '/scenarios/swat-s1',
    save?: () => Promise<void>,
  ) => {
    const opened = { ...sampleOpened(), ...(save && { save }) };
    const editor = (
      <ScenarioEditorScreen
        scenario={SCENARIO}
        opened={opened}
        onReload={() => undefined}
        editing={SAMPLE_EDITING}
        manage={manage}
        runCalls={sampleRunCalls()}
        connectShell={fakeShell}
      />
    );
    const router = createMemoryRouter(
      [
        { path: '/scenarios/:id', element: editor },
        { path: '/scenarios', element: <p>the list</p> },
      ],
      { initialEntries: [at] },
    );
    render(
      <ToastProvider>
        <RouterProvider router={router} />
      </ToastProvider>,
    );
    return { ...opened, router };
  };
  /** Deletes a node, then leaves for the scenario list before the autosave is due. */
  const editAndLeave = async (router: ReturnType<typeof renderScreen>['router']) => {
    const [node] = within(screen.getByRole('region', { name: 'Topology canvas' })).getAllByRole('button', {
      name: /^plc-1/,
    });
    act(() => {
      node?.focus();
    });
    await userEvent.keyboard('{Delete}');
    await act(() => router.navigate('/scenarios'));
  };
  /** Chooses an entry of the More menu. */
  const more = async (entry: string) => {
    await userEvent.click(screen.getByRole('button', { name: 'More actions' }));
    await userEvent.click(screen.getByRole('menuitem', { name: new RegExp(entry), hidden: true }));
  };

  it('saves the canvas before it leaves for another page', async () => {
    const save = vi.fn(() => Promise.resolve());
    const { router } = renderScreen(undefined, undefined, save);
    await editAndLeave(router);
    expect(await screen.findByText('the list')).toBeTruthy();
    expect(save).toHaveBeenCalledOnce();
  });

  it('asks before it leaves with a change the backend refused', async () => {
    const save = vi.fn(() => Promise.reject(new ApiError('node name taken', 'invalid')));
    const { router } = renderScreen(undefined, undefined, save);
    await editAndLeave(router);
    const dialog = await screen.findByRole('dialog', { name: 'Leave without saving?' });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Keep editing' }));
    expect(router.state.location.pathname).toBe('/scenarios/swat-s1');
    await act(() => router.navigate('/scenarios'));
    await userEvent.click(await screen.findByRole('button', { name: 'Discard changes' }));
    expect(await screen.findByText('the list')).toBeTruthy();
  });

  it('names the browser tab after the scenario', () => {
    renderScreen();
    expect(document.title).toBe('Water treatment, stage 1 - Heracles');
    expect(screen.queryByRole('separator', { name: 'Resize the Problems panel' })).toBeNull();
  });

  it('opens on its Problems when the address asks, as a refused deploy elsewhere offers', () => {
    renderScreen(sampleScenarioCalls(), '/scenarios/swat-s1?panel=problems');
    expect(screen.getByRole('separator', { name: 'Resize the Problems panel' })).toBeTruthy();
  });

  it('saves the details at the newest revision and records the one the write made', async () => {
    const edit = vi.fn(() => Promise.resolve('r2'));
    const opened = renderScreen({ ...sampleScenarioCalls(), edit });
    await more('Edit details');
    const dialog = screen.getByRole('dialog');
    await userEvent.type(within(dialog).getByLabelText(/Description/), 'Intake');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save details' }));
    expect(
      (await screen.findAllByText('Saved the details of Water treatment, stage 1.')).length,
    ).toBeGreaterThan(0);
    expect(edit).toHaveBeenCalledWith(expect.objectContaining({ id: 'swat-s1', revision: 'r1' }), {
      description: 'Intake',
      icon: '',
    });
    expect(opened.revisions.latest('r1')).toBe('r2');
  });

  it('exports with the secrets only when asked, and duplicates under a new id', async () => {
    const calls = sampleScenarioCalls();
    const exportArchive = vi.fn(() => Promise.resolve());
    const duplicate = vi.fn(() => Promise.resolve());
    renderScreen({ ...calls, exportArchive, duplicate });
    await more('Export archive');
    let dialog = screen.getByRole('dialog');
    await userEvent.click(within(dialog).getByRole('checkbox', { name: /Include secrets/ }));
    await userEvent.click(within(dialog).getByRole('button', { name: 'Export' }));
    expect(exportArchive).toHaveBeenCalledWith('swat-s1', true);
    await more('Duplicate');
    dialog = screen.getByRole('dialog');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Duplicate' }));
    expect((await screen.findAllByText(/Duplicated Water treatment, stage 1 as/)).length).toBeGreaterThan(0);
    expect(duplicate).toHaveBeenCalledWith(
      expect.objectContaining({ id: 'swat-s1', revision: 'r1' }),
      expect.objectContaining({ name: 'Water treatment, stage 1 copy' }),
    );
  });
});
