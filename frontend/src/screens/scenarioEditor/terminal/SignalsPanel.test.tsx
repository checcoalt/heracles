import { act, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { LiveSignal } from '../../../api/run';
import { SAMPLE_SIGNALS } from '../sampleRun';
import { SignalsPanel } from './SignalsPanel';

/** The cells of each row, by the signal it shows. */
const rows = (): Record<string, string[]> =>
  Object.fromEntries(
    screen
      .getAllByRole('row')
      .slice(1)
      .map((r) => {
        const [signal = '', ...rest] = within(r)
          .getAllByRole('cell')
          .map((c) => c.textContent);
        return [signal, rest] as const;
      }),
  );

describe('SignalsPanel', () => {
  beforeEach(() => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('shows each signal, saying which was never written and which no node writes', async () => {
    render(<SignalsPanel read={() => Promise.resolve(SAMPLE_SIGNALS)} active />);
    await screen.findByText('level');
    expect(rows()).toEqual({
      alarm: ['Never written', '0', 'plc-1'],
      inflow: ['2.5', '1204', 'plc-1'],
      level: ['0.812346', '12041', 'plant-1'],
      spare: ['Never written', '0', 'No node'],
    });
  });

  it('sorts by writer with the signals no node writes last', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(<SignalsPanel read={() => Promise.resolve(SAMPLE_SIGNALS)} active />);
    await screen.findByText('level');
    await user.click(screen.getByRole('button', { name: 'Written by' }));
    expect(Object.keys(rows()).at(-1)).toBe('spare');
  });

  it('reads about once a second while it is on screen, and not otherwise', async () => {
    const read = vi.fn(() => Promise.resolve(SAMPLE_SIGNALS));
    const { rerender } = render(<SignalsPanel read={read} active={false} />);
    await act(() => vi.advanceTimersByTimeAsync(3000));
    expect(read).not.toHaveBeenCalled();
    rerender(<SignalsPanel read={read} active />);
    await act(() => vi.advanceTimersByTimeAsync(3100));
    expect(read.mock.calls.length).toBeGreaterThanOrEqual(3);
    expect(read.mock.calls.length).toBeLessThanOrEqual(4);
  });

  it('searches by signal and by node, and clears a search with no match', async () => {
    const user = userEvent.setup({ advanceTimers: vi.advanceTimersByTime });
    render(<SignalsPanel read={() => Promise.resolve(SAMPLE_SIGNALS)} active />);
    await screen.findByText('level');
    const search = screen.getByRole('searchbox', { name: 'Search signals' });
    await user.type(search, 'PLANT');
    expect(Object.keys(rows())).toEqual(['level']);
    await user.clear(search);
    await user.type(search, 'nope');
    expect(screen.getByText('No signal matches nope')).toBeTruthy();
    await user.click(screen.getByRole('button', { name: 'Clear the search' }));
    expect(Object.keys(rows())).toHaveLength(SAMPLE_SIGNALS.length);
  });

  it('keeps the last values when a read fails, and says so', async () => {
    const read = vi
      .fn<() => Promise<readonly LiveSignal[]>>()
      .mockResolvedValueOnce(SAMPLE_SIGNALS)
      .mockRejectedValue(new Error('away'));
    render(<SignalsPanel read={read} active />);
    await screen.findByText('level');
    await act(() => vi.advanceTimersByTimeAsync(1100));
    expect(within(screen.getByRole('alert')).getByText('The signals cannot be read.')).toBeTruthy();
    expect(screen.getByText('level')).toBeTruthy();
  });

  it('says that the signals cannot be read when the first read fails', async () => {
    render(<SignalsPanel read={() => Promise.reject(new Error('away'))} active />);
    expect(within(await screen.findByRole('alert')).getByText('The signals cannot be read.')).toBeTruthy();
  });

  it('says so of a read that never answers, and gives it up before it reads again', async () => {
    let open = 0;
    const silent = (signal: AbortSignal) =>
      new Promise<never>((_, reject) => {
        open += 1;
        signal.addEventListener('abort', () => {
          open -= 1;
          reject(new Error('aborted'));
        });
      });
    render(<SignalsPanel read={silent} active />);
    await act(() => vi.advanceTimersByTimeAsync(6000));
    expect(within(screen.getByRole('alert')).getByText('The signals cannot be read.')).toBeTruthy();
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(open).toBeLessThanOrEqual(1);
  });

  it('shows no value of before while it reads again, and tells from when they are if it cannot', async () => {
    const read = vi.fn<() => Promise<readonly LiveSignal[]>>().mockResolvedValueOnce(SAMPLE_SIGNALS);
    const { rerender } = render(<SignalsPanel read={read} active />);
    await screen.findByText('level');
    rerender(<SignalsPanel read={read} active={false} />);
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    let fail: (e: Error) => void = () => undefined;
    read.mockImplementation(
      () =>
        new Promise((_, reject) => {
          fail = reject;
        }),
    );
    rerender(<SignalsPanel read={read} active />);
    expect(screen.queryByText('level')).toBeNull();
    await act(async () => {
      fail(new Error('away'));
      await Promise.resolve();
    });
    // The alert is read whole when its text moves: it gives the date and time, not how long ago it was
    const told = screen.getByRole('alert').textContent;
    expect(told).toMatch(/the values of \d+ \w+ \d{4}, \d\d:\d\d\./);
    await act(() => vi.advanceTimersByTimeAsync(120_000));
    expect(screen.getByRole('alert').textContent).toBe(told);
    expect(screen.getByText('level')).toBeTruthy();
  });

  it('says that the nodes exchange no signal, whatever their code names', async () => {
    render(<SignalsPanel read={() => Promise.resolve([])} active />);
    expect(await screen.findByText('No signal is exchanged between nodes')).toBeTruthy();
  });
});
