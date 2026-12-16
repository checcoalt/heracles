import { expect, test, type Page } from '@playwright/test';
import { EDITOR, open } from './pages';

/** The accessible name of the focused element. */
function focusedName(page: Page): Promise<string> {
  return page.evaluate(() => {
    const e = document.activeElement;
    return (e?.getAttribute('aria-label') ?? e?.textContent ?? '').trim();
  });
}

test('the first Tab shows the skip link, and it moves focus to the page', async ({ page }) => {
  await open(page, '/scenarios');
  await page.keyboard.press('Tab');
  await expect(page.getByRole('link', { name: 'Skip to content' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.locator('main')).toBeFocused();
});

test('Tab leaves the canvas and reaches the canvas bar and the terminal', async ({ page }) => {
  await open(page, EDITOR);
  const seen = new Set<string>();
  for (let i = 0; i < 150; i++) {
    await page.keyboard.press('Tab');
    seen.add(await focusedName(page));
  }
  expect([...seen]).toEqual(expect.arrayContaining(['Add node', 'Terminal']));
});

test('the canvas is one tab stop', async ({ page }) => {
  await open(page, EDITOR);
  // One full round of the page, counting the stops on the items of the canvas. The bar of a
  // selected drawing is that drawing's own toolbar, not another item.
  let items = 0;
  for (let i = 0; i < 200; i++) {
    await page.keyboard.press('Tab');
    const where = await page.evaluate(() => {
      const e = document.activeElement;
      if (e?.matches('.hs-shell__skip')) return 'start';
      return e?.closest('.sc-canvas__world') && !e.closest('.sc-draw-bar') ? 'item' : 'other';
    });
    if (where === 'start' && i > 0) break;
    if (where === 'item') items++;
  }
  expect(items).toBe(1);
});

test('a dialog takes focus, asks before dropping typed text, and gives focus back', async ({ page }) => {
  await open(page, '/scenarios');
  const opener = page.getByRole('button', { name: 'New scenario' });
  await opener.focus();
  await page.keyboard.press('Enter');
  const dialog = page.getByRole('dialog', { name: 'New scenario' });
  await expect(dialog.getByRole('textbox', { name: 'Name' })).toBeFocused();
  await page.keyboard.type('Pump room');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('button', { name: 'Keep editing' })).toBeVisible();
  await page.getByRole('button', { name: /discard/i }).click();
  await expect(dialog).toBeHidden();
  await expect(opener).toBeFocused();
});

test('inside the canvas Page Down goes through its items and Tab leaves it', async ({ page }) => {
  await open(page, EDITOR);
  await page.locator('.sc-canvas [tabindex="0"]').first().focus();
  const start = await focusedName(page);
  await page.keyboard.press('PageDown');
  expect(await focusedName(page)).not.toBe(start);
  await page.keyboard.press('Home');
  expect(await focusedName(page)).toBe(start);
  // A few Tabs at most (a selected drawing has its own bar) and focus is out of the canvas.
  let inside = true;
  for (let i = 0; i < 8 && inside; i++) {
    await page.keyboard.press('Tab');
    inside = await page.evaluate(() => document.activeElement?.closest('.sc-canvas__world') != null);
  }
  expect(inside).toBe(false);
});
