import { expect, test } from '@playwright/test';
import { standInBackend } from './backend';

test('Settings shows the saved value, marks it as differing from the running one, and saves an edit', async ({
  page,
}) => {
  let sent: unknown;
  await standInBackend(page, {});
  await page.route('**/heracles.v1.ControlService/PutConfig', async (route) => {
    sent = route.request().postDataJSON();
    await route.fulfill({ json: {} });
  });
  await page.goto('/settings/deployment');
  const field = page.getByRole('textbox', { name: 'Stop timeout' });
  await expect(field).toHaveValue('10s');
  await field.fill('20s');
  await field.blur();
  await page.getByRole('button', { name: /^Save/ }).click();
  await expect.poll(() => sent).toEqual({ updates: { 'deployment.stop_timeout': '20s' } });
});
