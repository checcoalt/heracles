import { expect, test } from '@playwright/test';
import { backendDown, standInBackend } from './backend';
import { open, violations } from './pages';

test('Diagnostics shows what the backend reports and re-runs one check', async ({ page }) => {
  await open(page, '/diagnostics');
  await expect(page.getByText('1 problem blocks every deploy').last()).toBeVisible();
  await expect(page.getByText('mac80211_hwsim is not loaded.')).toBeVisible();
  await expect(page.getByText(/of 4 cores/)).toBeVisible();
  await page.getByRole('button', { name: 'Re-run Wireless stack' }).click();
  await expect(page.getByText('Wireless stack: passed')).toBeAttached();
});

test('Diagnostics says the backend is not reachable, offers Retry and recovers', async ({ page }) => {
  await backendDown(page);
  await page.goto('/diagnostics');
  await expect(page.getByText('Could not load the host checks')).toBeVisible();
  expect(await violations(page)).toEqual([]);
  await page.unroute('**/heracles.v1.*/*');
  await standInBackend(page);
  await page.getByRole('button', { name: 'Retry' }).click();
  await expect(page.getByText('1 problem blocks every deploy').last()).toBeVisible();
});

test('Diagnostics shows the reason when the backend refuses a re-run', async ({ page }) => {
  await standInBackend(page, {
    'DiagnosticsService/RunCheck': {
      status: 404,
      error: { code: 'not_found', message: 'no check "wireless_stack"' },
    },
  });
  await page.goto('/diagnostics');
  await page.getByRole('button', { name: 'Re-run Wireless stack' }).click();
  await expect(page.getByText(/no check "wireless_stack"/).first()).toBeVisible();
});
