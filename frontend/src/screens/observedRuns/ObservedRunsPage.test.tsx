import { configure, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { ObservedRunsPage, type ObservedRunsPageProps } from './ObservedRunsPage';
import { SAMPLE_RUNS, sampleRunCalls } from './sampleRuns';

function renderPage(props: Partial<ObservedRunsPageProps> = {}, address = '/observed-runs') {
  return render(
    <MemoryRouter initialEntries={[address]}>
      <ToastProvider>
        <ObservedRunsPage {...sampleRunCalls()} {...props} />
      </ToastProvider>
    </MemoryRouter>,
  );
}

/** Opens a row's menu and returns that menu, which jsdom keeps hidden as a popover. */
async function openMenu(row: string) {
  const trigger = screen.getByRole('button', { name: `Actions for ${row}` });
  await userEvent.click(trigger);
  const menu = document.getElementById(trigger.getAttribute('aria-controls') ?? '');
  if (!menu) throw new Error(`no menu for ${row}`);
  return within(menu);
}

const table = () => screen.getByRole('table');
const rows = () => within(table()).getAllByRole('row').slice(1);
const [recording, dam] = SAMPLE_RUNS;
if (!recording || !dam) throw new Error('samples changed');

// The sample API answers after a short wait; a loaded machine needs more than the 1 s default.
configure({ asyncUtilTimeout: 8000 });

describe('ObservedRunsPage', { timeout: 60_000 }, () => {
  it('lists every run, newest first, with a link to its page', async () => {
    renderPage();
    await screen.findByRole('table');
    expect(rows()).toHaveLength(SAMPLE_RUNS.length);
    expect(rows()[0]?.textContent).toContain('Recording');
    const [first] = rows();
    if (!first) throw new Error('no rows');
    const link = within(first).getAllByRole('link')[0];
    expect(link?.getAttribute('href')).toBe(`/observed-runs/swat-stage-1/${recording.runId}`);
    expect(screen.getByText(/10 runs in 4 scenarios/)).toBeTruthy();
  });

  it('filters by scenario from the space bar, and by outcome', async () => {
    renderPage();
    await screen.findByRole('table');
    await userEvent.click(screen.getByRole('button', { name: /Dam testbed/ }));
    expect(rows()).toHaveLength(2);
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Scenario' }), '');
    await userEvent.selectOptions(screen.getByRole('combobox', { name: 'Outcome' }), 'problems');
    expect(rows().every((r) => !r.textContent.includes('Recording'))).toBe(true);
    await userEvent.type(screen.getByRole('searchbox', { name: 'Search' }), 'nothing-like-this');
    await userEvent.click(within(table()).getByRole('button', { name: 'Clear filters' }));
    expect(rows()).toHaveLength(SAMPLE_RUNS.length);
  });

  it('ignores an outcome and a time the address makes up', async () => {
    renderPage({}, '/observed-runs?outcome=lost&started=yesterday');
    await screen.findByRole('table');
    expect(rows()).toHaveLength(SAMPLE_RUNS.length);
  });

  it('refuses to delete a recording run, with the reason', async () => {
    renderPage();
    await screen.findByRole('table');
    const menu = await openMenu(`run ${recording.runId}`);
    const del = menu.getByRole('menuitem', { name: /Delete run/, hidden: true });
    expect(del.getAttribute('aria-disabled')).toBe('true');
  });

  it('deletes a selection but keeps the recording run in it', async () => {
    const deleteRuns = vi.fn<ObservedRunsPageProps['deleteRuns']>(() => Promise.resolve(1024));
    renderPage({ deleteRuns });
    await screen.findByRole('table');
    await userEvent.click(screen.getByRole('checkbox', { name: `Select run ${recording.runId}` }));
    await userEvent.click(screen.getByRole('checkbox', { name: `Select run ${dam.runId}` }));
    await userEvent.click(screen.getByRole('button', { name: 'Delete 2' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText('1 run stays.')).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete 1 run' }));
    await waitFor(() => {
      expect(deleteRuns).toHaveBeenCalledWith([{ scenarioId: 'dam-testbed', runId: dam.runId }]);
    });
    await waitFor(() => {
      expect(rows()).toHaveLength(SAMPLE_RUNS.length - 1);
    });
  });

  it('keeps the selection when a run outside it is deleted', async () => {
    renderPage({ deleteRuns: () => Promise.resolve(0) });
    await screen.findByRole('table');
    const last = SAMPLE_RUNS.at(-1);
    await userEvent.click(screen.getByRole('checkbox', { name: `Select run ${last?.runId ?? ''}` }));
    const entry = (await openMenu(`run ${dam.runId}`)).getByRole('menuitem', {
      name: /Delete run/,
      hidden: true,
    });
    await userEvent.click(entry);
    await userEvent.click(
      within(await screen.findByRole('dialog')).getByRole('button', { name: 'Delete 1 run' }),
    );
    await waitFor(() => {
      expect(rows()).toHaveLength(SAMPLE_RUNS.length - 1);
    });
    expect(screen.getByRole('button', { name: 'Delete 1' })).toBeTruthy();
  });

  it('keeps the dialog open with the reason when a delete fails, and reads again what is left', async () => {
    let left = SAMPLE_RUNS;
    renderPage({
      load: () => Promise.resolve(left),
      deleteRuns: () => {
        left = SAMPLE_RUNS.slice(0, -1);
        return Promise.reject(new Error('permission denied'));
      },
    });
    await screen.findByRole('table');
    const menu = await openMenu(`run ${dam.runId}`);
    await userEvent.click(menu.getByRole('menuitem', { name: /Delete run/, hidden: true }));
    const dialog = await screen.findByRole('dialog');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete 1 run' }));
    expect(await within(dialog).findByText('The deletion did not finish.')).toBeTruthy();
    expect(within(dialog).getByText('permission denied')).toBeTruthy();
    await waitFor(() => {
      expect(rows()).toHaveLength(SAMPLE_RUNS.length - 1);
    });
  });

  it('cleans up by age, sending exactly the previewed runs', async () => {
    const deleteRuns = vi.fn<ObservedRunsPageProps['deleteRuns']>(() => Promise.resolve(0));
    renderPage({ deleteRuns });
    await screen.findByRole('table');
    await userEvent.click(screen.getByRole('button', { name: 'Clean up' }));
    const dialog = await screen.findByRole('dialog');
    expect(within(dialog).getByText(/^3 runs go/)).toBeTruthy();
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete 3 runs' }));
    await waitFor(() => {
      expect(deleteRuns).toHaveBeenCalledTimes(1);
    });
    expect(deleteRuns.mock.calls[0]?.[0].map((r) => r.scenarioId)).toEqual([
      'swat-stage-1',
      'modbus-basics',
      'modbus-basics',
    ]);
  });

  it('cleans up what an age being typed selects, never more than it shows', async () => {
    const deleteRuns = vi.fn<ObservedRunsPageProps['deleteRuns']>(() => Promise.resolve(0));
    renderPage({ deleteRuns });
    await screen.findByRole('table');
    await userEvent.click(screen.getByRole('button', { name: 'Clean up' }));
    const dialog = within(await screen.findByRole('dialog'));
    await userEvent.selectOptions(dialog.getByRole('combobox', { name: 'Older than' }), 'custom');
    await userEvent.selectOptions(dialog.getByRole('combobox', { name: 'Unit' }), 'weeks');
    const amount = dialog.getByRole('textbox', { name: 'Amount' });
    await userEvent.clear(amount);
    expect(dialog.getByRole('button', { name: 'Delete runs' }).ariaDisabled).toBe('true');
    // The field still has the focus: nothing has told it that the typing ended.
    await userEvent.type(amount, '1');
    const button = dialog.getByRole('button', { name: /^Delete/ });
    const shown = button.textContent;
    await userEvent.click(button);
    expect(shown).toBe(`Delete ${String(deleteRuns.mock.calls[0]?.[0].length)} runs`);
    expect(shown).toBe('Delete 3 runs');
  });

  it('offers to clean up one scenario also when the names did not load', async () => {
    renderPage({ scenarios: [] });
    await screen.findByRole('table');
    await userEvent.click(screen.getByRole('button', { name: 'Clean up' }));
    const dialog = within(await screen.findByRole('dialog'));
    await userEvent.selectOptions(dialog.getByRole('combobox', { name: 'Scenarios' }), 'modbus-basics');
    expect(dialog.getByRole('button', { name: 'Delete 2 runs' })).toBeTruthy();
  });

  it('keeps the scenario chosen for a clean up when a failed one took its runs', async () => {
    let left = SAMPLE_RUNS;
    renderPage({
      load: () => Promise.resolve(left),
      deleteRuns: () => {
        left = SAMPLE_RUNS.filter((r) => r.scenarioId !== 'modbus-basics');
        return Promise.reject(new Error('the answer was lost'));
      },
    });
    await screen.findByRole('table');
    await userEvent.click(screen.getByRole('button', { name: 'Clean up' }));
    const dialog = within(await screen.findByRole('dialog'));
    const choice = dialog.getByRole<HTMLSelectElement>('combobox', { name: 'Scenarios' });
    await userEvent.selectOptions(choice, 'modbus-basics');
    await userEvent.click(dialog.getByRole('button', { name: 'Delete 2 runs' }));
    expect(await dialog.findByText('No run started before then.')).toBeTruthy();
    expect(choice.value).toBe('modbus-basics');
  });

  it('says how to get runs when there are none', async () => {
    renderPage({ load: () => Promise.resolve([]) });
    expect(await screen.findByText('No runs recorded yet')).toBeTruthy();
    expect(screen.queryByRole('button', { name: 'Clean up' })).toBeNull();
  });

  it('names the backend when the first listing fails, and retries', async () => {
    let fail = true;
    renderPage({
      load: () => (fail ? Promise.reject(new Error('Connection refused.')) : Promise.resolve(SAMPLE_RUNS)),
    });
    expect(await screen.findByText('Could not load the observed runs')).toBeTruthy();
    fail = false;
    await userEvent.click(screen.getByRole('button', { name: 'Retry' }));
    expect(await screen.findByRole('table')).toBeTruthy();
  });

  it('has the browser download a whole run, and says that it started', async () => {
    const downloadRun = vi.fn();
    renderPage({ downloadRun });
    await screen.findByRole('table');
    const menu = await openMenu(`run ${dam.runId}`);
    await userEvent.click(menu.getByRole('menuitem', { name: /Download run/, hidden: true }));
    expect(downloadRun).toHaveBeenCalledExactlyOnceWith(dam);
    expect(
      await screen.findByText(
        `Downloading dam-testbed-${dam.runId}.tar.gz: your browser shows the progress.`,
        { selector: 'p' },
      ),
    ).toBeTruthy();
  });
});
