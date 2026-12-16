import { expect, test } from '@playwright/test';
import { open } from './pages';

test('VM images lists what the backend reports, with the problem of an image that cannot be used', async ({
  page,
}) => {
  await open(page, '/vm-images');
  await expect(page.getByText('debian12.qcow2', { exact: true })).toBeVisible();
  await expect(page.getByText('windows.vmdk', { exact: true })).toBeVisible();
  await expect(page.getByText(/is not a format QEMU boots here/).first()).toBeVisible();
});
