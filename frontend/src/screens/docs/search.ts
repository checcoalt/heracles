import type { TextRun } from '../../components';
import type { SearchSection } from '../../../build/guide/types';

/** The fewest characters a query needs before search runs. */
export const MIN_QUERY = 2;

export interface SearchHit {
  section: SearchSection;
  heading: TextRun[];
  snippet: TextRun[];
  score: number;
}

/** The hits of one page, best first. */
export interface SearchGroup {
  slug: string;
  pageTitle: string;
  /** Where the page sits: its section and chapter. */
  section: string;
  chapter: string;
  hits: SearchHit[];
}

const SNIPPET_BEFORE = 60;
const SNIPPET_LENGTH = 180;

/** The words of a query, lower case; empty when it is shorter than MIN_QUERY. */
export function queryTerms(query: string): string[] {
  const q = query.trim().toLowerCase();
  if (q.length < MIN_QUERY) return [];
  return [...new Set(q.split(/\s+/))];
}

/** Splits text into runs, marking every occurrence of a term (case ignored). */
export function markTerms(text: string, terms: readonly string[]): TextRun[] {
  const lower = text.toLowerCase();
  const marked = new Array<boolean>(text.length).fill(false);
  for (const t of terms) {
    for (let i = lower.indexOf(t); i !== -1; i = lower.indexOf(t, i + t.length))
      marked.fill(true, i, i + t.length);
  }
  const out: TextRun[] = [];
  for (let i = 0; i < text.length; i += 1) {
    const mark = marked[i] === true;
    const last = out[out.length - 1];
    if (last?.mark === mark) last.text += text.charAt(i);
    else out.push({ text: text.charAt(i), mark });
  }
  return out;
}

/** About SNIPPET_LENGTH characters of text around the first match, cut at spaces. */
export function snippetOf(text: string, terms: readonly string[]): string {
  const lower = text.toLowerCase();
  const hits = terms.map((t) => lower.indexOf(t)).filter((i) => i !== -1);
  const first = hits.length > 0 ? Math.min(...hits) : 0;
  let start = Math.max(0, first - SNIPPET_BEFORE);
  if (start > 0) start = text.indexOf(' ', start) + 1 || start;
  let end = Math.min(text.length, start + SNIPPET_LENGTH);
  if (end < text.length) end = text.lastIndexOf(' ', end) > start ? text.lastIndexOf(' ', end) : end;
  return `${start > 0 ? '...' : ''}${text.slice(start, end)}${end < text.length ? '...' : ''}`;
}

/** How well a section matches; 0 when a term is missing from it. */
function score(s: SearchSection, terms: readonly string[]): number {
  const heading = s.heading.toLowerCase();
  const title = s.pageTitle.toLowerCase();
  const text = s.text.toLowerCase();
  let total = 0;
  for (const t of terms) {
    const inText = text.split(t).length - 1;
    if (!heading.includes(t) && !title.includes(t) && inText === 0) return 0;
    total += (heading.includes(t) ? 10 : 0) + (title.includes(t) ? 4 : 0) + Math.min(inText, 5);
  }
  return total;
}

/**
 * Searches the guide's sections for every word of the query, in headings, page titles and text.
 * Pages come in the order of their best hit, and each page's hits best first.
 */
export function searchGuide(sections: readonly SearchSection[], query: string): SearchGroup[] {
  const terms = queryTerms(query);
  if (terms.length === 0) return [];
  const groups = new Map<string, SearchGroup>();
  for (const section of sections) {
    const s = score(section, terms);
    if (s === 0) continue;
    const group = groups.get(section.slug) ?? {
      slug: section.slug,
      pageTitle: section.pageTitle,
      section: section.section,
      chapter: section.chapter,
      hits: [],
    };
    group.hits.push({
      section,
      heading: markTerms(section.heading, terms),
      snippet: markTerms(snippetOf(section.text, terms), terms),
      score: s,
    });
    groups.set(section.slug, group);
  }
  const best = (g: SearchGroup) => Math.max(...g.hits.map((h) => h.score));
  return [...groups.values()]
    .map((g) => ({ ...g, hits: [...g.hits].sort((a, b) => b.score - a.score) }))
    .sort((a, b) => best(b) - best(a));
}

/** The number of hits over all pages. */
export const hitCount = (groups: readonly SearchGroup[]) => groups.reduce((n, g) => n + g.hits.length, 0);
