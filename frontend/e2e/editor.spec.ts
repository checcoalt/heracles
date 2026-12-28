import { expect, test } from '@playwright/test';
import { scenarioAt, standInBackend, streamBody, TOPOLOGY } from './backend';

// A stopped scenario: a deployed one opens with the canvas read-only.

test('The editor shows the canvas the backend sends and saves an edit at its revision', async ({ page }) => {
  const saves: { expectedRevision?: string; topology?: { nodes?: { name: string }[] } }[] = [];
  await standInBackend(page, {});
  await page.route('**/heracles.v1.ManagementService/PutTopology', async (route) => {
    saves.push(route.request().postDataJSON() as (typeof saves)[number]);
    await route.fulfill({ json: { revision: `r${String(saves.length + 1)}` } });
  });
  await page.goto('/scenarios/modbus-lab');
  const plc = page.locator('[data-node="plc-1"] .sc-topo-node__body');
  await expect(plc).toBeVisible();
  // Select the node and delete it: the canvas saves a moment later, at the revision it read.
  await plc.click();
  // Under load the click can land while the canvas still settles: Delete waits for the selection.
  await expect(plc).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('Delete');
  await expect(page.locator('[data-node="plc-1"]')).toHaveCount(0);
  await expect.poll(() => saves.length).toBe(1);
  expect(saves[0]?.expectedRevision).toBe('r1');
  expect(saves[0]?.topology?.nodes?.some((n) => n.name === 'plc-1')).toBe(false);
  await expect(page.getByText('Saved', { exact: true }).first()).toBeVisible();
});

/** The sample topology with one more node, as another client would have saved it. */
function withNode(name: string) {
  const t = JSON.parse(JSON.stringify(TOPOLOGY)) as {
    nodes: { name: string; [field: string]: string }[];
    layout: Record<string, object>;
  };
  t.nodes.push({ id: name, name, runtime: 'image', category: 'endpoint' });
  t.layout[name] = { x: 1200, y: 600 };
  return t;
}

test('A save that meets another client save merges both, with no question asked', async ({ page }) => {
  const saves: { expectedRevision?: string; topology?: { nodes?: { name: string }[] } }[] = [];
  let theirs = false;
  await standInBackend(page, {
    // Once the other client has saved, the backend holds its version.
    'ManagementService/GetScenario': {
      fromBody: () => (theirs ? scenarioAt(withNode('ids-9'), 'r5') : scenarioAt(TOPOLOGY)),
    },
  });
  await page.route('**/heracles.v1.ManagementService/PutTopology', async (route) => {
    const body = route.request().postDataJSON() as (typeof saves)[number];
    saves.push(body);
    if (body.expectedRevision === 'r1') {
      theirs = true;
      await route.fulfill({
        status: 409,
        json: { code: 'aborted', message: 'scenario changed since revision r1' },
      });
      return;
    }
    await route.fulfill({ json: { revision: 'r6' } });
  });
  await page.goto('/scenarios/modbus-lab');
  await page.locator('[data-node="plc-1"] .sc-topo-node__body').click();
  await page.keyboard.press('Delete');
  await expect.poll(() => saves.length).toBe(2);
  // Wait for the merged node and Saved state to settle instead of a fixed sleep.
  await expect(page.locator('[data-node="ids-9"]')).toBeVisible();
  await expect(page.getByText('Saved', { exact: true }).first()).toBeVisible();
  expect(saves).toHaveLength(2);
  const [, merged] = saves;
  expect(merged.expectedRevision).toBe('r5');
  const names = merged.topology?.nodes?.map((n) => n.name) ?? [];
  // Mine (plc-1 deleted) and theirs (ids-9 added) are both in the save.
  expect(names).toContain('ids-9');
  expect(names).not.toContain('plc-1');
  await expect(page.getByText(/saved somewhere else/)).toHaveCount(0);
});

