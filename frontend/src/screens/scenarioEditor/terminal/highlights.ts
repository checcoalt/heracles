import { useEffect, useState, type RefObject } from 'react';
import { findIn } from './logSearch';

/** The CSS highlight names the terminal styles: every match, and the current one. */
const MATCH = 'sc-term-match';
const CURRENT = 'sc-term-current';

/** The ranges each mounted log contributes; the highlights are their union. */
const owners = new Map<symbol, { all: Range[]; current: Range | undefined }>();

/** Whether this browser has the CSS Custom Highlight API (jsdom and older browsers do not). */
function supported(): boolean {
  return typeof CSS !== 'undefined' && 'highlights' in CSS && typeof Highlight === 'function';
}

/** Rebuilds both highlights from every owner's ranges. */
function publish(): void {
  const all: Range[] = [];
  const current: Range[] = [];
  for (const o of owners.values()) {
    all.push(...o.all.filter((r) => r !== o.current));
    if (o.current) current.push(o.current);
  }
  CSS.highlights.set(MATCH, new Highlight(...all));
  CSS.highlights.set(CURRENT, new Highlight(...current));
}

/** The ranges of `query` in an element's text, across the text nodes it is split into. */
function rangesIn(el: Element, query: string, matchCase: boolean): Range[] {
  const found = findIn(el.textContent, query, matchCase);
  if (found.length === 0) return [];
  const nodes: { node: Text; from: number }[] = [];
  const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
  let offset = 0;
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const text = n as Text;
    nodes.push({ node: text, from: offset });
    offset += text.data.length;
  }
  /** The text node and offset of a position in the element's text. */
  const at = (pos: number, end: boolean) => {
    const hit =
      nodes.find((x) => (end ? pos <= x.from + x.node.data.length : pos < x.from + x.node.data.length)) ??
      nodes[nodes.length - 1];
    return hit ? { node: hit.node, offset: pos - hit.from } : undefined;
  };
  return found.flatMap(({ start, end }) => {
    const a = at(start, false);
    const b = at(end, true);
    if (!a || !b) return [];
    const r = document.createRange();
    r.setStart(a.node, a.offset);
    r.setEnd(b.node, b.offset);
    return [r];
  });
}

/**
 * Highlights the matches of a search inside LogView's lines, which this screen cannot render
 * itself: each searchable part (`selector`) of each line is searched in reading order, as
 * `searchParts` does, so the n-th range is the n-th match. The current match is scrolled into view
 * when it changes. Without the Custom Highlight API the counts still work and nothing is painted.
 */
export function useLogHighlights(
  root: RefObject<HTMLElement | null>,
  {
    query,
    matchCase,
    current,
    selector,
    version,
  }: {
    query: string;
    matchCase: boolean;
    current: number;
    selector: string;
    /** Changes whenever the lines shown change, so the ranges are rebuilt. */
    version: unknown;
  },
): void {
  const [key] = useState(() => Symbol('log'));
  useEffect(() => {
    const el = root.current;
    if (!el || !supported()) return;
    const all =
      query === '' ? [] : [...el.querySelectorAll(selector)].flatMap((p) => rangesIn(p, query, matchCase));
    owners.set(key, { all, current: all[Math.min(current, all.length - 1)] });
    publish();
    return () => {
      owners.delete(key);
      publish();
    };
  }, [key, root, query, matchCase, current, selector, version]);

  // Only a new search or a step to another match moves the view; new lines do not.
  useEffect(() => {
    owners.get(key)?.current?.startContainer.parentElement?.scrollIntoView({ block: 'nearest' });
  }, [key, query, matchCase, current]);
}
