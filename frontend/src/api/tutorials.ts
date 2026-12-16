import type {
  ChapterContent,
  TemplateRequirement,
  TutorialSectionMeta,
  TutorialTemplate,
} from '../screens/tutorials/types';
import { managementClient, tutorialClient } from './client';
import { call } from './errors';
import { Runtime, type Topology } from './generated/heracles/v1/topology_pb';
import type { ListTutorialsResponse } from './generated/heracles/v1/tutorial_pb';

/** The words a reader gets through in a minute, for the time a chapter takes. */
const WORDS_PER_MINUTE = 200;

/** The minutes a chapter's Markdown takes to read, at least one. */
export function readingMinutes(markdown: string): number {
  const words = markdown.split(/\s+/).filter(Boolean).length;
  return Math.max(1, Math.ceil(words / WORDS_PER_MINUTE));
}

/** The catalog as the pages list it: sections and chapters without their text. */
export function catalogFromWire(r: ListTutorialsResponse): TutorialSectionMeta[] {
  return r.sections.map((s) => ({
    id: s.id,
    title: s.title,
    description: s.description,
    chapters: s.chapters.map((c) => ({
      slug: c.slug,
      title: c.title,
      subtitle: c.subtitle,
      topics: c.topics,
      minutes: readingMinutes(c.markdown),
    })),
  }));
}

/**
 * What a host needs to run a template, read from its topology: a radio on any interface, a CAN
 * bus, and the runtimes that need more than Docker (vm, hardware, OpenPLC, a model proxy for actors).
 */
export function requirementsOf(t: Topology | undefined): TemplateRequirement[] {
  if (!t) return [];
  const has = (runtime: Runtime) => t.nodes.some((n) => n.runtime === runtime);
  const found: [TemplateRequirement, boolean][] = [
    ['wireless', t.nodes.some((n) => n.interfaces.some((i) => i.radio !== undefined))],
    ['can', t.buses.length > 0],
    ['vms', has(Runtime.VM)],
    ['hardware', has(Runtime.HARDWARE) || t.nodes.some((n) => n.hardware !== undefined)],
    ['openplc', has(Runtime.OPENPLC)],
    ['model-proxy', has(Runtime.PROXY) || t.nodes.some((n) => n.actor)],
  ];
  return found.filter(([, needed]) => needed).map(([name]) => name);
}

// The catalog carries every chapter's text, so one read serves the list and every chapter opened
// after it. A read that fails is forgotten, so the next page asks again.
let catalog: Promise<ListTutorialsResponse> | undefined;

/** The catalog, read once per page load. */
function readCatalog(): Promise<ListTutorialsResponse> {
  catalog ??= call(() => tutorialClient.listTutorials({})).catch((e: unknown) => {
    catalog = undefined;
    throw e;
  });
  return catalog;
}

/** The calls of the Tutorials pages, as their props name them. */
export const tutorialsApi = {
  /** Lists the sections and their chapters. */
  load: async (): Promise<TutorialSectionMeta[]> => catalogFromWire(await readCatalog()),
  /**
   * One chapter's Markdown and the diagrams it cites, as SVG text by the name the Markdown uses.
   * The page sanitizes each drawing before it shows it.
   */
  loadChapter: (sectionId: string, slug: string): Promise<ChapterContent> =>
    call(async () => {
      const section = (await readCatalog()).sections.find((s) => s.id === sectionId);
      const chapter = section?.chapters.find((c) => c.slug === slug);
      if (!chapter) throw new Error(`The chapter ${slug} is not in the tutorials.`);
      const { images } = await tutorialClient.getChapterImages({ slug });
      const decoder = new TextDecoder();
      return {
        markdown: chapter.markdown,
        images: Object.fromEntries(images.map((i) => [i.name, decoder.decode(i.content)])),
      };
    }),
  /** What a Try it card shows of a template. */
  loadTemplate: (id: string): Promise<TutorialTemplate> =>
    call(async () => {
      const t = await tutorialClient.getTemplate({ templateId: id });
      return {
        id,
        name: t.name,
        description: t.description,
        icon: t.icon,
        nodes: t.topology?.nodes.length ?? 0,
        requirements: requirementsOf(t.topology),
      };
    }),
  /** Creates a scenario as a copy of a template, under its own id and name. */
  create: (s: { id: string; name: string; templateId: string }): Promise<void> =>
    call(async () => {
      await managementClient.createScenario({ scenarioId: s.id, name: s.name, template: s.templateId });
    }),
};
