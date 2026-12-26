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

test('VM images says who uses an image, and calls none unused while a scenario cannot be read', async ({
  page,
}) => {
  await open(page, '/vm-images');
  await expect(
    page.getByRole('button', { name: '1 scenario' }).filter({ visible: true }).first(),
  ).toBeVisible();
  await expect(page.locator('.sc-vm-unused').filter({ visible: true }).first()).toBeVisible();
  // The check on KVM is the diagnostics' own.
  await expect(page.getByText('vm nodes may not start with KVM.')).toBeVisible();

  await page.route('**/heracles.v1.ManagementService/ListVMImageUsers', (route) =>
    route.fulfill({
      json: {
        users: [
          { kind: 'VM_IMAGE_USER_KIND_SCENARIO', id: 'modbus-lab', loadError: 'parse scenario: line 4' },
        ],
      },
    }),
  );
  await page.getByRole('button', { name: 'Refresh' }).click();
  await expect(page.getByText('1 scenario could not be read.')).toBeVisible();
  await expect(page.getByText('Use not known').filter({ visible: true }).first()).toBeVisible();
});
