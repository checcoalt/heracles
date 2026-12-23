import { Code, ConnectError } from '@connectrpc/connect';
import { describe, expect, it } from 'vitest';
import { ApiError, call, toApiError } from './errors';

describe('toApiError', () => {
  it('keeps the backend sentence without the code prefix and names the kind of failure', () => {
    const e = toApiError(new ConnectError('no check "x"', Code.NotFound));
    expect(e.message).toBe('no check "x"');
    expect(e.failure).toBe('not-found');
    expect(toApiError(new ConnectError('changed elsewhere', Code.Aborted)).failure).toBe('conflict');
    expect(toApiError(new ConnectError('bad id', Code.InvalidArgument)).failure).toBe('invalid');
    expect(toApiError(new ConnectError('stop it first', Code.FailedPrecondition)).failure).toBe('refused');
    expect(toApiError(new ConnectError('boom', Code.Internal)).failure).toBe('failed');
  });

  it('reads a backend that is down, and a fetch that never left, as unreachable', () => {
    const down = toApiError(new ConnectError('HTTP 502', Code.Unavailable));
    expect(down.failure).toBe('unreachable');
    expect(down.message).toBe('The Heracles backend is not reachable.');
    const offline = toApiError(
      new ConnectError('Failed to fetch', Code.Unknown, undefined, undefined, new TypeError('x')),
    );
    expect(offline.failure).toBe('unreachable');
  });

  it('keeps the reason of a backend that could not reach another service', () => {
    const e = toApiError(new ConnectError('GitHub did not answer within 10s', Code.Unavailable));
    expect(e.message).toBe('GitHub did not answer within 10s');
  });

  it('wraps anything else and leaves an ApiError as it is', () => {
    expect(toApiError(new Error('plain')).message).toBe('plain');
    expect(toApiError('nope').message).toBe('The backend gave no reason.');
    const own = new ApiError('mine', 'refused');
    expect(toApiError(own)).toBe(own);
  });
});

describe('call', () => {
  it('returns the result, or throws the failure as an ApiError', async () => {
    await expect(call(() => Promise.resolve(3))).resolves.toBe(3);
    await expect(call(() => Promise.reject(new ConnectError('gone', Code.NotFound)))).rejects.toMatchObject({
      name: 'ApiError',
      failure: 'not-found',
    });
  });
});
