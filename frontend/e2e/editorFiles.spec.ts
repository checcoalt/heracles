import { expect, test, type Page } from '@playwright/test';
import { scenarioAt, standInBackend, TOPOLOGY } from './backend';
import { toast } from './pages';

// The Files panel of a stopped scenario on the stand-in backend. It passes once the editor screen
// renders the panel through useScenarioFiles.

/** The files the stand-in lists, at revision r1. */
const LISTING = {
  entries: [
    { path: 'files/plc', isDir: true },
    { path: 'files/plc/plant.py', sizeBytes: '12' },
    { path: 'files/historian.sql', sizeBytes: '20' },
  ],
  revision: 'r1',
  maxFileBytes: '1048576',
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
  const editor = page.getByRole('textbox', { name: 'files/plc/plant.py' });
  await expect(editor).toHaveValue('LEVEL = 1\n');
  await editor.press('End');
  await editor.pressSequentially('# tuned');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(toast(page, 'Saved files/plc/plant.py')).toBeVisible();
  expect(puts).toHaveLength(1);
  expect(puts[0]?.path).toBe('files/plc/plant.py');
  expect(puts[0]?.expectedRevision).toBe('r1');
  // JSON carries bytes in base64.
  expect(Buffer.from(puts[0]?.content ?? '', 'base64').toString()).toContain('# tuned');
});

test('The Files panel says when the text cannot be read, inside the editor', async ({ page }) => {
  await standInBackend(page, {
    'ManagementService/ListScenarioFiles': LISTING,
    'ManagementService/GetScenarioFile': {
      status: 404,
      error: { code: 'not_found', message: '"files/historian.sql": file not found' },
    },
  });
  await openFiles(page);
  await page.getByRole('treeitem', { name: /^historian\.sql/ }).dblclick();
  await expect(page.getByText('Could not load files/historian.sql.')).toBeVisible();
  await expect(page.getByText('"files/historian.sql": file not found')).toBeVisible();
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
          entries: LISTING.entries.filter((e) => e.path !== 'files/historian.sql'),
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
  expect(deletes).toEqual([expect.objectContaining({ path: 'files/historian.sql', expectedRevision: 'r1' })]);
});

test('The Files panel names the nodes of a used file, and asks before deleting it', async ({ page }) => {
  let deletes = 0;
  const used = JSON.parse(JSON.stringify(TOPOLOGY)) as { nodes: { name: string }[] };
  used.nodes = used.nodes.map((n) =>
    n.name === 'plc-1' ? { ...n, binds: ['files/historian.sql:/init.sql'] } : n,
  );
  await standInBackend(page, {
    'ManagementService/GetScenario': scenarioAt(used),
    'ManagementService/ListScenarioFiles': LISTING,
    'ManagementService/DeleteScenarioFile': {
      fromBody: () => {
        deletes += 1;
        return { revision: 'r2' };
      },
    },
  });
  await openFiles(page);
  await page.getByRole('treeitem', { name: /^historian\.sql, used by plc-1/ }).focus();
  await page.keyboard.press('Delete');
  const dialog = page.getByRole('dialog', { name: 'Delete historian.sql?' });
  await expect(dialog.getByText('plc-1 reads it as its read-only file.')).toBeVisible();
  expect(deletes).toBe(0);
  await dialog.getByRole('button', { name: 'Delete' }).click();
  await expect(toast(page, 'Deleted files/historian.sql')).toBeVisible();
  expect(deletes).toBe(1);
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
