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

test('A plant gets a new script from its own field: named, edited, saved, and picked', async ({ page }) => {
  const files = new Map<string, string>();
  let revision = 1;
  let topology: { nodes?: { name?: string; plant?: { script?: string } }[] } | undefined;
  const wrote = () => ({ revision: `r${String((revision += 1))}` });
  // As the library's plant is placed: a step, and a script the scenario does not have yet.
  const placed = JSON.parse(JSON.stringify(TOPOLOGY)) as { nodes: { name: string }[] };
  placed.nodes = placed.nodes.map((n) =>
    n.name === 'flow-3' ? { ...n, plant: { script: 'files/plant.py', step: '0.100s' } } : n,
  );
  await standInBackend(page, {
    'ManagementService/GetScenario': scenarioAt(placed),
    'ManagementService/ListScenarioFiles': {
      fromBody: () => ({
        ...LISTING,
        revision: `r${String(revision)}`,
        entries: [...LISTING.entries, ...[...files.keys()].map((path) => ({ path, sizeBytes: '9' }))],
      }),
    },
    'ManagementService/GetScenarioFile': {
      fromBody: (body) => ({
        content: files.get((body as { path: string }).path),
        revision: `r${String(revision)}`,
      }),
    },
    'ManagementService/PutScenarioFile': {
      fromBody: (body) => {
        const { path, content } = body as { path: string; content: string };
        files.set(path, Buffer.from(content, 'base64').toString());
        return wrote();
      },
    },
    'ManagementService/PutTopology': {
      fromBody: (body) => {
        topology = (body as { topology: typeof topology }).topology;
        return wrote();
      },
    },
  });
  await page.goto('/scenarios/modbus-lab');
  await page.locator('[data-node="flow-3"] .sc-topo-node__body').dblclick();
  const node = page.getByRole('dialog', { name: /^flow-3/ });
  await node.getByRole('tab', { name: 'Plant' }).click();
  await node.getByRole('button', { name: 'New script' }).click();
  const naming = page.getByRole('dialog', { name: 'New script' });
  await naming.getByRole('textbox', { name: 'Name' }).fill('tank.py');
  await naming.getByRole('button', { name: 'Create' }).click();
  // The editor opens on the example, over the node's dialog.
  const editor = page.getByRole('dialog', { name: 'files/tank.py' });
  const text = editor.getByRole('textbox', { name: 'files/tank.py' });
  await expect(text).toHaveValue(/def derivatives\(state, inputs\):/);
  await text.press('Control+End');
  await text.pressSequentially('# tuned');
  await editor.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(toast(page, 'Saved files/tank.py')).toBeVisible();
  expect(files.get('files/tank.py')).toContain('# tuned');
  await page.keyboard.press('Escape');
  await expect(editor).toBeHidden();
  await expect(node.getByRole('combobox', { name: 'Script' })).toHaveValue('files/tank.py');
  await node.getByRole('button', { name: 'Save', exact: true }).click();
  await expect
    .poll(() => topology?.nodes?.find((n) => n.name === 'flow-3')?.plant?.script)
    .toBe('files/tank.py');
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
