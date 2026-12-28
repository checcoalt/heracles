import { expect, test } from '@playwright/test';
import { open, PAGES, sidewaysScroll } from './pages';

for (const path of PAGES) {
  test(`${path} does not scroll sideways at 320 px`, async ({ page }) => {
    await page.setViewportSize({ width: 320, height: 640 });
    await open(page, path);
    // The layout settles over a few frames after a resize: wait for it rather than measure once.
    await expect.poll(() => sidewaysScroll(page), { timeout: 3000 }).toBe(0);
  });

  test(`${path} does not scroll sideways at 600 px`, async ({ page }) => {
    await page.setViewportSize({ width: 600, height: 800 });
    await open(page, path);
    // The layout settles over a few frames after a resize: wait for it rather than measure once.
    await expect.poll(() => sidewaysScroll(page), { timeout: 3000 }).toBe(0);
  });

  test(`${path} does not scroll sideways with text at 200%`, async ({ page }) => {
    await open(page, path);
    await page.addStyleTag({ content: 'html { font-size: 200% !important; }' });
    // The layout settles over a few frames after a resize: wait for it rather than measure once.
    await expect.poll(() => sidewaysScroll(page), { timeout: 3000 }).toBe(0);
  });
}

test('a narrow window reaches the other pages through the Menu button', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 640 });
  await open(page, '/scenarios');
  await page.getByRole('button', { name: 'Menu' }).click();
  await page.getByRole('link', { name: 'Settings' }).click();
  await expect(page).toHaveURL(/\/settings/);
});
