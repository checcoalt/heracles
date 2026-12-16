import type { ProseBlock, ProseHeading } from '../../src/components/Prose/types';

/** A page in docs/docs.json: its file under docs/, and the contents label when not its title. */
export interface ManifestPage {
  file: string;
  label?: string;
}

/**
 * docs/docs.json: every published Markdown file under docs/, in sections and chapters, in reading
 * order. A page is its file path, or `{ "file", "label" }` for a shorter contents label.
 */
export interface DocsManifest {
  sections: {
    title: string;
    chapters: { title: string; pages: (string | ManifestPage)[] }[];
  }[];
  /** Markdown files under docs/ that are not published: a file path, or a folder ending in "/". */
  unlisted?: string[];
}

/** What the contents and the search know about a page, without its text. */
export interface GuidePageMeta {
  /** The page's address under /docs: its file path without ".md", such as "modules/backend/api". */
  slug: string;
  title: string;
  /** The name in the contents: the manifest's label, or the title. */
  label: string;
  section: string;
  chapter: string;
  /** The same page on the public documentation site. */
  webUrl: string;
}

/** A page's text, loaded when the page opens. */
export interface GuidePageBody {
  blocks: ProseBlock[];
  headings: ProseHeading[];
}

/** One page of the documentation, compiled from its Markdown file. */
export type GuidePage = GuidePageMeta & GuidePageBody;

/** A chapter of the contents and its pages, in reading order. */
export interface GuideChapter {
  title: string;
  pages: { slug: string; label: string }[];
}

/** A part of the documentation: the guide, the reference, development. */
export interface GuideSection {
  title: string;
  chapters: GuideChapter[];
}

/** The compiled documentation: the contents and every page by slug. */
export interface Guide {
  sections: GuideSection[];
  pages: Record<string, GuidePage>;
}

/** The documentation as the app loads it first: the contents and what each page is, not its text. */
export interface GuideIndex {
  sections: GuideSection[];
  pages: Record<string, GuidePageMeta>;
}

/** One searchable part of a page: its introduction or one of its sections. */
export interface SearchSection {
  slug: string;
  pageTitle: string;
  section: string;
  chapter: string;
  /** The heading's id; null for the text before the first heading. */
  id: string | null;
  heading: string;
  text: string;
}
