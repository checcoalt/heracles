import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ToastProvider } from '../../components';
import { GitHubAccountSection } from './GitHubAccountSection';
import { GitHubProvider } from './GitHubProvider';
import { SampleGitHubProvider } from './SampleGitHubProvider';
import { MOCK_ATTEMPT_POLL_MS, mockSession, type MockOutcome } from './mockGitHub';
import { isNewer, type GitHubCalls, type SessionSnapshot } from './session';

function renderAccount(outcome: MockOutcome) {
  return render(
    <ToastProvider>
      <SampleGitHubProvider initial={mockSession('unauthenticated')} outcome={outcome} userDelayMs={1000}>
        <GitHubAccountSection />
      </SampleGitHubProvider>
    </ToastProvider>,
  );
}

/**
 * Lets the timers run `ms` and every answer they trigger settle, one poll at a time: React applies
 * an answer, and arms the next poll, only when an act scope ends.
 */
async function elapse(ms: number) {
  for (let left = ms; ; left -= MOCK_ATTEMPT_POLL_MS) {
    await act(async () => {
      await vi.advanceTimersByTimeAsync(Math.max(0, Math.min(left, MOCK_ATTEMPT_POLL_MS)));
    });
    if (left <= MOCK_ATTEMPT_POLL_MS) return;
  }
}

describe('GitHub account', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it('connects through the device flow and shows the account', async () => {
    renderAccount('approve');
    await elapse(0);
    fireEvent.click(screen.getByRole('button', { name: 'Connect GitHub account' }));
    await elapse(0);
    expect(screen.getByText('Asking GitHub for a code.')).toBeTruthy();
    await elapse(MOCK_ATTEMPT_POLL_MS);
    expect(screen.getAllByText('WDJB-MJHT', { exact: false }).length).toBeGreaterThan(0);
    await elapse(1000 + 2 * MOCK_ATTEMPT_POLL_MS);
    expect(screen.getByRole('link', { name: /^octo-lab/ })).toBeTruthy();
  });

  it('offers a new code after a denial', async () => {
    renderAccount('deny');
    await elapse(0);
    fireEvent.click(screen.getByRole('button', { name: 'Connect GitHub account' }));
    await elapse(1000 + 2 * MOCK_ATTEMPT_POLL_MS);
    expect(screen.getByText('The authorization was denied')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Get a new code' })).toBeTruthy();
  });

  it('does not call a failed disconnect done', async () => {
    const read = () =>
      Promise.resolve({
        epoch: 'a',
        version: 1,
        pollMs: 600_000,
        attemptPollMs: 600_000,
        session: mockSession('authorized'),
      });
    const refuse = () => Promise.reject(new Error('GitHub did not answer within 10s'));
    render(
      <ToastProvider>
        <GitHubProvider calls={{ read, start: read, cancel: read, logout: refuse }}>
          <GitHubAccountSection />
        </GitHubProvider>
      </ToastProvider>,
    );
    await elapse(0);
    fireEvent.click(screen.getByRole('button', { name: 'Disconnect' }));
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Disconnect' }));
    await elapse(0);
    expect(screen.getAllByText('GitHub did not answer within 10s').length).toBeGreaterThan(0);
    expect(screen.queryAllByText(/^Disconnected/)).toHaveLength(0);
    expect(screen.getByRole('dialog')).toBeTruthy();
  });

  it('drops a late answer that is older than the session shown', async () => {
    const snapshot = (version: number, status: 'authorized' | 'unauthenticated'): SessionSnapshot => ({
      epoch: 'a',
      version,
      pollMs: 1000,
      attemptPollMs: 1000,
      session: mockSession(status),
    });
    // The read sent before the disconnect answers after it.
    let answerLate: (s: SessionSnapshot) => void = () => undefined;
    const read = vi
      .fn<() => Promise<SessionSnapshot>>()
      .mockResolvedValueOnce(snapshot(1, 'authorized'))
      .mockImplementationOnce(() => new Promise((resolve) => (answerLate = resolve)));
    const logout = () => Promise.resolve(snapshot(2, 'unauthenticated'));
    render(
      <ToastProvider>
        <GitHubProvider calls={{ read, start: read, cancel: read, logout }}>
          <GitHubAccountSection />
        </GitHubProvider>
      </ToastProvider>,
    );
    await elapse(0);
    await elapse(1000);
    expect(read).toHaveBeenCalledTimes(2);
    fireEvent.click(screen.getByRole('button', { name: 'Disconnect' }));
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Disconnect' }));
    await elapse(0);
    expect(screen.getByRole('button', { name: 'Connect GitHub account' })).toBeTruthy();
    answerLate(snapshot(1, 'authorized'));
    await elapse(0);
    expect(screen.getByRole('button', { name: 'Connect GitHub account' })).toBeTruthy();
  });

  it('says why GitHub cannot be used when the backend does not report the session', async () => {
    const fail = () => Promise.reject(new Error('The Heracles backend is not reachable.'));
    const calls: GitHubCalls = {
      read: fail,
      start: fail,
      cancel: fail,
      logout: fail,
    };
    render(
      <ToastProvider>
        <GitHubProvider calls={calls}>
          <GitHubAccountSection />
        </GitHubProvider>
      </ToastProvider>,
    );
    await elapse(0);
    expect(screen.getByText('The Heracles backend is not reachable.')).toBeTruthy();
  });
});

describe('isNewer', () => {
  const snap = (epoch: string, version: number): SessionSnapshot => ({
    epoch,
    version,
    pollMs: 1,
    attemptPollMs: 1,
    session: mockSession('unauthenticated'),
  });

  it('takes the first snapshot, a newer one, and any of a restarted backend', () => {
    expect(isNewer(snap('a', 1), undefined)).toBe(true);
    expect(isNewer(snap('a', 3), snap('a', 2))).toBe(true);
    expect(isNewer(snap('b', 1), snap('a', 9))).toBe(true);
  });

  it('drops a late answer of the same backend', () => {
    expect(isNewer(snap('a', 2), snap('a', 3))).toBe(false);
  });
});
