import { createElement } from 'react';
import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import manifest from '../../../../docs/docs.json';
import { compileGuide } from '../../../build/guide/compile';
import { Prose, type ProseBlock } from '../../components';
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

  it('assigns valid column layouts to every table in docs/', () => {
    const tables: { slug: string; block: Extract<ProseBlock, { type: 'table' }> }[] = [];
    const visit = (slug: string, blocks: readonly ProseBlock[]) => {
      for (const b of blocks) {
        if (b.type === 'table') tables.push({ slug, block: b });
        else if (b.type === 'callout' || b.type === 'quote') {
          const { children: inner } = b;
          visit(slug, inner);
        } else if (b.type === 'list') for (const item of b.items) visit(slug, item);
      }
    };
    for (const page of Object.values(guide.pages)) visit(page.slug, page.blocks);
    expect(tables.length).toBeGreaterThan(100);

    render(createElement(Prose, { blocks: tables.map((t) => t.block) }));
    const rendered = screen.getAllByRole('table');
    expect(rendered).toHaveLength(tables.length);
    let checkedProto = false;
    let checkedMedium = false;
    rendered.forEach((el, idx) => {
      const entry = tables[idx];
      if (!entry) return;
      const headers = within(el).getAllByRole('columnheader');
      expect(headers, entry.slug).toHaveLength(entry.block.head.length);
      const cols = [...el.querySelectorAll('colgroup > col')];
      expect(cols, entry.slug).toHaveLength(entry.block.head.length);
      const explicitWidths = cols.map((c) => (c as HTMLElement).style.width).filter(Boolean);
      for (const w of explicitWidths) {
        expect(w, entry.slug).toMatch(/^[1-9]\d*%$/);
      }
      if (explicitWidths.length === cols.length && cols.length <= 100) {
        const sum = explicitWidths.reduce((acc, w) => acc + parseInt(w, 10), 0);
        expect(sum, entry.slug).toBe(100);
      }
      if (entry.slug === 'modules/proto' && entry.block.head.length === 3) {
        checkedProto = true;
        expect(headers.map((h) => h.className)).toEqual([
          'hs-prose__cell--compact',
          'hs-prose__cell--compact',
          'hs-prose__cell--prose',
        ]);
      }
      if (entry.slug === 'modules/backend/domain/medium' && entry.block.head.length === 4) {
        checkedMedium = true;
        expect(headers.every((h) => h.className === '')).toBe(true);
      }
    });
    expect(checkedProto).toBe(true);
    expect(checkedMedium).toBe(true);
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
