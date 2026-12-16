import { describe, expect, it } from 'vitest';
import {
  compileGuide,
  DocsCheckError,
  imagePlaceholder,
  REPO_URL,
  SITE_URL,
  type DocsSource,
} from '../../../build/guide/compile';
import type { DocsManifest } from '../../../build/guide/types';

const MANIFEST: DocsManifest = {
  sections: [
    { title: 'Guide', chapters: [{ title: 'Start', pages: ['guide/intro.md'] }] },
    {
      title: 'Reference',
      chapters: [{ title: 'Host', pages: [{ file: 'config-reference.md', label: 'Configuration' }] }],
    },
  ],
};

const CONFIG = '# Configuration reference\n\n## Deployment\n\nText about deployment.\n';

/** A docs/ tree in memory; `repo` lists the other repository paths that exist. */
const source = (files: Record<string, string>, repo: string[] = []): DocsSource => ({
  read: (f) => files[f] ?? '',
  exists: (path) => repo.includes(path) || Object.keys(files).some((f) => `docs/${f}` === path),
  markdownFiles: () => Object.keys(files),
});

const compile = (files: Record<string, string>, manifest = MANIFEST, repo: string[] = []) =>
  compileGuide(manifest, source(files, repo));

/** The problems compiling would report. */
const problems = (files: Record<string, string>, manifest = MANIFEST, repo: string[] = []) => {
  try {
    compile(files, manifest, repo);
    return [];
  } catch (err) {
    if (err instanceof DocsCheckError) return [...err.problems];
    throw err;
  }
};

