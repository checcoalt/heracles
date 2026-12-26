import { useLayoutEffect, useRef, type RefObject } from 'react';

/**
 * Marks the element as cut while its text runs past its box, so its end fades out; with `tip`, the
 * full text becomes its tooltip while it is cut.
 */
export function useClampMark<T extends HTMLElement>(text: unknown, tip?: string): RefObject<T | null> {
  const ref = useRef<T>(null);
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const mark = () => {
      const cut = el.scrollHeight > el.clientHeight + 1 || el.scrollWidth > el.clientWidth + 1;
      el.classList.toggle('is-clamped', cut);
      if (tip === undefined) return;
      if (cut) el.dataset.tip = tip;
      else delete el.dataset.tip;
    };
    const observer = new ResizeObserver(mark);
    observer.observe(el);
    mark();
    return () => {
      observer.disconnect();
    };
  }, [text, tip]);
  return ref;
}
