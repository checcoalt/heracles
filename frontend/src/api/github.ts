import { ConnectError } from '@connectrpc/connect';
import { timestampDate } from '@bufbuild/protobuf/wkt';
import type {
  Attempt,
  AttemptStatus,
  AuthStatus,
  Failure,
  GitHubCalls,
  Integration,
  Session,
  SessionSnapshot,
} from '../features/github/session';
import { githubClient } from './client';
import { call } from './errors';
import {
  GitHubAttemptStatus,
  GitHubAuthStatus,
  GitHubErrorReason,
  GitHubErrorSchema,
  GitHubIntegrationState,
  type GitHubAuthorizationAttempt,
  type GitHubSession,
} from './generated/heracles/v1/github_pb';

const STATUS: Partial<Record<GitHubAuthStatus, AuthStatus>> = {
  [GitHubAuthStatus.UNAUTHENTICATED]: 'unauthenticated',
  [GitHubAuthStatus.AUTHORIZING]: 'authorizing',
  [GitHubAuthStatus.AUTHORIZED]: 'authorized',
  [GitHubAuthStatus.REAUTHORIZATION_REQUIRED]: 'reauthorize',
};

const ATTEMPT: Partial<Record<GitHubAttemptStatus, AttemptStatus>> = {
  [GitHubAttemptStatus.REQUESTING_CODE]: 'requesting',
  [GitHubAttemptStatus.AWAITING_USER]: 'awaiting',
  [GitHubAttemptStatus.VERIFYING]: 'verifying',
  [GitHubAttemptStatus.AUTHORIZED]: 'authorized',
  [GitHubAttemptStatus.DENIED]: 'denied',
  [GitHubAttemptStatus.EXPIRED]: 'expired',
  [GitHubAttemptStatus.CANCELLED]: 'cancelled',
  [GitHubAttemptStatus.FAILED]: 'failed',
};

const FAILURE: Partial<Record<GitHubErrorReason, Failure>> = {
  [GitHubErrorReason.PROVIDER_UNAVAILABLE]: 'provider-unavailable',
  [GitHubErrorReason.INVALID_PROVIDER_RESPONSE]: 'provider-unavailable',
  [GitHubErrorReason.RATE_LIMITED]: 'rate-limited',
  [GitHubErrorReason.PROVIDER_CONFIGURATION]: 'provider-configuration',
  [GitHubErrorReason.IDENTITY_MISMATCH]: 'identity-mismatch',
  [GitHubErrorReason.REAUTHORIZATION_REQUIRED]: 'credentials-lost',
};

/** The poll pace when the backend names none, so a client never spins. */
const DEFAULT_POLL_MS = 30_000;
const DEFAULT_ATTEMPT_POLL_MS = 5_000;

/** A device-flow attempt as the sign-in dialog reads it; undefined for a status this client does not know. */
export function attemptFromWire(a: GitHubAuthorizationAttempt): Attempt | undefined {
  const status = ATTEMPT[a.status];
  if (!status) return undefined;
  const failure = FAILURE[a.failure];
  return {
    id: a.attemptId,
    status,
    userCode: a.userCode,
    verificationUri: a.verificationUri,
    expiresAt: a.expiresAt ? timestampDate(a.expiresAt) : new Date(0),
    ...(failure && { failure }),
    ...(a.retrying && { retrying: true }),
    ...(a.retryAfterSeconds > 0n && { retryAfterSeconds: Number(a.retryAfterSeconds) }),
  };
}

/** The integration's state; a state this client does not know reads as unavailable, never as ready. */
function integrationFromWire(s: GitHubSession): Integration {
  const i = s.integration;
  if (i?.state === GitHubIntegrationState.READY) return { state: 'ready' };
  if (i?.state === GitHubIntegrationState.DISABLED) return { state: 'disabled' };
  return { state: 'unavailable', problems: i?.problems ?? [] };
}

/**
 * A session snapshot as the GitHub provider reads it. A status this client does not know reads
 * as not connected, so the GUI never shows an account the backend did not confirm.
 */
