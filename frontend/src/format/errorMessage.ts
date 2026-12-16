/** The error's message, for a banner or a toast; a fixed sentence when it carries none. */
export function errorMessage(e: unknown): string {
  return e instanceof Error && e.message ? e.message : 'The server gave no reason.';
}
