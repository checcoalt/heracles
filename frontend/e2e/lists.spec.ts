import { expect, test } from '@playwright/test';
import { standInBackend, streamBody } from './backend';
import { open } from './pages';

test('the scenario filters survive opening a scenario and going back', async ({ page }) => {
  await open(page, '/scenarios');
  const search = page.getByRole('searchbox', { name: 'Search' });
  await search.fill('lab');
  await page.getByRole('link', { name: 'Modbus lab' }).click();
  await page.waitForURL('**/scenarios/modbus-lab');
  await page.goBack();
  await expect(search).toHaveValue('lab');
});

test('the scenario filters are in the address, so a reload or a shared link keeps them', async ({ page }) => {
  await open(page, '/scenarios');
  const search = page.getByRole('searchbox', { name: 'Search' });
  await search.fill('lab');
  await expect(page).toHaveURL(/[?&]q=lab/);
  await page.reload();
  await expect(search).toHaveValue('lab');
});

test('typing fast in the middle of a search keeps every letter in its place', async ({ page }) => {
  await open(page, '/scenarios');
  const search = page.getByRole('searchbox', { name: 'Search' });
  await search.fill('mosquitto');
  await search.press('Home');
  await search.pressSequentially('abc', { delay: 20 });
  await expect(search).toHaveValue('abcmosquitto');
  await expect(page).toHaveURL(/[?&]q=abcmosquitto/);
});

test('a search without matches says so and offers to clear it', async ({ page }) => {
  await open(page, '/scenarios');
  await page.getByRole('searchbox', { name: 'Search' }).fill('zzzzqq');
  await expect(page.getByText('No scenarios match these filters')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Clear filters' }).first()).toBeVisible();
});

test('Scenarios lists what the backend reports, with a failed deploy and its reason', async ({ page }) => {
  await open(page, '/scenarios');
  await expect(page.getByRole('link', { name: 'SWaT Stage 1' })).toBeVisible();
  await expect(page.getByText('Router r2 did not start.')).toBeVisible();
  await page.getByRole('combobox', { name: 'State' }).selectOption('failed');
  await expect(page.getByRole('link', { name: 'OSPF routing lab' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'SWaT Stage 1' })).toBeHidden();
});

test('Scenarios deletes a scenario at the revision the user confirmed', async ({ page }) => {
  let sent: { scenarioId?: string; expectedRevision?: string } = {};
  await standInBackend(page, {
    'VersionControlService/InspectRemoval': {
      revision: 'r9',
      linked: true,
      uncommitted: [{ path: 'src/topology.yaml' }],
    },
  });
  await page.route('**/heracles.v1.ManagementService/Delete', async (route) => {
    sent = route.request().postDataJSON() as typeof sent;
    await route.fulfill({ json: {} });
  });
  await page.goto('/scenarios');
  const row = page.getByRole('listitem').filter({ hasText: 'OSPF routing lab' });
  await row.getByRole('button', { name: /Actions/ }).click();
  await page.getByRole('menuitem', { name: 'Delete' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByText('1 file changed since the last commit.')).toBeVisible();
  await dialog.getByRole('textbox').fill('ospf-lab');
  await dialog.getByRole('button', { name: 'Delete scenario' }).click();
  await expect.poll(() => sent).toEqual({ scenarioId: 'ospf-lab', expectedRevision: 'r9' });
});

test('Scenarios shows the deploy log the backend kept, quoted as the console writes it', async ({ page }) => {
  await standInBackend(page);
  const log = [
    {
      time: '2026-12-16T10:00:00Z',
      level: 'EVENT_LEVEL_INFO',
      component: 'orchestration',
      message: 'deploy started',
      attrs: [{ key: 'nodes', value: '3' }],
    },
    {
      time: '2026-12-16T10:00:02Z',
      level: 'EVENT_LEVEL_ERROR',
      component: 'deployment',
      message: 'node failed',
      attrs: [{ key: 'out', value: '\x1b[2J' }],
    },
  ];
  await page.route('**/heracles.v1.ControlService/DownloadDeployLog', async (route) => {
    await route.fulfill({
      status: 200,
      contentType: 'application/connect+json',
      body: streamBody(log),
    });
  });
  await page.goto('/scenarios');
  const row = page.getByRole('listitem').filter({ hasText: 'OSPF routing lab' });
  await row.getByRole('button', { name: 'Show log' }).click();
  const view = page.getByRole('log', { name: /deploy\.log/ });
  await expect(view).toContainText('INFO  [orchestration] "deploy started" nodes=3');
  await expect(view).toContainText('ERROR [deployment] "node failed" out="\\x1b[2J"');
});
