import { useCallback, useRef } from 'react';

/** What opened a dialog: the focused element, or the trigger of the menu it sits in. */
function opener(): HTMLElement | null {
  const a = document.activeElement;
  if (!(a instanceof HTMLElement)) return null;
  // A menu item vanishes with its menu, so the menu's trigger stands in for it.
  const menu = a.closest<HTMLElement>('[role="menu"]');
  return menu?.id ? document.querySelector<HTMLElement>(`[aria-controls="${CSS.escape(menu.id)}"]`) : a;
}

/**
 * Focus for a dialog the page mounts and unmounts itself, which the native dialog cannot return:
 * `remember` before opening, `restore` after closing. When the opener left with its row, focus
 * goes to `fallback` (the list), so it never falls to the top of the page.
 */
export function useReturnFocus(fallback: () => HTMLElement | null | undefined) {
  const from = useRef<HTMLElement | null>(null);
  const remember = useCallback(() => {
    from.current = opener();
  }, []);
  const restore = useCallback(() => {
    window.requestAnimationFrame(() => {
      const t = from.current;
      (t?.isConnected ? t : fallback())?.focus();
    });
    // The fallback is looked up when focus returns, so a new function each render is fine.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return { remember, restore };
}
