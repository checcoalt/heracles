import { render as renderPlain, screen, within } from '@testing-library/react';
import type { ReactElement } from 'react';
import { MemoryRouter } from 'react-router-dom';
import { describe, expect, it } from 'vitest';
import { MarkdownSubsetError, parseMarkdown, slugify } from './parse';
import { Prose } from './Prose';
import { tableColumns } from './tableLayout';
import { SAMPLE_MARKDOWN } from '../../test/proseSample';

describe('slugify', () => {
  it('matches Python-Markdown', () => {
    expect(slugify('Change the build inputs')).toBe('change-the-build-inputs');
    expect(slugify('  What is `config.toml`?  ')).toBe('what-is-configtoml');
    expect(slugify('Ports - and   spaces')).toBe('ports-and-spaces');
  });
});

describe('parseMarkdown', () => {
  it('takes the title from the first heading and parses every construct', () => {
    const doc = parseMarkdown(SAMPLE_MARKDOWN);
    expect(doc.title).toBe('Deploy and watch');
    const types = doc.blocks.map((b) => b.type);
    expect(types).toEqual([
      'paragraph',
      'heading',
      'paragraph',
      'list',
      'callout',
      'heading',
      'paragraph',
      'table',
      'heading',
      'code',
      'code',
      'quote',
      'rule',
      'callout',
    ]);
    expect(doc.headings).toEqual([
      { id: 'what-a-deploy-does', depth: 2, text: 'What a deploy does' },
      { id: 'follow-the-progress', depth: 2, text: 'Follow the progress' },
      { id: 'change-the-build-inputs', depth: 3, text: 'Change the build inputs' },
    ]);
  });

  it('turns GitHub alerts into callouts with their kind and body', () => {
    const [callout] = parseMarkdown(
      '> [!CAUTION]\n> Deleting removes **everything**.\n>\n> - and more\n',
    ).blocks;
    expect(callout).toMatchObject({ type: 'callout', kind: 'danger' });
    if (callout?.type !== 'callout') throw new Error('expected callout');
    const { children } = callout;
    expect(children.map((c) => c.type)).toEqual(['paragraph', 'list']);
    expect(children[0]).toEqual({
      type: 'paragraph',
      children: [
        { type: 'text', value: 'Deleting removes ' },
        { type: 'strong', children: [{ type: 'text', value: 'everything' }] },
        { type: 'text', value: '.' },
      ],
    });
  });

  it('maps each alert marker, case ignored', () => {
    const kinds = ['NOTE', 'tip', 'Warning', 'CAUTION'].map((m) => {
      const [b] = parseMarkdown(`> [!${m}]\n> text\n`).blocks;
      return b?.type === 'callout' ? b.kind : b?.type;
    });
    expect(kinds).toEqual(['note', 'tip', 'warning', 'danger']);
  });

  it('keeps a plain block quote a quote', () => {
    const [quote] = parseMarkdown('> [link](x.md) text\n').blocks;
    expect(quote?.type).toBe('quote');
  });

  it('keeps mkdocs admonition syntax inside fenced code as code', () => {
    const [code] = parseMarkdown('```text\n!!! note\n    not a callout\n```\n').blocks;
    expect(code).toEqual({ type: 'code', lang: 'text', value: '!!! note\n    not a callout' });
  });

  it('numbers repeated headings as mkdocs does and avoids _N collisions', () => {
    const doc = parseMarkdown('## Setup\n\n## Setup\n\n> [!NOTE]\n> ## Setup\n');
    expect(doc.headings.map((h) => h.id)).toEqual(['setup', 'setup_1', 'setup_2']);
    const colliding = parseMarkdown('## Setup\n\n## Setup\n\n## Setup_1\n');
    const ids = colliding.headings.map((h) => h.id);
    expect(new Set(ids).size).toBe(ids.length);
    expect(ids).toEqual(['setup', 'setup_1', 'setup_1_1']);
  });

  it('handles nested fenced code with mkdocs syntax, ragged GFM tables, and trailing spaces after alerts', () => {
    const nested = parseMarkdown('````md\n```text\n!!! note\n```\n````\n');
    expect(nested.blocks[0]).toMatchObject({ type: 'code', lang: 'md' });
    expect(() => parseMarkdown('> !!! note\n> body\n')).toThrow(MarkdownSubsetError);

    const ragged = parseMarkdown('| A | B |\n| - | - |\n| 1 | 2 | extra |\n| only |\n');
    const [table] = ragged.blocks;
    if (table?.type !== 'table') throw new Error('expected table');
    expect(table.rows).toHaveLength(2);
    expect(table.rows[0]).toHaveLength(2);
    expect(table.rows[1]).toHaveLength(2);

    const spaced = parseMarkdown('> [!NOTE]  \n> next line\n');
    const [callout] = spaced.blocks;
    if (callout?.type !== 'callout' || callout.children[0]?.type !== 'paragraph') {
      throw new Error('expected callout paragraph');
    }
    expect(callout.children[0].children[0]).toEqual({ type: 'text', value: 'next line' });
  });

  it.each([
    ['javascript link', '[x](javascript:alert(1))\n'],
    ['uppercase javascript link', '[x](JaVaScRiPt:alert(1))\n'],
    ['data link', '[x](data:text/html,<script>1</script>)\n'],
    ['vbscript link', '[x](vbscript:msgbox(1))\n'],
  ])('blocks unsafe URL scheme (%s)', (_label, source) => {
    expect(() => parseMarkdown(source)).toThrow(MarkdownSubsetError);
  });

  it('rewrites links and images through the options', () => {
    const doc = parseMarkdown('[a](other.md#x) and <https://example.com>\n\n![Topology](topology.svg)\n', {
      resolveLink: (href) => ({ href: `/docs/${href}`, external: href.startsWith('https:') }),
      resolveImage: (src) => `/assets/${src}`,
    });
    const [para, image] = doc.blocks;
    expect(para?.type === 'paragraph' && para.children[0]).toMatchObject({
      type: 'link',
      href: '/docs/other.md#x',
      external: false,
    });
    expect(para?.type === 'paragraph' && para.children[2]).toMatchObject({ type: 'link', external: true });
    expect(image).toEqual({ type: 'image', src: '/assets/topology.svg', alt: 'Topology' });
  });

  it.each([
    ['raw HTML', '<div>x</div>\n', 1],
    ['a second level-1 heading', 'text\n\n# Again\n', 3],
    ['a level-5 heading', '##### Deep\n', 1],
    ['an mkdocs admonition', 'text\n\n!!! note\n    body\n', 3],
    ['an unknown alert', '> [!IMPORTANT]\n> body\n', 1],
    ['an alert without a body', '> [!NOTE]\n', 1],
    ['a task list', '- [ ] todo\n', 1],
    ['strikethrough', '~~gone~~\n', 1],
    ['an inline image', 'see ![x](x.svg) here\n', 1],
  ])('refuses %s with its line', (_name, source, line) => {
    let error: unknown;
    try {
      parseMarkdown(source);
    } catch (e) {
      error = e;
    }
    expect(error).toBeInstanceOf(MarkdownSubsetError);
    expect((error as MarkdownSubsetError).line).toBe(line);
  });

  it('keeps line numbers inside an alert', () => {
    expect(() => parseMarkdown('> [!NOTE]\n> one\n>\n> <b>x</b>\n')).toThrow(/^line 4:/);
  });
});

