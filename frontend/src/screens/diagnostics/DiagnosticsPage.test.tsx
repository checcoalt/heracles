import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { DiagnosticsPage, type DiagnosticsPageProps } from './DiagnosticsPage';
import { PASSING_REPORT, SAMPLE_REPORT, sampleRerun, sampleUsage } from './sampleDiagnostics';
import type { CheckResult } from './types';
import type { HostUsage } from '../../hooks/useHostUsage';

const never = <T,>() => new Promise<T>(() => undefined);

function renderPage(props: Partial<DiagnosticsPageProps> = {}, path = '/diagnostics') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <ToastProvider>
        <DiagnosticsPage
          runAll={() => Promise.resolve(SAMPLE_REPORT)}
          runCheck={(id) => Promise.resolve(sampleRerun(id))}
          sampleHost={() => Promise.resolve(sampleUsage(1))}
          {...props}
        />
      </ToastProvider>
    </MemoryRouter>,
  );
}

/** The verdict's title, not its announcement. */
const verdict = (title: string) => screen.findByText(title, { selector: '.hs-banner__title' });
const attention = () => screen.getByRole('region', { name: /Needs attention/ });

describe('DiagnosticsPage', { timeout: 20_000 }, () => {
  it('leads with the verdict and the problems, errors first, each with its fix', async () => {
    renderPage();
    expect(await verdict('1 problem blocks every deploy')).toBeTruthy();
    const headings = within(attention())
      .getAllByRole('heading', { level: 3 })
      .map((h) => h.textContent);
    expect(headings).toEqual([
      'Host network privilege',
      'Free disk space',
      'Virtualization (/dev/kvm, /dev/net/tun)',
      'Wireless stack',
    ]);
    expect(within(attention()).getAllByText('Run on the host')).toHaveLength(4);
    expect(screen.getByText('8 checks')).toBeTruthy();
  });

  it('shows the host figures and warns about low disk space in words', async () => {
    renderPage();
    expect(await screen.findByText(/of 16 cores/)).toBeTruthy();
    // The disk figures come with the report, which resolves apart from the host sample.
    expect(await screen.findByText('7.8 GiB free')).toBeTruthy();
    expect(screen.getByText('Low space')).toBeTruthy();
  });

  it('re-runs one check, announces the outcome and moves it to passing', async () => {
    const user = userEvent.setup();
    renderPage();
    await verdict('1 problem blocks every deploy');
    await user.click(screen.getByRole('button', { name: 'Re-run Wireless stack' }));
    expect(await screen.findByText('Wireless stack: passed')).toBeTruthy();
    expect(within(attention()).queryByText('Wireless stack')).toBeNull();
    expect(screen.getByText('9 checks')).toBeTruthy();
  });

  it('keeps the results and says so when Re-run all fails', async () => {
    const user = userEvent.setup();
    const runAll = vi
      .fn<() => Promise<readonly CheckResult[]>>()
      .mockResolvedValueOnce(SAMPLE_REPORT)
      .mockRejectedValueOnce(new Error('Timed out.'));
    renderPage({ runAll });
    await verdict('1 problem blocks every deploy');
    await user.click(screen.getByRole('button', { name: 'Re-run all' }));
    const title = await screen.findByText('The checks did not run.');
    expect(title.closest('[role="alert"]')?.textContent).toMatch(
      /The checks did not run\. Timed out\. The results below are from/,
    );
    expect(await verdict('1 problem blocks every deploy')).toBeTruthy();
  });

  it('says the backend is not responding and focuses Retry when the first run fails', async () => {
    renderPage({
      runAll: () => Promise.reject(new Error('connection refused.')),
      sampleHost: never<HostUsage>,
    });
    expect(await screen.findByText('Could not load the host checks')).toBeTruthy();
    // LoadFailed focuses Retry in a passive effect, which may run after the text shows.
    await waitFor(() => {
      expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Retry' }));
    });
    expect(screen.queryByRole('region', { name: 'CPU' })).toBeNull();
  });

  it('says ready to deploy when everything passed', async () => {
    renderPage({ runAll: () => Promise.resolve(PASSING_REPORT) });
    expect(await verdict('Ready to deploy')).toBeTruthy();
    expect(screen.queryByRole('region', { name: /Needs attention/ })).toBeNull();
  });

  it('opens the passing group when a link points at a check in it', async () => {
    renderPage({}, '/diagnostics#check-clock');
    await verdict('1 problem blocks every deploy');
    const item = document.getElementById('check-clock');
    expect(item?.closest('details')?.open).toBe(true);
  });

  it('marks the host figures stale when a sample fails, and keeps them', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    try {
      const sampleHost = vi
        .fn<() => Promise<HostUsage>>()
        .mockResolvedValueOnce(sampleUsage(1))
        .mockRejectedValue(new Error('down'));
      renderPage({ sampleHost });
      await screen.findByText(/of 16 cores/);
      await act(async () => {
        await vi.advanceTimersByTimeAsync(1100);
      });
      expect(screen.getByText(/Not updated since/)).toBeTruthy();
      expect(screen.getByText(/of 16 cores/)).toBeTruthy();
    } finally {
      vi.useRealTimers();
    }
  });
});
