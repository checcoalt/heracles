import type {
  Account,
  Attempt,
  Failure,
  GitHubCalls,
  Integration,
  Session,
  SessionSnapshot,
} from './session';

/** How the mocked device flow ends, for the prototype and the stories. */
export type MockOutcome = 'approve' | 'deny' | 'expire' | Failure;

export const SAMPLE_ACCOUNT: Account = {
  login: 'octo-lab',
  name: 'Octo Lab',
  profileUrl: 'https://github.com/octo-lab',
  verifiedAt: new Date(Date.now() - 12 * 60_000),
};

const URLS = {
  authorizationsUrl: 'https://github.com/settings/apps/authorizations',
  installationUrl: 'https://github.com/apps/heracles-cps/installations/new',
};

/** A session in one of its resting states, for stories and tests. */
export function mockSession(
  status: Session['status'] | 'disabled' | 'unavailable',
  extra: Partial<Session> = {},
): Session {
  const ready: Integration = { state: 'ready' };
  if (status === 'disabled')
    return { integration: { state: 'disabled' }, status: 'unauthenticated', ...URLS, ...extra };
  if (status === 'unavailable')
    return {
      integration: {
        state: 'unavailable',
        problems: ['api.address must be a loopback address while github.enabled is true'],
      },
      status: 'unauthenticated',
      ...URLS,
      ...extra,
    };
  const base: Session = { integration: ready, status, ...URLS };
  if (status === 'authorized')
    return {
      ...base,
      account: SAMPLE_ACCOUNT,
      authorizedAt: new Date(Date.now() - 2 * 3_600_000),
      sessionExpiresAt: new Date(Date.now() + 22 * 3_600_000),
      ...extra,
    };
  if (status === 'reauthorize')
    return { ...base, account: SAMPLE_ACCOUNT, reauthorizeReason: 'credentials-lost', ...extra };
  return { ...base, ...extra };
}

export const MOCK_CODE = 'WDJB-MJHT';
export const VERIFICATION_URI = 'https://github.com/login/device';

/** How often the stand-in asks to be read again while an attempt runs, in ms. */
export const MOCK_ATTEMPT_POLL_MS = 300;
const CODE_LIFETIME_MS = 15 * 60_000;

/**
 * In-memory GitHubService calls for stories and tests, answering with the sessions the backend
 * sends: the device flow ends as `outcome` says, `userDelayMs` after it started, without any network.
 */
export function mockGitHubCalls(
  initial: Session,
  outcome: MockOutcome = 'approve',
  userDelayMs = 5000,
): GitHubCalls {
  let session = initial;
  let version = 1;
  let startedAt = 0;
  // The session an attempt started from, restored when it ends without an account.
  let previous = initial;
  const snap = (): Promise<SessionSnapshot> =>
    Promise.resolve({
      session,
      epoch: 'mock',
      version,
      pollMs: 60_000,
      attemptPollMs: MOCK_ATTEMPT_POLL_MS,
    });
  const change = (next: Session) => {
    session = next;
    version += 1;
  };
  /** The session with no account in it, as while connecting or after a logout. */
  const bare = (status: Session['status'], attempt: Attempt | undefined): Session => ({
    integration: session.integration,
    status,
    authorizationsUrl: session.authorizationsUrl,
    installationUrl: session.installationUrl,
    ...(attempt && { attempt }),
  });
  const end = (attempt: Attempt, result: Partial<Attempt>) => {
    change({ ...previous, attempt: { ...attempt, ...result } });
  };
  /** Ends the attempt once the mocked user acted on GitHub. */
  const settle = () => {
    const { status, attempt } = session;
    if (status !== 'authorizing' || !attempt || Date.now() - startedAt < userDelayMs) return;
    if (outcome === 'approve') {
      const now = new Date();
      change({
        ...bare('authorized', { ...attempt, status: 'authorized' }),
        account: { ...SAMPLE_ACCOUNT, verifiedAt: now },
        authorizedAt: now,
        sessionExpiresAt: new Date(now.getTime() + 24 * 3_600_000),
      });
    } else if (outcome === 'deny' || outcome === 'expire')
      end(attempt, { status: outcome === 'deny' ? 'denied' : 'expired' });
    else end(attempt, { status: 'failed', failure: outcome });
  };
  return {
    read: () => {
      settle();
      return snap();
    },
    start: () => {
      if (session.status === 'authorizing') return snap();
      previous = session;
      startedAt = Date.now();
      const attempt: Attempt = {
        id: `attempt-${String(version)}`,
        status: 'awaiting',
        userCode: MOCK_CODE,
        verificationUri: VERIFICATION_URI,
        expiresAt: new Date(startedAt + CODE_LIFETIME_MS),
      };
      // GitHub refuses the code request itself: the attempt ends without a code.
      if (outcome === 'provider-configuration' || outcome === 'rate-limited')
        end(attempt, {
          status: 'failed',
          userCode: '',
          verificationUri: '',
          expiresAt: new Date(0),
          failure: outcome,
          ...(outcome === 'rate-limited' ? { retryAfterSeconds: 300 } : {}),
        });
      else change(bare('authorizing', attempt));
      return snap();
    },
    cancel: () => {
      if (session.status === 'authorizing' && session.attempt) end(session.attempt, { status: 'cancelled' });
      return snap();
    },
    logout: () => {
      change(bare('unauthenticated', session.attempt));
      return snap();
    },
    verify: () => {
      if (session.account) change({ ...session, account: { ...session.account, verifiedAt: new Date() } });
      return snap();
    },
  };
}
