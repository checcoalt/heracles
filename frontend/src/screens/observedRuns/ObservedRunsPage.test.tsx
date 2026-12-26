import { configure, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { Link, MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { ObservedRunsPage, type ObservedRunsPageProps } from './ObservedRunsPage';
import type { RunRef } from './types';
import { SAMPLE_RUNS, sampleRunCalls } from './sampleRuns';

function renderPage(props: Partial<ObservedRunsPageProps> = {}, address = '/observed-runs') {
  return render(
    <MemoryRouter initialEntries={[address]}>
      <ToastProvider>
        <Link to="/elsewhere">Elsewhere</Link>
        <Routes>
          <Route path="/observed-runs" element={<ObservedRunsPage {...sampleRunCalls()} {...props} />} />
          <Route path="*" element={null} />
        </Routes>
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

  it('keeps the dialog open with the reason when a delete fails', async () => {
    renderPage({ deleteRuns: () => Promise.reject(new Error('Run 20261213T101455Z is in progress.')) });
    await screen.findByRole('table');
    const menu = await openMenu(`run ${dam.runId}`);
    await userEvent.click(menu.getByRole('menuitem', { name: /Delete run/, hidden: true }));
    const dialog = await screen.findByRole('dialog');
    await userEvent.click(within(dialog).getByRole('button', { name: 'Delete 1 run' }));
    expect(await within(dialog).findByText('Nothing was deleted.')).toBeTruthy();
    expect(rows()).toHaveLength(SAMPLE_RUNS.length);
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

  it('says that leaving the page stopped a download', async () => {
    const downloadRun = vi.fn(
      (_r: RunRef, _p: (n: number) => void, signal: AbortSignal) =>
        new Promise<void>((_resolve, reject) => {
          signal.addEventListener('abort', () => {
            reject(new Error('aborted'));
          });
        }),
    );
    renderPage({ downloadRun });
    await screen.findByRole('table');
    const menu = await openMenu(`run ${dam.runId}`);
    await userEvent.click(menu.getByRole('menuitem', { name: /Download run/, hidden: true }));
    await userEvent.click(await screen.findByRole('link', { name: 'Elsewhere' }));
    expect(
      await screen.findByText(`Stopped downloading dam-testbed-${dam.runId}.tar.gz.`, { selector: 'p' }),
    ).toBeTruthy();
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

  it('shows a whole-run download with its progress, and cancels it', async () => {
    const downloadRun = vi.fn(
      (_r: RunRef, onProgress: (n: number) => void, signal: AbortSignal) =>
        new Promise<void>((_resolve, reject) => {
          onProgress(1024);
          signal.addEventListener('abort', () => {
            reject(new Error('aborted'));
          });
        }),
    );
    renderPage({ downloadRun });
    await screen.findByRole('table');
    const menu = await openMenu(`run ${dam.runId}`);
    await userEvent.click(menu.getByRole('menuitem', { name: /Download run/, hidden: true }));
    const downloads = await screen.findByRole('region', { name: 'Downloads' });
    expect(within(downloads).getByText(`Downloading dam-testbed-${dam.runId}.tar.gz`)).toBeTruthy();
    // The size of a compressed archive is not known before its end
    expect(within(downloads).getByText('1.0 KiB received')).toBeTruthy();
    expect(within(downloads).getByRole('progressbar').hasAttribute('aria-valuenow')).toBe(false);
    await userEvent.click(within(downloads).getByRole('button', { name: 'Cancel' }));
    await waitFor(() => {
      expect(screen.queryByRole('region', { name: 'Downloads' })).toBeNull();
    });
    expect(screen.getByText(/^Stopped downloading/, { selector: 'p' })).toBeTruthy();
  });
});
