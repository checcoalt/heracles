import { expect, test, type Route } from '@playwright/test';
import { standInBackend, streamBody } from './backend';

// The run of the editor through ControlService: these journeys need the screen wired to
// useEditorRun, useNodeOps and useNodeTerminal over runApi; before that they fail.

/** One event of a deploy stream, as protobuf JSON carries it. */
const event = (message: string, level = 'EVENT_LEVEL_INFO') => ({
  level,
  component: 'orchestration',
  message,
  time: '2026-12-16T10:00:00Z',
});

/** Answers a server-streaming call with `messages`, then `end`. */
async function stream(route: Route, messages: object[], end: object = {}): Promise<void> {
  await route.fulfill({
    status: 200,
    contentType: 'application/connect+json',
    body: streamBody(messages, end),
  });
}

test('Deploy streams its events into the Deploy tab and the scenario runs', async ({ page }) => {
  let deployed = false;
  let request: { expectedRevision?: string; record?: boolean } = {};
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': {
      fromBody: () =>
        deployed
          ? { phase: 'PHASE_RUNNING', nodes: [{ name: 'plc-1', state: 'running', ip: '10.0.0.2' }] }
          : { phase: 'PHASE_STOPPED' },
    },
  });
  await page.route('**/heracles.v1.ControlService/Deploy', async (route) => {
    // A streaming call's body is enveloped: a flag byte and a 4-byte length before the JSON.
    request = JSON.parse(
      (route.request().postDataBuffer() ?? Buffer.alloc(5)).subarray(5).toString(),
    ) as typeof request;
    deployed = true;
    await stream(route, [event('deploying nodes'), event('node plc-1 started')]);
  });
  // The run's events start again from the first, then go on with what happens after the deploy.
  await page.route('**/heracles.v1.ControlService/Events', (route) =>
    stream(route, [
      event('deploying nodes'),
      event('node plc-1 started'),
      event('node plc-1 exited', 'EVENT_LEVEL_WARN'),
    ]),
  );
  await page.goto('/scenarios/modbus-lab');
  await page.getByRole('button', { name: /^Deploy/ }).click();
  await expect(page.getByText('node plc-1 started')).toHaveCount(1);
  await expect(page.getByText('node plc-1 exited')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Stop scenario' })).toBeVisible();
  expect(request.expectedRevision).toBe('r1');
});

test('A deploy Docker cannot serve says so', async ({ page }) => {
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': { phase: 'PHASE_STOPPED' },
  });
  await page.route('**/heracles.v1.ControlService/Deploy', (route) =>
    stream(route, [], {
      error: {
        code: 'unavailable',
        message: 'Cannot connect to the Docker daemon.',
        // DependencyUnavailable { dependency: DEPENDENCY_DOCKER }, as protobuf bytes in base64.
        details: [{ type: 'heracles.v1.DependencyUnavailable', value: 'CAE' }],
      },
    }),
  );
  await page.goto('/scenarios/modbus-lab');
  await page.getByRole('button', { name: /^Deploy/ }).click();
  await expect(page.locator('.hs-toast__text', { hasText: 'Could not deploy modbus-lab.' })).toBeVisible();
  await expect(
    page.locator('.hs-toast').getByText(/Docker is not reachable: Cannot connect to the Docker daemon/),
  ).toBeVisible();
});

test('The problems CheckScenario reports block the deploy', async ({ page }) => {
  let deploys = 0;
  await standInBackend(page, {
    'ControlService/Status': { phase: 'PHASE_STOPPED' },
    'ControlService/CheckScenario': {
      problems: [
        {
          code: 'bus_too_few_members',
          target: { kind: 'PROBLEM_TARGET_KIND_BUS', name: 'can-a' },
          section: 'bus',
          message: 'Bus "can-a" has 1 members; a bus needs at least 2.',
          remedy: 'Connect at least two nodes to the bus.',
        },
      ],
    },
  });
  await page.route('**/heracles.v1.ControlService/Deploy', async (route) => {
    deploys += 1;
    await stream(route, []);
  });
  await page.goto('/scenarios/modbus-lab');
  await page.getByRole('button', { name: /^Deploy/ }).click();
  await expect(page.getByText('Bus "can-a" has 1 members; a bus needs at least 2.')).toBeVisible();
  expect(deploys).toBe(0);
});

