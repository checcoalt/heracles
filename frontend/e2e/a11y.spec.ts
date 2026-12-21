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

test('open dialogs and validation error states have no axe violations', async ({ page }) => {
  await open(page, '/scenarios/swat-stage1', 'dark');
  // Open NodeConfigDialog on a deployed node and check its Interfaces + link conditioning inspection.
  await page.locator('[data-node="plc-1"] .sc-topo-node__body').dblclick();
  const dialog = page.locator('dialog[open]');
  await expect(dialog).toBeVisible();
  expect(await violations(page)).toEqual([]);
  await dialog.getByRole('tab', { name: /^Interfaces/ }).click();
  expect(await violations(page)).toEqual([]);
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);

  // Open Keyboard shortcuts dialog via ?.
  await page.keyboard.press('?');
  await expect(page.getByRole('dialog', { name: 'Keyboard shortcuts' })).toBeVisible();
  expect(await violations(page)).toEqual([]);
  await page.keyboard.press('Escape');

  // Validation error summary on My nodes new type form.
  await open(page, '/my-nodes/new', 'light');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.locator('.sc-mn-summary')).toBeVisible();
  expect(await violations(page)).toEqual([]);
});