/** The content inside the app's router. */
const render = (content: ReactElement) => renderPlain(content, { wrapper: MemoryRouter });

describe('Prose', () => {
  it('captions code by the name of its language, and an unknown one by its info string', () => {
    render(<Prose blocks={parseMarkdown('```python\nx = 1\n```\n\n```text\nplain\n```\n').blocks} />);
    expect(screen.getByText('Python')).toBeTruthy();
    expect(screen.getByText('Text')).toBeTruthy();
  });

  it('renders headings with anchors, callouts, tables and code', () => {
    render(<Prose blocks={parseMarkdown(SAMPLE_MARKDOWN).blocks} anchors />);
    expect(screen.getByRole('heading', { level: 2, name: /What a deploy does/ }).id).toBe(
      'what-a-deploy-does',
    );
    expect(
      screen.getByRole('link', { name: 'Link to this section: Follow the progress' }).getAttribute('href'),
    ).toBe('#follow-the-progress');
    expect(screen.getByRole('complementary', { name: 'Warning' })).toBeTruthy();
    const table = screen.getByRole('region', { name: 'Table 1' });
    expect(within(table).getAllByRole('row')).toHaveLength(4);
    expect(screen.getByText('TOML')).toBeTruthy();
    expect(screen.getByText('Run on the host')).toBeTruthy();
  });

  it('opens external links in a new tab and says so', () => {
    render(<Prose blocks={parseMarkdown('[Docker](https://docs.docker.com)\n').blocks} />);
    const link = screen.getByRole('link', { name: /Docker/ });
    expect(link.getAttribute('target')).toBe('_blank');
    expect(link.textContent).toContain('(opens in a new tab)');
  });

  it('keeps internal links in the app and hands code to renderCode', () => {
    const blocks = parseMarkdown(
      '[Setup](/docs/setup) and [below](#limits)\n\n```diagram\nA -> B\n```\n',
    ).blocks;
    render(
      <Prose
        blocks={blocks}
        renderCode={(lang, code) => (lang === 'diagram' ? <p>drawn: {code}</p> : undefined)}
      />,
    );
    expect(screen.getByRole('link', { name: 'Setup' }).getAttribute('href')).toBe('/docs/setup');
    expect(screen.getByRole('link', { name: 'below' }).getAttribute('href')).toBe('/#limits');
    expect(screen.getByText('drawn: A -> B')).toBeTruthy();
  });

  it('renders tight list items without paragraphs', () => {
    render(<Prose blocks={parseMarkdown('- one\n- two\n').blocks} />);
    const items = screen.getAllByRole('listitem');
    expect(items).toHaveLength(2);
    for (const item of items) {
      expect(within(item).queryByRole('paragraph')).toBeNull();
    }
  });

  it('gives compact identifier columns shrink-to-fit widths and lets prose take the rest', () => {
    const md = [
      '| File | Service | Role |',
      '| :--- | :--- | :--- |',
      '| `control.proto` | `ControlService` | A scenario lifecycle, events, status, logs, metrics, diagnostics and configuration. |',
      '| `management.proto` | `ManagementService` | Sources at rest, chunked uploads, topology saves and shared libraries. |',
    ].join('\n');
    const [table] = parseMarkdown(md).blocks;
    if (table?.type !== 'table') throw new Error('expected a table');
    expect(tableColumns(table.head, table.rows)).toEqual([
      { role: 'compact', width: '1%' },
      { role: 'compact', width: '1%' },
      { role: 'prose' },
    ]);

    render(<Prose blocks={[table]} />);
    const fileCell = screen.getByRole('cell', { name: 'control.proto' });
    const serviceCell = screen.getByRole('cell', { name: 'ControlService' });
    const roleCell = screen.getByRole('cell', { name: /A scenario lifecycle/ });
    expect(fileCell.className).toContain('hs-prose__cell--compact');
    expect(serviceCell.className).toContain('hs-prose__cell--compact');
    expect(roleCell.className).toContain('hs-prose__cell--prose');
  });
});

