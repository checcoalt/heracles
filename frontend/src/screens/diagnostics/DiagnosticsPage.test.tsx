import { act, render, screen, waitFor, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { DiagnosticsPage, type DiagnosticsPageProps } from './DiagnosticsPage';
import { PASSING_REPORT, SAMPLE_REPORT, sampleUsage } from './sampleDiagnostics';
import type { CheckResult } from '../../features/diagnostics/types';
import type { HostUsage } from '../../features/hostUsage/types';

const never = <T,>() => new Promise<T>(() => undefined);

function renderPage(props: Partial<DiagnosticsPageProps> = {}, path = '/diagnostics') {
  return render(
    <MemoryRouter initialEntries={[path]}>
      <ToastProvider>
        <DiagnosticsPage
          runAll={() => Promise.resolve(SAMPLE_REPORT)}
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
      'Virtualization (/dev/kvm)',
      'Wireless stack',
    ]);
    expect(within(attention()).getAllByText('Run on the host')).toHaveLength(4);
    expect(screen.getByText('10 checks')).toBeTruthy();
  });

  it('shows the host figures and warns about low disk space in words', async () => {
    renderPage();
    expect(await screen.findByText(/of 16 cores/)).toBeTruthy();
    expect(screen.getByText('7.8 GiB free')).toBeTruthy();
    expect(screen.getByText('Low space')).toBeTruthy();
  });

  it('says the disk is not measured when the sample carries none', async () => {
    renderPage({ sampleHost: () => Promise.resolve({ ...sampleUsage(1), disk: undefined }) });
    expect(await screen.findByText('Not measured')).toBeTruthy();
  });

  it('re-runs every check at once and announces the new verdict', async () => {
    const user = userEvent.setup();
    const runAll = vi
      .fn<() => Promise<readonly CheckResult[]>>()
      .mockResolvedValueOnce(SAMPLE_REPORT)
      .mockResolvedValue(PASSING_REPORT);
    renderPage({ runAll });
    await verdict('1 problem blocks every deploy');
    expect(screen.queryByRole('button', { name: /^Re-run (?!all)/ })).toBeNull();
    await user.click(screen.getByRole('button', { name: 'Re-run all' }));
    expect(await verdict('Ready to deploy')).toBeTruthy();
    expect(screen.queryByRole('region', { name: /Needs attention/ })).toBeNull();
    expect(screen.getByText('14 checks')).toBeTruthy();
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
