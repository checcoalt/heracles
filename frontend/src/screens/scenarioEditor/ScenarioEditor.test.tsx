import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createMemoryRouter, MemoryRouter, RouterProvider } from 'react-router-dom';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { create } from '@bufbuild/protobuf';
import { managementClient, vcsClient } from '../../api/client';
import { ApiError } from '../../api/errors';
import {
  ListScenarioFilesResponseSchema,
  PutScenarioFileResponseSchema,
} from '../../api/generated/heracles/v1/management_pb';
import { NodeSchema, NodeTypeSchema, type NodeType } from '../../api/generated/heracles/v1/topology_pb';
import type { RunCalls } from '../../api/run';
import { libraryFromWire, type DeclaredSignals, type OpenScenario } from '../../api/topology';
import { DEFAULT_ICON } from '../../icons/namedIcon';
import { SAMPLE_MODEL } from './canvas/sampleModel';
import { ToastProvider } from '../../components';
import { FAILED_TABS, NO_ACTIONS, RUNNING_TABS } from './sampleEditor';
import type { Snapshot } from './dialogs/snapshots';
import { SampleEditor, type SampleEditorProps } from './SampleEditor';
import { ScenarioEditorScreen, type ScenarioManageCalls } from './ScenarioEditorScreen';
import { sampleRunCalls } from './sampleRun';
import { fakeShell, useSampleTerminal } from './terminal/sampleTerminal';
import { AUTOSAVE_MS } from './useAutosave';
import { sampleOpened } from './sampleEditor';
import { sampleScenarioCalls } from '../../features/scenarios/sampleScenarios';

const PANELS = { vcs: <p>vcs content</p>, files: <p>files content</p> };

function renderEditor(props: Partial<SampleEditorProps> = {}) {
  const all = { panels: PANELS, ...props };
  const view = render(
    <MemoryRouter>
      <ToastProvider>
        <SampleEditor {...all} />
      </ToastProvider>
    </MemoryRouter>,
  );
  return {
    ...view,
    rerenderWith: (next: Partial<SampleEditorProps>) => {
      view.rerender(
        <MemoryRouter>
          <ToastProvider>
            <SampleEditor {...all} {...next} />
          </ToastProvider>
        </MemoryRouter>,
      );
    },
  };
}

beforeEach(() => {
  localStorage.clear();
});

/** An open menu by its label; jsdom never shows a popover, so its accessible name is not computed. */
function nodeMenu(name: string): HTMLElement {
  fireEvent.contextMenu(screen.getByRole('button', { name: new RegExp(`^${name}\\s*,`) }), {
    clientX: 300,
    clientY: 300,
  });
  const menus = screen.getAllByRole('menu', { hidden: true });
  const el = menus.find((m) => m.getAttribute('aria-label') === `Actions for ${name}`);
  if (!el) throw new Error(`no menu for ${name}`);
  return el;
}

