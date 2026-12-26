import { useEffect, useLayoutEffect, type RefObject } from 'react';

/** The gap between a trigger and its layer, from the spacing token. */
function gap(el: HTMLElement): number {
  const raw = getComputedStyle(el).getPropertyValue('--space-1').trim();
  const n = Number.parseFloat(raw);
  if (Number.isNaN(n)) return 4;
  // rem follows the root font size, so the gap grows with text zoom.
  return raw.endsWith('rem') ? n * Number.parseFloat(getComputedStyle(document.documentElement).fontSize) : n;
}

/** Places the layer under its trigger, flipping above when there is no room, kept inside the window. */
export function placeLayer(trigger: HTMLElement, layer: HTMLElement): void {
  layer.style.maxHeight = '';
  const t = trigger.getBoundingClientRect();
  const g = gap(layer);
  const below = innerHeight - t.bottom - 2 * g;
  const above = t.top - 2 * g;
  const natural = layer.getBoundingClientRect().height;
  // Below when it fits; otherwise the side with more room, scrolling inside if still too tall.
  const down = natural <= below || below >= above;
  const room = down ? below : above;
  if (natural > room) layer.style.maxHeight = `${String(Math.floor(room))}px`;
  const l = layer.getBoundingClientRect();
  const top = down ? t.bottom + g : t.top - g - l.height;
  let left = t.left;
  if (left + l.width > innerWidth - g) left = Math.max(g, t.right - l.width);
  layer.style.top = `${String(Math.round(top))}px`;
  layer.style.left = `${String(Math.round(left))}px`;
}

/**
 * A layer (menu, popover, listbox) opened from a trigger. It lives in the top layer as a manual
 * popover, so no scrolling container clips it. While open it follows its trigger, and a click
 * outside, Esc or scrolling what holds the trigger closes it. Esc returns focus to the trigger.
 */
export function useAnchoredLayer(
  open: boolean,
  trigger: RefObject<HTMLElement | null>,
  layer: RefObject<HTMLElement | null>,
  onClose: (reason: 'escape' | 'outside' | 'scroll') => void,
): void {
  useLayoutEffect(() => {
    const t = trigger.current;
    const l = layer.current;
    if (!t || !l) return;
    if (open) {
      if (!l.matches(':popover-open')) l.showPopover();
      placeLayer(t, l);
    } else if (l.matches(':popover-open')) {
      l.hidePopover();
    }
  }, [open, trigger, layer]);

  useLayerDismiss(open, trigger, layer, onClose);
}

/**
 * Closes an open layer on a click outside it, Esc, a window resize, or scrolling what holds `anchor`,
 * the element it belongs to. Esc returns focus to the anchor. A click on a trigger is left to the
 * trigger, which toggles the layer; with `anchorCloses` a click there closes it too.
 */
export function useLayerDismiss(
  open: boolean,
  anchor: RefObject<HTMLElement | null>,
  layer: RefObject<HTMLElement | null>,
  onClose: (reason: 'escape' | 'outside' | 'scroll') => void,
  anchorCloses = false,
): void {
  useEffect(() => {
    if (!open) return;
    const holds = (el: HTMLElement | null, e: Event) => e.target instanceof Node && !!el?.contains(e.target);
    const onPointer = (e: PointerEvent) => {
      if (!holds(layer.current, e) && (anchorCloses || !holds(anchor.current, e))) onClose('outside');
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.preventDefault();
      onClose('escape');
      // The anchor may be a wrapper around the button.
      const a = anchor.current;
      const focusable = 'input, button, [href], [tabindex]';
      (a?.matches(focusable) ? a : a?.querySelector<HTMLElement>(focusable))?.focus();
    };
    const onScroll = (e: Event) => {
      // Only what holds the anchor moves it away from the layer; a log scrolling elsewhere does not.
      if (!(e.target instanceof Node) || e.target.contains(anchor.current)) onClose('scroll');
    };
    document.addEventListener('pointerdown', onPointer);
    document.addEventListener('keydown', onKey);
    window.addEventListener('scroll', onScroll, true);
    window.addEventListener('resize', onScroll);
    return () => {
      document.removeEventListener('pointerdown', onPointer);
      document.removeEventListener('keydown', onKey);
      window.removeEventListener('scroll', onScroll, true);
      window.removeEventListener('resize', onScroll);
    };
  }, [open, anchor, layer, onClose, anchorCloses]);
}