test('Reset node asks first, saying what is erased, then resets the node', async ({ page }) => {
  const resets: unknown[] = [];
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': { phase: 'PHASE_RUNNING', nodes: [{ name: 'plc-1', state: 'running' }] },
    'ControlService/ResetNode': {
      fromBody: (body) => {
        resets.push(body);
        return {};
      },
    },
  });
  await page.route('**/heracles.v1.ControlService/Events', (route) => stream(route, [event('running')]));
  await page.goto('/scenarios/modbus-lab');
  await expect(page.getByRole('button', { name: 'Stop scenario' })).toBeVisible();
  await page.locator('[data-node="plc-1"] .sc-topo-node__body').click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Reset node' }).click();
  const dialog = page.getByRole('dialog', { name: 'Reset plc-1?' });
  await expect(dialog.getByText(/What it wrote is erased/)).toBeVisible();
  expect(resets).toEqual([]);
  await dialog.getByRole('button', { name: 'Reset node' }).click();
  await expect(page.getByText('Reset plc-1.')).toBeVisible();
  expect(resets).toEqual([{ scenarioId: 'modbus-lab', node: 'plc-1' }]);
});

test('A running link is changed from its dialog, marked on the canvas, and taken back', async ({ page }) => {
  const ends = { a: { node: 'sw-1', iface: 'eth1' }, b: { node: 'plc-1', iface: 'eth1' } };
  const sent: { outbound?: { lossPercent?: number } }[] = [];
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': {
      fromBody: () => ({
        phase: 'PHASE_RUNNING',
        nodes: [{ name: 'plc-1', state: 'running' }],
        links: [{ deployed: ends, current: { ...ends, aToB: sent.at(-1)?.outbound } }],
      }),
    },
    'ControlService/ConditionLink': {
      fromBody: (body) => {
        sent.push(body as (typeof sent)[number]);
        return {};
      },
    },
  });
  await page.route('**/heracles.v1.ControlService/Events', (route) => stream(route, [event('running')]));
  await page.goto('/scenarios/modbus-lab');
  await expect(page.getByRole('button', { name: 'Stop scenario' })).toBeVisible();
  await page.locator('[data-link="sw-1.eth1-plc-1.eth1"]').dispatchEvent('dblclick');
  const dialog = page.getByRole('dialog', { name: /^Running link/ });
  await dialog.getByRole('textbox', { name: /Loss/ }).first().fill('5');
  await dialog.getByRole('button', { name: 'Apply now' }).click();
  // The footer has a status of its own while the change is sent
  const state = dialog.locator('.sc-cfg-hint[role=status]');
  await expect(state).toContainText("other values than the scenario's");
  await expect(
    page.getByRole('img', { name: /^Running link with other values/, includeHidden: true }),
  ).toHaveCount(1);
  await dialog.getByRole('button', { name: 'Back to scenario values' }).click();
  await expect(state).toContainText("has the scenario's values");
  await expect(
    page.getByRole('img', { name: /^Running link with other values/, includeHidden: true }),
  ).toHaveCount(0);
  expect(sent[0]).toMatchObject({ scenarioId: 'modbus-lab', node: 'sw-1', iface: 'eth1' });
  expect(sent[0]?.outbound?.lossPercent).toBe(5);
});

test('The Signals tab shows the live values while the scenario runs', async ({ page }) => {
  await standInBackend(page, {
    'ControlService/CheckScenario': { problems: [] },
    'ControlService/Status': { phase: 'PHASE_RUNNING', nodes: [{ name: 'plc-1', state: 'running' }] },
  });
  await page.route('**/heracles.v1.ControlService/Events', (route) => stream(route, [event('running')]));
  await page.goto('/scenarios/modbus-lab');
  await page.getByRole('button', { name: 'Terminal', exact: true }).click();
  await page.getByRole('tab', { name: 'Signals' }).click();
  await expect(page.getByRole('row', { name: /level/ })).toContainText('0.75');
  await expect(page.getByRole('row', { name: /valve/ })).toContainText('Never written');
  await page.getByRole('searchbox', { name: 'Search signals' }).fill('plant');
  await expect(page.getByRole('row', { name: /valve/ })).toHaveCount(0);
});
