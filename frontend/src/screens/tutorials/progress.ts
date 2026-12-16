import { useCallback, useRef, useState } from 'react';
import type { ChapterProgress } from './types';
import { STORAGE_KEYS } from '../../storage/keys';

/** The localStorage key; the version moves when the shape changes, so old data is ignored. */
export const PROGRESS_KEY = STORAGE_KEYS.tutorialProgress;

/** What the browser keeps about the tutorials. */
export interface ProgressData {
  chapters: Record<string, ChapterProgress>;
  /** The landing's open sections, as the reader left them; undefined before the first change. */
  openSections?: string[] | undefined;
}

const EMPTY: ProgressData = { chapters: {} };

/** A storage the hook reads and writes; window.localStorage in the app, a fake in tests. */
export type ProgressStorage = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>;

/** Parses stored progress, dropping anything that is not the expected shape. */
export function parseProgress(raw: string | null): ProgressData {
  if (!raw) return EMPTY;
  const value: unknown = JSON.parse(raw);
  if (typeof value !== 'object' || value === null) throw new Error('progress is not an object');
  const v = value as { chapters?: unknown; openSections?: unknown };
  const chapters: Record<string, ChapterProgress> = {};
  if (typeof v.chapters === 'object' && v.chapters !== null) {
    for (const [slug, p] of Object.entries(v.chapters as Record<string, unknown>)) {
      if (typeof p !== 'object' || p === null) continue;
      const { opened, done } = p as { opened?: unknown; done?: unknown };
      chapters[slug] = {
        ...(typeof opened === 'number' && { opened }),
        ...(typeof done === 'number' && { done }),
      };
    }
  }
  const openSections = Array.isArray(v.openSections)
    ? v.openSections.filter((s): s is string => typeof s === 'string')
    : undefined;
  return { chapters, openSections };
}

/** The browser's storage, or undefined when it is blocked (private mode, a policy). */
function defaultStorage(): ProgressStorage | undefined {
  try {
    return window.localStorage;
  } catch {
    return undefined;
  }
}

/** Reads the stored progress; available is false when storage is blocked or holds bad data. */
function load(storage: ProgressStorage | undefined): { data: ProgressData; available: boolean } {
  if (!storage) return { data: EMPTY, available: false };
  try {
    return { data: parseProgress(storage.getItem(PROGRESS_KEY)), available: true };
  } catch {
    return { data: EMPTY, available: false };
  }
}

/**
 * The reader's progress, kept in the browser. When storage is blocked or corrupt the pages still
 * work, progress lasts only for the visit, and `available` is false so they can say so.
 */
export function useTutorialProgress(storage: ProgressStorage | undefined = defaultStorage()) {
  const [state, setState] = useState(() => load(storage));
  // The latest state, so a change can be written to storage outside React's state updater.
  const latest = useRef(state);

  const update = useCallback(
    (change: (d: ProgressData) => ProgressData) => {
      const s = latest.current;
      const data = change(s.data);
      let available = s.available;
      if (available && storage) {
        try {
          storage.setItem(PROGRESS_KEY, JSON.stringify(data));
        } catch {
          available = false;
        }
      }
      latest.current = { data, available };
      setState(latest.current);
    },
    [storage],
  );

  const setChapter = useCallback(
    (slug: string, change: (p: ChapterProgress) => ChapterProgress) => {
      update((d) => ({ ...d, chapters: { ...d.chapters, [slug]: change(d.chapters[slug] ?? {}) } }));
    },
    [update],
  );

  return {
    chapters: state.data.chapters,
    openSections: state.data.openSections,
    available: state.available,
    /** Records that the chapter was opened now. */
    markOpened: useCallback(
      (slug: string) => {
        setChapter(slug, (p) => ({ ...p, opened: Date.now() }));
      },
      [setChapter],
    ),
    /** Marks the chapter done, or not done; not done keeps it opened. */
    setDone: useCallback(
      (slug: string, done: boolean) => {
        setChapter(slug, (p) => (done ? { ...p, done: Date.now() } : { opened: p.opened ?? Date.now() }));
      },
      [setChapter],
    ),
    setOpenSections: useCallback(
      (ids: string[]) => {
        update((d) => ({ ...d, openSections: ids }));
      },
      [update],
    ),
    /** Forgets every chapter's progress and the open sections. */
    reset: useCallback(() => {
      update(() => EMPTY);
    }, [update]),
  };
}
