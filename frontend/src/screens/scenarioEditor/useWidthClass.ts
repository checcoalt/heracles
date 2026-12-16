import { useLayoutEffect, useState, type RefObject } from 'react';
import { widthClassFor } from './editorRun';
import type { WidthClass } from './types';

/**
 * The width class of the element in `ref`, kept in step with its size. Before the first
 * measurement, and where nothing is laid out (tests), it is large.
 */
export function useWidthClass(ref: RefObject<HTMLElement | null>): WidthClass {
  const [cls, setCls] = useState<WidthClass>('large');
  useLayoutEffect(() => {
    const el = ref.current;
    if (!el) return;
    const measure = () => {
      const width = el.getBoundingClientRect().width;
      if (width === 0) return;
      const emPx = Number.parseFloat(getComputedStyle(el).fontSize) || 16;
      setCls(widthClassFor(width, emPx));
    };
    measure();
    const observer = new ResizeObserver(measure);
    observer.observe(el);
    return () => {
      observer.disconnect();
    };
  }, [ref]);
  return cls;
}
