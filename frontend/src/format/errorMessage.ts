/** What a failure that says nothing of itself is given. */
export const NO_REASON = 'The backend gave no reason.';

/** The error's message, for a banner or a toast; a fixed sentence when it carries none. */
export function errorMessage(e: unknown): string {
  return e instanceof Error && e.message ? e.message : NO_REASON;
}
