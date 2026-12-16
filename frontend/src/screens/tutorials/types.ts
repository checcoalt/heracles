/** A chapter as the catalog lists it, before its Markdown is loaded. */
interface TutorialChapterMeta {
  /** The route segment: /tutorials/<slug>. */
  slug: string;
  title: string;
  subtitle: string;
  topics: readonly string[];
  /** Minutes to read it, from its word count; unknown until the Markdown is loaded. */
  minutes?: number;
}

/** A section of the catalog: its chapters in reading order. */
export interface TutorialSectionMeta {
  id: string;
  title: string;
  description: string;
  chapters: readonly TutorialChapterMeta[];
}

/** A chapter with its place in the catalog, as the pages use it. */
export interface CatalogChapter extends TutorialChapterMeta {
  sectionId: string;
  sectionTitle: string;
  /** 1-based position inside the section. */
  number: number;
  /** How many chapters the section has. */
  ofTotal: number;
  /** The chapter before and after in reading order, across sections. */
  prev?: TutorialChapterMeta | undefined;
  next?: TutorialChapterMeta | undefined;
}

/** A chapter's content, loaded on demand. */
export interface ChapterContent {
  markdown: string;
  /** Pre-rendered SVG diagrams, keyed by the file name the Markdown references. */
  images: Readonly<Record<string, string>>;
}

/** What a host may need beyond the core profile to run a template. */
export type TemplateRequirement = 'wireless' | 'can' | 'vms' | 'hardware' | 'openplc' | 'model-proxy';

/** A scenario template a chapter's "Try it yourself" creates from. */
export interface TutorialTemplate {
  id: string;
  name: string;
  description: string;
  icon: string;
  /** How many nodes the scenario has. */
  nodes: number;
  requirements: readonly TemplateRequirement[];
}

/** What a reader did with a chapter, kept in the browser. */
export interface ChapterProgress {
  /** When the chapter was last opened (ms since the epoch). */
  opened?: number;
  /** When it was marked as done. */
  done?: number;
}

/** A chapter's reading state, as the paths show it. */
export type ReadingState = 'done' | 'current' | 'pending';
