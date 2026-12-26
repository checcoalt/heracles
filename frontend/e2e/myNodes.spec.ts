import { expect, test } from '@playwright/test';
import { standInBackend } from './backend';
import { toast } from './pages';

test('My nodes lists the custom types only, and saves an edit at the revision it read', async ({ page }) => {
  let sent: { id?: string; expectedRevision?: string; node?: { ui?: { description?: string } } } = {};
  await standInBackend(page, {});
  await page.route('**/heracles.v1.ManagementService/UpdateNodeType', async (route) => {
    sent = route.request().postDataJSON() as typeof sent;
    await route.fulfill({ json: { revision: 'r2' } });
  });
  await page.goto('/my-nodes');
  await expect(page.getByRole('link', { name: 'DVWA' })).toBeVisible();
  // Kali is a built-in type: it is not the user's to edit.
  await expect(page.getByText('Kali')).toHaveCount(0);

  await page.getByRole('link', { name: 'DVWA' }).click();
  const description = page.getByRole('textbox', { name: 'Description' });
  await expect(description).toHaveValue('A vulnerable web app.');
  await description.fill('Damn Vulnerable Web Application.');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(toast(page, 'Saved DVWA.')).toBeVisible();
  expect(sent.id).toBe('dvwa');
  expect(sent.expectedRevision).toBe('r1');
  expect(sent.node?.ui?.description).toBe('Damn Vulnerable Web Application.');
});

test('My nodes asks which copy wins when the type changed on disk', async ({ page }) => {
  await standInBackend(page, {
    'ManagementService/UpdateNodeType': {
      status: 409,
      error: { code: 'aborted', message: 'node type dvwa changed since it was read' },
    },
  });
  await page.goto('/my-nodes/dvwa');
  await page.getByRole('textbox', { name: 'Description' }).fill('Changed here.');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText(/changed/i).first()).toBeVisible();
  await expect(page.getByText('Saved DVWA.')).toHaveCount(0);
});

test('My nodes shows the file of a type as it is on disk', async ({ page }) => {
  await standInBackend(page, {});
  await page.goto('/my-nodes/dvwa');
  await page.getByRole('button', { name: 'View YAML' }).click();
  const drawer = page.getByRole('dialog', { name: 'dvwa.yaml' });
  await expect(drawer.getByText('# Written by hand')).toBeVisible();
  await expect(drawer.getByText('/home/op/.heracles/nodes/custom/dvwa.yaml')).toBeVisible();
});
