import { count } from '../../../format/plural';
import type { CanvasModel } from '../canvas/useCanvas';

/** "12 nodes, 15 links and 6 drawings", leaving out what is not there. */
export function contentWords(m: CanvasModel): string {
  const parts = [
    [m.nodes.length, 'node'],
    [m.links.length, 'link'],
    [m.drawings.length, 'drawing'],
  ] as const;
  const words = parts.filter(([n]) => n > 0).map(([n, w]) => count(n, w));
  if (words.length <= 1) return words[0] ?? 'nothing';
  return `${words.slice(0, -1).join(', ')} and ${words[words.length - 1] ?? ''}`;
}

/** "00:42", "12:05"; minutes widen past 99. */
export function clock(seconds: number): string {
  const s = Math.max(0, Math.floor(seconds));
  return `${String(Math.floor(s / 60)).padStart(2, '0')}:${String(s % 60).padStart(2, '0')}`;
}
