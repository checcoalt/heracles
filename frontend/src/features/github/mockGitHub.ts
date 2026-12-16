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
 * In-memory GitHubService calls for stories and tests: the device flow ends as `outcome` says,
 * `userDelayMs` after it started, without any network.
 */
export function mockGitHubCalls(
  initial: Session,
  outcome: MockOutcome = 'approve',
  userDelayMs = 5000,
): GitHubCalls {
  let session = initial;
  let version = 0;
  let startedAt = 0;
  const snap = (): Promise<SessionSnapshot> =>
    Promise.resolve({
      session,
      epoch: 'mock',
      version: ++version,
      pollMs: 60_000,
      attemptPollMs: MOCK_ATTEMPT_POLL_MS,
    });
  const ended = (
    attempt: Attempt,
    change: Partial<Attempt>,
    status: Session['status'] = 'unauthenticated',
  ) => {
    session = { ...session, status, attempt: { ...attempt, ...change } };
  };
  return {
    read: snap,
    start: () => {
      if (session.status === 'authorizing') return snap();
      startedAt = Date.now();
      const attempt: Attempt = {
        id: `attempt-${String(version + 1)}`,
        status: 'awaiting',
        userCode: MOCK_CODE,
        verificationUri: VERIFICATION_URI,
        expiresAt: new Date(startedAt + CODE_LIFETIME_MS),
      };
      if (outcome === 'provider-configuration' || outcome === 'rate-limited')
        ended(attempt, {
          status: 'failed',
          failure: outcome,
          ...(outcome === 'rate-limited' ? { retryAfterSeconds: 300 } : {}),
        });
      else session = { ...session, status: 'authorizing', attempt };
      return snap();
    },
    poll: () => {
      const attempt = session.attempt;
      if (session.status !== 'authorizing' || !attempt || Date.now() - startedAt < userDelayMs) return snap();
      if (outcome === 'approve') {
        const now = new Date();
        session = {
          ...session,
          status: 'authorized',
          account: { ...SAMPLE_ACCOUNT, verifiedAt: now },
          authorizedAt: now,
          sessionExpiresAt: new Date(now.getTime() + 24 * 3_600_000),
          attempt: { ...attempt, status: 'authorized' },
        };
      } else if (outcome === 'deny' || outcome === 'expire')
        ended(attempt, { status: outcome === 'deny' ? 'denied' : 'expired' });
      else ended(attempt, { status: 'failed', failure: outcome });
      return snap();
    },
    cancel: () => {
      if (session.status === 'authorizing' && session.attempt)
        ended(session.attempt, { status: 'cancelled' }, session.account ? 'reauthorize' : 'unauthenticated');
      return snap();
    },
    logout: () => {
      session = {
        integration: session.integration,
        status: 'unauthenticated',
        authorizationsUrl: session.authorizationsUrl,
        installationUrl: session.installationUrl,
      };
      return snap();
    },
    verify: () => {
      if (session.account) session = { ...session, account: { ...session.account, verifiedAt: new Date() } };
      return snap();
    },
  };
}
