/** The GitHub session as the GUI sees it; mirrors `heracles.v1.GitHubSession` without the wire details. */

export type Integration =
  { state: 'disabled' } | { state: 'unavailable'; problems: readonly string[] } | { state: 'ready' };

export type AuthStatus = 'unauthenticated' | 'authorizing' | 'authorized' | 'reauthorize';

export type AttemptStatus =
  'requesting' | 'awaiting' | 'verifying' | 'authorized' | 'denied' | 'expired' | 'cancelled' | 'failed';

/** Why an attempt failed or a new authorization is required; a subset of `GitHubErrorReason`. */
export type Failure =
  | 'provider-unavailable'
  | 'rate-limited'
  | 'provider-configuration'
  | 'identity-mismatch'
  | 'credentials-lost';

export interface Account {
  login: string;
  name: string;
  profileUrl: string;
  verifiedAt: Date;
}

export interface Attempt {
  /** The backend's id of the attempt, which polls and cancellations name. */
  id?: string;
  status: AttemptStatus;
  userCode: string;
  verificationUri: string;
  expiresAt: Date;
  failure?: Failure;
  retrying?: boolean;
  retryAfterSeconds?: number;
}

export interface Session {
  integration: Integration;
  status: AuthStatus;
  account?: Account;
  attempt?: Attempt;
  authorizedAt?: Date;
  reauthorizeReason?: Failure;
  sessionExpiresAt?: Date;
  /** GitHub's page where the user reviews and revokes app authorizations. */
  authorizationsUrl: string;
  /** Where an owner installs the GitHub App, so private repositories become visible; empty without one. */
  installationUrl: string;
}

/** The attempt is still going: the dialog keeps waiting. */
export function attemptActive(a: Attempt | undefined): boolean {
  return a !== undefined && ['requesting', 'awaiting', 'verifying'].includes(a.status);
}

/** One sentence on why an attempt ended or why GitHub needs a new authorization. */
export function failureText(f: Failure | undefined, retryAfterSeconds?: number): string {
  switch (f) {
    case 'provider-unavailable':
      return 'GitHub is not reachable right now. Try again in a few minutes.';
    case 'rate-limited':
      return `GitHub asks to wait before a new attempt${retryAfterSeconds ? `: try again in ${String(Math.ceil(retryAfterSeconds / 60))} min` : ''}.`;
    case 'provider-configuration':
      return "GitHub refused this installation's app: the device flow is off or the client ID is wrong. Check [github] in config.toml.";
    case 'identity-mismatch':
      return 'GitHub reported a different account than the connected one, so Heracles dropped the credentials.';
    case 'credentials-lost':
      return 'Heracles no longer has valid credentials for this account, for example after they were revoked on GitHub.';
    default:
      return 'The connection failed. Try again.';
  }
}

/** A session as one answer of the backend carries it, with the order and the pace of its reads. */
export interface SessionSnapshot {
  session: Session;
  /** Random per backend process: a new one means the backend restarted. */
  epoch: string;
  /** Grows with every change within an epoch. */
  version: number;
  /** How often to read the session again, and the attempt while one is in progress. */
  pollMs: number;
  attemptPollMs: number;
}

/** The GitHubService calls the provider makes; every one answers with the session after it. */
export interface GitHubCalls {
  /** Reads the session, creating one when the browser has none (GetSession). */
  read: () => Promise<SessionSnapshot>;
  /** Starts a device-flow attempt, or returns the one in progress (StartAuthorization). */
  start: () => Promise<SessionSnapshot>;
  /** Reads an attempt in progress (GetAuthorization). */
  poll: (attemptId: string) => Promise<SessionSnapshot>;
  /** Cancels an attempt (CancelAuthorization). */
  cancel: (attemptId: string) => Promise<SessionSnapshot>;
  /** Forgets the account on this machine (Logout). */
  logout: () => Promise<SessionSnapshot>;
  /** Asks GitHub to confirm the account again (VerifyAccount). */
  verify: () => Promise<SessionSnapshot>;
}

/**
 * Whether `next` should replace `held`: a snapshot of another backend process always does, one of
 * the same process only when it is not older, so a late answer never restores a superseded state.
 */
export function isNewer(next: SessionSnapshot, held: SessionSnapshot | undefined): boolean {
  if (next.epoch !== held?.epoch) return true;
  return next.version >= held.version;
}
