import { useCallback, useEffect, useRef, useState } from 'react';
import { ApiError } from '../../api/errors';
import { errorMessage } from '../../format/errorMessage';
import type { SaveState } from './types';

/** How long the canvas stays still before it is saved, so a drag is one save, not fifty. */
export const AUTOSAVE_MS = 800;

/** How often saving is tried again while the backend is out of reach. */
export const RETRY_MS = 5000;

/** Conflicts in a row before saving gives up: someone else saves faster than this tab can merge. */
const MAX_CONFLICTS = 5;

/** Why saving stopped: the backend is gone, or it refused the change. */
export type SaveProblem = { kind: 'offline' } | { kind: 'refused'; reason: string };

export interface Autosave<T> {
  save: SaveState;
  /** Why the last save failed; saving waits for the next change, for `retry`, or for the backend to answer again. */
  problem?: SaveProblem;
  /** Saves again now. */
  retry: () => void;
  /** Saves what is on screen without waiting for it to rest; resolves to why it is not saved, if it is not. */
  settle: () => Promise<string | undefined>;
  /** Takes `value` as saved: it is what the backend holds already, so it needs no save. */
  accept: (value: T) => void;
}

/**
 * Saves `value` a moment after it stops changing, one save at a time: a change during a save is
 * saved right after it. A conflict (someone else saved first) runs `merge`, which brings their
 * work into `value`; the merge is then saved like any change. A backend out of reach is tried again
 * every few seconds; a change the backend refused waits for the next change, or for a retry.
 */
export function useAutosave<T>(
  value: T,
  write: (value: T) => Promise<void>,
  merge: () => Promise<void>,
  delayMs: number = AUTOSAVE_MS,
): Autosave<T> {
  const [save, setSave] = useState<SaveState>('saved');
  const [problem, setProblem] = useState<SaveProblem>();
  const saved = useRef(value);
  const latest = useRef(value);
  const busy = useRef(false);
  // Why saving stopped, as `problem` once it is drawn. Out of reach, the retry timer saves, not a change.
  const stopped = useRef<SaveProblem | undefined>(undefined);
  const conflicts = useRef(0);
  // The save running now, so `settle` can wait for it.
  const running = useRef<Promise<void>>(Promise.resolve());

  // The latest callbacks, so the save loop below never changes and needs no dependencies.
  const calls = useRef({ write, merge });
  useEffect(() => {
    calls.current = { write, merge };
  });

  const flush = useCallback(
    async function run(): Promise<void> {
      if (busy.current) return;
      const next = latest.current;
      if (next === saved.current) return;
      const fail = (e: unknown) => {
        stopped.current = failureOf(e);
        setProblem(stopped.current);
      };
      busy.current = true;
      // After a merge the next save is the merged value, which arrives with the next render.
      let merged = false;
      setSave('saving');
      let done: () => void = () => undefined;
      running.current = new Promise<void>((r) => (done = r));
      try {
        await calls.current.write(next);
        saved.current = next;
        stopped.current = undefined;
        conflicts.current = 0;
        setProblem(undefined);
      } catch (e) {
        const failure = e instanceof ApiError ? e.failure : 'failed';
        if (failure === 'conflict' && conflicts.current < MAX_CONFLICTS) {
          conflicts.current += 1;
          // Their work comes into the canvas; the merge is the next change to save.
          try {
            await calls.current.merge();
            merged = true;
          } catch (m) {
            fail(m);
          }
        } else {
          fail(e);
        }
      } finally {
        busy.current = false;
        done();
        setSave(latest.current === saved.current ? 'saved' : 'unsaved');
        // What changed during the save goes next. After a merge `latest` still holds the value before
        // it, and saving that would drop the other client's work: the merge is drawn by the next turn.
        if (merged) window.setTimeout(() => void run(), delayMs);
        else if (stopped.current?.kind !== 'offline' && latest.current !== next) void run();
      }
    },
    [delayMs],
  );

  useEffect(() => {
    latest.current = value;
    if (value === saved.current) {
      // An edit undone before it was saved, or after a refusal: nothing is left to save. A save that
      // runs still sends that edit, and the loop saves this value after it.
      if (!busy.current) {
        stopped.current = undefined;
        setProblem(undefined);
        setSave('saved');
      }
      return;
    }
    setSave((s) => (s === 'saving' ? s : 'unsaved'));
    if (stopped.current?.kind === 'offline') return;
    const t = window.setTimeout(() => void flush(), delayMs);
    return () => {
      window.clearTimeout(t);
    };
  }, [value, flush, delayMs]);

  const retry = useCallback(() => {
    stopped.current = undefined;
    conflicts.current = 0;
    void flush();
  }, [flush]);

  const unreachable = problem?.kind === 'offline';
  useEffect(() => {
    if (!unreachable) return;
    const t = window.setInterval(retry, RETRY_MS);
    return () => {
      window.clearInterval(t);
    };
  }, [unreachable, retry]);

  const settle = useCallback(async () => {
    await running.current;
    if (latest.current !== saved.current) await flush();
    await running.current;
    if (stopped.current?.kind === 'offline') return 'The backend is not reachable.';
    if (stopped.current) return stopped.current.reason;
    // A merge is saved once it is drawn.
    return latest.current === saved.current
      ? undefined
      : 'The scenario changed elsewhere meanwhile. Try again in a moment.';
  }, [flush]);

  return {
    save,
    ...(problem && { problem }),
    retry,
    settle,
    accept: (v: T) => {
      saved.current = v;
      latest.current = v;
      setSave('saved');
    },
  };
}

/** How a failed save or merge reads: the backend out of reach, or its refusal. */
function failureOf(e: unknown): SaveProblem {
  const failure = e instanceof ApiError ? e.failure : 'failed';
  if (failure === 'unreachable') return { kind: 'offline' };
  if (failure === 'conflict')
    return { kind: 'refused', reason: 'This scenario keeps changing elsewhere. Retry in a moment.' };
  return { kind: 'refused', reason: errorMessage(e) };
}
