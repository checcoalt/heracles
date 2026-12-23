import { expect, test, type Page } from '@playwright/test';
import { EDITOR, open } from './pages';

const NODE = '[data-node="plc-1"]';
const FAN = `${NODE} .sc-topo-node__fan--end`;

async function box(page: Page, selector: string) {
  const b = await page.locator(selector).first().boundingBox();
  if (!b) throw new Error(`no ${selector}`);
  return b;
}

/** How far the signal labels are from their node, on both axes. */
async function offset(page: Page) {
  const [fan, node] = [await box(page, FAN), await box(page, `${NODE} .sc-topo-node__body`)];
  return [Math.round(fan.x - node.x), Math.round(fan.y - node.y)];
}

test('a pan ends the hover of the node it moves away, with the pointer still', async ({ page }) => {
  await open(page, EDITOR);
  await page.locator(`${NODE} .sc-topo-node__body`).hover();
  await expect(page.locator(FAN)).toBeVisible();
  await page.mouse.wheel(0, 160);
  await expect(page.locator('.sc-topo-node__fan')).toHaveCount(0);
  await expect(page.locator('.sc-topo-node__actions')).toHaveCount(0);
});

test('the pin card closes when a pan moves its pin away', async ({ page }) => {
  await open(page, EDITOR);
  await page.locator(`${NODE} [data-pin="eth2"]`).hover();
  await expect(page.getByRole('tooltip')).toBeVisible();
  // Sideways, by more than the card's width, so the card does not come under the pointer instead.
  await page.mouse.wheel(400, 0);
  await expect(page.getByRole('tooltip')).toHaveCount(0);
});

test('the signal labels of a selected node follow it through a pan and a drag', async ({ page }) => {
  await open(page, EDITOR);
  await page.locator(`${NODE} .sc-topo-node__body`).click();
  await expect(page.locator(FAN)).toBeVisible();
  const before = await offset(page);

  await page.mouse.wheel(-40, -40);
  await expect.poll(() => offset(page)).toEqual(before);

  const b = await box(page, `${NODE} .sc-topo-node__body`);
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2 + 40, b.y + b.height / 2 + 40, { steps: 4 });
  await expect.poll(() => offset(page)).toEqual(before);
  await page.mouse.up();
});

test('the signal labels go when their selected node leaves the canvas', async ({ page }) => {
  await open(page, EDITOR);
  await page.locator(`${NODE} .sc-topo-node__body`).click();
  await expect(page.locator(FAN)).toBeVisible();
  await page.mouse.wheel(0, 2000);
  await expect(page.locator(FAN)).toBeHidden();
});
