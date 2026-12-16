import { Code, ConnectError } from '@connectrpc/connect';

/** Why a call failed, in the terms a page acts on. */
export type ApiFailure = 'unreachable' | 'not-found' | 'conflict' | 'invalid' | 'refused' | 'failed';

/** A failed backend call: the backend's own sentence, and what kind of failure it was. */
export class ApiError extends Error {
  readonly failure: ApiFailure;

  constructor(message: string, failure: ApiFailure) {
    super(message);
    this.name = 'ApiError';
    this.failure = failure;
  }
}

const FAILURES: Partial<Record<Code, ApiFailure>> = {
  [Code.Unavailable]: 'unreachable',
  [Code.NotFound]: 'not-found',
  [Code.Aborted]: 'conflict',
  [Code.AlreadyExists]: 'conflict',
  [Code.InvalidArgument]: 'invalid',
  [Code.FailedPrecondition]: 'refused',
  [Code.PermissionDenied]: 'refused',
};

/**
 * The error of a failed call as the pages read it. A request that never reached the backend (the
 * fetch itself failed, or the proxy answered for a backend that is down) is "unreachable"; the
 * rest keeps the backend's sentence without Connect's "[code]" prefix.
 */
export function toApiError(e: unknown): ApiError {
  if (e instanceof ApiError) return e;
  if (e instanceof ConnectError) {
    // A browser reports a failed fetch as Unknown with no response; the dev proxy as a 5xx.
    const offline = e.code === Code.Unknown && e.cause instanceof TypeError;
    const failure = offline ? 'unreachable' : (FAILURES[e.code] ?? 'failed');
    const text =
      failure === 'unreachable'
        ? 'The Heracles backend is not reachable.'
        : e.rawMessage || 'The backend gave no reason.';
    return new ApiError(text, failure);
  }
  return new ApiError(e instanceof Error && e.message ? e.message : 'The backend gave no reason.', 'failed');
}

/** Runs a call and rethrows its failure as an ApiError. */
export async function call<T>(run: () => Promise<T>): Promise<T> {
  try {
    return await run();
  } catch (e) {
    throw toApiError(e);
  }
}
