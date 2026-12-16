import { useEffect, useRef } from 'react';
import { isClean, type EditingCalls, type EditingWork } from '../../api/editing';
import { ApiError } from '../../api/errors';
import { STORAGE_KEYS } from '../../storage/keys';

/** How often the session says it is alive: well under the backend's unreachable_after (60 s). */
export const HEARTBEAT_MS = 15_000;

/** This browser's id, kept across tabs and visits; a fresh one when storage is unavailable. */
function clientId(): string {
  try {
    const kept = localStorage.getItem(STORAGE_KEYS.clientId);
    if (kept) return kept;
    const made = crypto.randomUUID();
    localStorage.setItem(STORAGE_KEYS.clientId, made);
    return made;
  } catch {
    return crypto.randomUUID();
  }
}

/**
 * Keeps the backend told what this tab holds unsaved on a scenario, so a delete or unlink made
 * elsewhere waits for it. The session opens with the editor, reports each change of the work (one
 * report at a time, the latest last), says it is alive every few seconds, and closes when the
 * editor leaves with everything saved. With unsaved work it stays open: someone removing the
 * scenario sees it and decides.
 */
export function useEditingSession(calls: EditingCalls, scenario: string, work: EditingWork): void {
  const session = useRef('');
  const latest = useRef(work);
  const sequence = useRef(0n);
  const busy = useRef(false);
  const dirty = useRef(false);
  const ready = useRef(false);

  /** Sends the latest work, reopening a session the backend no longer knows. */
  const report = useRef(async (): Promise<void> => {
    if (!ready.current) return;
    if (busy.current) {
      dirty.current = true;
      return;
    }
    busy.current = true;
    try {
      sequence.current += 1n;
      await calls.update(scenario, session.current, sequence.current, latest.current);
    } catch (e) {
      if (e instanceof ApiError && e.failure === 'not-found')
        await calls.open(scenario, session.current, clientId(), latest.current).catch(() => undefined);
    } finally {
      busy.current = false;
      if (dirty.current) {
        dirty.current = false;
        void report.current();
      }
    }
  });

  useEffect(() => {
    session.current = crypto.randomUUID();
    const id = session.current;
    let live = true;
    void calls
      .open(scenario, id, clientId(), latest.current)
      .then(() => {
        if (!live) return;
        ready.current = true;
        void report.current();
      })
      .catch(() => undefined);
    const beat = window.setInterval(() => {
      if (ready.current) void calls.touch(scenario, id).catch(() => undefined);
    }, HEARTBEAT_MS);
    const leave = () => {
      if (isClean(latest.current)) void calls.close(scenario, id, true);
    };
    window.addEventListener('pagehide', leave);
    return () => {
      live = false;
      ready.current = false;
      window.clearInterval(beat);
      window.removeEventListener('pagehide', leave);
      if (isClean(latest.current)) void calls.close(scenario, id).catch(() => undefined);
    };
  }, [calls, scenario]);

  useEffect(() => {
    latest.current = work;
    void report.current();
  }, [work]);
}
