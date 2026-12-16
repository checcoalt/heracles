import { useEffect, useRef, type RefObject } from 'react';

/** How close to the end, in px, still counts as at the end. */
const SLACK = 8;

/** Scrolls a log to its end. */
function scrollToEnd(el: HTMLElement): void {
  el.scrollTop = el.scrollHeight;
}

/**
 * Keeps a log at its end while `follow` is on, and reports scrolling: scrolling away from the end
 * turns Follow off, reaching it turns Follow back on. The scroller is `root` itself or, with
 * `selector`, the element inside it (LogView's lines).
 */
export function useFollow(
  root: RefObject<HTMLElement | null>,
  {
    selector,
    follow,
    onFollow,
    lines,
    visible,
  }: {
    selector?: string;
    follow: boolean;
    onFollow: (follow: boolean) => void;
    /** The lines shown: when they change, a following log moves to its end. */
    lines: unknown;
    /** Whether the panel shows: coming back into view, a following log moves to its end. */
    visible: boolean;
  },
): void {
  const latest = useRef({ follow, onFollow });
  useEffect(() => {
    latest.current = { follow, onFollow };
  });

  useEffect(() => {
    const host = root.current;
    const el = selector ? host?.querySelector<HTMLElement>(selector) : host;
    if (!el) return;
    const onScroll = () => {
      const atEnd = el.scrollHeight - el.scrollTop - el.clientHeight < SLACK;
      if (atEnd !== latest.current.follow) latest.current.onFollow(atEnd);
    };
    el.addEventListener('scroll', onScroll, { passive: true });
    return () => {
      el.removeEventListener('scroll', onScroll);
    };
  }, [root, selector]);

  useEffect(() => {
    const host = root.current;
    const el = selector ? host?.querySelector<HTMLElement>(selector) : host;
    if (el && follow) scrollToEnd(el);
  }, [root, selector, follow, lines, visible]);
}
