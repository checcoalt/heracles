import { render, screen, within } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { MarkdownSubsetError, parseMarkdown, slugify } from './parse';
import { Prose } from './Prose';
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
    expect(callout).toMatchObject({ type: 'callout', kind: 'danger', title: '' });
    const children = callout?.type === 'callout' ? callout.children : [];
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

  it('numbers repeated headings as mkdocs does', () => {
    const doc = parseMarkdown('## Setup\n\n## Setup\n\n> [!NOTE]\n> ## Setup\n');
    expect(doc.headings.map((h) => h.id)).toEqual(['setup', 'setup_1', 'setup_2']);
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

describe('Prose', () => {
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

  it('hands internal links to renderLink and code to renderCode', () => {
    const blocks = parseMarkdown('[Setup](/docs/setup)\n\n```diagram\nA -> B\n```\n').blocks;
    render(
      <Prose
        blocks={blocks}
        renderLink={({ href, children }) => <a href={`#router${href}`}>{children}</a>}
        renderCode={(lang, code) => (lang === 'diagram' ? <p>drawn: {code}</p> : undefined)}
      />,
    );
    expect(screen.getByRole('link', { name: 'Setup' }).getAttribute('href')).toBe('#router/docs/setup');
    expect(screen.getByText('drawn: A -> B')).toBeTruthy();
  });

  it('renders tight list items without paragraphs', () => {
    const { container } = render(<Prose blocks={parseMarkdown('- one\n- two\n').blocks} />);
    expect(container.querySelectorAll('li p')).toHaveLength(0);
    expect(screen.getAllByRole('listitem')).toHaveLength(2);
  });
});
