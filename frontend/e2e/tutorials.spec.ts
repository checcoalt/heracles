import { expect, test } from '@playwright/test';
import { open } from './pages';

test('Tutorials lists the catalog and opens a chapter with its diagram', async ({ page }) => {
  await open(page, '/tutorials');
  await expect(page.getByText('Getting Started').first()).toBeVisible();
  await open(page, '/tutorials/tour');
  await expect(page.locator('h1')).toContainText('A Tour of Heracles');
  await expect(page.getByRole('heading', { name: 'Goal' })).toBeVisible();
  // The diagram comes from the backend with the chapter, not from the bundle.
  await expect(page.getByRole('button', { name: /Expand: Diagram of process, control/ })).toBeVisible();
});
