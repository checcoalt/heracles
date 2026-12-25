/** How long after a stream ended it is opened again. */
export const REOPEN_MS = 2000;

/**
 * Keeps a stream without an end open while the page is visible, until `stop` aborts. Each such
 * stream holds one of the few connections a browser opens to a host, shared by all its tabs, so a
 * hidden page gives its own back. `open` reads the stream until it ends or its signal aborts, and
 * handles its errors; it runs again when the page shows, or a moment after the stream ended.
 */
export function follow(open: (signal: AbortSignal) => Promise<void>, stop: AbortSignal): void {
  let current: AbortController | undefined;
  let timer: number | undefined;
  const start = async () => {
    if (current || document.visibilityState === 'hidden') return;
    const mine = new AbortController();
    current = mine;
    await open(mine.signal);
    if (mine.signal.aborted) return;
    timer = window.setTimeout(() => {
      current = undefined;
      void start();
    }, REOPEN_MS);
  };
  const end = () => {
    window.clearTimeout(timer);
    current?.abort();
    current = undefined;
  };
  const turn = () => {
    if (document.visibilityState === 'hidden') end();
    else void start();
  };
  document.addEventListener('visibilitychange', turn);
  stop.addEventListener('abort', () => {
    document.removeEventListener('visibilitychange', turn);
    end();
  });
  void start();
}
