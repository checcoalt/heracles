import { create, type MessageInitShape } from '@bufbuild/protobuf';
import { timestampFromDate } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { act, fireEvent, render, screen, within } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  CancelAuthorizationResponseSchema,
  GetSessionResponseSchema,
  GitHubAccountSchema,
  GitHubAttemptStatus,
  GitHubAuthorizationAttemptSchema,
  GitHubAuthStatus,
  GitHubErrorReason,
  GitHubErrorSchema,
  GitHubIntegrationState,
  GitHubSessionSchema,
  LogoutResponseSchema,
  StartAuthorizationResponseSchema,
} from '../../api/generated/heracles/v1/github_pb';
import { ToastProvider } from '../../components';
import { GitHubAccountSection } from './GitHubAccountSection';
import { GitHubProvider, useGitHub } from './GitHubProvider';

// The backend client, answering with the messages of the contract: the provider runs over the
// app's own calls, not over their stand-in.
const backend = vi.hoisted(() => ({
  getSession: vi.fn(),
  startAuthorization: vi.fn(),
  cancelAuthorization: vi.fn(),
  logout: vi.fn(),
}));
vi.mock('../../api/client', async (real) => ({
  ...(await real<typeof import('../../api/client')>()),
  githubClient: backend,
}));

const { githubApi } = await import('../../api/github');

const POLL_MS = 5_000;
const ATTEMPT_POLL_MS = 2_000;
const { UNAUTHENTICATED, AUTHORIZING, AUTHORIZED, REAUTHORIZATION_REQUIRED } = GitHubAuthStatus;

let version = 0n;

interface Extra {
  account?: MessageInitShape<typeof GitHubAccountSchema>;
  attempt?: MessageInitShape<typeof GitHubAuthorizationAttemptSchema>;
}

/** A ready session in `status`, newer than the ones before it. */
function session(status: GitHubAuthStatus, extra: Extra = {}) {
  version += 1n;
  return create(GitHubSessionSchema, {
    epoch: 'e1',
    stateVersion: version,
    integration: { state: GitHubIntegrationState.READY },
    status,
    sessionPollIntervalMs: BigInt(POLL_MS),
    attemptPollIntervalMs: BigInt(ATTEMPT_POLL_MS),
    ...extra,
  });
}

/** GetSession's answer. */
function answer(status: GitHubAuthStatus, extra?: Extra) {
  return create(GetSessionResponseSchema, { session: session(status, extra), csrfToken: 'csrf' });
}

const attempt = (attemptId = 'a1', status = GitHubAttemptStatus.AWAITING_USER) => ({
  attempt: {
    attemptId,
    status,
    userCode: 'WDJB-MJHT',
    verificationUri: 'https://github.com/login/device',
    expiresAt: timestampFromDate(new Date(Date.now() + 900_000)),
  },
});
const authorizing = () => answer(AUTHORIZING, attempt());
const started = () =>
  create(StartAuthorizationResponseSchema, { session: session(AUTHORIZING, attempt()), csrfToken: 'csrf-2' });
const connected = () =>
  answer(AUTHORIZED, { account: { login: 'octo', profileUrl: 'https://github.com/octo' } });

function refusal(code: Code, reason: GitHubErrorReason) {
  return new ConnectError('refused', code, undefined, [{ desc: GitHubErrorSchema, value: { reason } }]);
}

/** What a screen runs once the account it asked for is connected. */
const then = vi.fn();

/** A screen that needs the account. */
function Asker() {
  const { signIn } = useGitHub();
  return (
    <button
      onClick={() => {
        signIn(then);
      }}
    >
      Push
    </button>
  );
}

/** Opens the app's GitHub account section and waits for the first answer. */
async function open() {
  render(
    <ToastProvider>
      <GitHubProvider calls={githubApi}>
        <GitHubAccountSection />
        <Asker />
      </GitHubProvider>
    </ToastProvider>,
  );
  await elapse(0);
}

async function elapse(ms: number) {
  await act(async () => {
    await vi.advanceTimersByTimeAsync(ms);
  });
}

async function press(name: string) {
  fireEvent.click(screen.getByRole('button', { name }));
  await elapse(0);
}

