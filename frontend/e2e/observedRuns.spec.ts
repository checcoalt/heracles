import { expect, test } from '@playwright/test';
import { open } from './pages';

test('Observed runs lists what the backend reports and opens a run', async ({ page }) => {
  await open(page, '/observed-runs');
  await expect(page.getByText('20261215T101500Z', { exact: true })).toBeVisible();
  await expect(page.getByText('20261215T120000Z', { exact: true })).toBeVisible();
  await page.goto('/observed-runs/swat-stage1/20261215T101500Z');
  // The scenario shows by name: the page joins the run with the scenario list.
  await expect(page.locator('h1')).toContainText('SWaT Stage 1');
  // The actor comes from the run's files: the wire does not name it.
  await expect(page.getByRole('tab', { name: /Model calls/ })).toBeVisible();
});
