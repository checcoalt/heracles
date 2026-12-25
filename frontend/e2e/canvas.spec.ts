import { expect, test, type Page } from '@playwright/test';
import { standInBackend, streamBody } from './backend';
import { EDITOR, open } from './pages';

/** The visible controls of the canvas that another element covers at their center. */
function covered(page: Page, selector: string): Promise<string[]> {
  return page.evaluate((sel) => {
    const out: string[] = [];
    for (const e of document.querySelectorAll<HTMLElement>(sel)) {
      const r = e.getBoundingClientRect();
      if (r.width === 0 || r.height === 0) continue;
      const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
      if (hit && hit !== e && !e.contains(hit) && !hit.contains(e))
        out.push(
          `${(e.getAttribute('aria-label') ?? e.textContent).trim()} under ${hit.className.split(' ')[0] ?? hit.tagName}`,
        );
    }
    return out;
  }, selector);
}

test('the action bar of every node can be clicked', async ({ page }) => {
  await open(page, EDITOR);
  const problems: string[] = [];
  const bodies = page.locator('.sc-topo-node__body');
  for (let i = 0; i < (await bodies.count()); i++) {
    await bodies.nth(i).hover();
    await page.locator('.sc-topo-node__actions').first().waitFor();
    problems.push(...(await covered(page, '.sc-topo-node__actions button')));
    await page.mouse.move(700, 770);
  }
  expect(problems).toEqual([]);
});

test('the signal labels of a node are not cut or covered', async ({ page }) => {
  await open(page, EDITOR);
  await page.locator('[data-node="plc-1"] .sc-topo-node__body').hover();
  await page.locator('.sc-topo-node__fan').first().waitFor();
  expect(await covered(page, '.sc-topo-node__fan li')).toEqual([]);
});

test('nothing is cut inside the canvas after the view moves in each direction', async ({ page }) => {
  await open(page, EDITOR);
  const canvas = page.locator('.sc-canvas');
  const box = await canvas.boundingBox();
  if (!box) throw new Error('no canvas');
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  // Right and down first, so what sits at the scene's origin comes into the middle of the view.
  for (const [dx, dy] of [
    [-320, -200],
    [640, 0],
    [0, 400],
  ] as const) {
    await page.mouse.wheel(dx, dy);
    const cut = await page.evaluate(() => {
      const view = document.querySelector('.sc-canvas')?.getBoundingClientRect();
      if (!view) return ['no canvas'];
      const out: string[] = [];
      for (const e of document.querySelectorAll<HTMLElement>(
        // Items with a solid left edge: a flow or a boundary is a line inside its box.
        '.sc-draw--area, .sc-draw--note, .sc-draw--label, .sc-topo-node__body',
      )) {
        const r = e.getBoundingClientRect();
        // A point just inside the item's left edge, when that edge is inside the view.
        const x = r.left + 2;
        const y = r.top + Math.min(r.height / 2, 12);
        if (x < view.left + 4 || x > view.right - 4 || y < view.top + 60 || y > view.bottom - 80) continue;
        const hit = document.elementFromPoint(x, y);
        const inScene = hit?.closest('.sc-canvas__world') != null;
        if (!inScene) continue; // a floating bar of the canvas is over that point
        if (hit !== e && !e.contains(hit) && !hit.closest('.sc-draw, .sc-topo-scene__node'))
          out.push(
            `${(e.getAttribute('aria-label') ?? e.textContent).trim().slice(0, 30)} at ${String(Math.round(x))}`,
          );
      }
      return out;
    });
    expect(cut, `after moving the view by ${String(dx)}, ${String(dy)}`).toEqual([]);
  }
});

test('the View menu shows the host and locks the canvas, and an image of the files is drawn', async ({
  page,
}) => {
  const svg =
    '<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="40" height="20"/></svg>';
  await standInBackend(page, {
    'ManagementService/ListScenarioFiles': {
      entries: [{ path: 'files/docs/panel.svg', sizeBytes: String(svg.length) }],
      revision: 'r1',
    },
  });
  await page.route('**/heracles.v1.ManagementService/DownloadScenarioFile', (route) =>
    route.fulfill({
      status: 200,
      contentType: 'application/connect+json',
      body: streamBody([{ chunk: Buffer.from(svg).toString('base64') }]),
    }),
  );
  await page.goto('/scenarios/modbus-lab');
  await page.getByRole('button', { name: 'Draw' }).click();
  await page.getByRole('menuitem', { name: /^Image/ }).click();
  await page.locator('.sc-draw-create').click({ position: { x: 700, y: 420 } });
  const picture = page.locator('.sc-draw-image__img');
  await expect.poll(() => picture.evaluate((i: HTMLImageElement) => i.naturalWidth)).toBe(40);

  await page.getByRole('button', { name: 'View' }).click();
  await page.getByRole('menuitemcheckbox', { name: 'Host resources' }).click();
  const host = page.getByRole('region', { name: 'Host resources' });
  await expect(host.getByRole('meter', { name: 'Memory' })).toHaveAttribute('aria-valuetext', /of /);

  await page.getByRole('button', { name: 'View' }).click();
  await page.getByRole('menuitemcheckbox', { name: 'Lock canvas' }).click();
  await expect(page.locator('.sc-ed__lock')).toBeVisible();
  expect(await covered(page, '.sc-view__title')).toEqual([]);
  await page.locator('[data-node="plc-1"] .sc-topo-node__body').click();
  await page.keyboard.press('Delete');
  await expect(page.locator('[data-node="plc-1"]')).toBeVisible();
});
