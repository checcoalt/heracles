import { configure, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter, Route, Routes } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { RunPage, type RunPageProps } from './RunPage';
import type { ObservedRun } from './types';
import { SAMPLE_RUNS, sampleRunCalls } from './sampleRuns';

const byId = (scenarioId: string, i = 0) => {
  const r = SAMPLE_RUNS.filter((x) => x.scenarioId === scenarioId)[i];
  if (!r) throw new Error('samples changed');
  return r;
};
const swat = byId('swat-stage-1', 1);
const eventful = byId('swat-stage-1', 2);
const unreadable = byId('modbus-basics', 1);
const newer = byId('modbus-basics', 2);

function renderRun(
  run: ObservedRun | { scenarioId: string; runId: string },
  props: Partial<RunPageProps> = {},
  tab = '',
) {
  return render(
    <MemoryRouter
      initialEntries={[`/observed-runs/${run.scenarioId}/${run.runId}${tab ? `?tab=${tab}` : ''}`]}
    >
      <ToastProvider>
        <Routes>
          <Route path="/observed-runs" element={<p>The list</p>} />
          <Route
            path="/observed-runs/:scenario/:run"
            element={<RunPage {...sampleRunCalls()} {...props} />}
          />
        </Routes>
      </ToastProvider>
    </MemoryRouter>,
  );
}

// The sample API answers after a short wait; a loaded machine needs more than the 1 s default.
configure({ asyncUtilTimeout: 8000 });

