import { useCallback, useEffect, useRef, useState, type Dispatch, type SetStateAction } from 'react';
import { errorMessage } from '../format/errorMessage';

/** What a page knows of a list or a record it reads from the backend. */
export interface Resource<T> {
  /** "loading" until the first answer; "failed" when the first read failed; "ready" after one answer. */
  status: 'loading' | 'ready' | 'failed';
  /** The last good answer; undefined until there is one. */
  data: T | undefined;
  /** Why the first read failed. */
  failure: string;
  /** What the first read threw, for a page that tells failures apart; undefined otherwise. */
  error: unknown;
  /** A later read failed: the data on screen is from `asOf`, with the reason. */
  stale: { reason: string; asOf: Date } | undefined;
  /** A read is running after the first answer. */
  refreshing: boolean;
  /** When the data was last read. */
  asOf: Date | undefined;
  /** Reads again; after a failed first read it shows the loading state again. */
  reload: () => void;
  /** Changes the data in place, for what an action just did, until the next read confirms it. */
  setData: Dispatch<SetStateAction<T | undefined>>;
}

/**
 * Reads a resource when the page shows, again on `reload`, and every `pollMs` when given. A read
 * that fails after one succeeded keeps the data and marks it stale, so a page never swaps a list
 * for an error because one refresh did not answer. Only the newest read's answer counts.
 */
export function useResource<T>(
  load: () => Promise<T>,
  pollMs?: number,
  keepPolling?: (data: T) => boolean,
): Resource<T> {
  const [status, setStatus] = useState<Resource<T>['status']>('loading');
  const [data, setData] = useState<T>();
  const [failure, setFailure] = useState('');
  const [error, setError] = useState<unknown>();
  const [stale, setStale] = useState<Resource<T>['stale']>();
  const [refreshing, setRefreshing] = useState(false);
  const [asOf, setAsOf] = useState<Date>();
  const newest = useRef(0);
  // The newest read has not answered yet.
  const reading = useRef(false);
  const had = useRef(false);
  const latest = useRef<T | undefined>(undefined);
  const pollWhile = useRef(keepPolling);
  useEffect(() => {
    latest.current = data;
    pollWhile.current = keepPolling;
  });
  const lastGood = useRef<Date | undefined>(undefined);

  const read = useCallback(async () => {
    const mine = ++newest.current;
    reading.current = true;
    try {
      const next = await load();
      if (mine !== newest.current) return;
      const now = new Date();
      had.current = true;
      lastGood.current = now;
      setData(next);
      setAsOf(now);
      setStale(undefined);
      setFailure('');
      setStatus('ready');
    } catch (e) {
      if (mine !== newest.current) return;
      if (had.current) setStale({ reason: errorMessage(e), asOf: lastGood.current ?? new Date() });
      else {
        setFailure(errorMessage(e));
        setError(e);
        setStatus('failed');
      }
    } finally {
      if (mine === newest.current) {
        reading.current = false;
        setRefreshing(false);
      }
    }
  }, [load]);

  useEffect(() => {
    // The read sets state only once the backend has answered, never while this effect runs; the
    // rule cannot see through the call.
    // eslint-disable-next-line react-hooks/set-state-in-effect
    void read();
    // A later answer of this read must not land after the page is gone or the call changed.
    return () => {
      newest.current += 1;
    };
  }, [read]);

  useEffect(() => {
    if (pollMs === undefined) return;
    // Quiet, and only while the page is seen and the page still wants it. A read slower than the
    // poll is waited for: starting over would never let one answer.
    const t = window.setInterval(() => {
      if (reading.current || document.visibilityState !== 'visible') return;
      if (latest.current !== undefined && pollWhile.current && !pollWhile.current(latest.current)) return;
      void read();
    }, pollMs);
    return () => {
      window.clearInterval(t);
    };
  }, [pollMs, read]);

  const reload = useCallback(() => {
    // The first read shows the loading state on its own; a later one is a refresh.
    if (had.current) setRefreshing(true);
    else setStatus('loading');
    void read();
  }, [read]);

  return { status, data, failure, error, stale, refreshing, asOf, reload, setData };
}
