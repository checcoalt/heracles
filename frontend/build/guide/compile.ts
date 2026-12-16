import { inlineText, parseMarkdown } from '../../src/components/Prose/parse';
import type { ProseBlock } from '../../src/components/Prose/types';
import type {
  DocsManifest,
  Guide,
  GuideIndex,
  GuidePage,
  GuidePageBody,
  GuideSection,
  SearchSection,
} from './types';

/** Where the public documentation site and the repository live. */
export const SITE_URL = 'https://checcoalt.github.io/heracles/';
export const REPO_URL = 'https://github.com/checcoalt/heracles';
/** The manifest's path under docs/. */
export const MANIFEST_FILE = 'docs.json';

/** What the compiler reads: Markdown under docs/, and whether a repository path exists. */
export interface DocsSource {
  /** A file under docs/, by its path relative to docs/. */
  read: (docFile: string) => string;
  /** Whether a file or folder exists, by its path relative to the repository root. */
  exists: (repoPath: string) => boolean;
  /** Every Markdown file under docs/, relative to docs/. */
  markdownFiles: () => string[];
}

/** The compiled documentation, its search sections, and the images its pages show, in placeholder order. */
export interface CompiledGuide {
  guide: Guide;
  search: SearchSection[];
  /** Image files relative to the repository root; page blocks name them as imagePlaceholder(i). */
  images: string[];
  /** Every Markdown file the guide reads, relative to docs/. */
  files: string[];
  /** What is wrong, one line per problem; always empty unless compiled with `lenient`. */
  problems: string[];
}

export interface CompileOptions {
  /** Returns the problems instead of throwing, and leaves out the pages that do not parse. */
  lenient?: boolean;
}

const SCHEME = /^[a-z][a-z0-9+.-]*:/i;

/** The string an image's src holds until the bundler gives it a URL. */
export const imagePlaceholder = (i: number) => `__HERACLES_GUIDE_IMAGE_${String(i)}__`;

/** Everything wrong with the documentation, one line per problem, each naming its file. */
export class DocsCheckError extends Error {
  readonly problems: readonly string[];
  constructor(problems: readonly string[]) {
    super(
      `the documentation has ${String(problems.length)} problem(s):\n${problems.map((p) => `  ${p}`).join('\n')}`,
    );
    this.name = 'DocsCheckError';
    this.problems = problems;
  }
}

/** Joins and normalizes a POSIX path; ".." above the start stays in front. */
export function joinPath(...parts: string[]): string {
  const out: string[] = [];
  for (const seg of parts.join('/').split('/')) {
    if (seg === '' || seg === '.') continue;
    if (seg === '..' && out.length > 0 && out[out.length - 1] !== '..') out.pop();
    else out.push(seg);
  }
  return out.join('/');
}

const dirOf = (file: string) => (file.includes('/') ? file.slice(0, file.lastIndexOf('/')) : '');

/** A page's address under /docs: "modules/backend/api.md" gives "modules/backend/api". */
export const slugOf = (docFile: string) => docFile.replace(/\.md$/, '');

/** Whether a docs/ file is listed as unpublished: by its path, or by a folder ending in "/". */
const isUnlisted = (file: string, unlisted: readonly string[]) =>
  unlisted.some((u) => (u.endsWith('/') ? file.startsWith(u) : file === u));

/** The plain text of blocks, for the search index. */
function blocksText(blocks: readonly ProseBlock[]): string {
  return blocks
    .map((b): string => {
      switch (b.type) {
        case 'heading':
        case 'paragraph':
          return inlineText(b.children);
        case 'list':
          return b.items.map(blocksText).join(' ');
        case 'code':
          // Diagram sources are markup, not text a reader searches for.
          return b.lang === 'mermaid' ? '' : b.value;
        case 'callout':
          return `${b.title} ${blocksText(b.children)}`;
        case 'table':
          return [...b.head, ...b.rows.flat()].map(inlineText).join(' ');
        case 'quote':
          return blocksText(b.children);
        case 'image':
          return b.alt;
        case 'rule':
          return '';
      }
    })
    .filter((t) => t !== '')
    .join(' ')
    .replace(/\s+/g, ' ')
    .trim();
}

/** Splits a page at its level-2 and level-3 headings; level 4 stays in its parent section. */
function sectionsOf(page: GuidePage): SearchSection[] {
  const out: SearchSection[] = [];
  const base = { slug: page.slug, pageTitle: page.title, section: page.section, chapter: page.chapter };
  let current: { id: string | null; heading: string; blocks: ProseBlock[] } = {
    id: null,
    heading: page.title,
    blocks: [],
  };
  const flush = () => {
    const text = blocksText(current.blocks);
    if (text !== '' || current.id !== null)
      out.push({ ...base, id: current.id, heading: current.heading, text });
  };
  for (const b of page.blocks) {
    if (b.type === 'heading' && b.depth <= 3) {
      flush();
      current = { id: b.id, heading: inlineText(b.children), blocks: [] };
    } else {
      current.blocks.push(b);
    }
  }
  flush();
  return out;
}

/** A link to a heading of another page (or the same one), checked once every page is parsed. */
interface AnchorLink {
  from: string;
  href: string;
  slug: string;
  id: string;
}

/**
 * Compiles the documentation: parses every page of the manifest, rewrites its links (to another
 * page, or to a file of the repository) and builds the search sections. Throws DocsCheckError with
 * every problem (unless `lenient`): Markdown outside the subset, a link to a missing page, heading
 * or file, and a Markdown file under docs/ that the manifest neither lists nor marks unlisted.
 */
