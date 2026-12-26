import AxeBuilder from '@axe-core/playwright';
import type { Page } from '@playwright/test';
import { standInBackend } from './backend';

/** Every page of the app that has a stable address on the sample data. */
export const PAGES = [
  '/scenarios',
  '/my-nodes',
  '/my-nodes/dvwa',
  '/vm-images',
  '/docker',
  '/observed-runs',
  '/observed-runs/swat-stage1/20261215T101500Z',
  '/diagnostics',
  '/tutorials',
  '/tutorials/tour',
  '/docs',
  '/settings',
  '/scenarios/swat-stage1',
] as const;

export const EDITOR = '/scenarios/swat-stage1';

export type Theme = 'dark' | 'light' | 'high-contrast';
export const THEMES: readonly Theme[] = ['dark', 'light', 'high-contrast'];

/** Opens a page in a theme, over the stand-in backend, and waits until its h1 is there. */
export async function open(page: Page, path: string, theme: Theme = 'dark'): Promise<void> {
  await standInBackend(page);
  await page.addInitScript((t) => {
    localStorage.setItem('heracles.theme', t);
  }, theme);
  await page.goto(path);
  await page.locator('h1').first().waitFor({ state: 'attached' });
  await page.evaluate(() => document.fonts.ready);
}

/** The WCAG 2.2 A and AA violations on the page, one line each. */
export async function violations(page: Page): Promise<string[]> {
  const result = await new AxeBuilder({ page })
    .withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa'])
    .analyze();
  return result.violations.map(
    (v) => `${v.id} (${String(v.nodes.length)}): ${v.nodes[0]?.target.join(' ') ?? ''}`,
  );
}

/** How far the document scrolls sideways, in px; 0 when it does not. */
export function sidewaysScroll(page: Page): Promise<number> {
  return page.evaluate(() => {
    const de = document.documentElement;
    return Math.max(0, de.scrollWidth - de.clientWidth);
  });
}

/** The toast with `text`, on screen; the page also announces it in a hidden live region. */
export function toast(page: Page, text: string) {
  return page.locator('.hs-toast__text', { hasText: text });
}
