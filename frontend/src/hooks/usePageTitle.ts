import { useEffect } from 'react';

const APP_NAME = 'Heracles';

/** The browser tab's title: the parts from the most specific one, then the app's name. */
export function pageTitle(...parts: readonly string[]): string {
  return [...parts.filter(Boolean), APP_NAME].join(' - ');
}

/**
 * Sets the tab's title while the page shows; the next page sets its own, so nothing is restored.
 * Without parts it leaves the title alone, for a header that is not the page's own.
 */
export function usePageTitle(...parts: readonly string[]): void {
  const title = parts.length > 0 ? pageTitle(...parts) : undefined;
  useEffect(() => {
    if (title !== undefined) document.title = title;
  }, [title]);
}
