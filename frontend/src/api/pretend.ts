/** Waits `ms`, standing in for a request until the app talks to the backend. */
export function pretend(ms = 800): Promise<void> {
  return new Promise((resolve) => {
    window.setTimeout(resolve, ms);
  });
}
