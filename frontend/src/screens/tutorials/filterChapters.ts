import type { ChapterProgress, TutorialSectionMeta } from './types';
import { compareNames } from '../../format/names';

/** The Progress filter: every chapter, those not done yet, or those done. */
export type ProgressFilter = 'all' | 'not-done' | 'done';

/** What the landing filters by. */
export interface ChapterFilter {
  search: string;
  /** Chosen topics; a chapter matches when it has any of them. */
  topics: readonly string[];
  progress: ProgressFilter;
}

/** True when no filter is in effect. */
export function isUnfiltered(f: ChapterFilter): boolean {
  return f.search.trim() === '' && f.topics.length === 0 && f.progress === 'all';
}

/**
 * The sections with only the chapters that match, sections left empty dropped. The search looks
 * at the title, the subtitle and the topics; every word must appear, in any order and case.
 */
export function filterChapters(
  sections: readonly TutorialSectionMeta[],
  f: ChapterFilter,
  progress: Readonly<Record<string, ChapterProgress>>,
): TutorialSectionMeta[] {
  const words = f.search.toLowerCase().split(/\s+/).filter(Boolean);
  const topics = new Set(f.topics);
  return sections
    .map((s) => ({
      ...s,
      chapters: s.chapters.filter((c) => {
        const text = [c.title, c.subtitle, ...c.topics].join(' ').toLowerCase();
        if (!words.every((w) => text.includes(w))) return false;
        if (topics.size > 0 && !c.topics.some((t) => topics.has(t))) return false;
        const done = progress[c.slug]?.done !== undefined;
        if (f.progress === 'done' && !done) return false;
        if (f.progress === 'not-done' && done) return false;
        return true;
      }),
    }))
    .filter((s) => s.chapters.length > 0);
}

/** Every topic of the catalog, sorted, each once. */
export function allTopics(sections: readonly TutorialSectionMeta[]): string[] {
  return [...new Set(sections.flatMap((s) => s.chapters.flatMap((c) => c.topics)))].sort(compareNames);
}
