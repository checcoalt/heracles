import { expect, test, type Page } from '@playwright/test';
import { standInBackend } from './backend';

// The Files panel of a stopped scenario on the stand-in backend. It passes once the editor screen
// renders the panel through useScenarioFiles.

/** The files the stand-in lists, at revision r1. */
const LISTING = {
  entries: [
    { path: 'plc', isDir: true },
    { path: 'plc/plant.py', sizeBytes: '12' },
    { path: 'historian.sql', sizeBytes: '20' },
  ],
  revision: 'r1',
};

/** Opens the modbus lab's editor with the Files panel showing. */
async function openFiles(page: Page): Promise<void> {
  await page.goto('/scenarios/modbus-lab');
  await page.getByRole('button', { name: 'Scenario files' }).click();
  await expect(page.getByRole('tree', { name: 'Files in src/files' })).toBeVisible();
}

test('The Files panel lists what the backend reports and saves an edit at the revision read', async ({
  page,
}) => {
  const puts: { path?: string; content?: string; expectedRevision?: string }[] = [];
  await standInBackend(page, {
    'ManagementService/ListScenarioFiles': LISTING,
    'ManagementService/GetScenarioFile': { content: 'LEVEL = 1\n', revision: 'r1' },
    'ManagementService/PutScenarioFile': {
      fromBody: (body) => {
        puts.push(body as (typeof puts)[number]);
        return { revision: 'r2' };
      },
    },
  });
  await openFiles(page);
  await page.getByRole('treeitem', { name: 'plc' }).click();
  await page.getByRole('treeitem', { name: /^plant\.py/ }).dblclick();
  const editor = page.getByRole('textbox', { name: 'plc/plant.py' });
  await expect(editor).toHaveValue('LEVEL = 1\n');
  await editor.press('End');
  await editor.pressSequentially('# tuned');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText('Saved plc/plant.py')).toBeVisible();
  expect(puts).toHaveLength(1);
  expect(puts[0]?.path).toBe('files/plc/plant.py');
  expect(puts[0]?.expectedRevision).toBe('r1');
  expect(puts[0]?.content).toContain('# tuned');
});

test('The Files panel says when the text cannot be read, inside the editor', async ({ page }) => {
  await standInBackend(page, {
    'ManagementService/ListScenarioFiles': LISTING,
    'ManagementService/GetScenarioFile': {
      status: 404,
      error: { code: 'not_found', message: 'scenario file "files/historian.sql" not found' },
    },
  });
  await openFiles(page);
  await page.getByRole('treeitem', { name: /^historian\.sql/ }).dblclick();
  await expect(page.getByText('Could not load historian.sql.')).toBeVisible();
  await expect(page.getByText('scenario file "files/historian.sql" not found')).toBeVisible();
});

test('The Files panel deletes an unused file at the revision read and lists again', async ({ page }) => {
  const deletes: { path?: string; expectedRevision?: string }[] = [];
  let listed = LISTING;
  await standInBackend(page, {
    'ManagementService/ListScenarioFiles': { fromBody: () => listed },
    'ManagementService/DeleteScenarioFile': {
      fromBody: (body) => {
        deletes.push(body as (typeof deletes)[number]);
        listed = {
          ...LISTING,
          entries: LISTING.entries.filter((e) => e.path !== 'historian.sql'),
          revision: 'r2',
        };
        return { revision: 'r2' };
      },
    },
  });
  await openFiles(page);
  await page.getByRole('treeitem', { name: /^historian\.sql/ }).focus();
  await page.keyboard.press('Delete');
  await expect(page.getByRole('treeitem', { name: /^historian\.sql/ })).toHaveCount(0);
  expect(deletes).toEqual([expect.objectContaining({ path: 'historian.sql', expectedRevision: 'r1' })]);
});

test('The Files panel says why the listing failed and lists again on Retry', async ({ page }) => {
  let fail = true;
  await standInBackend(page, {
    'ManagementService/ListScenarioFiles': {
      fromBody: () =>
        fail ? { status: 500, error: { code: 'internal', message: 'the scenario store is busy' } } : LISTING,
    },
  });
  await page.goto('/scenarios/modbus-lab');
  await page.getByRole('button', { name: 'Scenario files' }).click();
  await expect(page.getByText("Could not load the scenario's files.")).toBeVisible();
  await expect(page.getByText('the scenario store is busy')).toBeVisible();
  fail = false;
  await page.locator('#sc-ed-panel').getByRole('button', { name: 'Retry' }).click();
  await expect(page.getByRole('treeitem', { name: /^historian\.sql/ })).toBeVisible();
});
