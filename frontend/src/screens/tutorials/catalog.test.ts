import { describe, expect, it } from 'vitest';
import {
  countDone,
  flattenCatalog,
  freeScenario,
  nextChapter,
  readingMinutes,
  readingState,
  templateIds,
} from './catalog';
import { allTopics, filterChapters } from './filterChapters';
import { TEST_SECTIONS } from './testData';

describe('catalog', () => {
  it('numbers chapters per section and links neighbours across sections', () => {
    const flat = flattenCatalog(TEST_SECTIONS);
    expect(flat.map((c) => `${c.sectionId}:${String(c.number)}/${String(c.ofTotal)}`)).toEqual([
      'basics:1/3',
      'basics:2/3',
      'basics:3/3',
      'wireless:1/1',
    ]);
    expect(flat[2]?.next?.slug).toBe('wifi');
    expect(flat[3]?.prev?.slug).toBe('loop');
    expect(flat[0]?.prev).toBeUndefined();
  });

  it('estimates at least one minute and finds template ids', () => {
    expect(readingMinutes('one two')).toBe(1);
    expect(readingMinutes('w '.repeat(900))).toBe(5);
    expect(
      templateIds('x\n```heracles-scenario\ntemplate: a-b\n```\n```heracles-scenario\ntemplate: c\n```\n'),
    ).toEqual(['a-b', 'c']);
    expect(templateIds('```heracles-scenario\nname: x\n```\n')).toEqual([]);
  });

  it('derives the reading state and the chapter to continue', () => {
    expect(readingState(undefined)).toBe('pending');
    expect(readingState({ opened: 1 })).toBe('current');
    expect(readingState({ opened: 1, done: 2 })).toBe('done');
    const chapters = TEST_SECTIONS[0]?.chapters ?? [];
    expect(nextChapter(chapters, {})?.slug).toBe('tour');
    expect(nextChapter(chapters, { tour: { done: 1 } })?.slug).toBe('first');
    // The latest opened, not done, wins over the first not done.
    expect(nextChapter(chapters, { first: { opened: 1 }, loop: { opened: 5 } })?.slug).toBe('loop');
    expect(
      nextChapter(chapters, { tour: { done: 1 }, first: { done: 1 }, loop: { done: 1 } }),
    ).toBeUndefined();
    expect(countDone(chapters, { tour: { done: 1 }, first: { opened: 1 } })).toBe(1);
  });

  it('proposes the first free name and id', () => {
    expect(freeScenario('Loop', 'loop', new Set())).toEqual({ name: 'Loop', id: 'loop' });
    expect(freeScenario('Loop', 'loop', new Set(['loop', 'loop-2']))).toEqual({
      name: 'Loop 3',
      id: 'loop-3',
    });
  });
});

describe('filterChapters', () => {
  const all = { search: '', topics: [], progress: 'all' as const };

  it('matches every word in title, subtitle or topics, and drops empty sections', () => {
    const r = filterChapters(TEST_SECTIONS, { ...all, search: 'tank WATER' }, {});
    expect(r.map((s) => s.chapters.map((c) => c.slug))).toEqual([['first']]);
    expect(filterChapters(TEST_SECTIONS, { ...all, search: 'wi-fi' }, {}).map((s) => s.id)).toEqual([
      'wireless',
    ]);
  });

  it('filters by any chosen topic and by progress', () => {
    const bySignals = filterChapters(TEST_SECTIONS, { ...all, topics: ['Signals', 'Wi-Fi'] }, {});
    expect(bySignals.flatMap((s) => s.chapters.map((c) => c.slug))).toEqual(['first', 'loop', 'wifi']);
    const progress = { tour: { done: 1 } };
    expect(
      filterChapters(TEST_SECTIONS, { ...all, progress: 'done' }, progress).flatMap((s) =>
        s.chapters.map((c) => c.slug),
      ),
    ).toEqual(['tour']);
    expect(
      filterChapters(TEST_SECTIONS, { ...all, progress: 'not-done' }, progress)[0]?.chapters,
    ).toHaveLength(2);
  });

  it('lists every topic once, sorted', () => {
    expect(allTopics(TEST_SECTIONS)).toEqual(['Controller', 'Interface', 'Plant Node', 'Signals', 'Wi-Fi']);
  });
});
