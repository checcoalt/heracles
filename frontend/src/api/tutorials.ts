import type {
  ChapterContent,
  TemplateRequirement,
  TutorialSectionMeta,
  TutorialTemplate,
} from '../screens/tutorials/types';
import { managementClient, tutorialClient } from './client';
import { call } from './errors';
import type { Topology } from './generated/heracles/v1/topology_pb';
import type { ListTutorialsResponse } from './generated/heracles/v1/tutorial_pb';

/** The catalog as the pages list it. */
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
      minutes: c.minutes,
    })),
  }));
}

/**
 * What a host needs to run a template, read from its topology: a radio on any interface, a CAN
 * bus, and the runtimes that need more than Docker (vm, hardware, OpenPLC, a model proxy for actors).
 */
export function requirementsOf(t: Topology | undefined): TemplateRequirement[] {
  if (!t) return [];
  const has = (runtime: string) => t.nodes.some((n) => n.runtime === runtime);
  const found: [TemplateRequirement, boolean][] = [
    ['wireless', t.nodes.some((n) => n.interfaces.some((i) => i.radio !== undefined))],
    ['can', t.buses.length > 0],
    ['vms', has('vm')],
    ['hardware', has('hardware') || t.nodes.some((n) => n.hardware !== undefined)],
    ['openplc', has('openplc')],
    ['model-proxy', has('proxy') || t.nodes.some((n) => n.actor)],
  ];
  return found.filter(([, needed]) => needed).map(([name]) => name);
}

/** The calls of the Tutorials pages, as their props name them. */
export const tutorialsApi = {
  /** Lists the sections and their chapters. */
  load: (): Promise<TutorialSectionMeta[]> =>
    call(async () => catalogFromWire(await tutorialClient.listTutorials({}))),
  /**
   * One chapter's Markdown and the diagrams it cites, as SVG text by the name the Markdown uses.
   * The page sanitizes each drawing before it shows it.
   */
  loadChapter: (slug: string): Promise<ChapterContent> =>
    call(async () => {
      const { markdown, images } = await tutorialClient.getChapter({ slug });
      const decoder = new TextDecoder();
      return {
        markdown,
        images: Object.fromEntries(Object.entries(images).map(([name, svg]) => [name, decoder.decode(svg)])),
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