describe('ScenarioEditor vm actions', () => {
  /** The sample topology with two running vms, each with a graphical display. */
  const VMS = ['vm-a', 'vm-b'];
  const first = SAMPLE_MODEL.nodes.slice(0, 2);
  const model = {
    ...SAMPLE_MODEL,
    links: [],
    buses: [],
    nodes: first.map((n, i) => {
      const name = VMS[i] ?? '';
      const wire = create(NodeSchema, { name, runtime: 'vm', vm: { disk: 'a.qcow2', display: 'graphical' } });
      return { ...n, node: { ...n.node, name, wire } };
    }),
  };
  const running = {
    model,
    run: { phase: 'running' as const, record: false },
    terminalNodes: VMS.map((name) => ({ name, running: true })),
  };

  it('opens the display of a vm in its own browser tab', async () => {
    const open = vi.spyOn(window, 'open').mockReturnValue(null);
    renderEditor(running);
    const item = within(nodeMenu('vm-a')).getByRole('menuitem', { name: 'Open display', hidden: true });
    await userEvent.click(item);
    expect(open).toHaveBeenCalledWith('/scenarios/swat-s1/nodes/vm-a/display', '_blank', 'noopener');
    open.mockRestore();
  });

  it('asks before it restarts a vm, from its card and from its menu, saying what is lost', async () => {
    const onRestartNode = vi.fn();
    renderEditor({ ...running, onRestartNode });
    fireEvent.focus(screen.getByRole('button', { name: /^vm-a\s*,/ }));
    await userEvent.click(screen.getByRole('button', { name: 'Restart node' }));
    expect(screen.getByRole('dialog', { name: 'Restart vm-a?' }).textContent).toMatch(/disk.*snapshots/);
    await userEvent.click(screen.getByRole('button', { name: 'Cancel', hidden: true }));
    expect(onRestartNode).not.toHaveBeenCalled();
    await userEvent.click(
      within(nodeMenu('vm-b')).getByRole('menuitem', { name: 'Restart node', hidden: true }),
    );
    const dialog = screen.getByRole('dialog', { name: 'Restart vm-b?' });
    expect(onRestartNode).not.toHaveBeenCalled();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Restart node', hidden: true }));
    expect(onRestartNode).toHaveBeenCalledExactlyOnceWith('vm-b');
  });

  it('keeps a late list of snapshots, or its failure, out of the dialog of another vm', async () => {
    const answers = new Map<string, { resolve: (l: Snapshot[]) => void; reject: (e: Error) => void }>();
    const list = (node: string) =>
      new Promise<Snapshot[]>((resolve, reject) => {
        answers.set(node, { resolve, reject });
      });
    renderEditor({ ...running, snapshots: { list, take: vi.fn(), restore: vi.fn() } });
    const restore = async (name: string) => {
      const item = within(nodeMenu(name)).getByRole('menuitem', { name: 'Restore snapshot', hidden: true });
      await userEvent.click(item);
    };
    const snap = (name: string): Snapshot[] => [{ name, taken: new Date(0), sizeBytes: 1 }];

    await restore('vm-a');
    const a = answers.get('vm-a');
    await userEvent.click(screen.getByRole('button', { name: 'Cancel', hidden: true }));
    await restore('vm-b');
    await act(async () => {
      a?.reject(new Error('not ready'));
      await Promise.resolve();
    });
    expect(screen.getByRole('heading', { name: 'Restore vm-b', hidden: true })).toBeTruthy();
    expect(screen.queryByText('Could not list the snapshots of vm-a.')).toBeNull();
    await act(async () => {
      answers.get('vm-b')?.resolve(snap('of-b'));
      await Promise.resolve();
    });
    expect(screen.getByRole('radio', { name: /of-b/, hidden: true })).toBeTruthy();
  });
});

