import { describe, expect, it } from 'vitest';
import manifest from '../../../../docs/docs.json';
import { compileGuide } from '../../../build/guide/compile';
import { HELP_HOME, HELP_TOPICS, helpFor } from '../../features/help/helpTopics';

// Every Markdown file under docs/, as the build reads them. Links to files outside docs/ are
// checked by `npm run docs:check`, which reads the disk; here they count as present.
const files = import.meta.glob<string>('../../../../docs/**/*.md', {
  query: '?raw',
  import: 'default',
  eager: true,
});
const PREFIX = '../../../../docs/';
const docs = Object.fromEntries(
  Object.entries(files).map(([path, text]) => [path.slice(PREFIX.length), text]),
);
const source = {
  read: (file: string) => docs[file] ?? '',
  exists: () => true,
  markdownFiles: () => Object.keys(docs),
};

describe('the documentation in docs/', () => {
  const { guide, search } = compileGuide(manifest, source);

  it('compiles, and every page has text to search', () => {
    expect(guide.sections.length).toBeGreaterThan(0);
    for (const page of Object.values(guide.pages)) {
      expect(
        search.some((s) => s.slug === page.slug && s.text !== ''),
        page.slug,
      ).toBe(true);
    }
  });

  it('has every page and heading the help links point at', () => {
    for (const topic of [HELP_HOME, ...Object.values(HELP_TOPICS)]) {
      const page = guide.pages[topic.slug];
      expect(page, topic.slug).toBeDefined();
      if (topic.heading)
        expect(
          page?.headings.map((h) => h.id),
          `${topic.slug}#${topic.heading}`,
        ).toContain(topic.heading);
    }
  });
});

describe('helpFor', () => {
  it('finds the topic by the first route segment', () => {
    expect(helpFor('/settings')).toBe('/docs/config-reference');
    expect(helpFor('/settings/deployment')).toBe('/docs/config-reference');
  });

  it('falls back to the first page', () => {
    expect(helpFor('/')).toBe('/docs/guide/what-heracles-is');
    expect(helpFor('/docker')).toBe('/docs/guide/what-heracles-is');
  });
});
