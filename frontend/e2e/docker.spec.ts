import { expect, test } from '@playwright/test';
import { standInBackend } from './backend';
import { open } from './pages';

test('Docker lists what the backend reports', async ({ page }) => {
  await open(page, '/docker');
  await expect(page.getByText('heracles-swat-plc-1', { exact: true })).toBeVisible();
  await expect(page.getByText('postgres-dev', { exact: true })).toBeVisible();
  // The container Heracles labelled shows its scenario by name, from the scenario list.
  await expect(page.getByText('SWaT Stage 1').first()).toBeVisible();
});

test('Docker tells a daemon that does not answer from a backend that is down', async ({ page }) => {
  await standInBackend(page, {
    'ControlService/ListDockerResources': {
      status: 503,
      error: {
        code: 'unavailable',
        message: 'permission denied while connecting to the Docker daemon socket.',
        // DependencyUnavailable { dependency: DEPENDENCY_DOCKER }, as protobuf bytes in base64.
        details: [{ type: 'heracles.v1.DependencyUnavailable', value: 'CAE' }],
      },
    },
  });
  await page.goto('/docker');
  await expect(page.getByText('Docker is not reachable')).toBeVisible();
  await expect(page.getByText(/permission denied while connecting/)).toBeVisible();
});

test('removing a container of a paused scenario warns that the scenario is live', async ({ page }) => {
  await open(page, '/docker');
  // A paused scenario's containers are frozen, not gone: removing one breaks it as it would a running one.
  // The click scrolls the row into view, and a menu closes on a page scroll: under load that
  // scroll event lands after the menu opened, so open it again until it stays.
  const remove = page.getByRole('menuitem', { name: /^Remove/ });
  await expect(async () => {
    await page.getByRole('button', { name: 'Actions for heracles-dam-plc-2' }).click();
    await expect(remove).toBeVisible({ timeout: 1000 });
  }).toPass();
  await remove.click();
  await expect(page.getByRole('dialog').getByText('Dam testbed is running.')).toBeVisible();
});
