import type {
  CatalogChapter,
  ChapterProgress,
  ReadingState,
  TemplateRequirement,
  TutorialSectionMeta,
} from './types';

/** Reading speed for the time estimate: technical prose with commands, slower than plain text. */
const WORDS_PER_MINUTE = 180;

/** The chapters of every section in reading order, each with its place and its neighbours. */
export function flattenCatalog(sections: readonly TutorialSectionMeta[]): CatalogChapter[] {
  const flat = sections.flatMap((s) =>
    s.chapters.map((c, i) => ({
      ...c,
      sectionId: s.id,
      sectionTitle: s.title,
      number: i + 1,
      ofTotal: s.chapters.length,
    })),
  );
  return flat.map((c, i) => ({ ...c, prev: flat[i - 1], next: flat[i + 1] }));
}

/** Minutes to read a chapter's Markdown, at least one; code and diagrams count as words. */
export function readingMinutes(markdown: string): number {
  const words = markdown.split(/\s+/).filter(Boolean).length;
  return Math.max(1, Math.round(words / WORDS_PER_MINUTE));
}

/** The template ids a chapter's ```heracles-scenario blocks name, in order. */
export function templateIds(markdown: string): string[] {
  const ids: string[] = [];
  for (const m of markdown.matchAll(/^```heracles-scenario\n([\s\S]*?)^```/gm)) {
    const id = /^template:\s*([a-z0-9-]+)\s*$/m.exec(m[1] ?? '')?.[1];
    if (id) ids.push(id);
  }
  return ids;
}

/** A chapter's reading state: done once marked, current once opened, pending before. */
export function readingState(p: ChapterProgress | undefined): ReadingState {
  if (p?.done !== undefined) return 'done';
  if (p?.opened !== undefined) return 'current';
  return 'pending';
}

/** The chapter to continue in a list: the latest opened and not done, else the first not done. */
export function nextChapter<T extends { slug: string }>(
  chapters: readonly T[],
  progress: Readonly<Record<string, ChapterProgress>>,
): T | undefined {
  let latest: T | undefined;
  let at = -1;
  for (const c of chapters) {
    const p = progress[c.slug];
    if (p?.opened !== undefined && p.done === undefined && p.opened > at) {
      latest = c;
      at = p.opened;
    }
  }
  return latest ?? chapters.find((c) => progress[c.slug]?.done === undefined);
}

/** How many of the chapters are done. */
export function countDone(
  chapters: readonly { slug: string }[],
  progress: Readonly<Record<string, ChapterProgress>>,
): number {
  return chapters.filter((c) => progress[c.slug]?.done !== undefined).length;
}

/** What each requirement asks of the host, in words. */
export const REQUIREMENT_LABELS: Readonly<Record<TemplateRequirement, string>> = {
  wireless: 'Wireless profile (mac80211_hwsim)',
  can: 'CAN profile (vcan)',
  vms: 'VM profile (KVM) and a disk image',
  hardware: 'Real hardware declared in config.toml',
  openplc: 'OpenPLC runtime image, pulled from GHCR',
  'model-proxy': 'Model proxy enabled, with a provider API key',
};

/**
 * The first free scenario name and id for a template: the template's own, then "-2", "-3" and
 * on, so trying a chapter twice never collides with the first copy.
 */
export function freeScenario(
  name: string,
  id: string,
  taken: ReadonlySet<string>,
): { name: string; id: string } {
  if (!taken.has(id)) return { name, id };
  for (let n = 2; ; n += 1) {
    const candidate = `${id}-${String(n)}`;
    if (!taken.has(candidate)) return { name: `${name} ${String(n)}`, id: candidate };
  }
}