export function sessionFromWire(s: GitHubSession): SessionSnapshot {
  const attempt = s.attempt && attemptFromWire(s.attempt);
  const reason = FAILURE[s.reauthorizationReason];
  const session: Session = {
    integration: integrationFromWire(s),
    status: STATUS[s.status] ?? 'unauthenticated',
    authorizationsUrl: s.integration?.authorizationsUrl ?? '',
    installationUrl: s.integration?.installationUrl ?? '',
    ...(s.account && {
      account: {
        login: s.account.login,
        name: s.account.name || s.account.login,
        profileUrl: s.account.profileUrl,
        verifiedAt: s.account.verifiedAt ? timestampDate(s.account.verifiedAt) : new Date(0),
      },
    }),
    ...(attempt && { attempt }),
    ...(s.authorizedAt && { authorizedAt: timestampDate(s.authorizedAt) }),
    ...(reason && { reauthorizeReason: reason }),
    ...(s.sessionExpiresAt && { sessionExpiresAt: timestampDate(s.sessionExpiresAt) }),
  };
  return {
    session,
    epoch: s.epoch,
    version: Number(s.stateVersion),
    pollMs: Number(s.sessionPollIntervalMs) || DEFAULT_POLL_MS,
    attemptPollMs: Number(s.attemptPollIntervalMs) || DEFAULT_ATTEMPT_POLL_MS,
  };
}

/** The session's CSRF token, from the last GetSession or StartAuthorization; empty before one. */
let csrfToken = '';

/** Keeps the token a response carries; an empty one (integration not ready) clears it. */
function keepToken(token: string): void {
  csrfToken = token;
}

/** The pause before repeating a read made while another call was renewing the cookie. */
const ROTATED_RETRY_MS = 500;

/**
 * Reads the session and keeps its CSRF token. While another tab's authorization is renewing the
 * cookie the read is repeated, until the browser holds the new one or the backend forgets the old.
 */
async function readSession(): Promise<SessionSnapshot> {
  for (;;) {
    try {
      const r = await githubClient.getSession({});
      keepToken(r.csrfToken);
      return snapshotOf(r.session);
    } catch (e) {
      if (githubReason(e) !== GitHubErrorReason.SESSION_ROTATED) throw e;
      await new Promise((resolve) => setTimeout(resolve, ROTATED_RETRY_MS));
    }
  }
}

/** The reason a GitHubError detail names, or UNSPECIFIED. */
export function githubReason(e: unknown): GitHubErrorReason {
  if (!(e instanceof ConnectError)) return GitHubErrorReason.UNSPECIFIED;
  return e.findDetails(GitHubErrorSchema)[0]?.reason ?? GitHubErrorReason.UNSPECIFIED;
}

/**
 * Whether a refusal only means the session moved under the call: it ended (a page with nobody
 * connected does not keep it alive), its cookie was rotated moments ago, or the token the client
 * holds is not the session's. All are cured by reading the session again.
 */
export function sessionMoved(e: unknown): boolean {
  return [
    GitHubErrorReason.SESSION_REQUIRED,
    GitHubErrorReason.SESSION_ROTATED,
    GitHubErrorReason.CSRF_INVALID,
  ].includes(githubReason(e));
}

/**
 * Runs a call that needs the browser's GitHub session, with the CSRF header. When the session
 * moved under it, reads the session again and repeats the call once. Errors stay raw, so
 * the caller can read their details.
 */
export async function withSession<T>(run: (headers: Record<string, string>) => Promise<T>): Promise<T> {
  if (!csrfToken) await readSession().catch(() => undefined);
  try {
    return await run({ 'X-Heracles-CSRF': csrfToken });
  } catch (e) {
    if (!sessionMoved(e)) throw e;
    await readSession();
    return run({ 'X-Heracles-CSRF': csrfToken });
  }
}

/** The session of a response, or a failure when it carries none. */
function snapshotOf(s: GitHubSession | undefined): SessionSnapshot {
  if (!s) throw new Error('The backend sent no GitHub session.');
  return sessionFromWire(s);
}

/** The GitHubService calls of the app's GitHub provider. */
export const githubApi: GitHubCalls = {
  read: () => call(readSession),
  start: () =>
    call(() =>
      withSession(async (headers) => {
        try {
          const r = await githubClient.startAuthorization({}, { headers });
          keepToken(r.csrfToken);
          return snapshotOf(r.session);
        } catch (e) {
          // Another tab connected the account: the session says which.
          if (githubReason(e) === GitHubErrorReason.ALREADY_AUTHORIZED) return readSession();
          throw e;
        }
      }),
    ),
  cancel: (attemptId) =>
    call(() =>
      withSession(async (headers) =>
        snapshotOf((await githubClient.cancelAuthorization({ attemptId }, { headers })).session),
      ),
    ),
  logout: () =>
    call(() =>
      withSession(async (headers) => snapshotOf((await githubClient.logout({}, { headers })).session)),
    ),
  verify: () =>
    call(() =>
      withSession(async (headers) => snapshotOf((await githubClient.verifyAccount({}, { headers })).session)),
    ),
};
