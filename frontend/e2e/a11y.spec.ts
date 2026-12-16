import { expect, test } from '@playwright/test';
import { open, PAGES, THEMES, violations } from './pages';

for (const path of PAGES) {
  for (const theme of THEMES) {
    test(`${path} has no axe violations in the ${theme} theme`, async ({ page }) => {
      await open(page, path, theme);
      expect(await violations(page)).toEqual([]);
    });
  }
}

for (const path of PAGES) {
  test(`${path} has one h1, a title of its own and no skipped heading level`, async ({ page }) => {
    await open(page, path);
    const levels = await page
      // Only what a reader meets: a closed popover keeps its title out of the outline.
      .locator(':is(h1,h2,h3,h4,h5,h6):visible, h1.hs-visually-hidden')
      .evaluateAll((hs) => hs.map((h) => Number(h.tagName[1])));
    expect(levels.filter((l) => l === 1)).toHaveLength(1);
    expect(levels.filter((l, i) => i > 0 && l > (levels[i - 1] ?? l) + 1)).toEqual([]);
    expect(await page.title()).not.toBe('Heracles');
  });
}

test('the document has an icon, a description and both color schemes', async ({ page, request }) => {
  await open(page, '/scenarios');
  const icon = await page.locator('link[rel="icon"]').getAttribute('href');
  expect((await request.get(icon ?? '/missing')).ok()).toBe(true);
  expect(await page.locator('meta[name="description"]').getAttribute('content')).toMatch(/Heracles/);
  expect(await page.locator('meta[name="color-scheme"]').getAttribute('content')).toBe('dark light');
});