describe('tableColumns', () => {
  it('keeps natural auto sizing when every column is already short', () => {
    const md = [
      '| Medium | Runner | Attacher |',
      '| :--- | :--- | :--- |',
      '| `ethernet` | no | yes |',
      '| `wifi` | yes | yes |',
    ].join('\n');
    const [table] = parseMarkdown(md).blocks;
    if (table?.type !== 'table') throw new Error('expected a table');
    expect(tableColumns(table.head, table.rows)).toEqual([
      { role: 'auto' },
      { role: 'auto' },
      { role: 'auto' },
    ]);
  });

  it('splits wrapping columns proportionally without letting one outlier row hijack the table', () => {
    const md = [
      '| Key | Default | Description |',
      '| :--- | :--- | :--- |',
      '| `read_timeout` | `"5s"` | Time a client may take to send request headers before timing out. |',
      '| `idle_timeout` | `"120s"` | Idle keep-alive connections are closed after this duration elapses. |',
      '| `shutdown_timeout` | `"10s"` | Grace for in-flight requests and streams at shutdown. |',
      '| `allowed_origins` | the local origins of ports 8080 and 5173, on `localhost` and `127.0.0.1` | Exact browser origins of a personal local installation when GitHub is enabled. |',
    ].join('\n');
    const [table] = parseMarkdown(md).blocks;
    if (table?.type !== 'table') throw new Error('expected a table');
    const specs = tableColumns(table.head, table.rows);
    expect(specs[0]).toEqual({ role: 'compact', width: '1%' });
    expect(specs[1]?.role).toBe('medium');
    expect(specs[2]?.role).toBe('prose');
    // Description keeps a larger share than Default despite the one long Default row.
    const defPct = parseInt(specs[1]?.width ?? '0', 10);
    const descPct = parseInt(specs[2]?.width ?? '0', 10);
    expect(descPct).toBeGreaterThan(defPct);
    expect(1 + defPct + descPct).toBe(100);
  });

  it('sums to exactly 100% across many wrapping and compact columns', () => {
    for (const totalCols of [5, 6, 7, 8, 10, 12]) {
      const head = Array.from({ length: totalCols }, (_, i) => [
        { type: 'text' as const, value: `Col ${String(i)}` },
      ]);
      const row = Array.from({ length: totalCols }, (_, i) => [
        {
          type: 'text' as const,
          value:
            i < 2 ? `k${String(i)}` : `wrapping description text number ${String(i)} `.repeat((i % 3) + 1),
        },
      ]);
      const specs = tableColumns(head, [row]);
      const sum = specs.reduce((acc, s) => acc + parseInt(s.width ?? '0', 10), 0);
      expect(sum, `${String(totalCols)} columns`).toBe(100);
    }
  });
});
