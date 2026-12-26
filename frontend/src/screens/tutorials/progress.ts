import { useMemo } from 'react';
import { saveStored, useStored } from '../../hooks/useStored';
import { STORAGE_KEYS } from '../../storage/keys';
import { isSaved, parseJson, readStoredJson } from '../../storage/local';
import type { ChapterProgress } from './types';

/** The localStorage key; the version moves when the shape changes, so old data is ignored. */
export const PROGRESS_KEY = STORAGE_KEYS.tutorialProgress;

/** What the browser keeps about the tutorials. */
export interface ProgressData {
  chapters: Record<string, ChapterProgress>;
  /** The landing's open sections, as the reader left them; undefined before the first change. */
  openSections?: string[] | undefined;
}

/** The progress in a stored value, dropping anything that is not the expected shape. */
export function progressFrom(value: unknown): ProgressData {
  if (typeof value !== 'object' || value === null) return { chapters: {} };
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

/** The reader's progress, and whether this browser saves it or it lasts for the visit only. */
export function useTutorialProgress(): ProgressData & { saved: boolean } {
  const text = useStored(PROGRESS_KEY);
  const data = useMemo(() => progressFrom(parseJson(text)), [text]);
  return { ...data, saved: isSaved(PROGRESS_KEY) };
}

/** Changes the progress as it is stored now, which another tab may have changed. */
function update(change: (d: ProgressData) => ProgressData): void {
  saveStored(PROGRESS_KEY, JSON.stringify(change(progressFrom(readStoredJson(PROGRESS_KEY)))));
}

/** Records that the chapter was opened now. */
export function markOpened(slug: string): void {
  update((d) => ({
    ...d,
    chapters: { ...d.chapters, [slug]: { ...d.chapters[slug], opened: Date.now() } },
  }));
}

/** Marks the chapter done, or not done; not done keeps it opened. */
export function setDone(slug: string, done: boolean): void {
  update((d) => {
    const p = d.chapters[slug] ?? {};
    const next = done ? { ...p, done: Date.now() } : { opened: p.opened ?? Date.now() };
    return { ...d, chapters: { ...d.chapters, [slug]: next } };
  });
}

/** Keeps the landing's open sections. */
export function setOpenSections(ids: string[]): void {
  update((d) => ({ ...d, openSections: ids }));
}

/** Forgets every chapter's progress and the open sections. */
export function resetProgress(): void {
  saveStored(PROGRESS_KEY, JSON.stringify({ chapters: {} }));
}