describe('ScenarioEditor node tabs and restart', () => {
  /** The editor on a running scenario, with node tabs that open and close. */
  function Running(props: Partial<SampleEditorProps>) {
    const { tabs, onOpenTab, onCloseTab } = useSampleTerminal(RUNNING_TABS.slice(0, 1));
    return (
      <SampleEditor
        run={{ phase: 'running', record: false }}
        terminalNodes={[{ name: 'plc-1', running: true }]}
        terminalTabs={tabs}
        onOpenTerminalTab={onOpenTab}
        onCloseTerminalTab={onCloseTab}
        initial={{ terminalOpen: true }}
        {...props}
      />
    );
  }
  const renderRunning = (props: Partial<SampleEditorProps> = {}) =>
    render(
      <MemoryRouter>
        <ToastProvider>
          <Running {...props} />
        </ToastProvider>
      </MemoryRouter>,
    );
  /** The menu of plc-1, whose label also starts the names of its pins. */
  const plcMenu = () => {
    const canvas = within(screen.getByRole('region', { name: 'Topology canvas' }));
    const [body] = canvas.getAllByRole('button', { name: /^plc-1/ });
    if (!body) throw new Error('no plc-1');
    fireEvent.contextMenu(body, { clientX: 320, clientY: 300 });
    return screen.getByRole('menu', { name: 'Actions for plc-1', hidden: true });
  };
  const choose = async (name: string) => {
    await userEvent.click(within(plcMenu()).getByRole('menuitem', { name, hidden: true }));
  };

  it('shows the shell or the log asked for on the canvas, also after its tab was closed', async () => {
    renderRunning();
    await choose('Shell');
    expect(screen.getByRole('tab', { name: 'plc-1 shell', selected: true })).toBeTruthy();
    await choose('Logs');
    expect(screen.getByRole('tab', { name: 'plc-1 logs', selected: true })).toBeTruthy();
    screen.getByRole('tab', { name: 'plc-1 logs' }).focus();
    await userEvent.keyboard('{Delete}');
    expect(screen.queryByRole('tab', { name: 'plc-1 logs' })).toBeNull();
    await choose('Logs');
    expect(screen.getByRole('tab', { name: 'plc-1 logs', selected: true })).toBeTruthy();
    await choose('Shell');
    expect(screen.getAllByRole('tab', { name: /^plc-1 shell/ })).toHaveLength(1);
  });

  it('offers Stop and Start only while the scenario runs', () => {
    const ops = { onStopNode: vi.fn(), onStartNode: vi.fn() };
    const offered = () =>
      within(plcMenu())
        .getAllByRole('menuitem', { hidden: true })
        .flatMap((i) => /(Stop|Start) node/.exec(i.textContent)?.[0] ?? []);
    const at = (phase: 'running' | 'paused' | 'stopping', running: boolean) => {
      const { unmount } = renderRunning({
        ...ops,
        run: { phase, record: false },
        terminalNodes: [{ name: 'plc-1', running }],
      });
      const items = offered();
      unmount();
      return items;
    };
    expect(at('running', true)).toEqual(['Stop node']);
    expect(at('running', false)).toEqual(['Start node']);
    for (const phase of ['paused', 'stopping'] as const)
      expect([...at(phase, true), ...at(phase, false)], phase).toEqual([]);
  });

  it('restarts a node from its menu, only while the scenario runs', async () => {
    const onRestartNode = vi.fn();
    const { unmount } = renderRunning({ onRestartNode });
    await choose('Restart node');
    expect(onRestartNode).toHaveBeenCalledExactlyOnceWith('plc-1');
    expect(screen.queryByRole('dialog', { name: 'Restart plc-1?' })).toBeNull();
    unmount();
    renderRunning({ onRestartNode, run: { phase: 'stopping', record: false } });
    expect(within(plcMenu()).queryByRole('menuitem', { name: 'Restart node', hidden: true })).toBeNull();
  });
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

  it('shows after a failed run whether Deploy again records, and lets it change', async () => {
    const onRecordChange = vi.fn();
    renderEditor({ run: { phase: 'failed', record: true }, actions: { ...NO_ACTIONS, onRecordChange } });
    expect(screen.getByRole('button', { name: 'Deploy again' })).toBeTruthy();
    const record = screen.getByRole<HTMLInputElement>('switch', { name: 'Record run' });
    expect(record.checked).toBe(true);
    await userEvent.click(record);
    expect(onRecordChange).toHaveBeenCalledWith(false);
  });

  it.each(['stopped', 'failed'] as const)('says that an actor node records every run, when %s', (phase) => {
    renderEditor({ run: { phase, record: true, actorNode: 'kali-agent' } });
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
  /** The groups of the library, in order. */
  const groups = () =>
    within(screen.getByRole('complementary', { name: 'Node library' })).getAllByRole<HTMLDetailsElement>(
      'group',
    );
  /** Whether the group titled Control is open. */
  const controlOpen = () => groups().find((g) => within(g).queryByText('Control'))?.open;

  it('groups types by category, with My nodes last, and remembers closed groups', async () => {
    const { unmount } = renderEditor();
    const library = screen.getByRole('complementary', { name: 'Node library' });
    const titles = groups().map((g) => g.textContent);
    expect(titles[0]).toMatch(/^Field/);
    expect(titles.at(-1)).toMatch(/^My nodes/);
    expect(within(library).getByRole('button', { name: 'OpenPLC' })).toBeTruthy();
    // A type of the user's own with a category sits with its peers; one without, in My nodes.
    const groupOf = (name: string) =>
      groups().find((g) => within(g).queryByRole('button', { name }))?.textContent;
    expect(groupOf('Lab router')).toMatch(/^Network/);
    expect(groupOf('Caldera')).toMatch(/^My nodes/);
    // Closing Control hides its types and survives a remount.
    expect(controlOpen()).toBe(true);
    await userEvent.click(within(library).getByText('Control'));
    unmount();
    renderEditor();
    expect(controlOpen()).toBe(false);
  });

  it('searches every group, closed ones included, and offers to clear a search with no match', async () => {
    localStorage.setItem('heracles.editor.libraryClosedGroups', JSON.stringify(['control']));
    renderEditor();
    const search = screen.getByRole('searchbox', { name: 'Search node types' });
    await userEvent.type(search, 'openplc');
    expect(controlOpen()).toBe(true);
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
    expect(
      screen.getAllByText('Stop the scenario to change the topology.', { selector: '.sc-ed__lock' }),
    ).toHaveLength(1);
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
    renderEditor();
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
    expect(c.textContent).toContain('1 node: plc-1');
    expect(within(c).getByText('Or drag it.')).toBeTruthy();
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

  it('leads to a copy of a built-in type, and offers none of a type of the user', async () => {
    renderEditor();
    await userEvent.click(screen.getByRole('button', { name: 'Router' }));
    const copy = within(card('Router')).getByRole('link', { name: 'Duplicate', hidden: true });
    expect(copy.getAttribute('href')).toBe('/my-nodes/router');
    await userEvent.click(screen.getByRole('button', { name: 'Lab router' }));
    expect(within(card('Lab router')).queryByRole('link', { hidden: true })).toBeNull();
  });

  it('says why nothing can be added while deployed, and a type without a description', async () => {
    renderEditor({ run: { phase: 'running', record: false } });
    await userEvent.click(screen.getByRole('button', { name: 'Caldera' }));
    const c = card('Caldera');
    expect(c.textContent).toContain('My nodes');
    expect(c.textContent).toContain('No description yet. Add one in My nodes.');
    expect(within(c).getByText('Stop the scenario to change the topology.')).toBeTruthy();
    expect(within(c).queryByRole('button', { name: 'Add to canvas', hidden: true })).toBeNull();
    expect(within(c).queryByText('Or drag it.')).toBeNull();
  });
});

describe('ScenarioEditor run', () => {
  it('says why the topology is locked while deployed', () => {
    renderEditor({ run: { phase: 'running', record: false } });
    expect(
      screen.getByText('Stop the scenario to change the topology.', { selector: '.sc-ed__lock' }),
    ).toBeTruthy();
  });

  /** Double clicks the first link of the sample canvas, which the canvas has clean. */
  const openFirstLink = () => {
    const link = document.querySelector('.sc-topo-hit');
    if (!link) throw new Error('the sample has links');
    fireEvent.doubleClick(link);
  };

  it('changes a running link from its dialog, by the deployed values and not the canvas ones', async () => {
    const onConditionLink = vi.fn(() => Promise.resolve());
    const ends = { a: { node: 'sw-1', iface: 'eth1' }, b: { node: 'plc-1', iface: 'eth1' } };
    const deployed = { ...ends, aToB: { delayMs: 40 } };
    renderEditor({
      run: { phase: 'running', record: false },
      onConditionLink,
      liveLinks: [{ deployed, current: { ...deployed, bToA: { rateBitsPerSec: 64_000 } } }],
    });
    const undo = screen.getByRole('button', { name: /^Undo/ });
    const before = undo.outerHTML;
    openFirstLink();
    const dialog = await screen.findByRole('dialog', { name: /^Running link/, hidden: true });
    expect(within(dialog).getByText('Scenario: 40 ms')).toBeTruthy();
    expect(within(dialog).getByText("The link has other values than the scenario's.")).toBeTruthy();
    const [loss] = within(dialog).getAllByRole('textbox', { name: /Loss/, hidden: true });
    if (!loss) throw new Error('the dialog has a Loss field');
    await userEvent.type(loss, '5');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Apply now', hidden: true }));
    expect(onConditionLink).toHaveBeenCalledWith(ends.a, { aToB: { delayMs: 40, lossPercent: 5 } });
    // The scenario is untouched: Undo stays as it was
    expect(undo.outerHTML).toBe(before);
  });

  it('shows a link the deployed scenario does not have as the canvas has it, read only', async () => {
    renderEditor({ run: { phase: 'running', record: false }, onConditionLink: () => Promise.resolve() });
    openFirstLink();
    const dialog = await screen.findByRole('dialog', { name: /^Link sw-1/, hidden: true });
    expect(within(dialog).queryByRole('button', { name: 'Apply now', hidden: true })).toBeNull();
  });

  it('opens the terminal on the deploy log when a deploy starts', () => {
    const { rerenderWith } = renderEditor({ terminalTabs: RUNNING_TABS });
    expect(screen.queryByRole('tablist')).toBeNull();
    rerenderWith({ run: { phase: 'starting', record: false }, terminalTabs: RUNNING_TABS });
    expect(screen.getByRole('tab', { name: 'Deploy', selected: true })).toBeTruthy();
  });

  it('opens the terminal on the build log when a build starts', () => {
    const build = { id: 'build', kind: 'build' as const, label: 'Build', lines: [], busy: true };
    const { rerenderWith } = renderEditor({ terminalTabs: [] });
    expect(screen.queryByRole('tablist')).toBeNull();
    rerenderWith({ terminalTabs: [build] });
    expect(screen.getByRole('tab', { name: /^Build/, selected: true })).toBeTruthy();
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

  it('says why the observer paused the scenario, with the way to free space', () => {
    const paused = { phase: 'paused', record: true } as const;
    const { rerenderWith } = renderEditor({ run: { ...paused, pauseReason: 'the disk has 1.9 GiB free' } });
    const canvas = screen.getByRole('region', { name: 'Topology canvas' });
    expect(within(canvas).getByText('Paused: the disk of the recorded runs is nearly full.')).toBeTruthy();
    expect(within(canvas).getByText(/the disk has 1.9 GiB free/)).toBeTruthy();
    rerenderWith({ run: paused });
    expect(within(canvas).queryByText(/nearly full/)).toBeNull();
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

  it('shows how to start an empty scenario', () => {
    const model = { nodes: [], links: [], buses: [], drawings: [] };
    renderEditor({ model });
    expect(screen.getByText('Start the topology')).toBeTruthy();
    const tutorial = screen.getByRole('link', { name: 'Open the first tutorial' });
    expect(tutorial.getAttribute('href')).toBe('/tutorials');
  });

  it('shows the keyboard shortcuts from the More menu and on ?', async () => {
    renderEditor();
    await userEvent.click(screen.getByRole('button', { name: 'More actions' }));
    await userEvent.click(screen.getByRole('menuitem', { name: /Keyboard shortcuts/, hidden: true }));
    const dialog = screen.getByRole('dialog', { name: 'Keyboard shortcuts' });
    // The mark at the top, then the button at the bottom.
    for (const close of within(dialog).getAllByRole('button', { name: 'Close' }).slice(1))
      await userEvent.click(close);
    expect(screen.queryByRole('dialog', { name: 'Keyboard shortcuts' })).toBeNull();
    fireEvent.keyDown(screen.getByRole('button', { name: 'More actions' }), { key: '?' });
    expect(screen.getByRole('dialog', { name: 'Keyboard shortcuts' })).toBeTruthy();
  });

  it('refuses Clear canvas while deployed, with the reason', async () => {
    renderEditor({ run: { phase: 'running', record: false } });
    await userEvent.click(screen.getByRole('button', { name: 'More actions' }));
    const clear = screen.getByRole('menuitem', { name: /Clear canvas/, hidden: true });
    expect(clear.getAttribute('aria-disabled')).toBe('true');
    expect(clear.textContent).toContain('Stop the scenario to change the topology.');
  });
});

describe('ScenarioEditor drawing and view', () => {
  it('offers the six drawing tools with their keys, and says why Image is not available', async () => {
    renderEditor({ files: ['plc/main.st'] });
    await userEvent.click(screen.getByRole('button', { name: 'Draw' }));
    const menu = screen.getByRole('menu', { name: 'Draw' });
    const items = within(menu).getAllByRole('menuitem', { hidden: true });
    expect(items.map((i) => i.querySelector('kbd')?.textContent)).toEqual(['A', 'B', 'F', 'T', 'G', 'I']);
    const image = screen.getByRole('menuitem', { name: /Image/, hidden: true });
    expect(image.getAttribute('aria-disabled')).toBe('true');
    expect(image.textContent).toContain('Upload an image to src/files first.');
    await userEvent.click(screen.getByRole('menuitem', { name: /Flow/, hidden: true }));
    expect(screen.getByText(/^Flow: drag from one end to the other/)).toBeTruthy();
  });

  it('shows the overlays the View menu turns on and remembers the choice in the browser', async () => {
    const { unmount } = renderEditor();
    await userEvent.click(screen.getByRole('button', { name: 'View' }));
    await userEvent.click(screen.getByRole('menuitemcheckbox', { name: 'Link legend', hidden: true }));
    expect(screen.getByRole('region', { name: 'Legend' })).toBeTruthy();
    unmount();
    renderEditor();
    expect(screen.getByRole('region', { name: 'Legend' })).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Close legend' }));
    expect(screen.queryByRole('region', { name: 'Legend' })).toBeNull();
    expect(JSON.parse(localStorage.getItem('heracles.editor.view') ?? '{}')).toMatchObject({ legend: false });
  });

  it('shows the use of the host, read from the backend, when the View menu asks for it', async () => {
    renderEditor({ initial: { view: { resources: true } } });
    expect(await screen.findByText('23%')).toBeTruthy();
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
  /** The screen on the sample canvas, with `manage` as its More menu calls. */
  const renderScreen = (
    manage: ScenarioManageCalls = sampleScenarioCalls(),
    at = '/scenarios/swat-s1',
    over: Partial<OpenScenario> = {},
    runCalls: RunCalls = sampleRunCalls(),
  ) => {
    const opened = {
      ...sampleOpened({ id: 'swat-s1', name: 'Water treatment, stage 1', phase: 'stopped' }),
      ...over,
    };
    const editor = (
      <ScenarioEditorScreen
        opened={opened}
        onReload={() => undefined}
        manage={manage}
        runCalls={runCalls}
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

  it('saves a type of the scenario to My nodes, with the files it needs, and offers it at once', async () => {
    const type = create(NodeTypeSchema, {
      id: 'field_probe',
      node: { runtime: 'image', binds: ['files/probe.py:/probe.py'], ui: { label: 'Field probe' } },
    });
    const nodes = SAMPLE_MODEL.nodes.map((n) =>
      n.node.name === 'plc-1' ? { ...n, node: { ...n.node, descriptor: type } } : n,
    );
    const saveType = vi.fn((t: NodeType) => Promise.resolve(libraryFromWire([t], () => DEFAULT_ICON)[0]));
    renderScreen(undefined, undefined, { model: { ...SAMPLE_MODEL, nodes }, saveType });
    const body = document.querySelector('[data-node="plc-1"] .sc-topo-node__body');
    if (!body) throw new Error('no plc-1');
    fireEvent.contextMenu(body, { clientX: 320, clientY: 300 });
    await userEvent.click(screen.getByRole('menuitem', { name: 'Save to My nodes' }));
    expect(saveType).toHaveBeenCalledWith(type);
    expect((await screen.findAllByText('Saved Field probe to My nodes')).length).toBeGreaterThan(0);
    expect(screen.getAllByText('A scenario that uses it needs files/probe.py.').length).toBeGreaterThan(0);
    // The library has it, so there is nothing left to save.
    fireEvent.contextMenu(body, { clientX: 320, clientY: 300 });
    expect(screen.queryByRole('menuitem', { name: 'Save to My nodes' })).toBeNull();
  });

  it('offers no second shell on a running vm, and says why', async () => {
    const [first] = SAMPLE_MODEL.nodes;
    if (!first) throw new Error('no sample node');
    const wire = create(NodeSchema, { name: 'vm-a', runtime: 'vm', vm: { disk: 'a.qcow2' } });
    const model = {
      ...SAMPLE_MODEL,
      links: [],
      nodes: [{ ...first, node: { ...first.node, name: 'vm-a', wire } }],
    };
    const calls = sampleRunCalls(0, ['vm-a']);
    calls.held.phase = 'running';
    renderScreen(undefined, undefined, { model }, calls);
    expect(await screen.findByRole('button', { name: 'Stop scenario' })).toBeTruthy();
    await userEvent.click(within(nodeMenu('vm-a')).getByRole('menuitem', { name: 'Shell', hidden: true }));
    expect(screen.getByRole('tab', { name: 'vm-a shell', selected: true })).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Open for a node' }));
    const entry = screen.getByRole('menuitem', { name: /^New vm-a shell/, hidden: true });
    expect(entry.getAttribute('aria-disabled')).toBe('true');
    expect(entry.textContent).toContain('A VM has one console');
  });

  it('saves the canvas before it leaves for another page', async () => {
    const save = vi.fn(() => Promise.resolve());
    const { router } = renderScreen(undefined, undefined, { save });
    await editAndLeave(router);
    expect(await screen.findByText('the list')).toBeTruthy();
    expect(save).toHaveBeenCalledOnce();
  });

  it('says that its scenario was deleted, and keeps the canvas on screen', async () => {
    let gone: () => void = () => undefined;
    const watch: OpenScenario['watch'] = (_changed, deleted) => {
      gone = deleted;
      return () => undefined;
    };
    const save = vi.fn(() => Promise.reject(new ApiError('scenario not found', 'not-found')));
    const { router } = renderScreen(undefined, undefined, { save, watch });
    act(gone);
    expect(screen.getByText('This scenario was deleted')).toBeTruthy();
    expect(
      within(screen.getByRole('region', { name: 'Topology canvas' })).getAllByRole('button', {
        name: /^plc-1/,
      }).length,
    ).toBeGreaterThan(0);
    await editAndLeave(router);
    expect(await screen.findByRole('dialog', { name: 'Leave without saving?' })).toBeTruthy();
    expect(screen.getByText('This scenario was deleted')).toBeTruthy();
  });

  it('asks before it leaves with a change the backend refused', async () => {
    const save = vi.fn(() => Promise.reject(new ApiError('node name taken', 'invalid')));
    const { router } = renderScreen(undefined, undefined, { save });
    await editAndLeave(router);
    const dialog = await screen.findByRole('dialog', { name: 'Leave without saving?' });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Keep editing' }));
    expect(router.state.location.pathname).toBe('/scenarios/swat-s1');
    await act(() => router.navigate('/scenarios'));
    await userEvent.click(await screen.findByRole('button', { name: 'Discard changes' }));
    expect(await screen.findByText('the list')).toBeTruthy();
  });

  /** The signals plc-1 declares, by the id the sample canvas gives it. */
  const plcSignals = (over: Partial<DeclaredSignals> = {}) =>
    new Map([['plc-1', { list: [{ name: 'LIT999', output: false }], ...over }]]);
  const plcInputs = () => screen.queryByRole('button', { name: 'Inputs, 1 signals, 0 linked' });

  it('opens on the canvas while the signals are read, says so, and draws them when they arrive', async () => {
    let arrive: (s: ReadonlyMap<string, DeclaredSignals>) => void = () => undefined;
    const save = vi.fn(() => Promise.resolve());
    renderScreen(undefined, undefined, { save, signals: () => new Promise((r) => (arrive = r)) });
    expect(screen.getByRole('region', { name: 'Topology canvas' })).toBeTruthy();
    expect(screen.getByText('Reading signals...')).toBeTruthy();
    expect(plcInputs()).toBeNull();
    // An edit made meanwhile stays, with its undo step.
    await userEvent.click(screen.getByRole('button', { name: 'OpenPLC' }));
    await userEvent.click(screen.getByRole('button', { name: 'Add to canvas', hidden: true }));
    await act(async () => {
      arrive(plcSignals());
      await Promise.resolve();
    });
    expect(screen.queryByText('Reading signals...')).toBeNull();
    expect(plcInputs()).toBeTruthy();
    expect(screen.getByRole('group', { name: 'openplc-1, OpenPLC' })).toBeTruthy();
    // Undo takes back the edit alone: the signals are no step of the history.
    await userEvent.click(screen.getByRole('button', { name: 'Undo add of openplc-1' }));
    expect(screen.queryByRole('group', { name: 'openplc-1, OpenPLC' })).toBeNull();
    expect(plcInputs()).toBeTruthy();
  });

  it('saves nothing when the signals arrive on a canvas nobody changed', async () => {
    vi.useFakeTimers();
    try {
      const save = vi.fn(() => Promise.resolve());
      renderScreen(undefined, undefined, { save, signals: () => Promise.resolve(plcSignals()) });
      await act(() => vi.advanceTimersByTimeAsync(2 * AUTOSAVE_MS));
      expect(plcInputs()).toBeTruthy();
      expect(save).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  it('marks a node whose code does not say its signals with the reason', async () => {
    const error = 'Node "plc-1": files/p.zip does not exist.';
    renderScreen(undefined, undefined, { signals: () => Promise.resolve(plcSignals({ list: [], error })) });
    const mark = await screen.findByRole('img', { name: `Signals not read. ${error}` });
    expect(mark.dataset.tip).toBe(error);
  });

  it('reads the signals again after a save, keeping those shown until the new ones come', async () => {
    const answers: ((s: ReadonlyMap<string, DeclaredSignals>) => void)[] = [];
    const error = 'files/p.zip does not exist.';
    let saved = false;
    renderScreen(undefined, undefined, {
      save: () => {
        saved = true;
        return Promise.resolve();
      },
      signals: () =>
        saved ? new Promise((r) => answers.push(r)) : Promise.resolve(plcSignals({ list: [], error })),
    });
    const mark = { name: `Signals not read. ${error}` };
    expect(await screen.findByRole('img', mark)).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'OpenPLC' }));
    await userEvent.click(screen.getByRole('button', { name: 'Add to canvas', hidden: true }));
    await waitFor(
      () => {
        expect(answers).toHaveLength(1);
      },
      { timeout: 4 * AUTOSAVE_MS },
    );
    expect(screen.queryByText('Reading signals...')).toBeNull();
    expect(screen.getByRole('img', mark)).toBeTruthy();
    await act(async () => {
      answers[0]?.(plcSignals());
      await Promise.resolve();
    });
    expect(screen.queryByRole('img', mark)).toBeNull();
    expect(plcInputs()).toBeTruthy();
  });

  it('gives the reason when the signals cannot be read, and reads them again on Retry', async () => {
    let down = true;
    const signals = () =>
      down
        ? Promise.reject(new ApiError('Docker is not reachable.', 'unreachable'))
        : Promise.resolve(plcSignals());
    renderScreen(undefined, undefined, { signals });
    expect(await screen.findByText('Could not load the signals.')).toBeTruthy();
    expect(screen.getByText('Docker is not reachable.')).toBeTruthy();
    down = false;
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    await waitFor(() => {
      expect(plcInputs()).toBeTruthy();
    });
    expect(screen.queryByText('Could not load the signals.')).toBeNull();
  });

  describe('with the scenario files on the backend', () => {
    beforeEach(() => {
      vi.spyOn(managementClient, 'listScenarioFiles').mockImplementation(() =>
        Promise.resolve(create(ListScenarioFilesResponseSchema, { revision: 'r1' })),
      );
      vi.spyOn(managementClient, 'putScenarioFile').mockResolvedValue(
        create(PutScenarioFileResponseSchema, { revision: 'r2' }),
      );
    });
    afterEach(() => {
      vi.restoreAllMocks();
    });

    /** Creates a file in the Files panel, which saves it, and waits for the listing read after it. */
    const saveFile = async (name: string) => {
      const before = vi.mocked(managementClient.listScenarioFiles).mock.calls.length;
      if (!screen.queryByRole('button', { name: 'New file' }))
        await userEvent.click(screen.getByRole('button', { name: 'Scenario files' }));
      await userEvent.click(await screen.findByRole('button', { name: 'New file' }));
      await userEvent.type(screen.getByRole('textbox', { name: /^Name of the new file/ }), `${name}{Enter}`);
      await waitFor(() => {
        expect(vi.mocked(managementClient.listScenarioFiles).mock.calls.length).toBeGreaterThan(before);
      });
    };
    /** Lets the calls already answered reach the screen. */
    const settled = () => act(() => new Promise((r) => setTimeout(r, 50)));

    it('reads the signals once when it opens, and again after a file is saved', async () => {
      const signals = vi.fn(() => Promise.resolve(plcSignals()));
      renderScreen(undefined, undefined, { signals });
      await settled();
      expect(managementClient.listScenarioFiles).toHaveBeenCalled();
      expect(signals).toHaveBeenCalledTimes(1);
      await saveFile('plc.py');
      await waitFor(() => {
        expect(signals).toHaveBeenCalledTimes(2);
      });
    });

    it('reads the files and the Git status again on a change made elsewhere', async () => {
      const status = vi.spyOn(vcsClient, 'getStatus');
      let changed: () => void = () => undefined;
      renderScreen(undefined, undefined, {
        watch: (heard) => {
          changed = heard;
          return () => undefined;
        },
      });
      await settled();
      const files = vi.mocked(managementClient.listScenarioFiles).mock.calls.length;
      const statuses = status.mock.calls.length;
      act(changed);
      await settled();
      expect(managementClient.listScenarioFiles).toHaveBeenCalledTimes(files + 1);
      expect(status.mock.calls.length).toBeGreaterThan(statuses);
    });

    it('has one read of the signals open at a time, and one more for the saves made meanwhile', async () => {
      const answers: ((s: ReadonlyMap<string, DeclaredSignals>) => void)[] = [];
      renderScreen(undefined, undefined, { signals: () => new Promise((r) => answers.push(r)) });
      await saveFile('a.py');
      await saveFile('b.py');
      await settled();
      expect(answers).toHaveLength(1);
      answers[0]?.(plcSignals({ list: [] }));
      await waitFor(() => {
        expect(answers).toHaveLength(2);
      });
      answers[1]?.(plcSignals());
      await waitFor(() => {
        expect(plcInputs()).toBeTruthy();
      });
      expect(answers).toHaveLength(2);
    });

    it('keeps the signals shown when a later read fails, and says from when they are', async () => {
      let down = false;
      renderScreen(undefined, undefined, {
        signals: () =>
          down
            ? Promise.reject(new ApiError('Docker is not reachable.', 'unreachable'))
            : Promise.resolve(plcSignals()),
      });
      await waitFor(() => {
        expect(plcInputs()).toBeTruthy();
      });
      await settled();
      down = true;
      await saveFile('plc.py');
      expect(
        await screen.findByText(/^Showing the signals as of .* Docker is not reachable\.$/),
      ).toBeTruthy();
      expect(plcInputs()).toBeTruthy();
      down = false;
      await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
      await waitFor(() => {
        expect(screen.queryByText(/^Showing the signals as of/)).toBeNull();
      });
    });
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
    const { revisions } = renderScreen({ ...sampleScenarioCalls(), edit });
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
    expect(revisions.latest('r1')).toBe('r2');
  });

  it('lets the user leave at once after an edit and its undo', async () => {
    const save = vi.fn(() => Promise.resolve());
    const { router } = renderScreen(undefined, undefined, { save });
    await more('Clear canvas');
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: /^Clear/ }));
    await userEvent.click(screen.getAllByRole('button', { name: /^Undo/ })[0] ?? document.body);
    await act(() => router.navigate('/scenarios'));
    expect(await screen.findByText('the list')).toBeTruthy();
  });

  it('exports what is on screen: the canvas is saved first, or the dialog says why it is not', async () => {
    const exportArchive = vi.fn();
    const save = vi.fn<OpenScenario['save']>(() => Promise.reject(new Error('The disk is full.')));
    renderScreen({ ...sampleScenarioCalls(), exportArchive }, undefined, { save });
    await more('Clear canvas');
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: /^Clear/ }));
    await more('Export archive');
    const dialog = within(screen.getByRole('dialog'));
    await userEvent.click(dialog.getByRole('button', { name: 'Export' }));
    expect(await dialog.findByText(/The canvas has to be saved first.*The disk is full\./)).toBeTruthy();
    expect(exportArchive).not.toHaveBeenCalled();
    save.mockResolvedValue();
    await userEvent.click(dialog.getByRole('button', { name: 'Export' }));
    await waitFor(() => {
      expect(exportArchive).toHaveBeenCalledExactlyOnceWith('swat-s1', false);
    });
  });

  it('exports with the secrets only when asked, and duplicates under a new id', async () => {
    const calls = sampleScenarioCalls();
    const exportArchive = vi.fn();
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
      'swat-s1',
      expect.objectContaining({ name: 'Water treatment, stage 1 copy' }),
    );
  });
});
