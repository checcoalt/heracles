import { describe, expect, it } from 'vitest';
import { SAMPLE_SEARCH } from './sampleGuide';
import { hitCount, markTerms, queryTerms, searchGuide } from './search';

describe('queryTerms', () => {
  it('lower-cases, splits and drops repeats; short queries give nothing', () => {
    expect(queryTerms('  Snapshot  VM snapshot ')).toEqual(['snapshot', 'vm']);
    expect(queryTerms('a')).toEqual([]);
  });
});

describe('markTerms', () => {
  it('marks every occurrence, case ignored, merging neighbours', () => {
    expect(markTerms('Snapshot a snapshot', ['snap', 'shot'])).toEqual([
      { text: 'Snapshot', mark: true },
      { text: ' a ', mark: false },
      { text: 'snapshot', mark: true },
    ]);
  });
});

describe('searchGuide', () => {
  it('groups hits by page, heading matches above text matches', () => {
    const groups = searchGuide(SAMPLE_SEARCH, 'snapshot');
    expect(groups.map((g) => g.slug)).toEqual(['guide/recording']);
    expect(groups[0]?.hits.map((h) => h.section.id)).toEqual(['take-a-snapshot', 'limits']);
    expect(hitCount(groups)).toBe(2);
  });

  it('requires every word', () => {
    expect(hitCount(searchGuide(SAMPLE_SEARCH, 'snapshot container'))).toBe(1);
    expect(searchGuide(SAMPLE_SEARCH, 'snapshot zebra')).toEqual([]);
  });

  it('shows a snippet around the match', () => {
    const [group] = searchGuide(SAMPLE_SEARCH, 'pinned inputs');
    const snippet = group?.hits[0]?.snippet.map((r) => r.text).join('') ?? '';
    expect(snippet).toContain('pinned inputs');
    expect(snippet.length).toBeLessThan(240);
  });

  it('finds nothing for a short query', () => {
    expect(searchGuide(SAMPLE_SEARCH, 's')).toEqual([]);
  });
});
