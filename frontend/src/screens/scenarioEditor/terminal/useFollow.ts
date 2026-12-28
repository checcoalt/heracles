import { useEffect, useRef, type RefObject } from 'react';
import { atEnd } from '../../../hooks/atEnd';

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
    text,
    visible,
  }: {
    selector?: string;
    follow: boolean;
    onFollow: (follow: boolean) => void;
    /** The lines shown: when they change, a following log moves to its end. */
    lines: unknown;
    /** The size of their text: when it changes, a following log stays at its end. */
    text: number;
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
      const ended = atEnd(el);
      if (ended !== latest.current.follow) latest.current.onFollow(ended);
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
  }, [root, selector, follow, lines, text, visible]);
}
