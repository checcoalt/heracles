import { recordParts, type LogLine } from '../../../components';

/** One match: the line, the searchable part of it, and where in that part. */
export interface Match {
  line: number;
  part: number;
  start: number;
  end: number;
}

/** Where `query` occurs in `text`, without overlaps; nothing for an empty query. */
export function findIn(text: string, query: string, matchCase: boolean): { start: number; end: number }[] {
  if (query === '') return [];
  const hay = matchCase ? text : text.toLowerCase();
  const needle = matchCase ? query : query.toLowerCase();
  const found: { start: number; end: number }[] = [];
  let at = hay.indexOf(needle);
  while (at !== -1) {
    found.push({ start: at, end: at + needle.length });
    at = hay.indexOf(needle, at + needle.length);
  }
  return found;
}

/**
 * The parts of a structured line the search looks in, as LogView writes them: the component in
 * brackets, the message, then each attribute with its leading space, quoted where the console
 * quotes. Time and level are not searched: the level filter is for those.
 */
export function searchParts(line: LogLine): string[] {
  const p = recordParts(line);
  return [...(p.component ? [p.component] : []), p.message, ...p.attrs];
}

/** Every match of `query` in lines given as their searchable parts, in reading order. */
export function findMatches(
  lines: readonly (readonly string[])[],
  query: string,
  matchCase: boolean,
): Match[] {
  return lines.flatMap((parts, line) =>
    parts.flatMap((text, part) => findIn(text, query, matchCase).map((m) => ({ line, part, ...m }))),
  );
}

/** The next current match after `current` in `direction`, wrapping around; 0 with no match. */
export function stepMatch(current: number, total: number, direction: 1 | -1): number {
  if (total === 0) return 0;
  return (current + direction + total) % total;
}

/** "3 of 4", or "No matches". */
export function matchLabel(current: number, total: number): string {
  return total === 0 ? 'No matches' : `${String(Math.min(current, total - 1) + 1)} of ${String(total)}`;
}
