import { expect, test } from '@playwright/test';
import { backendDown, standInBackend } from './backend';
import { open, violations } from './pages';

test('Diagnostics shows what the backend reports and runs the checks again', async ({ page }) => {
  await open(page, '/diagnostics');
  await expect(page.getByText('1 problem blocks every deploy').last()).toBeVisible();
  await expect(page.getByText('mac80211_hwsim is not loaded.')).toBeVisible();
  await expect(page.getByText(/of 4 cores/)).toBeVisible();
  await standInBackend(page, {
    'DiagnosticsService/RunAll': {
      checks: [{ id: 'docker', label: 'Docker daemon', status: 'CHECK_STATUS_OK', detail: 'Docker 27.3.' }],
    },
  });
  await page.getByRole('button', { name: 'Re-run all' }).click();
  await expect(page.getByText('Ready to deploy').last()).toBeVisible();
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

test('Diagnostics shows the reason when the checks do not run again', async ({ page }) => {
  await open(page, '/diagnostics');
  await standInBackend(page, {
    'DiagnosticsService/RunAll': {
      status: 500,
      error: { code: 'internal', message: 'the checks crashed' },
    },
  });
  await page.getByRole('button', { name: 'Re-run all' }).click();
  await expect(page.getByText(/the checks crashed/).first()).toBeVisible();
});