describe('RunPage', { timeout: 60_000 }, () => {
  it('shows the facts, the timeline and the SDK snippet', async () => {
    renderRun(eventful);
    expect(await screen.findByRole('heading', { level: 1, name: /^SWaT Stage 1, / })).toBeTruthy();
    const timeline = screen.getByRole('list', { name: 'Run timeline' });
    expect(within(timeline).getByText('Node exit')).toBeTruthy();
    expect(within(timeline).getByText('Link conditioning changed')).toBeTruthy();
    expect(within(timeline).getByText(/loss 2 percent, corruption 1 percent/)).toBeTruthy();
    expect(screen.getByText('1204 CAN records dropped: the recorder fell behind the media')).toBeTruthy();
    // The snippet is colored, so its text spans several elements: match the whole block.
    expect(screen.getByLabelText('Python').textContent).toContain(`run("${eventful.runId}")`);
    expect(screen.getByRole('link', { name: 'Observed runs' }).getAttribute('href')).toBe('/observed-runs');
  });

  it('says when the run does not exist', async () => {
    renderRun({ scenarioId: 'swat-stage-1', runId: '20200101T000000Z' });
    expect(await screen.findByText('This run does not exist')).toBeTruthy();
    expect(screen.getByRole('link', { name: 'All observed runs' }).getAttribute('href')).toBe(
      '/observed-runs',
    );
  });

  it('groups the files by kind and downloads one', async () => {
    const downloadFile = vi.fn();
    renderRun(swat, { downloadFile }, 'files');
    expect(await screen.findByText('Packet captures')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Download run.json' }));
    expect(downloadFile).toHaveBeenCalledWith({ scenarioId: swat.scenarioId, runId: swat.runId }, 'run.json');
    expect(await screen.findAllByText('Downloading run.json: your browser shows the progress.')).not.toEqual(
      [],
    );
  });

  it('has the browser download the whole run', async () => {
    const downloadRun = vi.fn();
    renderRun(swat, { downloadRun });
    await userEvent.click(await screen.findByRole('button', { name: 'Download run' }));
    expect(downloadRun).toHaveBeenCalledOnce();
    const file = `${swat.scenarioId}-${swat.runId}.tar.gz`;
    expect(
      await screen.findByText(`Downloading ${file}: your browser shows the progress.`, { selector: 'p' }),
    ).toBeTruthy();
  });

  it('offers the download instead of listing an exchanges.jsonl too large for the browser', async () => {
    const readFrom = vi.fn(() => Promise.resolve(new Uint8Array()));
    const files = [{ path: 'model/attacker/exchanges.jsonl', sizeBytes: 64 * 1024 * 1024 }];
    renderRun(swat, { loadRun: () => Promise.resolve({ run: swat, files }), readFrom }, 'model');
    expect(await screen.findByText('The calls of attacker are too many to list here.')).toBeTruthy();
    expect(screen.getByText(/Its exchanges.jsonl is 64(\.0)? MiB/)).toBeTruthy();
    expect(readFrom).not.toHaveBeenCalled();
  });

  it('lists an actor model calls, failures included, and the unreadable lines', async () => {
    const { readFrom: sample } = sampleRunCalls();
    // A line that is no record, then one still being written
    const readFrom: RunPageProps['readFrom'] = async (...file) =>
      new Uint8Array([...(await sample(...file)), ...new TextEncoder().encode('not JSON\n{"id": "2026')]);
    renderRun(swat, { readFrom }, 'model');
    const table = await screen.findByRole('table', { name: 'Model calls of attacker' }, { timeout: 10_000 });
    await waitFor(() => {
      expect(within(table).getAllByRole('row').length).toBe(7);
    });
    expect(within(table).getByText('No response')).toBeTruthy();
    expect(screen.getByText('1 line of exchanges.jsonl could not be read.')).toBeTruthy();
    await userEvent.click(screen.getByRole('radio', { name: 'defender' }));
    expect(await screen.findByRole('table', { name: 'Model calls of defender' })).toBeTruthy();
  });

  it('follows a recording run: its files, and the calls of an actor whose index grew', async () => {
    const index = (calls: number) => ({ path: 'model/attacker/exchanges.jsonl', sizeBytes: calls * 300 });
    const line = (i: number) => JSON.stringify({ id: `c${String(i)}`, started: swat.started, status: 200 });
    const recording: ObservedRun = { ...swat, inProgress: true, actors: ['attacker'] };
    let calls = 1;
    const loadRun = vi.fn(() =>
      Promise.resolve({
        run: recording,
        files: [
          index(calls),
          ...Array.from({ length: calls }, (_, i) => ({ path: `f${String(i)}`, sizeBytes: 1 })),
        ],
      }),
    );
    const readFrom = vi.fn(() =>
      Promise.resolve(
        new TextEncoder().encode(Array.from({ length: calls }, (_, i) => `${line(i)}\n`).join('')),
      ),
    );
    renderRun(recording, { loadRun, readFrom, pollMs: 50 }, 'model');
    expect(await screen.findByText('1 call')).toBeTruthy();
    await waitFor(() => {
      expect(loadRun.mock.calls.length).toBeGreaterThan(2);
    });
    // Nothing new: the index is not read again.
    expect(readFrom).toHaveBeenCalledOnce();
    calls = 3;
    expect(await screen.findByText('3 calls')).toBeTruthy();
    expect(screen.getByRole('tab', { name: /Files/ }).textContent).toContain('4');
    expect(readFrom).toHaveBeenCalledTimes(2);
  });

  it('orders the calls by the moment they started, however its fractions are written', async () => {
    const line = (status: number, started: string) => JSON.stringify({ id: String(status), started, status });
    const text = [line(202, '2026-12-15T10:15:00.5Z'), line(201, '2026-12-15T10:15:00.45Z'), ''].join('\n');
    const run: ObservedRun = { ...swat, actors: ['attacker'] };
    renderRun(run, { readFrom: () => Promise.resolve(new TextEncoder().encode(text)) }, 'model');
    const table = await screen.findByRole('table', { name: 'Model calls of attacker' });
    await userEvent.click(within(table).getByRole('button', { name: 'Time' }));
    const time = within(table).getByRole('columnheader', { name: 'Time' });
    if (time.ariaSort !== 'ascending') await userEvent.click(within(time).getByRole('button'));
    const codes = within(table)
      .getAllByRole('row')
      .map((r) => /20[12]/.exec(r.textContent)?.[0])
      .filter(Boolean);
    expect(codes).toEqual(['201', '202']);
  });

  it('keeps the failure of one actor to itself', async () => {
    const { readFrom: sample } = sampleRunCalls();
    const readFrom: RunPageProps['readFrom'] = (ref, path, offset) =>
      path.includes('attacker') ? Promise.reject(new Error('unreadable disk')) : sample(ref, path, offset);
    renderRun(swat, { readFrom }, 'model');
    expect(await screen.findByText('unreadable disk')).toBeTruthy();
    await userEvent.click(screen.getByRole('radio', { name: 'defender' }));
    expect(await screen.findByRole('table', { name: 'Model calls of defender' })).toBeTruthy();
    expect(screen.queryByText('unreadable disk')).toBeNull();
  });

  it('opens a run of a newer format on its files', async () => {
    renderRun(newer);
    expect(await screen.findByRole('tab', { name: /Files/, selected: true })).toBeTruthy();
    expect(screen.getByText(/Recorded in format 3; this version reads 2/)).toBeTruthy();
  });

  it('opens on its files a run whose record cannot be read, and says why', async () => {
    renderRun(unreadable);
    expect(await screen.findByRole('tab', { name: /Files/, selected: true })).toBeTruthy();
    expect(screen.getByText('Unreadable')).toBeTruthy();
    expect(screen.getByText(/run.json cannot be read: .* The files are listed/)).toBeTruthy();
    // What the record would tell is not offered.
    expect(screen.queryByRole('tab', { name: 'Overview' })).toBeNull();
  });

  it('shows the conversation of an actor, read only while its tab is open', async () => {
    const readFrom = vi.fn(sampleRunCalls().readFrom);
    renderRun(swat, { readFrom });
    await userEvent.click(await screen.findByRole('tab', { name: 'Conversation' }));
    expect(await screen.findByRole('log', { name: 'Model calls of attacker' })).toBeTruthy();
    const ref = { scenarioId: swat.scenarioId, runId: swat.runId };
    expect(readFrom.mock.calls[0]).toEqual([ref, 'model/attacker/exchanges.jsonl', 0]);
    await userEvent.click(screen.getByRole('radio', { name: 'defender' }));
    expect(await screen.findByRole('log', { name: 'Model calls of defender' })).toBeTruthy();
  });

  it('reads the run again when its delete fails, since some of its files may be gone', async () => {
    const loadRun = vi.fn(sampleRunCalls().loadRun);
    renderRun(swat, { loadRun, deleteRuns: () => Promise.reject(new Error('permission denied')) });
    await userEvent.click(await screen.findByRole('button', { name: 'Delete' }));
    const dialog = within(screen.getByRole('dialog'));
    await userEvent.click(dialog.getByRole('button', { name: 'Delete 1 run' }));
    expect(await dialog.findByText('permission denied')).toBeTruthy();
    expect(loadRun).toHaveBeenCalledTimes(2);
  });

  it('deletes the run and goes back to the list', async () => {
    const deleteRuns = vi.fn(() => Promise.resolve(0));
    renderRun(swat, { deleteRuns });
    await userEvent.click(await screen.findByRole('button', { name: 'Delete' }));
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Delete 1 run' }));
    expect(await screen.findByText('The list')).toBeTruthy();
    expect(deleteRuns).toHaveBeenCalledWith([{ scenarioId: swat.scenarioId, runId: swat.runId }]);
  });
});
