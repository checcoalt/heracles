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
 * report at a time, the latest last), says it is alive every few seconds, registers again when the
 * backend does not know it, and closes with the editor. A tab closed with unsaved work leaves it
 * open: someone removing the scenario sees it and decides.
 */
export function useEditingSession(calls: EditingCalls, scenario: string, work: EditingWork): void {
  const latest = useRef(work);
  // Tells the backend the latest work; set while the session runs.
  const report = useRef<() => Promise<void>>(undefined);

  useEffect(() => {
    latest.current = work;
    void report.current?.();
  }, [work]);

  useEffect(() => {
    const id = crypto.randomUUID();
    let sequence = 0n;
    let registered = false;
    let busy = false;
    let again = false;

    /** Reports the latest work, registering the session first when the backend does not know it. */
    const send = async (): Promise<void> => {
      if (busy) {
        again = true;
        return;
      }
      busy = true;
      try {
        if (registered) {
          sequence += 1n;
          await calls.update(scenario, id, sequence, latest.current);
        } else {
          await calls.open(scenario, id, clientId(), latest.current);
          registered = true;
        }
      } catch (e) {
        if (registered && unknownSession(e)) {
          registered = false;
          again = true;
        }
      } finally {
        busy = false;
        if (again) {
          again = false;
          void report.current?.();
        }
      }
    };
    report.current = send;
    void send();

    const beat = window.setInterval(() => {
      if (!registered) void send();
      else
        calls.touch(scenario, id).catch((e: unknown) => {
          if (!unknownSession(e)) return;
          registered = false;
          void report.current?.();
        });
    }, HEARTBEAT_MS);
    const leave = () => {
      if (isClean(latest.current)) void calls.close(scenario, id, true);
    };
    window.addEventListener('pagehide', leave);
    return () => {
      report.current = undefined;
      window.clearInterval(beat);
      window.removeEventListener('pagehide', leave);
      void calls.close(scenario, id).catch(() => undefined);
    };
  }, [calls, scenario]);
}

/** Whether a call failed because the backend does not know the session, or no longer. */
function unknownSession(e: unknown): boolean {
  return e instanceof ApiError && e.failure === 'refused';
}