describe('GitHub session over the wire', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.resetAllMocks();
  });

  it('shows the code of the session, follows the attempt with GetSession and connects', async () => {
    backend.getSession.mockResolvedValueOnce(answer(UNAUTHENTICATED));
    await open();
    backend.startAuthorization.mockResolvedValue(started());
    await press('Connect GitHub account');
    expect(screen.getByText('WDJB-MJHT')).toBeTruthy();
    backend.getSession.mockResolvedValue(connected());
    await elapse(ATTEMPT_POLL_MS);
    expect(backend.getSession).toHaveBeenCalledTimes(2);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(screen.getByRole('link', { name: /^octo/ })).toBeTruthy();
  });

  it('joins the attempt of the session after a reload, and only then shows its code', async () => {
    backend.getSession.mockResolvedValue(authorizing());
    await open();
    let join: (r: unknown) => void = () => undefined;
    backend.startAuthorization.mockReturnValue(new Promise((resolve) => (join = resolve)));
    await press('Continue connecting');
    expect(backend.startAuthorization).toHaveBeenCalledWith({}, { headers: { 'X-Heracles-CSRF': 'csrf' } });
    expect(screen.queryByText('WDJB-MJHT')).toBeNull();
    join(started());
    await elapse(0);
    expect(screen.getByText('WDJB-MJHT')).toBeTruthy();
  });

  it('shows the code once GitHub issued it', async () => {
    backend.getSession.mockResolvedValueOnce(answer(UNAUTHENTICATED));
    await open();
    const { attempt: asked } = attempt('a1', GitHubAttemptStatus.REQUESTING_CODE);
    backend.startAuthorization.mockResolvedValue(
      create(StartAuthorizationResponseSchema, {
        session: session(AUTHORIZING, { attempt: { ...asked, userCode: '' } }),
        csrfToken: 'csrf-2',
      }),
    );
    await press('Connect GitHub account');
    expect(screen.getByText('Asking GitHub for a code.')).toBeTruthy();
    backend.getSession.mockResolvedValue(authorizing());
    await elapse(ATTEMPT_POLL_MS);
    expect(screen.getByText('WDJB-MJHT')).toBeTruthy();
  });

  it('cancels an attempt whose dialog was closed before the start answered', async () => {
    backend.getSession.mockResolvedValue(answer(UNAUTHENTICATED));
    await open();
    let start: (r: unknown) => void = () => undefined;
    backend.startAuthorization.mockReturnValue(new Promise((resolve) => (start = resolve)));
    backend.cancelAuthorization.mockResolvedValue(
      create(CancelAuthorizationResponseSchema, { session: session(UNAUTHENTICATED) }),
    );
    await press('Connect GitHub account');
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Cancel' }));
    expect(backend.cancelAuthorization).not.toHaveBeenCalled();
    start(started());
    await elapse(0);
    expect(backend.cancelAuthorization).toHaveBeenCalledTimes(1);
  });

  it('never shows the code of an attempt it did not join', async () => {
    backend.getSession.mockResolvedValueOnce(answer(UNAUTHENTICATED));
    await open();
    backend.startAuthorization.mockResolvedValue(started());
    await press('Connect GitHub account');
    // A cookie planted from another port brings another session, with its own attempt.
    backend.getSession.mockResolvedValue(answer(AUTHORIZING, attempt('planted')));
    await elapse(ATTEMPT_POLL_MS);
    expect(screen.getByRole('dialog')).toBeTruthy();
    expect(screen.queryByText('WDJB-MJHT')).toBeNull();
  });

  it.each([UNAUTHENTICATED, REAUTHORIZATION_REQUIRED])(
    'finishes the sign-in when another tab already connected the account (status %i)',
    async (status) => {
      backend.getSession.mockResolvedValueOnce(answer(status));
      await open();
      backend.startAuthorization.mockRejectedValue(
        refusal(Code.FailedPrecondition, GitHubErrorReason.ALREADY_AUTHORIZED),
      );
      backend.getSession.mockResolvedValue(connected());
      await press('Push');
      expect(screen.queryByRole('dialog')).toBeNull();
      expect(then).toHaveBeenCalledTimes(1);
      expect(screen.getByText('Connected to GitHub as octo.')).toBeTruthy();
      expect(screen.queryByText('The GitHub account did not update.')).toBeNull();
    },
  );

  it('announces nothing on a page that finds the account connected', async () => {
    backend.getSession.mockResolvedValue(connected());
    await open();
    await elapse(POLL_MS);
    expect(screen.queryByText('Connected to GitHub as octo.')).toBeNull();
  });

  it('follows a sign-in another tab finishes, with no dialog of its own', async () => {
    backend.getSession.mockResolvedValueOnce(authorizing());
    await open();
    backend.getSession.mockResolvedValue(connected());
    await elapse(ATTEMPT_POLL_MS);
    expect(screen.getByRole('link', { name: /^octo/ })).toBeTruthy();
    expect(screen.queryByText('Connected to GitHub as octo.')).toBeNull();
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(then).not.toHaveBeenCalled();
  });

  it('keeps reading an attempt after failed reads, and reports them once', async () => {
    backend.getSession.mockResolvedValueOnce(authorizing());
    await open();
    backend.getSession.mockRejectedValueOnce(new Error('down')).mockRejectedValueOnce(new Error('down'));
    await elapse(ATTEMPT_POLL_MS);
    await elapse(ATTEMPT_POLL_MS);
    expect(screen.getAllByText('The GitHub account did not update.')).toHaveLength(1);
    backend.getSession.mockResolvedValue(connected());
    await elapse(ATTEMPT_POLL_MS);
    expect(screen.getByRole('link', { name: /^octo/ })).toBeTruthy();
  });

  it('recovers from a first read that failed', async () => {
    backend.getSession.mockRejectedValueOnce(new Error('The backend is starting.'));
    await open();
    expect(screen.getByText('The backend is starting.')).toBeTruthy();
    backend.getSession.mockResolvedValue(answer(UNAUTHENTICATED));
    await elapse(POLL_MS);
    expect(screen.getByRole('button', { name: 'Connect GitHub account' })).toBeTruthy();
  });

  it('repeats a read whose cookie another tab is renewing, without reporting it', async () => {
    const rotated = refusal(Code.Aborted, GitHubErrorReason.SESSION_ROTATED);
    backend.getSession.mockRejectedValueOnce(rotated).mockRejectedValueOnce(rotated);
    backend.getSession.mockResolvedValue(connected());
    await open();
    expect(screen.queryByText('refused')).toBeNull();
    await elapse(1_000);
    expect(screen.getByRole('link', { name: /^octo/ })).toBeTruthy();
  });

  it('does not poll while nobody is connected, and sees a connected session expire', async () => {
    backend.getSession.mockResolvedValueOnce(connected());
    await open();
    backend.getSession.mockResolvedValue(answer(UNAUTHENTICATED));
    await elapse(POLL_MS);
    expect(screen.getByRole('button', { name: 'Connect GitHub account' })).toBeTruthy();
    await elapse(10 * POLL_MS);
    expect(backend.getSession).toHaveBeenCalledTimes(2);
  });

  const { DENIED, FAILED } = GitHubAttemptStatus;

  it('keeps offering a new code when the call for one fails', async () => {
    backend.getSession.mockResolvedValueOnce(answer(UNAUTHENTICATED));
    await open();
    backend.startAuthorization.mockResolvedValueOnce(started());
    await press('Connect GitHub account');
    backend.getSession.mockResolvedValue(answer(UNAUTHENTICATED, attempt('a1', DENIED)));
    await elapse(ATTEMPT_POLL_MS);
    expect(screen.getByText('The authorization was denied')).toBeTruthy();
    backend.startAuthorization.mockRejectedValueOnce(new Error('down'));
    await press('Get a new code');
    expect(screen.getByText('The authorization was denied')).toBeTruthy();
    backend.startAuthorization.mockResolvedValue(started());
    await press('Get a new code');
    expect(screen.getByText('WDJB-MJHT')).toBeTruthy();
  });

  it('finishes a sign-in asked before the first answer when the account is already connected', async () => {
    let first: (r: unknown) => void = () => undefined;
    backend.getSession.mockReturnValueOnce(new Promise((resolve) => (first = resolve)));
    backend.getSession.mockResolvedValue(connected());
    await open();
    backend.startAuthorization.mockRejectedValue(
      refusal(Code.FailedPrecondition, GitHubErrorReason.ALREADY_AUTHORIZED),
    );
    await press('Push');
    first(connected());
    await elapse(POLL_MS);
    expect(screen.queryByRole('dialog')).toBeNull();
    expect(then).toHaveBeenCalledTimes(1);
  });

  it('offers a code in a dialog opened while the backend did not answer', async () => {
    backend.getSession.mockRejectedValueOnce(new Error('The backend is starting.'));
    await open();
    await press('Push');
    backend.getSession.mockResolvedValue(answer(UNAUTHENTICATED));
    await elapse(POLL_MS);
    expect(screen.getByText('The connection did not complete')).toBeTruthy();
    backend.startAuthorization.mockResolvedValue(started());
    await press('Get a new code');
    expect(screen.getByText('WDJB-MJHT')).toBeTruthy();
  });

  it.each([
    ['the session is lost', undefined],
    ['another tab started one that failed', attempt('a2', FAILED)],
  ])('offers a new code when its attempt is gone: %s', async (_, left) => {
    backend.getSession.mockResolvedValueOnce(answer(UNAUTHENTICATED));
    await open();
    backend.startAuthorization.mockResolvedValue(started());
    await press('Connect GitHub account');
    backend.getSession.mockResolvedValue(answer(UNAUTHENTICATED, left));
    await elapse(ATTEMPT_POLL_MS);
    expect(screen.getByText('The connection did not complete')).toBeTruthy();
    backend.startAuthorization.mockResolvedValue(started());
    await press('Get a new code');
    expect(screen.getByText('WDJB-MJHT')).toBeTruthy();
  });

  it('does not say connected when a new sign-in fails after a disconnection', async () => {
    const authorized = attempt('a1', GitHubAttemptStatus.AUTHORIZED);
    backend.getSession.mockResolvedValueOnce(answer(UNAUTHENTICATED));
    await open();
    backend.startAuthorization.mockResolvedValueOnce(started());
    await press('Push');
    backend.getSession.mockResolvedValueOnce(
      answer(AUTHORIZED, { ...authorized, account: { login: 'octo' } }),
    );
    backend.getSession.mockResolvedValue(answer(UNAUTHENTICATED, authorized));
    await elapse(ATTEMPT_POLL_MS);
    expect(then).toHaveBeenCalledTimes(1);
    await elapse(POLL_MS);
    backend.startAuthorization.mockRejectedValue(new Error('down'));
    await press('Push');
    expect(screen.queryByText('Connected.')).toBeNull();
    expect(screen.getByRole('button', { name: 'Get a new code' })).toBeTruthy();
  });

  it('stops polling after a disconnection', async () => {
    backend.getSession.mockResolvedValue(connected());
    await open();
    backend.logout.mockResolvedValue(create(LogoutResponseSchema, { session: session(UNAUTHENTICATED) }));
    fireEvent.click(screen.getByRole('button', { name: 'Disconnect' }));
    fireEvent.click(within(screen.getByRole('dialog')).getByRole('button', { name: 'Disconnect' }));
    await elapse(0);
    expect(screen.getByRole('button', { name: 'Connect GitHub account' })).toBeTruthy();
    await elapse(10 * POLL_MS);
    expect(backend.getSession).toHaveBeenCalledTimes(1);
  });

  it('connects from a page whose session ended while nothing was read', async () => {
    backend.getSession.mockResolvedValue(answer(UNAUTHENTICATED));
    await open();
    backend.startAuthorization.mockRejectedValueOnce(
      refusal(Code.Unauthenticated, GitHubErrorReason.SESSION_REQUIRED),
    );
    backend.startAuthorization.mockResolvedValue(started());
    await press('Connect GitHub account');
    expect(screen.getByText('WDJB-MJHT')).toBeTruthy();
  });
});
