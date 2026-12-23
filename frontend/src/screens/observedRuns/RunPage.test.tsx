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
const truncated = byId('swat-stage-1', 2);
const newer = byId('modbus-basics', 1);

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
    renderRun(truncated);
    expect(await screen.findByRole('heading', { level: 1, name: /^SWaT Stage 1, / })).toBeTruthy();
    expect(screen.getByText('Recording stopped at the byte budget.')).toBeTruthy();
    const timeline = screen.getByRole('list', { name: 'Run timeline' });
    expect(within(timeline).getByText('Node exit')).toBeTruthy();
    expect(within(timeline).getByText('Link conditioning changed')).toBeTruthy();
    expect(screen.getByText('CAN bus can0: 1204 frames dropped at a full queue')).toBeTruthy();
    // The snippet is colored, so its text spans several elements: match the whole block.
    expect(screen.getByLabelText('Python').textContent).toContain(`run("${truncated.runId}")`);
    expect(screen.getByRole('link', { name: 'Observed runs' }).getAttribute('href')).toBe('/observed-runs');
  });

  it('says when the run does not exist', async () => {
    renderRun({ scenarioId: 'swat-stage-1', runId: '20200101T000000Z' });
    expect(await screen.findByText('This run does not exist')).toBeTruthy();
  });

  it('groups the files by kind and downloads one', async () => {
    const downloadFile = vi.fn(() => Promise.resolve());
    renderRun(swat, { downloadFile }, 'files');
    expect(await screen.findByText('Packet captures')).toBeTruthy();
    await userEvent.click(screen.getByRole('button', { name: 'Download run.json' }));
    expect(downloadFile).toHaveBeenCalledWith({ scenarioId: swat.scenarioId, runId: swat.runId }, 'run.json');
  });

  it('offers the download instead of listing an exchanges.jsonl too large for the browser', async () => {
    const readText = vi.fn(() => Promise.resolve(''));
    const files = [{ path: 'model/attacker/exchanges.jsonl', sizeBytes: 64 * 1024 * 1024 }];
    renderRun(swat, { loadRun: () => Promise.resolve({ run: swat, files }), readText }, 'model');
    expect(await screen.findByText('The calls of attacker are too many to list here.')).toBeTruthy();
    expect(screen.getByText(/Its exchanges.jsonl is 64(\.0)? MiB/)).toBeTruthy();
    expect(readText).not.toHaveBeenCalled();
  });

  it('lists an actor model calls, failures included, and the unreadable lines', async () => {
    renderRun(swat, {}, 'model');
    const table = await screen.findByRole('table', { name: 'Model calls of attacker' }, { timeout: 10_000 });
    await waitFor(() => {
      expect(within(table).getAllByRole('row').length).toBe(13);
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
    const readText = vi.fn(() =>
      Promise.resolve(Array.from({ length: calls }, (_, i) => line(i)).join('\n')),
    );
    renderRun(recording, { loadRun, readText, pollMs: 50 }, 'model');
    expect(await screen.findByText('1 call')).toBeTruthy();
    await waitFor(() => {
      expect(loadRun.mock.calls.length).toBeGreaterThan(2);
    });
    // Nothing new: the index is not read again.
    expect(readText).toHaveBeenCalledOnce();
    calls = 3;
    expect(await screen.findByText('3 calls')).toBeTruthy();
    expect(screen.getByRole('tab', { name: /Files/ }).textContent).toContain('4');
    expect(readText).toHaveBeenCalledTimes(2);
  });

  it('keeps the failure of one actor to itself', async () => {
    const { readText: sample } = sampleRunCalls();
    const readText: RunPageProps['readText'] = (ref, path) =>
      path.includes('attacker') ? Promise.reject(new Error('unreadable disk')) : sample(ref, path);
    renderRun(swat, { readText }, 'model');
    expect(await screen.findByText('unreadable disk')).toBeTruthy();
    await userEvent.click(screen.getByRole('radio', { name: 'defender' }));
    expect(await screen.findByRole('table', { name: 'Model calls of defender' })).toBeTruthy();
    expect(screen.queryByText('unreadable disk')).toBeNull();
  });

  it('opens a run of a newer format on its files', async () => {
    renderRun(newer);
    expect(await screen.findByRole('tab', { name: /Files/, selected: true })).toBeTruthy();
  });

  it('deletes the run and goes back to the list', async () => {
    const deleteRuns = vi.fn(() => Promise.resolve({ deleted: [], reclaimedBytes: 0 }));
    renderRun(swat, { deleteRuns });
    await userEvent.click(await screen.findByRole('button', { name: 'Delete' }));
    await userEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Delete 1 run' }));
    expect(await screen.findByText('The list')).toBeTruthy();
    expect(deleteRuns).toHaveBeenCalledWith([{ scenarioId: swat.scenarioId, runId: swat.runId }]);
  });
});
