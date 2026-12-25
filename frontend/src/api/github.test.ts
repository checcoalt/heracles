import { create } from '@bufbuild/protobuf';
import { timestampFromDate } from '@bufbuild/protobuf/wkt';
import { Code, ConnectError } from '@connectrpc/connect';
import { describe, expect, it } from 'vitest';
import {
  GitHubAttemptStatus,
  GitHubAuthStatus,
  GitHubErrorReason,
  GitHubErrorSchema,
  GitHubIntegrationState,
  GitHubSessionSchema,
} from './generated/heracles/v1/github_pb';
import { attemptFromWire, githubReason, sessionFromWire, sessionMoved } from './github';

const AT = new Date('2026-12-15T10:00:00Z');

describe('sessionFromWire', () => {
  it('maps a connected account with its dates, links and pace', () => {
    const s = sessionFromWire(
      create(GitHubSessionSchema, {
        epoch: 'e1',
        stateVersion: 7n,
        integration: {
          state: GitHubIntegrationState.READY,
          authorizationsUrl: 'https://github.com/settings/apps/authorizations',
          installationUrl: 'https://github.com/apps/x/installations/new',
        },
        status: GitHubAuthStatus.AUTHORIZED,
        account: {
          id: 1n,
          login: 'octo',
          name: '',
          profileUrl: 'https://github.com/octo',
          verifiedAt: timestampFromDate(AT),
        },
        authorizedAt: timestampFromDate(AT),
        sessionExpiresAt: timestampFromDate(AT),
        sessionPollIntervalMs: 20_000n,
        attemptPollIntervalMs: 2_000n,
      }),
    );
    expect(s).toEqual({
      epoch: 'e1',
      version: 7,
      pollMs: 20_000,
      attemptPollMs: 2_000,
      session: {
        integration: { state: 'ready' },
        status: 'authorized',
        authorizationsUrl: 'https://github.com/settings/apps/authorizations',
        installationUrl: 'https://github.com/apps/x/installations/new',
        account: { login: 'octo', name: 'octo', profileUrl: 'https://github.com/octo', verifiedAt: AT },
        authorizedAt: AT,
        sessionExpiresAt: AT,
      },
    });
  });

  it('reads an unknown integration state as unavailable and an unknown status as not connected', () => {
    const s = sessionFromWire(
      create(GitHubSessionSchema, {
        integration: { state: GitHubIntegrationState.UNSPECIFIED, problems: ['api.address'] },
        status: GitHubAuthStatus.UNSPECIFIED,
      }),
    );
    expect(s.session.integration).toEqual({ state: 'unavailable', problems: ['api.address'] });
    expect(s.session.status).toBe('unauthenticated');
    expect(s.pollMs).toBeGreaterThan(0);
  });

  it('says why a new authorization is needed', () => {
    const s = sessionFromWire(
      create(GitHubSessionSchema, {
        integration: { state: GitHubIntegrationState.DISABLED },
        status: GitHubAuthStatus.REAUTHORIZATION_REQUIRED,
        reauthorizationReason: GitHubErrorReason.IDENTITY_MISMATCH,
      }),
    );
    expect(s.session.integration).toEqual({ state: 'disabled' });
    expect(s.session.reauthorizeReason).toBe('identity-mismatch');
  });
});

describe('attemptFromWire', () => {
  it('maps a rate-limited attempt with its wait', () => {
    expect(
      attemptFromWire({
        $typeName: 'heracles.v1.GitHubAuthorizationAttempt',
        attemptId: 'a1',
        status: GitHubAttemptStatus.FAILED,
        userCode: 'AB-CD',
        verificationUri: 'https://github.com/login/device',
        expiresAt: timestampFromDate(AT),
        failure: GitHubErrorReason.RATE_LIMITED,
        retrying: false,
        retryAfterSeconds: 300n,
      }),
    ).toEqual({
      id: 'a1',
      status: 'failed',
      userCode: 'AB-CD',
      verificationUri: 'https://github.com/login/device',
      expiresAt: AT,
      failure: 'rate-limited',
      retryAfterSeconds: 300,
    });
  });

  it('drops an attempt whose status this client does not know', () => {
    expect(
      attemptFromWire({
        $typeName: 'heracles.v1.GitHubAuthorizationAttempt',
        attemptId: 'a1',
        status: GitHubAttemptStatus.UNSPECIFIED,
        userCode: '',
        verificationUri: '',
        failure: GitHubErrorReason.UNSPECIFIED,
        retrying: true,
        retryAfterSeconds: 0n,
      }),
    ).toBeUndefined();
  });
});

describe('sessionMoved', () => {
  const refusal = (code: Code, reason: GitHubErrorReason) =>
    new ConnectError('refused', code, undefined, [{ desc: GitHubErrorSchema, value: { reason } }]);

  it('retries after an ended session, a rotated cookie or a stale CSRF token', () => {
    expect(sessionMoved(refusal(Code.Unauthenticated, GitHubErrorReason.SESSION_REQUIRED))).toBe(true);
    expect(sessionMoved(refusal(Code.Aborted, GitHubErrorReason.SESSION_ROTATED))).toBe(true);
    expect(sessionMoved(refusal(Code.PermissionDenied, GitHubErrorReason.CSRF_INVALID))).toBe(true);
  });

  it('does not retry any other refusal', () => {
    expect(sessionMoved(refusal(Code.FailedPrecondition, GitHubErrorReason.NOT_AUTHORIZED))).toBe(false);
    expect(sessionMoved(new Error('x'))).toBe(false);
    expect(githubReason(new Error('x'))).toBe(GitHubErrorReason.UNSPECIFIED);
  });
});
