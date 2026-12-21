import { inlineText } from './parse';
import type { ProseInline } from './types';

/**
 * How a Markdown table column is sized:
 * - `compact`: short values (identifiers, keys, tags) that stay on one line and shrink to fit.
 * - `medium`: moderate wrapping values (short lists, paths, defaults) with a sensible floor.
 * - `prose`: longer explanatory text with a generous minimum width for comfortable reading.
 * - `auto`: natural sizing when every column in the table is already short.
 */
export type ColumnRole = 'compact' | 'medium' | 'prose' | 'auto';

export interface ColumnSpec {
  role: ColumnRole;
  /** CSS percentage width for `<col>`, or undefined to let the browser absorb remaining space. */
  width?: string;
}

/** Upper bound (in characters) for a column to shrink-to-fit on one line. */
const COMPACT_MAX_CHARS = 28;
/** Cap on a column's representative length so one very long column cannot starve its siblings. */
const WEIGHT_CAP = 160;

/** Longest unbreakable token in `text` under `overflow-wrap: break-word` (spaces, `-` and `/` wrap). */
function longestUnbreakable(text: string): number {
  let best = 0;
  for (const word of text.split(/\s+/)) {
    for (const part of word.split(/(?<=[-/])/)) {
      if (part.length > best) best = part.length;
    }
  }
  return best;
}

/**
 * Computes roles and `<col>` width hints for a Markdown table from its AST cells.
 *
 * Short identifier columns shrink tightly to their single-line width so they never steal room from
 * descriptions and never collapse below their longest token; when two or more columns wrap, each
 * gets a proportional share based on its 75th-percentile length so a single outlier row cannot
 * hijack the table.
 */
export function tableColumns(
  head: readonly ProseInline[][],
  rows: readonly (readonly ProseInline[][])[],
): ColumnSpec[] {
  const stats = head.map((cell, c) => {
    const headText = inlineText(cell).trim();
    const headLen = headText.length;
    let maxLen = headLen;
    let maxTok = longestUnbreakable(headText);
    const nonEmpty: number[] = [];
    for (const row of rows) {
      const text = inlineText(row[c] ?? []).trim();
      const len = text.length;
      if (len > 0) nonEmpty.push(len);
      if (len > maxLen) maxLen = len;
      const tok = longestUnbreakable(text);
      if (tok > maxTok) maxTok = tok;
    }
    nonEmpty.sort((a, b) => a - b);
    // For 3+ rows, stay strictly below the max so a single outlier row cannot set the 75th percentile.
    const p75Idx = nonEmpty.length <= 2 ? nonEmpty.length - 1 : Math.floor(0.75 * (nonEmpty.length - 1));
    const p75 = nonEmpty[p75Idx] ?? 0;
    return { headLen, maxLen, maxTok, p75 };
  });

  const hasWrapping = stats.some((s) => s.maxLen > COMPACT_MAX_CHARS);
  if (!hasWrapping) return stats.map(() => ({ role: 'auto' }));

  const roles: ColumnRole[] = stats.map((s) => {
    if (s.maxLen <= COMPACT_MAX_CHARS) return 'compact';
    if (s.p75 >= 40 || (s.maxLen >= 80 && s.p75 >= 25)) return 'prose';
    return 'medium';
  });

  const compactCount = roles.filter((r) => r === 'compact').length;
  const wrapIndices = roles.flatMap((r, i) => (r === 'compact' ? [] : [i]));

  if (wrapIndices.length <= 1) {
    return roles.map((role) => (role === 'compact' ? { role, width: '1%' } : { role }));
  }

  // Distribute the remaining width across wrapping columns by a robust representative length.
  const weights = wrapIndices.map((i) => {
    const s = stats[i];
    if (!s) return 1;
    const rep = Math.max(s.headLen, s.maxTok, s.p75 + 0.25 * (s.maxLen - s.p75));
    return Math.min(Math.max(rep, 1), WEIGHT_CAP);
  });
  const totalWeight = weights.reduce((a, b) => a + b, 0);
  const available = Math.max(100 - compactCount, wrapIndices.length);

  // Largest-remainder apportionment above a 1% floor per wrapping column so shares sum to exactly available.
  const extra = available - wrapIndices.length;
  const parts = wrapIndices.map((colIdx, k) => {
    const weight = weights[k] ?? 1;
    const exact = totalWeight > 0 ? (extra * weight) / totalWeight : 0;
    const base = Math.floor(exact);
    return { colIdx, k, weight, base, rem: exact - base };
  });
  let left = extra - parts.reduce((sum, p) => sum + p.base, 0);
  const order = [...parts].sort((a, b) => b.rem - a.rem || b.weight - a.weight || a.k - b.k);
  const widths = new Map<number, string>();
  for (const p of order) {
    const bonus = left > 0 ? 1 : 0;
    if (left > 0) left -= 1;
    widths.set(p.colIdx, `${String(1 + p.base + bonus)}%`);
  }

  return roles.map((role, i) => {
    const width = role === 'compact' ? '1%' : widths.get(i);
    return width ? { role, width } : { role };
  });
}
