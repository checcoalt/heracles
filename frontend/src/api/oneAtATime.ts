/**
 * `run` with one call open at a time, for a slow read that would otherwise hold several of the
 * browser's few connections. A call asked for while one runs waits for it to end, and all those
 * waiting share the one run that follows.
 */
export function oneAtATime<T>(run: () => Promise<T>): () => Promise<T> {
  let running: Promise<T> | undefined;
  let next: Promise<T> | undefined;
  const start = () => {
    next = undefined;
    const mine = run().finally(() => {
      if (!next) running = undefined;
    });
    running = mine;
    return mine;
  };
  return () => (running ? (next ??= running.then(start, start)) : start());
}