describe('compileGuide', () => {
  it('keeps the sections, the chapters and the labels; a page is its path', () => {
    const { guide } = compile({ 'guide/intro.md': '# Intro\n\nHello.\n', 'config-reference.md': CONFIG });
    expect(guide.sections).toEqual([
      { title: 'Guide', chapters: [{ title: 'Start', pages: [{ slug: 'guide/intro', label: 'Intro' }] }] },
      {
        title: 'Reference',
        chapters: [{ title: 'Host', pages: [{ slug: 'config-reference', label: 'Configuration' }] }],
      },
    ]);
    expect(guide.pages['config-reference']).toMatchObject({
      title: 'Configuration reference',
      section: 'Reference',
      chapter: 'Host',
      webUrl: `${SITE_URL}docs/config-reference`,
    });
  });

  it('rewrites links: pages stay in the app, unlisted pages and other files go to the repository', () => {
    const files = {
      'guide/intro.md':
        '# Intro\n\n[a](../config-reference.md#deployment) [b](#intro) [c](../plans/x.md) [d](../../config.toml) [e](https://x.org)\n\n## Intro\n',
      'config-reference.md': CONFIG,
      'plans/x.md': '# X\n',
    };
    const { guide } = compileGuide({ ...MANIFEST, unlisted: ['plans/'] }, source(files, ['config.toml']));
    const para = guide.pages['guide/intro']?.blocks[0];
    const links = para?.type === 'paragraph' ? para.children.filter((c) => c.type === 'link') : [];
    expect(links.map((l) => [l.href, l.external])).toEqual([
      ['/docs/config-reference#deployment', false],
      ['/docs/guide/intro#intro', false],
      [`${REPO_URL}/blob/main/docs/plans/x.md`, true],
      [`${REPO_URL}/blob/main/config.toml`, true],
      ['https://x.org', true],
    ]);
  });

  it('splits search sections at level-2 and level-3 headings, leaving diagram sources out', () => {
    const { search } = compile({
      'guide/intro.md':
        '# Intro\n\nLead.\n\n## Part\n\nBody **bold**.\n\n```mermaid\nflowchart LR\n  a --> b\n```\n',
      'config-reference.md': CONFIG,
    });
    const intro = search.filter((s) => s.slug === 'guide/intro');
    expect(intro.map((s) => [s.id, s.heading, s.text, s.section, s.chapter])).toEqual([
      [null, 'Intro', 'Lead.', 'Guide', 'Start'],
      ['part', 'Part', 'Body bold.', 'Guide', 'Start'],
    ]);
  });

  it('collects images as placeholders for the bundler', () => {
    const { guide, images } = compile(
      { 'guide/intro.md': '# Intro\n\n![Topology](img/topology.svg)\n', 'config-reference.md': CONFIG },
      MANIFEST,
      ['docs/guide/img/topology.svg'],
    );
    expect(images).toEqual(['docs/guide/img/topology.svg']);
    expect(guide.pages['guide/intro']?.blocks[0]).toMatchObject({ type: 'image', src: imagePlaceholder(0) });
  });

  it('reports every broken link, heading and image at once, each with its file', () => {
    expect(
      problems({
        'guide/intro.md': [
          '# Intro',
          '',
          '[a](../config-reference.md#nowhere) [b](missing.md) [c](../../nope.go) [d](../../../etc/passwd) [e](#gone)',
          '',
          '![x](https://x.org/x.png)',
          '',
          '![y](y.svg)',
          '',
        ].join('\n'),
        'config-reference.md': CONFIG,
      }),
    ).toEqual([
      'docs/guide/intro.md: link "missing.md" goes to a page that does not exist',
      'docs/guide/intro.md: link "../../nope.go" goes to a file that does not exist',
      'docs/guide/intro.md: link "../../../etc/passwd" leaves the repository',
      'docs/guide/intro.md: image "https://x.org/x.png" must be a file in the repository, so the docs work offline',
      'docs/guide/intro.md: image "y.svg" does not exist',
      'docs/guide/intro.md: link "../config-reference.md#nowhere" goes to a heading that does not exist',
      'docs/guide/intro.md: link "#gone" goes to a heading that does not exist',
    ]);
  });

  it('reports a page missing from the manifest, unless unlisted', () => {
    const files = {
      'guide/intro.md': '# Intro\n',
      'config-reference.md': CONFIG,
      'notes.md': '# N\n',
      'plans/a.md': '# A\n',
    };
    expect(problems(files)).toEqual([
      'docs/notes.md: not in docs/docs.json; list it, or add it to "unlisted"',
      'docs/plans/a.md: not in docs/docs.json; list it, or add it to "unlisted"',
    ]);
    expect(problems(files, { ...MANIFEST, unlisted: ['notes.md', 'plans/'] })).toEqual([]);
  });

  it('reports manifest entries that are missing, repeated or not Markdown', () => {
    const manifest: DocsManifest = {
      sections: [{ title: 'S', chapters: [{ title: 'C', pages: ['a.md', 'a.md', 'b.md', 'c.txt'] }] }],
    };
    expect(problems({ 'a.md': '# A\n' }, manifest)).toEqual([
      'docs/docs.json: "a.md" is listed twice',
      'docs/docs.json: "c.txt" is not a Markdown file',
      'docs/docs.json: "b.md" does not exist',
      'docs/docs.json: "c.txt" does not exist',
    ]);
  });

  it('reports Markdown outside the subset and a missing title', () => {
    expect(
      problems({ 'guide/intro.md': 'Just text.\n', 'config-reference.md': '# C\n\n<b>x</b>\n' }),
    ).toEqual([
      'docs/guide/intro.md: the page needs a level-1 heading on its first line',
      'docs/config-reference.md: line 3: raw HTML is not supported',
    ]);
  });

  it('returns the problems instead of throwing when lenient, leaving out what does not parse', () => {
    const files = {
      'guide/intro.md': '# Intro\n\n[b](missing.md)\n',
      'config-reference.md': '# C\n\n<b>x</b>\n',
    };
    const result = compileGuide(MANIFEST, source(files), { lenient: true });
    expect(result.problems).toHaveLength(2);
    expect(Object.keys(result.guide.pages)).toEqual(['guide/intro']);
    expect(result.guide.sections[1]?.chapters[0]?.pages).toEqual([]);
  });
});
