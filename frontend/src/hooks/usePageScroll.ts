import { useLayoutEffect, useRef } from 'react';
import { NavigationType, useLocation, useNavigationType } from 'react-router-dom';

/** How long a page gone back to may take to grow as long as it was. */
const RESTORE_MS = 5000;
/** What the user does to move the page: from then on it is theirs. */
const TAKES_OVER = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const;

/** Scrolls to `top` as soon as the page is long enough, unless the user moves first; returns the end of it. */
function scrollWhenLong(top: number, done: () => void): () => void {
  const stop = () => {
    observer.disconnect();
    window.clearTimeout(timer);
    for (const type of TAKES_OVER) window.removeEventListener(type, stop, true);
    done();
  };
  const observer = new ResizeObserver(() => {
    if (document.documentElement.scrollHeight - window.innerHeight < top) return;
    window.scrollTo(0, top);
    stop();
  });
  const timer = window.setTimeout(stop, RESTORE_MS);
  for (const type of TAKES_OVER) window.addEventListener(type, stop, true);
  observer.observe(document.body);
  return stop;
}

/**
 * Where each page starts: a page followed from another at its top, one the user goes back or forward
 * to where they left it. The moves inside a page, such as a filter or a link to a section, are the
 * browser's.
 */
export function usePageScroll(): void {
  const { key, pathname, hash } = useLocation();
  const type = useNavigationType();
  const left = useRef(new Map<string, number>());
  const shown = useRef(pathname);

  useLayoutEffect(() => {
    const positions = left.current;
    // Every plain link to a section has the key of the visit's first entry: the path tells them apart.
    const entry = `${key} ${pathname}`;
    const another = pathname !== shown.current;
    shown.current = pathname;
    if (another && type === NavigationType.Push) window.scrollTo(0, 0);
    const back = another && !hash && type === NavigationType.Pop ? (positions.get(entry) ?? 0) : 0;

    // While a page grows back to its length, the browser's own moves are not the user's.
    let restoring = back > 0;
    const save = () => {
      if (!restoring) positions.set(entry, window.scrollY);
    };
    const stop = restoring
      ? scrollWhenLong(back, () => {
          restoring = false;
        })
      : undefined;
    save();
    window.addEventListener('scroll', save, { passive: true });
    return () => {
      window.removeEventListener('scroll', save);
      stop?.();
    };
  }, [key, pathname, hash, type]);
}
