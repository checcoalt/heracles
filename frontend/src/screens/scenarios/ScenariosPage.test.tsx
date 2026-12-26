import { render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { createMemoryRouter, RouterProvider } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { ApiError } from '../../api/errors';
import { ScenarioEditorPage } from '../scenarioEditor/ScenarioEditorPage';
import { ScenariosPage, type ScenariosPageProps } from './ScenariosPage';
import { SAMPLE_SCENARIOS, sampleScenarioCalls } from '../../features/scenarios/sampleScenarios';
import type { ScenarioSummary } from '../../features/scenarios/types';
import { sampleEditorLoad } from '../scenarioEditor/sampleEditor';
import { sampleRunCalls } from '../scenarioEditor/sampleRun';
import { fakeShell } from '../scenarioEditor/terminal/sampleTerminal';

/** The page inside a router that also knows the editor route. */
async function renderPage(props: Partial<ScenariosPageProps> = {}) {
  const router = createMemoryRouter(
    [
      {
        path: '/scenarios',
        element: <ScenariosPage {...sampleScenarioCalls()} {...props} />,
      },
      {
        path: '/scenarios/:id',
        element: (
          <ScenarioEditorPage
            load={sampleEditorLoad()}
            runCalls={sampleRunCalls()}
            shells={() => fakeShell}
            manage={sampleScenarioCalls()}
          />
        ),
      },
    ],
    { initialEntries: ['/scenarios'] },
  );
  render(
    <ToastProvider>
      <RouterProvider router={router} />
    </ToastProvider>,
  );
  // The list arrives after the first read: wait until the loading state is gone.
  await waitFor(() => {
    expect(screen.queryByText('Loading scenarios')).toBeNull();
  });
  return router;
}

describe('ScenariosPage', { timeout: 20_000 }, () => {
  it('is the page h1 and lists every scenario', async () => {
    await renderPage();
    expect(screen.getByRole('heading', { level: 1, name: 'Scenarios' })).toBeTruthy();
    const list = screen.getByRole('list', { name: 'Scenarios' });
    expect(within(list).getAllByRole('link').length).toBe(SAMPLE_SCENARIOS.length);
  });

  it('keeps a scenario that cannot be read in the list, with the reason and only Delete', async () => {
    const [first, ...others] = SAMPLE_SCENARIOS;
    if (!first) throw new Error('no sample');
    const broken: ScenarioSummary = {
      ...first,
      id: 'gone-type',
      name: 'gone-type',
      phase: 'stopped',
      loadError: 'unknown type "plc_old"',
    };
    await renderPage({ load: () => Promise.resolve([broken, ...others]) });
    expect(screen.getByText('Cannot be read: unknown type "plc_old"')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Deploy gone-type' })).toBeNull();
    const trigger = screen.getByRole('button', { name: 'Actions for gone-type' });
    await userEvent.click(trigger);
    const menu = document.getElementById(trigger.getAttribute('aria-controls') ?? '');
    if (!menu) throw new Error('no menu');
    const items = within(menu).getAllByRole('menuitem', { hidden: true });
    expect(items.map((i) => i.textContent)).toEqual(['Delete']);
  });

  it('opens a scenario inside the app', async () => {
    const router = await renderPage();
    await userEvent.click(screen.getByRole('link', { name: 'Modbus lab' }));
    expect(router.state.location.pathname).toBe('/scenarios/modbus-lab');
    expect(await screen.findByRole('heading', { level: 1, name: 'Modbus lab' })).toBeTruthy();
  });

  it('says when no scenario matches, and clears the filters', async () => {
    await renderPage();
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search' }), 'nothing like this');
    expect(screen.getByText('No scenarios match these filters')).toBeTruthy();
    await userEvent.click(screen.getAllByRole('button', { name: 'Clear filters' }).at(-1) ?? document.body);
    expect(screen.getAllByRole('link').length).toBeGreaterThan(1);
  });

  it('explains the first use when there are no scenarios', async () => {
    await renderPage({ load: () => Promise.resolve([]) });
    expect(screen.getByText('No scenarios yet')).toBeTruthy();
    expect(screen.queryByRole('search')).toBeNull();
  });

  it('creates a scenario from the New scenario dialog', async () => {
    await renderPage();
    await userEvent.click(screen.getByRole('button', { name: 'New scenario' }));
    const dialog = screen.getByRole('dialog', { name: 'New scenario' });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create scenario' }));
    expect(within(dialog).getByText('Enter a name.')).toBeTruthy();
    await userEvent.type(within(dialog).getByLabelText('Name'), 'SWaT Stage 2');
    expect(within(dialog).getByLabelText('Id')).toHaveProperty('value', 'swat-stage-2');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Create scenario' }));
    expect(await screen.findByRole('link', { name: 'SWaT Stage 2' }, { timeout: 10_000 })).toBeTruthy();
  });

  it('deletes only after the id is typed', async () => {
    await renderPage();
    const first = SAMPLE_SCENARIOS[0];
    if (!first) throw new Error('no samples');
    const trigger = screen.getByRole('button', { name: `Actions for ${first.name}` });
    await userEvent.click(trigger);
    const menu = document.getElementById(trigger.getAttribute('aria-controls') ?? '');
    if (!menu) throw new Error('no menu');
    await userEvent.click(within(menu).getByRole('menuitem', { name: /Delete/, hidden: true }));
    const dialog = await screen.findByRole('dialog');
    const del = await within(dialog).findByRole('button', { name: 'Delete scenario' }, { timeout: 10_000 });
    await screen.findByText(/Not saved anywhere else/, {}, { timeout: 10_000 });
    await userEvent.click(del);
    expect(within(dialog).getByText(/exactly, to confirm/)).toBeTruthy();
    await userEvent.type(within(dialog).getByLabelText(`Type ${first.id} to confirm`), first.id);
    await userEvent.click(del);
    await screen.findByText(`Deleted ${first.name}.`, {}, { timeout: 10_000 });
  });
});

const plant: ScenarioSummary = {
  id: 'plant',
  name: 'Plant',
  nodeTypes: [],
  links: 0,
  phase: 'stopped',
  revision: 'r1',
  updatedAt: '2026-12-25T10:00:00Z',
};

/** Chooses an action from a scenario's menu. */
async function choose(scenario: string, action: string) {
  await userEvent.click(screen.getByRole('button', { name: `Actions for ${scenario}` }));
  await userEvent.click(await screen.findByRole('menuitem', { name: action, hidden: true }));
}

describe('ScenariosPage and the backend', () => {
  it('counts the scenarios only once it has read them', async () => {
    const load = vi
      .fn<() => Promise<readonly ScenarioSummary[]>>()
      .mockRejectedValueOnce(new Error('Down.'))
      .mockResolvedValue(SAMPLE_SCENARIOS);
    await renderPage({ load });
    expect(screen.queryByText(/^0 scenarios/)).toBeNull();
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(
      await screen.findByText(new RegExp(`^${String(SAMPLE_SCENARIOS.length)} scenarios, `), {
        selector: 'p',
      }),
    ).toBeTruthy();
  });

  it('saves the details at the revision they were opened at, not one read since', async () => {
    const edit = vi.fn(() => Promise.resolve());
    const load = vi.fn(() => Promise.resolve([{ ...plant, revision: `r${String(load.mock.calls.length)}` }]));
    await renderPage({ load, edit, pollMs: 20 });
    await choose('Plant', 'Edit details');
    const reads = load.mock.calls.length;
    await waitFor(() => {
      expect(load.mock.calls.length).toBeGreaterThan(reads + 2);
    });
    const dialog = screen.getByRole('dialog');
    await userEvent.type(within(dialog).getByLabelText(/^Description/), 'Mine');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Save details' }));
    const [at] = edit.mock.calls[0] as unknown as [ScenarioSummary];
    expect(Number(at.revision.slice(1))).toBeLessThanOrEqual(reads);
  });

  it('stops a paused scenario from its menu', async () => {
    const stop = vi.fn(() => Promise.resolve());
    await renderPage({ load: () => Promise.resolve([{ ...plant, phase: 'paused' as const }]), stop });
    await choose('Plant', 'Stop');
    await userEvent.click(screen.getByRole('button', { name: 'Stop scenario' }));
    expect(stop).toHaveBeenCalledWith('plant');
  });

  it('says a scenario taken from the trash was restored', async () => {
    await renderPage();
    await userEvent.click(screen.getByRole('button', { name: 'Import' }));
    await userEvent.click(await screen.findByRole('menuitem', { name: /Restore a deleted/, hidden: true }));
    const dialog = await screen.findByRole('dialog');
    await userEvent.click(await within(dialog).findByRole('radio', { name: /mqtt-old/ }, { timeout: 3000 }));
    await userEvent.click(within(dialog).getByRole('button', { name: 'Restore' }));
    expect(await screen.findByText('Restored mqtt-old.', { selector: 'p' }, { timeout: 3000 })).toBeTruthy();
  });

  it('says why the list did not load and reads it again on Retry', async () => {
    const load = vi
      .fn<() => Promise<readonly ScenarioSummary[]>>()
      .mockRejectedValueOnce(new Error('The Heracles backend is not reachable.'))
      .mockResolvedValue(SAMPLE_SCENARIOS);
    await renderPage({ load });
    expect(screen.getByText('Could not load the scenarios')).toBeTruthy();
    expect(screen.getByText('The Heracles backend is not reachable.')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByRole('link', { name: 'SWaT Stage 1' })).toBeTruthy();
  });

  it('keeps the list and says so when a refresh fails', async () => {
    const load = vi
      .fn<() => Promise<readonly ScenarioSummary[]>>()
      .mockResolvedValueOnce(SAMPLE_SCENARIOS)
      .mockRejectedValue(new Error('Timed out.'));
    await renderPage({ load, pollMs: 20 });
    expect(await screen.findByText('Could not refresh.')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'SWaT Stage 1' })).toBeTruthy();
  });

  it('imports a scenario from a local repository through the Import menu', async () => {
    const calls = sampleScenarioCalls();
    const importLocal = vi.fn(calls.imports.importLocal);
    await renderPage({ ...calls, imports: { ...calls.imports, importLocal } });
    await userEvent.click(screen.getByRole('button', { name: 'Import' }));
    await userEvent.click(
      await screen.findByRole('menuitem', { name: /Git repository on this machine/, hidden: true }),
    );
    const dialog = await screen.findByRole('dialog', { name: 'Import from a Git repository' });
    await userEvent.type(
      within(dialog).getByRole('textbox', { name: 'Repository path' }),
      '/home/you/labs/plants',
    );
    await userEvent.click(within(dialog).getByRole('button', { name: 'Find scenarios' }));
    await within(dialog).findByRole('textbox', { name: 'Id' }, { timeout: 3000 });
    await userEvent.click(within(dialog).getByRole('button', { name: 'Import' }));
    expect(
      await screen.findByText('Imported swat-stage2 as swat-stage2.', {}, { timeout: 3000 }),
    ).toBeTruthy();
    expect(importLocal).toHaveBeenCalledOnce();
  });

  it('shows the deploy log the backend kept, and saves it', async () => {
    const calls = sampleScenarioCalls();
    const log = [{ time: '14:00:00.000', level: 'error' as const, message: 'deploy failed' }];
    const deployLog = vi.fn(() => Promise.resolve(log));
    const saveDeployLog = vi.fn();
    await renderPage({ ...calls, deployLog, saveDeployLog });
    await userEvent.click(screen.getByRole('button', { name: 'Show log' }));
    const logView = await screen.findByRole('log', { name: /deploy\.log/ });
    expect(logView.textContent).toBe('14:00:00.000 ERROR "deploy failed"');
    expect(deployLog).toHaveBeenCalledWith('ospf-routing');
    await userEvent.click(screen.getByRole('button', { name: 'Download log' }));
    expect(saveDeployLog).toHaveBeenCalledWith('ospf-routing', log);
  });

  it('says when a scenario has no deploy log yet', async () => {
    await renderPage({ deployLog: () => Promise.resolve(undefined) });
    await userEvent.click(screen.getByRole('button', { name: 'Show log' }));
    expect(await screen.findByText(/has no deploy log yet/)).toBeTruthy();
  });

  it("offers the editor's problems when a deploy is refused, such as for secrets not on this host", async () => {
    const deploy = vi.fn(() =>
      Promise.reject(
        new ApiError(
          'scenario is not deployable: Node "ap-1": secret ... is not set on this host.',
          'refused',
        ),
      ),
    );
    const router = await renderPage({ deploy });
    await userEvent.click(screen.getByRole('button', { name: 'Deploy DNP3 substation' }));
    await userEvent.click(await screen.findByRole('button', { name: 'Show problems' }));
    expect(router.state.location.pathname).toBe('/scenarios/dnp3-substation');
    expect(router.state.location.search).toBe('?panel=problems');
  });

  it('has the browser download an exported scenario, without its secrets unless asked', async () => {
    const exportArchive = vi.fn(() => Promise.resolve());
    await renderPage({ exportArchive });
    const trigger = screen.getByRole('button', { name: 'Actions for DNP3 substation' });
    await userEvent.click(trigger);
    const menu = document.getElementById(trigger.getAttribute('aria-controls') ?? '');
    if (!menu) throw new Error('no menu');
    await userEvent.click(within(menu).getByRole('menuitem', { name: /^Export/, hidden: true }));
    const dialog = within(await screen.findByRole('dialog'));
    await userEvent.click(dialog.getByRole('button', { name: 'Export' }));
    expect(exportArchive).toHaveBeenCalledExactlyOnceWith('dnp3-substation', false);
    expect(
      await screen.findByText('Downloading dnp3-substation.tar.gz: your browser shows the progress.', {
        selector: 'p',
      }),
    ).toBeTruthy();
  });
});
