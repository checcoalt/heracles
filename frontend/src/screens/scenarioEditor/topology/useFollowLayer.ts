import { useLayoutEffect, type RefObject } from 'react';
import { useViewMoves } from '../canvas/viewportStore';

/** The area a layer stays in: the canvas around its anchor, or the window. */
type Bounds = Pick<DOMRect, 'left' | 'top' | 'right' | 'bottom'>;

/**
 * Shows a layer in the top layer, over every pane, and keeps it on its anchor. The anchor moves with
 * the view and with its node, and each of those moves renders the caller: the layer is placed again
 * after every one, and hidden while its anchor is out of the canvas.
 */
export function useFollowLayer(
  layer: RefObject<HTMLElement | null>,
  anchor: RefObject<HTMLElement | null>,
  place: (layer: HTMLElement, anchor: DOMRect, bounds: Bounds) => void,
): void {
  useLayoutEffect(() => {
    const l = layer.current;
    l?.showPopover();
    return () => {
      l?.hidePopover();
    };
  }, [layer]);

  useViewMoves();
  useLayoutEffect(() => {
    const l = layer.current;
    const a = anchor.current?.getBoundingClientRect();
    if (!l || !a) return;
    const bounds = anchor.current?.closest('.sc-canvas')?.getBoundingClientRect() ?? {
      left: 0,
      top: 0,
      right: innerWidth,
      bottom: innerHeight,
    };
    const out =
      a.right < bounds.left || a.left > bounds.right || a.bottom < bounds.top || a.top > bounds.bottom;
    l.style.setProperty('visibility', out ? 'hidden' : 'visible');
    if (!out) place(l, a, bounds);
  });
}
