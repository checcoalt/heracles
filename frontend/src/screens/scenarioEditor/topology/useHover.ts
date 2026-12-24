import { useEffect, useLayoutEffect, useRef, useState, type PointerEvent } from 'react';
import { useViewMoves } from '../canvas/viewportStore';

interface HoverOptions<T> {
  /** Whether an element of the page belongs to the hovered thing, its open layers included. */
  owns: (el: Element, value: T) => boolean;
  /** Ms the pointer rests before it counts as over. */
  delay?: number;
  /** Ms the hover outlives the pointer, so it can cross a gap to a layer. */
  grace?: number;
}

/**
 * What the pointer is over, on a canvas whose content moves under it. The browser reports leaving
 * only when the pointer itself moves, so after each render and each move of the view the hovered
 * thing is looked up again under the pointer: a pan, a zoom or an undo ends the hover at once. What arrives under a still
 * pointer waits for its next move, so nothing opens while the view runs past.
 */
export function useHover<T>({ owns, delay = 0, grace = 0 }: HoverOptions<T>) {
  const [value, setValue] = useState<T>();
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  const point = useRef<readonly [number, number]>(undefined);
  useEffect(
    () => () => {
      clearTimeout(timer.current);
    },
    [],
  );

  const set = (next: T | undefined, wait = 0) => {
    clearTimeout(timer.current);
    if (wait === 0) setValue(next);
    else
      timer.current = setTimeout(() => {
        setValue(next);
      }, wait);
  };
  const track = (e: PointerEvent) => {
    point.current = [e.clientX, e.clientY];
  };

  useViewMoves(value !== undefined);
  useLayoutEffect(() => {
    if (value === undefined || !point.current) return;
    const el = document.elementFromPoint(...point.current);
    if (!el || owns(el, value)) return;
    point.current = undefined;
    set(undefined);
  });

  return {
    value,
    /** Sets the hover at once, without the pointer: focus opens, Escape closes. */
    set,
    /** The pointer handlers of the element that stands for `over`. */
    on: (over: T) => ({
      onPointerEnter: (e: PointerEvent) => {
        track(e);
        set(over, delay);
      },
      onPointerMove: track,
      onPointerLeave: () => {
        set(undefined, grace);
      },
    }),
  };
}