export function compileGuide(
  manifest: DocsManifest,
  source: DocsSource,
  options: CompileOptions = {},
): CompiledGuide {
  const problems: string[] = [];
  const unlisted = manifest.unlisted ?? [];
  const entries = manifest.sections.flatMap((s) =>
    s.chapters.flatMap((c) =>
      c.pages.map((p) => {
        const page = typeof p === 'string' ? { file: p } : p;
        return { section: s.title, chapter: c.title, file: joinPath(page.file), label: page.label };
      }),
    ),
  );
  const listed = new Set<string>();
  for (const e of entries) {
    if (!e.file.endsWith('.md')) problems.push(`docs/${MANIFEST_FILE}: "${e.file}" is not a Markdown file`);
    else if (listed.has(e.file)) problems.push(`docs/${MANIFEST_FILE}: "${e.file}" is listed twice`);
    listed.add(e.file);
  }
  const markdown = source.markdownFiles();
  for (const file of markdown) {
    if (!listed.has(file) && !isUnlisted(file, unlisted))
      problems.push(`docs/${file}: not in docs/${MANIFEST_FILE}; list it, or add it to "unlisted"`);
  }

  const images: string[] = [];
  const anchors: AnchorLink[] = [];
  const pages = new Map<string, GuidePage>();
  for (const e of entries) {
    if (!markdown.includes(e.file)) {
      problems.push(`docs/${MANIFEST_FILE}: "${e.file}" does not exist`);
      continue;
    }
    const slug = slugOf(e.file);
    const dir = dirOf(e.file);
    const at = `docs/${e.file}`;
    const resolveLink = (href: string) => {
      if (SCHEME.test(href) || href.startsWith('//')) return { href, external: true };
      const hash = href.indexOf('#');
      const path = hash === -1 ? href : href.slice(0, hash);
      const id = hash === -1 ? '' : decodeURIComponent(href.slice(hash + 1));
      const frag = id === '' ? '' : `#${id}`;
      if (path === '') {
        anchors.push({ from: at, href, slug, id });
        return { href: `/docs/${slug}${frag}`, external: false };
      }
      const repoPath = joinPath('docs', dir, path);
      if (repoPath.startsWith('..')) {
        problems.push(`${at}: link "${href}" leaves the repository`);
        return { href, external: true };
      }
      const docFile = repoPath.startsWith('docs/') ? repoPath.slice('docs/'.length) : null;
      if (docFile?.endsWith('.md')) {
        if (listed.has(docFile)) {
          anchors.push({ from: at, href, slug: slugOf(docFile), id });
          return { href: `/docs/${slugOf(docFile)}${frag}`, external: false };
        }
        // An unlisted page is a file of the repository, not a page of the documentation.
        if (markdown.includes(docFile))
          return { href: `${REPO_URL}/blob/main/${repoPath}${frag}`, external: true };
        problems.push(`${at}: link "${href}" goes to a page that does not exist`);
        return { href, external: true };
      }
      if (!source.exists(repoPath)) problems.push(`${at}: link "${href}" goes to a file that does not exist`);
      return { href: `${REPO_URL}/blob/main/${repoPath}${frag}`, external: true };
    };
    const resolveImage = (src: string) => {
      const repoPath = joinPath('docs', dir, src);
      if (SCHEME.test(src))
        problems.push(`${at}: image "${src}" must be a file in the repository, so the docs work offline`);
      else if (!repoPath.startsWith('docs/')) problems.push(`${at}: image "${src}" must be under docs/`);
      else if (!source.exists(repoPath)) problems.push(`${at}: image "${src}" does not exist`);
      else {
        images.push(repoPath);
        return imagePlaceholder(images.length - 1);
      }
      return src;
    };
    let doc;
    try {
      doc = parseMarkdown(source.read(e.file), { resolveLink, resolveImage });
    } catch (err) {
      problems.push(`${at}: ${err instanceof Error ? err.message : String(err)}`);
      continue;
    }
    if (doc.title === '') problems.push(`${at}: the page needs a level-1 heading on its first line`);
    pages.set(slug, {
      slug,
      title: doc.title,
      label: e.label ?? doc.title,
      section: e.section,
      chapter: e.chapter,
      webUrl: `${SITE_URL}docs/${slug}`,
      blocks: doc.blocks,
      headings: doc.headings,
    });
  }

  for (const a of anchors) {
    const target = pages.get(a.slug);
    if (a.id !== '' && target && !target.headings.some((h) => h.id === a.id))
      problems.push(`${a.from}: link "${a.href}" goes to a heading that does not exist`);
  }
  if (problems.length > 0 && options.lenient !== true) throw new DocsCheckError(problems);

  const sections: GuideSection[] = manifest.sections.map((s) => ({
    title: s.title,
    chapters: s.chapters.map((c) => ({
      title: c.title,
      pages: c.pages
        .map((p) => pages.get(slugOf(joinPath(typeof p === 'string' ? p : p.file))))
        .filter((p): p is GuidePage => p !== undefined)
        .map((p) => ({ slug: p.slug, label: p.label })),
    })),
  }));
  const search = [...pages.values()].flatMap(sectionsOf);
  return {
    guide: { sections, pages: Object.fromEntries(pages) },
    search,
    images,
    files: [...listed],
    problems,
  };
}

/** Splits the documentation into what loads first (the contents and the page titles) and each page's text. */
export function splitGuide(guide: Guide): { index: GuideIndex; bodies: Record<string, GuidePageBody> } {
  const index: GuideIndex = { sections: guide.sections, pages: {} };
  const bodies: Record<string, GuidePageBody> = {};
  for (const { blocks, headings, ...meta } of Object.values(guide.pages)) {
    index.pages[meta.slug] = meta;
    bodies[meta.slug] = { blocks, headings };
  }
  return { index, bodies };
}
