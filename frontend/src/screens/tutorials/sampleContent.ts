import { SAMPLE_SCENARIOS } from '../../features/scenarios/sampleScenarios';
import { SAMPLE_SECTIONS, SAMPLE_TEMPLATES } from './sampleCatalog';
import type { ChapterContent, TutorialSectionMeta, TutorialTemplate } from './types';
import { pretend } from '../../api/pretend';

// The prototype reads the real chapters and their diagrams from tutorials/chapters, on demand,
// the way the API will send them: one chapter's Markdown with the SVG files it references.
const MARKDOWN = import.meta.glob<string>('../../../../tutorials/chapters/*/*.md', {
  query: '?raw',
  import: 'default',
});
const SVG = import.meta.glob<string>('../../../../tutorials/chapters/*/*.svg', {
  query: '?raw',
  import: 'default',
});

/** The glob key of a chapter file: ../../../../tutorials/chapters/<section>/<name>. */
function key(sectionId: string, name: string): string {
  return `../../../../tutorials/chapters/${sectionId}/${name}`;
}

/** Loads a chapter's Markdown and the diagrams it references; rejects for an unknown chapter. */
export async function loadSampleChapter(sectionId: string, slug: string): Promise<ChapterContent> {
  const md = MARKDOWN[key(sectionId, `${slug}.md`)];
  if (!md) throw new Error(`The chapter ${slug} is not in the tutorials folder.`);
  const markdown = await md();
  const images: Record<string, string> = {};
  for (const m of markdown.matchAll(/!\[[^\]]*\]\(([\w.-]+\.svg)\)/g)) {
    const file = m[1] ?? '';
    const svg = SVG[key(sectionId, file)];
    if (svg) images[file] = await svg();
  }
  return { markdown, images };
}

/** Looks up a template after a short wait, as the API would; rejects for an unknown id. */
export async function loadSampleTemplate(id: string): Promise<TutorialTemplate> {
  await pretend(400);
  const t = SAMPLE_TEMPLATES[id];
  if (!t) throw new Error(`The template ${id} is not in the tutorials folder.`);
  return t;
}

/**
 * Stand-in calls for stories, tests and demos of the tutorial pages: the sample catalog, the real
 * chapters of the repository, and a create that fails for the id "broken", to show a refusal.
 */
export function sampleTutorialCalls() {
  const catalog = async (): Promise<TutorialSectionMeta[]> => {
    await pretend(300);
    return [...SAMPLE_SECTIONS];
  };
  return {
    load: catalog,
    loadCatalog: catalog,
    loadChapter: loadSampleChapter,
    loadTemplate: loadSampleTemplate,
    create: async (s: { id: string }): Promise<void> => {
      await pretend();
      if (s.id === 'broken')
        throw new Error('The scenarios folder is not writable. Check its permissions, then try again.');
    },
    taken: new Set([...SAMPLE_SCENARIOS.map((s) => s.id), 'closing-the-loop']) as ReadonlySet<string>,
  };
}