test('A save made by another client appears in the open canvas', async ({ page }) => {
  let saved = false;
  await standInBackend(page, {
    'ManagementService/GetScenario': {
      fromBody: () => (saved ? scenarioAt(withNode('hist-2'), 'r2') : scenarioAt(TOPOLOGY)),
    },
  });
  // The watch answers once the page asks, after the other client saved.
  await page.route('**/heracles.v1.ManagementService/WatchScenario', async (route) => {
    saved = true;
    await route.fulfill({
      status: 200,
      contentType: 'application/connect+json',
      body: streamBody([{ revision: 'r1' }, { revision: 'r2' }]),
    });
  });
  await page.goto('/scenarios/modbus-lab');
  await expect(page.locator('[data-node="hist-2"]')).toBeVisible();
  await expect(page.locator('[data-node="plc-1"]')).toBeVisible();
});

test('A save made by another client drops the undo steps, so Undo never takes back their work', async ({
  page,
}) => {
  const saves: { topology?: { nodes?: { name: string }[] } }[] = [];
  let remote = false;
  // The other client saved over this tab's save: plc-1 gone, hist-2 added.
  const theirs = withNode('hist-2');
  theirs.nodes = theirs.nodes.filter((n) => n.name !== 'plc-1');
  await standInBackend(page, {
    'ManagementService/GetScenario': {
      fromBody: () => (remote ? scenarioAt(theirs, 'r3') : scenarioAt(TOPOLOGY)),
    },
  });
  await page.route('**/heracles.v1.ManagementService/PutTopology', async (route) => {
    saves.push(route.request().postDataJSON() as (typeof saves)[number]);
    await route.fulfill({ json: { revision: `r${String(saves.length + 1 + (remote ? 1 : 0))}` } });
  });
  // The watch tells of the other save only once this tab's own is in.
  let release: () => void = () => undefined;
  const released = new Promise<void>((r) => (release = r));
  await page.route('**/heracles.v1.ManagementService/WatchScenario', async (route) => {
    await released;
    remote = true;
    await route.fulfill({
      status: 200,
      contentType: 'application/connect+json',
      body: streamBody([{ revision: 'r3' }]),
    });
  });
  await page.goto('/scenarios/modbus-lab');
  const plc = page.locator('[data-node="plc-1"] .sc-topo-node__body');
  await plc.click();
  await expect(plc).toHaveAttribute('aria-pressed', 'true');
  await page.keyboard.press('Delete');
  await expect.poll(() => saves.length).toBe(1);
  release();
  await expect(page.locator('[data-node="hist-2"]')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Nothing to undo' })).toBeVisible();
  await page.keyboard.press('Control+z');
  await expect(page.locator('[data-node="hist-2"]')).toBeVisible();
  await expect(page.locator('[data-node="plc-1"]')).toHaveCount(0);
});

test('A node setting saved in its dialog reaches the backend with the canvas', async ({ page }) => {
  const saves: { topology?: { nodes?: { name: string; gateway?: string }[] } }[] = [];
  await standInBackend(page, {});
  await page.route('**/heracles.v1.ManagementService/PutTopology', async (route) => {
    saves.push(route.request().postDataJSON() as (typeof saves)[number]);
    await route.fulfill({ json: { revision: `r${String(saves.length + 1)}` } });
  });
  await page.goto('/scenarios/modbus-lab');
  await page.locator('[data-node="plc-1"] .sc-topo-node__body').dblclick();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('tab', { name: 'Interfaces' }).click();
  await dialog.getByRole('textbox', { name: 'Gateway' }).fill('10.10.0.1');
  await dialog.getByRole('button', { name: 'Save', exact: true }).click();
  await expect.poll(() => saves.length).toBeGreaterThan(0);
  const plc = saves.at(-1)?.topology?.nodes?.find((n) => n.name === 'plc-1');
  expect(plc?.gateway).toBe('10.10.0.1');
});

test('Configure link opens the link fields in the card, saved with the node', async ({ page }) => {
  const saves: { topology?: { links?: { aToB?: { delay?: string } }[] } }[] = [];
  await standInBackend(page, {});
  await page.route('**/heracles.v1.ManagementService/PutTopology', async (route) => {
    saves.push(route.request().postDataJSON() as (typeof saves)[number]);
    await route.fulfill({ json: { revision: `r${String(saves.length + 1)}` } });
  });
  await page.goto('/scenarios/modbus-lab');
  await page.locator('[data-node="plc-1"] .sc-topo-node__body').dblclick();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('tab', { name: 'Interfaces' }).click();
  await dialog.locator('summary', { hasText: 'eth1' }).click();
  const toggle = dialog.getByRole('button', { name: 'Configure link' }).first();
  await toggle.click();
  await expect(toggle).toHaveAttribute('aria-expanded', 'true');
  // One dialog only: the fields open inside the card.
  await expect(page.getByRole('dialog')).toHaveCount(1);
  await dialog
    .getByRole('textbox', { name: /^Delay/ })
    .first()
    .fill('20');
  await dialog
    .getByRole('textbox', { name: /^Delay/ })
    .first()
    .blur();
  await dialog.getByRole('button', { name: 'Save', exact: true }).click();
  await expect.poll(() => saves.length).toBeGreaterThan(0);
  const delays = (saves.at(-1)?.topology?.links ?? []).map((l) => l.aToB?.delay).filter(Boolean);
  expect(delays).toContain('0.020s');
});

test('A node whose type came with the scenario can add that type to My nodes', async ({ page }) => {
  const created: { id?: string; node?: { ui?: { label?: string } } }[] = [];
  const probe = {
    runtime: 'image',
    category: 'debugging',
    ui: { label: 'Field probe' },
    image: { ref: 'probe:1' },
  };
  const shared = JSON.parse(JSON.stringify(TOPOLOGY)) as { nodes: { name: string }[]; types?: object[] };
  shared.types = [{ id: 'field_probe', node: probe }];
  // On a node in view: the browser would scroll to one at the edge, which closes the menu.
  shared.nodes = shared.nodes.map((n) => (n.name === 'plc-1' ? { ...n, type: 'field_probe', ...probe } : n));
  await standInBackend(page, { 'ManagementService/GetScenario': scenarioAt(shared) });
  await page.route('**/heracles.v1.ManagementService/CreateNodeType', async (route) => {
    created.push(route.request().postDataJSON() as (typeof created)[number]);
    await route.fulfill({ json: {} });
  });
  await page.goto('/scenarios/modbus-lab');
  const body = page.locator('[data-node="plc-1"] .sc-topo-node__body');
  const save = page.getByRole('menuitem', { name: 'Save to My nodes' });
  await body.click({ button: 'right' });
  await save.click();
  const toasts = page.getByRole('region', { name: 'Notifications' });
  await expect(toasts.getByRole('paragraph')).toHaveText('Saved Field probe to My nodes');
  expect(created).toEqual([expect.objectContaining({ id: 'field_probe' })]);
  expect(created[0]?.node?.ui?.label).toBe('Field probe');
  // The library has it now, so there is nothing left to save.
  await body.click({ button: 'right' });
  await expect(page.getByRole('menuitem', { name: /Configure/ })).toBeVisible();
  await expect(save).toHaveCount(0);
});

test('An empty scenario says how to start, and leads to the first tutorial', async ({ page }) => {
  await standInBackend(page, { 'ManagementService/GetScenario': scenarioAt({}) });
  await page.goto('/scenarios/modbus-lab');
  await expect(page.getByText('Start the topology')).toBeVisible();
  // A click lands only on what the canvas does not cover.
  await page.getByRole('link', { name: 'Open the first tutorial' }).click({ timeout: 5000 });
  await expect(page).toHaveURL(/\/tutorials$/);
});

test('The edge of the node library is grabbed from the canvas side, not over its scrollbar', async ({
  page,
}) => {
  await standInBackend(page, {});
  await page.goto('/scenarios/modbus-lab');
  const edge = await page.getByRole('separator', { name: 'Resize the node library' }).boundingBox();
  if (!edge) throw new Error('the library has no edge to grab');
  /** Whether the pointer would grab the edge at `x` px from it. */
  const grabs = (x: number) =>
    page.evaluate(([px, py]) => document.elementFromPoint(px, py)?.getAttribute('role') === 'separator', [
      edge.x + x,
      edge.y + edge.height / 2,
    ] as const);
  expect(await grabs(-5)).toBe(false);
  expect(await grabs(8)).toBe(true);
});
